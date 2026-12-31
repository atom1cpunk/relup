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

// selfRepoID is GitHub's ID for relup's own repository, which add refuses:
// relup updates itself.
const selfRepoID = 1471179544

// scriptLockWait is how long a run without a person waits for another
// relup to finish.
const scriptLockWait = 60 * time.Second

// cacheMaxAge is how long a saved GitHub answer is kept unused.
const cacheMaxAge = 30 * 24 * time.Hour

// An app is one run of a command: its environment, flags and folders.
type app struct {
	env
	flags globalFlags
	dirs  store.Dirs
	// readToken is token's answer, once it was asked: what's wrong with the
	// token file is said only once.
	readToken *string
	log       *store.Log // this action's; nil for a command that isn't logged
	// packageLog is the package tool's own log, once that tool failed.
	packageLog string
	// told: a problem was reported, which the log may tell more about.
	told bool
	// toolSaid: the package tool ended without doing its work, and said why.
	toolSaid bool
}

// shown returns text as the user sees it: cleaned, and their home folder as
// "~".
func (a *app) shown(text string) string { return store.ShortPaths(safetext.Text(text), a.home) }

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
		message(a.stderr, a.shown(fmt.Sprintf(format, args...)))
	}
}

// sayDone says what was installed, without the final stop. When GitHub had no
// digest to check it with, that's said too, and --quiet doesn't hide it.
func (a *app) sayDone(digest, format string, args ...any) {
	line := fmt.Sprintf(format, args...)
	if digest != "" {
		a.say("%s.\n", line)
		return
	}
	message(a.stderr, a.shown(line+" (no digest).\n"))
}

// fail reports an error on stderr and returns exitFailure. The message is
// cleaned: errors carry text from GitHub and servers.
func (a *app) fail(format string, args ...any) int {
	a.tell(format, args...)
	return exitFailure
}

// tell writes an error, or why something wasn't done, to stderr and the log.
func (a *app) tell(format string, args ...any) {
	text := safetext.Line(fmt.Sprintf(format, args...))
	message(a.stderr, name+": "+a.shown(text)+"\n")
	a.told = true
	a.log.Told(text)
}

// tokenFromEnv reports whether GITHUB_TOKEN is set: it wins over the token
// file.
func (a *app) tokenFromEnv() bool { return strings.TrimSpace(a.getenv("GITHUB_TOKEN")) != "" }

// token returns the GitHub token for this run: GITHUB_TOKEN wins over the
// token file. A token file relup won't use is said and ignored.
func (a *app) token() string {
	if a.readToken == nil {
		t := a.findToken()
		a.readToken = &t
	}
	return *a.readToken
}

func (a *app) findToken() string {
	if a.tokenFromEnv() {
		return strings.TrimSpace(a.getenv("GITHUB_TOKEN"))
	}
	t, err := store.ReadToken(a.dirs.TokenFile())
	var tfe *store.TokenFileError
	switch {
	case errors.As(err, &tfe):
		a.log.Printf("%v; not using it", tfe)
		a.say("%s: the token file %s %s; not using it (%s)\n", name, tfe.Path, tfe.Problem, tfe.Fix)
	case err != nil && !errors.Is(err, os.ErrNotExist):
		a.log.Printf("%v; going on without a token", err)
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
		s := github.NewSession(nil, cache, a.now(), 0)
		s.Log = a.log
		return s, false
	}
	o := a.fetchOptions
	o.Token = a.token()
	o.UserAgent = name + "/" + a.version.Version
	s := github.NewSession(fetch.New(o), cache, a.now(), maxAge)
	s.Log = a.log
	return s, o.Token != ""
}

// tokenNotes says what a session learned about the token: GitHub rejected
// it, or the rate limit was reached without one.
func (a *app) tokenNotes(s *github.Session, hasToken bool) {
	switch {
	case s.TokenRejected() && a.tokenFromEnv():
		a.say("GitHub rejected the token in GITHUB_TOKEN (expired or revoked?): replace or unset it.\n")
	case s.TokenRejected():
		a.say("GitHub rejected the saved token (expired or revoked?): replace it with '%s token set'.\n", name)
	}
	if s.Limited() && !hasToken {
		a.say("A GitHub token raises the limit: '%s token set'.\n", name)
	}
}

// target reads the system files are chosen for.
func (a *app) target() (core.Target, *system.System, error) {
	sys, err := a.detect()
	if err != nil {
		return core.Target{}, nil, err
	}
	a.log.Debugf("system: %s, %s, %s packages", sys.OS.PrettyName, sys.Arch, sys.Format)
	return core.Target{Format: sys.Format, GoArch: a.goarch, OS: sys.OS}, sys, nil
}

