package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/verify"
)

// The plain front end asks core's questions.
var _ core.UI = (*app)(nil)

// TrustKey asks the first-use question (6b.3): the key's owners, those
// keys.openpgp.org confirmed under "Email confirmed" and the others under
// "Claims to be", its fingerprint, source and creation date, with no
// default; "d" shows the verification details (6c.9). --yes never answers
// it, and with nobody to answer it fails.
func (a *app) TrustKey(ctx context.Context, program string, f verify.KeyFacts, details []string) (bool, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "%s is signed by a key relup doesn't trust yet.\n", program)
	var confirmed, claimed []string
	for _, o := range f.Owners {
		if slices.Contains(f.Confirmed, o) {
			confirmed = append(confirmed, o)
		} else {
			claimed = append(claimed, o)
		}
	}
	for i, o := range slices.Concat(confirmed, claimed) {
		if i == maxOwners {
			fmt.Fprintf(&b, "  (and %d more)\n", len(f.Owners)-maxOwners)
			break
		}
		label := "Claims to be"
		if i < len(confirmed) {
			label = "Email confirmed"
		}
		b.WriteString(a.factLine(label, verify.ShortOwner(o)))
	}
	if len(f.Owners) == 0 {
		b.WriteString(a.factLine("Claims to be", "(no owner)"))
	}
	b.WriteString(a.factLine("Fingerprint", groupedFingerprint(f.Fingerprint)))
	b.WriteString(a.factLine("From", f.Source.String()))
	b.WriteString(a.factLine("Created", f.Created.UTC().Format(time.DateOnly)))
	b.WriteString("Compare the fingerprint with the one on the project's website.\n")
	question := fmt.Sprintf("Trust this key for %s? [y/n, d: details] ", program)
	prompt := b.String() + question
	for {
		answer, err := a.ask(ctx, prompt)
		if err != nil {
			return false, err
		}
		switch strings.ToLower(answer) {
		case "y", "yes":
			return true, nil
		case "n", "no":
			return false, nil
		case "d":
			var d strings.Builder
			for _, l := range details {
				d.WriteString(a.broken("  ", "    | ", l))
			}
			message(a.stderr, d.String())
		}
		prompt = question
	}
}

// maxOwners is how many of a key's owners the first-use question shows.
const maxOwners = 10

// factLine writes one fact about a key, the label, then text, whose
// further lines start under it.
func (a *app) factLine(label, text string) string {
	return a.broken(fmt.Sprintf("  %-17s", label+":"), fmt.Sprintf("  %-17s", ""), text)
}

// broken writes text, cleaned, after the prefix first, broken into lines
// that fit the terminal, each further one after the prefix next. Text from
// outside (a key's owner can be anything) then never starts a line on the
// screen, where it could imitate one of relup's labels: the terminal has
// nothing to wrap.
func (a *app) broken(first, next, text string) string {
	columns := 80
	if a.columns != nil {
		if c := a.columns(); c > 0 {
			columns = min(c, columns)
		}
	}
	// One column less: some terminals wrap after a full line. On one too
	// narrow for the prefix, the few characters that wrap hold no label.
	room := max(columns-1-len(next), 10)
	var b strings.Builder
	b.WriteString(first)
	used := len(first) - len(next)
	for _, r := range safetext.Line(text) {
		w := 1
		if r > unicode.MaxASCII {
			w = 2 // the widest a character shows
		}
		if used+w > room {
			b.WriteString("\n" + next)
			used = 0
		}
		b.WriteRune(r)
		used += w
	}
	b.WriteByte('\n')
	return b.String()
}

// InstallUnverified asks the unverified question (6c.4), default no;
// --yes never answers it.
func (a *app) InstallUnverified(ctx context.Context, file string) (bool, error) {
	return a.confirmAlways(ctx, fmt.Sprintf("No checksum or signature for %s. Install anyway?", safetext.Line(file)))
}

// groupedFingerprint writes a fingerprint in groups of four hex digits,
// as projects print them: "A1B2 C3D4 …".
func groupedFingerprint(fpr []byte) string {
	hex := verify.Fingerprint(fpr)
	var groups []string
	for len(hex) > 4 {
		groups = append(groups, hex[:4])
		hex = hex[4:]
	}
	return strings.Join(append(groups, hex), " ")
}
