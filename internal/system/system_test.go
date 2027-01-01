package system

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// Real os-release files, cut to the fields relup reads and a few others.
const (
	fedora45 = `NAME="Fedora Linux"
VERSION="45 (Forty Five)"
ID=fedora
VERSION_ID=45
VERSION_CODENAME=""
PRETTY_NAME="Fedora Linux 45 (Forty Five)"
CPE_NAME="cpe:/o:fedoraproject:fedora:45"
`
	debian13 = `PRETTY_NAME="Debian GNU/Linux 13 (trixie)"
NAME="Debian GNU/Linux"
VERSION_ID="13"
VERSION="13 (trixie)"
VERSION_CODENAME=trixie
DEBIAN_VERSION_FULL=13.2
ID=debian
`
	ubuntu2604 = `PRETTY_NAME="Ubuntu 26.04 LTS"
NAME="Ubuntu"
VERSION_ID="26.04"
VERSION="26.04 LTS (Resolute Raccoon)"
VERSION_CODENAME=resolute
ID=ubuntu
ID_LIKE=debian
UBUNTU_CODENAME=resolute
`
	mint22 = `NAME="Linux Mint"
VERSION="22.2 (Zara)"
ID=linuxmint
ID_LIKE="ubuntu debian"
PRETTY_NAME="Linux Mint 22.2"
VERSION_ID="22.2"
VERSION_CODENAME=zara
UBUNTU_CODENAME=noble
`
	lmde7 = `PRETTY_NAME="LMDE 7 (Gigi)"
NAME="LMDE"
VERSION_ID="7"
VERSION="7 (gigi)"
VERSION_CODENAME=gigi
ID=linuxmint
ID_LIKE=debian
DEBIAN_CODENAME=trixie
`
	arch = `NAME="Arch Linux"
PRETTY_NAME="Arch Linux"
ID=arch
BUILD_ID=rolling
ANSI_COLOR="38;2;23;147;209"
`
)

func TestParseOSRelease(t *testing.T) {
	tests := []struct {
		name   string
		in     string
		want   OSRelease
		format Format
	}{
		{"Fedora 45", fedora45, OSRelease{ID: "fedora", VersionID: "45", PrettyName: "Fedora Linux 45 (Forty Five)"}, RPM},
		{"Debian 13", debian13, OSRelease{ID: "debian", VersionID: "13", Codename: "trixie", PrettyName: "Debian GNU/Linux 13 (trixie)"}, Deb},
		{"Ubuntu 26.04", ubuntu2604, OSRelease{ID: "ubuntu", IDLike: []string{"debian"}, VersionID: "26.04", Codename: "resolute", UbuntuCodename: "resolute", PrettyName: "Ubuntu 26.04 LTS"}, Deb},
		{"Mint 22", mint22, OSRelease{ID: "linuxmint", IDLike: []string{"ubuntu", "debian"}, VersionID: "22.2", Codename: "zara", UbuntuCodename: "noble", PrettyName: "Linux Mint 22.2"}, Deb},
		{"LMDE 7", lmde7, OSRelease{ID: "linuxmint", IDLike: []string{"debian"}, VersionID: "7", Codename: "gigi", DebianCodename: "trixie", PrettyName: "LMDE 7 (Gigi)"}, Deb},
		{"Arch", arch, OSRelease{ID: "arch", PrettyName: "Arch Linux"}, Pacman},
		{"a derivative", "ID=pop\nID_LIKE=\"ubuntu debian\"\n", OSRelease{ID: "pop", IDLike: []string{"ubuntu", "debian"}}, Deb},
		{"unknown", "ID=gentoo\n", OSRelease{ID: "gentoo"}, None},
		{"empty", "", OSRelease{}, None},
		{
			name: "quoting and junk",
			in: "# comment\n  ID='fedora'  \nVERSION_ID=\"4\\\"5\"\nVERSION_CODENAME=$(evil)\nUBUNTU_CODENAME=\"no`pe\"\n" +
				"DEBIAN_CODENAME=Bookworm\nbad line\nlower=x\nPRETTY_NAME=\"a \\\\ b \\$c\"\nID_LIKE=\"debian UPPER ../x\"\n",
			want:   OSRelease{ID: "fedora", IDLike: []string{"debian"}, PrettyName: `a \ b $c`},
			format: RPM,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseOSRelease([]byte(tt.in))
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("ParseOSRelease() differs (-want +got):\n%s", diff)
			}
			if got := FormatOf(got); got != tt.format {
				t.Errorf("FormatOf() = %v, want %v", got, tt.format)
			}
		})
	}
}

