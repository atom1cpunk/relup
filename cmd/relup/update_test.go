package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/store"
)

// release publishes version of the program repo, by o, as the file named;
// "{v}" in it is the version.
func (w *world) release(id int64, repo, version, file string, data string) {
	n := id * 1000
	for _, c := range version {
		n = n*3 + int64(c) // an ID of the version's own
	}
	w.gh.AddRepo(githubtest.Repo{ID: id, Owner: "o", Name: repo, Releases: []githubtest.Release{
		{ID: n, TagName: "v" + version, PublishedAt: testNow, Assets: []githubtest.Asset{
			{ID: n, Name: strings.ReplaceAll(file, "{v}", version), Data: []byte(data)}}},
	}})
}

// mustAdd adds and installs repo.
func (w *world) mustAdd(repo string) {
	w.t.Helper()
	if code, _, stderr := w.run("add", "o/"+repo, "--yes"); code != exitOK {
		w.t.Fatalf("add %s = %d, %q", repo, code, stderr)
	}
}

// updateWorld has the programs one and two at 1.0, and 2.0 released.
func updateWorld(t *testing.T) *world {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	for i, repo := range []string{"one", "two"} {
		w.release(int64(60+i), repo, "1.0", repo+"-linux-amd64", script1)
		w.mustAdd(repo)
		w.release(int64(60+i), repo, "2.0", repo+"-linux-amd64", script2)
	}
	return w
}

func TestUpdate(t *testing.T) {
	tests := []struct {
		name             string
		args             []string
		wantCode         int
		wantOut          string
		wantOne, wantTwo string
	}{
		{"all", nil, exitOK, "one\t1.0\t2.0\tupdated\ntwo\t1.0\t2.0\tupdated\n", script2, script2},
		{"one by name", []string{"two"}, exitOK, "two\t1.0\t2.0\tupdated\n", script1, script2},
		{"named twice", []string{"two", "o/two"}, exitOK, "two\t1.0\t2.0\tupdated\n", script1, script2},
		{"an unknown name", []string{"two", "three"}, exitFailure, "", script1, script1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := updateWorld(t)
			code, out, stderr := w.run(append([]string{"update"}, tt.args...)...)
			if code != tt.wantCode || out != tt.wantOut {
				t.Errorf("update = %d, %q, %q; want %d, %q", code, out, stderr, tt.wantCode, tt.wantOut)
			}
			one, _ := w.installed("one")
			two, st := w.installed("two")
			if one != tt.wantOne || two != tt.wantTwo {
				t.Errorf("installed %q and %q, want %q and %q", one, two, tt.wantOne, tt.wantTwo)
			}
			if tt.wantTwo == script2 && st.Version != "2.0" {
				t.Errorf("recorded %q, want 2.0", st.Version)
			}
		})
	}
	t.Run("again", func(t *testing.T) {
		w := updateWorld(t)
		w.run("update")
		if code, out, _ := w.run("update"); code != exitOK || out != "one\t2.0\t2.0\tcurrent\ntwo\t2.0\t2.0\tcurrent\n" {
			t.Errorf("a second update = %d, %q; want nothing to do", code, out)
		}
	})
	t.Run("in a terminal", func(t *testing.T) {
		w := updateWorld(t)
		w.person, w.terminal = true, true
		code, out, stderr := w.run("update")
		if code != exitOK || out != "2 updated.\n" || !strings.Contains(stderr, "Updated one from 1.0 to 2.0.") {
			t.Errorf("update = %d, %q, %q", code, out, stderr)
		}
	})
}

// TestUpdateOneFails checks that a failure doesn't stop the others.
func TestUpdateOneFails(t *testing.T) {
	w := updateWorld(t)
	w.release(60, "one", "3.0", "one-linux-amd64", "<html>")
	code, out, stderr := w.run("update")
	if want := "one\t1.0\t3.0\tfailed\ntwo\t1.0\t2.0\tupdated\n"; code != exitFailure || out != want || !strings.Contains(stderr, "it isn't a program") {
		t.Errorf("update = %d, %q, %q; want exit 1 and %q", code, out, stderr, want)
	}
	if body, st := w.installed("one"); body != script1 || st.Version != "1.0" {
		t.Errorf("the failed program is %q, recorded %q; want 1.0 left", body, st.Version)
	}
}

