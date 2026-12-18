// Package fetch holds relup's network rules in one place (GO-PLAN.md, 15.9):
// which hosts each kind of request may reach, HTTPS only, the token sent
// only to GitHub's API, no proxy, time and size limits, and errors that
// never carry a link's query (signed download links have temporary
// credentials there).
package fetch

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Hosts are the hosts relup may connect to, by row of 15.9's table, each
// as it appears in a URL: "api.github.com", or "127.0.0.1:41234" in tests.
type Hosts struct {
	API       string   // GitHub's API; the token goes here and nowhere else
	Downloads []string // the asset hosts GitHub's API redirects release files to
	KeyServer string   // keys.openpgp.org
}

// GitHub returns the real hosts. The asset hosts are
// release-assets.githubusercontent.com, where GitHub redirects today, and
// its previous one in case it moves back. github.com isn't one: release
// files are downloaded by their ID through the API (15.9), never by name.
func GitHub() Hosts {
	return Hosts{
		API:       "api.github.com",
		Downloads: []string{"release-assets.githubusercontent.com", "objects.githubusercontent.com"},
		KeyServer: "keys.openpgp.org",
	}
}

// Default limits.
const (
	connectTimeout = 30 * time.Second
	headerTimeout  = 30 * time.Second // from sending a request to its answer's headers
	idleTimeout    = 60 * time.Second // a body that sends nothing for this long is stopped
	maxAPISize     = 32 << 20         // an API answer: 100 releases with their files fit many times
	maxKeySize     = 8 << 20          // a key file, signatures included
	maxSmallSize   = 4 << 20          // a checksum list or a signature from a release
)

// GitHub's documented Accept header, sent with every API request: GitHub's
// saved answers vary by it (3b.1).
const acceptGitHub = "application/vnd.github+json"

// The API version relup is written against.
const apiVersion = "2022-11-28"

// Options configure a Client.
type Options struct {
	Hosts     Hosts
	Token     string // the GitHub token; "" for none
	UserAgent string // GitHub refuses requests without one
	// RootCAs are the certificates trusted; nil means the system's. Only
	// tests set them, to trust a fake server.
	RootCAs *x509.CertPool
	// IdleTimeout stops a body that receives nothing for this long; zero
	// means a minute.
	IdleTimeout time.Duration
}

// A Client makes relup's requests.
type Client struct {
	hosts        Hosts
	base         http.RoundTripper
	token        string
	userAgent    string
	idle         time.Duration
	maxAPISize   int64
	maxKeySize   int64
	maxSmallSize int64
}

