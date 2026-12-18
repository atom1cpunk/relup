package main

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/verify"
)

// The plain front end asks core's questions.
var _ core.UI = (*app)(nil)

// TrustKey asks the first-use question (6b.3): the key's owners as
// claims, "email confirmed" only by those keys.openpgp.org published, its fingerprint, source and creation date, with no default; "d"
// shows the verification details (6c.9). --yes never answers it, and with
// nobody to answer it fails.
func (a *app) TrustKey(ctx context.Context, program string, f verify.KeyFacts, details []string) (bool, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "%s is signed by a key relup doesn't trust yet.\n", program)
	owner := "claims no owner"
	if len(f.Owners) > 0 {
		var claims []string
		for _, o := range f.Owners {
			if slices.Contains(f.Confirmed, o) {
				o += " (email confirmed)"
			}
			claims = append(claims, o)
		}
		owner = "claims to be " + strings.Join(claims, "; ")
	}
	fmt.Fprintf(&b, "  Key:         %s\n", safetext.Line(owner))
	fmt.Fprintf(&b, "  Fingerprint: %s\n", groupedFingerprint(f.Fingerprint))
	fmt.Fprintf(&b, "  From:        %s\n", safetext.Line(f.Source.String()))
	fmt.Fprintf(&b, "  Created:     %s\n", f.Created.UTC().Format(time.DateOnly))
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
				d.WriteString("  " + safetext.Line(l) + "\n")
			}
			message(a.stderr, d.String())
		}
		prompt = question
	}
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
