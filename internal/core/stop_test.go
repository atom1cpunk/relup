package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/store"
)

// fakeRun is a changing run as phase 1's pieces put it together: it takes
// the lock, makes the run's temp folder, and for each program downloads into
// the temp folder (a wait: it stops at once) and installs it in a change
// step (the file put in place, then its record). atPoint is called at each
// point where a stop can come.
func fakeRun(ctx context.Context, dirs store.Dirs, programs int, atPoint func()) (err error) {
	lock, err := store.AcquireLock(ctx, dirs.LockFile(), nil)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Release()) }()
	tmp, removeTmp, err := lock.NewTempDir(dirs.TempRoot())
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, removeTmp()) }()
	bin := filepath.Join(dirs.DataHome, "bin")
	if err := store.MkdirPrivate(bin); err != nil {
		return err
	}

	for i := range programs {
		atPoint()
		download := filepath.Join(tmp, fmt.Sprint("download-", i))
		if err := os.WriteFile(download, []byte("program"), 0o600); err != nil {
			return err
		}
		atPoint()
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		err := ChangeStep(ctx, nil, func(context.Context) error {
			if err := os.Rename(download, filepath.Join(bin, fmt.Sprint("program-", i))); err != nil {
				return err
			}
			atPoint()
			return store.WriteFile(filepath.Join(dirs.State, fmt.Sprint("record-", i)), []byte("installed"))
		})
		if err != nil {
			return err
		}
	}
	atPoint()
	return context.Cause(ctx)
}

// TestStoppedRunLeavesNothingBehind stops fakeRun at every point and checks
// phase 1's promise (GO-PLAN.md §9): nothing left behind (the temp folder
// gone, the lock free) and nothing half-done (every program put in place
// has its record).
func TestStoppedRunLeavesNothingBehind(t *testing.T) {
	const programs = 3
	const points = programs*3 + 1
	for stopAt := 0; stopAt <= points; stopAt++ {
		t.Run(fmt.Sprint("stop at ", stopAt), func(t *testing.T) {
			home := t.TempDir()
			dirs, err := store.XDGDirs(func(string) string { return "" }, home, "relup")
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			point := 0
			err = fakeRun(ctx, dirs, programs, func() {
				if point == stopAt {
					cancel(errStopped)
				}
				point++
			})
			if stopAt < points && !errors.Is(err, errStopped) {
				t.Errorf("stopped at %d: the run returned %v, want %v", stopAt, err, errStopped)
			}
			if stopAt == points && err != nil {
				t.Errorf("never stopped: the run returned %v, want nil", err)
			}

			// Nothing left behind: the temp folder is empty...
			if left := names(t, dirs.TempRoot()); len(left) != 0 {
				t.Errorf("stopped at %d: the temp folder holds %q", stopAt, left)
			}
			// ...and the lock is free at once.
			ctx2, cancel2 := context.WithTimeout(t.Context(), time.Second)
			defer cancel2()
			lock, err := store.AcquireLock(ctx2, dirs.LockFile(), func(int) { t.Errorf("stopped at %d: the lock is still held", stopAt) })
			if err != nil {
				t.Fatalf("stopped at %d: taking the lock afterwards: %v", stopAt, err)
			}
			_ = lock.Release()

			// Nothing half-done: every program in place has its record.
			installed := names(t, filepath.Join(dirs.DataHome, "bin"))
			for _, p := range installed {
				var i int
				if _, err := fmt.Sscanf(p, "program-%d", &i); err != nil {
					t.Fatalf("an unexpected file %q", p)
				}
				if !slices.Contains(names(t, dirs.State), fmt.Sprint("record-", i)) {
					t.Errorf("stopped at %d: %s is in place without its record", stopAt, p)
				}
			}
			if stopAt == points && len(installed) != programs {
				t.Errorf("never stopped: %d programs in place, want %d", len(installed), programs)
			}
		})
	}
}

// names returns the names in dir; none if it doesn't exist.
func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}
