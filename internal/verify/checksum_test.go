package verify

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestHashFile(t *testing.T) {
	data := []byte("a program")
	path := filepath.Join(t.TempDir(), "download")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := HashFile(t.Context(), path)
	if err != nil || got != HashBytes(data) {
		t.Errorf("HashFile() = %x, %v; want %x", got.SHA256, err, HashBytes(data).SHA256)
	}

	stop := errors.New("stopped")
	ctx, cancel := context.WithCancelCause(t.Context())
	cancel(stop)
	if _, err := HashFile(ctx, path); !errors.Is(err, stop) {
		t.Errorf("HashFile() stopped = %v, want the stop's cause", err)
	}
	if _, err := HashFile(t.Context(), filepath.Join(t.TempDir(), "nosuch")); err == nil {
		t.Error("HashFile() of a missing file succeeded")
	}
}

func TestCheckDigest(t *testing.T) {
	h := HashBytes([]byte("app"))
	s256, s512 := hex.EncodeToString(h.SHA256[:]), hex.EncodeToString(h.SHA512[:])
	other := HashBytes([]byte("other"))
	tests := []struct {
		digest string
		want   Outcome
	}{
		{"", Absent},
		{"sha256:" + s256, Passed},
		{"sha256:" + strings.ToUpper(s256), Passed},
		{"sha512:" + s512, Passed},
		{"sha256:" + hex.EncodeToString(other.SHA256[:]), Failed},
		{"sha256:" + s256[:62], Failed},       // too short
		{"sha256:" + s512, Failed},            // a SHA-512 called SHA-256
		{"sha256:" + s256[:63] + "g", Failed}, // not hex
		{"sha256", Failed},
		{"md5:0123", Absent}, // a kind relup doesn't know
	}
	for _, tt := range tests {
		if got := CheckDigest(tt.digest, h); got.Outcome != tt.want || got.Reason == "" {
			t.Errorf("CheckDigest(%q) = %+v, want %v with a reason", tt.digest, got, tt.want)
		}
	}
}

