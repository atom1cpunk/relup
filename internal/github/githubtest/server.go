// Package githubtest is a fake GitHub for tests (GO-PLAN.md §5): an HTTPS
// server with the parts of the REST API relup uses, release downloads by
// ID through the API, and GitHub's behaviour around them: conditional
// requests, rate limits, a rejected token, and faults (slow, failing,
// dropped and stalled answers).
//
// A test fills it with repositories, points relup's client at URL with
// Client's trust settings, and reads back what was asked with Requests.
package githubtest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// AcceptJSON is the Accept header GitHub documents, which relup always sends.
const AcceptJSON = "application/vnd.github+json"

// Rate limits GitHub gives an hour, without and with a token.
const (
	LimitAnonymous = 60
	LimitToken     = 5000
)

// A Repo is a repository on the fake GitHub.
type Repo struct {
	ID          int64
	Owner, Name string
	Description string
	Archived    bool
	// FormerNames are earlier "owner/name"s: a request by one of them is
	// redirected (301) to the repository by its ID, as GitHub does after a
	// rename or a transfer.
	FormerNames []string
	Releases    []Release // newest first, as GitHub lists them
}

// A Release is a release of a Repo.
type Release struct {
	ID          int64
	TagName     string
	Name        string
	Body        string
	Draft       bool // never listed: GitHub shows drafts only to the project
	Prerelease  bool
	PublishedAt time.Time
	Assets      []Asset
}

// An Asset is a file attached to a Release.
type Asset struct {
	// ID is unique across the server, as on GitHub: files are downloaded
	// by it.
	ID          int64
	Name        string
	ContentType string // "application/octet-stream" if empty
	Data        []byte
	// NoDigest leaves out the "digest" field, as for files uploaded before
	// GitHub added digests.
	NoDigest bool
}

// SignatureMarker is in the query of every redirect to the asset server,
// as GitHub's carry temporary credentials there: tests check it never shows
// up in an error or a log.
const SignatureMarker = "secret-signature-marker"

// A Request is one request the server received.
type Request struct {
	Server              string // "api" or "assets"
	Method, Path, Query string
	Accept              string
	Authorization       string // the header as sent; "" if none
	IfNoneMatch         string
	Status              int // the answer's status; 0 if the connection was dropped
}

// A Server is a running fake GitHub. Its methods may be called while
// requests are served.
type Server struct {
	// URL is the API's address (api.github.com). A release file's API
	// address, with Accept: application/octet-stream, answers with a
	// redirect to AssetsURL (release-assets.githubusercontent.com), which
	// sends the bytes. Two servers, so tests can tell where a request went.
	URL, AssetsURL   string
	apiSrv, assetSrv *httptest.Server

	mu       sync.Mutex
	repos    map[int64]Repo
	token    string // the token GitHub accepts; "" accepts none
	limit    rateLimit
	faults   faults
	requests []Request
}

type rateLimit struct {
	remaining int // -1: no limit
	reset     time.Time
	secondary int // how many more requests get the secondary limit
	retry     int // its Retry-After, in seconds
}

type faults struct {
	delay       time.Duration
	delayFrom   int // the first request (counting from 1) delay applies to
	started     int // requests started so far
	fail        int // how many more requests fail with status
	status      int
	assetFail   int // how many more asset server requests fail with assetStatus
	assetStatus int
	drop        int // how many more requests have their connection dropped
	stallAt     int // downloads stop after this many bytes; -1: never
}

