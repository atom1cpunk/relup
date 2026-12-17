package github

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/store"
)

const testToken = "github_pat_test"

var day1 = time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

type fake struct {
	s     *githubtest.Server
	f     *fetch.Client
	cache *store.Cache
}

func newFake(t *testing.T) fake {
	t.Helper()
	s := githubtest.NewServer(t)
	s.SetToken(testToken)
	s.AddRepo(fake{}.repo())
	u, _ := url.Parse(s.URL)
	assets, _ := url.Parse(s.AssetsURL)
	f := fetch.New(fetch.Options{
		Hosts:     fetch.Hosts{API: u.Host, Downloads: []string{assets.Host}},
		Token:     testToken,
		UserAgent: "relup-test",
		RootCAs:   s.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
	})
	return fake{s, f, store.NewCache(filepath.Join(t.TempDir(), "github"))}
}

// repo is the fake's repository, as newFake adds it.
func (fake) repo() githubtest.Repo {
	return githubtest.Repo{
		ID: 52733423, Owner: "keepassxreboot", Name: "keepassxc", FormerNames: []string{"keepassx/keepassxc"},
		Releases: []githubtest.Release{
			{ID: 3, TagName: "2.8.1", Draft: true},
			{ID: 2, TagName: "2.8.0", Immutable: true, PublishedAt: day1, Assets: []githubtest.Asset{
				{ID: 20, Name: "KeePassXC-2.8.0-x86_64.AppImage", Data: []byte("x"), UploadedAt: day1.Add(48 * time.Hour)},
				{ID: 21, Name: "KeePassXC-2.8.0-x86_64.AppImage.sig", Data: []byte("s")},
			}},
			{ID: 1, TagName: "2.7.10", Prerelease: true},
		},
	}
}

func (fk fake) session(now time.Time, maxAge time.Duration) *Session {
	s := NewSession(fk.f, fk.cache, now, maxAge)
	s.secondaryWait = 0
	return s
}

func TestReleases(t *testing.T) {
	fk := newFake(t)
	s := fk.session(day1, 0)
	releases, more, from, err := s.Releases(t.Context(), 52733423, 1)
	if err != nil {
		t.Fatalf("Releases() returned error %v", err)
	}
	if len(releases) != 2 || more || from.Problem != nil || !from.Saved.Equal(day1) {
		t.Fatalf("Releases() = %d releases, more %v, %+v; want 2 (no draft), no more, fresh", len(releases), more, from)
	}
	r := releases[0]
	if r.Tag != "2.8.0" || !r.Immutable || !r.Published.Equal(day1) || r.Owner != "keepassxreboot" || r.Repo != "keepassxc" {
		t.Errorf("the first release = %+v", r)
	}
	if a := r.Assets[0]; a.Name != "KeePassXC-2.8.0-x86_64.AppImage" || a.Size != 1 || a.Digest == "" || a.ID != 20 {
		t.Errorf("its file = %+v", a)
	}
	// Each file's upload time, a late one too (6b.6).
	if got, want := r.Assets[0].Uploaded, day1.Add(48*time.Hour); !got.Equal(want) {
		t.Errorf("the AppImage's upload time = %v, want %v", got, want)
	}
	if got := r.Assets[1].Uploaded; !got.Equal(day1) {
		t.Errorf("the signature's upload time = %v, want %v", got, day1)
	}
	if !releases[1].Prerelease {
		t.Errorf("2.7.10 isn't marked a pre-release")
	}
	// Asked again in the same action: no new request.
	if _, _, _, err := s.Releases(t.Context(), 52733423, 1); err != nil {
		t.Fatal(err)
	}
	if n := len(fk.s.Requests()); n != 1 {
		t.Errorf("two asks in one session made %d requests, want 1", n)
	}
}

