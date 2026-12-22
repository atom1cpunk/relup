package core

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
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
	err = l.UpdateState(d, func(s *store.State) error {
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

// Uninstall removes the program p, recorded as st, and the menu entry and
// icon relup added, or its package with the package tool; then it forgets
// p. When something can't be removed p is still tracked, and uninstalling it
// again goes on from there.
func (in *Installer) Uninstall(ctx context.Context, p store.Program, st store.ProgramState) error {
	if st.Package != "" {
		return in.uninstallPackage(ctx, p, st)
	}
	folders := slices.Clone(st.Old)
	if st.Folder.Path != "" {
		folders = append(folders, st.Folder)
	}
	for _, f := range folders {
		if install.Running(in.proc, f.Path) {
			return ErrRunning
		}
	}
	finishing := func() { in.ui.Say(fmt.Sprintf("Finishing removing %s, then stopping…", p.Name)) }
	return ChangeStep(ctx, finishing, func(ctx context.Context) error {
		if err := install.RemoveMenu(in.dirs, st.Menu); err != nil {
			return err
		}
		if st.Menu.Path != "" && in.sys.Tools != nil {
			// As in placeMenu.
			_, _, _ = in.sys.Tools.Output(ctx, "update-desktop-database", []string{filepath.Dir(st.Menu.Path)})
		}
		if st.Command != "" {
			left, err := in.places.RemoveCommand(st.Command, st.Folder.Path)
			if err != nil {
				return err
			}
			if left {
				in.ui.Say(fmt.Sprintf("%s was replaced by something else, and stays.", st.Command))
			}
		}
		for _, f := range folders {
			left, err := in.places.RemoveFolder(f)
			if err != nil {
				return err
			}
			if left {
				in.ui.Say(fmt.Sprintf("%s: files that were added or changed since are still in %s", p.Name, f.Path))
			}
		}
		_, err := Untrack(in.lock, in.dirs, p)
		return err
	})
}

// uninstallPackage gives a package to the package tool to remove. Whether
// it's gone is the package database's to say.
func (in *Installer) uninstallPackage(ctx context.Context, p store.Program, st store.ProgramState) error {
	return ChangeStep(ctx, nil, func(ctx context.Context) error {
		have, err := installedPackage(ctx, in.sys, st.Package)
		if err != nil {
			return err
		}
		if have.State != system.NotInstalled {
			toolErr := in.sys.RemovePackage(in.Terminal, have)
			if have, err = installedPackage(ctx, in.sys, st.Package); err != nil {
				return err
			}
			if have.State != system.NotInstalled {
				if toolErr == nil {
					toolErr = errors.New("the package database still has it")
				}
				return fmt.Errorf("%s wasn't removed: %w", p.Name, toolErr)
			}
		}
		_, err = Untrack(in.lock, in.dirs, p)
		return err
	})
}
