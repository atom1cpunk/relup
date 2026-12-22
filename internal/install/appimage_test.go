package install

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestUnpackMenu runs scripts that unpack as an AppImage does: into
// squashfs-root, or into AppDir with squashfs-root a link to it.
func TestUnpackMenu(t *testing.T) {
	const entry = `printf '[Desktop Entry]\nType=Application\nName=Zen Browser\nExec=zen %%u\nIcon=zen\nMimeType=text/html;\n' > `
	want := Menu{Name: "Zen Browser", Icon: []byte("<svg/>"), IconExt: ".svg", MimeTypes: []string{"text/html"}}
	tests := []struct {
		name, script string
		want         Menu
		graphical    bool
	}{
		{"squashfs-root", "mkdir -p squashfs-root\n" + entry + "squashfs-root/zen.desktop\nprintf '<svg/>' > squashfs-root/zen.svg\n", want, true},
		{"AppDir", "mkdir -p AppDir\nln -sfn AppDir squashfs-root\n" + entry + "AppDir/zen.desktop\nprintf '<svg/>' > AppDir/zen.svg\n", want, true},
		{"the entry a link", "mkdir -p squashfs-root/usr/share/applications\nln -sfn usr/share/applications/zen.desktop squashfs-root/zen.desktop\n" +
			`[ "$2" = "usr/share/applications/*.desktop" ] && ` + entry + "squashfs-root/usr/share/applications/zen.desktop\n", Menu{Name: "Zen Browser", MimeTypes: []string{"text/html"}}, true},
		{"the entry in both places (LocalSend)", "mkdir -p squashfs-root/usr/share/applications\n" + entry + "squashfs-root/zen.desktop\n" +
			"cp squashfs-root/zen.desktop squashfs-root/usr/share/applications/zen.desktop\n", Menu{Name: "Zen Browser", MimeTypes: []string{"text/html"}}, true},
		{"only what's asked for", `case "$1 $2" in "--appimage-extract *.desktop") mkdir -p squashfs-root;` + entry + "squashfs-root/zen.desktop;; esac\n",
			Menu{Name: "Zen Browser", MimeTypes: []string{"text/html"}}, true},
		{"for the terminal", "mkdir -p squashfs-root\nprintf '[Desktop Entry]\\nType=Application\\nTerminal=true\\n' > squashfs-root/a.desktop\n", Menu{}, false},
		{"fails", "exit 1\n", Menu{}, true},
		{"a display", `[ -z "$DISPLAY$WAYLAND_DISPLAY" ] && exit; mkdir -p squashfs-root;` + entry + "squashfs-root/zen.desktop\n", Menu{}, true},
	}
	t.Setenv("DISPLAY", ":0")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := write(t, filepath.Join(t.TempDir(), "download.AppImage"), "#!/bin/sh\n"+tt.script, 0o600)
			got, graphical, err := unpackMenu(t.Context(), path, t.TempDir())
			if err != nil || graphical != tt.graphical {
				t.Fatalf("unpackMenu() = %v, %v; want %v", graphical, err, tt.graphical)
			}
			if diff := cmp.Diff(tt.want, got, cmpopts.EquateEmpty()); graphical && diff != "" {
				t.Errorf("unpackMenu() (-want +got):\n%s", diff)
			}
		})
	}
}

func TestUnpackMenuStopped(t *testing.T) {
	stop := errors.New("stopped by interrupt")
	ctx, cancel := context.WithCancelCause(t.Context())
	defer time.AfterFunc(100*time.Millisecond, func() { cancel(stop) }).Stop()
	path := write(t, filepath.Join(t.TempDir(), "download.AppImage"), "#!/bin/sh\nsleep 60\n", 0o600)
	start := time.Now()
	if _, _, err := unpackMenu(ctx, path, t.TempDir()); !errors.Is(err, stop) || time.Since(start) > 10*time.Second {
		t.Errorf("unpackMenu() after a stop = %v in %v, want the stop's cause at once", err, time.Since(start))
	}
}

// TestAppImageMenuType1 checks that an AppImage that would start its program
// isn't run.
func TestAppImageMenuType1(t *testing.T) {
	ran := filepath.Join(t.TempDir(), "ran")
	path := write(t, filepath.Join(t.TempDir(), "download.AppImage"), "#!/bin/sh\n\ntouch "+ran+"\n", 0o600)
	if _, graphical, err := AppImageMenu(t.Context(), path, t.TempDir()); err != nil || !graphical {
		t.Errorf("AppImageMenu() = %v, %v; want graphical", graphical, err)
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("AppImageMenu() ran it")
	}
}
