package fetch

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

const testToken = "github_pat_test"

// host returns the host of a server's address.
func host(t *testing.T, addr string) string {
	t.Helper()
	u, err := url.Parse(addr)
	if err != nil {
		t.Fatal(err)
	}
	return u.Host
}

// newFake returns a fake GitHub with one release of one file, a Client
// pointed at it with a token, and the file's API path.
func newFake(t *testing.T, opts ...func(*Options)) (*githubtest.Server, *Client, string) {
	t.Helper()
	s := githubtest.NewServer(t)
	repo := githubtest.Repo{ID: 1, Owner: "o", Name: "app", Releases: []githubtest.Release{{
		ID: 10, TagName: "v1.0",
		Assets: []githubtest.Asset{{ID: 100, Name: "app.AppImage", Data: []byte("0123456789")}},
	}}}
	s.AddRepo(repo)
	s.SetToken(testToken)
	o := Options{
		Hosts: Hosts{
			API:       host(t, s.URL),
			Downloads: []string{host(t, s.AssetsURL)},
			KeyServer: host(t, s.AssetsURL),
		},
		Token:     testToken,
		UserAgent: "relup-test",
		RootCAs:   s.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
	}
	for _, f := range opts {
		f(&o)
	}
	return s, New(o), githubtest.AssetPath(1, 100)
}

func TestAPI(t *testing.T) {
	s, c, _ := newFake(t)
	resp, err := c.API(t.Context(), "/repositories/1/releases?per_page=100", http.Header{
		"Accept":        {"text/html"}, // GitHub's is always sent
		"Authorization": {"Bearer someone-elses"},
		"If-None-Match": {`"abc"`},
	})
	if err != nil {
		t.Fatalf("API() returned error %v", err)
	}
	if resp.Status != http.StatusOK || !strings.Contains(string(resp.Body), `"tag_name":"v1.0"`) {
		t.Errorf("API() = %d %q, want 200 with the release", resp.Status, resp.Body)
	}
	r := s.Requests()[0]
	if r.Accept != "application/vnd.github+json" || r.Authorization != "Bearer "+testToken || r.IfNoneMatch != `"abc"` || r.Query != "per_page=100" {
		t.Errorf("the request was %+v; want GitHub's Accept, our token, the If-None-Match and the query", r)
	}
}

func TestAPINoToken(t *testing.T) {
	s, c, _ := newFake(t, func(o *Options) { o.Token = "" })
	if _, err := c.API(t.Context(), "/repositories/1", http.Header{"Authorization": {"Bearer leaked"}}); err != nil {
		t.Fatal(err)
	}
	if r := s.Requests()[0]; r.Authorization != "" {
		t.Errorf("with no token, the request's Authorization = %q, want none", r.Authorization)
	}
}

// TestAPIRedirect follows GitHub's redirect for a renamed repository, which
// stays on the API, with the token.
func TestAPIRedirect(t *testing.T) {
	s, c, _ := newFake(t)
	s.AddRepo(githubtest.Repo{ID: 2, Owner: "new", Name: "name", FormerNames: []string{"old/name"}})
	resp, err := c.API(t.Context(), "/repos/old/name", nil)
	if err != nil || resp.Status != http.StatusOK {
		t.Fatalf("API() of a former name = %v, %v; want 200 after the redirect", resp, err)
	}
	reqs := s.Requests()
	if len(reqs) != 2 || reqs[1].Path != "/repositories/2" || reqs[1].Authorization != "Bearer "+testToken {
		t.Errorf("the requests were %+v; want the redirect to /repositories/2 with the token", reqs)
	}
}

func TestAPITooLarge(t *testing.T) {
	_, c, _ := newFake(t)
	c.maxAPISize = 10
	if _, err := c.API(t.Context(), "/repositories/1/releases", nil); !errors.Is(err, ErrTooLarge) {
		t.Errorf("API() of an answer over the limit = %v, want ErrTooLarge", err)
	}
}

// TestDownloadFile downloads a file by its ID through the API: the token
// goes to the API and never to the asset host, and the Accept header asks
// for the file, not its details.
func TestDownloadFile(t *testing.T) {
	s, c, path := newFake(t)
	dir := t.TempDir()
	if err := c.DownloadFile(t.Context(), path, 10, dir, "download.AppImage"); err != nil {
		t.Fatalf("DownloadFile() returned error %v", err)
	}
	file := filepath.Join(dir, "download.AppImage")
	got, err := os.ReadFile(file)
	if err != nil || string(got) != "0123456789" {
		t.Errorf("the download holds %q, %v; want the file", got, err)
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the download's mode = %v, %v; want 0600", info.Mode().Perm(), err)
	}
	checkDownloadRequests(t, s.Requests())
	// An existing file is never overwritten.
	if err := c.DownloadFile(t.Context(), path, 10, dir, "download.AppImage"); err == nil {
		t.Error("DownloadFile() over an existing file succeeded")
	}
}

