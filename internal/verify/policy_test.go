package verify

import (
	"bytes"
	"crypto"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"

	"github.com/atom1cpunk/relup/internal/verify/verifytest"
)

var (
	trustedKey  = []byte{1}
	foundKey    = []byte{2}
	declinedKey = []byte{3}
	policyT0    = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
)

func sigBy(key []byte, r SigResult) Signature {
	return Signature{File: "app.sig", Primary: key, Result: r, Created: policyT0.Add(time.Hour)}
}

// TestDecide checks each outcome of the policy and the order of its rules
// (6c).
func TestDecide(t *testing.T) {
	passed := Check{Outcome: Passed, Reason: "GitHub digest: matches"}
	failed := Check{Outcome: Failed, Reason: "GitHub digest: doesn't match"}
	listFailed := Check{Outcome: Failed, Reason: "SHA256SUMS: doesn't match"}
	ok := KeyJudgement{OK: true}
	pinned := func(sigs ...Signature) Evidence {
		return Evidence{Signatures: sigs, Trusted: trustedKey, Owner: "App <release@example.invalid>", Key: ok, Refreshed: true}
	}
	with := func(e Evidence, edit func(*Evidence)) Evidence {
		edit(&e)
		return e
	}
	goodT, badT := sigBy(trustedKey, SigGood), sigBy(trustedKey, SigBad)
	goodF, badF := sigBy(foundKey, SigGood), sigBy(foundKey, SigBad)
	goodD, badD := sigBy(declinedKey, SigGood), sigBy(declinedKey, SigBad)
	noKey, unusable := sigBy(nil, SigNoKey), sigBy(nil, SigUnusable)
	signedAt := goodT.Created

	tests := []struct {
		name   string
		e      Evidence
		action Action
		label  string // part of the label
		reason string // part of one reason
	}{
		{"signed by the trusted key", pinned(goodT), Install, "signed by App", ""},
		{"signed, the digest fails", with(pinned(goodT), func(e *Evidence) { e.Digest = failed }), Block, "digest", "doesn't match"},
		{"signed, a list fails", with(pinned(goodT), func(e *Evidence) { e.Digest, e.Lists = passed, listFailed }), Block, "checksum list", "SHA256SUMS"},
		{"a bad signature next to a good one", pinned(goodT, badT), Block, "bad signature by the trusted key", ""},
		{"signed only by another key", pinned(goodF), Block, "not signed by the trusted key", ""},
		{"no signature for a trusted key", with(pinned(), func(e *Evidence) { e.Digest = passed }), Block, "not signed by the trusted key", ""},
		{"another key's bad signature is ignored", pinned(goodT, badF), Install, "signed by", "signature app.sig: bad"},
		{"the key compromised", with(pinned(goodT), func(e *Evidence) { e.Key = KeyJudgement{Reason: "revoked as compromised", Compromised: true} }), Block, "reports its key compromised", "revoked as compromised"},
		{"the release's date unknown", with(pinned(goodT), func(e *Evidence) { e.Key = KeyJudgement{Reason: "unknown", UnknownDate: true} }), Block, "date is unknown", ""},
		{"an empty trusted key is none", Evidence{Digest: passed, Trusted: []byte{}, Declined: [][]byte{{}}, Person: true}, Install, "not signed (checksum ✓)", ""},
		{"the key not valid at the release's date", with(pinned(goodT), func(e *Evidence) { e.Key = KeyJudgement{Reason: "the key had expired"} }), Block, "wasn't valid", "the key had expired"},
		{"the key expired since", with(pinned(goodT), func(e *Evidence) { e.Key = KeyJudgement{OK: true, Notes: []string{"expired since"}} }), Install, "signed by", "expired since"},
		{"signed before the installed version", with(pinned(goodT), func(e *Evidence) { e.Floor = signedAt.Add(time.Hour) }), Block, "no later", "republished"},
		{"signed when the installed version was", with(pinned(goodT), func(e *Evidence) { e.Floor = signedAt }), Block, "no later", "republished"},
		{"signed after the installed version", with(pinned(goodT), func(e *Evidence) { e.Floor = signedAt.Add(-time.Hour) }), Install, "signed by", ""},
		{"an older version asked for", with(pinned(goodT), func(e *Evidence) { e.Floor, e.Older = signedAt.Add(time.Hour), true }), Install, "signed by", ""},
		{"the key not refreshed", with(pinned(goodT), func(e *Evidence) { e.Refreshed = false }), Install, "signed by", "key not refreshed"},
		{"no owner claim", with(pinned(goodT), func(e *Evidence) { e.Owner = "" }), Install, "signed by 01", ""},
		{"immutable", with(pinned(goodT), func(e *Evidence) { e.Immutable = true }), Install, "signed by", "immutable"},

		{"checksum only", Evidence{Digest: passed, Person: true}, Install, "not signed (checksum ✓)", "GitHub digest: matches"},
		{"a list only, unattended", Evidence{Lists: Check{Outcome: Passed, Reason: "SHA256SUMS: matches"}}, Install, "not signed (checksum ✓)", ""},
		{"nothing passed", Evidence{Person: true}, AskUnverified, "not signed, no checksum", ""},
		{"nothing passed, unattended", Evidence{}, Skip, "skipped", "waits"},
		{"unusable signatures count as none", Evidence{Digest: passed, Signatures: []Signature{noKey, unusable}}, Install, "not signed (checksum ✓)", ""},
		{"a found key's good signature", Evidence{Digest: passed, Signatures: []Signature{goodF}, Person: true}, AskKey, "signature not trusted (checksum ✓)", ""},
		{"a found key's good signature, no checksum", Evidence{Signatures: []Signature{goodF}, Person: true}, AskKey, "not signed, no checksum", ""},
		{"a found key's good signature, unattended", Evidence{Digest: passed, Signatures: []Signature{goodF}}, Install, "not signed (checksum ✓)", "waits for a run"},
		{"a found key's good signature, unattended, no checksum", Evidence{Signatures: []Signature{goodF}}, Skip, "skipped", "not yet trusted"},
		{"a found key's bad signature", Evidence{Digest: passed, Signatures: []Signature{goodF, badF}, Person: true}, Block, "bad signature by the project's key", ""},
		{"a found key's good signature, the digest fails", Evidence{Digest: failed, Signatures: []Signature{goodF}, Person: true}, Block, "digest", ""},
		{"the declined key's signature", Evidence{Digest: passed, Signatures: []Signature{goodD}, Declined: [][]byte{declinedKey}, Person: true}, Install, "signature not trusted (checksum ✓)", ""},
		{"the declined key's signature, no checksum", Evidence{Signatures: []Signature{goodD}, Declined: [][]byte{declinedKey}, Person: true}, AskUnverified, "not signed, no checksum", ""},
		{"the declined key's bad signature", Evidence{Digest: passed, Signatures: []Signature{badD}, Declined: [][]byte{declinedKey}, Person: true}, Block, "bad signature", ""},
		{"the declined key's and another's", Evidence{Digest: passed, Signatures: []Signature{goodD, goodF}, Declined: [][]byte{declinedKey}, Person: true}, AskKey, "", ""},
	}
	for _, tt := range tests {
		v := Decide(tt.e)
		hasReason := tt.reason == "" || slices.ContainsFunc(v.Reasons, func(r string) bool { return strings.Contains(r, tt.reason) })
		if v.Action != tt.action || !strings.Contains(v.Label, tt.label) || !hasReason {
			t.Errorf("Decide(%s) = %v, %q, %q; want %v, a label with %q, a reason with %q", tt.name, v.Action, v.Label, v.Reasons, tt.action, tt.label, tt.reason)
		}
	}
}

