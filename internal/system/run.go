package system

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/atom1cpunk/relup/internal/safetext"
)

// The fixed environment's search path, for the tools' own children.
const fixedPath = "/usr/bin:/usr/sbin"

// How long a tool gets to stop after SIGTERM before it is killed.
const stopWait = 10 * time.Second

// Tools runs system tools: by absolute path from the system folders, in a
// fixed environment built from an allow-list, never from relup's own: PATH,
// LC_ALL=C.UTF-8 and HOME, plus what a call adds by name.
type Tools struct {
	dirs []string
	home string
}

// NewTools returns the system's tools, run with HOME set to home. Tests give
// the folders of their fake tools as dirs.
func NewTools(home string, dirs ...string) *Tools {
	if len(dirs) == 0 {
		dirs = systemDirs()
	}
	return &Tools{dirs: dirs, home: home}
}

// Path returns the absolute path of the tool name.
func (t *Tools) Path(name string) (string, error) { return toolPath(t.dirs, name) }

// Env returns the fixed environment with extra ("NAME=value") added.
func (t *Tools) Env(extra ...string) []string {
	return append([]string{"PATH=" + fixedPath, "LC_ALL=C.UTF-8", "HOME=" + t.home}, extra...)
}

// A RunError reports a tool that failed: it couldn't start, or it exited
// with another status than the call expects.
type RunError struct {
	Tool   string
	Code   int    // the exit status; -1 if it didn't exit normally
	Stderr string // its last error line, made safe to show
	Err    error
}

func (e *RunError) Error() string {
	msg := fmt.Sprintf("%s failed", e.Tool)
	if e.Code >= 0 {
		msg = fmt.Sprintf("%s exited with status %d", e.Tool, e.Code)
	}
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

func (e *RunError) Unwrap() error { return e.Err }

// Output runs the tool name with args and returns its standard output and
// exit status. A status in okCodes is no error (rpm -q answers 1 for a
// package that isn't installed); 0 always is. Standard input is empty. When
// ctx ends, the tool and its children get SIGTERM, and are killed after a
// while.
func (t *Tools) Output(ctx context.Context, name string, args []string, okCodes ...int) (stdout []byte, code int, err error) {
	path, err := t.Path(name)
	if err != nil {
		return nil, -1, err
	}
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // G204: a system tool by absolute path; names in args are checked by the callers
	cmd.Env = t.Env()
	cmd.Dir = "/"
	// Its own process group, so stopping reaches the tool's children too:
	// one left running would hold the output open. (InstallPackages, which
	// needs the terminal, stays in the foreground group instead.)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = stopWait
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	code = cmd.ProcessState.ExitCode()
	if ctx.Err() != nil {
		return nil, code, context.Cause(ctx)
	}
	var exit *exec.ExitError
	if err != nil && (!errors.As(err, &exit) || (code != 0 && !slices.Contains(okCodes, code))) {
		return nil, code, &RunError{Tool: name, Code: code, Stderr: lastLine(errOut.Bytes()), Err: err}
	}
	return out.Bytes(), code, nil
}

// Filter runs the tool name with args on in, and hands its standard output
// to read. The tool's failure is the error when there is one: read then saw
// only part of the output. When ctx ends, the tool is stopped as in Output.
func (t *Tools) Filter(ctx context.Context, name string, args []string, in *os.File, read func(io.Reader) error) error {
	path, err := t.Path(name)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...) //nolint:gosec // G204: a system tool by absolute path
	cmd.Env = t.Env()
	cmd.Dir = "/"
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = stopWait
	var errOut bytes.Buffer
	cmd.Stdin, cmd.Stderr = in, &errOut
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return &RunError{Tool: name, Code: -1, Err: err}
	}
	readErr := read(out)
	if readErr == nil {
		_, readErr = io.Copy(io.Discard, out) // to the end, where the tool finds what's damaged
	} else if !errors.Is(readErr, io.ErrUnexpectedEOF) {
		cancel() // the rest isn't wanted
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return cmp.Or(readErr, context.Cause(ctx))
	}
	if err != nil {
		return &RunError{Tool: name, Code: cmd.ProcessState.ExitCode(), Stderr: lastLine(errOut.Bytes()), Err: err}
	}
	return readErr
}

func lastLine(b []byte) string {
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	return safetext.Line(lines[len(lines)-1])
}
