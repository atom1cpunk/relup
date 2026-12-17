package verify

import (
	"bufio"
	"bytes"
	"context"
	"crypto"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/verify/verifytest"
)

func readSig(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "signatures", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// readKeys reads every armored key in a key file (ReadArmoredKeyRing
// reads only the first block).
func readKeys(t *testing.T, name string) openpgp.EntityList {
	t.Helper()
	r := bufio.NewReader(bytes.NewReader(readSig(t, name)))
	var keys openpgp.EntityList
	for {
		block, err := armor.Decode(r)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("reading %s: %v", name, err)
		}
		el, err := openpgp.ReadKeyRing(block.Body)
		if err != nil {
			continue // a key go-crypto can't read
		}
		keys = append(keys, el...)
	}
	if len(keys) == 0 {
		t.Fatalf("no key in %s", name)
	}
	return keys
}

// summary is what tests compare of a Signature.
type summary struct {
	Result  SigResult
	Primary string
	Text    bool
}

func summarize(sigs []Signature) []summary {
	var out []summary
	for _, s := range sigs {
		out = append(out, summary{s.Result, strings.ToUpper(hex.EncodeToString(s.Primary)), s.Text})
	}
	return out
}

// now is the clock the tests check at: after every fixture was made.
var now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

// TestCheckDetachedKeePassXC checks a real binary signature made by
// KeePassXC's signing subkey: good with its key, bad after one changed
// byte, and from no key without one, naming the subkey that made it.
func TestCheckDetachedKeePassXC(t *testing.T) {
	const keepassxc = "BF5A669F2272CF4324C1FDA8CFB4C2166397D0D2"
	keys := readKeys(t, "keepassxc-key.asc")
	file := readSig(t, "KeePassXC-2.8.0-1-x86_64.AppImage.zsync")
	sig := readSig(t, "KeePassXC-2.8.0-1-x86_64.AppImage.zsync.sig")

	sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(file), sig, now)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]summary{{SigGood, keepassxc, false}}, summarize(sigs)); diff != "" {
		t.Errorf("CheckDetached(KeePassXC) mismatch (-want +got):\n%s", diff)
	}
	if s := sigs[0]; s.Created.IsZero() || s.Created.After(now) || len(s.Issuer) == 0 {
		t.Errorf("the signature's date %v and issuer %X", s.Created, s.Issuer)
	}
	issuer := sigs[0].Issuer

	changed := bytes.Clone(file)
	changed[100] ^= 1
	sigs, err = CheckDetached(t.Context(), keys, bytes.NewReader(changed), sig, now)
	if err != nil || len(sigs) != 1 || sigs[0].Result != SigBad {
		t.Errorf("CheckDetached(a changed file) = %+v, %v; want one bad signature", sigs, err)
	}

	sigs, err = CheckDetached(t.Context(), nil, bytes.NewReader(file), sig, now)
	if err != nil || len(sigs) != 1 || sigs[0].Result != SigNoKey || !bytes.Equal(sigs[0].Issuer, issuer) {
		t.Errorf("CheckDetached(no keys) = %+v, %v; want one signature from no key, naming %X", sigs, err, issuer)
	}
}

// TestCheckDetachedBrave checks a real armored signature over a checksum
// list: good by the key that made it, from no key by another of Brave's.
func TestCheckDetachedBrave(t *testing.T) {
	list := readSig(t, "brave-browser-beta-1.102.69-1.x86_64.rpm.sha256")
	sig := readSig(t, "brave-browser-beta-1.102.69-1.x86_64.rpm.sha256.asc")
	results := map[SigResult]int{}
	for _, k := range []string{"brave-github-checksums-pre-release.asc", "brave-github-checksums-release.asc"} {
		sigs, err := CheckDetached(t.Context(), readKeys(t, k), bytes.NewReader(list), sig, now)
		if err != nil || len(sigs) != 1 {
			t.Fatalf("CheckDetached(Brave, %s) = %+v, %v", k, sigs, err)
		}
		results[sigs[0].Result]++
	}
	if results[SigGood] != 1 || results[SigNoKey] != 1 {
		t.Errorf("Brave's list by its two keys: %v, want one good, one from no key", results)
	}
}

// TestCheckClearsignedSyncthing checks a real clearsigned list (two v4
// signatures, one by the current key): only the signed text comes back,
// lines added around it are dropped, a line changed inside fails, and the
// "Hash:" header must name the signature's hash.
func TestCheckClearsignedSyncthing(t *testing.T) {
	keys := readKeys(t, "syncthing-release-key.asc")
	raw := readSig(t, "syncthing-v2.2.0-sha256sum.txt.asc")
	const line = "syncthing-linux-amd64-v2.2.0.tar.gz"

	text, sigs, err := CheckClearsigned(t.Context(), keys, raw, now)
	if err != nil {
		t.Fatal(err)
	}
	if got := countResults(sigs); got[SigGood] != 1 || got[SigBad] != 0 {
		t.Errorf("CheckClearsigned(Syncthing) results %v, want one good, none bad", got)
	}
	entries, err := ParseChecksums(text)
	if err != nil || !hasEntry(entries, line) {
		t.Errorf("the signed text's checksums: %d entries, %v; want %s among them", len(entries), err, line)
	}

	evil := []byte(strings.Repeat("0", 64) + "  evil-before\n")
	added := append(append(bytes.Clone(evil), raw...), []byte(strings.Repeat("1", 64)+"  evil-after\n")...)
	text, sigs, err = CheckClearsigned(t.Context(), keys, added, now)
	if err != nil || countResults(sigs)[SigGood] != 1 || bytes.Contains(text, []byte("evil")) {
		t.Errorf("CheckClearsigned(lines around it) = %d good, %v; added lines in the text: %v", countResults(sigs)[SigGood], err, bytes.Contains(text, []byte("evil")))
	}

	changed := bytes.Replace(raw, []byte(line), []byte("syncthing-linux-amd64-v2.2.1.tar.gz"), 1)
	_, sigs, err = CheckClearsigned(t.Context(), keys, changed, now)
	if got := countResults(sigs); err != nil || got[SigGood] != 0 || got[SigBad] != 1 {
		t.Errorf("CheckClearsigned(a line changed) results %v, %v; want the good one bad", got, err)
	}

	wrongHeader := bytes.Replace(raw, []byte("Hash: SHA256"), []byte("Hash: SHA512"), 1)
	_, sigs, err = CheckClearsigned(t.Context(), keys, wrongHeader, now)
	if got := countResults(sigs); err != nil || got[SigGood] != 0 || got[SigUnusable] != len(sigs) {
		t.Errorf("CheckClearsigned(Hash: SHA512) results %v, %v; want all unusable", got, err)
	}

	if _, _, err := CheckClearsigned(t.Context(), keys, readSig(t, "brave-browser-beta-1.102.69-1.x86_64.rpm.sha256"), now); !errors.Is(err, ErrNotClearsigned) {
		t.Errorf("CheckClearsigned(a plain list) = %v, want ErrNotClearsigned", err)
	}
}

