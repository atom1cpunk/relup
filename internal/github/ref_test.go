package github

import (
	"strings"
	"testing"
)

func TestParseRef(t *testing.T) {
	tests := []struct {
		in          string
		owner, repo string
		ok          bool
	}{
		{"keepassxreboot/keepassxc", "keepassxreboot", "keepassxc", true},
		{"  localsend/localsend  ", "localsend", "localsend", true},
		{"https://github.com/BurntSushi/ripgrep", "BurntSushi", "ripgrep", true},
		{"https://github.com/BurntSushi/ripgrep/", "BurntSushi", "ripgrep", true},
		{"https://github.com/keepassxreboot/keepassxc/releases/tag/2.8.0", "keepassxreboot", "keepassxc", true},
		{"http://www.github.com/zen-browser/desktop/issues/1", "zen-browser", "desktop", true},
		{"github.com/ente-io/ente", "ente-io", "ente", true},
		{"https://github.com/owner/repo.git", "owner", "repo", true},
		{"https://GitHub.com/o/r", "o", "r", true},
		{"o/r.js", "o", "r.js", true},

		// Not a repository: a search, or something relup refuses.
		{"keepassxc", "", "", false},
		{"", "", "", false},
		{"a/b/c", "", "", false},
		{"https://github.com/onlyowner", "", "", false},
		{"https://gitlab.com/o/r", "", "", false},
		{"https://github.com.evil.example/o/r", "", "", false},
		{"https://evilgithub.com/o/r", "", "", false},
		{"notgithub.com/o/r", "", "", false},
		{"https://evil.example/github.com/o/r", "", "", false},
		{"https://user@github.com/o/r", "", "", false},
		{"https://github.com:8443/o/r", "", "", false},
		{"ftp://github.com/o/r", "", "", false},
		{"-o/r", "", "", false},
		{"o-/r", "", "", false},
		{"o--o/r", "", "", false},
		{"o/.github", "", "", false},
		{"o/-r", "", "", false},
		{"o/r$(x)", "", "", false},
		{"o/r ", "o", "r", true},
		{"o/r s", "", "", false},
		{strings.Repeat("a", 40) + "/r", "", "", false},
		{"o/" + strings.Repeat("a", 101), "", "", false},
	}
	for _, tt := range tests {
		owner, repo, ok := ParseRef(tt.in)
		if owner != tt.owner || repo != tt.repo || ok != tt.ok {
			t.Errorf("ParseRef(%q) = %q, %q, %v; want %q, %q, %v", tt.in, owner, repo, ok, tt.owner, tt.repo, tt.ok)
		}
	}
}

func TestTagInLink(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/o/r/releases/tag/v1.2":                        "v1.2",
		"github.com/o/r/releases/tag/kyaml/v0.21.3":                       "kyaml/v0.21.3",
		"https://github.com/o/r/releases/tag/kyaml%2Fv0.21.3":             "kyaml/v0.21.3",
		"https://github.com/o/r/releases/tag/v1.2/?x=y#z":                 "v1.2",
		"https://github.com/o/r/releases/download/v1.2/r-linux-amd64":     "v1.2",
		"https://github.com/o/r/releases/download/cmd/a/v1/r-linux-amd64": "cmd/a/v1",
		"https://github.com/o/r/releases/download/v1.2":                   "",
		"https://github.com/o/r/releases/tag/":                            "",
		"https://github.com/o/r/releases":                                 "",
		"https://github.com/o/r/releases/latest":                          "",
		"https://github.com/o/r/tree/tag/v1.2":                            "",
		"https://gitlab.com/o/r/releases/tag/v1.2":                        "",
		"o/r": "",
	} {
		if got := TagInLink(in); got != want {
			t.Errorf("TagInLink(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOwnerFromURL(t *testing.T) {
	tests := []struct {
		in          string
		owner, repo string
		ok          bool
	}{
		{"https://github.com/keepassxreboot/keepassxc/releases/tag/2.8.0", "keepassxreboot", "keepassxc", true},
		{"https://github.com/o/r", "o", "r", true},
		{"http://github.com/o/r/releases/tag/v1", "", "", false},
		{"https://api.github.com/o/r", "", "", false},
		{"https://github.com/o", "", "", false},
		{"", "", "", false},
	}
	for _, tt := range tests {
		owner, repo, ok := OwnerFromURL(tt.in)
		if owner != tt.owner || repo != tt.repo || ok != tt.ok {
			t.Errorf("OwnerFromURL(%q) = %q, %q, %v; want %q, %q, %v", tt.in, owner, repo, ok, tt.owner, tt.repo, tt.ok)
		}
	}
}

// TestParseReleasesDrafts checks that drafts are left out: GitHub lists
// them to a token with push access, and a draft is no release.
func TestParseReleasesDrafts(t *testing.T) {
	body := []byte(`[{"id":2,"tag_name":"v2","draft":true},{"id":1,"tag_name":"v1"}]`)
	releases, n, err := parseReleases(body)
	if err != nil || n != 2 || len(releases) != 1 || releases[0].Tag != "v1" {
		t.Errorf("parseReleases(%s) = %+v, %d, %v; want v1 only, 2 listed", body, releases, n, err)
	}
}

func FuzzParseRef(f *testing.F) {
	for _, s := range []string{"o/r", "https://github.com/o/r/releases", "github.com/o/r.git", "a/b/c", "x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		owner, repo, ok := ParseRef(s)
		if ok && (!ValidOwner(owner) || !ValidRepo(repo)) {
			t.Errorf("ParseRef(%q) = %q, %q, true; not valid names", s, owner, repo)
		}
	})
}

// FuzzParse feeds GitHub's answers to the parsers: never a panic, and every
// repository read has valid names.
func FuzzParse(f *testing.F) {
	f.Add([]byte(`[{"id":1,"tag_name":"v1","html_url":"https://github.com/o/r/releases/tag/v1","assets":[{"id":2,"name":"a"}]}]`))
	f.Add([]byte(`{"id":1,"name":"r","owner":{"login":"o"}}`))
	f.Add([]byte(`[]`))
	f.Add([]byte(`{`))
	f.Fuzz(func(t *testing.T, body []byte) {
		if _, _, err := parseReleases(body); err != nil {
			_ = err
		}
		if r, err := parseRepo(body); err == nil && (!ValidOwner(r.Owner) || !ValidRepo(r.Name) || r.ID <= 0) {
			t.Errorf("parseRepo(%q) = %+v, not a valid repository", body, r)
		}
	})
}
