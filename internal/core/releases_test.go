package core

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/github"
)

func day(n int) time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, n) }

// rel returns a release with the given files.
func rel(tag, name string, published int, files ...string) github.Release {
	r := github.Release{Tag: tag, Name: name, Published: day(published)}
	for _, f := range files {
		r.Assets = append(r.Assets, github.Asset{Name: f})
	}
	return r
}

func pre(r github.Release) github.Release { r.Prerelease = true; return r }

func TestSplitTag(t *testing.T) {
	tests := []struct {
		tag, prefix, ver string
		rolling, ok      bool
	}{
		{"v1.2.3", "", "1.2.3", false, true},
		{"1.2.3", "", "1.2.3", false, true},
		{"V2.0", "", "2.0", false, true},
		{"auth-v4.4.27", "auth-", "4.4.27", false, true},
		{"photos-v1.7.0", "photos-", "1.7.0", false, true},
		{"ente-cli-v0.2.3", "ente-cli-", "0.2.3", false, true},
		{"cli-1.0", "cli-", "1.0", false, true},
		{"go1.22", "go", "1.22", false, true},
		{"release/2024.01.02", "release/", "2024.01.02", false, true},
		{"20240203-110809-5046fc22", "", "20240203-110809-5046fc22", false, true},
		{"twilight", "twilight", "", true, false},
		{"nightly", "nightly", "", true, false},
		{"nightly-1181776d-1798072445", "nightly", "", true, false},
		{"nightly-a3b04192-1798245229", "nightly", "", true, false},
		{"twilight-1", "twilight", "", true, false},
		{"app-Nightly-2026-12-26", "app-Nightly", "", true, false},
		{"v1.2.3-nightly.4", "", "1.2.3-nightly.4", false, true},
		{"fortnightly-1.0", "fortnightly-", "1.0", false, true},
		{"v1.0$(x)", "", "", false, false},
		{"dev-v", "dev-v", "", true, false},
	}
	for _, tt := range tests {
		prefix, ver, rolling, ok := SplitTag(tt.tag)
		if prefix != tt.prefix || ver != tt.ver || rolling != tt.rolling || ok != tt.ok {
			t.Errorf("SplitTag(%q) = %q, %q, %v, %v; want %q, %q, %v, %v", tt.tag, prefix, ver, rolling, ok, tt.prefix, tt.ver, tt.rolling, tt.ok)
		}
	}
}

func TestReleaseVersion(t *testing.T) {
	tests := []struct {
		r      github.Release
		prefix string
		want   string
		ok     bool
	}{
		{rel("auth-v4.4.27", "", 0), "auth-", "4.4.27", true},
		{rel("auth-v4.4.27", "", 0), "", "", false},
		{rel("v1.0", "", 0), "auth-", "", false},
		{rel("v1.0$", "Release 1.0.1 (stable)", 0), "", "1.0.1", true},
		{rel("v1.0$", "no version", 0), "", "", false},
		{rel("twilight", "Twilight build - 1.27t", 0), "twilight", "", false},
	}
	for _, tt := range tests {
		got, ok := ReleaseVersion(tt.r, tt.prefix)
		if got != tt.want || ok != tt.ok {
			t.Errorf("ReleaseVersion(%q, %q) = %q, %v; want %q, %v", tt.r.Tag, tt.prefix, got, ok, tt.want, tt.ok)
		}
	}
}

// ente returns releases shaped like ente-io/ente's: three products by tag
// prefix, one without a Linux file, the CLI renamed from "cli-v" to
// "ente-cli-v".
func ente() []github.Release {
	return []github.Release{
		rel("ente-cli-v0.3.0", "Ente CLI v0.3.0", 40, "ente-cli-v0.3.0-linux-amd64.tar.gz"),
		rel("auth-v4.4.27", "Ente Auth v4.4.27", 30, "ente-auth-v4.4.27-x86_64.AppImage", "ente-auth-v4.4.27-x86_64.rpm", "ente-auth-v4.4.27-windows.exe"),
		rel("photos-v1.7.0", "Ente Photos v1.7.0", 20, "ente-photos-1.7.0.apk"),
		rel("cli-v0.2.3", "CLI v0.2.3", 10, "ente-0.2.3-linux-amd64.tar.gz"),
		rel("auth-v4.4.26", "Ente Auth v4.4.26", 5, "ente-auth-v4.4.26-x86_64.AppImage"),
	}
}