func countResults(sigs []Signature) map[SigResult]int {
	n := map[SigResult]int{}
	for _, s := range sigs {
		n[s.Result]++
	}
	return n
}

func hasEntry(entries []Entry, name string) bool {
	for _, e := range entries {
		if e.Name == name {
			return true
		}
	}
	return false
}

// TestTextSignature uses gpg's signatures of one script: a text signature
// passes for the same script with CRLF line endings, a binary one doesn't
// (6b.1), and Covering never counts a text signature on the program file.
func TestTextSignature(t *testing.T) {
	keys := readKeys(t, "gpg-test-key.asc")
	lf, crlf := readSig(t, "script-lf.sh"), readSig(t, "script-crlf.sh")
	tests := []struct {
		sig    string
		file   []byte
		result SigResult
		text   bool
	}{
		{"script-lf.sh.text.sig", lf, SigGood, true},
		{"script-lf.sh.text.sig", crlf, SigGood, true}, // why text signatures don't count on a program
		{"script-lf.sh.binary.sig", lf, SigGood, false},
		{"script-lf.sh.binary.sig", crlf, SigBad, false},
	}
	for _, tt := range tests {
		sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(tt.file), readSig(t, tt.sig), now)
		if err != nil || len(sigs) != 1 || sigs[0].Result != tt.result || sigs[0].Text != tt.text {
			t.Errorf("CheckDetached(%s, %d bytes) = %+v, %v; want %v, text %v", tt.sig, len(tt.file), sigs, err, tt.result, tt.text)
		}
	}

	text := Signature{Signed: "app.sh", Text: true, Result: SigGood}
	binary := Signature{Signed: "app.sh", Result: SigGood}
	onList := Signature{Signed: "SHA256SUMS", Text: true, Result: SigGood}
	otherList := Signature{Signed: "OTHERSUMS", Result: SigGood}
	covering, ignored := Covering([]Signature{text, binary, onList, otherList}, "app.sh", []string{"SHA256SUMS"})
	if len(covering) != 2 || covering[0].Text || covering[1].Signed != "SHA256SUMS" || len(ignored) != 2 {
		t.Errorf("Covering() = %+v, ignored %+v; want the binary one and the list's (text is fine there)", covering, ignored)
	}
}

// TestCheckDetachedGenerated checks v4 and v6 keys made in the test: a good
// and a bad signature by one key in one file are each reported (6b.5); a
// signature dated after the clock is bad; a signature by an expired key is
// bad; another key's signature is from no key.
func TestCheckDetachedGenerated(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	data := []byte("app 1.0")
	for _, v6 := range []bool{false, true} {
		key := verifytest.NewKey(t, "App Release", v6, t0)
		keys := openpgp.EntityList{key}
		good := verifytest.Sign(t, key, data, verifytest.SignOptions{At: t0.Add(time.Hour)})
		bad := verifytest.Sign(t, key, []byte("app 1.1"), verifytest.SignOptions{At: t0.Add(time.Hour)})
		armored := verifytest.Sign(t, key, data, verifytest.SignOptions{At: t0.Add(time.Hour), Armor: true})
		later := verifytest.Sign(t, key, data, verifytest.SignOptions{At: now.Add(48 * time.Hour)})
		other := verifytest.Sign(t, verifytest.NewKey(t, "Other", v6, t0), data, verifytest.SignOptions{At: t0.Add(time.Hour)})

		tests := []struct {
			name string
			sig  []byte
			want []SigResult
		}{
			{"good", good, []SigResult{SigGood}},
			{"armored", armored, []SigResult{SigGood}},
			{"good and bad", append(bytes.Clone(good), bad...), []SigResult{SigGood, SigBad}},
			{"bad and good", append(bytes.Clone(bad), good...), []SigResult{SigBad, SigGood}},
			{"dated after the clock", later, []SigResult{SigBad}},
			{"another key", other, []SigResult{SigNoKey}},
			{"another key's and a good one", append(bytes.Clone(other), good...), []SigResult{SigNoKey, SigGood}},
		}
		for _, tt := range tests {
			sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(data), tt.sig, now)
			var got []SigResult
			for _, s := range sigs {
				got = append(got, s.Result)
				if s.Result == SigGood && !bytes.Equal(s.Primary, key.PrimaryKey.Fingerprint) {
					t.Errorf("v6 %v, %s: a good signature's primary key %X, want %X", v6, tt.name, s.Primary, key.PrimaryKey.Fingerprint)
				}
			}
			if err != nil || !cmp.Equal(got, tt.want) {
				t.Errorf("v6 %v, CheckDetached(%s) = %v, %v; want %v", v6, tt.name, got, err, tt.want)
			}
		}
		sigs, _ := CheckDetached(t.Context(), keys, bytes.NewReader(data), later, now)
		if len(sigs) == 1 && !strings.Contains(sigs[0].Reason, "after this computer's clock") {
			t.Errorf("v6 %v: a signature dated after the clock gives %q", v6, sigs[0].Reason)
		}
	}

	// A key that expired before the signature was made.
	short := verifytest.Config(t0, false)
	short.KeyLifetimeSecs = 10 * 24 * 3600
	expiring, err := openpgp.NewEntity("Short", "", "short@example.invalid", short)
	if err != nil {
		t.Fatal(err)
	}
	sig := verifytest.SignRaw(t, expiring.PrivateKey, data, verifytest.RawOptions{At: t0.Add(20 * 24 * time.Hour)})
	sigs, err := CheckDetached(t.Context(), openpgp.EntityList{expiring}, bytes.NewReader(data), sig, now)
	if err != nil || len(sigs) != 1 || sigs[0].Result != SigBad || !strings.Contains(sigs[0].Reason, "expired") {
		t.Errorf("CheckDetached(by an expired key) = %+v, %v; want bad, saying the key had expired", sigs, err)
	}
}

