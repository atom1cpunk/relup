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
func copyWorld(t *testing.T) (w *world, usr string) {
	t.Helper()
	w = installWorld(t)
	w.fakeTools(toolPackage, "install")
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

// TestAddElsewhere checks that add leaves a program alone that is installed
// outside relup: it isn't tracked, and relup says how to switch. After that,
// add installs GitHub's.
func TestAddElsewhere(t *testing.T) {
	for _, tt := range []struct {
		name  string
		owned bool
		args  []string
		want  string // after the path
	}{
		{"a package", true, nil, " (package tool-pkg 1.0-2.fc45). To use GitHub's, uninstall it with 'sudo dnf remove tool-pkg', then add it again"},
		{"a package, --yes", true, []string{"--yes"}, " (package tool-pkg 1.0-2.fc45). To use GitHub's, uninstall it with 'sudo dnf remove tool-pkg', then add it again"},
		{"no package", false, nil, ". To use GitHub's, remove that one, then add it again"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, usr := copyWorld(t)
			if !tt.owned {
				w.setOwners("")
			}
			args := append([]string{"add", "o/tool"}, tt.args...)
			code, stderr := w.answer("", args...)
			if want := "tool is already installed, as " + usr + "/tool" + tt.want; code != exitFailure || !strings.Contains(stderr, want) {
				t.Errorf("add = %d, %q; want exit 1, %q", code, stderr, want)
			}
			if n := len(w.config().Programs); n != 0 || w.packages() != toolPackage {
				t.Errorf("%d programs tracked, packages %q; want nothing changed", n, w.packages())
			}
			if err := os.Remove(filepath.Join(usr, "tool")); err != nil {
				t.Fatal(err)
			}
			code, stderr = w.answer("", args...)
			if body, _ := w.installed("tool"); code != exitOK || body != script2 {
				t.Errorf("add once it's gone = %d, %q, the program is %q; want 2.0", code, stderr, body)
			}
		})
	}
}

// TestAddElsewhereArchive checks the same for a program in an archive, whose
// name is known only after the download.
func TestAddElsewhereArchive(t *testing.T) {
	w, usr := copyWorld(t)
	w.addRelease(41, "arc", "arc-v2.0-x86_64-unknown-linux-gnu.tar", tarOf(t, "arc", elfHeader(false)))
	w.setOwners(w.put(filepath.Join(usr, "arc"), "the distribution's") + "\ttool-pkg\n")
	code, stderr := w.answer("", "add", "o/arc")
	if body, _ := w.installed("arc"); code != exitFailure || body != "" || len(w.config().Programs) != 0 || !strings.Contains(stderr, "arc is already installed") {
		t.Errorf("add = %d, %q, the program is %q; want it refused", code, stderr, body)
	}
}

// TestAddElsewherePackage checks that a command of the distribution's doesn't
// stop a project's own package: the package tool sees to that.
func TestAddElsewherePackage(t *testing.T) {
	w := packageWorld(t, olderPackage, "install")
	usr := filepath.Join(t.TempDir(), "usr")
	w.vars["PATH"] = w.dirs().Bin + ":" + usr
	w.setOwners(w.put(filepath.Join(usr, "send"), "the distribution's") + "\tsend_app\n")
	code, stderr := w.answer("", "add", "o/send")
	if _, st := w.installed("send"); code != exitOK || st.Package != "send_app" || w.packages() != thisPackage {
		t.Errorf("add = %d, %q, recorded %+v, packages %q; want the package updated", code, stderr, st, w.packages())
	}
}

// TestAddElsewhereTracked checks add for a program that is tracked but only
// reported, as 0.5.0-alpha.1 tracked one the distribution had installed.
func TestAddElsewhereTracked(t *testing.T) {
	w, usr := copyWorld(t)
	path := w.vars["PATH"]
	w.vars["PATH"] = w.dirs().Bin
	w.addOnly("o/tool")
	w.answer("3\n", "change", "tool")
	w.vars["PATH"] = path
	code, stderr := w.answer("", "add", "o/tool")
	if body, _ := w.installed("tool"); code != exitFailure || body != "" || !w.config().Programs[0].ReportOnly || !strings.Contains(stderr, "sudo dnf remove tool-pkg") {
		t.Errorf("add = %d, %q, the program is %q; want it refused", code, stderr, body)
	}
	if code, out, _ := w.run("check"); code != exitOK || out != "tool\t-\t2.0\tunknown\n" {
		t.Errorf("check = %d, %q; want nothing said about the distribution's", code, out)
	}
	if err := os.Remove(filepath.Join(usr, "tool")); err != nil {
		t.Fatal(err)
	}
	code, stderr = w.answer("", "add", "o/tool")
	if body, _ := w.installed("tool"); code != exitOK || body != script2 || w.config().Programs[0].ReportOnly {
		t.Errorf("add once it's gone = %d, %q, the program is %q; want 2.0", code, stderr, body)
	}
}

// TestInfoOrigin checks that info says what installed a package.
func TestInfoOrigin(t *testing.T) {
	w := packageWorld(t, thisPackage, "refuse")
	w.setOrigin("fedora")
	w.mustAdd("send")
	if code, out, _ := w.run("info", "send"); code != exitOK || !strings.Contains(out, "Installed by\tdnf from \"fedora\"\n") {
		t.Errorf("info = %d, %q; want where the package is from", code, out)
	}
}
