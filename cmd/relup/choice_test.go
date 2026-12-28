package main

import (
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

// TestArchiveChoiceKept checks that an update installs the program the user
// chose from the archive, and asks when it's gone.
func TestArchiveChoiceKept(t *testing.T) {
	files := map[string]string{"suite-1/admin/tool": script2, "suite-1/client/tool": script1, "suite-1/other": script2,
		"suite-2/admin/tool": script2, "suite-2/client/tool": itsOwn, "suite-2/other": script2}
	for _, tt := range []struct {
		name  string
		order []string // the second release's archive
		want  string   // "" when it has to ask
	}{
		{"still there", []string{"suite-2/admin/tool", "suite-2/client/tool"}, "client/tool"},
		{"another of its name is left", []string{"suite-2/admin/tool", "suite-2/other"}, ""},
		{"one other is left", []string{"suite-2/other"}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.vars["PATH"] = w.dirs().Bin
			w.release(72, "suite", "1", "suite-linux-amd64.tar", string(tarWith(t, files, "suite-1/admin/tool", "suite-1/client/tool")))
			if code, stderr := w.answer("2\n", "add", "o/suite"); code != exitOK {
				t.Fatalf("add = %d, %q", code, stderr)
			}
			p := w.config().Programs[0]
			if p.InsidePath != "suite-{version}/client/tool" {
				t.Errorf("remembered %q", p.InsidePath)
			}
			w.release(72, "suite", "2", "suite-linux-amd64.tar", string(tarWith(t, files, tt.order...)))
			w.person = false
			code, _, stderr := w.run("update", "--yes")
			_, st := w.installed(p.Name)
			if tt.want != "" {
				if code != exitOK || st.Version != "2" || !strings.HasSuffix(st.Folder.Program, tt.want) {
					t.Errorf("update = %d, %q, recorded %+v; want %s of 2", code, stderr, st, tt.want)
				}
				return
			}
			if code != exitSkipped || st.Version != "1" {
				t.Errorf("update = %d, %q, recorded %+v; want it skipped", code, stderr, st)
			}
			if code, stderr := w.answer("\n", "update"); code != exitOK || !strings.Contains(stderr, "isn't at the same place in the archive of 2") {
				t.Errorf("update, Enter = %d, %q; want the question", code, stderr)
			}
			if _, st := w.installed(p.Name); st.Version != "1" {
				t.Errorf("after Enter recorded %+v, want 1", st)
			}
			w.answer("1\n", "update")
			if _, st := w.installed(p.Name); st.Version != "2" {
				t.Errorf("after an answer recorded %+v, want 2", st)
			}
		})
	}
}

// TestArchiveProgramRenamed checks that nothing is asked when the project
// renames the only program of an archive: the user chose nothing there.
func TestArchiveProgramRenamed(t *testing.T) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	w.release(72, "set", "1.0", "set-linux-amd64.tar", string(tarOf(t, "editor", []byte(script1))))
	w.mustAdd("set")
	w.release(72, "set", "2.0", "set-linux-amd64.tar", string(tarOf(t, "newedit", []byte(script2))))
	code, _, stderr := w.run("update")
	if body, st := w.installed("editor"); code != exitOK || body != script2 || st.Version != "2.0" {
		t.Errorf("update = %d, %q, recorded %+v; want 2.0", code, stderr, st)
	}
}

