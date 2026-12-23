package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atom1cpunk/relup/internal/store"
)

// TestRenameMenu checks that a renamed entry has the new command and icon,
// keeps the rest, and replaces nothing.
func TestRenameMenu(t *testing.T) {
	home := t.TempDir()
	d, err := store.XDGDirs(func(string) string { return "" }, home, "relup")
	if err != nil {
		t.Fatal(err)
	}
	was, now := filepath.Join(d.Bin, "zen"), filepath.Join(d.Bin, "zed")
	before, err := PlaceMenu(d, nil, "relup", "zen", was, Menu{Name: "Zen Browser", MimeTypes: []string{"text/html"}, Icon: []byte("<svg/>"), IconExt: ".svg"}, store.MenuEntry{})
	if err != nil {
		t.Fatal(err)
	}
	after, err := RenameMenu(d, nil, "relup", "zed", was, now, before)
	if err != nil {
		t.Fatal(err)
	}
	text, err := os.ReadFile(after.Path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Name=Zen Browser\n", `Exec="` + now + `" %F` + "\n", "Icon=" + after.Icon + "\n"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("the entry is %q, want %q in it", text, want)
		}
	}
	if icon, _ := os.ReadFile(after.Icon); string(icon) != "<svg/>" {
		t.Errorf("the icon is %q", icon)
	}
	for _, path := range []string{before.Path, before.Icon} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("%s: %v, want it gone", path, err)
		}
	}
	taken := filepath.Join(filepath.Dir(after.Path), "relup-other.desktop")
	if err := os.WriteFile(taken, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := RenameMenu(d, nil, "relup", "other", now, filepath.Join(d.Bin, "other"), after); err == nil || got != after {
		t.Errorf("RenameMenu over another entry = %+v, %v; want it refused", got, err)
	}
	if data, _ := os.ReadFile(taken); string(data) != "mine" {
		t.Errorf("the other entry is %q", data)
	}
}
