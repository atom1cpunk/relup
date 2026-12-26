package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoveInstalled(t *testing.T) {
	for _, tt := range []struct {
		name, stdin  string
		person, yes  bool
		deleted      bool // the user deleted the program first
		wantCode     int
		wantTracked  bool
		wantProgram  bool
		wantInStderr string
	}{
		{"uninstall", "1\n", true, false, false, exitOK, false, false, "Uninstalled zen."},
		{"stop tracking", "2\n", true, false, false, exitOK, false, true, "The program is still at "},
		{"Enter", "\n", true, false, false, exitOK, true, true, "Cancelled."},
		{"a script with --yes", "", false, true, false, exitOK, false, false, "Uninstalled zen."},
		{"a script", "", false, false, false, exitSkipped, true, true, "or --yes"},
		{"deleted by hand", "1\n", true, false, true, exitOK, false, false, "Uninstalled zen."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := installWorld(t)
			w.addRelease(30, "desktop", "zen-x86_64.AppImage", elfHeader(true))
			w.mustAdd("desktop") // with a menu entry
			w.mustAdd("tool")
			settings := w.put(filepath.Join(w.home, ".config", "zen", "settings"), "mine")
			command := filepath.Join(w.dirs().Bin, "zen")
			if tt.deleted {
				if err := os.Remove(command); err != nil {
					t.Fatal(err)
				}
			}
			w.person, w.stdin = tt.person, tt.stdin
			args := []string{"remove", "zen"}
			if tt.yes {
				args = append(args, "--yes")
			}
			code, _, stderr := w.run(args...)
			if code != tt.wantCode || !strings.Contains(stderr, tt.wantInStderr) {
				t.Errorf("remove = %d, %q; want %d, %q", code, stderr, tt.wantCode, tt.wantInStderr)
			}
			for _, path := range []string{command, filepath.Join(w.dirs().DataHome, "applications", "relup-zen.desktop")} {
				if _, err := os.Lstat(path); (err == nil) != tt.wantProgram {
					t.Errorf("%s: %v, want it there: %v", path, err, tt.wantProgram)
				}
			}
			tracked := false
			for _, p := range w.config().Programs {
				tracked = tracked || p.Name == "zen"
			}
			_, st := w.installed("zen")
			if tracked != tt.wantTracked || (st.Name != "") != tt.wantTracked {
				t.Errorf("tracked %v, recorded %+v; want %v", tracked, st, tt.wantTracked)
			}
			if _, err := os.Stat(settings); err != nil {
				t.Errorf("the settings: %v", err)
			}
			if body, st := w.installed("tool"); body != script2 || st.Version != "2.0" {
				t.Errorf("the other program is %q, recorded %+v; want it left alone", body, st)
			}
		})
	}
}

func TestRemovePackage(t *testing.T) {
	for _, tt := range []struct {
		name, dnf, stdin string
		person, yes      bool
		wantCode         int
		wantGone         bool
		wantInStderr     string
	}{
		{"uninstall", "install", "1\n", true, false, exitOK, true, "Uninstalled send."},
		{"no to dnf", "refuse", "1\n", true, false, exitFailure, false, "send wasn't removed"},
		{"a script with --yes", "install", "", false, true, exitSkipped, false, "needs a person"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := packageWorld(t, thisPackage+"other\t(none):1-1\tx86_64\n", tt.dnf)
			w.mustAdd("send")
			w.person, w.stdin = tt.person, tt.stdin
			args := []string{"remove", "send"}
			if tt.yes {
				args = append(args, "--yes")
			}
			code, _, stderr := w.run(args...)
			if code != tt.wantCode || !strings.Contains(stderr, tt.wantInStderr) {
				t.Errorf("remove = %d, %q; want %d, %q", code, stderr, tt.wantCode, tt.wantInStderr)
			}
			db, err := os.ReadFile(filepath.Join(w.home, "rpmdb"))
			if err != nil {
				t.Fatal(err)
			}
			if gone := !strings.Contains(string(db), "send_app"); gone != tt.wantGone || !strings.Contains(string(db), "other") {
				t.Errorf("the packages are %q; want send_app gone: %v, and other there", db, tt.wantGone)
			}
			if n := len(w.config().Programs); (n == 0) != tt.wantGone {
				t.Errorf("%d programs tracked; want it forgotten: %v", n, tt.wantGone)
			}
		})
	}
}

// TestRemoveReportOnly checks that remove doesn't say that a program whose
// versions are only reported isn't installed: another copy is.
func TestRemoveReportOnly(t *testing.T) {
	w := installWorld(t)
	usr := filepath.Join(t.TempDir(), "usr")
	w.put(filepath.Join(usr, "tool"), "the distribution's")
	w.vars["PATH"] += ":" + usr
	w.mustAdd("tool")
	code, stderr := w.answer("y\n", "remove", "tool")
	if code != exitOK || stderr != "Stop tracking tool? [y/N] Stopped tracking tool.\n" {
		t.Errorf("remove = %d, %q; want only the question", code, stderr)
	}
}