// NewServer starts a fake GitHub with no repositories and no rate limit. It
// is closed when the test ends.
func NewServer(t testing.TB) *Server {
	s := &Server{
		repos:  map[int64]Repo{},
		limit:  rateLimit{remaining: -1},
		faults: faults{stallAt: -1},
	}
	notFoundOn := func(server string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			s.serve(w, r, server, func() (int, any) { return http.StatusNotFound, notFound })
		}
	}
	api := http.NewServeMux()
	api.HandleFunc("GET /repositories/{id}", s.api(s.repoByID))
	api.HandleFunc("GET /repositories/{id}/releases", s.api(s.releasesByID))
	api.HandleFunc("GET /repositories/{id}/releases/assets/{asset}", s.api(s.assetByID))
	api.HandleFunc("GET /repos/{owner}/{repo}", s.api(s.repoByName))
	api.HandleFunc("GET /repos/{owner}/{repo}/releases", s.api(s.releasesByName))
	api.HandleFunc("GET /search/repositories", s.api(s.search))
	api.HandleFunc("GET /rate_limit", s.rateLimit)
	api.HandleFunc("/", notFoundOn("api"))
	assets := http.NewServeMux()
	assets.HandleFunc("GET /assets/{repo}/{release}/{id}", s.asset)
	assets.HandleFunc("/", notFoundOn("assets"))

	s.apiSrv, s.assetSrv = httptest.NewTLSServer(api), httptest.NewTLSServer(assets)
	s.URL, s.AssetsURL = s.apiSrv.URL, s.assetSrv.URL
	t.Cleanup(func() {
		s.apiSrv.Close()
		s.assetSrv.Close()
	})
	return s
}

// Client returns a new HTTP client that trusts the servers' certificate
// (the two share httptest's); changing it changes no other.
func (s *Server) Client() *http.Client {
	c := *s.apiSrv.Client()
	return &c
}

// AddRepo adds repo, or replaces the one with its ID.
func (s *Server) AddRepo(repo Repo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.repos[repo.ID] = repo
}

// SetToken makes token the one GitHub accepts; any other gets 401.
func (s *Server) SetToken(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = token
}

// SetRateLimit sets the API requests left until reset. Every API request
// counts, a release file's redirect to the asset server too, except an
// unchanged answer (304) with a token: without one it costs a request too.
// /rate_limit costs nothing, and neither does the asset server.
func (s *Server) SetRateLimit(remaining int, reset time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limit.remaining, s.limit.reset = remaining, reset
}

// SetSecondaryLimit makes the next n API requests hit GitHub's secondary
// limit: 403 with Retry-After.
func (s *Server) SetSecondaryLimit(n int, retryAfter time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limit.secondary, s.limit.retry = n, int(retryAfter/time.Second)
}

// SetDelay makes every answer wait d first, or until the client gives up.
func (s *Server) SetDelay(d time.Duration) {
	s.SetDelayAfter(0, d)
}

// SetDelayAfter answers the next n requests at once, then makes every
// answer wait d first, or until the client gives up: with Started, a test
// can stop a client during a chosen request.
func (s *Server) SetDelayAfter(n int, d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults.delay, s.faults.delayFrom = d, s.faults.started+n+1
}

// Started returns how many requests have started, answered or not
// (Requests lists them once answered).
func (s *Server) Started() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.faults.started
}

// FailNext makes the next n requests answer status, such as 500 or 502.
func (s *Server) FailNext(n, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults.fail, s.faults.status = n, status
}

// FailAssetsNext makes the next n requests to the asset server answer
// status, with no rate limit headers, as GitHub's asset hosts do; the API's
// redirects to it are answered as usual.
func (s *Server) FailAssetsNext(n, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults.assetFail, s.faults.assetStatus = n, status
}

// DropNext makes the next n requests have their connection closed without
// an answer. Go's HTTP client sends a GET again, once, when a connection it
// reused closes like this, so a test that wants the client to see the error
// drops two, or starts on a new connection.
func (s *Server) DropNext(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults.drop = n
}

// StallDownloads makes downloads send their first n bytes and then nothing
// more, until the client gives up; a negative n ends it.
func (s *Server) StallDownloads(n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults.stallAt = n
}

// Requests returns the requests received so far, oldest first.
func (s *Server) Requests() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Request(nil), s.requests...)
}

// AssetPath returns a release file's address in the API, by the
// repository's ID and the file's, as relup downloads it.
func AssetPath(repoID, assetID int64) string {
	return fmt.Sprintf("/repositories/%d/releases/assets/%d", repoID, assetID)
}

