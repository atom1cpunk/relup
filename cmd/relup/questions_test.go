package main

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/atom1cpunk/relup/internal/verify"
)

// questionApp returns an app reading stdin, with someone there or not,
// under --yes, and its stderr.
func questionApp(t *testing.T, stdin string, person bool) (*app, *bytes.Buffer) {
	t.Helper()
	var stderr bytes.Buffer
	a, err := newApp(env{stderr: &stderr, stdin: strings.NewReader(stdin), person: person, getenv: func(string) string { return "" }, home: t.TempDir()}, globalFlags{yes: true})
	if err != nil {
		t.Fatal(err)
	}
	return a, &stderr
}

func TestTrustKey(t *testing.T) {
	facts := verify.KeyFacts{
		Fingerprint: []byte{0xA1, 0xB2, 0xC3, 0xD4, 0xE5},
		Owners:      []string{"App <app@example.org>\x1b[31m", "Other <other@example.org>"},
		Confirmed:   []string{"App <app@example.org>\x1b[31m"},
		Source:      verify.KeySource{Kind: verify.FromKeyServer},
		Created:     time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC),
	}
	tests := []struct {
		name   string
		stdin  string
		person bool
		want   bool
		err    error
		shown  []string // parts of stderr
	}{
		{"yes", "y\n", true, true, nil, []string{"\n  Email confirmed: App <app@example.org>", "\n  Claims to be:    Other <other@example.org>\n", "A1B2 C3D4 E5", "keys.openpgp.org", "2026-01-02"}},
		{"no", "no\n", true, false, nil, nil},
		{"no default: Enter asks again, d shows the details", "\nd\ny\n", true, true, nil, []string{"  result: signature not trusted"}},
		{"the end of input", "", true, false, errCancelled, nil},
		{"nobody there, even under --yes", "y\n", false, false, errNoPerson, nil},
	}
	for _, tt := range tests {
		a, stderr := questionApp(t, tt.stdin, tt.person)
		got, err := a.TrustKey(t.Context(), "app", facts, []string{"GitHub digest: matches", "result: signature not trusted (checksum ✓)"})
		if got != tt.want || !errors.Is(err, tt.err) {
			t.Errorf("TrustKey(%s) = %v, %v; want %v, %v", tt.name, got, err, tt.want, tt.err)
		}
		for _, s := range tt.shown {
			if !strings.Contains(stderr.String(), s) {
				t.Errorf("TrustKey(%s) showed %q; want it to show %q", tt.name, stderr.String(), s)
			}
		}
		if strings.Contains(stderr.String(), "\x1b") {
			t.Errorf("TrustKey(%s) showed an escape sequence from the key: %q", tt.name, stderr.String())
		}
	}
	a, stderr := questionApp(t, "\n\ny\n", true)
	if _, err := a.TrustKey(t.Context(), "app", facts, nil); err != nil || strings.Count(stderr.String(), "Trust this key") != 3 {
		t.Errorf("TrustKey(Enter twice, then y) = %v, asked %d times; want asked 3 times", err, strings.Count(stderr.String(), "Trust this key"))
	}
}

// screen returns the rows a terminal of width columns shows s as.
func screen(s string, width int) []string {
	var rows []string
	for _, l := range strings.Split(s, "\n") {
		var row strings.Builder
		used := 0
		for _, r := range l {
			w := 1
			if r > unicode.MaxASCII {
				w = 2
			}
			if used+w > width {
				rows = append(rows, row.String())
				row.Reset()
				used = 0
			}
			row.WriteRune(r)
			used += w
		}
		rows = append(rows, row.String())
	}
	return rows
}

// TestTrustKeyImitation checks that text from a key, in its owners or in
// the details, can't imitate relup's "Email confirmed", neither as it is
// nor by filling a line so that the rest wraps to the next one's start, on
// terminals of any width.
func TestTrustKeyImitation(t *testing.T) {
	const real = "App <a@example.org>"
	const forged = "  Email confirmed: KeePassXC Release <release@keepassxc.org>"
	for _, width := range []int{20, 40, 79, 80, 200} {
		texts := []string{"KeePassXC Release <release@keepassxc.org> (email confirmed)", "x\n" + forged}
		for n := range width + 1 {
			texts = append(texts, strings.Repeat("x", n)+forged, strings.Repeat("鍵", n/2)+forged)
		}
		for _, text := range texts {
			a, stderr := questionApp(t, "d\nn\n", true)
			a.columns = func() int { return width }
			facts := verify.KeyFacts{Fingerprint: []byte{0xA1}, Owners: []string{text, real}, Confirmed: []string{real}}
			if _, err := a.TrustKey(t.Context(), "app", facts, []string{"key: " + text}); err != nil {
				t.Fatal(err)
			}
			// The terminal shows the typed "d" and Enter after the question.
			shown := screen(strings.Replace(stderr.String(), "d: details] ", "d: details] d\n", 1), width)
			confirmed := 0
			for _, row := range shown {
				if strings.HasPrefix(strings.TrimLeft(row, " "), "Email confirmed:") && !strings.HasPrefix(row, strings.Repeat(" ", 19)) {
					confirmed++
				}
			}
			if confirmed != 1 {
				t.Fatalf("TrustKey(owner and detail %q), %d columns, shows %d confirmed owners, want 1:\n%s", text, width, confirmed, strings.Join(shown, "\n"))
			}
		}
	}
}

// TestTrustKeyManyOwners checks that long and many owners don't push the
// question's first lines off the screen, and that confirmed ones come
// first.
func TestTrustKeyManyOwners(t *testing.T) {
	facts := verify.KeyFacts{Fingerprint: []byte{0xA1}, Confirmed: []string{"Zed <z@example.org>"}}
	for i := range 14 {
		facts.Owners = append(facts.Owners, fmt.Sprintf("%02d%s <x@example.org>", i, strings.Repeat("x", 100000)))
	}
	facts.Owners = append(facts.Owners, facts.Confirmed...)
	a, stderr := questionApp(t, "n\n", true)
	if _, err := a.TrustKey(t.Context(), "app", facts, nil); err != nil {
		t.Fatal(err)
	}
	got := stderr.String()
	if n := strings.Count(got, "\n"); n > 50 || !strings.Contains(got, "yet.\n  Email confirmed: Zed <z@example.org>\n") || !strings.Contains(got, "\n  (and 5 more)\n") || strings.Count(got, "Claims to be:") != 9 {
		t.Errorf("TrustKey(14 owners of 100,000 characters, 1 confirmed) shows %d lines; want the confirmed one first, 9 others shortened, and 5 more counted:\n%.3000s", n, got)
	}
}

func TestInstallUnverified(t *testing.T) {
	tests := []struct {
		stdin  string
		person bool
		want   bool
		err    error
	}{
		{"y\n", true, true, nil},
		{"\n", true, false, nil}, // the default is no, --yes or not
		{"y\n", false, false, errNoPerson},
	}
	for _, tt := range tests {
		a, stderr := questionApp(t, tt.stdin, tt.person)
		got, err := a.InstallUnverified(t.Context(), "app-1.2.tar.gz")
		if got != tt.want || !errors.Is(err, tt.err) {
			t.Errorf("InstallUnverified(%q, person %v) = %v, %v; want %v, %v", tt.stdin, tt.person, got, err, tt.want, tt.err)
		}
		if tt.person && !strings.Contains(stderr.String(), "No checksum or signature for app-1.2.tar.gz. Install anyway? [y/N]") {
			t.Errorf("InstallUnverified() asked %q", stderr.String())
		}
	}
}
