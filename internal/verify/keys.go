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
// and skipped says why, for the verification details. A file with no key
// fails with ErrNoKey.
func ReadKeys(data []byte) (keys openpgp.EntityList, skipped []string, err error) {
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))
	if !bytes.Contains(data, []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----")) {
		keys, err := openpgp.ReadKeyRing(bytes.NewReader(data))
		if err != nil || len(keys) == 0 {
			return nil, nil, fmt.Errorf("%w: %v", ErrNoKey, err)
		}
		return keys, nil, nil
	}
	// One buffered reader for every block: armor.Decode reads ahead.
	r := bufio.NewReader(bytes.NewReader(data))
	for {
		block, err := armor.Decode(r)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			skipped = append(skipped, "a block that can't be read: "+err.Error())
			break
		}
		if block.Type != "PGP PUBLIC KEY BLOCK" {
			continue
		}
		el, err := openpgp.ReadKeyRing(block.Body)
		if err != nil {
			skipped = append(skipped, "a key relup can't read: "+err.Error())
			continue
		}
		keys = append(keys, el...)
	}
	if len(keys) == 0 {
		return nil, skipped, fmt.Errorf("%w: %s", ErrNoKey, strings.Join(skipped, "; "))
	}
	return keys, skipped, nil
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
// (6b.2); nil if none signed.
func KeyThatSigned(keys openpgp.EntityList, sigs []Signature) *openpgp.Entity {
	for _, s := range sigs {
		if s.Result != SigGood {
			continue
		}
		for _, k := range keys {
			if bytes.Equal(k.PrimaryKey.Fingerprint, s.Primary) {
				return k
			}
		}
	}
	return nil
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
		return "the project's link " + s.Link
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
// ("keyring-tool"), so a name without such an ending isn't one. Whether
// one really holds a key is read from it.
func KeyFiles(names []string) []string {
	var files []string
	for _, n := range names {
		lower := strings.ToLower(n)
		if lower == "keys" {
			files = append(files, n)
			continue
		}
		for _, e := range []string{".asc", ".gpg", ".pub", ".key", ".txt"} {
			if stem, ok := strings.CutSuffix(lower, e); ok {
				if strings.Contains(stem, "key") {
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

// Facts returns the first-use facts of key from src.
func Facts(key *openpgp.Entity, src KeySource) KeyFacts {
	var owners []string
	for name := range key.Identities {
		owners = append(owners, name)
	}
	sort.Strings(owners)
	return KeyFacts{
		Fingerprint: key.PrimaryKey.Fingerprint,
		Owners:      owners,
		Confirmed:   src.Kind == FromKeyServer && len(owners) > 0,
		Source:      src,
		Created:     key.PrimaryKey.CreationTime,
	}
}

// FirstUse reports whether a key from src can be offered for first use
// (6b.2): one from keys.openpgp.org without a name has no confirmed owner,
// so it adds nothing and counts as not found there.
func FirstUse(key *openpgp.Entity, src KeySource) bool {
	return src.Kind != FromKeyServer || len(key.Identities) > 0
}

// Merge adds to stored what fresh, a newer copy of the same key from any
// source, has that stored's primary key signed (6b.10): key revocations,
// direct-key signatures, self-certifications and their revocations,
// subkeys with their bindings (a signing subkey's back-signature checked
// by go-crypto), and subkey revocations. Each is checked against the
// stored primary key before it's added; nothing is ever removed, so a
// revocation, once seen, stays. Duplicates are found by their bytes. Added
// signatures are new objects: go-crypto caches a check's result on them.
// changed reports whether anything was added; rejected lists what fresh
// had that the primary key didn't sign.
func Merge(stored, fresh *openpgp.Entity) (changed bool, rejected []string, err error) {
	pk := stored.PrimaryKey
	if !bytes.Equal(pk.Fingerprint, fresh.PrimaryKey.Fingerprint) {
		return false, nil, errors.New("a different primary key")
	}
	add := func(list *[]*packet.VerifiableSignature, s *packet.Signature, what string, check func() error) {
		if hasSig(*list, s) {
			return
		}
		if err := check(); err != nil {
			rejected = append(rejected, what+": "+err.Error())
			return
		}
		*list = append(*list, packet.NewVerifiableSig(s))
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

func hasSig(list []*packet.VerifiableSignature, s *packet.Signature) bool {
	b := sigBytes(s)
	return slices.ContainsFunc(list, func(v *packet.VerifiableSignature) bool { return bytes.Equal(sigBytes(v.Packet), b) })
}

func sigBytes(s *packet.Signature) []byte {
	var buf bytes.Buffer
	if err := s.Serialize(&buf); err != nil {
		return nil
	}
	return buf.Bytes()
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

// ValidAt reports why the key with fingerprint signer (key's primary key
// or one of its subkeys) wasn't valid at at, by go-crypto's rules: expiry,
// self-signatures, bindings, and revocations (hard ones at any date, soft
// ones from their date); nil if it was. The policy adds its own
// rejections on top (Revocations), never removes one of these (6b.8).
func ValidAt(key *openpgp.Entity, signer []byte, at time.Time) error {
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
	// Refreshed: at least one source gave the key; false means "key not
	// refreshed" in the summary.
	Refreshed bool
	// Notes say, for the verification details, what each source gave,
	// what was rejected and why a source failed.
	Notes []string
}

// Refresh merges into key what each of its sources has now (6b.10): each
// of sources (keys.openpgp.org by the primary fingerprint, the user's
// link), and each key file of the new release in releaseFiles (name to
// contents). Any source is safe: Merge adds only what the primary key
// signed. A source that fails is noted and skipped, since an outage must
// not stop every update; only a stop (Ctrl-C) ends the refresh, with its
// error.
func Refresh(ctx context.Context, f *fetch.Client, key *openpgp.Entity, sources []KeySource, releaseFiles map[string][]byte) (Refreshed, error) {
	var r Refreshed
	fpr := key.PrimaryKey.Fingerprint
	merge := func(src KeySource, keys openpgp.EntityList) {
		for _, k := range keys {
			if !bytes.Equal(k.PrimaryKey.Fingerprint, fpr) {
				continue
			}
			r.Refreshed = true
			changed, rejected, err := Merge(key, k)
			if err != nil {
				r.Notes = append(r.Notes, fmt.Sprintf("%v: %v", src, err))
				return
			}
			r.Changed = r.Changed || changed
			for _, x := range rejected {
				r.Notes = append(r.Notes, fmt.Sprintf("%v: rejected %s", src, x))
			}
			return
		}
		r.Notes = append(r.Notes, fmt.Sprintf("%v: the trusted key isn't there", src))
	}
	for _, src := range sources {
		keys, skipped, err := FetchKeys(ctx, f, src, fpr, 0)
		if ctx.Err() != nil {
			return r, ctx.Err()
		}
		for _, s := range skipped {
			r.Notes = append(r.Notes, fmt.Sprintf("%v: skipped %s", src, s))
		}
		if err != nil {
			r.Notes = append(r.Notes, fmt.Sprintf("%v: key not refreshed: %v", src, err))
			continue
		}
		merge(src, keys)
	}
	names := make([]string, 0, len(releaseFiles))
	for name := range releaseFiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		src := KeySource{Kind: FromRelease, Link: name}
		keys, skipped, err := ReadKeys(releaseFiles[name])
		for _, s := range skipped {
			r.Notes = append(r.Notes, fmt.Sprintf("%v: skipped %s", src, s))
		}
		if err != nil {
			r.Notes = append(r.Notes, fmt.Sprintf("%v: %v", src, err))
			continue
		}
		merge(src, keys)
	}
	return r, nil
}