// TestConditional checks that a later action asks with the saved ETag and
// takes GitHub's 304, and that a young saved answer is reused when allowed.
func TestConditional(t *testing.T) {
	fk := newFake(t)
	if _, _, _, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1); err != nil {
		t.Fatal(err)
	}
	later := day1.Add(10 * time.Minute)
	releases, _, from, err := fk.session(later, 0).Releases(t.Context(), 52733423, 1)
	if err != nil || len(releases) != 2 || !from.Saved.Equal(later) {
		t.Fatalf("Releases() the second time = %d, %+v, %v; want 2, confirmed now", len(releases), from, err)
	}
	reqs := fk.s.Requests()
	if len(reqs) != 2 || reqs[1].IfNoneMatch == "" || reqs[1].Status != http.StatusNotModified {
		t.Errorf("the second request = %+v; want a conditional request answered 304", reqs[len(reqs)-1])
	}
	// With a maximum age: no request while the saved answer is young.
	if _, _, from, err := fk.session(later.Add(30*time.Minute), time.Hour).Releases(t.Context(), 52733423, 1); err != nil || !from.Saved.Equal(later) {
		t.Errorf("Releases() within the maximum age = %+v, %v; want the saved answer", from, err)
	}
	if n := len(fk.s.Requests()); n != 2 {
		t.Errorf("a young saved answer made a request (%d in all, want 2)", n)
	}
}

func TestRateLimit(t *testing.T) {
	fk := newFake(t)
	if _, _, _, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1); err != nil {
		t.Fatal(err)
	}
	reset := time.Unix(1800000000, 0)
	fk.s.SetRateLimit(0, reset)
	s := fk.session(day1.Add(time.Hour), 0)
	releases, _, from, err := s.Releases(t.Context(), 52733423, 1)
	var rl *RateLimitError
	if err != nil || len(releases) != 2 || !errors.As(from.Problem, &rl) || !rl.Reset.Equal(reset) || !from.Saved.Equal(day1) {
		t.Fatalf("Releases() at the limit = %d, %+v, %v; want the saved answer, its age and the reset", len(releases), from, err)
	}
	// No saved answer: the limit is the error, and no new request starts.
	before := len(fk.s.Requests())
	if _, _, err := s.RepoByID(t.Context(), 52733423); !errors.As(err, &rl) {
		t.Errorf("RepoByID() at the limit with nothing saved = %v, want a RateLimitError", err)
	}
	if n := len(fk.s.Requests()); n != before {
		t.Errorf("a request started after the limit was reached (%d, want %d)", n, before)
	}
	if !s.Limited() {
		t.Error("Limited() = false after the limit was reached")
	}
	if fk.session(day1, 0).Limited() {
		t.Error("Limited() = true for a new session")
	}
}

// TestUnreadableAnswerForgotten checks that a saved answer that can't be
// read is dropped: the next session asks GitHub afresh rather than being
// told it's unchanged and reading the same answer again.
func TestUnreadableAnswerForgotten(t *testing.T) {
	fk := newFake(t)
	if _, _, _, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1); err != nil {
		t.Fatal(err)
	}
	path := "/repositories/52733423/releases?per_page=100&page=1"
	saved, ok := fk.cache.Get(path)
	if !ok {
		t.Fatalf("nothing saved for %s", path)
	}
	saved.Body = []byte("not JSON")
	if err := fk.cache.Put(path, saved); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1); err == nil {
		t.Fatal("Releases() with an unreadable saved answer = nil error")
	}
	releases, _, _, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1)
	if err != nil || len(releases) != 2 {
		t.Errorf("Releases() after an unreadable answer = %d, %v; want GitHub asked afresh", len(releases), err)
	}
}

func TestSecondaryLimit(t *testing.T) {
	fk := newFake(t)
	fk.s.SetSecondaryLimit(1, 0)
	if _, _, _, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1); err != nil {
		t.Errorf("Releases() after one secondary limit = %v, want success on the retry", err)
	}
	fk.s.SetSecondaryLimit(2, 0)
	_, _, err := fk.session(day1, 0).RepoByID(t.Context(), 52733423)
	var rl *RateLimitError
	if !errors.As(err, &rl) || !rl.Reset.IsZero() {
		t.Errorf("RepoByID() refused twice = %v, want a RateLimitError with no reset time", err)
	}
}

