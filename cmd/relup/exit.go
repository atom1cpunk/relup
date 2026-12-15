package main

// Exit codes (GO-PLAN.md, 10b).
const (
	exitOK      = 0   // success, or nothing to do
	exitFailure = 1   // something failed; the summary says what
	exitUsage   = 2   // wrong usage: an unknown command, a bad flag, a missing argument
	exitSkipped = 3   // finished, but something was skipped because it needs a person
	exitUpdates = 4   // check only: updates are available
	exitSIGINT  = 130 // stopped with Ctrl-C
	exitSIGTERM = 143 // stopped with SIGTERM
	exitSIGHUP  = 129 // stopped with SIGHUP
)

// combineExit returns the exit code of a run with two outcomes, first having
// happened before second. The first in this order wins: a stop signal's code
// (the earlier signal's, if there were two), then exitFailure, exitSkipped,
// exitUpdates, exitOK. exitUsage ends a run before it does anything, so it
// never meets another outcome; it ranks with exitFailure.
func combineExit(first, second int) int {
	if exitRank(second) > exitRank(first) {
		return second
	}
	return first
}

// exitRank returns code's place in combineExit's order; higher wins.
func exitRank(code int) int {
	switch code {
	case exitSIGINT, exitSIGTERM, exitSIGHUP:
		return 4
	case exitFailure, exitUsage:
		return 3
	case exitSkipped:
		return 2
	case exitUpdates:
		return 1
	default:
		return 0
	}
}
