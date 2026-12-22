package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/store"
)

// cmdAdd adds a program from a github.com link or owner/repo (no search
// yet), and offers to install it. It asks about the product or the file only when
// it's unclear, and without a person that's exit 3.
func cmdAdd(ctx context.Context, a *app, args []string) int {
	owner, repoName, ok := github.ParseRef(args[0])
	if !ok {
		return a.fail("%q isn't a github.com link or owner/repo (searching by name comes in a later version)", safetext.Line(args[0]))
	}
	t, sys, err := a.target()
	if err != nil {
		return a.fail("%v", err)
	}
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	cfg, err := a.changingConfig(ctx, l)
	if code, done := a.answered(err); done {
		return code
	}
	_, err = a.changingState(ctx, l) // stops for a newer or damaged file before any question
	if code, done := a.answered(err); done {
		return code
	}

	s, hasToken := a.session(true, 0)
	defer func() {
		if ctx.Err() == nil { // stopped: nothing more is said
			a.tokenNotes(s, hasToken)
		}
	}()
	repo, from, err := s.RepoByName(ctx, owner, repoName)
	if err == nil {
		err = offline(from)
	}
	var nf *github.NotFoundError
	switch {
	case ctx.Err() != nil:
		return exitFailure
	case errors.As(err, &nf):
		a.fail("%s/%s doesn't exist on GitHub", owner, repoName)
		if !a.person || a.flags.yes {
			return exitSkipped // with a person it would be a search
		}
		return exitFailure
	case err != nil:
		return a.fail("%v", err)
	}
	if repo.ID == selfRepoID {
		return a.fail("%s updates itself: run '%s self-update'", name, name)
	}
	full := repo.Owner + "/" + repo.Name

	releases, _, from, err := s.Releases(ctx, repo.ID, 1)
	if err == nil {
		err = offline(from)
	}
	if ctx.Err() != nil {
		return exitFailure // stopped: main's exit code says how
	}
	if err != nil {
		return a.fail("%v", err)
	}
	products := core.Products(releases, t)
	var choosable []core.Product
	tracked := ""
	for _, p := range core.Choosable(products) {
		if as := trackedAs(cfg, repo.ID, p.Prefix); as != "" {
			tracked = as
			continue
		}
		choosable = append(choosable, p)
	}
	for _, p := range products {
		if p.Rolling && p.HasFile {
			a.say("%s also publishes %s (a rolling build, not supported)\n", full, safetext.Line(p.Name))
		}
	}
	var product core.Product
	switch len(choosable) {
	case 0:
		if tracked != "" {
			return a.fail("%s is already tracked as %s", full, tracked) // refused
		}
		return a.fail("no recent release of %s has a file for this system", full)
	case 1:
		product = choosable[0]
	default:
		var names []string
		for _, p := range choosable {
			names = append(names, p.Name)
		}
		i, err := a.choose(ctx, full+" publishes several programs. Which one?", names)
		if code, done := a.answered(err); done {
			return code
		}
		product = choosable[i]
	}

	p := store.Program{RepoID: repo.ID, Owner: repo.Owner, Repo: repo.Name, Product: product.Prefix}
	for _, pr := range products {
		p.Prefixes = append(p.Prefixes, pr.Prefix)
	}
	if product.OnlyPrereleases {
		yes, err := a.confirm(ctx, safetext.Line(product.Name)+" has only pre-releases so far. Follow pre-releases?")
		if code, done := a.answered(err); done {
			return code
		}
		p.Prereleases = yes
	}

	search, err := core.FindRelease(ctx, s, repo.ID, core.ReleaseOptions{Prefix: p.Product, Prereleases: p.Prereleases}, core.Matcher(p, t))
	if err == nil {
		err = offline(search.From)
	}
	if ctx.Err() != nil {
		return exitFailure
	}
	if err != nil {
		return a.fail("%v", err)
	}
	ch := search.Choice
	var summary string
	var asset github.Asset
	switch {
	case !ch.Found() && !p.Prereleases && product.OnlyPrereleases:
		summary = "nothing to install until a release that isn't a pre-release"
	case !ch.Found():
		return a.fail("no release of %s has a file for this system", full)
	default:
		asset, err = a.pickFile(ctx, full, ch.Best)
		if code, done := a.answered(err); done {
			return code
		}
		p.FilePattern = core.FilePattern(asset.Name, ch.Best.Version, t)
		summary = fmt.Sprintf("%s, %s", ch.Best.Version, safetext.Line(asset.Name))
	}

	n := newProgram{repo: repo, several: len(choosable) > 1 || tracked != "", summary: summary, best: ch.Best, asset: asset, recent: search.FirstPage}
	if asset.Name == "" || core.KindOfFile(asset.Name) == core.Package {
		p.Name, err = a.programName(ctx, cfg, n, core.NameInFile(asset.Name, repo.Name), p.Product)
		if code, done := a.answered(err); done {
			return code
		}
		if code := a.track(l, p, n); code != exitOK || asset.Name == "" {
			return code
		}
		return a.addPackage(ctx, l, s, sys, p, n)
	}
	return a.addFile(ctx, l, s, cfg, sys, p, n)
}

