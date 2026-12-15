// Package safetext cleans text from outside (GitHub, key owners' names, a
// package tool's output, a server's error) before relup shows or logs it
// (GO-PLAN.md, 15.6): in one place, so no source can be forgotten.
//
// Cleaning removes control and format characters (Unicode Cc and Cf, among
// them the bidi controls that reorder text on screen), repairs invalid
// UTF-8, and replaces check and cross marks, so outside text can't imitate
// relup's own labels ("✓ signed"). Words such as "signed" or "verified" are
// left alone.
package safetext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// markReplacement stands in for a check or cross mark.
const markReplacement = '?'

// Line returns s cleaned for one line of output: tabs and line breaks
// become spaces.
func Line(s string) string {
	return clean(s, false)
}

// Text returns s cleaned for output where the layout allows several lines:
// tabs and newlines stay; a carriage return is dropped.
func Text(s string) string {
	return clean(s, true)
}

func clean(s string, multiline bool) string {
	if isClean(s, multiline) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		i += size
		switch {
		case r == utf8.RuneError && size <= 1:
			b.WriteRune(utf8.RuneError) // invalid UTF-8
		case r == '\t' || r == '\n':
			if multiline {
				b.WriteRune(r)
			} else {
				b.WriteByte(' ')
			}
		case r == '\r' && !multiline:
			b.WriteByte(' ')
		case isControlOrFormat(r):
			// dropped
		case isMark(r):
			b.WriteRune(markReplacement)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// isClean reports whether s needs no change, so most strings are returned
// without copying.
func isClean(s string, multiline bool) bool {
	for i, r := range s {
		if r == utf8.RuneError {
			if _, size := utf8.DecodeRuneInString(s[i:]); size <= 1 {
				return false
			}
		}
		if (r == '\t' || r == '\n') && multiline {
			continue
		}
		if isControlOrFormat(r) || isMark(r) {
			return false
		}
	}
	return true
}

// isControlOrFormat reports whether r is a control (Cc) or format (Cf)
// character: invisible, or able to change how the text around it shows.
func isControlOrFormat(r rune) bool {
	return unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r)
}

// isMark reports whether r is a check or cross mark, the class of
// characters relup's labels use.
func isMark(r rune) bool {
	switch r {
	case '✓', '✔', '✅', '☑', '🗸', '√', // checks
		'✗', '✘', '❌', '❎', '✕', '✖', '☒', '☓', '🗴', '🗵', '🗶', '🗷': // crosses
		return true
	}
	return false
}
