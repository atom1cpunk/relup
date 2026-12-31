// Package github asks GitHub's API about repositories and their releases,
// and downloads release files, by repository ID, through relup's network
// rules (package fetch), with conditional requests against saved answers,
// and with GitHub's rate limits, a rejected token and being offline handled
// the same way everywhere: the saved answer, marked with its age and the
// reason, when there is one. Release files are downloaded by their ID,
// never by name, so the bytes are always those of the file whose details
// relup read.
package github

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/store"
)

// PerPage is how many releases a page holds.
const PerPage = 100

// secondaryWait is how long relup waits after GitHub's secondary limit when
// GitHub doesn't say.
const secondaryWait = time.Minute

// A Repo is a repository.
type Repo struct {
	ID          int64
	Owner, Name string
	Description string
	Archived    bool // the project says it isn't worked on any more
}

// A Release is a release, as GitHub lists it.
type Release struct {
	ID         int64
	Tag, Name  string
	Body       string
	Prerelease bool
	// Published is when the release was published; zero if GitHub didn't
	// say (only drafts, which are left out).
	Published time.Time
	// Owner and Repo are the repository's current names, read from the
	// release's address; empty if it couldn't be read.
	Owner, Repo string
	Assets      []Asset
}

// An Asset is a file of a release.
type Asset struct {
	// ID is GitHub's for this upload: a file uploaded again under the
	// same name gets a new one. Downloads go by it (Session.DownloadFile).
	ID     int64
	Name   string
	Size   int64
	Digest string // "sha256:…"; empty for files uploaded before GitHub kept digests
}

// From says where an answer came from.
type From struct {
	// Saved is when GitHub last confirmed the answer.
	Saved time.Time
	// Problem is why a saved answer was used instead of GitHub's: a
	// *RateLimitError or an *UnavailableError. nil when GitHub answered in
	// this action, or a young saved answer was reused by choice.
	Problem error
}

// A NotFoundError reports a repository GitHub doesn't have (or no longer).
type NotFoundError struct {
	What string
}

func (e *NotFoundError) Error() string { return e.What + " doesn't exist on GitHub" }

// A RateLimitError reports that GitHub's rate limit was reached.
type RateLimitError struct {
	// Reset is when GitHub's limit resets; zero for its secondary limit,
	// which says no time.
	Reset time.Time
}

func (e *RateLimitError) Error() string {
	if e.Reset.IsZero() {
		return "GitHub's rate limit was reached (too many requests too fast)"
	}
	return "GitHub's rate limit was reached until " + e.Reset.Local().Format("15:04")
}

// An UnavailableError reports that GitHub couldn't be asked: no connection
// (Offline), or GitHub not answering properly.
type UnavailableError struct {
	Offline bool
	Err     error
}

// OneAnswerFailed reports whether err is GitHub failing to answer one request,
// so that others may still work: not a rate limit, nor being offline.
func OneAnswerFailed(err error) bool {
	var u *UnavailableError
	return errors.As(err, &u) && !u.Offline
}

func (e *UnavailableError) Error() string {
	if e.Offline {
		cause := e.Err
		if u := (*url.Error)(nil); errors.As(cause, &u) {
			cause = u.Err // without the address asked for
		}
		return fmt.Sprintf("offline: %v", cause)
	}
	return fmt.Sprintf("GitHub isn't responding: %v", e.Err)
}

func (e *UnavailableError) Unwrap() error { return e.Err }

// A Session asks GitHub for one action, such as a check or an install: each
// request is made once in it, and once GitHub's rate limit is
// reached, no new request starts.
type Session struct {
	// Log is where requests and what goes wrong with them are logged; nil for
	// nowhere.
	Log   *store.Log
	fetch *fetch.Client
	cache *store.Cache
	now   time.Time
	// maxAge: saved answers younger than this are used without asking (an
	// automatic check without a token); 0 asks every time.
	maxAge        time.Duration
	secondaryWait time.Duration

	answers       map[string]answer
	limited       *RateLimitError
	tokenRejected bool
}

type answer struct {
	body []byte
	from From
}

// ErrNotChecked reports that a session that only reads saved answers has
// none for a request: GitHub hasn't been asked yet.
var ErrNotChecked = errors.New("not checked yet")

// NewSession returns a session asking through f, saving answers in cache.
// now is the action's time. With f nil the session only reads saved
// answers, whatever their age (list never asks GitHub).
func NewSession(f *fetch.Client, cache *store.Cache, now time.Time, maxAge time.Duration) *Session {
	return &Session{
		fetch: f, cache: cache, now: now, maxAge: maxAge,
		secondaryWait: secondaryWait,
		answers:       map[string]answer{},
	}
}

