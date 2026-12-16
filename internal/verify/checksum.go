// Package verify decides whether a downloaded release file can be trusted
// (GO-PLAN.md, item 6): GitHub's digest and the project's checksum lists
// (6a), OpenPGP signatures and keys (6b), and the policy that turns what
// was found into install, ask or block (6c). It reports facts with a short
// reason each; it never prints or asks.
package verify

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"slices"
	"strings"
)

// Hashes are a file's SHA-256 and SHA-512, the only hashes relup trusts
// (6a.2: MD5 and SHA-1 are ignored).
type Hashes struct {
	SHA256 [sha256.Size]byte
	SHA512 [sha512.Size]byte
}

// HashFile reads the file at path once and returns its hashes. It stops
// when ctx is done (verifying is waiting: Ctrl-C stops it at once, 9a.3).
func HashFile(ctx context.Context, path string) (Hashes, error) {
	f, err := os.Open(path) //nolint:gosec // G304: a download in relup's own temp folder
	if err != nil {
		return Hashes{}, fmt.Errorf("checking a download: %w", err)
	}
	defer func() { _ = f.Close() }()
	h256, h512 := sha256.New(), sha512.New()
	buf := make([]byte, 1<<20)
	for {
		if ctx.Err() != nil {
			return Hashes{}, context.Cause(ctx)
		}
		n, err := f.Read(buf)
		h256.Write(buf[:n])
		h512.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return Hashes{}, fmt.Errorf("checking a download: %w", err)
		}
	}
	var h Hashes
	h256.Sum(h.SHA256[:0])
	h512.Sum(h.SHA512[:0])
	return h, nil
}

// HashBytes returns data's hashes.
func HashBytes(data []byte) Hashes {
	return Hashes{SHA256: sha256.Sum256(data), SHA512: sha512.Sum512(data)}
}

// An Outcome is what a check came to.
type Outcome int

// The outcomes.
const (
	// Absent: nothing to check (no digest, no list naming the file).
	Absent Outcome = iota
	// Passed: everything checked matched.
	Passed
	// Failed: something didn't match, or couldn't be read. It blocks,
	// with no override (6a.1, 6a.2).
	Failed
)

func (o Outcome) String() string {
	switch o {
	case Passed:
		return "passed"
	case Failed:
		return "failed"
	}
	return "absent"
}

// A Check is one check's outcome with a short reason, for the verification
// details (6c.8, 6c.9): "GitHub digest: matches".
type Check struct {
	Outcome Outcome
	Reason  string
}

// CheckDigest checks GitHub's digest for a file (6a.1): "sha256:<hex>", or
// "sha512:<hex>"; "" when GitHub gave none. A digest of a kind relup
// doesn't know is absent; one it can't read fails.
func CheckDigest(digest string, h Hashes) Check {
	if digest == "" {
		return Check{Absent, "GitHub digest: none"}
	}
	alg, sum, ok := strings.Cut(digest, ":")
	var want []byte
	switch alg {
	case "sha256":
		want = h.SHA256[:]
	case "sha512":
		want = h.SHA512[:]
	default:
		return Check{Absent, "GitHub digest: an unknown kind, not checked"}
	}
	got, err := hex.DecodeString(sum)
	if !ok || err != nil || len(got) != len(want) {
		return Check{Failed, "GitHub digest: can't be read"}
	}
	if !bytes.Equal(got, want) {
		return Check{Failed, "GitHub digest: doesn't match"}
	}
	return Check{Passed, "GitHub digest: matches"}
}

// ErrClearsigned reports a checksum list inside an OpenPGP clearsigned
// message: its checksums are read only from the signed text (6a.2), which
// the signature code takes out first.
var ErrClearsigned = errors.New("a clearsigned checksum list")

// An Entry is one line of a checksum list.
type Entry struct {
	// Name is the file named; "" for a list holding only a hash, which
	// is for the file the list is named after.
	Name string
	Sum  []byte // 32 bytes for SHA-256, 64 for SHA-512
}