func TestTokenRejected(t *testing.T) {
	fk := newFake(t)
	fk.s.SetToken("another")
	s := fk.session(day1, 0)
	if _, _, _, err := s.Releases(t.Context(), 52733423, 1); err != nil {
		t.Fatalf("Releases() with a rejected token = %v, want success without it", err)
	}
	if !s.TokenRejected() {
		t.Error("TokenRejected() = false, want true")
	}
	if _, _, err := s.RepoByID(t.Context(), 52733423); err != nil {
		t.Fatal(err)
	}
	reqs := fk.s.Requests()
	if len(reqs) != 3 || reqs[0].Status != 401 || reqs[1].Authorization != "" || reqs[2].Authorization != "" {
		t.Errorf("the requests = %+v; want a 401, then the rest without the token", reqs)
	}
}

func TestOffline(t *testing.T) {
	fk := newFake(t)
	if _, _, _, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1); err != nil {
		t.Fatal(err)
	}
	// A port nothing listens on.
	l, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()
	offline := fetch.New(fetch.Options{Hosts: fetch.Hosts{API: addr}})
	s := NewSession(offline, fk.cache, day1.Add(time.Hour), 0)
	releases, _, from, err := s.Releases(t.Context(), 52733423, 1)
	var un *UnavailableError
	if err != nil || len(releases) != 2 || !errors.As(from.Problem, &un) || !un.Offline {
		t.Errorf("Releases() offline = %d, %+v, %v; want the saved answer, offline", len(releases), from, err)
	}
	if _, _, err := s.RepoByID(t.Context(), 1); !errors.As(err, &un) {
		t.Errorf("RepoByID() offline with nothing saved = %v, want an UnavailableError", err)
	}
}

// TestNotOfflineOnCertificate checks that a certificate that doesn't
// verify, which may mean the connection is intercepted, is GitHub not
// answering properly, not "offline" (review of S2.3).
func TestNotOfflineOnCertificate(t *testing.T) {
	fk := newFake(t)
	if _, _, _, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1); err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(fk.s.URL)
	untrusting := fetch.New(fetch.Options{Hosts: fetch.Hosts{API: u.Host}}) // the system's certificates only
	_, _, from, err := NewSession(untrusting, fk.cache, day1.Add(time.Hour), 0).Releases(t.Context(), 52733423, 1)
	var un *UnavailableError
	if err != nil || !errors.As(from.Problem, &un) || un.Offline {
		t.Errorf("Releases() with a certificate that doesn't verify = %+v, %v; want GitHub not responding, not offline", from, err)
	}
}

func TestServerError(t *testing.T) {
	fk := newFake(t)
	if _, _, _, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1); err != nil {
		t.Fatal(err)
	}
	fk.s.FailNext(1, http.StatusBadGateway)
	_, _, from, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1)
	var un *UnavailableError
	if err != nil || !errors.As(from.Problem, &un) || un.Offline {
		t.Errorf("Releases() on a 502 = %+v, %v; want the saved answer, GitHub not responding", from, err)
	}
}

func TestRepo(t *testing.T) {
	fk := newFake(t)
	s := fk.session(day1, 0)
	for _, get := range []func() (Repo, From, error){
		func() (Repo, From, error) { return s.RepoByID(t.Context(), 52733423) },
		func() (Repo, From, error) { return s.RepoByName(t.Context(), "keepassxreboot", "keepassxc") },
		func() (Repo, From, error) { return s.RepoByName(t.Context(), "keepassx", "keepassxc") }, // renamed
	} {
		r, _, err := get()
		if err != nil || r.ID != 52733423 || r.Owner != "keepassxreboot" || r.Name != "keepassxc" {
			t.Errorf("the repository = %+v, %v; want KeePassXC under its current name", r, err)
		}
	}
	var nf *NotFoundError
	if _, _, err := s.RepoByName(t.Context(), "nosuch", "repo"); !errors.As(err, &nf) {
		t.Errorf("RepoByName() of a missing repository = %v, want a NotFoundError", err)
	}
	if _, _, err := s.RepoByName(t.Context(), "a/b", "c"); err == nil {
		t.Error("RepoByName() with a slash in the owner succeeded")
	}
}