// New returns a Client.
func New(o Options) *Client {
	base := &http.Transport{
		Proxy: nil, // no proxy until proxy support (Later list): never read from the environment
		DialContext: (&net.Dialer{
			Timeout:   connectTimeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSClientConfig:       &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: o.RootCAs},
		TLSHandshakeTimeout:   connectTimeout,
		ResponseHeaderTimeout: headerTimeout,
		ForceAttemptHTTP2:     true,
		MaxIdleConnsPerHost:   4,
		IdleConnTimeout:       90 * time.Second,
	}
	idle := o.IdleTimeout
	if idle <= 0 {
		idle = idleTimeout
	}
	return &Client{
		hosts:        o.Hosts,
		base:         base,
		token:        o.Token,
		userAgent:    o.UserAgent,
		idle:         idle,
		maxAPISize:   maxAPISize,
		maxKeySize:   maxKeySize,
		maxSmallSize: maxSmallSize,
	}
}

// WithoutToken returns a copy of c that sends no token: for the rest of a
// run after GitHub rejected it (3b.3).
func (c *Client) WithoutToken() *Client {
	cp := *c
	cp.token = ""
	return &cp
}

// tokenTransport attaches the token at the lowest level that sends
// requests, to every request (redirects included) that goes to exactly
// https://<API host>, and removes any Authorization header from every other:
// Go's client would otherwise copy it onto redirects (15.9). It is given
// the token only for API calls, never for another kind of request (a key
// link redirected to the API host). It also removes the Referer
// Go's client sets on redirects: the previous link, query and all.
type tokenTransport struct {
	base    http.RoundTripper
	apiHost string
	token   string
	// idle and stall watch a redirect's body, which Go's client reads
	// before it follows the redirect, outside get's own watch: stall is
	// called when nothing arrives for idle.
	idle  time.Duration
	stall func()
}

func (t *tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Del("Authorization")
	req.Header.Del("Referer")
	if t.token != "" && req.URL.Scheme == "https" && req.URL.Host == t.apiHost {
		req.Header.Set("Authorization", "Bearer "+t.token)
	}
	resp, err := t.base.RoundTrip(req)
	if err == nil && t.stall != nil && resp.StatusCode >= 300 && resp.StatusCode < 400 {
		resp.Body = &stallBody{body: resp.Body, timer: time.AfterFunc(t.idle, t.stall), idle: t.idle}
	}
	return resp, err
}

// stallBody is a redirect's body, watched for stalling.
type stallBody struct {
	body  io.ReadCloser
	timer *time.Timer
	idle  time.Duration
}

func (b *stallBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	if n > 0 {
		b.timer.Reset(b.idle)
	}
	return n, err
}

func (b *stallBody) Close() error {
	b.timer.Stop()
	return b.body.Close()
}

// A RefusedError reports a request or redirect that breaks the network
// rules: plain HTTP, or a host outside its row.
type RefusedError struct {
	URL    string // without its query
	Reason string
}

func (e *RefusedError) Error() string { return fmt.Sprintf("refused %s: %s", e.URL, e.Reason) }

// A StatusError reports an answer that isn't a success.
type StatusError struct {
	URL    string // without its query
	Status int
	Header http.Header // the answer's: GitHub's rate limit headers
	// API is whether GitHub's API gave the answer, not a host it
	// redirected to: only the API's answers speak of its rate limits, the
	// token or a file's ID (3b).
	API bool
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s answered %d %s", e.URL, e.Status, http.StatusText(e.Status))
}

// ErrStalled reports a body that received nothing for the idle time.
var ErrStalled = errors.New("no data received for too long")

// ErrTooLarge reports an answer, or a file's declared size, over relup's
// limit for it.
var ErrTooLarge = errors.New("larger than allowed")

// ErrLargerThanDeclared reports a download that brought more than the
// size GitHub listed: a failed download, never a file over a limit.
var ErrLargerThanDeclared = errors.New("larger than its listed size")

// A row is one kind of request: the hosts it may start at, the hosts its
// redirects may lead to, and whether it may carry the token.
type row struct {
	start, redirect func(host string) bool
	token           bool
}

func (c *Client) apiRow() row {
	api := func(h string) bool { return h == c.hosts.API }
	return row{start: api, redirect: api, token: true}
}

// downloadRow is for a release file: it starts at the API, by the file's
// ID, with the token, and may redirect only to the asset hosts.
func (c *Client) downloadRow() row {
	api := func(h string) bool { return h == c.hosts.API }
	dl := func(h string) bool { return slices.Contains(c.hosts.Downloads, h) }
	return row{start: api, redirect: dl, token: true}
}

func (c *Client) keyServerRow() row {
	ks := func(h string) bool { return h == c.hosts.KeyServer }
	return row{start: ks, redirect: ks}
}

// keyLinkRow is for a key link the user gave: it may start and redirect
// anywhere, over HTTPS.
func keyLinkRow() row {
	any := func(string) bool { return true }
	return row{start: any, redirect: any}
}

// get sends a GET for u along r's rules, with the idle limit on the answer's
// body. The caller closes the body.
func (c *Client) get(ctx context.Context, r row, u *url.URL, header http.Header) (*http.Response, error) {
	if err := check(r.start, u); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		cancel(nil)
		return nil, fmt.Errorf("requesting %s: %v", redact(u), redactText(err.Error()))
	}
	addHeaders(req.Header, header)
	if c.userAgent != "" {
		req.Header.Set("User-Agent", c.userAgent)
	}
	tr := &tokenTransport{base: c.base, apiHost: c.hosts.API, idle: c.idle, stall: func() { cancel(ErrStalled) }}
	if r.token {
		tr.token = c.token
	}
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(next *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return &RefusedError{redact(next.URL), "too many redirects"}
			}
			return check(r.redirect, next.URL)
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		defer cancel(nil)
		if errors.Is(context.Cause(ctx), ErrStalled) {
			return nil, fmt.Errorf("requesting %s: %w", redact(u), ErrStalled)
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("requesting %s: %w", redact(u), stopped(ctx))
		}
		return nil, clean(err)
	}
	timer := time.AfterFunc(c.idle, func() { cancel(ErrStalled) })
	resp.Body = &idleBody{body: resp.Body, ctx: ctx, timer: timer, idle: c.idle, cancel: cancel}
	return resp, nil
}

// stopped returns the error for a request its context ended: it wraps the
// context's error and its cause (relup's stop signal), so callers can
// tell a stop from a network failure. It names no link: the caller's
// message does.
func stopped(ctx context.Context) error {
	cause := context.Cause(ctx)
	if cause == nil || cause == ctx.Err() { //nolint:errorlint // the same error, not a wrapped one
		return ctx.Err()
	}
	return fmt.Errorf("stopped: %w, %w", ctx.Err(), cause)
}

// check refuses u unless it is HTTPS, without a user name, on a host
// allowed accepts.
func check(allowed func(string) bool, u *url.URL) error {
	if u.Scheme != "https" {
		return &RefusedError{redact(u), "not HTTPS"}
	}
	if u.User != nil {
		return &RefusedError{redact(u), "a link with a user name"}
	}
	if !allowed(u.Host) {
		return &RefusedError{redact(u), "not a host this request may use"}
	}
	return nil
}

func addHeaders(dst, src http.Header) {
	for k, vs := range src {
		for _, v := range vs {
			dst.Add(k, v)
		}
	}
}

