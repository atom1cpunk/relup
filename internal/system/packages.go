package system

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/atom1cpunk/relup/internal/safetext"
)

// State is an installed package's state.
type State int

// The states. Broken is a package its tool left half done (dpkg's
// half-installed, unpacked, half-configured, or needing a reinstall). Giving
// the tool the package again finishes it.
const (
	NotInstalled State = iota
	Installed
	Broken
)

func (s State) String() string {
	switch s {
	case Installed:
		return "installed"
	case Broken:
		return "half installed"
	}
	return "not installed"
}

// A Package is an installed package.
type Package struct {
	Name    string
	Version string // as the tool writes it, epoch and release included
	Arch    string // in the format's spelling; "noarch", "all" or "any" for none
	State   State
}

// Runs reports whether p is for this system's processor, or for any.
func (s *System) Runs(p Package) bool {
	return p.Arch == s.Arch || slices.Contains([]string{"noarch", "all", "any"}, p.Arch)
}

// Installed returns the installed packages named name: none when it isn't
// installed, more than one for several architectures (rpm and dpkg allow
// it). Names are checked first.
func (s *System) Installed(ctx context.Context, name string) ([]Package, error) {
	if !validPackageName(name) {
		return nil, fmt.Errorf("%q isn't a package name", name)
	}
	switch s.Format {
	case RPM:
		out, err := s.query(ctx, "rpm", "-q", "--qf", `%{NAME}\t%{EPOCH}:%{VERSION}-%{RELEASE}\t%{ARCH}\n`, "--", name)
		if err != nil {
			return nil, err
		}
		return parseRPM(out, name), nil
	case Deb:
		out, err := s.query(ctx, "dpkg-query", "-W", "-f", `${Package}\t${Version}\t${Architecture}\t${Status}\n`, "--", name)
		if err != nil {
			return nil, err
		}
		return parseDpkg(out, name), nil
	case Pacman:
		out, err := s.query(ctx, "pacman", "-Q", "--", name)
		if err != nil {
			return nil, err
		}
		return parsePacman(out, name), nil
	}
	return nil, errNoFormat
}

// query asks the package database about one package or file, and returns
// nothing when it isn't there. Every tool exits with 1 for that, but rpm and
// pacman also when they can't read the database: only their message tells.
func (s *System) query(ctx context.Context, tool string, args ...string) ([]byte, error) {
	out, _, err := s.Tools.Output(ctx, tool, args)
	var run *RunError
	if !errors.As(err, &run) || run.Code != 1 {
		return out, err
	}
	missing := true
	switch tool {
	case "rpm":
		missing = !strings.HasPrefix(run.Stderr, "error:")
	case "pacman":
		missing = strings.HasSuffix(run.Stderr, "was not found") || strings.Contains(run.Stderr, "No package owns ")
	}
	if missing {
		return nil, nil
	}
	return nil, err
}

// Owner returns the installed package that the file at path belongs to, for
// this system's processor; empty when it belongs to none.
func (s *System) Owner(ctx context.Context, path string) (Package, error) {
	if !filepath.IsAbs(path) {
		return Package{}, fmt.Errorf("%q isn't an absolute path", path)
	}
	var pkgs []Package
	switch s.Format {
	case RPM:
		out, err := s.query(ctx, "rpm", "-qf", "--qf", `%{NAME}\t%{EPOCH}:%{VERSION}-%{RELEASE}\t%{ARCH}\n`, "--", path)
		if err != nil {
			return Package{}, err
		}
		pkgs = parseRPM(out, "")
	case Deb:
		name, err := s.dpkgOwner(ctx, path)
		if err != nil || name == "" {
			return Package{}, err
		}
		if pkgs, err = s.Installed(ctx, name); err != nil {
			return Package{}, err
		}
	case Pacman:
		out, err := s.query(ctx, "pacman", "-Qoq", "--", path)
		name := strings.TrimSpace(string(out))
		if err != nil || name == "" {
			return Package{}, err
		}
		if pkgs, err = s.Installed(ctx, name); err != nil {
			return Package{}, err
		}
	}
	for _, p := range pkgs {
		if validPackageName(p.Name) && (s.Runs(p) || p.Arch == "") { // pacman doesn't say
			return p, nil
		}
	}
	return Package{}, nil
}

// dpkgOwner returns the name of the package the file at path belongs to, ""
// for none. dpkg knows a file only by the path in its package.
func (s *System) dpkgOwner(ctx context.Context, path string) (string, error) {
	paths := []string{path}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		real := filepath.Join(dir, filepath.Base(path)) // /bin leads to /usr/bin
		paths = append(paths, real)
		if old, ok := strings.CutPrefix(real, "/usr"); ok {
			paths = append(paths, old) // some packages still say /bin
		}
	}
	// A command that several packages offer (vi) is a link through this
	// folder to the one in use.
	if to, err := os.Readlink(path); err == nil && strings.HasPrefix(to, "/etc/alternatives/") {
		if real, err := filepath.EvalSymlinks(path); err == nil {
			paths = append(paths, real)
		}
	}
	for _, p := range paths {
		out, err := s.query(ctx, "dpkg-query", "-S", "--", p)
		if err != nil {
			return "", err
		}
		if name := parseDpkgOwner(out, p); name != "" {
			return name, nil
		}
	}
	return "", nil
}

// parseDpkgOwner reads dpkg-query -S's lines ("libc6:amd64, libc6:i386: path")
// for the package that has path itself: dpkg takes it as a pattern, and has
// lines for diversions too.
func parseDpkgOwner(out []byte, path string) string {
	for line := range strings.Lines(string(out)) {
		names, ok := strings.CutSuffix(strings.TrimRight(line, "\n"), ": "+path)
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(names, ",")
		name, _, _ = strings.Cut(name, ":")
		if validPackageName(name) {
			return name
		}
	}
	return ""
}

