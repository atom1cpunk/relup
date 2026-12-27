package main

import (
	"archive/tar"
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

// changeWorld has the program app, published as a package, a single file and
// an archive; with asFile the single file is what's installed.
func changeWorld(t *testing.T, asFile bool) *world {
	t.Helper()
	w := packageWorld(t, "", "install")
	w.vars["PATH"] = w.dirs().Bin
	release := func(id int64, tag string, pre bool, age time.Duration) githubtest.Release {
		return githubtest.Release{ID: id, TagName: tag, Prerelease: pre, PublishedAt: testNow.Add(-age), Assets: []githubtest.Asset{
			{ID: id*10 + 1, Name: "app.x86_64.rpm", Data: []byte("app\t(none):1.0-1\tx86_64\n")},
			{ID: id*10 + 2, Name: "app-linux-amd64", Data: []byte(script1)},
			{ID: id*10 + 3, Name: "app-linux-amd64.tar", Data: tarOf(t, "app", []byte(script2))},
			{ID: id*10 + 4, Name: "app.exe", Data: []byte("w")},
			{ID: id*10 + 5, Name: "app.x86_64.rpm.sha256", Data: []byte("s")},
		}}
	}
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "app", Releases: []githubtest.Release{
		release(53, "v2.0-beta.1", true, 0), release(52, "v1.0", false, time.Hour), release(51, "lite-v1.0", false, 2*time.Hour),
	}})
	w.answer("1\n", "add", "o/app") // app, not app-lite
	if asFile {
		w.answer("1\n2\ny\n", "change", "app")
	}
	return w
}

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

func TestChangeFile(t *testing.T) {
	const rpm = "app\t(none):1.0-1\tx86_64\n"
	for _, tt := range []struct {
		name, stdin  string
		asFile       bool   // the single file is installed, not the package
		dnf          string // "" for "install"
		wantCode     int
		wantPattern  string
		wantBody     string
		wantPackages string
		wantInStderr string
	}{
		{"package to file", "1\n2\ny\n", false, "", exitOK, "app-linux-amd64", script1, "", "Installed app 1.0"},
		{"package to file, no", "1\n2\nn\n", false, "", exitOK, "app.x86_64.rpm", "", rpm, "Nothing changed."},
		{"package to file, no to dnf", "1\n2\ny\n", false, "refuse", exitFailure, "app.x86_64.rpm", "", rpm, "app wasn't removed"},
		{"file to package", "1\n1\ny\n", true, "", exitOK, "app.x86_64.rpm", "", rpm, "Installed app 1.0 as the package app."},
		{"file to package, no to dnf", "1\n1\ny\n", true, "refuse", exitFailure, "app.x86_64.rpm", "", "", "app isn't installed now"},
		{"file to archive", "1\n3\ny\n", true, "", exitOK, "app-linux-amd64.tar", script2, "", "Reinstalled app 1.0 from app-linux-amd64.tar."},
		{"file to archive, later", "1\n3\nn\n", true, "", exitOK, "app-linux-amd64.tar", script1, "", "from the next new version on"},
		{"the same file", "1\n2\n", true, "", exitOK, "app-linux-amd64", script1, "", "Nothing changed."},
		{"cancelled", "1\n\n", true, "", exitOK, "app-linux-amd64", script1, "", "Cancelled."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := changeWorld(t, tt.asFile)
			if tt.dnf != "" {
				w.put(filepath.Join(w.home, "dnf"), tt.dnf)
			}
			code, stderr := w.answer(tt.stdin, "change", "app")
			if code != tt.wantCode || !strings.Contains(stderr, tt.wantInStderr) {
				t.Errorf("change = %d, %q; want %d, %q", code, stderr, tt.wantCode, tt.wantInStderr)
			}
			if got := w.config().Programs[0].FilePattern; got != tt.wantPattern {
				t.Errorf("the file is %q, want %q", got, tt.wantPattern)
			}
			body, st := w.installed("app")
			if db := w.packages(); body != tt.wantBody || db != tt.wantPackages {
				t.Errorf("the program is %q, the packages %q; want %q, %q", body, db, tt.wantBody, tt.wantPackages)
			}
			if (st.Command != "") != (tt.wantBody != "") || (st.Package != "") != (tt.wantPackages != "") {
				t.Errorf("recorded %+v", st)
			}
		})
	}
}

