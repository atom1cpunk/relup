package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

var (
	testRelease = buildVersion{Version: "0.5.0-alpha.1", Release: true}
	testDev     = buildVersion{Version: "v0.5.0-alpha.1.0.20261215120000-abcdef123456"}
)

func TestRun(t *testing.T) {
	addHelp, _ := findCommand("add")
	tests := []struct {
		name       string
		args       []string
		version    buildVersion // testRelease when not set
		root       bool
		wantCode   int
		wantStdout string // the whole of stdout
		wantStderr string // the whole of stderr, or with stderrPart a part of it
		stderrPart bool
	}{
		{
			name:       "version of a release",
			args:       []string{"--version"},
			wantStdout: "relup 0.5.0-alpha.1\n",
		},
		{
			name:       "version of a development build",
			args:       []string{"--version"},
			version:    testDev,
			wantStdout: "relup development build v0.5.0-alpha.1.0.20261215120000-abcdef123456\n",
		},
		{
			name:       "version with one dash",
			args:       []string{"-version"},
			wantStdout: "relup 0.5.0-alpha.1\n",
		},
		{
			name:       "version after a command means relup's version",
			args:       []string{"add", "--version"},
			wantStdout: "relup 0.5.0-alpha.1\n",
		},
		{
			name:       "version as root",
			args:       []string{"--version"},
			root:       true,
			wantStdout: "relup 0.5.0-alpha.1\n",
		},
		{
			name:       "help",
			args:       []string{"--help"},
			wantStdout: help(),
		},
		{
			name:       "short help",
			args:       []string{"-h"},
			wantStdout: help(),
		},
		{
			name:       "help as root",
			args:       []string{"--help"},
			root:       true,
			wantStdout: help(),
		},
		{
			name:       "a command's help",
			args:       []string{"add", "--help"},
			wantStdout: addHelp.help(),
		},
		{
			name:       "a command's help, flag first",
			args:       []string{"-h", "add"},
			wantStdout: addHelp.help(),
		},
		{
			name:       "a command's help with its arguments missing",
			args:       []string{"skip", "--help"},
			wantStdout: mustFindCommand(t, "skip").help(),
		},
		{
			name:       "no command",
			args:       nil,
			wantCode:   2,
			wantStderr: help(),
		},
		{
			name:       "flags but no command",
			args:       []string{"--yes"},
			wantCode:   2,
			wantStderr: help(),
		},
		{
			name:       "unknown flag",
			args:       []string{"--nosuch"},
			wantCode:   2,
			wantStderr: "relup: flag provided but not defined: -nosuch\nRun 'relup --help' for usage.\n",
		},
		{
			name:       "unknown flag after a command",
			args:       []string{"list", "--nosuch"},
			wantCode:   2,
			wantStderr: "relup: flag provided but not defined: -nosuch\nRun 'relup --help' for usage.\n",
		},
		{
			name:       "a flag given a value",
			args:       []string{"list", "--yes=maybe"},
			wantCode:   2,
			wantStderr: "invalid boolean value",
			stderrPart: true,
		},
		{
			name:       "unknown command",
			args:       []string{"nosuch"},
			wantCode:   2,
			wantStderr: "relup: unknown command \"nosuch\"\nRun 'relup --help' for usage.\n",
		},
		{
			name:       "unknown command with help",
			args:       []string{"nosuch", "--help"},
			wantCode:   2,
			wantStderr: "relup: unknown command \"nosuch\"\nRun 'relup --help' for usage.\n",
		},
		{
			name:       "a missing argument",
			args:       []string{"add"},
			wantCode:   2,
			wantStderr: "relup: wrong number of arguments for add\nUsage: relup add <link | owner/repo | name>\nRun 'relup add --help' for usage.\n",
		},
		{
			name:       "an argument too many",
			args:       []string{"list", "extra"},
			wantCode:   2,
			wantStderr: "relup: wrong number of arguments for list\nUsage: relup list\nRun 'relup list --help' for usage.\n",
		},
		{
			name:       "an operand after -- that looks like a flag",
			args:       []string{"remove", "--", "app", "--yes"},
			wantCode:   2,
			wantStderr: "relup: wrong number of arguments for remove\n",
			stderrPart: true,
		},
		{
			name:       "an unknown action",
			args:       []string{"token", "show"},
			wantCode:   2,
			wantStderr: "relup: token: unknown action \"show\"\nUsage: relup token <set | remove>\nRun 'relup token --help' for usage.\n",
		},
		{
			name:       "as root",
			args:       []string{"list"},
			root:       true,
			wantCode:   1,
			wantStderr: "relup: run relup as your user; it asks for root itself when needed\n",
		},
		{
			name:       "a usage error as root",
			args:       []string{"list", "extra"},
			root:       true,
			wantCode:   2,
			wantStderr: "relup: wrong number of arguments for list\n",
			stderrPart: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			e := env{stdout: &stdout, stderr: &stderr, version: tt.version, root: tt.root}
			if e.version == (buildVersion{}) {
				e.version = testRelease
			}
			if got := run(t.Context(), tt.args, e); got != tt.wantCode {
				t.Errorf("run(%q) = %d, want %d", tt.args, got, tt.wantCode)
			}
			if got := stdout.String(); got != tt.wantStdout {
				t.Errorf("run(%q) stdout = %q, want %q", tt.args, got, tt.wantStdout)
			}
			got := stderr.String()
			if tt.stderrPart && !strings.Contains(got, tt.wantStderr) {
				t.Errorf("run(%q) stderr = %q, want it to contain %q", tt.args, got, tt.wantStderr)
			}
			if !tt.stderrPart && got != tt.wantStderr {
				t.Errorf("run(%q) stderr = %q, want %q", tt.args, got, tt.wantStderr)
			}
		})
	}
}

