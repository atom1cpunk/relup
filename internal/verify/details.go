package verify

import (
	"slices"
	"strings"
)

// Details returns the verification details (6c.9): one list of lines,
// the same for every case, shown only when asked for. In order: the
// policy's reasons (each check, each signature covering the file, the
// key's judgement, the floor, the refresh), what the checks couldn't use
// (f.Notes), the signatures that don't vouch for the file (f.Ignored),
// the files GitHub gave no upload time for (leftOut, Release.LeftOut),
// what the key sources gave (keyNotes: the refresh's notes, or at first
// use the key lookup's and KeyThatSigned's), and last the result, the
// label. A line said twice is shown once.
func Details(v Verdict, f Findings, leftOut, keyNotes []string) []string {
	var lines []string
	add := func(l string) {
		if l != "" && !slices.Contains(lines, l) {
			lines = append(lines, l)
		}
	}
	for _, r := range v.Reasons {
		add(r)
	}
	for _, n := range f.Notes {
		add(n)
	}
	for _, s := range f.Ignored {
		add(sigLine(s) + " (not counted)")
	}
	if len(leftOut) > 0 {
		add("left out, GitHub gave no upload time: " + strings.Join(leftOut, ", "))
	}
	for _, n := range keyNotes {
		add("key: " + n)
	}
	add("result: " + v.Label)
	return lines
}
