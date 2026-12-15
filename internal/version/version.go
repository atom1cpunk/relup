// Package version reads versions from release tags and package managers
// and compares them (GO-PLAN.md, 5b). Everything here is a pure function on
// strings from outside, so it never panics on any input.
package version

import (
	"strings"
)

// FromTag returns the version a release tag names: the tag without a
// leading "v" (a product's prefix, "auth-v4.4.27", is removed before, 4c).
// It reports false when the tag names no version: it doesn't start with a
// digit, or has characters other than letters, digits, ".", "_", "+" and
// "-", which a version must not have since it names folders (15.1).
func FromTag(tag string) (string, bool) {
	v := strings.TrimPrefix(strings.TrimPrefix(tag, "v"), "V")
	if v == "" || !isDigit(v[0]) {
		return "", false
	}
	for i := range len(v) {
		c := v[i]
		if !isDigit(c) && !isLetter(c) && c != '.' && c != '_' && c != '+' && c != '-' {
			return "", false
		}
	}
	return v, true
}

// FromRPM returns the upstream version in an rpm version: without the epoch
// ("2:") and the release ("-1.fc45"). "~" (before) and "^" (after) stay.
func FromRPM(evr string) string {
	return withoutEpochAndRelease(evr)
}

// FromDeb returns the upstream version in a Debian version: without the
// epoch ("1:") and the Debian revision (after the last "-": "-0ppa1",
// "-1ubuntu2").
func FromDeb(v string) string {
	return withoutEpochAndRelease(v)
}

// FromPacman returns the upstream version in a pacman version: without the
// epoch ("1:") and the package release ("-2").
func FromPacman(v string) string {
	return withoutEpochAndRelease(v)
}

// withoutEpochAndRelease removes "epoch:" before and "-release" after the
// last "-", the form the three package managers share.
func withoutEpochAndRelease(v string) string {
	if i := strings.IndexByte(v, ':'); i >= 0 && i < len(v)-1 && allDigits(v[:i]) {
		v = v[i+1:]
	}
	if i := strings.LastIndexByte(v, '-'); i > 0 {
		v = v[:i]
	}
	return v
}

// Compare compares the versions a and b: -1 if a is older, 0 if they're
// the same version, +1 if a is newer. ok is false when they can't be
// compared reliably (a word in one where the other has a number, "1.25b"
// and "1.25.1"); the caller then says so and asks, never guesses (5b.6).
//
// The rules (5b.1, 5b.2):
//   - A version is a list of numbers and words, ignoring case and the
//     separators between them: "beta.1" = "beta1" = "beta-1".
//   - Numbers compare as numbers, "1.10" > "1.9"; missing ones count as
//     zero, "1.0" = "1.0.0".
//   - The pre-release words come before the final version, in this order:
//     dev < alpha < beta < pre = preview < rc < final. So does anything
//     after a "~" (rpm and Debian: "1.2.3~git5" < "1.2.3").
//   - Other words compare as text and come after the final version:
//     "1.1.1b" < "1.1.1c", "1.1.1" < "1.1.1b".
func Compare(a, b string) (cmp int, ok bool) {
	ta, tb := tokens(a), tokens(b)
	for i := 0; ; i++ {
		if i >= len(ta) && i >= len(tb) {
			return 0, true
		}
		if i >= len(ta) {
			return -restSign(tb[i:]), true
		}
		if i >= len(tb) {
			return restSign(ta[i:]), true
		}
		x, y := ta[i], tb[i]
		switch {
		case x.num && y.num:
			if c := compareNumbers(x.text, y.text); c != 0 {
				return c, true
			}
		case !x.num && !y.num:
			if c := compareWords(x, y); c != 0 {
				return c, true
			}
		default:
			// A number against a word: a pre-release word is older than
			// any ordinary number; an ordinary word can't be placed.
			if x.num && y.pre && !x.pre {
				return 1, true
			}
			if y.num && x.pre && !y.pre {
				return -1, true
			}
			return 0, false
		}
	}
}

// A token is one number or word of a version.
type token struct {
	num  bool
	text string // a number without leading zeros, or a lowercase word
	// pre marks a pre-release: a pre-release word, or a word or number
	// right after a "~".
	pre bool
	// rank orders pre-release words: -1 for a word after "~" that isn't
	// one of them (older than any), then 0 dev … 4 rc.
	rank int
}

// preRank returns the rank of a pre-release word, oldest first.
func preRank(word string) (int, bool) {
	switch word {
	case "dev":
		return 0, true
	case "alpha":
		return 1, true
	case "beta":
		return 2, true
	case "pre", "preview":
		return 3, true
	case "rc":
		return 4, true
	}
	return 0, false
}

// tokens splits v into its numbers and words.
func tokens(v string) []token {
	v = strings.ToLower(v)
	var out []token
	tilde := false
	for i := 0; i < len(v); {
		c := v[i]
		j := i + 1
		switch {
		case isDigit(c):
			for j < len(v) && isDigit(v[j]) {
				j++
			}
			n := strings.TrimLeft(v[i:j], "0")
			if n == "" {
				n = "0"
			}
			out = append(out, token{num: true, text: n, pre: tilde})
			tilde = false
		case isLetter(c):
			for j < len(v) && isLetter(v[j]) {
				j++
			}
			w := v[i:j]
			rank, known := preRank(w)
			if !known {
				rank = -1
			}
			out = append(out, token{text: w, pre: known || tilde, rank: rank})
			tilde = false
		case c == '~':
			tilde = true
		}
		i = j
	}
	return out
}

// restSign is the sign of the tokens one version has past the end of the
// other: +1 if they make it newer ("1.0.1" past "1.0"), -1 if older
// ("1.0-beta" past "1.0"), 0 if they're only zeros ("1.0.0" past "1.0").
func restSign(rest []token) int {
	for _, t := range rest {
		switch {
		case t.pre:
			return -1
		case t.num && t.text == "0":
			continue
		default:
			return 1
		}
	}
	return 0
}

// compareNumbers compares two numbers without leading zeros, of any length.
func compareNumbers(a, b string) int {
	if len(a) != len(b) {
		return sign(len(a) - len(b))
	}
	return strings.Compare(a, b)
}

// compareWords compares two words: pre-release words by rank, before other
// words, which compare as text.
func compareWords(a, b token) int {
	switch {
	case a.pre && b.pre:
		if a.rank != b.rank {
			return sign(a.rank - b.rank)
		}
		return strings.Compare(a.text, b.text)
	case a.pre:
		return -1
	case b.pre:
		return 1
	default:
		return strings.Compare(a.text, b.text)
	}
}

func sign(n int) int {
	switch {
	case n < 0:
		return -1
	case n > 0:
		return 1
	}
	return 0
}

func isDigit(c byte) bool  { return '0' <= c && c <= '9' }
func isLetter(c byte) bool { return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') }

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if !isDigit(s[i]) {
			return false
		}
	}
	return true
}