func TestChangeProduct(t *testing.T) {
	w := changeWorld(t, true)
	code, stderr := w.answer("2\n1\n2\ny\n", "change", "app")
	p := w.config().Programs[0]
	if code != exitOK || p.Product != "lite-" || p.FilePattern != "app-linux-amd64" {
		t.Errorf("change = %d, %q, now %+v; want app-lite", code, stderr, p)
	}
	if code, stderr := w.answer("2\n\n", "change", "app"); code != exitOK || strings.Contains(stderr, "app-lite") || w.config().Programs[0].Product != "lite-" {
		t.Errorf("change = %d, %q; want its own product not offered", code, stderr)
	}
}

func TestChangeSettings(t *testing.T) {
	w := changeWorld(t, true)
	for _, want := range []bool{true, false} {
		if code, stderr := w.answer("3\n", "change", "app"); code != exitOK || w.config().Programs[0].Prereleases != want {
			t.Errorf("change = %d, %q; want pre-releases followed: %v", code, stderr, want)
		}
		if code, stderr := w.answer("5\n", "change", "app"); code != exitOK || w.config().Programs[0].ReportOnly != want {
			t.Errorf("change = %d, %q; want only reported: %v", code, stderr, want)
		}
	}
}

func TestChangeNeedsPerson(t *testing.T) {
	w := changeWorld(t, true)
	w.person = false
	if code, _, stderr := w.run("change", "app", "--yes"); code != exitSkipped {
		t.Errorf("change with nobody to ask = %d, %q; want exit 3", code, stderr)
	}
}