func TestCheckClearsignedGenerated(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, v6 := range []bool{false, true} {
		key := verifytest.NewKey(t, "App Release", v6, t0)
		list := []byte(strings.Repeat("ab", 32) + "  app\n")
		signed := verifytest.Clearsign(t, key, list, t0.Add(time.Hour))
		text, sigs, err := CheckClearsigned(t.Context(), openpgp.EntityList{key}, signed, now)
		if err != nil || !bytes.Equal(bytes.TrimSpace(text), bytes.TrimSpace(list)) || len(sigs) != 1 || sigs[0].Result != SigGood || !sigs[0].Text {
			t.Errorf("v6 %v: CheckClearsigned() = %q, %+v, %v; want the list, one good text signature", v6, text, sigs, err)
		}
		// No "Hash:" header (optional in RFC 9580): the signature's own hash.
		noHeader := bytes.Replace(signed, []byte("Hash: SHA256\n"), nil, 1)
		if _, sigs, err := CheckClearsigned(t.Context(), openpgp.EntityList{key}, noHeader, now); err != nil || len(sigs) != 1 || sigs[0].Result != SigGood {
			t.Errorf("v6 %v: CheckClearsigned(no Hash: header) = %+v, %v; want good", v6, sigs, err)
		}
	}
}

func TestCheckDetachedNotOpenPGP(t *testing.T) {
	for name, sig := range map[string][]byte{
		"minisign":    []byte("untrusted comment: signature from minisign secret key\nRWQf6LRCGA9i5+…\n"),
		"empty":       nil,
		"a key":       readSig(t, "gpg-test-key.asc"),
		"garbage":     {0x01, 0x02, 0x03},
		"a key, bare": unarmored(t, readSig(t, "gpg-test-key.asc")),
	} {
		sigs, err := CheckDetached(t.Context(), nil, strings.NewReader("data"), sig, now)
		if !errors.Is(err, ErrNotOpenPGP) || !strings.HasSuffix(err.Error(), ErrNotOpenPGP.Error()) {
			t.Errorf("CheckDetached(%s) = %+v, %v; want ErrNotOpenPGP, its words at the end", name, sigs, err)
		}
	}
	// An armored signature block that can't be decoded is a signature
	// that can't be read: unusable, counting as none all the same.
	bad := []byte("-----BEGIN PGP SIGNATURE-----\n\n!!!\n-----END PGP SIGNATURE-----\n")
	if sigs, err := CheckDetached(t.Context(), nil, strings.NewReader("data"), bad, now); err != nil || len(sigs) != 1 || sigs[0].Result != SigUnusable {
		t.Errorf("CheckDetached(bad armor) = %+v, %v; want one unusable", sigs, err)
	}
}