// message is GitHub's error body.
type message struct {
	Message string `json:"message"`
}

var notFound = message{"Not Found"}

// serve answers r through the faults, recording it; answer gives the status
// and a value sent as JSON, or a redirect's address as a string.
func (s *Server) serve(w http.ResponseWriter, r *http.Request, server string, answer func() (int, any)) {
	rec := Request{
		Server: server,
		Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery,
		Accept: r.Header.Get("Accept"), Authorization: r.Header.Get("Authorization"),
		IfNoneMatch: r.Header.Get("If-None-Match"),
	}
	// Before the answer goes out: a test may look as soon as it has it.
	record := func(status int) {
		rec.Status = status
		s.mu.Lock()
		s.requests = append(s.requests, rec)
		s.mu.Unlock()
	}
	s.mu.Lock()
	s.faults.started++
	n := s.faults.started
	s.mu.Unlock()
	if !s.wait(r, n) {
		record(0)
		return
	}
	if s.takeDrop() {
		record(0)
		dropConnection(w)
		return
	}
	if status, ok := s.takeFail(server); ok {
		record(status)
		writeJSON(w, status, message{http.StatusText(status)})
		return
	}
	status, v := answer()
	record(status)
	if loc, ok := v.(redirect); ok {
		http.Redirect(w, r, string(loc), status)
		return
	}
	writeJSON(w, status, v)
}

// api wraps an API handler with GitHub's token check, rate limits and
// conditional requests.
func (s *Server) api(h func(r *http.Request) (int, any)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.serve(w, r, "api", func() (int, any) {
			s.mu.Lock()
			defer s.mu.Unlock()
			authorized := false
			if auth := r.Header.Get("Authorization"); auth != "" {
				if s.token == "" || (auth != "Bearer "+s.token && auth != "token "+s.token) {
					return http.StatusUnauthorized, message{"Bad credentials"}
				}
				authorized = true
			}
			limit := LimitAnonymous
			if authorized {
				limit = LimitToken
			}
			if s.limit.secondary > 0 {
				s.limit.secondary--
				w.Header().Set("Retry-After", strconv.Itoa(s.limit.retry))
				return http.StatusForbidden, message{"You have exceeded a secondary rate limit. Please wait a few minutes before you try again."}
			}
			if s.limit.remaining == 0 {
				s.setRateHeaders(w, limit)
				return http.StatusForbidden, message{"API rate limit exceeded."}
			}

			s.mu.Unlock()
			status, v := h(r)
			s.mu.Lock()

			if status == http.StatusOK {
				etag := etagOf(r.Header.Get("Accept"), v)
				w.Header().Set("ETag", etag)
				if r.Header.Get("If-None-Match") == etag {
					status, v = http.StatusNotModified, nil
				}
			}
			if s.limit.remaining > 0 && (status != http.StatusNotModified || !authorized) {
				s.limit.remaining--
			}
			s.setRateHeaders(w, limit)
			return status, v
		})
	}
}

// setRateHeaders writes GitHub's rate limit headers. s.mu is held.
func (s *Server) setRateHeaders(w http.ResponseWriter, limit int) {
	if s.limit.remaining < 0 {
		return
	}
	h := w.Header()
	h.Set("X-RateLimit-Limit", strconv.Itoa(limit))
	h.Set("X-RateLimit-Remaining", strconv.Itoa(s.limit.remaining))
	h.Set("X-RateLimit-Reset", strconv.FormatInt(unix(s.limit.reset), 10))
	h.Set("X-RateLimit-Resource", "core")
}

// etagOf returns the answer's ETag. GitHub's vary by the Accept header: a
// request with another one gets a full answer.
func etagOf(accept string, v any) string {
	body, _ := json.Marshal(v)
	sum := sha256.Sum256(append([]byte(accept+"\n"), body...))
	return `W/"` + hex.EncodeToString(sum[:16]) + `"`
}

