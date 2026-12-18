package verify

import (
	"bufio"
	"bytes"
	"cmp"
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
	// SigUnusable: it can't count, whoever made it, and counts as none
	// (6c.3): go-crypto can't read it (an unknown hash or algorithm), it
	// uses a hash or key go-crypto refuses as too weak (SHA-1, MD5, DSA,
	// RSA under 2047 bits …), it's in an armored block that can't be read,
	// or it's on a clearsigned list whose "Hash:" header doesn't name the
	// signature's hash.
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
	// Signer is the fingerprint of the key go-crypto checked it with,
	// the primary key or a subkey. go-crypto picks it by the key ID
	// alone (taken from the issuer fingerprint when the signature names
	// only that) and never compares the fingerprint; for key ID 0 it
	// takes the first key it has. nil when none was found.
	Signer []byte
	// Primary is the primary key's fingerprint, among the keys given,
	// whose key (primary or subkey) made it; nil when none did.
	Primary []byte
	Created time.Time
	Text    bool // a text signature (type 0x01): line endings ignored
	Hash    crypto.Hash
	Result  SigResult
	Reason  string // why, for the verification details (6c.9)
	// Revoked: bad because the key that made it, or its primary key,
	// was revoked by the signature's date or as compromised. At first
	// use such a key is never offered and its signature doesn't block
	// (6b.11; Decide).
	Revoked bool
}

// ErrNotOpenPGP reports a signature file that isn't an OpenPGP signature
// (a minisign or cosign ".sig"): it counts as none (6c.3).
var ErrNotOpenPGP = errors.New("not an OpenPGP signature")

// ErrTooManySignatures reports a signature file with more signatures than
// any project publishes: go-crypto reads the program file once, but hashes
// it once for each signature. It counts as none.
var ErrTooManySignatures = errors.New("too many signatures in one file")

// maxSignatures is the most signatures one file may hold.
const maxSignatures = 16

// CheckDetached checks every signature in sig, a detached signature file
// (binary, or armored in one block or several), over signed, against keys
// (6b.8). Each signature gets its own result: one good signature never
// hides a bad one, since go-crypto reports no error overall when any one
// is good, and one that can't be read never hides the others
// (readSignatures). Each signature is checked with a copy of the keys of
// its own (freshRing). now is this computer's clock. It stops when ctx is
// done.
//
// A file holding a clearsigned message ("X.asc" beside a plain "X", both
// the same list) fails with ErrClearsigned: it's checked with
// CheckClearsigned, over its own signed text, never as a signature of
// another file.
func CheckDetached(ctx context.Context, keys openpgp.EntityList, signed io.Reader, sig []byte, now time.Time) ([]Signature, error) {
	if hasClearsignedMarker(sig) {
		return nil, ErrClearsigned
	}
	blocks, lost, err := unarmor(sig)
	if err != nil {
		return nil, err
	}
	return checkBlocks(ctx, keys, signed, blocks, lost, now)
}

// checkBlocks is CheckDetached on blocks of binary packets, with lost
// blocks that couldn't be read (unarmor). CheckClearsigned calls it on its
// signature's packets, which hold binary bytes, never text to look at.
func checkBlocks(ctx context.Context, keys openpgp.EntityList, signed io.Reader, blocks [][]byte, lost int, now time.Time) ([]Signature, error) {
	raw, unsupported, err := readSignatures(blocks, lost)
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		if len(unsupported) == 0 {
			return nil, ErrNotOpenPGP
		}
		return unsupported, nil
	}
	ring, err := newFreshRing(keys)
	if err != nil {
		return nil, err
	}
	config := &packet.Config{Time: func() time.Time { return now }}
	md, err := openpgp.VerifyDetachedSignatureReader(ring, signed, bytes.NewReader(raw), config)
	if err != nil {
		if len(unsupported) > 0 {
			return unsupported, nil
		}
		return nil, fmt.Errorf("%v: %w", err, ErrNotOpenPGP)
	}
	if err := copyStopping(ctx, io.Discard, md.UnverifiedBody); err != nil {
		if ctx.Err() != nil {
			return nil, err
		}
		return nil, fmt.Errorf("checking a signature: %w", err)
	}
	if ring.err != nil {
		return nil, ring.err
	}
	var sigs []Signature
	for _, c := range md.SignatureCandidates {
		// Only signatures of a file count: a key's certifications (a
		// public key given as a ".sig") are no signature of it.
		if c.SigType != packet.SigTypeBinary && c.SigType != packet.SigTypeText {
			continue
		}
		sigs = append(sigs, signature(c, now))
	}
	sigs = append(sigs, unsupported...)
	if len(sigs) == 0 {
		return nil, ErrNotOpenPGP
	}
	return sigs, nil
}

