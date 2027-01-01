package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/store"
)

// An outcome is what came of one program in an update; its text is what
// scripts read.
type outcome string

const (
	outPending   outcome = ""          // still to be installed
	outUpdated   outcome = "updated"   // a newer version was installed
	outInstalled outcome = "installed" // it wasn't installed, and is now
	outCurrent   outcome = "current"   // nothing newer
	outPinned    outcome = "pinned"    // held at a version
	outNone      outcome = "none"      // not installed, only reported, or no file for this system
	outUnclear   outcome = "unclear"   // its versions can't be compared
	outSkipped   outcome = "skipped"   // it needs a person, or the person said no
	outFailed    outcome = "failed"
)

// An updating program is one program of an update run.
type updating struct {
	p    store.Program
	n    newProgram
	have store.ProgramState // what's installed; empty for nothing
	// record is what relup recorded, whether it's still installed or not.
	record store.ProgramState
	// half is true for a package that its tool left half installed; have is
	// empty then.
	half bool
	// now is what its command is by now.
	now core.Now
	// before is the version that was there, for the log, when neither have
	// nor n.from says it.
	before string
	// file is a single file that its package replaces.
	file  core.Existing
	ready core.Ready
	out   outcome
}

func (u *updating) installed() bool { return u.have.Name != "" }

// An updateRun is what the steps of one update share.
type updateRun struct {
	*app
	lock  *store.Lock
	in    *core.Installer
	s     *github.Session
	t     core.Target
	cfg   store.Config
	named bool // the user named the programs
	add   bool // the run is add's, which installs without asking first
	exact bool // the version goes in even when it's there or a newer one is
	exit  int
	// undecided are the programs skipped because something else is at their
	// command, which only a person can allow to be replaced.
	undecided []string
}

// cmdUpdate updates the named programs, or all that are installed. It checks
// and downloads everything first, then installs single files, then packages,
// which the package tool gets together. A named program that isn't installed
// is offered; a pinned one stays as it is. One failure doesn't stop the
// others. Piped, each line has these fields, tab-separated, in this order:
// name, the version before, the newest version, what came of it (an
// outcome); "-" for none.
func cmdUpdate(ctx context.Context, a *app, args []string) int {
	return a.unwatchInstalled(ctx, a.update(ctx, args))
}

func (a *app) update(ctx context.Context, args []string) int {
	return a.withPrograms(ctx, args, func(r *updateRun, us []*updating) int {
		for _, u := range us {
			if u.out != outPending {
				continue
			}
			if err := r.check(ctx, u); err != nil {
				return a.fail("updating needs GitHub: %v", err)
			}
			if ctx.Err() != nil {
				return exitFailure // stopped: main's exit code says how
			}
		}
		r.install(ctx, us)
		if ctx.Err() != nil {
			return exitFailure
		}
		code := combineExit(r.exit, a.updateSummary(us))
		for _, p := range r.undecided {
			a.tell("%s", p)
		}
		if code != exitFailure {
			a.selfNote(ctx)
		}
		return code
	})
}