// checkDownloadRequests checks a download's two requests: the API's,
// with the token and the octet-stream Accept, then the asset host's,
// without the token.
func checkDownloadRequests(t *testing.T, reqs []githubtest.Request) {
	t.Helper()
	if len(reqs) != 2 {
		t.Fatalf("the download's requests = %+v, want two", reqs)
	}
	if r := reqs[0]; r.Server != "api" || r.Authorization != "Bearer "+testToken || r.Accept != "application/octet-stream" || r.Status != http.StatusFound {
		t.Errorf("the download's first request = %+v; want a 302 from the API, asked with the token for the file itself", r)
	}
	if r := reqs[1]; r.Server != "assets" || r.Authorization != "" {
		t.Errorf("the download's second request = %+v; want the asset host, without the token", r)
	}
}

// TestDownloadFileFails checks every way a download fails: each leaves no
// file, and no error shows the signed link's query.
func TestDownloadFileFails(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(s *githubtest.Server)
		opts    func(*Options)
		path    string
		size    int64
		fileOut string
		wantErr func(error) bool
	}{
		{
			name:    "larger than declared",
			size:    5,
			wantErr: func(err error) bool { return errors.Is(err, ErrTooLarge) },
		},
		{
			name:    "smaller than declared",
			size:    20,
			wantErr: func(err error) bool { return errors.Is(err, errShort) },
		},
		{
			name:    "no room",
			size:    1 << 60,
			wantErr: func(err error) bool { var e *SpaceError; return errors.As(err, &e) },
		},
		{
			name:    "stalled",
			size:    10,
			setup:   func(s *githubtest.Server) { s.StallDownloads(3) },
			opts:    func(o *Options) { o.IdleTimeout = 200 * time.Millisecond },
			wantErr: func(err error) bool { return errors.Is(err, ErrStalled) },
		},
		{
			name:    "not found",
			size:    10,
			path:    githubtest.AssetPath(1, 999),
			wantErr: func(err error) bool { var e *StatusError; return errors.As(err, &e) && e.Status == 404 },
		},
		{
			name:  "the rate limit, with GitHub's headers",
			size:  10,
			setup: func(s *githubtest.Server) { s.SetRateLimit(0, time.Unix(1800000000, 0)) },
			wantErr: func(err error) bool {
				var e *StatusError
				return errors.As(err, &e) && e.Status == 403 && e.Header.Get("X-RateLimit-Remaining") == "0"
			},
		},
		{
			name:    "a redirect to a host outside the row",
			size:    10,
			opts:    func(o *Options) { o.Hosts.Downloads = nil },
			wantErr: func(err error) bool { var e *RefusedError; return errors.As(err, &e) },
		},
		{
			name:    "a path that isn't one",
			size:    10,
			path:    "@evil.example/x",
			wantErr: func(err error) bool { return err != nil },
		},
		{
			name:    "a dropped connection",
			size:    10,
			setup:   func(s *githubtest.Server) { s.DropNext(2) },
			wantErr: func(err error) bool { return err != nil },
		},
		{
			name:    "a file name with a folder",
			size:    10,
			fileOut: "../escape",
			wantErr: func(err error) bool { return err != nil },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := []func(*Options){}
			if tt.opts != nil {
				opts = append(opts, tt.opts)
			}
			s, c, path := newFake(t, opts...)
			if tt.setup != nil {
				tt.setup(s)
			}
			if tt.path != "" {
				path = tt.path
			}
			name := "download"
			if tt.fileOut != "" {
				name = tt.fileOut
			}
			dir := t.TempDir()
			err := c.DownloadFile(t.Context(), path, tt.size, dir, name)
			if !tt.wantErr(err) {
				t.Fatalf("DownloadFile() = %v, not the error wanted", err)
			}
			if strings.Contains(err.Error(), githubtest.SignatureMarker) {
				t.Errorf("DownloadFile() error %q shows the signed link's query", err)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("a failed DownloadFile() left %v", entries)
			}
		})
	}
}

