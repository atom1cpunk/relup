package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/system"
)

// Fake Debian package tools, like fakeRPM and fakeDNF. A package file is one
// line, "name<tab>version<tab>arch"; a line of the database has dpkg's status
// too. What apt-get does is in the file "apt": install, refuse, or break,
// which leaves the package half configured.
const (
	fakeDpkg = `[ "$2" = "$4" ] && same=1
case "$3" in
eq) [ "$same" ];;
lt) [ ! "$same" ] && [ "$(printf '%s\n%s\n' "$2" "$4" | sort -V | head -1)" = "$2" ];;
esac`
	fakeDpkgQuery = `grep "^$5	" "$HOME/dpkgdb" || { echo "dpkg-query: no packages found matching $5" >&2; exit 1; }`
	fakeAptGet    = `db="$HOME/dpkgdb"
does=$(cat "$HOME/apt")
echo "apt-get $1"
[ "$does" = refuse ] && exit 1
state=installed
[ "$does" = break ] && state=half-configured
action=$1
shift
for what; do
	name=${what%:*}
	[ "$action" = install ] && name=$(cut -f1 "$what")
	grep -v "^$name	" "$db" > "$db.new"
	[ "$action" = install ] && echo "$(cat "$what")	install ok $state" >> "$db.new"
	mv "$db.new" "$db"
done
[ "$does" = break ] && exit 100
exit 0`
)

// debianWorld is a Debian system with the packages in installed, and o/send,
// which publishes a .deb and an .rpm.
func debianWorld(t *testing.T, installed, apt string) *world {
	t.Helper()
	w := newWorld(t)
	w.person = true
	w.system = &system.System{OS: system.OSRelease{ID: "debian", VersionID: "13", Codename: "trixie"}, Format: system.Deb, Arch: "amd64"}
	w.gh.AddRepo(githubtest.Repo{ID: 5, Owner: "o", Name: "send", Releases: []githubtest.Release{
		{ID: 51, TagName: "v1.19.1", PublishedAt: testNow.Add(-time.Hour), Assets: []githubtest.Asset{
			{ID: 510, Name: "Send-1.19.1-linux-x86-64.rpm", Data: []byte("the wrong one")},
			{ID: 511, Name: "Send-1.19.1-linux-x86-64.deb", Data: []byte("send\t1.19.1\tamd64\n")}}},
	}})
	w.putTools(map[string]string{"dpkg": fakeDpkg, "dpkg-deb": `cat "$4"`, "dpkg-query": fakeDpkgQuery, "apt-get": fakeAptGet})
	w.put(filepath.Join(w.home, "dpkgdb"), installed)
	w.put(filepath.Join(w.home, "apt"), apt)
	return w
}

// putTools gives the world scripts as package tools, and a sudo.
func (w *world) putTools(scripts map[string]string) {
	w.t.Helper()
	bin := w.t.TempDir()
	w.tools = system.NewTools(w.home, bin)
	scripts["sudo"] = "shift\nexec \"$@\""
	for name, body := range scripts {
		w.put(filepath.Join(bin, name), "#!/bin/sh\n"+body+"\n")
		if err := os.Chmod(filepath.Join(bin, name), 0o700); err != nil { //nolint:gosec // G302: a script to run
			w.t.Fatal(err)
		}
	}
}

