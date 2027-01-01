package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
	"github.com/atom1cpunk/relup/internal/version"
)

// InstalledNow returns what relup recorded about the program p,
// with a package's version as the package database has it now: the system's
// own updates, or the user, may have changed it. A package that is gone is
// the empty ProgramState, as for a program relup never installed; so is a
// program whose command is gone from ~/.local/bin, or has nothing to start. log gets what was changed
// outside relup; it's nil for a run that doesn't record that (RecordChanged).
func InstalledNow(ctx context.Context, log *store.Log, sys *system.System, s store.State, p store.Program) (store.ProgramState, error) {
	name := p.Name
	st, ok := s.Program(p)
	if !ok {
		return st, nil
	}
	if st.Package == "" {
		if _, err := os.Stat(st.Command); errors.Is(err, fs.ErrNotExist) {
			gone := st.Command
			if _, err := os.Lstat(st.Command); err == nil {
				gone = "what " + st.Command + " leads to"
			}
			log.For(name).Printf("changed outside relup: %s is gone", gone)
			return store.ProgramState{}, nil
		}
		if _, err := os.Stat(programFile(st)); errors.Is(err, fs.ErrNotExist) {
			log.For(name).Printf("changed outside relup: %s is gone", programFile(st))
			return store.ProgramState{}, nil
		}
		return st, nil
	}
	if sys.Format == system.RPM {
		st.PackageVersion = strings.TrimPrefix(st.PackageVersion, "0:") // as 0.5.0-alpha.1 recorded some
	}
	pkg, err := installedPackage(ctx, sys, st.Package)
	if err == nil && pkg.State != system.Installed {
		log.For(name).Printf("changed outside relup: package %s is %s now, it was %s", st.Package, pkg.State, st.PackageVersion)
	}
	if err != nil || pkg.State != system.Installed {
		return store.ProgramState{}, err
	}
	if pkg.Version != st.PackageVersion {
		log.For(name).Printf("changed outside relup: %s → %s", st.PackageVersion, pkg.Version)
		return otherPackage(st, pkg), nil // of a release relup doesn't know
	}
	return st, nil
}

// RecordChanged records have, which InstalledNow returned, when it's another
// version of the package than relup recorded.
func RecordChanged(l *store.Lock, d store.Dirs, s store.State, p store.Program, have store.ProgramState) error {
	if was, _ := s.Program(p); have.Package == "" || have.PackageVersion == was.PackageVersion {
		return nil
	}
	return l.UpdateState(d, func(s *store.State) error {
		s.SetProgram(have)
		return nil
	})
}

// otherPackage returns the record st for the installed package p, which isn't
// from a release relup downloaded: nothing about a release or a file is
// known.
func otherPackage(st store.ProgramState, p system.Package) store.ProgramState {
	return store.ProgramState{Name: st.Name, RepoID: st.RepoID, Product: st.Product, Installed: st.Installed, Package: p.Name, PackageVersion: p.Version, Version: version.FromPackage(p.Version)}
}

// installedPackage returns the installed package called name, for this
// system's processor; its State is NotInstalled when there is none.
func installedPackage(ctx context.Context, sys *system.System, name string) (system.Package, error) {
	pkgs, err := sys.Installed(ctx, name)
	if err != nil {
		return system.Package{}, err
	}
	for _, p := range pkgs {
		if sys.Runs(p) || p.Arch == "" { // pacman doesn't say
			return p, nil
		}
	}
	return system.Package{}, nil
}

// HalfInstalled reports whether the package in the record st is one that its
// tool left half installed. InstalledNow says it isn't installed; giving it to
// the tool again finishes it, and it can be removed.
func HalfInstalled(ctx context.Context, sys *system.System, st store.ProgramState) (bool, error) {
	if st.Package == "" {
		return false, nil
	}
	p, err := installedPackage(ctx, sys, st.Package)
	return p.State == system.Broken, err
}

// A PackageCheck says how a prepared package compares with the installed
// one.
type PackageCheck int