// TestRunEveryCommand checks that every command in the table can be reached
// with its smallest number of arguments.
func TestRunEveryCommand(t *testing.T) {
	for _, c := range allCommands() {
		args := []string{c.name}
		for i := range c.minArgs {
			if i == 0 && len(c.actions) > 0 {
				args = append(args, c.actions[0])
			} else {
				args = append(args, "x")
			}
		}
		var stdout, stderr bytes.Buffer
		if got, want := run(t.Context(), args, env{stdout: &stdout, stderr: &stderr, version: testRelease}), 1; got != want {
			t.Errorf("run(%q) = %d, want %d; stderr %q", args, got, want, stderr.String())
		}
	}
}

func mustFindCommand(t *testing.T, name string) command {
	t.Helper()
	c, ok := findCommand(name)
	if !ok {
		t.Fatalf("findCommand(%q) found nothing", name)
	}
	return c
}

// failingWriter is an output that can't be written, like a full disk.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

func TestRunOutputFails(t *testing.T) {
	for _, args := range [][]string{{"--version"}, {"--help"}, {"add", "--help"}} {
		var stderr bytes.Buffer
		if got, want := run(t.Context(), args, env{stdout: failingWriter{}, stderr: &stderr, version: testRelease}), 1; got != want {
			t.Errorf("run(%q) with a failing stdout = %d, want %d", args, got, want)
		}
		if got, want := stderr.String(), "relup: writing the output: no space left on device\n"; got != want {
			t.Errorf("run(%q) with a failing stdout: stderr = %q, want %q", args, got, want)
		}
	}
}

// TestHandlers checks that every command is built, and nothing else.
func TestHandlers(t *testing.T) {
	built := handlers()
	for _, c := range allCommands() {
		if built[c.name] == nil {
			t.Errorf("%s has no handler", c.name)
		}
		delete(built, c.name)
	}
	if len(built) > 0 {
		t.Errorf("handlers for unknown commands: %v", built)
	}
}
