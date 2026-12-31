package github

import (
	"net/url"
	"strings"
	"testing"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
)

func TestSearchWords(t *testing.T) {
	for _, tt := range []struct {
		in, want string
		ok       bool
	}{
		{"localsend", "localsend", true},
		{"  zen \t browser ", "zen browser", true},
		{`user:me "zen"`, "user me zen", true},
		{"c++ & more", "c++ & more", true},
		{strings.Repeat("a", maxSearch), strings.Repeat("a", maxSearch), true},
		{strings.Repeat("a", maxSearch+1), "", false},
		{"", "", false},
		{` ": `, "", false},
	} {
		got, err := SearchWords(tt.in)
		if got != tt.want || (err == nil) != tt.ok {
			t.Errorf("SearchWords(%q) = %q, %v; want %q, ok %v", tt.in, got, err, tt.want, tt.ok)
		}
	}
}

func TestSearch(t *testing.T) {
	fk := newFake(t)
	fk.s.AddRepo(githubtest.Repo{ID: 1, Owner: "a", Name: "c++-tool", Description: "x & y"})
	fk.s.AddRepo(githubtest.Repo{ID: 2, Owner: "a", Name: "-c++-unusable", Description: "x & y"})
	fk.s.AddRepo(githubtest.Repo{ID: 3, Owner: "a", Name: "c-tool", Description: "c++, x & y"})
	repos, from, err := fk.session(day1, 0).Search(t.Context(), "c++ &", 10)
	if err != nil || from.Problem != nil || len(repos) != 1 || repos[0].ID != 3 || repos[0].Description != "c++, x & y" {
		t.Fatalf("Search() = %+v, %+v, %v; want only the repository with a usable name", repos, from, err)
	}
	r := fk.s.Requests()[0]
	q, err := url.ParseQuery(r.Query)
	if err != nil || q.Get("q") != "c++ & in:name,description,topics,readme" || q.Get("per_page") != "10" {
		t.Errorf("the search asked for %q, %v", r.Query, err)
	}
}

// FuzzSearch feeds search answers to the parser: never a panic, and every
// repository read has valid names.
func FuzzSearch(f *testing.F) {
	f.Add([]byte(`{"items":[{"id":1,"name":"r","owner":{"login":"o"},"description":null}]}`))
	f.Add([]byte(`{"items":null}`))
	f.Add([]byte(`[]`))
	f.Fuzz(func(t *testing.T, body []byte) {
		repos, _ := parseSearch(body)
		for _, r := range repos {
			if !ValidOwner(r.Owner) || !ValidRepo(r.Name) || r.ID <= 0 {
				t.Errorf("parseSearch(%q) has %+v, not a valid repository", body, r)
			}
		}
	})
}
