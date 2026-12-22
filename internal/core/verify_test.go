package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/verify"
	"github.com/atom1cpunk/relup/internal/verify/verifytest"
)

var verifyT0 = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// verifyRun is one Verify against a fake GitHub with one release.
type verifyRun struct {
	assets  []githubtest.Asset // the program file is the first
	key     *openpgp.Entity    // the trusted key; nil for none
	owner   string             // the owner it was trusted as (key_owner)
	floor   time.Time
	person  bool
	missing string // a file listed in the release but gone from GitHub
	// keyServer answers keys.openpgp.org's paths ("/vks/v1/by-fingerprint/…");
	// any other path is 404, and nil answers 500 to every request.
	keyServer map[string][]byte
	link      string // the user's key link: a path on the key server
	declined  []byte // the declined key's fingerprint
	shrink    string // a file whose listed size is made smaller than it is
}

func (vr verifyRun) run(t *testing.T) (Verification, error) {
	t.Helper()
	_, v, _, err := vr.runReq(t)
	return v, err
}

// runReq is run, also returning the request and the fetch client, which
// Answer refreshes with.
func (vr verifyRun) runReq(t *testing.T) (VerifyRequest, Verification, *fetch.Client, error) {
	t.Helper()
	s := githubtest.NewServer(t)
	repo := githubtest.Repo{ID: 1, Owner: "o", Name: "app", Releases: []githubtest.Release{{
		ID: 10, TagName: "v1.0", PublishedAt: verifyT0.Add(2 * time.Hour), Assets: vr.assets,
	}}}
	s.AddRepo(repo)
	host := func(addr string) string { u, _ := url.Parse(addr); return u.Host }
	ks := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if vr.keyServer == nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		body, ok := vr.keyServer[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(body)
	}))
	t.Cleanup(ks.Close)
	cas := s.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs.Clone()
	cas.AddCert(ks.Certificate())
	f := fetch.New(fetch.Options{
		Hosts:   fetch.Hosts{API: host(s.URL), Downloads: []string{host(s.AssetsURL)}, KeyServer: host(ks.URL)},
		RootCAs: cas,
	})
	session := github.NewSession(f, store.NewCache(t.TempDir()), time.Now(), 0)
	releases, _, _, err := session.Releases(t.Context(), 1, 1)
	if err != nil || len(releases) != 1 {
		t.Fatalf("Releases() = %v, %v", releases, err)
	}
	rel := releases[0]
	for i := range rel.Assets {
		if rel.Assets[i].Name == vr.shrink {
			rel.Assets[i].Size = 10
		}
	}
	if vr.missing != "" {
		rel.Assets = append(rel.Assets, github.Asset{ID: 999, Name: vr.missing, Size: 10, Uploaded: verifyT0})
	}
	dirs, err := store.XDGDirs(func(string) string { return "" }, t.TempDir(), "relup")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), dirs.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Release() })

	path := filepath.Join(t.TempDir(), "download")
	if err := os.WriteFile(path, vr.assets[0].Data, 0o600); err != nil {
		t.Fatal(err)
	}
	req := VerifyRequest{
		Program: store.Program{Name: "app", RepoID: 1},
		Release: rel, Asset: rel.Assets[0], Path: path,
		Floor: vr.floor, Person: vr.person,
	}
	if vr.link != "" {
		req.Program.KeyLink = ks.URL + vr.link
	}
	if vr.declined != nil {
		req.Program.DeclinedKeys = []string{verify.Fingerprint(vr.declined)}
	}
	if vr.key != nil {
		req.Program.TrustedKey = verify.Fingerprint(vr.key.PrimaryKey.Fingerprint)
		req.Program.KeyFrom = "release"
		req.Program.KeyOwner = vr.owner
		req.StoredKey, err = verify.SerializeKey(vr.key)
		if err != nil {
			t.Fatal(err)
		}
	}
	v, err := Verify(t.Context(), session, f, lock, dirs, req, verifyT0.Add(24*time.Hour))
	return req, v, f, err
}

