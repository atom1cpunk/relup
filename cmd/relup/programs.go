package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/system"
)

// none is shown for a field with no value.
const none = "-"

func orNone(s string) string {
	if s == "" {
		return none
	}
	return s
}

// table writes rows: aligned under a header in a terminal; otherwise one
// tab-separated line per row, no header. Every cell is cleaned: much of it
// comes from GitHub.
func (a *app) table(header []string, rows [][]string) int {
	rows = cleanCells(rows)
	var b strings.Builder
	if !a.terminal {
		for _, r := range rows {
			b.WriteString(strings.Join(r, "\t") + "\n")
		}
		return output(a.stdout, a.stderr, b.String())
	}
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	for _, r := range append([][]string{header}, rows...) {
		_, _ = fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	_ = w.Flush()
	return output(a.stdout, a.stderr, b.String())
}

// byName returns the programs in the order they are shown and updated in.
func byName(programs []store.Program) []store.Program {
	return slices.SortedFunc(slices.Values(programs), func(p, q store.Program) int { return strings.Compare(p.Name, q.Name) })
}

// programs reads the tracked programs, sorted by name, saying how to add one when there
// are none.
func (a *app) programs() (store.Config, bool, int) {
	cfg, err := a.loadConfig()
	if err != nil {
		return cfg, false, a.fail("%v", err)
	}
	if len(cfg.Programs) == 0 {
		a.say("No programs yet: add one with '%s add <name | link | owner/repo>'.\n", name)
		return cfg, false, exitOK
	}
	cfg.Programs = byName(cfg.Programs)
	return cfg, true, exitOK
}

// cmdList shows the tracked programs without asking GitHub: the
// newest version from the last check. Piped, each line has these fields,
// tab-separated, in this order: name, owner/repo, installed version, newest
// version, when GitHub last confirmed it (RFC 3339); "-" for none. A saved
// answer that can't be read shows "-", is named on stderr, and gives exit 1;
// the others are still shown.
func cmdList(ctx context.Context, a *app, _ []string) int {
	cfg, ok, code := a.programs()
	if !ok {
		return code
	}
	t, sys, err := a.target()
	if err != nil {
		return a.fail("%v", err)
	}
	st, err := a.loadState()
	if err != nil {
		return a.fail("%v", err)
	}
	s, _ := a.session(false, 0)
	var rows [][]string
	var problems []string
	for _, p := range cfg.Programs {
		installed, err := a.shownNow(ctx, sys, st, p)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", p.Name, err))
		}
		c, err := core.CheckProgram(ctx, s, p, t, installed)
		newest, checked := none, none
		if err == nil && c.Search.Choice.Found() {
			newest = c.Search.Choice.Best.Version
		}
		if err == nil {
			checked = a.when(c.Search.From.Saved)
		} else if !errors.Is(err, github.ErrNotChecked) {
			problems = append(problems, fmt.Sprintf("%s: %v", p.Name, err))
		}
		rows = append(rows, []string{p.Name, p.Owner + "/" + p.Repo, orNone(c.Installed), newest, checked})
	}
	if code := a.table([]string{"PROGRAM", "REPOSITORY", "INSTALLED", "NEWEST", "CHECKED"}, rows); code != exitOK {
		return code
	}
	return a.problems(problems)
}

// shownNow is core.InstalledNow for showing: a program that updated itself has
// no version, only the digest that core.CheckProgram finds it by.
func (a *app) shownNow(ctx context.Context, sys *system.System, st store.State, p store.Program) (store.ProgramState, error) {
	have, err := core.InstalledNow(ctx, nil, sys, st, p)
	if err != nil {
		return have, err
	}
	now, err := core.LookAt(ctx, a.dirs, p, have)
	return now.Shown(have), err
}

// problems reports what went wrong for single programs, after the output,
// even under --quiet, and returns the exit code: exitFailure when there's
// any (the summary says what failed).
func (a *app) problems(problems []string) int {
	for _, p := range problems {
		a.tell("%s", p)
	}
	if len(problems) > 0 {
		return exitFailure
	}
	return exitOK
}

