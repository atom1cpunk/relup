package verify

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"

	"github.com/atom1cpunk/relup/internal/verify/verifytest"
)

// TestGather checks how a release's signature files and checksum lists are
// joined to the program file: signed lists, clearsigned lists under any
// name, a clearsigned ".asc" beside its plain list, and the files that
// can't be used.
func TestGather(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	data := []byte("app 1.0")
	path := filepath.Join(t.TempDir(), "download.tar.gz")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	const file = "app.tar.gz"
	sum := sha256.Sum256(data)
	list := []byte(hex.EncodeToString(sum[:]) + "  " + file + "\n")
	wrong := []byte(strings.Repeat("0", 64) + "  " + file + "\n")
	sign := func(b []byte) []byte { return verifytest.Sign(t, key, b, verifytest.SignOptions{At: t0, Armor: true}) }
	clear := verifytest.Clearsign(t, key, list, t0)
	broken := []byte("-----BEGIN PGP SIGNED MESSAGE-----\nnot a message\n")
	base := func() Files {
		return Files{File: file, Path: path, Hashes: HashBytes(data), Uploaded: t0, Published: t0}
	}

	type want struct {
		lists    Outcome
		covering []SigResult // in order
		signed   []string    // each covering signature's File, then Signed
		note     string      // part of one note
	}
	tests := []struct {
		name string
		f    func() Files
		want want
	}{
		{"the file's own signature", func() Files {
			f := base()
			f.Signatures = []Download{{Name: file + ".asc", Signed: file, Data: sign(data)}}
			return f
		}, want{Absent, []SigResult{SigGood}, []string{file + ".asc", file}, ""}},
		{"a bad signature of the file", func() Files {
			f := base()
			f.Signatures = []Download{{Name: file + ".asc", Signed: file, Data: sign([]byte("changed"))}}
			return f
		}, want{Absent, []SigResult{SigBad}, []string{file + ".asc", file}, ""}},
		{"a signed list", func() Files {
			f := base()
			f.Lists = []Download{{Name: "SHA256SUMS", Data: list}}
			f.Signatures = []Download{{Name: "SHA256SUMS.asc", Signed: "SHA256SUMS", Data: sign(list)}}
			return f
		}, want{Passed, []SigResult{SigGood}, []string{"SHA256SUMS.asc", "SHA256SUMS"}, ""}},
		{"a list that doesn't match", func() Files {
			f := base()
			f.Lists = []Download{{Name: "SHA256SUMS", Data: wrong}}
			f.Signatures = []Download{{Name: "SHA256SUMS.asc", Signed: "SHA256SUMS", Data: sign(wrong)}}
			return f
		}, want{Failed, nil, nil, ""}},
		{"a clearsigned list, whatever its name", func() Files {
			f := base()
			f.Lists = []Download{{Name: "SHA256SUMS", Data: clear}}
			return f
		}, want{Passed, []SigResult{SigGood}, []string{"SHA256SUMS", "SHA256SUMS"}, ""}},
		{"a clearsigned .asc beside its plain list", func() Files {
			f := base()
			f.Lists = []Download{{Name: "sha256sum.txt", Data: list}}
			f.Signatures = []Download{{Name: "sha256sum.txt.asc", Signed: "sha256sum.txt", Data: clear}}
			return f
		}, want{Passed, []SigResult{SigGood}, []string{"sha256sum.txt.asc", "sha256sum.txt.asc"}, ""}},
		{"a clearsigned list named as one", func() Files {
			f := base()
			f.Signatures = []Download{{Name: "sha256sum.txt.asc", Data: clear}}
			return f
		}, want{Passed, []SigResult{SigGood}, []string{"sha256sum.txt.asc", "sha256sum.txt.asc"}, ""}},
		{"a file named as a clearsigned list that isn't one", func() Files {
			f := base()
			f.Signatures = []Download{{Name: "sha256sum.txt.asc", Data: list}}
			return f
		}, want{Absent, nil, nil, "not a clearsigned list"}},
		{"a list that looks clearsigned but can't be read", func() Files {
			f := base()
			f.Lists = []Download{{Name: "SHA256SUMS", Data: slices.Concat(list, broken)}}
			return f
		}, want{Absent, nil, nil, "clearsigned list relup can't read"}},
		{"a signature file that looks clearsigned but can't be read", func() Files {
			f := base()
			f.Lists = []Download{{Name: "sha256sum.txt", Data: list}}
			f.Signatures = []Download{{Name: "sha256sum.txt.asc", Signed: "sha256sum.txt", Data: broken}}
			return f
		}, want{Passed, nil, nil, "clearsigned list relup can't read"}},
		{"a list clearsigned twice", func() Files {
			f := base()
			f.Lists = []Download{{Name: "SHA256SUMS", Data: verifytest.Clearsign(t, key, clear, t0)}}
			return f
		}, want{Absent, nil, nil, "clearsigned twice"}},
		{"a minisign signature", func() Files {
			f := base()
			f.Signatures = []Download{{Name: file + ".sig", Signed: file, Data: []byte("untrusted comment: signature from minisign secret key\nRWQf6LRCGA9i5\n")}}
			return f
		}, want{Absent, nil, nil, "not an OpenPGP signature"}},
		{"a signature of a list not downloaded", func() Files {
			f := base()
			f.Signatures = []Download{{Name: "SHA256SUMS.asc", Signed: "SHA256SUMS", Data: sign(list)}}
			return f
		}, want{Absent, nil, nil, "wasn't downloaded"}},
	}
	for _, tt := range tests {
		got, err := Gather(t.Context(), openpgp.EntityList{key}, tt.f(), t0.Add(time.Hour))
		if err != nil {
			t.Errorf("Gather(%s) = %v", tt.name, err)
			continue
		}
		var results []SigResult
		var signed []string
		for _, s := range got.Covering {
			results = append(results, s.Result)
			signed = append(signed, s.File, s.Signed)
		}
		hasNote := tt.want.note == "" || slices.ContainsFunc(got.Notes, func(n string) bool { return strings.Contains(n, tt.want.note) })
		if got.Lists.Outcome != tt.want.lists || !slices.Equal(results, tt.want.covering) || !slices.Equal(signed, tt.want.signed) || !hasNote {
			t.Errorf("Gather(%s) = lists %v, covering %v %q, notes %q; want lists %v, covering %v %q, a note with %q",
				tt.name, got.Lists.Outcome, results, signed, got.Notes, tt.want.lists, tt.want.covering, tt.want.signed, tt.want.note)
		}
	}
}

