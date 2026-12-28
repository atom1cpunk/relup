package main

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/store"
)

// cmdChange changes one of a program's settings, and installs nothing. That
// takes a person: a script gets exit 3.
func cmdChange(ctx context.Context, a *app, args []string) int {
	return a.withPrograms(ctx, args, func(r *updateRun, us []*updating) int {
		u := us[0]
		if u.out != outPending { // it failed
			return r.exit
		}
		p := u.p
		versions, pre := "installed", "not followed"
		if p.ReportOnly {
			versions = "only reported"
		}
		if p.Prereleases {
			pre = "followed"
		}
		type setting struct {
			text   string
			change func(context.Context, *updating) int
		}
		settings := []setting{
			{"The name in relup: " + p.Name, r.changeName},
			{"Pre-releases: " + pre, r.changePrereleases},
			{"New versions: " + versions, r.changeReportOnly},
		}
		if !u.fromPackage() {
			settings = append(settings, setting{"The command: " + p.CommandName(), r.changeCommand})
		}
		var texts []string
		for _, s := range settings {
			texts = append(texts, s.text)
		}
		i, err := a.choose(ctx, "Change what about "+p.Name+"?", texts)
		if code, done := a.answered(err); done {
			return code
		}
		return settings[i].change(ctx, u)
	})
}

// save saves a changed setting, and says what it means now.
func (r *updateRun) save(u *updating, change func(*store.Program), format string, args ...any) int {
	if err := r.changeProgram(r.lock, u.p.Name, change); err != nil {
		return r.fail("%v", err)
	}
	r.say(format+"\n", args...)
	return exitOK
}

func (r *updateRun) changePrereleases(_ context.Context, u *updating) int {
	follow, text := !u.p.Prereleases, "Pre-releases of %s are followed now."
	if !follow {
		text = "Pre-releases of %s aren't followed any more."
	}
	return r.save(u, func(p *store.Program) { p.Prereleases = follow }, text, u.p.Name)
}

// changeReportOnly turns installing new versions off, or on again: then also
// over what a program that updated itself has by now.
func (r *updateRun) changeReportOnly(_ context.Context, u *updating) int {
	only, text := !u.p.ReportOnly, "New versions of %s are only reported now."
	if !only {
		text = "New versions of %s are installed now."
	}
	itself := u.now.What == core.UpdatedItself
	return r.save(u, func(p *store.Program) { p.ReportOnly, p.KeepInstalling = only, !only && itself }, text, u.p.Name)
}

// fromPackage reports whether the program is, or will be, a package.
func (u *updating) fromPackage() bool {
	return u.have.Package != "" || !u.installed() && core.KindOfFile(u.p.FilePattern) == core.Package
}

// changeName changes what a program is called in relup. Its command and other
// files stay as they are.
func (r *updateRun) changeName(ctx context.Context, u *updating) int {
	answer, err := r.askName(ctx, u, func(string) string { return "" })
	if err == nil && answer == u.p.Name {
		r.say("Nothing changed.\n")
		return exitOK
	}
	if err == nil {
		err = r.in.Rename(ctx, u.p, answer)
	}
	if code, done := r.answered(err); done {
		return code
	}
	r.say("%s is now called %s in %s.\n", u.p.Name, answer, name)
	return exitOK
}

// changeCommand gives a program's command another name.
func (r *updateRun) changeCommand(ctx context.Context, u *updating) int {
	answer, err := r.askName(ctx, u, r.hiddenBy)
	inPlace := u.record.Command == "" || filepath.Base(u.record.Command) == answer
	if err == nil && answer == u.p.CommandName() && inPlace {
		r.say("Nothing changed.\n")
		return exitOK
	}
	if err == nil {
		err = r.in.RenameCommand(ctx, u.p, answer)
	}
	if code, done := r.answered(err); done {
		return code
	}
	r.say("The command of %s is now %s.\n", u.p.Name, answer)
	return exitOK
}

// askName asks for a name for u, or its command, until there's one that can
// be used. hides returns the command that a name would hide, or "".
func (r *updateRun) askName(ctx context.Context, u *updating, hides func(string) string) (string, error) {
	prompt := "New name: "
	for {
		answer, err := r.ask(ctx, prompt)
		if err == nil && answer == "" {
			err = errCancelled
		}
		if err != nil {
			return "", err
		}
		answer = strings.ToLower(answer)
		if err := core.CheckName(core.Others(r.cfg, u.p), answer, name); err != nil {
			prompt = fmt.Sprintf("%v. New name: ", err)
		} else if hidden := hides(answer); hidden != "" {
			prompt = fmt.Sprintf("That would hide %s. New name: ", hidden)
		} else {
			return answer, nil
		}
	}
}
