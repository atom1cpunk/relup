package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
)

// cmdAdd adds a program from a github.com link, owner/repo, or a name to
// search for, and installs it. It asks about the product or the file only when
// it's unclear, and without a person that's exit 3. A program that is tracked
// already but isn't installed (its download failed, the user said no to the
// package tool, or the copy that was kept is gone) is installed.
func cmdAdd(ctx context.Context, a *app, args []string) int {
	code, tracked := a.add(ctx, args)
	if tracked == "" {
		return code
	}
	return a.withPrograms(ctx, []string{tracked}, func(r *updateRun, us []*updating) int {
		r.add = true
		if us[0].out == outPending {
			if err := r.check(ctx, us[0]); err != nil {
				return a.fail("adding needs GitHub: %v", err)
			}
		}
		if ctx.Err() == nil {
			r.install(ctx, us)
		}
		if ctx.Err() != nil {
			return exitFailure // stopped: main's exit code says how
		}
		if us[0].out == outCurrent {
			a.say("%s %s is already installed; %s updates it from now on.\n", us[0].p.Name, cmp.Or(us[0].n.from, us[0].n.best.Version), name)
		}
		return r.exit
	})
}

// add is cmdAdd for a program that isn't tracked yet. For one that is, but
// isn't installed, it only returns its name, as notInstalled.
func (a *app) add(ctx context.Context, args []string) (code int, notInstalled string) {
	typed := strings.Join(args, " ") // a name may have several words
	owner, repoName, isRef := github.ParseRef(typed)
	var words string
	if !isRef {
		if strings.Contains(typed, "/") {
			return a.fail("%q isn't a github.com link, owner/repo or a program's name", safetext.Line(typed)), ""
		}
		var err error
		if words, err = github.SearchWords(typed); err != nil {
			return a.fail("%v", err), ""
		}
	}
	t, sys, err := a.target()
	if err != nil {
		return a.fail("%v", err), ""
	}
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err), ""
	}
	defer func() { _ = l.Release() }()
	cfg, err := a.changingConfig(ctx, l)
	if code, done := a.answered(err); done {
		return code, ""
	}
	st, err := a.changingState(ctx, l) // stops for a newer or damaged file before any question
	if code, done := a.answered(err); done {
		return code, ""
	}

	s, hasToken := a.session(true, 0)
	defer func() {
		if ctx.Err() == nil && notInstalled == "" { // stopped: nothing more is said
			a.tokenNotes(s, hasToken)
		}
	}()
	var repo github.Repo
	if isRef {
		var from github.From
		repo, from, err = s.RepoByName(ctx, owner, repoName)
		if err == nil {
			err = offline(from)
		}
	} else {
		repo, err = a.search(ctx, s, words, t)
	}
	var nf *github.NotFoundError
	switch {
	case ctx.Err() != nil:
		return exitFailure, ""
	case errors.Is(err, errNoPerson), errors.Is(err, errCancelled):
		code, _ := a.answered(err)
		return code, ""
	case err == nil && repo.ID == 0:
		return a.fail("GitHub finds nothing for %s", words), ""
	case err != nil && !isRef:
		return a.fail("searching needs GitHub: %v", err), ""
	case errors.As(err, &nf):
		return a.fail("%s/%s doesn't exist on GitHub", owner, repoName), ""
	case err != nil:
		return a.fail("%v", err), ""
	}
	if repo.ID == selfRepoID {
		return a.fail("%s updates itself: run '%s self-update'", name, name), ""
	}
	full := repo.Owner + "/" + repo.Name

	releases, _, from, err := s.Releases(ctx, repo.ID, 1)
	if err == nil {
		err = offline(from)
	}
	if ctx.Err() != nil {
		return exitFailure, "" // stopped: main's exit code says how
	}
	if err != nil {
		return a.fail("%v", err), ""
	}
	products := core.Products(releases, t)
	options := addOptions(cfg, repo, core.Choosable(products))
	several := len(options) > 1
	tag := github.TagInLink(typed)
	if tag != "" {
		// The link says which program is meant: never another of the
		// repository's.
		prefix, _, _, _ := core.SplitTag(tag)
		options = slices.DeleteFunc(options, func(o addOption) bool { return o.prefix() != prefix })
		if len(options) == 0 {
			return a.fail("the link is to %s, and no recent release of that program has a file for this system", safetext.Line(tag)), ""
		}
	}
	if len(options) > 1 && !slices.ContainsFunc(options, func(o addOption) bool { return o.tracked == nil }) {
		// Only one that isn't installed can be meant.
		var names []string
		var missing []addOption
		for _, o := range options {
			have, err := core.InstalledNow(ctx, nil, sys, st, *o.tracked)
			if err != nil {
				return a.fail("%v", err), ""
			}
			names = append(names, o.tracked.Name)
			if have.Name == "" {
				missing = append(missing, o)
			}
		}
		if len(missing) == 0 {
			return a.fail("%s is already tracked as %s", full, strings.Join(names, " and ")), "" // refused
		}
		options = missing
	}
	for _, p := range products {
		if p.Rolling && p.HasFile {
			a.say("%s also publishes %s (a rolling build, not supported)\n", full, safetext.Line(p.Name))
		}
	}
	var option addOption
	switch len(options) {
	case 0:
		return a.fail("no recent release of %s has a file for this system", full), ""
	case 1:
		option = options[0]
	default:
		var names []string
		for _, o := range options {
			names = append(names, o.name)
		}
		i, err := a.choose(ctx, full+" publishes several programs. Which one?", names)
		if code, done := a.answered(err); done {
			return code, ""
		}
		option = options[i]
	}
	if option.tracked != nil {
		return a.addTracked(ctx, l, sys, st, full, *option.tracked)
	}
	product := option.product

	p := store.Program{RepoID: repo.ID, Owner: repo.Owner, Repo: repo.Name, Product: product.Prefix}
	for _, pr := range products {
		p.Prefixes = append(p.Prefixes, pr.Prefix)
	}
	find := func() (core.Search, error) {
		search, err := core.FindRelease(ctx, s, repo.ID, core.ReleaseOptions{Program: full, Prefix: p.Product, Prereleases: p.Prereleases}, core.Matcher(p, t))
		if err == nil {
			err = offline(search.From)
		}
		return search, err
	}
	search, err := find()
	if err == nil && !search.Choice.Found() && product.OnlyPrereleases {
		p.Prereleases, err = a.followPrereleases(ctx, cmp.Or(product.Name, full))
		if code, done := a.answered(err); done {
			return code, ""
		}
		if p.Prereleases {
			search, err = find()
		}
	}
	if ctx.Err() != nil {
		return exitFailure, ""
	}
	if err != nil {
		return a.fail("%v", err), ""
	}
	ch := search.Choice
	if tag != "" && ch.Found() && ch.Best.Release.Tag != tag {
		a.say("The link is to %s; this adds the newest, %s. '%s pin' can install another version.\n", safetext.Line(tag), ch.Best.Version, name)
	}
	var summary string
	var asset github.Asset
	switch {
	case !ch.Found() && !p.Prereleases && product.OnlyPrereleases:
		summary = "nothing to install until a release that isn't a pre-release"
	case !ch.Found():
		return a.fail("no release of %s has a file for this system", full), ""
	default:
		asset, err = a.pickFile(ctx, full, ch.Best)
		if code, done := a.answered(err); done {
			return code, ""
		}
		p.FilePattern = core.FilePattern(asset.Name, ch.Best.Version, t)
		summary = fmt.Sprintf("%s, %s", ch.Best.Version, safetext.Line(asset.Name))
	}

	n := newProgram{repo: repo, several: several, summary: summary, best: ch.Best, asset: asset, recent: search.FirstPage}
	isPackage := core.KindOfFile(asset.Name) == core.Package
	if asset.Name == "" || isPackage {
		p.Name, err = a.programName(ctx, cfg, n, core.NameInFile(asset.Name, repo.Name), p.Product)
		if code, done := a.answered(err); done {
			return code, ""
		}
		if isPackage {
			return a.addPackage(ctx, l, s, sys, t, p, n), ""
		}
		code := a.track(l, p, n)
		if code == exitOK {
			a.log.For(p.Name).Printf("tracked from now on; %s", n.summary)
		}
		return code, ""
	}
	return a.addFile(ctx, l, s, cfg, sys, t, p, n), ""
}

