package core

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/install"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
)

// fakeUI answers questions with pick and keeps what was said.
type fakeUI struct {
	pick  int
	asked []string
	said  []string
}

func (u *fakeUI) Say(line string) { u.said = append(u.said, line) }

func (u *fakeUI) Choose(_ context.Context, question string, options []string) (int, error) {
	u.asked = append(u.asked, question+" "+strings.Join(options, ", "))
	if u.pick < 0 {
		return -1, errors.New("cancelled")
	}
	return u.pick, nil
}

// elfProgram is a static x86_64 program's header, with body after it.
func elfProgram(body string) string {
	h := make([]byte, 64)
	copy(h, "\x7fELF\x02\x01\x01")
	h[16], h[18], h[20], h[52] = 2, 62, 1, 64 // ET_EXEC, EM_X86_64, version, header size
	return string(h) + body
}

func tarball(t *testing.T, files ...string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for i := 0; i < len(files); i += 2 {
		if err := w.WriteHeader(&tar.Header{Name: files[i], Mode: 0o755, Size: int64(len(files[i+1]))}); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(files[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// installWorld is one program's releases on the fake GitHub, and a home to
// install it in.
type installWorld struct {
	t    *testing.T
	gh   *githubtest.Server
	s    *github.Session
	dirs store.Dirs
	lock *store.Lock
	sys  *system.System
	ui   *fakeUI
	proc string
	p    store.Program
	// ready is what the last install prepared.
	ready Ready
}

func newInstallWorld(t *testing.T, files map[string][]byte) *installWorld {
	t.Helper()
	var releases []githubtest.Release
	id := int64(100)
	for _, v := range []string{"3.0", "2.0", "1.0"} {
		r := githubtest.Release{ID: id, TagName: v, PublishedAt: day(int(id))}
		for name, data := range files {
			if strings.Contains(name, v) {
				id++
				r.Assets = append(r.Assets, githubtest.Asset{ID: id, Name: name, Data: data})
			}
		}
		if len(r.Assets) > 0 {
			releases = append(releases, r)
		}
		id += 10
	}
	gh, s := checkFake(t, releases)
	home := t.TempDir()
	dirs, err := store.XDGDirs(func(string) string { return "" }, home, "relup")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MkdirPrivate(dirs.State); err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), dirs.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })
	p := store.Program{Name: "app", RepoID: 1, Owner: "keepassxreboot", Repo: "keepassxc"}
	if err := lock.UpdateConfig(dirs, func(c *store.Config) error { c.Programs = append(c.Programs, p); return nil }); err != nil {
		t.Fatal(err)
	}
	return &installWorld{t: t, gh: gh, s: s, dirs: dirs, lock: lock, sys: &system.System{Format: system.RPM, Arch: "x86_64"}, ui: &fakeUI{pick: -1}, proc: t.TempDir(), p: p}
}

// install installs version, as a run of its own.
func (w *installWorld) install(ctx context.Context, version string) (command string, err error) {
	w.t.Helper()
	in, err := NewInstaller(w.lock, w.dirs, w.sys, w.ui, "amd64", day(0))
	if err != nil {
		w.t.Fatal(err)
	}
	in.proc = w.proc
	defer func() {
		if err := in.Close(); err != nil {
			w.t.Error(err)
		}
		for _, root := range []string{w.dirs.TempRoot(), w.dirs.UnpackRoot()} {
			if left, _ := os.ReadDir(root); len(left) > 0 {
				w.t.Errorf("after the run %s has %v", root, left)
			}
		}
	}()
	releases, _, _, err := w.s.Releases(w.t.Context(), 1, 1)
	if err != nil {
		w.t.Fatal(err)
	}
	for _, r := range releases {
		if r.Tag != version {
			continue
		}
		ready, err := in.Prepare(ctx, w.s, w.p, Candidate{Release: r, Version: version}, r.Assets[0])
		if err != nil {
			return "", err
		}
		if ready.Chosen != "" {
			w.p.InsidePath = ready.Chosen
		}
		w.ready = ready
		return in.Place(ctx, w.p, ready)
	}
	w.t.Fatalf("no release %s", version)
	return "", nil
}

func (w *installWorld) state() store.ProgramState {
	w.t.Helper()
	s, _, err := store.LoadState(w.dirs)
	if err != nil {
		w.t.Fatal(err)
	}
	st, _ := s.Program(w.p)
	return st
}

func (w *installWorld) apps() []string {
	entries, _ := os.ReadDir(w.dirs.Apps())
	names := []string{}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (w *installWorld) command() string {
	data, err := os.ReadFile(filepath.Join(w.dirs.Bin, "app"))
	if err != nil {
		return err.Error()
	}
	return string(data)
}

func TestInstallSingleFile(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{"app-1.0-linux-amd64": []byte(elfProgram("one")), "app-2.0-linux-amd64": []byte(elfProgram("two"))})
	for _, v := range []struct{ version, body string }{{"1.0", "one"}, {"2.0", "two"}} {
		command, err := w.install(t.Context(), v.version)
		if err != nil || command != filepath.Join(w.dirs.Bin, "app") {
			t.Fatalf("installing %s = %q, %v", v.version, command, err)
		}
		if got := w.command(); got != elfProgram(v.body) {
			t.Errorf("after installing %s the command is %q", v.version, got)
		}
		st := w.state()
		if st.Version != v.version || st.Command != command || len(st.SHA256) != 64 || st.NoDigest || st.Released.IsZero() || !st.Installed.Equal(day(0)) {
			t.Errorf("after installing %s the record is %+v", v.version, st)
		}
	}
}

func TestInstallNotAProgram(t *testing.T) {
	arm := []byte(elfProgram(""))
	arm[18] = 183 // EM_AARCH64
	w := newInstallWorld(t, map[string][]byte{"app-1.0": []byte("a web page"), "app-2.0": arm, "app-3.0.tar": tarball(t, "README", "x")})
	for version, want := range map[string]string{"1.0": "it isn't a program", "2.0": install.ErrOtherProcessor.Error(), "3.0": install.ErrNoProgram.Error()} {
		if _, err := w.install(t.Context(), version); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("installing %s = %v, want %q", version, err, want)
		}
	}
	if _, err := os.Stat(w.dirs.Bin); err == nil || w.state().Version != "" {
		t.Error("a refused file left something installed")
	}
}

