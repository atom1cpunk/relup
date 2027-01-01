package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

const toolTag = "https://github.com/o/tool/releases/tag/"

// linkWorld has the project o/tool: v3-beta (a pre-release), v2 and v1, each a
// single file.
func linkWorld(t *testing.T) *world {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	rel := func(id int64, tag, body string) githubtest.Release {
		return githubtest.Release{ID: id, TagName: tag, Prerelease: strings.Contains(tag, "-"), PublishedAt: testNow.Add(time.Duration(id-100) * time.Hour),
			Assets: []githubtest.Asset{{ID: id, Name: "tool-linux-amd64", Data: []byte(body)}}}
	}
	w.gh.AddRepo(githubtest.Repo{ID: 70, Owner: "o", Name: "tool", Releases: []githubtest.Release{rel(3, "v3-beta", script1+"# 3\n"), rel(2, "v2", script2), rel(1, "v1", script1)}})
	return w
}

// TestAddOtherVersion checks that a link to a version that isn't the newest is
// installed and pinned after a yes, and that nothing changes without one.
func TestAddOtherVersion(t *testing.T) {
	const older = "tool 1 is an older version; the newest is 2.\nIt will be pinned: updates skip it until you run 'relup unpin tool'.\nInstall 1? [y/N] "
	const no = "Nothing installed. For the newest version: relup add o/tool\n"
	for _, tt := range []struct {
		name, tag, stdin string
		args             []string
		script           bool
		wantCode         int
		want             string
		pinned           string // "" for nothing installed
	}{
		{"yes", "v1", "y\n", nil, false, exitOK, older + "Added tool (o/tool): 1, tool-linux-amd64.\n", "1"},
		{"yes, the end", "v1", "y\n", nil, false, exitOK, "Installed tool 1 as ~/.local/bin/tool, and pinned it.\n", "1"},
		{"no", "v1", "n\n", nil, false, exitOK, older + no, ""},
		{"Enter", "v1", "\n", nil, false, exitOK, older + no, ""},
		{"a pre-release", "v3-beta", "y\n", nil, false, exitOK, "tool 3-beta is a pre-release; the newest release is 2.\n", "3-beta"},
		{"a script", "v1", "", nil, true, exitSkipped, "the newest is 2. Installing it needs a person to confirm it, or --yes\n", ""},
		{"a script with --yes", "v1", "", []string{"--yes"}, true, exitOK, "and pinned it.\n", "1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := linkWorld(t)
			var code int
			var stderr string
			args := append([]string{"add", toolTag + tt.tag}, tt.args...)
			if tt.script {
				code, _, stderr = w.run(args...)
			} else {
				code, stderr = w.answer(tt.stdin, args...)
			}
			if code != tt.wantCode || !strings.Contains(stderr, tt.want) {
				t.Errorf("add = %d, %q; want %d, %q", code, stderr, tt.wantCode, tt.want)
			}
			body, st := w.installed("tool")
			if tt.pinned == "" {
				if len(w.config().Programs) != 0 || body != "" {
					t.Errorf("tracked %+v, installed %q; want nothing", w.config().Programs, body)
				}
				return
			}
			if got := w.config().Programs[0].Pinned; got != tt.pinned || st.Version != tt.pinned {
				t.Errorf("pinned at %q, installed %q; want %q", got, st.Version, tt.pinned)
			}
		})
	}

	w := linkWorld(t)
	if code, stderr := w.answer("", "add", toolTag+"v2"); code != exitOK || strings.Contains(stderr, "pinned") || w.config().Programs[0].Pinned != "" {
		t.Errorf("add of the newest = %d, %q; want no question and no pin", code, stderr)
	}
	if code, _, stderr := w.run("add", toolTag+"v1"); code != exitFailure || !strings.Contains(stderr, "already tracked as tool: 'relup pin tool 1' installs that version") {
		t.Errorf("add of an older one of an installed program = %d, %q", code, stderr)
	}

	// Pinned until unpin.
	w = linkWorld(t)
	w.answer("y\n", "add", toolTag+"v1")
	w.run("update")
	if body, _ := w.installed("tool"); body != script1 {
		t.Errorf("update replaced the pinned version with %q", body)
	}
	w.run("unpin", "tool")
	w.run("update")
	if body, _ := w.installed("tool"); body != script2 {
		t.Errorf("after unpin, update left %q", body)
	}
}