// TestUpdateOffline checks that nothing is installed from saved answers.
func TestUpdateOffline(t *testing.T) {
	for _, tt := range []struct {
		name string
		fail func(*world)
	}{
		{"only the lookup failing", func(w *world) { w.gh.FailNext(1, http.StatusBadGateway) }},
		{"GitHub failing", func(w *world) { w.gh.FailNext(100, http.StatusBadGateway) }},
		{"the rate limit", func(w *world) { w.gh.SetRateLimit(0, testNow.Add(time.Hour)) }},
		{"no connection", func(w *world) { w.gh.DropNext(100) }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := updateWorld(t)
			w.run("check") // saves the answers with 2.0
			tt.fail(w)
			code, _, stderr := w.run("update", "one")
			if body, _ := w.installed("one"); code != exitFailure || body != script1 {
				t.Errorf("update = %d, %q, the program is %q; want exit 1 and nothing installed", code, stderr, body)
			}
		})
	}
}

// TestUpdateNotInstalled checks that only a named program that isn't
// installed is offered, whether it never was or was deleted.
func TestUpdateNotInstalled(t *testing.T) {
	setup := func(t *testing.T, deleted bool) *world {
		w := installWorld(t)
		if !deleted {
			w.addOnly("o/tool")
			return w
		}
		w.mustAdd("tool")
		if err := os.Remove(filepath.Join(w.dirs().Bin, "tool")); err != nil {
			t.Fatal(err)
		}
		return w
	}
	for _, tt := range []struct {
		name, args, stdin string
		deleted, person   bool
		there             string
		wantCode          int
		wantBody, wantOut string
		wantAsked         string
	}{
		{"all", "update --yes", "", false, false, "", exitOK, "", "tool\t-\t-\tnone\n", ""},
		{"all, deleted", "update --yes", "", true, false, "", exitOK, "", "tool\t-\t-\tnone\n", ""},
		{"named, yes", "update tool", "y\n", false, true, "", exitOK, script2, "tool\t-\t2.0\tinstalled\n", "Install tool 2.0 now?"},
		{"named, deleted, yes", "update tool", "y\n", true, true, "", exitOK, script2, "tool\t-\t2.0\tinstalled\n", "tool isn't installed. Install 2.0 now?"},
		{"named, no", "update tool", "n\n", false, true, "", exitOK, "", "tool\t-\t2.0\tnone\n", "Install tool 2.0 now?"},
		{"named, a script", "update tool", "", false, false, "", exitOK, "", "tool\t-\t2.0\tnone\n", ""},
		{"an older copy is there", "update tool --yes", "", false, false, script1, exitOK, script2, "tool\t1.0\t2.0\tupdated\n", ""},
		{"the user's own file", "update tool --yes", "", false, false, "mine", exitSkipped, "mine", "tool\t-\t2.0\tskipped\n", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := setup(t, tt.deleted)
			if tt.there != "" {
				w.put(filepath.Join(w.dirs().Bin, "tool"), tt.there)
			}
			w.person, w.stdin = tt.person, tt.stdin
			code, out, stderr := w.run(strings.Fields(tt.args)...)
			if body, _ := w.installed("tool"); code != tt.wantCode || out != tt.wantOut || body != tt.wantBody {
				t.Errorf("%s = %d, %q, %q, the program is %q; want %d, %q, %q", tt.args, code, out, stderr, body, tt.wantCode, tt.wantOut, tt.wantBody)
			}
			if !strings.HasPrefix(stderr, tt.wantAsked) {
				t.Errorf("%s asked %q, want %q", tt.args, stderr, tt.wantAsked)
			}
		})
	}
	t.Run("it would hide a command", func(t *testing.T) {
		w := setup(t, false)
		usr := filepath.Join(t.TempDir(), "usr")
		w.put(filepath.Join(usr, "tool"), "the distribution's")
		w.vars["PATH"] = w.dirs().Bin + ":" + usr
		code, _, stderr := w.run("update", "tool", "--yes")
		if body, _ := w.installed("tool"); code != exitFailure || body != "" || !strings.Contains(stderr, "it would hide") {
			t.Errorf("update = %d, %q, the program is %q; want it refused", code, stderr, body)
		}
	})
}

// TestUpdateReportOnly checks that a program whose versions are only
// reported is never installed.
func TestUpdateReportOnly(t *testing.T) {
	w := installWorld(t)
	usr := filepath.Join(t.TempDir(), "usr")
	w.put(filepath.Join(usr, "tool"), "the distribution's")
	w.vars["PATH"] = w.dirs().Bin + ":" + usr
	w.mustAdd("tool")
	w.vars["PATH"] = w.dirs().Bin
	for _, args := range [][]string{{"update", "--yes"}, {"update", "tool", "--yes"}} {
		code, out, stderr := w.run(args...)
		if body, _ := w.installed("tool"); code != exitOK || out != "tool\t-\t-\tnone\n" || body != "" {
			t.Errorf("%v = %d, %q, %q, installed %q; want nothing installed", args, code, out, stderr, body)
		}
	}
}

