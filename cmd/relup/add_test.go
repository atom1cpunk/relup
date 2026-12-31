package main

import (
	"bytes"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

func gz(t *testing.T, body string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	if _, err := z.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestPackedProgram checks a compressed program from add to remove, and that
// it isn't taken for one that updated itself.
func TestPackedProgram(t *testing.T) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	w.release(72, "tool", "1", "tool_{v}_linux_amd64.gz", string(gz(t, script1)))
	if code, _, stderr := w.run("add", "o/tool"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	if body, st := w.installed("tool"); body != script1 || st.Version != "1" {
		t.Errorf("installed %q, recorded %+v", body, st)
	}
	w.release(72, "tool", "2", "tool_{v}_linux_amd64.gz", string(gz(t, script2)))
	if code, _, stderr := w.run("update"); code != exitOK || strings.Contains(stderr, "updates itself") {
		t.Errorf("update = %d, %q", code, stderr)
	}
	if body, st := w.installed("tool"); body != script2 || st.Version != "2" {
		t.Errorf("after the update %q, recorded %+v", body, st)
	}
	if err := os.WriteFile(filepath.Join(w.dirs().Bin, "tool"), []byte(itsOwn), 0o700); err != nil { //nolint:gosec // G306: a program
		t.Fatal(err)
	}
	if code, _, stderr := w.run("update"); code != exitOK || !strings.Contains(stderr, "tool updates itself") {
		t.Errorf("update of one that changed = %d, %q", code, stderr)
	}
	if code, _, stderr := w.run("remove", "tool", "--yes"); code != exitOK {
		t.Errorf("remove = %d, %q", code, stderr)
	}
	if body, _ := w.installed("tool"); body != "" {
		t.Errorf("after remove there's still %q", body)
	}
	// What's in the file must be a program.
	w.release(73, "page", "1", "page_{v}_linux_amd64.gz", string(gz(t, "<html>")))
	if code, _, stderr := w.run("add", "o/page"); code != exitFailure || !strings.Contains(stderr, "it isn't a program") {
		t.Errorf("add of a web page = %d, %q", code, stderr)
	}
}

// TestAddReleaseLink checks that a link to one release means the program that
// release is of, and that another version is said.
func TestAddReleaseLink(t *testing.T) {
	const at = "https://github.com/ente-io/ente/releases/"
	const old = "The link is to auth-v4.0.0; this adds the newest, 4.4.27."
	for _, tt := range []struct {
		name, link string
		wantCode   int
		want, not  string
		tracked    string
	}{
		{"one of two programs", at + "tag/cli-v0.2.3", exitOK, "Installed ente-cli 0.2.3", "The link is to", "ente-cli"},
		{"a file's link", at + "download/auth-v4.4.27/ente-auth-v4.4.27-x86_64.AppImage", exitOK, "Installed ente-auth 4.4.27", "The link is to", "ente-auth"},
		{"an older version", at + "tag/auth-v4.0.0", exitOK, old, "Which one?", "ente-auth"},
		{"a program with no file", at + "tag/photos-v1.0.0", exitFailure, "the link is to photos-v1.0.0, and no recent release of that program has a file", "Which one?", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := newWorld(t)
			code, _, stderr := w.run("add", tt.link)
			if code != tt.wantCode || !strings.Contains(stderr, tt.want) || strings.Contains(stderr, tt.not) {
				t.Errorf("add = %d, %q; want %d, %q and not %q", code, stderr, tt.wantCode, tt.want, tt.not)
			}
			var names []string
			for _, p := range w.config().Programs {
				names = append(names, p.Name)
			}
			if got := strings.Join(names, " "); got != tt.tracked {
				t.Errorf("tracked %q, want %q", got, tt.tracked)
			}
		})
	}
	// One that's tracked already isn't another program.
	w := newWorld(t)
	w.run("add", at+"tag/cli-v0.2.3")
	if code, _, stderr := w.run("add", at+"tag/cli-v0.2.3"); code != exitFailure || !strings.Contains(stderr, "already tracked as ente-cli") {
		t.Errorf("add again = %d, %q", code, stderr)
	}
}

// hidingWorld has a project with a package whose older release had a single
// file, which is in ~/.local/bin.
func hidingWorld(t *testing.T, installed, dnf string) (w *world, file string) {
	w = packageWorld(t, installed, dnf)
	w.vars["PATH"] = w.dirs().Bin
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{
		{ID: 51, TagName: "v1.19.1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{
			{ID: 510, Name: "Send-1.19.1-linux-x86-64.rpm", Data: []byte(thisPackage)}}},
		{ID: 50, TagName: "v1.18.0", PublishedAt: testNow.Add(-48 * time.Hour), Assets: []githubtest.Asset{
			{ID: 500, Name: "send-linux-amd64", Data: []byte(script1)}}},
	}})
	file = w.put(filepath.Join(w.dirs().Bin, "send"), script1)
	if err := os.Chmod(file, 0o700); err != nil { //nolint:gosec // G302: a program
		t.Fatal(err)
	}
	return w, file
}

