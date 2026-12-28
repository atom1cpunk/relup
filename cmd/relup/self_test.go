package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

// saying is a program that says it's relup, of version.
func saying(version string) string { return "#!/bin/sh\necho relup " + version + "\n" }

// selfWorld is a world where relup, itself at version running, has these
// releases: tag to its file's content. The file is named as relup's are, but
// for "bash:" before the tag, which has the Bash program's name.
func selfWorld(t *testing.T, running string, releases map[string]string) (w *world, self string) {
	t.Helper()
	w = newWorld(t)
	w.version = buildVersion{Version: running, Release: true}
	repo := githubtest.Repo{ID: selfRepoID, Owner: "atom1cpunk", Name: "relup"}
	id := int64(1000)
	for tag, data := range releases {
		id++
		tag, bash := strings.CutPrefix(tag, "bash:")
		file := "relup-" + tag + "-linux-amd64"
		if bash {
			file = "relup"
		}
		repo.Releases = append(repo.Releases, githubtest.Release{ID: id, TagName: "v" + tag, Prerelease: strings.Contains(tag, "-"), PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{
			{ID: id * 10, Name: file, Data: []byte(data)}, {ID: id*10 + 1, Name: "relup-" + tag + "-linux-arm64", Data: []byte("arm")}}})
	}
	w.gh.AddRepo(repo)
	return w, w.put(filepath.Join(w.home, "relup-itself"), saying(running))
}

func TestSelfUpdate(t *testing.T) {
	for _, tt := range []struct {
		name, running string
		releases      map[string]string
		wantCode      int
		wantNow       string // the version in place afterwards
		wantInStderr  string
	}{
		{"a newer pre-release", "0.5.0-alpha.1", map[string]string{"0.5.0-alpha.1": "", "0.5.0-alpha.2": saying("0.5.0-alpha.2")}, exitOK, "0.5.0-alpha.2", "Updated relup from 0.5.0-alpha.1 to 0.5.0-alpha.2."},
		{"from a pre-release to the release", "0.5.0-beta.1", map[string]string{"0.5.0-beta.2": "", "0.5.0": saying("0.5.0")}, exitOK, "0.5.0", "to 0.5.0."},
		{"a release doesn't get pre-releases", "0.5.0", map[string]string{"0.5.0": "", "0.6.0-alpha.1": saying("0.6.0-alpha.1")}, exitOK, "0.5.0", "relup 0.5.0 is the newest version."},
		{"the Bash program is never taken", "0.4.0-alpha.1", map[string]string{"bash:0.4.1": saying("0.4.1")}, exitOK, "0.4.0-alpha.1", "is the newest version."},
		{"never an older one", "0.5.0", map[string]string{"0.4.9": saying("0.4.9")}, exitOK, "0.5.0", "is the newest version."},
		{"it says another version", "0.5.0", map[string]string{"0.5.1": saying("0.5.0")}, exitFailure, "0.5.0", "says it's another one"},
		{"it doesn't run", "0.5.0", map[string]string{"0.5.1": "#!/bin/sh\nexit 1\n"}, exitFailure, "0.5.0", "doesn't run"},
		{"it isn't a program", "0.5.0", map[string]string{"0.5.1": "<html>"}, exitFailure, "0.5.0", "it isn't a program"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, self := selfWorld(t, tt.running, tt.releases)
			code, _, stderr := w.run("self-update")
			if code != tt.wantCode || !strings.Contains(stderr, tt.wantInStderr) {
				t.Errorf("self-update = %d, %q; want %d, %q", code, stderr, tt.wantCode, tt.wantInStderr)
			}
			if data, _ := os.ReadFile(self); string(data) != saying(tt.wantNow) {
				t.Errorf("relup is %q, want %s", data, tt.wantNow)
			}
			if left, _ := os.ReadDir(w.dirs().TempRoot()); len(left) != 0 {
				t.Errorf("the temp folder has %v", left)
			}
		})
	}
	newer := map[string]string{"0.6.0": saying("0.6.0")}
	t.Run("a development build", func(t *testing.T) {
		w, self := selfWorld(t, "0.5.0", newer)
		w.version = buildVersion{Version: "v0.5.1-0.20261222120000-abcdef123456"}
		code, _, stderr := w.run("self-update")
		if data, _ := os.ReadFile(self); code != exitFailure || string(data) != saying("0.5.0") || !strings.Contains(stderr, "doesn't update itself") {
			t.Errorf("self-update = %d, %q; want it refused", code, stderr)
		}
	})
	t.Run("GitHub failing", func(t *testing.T) {
		w, self := selfWorld(t, "0.5.0", newer)
		w.trackTool(t)
		w.run("check") // saves the answer
		w.gh.FailNext(1, http.StatusBadGateway)
		code, _, stderr := w.run("self-update")
		if data, _ := os.ReadFile(self); code != exitFailure || string(data) != saying("0.5.0") {
			t.Errorf("self-update = %d, %q; want nothing installed from a saved answer", code, stderr)
		}
	})
}

// trackTool tracks a program, so check has something to ask about.
func (w *world) trackTool(t *testing.T) {
	t.Helper()
	w.releaseTool("1.0")
	w.vars["PATH"] = w.dirs().Bin
	w.mustAdd("tool")
}

// TestSelfNote checks that check and update say when there's a newer relup,
// and only say it.
func TestSelfNote(t *testing.T) {
	const note = "relup 0.6.0 is available: 'relup self-update' installs it.\n"
	w, self := selfWorld(t, "0.5.0", map[string]string{"0.6.0": saying("0.6.0")})
	w.trackTool(t)
	for _, tt := range []struct {
		args string
		want bool
	}{{"check", true}, {"update", true}, {"check --quiet", false}, {"list", false}} {
		if code, _, stderr := w.run(strings.Fields(tt.args)...); code != exitOK || strings.Contains(stderr, note) != tt.want {
			t.Errorf("%s = %d, %q; want the note: %v", tt.args, code, stderr, tt.want)
		}
	}
	if data, _ := os.ReadFile(self); string(data) != saying("0.5.0") {
		t.Errorf("relup is %q, want it left", data)
	}
	w.version = buildVersion{Version: "(devel)"}
	if _, _, stderr := w.run("check"); strings.Contains(stderr, "is available") {
		t.Errorf("a development build says %q", stderr)
	}
}

// TestSelfUpdateNoDigest checks that relup's own update says it too.
func TestSelfUpdateNoDigest(t *testing.T) {
	for _, args := range [][]string{{"self-update"}, {"self-update", "--quiet"}} {
		w, _ := selfWorld(t, "0.5.0", nil)
		w.gh.AddRepo(githubtest.Repo{ID: selfRepoID, Owner: "atom1cpunk", Name: "relup", Releases: []githubtest.Release{{ID: 20, TagName: "v0.6.0", PublishedAt: testNow, Assets: []githubtest.Asset{
			{ID: 21, Name: "relup-0.6.0-linux-amd64", Data: []byte(saying("0.6.0")), NoDigest: true}}}}})
		if code, _, stderr := w.run(args...); code != exitOK || !strings.HasSuffix(stderr, "Updated relup from 0.5.0 to 0.6.0 (no digest).\n") {
			t.Errorf("%v = %d, %q; want it to say there was no digest", args, code, stderr)
		}
	}
}
