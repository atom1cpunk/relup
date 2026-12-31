package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/store"
)

const itsOwn = "#!/bin/sh\necho its own update\n"

// kindsWorld has the program app at 1.0, and 2.0 released: a single file, one
// from an archive, or one in its folder. program is the program's path.
func kindsWorld(t *testing.T, kind string) (w *world, program string) {
	t.Helper()
	w = newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	w.releaseKind(kind, "1.0", script1)
	w.mustAdd("app")
	_, st := w.installed("app")
	program = st.Command
	if st.Folder.Path != "" {
		program = filepath.Join(st.Folder.Path, st.Folder.Program)
	}
	w.releaseKind(kind, "2.0", script2)
	return w, program
}

func (w *world) releaseKind(kind, v, body string) {
	w.t.Helper()
	a := githubtest.Asset{ID: int64(v[0]), Name: "app-linux-amd64", Data: []byte(body)}
	switch kind {
	case "archive":
		a.Name, a.Data = "app-linux-amd64.tar", tarWith(w.t, map[string]string{"app": body}, "app")
	case "folder":
		a.Name, a.Data = "app-linux-amd64.tar", tarWith(w.t, map[string]string{"app/app": body, "app/lib/data.bin": "data" + v}, "app/app", "app/lib/data.bin")
	}
	w.gh.AddRepo(githubtest.Repo{ID: 77, Owner: "o", Name: "app", Releases: []githubtest.Release{{ID: int64(v[0]), TagName: "v" + v, PublishedAt: testNow, Assets: []githubtest.Asset{a}}}})
}

func read(path string) string {
	data, _ := os.ReadFile(path)
	return string(data)
}

// starts2 reports whether the command of kindsWorld's app starts its 2.0.
func (w *world) starts2() bool {
	body := read(filepath.Join(w.dirs().Bin, "app"))
	return body == script2 || strings.Contains(body, "/app-2.0/")
}

// TestUpdatedItself checks that update leaves a program alone that updated
// itself, says so once, that its version isn't shown, and that change turns
// installing on again.
func TestUpdatedItself(t *testing.T) {
	for _, kind := range []string{"file", "archive", "folder"} {
		t.Run(kind, func(t *testing.T) {
			w, program := kindsWorld(t, kind)
			w.put(program, itsOwn)
			if code, out, _ := w.run("check"); code != exitOK || out != "app\t-\t2.0\tunknown\n" {
				t.Errorf("check = %d, %q; want its version not known", code, out)
			}
			code, _, stderr := w.run("update", "--yes")
			if code != exitOK || read(program) != itsOwn || !strings.Contains(stderr, "app updates itself: relup only reports new versions now.") {
				t.Errorf("update = %d, %q, the program is %q; want it left alone", code, stderr, read(program))
			}
			if code, _, stderr := w.run("update", "--yes"); code != exitOK || read(program) != itsOwn || strings.Contains(stderr, "updates itself") {
				t.Errorf("update again = %d, %q; want nothing more said", code, stderr)
			}
			if _, out, _ := w.run("info", "app"); !strings.Contains(out, "Installed\tupdated itself since 1.0\n") {
				t.Errorf("info says %q", out)
			}

			w.answer("3\n", "change", "app")
			w.person = false
			code, _, stderr = w.run("update")
			if _, st := w.installed("app"); code != exitOK || st.Version != "2.0" || !w.starts2() {
				t.Errorf("update after change = %d, %q, recorded %+v; want 2.0", code, stderr, st)
			}
			if dirs, _ := filepath.Glob(filepath.Join(w.dirs().Apps(), "*")); len(dirs) > 1 {
				t.Errorf("the folders are %q; want the old one gone", dirs)
			}
		})
	}
}

// TestUpdatedItselfRemoved checks that remove uninstalls such a program.
func TestUpdatedItselfRemoved(t *testing.T) {
	for _, kind := range []string{"file", "archive", "folder"} {
		w, program := kindsWorld(t, kind)
		w.put(program, itsOwn)
		w.run("update")
		code, _, stderr := w.run("remove", "app", "--yes")
		dirs, _ := filepath.Glob(filepath.Join(w.dirs().Apps(), "*"))
		if _, err := os.Lstat(program); code != exitOK || !os.IsNotExist(err) || len(dirs) > 0 {
			t.Errorf("%s: remove = %d, %q, the program: %v, folders %q; want them gone", kind, code, stderr, err, dirs)
		}
	}
}

