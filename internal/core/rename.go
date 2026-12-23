package core

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"

	"github.com/atom1cpunk/relup/internal/install"
	"github.com/atom1cpunk/relup/internal/store"
)

// Rename gives the program called was another name, with its command and its
// menu entry. The caller has checked the name (CheckName).
func (in *Installer) Rename(ctx context.Context, was, name string) error {
	return ChangeStep(ctx, nil, func(ctx context.Context) error {
		p := store.Program{Name: was}
		s, _, err := store.LoadState(in.dirs)
		if err != nil {
			return err
		}
		st, recorded := s.Program(was)
		if st.Command != "" {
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
			st.Name = name
			err = in.lock.UpdateState(in.dirs, func(s *store.State) error {
				for i := range s.Programs {
					if s.Programs[i].Name == was {
						s.Programs[i] = st
					}
				}
				return nil
			})
		}
		return errors.Join(err, in.lock.UpdateConfig(in.dirs, func(c *store.Config) error {
			for i := range c.Programs {
				if p := &c.Programs[i]; p.Name == was {
					p.Name = name
					p.Inside = cmp.Or(p.Inside, was) // so updates find it in its archive
				}
			}
			return nil
		}))
	})
}