// A freshRing hands go-crypto a new copy of the keys at each lookup, so each
// signature is checked with a key of its own: go-crypto stores the result of
// checking a key's self-signatures, which depends on the date, on the key,
// so one signature's date would decide the next one's check. It holds the
// keys written out; one that can't be read back is an error (err), never the
// shared key.
type freshRing struct {
	keys [][]byte
	err  error
}

func newFreshRing(keys openpgp.EntityList) (*freshRing, error) {
	r := &freshRing{}
	for _, k := range keys {
		data, err := SerializeKey(k)
		if err != nil {
			return nil, err
		}
		r.keys = append(r.keys, data)
	}
	return r, nil
}

// copies returns a new copy of every key.
func (r *freshRing) copies() openpgp.EntityList {
	var el openpgp.EntityList
	for _, data := range r.keys {
		keys, err := openpgp.ReadKeyRing(bytes.NewReader(data))
		if err != nil || len(keys) != 1 {
			r.err = cmp.Or(r.err, fmt.Errorf("copying a key: %v", err))
			continue
		}
		el = append(el, keys[0])
	}
	return el
}

// KeysById is openpgp.EntityList's, on new copies.
func (r *freshRing) KeysById(id uint64) []openpgp.Key { return r.copies().KeysById(id) }

// EntitiesById is openpgp.EntityList's, on new copies.
func (r *freshRing) EntitiesById(id uint64) []*openpgp.Entity { return r.copies().EntitiesById(id) }

// readSignatures reads the signature packets of each block before anything
// is checked. It returns those go-crypto can check, joined, and the rest
// as unusable, with the reason: one go-crypto can't read (an unsupported
// hash or algorithm, which it skips without a word; a broken packet) or
// one that names no key at all, either of which would make go-crypto
// refuse the whole file. After a packet whose header can't be read, the
// rest of its block is no packet and ends there; lost blocks (unarmor) are
// unusable too. More than maxSignatures refuse the file; a file in which
// no signature can be found at all isn't OpenPGP.
func readSignatures(blocks [][]byte, lost int) (raw []byte, unusable []Signature, err error) {
	n := 0            // signatures, usable or not
	found := lost > 0 // any sign that the file is OpenPGP
	use := func(reason string) {
		n++
		unusable = append(unusable, Signature{Result: SigUnusable, Reason: reason})
	}
	for range lost {
		use("in an armored block relup can't read")
	}
	var first error
	for _, b := range blocks {
		br := bytes.NewReader(b)
		r := packet.NewReader(br)
		for n <= maxSignatures {
			start := len(b) - br.Len()
			p, err := r.NextWithUnsupported()
			if errors.Is(err, io.EOF) {
				// go-crypto's reader also ends with io.EOF at a packet
				// whose body is empty and must not be (a marker packet
				// with no body); the next packet starts after it.
				if br.Len() == 0 || len(b)-br.Len() == start {
					break
				}
				r = packet.NewReader(br)
				continue
			}
			if err != nil {
				first = cmp.Or(first, err)
				use("a signature relup can't read: " + err.Error())
				// go-crypto reads past a packet it can't parse, so the
				// next one starts where the reader is; a header it can't
				// read leaves it mid-packet (every header byte has its
				// top bit set), and the rest of the block is no packet.
				if rest := len(b) - br.Len(); rest == start || rest == len(b) || b[rest]&0x80 == 0 {
					break
				}
				continue
			}
			switch p := p.(type) {
			case *packet.Signature:
				found = true
				if p.IssuerKeyId == nil {
					use("a signature that names no key")
					continue
				}
				n++
				raw = append(raw, b[start:len(b)-br.Len()]...)
			case *packet.UnsupportedPacket:
				if _, ok := p.IncompletePacket.(*packet.Signature); ok {
					found = true
					use("a signature relup can't check: " + p.Error.Error())
				}
			}
		}
	}
	switch {
	case !found && first != nil:
		return nil, nil, fmt.Errorf("%v: %w", first, ErrNotOpenPGP)
	case !found:
		return nil, nil, ErrNotOpenPGP
	case n > maxSignatures:
		return nil, nil, ErrTooManySignatures
	}
	return raw, unusable, nil
}