// TestUpdatedItselfKnown checks that the version of a program that updated
// itself to a file of a release is known.
func TestUpdatedItselfKnown(t *testing.T) {
	w, program := kindsWorld(t, "file")
	w.put(program, script2)
	if code, out, _ := w.run("check"); code != exitOK || out != "app\t2.0\t2.0\tcurrent\n" {
		t.Errorf("check = %d, %q; want 2.0", code, out)
	}
	w.run("update")
	if code, out, _ := w.run("list"); code != exitOK || !strings.HasPrefix(out, "app\to/app\t2.0\t2.0\t") {
		t.Errorf("list = %d, %q; want 2.0", code, out)
	}
}

// TestUnchangedIsUpdated checks that a program that didn't change is updated,
// also one that only has other dates, as after restoring a backup.
func TestUnchangedIsUpdated(t *testing.T) {
	for _, kind := range []string{"file", "archive", "folder"} {
		w, program := kindsWorld(t, kind)
		if err := os.Chtimes(program, testNow, testNow); err != nil {
			t.Fatal(err)
		}
		code, _, stderr := w.run("update")
		if _, st := w.installed("app"); code != exitOK || st.Version != "2.0" {
			t.Errorf("%s: update = %d, %q, recorded %+v; want 2.0", kind, code, stderr, st)
		}
	}
}

// TestPinUpdatedItself checks that the version relup once installed isn't
// taken for the one that's there, and that a named one is installed.
func TestPinUpdatedItself(t *testing.T) {
	w, program := kindsWorld(t, "file")
	w.put(program, itsOwn)
	if code, _, stderr := w.run("pin", "app"); code != exitFailure || !strings.Contains(stderr, "its version isn't known") || w.config().Programs[0].Pinned != "" {
		t.Errorf("pin = %d, %q; want it refused", code, stderr)
	}
	if code, _, stderr := w.run("pin", "app", "2.0"); code != exitOK || read(program) != script2 {
		t.Errorf("pin 2.0 = %d, %q, the program is %q; want 2.0", code, stderr, read(program))
	}
}

// TestSomethingElse checks that what the user put at a program's command is
// replaced only after they said yes, which --yes doesn't, and that remove
// leaves it.
func TestSomethingElse(t *testing.T) {
	const mine = "#!/bin/sh\necho mine\n"
	for _, tt := range []struct {
		name, kind string
		link       bool
	}{
		{"a link for a file", "file", true},
		{"a link for a folder's", "folder", true},
		{"a script for a folder's", "folder", false},
	} {
		setup := func(t *testing.T) (*world, string) {
			w, _ := kindsWorld(t, tt.kind)
			command := filepath.Join(w.dirs().Bin, "app")
			if err := os.Remove(command); err != nil {
				t.Fatal(err)
			}
			if tt.link {
				if err := os.Symlink(w.put(filepath.Join(w.home, "mine"), mine), command); err != nil {
					t.Fatal(err)
				}
			} else {
				w.put(command, mine)
			}
			return w, command
		}
		t.Run(tt.name, func(t *testing.T) {
			w, command := setup(t)
			want := "app wasn't updated: ~/.local/bin/app was modified, so it was skipped. 'relup update app' asks what to do"
			if code, _, stderr := w.run("update", "--yes"); code != exitSkipped || read(command) != mine || !strings.Contains(stderr, want) {
				t.Errorf("update --yes = %d, %q, the command is %q; want exit 3, %q", code, stderr, read(command), want)
			}
			if code, stderr := w.answer("", "update", "--yes"); code != exitSkipped || read(command) != mine {
				t.Errorf("update --yes with a person = %d, %q, the command is %q; want it skipped", code, stderr, read(command))
			}
			if code, _, stderr := w.run("pin", "app", "2.0", "--yes"); code != exitSkipped || read(command) != mine {
				t.Errorf("pin = %d, %q, the command is %q; want it skipped", code, stderr, read(command))
			}
			if code, stderr := w.answer("n\n", "update", "app"); code != exitOK || read(command) != mine {
				t.Errorf("update, no = %d, %q, the command is %q; want it left", code, stderr, read(command))
			}
			if code, stderr := w.answer("4\nother\n", "change", "app"); code != exitFailure || read(command) != mine {
				t.Errorf("change = %d, %q, the command is %q; want it left", code, stderr, read(command))
			}
			if code, stderr := w.answer("y\n", "update", "app"); code != exitOK || !w.starts2() {
				t.Errorf("update, yes = %d, %q, the command is %q; want 2.0", code, stderr, read(command))
			}
		})
		t.Run(tt.name+", removed", func(t *testing.T) {
			w, command := setup(t)
			if code, _, stderr := w.run("remove", "app", "--yes"); code != exitOK || read(command) != mine {
				t.Errorf("remove = %d, %q, the command is %q; want it left", code, stderr, read(command))
			}
		})
	}
}

