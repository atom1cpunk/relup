package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/system"
)

// Fake package tools. A package file is one line, "name<tab>version<tab>arch";
// the database is a file of such lines, and "owners" says which package a
// command belongs to, "path<tab>name"; "origin" is the repository dnf5 says
// every package is from. dnf5 does what the file "dnf" says:
// install, or refuse, as when the user answers no.
const (
	fakeRPM = `db="$HOME/rpmdb"
case "$1" in
-qp) cat "$5";;
-q) grep "^$5	" "$db" || { echo "package $5 is not installed"; exit 1; };;
-qf) grep "^$5	" "$HOME/owners" 2>/dev/null | { IFS="	" read -r _ pkg && grep "^$pkg	" "$db"; } || { echo "file $5 is not owned by any package"; exit 1; };;
--eval) set -- $(echo "$2" | sed 's/.*vercmp("\(.*\)","\(.*\)").*/\1 \2/')
	[ "$1" = "$2" ] && { echo 0; exit; }
	[ "$(printf '%s\n%s\n' "$1" "$2" | sort -V | head -1)" = "$1" ] && echo -1 || echo 1;;
esac`
	fakeDNF = `db="$HOME/rpmdb"
[ "$1" = -q ] && { cat "$HOME/origin" 2>/dev/null; exit 0; }
echo "dnf5 $1"
[ "$(cat "$HOME/dnf")" = refuse ] && exit 1
[ "$1" = remove ] && [ -f "$HOME/owners" ] && while IFS="	" read -r path pkg; do
	[ "$pkg" = "${2%.*}" ] && rm "$path"
done < "$HOME/owners"
[ "$1" = remove ] && { grep -v "^${2%.*}	" "$db" > "$db.new"; mv "$db.new" "$db"; exit 0; }
shift
for file; do
	case "$file" in
	fuse-libs) mkdir -p "$HOME/libs"; touch "$HOME/libs/libfuse.so.2"; continue;;
	fuse) echo '#!/bin/sh' > "${0%/*}/fusermount"; chmod +x "${0%/*}/fusermount"; continue;;
	esac
	name=$(cut -f1 "$file")
	grep -v "^$name	" "$db" > "$db.new"; cat "$file" >> "$db.new"; mv "$db.new" "$db"
done`
)

func packageWorld(t *testing.T, installed, dnf string) *world {
	t.Helper()
	w := newWorld(t)
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{
		{ID: 51, TagName: "v1.19.1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{
			{ID: 510, Name: "Send-1.19.1-linux-x86-64.rpm", Data: []byte("send_app\t(none):1.19.1+66-66.fc45\tx86_64\n")}}},
	}})
	w.fakeTools(installed, dnf)
	return w
}

