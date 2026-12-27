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

// TestCopyByPackage checks that a system package isn't uninstalled when the
// project turns out to publish a package too: the package tool replaces it.
func TestCopyByPackage(t *testing.T) {
	w := packageWorld(t, "app\t(none):0.9-1\tx86_64\n", "install")
	usr := filepath.Join(t.TempDir(), "usr")
	w.vars["PATH"] = w.dirs().Bin + ":" + usr
	w.setOwners(w.put(filepath.Join(usr, "app"), "the distribution's") + "\tapp\n")
	rel := func(id int64, tag string, pre bool) githubtest.Release {
		return githubtest.Release{ID: id, TagName: tag, Prerelease: pre, PublishedAt: testNow, Assets: []githubtest.Asset{
			{ID: id * 10, Name: "app.x86_64.rpm", Data: []byte("app\t(none):1.0-1\tx86_64\n")}}}
	}
	repo := githubtest.Repo{ID: 77, Owner: "o", Name: "app", Releases: []githubtest.Release{rel(1, "v1.0-beta.1", true)}}
	w.gh.AddRepo(repo)
	c0, e0 := w.answer("n\n", "add", "o/app")
	c1, e1 := w.answer("5\n", "change", "app")
	repo.Releases = append([]githubtest.Release{rel(2, "v1.0", false)}, repo.Releases...)
	w.gh.AddRepo(repo)
	c2, e2 := w.answer("5\ny\n", "change", "app")
	if w.packages() == "" {
		t.Errorf("add = %d, %q\nchange = %d, %q\nchange = %d, %q\nthe package is gone and nothing is installed", c0, e0, c1, e1, c2, e2)
	}
}

// TestChangeNameOldRecord checks renaming a program to the name of one that is only
// in state.json any more: remove goes by the right record.
func TestChangeNameOldRecord(t *testing.T) {
	w := installWorld(t)
	w.addRelease(31, "zen", "zen-linux-amd64", []byte(script1))
	w.mustAdd("zen")
	w.mustAdd("tool")
	// Damaged, with no previous copy: the user starts again with no programs.
	for _, f := range []string{w.dirs().ConfigFile(), w.dirs().ConfigFile() + ".bak"} {
		if _, err := os.Stat(f); err == nil {
			if err := os.WriteFile(f, []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	files, _ := filepath.Glob(w.dirs().ConfigFile() + "*")
	c1, e1 := w.answer("y\ny\n", "add", "o/tool")
	c2, e2 := w.answer("4\nzen\n", "change", "tool")
	c3, e3 := w.answer("1\n", "remove", "zen")
	_, errZen := os.Stat(filepath.Join(w.dirs().Bin, "zen"))
	_, errTool := os.Stat(filepath.Join(w.dirs().Bin, "tool"))
	if errZen != nil || errTool == nil {
		t.Errorf("%v\nadd = %d, %q\nchange = %d, %q\nremove = %d, %q\n~/.local/bin/zen: %v; ~/.local/bin/tool: %v; want tool uninstalled, which was called zen, and the other zen left", files, c1, e1, c2, e2, c3, e3, errZen, errTool)
	}
}

// TestAddLocalAndCopy checks that a release's file in ~/.local/bin is tracked, not
// the system's copy that it hides.
func TestAddLocalAndCopy(t *testing.T) {
	w, _ := copyWorld(t, "install")
	w.put(filepath.Join(w.dirs().Bin, "tool"), script2) // 2.0, from the release
	code, stderr := w.answer("", "add", "o/tool")
	if c, out, _ := w.run("check"); out != "tool\t2.0\t2.0\tcurrent\n" {
		t.Errorf("add = %d, %q; check = %d, %q; want 2.0, which is what runs", code, stderr, c, out)
	}
}

// TestChangeNamePackageOldName checks that a renamed package's old name is free.
func TestChangeNamePackageOldName(t *testing.T) {
	w := packageWorld(t, "", "install")
	w.vars["PATH"] = w.dirs().Bin
	w.answer("", "add", "o/send")
	if code, e := w.answer("4\nlocal\n", "change", "send"); code != exitOK {
		t.Fatalf("%d %q", code, e)
	}
	w.gh.AddRepo(githubtest.Repo{ID: 78, Owner: "p", Name: "send", Releases: []githubtest.Release{
		{ID: 700, TagName: "v1.0", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 701, Name: "send-linux-amd64", Data: []byte(script1)}}}}})
	w.person = false
	code, _, stderr := w.run("add", "p/send")
	if body, _ := w.installed("send"); body == "" {
		t.Errorf("add = %d, %q; want it called send, a name nothing has", code, stderr)
	}
}

// TestEpochZeroRecorded checks that a package version recorded with epoch 0 isn't
// taken for another.
func TestEpochZeroRecorded(t *testing.T) {
	w := packageWorld(t, "send_app\t0:1.19.1+66-66.fc45\tx86_64\n", "install")
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{
		{ID: 51, TagName: "v1.19.1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{
			{ID: 510, Name: "Send-1.19.1-linux-x86-64.rpm", Data: []byte("send_app\t0:1.19.1+66-66.fc45\tx86_64\n")}}},
	}})
	if code, stderr := w.answer("", "add", "o/send"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	d := w.dirs()
	l, err := store.AcquireLock(t.Context(), d.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.UpdateState(d, func(s *store.State) error {
		s.Programs[0].PackageVersion = "0:1.19.1+66-66.fc45" // as alpha.1 wrote it
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	_, before, _ := w.run("check")
	code, _, stderr := w.run("update")
	_, st := w.installed("send")
	log := w.logText()
	if st.SHA256 == "" || strings.Contains(log, "changed outside relup") || !strings.Contains(before, "send\t1.19.1\t") {
		t.Errorf("check = %q; update = %d, %q; recorded %+v; log:\n%s\nwant the untouched package's record kept", before, code, stderr, st, log)
	}
}

// TestCopyNoCommand checks that a kept package has no command to change, only
// its name in relup, and is still found under another name.
func TestCopyNoCommand(t *testing.T) {
	w, _ := copyWorld(t, "install")
	w.mustAdd("tool")
	if _, stderr := w.answer("6\n\n", "change", "tool"); strings.Contains(stderr, "The command") {
		t.Errorf("change offers %q; want no command", stderr)
	}
	w.answer("4\nmine\n", "change", "tool")
	if _, stderr := w.answer("\n", "change", "mine"); strings.Contains(stderr, "The command") {
		t.Errorf("change offers %q; want no command", stderr)
	}
	if code, out, _ := w.run("check"); code != exitUpdates || out != "mine\t1.0\t2.0\tupdate\n" {
		t.Errorf("check = %d, %q; want 1.0 found", code, out)
	}
}
