package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
)

// coreUI is the app as the core's UI.
type coreUI struct{ a *app }

func (u coreUI) Say(line string) { u.a.say("%s\n", line) }

func (u coreUI) Choose(ctx context.Context, question string, options []string) (int, error) {
	return u.a.choose(ctx, question, options)
}

// hiddenBy returns the path of the command that a command called command in
// ~/.local/bin would hide, or "".
func (a *app) hiddenBy(command string) string {
	for _, dir := range filepath.SplitList(a.getenv("PATH")) {
		if !filepath.IsAbs(dir) || filepath.Clean(dir) == a.dirs.Bin {
			continue
		}
		path := filepath.Join(dir, command)
		info, err := os.Stat(path) //nolint:gosec // G703: only looked at, in the user's own PATH; the name is checked by core.CheckName
		if err == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
			return path
		}
	}
	return ""
}

// commandName returns the name a single file is installed under: programName,
// unless it would hide a command that's there already. Then a person chooses
// another name, or that relup only reports new versions, which is also what
// happens with nobody to ask.
func (a *app) commandName(ctx context.Context, cfg store.Config, programName string) (chosen string, reportOnly bool, err error) {
	hidden := a.hiddenBy(programName)
	if hidden == "" {
		return programName, false, nil
	}
	a.log.For(programName).Printf("would hide %s", hidden)
	const report = "Only report new versions"
	question := fmt.Sprintf("%s is already installed as %s, which relup can't update.", programName, hidden)
	if !a.person || a.flags.yes {
		a.log.For(programName).Printf("new versions will only be reported")
		a.say("%s %s.\n", question, report)
		return programName, true, nil
	}
	i, err := a.choose(ctx, question, []string{report, "Install this one too, under another name"})
	if err != nil || i == 0 {
		return programName, true, err
	}
	prompt := "Name: "
	for {
		answer, err := a.ask(ctx, prompt)
		if err != nil {
			return "", false, err
		}
		if answer == "" {
			return "", false, errCancelled
		}
		answer = strings.ToLower(answer)
		if err := core.CheckName(cfg, answer, name); err != nil {
			prompt = fmt.Sprintf("%v. Name: ", err)
		} else if hidden := a.hiddenBy(answer); hidden != "" {
			prompt = fmt.Sprintf("That would hide %s. Name: ", hidden)
		} else {
			return answer, false, nil
		}
	}
}

// installer returns the core's installer for this run.
func (a *app) installer(l *store.Lock, sys *system.System) (*core.Installer, error) {
	in, err := core.NewInstaller(l, a.dirs, sys, coreUI{a}, a.goarch, a.now())
	if err != nil {
		return nil, err
	}
	in.Terminal = system.Terminal{In: a.stdin, Out: a.stderr}
	for _, v := range []string{"TERM", "COLORTERM", "LANG", "LC_ALL", "LC_MESSAGES"} {
		if value := a.getenv(v); value != "" {
			in.Terminal.Env = append(in.Terminal.Env, v+"="+value)
		}
	}
	return in, nil
}