// TestDownloadSmall checks the in-memory download for checksum lists and
// signatures: the same rules as DownloadFile (the declared size, the
// download hosts), and its own size limit, applied before any request.
func TestDownloadSmall(t *testing.T) {
	s, c, path := newFake(t)
	got, err := c.DownloadSmall(t.Context(), path, 10)
	if err != nil || string(got) != "0123456789" {
		t.Fatalf("DownloadSmall() = %q, %v; want the file", got, err)
	}
	checkDownloadRequests(t, s.Requests())

	tests := []struct {
		name    string
		path    string
		size    int64
		limit   int64
		wantErr func(error) bool
	}{
		{"larger than declared", path, 5, 0, func(err error) bool { return errors.Is(err, ErrTooLarge) }},
		{"smaller than declared", path, 20, 0, func(err error) bool { return errors.Is(err, errShort) }},
		{"over the limit", path, 10, 9, func(err error) bool { return errors.Is(err, ErrTooLarge) }},
		{"not found", githubtest.AssetPath(1, 999), 10, 0, func(err error) bool { var e *StatusError; return errors.As(err, &e) && e.Status == 404 }},
		{"a negative size", path, -1, 0, func(err error) bool { return err != nil }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := *c
			if tt.limit > 0 {
				c.maxSmallSize = tt.limit
			}
			before := len(s.Requests())
			got, err := c.DownloadSmall(t.Context(), tt.path, tt.size)
			if !tt.wantErr(err) || got != nil {
				t.Fatalf("DownloadSmall() = %q, %v; not the error wanted", got, err)
			}
			if strings.Contains(err.Error(), githubtest.SignatureMarker) {
				t.Errorf("DownloadSmall() error %q shows the signed link's query", err)
			}
			if tt.limit > 0 && len(s.Requests()) != before {
				t.Errorf("a file over the limit was requested")
			}
		})
	}
}

// TestNoProxy checks that the transport has no proxy: Go's default reads
// one from the environment (https_proxy). A request can't show it, since Go
// never uses a proxy for the fake's loopback address.
func TestNoProxy(t *testing.T) {
	_, c, _ := newFake(t)
	base := c.base.(*http.Transport)
	if base.Proxy != nil {
		t.Error("the transport has a proxy function, want none")
	}
}

// TestStopped checks that a stop reaches the caller as one: its cause
// (relup's stop signal) and context.Canceled, never a network failure.
func TestStopped(t *testing.T) {
	stop := errors.New("stopped by interrupt")
	t.Run("waiting for the answer", func(t *testing.T) {
		s, c, _ := newFake(t)
		s.SetDelay(time.Minute)
		ctx, cancel := context.WithCancelCause(t.Context())
		time.AfterFunc(50*time.Millisecond, func() { cancel(stop) })
		_, err := c.API(ctx, "/repositories/1", nil)
		if !errors.Is(err, stop) || !errors.Is(err, context.Canceled) {
			t.Errorf("API() stopped = %v, want the stop's cause and context.Canceled", err)
		}
	})
	t.Run("reading a download", func(t *testing.T) {
		s, c, path := newFake(t)
		s.StallDownloads(3)
		ctx, cancel := context.WithCancelCause(t.Context())
		time.AfterFunc(200*time.Millisecond, func() { cancel(stop) })
		err := c.DownloadFile(ctx, path, 10, t.TempDir(), "download")
		if !errors.Is(err, stop) || !errors.Is(err, context.Canceled) || errors.Is(err, ErrStalled) {
			t.Errorf("DownloadFile() stopped = %v, want the stop's cause and context.Canceled", err)
		}
		// The message names the link once (review of S3.1).
		if n := strings.Count(err.Error(), "/releases/assets/100"); n != 1 {
			t.Errorf("DownloadFile() stopped = %q, names the link %d times, want once", err, n)
		}
	})
}

func TestKeys(t *testing.T) {
	s, c, _ := newFake(t)
	// The fake's asset server stands in for the keyserver and a key link.
	key, err := c.KeyServer(t.Context(), "/assets/1/10/100")
	if err != nil || string(key) != "0123456789" {
		t.Errorf("KeyServer() = %q, %v; want the file", key, err)
	}
	if key, err := c.KeyLink(t.Context(), s.AssetsURL+"/assets/1/10/100"); err != nil || string(key) != "0123456789" {
		t.Errorf("KeyLink() = %q, %v; want the file", key, err)
	}
	var refused *RefusedError
	if _, err := c.KeyLink(t.Context(), strings.Replace(s.AssetsURL, "https", "http", 1)+"/assets/1/10/100"); !errors.As(err, &refused) {
		t.Errorf("KeyLink() over plain HTTP = %v, want refused", err)
	}
	var status *StatusError
	if _, err := c.KeyServer(t.Context(), "/assets/1/10/999"); !errors.As(err, &status) || status.Status != 404 {
		t.Errorf("KeyServer() of a missing key = %v, want a 404 StatusError", err)
	}
	c.maxKeySize = 5
	if _, err := c.KeyServer(t.Context(), "/assets/1/10/100"); !errors.Is(err, ErrTooLarge) {
		t.Errorf("KeyServer() over the limit = %v, want ErrTooLarge", err)
	}
	for _, r := range s.Requests() {
		if r.Authorization != "" {
			t.Errorf("a key request carried %q", r.Authorization)
		}
	}
}