// TestPinOtherFile checks that pin asks about a version's file that has another
// name only when the newest release has several to choose from.
func TestPinOtherFile(t *testing.T) {
	setup := func(t *testing.T, newest ...string) *world {
		w := newWorld(t)
		w.vars["PATH"] = w.dirs().Bin
		var assets []githubtest.Asset
		for i, name := range newest {
			assets = append(assets, githubtest.Asset{ID: int64(20 + i), Name: name, Data: []byte(script2 + strings.Repeat("#", i))})
		}
		w.gh.AddRepo(githubtest.Repo{ID: 77, Owner: "o", Name: "app", Releases: []githubtest.Release{
			{ID: 2, TagName: "v2.0", PublishedAt: testNow, Assets: assets},
			{ID: 1, TagName: "v1.0", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 10, Name: "app-old-linux-amd64", Data: []byte(script1)}}},
		}})
		return w
	}
	t.Run("one file", func(t *testing.T) {
		w := setup(t, "app-linux-amd64")
		w.mustAdd("app")
		if code, _, stderr := w.run("pin", "app", "1.0"); code != exitOK || w.config().Programs[0].Pinned != "1.0" {
			t.Errorf("pin = %d, %q; want 1.0 without a question", code, stderr)
		}
	})
	t.Run("several", func(t *testing.T) {
		w := setup(t, "app-full-linux-amd64", "app-lite-linux-amd64")
		if code, stderr := w.answer("2\n", "add", "o/app"); code != exitOK {
			t.Fatalf("add = %d, %q", code, stderr)
		}
		before := w.config().Programs[0]
		w.person = false
		if code, _, stderr := w.run("pin", before.Name, "1.0", "--yes"); code != exitSkipped || w.config().Programs[0].Pinned != "" {
			t.Errorf("pin = %d, %q; want it skipped without a person", code, stderr)
		}
		code, stderr := w.answer("1\n", "pin", before.Name, "1.0")
		p := w.config().Programs[0]
		if code != exitOK || p.Pinned != "1.0" || !strings.Contains(stderr, "Is it this one?\n  1. app-old-linux-amd64\n") {
			t.Errorf("pin = %d, %q; want the question", code, stderr)
		}
		if p.FilePattern != before.FilePattern {
			t.Errorf("the pattern became %q, want %q still", p.FilePattern, before.FilePattern)
		}
	})
}

// TestSameFileTwice checks that files with one digest aren't asked about, and
// that others are.
func TestSameFileTwice(t *testing.T) {
	for _, tt := range []struct {
		name, other string
		noDigest    bool
		want        int
	}{
		{"the same", script1, false, exitOK},
		{"different", script2, false, exitSkipped},
		{"no digests", script1, true, exitSkipped},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.vars["PATH"] = w.dirs().Bin
			w.gh.AddRepo(githubtest.Repo{ID: 77, Owner: "o", Name: "app", Releases: []githubtest.Release{{ID: 1, TagName: "v1.0", PublishedAt: testNow, Assets: []githubtest.Asset{
				{ID: 1, Name: "app-linux-amd64", Data: []byte(script1), NoDigest: tt.noDigest},
				{ID: 2, Name: "app-linux64-old", Data: []byte(tt.other), NoDigest: tt.noDigest},
			}}}})
			code, _, stderr := w.run("add", "o/app")
			if code != tt.want {
				t.Fatalf("add = %d, %q; want %d", code, stderr, tt.want)
			}
			if code == exitOK && w.config().Programs[0].FilePattern != "app-linux-amd64" {
				t.Errorf("remembered %q", w.config().Programs[0].FilePattern)
			}
		})
	}
}

// siblingWorld has a repository that publishes the programs client and server.
func siblingWorld(t *testing.T) *world {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	w.gh.AddRepo(githubtest.Repo{ID: 71, Owner: "o", Name: "suite", Releases: []githubtest.Release{
		{ID: 711, TagName: "client-v1", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 7111, Name: "client-linux-amd64", Data: []byte(script1)}}},
		{ID: 712, TagName: "server-v1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 7121, Name: "server-linux-amd64", Data: []byte(script2)}}},
	}})
	return w
}

func (w *world) tracked() string {
	var names []string
	for _, p := range w.config().Programs {
		names = append(names, p.Name)
	}
	return strings.Join(names, " ")
}