func TestInstallArchiveAlone(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{"app-1.0.tar": tarball(t, "app-1.0/tool", elfProgram("one"), "app-1.0/README.md", "x")})
	if _, err := w.install(t.Context(), "1.0"); err != nil {
		t.Fatal(err)
	}
	if got := w.command(); got != elfProgram("one") || len(w.apps()) != 0 || w.state().Folder.Path != "" {
		t.Errorf("the command is %q, the folders %v; want the program by itself", got, w.apps())
	}
}

func folderApp(t *testing.T, version string) []byte {
	return tarball(t, "app/app", elfProgram(version), "app/data", "data")
}

// TestInstallFolder installs a program that needs its folder, then two
// updates, the second while the first is still running.
func TestInstallFolder(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{"app-1.0.tar": folderApp(t, "1.0"), "app-2.0.tar": folderApp(t, "2.0"), "app-3.0.tar": folderApp(t, "3.0")})
	check := func(version string, apps ...string) {
		t.Helper()
		if got := w.command(); got != elfProgram(version) {
			t.Errorf("the command is %q, want %s's", got, version)
		}
		if diff := cmp.Diff(apps, w.apps()); diff != "" {
			t.Errorf("after installing %s, folders (-want +got):\n%s", version, diff)
		}
		if st := w.state(); st.Version != version || filepath.Base(st.Folder.Path) != "app-"+version || len(st.Old) != len(apps)-1 {
			t.Errorf("after installing %s the record is %+v", version, st)
		}
	}
	mustInstall := func(version string) {
		t.Helper()
		if _, err := w.install(t.Context(), version); err != nil {
			t.Fatal(err)
		}
	}
	mustInstall("1.0")
	check("1.0", "app-1.0")

	running := filepath.Join(w.proc, "7")
	if err := os.Mkdir(running, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(w.dirs.Apps(), "app-1.0", "app", "app"), filepath.Join(running, "exe")); err != nil {
		t.Fatal(err)
	}
	mustInstall("2.0")
	check("2.0", "app-1.0", "app-2.0")

	if err := os.RemoveAll(running); err != nil {
		t.Fatal(err)
	}
	mustInstall("3.0")
	check("3.0", "app-3.0")
}

// TestInstallFolderChanged checks that an update leaves what the user added
// to the old folder, and says where.
func TestInstallFolderChanged(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{"app-1.0.tar": folderApp(t, "1.0"), "app-2.0.tar": folderApp(t, "2.0")})
	if _, err := w.install(t.Context(), "1.0"); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(w.dirs.Apps(), "app-1.0", "app", "mine")
	if err := os.WriteFile(mine, []byte("m"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.ui.said = nil
	if _, err := w.install(t.Context(), "2.0"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mine); err != nil {
		t.Error(err)
	}
	if len(w.ui.said) != 2 || !strings.Contains(w.ui.said[1], "app-1.0") || len(w.state().Old) != 0 {
		t.Errorf("said %q, old folders %v; want the folder named after unpacking, and forgotten", w.ui.said, w.state().Old)
	}
}

// TestInstallAsks checks that a choice among an archive's programs is asked
// once and remembered.
func TestInstallAsks(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{
		"app-1.0.tar": tarball(t, "one", elfProgram("1"), "two", elfProgram("2")),
		"app-2.0.tar": tarball(t, "one", elfProgram("3"), "two", elfProgram("4")),
	})
	if _, err := w.install(t.Context(), "1.0"); err == nil || w.state().Version != "" {
		t.Errorf("a cancelled choice = %v, installed %q; want nothing installed", err, w.state().Version)
	}
	w.ui.pick, w.ui.asked = 1, nil
	if _, err := w.install(t.Context(), "1.0"); err != nil {
		t.Fatal(err)
	}
	if got := w.command(); got != elfProgram("2") || len(w.ui.asked) != 1 {
		t.Errorf("the command is %q after %q; want the second program, asked once", got, w.ui.asked)
	}
	w.ui.asked = nil
	if _, err := w.install(t.Context(), "2.0"); err != nil || len(w.ui.asked) != 0 {
		t.Errorf("the update = %v, asked %q; want no question", err, w.ui.asked)
	}
	if got := w.command(); got != elfProgram("4") {
		t.Errorf("after the update the command is %q, want the second program", got)
	}
}