// TestDebianPackage adds, updates and removes a package on Debian.
func TestDebianPackage(t *testing.T) {
	w := debianWorld(t, "", "install")
	if code, _, stderr := w.run("add", "o/send"); code != exitOK || !strings.Contains(stderr, "Installed send 1.19.1 as the package send.") {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	w.release(5, "send", "1.20.0", "Send-{v}-linux-x86-64.deb", "send\t1:1.20.0-1\tamd64\n")
	if code, out, stderr := w.run("check"); code != exitUpdates || out != "send\t1.19.1\t1.20.0\tupdate\n" {
		t.Errorf("check = %d, %q, %q; want an update", code, out, stderr)
	}
	if code, _, stderr := w.run("update"); code != exitOK || !strings.Contains(stderr, "apt-get install") {
		t.Errorf("update = %d, %q", code, stderr)
	}
	if _, st := w.installed("send"); st.Version != "1.20.0" || st.PackageVersion != "1:1.20.0-1" {
		t.Errorf("after update recorded %+v, want 1.20.0", st)
	}
	if code, _, stderr := w.run("remove", "send", "--yes"); code != exitOK || !strings.Contains(stderr, "apt-get remove") || w.tracked() != "" {
		t.Errorf("remove = %d, %q; still tracked: %q", code, stderr, w.tracked())
	}
	if db, _ := os.ReadFile(filepath.Join(w.home, "dpkgdb")); len(db) != 0 {
		t.Errorf("after remove the database has %q", db)
	}
}

// TestDebianInstalled checks what add does with a package that's there.
func TestDebianInstalled(t *testing.T) {
	for _, tt := range []struct {
		name, installed string
		wantApt         bool
		wantVersion     string
	}{
		{"the same", "send\t1.19.1\tamd64\tinstall ok installed\n", false, "1.19.1"},
		{"the same, for any processor", "send\t1.19.1\tall\tinstall ok installed\n", false, "1.19.1"},
		{"older", "send\t1.18.0\tamd64\tinstall ok installed\n", true, "1.19.1"},
		{"newer", "send\t1.20.0-1\tamd64\tinstall ok installed\n", false, "1.20.0"},
		{"half installed", "send\t1.19.1\tamd64\tinstall ok half-configured\n", true, "1.19.1"},
		{"removed, its settings kept", "send\t1.19.1\tamd64\tdeinstall ok config-files\n", true, "1.19.1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := debianWorld(t, tt.installed, "install")
			code, _, stderr := w.run("add", "o/send")
			if code != exitOK || strings.Contains(stderr, "apt-get install") != tt.wantApt {
				t.Errorf("add = %d, %q; want apt-get run: %v", code, stderr, tt.wantApt)
			}
			if _, st := w.installed("send"); st.Version != tt.wantVersion {
				t.Errorf("recorded %+v, want %s", st, tt.wantVersion)
			}
		})
	}
}

// TestDebianBroken checks that a package apt-get left half installed isn't
// taken for installed, and that the next update finishes it.
func TestDebianBroken(t *testing.T) {
	w := debianWorld(t, "", "break")
	if code, _, stderr := w.run("add", "o/send"); code != exitFailure || !strings.Contains(stderr, "send wasn't installed") || !strings.Contains(stderr, "/var/log/apt/term.log") {
		t.Errorf("add = %d, %q; want it to say send wasn't installed, and apt-get's log", code, stderr)
	}
	if _, out, _ := w.run("list"); !strings.HasPrefix(out, "send\to/send\t-\t") {
		t.Errorf("list = %q, want it not installed", out)
	}
	wantLog(t, w.logText(), "send: giving package send to apt-get, not installed now → 1.19.1", "send: not updated: 1.19.1 is half installed (apt-get exit 100)")
	w.put(filepath.Join(w.home, "apt"), "install")
	if code, _, stderr := w.run("update", "send", "--yes"); code != exitOK || !strings.Contains(stderr, "apt-get install") {
		t.Errorf("update = %d, %q; want apt-get to finish it", code, stderr)
	}
	if _, st := w.installed("send"); st.Version != "1.19.1" {
		t.Errorf("after update recorded %+v, want 1.19.1", st)
	}
}

