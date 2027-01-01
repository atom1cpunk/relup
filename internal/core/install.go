package core

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/install"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
)

// A UI is how the core asks the user and reports to them: the commands, the
// TUI, and a fake in tests.
type UI interface {
	// Say reports a line.
	Say(line string)
	// Choose asks which of options to take; there is no default.
	Choose(ctx context.Context, question string, options []string) (int, error)
}

// An Installer installs programs, for one run holding the lock.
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
	sys      *system.System
	// Terminal is the user's, for the package tool.
	Terminal system.Terminal
}

// NewInstaller returns an Installer. The caller closes it before it
// releases the lock.
func NewInstaller(l *store.Lock, d store.Dirs, sys *system.System, ui UI, goarch string, now time.Time) (*Installer, error) {
	tmp, remove, err := l.NewTempDir(d.TempRoot())
	if err != nil {
		return nil, err
	}
	return &Installer{
		lock: l, dirs: d, sys: sys, places: install.Places{Bin: d.Bin, Apps: d.Apps()}, ui: ui,
		goarch: goarch, proc: "/proc", now: now, tmp: tmp, cleanup: []func() error{remove},
	}, nil
}

// log returns the log for lines about the program p.
func (in *Installer) log(p store.Program) *store.Log { return in.lock.Log.For(p.Name) }

// placesFor returns where programs go, with the changes logged as p's.
func (in *Installer) placesFor(p store.Program) install.Places {
	places := in.places
	places.Log = in.log(p)
	return places
}

// PackageLog returns the package tool's own log (system.PackageLog).
func (in *Installer) PackageLog() string { return in.sys.PackageLog() }

// UpgradeFirst returns the command to run when InstallNeeded's download
// failed (system.UpgradeFirst).
func (in *Installer) UpgradeFirst() string { return in.sys.UpgradeFirst() }

// say reports a line about the program p to the user and the log.
func (in *Installer) say(p store.Program, line string) {
	in.ui.Say(line)
	in.log(p).Printf("%s", strings.TrimPrefix(line, p.Name+": "))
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
	// Program is the file name of the program: the downloaded file's, or
	// the program's in its archive.
	Program string
	// Chosen is what store.Program.InsidePath remembers, when the user
	// picked the program among an archive's.
	Chosen string
	// Graphical: the program can have a menu entry.
	Graphical bool
	// Package is the package in the file, for one.
	Package system.Package
	// Needs are the packages the program needs to start and that aren't
	// installed: InstallNeeded comes before Place.
	Needs []string

	menu  install.Menu
	state store.ProgramState // what will be recorded, without the paths
	file  string             // the program, when it stands alone
	// folder is the unpacked archive of a program that needs it, and inside
	// the program's path in it.
	folder, inside string
	script         bool // that program is a script
}

// Version returns the version of the release the program is from.
func (r Ready) Version() string { return r.state.Version }

// Prepare downloads the file a of the release c for the program p, checks
// it, and finds the program in it. Nothing outside the run's temporary
// folders changes.
func (in *Installer) Prepare(ctx context.Context, s *github.Session, p store.Program, c Candidate, a github.Asset) (_ Ready, err error) {
	log := in.log(p)
	defer func() {
		if err != nil {
			log.Failed("getting "+a.Name, err)
		}
	}()
	log.Debugf("downloading %s of release %s", a.Name, c.Release.Tag)
	file, err := Download(ctx, s, in.tmp, p.RepoID, a)
	if err != nil {
		return Ready{}, err
	}
	if a.Digest == "" {
		log.Printf("downloaded %s (%s); GitHub has no digest, its size matches", a.Name, SizeText(a.Size))
	} else {
		log.Printf("downloaded %s (%s), SHA-256 matches GitHub", a.Name, SizeText(a.Size))
	}
	sum, err := sha256File(ctx, file)
	if err != nil {
		return Ready{}, err
	}
	r := Ready{Program: a.Name, file: file, state: store.ProgramState{
		RepoID: p.RepoID, Product: p.Product, Version: c.Version, Released: c.Release.Published, Installed: in.now, SHA256: sum, NoDigest: a.Digest == "", File: a.Name,
	}}
	switch KindOfFile(a.Name) {
	case Package:
		r.Package, err = in.sys.PackageFile(ctx, file)
	case Archive:
		err = in.unpack(ctx, p, &r)
	case Packed:
		if r.file, err = in.decompress(ctx, file); err != nil {
			break
		}
		if r.state.ProgramSHA256, err = sha256File(ctx, r.file); err == nil {
			err = in.lookProgram(ctx, &r)
		}
	default:
		err = in.lookProgram(ctx, &r)
	}
	if ctx.Err() != nil {
		return Ready{}, context.Cause(ctx)
	}
	if err != nil {
		return Ready{}, fmt.Errorf("%s: %w", a.Name, err)
	}
	return r, nil
}

