package verify

import (
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"

	"github.com/atom1cpunk/relup/internal/verify/verifytest"
)

func TestReleaseDate(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		published time.Time
		uploaded  []time.Time
		want      time.Time
	}{
		{"no files", t0, nil, t0},
		{"files uploaded before publishing", t0, []time.Time{t0.Add(-time.Hour)}, t0},
		{"a file added later", t0, []time.Time{t0.Add(-time.Hour), t0.Add(48 * time.Hour), t0.Add(time.Hour)}, t0.Add(48 * time.Hour)},
		{"no publication time", time.Time{}, []time.Time{t0}, time.Time{}},
	}
	for _, tt := range tests {
		if got := ReleaseDate(tt.published, tt.uploaded...); !got.Equal(tt.want) {
			t.Errorf("ReleaseDate(%s) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

// TestJudgeKey judges keys at a release's date: expiry of the key and of
// the signing subkey, revocations by reason, before and after the date,
// of the key, of the signing subkey and of another subkey.
func TestJudgeKey(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	for _, v6 := range []bool{false, true} {
		plain := verifytest.NewKey(t, "App", v6, t0)

		c := verifytest.Config(t0, v6)
		c.KeyLifetimeSecs = 30 * 24 * 3600
		expiring, err := openpgp.NewEntity("App", "", "app@example.invalid", c)
		if err != nil {
			t.Fatal(err)
		}
		if err := expiring.AddSigningSubkey(verifytest.Config(t0, v6)); err != nil {
			t.Fatal(err)
		}

		shortSub := verifytest.NewKey(t, "App", v6, t0)
		verifytest.ExtendSubkey(t, shortSub, verifytest.SigningSubkey(t, shortSub), t0.Add(time.Hour), 30*24*time.Hour)

		revoked := func(reason packet.ReasonForRevocation, at int) *openpgp.Entity {
			k := verifytest.NewKey(t, "App", v6, t0)
			if err := k.Revoke(reason, "", verifytest.Config(day(at), v6)); err != nil {
				t.Fatal(err)
			}
			return roundTrip(t, k)
		}
		subRevoked := func(reason packet.ReasonForRevocation, at int) *openpgp.Entity {
			k := verifytest.NewKey(t, "App", v6, t0)
			if err := verifytest.SigningSubkey(t, k).Revoke(reason, "", verifytest.Config(day(at), v6)); err != nil {
				t.Fatal(err)
			}
			return roundTrip(t, k)
		}
		otherRevoked := verifytest.NewKey(t, "App", v6, t0)
		if err := otherRevoked.AddSigningSubkey(verifytest.Config(t0, v6)); err != nil {
			t.Fatal(err)
		}
		if err := otherRevoked.Subkeys[len(otherRevoked.Subkeys)-1].Revoke(packet.KeyCompromised, "", verifytest.Config(day(5), v6)); err != nil {
			t.Fatal(err)
		}
		otherRevoked = roundTrip(t, otherRevoked)

		signer := func(k *openpgp.Entity) []byte { return verifytest.SigningSubkey(t, k).PublicKey.Fingerprint }
		tests := []struct {
			name      string
			key       *openpgp.Entity
			signer    []byte // the signing subkey's when nil
			released  time.Time
			ok        bool
			reason    string // part of Reason
			wantNotes int
		}{
			{"valid", plain, nil, day(10), true, "", 0},
			{"unknown release date", plain, nil, time.Time{}, false, "unknown", 0},
			{"released before the key expired", expiring, nil, day(10), true, "", 1},
			{"released after the key expired", expiring, nil, day(40), false, "expired", 0},
			{"released after the signing subkey expired", shortSub, nil, day(40), false, "expired", 0},
			{"released before the signing subkey expired", shortSub, nil, day(10), true, "", 1},
			{"compromised after the release", revoked(packet.KeyCompromised, 20), nil, day(10), false, "compromised", 0},
			{"no reason, after the release", revoked(packet.NoReason, 20), nil, day(10), false, "no reason", 0},
			{"unknown reason, after the release", revoked(packet.NewReasonForRevocation(99), 20), nil, day(10), false, "unknown reason", 0},
			{"superseded after the release", revoked(packet.KeySuperseded, 20), nil, day(10), true, "", 1},
			{"superseded before the release", revoked(packet.KeySuperseded, 20), nil, day(25), false, "before the release's date", 0},
			{"retired on the release's date", revoked(packet.KeyRetired, 20), nil, day(20), false, "retired", 0},
			{"signing subkey compromised", subRevoked(packet.KeyCompromised, 20), nil, day(10), false, "signing subkey was revoked as compromised", 0},
			{"signing subkey superseded after the release", subRevoked(packet.KeySuperseded, 20), nil, day(10), true, "", 1},
			{"signing subkey superseded before the release", subRevoked(packet.KeySuperseded, 20), nil, day(25), false, "superseded", 0},
			{"another subkey compromised", otherRevoked, nil, day(10), true, "", 0},
		}
		for _, tt := range tests {
			s := tt.signer
			if s == nil {
				s = signer(tt.key)
			}
			j := JudgeKey(tt.key, s, tt.released, day(60))
			if j.OK != tt.ok || !strings.Contains(j.Reason, tt.reason) || tt.ok && j.Reason != "" || len(j.Notes) != tt.wantNotes {
				t.Errorf("v6 %v: JudgeKey(%s) = %+v; want OK %v, a reason with %q, %d notes", v6, tt.name, j, tt.ok, tt.reason, tt.wantNotes)
			}
		}
	}
}

func TestNewestSigned(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	trusted, other := []byte{1}, []byte{2}
	sigs := []Signature{
		{Primary: trusted, Result: SigGood, Created: t0},
		{Primary: trusted, Result: SigGood, Created: t0.Add(time.Hour)},
		{Primary: trusted, Result: SigBad, Created: t0.Add(2 * time.Hour)},
		{Primary: other, Result: SigGood, Created: t0.Add(3 * time.Hour)},
		{Result: SigNoKey, Created: t0.Add(4 * time.Hour)},
	}
	if got, want := NewestSigned(sigs, trusted), t0.Add(time.Hour); !got.Equal(want) {
		t.Errorf("NewestSigned(good at t0 and t0+1h, bad at t0+2h, another key's at t0+3h) = %v, want %v", got, want)
	}
	if got := NewestSigned(sigs[2:], trusted); !got.IsZero() {
		t.Errorf("NewestSigned(no good signature by the trusted key) = %v, want zero", got)
	}
}
