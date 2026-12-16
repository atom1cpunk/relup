package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/store"
)

// cmdAdd adds a program from a github.com link or owner/repo (4a; the
// minimal add of phase 2: no search yet, no install). The product and the
// file are chosen by 4c and 4d; a question only when it's unclear, and
// without a person that's exit 3.
func cmdAdd(ctx context.Context, a *app, args []string) int {
	owner, repoName, ok := github.ParseRef(args[0])
	if !ok {
		return a.fail("%q isn't a github.com link or owner/repo (searching by name comes in a later version)", safetext.Line(args[0]))
	}
	t, _, err := a.target()
	if err != nil {
		return a.fail("%v", err)
	}
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	cfg, err := a.changingConfig(ctx, l)
	if code, done := a.answered(err); done {
		return code
	}

	s, _ := a.session(true, 0)
	repo, from, err := s.RepoByName(ctx, owner, repoName)
	if err == nil {
		err = offline(from)
	}
	var nf *github.NotFoundError
	switch {
	case ctx.Err() != nil:
		return exitFailure
	case errors.As(err, &nf):
		a.fail("%s/%s doesn't exist on GitHub", owner, repoName)
		if !a.person {
			return exitSkipped // with a person it would be a search (4a.4)
		}
		return exitFailure
	case err != nil:
		return a.fail("%v", err)
	}
	if repo.ID == selfRepoID {
		return a.fail("%s updates itself: run '%s self-update'", name, name)
	}
	full := repo.Owner + "/" + repo.Name

	releases, _, from, err := s.Releases(ctx, repo.ID, 1)
	if err == nil {
		err = offline(from)
	}
	if err != nil {
		return a.fail("%v", err)
	}
	products := core.Products(releases, t)
	var choosable []core.Product
	tracked := ""
	for _, p := range core.Choosable(products) {
		if as := trackedAs(cfg, repo.ID, p.Prefix); as != "" {
			tracked = as
			continue
		}
		choosable = append(choosable, p)
	}
	for _, p := range products {
		if p.Rolling && p.HasFile {
			a.say("%s also publishes %s (a rolling build, not supported)\n", full, safetext.Line(p.Name))
		}
	}
	var product core.Product
	switch len(choosable) {
	case 0:
		if tracked != "" {
			a.say("%s is already tracked as %s.\n", full, tracked)
			return exitOK
		}
		return a.fail("no recent release of %s has a file for this system", full)
	case 1:
		product = choosable[0]
	default:
		var names []string
		for _, p := range choosable {
			names = append(names, p.Name)
		}
		i, err := a.choose(ctx, full+" publishes several programs. Which one?", names)
		if code, done := a.answered(err); done {
			return code
		}
		product = choosable[i]
	}

	p := store.Program{RepoID: repo.ID, Owner: repo.Owner, Repo: repo.Name, Product: product.Prefix}
	for _, pr := range products {
		p.Prefixes = append(p.Prefixes, pr.Prefix)
	}
	if product.OnlyPrereleases {
		yes, err := a.confirm(ctx, safetext.Line(product.Name)+" has only pre-releases so far. Follow pre-releases?")
		if code, done := a.answered(err); done {
			return code
		}
		p.Prereleases = yes
	}

	search, err := core.FindRelease(ctx, s, repo.ID, core.ReleaseOptions{Prefix: p.Product, Prereleases: p.Prereleases}, core.Matcher(p, t))
	if err == nil {
		err = offline(search.From)
	}
	if err != nil {
		return a.fail("%v", err)
	}
	ch := search.Choice
	var summary string
	switch {
	case len(ch.Unclear) > 0:
		return a.fail("%s: versions %s and %s can't be compared", full, ch.Unclear[0].Version, ch.Unclear[1].Version)
	case !ch.Found() && !p.Prereleases && product.OnlyPrereleases:
		summary = "nothing to install until a release that isn't a pre-release"
	case !ch.Found():
		return a.fail("no release of %s has a file for this system", full)
	default:
		file := ch.Best.File.File
		if file == "" {
			i, err := a.choose(ctx, fmt.Sprintf("%s %s has several files for this system. Which one?", full, ch.Best.Version), ch.Best.File.Ask)
			if code, done := a.answered(err); done {
				return code
			}
			file = ch.Best.File.Ask[i]
		}
		p.FilePattern = core.FilePattern(file, ch.Best.Version, t)
		summary = fmt.Sprintf("%s, %s", ch.Best.Version, safetext.Line(file))
	}

	err = l.UpdateConfig(a.dirs, func(c *store.Config) error {
		if other := trackedAs(*c, p.RepoID, p.Product); other != "" {
			return fmt.Errorf("another %s run added it as %s", name, other)
		}
		p.Name = core.ProgramName(*c, repo, p.Product, len(choosable) > 1 || tracked != "")
		c.Programs = append(c.Programs, p)
		return nil
	})
	if err != nil {
		return a.fail("%v", err)
	}
	a.say("Added %s (%s): %s.\n", p.Name, full, summary)
	return exitOK
}

