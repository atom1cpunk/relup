package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const toolPackage = "tool-pkg\t(none):1.0-2.fc45\tx86_64\n"

// copyWorld is installWorld with tool 1.0 installed as the package tool-pkg;
// usr is the folder it's in.
func copyWorld(t *testing.T, dnf string) (w *world, usr string) {
	t.Helper()
	w = installWorld(t)
	w.fakeTools(toolPackage, dnf)
	usr = filepath.Join(t.TempDir(), "usr")
	w.put(filepath.Join(usr, "tool"), "the distribution's")
	w.vars["PATH"] += ":" + usr
	w.setOwners(filepath.Join(usr, "tool") + "\ttool-pkg\n")
	return w, usr
}

func (w *world) setOwners(lines string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.home, "owners"), []byte(lines), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) setOrigin(repo string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.home, "origin"), []byte(repo+"\n"), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// TestAddCopy checks what add does about a program that is installed as a
// package of the system's.
func TestAddCopy(t *testing.T) {
	tests := []struct {
		name, repo, stdin, dnf string
		yes                    bool
		wantCode               int
		wantBody, wantPackages string
		wantReportOnly         bool
		wantStderr             string
	}{
		{"kept", "o/tool", "1\n", "install", false, exitOK, "", toolPackage, true, "tool 1.0 is already installed, as the package tool-pkg. GitHub has 2.0."},
		{"--yes keeps it", "o/tool", "", "install", true, exitOK, "", toolPackage, true, "Added tool (o/tool): 1.0 stays, new versions are only reported."},
		{"replaced", "o/tool", "2\n", "install", false, exitOK, script2, "", false, "Updated tool from 1.0 to 2.0."},
		{"no to dnf", "o/tool", "2\n", "refuse", false, exitFailure, "", toolPackage, true, "tool wasn't removed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, _ := copyWorld(t, tt.dnf)
			args := []string{"add", tt.repo}
			if tt.yes {
				args = append(args, "--yes")
			}
			code, stderr := w.answer(tt.stdin, args...)
			body, st := w.installed("tool")
			if code != tt.wantCode || body != tt.wantBody || w.packages() != tt.wantPackages || !strings.Contains(stderr, tt.wantStderr) {
				t.Errorf("add = %d, %q, the program is %q, packages %q; want %d, %q, %q, %q", code, stderr, body, w.packages(), tt.wantCode, tt.wantStderr, tt.wantBody, tt.wantPackages)
			}
			if got := w.config().Programs[0].ReportOnly; got != tt.wantReportOnly {
				t.Errorf("only reported: %v, want %v", got, tt.wantReportOnly)
			}
			if st.Package != "" || (st.Command != "") != (tt.wantBody != "") {
				t.Errorf("recorded %+v; want only what %s installed", st, name)
			}
		})
	}
}

// TestAddCopyBadFile checks that the package stays when the file to replace
// it with is no program.
func TestAddCopyBadFile(t *testing.T) {
	w, usr := copyWorld(t, "install")
	page := w.put(filepath.Join(usr, "page"), "the distribution's")
	w.setOwners(page + "\ttool-pkg\n")
	code, stderr := w.answer("2\n", "add", "o/page")
	if code != exitFailure || w.packages() != toolPackage || strings.Contains(stderr, "dnf5") {
		t.Errorf("add = %d, %q, packages %q; want the package left alone", code, stderr, w.packages())
	}
}

// TestCopyTwice checks that replacing isn't offered when another copy would
// be left, or a file is in the way.
func TestCopyTwice(t *testing.T) {
	for _, where := range []string{"PATH", "~/.local/bin"} {
		t.Run(where, func(t *testing.T) {
			w, _ := copyWorld(t, "install")
			dir := w.dirs().Bin
			if where == "PATH" {
				dir = filepath.Join(t.TempDir(), "local")
				w.vars["PATH"] += ":" + dir
			}
			w.put(filepath.Join(dir, "tool"), "another")
			code, stderr := w.answer("", "add", "o/tool")
			if code != exitOK || strings.Contains(stderr, "Replace it") || !strings.Contains(stderr, "tool 1.0 is already installed") {
				t.Errorf("add = %d, %q; want no offer to replace it", code, stderr)
			}
		})
	}
}

// TestCopyShown checks that list, check and info show the version of the
// system's copy as it is now, and that update and remove leave it alone.
func TestCopyShown(t *testing.T) {
	w, _ := copyWorld(t, "install")
	w.mustAdd("tool")
	if code, out, _ := w.run("list"); code != exitOK || !strings.HasPrefix(out, "tool\to/tool\t1.0\t2.0\t") {
		t.Errorf("list = %d, %q; want 1.0", code, out)
	}
	if code, out, _ := w.run("check"); code != exitUpdates || out != "tool\t1.0\t2.0\tupdate\n" {
		t.Errorf("check = %d, %q; want 2.0 reported", code, out)
	}
	if code, out, _ := w.run("info", "tool"); code != exitOK || !strings.Contains(out, "Installed\t1.0\n") || !strings.Contains(out, "Package\ttool-pkg 1.0-2.fc45\n") {
		t.Errorf("info = %d, %q; want the package", code, out)
	}
	if code, _, stderr := w.run("update", "tool", "--yes"); code != exitOK || w.packages() != toolPackage {
		t.Errorf("update = %d, %q, packages %q; want nothing done", code, stderr, w.packages())
	}

	w.setPackages(strings.Replace(toolPackage, "1.0", "2.0", 1))
	if code, out, _ := w.run("check"); code != exitOK || out != "tool\t2.0\t2.0\tcurrent\n" {
		t.Errorf("check after the system's update = %d, %q; want it current", code, out)
	}
	if code, stderr := w.answer("y\n", "remove", "tool"); code != exitOK || w.packages() == "" {
		t.Errorf("remove = %d, %q; want the package left", code, stderr)
	}
}

