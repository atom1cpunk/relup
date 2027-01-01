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
	if !filepath.IsAbs(path) {
		return Package{}, fmt.Errorf("%q isn't an absolute path", path)
	}
	var tool string
	var args []string
	switch s.Format {
	case RPM:
		tool, args = "rpm", []string{"-qp", "--qf", `%{NAME}\t%{EPOCH}:%{VERSION}-%{RELEASE}\t%{ARCH}\n`, "--", path}
	case Deb:
		tool, args = "dpkg-deb", []string{"--show", `--showformat=${Package}\t${Version}\t${Architecture}\n`, "--", path}
	case Pacman:
		tool, args = "pacman", []string{"-Qip", "--", path}
	default:
		return Package{}, errNoFormat
	}
	out, _, err := s.Tools.Output(ctx, tool, args)
	if err != nil {
		return Package{}, err
	}
	if s.Format == Pacman {
		out = pacmanLine(out)
	}
	name, _, _ := strings.Cut(string(out), "\t")
	pkgs := parsePackages(out, name)
	if s.Format == RPM {
		pkgs = parseRPM(out, name)
	}
	if len(pkgs) != 1 || !validPackageName(name) || !packageVersion.MatchString(pkgs[0].Version) {
		return Package{}, errors.New("the file isn't a package relup can read")
	}
	if p := pkgs[0]; !s.Runs(p) {
		return Package{}, fmt.Errorf("the package is for another processor (%s)", p.Arch)
	}
	pkgs[0].State = NotInstalled
	return pkgs[0], nil
}

// errNoFormat reports a system without a package tool relup uses; relup offers
// no packages there.
var errNoFormat = errors.New("this system has no package tool relup uses")

// pacmanLine returns the name, version and processor in what pacman -Qi says
// about one package ("Name            : gum"), as the line rpm is asked for.
func pacmanLine(out []byte) []byte {
	fields := pacmanFields(out)
	return []byte(fields["Name"] + "\t" + fields["Version"] + "\t" + fields["Architecture"] + "\n")
}

// pacmanFields reads what pacman -Qi or -Si says about one package.
func pacmanFields(out []byte) map[string]string {
	fields := map[string]string{}
	for line := range strings.Lines(string(out)) {
		key, value, ok := strings.Cut(line, ":")
		key = strings.TrimSpace(key)
		if _, seen := fields[key]; ok && !seen { // the first: a description may have lines like these
			fields[key] = strings.TrimSpace(value)
		}
	}
	return fields
}

// packageVersion matches a package's version, epoch and release included.
var packageVersion = regexp.MustCompile(`^[A-Za-z0-9._+~^:-]+$`)

// CompareVersions compares two package versions as the package tool does:
// -1 if a is older, 0 if they're the same, +1 if a is newer.
func (s *System) CompareVersions(ctx context.Context, a, b string) (int, error) {
	for _, v := range []string{a, b} {
		if !packageVersion.MatchString(v) { // it becomes part of a macro
			return 0, fmt.Errorf("%q isn't a package version", v)
		}
	}
	switch s.Format {
	case RPM:
		return s.compareRPM(ctx, a, b)
	case Deb:
		return s.compareDeb(ctx, a, b)
	case Pacman:
		out, _, err := s.Tools.Output(ctx, "vercmp", []string{a, b})
		return compared("vercmp", a, b, out, err)
	}
	return 0, errNoFormat
}

// compareDeb is CompareVersions with dpkg, which answers a yes-or-no question
// with its exit status: 0 or 1.
func (s *System) compareDeb(ctx context.Context, a, b string) (int, error) {
	for _, q := range []struct {
		relation string
		result   int
	}{{"lt", -1}, {"eq", 0}} {
		_, _, err := s.Tools.Output(ctx, "dpkg", []string{"--compare-versions", a, q.relation, b})
		if err == nil {
			return q.result, nil
		}
		var run *RunError
		if !errors.As(err, &run) || run.Code != 1 {
			return 0, err
		}
	}
	return 1, nil
}

func (s *System) compareRPM(ctx context.Context, a, b string) (int, error) {
	out, _, err := s.Tools.Output(ctx, "rpm", []string{"--eval", fmt.Sprintf(`%%{lua: print(rpm.vercmp("%s","%s"))}`, a, b)})
	return compared("rpm", a, b, out, err)
}