// trackedAs returns the name of the program tracking a repository's
// product, or "".
func trackedAs(c store.Config, repoID int64, product string) string {
	for _, p := range c.Programs {
		if p.RepoID == repoID && p.Product == product {
			return p.Name
		}
	}
	return ""
}

// offline returns why GitHub couldn't be asked, when an answer is a saved
// one: add needs GitHub's answer now (3b.4), never an old one.
func offline(from github.From) error {
	if from.Problem != nil {
		return fmt.Errorf("adding needs GitHub: %v", from.Problem)
	}
	return nil
}

// answered turns a question's error into the run's end: nobody to answer
// (exit 3), cancelled, or a failure. done is false when there's no error.
func (a *app) answered(err error) (code int, done bool) {
	switch {
	case err == nil:
		return exitOK, false
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return exitFailure, true // stopped: main's exit code says how
	case errors.Is(err, errNoPerson):
		message(a.stderr, name+": this needs a person to answer; run it in a terminal\n")
		return exitSkipped, true
	case errors.Is(err, errCancelled):
		a.say("Cancelled.\n")
		return exitOK, true
	}
	return a.fail("%v", err), true
}

// cmdRemove stops tracking a program (12a). Nothing relup installed exists
// yet in phase 2, so only its config entry goes; a confirmation first,
// whose default is no.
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
	i, err := core.FindProgram(cfg, args[0])
	if err != nil {
		return a.fail("%v", err)
	}
	p := cfg.Programs[i]
	yes, err := a.confirm(ctx, "Stop tracking "+p.Name+"?")
	if code, done := a.answered(err); done {
		return code
	}
	if !yes {
		a.say("Cancelled.\n")
		return exitOK
	}
	gone := false
	err = l.UpdateConfig(a.dirs, func(c *store.Config) error {
		before := len(c.Programs)
		c.Programs = removeProgram(c.Programs, p)
		gone = len(c.Programs) == before
		return nil
	})
	if err != nil {
		return a.fail("%v", err)
	}
	if gone {
		a.say("%s was already removed by another %s run.\n", p.Name, name)
		return exitOK
	}
	a.say("Stopped tracking %s.\n", p.Name)
	return exitOK
}

func removeProgram(ps []store.Program, p store.Program) []store.Program {
	var out []store.Program
	for _, q := range ps {
		if q.Name == p.Name && q.RepoID == p.RepoID && q.Product == p.Product {
			continue
		}
		out = append(out, q)
	}
	return out
}

// cmdToken sets or removes the GitHub token (3a): never from the command
// line; from the terminal without showing it, or from standard input for
// scripts.
func cmdToken(ctx context.Context, a *app, args []string) int {
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	path := a.dirs.TokenFile()
	if args[0] == "remove" {
		err := store.RemoveToken(path)
		if err != nil {
			return a.fail("%v", err)
		}
		a.say("Token removed.\n")
		return exitOK
	}
	var token string
	if a.person {
		message(a.stderr, "GitHub token (not shown): ")
		token, err = a.readSecret(ctx)
		message(a.stderr, "\n")
	} else {
		token, err = a.lineReader().ReadString('\n')
		if token != "" {
			err = nil
		}
	}
	if ctx.Err() != nil {
		return exitFailure // stopped: main's exit code says how; nothing saved
	}
	if err != nil {
		return a.fail("reading the token: %v", err)
	}
	if err := store.SaveToken(path, strings.TrimSpace(token)); err != nil {
		return a.fail("%v", err)
	}
	a.say("Token saved.\n")
	if strings.TrimSpace(a.getenv("GITHUB_TOKEN")) != "" {
		a.say("GITHUB_TOKEN is set, and wins over the saved token.\n")
	}
	return exitOK
}
