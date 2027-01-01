package core

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/atom1cpunk/relup/internal/system"
)

// Kind is a kind of release file, in the order relup prefers them:
// the system's own package, then a single file.
type Kind int

// The kinds.
const (
	NoKind  Kind = iota // not a program for this system
	Package             // the system's own package format
	Plain               // a single program
	AppImage
	Archive
	Packed // a single program, compressed; only when there's nothing else
)

func (k Kind) String() string {
	switch k {
	case Package:
		return "package"
	case Plain:
		return "program"
	case AppImage:
		return "AppImage"
	case Archive:
		return "archive"
	case Packed:
		return "compressed program"
	}
	return "none"
}

// KindOfFile returns the kind a release file's name says it is.
func KindOfFile(name string) Kind {
	kind, _, _ := kindOf(strings.ToLower(name))
	return kind
}

// A Target is the system files are chosen for.
type Target struct {
	Format system.Format
	GoArch string // runtime.GOARCH
	OS     system.OSRelease
}

// FileOptions are a program's own choices.
type FileOptions struct {
	SingleFile bool // a single file even when the release has a package
	Only       Kind // when set, files of this kind only
}

// A FileChoice is the file chosen from a release: one File, or, when it's
// truly unclear, the files to Ask about. Neither means no file for
// this system.
type FileChoice struct {
	File string
	Ask  []string
	Kind Kind
	// Renamed: none is named like the program's file so far, so the user is
	// asked about the files in Ask, even a single one.
	Renamed bool
}

// Found reports whether the release has a file for this system, chosen or
// to ask about.
func (c FileChoice) Found() bool { return c.File != "" || len(c.Ask) > 0 }

// ChooseFile chooses the file to install from a release's file names:
// never a program for another system, a checksum, a signature, sources
// or debug symbols; only this processor's files, or files naming none; the
// system's package first, then a single program, an AppImage, an archive, a
// compressed program; a file tagged for this system's release over the rest; never one tagged
// for another distribution. Builds that differ only by a build number after
// the version, by gnu against musl, or by the archive's ending, aren't
// unclear: the highest build, musl (static, needs no libraries; but gnu for a
// package, since Debian counts musl as another processor) and .tar.gz are
// taken. version is the release's version, which file names carry in many
// spellings.
func ChooseFile(names []string, version string, t Target, o FileOptions) FileChoice {
	for _, kind := range kindsFor(t, o) {
		if cands := usable(names, kind, t); len(cands) > 0 {
			return pick(cands, kind, version)
		}
	}
	return FileChoice{}
}

// FilesFor returns every file of a release that relup can install on this
// system, for the user to choose from: ChooseFile's candidates of all kinds.
func FilesFor(names []string, t Target) []string {
	var files []string
	for _, kind := range kindsFor(t, FileOptions{}) {
		files = append(files, fileNames(usable(names, kind, t))...)
	}
	return files
}

// kindsFor returns the kinds of file for this system, the preferred first.
func kindsFor(t Target, o FileOptions) []Kind {
	if o.Only != NoKind {
		return []Kind{o.Only}
	}
	kinds := []Kind{Plain, AppImage, Archive, Packed}
	if !o.SingleFile && t.Format != system.None {
		kinds = slices.Insert(kinds, 0, Package)
	}
	return kinds
}

// usable returns the files of one kind that suit this system.
func usable(names []string, kind Kind, t Target) []fileFacts {
	linuxNamed := false
	var files []fileFacts
	for _, name := range names {
		f := classify(name, t)
		if f.linux {
			linuxNamed = true
		}
		files = append(files, f)
	}
	return slices.DeleteFunc(files, func(f fileFacts) bool {
		if f.kind != kind || f.otherArch || f.distro == tagOther {
			return true
		}
		if kind == Package && f.format != t.Format {
			return true
		}
		// An archive or program naming no system counts only when no
		// file in the release names Linux; a zip only when it does
		// (they are mostly for Windows). A compressed file may be
		// anything, such as a manual: it must name Linux.
		if kind == Packed {
			return !f.linux
		}
		return (kind == Plain || kind == Archive) && !f.linux && (linuxNamed || f.zip)
	})
}