// compared reads the answer out, or err, of a tool that compared the versions
// a and b: -1, 0 or 1.
func compared(tool, a, b string, out []byte, err error) (int, error) {
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil || n < -1 || n > 1 {
		return 0, fmt.Errorf("%s compared %s and %s as %q", tool, a, b, strings.TrimSpace(string(out)))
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
// terminal: it shows what it will do and asks (apt-get only when more than
// the packages given would change). No option answers for the user or turns
// off a check of the tool's. A stop doesn't end it: Ctrl-C in
// the terminal reaches the tool too, which knows how to stop safely. Whether
// the packages are installed is the package database's to say, not the
// error's.
func (s *System) InstallPackages(t Terminal, files ...string) error {
	for _, f := range files {
		if !filepath.IsAbs(f) {
			return fmt.Errorf("%q isn't an absolute path", f)
		}
	}
	return s.packageTool(t, installFiles, files...)
}

// InstallNamed is InstallPackages for packages of the system's own
// repositories, by name.
func (s *System) InstallNamed(t Terminal, names ...string) error {
	for _, n := range names {
		if !validPackageName(n) {
			return fmt.Errorf("%q isn't a package", n)
		}
	}
	return s.packageTool(t, installNamed, names...)
}

// PackageLog returns the package tool's own log, "" when there's none relup
// knows.
func (s *System) PackageLog() string {
	switch s.Format {
	case RPM:
		return "/var/log/dnf5.log"
	case Deb:
		return "/var/log/apt/term.log"
	case Pacman:
		return "/var/log/pacman.log"
	}
	return ""
}

// PackageTool returns the name of the package tool, for messages and the log.
func (s *System) PackageTool() string {
	switch s.Format {
	case RPM:
		return "dnf"
	case Deb:
		return "apt-get"
	case Pacman:
		return "pacman"
	}
	return "the package tool"
}

// UpgradeFirst returns the command to run when the package tool couldn't
// download a package of the system's own repositories, "" where the tool
// renews its package list itself or an old list does no harm. Arch keeps only
// the newest packages, and renewing the list alone could leave the system half
// updated (GO-PLAN.md §3.5).
func (s *System) UpgradeFirst() string {
	if s.Format != Pacman {
		return ""
	}
	return s.withRoot("pacman -Syu")
}

// RemovePackage runs the package tool as root to remove an installed
// package, with the terminal, as InstallPackages does.
func (s *System) RemovePackage(t Terminal, p Package) error {
	if !validPackageName(p.Name) || s.Format != Pacman && !validPackageName(p.Arch) {
		return fmt.Errorf("%q isn't a package", p.Name+"."+p.Arch)
	}
	name := p.Name
	switch s.Format { // with the processor: a library may be installed for two
	case RPM:
		name += "." + p.Arch
	case Deb:
		name += ":" + p.Arch
	}
	return s.packageTool(t, remove, name)
}

// An action is what the package tool is run for.
type action int

const (
	installFiles action = iota
	installNamed
	remove
)

// packageTool runs the package tool as root to do what on packages.
func (s *System) packageTool(t Terminal, what action, packages ...string) error {
	var tool string
	commands := map[action]string{installFiles: "install", installNamed: "install", remove: "remove"}
	switch s.Format {
	case RPM:
		tool = "dnf5"
	case Deb:
		tool = "apt-get" // apt's commands may change between versions; apt-get's don't
	case Pacman:
		tool = "pacman"
		commands = map[action]string{installFiles: "-U", installNamed: "-S", remove: "-R"}
	default:
		return errNoFormat
	}
	return s.asRoot(t, tool, append([]string{commands[what]}, packages...))
}

// RemoveCommand returns the command with which the user can uninstall the
// package called name; it's only shown.
func (s *System) RemoveCommand(name string) string {
	return s.withRoot(map[Format]string{RPM: "dnf remove ", Deb: "apt remove ", Pacman: "pacman -R "}[s.Format] + name)
}

// withRoot returns command as the user types it to run it as root.
func (s *System) withRoot(command string) string {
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
