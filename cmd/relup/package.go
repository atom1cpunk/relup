package main

import (
	"context"
	"fmt"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
)

// addPackage offers to install a program that was just added and comes as a
// package. Which package it is, and so whether it's installed already, is
// only known from the downloaded file.
func (a *app) addPackage(ctx context.Context, l *store.Lock, s *github.Session, sys *system.System, p store.Program, n newProgram) (code int) {
	install, code := a.wantInstall(ctx, p.Name, n.best.Version)
	if !install || code != exitOK {
		return code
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
	ready, code := a.prepare(ctx, in, s, p, n.best, n.asset)
	if code != exitOK || ready.Program == "" {
		return code
	}
	check, have, err := in.CheckPackage(ctx, ready)
	if ctx.Err() != nil {
		return exitFailure // stopped: main's exit code says how
	}
	if err != nil {
		return a.fail("%v", err)
	}
	if check != core.PackageMissing {
		if err := in.RecordPackage(p, ready, have); err != nil {
			return a.fail("%v", err)
		}
		a.say("The package %s %s is already installed; %s updates it from now on.\n", have.Name, have.Version, name)
	}
	switch check {
	case core.PackageSame:
		return exitOK
	case core.PackageNewer:
		a.say("It's newer than %s, so it stays.\n", ready.Package.Version)
		return exitOK
	}
	return a.placePackage(ctx, in, p, n, ready)
}

// placePackage hands a prepared package to the package tool. That needs a
// person: the tool asks its own question, and for the password.
func (a *app) placePackage(ctx context.Context, in *core.Installer, p store.Program, n newProgram, ready core.Ready) int {
	if !a.person {
		return a.packageNeedsPerson(p)
	}
	placed := in.PlacePackages(ctx, []core.PackageToPlace{{Program: p, Ready: ready}})[0]
	return a.sayPlaced(ctx, p, n, ready, placed)
}

// packageNeedsPerson says that a package isn't installed with nobody there.
func (a *app) packageNeedsPerson(p store.Program) int {
	message(a.stderr, fmt.Sprintf("%s: installing the package of %s needs a person; run it in a terminal\n", name, p.Name))
	return exitSkipped
}

// sayPlaced says what came of giving a package to the package tool.
func (a *app) sayPlaced(ctx context.Context, p store.Program, n newProgram, ready core.Ready, placed core.PlacedPackage) int {
	if placed.Err != nil {
		if ctx.Err() != nil && !placed.Installed {
			return exitFailure // stopped: main's exit code says how
		}
		return a.fail("%v", placed.Err)
	}
	a.sayInstalled(p, n, "as the package "+ready.Package.Name)
	return exitOK
}