// The results.
const (
	PackageMissing PackageCheck = iota // none is installed, or only half
	PackageOlder                       // the installed one is older: an update
	PackageSame                        // the installed one is the same version
	PackageNewer                       // the installed one is newer
)

// CheckPackage compares a prepared package with the installed one, which it
// returns. It's an error when the installed one is newer and only half
// installed: installing r would be a downgrade.
func (in *Installer) CheckPackage(ctx context.Context, r Ready) (PackageCheck, system.Package, error) {
	have, err := installedPackage(ctx, in.sys, r.Package.Name)
	if err != nil || have.State == system.NotInstalled {
		return PackageMissing, have, err
	}
	c, err := in.sys.CompareVersions(ctx, have.Version, r.Package.Version)
	switch {
	case err != nil:
		return PackageMissing, have, err
	case have.State == system.Broken && c > 0:
		return PackageMissing, have, fmt.Errorf("the package %s %s is only half installed, and newer than %s; finish it with the system's package tool first", have.Name, have.Version, r.Package.Version)
	case have.State == system.Broken:
		return PackageMissing, have, nil
	case c < 0:
		return PackageOlder, have, nil
	case c > 0:
		return PackageNewer, have, nil
	}
	return PackageSame, have, nil
}

// DescribePackage names an installed package, its version and what installed
// it: `package btop 1.4.7-2.fc45, by dnf from "fedora"`.
func DescribePackage(ctx context.Context, sys *system.System, p system.Package) string {
	text := "package " + p.Name + " " + p.Version
	if origin := sys.Origin(ctx, p); origin != "" {
		text += ", " + origin
	}
	return text
}

// RecordPackage records the package have, installed already, as the program p.
// It's the release r is from when it has that package's version.
func (in *Installer) RecordPackage(ctx context.Context, p store.Program, r Ready, have system.Package) error {
	err := in.recordPackage(p, r, have)
	if err == nil {
		in.log(p).Printf("already installed: %s", DescribePackage(ctx, in.sys, have))
	}
	return err
}

func (in *Installer) recordPackage(p store.Program, r Ready, have system.Package) error {
	st := r.state
	st.Name, st.Package, st.PackageVersion = p.Name, have.Name, have.Version
	if have.Version != r.Package.Version {
		st = otherPackage(st, have)
	}
	return in.lock.UpdateState(in.dirs, func(s *store.State) error {
		s.SetProgram(st)
		return nil
	})
}

// A PackageToPlace is a prepared package and its program.
type PackageToPlace struct {
	Program store.Program
	Ready   Ready
}

// A PlacedPackage is what came of giving a package to the package tool.
type PlacedPackage struct {
	// Installed is false when the package database doesn't have the package
	// afterwards: the user said no, or the tool failed.
	Installed bool
	Err       error
}

// PlacePackages gives prepared packages to the package tool together, for
// one question, and records what the package database has afterwards. The
// results are in the order of items.
func (in *Installer) PlacePackages(ctx context.Context, items []PackageToPlace) []PlacedPackage {
	placed := make([]PlacedPackage, len(items))
	var files []string
	before := make([]string, len(items)) // for the log
	for i, it := range items {
		files = append(files, it.Ready.file)
		have, err := installedPackage(ctx, in.sys, it.Ready.Package.Name)
		switch {
		case err != nil:
			before[i] = "not known"
		case have.State == system.NotInstalled:
			before[i] = "not installed now"
		default:
			before[i] = have.Version
		}
	}
	// No notice after a stop: the package tool has the terminal, and stops
	// in its own way.
	err := ChangeStep(ctx, nil, func(ctx context.Context) error {
		for i, it := range items {
			in.log(it.Program).Printf("giving package %s to %s, %s → %s", it.Ready.Package.Name, in.sys.PackageTool(), before[i], it.Ready.Package.Version)
		}
		toolErr := in.sys.InstallPackages(in.Terminal, files...)
		for i, it := range items {
			placed[i] = in.recordPlaced(ctx, it, toolErr)
		}
		return nil
	})
	if err != nil { // stopped before it began
		for i := range placed {
			placed[i].Err = err
		}
	}
	return placed
}

