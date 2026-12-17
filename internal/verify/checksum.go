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
// The file is a download in the run's own temp folder (0700), which is
// then installed without being downloaded again (6a.4); only a program
// running as the user could swap it in between, which the threat model
// leaves out (GO-PLAN.md §1).
func HashFile(ctx context.Context, path string) (Hashes, error) {
	f, err := os.Open(path) //nolint:gosec // G304: a download in relup's own temp folder
	if err != nil {
		return Hashes{}, fmt.Errorf("checking a download: %w", err)
	}
	defer func() { _ = f.Close() }()
	h256, h512 := sha256.New(), sha512.New()
	if err := copyStopping(ctx, io.MultiWriter(h256, h512), f); err != nil {
		if ctx.Err() != nil {
			return Hashes{}, err
		}
		return Hashes{}, fmt.Errorf("checking a download: %w", err)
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
	// Lists are the checksum lists that named the file and matched
	// (CheckLists only, and only when it passed): a signature on one of
	// them covers the file.
	Lists []string
}

// CheckDigest checks GitHub's digest for a file (6a.1): "sha256:<hex>", or
// "sha512:<hex>", the kind in any case; "" when GitHub gave none. A digest
// of a kind relup doesn't know is absent, with a reason saying so; one it
// can't read fails.
func CheckDigest(digest string, h Hashes) Check {
	if digest == "" {
		return Check{Outcome: Absent, Reason: "GitHub digest: none"}
	}
	alg, sum, ok := strings.Cut(digest, ":")
	var want []byte
	switch strings.ToLower(alg) {
	case "sha256":
		want = h.SHA256[:]
	case "sha512":
		want = h.SHA512[:]
	default:
		return Check{Outcome: Absent, Reason: "GitHub digest: an unknown kind, not checked"}
	}
	got, err := hex.DecodeString(sum)
	if !ok || err != nil || len(got) != len(want) {
		return Check{Outcome: Failed, Reason: "GitHub digest: can't be read"}
	}
	if !bytes.Equal(got, want) {
		return Check{Outcome: Failed, Reason: "GitHub digest: doesn't match"}
	}
	return Check{Outcome: Passed, Reason: "GitHub digest: matches"}
}

// ErrClearsigned reports a checksum list holding an OpenPGP clearsigned
// message: its checksums are read only from the signed text (6a.2), which
// the signature code takes out first.
var ErrClearsigned = errors.New("a clearsigned checksum list")

const clearsignedMarker = "-----BEGIN PGP SIGNED MESSAGE-----"

// markerLine reports whether line starts a clearsigned message: the
// marker alone on its line, with spaces or a byte order mark around it.
// ParseChecksums, CheckDetached and CheckClearsigned all go by it, so a
// list is never read as plain where its signed text would be checked.
func markerLine(line string) bool {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "\uFEFF")) == clearsignedMarker
}

// hasClearsignedMarker reports whether data holds a clearsigned message.
func hasClearsignedMarker(data []byte) bool {
	for line := range strings.Lines(string(data)) {
		if markerLine(line) {
			return true
		}
	}
	return false
}

// An Entry is one line of a checksum list.
type Entry struct {
	// Path is the file named, as the list names it, cleaned ("./a" is
	// "a"); Name is the same without folders. Both are "" for a list
	// holding only a hash, which is for the file the list is named after.
	Path, Name string
	Sum        []byte // 32 bytes for SHA-256, 64 for SHA-512
}