// TestUpdateChangedItself checks that a program that changed its own file is
// updated without a question.
func TestUpdateChangedItself(t *testing.T) {
	w := updateWorld(t)
	w.put(filepath.Join(w.dirs().Bin, "one"), "changed itself")
	if code, _, stderr := w.run("update", "one"); code != exitOK {
		t.Errorf("update = %d, %q", code, stderr)
	}
	if body, _ := w.installed("one"); body != script2 {
		t.Errorf("the program is %q, want 2.0", body)
	}
}

// TestUpdateArchiveName checks that a program that had no release to install
// when it was added gets its own name when it comes in an archive.
func TestUpdateArchiveName(t *testing.T) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	rg := githubtest.Release{ID: 1, TagName: "v1.0-rc1", Prerelease: true, PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{
		{ID: 310, Name: "ripgrep-1.0-rc1-x86_64-linux.tar", Data: []byte("a")}}}
	w.gh.AddRepo(githubtest.Repo{ID: 31, Owner: "o", Name: "ripgrep", Releases: []githubtest.Release{rg}})
	if code, _, stderr := w.run("add", "o/ripgrep"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	w.release(31, "ripgrep", "1.0", "ripgrep-{v}-x86_64-linux.tar", string(tarOf(t, "ripgrep-1.0/rg", elfHeader(false))))
	code, out, stderr := w.run("update", "ripgrep", "--yes")
	if body, st := w.installed("rg"); code != exitOK || out != "rg\t-\t1.0\tinstalled\n" || body == "" || st.Version != "1.0" {
		t.Errorf("update = %d, %q, %q; want it installed as rg", code, out, stderr)
	}
	if got := w.config().Programs[0].Name; got != "rg" {
		t.Errorf("tracked as %q, want rg", got)
	}
}

func TestUpdateMoved(t *testing.T) {
	for _, tt := range []struct {
		name, owner, repo, stdin string
		person                   bool
		wantCode                 int
		wantOut, wantOwner       string // wantOwner "" for no longer tracked
	}{
		{"renamed", "o", "uno", "", false, exitOK, "updated", "o/uno"},
		{"a new owner, kept", "p", "one", "1\n", true, exitOK, "updated", "p/one"},
		{"a new owner, stopped", "p", "one", "2\n", true, exitOK, "skipped", ""},
		{"a new owner, cancelled", "p", "one", "\n", true, exitOK, "skipped", "o/one"},
		{"a new owner, nobody to ask", "p", "one", "", false, exitSkipped, "skipped", "o/one"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := updateWorld(t)
			w.gh.AddRepo(githubtest.Repo{ID: 60, Owner: tt.owner, Name: tt.repo, Releases: []githubtest.Release{
				{ID: 6, TagName: "v2.0", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 6, Name: "one-linux-amd64", Data: []byte(script2)}}},
			}})
			w.person, w.stdin = tt.person, tt.stdin
			code, out, stderr := w.run("update", "one", "--yes")
			if want := "one\t1.0\t2.0\t" + tt.wantOut + "\n"; code != tt.wantCode || out != want {
				t.Errorf("update = %d, %q, %q; want %d, %q", code, out, stderr, tt.wantCode, want)
			}
			owner := ""
			for _, p := range w.config().Programs {
				if p.Name == "one" {
					owner = p.Owner + "/" + p.Repo
				}
			}
			if owner != tt.wantOwner {
				t.Errorf("tracked from %q, want %q", owner, tt.wantOwner)
			}
			want := script1
			if tt.wantOut == "updated" {
				want = script2
			}
			if body, _ := w.installed("one"); body != want {
				t.Errorf("the program is %q, want %q", body, want)
			}
		})
	}
}