// A ToolError reports a package that the package tool didn't install or remove.
type ToolError struct {
	What string // "send wasn't installed"
	Err  error
}

func (e *ToolError) Error() string { return e.What + ": " + e.Err.Error() }

func (e *ToolError) Unwrap() error { return e.Err }

// recordPlaced records it, if the package database has it. toolErr is the
// package tool's error.
func (in *Installer) recordPlaced(ctx context.Context, it PackageToPlace, toolErr error) PlacedPackage {
	log, result := in.log(it.Program), in.toolResult(toolErr)
	have, err := installedPackage(ctx, in.sys, it.Ready.Package.Name)
	switch {
	case err != nil:
		log.Printf("what's installed isn't known: %v (%s)", err, result)
	case have.State == system.NotInstalled:
		log.Printf("not installed (%s)", result)
	case have.State != system.Installed || have.Version != it.Ready.Package.Version:
		log.Printf("not updated: %s is %s (%s)", have.Version, have.State, result)
	default:
		log.Printf("installed %s (%s)", have.Version, result)
	}
	if err != nil {
		return PlacedPackage{Err: err}
	}
	if have.State != system.Installed || have.Version != it.Ready.Package.Version {
		if toolErr == nil {
			toolErr = errors.New("the package database doesn't have it")
		}
		if have.State == system.Broken { // for HalfInstalled
			if err := in.recordPackage(it.Program, it.Ready, have); err != nil {
				return PlacedPackage{Err: err}
			}
		}
		if have.State == system.Installed {
			return PlacedPackage{Err: &ToolError{fmt.Sprintf("%s wasn't changed: %s is still installed", it.Program.Name, in.versionOf(it.Program, have)), toolErr}}
		}
		return PlacedPackage{Err: &ToolError{it.Program.Name + " wasn't installed", toolErr}}
	}
	return PlacedPackage{Installed: true, Err: in.recordPackage(it.Program, it.Ready, have)}
}

// InstallNeeded gives the packages in needs (Ready.Needs) of the programs to
// the package tool. It returns an error when one is still missing afterwards.
func (in *Installer) InstallNeeded(ctx context.Context, programs []store.Program, needs []string) error {
	return ChangeStep(ctx, nil, func(context.Context) error {
		what := strings.Join(needs, ", ")
		for _, p := range programs {
			in.log(p).Printf("giving to %s what it needs to start: %s", in.sys.PackageTool(), what)
		}
		err := in.sys.InstallNamed(in.Terminal, needs...)
		result := "installed " + what
		missing := in.sys.MissingForFUSE()
		if len(missing) > 0 {
			result = "still missing: " + strings.Join(missing, ", ")
		}
		for _, p := range programs {
			in.log(p).Printf("%s (%s)", result, in.toolResult(err))
		}
		if len(missing) == 0 {
			return nil
		}
		if err == nil {
			err = errors.New("it's still missing")
		}
		return err
	})
}

// toolResult says how the package tool ended, for the log.
func (in *Installer) toolResult(err error) string {
	tool := in.sys.PackageTool()
	var run *system.RunError
	switch {
	case err == nil:
		return tool + " exit 0"
	case errors.As(err, &run) && run.Code >= 0:
		return fmt.Sprintf("%s exit %d", tool, run.Code)
	}
	return fmt.Sprintf("%s: %v", tool, err)
}

// versionOf returns the version of the installed package have, of the program
// p: its release's when relup recorded it, otherwise the package's
// own.
func (in *Installer) versionOf(p store.Program, have system.Package) string {
	if s, _, err := store.LoadState(in.dirs); err == nil {
		if st, ok := s.Program(p); ok && st.Package == have.Name && st.PackageVersion == have.Version {
			return st.Version
		}
	}
	return version.FromPackage(have.Version)
}