// addFile adds a program that is a single file or an archive, and installs
// it. An archive is downloaded before the program is named and saved: only
// then is it known what its program is called.
func (a *app) addFile(ctx context.Context, l *store.Lock, s *github.Session, cfg store.Config, sys *system.System, p store.Program, n newProgram) (code int) {
	in, err := a.installer(l, sys)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() {
		if err := in.Close(); err != nil {
			code = a.fail("%v", err)
		}
	}()
	var ready core.Ready
	own := core.NameInFile(n.asset.Name, n.repo.Name)
	archive, provisional := core.KindOfFile(n.asset.Name) == core.Archive, ""
	if archive {
		p.Name, _ = core.ProgramName(cfg, own, n.repo, p.Product, n.several, name)
		provisional = p.Name
		if ready, code = a.prepare(ctx, in, s, p, n.best, n.asset); code != exitOK || ready.Program == "" {
			return code
		}
		own, p.Inside = core.NameInArchive(ready.Program), ready.Chosen
	}

	p.Name, err = a.programName(ctx, cfg, n, own, p.Product)
	if code, done := a.answered(err); done {
		return code
	}
	p.Name, p.ReportOnly, err = a.commandName(ctx, cfg, p.Name)
	if code, done := a.answered(err); done {
		return code
	}
	if archive && p.Name != provisional {
		a.log.For(provisional).Called(p.Name)
	}
	if inside := core.NameInArchive(ready.Program); archive && p.Inside == "" && p.Name != inside {
		p.Inside = inside // so updates find it in its archive
	}
	if code := a.track(l, p, n); code != exitOK || p.ReportOnly {
		return code
	}

	there, err := in.FindExisting(ctx, p, n.recent)
	if ctx.Err() != nil {
		return exitFailure
	}
	if err != nil {
		return a.fail("%v", err)
	}
	if there.From.Version != "" {
		if err := in.Adopt(p, there.From); err != nil {
			return a.fail("%v", err)
		}
		a.say("%s %s is already installed; %s updates it from now on.\n", p.Name, there.From.Version, name)
		if !there.From.OlderThan(n.best) {
			if there.From.Release.ID != n.best.Release.ID {
				a.say("It's newer than %s, so it stays.\n", n.best.Version)
			}
			return exitOK
		}
	}
	if there.Found && there.From.Version == "" {
		if replace, code := a.mayReplace(ctx, filepath.Join(a.dirs.Bin, p.Name)); !replace {
			return code
		}
	}
	if !archive {
		if ready, code = a.prepare(ctx, in, s, p, n.best, n.asset); code != exitOK || ready.Program == "" {
			return code
		}
	}
	if ok, code := a.getNeeded(ctx, in, []store.Program{p}, []core.Ready{ready}); !ok {
		return code
	}
	installed, code := a.place(ctx, l, in, p, n, ready)
	if installed {
		a.pathNote()
	}
	return code
}

// mayReplace asks a person whether a file relup doesn't know may be
// replaced; code is the exit code when it may not.
func (a *app) mayReplace(ctx context.Context, path string) (replace bool, code int) {
	if !a.person {
		a.tell("%s is there already, and replacing it needs a person to confirm it", path)
		return false, exitSkipped
	}
	yes, err := a.confirmAlways(ctx, path+" is there already, and isn't from a recent release. Replace it?")
	if code, done := a.answered(err); done {
		return false, code
	}
	if !yes {
		a.say("Not installed.\n")
	}
	return yes, exitOK
}

// prepare downloads and checks a release of a program. The Ready program is
// empty when the run ends here, with code.
func (a *app) prepare(ctx context.Context, in *core.Installer, s *github.Session, p store.Program, c core.Candidate, asset github.Asset) (core.Ready, int) {
	a.say("Downloading %s (%s)…\n", safetext.Line(asset.Name), sizeText(asset.Size))
	ready, err := in.Prepare(ctx, s, p, c, asset)
	if ctx.Err() != nil {
		return core.Ready{}, exitFailure // stopped: main's exit code says how
	}
	if code, done := a.answered(err); done {
		return core.Ready{}, code
	}
	return ready, exitOK
}

