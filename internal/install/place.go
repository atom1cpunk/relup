package install

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/atom1cpunk/relup/internal/store"
)

// Places are the folders programs go to.
type Places struct {
	Bin  string // ~/.local/bin: single files, and links to programs in folders
	Apps string // relup's folder for programs that need theirs
	Log  *store.Log
}

// putting returns what putting a file at path does, for Log.Change.
func putting(path string) string {
	if _, err := os.Lstat(path); err == nil {
		return "replace"
	}
	return "create"
}

// PlaceFile installs the program at src as the command name, replacing what
// has that name, and returns its path. Whatever happens, the command is
// either the old file or the new one, whole; a running program goes on with
// the old one.
func (p Places) PlaceFile(src, name string) (command string, err error) {
	in, err := os.Open(src) //nolint:gosec // G304: the checked download
	if err != nil {
		return "", fmt.Errorf("installing %s: %w", name, err)
	}
	defer func() { _ = in.Close() }()
	return p.placeCommand(in, name, "program")
}

// PlaceStarter makes the command name a small script that starts the script
// at target, replacing what has that name, and returns its path. A link
// won't do for a script: it's told the link's path as its own, and may look
// for its program there.
func (p Places) PlaceStarter(target, name string) (command string, err error) {
	return p.placeCommand(strings.NewReader(starterStart(target)+"' \"$@\"\n"), name, "starter script for "+target+":")
}

// starterStart returns the start of a starter script, up to the end of
// target, which may be the folder its script is in.
func starterStart(target string) string {
	return "#!/bin/sh\nexec '" + strings.ReplaceAll(target, "'", `'\''`)
}

// placeCommand writes in as the command name; what says what it is, for the
// log.
func (p Places) placeCommand(in io.Reader, name, what string) (command string, err error) {
	command = filepath.Join(p.Bin, name)
	err = p.Log.Change(putting(command), what+" "+command, func() error { return p.writeCommand(in, name, command) })
	if err != nil {
		return "", err
	}
	return command, nil
}

func (p Places) writeCommand(in io.Reader, name, command string) (err error) {
	if err := os.MkdirAll(p.Bin, dirMode); err != nil { //nolint:gosec // G301: ~/.local/bin is an ordinary folder of the user's
		return fmt.Errorf("installing %s: %w", name, err)
	}
	tmp, err := os.CreateTemp(p.Bin, "."+name+".tmp-*")
	if err != nil {
		return fmt.Errorf("installing %s: %w", name, err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
		}
	}()
	_, err = io.Copy(tmp, in)
	if err == nil {
		err = tmp.Chmod(programMode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if err == nil {
		err = tmp.Close()
	}
	if err == nil {
		err = os.Rename(tmp.Name(), command)
	}
	if err != nil {
		return fmt.Errorf("installing %s: %w", name, err)
	}
	return nil
}

// PlaceFolder installs the unpacked archive in the folder unpacked, which
// must be on the same disk as p.Apps, as <name>-<version>, or with a number
// after it when that's taken. program is its program's path in the folder.
// Nothing runs it yet: LinkCommand or PlaceStarter does that.
func (p Places) PlaceFolder(unpacked, program, name, version string) (store.Folder, error) {
	fail := func(err error) (store.Folder, error) {
		return store.Folder{}, fmt.Errorf("installing %s: %w", name, err)
	}
	root, err := os.OpenRoot(unpacked)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = root.Close() }()
	// A zip file made on Windows doesn't say what can be run.
	if err := root.Chmod(filepath.FromSlash(program), programMode); err != nil {
		return fail(err)
	}
	files, err := list(root.FS())
	if err != nil {
		return fail(err)
	}
	if err := os.MkdirAll(p.Apps, dirMode); err != nil { //nolint:gosec // G301: programs, like those in ~/.local/bin
		return fail(err)
	}
	folder := filepath.Join(p.Apps, name+"-"+version)
	for n := 2; ; n++ {
		if _, err := os.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return fail(err)
		}
		folder = filepath.Join(p.Apps, name+"-"+version+"-"+strconv.Itoa(n))
	}
	if err := p.Log.Change("create", "folder "+folder, func() error { return os.Rename(unpacked, folder) }); err != nil {
		return fail(err)
	}
	return store.Folder{Path: folder, Program: program, Files: files}, nil
}

