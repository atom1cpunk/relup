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
			wantErr: func(err error) bool { return errors.Is(err, ErrLargerThanDeclared) && !errors.Is(err, ErrTooLarge) },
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
		// The message names the link once.
		if n := strings.Count(err.Error(), "/releases/assets/100"); n != 1 {
			t.Errorf("DownloadFile() stopped = %q, names the link %d times, want once", err, n)
		}
	})
}

// clientFor returns a Client whose API host is srv, trusting its
// certificate, which every httptest server shares; srv may redirect
// downloads to the hosts given.
func clientFor(t *testing.T, srv *httptest.Server, downloads ...string) *Client {
	t.Helper()
	return New(Options{
		Hosts:       Hosts{API: host(t, srv.URL), Downloads: downloads},
		Token:       testToken,
		RootCAs:     srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
		IdleTimeout: 200 * time.Millisecond,
	})
}

// redirectTo starts an HTTPS server that redirects every request to link.
func redirectTo(t *testing.T, link string) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", link)
		w.WriteHeader(http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

// TestRedirectToHTTP checks that a download never follows a redirect to
// plain HTTP, even to a host it may use.
func TestRedirectToHTTP(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("file")) }))
	defer plain.Close()
	srv := redirectTo(t, plain.URL+"/file?secret="+githubtest.SignatureMarker)
	err := clientFor(t, srv, host(t, plain.URL)).DownloadFile(t.Context(), "/file", 4, t.TempDir(), "download")
	var refused *RefusedError
	if !errors.As(err, &refused) || !strings.Contains(refused.Reason, "HTTPS") {
		t.Fatalf("DownloadFile() redirected to HTTP = %v, want refused for not being HTTPS", err)
	}
	if strings.Contains(err.Error(), githubtest.SignatureMarker) {
		t.Errorf("the error %q shows the redirect's query", err)
	}
}

// TestRedirectHeaders checks what a download's redirect carries: no
// Referer with the previous link, and no token.
func TestRedirectHeaders(t *testing.T) {
	var got []http.Header
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Header.Clone())
		_, _ = w.Write([]byte("file"))
	}))
	defer target.Close()
	srv := redirectTo(t, target.URL+"/file")
	c := clientFor(t, srv, host(t, target.URL))
	if err := c.DownloadFile(t.Context(), "/file?sig="+githubtest.SignatureMarker, 4, t.TempDir(), "download"); err != nil {
		t.Fatalf("DownloadFile() through a redirect = %v", err)
	}
	if len(got) != 1 || got[0].Get("Referer") != "" || got[0].Get("Authorization") != "" {
		t.Errorf("the redirect carried %v, want one request with no Referer and no token", got)
	}
}

// TestErrorsHideQueries checks the errors that quote links.
func TestErrorsHideQueries(t *testing.T) {
	// Locations Go can't read, which it quotes as they came: absolute,
	// relative, from "//", or with a space.
	for _, loc := range []string{
		"https://other.example/%zz?sig=" + githubtest.SignatureMarker,
		"/x%zz?sig=" + githubtest.SignatureMarker,
		"//user:" + githubtest.SignatureMarker + "@h.example/%zz?sig=1",
		"https://other.example/p%zz?a=1 sig=" + githubtest.SignatureMarker,
	} {
		_, err := clientFor(t, redirectTo(t, loc)).API(t.Context(), "/x", nil)
		if err == nil || strings.Contains(err.Error(), githubtest.SignatureMarker) {
			t.Errorf("API() redirected to %q = %v, want an error without the link's query or user", loc, err)
		}
	}
}

// TestNetErrorCause checks that a network failure keeps its cause behind the
// redacted text, so callers can tell being offline from a server that
// doesn't answer properly.
func TestNetErrorCause(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	defer srv.Close()
	c := New(Options{Hosts: Hosts{API: host(t, srv.URL)}}) // the system's certificates: the test server's isn't among them
	_, err := c.API(t.Context(), "/x?sig="+githubtest.SignatureMarker, nil)
	var cert *tls.CertificateVerificationError
	var ne *NetError
	if !errors.As(err, &cert) || !errors.As(err, &ne) || strings.Contains(err.Error(), githubtest.SignatureMarker) {
		t.Errorf("API() with an unknown certificate = %v (%T), want a NetError with the certificate error behind it", err, err)
	}

	l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	_, err = New(Options{Hosts: Hosts{API: addr}}).API(t.Context(), "/x", nil)
	var op *net.OpError
	if !errors.As(err, &op) || op.Op != "dial" {
		t.Errorf("API() with nothing listening = %v, want a dial error behind it", err)
	}
}

// TestRedirectBodyStalls checks a redirect whose body stops arriving: Go's
// client reads it before following the redirect, so the stall limit must
// cover it too.
func TestRedirectBodyStalls(t *testing.T) {
	for _, target := range []string{"https://h.example/x", "http://h.example/x"} {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Location", target)
			w.Header().Set("Content-Length", "100")
			w.WriteHeader(http.StatusFound)
			_, _ = w.Write([]byte("abc"))
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		}))
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		start := time.Now()
		_, err := clientFor(t, srv).API(ctx, "/x", nil)
		cancel()
		srv.Close()
		if !errors.Is(err, ErrStalled) || errors.Is(err, context.Canceled) || time.Since(start) > 3*time.Second {
			t.Errorf("API(), a redirect to %s whose body stalls, = %v after %v, want ErrStalled, not a stop", target, err, time.Since(start))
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

// TestFreeBytes checks the unit of the free block count: the fragment size,
// the block size only without one.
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

// TestGitHubHosts pins the hosts relup may use: release files start at the
// API and may be redirected only to the two asset hosts, never to
// github.com.
func TestGitHubHosts(t *testing.T) {
	want := Hosts{
		API:       "api.github.com",
		Downloads: []string{"release-assets.githubusercontent.com", "objects.githubusercontent.com"},
	}
	if diff := cmp.Diff(want, GitHub()); diff != "" {
		t.Errorf("GitHub() differs (-want +got):\n%s", diff)
	}
}
