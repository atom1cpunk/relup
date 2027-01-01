package system

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestPackageFile(t *testing.T) {
	tests := []struct {
		name, out string
		want      Package
		wantErr   string
	}{
		{"LocalSend's", `localsend_app\t(none):1.19.1+66-66.fc45\tx86_64\n`, Package{"localsend_app", "1.19.1+66-66.fc45", "x86_64", NotInstalled}, ""},
		{"for every processor", `tool\t1:2.0-1\tnoarch\n`, Package{"tool", "1:2.0-1", "noarch", NotInstalled}, ""},
		{"another processor's", `tool\t(none):2.0-1\taarch64\n`, Package{}, "another processor"},
		{"a name that is an option", `--root\t(none):2.0-1\tx86_64\n`, Package{}, "can read"},
		{"a version with a macro", `tool\t(none):%%{x}-1\tx86_64\n`, Package{}, "can read"},
		{"nothing", ``, Package{}, "can read"},
	}
	for _, tt := range tests {
		s := &System{Format: RPM, Arch: "x86_64", Tools: fakeTools(t, map[string]string{"rpm": `printf -- '` + tt.out + `'`})}
		got, err := s.PackageFile(t.Context(), "/tmp/download.rpm")
		if diff := cmp.Diff(tt.want, got); diff != "" || (err == nil) != (tt.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
			t.Errorf("%s: PackageFile() error %v, want %q; (-want +got):\n%s", tt.name, err, tt.wantErr, diff)
		}
	}
	s := &System{Format: RPM, Arch: "x86_64", Tools: fakeTools(t, map[string]string{"rpm": "echo 'error: not an rpm package' >&2; exit 1"})}
	if _, err := s.PackageFile(t.Context(), "/tmp/download.rpm"); err == nil || !strings.Contains(err.Error(), "not an rpm package") {
		t.Errorf("PackageFile() of a broken file = %v, want rpm's reason", err)
	}
}

// TestCompareVersionsRealRPM asks the real rpm, where there is one.
func TestCompareVersionsRealRPM(t *testing.T) {
	s := &System{Format: RPM, Tools: NewTools(t.TempDir())}
	if _, err := s.Tools.Path("rpm"); err != nil {
		t.Skip("no rpm here")
	}
	for _, tt := range []struct {
		a, b string
		want int
	}{
		{"1.19.1+66-66.fc45", "1.19.1+66-66.fc45", 0},
		{"1.9-1", "1.10-1", -1},
		{"1:1.0-1", "2.0-1", 1},
		{"1.0~beta1-1", "1.0-1", -1},
	} {
		if got, err := s.CompareVersions(t.Context(), tt.a, tt.b); got != tt.want || err != nil {
			t.Errorf("CompareVersions(%s, %s) = %d, %v; want %d", tt.a, tt.b, got, err, tt.want)
		}
	}
	if _, err := s.CompareVersions(t.Context(), `1"))}`, "1"); err == nil {
		t.Error("CompareVersions() took a version that could end the macro")
	}
}

func TestInstallPackages(t *testing.T) {
	record := filepath.Join(t.TempDir(), "ran")
	const file = "/home/u/.cache/relup/tmp/run-1/file-1/download.rpm"
	asRoot := func(name string) string { return `echo "` + name + ` $*" >> ` + record + "\nshift; exec \"$@\"" }
	dnf := `echo "$*" >> ` + record + "\necho \"LANG=$LANG\"\nread answer\necho \"answer $answer\"\nexit 3"
	tests := []struct {
		name     string
		tools    map[string]string
		wantRoot string
	}{
		{"sudo first", map[string]string{"sudo": asRoot("sudo"), "run0": asRoot("run0"), "dnf5": dnf}, "sudo"},
		{"doas", map[string]string{"doas": asRoot("doas"), "run0": asRoot("run0"), "dnf5": dnf}, "doas"},
		{"run0", map[string]string{"run0": asRoot("run0"), "dnf5": dnf}, "run0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_ = os.Remove(record)
			tools := fakeTools(t, tt.tools)
			s := &System{Format: RPM, Arch: "x86_64", Tools: tools}
			var screen bytes.Buffer
			err := s.InstallPackages(Terminal{In: strings.NewReader("n\n"), Out: &screen, Env: []string{"LANG=de_DE.UTF-8"}}, file)
			var re *RunError
			if !errors.As(err, &re) || re.Code != 3 {
				t.Errorf("InstallPackages() = %v, want the tool's status 3", err)
			}
			if want := "LANG=de_DE.UTF-8\nanswer n\n"; screen.String() != want {
				t.Errorf("the terminal shows %q, want %q", screen.String(), want)
			}
			ran, _ := os.ReadFile(record)
			dnfPath, _ := tools.Path("dnf5")
			// Exactly this: no option that answers or skips a check.
			if want := tt.wantRoot + " -- " + dnfPath + " install " + file + "\ninstall " + file + "\n"; string(ran) != want {
				t.Errorf("ran %q, want %q", ran, want)
			}
		})
	}
	s := &System{Format: RPM, Tools: fakeTools(t, map[string]string{"dnf5": dnf})}
	if err := s.InstallPackages(Terminal{}, file); !errors.Is(err, ErrNoRoot) {
		t.Errorf("InstallPackages() without sudo = %v, want ErrNoRoot", err)
	}
	if err := s.InstallPackages(Terminal{}, "--nogpgcheck"); err == nil || errors.Is(err, ErrNoRoot) {
		t.Errorf("InstallPackages(an option) = %v, want it refused", err)
	}
}