func readList(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "checksums", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// sumIn returns the hash a list gives for name, read without the parser.
func sumIn(t *testing.T, list []byte, name string) []byte {
	t.Helper()
	for line := range strings.Lines(string(list)) {
		if f := strings.Fields(line); len(f) == 2 && f[1] == name {
			sum, err := hex.DecodeString(f[0])
			if err != nil {
				t.Fatal(err)
			}
			return sum
		}
	}
	t.Fatalf("%s isn't listed", name)
	return nil
}

// TestParseChecksumsReal reads the lists of real releases (captured
// 2026-12-15): every line is an entry, with the hash's length deciding its
// kind.
func TestParseChecksumsReal(t *testing.T) {
	tests := []struct {
		file    string
		entries int
		size    int
	}{
		{"chezmoi-v2.75.0_chezmoi_2.75.0_checksums.txt", 107, 32},
		{"drawio-v32.8.8_Files-SHA256-Hashes.txt", 28, 32},
		{"fastfetch-2.72.0_SHA256SUMS.txt", 63, 32},
		{"fastfetch-2.72.0_SHA512SUMS.txt", 63, 64},
		{"keepassxc-2.8.0_KeePassXC-2.8.0-1-x86_64.AppImage.DIGEST", 1, 32},
		{"ripgrep-16.0.0_ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz.sha256", 1, 32},
		{"wezterm-20240203-110809-5046fc22_WezTerm-20240203-110809-5046fc22-Ubuntu20.04.AppImage.sha256", 1, 32},
	}
	for _, tt := range tests {
		entries, err := ParseChecksums(readList(t, tt.file))
		if err != nil || len(entries) != tt.entries {
			t.Errorf("ParseChecksums(%s) = %d entries, %v; want %d", tt.file, len(entries), err, tt.entries)
			continue
		}
		for _, e := range entries {
			if len(e.Sum) != tt.size || e.Name == "" {
				t.Errorf("ParseChecksums(%s) gave %q with a %d-byte hash, want %d", tt.file, e.Name, len(e.Sum), tt.size)
			}
		}
	}
}

func TestParseChecksums(t *testing.T) {
	s256 := strings.Repeat("ab", 32)
	s512 := strings.Repeat("cd", 64)
	sum := func(s string) []byte { b, _ := hex.DecodeString(s); return b }
	tests := []struct {
		name string
		list string
		want []Entry
	}{
		{"two spaces", s256 + "  app.tar.gz\n", []Entry{{"app.tar.gz", sum(s256)}}},
		{"binary marker", s256 + " *app.tar.gz\n", []Entry{{"app.tar.gz", sum(s256)}}},
		{"SHA-512", s512 + "  app\n", []Entry{{"app", sum(s512)}}},
		{"CRLF", s256 + "  app\r\n" + s256 + "  b\r\n", []Entry{{"app", sum(s256)}, {"b", sum(s256)}}},
		{"no final newline", s256 + "  app", []Entry{{"app", sum(s256)}}},
		{"a folder", s256 + "  ./dist/app\n", []Entry{{"app", sum(s256)}}},
		{"a hash alone", s256 + "\n", []Entry{{"", sum(s256)}}},
		{"BSD", "SHA256 (app.tar.gz) = " + s256 + "\nSHA512 (app (1).zip) = " + s512 + "\n",
			[]Entry{{"app.tar.gz", sum(s256)}, {"app (1).zip", sum(s512)}}},
		{"BSD with the wrong length", "SHA256 (app) = " + s512 + "\n", nil},
		{"escaped", `\` + s256 + `  a\\b\nc` + "\n", []Entry{{"a\\b\nc", sum(s256)}}},
		{"a bad escape", `\` + s256 + `  a\x` + "\n", nil},
		{"MD5 and SHA-1 skipped", strings.Repeat("a", 32) + "  app\n" + strings.Repeat("a", 40) + "  app\n", nil},
		{"MD5 in BSD form skipped", "MD5 (app) = " + strings.Repeat("a", 32) + "\n", nil},
		{"comments and blanks", "# sums\n\n   \n" + s256 + "  app\n", []Entry{{"app", sum(s256)}}},
		{"one space", s256 + " app\n", nil},
		{"not hex", strings.Repeat("zz", 32) + "  app\n", nil},
		{"trailing spaces: a hash alone", s256 + "  \n", []Entry{{"", sum(s256)}}},
		{"a name of only a folder", s256 + "  ../\n", nil},
	}
	for _, tt := range tests {
		got, err := ParseChecksums([]byte(tt.list))
		if err != nil {
			t.Errorf("ParseChecksums(%s) returned error %v", tt.name, err)
			continue
		}
		if diff := cmp.Diff(tt.want, got); diff != "" {
			t.Errorf("ParseChecksums(%s) mismatch (-want +got):\n%s", tt.name, diff)
		}
	}
}

func TestParseChecksumsClearsigned(t *testing.T) {
	list := "\n-----BEGIN PGP SIGNED MESSAGE-----\nHash: SHA256\n\n" + strings.Repeat("ab", 32) + "  app\n"
	if _, err := ParseChecksums([]byte(list)); !errors.Is(err, ErrClearsigned) {
		t.Errorf("ParseChecksums(a clearsigned list) = %v, want ErrClearsigned", err)
	}
}

func TestCheckLists(t *testing.T) {
	const file = "fastfetch-linux-amd64.rpm"
	l256 := List{"SHA256SUMS.txt", readList(t, "fastfetch-2.72.0_SHA256SUMS.txt")}
	l512 := List{"SHA512SUMS.txt", readList(t, "fastfetch-2.72.0_SHA512SUMS.txt")}
	var h Hashes
	copy(h.SHA256[:], sumIn(t, l256.Data, file))
	copy(h.SHA512[:], sumIn(t, l512.Data, file))
	wrong256 := h
	wrong256.SHA256[0] ^= 1
	wrong512 := h
	wrong512.SHA512[0] ^= 1

	bare := List{"app.tar.gz.sha256", []byte(hex.EncodeToString(h.SHA256[:]) + "\n")}
	twice := List{"SUMS", []byte(hex.EncodeToString(h.SHA256[:]) + "  " + file + "\n" + strings.Repeat("00", 32) + "  " + file + "\n")}

	tests := []struct {
		name  string
		lists []List
		file  string
		h     Hashes
		want  Outcome
	}{
		{"both lists match", []List{l256, l512}, file, h, Passed},
		{"SHA-256 doesn't match", []List{l256, l512}, file, wrong256, Failed},
		{"SHA-512 doesn't match", []List{l256, l512}, file, wrong512, Failed},
		{"no list names the file", []List{l256}, "nosuch.rpm", h, Absent},
		{"no lists", nil, file, h, Absent},
		{"listed twice, differently", []List{twice}, file, h, Failed},
		{"a hash alone, in the file's own list", []List{bare}, "app.tar.gz", h, Passed},
		{"a hash alone, in another file's list", []List{bare}, "app.zip", h, Absent},
		{"a hash alone, in a release-wide list", []List{{"SHA256SUMS", bare.Data}}, "app.tar.gz", h, Absent},
		{"a list that can't be read", []List{l256, {"SHA256SUMS.asc", []byte("-----BEGIN PGP SIGNED MESSAGE-----\n")}}, file, h, Failed},
	}
	for _, tt := range tests {
		got := CheckLists(tt.lists, tt.file, tt.h)
		if got.Outcome != tt.want || got.Reason == "" {
			t.Errorf("CheckLists(%s) = %+v, want %v with a reason", tt.name, got, tt.want)
		}
	}
	if got := CheckLists([]List{l256, l512}, file, h); got.Reason != "checksum list: SHA256SUMS.txt, SHA512SUMS.txt matches" {
		t.Errorf("CheckLists() reason = %q, naming both lists", got.Reason)
	}
}

func TestChecksumLists(t *testing.T) {
	tests := []struct {
		name  string
		names []string
		file  string
		want  []string
	}{
		{
			"fastfetch",
			[]string{"fastfetch-linux-amd64.rpm", "fastfetch-linux-aarch64.rpm", "SHA256SUMS.txt", "SHA512SUMS.txt"},
			"fastfetch-linux-amd64.rpm",
			[]string{"SHA256SUMS.txt", "SHA512SUMS.txt"},
		},
		{
			"ripgrep: only the file's own list",
			[]string{
				"ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz", "ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz.sha256",
				"ripgrep-16.0.0-x86_64-unknown-linux-gnu.tar.gz", "ripgrep-16.0.0-x86_64-unknown-linux-gnu.tar.gz.sha256",
			},
			"ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz",
			[]string{"ripgrep-16.0.0-x86_64-unknown-linux-musl.tar.gz.sha256"},
		},
		{
			"KeePassXC",
			[]string{"KeePassXC-2.8.0-1-x86_64.AppImage", "KeePassXC-2.8.0-1-x86_64.AppImage.DIGEST", "KeePassXC-2.8.0-1-x86_64.AppImage.sig", "KeePassXC-2.8.0-1-x86_64.AppImage.zsync.DIGEST"},
			"KeePassXC-2.8.0-1-x86_64.AppImage",
			[]string{"KeePassXC-2.8.0-1-x86_64.AppImage.DIGEST"},
		},
		{
			"chezmoi and drawio",
			[]string{"chezmoi_2.75.0_checksums.txt", "chezmoi_2.75.0_checksums.txt.sigstore.json", "Files-SHA256-Hashes.txt", "chezmoi-linux-amd64"},
			"chezmoi-linux-amd64",
			[]string{"chezmoi_2.75.0_checksums.txt", "Files-SHA256-Hashes.txt"},
		},
		{
			"signatures and other files' lists left out",
			[]string{"app", "SHA256SUMS", "SHA256SUMS.asc", "SHA256SUMS.sig", "other.sha256sum", "other.sha512", "app.md5", "app.sha1"},
			"app",
			[]string{"SHA256SUMS"},
		},
	}
	for _, tt := range tests {
		if diff := cmp.Diff(tt.want, ChecksumLists(tt.names, tt.file)); diff != "" {
			t.Errorf("ChecksumLists(%s) mismatch (-want +got):\n%s", tt.name, diff)
		}
	}
}

// FuzzParseChecksums checks that any input parses without a crash into
// entries relup can use: a SHA-256 or SHA-512 hash, and a plain name or
// none.
func FuzzParseChecksums(f *testing.F) {
	for _, name := range []string{"fastfetch-2.72.0_SHA512SUMS.txt", "keepassxc-2.8.0_KeePassXC-2.8.0-1-x86_64.AppImage.DIGEST"} {
		data, err := os.ReadFile(filepath.Join("testdata", "checksums", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Add([]byte("SHA256 (a) = " + strings.Repeat("ab", 32) + "\n\\" + strings.Repeat("ab", 32) + "  a\\nb\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		entries, err := ParseChecksums(data)
		if err != nil {
			return
		}
		for _, e := range entries {
			if len(e.Sum) != 32 && len(e.Sum) != 64 {
				t.Errorf("an entry with a %d-byte hash", len(e.Sum))
			}
			if strings.Contains(e.Name, "/") || e.Name == "." || e.Name == ".." {
				t.Errorf("an entry named %q", e.Name)
			}
		}
	})
}
