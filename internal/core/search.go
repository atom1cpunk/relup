package core

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/atom1cpunk/relup/internal/github"
)

// MaxResults is how many of GitHub's results a search looks at. Each costs a
// request, and GitHub allows 60 an hour without a token.
const MaxResults = 10

// A Result is a repository a search found.
type Result struct {
	Repo github.Repo
	// HasFile: a recent release has a file for this system.
	HasFile bool
	// NoAnswer: GitHub gave none about its releases, so HasFile isn't known.
	NoAnswer bool
}

// SearchPrograms searches GitHub for words (from github.SearchWords). Results
// with a file for t come first, then those called exactly that, then GitHub's
// order (GO-PLAN.md §3.3). It needs GitHub's answers now, never saved ones; when
// only some of the results get none, the others are still worth showing.
func SearchPrograms(ctx context.Context, s *github.Session, words string, t Target) ([]Result, error) {
	repos, from, err := s.Search(ctx, words, MaxResults)
	if err == nil {
		err = from.Problem
	}
	if err != nil {
		return nil, err
	}
	var results []Result
	answers := 0
	var failed error
	for _, repo := range repos {
		releases, _, from, err := s.Releases(ctx, repo.ID, 1)
		if err == nil {
			err = from.Problem
		}
		var gone *github.NotFoundError
		if errors.As(err, &gone) {
			continue
		}
		if err != nil && (ctx.Err() != nil || !github.OneAnswerFailed(err)) {
			return nil, err
		}
		if err != nil {
			failed = err
			results = append(results, Result{Repo: repo, NoAnswer: true})
			continue
		}
		answers++
		results = append(results, Result{Repo: repo, HasFile: len(Choosable(Products(releases, t))) > 0})
	}
	if answers == 0 && failed != nil {
		return nil, failed
	}
	exact := strings.ReplaceAll(words, " ", "-")
	rank := func(r Result) int {
		n := 0
		if !r.HasFile {
			n += 2
		}
		if !strings.EqualFold(r.Repo.Name, exact) {
			n++
		}
		return n
	}
	slices.SortStableFunc(results, func(a, b Result) int { return rank(a) - rank(b) })
	return results, nil
}
