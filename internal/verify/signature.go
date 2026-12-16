package verify

import (
	"bytes"
	"context"
	"crypto"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	pgperrors "github.com/ProtonMail/go-crypto/openpgp/errors"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
)

// A SigResult is what go-crypto made of one signature (6b.8).
type SigResult int

// The results.
const (
	// SigNoKey: none of the keys given made it.
	SigNoKey SigResult = iota
	// SigGood: a good signature by one of the keys given, as go-crypto
	// judges it at the signature's own date. The date rules (6b.6, 6b.9,
	// 6b.11) are the policy's.
	SigGood
	// SigBad: one of the keys given made it, and it fails: the file was
	// changed, the key or subkey was revoked or expired at the signature's
	// date, or the signature is dated after this computer's clock.
	SigBad
	// SigUnusable: it can't count, whoever made it (a clearsigned list
	// whose "Hash:" header doesn't name the signature's hash).
	SigUnusable
)

func (r SigResult) String() string {
	switch r {
	case SigGood:
		return "good"
	case SigBad:
		return "bad"
	case SigUnusable:
		return "unusable"
	}
	return "no key"
}

// A Signature is the facts of one signature.
type Signature struct {
	File   string // the signature's file in the release
	Signed string // the file it signs: the program file or a checksum list
	// Issuer is the fingerprint of the key that made it, when the
	// signature names one; KeyID is its key ID (6b.3: old signatures
	// name only that).
	Issuer []byte
	KeyID  uint64
	// Primary is the primary key's fingerprint, among the keys given,
	// whose key (primary or subkey) made it; nil when none did.
	Primary []byte
	Created time.Time
	Text    bool // a text signature (type 0x01): line endings ignored
	Hash    crypto.Hash
	Result  SigResult
	Reason  string // why, for the verification details (6c.9)
}

// ErrNotOpenPGP reports a signature file that isn't an OpenPGP signature
// (a minisign or cosign ".sig"): it counts as none (6c.3).
var ErrNotOpenPGP = errors.New("not an OpenPGP signature")

// CheckDetached checks every signature in sig, a detached signature file
// (armored or binary), over signed, against keys (6b.8). Each signature
// gets its own result: one good signature never hides a bad one, since
// go-crypto reports no error overall when any one is good (phase 0b). now
// is this computer's clock. It stops when ctx is done.
func CheckDetached(ctx context.Context, keys openpgp.EntityList, signed io.Reader, sig []byte, now time.Time) ([]Signature, error) {
	raw, err := unarmor(sig)
	if err != nil {
		return nil, err
	}
	config := &packet.Config{Time: func() time.Time { return now }}
	md, err := openpgp.VerifyDetachedSignatureReader(keys, signed, bytes.NewReader(raw), config)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotOpenPGP, err)
	}
	if err := copyStopping(ctx, io.Discard, md.UnverifiedBody); err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, fmt.Errorf("checking a signature: %w", err)
	}
	var sigs []Signature
	for _, c := range md.SignatureCandidates {
		// Only signatures of a file count: a key's certifications (a
		// public key given as a ".sig") are no signature of it.
		if c.SigType != packet.SigTypeBinary && c.SigType != packet.SigTypeText {
			continue
		}
		sigs = append(sigs, signature(keys, c, now))
	}
	if len(sigs) == 0 {
		return nil, ErrNotOpenPGP
	}
	return sigs, nil
}

// unarmor returns a signature file's binary packets.
func unarmor(sig []byte) ([]byte, error) {
	trimmed := bytes.TrimLeft(sig, " \t\r\n")
	if !bytes.HasPrefix(trimmed, []byte("-----BEGIN ")) {
		return sig, nil
	}
	block, err := armor.Decode(bytes.NewReader(trimmed))
	if err != nil || block.Type != "PGP SIGNATURE" {
		return nil, ErrNotOpenPGP
	}
	raw, err := io.ReadAll(block.Body)
	if err != nil {
		return nil, ErrNotOpenPGP
	}
	return raw, nil
}

func signature(keys openpgp.EntityList, c *openpgp.SignatureCandidate, now time.Time) Signature {
	s := Signature{Issuer: c.IssuerFingerprint, KeyID: c.IssuerKeyId, Hash: c.HashAlgorithm, Text: c.SigType == packet.SigTypeText}
	if p := c.CorrespondingSig; p != nil {
		s.Created = p.CreationTime
		s.Text = p.SigType == packet.SigTypeText
		s.Hash = p.Hash
		if len(s.Issuer) == 0 {
			s.Issuer = p.IssuerFingerprint
		}
		if s.KeyID == 0 && p.IssuerKeyId != nil {
			s.KeyID = *p.IssuerKeyId
		}
	}
	if c.SignedByEntity != nil {
		s.Primary = c.SignedByEntity.PrimaryKey.Fingerprint
	} else {
		s.Primary = owner(keys, s.Issuer, s.KeyID)
	}
	switch err := c.SignatureError; {
	case err == nil && s.Primary != nil:
		s.Result, s.Reason = SigGood, "good signature"
	case errors.Is(err, pgperrors.ErrUnknownIssuer) || s.Primary == nil:
		s.Result, s.Reason = SigNoKey, "made by a key relup doesn't have"
	case s.Created.After(now):
		s.Result, s.Reason = SigBad, "dated after this computer's clock ("+s.Created.UTC().Format(time.DateOnly)+")"
	case errors.Is(err, pgperrors.ErrKeyRevoked):
		s.Result, s.Reason = SigBad, "made by a revoked key"
	case errors.Is(err, pgperrors.ErrKeyExpired):
		s.Result, s.Reason = SigBad, "made by a key that had expired"
	default:
		s.Result, s.Reason = SigBad, "bad signature: the file doesn't match it"
	}
	return s
}