// decompress unpacks a compressed program into the run's temporary folder, and
// returns its path there.
func (in *Installer) decompress(ctx context.Context, file string) (string, error) {
	dir, err := os.MkdirTemp(in.tmp, "program-")
	if err != nil {
		return "", err
	}
	to := filepath.Join(dir, "program")
	return to, install.Decompress(ctx, file, to)
}

// lookProgram checks r's single file, and finds what it needs when it's an
// AppImage.
func (in *Installer) lookProgram(ctx context.Context, r *Ready) error {
	appImage, err := in.checkProgram(r.file)
	if appImage && err == nil {
		err = in.lookAppImage(ctx, r)
	}
	return err
}

// SizeText shows a file's size.
func SizeText(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}

// checkProgram checks that a downloaded file is a program for this
// processor, and reports whether it's an AppImage.
func (in *Installer) checkProgram(path string) (appImage bool, err error) {
	f, err := os.Open(path) //nolint:gosec // G304: the checked download
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	kind, err := install.KindOf(f, in.goarch)
	if err == nil && kind == install.NotProgram {
		err = errors.New("it isn't a program")
	}
	return kind == install.AppImage, err
}

// lookAppImage finds what r's menu entry needs in its AppImage, and what the
// AppImage needs to start.
func (in *Installer) lookAppImage(ctx context.Context, r *Ready) error {
	dir, err := os.MkdirTemp(in.tmp, "menu-")
	if err != nil {
		return err
	}
	r.menu, r.Graphical, err = install.AppImageMenu(ctx, r.file, dir)
	if err != nil {
		return err
	}
	f, err := os.Open(r.file)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	fuse, err := install.NeedsFUSE(f)
	if fuse {
		r.Needs = in.sys.MissingForFUSE()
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
	in.log(p).Debugf("unpacking %s", r.state.File)
	if err := install.Unpack(ctx, in.sys.Tools, r.file, dir); err != nil {
		return err
	}
	var chosen func(string) bool
	question := fmt.Sprintf("%s has several programs in its archive. Which one is it?", p.Name)
	if p.InsidePath != "" {
		chosen = func(name string) bool { return insidePath(name, r.state.Version) == p.InsidePath }
		question = fmt.Sprintf("The program you chose for %s isn't at the same place in the archive of %s. Which one is it?", p.Name, r.state.Version)
	}
	found, err := install.Look(os.DirFS(dir), []string{p.Inside, p.CommandName(), p.Repo}, chosen, in.goarch)
	if err != nil {
		return err
	}
	if found.Program == "" {
		i, err := in.ui.Choose(ctx, question, found.Ask)
		if err != nil {
			return err
		}
		found.Program = found.Ask[i]
		if found.Alone, err = install.Alone(os.DirFS(dir), found.Program); err != nil {
			return err
		}
		r.Chosen = insidePath(found.Program, r.state.Version)
	}
	r.Program = path.Base(found.Program)
	if r.state.ProgramSHA256, err = sha256File(ctx, filepath.Join(dir, filepath.FromSlash(found.Program))); err != nil {
		return err
	}
	r.menu, r.Graphical, err = install.LookMenu(os.DirFS(dir), found.Program, found.Alone)
	if err != nil {
		return err
	}
	if found.Alone {
		r.file = filepath.Join(dir, filepath.FromSlash(found.Program))
		return nil
	}
	r.file, r.folder, r.inside = "", dir, found.Program
	f, err := os.Open(filepath.Join(dir, filepath.FromSlash(found.Program))) //nolint:gosec // G304: a file Look found in dir
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	kind, err := install.KindOf(f, in.goarch)
	r.script = kind == install.Script
	return err
}

// Place puts a prepared program in place of the version before it, if any,
// and records it. It writes the menu entry, if p.Menu says so. A stop is put
// off until that's done. It returns the command's path.
func (in *Installer) Place(ctx context.Context, p store.Program, r Ready) (command string, err error) {
	finishing := func() { in.say(p, fmt.Sprintf("Finishing installing %s, then stopping…", p.Name)) }
	log, places := in.log(p), in.placesFor(p)
	defer func() {
		if err != nil {
			log.Failed("installing "+r.state.Version, err)
		}
	}()
	err = ChangeStep(ctx, finishing, func(ctx context.Context) error {
		st := r.state
		st.Name = p.Name
		if r.folder == "" {
			st.Command, err = places.PlaceFile(r.file, p.CommandName())
			if err != nil {
				return err
			}
		} else {
			st.Folder, err = places.PlaceFolder(r.folder, r.inside, p.CommandName(), st.Version)
			if err != nil {
				return err
			}
			start := places.LinkCommand
			if r.script {
				start = places.PlaceStarter
			}
			st.Command, err = start(filepath.Join(st.Folder.Path, filepath.FromSlash(r.inside)), p.CommandName())
			if err != nil {
				_, rmErr := places.RemoveFolder(st.Folder)
				return errors.Join(err, rmErr)
			}
		}
		command = st.Command
		if err := in.placeMenu(ctx, p, r, &st); err != nil {
			return err
		}
		err = in.lock.UpdateState(in.dirs, func(s *store.State) error {
			if before, ok := s.Program(p); ok {
				st.Old = before.Old
				if before.Folder.Path != "" {
					st.Old = append(st.Old, before.Folder)
				}
				// The name of a folder that was deleted is free again.
				st.Old = slices.DeleteFunc(st.Old, func(f store.Folder) bool { return f.Path == st.Folder.Path })
			}
			s.SetProgram(st)
			return nil
		})
		if err != nil {
			return err
		}
		log.Printf("installed %s", st.Version)
		if len(st.Old) > 0 {
			in.removeOld(st)
		}
		return nil
	})
	return command, err
}

// placeMenu writes the program's menu entry when the user wants one. The
// program works without it: what goes wrong is said, no more.
func (in *Installer) placeMenu(ctx context.Context, p store.Program, r Ready, st *store.ProgramState) error {
	all, status, err := store.LoadState(in.dirs)
	if err != nil {
		return err
	}
	if status == store.Loaded {
		before, _ := all.Program(p)
		st.Menu = before.Menu
	}
	if p.Menu != MenuYes || !r.Graphical {
		return nil
	}
	st.Menu, err = install.PlaceMenu(in.dirs, in.log(p), filepath.Base(in.dirs.Data), p.CommandName(), st.Command, r.menu, st.Menu)
	if err != nil {
		in.say(p, err.Error())
		return nil
	}
	in.refreshMenu(ctx, st.Menu)
	return nil
}

// refreshMenu tells the desktop that the menu entry e changed, so the file
// types it names open with it. Desktops without the tool look for themselves.
func (in *Installer) refreshMenu(ctx context.Context, e store.MenuEntry) {
	if e.Path != "" && in.sys.Tools != nil {
		_, _, _ = in.sys.Tools.Output(ctx, "update-desktop-database", []string{filepath.Dir(e.Path)})
	}
}

// The user's answers about a menu entry (store.Program.Menu).
const (
	MenuYes = "yes"
	MenuNo  = "no"
)

// RemoveOld removes the folders of earlier versions that couldn't be removed
// when they were replaced, but for those still running.
func (in *Installer) RemoveOld(ctx context.Context) error {
	return ChangeStep(ctx, nil, func(context.Context) error {
		s, status, err := store.LoadState(in.dirs)
		if err != nil || status != store.Loaded {
			return err
		}
		for _, st := range s.Programs {
			if len(st.Old) > 0 {
				in.removeOld(st)
			}
		}
		return nil
	})
}

// removeOld removes the folders of a program's earlier versions, but for
// those still running, which a later run removes. The new version is in
// place: what goes wrong here is said, and tried again by a later run.
func (in *Installer) removeOld(st store.ProgramState) {
	var keep []store.Folder
	p := store.Program{Name: st.Name}
	for _, f := range st.Old {
		if install.Running(in.proc, f.Path) {
			in.log(p).Printf("left folder %s: it's still running from there", f.Path)
			keep = append(keep, f)
			continue
		}
		left, err := in.placesFor(p).RemoveFolder(f)
		switch {
		case err != nil:
			in.say(p, fmt.Sprintf("%s: %v", st.Name, err))
			keep = append(keep, f)
		case left:
			in.say(p, fmt.Sprintf("%s: files that were added or changed since are still in %s", st.Name, f.Path))
		}
	}
	st.Old = keep
	err := in.lock.UpdateState(in.dirs, func(s *store.State) error {
		s.SetProgram(st)
		return nil
	})
	if err != nil {
		in.say(p, fmt.Sprintf("%s: %v", st.Name, err))
	}
}

// An Existing file has the name a program's command will get.
type Existing struct {
	Found bool
	// From is the release it's a file of; its Version is "" when it's none
	// of the recent ones', or can't run here.
	From Candidate
	// Recorded: relup installed it, and has the record still, though the
	// program is only being added: the settings were reset.
	Recorded bool
	// state is its record, or for a file relup didn't install, what one would
	// say of its place.
	state store.ProgramState
}

// FindExisting looks at what has the command name of the program p, and
// whether it's one of the files of releases.
func (in *Installer) FindExisting(ctx context.Context, p store.Program, releases []github.Release, t Target) (Existing, error) {
	command := filepath.Join(in.dirs.Bin, p.CommandName())
	info, err := os.Lstat(command)
	if errors.Is(err, fs.ErrNotExist) {
		return Existing{}, nil
	}
	if err != nil {
		return Existing{}, err
	}
	if e, known, err := in.findRecorded(ctx, p, command, releases); err != nil || known {
		return e, err
	}
	if !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return Existing{Found: true}, nil
	}
	// A program that updated itself isn't the file recorded, but the menu entry
	// relup added is still its own.
	s, _, err := store.LoadState(in.dirs)
	if err != nil {
		return Existing{}, err
	}
	var menu store.MenuEntry
	if st, ok := s.Program(p); ok && st.RepoID != 0 && st.Command == command {
		menu = st.Menu
	}
	if _, err := in.checkProgram(command); err != nil {
		return Existing{Found: true}, nil //nolint:nilerr // it isn't a program that runs here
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
		here := FilesFor(assetNames(r), t)
		for _, a := range r.Assets {
			if strings.EqualFold(a.Digest, "sha256:"+sum) && slices.Contains(here, a.Name) {
				return Existing{Found: true, From: Candidate{Release: r, Version: ver, File: FileChoice{File: a.Name}}, state: store.ProgramState{Name: p.Name, Command: command, Menu: menu}}, nil
			}
		}
	}
	return Existing{Found: true}, nil
}

