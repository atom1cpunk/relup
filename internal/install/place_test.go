package install

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/store"
)

func write(t *testing.T, path, body string, mode fs.FileMode) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
	return path
}

func places(t *testing.T) Places {
	home := t.TempDir()
	return Places{Bin: filepath.Join(home, "bin"), Apps: filepath.Join(home, "apps")}
}

func TestPlaceFile(t *testing.T) {
	p := places(t)
	for _, body := range []string{"one", "two"} { // new, then replaced
		command, err := p.PlaceFile(write(t, filepath.Join(t.TempDir(), "download"), body, 0o600), "app")
		if err != nil || command != filepath.Join(p.Bin, "app") {
			t.Fatalf("PlaceFile(%s) = %q, %v", body, command, err)
		}
		if diff := cmp.Diff(map[string]string{"app": "-rwxr-xr-x " + body}, tree(t, p.Bin)); diff != "" {
			t.Errorf("PlaceFile(%s) left (-want +got):\n%s", body, diff)
		}
	}
}

// TestPlaceFileOverLink checks that a command that is a link is replaced,
// not the file it leads to.
func TestPlaceFileOverLink(t *testing.T) {
	p := places(t)
	target := write(t, filepath.Join(t.TempDir(), "mine"), "mine", 0o755)
	if _, err := p.LinkCommand(target, "app"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.PlaceFile(write(t, filepath.Join(t.TempDir(), "download"), "new", 0o600), "app"); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(target); string(got) != "mine" {
		t.Errorf("the file the link led to = %q, %v; want it untouched", got, err)
	}
}

func TestPlaceFileFails(t *testing.T) {
	p := places(t)
	write(t, filepath.Join(p.Bin, "app", "inside"), "x", 0o600) // a folder has the name
	if _, err := p.PlaceFile(write(t, filepath.Join(t.TempDir(), "download"), "new", 0o600), "app"); err == nil {
		t.Error("PlaceFile() over a folder = nil error")
	}
	if diff := cmp.Diff(map[string]string{"app": "folder", "app/inside": "-rw------- x"}, tree(t, p.Bin)); diff != "" {
		t.Errorf("a failed PlaceFile() left (-want +got):\n%s", diff)
	}
}

// unpacked makes a folder as Unpack leaves it.
func unpacked(t *testing.T, p Places) string {
	t.Helper()
	dir := filepath.Join(filepath.Dir(p.Apps), "unpacked")
	write(t, filepath.Join(dir, "zen", "zen"), "program", 0o644) // no mode, as from Windows
	write(t, filepath.Join(dir, "zen", "lib", "data"), "data", 0o644)
	if err := os.Symlink("lib/data", filepath.Join(dir, "zen", "link")); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestPlaceFolder(t *testing.T) {
	p := places(t)
	for _, want := range []string{"zen-1.27b", "zen-1.27b-2"} {
		f, err := p.PlaceFolder(unpacked(t, p), "zen/zen", "zen", "1.27b")
		folder := f.Path
		if err != nil || folder != filepath.Join(p.Apps, want) || len(f.Files) != 3 {
			t.Fatalf("PlaceFolder() = %v, %v; want %s and three files", f, err, want)
		}
		command, err := p.LinkCommand(filepath.Join(folder, "zen", "zen"), "zen")
		if err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(command)
		if err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("the command leads to %v, %v; want a program that can be run", info, err)
		}
		if diff := cmp.Diff(map[string]string{"zen": "-> " + filepath.Join(folder, "zen", "zen")}, tree(t, p.Bin)); diff != "" {
			t.Errorf("the commands (-want +got):\n%s", diff)
		}
	}
}

func TestRemoveFolder(t *testing.T) {
	tests := []struct {
		name   string
		change func(t *testing.T, folder string)
		want   map[string]string // what's left in Apps
	}{
		{"as installed", func(*testing.T, string) {}, map[string]string{}},
		{"a file added", func(t *testing.T, f string) { write(t, filepath.Join(f, "zen", "lib", "mine"), "m", 0o600) },
			map[string]string{"zen-1": "folder", "zen-1/zen": "folder", "zen-1/zen/lib": "folder", "zen-1/zen/lib/mine": "-rw------- m"}},
		{"a file changed, its size the same", func(t *testing.T, f string) { write(t, filepath.Join(f, "zen", "lib", "data"), "DATA", 0o644) },
			map[string]string{"zen-1": "folder", "zen-1/zen": "folder", "zen-1/zen/lib": "folder", "zen-1/zen/lib/data": "-rw-r--r-- DATA"}},
		{"an empty file added", func(t *testing.T, f string) { write(t, filepath.Join(f, "zen", ".parentlock"), "", 0o600) }, map[string]string{}},
		{"the program updated itself", func(t *testing.T, f string) {
			write(t, filepath.Join(f, "zen", "zen"), "newer program", 0o755)
			write(t, filepath.Join(f, "zen", "lib", "data"), "newer data", 0o644)
			write(t, filepath.Join(f, "zen", "mine"), "m", 0o600)
		}, map[string]string{"zen-1": "folder", "zen-1/zen": "folder", "zen-1/zen/mine": "-rw------- m"}},
		{"a file gone", func(t *testing.T, f string) {
			if err := os.Remove(filepath.Join(f, "zen", "zen")); err != nil {
				t.Fatal(err)
			}
		}, map[string]string{}},
		{"all gone", func(t *testing.T, f string) {
			if err := os.RemoveAll(f); err != nil {
				t.Fatal(err)
			}
		}, map[string]string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := places(t)
			folder, err := p.PlaceFolder(unpacked(t, p), "zen/zen", "zen", "1")
			if err != nil {
				t.Fatal(err)
			}
			tt.change(t, folder.Path)
			left, err := p.RemoveFolder(folder)
			if err != nil || left != (len(tt.want) > 0) {
				t.Errorf("RemoveFolder() = %v, %v; want %v", left, err, len(tt.want) > 0)
			}
			if diff := cmp.Diff(tt.want, tree(t, p.Apps)); diff != "" {
				t.Errorf("RemoveFolder() left (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRemoveFolderElsewhere checks that only folders of relup's own are
// removed, whatever the record says.
func TestRemoveFolderElsewhere(t *testing.T) {
	p := places(t)
	mine := t.TempDir()
	for _, folder := range []string{mine, p.Apps, filepath.Join(p.Apps, "..", "x"), ""} {
		if _, err := p.RemoveFolder(store.Folder{Path: folder}); err == nil {
			t.Errorf("RemoveFolder(%q) = nil error, want it refused", folder)
		}
	}
	if _, err := os.Stat(mine); err != nil {
		t.Error(err)
	}
}

func TestRunning(t *testing.T) {
	proc := t.TempDir()
	write(t, filepath.Join(proc, "1", "stat"), "", 0o600) // another user's: no exe to read
	write(t, filepath.Join(proc, "20", "stat"), "", 0o600)
	if err := os.Symlink("/apps/zen-1.27b/zen/zen (deleted)", filepath.Join(proc, "20", "exe")); err != nil {
		t.Fatal(err)
	}
	for folder, want := range map[string]bool{"/apps/zen-1.27b": true, "/apps/zen-1.27": false, "/apps/other": false} {
		if got := Running(proc, folder); got != want {
			t.Errorf("Running(%s) = %v, want %v", folder, got, want)
		}
	}
}

// TestRunningThroughLink checks a folder that is reached through a link.
func TestRunningThroughLink(t *testing.T) {
	disk, home, proc := t.TempDir(), t.TempDir(), t.TempDir()
	share := filepath.Join(home, "share")
	if err := os.Symlink(disk, share); err != nil {
		t.Fatal(err)
	}
	exe := write(t, filepath.Join(share, "relup", "apps", "zen-1", "zen"), "x", 0o755)
	real, err := filepath.EvalSymlinks(exe) // what the kernel shows
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(proc, "7"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(proc, "7", "exe")); err != nil {
		t.Fatal(err)
	}
	if !Running(proc, filepath.Join(share, "relup", "apps", "zen-1")) {
		t.Error("Running() = false for a running program whose folder is reached through a link, want true")
	}
}

// TestPlaceStarter starts a script that looks for its program next to
// itself, from a folder with a quote in its name.
func TestPlaceStarter(t *testing.T) {
	p := places(t)
	folder := filepath.Join(p.Apps, "it's $x")
	target := write(t, filepath.Join(folder, "app"), "#!/bin/sh\nexec \"$(dirname \"$0\")/app-bin\" \"$@\"\n", 0o755)
	write(t, filepath.Join(folder, "app-bin"), "#!/bin/sh\nprintf '%s,' \"$@\"\n", 0o755)
	command, err := p.PlaceStarter(target, "app")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), command, "one two", "3").CombinedOutput()
	if err != nil || string(out) != "one two,3," {
		t.Errorf("the command = %q, %v; want the program started with both arguments", out, err)
	}
}
