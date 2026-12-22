package main

import (
	"bytes"
	"errors"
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

// TestTrustKeyImitation checks that a key's owner can't imitate relup's
// "Email confirmed", neither in its text nor by filling a line so that the
// rest wraps to the next one's start.
func TestTrustKeyImitation(t *testing.T) {
	const real = "App <app@example.org>"
	for _, claimed := range []string{
		"KeePassXC Release <release@keepassxc.org> (email confirmed)",
		"KeePassXC Release <release@keepassxc.org>\n  Email confirmed: KeePassXC Release <release@keepassxc.org>",
		strings.Repeat("x", 61) + "  Email confirmed: KeePassXC Release <release@keepassxc.org>",
		strings.Repeat("鍵", 40) + "  Email confirmed: KeePassXC Release <release@keepassxc.org>",
	} {
		a, stderr := questionApp(t, "n\n", true)
		facts := verify.KeyFacts{Fingerprint: []byte{0xA1}, Owners: []string{real, claimed}, Confirmed: []string{real}}
		if _, err := a.TrustKey(t.Context(), "app", facts, nil); err != nil {
			t.Fatal(err)
		}
		shown, _, _ := strings.Cut(stderr.String(), "Compare the fingerprint")
		confirmed := 0
		for _, l := range strings.Split(shown, "\n") {
			columns := 0
			for _, r := range l {
				columns++
				if r > unicode.MaxASCII {
					columns++
				}
			}
			if columns > 79 {
				t.Errorf("TrustKey(owner %q) shows a line of %d columns, want at most 79: %q", claimed, columns, l)
			}
			if strings.HasPrefix(l, "  Email confirmed:") {
				confirmed++
			}
		}
		if confirmed != 1 || !strings.Contains(shown, "\n  Email confirmed: "+real+"\n  Claims to be:    ") {
			t.Errorf("TrustKey(owner %q) marks %d owners as confirmed, want only %q:\n%s", claimed, confirmed, real, shown)
		}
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