func TestInstallStopped(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{"app-1.0.tar": folderApp(t, "1.0")})
	stop := errors.New("stopped by interrupt")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop)
	if _, err := w.install(ctx, "1.0"); !errors.Is(err, stop) {
		t.Errorf("installing after a stop = %v, want the stop's cause", err)
	}
	if len(w.apps()) != 0 || w.state().Version != "" {
		t.Error("a stopped install left something")
	}
}

func TestFindExisting(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{"app-1.0-linux-amd64": []byte(elfProgram("one")), "app-2.0-linux-amd64": []byte(elfProgram("two"))})
	in, err := NewInstaller(w.lock, w.dirs, w.sys, w.ui, "amd64", day(0))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	releases, _, _, err := w.s.Releases(t.Context(), 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	find := func() Existing {
		t.Helper()
		e, err := in.FindExisting(t.Context(), w.p, releases, Target{GoArch: "amd64"})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	if got := find(); got.Found {
		t.Errorf("FindExisting() with nothing there = %+v", got)
	}
	command := filepath.Join(w.dirs.Bin, "app")
	if err := os.MkdirAll(w.dirs.Bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(command, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := find(); !got.Found || got.From.Version != "" {
		t.Errorf("FindExisting() with the user's own script = %+v, want it found, from no release", got)
	}
	if err := os.WriteFile(command, []byte(elfProgram("one")), 0o700); err != nil {
		t.Fatal(err)
	}
	got := find()
	if !got.Found || got.From.Version != "1.0" {
		t.Errorf("FindExisting() with 1.0's file = %+v, want 1.0", got)
	}
	if err := in.Adopt(w.p, got); err != nil {
		t.Fatal(err)
	}
	if st := w.state(); st.Version != "1.0" || st.Command != command || len(st.SHA256) != 64 || st.Released.IsZero() {
		t.Errorf("Adopt() recorded %+v", st)
	}
}

// TestInstallScriptRemembered checks that a chosen program ending in .sh is
// found again.
func TestInstallScriptRemembered(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{
		"app-1.0.tar": tarball(t, "setup.sh", "#!/bin/sh\necho s1\n", "start.sh", "#!/bin/sh\necho 1\n"),
		"app-2.0.tar": tarball(t, "setup.sh", "#!/bin/sh\necho s2\n", "start.sh", "#!/bin/sh\necho 2\n"),
	})
	w.ui.pick = 1
	if _, err := w.install(t.Context(), "1.0"); err != nil {
		t.Fatal(err)
	}
	w.ui.asked = nil
	if _, err := w.install(t.Context(), "2.0"); err != nil || len(w.ui.asked) != 0 {
		t.Errorf("the update = %v, asked %q (remembered %q); want no question", err, w.ui.asked, w.p.InsidePath)
	}
}

// TestInstallKeepsLibrary checks that a program keeps the libraries it came with.
func TestInstallKeepsLibrary(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{
		"app-1.0.tar": tarball(t, "app-1.0/bin/app", elfProgram("one"), "app-1.0/lib/libssl.so.1.1", "library", "app-1.0/README.md", "x"),
	})
	if _, err := w.install(t.Context(), "1.0"); err != nil {
		t.Fatal(err)
	}
	if st := w.state(); st.Folder.Path == "" {
		t.Errorf("installed %s alone, folders %v; lib/libssl.so.1.1 was thrown away, want the folder kept", st.Command, w.apps())
	}
}

// TestInstallStartScript checks a program started by a script that looks for
// it next to itself.
func TestInstallStartScript(t *testing.T) {
	w := newInstallWorld(t, map[string][]byte{"app-1.0.tar": tarball(t,
		"app/app", "#!/bin/sh\nexec \"$(dirname \"$0\")/app-bin\"\n",
		"app/app-bin", "#!/bin/sh\necho started\n")})
	command, err := w.install(t.Context(), "1.0")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), command).CombinedOutput()
	if err != nil || string(out) != "started\n" {
		t.Errorf("running %s = %q, %v; want it to start", command, out, err)
	}
}