func FuzzParseOSRelease(f *testing.F) {
	for _, s := range []string{fedora45, debian13, mint22, lmde7, arch, "A=\"\\\"\"\n", "A='x'"} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		o := ParseOSRelease(data)
		for _, s := range slices.Concat([]string{o.ID, o.VersionID, o.Codename, o.UbuntuCodename, o.DebianCodename}, o.IDLike) {
			if s != "" && !validName(s) {
				t.Errorf("ParseOSRelease(%q) kept %q, not a plain name", data, s)
			}
		}
	})
}

func TestArch(t *testing.T) {
	tests := []struct {
		f      Format
		goarch string
		want   string
	}{
		{RPM, "amd64", "x86_64"},
		{RPM, "arm64", "aarch64"},
		{Deb, "amd64", "amd64"},
		{Deb, "arm64", "arm64"},
		{Pacman, "amd64", "x86_64"},
		{Pacman, "arm64", "aarch64"},
		{RPM, "riscv64", ""},
	}
	for _, tt := range tests {
		if got := tt.f.Arch(tt.goarch); got != tt.want {
			t.Errorf("%v.Arch(%q) = %q, want %q", tt.f, tt.goarch, got, tt.want)
		}
	}
}

// fakeTools returns Tools that run programs from a temporary folder, with
// the given shell scripts in it.
func fakeTools(t *testing.T, scripts map[string]string) *Tools {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil { //nolint:gosec // a test script
			t.Fatal(err)
		}
	}
	return &Tools{dirs: []string{dir}, home: "/home/test"}
}

func TestDetect(t *testing.T) {
	all := map[string]string{"rpm": "", "dnf5": "", "dpkg": "", "dpkg-deb": "", "dpkg-query": "", "apt-get": "", "pacman": "", "vercmp": ""}
	tests := []struct {
		name    string
		os      string
		tools   map[string]string
		goarch  string
		format  Format
		arch    string
		wantErr bool
	}{
		{"Fedora", fedora45, all, "amd64", RPM, "x86_64", false},
		{"Fedora on arm64", fedora45, all, "arm64", RPM, "aarch64", false},
		{"Mint", mint22, all, "amd64", Deb, "amd64", false},
		{"Arch", arch, all, "arm64", Pacman, "aarch64", false},
		{"Fedora without dnf 5", fedora45, map[string]string{"rpm": ""}, "amd64", None, "amd64", false},
		{"Debian without apt-get", debian13, map[string]string{"dpkg": "", "dpkg-deb": "", "dpkg-query": ""}, "amd64", None, "amd64", false},
		{"unknown", "ID=gentoo\n", all, "amd64", None, "amd64", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := detect(ParseOSRelease([]byte(tt.os)), fakeTools(t, tt.tools), tt.goarch)
			if s.Format != tt.format || s.Arch != tt.arch {
				t.Errorf("detect() = %v, %q; want %v, %q", s.Format, s.Arch, tt.format, tt.arch)
			}
		})
	}
}

// TestFixedEnvironment checks that nothing from relup's environment reaches
// a tool.
func TestFixedEnvironment(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "secret")
	t.Setenv("LD_LIBRARY_PATH", "/nowhere")
	t.Setenv("APT_CONFIG", "/tmp/evil")
	t.Setenv("PATH", t.TempDir()+":"+os.Getenv("PATH"))
	tools := fakeTools(t, map[string]string{"show": "env; pwd"})
	out, _, err := tools.Output(t.Context(), "show", nil)
	if err != nil {
		t.Fatalf("Output() returned error %v", err)
	}
	got := strings.Fields(string(out))
	slices.Sort(got)
	// sh sets PWD, SHLVL and _ itself.
	got = slices.DeleteFunc(got, func(s string) bool {
		return strings.HasPrefix(s, "PWD=") || strings.HasPrefix(s, "SHLVL=") || strings.HasPrefix(s, "_=")
	})
	want := []string{"/", "HOME=/home/test", "LC_ALL=C.UTF-8", "PATH=/usr/bin:/usr/sbin"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("a tool's environment and folder differ (-want +got):\n%s", diff)
	}
}

