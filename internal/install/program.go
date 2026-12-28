package install

import (
	"debug/elf"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// A FileKind is what a file is, by its content.
type FileKind int

// The kinds.
const (
	NotProgram FileKind = iota
	Script              // starts with "#!"
	Binary              // a program for this processor
	AppImage            // a program for this processor that is an AppImage
)

// ErrOtherProcessor reports a program built for another processor.
var ErrOtherProcessor = errors.New("the program is for another processor")

// machine returns the processor in goarch's programs; false for one relup
// doesn't build for.
func machine(goarch string) (elf.Machine, bool) {
	switch goarch {
	case "amd64":
		return elf.EM_X86_64, true
	case "arm64":
		return elf.EM_AARCH64, true
	}
	return elf.EM_NONE, false
}

// KindOf returns what the file f is, for the processor goarch
// (runtime.GOARCH). A program for another processor is ErrOtherProcessor.
func KindOf(f io.ReaderAt, goarch string) (FileKind, error) {
	head := make([]byte, 11)
	n, err := f.ReadAt(head, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return NotProgram, err
	}
	head = head[:n]
	if strings.HasPrefix(string(head), "#!") {
		return Script, nil
	}
	if !strings.HasPrefix(string(head), elf.ELFMAG) {
		return NotProgram, nil
	}
	e, err := elf.NewFile(f)
	if err != nil {
		return NotProgram, nil // cut short, or damaged: it can't run
	}
	if !runs(e) {
		return NotProgram, nil
	}
	if m, ok := machine(goarch); !ok || e.Machine != m {
		return NotProgram, ErrOtherProcessor
	}
	// The AppImage format marks its files with "AI" and its type here.
	if n == 11 && head[8] == 'A' && head[9] == 'I' {
		return AppImage, nil
	}
	return Binary, nil
}

// runs reports whether an ELF file is a program rather than a library:
// both can be of type ET_DYN, but only a program names its loader or, when
// it's static, is marked as position-independent.
func runs(e *elf.File) bool {
	if e.Type == elf.ET_EXEC {
		return true
	}
	if e.Type != elf.ET_DYN {
		return false
	}
	for _, p := range e.Progs {
		if p.Type == elf.PT_INTERP {
			return true
		}
	}
	if len(e.Sections) == 0 { // a packed program (UPX): nothing else is left to go by
		return e.Entry != 0
	}
	flags, err := e.DynValue(elf.DT_FLAGS_1)
	return err == nil && len(flags) == 1 && flags[0]&uint64(elf.DF_1_PIE) != 0
}

// Contents is what an unpacked archive holds, as installing sees it.
type Contents struct {
	// Program is the program to install, a slash-separated path in the
	// folder; "" when it's unclear, and Ask has the programs to ask about.
	Program string
	Ask     []string
	// Alone: the program works by itself. Everything else in the archive is
	// documentation and the like. Only known when Program is.
	Alone bool
}

// ErrNoProgram reports an archive with no program for this system in it.
var ErrNoProgram = errors.New("the archive has no program in it")

// Look finds the program in an unpacked archive. names are the names the
// program may have, best first (what the user calls it, the repository's
// name); the archive's top folder is one too. A program with one of them is
// taken, the one nearest the top; otherwise the only program there is. When
// the user chose the program before, chosen reports whether a path is that
// one's: only it is taken then, and without it even a single program is one to
// Ask about. chosen is nil otherwise.
func Look(folder fs.FS, names []string, chosen func(name string) bool, goarch string) (Contents, error) {
	files, err := listFiles(folder)
	if err != nil {
		return Contents{}, err
	}
	var programs, binaries []string // binaries: the programs that aren't scripts
	var other error
	for _, name := range files {
		if isLibrary(name) {
			continue // some libraries can be run too, to print their version
		}
		kind, err := kindIn(folder, name, goarch)
		switch {
		case errors.Is(err, ErrOtherProcessor):
			other = err
		case err != nil:
			return Contents{}, err
		case kind == Script:
			programs = append(programs, name)
		case kind != NotProgram:
			programs = append(programs, name)
			binaries = append(binaries, name)
		}
	}
	if len(programs) == 0 {
		if other != nil {
			return Contents{}, other
		}
		return Contents{}, ErrNoProgram
	}
	var program string
	if chosen == nil {
		program = named(programs, append(slices.Clone(names), topFolder(files)))
	} else if i := slices.IndexFunc(programs, chosen); i >= 0 {
		program = programs[i]
	}
	if program == "" {
		if len(binaries) > 0 {
			programs = binaries
		}
		if len(programs) > 1 || chosen != nil {
			return Contents{Ask: programs}, nil
		}
		program = programs[0]
	}
	return Contents{Program: program, Alone: alone(files, program)}, nil
}

// listFiles returns the files in folder, those nearest the top first.
// Links aren't among them: what they lead to is.
func listFiles(folder fs.FS) ([]string, error) {
	var files []string
	err := fs.WalkDir(folder, ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			files = append(files, name)
		}
		return err
	})
	slices.SortStableFunc(files, func(a, b string) int { return strings.Count(a, "/") - strings.Count(b, "/") })
	return files, err
}