// unarmor returns a signature file's blocks of binary packets: the file
// itself, or the body of each of its armored signature blocks, whatever
// text comes between them, and a byte order mark at the start of any line
// (files joined together). lost counts the blocks armor.Decode passed over
// without a word (text in front of the BEGIN line, no blank line after
// the headers): each is a signature that can't be read, never one that
// silently isn't there.
func unarmor(sig []byte) (blocks [][]byte, lost int, err error) {
	text := joinedArmor(sig)
	if armorBlocks(text, "PGP SIGNATURE") == 0 {
		return [][]byte{sig}, 0, nil
	}
	// One buffered reader for every block: armor.Decode reads ahead.
	r := bufio.NewReader(bytes.NewReader(text))
	found := 0
	for {
		block, err := armor.Decode(r)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			break
		}
		if block.Type != "PGP SIGNATURE" {
			continue
		}
		body, err := io.ReadAll(block.Body)
		if err != nil {
			continue // a body that can't be decoded: a lost block
		}
		found++
		blocks = append(blocks, body)
	}
	lost = max(0, armorBlocks(text, "PGP SIGNATURE")-found)
	if len(blocks) == 0 && lost == 0 {
		return nil, 0, ErrNotOpenPGP
	}
	return blocks, lost, nil
}

// armorBlocks counts text's lines that start a block of type typ: those
// armor.Decode takes for one, by its own rule (after spaces, "-----BEGIN ",
// the type, and any five bytes: it never checks they're dashes), and those
// holding the full BEGIN line after other text, which it passes over.
// Every block it passes over, or can't decode, is then counted as lost,
// and none it takes is missed.
func armorBlocks(text []byte, typ string) int {
	const start = "-----BEGIN "
	full := []byte(start + typ + "-----")
	n := 0
	for line := range bytes.Lines(text) {
		line = bytes.TrimSpace(line)
		taken := len(line) > len(start)+5 && bytes.HasPrefix(line, []byte(start)) && string(line[len(start):len(line)-5]) == typ
		if taken || bytes.Contains(line, full) {
			n++
		}
	}
	return n
}

// joinedArmor prepares data, armored files maybe joined together, for
// armor.Decode: a byte order mark is removed from the start of every line,
// where armor.Decode would pass the block after it over without a word.
// What it still passes over (text in front of a BEGIN line) the callers
// count, from the BEGIN lines left.
func joinedArmor(data []byte) []byte {
	return bytes.ReplaceAll(bytes.TrimPrefix(data, []byte("\uFEFF")), []byte("\n\uFEFF"), []byte("\n"))
}

