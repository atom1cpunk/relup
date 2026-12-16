package verify

import (
	"bytes"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/verify/verifytest"
)

// TestReadKeys reads real key files: Brave's with three keys in three
// armored blocks (only the one that signed is used), Syncthing's old key
// as keys.openpgp.org serves it, without a name (skipped, with a reason,
// next to a readable one), a binary copy, and files with no key.
func TestReadKeys(t *testing.T) {
	brave := readSig(t, "brave-github-checksums-pre-release.asc")
	keys, skipped, err := ReadKeys(brave)
	if err != nil || len(keys) != 3 || len(skipped) != 0 {
		t.Fatalf("ReadKeys(Brave's three keys) = %d keys, %v, %v", len(keys), skipped, err)
	}
	list := readSig(t, "brave-browser-beta-1.102.69-1.x86_64.rpm.sha256")
	sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(list), readSig(t, "brave-browser-beta-1.102.69-1.x86_64.rpm.sha256.asc"), now)
	if err != nil {
		t.Fatal(err)
	}
	var good []byte
	for _, s := range sigs {
		if s.Result == SigGood {
			good = s.Primary
		}
	}
	if signer := KeyThatSigned(keys, sigs); good == nil || signer == nil || !bytes.Equal(signer.PrimaryKey.Fingerprint, good) {
		t.Errorf("KeyThatSigned(Brave) = %v, want the key that signed, %X", signer, good)
	}
	if signer := KeyThatSigned(keys, nil); signer != nil {
		t.Errorf("KeyThatSigned(no signatures) = %X, want none", signer.PrimaryKey.Fingerprint)
	}

	nameless := readSig(t, "syncthing-old-key-vks.asc")
	if _, skipped, err := ReadKeys(nameless); !errors.Is(err, ErrNoKey) || len(skipped) != 1 {
		t.Errorf("ReadKeys(a v4 key without a name) = %v, %v; want ErrNoKey, one skipped", skipped, err)
	}
	both := append(append(bytes.Clone(nameless), '\n'), readSig(t, "syncthing-release-key.asc")...)
	if keys, skipped, err := ReadKeys(both); err != nil || len(keys) != 1 || len(skipped) != 1 || !strings.Contains(skipped[0], "can't read") {
		t.Errorf("ReadKeys(nameless, then named) = %d keys, %v, %v; want one key, one skipped", len(keys), skipped, err)
	}

	binary, err := SerializeKey(readKeys(t, "keepassxc-key.asc")[0])
	if err != nil {
		t.Fatal(err)
	}
	if keys, _, err := ReadKeys(binary); err != nil || len(keys) != 1 {
		t.Errorf("ReadKeys(binary) = %d keys, %v", len(keys), err)
	}

	for name, data := range map[string][]byte{
		"empty":     nil,
		"a list":    list,
		"a sig":     readSig(t, "brave-browser-beta-1.102.69-1.x86_64.rpm.sha256.asc"),
		"bad armor": []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n!!!\n-----END PGP PUBLIC KEY BLOCK-----\n"),
	} {
		if keys, _, err := ReadKeys(data); !errors.Is(err, ErrNoKey) {
			t.Errorf("ReadKeys(%s) = %d keys, %v; want ErrNoKey", name, len(keys), err)
		}
	}
}

func TestKeyServerPath(t *testing.T) {
	tests := []struct {
		issuer []byte
		keyID  uint64
		want   string
		ok     bool
	}{
		{[]byte{0xbf, 0x5a, 0x66}, 0x1234, "/vks/v1/by-fingerprint/BF5A66", true},
		{nil, 0xCFB4C2166397D0D2, "/vks/v1/by-keyid/CFB4C2166397D0D2", true},
		{nil, 0x12, "/vks/v1/by-keyid/0000000000000012", true},
		{nil, 0, "", false},
	}
	for _, tt := range tests {
		got, ok := KeyServerPath(tt.issuer, tt.keyID)
		if got != tt.want || ok != tt.ok {
			t.Errorf("KeyServerPath(%x, %x) = %q, %v; want %q, %v", tt.issuer, tt.keyID, got, ok, tt.want, tt.ok)
		}
	}
}

// keyServer is a fake keys.openpgp.org (and a key link's host) that
// serves files by path.
func keyServer(t *testing.T, files map[string][]byte) (*fetch.Client, string) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := files[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(data)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	f := fetch.New(fetch.Options{
		Hosts:   fetch.Hosts{KeyServer: u.Host},
		RootCAs: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
	})
	return f, srv.URL
}