// LinkCommand makes the command name a link to the program at target,
// replacing what has that name in one step, and returns the command's path.
func (p Places) LinkCommand(target, name string) (command string, err error) {
	if err := os.MkdirAll(p.Bin, dirMode); err != nil { //nolint:gosec // G301: as in PlaceFile
		return "", fmt.Errorf("installing %s: %w", name, err)
	}
	// A folder of its own gives the new link a free name to be renamed from.
	tmp, err := os.MkdirTemp(p.Bin, "."+name+".tmp-*")
	if err != nil {
		return "", fmt.Errorf("installing %s: %w", name, err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	command = filepath.Join(p.Bin, name)
	link := filepath.Join(tmp, name)
	if err := os.Symlink(target, link); err != nil {
		return "", fmt.Errorf("installing %s: %w", name, err)
	}
	if err := p.Log.Change(putting(command), "link "+command+" to "+target, func() error { return os.Rename(link, command) }); err != nil {
		return "", fmt.Errorf("installing %s: %w", name, err)
	}
	return command, nil
}

// RemoveCommand removes a program's command. folder is the folder it starts a
// program in, "" for a program by itself. A command that is something else
// by now isn't relup's: it stays, and left is true. One that is gone already
// is no error.
func (p Places) RemoveCommand(command, folder string) (left bool, err error) {
	ours, err := p.Ours(command, folder)
	if errors.Is(err, fs.ErrNotExist) {
		p.Log.Printf("command %s was gone already", command)
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("removing %s: %w", command, err)
	}
	if !ours {
		return true, nil
	}
	return false, p.Log.Change("delete", "command "+command, func() error { return os.Remove(command) })
}

// RenameCommand gives a program's command another name, and returns its new
// path; folder is as in RemoveCommand. It replaces nothing. A command that
// is gone only gets its new path.
func (p Places) RenameCommand(command, folder, name string) (string, error) {
	renamed := filepath.Join(p.Bin, name)
	if _, err := os.Lstat(renamed); !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s is there already", renamed)
	}
	ours, err := p.Ours(command, folder)
	if errors.Is(err, fs.ErrNotExist) {
		return renamed, nil
	}
	if err == nil && !ours {
		err = errors.New("it was replaced by something else")
	}
	if err == nil {
		err = p.Log.Change("rename", "command "+command+" to "+renamed, func() error { return os.Rename(command, renamed) })
	}
	if err != nil {
		return "", fmt.Errorf("renaming %s: %w", command, err)
	}
	return renamed, nil
}

// Ours reports whether a command is still what relup put there; folder is as
// in RemoveCommand. A program by itself may have updated itself, so any file
// will do.
func (p Places) Ours(command, folder string) (bool, error) {
	if filepath.Dir(command) != filepath.Clean(p.Bin) {
		return false, fmt.Errorf("it isn't in %s", p.Bin)
	}
	info, err := os.Lstat(command)
	if err != nil {
		return false, err
	}
	switch {
	case folder != "" && info.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(command)
		return strings.HasPrefix(target, folder+string(filepath.Separator)), err
	case folder != "" && info.Mode().IsRegular():
		return startsWith(command, starterStart(folder+string(filepath.Separator)))
	}
	return info.Mode().IsRegular(), nil
}

// startsWith reports whether the file at path starts with text.
func startsWith(path, text string) (bool, error) {
	f, err := os.Open(path) //nolint:gosec // G304: a command in ~/.local/bin
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	got, err := io.ReadAll(io.LimitReader(f, int64(len(text))))
	return string(got) == text, err
}

// list returns the files and links in a folder.
func list(folder fs.FS) ([]store.File, error) {
	var files []store.File
	err := fs.WalkDir(folder, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		f := store.File{Path: name, Size: info.Size(), ModTime: info.ModTime().UTC()}
		if d.Type()&fs.ModeSymlink != 0 {
			if f.Link, err = fs.ReadLink(folder, name); err != nil {
				return err
			}
		}
		files = append(files, f)
		return nil
	})
	return files, err
}