// pick chooses among one kind's files.
func pick(cands []fileFacts, kind Kind, version string) FileChoice {
	// A file tagged for this system's release wins; otherwise untagged
	// files; files only for another release of this distribution: ask.
	switch {
	case slices.ContainsFunc(cands, func(f fileFacts) bool { return f.distro == tagThis }):
		cands = slices.DeleteFunc(cands, func(f fileFacts) bool { return f.distro != tagThis })
	case slices.ContainsFunc(cands, func(f fileFacts) bool { return f.distro == tagNone }):
		cands = slices.DeleteFunc(cands, func(f fileFacts) bool { return f.distro != tagNone })
	default:
		return FileChoice{Ask: fileNames(cands), Kind: kind}
	}
	// Files naming this processor over files naming none.
	if slices.ContainsFunc(cands, func(f fileFacts) bool { return f.thisArch }) {
		cands = slices.DeleteFunc(cands, func(f fileFacts) bool { return !f.thisArch })
	}
	cands = oneArchive(cands)
	if len(cands) > 1 {
		cands = sameBuild(cands, version)
	}
	if len(cands) == 1 {
		return FileChoice{File: cands[0].name, Kind: kind}
	}
	return FileChoice{Ask: fileNames(cands), Kind: kind}
}

// oneArchive leaves one of the archives, or compressed programs, that differ
// only by their ending (eza's .tar.gz and .zip): the one whose ending comes
// first in archiveEndings or packedEndings.
func oneArchive(cands []fileFacts) []fileFacts {
	rank := func(f fileFacts) (stem string, place int) {
		lower := strings.ToLower(f.name)
		kind, _, ending := kindOf(lower)
		endings := archiveEndings
		switch kind {
		case Archive:
		case Packed:
			endings = packedEndings
		default:
			return lower, 0
		}
		return strings.TrimSuffix(lower, ending), slices.Index(endings, ending)
	}
	return slices.DeleteFunc(slices.Clone(cands), func(f fileFacts) bool {
		stem, place := rank(f)
		return slices.ContainsFunc(cands, func(g fileFacts) bool {
			s, p := rank(g)
			return s == stem && p < place
		})
	})
}

// sameBuild settles files that are one build in different forms: the
// highest build number after the version, and musl over gnu, or gnu over musl
// for packages. Anything else is left to ask.
func sameBuild(cands []fileFacts, version string) []fileFacts {
	type form struct {
		key   string
		build int
		musl  bool
	}
	forms := make([]form, len(cands))
	for i, f := range cands {
		key, build := withoutVersion(strings.ToLower(f.name), version)
		var rest []string
		musl := false
		for _, tok := range tokens(key) {
			switch {
			case tok == "musl" || tok == "static":
				musl = true
			case tok == "gnu" || tok == "glibc" || tok == "linux" || archOf(tok) != "":
			default:
				rest = append(rest, tok)
			}
		}
		forms[i] = form{strings.Join(rest, " "), build, musl}
	}
	for _, f := range forms[1:] {
		if f.key != forms[0].key {
			return cands
		}
	}
	best := 0
	for i, f := range forms {
		b := forms[best]
		if f.musl != b.musl {
			if f.musl != (cands[i].kind == Package) {
				best = i
			}
			continue
		}
		if f.build > b.build {
			best = i
		}
	}
	for i, f := range forms {
		if i != best && f.musl == forms[best].musl && f.build == forms[best].build {
			return cands // two files the same in every way relup reads: ask
		}
	}
	return cands[best : best+1]
}

func fileNames(fs []fileFacts) []string {
	var out []string
	for _, f := range fs {
		out = append(out, f.name)
	}
	slices.Sort(out)
	return out
}

// fileFacts are what a file's name says.
type fileFacts struct {
	name      string
	kind      Kind
	format    system.Format // for packages
	zip       bool
	linux     bool // names Linux (or a Linux C library)
	thisArch  bool // names this processor
	otherArch bool // names only other processors
	distro    tagMatch
}

// classify reads a file name.
func classify(name string, t Target) fileFacts {
	f := fileFacts{name: name}
	lower := strings.ToLower(name)
	f.kind, f.format, _ = kindOf(lower)
	f.zip = strings.HasSuffix(lower, ".zip")
	toks := tokens(lower)
	for _, tok := range toks {
		switch {
		case notLinux(tok) || notProgram(tok):
			f.kind = NoKind
		case tok == "linux" || tok == "gnu" || tok == "musl" || tok == "glibc" || strings.HasPrefix(tok, "linux"):
			f.linux = true
		}
		switch arch := archOf(tok); arch {
		case "":
		case t.GoArch:
			f.thisArch = true
		default:
			f.otherArch = true
		}
	}
	if f.thisArch {
		f.otherArch = false
	}
	f.distro = matchDistro(toks, t.OS)
	return f
}

