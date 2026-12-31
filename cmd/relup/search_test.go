package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

// searchWorld has four repositories a search for "my tool" finds, in GitHub's
// order: with no file, with a file, with no release, and with a file and
// exactly that name.
func searchWorld(t *testing.T) *world {
	w := newWorld(t)
	w.person = true
	release := func(id int64, file string) []githubtest.Release {
		return []githubtest.Release{{ID: id, TagName: "v1.0", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: id, Name: file, Data: elfHeader(false)}}}}
	}
	w.gh.AddRepo(githubtest.Repo{ID: 101, Owner: "a", Name: "My-Tool", Releases: release(1010, "tool.exe")})
	w.gh.AddRepo(githubtest.Repo{ID: 102, Owner: "b", Name: "my-tool-gui", Description: "A window for it", Releases: release(1020, "my-tool-gui-linux-amd64")})
	w.gh.AddRepo(githubtest.Repo{ID: 103, Owner: "c", Name: "my-tool-docs"})
	w.gh.AddRepo(githubtest.Repo{ID: 104, Owner: "d", Name: "my-tool", Releases: release(1040, "my-tool-linux-amd64")})
	return w
}

func TestSearch(t *testing.T) {
	w := searchWorld(t)
	w.stdin = "1\n"
	code, _, stderr := w.run("add", "my", "tool")
	want := "Searching GitHub for my tool…\nWhich one is my tool?\n" +
		"  1. d/my-tool\n" +
		"  2. b/my-tool-gui: A window for it\n" +
		"  3. a/My-Tool (no file for this system)\n" +
		"  4. c/my-tool-docs (no file for this system)\n" +
		"Number (Enter cancels): "
	if code != exitOK || !strings.HasPrefix(stderr, want) || !strings.Contains(stderr, "Installed my-tool 1.0") {
		t.Fatalf("add my tool = %d, %q; want %q, and the first installed", code, stderr, want)
	}
	if p := w.config().Programs; len(p) != 1 || p[0].RepoID != 104 {
		t.Errorf("tracked %+v, want d/my-tool", p)
	}
}

func TestSearchNotPicked(t *testing.T) {
	for _, tt := range []struct {
		name, stdin string
		change      func(*world)
		wantCode    int
		want        string
		requests    int
	}{
		{"Enter", "\n", func(*world) {}, exitOK, "Cancelled.", 5},
		{"nobody to pick", "", func(w *world) { w.person = false }, exitSkipped, "needs a person", 0},
		{"one with no file", "4\n", func(*world) {}, exitFailure, "c/my-tool-docs has no releases", 5},
		{"the limit is reached halfway", "1\n", func(w *world) { w.gh.SetRateLimit(3, testNow.Add(time.Hour)) }, exitFailure, "A GitHub token raises the limit", 4},
		{"GitHub fails", "1\n", func(w *world) { w.gh.FailNext(1, http.StatusBadGateway) }, exitFailure, "searching needs GitHub", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := searchWorld(t)
			w.stdin = tt.stdin
			tt.change(w)
			code, _, stderr := w.run("add", "my tool", "--yes")
			if code != tt.wantCode || !strings.Contains(stderr, tt.want) {
				t.Errorf("add = %d, %q; want %d, %q", code, stderr, tt.wantCode, tt.want)
			}
			if n := len(w.gh.Requests()); n != tt.requests {
				t.Errorf("add made %d requests, want %d", n, tt.requests)
			}
			if p := w.config().Programs; len(p) != 0 {
				t.Errorf("tracked %+v, want nothing", p)
			}
		})
	}
}

// TestSearchSavedAnswers checks that results aren't shown from saved answers
// when GitHub can't be asked.
func TestSearchSavedAnswers(t *testing.T) {
	for name, change := range map[string]func(*world){
		"the search":   func(w *world) { w.gh.FailNext(1, http.StatusBadGateway) },
		"the releases": func(w *world) { w.gh.SetRateLimit(1, testNow.Add(time.Hour)) },
	} {
		w := searchWorld(t)
		w.stdin = "\n"
		w.run("add", "my tool")
		change(w)
		if code, _, stderr := w.run("add", "my tool"); code != exitFailure || strings.Contains(stderr, "Which one") {
			t.Errorf("add with only %s saved = %d, %q; want it to fail", name, code, stderr)
		}
	}
}

func TestResultLine(t *testing.T) {
	repo := github.Repo{Owner: "owner", Name: "repo", Description: "Änderungen\n\x1b[31m " + strings.Repeat("é", 100)}
	for _, hasFile := range []bool{true, false} {
		got := resultLine(core.Result{Repo: repo, HasFile: hasFile})
		if utf8.RuneCountInString(got) != maxResultLine || strings.ContainsFunc(got, func(r rune) bool { return r < ' ' }) || !strings.Contains(got, "…") {
			t.Errorf("resultLine() = %q, want one clean line of %d characters", got, maxResultLine)
		}
		if strings.HasSuffix(got, "(no file for this system)") == hasFile {
			t.Errorf("resultLine(HasFile: %v) = %q", hasFile, got)
		}
	}
	long := github.Repo{Owner: "o", Name: strings.Repeat("n", 90), Description: "about"}
	if got := resultLine(core.Result{Repo: long, HasFile: true}); got != "o/"+long.Name {
		t.Errorf("resultLine() of a long name = %q, want the name whole", got)
	}
}

// TestAddOneRef checks that a link with more after it isn't searched for.
func TestAddOneRef(t *testing.T) {
	w := searchWorld(t)
	for _, args := range [][]string{{"d/my-tool", "b/my-tool-gui"}, {"https://github.com/d/my-tool", "extra"}} {
		code, _, stderr := w.run(slices.Concat([]string{"add"}, args)...)
		if code != exitFailure || !strings.Contains(stderr, "isn't a github.com link, owner/repo or a program's name") || len(w.gh.Requests()) != 0 {
			t.Errorf("add %q = %d, %q, %d requests; want it refused", args, code, stderr, len(w.gh.Requests()))
		}
	}
}

// TestTwoLinks checks that a second link is never left out unsaid.
func TestTwoLinks(t *testing.T) {
	for _, cmd := range []string{"add", "watch"} {
		w := searchWorld(t)
		code, _, stderr := w.run(cmd, "https://github.com/d/my-tool/", "https://github.com/b/my-tool-gui")
		if code != exitFailure || strings.Contains(stderr, "Installed") || strings.Contains(stderr, "Watching") {
			t.Errorf("%s with two links = %d, %q; want it refused, not one link left out", cmd, code, stderr)
		}
	}
}

// TestSearchOneFails checks that one result GitHub gives no answer about doesn't
// keep the others from being shown.
func TestSearchOneFails(t *testing.T) {
	w := searchWorld(t)
	w.stdin = "\n"
	w.gh.SetDelay(100 * time.Millisecond)
	go func() {
		for w.gh.Started() < 2 { // the search, then a/My-Tool, which isn't the one wanted
			time.Sleep(time.Millisecond)
		}
		w.gh.FailNext(1, http.StatusBadGateway)
	}()
	code, _, stderr := w.run("add", "my tool")
	if !strings.Contains(stderr, "d/my-tool") {
		t.Errorf("add = %d, %q; want the results that GitHub answered for", code, stderr)
	}
	if !strings.Contains(stderr, "a/My-Tool (GitHub didn't say what files it has)") {
		t.Errorf("add = %d, %q; want the one without an answer marked", code, stderr)
	}
}