// rateLimit answers /rate_limit, which costs nothing.
func (s *Server) rateLimit(w http.ResponseWriter, r *http.Request) {
	s.serve(w, r, "api", func() (int, any) {
		s.mu.Lock()
		defer s.mu.Unlock()
		remaining, limit := s.limit.remaining, LimitAnonymous
		if r.Header.Get("Authorization") != "" {
			limit = LimitToken
		}
		if remaining < 0 {
			remaining = limit
		}
		core := map[string]int64{"limit": int64(limit), "remaining": int64(remaining), "reset": unix(s.limit.reset)}
		return http.StatusOK, map[string]any{"resources": map[string]any{"core": core}, "rate": core}
	})
}

// unix returns t in Unix seconds, and 0 for the zero time.
func unix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

// A redirect is an answer that sends the client to another address.
type redirect string

// search finds the repositories that have every word of q in their owner,
// name or description, in the order of their IDs; GitHub's qualifiers
// ("in:name") are left out of the words.
func (s *Server) search(r *http.Request) (int, any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, err := strconv.Atoi(r.URL.Query().Get("per_page"))
	if err != nil {
		n = 30
	}
	items := []any{}
	for _, id := range slices.Sorted(maps.Keys(s.repos)) {
		repo := s.repos[id]
		text, found := strings.ToLower(repo.Owner+" "+repo.Name+" "+repo.Description), true
		for word := range strings.FieldsSeq(r.URL.Query().Get("q")) {
			found = found && (strings.Contains(word, ":") || strings.Contains(text, strings.ToLower(word)))
		}
		if found && len(items) < n {
			items = append(items, s.repoJSON(repo))
		}
	}
	return http.StatusOK, map[string]any{"total_count": len(items), "items": items}
}

func (s *Server) repoByID(r *http.Request) (int, any) {
	repo, ok := s.findByID(r.PathValue("id"))
	if !ok {
		return http.StatusNotFound, notFound
	}
	return http.StatusOK, s.repoJSON(repo)
}

func (s *Server) releasesByID(r *http.Request) (int, any) {
	repo, ok := s.findByID(r.PathValue("id"))
	if !ok {
		return http.StatusNotFound, notFound
	}
	return s.releasePage(r, repo)
}

func (s *Server) repoByName(r *http.Request) (int, any) {
	repo, status, v := s.findByName(r)
	if status != http.StatusOK {
		return status, v
	}
	return http.StatusOK, s.repoJSON(repo)
}

func (s *Server) releasesByName(r *http.Request) (int, any) {
	repo, status, v := s.findByName(r)
	if status != http.StatusOK {
		return status, v
	}
	return s.releasePage(r, repo)
}