// TestKeyLinkRedirectToHTTP checks that a key link may redirect to another
// host, but never to plain HTTP.
func TestKeyLinkRedirectToHTTP(t *testing.T) {
	_, c, _ := newFake(t)
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("key")) }))
	defer plain.Close()
	redirector := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/key?secret="+githubtest.SignatureMarker, http.StatusFound)
	}))
	redirector.StartTLS()
	defer redirector.Close()
	var refused *RefusedError
	_, err := c.KeyLink(t.Context(), redirector.URL+"/key")
	if !errors.As(err, &refused) || !strings.Contains(refused.Reason, "HTTPS") {
		t.Fatalf("KeyLink() redirected to HTTP = %v, want refused for not being HTTPS", err)
	}
	if strings.Contains(err.Error(), githubtest.SignatureMarker) {
		t.Errorf("the error %q shows the redirect's query", err)
	}
}

// TestKeyLinkRedirects checks what a key link's redirects carry: no
// Referer with the previous link, and no token even on the API host.
func TestKeyLinkRedirects(t *testing.T) {
	s, c, _ := newFake(t)
	var referers []string
	target := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		referers = append(referers, r.Header.Get("Referer"))
		_, _ = w.Write([]byte("key"))
	}))
	target.StartTLS()
	defer target.Close()
	redirector := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		to := target.URL + "/key"
		if r.URL.Path == "/to-api" {
			to = s.URL + "/repositories/1"
		}
		http.Redirect(w, r, to, http.StatusFound)
	}))
	redirector.StartTLS()
	defer redirector.Close()

	if _, err := c.KeyLink(t.Context(), redirector.URL+"/key?token="+githubtest.SignatureMarker); err != nil {
		t.Fatalf("KeyLink() through a redirect = %v", err)
	}
	if len(referers) != 1 || referers[0] != "" {
		t.Errorf("the redirect carried Referer %q, want none", referers)
	}
	if _, err := c.KeyLink(t.Context(), redirector.URL+"/to-api"); err != nil {
		t.Fatalf("KeyLink() redirected to the API host = %v", err)
	}
	reqs := s.Requests()
	if last := reqs[len(reqs)-1]; last.Server != "api" || last.Authorization != "" {
		t.Errorf("a key link redirected to the API host sent %+v, want no token", last)
	}
}

// TestErrorsHideQueries checks the errors that quote links.
func TestErrorsHideQueries(t *testing.T) {
	_, c, _ := newFake(t)
	if _, err := c.KeyLink(t.Context(), "https://h.example/%zz?token="+githubtest.SignatureMarker); err == nil || strings.Contains(err.Error(), githubtest.SignatureMarker) {
		t.Errorf("KeyLink() of a bad link = %v, want an error without its query", err)
	}
	// Locations Go can't read, which it quotes as they came: absolute,
	// relative, from "//", or with a space (review of S2.3).
	for _, loc := range []string{
		"https://other.example/%zz?sig=" + githubtest.SignatureMarker,
		"/x%zz?sig=" + githubtest.SignatureMarker,
		"//user:" + githubtest.SignatureMarker + "@h.example/%zz?sig=1",
		"https://other.example/p%zz?a=1 sig=" + githubtest.SignatureMarker,
	} {
		bad := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", loc)
			w.WriteHeader(http.StatusFound)
		}))
		bad.StartTLS()
		_, err := c.KeyLink(t.Context(), bad.URL+"/key")
		bad.Close()
		if err == nil || strings.Contains(err.Error(), githubtest.SignatureMarker) {
			t.Errorf("KeyLink() redirected to %q = %v, want an error without the link's query or user", loc, err)
		}
	}
}

