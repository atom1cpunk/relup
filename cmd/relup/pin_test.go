package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

// pinWorld has the program tool at 2.0, with 3.0-beta.1, 2.0, 1.0 and 0.9
// released; 0.9's file has a name of its own and no digest.
func pinWorld(t *testing.T) *world {
	t.Helper()
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	w.gh.AddRepo(githubtest.Repo{ID: 9, Owner: "o", Name: "tool", Releases: []githubtest.Release{
		{ID: 93, TagName: "v3.0-beta.1", Prerelease: true, PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 930, Name: "tool-linux-amd64", Data: []byte("#!/bin/sh\necho 3\n")}}},
		{ID: 92, TagName: "v2.0", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 920, Name: "tool-linux-amd64", Data: []byte(script2)}}},
		{ID: 91, TagName: "v1.0", PublishedAt: testNow.Add(-2 * time.Hour), Assets: []githubtest.Asset{{ID: 910, Name: "tool-linux-amd64", Data: []byte(script1)}}},
		{ID: 90, TagName: "v0.9", PublishedAt: testNow.Add(-3 * time.Hour), Assets: []githubtest.Asset{{ID: 900, Name: "tool_x86_64_linux", Data: []byte("#!/bin/sh\necho 0.9\n"), NoDigest: true}}},
		{ID: 89, TagName: "v0.8", PublishedAt: testNow.Add(-4 * time.Hour), Assets: []githubtest.Asset{{ID: 890, Name: "tool.exe", Data: []byte("w")}}},
		{ID: 88, TagName: "v0.7", PublishedAt: testNow.Add(-5 * time.Hour), Assets: []githubtest.Asset{{ID: 880, Name: "tool-linux-amd64", Data: []byte("<html>")}}},
	}})
	w.mustAdd("tool")
	return w
}

func TestPin(t *testing.T) {
	for _, tt := range []struct {
		name, args   string
		wantCode     int
		wantVersion  string // installed
		wantPinned   string
		wantInStderr string
	}{
		{"as it is", "pin tool", exitOK, "2.0", "2.0", "Pinned tool at 2.0."},
		{"the version it has", "pin tool v2.0", exitOK, "2.0", "2.0", "Pinned tool at 2.0."},
		{"an older one", "pin tool 1.0", exitOK, "1.0", "1.0", "Installed tool 1.0 in place of 2.0."},
		{"a pre-release", "pin tool 3.0-beta.1", exitOK, "3.0-beta.1", "3.0-beta.1", "Updated tool from 2.0 to 3.0-beta.1."},
		{"another file name, no digest", "pin tool 0.9", exitOK, "0.9", "0.9", "in place of 2.0 (no digest)."},
		{"no file for this system", "pin tool 0.8", exitFailure, "2.0", "", "no release 0.8 with a file for this system"},
		{"not a program", "pin tool 0.7", exitFailure, "2.0", "", "it isn't a program"},
		{"no such version", "pin tool 5.0", exitFailure, "2.0", "", "no release 5.0"},
		{"not a version", "pin tool newest", exitFailure, "2.0", "", `"newest" isn't a version`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := pinWorld(t)
			code, _, stderr := w.run(strings.Fields(tt.args)...)
			_, st := w.installed("tool")
			pinned := w.config().Programs[0].Pinned
			if code != tt.wantCode || st.Version != tt.wantVersion || pinned != tt.wantPinned || !strings.Contains(stderr, tt.wantInStderr) {
				t.Errorf("%s = %d, %q, installed %q, pinned %q; want %d, %q, %q, %q",
					tt.args, code, stderr, st.Version, pinned, tt.wantCode, tt.wantInStderr, tt.wantVersion, tt.wantPinned)
			}
		})
	}
}