// Origin says what installed the package p, and from where: `by dnf from
// "fedora"`; "" when the package tool can't tell. It's only shown.
func (s *System) Origin(ctx context.Context, p Package) string {
	if !validPackageName(p.Name) {
		return ""
	}
	switch s.Format {
	case RPM:
		return s.dnfOrigin(ctx, p)
	case Deb:
		out, _, err := s.Tools.Output(ctx, "apt-cache", []string{"policy", "--", p.Name})
		if from := parsePolicy(out); err == nil && from != "" {
			return fmt.Sprintf("by apt from %q", safetext.Line(from))
		}
	case Pacman:
		return s.pacmanOrigin(ctx, p.Name)
	}
	return ""
}

// pacmanOrigin is Origin for pacman, which records only how it checked a
// package: not at all for one installed from a file, as one from the AUR is.
func (s *System) pacmanOrigin(ctx context.Context, name string) string {
	out, _, err := s.Tools.Output(ctx, "pacman", []string{"-Qi", "--", name})
	if err != nil {
		return ""
	}
	if pacmanFields(out)["Validated By"] == "None" {
		return "by pacman from a package file"
	}
	out, _, err = s.Tools.Output(ctx, "pacman", []string{"-Si", "--", name})
	if repo := pacmanFields(out)["Repository"]; err == nil && repo != "" {
		return fmt.Sprintf("by pacman from %q", safetext.Line(repo))
	}
	return ""
}

// parsePolicy reads from apt-cache policy where the installed version can be
// downloaded ("deb.debian.org/debian stable/main"); "" when no repository has
// it, as for a downloaded .deb. The installed version's line starts with
// "***", and its sources follow, indented deeper than the versions.
func parsePolicy(out []byte) string {
	installed := false
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		switch {
		case strings.HasPrefix(line, " *** "):
			installed = true
		case !installed:
		case !strings.HasPrefix(line, "        "):
			return ""
		case len(f) >= 3 && strings.Contains(f[1], "://"):
			_, address, _ := strings.Cut(f[1], "://")
			return address + " " + f[2]
		}
	}
	return ""
}

func (s *System) dnfOrigin(ctx context.Context, p Package) string {
	if !validPackageName(p.Arch) {
		return ""
	}
	out, _, err := s.Tools.Output(ctx, "dnf5", []string{"-q", "-C", "repoquery", "--installed", "--qf", `%{from_repo}\n`, "--", p.Name + "." + p.Arch})
	repo, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	switch {
	case err != nil, repo == "", strings.HasPrefix(repo, "<"), hashed.MatchString(repo):
		return ""
	case repo == "@commandline":
		return "by dnf from a downloaded .rpm"
	}
	return fmt.Sprintf("by dnf from %q", safetext.Line(repo))
}

// hashed matches what dnf has instead of a repository's name for some
// packages, such as those that came with the system.
var hashed = regexp.MustCompile(`^[0-9a-f]{32,}$`)

// validPackageName reports whether s can be a package's name in any of the
// three formats, and nothing else: no option, no pattern, no path.
func validPackageName(s string) bool {
	if s == "" || len(s) > 255 || !isAlnum(s[0]) {
		return false
	}
	for i := range len(s) {
		if c := s[i]; !isAlnum(c) && !strings.ContainsRune("+-._", rune(c)) {
			return false
		}
	}
	return true
}

func isAlnum(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}

// parseRPM reads rpm -q's lines (name, epoch:version-release, arch); a
// line for another name (rpm matches name-version forms too; "" takes any) or
// the "is not installed" message is left out. To rpm, epoch 0 is the same as
// none.
func parseRPM(out []byte, name string) []Package {
	pkgs := parsePackages(out, name)
	for i, p := range pkgs {
		pkgs[i].Version = strings.TrimPrefix(strings.TrimPrefix(p.Version, "(none):"), "0:")
	}
	return pkgs
}

// parsePackages reads lines of a name, version and arch, as the tool writes
// them, for name or, when it's "", for any.
func parsePackages(out []byte, name string) []Package {
	var pkgs []Package
	for line := range strings.Lines(string(out)) {
		f := strings.Split(strings.TrimRight(line, "\n"), "\t")
		if len(f) != 3 || name != "" && f[0] != name {
			continue
		}
		pkgs = append(pkgs, Package{Name: f[0], Version: f[1], Arch: f[2], State: Installed})
	}
	return pkgs
}

// parseDpkg reads dpkg-query's lines (name, version, arch, status: want,
// error flag, state); a package that was removed or never installed is
// left out.
func parseDpkg(out []byte, name string) []Package {
	var pkgs []Package
	for line := range strings.Lines(string(out)) {
		f := strings.Split(strings.TrimRight(line, "\n"), "\t")
		if len(f) != 4 || f[0] != name {
			continue
		}
		status := strings.Fields(f[3])
		if len(status) != 3 {
			continue
		}
		state := Broken
		switch status[2] {
		case "not-installed", "config-files":
			continue
		case "installed", "triggers-awaited", "triggers-pending":
			if status[1] == "ok" {
				state = Installed
			}
		}
		pkgs = append(pkgs, Package{Name: f[0], Version: f[1], Arch: f[2], State: state})
	}
	return pkgs
}

// parsePacman reads pacman -Q's line (name, version); pacman installs one
// architecture, so Arch is left empty.
func parsePacman(out []byte, name string) []Package {
	var pkgs []Package
	for line := range strings.Lines(string(out)) {
		f := strings.Fields(line)
		if len(f) != 2 || f[0] != name {
			continue
		}
		pkgs = append(pkgs, Package{Name: f[0], Version: f[1], State: Installed})
	}
	return pkgs
}
