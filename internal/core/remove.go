package core

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/atom1cpunk/relup/internal/install"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
)

// ErrRunning reports a program that can't be removed while it runs from its
// folder.
var ErrRunning = errors.New("it's running: close it first")

// errNothingToSave ends a change that found nothing to change: nothing is
// written.
var errNothingToSave = errors.New("nothing to save")

// Untrack forgets a program: its record and its choices. What's installed
// stays. gone is true when another run had removed it already.
func Untrack(l *store.Lock, d store.Dirs, p store.Program) (gone bool, err error) {
	// The record first: if saving it fails, the program is still tracked
	// and removing it again finishes the job.
	if err := forgetRecord(l, d, p.Name); err != nil {
		return false, err
	}
	err = l.UpdateConfig(d, func(c *store.Config) error {
		before := len(c.Programs)
		c.Programs = slices.DeleteFunc(c.Programs, func(q store.Program) bool {
			return q.Name == p.Name && q.RepoID == p.RepoID && q.Product == p.Product
		})
		gone = len(c.Programs) == before
		return nil
	})
	return gone, err
}

// forgetRecord removes what relup recorded about the program called name.
func forgetRecord(l *store.Lock, d store.Dirs, name string) error {
	err := l.UpdateState(d, func(s *store.State) error {
		before := len(s.Programs)
		s.Programs = slices.DeleteFunc(s.Programs, func(ps store.ProgramState) bool { return ps.Name == name })
		if len(s.Programs) == before {
			return errNothingToSave
		}
		return nil
	})
	if errors.Is(err, errNothingToSave) {
		return nil
	}
	return err
}

// Uninstall removes the program p, recorded as st, and the menu entry and
// icon relup added, or its package with the package tool; then it forgets
// p, which a stop never comes before. When something can't be removed p is
// still tracked, and uninstalling it again goes on from there.
func (in *Installer) Uninstall(ctx context.Context, p store.Program, st store.ProgramState) (err error) {
	defer func() {
		if err != nil {
			in.log(p).Failed("uninstalling", err)
		} else {
			in.log(p).Printf("uninstalled")
		}
	}()
	if st.Package != "" {
		return in.uninstallPackage(ctx, p, st)
	}
	return in.removeFiles(ctx, p, st, func() error {
		_, err := Untrack(in.lock, in.dirs, p)
		return err
	})
}

// Running reports whether the program FindExisting found runs from its folder:
// RemoveReplaced can't remove it then.
func (in *Installer) Running(e Existing) bool {
	return e.state.Folder.Path != "" && install.Running(in.proc, e.state.Folder.Path)
}

// RemoveReplaced removes the file FindExisting recognised as the program p,
// with its menu entry and icon, once p's package is installed in its place.
func (in *Installer) RemoveReplaced(ctx context.Context, p store.Program, e Existing) error {
	err := in.removeFiles(ctx, p, e.state, func() error { return nil })
	if err != nil {
		in.log(p).Failed("removing the file its package replaces", err)
	}
	return err
}

// removeFiles removes the menu entry, icon, command and folders of the program
// p, recorded as st, and then runs done.
func (in *Installer) removeFiles(ctx context.Context, p store.Program, st store.ProgramState, done func() error) error {
	folders := slices.Clone(st.Old)
	if st.Folder.Path != "" {
		folders = append(folders, st.Folder)
	}
	for _, f := range folders {
		if install.Running(in.proc, f.Path) {
			return ErrRunning
		}
	}
	places := in.placesFor(p)
	finishing := func() { in.say(p, fmt.Sprintf("Finishing removing %s, then stopping…", p.Name)) }
	return ChangeStep(ctx, finishing, func(ctx context.Context) error {
		if err := install.RemoveMenu(in.dirs, in.log(p), st.Menu); err != nil {
			return err
		}
		in.refreshMenu(ctx, st.Menu)
		if st.Command != "" {
			left, err := places.RemoveCommand(st.Command, st.Folder.Path)
			if err != nil {
				return err
			}
			if left {
				in.say(p, fmt.Sprintf("%s was replaced by something else, and stays.", st.Command))
			}
		}
		for _, f := range folders {
			left, err := places.RemoveFolder(f)
			if err != nil {
				return err
			}
			if left {
				in.say(p, fmt.Sprintf("%s: files that were added or changed since are still in %s", p.Name, f.Path))
			}
		}
		return done()
	})
}

// uninstallPackage gives a package to the package tool to remove. Whether
// it's gone is the package database's to say.
func (in *Installer) uninstallPackage(ctx context.Context, p store.Program, st store.ProgramState) error {
	log := in.log(p)
	have, err := installedPackage(ctx, in.sys, st.Package) // before the step, which can't be stopped
	if err != nil {
		return err
	}
	return ChangeStep(ctx, nil, func(ctx context.Context) error {
		if have.State != system.NotInstalled {
			log.Printf("giving package %s to %s to remove, %s", have.Name, in.sys.PackageTool(), have.Version)
			toolErr := in.sys.RemovePackage(in.Terminal, have)
			if have, err = installedPackage(ctx, in.sys, st.Package); err != nil {
				return err
			}
			if have.State != system.NotInstalled {
				log.Printf("package %s %s is still installed (%s)", have.Name, have.Version, in.toolResult(toolErr))
				if toolErr == nil {
					toolErr = errors.New("the package database still has it")
				}
				return &ToolError{p.Name + " wasn't removed", toolErr}
			}
			log.Printf("package %s is removed (%s)", st.Package, in.toolResult(toolErr))
		} else {
			log.Printf("package %s was gone already", st.Package)
		}
		_, err = Untrack(in.lock, in.dirs, p)
		return err
	})
}
