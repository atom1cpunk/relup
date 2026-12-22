package store

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Format versions of relup's files (GO-PLAN.md, 2a). Each goes up whenever
// a field is added, renamed or changes meaning, during development too:
// Go's JSON reader would otherwise let an older build drop fields it
// doesn't know.
const (
	ConfigFormat = 4
	StateFormat  = 2
)

// Config is config.json: the user's choices (2b).
type Config struct {
	Format   int       `json:"format"`
	Programs []Program `json:"programs"`
}

// A Program is one program relup follows, with the user's choices.
type Program struct {
	Name   string `json:"name"`    // the short name commands use: "localsend"
	RepoID int64  `json:"repo_id"` // GitHub's ID: renames and transfers keep it (4a)
	Owner  string `json:"owner"`   // the repository's last known owner and name
	Repo   string `json:"repo"`
	// Product is the chosen product's tag prefix, "" for plain version
	// tags (4c); Prefixes are the repository's prefixes when it was chosen,
	// so a renamed one is noticed (4c.6).
	Product  string   `json:"product"`
	Prefixes []string `json:"prefixes"`
	// Prereleases: follow pre-releases (5a.2).
	Prereleases bool `json:"prereleases"`
	// SingleFile: a single file even when releases have a package (4d.5).
	SingleFile bool `json:"single_file"`
	// FilePattern is the chosen file's name with the version left
	// variable (4d.6).
	FilePattern string `json:"file_pattern"`
	// TrustedKey is the fingerprint of the primary key the user trusted
	// for the program's signatures, in upper-case hex; "" for none (6b.4).
	// Its public key, kept current, is in state.json.
	TrustedKey string `json:"trusted_key"`
	// KeyOwner is the trusted key's owner as shown when the user trusted
	// it, one whose email keys.openpgp.org confirmed if there was one:
	// "signed by …" keeps naming it.
	KeyOwner string `json:"key_owner"`
	// KeyFrom is where the trusted key first came from: "keyserver",
	// "link" or "release"; the refresh asks it again (6b.10).
	KeyFrom string `json:"key_from"`
	// KeyLink is the link the user gave for the program's key, used only
	// for that key: first use and each refresh (15.9); "" for none.
	KeyLink string `json:"key_link"`
	// DeclinedKeys are the fingerprints of the keys the user declined to
	// trust, in upper-case hex: the question returns only for another key
	// (6b.3). Two keys sign during a key change, so each may be declined.
	DeclinedKeys []string `json:"declined_keys"`
}

// State is state.json: what relup did (2b).
type State struct {
	Format   int            `json:"format"`
	Programs []ProgramState `json:"programs"`
}

// A ProgramState is what relup keeps about one program, by its name.
type ProgramState struct {
	Name string `json:"name"`
	// Key is the trusted key's public packets, refreshed and merged
	// (6b.4, 6b.10); empty while no key is trusted. Saved at once when a
	// refresh brings something new, whatever comes of the install.
	Key []byte `json:"key"`
}

// Program returns the state of the program called name, adding an empty
// one if there's none yet.
func (s *State) Program(name string) *ProgramState {
	for i := range s.Programs {
		if s.Programs[i].Name == name {
			return &s.Programs[i]
		}
	}
	s.Programs = append(s.Programs, ProgramState{Name: name})
	return &s.Programs[len(s.Programs)-1]
}

// Status says how a file was found.
type Status int

const (
	// Loaded: read and understood.
	Loaded Status = iota
	// Missing: no file yet; the value is empty.
	Missing
	// Newer: written by a newer build, read as well as this build can: only
	// read-only commands may use it, and nothing may save it (2a).
	Newer
	// Damaged: unreadable, or with fields this build doesn't know. The value
	// is empty; a changing run offers the previous good copy, otherwise a
	// reset (2a).
	Damaged
)

// A NewerError reports a file written by a newer build, which this one
// won't change.
type NewerError struct {
	Path         string
	Found, Known int // the file's format, and the newest this build knows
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
// as this build can: a run that only reads may use it, a changing run must
// stop before it asks anything; 2a).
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
		err = &NewerError{path, found, known}
	}
	return v, status, err
}

// UpdateConfig changes config.json under the lock: it reads the file again,
// applies change and saves the result, so a change never writes back what
// the run read earlier (2b). A file written by a newer build (*NewerError)
// or a damaged one (*DamagedError) isn't changed; an older format is
// upgraded. change returning an error saves nothing.
func (l *Lock) UpdateConfig(d Dirs, change func(*Config) error) error {
	return update(d.ConfigFile(), ConfigFormat, func(c *Config) error {
		if err := change(c); err != nil {
			return err
		}
		c.Format = ConfigFormat
		return nil
	})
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
	return restore[Config](d.ConfigFile(), ConfigFormat)
}

// RestoreState replaces state.json with its previous good copy, keeping the
// replaced file as state.json.damaged.
func (l *Lock) RestoreState(d Dirs) error {
	return restore[State](d.StateFile(), StateFormat)
}

// ResetConfig sets config.json aside as config.json.damaged, so relup starts
// again with no choices.
func (l *Lock) ResetConfig(d Dirs) error { return setAside(d.ConfigFile()) }

// ResetState sets state.json aside as state.json.damaged, so relup no
// longer knows what it installed (the files stay).
func (l *Lock) ResetState(d Dirs) error { return setAside(d.StateFile()) }

// previous returns the path of a file's previous good copy.
func previous(path string) string { return path + ".bak" }

// damaged returns the path a damaged file is kept at.
func damaged(path string) string { return path + ".damaged" }

// load reads the file at path, written in format known or another. found
// is the file's format.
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
			return zero, Damaged, head.Format, &DamagedError{path, err}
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
		return &NewerError{path, found, known}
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