// TestNetErrorCause checks that a network failure keeps its cause behind
// the redacted text, so callers can tell being offline from a server that
// doesn't answer properly (review of S2.3).
func TestNetErrorCause(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	c := New(Options{}) // the system's certificates: the test server's isn't among them
	_, err := c.KeyLink(t.Context(), srv.URL+"/key?token="+githubtest.SignatureMarker)
	var cert *tls.CertificateVerificationError
	var ne *NetError
	if !errors.As(err, &cert) || !errors.As(err, &ne) || strings.Contains(err.Error(), githubtest.SignatureMarker) {
		t.Errorf("KeyLink(an unknown certificate) = %v (%T), want a NetError with the certificate error behind it", err, err)
	}

	l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	_, err = c.KeyLink(t.Context(), "https://"+addr+"/key")
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" {
		t.Errorf("KeyLink(nothing listening) = %v, want a dial error behind it", err)
	}
}

// TestRedirectBodyStalls checks a redirect whose body stops arriving: Go's
// client reads it before following the redirect, so the stall limit must
// cover it too (review of S2.3).
func TestRedirectBodyStalls(t *testing.T) {
	for _, target := range []string{"https://h.example/key", "http://h.example/key"} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", target)
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusFound)
			_, _ = w.Write([]byte("abc"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}))
		c := New(Options{RootCAs: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs, IdleTimeout: 200 * time.Millisecond})
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		start := time.Now()
		_, err := c.KeyLink(ctx, srv.URL+"/key")
		cancel()
		srv.Close()
		if !errors.Is(err, ErrStalled) || errors.Is(err, context.Canceled) || time.Since(start) > 3*time.Second {
			t.Errorf("KeyLink(a redirect to %s whose body stalls) = %v after %v, want ErrStalled, not a stop", target, err, time.Since(start))
		}
	}
}

// TestTokenNotOnRedirectToSubdomain checks the transport: a request to
// another host never carries the token, even one Go's client would copy it
// to.
func TestTokenNotOnRedirectToSubdomain(t *testing.T) {
	var seen []string
	tr := &tokenTransport{
		base: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			seen = append(seen, r.URL.Host+" "+r.Header.Get("Authorization"))
			return &http.Response{StatusCode: 200, Body: http.NoBody, Request: r}, nil
		}),
		apiHost: "api.github.com",
		token:   "t",
	}
	for _, u := range []string{"https://api.github.com/x", "https://uploads.api.github.com/x", "http://api.github.com/x", "https://api.github.com:443/x"} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
		req.Header.Set("Authorization", "Bearer copied")
		resp, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
	}
	want := []string{"api.github.com Bearer t", "uploads.api.github.com ", "api.github.com ", "api.github.com:443 "}
	for i := range want {
		if seen[i] != want[i] {
			t.Errorf("request %d: host and Authorization %q, want %q", i, seen[i], want[i])
		}
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWithoutToken(t *testing.T) {
	s, c, _ := newFake(t)
	if _, err := c.WithoutToken().API(t.Context(), "/repositories/1", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.API(t.Context(), "/repositories/1", nil); err != nil {
		t.Fatal(err)
	}
	reqs := s.Requests()
	if reqs[0].Authorization != "" || reqs[1].Authorization != "Bearer "+testToken {
		t.Errorf("Authorization without and with the token = %q, %q; want none, then the token", reqs[0].Authorization, reqs[1].Authorization)
	}
}

// TestFreeBytes checks the unit of the free block count: the fragment
// size, the block size only without one (review of S2.3).
func TestFreeBytes(t *testing.T) {
	tests := []struct {
		st   syscall.Statfs_t
		want uint64
	}{
		{syscall.Statfs_t{Bavail: 10, Bsize: 4096, Frsize: 1024}, 10 * 1024},
		{syscall.Statfs_t{Bavail: 10, Bsize: 4096}, 10 * 4096},
	}
	for _, tt := range tests {
		if got := freeBytes(tt.st); got != tt.want {
			t.Errorf("freeBytes(%d blocks, bsize %d, frsize %d) = %d, want %d", tt.st.Bavail, tt.st.Bsize, tt.st.Frsize, got, tt.want)
		}
	}
}

// TestGitHubHosts pins 15.9's table: release files start at the API and
// may be redirected only to the two asset hosts, never to github.com
// (review of S3.1's fixes).
func TestGitHubHosts(t *testing.T) {
	want := Hosts{
		API:       "api.github.com",
		Downloads: []string{"release-assets.githubusercontent.com", "objects.githubusercontent.com"},
		KeyServer: "keys.openpgp.org",
	}
	if diff := cmp.Diff(want, GitHub()); diff != "" {
		t.Errorf("GitHub() differs (-want +got):\n%s", diff)
	}
}
