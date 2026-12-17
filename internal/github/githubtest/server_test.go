package githubtest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// answer is what a test reads from one request.
type answer struct {
	status int
	header http.Header
	body   []byte
}

// get sends a GET to the server's path with GitHub's Accept header and the
// extra headers given as name, value pairs.
func get(t *testing.T, s *Server, path string, headers ...string) answer {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", AcceptJSON)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	client := s.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("GET %s: reading: %v", path, err)
	}
	return answer{resp.StatusCode, resp.Header, body}
}

func decode[T any](t *testing.T, a answer) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(a.body, &v); err != nil {
		t.Fatalf("decoding %q: %v", a.body, err)
	}
	return v
}

// keepass is a repository with three releases (one a draft) and a file.
func keepass() Repo {
	return Repo{
		ID: 52733423, Owner: "keepassxreboot", Name: "keepassxc",
		FormerNames: []string{"keepassx/keepassxc"},
		Releases: []Release{
			{ID: 3, TagName: "2.8.1", Draft: true},
			{
				ID: 2, TagName: "2.8.0", Immutable: true,
				PublishedAt: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC),
				Assets: []Asset{
					{ID: 20, Name: "KeePassXC-2.8.0-x86_64.AppImage", Data: []byte("appimage")},
					{ID: 21, Name: "old.sig", Data: []byte("sig"), NoDigest: true},
				},
			},
			{ID: 1, TagName: "2.7.10"},
		},
	}
}

func TestRepo(t *testing.T) {
	s := NewServer(t)
	s.AddRepo(keepass())

	for _, path := range []string{"/repositories/52733423", "/repos/keepassxreboot/keepassxc", "/repos/KeePassXReboot/KeePassXC"} {
		a := get(t, s, path)
		if a.status != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, a.status)
		}
		got := decode[struct {
			ID       int64  `json:"id"`
			FullName string `json:"full_name"`
			Owner    struct {
				Login string `json:"login"`
			} `json:"owner"`
		}](t, a)
		if got.ID != 52733423 || got.FullName != "keepassxreboot/keepassxc" || got.Owner.Login != "keepassxreboot" {
			t.Errorf("GET %s = %+v, want KeePassXC by its current name", path, got)
		}
	}

	a := get(t, s, "/repos/keepassx/keepassxc/releases")
	if want := s.URL + "/repositories/52733423/releases"; a.status != http.StatusMovedPermanently || a.header.Get("Location") != want {
		t.Errorf("GET by a former name = %d to %q, want 301 to %q", a.status, a.header.Get("Location"), want)
	}
	for _, path := range []string{"/repositories/1", "/repositories/x", "/repos/nosuch/repo", "/nosuch"} {
		if a := get(t, s, path); a.status != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, a.status)
		}
	}
}