// TestDecideAlways runs the policy over the combinations of the facts the
// action depends on (the checks, sets of up to three signatures, the
// trusted and declined keys, the key's judgement, the floor, an older
// version, someone there) and checks the rules that must always hold
// (6c.8). The refresh, immutable, the owner and the key's notes only add
// reasons, and are left at one value.
func TestDecideAlways(t *testing.T) {
	outcomes := []Outcome{Absent, Passed, Failed}
	catalog := []Signature{
		sigBy(trustedKey, SigGood), sigBy(trustedKey, SigBad),
		sigBy(foundKey, SigGood), sigBy(foundKey, SigBad),
		sigBy(declinedKey, SigGood), sigBy(declinedKey, SigBad),
		sigBy(nil, SigNoKey), sigBy(nil, SigUnusable),
	}
	var sets [][]Signature
	for mask := range 1 << len(catalog) {
		var set []Signature
		for i, s := range catalog {
			if mask&(1<<i) != 0 {
				set = append(set, s)
			}
		}
		if len(set) <= 3 {
			sets = append(sets, set)
		}
	}
	signedAt := policyT0.Add(time.Hour)
	floors := []time.Time{{}, signedAt.Add(-time.Hour), signedAt, signedAt.Add(time.Hour)}
	count := func(sigs []Signature, key []byte, r SigResult) int {
		n := 0
		for _, s := range sigs {
			if key != nil && bytes.Equal(s.Primary, key) && s.Result == r {
				n++
			}
		}
		return n
	}
	n := 0
	for _, digest := range outcomes {
		for _, list := range outcomes {
			for _, sigs := range sets {
				for _, trusted := range [][]byte{nil, trustedKey} {
					for _, declined := range [][][]byte{nil, {declinedKey}} {
						for _, refusedKeys := range [][][]byte{nil, {foundKey}} {
							for _, key := range []KeyJudgement{{OK: true}, {}, {Compromised: true}} {
								for _, floor := range floors {
									for _, older := range []bool{false, true} {
										for _, person := range []bool{false, true} {
											e := Evidence{
												Digest: Check{Outcome: digest}, Lists: Check{Outcome: list},
												Signatures: sigs, Trusted: trusted, Declined: declined, Refused: refusedKeys,
												Key: key, Floor: floor, Older: older,
												Refreshed: true, Person: person,
											}
											v := Decide(e)
											n++
											fail := func(rule string) {
												t.Fatalf("Decide(%+v) = %+v: %s", e, v, rule)
											}
											passed := digest == Passed || list == Passed
											goodT, badT := count(sigs, trusted, SigGood), count(sigs, trusted, SigBad)
											badFound := slices.ContainsFunc(sigs, func(s Signature) bool { return s.Primary != nil && s.Result == SigBad })
											switch {
											case v.Label == "" || v.Action < Install || v.Action > Skip:
												fail("every verdict has an action and a label")
											case (digest == Failed || list == Failed) && v.Action != Block:
												fail("a mismatch always blocks")
											case key.Compromised && (v.Action != Block || digest != Failed && list != Failed && !strings.Contains(v.Label, "compromised")):
												fail("a compromise always blocks, and is named unless a mismatch came first")
											case trusted != nil && goodT == 0 && v.Action != Block:
												fail("a trusted key with no good signature always blocks")
											case trusted != nil && badT > 0 && v.Action != Block:
												fail("a bad signature by the trusted key always blocks")
											case trusted != nil && v.Action == Install && (!key.OK || !floor.IsZero() && !older && !signedAt.After(floor)):
												fail("a trusted key installs only valid at the release's date and signed after the floor")
											case trusted == nil && badFound && v.Action != Block:
												fail("with no key trusted, a bad signature by a found key blocks")
											case trusted == nil && v.Action == Install && !passed:
												fail("with no key trusted, only a checksum that passed installs")
											case (v.Action == AskKey || v.Action == AskUnverified) && !person:
												fail("nobody there is never asked")
											case v.Action == Skip && person:
												fail("someone there is asked, not skipped")
											case v.Action == AskKey && trusted != nil:
												fail("the first-use question only with no key trusted")
											case v.Action == AskKey && (len(v.Offer) == 0 || in(declined, v.Offer)):
												fail("the first-use question offers a key, never the declined one")
											case v.Action == AskKey && slices.ContainsFunc(refusedKeys, func(k []byte) bool { return bytes.Equal(k, v.Offer) }):
												fail("a refused key is never offered")
											case trusted != nil && slices.ContainsFunc(sigs, func(s Signature) bool { return s.Primary != nil && !bytes.Equal(s.Primary, trusted) }) && !slices.ContainsFunc(v.Reasons, func(r string) bool { return strings.HasSuffix(r, "(not counted: not the trusted key)") }):
												fail("with a trusted key, other signatures are marked not counted")
											}
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
	t.Logf("%d combinations", n)
}

// TestJudgeSignatures judges the trusted key for each key that made a good
// signature by it.
func TestJudgeSignatures(t *testing.T) {
	day := func(n int) time.Time { return policyT0.Add(time.Duration(n) * 24 * time.Hour) }
	key := verifytest.NewKey(t, "App", false, policyT0)
	sub := verifytest.SigningSubkey(t, key)
	if err := sub.Revoke(packet.KeySuperseded, "", verifytest.Config(day(20), false)); err != nil {
		t.Fatal(err)
	}
	key = roundTrip(t, key)
	fpr := key.PrimaryKey.Fingerprint
	bySub := Signature{Primary: fpr, Issuer: verifytest.SigningSubkey(t, key).PublicKey.Fingerprint, Result: SigGood, Created: day(5)}
	byPrimary := Signature{Primary: fpr, Issuer: fpr, Result: SigGood, Created: day(5)}
	unknown := Signature{Primary: fpr, Issuer: []byte{9, 9}, Result: SigGood, Created: day(5)}
	other := Signature{Primary: []byte{7}, Issuer: []byte{7}, Result: SigGood, Created: day(5)}
	badUnknown := Signature{Primary: fpr, Issuer: []byte{9, 9}, Result: SigBad, Created: day(5)}
	subFpr := verifytest.SigningSubkey(t, key).PublicKey.Fingerprint
	namingPrimary := Signature{Primary: fpr, Issuer: fpr, Signer: subFpr, Result: SigGood, Created: day(5)}

	tests := []struct {
		name     string
		sigs     []Signature
		released time.Time
		ok       bool
		notes    int
	}{
		{"no signatures", nil, day(10), true, 0},
		{"by the subkey, superseded since", []Signature{bySub}, day(10), true, 1},
		{"by the subkey, superseded before the release", []Signature{bySub}, day(25), false, 0},
		{"by the primary key, its subkey superseded before", []Signature{byPrimary}, day(25), true, 0},
		{"by a key the trusted key doesn't hold", []Signature{byPrimary, unknown}, day(10), false, 0},
		{"another key's and a bad one are left out", []Signature{byPrimary, other, badUnknown}, day(10), true, 0},
		{"an unknown release date", []Signature{byPrimary}, time.Time{}, false, 0},
		{"by the subkey, naming the primary key, superseded before", []Signature{namingPrimary}, day(25), false, 0},
	}
	for _, tt := range tests {
		j := JudgeSignatures(key, tt.sigs, tt.released, day(30))
		if j.OK != tt.ok || len(j.Notes) != tt.notes || !j.OK && j.Reason == "" {
			t.Errorf("JudgeSignatures(%s) = %+v; want OK %v with %d notes", tt.name, j, tt.ok, tt.notes)
		}
	}
}

// TestDecideOffer checks which key the first-use question offers: the
// first not declined that made a good signature.
func TestDecideOffer(t *testing.T) {
	second := []byte{4}
	e := Evidence{
		Signatures: []Signature{sigBy(declinedKey, SigGood), sigBy(foundKey, SigGood), sigBy(second, SigGood)},
		Declined:   [][]byte{declinedKey}, Person: true,
	}
	if v := Decide(e); v.Action != AskKey || !bytes.Equal(v.Offer, foundKey) {
		t.Errorf("Decide(good signatures by the declined key, then two others) = %v, offer %X; want the question, offering %X", v.Action, v.Offer, foundKey)
	}
}

// A release signed by the trusted key's signing subkey on day 10 and
// published that day; on day 50 the project revokes the subkey as
// compromised (code 2), and relup checks on day 60. 6b.11 and the
// S3.5b: the update is blocked and relup says the project reports its
// key compromised, though go-crypto calls the signature bad.
func TestDecideCompromisedSigner(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	for _, v6 := range []bool{false, true} {
		k := verifytest.NewKey(t, "App", v6, t0)
		data := []byte("a program\n")
		sig := verifytest.Sign(t, k, data, verifytest.SignOptions{At: day(10)})
		if err := verifytest.SigningSubkey(t, k).Revoke(packet.KeyCompromised, "", verifytest.Config(day(50), v6)); err != nil {
			t.Fatal(err)
		}
		keys, _, err := ReadKeys(verifytest.Public(t, k))
		if err != nil {
			t.Fatal(err)
		}
		sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(data), sig, day(60))
		if err != nil {
			t.Fatal(err)
		}
		released := ReleaseDate(day(10), day(10))
		e := Evidence{
			Signatures: sigs,
			Trusted:    keys[0].PrimaryKey.Fingerprint,
			Owner:      "App",
			Key:        JudgeSignatures(keys[0], sigs, released, day(60)),
			Refreshed:  true,
			Person:     true,
		}
		// At first use the same key blocks too, never offered (6b.11).
		first := Decide(Evidence{Digest: Check{Outcome: Passed}, Signatures: sigs, Key: e.Key, Person: true})
		if first.Action != Block || !strings.Contains(first.Label, "reports its key compromised") || first.Offer != nil {
			t.Errorf("v6 %v: Decide(first use, signed by a compromised subkey, digest passed) = %v %q, offer %x; want block, \"blocked: the project reports its key compromised\"", v6, first.Action, first.Label, first.Offer)
		}
		v := Decide(e)
		if v.Action != Block || !strings.Contains(v.Label, "reports its key compromised") {
			t.Errorf("v6 %v: Decide(signing subkey revoked as compromised on day 50, release day 10, sigs %+v) = %v %q; want block, \"blocked: the project reports its key compromised\"", v6, sigs, v.Action, v.Label)
		}
	}
}

// Two good signatures by the trusted key, by subkey A (expired on day
// 30) and subkey B (revoked as compromised on day 50, a revocation the
// key judged holds, e.g. merged by a refresh after the check), on a
// release dated day 40: the compromise is named, whichever signature
// comes first.
func TestJudgeSignaturesCompromiseFirst(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	k := verifytest.NewKey(t, "App", false, t0)
	a := verifytest.SigningSubkey(t, k)
	verifytest.ExtendSubkey(t, k, a, t0.Add(time.Hour), 30*24*time.Hour)
	if err := k.AddSigningSubkey(verifytest.Config(t0, false)); err != nil {
		t.Fatal(err)
	}
	b := &k.Subkeys[len(k.Subkeys)-1]
	if err := b.Revoke(packet.KeyCompromised, "", verifytest.Config(day(50), false)); err != nil {
		t.Fatal(err)
	}
	k = roundTrip(t, k)
	fpr := k.PrimaryKey.Fingerprint
	sigA := Signature{Primary: fpr, Issuer: a.PublicKey.Fingerprint, Signer: a.PublicKey.Fingerprint, Result: SigGood, Created: day(10)}
	sigB := Signature{Primary: fpr, Issuer: b.PublicKey.Fingerprint, Signer: b.PublicKey.Fingerprint, Result: SigGood, Created: day(10)}
	j := JudgeSignatures(k, []Signature{sigA, sigB}, day(40), day(60))
	if j.OK || !j.Compromised {
		t.Errorf("JudgeSignatures(A expired day 30, B compromised day 50, released day 40) = %+v; want Compromised", j)
	}
	v := Decide(Evidence{Signatures: []Signature{sigA, sigB}, Trusted: fpr, Key: j, Refreshed: true, Person: true})
	if !strings.Contains(v.Label, "reports its key compromised") {
		t.Errorf("Decide = %v %q; want \"blocked: the project reports its key compromised\"", v.Action, v.Label)
	}
}

// TestDecideRevokedAtFirstUse checks that at first use a bad signature by
// a revoked key blocks like any bad one (6b.11): go-crypto refuses a
// revoked key before it checks the file, so a changed file and a forged
// signature look the same as a revoked key's own.
func TestDecideRevokedAtFirstUse(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	compromised := verifytest.NewKey(t, "App", false, t0)
	sig := verifytest.Sign(t, compromised, []byte("a program\n"), verifytest.SignOptions{At: day(10)})
	if err := verifytest.SigningSubkey(t, compromised).Revoke(packet.KeyCompromised, "", verifytest.Config(day(50), false)); err != nil {
		t.Fatal(err)
	}
	superseded := verifytest.NewKey(t, "App", false, t0)
	sub := verifytest.SigningSubkey(t, superseded)
	if err := sub.Revoke(packet.KeySuperseded, "", verifytest.Config(day(20), false)); err != nil {
		t.Fatal(err)
	}
	forged := verifytest.SignRaw(t, sub.PrivateKey, []byte("other bytes"), verifytest.RawOptions{At: day(25)})
	tests := []struct {
		name string
		key  *openpgp.Entity
		data string
		sig  []byte
	}{
		{"a changed file signed by a subkey revoked as compromised", compromised, "tampered\n", sig},
		{"a forged signature by a subkey superseded before it", superseded, "app", forged},
	}
	for _, tt := range tests {
		keys, _, err := ReadKeys(verifytest.Public(t, tt.key))
		if err != nil {
			t.Fatal(err)
		}
		sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader([]byte(tt.data)), tt.sig, day(60))
		if err != nil {
			t.Fatal(err)
		}
		if v := Decide(Evidence{Digest: Check{Outcome: Passed}, Signatures: sigs, Person: true}); v.Action != Block {
			t.Errorf("Decide(first use, %s, digest passed) = %v %q; want block", tt.name, v.Action, v.Label)
		}
	}
}

// TestJudgeSignaturesCompromiseAnyDate checks that a compromise is named
// whatever else is wrong: the release's date unknown, or no signature by
// the compromised key at all (6b.11).
func TestJudgeSignaturesCompromiseAnyDate(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	subKey := verifytest.NewKey(t, "App", false, t0)
	if err := verifytest.SigningSubkey(t, subKey).Revoke(packet.KeyCompromised, "", verifytest.Config(day(50), false)); err != nil {
		t.Fatal(err)
	}
	subKey = roundTrip(t, subKey)
	sfpr := verifytest.SigningSubkey(t, subKey).PublicKey.Fingerprint
	good := Signature{Primary: subKey.PrimaryKey.Fingerprint, Issuer: sfpr, Signer: sfpr, Result: SigGood, Created: day(10)}
	if j := JudgeSignatures(subKey, []Signature{good}, time.Time{}, day(60)); !j.Compromised {
		t.Errorf("JudgeSignatures(good by a compromised subkey, the date unknown) = %+v; want compromised", j)
	}

	primary := verifytest.NewKey(t, "App", false, t0)
	if err := primary.Revoke(packet.KeyCompromised, "", verifytest.Config(day(50), false)); err != nil {
		t.Fatal(err)
	}
	primary = roundTrip(t, primary)
	other := Signature{File: "app.sig", Result: SigNoKey, Reason: "made by a key relup doesn't have"}
	j := JudgeSignatures(primary, []Signature{other}, day(40), day(60))
	v := Decide(Evidence{Digest: Check{Outcome: Passed}, Signatures: []Signature{other}, Trusted: primary.PrimaryKey.Fingerprint, Key: j, Refreshed: true})
	if !strings.Contains(v.Label, "compromised") {
		t.Errorf("Decide(the trusted key revoked as compromised, signed by another key) = %v %q, judgement %+v; want the compromise named", v.Action, v.Label, j)
	}
}

// TestDecideNotCountedOnlyOtherKeys checks that only a signature known to
// be by another key is marked so: one by the trusted key that can't be
// used names no key.
func TestDecideNotCountedOnlyOtherKeys(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	data := []byte("app")
	k := verifytest.NewKey(t, "App", false, t0)
	sub := verifytest.SigningSubkey(t, k).PrivateKey
	sig := slices.Concat(verifytest.SignRaw(t, sub, data, verifytest.RawOptions{At: t0.Add(time.Hour)}), verifytest.SignRaw(t, sub, data, verifytest.RawOptions{At: t0.Add(time.Hour), Hash: crypto.SHA1}))
	sigs, err := CheckDetached(t.Context(), openpgp.EntityList{k}, bytes.NewReader(data), sig, t0.Add(2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	v := Decide(Evidence{Signatures: append(sigs, sigBy(foundKey, SigGood)), Trusted: k.PrimaryKey.Fingerprint, Key: KeyJudgement{OK: true}, Refreshed: true})
	marked := 0
	for _, r := range v.Reasons {
		if strings.Contains(r, "not the trusted key") {
			marked++
			if strings.Contains(r, "too weak") {
				t.Errorf("Decide(a good and a SHA-1 signature by the trusted key) reason %q; want the trusted key's signature not called another key's", r)
			}
		}
	}
	if marked != 1 {
		t.Errorf("Decide(two signatures by the trusted key, one by another) reasons = %q; want the other key's marked once", v.Reasons)
	}
}
