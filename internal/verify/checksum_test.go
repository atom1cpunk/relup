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
	e := func(p, name, s string) Entry { return Entry{Path: p, Name: name, Sum: sum(s)} }
	tests := []struct {
		name string
		list string
		want []Entry
	}{
		{"two spaces", s256 + "  app.tar.gz\n", []Entry{e("app.tar.gz", "app.tar.gz", s256)}},
		{"binary marker", s256 + " *app.tar.gz\n", []Entry{e("app.tar.gz", "app.tar.gz", s256)}},
		{"SHA-512", s512 + "  app\n", []Entry{e("app", "app", s512)}},
		{"CRLF", s256 + "  app\r\n" + s256 + "  b\r\n", []Entry{e("app", "app", s256), e("b", "b", s256)}},
		{"no final newline", s256 + "  app", []Entry{e("app", "app", s256)}},
		{"a byte order mark", "\uFEFF" + s256 + "  app\n", []Entry{e("app", "app", s256)}},
		{"a byte order mark mid-file (lists joined)", s256 + "  a\n\uFEFF" + s512 + "  app\n", []Entry{e("a", "a", s256), e("app", "app", s512)}},
		{"a folder", s256 + "  ./dist/app\n", []Entry{e("dist/app", "app", s256)}},
		{"a hash alone", s256 + "\n", []Entry{{Sum: sum(s256)}}},
		{"trailing spaces: a hash alone", s256 + "  \n", []Entry{{Sum: sum(s256)}}},
		{"BSD", "SHA256 (app.tar.gz) = " + s256 + "\nSHA512 (app (1).zip) = " + s512 + "\n",
			[]Entry{e("app.tar.gz", "app.tar.gz", s256), e("app (1).zip", "app (1).zip", s512)}},
		{"BSD with the wrong length", "SHA256 (app) = " + s512 + "\n", nil},
		{"BLAKE2 in BSD form skipped", "BLAKE2b (app) = " + s512 + "\n", nil},
		{"escaped", `\` + s256 + `  a\\b\nc` + "\n", []Entry{e("a\\b\nc", "a\\b\nc", s256)}},
		{"a bad escape", `\` + s256 + `  a\x` + "\n", nil},
		{"MD5 and SHA-1 skipped", strings.Repeat("a", 32) + "  app\n" + strings.Repeat("a", 40) + "  app\n", nil},
		{"MD5 in BSD form skipped", "MD5 (app) = " + strings.Repeat("a", 32) + "\n", nil},
		{"comments and blanks", "# sums\n\n   \n" + s256 + "  app\n", []Entry{e("app", "app", s256)}},
		{"one space", s256 + " app\n", []Entry{e("app", "app", s256)}},
		{"a tab", s256 + "\tapp\n", []Entry{e("app", "app", s256)}},
		{"OpenSSL", "SHA256(app.tar.gz)= " + s256 + "\nSHA2-512(app (1).zip)= " + s512 + "\n",
			[]Entry{e("app.tar.gz", "app.tar.gz", s256), e("app (1).zip", "app (1).zip", s512)}},
		{"OpenSSL with the wrong length", "SHA2-256(app)= " + s512 + "\n", nil},
		{"standard input: a hash alone", s256 + "  -\nSHA256 (-) = " + s256 + "\n", []Entry{{Sum: sum(s256)}, {Sum: sum(s256)}}},
		{"not hex", strings.Repeat("zz", 32) + "  app\n", nil},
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

// TestParseChecksumsClearsigned checks that a clearsigned message anywhere
// in a list refuses the whole list: lines before or after the signed text
// must never count (6a.2).
func TestParseChecksumsClearsigned(t *testing.T) {
	line := strings.Repeat("ab", 32) + "  app\n"
	signed := "-----BEGIN PGP SIGNED MESSAGE-----\nHash: SHA256\n\n" + line
	for name, list := range map[string]string{
		"at the start":            "\n" + signed,
		"after a byte order mark": "\uFEFF" + signed,
		"after a line of text":    line + signed,
		"indented":                "  " + signed,
	} {
		if _, err := ParseChecksums([]byte(list)); !errors.Is(err, ErrClearsigned) {
			t.Errorf("ParseChecksums(clearsigned, %s) = %v, want ErrClearsigned", name, err)
		}
	}
}

func TestListKind(t *testing.T) {
	const file = "app.tar.gz"
	tests := []struct {
		name  string
		size  int
		other bool
	}{
		{"SHA256SUMS", 32, false},
		{"SHA256SUMS.asc", 32, false},
		{"SHASUMS256.txt", 32, false},
		{"checksums.sha256", 32, false},
		{"sha512sum", 64, false},
		{"Files-SHA256-Hashes.txt", 32, false},
		{"SHA512SUMS.txt", 64, false},
		{"checksums.txt", 0, false},
		{"app.DIGEST", 0, false},
		{"b2sums.txt", 0, true},
		{"B3SUMS", 0, true},
		{"app.tar.gz.blake3", 0, true},
		{"SHA3-256SUMS", 0, true},
		{"sha384sums", 0, true},
		{"MD5SUMS", 0, true},
		{"SHA1SUMS", 0, true},
		{"web2-checksums.txt", 0, false},
		{"blake3-checksums.txt", 0, true},
		{"app.md5", 0, true},
		{"app.tar.gz.sha512", 64, false},
		{"app.tar.gz.SHA256.asc", 32, false},
		{"app.tar.gz.DIGEST", 0, false},
		// Only the part about the list counts, never the program's name,
		// version or commit (round 2 of the review).
		{"tool-1.0-b2.tar.gz.sha256", 32, false},
		{"b2-linux.sha256", 32, false},
		{"md5deep-4.4.tar.gz.sha256", 32, false},
		{"tool_1.0_b3_checksums.txt", 0, false},
		{"app_1.0.0-b2_checksums.txt", 0, false},
		{"blake-app-checksums.txt", 0, false},
		{"sha512tool_1.0_checksums.txt", 0, false},
		// Hashes relup doesn't use, named in other ways (round 3).
		{"checksums.b3", 0, true},
		{"hashes.b2", 0, true},
		{"checksums.b2.asc", 0, true},
		{"b3checksums.txt", 0, true},
		{"sha3256sums", 0, true},
		{"tool_1.0-b2_checksums.txt", 0, false},
	}
	for _, tt := range tests {
		f := file
		if strings.HasSuffix(tt.name, ".tar.gz.sha256") {
			f = strings.TrimSuffix(tt.name, ".sha256")
		}
		size, other := listKind(tt.name, f)
		if size != tt.size || other != tt.other {
			t.Errorf("listKind(%q) = %d, %v; want %d, %v", tt.name, size, other, tt.size, tt.other)
		}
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

	s256 := hex.EncodeToString(h.SHA256[:])
	zero := strings.Repeat("00", 32)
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
		{"standard input, in the file's own list", []List{{"app.tar.gz.sha256", []byte(s256 + "  -\n")}}, "app.tar.gz", h, Passed},
		{"standard input, in a release-wide list", []List{{"SHA256SUMS", []byte(s256 + "  -\n")}}, "app.tar.gz", h, Absent},
		{"a hash alone, in a release-wide list", []List{{"SHA256SUMS", bare.Data}}, "app.tar.gz", h, Absent},
		{"a clearsigned list is left to the signature check", []List{{"hashes.txt", []byte("-----BEGIN PGP SIGNED MESSAGE-----\n")}}, file, h, Absent},
		{"a clearsigned list beside a good one", []List{l256, {"SHA256SUMS", []byte("-----BEGIN PGP SIGNED MESSAGE-----\n")}}, file, h, Passed},
		{"a BLAKE3 list of 64 hex digits is skipped", []List{{"B3SUMS", []byte(strings.Repeat("00", 32) + "  " + file + "\n")}}, file, h, Absent},
		{"a BLAKE2 list of 128 hex digits is skipped", []List{l256, {"b2sums.txt", []byte(strings.Repeat("00", 64) + "  " + file + "\n")}}, file, h, Passed},
		{"a SHA-256 list's other lengths are skipped", []List{{"SHA256SUMS", []byte(strings.Repeat("00", 64) + "  " + file + "\n")}}, file, h, Absent},
		{"a file in one folder", []List{{"SUMS", []byte(s256 + "  linux-amd64/" + file + "\n")}}, file, h, Passed},
		{"the exact name beats folders", []List{{"SUMS", []byte(s256 + "  " + file + "\n" + zero + "  linux-arm64/" + file + "\n")}}, file, h, Passed},
		{"the exact name doesn't match", []List{{"SUMS", []byte(zero + "  " + file + "\n" + s256 + "  linux-amd64/" + file + "\n")}}, file, h, Failed},
		{"several folders, no exact name: unclear", []List{{"SUMS", []byte(s256 + "  linux-amd64/" + file + "\n" + zero + "  linux-arm64/" + file + "\n")}}, file, h, Absent},
		{"a file's own list, its name holding b2", []List{{"WezTerm-20240203-110809-b2e4f1a0-Ubuntu20.04.AppImage.sha256", []byte(s256 + "  WezTerm-20240203-110809-b2e4f1a0-Ubuntu20.04.AppImage\n")}}, "WezTerm-20240203-110809-b2e4f1a0-Ubuntu20.04.AppImage", h, Passed},
		{"a release-wide list, its project name holding sha512", []List{{"sha512tool_1.0_checksums.txt", []byte(s256 + "  " + file + "\n")}}, file, h, Passed},
		{"one folder listed twice, differently", []List{{"SUMS", []byte(s256 + "  dist/" + file + "\n" + zero + "  dist/" + file + "\n")}}, file, h, Failed},
	}
	for _, tt := range tests {
		got := CheckLists(tt.lists, tt.file, tt.h, nil)
		if got.Outcome != tt.want || got.Reason == "" {
			t.Errorf("CheckLists(%s) = %+v, want %v with a reason", tt.name, got, tt.want)
		}
	}
	// The matching lists are named only when the check passed: a signature
	// on one mustn't cover a file another list says is different.
	if got := CheckLists([]List{l256, {"checksums.txt", []byte(zero + "  " + file + "\n")}}, file, h, nil); got.Outcome != Failed || got.Lists != nil {
		t.Errorf("CheckLists(one list matches, another doesn't) = %+v, want failed with no lists", got)
	}

	// A list whose name doesn't say its hash: GitHub's digests of the
	// release's other files decide whether its lengths tell the truth.
	other := HashBytes([]byte("another file"))
	otherHex := hex.EncodeToString(other.SHA256[:])
	digests := map[string]string{"other.rpm": "sha256:" + otherHex}
	blake := List{"tool_2.1.0_checksums.txt", []byte(zero + "  " + file + "\n" + strings.Repeat("11", 32) + "  other.rpm\n")}
	sha2 := List{"tool_2.1.0_checksums.txt", []byte(zero + "  " + file + "\n" + otherHex + "  other.rpm\n")}
	byDigests := []struct {
		name    string
		list    List
		digests map[string]string
		want    Outcome
	}{
		{"other lines don't match their digests: another hash, skipped", blake, digests, Absent},
		{"another line matches its digest: SHA-256, so the mismatch fails", sha2, digests, Failed},
		{"no digests to compare: the lengths are believed", blake, nil, Failed},
		{"a digest of another kind can't be compared", blake, map[string]string{"other.rpm": "sha512:" + strings.Repeat("11", 64)}, Failed},
		{"a list whose name says SHA-256 is never second-guessed", List{"SHA256SUMS", blake.Data}, digests, Failed},
		{"the file's own line matches: SHA-256, whatever the other lines", List{"checksums.txt", []byte(s256 + "  " + file + "\n" + strings.Repeat("11", 32) + "  other.rpm\n")}, digests, Passed},
		{"a hash alone in the file's own list matches", List{file + ".DIGEST", []byte(s256 + "\n" + strings.Repeat("11", 32) + "  other.rpm\n")}, digests, Passed},
		{"the list's line for itself isn't compared", List{"checksums.txt", []byte(zero + "  " + file + "\n" + strings.Repeat("11", 32) + "  ./checksums.txt\n")},
			map[string]string{"checksums.txt": "sha256:" + strings.Repeat("22", 32)}, Failed},
		{"another list's line isn't compared", List{"checksums.txt", []byte(zero + "  " + file + "\n" + strings.Repeat("11", 32) + "  SHA512SUMS\n")},
			map[string]string{"SHA512SUMS": "sha256:" + strings.Repeat("22", 32)}, Failed},
		{"a signature's line isn't compared", List{"checksums.txt", []byte(zero + "  " + file + "\n" + strings.Repeat("11", 32) + "  checksums.txt.sig\n")},
			map[string]string{"checksums.txt.sig": "sha256:" + strings.Repeat("22", 32)}, Failed},
		{"several folders: the name alone isn't compared", List{"checksums.txt", []byte(zero + "  " + file + "\n" + strings.Repeat("11", 32) + "  amd64/other.rpm\n" + strings.Repeat("33", 32) + "  arm64/other.rpm\n")}, digests, Failed},
		{"a folder in the list: compared by the name", List{"checksums.txt", []byte(zero + "  " + file + "\n" + strings.Repeat("11", 32) + "  dist/other.rpm\n")}, digests, Absent},
	}
	for _, tt := range byDigests {
		got := CheckLists([]List{tt.list}, file, h, tt.digests)
		if got.Outcome != tt.want || got.Reason == "" {
			t.Errorf("CheckLists(%s) = %+v, want %v with a reason", tt.name, got, tt.want)
		}
	}

	// The note says what was seen, and only for a list naming the file.
	if got := CheckLists([]List{blake}, file, h, digests); got.Reason != "checksum list: none for this file; tool_2.1.0_checksums.txt matches none of the release's files, so it isn't used" {
		t.Errorf("CheckLists(a list matching nothing) reason = %q", got.Reason)
	}
	notNaming := List{"checksums.txt", []byte(strings.Repeat("11", 32) + "  other.rpm\n")}
	if got := CheckLists([]List{notNaming}, file, h, digests); got.Reason != "checksum list: none for this file" {
		t.Errorf("CheckLists(a list matching nothing, not naming the file) reason = %q", got.Reason)
	}

	if got := CheckLists([]List{l256, l512}, file, h, nil); got.Reason != "checksum list: SHA256SUMS.txt, SHA512SUMS.txt matches" {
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
			[]string{"KeePassXC-2.8.0-1-x86_64.AppImage", "KeePassXC-2.8.0-1-x86_64.AppImage.DIGEST", "KeePassXC-2.8.0-1-x86_64.AppImage.sig", "KeePassXC-2.8.0-1-x86_64.AppImage.zsync", "KeePassXC-2.8.0-1-x86_64.AppImage.zsync.DIGEST"},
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
			[]string{"app", "other", "SHA256SUMS", "SHA256SUMS.asc", "SHA256SUMS.sig", "checksums.txt.sigstore.json", "other.sha256sum", "other.sha512", "app.md5", "app.sha1"},
			"app",
			[]string{"SHA256SUMS"},
		},
		{
			"common release-wide names",
			[]string{"app.tar.gz", "SHASUMS256.txt", "checksums.sha256", "project.sha256", "sha256.txt", "digests.txt", "sha512sum"},
			"app.tar.gz",
			[]string{"SHASUMS256.txt", "checksums.sha256", "project.sha256", "sha256.txt", "digests.txt", "sha512sum"},
		},
		{
			"lists of hashes relup doesn't use left out",
			[]string{"app", "b2sums.txt", "B3SUMS", "SHA3-256SUMS", "MD5SUMS", "SHA1SUMS", "SHA256SUMS"},
			"app",
			[]string{"SHA256SUMS"},
		},
		{
			"a version or project name holding a hash's name",
			[]string{"app.tar.gz", "app_1.0.0-b2_checksums.txt", "blake-app-checksums.txt", "b2-linux.sha256", "b3sums.txt"},
			"app.tar.gz",
			[]string{"app_1.0.0-b2_checksums.txt", "blake-app-checksums.txt", "b2-linux.sha256"},
		},
		{
			"BLAKE2 and BLAKE3 by their endings",
			[]string{"app.tar.gz", "hashes.b2", "checksums.b3", "b3checksums.txt", "sha3256sums", "SHA256SUMS"},
			"app.tar.gz",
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
	f.Add([]byte("SHA2-256(a)= " + strings.Repeat("ab", 32) + "\n" + strings.Repeat("ab", 32) + "\t-\n"))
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
