package main

import (
	"context"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/safetext"
)

// maxResultLine is how long a search result is shown, so that with its number
// it fits a terminal 80 characters wide.
const maxResultLine = 74

// search asks which of the repositories GitHub finds for words is meant.
// There's no default, and only a person can pick: without one nothing is
// searched for.
func (a *app) search(ctx context.Context, s *github.Session, words string, t core.Target) (github.Repo, error) {
	question := "Which one is " + words + "?"
	if !a.person {
		a.unanswered(question, errNoPerson)
		return github.Repo{}, errNoPerson
	}
	a.say("Searching GitHub for %s…\n", words)
	results, err := core.SearchPrograms(ctx, s, words, t)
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
	switch {
	case r.Repo.Archived && !r.HasFile:
		end = " (archived, no file for this system)"
	case r.Repo.Archived:
		end = " (archived)"
	case !r.HasFile:
		end = " (no file for this system)"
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
