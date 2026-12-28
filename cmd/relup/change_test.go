package main

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

// answer runs relup for a person who types stdin, which is a file, as a
// terminal is: the package tool gets it, and leaves what it doesn't read.
func (w *world) answer(stdin string, args ...string) (int, string) {
	w.t.Helper()
	f, err := os.Open(w.put(filepath.Join(w.home, "answers"), stdin))
	if err != nil {
		w.t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	w.person = true
	code, _, stderr := w.runCtx(w.t.Context(), f, args...)
	return code, stderr
}

func (w *world) packages() string {
	w.t.Helper()
	db, err := os.ReadFile(filepath.Join(w.home, "rpmdb"))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(db)
}

// TestChangeSettings checks the settings that are switched, and that nothing
// else is offered: no other file, and no other program.
func TestChangeSettings(t *testing.T) {
	w := installWorld(t)
	w.mustAdd("tool")
	_, stderr := w.answer("\n", "change", "tool")
	for _, not := range []string{"file", "repository"} {
		if strings.Contains(stderr, not) {
			t.Errorf("change offers %q; want nothing about the %s", stderr, not)
		}
	}
	for _, want := range []bool{true, false} {
		if code, stderr := w.answer("2\n", "change", "tool"); code != exitOK || w.config().Programs[0].Prereleases != want {
			t.Errorf("change = %d, %q; want pre-releases followed: %v", code, stderr, want)
		}
		if code, stderr := w.answer("3\n", "change", "tool"); code != exitOK || w.config().Programs[0].ReportOnly != want {
			t.Errorf("change = %d, %q; want only reported: %v", code, stderr, want)
		}
	}
}

func TestChangeNeedsPerson(t *testing.T) {
	w := installWorld(t)
	w.mustAdd("tool")
	w.person = false
	if code, _, stderr := w.run("change", "tool", "--yes"); code != exitSkipped {
		t.Errorf("change with nobody to ask = %d, %q; want exit 3", code, stderr)
	}
}

// TestChangeCommand checks that the command, the menu entry and the records get
// the new name, that a later update and removal still find them, and that
// nothing is replaced.
func TestChangeCommand(t *testing.T) {
	w := installWorld(t)
	usr := filepath.Join(t.TempDir(), "usr")
	w.put(filepath.Join(usr, "browser"), "the distribution's")
	w.vars["PATH"] = w.dirs().Bin + ":" + usr
	w.addRelease(30, "desktop", "zen-x86_64.AppImage", elfHeader(true))
	w.mustAdd("desktop")
	w.mustAdd("tool")
	mine := w.put(filepath.Join(w.dirs().Bin, "mine"), "mine")

	if code, stderr := w.answer("4\nmine\n", "change", "zen"); code != exitFailure || !strings.Contains(stderr, "is there already") || w.config().Programs[0].CommandName() != "zen" {
		t.Errorf("change to a file that's there = %d, %q; want it refused", code, stderr)
	}
	code, stderr := w.answer("4\ntool\nbrowser\nZed\n", "change", "zen")
	if code != exitOK || !strings.Contains(stderr, "another program is called tool") || !strings.Contains(stderr, "That would hide") || !strings.Contains(stderr, "The command of zen is now zed.") {
		t.Fatalf("change = %d, %q", code, stderr)
	}
	menu := filepath.Join(w.dirs().DataHome, "applications")
	_, st := w.installed("zen")
	if body, _ := w.installed("zed"); body == "" || st.Command != filepath.Join(w.dirs().Bin, "zed") || st.Menu.Path != filepath.Join(menu, "relup-zed.desktop") {
		t.Errorf("recorded %+v; want zed's command and menu entry", st)
	}
	entry, err := os.ReadFile(st.Menu.Path)
	if err != nil || !strings.Contains(string(entry), `Exec="`+st.Command+`"`) {
		t.Errorf("the menu entry is %q, %v; want it to start %s", entry, err, st.Command)
	}
	if code, stderr := w.answer("1\n", "remove", "zen"); code != exitOK {
		t.Errorf("remove = %d, %q", code, stderr)
	}
	for _, path := range []string{filepath.Join(w.dirs().Bin, "zen"), st.Command, st.Menu.Path, filepath.Join(menu, "relup-zen.desktop")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Errorf("%s: %v, want it gone", path, err)
		}
	}
	if data, _ := os.ReadFile(mine); string(data) != "mine" {
		t.Errorf("the user's file is %q", data)
	}
}

