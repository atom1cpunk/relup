package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/install"
	"github.com/atom1cpunk/relup/internal/store"
)

// A UI is how the core asks the user and reports to them: the commands, the
// TUI, and a fake in tests.
type UI interface {
	// Say reports a line.
	Say(line string)
	// Choose asks which of options to take; there is no default.
	Choose(ctx context.Context, question string, options []string) (int, error)
}

// An Installer installs single files and archives, for one run holding the
// lock.
type Installer struct {
	lock     *store.Lock
	dirs     store.Dirs
	places   install.Places
	ui       UI
	goarch   string
	proc     string // /proc, where running programs are found
	now      time.Time
	tmp      string // the run's temp folder, for downloads
	unpacked string // the run's folder for unpacking; "" until it's needed
	cleanup  []func() error
}

// NewInstaller returns an Installer. The caller closes it before it
// releases the lock.
func NewInstaller(l *store.Lock, d store.Dirs, ui UI, goarch string, now time.Time) (*Installer, error) {
	tmp, remove, err := l.NewTempDir(d.TempRoot())
	if err != nil {
		return nil, err
	}
	return &Installer{
		lock: l, dirs: d, places: install.Places{Bin: d.Bin, Apps: d.Apps()}, ui: ui,
		goarch: goarch, proc: "/proc", now: now, tmp: tmp, cleanup: []func() error{remove},
	}, nil
}

// Close removes the run's temporary folders.
func (in *Installer) Close() error {
	var errs []error
	for _, remove := range in.cleanup {
		errs = append(errs, remove())
	}
	return errors.Join(errs...)
}

// A Ready program is downloaded, checked and unpacked: only putting it in
// place is left.
type Ready struct {
	name  string
	state store.ProgramState // what will be recorded, without the paths
	file  string             // the program, when it stands alone
	// folder is the unpacked archive of a program that needs it, and inside
	// the program's path in it.
	folder, inside string
}

// Prepare downloads the file a of the release c for the program p, checks
// it, and finds the program in it. Nothing outside the run's temporary
// folders changes.
func (in *Installer) Prepare(ctx context.Context, s *github.Session, p store.Program, c Candidate, a github.Asset) (Ready, error) {
	file, err := Download(ctx, s, in.tmp, p.RepoID, a)
	if err != nil {
		return Ready{}, err
	}
	sum, err := sha256File(ctx, file)
	if err != nil {
		return Ready{}, err
	}
	r := Ready{name: p.Name, file: file, state: store.ProgramState{
		Name: p.Name, Version: c.Version, Released: c.Release.Published, Installed: in.now, SHA256: sum, NoDigest: a.Digest == "",
	}}
	if KindOfFile(a.Name) == Archive {
		err = in.unpack(ctx, p, &r)
	} else {
		err = in.checkProgram(file)
	}
	if ctx.Err() != nil {
		return Ready{}, context.Cause(ctx)
	}
	if err != nil {
		return Ready{}, fmt.Errorf("%s: %w", a.Name, err)
	}
	return r, nil
}

func (in *Installer) checkProgram(path string) error {
	f, err := os.Open(path) //nolint:gosec // G304: the checked download
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	kind, err := install.KindOf(f, in.goarch)
	if err == nil && kind == install.NotProgram {
		err = errors.New("it isn't a program")
	}
	return err
}

// unpack unpacks r's archive and finds the program in it.
func (in *Installer) unpack(ctx context.Context, p store.Program, r *Ready) error {
	if in.unpacked == "" {
		dir, remove, err := in.lock.NewTempDir(in.dirs.UnpackRoot())
		if err != nil {
			return err
		}
		in.unpacked, in.cleanup = dir, append(in.cleanup, remove)
	}
	dir, err := os.MkdirTemp(in.unpacked, "archive-")
	if err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o755); err != nil { //nolint:gosec // G302: it becomes the program's folder, like any other's
		return err
	}
	in.ui.Say(fmt.Sprintf("Unpacking %s…", p.Name)) // a large .tar.xz takes many seconds
	if err := install.Unpack(ctx, r.file, dir); err != nil {
		return err
	}
	found, err := install.Look(os.DirFS(dir), []string{p.Inside, p.Name, p.Repo}, in.goarch)
	if err != nil {
		return err
	}
	if found.Program == "" {
		i, err := in.ui.Choose(ctx, fmt.Sprintf("%s has several programs in its archive. Which one is it?", p.Name), found.Ask)
		if err != nil {
			return err
		}
		found.Program = found.Ask[i]
		if found.Alone, err = install.Alone(os.DirFS(dir), found.Program); err != nil {
			return err
		}
		if err := in.remember(p.Name, path.Base(found.Program)); err != nil {
			return err
		}
	}
	if found.Alone {
		r.file = filepath.Join(dir, filepath.FromSlash(found.Program))
		return nil
	}
	r.file, r.folder, r.inside = "", dir, found.Program
	return nil
}

