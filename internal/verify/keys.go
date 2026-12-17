package verify

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"

	"github.com/atom1cpunk/relup/internal/fetch"
)

// ErrNoKey reports a key file, or a source, with no key relup can use.
var ErrNoKey = errors.New("no key found")

// ReadKeys reads every key in a key file (6b.2): armored, in one block or
// several (Brave's key link holds three keys), or binary. A key go-crypto
// can't read (a v4 key without a name from keys.openpgp.org) is skipped,
// and skipped says so, for the verification details: go-crypto skips one
// silently when other keys share its block, so relup counts the primary
// keys itself, and armor.Decode passes over a block with text in front of
// its BEGIN line, so relup counts the blocks too (joinedArmor). A file
// with no key fails with ErrNoKey.
func ReadKeys(data []byte) (keys openpgp.EntityList, skipped []string, err error) {
	const begin = "-----BEGIN PGP PUBLIC KEY BLOCK-----"
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))
	if !bytes.Contains(data, []byte(begin)) {
		keys, skipped = readKeyBlock(data)
		if len(keys) == 0 {
			return nil, skipped, noKey(skipped)
		}
		return keys, skipped, nil
	}
	text := joinedArmor(data)
	// One buffered reader for every block: armor.Decode reads ahead.
	r := bufio.NewReader(bytes.NewReader(text))
	blocks := 0
	for {
		block, err := armor.Decode(r)
		if errors.Is(err, io.EOF) {
			if lost := bytes.Count(text, []byte(begin)) - blocks; lost > 0 {
				skipped = append(skipped, fmt.Sprintf("%d armored block(s) relup can't read", lost))
			}
			break
		}
		if err != nil {
			skipped = append(skipped, "a block that can't be read: "+err.Error())
			break
		}
		if block.Type != "PGP PUBLIC KEY BLOCK" {
			continue
		}
		blocks++
		body, err := io.ReadAll(block.Body)
		if err != nil {
			skipped = append(skipped, "a block that can't be read: "+err.Error())
			continue
		}
		el, s := readKeyBlock(body)
		keys = append(keys, el...)
		skipped = append(skipped, s...)
	}
	if len(keys) == 0 {
		return nil, skipped, noKey(skipped)
	}
	return keys, skipped, nil
}

func noKey(skipped []string) error {
	if len(skipped) == 0 {
		return ErrNoKey
	}
	return fmt.Errorf("%w: %s", ErrNoKey, strings.Join(skipped, "; "))
}

// readKeyBlock reads the keys in one block of packets, saying what it
// skipped: go-crypto's error, or how many of the primary keys in the block
// it left out without one.
func readKeyBlock(data []byte) (openpgp.EntityList, []string) {
	keys, err := openpgp.ReadKeyRing(bytes.NewReader(data))
	if err != nil {
		return nil, []string{"a key relup can't read: " + err.Error()}
	}
	if n := countPrimaryKeys(data) - len(keys); n > 0 {
		return keys, []string{fmt.Sprintf("%d key(s) relup can't read (a v4 key without a name, for one)", n)}
	}
	return keys, nil
}

// countPrimaryKeys counts the primary public keys in a block of packets,
// as far as the packets can be read.
func countPrimaryKeys(data []byte) int {
	n := 0
	r := packet.NewReader(bytes.NewReader(data))
	for {
		p, err := r.NextWithUnsupported()
		if err != nil {
			return n
		}
		if pk, ok := p.(*packet.PublicKey); ok && !pk.IsSubkey {
			n++
		}
	}
}

// SerializeKey returns key's public packets, as relup stores the trusted
// key in state.json (6b.4).
func SerializeKey(key *openpgp.Entity) ([]byte, error) {
	var buf bytes.Buffer
	if err := key.Serialize(&buf); err != nil {
		return nil, fmt.Errorf("saving a key: %v", err)
	}
	return buf.Bytes(), nil
}