// TestChangeName checks that a program's name in relup can be changed at any
// time without touching a file, and that updates, removal and names of other
// programs go by its command.
func TestChangeName(t *testing.T) {
	w := installWorld(t)
	w.addRelease(30, "desktop", "zen-x86_64.AppImage", elfHeader(true))
	w.mustAdd("desktop")
	_, before := w.installed("zen")
	w.logText()
	w.gh.FailNext(9, 502) // it needs no GitHub
	code, stderr := w.answer("1\nBrowser\n", "change", "zen")
	w.gh.FailNext(0, 502)
	body, _ := w.installed("zen")
	_, st := w.installed("browser")
	before.Name = "browser"
	if diff := cmp.Diff(before, st); code != exitOK || body == "" || diff != "" {
		t.Errorf("change = %d, %q, the program is %q; its record (-want +got):\n%s", code, stderr, body, diff)
	}
	if text := w.logText(); strings.Contains(text, "renam") || strings.Contains(text, "command:") {
		t.Errorf("a file was changed:\n%s", text)
	}

	// Another program can't take the command's name.
	w.addRelease(31, "zen", "zen-linux-amd64", []byte(script1))
	w.mustAdd("zen")
	if got := w.config().Programs[1].Name; got != "zen-2" {
		t.Errorf("another program called zen is %q; want zen-2", got)
	}

	w.release(30, "desktop", "2.0", "zen-x86_64.AppImage", string(elfHeader(true))+"2")
	if code, _, stderr := w.run("update", "browser"); code != exitOK {
		t.Errorf("update = %d, %q", code, stderr)
	}
	body, _ = w.installed("zen")
	_, st = w.installed("browser")
	if !strings.HasSuffix(body, "2") || st.Version != "2.0" || st.Command != before.Command || st.Menu != before.Menu {
		t.Errorf("after an update the program is %q, recorded %+v; want 2.0 in the same place", body, st)
	}
	if code, stderr := w.answer("1\nzen\n", "change", "browser"); code != exitOK || w.config().Programs[0].Command != "" {
		t.Errorf("change back = %d, %q, %+v", code, stderr, w.config().Programs[0])
	}
	w.answer("1\nbrowser\n", "change", "zen")
	if code, _, stderr := w.run("remove", "browser", "--yes"); code != exitOK {
		t.Errorf("remove = %d, %q", code, stderr)
	}
	if body, _ := w.installed("zen"); body != "" {
		t.Error("the program is still there after remove")
	}
}

// TestChangeNamePackage checks that a package can be renamed in relup, and
// has no command of relup's to change.
func TestChangeNamePackage(t *testing.T) {
	w := packageWorld(t, thisPackage, "refuse")
	w.mustAdd("send")
	code, stderr := w.answer("1\nlocalsend\n", "change", "send")
	if _, st := w.installed("localsend"); code != exitOK || st.Package != "send_app" || strings.Contains(stderr, "The command") {
		t.Errorf("change = %d, %q, recorded %+v; want the package as localsend", code, stderr, st)
	}
	if code, out, _ := w.run("check"); code != exitOK || out != "localsend\t1.19.1\t1.19.1\tcurrent\n" {
		t.Errorf("check = %d, %q", code, out)
	}
}

// TestChangeSameName checks that giving a program or its command the name it
// has already changes nothing, and that it can still be uninstalled.
func TestChangeSameName(t *testing.T) {
	for _, tt := range []struct{ name, stdin string }{
		{"name", "1\nTool\n"},
		{"command", "4\ntool\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := installWorld(t)
			w.mustAdd("tool")
			_, before := w.installed("tool")
			code, stderr := w.answer(tt.stdin, "change", "tool")
			_, st := w.installed("tool")
			if diff := cmp.Diff(before, st); code != exitOK || !strings.Contains(stderr, "Nothing changed.") || diff != "" {
				t.Errorf("change = %d, %q; the record (-want +got):\n%s", code, stderr, diff)
			}
			code, _, stderr = w.run("remove", "tool", "--yes")
			if body, _ := w.installed("tool"); code != exitOK || body != "" {
				t.Errorf("remove = %d, %q, the program is %q; want it gone", code, stderr, body)
			}
		})
	}
	t.Run("package", func(t *testing.T) {
		w := packageWorld(t, thisPackage, "install")
		w.mustAdd("send")
		code, stderr := w.answer("1\nsend\n", "change", "send")
		if _, st := w.installed("send"); code != exitOK || st.Package != "send_app" {
			t.Errorf("change = %d, %q, recorded %+v; want the package kept", code, stderr, st)
		}
	})
}

// TestChangeNameBeforeInstall checks that a program that was renamed before
// it was installed keeps that name when its archive shows its command's.
func TestChangeNameBeforeInstall(t *testing.T) {
	w := installWorld(t)
	w.addRelease(30, "suite", "suite-1.0-linux-amd64.tar", tarOf(t, "st", []byte(script1)))
	w.addOnly("o/suite")
	was := w.config().Programs[0].Name
	w.answer("1\nmine\n", "change", was)
	code, stderr := w.answer("y\n", "update", "mine")
	if body, _ := w.installed("st"); code != exitOK || body != script1 || w.config().Programs[0].Name != "mine" {
		t.Errorf("update = %d, %q, %+v; want mine, with the command st", code, stderr, w.config().Programs[0])
	}
}