// archiveEndings are the endings of the archives relup unpacks, the preferred
// first.
var archiveEndings = []string{".tar.gz", ".tgz", ".tar.xz", ".txz", ".tar.bz2", ".tbz2", ".tar.zst", ".tzst", ".tar", ".zip"}

// packedEndings are the endings of the compressed programs relup unpacks, the
// preferred first.
var packedEndings = []string{".gz", ".bz2"}

// kindOf reads the kind from a lower-case name's ending, and returns the
// ending the tools need to read the file (".AppImage" as the AppImage tools
// write it; "" for a plain program), which LocalName keeps.
func kindOf(lower string) (kind Kind, format system.Format, ending string) {
	switch {
	case strings.HasSuffix(lower, ".src.rpm"):
		return NoKind, system.None, ""
	case strings.HasSuffix(lower, ".rpm"):
		return Package, system.RPM, ".rpm"
	case strings.HasSuffix(lower, ".deb"):
		return Package, system.Deb, ".deb"
	case strings.HasSuffix(lower, ".pkg.tar.zst"):
		return Package, system.Pacman, ".pkg.tar.zst"
	case strings.HasSuffix(lower, ".pkg.tar.xz"):
		return Package, system.Pacman, ".pkg.tar.xz"
	case strings.HasSuffix(lower, ".appimage"):
		return AppImage, system.None, ".AppImage"
	}
	for _, ext := range archiveEndings {
		if strings.HasSuffix(lower, ext) {
			return Archive, system.None, ext
		}
	}
	for _, ext := range packedEndings {
		if packed, ok := strings.CutSuffix(lower, ext); ok {
			if kind, _, _ := kindOf(packed); kind == Plain {
				return Packed, system.None, ext
			}
			return NoKind, system.None, ""
		}
	}
	// A plain program has no extension, or ".bin"; any other extension
	// (".exe", ".sha256", ".asc", ".json", ".zsync", ".mar" …) is no
	// program here. Version numbers and processors after a dot aren't
	// extensions.
	i := strings.LastIndexByte(lower, '.')
	if i < 0 {
		return Plain, system.None, ""
	}
	ext := lower[i+1:]
	if ext == "bin" || archOf(ext) != "" || !extPattern.MatchString(ext) {
		return Plain, system.None, ""
	}
	return NoKind, system.None, ""
}

// extPattern matches a file extension: letters and digits, a letter
// among them.
var extPattern = regexp.MustCompile(`^[a-z0-9]*[a-z][a-z0-9]*$`)

// tokens splits a lowercased name into words: at every character but
// letters, digits and dots, and at dots not between two digits (so
// "2.8.0" and "ubuntu24.04" stay whole). "x86_64", "x86-64", "arm-64" and
// "64-bit" are joined back; "linuxarm64" is split into "linux" and "arm64".
func tokens(lower string) []string {
	var out []string
	for _, part := range strings.FieldsFunc(lower, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.'
	}) {
		start := 0
		for i := 0; i < len(part); i++ {
			if part[i] != '.' {
				continue
			}
			if i > 0 && i+1 < len(part) && isDigit(part[i-1]) && isDigit(part[i+1]) {
				continue
			}
			if i > start {
				out = append(out, part[start:i])
			}
			start = i + 1
		}
		if start < len(part) {
			out = append(out, part[start:])
		}
	}
	out = splitGlued(out)
	var joined []string
	for i := 0; i < len(out); i++ {
		if i+1 < len(out) {
			switch out[i] + " " + out[i+1] {
			case "x86 64", "arm 64", "64 bit":
				joined = append(joined, out[i]+out[i+1])
				i++
				continue
			}
		}
		joined = append(joined, out[i])
	}
	return joined
}

