package main

import (
	"archive/tar"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/store"
)

const script1, script2 = "#!/bin/sh\necho 1\n", "#!/bin/sh\necho 2\n"

// installWorld is a world with a program published as a single file.
func installWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.gh.AddRepo(githubtest.Repo{ID: 9, Owner: "o", Name: "tool", Releases: []githubtest.Release{
		{ID: 92, TagName: "v2.0", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 920, Name: "tool-linux-amd64", Data: []byte(script2)}}},
		{ID: 91, TagName: "v1.0", PublishedAt: testNow.Add(-24 * time.Hour), Assets: []githubtest.Asset{{ID: 910, Name: "tool-linux-amd64", Data: []byte(script1)}}},
	}})
	w.gh.AddRepo(githubtest.Repo{ID: 8, Owner: "o", Name: "old", Releases: []githubtest.Release{
		{ID: 81, TagName: "v1.0", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 810, Name: "old-linux-amd64", Data: []byte(script1), NoDigest: true}}},
	}})
	w.gh.AddRepo(githubtest.Repo{ID: 7, Owner: "o", Name: "page", Releases: []githubtest.Release{
		{ID: 71, TagName: "v1.0", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 710, Name: "page-linux-amd64", Data: []byte("<html>")}}},
	}})
	w.vars["PATH"] = w.dirs().Bin
	return w
}

// put writes a file in the home folder that can be run, and returns its path.
func (w *world) put(path, body string) string {
	w.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		w.t.Fatal(err)
	}
	return path
}

func (w *world) installed(program string) (body string, st store.ProgramState) {
	w.t.Helper()
	s, _, err := store.LoadState(w.dirs())
	if err != nil {
		w.t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(w.dirs().Bin, program))
	st, _ = s.Program(program)
	return string(data), st
}

func TestAddInstalls(t *testing.T) {
	tests := []struct {
		name        string
		repo        string
		there       string // what has the command's name already
		person      bool
		yes         bool
		stdin       string
		wantCode    int
		wantBody    string
		wantVersion string
		wantStderr  string
	}{
		{"a person isn't asked", "o/tool", "", true, false, "", exitOK, script2, "2.0", "Installed tool 2.0 as "},
		{"--yes", "o/tool", "", false, true, "", exitOK, script2, "2.0", "Installed tool 2.0 as "},
		{"a script", "o/tool", "", false, false, "", exitOK, script2, "2.0", "Installed tool 2.0 as "},
		{"no digest", "o/old", "", false, true, "", exitOK, script1, "1.0", "(no digest)"},
		{"not a program", "o/page", "", false, true, "", exitFailure, "", "", "it isn't a program"},
		{"the newest is there", "o/tool", script2, true, false, "", exitOK, script2, "2.0", "tool 2.0 is already installed"},
		{"an older one is there, updated", "o/tool", script1, false, true, "", exitOK, script2, "2.0", "tool 1.0 is already installed"},
		{"the user's own file, replaced", "o/tool", "mine", true, false, "y\n", exitOK, script2, "2.0", "Replace it?"},
		{"the user's own file, kept", "o/tool", "mine", true, false, "\n", exitOK, "mine", "", "Not installed."},
		{"the user's own file, --yes still asks", "o/tool", "mine", true, true, "n\n", exitOK, "mine", "", "Replace it?"},
		{"the user's own file, nobody to ask", "o/tool", "mine", false, true, "", exitSkipped, "mine", "", "needs a person"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := installWorld(t)
			w.person, w.stdin = tt.person, tt.stdin
			program := strings.TrimPrefix(tt.repo, "o/")
			if tt.there != "" {
				w.put(filepath.Join(w.dirs().Bin, program), tt.there)
			}
			args := []string{"add", tt.repo}
			if tt.yes {
				args = append(args, "--yes")
			}
			code, _, stderr := w.run(args...)
			if code != tt.wantCode || !strings.Contains(stderr, tt.wantStderr) {
				t.Errorf("add = %d, %q; want %d and %q", code, stderr, tt.wantCode, tt.wantStderr)
			}
			body, st := w.installed(program)
			if body != tt.wantBody || st.Version != tt.wantVersion {
				t.Errorf("installed %q, recorded %q; want %q, %q", body, st.Version, tt.wantBody, tt.wantVersion)
			}
			if n := len(w.config().Programs); n != 1 {
				t.Errorf("%d programs tracked, want 1", n)
			}
		})
	}
}