// KeyThatSigned returns the key among keys whose good signature is among
// sigs: the only one relup uses and trusts from a file with several keys
// (6b.2); nil if none signed. A file may hold the same key more than once
// (an old export, then a newer one): every copy is merged into a new
// key, so a newer subkey or a revocation is never left out.
func KeyThatSigned(keys openpgp.EntityList, sigs []Signature) (*openpgp.Entity, error) {
	for _, s := range sigs {
		if s.Result != SigGood {
			continue
		}
		var key *openpgp.Entity
		for _, k := range keys {
			if !bytes.Equal(k.PrimaryKey.Fingerprint, s.Primary) {
				continue
			}
			if key == nil {
				c, err := freshCopy(k)
				if err != nil {
					return nil, err
				}
				key = c
				continue
			}
			if _, _, err := Merge(key, k); err != nil {
				return nil, err
			}
		}
		if key != nil {
			return key, nil
		}
	}
	return nil, nil
}

// freshCopy returns key's public part written out and read back: a copy
// that shares nothing with key, no signature object and so no check
// result go-crypto stored on one.
func freshCopy(key *openpgp.Entity) (*openpgp.Entity, error) {
	data, err := SerializeKey(key)
	if err != nil {
		return nil, err
	}
	keys, err := openpgp.ReadKeyRing(bytes.NewReader(data))
	if err != nil || len(keys) != 1 {
		return nil, fmt.Errorf("copying a key: %v", err)
	}
	return keys[0], nil
}

// A SourceKind says where a key came from (6b.2).
type SourceKind int

// The sources, strongest first.
const (
	// FromKeyServer: keys.openpgp.org, which publishes only identities
	// whose email it confirmed.
	FromKeyServer SourceKind = iota + 1
	// FromLink: a link the user gave for the program's key.
	FromLink
	// FromRelease: a key file in the release itself; it proves nothing
	// today, it only protects future updates.
	FromRelease
)

// A KeySource is where a key came from.
type KeySource struct {
	Kind SourceKind
	Link string // FromLink: the user's link; FromRelease: the file's name
}

func (s KeySource) String() string {
	switch s.Kind {
	case FromKeyServer:
		return "keys.openpgp.org"
	case FromLink:
		return "the project's link " + fetch.Redact(s.Link)
	case FromRelease:
		return "a key file in the release (" + s.Link + "): proves nothing on its own"
	}
	return "unknown"
}

// KeyServerPath is the keys.openpgp.org path of the key that made a
// signature: by its fingerprint when the signature names one, otherwise
// by its 16-digit key ID (6b.3). Either finds the whole key from a
// subkey's too (phase 3's experiment).
func KeyServerPath(issuer []byte, keyID uint64) (string, bool) {
	switch {
	case len(issuer) > 0:
		return "/vks/v1/by-fingerprint/" + strings.ToUpper(hex.EncodeToString(issuer)), true
	case keyID != 0:
		return fmt.Sprintf("/vks/v1/by-keyid/%016X", keyID), true
	}
	return "", false
}

// FetchKeys gets keys from a source: keys.openpgp.org by a signature's
// issuer, or the user's link (6b.2). A key the keyserver doesn't have
// fails with ErrNoKey, and so does one it serves without a name, which
// go-crypto can't read: skipped says so.
func FetchKeys(ctx context.Context, f *fetch.Client, src KeySource, issuer []byte, keyID uint64) (keys openpgp.EntityList, skipped []string, err error) {
	var data []byte
	switch src.Kind {
	case FromKeyServer:
		path, ok := KeyServerPath(issuer, keyID)
		if !ok {
			return nil, nil, fmt.Errorf("%w: the signature names no key", ErrNoKey)
		}
		data, err = f.KeyServer(ctx, path)
	case FromLink:
		data, err = f.KeyLink(ctx, src.Link)
	default:
		return nil, nil, fmt.Errorf("keys from %v aren't fetched", src)
	}
	var status *fetch.StatusError
	if errors.As(err, &status) && status.Status == http.StatusNotFound {
		return nil, nil, fmt.Errorf("%w at %v", ErrNoKey, src)
	}
	if err != nil {
		return nil, nil, err
	}
	return ReadKeys(data)
}