func TestSavedOnly(t *testing.T) {
	fk := newFake(t)
	s := NewSession(nil, fk.cache, day1, 0)
	if _, _, _, err := s.Releases(t.Context(), 52733423, 1); !errors.Is(err, ErrNotChecked) {
		t.Errorf("Releases() with nothing saved and no client = %v, want ErrNotChecked", err)
	}
	if _, _, _, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1); err != nil {
		t.Fatal(err)
	}
	before := len(fk.s.Requests())
	releases, _, from, err := NewSession(nil, fk.cache, day1.Add(48*time.Hour), 0).Releases(t.Context(), 52733423, 1)
	if err != nil || len(releases) != 2 || !from.Saved.Equal(day1) || from.Problem != nil {
		t.Errorf("Releases() from saved answers only = %d, %+v, %v; want the saved answer", len(releases), from, err)
	}
	if n := len(fk.s.Requests()); n != before {
		t.Errorf("a session without a client made %d requests", n-before)
	}
}

// TestDownloadSwapped checks that a file deleted and uploaded again under
// the same name, after GitHub listed it, is never downloaded in its place:
// the new upload's bytes would be judged by the old one's upload time
// (6b.6). The listing here comes from a saved answer, as when the rate
// limit is reached (review of S3.1).
func TestDownloadSwapped(t *testing.T) {
	fk := newFake(t)
	releases, _, _, err := fk.session(day1, 0).Releases(t.Context(), 52733423, 1)
	if err != nil {
		t.Fatal(err)
	}
	listed := releases[0].Assets[0]
	data, err := fk.session(day1, 0).DownloadSmall(t.Context(), 52733423, listed)
	if err != nil || string(data) != "x" {
		t.Fatalf("DownloadSmall() of the listed file = %q, %v; want %q", data, err, "x")
	}

	// The file is uploaded again: same name and size, a new ID.
	repo := fk.repo()
	repo.Releases[1].Assets[0] = githubtest.Asset{ID: 99, Name: listed.Name, Data: []byte("y"), UploadedAt: day1.Add(30 * 24 * time.Hour)}
	fk.s.AddRepo(repo)
	s := fk.session(day1.Add(31*24*time.Hour), 365*24*time.Hour) // the saved listing is reused
	releases, _, from, err := s.Releases(t.Context(), 52733423, 1)
	if err != nil || !from.Saved.Equal(day1) || releases[0].Assets[0].ID != listed.ID {
		t.Fatalf("Releases() = %+v, %v; want the saved listing", from, err)
	}
	dir := t.TempDir()
	err = s.DownloadFile(t.Context(), 52733423, releases[0].Assets[0], dir, "download.AppImage")
	if !errors.Is(err, ErrAssetGone) {
		t.Errorf("DownloadFile() of a file uploaded again = %v, want ErrAssetGone", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("DownloadFile() left %v", entries)
	}
	if _, err := s.DownloadSmall(t.Context(), 52733423, releases[0].Assets[0]); !errors.Is(err, ErrAssetGone) {
		t.Errorf("DownloadSmall() of a file uploaded again = %v, want ErrAssetGone", err)
	}
}

// TestDownloadOtherRepository checks that a file is downloaded only from
// the repository it was listed in.
func TestDownloadOtherRepository(t *testing.T) {
	fk := newFake(t)
	fk.s.AddRepo(githubtest.Repo{ID: 5, Owner: "other", Name: "repo"})
	a := Asset{ID: 20, Name: "KeePassXC-2.8.0-x86_64.AppImage", Size: 1}
	if _, err := fk.session(day1, 0).DownloadSmall(t.Context(), 5, a); !errors.Is(err, ErrAssetGone) {
		t.Errorf("DownloadSmall() of another repository's file = %v, want ErrAssetGone", err)
	}
}

// TestDownloadLimits checks that a download, an API request, meets the
// rate limits and a rejected token as every other one does (3b).
func TestDownloadLimits(t *testing.T) {
	a := Asset{ID: 20, Name: "KeePassXC-2.8.0-x86_64.AppImage", Size: 1}
	t.Run("the rate limit", func(t *testing.T) {
		fk := newFake(t)
		reset := time.Unix(1800000000, 0)
		fk.s.SetRateLimit(0, reset)
		s := fk.session(day1, 0)
		_, err := s.DownloadSmall(t.Context(), 52733423, a)
		var rl *RateLimitError
		if !errors.As(err, &rl) || !rl.Reset.Equal(reset) || !s.Limited() {
			t.Fatalf("DownloadSmall() at the limit = %v, want a RateLimitError with the reset", err)
		}
		before := len(fk.s.Requests())
		if err := s.DownloadFile(t.Context(), 52733423, a, t.TempDir(), "download"); !errors.As(err, &rl) {
			t.Errorf("DownloadFile() after the limit = %v, want a RateLimitError", err)
		}
		if n := len(fk.s.Requests()); n != before {
			t.Errorf("a download started after the limit was reached (%d requests, want %d)", n, before)
		}
	})
	t.Run("the secondary limit", func(t *testing.T) {
		fk := newFake(t)
		fk.s.SetSecondaryLimit(1, 0)
		dir := t.TempDir()
		if err := fk.session(day1, 0).DownloadFile(t.Context(), 52733423, a, dir, "download"); err != nil {
			t.Errorf("DownloadFile() after one secondary limit = %v, want success on the retry", err)
		}
	})
	t.Run("a rejected token", func(t *testing.T) {
		fk := newFake(t)
		fk.s.SetToken("another")
		s := fk.session(day1, 0)
		data, err := s.DownloadSmall(t.Context(), 52733423, a)
		if err != nil || string(data) != "x" || !s.TokenRejected() {
			t.Fatalf("DownloadSmall() with a rejected token = %q, %v; want the file, without the token", data, err)
		}
		if reqs := fk.s.Requests(); len(reqs) != 3 || reqs[0].Status != 401 || reqs[1].Authorization != "" {
			t.Errorf("the requests = %+v; want a 401, then the download without the token", reqs)
		}
	})
	// An asset host's refusal is the download's own failure: GitHub's API
	// answered the redirect, so it's no rate limit, rejected token or
	// file gone, and the session goes on (review of S3.1's fixes).
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusTooManyRequests} {
		t.Run(fmt.Sprintf("the asset host answers %d", status), func(t *testing.T) {
			fk := newFake(t)
			fk.s.FailAssetsNext(1, status)
			s := fk.session(day1, 0)
			_, err := s.DownloadSmall(t.Context(), 52733423, a)
			var se *fetch.StatusError
			if !errors.As(err, &se) || se.Status != status || errors.Is(err, ErrAssetGone) {
				t.Fatalf("DownloadSmall() = %v, want the asset host's %d", err, status)
			}
			if s.Limited() || s.TokenRejected() {
				t.Errorf("after the asset host's %d: Limited() = %v, TokenRejected() = %v; want both false", status, s.Limited(), s.TokenRejected())
			}
			if n := len(fk.s.Requests()); n != 2 {
				t.Errorf("%d requests, want 2: the API's redirect and the asset host's answer, no retry", n)
			}
			before := len(fk.s.Requests())
			if _, _, from, err := s.Releases(t.Context(), 52733423, 1); err != nil || from.Problem != nil {
				t.Errorf("Releases() after the asset host's %d = %v, problem %v; want GitHub's answer", status, err, from.Problem)
			}
			if reqs := fk.s.Requests()[before:]; len(reqs) == 0 || reqs[0].Authorization == "" {
				t.Errorf("Releases() after the asset host's %d sent %+v, want a request with the token", status, reqs)
			}
		})
	}
	t.Run("a session that only reads", func(t *testing.T) {
		fk := newFake(t)
		if _, err := NewSession(nil, fk.cache, day1, 0).DownloadSmall(t.Context(), 52733423, a); err == nil {
			t.Error("DownloadSmall() in a session without a client succeeded")
		}
	})
}