func signature(c *openpgp.SignatureCandidate, now time.Time) Signature {
	s := Signature{Issuer: c.IssuerFingerprint, KeyID: c.IssuerKeyId, Hash: c.HashAlgorithm, Text: c.SigType == packet.SigTypeText}
	if p := c.CorrespondingSig; p != nil {
		s.Created = p.CreationTime
		s.Text = p.SigType == packet.SigTypeText
		s.Hash = p.Hash
		if len(s.Issuer) == 0 {
			s.Issuer = p.IssuerFingerprint
		}
	}
	e := c.SignedByEntity
	err := c.SignatureError
	if c.SignedBy != nil {
		s.Signer = c.SignedBy.PublicKey.Fingerprint
	}
	if e == nil || errors.Is(err, pgperrors.ErrUnknownIssuer) {
		s.Result, s.Reason = SigNoKey, "made by a key relup doesn't have"
		return s
	}
	if reason := weak(e, s, err); reason != "" {
		s.Result, s.Reason = SigUnusable, reason
		return s
	}
	// go-crypto picks the key by the issuer's key ID, which a v4
	// signature can carry unsigned. A failed check by the picked key is
	// bad by it, whatever the issuer fields say (6b.5; relup only adds
	// rejections, 6b.8). A good one counts for it only if the signature
	// names a key at all (go-crypto takes key ID 0 for any key) and, when
	// it names a fingerprint, that one is the picked key's own, not
	// another key of the same entity: the date rules judge the key it
	// names (6b.6).
	if err == nil && (s.KeyID == 0 && len(s.Issuer) == 0 || len(s.Signer) == 0 || len(s.Issuer) > 0 && !bytes.Equal(s.Issuer, s.Signer)) {
		s.Result, s.Reason = SigNoKey, "it names no key, or another key than the one it was checked with"
		return s
	}
	s.Primary = e.PrimaryKey.Fingerprint
	switch {
	case err == nil:
		s.Result, s.Reason = SigGood, "good signature"
	case s.Created.After(now):
		s.Result, s.Reason = SigBad, "dated after this computer's clock ("+s.Created.UTC().Format(time.DateOnly)+")"
	default:
		s.Result, s.Reason = SigBad, badReason(e, s, err)
		s.Revoked = s.Reason == revokedReason
	}
	return s
}

// revokedReason is badReason's reason for a signature by a revoked key.
const revokedReason = "made by a revoked key"

// weak returns why go-crypto refused a signature by e as too weak to
// trust, or "": a hash it rejects for messages (SHA-1, MD5, RIPEMD-160),
// or a key of an algorithm or size it rejects (DSA, ElGamal, RSA under
// 2047 bits, secp256k1), the primary key or the signing subkey the
// signature names. Such a signature can't be checked, so it counts as
// none (6c.3), never as bad. go-crypto rejects the hash only after the
// signature itself checked out, so any other failure with a weak hash
// stays bad (6b.5); it skips a weak subkey without a word, so relup
// judges the subkey by go-crypto's own rules, when the subkey was valid at
// the signature's date (a revoked one stays bad).
func weak(e *openpgp.Entity, s Signature, err error) string {
	if err == nil {
		return ""
	}
	if se, ok := errors.AsType[pgperrors.SignatureError](err); ok && strings.HasPrefix(string(se), "insecure message hash algorithm") {
		name := hashNames[s.Hash]
		if name == "" {
			name = "an old one"
		}
		return "made with a hash too weak to trust (" + name + ")"
	}
	const weakKey = "made by a key too weak to trust (an old algorithm or a short key)"
	if _, ok := errors.AsType[pgperrors.WeakAlgorithmError](err); ok {
		return weakKey
	}
	if k := signerOf(e, s); k != nil && k != e.PrimaryKey && tooWeak(k) && keyStateAt(e, s) == nil {
		return weakKey
	}
	return ""
}