// KeyFiles returns the names among a release's files that may be key
// files (6b.2): "KEYS", or a name saying "key" with a key ending (".asc",
// ".gpg", ".pub", ".key", ".txt"). A program's name may say "key" too
// ("keyring-tool"), so a name without such an ending isn't one, nor is
// another file's signature ("keyd-2.4.tar.gz.asc"). Whether one really
// holds a key is read from it.
func KeyFiles(names []string) []string {
	others := make(map[string]bool, len(names))
	for _, n := range names {
		others[strings.ToLower(n)] = true
	}
	var files []string
	for _, n := range names {
		lower := strings.ToLower(n)
		if lower == "keys" {
			files = append(files, n)
			continue
		}
		for _, e := range []string{".asc", ".gpg", ".pub", ".key", ".txt"} {
			if stem, ok := strings.CutSuffix(lower, e); ok {
				if strings.Contains(stem, "key") && !others[stem] {
					files = append(files, n)
				}
				break
			}
		}
	}
	return files
}

// KeyFacts are what the first-use question shows (6b.3).
type KeyFacts struct {
	Fingerprint []byte    // the primary key's
	Owners      []string  // the user IDs it claims, sorted
	Confirmed   bool      // the email was confirmed (keys.openpgp.org only)
	Source      KeySource // where it came from
	Created     time.Time
}

// Facts returns the first-use facts of key from src at now. Only user IDs
// the key certified and didn't revoke by now are its owner claims: go-crypto
// lists every user ID in the key, signed or not.
func Facts(key *openpgp.Entity, src KeySource, now time.Time) KeyFacts {
	owners := validOwners(key, now)
	return KeyFacts{
		Fingerprint: key.PrimaryKey.Fingerprint,
		Owners:      owners,
		Confirmed:   src.Kind == FromKeyServer && len(owners) > 0,
		Source:      src,
		Created:     key.PrimaryKey.CreationTime,
	}
}

// FirstUse reports whether a key from src can be offered for first use at
// now (6b.2): one from keys.openpgp.org without a valid name has no
// confirmed owner, so it adds nothing and counts as not found there.
func FirstUse(key *openpgp.Entity, src KeySource, now time.Time) bool {
	return src.Kind != FromKeyServer || len(validOwners(key, now)) > 0
}

// validOwners returns key's user IDs that are valid at now, sorted,
// checked on a fresh copy of key (go-crypto stores each check's result,
// which depends on the date, on the signature).
func validOwners(key *openpgp.Entity, now time.Time) []string {
	c, err := freshCopy(key)
	if err != nil {
		return nil
	}
	var owners []string
	for name, id := range c.Identities {
		if _, err := id.Verify(now, nil); err == nil {
			owners = append(owners, name)
		}
	}
	sort.Strings(owners)
	return owners
}

