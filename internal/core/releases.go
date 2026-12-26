package core

import (
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/version"
)

// MaxPages is how many pages of releases relup reads before it gives up
// (300 releases).
const MaxPages = 3

// resetGap is how much later than the highest version another release must
// be published for the numbering to look reset.
const resetGap = 180 * 24 * time.Hour

// MissRun is how many releases in a row without a matching file are worth
// a line in check.
const MissRun = 3

// rollingWord finds the word for a rolling build in what comes before a tag's
// first digit.
var rollingWord = regexp.MustCompile(`(?i)(?:^|[^a-z])(?:nightly|twilight|canary)(?:[^a-z]|$)`)

// SplitTag splits a release tag into its product prefix and its version:
// "auth-v4.4.27" is "auth-" and "4.4.27", "v1.2" is "" and "1.2". A tag
// with no digit is a rolling build ("twilight", "nightly"), and so is one
// with such a word first ("nightly-3b04192e", a commit; "twilight-1"), whose
// prefix ends with the word: rolling is true. ok is false when the version
// after the prefix isn't one relup reads; the release's title may still give
// one.
func SplitTag(tag string) (prefix, ver string, rolling, ok bool) {
	i := strings.IndexFunc(tag, func(r rune) bool { return '0' <= r && r <= '9' })
	if i < 0 {
		return tag, "", true, false
	}
	prefix = tag[:i]
	if at := rollingWord.FindStringIndex(prefix); at != nil {
		return strings.TrimRightFunc(prefix[:at[1]], func(r rune) bool { return !unicode.IsLetter(r) }), "", true, false
	}
	if n := len(prefix); n > 0 && (prefix[n-1] == 'v' || prefix[n-1] == 'V') && (n == 1 || !isAlnumByte(prefix[n-2])) {
		prefix = prefix[:n-1]
	}
	ver, ok = version.FromTag(tag[len(prefix):])
	return prefix, ver, false, ok
}

func isAlnumByte(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}

// ReleaseVersion returns a release's version within the product prefix:
// from its tag, or else its title. ok is false for another
// product's release, a rolling build, or a release with no version.
func ReleaseVersion(r github.Release, prefix string) (string, bool) {
	p, ver, rolling, ok := SplitTag(r.Tag)
	if rolling || p != prefix {
		return "", false
	}
	if ok {
		return ver, true
	}
	return versionInTitle(r.Name)
}

// versionInTitle returns the first word of a title that is a version.
func versionInTitle(title string) (string, bool) {
	for _, word := range strings.Fields(title) {
		word = strings.Trim(word, "()[]{},:;\"'")
		if word == "" || !strings.ContainsAny(word[:min(2, len(word))], "0123456789") {
			continue
		}
		if v, ok := version.FromTag(word); ok {
			return v, true
		}
	}
	return "", false
}

// A Product is one of the programs a repository publishes, told apart by
// tag prefix.
type Product struct {
	Prefix  string
	Name    string // readable, for the question
	Rolling bool   // not supported in 0.5.0
	// HasFile: a release of it has a file for this system.
	HasFile bool
	// OnlyPrereleases: every release of it seen is a pre-release; older ones
	// may not be.
	OnlyPrereleases bool
	// First and Last are its oldest and newest releases' dates among
	// those seen.
	First, Last time.Time
}

// Products returns the products among a repository's recent releases,
// those with the newest release first.
func Products(releases []github.Release, t Target) []Product {
	var out []Product
	index := map[string]int{}
	for _, r := range releases {
		prefix, _, rolling, _ := SplitTag(r.Tag)
		i, seen := index[prefix]
		if !seen {
			i = len(out)
			index[prefix] = i
			out = append(out, Product{Prefix: prefix, Rolling: rolling, OnlyPrereleases: true, First: r.Published, Last: r.Published})
		}
		p := &out[i]
		if !r.Prerelease {
			p.OnlyPrereleases = false
		}
		if r.Published.Before(p.First) {
			p.First = r.Published
		}
		if r.Published.After(p.Last) {
			p.Last = r.Published
		}
		ver, ok := ReleaseVersion(r, prefix)
		if rolling {
			ver, ok = "", true
		}
		if ok && !p.HasFile && ChooseFile(assetNames(r), ver, t, FileOptions{}).Found() {
			p.HasFile = true
		}
		if p.Name == "" {
			p.Name = productName(r, prefix, ver, t)
		}
	}
	// Two products with one name: the raw prefixes tell them apart.
	count := map[string]int{}
	for _, p := range out {
		count[strings.ToLower(p.Name)]++
	}
	for i := range out {
		if count[strings.ToLower(out[i].Name)] > 1 {
			out[i].Name = prefixName(out[i].Prefix, out[i].Name)
		}
	}
	slices.SortStableFunc(out, func(a, b Product) int { return b.Last.Compare(a.Last) })
	return out
}

// Choosable returns the products that can be chosen: not rolling, with a
// file for this system. One is taken silently; more mean asking.
func Choosable(products []Product) []Product {
	return slices.DeleteFunc(slices.Clone(products), func(p Product) bool { return p.Rolling || !p.HasFile })
}

// productName returns a readable name for a product from one of its
// releases: the title before the version, else the file name before the
// version, else the prefix. A title that only repeats the tag (Ente's
// "auth-v4.4.27") says nothing.
func productName(r github.Release, prefix, ver string, t Target) string {
	if r.Name != "" && !strings.EqualFold(strings.TrimSpace(r.Name), r.Tag) {
		if ver == "" {
			return strings.TrimSpace(r.Name)
		}
		if i := strings.Index(r.Name, ver); i > 0 {
			if name := trimName(r.Name[:i]); name != "" {
				return name
			}
		}
	}
	if ver != "" {
		c := ChooseFile(assetNames(r), ver, t, FileOptions{})
		file := c.File
		if file == "" && len(c.Ask) > 0 {
			file = c.Ask[0]
		}
		if i := strings.Index(strings.ToLower(file), strings.ToLower(ver)); i > 0 {
			if name := trimName(file[:i]); name != "" {
				return name
			}
		}
	}
	return prefixName(prefix, "")
}

