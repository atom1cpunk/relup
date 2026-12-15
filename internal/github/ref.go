package github

import (
	"net/url"
	"strings"
)

// ParseRef reads a repository from what the user typed or pasted (GO-PLAN.md,
// 4a): a github.com link to any page of a repository, or "owner/repo". ok is
// false for anything else (a search, from phase 5b).
func ParseRef(input string) (owner, repo string, ok bool) {
	s := strings.TrimSpace(input)
	rest, isLink := cutGitHubHost(s)
	if !isLink {
		rest = s
		if strings.Count(rest, "/") != 1 {
			return "", "", false
		}
	}
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) < 2 {
		return "", "", false
	}
	owner, repo = parts[0], parts[1]
	if isLink {
		repo = strings.TrimSuffix(repo, ".git")
	}
	if !ValidOwner(owner) || !ValidRepo(repo) {
		return "", "", false
	}
	return owner, repo, true
}

// cutGitHubHost returns a github.com link's path, without the slash before
// it, and whether s was such a link.
func cutGitHubHost(s string) (string, bool) {
	withScheme := s
	if !strings.Contains(s, "://") {
		withScheme = "https://" + s
	}
	u, err := url.Parse(withScheme)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Port() != "" {
		return "", false
	}
	if h := strings.ToLower(u.Hostname()); h != "github.com" && h != "www.github.com" {
		return "", false
	}
	return strings.TrimPrefix(u.Path, "/"), true
}

// OwnerFromURL returns the owner and repository in a github.com address of a
// repository's page, such as a release's html_url: GitHub writes them with
// the repository's current name, so they show a rename or transfer at no
// cost (4a).
func OwnerFromURL(link string) (owner, repo string, ok bool) {
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" {
		return "", "", false
	}
	parts := strings.SplitN(strings.TrimPrefix(u.Path, "/"), "/", 3)
	if len(parts) < 2 || !ValidOwner(parts[0]) || !ValidRepo(parts[1]) {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// ValidOwner reports whether s can be a GitHub account's name: letters,
// digits and single hyphens inside, at most 39 characters.
func ValidOwner(s string) bool {
	if s == "" || len(s) > 39 || s[0] == '-' || s[len(s)-1] == '-' || strings.Contains(s, "--") {
		return false
	}
	for i := range len(s) {
		if c := s[i]; !isAlnum(c) && c != '-' {
			return false
		}
	}
	return true
}

// ValidRepo reports whether s can be a repository's name that relup
// accepts: letters, digits, ".", "_" and "-", not starting with "." or "-"
// (15.1), at most 100 characters.
func ValidRepo(s string) bool {
	if s == "" || len(s) > 100 || s[0] == '.' || s[0] == '-' {
		return false
	}
	for i := range len(s) {
		if c := s[i]; !isAlnum(c) && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func isAlnum(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}
