package main

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
)

var testNow = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// world is a test's outside world: the fake GitHub, a Fedora system, and
// relup's folders in a temporary home.
type world struct {
	t      *testing.T
	gh     *githubtest.Server
	home   string
	vars   map[string]string
	person bool
	// inTerminal: stdin alone is a terminal (stderr isn't); person implies it.
	inTerminal bool
	terminal   bool          // stdout is a terminal
	tty        *bytes.Buffer // that terminal's screen, when set
	stdin      string
	tools      *system.Tools // the package tools, when a test needs them
	libs       string        // the folder of the system's libraries
	debian     bool          // a Debian system instead of Fedora
	version    buildVersion  // relup's own; testRelease when not set
	later      time.Duration // how long after testNow it is
}

func newWorld(t *testing.T) *world {
	t.Helper()
	gh := githubtest.NewServer(t)
	gh.AddRepo(githubtest.Repo{ID: 52733423, Owner: "keepassxreboot", Name: "keepassxc", Releases: []githubtest.Release{
		{ID: 3, TagName: "2.8.0", PublishedAt: testNow.Add(-48 * time.Hour), Assets: []githubtest.Asset{
			{ID: 30, Name: "KeePassXC-2.8.0-1-x86_64.AppImage", Data: elfHeader(true)},
			{ID: 31, Name: "KeePassXC-2.8.0-x86_64.AppImage", Data: elfHeader(true)},
			{ID: 32, Name: "KeePassXC-2.8.0-x64.zip", Data: []byte("w")},
		}},
		{ID: 2, TagName: "2.7.10", PublishedAt: testNow.Add(-90 * 24 * time.Hour), Assets: []githubtest.Asset{
			{ID: 20, Name: "KeePassXC-2.7.10-x86_64.AppImage", Data: elfHeader(true)},
		}},
	}})
	gh.AddRepo(githubtest.Repo{ID: 2, Owner: "ente-io", Name: "ente", Releases: []githubtest.Release{
		{ID: 5, TagName: "auth-v4.4.27", Name: "Ente Auth v4.4.27", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 50, Name: "ente-auth-v4.4.27-x86_64.AppImage", Data: elfHeader(true)}}},
		{ID: 4, TagName: "cli-v0.2.3", Name: "Ente CLI v0.2.3", PublishedAt: testNow.Add(-2 * time.Hour), Assets: []githubtest.Asset{{ID: 40, Name: "ente-cli-v0.2.3-linux-amd64.tar", Data: tarOf(t, "ente-cli", elfHeader(false))}}},
	}})
	gh.AddRepo(githubtest.Repo{ID: selfRepoID, Owner: "atom1cpunk", Name: "relup"})
	home := t.TempDir()
	w := &world{t: t, gh: gh, home: home, vars: map[string]string{}}
	w.fakeTools("", "refuse")
	return w
}

// run runs relup in the world and returns its exit code, stdout and stderr.
func (w *world) run(args ...string) (int, string, string) {
	w.t.Helper()
	return w.runCtx(w.t.Context(), strings.NewReader(w.stdin), args...)
}

// runCtx runs relup with its own context and standard input.
func (w *world) runCtx(ctx context.Context, stdin io.Reader, args ...string) (int, string, string) {
	w.t.Helper()
	var stdout, stderr bytes.Buffer
	u, _ := url.Parse(w.gh.URL)
	assets, _ := url.Parse(w.gh.AssetsURL)
	e := env{
		stdout:     &stdout,
		stderr:     &stderr,
		stdin:      stdin,
		version:    cmp.Or(w.version, testRelease),
		executable: func() (string, error) { return filepath.Join(w.home, "relup-itself"), nil },
		getenv:     func(k string) string { return w.vars[k] },
		home:       w.home,
		person:     w.person,
		terminal:   w.terminal,
		inTerminal: w.person || w.inTerminal,
		tty:        w.ttyWriter(),
		now:        func() time.Time { return testNow.Add(w.later) },
		goarch:     "amd64",
		fetchOptions: fetch.Options{
			Hosts:   fetch.Hosts{API: u.Host, Downloads: []string{assets.Host}},
			RootCAs: w.gh.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
		},
		detect: func() (*system.System, error) {
			if w.debian {
				return &system.System{OS: system.OSRelease{ID: "debian", VersionID: "13", Codename: "trixie"}, Format: system.Deb, Arch: "amd64", Tools: w.tools, Libs: w.libs}, nil
			}
			return &system.System{OS: system.OSRelease{ID: "fedora", VersionID: "45", PrettyName: "Fedora Linux 45"}, Format: system.RPM, Arch: "x86_64", Tools: w.tools, Libs: w.libs}, nil
		},
		readSecret: func(context.Context) (string, error) { return w.stdin, nil },
		lockWait:   300 * time.Millisecond,
	}
	code := run(ctx, args, e)
	return code, stdout.String(), stderr.String()
}

// ttyWriter returns w.tty as env's tty: nil when unset.
func (w *world) ttyWriter() io.Writer {
	if w.tty == nil {
		return nil
	}
	return w.tty
}

func (w *world) dirs() store.Dirs {
	w.t.Helper()
	d, err := store.XDGDirs(func(k string) string { return w.vars[k] }, w.home, name)
	if err != nil {
		w.t.Fatal(err)
	}
	return d
}

func (w *world) config() store.Config {
	w.t.Helper()
	c, _, err := store.LoadConfig(w.dirs())
	if err != nil {
		w.t.Fatal(err)
	}
	return c
}

