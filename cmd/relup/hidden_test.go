package main

import (
	"context"
	"errors"
	"fmt"
	"os"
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