func unarmored(t *testing.T, key []byte) []byte {
	t.Helper()
	keys, err := openpgp.ReadArmoredKeyRing(bytes.NewReader(key))
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := keys[0].Serialize(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCheckDetachedStopped(t *testing.T) {
	stop := errors.New("stopped")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop)
	_, err := CheckDetached(ctx, readKeys(t, "keepassxc-key.asc"), bytes.NewReader(readSig(t, "KeePassXC-2.8.0-1-x86_64.AppImage.zsync")), readSig(t, "KeePassXC-2.8.0-1-x86_64.AppImage.zsync.sig"), now)
	if !errors.Is(err, stop) {
		t.Errorf("CheckDetached() stopped = %v, want the stop's cause", err)
	}
}

func TestSignatureFiles(t *testing.T) {
	tests := []struct {
		name  string
		names []string
		file  string
		want  []SignatureFile
	}{
		{
			"KeePassXC: the file's own",
			[]string{"KeePassXC-2.8.0-1-x86_64.AppImage", "KeePassXC-2.8.0-1-x86_64.AppImage.DIGEST", "KeePassXC-2.8.0-1-x86_64.AppImage.sig", "KeePassXC-2.8.0-1-x86_64.AppImage.zsync", "KeePassXC-2.8.0-1-x86_64.AppImage.zsync.sig"},
			"KeePassXC-2.8.0-1-x86_64.AppImage",
			[]SignatureFile{{"KeePassXC-2.8.0-1-x86_64.AppImage.sig", "KeePassXC-2.8.0-1-x86_64.AppImage"}},
		},
		{
			"a signed list",
			[]string{"app.tar.gz", "SHA256SUMS", "SHA256SUMS.asc", "SHA256SUMS.sig"},
			"app.tar.gz",
			[]SignatureFile{{"SHA256SUMS.asc", "SHA256SUMS"}, {"SHA256SUMS.sig", "SHA256SUMS"}},
		},
		{
			"Syncthing: a clearsigned list",
			[]string{"syncthing-linux-amd64-v2.2.0.tar.gz", "syncthing-linux-amd64-v2.2.0.tar.gz.asc", "sha256sum.txt.asc", "b3sums.txt.asc"},
			"syncthing-linux-amd64-v2.2.0.tar.gz",
			[]SignatureFile{{"syncthing-linux-amd64-v2.2.0.tar.gz.asc", "syncthing-linux-amd64-v2.2.0.tar.gz"}, {Name: "sha256sum.txt.asc"}},
		},
		{
			"Brave: the per-file list's signature",
			[]string{"brave.rpm", "brave.rpm.sha256", "brave.rpm.sha256.asc", "other.rpm", "other.rpm.sha256.asc"},
			"brave.rpm",
			[]SignatureFile{{"brave.rpm.sha256.asc", "brave.rpm.sha256"}},
		},
		{
			"none",
			[]string{"app", "app.minisig", "app.sigstore.json"},
			"app",
			nil,
		},
	}
	for _, tt := range tests {
		if diff := cmp.Diff(tt.want, SignatureFiles(tt.names, tt.file)); diff != "" {
			t.Errorf("SignatureFiles(%s) mismatch (-want +got):\n%s", tt.name, diff)
		}
	}
}

// FuzzCheckDetached feeds any bytes as a signature: never a crash, and
// nothing good without a key.
func FuzzCheckDetached(f *testing.F) {
	for _, name := range []string{"KeePassXC-2.8.0-1-x86_64.AppImage.zsync.sig", "brave-browser-beta-1.102.69-1.x86_64.rpm.sha256.asc", "script-lf.sh.text.sig"} {
		data, err := os.ReadFile(filepath.Join("testdata", "signatures", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Fuzz(func(t *testing.T, sig []byte) {
		sigs, err := CheckDetached(t.Context(), nil, strings.NewReader("data"), sig, now)
		if err != nil {
			return
		}
		for _, s := range sigs {
			if s.Result == SigGood {
				t.Errorf("a good signature with no keys: %+v", s)
			}
		}
	})
}

// FuzzCheckClearsigned feeds any bytes as a clearsigned list.
func FuzzCheckClearsigned(f *testing.F) {
	data, err := os.ReadFile(filepath.Join("testdata", "signatures", "syncthing-v2.2.0-sha256sum.txt.asc"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)
	f.Add([]byte("-----BEGIN PGP SIGNED MESSAGE-----\nHash: SHA256\n\nx\n-----BEGIN PGP SIGNATURE-----\n\n-----END PGP SIGNATURE-----\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, sigs, err := CheckClearsigned(t.Context(), nil, data, now)
		if err != nil {
			return
		}
		for _, s := range sigs {
			if s.Result == SigGood {
				t.Errorf("a good signature with no keys: %+v", s)
			}
		}
	})
}

// TestCheckDetachedExpiredSubkey checks the reason for a signature by a
// signing subkey that had expired by its date: go-crypto says only "no valid
// signing key", which isn't a changed file.
func TestCheckDetachedExpiredSubkey(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, v6 := range []bool{false, true} {
		c := verifytest.Config(t0, v6)
		key, err := openpgp.NewEntity("App", "", "app@example.invalid", c)
		if err != nil {
			t.Fatal(err)
		}
		c.KeyLifetimeSecs = 10 * 24 * 3600
		if err := key.AddSigningSubkey(c); err != nil {
			t.Fatal(err)
		}
		data := []byte("app")
		sig := verifytest.SignRaw(t, key.Subkeys[len(key.Subkeys)-1].PrivateKey, data, verifytest.RawOptions{At: t0.Add(20 * 24 * time.Hour)})
		sigs, err := CheckDetached(t.Context(), openpgp.EntityList{key}, bytes.NewReader(data), sig, now)
		if err != nil || len(sigs) != 1 || sigs[0].Result != SigBad || !bytes.Equal(sigs[0].Primary, key.PrimaryKey.Fingerprint) ||
			!strings.Contains(sigs[0].Reason, "expired") {
			t.Errorf("v6 %v: CheckDetached(by an expired subkey) = %+v, %v; want bad by the key, saying it had expired", v6, sigs, err)
		}
	}
}

// TestSignatureIssuer checks how a signature is credited to a key, from
// the candidates go-crypto makes: go-crypto picks the key by the issuer's
// key ID alone, which a v4 signature can carry unsigned, and takes ID 0 for
// any key; such a signature is never the given key's.
func TestSignatureIssuer(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	other := verifytest.NewKey(t, "Other", false, t0)
	sub := verifytest.SigningSubkey(t, key).PublicKey
	otherFpr := verifytest.SigningSubkey(t, other).PublicKey.Fingerprint
	if err := key.AddSigningSubkey(verifytest.Config(t0, false)); err != nil {
		t.Fatal(err)
	}
	sibling := key.Subkeys[len(key.Subkeys)-1].PublicKey.Fingerprint
	picked := &openpgp.Key{Entity: key, PublicKey: sub}
	failed := errors.New("verification failure")
	tests := []struct {
		name    string
		c       openpgp.SignatureCandidate
		want    SigResult
		primary bool
	}{
		{"good", openpgp.SignatureCandidate{IssuerKeyId: sub.KeyId, IssuerFingerprint: sub.Fingerprint, SignedByEntity: key, SignedBy: picked}, SigGood, true},
		{"bad", openpgp.SignatureCandidate{IssuerKeyId: sub.KeyId, IssuerFingerprint: sub.Fingerprint, SignedByEntity: key, SignedBy: picked, SignatureError: failed}, SigBad, true},
		{"bad, key ID only", openpgp.SignatureCandidate{IssuerKeyId: sub.KeyId, SignedByEntity: key, SignedBy: picked, SignatureError: failed}, SigBad, true},
		// A failed check by the picked key is bad by it, whatever the
		// unsigned issuer fields say (6b.5, 6b.8); a good one counts for it
		// only if they name it.
		{"bad, key ID 0, no fingerprint", openpgp.SignatureCandidate{SignedByEntity: key, SignedBy: picked, SignatureError: failed}, SigBad, true},
		{"bad, the key's ID, another fingerprint", openpgp.SignatureCandidate{IssuerKeyId: sub.KeyId, IssuerFingerprint: otherFpr, SignedByEntity: key, SignedBy: picked, SignatureError: failed}, SigBad, true},
		{"good, key ID 0, no fingerprint", openpgp.SignatureCandidate{SignedByEntity: key, SignedBy: picked}, SigNoKey, false},
		{"good, the key's ID, another fingerprint", openpgp.SignatureCandidate{IssuerKeyId: sub.KeyId, IssuerFingerprint: otherFpr, SignedByEntity: key, SignedBy: picked}, SigNoKey, false},
		{"good, the key's ID, another subkey's fingerprint", openpgp.SignatureCandidate{IssuerKeyId: sub.KeyId, IssuerFingerprint: sibling, SignedByEntity: key, SignedBy: picked}, SigNoKey, false},
		{"good, no key picked", openpgp.SignatureCandidate{IssuerKeyId: sub.KeyId, IssuerFingerprint: sub.Fingerprint, SignedByEntity: key}, SigNoKey, false},
		{"no key picked", openpgp.SignatureCandidate{IssuerKeyId: sub.KeyId, SignatureError: failed}, SigNoKey, false},
	}
	for _, tt := range tests {
		s := signature(&tt.c, now)
		if s.Result != tt.want || (s.Primary != nil) != tt.primary {
			t.Errorf("signature(%s) = %v, primary %X; want %v, primary set %v", tt.name, s.Result, s.Primary, tt.want, tt.primary)
		}
	}
}

// TestCheckDetachedFiles checks signature files as they come: several
// armored blocks (each counts, in any order), text or a byte order mark
// before the armor, too many signatures, and one go-crypto can't read.
func TestCheckDetachedFiles(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	other := verifytest.NewKey(t, "Other", false, t0)
	data := []byte("app")
	good := verifytest.Sign(t, key, data, verifytest.SignOptions{At: t0, Armor: true})
	bad := verifytest.Sign(t, key, []byte("changed"), verifytest.SignOptions{At: t0, Armor: true})
	byOther := verifytest.Sign(t, other, data, verifytest.SignOptions{At: t0, Armor: true})
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, []byte("\n")) }
	tests := []struct {
		name string
		sig  []byte
		want []SigResult
	}{
		{"another key's block, then ours", join(byOther, good), []SigResult{SigNoKey, SigGood}},
		{"a good block, then a bad one", join(good, bad), []SigResult{SigGood, SigBad}},
		{"text between blocks", join(good, []byte("a note"), bad), []SigResult{SigGood, SigBad}},
		{"a byte order mark", append([]byte("\uFEFF"), good...), []SigResult{SigGood}},
		{"a line before the armor", join([]byte("Signed by the release team."), good), []SigResult{SigGood}},
	}
	for _, tt := range tests {
		sigs, err := CheckDetached(t.Context(), openpgp.EntityList{key}, bytes.NewReader(data), tt.sig, now)
		var got []SigResult
		for _, s := range sigs {
			got = append(got, s.Result)
		}
		if err != nil || !cmp.Equal(got, tt.want) {
			t.Errorf("CheckDetached(%s) = %v, %v; want %v", tt.name, got, err, tt.want)
		}
	}

	binary := verifytest.Sign(t, key, data, verifytest.SignOptions{At: t0})
	if _, err := CheckDetached(t.Context(), openpgp.EntityList{key}, bytes.NewReader(data), bytes.Repeat(binary, maxSignatures+1), now); !errors.Is(err, ErrTooManySignatures) {
		t.Errorf("CheckDetached(%d signatures) = %v, want ErrTooManySignatures", maxSignatures+1, err)
	}
	if sigs, err := CheckDetached(t.Context(), openpgp.EntityList{key}, bytes.NewReader(data), bytes.Repeat(binary, maxSignatures), now); err != nil || len(sigs) != maxSignatures {
		t.Errorf("CheckDetached(%d signatures) = %d, %v; want each checked", maxSignatures, len(sigs), err)
	}

	// A hash go-crypto can't use (RIPEMD-160): unusable, with the reason.
	ripemd := bytes.Clone(binary)
	if ripemd[0] != 0xc2 || ripemd[1] >= 192 || ripemd[2] != 4 {
		t.Fatalf("unexpected packet header % x", ripemd[:4])
	}
	ripemd[5] = 3 // version, type, key algorithm, then the hash: RIPEMD-160
	sigs, err := CheckDetached(t.Context(), openpgp.EntityList{key}, bytes.NewReader(data), ripemd, now)
	if err != nil || len(sigs) != 1 || sigs[0].Result != SigUnusable || sigs[0].Reason == "" {
		t.Errorf("CheckDetached(RIPEMD-160) = %+v, %v; want one unusable, with its reason", sigs, err)
	}
}

// TestCheckClearsignedEdited checks edited clearsigned lists: a changed
// line with an edited Hash: header stays bad; a byte order mark or spaces
// around the first line still decode; the signed text comes back when the
// signatures can't be read.
func TestCheckClearsignedEdited(t *testing.T) {
	keys := readKeys(t, "syncthing-release-key.asc")
	raw := readSig(t, "syncthing-v2.2.0-sha256sum.txt.asc")
	const line = "syncthing-linux-amd64-v2.2.0.tar.gz"

	tampered := bytes.Replace(raw, []byte(line), []byte("syncthing-linux-amd64-v2.2.1.tar.gz"), 1)
	tampered = bytes.Replace(tampered, []byte("Hash: SHA256"), []byte("Hash: SHA512"), 1)
	if _, sigs, err := CheckClearsigned(t.Context(), keys, tampered, now); err != nil || countResults(sigs)[SigBad] != 1 {
		t.Errorf("CheckClearsigned(a changed line, Hash: SHA512) = %v, %v; want the bad signature still bad", countResults(sigs), err)
	}

	for name, data := range map[string][]byte{
		"a byte order mark": append([]byte("\uFEFF"), raw...),
		"spaces around it":  bytes.Replace(raw, []byte("-----BEGIN PGP SIGNED MESSAGE-----\n"), []byte("  -----BEGIN PGP SIGNED MESSAGE----- \n"), 1),
	} {
		text, sigs, err := CheckClearsigned(t.Context(), keys, data, now)
		if err != nil || countResults(sigs)[SigGood] != 1 || !bytes.Contains(text, []byte(line)) {
			t.Errorf("CheckClearsigned(%s) = %v, %v; want one good signature and the text", name, countResults(sigs), err)
		}
	}

	i := bytes.Index(raw, []byte("-----BEGIN PGP SIGNATURE-----"))
	broken := append(bytes.Clone(raw[:i]), []byte("-----BEGIN PGP SIGNATURE-----\n\nAAAA\n-----END PGP SIGNATURE-----\n")...)
	text, sigs, err := CheckClearsigned(t.Context(), keys, broken, now)
	if err == nil || sigs != nil || !bytes.Contains(text, []byte(line)) {
		t.Errorf("CheckClearsigned(an unreadable signature) = %d bytes, %v, %v; want the text and an error", len(text), sigs, err)
	}

	if hashNames[crypto.SHA1] != "SHA1" || hashNames[crypto.SHA256] != "SHA256" {
		t.Errorf("hashNames = %v", hashNames)
	}
}

// TestOwnClearsignedList checks a program whose only signature is its
// own clearsigned checksum file, with no plain list beside it.
func TestOwnClearsignedList(t *testing.T) {
	names := []string{"app.tar.gz", "app.tar.gz.sha256.asc", "SHA256SUMS", "SHA256SUMS.ASC"}
	want := []SignatureFile{{Name: "app.tar.gz.sha256.asc"}, {"SHA256SUMS.ASC", "SHA256SUMS"}}
	if diff := cmp.Diff(want, SignatureFiles(names, "app.tar.gz")); diff != "" {
		t.Errorf("SignatureFiles() mismatch (-want +got):\n%s", diff)
	}
	h := HashBytes([]byte("app"))
	list := List{"app.tar.gz.sha256.asc", []byte(hex.EncodeToString(h.SHA256[:]) + "\n")}
	if got := CheckLists([]List{list}, "app.tar.gz", h, nil); got.Outcome != Passed {
		t.Errorf("CheckLists(the signed text of app.tar.gz.sha256.asc) = %+v, want passed", got)
	}
}

// TestCheckDetachedClearsigned checks that a clearsigned list is never
// checked as a detached signature of a plain file beside it (Syncthing's
// sha256sum.txt.asc next to a sha256sum.txt): it's refused, for
// CheckClearsigned to check over its own signed text. A marker after a byte
// order mark mid-file counts too, in ParseChecksums and CheckClearsigned
// alike.
func TestCheckDetachedClearsigned(t *testing.T) {
	keys := readKeys(t, "syncthing-release-key.asc")
	raw := readSig(t, "syncthing-v2.2.0-sha256sum.txt.asc")
	text, _, err := CheckClearsigned(t.Context(), keys, raw, now)
	if err != nil {
		t.Fatal(err)
	}
	plain := append(bytes.Clone(text), '\n')
	if sigs, err := CheckDetached(t.Context(), keys, bytes.NewReader(plain), raw, now); !errors.Is(err, ErrClearsigned) {
		t.Errorf("CheckDetached(Syncthing's clearsigned list over the plain list) = %v, %v; want ErrClearsigned", countResults(sigs), err)
	}

	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	list := []byte(strings.Repeat("ab", 32) + "  app\n")
	signed := append([]byte("notes\n\uFEFF"), verifytest.Clearsign(t, key, list, t0)...)
	if _, err := CheckDetached(t.Context(), openpgp.EntityList{key}, bytes.NewReader(list), signed, now); !errors.Is(err, ErrClearsigned) {
		t.Errorf("CheckDetached(a clearsigned list after a byte order mark) = %v, want ErrClearsigned", err)
	}
	if _, err := ParseChecksums(signed); !errors.Is(err, ErrClearsigned) {
		t.Errorf("ParseChecksums(a clearsigned list after a byte order mark) = %v, want ErrClearsigned", err)
	}
	got, sigs, err := CheckClearsigned(t.Context(), openpgp.EntityList{key}, signed, now)
	if err != nil || !bytes.Equal(got, list) || countResults(sigs)[SigGood] != 1 {
		t.Errorf("CheckClearsigned(after a byte order mark) = %q, %v, %v; want the list, one good", got, countResults(sigs), err)
	}
}

// TestCheckDetachedWeak checks that a signature go-crypto refuses as too
// weak (a SHA-1 hash, an RSA key under 2047 bits) is unusable, counting as
// none, never bad: not even next to a good one by the same key.
func TestCheckDetachedWeak(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	data := []byte("app")
	key := verifytest.NewKey(t, "App", false, t0)
	sub := verifytest.SigningSubkey(t, key).PrivateKey
	sha1 := verifytest.SignRaw(t, sub, data, verifytest.RawOptions{At: t0, Hash: crypto.SHA1})
	good := verifytest.SignRaw(t, sub, data, verifytest.RawOptions{At: t0})

	c := &packet.Config{Time: func() time.Time { return t0 }, Algorithm: packet.PubKeyAlgoRSA, RSABits: 1024}
	rsa, err := openpgp.NewEntity("Old", "", "", c)
	if err != nil {
		t.Fatal(err)
	}
	short := verifytest.SignRaw(t, rsa.PrivateKey, data, verifytest.RawOptions{At: t0})

	// A SHA-1 signature that fails for another reason (the file changed) is
	// bad, as go-crypto judges it: it rejects the hash only after the
	// signature checked out.
	sha1Changed := verifytest.SignRaw(t, sub, []byte("changed"), verifytest.RawOptions{At: t0, Hash: crypto.SHA1})

	// A weak signing subkey of a strong key: go-crypto skips it without a
	// word, failing the signature as if no key could check it.
	weakSubkeys := openpgp.EntityList{}
	var weakSigs [][]byte
	for _, wc := range []*packet.Config{
		{Time: func() time.Time { return t0 }, Algorithm: packet.PubKeyAlgoRSA, RSABits: 1024},
		{Time: func() time.Time { return t0 }, Algorithm: packet.PubKeyAlgoECDSA, Curve: packet.CurveSecP256k1},
	} {
		k := verifytest.NewKey(t, "Mixed", false, t0)
		strong := verifytest.SigningSubkey(t, k).PrivateKey
		if err := k.AddSigningSubkey(wc); err != nil {
			t.Fatal(err)
		}
		w := k.Subkeys[len(k.Subkeys)-1].PrivateKey
		weakSubkeys = append(weakSubkeys, k)
		weakSigs = append(weakSigs, append(verifytest.SignRaw(t, strong, data, verifytest.RawOptions{At: t0}), verifytest.SignRaw(t, w, data, verifytest.RawOptions{At: t0})...))
	}

	tests := []struct {
		name string
		keys openpgp.EntityList
		sig  []byte
		want []SigResult
	}{
		{"SHA-1", openpgp.EntityList{key}, sha1, []SigResult{SigUnusable}},
		{"a good one, then SHA-1 by the same key", openpgp.EntityList{key}, append(bytes.Clone(good), sha1...), []SigResult{SigGood, SigUnusable}},
		{"RSA-1024", openpgp.EntityList{rsa}, short, []SigResult{SigUnusable}},
		{"SHA-1 over a changed file", openpgp.EntityList{key}, sha1Changed, []SigResult{SigBad}},
		{"a good one, then SHA-1 over another file by the same key", openpgp.EntityList{key}, append(bytes.Clone(good), sha1Changed...), []SigResult{SigGood, SigBad}},
		{"good by a strong subkey, then by an RSA-1024 subkey", weakSubkeys[:1], weakSigs[0], []SigResult{SigGood, SigUnusable}},
		{"good by a strong subkey, then by a secp256k1 subkey", weakSubkeys[1:], weakSigs[1], []SigResult{SigGood, SigUnusable}},
	}
	for _, tt := range tests {
		sigs, err := CheckDetached(t.Context(), tt.keys, bytes.NewReader(data), tt.sig, now)
		var got []SigResult
		for _, s := range sigs {
			got = append(got, s.Result)
			if s.Result == SigUnusable && (s.Primary != nil || s.Reason == "") {
				t.Errorf("CheckDetached(%s): unusable with primary %X and reason %q, want none and a reason", tt.name, s.Primary, s.Reason)
			}
		}
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("CheckDetached(%s) = %v, %v; want %v", tt.name, got, err, tt.want)
		}
	}
}

// TestCheckDetachedJoined checks armored blocks in files joined together: a
// byte order mark at the start of any line is passed over, and a block
// armor.Decode would skip without a word (text before its BEGIN line) is an
// unusable signature, never one that silently isn't there.
func TestCheckDetachedJoined(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	data := []byte("app")
	good := verifytest.Sign(t, key, data, verifytest.SignOptions{At: t0, Armor: true})
	bad := verifytest.Sign(t, key, []byte("changed"), verifytest.SignOptions{At: t0, Armor: true})
	join := func(a []byte, sep string, b []byte) []byte { return append(append(bytes.Clone(a), sep...), b...) }
	tests := []struct {
		name string
		sig  []byte
		want []SigResult
	}{
		{"good, a byte order mark, bad", join(good, "\n\uFEFF", bad), []SigResult{SigGood, SigBad}},
		{"bad, a byte order mark, good", join(bad, "\n\uFEFF", good), []SigResult{SigBad, SigGood}},
		{"good, then text before the BEGIN line", join(good, "\nsig: ", bad), []SigResult{SigGood, SigUnusable}},
		{"only a block with text before it", append([]byte("sig: "), good...), []SigResult{SigUnusable}},
		// armor.Decode takes "-----BEGIN PGP SIGNATUREXXXXX" for a block:
		// counting it, a block lost after it is still counted.
		{"an odd BEGIN line, then text before a BEGIN line", join([]byte(strings.Replace(string(good), "-----BEGIN PGP SIGNATURE-----", "-----BEGIN PGP SIGNATUREXXXXX", 1)), "\nsig: ", bad), []SigResult{SigGood, SigUnusable}},
	}
	for _, tt := range tests {
		sigs, err := CheckDetached(t.Context(), openpgp.EntityList{key}, bytes.NewReader(data), tt.sig, now)
		var got []SigResult
		for _, s := range sigs {
			got = append(got, s.Result)
		}
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("CheckDetached(%s) = %v, %v; want %v", tt.name, got, err, tt.want)
		}
	}
}

// TestCheckDetachedBroken checks that a signature go-crypto would refuse the
// whole file for (one naming no key; a broken packet) is unusable on its
// own, and the others in the file still count.
func TestCheckDetachedBroken(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	other := verifytest.NewKey(t, "Other", false, t0)
	data := []byte("app")
	good := verifytest.Sign(t, key, data, verifytest.SignOptions{At: t0})

	// Another signer's signature with neither issuer subpacket: their
	// types renamed to an unknown one (101), in both areas.
	noIssuer := verifytest.SignRaw(t, verifytest.SigningSubkey(t, other).PrivateKey, data, verifytest.RawOptions{At: t0})
	body := noIssuer[2:] // a one-byte length: version, type, algorithm, hash, hashed length
	rename := func(area []byte) {
		for i := 0; i < len(area); i += 1 + int(area[i]) {
			if typ := area[i+1] & 0x7f; typ == 16 || typ == 33 {
				area[i+1] = 101
			}
		}
	}
	hashed := int(body[4])<<8 | int(body[5])
	rename(body[6 : 6+hashed])
	unhashed := int(body[6+hashed])<<8 | int(body[7+hashed])
	rename(body[8+hashed : 8+hashed+unhashed])

	// A signature packet cut short: its length says more than there is.
	broken := bytes.Clone(good[:len(good)-8])

	// Another signer's signature go-crypto can't parse (its issuer
	// fingerprint says version 5, with 20 bytes), whole: the next packet
	// starts right after it.
	unparsed := verifytest.SignRaw(t, verifytest.SigningSubkey(t, other).PrivateKey, data, verifytest.RawOptions{At: t0})
	pbody := unparsed[2:]
	phashed := pbody[6 : 6+(int(pbody[4])<<8|int(pbody[5]))]
	for i := 0; i < len(phashed); i += 1 + int(phashed[i]) {
		if phashed[i+1]&0x7f == 33 {
			phashed[i+2] = 5
		}
	}

	// An armored block whose body isn't base64.
	damaged := strings.Split(string(verifytest.Sign(t, key, data, verifytest.SignOptions{At: t0, Armor: true})), "\n")
	damaged[3] = "!" + damaged[3][1:]

	armored := func(raw []byte) []byte {
		var buf bytes.Buffer
		w, err := armor.Encode(&buf, "PGP SIGNATURE", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(raw)
		_ = w.Close()
		return buf.Bytes()
	}
	tests := []struct {
		name string
		sig  []byte
		want []SigResult
	}{
		{"good, then one naming no key", append(bytes.Clone(good), noIssuer...), []SigResult{SigGood, SigUnusable}},
		{"one naming no key, then good", append(bytes.Clone(noIssuer), good...), []SigResult{SigGood, SigUnusable}},
		{"good, then a broken block", append(append(armored(good), '\n'), armored(broken)...), []SigResult{SigGood, SigUnusable}},
		{"a broken block, then good", append(append(armored(broken), '\n'), armored(good)...), []SigResult{SigGood, SigUnusable}},
		{"binary: one go-crypto can't parse, then good", append(bytes.Clone(unparsed), good...), []SigResult{SigGood, SigUnusable}},
		{"good, then a block that isn't base64", append(append(armored(good), '\n'), strings.Join(damaged, "\n")...), []SigResult{SigGood, SigUnusable}},
	}
	for _, tt := range tests {
		sigs, err := CheckDetached(t.Context(), openpgp.EntityList{key}, bytes.NewReader(data), tt.sig, now)
		var got []SigResult
		for _, s := range sigs {
			got = append(got, s.Result)
		}
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("CheckDetached(%s) = %v, %v; want %v", tt.name, got, err, tt.want)
		}
	}
	if _, err := CheckDetached(t.Context(), openpgp.EntityList{key}, bytes.NewReader(data), broken, now); !errors.Is(err, ErrNotOpenPGP) {
		t.Errorf("CheckDetached(only a broken packet) = %v, want ErrNotOpenPGP", err)
	}
}

func TestCutSigEnding(t *testing.T) {
	tests := []struct {
		name, stem string
		ok         bool
	}{
		{"SHA256SUMS.asc", "SHA256SUMS", true},
		{"app.SIG", "app", true},
		{".gpg", ".gpg", false},
		{"app.s\u0130g", "app.s\u0130g", false}, // lower-cased, İ is "i̇": not ".sig"
		{"\u0130.asc", "\u0130", true},
	}
	for _, tt := range tests {
		if stem, ok := cutSigEnding(tt.name); stem != tt.stem || ok != tt.ok {
			t.Errorf("cutSigEnding(%q) = %q, %v; want %q, %v", tt.name, stem, ok, tt.stem, tt.ok)
		}
	}
}

// TestCheckClearsignedBinarySignature checks that a clearsigned list's
// signature, binary once decoded, is never searched for text: a notation in
// its unsigned area holding the clearsigned marker leaves the signature
// good.
func TestCheckClearsignedBinarySignature(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	text := []byte(strings.Repeat("ab", 32) + "  app")
	sig := verifytest.SignRaw(t, verifytest.SigningSubkey(t, key).PrivateKey, text, verifytest.RawOptions{At: t0, Text: true})
	wrap := func(raw []byte) []byte {
		var buf bytes.Buffer
		w, err := armor.Encode(&buf, "PGP SIGNATURE", nil)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(raw)
		_ = w.Close()
		return append([]byte("-----BEGIN PGP SIGNED MESSAGE-----\nHash: SHA256\n\n"+string(text)+"\n"), buf.Bytes()...)
	}
	if _, sigs, err := CheckClearsigned(t.Context(), openpgp.EntityList{key}, wrap(sig), now); err != nil || countResults(sigs)[SigGood] != 1 {
		t.Fatalf("CheckClearsigned(plain) = %v, %v; want one good", countResults(sigs), err)
	}

	// A notation subpacket (type 20) added to the unhashed area of the
	// packet (new format, one-byte length).
	if sig[0] != 0xC2 || sig[1] >= 192 {
		t.Fatalf("unexpected packet header %x %x", sig[0], sig[1])
	}
	body := sig[2:]
	u := 6 + (int(body[4])<<8 | int(body[5]))
	unhashed := int(body[u])<<8 | int(body[u+1])
	name, value := "x@example.invalid", "\n-----BEGIN PGP SIGNED MESSAGE-----\n"
	sp := append([]byte{0x80, 0, 0, 0, 0, byte(len(name)), 0, byte(len(value))}, name+value...)
	sp = append([]byte{byte(len(sp) + 1), 20}, sp...)
	nb := append(bytes.Clone(body[:u]), byte((unhashed+len(sp))>>8), byte(unhashed+len(sp)))
	nb = append(append(append(nb, body[u+2:u+2+unhashed]...), sp...), body[u+2+unhashed:]...)
	pkt := []byte{0xC2}
	if n := len(nb); n < 192 {
		pkt = append(pkt, byte(n))
	} else {
		pkt = append(pkt, byte(192+(n-192)>>8), byte(n-192))
	}
	pkt = append(pkt, nb...)
	if _, sigs, err := CheckClearsigned(t.Context(), openpgp.EntityList{key}, wrap(pkt), now); err != nil || countResults(sigs)[SigGood] != 1 {
		t.Errorf("CheckClearsigned(the marker in an unsigned notation) = %v, %v; want one good", countResults(sigs), err)
	}
}

// TestCheckDetachedOwnKeyCopy checks that each signature in a file is
// checked with a key of its own: go-crypto stores a self-signature's check,
// which depends on the date, on the key. A signature made after the key's
// only user ID was revoked stays refused when an older one comes first in
// the file.
func TestCheckDetachedOwnKeyCopy(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	day := func(n int) time.Time { return t0.Add(time.Duration(n) * 24 * time.Hour) }
	key := verifytest.NewKey(t, "App", false, t0)
	verifytest.RevokeUserID(t, key, onlyName(t, key), day(20))
	sub := verifytest.SigningSubkey(t, key)
	data := []byte("app")
	early := verifytest.SignRaw(t, sub.PrivateKey, data, verifytest.RawOptions{At: day(10)})
	late := verifytest.SignRaw(t, sub.PrivateKey, data, verifytest.RawOptions{At: day(30)})

	alone, err := CheckDetached(t.Context(), openpgp.EntityList{roundTrip(t, key)}, bytes.NewReader(data), late, now)
	if err != nil || len(alone) != 1 || alone[0].Result == SigGood {
		t.Fatalf("CheckDetached(the late signature alone) = %+v, %v; the test needs it refused", alone, err)
	}
	keys := openpgp.EntityList{roundTrip(t, key)}
	both, err := CheckDetached(t.Context(), keys, bytes.NewReader(data), slices.Concat(early, late), now)
	if err != nil || len(both) != 2 || both[0].Result != SigGood || both[1].Result != alone[0].Result {
		t.Errorf("CheckDetached(early, then late) = %+v, %v; want good, then %v", both, err, alone[0].Result)
	}
}

// TestSignatureAfterEmptyMarker checks a signature file with a marker
// packet with no body between two signatures: go-crypto's reader ends
// there, and the bad signature after it still counts.
func TestSignatureAfterEmptyMarker(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	priv := verifytest.SigningSubkey(t, key).PrivateKey
	data := []byte("app 1.0")
	good := verifytest.SignRaw(t, priv, data, verifytest.RawOptions{At: t0.Add(time.Hour)})
	bad := verifytest.SignRaw(t, priv, []byte("something else"), verifytest.RawOptions{At: t0.Add(time.Hour)})
	file := slices.Concat(good, []byte{0xca, 0x00}, bad)
	sigs, err := CheckDetached(t.Context(), openpgp.EntityList{key}, bytes.NewReader(data), file, t0.Add(2*time.Hour))
	if err != nil || len(sigs) != 2 || !slices.ContainsFunc(sigs, func(s Signature) bool { return s.Result == SigBad }) {
		t.Errorf("CheckDetached(a good signature, an empty marker packet, a bad signature) = %+v, %v; want both, one bad", sigs, err)
	}
}
