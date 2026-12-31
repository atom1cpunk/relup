package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
)

// addPackage installs a program that was just added and comes as a package.
// Which package it is, and so whether it's installed already, is only known
// from the downloaded file.
func (a *app) addPackage(ctx context.Context, l *store.Lock, s *github.Session, sys *system.System, t core.Target, p store.Program, n newProgram) (code int) {
	in, err := a.installer(l, sys)
	if err != nil {
		return a.fail("%v", err)
	}
	var result addResult
	defer func() { a.closeAdded(in, &result, &code) }()
	file, ok, code := a.fileForPackage(ctx, in, p, n.recent, t)
	if !ok {
		return code
	}
	if code := a.track(l, p, n); code != exitOK {
		return code
	}
	result = addResult{program: p.Name, text: "tracked from now on, not installed"}
	if code = a.getPackage(ctx, l, in, s, p, n, &result); code == exitOK {
		code = a.removeReplaced(ctx, in, p, file)
	}
	return code
}

// fileForPackage looks for a single file of the project's own at the command
// of p, which will be a package: the file would hide the package's command, so
// a person is asked whether the package replaces it (GO-PLAN.md §3.3). The
// file is removed only once the package is there, by removeReplaced. Without
// a yes ok is false, and code is the exit code.
func (a *app) fileForPackage(ctx context.Context, in *core.Installer, p store.Program, recent []github.Release, t core.Target) (file core.Existing, ok bool, code int) {
	file, err := in.FindExisting(ctx, p, recent, t)
	path := filepath.Join(a.dirs.Bin, p.CommandName())
	switch {
	case ctx.Err() != nil:
		return file, false, exitFailure // stopped: main's exit code says how
	case err != nil:
		return file, false, a.fail("%v", err)
	case file.From.Version == "":
		return core.Existing{}, true, exitOK
	case in.Running(file):
		return file, false, a.fail("%s: %v", path, core.ErrRunning)
	case !a.person && !a.flags.yes:
		a.tell("%s %s is already here as a single file, %s, and replacing it with the project's package needs a person to confirm it", p.Name, file.From.Version, path)
		return file, false, exitSkipped
	}
	yes, err := a.confirm(ctx, fmt.Sprintf("%s %s is already here as a single file: %s\nReplace it with the project's package?", p.Name, file.From.Version, path))
	if code, done := a.answered(err); done {
		return file, false, code
	}
	if !yes {
		a.say("Nothing changed: %s stays.\n", path)
	}
	return file, yes, exitOK
}

// removeReplaced removes the file that fileForPackage asked about, if any. The
// package is in place by now, so a stop doesn't keep it from finishing: the
// file would hide the package.
func (a *app) removeReplaced(ctx context.Context, in *core.Installer, p store.Program, file core.Existing) int {
	if !file.Found {
		return exitOK
	}
	path := filepath.Join(a.dirs.Bin, p.CommandName())
	if err := in.RemoveReplaced(context.WithoutCancel(ctx), p, file); err != nil {
		return a.fail("%s is still there, and hides the package: %v", path, err)
	}
	a.say("Removed %s: the package replaces it.\n", path)
	return exitOK
}

// getPackage downloads the package of p, which is tracked now, and installs
// it, or records the one that's there.
func (a *app) getPackage(ctx context.Context, l *store.Lock, in *core.Installer, s *github.Session, p store.Program, n newProgram, result *addResult) (code int) {
	ready, code := a.prepare(ctx, in, s, p, n.best, n.asset)
	if code != exitOK || ready.Program == "" {
		return code
	}
	result.downloaded = true
	check, have, err := in.CheckPackage(ctx, ready)
	if ctx.Err() != nil {
		return exitFailure // stopped: main's exit code says how
	}
	if err != nil {
		return a.fail("%v", err)
	}
	if check != core.PackageMissing {
		if err := in.RecordPackage(ctx, p, ready, have); err != nil {
			return a.fail("%v", err)
		}
		if err := a.sayAlready(l, p, n, "The package "+have.Name+" "+have.Version, check == core.PackageSame); err != nil {
			return a.fail("%v", err)
		}
		result.text = "tracked from now on, not updated"
	}
	switch check {
	case core.PackageSame:
		result.text = addedNewest
		return exitOK
	case core.PackageNewer:
		result.text = addedNewer(ready.Package.Version)
		a.sayNewerStays(p, n, ready.Package.Version)
		return exitOK
	}
	if code = a.placePackage(ctx, l, in, p, n, ready); code == exitOK {
		*result = addResult{program: p.Name, text: addedInstalled}
	}
	return code
}

// placePackage hands a prepared package to the package tool. That needs a
// person: the tool asks its own question, and for the password.
func (a *app) placePackage(ctx context.Context, l *store.Lock, in *core.Installer, p store.Program, n newProgram, ready core.Ready) int {
	if !a.person {
		return a.packageNeedsPerson(p)
	}
	placed := in.PlacePackages(ctx, []core.PackageToPlace{{Program: p, Ready: ready}})[0]
	return a.sayPlaced(ctx, l, in, p, n, ready, placed)
}

// toolFailed reports err, from giving a package to the package tool, whose own
// log is packageLog, and returns the exit code. Status 1 is a no to the tool's
// question or a problem it has just described in the terminal, and it doesn't
// tell which: only what came of it is said.
func (a *app) toolFailed(err error, packageLog string) int {
	var tool *core.ToolError
	var run *system.RunError
	if errors.As(err, &tool) && errors.As(err, &run) && run.Code == 1 {
		a.toolSaid = true
		message(a.stderr, a.shown(tool.What+".\n"))
		a.log.Told(tool.What)
		return exitFailure
	}
	a.packageLog = packageLog
	return a.fail("%v", err)
}

// packageNeedsPerson says that a package isn't installed with nobody there.
func (a *app) packageNeedsPerson(p store.Program) int {
	a.tell("installing the package of %s needs a person; run it in a terminal", p.Name)
	return exitSkipped
}

// sayPlaced says what came of giving a package to the package tool.
func (a *app) sayPlaced(ctx context.Context, l *store.Lock, in *core.Installer, p store.Program, n newProgram, ready core.Ready, placed core.PlacedPackage) int {
	if placed.Err != nil {
		if ctx.Err() != nil && !placed.Installed {
			return exitFailure // stopped: main's exit code says how
		}
		return a.toolFailed(placed.Err, in.PackageLog())
	}
	if n.pin {
		if err := a.pinAt(l, p.Name, n.best.Version); err != nil {
			return a.fail("%v", err)
		}
	}
	a.sayInstalled(p, n, "as the package "+ready.Package.Name)
	return exitOK
}