// splitGlued splits a system's name from the processor written onto it:
// "linuxarm64" is "linux" and "arm64".
func splitGlued(toks []string) []string {
	var out []string
	for _, tok := range toks {
		for i := 1; i < len(tok); i++ {
			if (tok[:i] == "linux" || notLinux(tok[:i])) && archOf(tok[i:]) != "" {
				out = append(out, tok[:i])
				tok = tok[i:]
				break
			}
		}
		out = append(out, tok)
	}
	return out
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// archOf returns the Go name of the processor a word names, "other" for one
// relup doesn't build for, or "".
func archOf(tok string) string {
	switch tok {
	case "x8664", "amd64", "x64", "64bit", "linux64":
		return "amd64"
	case "arm64", "aarch64", "armv8", "arm64v8":
		return "arm64"
	case "x86", "386", "32bit", "ia32", "linux32", "universal":
		return "other"
	}
	for _, prefix := range []string{"i386", "i486", "i586", "i686", "arm", "mips", "ppc", "powerpc", "riscv", "s390", "loong", "sparc"} {
		if strings.HasPrefix(tok, prefix) {
			return "other"
		}
	}
	return ""
}

// notLinux reports whether a word names another system.
func notLinux(tok string) bool {
	switch tok {
	case "windows", "win", "win32", "win64", "msvc", "mingw", "mingw32", "mingw64", "macos", "mac", "osx", "darwin", "apple",
		"freebsd", "openbsd", "netbsd", "dragonfly", "solaris", "illumos", "sunos", "android", "ios", "haiku", "aix", "wasm", "wasi":
		return true
	}
	return false
}

// notProgram reports whether a word marks a file that isn't a program:
// sources, debug symbols, checksums and other release metadata.
func notProgram(tok string) bool {
	switch tok {
	case "src", "source", "sources", "debug", "dbg", "dbgsym", "debuginfo", "debugsource", "symbols", "pdb",
		"sha1", "sha256", "sha512", "md5", "sha256sum", "sha256sums", "sha512sum", "sha512sums", "checksum", "checksums",
		"sums", "hashes", "sbom", "spdx", "provenance", "intoto", "license", "readme", "changelog":
		return true
	}
	return false
}

// tagMatch is how a file's distribution tag fits the system.
type tagMatch int

const (
	tagNone         tagMatch = iota // no tag
	tagThis                         // this distribution and release
	tagOtherRelease                 // another release of this distribution: ask
	tagOther                        // another distribution: never
)

// A distroTag is a distribution named in a file name.
type distroTag struct {
	distro   string // fedora, debian, ubuntu, linuxmint, arch, other
	release  string // "45", "13", "24.04"
	codename string
}

var (
	fedoraTag = regexp.MustCompile(`^(?:fc|fedora)([0-9]+)$`)
	debianTag = regexp.MustCompile(`^(?:debian|deb)([0-9]+)(?:u[0-9]+)?$`)
	ubuntuTag = regexp.MustCompile(`^ubuntu([0-9]+\.[0-9]+)$`)
	otherTag  = regexp.MustCompile(`^(?:el|rhel|centos|rocky|alma|almalinux|ol|amzn|kali|raspbian|suse|opensuse|sles|sle|leap|tumbleweed|mga|mageia|alpine|openeuler|manjaro|void|gentoo|nixos|slackware|solus)[0-9.]*$`)
)

// readTag reads a distribution tag from one word.
func readTag(tok string, o system.OSRelease) (distroTag, bool) {
	if m := fedoraTag.FindStringSubmatch(tok); m != nil {
		return distroTag{distro: "fedora", release: m[1]}, true
	}
	if m := debianTag.FindStringSubmatch(tok); m != nil {
		return distroTag{distro: "debian", release: m[1]}, true
	}
	if m := ubuntuTag.FindStringSubmatch(tok); m != nil {
		return distroTag{distro: "ubuntu", release: m[1]}, true
	}
	switch tok {
	case "fedora", "debian", "ubuntu", "arch", "archlinux":
		return distroTag{distro: strings.TrimSuffix(tok, "linux")}, true
	case "buster", "bullseye", "bookworm", "trixie", "forky", "duke":
		return distroTag{distro: "debian", codename: tok}, true
	case "bionic", "focal", "jammy", "kinetic", "lunar", "mantic", "noble", "oracular", "plucky", "questing", "resolute", "stonking":
		return distroTag{distro: "ubuntu", codename: tok}, true
	}
	// Both in one word: "debiantrixie".
	for _, distro := range []string{"debian", "ubuntu"} {
		if codename, ok := strings.CutPrefix(tok, distro); ok {
			if tag, ok := readTag(codename, o); ok && tag.distro == distro && tag.codename != "" {
				return tag, true
			}
		}
	}
	// This system's own codenames, in case relup doesn't know them yet.
	switch tok {
	case o.UbuntuCodename:
		return distroTag{distro: "ubuntu", codename: tok}, true
	case o.DebianCodename:
		return distroTag{distro: "debian", codename: tok}, true
	case o.Codename:
		return distroTag{distro: family(o), codename: tok}, true
	}
	if otherTag.MatchString(tok) {
		return distroTag{distro: "other"}, true
	}
	return distroTag{}, false
}

// family returns the distribution whose packages the system takes: its
// own ID, or the first one it is like that relup knows.
func family(o system.OSRelease) string {
	for _, id := range slices.Concat([]string{o.ID}, o.IDLike) {
		switch id {
		case "fedora", "debian", "ubuntu", "linuxmint", "arch":
			return id
		}
	}
	return ""
}

// matchDistro returns how a name's distribution tags fit the system: one
// for another distribution rules the file out.
func matchDistro(toks []string, o system.OSRelease) tagMatch {
	match := tagNone
	for _, tok := range toks {
		if tok == "" || tok[0] < 'a' || tok[0] > 'z' {
			continue
		}
		tag, ok := readTag(tok, o)
		if !ok {
			continue
		}
		m := fit(tag, o)
		if m > match {
			match = m
		}
	}
	return match
}

// fit returns how one tag fits the system.
func fit(tag distroTag, o system.OSRelease) tagMatch {
	fam := family(o)
	if fam == "linuxmint" {
		// Mint takes Ubuntu's packages (its os-release names only the
		// codename), LMDE Debian's.
		switch {
		case tag.distro == "linuxmint":
			return tagNone
		case tag.distro == "ubuntu" && o.UbuntuCodename != "":
			return releaseFit(tag, "", o.UbuntuCodename)
		case tag.distro == "debian" && o.DebianCodename != "":
			return releaseFit(tag, "", o.DebianCodename)
		}
		return tagOther
	}
	if tag.distro != fam {
		return tagOther
	}
	codename := o.Codename
	if fam == "ubuntu" && o.UbuntuCodename != "" {
		codename = o.UbuntuCodename
	}
	return releaseFit(tag, o.VersionID, codename)
}

// releaseFit returns how a tag of this distribution fits its release.
func releaseFit(tag distroTag, release, codename string) tagMatch {
	switch {
	case tag.release == "" && tag.codename == "":
		return tagNone // the distribution only: like no tag
	case tag.release != "" && tag.release == release, tag.codename != "" && tag.codename == codename:
		return tagThis
	}
	return tagOtherRelease
}

// withoutVersion returns lower with the version (in any of its spellings)
// and a build number right after it replaced by "{v}", and that build
// number (0 for none).
func withoutVersion(lower, version string) (string, int) {
	for _, v := range versionSpellings(strings.ToLower(version)) {
		i := strings.Index(lower, v)
		if i < 0 {
			continue
		}
		rest := lower[i+len(v):]
		build := 0
		if m := buildPattern.FindStringSubmatch(rest); m != nil {
			build, _ = strconv.Atoi(m[1])
			rest = rest[len(m[1])+1:]
		}
		return lower[:i] + "{v}" + rest, build
	}
	return lower, 0
}

// buildPattern matches a build number after a version: "-1" in
// "KeePassXC-2.8.0-1-x86_64.AppImage" (0.4.0's fix).
var buildPattern = regexp.MustCompile(`^[-_]([0-9]{1,4})(?:[^0-9.]|\.[^0-9]|$)`)

// versionSpellings returns the ways a version is written in file names:
// as tagged, and with its dashes as underscores or dots (rpm and deb don't
// allow dashes in versions).
func versionSpellings(v string) []string {
	if v == "" || !utf8.ValidString(v) {
		return nil
	}
	out := []string{v}
	for _, alt := range []string{strings.ReplaceAll(v, "-", "_"), strings.ReplaceAll(v, "-", ".")} {
		if !slices.Contains(out, alt) {
			out = append(out, alt)
		}
	}
	return out
}
