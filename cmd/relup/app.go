package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
)

// selfRepoID is GitHub's ID for relup's own repository, which add refuses
// (4a): relup updates itself (13e.10).
const selfRepoID = 1471179544

// scriptLockWait is how long a run without a person waits for another
// relup to finish (2b).
const scriptLockWait = 60 * time.Second

// cacheMaxAge is how long a saved GitHub answer is kept unused (3b.5).
const cacheMaxAge = 30 * 24 * time.Hour

// An app is one run of a command: its environment, flags and folders.
type app struct {
	env
	flags globalFlags
	dirs  store.Dirs
}

func newApp(e env, flags globalFlags) (*app, error) {
	dirs, err := store.XDGDirs(e.getenv, e.home, name)
	if err != nil {
		return nil, err
	}
	return &app{env: e, flags: flags, dirs: dirs}, nil
}

// say writes a message to stderr, unless --quiet.
func (a *app) say(format string, args ...any) {
	if !a.flags.quiet {
		message(a.stderr, safetext.Text(fmt.Sprintf(format, args...)))
	}
}

// fail reports an error on stderr and returns exitFailure. The message is
// cleaned (15.6): errors carry text from GitHub and servers.
func (a *app) fail(format string, args ...any) int {
	message(a.stderr, name+": "+safetext.Line(fmt.Sprintf(format, args...))+"\n")
	return exitFailure
}

// token returns the GitHub token for this run: GITHUB_TOKEN wins over the
// token file (3a). A token file relup won't use is said and ignored.
func (a *app) token() string {
	if t := strings.TrimSpace(a.getenv("GITHUB_TOKEN")); t != "" {
		return t
	}
	t, err := store.ReadToken(a.dirs.TokenFile())
	var tfe *store.TokenFileError
	switch {
	case errors.As(err, &tfe):
		a.say("%s: the token file %s %s; not using it (%s)\n", name, tfe.Path, tfe.Problem, tfe.Fix)
	case err != nil && !errors.Is(err, os.ErrNotExist):
		a.say("%s: %v; going on without a token\n", name, err)
	}
	return t
}

// session returns a GitHub session for one action; maxAge as in
// github.NewSession. With ask false it only reads saved answers.
func (a *app) session(ask bool, maxAge time.Duration) (*github.Session, bool) {
	cache := store.NewCache(a.dirs.GitHubCache())
	if err := cache.Clean(a.now(), cacheMaxAge); err != nil {
		a.say("%s: %v\n", name, err)
	}
	if !ask {
		return github.NewSession(nil, cache, a.now(), 0), false
	}
	o := a.fetchOptions
	o.Token = a.token()
	o.UserAgent = name + "/" + a.version.Version
	return github.NewSession(fetch.New(o), cache, a.now(), maxAge), o.Token != ""
}

// target reads the system files are chosen for.
func (a *app) target() (core.Target, *system.System, error) {
	sys, err := a.detect()
	if err != nil {
		return core.Target{}, nil, err
	}
	return core.Target{Format: sys.Format, GoArch: a.goarch, OS: sys.OS}, sys, nil
}

// lock takes relup's lock for a changing command: a person waits, told
// once, until it's free or Ctrl-C; a script waits up to a minute (2b).
func (a *app) lock(ctx context.Context) (*store.Lock, error) {
	if err := store.MkdirPrivate(a.dirs.State); err != nil {
		return nil, err
	}
	if !a.person {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.lockWait)
		defer cancel()
	}
	l, err := store.AcquireLock(ctx, a.dirs.LockFile(), func(pid int) {
		a.say("waiting for another %s (PID %d)… (Ctrl-C cancels)\n", name, pid)
	})
	var busy *store.BusyError
	if errors.As(err, &busy) && !errors.Is(err, context.DeadlineExceeded) {
		return nil, err // stopped while waiting: the stop's cause
	}
	if errors.As(err, &busy) {
		return nil, fmt.Errorf("another %s is running (PID %d); try again when it has finished", name, busy.PID)
	}
	return l, err
}

