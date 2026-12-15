package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"
)

// sendSelf sends sig to the test's own process, which a stopOnSignal or
// signal.Notify must be catching.
func sendSelf(t *testing.T, sig syscall.Signal) {
	t.Helper()
	if err := syscall.Kill(os.Getpid(), sig); err != nil {
		t.Fatalf("sending %v: %v", sig, err)
	}
}

// waitDone waits for ctx to be canceled.
func waitDone(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the context wasn't canceled")
	}
}

func TestStopOnSignal(t *testing.T) {
	tests := []struct {
		sig  syscall.Signal
		code int // the run's own exit code
		want int
	}{
		{syscall.SIGINT, exitOK, 130},
		{syscall.SIGTERM, exitOK, 143},
		{syscall.SIGHUP, exitOK, 129},
		{syscall.SIGINT, exitFailure, 130},
		{syscall.SIGTERM, exitSkipped, 143},
		{syscall.SIGHUP, exitUpdates, 129},
	}
	for _, tt := range tests {
		ctx, release := stopOnSignal(t.Context())
		sendSelf(t, tt.sig)
		waitDone(t, ctx)
		if got := stopExitCode(ctx, tt.code); got != tt.want {
			t.Errorf("stopExitCode(stopped by %v, %d) = %d, want %d", tt.sig, tt.code, got, tt.want)
		}
		release()
	}
}

// TestStopOnSignalSecond checks that a second signal is caught (relup isn't
// killed) and that the first signal decides the exit code.
func TestStopOnSignalSecond(t *testing.T) {
	ctx, release := stopOnSignal(t.Context())
	defer release()
	sendSelf(t, syscall.SIGTERM)
	waitDone(t, ctx)

	// A channel of the test's own sees the second signal arrive; relup's
	// catching must keep the process alive meanwhile.
	seen := make(chan os.Signal, 1)
	signal.Notify(seen, syscall.SIGINT)
	defer signal.Stop(seen)
	sendSelf(t, syscall.SIGINT)
	select {
	case <-seen:
	case <-time.After(10 * time.Second):
		t.Fatal("the second signal never arrived")
	}
	if got, want := stopExitCode(ctx, exitOK), 143; got != want {
		t.Errorf("stopExitCode() after SIGTERM, then SIGINT = %d, want %d", got, want)
	}
}

func TestStopExitCodeNotStopped(t *testing.T) {
	ctx, release := stopOnSignal(t.Context())
	release() // canceled, but not by a signal
	for _, code := range []int{exitOK, exitFailure, exitUsage, exitSkipped, exitUpdates} {
		if got := stopExitCode(ctx, code); got != code {
			t.Errorf("stopExitCode(not stopped, %d) = %d, want %d", code, got, code)
		}
	}
	if got := stopExitCode(t.Context(), exitUpdates); got != exitUpdates {
		t.Errorf("stopExitCode(a live context, %d) = %d, want %d", exitUpdates, got, exitUpdates)
	}
}