// withPrograms runs work, holding the lock, on the programs args name, or
// all, with what's installed of each. Those where that can't be found out
// have failed already.
func (a *app) withPrograms(ctx context.Context, args []string, work func(*updateRun, []*updating) int) (code int) {
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	cfg, err := a.changingConfig(ctx, l)
	if code, done := a.answered(err); done {
		return code
	}
	st, err := a.changingState(ctx, l)
	if code, done := a.answered(err); done {
		return code
	}
	if st, err = core.NameRecords(l, a.dirs, cfg, st); err != nil {
		return a.fail("%v", err)
	}
	programs, err := selectPrograms(cfg, args)
	if err != nil {
		return a.fail("%v", err)
	}
	if len(programs) == 0 {
		a.say("No programs yet: add one with '%s add <name | link | owner/repo>'.\n", name)
		return exitOK
	}
	t, sys, err := a.target()
	if err != nil {
		return a.fail("%v", err)
	}
	in, err := a.installer(l, sys)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() {
		if err := in.Close(); err != nil {
			code = a.fail("%v", err)
		}
	}()
	if err := in.RemoveOld(ctx); err != nil && ctx.Err() == nil {
		return a.fail("%v", err)
	}
	s, hasToken := a.session(true, 0)
	defer func() {
		if ctx.Err() == nil { // stopped: nothing more is said
			a.tokenNotes(s, hasToken)
		}
	}()
	r := &updateRun{app: a, lock: l, in: in, s: s, t: t, cfg: cfg, named: len(args) > 0}
	var us []*updating
	for _, p := range programs {
		u := &updating{p: p}
		u.record, _ = st.Program(p)
		us = append(us, u)
		if u.have, err = core.InstalledNow(ctx, a.log, sys, st, p); err == nil {
			err = core.RecordChanged(l, a.dirs, st, p, u.have)
		}
		if err == nil && !u.installed() {
			u.half, err = core.HalfInstalled(ctx, sys, u.record)
		}
		if err == nil {
			u.now, err = core.LookAt(ctx, a.dirs, p, u.have)
		}
		if err != nil {
			u.before = "not known"
			r.failed(u, err)
		}
	}
	return work(r, us)
}

// install downloads and installs the versions chosen for the programs still
// pending.
func (r *updateRun) install(ctx context.Context, us []*updating) {
	for _, step := range []func(context.Context, []*updating){r.prepareAll, r.getAllNeeded, r.placeFiles, r.placePackages} {
		if step(ctx, us); ctx.Err() != nil {
			return
		}
	}
}

// selectPrograms returns the programs args name, each once, or all by name.
func selectPrograms(cfg store.Config, args []string) ([]store.Program, error) {
	if len(args) == 0 {
		return byName(cfg.Programs), nil
	}
	var programs []store.Program
	seen := map[int]bool{}
	for _, arg := range args {
		i, err := core.FindProgram(cfg, arg)
		if err != nil {
			return nil, err
		}
		if !seen[i] {
			seen[i] = true
			programs = append(programs, cfg.Programs[i])
		}
	}
	return programs, nil
}

// end ends a program's update with an outcome and its exit code.
func (r *updateRun) end(u *updating, out outcome, code int) {
	u.out = out
	text := out
	if r.exact && out == outUpdated { // pin's version may be the older one
		text = outInstalled
	}
	r.log.For(u.p.Name).Printf("result: %s (before: %s, release chosen: %s)", text, cmp.Or(u.n.from, u.have.Version, u.before, "not installed"), cmp.Or(u.n.best.Version, "none"))
	r.exit = combineExit(r.exit, code)
}

func (r *updateRun) failed(u *updating, err error) {
	r.end(u, outFailed, r.fail("%s: %v", u.p.Name, err))
}

// asked ends a program's update when a question about it had no answer, and
// reports whether it did.
func (r *updateRun) asked(u *updating, err error) (ended bool) {
	switch {
	case err == nil:
		return false
	case errors.Is(err, errNoPerson):
		r.tell("%s needs a person to answer; run it in a terminal", u.p.Name)
		r.end(u, outSkipped, exitSkipped)
	case errors.Is(err, errCancelled):
		r.end(u, outSkipped, exitOK)
	default:
		r.failed(u, err)
	}
	return true
}

