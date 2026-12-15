package main

import (
	"context"
	"errors"
	"os"
	"os/signal"
	"syscall"
)

// A stopError is the cause of a context canceled by a stop signal.
type stopError struct {
	sig os.Signal
}

func (e stopError) Error() string { return "stopped by " + e.sig.String() }

// exitCode returns the shell's code for a program stopped by the signal: 128
// and the signal's number.
func (e stopError) exitCode() int {
	switch e.sig {
	case syscall.SIGINT:
		return exitSIGINT
	case syscall.SIGTERM:
		return exitSIGTERM
	default:
		return exitSIGHUP
	}
}

// stopOnSignal returns a copy of parent that is canceled, with a stopError
// as its cause, by the first stop signal (GO-PLAN.md, 9a.3): Ctrl-C, SIGTERM
// (a script or systemd) or SIGHUP (the terminal closed). Every later one is caught
// and ignored: a second Ctrl-C must not kill relup during a change step,
// which finishes first (core.ChangeStep). Release stops the catching, and
// with it the default action of the signals (exit) returns; main never calls
// it, since relup catches them until it exits.
func stopOnSignal(parent context.Context) (ctx context.Context, release func()) {
	ctx, cancel := context.WithCancelCause(parent)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case sig := <-signals:
			cancel(stopError{sig})
		case <-ctx.Done():
		}
	}()
	return ctx, func() {
		signal.Stop(signals)
		cancel(nil)
		<-done
	}
}

// stopExitCode returns code, the run's own exit code, combined with the stop
// signal's if a signal canceled ctx (10b).
func stopExitCode(ctx context.Context, code int) int {
	var stop stopError
	if errors.As(context.Cause(ctx), &stop) {
		return combineExit(stop.exitCode(), code)
	}
	return code
}
