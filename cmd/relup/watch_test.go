package main

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

// watchWorld has a project for another system, o/phone, with the releases
// given, newest first; one with "-" is a pre-release. They came out an hour
// apart, the last one n hours after testNow.
func watchWorld(t *testing.T, tags ...string) *world {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	w.releasePhone(0, tags...)
	return w
}

func (w *world) releasePhone(n int, tags ...string) {
	var releases []githubtest.Release
	for i, tag := range tags {
		releases = append(releases, githubtest.Release{ID: int64(800 - i), TagName: tag, Prerelease: strings.Contains(tag, "-"), PublishedAt: testNow.Add(time.Duration(n-i) * time.Hour),
			Assets: []githubtest.Asset{{ID: int64(800 - i), Name: "phone.apk", Data: []byte("a")}}})
	}
	w.gh.AddRepo(githubtest.Repo{ID: 80, Owner: "o", Name: "phone", Description: "For phones", Releases: releases})
}

// news returns what watch shows at the time given after testNow.
func (w *world) news(later time.Duration) string {
	w.t.Helper()
	w.later = later
	code, stdout, stderr := w.run("watch")
	if code != exitOK {
		w.t.Fatalf("watch = %d, %q", code, stderr)
	}
	return stdout
}

const phonePage = "https://github.com/o/phone/releases/tag/"

// TestWatchNews checks what counts as news, and that an answer younger than an
// hour is used again and stays news.
func TestWatchNews(t *testing.T) {
	w := watchWorld(t, "v1")
	w.terminal = true
	if code, _, stderr := w.run("watch", "o/phone"); code != exitOK || stderr != "Watching o/phone: its latest release is v1, 15 December.\n" {
		t.Fatalf("watch o/phone = %d, %q", code, stderr)
	}
	old := "Nothing new:\n  o/phone  v1  15 December  " + phonePage + "v1\n"
	if got := w.news(0); got != old {
		t.Errorf("watch right after = %q, want %q", got, old)
	}
	w.releasePhone(2, "v3", "v2", "v1")
	if got := w.news(59 * time.Minute); got != old {
		t.Errorf("watch within the hour = %q, want %q", got, old)
	}
	fresh := "New since you last looked:\n  o/phone  v3  15 December, and 1 more  " + phonePage + "v3\n"
	before := len(w.gh.Requests())
	for _, later := range []time.Duration{3 * time.Hour, 3*time.Hour + 20*time.Minute} {
		if got := w.news(later); got != fresh {
			t.Errorf("watch after %v = %q, want %q", later, got, fresh)
		}
	}
	if n := len(w.gh.Requests()) - before; n != 1 {
		t.Errorf("two looks within an hour made %d requests, want 1", n)
	}
	if _, _, stderr := w.run("watch"); stderr != "Checked 20 min ago.\n" {
		t.Errorf("watch said %q, want the answer's age", stderr)
	}
	if got := w.news(5 * time.Hour); !strings.HasPrefix(got, "Nothing new:\n  o/phone  v3") {
		t.Errorf("watch once it was seen = %q", got)
	}
}

// TestWatchOtherAnswer checks that an answer another command got still brings
// its news.
func TestWatchOtherAnswer(t *testing.T) {
	w := watchWorld(t, "v1")
	w.run("watch", "o/phone")
	w.releasePhone(1, "v2", "v1")
	w.later = 2 * time.Hour
	w.run("add", "o/phone") // it has no file: only GitHub is asked
	if got := w.news(2*time.Hour + time.Minute); !strings.HasSuffix(got, "\t1\n") {
		t.Errorf("watch = %q, want one new release", got)
	}
}

func TestWatchGitHubFails(t *testing.T) {
	w := watchWorld(t, "v1")
	w.run("watch", "o/phone")
	w.releasePhone(1, "v2", "v1")
	w.later = 2 * time.Hour
	w.gh.FailNext(1, http.StatusBadGateway)
	code, stdout, stderr := w.run("watch")
	if code != exitFailure || !strings.Contains(stdout, "\tv1\t") || !strings.Contains(stderr, "o/phone: GitHub isn't responding: answer 502; shown from the answer saved 2 h ago") {
		t.Errorf("watch with GitHub failing = %d, %q, %q", code, stdout, stderr)
	}
	if got := w.news(2 * time.Hour); !strings.Contains(got, "\tv2\t") || !strings.HasSuffix(got, "\t1\n") {
		t.Errorf("watch afterwards = %q, want v2 as news", got)
	}
}