func TestOutput(t *testing.T) {
	tools := fakeTools(t, map[string]string{
		"ok":   "echo out; echo noise >&2",
		"one":  "echo partial; exit 1",
		"fail": "echo 'first' >&2; printf 'bad \\033[31mthing\\n' >&2; exit 2",
		"slow": "trap 'exit 0' TERM; sleep 30 & wait",
	})
	if out, code, err := tools.Output(t.Context(), "ok", nil); err != nil || string(out) != "out\n" || code != 0 {
		t.Errorf("Output(ok) = %q, %d, %v; want its output", out, code, err)
	}
	var re *RunError
	if _, _, err := tools.Output(t.Context(), "one", nil); !errors.As(err, &re) || re.Code != 1 {
		t.Errorf("Output(one) = %v, want a RunError with status 1", err)
	}
	_, _, err := tools.Output(t.Context(), "fail", nil)
	if !errors.As(err, &re) || re.Code != 2 || re.Stderr != "bad [31mthing" {
		t.Errorf("Output(fail) = %#v, want status 2 and its last error line made safe", err)
	}
	if _, _, err := tools.Output(t.Context(), "missing", nil); err == nil {
		t.Error("Output() of a missing tool succeeded")
	}
	if _, _, err := tools.Output(t.Context(), "../ok", nil); err == nil {
		t.Error("Output() of a path succeeded")
	}

	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, _, err := tools.Output(ctx, "slow", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Output() stopped = %v, want the context's error", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("a stopped tool took %v to end, want SIGTERM to stop it at once", d)
	}
}

func TestOnlySystemFolders(t *testing.T) {
	tools := NewTools("/home/test")
	if diff := cmp.Diff([]string{"/usr/bin", "/usr/sbin"}, tools.dirs); diff != "" {
		t.Errorf("tools are looked for in other folders (-want +got):\n%s", diff)
	}
	if p, err := tools.Path("sh"); err != nil || !filepath.IsAbs(p) {
		t.Errorf("Path(sh) = %q, %v; want an absolute path", p, err)
	}
}