// fakeTools gives the world the fake package tools.
func (w *world) fakeTools(installed, dnf string) {
	w.t.Helper()
	bin := w.t.TempDir()
	for name, body := range map[string]string{"rpm": fakeRPM, "dnf5": fakeDNF, "sudo": "shift\nexec \"$@\""} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			w.t.Fatal(err)
		}
	}
	w.tools = system.NewTools(w.home, bin)
	w.setPackages(installed)
	if err := os.WriteFile(filepath.Join(w.home, "dnf"), []byte(dnf), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

// replaceTool gives one of the fake package tools another script.
func (w *world) replaceTool(tool, body string) {
	w.t.Helper()
	path, err := w.tools.Path(tool)
	if err != nil {
		w.t.Fatal(err)
	}
	w.put(path, "#!/bin/sh\n"+body+"\n")
}

// setPackages makes the package database hold the lines given.
func (w *world) setPackages(lines string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.home, "rpmdb"), []byte(lines), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

const (
	olderPackage = "send_app\t(none):1.18.0+60-60.fc45\tx86_64\n"
	thisPackage  = "send_app\t(none):1.19.1+66-66.fc45\tx86_64\n"
	newerPackage = "send_app\t(none):1.20.0+70-70.fc45\tx86_64\n"
)

func TestAddPackage(t *testing.T) {
	tests := []struct {
		name        string
		installed   string
		dnf         string
		person, yes bool
		wantCode    int
		wantDNF     bool // whether dnf ran
		wantVersion string
		wantPackage string
		wantStderr  string
	}{
		{"new", "", "install", true, false, exitOK, true, "1.19.1", "1.19.1+66-66.fc45", "Installed send 1.19.1 as the package send_app."},
		{"no to dnf", "", "refuse", true, false, exitFailure, true, "", "", "send wasn't installed"},
		{"a script", "", "install", false, false, exitSkipped, false, "", "", "needs a person"},
		{"a script with --yes", "", "install", false, true, exitSkipped, false, "", "", "needs a person"},
		{"there already", thisPackage, "refuse", true, false, exitOK, false, "1.19.1", "1.19.1+66-66.fc45", "already installed"},
		{"there already, a script", thisPackage, "refuse", false, true, exitOK, false, "1.19.1", "1.19.1+66-66.fc45", "already installed"},
		{"an older one, updated", olderPackage, "install", true, false, exitOK, true, "1.19.1", "1.19.1+66-66.fc45", "Installed send 1.19.1"},
		{"an older one, no to dnf", olderPackage, "refuse", true, false, exitFailure, true, "1.18.0+60", "1.18.0+60-60.fc45", "send wasn't changed: 1.18.0+60 is still installed.\n"},
		{"a newer one stays", newerPackage, "install", true, false, exitOK, false, "1.20.0+70", "1.20.0+70-70.fc45", "so it stays"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := packageWorld(t, tt.installed, tt.dnf)
			w.person = tt.person
			args := []string{"add", "o/send"}
			if tt.yes {
				args = append(args, "--yes")
			}
			code, _, stderr := w.run(args...)
			if code != tt.wantCode || !strings.Contains(stderr, tt.wantStderr) || strings.Contains(stderr, "dnf5 install") != tt.wantDNF {
				t.Errorf("add = %d, %q; want %d, %q, dnf run %v", code, stderr, tt.wantCode, tt.wantStderr, tt.wantDNF)
			}
			if _, st := w.installed("send"); st.Version != tt.wantVersion || st.PackageVersion != tt.wantPackage || (st.Package != "") != (tt.wantPackage != "") || st.Command != "" {
				t.Errorf("recorded %+v; want version %q, package version %q", st, tt.wantVersion, tt.wantPackage)
			}
			if n := len(w.config().Programs); n != 1 {
				t.Errorf("%d programs tracked, want 1", n)
			}
			if left, _ := os.ReadDir(w.dirs().TempRoot()); len(left) != 0 {
				t.Errorf("the temp folder has %v", left)
			}
		})
	}
}

// TestPackageChangedOutside checks that list, check and info go by the
// package database, not by what relup recorded.
func TestPackageChangedOutside(t *testing.T) {
	w := packageWorld(t, thisPackage, "refuse")
	if code, _, stderr := w.run("add", "o/send", "--yes"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	for _, tt := range []struct {
		name, packages, wantVersion, wantStatus string
		wantCode                                int
	}{
		{"as recorded", thisPackage, "1.19.1", "current", exitOK},
		{"downgraded", olderPackage, "1.18.0+60", "update", exitUpdates},
		{"updated", newerPackage, "1.20.0+70", "current", exitOK},
		{"removed", "", "-", "unknown", exitOK},
	} {
		w.setPackages(tt.packages)
		if code, out, stderr := w.run("check"); code != tt.wantCode || out != "send\t"+tt.wantVersion+"\t1.19.1\t"+tt.wantStatus+"\n" {
			t.Errorf("%s: check = %d, %q, %q; want %d, %s, %s", tt.name, code, out, stderr, tt.wantCode, tt.wantVersion, tt.wantStatus)
		}
		if _, out, _ := w.run("list"); !strings.HasPrefix(out, "send\to/send\t"+tt.wantVersion+"\t1.19.1\t") {
			t.Errorf("%s: list = %q, want %s", tt.name, out, tt.wantVersion)
		}
	}
	w.setPackages(thisPackage)
	if code, out, _ := w.run("info", "send"); code != exitOK || !strings.Contains(out, "Package\tsend_app 1.19.1+66-66.fc45\n") {
		t.Errorf("info = %d, %q; want the package", code, out)
	}
	w.person, w.stdin = true, "2\n"
	if code, _, stderr := w.run("remove", "send"); code != exitOK || !strings.Contains(stderr, "The package send_app is still installed.") {
		t.Errorf("remove = %d, %q", code, stderr)
	}
}

// TestPackageStopped checks that a stop during the package tool's run waits
// for it and records what it installed.
func TestPackageStopped(t *testing.T) {
	w := packageWorld(t, "", "install")
	slow := "#!/bin/sh\ntouch \"$HOME/started\"\nsleep 0.5\n" + fakeDNF + "\n"
	dnf, err := w.tools.Path("dnf5")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dnf, []byte(slow), 0o700); err != nil { //nolint:gosec // G306: a script to run
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(w.home, "started")); err == nil {
				cancel()
			}
			time.Sleep(5 * time.Millisecond)
		}
	}()
	w.person = true
	_, _, stderr := w.runCtx(ctx, strings.NewReader(""), "add", "o/send")
	if _, st := w.installed("send"); st.Version != "1.19.1" {
		t.Errorf("after a stop recorded %+v, %q; want the package dnf installed", st, stderr)
	}
}