// TestPinHolds checks that a pinned program is never updated or reported as
// having an update, until it's released.
func TestPinHolds(t *testing.T) {
	w := pinWorld(t)
	w.run("pin", "tool", "1.0")
	if code, out, _ := w.run("check"); code != exitOK || out != "tool\t1.0\t2.0\tpinned\n" {
		t.Errorf("check = %d, %q; want it pinned, and no update", code, out)
	}
	for _, args := range []string{"update --yes", "update tool --yes"} {
		if code, out, stderr := w.run(strings.Fields(args)...); code != exitOK || out != "tool\t1.0\t-\tpinned\n" {
			t.Errorf("%s = %d, %q, %q; want it left", args, code, out, stderr)
		}
	}
	if body, _ := w.installed("tool"); body != script1 {
		t.Errorf("the program is %q, want 1.0", body)
	}
	if _, out, _ := w.run("info", "tool"); !strings.Contains(out, "Pinned\t1.0\n") {
		t.Errorf("info = %q, want it pinned", out)
	}
	if code, _, stderr := w.run("unpin", "tool"); code != exitOK || stderr != "Unpinned tool.\n" {
		t.Errorf("unpin = %d, %q", code, stderr)
	}
	if code, _, stderr := w.run("unpin", "tool"); code != exitOK || stderr != "tool isn't pinned.\n" {
		t.Errorf("unpin again = %d, %q", code, stderr)
	}
	if code, out, _ := w.run("update"); code != exitOK || out != "tool\t1.0\t2.0\tupdated\n" {
		t.Errorf("update after unpin = %d, %q", code, out)
	}
}

func TestPinNotInstalled(t *testing.T) {
	w := installWorld(t)
	if code, _, stderr := w.run("add", "o/tool"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	if code, _, stderr := w.run("pin", "tool"); code != exitFailure || !strings.Contains(stderr, "isn't installed") {
		t.Errorf("pin = %d, %q; want it to ask for a version", code, stderr)
	}
	code, _, stderr := w.run("pin", "tool", "1.0")
	if body, st := w.installed("tool"); code != exitOK || body != script1 || st.Version != "1.0" || w.config().Programs[0].Pinned != "1.0" {
		t.Errorf("pin = %d, %q, installed %q; want 1.0 installed and pinned", code, stderr, body)
	}
}

func TestPinPackage(t *testing.T) {
	for _, tt := range []struct {
		name, dnf             string
		person                bool
		wantCode              int
		wantVersion, wantHeld string
	}{
		{"an older one", "install", true, exitOK, "1.0", "1.0"},
		{"no to dnf", "refuse", true, exitFailure, "2.0", ""},
		{"a script", "install", false, exitSkipped, "2.0", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := packageWorld(t, "pa\t(none):2.0-1\tx86_64\n", tt.dnf)
			var releases []githubtest.Release
			for i, v := range []string{"2.0", "1.0"} {
				releases = append(releases, githubtest.Release{ID: int64(70 + i), TagName: "v" + v, PublishedAt: testNow.Add(-time.Duration(i) * time.Hour), Assets: []githubtest.Asset{
					{ID: int64(700 + i), Name: "pa-" + v + ".x86_64.rpm", Data: fmt.Appendf(nil, "pa\t(none):%s-1\tx86_64\n", v)}}})
			}
			w.gh.AddRepo(githubtest.Repo{ID: 7, Owner: "o", Name: "pa", Releases: releases})
			w.mustAdd("pa")
			w.person = tt.person
			code, _, stderr := w.run("pin", "pa", "1.0")
			if _, st := w.installed("pa"); code != tt.wantCode || st.Version != tt.wantVersion || w.config().Programs[0].Pinned != tt.wantHeld {
				t.Errorf("pin = %d, %q, recorded %q, pinned %q; want %d, %q, %q", code, stderr, st.Version, w.config().Programs[0].Pinned, tt.wantCode, tt.wantVersion, tt.wantHeld)
			}
		})
	}
}

// TestPinKind checks that an older release's file of the program's own kind is
// found, though the release has one of a preferred kind too.
func TestPinKind(t *testing.T) {
	w := packageWorld(t, "", "install")
	w.vars["PATH"] = w.dirs().Bin
	w.gh.AddRepo(githubtest.Repo{ID: 77, Owner: "o", Name: "app", Releases: []githubtest.Release{
		{ID: 772, TagName: "v2.0", PublishedAt: testNow, Assets: []githubtest.Asset{
			{ID: 7721, Name: "app-2.0-x86_64.AppImage", Data: elfHeader(true)}}},
		{ID: 771, TagName: "v1.0", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{
			{ID: 7711, Name: "App_1.0_amd64.AppImage", Data: elfHeader(true)},
			{ID: 7712, Name: "app-1.0.x86_64.rpm", Data: []byte("app\t(none):1.0-1\tx86_64\n")}}},
	}})
	w.mustAdd("app")
	code, _, stderr := w.run("pin", "app", "1.0", "--yes")
	if _, st := w.installed("app"); code != exitOK || st.Version != "1.0" {
		t.Errorf("pin app 1.0 = %d, %q, installed %q; want 1.0's AppImage installed", code, stderr, st.Version)
	}
}
