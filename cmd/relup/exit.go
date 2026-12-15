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
