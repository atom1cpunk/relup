// Package core holds relup's operations, built on the other packages; the
// front ends (the plain commands, the TUI) call it. GO-PLAN.md §5.
package core

import "context"

// ChangeStep runs step, one change on disk that must never be left half-done
// (GO-PLAN.md, 9a.3): from the first change on disk until relup's record of
// it is written. A stop (ctx canceled: Ctrl-C, SIGTERM, SIGHUP) is put off
// until step returns, since step gets a context that is never canceled; the
// caller then sees ctx's stop before its next step.
//
// A stop that comes before the step means the step never starts: ChangeStep
// returns the stop's cause without running it. A stop that comes during the
// step calls finishing, once, so the user hears why relup hasn't stopped yet
// ("Finishing installing Bitwarden, then stopping"); finishing runs on
// another goroutine and has returned before ChangeStep does. It may be nil.
func ChangeStep(ctx context.Context, finishing func(), step func(context.Context) error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if finishing == nil {
		return step(context.WithoutCancel(ctx))
	}
	finished := make(chan struct{})
	stopNotice := context.AfterFunc(ctx, func() {
		defer close(finished)
		finishing()
	})
	err := step(context.WithoutCancel(ctx))
	if !stopNotice() {
		<-finished // the stop came during the step: wait for the notice
	}
	return err
}