// TestOtherCommandName checks a command that was renamed when the settings
// couldn't be saved: nothing at the old name is replaced, and change makes the
// two agree again.
func TestOtherCommandName(t *testing.T) {
	w, _ := kindsWorld(t, "file")
	if err := os.Chmod(w.dirs().Config, 0o500); err != nil { //nolint:gosec // G302: a folder
		t.Fatal(err)
	}
	code, stderr := w.answer("4\nalt\n", "change", "app")
	if err := os.Chmod(w.dirs().Config, 0o700); err != nil { //nolint:gosec // G302: a folder
		t.Fatal(err)
	}
	if code != exitFailure || read(filepath.Join(w.dirs().Bin, "alt")) != script1 {
		t.Fatalf("change = %d, %q; want only the file renamed", code, stderr)
	}
	mine := w.put(filepath.Join(w.dirs().Bin, "app"), "mine")
	w.person = false
	if code, _, stderr := w.run("update", "--yes"); code != exitFailure || read(mine) != "mine" || !strings.Contains(stderr, "relup change app") {
		t.Errorf("update = %d, %q, the user's file is %q; want it left", code, stderr, read(mine))
	}
	if code, stderr := w.answer("4\nalt\n", "change", "app"); code != exitOK {
		t.Errorf("change again = %d, %q", code, stderr)
	}
	if code, _, stderr := w.run("update"); code != exitOK || read(filepath.Join(w.dirs().Bin, "alt")) != script2 || read(mine) != "mine" {
		t.Errorf("update after change = %d, %q; want alt updated and the user's file left", code, stderr)
	}
}

// TestRecordOfAnother checks that a new program doesn't get the record of one
// that had its name before the settings were reset or restored: what the user
// wouldn't have replaced is neither replaced nor removed later.
func TestRecordOfAnother(t *testing.T) {
	for _, tt := range []struct {
		name  string
		first bool // another program was tracked before it, so a backup is restored
	}{{"reset", false}, {"restored", true}} {
		t.Run(tt.name, func(t *testing.T) {
			w := installWorld(t)
			if tt.first {
				w.mustAdd("old")
			}
			w.mustAdd("tool")
			w.put(w.dirs().ConfigFile(), "{")
			w.addRelease(31, "other", "tool-linux-amd64", []byte(script1))
			code, stderr := w.answer("y\nn\n", "add", "o/other")
			if !strings.Contains(stderr, "Not installed.") {
				t.Fatalf("add = %d, %q; want the question about the file", code, stderr)
			}
			w.person = false
			for _, args := range [][]string{{"update", "--yes"}, {"update", "tool", "--yes"}, {"remove", "tool", "--yes"}} {
				code, _, stderr := w.run(args...)
				if body, _ := w.installed("tool"); body != script2 {
					t.Fatalf("%v = %d, %q, the other program is %q; want it left", args, code, stderr, body)
				}
			}
		})
	}
}

