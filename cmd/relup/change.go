package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/store"
)

// cmdChange changes one of the choices made for a program. That takes a
// person: a script gets exit 3.
func cmdChange(ctx context.Context, a *app, args []string) int {
	return a.withPrograms(ctx, args, func(r *updateRun, us []*updating) int {
		u := us[0]
		if u.out != outPending { // it failed
			return r.exit
		}
		p := u.p
		product, file, versions, pre := p.Product, p.FilePattern, "installed", "not followed"
		if product == "" {
			product = "plain version tags"
		}
		if file == "" {
			file = "chosen at each check"
		}
		if p.ReportOnly {
			versions = "only reported"
		}
		if p.Prereleases {
			pre = "followed"
		}
		choices := []struct {
			text   string
			change func(context.Context, *updating) int
		}{
			{"The file: " + file, r.changeFile},
			{"The program in the repository: " + product, r.changeProduct},
			{"Pre-releases: " + pre, r.changePrereleases},
			{"The name in relup: " + p.Name, r.changeName},
			{"New versions: " + versions, r.changeReportOnly},
		}
		kept := false // a package of the system's, which has its own command too
		if p.ReportOnly && !u.installed() {
			_, sys, err := a.target()
			if err != nil {
				return a.fail("%v", err)
			}
			c, err := a.findCopy(ctx, sys, p)
			if code, done := a.answered(err); done {
				return code
			}
			kept = c.replaceable
		}
		if !u.fromPackage() && !kept {
			choices = append(choices, struct {
				text   string
				change func(context.Context, *updating) int
			}{"The command: " + p.CommandName(), r.changeCommand})
		}
		var texts []string
		for _, c := range choices {
			texts = append(texts, c.text)
		}
		i, err := a.choose(ctx, "Change what about "+p.Name+"?", texts)
		if code, done := a.answered(err); done {
			return code
		}
		return choices[i].change(ctx, u)
	})
}

// save saves a changed choice, and says what it means now.
func (r *updateRun) save(u *updating, change func(*store.Program), format string, args ...any) int {
	if err := r.changeProgram(r.lock, u.p.Name, change); err != nil {
		return r.fail("%v", err)
	}
	r.say(format+"\n", args...)
	return exitOK
}

func (r *updateRun) changePrereleases(_ context.Context, u *updating) int {
	follow, text := !u.p.Prereleases, "Pre-releases of %s are followed now."
	if !follow {
		text = "Pre-releases of %s aren't followed any more."
	}
	return r.save(u, func(p *store.Program) { p.Prereleases = follow }, text, u.p.Name)
}

func (r *updateRun) changeReportOnly(ctx context.Context, u *updating) int {
	only, text := !u.p.ReportOnly, "New versions of %s are only reported now."
	if !only && !u.installed() && core.KindOfFile(u.p.FilePattern) != core.Package {
		_, sys, err := r.target()
		if err != nil {
			return r.fail("%v", err)
		}
		c, err := r.findCopy(ctx, sys, u.p)
		if code, done := r.answered(err); done {
			return code
		}
		if c.replaceable {
			return r.replaceWithOwn(ctx, u, c)
		}
	}
	if !only {
		text = "New versions of %s are installed now."
	}
	return r.save(u, func(p *store.Program) { p.ReportOnly = only }, text, u.p.Name)
}

// replaceWithOwn installs the newest release of a program that was only
// reported, in place of the system's copy c, unless c is newer. The file is
// downloaded and checked before the copy's package is uninstalled.
func (r *updateRun) replaceWithOwn(ctx context.Context, u *updating, c systemCopy) int {
	us := []*updating{u}
	u.p.ReportOnly, u.replaces, r.add = false, c, true
	if err := r.check(ctx, u); err != nil {
		return r.fail("this needs GitHub: %v", err)
	}
	if ctx.Err() != nil {
		return exitFailure // stopped: main's exit code says how
	}
	if u.out != outPending { // it said why
		return r.exit
	}
	if u.isPackage() { // the package tool puts it in the other's place itself
		return r.save(u, func(p *store.Program) { p.ReportOnly = false }, "New versions of %s are installed now.", u.p.Name)
	}
	newest := u.n.best.Version
	if c.newerThan(newest) {
		r.say("%s %s is newer than GitHub's %s, so it stays.\n", u.p.Name, c.version(), newest)
		return exitOK
	}
	yes, err := r.confirm(ctx, fmt.Sprintf("%s %s is installed as the package %s. Uninstall it, and install GitHub's %s?", u.p.Name, c.version(), c.pkg.Name, newest))
	if code, done := r.answered(err); done {
		return code
	}
	if !yes {
		r.say("Nothing changed.\n")
		return exitOK
	}
	for _, step := range []func(context.Context, []*updating){r.prepareAll, r.getAllNeeded} {
		if step(ctx, us); ctx.Err() != nil {
			return exitFailure // stopped: main's exit code says how
		}
	}
	if u.out != outPending {
		r.say("Nothing changed.\n")
		return r.exit
	}
	if done, code := r.replaceCopy(ctx, r.lock, r.in, &u.p, c, u.ready); !done {
		return code
	}
	u.n.from = c.version()
	r.placeFiles(ctx, us)
	if u.out != outUpdated {
		r.notInstalledNow(u.p.Name)
		return r.exit
	}
	r.pathNote()
	return r.exit
}

