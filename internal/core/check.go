package core

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/version"
)

// ErrNoProgram reports a name that isn't a tracked program.
var ErrNoProgram = errors.New("no such program")

// FindProgram returns the index in c.Programs of the program arg names:
// its short name, or owner/repo when one program comes from that
// repository.
func FindProgram(c store.Config, arg string) (int, error) {
	for i, p := range c.Programs {
		if p.Name == arg {
			return i, nil
		}
	}
	owner, repo, ok := github.ParseRef(arg)
	if !ok {
		return -1, fmt.Errorf("%w: %s", ErrNoProgram, arg)
	}
	found := -1
	var names []string
	for i, p := range c.Programs {
		if strings.EqualFold(p.Owner, owner) && strings.EqualFold(p.Repo, repo) {
			found = i
			names = append(names, p.Name)
		}
	}
	switch len(names) {
	case 0:
		return -1, fmt.Errorf("%w: %s", ErrNoProgram, arg)
	case 1:
		return found, nil
	}
	return -1, fmt.Errorf("%s has %d programs: name one of %s", arg, len(names), strings.Join(names, ", "))
}

// NameInFile returns the program's name that a release file's name starts
// with, lowercased: "zen" for "zen-x86_64.AppImage", "ripgrep" for
// "ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz". "" when it starts with
// something else, such as a version or a system. repo is the repository's
// name: "cargo-release" is a name when the repository is called that.
func NameInFile(file, repo string) string {
	lower := strings.ToLower(file)
	if kind, _, ending := kindOf(lower); kind != NoKind {
		lower = strings.TrimSuffix(lower, strings.ToLower(ending))
	}
	words := nameWords(lower)
	n := 0
	for n < len(words) && !aboutFile(words[n].text) && !notLinux(words[n].text) {
		n++
	}
	for n > 0 && aboutBuild(words[n-1].text) && lower[:words[n-1].end] != strings.ToLower(repo) {
		n--
	}
	if n == 0 {
		return ""
	}
	return lower[:words[n-1].end]
}

// NameInArchive returns the name of a program from its file's name in an
// archive, lowercased: the whole of it ("cargo-release", "wasm-opt"), but
// for a version, system or processor after it, and ".sh".
func NameInArchive(file string) string {
	lower := strings.TrimSuffix(strings.ToLower(file), ".sh")
	words := nameWords(lower)
	for i, w := range words {
		if i > 0 && aboutFile(w.text) {
			return lower[:words[i-1].end]
		}
	}
	return lower
}

// A nameWord is a word of a file's name, and where it ends.
type nameWord struct {
	text string
	end  int
}

// nameWords splits a file's name into its words. One that starts with a
// separator has an empty first word.
func nameWords(lower string) []nameWord {
	var words []nameWord
	start := 0
	for i := range len(lower) + 1 {
		if i == len(lower) || strings.IndexByte("-_. ", lower[i]) >= 0 {
			words = append(words, nameWord{lower[start:i], i})
			start = i + 1
		}
	}
	return words
}

// versionWord matches a word of a file name that is part of a version.
var versionWord = regexp.MustCompile(`^v?[0-9]+[a-z]?[0-9]*$`)

// aboutFile reports whether a word is a version, Linux or a processor.
func aboutFile(word string) bool {
	return word == "" || strings.HasPrefix(word, "linux") || versionWord.MatchString(word) || archOf(word) != ""
}

// aboutBuild reports whether a word at the end of a name says how the file
// was built.
func aboutBuild(word string) bool {
	switch word {
	case "gnu", "musl", "glibc", "static", "unknown", "release", "latest", "stable", "portable", "bin", "appimage":
		return true
	}
	return false
}

