package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
// versions are only reported isn't installed: another copy may be.
func TestRemoveReportOnly(t *testing.T) {
	w := installWorld(t)
	w.addOnly("o/tool")
	w.answer("3\n", "change", "tool")
	code, stderr := w.answer("y\n", "remove", "tool")
	if code != exitOK || stderr != "Stop tracking tool? [y/N] Stopped tracking tool.\n" {
		t.Errorf("remove = %d, %q; want only the question", code, stderr)
	}
}

// TestRemoveUnreadableDatabase checks that a program stays tracked when the
// package database can't be read, before or after the package tool ran.
func TestRemoveUnreadableDatabase(t *testing.T) {
	for _, tt := range []struct{ name, when string }{
		{"before", `[ "$1" = -q ]`},
		{"after", `[ "$1" = -q ] && [ -f "$HOME/removing" ]`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := packageWorld(t, thisPackage, "refuse")
			w.mustAdd("send")
			w.replaceTool("rpm", tt.when+` && { echo "package $5 is not installed"; echo "error: cannot open Packages database" >&2; exit 1; }`+"\n"+fakeRPM)
			w.replaceTool("dnf5", `[ "$1" = remove ] && touch "$HOME/removing"`+"\n"+fakeDNF)
			code, stderr := w.answer("1\n", "remove", "send")
			if code != exitFailure || len(w.config().Programs) != 1 || !strings.Contains(stderr, "cannot open Packages database") {
				t.Errorf("remove = %d, %q, %d programs tracked; want it still tracked", code, stderr, len(w.config().Programs))
			}
		})
	}
}

// TestRemoveStoppedBeforeDNF checks that Ctrl-C while relup looks the package up
// stops it before the package tool starts.
func TestRemoveStoppedBeforeDNF(t *testing.T) {
	w := packageWorld(t, thisPackage, "install")
	w.mustAdd("send")
	// The second query is uninstalling's own.
	w.replaceTool("rpm", `if [ "$1" = -q ]; then echo >> "$HOME/queries"; [ "$(wc -l < "$HOME/queries")" -ge 2 ] && { touch "$HOME/looking"; sleep 2; }; fi`+"\n"+fakeRPM)
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(w.home, "looking")); err == nil {
				cancel(errors.New("stopped"))
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	f, err := os.Open(w.put(filepath.Join(w.home, "answers"), "1\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	w.person = true
	code, _, stderr := w.runCtx(ctx, f, "remove", "send")
	if context.Cause(ctx) == nil {
		t.Fatalf("remove = %d, %q: it was never stopped", code, stderr)
	}
	if w.packages() != thisPackage || strings.Contains(stderr, "dnf5 remove") || len(w.config().Programs) != 1 {
		t.Errorf("remove = %d, %q, packages %q; want dnf never started", code, stderr, w.packages())
	}
}
