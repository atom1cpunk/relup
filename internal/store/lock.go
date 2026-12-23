package store

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// A Lock is relup's lock, held by a run while it changes
// anything. It is an flock(2) on the lock file, so the kernel releases it
// when relup exits for any reason: a crash or kill -9 never leaves it held.
type Lock struct {
	// Log is where what the run changes is logged; nil for nowhere.
	Log *Log
	f   *os.File
}

// A BusyError reports that another run held the lock until the wait ended.
type BusyError struct {
	PID int   // the other run's process ID; 0 if it isn't known
	Err error // why the wait ended: the context's cause
}

func (e *BusyError) Error() string {
	if e.PID == 0 {
		return fmt.Sprintf("another run holds the lock: %v", e.Err)
	}
	return fmt.Sprintf("another run (PID %d) holds the lock: %v", e.PID, e.Err)
}

func (e *BusyError) Unwrap() error { return e.Err }

// lockPoll is how often a waiting run tries the lock again.
const lockPoll = 100 * time.Millisecond

// AcquireLock takes the lock at path, creating the file and its folder if
// needed. While another run holds it, AcquireLock calls waiting once with
// that run's process ID (0 if unknown), so the caller can say what it's
// waiting for, and tries again until it gets the lock or ctx ends (Ctrl-C;
// a script's time limit), which returns a *BusyError. It doesn't try once
// ctx has ended. waiting may be nil.
func AcquireLock(ctx context.Context, path string, waiting func(pid int)) (*Lock, error) {
	if ctx.Err() != nil {
		return nil, context.Cause(ctx)
	}
	if err := MkdirPrivate(filepath.Dir(path)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_NOFOLLOW, fileMode) //nolint:gosec // G304: relup's own lock file
	if err != nil {
		return nil, fmt.Errorf("opening the lock: %w", err)
	}
	told := false
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) //nolint:gosec // G115: a file descriptor fits in an int
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			_ = f.Close()
			return nil, fmt.Errorf("taking the lock: %w", err)
		}
		pid := readPID(f)
		if !told && waiting != nil {
			waiting(pid)
			told = true
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, &BusyError{PID: pid, Err: context.Cause(ctx)}
		case <-time.After(lockPoll):
		}
	}
	// The process ID, for the message of a run that waits.
	if err := f.Truncate(0); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("writing the lock: %w", err)
	}
	if _, err := f.WriteAt([]byte(strconv.Itoa(os.Getpid())+"\n"), 0); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("writing the lock: %w", err)
	}
	return &Lock{f: f}, nil
}

// readPID returns the process ID written in the lock file, or 0.
func readPID(f *os.File) int {
	buf := make([]byte, 32)
	n, _ := f.ReadAt(buf, 0) // whatever was read; an error means no ID
	pid, err := strconv.Atoi(strings.TrimSpace(string(buf[:n])))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

// Release releases the lock.
func (l *Lock) Release() error {
	if err := l.f.Close(); err != nil {
		return fmt.Errorf("releasing the lock: %w", err)
	}
	return nil
}
