// Package store holds relup's own files: its folders, safe writes, the lock
// and the run's temp folder (GO-PLAN.md §3.1).
package store

import (
	"errors"
	"path/filepath"
)

// Dirs are the folders relup keeps its files in, from the XDG Base
// Directory specification.
type Dirs struct {
	Config string // $XDG_CONFIG_HOME/<name>: config.json
	State  string // $XDG_STATE_HOME/<name>: state.json, the lock, the log
	Cache  string // $XDG_CACHE_HOME/<name>: GitHub answers, the runs' temp folders
	Data   string // $XDG_DATA_HOME/<name>: programs that need their folder
	Bin    string // ~/.local/bin, which has no variable: the commands
	// DataHome is $XDG_DATA_HOME itself, not a folder of relup's own: menu
	// entries go where desktops look for them.
	DataHome string
}

// XDGDirs returns the folders for the program called name. getenv looks up
// an environment variable (os.Getenv) and home is the user's home folder.
// A variable that is unset, empty or a relative path is ignored, as the
// specification says, and its default under home is used.
func XDGDirs(getenv func(string) string, home, name string) (Dirs, error) {
	if !filepath.IsAbs(home) {
		return Dirs{}, errors.New("no home folder (HOME is unset or not an absolute path)")
	}
	base := func(variable string, def ...string) string {
		if v := getenv(variable); filepath.IsAbs(v) {
			return filepath.Clean(v)
		}
		return filepath.Join(append([]string{home}, def...)...)
	}
	return Dirs{
		Config:   filepath.Join(base("XDG_CONFIG_HOME", ".config"), name),
		State:    filepath.Join(base("XDG_STATE_HOME", ".local", "state"), name),
		Cache:    filepath.Join(base("XDG_CACHE_HOME", ".cache"), name),
		Data:     filepath.Join(base("XDG_DATA_HOME", ".local", "share"), name),
		Bin:      filepath.Join(home, ".local", "bin"),
		DataHome: base("XDG_DATA_HOME", ".local", "share"),
	}, nil
}

// ConfigFile returns config.json's path: the user's choices.
func (d Dirs) ConfigFile() string { return filepath.Join(d.Config, "config.json") }

// StateFile returns state.json's path: what relup did.
func (d Dirs) StateFile() string { return filepath.Join(d.State, "state.json") }

// TokenFile returns the GitHub token's path.
func (d Dirs) TokenFile() string { return filepath.Join(d.Config, "token") }

// GitHubCache returns the folder of saved GitHub answers.
func (d Dirs) GitHubCache() string { return filepath.Join(d.Cache, "github") }

// LogFile returns the log's path.
func (d Dirs) LogFile() string { return filepath.Join(d.State, filepath.Base(d.State)+".log") }

// LockFile returns the lock's path.
func (d Dirs) LockFile() string { return filepath.Join(d.State, "lock") }

// Apps returns the folder of programs that need theirs.
func (d Dirs) Apps() string { return filepath.Join(d.Data, "apps") }

// UnpackRoot returns the folder that holds the runs' folders for unpacking:
// on the same disk as Apps, so an unpacked program is moved there in one
// step.
func (d Dirs) UnpackRoot() string { return filepath.Join(d.Data, "tmp") }

// TempRoot returns the folder that holds the runs' temp folders.
func (d Dirs) TempRoot() string { return filepath.Join(d.Cache, "tmp") }
