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
	const report = "Only report new versions"
	question := fmt.Sprintf("%s is already installed as %s, which relup can't update.", programName, hidden)
	if !a.person || a.flags.yes {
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

// offerInstall offers to install the newest release of a program that was
// just added, a single file or an archive. A copy of one of its releases
// that's there already is recorded first, as the installed version.
func (a *app) offerInstall(ctx context.Context, l *store.Lock, s *github.Session, p store.Program, c core.Candidate, asset github.Asset, releases []github.Release) (code int) {
	in, err := core.NewInstaller(l, a.dirs, coreUI{a}, a.goarch, a.now())
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() {
		if err := in.Close(); err != nil {
			code = a.fail("%v", err)
		}
	}()
	there, err := in.FindExisting(ctx, p, releases)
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
		if there.From.Release.ID == c.Release.ID {
			return exitOK
		}
	}
	yes, err := a.confirm(ctx, fmt.Sprintf("Install %s %s now?", p.Name, c.Version))
	if code, done := a.answered(err); done {
		return code
	}
	if !yes {
		return exitOK
	}
	if there.Found && there.From.Version == "" {
		path := filepath.Join(a.dirs.Bin, p.Name)
		if !a.person {
			message(a.stderr, fmt.Sprintf("%s: %s is there already, and replacing it needs a person to confirm it\n", name, path))
			return exitSkipped
		}
		yes, err := a.confirmAlways(ctx, path+" is there already, and isn't from a recent release. Replace it?")
		if code, done := a.answered(err); done {
			return code
		}
		if !yes {
			a.say("Not installed.\n")
			return exitOK
		}
	}
	return a.install(ctx, in, s, p, c, asset)
}

// install downloads, checks and installs a release of a program.
func (a *app) install(ctx context.Context, in *core.Installer, s *github.Session, p store.Program, c core.Candidate, asset github.Asset) int {
	a.say("Downloading %s (%s)…\n", safetext.Line(asset.Name), sizeText(asset.Size))
	ready, err := in.Prepare(ctx, s, p, c, asset)
	if ctx.Err() != nil {
		return exitFailure // stopped: main's exit code says how
	}
	if code, done := a.answered(err); done {
		return code
	}
	command, err := in.Place(ctx, ready)
	if err != nil {
		if ctx.Err() != nil && command == "" {
			return exitFailure
		}
		return a.fail("%v", err)
	}
	digest := ""
	if asset.Digest == "" {
		digest = " (no digest)"
	}
	a.say("Installed %s %s as %s%s.\n", p.Name, c.Version, command, digest)
	if !slices.Contains(filepath.SplitList(a.getenv("PATH")), a.dirs.Bin) {
		a.say("%s isn't in your PATH, so your shell won't find it by name.\n", a.dirs.Bin)
	}
	return exitOK
}

// sizeText shows a file's size.
func sizeText(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", (n+1023)>>10)
	}
	return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
}
