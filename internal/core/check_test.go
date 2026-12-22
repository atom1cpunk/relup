package core

import (
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/store"
)

func TestFindProgram(t *testing.T) {
	c := store.Config{Programs: []store.Program{
		{Name: "keepassxc", Owner: "keepassxreboot", Repo: "keepassxc"},
		{Name: "ente-auth", Owner: "ente-io", Repo: "ente", Product: "auth-"},
		{Name: "ente-cli", Owner: "ente-io", Repo: "ente", Product: "cli-"},
	}}
	tests := []struct {
		arg     string
		want    int
		wantErr bool
	}{
		{"keepassxc", 0, false},
		{"KeePassXReboot/KeePassXC", 0, false},
		{"https://github.com/keepassxreboot/keepassxc/releases", 0, false},
		{"ente-cli", 2, false},
		{"ente-io/ente", -1, true}, // two programs: name one
		{"nosuch", -1, true},
		{"o/r", -1, true},
	}
	for _, tt := range tests {
		got, err := FindProgram(c, tt.arg)
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("FindProgram(%q) = %d, %v; want %d, error %v", tt.arg, got, err, tt.want, tt.wantErr)
		}
	}
	if _, err := FindProgram(c, "nosuch"); !errors.Is(err, ErrNoProgram) {
		t.Errorf("FindProgram(nosuch) = %v, want ErrNoProgram", err)
	}
}

func TestProgramName(t *testing.T) {
	c := store.Config{Programs: []store.Program{{Name: "localsend"}}}
	tests := []struct {
		file      string
		repo      string
		product   string
		several   bool
		want      string
		wantTaken string
	}{
		{"", "KeePassXC", "", false, "keepassxc", ""},
		{"", "localsend", "", false, "localsend-2", "localsend"},
		{"", "LocalSend", "", false, "localsend-2", "localsend"},
		{"", "ente", "auth-", true, "ente-auth", ""},
		{"", "ente", "ente-cli-", true, "ente-cli", ""},
		{"", "desktop", "", false, "desktop", ""},
		{"", ".hidden", "", false, "hidden", ""},
		{"", "ente", "auth-", false, "ente", ""},
		{"", "relup", "", false, "relup-2", "relup"}, // relup's own name
		{"zen-x86_64.AppImage", "desktop", "", false, "zen", ""},
		{"cargo-release-x86_64-linux", "cargo-release", "", false, "cargo-release", ""},
		{"linux-x86_64.tar.gz", "tool", "", false, "tool", ""},
		{"ente-auth-v4.4.27-x86_64.AppImage", "ente", "auth-", true, "ente-auth", ""},
		{"ente-v1.0-x86_64.AppImage", "ente", "auth-", true, "ente-auth", ""},
		{"LocalSend-1.19.1-linux-x86-64.rpm", "app", "", false, "localsend-2", "localsend"},
	}
	for _, tt := range tests {
		got, taken := ProgramName(c, NameInFile(tt.file, tt.repo), github.Repo{Name: tt.repo}, tt.product, tt.several, "relup")
		if got != tt.want || taken != tt.wantTaken {
			t.Errorf("ProgramName(%q, %q, %v) = %q, %q; want %q, %q", tt.repo, tt.product, tt.several, got, taken, tt.want, tt.wantTaken)
		}
	}
}

func TestNameInFile(t *testing.T) {
	for file, want := range map[string]string{
		"zen-x86_64.AppImage":                             "zen",
		"zen.linux-x86_64.tar.xz":                         "zen",
		"ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz": "ripgrep",
		"caligula-x86_64-linux":                           "caligula",
		"KeePassXC-2.8.0-1-x86_64.AppImage":               "keepassxc",
		"yt-dlp_linux":                                    "yt-dlp",
		"gh_2.60.0_linux_amd64.tar.gz":                    "gh",
		"bat-v0.25.0-x86_64-unknown-linux-gnu.tar.gz":     "bat",
		"nvim-linux-x86_64.appimage":                      "nvim",
		"rg":                                              "rg",
		"7zip-24.09-linux":                                "7zip",
		"linux-amd64":                                     "",
		"v1.0.tar.gz":                                     "",
		"":                                                "",
	} {
		if got := NameInFile(file, "repo"); got != want {
			t.Errorf("NameInFile(%q) = %q, want %q", file, got, want)
		}
	}
}