func TestInstalled(t *testing.T) {
	tests := []struct {
		name   string
		format Format
		tool   map[string]string
		pkg    string
		want   []Package
	}{
		{
			name:   "rpm",
			format: RPM,
			tool:   map[string]string{"rpm": `printf 'keepassxc\t(none):2.8.0-1.fc45\tx86_64\n'`},
			pkg:    "keepassxc",
			want:   []Package{{"keepassxc", "2.8.0-1.fc45", "x86_64", Installed}},
		},
		{
			name:   "rpm with an epoch and two architectures",
			format: RPM,
			tool:   map[string]string{"rpm": `printf 'wine\t2:10.0-1.fc45\tx86_64\nwine\t2:10.0-1.fc45\ti686\n'`},
			pkg:    "wine",
			want:   []Package{{"wine", "2:10.0-1.fc45", "x86_64", Installed}, {"wine", "2:10.0-1.fc45", "i686", Installed}},
		},
		{
			name:   "rpm with epoch 0, which is none",
			format: RPM,
			tool:   map[string]string{"rpm": `printf 'sops\t0:3.13.3-1\tx86_64\n'`},
			pkg:    "sops",
			want:   []Package{{"sops", "3.13.3-1", "x86_64", Installed}},
		},
		{
			name:   "rpm, not installed",
			format: RPM,
			tool:   map[string]string{"rpm": `echo "package $4 is not installed"; exit 1`},
			pkg:    "nosuch",
		},
		{
			name:   "dpkg",
			format: Deb,
			tool: map[string]string{"dpkg-query": `printf 'localsend\t1.17.0\tamd64\tinstall ok installed\n'`,
				"dpkg": "", "apt-get": ""},
			pkg:  "localsend",
			want: []Package{{"localsend", "1.17.0", "amd64", Installed}},
		},
		{
			name:   "dpkg, removed with its settings kept",
			format: Deb,
			tool:   map[string]string{"dpkg-query": `printf 'localsend\t1.17.0\tamd64\tdeinstall ok config-files\n'`},
			pkg:    "localsend",
		},
		{
			name:   "dpkg, half configured",
			format: Deb,
			tool:   map[string]string{"dpkg-query": `printf 'localsend\t1.17.0\tamd64\tinstall ok half-configured\n'`},
			pkg:    "localsend",
			want:   []Package{{"localsend", "1.17.0", "amd64", Broken}},
		},
		{
			name:   "dpkg, needing a reinstall",
			format: Deb,
			tool:   map[string]string{"dpkg-query": `printf 'localsend\t1.17.0\tamd64\tinstall reinstreq installed\n'`},
			pkg:    "localsend",
			want:   []Package{{"localsend", "1.17.0", "amd64", Broken}},
		},
		{
			name:   "dpkg, not installed",
			format: Deb,
			tool:   map[string]string{"dpkg-query": `echo "dpkg-query: no packages found matching $4" >&2; exit 1`},
			pkg:    "nosuch",
		},
		{
			name:   "pacman",
			format: Pacman,
			tool:   map[string]string{"pacman": `echo 'fastfetch 2.55.0-1'`},
			pkg:    "fastfetch",
			want:   []Package{{"fastfetch", "2.55.0-1", "", Installed}},
		},
		{
			name:   "pacman, not installed",
			format: Pacman,
			tool:   map[string]string{"pacman": `echo "error: package '$3' was not found" >&2; exit 1`},
			pkg:    "nosuch",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &System{Format: tt.format, Tools: fakeTools(t, tt.tool)}
			got, err := s.Installed(t.Context(), tt.pkg)
			if err != nil {
				t.Fatalf("Installed(%q) returned error %v", tt.pkg, err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("Installed(%q) differs (-want +got):\n%s", tt.pkg, diff)
			}
		})
	}
}

// TestInstalledArgs checks the exact command each tool gets: the name
// after "--", so it can't be read as an option.
func TestInstalledArgs(t *testing.T) {
	for _, f := range []Format{RPM, Deb, Pacman} {
		args := installedArgs(t, f, "app")
		if len(args) < 2 || args[len(args)-2] != "--" || args[len(args)-1] != "app" {
			t.Errorf("%v: the tool got %q; want the name last, after --", f, args)
		}
	}
	s := &System{Format: RPM, Tools: fakeTools(t, map[string]string{"rpm": "exit 0"})}
	for _, bad := range []string{"-e", "--all", "a*", "a b", "../x", "", "a/b", "a;b"} {
		if _, err := s.Installed(t.Context(), bad); err == nil {
			t.Errorf("Installed(%q) succeeded, want the name refused", bad)
		}
	}
}

// installedArgs runs Installed with a tool that writes its arguments to a
// file, and returns them.
func installedArgs(t *testing.T, f Format, name string) []string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "args")
	tools := fakeTools(t, map[string]string{
		"rpm":        `printf '%s\n' "$@" > ` + log,
		"dpkg-query": `printf '%s\n' "$@" > ` + log,
		"pacman":     `printf '%s\n' "$@" > ` + log,
	})
	s := &System{Format: f, Tools: tools}
	if _, err := s.Installed(t.Context(), name); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
}

