package main

import (
	"context"
	"strings"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/store"
)

// logShown is how many actions log shows.
const logShown = 10

// startLog starts this action's log with the user's request, whose arguments
// are args. The tokens relup knows of never reach it, nor do a link's password
// and what follows its "?".
func (a *app) startLog(request string, args []string) {
	a.log = store.NewLog(a.dirs, a.home, a.flags.debug, a.now, func(err error) {
		message(a.stderr, name+": "+safetext.Line(err.Error())+"\n")
	})
	a.log.Hide(strings.TrimSpace(a.getenv("GITHUB_TOKEN")))
	if token, err := store.ReadToken(a.dirs.TokenFile()); err == nil { // what's wrong with it is token's to say
		a.log.Hide(token)
	}
	for _, arg := range args {
		if i := strings.IndexByte(arg, '?'); i >= 0 && i+1 < len(arg) {
			a.log.Hide(arg[i:])
		}
		// "user:password@", with or without "https://" before it.
		if i := strings.LastIndexByte(arg, '@'); i >= 0 {
			user := arg[:i]
			if _, after, ok := strings.Cut(user, "://"); ok {
				user = after
			}
			if strings.Contains(user, ":") {
				a.log.Hide(user)
			}
		}
	}
	a.log.Asked(request)
	a.log.Debugf("version: %s %s", name, a.version)
}

func (a *app) finishLog(ctx context.Context, code int) {
	stop := ""
	if ctx.Err() != nil {
		stop = strings.TrimPrefix(context.Cause(ctx).Error(), "stopped by ")
	}
	a.log.Finished(stop, stopExitCode(ctx, code))
}

// logNote says where to read more about a failure, unless the package tool said
// everything itself.
func (a *app) logNote() {
	if a.toolSaid && !a.told {
		return
	}
	if a.log.Written() {
		message(a.stderr, "Log: "+a.shown(safetext.Line(a.dirs.LogFile()))+"\n")
	}
	if a.packageLog != "" {
		message(a.stderr, "The package tool's log: "+a.packageLog+"\n")
	}
}

// mistyped logs a command line relup can't read: only its command, "" when
// that isn't known, since one of its arguments may be a token.
func mistyped(e env, command string) {
	if e.root {
		return
	}
	a, err := newApp(e, globalFlags{})
	if err != nil {
		return
	}
	a.startLog(name+command+" (mistyped; the rest isn't logged)", nil)
	a.finishLog(context.Background(), exitUsage)
}

// cmdLog shows the last actions in the log, or everything about one program,
// which may be gone.
func cmdLog(_ context.Context, a *app, args []string) int {
	program := ""
	if len(args) > 0 {
		program = args[0]
		if cfg, err := a.loadConfig(); err == nil {
			if i, err := core.FindProgram(cfg, program); err == nil {
				program = cfg.Programs[i].Name
			}
		}
	}
	actions, err := store.ReadLog(a.dirs, program)
	switch {
	case err != nil:
		return a.fail("reading the log: %v", err)
	case len(actions) == 0 && program != "":
		return a.fail("the log has nothing about %s", program)
	case len(actions) == 0:
		a.say("Nothing is logged yet.\n")
		return exitOK
	case program == "":
		actions = actions[max(0, len(actions)-logShown):]
	}
	var b strings.Builder
	for i, lines := range actions {
		if i > 0 {
			b.WriteString("\n")
		}
		for _, line := range lines {
			b.WriteString(safetext.Line(line) + "\n")
		}
	}
	return output(a.stdout, a.stderr, b.String())
}
