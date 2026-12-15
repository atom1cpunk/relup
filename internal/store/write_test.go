package store

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// list returns the names in dir.
func list(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// mode returns the permission bits of path.
func mode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode().Perm()
}

func TestWriteFile(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)

	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	for _, data := range []string{"first", "second, longer than the first", "3"} {
		if err := WriteFile(path, []byte(data)); err != nil {
			t.Fatalf("WriteFile(%q) returned error %v", data, err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != data {
			t.Errorf("after WriteFile(%q) the file holds %q", data, got)
		}
		if got, want := mode(t, path), os.FileMode(0o600); got != want {
			t.Errorf("after WriteFile(%q) the file's mode is %v, want %v", data, got, want)
		}
		if diff := cmp.Diff([]string{"config.json"}, list(t, dir)); diff != "" {
			t.Errorf("after WriteFile(%q) the folder differs (-want +got):\n%s", data, diff)
		}
	}
}

// TestWriteFileReplacesMode checks that a file made readable by others gets
// 0600 back with the next write.
func TestWriteFileReplacesMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, []byte("new")); err != nil {
		t.Fatal(err)
	}
	if got, want := mode(t, path), os.FileMode(0o600); got != want {
		t.Errorf("WriteFile() over a 0644 file left mode %v, want %v", got, want)
	}
}

// TestWriteFileFails checks that a failed write leaves the old contents and
// no temporary file.
func TestWriteFileFails(t *testing.T) {
	dir := t.TempDir()
	// The rename fails: the path is a folder with something in it.
	path := filepath.Join(dir, "config.json")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "keep"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(path, []byte("new")); err == nil {
		t.Fatal("WriteFile() over a folder succeeded, want an error")
	}
	if diff := cmp.Diff([]string{"config.json"}, list(t, dir)); diff != "" {
		t.Errorf("after a failed WriteFile() the folder differs (-want +got):\n%s", diff)
	}
	if got, err := os.ReadFile(filepath.Join(path, "keep")); err != nil || string(got) != "old" {
		t.Errorf("after a failed WriteFile() the old contents are %q, %v; want %q", got, err, "old")
	}
}

func TestWriteFileNoFolder(t *testing.T) {
	if err := WriteFile(filepath.Join(t.TempDir(), "missing", "config.json"), []byte("x")); err == nil {
		t.Error("WriteFile() into a missing folder succeeded, want an error")
	}
}

func TestMkdirPrivate(t *testing.T) {
	old := syscall.Umask(0)
	defer syscall.Umask(old)

	root := t.TempDir()
	existing := filepath.Join(root, "existing")
	if err := os.Mkdir(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(existing, "relup", "tmp")
	if err := MkdirPrivate(dir); err != nil {
		t.Fatalf("MkdirPrivate() returned error %v", err)
	}
	for path, want := range map[string]os.FileMode{
		filepath.Join(existing, "relup"): 0o700,
		dir:                              0o700,
		existing:                         0o755, // existing folders aren't changed
	} {
		if got := mode(t, path); got != want {
			t.Errorf("after MkdirPrivate() %s has mode %v, want %v", path, got, want)
		}
	}
}