// TokenRejected reports whether GitHub rejected the token (401) in this
// session; the session went on without it.
func (s *Session) TokenRejected() bool { return s.tokenRejected }

// Limited reports whether a rate limit was reached in this session.
func (s *Session) Limited() bool { return s.limited != nil }

// get returns the answer for the API path.
func (s *Session) get(ctx context.Context, path string) ([]byte, From, error) {
	if a, ok := s.answers[path]; ok {
		return a.body, a.from, nil
	}
	saved, have := s.cache.Get(path)
	if s.fetch == nil {
		if !have {
			return nil, From{}, ErrNotChecked
		}
		return s.reuse(path, saved, nil)
	}
	if have && s.maxAge > 0 && s.now.Sub(saved.Saved) < s.maxAge {
		return s.reuse(path, saved, nil)
	}
	fallback := func(problem error) ([]byte, From, error) {
		if !have {
			return nil, From{}, problem
		}
		return s.reuse(path, saved, problem)
	}
	if s.limited != nil {
		return fallback(s.limited)
	}

	resp, err := s.ask(ctx, path, saved.ETag)
	if err != nil {
		if ctx.Err() != nil {
			return nil, From{}, err
		}
		s.Log.Printf("GitHub: %s: %v", shown(path), err)
		var rl *RateLimitError
		var un *UnavailableError
		if errors.As(err, &rl) || errors.As(err, &un) {
			return fallback(err)
		}
		return nil, From{}, err
	}
	switch resp.Status {
	case http.StatusOK:
		if err := s.cache.Put(path, store.Answer{ETag: resp.Header.Get("ETag"), Saved: s.now, Body: resp.Body}); err != nil {
			return nil, From{}, err
		}
		return s.keep(path, resp.Body, From{Saved: s.now})
	case http.StatusNotModified:
		if !have {
			return nil, From{}, &UnavailableError{Err: errors.New("GitHub said unchanged, but nothing was saved")}
		}
		saved.Saved = s.now
		if err := s.cache.Put(path, saved); err != nil {
			return nil, From{}, err
		}
		return s.keep(path, saved.Body, From{Saved: s.now})
	case http.StatusNotFound:
		s.Log.Printf("GitHub: %s doesn't exist", shown(path))
		return nil, From{}, &NotFoundError{What: path}
	default:
		s.Log.Printf("GitHub: %s: answer %d", shown(path), resp.Status)
		return fallback(&UnavailableError{Err: fmt.Errorf("answer %d", resp.Status)})
	}
}

// shown returns an API path without its query, for the log.
func shown(path string) string {
	path, _, _ = strings.Cut(path, "?")
	return path
}

// reuse answers with a saved answer; problem is why GitHub's own isn't used,
// if that wasn't by choice.
func (s *Session) reuse(path string, saved store.Answer, problem error) ([]byte, From, error) {
	s.Log.Debugf("GitHub: %s: using the answer saved %s", shown(path), saved.Saved.Local().Format(time.DateTime))
	return s.keep(path, saved.Body, From{Saved: saved.Saved, Problem: problem})
}

func (s *Session) keep(path string, body []byte, from From) ([]byte, From, error) {
	s.answers[path] = answer{body, from}
	return body, from, nil
}

