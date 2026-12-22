package main

import (
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

// skipWorld has the program tool at 1.0, with 2.0 released.
func skipWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	w.releaseTool("1.0")
	w.mustAdd("tool")
	w.releaseTool("2.0", "1.0")
	return w
}

// releaseTool makes versions, newest first, the releases of tool.
func (w *world) releaseTool(versions ...string) {
	var releases []githubtest.Release
	for i, v := range versions {
		id := int64(900 + len(versions) - i)
		releases = append(releases, githubtest.Release{ID: id, TagName: "v" + v, PublishedAt: testNow.Add(-time.Duration(i) * time.Hour), Assets: []githubtest.Asset{
			{ID: id, Name: "tool-linux-amd64", Data: []byte("#!/bin/sh\necho " + v + "\n")}}})
	}
	w.gh.AddRepo(githubtest.Repo{ID: 9, Owner: "o", Name: "tool", Releases: releases})
}

func TestSkip(t *testing.T) {
	w := skipWorld(t)
	for range 2 { // twice is once
		if code, _, stderr := w.run("skip", "tool", "v2.0"); code != exitOK || stderr != "Skipped tool 2.0.\n" {
			t.Fatalf("skip = %d, %q", code, stderr)
		}
	}
	if got := w.config().Programs[0].Skipped; !slices.Equal(got, []string{"2.0"}) {
		t.Errorf("skipped %q, want 2.0", got)
	}
	if code, out, _ := w.run("check"); code != exitOK || out != "tool\t1.0\t1.0\tcurrent\n" {
		t.Errorf("check = %d, %q; want no update", code, out)
	}
	if code, out, _ := w.run("update"); code != exitOK || out != "tool\t1.0\t1.0\tcurrent\n" {
		t.Errorf("update = %d, %q; want nothing to do", code, out)
	}
	if _, out, _ := w.run("info", "tool"); !strings.Contains(out, "Skipped\t2.0\n") {
		t.Errorf("info = %q, want the skipped version", out)
	}
	w.releaseTool("3.0", "2.0", "1.0")
	if code, out, _ := w.run("update"); code != exitOK || out != "tool\t1.0\t3.0\tupdated\n" {
		t.Errorf("update with a later version = %d, %q; want it installed", code, out)
	}
}

func TestSkipRefused(t *testing.T) {
	for _, tt := range []struct{ name, version, want string }{
		{"installed", "1.0", "tool 1.0 is installed already"},
		{"mistyped", "2.1", "no release 2.1"},
		{"not a version", "newest", "isn't a version"},
	} {
		w := skipWorld(t)
		if code, _, stderr := w.run("skip", "tool", tt.version); code != exitFailure || !strings.Contains(stderr, tt.want) || len(w.config().Programs[0].Skipped) != 0 {
			t.Errorf("%s: skip = %d, %q; want %q and nothing skipped", tt.name, code, stderr, tt.want)
		}
	}
}

// TestSkipOffline checks that a saved answer is enough.
func TestSkipOffline(t *testing.T) {
	w := skipWorld(t)
	w.run("check")
	w.gh.FailNext(100, http.StatusBadGateway)
	if code, _, stderr := w.run("skip", "tool", "2.0"); code != exitOK {
		t.Errorf("skip with GitHub failing = %d, %q; want it done", code, stderr)
	}
}

// TestSkipThenPin checks that pinning a skipped version ends the skip.
func TestSkipThenPin(t *testing.T) {
	w := skipWorld(t)
	w.run("skip", "tool", "2.0")
	code, _, stderr := w.run("pin", "tool", "2.0")
	if _, st := w.installed("tool"); code != exitOK || st.Version != "2.0" || len(w.config().Programs[0].Skipped) != 0 {
		t.Errorf("pin = %d, %q, installed %q, skipped %q; want 2.0, no longer skipped", code, stderr, st.Version, w.config().Programs[0].Skipped)
	}
}