// TestAddHiding checks that a program is never installed under a name that
// would hide another command.
func TestAddHiding(t *testing.T) {
	setup := func(t *testing.T) *world {
		w := installWorld(t)
		usr := filepath.Join(t.TempDir(), "usr")
		w.put(filepath.Join(usr, "tool"), "the distribution's")
		w.put(filepath.Join(usr, "other"), "another")
		w.vars["PATH"] = w.dirs().Bin + ":" + usr
		return w
	}
	t.Run("--yes only reports", func(t *testing.T) {
		w := setup(t)
		code, _, stderr := w.run("add", "o/tool", "--yes")
		if body, _ := w.installed("tool"); code != exitOK || body != "" || !strings.Contains(stderr, "Only report new versions") {
			t.Errorf("add = %d, %q, installed %q; want it only tracked", code, stderr, body)
		}
	})
	t.Run("a person takes another name", func(t *testing.T) {
		w := setup(t)
		w.person, w.stdin = true, "2\nother\nmytool\n"
		code, _, stderr := w.run("add", "o/tool")
		if body, st := w.installed("mytool"); code != exitOK || body != script2 || st.Version != "2.0" || !strings.Contains(stderr, "That would hide") {
			t.Errorf("add = %d, %q, installed %q; want it as mytool", code, stderr, body)
		}
		if got := w.config().Programs[0].Name; got != "mytool" {
			t.Errorf("tracked as %q, want mytool", got)
		}
	})
}

// TestInstalledShown checks list, check, info and remove with a program
// installed.
func TestInstalledShown(t *testing.T) {
	w := installWorld(t)
	w.mustAdd("tool")
	for _, args := range [][]string{{"pin", "tool", "1.0"}, {"unpin", "tool"}} {
		if code, _, stderr := w.run(args...); code != exitOK {
			t.Fatalf("%v = %d, %q", args, code, stderr)
		}
	}
	if code, out, _ := w.run("check"); code != exitUpdates || out != "tool\t1.0\t2.0\tupdate\n" {
		t.Errorf("check = %d, %q; want an update", code, out)
	}
	if code, out, _ := w.run("list"); code != exitOK || !strings.HasPrefix(out, "tool\to/tool\t1.0\t2.0\t") {
		t.Errorf("list = %d, %q; want the installed version", code, out)
	}
	command := filepath.Join(w.dirs().Bin, "tool")
	if code, out, _ := w.run("info", "tool"); code != exitOK || !strings.Contains(out, "Installed\t1.0") || !strings.Contains(out, "Command\t"+command) {
		t.Errorf("info = %d, %q; want what's installed", code, out)
	}
	w.person, w.stdin = true, "2\n"
	if code, _, stderr := w.run("remove", "tool"); code != exitOK || !strings.Contains(stderr, "The program is still at "+command) {
		t.Errorf("remove = %d, %q; want where the program is", code, stderr)
	}
	if body, _ := w.installed("tool"); body != script1 {
		t.Errorf("after remove the program is %q, want it left", body)
	}
}

// elfHeader is a static x86_64 program, as far as relup looks; appImage
// marks it as an AppImage.
func elfHeader(appImage bool) []byte {
	h := make([]byte, 64)
	copy(h, "\x7fELF\x02\x01\x01")
	if appImage {
		copy(h[8:], "AI\x02")
	}
	h[16], h[18], h[20], h[52] = 2, 62, 1, 64 // ET_EXEC, EM_X86_64, version, header size
	return h
}

func tarOf(t *testing.T, program string, data []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	if err := w.WriteHeader(&tar.Header{Name: program, Mode: 0o755, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func (w *world) addRelease(id int64, repo, file string, data []byte) {
	w.gh.AddRepo(githubtest.Repo{ID: id, Owner: "o", Name: repo, Releases: []githubtest.Release{
		{ID: id * 10, TagName: "v1.0", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: id * 100, Name: file, Data: data}}},
	}})
}

// TestAddNamed checks that a program is named after itself, not after its
// repository.
func TestAddNamed(t *testing.T) {
	tests := []struct {
		name, repo string
		want       string // the program's name
	}{
		{"from the file", "desktop", "zen"},
		{"from inside the archive", "ripgrep", "rg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := installWorld(t)
			w.addRelease(30, "desktop", "zen-x86_64.AppImage", elfHeader(true))
			w.addRelease(31, "ripgrep", "ripgrep-1.0-x86_64-linux.tar", tarOf(t, "ripgrep-1.0/rg", elfHeader(false)))
			code, _, stderr := w.run("add", "o/"+tt.repo)
			if ps := w.config().Programs; code != exitOK || len(ps) != 1 || ps[0].Name != tt.want {
				t.Fatalf("add = %d, %q, tracked %+v; want %s", code, stderr, ps, tt.want)
			}
			if body, _ := w.installed(tt.want); body == "" {
				t.Errorf("%s isn't installed; %q", tt.want, stderr)
			}
		})
	}
}

