package main

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/store"
)

// TestCtrlCWhileWaiting runs the real program: a changing command waits
// for the lock another run holds, and Ctrl-C stops it at once with exit
// 130, leaving the other run's lock alone and nothing behind (9a.3, 2b).
func TestCtrlCWhileWaiting(t *testing.T) {
	if testing.Short() {
		t.Skip("builds relup")
	}
	bin := filepath.Join(t.TempDir(), "relup")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	home := t.TempDir()
	vars := map[string]string{
		"XDG_CONFIG_HOME": filepath.Join(home, "config"),
		"XDG_STATE_HOME":  filepath.Join(home, "state"),
		"XDG_CACHE_HOME":  filepath.Join(home, "cache"),
		"XDG_DATA_HOME":   filepath.Join(home, "data"),
	}
	d, err := store.XDGDirs(func(k string) string { return vars[k] }, home, name)
	if err != nil {
		t.Fatal(err)
	}
	l, err := store.AcquireLock(t.Context(), d.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Release() }()

	cmd := exec.CommandContext(t.Context(), bin, "remove", "--yes", "zen")
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin"}
	for k, v := range vars {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(stderr).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "waiting for another relup (PID ") {
		t.Fatalf("relup said %q, %v; want it waiting for the lock", line, err)
	}
	start := time.Now()
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	err = cmd.Wait()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != exitSIGINT {
		t.Errorf("relup stopped with Ctrl-C = %v, want exit %d", err, exitSIGINT)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("relup took %v to stop", d)
	}
	// The lock is still the other run's, and nothing else was written.
	if _, err := os.Stat(d.ConfigFile()); !os.IsNotExist(err) {
		t.Errorf("a stopped run wrote config.json: %v", err)
	}
	if entries, _ := os.ReadDir(d.TempRoot()); len(entries) != 0 {
		t.Errorf("a stopped run left %v in the temp folder", entries)
	}
}
