package verify

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/verify/verifytest"
)

func readSig(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "signatures", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// readKeys reads every armored key in a key file (ReadArmoredKeyRing
// reads only the first block; reading key files properly is S3.4's).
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

// TestCheckDetachedGenerated checks v4 and v6 keys made in the test: a
// good and a bad signature by one key in one file are each reported (6b.5);
// a signature dated after the clock is bad (phase 0b); a signature by an
// expired key is bad; another key's signature is from no key.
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
	sig := verifytest.SignRaw(t, expiring.PrivateKey, data, t0.Add(20*24*time.Hour), false)
	sigs, err := CheckDetached(t.Context(), openpgp.EntityList{expiring}, bytes.NewReader(data), sig, now)
	if err != nil || len(sigs) != 1 || sigs[0].Result != SigBad {
		t.Errorf("CheckDetached(by an expired key) = %+v, %v; want bad", sigs, err)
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
		"bad armor":   []byte("-----BEGIN PGP SIGNATURE-----\n\n!!!\n-----END PGP SIGNATURE-----\n"),
		"a key, bare": unarmored(t, readSig(t, "gpg-test-key.asc")),
	} {
		if sigs, err := CheckDetached(t.Context(), nil, strings.NewReader("data"), sig, now); !errors.Is(err, ErrNotOpenPGP) {
			t.Errorf("CheckDetached(%s) = %+v, %v; want ErrNotOpenPGP", name, sigs, err)
		}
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