// An addOption is a program of a repository that add can be meant for.
type addOption struct {
	name    string
	product core.Product
	tracked *store.Program // the tracked program it is; nil for a new one
}

// prefix returns the start of the program's release tags.
func (o addOption) prefix() string {
	if o.tracked != nil {
		return o.tracked.Product
	}
	return o.product.Prefix
}

// addOptions returns the programs of a repository: those it publishes for this
// system, and those already tracked, which are marked. The tracked ones are
// among them so that adding one again never means another.
func addOptions(cfg store.Config, repo github.Repo, products []core.Product) []addOption {
	var options []addOption
	for _, p := range products {
		options = append(options, addOption{name: cmp.Or(p.Name, repo.Name), product: p})
	}
	for _, p := range cfg.Programs {
		if p.RepoID != repo.ID {
			continue
		}
		i := slices.IndexFunc(options, func(o addOption) bool { return o.tracked == nil && o.product.Prefix == p.Product })
		if i < 0 { // it has no recent release
			options = append(options, addOption{name: p.Name})
			i = len(options) - 1
		}
		options[i].name += " (already tracked as " + p.Name + ")"
		options[i].tracked = &p
	}
	return options
}

// addTracked is add for a program of the repository full that is tracked
// already: when it isn't installed, its name is returned, to be installed.
func (a *app) addTracked(ctx context.Context, l *store.Lock, sys *system.System, st store.State, full string, p store.Program) (code int, notInstalled string) {
	have, err := core.InstalledNow(ctx, nil, sys, st, p)
	if err != nil {
		return a.fail("%v", err), ""
	}
	if have.Name != "" {
		return a.fail("%s is already tracked as %s", full, p.Name), "" // refused
	}
	_, err = os.Lstat(filepath.Join(a.dirs.Bin, p.CommandName())) //nolint:gosec // G703: only looked at; the name is checked by core.CheckName
	// What's there may be the program, and without a pattern it may become a
	// package: update finds out.
	if err != nil && p.FilePattern != "" && core.KindOfFile(p.FilePattern) != core.Package {
		if ok, code := a.installedElsewhere(ctx, sys, p.CommandName()); !ok {
			return code, ""
		}
	}
	if p.ReportOnly { // add means installing it
		if err := a.changeProgram(l, p.Name, func(q *store.Program) { q.ReportOnly = false }); err != nil {
			return a.fail("%v", err), ""
		}
	}
	return exitOK, p.Name
}

