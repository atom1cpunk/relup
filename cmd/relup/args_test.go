package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestParseArgs(t *testing.T) {
	yes := globalFlags{yes: true}
	tests := []struct {
		args         []string
		wantOperands []string
		wantFlags    globalFlags
	}{
		{nil, nil, globalFlags{}},
		{[]string{"update", "localsend"}, []string{"update", "localsend"}, globalFlags{}},

		// A flag in every position means the same.
		{[]string{"--yes", "update", "localsend"}, []string{"update", "localsend"}, yes},
		{[]string{"update", "--yes", "localsend"}, []string{"update", "localsend"}, yes},
		{[]string{"update", "localsend", "--yes"}, []string{"update", "localsend"}, yes},
		{[]string{"-yes", "update", "localsend"}, []string{"update", "localsend"}, yes},

		// Every global flag, after the command.
		{
			[]string{"check", "--yes", "--quiet", "--no-color", "--debug", "--help", "--version"},
			[]string{"check"},
			globalFlags{yes: true, quiet: true, noColor: true, debug: true, help: true, version: true},
		},
		{[]string{"check", "-h"}, []string{"check"}, globalFlags{help: true}},
		{[]string{"check", "--yes=false"}, []string{"check"}, globalFlags{}},

		// Everything after the first "--" is an operand.
		{[]string{"remove", "--", "app", "--yes"}, []string{"remove", "app", "--yes"}, globalFlags{}},
		{[]string{"--yes", "remove", "--", "--quiet"}, []string{"remove", "--quiet"}, yes},
		{[]string{"remove", "--", "a", "--", "b"}, []string{"remove", "a", "--", "b"}, globalFlags{}},
		{[]string{"--", "update"}, []string{"update"}, globalFlags{}},
		{[]string{"update", "--"}, []string{"update"}, globalFlags{}},

		// A lone "-" is an operand.
		{[]string{"add", "-"}, []string{"add", "-"}, globalFlags{}},
	}
	for _, tt := range tests {
		operands, flags, err := parseArgs(tt.args)
		if err != nil {
			t.Errorf("parseArgs(%q) returned error %v", tt.args, err)
			continue
		}
		if diff := cmp.Diff(tt.wantOperands, operands); diff != "" {
			t.Errorf("parseArgs(%q) operands differ (-want +got):\n%s", tt.args, diff)
		}
		if diff := cmp.Diff(tt.wantFlags, flags, cmp.AllowUnexported(globalFlags{})); diff != "" {
			t.Errorf("parseArgs(%q) flags differ (-want +got):\n%s", tt.args, diff)
		}
	}
}

func TestParseArgsErrors(t *testing.T) {
	for _, args := range [][]string{
		{"--nosuch"},
		{"update", "--nosuch"},
		{"update", "localsend", "--nosuch"},
		{"update", "--yes=maybe"},
		{"update", "---yes"},
	} {
		if _, _, err := parseArgs(args); err == nil {
			t.Errorf("parseArgs(%q) succeeded, want an error", args)
		}
	}
}
