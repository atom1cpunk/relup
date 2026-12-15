package main

import (
	"flag"
	"io"
	"slices"
)

// globalFlags are the flags every command takes (GO-PLAN.md, 10a).
type globalFlags struct {
	yes     bool // answer yes to ordinary questions (9b)
	quiet   bool // only errors and the final summary
	noColor bool // no colour, as NO_COLOR
	debug   bool // the decision trace into the run's log (13c)
	help    bool
	version bool // relup's own version only
}

// addGlobalFlags registers the global flags in fs. Every command's flag set
// registers them through it, so they work before and after the command.
// They are all booleans: a flag with a value would need parseArgs to know
// which argument is the value.
func addGlobalFlags(fs *flag.FlagSet, g *globalFlags) {
	fs.BoolVar(&g.yes, "yes", false, "")
	fs.BoolVar(&g.quiet, "quiet", false, "")
	fs.BoolVar(&g.noColor, "no-color", false, "")
	fs.BoolVar(&g.debug, "debug", false, "")
	fs.BoolVar(&g.help, "help", false, "")
	fs.BoolVar(&g.help, "h", false, "")
	fs.BoolVar(&g.version, "version", false, "")
}

// parseArgs splits the command line into operands (the command and its
// arguments) and flags, which may come anywhere: "update --yes localsend" is
// "update localsend --yes". The arguments are split once at the first "--",
// before parsing: everything after it is an operand, even "--yes" or another
// "--". The flag package stops at the first operand and would itself swallow
// the "--", so parsing starts again after each operand.
func parseArgs(args []string) (operands []string, flags globalFlags, err error) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	addGlobalFlags(fs, &flags)

	before, after := args, []string(nil)
	if i := slices.Index(args, "--"); i >= 0 {
		before, after = args[:i], args[i+1:]
	}
	for {
		if err := fs.Parse(before); err != nil {
			return nil, globalFlags{}, err
		}
		before = fs.Args()
		if len(before) == 0 {
			break
		}
		operands = append(operands, before[0])
		before = before[1:]
	}
	return append(operands, after...), flags, nil
}