// TestInstallPackagesLanguage checks that the package tool speaks the user's
// language.
func TestInstallPackagesLanguage(t *testing.T) {
	s := &System{Format: RPM, Arch: "x86_64", Tools: fakeTools(t, map[string]string{
		"sudo": `shift; exec "$@"`, "dnf5": `echo "speaks ${LC_ALL:-${LC_MESSAGES:-$LANG}}"`})}
	var screen bytes.Buffer
	if err := s.InstallPackages(Terminal{In: strings.NewReader(""), Out: &screen, Env: []string{"LANG=de_DE.UTF-8"}}, "/tmp/download.rpm"); err != nil {
		t.Fatal(err)
	}
	if got, want := screen.String(), "speaks de_DE.UTF-8\n"; got != want {
		t.Errorf("the package tool %q, want %q", got, want)
	}
}

func TestRemovePackage(t *testing.T) {
	record := filepath.Join(t.TempDir(), "ran")
	s := &System{Format: RPM, Arch: "x86_64", Tools: fakeTools(t, map[string]string{"sudo": `shift; exec "$@"`, "dnf5": `echo "$*" >> ` + record})}
	if err := s.RemovePackage(Terminal{}, Package{Name: "gum", Arch: "x86_64"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"--all", "g*", ""} {
		if err := s.RemovePackage(Terminal{}, Package{Name: name, Arch: "x86_64"}); err == nil {
			t.Errorf("RemovePackage(%q) = nil, want it refused", name)
		}
	}
	if ran, _ := os.ReadFile(record); string(ran) != "remove gum.x86_64\n" {
		t.Errorf("ran %q, want exactly remove gum.x86_64", ran)
	}
}

// TestInstallNamed checks the command for packages from the system's
// repositories, and that nothing but a name gets into it.
func TestInstallNamed(t *testing.T) {
	record := filepath.Join(t.TempDir(), "ran")
	s := &System{Format: RPM, Arch: "x86_64", Tools: fakeTools(t, map[string]string{"sudo": `shift; exec "$@"`, "dnf5": `echo "$*" >> ` + record})}
	if err := s.InstallNamed(Terminal{}, "fuse-libs", "fuse"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"--nogpgcheck", "/tmp/x.rpm", "f*", ""} {
		if err := s.InstallNamed(Terminal{}, name); err == nil {
			t.Errorf("InstallNamed(%q) = nil, want it refused", name)
		}
	}
	if ran, _ := os.ReadFile(record); string(ran) != "install fuse-libs fuse\n" {
		t.Errorf("ran %q, want exactly install fuse-libs fuse", ran)
	}
}

func TestPackageFileDeb(t *testing.T) {
	tests := []struct {
		name, out string
		want      Package
		wantErr   string
	}{
		{"this processor's", `localsend\t1.17.0\tamd64\n`, Package{"localsend", "1.17.0", "amd64", NotInstalled}, ""},
		{"an epoch and a revision", `tool++\t1:2.0~rc1-0ppa1\tamd64\n`, Package{"tool++", "1:2.0~rc1-0ppa1", "amd64", NotInstalled}, ""},
		{"for every processor", `tool\t2.0\tall\n`, Package{"tool", "2.0", "all", NotInstalled}, ""},
		{"another processor's", `tool\t2.0\tarm64\n`, Package{}, "another processor"},
		{"a name that is an option", `--root\t2.0\tamd64\n`, Package{}, "can read"},
		{"no version", `tool\t\tamd64\n`, Package{}, "can read"},
		{"nothing", ``, Package{}, "can read"},
	}
	for _, tt := range tests {
		s := &System{Format: Deb, Arch: "amd64", Tools: fakeTools(t, map[string]string{"dpkg-deb": `printf -- '` + tt.out + `'`})}
		got, err := s.PackageFile(t.Context(), "/tmp/download.deb")
		if diff := cmp.Diff(tt.want, got); diff != "" || (err == nil) != (tt.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
			t.Errorf("%s: PackageFile() error %v, want %q; (-want +got):\n%s", tt.name, err, tt.wantErr, diff)
		}
	}
}

// TestCompareVersionsDeb checks how dpkg's exit status is read.
func TestCompareVersionsDeb(t *testing.T) {
	for _, tt := range []struct {
		name, dpkg string
		want       int
		wantErr    bool
	}{
		{"older", `[ "$3" = lt ]`, -1, false},
		{"the same", `[ "$3" = eq ]`, 0, false},
		{"newer", `exit 1`, 1, false},
		{"a version dpkg can't read", `exit 2`, 0, true},
	} {
		s := &System{Format: Deb, Tools: fakeTools(t, map[string]string{"dpkg": tt.dpkg})}
		if got, err := s.CompareVersions(t.Context(), "1.0", "2.0"); got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("%s: CompareVersions() = %d, %v; want %d, an error: %v", tt.name, got, err, tt.want, tt.wantErr)
		}
	}
}