// check finds out whether there's a version to install, and asks what must
// be known before it's downloaded. It returns an error only when GitHub
// can't be asked at all, now or for the programs after this one.
func (r *updateRun) check(ctx context.Context, u *updating) error {
	if u.p.ReportOnly {
		if r.named {
			r.say("%s: new versions are only reported.\n", u.p.Name)
		}
		r.end(u, outNone, exitOK)
		return nil
	}
	if u.p.Pinned != "" {
		if r.named {
			r.say("%s is pinned at %s: '%s unpin %s' releases it.\n", u.p.Name, u.p.Pinned, name, u.p.Name)
		}
		r.end(u, outPinned, exitOK)
		return nil
	}
	if !u.installed() && !u.half && !r.named {
		r.end(u, outNone, exitOK)
		return nil
	}
	if u.now.What == core.UpdatedItself && !u.p.KeepInstalling {
		r.leaveToItself(u)
		return nil
	}
	c, err := core.CheckProgram(ctx, r.s, u.p, r.t, u.now.Shown(u.have))
	if err == nil {
		err = c.Search.From.Problem // never installed from a saved answer
	}
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		var limit *github.RateLimitError
		var down *github.UnavailableError
		if errors.As(err, &limit) || errors.As(err, &down) && down.Offline {
			return err
		}
		r.failed(u, err)
		return nil
	}
	if c.SelfUpdated && c.Installed != "" {
		u.have.Version = c.Installed
	}
	u.found(c)
	r.decide(ctx, u, c)
	return nil
}

// found takes the release c found as the one to install.
func (u *updating) found(c core.Check) {
	u.n = newProgram{
		repo: github.Repo{ID: u.p.RepoID, Owner: u.p.Owner, Name: u.p.Repo},
		best: c.Search.Choice.Best, recent: c.Search.FirstPage, from: u.have.Version,
	}
}

// decide leaves u pending when a version is to be installed.
func (r *updateRun) decide(ctx context.Context, u *updating, c core.Check) {
	switch {
	case !c.Search.Choice.Found():
		r.say("%s: no release with a file for this system.\n", u.p.Name)
		r.end(u, outNone, exitOK)
	case !u.installed() && r.add:
	case u.half:
		r.say("%s is only half installed: installing it again.\n", u.p.Name)
	case !u.installed():
		question := fmt.Sprintf("%s isn't installed. Install %s now?", u.p.Name, u.n.best.Version)
		if u.record.Name == "" { // it may be there, unrecorded: its file tells
			question = fmt.Sprintf("Install %s %s now?", u.p.Name, u.n.best.Version)
		}
		yes, err := r.confirm(ctx, question)
		if !r.asked(u, err) && !yes {
			r.end(u, outNone, exitOK)
		}
	case c.CantCompare && u.have.Package == "": // a package's file tells
		r.say("%s: %s and %s can't be compared.\n", u.p.Name, u.have.Version, u.n.best.Version)
		r.end(u, outUnclear, exitOK)
	case c.InstalledNewer && u.have.Package != "" && u.have.SHA256 == "" && r.person:
		// Not from a release relup installed: its version and the tag may be
		// numbered differently, so the package's file tells.
	case c.SelfUpdated && c.Installed == "": // the user turned installing over it on
	case !c.Update && !c.CantCompare:
		r.end(u, outCurrent, exitOK)
	}
	if u.out == outPending && c.MovedTo != "" {
		r.moved(ctx, u, c.MovedTo)
	}
	c.MovedTo = ""
	for _, note := range checkNotes(r.app, c) {
		r.say("%s\n", note)
	}
	if u.out == outPending && r.mayReplaceCommand(ctx, u) {
		r.chooseFile(ctx, u)
	}
}

// leaveToItself ends the update of a program that updated itself: none of its
// files change, and from now on its new versions are only reported.
func (r *updateRun) leaveToItself(u *updating) {
	if err := r.changeProgram(r.lock, u.p.Name, func(p *store.Program) { p.ReportOnly = true }); err != nil {
		r.failed(u, err)
		return
	}
	r.say("%s updates itself: %s only reports new versions now. '%s change %s' turns installing on again.\n", u.p.Name, name, name, u.p.Name)
	u.before = "updated itself since " + u.have.Version
	u.have.Version = ""
	r.end(u, outNone, exitOK)
}