// ProgramName returns a short name for a new program: the program's own, if
// known (NameInFile, NameInArchive), or else the repository's, lowercased,
// with the product's prefix for a repository with several products
// ("ente-auth"). When that name is taken, or is reserved (relup's
// own command name), taken is that name and name is the first free
// one with a number ("localsend-2"): add asks for another name, offering
// it. Names keep to CheckName's characters.
func ProgramName(c store.Config, own string, repo github.Repo, product string, several bool, reserved string) (name, taken string) {
	base := strings.ToLower(repo.Name)
	if p := strings.ToLower(strings.Trim(product, " -_./@")); several && p != "" {
		if strings.HasPrefix(p, base) {
			base = p
		} else {
			base += "-" + p
		}
	}
	// With several products, a file called as the repository doesn't tell
	// which one it is.
	if own != "" && (!several || own != strings.ToLower(repo.Name)) {
		base = own
	}
	base = strings.Map(func(r rune) rune {
		if ('a' <= r && r <= 'z') || ('0' <= r && r <= '9') || strings.ContainsRune("._+-", r) {
			return r
		}
		return '-'
	}, base)
	base = strings.TrimLeft(base, ".-")
	if len(base) > MaxNameLen-4 { // room for a number: "-99"
		base = base[:MaxNameLen-4]
	}
	if base == "" {
		base = "program"
	}
	name = base
	for i := 2; nameTaken(c, name, reserved); i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	if name != base {
		taken = base
	}
	return name, taken
}

// MaxNameLen is the longest program name: names reach file names later.
const MaxNameLen = 64

// CheckName reports why name can't be a new program's name, or nil: it
// has only letters, digits, ".", "_", "+" and "-", and at most MaxNameLen
// of them, isn't reserved (relup's own name) and no other program has it.
func CheckName(c store.Config, name, reserved string) error {
	if name == "" || name[0] == '.' || name[0] == '-' {
		return errors.New("a name starts with a letter, a digit, _ or +")
	}
	if len(name) > MaxNameLen {
		return fmt.Errorf("a name has at most %d characters", MaxNameLen)
	}
	for _, r := range name {
		ok := ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || ('0' <= r && r <= '9') || strings.ContainsRune("._+-", r)
		if !ok {
			return errors.New("a name has only letters, digits, ., _, + and -")
		}
	}
	if strings.EqualFold(name, reserved) {
		return fmt.Errorf("%s is %s's own name", name, reserved)
	}
	if nameTaken(c, name, "") {
		return fmt.Errorf("another program is called %s", name)
	}
	return nil
}

// Others returns c without the program p, for checking a new name for p.
func Others(c store.Config, p store.Program) store.Config {
	c.Programs = slices.DeleteFunc(slices.Clone(c.Programs), func(q store.Program) bool { return q.Name == p.Name })
	return c
}

// nameTaken reports whether a program or its command is called name, or name is reserved;
// case is ignored, so two names never differ only by it.
func nameTaken(c store.Config, name, reserved string) bool {
	if reserved != "" && strings.EqualFold(name, reserved) {
		return true
	}
	for _, p := range c.Programs {
		if strings.EqualFold(p.Name, name) || strings.EqualFold(p.CommandName(), name) {
			return true
		}
	}
	return false
}

// worse returns the answer source that says less: one GitHub couldn't
// confirm, else the older.
func worse(a, b github.From) github.From {
	switch {
	case a.Saved.IsZero():
		return b
	case b.Saved.IsZero():
		return a
	case (a.Problem != nil) != (b.Problem != nil):
		if a.Problem != nil {
			return a
		}
		return b
	case b.Saved.Before(a.Saved):
		return b
	}
	return a
}

// A Search is what FindRelease found.
type Search struct {
	Choice ReleaseChoice
	// FirstPage is the first page of releases, for the checks that look
	// at recent releases (products, misses, the owner).
	FirstPage []github.Release
	// GaveUp: no matching release in MaxPages pages.
	GaveUp bool
	From   github.From
}

// FindRelease reads a repository's releases a page at a time, up to
// MaxPages, until a page has a matching release.
func FindRelease(ctx context.Context, s *github.Session, repoID int64, o ReleaseOptions, match func(github.Release, string) FileChoice) (Search, error) {
	var res Search
	for page := 1; page <= MaxPages; page++ {
		releases, more, from, err := s.Releases(ctx, repoID, page)
		if err != nil {
			return res, err
		}
		res.From = worse(res.From, from)
		if page == 1 {
			res.FirstPage = releases
		}
		res.Choice = ChooseRelease(releases, o, match)
		explain(s.Log.For(o.Program), releases, o, match, res.Choice.Best)
		if res.Choice.Found() {
			return res, nil
		}
		if !more {
			return res, nil
		}
	}
	res.GaveUp = true
	return res, nil
}