func TestFetchKeys(t *testing.T) {
	keepassxc := readSig(t, "keepassxc-key.asc")
	f, base := keyServer(t, map[string][]byte{
		"/vks/v1/by-fingerprint/BF5A669F2272CF4324C1FDA8CFB4C2166397D0D2": keepassxc,
		"/vks/v1/by-keyid/B7A66F03B59076A8":                               keepassxc,
		"/vks/v1/by-fingerprint/37C84554E7E0A261E4F76E1ED26E6ED000654A3E": readSig(t, "syncthing-old-key-vks.asc"),
		"/keys/brave.asc": readSig(t, "brave-github-checksums-pre-release.asc"),
	})
	server := KeySource{Kind: FromKeyServer}
	tests := []struct {
		name   string
		src    KeySource
		issuer string
		keyID  uint64
		keys   int
		noKey  bool
	}{
		{"by fingerprint", server, "BF5A669F2272CF4324C1FDA8CFB4C2166397D0D2", 0, 1, false},
		{"by a subkey's key ID", server, "", 0xB7A66F03B59076A8, 1, false},
		{"not there", server, "0000000000000000000000000000000000000000", 0, 0, true},
		{"without a name", server, "37C84554E7E0A261E4F76E1ED26E6ED000654A3E", 0, 0, true},
		{"no issuer", server, "", 0, 0, true},
		{"the user's link", KeySource{Kind: FromLink, Link: base + "/keys/brave.asc"}, "", 0, 3, false},
		{"a link not there", KeySource{Kind: FromLink, Link: base + "/keys/none.asc"}, "", 0, 0, true},
	}
	for _, tt := range tests {
		issuer, _ := hexBytes(tt.issuer)
		keys, _, err := FetchKeys(t.Context(), f, tt.src, issuer, tt.keyID)
		if len(keys) != tt.keys || errors.Is(err, ErrNoKey) != tt.noKey || (err != nil) != tt.noKey {
			t.Errorf("FetchKeys(%s) = %d keys, %v; want %d keys, no key %v", tt.name, len(keys), err, tt.keys, tt.noKey)
		}
	}
}

func hexBytes(s string) ([]byte, error) {
	if s == "" {
		return nil, nil
	}
	b := make([]byte, len(s)/2)
	for i := range b {
		var v byte
		for _, c := range s[2*i : 2*i+2] {
			v <<= 4
			switch {
			case c >= '0' && c <= '9':
				v |= byte(c - '0')
			case c >= 'A' && c <= 'F':
				v |= byte(c - 'A' + 10)
			}
		}
		b[i] = v
	}
	return b, nil
}

func TestKeyFiles(t *testing.T) {
	names := []string{
		"KEYS", "release-key.asc", "pubkey.gpg", "signing-key.pub", "keepassxc_master_signing_key.asc", "KEY.txt",
		"app.tar.gz", "app.tar.gz.asc", "SHA256SUMS.asc", "keyring-tool-linux-amd64", "keymapper.AppImage",
	}
	want := []string{"KEYS", "release-key.asc", "pubkey.gpg", "signing-key.pub", "keepassxc_master_signing_key.asc", "KEY.txt"}
	if diff := cmp.Diff(want, KeyFiles(names)); diff != "" {
		t.Errorf("KeyFiles() mismatch (-want +got):\n%s", diff)
	}
}

