package verify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
)

// A Download is a small release file downloaded for the check: a checksum
// list (ChecksumLists) or a signature file (SignatureFiles).
type Download struct {
	Name string
	// Signed is, for a signature file, the file it signs (the program file
	// or a checksum list), or "" for a clearsigned list (SignatureFile).
	Signed   string
	Data     []byte
	Uploaded time.Time // GitHub's upload time
}

// Files are the release's files downloaded for checking one program file.
type Files struct {
	File      string    // the program file's name in the release
	Path      string    // where it was downloaded
	Hashes    Hashes    // its hashes (HashFile)
	Digest    string    // GitHub's digest of it
	Uploaded  time.Time // its upload time
	Published time.Time // the release's publication time
	// Digests are GitHub's digests of each of the release's files, by
	// name, for lists whose name doesn't say their hash (CheckLists).
	Digests    map[string]string
	Lists      []Download
	Signatures []Download
}

// Findings are what the checks of a program file found: the facts the
// policy decides from (Evidence), but for the key.
type Findings struct {
	Digest Check // GitHub's digest
	Lists  Check // the checksum lists
	// Covering are the signatures that vouch for the file (Covering),
	// whatever their result; Ignored those that don't, with the reason.
	Covering, Ignored []Signature
	// Notes say, for the verification details (6c.9), what couldn't be
	// read or used, and why.
	Notes []string
	// Released is the release's date (ReleaseDate) from the publication
	// time and every downloaded file's upload time, whether it counted
	// or not.
	Released time.Time
}

// Gather checks f against keys (6a, 6b.1, 6b.8): GitHub's digest, the
// checksum lists and the signatures, joined as S3.2 and S3.3 leave them
// to their caller:
//   - every list goes through CheckClearsigned, whatever its name: a
//     clearsigned list's signed text is checked as the list, under its own
//     name, and its signatures sign it;
//   - a signature file is checked over the file it signs, the program file
//     or a downloaded list as downloaded; one holding a clearsigned
//     message (ErrClearsigned), or named as a clearsigned list (Signed
//     ""), is a clearsigned list itself, under its own name;
//   - every signature records its file and what it signs, and the release's
//     GitHub digests go to CheckLists, so Covering can tell which vouch for
//     the program file.
//
// A file that can't be used counts as none, with a note: not OpenPGP (a
// minisign or cosign ".sig"), too many signatures, a clearsigned list that
// can't be decoded or was clearsigned twice, a signature of a list that
// wasn't downloaded. Only a stop (ctx) or a program file that can't be
// read is an error: either would leave a check out. now is this
// computer's clock.
func Gather(ctx context.Context, keys openpgp.EntityList, f Files, now time.Time) (Findings, error) {
	var out Findings
	var lists []List
	var sigs []Signature
	note := func(format string, args ...any) { out.Notes = append(out.Notes, fmt.Sprintf(format, args...)) }
	uploaded := []time.Time{f.Uploaded}

	// clearsigned reads d as a clearsigned list; false when it isn't one.
	clearsigned := func(d Download) (bool, error) {
		text, ss, err := CheckClearsigned(ctx, keys, d.Data, now)
		if ctx.Err() != nil {
			return false, context.Cause(ctx)
		}
		if errors.Is(err, ErrNotClearsigned) {
			if hasClearsignedMarker(d.Data) {
				note("%s: a clearsigned list relup can't read", d.Name)
				return true, nil
			}
			return false, nil
		}
		if hasClearsignedMarker(text) {
			note("%s: a list clearsigned twice, which relup can't read", d.Name)
			return true, nil
		}
		if err != nil {
			note("%s: its signatures can't be used: %v", d.Name, err)
		}
		lists = append(lists, List{Name: d.Name, Data: text})
		for _, s := range ss {
			s.File, s.Signed = d.Name, d.Name
			sigs = append(sigs, s)
		}
		return true, nil
	}

	for _, d := range f.Lists {
		uploaded = append(uploaded, d.Uploaded)
		ok, err := clearsigned(d)
		if err != nil {
			return Findings{}, err
		}
		if !ok {
			lists = append(lists, List{Name: d.Name, Data: d.Data})
		}
	}
	for _, d := range f.Signatures {
		uploaded = append(uploaded, d.Uploaded)
		if d.Signed == "" {
			ok, err := clearsigned(d)
			if err != nil {
				return Findings{}, err
			}
			if !ok {
				note("%s: not a clearsigned list", d.Name)
			}
			continue
		}
		ss, err := checkSignatureFile(ctx, keys, f, d, now)
		var readErr programReadError
		switch {
		case ctx.Err() != nil:
			return Findings{}, context.Cause(ctx)
		case errors.As(err, &readErr):
			return Findings{}, err
		case errors.Is(err, ErrClearsigned):
			if _, err := clearsigned(d); err != nil {
				return Findings{}, err
			}
			continue
		case errors.Is(err, ErrNotOpenPGP):
			note("%s: not an OpenPGP signature", d.Name)
			continue
		case err != nil:
			note("%s: %v", d.Name, err)
			continue
		}
		for _, s := range ss {
			s.File, s.Signed = d.Name, d.Signed
			sigs = append(sigs, s)
		}
	}

	out.Digest = CheckDigest(f.Digest, f.Hashes)
	out.Lists = CheckLists(lists, f.File, f.Hashes, f.Digests)
	out.Covering, out.Ignored = Covering(sigs, f.File, out.Lists.Lists)
	out.Released = ReleaseDate(f.Published, uploaded...)
	return out, nil
}

// checkSignatureFile checks the detached signature file d over the file
// it signs: the program file at f.Path, or one of f's lists as downloaded.
func checkSignatureFile(ctx context.Context, keys openpgp.EntityList, f Files, d Download, now time.Time) ([]Signature, error) {
	if d.Signed == f.File {
		file, err := os.Open(f.Path)
		if err != nil {
			return nil, programReadError{err}
		}
		defer func() { _ = file.Close() }()
		r := &readRecorder{r: file}
		ss, err := CheckDetached(ctx, keys, r, d.Data, now)
		if r.err != nil {
			return nil, programReadError{r.err}
		}
		return ss, err
	}
	for _, l := range f.Lists {
		if l.Name == d.Signed {
			return CheckDetached(ctx, keys, bytes.NewReader(l.Data), d.Data, now)
		}
	}
	return nil, fmt.Errorf("signs %s, which wasn't downloaded", d.Signed)
}

// programReadError reports the program file failing to read for its
// signature check.
type programReadError struct{ err error }

func (e programReadError) Error() string { return "reading the program file: " + e.err.Error() }
func (e programReadError) Unwrap() error { return e.err }

// readRecorder passes r on and keeps its first error other than io.EOF,
// which CheckDetached reports only in its own words.
type readRecorder struct {
	r   io.Reader
	err error
}

func (rr *readRecorder) Read(p []byte) (int, error) {
	n, err := rr.r.Read(p)
	if err != nil && err != io.EOF && rr.err == nil {
		rr.err = err
	}
	return n, err
}
