package main

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestRun(t *testing.T) {
	release := buildVersion{Version: "0.5.0-alpha.1", Release: true}
	dev := buildVersion{Version: "v0.5.0-alpha.1.0.20261215120000-abcdef123456"}
	tests := []struct {
		name       string
		args       []string
		version    buildVersion
		wantCode   int
		wantStdout string // the whole of stdout
		wantStderr string // a part of stderr; "" means stderr must be empty
	}{
		{
			name:       "version of a release",
			args:       []string{"--version"},
			version:    release,
			wantCode:   0,
			wantStdout: "relup 0.5.0-alpha.1\n",
		},
		{
			name:       "version of a development build",
			args:       []string{"--version"},
			version:    dev,
			wantCode:   0,
			wantStdout: "relup development build v0.5.0-alpha.1.0.20261215120000-abcdef123456\n",
		},
		{
			name:       "version with one dash",
			args:       []string{"-version"},
			version:    release,
			wantCode:   0,
			wantStdout: "relup 0.5.0-alpha.1\n",
		},
		{
			name:       "help",
			args:       []string{"--help"},
			version:    release,
			wantCode:   0,
			wantStdout: help(),
		},
		{
			name:       "short help",
			args:       []string{"-h"},
			version:    release,
			wantCode:   0,
			wantStdout: help(),
		},
		{
			name:       "no command",
			args:       nil,
			version:    release,
			wantCode:   2,
			wantStderr: "Usage:",
		},
		{
			name:       "unknown flag",
			args:       []string{"--nosuch"},
			version:    release,
			wantCode:   2,
			wantStderr: "relup: flag provided but not defined: -nosuch\nRun 'relup --help' for usage.\n",
		},
		{
			name:       "unknown command",
			args:       []string{"nosuch"},
			version:    release,
			wantCode:   2,
			wantStderr: "relup: unknown command \"nosuch\"\nRun 'relup --help' for usage.\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(tt.args, &stdout, &stderr, tt.version)
			if code != tt.wantCode {
				t.Errorf("run(%q) = %d, want %d", tt.args, code, tt.wantCode)
			}
			if got := stdout.String(); got != tt.wantStdout {
				t.Errorf("run(%q) stdout = %q, want %q", tt.args, got, tt.wantStdout)
			}
			got := stderr.String()
			if tt.wantStderr == "" && got != "" {
				t.Errorf("run(%q) stderr = %q, want nothing", tt.args, got)
			}
			if !strings.Contains(got, tt.wantStderr) {
				t.Errorf("run(%q) stderr = %q, want it to contain %q", tt.args, got, tt.wantStderr)
			}
		})
	}
}

// failingWriter is an output that can't be written, like a full disk.
type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("no space left on device") }

func TestRunOutputFails(t *testing.T) {
	release := buildVersion{Version: "0.5.0-alpha.1", Release: true}
	for _, args := range [][]string{{"--version"}, {"--help"}} {
		var stderr bytes.Buffer
		if got, want := run(args, failingWriter{}, &stderr, release), 1; got != want {
			t.Errorf("run(%q) with a failing stdout = %d, want %d", args, got, want)
		}
		if got, want := stderr.String(), "relup: writing the output: no space left on device\n"; got != want {
			t.Errorf("run(%q) with a failing stdout: stderr = %q, want %q", args, got, want)
		}
	}
}
