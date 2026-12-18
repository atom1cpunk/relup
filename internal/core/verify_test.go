package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
	floor   time.Time
	person  bool
	missing string // a file listed in the release but gone from GitHub
}

func (vr verifyRun) run(t *testing.T) (Verification, error) {
	t.Helper()
	s := githubtest.NewServer(t)
	repo := githubtest.Repo{ID: 1, Owner: "o", Name: "app", Releases: []githubtest.Release{{
		ID: 10, TagName: "v1.0", PublishedAt: verifyT0.Add(2 * time.Hour), Assets: vr.assets,
	}}}
	s.AddRepo(repo)
	host := func(addr string) string { u, _ := url.Parse(addr); return u.Host }
	f := fetch.New(fetch.Options{
		Hosts:   fetch.Hosts{API: host(s.URL), Downloads: []string{host(s.AssetsURL)}},
		RootCAs: s.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs,
	})
	session := github.NewSession(f, store.NewCache(t.TempDir()), time.Now(), 0)
	releases, _, _, err := session.Releases(t.Context(), 1, 1)
	if err != nil || len(releases) != 1 {
		t.Fatalf("Releases() = %v, %v", releases, err)
	}
	rel := releases[0]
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
	if vr.key != nil {
		req.Program.TrustedKey = verify.Fingerprint(vr.key.PrimaryKey.Fingerprint)
		req.Program.KeyFrom = "release"
		req.StoredKey, err = verify.SerializeKey(vr.key)
		if err != nil {
			t.Fatal(err)
		}
	}
	return Verify(t.Context(), session, f, lock, dirs, req, verifyT0.Add(24*time.Hour))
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