// TestUnreadableDatabase checks that a package isn't said to be missing when
// the package tool couldn't look: rpm says both then.
func TestUnreadableDatabase(t *testing.T) {
	for _, tt := range []struct {
		format       Format
		tool, answer string
		wantErr      bool
	}{
		{RPM, "rpm", `echo "package app is not installed"; echo "error: cannot open Packages database in /var/lib/rpm" >&2; exit 1`, true},
		{RPM, "rpm", `echo "package app is not installed"; exit 1`, false},
		{Deb, "dpkg-query", `echo "dpkg-query: error: failed to open package info file" >&2; exit 2`, true},
		{Deb, "dpkg-query", `echo "dpkg-query: no packages found matching app" >&2; exit 1`, false},
		{Pacman, "pacman", `echo "error: failed to initialize alpm library" >&2; exit 1`, true},
		{Pacman, "pacman", `echo "error: package 'app' was not found" >&2; exit 1`, false},
		{Pacman, "pacman", `echo "error: No package owns /usr/bin/app" >&2; exit 1`, false},
	} {
		s := &System{Format: tt.format, Arch: "x86_64", Tools: fakeTools(t, map[string]string{tt.tool: tt.answer})}
		if pkgs, err := s.Installed(t.Context(), "app"); (err != nil) != tt.wantErr || len(pkgs) != 0 {
			t.Errorf("Installed(app) with %s %q = %+v, %v; want an error: %v", tt.tool, tt.answer, pkgs, err, tt.wantErr)
		}
		if pkg, err := s.Owner(t.Context(), "/usr/bin/app"); (err != nil) != tt.wantErr || pkg.Name != "" {
			t.Errorf("Owner(/usr/bin/app) with %q = %+v, %v; want an error: %v", tt.answer, pkg, err, tt.wantErr)
		}
	}
}

// TestOwner checks which package a file is said to belong to.
func TestOwner(t *testing.T) {
	const lib = `printf 'app-libs\t(none):1.0-1\ti686\napp\t2:1.4.7-2.fc45\tx86_64\n'`
	tests := []struct {
		name   string
		format Format
		rpm    string
		want   Package
	}{
		{"this processor's", RPM, lib, Package{"app", "2:1.4.7-2.fc45", "x86_64", Installed}},
		{"for any processor", RPM, `printf 'app\t(none):1.0-1\tnoarch\n'`, Package{"app", "1.0-1", "noarch", Installed}},
		{"no package's", RPM, `echo "file $5 is not owned by any package"; exit 1`, Package{}},
		{"no package tool", None, lib, Package{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &System{Format: tt.format, Arch: "x86_64", Tools: fakeTools(t, map[string]string{"rpm": tt.rpm})}
			got, err := s.Owner(t.Context(), "/usr/bin/app")
			if err != nil || got != tt.want {
				t.Errorf("Owner(/usr/bin/app) = %+v, %v; want %+v", got, err, tt.want)
			}
		})
	}
	s := &System{Format: RPM, Arch: "x86_64", Tools: fakeTools(t, map[string]string{"rpm": lib})}
	if got, err := s.Owner(t.Context(), "bin/app"); err == nil {
		t.Errorf("Owner(bin/app) = %+v, want the relative path refused", got)
	}
}

// TestOwnerDeb checks that a command's package is found by the path the package
// has it under, which needn't be the path it was found at.
func TestOwnerDeb(t *testing.T) {
	usr := t.TempDir()
	dir := filepath.Join(usr, "usr", "bin")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("usr/bin", filepath.Join(usr, "bin")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "app"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "app"), filepath.Join(dir, "mine")); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(dir, "app")
	for _, tt := range []struct {
		name, path, line string
		want             string
	}{
		{"itself", real, "app: " + real, "app"},
		{"through /bin", filepath.Join(usr, "bin", "app"), "app: " + real, "app"},
		{"for two processors", real, "app:amd64, app:i386: " + real, "app"},
		{"a diversion", real, "diversion by other from: " + real + "\napp: " + real, "app"},
		{"another path the pattern matches", real, "other: " + real + "2", ""},
		{"the user's link to it", filepath.Join(dir, "mine"), "app: " + real, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &System{Format: Deb, Arch: "amd64", Tools: fakeTools(t, map[string]string{"dpkg-query": `case "$1" in
-W) printf 'app\t1.0\tamd64\tinstall ok installed\n';;
-S) case "` + tt.line + `" in
	*"$3"*) echo "` + tt.line + `";;
	*) echo "dpkg-query: no path found matching pattern $3" >&2; exit 1;;
	esac;;
esac`})}
			if got, err := s.Owner(t.Context(), tt.path); err != nil || got.Name != tt.want {
				t.Errorf("Owner(%s) = %+v, %v; want %q", tt.path, got, err, tt.want)
			}
		})
	}
}