// loadConfig reads config.json for a read-only command, which only names
// a damaged file (2a).
func (a *app) loadConfig() (store.Config, error) {
	c, status, err := store.LoadConfig(a.dirs)
	if status == store.Damaged {
		return c, fmt.Errorf("%v; run a changing command (such as '%s add') in a terminal to restore or reset it", err, name)
	}
	if status == store.Newer {
		err = nil // read as well as this build can (2a)
	}
	return c, err
}

// changingConfig reads config.json for a changing command, holding the
// lock. A damaged file needs a person, even under --yes (2a): the previous good copy is
// offered first, then starting again with no programs; either way the
// damaged file is kept as config.json.damaged.
func (a *app) changingConfig(ctx context.Context, l *store.Lock) (store.Config, error) {
	c, status, err := store.LoadConfig(a.dirs)
	if status != store.Damaged {
		return c, err
	}
	a.say("%s: %v\n", name, err)
	if store.HasPreviousConfig(a.dirs) {
		yes, err := a.confirmAlways(ctx, "Restore the previous good copy?")
		if err != nil {
			return c, err
		}
		if yes {
			if err := l.RestoreConfig(a.dirs); err != nil {
				return c, err
			}
			a.say("Restored from the previous copy; the last change may be missing.\n")
			c, _, err := store.LoadConfig(a.dirs)
			return c, err
		}
	}
	yes, err := a.confirmAlways(ctx, "Start again with no programs? (The damaged file is kept as config.json.damaged.)")
	if err != nil {
		return c, err
	}
	if !yes {
		return c, errCancelled
	}
	if err := l.ResetConfig(a.dirs); err != nil {
		return c, err
	}
	c, _, err = store.LoadConfig(a.dirs)
	return c, err
}

// ask asks a person a question on stderr and reads one line. It fails when
// nobody can answer, and returns ctx's error at once when ctx ends
// (Ctrl-C), so a stopped run never acts on an answer typed afterwards.
func (a *app) ask(ctx context.Context, prompt string) (string, error) {
	if !a.person {
		return "", errNoPerson
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	message(a.stderr, safetext.Text(prompt))
	type result struct {
		line string
		err  error
	}
	done := make(chan result, 1)
	r := a.lineReader()
	go func() {
		line, err := r.ReadString('\n')
		done <- result{line, err}
	}()
	select {
	case <-ctx.Done():
		message(a.stderr, "\n")
		return "", ctx.Err() // main's exit code gives the signal
	case res := <-done:
		if res.err != nil && (res.line == "" || !errors.Is(res.err, io.EOF)) {
			return "", fmt.Errorf("reading the answer: %w", res.err)
		}
		return strings.TrimSpace(res.line), nil
	}
}

// errNoPerson reports a question with nobody to answer it (exit 3).
var errNoPerson = errors.New("needs a person to answer")

func (a *app) lineReader() *bufio.Reader {
	if a.in == nil {
		a.in = bufio.NewReader(a.stdin)
	}
	return a.in
}

// choose asks a person to pick one of options by number; no default.
func (a *app) choose(ctx context.Context, question string, options []string) (int, error) {
	var b strings.Builder
	b.WriteString(question + "\n")
	for i, o := range options {
		fmt.Fprintf(&b, "  %d. %s\n", i+1, safetext.Line(o))
	}
	b.WriteString("Number (Enter cancels): ")
	answer, err := a.ask(ctx, b.String())
	if err != nil {
		return -1, err
	}
	n, err := strconv.Atoi(answer)
	if err != nil || n < 1 || n > len(options) {
		return -1, errCancelled
	}
	return n - 1, nil
}

// confirm asks a yes-or-no question whose default is no; --yes answers
// yes (ordinary questions only, 9b).
func (a *app) confirm(ctx context.Context, question string) (bool, error) {
	if a.flags.yes {
		return true, nil
	}
	return a.confirmAlways(ctx, question)
}

// confirmAlways asks a yes-or-no question whose default is no, even under
// --yes: for questions a script must never answer.
func (a *app) confirmAlways(ctx context.Context, question string) (bool, error) {
	answer, err := a.ask(ctx, question+" [y/N] ")
	if err != nil {
		return false, err
	}
	switch strings.ToLower(answer) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// errCancelled reports a question the person cancelled.
var errCancelled = errors.New("cancelled")
