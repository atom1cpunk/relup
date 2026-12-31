package github

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// maxSearch is how many characters a search may have: GitHub refuses more
// than 256, with relup's own part.
const maxSearch = 200

// SearchWords returns the words of a search for what the user typed, or an
// error when there's nothing to search for. A colon or a quote has a meaning
// of its own in GitHub's search, so each separates words here.
func SearchWords(typed string) (string, error) {
	words := strings.Join(strings.FieldsFunc(typed, func(r rune) bool {
		return r <= ' ' || r == ':' || r == '"'
	}), " ")
	if words == "" {
		return "", errors.New("nothing to search for")
	}
	if len(words) > maxSearch {
		return "", fmt.Errorf("a search has at most %d characters", maxSearch)
	}
	return words, nil
}

// Search returns the first n repositories GitHub finds for words (from
// SearchWords), in its order. READMEs are searched too: some projects have
// their program's name nowhere else (Ente Auth is in ente/ente). GitHub
// leaves out forks. A repository whose name relup can't use is left out.
func (s *Session) Search(ctx context.Context, words string, n int) ([]Repo, From, error) {
	path := fmt.Sprintf("/search/repositories?per_page=%d&q=%s", n, url.QueryEscape(words+" in:name,description,topics,readme"))
	body, from, err := s.get(ctx, path)
	if err != nil {
		return nil, from, err
	}
	repos, err := parseSearch(body)
	if err != nil {
		s.forget(path)
	}
	return repos, from, err
}

func parseSearch(body []byte) ([]Repo, error) {
	var found struct {
		Items []repoJSON `json:"items"`
	}
	if err := json.Unmarshal(body, &found); err != nil {
		return nil, fmt.Errorf("reading GitHub's search results: %v", err)
	}
	var repos []Repo
	for _, r := range found.Items {
		if repo, err := r.repo(); err == nil {
			repos = append(repos, repo)
		}
	}
	return repos, nil
}