func TestOwnerPacman(t *testing.T) {
	s := &System{Format: Pacman, Arch: "x86_64", Tools: fakeTools(t, map[string]string{"pacman": `case "$1" in
-Qoq) echo app;;
-Q) echo app 1.0-1;;
esac`})}
	want := Package{Name: "app", Version: "1.0-1", State: Installed}
	if got, err := s.Owner(t.Context(), "/usr/bin/app"); err != nil || got != want {
		t.Errorf("Owner(/usr/bin/app) = %+v, %v; want %+v", got, err, want)
	}
}

// TestOriginDeb checks how apt-cache policy is read.
func TestOriginDeb(t *testing.T) {
	for _, tt := range []struct{ name, table, want string }{
		{"a repository", " *** 1.0 500\n        500 http://deb.debian.org/debian stable/main amd64 Packages\n        100 /var/lib/dpkg/status\n", `by apt from "deb.debian.org/debian stable/main"`},
		{"a downloaded .deb", " *** 9.0 100\n        100 /var/lib/dpkg/status\n     1.0 500\n        500 http://deb.debian.org/debian stable/main amd64 Packages\n", ""},
		{"a newer one in the repository", "     2.0 500\n        500 http://new.example/debian stable/main amd64 Packages\n *** 1.0 100\n        100 /var/lib/dpkg/status\n", ""},
		{"nothing", "", ""},
	} {
		s := &System{Format: Deb, Arch: "amd64", Tools: fakeTools(t, map[string]string{"apt-cache": "cat <<'END'\napp:\n  Installed: 1.0\n  Candidate: 1.0\n  Version table:\n" + tt.table + "END"})}
		if got := s.Origin(t.Context(), Package{Name: "app", Version: "1.0", Arch: "amd64"}); got != tt.want {
			t.Errorf("%s: Origin() = %q, want %q", tt.name, got, tt.want)
		}
	}
}