// mayReplaceCommand reports whether what an installed program's command is by
// now may be replaced: something the user put there only after a question
// that --yes doesn't answer. If not, u has ended.
func (r *updateRun) mayReplaceCommand(ctx context.Context, u *updating) bool {
	path := filepath.Join(r.dirs.Bin, u.p.CommandName())
	switch u.now.What {
	case core.OtherName:
		r.failed(u, fmt.Errorf("its command is %s, but the settings call it %s; '%s change %s' gives it a name again", u.have.Command, u.p.CommandName(), name, u.p.Name))
		return false
	case core.SomethingElse:
	default:
		return true
	}
	if !r.person || r.flags.yes {
		r.undecided = append(r.undecided, fmt.Sprintf("%s wasn't updated: %s was modified, so it was skipped. '%s update %s' asks what to do", u.p.Name, path, name, u.p.Name))
		r.end(u, outSkipped, exitSkipped)
		return false
	}
	yes, err := r.confirmAlways(ctx, fmt.Sprintf("%s was modified: it isn't what %s put there. Replace it?", path, name))
	if r.asked(u, err) {
		return false
	}
	if !yes {
		r.end(u, outSkipped, exitOK)
	}
	return yes
}

// chooseFile settles which file of its release u gets, asking if need be.
func (r *updateRun) chooseFile(ctx context.Context, u *updating) {
	asset, err := r.pickFile(ctx, u.p.Name, u.n.best)
	if r.asked(u, err) {
		return
	}
	u.n.asset = asset
	// Remembered for later releases: what the user chose, but for one version
	// that is pinned, and the kind of file a program first gets.
	if u.n.best.File.File == "" && !r.exact || u.p.FilePattern == "" {
		pattern := core.FilePattern(asset.Name, u.n.best.Version, r.t)
		if err := r.changeProgram(r.lock, u.p.Name, func(p *store.Program) { p.FilePattern = pattern }); err != nil {
			r.failed(u, err)
			return
		}
	}
	if u.isPackage() && !r.person {
		r.end(u, outSkipped, r.packageNeedsPerson(u.p))
	}
}

func (u *updating) isPackage() bool { return core.KindOfFile(u.n.asset.Name) == core.Package }

// moved handles a repository that is now called to, "owner/name". A new
// owner may mean it's no longer the program the user chose: they're asked
// once whether to keep following it.
func (r *updateRun) moved(ctx context.Context, u *updating, to string) {
	owner, repo, _ := strings.Cut(to, "/")
	if !strings.EqualFold(owner, u.p.Owner) {
		question := fmt.Sprintf("%s has a new owner: %s/%s is now %s. Keep following it?", u.p.Name, u.p.Owner, u.p.Repo, safetext.Line(to))
		i, err := r.choose(ctx, question, []string{"Keep following it", "Stop tracking it (the program stays)"})
		if r.asked(u, err) {
			return
		}
		if i == 1 {
			if _, err := core.Untrack(r.lock, r.dirs, u.p); err != nil {
				r.failed(u, err)
				return
			}
			r.say("Stopped tracking %s.\n", u.p.Name)
			r.end(u, outSkipped, exitOK)
			return
		}
	}
	err := r.changeProgram(r.lock, u.p.Name, func(p *store.Program) { p.Owner, p.Repo = owner, repo })
	if err != nil {
		r.failed(u, err)
		return
	}
	u.p.Owner, u.p.Repo = owner, repo
	u.n.repo.Owner, u.n.repo.Name = owner, repo
}

