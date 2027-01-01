// Package system is relup's boundary with the system (GO-PLAN.md
// §3.9): which system this is, its package format and architecture, the
// versions of installed packages, installing packages, and running system
// tools by absolute path in a fixed environment.
package system

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

// Format is a package format.
type Format int

// The package formats; None means single files only (an unknown system, or
// its package tool missing).
const (
	None Format = iota
	RPM
	Deb
	Pacman
)

func (f Format) String() string {
	switch f {
	case RPM:
		return "rpm"
	case Deb:
		return "deb"
	case Pacman:
		return "pacman"
	}
	return "none"
}

// Arch returns the processor's name in the format's own spelling
// (amd64 and arm64 for deb; x86_64 and aarch64 for rpm and Arch), from
// goarch (runtime.GOARCH); "" for a processor relup doesn't build for.
func (f Format) Arch(goarch string) string {
	switch goarch {
	case "amd64":
		if f == Deb {
			return "amd64"
		}
		return "x86_64"
	case "arm64":
		if f == Deb {
			return "arm64"
		}
		return "aarch64"
	}
	return ""
}

// tools returns the tools the format needs, all of them present (the
// package tool must really be there). rpm needs dnf 5: systems with dnf 4
// (RHEL) aren't supported.
func (f Format) tools() []string {
	switch f {
	case RPM:
		return []string{"rpm", "dnf5"}
	case Deb:
		return []string{"dpkg", "dpkg-deb", "dpkg-query", "apt-get"}
	case Pacman:
		return []string{"pacman", "vercmp"}
	}
	return nil
}

// A System is the system relup runs on.
type System struct {
	OS     OSRelease
	Format Format
	Arch   string // in Format's spelling; runtime.GOARCH's for None
	Tools  *Tools
	Libs   string // the folder of the system's libraries
}

// MissingForFUSE returns the packages an AppImage that needs libfuse.so.2
// lacks to start: the library's own, and that of fusermount, the program the
// library runs.
func (s *System) MissingForFUSE() []string {
	var library, program string
	switch s.Format {
	case RPM:
		library, program = "fuse-libs", "fuse"
	case Deb:
		library, program = "libfuse2t64", "fuse3"
	case Pacman:
		library, program = "fuse2", "fuse2"
	default:
		return nil
	}
	var missing []string
	if _, err := os.Stat(filepath.Join(s.Libs, "libfuse.so.2")); err != nil {
		missing = append(missing, library)
	}
	if _, err := s.Tools.Path("fusermount"); err != nil {
		missing = append(missing, program)
	}
	return slices.Compact(missing)
}

// libs returns the folder of the system's libraries.
func libs(f Format, goarch string) string {
	switch f {
	case Deb:
		// Debian's own names for the folders: the processor's as rpm spells it.
		return "/usr/lib/" + RPM.Arch(goarch) + "-linux-gnu"
	case Pacman:
		return "/usr/lib"
	}
	return "/usr/lib64"
}

// Detect reads which system this is.
func Detect() (*System, error) {
	osr, err := ReadOSRelease()
	if err != nil {
		return nil, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("finding your home folder: %w", err)
	}
	return detect(osr, NewTools(home), runtime.GOARCH), nil
}

func detect(osr OSRelease, tools *Tools, goarch string) *System {
	s := &System{OS: osr, Format: FormatOf(osr), Tools: tools}
	for _, name := range s.Format.tools() {
		if _, err := tools.Path(name); err != nil {
			s.Format = None
			break
		}
	}
	s.Arch = s.Format.Arch(goarch)
	if s.Format == None {
		s.Arch = goarch
	}
	s.Libs = libs(s.Format, goarch)
	return s
}

// FormatOf returns the package format os-release names: by ID, then by
// ID_LIKE in its order (Mint and LMDE say "ubuntu debian" or "debian").
func FormatOf(osr OSRelease) Format {
	for _, id := range slices.Concat([]string{osr.ID}, osr.IDLike) {
		switch id {
		case "fedora":
			return RPM
		case "debian", "ubuntu", "linuxmint":
			return Deb
		case "arch":
			return Pacman
		}
	}
	return None
}

// systemDirs returns where system tools are run from, never PATH.
func systemDirs() []string { return []string{"/usr/bin", "/usr/sbin"} }

// toolPath returns name's absolute path in dirs.
func toolPath(dirs []string, name string) (string, error) {
	if !validPackageName(name) {
		return "", fmt.Errorf("%q isn't a tool's name", name)
	}
	for _, dir := range dirs {
		p := filepath.Join(dir, name)
		if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return p, nil
		}
	}
	return "", fmt.Errorf("%s isn't installed", name)
}