// twoPackages has the packages pa and pb at 1.0, and 2.0 released.
func twoPackages(t *testing.T, dnf string) *world {
	t.Helper()
	w := packageWorld(t, "pa\t(none):1.0-1\tx86_64\npb\t(none):1.0-1\tx86_64\n", "refuse")
	for _, v := range []string{"1.0", "2.0"} {
		for i, repo := range []string{"pa", "pb"} {
			w.release(int64(70+i), repo, v, repo+"-{v}.x86_64.rpm", fmt.Sprintf("%s\t(none):%s-1\tx86_64\n", repo, v))
			if v == "1.0" {
				w.mustAdd(repo)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(w.home, "dnf"), []byte(dnf), 0o600); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestUpdatePackages(t *testing.T) {
	const updated = "pa\t1.0\t2.0\tupdated\npb\t1.0\t2.0\tupdated\n"
	const failed = "pa\t1.0\t2.0\tfailed\npb\t1.0\t2.0\tfailed\n"
	for _, tt := range []struct {
		name, dnf, stdin string
		person           bool
		wantCode         int
		wantOut          string
		wantDNF          int // how often dnf ran
		wantVersion      string
	}{
		{"together", "install", "", true, exitOK, updated, 1, "2.0"},
		{"no to dnf", "refuse", "", true, exitFailure, failed, 1, "1.0"},
		{"a script", "install", "", false, exitSkipped, strings.ReplaceAll(failed, "failed", "skipped"), 0, "1.0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := twoPackages(t, tt.dnf)
			w.person = tt.person
			// A file, as a terminal is: dnf gets it, and leaves what it doesn't read.
			stdin, err := os.Open(w.put(filepath.Join(w.home, "answers"), tt.stdin))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = stdin.Close() }()
			code, out, stderr := w.runCtx(t.Context(), stdin, "update", "--yes")
			if code != tt.wantCode || out != tt.wantOut || strings.Count(stderr, "dnf5 install") != tt.wantDNF || strings.Contains(stderr, "[y/N]") {
				t.Errorf("update = %d, %q, %q; want %d, %q, dnf %d times, no question of relup's", code, out, stderr, tt.wantCode, tt.wantOut, tt.wantDNF)
			}
			for _, p := range []string{"pa", "pb"} {
				if _, st := w.installed(p); st.Version != tt.wantVersion {
					t.Errorf("recorded %s %q, want %s", p, st.Version, tt.wantVersion)
				}
			}
		})
	}
}

// TestUpdatePackageAlreadyThere checks that the version inside the package
// decides, when dnf installed the newest one outside relup.
func TestUpdatePackageAlreadyThere(t *testing.T) {
	w := twoPackages(t, "refuse")
	w.setPackages("pa\t(none):2.0-1\tx86_64\npb\t(none):1.0-1\tx86_64\n")
	w.person = true
	if code, out, stderr := w.run("update", "pa"); code != exitOK || out != "pa\t2.0\t2.0\tcurrent\n" || strings.Contains(stderr, "dnf5") {
		t.Errorf("update = %d, %q, %q; want nothing to do", code, out, stderr)
	}
}

// TestUpdateStopped checks that a stop during the downloads installs nothing.
func TestUpdateStopped(t *testing.T) {
	w := updateWorld(t)
	w.gh.StallDownloads(3)
	before := w.gh.Started()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		// Two for the releases, two for the first file.
		for ctx.Err() == nil && w.gh.Started() < before+4 {
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	_, out, stderr := w.runCtx(ctx, strings.NewReader(""), "update")
	for _, p := range []string{"one", "two"} {
		if body, st := w.installed(p); body != script1 || st.Version != "1.0" || out != "" {
			t.Errorf("after a stop %s is %q, recorded %q; %q, %q; want 1.0 left", p, body, st.Version, out, stderr)
		}
	}
	if left, _ := os.ReadDir(w.dirs().TempRoot()); len(left) != 0 {
		t.Errorf("the temp folder has %v", left)
	}
}

// TestUpdateRemovesOldFolders checks that a run removes the folder of an
// earlier version that couldn't be removed when it was replaced.
func TestUpdateRemovesOldFolders(t *testing.T) {
	w := updateWorld(t)
	w.run("update")
	old := filepath.Join(w.dirs().Apps(), "one-0.9")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := store.AcquireLock(t.Context(), w.dirs().LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	err = l.UpdateState(w.dirs(), func(s *store.State) error {
		s.Programs[0].Old = []store.Folder{{Path: old}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Release(); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := w.run("update", "two"); code != exitOK {
		t.Errorf("update = %d, %q", code, stderr)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("the old folder: %v, want it gone", err)
	}
	if _, st := w.installed("one"); len(st.Old) != 0 || st.Version != "2.0" {
		t.Errorf("recorded %+v; want the old folder forgotten", st)
	}
}

// TestUpdateKeepsKind checks that a program added before it had a file keeps
// the kind it was first installed as, so it's never there twice.
func TestUpdateKeepsKind(t *testing.T) {
	w := packageWorld(t, "", "install")
	w.vars["PATH"] = w.dirs().Bin
	app := func(id int64, v string, pre bool) githubtest.Release {
		return githubtest.Release{ID: id, TagName: "v" + v, Prerelease: pre, PublishedAt: testNow.Add(time.Duration(id) * time.Minute), Assets: []githubtest.Asset{
			{ID: id * 10, Name: "app-" + v + "-x86_64.AppImage", Data: elfHeader(true)}}}
	}
	repo := githubtest.Repo{ID: 77, Owner: "o", Name: "app", Releases: []githubtest.Release{app(1, "1.0-beta.1", true)}}
	w.gh.AddRepo(repo)
	if code, stderr := w.answer("n\n", "add", "o/app"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	repo.Releases = append([]githubtest.Release{app(2, "1.0", false)}, repo.Releases...)
	w.gh.AddRepo(repo)
	if code, stderr := w.answer("y\nn\n", "update", "app"); code != exitOK {
		t.Fatalf("update = %d, %q", code, stderr)
	}
	if _, st := w.installed("app"); st.Command == "" {
		t.Fatalf("not installed: %+v", st)
	}
	r := app(3, "1.1", false)
	r.Assets = append(r.Assets, githubtest.Asset{ID: 31, Name: "app-1.1.x86_64.rpm", Data: []byte("app\t(none):1.1-1\tx86_64\n")})
	repo.Releases = append([]githubtest.Release{r}, repo.Releases...)
	w.gh.AddRepo(repo)
	code, stderr := w.answer("", "update", "app")
	body, st := w.installed("app")
	if body != "" && w.packages() != "" {
		t.Errorf("update = %d, %q: both the AppImage in ~/.local/bin and the package %q are installed; recorded command %q, package %q", code, stderr, w.packages(), st.Command, st.Package)
	}
}

// TestUpdatePackageNumbering checks that a package relup didn't install is
// compared with the version inside the new one, not with the tag.
func TestUpdatePackageNumbering(t *testing.T) {
	w := packageWorld(t, "app\t(none):2025.9-1\tx86_64\n", "refuse")
	rel := func(id int64, tag, v string) githubtest.Release {
		return githubtest.Release{ID: id, TagName: tag, PublishedAt: testNow.Add(time.Duration(id) * time.Minute), Assets: []githubtest.Asset{
			{ID: id * 10, Name: "app.x86_64.rpm", Data: []byte("app\t(none):" + v + "-1\tx86_64\n")}}}
	}
	w.gh.AddRepo(githubtest.Repo{ID: 77, Owner: "o", Name: "app", Releases: []githubtest.Release{rel(1, "v5.2", "2026.1")}})
	w.answer("", "add", "o/app") // 2025.9 is there already; no to dnf
	w.put(filepath.Join(w.home, "dnf"), "install")
	code, stderr := w.answer("", "update", "app")
	if db := w.packages(); !strings.Contains(db, "2026.1") {
		t.Errorf("update = %d, %q, installed %q; want 2026.1", code, stderr, db)
	}
}

// TestUpdateNeedsFUSE checks that updates whose AppImages need a package get
// one question, and that after a no the versions there stay.
func TestUpdateNeedsFUSE(t *testing.T) {
	const plain = "1.0's program"
	setup := func(t *testing.T) *world {
		w := fuseWorld(t, "install")
		for i, repo := range []string{"zen", "app"} {
			w.release(int64(30+i), repo, "1.0", repo+"-x86_64.AppImage", string(elfHeader(true))+plain)
			w.answer("n\n", "add", "o/"+repo)
			w.release(int64(30+i), repo, "2.0", repo+"-x86_64.AppImage", needsFUSE)
		}
		return w
	}
	for _, tt := range []struct {
		name, stdin, wantVersion, wantStderr string
	}{
		{"yes", "y\n", "2.0", "Updated app from 1.0 to 2.0"},
		{"no", "n\n", "1.0", "zen 2.0 and app 2.0 weren't installed: they need the package fuse-libs."},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := setup(t)
			code, stderr := w.answer(tt.stdin, "update")
			if code != exitOK || !strings.Contains(stderr, tt.wantStderr) || strings.Count(stderr, "Install it?") != 1 {
				t.Errorf("update = %d, %q; want %q, and one question", code, stderr, tt.wantStderr)
			}
			for _, p := range []string{"zen", "app"} {
				if body, st := w.installed(p); st.Version != tt.wantVersion || strings.Contains(body, plain) != (tt.wantVersion == "1.0") {
					t.Errorf("%s is recorded as %q, its file %q; want %s", p, st.Version, body, tt.wantVersion)
				}
			}
		})
	}
}
