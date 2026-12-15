// Command relup installs the newest versions of programs straight from their
// GitHub releases. It checks each download, then hands a package to the
// system's own tool or puts a single file in place.
//
// The plan, its decisions and their reasons are in GO-PLAN.md.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
)

// name is the program's name, as it appears in messages and help.
const name = "relup"

func main() {
	ctx, _ := stopOnSignal(context.Background()) // caught until relup exits
	code := run(ctx, os.Args[1:], env{
		stdout:  os.Stdout,
		stderr:  os.Stderr,
		version: readBuildVersion(),
		root:    os.Geteuid() == 0 || os.Getuid() == 0,
	})
	os.Exit(stopExitCode(ctx, code))
}

// env is what a run of relup gets from the world outside its arguments.
type env struct {
	stdout, stderr io.Writer
	version        buildVersion
	root           bool // running as root (either user ID 0)
}

// run runs relup with the command-line arguments args (without the program's
// name) and returns its exit code. A stop signal cancels ctx.
func run(ctx context.Context, args []string, e env) int {
	operands, flags, err := parseArgs(args)
	if err != nil {
		return usageError(e.stderr, err.Error(), name)
	}
	if flags.version {
		// Before anything else is read or locked: a self-update runs the new
		// binary with --version to check it (GO-PLAN.md, 13e.6).
		return output(e.stdout, e.stderr, fmt.Sprintf("%s %s\n", name, e.version))
	}
	if len(operands) == 0 {
		if flags.help {
			return output(e.stdout, e.stderr, help())
		}
		// No command: the TUI will open here in a terminal (phase 7); until
		// then, and without a terminal, short help and a usage error (10b).
		message(e.stderr, help())
		return exitUsage
	}
	cmd, ok := findCommand(operands[0])
	if !ok {
		return usageError(e.stderr, fmt.Sprintf("unknown command %q", operands[0]), name)
	}
	if flags.help {
		return output(e.stdout, e.stderr, cmd.help())
	}
	if err := cmd.checkArgs(operands[1:]); err != nil {
		return usageError(e.stderr, err.Error()+"\nUsage: "+cmd.usageLine(), name+" "+cmd.name)
	}
	if e.root {
		// So relup never reads downloads as root or installs into root's
		// home (15.14). Help and the version above read nothing.
		message(e.stderr, name+": run "+name+" as your user; it asks for root itself when needed\n")
		return exitFailure
	}
	message(e.stderr, fmt.Sprintf("%s: %s isn't built yet\n", name, cmd.name))
	return exitFailure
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

// usageError reports wrong usage on stderr, pointing to helpFor's help
// ("relup" or "relup add"), and returns the exit code for it.
func usageError(stderr io.Writer, msg, helpFor string) int {
	message(stderr, fmt.Sprintf("%s: %s\nRun '%s --help' for usage.\n", name, msg, helpFor))
	return exitUsage
}

// message writes s to stderr. A failure is ignored: stderr is where it would
// be reported.
func message(stderr io.Writer, s string) {
	_, _ = io.WriteString(stderr, s)
}
