package core

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"

	"github.com/atom1cpunk/relup/internal/install"
	"github.com/atom1cpunk/relup/internal/store"
)

// Rename changes what the program p is called in relup, and no file of the
// program. The caller has checked the name (CheckName).
func (in *Installer) Rename(ctx context.Context, p store.Program, name string) error {
	if name == p.Name { // its own record isn't the leftover that goes below
		return nil
	}
	return ChangeStep(ctx, nil, func(context.Context) error {
		isPackage := KindOfFile(p.FilePattern) == Package
		err := in.lock.UpdateState(in.dirs, func(s *store.State) error {
			// A record that has the name already is of a program that isn't
			// tracked any more.
			s.Programs = slices.DeleteFunc(s.Programs, func(st store.ProgramState) bool { return st.Name == name })
			for i := range s.Programs {
				if st := &s.Programs[i]; st.Of(p) {
					st.Name, isPackage = name, st.Package != ""
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		return in.changeChoices(p, func(q *store.Program) {
			if q.Rename(name); isPackage {
				q.SetCommand(name) // it has no command of relup's to keep
			}
		})
	})
}

// changeChoices saves a change to what the user chose for the program p.
func (in *Installer) changeChoices(p store.Program, change func(*store.Program)) error {
	return in.lock.UpdateConfig(in.dirs, func(c *store.Config) error {
		for i := range c.Programs {
			if c.Programs[i].Name == p.Name {
				change(&c.Programs[i])
				return nil
			}
		}
		return errNothingToSave
	})
}

// RenameCommand gives the command of the program p another name, and its menu
// entry with it. The caller has checked the name (CheckName). A command that
// has the name already, but not in the settings, only gets it there too.
func (in *Installer) RenameCommand(ctx context.Context, p store.Program, name string) error {
	return ChangeStep(ctx, nil, func(ctx context.Context) error {
		s, _, err := store.LoadState(in.dirs)
		if err != nil {
			return err
		}
		st, recorded := s.Program(p)
		if st.Command != "" && filepath.Base(st.Command) != name {
			before := st.Command
			if st.Menu.Path != "" {
				if err := install.CheckMenu(in.dirs, filepath.Base(in.dirs.Data), name, filepath.Join(in.dirs.Bin, name)); err != nil {
					return err
				}
			}
			if st.Command, err = in.placesFor(p).RenameCommand(before, st.Folder.Path, name); err != nil {
				return err
			}
			if st.Menu.Path != "" {
				st.Menu, err = install.RenameMenu(in.dirs, in.log(p), filepath.Base(in.dirs.Data), name, before, st.Command, st.Menu)
				if err != nil {
					in.say(p, err.Error()) // the program works without it
				}
				in.refreshMenu(ctx, st.Menu)
			}
		}
		if recorded {
			err = in.lock.UpdateState(in.dirs, func(s *store.State) error {
				s.SetProgram(st)
				return nil
			})
		}
		return errors.Join(err, in.changeChoices(p, func(q *store.Program) {
			q.Inside = cmp.Or(q.Inside, q.CommandName()) // so updates find it in its archive
			q.SetCommand(name)
		}))
	})
}