// addOnly tracks a program that isn't installed, as when its download
// failed: it's added, and what was installed is deleted, with its record.
func (w *world) addOnly(repo string) {
	w.t.Helper()
	if code, _, stderr := w.run("add", repo); code != exitOK {
		w.t.Fatalf("add %s = %d, %q", repo, code, stderr)
	}
	programs := w.config().Programs
	added := programs[len(programs)-1].Name
	d := w.dirs()
	l, err := store.AcquireLock(w.t.Context(), d.LockFile(), nil)
	if err != nil {
		w.t.Fatal(err)
	}
	err = l.UpdateState(d, func(s *store.State) error {
		s.Programs = slices.DeleteFunc(s.Programs, func(p store.ProgramState) bool { return p.Name == added })
		return nil
	})
	if err := errors.Join(err, l.Release(), os.Remove(filepath.Join(d.Bin, added))); err != nil {
		w.t.Fatal(err)
	}
}

func TestAdd(t *testing.T) {
	w := newWorld(t)
	code, _, stderr := w.run("add", "https://github.com/keepassxreboot/keepassxc/releases")
	if code != exitOK || !strings.HasPrefix(stderr, "Added keepassxc (keepassxreboot/keepassxc): 2.8.0, KeePassXC-2.8.0-1-x86_64.AppImage.\n") || !strings.Contains(stderr, "Installed keepassxc 2.8.0") {
		t.Fatalf("add = %d, %q; want the program added", code, stderr)
	}
	c := w.config()
	if len(c.Programs) != 1 {
		t.Fatalf("config has %+v, want one program", c.Programs)
	}
	p := c.Programs[0]
	if p.Name != "keepassxc" || p.RepoID != 52733423 || p.FilePattern != "KeePassXC-{version}-x86_64.AppImage" || p.Product != "" {
		t.Errorf("the program = %+v", p)
	}

	// Again: refused, already installed; nothing changes.
	code, _, stderr = w.run("add", "keepassxreboot/keepassxc")
	if code != exitFailure || !strings.Contains(stderr, "already tracked as keepassxc") {
		t.Errorf("add again = %d, %q; want refused, already tracked", code, stderr)
	}
	if n := len(w.config().Programs); n != 1 {
		t.Errorf("add again left %d programs, want 1", n)
	}
}

func TestAddRefused(t *testing.T) {
	tests := []struct {
		name       string
		arg        string
		person     bool
		yes        bool
		wantCode   int
		wantStderr string
	}{
		{"relup itself", "atom1cpunk/relup", false, false, exitFailure, "relup updates itself: run 'relup self-update'"},
		{"a missing repository, in a script", "nosuch/repo", false, false, exitFailure, "nosuch/repo doesn't exist on GitHub"},
		{"a missing repository, --yes", "nosuch/repo", true, true, exitFailure, "nosuch/repo doesn't exist on GitHub"},
		{"a missing repository", "nosuch/repo", true, false, exitFailure, "nosuch/repo doesn't exist on GitHub"},
		{"a name, in a script", "keepassxc", false, true, exitSkipped, "needs a person"},
		{"a name GitHub doesn't find", "nosuchprogram", true, false, exitFailure, "GitHub finds nothing for nosuchprogram"},
		{"nothing to search for", ` "`, true, false, exitFailure, "nothing to search for"},
		{"another site", "https://gitlab.com/o/r", false, false, exitFailure, "isn't a github.com link"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.person = tt.person
			args := []string{"add", tt.arg}
			if tt.yes {
				args = append(args, "--yes")
			}
			code, _, stderr := w.run(args...)
			if code != tt.wantCode || !strings.Contains(stderr, tt.wantStderr) {
				t.Errorf("add %s = %d, %q; want %d, %q", tt.arg, code, stderr, tt.wantCode, tt.wantStderr)
			}
			if c := w.config(); len(c.Programs) != 0 {
				t.Errorf("add %s saved %+v", tt.arg, c.Programs)
			}
		})
	}
}

func TestAddSeveralProducts(t *testing.T) {
	w := newWorld(t)
	if code, _, stderr := w.run("add", "ente-io/ente"); code != exitSkipped || !strings.Contains(stderr, "needs a person") {
		t.Errorf("add of two products with nobody to choose = %d, %q; want exit 3", code, stderr)
	}
	w.person, w.stdin = true, "2\n"
	code, _, stderr := w.run("add", "ente-io/ente")
	if code != exitOK || !strings.Contains(stderr, "Which one?\n  1. Ente Auth\n  2. Ente CLI\n") || !strings.Contains(stderr, "Added ente-cli (ente-io/ente): 0.2.3") {
		t.Fatalf("add choosing the CLI = %d, %q", code, stderr)
	}
	if p := w.config().Programs[0]; p.Product != "cli-" || len(p.Prefixes) != 2 {
		t.Errorf("the program = %+v, want the cli- product with both prefixes known", p)
	}
	// The other one, named with its product.
	w.stdin = "1\n"
	code, _, stderr = w.run("add", "ente-io/ente")
	if code != exitOK || !strings.Contains(stderr, "  2. Ente CLI (already tracked as ente-cli)\n") || !strings.Contains(stderr, "Added ente-auth (ente-io/ente)") {
		t.Errorf("add of the other product = %d, %q", code, stderr)
	}
	w.person = false
	// owner/repo names neither now.
	if code, _, stderr := w.run("info", "ente-io/ente"); code != exitFailure || !strings.Contains(stderr, "name one of ente-cli, ente-auth") {
		t.Errorf("info ente-io/ente = %d, %q; want the two names", code, stderr)
	}
}