// Merge adds to stored what fresh, a newer copy of the same key from any
// source, has that stored's primary key signed (6b.10): key revocations,
// direct-key signatures, self-certifications and their revocations,
// subkeys with their bindings (a signing subkey's back-signature checked
// by go-crypto), and subkey revocations. Each is checked against the
// stored primary key before it's added; nothing is ever removed, so a
// revocation, once seen, stays. Duplicates are found by their signed
// part: the unsigned area of a signature can be changed by anyone, so
// copies that differ only there are one signature. A signature with an
// unsigned area over maxUnsigned, or one that would take the stored key
// over maxKeySize, is rejected: nobody can make the primary key sign more,
// but anyone can pad what it signed. Added signatures are new objects:
// go-crypto caches a check's result on them. changed reports whether
// anything was added; rejected lists what fresh had that was refused.
func Merge(stored, fresh *openpgp.Entity) (changed bool, rejected []string, err error) {
	pk := stored.PrimaryKey
	if !bytes.Equal(pk.Fingerprint, fresh.PrimaryKey.Fingerprint) {
		return false, nil, errors.New("a different primary key")
	}
	have := signedParts(stored)
	size := keySize(stored)
	add := func(list *[]*packet.VerifiableSignature, s *packet.Signature, what string, check func() error) {
		signed, unsigned, n := signedPart(s)
		if have[string(signed)] {
			return
		}
		switch {
		case unsigned > maxUnsigned:
			rejected = append(rejected, fmt.Sprintf("%s: %d bytes of unsigned data", what, unsigned))
			return
		case size+n > maxKeySize:
			rejected = append(rejected, fmt.Sprintf("%s: the key would grow over %d bytes", what, maxKeySize))
			return
		}
		if err := check(); err != nil {
			rejected = append(rejected, what+": "+err.Error())
			return
		}
		*list = append(*list, packet.NewVerifiableSig(s))
		have[string(signed)] = true
		size += n
		changed = true
	}
	for _, r := range fresh.Revocations {
		add(&stored.Revocations, r.Packet, "a key revocation", func() error { return pk.VerifyRevocationSignature(r.Packet) })
	}
	for _, d := range fresh.DirectSignatures {
		add(&stored.DirectSignatures, d.Packet, "a direct-key signature", func() error { return pk.VerifyDirectKeySignature(d.Packet) })
	}
	names := make([]string, 0, len(fresh.Identities))
	for name := range fresh.Identities {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		fid := fresh.Identities[name]
		sid, ok := stored.Identities[name]
		if !ok {
			sid = &openpgp.Identity{Primary: stored, Name: name, UserId: fid.UserId}
		}
		for _, s := range fid.SelfCertifications {
			add(&sid.SelfCertifications, s.Packet, "a certification of "+name, func() error { return pk.VerifyUserIdSignature(name, pk, s.Packet) })
		}
		for _, s := range fid.Revocations {
			add(&sid.Revocations, s.Packet, "a revocation of "+name, func() error { return pk.VerifyUserIdSignature(name, pk, s.Packet) })
		}
		if !ok && len(sid.SelfCertifications) > 0 {
			if stored.Identities == nil {
				stored.Identities = map[string]*openpgp.Identity{}
			}
			stored.Identities[name] = sid
		}
	}
	for _, fs := range fresh.Subkeys {
		i := slices.IndexFunc(stored.Subkeys, func(s openpgp.Subkey) bool {
			return bytes.Equal(s.PublicKey.Fingerprint, fs.PublicKey.Fingerprint)
		})
		ss := &openpgp.Subkey{Primary: stored, PublicKey: fs.PublicKey}
		if i >= 0 {
			ss = &stored.Subkeys[i]
		}
		what := "subkey " + strings.ToUpper(hex.EncodeToString(fs.PublicKey.Fingerprint))
		for _, b := range fs.Bindings {
			add(&ss.Bindings, b.Packet, "a binding of "+what, func() error { return pk.VerifyKeySignature(fs.PublicKey, b.Packet) })
		}
		for _, r := range fs.Revocations {
			add(&ss.Revocations, r.Packet, "a revocation of "+what, func() error { return pk.VerifySubkeyRevocationSignature(r.Packet, fs.PublicKey) })
		}
		if i < 0 && len(ss.Bindings) > 0 {
			stored.Subkeys = append(stored.Subkeys, *ss)
		}
	}
	return changed, rejected, nil
}

// The limits on what a merge may add (6b.10): real keys' unsigned areas
// hold an issuer, at most a back-signature; a real key, every
// self-signature of years included, is a few kilobytes (post-quantum ones
// tens).
const (
	maxUnsigned = 4 << 10
	maxKeySize  = 1 << 20
)

// signedParts returns the signed part of every signature in key.
func signedParts(key *openpgp.Entity) map[string]bool {
	have := map[string]bool{}
	note := func(list []*packet.VerifiableSignature) {
		for _, v := range list {
			signed, _, _ := signedPart(v.Packet)
			have[string(signed)] = true
		}
	}
	note(key.Revocations)
	note(key.DirectSignatures)
	for _, id := range key.Identities {
		note(id.SelfCertifications)
		note(id.Revocations)
	}
	for _, sk := range key.Subkeys {
		note(sk.Bindings)
		note(sk.Revocations)
	}
	return have
}

// keySize is the size of key written out.
func keySize(key *openpgp.Entity) int {
	data, err := SerializeKey(key)
	if err != nil {
		return maxKeySize
	}
	return len(data)
}

// signedPart returns s written out without its unsigned area, the size of
// that area, and s's whole size. A signature go-crypto can't write out, or
// of a version whose layout relup doesn't know, is its whole bytes.
func signedPart(s *packet.Signature) (signed []byte, unsigned, size int) {
	var buf bytes.Buffer
	if err := s.Serialize(&buf); err != nil {
		return nil, 0, 0
	}
	all := buf.Bytes()
	body, ok := packetBody(all)
	if !ok {
		return all, 0, len(all)
	}
	var lenSize int
	switch s.Version {
	case 4:
		lenSize = 2
	case 6:
		lenSize = 4
	default:
		return all, 0, len(all)
	}
	hashedStart := 4 + lenSize
	if len(body) < hashedStart {
		return all, 0, len(all)
	}
	hashed := 0
	for _, b := range body[4:hashedStart] {
		hashed = hashed<<8 | int(b)
	}
	unsignedAt := hashedStart + hashed
	if len(body) < unsignedAt+lenSize {
		return all, 0, len(all)
	}
	for _, b := range body[unsignedAt : unsignedAt+lenSize] {
		unsigned = unsigned<<8 | int(b)
	}
	rest := unsignedAt + lenSize + unsigned
	if len(body) < rest {
		return all, 0, len(all)
	}
	signed = append(slices.Clone(body[:unsignedAt]), body[rest:]...)
	return signed, unsigned, len(all)
}