// tooWeak reports whether go-crypto refuses k for its algorithm or size,
// by the rules of its default settings (checkKeyRequirements in its v2
// keys.go).
func tooWeak(k *packet.PublicKey) bool {
	var c packet.Config
	if c.RejectPublicKeyAlgorithm(k.PubKeyAlgo) {
		return true
	}
	switch k.PubKeyAlgo {
	case packet.PubKeyAlgoRSA, packet.PubKeyAlgoRSASignOnly:
		bits, err := k.BitLength()
		return err != nil || bits < c.MinimumRSABits()
	case packet.PubKeyAlgoECDH, packet.PubKeyAlgoEdDSA, packet.PubKeyAlgoECDSA:
		curve, err := k.Curve()
		return err != nil || c.RejectCurve(curve)
	}
	return false
}

// keyStateAt returns why e's key that made s (the primary key or the
// subkey s names) wasn't valid at s's date, or nil.
func keyStateAt(e *openpgp.Entity, s Signature) error {
	if _, err := e.VerifyPrimaryKey(s.Created, nil); err != nil {
		return err
	}
	for i := range e.Subkeys {
		sk := &e.Subkeys[i]
		if signerOf(e, s) == sk.PublicKey {
			_, err := sk.Verify(s.Created, nil)
			return err
		}
	}
	return nil
}

// badReason says why a signature by e failed: the key's state at the
// signature's date when that is the cause (go-crypto reports an expired
// or revoked signing subkey only as "no valid signing key"), otherwise
// go-crypto's own words.
func badReason(e *openpgp.Entity, s Signature, err error) string {
	e, copyErr := freshCopy(e) // a check at s's date on a key of its own
	if copyErr != nil {
		return "bad signature: " + err.Error()
	}
	keyErr := keyStateAt(e, s)
	switch {
	case errors.Is(keyErr, pgperrors.ErrKeyRevoked) || errors.Is(err, pgperrors.ErrKeyRevoked):
		return revokedReason
	case errors.Is(keyErr, pgperrors.ErrKeyExpired) || errors.Is(err, pgperrors.ErrKeyExpired):
		return "made by a key that had expired by the signature's date"
	case keyErr != nil:
		return "made by a key that wasn't valid at the signature's date: " + keyErr.Error()
	}
	return "bad signature: " + err.Error()
}

// signerOf returns e's key that made s: the one go-crypto checked it
// with (Signer) or, when it found none, the one s's key ID names, or
// with no key ID the one its fingerprint names; nil if e has none.
func signerOf(e *openpgp.Entity, s Signature) *packet.PublicKey {
	switch {
	case len(s.Signer) > 0:
		return keyOf(e, s.Signer, 0)
	case s.KeyID != 0:
		return keyOf(e, nil, s.KeyID)
	default:
		return keyOf(e, s.Issuer, 0)
	}
}