// TestAddAfterReset checks that a program relup installed is known again when
// the settings were lost, is updated, and leaves no old folder behind.
func TestAddAfterReset(t *testing.T) {
	for _, kind := range []string{"file", "archive", "folder"} {
		w, _ := kindsWorld(t, kind)
		if err := os.Remove(w.dirs().ConfigFile()); err != nil {
			t.Fatal(err)
		}
		code, stderr := w.answer("", "add", "o/app")
		if _, st := w.installed("app"); code != exitOK || st.Version != "2.0" || !strings.Contains(stderr, "app 1.0 is already installed") || strings.Contains(stderr, "Replace it?") {
			t.Errorf("%s: add = %d, %q, recorded %+v; want 1.0 known and updated", kind, code, stderr, st)
		}
		if dirs, _ := filepath.Glob(filepath.Join(w.dirs().Apps(), "*")); len(dirs) > 1 {
			t.Errorf("%s: the folders are %q; want the old one gone", kind, dirs)
		}
	}
}

// TestOldRecords checks records of 0.5.0-alpha.1's, which say neither whose
// they are nor what the program in an archive was: they are used, and say so
// from then on.
func TestOldRecords(t *testing.T) {
	for _, tt := range []struct {
		kind    string
		changed bool
		want    string
	}{{"file", false, "2.0"}, {"archive", false, "2.0"}, {"folder", false, "2.0"}, {"folder", true, "1.0"}} {
		w, program := kindsWorld(t, tt.kind)
		l, err := store.AcquireLock(t.Context(), w.dirs().LockFile(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := l.UpdateState(w.dirs(), func(s *store.State) error {
			s.Programs[0].RepoID, s.Programs[0].Product, s.Programs[0].ProgramSHA256 = 0, "", ""
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if err := l.Release(); err != nil {
			t.Fatal(err)
		}
		if tt.changed {
			w.put(program, itsOwn)
		}
		code, _, stderr := w.run("update")
		if _, st := w.installed("app"); code != exitOK || st.Version != tt.want || st.RepoID != 77 {
			t.Errorf("%+v: update = %d, %q, recorded %+v; want %s, of repository 77", tt, code, stderr, st, tt.want)
		}
	}
}

// TestAddCantRunHere checks that a release's file at the command isn't taken
// for the installed program when it can't run here.
func TestAddCantRunHere(t *testing.T) {
	setup := func(t *testing.T, body string, mode os.FileMode) (*world, string) {
		w := newWorld(t)
		w.vars["PATH"] = w.dirs().Bin
		w.gh.AddRepo(githubtest.Repo{ID: 12, Owner: "o", Name: "app", Releases: []githubtest.Release{{ID: 1, TagName: "v2.0", PublishedAt: testNow, Assets: []githubtest.Asset{
			{ID: 1, Name: "app-linux-amd64", Data: []byte(script2)}, {ID: 2, Name: "app-linux-arm64", Data: []byte(script1)}}}}})
		path := w.put(filepath.Join(w.dirs().Bin, "app"), body)
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		return w, path
	}
	for _, tt := range []struct {
		name, body string
		mode       os.FileMode
	}{{"not executable", script2, 0o600}, {"another processor's", script1, 0o700}} {
		t.Run(tt.name, func(t *testing.T) {
			w, path := setup(t, tt.body, tt.mode)
			code, stderr := w.answer("y\n", "add", "o/app")
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if code != exitOK || strings.Contains(stderr, "already installed") || read(path) != script2 || info.Mode()&0o100 == 0 {
				t.Errorf("add = %d, %q, the program is %q, %v; want 2.0 installed after a question", code, stderr, read(path), info.Mode())
			}
		})
	}
}

// TestAddAgainKnownFile checks that a release's file is recognised for a
// tracked program that isn't installed, also when it hides another copy.
func TestAddAgainKnownFile(t *testing.T) {
	w, _ := copyWorld(t)
	path := w.vars["PATH"]
	w.vars["PATH"] = w.dirs().Bin
	w.addOnly("o/tool")
	w.vars["PATH"] = path
	w.put(filepath.Join(w.dirs().Bin, "tool"), script2)
	code, stderr := w.answer("", "add", "o/tool")
	if c, out, _ := w.run("check"); out != "tool\t2.0\t2.0\tcurrent\n" {
		t.Errorf("add = %d, %q; check = %d, %q; want 2.0 known", code, stderr, c, out)
	}
}

// TestFolderGone checks that a program whose folder was deleted counts as not
// installed, and that add and update install it again.
func TestFolderGone(t *testing.T) {
	for _, tt := range []struct{ name, program string }{{"a program", string(elfHeader(false))}, {"a script", script1}} {
		for _, args := range [][]string{{"add", "o/app"}, {"update", "app"}} {
			t.Run(tt.name+", "+args[0], func(t *testing.T) {
				w := newWorld(t)
				w.vars["PATH"] = w.dirs().Bin
				w.release(77, "app", "1.0", "app-linux-amd64.tar", string(tarWith(t, map[string]string{"app/app": tt.program, "app/lib/data.bin": "data"}, "app/app", "app/lib/data.bin")))
				w.mustAdd("app")
				_, st := w.installed("app")
				if st.Folder.Path == "" {
					t.Fatalf("recorded %+v, want a folder", st)
				}
				if err := os.RemoveAll(st.Folder.Path); err != nil {
					t.Fatal(err)
				}
				if _, out, _ := w.run("check"); out != "app\t-\t1.0\tunknown\n" {
					t.Errorf("check = %q, want it not installed", out)
				}
				code, stderr := w.answer("y\n", args...)
				_, st = w.installed("app")
				if body := read(filepath.Join(st.Folder.Path, "app/app")); code != exitOK || body != tt.program || strings.Contains(stderr, "Replace it?") {
					t.Errorf("%v = %d, %q, the program is %q; want it installed again", args, code, stderr, body)
				}
				if _, err := os.Stat(filepath.Join(w.dirs().Bin, "app")); err != nil {
					t.Errorf("the command: %v", err)
				}
			})
		}
	}
}

// TestNoDowngradeOfUpdatedItself checks that a program that updated itself to a
// newer version than the newest release keeps it, with installing on again.
func TestNoDowngradeOfUpdatedItself(t *testing.T) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	rel := func(id int64, v, body string, pre bool) githubtest.Release {
		return githubtest.Release{ID: id, TagName: "v" + v, Prerelease: pre, PublishedAt: testNow.Add(time.Duration(id) * time.Hour), Assets: []githubtest.Asset{{ID: id, Name: "app-linux-amd64", Data: []byte(body)}}}
	}
	w.gh.AddRepo(githubtest.Repo{ID: 77, Owner: "o", Name: "app", Releases: []githubtest.Release{rel(1, "1.0", script1, false)}})
	w.mustAdd("app")
	program := w.put(filepath.Join(w.dirs().Bin, "app"), itsOwn)
	w.gh.AddRepo(githubtest.Repo{ID: 77, Owner: "o", Name: "app", Releases: []githubtest.Release{rel(3, "3.0", itsOwn, true), rel(2, "2.0", script2, false), rel(1, "1.0", script1, false)}})
	w.run("update")
	w.answer("3\n", "change", "app")
	w.person = false
	_, checked, _ := w.run("check")
	code, out, stderr := w.run("update")
	if read(program) != itsOwn {
		t.Errorf("check = %q; update = %d, %q, %q; the program is %q; want 3.0 kept", checked, code, out, stderr, read(program))
	}
}

// TestInstallingOnBeforeItUpdatedItself checks that turning installing off and
// on doesn't answer for an update the program hasn't made of itself yet.
func TestInstallingOnBeforeItUpdatedItself(t *testing.T) {
	w, program := kindsWorld(t, "file")
	w.answer("3\n", "change", "app")
	w.answer("3\n", "change", "app")
	w.put(program, itsOwn)
	w.person = false
	code, _, stderr := w.run("update")
	if code != exitOK || read(program) != itsOwn || !strings.Contains(stderr, "app updates itself") {
		t.Errorf("update = %d, %q, the program is %q; want it left alone", code, stderr, read(program))
	}
}
