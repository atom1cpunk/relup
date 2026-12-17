package core

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
	"github.com/google/go-cmp/cmp"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/verify"
	"github.com/atom1cpunk/relup/internal/verify/verifytest"
)

func TestKeySources(t *testing.T) {
	tests := []struct {
		p    store.Program
		want []verify.KeySource
	}{
		{store.Program{KeyFrom: "keyserver"}, []verify.KeySource{{Kind: verify.FromKeyServer}}},
		{store.Program{KeyFrom: "link", KeyLink: "https://example.org/key.asc"}, []verify.KeySource{{Kind: verify.FromLink, Link: "https://example.org/key.asc"}}},
		{store.Program{KeyFrom: "release"}, nil},
	}
	for _, tt := range tests {
		if diff := cmp.Diff(tt.want, KeySources(tt.p)); diff != "" {
			t.Errorf("KeySources(%+v) mismatch (-want +got):\n%s", tt.p, diff)
		}
	}
}

func armored(t *testing.T, key *openpgp.Entity) []byte {
	t.Helper()
	data, err := verify.SerializeKey(key)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	a, err := armor.Encode(&buf, "PGP PUBLIC KEY BLOCK", nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = a.Write(data)
	_ = a.Close()
	return buf.Bytes()
}

// TestRefreshKey checks that a revocation from the keyserver is saved in
// state.json at once (before any install), that a failed source leaves
// the key as it was ("key not refreshed"), and that a stored key that
// isn't the trusted one is refused.
func TestRefreshKey(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	stored, err := verify.SerializeKey(key)
	if err != nil {
		t.Fatal(err)
	}
	if err := key.Revoke(packet.KeyCompromised, "stolen", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	fpr := verify.Fingerprint(key.PrimaryKey.Fingerprint)
	revoked := armored(t, key)
	up := true
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up || r.URL.Path != "/vks/v1/by-fingerprint/"+fpr {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(revoked)
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	f := fetch.New(fetch.Options{Hosts: fetch.Hosts{KeyServer: u.Host}, RootCAs: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs})

	dirs, err := store.XDGDirs(func(string) string { return "" }, t.TempDir(), "relup")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), dirs.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()
	p := store.Program{Name: "app", TrustedKey: fpr, KeyFrom: "keyserver"}

	// The keyserver is down: the stored key, not refreshed, nothing saved.
	up = false
	got, r, err := RefreshKey(t.Context(), f, lock, dirs, p, stored, nil)
	if err != nil || got == nil || r.Refreshed || r.Changed || len(verify.Revocations(got)) != 0 {
		t.Errorf("RefreshKey(keyserver down) = %v, %+v, %v; want the stored key, not refreshed", got, r, err)
	}
	if s, status, _ := store.LoadState(dirs); status != store.Missing {
		t.Errorf("after a failed refresh, state.json = %+v, %v; want not written", s, status)
	}

	// Up again: the revocation is merged and saved at once.
	up = true
	got, r, err = RefreshKey(t.Context(), f, lock, dirs, p, stored, nil)
	if err != nil || !r.Refreshed || !r.Changed || len(verify.Revocations(got)) != 1 {
		t.Fatalf("RefreshKey() = %+v, %v; want the revocation picked up", r, err)
	}
	s, _, err := store.LoadState(dirs)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := verify.LoadTrusted(fpr, s.Program("app").Key)
	if err != nil || len(verify.Revocations(saved)) != 1 || !verify.Revocations(saved)[0].Compromised() {
		t.Errorf("the saved key = %v, %v; want it with the compromised revocation", saved, err)
	}

	// A key the release has, from no keyserver: merged too.
	p2 := store.Program{Name: "app2", TrustedKey: fpr, KeyFrom: "release"}
	if _, r, err := RefreshKey(t.Context(), f, lock, dirs, p2, stored, map[string][]byte{"KEYS": revoked}); err != nil || !r.Changed {
		t.Errorf("RefreshKey(from the release's key file) = %+v, %v; want the revocation", r, err)
	}

	other := verifytest.NewKey(t, "Other", false, t0)
	otherData, _ := verify.SerializeKey(other)
	if _, _, err := RefreshKey(t.Context(), f, lock, dirs, p, otherData, nil); err == nil {
		t.Errorf("RefreshKey(a stored key that isn't the trusted one) succeeded")
	}
}

// TestRefreshKeyStopped checks that a revocation merged from the
// keyserver is saved even when Ctrl-C stops the refresh during the next
// source, the user's link (review of S3.4).
func TestRefreshKeyStopped(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	stored, _ := verify.SerializeKey(key)
	if err := key.Revoke(packet.KeyCompromised, "", verifytest.Config(t0.Add(time.Hour), false)); err != nil {
		t.Fatal(err)
	}
	fpr := verify.Fingerprint(key.PrimaryKey.Fingerprint)
	revoked := armored(t, key)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/vks/v1/by-fingerprint/" + fpr:
			_, _ = w.Write(revoked)
		case "/slow.asc":
			cancel() // Ctrl-C while the link is fetched
			<-r.Context().Done()
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	f := fetch.New(fetch.Options{Hosts: fetch.Hosts{KeyServer: u.Host}, RootCAs: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs})
	dirs, err := store.XDGDirs(func(string) string { return "" }, t.TempDir(), "relup")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), dirs.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()
	p := store.Program{Name: "app", TrustedKey: fpr, KeyFrom: "keyserver", KeyLink: srv.URL + "/slow.asc"}

	if _, _, err := RefreshKey(ctx, f, lock, dirs, p, stored, nil); !errors.Is(err, context.Canceled) {
		t.Errorf("RefreshKey(stopped) = %v, want context.Canceled", err)
	}
	s, _, err := store.LoadState(dirs)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := verify.LoadTrusted(fpr, s.Program("app").Key)
	if err != nil || len(verify.Revocations(saved)) != 1 {
		t.Errorf("the saved key after a stop = %v, %v; want the keyserver's revocation kept", saved, err)
	}
}

// TestRefreshKeyOwnSource checks that only the source in key_from
// refreshes a key: the release's key files only a key from the release,
// whatever other sources it has, and none an unknown key_from (review of
// S3.4's fixes).
func TestRefreshKeyOwnSource(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	stored, _ := verify.SerializeKey(key)
	fpr := verify.Fingerprint(key.PrimaryKey.Fingerprint)
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	f := fetch.New(fetch.Options{RootCAs: srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs})
	dirs, err := store.XDGDirs(func(string) string { return "" }, t.TempDir(), "relup")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), dirs.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()
	release := map[string][]byte{"KEYS": armored(t, key)}

	tests := []struct {
		name string
		p    store.Program
		want bool
	}{
		{"a key from the release, its link gone", store.Program{KeyFrom: "release", KeyLink: srv.URL + "/gone.asc"}, true},
		{"a key from a link no longer set", store.Program{KeyFrom: "link"}, false},
		{"a key from a link that's gone", store.Program{KeyFrom: "link", KeyLink: srv.URL + "/gone.asc"}, false},
		{"a key from somewhere relup doesn't know", store.Program{KeyFrom: "elsewhere"}, false},
	}
	for _, tt := range tests {
		tt.p.Name, tt.p.TrustedKey = "app", fpr
		if _, r, err := RefreshKey(t.Context(), f, lock, dirs, tt.p, stored, release); err != nil || r.Refreshed != tt.want {
			t.Errorf("RefreshKey(%s, the release has it) = %+v, %v; want refreshed %v", tt.name, r, err, tt.want)
		}
	}
}