// followPrereleases asks whether to follow the pre-releases of a product that
// has no other recent releases.
func (a *app) followPrereleases(ctx context.Context, product string) (bool, error) {
	return a.confirm(ctx, safetext.Line(product)+" has only pre-releases so far. Follow pre-releases?")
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
		question := fmt.Sprintf("%s %s has several files for this system. Which one?", of, c.Version)
		if len(c.File.Ask) == 1 {
			question = fmt.Sprintf("%s %s has no file named like the one you use. Is it this one?", of, c.Version)
		}
		i, err := a.choose(ctx, question, c.File.Ask)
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
	if err := core.ForgetOther(l, a.dirs, p); err != nil {
		return a.fail("%v", err)
	}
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
		a.tell("this needs a person to answer; run it in a terminal")
		return exitSkipped, true
	case errors.Is(err, errCancelled):
		a.say("Cancelled.\n")
		return exitOK, true
	}
	return a.fail("%v", err), true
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
	a.log.Hide(strings.TrimSpace(token))
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	verb := "create"
	if _, err := os.Lstat(a.dirs.TokenFile()); err == nil {
		verb = "replace"
	}
	err = a.log.Change(verb, "GitHub token file "+a.dirs.TokenFile(), func() error {
		return store.SaveToken(a.dirs.TokenFile(), strings.TrimSpace(token))
	})
	if err != nil {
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
	removed := false
	err = a.log.Change("delete", "GitHub token file "+a.dirs.TokenFile(), func() error {
		var err error
		if removed, err = store.RemoveToken(a.dirs.TokenFile()); err == nil && !removed {
			return os.ErrNotExist
		}
		return err
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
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
