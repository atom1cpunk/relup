package system

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// PackageFile reads which package the file at path is, from the file itself.
func (s *System) PackageFile(ctx context.Context, path string) (Package, error) {
	if s.Format != RPM {
		return Package{}, fmt.Errorf("installing %s packages isn't built yet", s.Format)
	}
	if !filepath.IsAbs(path) {
		return Package{}, fmt.Errorf("%q isn't an absolute path", path)
	}
	out, _, err := s.Tools.Output(ctx, "rpm", []string{"-qp", "--qf", `%{NAME}\t%{EPOCH}:%{VERSION}-%{RELEASE}\t%{ARCH}\n`, "--", path})
	if err != nil {
		return Package{}, err
	}
	name, _, _ := strings.Cut(string(out), "\t")
	pkgs := parseRPM(out, name)
	if len(pkgs) != 1 || !validPackageName(name) || !packageVersion.MatchString(pkgs[0].Version) {
		return Package{}, errors.New("the file isn't a package relup can read")
	}
	if p := pkgs[0]; p.Arch != "noarch" && p.Arch != s.Arch {
		return Package{}, fmt.Errorf("the package is for another processor (%s)", p.Arch)
	}
	pkgs[0].State = NotInstalled
	return pkgs[0], nil
}

// packageVersion matches a package's version, epoch and release included.
var packageVersion = regexp.MustCompile(`^[A-Za-z0-9._+~^:-]+$`)

// CompareVersions compares two package versions as the package tool does:
// -1 if a is older, 0 if they're the same, +1 if a is newer.
func (s *System) CompareVersions(ctx context.Context, a, b string) (int, error) {
	if s.Format != RPM {
		return 0, fmt.Errorf("comparing %s versions isn't built yet", s.Format)
	}
	for _, v := range []string{a, b} {
		if !packageVersion.MatchString(v) { // it becomes part of a macro
			return 0, fmt.Errorf("%q isn't a package version", v)
		}
	}
	out, _, err := s.Tools.Output(ctx, "rpm", []string{"--eval", fmt.Sprintf(`%%{lua: print(rpm.vercmp("%s","%s"))}`, a, b)})
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || n < -1 || n > 1 {
		return 0, fmt.Errorf("rpm compared %s and %s as %q", a, b, strings.TrimSpace(string(out)))
	}
	return n, nil
}

// A Terminal is the user's, for a tool that shows its own text and asks its
// own questions.
type Terminal struct {
	In  io.Reader
	Out io.Writer
	Env []string // "NAME=value": the user's language and kind of terminal
}

// ErrNoRoot reports a system without a tool that runs another as root.
var ErrNoRoot = errors.New("installing and removing packages needs sudo, doas or run0")

// InstallPackages runs the package tool as root on package files, with the
// terminal: it shows what it will do and asks. No option answers for the
// user or turns off a check of the tool's. A stop doesn't end it: Ctrl-C in
// the terminal reaches the tool too, which knows how to stop safely. Whether
// the packages are installed is the package database's to say, not the
// error's.
func (s *System) InstallPackages(t Terminal, files ...string) error {
	if s.Format != RPM {
		return fmt.Errorf("installing %s packages isn't built yet", s.Format)
	}
	for _, f := range files {
		if !filepath.IsAbs(f) {
			return fmt.Errorf("%q isn't an absolute path", f)
		}
	}
	return s.asRoot(t, "dnf5", append([]string{"install"}, files...))
}

// InstallNamed is InstallPackages for packages of the system's own
// repositories, by name.
func (s *System) InstallNamed(t Terminal, names ...string) error {
	if s.Format != RPM {
		return fmt.Errorf("installing %s packages isn't built yet", s.Format)
	}
	for _, n := range names {
		if !validPackageName(n) {
			return fmt.Errorf("%q isn't a package", n)
		}
	}
	return s.asRoot(t, "dnf5", append([]string{"install"}, names...))
}

// PackageLog returns the package tool's own log, "" when there's none relup
// knows.
func (s *System) PackageLog() string {
	if s.Format == RPM {
		return "/var/log/dnf5.log"
	}
	return ""
}

// RemovePackage runs the package tool as root to remove an installed
// package, with the terminal, as InstallPackages does.
func (s *System) RemovePackage(t Terminal, p Package) error {
	if s.Format != RPM {
		return fmt.Errorf("removing %s packages isn't built yet", s.Format)
	}
	if !validPackageName(p.Name) || !validPackageName(p.Arch) {
		return fmt.Errorf("%q isn't a package", p.Name+"."+p.Arch)
	}
	// With the processor: a library may be installed for two.
	return s.asRoot(t, "dnf5", []string{"remove", p.Name + "." + p.Arch})
}

// RemoveCommand returns the command with which the user can uninstall the
// package called name; it's only shown.
func (s *System) RemoveCommand(name string) string {
	command := map[Format]string{RPM: "dnf remove ", Deb: "apt remove ", Pacman: "pacman -R "}[s.Format] + name
	if root, _ := s.rootTool(); root != "" {
		command = root + " " + command
	}
	return command
}

// rootTool returns the name and path of the tool that runs another as root,
// "" for none.
func (s *System) rootTool() (name, path string) {
	for _, name := range []string{"sudo", "doas", "run0"} {
		if path, err := s.Tools.Path(name); err == nil {
			return name, path
		}
	}
	return "", ""
}

func (s *System) asRoot(t Terminal, tool string, args []string) error {
	path, err := s.Tools.Path(tool)
	if err != nil {
		return err
	}
	_, root := s.rootTool()
	if root == "" {
		return ErrNoRoot
	}
	cmd := exec.Command(root, append([]string{"--", path}, args...)...) //nolint:gosec,noctx // G204: system tools by absolute path; a stop must not end them (see InstallPackages)
	// Without the fixed LC_ALL, which would win over the user's language.
	cmd.Env = append([]string{"PATH=" + fixedPath, "HOME=" + s.Tools.home}, t.Env...)
	cmd.Dir = "/"
	cmd.Stdin, cmd.Stdout, cmd.Stderr = t.In, t.Out, t.Out
	if err := cmd.Run(); err != nil {
		return &RunError{Tool: tool, Code: cmd.ProcessState.ExitCode(), Err: err}
	}
	return nil
}