// findRecorded looks for the program p among the records, for FindExisting: it
// must still be at command as relup installed it. When only what started it is
// left there, that's known too, and nothing is found: it may be replaced.
func (in *Installer) findRecorded(ctx context.Context, p store.Program, command string, releases []github.Release) (e Existing, known bool, err error) {
	s, _, err := store.LoadState(in.dirs)
	if err != nil {
		return Existing{}, false, err
	}
	st, ok := s.Program(p)
	if !ok || st.RepoID == 0 || st.Command != command {
		return Existing{}, false, nil
	}
	if now, err := LookAt(ctx, in.dirs, p, st); err != nil || now.What != AsInstalled {
		return Existing{}, now.What == Gone, err
	}
	from := Candidate{Version: st.Version, Release: github.Release{Published: st.Released}, File: FileChoice{File: st.File}}
	for _, r := range releases {
		if ver, ok := ReleaseVersion(r, p.Product); ok && ver == st.Version {
			from.Release = r
		}
	}
	return Existing{Found: true, From: from, Recorded: true, state: st}, true, nil
}

// Adopt records the file FindExisting recognised as the installed program.
func (in *Installer) Adopt(p store.Program, e Existing) error {
	c := e.From
	if e.Recorded {
		in.log(p).Printf("already installed: %s %s, by relup", filepath.Join(in.dirs.Bin, p.CommandName()), c.Version)
		return nil
	}
	st := store.ProgramState{Name: p.Name, RepoID: p.RepoID, Product: p.Product, Version: c.Version, Released: c.Release.Published, Installed: in.now, Command: filepath.Join(in.dirs.Bin, p.CommandName()), File: c.File.File, Menu: e.state.Menu}
	for _, a := range c.Release.Assets {
		if a.Name == c.File.File {
			st.SHA256 = strings.ToLower(strings.TrimPrefix(a.Digest, "sha256:"))
		}
	}
	err := in.lock.UpdateState(in.dirs, func(s *store.State) error {
		s.SetProgram(st)
		return nil
	})
	if err == nil {
		in.log(p).Printf("already installed: %s %s, not from a package", st.Command, st.Version)
	}
	return err
}