// TestInfoOtherPackage checks that info claims nothing about the digest of a
// package relup didn't download.
func TestInfoOtherPackage(t *testing.T) {
	w := packageWorld(t, newerPackage, "refuse")
	w.person = true
	if code, _, stderr := w.run("add", "o/send"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	if _, out, _ := w.run("info", "send"); strings.Contains(out, "matches GitHub's digest") {
		t.Errorf("info for a package relup didn't download = %q; want no claim about its digest", out)
	}
}

// TestRemoveGonePackage checks that remove doesn't say a package that is gone is
// still installed.
func TestRemoveGonePackage(t *testing.T) {
	w := packageWorld(t, thisPackage, "refuse")
	if code, _, stderr := w.run("add", "o/send", "--yes"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	w.setPackages("")
	if _, _, stderr := w.run("remove", "send", "--yes"); strings.Contains(stderr, "still installed") {
		t.Errorf("remove after dnf removed the package says %q", stderr)
	}
}

// TestRefusedUpdate checks that after a no to dnf, update names the version
// that is still installed as its release does, not as the package does.
func TestRefusedUpdate(t *testing.T) {
	w := packageWorld(t, thisPackage, "refuse")
	w.mustAdd("send")
	w.release(5, "send", "1.20.0", "Send-{v}-linux-x86-64.rpm", newerPackage)
	w.person = true
	code, _, stderr := w.run("update", "send")
	if want := "send wasn't changed: 1.19.1 is still installed.\n"; code != exitFailure || !strings.Contains(stderr, want) {
		t.Errorf("update = %d, %q; want %d, %q", code, stderr, exitFailure, want)
	}
}

// TestAddTrackedThenPackage checks that a program tracked before it had a file
// becomes the package that's installed.
func TestAddTrackedThenPackage(t *testing.T) {
	w := packageWorld(t, thisPackage, "install")
	usr := filepath.Join(t.TempDir(), "usr")
	rel := githubtest.Release{ID: 51, TagName: "v1.19.1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{
		{ID: 510, Name: "Send-1.19.1-linux-x86-64.rpm", Data: []byte("send_app\t(none):1.19.1+66-66.fc45\tx86_64\n")}}}
	pre := rel
	pre.Prerelease = true
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{pre}})
	w.vars["PATH"] = w.dirs().Bin + ":" + usr
	if code, stderr := w.answer("n\n", "add", "o/send"); code != exitOK || w.tracked() != "send" {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{rel}})
	w.setOwners(w.put(filepath.Join(usr, "send"), "the package's") + "\tsend_app\n")
	code, stderr := w.answer("", "add", "o/send")
	if _, st := w.installed("send"); code != exitOK || st.Package != "send_app" {
		t.Errorf("add = %d, %q, recorded package %q; want send_app tracked", code, stderr, st.Package)
	}
}
