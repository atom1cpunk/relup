package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	w.answer("1\ny\n", "add", "o/app") // app, not app-lite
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

// TestChangeName checks that the command, the menu entry and the records get
// the new name, that a later update and removal still find them, and that
// nothing is replaced.
func TestChangeName(t *testing.T) {
	w := installWorld(t)
	usr := filepath.Join(t.TempDir(), "usr")
	w.put(filepath.Join(usr, "browser"), "the distribution's")
	w.vars["PATH"] = w.dirs().Bin + ":" + usr
	w.addRelease(30, "desktop", "zen-x86_64.AppImage", elfHeader(true))
	w.mustAdd("desktop")
	w.mustAdd("tool")
	mine := w.put(filepath.Join(w.dirs().Bin, "mine"), "mine")

	if code, stderr := w.answer("4\nmine\n", "change", "zen"); code != exitFailure || !strings.Contains(stderr, "is there already") || w.config().Programs[0].Name != "zen" {
		t.Errorf("change to a file that's there = %d, %q; want it refused", code, stderr)
	}
	code, stderr := w.answer("4\ntool\nbrowser\nZed\n", "change", "zen")
	if code != exitOK || !strings.Contains(stderr, "another program is called tool") || !strings.Contains(stderr, "That would hide") || !strings.Contains(stderr, "zen is now called zed.") {
		t.Fatalf("change = %d, %q", code, stderr)
	}
	menu := filepath.Join(w.dirs().DataHome, "applications")
	body, st := w.installed("zed")
	if body == "" || st.Command != filepath.Join(w.dirs().Bin, "zed") || st.Menu.Path != filepath.Join(menu, "relup-zed.desktop") {
		t.Errorf("recorded %+v; want zed's command and menu entry", st)
	}
	entry, err := os.ReadFile(st.Menu.Path)
	if err != nil || !strings.Contains(string(entry), `Exec="`+st.Command+`"`) {
		t.Errorf("the menu entry is %q, %v; want it to start %s", entry, err, st.Command)
	}
	if code, stderr := w.answer("1\n", "remove", "zed"); code != exitOK {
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

// TestChangeUnhide checks the way out for a program that was only reported
// because its name would hide a command: another name, then installing it.
func TestChangeUnhide(t *testing.T) {
	w := installWorld(t)
	usr := filepath.Join(t.TempDir(), "usr")
	w.put(filepath.Join(usr, "tool"), "the distribution's")
	w.vars["PATH"] = w.dirs().Bin + ":" + usr
	w.mustAdd("tool")
	w.answer("5\n", "change", "tool")
	if code, stderr := w.answer("y\n", "update", "tool"); code != exitFailure || !strings.Contains(stderr, "'relup change tool' gives it another name") {
		t.Errorf("update = %d, %q; want it told how", code, stderr)
	}
	w.answer("4\nmytool\n", "change", "tool")
	code, stderr := w.answer("y\n", "update", "mytool")
	if body, _ := w.installed("mytool"); code != exitOK || body != script2 {
		t.Errorf("update = %d, %q, installed %q; want it as mytool", code, stderr, body)
	}
}