// fromPackage reports whether the program is, or will be, a package.
func (u *updating) fromPackage() bool {
	return u.have.Package != "" || !u.installed() && core.KindOfFile(u.p.FilePattern) == core.Package
}

// changeName changes what a program is called in relup. Its command and other
// files stay as they are.
func (r *updateRun) changeName(ctx context.Context, u *updating) int {
	answer, err := r.askName(ctx, u, func(string) string { return "" })
	if err == nil {
		err = r.in.Rename(ctx, u.p, answer)
	}
	if code, done := r.answered(err); done {
		return code
	}
	r.say("%s is now called %s in %s.\n", u.p.Name, answer, name)
	return exitOK
}

// changeCommand gives a program's command another name.
func (r *updateRun) changeCommand(ctx context.Context, u *updating) int {
	answer, err := r.askName(ctx, u, r.hiddenBy)
	if err == nil {
		err = r.in.RenameCommand(ctx, u.p, answer)
	}
	if code, done := r.answered(err); done {
		return code
	}
	r.say("The command of %s is now %s.\n", u.p.Name, answer)
	return exitOK
}

// askName asks for a name for u, or its command, until there's one that can
// be used. hides returns the command that a name would hide, or "".
func (r *updateRun) askName(ctx context.Context, u *updating, hides func(string) string) (string, error) {
	prompt := "New name: "
	for {
		answer, err := r.ask(ctx, prompt)
		if err == nil && answer == "" {
			err = errCancelled
		}
		if err != nil {
			return "", err
		}
		answer = strings.ToLower(answer)
		if err := core.CheckName(core.Others(r.cfg, u.p), answer, name); err != nil {
			prompt = fmt.Sprintf("%v. New name: ", err)
		} else if hidden := hides(answer); hidden != "" {
			prompt = fmt.Sprintf("That would hide %s. New name: ", hidden)
		} else {
			return answer, nil
		}
	}
}

// changeProduct follows another of the repository's programs, or the same
// one under the new tags the project gave it. Its file is chosen anew.
func (r *updateRun) changeProduct(ctx context.Context, u *updating) int {
	releases, _, from, err := r.s.Releases(ctx, u.p.RepoID, 1)
	if err == nil {
		err = from.Problem
	}
	if code, done := r.answered(err); done {
		return code
	}
	products := core.Products(releases, r.t)
	var others []core.Product
	var names, prefixes []string
	for _, p := range products {
		prefixes = append(prefixes, p.Prefix)
	}
	for _, p := range core.Choosable(products) {
		if trackedAs(r.cfg, u.p.RepoID, p.Prefix) == "" {
			others, names = append(others, p), append(names, p.Name)
		}
	}
	if len(others) == 0 {
		return r.fail("%s/%s publishes no other program for this system", u.p.Owner, u.p.Repo)
	}
	i, err := r.choose(ctx, "Which program should "+u.p.Name+" be?", names)
	if code, done := r.answered(err); done {
		return code
	}
	product, follow := others[i], u.p.Prereleases
	if product.OnlyPrereleases && !follow {
		p := u.p
		p.Product, p.Skipped = product.Prefix, nil
		var c core.Check
		c, err = core.FindFiles(ctx, r.s, p, r.t)
		if err == nil && !c.Search.Choice.Found() {
			follow, err = r.followPrereleases(ctx, cmp.Or(product.Name, u.p.Name))
			if err == nil && !follow {
				err = errCancelled
			}
		}
		if code, done := r.answered(err); done {
			return code
		}
	}
	return r.changeTo(ctx, u, func(p *store.Program) {
		p.Product, p.Prefixes, p.Prereleases, p.Skipped = product.Prefix, prefixes, follow, nil
	})
}

func (r *updateRun) changeFile(ctx context.Context, u *updating) int {
	return r.changeTo(ctx, u, func(*store.Program) {})
}