// kindIn returns the kind of a file in an unpacked archive. A script counts
// only when the archive marks it as one to run; a program for this
// processor always does, since zip files made on Windows carry no such mark.
func kindIn(folder fs.FS, name, goarch string) (FileKind, error) {
	f, err := folder.Open(name)
	if err != nil {
		return NotProgram, err
	}
	defer func() { _ = f.Close() }()
	r, ok := f.(io.ReaderAt)
	if !ok {
		return NotProgram, fmt.Errorf("reading %s: not a file on disk", name)
	}
	kind, err := KindOf(r, goarch)
	if kind != Script || err != nil {
		return kind, err
	}
	info, err := f.Stat()
	if err != nil || info.Mode()&0o111 == 0 {
		return NotProgram, err
	}
	return Script, nil
}

// topFolder returns the folder all files are in, "" when there's none.
func topFolder(files []string) string {
	top := ""
	for i, name := range files {
		first, _, inFolder := strings.Cut(name, "/")
		if !inFolder || (i > 0 && first != top) {
			return ""
		}
		top = first
	}
	return top
}

// named returns the first of the programs that has one of the names, the
// best name first.
func named(programs, names []string) string {
	for _, n := range names {
		for _, p := range programs {
			base := path.Base(p)
			if n != "" && (strings.EqualFold(base, n) || strings.EqualFold(strings.TrimSuffix(base, ".sh"), n)) {
				return p
			}
		}
	}
	return ""
}

// Alone reports whether program works without the unpacked archive's other
// files: they're all of a kind no program needs to run. Anything unknown
// means it needs its folder, which always works.
func Alone(folder fs.FS, program string) (bool, error) {
	files, err := listFiles(folder)
	return alone(files, program), err
}

func alone(files []string, program string) bool {
	depth := 0 // of the archive's top: inside its top folder, if it has one
	if topFolder(files) != "" {
		depth = 1
	}
	for _, name := range files {
		if name != program && !isExtra(name, depth) {
			return false
		}
	}
	return true
}

// isLibrary reports whether a file is a shared library, by its name.
func isLibrary(name string) bool {
	base := path.Base(name)
	return strings.HasSuffix(base, ".so") || strings.Contains(base, ".so.")
}

// isExtra reports whether a file is documentation, a licence, a shell
// completion, a menu entry or its icon. Pictures, pages and texts count only
// at the archive's top, depth folders down: elsewhere they may be the
// program's own data.
func isExtra(name string, depth int) bool {
	if isLibrary(name) { // "libssl.so.1.1" isn't a manual page
		return false
	}
	lower := strings.ToLower(name)
	dirs := strings.Split(path.Dir(lower), "/")
	for _, d := range dirs {
		switch d {
		case "doc", "docs", "man", "man1", "complete", "completion", "completions", "autocomplete", "licenses", "contrib", "examples":
			return true
		}
	}
	base := path.Base(lower)
	for _, p := range []string{"license", "licence", "copying", "copyright", "unlicense", "readme", "changelog", "changes", "authors", "contributors", "notice", "news", "install", "version"} {
		if rest, ok := strings.CutPrefix(base, p); ok && (rest == "" || strings.ContainsRune(".-_", rune(rest[0]))) {
			return true
		}
	}
	switch path.Ext(strings.TrimSuffix(base, ".gz")) {
	case ".md", ".rst", ".adoc", ".1", ".5", ".7", ".8",
		".bash", ".zsh", ".fish", ".ps1", ".nu", ".elv",
		".desktop", ".sha256", ".sig", ".asc":
		return true
	case ".txt", ".html", ".pdf", ".png", ".svg", ".ico":
		return strings.Count(name, "/") <= depth
	}
	return false
}
