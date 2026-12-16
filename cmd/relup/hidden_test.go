package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// openPTY returns a new pseudo-terminal: the side a terminal window holds
// (typing goes in, echo comes out) and the side a program reads.
func openPTY(t *testing.T) (screen, tty *os.File) {
	t.Helper()
	screen, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { _ = screen.Close() })
	// Through SyscallConn, not Fd, which would make reads block and ignore
	// their deadline.
	rc, err := screen.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	ctlErr := rc.Control(func(fd uintptr) {
		if err = unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0); err == nil { //nolint:gosec // G115: a file descriptor fits in an int
			n, err = unix.IoctlGetInt(int(fd), unix.TIOCGPTN) //nolint:gosec // G115: a file descriptor fits in an int
		}
	})
	if err := errors.Join(ctlErr, err); err != nil {
		t.Fatal(err)
	}
	tty, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tty.Close() })
	return screen, tty
}

// echoOn reports whether the terminal shows what is typed.
func echoOn(t *testing.T, tty *os.File) bool {
	t.Helper()
	tios, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS) //nolint:gosec // G115: a file descriptor fits in an int
	if err != nil {
		t.Fatal(err)
	}
	return tios.Lflag&unix.ECHO != 0
}

// typeHidden waits until the terminal stops showing what's typed, then
// types s: typed earlier, the terminal itself would show it. It runs in its
// own goroutine, so it reports with t.Error.
func typeHidden(t *testing.T, screen, tty *os.File, s string) {
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		tios, err := unix.IoctlGetTermios(int(tty.Fd()), unix.TCGETS) //nolint:gosec // G115: a file descriptor fits in an int
		if err != nil {
			t.Error(err)
			return
		}
		if tios.Lflag&unix.ECHO == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Error("echo never went off")
			return
		}
	}
	if _, err := screen.WriteString(s); err != nil {
		t.Error(err)
	}
}

// TestReadHidden checks the hidden token prompt on a real (pseudo)
// terminal: what's typed is read and never shown, and echo is always back
// on afterwards, even after a stop, including one that came before the
// prompt started (3a, 9a.3).
func TestReadHidden(t *testing.T) {
	screen, tty := openPTY(t)
	if !echoOn(t, tty) {
		t.Fatal("a new terminal has echo off")
	}

	go typeHidden(t, screen, tty, "github_pat_secret\n")
	got, err := readHidden(t.Context(), tty)
	if err != nil || got != "github_pat_secret" {
		t.Errorf("readHidden() = %q, %v; want the line typed", got, err)
	}
	if err := screen.SetReadDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 256)
	n, _ := screen.Read(buf)
	if shown := string(buf[:n]); strings.Contains(shown, "secret") {
		t.Errorf("the terminal showed %q", shown)
	}
	if !echoOn(t, tty) {
		t.Error("echo is off after readHidden()")
	}

	// Stopped before it started.
	stopped, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readHidden(stopped, tty); !errors.Is(err, context.Canceled) {
		t.Errorf("readHidden() with a stopped context = %v, want context.Canceled", err)
	}
	time.Sleep(50 * time.Millisecond)
	if !echoOn(t, tty) {
		t.Error("echo is off after readHidden() stopped before it started")
	}

	// Stopped while waiting: echo off meanwhile, back on afterwards, and it
	// stays on while the abandoned read still waits.
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		_, err := readHidden(ctx, tty)
		done <- err
	}()
	time.Sleep(100 * time.Millisecond)
	if echoOn(t, tty) {
		t.Error("echo is on while readHidden() waits")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("readHidden() stopped while waiting = %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("readHidden() didn't stop")
	}
	time.Sleep(50 * time.Millisecond)
	if !echoOn(t, tty) {
		t.Error("echo is off after readHidden() was stopped while waiting")
	}
	_, _ = screen.WriteString("\n") // lets the abandoned read finish
}

// hiddenChildTTY names the environment variable that makes
// TestReadHiddenChild read from that terminal, as relup's own process.
const hiddenChildTTY = "RELUP_TEST_HIDDEN_TTY"

// TestReadHiddenChild is the child process of TestReadHiddenStopDropsTyped:
// readHidden in a process of its own, stopped by a signal as relup is.
func TestReadHiddenChild(t *testing.T) {
	path := os.Getenv(hiddenChildTTY)
	if path == "" {
		t.Skip("runs only as TestReadHiddenStopDropsTyped's child")
	}
	tty, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	ctx, _ := stopOnSignal(context.Background())
	_, _ = readHidden(ctx, tty)
	os.Exit(stopExitCode(ctx, exitFailure))
}

// TestReadHiddenStopDropsTyped checks that a token half typed when relup
// is stopped by a signal from elsewhere (SIGTERM; Ctrl-C typed at the
// terminal drops it anyway) doesn't stay in the terminal's input for the
// shell to read, show and keep in its history. The reading runs in a child
// process: in this one, the read left waiting would take the input itself.
func TestReadHiddenStopDropsTyped(t *testing.T) {
	if testing.Short() {
		t.Skip("starts a process")
	}
	screen, tty := openPTY(t)
	child := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestReadHiddenChild$")
	child.Env = append(os.Environ(), hiddenChildTTY+"="+tty.Name())
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	typeHidden(t, screen, tty, "github_pat_ab") // no Enter yet
	time.Sleep(100 * time.Millisecond)
	if err := child.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := child.Wait(); !errors.As(err, &exit) || exit.ExitCode() != exitSIGTERM {
		t.Fatalf("the child stopped with SIGTERM = %v, want exit %d", err, exitSIGTERM)
	}
	if !echoOn(t, tty) {
		t.Error("echo is off after a stop")
	}
	// Byte by byte, as a shell's line editor reads: the queue holds what
	// was typed, whole lines or not.
	fd := int(tty.Fd()) //nolint:gosec // G115: a file descriptor fits in an int
	tios, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		t.Fatal(err)
	}
	tios.Lflag &^= unix.ICANON
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, tios); err != nil {
		t.Fatal(err)
	}
	if n, err := unix.IoctlGetInt(fd, unix.TIOCINQ); err != nil || n != 0 {
		t.Errorf("after a stop, %d typed bytes wait to be read (%v); want none", n, err)
	}
}