// TestGatherReleased checks the release's date: the latest of the
// publication time and every downloaded file's upload time, used or not,
// and unknown when any is missing.
func TestGatherReleased(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	f := Files{File: "app", Path: filepath.Join(t.TempDir(), "x"), Published: t0, Uploaded: t0.Add(time.Hour),
		Lists:      []Download{{Name: "SHA256SUMS", Data: []byte("nothing for app\n"), Uploaded: t0.Add(3 * time.Hour)}},
		Signatures: []Download{{Name: "other.sig", Signed: "nowhere", Uploaded: t0.Add(2 * time.Hour)}},
	}
	got, err := Gather(t.Context(), nil, f, t0.Add(4*time.Hour))
	if err != nil || !got.Released.Equal(t0.Add(3*time.Hour)) {
		t.Errorf("Gather(a list uploaded 3h after publishing, naming nothing) Released = %v, %v; want %v", got.Released, err, t0.Add(3*time.Hour))
	}
	f.Signatures[0].Uploaded = time.Time{}
	if got, _ := Gather(t.Context(), nil, f, t0.Add(4*time.Hour)); !got.Released.IsZero() {
		t.Errorf("Gather(a signature file with no upload time) Released = %v, want unknown", got.Released)
	}
}

// TestGatherStops checks that a stop (Ctrl-C) ends the checks with an
// error, never a result with checks left out.
func TestGatherStops(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	data := []byte("app 1.0")
	path := filepath.Join(t.TempDir(), "x")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	f := Files{File: "app", Path: path, Hashes: HashBytes(data), Published: t0, Uploaded: t0,
		Signatures: []Download{{Name: "app.asc", Signed: "app", Data: verifytest.Sign(t, key, data, verifytest.SignOptions{At: t0})}},
	}
	if _, err := Gather(ctx, openpgp.EntityList{key}, f, t0.Add(time.Hour)); err == nil {
		t.Errorf("Gather(stopped) = nil error, want the stop")
	}
}

// TestGatherUnreadable checks that a program file that can't be read for
// its signature check is an error, never a result without that check.
func TestGatherUnreadable(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	key := verifytest.NewKey(t, "App", false, t0)
	data := []byte("app 1.0")
	dir := t.TempDir()
	for _, path := range []string{filepath.Join(dir, "gone"), dir} { // missing; a folder, which opens but can't be read
		f := Files{File: "app", Path: path, Hashes: HashBytes(data), Published: t0, Uploaded: t0, Digest: digestOf(data),
			Signatures: []Download{{Name: "app.asc", Signed: "app", Data: verifytest.Sign(t, key, data, verifytest.SignOptions{At: t0})}},
		}
		if got, err := Gather(t.Context(), openpgp.EntityList{key}, f, t0.Add(time.Hour)); err == nil {
			t.Errorf("Gather(program file %s) = %+v, nil error; want an error", path, got)
		}
	}
}

// digestOf is GitHub's digest of data.
func digestOf(data []byte) string {
	h := HashBytes(data).SHA256
	return "sha256:" + hex.EncodeToString(h[:])
}