// TestRealDpkg asks the real dpkg, where there is one, as on the CI's Ubuntu.
func TestRealDpkg(t *testing.T) {
	s := &System{Format: Deb, Arch: "amd64", Tools: NewTools(t.TempDir())}
	for _, tool := range Deb.tools() {
		if _, err := s.Tools.Path(tool); err != nil {
			t.Skip("no dpkg here")
		}
	}
	for _, tt := range []struct {
		a, b string
		want int
	}{
		{"1.9-1", "1.10-1", -1},
		{"1:1.0", "2.0", 1},
		{"1.0~beta1", "1.0", -1},
		{"1.0", "1.0-0", 0},
	} {
		if got, err := s.CompareVersions(t.Context(), tt.a, tt.b); got != tt.want || err != nil {
			t.Errorf("CompareVersions(%s, %s) = %d, %v; want %d", tt.a, tt.b, got, err, tt.want)
		}
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "DEBIAN"), 0o755); err != nil { //nolint:gosec // G301: dpkg-deb wants 0755
		t.Fatal(err)
	}
	control := "Package: tool++\nVersion: 1:2.0-1\nArchitecture: all\nMaintainer: a <a@example.com>\nDescription: a test\n"
	if err := os.WriteFile(filepath.Join(dir, "DEBIAN", "control"), []byte(control), 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "download.deb")
	if _, _, err := s.Tools.Output(t.Context(), "dpkg-deb", []string{"--build", dir, file}); err != nil {
		t.Fatal(err)
	}
	want := Package{"tool++", "1:2.0-1", "all", NotInstalled}
	if got, err := s.PackageFile(t.Context(), file); got != want || err != nil {
		t.Errorf("PackageFile() = %+v, %v; want %+v", got, err, want)
	}
	if err := os.WriteFile(file, []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.PackageFile(t.Context(), file); err == nil {
		t.Errorf("PackageFile() of a broken file = %+v, want an error", got)
	}
}

// TestAptGet checks the exact commands apt-get gets: no option that answers or
// skips a check.
func TestAptGet(t *testing.T) {
	record := filepath.Join(t.TempDir(), "ran")
	s := &System{Format: Deb, Arch: "amd64", Tools: fakeTools(t, map[string]string{"sudo": `shift; exec "$@"`, "apt-get": `echo "$*" >> ` + record})}
	if err := s.InstallPackages(Terminal{}, "/tmp/a/download.deb", "/tmp/b/download.deb"); err != nil {
		t.Error(err)
	}
	if err := s.InstallNamed(Terminal{}, "libfuse2t64"); err != nil {
		t.Error(err)
	}
	if err := s.RemovePackage(Terminal{}, Package{Name: "gum", Arch: "amd64"}); err != nil {
		t.Error(err)
	}
	want := "install /tmp/a/download.deb /tmp/b/download.deb\ninstall libfuse2t64\nremove gum:amd64\n"
	if ran, _ := os.ReadFile(record); string(ran) != want {
		t.Errorf("ran %q, want %q", ran, want)
	}
}

