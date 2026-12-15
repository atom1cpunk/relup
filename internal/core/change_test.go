package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/google/go-cmp/cmp"
)

var errStopped = errors.New("stopped")

func TestChangeStep(t *testing.T) {
	t.Run("not stopped", func(t *testing.T) {
		var finishing atomic.Int32
		ran := false
		err := ChangeStep(t.Context(), func() { finishing.Add(1) }, func(context.Context) error {
			ran = true
			return nil
		})
		if err != nil || !ran {
			t.Errorf("ChangeStep() = %v, ran %v; want nil, ran true", err, ran)
		}
		if n := finishing.Load(); n != 0 {
			t.Errorf("ChangeStep() called finishing %d times, want 0", n)
		}
	})

	t.Run("the step's error", func(t *testing.T) {
		want := errors.New("disk full")
		if err := ChangeStep(t.Context(), func() {}, func(context.Context) error { return want }); !errors.Is(err, want) {
			t.Errorf("ChangeStep() = %v, want %v", err, want)
		}
	})

	t.Run("stopped before", func(t *testing.T) {
		ctx, cancel := context.WithCancelCause(t.Context())
		cancel(errStopped)
		ran := false
		err := ChangeStep(ctx, nil, func(context.Context) error {
			ran = true
			return nil
		})
		if !errors.Is(err, errStopped) || ran {
			t.Errorf("ChangeStep() after a stop = %v, ran %v; want %v, ran false", err, ran, errStopped)
		}
	})

	for _, withNotice := range []bool{true, false} {
		t.Run(fmt.Sprintf("stopped during, notice %v", withNotice), func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			var finishing atomic.Int32
			var notice func()
			if withNotice {
				notice = func() { finishing.Add(1) }
			}
			var stepErr error
			err := ChangeStep(ctx, notice, func(ctx context.Context) error {
				cancel(errStopped)
				stepErr = ctx.Err() // the step's own context is never canceled
				return nil
			})
			if err != nil || stepErr != nil {
				t.Errorf("ChangeStep() stopped during the step = %v, step's context %v; want nil, nil", err, stepErr)
			}
			if got, want := finishing.Load(), map[bool]int32{true: 1, false: 0}[withNotice]; got != want {
				t.Errorf("ChangeStep() stopped during the step called finishing %d times, want %d", got, want)
			}
		})
	}
}

// TestChangeStepsStoppedAtEveryPoint runs a fake update of three programs,
// each a wait (a download: it stops at once) and then a change step (the
// change on disk, then its record), and stops it at every point in turn.
// Whenever it stops, every change made has its record, and nothing starts
// after the stop.
func TestChangeStepsStoppedAtEveryPoint(t *testing.T) {
	const programs = 3
	const points = programs * 4 // before the wait, in the wait, in the step, after the step
	for stopAt := 0; stopAt <= points; stopAt++ {
		t.Run(fmt.Sprint("stop at ", stopAt), func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			point := 0
			var log []string
			atPoint := func() {
				if point == stopAt {
					log = append(log, "stop")
					cancel(errStopped)
				}
				point++
			}
			var finishing atomic.Int32
			err := func() error {
				for i := range programs {
					atPoint()
					// The wait: stops at once.
					atPoint()
					if ctx.Err() != nil {
						return context.Cause(ctx)
					}
					err := ChangeStep(ctx, func() { finishing.Add(1) }, func(ctx context.Context) error {
						log = append(log, fmt.Sprint("change ", i))
						atPoint()
						if ctx.Err() != nil {
							return errors.New("the step was interrupted")
						}
						log = append(log, fmt.Sprint("record ", i))
						return nil
					})
					if err != nil {
						return err
					}
					atPoint()
				}
				return context.Cause(ctx) // a stop after the last step
			}()

			stopped := stopAt < points
			if stopped && !errors.Is(err, errStopped) {
				t.Errorf("stopped at %d: the update returned %v, want %v", stopAt, err, errStopped)
			}
			if !stopped {
				want := []string{"change 0", "record 0", "change 1", "record 1", "change 2", "record 2"}
				if err != nil {
					t.Errorf("never stopped: the update returned %v, want nil", err)
				}
				if diff := cmp.Diff(want, log); diff != "" {
					t.Errorf("never stopped: log differs (-want +got):\n%s", diff)
				}
			}
			// Every change has its record right after it.
			for i, entry := range log {
				var n int
				if _, err := fmt.Sscanf(entry, "change %d", &n); err != nil {
					continue
				}
				if want := fmt.Sprint("record ", n); !slices.Contains(log[i+1:min(i+3, len(log))], want) {
					t.Errorf("stopped at %d: log %q has %q without %q after it", stopAt, log, entry, want)
				}
			}
			// Nothing starts after the stop.
			if i := slices.Index(log, "stop"); i >= 0 {
				for _, entry := range log[i+1:] {
					if _, err := fmt.Sscanf(entry, "change %d", new(int)); err == nil {
						t.Errorf("stopped at %d: log %q has %q after the stop", stopAt, log, entry)
					}
				}
			}
			// The notice only for a stop inside a step.
			wantNotice := int32(0)
			if stopAt%4 == 2 {
				wantNotice = 1
			}
			if got := finishing.Load(); got != wantNotice {
				t.Errorf("stopped at %d: finishing called %d times, want %d (log %q)", stopAt, got, wantNotice, log)
			}
		})
	}
}