// explain logs, for --debug, why best was chosen from a page of releases: the
// file it has, and for each release published after it, why not that one.
func explain(log *store.Log, page []github.Release, o ReleaseOptions, match func(github.Release, string) FileChoice, best Candidate) {
	for _, r := range page {
		if best.Version != "" && !r.Published.After(best.Release.Published) {
			continue
		}
		ver, ok := ReleaseVersion(r, o.Prefix)
		why := ""
		switch {
		case !ok:
			why = "another product, or no version in its tag"
		case o.Version != "" && !SameVersion(ver, o.Version):
			why = "not the version wanted"
		case r.Prerelease && !o.Prereleases && o.Version == "":
			why = "a pre-release"
		case !o.wants(r, ver):
			why = "skipped"
		case !match(r, ver).Found():
			why = "no file that suits, among " + strings.Join(assetNames(r), ", ")
		default:
			why = "a lower version than " + best.Version
		}
		log.Debugf("release %s not chosen: %s", r.Tag, why)
	}
	if best.Version == "" {
		return
	}
	file := best.File.File
	if file == "" {
		file = "one of " + strings.Join(best.File.Ask, ", ")
	}
	log.Debugf("release %s chosen, file %s, among %s", best.Release.Tag, file, strings.Join(assetNames(best.Release), ", "))
}

// Matcher returns the function that finds a program's file in a release:
// its remembered pattern, or else the choosing rules.
func Matcher(p store.Program, t Target) func(github.Release, string) FileChoice {
	return func(r github.Release, ver string) FileChoice {
		if p.FilePattern != "" {
			return withoutCopies(r, ChooseByPattern(assetNames(r), p.FilePattern, ver, t))
		}
		return withoutCopies(r, ChooseFile(assetNames(r), ver, t, FileOptions{SingleFile: p.SingleFile}))
	}
}

// sameKind chooses a release's file of the kind of p's file, whatever its name.
func sameKind(p store.Program, t Target, r github.Release, ver string) FileChoice {
	return withoutCopies(r, ChooseFile(assetNames(r), ver, t, FileOptions{Only: KindOfFile(p.FilePattern)}))
}

// renamedMatcher is Matcher, but in a release with no file that p's pattern
// describes, the user is to be asked about those of the same kind: projects
// rename their files, and only the user knows which one is the program.
func renamedMatcher(p store.Program, t Target) func(github.Release, string) FileChoice {
	match := Matcher(p, t)
	return func(r github.Release, ver string) FileChoice {
		c := match(r, ver)
		if c.Found() || p.FilePattern == "" {
			return c
		}
		if c = sameKind(p, t, r, ver); c.File != "" {
			c.Ask, c.File = []string{c.File}, ""
		}
		c.Renamed = c.Found()
		return c
	}
}

// withoutCopies leaves one of the files to ask about that are the same by
// their digests, and nothing to ask when only one is left.
func withoutCopies(r github.Release, c FileChoice) FileChoice {
	digests := map[string]string{}
	for _, a := range r.Assets {
		digests[a.Name] = a.Digest
	}
	seen := map[string]bool{}
	var ask []string
	for _, name := range c.Ask {
		d := digests[name]
		if d != "" && seen[d] {
			continue
		}
		seen[d] = true
		ask = append(ask, name)
	}
	if len(ask) == 1 && len(c.Ask) > 1 {
		return FileChoice{File: ask[0], Kind: c.Kind}
	}
	c.Ask = ask
	return c
}

// A Check is what checking one program found.
type Check struct {
	Program store.Program
	// Installed is the installed version; "" when nothing is recorded.
	Installed string
	// SelfUpdated: the program updated itself. Installed is the release its
	// file is of then, or "".
	SelfUpdated bool
	Search      Search
	// Update: a newer version than the installed one.
	Update bool
	// InstalledNewer: the installed version is newer than any release;
	// never downgraded.
	InstalledNewer bool
	// CantCompare: the installed and newest versions can't be compared, and
	// neither can their dates: the installed one's isn't known.
	CantCompare bool
	// MovedTo is the repository's new owner/name, read from its releases'
	// addresses, when it changed.
	MovedTo string
	// RenamedProduct is a product that may be this one under a new prefix.
	RenamedProduct *Product
	// Misses is how many recent releases had no file for the program, not
	// even one to ask about.
	Misses int
}