func (s *Server) findByID(id string) (Repo, bool) {
	n, err := strconv.ParseInt(id, 10, 64)
	if err != nil {
		return Repo{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	repo, ok := s.repos[n]
	return repo, ok
}

// findByName finds the repository named in r's path, ignoring case as
// GitHub does; a former name answers with a redirect to it by its ID.
func (s *Server) findByName(r *http.Request) (Repo, int, any) {
	full := r.PathValue("owner") + "/" + r.PathValue("repo")
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, repo := range s.repos {
		if strings.EqualFold(repo.Owner+"/"+repo.Name, full) {
			return repo, http.StatusOK, nil
		}
	}
	for _, repo := range s.repos {
		for _, former := range repo.FormerNames {
			if strings.EqualFold(former, full) {
				rest := strings.TrimPrefix(r.URL.Path, "/repos/"+r.PathValue("owner")+"/"+r.PathValue("repo"))
				return Repo{}, http.StatusMovedPermanently, redirect(fmt.Sprintf("%s/repositories/%d%s", s.URL, repo.ID, rest))
			}
		}
	}
	return Repo{}, http.StatusNotFound, notFound
}

// repoJSON is a repository as GitHub's API shows it.
func (s *Server) repoJSON(repo Repo) map[string]any {
	return map[string]any{
		"id":          repo.ID,
		"name":        repo.Name,
		"archived":    repo.Archived,
		"full_name":   repo.Owner + "/" + repo.Name,
		"owner":       map[string]any{"login": repo.Owner},
		"description": repo.Description,
		"html_url":    "https://github.com/" + repo.Owner + "/" + repo.Name,
	}
}

// releasePage answers one page of repo's releases, with GitHub's per_page
// (30 by default, at most 100) and page, and its Link header.
func (s *Server) releasePage(r *http.Request, repo Repo) (int, any) {
	q := r.URL.Query()
	perPage, page := 30, 1
	if n, err := strconv.Atoi(q.Get("per_page")); err == nil && n > 0 {
		perPage = min(n, 100)
	}
	if n, err := strconv.Atoi(q.Get("page")); err == nil && n > 0 {
		page = n
	}
	var listed []Release
	for _, rel := range repo.Releases {
		if !rel.Draft {
			listed = append(listed, rel)
		}
	}
	last := max(1, (len(listed)+perPage-1)/perPage)
	start := min((page-1)*perPage, len(listed))
	end := min(start+perPage, len(listed))

	out := []map[string]any{}
	for _, rel := range listed[start:end] {
		out = append(out, s.releaseJSON(repo, rel))
	}
	if last > 1 {
		pageURL := func(p int) string {
			return fmt.Sprintf("<%s%s?per_page=%d&page=%d>", s.URL, r.URL.Path, perPage, p)
		}
		var links []string
		if page < last {
			links = append(links, pageURL(page+1)+`; rel="next"`, pageURL(last)+`; rel="last"`)
		}
		if page > 1 {
			links = append(links, pageURL(1)+`; rel="first"`, pageURL(page-1)+`; rel="prev"`)
		}
		if len(links) > 0 {
			return http.StatusOK, withLink{out, strings.Join(links, ", ")}
		}
	}
	return http.StatusOK, out
}

// withLink is an answer with a Link header.
type withLink struct {
	body any
	link string
}

func (v withLink) MarshalJSON() ([]byte, error) { return json.Marshal(v.body) }

// releaseJSON is a release as GitHub's API shows it. Its html_url carries
// the repository's current name, which relup reads the owner from.
func (s *Server) releaseJSON(repo Repo, rel Release) map[string]any {
	assets := []map[string]any{}
	for _, a := range rel.Assets {
		ct := a.ContentType
		if ct == "" {
			ct = "application/octet-stream"
		}
		asset := map[string]any{
			"id":                   a.ID,
			"name":                 a.Name,
			"size":                 len(a.Data),
			"content_type":         ct,
			"url":                  s.URL + AssetPath(repo.ID, a.ID),
			"browser_download_url": fmt.Sprintf("https://github.com/%s/%s/releases/download/%s/%s", repo.Owner, repo.Name, rel.TagName, a.Name),
		}
		asset["created_at"] = rel.PublishedAt.UTC().Format(time.RFC3339)
		if !a.NoDigest {
			sum := sha256.Sum256(a.Data)
			asset["digest"] = "sha256:" + hex.EncodeToString(sum[:])
		}
		assets = append(assets, asset)
	}
	return map[string]any{
		"id":           rel.ID,
		"tag_name":     rel.TagName,
		"name":         rel.Name,
		"body":         rel.Body,
		"draft":        rel.Draft,
		"prerelease":   rel.Prerelease,
		"published_at": rel.PublishedAt.UTC().Format(time.RFC3339),
		"html_url":     fmt.Sprintf("https://github.com/%s/%s/releases/tag/%s", repo.Owner, repo.Name, rel.TagName),
		"assets":       assets,
	}
}

// assetByID answers a release file's API address, as GitHub does (checked
// live, 2026-12-16): only for a file of that repository; with Accept:
// application/octet-stream, a redirect to the asset server; otherwise the
// file's details. Each answer counts against the rate limit.
func (s *Server) assetByID(r *http.Request) (int, any) {
	repo, ok := s.findByID(r.PathValue("id"))
	id, err := strconv.ParseInt(r.PathValue("asset"), 10, 64)
	if !ok || err != nil {
		return http.StatusNotFound, notFound
	}
	for _, rel := range repo.Releases {
		for _, a := range rel.Assets {
			if a.ID != id {
				continue
			}
			if r.Header.Get("Accept") == "application/octet-stream" {
				return http.StatusFound, redirect(fmt.Sprintf("%s/assets/%d/%d/%d?X-Amz-Signature=%s", s.AssetsURL, repo.ID, rel.ID, a.ID, SignatureMarker))
			}
			return http.StatusOK, map[string]any{"id": a.ID, "name": a.Name, "size": len(a.Data)}
		}
	}
	return http.StatusNotFound, notFound
}

// asset sends a release file's bytes, found by repository, release and
// file, so two files with the same ID in different releases never mix.
func (s *Server) asset(w http.ResponseWriter, r *http.Request) {
	s.serve(w, r, "assets", func() (int, any) {
		var ids [3]int64
		for i, key := range []string{"repo", "release", "id"} {
			n, err := strconv.ParseInt(r.PathValue(key), 10, 64)
			if err != nil {
				return http.StatusNotFound, notFound
			}
			ids[i] = n
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, repo := range s.repos {
			if repo.ID != ids[0] {
				continue
			}
			for _, rel := range repo.Releases {
				if rel.ID != ids[1] {
					continue
				}
				for _, a := range rel.Assets {
					if a.ID == ids[2] {
						return http.StatusOK, rawBody{a.Data, s.faults.stallAt, r.Context()}
					}
				}
			}
		}
		return http.StatusNotFound, notFound
	})
}

// rawBody is an answer sent as bytes, not JSON; it stalls after stallAt
// bytes unless stallAt is negative, until ctx (the request's) ends.
type rawBody struct {
	data    []byte
	stallAt int
	ctx     context.Context
}

// wait delays the nth request as SetDelayAfter says; false when the
// client gave up.
func (s *Server) wait(r *http.Request, n int) bool {
	s.mu.Lock()
	d := s.faults.delay
	if n < s.faults.delayFrom {
		d = 0
	}
	s.mu.Unlock()
	if d <= 0 {
		return true
	}
	select {
	case <-time.After(d):
		return true
	case <-r.Context().Done():
		return false
	}
}

func (s *Server) takeDrop() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.faults.drop > 0 {
		s.faults.drop--
		return true
	}
	return false
}

func (s *Server) takeFail(server string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if server == "assets" && s.faults.assetFail > 0 {
		s.faults.assetFail--
		return s.faults.assetStatus, true
	}
	if s.faults.fail > 0 {
		s.faults.fail--
		return s.faults.status, true
	}
	return 0, false
}

// dropConnection closes the connection without an answer.
func dropConnection(w http.ResponseWriter) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		panic(fmt.Sprintf("githubtest: dropping a connection: %v", err))
	}
	_ = conn.Close()
}

// writeJSON writes v with status: as JSON, or as bytes for a rawBody, with
// a Link header for a withLink.
func writeJSON(w http.ResponseWriter, status int, v any) {
	switch v := v.(type) {
	case nil:
		w.WriteHeader(status)
		return
	case rawBody:
		writeRaw(w, status, v)
		return
	case withLink:
		w.Header().Set("Link", v.link)
	}
	body, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("githubtest: encoding an answer: %v", err))
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// writeRaw sends a download; a stalled one sends its first bytes, then
// nothing, until the client gives up.
func writeRaw(w http.ResponseWriter, status int, v rawBody) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(v.data)))
	w.WriteHeader(status)
	if v.stallAt < 0 || v.stallAt >= len(v.data) {
		_, _ = w.Write(v.data)
		return
	}
	_, _ = w.Write(v.data[:v.stallAt])
	_ = http.NewResponseController(w).Flush()
	// Hold the connection until the client closes it, or the server does.
	<-v.ctx.Done()
}
