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

// findCopy looks for a copy of p that is installed outside relup. When the
// user gave p's command another name, the copy has the one before, which is
// p.Inside.
func (a *app) findCopy(ctx context.Context, sys *system.System, p store.Program) (systemCopy, error) {
	paths := a.commandsBehind(p.CommandName())
	if len(paths) == 0 && p.Inside != "" {
		paths = a.commandsBehind(p.Inside)
	}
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
	_, err = os.Lstat(filepath.Join(a.dirs.Bin, p.CommandName())) //nolint:gosec // G703: only looked at; the name is checked by core.CheckName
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
	c, err := a.findCopy(ctx, sys, p)
	if err != nil || c.pkg.Name == "" {
		return have, err
	}
	return store.ProgramState{Name: p.Name, Version: c.version(), Package: c.pkg.Name, PackageVersion: c.pkg.Version}, nil
}

// newerThan reports whether the copy is newer than the release version
// newest: replacing it would be a downgrade.
func (c systemCopy) newerThan(newest string) bool {
	cmp, ok := version.Compare(c.version(), newest)
	return ok && cmp > 0
}

// stays says that the copy is kept, for the user.
func (c systemCopy) stays() string {
	what := c.path
	if v := c.version(); v != "" {
		what = v
	}
	return what + " stays, new versions are only reported"
}

// kept says the same for the log; asked is whether the user chose it.
func (c systemCopy) kept(newest string, asked bool) string {
	who := "kept"
	if asked {
		who = "you chose to keep it"
	}
	return fmt.Sprintf("%s; new versions (now %s) are only reported", who, newest)
}

// askCopy looks for a copy of a new program that is installed already, and
// says what it found. A person chooses whether newest, the version on GitHub,
// replaces a package that isn't newer; every other copy stays, and new
// versions are only reported.
func (a *app) askCopy(ctx context.Context, sys *system.System, program, newest string) (c systemCopy, replace bool, err error) {
	c, err = a.findCopy(ctx, sys, store.Program{Name: program})
	if err != nil || c.path == "" {
		return c, false, err
	}
	log := a.log.For(program)
	if c.pkg.Name == "" {
		log.Printf("already installed: %s, version unknown, not from a package", c.path)
		a.say("%s is already installed as %s, version unknown.\n", program, c.path)
		return c, false, nil
	}
	log.Printf("already installed: %s", core.DescribePackage(ctx, sys, c.pkg))
	found := fmt.Sprintf("%s %s is already installed, as the package %s", program, c.version(), c.pkg.Name)
	if origin := sys.Origin(ctx, c.pkg); origin != "" {
		found += " (" + origin + ")"
	}
	c.replaceable = c.replaceable && !c.newerThan(newest)
	if !c.replaceable || !a.person || a.flags.yes {
		a.say("%s.\n", found)
		return c, false, nil
	}
	i, err := a.pick(ctx, fmt.Sprintf("%s. GitHub has %s.", found, newest), []string{
		"Keep it, and only report new versions",
		fmt.Sprintf("Replace it with GitHub's %s (uninstalls the package %s)", newest, c.pkg.Name),
	})
	if err == nil && i == 1 {
		log.Printf("you chose to replace it with GitHub's %s", newest)
	}
	return c, i == 1, err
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