func TestListAndCheck(t *testing.T) {
	w := newWorld(t)
	if code, stdout, stderr := w.run("list"); code != exitOK || stdout != "" || !strings.Contains(stderr, "No programs yet") {
		t.Errorf("list with no programs = %d, %q, %q", code, stdout, stderr)
	}
	w.addOnly("keepassxreboot/keepassxc")
	code, stdout, _ := w.run("list")
	if want := "keepassxc\tkeepassxreboot/keepassxc\t-\t2.8.0\t2026-12-15T12:00:00Z\n"; code != exitOK || stdout != want {
		t.Errorf("list = %d, %q; want %q", code, stdout, want)
	}
	before := len(w.gh.Requests())
	w.run("list")
	if n := len(w.gh.Requests()); n != before {
		t.Errorf("list asked GitHub %d times, want never", n-before)
	}

	code, stdout, _ = w.run("check")
	if want := "keepassxc\t-\t2.8.0\tunknown\n"; code != exitOK || stdout != want {
		t.Errorf("check = %d, %q; want %q", code, stdout, want)
	}

	// Offline: the saved answer, marked, and exit 1.
	w.gh.FailNext(1, http.StatusBadGateway)
	code, stdout, _ = w.run("check")
	if code != exitFailure || !strings.Contains(stdout, "keepassxc\t-\t2.8.0\t") {
		t.Errorf("check with GitHub failing = %d, %q; want exit 1 with the saved answer", code, stdout)
	}

	// The rate limit, without a token: suggest one.
	w.gh.SetRateLimit(0, testNow.Add(time.Hour))
	code, _, stderr := w.run("check")
	if code != exitFailure || !strings.Contains(stderr, "A GitHub token raises the limit") {
		t.Errorf("check at the rate limit = %d, %q; want exit 1 and the token suggested", code, stderr)
	}
}

func TestCheckTerminal(t *testing.T) {
	w := newWorld(t)
	w.addOnly("keepassxreboot/keepassxc")
	var stdout, stderr bytes.Buffer
	u, _ := url.Parse(w.gh.URL)
	assets, _ := url.Parse(w.gh.AssetsURL)
	e := env{
		stdout: &stdout, stderr: &stderr, stdin: strings.NewReader(""), version: testRelease,
		getenv: func(string) string { return "" }, home: w.home, terminal: true,
		now: func() time.Time { return testNow }, goarch: "amd64",
		fetchOptions: fetch.Options{Hosts: fetch.Hosts{API: u.Host, Downloads: []string{assets.Host}}, RootCAs: w.gh.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs},
		detect: func() (*system.System, error) {
			return &system.System{OS: system.OSRelease{ID: "fedora", VersionID: "45"}, Format: system.RPM, Arch: "x86_64"}, nil
		},
		lockWait: time.Second,
	}
	if code := run(t.Context(), []string{"check"}, e); code != exitOK {
		t.Fatalf("check = %d, %q", code, stderr.String())
	}
	want := "PROGRAM    INSTALLED  NEWEST  STATUS\nkeepassxc  -          2.8.0   installed version unknown\n"
	if stdout.String() != want {
		t.Errorf("check in a terminal = %q, want %q", stdout.String(), want)
	}
}

func TestRemove(t *testing.T) {
	w := newWorld(t)
	w.addOnly("keepassxreboot/keepassxc")
	if code, _, stderr := w.run("remove", "keepassxc"); code != exitSkipped || !strings.Contains(stderr, "needs a person") {
		t.Errorf("remove with nobody to confirm = %d, %q; want exit 3", code, stderr)
	}
	w.person, w.stdin = true, "\n"
	if code, _, stderr := w.run("remove", "keepassxc"); code != exitOK || !strings.Contains(stderr, "Cancelled") || len(w.config().Programs) != 1 {
		t.Errorf("remove answered with Enter = %d, %q; want cancelled, nothing removed", code, stderr)
	}
	w.person = false
	if code, _, stderr := w.run("remove", "--yes", "keepassxreboot/keepassxc"); code != exitOK || stderr != "Stopped tracking keepassxc.\n" {
		t.Errorf("remove --yes = %d, %q", code, stderr)
	}
	if n := len(w.config().Programs); n != 0 {
		t.Errorf("after remove the config has %d programs", n)
	}
	if code, _, stderr := w.run("remove", "--yes", "keepassxc"); code != exitFailure || !strings.Contains(stderr, "no such program") {
		t.Errorf("remove of a program not tracked = %d, %q", code, stderr)
	}
}

func TestToken(t *testing.T) {
	w := newWorld(t)
	w.stdin = "github_pat_abc\n"
	if code, _, stderr := w.run("token", "set"); code != exitOK || stderr != "Token saved.\n" {
		t.Fatalf("token set = %d, %q", code, stderr)
	}
	path := w.dirs().TokenFile()
	if tok, err := store.ReadToken(path); err != nil || tok != "github_pat_abc" {
		t.Errorf("the saved token = %q, %v", tok, err)
	}
	// The token goes to the API with check.
	w.gh.SetToken("github_pat_abc")
	w.run("add", "keepassxreboot/keepassxc")
	if r := w.gh.Requests(); r[0].Authorization != "Bearer github_pat_abc" {
		t.Errorf("the API request carried %q, want the saved token", r[0].Authorization)
	}
	// From the terminal, not shown.
	w.person, w.stdin = true, "github_pat_def"
	if code, _, stderr := w.run("token", "set"); code != exitOK || !strings.Contains(stderr, "GitHub token (not shown): ") {
		t.Errorf("token set in a terminal = %d, %q", code, stderr)
	}
	if code, _, _ := w.run("token", "remove"); code != exitOK {
		t.Errorf("token remove = %d", code)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("after token remove the file is still there: %v", err)
	}
	w.person, w.stdin = false, "has spaces in it\n"
	if code, _, _ := w.run("token", "set"); code != exitFailure {
		t.Errorf("token set of a bad token = %d, want 1", code)
	}
}

