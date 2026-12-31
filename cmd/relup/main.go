// Command relup installs the newest versions of programs straight from their
// GitHub releases. It checks each download, then hands a package to the
// system's own tool or puts a single file in place.
//
// The plan, its decisions and their reasons are in GO-PLAN.md.
package main

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"time"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/system"
)

// name is the program's name, as it appears in messages and help.
const name = "relup"

func main() {
	ctx, _ := stopOnSignal(context.Background())                 // caught until relup exits
	home, _ := os.UserHomeDir()                                  // checked where it's needed, by store.XDGDirs
	inTerminal := term.IsTerminal(int(os.Stdin.Fd()))            //nolint:gosec // G115: a file descriptor fits in an int
	person := inTerminal && term.IsTerminal(int(os.Stderr.Fd())) //nolint:gosec // G115: a file descriptor fits in an int
	var tty io.Writer
	if inTerminal && !person {
		if f, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
			tty = f // closed when relup exits
		}
	}
	code := run(ctx, os.Args[1:], env{
		stdout:       os.Stdout,
		stderr:       os.Stderr,
		stdin:        os.Stdin,
		version:      readBuildVersion(),
		executable:   os.Executable,
		root:         os.Geteuid() == 0 || os.Getuid() == 0,
		getenv:       os.Getenv,
		home:         home,
		inTerminal:   inTerminal,
		person:       person,
		tty:          tty,
		terminal:     term.IsTerminal(int(os.Stdout.Fd())), //nolint:gosec // G115: a file descriptor fits in an int
		now:          time.Now,
		goarch:       runtime.GOARCH,
		fetchOptions: fetch.Options{Hosts: fetch.GitHub()},
		detect:       system.Detect,
		readSecret:   func(ctx context.Context) (string, error) { return readHidden(ctx, os.Stdin) },
		lockWait:     scriptLockWait,
	})
	os.Exit(stopExitCode(ctx, code))
}

// readHidden reads a line from the terminal f without showing it. Echo goes
// off before reading starts and comes back on before readHidden returns,
// Ctrl-C (ctx ending) included: the read left waiting after a stop never
// touches the terminal's settings, so a stop can't leave echo off.
func readHidden(ctx context.Context, f *os.File) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	fd := int(f.Fd()) //nolint:gosec // G115: a file descriptor fits in an int
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err != nil {
		return "", err
	}
	// As term.ReadPassword sets it: lines as usual, Ctrl-C still a signal.
	hidden := *old
	hidden.Lflag &^= unix.ECHO
	hidden.Lflag |= unix.ICANON | unix.ISIG
	hidden.Iflag |= unix.ICRNL
	if err := unix.IoctlSetTermios(fd, unix.TCSETS, &hidden); err != nil {
		return "", err
	}
	line, err := readLine(ctx, bufio.NewReader(f), maxLine)
	restore := uint(unix.TCSETS)
	if ctx.Err() != nil {
		// Stopped: what was typed so far is dropped too, or a half-typed
		// token would be read by the shell next, shown and kept in its
		// history. (A Ctrl-C typed there drops it anyway; a signal sent
		// from elsewhere doesn't.)
		restore = unix.TCSETSF
	}
	_ = unix.IoctlSetTermios(fd, restore, old)
	return line, err
}

// env is what a run of relup gets from the world outside its arguments.
// Tests set every field: the fake GitHub's hosts, a fake system.
type env struct {
	stdout, stderr io.Writer
	stdin          io.Reader
	in             *bufio.Reader // stdin, read line by line once a question is asked
	version        buildVersion
	executable     func() (string, error) // relup's own file
	root           bool                   // running as root (either user ID 0)
	getenv         func(string) string
	home           string
	inTerminal     bool      // stdin is a terminal: a secret typed there is never shown
	tty            io.Writer // that terminal, when stderr isn't one: where the token prompt goes; else nil
	person         bool      // stdin and stderr are terminals: someone sees questions and can answer
	terminal       bool      // stdout is a terminal: tables rather than tab-separated lines
	now            func() time.Time
	goarch         string
	fetchOptions   fetch.Options // the hosts (and in tests the fake's certificate); the token is added per run
	detect         func() (*system.System, error)
	readSecret     func(context.Context) (string, error) // a line from the terminal, not shown; ctx ending stops it
	lockWait       time.Duration                         // how long a script waits for the lock
}

// run runs relup with the command-line arguments args (without the program's
// name) and returns its exit code. A stop signal cancels ctx.
func run(ctx context.Context, args []string, e env) int {
	operands, flags, err := parseArgs(args)
	if err != nil {
		mistyped(e, "")
		return usageError(e.stderr, err.Error(), name)
	}
	if flags.version {
		// Before anything else is read or locked: a self-update runs the new
		// binary with --version to check it.
		return output(e.stdout, e.stderr, fmt.Sprintf("%s %s\n", name, e.version))
	}
	if len(operands) == 0 {
		if flags.help {
			return output(e.stdout, e.stderr, help())
		}
		// No command: the TUI will open here in a terminal; until
		// then, and without a terminal, short help and a usage error.
		message(e.stderr, help())
		return exitUsage
	}
	cmd, ok := findCommand(operands[0])
	if !ok {
		mistyped(e, "")
		return usageError(e.stderr, fmt.Sprintf("unknown command %q", operands[0]), name)
	}
	if flags.help {
		return output(e.stdout, e.stderr, cmd.help())
	}
	if err := cmd.checkArgs(operands[1:]); err != nil {
		mistyped(e, " "+cmd.name)
		return usageError(e.stderr, err.Error()+"\nUsage: "+cmd.usageLine(), name+" "+cmd.name)
	}
	if e.root {
		// So relup never reads downloads as root or installs into root's
		// home. Help and the version above read nothing.
		message(e.stderr, name+": run "+name+" as your user; it asks for root itself when needed\n")
		return exitFailure
	}
	a, err := newApp(e, flags)
	if err != nil {
		message(e.stderr, fmt.Sprintf("%s: %v\n", name, err))
		return exitFailure
	}
	handler := handlers()[cmd.name]
	if cmd.name == "log" { // it only shows what others did
		return handler(ctx, a, operands[1:])
	}
	a.startLog(strings.Join(append([]string{name}, args...), " "), args)
	code := handler(ctx, a, operands[1:])
	if code == exitFailure && ctx.Err() == nil {
		a.logNote()
	}
	a.finishLog(ctx, code)
	return code
}

// handlers returns what runs each of allCommands, by name.
func handlers() map[string]func(context.Context, *app, []string) int {
	return map[string]func(context.Context, *app, []string) int{
		"list":    cmdList,
		"check":   cmdCheck,
		"info":    cmdInfo,
		"log":     cmdLog,
		"add":     cmdAdd,
		"remove":  cmdRemove,
		"update":  cmdUpdate,
		"pin":     cmdPin,
		"unpin":   cmdUnpin,
		"skip":    cmdSkip,
		"change":  cmdChange,
		"watch":   cmdWatch,
		"unwatch": cmdUnwatch,

		"self-update": cmdSelfUpdate,
		"token":       cmdToken,
	}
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