func TestChangePinned(t *testing.T) {
	w := changeWorld(t, true)
	w.answer("", "pin", "app")
	if code, stderr := w.answer("1\n", "change", "app"); code != exitFailure || !strings.Contains(stderr, "unpin app") {
		t.Errorf("change = %d, %q; want it unpinned first", code, stderr)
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

	if code, stderr := w.answer("6\nmine\n", "change", "zen"); code != exitFailure || !strings.Contains(stderr, "is there already") || w.config().Programs[0].CommandName() != "zen" {
		t.Errorf("change to a file that's there = %d, %q; want it refused", code, stderr)
	}
	code, stderr := w.answer("6\ntool\nbrowser\nZed\n", "change", "zen")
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
	code, stderr := w.answer("4\nBrowser\n", "change", "zen")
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
	if code, stderr := w.answer("4\nzen\n", "change", "browser"); code != exitOK || w.config().Programs[0].Command != "" {
		t.Errorf("change back = %d, %q, %+v", code, stderr, w.config().Programs[0])
	}
	w.answer("4\nbrowser\n", "change", "zen")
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
	code, stderr := w.answer("4\nlocalsend\n", "change", "send")
	if _, st := w.installed("localsend"); code != exitOK || st.Package != "send_app" || strings.Contains(stderr, "The command") {
		t.Errorf("change = %d, %q, recorded %+v; want the package as localsend", code, stderr, st)
	}
	if code, out, _ := w.run("check"); code != exitOK || out != "localsend\t1.19.1\t1.19.1\tcurrent\n" {
		t.Errorf("check = %d, %q", code, out)
	}
}

// TestChangeNameBeforeInstall checks that a program that was renamed before
// it was installed keeps that name when its archive shows its command's.
func TestChangeNameBeforeInstall(t *testing.T) {
	w := installWorld(t)
	w.addRelease(30, "suite", "suite-1.0-linux-amd64.tar", tarOf(t, "st", []byte(script1)))
	w.addOnly("o/suite")
	was := w.config().Programs[0].Name
	w.answer("4\nmine\n", "change", was)
	code, stderr := w.answer("y\n", "update", "mine")
	if body, _ := w.installed("st"); code != exitOK || body != script1 || w.config().Programs[0].Name != "mine" {
		t.Errorf("update = %d, %q, %+v; want mine, with the command st", code, stderr, w.config().Programs[0])
	}
}

// TestChangeUnhide checks the way out for a program that was only reported
// because its name would hide a command: another name, then installing it.
func TestChangeUnhide(t *testing.T) {
	w := installWorld(t)
	usr := filepath.Join(t.TempDir(), "usr")
	w.put(filepath.Join(usr, "tool"), "the distribution's")
	w.vars["PATH"] = w.dirs().Bin + ":" + usr
	w.mustAdd("tool")
	w.answer("5\n", "change", "tool")
	if code, stderr := w.answer("y\n", "update", "tool"); code != exitFailure || !strings.Contains(stderr, "'relup change tool' gives its command another name") {
		t.Errorf("update = %d, %q; want it told how", code, stderr)
	}
	w.answer("6\nmytool\n", "change", "tool")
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

// TestChangeProductNotNow checks that another product, whose versions can't be
// compared with the installed one, is changed to at once or not at all.
func TestChangeProductNotNow(t *testing.T) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	rel := func(id int64, prod, v string) githubtest.Release {
		return githubtest.Release{ID: id, TagName: prod + "-v" + v, PublishedAt: testNow.Add(time.Duration(id) * time.Minute), Assets: []githubtest.Asset{
			{ID: id * 10, Name: prod + "-" + v + "-linux-amd64", Data: []byte("#!/bin/sh\necho " + prod + v + "\n")}}}
	}
	repo := githubtest.Repo{ID: 77, Owner: "o", Name: "suite", Releases: []githubtest.Release{rel(2, "auth", "4.4"), rel(1, "photos", "1.2")}}
	w.gh.AddRepo(repo)
	if code, stderr := w.answer("1\n", "add", "o/suite"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	name := w.config().Programs[0].Name
	code, stderr := w.answer("2\n1\n1\nn\n", "change", name)
	if p := w.config().Programs[0]; code != exitOK || !strings.Contains(stderr, "Nothing changed.") || p.Product != "auth-" {
		t.Errorf("change, not now = %d, %q, now %+v; want nothing changed", code, stderr, p)
	}
	code, stderr = w.answer("2\n1\n1\ny\n", "change", name)
	if body, st := w.installed(name); code != exitOK || !strings.Contains(body, "photos1.2") || st.Version != "1.2" {
		t.Fatalf("change = %d, %q, the program is %q; want photos 1.2", code, stderr, body)
	}
	repo.Releases = append([]githubtest.Release{rel(3, "photos", "1.3")}, repo.Releases...)
	w.gh.AddRepo(repo)
	code, out, stderr := w.run("update")
	if body, _ := w.installed(name); !strings.Contains(body, "photos1.3") {
		t.Errorf("update = %d, %q, %q, the program is %q; want photos 1.3", code, out, stderr, body)
	}
}

// TestRenamedArchive checks that a program with another name than its own, from
// change or from add, is still the one an update takes from its archive.
func TestRenamedArchive(t *testing.T) {
	t.Run("change", func(t *testing.T) { testRenamedArchive(t, false) })
	t.Run("add", func(t *testing.T) { testRenamedArchive(t, true) })
}

func testRenamedArchive(t *testing.T, hidden bool) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	rel := func(id int64, v string) githubtest.Release {
		return githubtest.Release{ID: id, TagName: "v" + v, PublishedAt: testNow.Add(time.Duration(id) * time.Minute), Assets: []githubtest.Asset{
			{ID: id * 10, Name: "tool-" + v + "-linux-amd64.tar", Data: tarWith(t, map[string]string{
				"suite": "#!/bin/sh\necho suite " + v + "\n", "tool": "#!/bin/sh\necho tool " + v + "\n"}, "suite", "tool")}}}
	}
	repo := githubtest.Repo{ID: 77, Owner: "o", Name: "suite", Releases: []githubtest.Release{rel(1, "1.0")}}
	w.gh.AddRepo(repo)
	if hidden {
		usr := filepath.Join(t.TempDir(), "usr")
		w.put(filepath.Join(usr, "tool"), "the distribution's")
		w.vars["PATH"] += ":" + usr
		for _, step := range [][]string{{"", "add", "o/suite"}, {"6\nmytool\n", "change", "tool"}, {"5\n", "change", "tool"}, {"y\n", "update", "tool"}} {
			if code, stderr := w.answer(step[0], step[1:]...); code != exitOK {
				t.Fatalf("%v = %d, %q", step[1:], code, stderr)
			}
		}
	} else {
		w.mustAdd("suite")
		if code, stderr := w.answer("6\nmytool\n", "change", "tool"); code != exitOK {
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

// TestChangeAgain checks that a change whose download failed can be made again.
func TestChangeAgain(t *testing.T) {
	w := changeWorld(t, true) // app-linux-amd64 is installed
	w.gh.FailAssetsNext(1, http.StatusBadGateway)
	if code, stderr := w.answer("1\n3\ny\n", "change", "app"); code != exitFailure {
		t.Fatalf("change with the download failing = %d, %q", code, stderr)
	}
	_, out, _ := w.run("update", "app")
	code, stderr := w.answer("1\n3\ny\n", "change", "app")
	if body, _ := w.installed("app"); body != script2 {
		t.Errorf("update printed %q; change again = %d, %q; the program is %q; want the archive's", out, code, stderr, body)
	}
}

// TestChangeKeepsProgram checks that the old program stays when the new file
// can't be downloaded.
func TestChangeKeepsProgram(t *testing.T) {
	w := changeWorld(t, false) // the package is installed
	w.gh.FailAssetsNext(1, http.StatusBadGateway)
	code, stderr := w.answer("1\n2\ny\n", "change", "app")
	if body, _ := w.installed("app"); body == "" && w.packages() == "" {
		t.Errorf("change = %d, %q: neither the package nor the file is installed", code, stderr)
	}
}

// TestChangeDeletedByHand checks that the menu entry goes when a program that
// was deleted by hand becomes a package.
func TestChangeDeletedByHand(t *testing.T) {
	w := packageWorld(t, "", "install")
	w.vars["PATH"] = w.dirs().Bin
	w.gh.AddRepo(githubtest.Repo{ID: 77, Owner: "o", Name: "app", Releases: []githubtest.Release{
		{ID: 1, TagName: "v1.0", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 10, Name: "app-x86_64.AppImage", Data: elfHeader(true)}}}}})
	w.mustAdd("app")
	_, st := w.installed("app")
	if st.Menu.Path == "" {
		t.Fatalf("no menu entry: %+v", st)
	}
	if err := os.Remove(st.Command); err != nil {
		t.Fatal(err)
	}
	w.gh.AddRepo(githubtest.Repo{ID: 77, Owner: "o", Name: "app", Releases: []githubtest.Release{
		{ID: 2, TagName: "v1.1", PublishedAt: testNow, Assets: []githubtest.Asset{
			{ID: 20, Name: "app-x86_64.AppImage", Data: elfHeader(true)}, {ID: 21, Name: "app.x86_64.rpm", Data: []byte("app\t(none):1.1-1\tx86_64\n")}}}}})
	c1, e1 := w.answer("1\n1\n", "change", "app")
	c2, e2 := w.answer("y\n", "update", "app")
	c3, e3 := w.answer("1\n", "remove", "app")
	if _, err := os.Stat(st.Menu.Path); err == nil {
		t.Errorf("change = %d, %q; update = %d, %q; remove = %d, %q: %s is still there", c1, e1, c2, e2, c3, e3, st.Menu.Path)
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
	code, stderr := w.answer("6\nzed\n", "change", "zen")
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
	code, stderr := w.answer("6\nzed\n", "change", "zen")
	if body, st := w.installed("zen"); code != exitFailure || body == "" || st.Name != "zen" || w.config().Programs[0].Name != "zen" {
		t.Errorf("change = %d, %q, recorded %+v; want zen left as it was", code, stderr, st)
	}
	if data, _ := os.ReadFile(entry); string(data) != "mine" {
		t.Errorf("the user's entry is %q", data)
	}
}

// TestChangeMenuFirst checks that the menu question of an AppImage comes
// before the package it replaces is uninstalled: stopping there changes
// nothing.
func TestChangeMenuFirst(t *testing.T) {
	w := packageWorld(t, "", "install")
	w.vars["PATH"] = w.dirs().Bin
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "app", Releases: []githubtest.Release{
		{ID: 51, TagName: "v1.0", PublishedAt: testNow, Assets: []githubtest.Asset{
			{ID: 511, Name: "app.x86_64.rpm", Data: []byte("app\t(none):1.0-1\tx86_64\n")},
			{ID: 512, Name: "app-x86_64.AppImage", Data: elfHeader(true)},
		}},
	}})
	w.answer("", "add", "o/app")
	w.answer("1\n2\ny\n", "change", "app") // Ctrl-D at the menu question
	if p := w.config().Programs[0]; !strings.HasPrefix(w.packages(), "app\t") || p.FilePattern != "app.x86_64.rpm" || p.Menu != "" {
		t.Errorf("after a stop at the menu question the packages are %q, the program %+v; want nothing changed", w.packages(), p)
	}
	code, stderr := w.answer("1\n2\ny\ny\n", "change", "app")
	if _, st := w.installed("app"); code != exitOK || st.Menu.Path == "" || w.packages() != "" || strings.Count(stderr, "applications menu?") != 1 {
		t.Errorf("change = %d, %q, recorded %+v; want the AppImage with its menu entry, asked once", code, stderr, st)
	}
}

// TestChangeProductStableFurtherBack checks that a product whose newest page
// of releases has only pre-releases isn't said to have no other.
func TestChangeProductStableFurtherBack(t *testing.T) {
	w := installWorld(t)
	files := func(id int64) []githubtest.Asset {
		return []githubtest.Asset{{ID: id, Name: "app-linux-amd64", Data: []byte(script1)}}
	}
	releases := []githubtest.Release{{ID: 1, TagName: "v1.0", PublishedAt: testNow, Assets: files(1)}}
	for i := range int64(100) {
		releases = append(releases, githubtest.Release{ID: 1000 + i, TagName: fmt.Sprintf("lite-v2.%d", 200-i), Prerelease: i < 99, PublishedAt: testNow.Add(-time.Duration(i+1) * time.Hour), Assets: files(2000 + i)})
	}
	w.gh.AddRepo(githubtest.Repo{ID: 30, Owner: "o", Name: "app", Releases: releases})
	w.answer("1\n", "add", "o/app")
	code, stderr := w.answer("2\n1\n1\ny\n", "change", "app")
	if p := w.config().Programs[0]; code != exitOK || p.Product != "lite-" || p.Prereleases || strings.Contains(stderr, "only pre-releases") {
		t.Errorf("change = %d, %q, the program %+v; want lite's stable 2.101, with no question about pre-releases", code, stderr, p)
	}
	if _, st := w.installed("app"); st.Version != "2.101" {
		t.Errorf("installed %q, want 2.101", st.Version)
	}
}

// TestChangeNeedsFUSE checks that a package stays when the AppImage to
// replace it can't start and the user doesn't want what it needs.
func TestChangeNeedsFUSE(t *testing.T) {
	w := fuseWorld(t, "install")
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "app", Releases: []githubtest.Release{
		{ID: 51, TagName: "v1.0", PublishedAt: testNow, Assets: []githubtest.Asset{
			{ID: 511, Name: "app.x86_64.rpm", Data: []byte("app\t(none):1.0-1\tx86_64\n")},
			{ID: 512, Name: "app-x86_64.AppImage", Data: []byte(needsFUSE)},
		}},
	}})
	w.answer("", "add", "o/app")
	code, stderr := w.answer("1\n2\ny\nn\n", "change", "app")
	if p := w.config().Programs[0]; code != exitOK || !strings.HasPrefix(w.packages(), "app\t") || p.FilePattern != "app.x86_64.rpm" || !strings.Contains(stderr, "Nothing changed.") {
		t.Errorf("change = %d, %q, the packages %q, the program %+v; want nothing changed", code, stderr, w.packages(), p)
	}
	code, stderr = w.answer("1\n2\ny\ny\nn\n", "change", "app")
	if _, st := w.installed("app"); code != exitOK || st.Command == "" || w.packages() != "" {
		t.Errorf("change = %d, %q, recorded %+v; want the AppImage", code, stderr, st)
	}
}