// A newProgram is what add found out about the program it adds, or update
// about the version it installs.
type newProgram struct {
	repo    github.Repo
	several bool   // the repository publishes other programs too
	summary string // the version and the file
	best    core.Candidate
	asset   github.Asset // the file to install; empty for none yet
	recent  []github.Release
	from    string // the installed version it replaces; "" when it's new
}

// pickFile returns the file of the release c to install, asking when several
// suit this system. of names what the release is of.
func (a *app) pickFile(ctx context.Context, of string, c core.Candidate) (github.Asset, error) {
	file := c.File.File
	if file == "" {
		i, err := a.choose(ctx, fmt.Sprintf("%s %s has several files for this system. Which one?", of, c.Version), c.File.Ask)
		if err != nil {
			return github.Asset{}, err
		}
		file = c.File.Ask[i]
	}
	for _, as := range c.Release.Assets {
		if as.Name == file {
			return as, nil
		}
	}
	return github.Asset{}, fmt.Errorf("%s %s has no file %s", of, c.Version, file)
}

// track saves a new program.
func (a *app) track(l *store.Lock, p store.Program, n newProgram) int {
	err := l.UpdateConfig(a.dirs, func(c *store.Config) error {
		if other := trackedAs(*c, p.RepoID, p.Product); other != "" {
			return fmt.Errorf("another %s run added it as %s", name, other)
		}
		if err := core.CheckName(*c, p.Name, name); err != nil {
			return err
		}
		c.Programs = append(c.Programs, p)
		return nil
	})
	if err != nil {
		return a.fail("%v", err)
	}
	a.say("Added %s (%s/%s): %s.\n", p.Name, n.repo.Owner, n.repo.Name, n.summary)
	return exitOK
}

// programName returns the new program's name (core.ProgramName), own being
// the program's own, if known. When the
// usual one is taken, or is relup's own, a person is asked for
// another, offered one with a number, which Enter takes; --yes and a run
// with nobody to answer take it too (an ordinary question).
func (a *app) programName(ctx context.Context, cfg store.Config, n newProgram, own, product string) (string, error) {
	offered, taken := core.ProgramName(cfg, own, n.repo, product, n.several, name)
	if taken == "" || a.flags.yes || !a.person {
		return offered, nil
	}
	prompt := fmt.Sprintf("The name %s is taken. Name for this program [%s]: ", taken, offered)
	for {
		answer, err := a.ask(ctx, prompt)
		if err != nil || answer == "" {
			return offered, err
		}
		answer = strings.ToLower(answer) // as every name relup makes; commands find names by exact text
		err = core.CheckName(cfg, answer, name)
		if err == nil {
			return answer, nil
		}
		prompt = fmt.Sprintf("%v. Name for this program [%s]: ", err, offered)
	}
}

// trackedAs returns the name of the program tracking a repository's
// product, or "".
func trackedAs(c store.Config, repoID int64, product string) string {
	for _, p := range c.Programs {
		if p.RepoID == repoID && p.Product == product {
			return p.Name
		}
	}
	return ""
}

// offline returns why GitHub couldn't be asked, when an answer is a saved
// one: add needs GitHub's answer now, never an old one.
func offline(from github.From) error {
	if from.Problem != nil {
		return fmt.Errorf("adding needs GitHub: %v", from.Problem)
	}
	return nil
}

// answered turns a question's error into the run's end: nobody to answer
// (exit 3), cancelled, or a failure. done is false when there's no error.
func (a *app) answered(err error) (code int, done bool) {
	switch {
	case err == nil:
		return exitOK, false
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return exitFailure, true // stopped: main's exit code says how
	case errors.Is(err, errNoPerson):
		message(a.stderr, name+": this needs a person to answer; run it in a terminal\n")
		return exitSkipped, true
	case errors.Is(err, errCancelled):
		a.say("Cancelled.\n")
		return exitOK, true
	}
	return a.fail("%v", err), true
}