// idleBody is an answer's body that stops when nothing arrives for idle.
// Its errors name no link: the caller's message does.
type idleBody struct {
	body   io.ReadCloser
	ctx    context.Context
	timer  *time.Timer
	idle   time.Duration
	cancel context.CancelCauseFunc
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.body.Read(p)
	if n > 0 {
		b.timer.Reset(b.idle)
	}
	if err != nil && !errors.Is(err, io.EOF) {
		if errors.Is(context.Cause(b.ctx), ErrStalled) {
			return n, ErrStalled
		}
		if b.ctx.Err() != nil {
			return n, stopped(b.ctx)
		}
		return n, clean(err)
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.timer.Stop()
	err := b.body.Close()
	b.cancel(nil)
	return err
}

// Redact returns link as relup shows and logs it: without its query,
// fragment or user name, which may hold a secret; "a link" if it can't be
// read.
func Redact(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return "a link"
	}
	return redact(u)
}

// redact returns u without its query, fragment or user information: what
// may be shown and logged (13c.5).
func redact(u *url.URL) string {
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

// A NetError is a request that failed on the network: its text shows
// links redacted, and it unwraps to the cause (a *net.DNSError, a
// timeout, a certificate error), so callers can tell being offline from a
// server that doesn't answer.
type NetError struct {
	text string
	err  error
}

func (e *NetError) Error() string { return e.text }

func (e *NetError) Unwrap() error { return e.err }

// clean returns err with any link in it redacted.
func clean(err error) error {
	var ue *url.Error
	if !errors.As(err, &ue) {
		return err
	}
	shown := "a link"
	if u, perr := url.Parse(ue.URL); perr == nil {
		shown = redact(u)
	}
	inner := ue.Err
	var refused *RefusedError
	if errors.As(inner, &refused) {
		return refused
	}
	// Go's error for a redirect it can't read quotes the link as it came,
	// relative or with spaces, where no pattern finds it: never shown.
	if strings.Contains(inner.Error(), "failed to parse Location header") {
		return &NetError{text: fmt.Sprintf("%s %s: a redirect to a link that can't be read", ue.Op, shown)}
	}
	// Other inner errors may quote links too: every link in the text is
	// redacted.
	return &NetError{text: fmt.Sprintf("%s %s: %s", ue.Op, shown, redactText(inner.Error())), err: inner}
}

// linkPattern finds links in an error's text.
var linkPattern = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s"'<>]*`)

// redactText returns s with every link in it redacted; one that can't be
// read is replaced whole.
func redactText(s string) string {
	return linkPattern.ReplaceAllStringFunc(s, func(link string) string {
		u, err := url.Parse(link)
		if err != nil {
			return "a link"
		}
		return redact(u)
	})
}

// An APIResponse is an answer from GitHub's API, read whole.
type APIResponse struct {
	Status int
	Header http.Header
	Body   []byte
}

// API sends a GET for path (with its query; it starts with "/") to GitHub's
// API, with GitHub's Accept header, the token if there is one, and header's
// other fields (If-None-Match). Redirects may only stay on the API. Any
// status is returned: what it means is for the caller (3b).
func (c *Client) API(ctx context.Context, path string, header http.Header) (*APIResponse, error) {
	if !strings.HasPrefix(path, "/") {
		return nil, fmt.Errorf("an API path must start with /: %q", path)
	}
	u, err := url.Parse("https://" + c.hosts.API + path)
	if err != nil {
		return nil, fmt.Errorf("an API path %q: %v", path, err)
	}
	h := header.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set("Accept", acceptGitHub)
	h.Set("X-GitHub-Api-Version", apiVersion)
	resp, err := c.get(ctx, c.apiRow(), u, h)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := readLimited(resp.Body, c.maxAPISize)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", redact(u), err)
	}
	return &APIResponse{Status: resp.StatusCode, Header: resp.Header, Body: body}, nil
}

// KeyServer fetches path (with its query) from the keyserver.
func (c *Client) KeyServer(ctx context.Context, path string) ([]byte, error) {
	u, err := url.Parse("https://" + c.hosts.KeyServer + path)
	if err != nil {
		return nil, fmt.Errorf("a keyserver path %q: %v", path, err)
	}
	return c.key(ctx, c.keyServerRow(), u)
}

// KeyLink fetches a key from a link the user gave for one program: HTTPS
// only, redirects too, to any host (15.9).
func (c *Client) KeyLink(ctx context.Context, link string) ([]byte, error) {
	u, err := url.Parse(link)
	if err != nil {
		return nil, errors.New("a key link that can't be read") // the parse error would quote it, query and all
	}
	return c.key(ctx, keyLinkRow(), u)
}

func (c *Client) key(ctx context.Context, r row, u *url.URL) ([]byte, error) {
	resp, err := c.get(ctx, r, u, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, &StatusError{URL: redact(resp.Request.URL), Status: resp.StatusCode, Header: resp.Header}
	}
	body, err := readLimited(resp.Body, c.maxKeySize)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", redact(u), err)
	}
	return body, nil
}

// readLimited reads r whole, failing with ErrTooLarge past limit bytes.
func readLimited(r io.Reader, limit int64) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > limit {
		return nil, ErrTooLarge
	}
	return body, nil
}
