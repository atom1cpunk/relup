package store

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// lockHelperEnv names the lock file a helper process holds the lock on.
const lockHelperEnv = "RELUP_TEST_HOLD_LOCK"

// TestLockHelperProcess isn't a test: run as a separate process by the
// tests below, it takes the lock, says so and waits to be killed.
func TestLockHelperProcess(t *testing.T) {
	path := os.Getenv(lockHelperEnv)
	if path == "" {
		t.Skip("a helper process for the lock tests")
	}
	l, err := AcquireLock(context.Background(), path, nil)
	if err != nil {
		os.Exit(1)
	}
	_, _ = os.Stdout.WriteString("locked\n")
	time.Sleep(time.Minute)
	_ = l.Release()
	os.Exit(0)
}

// holdInOtherProcess starts a process that holds the lock at path and
// returns it once it does.
func holdInOtherProcess(t *testing.T, path string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLockHelperProcess$")
	cmd.Env = append(os.Environ(), lockHelperEnv+"="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || line != "locked\n" {
		t.Fatalf("the helper process said %q, %v; want %q", line, err, "locked\n")
	}
	return cmd
}

func TestAcquireLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "relup", "lock")
	l, err := AcquireLock(t.Context(), path, nil)
	if err != nil {
		t.Fatalf("AcquireLock() returned error %v", err)
	}
	if got, want := mode(t, path), os.FileMode(0o600); got != want {
		t.Errorf("the lock file's mode is %v, want %v", got, want)
	}
	if got, want := mode(t, filepath.Dir(path)), os.FileMode(0o700); got != want {
		t.Errorf("the lock's folder has mode %v, want %v", got, want)
	}
	if err := l.Release(); err != nil {
		t.Errorf("Release() returned error %v", err)
	}
	// Free again.
	l, err = AcquireLock(t.Context(), path, func(int) { t.Error("AcquireLock() waited for a released lock") })
	if err != nil {
		t.Fatalf("AcquireLock() after Release() returned error %v", err)
	}
	_ = l.Release()
}

// TestAcquireLockOtherProcess holds the lock in another process: a run
// waits for it, names that process and gives up when its context ends; once
// the other process is killed (a crash), the lock is free.
func TestAcquireLockOtherProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	other := holdInOtherProcess(t, path)

	var waitedFor []int
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	_, err := AcquireLock(ctx, path, func(pid int) { waitedFor = append(waitedFor, pid) })
	var busy *BusyError
	if !errors.As(err, &busy) || busy.PID != other.Process.Pid || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("AcquireLock() while another process holds it = %v, want a BusyError naming PID %d and the deadline", err, other.Process.Pid)
	}
	if len(waitedFor) != 1 || waitedFor[0] != other.Process.Pid {
		t.Errorf("AcquireLock() called waiting with %v, want once with %d", waitedFor, other.Process.Pid)
	}

	// kill -9: the kernel releases the lock.
	if err := other.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = other.Wait()
	ctx, cancel = context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	l, err := AcquireLock(ctx, path, nil)
	if err != nil {
		t.Fatalf("AcquireLock() after the holder was killed returned error %v", err)
	}
	_ = l.Release()
}

// TestAcquireLockWaits checks that a waiting run gets the lock once the
// holder releases it.
func TestAcquireLockWaits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	held, err := AcquireLock(t.Context(), path, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		l, err := AcquireLock(t.Context(), path, func(pid int) {
			if pid != os.Getpid() {
				t.Errorf("AcquireLock() waited for PID %d, want %d", pid, os.Getpid())
			}
			_ = held.Release() // the holder finishes
		})
		if err == nil {
			err = l.Release()
		}
		got <- err
	}()
	select {
	case err := <-got:
		if err != nil {
			t.Errorf("AcquireLock() after the holder released it returned error %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("AcquireLock() never got the released lock")
	}
}

func TestAcquireLockStopped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "lock")
	ctx, cancel := context.WithCancelCause(t.Context())
	stopped := errors.New("stopped")
	cancel(stopped)
	if _, err := AcquireLock(ctx, path, nil); !errors.Is(err, stopped) {
		t.Errorf("AcquireLock() after a stop = %v, want %v", err, stopped)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("AcquireLock() after a stop created the lock file (%v)", err)
	}
}

// TestAcquireLockSymlink checks that a symbolic link in the lock's place is
// refused, not followed.
func TestAcquireLockSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "elsewhere")
	path := filepath.Join(dir, "lock")
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	if _, err := AcquireLock(t.Context(), path, nil); err == nil {
		t.Error("AcquireLock() through a symbolic link succeeded, want an error")
	}
	if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("AcquireLock() through a symbolic link created its target (%v)", err)
	}
}
