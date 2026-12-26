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