// TestWatchSavedByOthers checks that an answer another command got, shown
// because GitHub fails now, doesn't count as looked at.
func TestWatchSavedByOthers(t *testing.T) {
	w := watchWorld(t, "v1")
	w.run("watch", "o/phone")
	w.releasePhone(1, "v2", "v1")
	w.later = 2 * time.Hour
	w.run("add", "o/phone")
	w.later = 4 * time.Hour
	w.gh.FailNext(1, http.StatusBadGateway)
	if code, stdout, _ := w.run("watch"); code != exitFailure || !strings.HasSuffix(stdout, "\t1\n") {
		t.Errorf("watch with GitHub failing = %d, %q; want v2 as news", code, stdout)
	}
	if got := w.news(4 * time.Hour); !strings.HasSuffix(got, "\t1\n") {
		t.Errorf("watch afterwards = %q, want v2 as news still", got)
	}
}

func TestWatchPrereleases(t *testing.T) {
	const question = "o/phone also publishes pre-releases. Show those too? [y/N] "
	for _, tt := range []struct {
		name, tags, stdin string
		asked             bool
		want              string
	}{
		{"no", "v2-beta v1", "\n", true, "v1  "},
		{"yes", "v2-beta v1", "y\n", true, "v2-beta (pre-release)  "},
		{"only final ones", "v2 v1", "", false, "v2  "},
		{"only pre-releases", "v2-beta v1-beta", "", false, "v2-beta (pre-release)  "},
		{"none at all", "", "", false, "no releases yet  -  https://github.com/o/phone\n"},
	} {
		w := watchWorld(t, strings.Fields(tt.tags)...)
		code, stderr := w.answer(tt.stdin, "watch", "o/phone")
		if code != exitOK || strings.Contains(stderr, question) != tt.asked {
			t.Errorf("%s: watch o/phone = %d, %q; want the question: %v", tt.name, code, stderr, tt.asked)
		}
		w.terminal = true
		if got := w.news(0); !strings.Contains(got, "o/phone  "+tt.want) {
			t.Errorf("%s: watch = %q, want %q", tt.name, got, tt.want)
		}
	}
	// One left out is no news either.
	w := watchWorld(t, "v1")
	w.run("watch", "o/phone")
	w.releasePhone(1, "v2-beta", "v1")
	if got := w.news(2 * time.Hour); !strings.Contains(got, "\tv1\t") || !strings.HasSuffix(got, "\t0\n") {
		t.Errorf("watch after a pre-release = %q, want nothing new", got)
	}
}

func (w *world) watched() string {
	var names []string
	for _, p := range w.config().Watched {
		names = append(names, p.Owner+"/"+p.Repo)
	}
	return strings.Join(names, " ")
}

