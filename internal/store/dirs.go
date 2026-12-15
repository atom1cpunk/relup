// Package store holds relup's own files: its folders, safe writes, the lock
// and the run's temp folder (GO-PLAN.md §5; the rules in 2b and 15.10).
package store

import (
	"errors"
	"path/filepath"
)

// Dirs are the folders relup keeps its files in, from the XDG Base
// Directory specification (GO-PLAN.md, 2b).
type Dirs struct {
	Config string // $XDG_CONFIG_HOME/<name>: config.json
	State  string // $XDG_STATE_HOME/<name>: state.json, the lock, history, logs
	Cache  string // $XDG_CACHE_HOME/<name>: GitHub answers, the runs' temp folders
	// DataHome is $XDG_DATA_HOME itself, not a folder of relup's own: menu
	// entries and icons go where desktops look for them.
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
		DataHome: base("XDG_DATA_HOME", ".local", "share"),
	}, nil
}

// ConfigFile returns config.json's path: the user's choices (2b).
func (d Dirs) ConfigFile() string { return filepath.Join(d.Config, "config.json") }

// StateFile returns state.json's path: what relup did (2b).
func (d Dirs) StateFile() string { return filepath.Join(d.State, "state.json") }

// TokenFile returns the GitHub token's path (3a).
func (d Dirs) TokenFile() string { return filepath.Join(d.Config, "token") }

// GitHubCache returns the folder of saved GitHub answers (3b).
func (d Dirs) GitHubCache() string { return filepath.Join(d.Cache, "github") }

// LockFile returns the lock's path.
func (d Dirs) LockFile() string { return filepath.Join(d.State, "lock") }

// TempRoot returns the folder that holds the runs' temp folders (15.10).
func (d Dirs) TempRoot() string { return filepath.Join(d.Cache, "tmp") }