// remember saves which program of its archive the user chose.
func (in *Installer) remember(name, inside string) error {
	return in.lock.UpdateConfig(in.dirs, func(c *store.Config) error {
		for i := range c.Programs {
			if c.Programs[i].Name == name {
				c.Programs[i].Inside = inside
			}
		}
		return nil
	})
}

// Place puts a prepared program in place of the version before it, if any,
// and records it. A stop is put off until that's done. It returns the
// command's path.
func (in *Installer) Place(ctx context.Context, r Ready) (command string, err error) {
	finishing := func() { in.ui.Say(fmt.Sprintf("Finishing installing %s, then stopping…", r.name)) }
	err = ChangeStep(ctx, finishing, func(context.Context) error {
		st := r.state
		if r.folder == "" {
			st.Command, err = in.places.PlaceFile(r.file, r.name)
			if err != nil {
				return err
			}
		} else {
			st.Folder, err = in.places.PlaceFolder(r.folder, r.inside, r.name, st.Version)
			if err != nil {
				return err
			}
			st.Command, err = in.places.LinkCommand(filepath.Join(st.Folder.Path, filepath.FromSlash(r.inside)), r.name)
			if err != nil {
				_, rmErr := in.places.RemoveFolder(st.Folder)
				return errors.Join(err, rmErr)
			}
		}
		command = st.Command
		err := in.lock.UpdateState(in.dirs, func(s *store.State) error {
			if before, ok := s.Program(r.name); ok {
				st.Old = before.Old
				if before.Folder.Path != "" {
					st.Old = append(st.Old, before.Folder)
				}
			}
			s.SetProgram(st)
			return nil
		})
		if err != nil || len(st.Old) == 0 {
			return err
		}
		in.removeOld(st)
		return nil
	})
	return command, err
}

// removeOld removes the folders of a program's earlier versions, but for
// those still running, which a later run removes. The new version is in
// place: what goes wrong here is said, and tried again by a later run.
func (in *Installer) removeOld(st store.ProgramState) {
	var keep []store.Folder
	for _, f := range st.Old {
		if install.Running(in.proc, f.Path) {
			keep = append(keep, f)
			continue
		}
		left, err := in.places.RemoveFolder(f)
		switch {
		case err != nil:
			in.ui.Say(fmt.Sprintf("%s: %v", st.Name, err))
			keep = append(keep, f)
		case left:
			in.ui.Say(fmt.Sprintf("%s: files that were added or changed since are still in %s", st.Name, f.Path))
		}
	}
	st.Old = keep
	err := in.lock.UpdateState(in.dirs, func(s *store.State) error {
		s.SetProgram(st)
		return nil
	})
	if err != nil {
		in.ui.Say(fmt.Sprintf("%s: %v", st.Name, err))
	}
}

// An Existing file has the name a program's command will get.
type Existing struct {
	Found bool
	// From is the release it's a file of; its Version is "" when it's none
	// of the recent ones': an archive's program, or the user's own file.
	From Candidate
}

// FindExisting looks at what has the command name of the program p, and
// whether it's one of the files of releases.
func (in *Installer) FindExisting(ctx context.Context, p store.Program, releases []github.Release) (Existing, error) {
	command := filepath.Join(in.dirs.Bin, p.Name)
	info, err := os.Lstat(command)
	if errors.Is(err, fs.ErrNotExist) {
		return Existing{}, nil
	}
	if err != nil {
		return Existing{}, err
	}
	if !info.Mode().IsRegular() {
		return Existing{Found: true}, nil
	}
	sum, err := sha256File(ctx, command)
	if err != nil {
		return Existing{}, err
	}
	for _, r := range releases {
		ver, ok := ReleaseVersion(r, p.Product)
		if !ok {
			continue
		}
		for _, a := range r.Assets {
			if strings.EqualFold(a.Digest, "sha256:"+sum) {
				return Existing{Found: true, From: Candidate{Release: r, Version: ver, File: FileChoice{File: a.Name}}}, nil
			}
		}
	}
	return Existing{Found: true}, nil
}

// Adopt records the file FindExisting recognised as the installed program.
func (in *Installer) Adopt(p store.Program, c Candidate) error {
	st := store.ProgramState{Name: p.Name, Version: c.Version, Released: c.Release.Published, Installed: in.now, Command: filepath.Join(in.dirs.Bin, p.Name)}
	for _, a := range c.Release.Assets {
		if a.Name == c.File.File {
			st.SHA256 = strings.ToLower(strings.TrimPrefix(a.Digest, "sha256:"))
		}
	}
	return in.lock.UpdateState(in.dirs, func(s *store.State) error {
		s.SetProgram(st)
		return nil
	})
}
