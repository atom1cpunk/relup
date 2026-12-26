package install

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

// extractTime is how long an AppImage gets to unpack its menu entry and
// icons: milliseconds, unless it does something else.
const extractTime = 20 * time.Second

// menuFiles are the patterns for what a menu entry needs in an AppImage: its
// format has the entry and an icon at the top, either often a link into the
// folders below usr/share.
var menuFiles = []string{"*.desktop", "usr/share/applications/*.desktop", "*.png", "*.svg", "usr/share/icons/hicolor/*"}

// AppImageMenu finds what a menu entry needs in the AppImage at path, which
// it runs to unpack those files into the empty folder dir. graphical is
// false when its own entry says it's for the terminal. One that can't be
// asked, or has nothing inside, is graphical with an empty Menu.
func AppImageMenu(ctx context.Context, path, dir string) (m Menu, graphical bool, err error) {
	f, err := os.Open(path) //nolint:gosec // G304: the checked download
	if err != nil {
		return Menu{}, false, err
	}
	kind := make([]byte, 1)
	_, err = f.ReadAt(kind, 10)
	_ = f.Close()
	if err != nil {
		return Menu{}, false, err
	}
	// Type 1, the format before 2016, has no option to unpack: it would
	// start the program.
	if kind[0] != 2 {
		return Menu{}, true, nil
	}
	return unpackMenu(ctx, path, dir)
}

// NeedsFUSE reports whether the AppImage f needs the library libfuse.so.2 to
// start. The older of the two programs an AppImage begins with loads it, and
// has its name in its first 200 KB; the newer one has its own copy.
func NeedsFUSE(f io.ReaderAt) (bool, error) {
	start := make([]byte, 256<<10)
	n, err := f.ReadAt(start, 0)
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	return bytes.Contains(start[:n], []byte("libfuse.so.2")), nil
}

func unpackMenu(ctx context.Context, path, dir string) (m Menu, graphical bool, err error) {
	if err := os.Chmod(path, 0o700); err != nil { //nolint:gosec // G302: it's run
		return Menu{}, false, err
	}
	limited, cancel := context.WithTimeout(ctx, extractTime)
	defer cancel()
	for _, pattern := range menuFiles {
		cmd := exec.CommandContext(limited, path, "--appimage-extract", pattern) //nolint:gosec // G204: the checked download the user is installing
		cmd.Dir = dir
		// No display: nothing can open a window.
		cmd.Env = []string{"PATH=/usr/bin:/usr/sbin", "HOME=" + dir, "TMPDIR=" + dir}
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
		cmd.WaitDelay = time.Second
		_ = cmd.Run() // what was unpacked decides
	}
	if ctx.Err() != nil {
		return Menu{}, false, context.Cause(ctx)
	}
	unpacked := os.DirFS(dir)
	files, err := listFiles(unpacked)
	if err != nil {
		return Menu{}, true, nil //nolint:nilerr // the menu entry is plainer without it
	}
	hasEntry := slices.ContainsFunc(files, func(name string) bool { return strings.HasSuffix(name, ".desktop") })
	m, graphical, err = LookMenu(unpacked, "", false)
	if err != nil || !hasEntry {
		return m, true, nil //nolint:nilerr // the menu entry is plainer without it
	}
	return m, graphical, nil
}