// packetBody returns the body of one packet as go-crypto writes it: a
// new-format header (RFC 9580, 4.2.1) with a one-, two- or five-octet
// length.
func packetBody(p []byte) ([]byte, bool) {
	if len(p) < 2 || p[0]&0xc0 != 0xc0 {
		return nil, false
	}
	var n, h int
	switch b := int(p[1]); {
	case b < 192:
		n, h = b, 2
	case b < 224 && len(p) >= 3:
		n, h = (b-192)<<8+int(p[2])+192, 3
	case b == 255 && len(p) >= 6:
		n, h = int(p[2])<<24|int(p[3])<<16|int(p[4])<<8|int(p[5]), 6
	default:
		return nil, false
	}
	if len(p) != h+n {
		return nil, false
	}
	return p[h:], true
}

// A Revocation is a revocation of a key or subkey that its primary key
// signed (6b.11): the policy judges it against the release's date.
type Revocation struct {
	// Key is the revoked key's fingerprint: the primary key's, or a
	// subkey's.
	Key []byte
	// Reason is the reason code; HasReason is false when none was given,
	// which counts as compromised.
	Reason    packet.ReasonForRevocation
	HasReason bool
	Text      string // the revoker's own words, outside text
	Created   time.Time
}

// Compromised reports whether r invalidates every signature by the key,
// whatever its date: revoked as compromised, with no reason, or with a
// reason relup doesn't know (6b.11). Superseded or retired keys keep
// their signatures from before the revocation.
func (r Revocation) Compromised() bool {
	return !r.HasReason || r.Reason != packet.KeySuperseded && r.Reason != packet.KeyRetired
}

// Revocations returns key's revocations that its primary key signed.
func Revocations(key *openpgp.Entity) []Revocation {
	pk := key.PrimaryKey
	var revs []Revocation
	note := func(fpr []byte, s *packet.Signature) {
		r := Revocation{Key: fpr, Text: s.RevocationReasonText, Created: s.CreationTime}
		if s.RevocationReason != nil {
			r.Reason, r.HasReason = *s.RevocationReason, true
		}
		revs = append(revs, r)
	}
	for _, r := range key.Revocations {
		if pk.VerifyRevocationSignature(r.Packet) == nil {
			note(pk.Fingerprint, r.Packet)
		}
	}
	for _, sk := range key.Subkeys {
		for _, r := range sk.Revocations {
			if pk.VerifySubkeyRevocationSignature(r.Packet, sk.PublicKey) == nil {
				note(sk.PublicKey.Fingerprint, r.Packet)
			}
		}
	}
	return revs
}

// ErrNoDate reports a check that needs a date and has none: go-crypto
// skips every date check at the zero time, so an expired key would pass.
var ErrNoDate = errors.New("the date is unknown")

// ValidAt reports why the key with fingerprint signer (key's primary key
// or one of its subkeys) wasn't valid at at, by go-crypto's rules: expiry,
// self-signatures, bindings, and revocations (hard ones at any date, soft
// ones from their date); nil if it was. The policy adds its own
// rejections on top (Revocations), never removes one of these (6b.8). A
// zero date is ErrNoDate. The check runs on a fresh copy of key: go-crypto
// stores each signature's result, which depends on the date, on the
// signature, so a key checked at one date would answer for another.
func ValidAt(key *openpgp.Entity, signer []byte, at time.Time) error {
	if at.IsZero() {
		return ErrNoDate
	}
	key, err := freshCopy(key)
	if err != nil {
		return err
	}
	if _, err := key.VerifyPrimaryKey(at, nil); err != nil {
		return err
	}
	if bytes.Equal(signer, key.PrimaryKey.Fingerprint) {
		return nil
	}
	for i := range key.Subkeys {
		if bytes.Equal(key.Subkeys[i].PublicKey.Fingerprint, signer) {
			_, err := key.Subkeys[i].Verify(at, nil)
			return err
		}
	}
	return errors.New("not one of this key's keys")
}