func TestFacts(t *testing.T) {
	key := readKeys(t, "keepassxc-key.asc")[0]
	got := Facts(key, KeySource{Kind: FromKeyServer})
	if !got.Confirmed || len(got.Owners) != 1 || got.Owners[0] != "KeePassXC Release <release@keepassxc.org>" || got.Created.IsZero() {
		t.Errorf("Facts(KeePassXC, keyserver) = %+v", got)
	}
	if got := Facts(key, KeySource{Kind: FromRelease, Link: "key.asc"}); got.Confirmed {
		t.Errorf("Facts(a key from the release) = %+v, want its owner unconfirmed", got)
	}

	nameless := verifytest.NewKey(t, "", true, time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	tests := []struct {
		key  *openpgp.Entity
		src  SourceKind
		want bool
	}{
		{key, FromKeyServer, true},
		{nameless, FromKeyServer, false}, // no confirmed owner: not found there
		{nameless, FromLink, true},
		{nameless, FromRelease, true},
	}
	for _, tt := range tests {
		if got := FirstUse(tt.key, KeySource{Kind: tt.src}); got != tt.want {
			t.Errorf("FirstUse(%d identities, %v) = %v, want %v", len(tt.key.Identities), tt.src, got, tt.want)
		}
	}
}

// roundTrip returns key's public part read back, as relup stores it: a
// copy sharing nothing with key.
func roundTrip(t *testing.T, key *openpgp.Entity) *openpgp.Entity {
	t.Helper()
	data, err := SerializeKey(key)
	if err != nil {
		t.Fatal(err)
	}
	keys, _, err := ReadKeys(data)
	if err != nil {
		t.Fatal(err)
	}
	return keys[0]
}

// TestMerge picks up, for v4 and v6 keys, what a project adds to its key
// (a revocation, a new signing subkey, a subkey's extended expiry), and
// rejects what its primary key didn't sign (another key's subkey, a
// revocation by another key); nothing is ever removed (6b.10).
func TestMerge(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	data := []byte("app")
	for _, v6 := range []bool{false, true} {
		key := verifytest.NewKey(t, "App", v6, t0)
		stored := roundTrip(t, key)

		// A new signing subkey: a signature by it counts only after merging.
		c := verifytest.Config(day(5), v6)
		if err := key.AddSigningSubkey(c); err != nil {
			t.Fatal(err)
		}
		newSub := key.Subkeys[len(key.Subkeys)-1]
		sig := verifytest.SignRaw(t, newSub.PrivateKey, data, verifytest.RawOptions{At: day(6)})
		if sigs, _ := CheckDetached(t.Context(), openpgp.EntityList{stored}, bytes.NewReader(data), sig, now); len(sigs) == 1 && sigs[0].Result == SigGood {
			t.Fatalf("v6 %v: a new subkey's signature is good before merging", v6)
		}
		changed, rejected, err := Merge(stored, roundTrip(t, key))
		if err != nil || !changed || len(rejected) != 0 {
			t.Fatalf("v6 %v: Merge(a new subkey) = %v, %v, %v", v6, changed, rejected, err)
		}
		stored = roundTrip(t, stored) // as saved and read again
		if sigs, err := CheckDetached(t.Context(), openpgp.EntityList{stored}, bytes.NewReader(data), sig, now); err != nil || len(sigs) != 1 || sigs[0].Result != SigGood {
			t.Errorf("v6 %v: the new subkey's signature after merging = %+v, %v; want good", v6, sigs, err)
		}

		// The same again: nothing new.
		if changed, _, _ := Merge(stored, roundTrip(t, key)); changed {
			t.Errorf("v6 %v: merging the same key twice changed it", v6)
		}

		// A subkey's expiry, extended.
		short := verifytest.Config(day(7), v6)
		short.KeyLifetimeSecs = 30 * 24 * 3600
		if err := key.AddSigningSubkey(short); err != nil {
			t.Fatal(err)
		}
		expiring := &key.Subkeys[len(key.Subkeys)-1]
		if _, _, err := Merge(stored, roundTrip(t, key)); err != nil {
			t.Fatal(err)
		}
		stored = roundTrip(t, stored)
		if err := ValidAt(stored, expiring.PublicKey.Fingerprint, day(60)); err == nil {
			t.Fatalf("v6 %v: the subkey is valid after it expired", v6)
		}
		verifytest.ExtendSubkey(t, key, expiring, day(20), 365*24*time.Hour)
		if changed, _, err := Merge(stored, roundTrip(t, key)); err != nil || !changed {
			t.Fatalf("v6 %v: Merge(an extended expiry) = %v, %v", v6, changed, err)
		}
		stored = roundTrip(t, stored)
		if err := ValidAt(stored, expiring.PublicKey.Fingerprint, day(60)); err != nil {
			t.Errorf("v6 %v: ValidAt(day 60) after the extension = %v, want valid", v6, err)
		}

		// A revocation, kept when a later copy leaves it out.
		before := roundTrip(t, key)
		if err := key.Revoke(packet.KeySuperseded, "replaced", verifytest.Config(day(30), v6)); err != nil {
			t.Fatal(err)
		}
		if changed, _, err := Merge(stored, roundTrip(t, key)); err != nil || !changed {
			t.Fatalf("v6 %v: Merge(a revocation) = %v, %v", v6, changed, err)
		}
		if changed, _, _ := Merge(stored, before); changed {
			t.Errorf("v6 %v: merging an older copy changed the key", v6)
		}
		stored = roundTrip(t, stored)
		revs := Revocations(stored)
		if len(revs) != 1 || revs[0].Compromised() || !revs[0].HasReason || !bytes.Equal(revs[0].Key, key.PrimaryKey.Fingerprint) {
			t.Errorf("v6 %v: Revocations() = %+v, want one superseded revocation of the primary key", v6, revs)
		}

		// Forged additions: another key's subkey with its binding, and a
		// revocation another key made, put into a copy of our key.
		other := verifytest.NewKey(t, "Other", v6, t0)
		if err := other.Revoke(packet.KeyCompromised, "", verifytest.Config(day(40), v6)); err != nil {
			t.Fatal(err)
		}
		forged := roundTrip(t, key)
		otherCopy := roundTrip(t, other)
		forged.Subkeys = append(forged.Subkeys, otherCopy.Subkeys...)
		forged.Revocations = append(forged.Revocations, otherCopy.Revocations...)
		changed, rejected, err = Merge(stored, forged)
		if want := 1 + len(otherCopy.Subkeys); err != nil || changed || len(rejected) != want {
			t.Errorf("v6 %v: Merge(forged additions) = %v, %v, %v; want nothing added, %d rejected", v6, changed, rejected, err, want)
		}
		if revs := Revocations(stored); len(revs) != 1 {
			t.Errorf("v6 %v: after the forged merge, Revocations() = %+v", v6, revs)
		}

		// A user ID the project adds is merged; one another key certified
		// isn't.
		if err := key.AddUserId("App 2", "", "app2@example.invalid", verifytest.Config(day(41), v6)); err != nil {
			t.Fatal(err)
		}
		if changed, rejected, err := Merge(stored, roundTrip(t, key)); err != nil || !changed || len(rejected) != 0 {
			t.Errorf("v6 %v: Merge(a new user ID) = %v, %v, %v", v6, changed, rejected, err)
		}
		if err := other.AddUserId("Forged", "", "forged@example.invalid", verifytest.Config(day(42), v6)); err != nil {
			t.Fatal(err)
		}
		forged = roundTrip(t, key)
		for name, id := range roundTrip(t, other).Identities {
			if strings.HasPrefix(name, "Forged") {
				forged.Identities[name] = id
			}
		}
		if changed, rejected, err := Merge(stored, forged); err != nil || changed || len(rejected) != 1 {
			t.Errorf("v6 %v: Merge(another key's user ID) = %v, %v, %v; want one rejected", v6, changed, rejected, err)
		}
		if len(roundTrip(t, stored).Identities) != 2 {
			t.Errorf("v6 %v: stored identities = %v, want App and App 2", v6, roundTrip(t, stored).Identities)
		}

		if _, _, err := Merge(stored, roundTrip(t, other)); err == nil {
			t.Errorf("v6 %v: Merge(another primary key) succeeded", v6)
		}
	}
}

// TestMergeNewObjects checks that merged signatures are new objects:
// go-crypto caches a check's result on them, so sharing one with the fresh
// copy could carry a result over.
func TestMergeNewObjects(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	stored := roundTrip(t, key)
	if err := key.Revoke(packet.KeyRetired, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	fresh := roundTrip(t, key)
	if _, _, err := Merge(stored, fresh); err != nil {
		t.Fatal(err)
	}
	if len(stored.Revocations) != 1 || stored.Revocations[0] == fresh.Revocations[0] {
		t.Errorf("the merged revocation is fresh's own object")
	}
}

func TestRevocationCompromised(t *testing.T) {
	tests := []struct {
		r    Revocation
		want bool
	}{
		{Revocation{}, true}, // no reason given
		{Revocation{Reason: packet.NoReason, HasReason: true}, true},
		{Revocation{Reason: packet.KeyCompromised, HasReason: true}, true},
		{Revocation{Reason: packet.KeySuperseded, HasReason: true}, false},
		{Revocation{Reason: packet.KeyRetired, HasReason: true}, false},
		{Revocation{Reason: packet.NewReasonForRevocation(99), HasReason: true}, true}, // unknown
	}
	for _, tt := range tests {
		if got := tt.r.Compromised(); got != tt.want {
			t.Errorf("Revocation{%d, %v}.Compromised() = %v, want %v", tt.r.Reason, tt.r.HasReason, got, tt.want)
		}
	}
}

// TestValidAt checks go-crypto's verdict on a key at a date: an expired
// primary key, a soft revocation (only from its date) and a hard one (at
// every date).
func TestValidAt(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	for _, v6 := range []bool{false, true} {
		c := verifytest.Config(t0, v6)
		c.KeyLifetimeSecs = 30 * 24 * 3600
		expiring, err := openpgp.NewEntity("App", "", "app@example.invalid", c)
		if err != nil {
			t.Fatal(err)
		}
		fpr := expiring.PrimaryKey.Fingerprint
		if err := ValidAt(expiring, fpr, day(10)); err != nil {
			t.Errorf("v6 %v: ValidAt(day 10) = %v, want valid", v6, err)
		}
		if err := ValidAt(expiring, fpr, day(40)); err == nil {
			t.Errorf("v6 %v: ValidAt(after expiry) = nil, want expired", v6)
		}

		soft := verifytest.NewKey(t, "Soft", v6, t0)
		if err := soft.Revoke(packet.KeySuperseded, "", verifytest.Config(day(20), v6)); err != nil {
			t.Fatal(err)
		}
		soft = roundTrip(t, soft)
		sub := verifytest.SigningSubkey(t, soft).PublicKey.Fingerprint
		if err := ValidAt(soft, sub, day(10)); err != nil {
			t.Errorf("v6 %v: ValidAt(before a soft revocation) = %v, want valid", v6, err)
		}
		if err := ValidAt(soft, sub, day(25)); err == nil {
			t.Errorf("v6 %v: ValidAt(after a soft revocation) = nil, want revoked", v6)
		}

		hard := verifytest.NewKey(t, "Hard", v6, t0)
		if err := hard.Revoke(packet.KeyCompromised, "", verifytest.Config(day(20), v6)); err != nil {
			t.Fatal(err)
		}
		hard = roundTrip(t, hard)
		if err := ValidAt(hard, hard.PrimaryKey.Fingerprint, day(10)); err == nil {
			t.Errorf("v6 %v: ValidAt(before a hard revocation) = nil, want revoked", v6)
		}
		if err := ValidAt(hard, []byte{1, 2, 3}, day(10)); err == nil {
			t.Errorf("v6 %v: ValidAt(another key's fingerprint) = nil", v6)
		}
	}
}

// FuzzReadKeys reads key files from anywhere: it must never panic, and a
// key it returns must be one go-crypto read in full.
func FuzzReadKeys(f *testing.F) {
	for _, name := range []string{"keepassxc-key.asc", "brave-github-checksums-pre-release.asc", "syncthing-old-key-vks.asc"} {
		f.Add(readSig(f, name))
	}
	f.Add([]byte("-----BEGIN PGP PUBLIC KEY BLOCK-----\n\n-----END PGP PUBLIC KEY BLOCK-----\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		keys, _, err := ReadKeys(data)
		if err == nil && len(keys) == 0 {
			t.Errorf("ReadKeys() = no keys, no error")
		}
		for _, k := range keys {
			if k.PrimaryKey == nil {
				t.Errorf("ReadKeys() returned a key without a primary key")
			}
		}
	})
}

func TestLoadTrusted(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", true, t0)
	other := verifytest.NewKey(t, "Other", true, t0)
	fpr := Fingerprint(key.PrimaryKey.Fingerprint)
	one, _ := SerializeKey(key)
	two, _ := SerializeKey(other)
	tests := []struct {
		name string
		data []byte
		ok   bool
	}{
		{"the key", one, true},
		{"another key", two, false},
		{"both keys", append(bytes.Clone(one), two...), false},
		{"nothing", nil, false},
		{"garbage", []byte("not a key"), false},
	}
	for _, tt := range tests {
		got, err := LoadTrusted(fpr, tt.data)
		if (err == nil) != tt.ok || tt.ok && Fingerprint(got.PrimaryKey.Fingerprint) != fpr {
			t.Errorf("LoadTrusted(%s) = %v, %v; want ok %v", tt.name, got, err, tt.ok)
		}
	}
	if _, err := LoadTrusted(strings.ToLower(fpr), one); err == nil {
		t.Errorf("LoadTrusted(a lower-case fingerprint) succeeded: config.json keeps upper case")
	}
}

// TestRefreshNotes checks what a refresh says about each source: a key
// file without the trusted key, one that can't be read, and a forged
// addition, with the key itself left unchanged.
func TestRefreshNotes(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	other := verifytest.NewKey(t, "Other", false, t0)
	forged := roundTrip(t, key)
	forged.Subkeys = append(forged.Subkeys, roundTrip(t, other).Subkeys...)
	forgedData, _ := SerializeKey(forged)
	otherData, _ := SerializeKey(other)
	stored := roundTrip(t, key)
	r, err := Refresh(t.Context(), nil, stored, nil, map[string][]byte{
		"a.asc": otherData, "b.asc": []byte("junk"), "c.asc": forgedData,
	})
	if err != nil || r.Changed || !r.Refreshed || len(r.Notes) != 2+len(other.Subkeys) {
		t.Errorf("Refresh() = %+v, %v; want refreshed, unchanged, a note for each file and rejection", r, err)
	}
}