// owner returns the fingerprint of the primary key among keys whose key
// has the fingerprint fpr or, without one, the key ID id.
func owner(keys openpgp.EntityList, fpr []byte, id uint64) []byte {
	for _, e := range keys {
		ids := []*packet.PublicKey{e.PrimaryKey}
		for _, sk := range e.Subkeys {
			ids = append(ids, sk.PublicKey)
		}
		for _, k := range ids {
			if (len(fpr) > 0 && bytes.Equal(k.Fingerprint, fpr)) || (len(fpr) == 0 && id != 0 && k.KeyId == id) {
				return e.PrimaryKey.Fingerprint
			}
		}
	}
	return nil
}

// ErrNotClearsigned reports a list that holds no clearsigned message.
var ErrNotClearsigned = errors.New("not a clearsigned message")

// CheckClearsigned checks a clearsigned checksum list (6b.1): its first
// clearsigned message's signatures are checked as detached signatures of
// its signed text, with go-crypto's v2 API (its clearsign package checks
// only through v1). It returns the signed text, the only part whose
// checksums may count: anything before or after the message is ignored. A
// "Hash:" header that doesn't name a signature's own hash makes that
// signature unusable; with no header (RFC 9580 makes it optional) the
// signature's own hash is used.
func CheckClearsigned(ctx context.Context, keys openpgp.EntityList, data []byte, now time.Time) (text []byte, sigs []Signature, err error) {
	block, _ := clearsign.Decode(data)
	if block == nil || block.ArmoredSignature == nil {
		return nil, nil, ErrNotClearsigned
	}
	sig, err := io.ReadAll(block.ArmoredSignature.Body)
	if err != nil {
		return nil, nil, ErrNotOpenPGP
	}
	sigs, err = CheckDetached(ctx, keys, bytes.NewReader(block.Bytes), sig, now)
	if err != nil {
		return nil, nil, err
	}
	var named []string
	for _, v := range block.Headers.Values("Hash") {
		for h := range strings.SplitSeq(v, ",") {
			named = append(named, strings.ToUpper(strings.TrimSpace(h)))
		}
	}
	if len(named) > 0 {
		for i := range sigs {
			if !slices.Contains(named, hashName(sigs[i].Hash)) {
				sigs[i].Result, sigs[i].Reason = SigUnusable, "the list's Hash: header doesn't name the signature's hash"
			}
		}
	}
	return block.Plaintext, sigs, nil
}

// hashName is a hash's name in a "Hash:" header ("SHA256").
func hashName(h crypto.Hash) string {
	if id, ok := openpgp.HashToHashId(h); ok {
		if name, ok := openpgp.HashIdToString(id); ok {
			return strings.ToUpper(name)
		}
	}
	return ""
}

// copyStopping copies src to dst until EOF, or until ctx is done.
func copyStopping(ctx context.Context, dst io.Writer, src io.Reader) error {
	buf := make([]byte, 1<<20)
	for {
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		n, err := src.Read(buf)
		if _, werr := dst.Write(buf[:n]); werr != nil {
			return werr
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// The endings of a signature file.
var sigEndings = []string{".asc", ".sig", ".gpg"}

// A SignatureFile is a release file that may be a signature: of Signed
// (the program file or a checksum list), or, when Signed is "", a
// clearsigned checksum list ("sha256sum.txt.asc").
type SignatureFile struct {
	Name, Signed string
}

// SignatureFiles returns a release's signature files for file (6b.1): its
// own (".asc", ".sig", ".gpg"), those of the checksum lists that may name
// it (ChecksumLists), and clearsigned lists: a list's name with a
// signature ending, when the release has no file of that name. Whether a
// file is really a signature, or a clearsigned list, is read from its
// contents. The lists themselves are checked for a clearsigned message
// too, whatever their name (S3.2).
func SignatureFiles(names []string, file string) []SignatureFile {
	has := func(n string) bool { return slices.Contains(names, n) }
	var files []SignatureFile
	for _, signed := range append([]string{file}, ChecksumLists(names, file)...) {
		for _, e := range sigEndings {
			if has(signed + e) {
				files = append(files, SignatureFile{signed + e, signed})
			}
		}
	}
	for _, n := range names {
		for _, e := range sigEndings {
			stem, ok := strings.CutSuffix(n, e)
			if !ok || has(stem) || otherFilesList(stem, names) || !releaseWideList(stem) {
				continue
			}
			files = append(files, SignatureFile{Name: n})
		}
	}
	return files
}

// releaseWideList reports whether name looks like a release-wide checksum
// list of a hash relup uses.
func releaseWideList(name string) bool {
	if _, other := listKind(name); other {
		return false
	}
	lower := strings.ToLower(name)
	return hasWord(lower, listWords) || hasEnding(strings.TrimSuffix(lower, ".txt"), listEndings)
}

// Covering returns the signatures that vouch for file (6b.1): those on
// file itself, and those on a checksum list among matched (the lists that
// named file and matched, from CheckLists). A text signature on file
// itself doesn't count: it ignores line endings, so it passes for another
// script too; it's returned in ignored, with the reason, for the details.
func Covering(sigs []Signature, file string, matched []string) (covering, ignored []Signature) {
	for _, s := range sigs {
		switch {
		case s.Signed == file && s.Text:
			s.Reason = "a text signature on the program file, which doesn't count"
			ignored = append(ignored, s)
		case s.Signed == file, slices.Contains(matched, s.Signed):
			covering = append(covering, s)
		default:
			s.Reason = "on a list that doesn't name this file"
			ignored = append(ignored, s)
		}
	}
	return covering, ignored
}
