package verify

import (
	"bytes"
	"crypto"
	"encoding/binary"
	"slices"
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
		{"a file with no upload time", t0, []time.Time{t0.Add(time.Hour), {}}, time.Time{}},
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
			{"signing subkey compromised", subRevoked(packet.KeyCompromised, 20), nil, day(10), false, "was revoked as compromised", 0},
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
		// The details say which subkey failed: a key may have several.
		k := subRevoked(packet.KeySuperseded, 20)
		if j := JudgeKey(k, signer(k), day(25), day(60)); !strings.Contains(j.Reason, Fingerprint(signer(k))) {
			t.Errorf("v6 %v: JudgeKey(signing subkey superseded before the release) = %q; want it to name the subkey %s", v6, j.Reason, Fingerprint(signer(k)))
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

// TestSignerNamedFingerprint checks a v4 signature by signing subkey A,
// backdated to when A was valid, with the fingerprint of the key's other
// signing subkey B added to its unsigned area (anyone can, without
// breaking it): go-crypto checks it with A, which its key ID names, so it
// can't count as B's, and the release is judged by A, which had expired
// by the release's date. An ordinary signature records A as its signer.
func TestSignerNamedFingerprint(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	k := verifytest.NewKey(t, "App", false, t0)
	a := verifytest.SigningSubkey(t, k)
	verifytest.ExtendSubkey(t, k, a, t0.Add(time.Hour), 30*24*time.Hour) // A expires on day 30
	if err := k.AddSigningSubkey(verifytest.Config(t0, false)); err != nil {
		t.Fatal(err)
	}
	b := &k.Subkeys[len(k.Subkeys)-1]
	data := []byte("a program\n")
	at := day(10)
	c := verifytest.Config(at, false)
	id := a.PrivateKey.KeyId
	sig := &packet.Signature{Version: 4, SigType: packet.SigTypeBinary, PubKeyAlgo: a.PrivateKey.PubKeyAlgo, Hash: crypto.SHA256, CreationTime: at, IssuerKeyId: &id}
	h, err := sig.PrepareSign(c)
	if err != nil {
		t.Fatal(err)
	}
	h.Write(data)
	if err := sig.Sign(h, a.PrivateKey, c); err != nil {
		t.Fatal(err)
	}
	var plain bytes.Buffer
	if err := sig.Serialize(&plain); err != nil {
		t.Fatal(err)
	}
	// B's fingerprint, then A's key ID, in the unsigned area.
	extra := append([]byte{22, 33, 4}, b.PublicKey.Fingerprint...)
	extra = binary.BigEndian.AppendUint64(append(extra, 9, 16), a.PublicKey.KeyId)
	body, ok := packetBody(plain.Bytes())
	if !ok {
		t.Fatal("can't read the signature written")
	}
	u := 6 + (int(body[4])<<8 | int(body[5]))
	n := int(body[u])<<8 | int(body[u+1]) + len(extra)
	nb := slices.Concat(body[:u], []byte{byte(n >> 8), byte(n)}, extra, body[u+2:])
	forgedBytes := bytes.NewBuffer(slices.Concat(newHeader(0xc2, len(nb)), nb))

	keys, _, err := ReadKeys(verifytest.Public(t, k))
	if err != nil {
		t.Fatal(err)
	}
	sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(data), plain.Bytes(), day(60))
	if err != nil || len(sigs) != 1 || sigs[0].Result != SigGood || !bytes.Equal(sigs[0].Signer, a.PublicKey.Fingerprint) {
		t.Fatalf("CheckDetached(A's signature, naming only its key ID) = %+v, %v; want good, with A as its signer", sigs, err)
	}
	if j := JudgeKey(keys[0], sigs[0].Signer, day(40), day(60)); j.OK {
		t.Errorf("JudgeKey(A's signer, released after A expired) = %+v; want not OK", j)
	}
	sigs, err = CheckDetached(t.Context(), keys, bytes.NewReader(data), forgedBytes.Bytes(), day(60))
	if err != nil || len(sigs) != 1 || sigs[0].Result == SigGood {
		t.Errorf("CheckDetached(A's signature naming B's fingerprint) = %+v, %v; want one signature, not good", sigs, err)
	}
}

// TestJudgeKeyBoth checks a key with two revocations or a revocation and
// an expiry: a compromise is named whatever else counts (6b.11), and
// expired since is a note even when the key was also revoked since.
func TestJudgeKeyBoth(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	for _, v6 := range []bool{false, true} {
		k := verifytest.NewKey(t, "App", v6, t0)
		if err := verifytest.SigningSubkey(t, k).Revoke(packet.KeyCompromised, "", verifytest.Config(day(20), v6)); err != nil {
			t.Fatal(err)
		}
		if err := k.Revoke(packet.KeySuperseded, "", verifytest.Config(day(5), v6)); err != nil {
			t.Fatal(err)
		}
		k = roundTrip(t, k)
		j := JudgeKey(k, verifytest.SigningSubkey(t, k).PublicKey.Fingerprint, day(10), day(60))
		if j.OK || !strings.Contains(j.Reason, "compromised") {
			t.Errorf("v6 %v: JudgeKey(superseded on day 5, the signing subkey compromised on day 20, released day 10) = %+v; want a reason saying compromised", v6, j)
		}

		c := verifytest.Config(t0, v6)
		c.KeyLifetimeSecs = 30 * 24 * 3600
		e, err := openpgp.NewEntity("App", "", "app@example.invalid", c)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.AddSigningSubkey(verifytest.Config(t0, v6)); err != nil {
			t.Fatal(err)
		}
		if err := e.Revoke(packet.KeySuperseded, "", verifytest.Config(day(20), v6)); err != nil {
			t.Fatal(err)
		}
		e = roundTrip(t, e)
		j = JudgeKey(e, verifytest.SigningSubkey(t, e).PublicKey.Fingerprint, day(10), day(60))
		if !j.OK || !slices.ContainsFunc(j.Notes, func(n string) bool { return strings.Contains(n, "expired since") }) {
			t.Errorf("v6 %v: JudgeKey(expires day 30, superseded day 20, released day 10, now day 60) = %+v; want OK with a note that it has expired since", v6, j)
		}
	}
}

// TestJudgeKeyKinds checks what a failed judgement says it was: a
// compromise (6b.11) or an unknown release date, as data.
func TestJudgeKeyKinds(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	revoked := func(reason packet.ReasonForRevocation) *openpgp.Entity {
		k := verifytest.NewKey(t, "App", false, t0)
		if err := k.Revoke(reason, "", verifytest.Config(day(5), false)); err != nil {
			t.Fatal(err)
		}
		return roundTrip(t, k)
	}
	signer := func(k *openpgp.Entity) []byte { return verifytest.SigningSubkey(t, k).PublicKey.Fingerprint }
	plain := verifytest.NewKey(t, "App", false, t0)
	tests := []struct {
		name                     string
		j                        KeyJudgement
		compromised, unknownDate bool
	}{
		{"compromised", JudgeKey(revoked(packet.KeyCompromised), signer(revoked(packet.KeyCompromised)), day(10), day(20)), true, false},
		{"no reason", JudgeKey(revoked(packet.NoReason), signer(revoked(packet.NoReason)), day(10), day(20)), true, false},
		{"superseded before", JudgeKey(revoked(packet.KeySuperseded), signer(revoked(packet.KeySuperseded)), day(10), day(20)), false, false},
		{"unknown date", JudgeKey(plain, signer(plain), time.Time{}, day(20)), false, true},
		{"valid", JudgeKey(plain, signer(plain), day(10), day(20)), false, false},
	}
	for _, tt := range tests {
		if tt.j.Compromised != tt.compromised || tt.j.UnknownDate != tt.unknownDate {
			t.Errorf("JudgeKey(%s) = %+v; want Compromised %v, UnknownDate %v", tt.name, tt.j, tt.compromised, tt.unknownDate)
		}
	}
}
