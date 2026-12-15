package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Modes of the files and folders relup creates (GO-PLAN.md, 2b).
const (
	dirMode  = 0o700
	fileMode = 0o600
)

// MkdirPrivate creates dir and any missing parents, readable only by the
// user (0700). Folders that exist already are left as they are.
func MkdirPrivate(dir string) error {
	// G703: relup's folders come from the user's own XDG variables.
	if err := os.MkdirAll(dir, dirMode); err != nil { //nolint:gosec // G703: see above
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	return nil
}

// WriteFile writes data to the file at path so that a crash or power cut at
// any moment leaves either the old file or the new one, whole (GO-PLAN.md,
// 2a): a temporary file in the same folder, synced, renamed over path, then
// the folder synced so the rename itself is on disk. The file is readable
// only by the user (0600). The folder must exist.
func WriteFile(path string, data []byte) (err error) {
	dir, base := filepath.Split(path)
	if dir == "" {
		dir = "."
	}
	f, err := os.CreateTemp(dir, "."+base+".tmp-*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	defer func() {
		if err != nil {
			_ = f.Close()           // an error from writing comes first
			_ = os.Remove(f.Name()) // so nothing is left behind
		}
	}()
	// CreateTemp makes the file 0600 already; Chmod states it, whatever the
	// umask.
	if err := f.Chmod(fileMode); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := syncDir(dir); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}

// syncDir syncs the folder dir, so that renames and removals in it are on
// disk.
func syncDir(dir string) error {
	d, err := os.Open(dir) //nolint:gosec // G304: one of relup's own folders, not outside input
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}
