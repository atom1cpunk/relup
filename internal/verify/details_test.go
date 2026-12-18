package verify

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/packet"
	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/verify/verifytest"
)

func TestDetails(t *testing.T) {
	v := Verdict{Action: Install, Label: "signed by App", Reasons: []string{"GitHub digest: matches", "signature app.asc: good: good signature"}}
	f := Findings{
		Notes:   []string{"app.minisig: not an OpenPGP signature", "GitHub digest: matches"},
		Ignored: []Signature{{File: "app.txt.asc", Result: SigGood, Reason: "a text signature on the file itself"}},
	}
	got := Details(v, f, []string{"app-arm64.tar.gz", "app.sig"}, []string{"keys.openpgp.org: key not refreshed: offline"})
	want := []string{
		"GitHub digest: matches",
		"signature app.asc: good: good signature",
		"app.minisig: not an OpenPGP signature",
		"signature app.txt.asc: good: a text signature on the file itself (not counted)",
		"left out, GitHub gave no upload time: app-arm64.tar.gz, app.sig",
		"key: keys.openpgp.org: key not refreshed: offline",
		"result: signed by App",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Details() mismatch (-want +got):\n%s", diff)
	}
	if got := Details(Verdict{Label: "not signed (checksum ✓)"}, Findings{}, nil, nil); !slices.Equal(got, []string{"result: not signed (checksum ✓)"}) {
		t.Errorf("Details(nothing but a label) = %q, want the result alone", got)
	}
}

// TestRefreshRefusedOnce checks that what Merge refuses is noted once,
// in one wording, when two key files serve it.
func TestRefreshRefusedOnce(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	stored := roundTrip(t, key)
	if err := key.AddSigningSubkey(verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	s := &key.Subkeys[len(key.Subkeys)-1]
	s.Bindings = []*packet.VerifiableSignature{packet.NewVerifiableSig(padded(t, s.Bindings[0].Packet, 8<<10, 1))}
	file := mustSerialize(t, key)
	r, err := Refresh(t.Context(), nil, stored, nil, map[string][]byte{"KEYS": file, "release.asc": file}, FromRelease)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, note := range r.Notes {
		if strings.Contains(note, "unsigned data") {
			n++
			if !strings.Contains(note, refusedNote) {
				t.Errorf("Refresh(two files with a padded binding) note %q; want it worded %q", note, refusedNote)
			}
		}
	}
	if n != 1 {
		t.Errorf("Refresh(two files with a padded binding) notes = %q; want the refusal once", r.Notes)
	}
}