func TestProducts(t *testing.T) {
	got := Products(ente(), fedora45)
	want := []Product{
		{Prefix: "ente-cli-", Name: "Ente CLI", HasFile: true, First: day(40), Last: day(40)},
		{Prefix: "auth-", Name: "Ente Auth", HasFile: true, First: day(5), Last: day(30)},
		{Prefix: "photos-", Name: "Ente Photos", First: day(20), Last: day(20)},
		{Prefix: "cli-", Name: "CLI", HasFile: true, First: day(10), Last: day(10)},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Products(ente) differs (-want +got):\n%s", diff)
	}
	if n := len(Choosable(got)); n != 3 {
		t.Errorf("Choosable() = %d products, want 3 (no Linux file for Photos)", n)
	}

	// The CLI's prefix was renamed: "cli-" had no release since
	// "ente-cli-" first appeared.
	if p, ok := RenamedProduct(got, "cli-", []string{"cli-", "auth-", "photos-"}); !ok || p.Prefix != "ente-cli-" {
		t.Errorf("RenamedProduct(cli-) = %+v, %v; want ente-cli-", p, ok)
	}
	// Once known, the line stops.
	if p, ok := RenamedProduct(got, "cli-", []string{"cli-", "auth-", "photos-", "ente-cli-"}); ok {
		t.Errorf("RenamedProduct() with every prefix known = %+v, want none", p)
	}
	// A new product while the chosen one still releases: nothing.
	if p, ok := RenamedProduct(got, "ente-cli-", []string{"ente-cli-", "photos-"}); ok {
		t.Errorf("RenamedProduct(ente-cli-) = %+v, want none: Auth released before the CLI's last release", p)
	}
}

func TestProductsRolling(t *testing.T) {
	releases := []github.Release{
		pre(rel("twilight", "Twilight build - 1.27t (2026-12-14)", 50, "zen-x86_64.AppImage")),
		rel("1.26b", "Release build - 1.26b (2026-12-10)", 45, "zen-x86_64.AppImage", "zen.linux-x86_64.tar.xz"),
	}
	got := Products(releases, fedora45)
	want := []Product{
		{Prefix: "twilight", Name: "Twilight build - 1.27t (2026-12-14)", Rolling: true, HasFile: true, OnlyPrereleases: true, First: day(50), Last: day(50)},
		{Prefix: "", Name: "Release build", HasFile: true, First: day(45), Last: day(45)},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Products(zen) differs (-want +got):\n%s", diff)
	}
	if c := Choosable(got); len(c) != 1 || c[0].Prefix != "" {
		t.Errorf("Choosable() = %+v, want the normal releases only (rolling isn't supported)", c)
	}
}

// TestProductsTitlesAreTags uses Ente's real releases (2026-12-15), whose
// titles are just their tags: the names come from the files.
func TestProductsTitlesAreTags(t *testing.T) {
	releases := []github.Release{
		rel("ente-cli-v0.4.8", "ente-cli-v0.4.8", 50, "ente-cli-v0.4.8-linux-amd64.tar.gz", "ente-cli-v0.4.8-macos-amd64.tar.gz"),
		rel("ensu-v0.1.23", "ensu-v0.1.23", 40, "Ensu-0.1.23-1.x86_64.rpm", "Ensu_0.1.23_amd64.AppImage"),
		rel("auth-v4.4.27", "auth-v4.4.27", 30, "ente-auth-v4.4.27-x86_64.AppImage", "ente-auth-v4.4.27-x86_64.deb", "ente-auth-v4.4.27-x86_64.rpm"),
		rel("photos-v1.3.72", "photos-v1.3.72", 20),
		rel("cli-v0.3.0", "cli-v0.3.0", 10, "ente-cli-v0.3.0-linux-amd64.tar.gz", "ente-cli-v0.3.0-linux-386.tar.gz"),
	}
	var got []string
	for _, p := range Choosable(Products(releases, fedora45)) {
		got = append(got, p.Name)
	}
	// "ente-cli" twice (the prefix was renamed): the prefixes tell them apart.
	want := []string{"ente-cli", "Ensu", "ente-auth", "cli"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Products(ente) names differ (-want +got):\n%s", diff)
	}
}