func trimName(s string) string { return strings.Trim(s, " -_:.vV") }

func prefixName(prefix, fallback string) string {
	if name := strings.Trim(prefix, " -_./@"); name != "" {
		return name
	}
	return fallback
}

func assetNames(r github.Release) []string {
	var names []string
	for _, a := range r.Assets {
		names = append(names, a.Name)
	}
	return names
}

// RenamedProduct returns a product that may be the chosen one under a new
// tag prefix: unknown when the product was chosen, with a file for
// this system, and first seen after the chosen product's last release (or
// the chosen one has none among these releases).
func RenamedProduct(products []Product, chosen string, known []string) (Product, bool) {
	var last time.Time
	for _, p := range products {
		if p.Prefix == chosen {
			last = p.Last
		}
	}
	for _, p := range products {
		if p.Rolling || !p.HasFile || p.Prefix == chosen || slices.Contains(known, p.Prefix) {
			continue
		}
		if last.IsZero() || p.First.After(last) {
			return p, true
		}
	}
	return Product{}, false
}

// ReleaseOptions are a program's choices for its releases.
type ReleaseOptions struct {
	Program     string // its name, for the log
	Prefix      string
	Prereleases bool     // follow pre-releases
	Skipped     []string // versions never offered
	// Version, when set, is the only version wanted: a pre-release or a
	// skipped one too.
	Version string
}

// wants reports whether o allows the release r, of version ver.
func (o ReleaseOptions) wants(r github.Release, ver string) bool {
	if o.Version != "" {
		return SameVersion(ver, o.Version)
	}
	return (!r.Prerelease || o.Prereleases) && !skipped(ver, o.Skipped)
}

// SameVersion reports whether a and b are one version, however written.
func SameVersion(a, b string) bool {
	c, ok := version.Compare(a, b)
	return a == b || ok && c == 0
}

// A Candidate is a release with its version and file.
type Candidate struct {
	Release github.Release
	Version string
	File    FileChoice
}

// OlderThan reports whether d is an update for c: a higher version or, when
// the two can't be compared, a later release.
func (c Candidate) OlderThan(d Candidate) bool {
	cmp, ok := version.Compare(d.Version, c.Version)
	if !ok {
		return d.Release.Published.After(c.Release.Published)
	}
	return cmp > 0
}

// A ReleaseChoice is ChooseRelease's answer.
type ReleaseChoice struct {
	// Best is the release to offer: the highest version with a file. Its
	// Release is zero when nothing on the page matched.
	Best Candidate
	// Reset is a release published long after Best with a lower version,
	// so the numbering may have been reset: check says so.
	Reset *Candidate
}

// Found reports whether a release was found.
func (c ReleaseChoice) Found() bool { return c.Best.Version != "" }

// ChooseRelease chooses from one page of releases: the highest
// version among the product's releases that match (a file for this system,
// by match), pre-releases only when followed, skipped versions left out;
// the same version twice, or versions that can't be compared ("1.27b"
// and "1.27.1b"): the newer release. match returns the release's
// file.
func ChooseRelease(page []github.Release, o ReleaseOptions, match func(r github.Release, ver string) FileChoice) ReleaseChoice {
	var cands []Candidate
	for _, r := range page {
		ver, ok := ReleaseVersion(r, o.Prefix)
		if !ok || !o.wants(r, ver) {
			continue
		}
		if file := match(r, ver); file.Found() {
			cands = append(cands, Candidate{r, ver, file})
		}
	}
	var choice ReleaseChoice
	if len(cands) == 0 {
		return choice
	}
	// A version a higher one beats is out, however new; what's left is one
	// version, or several that can't be compared: the newest release wins.
	beaten := func(c Candidate) bool {
		return slices.ContainsFunc(cands, func(d Candidate) bool {
			cmp, ok := version.Compare(d.Version, c.Version)
			return ok && cmp > 0
		})
	}
	var best Candidate
	for _, c := range cands {
		if !beaten(c) && (best.Version == "" || c.Release.Published.After(best.Release.Published)) {
			best = c
		}
	}
	choice.Best = best
	newest := cands[0]
	for _, c := range cands[1:] {
		if c.Release.Published.After(newest.Release.Published) {
			newest = c
		}
	}
	if newest.Release.Published.Sub(best.Release.Published) > resetGap {
		choice.Reset = &newest
	}
	return choice
}

// skipped reports whether ver is one of the skipped versions.
func skipped(ver string, skip []string) bool {
	return slices.ContainsFunc(skip, func(s string) bool { return SameVersion(ver, s) })
}

// MissesSinceMatch returns how many of the product's releases, newest
// first by date, have no matching file before the newest one that has:
// MissRun or more means relup shows one line. Releases relup wouldn't offer
// (pre-releases not followed) don't count.
func MissesSinceMatch(page []github.Release, o ReleaseOptions, match func(r github.Release, ver string) FileChoice) int {
	rels := slices.Clone(page)
	slices.SortStableFunc(rels, func(a, b github.Release) int { return b.Published.Compare(a.Published) })
	misses := 0
	for _, r := range rels {
		ver, ok := ReleaseVersion(r, o.Prefix)
		if !ok || (r.Prerelease && !o.Prereleases) {
			continue
		}
		if match(r, ver).Found() {
			return misses
		}
		misses++
	}
	return misses
}