// RemoveFolder removes a program's folder: the files relup put there, empty
// files, and the folders that leaves empty. What was added or changed since
// stays, and left is true. When the program itself changed, it updated
// itself: the changed files are its own then, and go too. A folder that is
// gone already is no error.
func (p Places) RemoveFolder(f store.Folder) (left bool, err error) {
	if filepath.Dir(f.Path) != filepath.Clean(p.Apps) {
		return false, fmt.Errorf("removing %s: it isn't in %s", f.Path, p.Apps)
	}
	if _, err := os.Lstat(f.Path); errors.Is(err, fs.ErrNotExist) {
		p.Log.Printf("folder %s was gone already", f.Path)
		return false, nil
	}
	p.Log.Printf("deleting folder %s", f.Path)
	left, err = p.removeFolder(f)
	switch {
	case err != nil:
		p.Log.Failed("deleting folder "+f.Path, err)
	case left:
		p.Log.Printf("deleted what relup put in folder %s", f.Path)
	default:
		p.Log.Printf("deleted folder %s", f.Path)
	}
	return left, err
}

func (p Places) removeFolder(f store.Folder) (left bool, err error) {
	folder := f.Path
	root, err := os.OpenRoot(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("removing %s: %w", folder, err)
	}
	defer func() { _ = root.Close() }()
	now, err := list(root.FS())
	if err != nil {
		return false, fmt.Errorf("removing %s: %w", folder, err)
	}
	ours := map[string]store.File{}
	for _, f := range f.Files {
		ours[f.Path] = f
	}
	changed := func(f store.File) bool { return differs(f, ours[f.Path]) }
	updatedItself := slices.ContainsFunc(now, func(n store.File) bool { return n.Path == f.Program && changed(n) })
	if updatedItself {
		p.Log.Printf("%s updated itself", filepath.Join(folder, filepath.FromSlash(f.Program)))
	}
	for _, f := range now {
		_, known := ours[f.Path]
		empty := f.Size == 0 && f.Link == ""
		if !empty && (!known || changed(f) && !updatedItself) {
			left = true
			p.Log.Debugf("left %s: added or changed since", filepath.Join(folder, filepath.FromSlash(f.Path)))
			continue
		}
		if err := root.Remove(filepath.FromSlash(f.Path)); err != nil {
			return false, fmt.Errorf("removing %s: %w", folder, err)
		}
	}
	var dirs []string
	err = fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, name)
		}
		return err
	})
	if err != nil {
		return left, fmt.Errorf("removing %s: %w", folder, err)
	}
	// Those inside first; one that isn't empty has something left in it.
	for _, d := range slices.Backward(dirs) {
		if d != "." {
			_ = root.Remove(filepath.FromSlash(d))
		}
	}
	if left {
		return true, nil
	}
	if err := os.Remove(folder); err != nil {
		return false, fmt.Errorf("removing %s: %w", folder, err)
	}
	return false, nil
}

func differs(now, was store.File) bool {
	return now.Size != was.Size || now.Link != was.Link || !now.ModTime.Equal(was.ModTime)
}

// Changed reports whether the program in a folder isn't as relup put it
// there, by its size and date. One that is gone, or no folder, is no change.
func Changed(f store.Folder) (bool, error) {
	i := slices.IndexFunc(f.Files, func(was store.File) bool { return was.Path == f.Program })
	if f.Path == "" || i < 0 || f.Files[i].Link != "" {
		return false, nil
	}
	info, err := os.Lstat(filepath.Join(f.Path, filepath.FromSlash(f.Program)))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return differs(store.File{Size: info.Size(), ModTime: info.ModTime().UTC()}, f.Files[i]), nil
}

// Running reports whether one of the user's processes runs a program in the
// folder. proc is /proc; processes of other users can't be read and don't
// count.
func Running(proc, folder string) bool {
	if real, err := filepath.EvalSymlinks(folder); err == nil {
		folder = real // /proc shows no links
	}
	exes, _ := filepath.Glob(filepath.Join(proc, "[0-9]*", "exe")) // the pattern is well formed
	return slices.ContainsFunc(exes, func(exe string) bool {
		target, err := os.Readlink(exe)
		return err == nil && strings.HasPrefix(target, folder+string(filepath.Separator))
	})
}
