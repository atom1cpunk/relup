package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/system"
)

// Fake Arch package tools, like fakeDpkg and fakeAptGet. A package file is
// what pacman -Qip says about it; a line of the database is "name version".
const (
	fakePacman = `db="$HOME/pacmandb"
case "$1" in
-Q) grep "^$3 " "$db" || { echo "error: package '$3' was not found" >&2; exit 1; }; exit;;
-Qip) cat "$3"; exit;;
-Qoq) grep "^$3	" "$HOME/owners" | cut -f2 | grep . || { echo "error: No package owns $3" >&2; exit 1; }; exit;;
-Qi) echo 'Validated By    : Signature'; exit;;
-Si) echo 'Repository      : extra'; exit;;
esac
echo "pacman $1"
[ "$(cat "$HOME/pacman")" = refuse ] && exit 1
[ "$1" = -S ] && { mkdir -p "$HOME/libs"; touch "$HOME/libs/libfuse.so.2"; echo '#!/bin/sh' > "${0%/*}/fusermount"; chmod +x "${0%/*}/fusermount"; exit 0; }
name=$2
[ "$1" = -U ] && name=$(sed -n 's/^Name *: //p' "$2")
grep -v "^$name " "$db" > "$db.new"
[ "$1" = -U ] && echo "$name $(sed -n 's/^Version *: //p' "$2")" >> "$db.new"
mv "$db.new" "$db"`
	fakeVercmp = `[ "$1" = "$2" ] && { echo 0; exit; }
[ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | head -1)" = "$1" ] && echo -1 || echo 1`
)

// pacmanInfo is a fake package file.
func pacmanInfo(name, version, arch string) string {
	return "Name            : " + name + "\nVersion         : " + version + "\nDescription     : Sends files\nArchitecture    : " + arch + "\nURL             : https://example.com\n"
}

// archWorld is an Arch system with the packages in installed, and o/send,
// which publishes an Arch package and a .deb.
func archWorld(t *testing.T, installed, pacman string) *world {
	t.Helper()
	w := newWorld(t)
	w.person = true
	w.system = &system.System{OS: system.OSRelease{ID: "arch"}, Format: system.Pacman, Arch: "x86_64"}
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{
		{ID: 51, TagName: "v1.19.1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{
			{ID: 510, Name: "send_1.19.1_linux_amd64.deb", Data: []byte("the wrong one")},
			{ID: 511, Name: "send_1.19.1_linux_amd64.pkg.tar.zst", Data: []byte(pacmanInfo("send", "1.19.1-1", "x86_64"))}}},
	}})
	w.putTools(map[string]string{"pacman": fakePacman, "vercmp": fakeVercmp})
	w.put(filepath.Join(w.home, "pacmandb"), installed)
	w.put(filepath.Join(w.home, "pacman"), pacman)
	return w
}

// TestArchPackage adds, updates and removes a package on Arch.
func TestArchPackage(t *testing.T) {
	w := archWorld(t, "", "install")
	if code, _, stderr := w.run("add", "o/send"); code != exitOK || !strings.Contains(stderr, "Installed send 1.19.1 as the package send.") {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	w.release(5, "send", "1.20.0", "send_{v}_linux_amd64.pkg.tar.zst", pacmanInfo("send", "1.20.0-1", "x86_64"))
	if code, out, stderr := w.run("check"); code != exitUpdates || out != "send\t1.19.1\t1.20.0\tupdate\n" {
		t.Errorf("check = %d, %q, %q; want an update", code, out, stderr)
	}
	if code, _, stderr := w.run("update"); code != exitOK || !strings.Contains(stderr, "pacman -U") {
		t.Errorf("update = %d, %q", code, stderr)
	}
	if _, st := w.installed("send"); st.Version != "1.20.0" || st.PackageVersion != "1.20.0-1" {
		t.Errorf("after update recorded %+v, want 1.20.0", st)
	}
	if code, _, stderr := w.run("remove", "send", "--yes"); code != exitOK || !strings.Contains(stderr, "pacman -R") || w.tracked() != "" {
		t.Errorf("remove = %d, %q; still tracked: %q", code, stderr, w.tracked())
	}
	if db, _ := os.ReadFile(filepath.Join(w.home, "pacmandb")); len(db) != 0 {
		t.Errorf("after remove the database has %q", db)
	}
}

// TestArchInstalled checks what add does with a package that's there, and
// after a no to pacman.
func TestArchInstalled(t *testing.T) {
	for _, tt := range []struct {
		name, installed, pacman string
		wantCode                int
		wantPacman              bool
		wantVersion             string
	}{
		{"the same", "send 1.19.1-1\n", "install", exitOK, false, "1.19.1"},
		{"older", "send 1.18.0-1\n", "install", exitOK, true, "1.19.1"},
		{"newer", "send 1.20.0-1\n", "install", exitOK, false, "1.20.0"},
		{"no to pacman", "", "refuse", exitFailure, true, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := archWorld(t, tt.installed, tt.pacman)
			code, _, stderr := w.run("add", "o/send")
			if code != tt.wantCode || strings.Contains(stderr, "pacman -U") != tt.wantPacman {
				t.Errorf("add = %d, %q; want %d, pacman run: %v", code, stderr, tt.wantCode, tt.wantPacman)
			}
			if _, st := w.installed("send"); st.Version != tt.wantVersion {
				t.Errorf("recorded %+v, want %q", st, tt.wantVersion)
			}
		})
	}
}