// TestAddArchiveFails checks that an archive with no program in it isn't
// added.
func TestAddArchiveFails(t *testing.T) {
	w := installWorld(t)
	w.addRelease(31, "tool2", "tool2-1.0-linux.tar", tarOf(t, "README", []byte("x")))
	code, _, stderr := w.run("add", "o/tool2", "--yes")
	if code != exitFailure || !strings.Contains(stderr, "no program in it") || len(w.config().Programs) != 0 {
		t.Errorf("add = %d, %q, tracked %+v; want it refused, not tracked", code, stderr, w.config().Programs)
	}
}

func TestAddMenu(t *testing.T) {
	for _, tt := range []struct {
		name, stdin string
		wantMenu    string
	}{
		{"yes", "y\n", "yes"},
		{"no", "n\n", "no"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := installWorld(t)
			w.addRelease(30, "desktop", "zen-x86_64.AppImage", elfHeader(true))
			w.person, w.stdin = true, tt.stdin
			code, _, stderr := w.run("add", "o/desktop")
			if code != exitOK || !strings.Contains(stderr, "Add zen to the applications menu?") || !strings.Contains(stderr, "Installed zen 1.0") {
				t.Fatalf("add = %d, %q", code, stderr)
			}
			if got := w.config().Programs[0].Menu; got != tt.wantMenu {
				t.Errorf("the choice saved is %q, want %q", got, tt.wantMenu)
			}
			entry, err := os.ReadFile(filepath.Join(w.dirs().DataHome, "applications", "relup-zen.desktop"))
			if (err == nil) != (tt.wantMenu == "yes") {
				t.Errorf("the entry = %q, %v", entry, err)
			}
			if _, st := w.installed("zen"); (st.Menu.Path != "") != (tt.wantMenu == "yes") {
				t.Errorf("recorded %+v", st.Menu)
			}
		})
	}
	t.Run("a program for the terminal isn't asked about", func(t *testing.T) {
		w := installWorld(t)
		w.person = true
		if code, _, stderr := w.run("add", "o/tool"); code != exitOK || strings.Contains(stderr, "applications menu") {
			t.Errorf("add = %d, %q; want no menu question", code, stderr)
		}
	})
}

// TestAddNoDowngrade checks that a newer copy that's there stays.
func TestAddNoDowngrade(t *testing.T) {
	w := newWorld(t)
	beta := "#!/bin/sh\necho 3 beta\n"
	w.gh.AddRepo(githubtest.Repo{ID: 9, Owner: "o", Name: "tool", Releases: []githubtest.Release{
		{ID: 93, TagName: "v3.0-beta.1", Prerelease: true, PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 930, Name: "tool-linux-amd64", Data: []byte(beta)}}},
		{ID: 92, TagName: "v2.0", PublishedAt: testNow.Add(-24 * time.Hour), Assets: []githubtest.Asset{{ID: 920, Name: "tool-linux-amd64", Data: []byte(script2)}}},
	}})
	w.vars["PATH"] = w.dirs().Bin
	w.put(filepath.Join(w.dirs().Bin, "tool"), beta)
	code, _, stderr := w.run("add", "o/tool", "--yes")
	if body, st := w.installed("tool"); body != beta || st.Version != "3.0-beta.1" {
		t.Errorf("add --yes = %d, %q; the program is %q, recorded %q; want 3.0-beta.1 left alone", code, stderr, body, st.Version)
	}
}

// TestAddPathSlash checks a PATH that has ~/.local/bin/ with a slash.
func TestAddPathSlash(t *testing.T) {
	w := installWorld(t)
	w.vars["PATH"] = w.dirs().Bin + "/"
	if _, _, stderr := w.run("add", "o/tool", "--yes"); strings.Contains(stderr, "isn't in your PATH") {
		t.Errorf("add with ~/.local/bin/ in PATH says %q", stderr)
	}
}

