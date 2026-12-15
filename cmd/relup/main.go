// Command relup installs the newest versions of programs straight from their
// GitHub releases. It checks each download, then hands a package to the
// system's own tool or puts a single file in place.
//
// The plan, its decisions and their reasons are in GO-PLAN.md.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
)

// name is the program's name, as it appears in messages and help.
const name = "relup"

// Exit codes (GO-PLAN.md, 10b).
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, readBuildVersion()))
}

// run runs relup with the command-line arguments args (without the program's
// name) and returns its exit code.
func run(args []string, stdout, stderr io.Writer, version buildVersion) int {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	showVersion := fs.Bool("version", false, "")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return output(stdout, stderr, help())
		}
		return usageError(stderr, err.Error())
	}
	if *showVersion {
		// Printed before anything else is read or locked: a self-update runs
		// the new binary with --version to check it (GO-PLAN.md, 13e.6).
		return output(stdout, stderr, fmt.Sprintf("%s %s\n", name, version))
	}
	if fs.NArg() > 0 {
		return usageError(stderr, fmt.Sprintf("unknown command %q", fs.Arg(0)))
	}
	// No command: the TUI will open here in a terminal (phase 7); until
	// then, and without a terminal, short help and a usage error (10b).
	message(stderr, help())
	return exitUsage
}

// output writes s to stdout and returns the exit code: exitFailure, with a
// message on stderr, when stdout can't be written (a full disk, a closed
// pipe), so a script or a self-update never takes missing output for success.
func output(stdout, stderr io.Writer, s string) int {
	if _, err := io.WriteString(stdout, s); err != nil {
		message(stderr, fmt.Sprintf("%s: writing the output: %v\n", name, err))
		return exitFailure
	}
	return exitOK
}

// usageError reports wrong usage on stderr and returns the exit code for it.
func usageError(stderr io.Writer, msg string) int {
	message(stderr, fmt.Sprintf("%s: %s\nRun '%s --help' for usage.\n", name, msg, name))
	return exitUsage
}

// message writes s to stderr. A failure is ignored: stderr is where it would
// be reported.
func message(stderr io.Writer, s string) {
	_, _ = io.WriteString(stderr, s)
}

// help returns the help text.
func help() string {
	return name + ` installs the newest versions of programs straight from their GitHub releases.

Usage:
  ` + name + ` [flags]

Flags:
  -h, --help     show this help
      --version  show ` + name + `'s version
`
}