// prepareAll downloads and checks what's to be installed.
func (r *updateRun) prepareAll(ctx context.Context, us []*updating) {
	for _, u := range us {
		if u.out != outPending {
			continue
		}
		archive := core.KindOfFile(u.n.asset.Name) == core.Archive
		// An archive's program may get its own name first.
		if !u.installed() && !u.isPackage() && !archive && !r.mayPlace(ctx, u) {
			continue
		}
		var code int
		// A file relup installed counts as installed, and is replaced too.
		if u.have.Package == "" && u.isPackage() {
			var ok bool
			if u.file, ok, code = r.fileForPackage(ctx, r.in, u.p, u.n.recent, r.t); ctx.Err() != nil {
				return
			} else if !ok {
				out := outSkipped
				if code == exitFailure {
					out = outFailed
				}
				r.end(u, out, code)
				continue
			}
		}
		u.ready, code = r.prepare(ctx, r.in, r.s, u.p, u.n.best, u.n.asset)
		if ctx.Err() != nil {
			return
		}
		switch {
		case code == exitSkipped || code == exitOK && u.ready.Program == "":
			r.end(u, outSkipped, code)
			continue
		case code != exitOK:
			r.end(u, outFailed, code)
			continue
		}
		if u.isPackage() {
			r.comparePackage(ctx, u)
			continue
		}
		if u.ready.Chosen != "" && !r.exact { // a pinned version's may be at another place
			u.p.InsidePath = u.ready.Chosen
			if err := r.changeProgram(r.lock, u.p.Name, func(p *store.Program) { p.InsidePath = u.p.InsidePath }); err != nil {
				r.failed(u, err)
				continue
			}
		}
		if archive && !u.installed() {
			if err := r.ownName(u); err != nil {
				r.failed(u, err)
				continue
			}
			r.mayPlace(ctx, u)
		}
	}
}

// getAllNeeded offers the packages that the prepared programs need to start,
// with one question. The programs that need them end here without them.
func (r *updateRun) getAllNeeded(ctx context.Context, us []*updating) {
	var need []*updating
	var programs []store.Program
	var ready []core.Ready
	for _, u := range us {
		if u.out == outPending && len(u.ready.Needs) > 0 {
			need, programs, ready = append(need, u), append(programs, u.p), append(ready, u.ready)
		}
	}
	ok, code := r.getNeeded(ctx, r.in, programs, ready)
	if ok || ctx.Err() != nil {
		return
	}
	out := outSkipped
	if code == exitFailure {
		out = outFailed
	}
	for _, u := range need {
		r.end(u, out, code)
	}
}

// comparePackage compares a downloaded package with the installed one: the
// package's own version decides, not the release's.
func (r *updateRun) comparePackage(ctx context.Context, u *updating) {
	check, have, err := r.in.CheckPackage(ctx, u.ready)
	if ctx.Err() != nil {
		return
	}
	u.before = have.Version
	if err == nil && (check == core.PackageSame || check == core.PackageNewer && !r.exact) {
		if err = r.in.RecordPackage(ctx, u.p, u.ready, have); err == nil {
			r.end(u, outCurrent, r.removeReplaced(ctx, r.in, u.p, u.file))
		}
	}
	if err != nil {
		r.failed(u, err)
	}
}

// ownName gives the command of a program that was added without being
// installed the name it has in its archive ("rg", not "ripgrep"), as add does
// when it installs it; the program is called so too, unless the user renamed
// it. The command keeps its name when that isn't the one add gave it, or when
// its own can't be used.
func (r *updateRun) ownName(u *updating) error {
	was, own := u.p.CommandName(), core.NameInArchive(u.ready.Program)
	if own == was || was != core.NameInFile(u.n.asset.Name, u.p.Repo) || r.hiddenBy(own) != "" {
		return nil
	}
	p := u.p
	err := r.lock.UpdateConfig(r.dirs, func(c *store.Config) error {
		if core.CheckName(core.Others(*c, u.p), own, name) != nil {
			return errNothingToSave
		}
		for i := range c.Programs {
			q := &c.Programs[i]
			if q.Name != u.p.Name {
				continue
			}
			if q.Name == was {
				q.Name = own
			}
			q.SetCommand(own)
			p.Name, p.Command = q.Name, q.Command
		}
		return nil
	})
	if errors.Is(err, errNothingToSave) {
		return nil
	}
	if err != nil {
		return err
	}
	if u.p = p; p.Name == own {
		r.say("%s is now called %s, as its command.\n", was, own)
	}
	return nil
}