// TestChangeUnhide checks the way out for a tracked program whose name would
// hide a command by now: another name, then installing it.
func TestChangeUnhide(t *testing.T) {
	w := installWorld(t)
	usr := filepath.Join(t.TempDir(), "usr")
	w.put(filepath.Join(usr, "tool"), "the distribution's")
	w.addOnly("o/tool")
	w.vars["PATH"] = w.dirs().Bin + ":" + usr
	if code, stderr := w.answer("y\n", "update", "tool"); code != exitFailure || !strings.Contains(stderr, "'relup change tool' gives its command another name") {
		t.Errorf("update = %d, %q; want it told how", code, stderr)
	}
	w.answer("4\nmytool\n", "change", "tool")
	code, stderr := w.answer("y\n", "update", "tool")
	if body, _ := w.installed("mytool"); code != exitOK || body != script2 {
		t.Errorf("update = %d, %q, installed %q; want it as mytool", code, stderr, body)
	}
}

// tarWith returns an archive of files that can be run, in order.
func tarWith(t *testing.T, files map[string]string, order ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, name := range order {
		if err := w.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(files[name]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(files[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestRenamedArchive checks that a program whose command was renamed, before or
// after it was installed, is still the one an update takes from its archive.
func TestRenamedArchive(t *testing.T) {
	t.Run("after", func(t *testing.T) { testRenamedArchive(t, false) })
	t.Run("before", func(t *testing.T) { testRenamedArchive(t, true) })
}

func testRenamedArchive(t *testing.T, before bool) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	rel := func(id int64, v string) githubtest.Release {
		return githubtest.Release{ID: id, TagName: "v" + v, PublishedAt: testNow.Add(time.Duration(id) * time.Minute), Assets: []githubtest.Asset{
			{ID: id * 10, Name: "tool-" + v + "-linux-amd64.tar", Data: tarWith(t, map[string]string{
				"suite": "#!/bin/sh\necho suite " + v + "\n", "tool": "#!/bin/sh\necho tool " + v + "\n"}, "suite", "tool")}}}
	}
	repo := githubtest.Repo{ID: 77, Owner: "o", Name: "suite", Releases: []githubtest.Release{rel(1, "1.0")}}
	w.gh.AddRepo(repo)
	if before {
		w.addOnly("o/suite")
		was := w.config().Programs[0].Name
		for _, step := range [][]string{{"4\nmytool\n", "change", was}, {"y\n", "update", was}} {
			if code, stderr := w.answer(step[0], step[1:]...); code != exitOK {
				t.Fatalf("%v = %d, %q", step[1:], code, stderr)
			}
		}
	} else {
		w.mustAdd("suite")
		if code, stderr := w.answer("4\nmytool\n", "change", "tool"); code != exitOK {
			t.Fatalf("change = %d, %q", code, stderr)
		}
	}
	repo.Releases = append([]githubtest.Release{rel(2, "2.0")}, repo.Releases...)
	w.gh.AddRepo(repo)
	w.person = false
	code, out, stderr := w.run("update")
	starter, err := os.ReadFile(filepath.Join(w.dirs().Bin, "mytool"))
	if err != nil || !strings.Contains(string(starter), "mytool-2.0/tool'") {
		t.Errorf("update = %d, %q, %q: mytool is now %q, %v; want tool 2.0", code, out, stderr, starter, err)
	}
}

// TestChangeNameMenuLeft checks renaming to the name of a menu entry relup
// left behind when it stopped tracking a program.
func TestChangeNameMenuLeft(t *testing.T) {
	w := installWorld(t)
	w.addRelease(30, "a", "zed-x86_64.AppImage", elfHeader(true))
	w.addRelease(31, "b", "zen-x86_64.AppImage", elfHeader(true))
	w.mustAdd("a")
	w.answer("2\n", "remove", "zed") // stop tracking
	if err := os.Remove(filepath.Join(w.dirs().Bin, "zed")); err != nil {
		t.Fatal(err)
	}
	w.mustAdd("b")
	code, stderr := w.answer("4\nzed\n", "change", "zen")
	_, st := w.installed("zen")
	entry, err := os.ReadFile(st.Menu.Path)
	if err != nil || !strings.Contains(string(entry), `Exec="`+st.Command+`"`) {
		t.Errorf("change = %d, %q: the command is %s, its menu entry %q", code, stderr, st.Command, entry)
	}
}

// TestChangeNameMenuTaken checks that nothing is renamed when the menu entry
// of that name is the user's own.
func TestChangeNameMenuTaken(t *testing.T) {
	w := installWorld(t)
	w.addRelease(31, "b", "zen-x86_64.AppImage", elfHeader(true))
	w.mustAdd("b")
	entry := w.put(filepath.Join(w.dirs().DataHome, "applications", "relup-zed.desktop"), "mine")
	code, stderr := w.answer("4\nzed\n", "change", "zen")
	if body, st := w.installed("zen"); code != exitFailure || body == "" || st.Name != "zen" || w.config().Programs[0].Name != "zen" {
		t.Errorf("change = %d, %q, recorded %+v; want zen left as it was", code, stderr, st)
	}
	if data, _ := os.ReadFile(entry); string(data) != "mine" {
		t.Errorf("the user's entry is %q", data)
	}
}