// TestVerify checks a downloaded program file by what its release offers:
// with and without a trusted key, signed lists, other keys, files too
// large to check, and the floor of 6b.9.
func TestVerify(t *testing.T) {
	key := verifytest.NewKey(t, "App", false, verifyT0)
	other := verifytest.NewKey(t, "Other", false, verifyT0)
	signedAt := verifyT0.Add(time.Hour)
	program := []byte("app 1.0")
	sum := sha256.Sum256(program)
	list := []byte(hex.EncodeToString(sum[:]) + "  app-1.0-x86_64.AppImage\n")
	sign := func(k *openpgp.Entity, b []byte) []byte {
		return verifytest.Sign(t, k, b, verifytest.SignOptions{At: signedAt, Armor: true})
	}
	file := githubtest.Asset{ID: 100, Name: "app-1.0-x86_64.AppImage", Data: program}
	noDigest := file
	noDigest.NoDigest = true
	sums := githubtest.Asset{ID: 101, Name: "SHA256SUMS", Data: list}
	sumsSig := githubtest.Asset{ID: 102, Name: "SHA256SUMS.asc", Data: sign(key, list)}
	otherSig := githubtest.Asset{ID: 102, Name: "SHA256SUMS.asc", Data: sign(other, list)}
	huge := githubtest.Asset{ID: 102, Name: "SHA256SUMS.asc", Data: bytes.Repeat([]byte("x"), 4<<20+1)}

	tests := []struct {
		name   string
		vr     verifyRun
		action verify.Action
		label  string
		signed bool
		detail string // part of one line of the details
	}{
		{"signed by the trusted key", verifyRun{assets: []githubtest.Asset{file, sums, sumsSig}, key: key},
			verify.Install, "signed by App <release@example.invalid>", true, "SHA256SUMS"},
		{"signed by another key", verifyRun{assets: []githubtest.Asset{file, sums, otherSig}, key: key},
			verify.Block, "blocked: not signed by the trusted key", false, "no key: made by a key relup doesn't have"},
		{"a signature too large to check", verifyRun{assets: []githubtest.Asset{file, sums, huge}, key: key},
			verify.Block, "blocked: not signed by the trusted key", false, "too large to check"},
		{"signed no later than the installed version", verifyRun{assets: []githubtest.Asset{file, sums, sumsSig}, key: key, floor: signedAt},
			verify.Block, "blocked: signed no later than the version you have", false, "republished"},
		{"no key trusted, a digest", verifyRun{assets: []githubtest.Asset{file}},
			verify.Install, "not signed (checksum ✓)", false, "result: not signed (checksum ✓)"},
		{"no check at all, someone there", verifyRun{assets: []githubtest.Asset{noDigest}, person: true},
			verify.AskUnverified, "not signed, no checksum", false, "result:"},
		{"no check at all, nobody there", verifyRun{assets: []githubtest.Asset{noDigest}},
			verify.Skip, "skipped: no checksum or signature", false, "a run with someone there"},
	}
	for _, tt := range tests {
		v, err := tt.vr.run(t)
		if err != nil {
			t.Errorf("Verify(%s) = %v", tt.name, err)
			continue
		}
		hasDetail := slices.ContainsFunc(v.Details, func(l string) bool { return strings.Contains(l, tt.detail) })
		if v.Verdict.Action != tt.action || v.Verdict.Label != tt.label || !v.Signed.IsZero() != tt.signed || !hasDetail {
			t.Errorf("Verify(%s) = %v %q, signed %v, details %q; want %v %q, signed %v, a line with %q",
				tt.name, v.Verdict.Action, v.Verdict.Label, v.Signed, v.Details, tt.action, tt.label, tt.signed, tt.detail)
		}
		if tt.signed && !v.Signed.Equal(signedAt) {
			t.Errorf("Verify(%s) Signed = %v, want %v", tt.name, v.Signed, signedAt)
		}
	}
}