// ask sends one API request, handling a rejected token and the rate
// limits.
func (s *Session) ask(ctx context.Context, path, etag string) (*fetch.APIResponse, error) {
	header := http.Header{}
	if etag != "" {
		header.Set("If-None-Match", etag)
	}
	var resp *fetch.APIResponse
	err := s.send(ctx, func(f *fetch.Client) (int, http.Header, error) {
		var err error
		resp, err = f.API(ctx, path, header)
		if err != nil {
			return 0, nil, s.unavailable(ctx, err)
		}
		s.Log.Debugf("GitHub: asked for %s: answer %d (requests left: %s)", shown(path), resp.Status, cmp.Or(resp.Header.Get("X-RateLimit-Remaining"), "not said"))
		return resp.Status, resp.Header, nil
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}

// send makes one request to GitHub's API with do, which returns the
// answer's status and headers, or an error that ends it. A rejected token
// is dropped for the rest of the run and the request sent again without
// it; a rate limit is returned as a *RateLimitError, after one more try
// for the secondary limit. Any other status is the caller's.
func (s *Session) send(ctx context.Context, do func(*fetch.Client) (int, http.Header, error)) error {
	status, header, err := do(s.fetch)
	if err != nil {
		return err
	}
	if status == http.StatusUnauthorized && !s.tokenRejected {
		// The token was rejected: on without it for the rest of the run.
		s.tokenRejected = true
		s.Log.Printf("GitHub: rejected the token; going on without it")
		s.fetch = s.fetch.WithoutToken()
		return s.send(ctx, do)
	}
	if status != http.StatusForbidden && status != http.StatusTooManyRequests {
		return nil
	}
	if header.Get("X-RateLimit-Remaining") == "0" {
		s.limited = &RateLimitError{Reset: resetTime(header)}
		return s.limited
	}
	// Any other 403 or 429 is the secondary limit: wait as GitHub says,
	// or a minute, then try once more.
	wait := s.secondaryWait
	if secs, err := strconv.Atoi(header.Get("Retry-After")); err == nil && secs >= 0 {
		wait = time.Duration(secs) * time.Second
	}
	s.Log.Printf("GitHub: too many requests too fast; waiting %v", wait)
	select {
	case <-ctx.Done():
		return context.Cause(ctx)
	case <-time.After(wait):
	}
	status, header, err = do(s.fetch)
	if err != nil {
		return err
	}
	if status == http.StatusForbidden || status == http.StatusTooManyRequests {
		s.limited = &RateLimitError{Reset: resetTime(header)}
		if header.Get("X-RateLimit-Remaining") != "0" {
			s.limited.Reset = time.Time{} // never shown with a time
		}
		return s.limited
	}
	return nil
}

// ErrAssetGone reports a release file GitHub no longer has under the ID it
// listed: removed, or uploaded again (which gives it a new ID).
var ErrAssetGone = errors.New("removed or uploaded again since GitHub listed it")

// assetPath is a release file's address in GitHub's API, by the
// repository's ID and the file's. GitHub answers it only for that
// repository's file, and a file uploaded again has a new ID, so what
// downloads is always the file whose size and digest relup read, however
// old the answer it read them from.
func assetPath(repoID, assetID int64) string {
	return fmt.Sprintf("/repositories/%d/releases/assets/%d", repoID, assetID)
}

// DownloadFile downloads a, a file of a release of the repository with ID
// repoID, into a new file called name in dir, by fetch.Client.DownloadFile's
// rules. Each download is a request to GitHub's API and counts against its
// rate limit. A file the API no longer has under a's ID is
// ErrAssetGone. An asset host's refusal fails the download alone: it is no
// rate limit or rejected token.
func (s *Session) DownloadFile(ctx context.Context, repoID int64, a Asset, dir, name string) error {
	return s.download(ctx, repoID, a, func(f *fetch.Client, path string) error {
		return f.DownloadFile(ctx, path, a.Size, dir, name)
	})
}

// download runs one download through send.
func (s *Session) download(ctx context.Context, repoID int64, a Asset, get func(*fetch.Client, string) error) error {
	if s.fetch == nil {
		return errors.New("downloading in a session that only reads saved answers")
	}
	if s.limited != nil {
		return s.limited
	}
	path := assetPath(repoID, a.ID)
	var failed error // the last answer that wasn't a success
	err := s.send(ctx, func(f *fetch.Client) (int, http.Header, error) {
		failed = get(f, path)
		if failed == nil {
			s.Log.Debugf("GitHub: asked for %s: got the file", path)
		} else {
			s.Log.Debugf("GitHub: asked for %s: %v", path, failed)
		}
		// Only the API's answers are about its limits or the token; an
		// asset host's refusal is the download's own failure.
		var se *fetch.StatusError
		if errors.As(failed, &se) && se.API {
			return se.Status, se.Header, nil
		}
		if failed != nil {
			return 0, nil, failed
		}
		return http.StatusOK, nil, nil
	})
	if err != nil {
		return err
	}
	var se *fetch.StatusError
	if errors.As(failed, &se) && se.API && se.Status == http.StatusNotFound {
		return fmt.Errorf("downloading %s: %w", a.Name, ErrAssetGone)
	}
	return failed
}

// unavailable turns a failed request into an *UnavailableError, unless the
// action was stopped.
func (s *Session) unavailable(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return err
	}
	var refused *fetch.RefusedError
	if errors.As(err, &refused) {
		return err
	}
	return &UnavailableError{Offline: offline(err), Err: err}
}

// offline reports whether err means the network can't be reached: the
// name doesn't resolve, or no connection can be made. A timeout waiting
// for an answer, a certificate that doesn't verify (which may mean the
// connection is intercepted) or a stalled answer is GitHub not answering
// properly.
func offline(err error) bool {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return true
	}
	var op *net.OpError
	return errors.As(err, &op) && op.Op == "dial"
}

