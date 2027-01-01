package main

import (
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

// renamedWorld has tool at 1, installed from tool-linux-amd64, and then
// version 2 released with the files named.
func renamedWorld(t *testing.T, files ...string) *world {
	t.Helper()
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	v1 := githubtest.Release{ID: 1, TagName: "v1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 10, Name: "tool-linux-amd64", Data: []byte(script1)}}}
	w.gh.AddRepo(githubtest.Repo{ID: 70, Owner: "o", Name: "tool", Releases: []githubtest.Release{v1}})
	w.mustAdd("tool")
	v2 := githubtest.Release{ID: 2, TagName: "v2", PublishedAt: testNow}
	for i, f := range files {
		v2.Assets = append(v2.Assets, githubtest.Asset{ID: int64(20 + i), Name: f, Data: []byte(strings.Repeat("#", i+1) + script2)})
	}
	// The last file is the program, its contents those the tests look for.
	v2.Assets[len(files)-1].Data = []byte(script2)
	w.gh.AddRepo(githubtest.Repo{ID: 70, Owner: "o", Name: "tool", Releases: []githubtest.Release{v2, v1}})
	return w
}

// TestUpdateRenamed checks that update asks about a renamed file, and
// remembers the answer.
func TestUpdateRenamed(t *testing.T) {
	for _, tt := range []struct {
		name         string
		files        []string
		stdin        string
		wantQuestion string
		want         string // the version afterwards
	}{
		{"one file", []string{"tool_2_linux_x86_64"}, "1\n", "Is it this one?", "2"},
		{"several", []string{"tool-lite_2_linux_x86_64", "tool_2_linux_x86_64"}, "2\n", "Which one is it?", "2"},
		{"a no", []string{"tool_2_linux_x86_64"}, "\n", "Is it this one?", "1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := renamedWorld(t, tt.files...)
			code, stderr := w.answer(tt.stdin, "update")
			_, st := w.installed("tool")
			if code != exitOK || st.Version != tt.want || !strings.Contains(stderr, tt.wantQuestion) {
				t.Errorf("update = %d, %q, version %q; want version %s and the question %q", code, stderr, st.Version, tt.want, tt.wantQuestion)
			}
			if tt.want != "2" {
				return
			}
			w.release(70, "tool", "3", "tool_{v}_linux_x86_64", script1)
			code, stderr = w.answer("", "update")
			if _, st := w.installed("tool"); code != exitOK || st.Version != "3" {
				t.Errorf("the next update = %d, %q, version %q; want version 3 without a question", code, stderr, st.Version)
			}
		})
	}
}

// TestRenamedNobody checks that without a person a renamed file is reported
// and never installed, not even with --yes.
func TestRenamedNobody(t *testing.T) {
	w := renamedWorld(t, "tool_2_linux_x86_64")
	if code, out, stderr := w.run("check"); code != exitUpdates || out != "tool\t1\t2\tupdate\n" {
		t.Errorf("check = %d, %q, %q; want the new version", code, out, stderr)
	}
	code, out, stderr := w.run("update", "--yes")
	if _, st := w.installed("tool"); code != exitSkipped || out != "tool\t1\t2\tskipped\n" || st.Version != "1" {
		t.Errorf("update --yes = %d, %q, %q, version %q; want it skipped at 1", code, out, stderr, st.Version)
	}
}

// TestRenamedOtherKind checks that a release with only another kind of file
// isn't offered as a renamed one.
func TestRenamedOtherKind(t *testing.T) {
	w := renamedWorld(t, "tool_2_linux_x86_64.tar.gz")
	if code, out, stderr := w.run("check"); code != exitOK || out != "tool\t1\t1\tcurrent\n" {
		t.Errorf("check = %d, %q, %q; want version 1, current", code, out, stderr)
	}
}