// when shows a time: its age in a terminal, RFC 3339 for scripts.
func (a *app) when(t time.Time) string {
	if t.IsZero() {
		return none
	}
	if a.terminal {
		return core.Age(a.now(), t)
	}
	return t.UTC().Format(time.RFC3339)
}

// cmdCheck asks GitHub what's new for every program and changes nothing.
// Exit 4 when an update is available, 1 when a program couldn't be checked
// (offline, the rate limit, a repository gone). Piped, each line has these
// fields, tab-separated, in this order: name, installed version, newest
// version, status (update, pinned, current, unknown, none, unclear, failed); each
// program that couldn't be checked is named on stderr with why, and the age
// of the saved answer shown.
func cmdCheck(ctx context.Context, a *app, _ []string) int {
	cfg, ok, code := a.programs()
	if !ok {
		return code
	}
	t, sys, err := a.target()
	if err != nil {
		return a.fail("%v", err)
	}
	st, err := a.loadState()
	if err != nil {
		return a.fail("%v", err)
	}
	s, hasToken := a.session(true, 0)
	var rows [][]string
	var notes, problems []string
	exit := exitOK
	for _, p := range cfg.Programs {
		installed, err := a.shownNow(ctx, sys, st, p)
		if err != nil {
			exit = combineExit(exit, exitFailure)
			problems = append(problems, fmt.Sprintf("%s: %v", p.Name, err))
		}
		c, err := core.CheckProgram(ctx, s, p, t, installed)
		if ctx.Err() != nil {
			return exitFailure // stopped: main's exit code says how
		}
		status, word := checkStatus(c, err, a.now())
		if err != nil || c.Search.From.Problem != nil {
			exit = combineExit(exit, exitFailure)
		} else if c.Update && p.Pinned == "" {
			exit = combineExit(exit, exitUpdates)
		}
		newest := none
		if v := c.Search.Choice.Best.Version; v != "" {
			newest = v
		}
		if a.terminal {
			rows = append(rows, []string{p.Name, orNone(c.Installed), newest, status})
			if err != nil || c.Search.From.Problem != nil {
				a.log.Told(p.Name + ": " + status)
			}
		} else {
			rows = append(rows, []string{p.Name, orNone(c.Installed), newest, word})
			// The table's status says this in a terminal.
			if err != nil {
				problems = append(problems, p.Name+": "+status)
			} else if prob := c.Search.From.Problem; prob != nil {
				problems = append(problems, fmt.Sprintf("%s: %v; shown from the answer saved %s", p.Name, prob, core.Age(a.now(), c.Search.From.Saved)))
			}
		}
		notes = append(notes, checkNotes(a, c)...)
	}
	if code := a.table([]string{"PROGRAM", "INSTALLED", "NEWEST", "STATUS"}, rows); code != exitOK {
		return code
	}
	for _, n := range notes {
		a.say("%s\n", n)
	}
	a.problems(problems) // exit already counts them
	a.tokenNotes(s, hasToken)
	if exit != exitFailure { // GitHub answered
		a.selfNote(ctx)
	}
	return exit
}

