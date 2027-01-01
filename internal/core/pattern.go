package core

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

// FilePattern returns the pattern relup remembers from a chosen file name:
// the version left variable ("{version}"), with a build number after it
// optional, and a distribution tag for this system filled from the system
// at each check ("{release}", "{codename}", "{ubuntu-codename}",
// "{debian-codename}"), so the fc46 file is chosen after an upgrade to
// Fedora 46. "" for a name with braces or that isn't UTF-8, which can't be
// a pattern.
func FilePattern(name, ver string, t Target) string {
	if strings.ContainsAny(name, "{}") || !utf8.ValidString(name) {
		return ""
	}
	pattern := name
	for _, v := range versionSpellings(ver) {
		i := strings.Index(pattern, v)
		if i < 0 {
			continue
		}
		rest := pattern[i+len(v):]
		if m := buildPattern.FindStringSubmatch(rest); m != nil {
			rest = rest[len(m[1])+1:]
		}
		pattern = pattern[:i] + "{version}" + rest
		break
	}
	lower := strings.ToLower(pattern)
	for _, tok := range tokens(lower) {
		tag, ok := readTag(tok, t.OS)
		if !ok || fit(tag, t.OS) != tagThis {
			continue
		}
		i := strings.Index(lower, tok)
		if i < 0 {
			continue
		}
		var part, holder string
		switch {
		case tag.release != "":
			part, holder = tag.release, "{release}"
		case tag.codename == t.OS.UbuntuCodename:
			part, holder = tag.codename, "{ubuntu-codename}"
		case tag.codename == t.OS.DebianCodename:
			part, holder = tag.codename, "{debian-codename}"
		default:
			part, holder = tag.codename, "{codename}"
		}
		j := strings.LastIndex(lower[i:i+len(tok)], part)
		if j < 0 {
			continue
		}
		start := i + j
		pattern = pattern[:start] + holder + pattern[start+len(part):]
		break
	}
	return pattern
}

// PatternFor is FilePattern for a file of version ver, which may not be the
// newest: projects rename their files, so when the newest release has none that
// the pattern describes, it returns the pattern of that release's own file of
// the same kind, or "" when it has several, for update to ask.
func PatternFor(name, ver string, newest Candidate, t Target) string {
	pattern := FilePattern(name, ver, t)
	switch {
	case newest.File.Kind != KindOfFile(name), ChooseByPattern(assetNames(newest.Release), pattern, newest.Version, t).Found():
		return pattern
	case newest.File.File != "":
		return FilePattern(newest.File.File, newest.Version, t)
	}
	return ""
}

// insidePath returns a program's path in the archive of version ver as relup
// remembers it: with "{version}" wherever the version is a word of its own
// ("tool-1.0/bin/tool"), so the same path in another version's archive gives
// the same text.
func insidePath(name, ver string) string {
	for _, v := range versionSpellings(ver) {
		word := regexp.MustCompile(`(^|[^0-9A-Za-z.]|(?:^|[^0-9A-Za-z])[vV])` + regexp.QuoteMeta(v) + `($|[^0-9A-Za-z.]|\.[^0-9])`)
		for range 2 { // the character between two versions belongs to one match only
			name = word.ReplaceAllString(name, "${1}{version}${2}")
		}
	}
	return name
}

// placeholder finds a pattern's placeholders.
var placeholder = regexp.MustCompile(`\{(version|release|codename|ubuntu-codename|debian-codename)\}`)

// MatchPattern reports whether name is the file a pattern describes in a
// release of version ver, on the system t.
func MatchPattern(pattern, name, ver string, t Target) bool {
	if pattern == "" {
		return false
	}
	var b strings.Builder
	b.WriteString("^")
	last := 0
	for _, m := range placeholder.FindAllStringSubmatchIndex(pattern, -1) {
		b.WriteString(regexp.QuoteMeta(pattern[last:m[0]]))
		last = m[1]
		var value string
		switch pattern[m[2]:m[3]] {
		case "version":
			var alts []string
			for _, v := range versionSpellings(ver) {
				alts = append(alts, regexp.QuoteMeta(v))
			}
			if len(alts) == 0 {
				return false
			}
			b.WriteString("(?:" + strings.Join(alts, "|") + ")(?:[-_][0-9]{1,4})?")
			continue
		case "release":
			value = t.OS.VersionID
		case "ubuntu-codename":
			value = t.OS.UbuntuCodename
		case "debian-codename":
			value = t.OS.DebianCodename
		default:
			value = t.OS.Codename
		}
		if value == "" {
			return false
		}
		b.WriteString("(?i:" + regexp.QuoteMeta(value) + ")")
	}
	b.WriteString(regexp.QuoteMeta(pattern[last:]) + "$")
	re, err := regexp.Compile(b.String())
	return err == nil && re.MatchString(name)
}

// ChooseByPattern returns the release file a remembered pattern describes:
// the one that matches, or of several (with and without a build number)
// the highest build; nothing if none matches (the release is skipped
// quietly).
func ChooseByPattern(names []string, pattern, ver string, t Target) FileChoice {
	var cands []fileFacts
	for _, name := range names {
		if MatchPattern(pattern, name, ver, t) {
			cands = append(cands, classify(name, t))
		}
	}
	switch len(cands) {
	case 0:
		return FileChoice{}
	case 1:
		return FileChoice{File: cands[0].name, Kind: cands[0].kind}
	}
	cands = sameBuild(cands, ver)
	if len(cands) == 1 {
		return FileChoice{File: cands[0].name, Kind: cands[0].kind}
	}
	return FileChoice{Ask: fileNames(cands), Kind: cands[0].kind}
}