// cmdRemove stops tracking a program: its config entry and its record in
// state.json go, so a later program given the same name inherits nothing.
// What's installed stays. A confirmation first, whose
// default is no: a script needs --yes, or it stops with exit 3 rather than
// taking the default.
func cmdRemove(ctx context.Context, a *app, args []string) int {
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	cfg, err := a.changingConfig(ctx, l)
	if code, done := a.answered(err); done {
		return code
	}
	st, err := a.changingState(ctx, l) // stops for a newer or damaged file before the question
	if code, done := a.answered(err); done {
		return code
	}
	i, err := core.FindProgram(cfg, args[0])
	if err != nil {
		return a.fail("%v", err)
	}
	p := cfg.Programs[i]
	if !a.person && !a.flags.yes {
		message(a.stderr, name+": removing needs a person to confirm it, or --yes\n")
		return exitSkipped
	}
	yes, err := a.confirm(ctx, "Stop tracking "+p.Name+"?")
	if code, done := a.answered(err); done {
		return code
	}
	if !yes {
		a.say("Cancelled.\n")
		return exitOK
	}
	gone, err := a.untrack(l, p)
	if err != nil {
		return a.fail("%v", err)
	}
	if gone {
		a.say("%s was already removed by another %s run.\n", p.Name, name)
		return exitOK
	}
	a.say("Stopped tracking %s.\n", p.Name)
	in, _ := st.Program(p.Name)
	if in.Package != "" {
		if _, sys, err := a.target(); err == nil {
			in, _ = core.InstalledNow(ctx, sys, st, p.Name) // gone, or can't be asked: nothing is said
		}
	}
	switch {
	case in.Package != "":
		a.say("The package %s is still installed.\n", in.Package)
	case in.Command != "":
		a.say("The program is still at %s.\n", in.Command)
	}
	return exitOK
}

// untrack forgets a program: its record and its choices. gone is true when
// another run had removed it already.
func (a *app) untrack(l *store.Lock, p store.Program) (gone bool, err error) {
	// The record first: if saving it fails, the program is still tracked
	// and removing it again finishes the job.
	err = l.UpdateState(a.dirs, func(s *store.State) error {
		before := len(s.Programs)
		s.Programs = slices.DeleteFunc(s.Programs, func(ps store.ProgramState) bool { return ps.Name == p.Name })
		if len(s.Programs) == before {
			return errNothingToSave
		}
		return nil
	})
	if err != nil && !errors.Is(err, errNothingToSave) {
		return false, err
	}
	err = l.UpdateConfig(a.dirs, func(c *store.Config) error {
		before := len(c.Programs)
		c.Programs = removeProgram(c.Programs, p)
		gone = len(c.Programs) == before
		return nil
	})
	return gone, err
}

// changeProgram changes the saved choices of the program called program.
func (a *app) changeProgram(l *store.Lock, program string, change func(*store.Program)) error {
	return l.UpdateConfig(a.dirs, func(c *store.Config) error {
		for i := range c.Programs {
			if c.Programs[i].Name == program {
				change(&c.Programs[i])
			}
		}
		return nil
	})
}

// errNothingToSave ends a change that found nothing to change: nothing is
// written.
var errNothingToSave = errors.New("nothing to save")

func removeProgram(ps []store.Program, p store.Program) []store.Program {
	var out []store.Program
	for _, q := range ps {
		if q.Name == p.Name && q.RepoID == p.RepoID && q.Product == p.Product {
			continue
		}
		out = append(out, q)
	}
	return out
}

// cmdToken sets or removes the GitHub token: never from the command
// line; typed at a terminal without being shown (whatever stderr is), or
// from standard input for scripts. The token is read before the lock is
// taken, so waiting for it never holds up another run, and Ctrl-C stops
// the wait at once.
func cmdToken(ctx context.Context, a *app, args []string) int {
	if args[0] == "remove" {
		return a.removeToken(ctx)
	}
	var token string
	var err error
	if a.inTerminal {
		prompt := a.stderr
		if a.tty != nil {
			prompt = a.tty // stderr goes elsewhere: the prompt goes where the person types
		}
		message(prompt, "GitHub token (not shown): ")
		token, err = a.readSecret(ctx)
		message(prompt, "\n")
	} else {
		token, err = a.readLine(ctx)
	}
	if ctx.Err() != nil {
		return exitFailure // stopped: main's exit code says how; nothing saved
	}
	if err != nil && !errors.Is(err, io.EOF) { // nothing typed: SaveToken says so
		return a.fail("reading the token: %v", err)
	}
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	if err := store.SaveToken(a.dirs.TokenFile(), strings.TrimSpace(token)); err != nil {
		return a.fail("%v", err)
	}
	a.say("Token saved.\n")
	if a.tokenFromEnv() {
		a.say("GITHUB_TOKEN is set, and wins over the saved token.\n")
	}
	return exitOK
}

func (a *app) removeToken(ctx context.Context) int {
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	removed, err := store.RemoveToken(a.dirs.TokenFile())
	if err != nil {
		return a.fail("%v", err)
	}
	if removed {
		a.say("Token removed.\n")
	} else {
		a.say("No token was saved.\n")
	}
	if a.tokenFromEnv() {
		a.say("GITHUB_TOKEN is set, and %s still uses it.\n", name)
	}
	return exitOK
}