func TestProductsSameName(t *testing.T) {
	releases := []github.Release{
		rel("gui-v1.0", "", 2, "app-1.0-x86_64.AppImage"),
		rel("cli-v1.0", "", 1, "app-1.0-x86_64.AppImage"),
	}
	got := Products(releases, fedora45)
	if got[0].Name != "gui" || got[1].Name != "cli" {
		t.Errorf("Products() names = %q, %q; want the prefixes when the files give one name", got[0].Name, got[1].Name)
	}
}

// matchAny matches every release with a file named "app".
func matchAny(r github.Release, _ string) FileChoice {
	for _, a := range r.Assets {
		if a.Name == "app" {
			return FileChoice{File: "app", Kind: Plain}
		}
	}
	return FileChoice{}
}

func TestChooseRelease(t *testing.T) {
	tests := []struct {
		name      string
		page      []github.Release
		opts      ReleaseOptions
		want      string // the chosen version
		resetFrom string // the release that suggests a reset
	}{
		{
			name: "the highest version, not the newest: a backport",
			page: []github.Release{rel("v1.9.5", "", 20, "app"), rel("v2.0.0", "", 18, "app"), rel("v1.9.4", "", 10, "app")},
			want: "2.0.0",
		},
		{
			name: "only releases with a file",
			page: []github.Release{rel("v2.1", "", 20, "other"), rel("v2.0", "", 10, "app")},
			want: "2.0",
		},
		{
			name: "pre-releases left out",
			page: []github.Release{pre(rel("v3.0-rc1", "", 20, "app")), rel("v2.0", "", 10, "app")},
			want: "2.0",
		},
		{
			name: "pre-releases followed",
			page: []github.Release{pre(rel("v3.0-rc1", "", 20, "app")), rel("v2.0", "", 10, "app")},
			opts: ReleaseOptions{Prereleases: true},
			want: "3.0-rc1",
		},
		{
			name: "a skipped version offers the next",
			page: []github.Release{rel("v2.1", "", 20, "app"), rel("v2.0", "", 10, "app")},
			opts: ReleaseOptions{Skipped: []string{"2.1.0"}},
			want: "2.0",
		},
		{
			name: "another product's releases",
			page: []github.Release{rel("auth-v9.0", "", 20, "app"), rel("v2.0", "", 10, "app")},
			want: "2.0",
		},
		{
			name: "the product's own",
			page: []github.Release{rel("auth-v9.0", "", 20, "app"), rel("v2.0", "", 10, "app")},
			opts: ReleaseOptions{Prefix: "auth-"},
			want: "9.0",
		},
		{
			name: "nothing matches",
			page: []github.Release{rel("v2.0", "", 10, "other"), rel("nightly", "", 30, "app")},
		},
		{
			name: "versions that can't be compared: the newer release (Zen)",
			page: []github.Release{rel("1.27b", "", 10, "app"), rel("1.27.1b", "", 20, "app"), rel("1.26b", "", 5, "app")},
			want: "1.27.1b",
		},
		{
			name:      "a numbering reset",
			page:      []github.Release{rel("v1.0", "", 400, "app"), rel("v2024.5", "", 10, "app")},
			want:      "2024.5",
			resetFrom: "1.0",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ChooseRelease(tt.page, tt.opts, matchAny)
			if got.Best.Version != tt.want {
				t.Errorf("ChooseRelease() = %q, want %q", got.Best.Version, tt.want)
			}
			reset := ""
			if got.Reset != nil {
				reset = got.Reset.Version
			}
			if reset != tt.resetFrom {
				t.Errorf("ChooseRelease() reset = %q, want %q", reset, tt.resetFrom)
			}
		})
	}
}

// TestChooseReleaseAnyOrder checks that a version is never chosen while a
// higher one it can be compared with is on the page, whatever the order,
// even with one between them that can't be compared with either.
func TestChooseReleaseAnyOrder(t *testing.T) {
	a, b, c := rel("1.25.2", "", 10, "app"), rel("1.25b", "", 20, "app"), rel("1.25.1", "", 30, "app")
	for _, page := range [][]github.Release{{a, b, c}, {a, c, b}, {b, a, c}, {b, c, a}, {c, a, b}, {c, b, a}} {
		if got := ChooseRelease(page, ReleaseOptions{}, matchAny).Best.Version; got != "1.25b" {
			t.Errorf("ChooseRelease(%s, %s, %s) = %s, want 1.25b: 1.25.2 beats 1.25.1, and 1.25b is newer than 1.25.2", page[0].Tag, page[1].Tag, page[2].Tag, got)
		}
	}
}