// TestAddOlderRenamed checks that after a link to an older version, whose file
// was named differently, the newest version is still found.
func TestAddOlderRenamed(t *testing.T) {
	for _, tt := range []struct {
		name   string
		newest []string // the newest release's files
		stdin  string   // the answer to update
	}{
		{"one file", []string{"tool_2_linux_amd64"}, ""},
		{"several to choose from", []string{"tool_2_linux_amd64", "tool-lite_2_linux_amd64"}, "2\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			w.vars["PATH"] = w.dirs().Bin
			newest := githubtest.Release{ID: 2, TagName: "v2", PublishedAt: testNow}
			for i, name := range tt.newest {
				newest.Assets = append(newest.Assets, githubtest.Asset{ID: int64(20 + i), Name: name, Data: []byte(script2)})
			}
			w.gh.AddRepo(githubtest.Repo{ID: 70, Owner: "o", Name: "tool", Releases: []githubtest.Release{newest,
				{ID: 1, TagName: "v1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 10, Name: "tool-linux-amd64", Data: []byte(script1)}}}}})
			if code, stderr := w.answer("y\n", "add", toolTag+"v1"); code != exitOK {
				t.Fatalf("add = %d, %q", code, stderr)
			}
			w.run("unpin", "tool")
			code, stderr := w.answer(tt.stdin, "update")
			if body, st := w.installed("tool"); code != exitOK || st.Version != "2" || body != script2 {
				t.Errorf("update after unpin = %d, %q, version %q; want version 2", code, stderr, st.Version)
			}
		})
	}
}

// TestAddOtherVersionThere checks a link to an older version when the
// project's file is in place already.
func TestAddOtherVersionThere(t *testing.T) {
	for _, tt := range []struct{ body, want, pinned string }{
		{script1, "tool 1 is already installed, and is pinned now.\n", "1"},
		{script2, "tool 2 is already installed.\nIt's newer than 1, so it stays.\n'relup pin tool 1' installs that one instead.\n", ""},
	} {
		w := linkWorld(t)
		file := w.put(filepath.Join(w.dirs().Bin, "tool"), tt.body)
		if err := os.Chmod(file, 0o700); err != nil { //nolint:gosec // G302: a program
			t.Fatal(err)
		}
		code, stderr := w.answer("y\n", "add", toolTag+"v1")
		if body, _ := w.installed("tool"); code != exitOK || !strings.Contains(stderr, tt.want) || body != tt.body || w.config().Programs[0].Pinned != tt.pinned {
			t.Errorf("add = %d, %q, pinned at %q; want %q", code, stderr, w.config().Programs[0].Pinned, tt.want)
		}
	}
}

// TestAddOlderPackage checks that a no to the package tool leaves an older
// version unpinned, and that the same link asks for that version again.
func TestAddOlderPackage(t *testing.T) {
	w := packageWorld(t, "", "refuse")
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{
		{ID: 52, TagName: "v1.20.0", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 520, Name: "Send-1.20.0-linux-x86-64.rpm", Data: []byte(newerPackage)}}},
		{ID: 51, TagName: "v1.19.1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 510, Name: "Send-1.19.1-linux-x86-64.rpm", Data: []byte(thisPackage)}}}}})
	const link = "https://github.com/o/send/releases/tag/v1.19.1"
	code, stderr := w.answer("y\n", "add", link)
	if code != exitFailure || !strings.HasSuffix(stderr, "\nsend wasn't installed.\n") || w.config().Programs[0].Pinned != "" {
		t.Errorf("add, no to dnf = %d, %q; want only that it wasn't installed, and no pin", code, stderr)
	}
	w.fakeTools("", "install")
	if code, stderr = w.answer("n\n", "add", link); code != exitOK || !strings.Contains(stderr, "send 1.19.1 is an older version; the newest is 1.20.0.") || w.packages() != "" {
		t.Errorf("add again, no = %d, %q", code, stderr)
	}
	code, stderr = w.answer("y\n", "add", link)
	if code != exitOK || !strings.Contains(stderr, "Installed send 1.19.1 as the package send_app, and pinned it.\n") || w.packages() != thisPackage || w.config().Programs[0].Pinned != "1.19.1" {
		t.Errorf("add again, yes = %d, %q; pinned at %q", code, stderr, w.config().Programs[0].Pinned)
	}
}

// TestPackageToolSaid checks that a no to the package tool says only what
// wasn't done, --quiet included.
func TestPackageToolSaid(t *testing.T) {
	w := packageWorld(t, "", "refuse")
	if code, stderr := w.answer("", "add", "o/send", "--quiet"); code != exitFailure || !strings.HasSuffix(stderr, "send wasn't installed.\n") {
		t.Errorf("add --quiet = %d, %q", code, stderr)
	}
	w.fakeTools(thisPackage, "refuse")
	w.answer("", "add", "o/send")
	if code, stderr := w.answer("1\n", "remove", "send"); code != exitFailure || !strings.HasSuffix(stderr, "\nsend wasn't removed.\n") {
		t.Errorf("remove = %d, %q", code, stderr)
	}
}

// TestInfoPaths checks that info shows the home folder as ~ to a person, and
// whole to a script.
func TestInfoPaths(t *testing.T) {
	w := linkWorld(t)
	w.run("add", "o/tool")
	if _, out, _ := w.run("info", "tool"); !strings.Contains(out, "Command\t"+w.dirs().Bin+"/tool\n") {
		t.Errorf("info for a script = %q", out)
	}
	w.terminal = true
	if _, out, _ := w.run("info", "tool"); !strings.Contains(out, "  ~/.local/bin/tool\n") || strings.Contains(out, w.home) {
		t.Errorf("info in a terminal = %q", out)
	}
}