// TestDebianPrereleaseThenFinal checks that a release candidate isn't recorded
// as the final version. Tauri writes their versions 2.6.0-rc and 2.6.0, and
// dpkg takes "rc" for the package's own release, so the final one is older to it.
func TestDebianPrereleaseThenFinal(t *testing.T) {
	w := debianWorld(t, "", "install")
	rel := func(id int64, v string, pre bool, age time.Duration) githubtest.Release {
		return githubtest.Release{ID: id, TagName: "v" + v, Prerelease: pre, PublishedAt: testNow.Add(-age), Assets: []githubtest.Asset{
			{ID: id * 10, Name: "app_" + v + "_amd64.deb", Data: []byte("app\t" + v + "\tamd64\n")}}}
	}
	beta := rel(61, "2.6.0-rc", true, 48*time.Hour)
	w.gh.AddRepo(githubtest.Repo{ID: 6, Owner: "o", Name: "app", Releases: []githubtest.Release{beta}})
	if code, stderr := w.answer("y\n", "add", "o/app"); code != exitOK || !strings.Contains(stderr, "Installed app 2.6.0-rc") {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	w.gh.AddRepo(githubtest.Repo{ID: 6, Owner: "o", Name: "app", Releases: []githubtest.Release{rel(62, "2.6.0", false, time.Hour), beta}})
	if code, out, stderr := w.run("check"); code != exitUpdates {
		t.Fatalf("check = %d, %q, %q; want an update", code, out, stderr)
	}
	code, out, stderr := w.run("update")
	t.Logf("update = %d, %q, %q", code, out, stderr)
	_, st := w.installed("app")
	db, _ := os.ReadFile(filepath.Join(w.home, "dpkgdb"))
	_, list, _ := w.run("list")
	code, out, _ = w.run("check")
	t.Logf("list = %q; check = %d, %q", list, code, out)
	if strings.Contains(string(db), "2.6.0-rc") && st.Version != "2.6.0-rc" {
		t.Errorf("dpkg has %q, but relup recorded version %q (package version %q)", db, st.Version, st.PackageVersion)
	}
}

// TestDebianRemoveHalfInstalled checks that remove uninstalls a package that an
// update left half installed.
func TestDebianRemoveHalfInstalled(t *testing.T) {
	w := debianWorld(t, "", "install")
	if code, _, stderr := w.run("add", "o/send"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	w.release(5, "send", "1.20.0", "Send-{v}-linux-x86-64.deb", "send\t1.20.0\tamd64\n")
	w.put(filepath.Join(w.home, "apt"), "break")
	if code, _, stderr := w.run("update"); code != exitFailure {
		t.Fatalf("update = %d, %q; want a failure", code, stderr)
	}
	w.put(filepath.Join(w.home, "apt"), "install") // it works again
	code, _, stderr := w.run("remove", "send", "--yes")
	if db, _ := os.ReadFile(filepath.Join(w.home, "dpkgdb")); len(db) != 0 {
		t.Errorf("remove --yes = %d, %q; dpkg still has %q, tracked: %q", code, stderr, db, w.tracked())
	}
}

// TestDebianUpdateHalfInstalled checks that the next update finishes a package
// that the last one left half installed.
func TestDebianUpdateHalfInstalled(t *testing.T) {
	w := debianWorld(t, "", "install")
	if code, _, stderr := w.run("add", "o/send"); code != exitOK {
		t.Fatalf("add = %d, %q", code, stderr)
	}
	w.release(5, "send", "1.20.0", "Send-{v}-linux-x86-64.deb", "send\t1.20.0\tamd64\n")
	w.put(filepath.Join(w.home, "apt"), "break")
	if code, _, stderr := w.run("update"); code != exitFailure {
		t.Fatalf("update = %d, %q; want a failure", code, stderr)
	}
	w.put(filepath.Join(w.home, "apt"), "install") // it works again
	code, out, stderr := w.run("update")
	if db, _ := os.ReadFile(filepath.Join(w.home, "dpkgdb")); code != exitOK || !strings.Contains(string(db), "send\t1.20.0\tamd64\tinstall ok installed") {
		t.Errorf("update = %d, %q, %q; dpkg still has %q", code, out, stderr, db)
	}
}

// TestDebianNoDowngrade checks that a newer package that is half installed isn't
// replaced by an older one.
func TestDebianNoDowngrade(t *testing.T) {
	w := debianWorld(t, "send\t2.0\tamd64\tinstall ok half-configured\n", "install")
	code, _, stderr := w.run("add", "o/send")
	if db, _ := os.ReadFile(filepath.Join(w.home, "dpkgdb")); strings.Contains(stderr, "apt-get install") {
		t.Errorf("add = %d, %q; dpkg had send 2.0 and has %q", code, stderr, db)
	}
}