// changeTo makes a change to the program's choices that needs its file chosen
// anew from the newest release, and offers to install that file.
func (r *updateRun) changeTo(ctx context.Context, u *updating, change func(*store.Program)) int {
	if u.p.Pinned != "" {
		return r.fail("%s is pinned at %s: '%s unpin %s' first", u.p.Name, u.p.Pinned, name, u.p.Name)
	}
	p := u.p
	change(&p)
	c, err := core.FindFiles(ctx, r.s, p, r.t)
	if err == nil {
		err = c.Search.From.Problem // it may be installed: no saved answer will do
	}
	if code, done := r.answered(err); done {
		return code
	}
	best := c.Search.Choice.Best
	if best.Version == "" {
		return r.fail("%s: no release with a file for this system", u.p.Name)
	}
	if c.MovedTo != "" {
		if r.moved(ctx, u, c.MovedTo); u.out != outPending {
			return r.exit
		}
	}
	i, err := r.choose(ctx, fmt.Sprintf("The files of %s %s for this system:", u.p.Name, best.Version), best.File.Ask)
	if code, done := r.answered(err); done {
		return code
	}
	best.File = core.FileChoice{File: best.File.Ask[i]}
	pattern := core.FilePattern(best.File.File, best.Version, r.t)
	if p.Product == u.p.Product && pattern == u.p.FilePattern && pattern != "" && (!u.installed() || u.have.File == best.File.File) {
		r.say("Nothing changed.\n")
		return exitOK
	}
	both := func(p *store.Program) {
		change(p)
		p.FilePattern, p.Inside = pattern, ""
	}
	return r.installChange(ctx, u, best, c.Search.FirstPage, both)
}

// installChange saves a change that gives the program the file of best, and
// installs it when the user wants that. The file is downloaded and checked
// before anything changes. Between a package and anything else, or another
// package, the old one is uninstalled before the new one is installed:
// otherwise both would be there, and relup know only one. Such a change, and
// one to another product, whose versions can't be compared with the installed
// one, is made at once or not at all.
func (r *updateRun) installChange(ctx context.Context, u *updating, best core.Candidate, recent []github.Release, change func(*store.Program)) int {
	file, isPackage := safetext.Line(best.File.File), core.KindOfFile(best.File.File) == core.Package
	if !u.installed() {
		if u.record.Command != "" && isPackage {
			// Deleted by hand: a package's record would replace the only list
			// of what else relup added.
			if err := r.in.UninstallTracked(ctx, u.p, u.record); err != nil {
				return r.fail("%s: %v", u.p.Name, err)
			}
		}
		return r.save(u, change, "%s: %s from now on.", u.p.Name, file)
	}
	p := u.p
	change(&p)
	replace := u.have.Package != "" || isPackage
	question := fmt.Sprintf("Install %s now?", file)
	if replace {
		question = fmt.Sprintf("%s has to be uninstalled first. Uninstall it, and install %s?", u.p.Name, file)
	}
	yes, err := r.confirm(ctx, question)
	if code, done := r.answered(err); done {
		return code
	}
	switch {
	case !yes && (replace || p.Product != u.p.Product):
		r.say("Nothing changed.\n")
		return exitOK
	case !yes:
		return r.save(u, change, "%s: %s from the next new version on.", u.p.Name, file)
	}

	was := u.p
	u.p = p
	u.found(core.Check{Search: core.Search{Choice: core.ReleaseChoice{Best: best}, FirstPage: recent}})
	if u.n.asset, err = r.pickFile(ctx, p.Name, best); err != nil {
		return r.fail("%v", err)
	}
	var code int
	if u.ready, code = r.prepare(ctx, r.in, r.s, p, best, u.n.asset); code != exitOK || u.ready.Program == "" {
		return code
	}
	us := []*updating{u}
	if r.getAllNeeded(ctx, us); ctx.Err() != nil {
		return exitFailure // stopped: main's exit code says how
	}
	if u.out != outPending {
		r.say("Nothing changed.\n")
		return r.exit
	}
	if code, done := r.askMenu(ctx, &u.p, u.ready); done {
		return code
	}
	if replace {
		if err := r.in.UninstallTracked(ctx, was, u.have); err != nil {
			if ctx.Err() != nil && errors.Is(err, context.Cause(ctx)) {
				return exitFailure // stopped: main's exit code says how
			}
			if u.have.Package != "" {
				r.packageLog = r.in.PackageLog()
			}
			return r.fail("%s: %v", p.Name, err)
		}
		u.before, u.have, u.n.from = u.have.Version, store.ProgramState{}, ""
	}
	err = r.changeProgram(r.lock, p.Name, func(q *store.Program) {
		change(q)
		q.Inside, q.Menu = u.ready.Chosen, u.p.Menu
	})
	if err != nil {
		return r.fail("%v", err)
	}
	if !replace || isPackage || r.mayPlace(ctx, u) {
		if r.placeFiles(ctx, us); ctx.Err() == nil {
			r.placePackages(ctx, us)
		}
	}
	there := u.out == outInstalled || u.out == outUpdated || u.out == outCurrent
	if replace && !there {
		r.notInstalledNow(p.Name)
	}
	return r.exit
}
