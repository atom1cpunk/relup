package store

import (
	"cmp"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

// Format versions of relup's files. From the first release
// on, each goes up whenever a field is added, renamed or changes meaning:
// Go's JSON reader would otherwise let an older build drop fields it
// doesn't know.
const (
	ConfigFormat = 3 // 2: Program.Command, InsidePath, KeepInstalling; 3: Config.Watched
	StateFormat  = 3 // 2: ProgramState.RepoID, Product, ProgramSHA256; 3: State.Watched
)

// Config is config.json: the user's choices.
type Config struct {
	Format   int       `json:"format"`
	Programs []Program `json:"programs"`
	Watched  []Watched `json:"watched"`
}

// A Watched project is one on the watch list: the user wants its news only.
type Watched struct {
	RepoID int64  `json:"repo_id"`
	Owner  string `json:"owner"` // the repository's last known owner and name
	Repo   string `json:"repo"`
	// Prereleases: show its pre-releases too.
	Prereleases bool `json:"prereleases"`
}

// A Program is one program relup follows, with the user's choices.
type Program struct {
	Name   string `json:"name"`    // what it's called in relup: "localsend"
	RepoID int64  `json:"repo_id"` // GitHub's ID: renames and transfers keep it
	Owner  string `json:"owner"`   // the repository's last known owner and name
	Repo   string `json:"repo"`
	// Command is the file name of its command, which stays when the user
	// gives the program another Name; "" while it's Name. See CommandName.
	Command string `json:"command"`
	// Product is the chosen product's tag prefix, "" for plain version
	// tags; Prefixes are the repository's prefixes when it was chosen,
	// so a renamed one is noticed.
	Product  string   `json:"product"`
	Prefixes []string `json:"prefixes"`
	// Prereleases: follow pre-releases.
	Prereleases bool `json:"prereleases"`
	// SingleFile: a single file even when releases have a package.
	SingleFile bool `json:"single_file"`
	// FilePattern is the chosen file's name with the version left
	// variable.
	FilePattern string `json:"file_pattern"`
	// Inside is the name the program has in the archive, when that isn't its
	// command's.
	Inside string `json:"inside"`
	// InsidePath is the program's path in the archive, with the version left
	// variable, when the user chose it among several.
	InsidePath string `json:"inside_path"`
	// Menu is whether the user wants a menu entry: "yes", "no", or "" when
	// they haven't been asked.
	Menu string `json:"menu"`
	// ReportOnly: new versions are only reported, never installed.
	ReportOnly bool `json:"report_only"`
	// KeepInstalling: new versions are installed even when the program
	// updated itself: the user turned installing on again.
	KeepInstalling bool `json:"keep_installing"`
	// Pinned is the version the program is held at; "" for not held.
	Pinned string `json:"pinned"`
	// Skipped are the versions that are never offered.
	Skipped []string `json:"skipped"`
}

// CommandName returns the file name of p's command in Dirs.Bin. Its folder,
// menu entry and icon are named after it too.
func (p Program) CommandName() string { return cmp.Or(p.Command, p.Name) }

// SetCommand makes name the file name of p's command.
func (p *Program) SetCommand(name string) {
	if p.Command = name; name == p.Name {
		p.Command = ""
	}
}

// Rename makes name what p is called in relup; its command stays.
func (p *Program) Rename(name string) {
	command := p.CommandName()
	p.Name = name
	p.SetCommand(command)
}

// State is state.json: what relup did.
type State struct {
	Format   int            `json:"format"`
	Programs []ProgramState `json:"programs"`
	Watched  []WatchedState `json:"watched"`
}

// A WatchedState is what the user has seen of a watched project. Releases are
// told apart by when they were published, by GitHub's clock alone.
type WatchedState struct {
	RepoID int64 `json:"repo_id"`
	// Checked is when GitHub gave the answer last shown.
	Checked time.Time `json:"checked"`
	// Latest is the newest release in that answer, and Seen the newest in the
	// one shown before it: what's between them is news.
	Latest time.Time `json:"latest"`
	Seen   time.Time `json:"seen"`
}

// A ProgramState is what relup keeps about one program, by its name.
type ProgramState struct {
	Name string `json:"name"`
	// RepoID and Product are the program's, as in Program; RepoID is 0 in a
	// record of 0.5.0-alpha.1's (Of).
	RepoID  int64  `json:"repo_id"`
	Product string `json:"product"`
	Version string `json:"version"` // of the release installed
	// Released is when that release was published: versions that can't be
	// compared go by it.
	Released  time.Time `json:"released"`
	Installed time.Time `json:"installed"` // when relup installed it, or first saw it
	SHA256    string    `json:"sha256"`    // of the downloaded file, in hex
	NoDigest  bool      `json:"no_digest"` // GitHub had no digest to check it with
	File      string    `json:"file"`      // that file's name
	// ProgramSHA256 is the program's, when the file is an archive; "" when
	// it isn't known.
	ProgramSHA256 string `json:"program_sha256"`
	// Package is the name of the installed package, "" for a single file,
	// and PackageVersion its version in the package database, as relup last
	// saw it.
	Package        string `json:"package"`
	PackageVersion string `json:"package_version"`
	// Command is the program's path in Dirs.Bin: the program itself, or
	// what starts it when it needs its Folder: a link, or a small script
	// when the program is a script too. "" for a package.
	Command string `json:"command"`
	Folder  Folder `json:"folder"`
	// Old are the folders of earlier versions that couldn't be removed when
	// they were replaced, mostly because they were still running.
	Old  []Folder  `json:"old"`
	Menu MenuEntry `json:"menu"`
}

// A MenuEntry is the menu entry relup wrote for a program.
type MenuEntry struct {
	Path string `json:"path"` // "" for none
	Icon string `json:"icon"` // "" for none
}

// A Folder is a program's folder in Dirs.Apps, and what relup put there.
type Folder struct {
	Path    string `json:"path"`    // "" for none
	Program string `json:"program"` // the program's path in it, slash-separated
	Files   []File `json:"files"`
}

// A File is a file relup put in a program's folder, as it was then: one
// that differs now was changed by the program or the user.
type File struct {
	Path    string    `json:"path"` // in the folder, slash-separated
	Size    int64     `json:"size"`
	ModTime time.Time `json:"mod_time"`
	Link    string    `json:"link"` // a symbolic link's target
}

// Of reports whether st is the record of the program p. One that only has its
// name can be another program's: the settings may have been reset, or
// restored from an earlier copy. One that doesn't say whose it is counts as p's.
func (st ProgramState) Of(p Program) bool {
	return st.Name == p.Name && (st.RepoID == 0 || st.RepoID == p.RepoID && st.Product == p.Product)
}

// Program returns what relup keeps about the program p.
func (s State) Program(p Program) (ProgramState, bool) {
	for _, st := range s.Programs {
		if st.Of(p) {
			return st, true
		}
	}
	return ProgramState{}, false
}

// SetProgram replaces what relup keeps about the program called p.Name.
func (s *State) SetProgram(p ProgramState) {
	for i := range s.Programs {
		if s.Programs[i].Name == p.Name {
			s.Programs[i] = p
			return
		}
	}
	s.Programs = append(s.Programs, p)
}

// Status says how a file was found.
type Status int

const (
	// Loaded: read and understood.
	Loaded Status = iota
	// Missing: no file yet; the value is empty.
	Missing
	// Newer: written by a newer build, read as well as this build can: only
	// read-only commands may use it, and nothing may save it.
	Newer
	// Damaged: unreadable, or with fields this build doesn't know. The value
	// is empty; a changing run offers the previous good copy, otherwise a
	// reset.
	Damaged
)

// A NewerError reports a file written by a newer build, which this one
// won't change.
type NewerError struct {
	Path         string
	Found, Known int // the file's format, and the newest this build knows
	// Unreadable: this build can't read it at all, so there's no value.
	Unreadable bool
}

func (e *NewerError) Error() string {
	return fmt.Sprintf("%s was written by a newer version (format %d; this build knows %d)", e.Path, e.Found, e.Known)
}

// A DamagedError reports a file that can't be read.
type DamagedError struct {
	Path string
	Err  error
}

func (e *DamagedError) Error() string { return fmt.Sprintf("%s is damaged: %v", e.Path, e.Err) }

func (e *DamagedError) Unwrap() error { return e.Err }

// maxFileSize is the largest file of relup's own it reads.
const maxFileSize = 64 << 20

// LoadConfig reads config.json. err explains a Damaged file (a
// *DamagedError) or a Newer one (a *NewerError, with the value read as well
// as this build can, unless it's Unreadable: a run that only reads may use
// it, a changing run must stop before it asks anything).
func LoadConfig(d Dirs) (Config, Status, error) {
	return loadFile[Config](d.ConfigFile(), ConfigFormat)
}

// LoadState reads state.json, as LoadConfig reads config.json.
func LoadState(d Dirs) (State, Status, error) {
	return loadFile[State](d.StateFile(), StateFormat)
}

func loadFile[T any](path string, known int) (T, Status, error) {
	v, status, found, err := load[T](path, known)
	if status == Newer {
		err = &NewerError{path, found, known, err != nil}
	}
	return v, status, err
}

// UpdateConfig changes config.json under the lock: it reads the file again,
// applies change and saves the result, so a change never writes back what
// the run read earlier. A file written by a newer build (*NewerError)
// or a damaged one (*DamagedError) isn't changed; an older format is
// upgraded. change returning an error saves nothing.
func (l *Lock) UpdateConfig(d Dirs, change func(*Config) error) error {
	var before, after []followed
	err := update(d.ConfigFile(), ConfigFormat, func(c *Config) error {
		before = followedIn(*c)
		if err := change(c); err != nil {
			return err
		}
		after = followedIn(*c)
		c.Format = ConfigFormat
		return nil
	})
	if err == nil {
		l.Log.logChoices(before, after)
	}
	return err
}

// UpdateState changes state.json under the lock, as UpdateConfig does.
func (l *Lock) UpdateState(d Dirs, change func(*State) error) error {
	return update(d.StateFile(), StateFormat, func(s *State) error {
		if err := change(s); err != nil {
			return err
		}
		s.Format = StateFormat
		return nil
	})
}

// HasPreviousConfig reports whether config.json's previous good copy can be
// restored.
func HasPreviousConfig(d Dirs) bool {
	_, status, _, _ := load[Config](previous(d.ConfigFile()), ConfigFormat)
	return status == Loaded
}

// HasPreviousState reports whether state.json's previous good copy can be
// restored.
func HasPreviousState(d Dirs) bool {
	_, status, _, _ := load[State](previous(d.StateFile()), StateFormat)
	return status == Loaded
}

// RestoreConfig replaces config.json with its previous good copy, keeping
// the replaced file as config.json.damaged.
func (l *Lock) RestoreConfig(d Dirs) error {
	return l.Log.Change("replace", d.ConfigFile()+" with its previous copy", func() error {
		return restore[Config](d.ConfigFile(), ConfigFormat)
	})
}

// RestoreState replaces state.json with its previous good copy, keeping the
// replaced file as state.json.damaged.
func (l *Lock) RestoreState(d Dirs) error {
	return l.Log.Change("replace", d.StateFile()+" with its previous copy", func() error {
		return restore[State](d.StateFile(), StateFormat)
	})
}

// ResetConfig sets config.json aside as config.json.damaged, so relup starts
// again with no choices.
func (l *Lock) ResetConfig(d Dirs) error {
	return l.Log.Change("rename", damagedNote(d.ConfigFile()), func() error { return setAside(d.ConfigFile()) })
}

// ResetState sets state.json aside as state.json.damaged, so relup no
// longer knows what it installed (the files stay).
func (l *Lock) ResetState(d Dirs) error {
	return l.Log.Change("rename", damagedNote(d.StateFile()), func() error { return setAside(d.StateFile()) })
}

// previous returns the path of a file's previous good copy.
func previous(path string) string { return path + ".bak" }

// damaged returns the path a damaged file is kept at.
func damaged(path string) string { return path + ".damaged" }

// load reads the file at path, written in format known or another. found
// is the file's format. A Newer file has an err when this build can't read it.
func load[T any](path string, known int) (v T, status Status, found int, err error) {
	data, err := readFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return v, Missing, 0, nil
	}
	if err != nil {
		return v, Damaged, 0, &DamagedError{path, err}
	}
	var head struct {
		Format int `json:"format"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return v, Damaged, 0, &DamagedError{path, err}
	}
	if head.Format < 1 {
		return v, Damaged, head.Format, &DamagedError{path, errors.New("no format version")}
	}
	if head.Format > known {
		// Fields this build doesn't know are left out: it may only read.
		if err := json.Unmarshal(data, &v); err != nil {
			var zero T
			return zero, Newer, head.Format, err
		}
		return v, Newer, head.Format, nil
	}
	// The same or an older format: every field must be known, so none is
	// dropped by a save.
	if err := json.Unmarshal(data, &v, json.RejectUnknownMembers(true)); err != nil {
		var zero T
		return zero, Damaged, head.Format, &DamagedError{path, err}
	}
	return v, Loaded, head.Format, nil
}

// readFile reads a file of relup's own, refusing one too large to be one.
func readFile(path string) ([]byte, error) {
	f, err := os.Open(path) //nolint:gosec // G304: one of relup's own files
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxFileSize {
		return nil, fmt.Errorf("larger than %d MiB", maxFileSize>>20)
	}
	return data, nil
}

// update reads the file at path, changes it and saves it.
func update[T any](path string, known int, change func(*T) error) error {
	v, status, found, err := load[T](path, known)
	switch status {
	case Newer:
		return &NewerError{path, found, known, err != nil}
	case Damaged:
		return err
	}
	if err := change(&v); err != nil {
		return err
	}
	data, err := json.Marshal(v, jsontext.WithIndent("  "))
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := MkdirPrivate(filepath.Dir(path)); err != nil {
		return err
	}
	// The file as it was, which load just read whole and understood,
	// becomes the previous good copy.
	if status == Loaded {
		old, err := readFile(path)
		if err != nil {
			return fmt.Errorf("keeping the previous copy of %s: %w", path, err)
		}
		if err := WriteFile(previous(path), old); err != nil {
			return err
		}
	}
	return WriteFile(path, append(data, '\n'))
}

// restore replaces the file at path with its previous good copy, keeping
// the file it replaces.
func restore[T any](path string, known int) error {
	if _, status, _, err := load[T](previous(path), known); status != Loaded {
		if err == nil {
			err = errors.New("there is none")
		}
		return fmt.Errorf("restoring the previous copy of %s: %w", path, err)
	}
	data, err := readFile(previous(path))
	if err != nil {
		return fmt.Errorf("restoring the previous copy of %s: %w", path, err)
	}
	if err := setAside(path); err != nil {
		return err
	}
	return WriteFile(path, data)
}

// setAside renames the file at path to its damaged name, if it exists.
func setAside(path string) error {
	if err := os.Rename(path, damaged(path)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("keeping %s aside: %w", path, err)
	}
	return syncDir(filepath.Dir(path))
}