// TestVerifyRevokedInRelease checks that the release's key files refresh
// the trusted key before the check: a compromise published there blocks
// the release it comes with.
func TestVerifyRevokedInRelease(t *testing.T) {
	key := verifytest.NewKey(t, "App", false, verifyT0)
	data, err := verify.SerializeKey(key)
	if err != nil {
		t.Fatal(err)
	}
	trusted, _, err := verify.ReadKeys(data)
	if err != nil {
		t.Fatal(err)
	}
	program := []byte("app 1.0")
	sig := verifytest.Sign(t, key, program, verifytest.SignOptions{At: verifyT0.Add(time.Hour), Armor: true})
	if err := key.Revoke(packet.KeyCompromised, "", verifytest.Config(verifyT0.Add(3*time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	vr := verifyRun{assets: []githubtest.Asset{
		{ID: 100, Name: "app-1.0-x86_64.AppImage", Data: program},
		{ID: 101, Name: "app-1.0-x86_64.AppImage.asc", Data: sig},
		{ID: 102, Name: "KEYS", Data: verifytest.Public(t, key)},
	}, key: trusted[0]}
	v, err := vr.run(t)
	if err != nil || v.Verdict.Action != verify.Block || !strings.Contains(v.Verdict.Label, "compromised") {
		t.Errorf("Verify(the trusted key revoked as compromised in the release's KEYS) = %v %q, %v; want blocked, compromised", v.Verdict.Action, v.Verdict.Label, err)
	}
}

// TestVerifyDownloadFails checks that a release file that can't be
// downloaded fails the check: never a result without it.
func TestVerifyDownloadFails(t *testing.T) {
	vr := verifyRun{assets: []githubtest.Asset{{ID: 100, Name: "app-1.0-x86_64.AppImage", Data: []byte("app")}}, missing: "SHA256SUMS"}
	if v, err := vr.run(t); !errors.Is(err, github.ErrAssetGone) {
		t.Errorf("Verify(SHA256SUMS gone from GitHub) = %v %q, %v; want %v", v.Verdict.Action, v.Verdict.Label, err, github.ErrAssetGone)
	}
}

// TestVerifyFirstUse checks first use, no key trusted (6b.2, 6b.3): the
// key looked up by the signature's issuer at keys.openpgp.org, the user's
// link and the release's key files, refreshed and judged before it is
// offered, and the cases where it isn't.
func TestVerifyFirstUse(t *testing.T) {
	signedAt := verifyT0.Add(time.Hour)
	program := []byte("app 1.0")
	file := githubtest.Asset{ID: 100, Name: "app-1.0-x86_64.AppImage", Data: program}
	sigFile := func(k *openpgp.Entity) githubtest.Asset {
		return githubtest.Asset{ID: 101, Name: file.Name + ".asc", Data: verifytest.Sign(t, k, program, verifytest.SignOptions{At: signedAt, Armor: true})}
	}
	keyFile := func(k *openpgp.Entity) githubtest.Asset {
		return githubtest.Asset{ID: 102, Name: "KEYS", Data: verifytest.Public(t, k)}
	}
	// served answers keys.openpgp.org's lookups of k: by its primary
	// fingerprint (the refresh) and its signing subkey's (the signature's
	// issuer).
	served := func(k *openpgp.Entity) map[string][]byte {
		pub := verifytest.Public(t, k)
		return map[string][]byte{
			"/vks/v1/by-fingerprint/" + verify.Fingerprint(k.PrimaryKey.Fingerprint):                             pub,
			"/vks/v1/by-fingerprint/" + verify.Fingerprint(verifytest.SigningSubkey(t, k).PublicKey.Fingerprint): pub,
		}
	}

	key := verifytest.NewKey(t, "App", false, verifyT0)
	// expired: valid when it signed, expired before the release's date.
	expired := verifytest.NewKey(t, "App", false, verifyT0)
	verifytest.ExtendSubkey(t, expired, verifytest.SigningSubkey(t, expired), verifyT0, 90*time.Minute)
	compromised := verifytest.NewKey(t, "App", false, verifyT0)
	compromisedSig := sigFile(compromised)
	if err := compromised.Revoke(packet.KeyCompromised, "", verifytest.Config(verifyT0.Add(3*time.Hour), false)); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		vr     verifyRun
		action verify.Action
		label  string
		source verify.SourceKind // the offered key's; 0 for no offer
		detail string
	}{
		{"found at keys.openpgp.org", verifyRun{assets: []githubtest.Asset{file, sigFile(key)}, keyServer: served(key), person: true},
			verify.AskKey, "signature not trusted (checksum ✓)", verify.FromKeyServer, "keys.openpgp.org: the key, nothing new"},
		{"only in the release's key file", verifyRun{assets: []githubtest.Asset{file, sigFile(key), keyFile(key)}, keyServer: map[string][]byte{}, person: true},
			verify.AskKey, "signature not trusted (checksum ✓)", verify.FromRelease, "keys.openpgp.org: none"},
		{"at the user's link", verifyRun{assets: []githubtest.Asset{file, sigFile(key)}, keyServer: map[string][]byte{"/key.asc": verifytest.Public(t, key)}, link: "/key.asc", person: true},
			verify.AskKey, "signature not trusted (checksum ✓)", verify.FromLink, "the project's link"},
		{"keys.openpgp.org down, no other source", verifyRun{assets: []githubtest.Asset{file, sigFile(key)}, person: true},
			verify.Install, "not signed (checksum ✓)", 0, "keys.openpgp.org:"},
		{"nobody there", verifyRun{assets: []githubtest.Asset{file, sigFile(key)}, keyServer: served(key)},
			verify.Install, "not signed (checksum ✓)", 0, "the question waits"},
		{"declined before", verifyRun{assets: []githubtest.Asset{file, sigFile(key)}, keyServer: served(key), person: true, declined: key.PrimaryKey.Fingerprint},
			verify.Install, "signature not trusted (checksum ✓)", 0, "result: signature not trusted"},
		{"expired by the release's date", verifyRun{assets: []githubtest.Asset{file, sigFile(expired)}, keyServer: served(expired), person: true},
			verify.Install, "signature not trusted (checksum ✓)", 0, "not offered"},
		{"revoked as compromised", verifyRun{assets: []githubtest.Asset{file, compromisedSig}, keyServer: served(compromised), person: true},
			verify.Block, "blocked: the project reports its key compromised", 0, "revoked as compromised"},
	}
	for _, tt := range tests {
		v, err := tt.vr.run(t)
		if err != nil {
			t.Errorf("Verify(%s) = %v", tt.name, err)
			continue
		}
		var source verify.SourceKind
		if v.Offer != nil {
			source = v.Offer.Facts.Source.Kind
		}
		hasDetail := slices.ContainsFunc(v.Details, func(l string) bool { return strings.Contains(l, tt.detail) })
		if v.Verdict.Action != tt.action || v.Verdict.Label != tt.label || source != tt.source || !hasDetail {
			t.Errorf("Verify(%s) = %v %q, offered from %v, details %q; want %v %q, from %v, a line with %q",
				tt.name, v.Verdict.Action, v.Verdict.Label, source, v.Details, tt.action, tt.label, tt.source, tt.detail)
		}
		if v.Offer != nil && !bytes.Equal(v.Offer.Facts.Fingerprint, v.Verdict.Offer) {
			t.Errorf("Verify(%s) offers %x, the verdict %x; want the same key", tt.name, v.Offer.Facts.Fingerprint, v.Verdict.Offer)
		}
	}
}

// TestVerifyConfirmedOwners checks that only the identities
// keys.openpgp.org published are shown as confirmed (6b.3), not ones a
// release's key file adds to the same key.
func TestVerifyConfirmedOwners(t *testing.T) {
	key := verifytest.NewKey(t, "App", false, verifyT0)
	served := verifytest.Public(t, key)
	if err := key.AddUserId("Project Security", "", "security@project.example", verifytest.Config(verifyT0, false)); err != nil {
		t.Fatal(err)
	}
	program := []byte("app 1.0")
	file := githubtest.Asset{ID: 100, Name: "app-1.0-x86_64.AppImage", Data: program}
	vr := verifyRun{
		assets: []githubtest.Asset{file,
			{ID: 101, Name: file.Name + ".asc", Data: verifytest.Sign(t, key, program, verifytest.SignOptions{At: verifyT0.Add(time.Hour), Armor: true})},
			{ID: 102, Name: "KEYS", Data: verifytest.Public(t, key)},
		},
		keyServer: map[string][]byte{
			"/vks/v1/by-fingerprint/" + verify.Fingerprint(key.PrimaryKey.Fingerprint):                             served,
			"/vks/v1/by-fingerprint/" + verify.Fingerprint(verifytest.SigningSubkey(t, key).PublicKey.Fingerprint): served,
		},
		person: true,
	}
	v, err := vr.run(t)
	if err != nil || v.Offer == nil {
		t.Fatalf("Verify() = %v, offer %v, %v", v.Verdict.Action, v.Offer, err)
	}
	f := v.Offer.Facts
	if !slices.Equal(f.Confirmed, []string{"App <release@example.invalid>"}) || len(f.Owners) != 2 {
		t.Errorf("Verify() offer: owners %q, confirmed %q; want both owners, only App's confirmed", f.Owners, f.Confirmed)
	}
}

// TestVerifyCompromiseInAnotherCopy checks that a compromise published in
// one source's copy of the key blocks at first use (6b.11), with or
// without someone there, though go-crypto checked the signature with a
// clean copy from another.
func TestVerifyCompromiseInAnotherCopy(t *testing.T) {
	k := verifytest.NewKey(t, "App", false, verifyT0)
	pub := verifytest.Public(t, k)
	served := map[string][]byte{
		"/vks/v1/by-fingerprint/" + verify.Fingerprint(k.PrimaryKey.Fingerprint):                             pub,
		"/vks/v1/by-fingerprint/" + verify.Fingerprint(verifytest.SigningSubkey(t, k).PublicKey.Fingerprint): pub,
	}
	program := []byte("app 1.0")
	sig := verifytest.Sign(t, k, program, verifytest.SignOptions{At: verifyT0.Add(time.Hour), Armor: true})
	if err := k.Revoke(packet.KeyCompromised, "", verifytest.Config(verifyT0.Add(3*time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	file := githubtest.Asset{ID: 100, Name: "app-1.0-x86_64.AppImage", Data: program}
	for _, person := range []bool{true, false} {
		vr := verifyRun{assets: []githubtest.Asset{file,
			{ID: 101, Name: file.Name + ".asc", Data: sig},
			{ID: 102, Name: "KEYS", Data: verifytest.Public(t, k)},
		}, keyServer: served, person: person}
		v, err := vr.run(t)
		if err != nil || v.Verdict.Action != verify.Block || !strings.Contains(v.Verdict.Label, "compromised") {
			t.Errorf("Verify(person %v, the key revoked as compromised in the release's KEYS only) = %v %q, %v; want blocked, compromised", person, v.Verdict.Action, v.Verdict.Label, err)
		}
	}
}

// TestVerifyCompromiseApartFromKey checks that a compromise blocks at first
// use when the source that publishes it has no copy of the key relup can
// use (6b.2, 6b.11): keys.openpgp.org's without a name, or a revocation
// certificate alone at the user's link. The key itself comes from the
// release's KEYS.
func TestVerifyCompromiseApartFromKey(t *testing.T) {
	program := []byte("app 1.0")
	file := githubtest.Asset{ID: 100, Name: "app-1.0-x86_64.AppImage", Data: program}
	for _, tt := range []struct {
		name             string
		v6, certificate  bool
		person, declined bool
	}{
		{"v4 without a name, someone there", false, false, true, false},
		{"v4 without a name, nobody there", false, false, false, false},
		{"v4 without a name, declined before", false, false, true, true},
		{"v6 without a name, nobody there", true, false, false, false},
		{"a certificate at the link, nobody there", false, true, false, false},
		{"a certificate at the link, declined before", false, true, true, true},
	} {
		k := verifytest.NewKey(t, "App", tt.v6, verifyT0)
		clean := verifytest.Public(t, k)
		sig := verifytest.Sign(t, k, program, verifytest.SignOptions{At: verifyT0.Add(time.Hour), Armor: true})
		if err := k.Revoke(packet.KeyCompromised, "", verifytest.Config(verifyT0.Add(3*time.Hour), tt.v6)); err != nil {
			t.Fatal(err)
		}
		vr := verifyRun{assets: []githubtest.Asset{file,
			{ID: 101, Name: file.Name + ".asc", Data: sig},
			{ID: 102, Name: "KEYS", Data: clean},
		}, keyServer: map[string][]byte{}, person: tt.person}
		var buf bytes.Buffer
		if tt.certificate {
			for _, r := range k.Revocations {
				if err := r.Packet.Serialize(&buf); err != nil {
					t.Fatal(err)
				}
			}
			vr.link = "/revoked.gpg"
			vr.keyServer[vr.link] = buf.Bytes()
		} else {
			nameless := *k
			nameless.Identities = nil
			if err := nameless.Serialize(&buf); err != nil {
				t.Fatal(err)
			}
			vr.keyServer["/vks/v1/by-fingerprint/"+verify.Fingerprint(k.PrimaryKey.Fingerprint)] = buf.Bytes()
			vr.keyServer["/vks/v1/by-fingerprint/"+verify.Fingerprint(verifytest.SigningSubkey(t, k).PublicKey.Fingerprint)] = buf.Bytes()
		}
		if tt.declined {
			vr.declined = k.PrimaryKey.Fingerprint
		}
		v, err := vr.run(t)
		if err != nil || v.Verdict.Action != verify.Block || !strings.Contains(v.Verdict.Label, "compromised") {
			t.Errorf("Verify(%s) = %v %q, %v; want blocked, compromised\ndetails %q", tt.name, v.Verdict.Action, v.Verdict.Label, err, v.Details)
		}
	}
}

// TestVerifyCompromiseReached checks that a compromise a source publishes
// blocks at first use, with nobody there or the key declined before, when
// something stands in its way: made-up subkeys in the release's KEYS, other
// keys' revocations in the same file, a certificate armored as a signature,
// or a subkey keys.openpgp.org doesn't know.
func TestVerifyCompromiseReached(t *testing.T) {
	program := []byte("app 1.0")
	file := githubtest.Asset{ID: 100, Name: "app-1.0-x86_64.AppImage", Data: program}
	revokedAt := verifytest.Config(verifyT0.Add(3*time.Hour), false)
	write := func(w io.Writer, s interface{ Serialize(io.Writer) error }) {
		t.Helper()
		if err := s.Serialize(w); err != nil {
			t.Fatal(err)
		}
	}
	byFpr := func(k *packet.PublicKey) string {
		return "/vks/v1/by-fingerprint/" + verify.Fingerprint(k.Fingerprint)
	}
	junk := verifytest.NewKey(t, "Junk", false, verifyT0).Subkeys[0].PublicKey
	other := verifytest.NewKey(t, "Other", false, verifyT0)
	for i := range 100 {
		if err := other.Revoke(packet.KeySuperseded, "", verifytest.Config(verifyT0.Add(time.Duration(i+1)*time.Minute), false)); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name string
		// publish revokes k and puts what each source has in vr; the
		// release's KEYS holds clean, k before that, unless it's changed.
		publish func(k *openpgp.Entity, vr *verifyRun)
	}{
		{"1,100 made-up subkeys in KEYS", func(k *openpgp.Entity, vr *verifyRun) {
			padded := *k
			padded.Subkeys = nil
			for i := range 1100 {
				pk := *junk
				pk.CreationTime = verifyT0.Add(time.Duration(i) * time.Second)
				var b bytes.Buffer
				write(&b, &pk)
				p, err := packet.Read(&b)
				if err != nil {
					t.Fatal(err)
				}
				padded.Subkeys = append(padded.Subkeys, openpgp.Subkey{Primary: &padded, PublicKey: p.(*packet.PublicKey)})
			}
			padded.Subkeys = append(padded.Subkeys, k.Subkeys...)
			var keys, served bytes.Buffer
			write(&keys, &padded)
			vr.assets[2].Data = keys.Bytes()
			sub := verifytest.SigningSubkey(t, k)
			if err := sub.Revoke(packet.KeyCompromised, "", revokedAt); err != nil {
				t.Fatal(err)
			}
			nameless := *k
			nameless.Identities = nil
			write(&served, &nameless)
			vr.keyServer[byFpr(k.PrimaryKey)] = served.Bytes()
			vr.keyServer[byFpr(sub.PublicKey)] = served.Bytes()
		}},
		{"after another key's 100 revocations at the link", func(k *openpgp.Entity, vr *verifyRun) {
			if err := k.Revoke(packet.KeyCompromised, "", revokedAt); err != nil {
				t.Fatal(err)
			}
			var b bytes.Buffer
			write(&b, other)
			write(&b, k.Revocations[0].Packet)
			vr.link, vr.keyServer["/KEYS"] = "/KEYS", b.Bytes()
		}},
		{"a certificate armored as a signature at the link", func(k *openpgp.Entity, vr *verifyRun) {
			if err := k.Revoke(packet.KeyCompromised, "", revokedAt); err != nil {
				t.Fatal(err)
			}
			var b bytes.Buffer
			w, err := armor.Encode(&b, "PGP SIGNATURE", nil)
			if err != nil {
				t.Fatal(err)
			}
			write(w, k.Revocations[0].Packet)
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			vr.link, vr.keyServer["/revoked.asc"] = "/revoked.asc", b.Bytes()
		}},
		{"keys.openpgp.org without the subkey that signed", func(k *openpgp.Entity, vr *verifyRun) {
			if err := k.Revoke(packet.KeyCompromised, "", revokedAt); err != nil {
				t.Fatal(err)
			}
			old := *k
			old.Subkeys = nil
			vr.keyServer[byFpr(k.PrimaryKey)] = verifytest.Public(t, &old)
		}},
	}
	for _, tt := range tests {
		for _, declined := range []bool{false, true} {
			k := verifytest.NewKey(t, "App", false, verifyT0)
			sig := verifytest.Sign(t, k, program, verifytest.SignOptions{At: verifyT0.Add(time.Hour), Armor: true})
			vr := verifyRun{assets: []githubtest.Asset{file,
				{ID: 101, Name: file.Name + ".asc", Data: sig},
				{ID: 102, Name: "KEYS", Data: verifytest.Public(t, k)},
			}, keyServer: map[string][]byte{}, person: declined}
			if declined {
				vr.declined = k.PrimaryKey.Fingerprint
			}
			tt.publish(k, &vr)
			v, err := vr.run(t)
			if err != nil || v.Verdict.Action != verify.Block || !strings.Contains(v.Verdict.Label, "compromised") {
				t.Errorf("Verify(%s, declined before %v) = %v %q, %v; want blocked, compromised\ndetails %q", tt.name, declined, v.Verdict.Action, v.Verdict.Label, err, v.Details)
			}
		}
	}
}

// TestVerifyLargerThanListed checks that a small file that downloads
// larger than GitHub listed it fails the check: a failed download, never
// a file over the limit that counts as none.
func TestVerifyLargerThanListed(t *testing.T) {
	vr := verifyRun{assets: []githubtest.Asset{
		{ID: 100, Name: "app-1.0-x86_64.AppImage", Data: []byte("app 1.0")},
		{ID: 101, Name: "SHA256SUMS", Data: []byte(strings.Repeat("0", 64) + "  app-1.0-x86_64.AppImage\n")},
	}, shrink: "SHA256SUMS"}
	if v, err := vr.run(t); !errors.Is(err, fetch.ErrLargerThanDeclared) {
		t.Errorf("Verify(SHA256SUMS larger than listed) = %v %q, %v; want %v", v.Verdict.Action, v.Verdict.Label, err, fetch.ErrLargerThanDeclared)
	}
}