// CheckProgram checks one program against GitHub's releases. installed is
// what relup recorded about it, empty for nothing; for a program that updated
// itself, what Now.Shown returns.
func CheckProgram(ctx context.Context, s *github.Session, p store.Program, t Target, installed store.ProgramState) (Check, error) {
	c := Check{Program: p, Installed: installed.Version, SelfUpdated: installed.Name != "" && installed.Version == ""}
	opts := ReleaseOptions{Program: p.Name, Prefix: p.Product, Prereleases: p.Prereleases, Skipped: p.Skipped}
	match := renamedMatcher(p, t)
	search, err := FindRelease(ctx, s, p.RepoID, opts, match)
	c.Search = search
	if err != nil {
		return c, err
	}
	if c.SelfUpdated {
		installed.Version, installed.Released = releaseOf(search.FirstPage, p, installed.SHA256)
		c.Installed = installed.Version
	}
	c.MovedTo = movedTo(p, search.FirstPage)
	if prod, ok := RenamedProduct(Products(search.FirstPage, t), p.Product, p.Prefixes); ok {
		c.RenamedProduct = &prod
	}
	c.Misses = MissesSinceMatch(search.FirstPage, opts, match)
	if newest := search.Choice.Best; newest.Version != "" && installed.Version != "" {
		cmp, ok := version.Compare(newest.Version, installed.Version)
		switch {
		case !ok && installed.Released.IsZero():
			c.CantCompare = true
		case !ok:
			c.Update = newest.Release.Published.After(installed.Released)
		case cmp > 0:
			c.Update = true
		case cmp < 0:
			c.InstalledNewer = true
		}
	}
	return c, nil
}

// releaseOf returns the version and date of the release of p that has a file
// with the digest sum, or "".
func releaseOf(releases []github.Release, p store.Program, sum string) (string, time.Time) {
	for _, r := range releases {
		ver, ok := ReleaseVersion(r, p.Product)
		if ok && sum != "" && slices.ContainsFunc(r.Assets, func(a github.Asset) bool { return strings.EqualFold(a.Digest, "sha256:"+sum) }) {
			return ver, r.Published
		}
	}
	return "", time.Time{}
}

// movedTo returns the owner/name of p's repository, read from its releases'
// addresses, when it changed; else "".
func movedTo(p store.Program, releases []github.Release) string {
	for _, r := range releases {
		if r.Owner == "" {
			continue
		}
		if !strings.EqualFold(r.Owner, p.Owner) || !strings.EqualFold(r.Repo, p.Repo) {
			return r.Owner + "/" + r.Repo
		}
		break
	}
	return ""
}

// FindVersion looks for the release of the program p that is version ver.
// The file is the one p's pattern describes, or, since files were often
// named differently in the past, one of the same kind. That one is to be asked
// about when the user may have chosen p's file among several: when the newest
// release has several of that kind.
func FindVersion(ctx context.Context, s *github.Session, p store.Program, t Target, ver string) (Check, error) {
	match := Matcher(p, t)
	other := false // the release's file isn't the pattern's
	either := func(r github.Release, ver string) FileChoice {
		c := match(r, ver)
		other = !c.Found() && p.FilePattern != ""
		if other {
			return sameKind(p, t, r, ver)
		}
		return c
	}
	search, err := FindRelease(ctx, s, p.RepoID, ReleaseOptions{Program: p.Name, Prefix: p.Product, Version: ver}, either)
	if best := &search.Choice.Best; err == nil && best.File.File != "" {
		either(best.Release, best.Version)
		newest := ChooseRelease(search.FirstPage, ReleaseOptions{Prefix: p.Product, Prereleases: p.Prereleases}, match).Best
		if other && newest.Version != "" && len(sameKind(p, t, newest.Release, newest.Version).Ask) > 0 {
			best.File = FileChoice{Ask: []string{best.File.File}, Kind: best.File.Kind}
		}
	}
	return Check{Program: p, Search: search, MovedTo: movedTo(p, search.FirstPage)}, err
}

// Age says how long ago t was, for "checked 20 min ago".
func Age(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d.Hours()))
	}
	return fmt.Sprintf("%d days ago", int(d.Hours()/24))
}