// TestAddOwnName checks that a program in an archive keeps its whole name.
func TestAddOwnName(t *testing.T) {
	for _, tt := range []struct{ repo, file, inside, want string }{
		{"cargo-release", "cargo-release-v1.0-x86_64-unknown-linux-gnu.tar", "cargo-release", "cargo-release"},
		{"binaryen", "binaryen-1.0-x86_64-linux.tar", "binaryen-1.0/wasm-opt", "wasm-opt"},
	} {
		w := installWorld(t)
		w.addRelease(40, tt.repo, tt.file, tarOf(t, tt.inside, elfHeader(false)))
		code, _, stderr := w.run("add", "o/"+tt.repo, "--yes")
		if ps := w.config().Programs; code != exitOK || len(ps) != 1 || ps[0].Name != tt.want {
			t.Errorf("add %s = %d, %q; want it called %s", tt.repo, code, stderr, tt.want)
		}
	}
}

// TestAddOwnNameHidden checks that cargo-release isn't taken for cargo.
func TestAddOwnNameHidden(t *testing.T) {
	w := installWorld(t)
	usr := filepath.Join(t.TempDir(), "usr")
	w.put(filepath.Join(usr, "cargo"), "the distribution's")
	w.vars["PATH"] = w.dirs().Bin + ":" + usr
	w.addRelease(40, "cargo-release", "cargo-release-v1.0-x86_64-unknown-linux-gnu.tar", tarOf(t, "cargo-release", elfHeader(false)))
	code, _, stderr := w.run("add", "o/cargo-release", "--yes")
	if body, _ := w.installed("cargo-release"); body == "" {
		t.Errorf("add = %d, %q; want cargo-release installed", code, stderr)
	}
}

// TestAddAgain checks that add installs a program that is tracked but isn't
// installed, without asking, and nothing else that is tracked.
func TestAddAgain(t *testing.T) {
	w := installWorld(t)
	w.addOnly("o/tool")
	code, stderr := w.answer("", "add", "o/tool")
	if body, st := w.installed("tool"); code != exitOK || body != script2 || st.Version != "2.0" || strings.Contains(stderr, "[y/N]") {
		t.Errorf("add of a tracked program = %d, %q, installed %q; want 2.0, with no question", code, stderr, body)
	}
	if n := len(w.config().Programs); n != 1 {
		t.Errorf("%d programs tracked, want 1", n)
	}
	if code, stderr := w.answer("", "add", "o/tool"); code != exitFailure || !strings.Contains(stderr, "already tracked as tool") {
		t.Errorf("add of an installed program = %d, %q; want it refused", code, stderr)
	}

	usr := filepath.Join(t.TempDir(), "usr")
	w.put(filepath.Join(usr, "old"), "the distribution's")
	w.vars["PATH"] += ":" + usr
	w.mustAdd("old")
	if code, stderr := w.answer("", "add", "o/old"); code != exitFailure || !strings.Contains(stderr, "already tracked as old") {
		t.Errorf("add of a program that is only reported = %d, %q; want it refused", code, stderr)
	}
}

// TestAddAgainPackage checks add after a no to dnf.
func TestAddAgainPackage(t *testing.T) {
	w := packageWorld(t, "", "refuse")
	w.answer("", "add", "o/send")
	w.put(filepath.Join(w.home, "dnf"), "install")
	code, stderr := w.answer("", "add", "o/send")
	if _, st := w.installed("send"); code != exitOK || st.Version != "1.19.1" || strings.Contains(stderr, "[y/N]") {
		t.Errorf("add after a no to dnf = %d, %q, recorded %+v; want it installed", code, stderr, st)
	}
}

// TestAddStableFurtherBack checks a program whose newest page of releases has
// only pre-releases, as PCSX2's has: its stable release is found.
func TestAddStableFurtherBack(t *testing.T) {
	w := installWorld(t)
	var releases []githubtest.Release
	for i := range int64(101) {
		releases = append(releases, githubtest.Release{ID: 1000 + i, TagName: fmt.Sprintf("v2.9.%d", 200-i), Prerelease: i < 100, PublishedAt: testNow.Add(-time.Duration(i) * time.Hour),
			Assets: []githubtest.Asset{{ID: 2000 + i, Name: "emu-linux-amd64", Data: []byte(script1)}}})
	}
	w.gh.AddRepo(githubtest.Repo{ID: 30, Owner: "o", Name: "emu", Releases: releases})
	code, stderr := w.answer("", "add", "o/emu")
	if _, st := w.installed("emu"); code != exitOK || st.Version != "2.9.100" || strings.Contains(stderr, "pre-releases") || w.config().Programs[0].Prereleases {
		t.Errorf("add = %d, %q, installed %q; want the stable 2.9.100, with no question", code, stderr, st.Version)
	}
}

