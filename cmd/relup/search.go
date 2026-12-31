package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/safetext"
)

// maxResultLine is how long a search result is shown, so that with its number
// it fits a terminal 80 characters wide.
const maxResultLine = 74

// A wanted repository is what the user typed for one: its owner and name, or
// words to search for.
type wanted struct {
	owner, name string
	words       string // "" for a link or owner/repo
}

// parseWanted reads a github.com link, owner/repo, or a name to search for,
// which may have several words.
func parseWanted(typed string) (wanted, error) {
	owner, repo, ok := github.ParseRef(typed)
	// Several arguments can still read as one link, with a space in its path.
	if ok && len(strings.Fields(typed)) == 1 {
		return wanted{owner: owner, name: repo}, nil
	}
	if ok || strings.Contains(typed, "/") {
		return wanted{}, fmt.Errorf("%q isn't a github.com link, owner/repo or a program's name", safetext.Line(typed))
	}
	words, err := github.SearchWords(typed)
	return wanted{words: words}, err
}

// A finder searches GitHub for words.
type finder func(words string) ([]core.Result, error)

// findRepo returns the repository the user typed, asking which one when it's a
// search. doing is what needs it, "adding". done is true when the run ends
// here, with code.
func (a *app) findRepo(ctx context.Context, s *github.Session, w wanted, doing string, find finder) (repo github.Repo, code int, done bool) {
	var err error
	if w.words != "" {
		doing = "searching"
		repo, err = a.search(ctx, w.words, find)
	} else {
		var from github.From
		if repo, from, err = s.RepoByName(ctx, w.owner, w.name); err == nil {
			err = from.Problem
		}
	}
	var nf *github.NotFoundError
	switch {
	case ctx.Err() != nil:
		return repo, exitFailure, true // stopped: main's exit code says how
	case errors.Is(err, errNoPerson), errors.Is(err, errCancelled):
		code, _ := a.answered(err)
		return repo, code, true
	case errors.As(err, &nf) && w.words == "":
		return repo, a.fail("%s/%s doesn't exist on GitHub", w.owner, w.name), true
	case err != nil:
		return repo, a.fail("%s needs GitHub: %v", doing, err), true
	case repo.ID == 0:
		return repo, a.fail("GitHub finds nothing for %s", w.words), true
	case repo.ID == selfRepoID:
		return repo, a.fail("%s updates itself: run '%s self-update'", name, name), true
	}
	return repo, exitOK, false
}

// search asks which of the repositories GitHub finds for words is meant.
// There's no default, and only a person can pick: without one nothing is
// searched for.
func (a *app) search(ctx context.Context, words string, find finder) (github.Repo, error) {
	question := "Which one is " + words + "?"
	if !a.person {
		a.unanswered(question, errNoPerson)
		return github.Repo{}, errNoPerson
	}
	a.say("Searching GitHub for %s…\n", words)
	results, err := find(words)
	if err != nil || len(results) == 0 {
		return github.Repo{}, err
	}
	var options []string
	for _, r := range results {
		options = append(options, resultLine(r))
	}
	i, err := a.choose(ctx, question, options)
	if err != nil {
		return github.Repo{}, err
	}
	return results[i].Repo, nil
}

// resultLine returns a search result as it's shown, its description cut short
// to fit.
func resultLine(r core.Result) string {
	line, end := r.Repo.Owner+"/"+r.Repo.Name, ""
	var notes []string
	if r.Repo.Archived {
		notes = append(notes, "archived")
	}
	if r.NoAnswer {
		notes = append(notes, "GitHub didn't say what files it has")
	} else if !r.HasFile {
		notes = append(notes, "no file for this system")
	}
	if len(notes) > 0 {
		end = " (" + strings.Join(notes, ", ") + ")"
	}
	about := []rune(safetext.Line(r.Repo.Description))
	left := maxResultLine - len(line) - len(end) - len(": ")
	switch {
	case len(about) == 0 || left < 10:
		return line + end
	case len(about) > left:
		about = append(about[:left-1], '…')
	}
	return line + ": " + string(about) + end
}