// checkStatus returns a program's status for a person and for scripts.
func checkStatus(c core.Check, err error, now time.Time) (string, string) {
	var nf *github.NotFoundError
	var rl *github.RateLimitError
	var un *github.UnavailableError
	switch {
	case errors.As(err, &nf):
		return "the repository is gone from GitHub", "failed"
	case errors.As(err, &rl):
		return rl.Error(), "failed"
	case errors.As(err, &un):
		return un.Error(), "failed"
	case err != nil:
		return safetext.Line(err.Error()), "failed"
	}
	ch := c.Search.Choice
	var status, word string
	switch {
	case !ch.Found() && c.Search.GaveUp:
		status, word = fmt.Sprintf("no file for this system in the last %d releases", core.MaxPages*github.PerPage), "none"
	case !ch.Found():
		status, word = "no release with a file for this system", "none"
	case c.Program.Pinned != "":
		status, word = "pinned at "+c.Program.Pinned, "pinned"
	case c.SelfUpdated && c.Installed == "":
		status, word = "updates itself", "unknown"
	case c.Update && c.Program.ReportOnly:
		status, word = "new version on GitHub, only reported", "update"
	case c.Update && ch.Best.File.Renamed:
		status, word = "update available, its file has a new name", "update"
	case c.Update:
		status, word = "update available", "update"
	case c.CantCompare:
		status, word = "versions can't be compared", "unclear"
	case c.InstalledNewer:
		status, word = "installed version is newer; never downgraded", "current"
	case c.Installed == "":
		status, word = "installed version unknown", "unknown"
	default:
		status, word = "up to date", "current"
	}
	if p := c.Search.From.Problem; p != nil {
		status += fmt.Sprintf(" (saved answer, %s; %v)", core.Age(now, c.Search.From.Saved), p)
	}
	return status, word
}

// checkNotes returns the one-line notes about a program: never questions.
func checkNotes(a *app, c core.Check) []string {
	var notes []string
	p := c.Program.Name
	if c.MovedTo != "" {
		notes = append(notes, fmt.Sprintf("%s: the repository is now %s (was %s/%s)", p, safetext.Line(c.MovedTo), c.Program.Owner, c.Program.Repo))
	}
	if r := c.RenamedProduct; r != nil {
		notes = append(notes, fmt.Sprintf("%s: no release since %s; the repository now also publishes %q", p, r.First.Format("January 2006"), safetext.Line(r.Name)))
	}
	if c.Misses >= core.MissRun && c.Search.Choice.Found() {
		notes = append(notes, fmt.Sprintf("%s: no matching file in the last %d releases", p, c.Misses))
	}
	if r := c.Search.Choice.Reset; r != nil {
		notes = append(notes, fmt.Sprintf("%s: %s was published %s, after %s: the version numbers may have been reset", p, r.Version, a.when(r.Release.Published), c.Search.Choice.Best.Version))
	}
	return notes
}

// cmdInfo shows everything about one program, or without one, the system
// check.
func cmdInfo(ctx context.Context, a *app, args []string) int {
	if len(args) == 0 {
		return a.systemInfo()
	}
	cfg, err := a.loadConfig()
	if err != nil {
		return a.fail("%v", err)
	}
	i, err := core.FindProgram(cfg, args[0])
	if err != nil {
		return a.fail("%v", err)
	}
	p := cfg.Programs[i]
	st, err := a.loadState()
	if err != nil {
		return a.fail("%v", err)
	}
	product := p.Product
	if product == "" {
		product = "plain version tags"
	}
	file := p.FilePattern
	if file == "" {
		file = "chosen at each check"
	}
	rows := [][]string{
		{"Program", p.Name},
		{"Repository", fmt.Sprintf("%s/%s (GitHub ID %d)", p.Owner, p.Repo, p.RepoID)},
		{"Product", product},
		{"Pre-releases", yesNo(p.Prereleases)},
		{"File", file},
		{"Only report new versions", yesNo(p.ReportOnly)},
		{"Pinned", cmp.Or(p.Pinned, "no")},
		{"Skipped", cmp.Or(strings.Join(p.Skipped, ", "), "none")},
	}
	_, sys, err := a.target()
	if err != nil {
		return a.fail("%v", err)
	}
	in, err := a.shownNow(ctx, sys, st, p)
	if err != nil {
		return a.fail("%v", err)
	}
	rec, _ := st.Program(p) // its files, those of a program that is gone too
	if in.Version == "" {
		installed := "unknown"
		if in.Name != "" {
			installed = "updated itself since " + rec.Version
		}
		return a.pairs(append(append(rows, []string{"Installed", installed}), fileRows(rec)...))
	}
	digest := "matches GitHub's digest"
	if in.NoDigest {
		digest = "no digest"
	}
	installed := in.Version
	if !in.Installed.IsZero() {
		installed += ", " + a.when(in.Installed)
	}
	rows = append(rows, []string{"Installed", installed})
	if in.SHA256 != "" {
		rows = append(rows, []string{"Download", digest})
	}
	if in.Package != "" {
		rows = append(rows, []string{"Package", in.Package + " " + in.PackageVersion})
		pkgs, err := sys.Installed(ctx, in.Package)
		if err != nil {
			return a.fail("%v", err)
		}
		i := slices.IndexFunc(pkgs, func(p system.Package) bool { return p.Version == in.PackageVersion })
		if i >= 0 {
			if origin := sys.Origin(ctx, pkgs[i]); origin != "" {
				rows = append(rows, []string{"Installed by", strings.TrimPrefix(origin, "by ")})
			}
		}
	}
	return a.pairs(append(rows, fileRows(rec)...))
}

