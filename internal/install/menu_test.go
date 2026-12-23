package install

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/atom1cpunk/relup/internal/store"
)

// picture returns a PNG of the given width.
func picture(t *testing.T, width int) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, width, width))); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestLookMenu(t *testing.T) {
	small, large := picture(t, 16), picture(t, 128)
	const entry = "[Desktop Entry]\nType=Application\nName=The App\nName[de]=Die App\nExec=/opt/app/app --new %U\nIcon=the-app\n" +
		"MimeType=text/html;x-scheme-handler/http;bad type;\nCategories=Network;$(x);\nStartupWMClass=app-window\n\n[Desktop Action new]\nName=New\nExec=evil\n"
	tests := []struct {
		name  string
		files map[string]string
		alone bool
		want  Menu
		ok    bool
	}{
		{"its own entry", map[string]string{"app": "", "share/a.desktop": entry, "share/other.desktop": "[Desktop Entry]\nType=Application\nExec=other\n", "share/the-app.png": small, "icons/big.png": large}, true,
			Menu{Name: "The App", Icon: []byte(small), IconExt: ".png", MimeTypes: []string{"text/html", "x-scheme-handler/http"}, Categories: []string{"Network"}, WindowClass: "app-window"}, true},
		{"icons and a folder (Zen)", map[string]string{"app": "", "chrome/icons/default16.png": small, "chrome/icons/default128.png": large}, false,
			Menu{Icon: []byte(large), IconExt: ".png"}, true},
		{"an SVG over a PNG", map[string]string{"app": "", "icons/a.svg": "<svg/>", "icons/b.png": large}, false, Menu{Icon: []byte("<svg/>"), IconExt: ".svg"}, true},
		{"a terminal program", map[string]string{"app": "", "app.desktop": "[Desktop Entry]\nType=Application\nExec=app\nTerminal=true\n"}, true, Menu{}, false},
		{"a program with nothing", map[string]string{"app": "", "README.md": ""}, true, Menu{}, false},
		{"pictures elsewhere don't count", map[string]string{"app": "", "docs/screenshot.png": large}, false, Menu{}, false},
		{"an icon that is no picture", map[string]string{"app": "", "icons/a.png": "text"}, false, Menu{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			folder := fstest.MapFS{}
			for name, body := range tt.files {
				folder[name] = &fstest.MapFile{Data: []byte(body)}
			}
			got, ok, err := LookMenu(folder, "app", tt.alone)
			if err != nil || ok != tt.ok {
				t.Fatalf("LookMenu() = %v, %v; want %v", ok, err, tt.ok)
			}
			if diff := cmp.Diff(tt.want, got, cmpopts.EquateEmpty()); ok && diff != "" {
				t.Errorf("LookMenu() (-want +got):\n%s", diff)
			}
		})
	}
}

func FuzzParseDesktop(f *testing.F) {
	f.Add("[Desktop Entry]\nName=x\n")
	f.Fuzz(func(_ *testing.T, s string) { parseDesktop(s) })
}

func menuDirs(t *testing.T) store.Dirs {
	home := t.TempDir()
	return store.Dirs{Data: filepath.Join(home, "share", "relup"), DataHome: filepath.Join(home, "share")}
}

func TestPlaceMenu(t *testing.T) {
	d := menuDirs(t)
	first, err := PlaceMenu(d, nil, "relup", "zen", `/home/a b/100%/$x`, Menu{Icon: []byte("p"), IconExt: ".png", MimeTypes: []string{"text/html", "x-scheme-handler/http"}, Categories: []string{"Network"}, WindowClass: "zen"}, store.MenuEntry{})
	if err != nil {
		t.Fatal(err)
	}
	want := "[Desktop Entry]\nType=Application\nName=Zen\nExec=\"/home/a b/100%%/\\\\$x\" %U\nIcon=" + first.Icon +
		"\nTerminal=false\nMimeType=text/html;x-scheme-handler/http;\nCategories=Network;\nStartupWMClass=zen\n"
	got, err := os.ReadFile(filepath.Join(d.DataHome, "applications", "relup-zen.desktop"))
	if diff := cmp.Diff(want, string(got)); err != nil || diff != "" {
		t.Errorf("the entry, %v (-want +got):\n%s", err, diff)
	}
	// An update with another kind of icon leaves only that one.
	second, err := PlaceMenu(d, nil, "relup", "zen", "/bin/zen", Menu{Name: "Zen Browser", Icon: []byte("s"), IconExt: ".svg"}, first)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string]string{"zen.svg": "-rw------- s"}, tree(t, filepath.Dir(second.Icon))); diff != "" {
		t.Errorf("icons (-want +got):\n%s", diff)
	}
	// The record lost, the entry still starts the program: it's relup's.
	if _, err := PlaceMenu(d, nil, "relup", "zen", "/bin/zen", Menu{}, store.MenuEntry{}); err != nil {
		t.Errorf("PlaceMenu() over relup's own entry = %v", err)
	}
}

// TestPlaceMenuTaken checks that an entry relup didn't write stays.
func TestPlaceMenuTaken(t *testing.T) {
	d := menuDirs(t)
	path := write(t, filepath.Join(d.DataHome, "applications", "relup-zen.desktop"), "[Desktop Entry]\nExec=mine\n", 0o600)
	if _, err := PlaceMenu(d, nil, "relup", "zen", "/bin/zen", Menu{}, store.MenuEntry{}); !errors.Is(err, ErrMenuTaken) {
		t.Errorf("PlaceMenu() over the user's entry = %v, want ErrMenuTaken", err)
	}
	if got, err := os.ReadFile(path); err != nil || !strings.Contains(string(got), "mine") {
		t.Errorf("the user's entry = %q, %v", got, err)
	}
}

// TestLookMenuHelper checks that a hidden helper's entry isn't taken for the
// program's.
func TestLookMenuHelper(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "foo"), program, 0o755)
	write(t, filepath.Join(dir, "share", "applications", "foo-url-handler.desktop"), "[Desktop Entry]\nType=Application\nName=Foo URL\nExec=foo --open-url %U\nNoDisplay=true\n", 0o644)
	write(t, filepath.Join(dir, "share", "applications", "foo.desktop"), "[Desktop Entry]\nType=Application\nName=Foo\nExec=foo %F\n", 0o644)
	m, ok, err := LookMenu(os.DirFS(dir), "foo", false)
	if err != nil || !ok || m.Name != "Foo" {
		t.Errorf("LookMenu() = %+v, %v, %v; want Foo's own entry", m, ok, err)
	}
}
