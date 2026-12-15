package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestNewTempDir(t *testing.T) {
	root := filepath.Join(t.TempDir(), "cache", "relup", "tmp")
	l, err := AcquireLock(t.Context(), filepath.Join(t.TempDir(), "lock"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Release() }()

	dir, remove, err := l.NewTempDir(root)
	if err != nil {
		t.Fatalf("NewTempDir() returned error %v", err)
	}
	if filepath.Dir(dir) != root {
		t.Errorf("NewTempDir() = %q, want a folder in %q", dir, root)
	}
	for _, d := range []string{root, dir} {
		if got, want := mode(t, d), os.FileMode(0o700); got != want {
			t.Errorf("%s has mode %v, want %v", d, got, want)
		}
	}
	// A download in it, in a read-only folder as an unpacked archive may
	// leave it.
	unpacked := filepath.Join(dir, "unpacked", "bin")
	if err := os.MkdirAll(unpacked, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unpacked, "app"), []byte("x"), 0o500); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{unpacked, filepath.Dir(unpacked)} {
		if err := os.Chmod(d, 0o500); err != nil {
			t.Fatal(err)
		}
	}
	if err := remove(); err != nil {
		t.Errorf("remove() returned error %v", err)
	}
	if got := list(t, root); len(got) != 0 {
		t.Errorf("after remove() %s holds %q, want nothing", root, got)
	}
}

// TestNewTempDirCleansLeftovers checks that a new temp folder removes what
// crashed runs left, including read-only folders, without following links
// out of the folder.
func TestNewTempDirCleansLeftovers(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	outsideMode := mode(t, outside)
	keep := filepath.Join(outside, "keep")
	if err := os.WriteFile(keep, []byte("not relup's"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Leftovers: a run's folder with a read-only folder and a file in it, a
	// folder with no permissions at all, a stray file, and links out.
	old := filepath.Join(root, "run-123", "unpacked")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(old, "file"), []byte("x"), 0o400); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(old, 0o500); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(root, "run-456")
	if err := os.MkdirAll(filepath.Join(locked, "inner"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "stray"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "link-to-folder")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(keep, filepath.Join(root, "link-to-file")); err != nil {
		t.Fatal(err)
	}

	l, err := AcquireLock(t.Context(), filepath.Join(t.TempDir(), "lock"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Release() }()
	dir, remove, err := l.NewTempDir(root)
	if err != nil {
		t.Fatalf("NewTempDir() returned error %v", err)
	}
	defer func() { _ = remove() }()

	if diff := cmp.Diff([]string{filepath.Base(dir)}, list(t, root)); diff != "" {
		t.Errorf("after NewTempDir() the root differs (-want +got):\n%s", diff)
	}
	if got, err := os.ReadFile(keep); err != nil || string(got) != "not relup's" {
		t.Errorf("a file outside, linked from a leftover, is now %q, %v", got, err)
	}
	if got := mode(t, outside); got != outsideMode {
		t.Errorf("a folder outside, linked from a leftover, has mode %v, want %v (unchanged)", got, outsideMode)
	}
}

func TestRemoveAllMissing(t *testing.T) {
	if err := removeAll(filepath.Join(t.TempDir(), "missing")); err != nil {
		t.Errorf("removeAll() of a missing path returned error %v", err)
	}
}

func TestRemoveAllFails(t *testing.T) {
	// A folder whose parent can't be written: the user can't remove it.
	parent := t.TempDir()
	dir := filepath.Join(parent, "dir")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chmod(parent, 0o700) }()
	if err := removeAll(dir); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Errorf("removeAll() in a read-only folder = %v, want a permission error", err)
	}
}
