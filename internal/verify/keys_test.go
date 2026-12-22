package verify

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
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
	if signer, _, err := KeyThatSigned(keys, sigs); err != nil || good == nil || signer == nil || !bytes.Equal(signer.PrimaryKey.Fingerprint, good) {
		t.Errorf("KeyThatSigned(Brave) = %v, want the key that signed, %X", signer, good)
	}
	if signer, _, _ := KeyThatSigned(keys, nil); signer != nil {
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

	// Key files joined together: a byte order mark before the second block
	// is passed over, and a block with text in front of its BEGIN line,
	// which armor.Decode skips without a word, is said to be skipped.
	keepass := readSig(t, "keepassxc-key.asc")
	syncthing := readSig(t, "syncthing-release-key.asc")
	joined := append(append(bytes.Clone(keepass), "\n\uFEFF"...), syncthing...)
	if keys, skipped, err := ReadKeys(joined); err != nil || len(keys) != 2 || len(skipped) != 0 {
		t.Errorf("ReadKeys(two key files, the second after a byte order mark) = %d keys, %v, %v; want two, none skipped", len(keys), skipped, err)
	}
	odd := strings.Replace(string(keepass), "-----BEGIN PGP PUBLIC KEY BLOCK-----", "-----BEGIN PGP PUBLIC KEY BLOCKXXXXX", 1)
	if keys, skipped, err := ReadKeys([]byte(odd + "\nkey: " + string(syncthing))); err != nil || len(keys) != 1 || len(skipped) != 1 {
		t.Errorf("ReadKeys(an odd BEGIN line, then text before a BEGIN line) = %d keys, %v, %v; want one, one skipped", len(keys), skipped, err)
	}
	prefixed := append(append(bytes.Clone(keepass), "\nkey: "...), syncthing...)
	if keys, skipped, err := ReadKeys(prefixed); err != nil || len(keys) != 1 || len(skipped) != 1 {
		t.Errorf("ReadKeys(a second block with text before it) = %d keys, %v, %v; want one, one skipped", len(keys), skipped, err)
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

func TestFetchKeyFile(t *testing.T) {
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
		var keys openpgp.EntityList
		data, err := FetchKeyFile(t.Context(), f, tt.src, issuer, tt.keyID)
		if err == nil {
			keys, _, err = ReadKeys(data)
		}
		if len(keys) != tt.keys || errors.Is(err, ErrNoKey) != tt.noKey || (err != nil) != tt.noKey {
			t.Errorf("FetchKeyFile(%s), read = %d keys, %v; want %d keys, no key %v", tt.name, len(keys), err, tt.keys, tt.noKey)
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
		"keyd-2.4.tar.gz", "KEYD-2.4.TAR.GZ.ASC",
	}
	want := []string{"KEYS", "release-key.asc", "pubkey.gpg", "signing-key.pub", "keepassxc_master_signing_key.asc", "KEY.txt"}
	if diff := cmp.Diff(want, KeyFiles(names)); diff != "" {
		t.Errorf("KeyFiles() mismatch (-want +got):\n%s", diff)
	}
}

func TestFacts(t *testing.T) {
	key := readKeys(t, "keepassxc-key.asc")[0]
	got := Facts(key, KeySource{Kind: FromKeyServer}, now)
	if len(got.Confirmed) != 0 || len(got.Owners) != 1 || got.Owners[0] != "KeePassXC Release <release@keepassxc.org>" || got.Created.IsZero() {
		t.Errorf("Facts(KeePassXC, keyserver) = %+v, want its owner, not marked confirmed", got)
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
		if got := FirstUse(tt.key, KeySource{Kind: tt.src}, now); got != tt.want {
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
// file without the trusted key, one that can't be read, and one with the
// key and a forged addition, each refusal naming the key, with the key
// itself left unchanged.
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
	}, FromRelease)
	if err != nil || r.Changed || !r.Refreshed || len(r.Notes) != 3+len(other.Subkeys) {
		t.Errorf("Refresh() = %+v, %v; want refreshed, unchanged, a note for each file and rejection", r, err)
	}
	for _, want := range []string{"(a.asc): proves nothing on its own: the trusted key isn't there", "(c.asc): proves nothing on its own: the key, nothing new", "(c.asc): proves nothing on its own: " + refusedNote + Fingerprint(key.PrimaryKey.Fingerprint) + ": "} {
		if !slices.ContainsFunc(r.Notes, func(n string) bool { return strings.Contains(n, want) }) {
			t.Errorf("Refresh() notes = %q; want one with %q", r.Notes, want)
		}
	}
}

// padded returns sig with an unsigned subpacket of n bytes of fill added:
// what anyone can do to a signature without the key.
func padded(t *testing.T, sig *packet.Signature, n int, fill byte) *packet.Signature {
	t.Helper()
	var buf bytes.Buffer
	if err := sig.Serialize(&buf); err != nil {
		t.Fatal(err)
	}
	body, ok := packetBody(buf.Bytes())
	if !ok || sig.Version != 4 {
		t.Fatalf("padded: a v4 signature written by go-crypto expected")
	}
	hashed := int(body[4])<<8 | int(body[5])
	at := 6 + hashed
	unsigned := int(body[at])<<8 | int(body[at+1])
	sub := append([]byte{0xff, byte((n + 1) >> 24), byte((n + 1) >> 16), byte((n + 1) >> 8), byte(n + 1), 101}, bytes.Repeat([]byte{fill}, n)...)
	total := unsigned + len(sub)
	nb := slices.Concat(body[:at], []byte{byte(total >> 8), byte(total)}, body[at+2:at+2+unsigned], sub, body[at+2+unsigned:])
	p := slices.Concat([]byte{0xc2, 0xff, byte(len(nb) >> 24), byte(len(nb) >> 16), byte(len(nb) >> 8), byte(len(nb))}, nb)
	got, err := packet.Read(bytes.NewReader(p))
	if err != nil {
		t.Fatalf("padded: %v", err)
	}
	return got.(*packet.Signature)
}

// TestMergePadded checks copies of one signature that differ only in their
// unsigned area: one signature, added once; a copy with a large unsigned
// area is refused; and a key can't be made to grow past maxKeySize.
func TestMergePadded(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	stored := roundTrip(t, key)
	if err := key.Revoke(packet.KeySuperseded, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	rev := key.Revocations[0].Packet

	fresh := roundTrip(t, key)
	for i := range 20 {
		fresh.Revocations = append(fresh.Revocations, packet.NewVerifiableSig(padded(t, rev, 100, byte(i))))
	}
	if _, rejected, err := Merge(stored, fresh); err != nil || len(stored.Revocations) != 1 || len(rejected) != 0 {
		t.Errorf("Merge(20 padded copies of one revocation) = %d revocations, %v, %v; want one", len(stored.Revocations), rejected, err)
	}

	stored = roundTrip(t, func() *openpgp.Entity { k := roundTrip(t, key); k.Revocations = nil; return k }())
	big := roundTrip(t, key)
	big.Revocations = []*packet.VerifiableSignature{packet.NewVerifiableSig(padded(t, rev, 60<<10, 1))}
	if changed, rejected, _ := Merge(stored, big); !changed || len(rejected) != 0 || len(Revocations(stored)) != 1 || keySize(stored) > 4<<10 {
		t.Errorf("Merge(a revocation with 60 KB unsigned) = %v, %v, %d revocations, size %d; want it kept without its unsigned data", changed, rejected, len(Revocations(stored)), keySize(stored))
	}
	direct := &packet.Signature{Version: 4, SigType: packet.SigTypeDirectSignature, PubKeyAlgo: key.PrimaryKey.PubKeyAlgo, Hash: rev.Hash, CreationTime: t0.Add(time.Minute)}
	if err := direct.SignDirectKeyBinding(key.PrimaryKey, key.PrivateKey, verifytest.Config(direct.CreationTime, false)); err != nil {
		t.Fatal(err)
	}
	bigDirect := roundTrip(t, key)
	bigDirect.Revocations = nil
	bigDirect.DirectSignatures = []*packet.VerifiableSignature{packet.NewVerifiableSig(padded(t, direct, 60<<10, 1))}
	if _, rejected, _ := Merge(stored, bigDirect); len(rejected) != 1 || !strings.Contains(rejected[0], "unsigned") {
		t.Errorf("Merge(a direct-key signature with 60 KB unsigned) = %v; want it refused", rejected)
	}

	// Many real signatures, each padded below maxUnsigned: the key stops
	// at maxKeySize.
	stored = roundTrip(t, func() *openpgp.Entity { k := roundTrip(t, key); k.Revocations = nil; return k }())
	many := roundTrip(t, key)
	many.Revocations = nil
	for i := range maxKeySize/(maxUnsigned-200) + 10 {
		d := &packet.Signature{Version: 4, SigType: packet.SigTypeDirectSignature, PubKeyAlgo: key.PrimaryKey.PubKeyAlgo, Hash: rev.Hash, CreationTime: t0.Add(time.Duration(i+2) * time.Minute)}
		d.IssuerKeyId = &key.PrimaryKey.KeyId
		if err := d.SignDirectKeyBinding(key.PrimaryKey, key.PrivateKey, verifytest.Config(d.CreationTime, false)); err != nil {
			t.Fatal(err)
		}
		many.DirectSignatures = append(many.DirectSignatures, packet.NewVerifiableSig(padded(t, d, maxUnsigned-200, 2)))
	}
	if _, rejected, err := Merge(stored, many); err != nil || len(rejected) == 0 || keySize(stored) > maxKeySize {
		t.Errorf("Merge(many padded direct-key signatures) = %d rejected, %v, size %d; want the key kept under %d", len(rejected), err, keySize(stored), maxKeySize)
	}
	// A full key still takes its revocation.
	if _, rejected, err := Merge(stored, roundTrip(t, key)); err != nil || len(Revocations(stored)) != 1 {
		t.Errorf("Merge(the key's revocation into a full key) = %d revocations, %v, %v; want it kept", len(Revocations(stored)), rejected, err)
	}
}

// TestMergeEveryCopy checks a key file holding the same key twice, an old
// export and then a newer one: both a refresh and the first use take what
// the newer copy adds.
func TestMergeEveryCopy(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	old, _ := SerializeKey(key)
	stored := roundTrip(t, key)
	if err := key.AddSigningSubkey(verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	newSub := key.Subkeys[len(key.Subkeys)-1]
	if err := key.Revoke(packet.KeyRetired, "", verifytest.Config(t0.Add(2*time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	newer, _ := SerializeKey(key)
	file := slices.Concat(old, newer)

	r, err := Refresh(t.Context(), nil, stored, nil, map[string][]byte{"KEYS": file}, FromRelease)
	if err != nil || !r.Changed || len(Revocations(stored)) != 1 || len(stored.Subkeys) != len(key.Subkeys) {
		t.Errorf("Refresh(old copy, then newer) = %+v, %v; %d revocations, %d subkeys; want the newer copy's", r, err, len(Revocations(stored)), len(stored.Subkeys))
	}

	keys, _, err := ReadKeys(file)
	if err != nil || len(keys) != 2 {
		t.Fatalf("ReadKeys(two copies) = %d, %v", len(keys), err)
	}
	data := []byte("app")
	sig := verifytest.SignRaw(t, newSub.PrivateKey, data, verifytest.RawOptions{At: t0.Add(90 * time.Minute)})
	sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(data), sig, now)
	if err != nil {
		t.Fatal(err)
	}
	signer, _, err := KeyThatSigned(keys, sigs)
	if err != nil || signer == nil || len(signer.Subkeys) != len(key.Subkeys) || len(Revocations(signer)) != 1 {
		t.Errorf("KeyThatSigned(two copies) = %v, %v; want one key with the newer copy's subkey and revocation", signer, err)
	}
}

// TestRefreshOwnSource checks that a key file in the release doesn't hide
// that the key's own source failed: "key not refreshed".
func TestRefreshOwnSource(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	data, _ := SerializeKey(key)
	f, _ := keyServer(t, nil) // has nothing
	r, err := Refresh(t.Context(), f, roundTrip(t, key), []KeySource{{Kind: FromKeyServer}}, map[string][]byte{"KEYS": data}, FromKeyServer)
	if err != nil || r.Refreshed {
		t.Errorf("Refresh(keyserver without the key, the key in the release) = %+v, %v; want not refreshed", r, err)
	}
	r, err = Refresh(t.Context(), f, roundTrip(t, key), nil, map[string][]byte{"KEYS": data}, FromRelease)
	if err != nil || !r.Refreshed {
		t.Errorf("Refresh(a key from the release, the key in the release) = %+v, %v; want refreshed", r, err)
	}

	// Only the source in key_from refreshes the key: the user's link doesn't
	// hide a keyserver that failed.
	f, base := keyServer(t, map[string][]byte{"/key.asc": data})
	sources := []KeySource{{Kind: FromKeyServer}, {Kind: FromLink, Link: base + "/key.asc"}}
	r, err = Refresh(t.Context(), f, roundTrip(t, key), sources, nil, FromKeyServer)
	if err != nil || r.Refreshed {
		t.Errorf("Refresh(a key from the keyserver, which hasn't it; the link has it) = %+v, %v; want not refreshed", r, err)
	}
	r, err = Refresh(t.Context(), f, roundTrip(t, key), sources[1:], nil, FromLink)
	if err != nil || !r.Refreshed {
		t.Errorf("Refresh(a key from the link, which has it) = %+v, %v; want refreshed", r, err)
	}
}

// TestLoneRevocations checks revocations published apart from the key: a
// revocation certificate in a block of its own, or one put after the key's
// packets in a binary file. A refresh merges them whatever else the file
// holds, and ReadKeys gives them to the key it reads, so first use never
// pins the key without them. Another key's revocation is left out.
func TestLoneRevocations(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	other := verifytest.NewKey(t, "Other", false, t0)
	plain := mustSerialize(t, key)
	sub := verifytest.SigningSubkey(t, key)
	if err := key.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	if err := sub.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	if err := other.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	packets := func(sigs ...*packet.Signature) []byte {
		var buf bytes.Buffer
		for _, s := range sigs {
			if err := s.Serialize(&buf); err != nil {
				t.Fatal(err)
			}
		}
		return buf.Bytes()
	}
	armored := func(b []byte) []byte {
		var buf bytes.Buffer
		w, err := armor.Encode(&buf, "PGP PUBLIC KEY BLOCK", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(b)
		_ = w.Close()
		return buf.Bytes()
	}
	var subRev *packet.Signature
	for _, sk := range key.Subkeys {
		if len(sk.Revocations) > 0 {
			subRev = sk.Revocations[0].Packet
		}
	}
	revs := packets(key.Revocations[0].Packet, subRev, other.Revocations[0].Packet)
	files := map[string][]byte{
		"appended, binary":   slices.Concat(plain, revs),
		"a block of its own": slices.Concat(armored(plain), []byte("\n"), armored(revs)),
		"no key at all":      armored(revs),
	}
	stripped := func() *openpgp.Entity {
		k, err := LoadTrusted(Fingerprint(key.PrimaryKey.Fingerprint), plain)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	for name, file := range files {
		stored := stripped()
		r, err := Refresh(t.Context(), nil, stored, nil, map[string][]byte{"KEYS": file}, FromRelease)
		if err != nil || !r.Changed || len(Revocations(stored)) != 2 {
			t.Errorf("Refresh(KEYS: the key's revocations, %s) = %+v, %v, %d revocations; want both merged", name, r, err, len(Revocations(stored)))
		}
		if name == "no key at all" {
			continue
		}
		keys, _, err := ReadKeys(file)
		if err != nil || len(keys) != 1 || len(Revocations(keys[0])) != 2 {
			t.Errorf("ReadKeys(the key, its revocations %s) = %d keys, %v; want the key with both revocations", name, len(keys), err)
		}
	}
}

// TestValidAtDates checks ValidAt without a date, and that a key checked at
// one date answers correctly for another: go-crypto stores a check's result
// on the signature.
func TestValidAtDates(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	c := verifytest.Config(t0, false)
	c.KeyLifetimeSecs = 10 * 24 * 3600
	expired, err := openpgp.NewEntity("App", "", "app@example.invalid", c)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidAt(expired, expired.PrimaryKey.Fingerprint, time.Time{}); !errors.Is(err, ErrNoDate) {
		t.Errorf("ValidAt(an expired key, no date) = %v, want ErrNoDate", err)
	}

	key := verifytest.NewKey(t, "App", false, t0)
	var name string
	for n := range key.Identities {
		name = n
	}
	verifytest.RevokeUserID(t, key, name, day(20))
	key = roundTrip(t, key)
	fpr := key.PrimaryKey.Fingerprint
	fresh := ValidAt(roundTrip(t, key), fpr, day(30))
	if fresh == nil {
		t.Fatalf("ValidAt(the only user ID revoked) = nil; the test needs go-crypto to refuse it")
	}
	if err := ValidAt(key, fpr, day(10)); err != nil {
		t.Errorf("ValidAt(before the user ID's revocation) = %v, want valid", err)
	}
	if err := ValidAt(key, fpr, day(30)); err == nil {
		t.Errorf("ValidAt(after it, the key checked at an earlier date first) = nil, want %v", fresh)
	}
}

// TestFactsValidOwners checks that a revoked user ID isn't shown as an owner
// claim.
func TestFactsValidOwners(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	if err := key.AddUserId("Old", "", "old@example.invalid", verifytest.Config(t0, false)); err != nil {
		t.Fatal(err)
	}
	verifytest.RevokeUserID(t, key, "Old <old@example.invalid>", t0.Add(time.Hour))
	key = roundTrip(t, key)
	got := Facts(key, KeySource{Kind: FromKeyServer}, now)
	if len(got.Owners) != 1 || strings.HasPrefix(got.Owners[0], "Old") {
		t.Errorf("Facts(one user ID revoked).Owners = %q, want only the valid one", got.Owners)
	}

	only := verifytest.NewKey(t, "Gone", true, t0)
	for n := range only.Identities {
		verifytest.RevokeUserID(t, only, n, t0.Add(time.Hour))
	}
	if FirstUse(roundTrip(t, only), KeySource{Kind: FromKeyServer}, now) {
		t.Errorf("FirstUse(a keyserver key whose only user ID is revoked) = true, want not found there")
	}
}

// TestReadKeysSkippedInOneBlock checks the note for a key go-crypto skips
// silently: Syncthing's nameless key with a named key in one armored block,
// or in one binary file; and the message for a file with no key.
func TestReadKeysSkippedInOneBlock(t *testing.T) {
	dearmor := func(name string) []byte {
		b, err := armor.Decode(bytes.NewReader(readSig(t, name)))
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(b.Body)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	binary := slices.Concat(dearmor("syncthing-old-key-vks.asc"), dearmor("syncthing-release-key.asc"))
	var armored bytes.Buffer
	w, _ := armor.Encode(&armored, "PGP PUBLIC KEY BLOCK", nil)
	_, _ = w.Write(binary)
	_ = w.Close()
	for name, data := range map[string][]byte{"binary": binary, "one armored block": armored.Bytes()} {
		keys, skipped, err := ReadKeys(data)
		if err != nil || len(keys) != 1 || len(skipped) != 1 {
			t.Errorf("ReadKeys(%s: nameless, then named) = %d keys, %q, %v; want one key, one skipped", name, len(keys), skipped, err)
		}
	}
	if _, _, err := ReadKeys(nil); err == nil || err.Error() != ErrNoKey.Error() {
		t.Errorf("ReadKeys(nothing) = %v, want %q", err, ErrNoKey)
	}
}

func TestKeySourceRedacted(t *testing.T) {
	got := KeySource{Kind: FromLink, Link: "https://user:pw@example.org/key.asc?token=secret#x"}.String()
	if strings.Contains(got, "secret") || strings.Contains(got, "pw") || !strings.Contains(got, "https://example.org/key.asc") {
		t.Errorf("KeySource.String() = %q, want the link without its query, fragment or user", got)
	}
}

// onlyName returns key's one user ID.
func onlyName(t *testing.T, key *openpgp.Entity) string {
	t.Helper()
	if len(key.Identities) != 1 {
		t.Fatalf("onlyName: %d user IDs", len(key.Identities))
	}
	for name := range key.Identities {
		return name
	}
	return ""
}

// rewritten returns sig, a v4 signature, written out, changed by edit
// (given its body and where the unsigned area's length starts), and read
// back.
func rewritten(t *testing.T, sig *packet.Signature, edit func(body []byte, unsignedAt int) []byte) *packet.Signature {
	t.Helper()
	var buf bytes.Buffer
	if err := sig.Serialize(&buf); err != nil {
		t.Fatal(err)
	}
	body, ok := packetBody(buf.Bytes())
	if !ok || sig.Version != 4 {
		t.Fatal("rewritten: a v4 signature written by go-crypto expected")
	}
	nb := edit(slices.Clone(body), 6+(int(body[4])<<8|int(body[5])))
	p, err := packet.Read(bytes.NewReader(slices.Concat([]byte{0xc2, 0xff, byte(len(nb) >> 24), byte(len(nb) >> 16), byte(len(nb) >> 8), byte(len(nb))}, nb)))
	if err != nil {
		t.Fatalf("rewritten: %v", err)
	}
	return p.(*packet.Signature)
}

// firstNumber returns where sig's body (rewritten's) holds the signature's
// first number, its bit count first.
func firstNumber(body []byte, unsignedAt int) int {
	return unsignedAt + 2 + (int(body[unsignedAt])<<8 | int(body[unsignedAt+1])) + 2
}

// hashTagVariant returns sig with its hash tag set to tag: go-crypto
// checks no v4 signature's hash tag, so anyone can make the copy.
func hashTagVariant(t *testing.T, sig *packet.Signature, tag uint16) *packet.Signature {
	return rewritten(t, sig, func(body []byte, at int) []byte {
		i := firstNumber(body, at) - 2
		body[i], body[i+1] = byte(tag>>8), byte(tag)
		return body
	})
}

// bitCountVariant returns sig with its first number's bit count set to
// bits: go-crypto reads the same number.
func bitCountVariant(t *testing.T, sig *packet.Signature, bits int) *packet.Signature {
	return rewritten(t, sig, func(body []byte, at int) []byte {
		i := firstNumber(body, at)
		body[i], body[i+1] = byte(bits>>8), byte(bits)
		return body
	})
}

// zeroPadded returns sig with its first number written with pad leading
// zero bytes: the same number, so the same valid signature.
func zeroPadded(t *testing.T, sig *packet.Signature, pad int) *packet.Signature {
	return rewritten(t, sig, func(body []byte, at int) []byte {
		i := firstNumber(body, at)
		n := (int(body[i])<<8 | int(body[i+1]) + 7) / 8
		bits := (n + pad) * 8
		return slices.Concat(body[:i], []byte{byte(bits >> 8), byte(bits)}, make([]byte, pad), body[i+2:])
	})
}

// TestMergeSameSignedPart checks copies of one revocation that differ only
// where nobody signs: the hash tag, a number's bit count, leading zeros.
// Each is the one signature.
func TestMergeSameSignedPart(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	ecdsa, err := openpgp.NewEntity("App", "", "release@example.invalid", &packet.Config{
		Time: func() time.Time { return t0 }, Algorithm: packet.PubKeyAlgoECDSA, Curve: packet.CurveNistP256, DefaultHash: crypto.SHA256})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		key     *openpgp.Entity
		variant func(*packet.Signature, int) *packet.Signature
	}{
		{"the hash tag", key, func(s *packet.Signature, i int) *packet.Signature { return hashTagVariant(t, s, uint16(0x1000+i)) }},
		{"a number's bit count", key, func(s *packet.Signature, i int) *packet.Signature {
			var buf bytes.Buffer
			_ = s.Serialize(&buf)
			body, _ := packetBody(buf.Bytes())
			at := 6 + (int(body[4])<<8 | int(body[5]))
			i0 := firstNumber(body, at)
			bits := int(body[i0])<<8 | int(body[i0+1])
			return bitCountVariant(t, s, (bits+7)/8*8-7+i)
		}},
		{"an ECDSA number's leading zeros", ecdsa, func(s *packet.Signature, i int) *packet.Signature { return zeroPadded(t, s, 1+i) }},
	}
	for _, tt := range tests {
		stored := roundTrip(t, tt.key)
		if err := tt.key.Revoke(packet.KeySuperseded, "", &packet.Config{Time: func() time.Time { return t0.Add(time.Hour) }}); err != nil {
			t.Fatal(err)
		}
		rev := tt.key.Revocations[0].Packet
		fresh := roundTrip(t, tt.key)
		fresh.Revocations = nil
		for i := range 3 {
			fresh.Revocations = append(fresh.Revocations, packet.NewVerifiableSig(tt.variant(rev, i)))
		}
		if _, rejected, err := Merge(stored, fresh); err != nil || len(stored.Revocations) != 1 {
			t.Errorf("Merge(3 copies of one revocation differing in %s) = %d revocations, %v, %v; want one", tt.name, len(stored.Revocations), rejected, err)
		}
		tt.key.Revocations = nil
	}
}

// sigSize is s's size written out.
func sigSize(t *testing.T, s *packet.Signature) int {
	t.Helper()
	var buf bytes.Buffer
	if err := s.Serialize(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Len()
}

// fillKey merges into stored signatures from sign (the i-th, of about
// size bytes) until stored is exactly maxKeySize, or Merge adds nothing.
func fillKey(t *testing.T, stored *openpgp.Entity, sign func(i, size int) *packet.Signature) {
	t.Helper()
	const chunk, smallest = 4000, 400
	for i := 0; ; i++ {
		left := maxKeySize - keySize(stored)
		if left == 0 {
			return
		}
		target := left
		if left > chunk {
			target = min(chunk, left-smallest)
		}
		var s *packet.Signature
		for p := target; ; {
			s = sign(i, p)
			n := sigSize(t, s)
			if n == target {
				break
			}
			if p += target - n; p < 0 {
				t.Fatalf("fillKey: no signature of %d bytes", target)
			}
		}
		fresh := &openpgp.Entity{PrimaryKey: stored.PrimaryKey, DirectSignatures: []*packet.VerifiableSignature{packet.NewVerifiableSig(s)}}
		changed, rejected, err := Merge(stored, fresh)
		if err != nil || len(rejected) > 0 {
			t.Fatalf("fillKey: Merge = %q, %v", rejected, err)
		}
		if !changed {
			return
		}
	}
}

// TestMergeFullKeyTakesRevocation checks that a stored key filled to
// maxKeySize still takes the project's revocation: filled by copies of a
// signature that anyone can make (from a release's key file), or by real
// signatures whoever stole the key made.
func TestMergeFullKeyTakesRevocation(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	sign := func(key *openpgp.Entity, i int, notes []*packet.Notation) *packet.Signature {
		pk := key.PrimaryKey
		s := &packet.Signature{Version: 4, SigType: packet.SigTypeDirectSignature, PubKeyAlgo: pk.PubKeyAlgo, Hash: crypto.SHA256,
			CreationTime: t0.Add(time.Duration(i+1) * time.Minute), IssuerKeyId: &pk.KeyId, Notations: notes}
		if err := s.SignDirectKeyBinding(pk, key.PrivateKey, verifytest.Config(s.CreationTime, false)); err != nil {
			t.Fatal(err)
		}
		return s
	}
	fills := []struct {
		name string
		sign func(key *openpgp.Entity) func(i, size int) *packet.Signature
	}{
		{"padded copies anyone can make", func(key *openpgp.Entity) func(i, size int) *packet.Signature {
			real := sign(key, 0, nil)
			base := sigSize(t, real)
			return func(i, size int) *packet.Signature {
				return padded(t, hashTagVariant(t, real, uint16(i)), max(size-base-6, 0), byte(i))
			}
		}},
		{"the thief's signed notes", func(key *openpgp.Entity) func(i, size int) *packet.Signature {
			return func(i, size int) *packet.Signature {
				return sign(key, i, []*packet.Notation{{Name: "x@example.invalid", Value: make([]byte, max(size-200, 0))}})
			}
		}},
	}
	for _, f := range fills {
		key := verifytest.NewKey(t, "App", false, t0)
		stored := roundTrip(t, key)
		fillKey(t, stored, f.sign(key))
		if err := key.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(48*time.Hour), false)); err != nil {
			t.Fatal(err)
		}
		if _, rejected, err := Merge(stored, roundTrip(t, key)); err != nil || len(Revocations(stored)) != 1 {
			t.Errorf("Merge(the project's revocation, after %s, at %d bytes) = %d revocations, %q, %v; want it kept", f.name, keySize(stored), len(Revocations(stored)), rejected, err)
		}
	}
}

// TestKeyThatSignedLimits checks that the key pinned at first use gets
// Merge's limits: other people's certifications and padded copies are left
// out, so it stays small and can take a later revocation; what was refused
// is noted.
func TestKeyThatSignedLimits(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	other := verifytest.NewKey(t, "Other", false, t0)
	name := onlyName(t, key)
	big := roundTrip(t, key)
	id := big.Identities[name]
	cert := id.SelfCertifications[0].Packet
	for i := range 20 {
		id.SelfCertifications = append(id.SelfCertifications, packet.NewVerifiableSig(padded(t, cert, 60<<10, byte(i))))
	}
	if err := id.SignIdentity(other, verifytest.Config(t0, false)); err != nil {
		t.Fatal(err)
	}
	for range 2000 {
		id.OtherCertifications = append(id.OtherCertifications, id.OtherCertifications[0])
	}
	direct := &packet.Signature{Version: 4, SigType: packet.SigTypeDirectSignature, PubKeyAlgo: key.PrimaryKey.PubKeyAlgo, Hash: crypto.SHA256, CreationTime: t0.Add(time.Minute)}
	if err := direct.SignDirectKeyBinding(key.PrimaryKey, key.PrivateKey, verifytest.Config(direct.CreationTime, false)); err != nil {
		t.Fatal(err)
	}
	big.DirectSignatures = append(big.DirectSignatures, packet.NewVerifiableSig(padded(t, direct, 60<<10, 1)))
	file, err := SerializeKey(big)
	if err != nil {
		t.Fatal(err)
	}
	keys, _, err := ReadKeys(file)
	if err != nil {
		t.Fatal(err)
	}
	trusted, notes, err := KeyThatSigned(keys, []Signature{{Result: SigGood, Primary: key.PrimaryKey.Fingerprint, Issuer: key.PrimaryKey.Fingerprint, Created: t0.Add(time.Hour)}})
	if err != nil || trusted == nil {
		t.Fatalf("KeyThatSigned = %v, %v", trusted, err)
	}
	if n := keySize(trusted); n > 8<<10 || len(trusted.Identities[name].OtherCertifications) != 0 {
		t.Errorf("KeyThatSigned(a key padded to %d bytes) = %d bytes, %d other certifications; want the bare key", len(file), n, len(trusted.Identities[name].OtherCertifications))
	}
	if len(notes) != 1 || !strings.Contains(notes[0], refusal(key.PrimaryKey.Fingerprint, "a direct-key signature")) {
		t.Errorf("KeyThatSigned(a key with a padded direct-key signature) notes = %q; want it rejected", notes)
	}
	if _, err := LoadTrusted(Fingerprint(key.PrimaryKey.Fingerprint), mustSerialize(t, trusted)); err != nil {
		t.Errorf("LoadTrusted(the key KeyThatSigned returned) = %v", err)
	}
	if err := key.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(48*time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	if _, rejected, err := Merge(trusted, roundTrip(t, key)); err != nil || len(Revocations(trusted)) != 1 {
		t.Errorf("Merge(the project's revocation into the pinned key) = %d revocations, %q, %v; want it kept", len(Revocations(trusted)), rejected, err)
	}
}

func mustSerialize(t *testing.T, key *openpgp.Entity) []byte {
	t.Helper()
	data, err := SerializeKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestReadKeysUnsupported checks that a key go-crypto can't read and skips
// without a word (a v3 key, as old KEYS files hold) is noted as skipped.
func TestReadKeysUnsupported(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	good, err := SerializeKey(verifytest.NewKey(t, "App", false, t0))
	if err != nil {
		t.Fatal(err)
	}
	// A v3 RSA public key packet: version 3, its date, days valid,
	// algorithm 1, n and e; then its user ID.
	body := []byte{3, 0x5a, 0, 0, 0, 0, 0, 1, 0, 16, 0xc0, 0x01, 0, 2, 3}
	uid := []byte("Old <old@example.invalid>")
	v3 := slices.Concat([]byte{0xc6, byte(len(body))}, body, []byte{0xcd, byte(len(uid))}, uid)
	keys, skipped, err := ReadKeys(slices.Concat(v3, good))
	if err != nil || len(keys) != 1 || len(skipped) != 1 {
		t.Errorf("ReadKeys(a v3 key, then a readable one) = %d keys, %q, %v; want one key, one skipped", len(keys), skipped, err)
	}
}

// TestReadKeysTime checks that reading a key file takes time in step with
// its size: 1 MiB of one key repeated, and a key whose signing subkey is
// repeated next to another key's subkey revocations.
func TestReadKeysTime(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	other := verifytest.NewKey(t, "Other", false, t0)
	osub := verifytest.SigningSubkey(t, other)
	if err := osub.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	one := mustSerialize(t, key)
	var subs bytes.Buffer
	if err := key.PrimaryKey.Serialize(&subs); err != nil {
		t.Fatal(err)
	}
	for _, id := range key.Identities {
		_ = id.UserId.Serialize(&subs)
		_ = id.SelfCertifications[0].Packet.Serialize(&subs)
	}
	sub := verifytest.SigningSubkey(t, key)
	var pair, rev bytes.Buffer
	_ = sub.PublicKey.Serialize(&pair)
	_ = sub.Bindings[0].Packet.Serialize(&pair)
	_ = osub.Revocations[0].Packet.Serialize(&rev)
	subs.Write(bytes.Repeat(pair.Bytes(), 1000))
	subs.Write(bytes.Repeat(rev.Bytes(), 1000))
	files := map[string][]byte{
		"1 MiB of one key":                        bytes.Repeat(one, (1<<20)/len(one)),
		"1,000 subkeys, 1,000 subkey revocations": subs.Bytes(),
	}
	for name, file := range files {
		start := time.Now()
		if _, _, err := ReadKeys(file); err != nil {
			t.Fatal(err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("ReadKeys(%s, %d bytes) took %v, want well under 5s", name, len(file), took)
		}
	}
}

// TestRefreshSubkeyRevocationFromEarlierSource checks a subkey revocation
// published on its own by one source, for a subkey another source adds
// later in the refresh: the subkey is added revoked.
func TestRefreshSubkeyRevocationFromEarlierSource(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	stored := roundTrip(t, key)
	if err := key.AddSigningSubkey(verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	s := &key.Subkeys[len(key.Subkeys)-1]
	withS := mustSerialize(t, key)
	if err := s.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(2*time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	var rev bytes.Buffer
	if err := s.Revocations[0].Packet.Serialize(&rev); err != nil {
		t.Fatal(err)
	}
	f, base := keyServer(t, map[string][]byte{"/revocation.asc": rev.Bytes()})
	sources := []KeySource{{Kind: FromLink, Link: base + "/revocation.asc"}}
	r, err := Refresh(t.Context(), f, stored, sources, map[string][]byte{"KEYS": withS}, FromLink)
	revoked := slices.ContainsFunc(Revocations(stored), func(x Revocation) bool { return bytes.Equal(x.Key, s.PublicKey.Fingerprint) })
	if err != nil || !revoked {
		t.Errorf("Refresh(link: the subkey's revocation alone; KEYS: the key with the subkey) = %+v, %v; want the subkey revoked", r, err)
	}
}

// rsaKey returns an RSA key with a signing subkey.
func rsaKey(t *testing.T, t0 time.Time) *openpgp.Entity {
	t.Helper()
	cfg := &packet.Config{Time: func() time.Time { return t0 }, Algorithm: packet.PubKeyAlgoRSA, RSABits: 2048, DefaultHash: crypto.SHA256}
	e, err := openpgp.NewEntity("App", "", "release@example.invalid", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.AddSigningSubkey(cfg); err != nil {
		t.Fatal(err)
	}
	return e
}

// fiveOctetRevocation returns a valid key revocation (compromised) by key
// whose signed area writes a subpacket length in five octets, as RFC 9580
// (5.2.3.7) allows.
func fiveOctetRevocation(t *testing.T, key *openpgp.Entity, at time.Time) []byte {
	t.Helper()
	pk := key.PrimaryKey
	var ts [4]byte
	binary.BigEndian.PutUint32(ts[:], uint32(at.Unix()))
	hashed := slices.Concat([]byte{0xff, 0, 0, 0, 5, 2}, ts[:], []byte{2, 29, 2})
	prefix := slices.Concat([]byte{4, 0x20, 1, 8, 0, byte(len(hashed))}, hashed)
	h := sha256.New()
	if err := pk.SerializeForHash(h); err != nil {
		t.Fatal(err)
	}
	h.Write(prefix)
	var trailer [6]byte
	trailer[0], trailer[1] = 4, 0xff
	binary.BigEndian.PutUint32(trailer[2:], uint32(len(prefix)))
	h.Write(trailer[:])
	digest := h.Sum(nil)
	sig, err := rsa.SignPKCS1v15(rand.Reader, key.PrivateKey.PrivateKey.(*rsa.PrivateKey), crypto.SHA256, digest)
	if err != nil {
		t.Fatal(err)
	}
	n := new(big.Int).SetBytes(sig)
	var kid [8]byte
	binary.BigEndian.PutUint64(kid[:], pk.KeyId)
	body := slices.Concat(prefix, []byte{0, 10, 9, 16}, kid[:], digest[:2], []byte{byte(n.BitLen() >> 8), byte(n.BitLen())}, n.Bytes())
	return slices.Concat(newHeader(0xc2, len(body)), body)
}

// TestFiveOctetLengths checks signatures whose signed area writes a length
// in five octets, which go-crypto reads but doesn't write back readably:
// such a revocation is merged, and a key carrying another key's such
// certification is still copied, stored and checked against.
func TestFiveOctetLengths(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := rsaKey(t, t0)
	raw := fiveOctetRevocation(t, key, t0.Add(time.Hour))
	stored := roundTrip(t, key)
	r, err := Refresh(t.Context(), nil, stored, nil, map[string][]byte{"KEYS": slices.Concat(mustSerialize(t, key), raw)}, FromRelease)
	if err != nil || len(Revocations(stored)) != 1 {
		t.Errorf("Refresh(KEYS: the key, then its revocation with a five-octet length) = %+v, %v, %d revocations; want it merged", r, err, len(Revocations(stored)))
	}
	if _, err := LoadTrusted(Fingerprint(key.PrimaryKey.Fingerprint), mustSerialize(t, stored)); err != nil {
		t.Errorf("LoadTrusted(the key with that revocation) = %v", err)
	}

	ed := verifytest.NewKey(t, "Ed", false, t0)
	data := []byte("app 1.0")
	sig := verifytest.Sign(t, ed, data, verifytest.SignOptions{At: t0.Add(time.Hour)})
	var ts [4]byte
	binary.BigEndian.PutUint32(ts[:], uint32(t0.Unix()))
	hashed := slices.Concat([]byte{0xff, 0, 0, 0, 5, 2}, ts[:])
	cbody := slices.Concat([]byte{4, 0x10, 1, 8, 0, byte(len(hashed))}, hashed,
		[]byte{0, 10, 9, 16, 1, 2, 3, 4, 5, 6, 7, 8}, []byte{0xab, 0xcd}, []byte{0, 8, 0xff})
	var buf bytes.Buffer
	_ = ed.PrimaryKey.Serialize(&buf)
	for _, id := range ed.Identities {
		_ = id.UserId.Serialize(&buf)
		for _, s := range id.SelfCertifications {
			_ = s.Packet.Serialize(&buf)
		}
		buf.Write(slices.Concat(newHeader(0xc2, len(cbody)), cbody))
	}
	for _, sk := range ed.Subkeys {
		_ = sk.Serialize(&buf, false)
	}
	keys, _, err := ReadKeys(buf.Bytes())
	if err != nil || len(keys) != 1 {
		t.Fatalf("ReadKeys = %d keys, %v", len(keys), err)
	}
	sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(data), sig, t0.Add(2*time.Hour))
	if err != nil || len(sigs) != 1 || sigs[0].Result != SigGood {
		t.Errorf("CheckDetached(a good signature; the key carries a certification with a five-octet length) = %v, %v; want one good signature", sigs, err)
	}
}

// unparsable returns a signature packet go-crypto can't parse: its issuer
// fingerprint subpacket says version 5 with 20 bytes.
func unparsable(t *testing.T, key *openpgp.Entity) []byte {
	t.Helper()
	p := verifytest.SignRaw(t, verifytest.SigningSubkey(t, key).PrivateKey, []byte("x"), verifytest.RawOptions{At: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
	body, ok := packetBody(p)
	if !ok {
		t.Fatal("unparsable: a new-format packet expected")
	}
	hashed := body[6 : 6+(int(body[4])<<8|int(body[5]))]
	for i := 0; i < len(hashed); i += 1 + int(hashed[i]) {
		if hashed[i+1]&0x7f == 33 {
			hashed[i+2] = 5
		}
	}
	return p
}

// TestReadPastUnparsablePacket checks that a packet go-crypto can't parse
// hides neither a key after it nor a revocation after it.
func TestReadPastUnparsablePacket(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	other := verifytest.NewKey(t, "Other", false, t0)
	plain := mustSerialize(t, key)
	broken := unparsable(t, other)
	if keys, skipped, err := ReadKeys(slices.Concat(broken, plain)); err != nil || len(keys) != 1 {
		t.Errorf("ReadKeys(an unparsable packet, then a key) = %d keys, %q, %v; want the key", len(keys), skipped, err)
	}
	stored := roundTrip(t, key)
	if err := key.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	var rev bytes.Buffer
	if err := key.Revocations[0].Packet.Serialize(&rev); err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{
		"before the revoked key":             slices.Concat(broken, mustSerialize(t, key)),
		"between the key and its revocation": slices.Concat(plain, broken, rev.Bytes()),
	}
	for name, file := range files {
		k := roundTrip(t, stored)
		r, err := Refresh(t.Context(), nil, k, nil, map[string][]byte{"KEYS": file}, FromRelease)
		if err != nil || len(Revocations(k)) != 1 {
			t.Errorf("Refresh(KEYS: an unparsable packet %s) = %+v, %v, %d revocations; want the revocation merged", name, r, err, len(Revocations(k)))
		}
	}
}

// TestKeyThatSignedRefusedSubkey checks that a key whose signing subkey's
// binding Merge refuses (over maxUnsigned) isn't pinned: it no longer makes
// the signature it would be trusted from.
func TestKeyThatSignedRefusedSubkey(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	sub := verifytest.SigningSubkey(t, key)
	sub.Bindings[0] = packet.NewVerifiableSig(padded(t, sub.Bindings[0].Packet, 8<<10, 1))
	keys, _, err := ReadKeys(mustSerialize(t, key))
	if err != nil {
		t.Fatal(err)
	}
	k, notes, err := KeyThatSigned(keys, []Signature{{Result: SigGood, Primary: key.PrimaryKey.Fingerprint, Issuer: sub.PublicKey.Fingerprint}})
	if err == nil || k != nil {
		t.Errorf("KeyThatSigned(a key whose signing subkey's binding is refused) = %v, %q, %v; want an error", k, notes, err)
	}
}

// TestSubkeyRevocationsSameSecond checks two subkeys revoked in the same
// second with the same reason, as gpg does when it revokes several in one
// go, published apart from the key: a subkey revocation's signed area
// doesn't name its subkey, so the two cover the same signed area, and
// both must be kept.
func TestSubkeyRevocationsSameSecond(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, v6 := range []bool{false, true} {
		key := verifytest.NewKey(t, "App", v6, t0) // an encryption and a signing subkey
		plain := mustSerialize(t, key)
		stored := roundTrip(t, key)
		cfg := verifytest.Config(t0.Add(time.Hour), v6)
		off := false
		cfg.NonDeterministicSignaturesViaNotation = &off
		var revs bytes.Buffer
		for i := range key.Subkeys {
			if err := key.Subkeys[i].Revoke(packet.KeyCompromised, "", cfg); err != nil {
				t.Fatal(err)
			}
			if err := key.Subkeys[i].Revocations[0].Packet.Serialize(&revs); err != nil {
				t.Fatal(err)
			}
		}
		revoked := func(rs []Revocation) int {
			n := 0
			for _, sk := range key.Subkeys {
				if slices.ContainsFunc(rs, func(r Revocation) bool { return bytes.Equal(r.Key, sk.PublicKey.Fingerprint) }) {
					n++
				}
			}
			return n
		}
		r, err := Refresh(t.Context(), nil, stored, nil, map[string][]byte{"KEYS": revs.Bytes()}, FromRelease)
		if got := revoked(Revocations(stored)); err != nil || got != 2 {
			t.Errorf("v6 %v: Refresh(KEYS: two subkey revocations made in the same second) = %+v, %v; %d subkeys revoked, want 2", v6, r, err, got)
		}
		keys, _, err := ReadKeys(slices.Concat(revs.Bytes(), plain))
		if err != nil {
			t.Fatal(err)
		}
		if got := revoked(Revocations(keys[0])); got != 2 {
			t.Errorf("v6 %v: ReadKeys(two subkey revocations made in the same second, then the key): %d subkeys revoked, want 2", v6, got)
		}
	}
}

// armoredKey returns b in an armored public key block of its own.
func armoredKey(t *testing.T, b []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, "PGP PUBLIC KEY BLOCK", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(b); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	buf.WriteString("\n")
	return buf.Bytes()
}

// TestReadKeysRevocationsInEveryCopy checks a file holding an old copy of
// a key without its signing subkey S, a newer copy with S, and a
// revocation published apart: every copy gets it, so whichever copy
// go-crypto picks to check a signature by S judges it the same, and each
// copy keeps S's own bindings.
func TestReadKeysRevocationsInEveryCopy(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	data := []byte("app 1.0")
	// newKey returns the copy without S, and key with S.
	newKey := func(t *testing.T) (old []byte, key *openpgp.Entity) {
		key, err := openpgp.NewEntity("App", "", "release@example.invalid", verifytest.Config(t0, false))
		if err != nil {
			t.Fatal(err)
		}
		key.Subkeys = nil
		old = mustSerialize(t, key)
		if err := key.AddSigningSubkey(verifytest.Config(t0.Add(time.Minute), false)); err != nil {
			t.Fatal(err)
		}
		return old, key
	}
	files := func(t *testing.T, old, withS, rev []byte) map[string][]byte {
		return map[string][]byte{
			"one copy":   slices.Concat(armoredKey(t, withS), armoredKey(t, rev)),
			"two copies": slices.Concat(armoredKey(t, old), armoredKey(t, withS), armoredKey(t, rev)),
		}
	}
	serialize := func(t *testing.T, s *packet.Signature) []byte {
		var b bytes.Buffer
		if err := s.Serialize(&b); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}

	t.Run("key revoked", func(t *testing.T) {
		old, key := newKey(t)
		sig := verifytest.Sign(t, key, data, verifytest.SignOptions{At: t0.Add(30 * time.Minute)})
		withS := mustSerialize(t, key)
		if err := key.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
			t.Fatal(err)
		}
		for name, file := range files(t, old, withS, serialize(t, key.Revocations[0].Packet)) {
			keys, _, err := ReadKeys(file)
			if err != nil {
				t.Fatal(err)
			}
			sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(data), sig, t0.Add(2*time.Hour))
			if err != nil || len(sigs) != 1 || sigs[0].Result == SigGood {
				t.Errorf("%s: CheckDetached(a signature by S; the key revoked as compromised, the revocation apart) = %+v, %v; want one signature, not good", name, sigs, err)
			}
		}
	})

	t.Run("subkey revoked, first binding refused", func(t *testing.T) {
		old, key := newKey(t)
		s := &key.Subkeys[0]
		orig := s.Bindings[0].Packet
		s.Bindings = []*packet.VerifiableSignature{packet.NewVerifiableSig(padded(t, orig, 8<<10, 1)), packet.NewVerifiableSig(orig)}
		withS := mustSerialize(t, key)
		if err := s.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
			t.Fatal(err)
		}
		for name, file := range files(t, old, withS, serialize(t, s.Revocations[0].Packet)) {
			keys, _, err := ReadKeys(file)
			if err != nil {
				t.Fatal(err)
			}
			for i, k := range keys {
				for _, sk := range k.Subkeys {
					if bytes.Equal(sk.PublicKey.Fingerprint, s.PublicKey.Fingerprint) && len(sk.Revocations) != 1 {
						t.Errorf("%s: ReadKeys(S's first binding padded; S's revocation apart): copy %d has S with %d revocations, want 1", name, i, len(sk.Revocations))
					}
				}
			}
			pinned, notes, err := KeyThatSigned(keys, []Signature{{Result: SigGood, Primary: key.PrimaryKey.Fingerprint, Issuer: s.PublicKey.Fingerprint, Created: t0.Add(30 * time.Minute)}})
			if err == nil && len(Revocations(pinned)) != 1 {
				t.Errorf("%s: KeyThatSigned(S's first binding padded; S's revocation apart) = a key with %d revocations, %q; want S revoked, or the key refused", name, len(Revocations(pinned)), notes)
			}
		}
	})

	t.Run("subkey superseded, an older short binding", func(t *testing.T) {
		old, key := newKey(t)
		s := &key.Subkeys[0]
		verifytest.ExtendSubkey(t, key, s, t0.Add(time.Hour), 24*time.Hour)
		verifytest.ExtendSubkey(t, key, s, t0.Add(2*time.Hour), 365*24*time.Hour)
		s.Bindings = s.Bindings[1:] // the original binding has no expiry
		sig := verifytest.Sign(t, key, data, verifytest.SignOptions{At: t0.Add(10 * 24 * time.Hour)})
		withS := mustSerialize(t, key)
		if err := s.Revoke(packet.KeySuperseded, "", verifytest.Config(t0.Add(30*24*time.Hour), false)); err != nil {
			t.Fatal(err)
		}
		for name, file := range files(t, old, withS, serialize(t, s.Revocations[0].Packet)) {
			keys, _, err := ReadKeys(file)
			if err != nil {
				t.Fatal(err)
			}
			sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(data), sig, t0.Add(31*24*time.Hour))
			if err != nil || len(sigs) != 1 || sigs[0].Result != SigGood {
				t.Errorf("%s: CheckDetached(a signature by S on day 10; S superseded on day 30, the revocation apart) = %+v, %v; want good", name, sigs, err)
			}
		}
	})
}

// TestReadKeysRevocationLimits checks key files built to make matching
// revocations published apart slow: a key with many subkeys followed by
// many revocations of another subkey (each is checked against every
// subkey), and many keys followed by many revocations by another key.
// Each is read quickly, with what was left out noted.
func TestReadKeysRevocationLimits(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	key := verifytest.NewKey(t, "App", false, t0)
	c := verifytest.Config(t0, false)
	if err := key.AddSigningSubkey(c); err != nil {
		t.Fatal(err)
	}
	x := &key.Subkeys[len(key.Subkeys)-1]
	var revs bytes.Buffer
	for i := range 1500 {
		x.Revocations = nil // go-crypto won't revoke a revoked subkey again
		if err := x.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Duration(i+1)*time.Second), false)); err != nil {
			t.Fatal(err)
		}
		if err := x.Revocations[0].Packet.Serialize(&revs); err != nil {
			t.Fatal(err)
		}
	}
	key.Subkeys = key.Subkeys[:len(key.Subkeys)-1]
	for range 600 {
		if err := key.AddSigningSubkey(c); err != nil {
			t.Fatal(err)
		}
	}
	subkeys := slices.Concat(mustSerialize(t, key), revs.Bytes())

	other := verifytest.NewKey(t, "Other", false, t0)
	if err := other.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	var rev bytes.Buffer
	if err := other.Revocations[0].Packet.Serialize(&rev); err != nil {
		t.Fatal(err)
	}
	var many bytes.Buffer
	for many.Len() < 512<<10 {
		e, err := openpgp.NewEntity("k", "", "", verifytest.Config(t0, false))
		if err != nil {
			t.Fatal(err)
		}
		e.Subkeys = nil
		if err := e.Serialize(&many); err != nil {
			t.Fatal(err)
		}
	}
	many.Write(bytes.Repeat(rev.Bytes(), (512<<10)/rev.Len()))

	for _, tc := range []struct {
		name string
		file []byte
		want []string
	}{
		{"601 subkeys, 1,500 revocations of another", subkeys, []string{leftOut(), tooMany()}},
		{"1 MiB: keys, then revocations by another key", many.Bytes(), nil},
	} {
		start := time.Now()
		_, skipped, err := ReadKeys(tc.file)
		took := time.Since(start)
		if err != nil {
			t.Fatal(err)
		}
		if took > 3*time.Second {
			t.Errorf("ReadKeys(%s, %d bytes) took %v, want well under 3s", tc.name, len(tc.file), took)
		}
		for _, w := range tc.want {
			if !slices.Contains(skipped, w) {
				t.Errorf("ReadKeys(%s) skipped = %q, want %q among them", tc.name, skipped, w)
			}
		}
	}
}

// TestReadKeysKeyRevocationFirst checks that a revocation of the key itself
// is found behind subkey revocations that use up maxRevocationChecks.
func TestReadKeysKeyRevocationFirst(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	c := verifytest.Config(t0, false)
	key := verifytest.NewKey(t, "App", false, t0)
	for range 100 {
		if err := key.AddSigningSubkey(c); err != nil {
			t.Fatal(err)
		}
	}
	last := len(key.Subkeys) - 1
	gone := key.Subkeys[last]
	var file bytes.Buffer
	for i := range 20 {
		gone.Revocations = nil // go-crypto won't revoke a revoked subkey again
		if err := gone.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Duration(i+1)*time.Second), false)); err != nil {
			t.Fatal(err)
		}
		if err := gone.Revocations[0].Packet.Serialize(&file); err != nil {
			t.Fatal(err)
		}
	}
	key.Subkeys = key.Subkeys[:last]
	clean := mustSerialize(t, key)
	if err := key.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	if err := key.Revocations[0].Packet.Serialize(&file); err != nil {
		t.Fatal(err)
	}
	keys, skipped, err := ReadKeys(slices.Concat(clean, file.Bytes()))
	if err != nil || len(keys) != 1 || len(keys[0].Revocations) != 1 || !slices.Contains(skipped, tooMany()) {
		t.Errorf("ReadKeys(a key, 20 revocations of a subkey it lacks, its own revocation) = %d keys, skipped %q, %v; want one key, revoked, and %q", len(keys), skipped, err, tooMany())
	}
}

func TestShortOwner(t *testing.T) {
	long := strings.Repeat("é", 1000) + " <a@example.org>"
	for _, tt := range []struct{ owner, want string }{
		{"App <a@example.org>", "App <a@example.org>"},
		{strings.Repeat("é", maxOwner), strings.Repeat("é", maxOwner)},
		{long, strings.Repeat("é", 99) + "…" + strings.Repeat("é", 84) + " <a@example.org>"},
		{"App\xff", "App\uFFFD"},
	} {
		if got := ShortOwner(tt.owner); got != tt.want || utf8.RuneCountInString(got) > maxOwner {
			t.Errorf("ShortOwner(%q) = %q, want %q", tt.owner, got, tt.want)
		}
	}
}

// TestKeyThatSignedExtensionRefused checks a signing subkey whose first
// binding expires after a day and whose extension Merge refuses (an
// unsigned area over maxUnsigned): the key KeyThatSigned would keep
// doesn't make the signature it was trusted from, so it is refused.
func TestKeyThatSignedExtensionRefused(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	sub := verifytest.SigningSubkey(t, key)
	verifytest.ExtendSubkey(t, key, sub, t0.Add(time.Minute), 24*time.Hour)
	sub.Bindings = sub.Bindings[1:]
	verifytest.ExtendSubkey(t, key, sub, t0.Add(12*time.Hour), 30*24*time.Hour)
	sub.Bindings[1] = packet.NewVerifiableSig(padded(t, sub.Bindings[1].Packet, 8<<10, 1))
	data := []byte("app 1.0")
	sig := verifytest.SignRaw(t, sub.PrivateKey, data, verifytest.RawOptions{At: t0.Add(48 * time.Hour)})
	keys, _, err := ReadKeys(mustSerialize(t, key))
	if err != nil {
		t.Fatal(err)
	}
	sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(data), sig, t0.Add(72*time.Hour))
	if err != nil || len(sigs) != 1 || sigs[0].Result != SigGood {
		t.Fatalf("CheckDetached(the file's key) = %v, %v; want one good signature", sigs, err)
	}
	if k, notes, err := KeyThatSigned(keys, sigs); err == nil {
		t.Errorf("KeyThatSigned(signing subkey: a binding expired by the signature's date, and an extension Merge refuses) = %v, %q, nil; want an error", k, notes)
	}
}

// TestEmptyMarkerPacket checks a key file with a marker packet with no
// body before a revocation: go-crypto's reader ends there, and the
// revocation after it is still read.
func TestEmptyMarkerPacket(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	plain := mustSerialize(t, key)
	stored := roundTrip(t, key)
	if err := key.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	var rev bytes.Buffer
	if err := key.Revocations[0].Packet.Serialize(&rev); err != nil {
		t.Fatal(err)
	}
	r, err := Refresh(t.Context(), nil, stored, nil, map[string][]byte{"KEYS": slices.Concat(plain, []byte{0xca, 0x00}, rev.Bytes())}, FromRelease)
	if err != nil || len(Revocations(stored)) != 1 {
		t.Errorf("Refresh(KEYS: the key, an empty marker packet, its revocation) = %+v, %v, %d revocations; want the revocation merged", r, err, len(Revocations(stored)))
	}
}