// ParseChecksums reads a checksum list (6a.2): lines in the form of
// sha256sum and sha512sum ("<hex>  <name>", "<hex> *<name>", and a
// backslash in front for names with escapes), the BSD form
// ("SHA256 (<name>) = <hex>"), or a hash alone. The hash's length says
// which: 64 hex digits SHA-256, 128 SHA-512; any other (MD5, SHA-1) is
// skipped, and so is every line that isn't a checksum. A name is taken
// without folders ("dist/app.tar.gz" names "app.tar.gz"), as the release
// holds files, not folders.
func ParseChecksums(data []byte) ([]Entry, error) {
	if bytes.HasPrefix(bytes.TrimLeft(data, " \t\r\n"), []byte("-----BEGIN PGP SIGNED MESSAGE-----")) {
		return nil, ErrClearsigned
	}
	var entries []Entry
	for line := range strings.Lines(string(data)) {
		line = strings.TrimRight(line, "\r\n")
		if e, ok := parseLine(line); ok {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

func parseLine(line string) (Entry, bool) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' {
		return Entry{}, false
	}
	// BSD: "SHA256 (name) = hex".
	if alg, rest, ok := strings.Cut(line, " ("); ok && (alg == "SHA256" || alg == "SHA512") {
		name, hexPart, found := strings.CutLast(rest, ") = ")
		if !found {
			return Entry{}, false
		}
		size := sha256.Size
		if alg == "SHA512" {
			size = sha512.Size
		}
		sum, ok := decodeSum(hexPart)
		if !ok || len(sum) != size {
			return Entry{}, false
		}
		return entry(name, sum, false)
	}
	// GNU: "[\]hex  name", "[\]hex *name", or a hash alone.
	escaped := line[0] == '\\'
	if escaped {
		line = line[1:]
	}
	hexPart, name, hasName := strings.Cut(line, " ")
	sum, ok := decodeSum(hexPart)
	if !ok {
		return Entry{}, false
	}
	if !hasName {
		return Entry{Sum: sum}, true
	}
	switch {
	case strings.HasPrefix(name, " "), strings.HasPrefix(name, "*"):
		name = name[1:]
	default:
		return Entry{}, false
	}
	return entry(name, sum, escaped)
}

// decodeSum reads a SHA-256 or SHA-512 hash in hex.
func decodeSum(s string) ([]byte, bool) {
	if len(s) != 2*sha256.Size && len(s) != 2*sha512.Size {
		return nil, false
	}
	sum, err := hex.DecodeString(s)
	return sum, err == nil
}

func entry(name string, sum []byte, escaped bool) (Entry, bool) {
	if escaped {
		var ok bool
		if name, ok = unescape(name); !ok {
			return Entry{}, false
		}
	}
	name = path.Base(name)
	if name == "" || name == "." || name == "/" || name == ".." {
		return Entry{}, false
	}
	return Entry{Name: name, Sum: sum}, true
}

// unescape undoes sha256sum's escapes: "\\" and "\n".
func unescape(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		if i++; i == len(s) {
			return "", false
		}
		switch s[i] {
		case '\\':
			b.WriteByte('\\')
		case 'n':
			b.WriteByte('\n')
		default:
			return "", false
		}
	}
	return b.String(), true
}

// A List is a checksum list from a release: its file name and contents.
type List struct {
	Name string
	Data []byte
}

// CheckLists checks file's hashes against every line naming it in the
// release's checksum lists (6a.2). Passed when at least one line names it
// and all of them match; Failed when any doesn't (a file listed twice with
// different hashes fails, since one of them can't match) or a list can't
// be read; Absent when no list names it. A hash alone counts only in a
// list named after the file ("app.tar.gz.sha256"). A clearsigned list
// must be given as its signed text.
func CheckLists(lists []List, file string, h Hashes) Check {
	var matched, failed []string
	for _, l := range lists {
		entries, err := ParseChecksums(l.Data)
		if err != nil {
			failed = append(failed, l.Name+" can't be read")
			continue
		}
		listed, ok := false, true
		for _, e := range entries {
			if e.Name != file && (e.Name != "" || !namedAfter(l.Name, file)) {
				continue
			}
			listed = true
			want := h.SHA256[:]
			if len(e.Sum) == sha512.Size {
				want = h.SHA512[:]
			}
			if !bytes.Equal(e.Sum, want) {
				ok = false
			}
		}
		switch {
		case !listed:
		case ok:
			matched = append(matched, l.Name)
		default:
			failed = append(failed, l.Name+" doesn't match")
		}
	}
	switch {
	case len(failed) > 0:
		return Check{Failed, "checksum list: " + strings.Join(failed, ", ")}
	case len(matched) > 0:
		return Check{Passed, "checksum list: " + strings.Join(matched, ", ") + " matches"}
	}
	return Check{Absent, "checksum list: none for this file"}
}

// The endings of a list named after one file.
var perFileEndings = []string{".sha256", ".sha512", ".sha256sum", ".sha512sum", ".sha256.txt", ".sha512.txt", ".digest"}

// namedAfter reports whether list is file's own checksum list.
func namedAfter(list, file string) bool {
	if !strings.HasPrefix(list, file) {
		return false
	}
	return slices.Contains(perFileEndings, strings.ToLower(list[len(file):]))
}

// perFileList reports whether name ends like a list named after one file.
func perFileList(name string) bool {
	lower := strings.ToLower(name)
	for _, e := range perFileEndings {
		if strings.HasSuffix(lower, e) && len(lower) > len(e) {
			return true
		}
	}
	return false
}

// The endings of a release-wide checksum list, without ".txt":
// "SHA256SUMS", "chezmoi_2.75.0_checksums.txt", "Files-SHA256-Hashes.txt".
var listEndings = []string{"sums", "sum", "checksums", "checksum", "hashes"}

// ChecksumLists returns the names among a release's files that may be
// checksum lists for file, to download and check: file's own list
// ("<file>.sha256", "<file>.DIGEST" …) and every release-wide list. Lists
// that turn out not to name file are left out by CheckLists. Clearsigned
// and signed lists come with the signatures.
func ChecksumLists(names []string, file string) []string {
	var lists []string
	for _, n := range names {
		if n == file {
			continue
		}
		if namedAfter(n, file) {
			lists = append(lists, n)
			continue
		}
		if perFileList(n) {
			continue // another file's own list
		}
		lower := strings.TrimSuffix(strings.ToLower(n), ".txt")
		for _, e := range listEndings {
			if strings.HasSuffix(lower, e) {
				lists = append(lists, n)
				break
			}
		}
	}
	return lists
}