type releaseJSON struct {
	TagName   string `json:"tag_name"`
	Immutable bool   `json:"immutable"`
	HTMLURL   string `json:"html_url"`
	Assets    []struct {
		Name   string `json:"name"`
		Size   int    `json:"size"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

func TestReleases(t *testing.T) {
	s := NewServer(t)
	s.AddRepo(keepass())
	got := decode[[]releaseJSON](t, get(t, s, "/repositories/52733423/releases"))
	if len(got) != 2 || got[0].TagName != "2.8.0" || got[1].TagName != "2.7.10" {
		t.Fatalf("the releases are %+v, want 2.8.0 and 2.7.10 (no draft)", got)
	}
	r := got[0]
	if !r.Immutable || r.HTMLURL != "https://github.com/keepassxreboot/keepassxc/releases/tag/2.8.0" {
		t.Errorf("release 2.8.0 = %+v, want immutable, with its github.com address", r)
	}
	sum := sha256.Sum256([]byte("appimage"))
	if a, want := r.Assets[0], "sha256:"+hex.EncodeToString(sum[:]); a.Size != 8 || a.Digest != want {
		t.Errorf("the AppImage = %+v, want size 8 and digest %s", a, want)
	}
	if a := r.Assets[1]; a.Digest != "" {
		t.Errorf("the old file's digest = %q, want none", a.Digest)
	}

	// The file's API address redirects to the asset server, with a
	// signature in the query, and downloads there; the redirect counts
	// against the rate limit, the asset server doesn't.
	s.SetRateLimit(1, time.Now())
	resp := download(t, s, AssetPath(52733423, 20))
	if resp.status != http.StatusOK || string(resp.body) != "appimage" {
		t.Errorf("downloading the AppImage = %d %q, want 200 %q", resp.status, resp.body, "appimage")
	}
	reqs := s.Requests()
	if len(reqs) < 2 {
		t.Fatalf("Requests() = %+v, want the release list and the download", reqs)
	}
	api, assets := reqs[len(reqs)-2], reqs[len(reqs)-1]
	if api.Server != "api" || api.Status != http.StatusFound || assets.Server != "assets" || assets.Query != "X-Amz-Signature="+SignatureMarker {
		t.Errorf("the download's requests = %+v, %+v; want a 302 on the API, then assets with the signature", api, assets)
	}
	if a := download(t, s, AssetPath(52733423, 20)); a.status != http.StatusForbidden {
		t.Errorf("a download past the rate limit = %d, want 403", a.status)
	}
}

// download sends a GET for a release file's API address as relup does,
// following the redirect to the asset server.
func download(t *testing.T, s *Server, path string) answer {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := s.Client().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("GET %s: reading: %v", path, err)
	}
	return answer{resp.StatusCode, resp.Header, body}
}

// TestAssetByID checks a release file's API address as GitHub answers it
// (checked live, 2026-12-16): only under its own repository, a file gone
// or uploaded again (a new ID) is 404, and without the octet-stream Accept
// the answer is the file's details.
func TestAssetByID(t *testing.T) {
	s := NewServer(t)
	s.AddRepo(keepass())
	s.AddRepo(Repo{ID: 9, Owner: "other", Name: "repo"})
	for _, path := range []string{AssetPath(9, 20), AssetPath(52733423, 99)} {
		if a := download(t, s, path); a.status != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", path, a.status)
		}
	}
	a := get(t, s, AssetPath(52733423, 20))
	got := decode[struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}](t, a)
	if a.status != http.StatusOK || got.ID != 20 || got.Name != "KeePassXC-2.8.0-x86_64.AppImage" {
		t.Errorf("GET %s as JSON = %d %+v, want the file's details", AssetPath(52733423, 20), a.status, got)
	}
}

func TestReleasePages(t *testing.T) {
	s := NewServer(t)
	repo := Repo{ID: 7, Owner: "o", Name: "r"}
	for i := range 5 {
		repo.Releases = append(repo.Releases, Release{ID: int64(i), TagName: fmt.Sprintf("v%d", 5-i)})
	}
	s.AddRepo(repo)
	base := s.URL + "/repositories/7/releases"
	tests := []struct {
		query    string
		wantTags []string
		wantLink string
	}{
		{"", []string{"v5", "v4", "v3", "v2", "v1"}, ""},
		{"?per_page=2", []string{"v5", "v4"}, fmt.Sprintf(`<%s?per_page=2&page=2>; rel="next", <%s?per_page=2&page=3>; rel="last"`, base, base)},
		{"?per_page=2&page=2", []string{"v3", "v2"}, fmt.Sprintf(`<%s?per_page=2&page=3>; rel="next", <%s?per_page=2&page=3>; rel="last", <%s?per_page=2&page=1>; rel="first", <%s?per_page=2&page=1>; rel="prev"`, base, base, base, base)},
		{"?per_page=2&page=3", []string{"v1"}, fmt.Sprintf(`<%s?per_page=2&page=1>; rel="first", <%s?per_page=2&page=2>; rel="prev"`, base, base)},
		{"?per_page=2&page=9", nil, fmt.Sprintf(`<%s?per_page=2&page=1>; rel="first", <%s?per_page=2&page=8>; rel="prev"`, base, base)},
	}
	for _, tt := range tests {
		a := get(t, s, "/repositories/7/releases"+tt.query)
		var tags []string
		for _, r := range decode[[]releaseJSON](t, a) {
			tags = append(tags, r.TagName)
		}
		if diff := cmp.Diff(tt.wantTags, tags); diff != "" {
			t.Errorf("releases%s differ (-want +got):\n%s", tt.query, diff)
		}
		if got := a.header.Get("Link"); got != tt.wantLink {
			t.Errorf("releases%s Link = %q, want %q", tt.query, got, tt.wantLink)
		}
	}
}

// TestConditionalRequests checks the ETags: an unchanged answer is 304, a
// changed one or another Accept header gets a full answer, and a 304 costs
// a request without a token but not with one.
func TestConditionalRequests(t *testing.T) {
	s := NewServer(t)
	s.AddRepo(keepass())
	s.SetToken("secret")
	s.SetRateLimit(10, time.Unix(1800000000, 0))
	const path = "/repositories/52733423/releases"

	first := get(t, s, path)
	etag := first.header.Get("ETag")
	if first.status != http.StatusOK || etag == "" {
		t.Fatalf("GET = %d with ETag %q, want 200 with one", first.status, etag)
	}
	remaining := func(a answer) string { return a.header.Get("X-RateLimit-Remaining") }
	if got := remaining(first); got != "9" {
		t.Errorf("after one request X-RateLimit-Remaining = %s, want 9", got)
	}

	if a := get(t, s, path, "If-None-Match", etag); a.status != http.StatusNotModified || len(a.body) != 0 || remaining(a) != "8" {
		t.Errorf("unchanged, no token = %d %q, remaining %s; want 304, empty, 8", a.status, a.body, remaining(a))
	}
	if a := get(t, s, path, "If-None-Match", etag, "Authorization", "Bearer secret"); a.status != http.StatusNotModified || remaining(a) != "8" {
		t.Errorf("unchanged, with a token = %d, remaining %s; want 304, 8 (free)", a.status, remaining(a))
	}
	if a := get(t, s, path, "If-None-Match", etag, "Accept", "application/json"); a.status != http.StatusOK {
		t.Errorf("unchanged, another Accept header = %d, want 200", a.status)
	}

	repo := keepass()
	repo.Releases[1].Assets[0].Data = []byte("changed")
	s.AddRepo(repo)
	if a := get(t, s, path, "If-None-Match", etag, "Authorization", "Bearer secret"); a.status != http.StatusOK || a.header.Get("ETag") == etag {
		t.Errorf("changed = %d with ETag %q, want 200 with a new one", a.status, a.header.Get("ETag"))
	}

	// Each request was recorded with its headers.
	reqs := s.Requests()
	if len(reqs) != 5 {
		t.Fatalf("Requests() holds %d, want 5", len(reqs))
	}
	if r := reqs[1]; r.IfNoneMatch != etag || r.Accept != AcceptJSON || r.Authorization != "" || r.Status != 304 {
		t.Errorf("the second request was recorded as %+v", r)
	}
	if r := reqs[2]; r.Authorization != "Bearer secret" {
		t.Errorf("the third request's Authorization was recorded as %q", r.Authorization)
	}
}

func TestRateLimit(t *testing.T) {
	s := NewServer(t)
	s.AddRepo(keepass())
	reset := time.Unix(1800000000, 0)
	s.SetRateLimit(1, reset)

	if a := get(t, s, "/repositories/52733423"); a.status != http.StatusOK {
		t.Fatalf("the last request = %d, want 200", a.status)
	}
	a := get(t, s, "/repositories/52733423")
	if a.status != http.StatusForbidden || a.header.Get("X-RateLimit-Remaining") != "0" || a.header.Get("X-RateLimit-Reset") != "1800000000" || a.header.Get("X-RateLimit-Limit") != "60" {
		t.Errorf("over the limit = %d, headers %v; want 403, remaining 0, reset 1800000000, limit 60", a.status, a.header)
	}
	rl := decode[struct {
		Rate struct {
			Remaining int   `json:"remaining"`
			Reset     int64 `json:"reset"`
		} `json:"rate"`
	}](t, get(t, s, "/rate_limit"))
	if rl.Rate.Remaining != 0 || rl.Rate.Reset != 1800000000 {
		t.Errorf("/rate_limit = %+v, want 0 left, reset 1800000000", rl.Rate)
	}

	s.SetRateLimit(-1, time.Time{})
	s.SetSecondaryLimit(1, 30*time.Second)
	a = get(t, s, "/repositories/52733423")
	if a.status != http.StatusForbidden || a.header.Get("Retry-After") != "30" || a.header.Get("X-RateLimit-Remaining") != "" {
		t.Errorf("the secondary limit = %d, headers %v; want 403, Retry-After 30, no remaining count", a.status, a.header)
	}
	if a := get(t, s, "/repositories/52733423"); a.status != http.StatusOK {
		t.Errorf("after the secondary limit = %d, want 200", a.status)
	}
}

func TestToken(t *testing.T) {
	s := NewServer(t)
	s.AddRepo(keepass())
	s.SetToken("secret")
	s.SetRateLimit(100, time.Time{})
	for _, auth := range []string{"Bearer secret", "token secret"} {
		if a := get(t, s, "/repositories/52733423", "Authorization", auth); a.status != http.StatusOK || a.header.Get("X-RateLimit-Limit") != "5000" {
			t.Errorf("with %q = %d, limit %s; want 200, 5000", auth, a.status, a.header.Get("X-RateLimit-Limit"))
		}
	}
	for _, auth := range []string{"Bearer wrong", "Bearer", "secret"} {
		if a := get(t, s, "/repositories/52733423", "Authorization", auth); a.status != http.StatusUnauthorized {
			t.Errorf("with %q = %d, want 401", auth, a.status)
		}
	}
}

func TestFaults(t *testing.T) {
	s := NewServer(t)
	s.AddRepo(keepass())

	s.FailNext(2, http.StatusBadGateway)
	for range 2 {
		if a := get(t, s, "/repositories/52733423"); a.status != http.StatusBadGateway {
			t.Errorf("a failing request = %d, want 502", a.status)
		}
	}
	if a := get(t, s, "/repositories/52733423"); a.status != http.StatusOK {
		t.Errorf("after the failures = %d, want 200", a.status)
	}

	s.DropNext(1)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, s.URL+"/repositories/52733423", nil)
	if err != nil {
		t.Fatal(err)
	}
	// A new connection: on a reused one, the client would send it again.
	fresh := &http.Client{Transport: s.Client().Transport.(*http.Transport).Clone()}
	if resp, err := fresh.Do(req); err == nil {
		_ = resp.Body.Close()
		t.Errorf("a dropped request answered %d, want an error", resp.StatusCode)
	}
	if a := get(t, s, "/repositories/52733423"); a.status != http.StatusOK {
		t.Errorf("after the dropped one = %d, want 200", a.status)
	}

	s.FailAssetsNext(1, http.StatusForbidden)
	before := len(s.Requests())
	if a := download(t, s, AssetPath(52733423, 20)); a.status != http.StatusForbidden || a.header.Get("X-RateLimit-Remaining") != "" {
		t.Errorf("a download the asset server fails = %d, limit headers %v; want 403 without them", a.status, a.header)
	}
	reqs := s.Requests()[before:]
	if len(reqs) != 2 || reqs[0].Server != "api" || reqs[0].Status != http.StatusFound || reqs[1].Server != "assets" {
		t.Errorf("the requests = %+v, want the API's redirect, then the asset server's failure", reqs)
	}
	if a := download(t, s, AssetPath(52733423, 20)); a.status != http.StatusOK {
		t.Errorf("after the asset server's failure = %d, want 200", a.status)
	}
}

func TestDelay(t *testing.T) {
	s := NewServer(t)
	s.AddRepo(keepass())
	s.SetDelay(time.Minute)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/repositories/52733423", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := s.Client().Do(req)
	if err == nil {
		_ = resp.Body.Close()
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a slow answer with a 100 ms limit = %v, want the deadline", err)
	}
}

// TestDelayAfter checks that SetDelayAfter answers the first requests at
// once and delays the next, and that Started counts a request still
// waiting.
func TestDelayAfter(t *testing.T) {
	s := NewServer(t)
	s.AddRepo(keepass())
	s.SetDelayAfter(1, time.Minute)
	get := func(ctx context.Context) error {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+"/repositories/52733423", nil)
		if err != nil {
			return err
		}
		resp, err := s.Client().Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
		return err
	}
	if err := get(t.Context()); err != nil {
		t.Fatalf("the first request = %v, want an answer at once", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- get(ctx) }()
	for deadline := time.Now().Add(5 * time.Second); s.Started() < 2; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("Started() = %d, want 2", s.Started())
		}
	}
	select {
	case err := <-done:
		t.Fatalf("the second request = %v before it was stopped, want it delayed", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("the second request, stopped = %v, want context.Canceled", err)
	}
}

// TestStalledDownload checks that a stalled download sends its first bytes
// and then nothing, until the client gives up, and that the server still
// shuts down.
func TestStalledDownload(t *testing.T) {
	s := NewServer(t)
	repo := keepass()
	s.AddRepo(repo)
	s.StallDownloads(3)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL+AssetPath(repo.ID, repo.Releases[1].Assets[0].ID), nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Accept", "application/octet-stream")
	resp, err := s.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	buf := make([]byte, 3)
	if _, err := io.ReadFull(resp.Body, buf); err != nil || string(buf) != "app" {
		t.Fatalf("the first bytes = %q, %v; want %q", buf, err, "app")
	}
	read := make(chan error, 1)
	go func() {
		_, err := resp.Body.Read(make([]byte, 1))
		read <- err
	}()
	select {
	case err := <-read:
		t.Fatalf("the stalled download sent more (%v)", err)
	case <-time.After(200 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-read:
		if err == nil {
			t.Error("the stalled read ended without an error when the client gave up")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the read didn't end when the client gave up")
	}
}