// TestAddWatches checks that add puts a project with no file for this system
// on the watch list.
func TestAddWatches(t *testing.T) {
	w := watchWorld(t, "v1")
	for _, want := range []string{"It's on the watch list now: 'relup watch' shows its new releases", "it's on the watch list already"} {
		code, _, stderr := w.run("add", "o/phone")
		if code != exitFailure || !strings.Contains(stderr, "no recent release of o/phone has a file for this system") || !strings.Contains(stderr, want) {
			t.Errorf("add = %d, %q; want %q", code, stderr, want)
		}
		if got := w.watched(); got != "o/phone" {
			t.Errorf("watched %q, want o/phone once", got)
		}
	}
	if len(w.config().Programs) != 0 {
		t.Errorf("tracked %+v", w.config().Programs)
	}

	// A pre-release with a file is offered first.
	mixed := func(w *world) {
		w.gh.AddRepo(githubtest.Repo{ID: 81, Owner: "o", Name: "both", Releases: []githubtest.Release{
			{ID: 811, TagName: "v2-beta", Prerelease: true, PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 811, Name: "both-linux-amd64", Data: []byte(script1)}}},
			{ID: 810, TagName: "v1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 810, Name: "both.apk", Data: []byte("a")}}}}})
	}
	const question = "has a file for this system only in its pre-releases. Follow pre-releases?"
	mixed(w)
	if code, stderr := w.answer("n\n", "add", "o/both"); code != exitFailure || !strings.Contains(stderr, question) || w.watched() != "o/phone o/both" {
		t.Errorf("add, no to pre-releases = %d, %q, watched %q", code, stderr, w.watched())
	}
	w = watchWorld(t)
	mixed(w)
	if code, stderr := w.answer("y\n", "add", "o/both"); code != exitOK || !strings.Contains(stderr, "Installed both 2-beta") || w.watched() != "" {
		t.Errorf("add, yes to pre-releases = %d, %q, watched %q", code, stderr, w.watched())
	}
}

// TestWatchOrProgram checks that a project is in one place only.
func TestWatchOrProgram(t *testing.T) {
	w := watchWorld(t)
	w.release(72, "tool", "1", "tool-linux-amd64", script1)
	if code, _, stderr := w.run("watch", "o/tool"); code != exitOK {
		t.Fatalf("watch o/tool = %d, %q", code, stderr)
	}
	if code, stdout, _ := w.run("list"); code != exitOK || stdout != "" {
		t.Errorf("list = %d, %q; want nothing", code, stdout)
	}
	if code, _, stderr := w.run("add", "o/tool"); code != exitOK || !strings.HasSuffix(stderr, "o/tool is off the watch list: 'relup check' shows its new versions.\n") {
		t.Errorf("add o/tool = %d, %q", code, stderr)
	}
	if w.watched() != "" {
		t.Errorf("still watched: %q", w.watched())
	}
	if code, _, stderr := w.run("watch", "o/tool"); code != exitFailure || !strings.Contains(stderr, "one of your programs already, as tool") || w.watched() != "" {
		t.Errorf("watch of a program = %d, %q", code, stderr)
	}

	// Tracked, but its package isn't installed: it stays on the list until it is.
	w = packageWorld(t, "", "refuse")
	w.run("watch", "o/send")
	if w.answer("", "add", "o/send"); w.watched() != "o/send" {
		t.Errorf("after a no to dnf watched %q, want o/send", w.watched())
	}
	w.fakeTools("", "install")
	if code, stderr := w.answer("y\n", "update", "send"); code != exitOK || w.watched() != "" {
		t.Errorf("update = %d, %q, watched %q", code, stderr, w.watched())
	}
}

func TestUnwatch(t *testing.T) {
	w := watchWorld(t, "v1")
	w.gh.AddRepo(githubtest.Repo{ID: 82, Owner: "p", Name: "phone"})
	if code, _, stderr := w.run("watch"); code != exitOK || !strings.Contains(stderr, "Nothing is watched yet") {
		t.Errorf("watch with nothing = %d, %q", code, stderr)
	}
	w.run("watch", "o/phone")
	w.run("watch", "p/phone")
	if code, _, stderr := w.run("watch", "o/phone"); code != exitFailure || !strings.Contains(stderr, "on the watch list already") {
		t.Errorf("watch again = %d, %q", code, stderr)
	}
	if code, _, stderr := w.run("unwatch", "phone"); code != exitFailure || !strings.Contains(stderr, "name one of o/phone, p/phone") {
		t.Errorf("unwatch of two = %d, %q", code, stderr)
	}
	if code, _, stderr := w.run("unwatch", "https://github.com/O/Phone"); code != exitOK || stderr != "Stopped watching o/phone.\n" || w.watched() != "p/phone" {
		t.Errorf("unwatch by link = %d, %q, watched %q", code, stderr, w.watched())
	}
	if code, _, stderr := w.run("unwatch", "Phone"); code != exitOK || w.watched() != "" {
		t.Errorf("unwatch by name = %d, %q, watched %q", code, stderr, w.watched())
	}
	if code, _, stderr := w.run("unwatch", "phone"); code != exitFailure || !strings.Contains(stderr, "phone isn't on the watch list") {
		t.Errorf("unwatch of nothing = %d, %q", code, stderr)
	}
}

// TestWatchSearch checks that a search for watch makes one request, and
// doesn't talk of files.
func TestWatchSearch(t *testing.T) {
	w := searchWorld(t)
	w.stdin = "3\n"
	code, _, stderr := w.run("watch", "my", "tool")
	if code != exitOK || strings.Contains(stderr, "no file") || w.watched() != "c/my-tool-docs" {
		t.Errorf("watch my tool = %d, %q, watched %q", code, stderr, w.watched())
	}
	if n := len(w.gh.Requests()); n != 2 {
		t.Errorf("watch made %d requests, want the search and one project's releases", n)
	}
}

// TestWatchRenamed checks that a project is followed by its ID, and unwatched
// by its new name.
func TestWatchRenamed(t *testing.T) {
	w := watchWorld(t, "v1")
	w.run("watch", "o/phone")
	w.gh.AddRepo(githubtest.Repo{ID: 80, Owner: "q", Name: "mobile", Releases: []githubtest.Release{{ID: 8, TagName: "a/v2", PublishedAt: testNow.Add(time.Hour)}}})
	if got, want := w.news(2*time.Hour), "q/mobile\ta/v2\t2026-12-15T13:00:00Z\thttps://github.com/q/mobile/releases/tag/a%2Fv2\t1\n"; got != want {
		t.Errorf("watch = %q, want %q", got, want)
	}
	if code, _, stderr := w.run("unwatch", "mobile"); code != exitOK {
		t.Errorf("unwatch mobile = %d, %q", code, stderr)
	}
}

// TestWatchPromoted checks that a pre-release that was left out is news once
// it's the final release: GitHub keeps its date.
func TestWatchPromoted(t *testing.T) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	publish := func(v2, pre bool) {
		rs := []githubtest.Release{{ID: 1, TagName: "v1", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 1, Name: "phone.apk", Data: []byte("a")}}}}
		if v2 {
			rs = append([]githubtest.Release{{ID: 2, TagName: "v2", Prerelease: pre, PublishedAt: testNow.Add(24 * time.Hour), Assets: []githubtest.Asset{{ID: 2, Name: "phone.apk", Data: []byte("b")}}}}, rs...)
		}
		w.gh.AddRepo(githubtest.Repo{ID: 80, Owner: "o", Name: "phone", Releases: rs})
	}
	publish(false, false)
	if code, _, stderr := w.run("watch", "o/phone"); code != exitOK {
		t.Fatalf("watch o/phone = %d, %q", code, stderr)
	}
	publish(true, true) // day 1: v2 as a pre-release, left out
	if got := w.news(48 * time.Hour); !strings.Contains(got, "\tv1\t") {
		t.Fatalf("watch with a pre-release = %q, want v1", got)
	}
	publish(true, false) // day 3: the same release is final now
	if got := w.news(96 * time.Hour); !strings.Contains(got, "\tv2\t") || !strings.HasSuffix(got, "\t1\n") {
		t.Errorf("watch once v2 is final = %q, want v2 as 1 new release: it was never shown", got)
	}
}

// TestWatchWithinTheHour checks that another command asking GitHub in between
// doesn't end the news.
func TestWatchWithinTheHour(t *testing.T) {
	w := watchWorld(t, "v1")
	w.run("watch", "o/phone")
	w.releasePhone(1, "v2", "v1")
	first := w.news(3 * time.Hour)
	w.later = 3*time.Hour + 10*time.Minute
	w.run("add", "o/phone")
	if got := w.news(3*time.Hour + 20*time.Minute); got != first {
		t.Errorf("watch 20 minutes later = %q, want %q", got, first)
	}
}

// TestPinLeavesWatchList checks that a program pin installs is off the watch list.
func TestPinLeavesWatchList(t *testing.T) {
	w := packageWorld(t, "", "refuse")
	w.run("watch", "o/send")
	w.answer("", "add", "o/send")
	w.fakeTools("", "install")
	code, stderr := w.answer("y\n", "pin", "send", "1.19.1")
	if _, st := w.installed("send"); code != exitOK || st.Package != "send_app" {
		t.Fatalf("pin = %d, %q", code, stderr)
	}
	if w.watched() != "" {
		t.Errorf("after pin installed send, watched %q, want nothing; it said %q", w.watched(), stderr)
	}
}