func resetTime(h http.Header) time.Time {
	secs, err := strconv.ParseInt(h.Get("X-RateLimit-Reset"), 10, 64)
	if err != nil || secs <= 0 {
		return time.Time{}
	}
	return time.Unix(secs, 0)
}

// RepoByID returns the repository with GitHub's ID id.
func (s *Session) RepoByID(ctx context.Context, id int64) (Repo, From, error) {
	return s.repo(ctx, fmt.Sprintf("/repositories/%d", id))
}

// RepoByName returns the repository owner/name, following a rename.
func (s *Session) RepoByName(ctx context.Context, owner, name string) (Repo, From, error) {
	if !ValidOwner(owner) || !ValidRepo(name) {
		return Repo{}, From{}, fmt.Errorf("%q isn't a repository's name", owner+"/"+name)
	}
	return s.repo(ctx, "/repos/"+owner+"/"+name)
}

func (s *Session) repo(ctx context.Context, path string) (Repo, From, error) {
	body, from, err := s.get(ctx, path)
	if err != nil {
		return Repo{}, from, err
	}
	r, err := parseRepo(body)
	if err != nil {
		s.forget(path)
	}
	return r, from, err
}

// Releases returns one page (from 1) of the repository's releases, newest
// first as GitHub lists them, drafts left out; more reports that another
// page may follow.
func (s *Session) Releases(ctx context.Context, repoID int64, page int) (releases []Release, more bool, from From, err error) {
	path := fmt.Sprintf("/repositories/%d/releases?per_page=%d&page=%d", repoID, PerPage, page)
	body, from, err := s.get(ctx, path)
	if err != nil {
		return nil, false, from, err
	}
	releases, n, err := parseReleases(body)
	if err != nil {
		s.forget(path)
	}
	return releases, n == PerPage, from, err
}

// forget drops an answer that can't be read, saved or not: GitHub is asked
// afresh next time, never sent its ETag, so an unchanged answer can't bring
// it back.
func (s *Session) forget(path string) {
	delete(s.answers, path)
	// A file left behind is asked about again with its ETag: no worse than
	// before. list takes no lock, so it may delete a good answer a check
	// saved meanwhile: that costs one request later, nothing more (the
	// cache can be deleted at any time).
	_ = s.cache.Delete(path)
}

type repoJSON struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Archived    bool   `json:"archived"`
	Owner       struct {
		Login string `json:"login"`
	} `json:"owner"`
}

func parseRepo(body []byte) (Repo, error) {
	var r repoJSON
	if err := json.Unmarshal(body, &r); err != nil {
		return Repo{}, fmt.Errorf("reading GitHub's answer: %v", err)
	}
	return r.repo()
}

// repo returns r, or an error when its names aren't ones relup can use.
func (r repoJSON) repo() (Repo, error) {
	if r.ID <= 0 || !ValidOwner(r.Owner.Login) || !ValidRepo(r.Name) {
		return Repo{}, errors.New("reading GitHub's answer: not a repository relup can use")
	}
	return Repo{ID: r.ID, Owner: r.Owner.Login, Name: r.Name, Description: r.Description, Archived: r.Archived}, nil
}

type releaseJSON struct {
	ID          int64     `json:"id"`
	TagName     string    `json:"tag_name"`
	Name        string    `json:"name"`
	Body        string    `json:"body"`
	Draft       bool      `json:"draft"`
	Prerelease  bool      `json:"prerelease"`
	PublishedAt time.Time `json:"published_at"`
	HTMLURL     string    `json:"html_url"`
	Assets      []struct {
		ID     int64  `json:"id"`
		Name   string `json:"name"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

// parseReleases reads a page of releases; n is how many GitHub listed,
// drafts included.
func parseReleases(body []byte) (releases []Release, n int, err error) {
	var page []releaseJSON
	if err := json.Unmarshal(body, &page); err != nil {
		return nil, 0, fmt.Errorf("reading GitHub's releases: %v", err)
	}
	for _, r := range page {
		if r.Draft {
			continue
		}
		rel := Release{
			ID: r.ID, Tag: r.TagName, Name: r.Name, Body: r.Body,
			Prerelease: r.Prerelease, Published: r.PublishedAt,
		}
		rel.Owner, rel.Repo, _ = OwnerFromURL(r.HTMLURL)
		for _, a := range r.Assets {
			rel.Assets = append(rel.Assets, Asset{ID: a.ID, Name: a.Name, Size: a.Size, Digest: a.Digest})
		}
		releases = append(releases, rel)
	}
	return releases, len(page), nil
}