func TestTokenFileTooOpen(t *testing.T) {
	w := newWorld(t)
	w.stdin = "github_pat_abc\n"
	w.run("token", "set")
	if err := os.Chmod(w.dirs().TokenFile(), 0o644); err != nil {
		t.Fatal(err)
	}
	w.run("add", "keepassxreboot/keepassxc")
	_, _, stderr := w.run("check")
	if !strings.Contains(stderr, "can be read by others") || !strings.Contains(stderr, "not using it (run: chmod 600") {
		t.Errorf("check with a token file others can read: stderr %q, want it ignored and how to fix it", stderr)
	}
	if r := w.gh.Requests(); r[len(r)-1].Authorization != "" {
		t.Errorf("the token from a file others can read was sent: %q", r[len(r)-1].Authorization)
	}
}

func TestInfo(t *testing.T) {
	w := newWorld(t)
	w.addOnly("keepassxreboot/keepassxc")
	code, stdout, _ := w.run("info", "keepassxc")
	for _, want := range []string{"Program\tkeepassxc\n", "Repository\tkeepassxreboot/keepassxc (GitHub ID 52733423)\n", "File\tKeePassXC-{version}-x86_64.AppImage\n", "Installed\tunknown\n"} {
		if code != exitOK || !strings.Contains(stdout, want) {
			t.Errorf("info keepassxc = %d, %q; want %q in it", code, stdout, want)
		}
	}
	code, stdout, _ = w.run("info")
	for _, want := range []string{"System\tFedora Linux 45\n", "Packages\trpm\n", "Processor\tx86_64\n", "GitHub token\tnone"} {
		if code != exitOK || !strings.Contains(stdout, want) {
			t.Errorf("info = %d, %q; want %q in it", code, stdout, want)
		}
	}
	w.vars["GITHUB_TOKEN"] = "x"
	if _, stdout, _ := w.run("info"); !strings.Contains(stdout, "GitHub token\tfrom GITHUB_TOKEN\n") {
		t.Errorf("info with GITHUB_TOKEN = %q", stdout)
	}
}

// TestLockBusy checks a changing command while another run holds the
// lock: a script waits a while, then fails saying why.
func TestLockBusy(t *testing.T) {
	w := newWorld(t)
	d := w.dirs()
	l, err := store.AcquireLock(t.Context(), d.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Release() }()
	start := time.Now()
	code, _, stderr := w.run("add", "keepassxreboot/keepassxc")
	if code != exitFailure || !strings.Contains(stderr, "waiting for another relup (PID") || !strings.Contains(stderr, "another relup is running") {
		t.Errorf("add while locked = %d, %q; want a wait, then exit 1", code, stderr)
	}
	if d := time.Since(start); d < 250*time.Millisecond {
		t.Errorf("add gave up after %v, want it to wait", d)
	}
	// Read-only commands don't wait.
	if code, _, _ := w.run("list"); code != exitOK {
		t.Errorf("list while locked = %d, want 0", code)
	}
}

func TestConfigNewer(t *testing.T) {
	w := newWorld(t)
	path := w.dirs().ConfigFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	data := `{"format": 99, "programs": [{"name": "zen", "repo_id": 1, "owner": "zen-browser", "repo": "desktop", "future": 1}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, stdout, _ := w.run("list"); code != exitOK || !strings.HasPrefix(stdout, "zen\t") {
		t.Errorf("list with a newer config = %d, %q; want it read", code, stdout)
	}
	if code, _, stderr := w.run("remove", "--yes", "zen"); code != exitFailure || !strings.Contains(stderr, "newer version") {
		t.Errorf("remove with a newer config = %d, %q; want refused", code, stderr)
	}
	// Refused before anything is asked: no question, no request.
	w.person, w.stdin = true, "y\n"
	if code, _, stderr := w.run("remove", "zen"); code != exitFailure || strings.Contains(stderr, "Stop tracking") || !strings.Contains(stderr, "newer version") {
		t.Errorf("remove with a newer config, a person present = %d, %q; want refused before the question", code, stderr)
	}
	before := len(w.gh.Requests())
	if code, _, stderr := w.run("add", "keepassxreboot/keepassxc"); code != exitFailure || !strings.Contains(stderr, "newer version") {
		t.Errorf("add with a newer config = %d, %q; want refused", code, stderr)
	}
	if n := len(w.gh.Requests()); n != before {
		t.Errorf("add with a newer config asked GitHub %d times, want never", n-before)
	}
}

// TestCtrlCAtQuestion checks that a stop while a question waits ends the
// run at once, changing nothing, whatever is typed afterwards.
func TestCtrlCAtQuestion(t *testing.T) {
	w := newWorld(t)
	w.run("add", "keepassxreboot/keepassxc")
	w.person = true
	in, typed := io.Pipe()
	defer func() { _ = typed.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	start := time.Now()
	code, _, stderr := w.runCtx(ctx, in, "remove", "keepassxc")
	if code != exitFailure || time.Since(start) > 5*time.Second {
		t.Errorf("remove stopped at its question = %d after %v, %q; want 1 at once", code, time.Since(start), stderr)
	}
	go func() { _, _ = typed.Write([]byte("y\n")) }()
	if n := len(w.config().Programs); n != 1 {
		t.Errorf("a stopped remove changed the config: %d programs", n)
	}
}

// TestOutputCleaned checks that text from outside never reaches the
// terminal raw: a right-to-left override in a saved program's
// fields and in an argument echoed in an error.
func TestOutputCleaned(t *testing.T) {
	w := newWorld(t)
	path := w.dirs().ConfigFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	data := `{"format": 1, "programs": [{"name": "zen", "repo_id": 1, "owner": "zen-browser", "repo": "desktop", "product": "\u202eauth-", "file_pattern": "zen-{version}\u202e.AppImage"}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"info", "zen"}, {"list"}, {"remove", "--yes", "\u202ezen"}, {"add", "\u202eo/r"}} {
		_, stdout, stderr := w.run(args...)
		if strings.ContainsRune(stdout+stderr, '\u202e') {
			t.Errorf("relup %q wrote a right-to-left override: %q, %q", args, stdout, stderr)
		}
	}
}