// mayPlace reports whether a program that isn't installed may get its
// command's name. If not, u has ended.
func (r *updateRun) mayPlace(ctx context.Context, u *updating) bool {
	there, err := r.in.FindExisting(ctx, u.p, u.n.recent, r.t)
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		r.failed(u, err)
		return false
	}
	if hidden := r.hiddenBy(u.p.CommandName()); hidden != "" && there.From.Version == "" {
		r.failed(u, fmt.Errorf("it would hide %s; '%s change %s' gives its command another name", hidden, name, u.p.Name))
		return false
	}
	if !there.Found {
		return true
	}
	if there.From.Version == "" {
		replace, code := r.mayReplace(ctx, filepath.Join(r.dirs.Bin, u.p.CommandName()))
		if !replace {
			r.end(u, outSkipped, code)
		}
		return replace
	}
	if err := r.in.Adopt(u.p, there); err != nil {
		r.failed(u, err)
		return false
	}
	u.n.from = there.From.Version
	if there.From.Release.ID == u.n.best.Release.ID || !r.exact && !there.From.OlderThan(u.n.best) {
		r.end(u, outCurrent, exitOK)
		return false
	}
	return true
}

// placeFiles puts the single files and archives in place.
func (r *updateRun) placeFiles(ctx context.Context, us []*updating) {
	note := false
	for _, u := range us {
		if u.out != outPending || u.isPackage() {
			continue
		}
		installed, code := r.place(ctx, r.lock, r.in, u.p, u.n, u.ready)
		switch {
		case code == exitOK && installed:
			r.end(u, u.done(), exitOK)
			note = note || u.n.from == ""
		case code == exitOK:
			r.end(u, outSkipped, exitOK)
		default:
			r.end(u, outFailed, code)
		}
		if ctx.Err() != nil {
			return
		}
	}
	if note {
		r.pathNote()
	}
}

// done is the outcome of a program that was put in place.
func (u *updating) done() outcome {
	if u.n.from == "" {
		return outInstalled
	}
	return outUpdated
}

// placePackages gives the packages to the package tool together.
func (r *updateRun) placePackages(ctx context.Context, us []*updating) {
	var waiting []*updating
	var items []core.PackageToPlace
	for _, u := range us {
		if u.out == outPending {
			waiting = append(waiting, u)
			items = append(items, core.PackageToPlace{Program: u.p, Ready: u.ready})
		}
	}
	if len(items) == 0 {
		return
	}
	placed := r.in.PlacePackages(ctx, items)
	for i, u := range waiting {
		out, code := u.done(), r.sayPlaced(ctx, r.lock, r.in, u.p, u.n, u.ready, placed[i])
		if code != exitOK {
			out = outFailed
		} else {
			code = r.removeReplaced(ctx, r.in, u.p, u.file)
		}
		r.end(u, out, code)
	}
}

// updateSummary shows what came of every program: a line of counts in a
// terminal, a line each for scripts.
func (a *app) updateSummary(us []*updating) int {
	if !a.terminal {
		var rows [][]string
		for _, u := range us {
			before := u.n.from
			if before == "" {
				before = u.have.Version
			}
			rows = append(rows, []string{u.p.Name, orNone(before), orNone(u.n.best.Version), string(u.out)})
		}
		return a.table(nil, rows)
	}
	count := map[outcome]int{}
	for _, u := range us {
		count[u.out]++
	}
	var parts []string
	for _, o := range []struct {
		out  outcome
		text string
	}{
		{outUpdated, "updated"}, {outInstalled, "installed"}, {outCurrent, "up to date"}, {outPinned, "pinned"}, {outSkipped, "skipped"},
		{outFailed, "failed"}, {outUnclear, "unclear"}, {outNone, "not installed or only reported"},
	} {
		if n := count[o.out]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, o.text))
		}
	}
	return output(a.stdout, a.stderr, strings.Join(parts, ", ")+".\n")
}