// TestAddAgainAsks checks that adding from a repository with a tracked program
// asks which one is meant, never taking the one that's left.
func TestAddAgainAsks(t *testing.T) {
	w := siblingWorld(t)
	if code, stderr := w.answer("1\n", "add", "o/suite"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	w.person = false
	if code, _, stderr := w.run("add", "o/suite", "--yes"); code != exitSkipped || w.tracked() != "client" {
		t.Errorf("add again = %d, %q, tracked %s; want nobody to answer", code, stderr, w.tracked())
	}
	code, stderr := w.answer("1\n", "add", "o/suite")
	if code != exitFailure || w.tracked() != "client" || !strings.Contains(stderr, "1. client (already tracked as client)\n  2. server\n") || !strings.Contains(stderr, "o/suite is already tracked as client") {
		t.Errorf("add, the tracked one = %d, %q, tracked %s; want it refused", code, stderr, w.tracked())
	}
	if code, stderr := w.answer("2\n", "add", "o/suite"); code != exitOK || w.tracked() != "client server" {
		t.Errorf("add, the other = %d, %q, tracked %s; want both", code, stderr, w.tracked())
	}
	if code, _, stderr := w.run("add", "o/suite"); code != exitFailure || !strings.Contains(stderr, "already tracked as client and server") {
		t.Errorf("add, all tracked = %d, %q; want it refused", code, stderr)
	}
}

// TestAddAgainAfterFailure checks that a second add after a failed download
// installs the program that was chosen.
func TestAddAgainAfterFailure(t *testing.T) {
	w := siblingWorld(t)
	w.gh.FailAssetsNext(1, 502)
	if code, stderr := w.answer("1\n", "add", "o/suite"); code != exitFailure || w.tracked() != "client" {
		t.Fatalf("add = %d, %q, tracked %s; want a failed download", code, stderr, w.tracked())
	}
	if code, stderr := w.answer("1\n", "add", "o/suite"); code != exitOK || w.tracked() != "client" {
		t.Errorf("add again = %d, %q, tracked %s", code, stderr, w.tracked())
	}
	if body, _ := w.installed("client"); body != script1 {
		t.Errorf("client is %q, want it installed", body)
	}
}

// TestAddAgainNoRecentRelease checks that a tracked program is in the question
// too when none of its releases is among the recent ones.
func TestAddAgainNoRecentRelease(t *testing.T) {
	w := siblingWorld(t)
	if code, stderr := w.answer("1\n", "add", "o/suite"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	w.gh.AddRepo(githubtest.Repo{ID: 71, Owner: "o", Name: "suite", Releases: []githubtest.Release{
		{ID: 712, TagName: "server-v1", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 7121, Name: "server-linux-amd64", Data: []byte(script2)}}},
	}})
	w.person = false
	if code, _, stderr := w.run("add", "o/suite"); code != exitSkipped || w.tracked() != "client" {
		t.Errorf("add = %d, %q, tracked %s; want the question", code, stderr, w.tracked())
	}
}

// TestArchiveChoiceUnderscore checks the choice in a folder like "suite_v1.0".
func TestArchiveChoiceUnderscore(t *testing.T) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	files := map[string]string{}
	for _, v := range []string{"1.0", "2.0"} {
		files["suite_v"+v+"/alpha"] = script1
		files["suite_v"+v+"/beta"] = script2
	}
	w.release(72, "suite", "1.0", "suite_v{v}_linux_amd64.tar", string(tarWith(t, files, "suite_v1.0/alpha", "suite_v1.0/beta")))
	if code, stderr := w.answer("2\n", "add", "o/suite"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	w.release(72, "suite", "2.0", "suite_v{v}_linux_amd64.tar", string(tarWith(t, files, "suite_v2.0/alpha", "suite_v2.0/beta")))
	w.person = false
	p := w.config().Programs[0]
	code, _, stderr := w.run("update", "--yes")
	if _, st := w.installed(p.Name); code != exitOK || st.Version != "2.0" {
		t.Errorf("remembered %q; update = %d, %q, recorded %s; want 2.0 without a question", p.InsidePath, code, stderr, st.Version)
	}
}