func TestFileHidesPackage(t *testing.T) {
	const question = "would hide the project's package. Replace it with the package?"
	for _, tt := range []struct {
		name, installed, dnf string
		stdin                string
		args                 []string
		script               bool
		wantCode             int
		want                 string
		stays                bool // the file
		tracked              int
	}{
		{"yes", "", "install", "y\n", nil, false, exitOK, "the package replaces it", false, 1},
		{"no", "", "install", "n\n", nil, false, exitOK, "Nothing changed", true, 0},
		{"yes, but no to dnf", "", "refuse", "y\n", nil, false, exitFailure, "send wasn't installed", true, 1},
		{"the package is there too", thisPackage, "refuse", "y\n", nil, false, exitOK, "the package replaces it", false, 1},
		{"--yes", "", "install", "", []string{"--yes"}, false, exitOK, "the package replaces it", false, 1},
		{"a script", "", "install", "", nil, true, exitSkipped, "needs a person", true, 0},
		{"a script with --yes", "", "install", "", []string{"--yes"}, true, exitSkipped, "needs a person", true, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, file := hidingWorld(t, tt.installed, tt.dnf)
			var code int
			var stderr string
			args := append([]string{"add", "o/send"}, tt.args...)
			if tt.script {
				code, _, stderr = w.run(args...)
			} else {
				code, stderr = w.answer(tt.stdin, args...)
			}
			if code != tt.wantCode || !strings.Contains(stderr, tt.want) {
				t.Errorf("add = %d, %q; want %d, %q", code, stderr, tt.wantCode, tt.want)
			}
			if asked := strings.Contains(stderr, question); asked != (tt.stdin != "") {
				t.Errorf("add said %q; want the question: %v", stderr, tt.stdin != "")
			}
			if _, err := os.Lstat(file); (err == nil) != tt.stays {
				t.Errorf("the file: %v; want it to stay: %v", err, tt.stays)
			}
			if n := len(w.config().Programs); n != tt.tracked {
				t.Errorf("%d programs tracked, want %d", n, tt.tracked)
			}
		})
	}
}

// TestFileHidesPackageLater checks that the question comes again when the
// package tool was told no the first time.
func TestFileHidesPackageLater(t *testing.T) {
	for _, command := range [][]string{{"add", "o/send"}, {"update", "send"}} {
		w, file := hidingWorld(t, "", "refuse")
		w.answer("y\n", "add", "o/send")
		w.fakeTools("", "install")
		stdin := "y\n"
		if command[0] == "update" {
			stdin = "y\ny\n" // first: install it now?
		}
		code, stderr := w.answer(stdin, command...)
		if _, err := os.Lstat(file); code != exitOK || !strings.Contains(stderr, "Removed "+file) || err == nil {
			t.Errorf("%v = %d, %q, the file: %v; want it replaced", command, code, stderr, err)
		}
		if _, st := w.installed("send"); st.Package != "send_app" {
			t.Errorf("%v recorded %+v, want the package", command, st)
		}
	}
}

// TestUnknownFileStays checks that a file relup doesn't recognise is never
// removed for a package.
func TestUnknownFileStays(t *testing.T) {
	w, file := hidingWorld(t, "", "install")
	w.put(file, itsOwn)
	if code, stderr := w.answer("", "add", "o/send"); code != exitOK || strings.Contains(stderr, "Replace it") || read(file) != itsOwn {
		t.Errorf("add = %d, %q, the file %q; want it left alone", code, stderr, read(file))
	}
}

func TestArchivedMarked(t *testing.T) {
	w := searchWorld(t)
	w.gh.AddRepo(githubtest.Repo{ID: 103, Owner: "c", Name: "my-tool-docs", Archived: true})
	w.gh.AddRepo(githubtest.Repo{ID: 105, Owner: "e", Name: "my-tool-old", Archived: true, Releases: []githubtest.Release{
		{ID: 1050, TagName: "v1", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 1050, Name: "my-tool-linux-amd64", Data: []byte(script1)}}}}})
	w.stdin = "\n"
	_, _, stderr := w.run("add", "my tool")
	for _, want := range []string{". e/my-tool-old (archived)\n", ". c/my-tool-docs (archived, no file for this system)\n", ". d/my-tool\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("the results are %q, want %q", stderr, want)
		}
	}
}