// TestAddOffline checks that add never works from saved answers: after a
// cancelled add saved GitHub's answers, a retry while GitHub fails is
// refused, saying why.
func TestAddOffline(t *testing.T) {
	w := newWorld(t)
	w.person, w.stdin = true, "\n"
	if code, _, stderr := w.run("add", "ente-io/ente"); code != exitOK || !strings.Contains(stderr, "Cancelled") {
		t.Fatalf("add, cancelled = %d, %q", code, stderr)
	}
	w.person = false
	w.gh.FailNext(100, http.StatusBadGateway)
	code, _, stderr := w.run("add", "ente-io/ente")
	if code != exitFailure || !strings.Contains(stderr, "adding needs GitHub") {
		t.Errorf("add with GitHub failing = %d, %q; want refused", code, stderr)
	}
	if n := len(w.config().Programs); n != 0 {
		t.Errorf("add with GitHub failing saved %d programs", n)
	}
}

// TestDamagedConfig checks that read-only commands name a damaged
// config.json, and a changing one needs a person, even with --yes, and offers
// the previous good copy, then starting again.
func TestDamagedConfig(t *testing.T) {
	w := newWorld(t)
	w.addOnly("keepassxreboot/keepassxc")
	w.run("add", "ente-io/ente") // nobody to choose: nothing saved
	path := w.dirs().ConfigFile()
	damage := func() {
		t.Helper()
		if err := os.WriteFile(path, []byte(`{"format": 1, "programs": [`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	damage()
	if code, _, stderr := w.run("list"); code != exitFailure || !strings.Contains(stderr, "the next 'relup add' or 'relup remove' in a terminal offers to restore or reset it") {
		t.Errorf("list with a damaged config = %d, %q", code, stderr)
	}
	if code, _, _ := w.run("remove", "--yes", "keepassxc"); code != exitSkipped {
		t.Errorf("remove --yes with a damaged config and nobody to ask = %d, want %d", code, exitSkipped)
	}

	// No previous good copy yet (one write so far): starting again is offered.
	w.person, w.stdin = true, "y\n"
	code, _, stderr := w.run("--yes", "remove", "keepassxc")
	if !strings.Contains(stderr, "Start again with no programs?") || !strings.Contains(stderr, "no such program") || code != exitFailure {
		t.Errorf("remove after starting again = %d, %q", code, stderr)
	}
	if _, err := os.Stat(path + ".damaged"); err != nil {
		t.Errorf("the damaged file wasn't kept: %v", err)
	}

	// Two writes: a previous good copy exists.
	w.person = false
	w.addOnly("keepassxreboot/keepassxc")
	w.stdin = "1\n"
	w.person = true
	w.run("add", "ente-io/ente")
	damage()
	w.stdin = "\n\n" // --yes doesn't answer these questions
	if code, _, stderr := w.run("remove", "--yes", "keepassxc"); code != exitOK || !strings.Contains(stderr, "Cancelled") {
		t.Errorf("remove --yes, both questions answered no = %d, %q; want cancelled", code, stderr)
	}
	if code, _, _ := w.run("list"); code != exitFailure {
		t.Errorf("after cancelling, list = %d; want the config still damaged", code)
	}
	w.stdin = "y\n"
	code, _, stderr = w.run("remove", "--yes", "keepassxc")
	if code != exitOK || !strings.Contains(stderr, "Restored from the previous copy") || !strings.Contains(stderr, "Stopped tracking keepassxc") {
		t.Errorf("remove after restoring = %d, %q", code, stderr)
	}
}

// TestTokenHiddenWhenStdinIsATerminal checks that a token typed at a
// terminal is never shown, even when stderr isn't a terminal
// ('relup token set 2>log'): hidden input depends on stdin alone.
func TestTokenHiddenWhenStdinIsATerminal(t *testing.T) {
	w := newWorld(t)
	w.inTerminal, w.stdin = true, "github_pat_abc"
	code, _, stderr := w.run("token", "set")
	if code != exitOK || !strings.Contains(stderr, "GitHub token (not shown): ") {
		t.Errorf("token set, stdin a terminal and stderr not = %d, %q; want the hidden prompt", code, stderr)
	}
	// With the terminal known, the prompt goes there, where it's seen.
	w.tty = &bytes.Buffer{}
	code, _, stderr = w.run("token", "set")
	if code != exitOK || w.tty.String() != "GitHub token (not shown): \n" || strings.Contains(stderr, "not shown") {
		t.Errorf("token set, stderr not the terminal = %d, terminal %q, stderr %q; want the prompt on the terminal", code, w.tty.String(), stderr)
	}
}

// TestTokenStopWhileReading checks that a script's token set waiting for
// its input stops at once on Ctrl-C, saving nothing, and that it doesn't
// hold the lock meanwhile.
func TestTokenStopWhileReading(t *testing.T) {
	w := newWorld(t)
	in, typed := io.Pipe()
	defer func() { _ = typed.Close() }()
	ctx, cancel := context.WithCancel(t.Context())
	type result struct {
		code   int
		stderr string
	}
	done := make(chan result, 1)
	go func() {
		code, _, stderr := w.runCtx(ctx, in, "token", "set")
		done <- result{code, stderr}
	}()
	time.Sleep(50 * time.Millisecond)
	lockCtx, lockCancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer lockCancel()
	l, err := store.AcquireLock(lockCtx, w.dirs().LockFile(), nil)
	if err != nil {
		t.Errorf("token set waiting for input held the lock: %v", err)
	} else {
		_ = l.Release()
	}
	cancel()
	select {
	case r := <-done:
		if r.code != exitFailure {
			t.Errorf("token set stopped while reading = %d, %q; want 1 (main gives the signal's code)", r.code, r.stderr)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("token set didn't stop while waiting for input")
	}
	go func() { _, _ = typed.Write([]byte("github_pat_late\n")) }()
	if _, err := os.Stat(w.dirs().TokenFile()); !os.IsNotExist(err) {
		t.Errorf("a stopped token set saved a token: %v", err)
	}
}

func TestTokenLimits(t *testing.T) {
	w := newWorld(t)
	w.stdin = strings.Repeat("a", 5000) + "\n"
	if code, _, stderr := w.run("token", "set"); code != exitFailure {
		t.Errorf("token set of 5000 bytes = %d, %q; want refused", code, stderr)
	}
	w.stdin = strings.Repeat("a", 4095) + "\n"
	if code, _, stderr := w.run("token", "set"); code != exitOK {
		t.Fatalf("token set of 4095 bytes = %d, %q", code, stderr)
	}
	if _, err := store.ReadToken(w.dirs().TokenFile()); err != nil {
		t.Errorf("the token saved can't be read back: %v", err)
	}
	w.stdin = strings.Repeat("a", 4096) + "\n"
	if code, _, stderr := w.run("token", "set"); code != exitFailure || !strings.Contains(stderr, "too long") {
		t.Errorf("token set of 4096 bytes = %d, %q; want refused: ReadToken couldn't read it", code, stderr)
	}
	w.stdin = ""
	if code, _, stderr := w.run("token", "set"); code != exitFailure || !strings.Contains(stderr, "no token") {
		t.Errorf("token set with no input = %d, %q; want no token", code, stderr)
	}
}

func TestTokenRemoveMessages(t *testing.T) {
	w := newWorld(t)
	if code, _, stderr := w.run("token", "remove"); code != exitOK || stderr != "No token was saved.\n" {
		t.Errorf("token remove with none saved = %d, %q", code, stderr)
	}
	w.stdin = "github_pat_abc\n"
	w.run("token", "set")
	w.vars["GITHUB_TOKEN"] = "github_pat_env"
	if code, _, stderr := w.run("token", "remove"); code != exitOK || stderr != "Token removed.\nGITHUB_TOKEN is set, and relup still uses it.\n" {
		t.Errorf("token remove with GITHUB_TOKEN set = %d, %q", code, stderr)
	}
}

// TestCheckPipedProblems checks that a script's check names what kept a
// program from being checked, with the saved answer's age, even under --quiet.
func TestCheckPipedProblems(t *testing.T) {
	w := newWorld(t)
	w.addOnly("keepassxreboot/keepassxc")
	w.gh.SetRateLimit(0, testNow.Add(time.Hour))
	code, stdout, stderr := w.run("check", "--quiet")
	if code != exitFailure || stdout != "keepassxc\t-\t2.8.0\tunknown\n" {
		t.Errorf("check at the rate limit = %d, %q; want exit 1 and the saved answer", code, stdout)
	}
	if !strings.Contains(stderr, "relup: keepassxc: GitHub's rate limit was reached until ") || !strings.Contains(stderr, "shown from the answer saved just now") {
		t.Errorf("check at the rate limit: stderr %q; want the limit, its reset and the answer's age", stderr)
	}
}

// TestTokenNotes checks what add and check say about the token: rejected
// (where it came from) and, at the rate limit, suggested.
func TestTokenNotes(t *testing.T) {
	w := newWorld(t)
	w.gh.SetToken("github_pat_good")
	w.vars["GITHUB_TOKEN"] = "github_pat_bad"
	code, _, stderr := w.run("add", "keepassxreboot/keepassxc")
	if code != exitOK || !strings.Contains(stderr, "GitHub rejected the token in GITHUB_TOKEN (expired or revoked?): replace or unset it.") {
		t.Errorf("add with a rejected GITHUB_TOKEN = %d, %q", code, stderr)
	}
	delete(w.vars, "GITHUB_TOKEN")
	w.stdin = "github_pat_bad\n"
	w.run("token", "set")
	if _, _, stderr := w.run("check"); !strings.Contains(stderr, "GitHub rejected the saved token (expired or revoked?): replace it with 'relup token set'.") {
		t.Errorf("check with a rejected saved token: stderr %q", stderr)
	}
	w.run("token", "remove")
	w.gh.SetRateLimit(0, testNow.Add(time.Hour))
	code, _, stderr = w.run("add", "ente-io/ente")
	if code != exitFailure || !strings.Contains(stderr, "A GitHub token raises the limit") {
		t.Errorf("add at the rate limit = %d, %q; want a token suggested", code, stderr)
	}
}

// TestListUnreadableAnswer checks that one saved answer that can't be read
// doesn't hide the other programs: "-" for it, named on stderr, exit 1.
func TestListUnreadableAnswer(t *testing.T) {
	w := newWorld(t)
	w.addOnly("keepassxreboot/keepassxc")
	w.person, w.stdin = true, "1\n"
	w.run("add", "ente-io/ente")
	cache := store.NewCache(w.dirs().GitHubCache())
	path := "/repositories/52733423/releases?per_page=100&page=1"
	saved, ok := cache.Get(path)
	if !ok {
		t.Fatalf("nothing saved for %s", path)
	}
	saved.Body = []byte("not JSON")
	if err := cache.Put(path, saved); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := w.run("list")
	want := "ente-auth\tente-io/ente\t-\t4.4.27\t2026-12-15T12:00:00Z\nkeepassxc\tkeepassxreboot/keepassxc\t-\t-\t-\n"
	if code != exitFailure || stdout != want || !strings.Contains(stderr, "relup: keepassxc: ") {
		t.Errorf("list with an unreadable answer = %d, %q, %q; want %q, exit 1, keepassxc named", code, stdout, stderr, want)
	}
}

// TestLockHolderUnknown checks the waiting message when the lock's holder
// didn't write its PID (another tool holding it): no "PID 0", and no
// "Ctrl-C" for a script.
func TestLockHolderUnknown(t *testing.T) {
	w := newWorld(t)
	path := w.dirs().LockFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil { //nolint:gosec // G115: a file descriptor fits in an int
		t.Fatal(err)
	}
	code, _, stderr := w.run("remove", "--yes", "zen")
	if want := "waiting for another relup…\nrelup: another relup is running; try again when it has finished\nLog: ~/.local/state/relup/relup.log\n"; code != exitFailure || stderr != want {
		t.Errorf("remove while an unknown process holds the lock = %d, %q; want %q", code, stderr, want)
	}
}

func TestInfoTokenUnreadable(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads any file")
	}
	w := newWorld(t)
	w.stdin = "github_pat_abc\n"
	w.run("token", "set")
	if err := os.Chmod(w.dirs().TokenFile(), 0); err != nil {
		t.Fatal(err)
	}
	if _, stdout, _ := w.run("info"); !strings.Contains(stdout, "GitHub token\tnot used: reading the token: ") {
		t.Errorf("info with a token file relup can't read = %q; want it not used, and why", stdout)
	}
}

// TestQuestions checks the ways a question ends: Ctrl-D cancels, a number
// out of range is asked again, and with nobody to answer an ordinary
// question with a default takes it.
func TestQuestions(t *testing.T) {
	w := newWorld(t)
	w.run("add", "keepassxreboot/keepassxc")
	w.person, w.stdin = true, ""
	if code, _, stderr := w.run("remove", "keepassxc"); code != exitOK || !strings.Contains(stderr, "Cancelled.") {
		t.Errorf("remove answered with Ctrl-D = %d, %q; want cancelled", code, stderr)
	}
	w.stdin = "9\nx\n2\n"
	code, _, stderr := w.run("add", "ente-io/ente")
	if code != exitOK || strings.Count(stderr, "A number from 1 to 2 (Enter cancels): ") != 2 || !strings.Contains(stderr, "Added ente-cli") {
		t.Errorf("add choosing 9, x, then 2 = %d, %q; want asked again twice, then ente-cli", code, stderr)
	}

	// Only pre-releases: the question's default (no) without a person.
	w.gh.AddRepo(githubtest.Repo{ID: 77, Owner: "o", Name: "beta", Releases: []githubtest.Release{
		{ID: 70, TagName: "v0.9.0-rc1", Prerelease: true, PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 700, Name: "beta-0.9.0-rc1-x86_64.AppImage", Data: elfHeader(true)}}},
	}})
	w.person = false
	code, _, stderr = w.run("add", "o/beta")
	if code != exitOK || !strings.Contains(stderr, "nothing to install until a release that isn't a pre-release") {
		t.Errorf("add of only pre-releases with nobody to answer = %d, %q; want added, not following them", code, stderr)
	}
	for _, p := range w.config().Programs {
		if p.Name == "beta" && p.Prereleases {
			t.Errorf("beta follows pre-releases; the default is no")
		}
	}
}

// TestAddNameTaken checks that relup's own name and a name already taken
// are never given; a person is asked for another, offered one with a
// number.
func TestAddNameTaken(t *testing.T) {
	w := newWorld(t)
	w.gh.AddRepo(githubtest.Repo{ID: 88, Owner: "someone", Name: "relup", Releases: []githubtest.Release{
		{ID: 80, TagName: "1.0", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 800, Name: "relup-1.0-x86_64.AppImage", Data: elfHeader(true)}}},
	}})
	w.gh.AddRepo(githubtest.Repo{ID: 89, Owner: "fork", Name: "KeePassXC", Releases: []githubtest.Release{
		{ID: 90, TagName: "2.8.0", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 900, Name: "KeePassXC-2.8.0-x86_64.AppImage", Data: elfHeader(true)}}},
	}})
	if code, _, stderr := w.run("add", "someone/relup"); code != exitOK || !strings.Contains(stderr, "Added relup-2 ") {
		t.Errorf("add of a program called relup = %d, %q; want it named relup-2", code, stderr)
	}
	w.run("add", "keepassxreboot/keepassxc")
	w.person, w.stdin = true, "zen$(x)\nrelup-2\n"+strings.Repeat("a", 65)+"\nKPX\n"
	code, _, stderr := w.run("add", "fork/KeePassXC")
	if code != exitOK || !strings.Contains(stderr, "The name keepassxc is taken. Name for this program [keepassxc-2]: ") || !strings.Contains(stderr, "another program is called relup-2") || !strings.Contains(stderr, "at most 64 characters") || !strings.Contains(stderr, "Added kpx ") {
		t.Errorf("add with its name taken = %d, %q; want asked until a free name, kept lowercase", code, stderr)
	}
	// The name as saved is the one commands find.
	if code, _, stderr := w.run("info", "kpx"); code != exitOK {
		t.Errorf("info kpx = %d, %q", code, stderr)
	}
}