func TestChooseReleaseTie(t *testing.T) {
	older := rel("v2.0", "", 10, "app")
	newer := rel("2.0.0", "", 12, "app")
	newer.ID = 2
	got := ChooseRelease([]github.Release{older, newer}, ReleaseOptions{}, matchAny)
	if got.Best.Release.ID != 2 {
		t.Errorf("ChooseRelease() of one version twice = %+v, want the newer release", got.Best.Release)
	}
}

func TestMissesSinceMatch(t *testing.T) {
	tests := []struct {
		name string
		page []github.Release
		want int
	}{
		{"a late upload", []github.Release{rel("v2.1", "", 20, "other"), rel("v2.0", "", 10, "app")}, 1},
		{"three in a row", []github.Release{rel("v2.3", "", 40), rel("v2.2", "", 30), rel("v2.1", "", 20), rel("v2.0", "", 10, "app")}, 3},
		{"pre-releases don't count", []github.Release{pre(rel("v3.0-rc1", "", 40)), rel("v2.0", "", 10, "app")}, 0},
		{"no match at all", []github.Release{rel("v2.1", "", 20), rel("v2.0", "", 10)}, 2},
	}
	for _, tt := range tests {
		if got := MissesSinceMatch(tt.page, ReleaseOptions{}, matchAny); got != tt.want {
			t.Errorf("MissesSinceMatch(%s) = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestFilePattern(t *testing.T) {
	fedora46 := fedora45
	fedora46.OS.VersionID = "46"
	noble := mint21
	noble.OS.UbuntuCodename = "noble"
	tests := []struct {
		name         string
		file, ver    string
		chosenOn     Target
		pattern      string
		later        []string // a later release's files
		laterVer     string
		laterOn      Target
		want         string
		wantNoChoice bool
	}{
		{
			name: "ripgrep", file: "ripgrep-14.1.1-x86_64-unknown-linux-musl.tar.gz", ver: "14.1.1", chosenOn: fedora45,
			pattern:  "ripgrep-{version}-x86_64-unknown-linux-musl.tar.gz",
			later:    []string{"ripgrep-16.0.0-x86_64-unknown-linux-gnu.tar.gz", "ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz", "ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz.sha256"},
			laterVer: "16.0.0", laterOn: fedora45,
			want: "ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz",
		},
		{
			name: "KeePassXC's build number comes and goes", file: "KeePassXC-2.8.0-1-x86_64.AppImage", ver: "2.8.0", chosenOn: fedora45,
			pattern:  "KeePassXC-{version}-x86_64.AppImage",
			later:    []string{"KeePassXC-2.8.1-aarch64.AppImage", "KeePassXC-2.8.1-x86_64.AppImage", "KeePassXC-2.8.1-x86_64.AppImage.sig"},
			laterVer: "2.8.1", laterOn: fedora45,
			want: "KeePassXC-2.8.1-x86_64.AppImage",
		},
		{
			name: "the highest build when both are there", file: "KeePassXC-2.8.0-x86_64.AppImage", ver: "2.8.0", chosenOn: fedora45,
			pattern:  "KeePassXC-{version}-x86_64.AppImage",
			later:    []string{"KeePassXC-2.8.1-x86_64.AppImage", "KeePassXC-2.8.1-2-x86_64.AppImage"},
			laterVer: "2.8.1", laterOn: fedora45,
			want: "KeePassXC-2.8.1-2-x86_64.AppImage",
		},
		{
			name: "Fedora 45 to 46", file: "wezterm-20240203_110809_5046fc22-1.fedora45.x86_64.rpm", ver: "20240203-110809-5046fc22", chosenOn: fedora45,
			pattern:  "wezterm-{version}.fedora{release}.x86_64.rpm",
			later:    []string{"wezterm-20250101_120000_abcdef12-1.fedora45.x86_64.rpm", "wezterm-20250101_120000_abcdef12-1.fedora46.x86_64.rpm"},
			laterVer: "20250101-120000-abcdef12", laterOn: fedora46,
			want: "wezterm-20250101_120000_abcdef12-1.fedora46.x86_64.rpm",
		},
		{
			name: "Mint by Ubuntu's codename", file: "app_1.0~jammy_amd64.deb", ver: "1.0", chosenOn: mint21,
			pattern:  "app_{version}~{ubuntu-codename}_amd64.deb",
			later:    []string{"app_1.1~jammy_amd64.deb", "app_1.1~noble_amd64.deb"},
			laterVer: "1.1", laterOn: noble,
			want: "app_1.1~noble_amd64.deb",
		},
		{
			name: "renamed files: no match", file: "app-1.0-linux-x86_64.tar.gz", ver: "1.0", chosenOn: fedora45,
			pattern:  "app-{version}-linux-x86_64.tar.gz",
			later:    []string{"app-1.1-linux-amd64.tar.gz"},
			laterVer: "1.1", laterOn: fedora45,
			wantNoChoice: true,
		},
		{
			name: "a name without the version", file: "tool-linux-amd64", ver: "1.0", chosenOn: fedora45,
			pattern:  "tool-linux-amd64",
			later:    []string{"tool-linux-amd64", "tool-linux-arm64"},
			laterVer: "1.1", laterOn: fedora45,
			want: "tool-linux-amd64",
		},
		{
			name: "braces", file: "app-{1.0}.AppImage", ver: "1.0", chosenOn: fedora45,
			later: []string{"app-{1.1}.AppImage"}, laterVer: "1.1", laterOn: fedora45,
			wantNoChoice: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pattern := FilePattern(tt.file, tt.ver, tt.chosenOn)
			if pattern != tt.pattern {
				t.Errorf("FilePattern(%q, %q) = %q, want %q", tt.file, tt.ver, pattern, tt.pattern)
			}
			if !tt.wantNoChoice && !MatchPattern(pattern, tt.file, tt.ver, tt.chosenOn) {
				t.Errorf("MatchPattern(%q) doesn't match the file it came from, %q", pattern, tt.file)
			}
			got := ChooseByPattern(tt.later, pattern, tt.laterVer, tt.laterOn)
			if tt.wantNoChoice {
				if got.Found() {
					t.Errorf("ChooseByPattern(%q) = %+v, want nothing", pattern, got)
				}
				return
			}
			if got.File != tt.want {
				t.Errorf("ChooseByPattern(%q, %q) = %+v, want %q", pattern, tt.later, got, tt.want)
			}
		})
	}
}

func FuzzFilePattern(f *testing.F) {
	f.Add("KeePassXC-2.8.0-1-x86_64.AppImage", "2.8.0")
	f.Add("wezterm-20240203_110809_5046fc22-1.fedora45.x86_64.rpm", "20240203-110809-5046fc22")
	f.Add("app_1.0~jammy_amd64.deb", "1.0")
	f.Fuzz(func(t *testing.T, name, ver string) {
		for _, target := range []Target{fedora45, mint21, lmde7, ubuntu2204} {
			p := FilePattern(name, ver, target)
			if p == "" {
				continue
			}
			if !strings.Contains(p, "{") && p != name {
				t.Fatalf("FilePattern(%q, %q) = %q: changed without a placeholder", name, ver, p)
			}
			// The pattern always describes the file it came from.
			if !MatchPattern(p, name, ver, target) {
				t.Fatalf("FilePattern(%q, %q) = %q, which doesn't match it", name, ver, p)
			}
		}
	})
}

// TestProductsNightly uses bottom's tags: nightly builds named after a commit
// aren't a program of their own to choose.
func TestProductsNightly(t *testing.T) {
	releases := []github.Release{
		pre(rel("nightly-3b04192e-1798245229", "", 50, "bottom_x86_64-unknown-linux-gnu.tar.gz")),
		pre(rel("nightly-a181776d-1798072445", "", 48, "bottom_x86_64-unknown-linux-gnu.tar.gz")),
		rel("0.14.2", "", 40, "bottom_x86_64-unknown-linux-gnu.tar.gz"),
	}
	got := Products(releases, fedora45)
	if len(got) != 2 || !got[0].Rolling || got[0].Name != "nightly" {
		t.Errorf("Products(bottom) = %+v, want one rolling product and the releases", got)
	}
	if c := Choosable(got); len(c) != 1 || c[0].Prefix != "" {
		t.Errorf("Choosable() = %+v, want the releases only", c)
	}
}
