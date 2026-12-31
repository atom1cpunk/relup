package main

import (
	"bytes"
	"compress/gzip"
	"context"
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
// release is of.
func TestAddReleaseLink(t *testing.T) {
	const at = "https://github.com/ente-io/ente/releases/"
	for _, tt := range []struct {
		name, link string
		wantCode   int
		want, not  string
		tracked    string
	}{
		{"one of two programs", at + "tag/cli-v0.2.3", exitOK, "Installed ente-cli 0.2.3", "pinned", "ente-cli"},
		{"a file's link", at + "download/auth-v4.4.27/ente-auth-v4.4.27-x86_64.AppImage", exitOK, "Installed ente-auth 4.4.27", "pinned", "ente-auth"},
		{"a version that isn't there", at + "tag/auth-v4.0.0", exitFailure, "there's no release auth-v4.0.0 with a file for this system", "Installed", ""},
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
	const question = "send 1.18.0 is already here as a single file: ~/.local/bin/send\nReplace it with the project's package? [y/N] "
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
		if _, err := os.Lstat(file); code != exitOK || !strings.Contains(stderr, "Removed ~/.local/bin/send: ") || err == nil {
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

// rollingRepo has a rolling build for this system, and with final a normal
// release too.
func rollingRepo(final bool) githubtest.Repo {
	rs := []githubtest.Release{{ID: 9, TagName: "nightly", Name: "Nightly", PublishedAt: testNow, Assets: []githubtest.Asset{{ID: 9, Name: "vim-linux-amd64", Data: []byte(script1)}}}}
	if final {
		rs = append(rs, githubtest.Release{ID: 8, TagName: "v1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{{ID: 8, Name: "vim-linux-amd64", Data: []byte(script2)}}})
	}
	return githubtest.Repo{ID: 90, Owner: "o", Name: "vim", Releases: rs}
}

// TestAddRollingOnly checks that the reason is said, and nothing is watched.
func TestAddRollingOnly(t *testing.T) {
	w := newWorld(t)
	w.gh.AddRepo(rollingRepo(false))
	code, _, stderr := w.run("add", "o/vim")
	if !strings.Contains(stderr, "only a rolling build for this system (") || w.watched() != "" {
		t.Errorf("add = %d, %q; want it to say that rolling builds aren't supported", code, stderr)
	}
}

// TestAddRollingLink checks that a link to a rolling build says why it's refused.
func TestAddRollingLink(t *testing.T) {
	w := newWorld(t)
	w.gh.AddRepo(rollingRepo(true))
	code, _, stderr := w.run("add", "https://github.com/o/vim/releases/tag/nightly")
	if code != exitFailure || !strings.Contains(stderr, "the link is to nightly, a rolling build") {
		t.Errorf("add = %d, %q; the release linked to has vim-linux-amd64", code, stderr)
	}
}

// TestStopWhilePackageReplacesFile checks that a stop while dnf works still
// ends with the file gone that the package replaces.
func TestStopWhilePackageReplacesFile(t *testing.T) {
	w, file := hidingWorld(t, "", "install")
	started := filepath.Join(w.home, "started")
	w.replaceTool("dnf5", strings.Replace(fakeDNF, "shift\nfor file", "touch '"+started+"'; sleep 1; shift\nfor file", 1))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for range 1000 {
			if _, err := os.Stat(started); err == nil {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	f, err := os.Open(w.put(filepath.Join(w.home, "answers"), "y\n"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	w.person = true
	_, _, stderr := w.runCtx(ctx, f, "add", "o/send")
	if _, st := w.installed("send"); st.Package != "send_app" {
		t.Fatalf("add said %q; the package isn't recorded: %+v", stderr, st)
	}
	_, again := w.answer("y\ny\n", "add", "o/send")
	_, update := w.answer("y\ny\n", "update", "send")
	if _, err := os.Lstat(file); err == nil {
		t.Errorf("the package is installed and %s still hides it\nadd, stopped: %q\nadd again: %q\nupdate: %q", file, stderr, again, update)
	}
}

// TestUpdateReplacesRecordedFile checks that update asks about a file relup
// installed itself, when the settings were lost and the package comes now.
func TestUpdateReplacesRecordedFile(t *testing.T) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	w.release(5, "send", "1.18.0", "send-linux-amd64", script1)
	w.mustAdd("send")
	if err := os.Remove(w.dirs().ConfigFile()); err != nil {
		t.Fatal(err)
	}
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{
		{ID: 51, TagName: "v1.19.1", PublishedAt: testNow.Add(time.Hour), Assets: []githubtest.Asset{
			{ID: 510, Name: "Send-1.19.1-linux-x86-64.rpm", Data: []byte(thisPackage)}}}}})
	w.fakeTools("", "refuse")
	_, stderr := w.answer("y\n", "add", "o/send")
	w.fakeTools("", "install")
	code, stderr2 := w.answer("y\ny\n", "update", "send")
	_, st := w.installed("send")
	if _, err := os.Lstat(filepath.Join(w.dirs().Bin, "send")); st.Package == "send_app" && err == nil {
		t.Errorf("update = %d; the package is installed and the file still hides it\nadd: %q\nupdate: %q", code, stderr, stderr2)
	}
}

// TestReplacedFileTakesItsMenu checks that the menu entry goes with an AppImage that
// updated itself, when the settings were lost and its package replaces it.
func TestReplacedFileTakesItsMenu(t *testing.T) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	one, two := string(elfHeader(true)), string(elfHeader(true))+"2"
	rel := func(id int64, tag string, h int, file, data string) githubtest.Release {
		return githubtest.Release{ID: id, TagName: tag, PublishedAt: testNow.Add(time.Duration(h) * time.Hour), Assets: []githubtest.Asset{{ID: id, Name: file, Data: []byte(data)}}}
	}
	r1, r2 := rel(1, "v1", 0, "send-x86_64.AppImage", one), rel(2, "v2", 1, "send-x86_64.AppImage", two)
	r3 := rel(3, "v1.19.1", 2, "Send-1.19.1-linux-x86-64.rpm", thisPackage)
	r3.TagName = "v3"
	r3.Assets[0].Name = "send-3-linux-x86-64.rpm"
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{r1}})
	if code, stderr := w.answer("y\n", "add", "o/send"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	_, st := w.installed("send")
	if st.Menu.Path == "" {
		t.Fatalf("no menu entry: %+v", st)
	}
	w.put(filepath.Join(w.dirs().Bin, "send"), two)
	if err := os.Remove(w.dirs().ConfigFile()); err != nil {
		t.Fatal(err)
	}
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{r3, r2, r1}})
	w.fakeTools("", "install")
	code, stderr := w.answer("y\n", "add", "o/send")
	if _, err := os.Lstat(filepath.Join(w.dirs().Bin, "send")); err == nil {
		t.Fatalf("add = %d, %q; the file is still there", code, stderr)
	}
	if _, err := os.Lstat(st.Menu.Path); err == nil {
		t.Errorf("add = %d, %q; the menu entry %s is left, for a program that is gone", code, stderr, st.Menu.Path)
	}
}

// TestKeptFileKeepsItsMenu checks that relup still knows its menu entry of a
// program that updated itself, when it's added again after the settings were
// lost.
func TestKeptFileKeepsItsMenu(t *testing.T) {
	w := newWorld(t)
	w.vars["PATH"] = w.dirs().Bin
	one, two := string(elfHeader(true)), string(elfHeader(true))+"2"
	rel := func(id int64, tag, data string) githubtest.Release {
		return githubtest.Release{ID: id, TagName: tag, PublishedAt: testNow.Add(time.Duration(id) * time.Hour), Assets: []githubtest.Asset{{ID: id, Name: "send-x86_64.AppImage", Data: []byte(data)}}}
	}
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{rel(1, "v1", one)}})
	w.answer("y\n", "add", "o/send")
	_, before := w.installed("send")
	w.put(filepath.Join(w.dirs().Bin, "send"), two)
	if err := os.Remove(w.dirs().ConfigFile()); err != nil {
		t.Fatal(err)
	}
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{rel(2, "v2", two), rel(1, "v1", one)}})
	code, stderr := w.answer("y\n", "add", "o/send")
	if _, st := w.installed("send"); code != exitOK || before.Menu.Path == "" || st.Version != "2" || st.Menu != before.Menu {
		t.Errorf("add = %d, %q; recorded %+v, want the menu entry %+v kept", code, stderr, st, before.Menu)
	}
}