// keyOf returns e's key (primary or subkey) with the fingerprint fpr or,
// without one, the key ID id; nil if e has none.
func keyOf(e *openpgp.Entity, fpr []byte, id uint64) *packet.PublicKey {
	keys := []*packet.PublicKey{e.PrimaryKey}
	for _, sk := range e.Subkeys {
		keys = append(keys, sk.PublicKey)
	}
	for _, k := range keys {
		if len(fpr) > 0 && bytes.Equal(k.Fingerprint, fpr) || len(fpr) == 0 && id != 0 && k.KeyId == id {
			return k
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
// checksums may count: anything before or after the message is ignored.
// The text comes back even when the signatures can't be read (err then
// says why), since its checksums still count. A byte order mark, or
// spaces around the first line, are taken as ParseChecksums takes them.
//
// The "Hash:" header isn't signed: when present it must name each
// signature's hash, or a good signature, or one from no key, becomes
// unusable; a bad one stays bad (relup only adds rejections). With no
// header (RFC 9580 makes it optional) the signature's own hash is used.
func CheckClearsigned(ctx context.Context, keys openpgp.EntityList, data []byte, now time.Time) (text []byte, sigs []Signature, err error) {
	block, _ := clearsign.Decode(normalizeMarker(data))
	if block == nil || block.ArmoredSignature == nil {
		return nil, nil, ErrNotClearsigned
	}
	sig, err := io.ReadAll(block.ArmoredSignature.Body)
	if err != nil {
		return block.Plaintext, nil, ErrNotOpenPGP
	}
	sigs, err = checkBlocks(ctx, keys, bytes.NewReader(block.Bytes), [][]byte{sig}, 0, now)
	if err != nil {
		return block.Plaintext, nil, err
	}
	var named []string
	for _, v := range block.Headers.Values("Hash") {
		for h := range strings.SplitSeq(v, ",") {
			named = append(named, strings.ToUpper(strings.TrimSpace(h)))
		}
	}
	if len(named) > 0 {
		for i := range sigs {
			if (sigs[i].Result == SigGood || sigs[i].Result == SigNoKey) && !slices.Contains(named, hashNames[sigs[i].Hash]) {
				sigs[i].Result, sigs[i].Reason = SigUnusable, "the list's Hash: header doesn't name the signature's hash"
			}
		}
	}
	return block.Plaintext, sigs, nil
}

// normalizeMarker removes a byte order mark and the spaces around the
// first clearsigned-message line (markerLine), which clearsign.Decode
// wants alone on its line.
func normalizeMarker(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))
	var out []byte
	done := false
	for line := range bytes.Lines(data) {
		if !done && markerLine(string(line)) {
			line, done = []byte(clearsignedMarker+"\n"), true
		}
		out = append(out, line...)
	}
	return out
}

// hashNames are the hashes' names in a "Hash:" header (RFC 9580, 7.1).
var hashNames = map[crypto.Hash]string{
	crypto.MD5: "MD5", crypto.SHA1: "SHA1", crypto.RIPEMD160: "RIPEMD160",
	crypto.SHA224: "SHA224", crypto.SHA256: "SHA256", crypto.SHA384: "SHA384", crypto.SHA512: "SHA512",
	crypto.SHA3_256: "SHA3-256", crypto.SHA3_512: "SHA3-512",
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
// clearsigned checksum list ("sha256sum.txt.asc", "app.tar.gz.sha256.asc").
type SignatureFile struct {
	Name, Signed string
}

// SignatureFiles returns a release's signature files for file (6b.1): its
// own (".asc", ".sig", ".gpg", in any case), those of the checksum lists
// that may name it (ChecksumLists), and clearsigned lists: file's own list
// or a release-wide one with a signature ending, when the release has no
// file of that name. Whether a file is really a signature, or a
// clearsigned list, is read from its contents. The checksum lists
// (ChecksumLists) may be clearsigned too, whatever their name:
// CheckClearsigned reads them.
func SignatureFiles(names []string, file string) []SignatureFile {
	has := func(n string) bool { return slices.Contains(names, n) }
	var files []SignatureFile
	signedFiles := append([]string{file}, ChecksumLists(names, file)...)
	for _, n := range names {
		stem, ok := cutSigEnding(n)
		switch {
		case !ok:
		case slices.Contains(signedFiles, stem):
			files = append(files, SignatureFile{n, stem})
		case has(stem):
		case namedAfter(stem, file), !otherFilesList(stem, names) && releaseWideList(stem):
			files = append(files, SignatureFile{Name: n})
		}
	}
	return files
}

// cutSigEnding returns name without its signature ending, in any case.
func cutSigEnding(name string) (string, bool) {
	for _, e := range sigEndings {
		if len(name) > len(e) && strings.EqualFold(name[len(name)-len(e):], e) {
			return name[:len(name)-len(e)], true
		}
	}
	return name, false
}

// releaseWideList reports whether name looks like a release-wide checksum
// list of a hash relup uses.
func releaseWideList(name string) bool {
	if _, other := releaseKind(name); other {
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
			s.Reason = "on a checksum list that doesn't name this file, or whose checksum didn't match"
			ignored = append(ignored, s)
		}
	}
	return covering, ignored
}
