package main

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/store"
)

// cmdWatch shows the watch list's news, or adds a project to it. Piped, each
// line has these fields, tab-separated, in this order: owner/repo, its newest
// release's tag, when that was published (RFC 3339), its page, and how many
// releases are new since the last look; "-" for none.
func cmdWatch(ctx context.Context, a *app, args []string) int {
	var want wanted
	if len(args) > 0 {
		var err error
		if want, err = parseWanted(strings.Join(args, " ")); err != nil {
			return a.fail("%v", err)
		}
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
	st, err := a.changingState(ctx, l)
	if code, done := a.answered(err); done {
		return code
	}
	if len(args) > 0 {
		return a.watch(ctx, l, cfg, want)
	}
	return a.showNews(ctx, l, cfg, st)
}

// watch puts a project on the watch list.
func (a *app) watch(ctx context.Context, l *store.Lock, cfg store.Config, want wanted) int {
	s, hasToken := a.session(true, 0)
	defer func() {
		if ctx.Err() == nil { // stopped: nothing more is said
			a.tokenNotes(s, hasToken)
		}
	}()
	repo, code, done := a.findRepo(ctx, s, want, "watching", func(words string) ([]core.Result, error) {
		repos, from, err := s.Search(ctx, words, core.MaxResults)
		if err == nil {
			err = from.Problem
		}
		var results []core.Result
		for _, r := range repos { // whether there's a file for this system doesn't matter here
			results = append(results, core.Result{Repo: r, HasFile: true})
		}
		return results, err
	})
	if done {
		return code
	}
	full := repo.Owner + "/" + repo.Name
	if i := slices.IndexFunc(cfg.Programs, func(p store.Program) bool { return p.RepoID == repo.ID }); i >= 0 {
		return a.fail("%s is one of your programs already, as %s: '%s check' shows its new versions", full, cfg.Programs[i].Name, name)
	}
	if isWatched(cfg, repo.ID) {
		return a.fail("%s is on the watch list already", full)
	}
	w := store.Watched{RepoID: repo.ID, Owner: repo.Owner, Repo: repo.Name}
	releases, _, from, err := s.Releases(ctx, repo.ID, 1)
	if err == nil {
		err = from.Problem
	}
	if ctx.Err() != nil {
		return exitFailure // stopped: main's exit code says how
	}
	if err != nil {
		return a.fail("watching needs GitHub: %v", err)
	}
	if final, pre := core.ReleaseKinds(releases); final && pre {
		w.Prereleases, err = a.confirm(ctx, full+" also publishes pre-releases. Show those too?")
		if code, done := a.answered(err); done {
			return code
		}
	}
	n, err := a.startWatching(ctx, l, s, w)
	if err != nil {
		return a.fail("%v", err)
	}
	latest := "it has no releases yet"
	if n.Latest.Tag != "" {
		latest = "its latest release is " + tagText(n.Latest) + ", " + a.date(n.Latest.Published)
	}
	a.say("Watching %s: %s.\n", full, latest)
	return exitOK
}

// startWatching saves w on the watch list; the releases it has now aren't
// news.
func (a *app) startWatching(ctx context.Context, l *store.Lock, s *github.Session, w store.Watched) (core.News, error) {
	n, err := core.LookAtProject(ctx, s, w, nil)
	if err != nil {
		return n, err
	}
	err = l.UpdateConfig(a.dirs, func(c *store.Config) error {
		c.Watched = append(c.Watched, w)
		return nil
	})
	if err != nil {
		return n, err
	}
	a.log.Printf("%s/%s: on the watch list from now on", w.Owner, w.Repo)
	return n, core.SaveSeen(l, a.dirs, []core.News{n})
}

func isWatched(c store.Config, repoID int64) bool {
	return slices.ContainsFunc(c.Watched, func(w store.Watched) bool { return w.RepoID == repoID })
}

// watchInstead ends an add of a project with no file for this system: it goes
// on the watch list, unless it has no releases, or another program of the same
// repository is tracked. It returns the exit code: nothing was installed.
func (a *app) watchInstead(ctx context.Context, l *store.Lock, s *github.Session, repo github.Repo) int {
	full := repo.Owner + "/" + repo.Name
	no := "no recent release of " + full + " has a file for this system"
	cfg, _, err := store.LoadConfig(a.dirs)
	if err != nil {
		return a.fail("%v", err)
	}
	releases, _, _, err := s.Releases(ctx, repo.ID, 1)
	if err != nil {
		return a.fail("%v", err)
	}
	switch {
	case len(releases) == 0:
		return a.fail("%s has no releases", full)
	case slices.ContainsFunc(cfg.Programs, func(p store.Program) bool { return p.RepoID == repo.ID }):
		return a.fail("%s", no)
	case isWatched(cfg, repo.ID):
		return a.fail("%s; it's on the watch list already", no)
	}
	if _, err := a.startWatching(ctx, l, s, store.Watched{RepoID: repo.ID, Owner: repo.Owner, Repo: repo.Name}); err != nil {
		return a.fail("%v", err)
	}
	return a.fail("%s. It's on the watch list now: '%s watch' shows its new releases", no, name)
}

// unwatchInstalled takes off the watch list what is installed as a program by
// now: a project is in one place only. It returns code, or exitFailure.
func (a *app) unwatchInstalled(ctx context.Context, code int) int {
	cfg, _, err := store.LoadConfig(a.dirs)
	if err != nil || len(cfg.Watched) == 0 || ctx.Err() != nil {
		return code // what's wrong with the file was said
	}
	st, _, err := store.LoadState(a.dirs)
	if err != nil {
		return code
	}
	for _, p := range cfg.Programs {
		if _, installed := st.Program(p); !installed || !isWatched(cfg, p.RepoID) {
			continue
		}
		l, err := a.lock(ctx)
		if err != nil {
			return a.fail("%v", err)
		}
		err = core.Unwatch(l, a.dirs, p.RepoID)
		_ = l.Release()
		if err != nil {
			return a.fail("%v", err)
		}
		a.log.Printf("%s/%s: off the watch list", p.Owner, p.Repo)
		a.say("%s/%s is off the watch list: '%s check' shows its new versions.\n", p.Owner, p.Repo, name)
	}
	return code
}

// showNews shows what's new of the watched projects, then the others' latest
// releases, and records what was shown.
func (a *app) showNews(ctx context.Context, l *store.Lock, cfg store.Config, st store.State) int {
	if len(cfg.Watched) == 0 {
		a.say("Nothing is watched yet: '%s watch <name | link | owner/repo>' adds a project.\n", name)
		return exitOK
	}
	s, hasToken := a.session(true, core.WatchAge)
	var news []core.News
	var problems []string
	oldest := a.now()
	for _, w := range cfg.Watched {
		var seen *store.WatchedState
		if i := slices.IndexFunc(st.Watched, func(ws store.WatchedState) bool { return ws.RepoID == w.RepoID }); i >= 0 {
			seen = &st.Watched[i]
		}
		n, err := core.LookAtProject(ctx, s, w, seen)
		if ctx.Err() != nil {
			return exitFailure // stopped: main's exit code says how
		}
		full := w.Owner + "/" + w.Repo
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", full, err))
			continue
		}
		if p := n.From.Problem; p != nil {
			problems = append(problems, fmt.Sprintf("%s: %v; shown from the answer saved %s", full, p, core.Age(a.now(), n.From.Saved)))
		} else if n.From.Saved.Before(oldest) {
			oldest = n.From.Saved
		}
		news = append(news, n)
	}
	slices.SortStableFunc(news, func(x, y core.News) int { return y.Latest.Published.Compare(x.Latest.Published) })
	if code := output(a.stdout, a.stderr, a.newsText(news)); code != exitOK {
		return code
	}
	if a.now().Sub(oldest) >= time.Minute {
		a.say("Checked %s.\n", core.Age(a.now(), oldest))
	}
	if err := core.SaveSeen(l, a.dirs, news); err != nil {
		return a.fail("%v", err)
	}
	code := a.problems(problems)
	a.tokenNotes(s, hasToken)
	return code
}

