package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// NewTempDir creates the run's private temp folder (GO-PLAN.md, 15.10) in
// root, which it creates if needed, after removing everything earlier runs
// left there. Only a run holding the lock creates temp folders (only changing
// runs download, and they hold the lock from their first download), so
// anything there now is from a run that crashed.
//
// The caller removes the folder with remove, on every way out (a deferred
// call: an error, Ctrl-C, success), before it releases the lock.
func (l *Lock) NewTempDir(root string) (dir string, remove func() error, err error) {
	if err := MkdirPrivate(root); err != nil {
		return "", nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return "", nil, fmt.Errorf("cleaning %s: %w", root, err)
	}
	var errs []error
	for _, e := range entries {
		errs = append(errs, removeAll(filepath.Join(root, e.Name())))
	}
	if err := errors.Join(errs...); err != nil {
		return "", nil, fmt.Errorf("cleaning %s: %w", root, err)
	}
	dir, err = os.MkdirTemp(root, "run-") // 0700
	if err != nil {
		return "", nil, fmt.Errorf("creating the temp folder: %w", err)
	}
	return dir, func() error { return removeAll(dir) }, nil
}

// removeAll removes path and everything in it, as os.RemoveAll does; it
// follows no symbolic links. Folders whose permissions forbid removing their
// contents (an unpacked archive's read-only folders) are made the user's
// first.
func removeAll(path string) error {
	if err := os.RemoveAll(path); err == nil {
		return nil
	}
	makeRemovable(path)
	if err := os.RemoveAll(path); err != nil {
		return fmt.Errorf("removing %s: %w", path, err)
	}
	return nil
}

// makeRemovable gives the user full access to the folder dir and every
// folder in it, so their contents can be removed. Symbolic links aren't
// followed: only real folders are changed.
func makeRemovable(dir string) {
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() {
		return
	}
	if err := os.Chmod(dir, dirMode); err != nil {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() { // from Lstat: a link to a folder isn't one
			makeRemovable(filepath.Join(dir, e.Name()))
		}
	}
}