// ParseChecksums reads a checksum list (6a.2): lines in the form of
// sha256sum and sha512sum ("<hex>  <name>", "<hex> *<name>", and a
// backslash in front for names with escapes), also with one space or a tab
// between hash and name; the BSD form ("SHA256 (<name>) = <hex>") and
// OpenSSL's ("SHA256(<name>)= <hex>", "SHA2-256(<name>)= <hex>"); or a
// hash alone. A name of "-" (standard input: "sha256sum < app > app.sha256")
// is read as a hash alone. The hash's length gives
// its size: 64 hex digits for SHA-256, 128 for SHA-512; any other (MD5,
// SHA-1) is skipped, and so is every line that isn't a checksum. A list
// with a clearsigned message anywhere in it fails with ErrClearsigned:
// nothing around the signed text may count.
func ParseChecksums(data []byte) ([]Entry, error) {
	text := strings.TrimPrefix(string(data), "\uFEFF")
	var entries []Entry
	for line := range strings.Lines(text) {
		if markerLine(line) {
			return nil, ErrClearsigned
		}
		// A byte order mark may start any line (lists joined together).
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "\uFEFF"))
		if e, ok := parseLine(line); ok {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

func parseLine(line string) (Entry, bool) {
	if line == "" || line[0] == '#' {
		return Entry{}, false
	}
	// BSD: "SHA256 (name) = hex"; OpenSSL: "SHA256(name)= hex",
	// "SHA2-256(name)= hex".
	if alg, rest, ok := strings.Cut(line, "("); ok {
		size := map[string]int{
			"SHA256 ": sha256.Size, "SHA256": sha256.Size, "SHA2-256": sha256.Size,
			"SHA512 ": sha512.Size, "SHA512": sha512.Size, "SHA2-512": sha512.Size,
		}[alg]
		if size != 0 {
			name, after, found := strings.CutLast(rest, ")")
			hexPart, isSum := strings.CutPrefix(strings.TrimPrefix(after, " "), "=")
			sum, ok := decodeSum(strings.TrimPrefix(hexPart, " "))
			if !found || !isSum || !ok || len(sum) != size {
				return Entry{}, false
			}
			return entry(name, sum, false)
		}
	}
	// GNU: "[\]hex  name", "[\]hex *name", one space or a tab between, or
	// a hash alone.
	escaped := line[0] == '\\'
	if escaped {
		line = line[1:]
	}
	i := strings.IndexAny(line, " \t")
	if i < 0 {
		sum, ok := decodeSum(line)
		return Entry{Sum: sum}, ok
	}
	sum, ok := decodeSum(line[:i])
	if !ok {
		return Entry{}, false
	}
	name := line[i+1:]
	if line[i] == ' ' && (strings.HasPrefix(name, " ") || strings.HasPrefix(name, "*")) {
		name = name[1:]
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
	if name == "-" {
		return Entry{Sum: sum}, true
	}
	p := path.Clean(name)
	base := path.Base(p)
	if base == "." || base == "/" || base == ".." {
		return Entry{}, false
	}
	return Entry{Path: p, Name: base, Sum: sum}, true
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

// listKind reads which hash list, a checksum list for file, holds from its
// name: 32 for a name saying SHA-256, 64 for SHA-512, 0 when it says
// neither (each line's length decides, and CheckLists asks GitHub's digests
// whether that's right: sha2ByDigests). other is true for a list of a hash
// relup doesn't use, whose lengths would otherwise pass for SHA-256 or
// SHA-512. Only the part of the name that is about the list counts, never
// the program's name, version or commit around it: for file's own list
// ("app.tar.gz.sha256"), the ending after file's name; for a release-wide
// list, whole words (releaseKind).
func listKind(list, file string) (size int, other bool) {
	if stem := stripSigEnding(list); namedAfter(stem, file) {
		switch ending := strings.ToLower(stem[len(file):]); {
		case strings.HasPrefix(ending, ".sha256"):
			return sha256.Size, false
		case strings.HasPrefix(ending, ".sha512"):
			return sha512.Size, false
		}
		return 0, false
	}
	return releaseKind(list)
}

// releaseKind is listKind for a release-wide list. Its name is read in
// words (runs of letters and digits), each without a final "sum" or
// "sums"; a hash is named by a whole word: "SHA256SUMS", "SHASUMS256.txt",
// "checksums.sha256" say SHA-256; "b2sums.txt", "B3SUMS",
// "blake3-checksums.txt", "SHA3-256SUMS", "sha384sums", "MD5SUMS" say a
// hash relup doesn't use. BLAKE2 and BLAKE3 count as "b2" or "b3" joined
// to a list word ("b2sums", "b3checksums.txt"), as the last word
// ("checksums.b3"), or a word starting "blake2" or "blake3"; a "b2"
// elsewhere is as likely a version ("tool-1.0-b2_checksums.txt"). The
// name's words still include the program's when it's part of the name
// ("sha256-tool_checksums.txt" says SHA-256).
func releaseKind(name string) (size int, other bool) {
	words := strings.FieldsFunc(strings.ToLower(stripSigEnding(name)), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	})
	if n := len(words); n > 1 && words[n-1] == "txt" {
		words = words[:n-1]
	}
	var s256, s512 bool
	for i, w := range words {
		short := strings.TrimSuffix(strings.TrimSuffix(w, "s"), "sum")
		blake := strings.HasPrefix(w, "b2") || strings.HasPrefix(w, "b3")
		if blake {
			rest := strings.TrimSuffix(w[2:], "s")
			blake = slices.Contains([]string{"sum", "checksum", "hash", "hashe"}, rest) || w[2:] == "" && i == len(words)-1
		}
		switch {
		case short == "sha256", w == "shasums256", w == "shasum256":
			s256 = true
		case short == "sha512", w == "shasums512", w == "shasum512":
			s512 = true
		case blake, strings.HasPrefix(w, "blake2"), strings.HasPrefix(w, "blake3"), strings.HasPrefix(w, "sha3"),
			slices.Contains([]string{"sha224", "md5", "sha1"}, short):
			other = true
		}
	}
	switch {
	case other:
		return 0, true
	case s256 && !s512:
		return sha256.Size, false
	case s512 && !s256:
		return sha512.Size, false
	}
	return 0, false
}

// sha2ByDigests tells, for list, a checksum list whose name doesn't say
// its hash, whether its hashes are SHA-256 or SHA-512 as their lengths
// suggest: sha2 when a line for file holds file's own hash h, or a line for
// another of the release's files matches that file's GitHub digest; known
// without sha2 when some line can be compared and none matches (BLAKE3,
// SHA3-256 … of the same length); not known when nothing can be compared,
// and the lengths are taken at their word. Lines for checksum lists and
// signatures, the list itself among them, aren't compared: those files are
// written while the list is made, so their hashes in it may be stale. A
// line in folders is compared by its name without them only when that
// names a single path. digests are GitHub's digests of the release's
// files, by name.
func sha2ByDigests(entries []Entry, list, file string, h Hashes, digests map[string]string) (sha2, known bool) {
	paths := map[string]map[string]bool{}
	for _, e := range entries {
		if paths[e.Name] == nil {
			paths[e.Name] = map[string]bool{}
		}
		paths[e.Name][e.Path] = true
	}
	for _, e := range entries {
		if forFile(e, list, file) {
			if bytes.Equal(e.Sum, h.SHA256[:]) || bytes.Equal(e.Sum, h.SHA512[:]) {
				return true, true
			}
			continue
		}
		if e.Name == "" || e.Name == path.Base(stripSigEnding(list)) || listOrSignature(e.Name) {
			continue
		}
		d, ok := digests[e.Path]
		if !ok && len(paths[e.Name]) == 1 {
			d, ok = digests[e.Name]
		}
		want, readable := digestSum(d)
		if !ok || !readable || len(want) != len(e.Sum) {
			continue
		}
		if bytes.Equal(want, e.Sum) {
			return true, true
		}
		known = true
	}
	return false, known
}

// forFile reports whether e, a line of list, is for file: it names file,
// or it's a hash alone in file's own list.
func forFile(e Entry, list, file string) bool {
	return e.Name == file || e.Name == "" && namedAfter(stripSigEnding(list), file)
}

// listOrSignature reports whether a release file called name looks like a
// checksum list or a signature.
func listOrSignature(name string) bool {
	_, sig := cutSigEnding(name)
	_, other := releaseKind(name)
	return sig || other || releaseWideList(name) || hasEnding(strings.ToLower(name), perFileEndings)
}

// digestSum reads a GitHub digest of a kind relup uses ("sha256:<hex>",
// "sha512:<hex>").
func digestSum(digest string) ([]byte, bool) {
	alg, sum, _ := strings.Cut(digest, ":")
	size := map[string]int{"sha256": sha256.Size, "sha512": sha512.Size}[strings.ToLower(alg)]
	got, err := hex.DecodeString(sum)
	if size == 0 || err != nil || len(got) != size {
		return nil, false
	}
	return got, true
}

// A List is a checksum list from a release: its file name and contents.
type List struct {
	Name string
	Data []byte
}

// CheckLists checks file's hashes against the release's checksum lists
// (6a.2). In each list, the lines naming the file count: by its exact name
// when the list has one, otherwise by the name without folders, but only
// if that names a single path (a list of "amd64/app" and "arm64/app" is
// unclear for "app" and counts as not naming it). A hash alone counts only
// in a list named after the file ("app.tar.gz.sha256"). A list of a hash
// relup doesn't use (listKind) is skipped, and so is a clearsigned one,
// which is checked through its signed text. A list whose name doesn't say
// its hash is read by each line's length, unless its lines for other files
// show it holds another hash (sha2ByDigests, with digests: GitHub's digest
// of each of the release's files, by name); then it's skipped, with a note
// when it names file.
//
// Passed when at least one line counts and all that count match; Failed
// when any doesn't (a file listed twice with different hashes fails, since
// one of them can't match); Absent when no list names the file.
func CheckLists(lists []List, file string, h Hashes, digests map[string]string) Check {
	var matched, failed, notes []string
	for _, l := range lists {
		size, other := listKind(l.Name, file)
		if other {
			notes = append(notes, l.Name+" holds hashes relup doesn't use")
			continue
		}
		entries, err := ParseChecksums(l.Data)
		if errors.Is(err, ErrClearsigned) {
			notes = append(notes, l.Name+" is clearsigned, read through its signature")
			continue
		}
		if err != nil {
			failed = append(failed, l.Name+" can't be read")
			continue
		}
		if size == 0 {
			if sha2, known := sha2ByDigests(entries, l.Name, file, h, digests); known && !sha2 {
				if slices.ContainsFunc(entries, func(e Entry) bool { return forFile(e, l.Name, file) }) {
					notes = append(notes, l.Name+" matches none of the release's files, so it isn't used")
				}
				continue
			}
		}
		var exact, byName, bare []Entry
		paths := map[string]bool{}
		for _, e := range entries {
			if size != 0 && len(e.Sum) != size {
				continue
			}
			switch {
			case e.Name == "" && forFile(e, l.Name, file):
				bare = append(bare, e)
			case e.Name == "":
			case e.Path == file:
				exact = append(exact, e)
			case e.Name == file:
				byName = append(byName, e)
				paths[e.Path] = true
			}
		}
		counted := append(exact, bare...)
		if len(exact) == 0 {
			if len(paths) > 1 {
				notes = append(notes, l.Name+" names several files called "+file)
			} else {
				counted = append(counted, byName...)
			}
		}
		if len(counted) == 0 {
			continue
		}
		ok := true
		for _, e := range counted {
			want := h.SHA256[:]
			if len(e.Sum) == sha512.Size {
				want = h.SHA512[:]
			}
			if !bytes.Equal(e.Sum, want) {
				ok = false
			}
		}
		if ok {
			matched = append(matched, l.Name)
		} else {
			failed = append(failed, l.Name+" doesn't match")
		}
	}
	var reason string
	out := Absent
	switch {
	case len(failed) > 0:
		out, reason = Failed, strings.Join(failed, ", ")
	case len(matched) > 0:
		out, reason = Passed, strings.Join(matched, ", ")+" matches"
	default:
		reason = "none for this file"
	}
	if len(notes) > 0 {
		reason += "; " + strings.Join(notes, "; ")
	}
	if out != Passed {
		matched = nil
	}
	return Check{Outcome: out, Reason: "checksum list: " + reason, Lists: matched}
}

// stripSigEnding returns a list's name without a signature ending: a
// clearsigned "app.tar.gz.sha256.asc" is app.tar.gz's own list.
func stripSigEnding(name string) string {
	stem, _ := cutSigEnding(name)
	return stem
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

// Signature and attestation endings: never a checksum list.
var signatureEndings = []string{".asc", ".sig", ".gpg", ".minisig", ".sigstore", ".sigstore.json", ".pem", ".crt", ".cert", ".bundle", ".intoto.jsonl"}

// Words that make a file a release-wide checksum list wherever they are
// in its name ("SHA256SUMS", "SHASUMS256.txt", "checksums.sha256",
// "Files-SHA256-Hashes.txt", "digests.txt"), and endings that do
// ("B3SUMS" ends so too, but listKind leaves it out).
var (
	listWords   = []string{"sha256", "sha512", "shasum", "checksum", "digest", "hashes"}
	listEndings = []string{"sums", "sum"}
)

// ChecksumLists returns the names among a release's files that may be
// checksum lists for file, to download and check: file's own list
// ("<file>.sha256", "<file>.DIGEST" …) and every release-wide list. Left
// out: signatures (they come with S3.3's signature check), lists of hashes
// relup doesn't use (listKind), and another file's own list, which is one
// named "<x>.sha256" (or another per-file ending) when the release has a
// file called exactly "<x>". Lists that turn out not to name file are left
// out by CheckLists. A list's kind is read as listKind reads it.
func ChecksumLists(names []string, file string) []string {
	var lists []string
	for _, n := range names {
		lower := strings.ToLower(n)
		switch {
		case n == file:
			continue
		case namedAfter(n, file):
			lists = append(lists, n)
			continue
		case hasEnding(lower, signatureEndings), otherFilesList(n, names):
			continue
		}
		if releaseWideList(n) {
			lists = append(lists, n)
		}
	}
	return lists
}

// otherFilesList reports whether name is the own list of another of the
// release's files.
func otherFilesList(name string, names []string) bool {
	for _, n := range names {
		if n != name && namedAfter(name, n) {
			return true
		}
	}
	return false
}

func hasEnding(s string, endings []string) bool {
	return slices.ContainsFunc(endings, func(e string) bool { return strings.HasSuffix(s, e) })
}

func hasWord(s string, words []string) bool {
	return slices.ContainsFunc(words, func(w string) bool { return strings.Contains(s, w) })
}