func TestNameInArchive(t *testing.T) {
	for file, want := range map[string]string{
		"rg": "rg", "cargo-release": "cargo-release", "wasm-opt": "wasm-opt", "Run.sh": "run", "linuxdeploy": "linuxdeploy",
		"tool-linux-amd64": "tool", "gh_2.60.0": "gh", "7z": "7z", "": "",
	} {
		if got := NameInArchive(file); got != want {
			t.Errorf("NameInArchive(%q) = %q, want %q", file, got, want)
		}
	}
}

// TestNameInFileRepo checks that a build's word stays when it's in the
// repository's name.
func TestNameInFileRepo(t *testing.T) {
	for _, tt := range []struct{ file, repo, want string }{
		{"cargo-release-v1.0-x86_64-linux.tar.gz", "Cargo-Release", "cargo-release"},
		{"tool-static-linux-amd64", "tool", "tool"},
		{"release.tar.gz", "tool", ""},
	} {
		if got := NameInFile(tt.file, tt.repo); got != tt.want {
			t.Errorf("NameInFile(%q, %q) = %q, want %q", tt.file, tt.repo, got, tt.want)
		}
	}
}

// TestProgramNameLong checks that a name made from a long repository name
// keeps to MaxNameLen, with its number.
func TestProgramNameLong(t *testing.T) {
	long := github.Repo{Name: strings.Repeat("a", 100)}
	first, _ := ProgramName(store.Config{}, "", long, "", false, "relup")
	second, _ := ProgramName(store.Config{Programs: []store.Program{{Name: first}}}, "", long, "", false, "relup")
	for _, n := range []string{first, second} {
		if err := CheckName(store.Config{}, n, "relup"); err != nil {
			t.Errorf("ProgramName() of a 100-character repository = %q, which CheckName refuses: %v", n, err)
		}
	}
}

func TestCheckName(t *testing.T) {
	c := store.Config{Programs: []store.Program{{Name: "localsend"}}}
	tests := []struct {
		name string
		ok   bool
	}{
		{"keepassxc", true},
		{"KeePassXC_2.8+x", true},
		{"localsend-2", true},
		{"localsend", false},
		{"LocalSend", false},
		{"relup", false},
		{"Relup", false},
		{"", false},
		{".hidden", false},
		{"-x", false},
		{"a b", false},
		{"a/b", false},
		{"zen$(x)", false},
		{"zën", false},
		{strings.Repeat("a", MaxNameLen), true},
		{strings.Repeat("a", MaxNameLen+1), false},
	}
	for _, tt := range tests {
		if err := CheckName(c, tt.name, "relup"); (err == nil) != tt.ok {
			t.Errorf("CheckName(%q) = %v, want ok %v", tt.name, err, tt.ok)
		}
	}
}

func TestAge(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		ago  time.Duration
		want string
	}{
		{10 * time.Second, "just now"},
		{20 * time.Minute, "20 min ago"},
		{3 * time.Hour, "3 h ago"},
		{5 * 24 * time.Hour, "5 days ago"},
	}
	for _, tt := range tests {
		if got := Age(now, now.Add(-tt.ago)); got != tt.want {
			t.Errorf("Age(%v ago) = %q, want %q", tt.ago, got, tt.want)
		}
	}
}

// checkFake returns a session on a fake GitHub with a KeePassXC-like
// repository, its releases on two pages.
func checkFake(t *testing.T, releases []githubtest.Release) (*githubtest.Server, *github.Session) {
	t.Helper()
	s := githubtest.NewServer(t)
	s.AddRepo(githubtest.Repo{ID: 1, Owner: "keepassxreboot", Name: "keepassxc", Releases: releases})
	u, _ := url.Parse(s.URL)
	assets, _ := url.Parse(s.AssetsURL)
	f := fetch.New(fetch.Options{Hosts: fetch.Hosts{API: u.Host, Downloads: []string{assets.Host}}, RootCAs: s.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs})
	return s, github.NewSession(f, store.NewCache(filepath.Join(t.TempDir(), "cache")), time.Now(), 0)
}