func TestPackageFilePacman(t *testing.T) {
	info := func(name, version, arch string) string {
		return "Name            : " + name + "\nVersion         : " + version + "\nDescription     : A tool\n                  Name : other\nArchitecture    : " + arch + "\nOptional Deps   : git: for repositories\n"
	}
	tests := []struct {
		name, out string
		want      Package
		wantErr   string
	}{
		{"this processor's", info("gum", "1:0.17.0-1", "x86_64"), Package{"gum", "1:0.17.0-1", "x86_64", NotInstalled}, ""},
		{"for every processor", info("gum", "0.17.0-1", "any"), Package{"gum", "0.17.0-1", "any", NotInstalled}, ""},
		{"another processor's", info("gum", "0.17.0-1", "aarch64"), Package{}, "another processor"},
		{"a name that is an option", info("--root", "0.17.0-1", "x86_64"), Package{}, "can read"},
		{"nothing", "", Package{}, "can read"},
	}
	for _, tt := range tests {
		s := &System{Format: Pacman, Arch: "x86_64", Tools: fakeTools(t, map[string]string{"pacman": "cat <<'END'\n" + tt.out + "END"})}
		got, err := s.PackageFile(t.Context(), "/tmp/download.pkg.tar.zst")
		if diff := cmp.Diff(tt.want, got); diff != "" || (err == nil) != (tt.wantErr == "") || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
			t.Errorf("%s: PackageFile() error %v, want %q; (-want +got):\n%s", tt.name, err, tt.wantErr, diff)
		}
	}
}

// TestRealPacman asks the real pacman, where there is one.
func TestRealPacman(t *testing.T) {
	s := &System{Format: Pacman, Arch: "x86_64", Tools: NewTools(t.TempDir())}
	for _, tool := range Pacman.tools() {
		if _, err := s.Tools.Path(tool); err != nil {
			t.Skip("no pacman here")
		}
	}
	for _, tt := range []struct {
		a, b string
		want int
	}{
		{"1.9-1", "1.10-1", -1},
		{"1:1.0-1", "2.0-1", 1},
		{"1.0rc1-1", "1.0-1", -1},
		{"1.0-1", "1.0-1", 0},
	} {
		if got, err := s.CompareVersions(t.Context(), tt.a, tt.b); got != tt.want || err != nil {
			t.Errorf("CompareVersions(%s, %s) = %d, %v; want %d", tt.a, tt.b, got, err, tt.want)
		}
	}
	if pkgs, err := s.Installed(t.Context(), "pacman"); err != nil || len(pkgs) != 1 || pkgs[0].State != Installed {
		t.Errorf("Installed(pacman) = %+v, %v; want pacman itself", pkgs, err)
	}
	if pkgs, err := s.Installed(t.Context(), "relup-no-such-package"); err != nil || len(pkgs) != 0 {
		t.Errorf("Installed() of a missing package = %+v, %v; want none", pkgs, err)
	}
	junk := filepath.Join(t.TempDir(), "download.pkg.tar.zst")
	if err := os.WriteFile(junk, []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := s.PackageFile(t.Context(), junk); err == nil {
		t.Errorf("PackageFile() of a broken file = %+v, want an error", got)
	}
}

// TestPacman checks the exact commands pacman gets: no option that answers or
// skips a check, and none that refreshes its package list.
func TestPacman(t *testing.T) {
	record := filepath.Join(t.TempDir(), "ran")
	s := &System{Format: Pacman, Arch: "x86_64", Tools: fakeTools(t, map[string]string{"sudo": `shift; exec "$@"`, "pacman": `echo "$*" >> ` + record})}
	if err := s.InstallPackages(Terminal{}, "/tmp/a/download.pkg.tar.zst", "/tmp/b/download.pkg.tar.zst"); err != nil {
		t.Error(err)
	}
	if err := s.InstallNamed(Terminal{}, "fuse2"); err != nil {
		t.Error(err)
	}
	if err := s.RemovePackage(Terminal{}, Package{Name: "gum"}); err != nil { // as Installed returns it
		t.Error(err)
	}
	if err := s.RemovePackage(Terminal{}, Package{Name: "--all"}); err == nil {
		t.Error("RemovePackage(--all) = nil, want it refused")
	}
	want := "-U /tmp/a/download.pkg.tar.zst /tmp/b/download.pkg.tar.zst\n-S fuse2\n-R gum\n"
	if ran, _ := os.ReadFile(record); string(ran) != want {
		t.Errorf("ran %q, want %q", ran, want)
	}
}
