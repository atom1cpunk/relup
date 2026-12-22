package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atom1cpunk/relup/internal/store"
)

func (w *installWorld) uninstall(ctx context.Context) error {
	w.t.Helper()
	in, err := NewInstaller(w.lock, w.dirs, w.sys, w.ui, "amd64", day(0))
	if err != nil {
		w.t.Fatal(err)
	}
	in.proc = w.proc
	defer func() { _ = in.Close() }()
	return in.Uninstall(ctx, w.p, w.state())
}

// TestUninstallFolder checks uninstalling a program that has its folder,
// started by a link or a script.
func TestUninstallFolder(t *testing.T) {
	apps := map[string][]byte{
		"a link":   folderApp(t, "1.0"),
		"a script": tarball(t, "app/app", "#!/bin/sh\necho hello\n", "app/data", "data"),
	}
	for name, app := range apps {
		setup := func(t *testing.T) (w *installWorld, command string) {
			w = newInstallWorld(t, map[string][]byte{"app-1.0.tar": app})
			command, err := w.install(t.Context(), "1.0")
			if err != nil {
				t.Fatal(err)
			}
			w.ui.said = nil
			return w, command
		}
		tracked := func(w *installWorld) bool {
			c, _, err := store.LoadConfig(w.dirs)
			if err != nil {
				t.Fatal(err)
			}
			return len(c.Programs) > 0 && w.state().Name != ""
		}
		t.Run(name, func(t *testing.T) {
			w, command := setup(t)
			if err := w.uninstall(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(command); !os.IsNotExist(err) || len(w.apps()) != 0 || tracked(w) || len(w.ui.said) != 0 {
				t.Errorf("the command: %v, folders %v, tracked %v, said %q; want all gone", err, w.apps(), tracked(w), w.ui.said)
			}
		})
		t.Run(name+", replaced by the user's own", func(t *testing.T) {
			w, command := setup(t)
			if err := os.Remove(command); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(command, []byte("mine"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := w.uninstall(t.Context()); err != nil {
				t.Fatal(err)
			}
			if w.command() != "mine" || len(w.apps()) != 0 || tracked(w) || !strings.Contains(strings.Join(w.ui.said, "\n"), "stays") {
				t.Errorf("the command is %q, folders %v, said %q; want the user's file left, and said", w.command(), w.apps(), w.ui.said)
			}
		})
		t.Run(name+", replaced by the user's own link", func(t *testing.T) {
			w, command := setup(t)
			if err := errors.Join(os.Remove(command), os.Symlink("/usr/bin/true", command)); err != nil {
				t.Fatal(err)
			}
			if err := w.uninstall(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.Readlink(command); got != "/usr/bin/true" || len(w.apps()) != 0 {
				t.Errorf("the user's link is %q, folders %v; want only the link left", got, w.apps())
			}
		})
		t.Run(name+", with a file added", func(t *testing.T) {
			w, _ := setup(t)
			mine := filepath.Join(w.state().Folder.Path, "app", "mine")
			if err := os.WriteFile(mine, []byte("m"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := w.uninstall(t.Context()); err != nil {
				t.Fatal(err)
			}
			if left, _ := os.ReadDir(filepath.Dir(mine)); len(left) != 1 || tracked(w) || !strings.Contains(strings.Join(w.ui.said, "\n"), "app-1.0") {
				t.Errorf("left %v, said %q; want only the user's file, and where", left, w.ui.said)
			}
		})
		t.Run(name+", running", func(t *testing.T) {
			w, command := setup(t)
			running := filepath.Join(w.proc, "7")
			if err := errors.Join(os.Mkdir(running, 0o700), os.Symlink(filepath.Join(w.state().Folder.Path, "app", "app"), filepath.Join(running, "exe"))); err != nil {
				t.Fatal(err)
			}
			err := w.uninstall(t.Context())
			if _, statErr := os.Stat(command); !errors.Is(err, ErrRunning) || statErr != nil || !tracked(w) {
				t.Errorf("uninstall = %v, the command: %v, tracked %v; want it refused and everything left", err, statErr, tracked(w))
			}
		})
	}
}

// TestUninstallLinked checks that a single file replaced by the user's link
// stays.
func TestUninstallLinked(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{"app-1.0-linux-amd64": []byte(elfProgram("one"))})
	command, err := w.install(t.Context(), "1.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Remove(command), os.Symlink("/usr/bin/true", command)); err != nil {
		t.Fatal(err)
	}
	if err := w.uninstall(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.Readlink(command); got != "/usr/bin/true" {
		t.Errorf("the user's link is %q, want it left", got)
	}
}

// TestUninstallStopped checks that a stop before it begins removes nothing.
func TestUninstallStopped(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{"app-1.0-linux-amd64": []byte(elfProgram("one"))})
	command, err := w.install(t.Context(), "1.0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err = w.uninstall(ctx)
	if _, statErr := os.Stat(command); !errors.Is(err, context.Canceled) || statErr != nil || w.state().Name == "" {
		t.Errorf("uninstall = %v, the command: %v; want nothing removed", err, statErr)
	}
}