// lock takes relup's lock for a changing command: a person waits, told
// once, until it's free or Ctrl-C; a script waits up to a minute.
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
		if a.person {
			a.say("waiting for another %s%s… (Ctrl-C cancels)\n", name, pidText(pid))
		} else {
			a.say("waiting for another %s%s…\n", name, pidText(pid))
		}
	})
	var busy *store.BusyError
	if errors.As(err, &busy) && !errors.Is(err, context.DeadlineExceeded) {
		return nil, err // stopped while waiting: the stop's cause
	}
	if errors.As(err, &busy) {
		return nil, fmt.Errorf("another %s is running%s; try again when it has finished", name, pidText(busy.PID))
	}
	if err == nil {
		l.Log = a.log
	}
	return l, err
}

// pidText returns " (PID 1234)" for a process, or "" when its ID isn't
// known (0).
func pidText(pid int) string {
	if pid == 0 {
		return ""
	}
	return fmt.Sprintf(" (PID %d)", pid)
}

// loadConfig reads config.json for a read-only command, which only names
// a damaged file.
func (a *app) loadConfig() (store.Config, error) {
	c, status, err := store.LoadConfig(a.dirs)
	if status == store.Damaged {
		return c, fmt.Errorf("%v; the next '%s add' or '%s remove' in a terminal offers to restore or reset it", err, name, name)
	}
	return c, unlessRead(err)
}

// loadState reads state.json for a read-only command, as loadConfig reads
// config.json.
func (a *app) loadState() (store.State, error) {
	s, status, err := store.LoadState(a.dirs)
	if status == store.Damaged {
		return s, fmt.Errorf("%v; the next '%s add' or '%s remove' in a terminal offers to restore or reset it", err, name, name)
	}
	return s, unlessRead(err)
}

// unlessRead returns err, but nil for a newer relup's file that this one could
// read: that's enough for a read-only command.
func unlessRead(err error) error {
	var newer *store.NewerError
	if errors.As(err, &newer) && !newer.Unreadable {
		return nil
	}
	return err
}

// changingConfig reads config.json for a changing command, holding the
// lock. A file written by a newer relup stops the command here, before it
// asks anything (a *store.NewerError). A damaged file needs a person,
// even under --yes: the previous good copy is offered first, then
// starting again with no programs; either way the damaged file is kept as
// config.json.damaged.
func (a *app) changingConfig(ctx context.Context, l *store.Lock) (store.Config, error) {
	c, status, err := store.LoadConfig(a.dirs)
	if status != store.Damaged {
		return c, err
	}
	err = a.repair(ctx, err, store.HasPreviousConfig(a.dirs),
		func() error { return l.RestoreConfig(a.dirs) },
		func() error { return l.ResetConfig(a.dirs) },
		"Start again with no programs? (The damaged file is kept as config.json.damaged.)")
	if err != nil {
		return c, err
	}
	c, _, err = store.LoadConfig(a.dirs)
	return c, err
}

// changingState reads state.json for a changing command that will save it,
// holding the lock, as changingConfig reads config.json: a newer file stops
// the command before it asks anything, and a damaged one is offered its
// previous good copy, then starting again, which means relup no longer
// knows what it installed.
func (a *app) changingState(ctx context.Context, l *store.Lock) (store.State, error) {
	s, status, err := store.LoadState(a.dirs)
	if status != store.Damaged {
		return s, err
	}
	err = a.repair(ctx, err, store.HasPreviousState(a.dirs),
		func() error { return l.RestoreState(a.dirs) },
		func() error { return l.ResetState(a.dirs) },
		"Start again with no records? relup will no longer know what it installed; the files stay. (The damaged file is kept as state.json.damaged.)")
	if err != nil {
		return s, err
	}
	s, _, err = store.LoadState(a.dirs)
	return s, err
}

// repair offers a damaged file's previous good copy (restore), then
// starting again (reset), with startAgain as that question. Both
// questions need a person, even under --yes. nil means one was done.
func (a *app) repair(ctx context.Context, damaged error, hasPrevious bool, restore, reset func() error, startAgain string) error {
	a.log.Printf("%v", damaged)
	a.say("%s: %v\n", name, damaged)
	if hasPrevious {
		yes, err := a.confirmAlways(ctx, "Restore the previous good copy?")
		if err != nil {
			return err
		}
		if yes {
			if err := restore(); err != nil {
				return err
			}
			a.say("Restored from the previous copy; the last change may be missing.\n")
			return nil
		}
	}
	yes, err := a.confirmAlways(ctx, startAgain)
	if err != nil {
		return err
	}
	if !yes {
		return errCancelled
	}
	return reset()
}

// ask asks a person a question on stderr and reads one line. It fails when
// nobody can answer, and returns ctx's error at once when ctx ends
// (Ctrl-C), so a stopped run never acts on an answer typed afterwards.
// Ctrl-D (the end of input) cancels. The answer is logged.
func (a *app) ask(ctx context.Context, prompt string) (string, error) {
	answer, err := a.answer(ctx, prompt)
	if err == nil {
		a.log.Printf("you typed %q: %s", answer, prompt)
	} else {
		a.unanswered(prompt, err)
	}
	return answer, err
}