func ghRelease(id int64, tag string, published int, files ...string) githubtest.Release {
	r := githubtest.Release{ID: id, TagName: tag, PublishedAt: day(published)}
	for i, f := range files {
		r.Assets = append(r.Assets, githubtest.Asset{ID: id*100 + int64(i), Name: f, Data: []byte("x")})
	}
	return r
}

func TestCheckProgram(t *testing.T) {
	var releases []githubtest.Release
	// 150 releases without a Linux file, then the one with: page 2.
	for i := range 150 {
		releases = append(releases, ghRelease(int64(1000-i), "3.0."+strconv.Itoa(150-i), 500-i, "KeePassXC.dmg"))
	}
	releases = append(releases, ghRelease(2, "2.8.0", 10, "KeePassXC-2.8.0-x86_64.AppImage"), ghRelease(1, "2.7.10", 5, "KeePassXC-2.7.10-x86_64.AppImage"))
	_, s := checkFake(t, releases)
	p := store.Program{Name: "keepassxc", RepoID: 1, Owner: "keepassxreboot", Repo: "keepassxc", FilePattern: "KeePassXC-{version}-x86_64.AppImage"}

	tests := []struct {
		installed                  string
		released                   time.Time
		update, newer, cantCompare bool
	}{
		{"", time.Time{}, false, false, false},
		{"2.7.10", day(5), true, false, false},
		{"2.8.0", day(10), false, false, false},
		{"2.9.0", day(5), false, true, false},
		// Not comparable: by date, when it's known.
		{"2.8b", day(9), true, false, false},
		{"2.8b", day(11), false, false, false},
		{"2.8b", time.Time{}, false, false, true},
	}
	for _, tt := range tests {
		c, err := CheckProgram(t.Context(), s, p, fedora45, store.ProgramState{Version: tt.installed, Released: tt.released})
		if err != nil {
			t.Fatalf("CheckProgram() returned error %v", err)
		}
		if c.Search.Choice.Best.Version != "2.8.0" || c.Update != tt.update || c.InstalledNewer != tt.newer || c.CantCompare != tt.cantCompare {
			t.Errorf("CheckProgram(installed %q) = newest %q, update %v, newer %v, can't compare %v; want 2.8.0, %v, %v, %v",
				tt.installed, c.Search.Choice.Best.Version, c.Update, c.InstalledNewer, c.CantCompare, tt.update, tt.newer, tt.cantCompare)
		}
		if c.Misses < MissRun {
			t.Errorf("CheckProgram() misses = %d, want at least %d (100 releases without the file)", c.Misses, MissRun)
		}
	}
}

func TestCheckProgramGivesUp(t *testing.T) {
	var releases []githubtest.Release
	for i := range 301 {
		releases = append(releases, ghRelease(int64(1000-i), "1.0."+strconv.Itoa(301-i), 500-i, "app.dmg"))
	}
	fake, s := checkFake(t, releases)
	c, err := CheckProgram(t.Context(), s, store.Program{Name: "app", RepoID: 1, Owner: "keepassxreboot", Repo: "keepassxc"}, fedora45, store.ProgramState{})
	if err != nil || !c.Search.GaveUp || c.Search.Choice.Found() {
		t.Errorf("CheckProgram() over 301 releases with no file = %+v, %v; want it to give up", c.Search, err)
	}
	if n := len(fake.Requests()); n != MaxPages {
		t.Errorf("CheckProgram() made %d requests, want %d pages", n, MaxPages)
	}
}

func TestCheckProgramMoved(t *testing.T) {
	_, s := checkFake(t, []githubtest.Release{ghRelease(1, "2.8.0", 10, "KeePassXC-2.8.0-x86_64.AppImage")})
	c, err := CheckProgram(t.Context(), s, store.Program{Name: "keepassxc", RepoID: 1, Owner: "keepassx", Repo: "keepassxc"}, fedora45, store.ProgramState{})
	if err != nil || c.MovedTo != "keepassxreboot/keepassxc" {
		t.Errorf("CheckProgram() of a transferred repository = moved %q, %v; want keepassxreboot/keepassxc", c.MovedTo, err)
	}
}