// fuseWorld is a system without the library libfuse.so.2, with a program zen
// whose AppImage needs it.
func fuseWorld(t *testing.T, dnf string) *world {
	t.Helper()
	w := packageWorld(t, "", dnf)
	w.vars["PATH"] = w.dirs().Bin
	w.libs = filepath.Join(w.home, "libs")
	sudo, err := w.tools.Path("sudo")
	if err != nil {
		t.Fatal(err)
	}
	w.put(filepath.Join(filepath.Dir(sudo), "fusermount"), "#!/bin/sh\n")
	w.release(30, "zen", "1.0", "zen-x86_64.AppImage", needsFUSE)
	return w
}

var needsFUSE = string(elfHeader(true)) + "error loading libfuse.so.2"

// TestAddNeedsFUSE checks that an AppImage that can't start without a package
// is installed only once the package is.
func TestAddNeedsFUSE(t *testing.T) {
	const question = "zen 1.0 needs the package fuse-libs to start. Install it? [y/N] "
	for _, tt := range []struct {
		name, stdin, dnf string
		person           bool
		file             string
		there            bool // the library is
		wantCode         int
		wantInstalled    bool
		wantDNF          bool
		wantStderr       string
	}{
		{"yes", "y\nn\n", "install", true, needsFUSE, false, exitOK, true, true, question},
		{"no", "n\n", "install", true, needsFUSE, false, exitOK, false, false, "zen 1.0 wasn't installed: it needs the package fuse-libs."},
		{"no to dnf", "y\n", "refuse", true, needsFUSE, false, exitFailure, false, true, "zen 1.0 wasn't installed: it needs the package fuse-libs: "},
		{"a script", "", "install", false, needsFUSE, false, exitSkipped, false, false, "installing it needs a person"},
		{"the library is there", "n\n", "install", true, needsFUSE, true, exitOK, true, false, "Installed zen"},
		{"not needed", "n\n", "install", true, string(elfHeader(true)) + "libfuse", false, exitOK, true, false, "Installed zen"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := fuseWorld(t, tt.dnf)
			w.release(30, "zen", "1.0", "zen-x86_64.AppImage", tt.file)
			if tt.there {
				w.put(filepath.Join(w.libs, "libfuse.so.2"), "")
			}
			var code int
			var stderr string
			if tt.person {
				code, stderr = w.answer(tt.stdin, "add", "o/zen")
			} else {
				code, _, stderr = w.run("add", "o/zen", "--yes")
			}
			body, st := w.installed("zen")
			if code != tt.wantCode || !strings.Contains(stderr, tt.wantStderr) || strings.Contains(stderr, "dnf5 install") != tt.wantDNF {
				t.Errorf("add = %d, %q; want %d, %q, dnf run: %v", code, stderr, tt.wantCode, tt.wantStderr, tt.wantDNF)
			}
			if (body != "") != tt.wantInstalled || (st.Version != "") != tt.wantInstalled || len(w.config().Programs) != 1 {
				t.Errorf("installed %v, recorded %+v; want %v, and it tracked", body != "", st, tt.wantInstalled)
			}
		})
	}
}

// TestAddAgainNeedsFUSE checks that add offers the package again after a no.
func TestAddAgainNeedsFUSE(t *testing.T) {
	w := fuseWorld(t, "install")
	w.answer("n\n", "add", "o/zen")
	code, stderr := w.answer("y\nn\n", "add", "o/zen")
	if _, st := w.installed("zen"); code != exitOK || st.Version != "1.0" {
		t.Errorf("add again = %d, %q, recorded %+v; want it installed", code, stderr, st)
	}
}

// TestAddNeedsFusermount checks a system without the program the library
// runs, which another package has.
func TestAddNeedsFusermount(t *testing.T) {
	w := fuseWorld(t, "install")
	fusermount, err := w.tools.Path("fusermount")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(fusermount); err != nil {
		t.Fatal(err)
	}
	code, stderr := w.answer("y\nn\n", "add", "o/zen")
	if _, st := w.installed("zen"); code != exitOK || st.Version != "1.0" || !strings.Contains(stderr, "zen 1.0 needs the packages fuse-libs and fuse to start. Install them?") {
		t.Errorf("add = %d, %q, recorded %+v; want both packages asked for", code, stderr, st)
	}
}
