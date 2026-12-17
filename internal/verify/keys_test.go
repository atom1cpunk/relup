package verify

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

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
	if signer, err := KeyThatSigned(keys, sigs); err != nil || good == nil || signer == nil || !bytes.Equal(signer.PrimaryKey.Fingerprint, good) {
		t.Errorf("KeyThatSigned(Brave) = %v, want the key that signed, %X", signer, good)
	}
	if signer, _ := KeyThatSigned(keys, nil); signer != nil {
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

	// Key files joined together: a byte order mark before the second
	// block is passed over, and a block with text in front of its BEGIN
	// line, which armor.Decode skips without a word, is said to be
	// skipped (round 2 of S3.3's review).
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
	if !got.Confirmed || len(got.Owners) != 1 || got.Owners[0] != "KeePassXC Release <release@keepassxc.org>" || got.Created.IsZero() {
		t.Errorf("Facts(KeePassXC, keyserver) = %+v", got)
	}
	if got := Facts(key, KeySource{Kind: FromRelease, Link: "key.asc"}, now); got.Confirmed {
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

// TestMergePadded checks copies of one signature that differ only in
// their unsigned area: one signature, added once; a copy with a large
// unsigned area is refused; and a key can't be made to grow past
// maxKeySize (review of S3.4).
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
	if changed, rejected, _ := Merge(stored, big); changed || len(rejected) != 1 || !strings.Contains(rejected[0], "unsigned") {
		t.Errorf("Merge(a revocation with 60 KB unsigned) = %v, %v; want it refused", changed, rejected)
	}

	// Many real signatures, each padded below maxUnsigned: the key stops
	// at maxKeySize.
	many := roundTrip(t, key)
	many.Revocations = nil
	for i := range maxKeySize/(maxUnsigned-200) + 10 {
		r := &packet.Signature{Version: 4, SigType: packet.SigTypeKeyRevocation, PubKeyAlgo: key.PrimaryKey.PubKeyAlgo, Hash: rev.Hash, CreationTime: t0.Add(time.Duration(i+2) * time.Minute)}
		r.IssuerKeyId = &key.PrimaryKey.KeyId
		if err := r.RevokeKey(key.PrimaryKey, key.PrivateKey, verifytest.Config(r.CreationTime, false)); err != nil {
			t.Fatal(err)
		}
		many.Revocations = append(many.Revocations, packet.NewVerifiableSig(padded(t, r, maxUnsigned-200, 2)))
	}
	if _, rejected, err := Merge(stored, many); err != nil || len(rejected) == 0 || keySize(stored) > maxKeySize {
		t.Errorf("Merge(many padded revocations) = %d rejected, %v, size %d; want the key kept under %d", len(rejected), err, keySize(stored), maxKeySize)
	}
}

// TestMergeEveryCopy checks a key file holding the same key twice, an old
// export and then a newer one: both a refresh and the first use take
// what the newer copy adds (review of S3.4).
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

	r, err := Refresh(t.Context(), nil, stored, nil, map[string][]byte{"KEYS": file})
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
	signer, err := KeyThatSigned(keys, sigs)
	if err != nil || signer == nil || len(signer.Subkeys) != len(key.Subkeys) || len(Revocations(signer)) != 1 {
		t.Errorf("KeyThatSigned(two copies) = %v, %v; want one key with the newer copy's subkey and revocation", signer, err)
	}
}

// TestRefreshOwnSource checks that a key file in the release doesn't hide
// that the key's own source failed: "key not refreshed" (review of S3.4).
func TestRefreshOwnSource(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	data, _ := SerializeKey(key)
	f, _ := keyServer(t, nil) // has nothing
	r, err := Refresh(t.Context(), f, roundTrip(t, key), []KeySource{{Kind: FromKeyServer}}, map[string][]byte{"KEYS": data})
	if err != nil || r.Refreshed {
		t.Errorf("Refresh(keyserver without the key, the key in the release) = %+v, %v; want not refreshed", r, err)
	}
	r, err = Refresh(t.Context(), f, roundTrip(t, key), nil, map[string][]byte{"KEYS": data})
	if err != nil || !r.Refreshed {
		t.Errorf("Refresh(a key from the release, the key in the release) = %+v, %v; want refreshed", r, err)
	}
}

// TestValidAtDates checks ValidAt without a date, and that a key checked
// at one date answers correctly for another: go-crypto stores a check's
// result on the signature (review of S3.4).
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

// TestFactsValidOwners checks that a revoked user ID isn't shown as an
// owner claim (review of S3.4).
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
// silently: Syncthing's nameless key with a named key in one armored
// block, or in one binary file (review of S3.4); and the message for a
// file with no key.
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