// getNeeded offers to install the packages that programs need to start: ready
// is what was prepared for each. Without them no program is installed: ok is
// false then, and code is the exit code.
func (a *app) getNeeded(ctx context.Context, in *core.Installer, programs []store.Program, ready []core.Ready) (ok bool, code int) {
	var need []store.Program
	var names, needs []string
	for i, r := range ready {
		if len(r.Needs) > 0 {
			need, names, needs = append(need, programs[i]), append(names, programs[i].Name+" "+r.Version()), r.Needs
		}
	}
	if len(need) == 0 {
		return true, exitOK
	}
	verb, not, they, noun, them := "needs", "wasn't", "it needs", "the package ", "it"
	if len(need) > 1 {
		verb, not, they = "need", "weren't", "they need"
	}
	if len(needs) > 1 {
		noun, them = "the packages ", "them"
	}
	who, what := strings.Join(names, " and "), noun+strings.Join(needs, " and ")
	if !a.person {
		a.tell("%s %s %s to start, and installing %s needs a person; run it in a terminal", who, verb, what, them)
		return false, exitSkipped
	}
	yes, err := a.confirm(ctx, fmt.Sprintf("%s %s %s to start. Install %s?", who, verb, what, them))
	if code, done := a.answered(err); done {
		return false, code
	}
	if !yes {
		a.say("%s %s installed: %s %s.\n", who, not, they, what)
		return false, exitOK
	}
	if err := in.InstallNeeded(ctx, need, needs); err != nil {
		if ctx.Err() == nil {
			a.packageLog = in.PackageLog()
			a.fail("%s %s installed: %s %s: %v", who, not, they, what, err)
		}
		return false, exitFailure
	}
	return ctx.Err() == nil, exitFailure
}

// askMenu asks whether a graphical program gets a menu entry, unless p has the
// answer already, and sets it in p. done is true when the run ends here, with
// code.
func (a *app) askMenu(ctx context.Context, p *store.Program, ready core.Ready) (code int, done bool) {
	if !ready.Graphical || p.Menu != "" || !a.person && !a.flags.yes {
		return exitOK, false
	}
	yes, err := a.confirm(ctx, fmt.Sprintf("Add %s to the applications menu?", p.Name))
	if code, done := a.answered(err); done {
		return code, true
	}
	p.Menu = core.MenuNo
	if yes {
		p.Menu = core.MenuYes
	}
	return exitOK, false
}

// place offers a graphical program's menu entry, once, and puts the program
// in place. installed is false when the run ends before that, with code.
func (a *app) place(ctx context.Context, l *store.Lock, in *core.Installer, p store.Program, n newProgram, ready core.Ready) (installed bool, code int) {
	asked := p.Menu
	if code, done := a.askMenu(ctx, &p, ready); done {
		return false, code
	}
	if p.Menu != asked {
		if err := a.changeProgram(l, p.Name, func(q *store.Program) { q.Menu = p.Menu }); err != nil {
			return false, a.fail("%v", err)
		}
	}
	command, err := in.Place(ctx, p, ready)
	if err != nil {
		if ctx.Err() != nil && command == "" {
			return false, exitFailure
		}
		return command != "", a.fail("%v", err)
	}
	a.sayInstalled(p, n, "as "+command)
	return true, exitOK
}

// sayInstalled says what was installed, and where, or what it replaces.
func (a *app) sayInstalled(p store.Program, n newProgram, where string) {
	digest := ""
	if n.asset.Digest == "" {
		digest = " (no digest)"
	}
	if n.from != "" && core.SameVersion(n.from, n.best.Version) {
		a.say("Reinstalled %s %s from %s%s.\n", p.Name, n.best.Version, safetext.Line(n.asset.Name), digest)
		return
	}
	if n.from != "" && (core.Candidate{Version: n.best.Version}).OlderThan(core.Candidate{Version: n.from}) {
		a.say("Installed %s %s in place of %s%s.\n", p.Name, n.best.Version, n.from, digest)
		return
	}
	if n.from != "" {
		a.say("Updated %s from %s to %s%s.\n", p.Name, n.from, n.best.Version, digest)
		return
	}
	a.say("Installed %s %s %s%s.\n", p.Name, n.best.Version, where, digest)
}

// pathNote says when the shell doesn't look in ~/.local/bin.
func (a *app) pathNote() {
	if !slices.ContainsFunc(filepath.SplitList(a.getenv("PATH")), func(dir string) bool { return filepath.Clean(dir) == a.dirs.Bin }) {
		a.say("%s isn't in your PATH, so your shell won't find it by name.\n", a.dirs.Bin)
	}
}

// sizeText shows a file's size.
func sizeText(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