// fileRows names every file and folder relup manages for a program.
func fileRows(st store.ProgramState) [][]string {
	var rows [][]string
	add := func(what, path string) {
		if path != "" {
			rows = append(rows, []string{what, path})
		}
	}
	folder := func(what string, f store.Folder) {
		if f.Path != "" {
			add(what, fmt.Sprintf("%s (%d files)", f.Path, len(f.Files)))
		}
	}
	add("Command", st.Command)
	folder("Folder", st.Folder)
	for _, f := range st.Old {
		folder("Earlier folder", f)
	}
	add("Menu entry", st.Menu.Path)
	add("Icon", st.Menu.Icon)
	return rows
}

// systemInfo shows the system check: what relup found about this system.
func (a *app) systemInfo() int {
	_, sys, err := a.target()
	if err != nil {
		return a.fail("%v", err)
	}
	token := "none ('" + name + " token set' raises GitHub's limit)"
	switch {
	case a.tokenFromEnv():
		token = "from GITHUB_TOKEN" //nolint:gosec // G101: where the token came from, not a token
	default:
		_, err := store.ReadToken(a.dirs.TokenFile())
		var tfe *store.TokenFileError
		switch {
		case err == nil:
			token = "saved"
		case errors.As(err, &tfe):
			token = fmt.Sprintf("not used: %s %s (%s)", tfe.Path, tfe.Problem, tfe.Fix)
		case !errors.Is(err, os.ErrNotExist):
			token = fmt.Sprintf("not used: %v", err)
		}
	}
	formatText := sys.Format.String()
	if formatText == "none" {
		formatText = "none: single files only"
	}
	return a.pairs([][]string{
		{"System", safetext.Line(sys.OS.PrettyName)},
		{"Packages", formatText},
		{"Processor", sys.Arch},
		{"GitHub token", token},
		{"Settings", a.dirs.Config},
		{"Records", a.dirs.State},
		{"Cache", a.dirs.Cache},
		{"Log", a.dirs.LogFile()},
	})
}

// pairs writes name and value pairs: aligned in a terminal, tab-separated
// otherwise. Values are cleaned, as in table.
func (a *app) pairs(rows [][]string) int {
	rows = cleanCells(rows)
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	sep := "\t"
	for _, r := range rows {
		if a.terminal {
			_, _ = fmt.Fprintln(w, r[0]+":"+sep+a.shown(r[1]))
		} else {
			b.WriteString(r[0] + "\t" + r[1] + "\n")
		}
	}
	_ = w.Flush()
	return output(a.stdout, a.stderr, b.String())
}

// cleanCells returns rows with every cell made safe for one line.
func cleanCells(rows [][]string) [][]string {
	out := make([][]string, len(rows))
	for i, r := range rows {
		out[i] = make([]string, len(r))
		for j, c := range r {
			out[i][j] = safetext.Line(c)
		}
	}
	return out
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