// unanswered logs a question that got no answer.
func (a *app) unanswered(question string, err error) {
	switch {
	case errors.Is(err, errCancelled):
		a.log.Printf("you cancelled: %s", question)
	case errors.Is(err, errNoPerson):
		a.log.Printf("nobody to ask: %s", question)
	}
}

// answer is ask without the log, for the questions that log what their
// answer means.
func (a *app) answer(ctx context.Context, prompt string) (string, error) {
	if !a.person {
		return "", errNoPerson
	}
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	message(a.stderr, a.shown(prompt))
	line, err := a.readLine(ctx)
	switch {
	case ctx.Err() != nil:
		message(a.stderr, "\n")
		return "", ctx.Err() // main's exit code gives the signal
	case errors.Is(err, io.EOF):
		message(a.stderr, "\n")
		return "", errCancelled
	case err != nil:
		return "", fmt.Errorf("reading the answer: %v", err)
	}
	return strings.TrimSpace(line), nil
}

// errNoPerson reports a question with nobody to answer it (exit 3).
var errNoPerson = errors.New("needs a person to answer")

// readLine reads a line from stdin, as the package's readLine does.
func (a *app) readLine(ctx context.Context) (string, error) {
	if a.in == nil {
		a.in = bufio.NewReader(a.stdin)
	}
	return readLine(ctx, a.in, maxLine)
}

// maxLine is the longest line relup reads: an answer or a token.
const maxLine = 4096

// readLine reads one line from r, without its line end, of at most max
// bytes. It returns ctx's error at once when ctx ends (Ctrl-C), so a
// stopped run never waits for input; the read is left behind, and nothing
// reads r again. At the end of input a last line without a line end is
// returned; io.EOF only when nothing was left.
func readLine(ctx context.Context, r *bufio.Reader, max int) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	type result struct {
		line string
		err  error
	}
	done := make(chan result, 1)
	go func() {
		line, err := boundedLine(r, max)
		done <- result{line, err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case res := <-done:
		return res.line, res.err
	}
}

func boundedLine(r *bufio.Reader, max int) (string, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > max+2 { // +2: the line end, \r\n
			return "", fmt.Errorf("a line longer than %d bytes", max)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) && len(line) > 0 {
			err = nil
		}
		s := strings.TrimRight(string(line), "\r\n")
		if len(s) > max {
			return "", fmt.Errorf("a line longer than %d bytes", max)
		}
		return s, err
	}
}

// choose asks a person to pick one of options by number; no default. A
// number out of range is asked again; Enter cancels.
func (a *app) choose(ctx context.Context, question string, options []string) (int, error) {
	i, err := a.pick(ctx, question, options)
	if err == nil {
		a.log.Printf("you chose %q: %s", options[i], question)
	}
	return i, err
}

// pick is choose for a caller that logs the answer itself.
func (a *app) pick(ctx context.Context, question string, options []string) (int, error) {
	var b strings.Builder
	b.WriteString(question + "\n")
	for i, o := range options {
		fmt.Fprintf(&b, "  %d. %s\n", i+1, safetext.Line(o))
	}
	b.WriteString("Number (Enter cancels): ")
	prompt := b.String()
	for {
		answer, err := a.answer(ctx, prompt)
		if err == nil && answer == "" {
			err = errCancelled
		}
		if err != nil {
			a.unanswered(question, err)
			return -1, err
		}
		if n, err := strconv.Atoi(answer); err == nil && n >= 1 && n <= len(options) {
			return n - 1, nil
		}
		prompt = fmt.Sprintf("A number from 1 to %d (Enter cancels): ", len(options))
	}
}

// confirm asks an ordinary yes-or-no question whose default is no: --yes
// answers yes, and with nobody to answer the default is taken.
func (a *app) confirm(ctx context.Context, question string) (bool, error) {
	if a.flags.yes {
		a.log.Printf("yes, by --yes: %s", question)
		return true, nil
	}
	if !a.person {
		a.log.Printf("no, with nobody to ask: %s", question)
		return false, nil
	}
	return a.confirmAlways(ctx, question)
}

// confirmAlways asks a yes-or-no question whose default is no, even under
// --yes: for questions a script must never answer.
func (a *app) confirmAlways(ctx context.Context, question string) (bool, error) {
	answer, err := a.answer(ctx, question+" [y/N] ")
	if err != nil {
		a.unanswered(question, err)
		return false, err
	}
	switch strings.ToLower(answer) {
	case "y", "yes":
		a.log.Printf("you said yes: %s", question)
		return true, nil
	}
	a.log.Printf("you said no: %s", question)
	return false, nil
}

// errCancelled reports a question the person cancelled.
var errCancelled = errors.New("cancelled")