// Fingerprint returns fpr as config.json keeps it: upper-case hex.
func Fingerprint(fpr []byte) string {
	return strings.ToUpper(hex.EncodeToString(fpr))
}

// LoadTrusted reads the trusted key relup stored (state.json) for the
// fingerprint the user trusted (config.json): exactly one key, with that
// primary fingerprint. Anything else (a file restored from another
// time, a key that no longer reads) is an error, never another key.
func LoadTrusted(fingerprint string, data []byte) (*openpgp.Entity, error) {
	keys, err := openpgp.ReadKeyRing(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("the trusted key %s can't be read: %v", fingerprint, err)
	}
	if len(keys) != 1 || Fingerprint(keys[0].PrimaryKey.Fingerprint) != fingerprint {
		return nil, fmt.Errorf("the stored key isn't the trusted key %s", fingerprint)
	}
	return keys[0], nil
}

// A Refreshed says what a refresh of the trusted key brought (6b.10).
type Refreshed struct {
	// Changed: something new was merged into the key.
	Changed bool
	// Refreshed: the key's own source gave it (keys.openpgp.org or the
	// user's link; the release's key files only for a key that came from
	// one, since they prove nothing); false means "key not refreshed" in
	// the summary.
	Refreshed bool
	// Notes say, for the verification details, what each source gave,
	// what was rejected and why a source failed.
	Notes []string
}

// Refresh merges into key what each of its sources has now (6b.10): each
// of sources (keys.openpgp.org by the primary fingerprint, the user's
// link), and each key file of the new release in releaseFiles (name to
// contents). Any source is safe: Merge adds only what the primary key
// signed, from every copy of the key a source has. A source that fails is
// noted and skipped, since an outage must not stop every update; only a
// stop (Ctrl-C) ends the refresh, with its error and what was merged so
// far, which the caller still saves.
func Refresh(ctx context.Context, f *fetch.Client, key *openpgp.Entity, sources []KeySource, releaseFiles map[string][]byte) (Refreshed, error) {
	var r Refreshed
	fpr := key.PrimaryKey.Fingerprint
	merge := func(src KeySource, keys openpgp.EntityList, own bool) {
		found := false
		for _, k := range keys {
			if !bytes.Equal(k.PrimaryKey.Fingerprint, fpr) {
				continue
			}
			found = true
			changed, rejected, err := Merge(key, k)
			if err != nil {
				r.Notes = append(r.Notes, fmt.Sprintf("%v: %v", src, err))
				continue
			}
			r.Changed = r.Changed || changed
			for _, x := range rejected {
				r.Notes = append(r.Notes, fmt.Sprintf("%v: rejected %s", src, x))
			}
		}
		if !found {
			r.Notes = append(r.Notes, fmt.Sprintf("%v: the trusted key isn't there", src))
		}
		r.Refreshed = r.Refreshed || found && own
	}
	for _, src := range sources {
		keys, skipped, err := FetchKeys(ctx, f, src, fpr, 0)
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		if err != nil { // its error says what was skipped
			r.Notes = append(r.Notes, fmt.Sprintf("%v: key not refreshed: %v", src, err))
			continue
		}
		for _, s := range skipped {
			r.Notes = append(r.Notes, fmt.Sprintf("%v: skipped %s", src, s))
		}
		merge(src, keys, true)
	}
	names := make([]string, 0, len(releaseFiles))
	for name := range releaseFiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		src := KeySource{Kind: FromRelease, Link: name}
		keys, skipped, err := ReadKeys(releaseFiles[name])
		if err != nil { // its error says what was skipped
			r.Notes = append(r.Notes, fmt.Sprintf("%v: %v", src, err))
			continue
		}
		for _, s := range skipped {
			r.Notes = append(r.Notes, fmt.Sprintf("%v: skipped %s", src, s))
		}
		merge(src, keys, len(sources) == 0)
	}
	return r, nil
}