// newsText returns the watch list as it's shown.
func (a *app) newsText(news []core.News) string {
	var b strings.Builder
	if !a.terminal {
		for _, n := range news {
			row := []string{n.Project.Owner + "/" + n.Project.Repo, orNone(n.Latest.Tag), a.when(n.Latest.Published), n.Link(), strconv.Itoa(n.New)}
			b.WriteString(strings.Join(cleanCells([][]string{row})[0], "\t") + "\n")
		}
		return b.String()
	}
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	for _, isNew := range []bool{true, false} {
		title := "Nothing new:"
		if isNew {
			title = "New since you last looked:"
		}
		for _, n := range news {
			if n.New > 0 != isNew {
				continue
			}
			if title != "" {
				_, _ = fmt.Fprintln(w, title)
				title = ""
			}
			row := []string{"  " + n.Project.Owner + "/" + n.Project.Repo, "no releases yet", none}
			if n.Latest.Tag != "" {
				row[1], row[2] = tagText(n.Latest), a.date(n.Latest.Published)
			}
			if n.New > 1 {
				row[2] += fmt.Sprintf(", and %d more", n.New-1)
			}
			row = append(row, n.Link()) // last: a narrow terminal breaks it
			_, _ = fmt.Fprintln(w, strings.Join(cleanCells([][]string{row})[0], "\t"))
		}
	}
	_ = w.Flush()
	return b.String()
}

// tagText returns a release's tag, marked when it's a pre-release.
func tagText(r github.Release) string {
	if r.Prerelease {
		return r.Tag + " (pre-release)"
	}
	return r.Tag
}

// date shows a day: "30 December", with the year when it isn't this one.
func (a *app) date(t time.Time) string {
	t = t.Local()
	if t.Year() == a.now().Local().Year() {
		return t.Format("2 January")
	}
	return t.Format("2 January 2006")
}

// cmdUnwatch takes a project off the watch list.
func cmdUnwatch(ctx context.Context, a *app, args []string) int {
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	cfg, err := a.changingConfig(ctx, l)
	if code, done := a.answered(err); done {
		return code
	}
	if _, err := a.changingState(ctx, l); err != nil {
		code, _ := a.answered(err)
		return code
	}
	found := core.FindWatched(cfg, args[0])
	switch len(found) {
	case 0:
		return a.fail("%s isn't on the watch list", args[0])
	case 1:
	default:
		var names []string
		for _, w := range found {
			names = append(names, w.Owner+"/"+w.Repo)
		}
		return a.fail("%s is %d projects on the watch list: name one of %s", args[0], len(found), strings.Join(names, ", "))
	}
	if err := core.Unwatch(l, a.dirs, found[0].RepoID); err != nil {
		return a.fail("%v", err)
	}
	a.log.Printf("%s/%s: off the watch list", found[0].Owner, found[0].Repo)
	a.say("Stopped watching %s/%s.\n", found[0].Owner, found[0].Repo)
	return exitOK
}
