package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
	"github.com/atom1cpunk/relup/internal/version"
)

// A systemCopy is a program that is installed outside relup, where relup's
// own copy would hide it.
type systemCopy struct {
	path string         // the command; "" for no copy
	pkg  system.Package // the package it belongs to; empty for none
	// replaceable: without pkg, nothing is left that relup's copy would hide
	// or overwrite.
	replaceable bool
}

// version is the copy's version, from the package database; "" when no
// package says it. The program itself is never run to ask.
func (c systemCopy) version() string { return version.FromRPM(c.pkg.Version) }

// commandsBehind returns the paths of the commands that a command called
// command in ~/.local/bin would hide.
func (a *app) commandsBehind(command string) []string {
	var paths []string
	for _, dir := range filepath.SplitList(a.getenv("PATH")) {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) == a.dirs.Bin {
			continue
		}
		path := filepath.Join(dir, command)
		info, err := os.Stat(path) //nolint:gosec // G703: only looked at, in the user's own PATH; the name is checked by core.CheckName
		if err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			paths = append(paths, path)
		}
	}
	return paths
}

// hiddenBy returns the first of commandsBehind, or "".
func (a *app) hiddenBy(command string) string {
	if paths := a.commandsBehind(command); len(paths) > 0 {
		return paths[0]
	}
	return ""
}

// findCopy looks for a copy of command that is installed outside relup.
func (a *app) findCopy(ctx context.Context, sys *system.System, command string) (systemCopy, error) {
	paths := a.commandsBehind(command)
	if len(paths) == 0 {
		return systemCopy{}, nil
	}
	c := systemCopy{path: paths[0]}
	var err error
	if c.pkg, err = sys.Owner(ctx, c.path); err != nil || c.pkg.Name == "" {
		return c, err
	}
	for _, path := range paths[1:] {
		if owner, err := sys.Owner(ctx, path); err != nil || owner.Name != c.pkg.Name {
			return c, err
		}
	}
	_, err = os.Lstat(filepath.Join(a.dirs.Bin, command)) //nolint:gosec // G703: only looked at; the name is checked by core.CheckName
	c.replaceable = errors.Is(err, os.ErrNotExist)
	return c, nil
}

// installedNow is core.InstalledNow for showing: a program that is only
// reported and that relup didn't install is the system's copy, with its
// package's version. That copy isn't relup's to update or remove, so the
// commands that change something don't use this.
func (a *app) installedNow(ctx context.Context, sys *system.System, st store.State, p store.Program) (store.ProgramState, error) {
	have, err := core.InstalledNow(ctx, nil, sys, st, p.Name)
	if err != nil || have.Name != "" || !p.ReportOnly {
		return have, err
	}
	c, err := a.findCopy(ctx, sys, p.Name)
	if err != nil || c.pkg.Name == "" {
		return have, err
	}
	return store.ProgramState{Name: p.Name, Version: c.version(), Package: c.pkg.Name, PackageVersion: c.pkg.Version}, nil
}

// askCopy looks for a copy of a new program that is installed already, and
// says what it found. A person chooses whether newest, the version on GitHub,
// replaces a package; every other copy stays, and new versions are only
// reported.
func (a *app) askCopy(ctx context.Context, sys *system.System, program, newest string) (c systemCopy, replace bool, err error) {
	c, err = a.findCopy(ctx, sys, program)
	if err != nil || c.path == "" {
		return c, false, err
	}
	log := a.log.For(program)
	log.Printf("would hide %s", c.path)
	found := fmt.Sprintf("%s is already installed as %s, version unknown.", program, c.path)
	if c.pkg.Name != "" {
		log.Printf("it belongs to package %s %s", c.pkg.Name, c.pkg.Version)
		found = fmt.Sprintf("%s %s is already installed, as the package %s.", program, c.version(), c.pkg.Name)
	}
	if c.replaceable && a.person && !a.flags.yes {
		i, err := a.choose(ctx, fmt.Sprintf("%s GitHub has %s.", found, newest), []string{
			"Keep it, and only report new versions",
			fmt.Sprintf("Replace it with GitHub's %s (uninstalls the package %s)", newest, c.pkg.Name),
		})
		return c, i == 1, err
	}
	log.Printf("new versions will only be reported")
	a.say("%s New versions are only reported.\n", found)
	return c, false, nil
}

// replaceCopy uninstalls the package of the system's copy of p, once p's own
// file is ready to be put in place. Until the package is gone p is only
// reported, which is also how it stays after a no to the package tool. done is
// false when the run ends here, with code.
func (a *app) replaceCopy(ctx context.Context, l *store.Lock, in *core.Installer, p *store.Program, c systemCopy, ready core.Ready) (done bool, code int) {
	if code, ended := a.askMenu(ctx, p, ready); ended {
		return false, code
	}
	err := in.ReplacePackage(ctx, *p, c.pkg, func() error {
		return a.changeProgram(l, p.Name, func(q *store.Program) { q.ReportOnly, q.Menu = false, p.Menu })
	})
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, context.Cause(ctx)) {
			return false, exitFailure // stopped: main's exit code says how
		}
		a.packageLog = in.PackageLog()
		return false, a.fail("%v", err)
	}
	p.ReportOnly = false
	return true, exitOK
}

// notInstalledNow says how to go on when a program's old copy is gone and the
// new one isn't there.
func (a *app) notInstalledNow(program string) {
	a.say("%s isn't installed now: '%s update %s' tries again.\n", program, name, program)
}