func TestOriginPacman(t *testing.T) {
	for _, tt := range []struct{ name, validated, repo, want string }{
		{"a repository", "Signature", "echo 'Repository      : extra'", `by pacman from "extra"`},
		{"a file", "None", "echo 'Repository      : extra'", "by pacman from a package file"},
		{"a repository that's gone", "Signature", "exit 1", ""},
	} {
		s := &System{Format: Pacman, Arch: "x86_64", Tools: fakeTools(t, map[string]string{"pacman": `case "$1" in
-Qi) echo 'Validated By    : ` + tt.validated + `';;
-Si) ` + tt.repo + `;;
esac`})}
		if got := s.Origin(t.Context(), Package{Name: "app", Version: "1.0-1"}); got != tt.want {
			t.Errorf("%s: Origin() = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// TestMissingForFUSE checks what each system is said to lack for an AppImage.
func TestMissingForFUSE(t *testing.T) {
	for _, tt := range []struct {
		format           Format
		library, program bool // whether they're there
		want             []string
	}{
		{RPM, false, false, []string{"fuse-libs", "fuse"}},
		{Deb, false, false, []string{"libfuse2t64", "fuse3"}},
		{Deb, false, true, []string{"libfuse2t64"}},
		{Deb, true, false, []string{"fuse3"}},
		{Pacman, false, false, []string{"fuse2"}},
		{Pacman, false, true, []string{"fuse2"}},
		{Pacman, true, true, nil},
		{None, false, false, nil},
	} {
		tools := map[string]string{}
		if tt.program {
			tools["fusermount"] = ""
		}
		s := &System{Format: tt.format, Tools: fakeTools(t, tools), Libs: t.TempDir()}
		if tt.library {
			if err := os.WriteFile(filepath.Join(s.Libs, "libfuse.so.2"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if diff := cmp.Diff(tt.want, s.MissingForFUSE(), cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("MissingForFUSE() for %s, library %v, program %v (-want +got):\n%s", tt.format, tt.library, tt.program, diff)
		}
	}
}

func TestLibs(t *testing.T) {
	for _, tt := range []struct {
		format Format
		goarch string
		want   string
	}{
		{RPM, "amd64", "/usr/lib64"},
		{Deb, "amd64", "/usr/lib/x86_64-linux-gnu"},
		{Deb, "arm64", "/usr/lib/aarch64-linux-gnu"},
		{Pacman, "amd64", "/usr/lib"},
	} {
		if got := libs(tt.format, tt.goarch); got != tt.want {
			t.Errorf("libs(%s, %s) = %q, want %q", tt.format, tt.goarch, got, tt.want)
		}
	}
}

// TestRemoveCommand checks the command shown to the user on each system.
func TestRemoveCommand(t *testing.T) {
	for _, tt := range []struct {
		format Format
		root   string
		want   string
	}{
		{RPM, "sudo", "sudo dnf remove app"},
		{Deb, "sudo", "sudo apt remove app"},
		{Pacman, "doas", "doas pacman -R app"},
		{RPM, "other", "dnf remove app"},
	} {
		s := &System{Format: tt.format, Tools: fakeTools(t, map[string]string{tt.root: "exit 0"})}
		if got := s.RemoveCommand("app"); got != tt.want {
			t.Errorf("RemoveCommand(app) for %s with %s = %q, want %q", tt.format, tt.root, got, tt.want)
		}
	}
}

// TestOrigin checks how the package tool's answer is read.
func TestOrigin(t *testing.T) {
	for _, tt := range []struct{ dnf, want string }{
		{"echo fedora", `by dnf from "fedora"`},
		{"echo copr:copr.fedorainfracloud.org:scottames:ghostty", `by dnf from "copr:copr.fedorainfracloud.org:scottames:ghostty"`},
		{"echo @commandline", "by dnf from a downloaded .rpm"},
		{"echo 19278be6a81040f5b6cbc7bacea5148e", ""},
		{"echo '<unknown>'", ""},
		{"exit 0", ""},
		{"echo fedora; exit 1", ""},
	} {
		s := &System{Format: RPM, Arch: "x86_64", Tools: fakeTools(t, map[string]string{"dnf5": tt.dnf})}
		if got := s.Origin(t.Context(), Package{Name: "app", Version: "1.0-1", Arch: "x86_64"}); got != tt.want {
			t.Errorf("Origin() with dnf5 %q = %q, want %q", tt.dnf, got, tt.want)
		}
	}
}

// TestInstalledRealRPM asks the real rpm on an rpm system (Debian and
// Ubuntu can have an rpm with an empty database).
func TestInstalledRealRPM(t *testing.T) {
	s := &System{Format: RPM, Tools: NewTools(t.TempDir())}
	osr, err := ReadOSRelease()
	if _, perr := s.Tools.Path("rpm"); perr != nil || err != nil || FormatOf(osr) != RPM || runtime.GOOS != "linux" {
		t.Skip("not an rpm system")
	}
	pkgs, err := s.Installed(t.Context(), "rpm")
	if err != nil || len(pkgs) == 0 || pkgs[0].Name != "rpm" || pkgs[0].Version == "" || pkgs[0].State != Installed {
		t.Errorf("Installed(rpm) = %+v, %v; want rpm itself, installed", pkgs, err)
	}
	pkgs, err = s.Installed(t.Context(), "relup-no-such-package")
	if err != nil || len(pkgs) != 0 {
		t.Errorf("Installed() of a missing package = %+v, %v; want none", pkgs, err)
	}
}

// TestOwnerReal asks the system's own package tool who has bash, by both of
// its paths.
func TestOwnerReal(t *testing.T) {
	s, err := Detect()
	if err != nil || s.Format == None {
		t.Skip("no package tool here")
	}
	for _, path := range []string{"/usr/bin/bash", "/bin/bash"} {
		if _, err := os.Stat(path); err != nil {
			t.Skip("no bash here")
		}
		if got, err := s.Owner(t.Context(), path); err != nil || got.Name != "bash" || got.Version == "" {
			t.Errorf("Owner(%s) = %+v, %v; want bash", path, got, err)
		}
	}
}