// TestRemoveForgetsRecord checks that removing a program removes its record
// in state.json too, and only its own, so a later program given its name
// inherits nothing.
func TestRemoveForgetsRecord(t *testing.T) {
	w := newWorld(t)
	w.run("add", "keepassxreboot/keepassxc")
	d := w.dirs()
	l, err := store.AcquireLock(t.Context(), d.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	err = l.UpdateState(d, func(s *store.State) error {
		s.Programs = []store.ProgramState{{Name: "keepassxc"}, {Name: "other"}}
		return nil
	})
	if err := errors.Join(err, l.Release()); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := w.run("remove", "--yes", "keepassxc"); code != exitOK || !strings.Contains(stderr, "Stopped tracking keepassxc.") {
		t.Errorf("remove --yes = %d, %q", code, stderr)
	}
	s, _, err := store.LoadState(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Programs) != 1 || s.Programs[0].Name != "other" {
		t.Errorf("after remove, state.json has %+v; want only the other program's record", s.Programs)
	}
}

// TestAddStoppedQuietly checks that Ctrl-C during add's release lookups
// ends it with nothing said, not even what was learned about the token:
// main's exit code says how it stopped.
func TestAddStoppedQuietly(t *testing.T) {
	w := newWorld(t)
	w.gh.SetToken("github_pat_good")
	w.vars["GITHUB_TOKEN"] = "github_pat_bad"
	// The repository, rejected with the token and asked again without it,
	// then the releases, which wait until the stop.
	w.gh.SetDelayAfter(2, time.Minute)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for w.gh.Started() < 3 && ctx.Err() == nil {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	code, _, stderr := w.runCtx(ctx, strings.NewReader(""), "add", "keepassxreboot/keepassxc")
	if code != exitFailure || stderr != "" {
		t.Errorf("add stopped during its lookups = %d, %q; want 1 and nothing said", code, stderr)
	}
	if r := w.gh.Requests(); len(r) < 2 || r[0].Status != http.StatusUnauthorized {
		t.Errorf("requests before the stop = %+v; want the token rejected first", r)
	}
}

// TestRemoveStateFile checks state.json at remove, a changing
// command: a newer file stops it before any question, and a
// damaged one needs a person, who is offered starting again.
func TestRemoveStateFile(t *testing.T) {
	w := newWorld(t)
	w.run("add", "keepassxreboot/keepassxc")
	path := w.dirs().StateFile()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"format": 99, "programs": []}`)
	w.person, w.stdin = true, "y\n"
	if code, _, stderr := w.run("remove", "keepassxc"); code != exitFailure || strings.Contains(stderr, "Stop tracking") || !strings.Contains(stderr, "newer version") {
		t.Errorf("remove with a newer state.json = %d, %q; want refused before the question", code, stderr)
	}

	write(`{"format": 1, "programs": [`)
	w.person = false
	if code, _, stderr := w.run("remove", "--yes", "keepassxc"); code != exitSkipped || !strings.Contains(stderr, "state.json is damaged") {
		t.Errorf("remove --yes with a damaged state.json, nobody to ask = %d, %q; want exit 3", code, stderr)
	}
	w.person, w.stdin = true, "y\ny\n"
	code, _, stderr := w.run("remove", "keepassxc")
	if code != exitOK || !strings.Contains(stderr, "Start again with no records? relup will no longer know what it installed") || !strings.Contains(stderr, "Stopped tracking keepassxc.") {
		t.Errorf("remove with a damaged state.json, starting again = %d, %q", code, stderr)
	}
	if _, err := os.Stat(path + ".damaged"); err != nil {
		t.Errorf("the damaged state.json wasn't kept: %v", err)
	}
}

func TestBoundedLine(t *testing.T) {
	max := 8
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"12345678\n", "12345678", false},
		{"12345678\r\n", "12345678", false},
		{"12345678", "12345678", false},
		{"123456789\n", "", true},
		{"123456789", "", true},
		{"\n", "", false},
	}
	for _, tt := range tests {
		got, err := boundedLine(bufio.NewReaderSize(strings.NewReader(tt.in), 16), max)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("boundedLine(%q, %d) = %q, %v; want %q, error %v", tt.in, max, got, err, tt.want, tt.wantErr)
		}
	}
	if _, err := boundedLine(bufio.NewReaderSize(strings.NewReader(strings.Repeat("a", 100)+"\n"), 16), max); err == nil {
		t.Error("boundedLine() of a line longer than the reader's buffer = nil error")
	}
}

// TestSortedByName checks that list, check and update show the programs by
// name, not in the order they were added.
func TestSortedByName(t *testing.T) {
	w := installWorld(t)
	w.mustAdd("tool")
	w.mustAdd("old")
	for _, command := range []string{"list", "check", "update"} {
		if _, out, stderr := w.run(command); !strings.HasPrefix(out, "old\t") || !strings.Contains(out, "\ntool\t") {
			t.Errorf("%s = %q, %q; want old before tool", command, out, stderr)
		}
	}
}

// TestNewerUnreadable checks that a file of a newer relup's that this one can't
// read isn't taken for a damaged one, nor for an empty one.
func TestNewerUnreadable(t *testing.T) {
	for _, file := range []string{"config.json", "state.json"} {
		t.Run(file, func(t *testing.T) {
			w := updateWorld(t)
			path := w.dirs().ConfigFile()
			if file == "state.json" {
				path = w.dirs().StateFile()
			}
			const body = `{"format":99,"programs":{}}`
			w.put(path, body)
			for _, args := range [][]string{{"add", "o/three"}, {"remove", "one"}, {"list"}} {
				code, stderr := w.answer("y\ny\n", args...)
				if code != exitFailure || !strings.Contains(stderr, "format 99") || strings.Contains(stderr, "damaged") {
					t.Errorf("%v = %d, %q; want it to say the file is from a newer relup", args, code, stderr)
				}
				if now, _ := os.ReadFile(path); string(now) != body {
					t.Fatalf("%v changed the file to %q", args, now)
				}
			}
		})
	}
}
