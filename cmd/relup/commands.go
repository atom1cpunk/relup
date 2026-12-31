package main

import (
	"fmt"
	"slices"
	"strings"
)

// A command is one of relup's commands.
type command struct {
	name    string
	args    string // its arguments, as help shows them
	summary string // one line for the command list
	// minArgs and maxArgs are how many arguments it takes; maxArgs -1 means
	// any number.
	minArgs, maxArgs int
	// actions, when set, are the values its first argument may take
	// ("relup token set").
	actions []string
}

// allCommands returns relup's commands, in the order help lists them
// (GO-PLAN.md §3.7).
func allCommands() []command {
	return []command{
		{name: "add", args: "<link | owner/repo | name>", summary: "add a program and install it", minArgs: 1, maxArgs: -1},
		{name: "list", summary: "show the programs relup follows", maxArgs: 0},
		{name: "check", summary: "ask GitHub what's new; changes nothing", maxArgs: 0},
		{name: "update", args: "[program...]", summary: "update the named programs, or all of them", maxArgs: -1},
		{name: "remove", args: "<program>", summary: "uninstall a program, or only stop tracking it", minArgs: 1, maxArgs: 1},
		{name: "pin", args: "<program> [version]", summary: "hold a program at its version, or at the one given", minArgs: 1, maxArgs: 2},
		{name: "unpin", args: "<program>", summary: "release a pinned program", minArgs: 1, maxArgs: 1},
		{name: "skip", args: "<program> <version>", summary: "skip one version of a program", minArgs: 2, maxArgs: 2},
		{name: "change", args: "<program>", summary: "change a program's settings", minArgs: 1, maxArgs: 1},
		{name: "watch", args: "[link | owner/repo | name]", summary: "news of projects you only watch; with a name, watch that one too", maxArgs: -1},
		{name: "unwatch", args: "<name>", summary: "stop watching a project", minArgs: 1, maxArgs: 1},
		{name: "info", args: "[program]", summary: "everything about a program; without one, the system check", maxArgs: 1},
		{name: "log", args: "[program]", summary: "show what relup did lately, or all it did with one program", maxArgs: 1},
		{name: "token", args: "<set | remove>", summary: "set or remove the GitHub token", minArgs: 1, maxArgs: 1, actions: []string{"set", "remove"}},
		{name: "self-update", summary: "update relup itself", maxArgs: 0},
	}
}

// findCommand returns the command called name.
func findCommand(name string) (command, bool) {
	for _, c := range allCommands() {
		if c.name == name {
			return c, true
		}
	}
	return command{}, false
}

// checkArgs reports whether args suit c, and if not, why.
func (c command) checkArgs(args []string) error {
	if len(args) < c.minArgs || (c.maxArgs >= 0 && len(args) > c.maxArgs) {
		return fmt.Errorf("wrong number of arguments for %s", c.name)
	}
	if len(c.actions) > 0 && !slices.Contains(c.actions, args[0]) {
		return fmt.Errorf("%s: unknown action %q", c.name, args[0])
	}
	return nil
}

// usageLine returns c's usage, as in "relup add <link | owner/repo | name>".
func (c command) usageLine() string {
	return strings.TrimSpace(name + " " + c.name + " " + c.args)
}

// flagsHelp describes the flags every command takes (globalFlags).
const flagsHelp = `Flags:
      --yes       answer yes to ordinary questions
      --quiet     show only errors and the final summary
      --no-color  no colour (as does the NO_COLOR environment variable)
      --debug     put more in the log: why a file was chosen, GitHub requests
  -h, --help      show help
      --version   show ` + name + `'s version
`

// help returns relup's help.
func help() string {
	var b strings.Builder
	b.WriteString(name + " installs the newest versions of programs straight from their GitHub releases.\n\n")
	b.WriteString("Usage:\n  " + name + " <command> [arguments] [flags]\n\nCommands:\n")
	commands := allCommands()
	width := 0
	for _, c := range commands {
		width = max(width, len(c.name+" "+c.args))
	}
	for _, c := range commands {
		fmt.Fprintf(&b, "  %-*s  %s\n", width, strings.TrimSpace(c.name+" "+c.args), c.summary)
	}
	b.WriteString("\n" + flagsHelp)
	b.WriteString("\nRun '" + name + " <command> --help' for more about a command.\n")
	return b.String()
}

// help returns the help for c.
func (c command) help() string {
	return "Usage:\n  " + c.usageLine() + " [flags]\n\n" +
		strings.ToUpper(c.summary[:1]) + c.summary[1:] + ".\n\n" + flagsHelp
}
