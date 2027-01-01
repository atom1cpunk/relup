package main

import (
	"context"
	"errors"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/store"
)

// cmdRemove uninstalls a program, or only stops tracking it: the user
// chooses, and --yes uninstalls. A program that isn't installed is only
// tracked, so that's all there is to ask about. A script needs --yes, or it
// stops with exit 3.
func cmdRemove(ctx context.Context, a *app, args []string) int {
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	cfg, err := a.changingConfig(ctx, l)
	if code, done := a.answered(err); done {
		return code
	}
	st, err := a.changingState(ctx, l) // stops for a newer or damaged file before the question
	if code, done := a.answered(err); done {
		return code
	}
	i, err := core.FindProgram(cfg, args[0])
	if err != nil {
		return a.fail("%v", err)
	}
	p := cfg.Programs[i]
	if !a.person && !a.flags.yes {
		a.tell("removing needs a person to confirm it, or --yes")
		return exitSkipped
	}
	_, sys, err := a.target()
	if err != nil {
		return a.fail("%v", err)
	}
	have, _ := st.Program(p)
	if have.Package != "" {
		if have, err = core.InstalledNow(ctx, a.log, sys, st, p); err == nil {
			err = core.RecordChanged(l, a.dirs, st, p, have)
		}
		if err != nil {
			return a.fail("%v", err)
		}
		if have.Package == "" {
			record, _ := st.Program(p)
			half, err := core.HalfInstalled(ctx, sys, record)
			if err != nil {
				return a.fail("%v", err)
			}
			if half {
				have = record
			}
		}
	}

	if have.Package == "" && have.Command == "" {
		question := p.Name + " isn't installed. Stop tracking it?"
		if p.ReportOnly { // it may be, but not by relup
			question = "Stop tracking " + p.Name + "?"
		}
		yes, err := a.confirm(ctx, question)
		if code, done := a.answered(err); done {
			return code
		}
		if !yes {
			a.say("Cancelled.\n")
			return exitOK
		}
		return a.stopTracking(l, p, have)
	}
	if !a.flags.yes {
		i, err := a.choose(ctx, "Remove "+p.Name+"?", []string{"Uninstall it", "Stop tracking it (the program stays)"})
		if code, done := a.answered(err); done {
			return code
		}
		if i == 1 {
			return a.stopTracking(l, p, have)
		}
	}
	if have.Package != "" && !a.person {
		a.tell("removing the package of %s needs a person; run it in a terminal", p.Name)
		return exitSkipped
	}
	in, err := a.installer(l, sys)
	if err != nil {
		return a.fail("%v", err)
	}
	err = in.Uninstall(ctx, p, have)
	if closeErr := in.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		if ctx.Err() != nil && errors.Is(err, context.Cause(ctx)) {
			return exitFailure // stopped: main's exit code says how
		}
		if have.Package != "" {
			return a.toolFailed(err, sys.PackageLog())
		}
		return a.fail("%s: %v", p.Name, err)
	}
	a.say("Uninstalled %s.\n", p.Name)
	return exitOK
}

// stopTracking forgets a program and says where it still is.
func (a *app) stopTracking(l *store.Lock, p store.Program, have store.ProgramState) int {
	gone, err := core.Untrack(l, a.dirs, p)
	if err != nil {
		return a.fail("%v", err)
	}
	if gone {
		a.say("%s was already removed by another %s run.\n", p.Name, name)
		return exitOK
	}
	a.say("Stopped tracking %s.\n", p.Name)
	switch {
	case have.Package != "":
		a.say("The package %s is still installed.\n", have.Package)
	case have.Command != "":
		a.say("The program is still at %s.\n", have.Command)
	}
	return exitOK
}