// TestArchNeedsFUSE checks that an AppImage gets the package it needs on Arch,
// and that relup says what to do when pacman couldn't install it.
func TestArchNeedsFUSE(t *testing.T) {
	const hint = "If the download failed, run 'sudo pacman -Syu' first.\n"
	for _, tt := range []struct {
		name, pacman string
		wantCode     int
		wantVersion  string
	}{
		{"installed", "install", exitOK, "1.0"},
		{"not installed", "refuse", exitFailure, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := archWorld(t, "", tt.pacman)
			w.vars["PATH"] = w.dirs().Bin
			w.libs = filepath.Join(w.home, "libs")
			w.release(30, "zen", "1.0", "zen-x86_64.AppImage", needsFUSE)
			code, stderr := w.answer("y\nn\n", "add", "o/zen")
			if code != tt.wantCode || !strings.Contains(stderr, "zen 1.0 needs the package fuse2 to start. Install it?") || strings.Contains(stderr, hint) != (tt.wantVersion == "") {
				t.Errorf("add = %d, %q; want %d, and the hint only after a failure", code, stderr, tt.wantCode)
			}
			if _, st := w.installed("zen"); st.Version != tt.wantVersion {
				t.Errorf("recorded %+v, want %q", st, tt.wantVersion)
			}
		})
	}
}

// TestArchElsewhere checks that add names the package a command is from, and
// how to uninstall it.
func TestArchElsewhere(t *testing.T) {
	w := archWorld(t, "tool-pkg 1.0-2\n", "refuse")
	usr := filepath.Join(t.TempDir(), "usr")
	w.vars["PATH"] = w.dirs().Bin + ":" + usr
	w.setOwners(w.put(filepath.Join(usr, "tool"), "the distribution's") + "\ttool-pkg\n")
	if err := os.Chmod(filepath.Join(usr, "tool"), 0o700); err != nil { //nolint:gosec // G302: a program
		t.Fatal(err)
	}
	w.release(31, "tool", "2.0", "tool-linux-amd64", string(elfHeader(false)))
	code, stderr := w.answer("", "add", "o/tool")
	if want := `(package tool-pkg 1.0-2, by pacman from "extra"). To use GitHub's, uninstall it with 'sudo pacman -R tool-pkg', then add it again`; code != exitFailure || !strings.Contains(stderr, want) {
		t.Errorf("add = %d, %q; want %q", code, stderr, want)
	}
}

// TestArchEpochZero checks a package with the epoch 0 written out, as nfpm writes
// it for `epoch: "0"`; pacman -Q keeps it.
func TestArchEpochZero(t *testing.T) {
	w := archWorld(t, "", "install")
	w.release(5, "send", "1.20.0", "send_{v}_linux_amd64.pkg.tar.zst", pacmanInfo("send", "0:1.20.0-1", "x86_64"))
	code, _, stderr := w.run("add", "o/send")
	db, _ := os.ReadFile(filepath.Join(w.home, "pacmandb"))
	if _, st := w.installed("send"); code != exitOK || st.Version != "1.20.0" {
		t.Errorf("add = %d, %q; recorded %+v, and pacman has %q", code, stderr, st, db)
	}
}
