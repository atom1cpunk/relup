package install

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// elfFile returns the start of an ELF file: enough to say what it is.
func elfFile(m elf.Machine, typ elf.Type, progs ...elf.ProgType) string {
	var b bytes.Buffer
	h := elf.Header64{Type: uint16(typ), Machine: uint16(m), Version: 1, Phoff: 64, Ehsize: 64, Phentsize: 56, Phnum: uint16(len(progs))}
	copy(h.Ident[:], elf.ELFMAG)
	h.Ident[elf.EI_CLASS], h.Ident[elf.EI_DATA], h.Ident[elf.EI_VERSION] = byte(elf.ELFCLASS64), byte(elf.ELFDATA2LSB), 1
	_ = binary.Write(&b, binary.LittleEndian, h)
	for _, p := range progs {
		_ = binary.Write(&b, binary.LittleEndian, elf.Prog64{Type: uint32(p)})
	}
	return b.String()
}

var (
	program   = elfFile(elf.EM_X86_64, elf.ET_DYN, elf.PT_INTERP)
	static    = elfFile(elf.EM_X86_64, elf.ET_EXEC)
	library   = elfFile(elf.EM_X86_64, elf.ET_DYN)
	armStatic = elfFile(elf.EM_AARCH64, elf.ET_EXEC)
)

func TestKindOf(t *testing.T) {
	appImage := []byte(static)
	copy(appImage[8:], "AI\x02")
	tests := []struct {
		name, data, goarch string
		want               FileKind
		wantErr            error
	}{
		{"a program", program, "amd64", Binary, nil},
		{"a static program", static, "amd64", Binary, nil},
		{"an AppImage", string(appImage), "amd64", AppImage, nil},
		{"a script", "#!/bin/sh\n", "amd64", Script, nil},
		{"arm64's, there", armStatic, "arm64", Binary, nil},
		{"arm64's, here", armStatic, "amd64", NotProgram, ErrOtherProcessor},
		{"x86_64's, on arm64", static, "arm64", NotProgram, ErrOtherProcessor},
		{"a library", library, "amd64", NotProgram, nil},
		{"text", "hello", "amd64", NotProgram, nil},
		{"nothing", "", "amd64", NotProgram, nil},
		{"a program cut short", program[:20], "amd64", NotProgram, nil},
	}
	for _, tt := range tests {
		got, err := KindOf(bytes.NewReader([]byte(tt.data)), tt.goarch)
		if got != tt.want || !errors.Is(err, tt.wantErr) {
			t.Errorf("KindOf(%s, %s) = %v, %v; want %v, %v", tt.name, tt.goarch, got, err, tt.want, tt.wantErr)
		}
	}
}

// TestKindOfPacked checks a position-independent program without section
// headers, as a packer leaves it.
func TestKindOfPacked(t *testing.T) {
	packed := []byte(library)
	packed[24] = 1 // it starts somewhere
	if got, err := KindOf(bytes.NewReader(packed), "amd64"); got != Binary || err != nil {
		t.Errorf("KindOf(a packed program) = %v, %v; want %v", got, err, Binary)
	}
}

func TestLook(t *testing.T) {
	const script = "#!/bin/sh\n"
	tests := []struct {
		name    string
		names   []string
		files   map[string]string // those ending in "*" can be run
		want    Contents
		wantErr error
	}{
		{"one program and its documents (ripgrep)", []string{"ripgrep"}, map[string]string{
			"ripgrep-16.0.0/rg*": program, "ripgrep-16.0.0/complete/_rg": "#compdef rg", "ripgrep-16.0.0/doc/rg.1": "", "ripgrep-16.0.0/COPYING": "",
		}, Contents{Program: "ripgrep-16.0.0/rg", Alone: true}, nil},
		{"a program in its folder, named as the folder is (Zen)", []string{"desktop"}, map[string]string{
			"zen/zen*": program, "zen/zen-bin*": program, "zen/updater*": program, "zen/libxul.so*": library, "zen/omni.ja": "",
		}, Contents{Program: "zen/zen"}, nil},
		{"the name decides", []string{"age"}, map[string]string{"x/age-keygen*": program, "x/age*": program}, Contents{Program: "x/age"}, nil},
		{"the one nearest the top", []string{"app"}, map[string]string{"x/bin/app*": program, "x/app*": script}, Contents{Program: "x/app"}, nil},
		{"several, none with the name", []string{"tools"}, map[string]string{"one*": program, "two*": program}, Contents{Ask: []string{"one", "two"}}, nil},
		{"a zip without modes", []string{"app"}, map[string]string{"app": program, "README.md": ""}, Contents{Program: "app", Alone: true}, nil},
		{"a script not marked to run", []string{"app"}, map[string]string{"app": script}, Contents{}, ErrNoProgram},
		{"a library that can be run", []string{"app"}, map[string]string{"app*": program, "libc.so.6*": program}, Contents{Program: "app"}, nil},
		{"a script by itself", []string{"app"}, map[string]string{"tool.sh*": script, "LICENSE": ""}, Contents{Program: "tool.sh", Alone: true}, nil},
		{"the program's own pictures", []string{"game"}, map[string]string{"game/game*": program, "game/assets/hero.png": ""}, Contents{Program: "game/game"}, nil},
		{"a name that only starts like a document's", []string{"app"}, map[string]string{"app*": program, "newsdata": ""}, Contents{Program: "app"}, nil},
		{"another processor's", []string{"app"}, map[string]string{"app*": armStatic}, Contents{}, ErrOtherProcessor},
		{"no program", []string{"app"}, map[string]string{"README.md": ""}, Contents{}, ErrNoProgram},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, body := range tt.files {
				mode := fs.FileMode(0o644)
				if name[len(name)-1] == '*' {
					name, mode = name[:len(name)-1], 0o755
				}
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), mode); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Look(os.DirFS(dir), tt.names, nil, "amd64")
			if diff := cmp.Diff(tt.want, got); diff != "" || !errors.Is(err, tt.wantErr) {
				t.Errorf("Look() error %v, want %v; result (-want +got):\n%s", err, tt.wantErr, diff)
			}
		})
	}
}

// TestLookVersionedLibrary checks that a library with a version isn't
// taken for a manual page.
func TestLookVersionedLibrary(t *testing.T) {
	for _, lib := range []string{"libssl.so.1.1", "libfoo.so.1", "libQt5Core.so.5"} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "app-1.0", "bin", "app"), program, 0o755)
		write(t, filepath.Join(dir, "app-1.0", "lib", lib), library, 0o755)
		got, err := Look(os.DirFS(dir), []string{"app"}, nil, "amd64")
		if err != nil || got.Program != "app-1.0/bin/app" || got.Alone {
			t.Errorf("Look() with lib/%s = %+v, %v; want bin/app with its folder (Alone false)", lib, got, err)
		}
	}
}

// TestLookFlatArchive checks that an archive without a top folder keeps the
// program's data.
func TestLookFlatArchive(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "game"), program, 0o755)
	write(t, filepath.Join(dir, "assets", "hero.png"), "picture", 0o644)
	write(t, filepath.Join(dir, "data", "levels.txt"), "levels", 0o644)
	got, err := Look(os.DirFS(dir), []string{"game"}, nil, "amd64")
	if err != nil || got.Alone {
		t.Errorf("Look() = %+v, %v; want the folder kept (Alone false)", got, err)
	}
}