// TestChangeCopy checks replacing the system's copy later.
func TestChangeCopy(t *testing.T) {
	tests := []struct {
		name, stdin, dnf       string
		wantCode               int
		wantBody, wantPackages string
	}{
		{"yes", "5\ny\n", "install", exitOK, script2, ""},
		{"no", "5\nn\n", "install", exitOK, "", toolPackage},
		{"no to dnf", "5\ny\n", "refuse", exitFailure, "", toolPackage},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, _ := copyWorld(t, tt.dnf)
			w.mustAdd("tool")
			code, stderr := w.answer(tt.stdin, "change", "tool")
			if body, _ := w.installed("tool"); code != tt.wantCode || body != tt.wantBody || w.packages() != tt.wantPackages {
				t.Errorf("change = %d, %q, the program is %q, packages %q; want %d, %q, %q", code, stderr, body, w.packages(), tt.wantCode, tt.wantBody, tt.wantPackages)
			}
			if got, want := w.config().Programs[0].ReportOnly, tt.wantBody == ""; got != want {
				t.Errorf("only reported: %v, want %v", got, want)
			}
		})
	}
}

// TestChangeCopyArchive checks replacing a copy with a program from an
// archive, which keeps the copy's name.
func TestChangeCopyArchive(t *testing.T) {
	w, usr := copyWorld(t, "install")
	w.addRelease(41, "arc", "arc-v2.0-x86_64-unknown-linux-gnu.tar", tarOf(t, "arc", elfHeader(false)))
	w.setOwners(w.put(filepath.Join(usr, "arc"), "the distribution's") + "\ttool-pkg\n")
	w.mustAdd("arc")
	code, stderr := w.answer("5\ny\n", "change", "arc")
	if body, _ := w.installed("arc"); code != exitOK || body != string(elfHeader(false)) || w.packages() != "" {
		t.Errorf("change = %d, %q, packages %q; want arc replaced", code, stderr, w.packages())
	}
}

// TestCopyNewer checks that a copy newer than GitHub's version is never
// replaced, by add or by change.
func TestCopyNewer(t *testing.T) {
	const newer = "tool-pkg\t(none):3.0-1.fc45\tx86_64\n"
	w, _ := copyWorld(t, "install")
	w.setPackages(newer)
	if code, stderr := w.answer("", "add", "o/tool"); code != exitOK || strings.Contains(stderr, "Replace it") || !strings.Contains(stderr, "3.0 stays") {
		t.Errorf("add = %d, %q; want 3.0 kept without a question", code, stderr)
	}
	if code, stderr := w.answer("5\ny\n", "change", "tool"); code != exitOK || w.packages() != newer || !strings.Contains(stderr, "tool 3.0 is newer than GitHub's 2.0, so it stays.") {
		t.Errorf("change = %d, %q, packages %q; want 3.0 kept", code, stderr, w.packages())
	}
	if !w.config().Programs[0].ReportOnly {
		t.Error("new versions are installed from now on; want them only reported")
	}
}

// TestChangeCopyNamesVersion checks that the question says which version
// comes instead: with 2.0 skipped it's 1.0.
func TestChangeCopyNamesVersion(t *testing.T) {
	w, _ := copyWorld(t, "install")
	w.mustAdd("tool")
	w.run("skip", "tool", "2.0")
	if _, stderr := w.answer("5\nn\n", "change", "tool"); !strings.Contains(stderr, "install GitHub's 1.0?") {
		t.Errorf("change asked %q; want it to name 1.0", stderr)
	}
}

// TestAddCopyGone checks that add installs a program whose copy was kept and
// then removed by the user.
func TestAddCopyGone(t *testing.T) {
	w, usr := copyWorld(t, "install")
	w.mustAdd("tool")
	if err := os.Remove(filepath.Join(usr, "tool")); err != nil {
		t.Fatal(err)
	}
	code, stderr := w.answer("", "add", "o/tool")
	if body, _ := w.installed("tool"); code != exitOK || body != script2 || w.config().Programs[0].ReportOnly {
		t.Errorf("add = %d, %q, the program is %q; want 2.0 installed", code, stderr, body)
	}
}

// TestCopyRenamed checks that a copy is still found after its program got
// another name in relup.
func TestCopyRenamed(t *testing.T) {
	w, _ := copyWorld(t, "install")
	w.mustAdd("tool")
	w.answer("4\nmine\n", "change", "tool")
	if code, out, _ := w.run("check"); code != exitUpdates || out != "mine\t1.0\t2.0\tupdate\n" {
		t.Errorf("check = %d, %q; want 1.0 found", code, out)
	}
}

// TestInfoOrigin checks that info says what installed a package.
func TestInfoOrigin(t *testing.T) {
	w, _ := copyWorld(t, "install")
	w.setOrigin("fedora")
	w.mustAdd("tool")
	if code, out, _ := w.run("info", "tool"); code != exitOK || !strings.Contains(out, "Installed by\tdnf from \"fedora\"\n") {
		t.Errorf("info = %d, %q; want where the package is from", code, out)
	}
}
