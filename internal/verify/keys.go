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
// with no key fails with ErrNoKey. Every copy of each key gets the
// revocations of it, or of its subkeys, that the file holds apart from it
// (fileRevocations, matchRevocations), so whichever copy go-crypto picks
// to check a signature has them.
func ReadKeys(data []byte) (keys openpgp.EntityList, skipped []string, err error) {
	blocks, skipped := keyBlocks(data, keyBlock)
	for _, b := range blocks {
		el, s := readKeyBlock(b)
		keys = append(keys, el...)
		skipped = append(skipped, s...)
	}
	cands, more := fileRevocations(data)
	if more {
		skipped = append(skipped, leftOut())
	}
	if len(keys) == 0 {
		return nil, skipped, noKey(skipped)
	}
	if len(cands) == 0 {
		return keys, skipped, nil
	}
	budget, all := maxRevocationChecks, true
	for _, group := range byPrimary(keys) {
		notes, complete, err := mergeLone(group, subkeysOf(group), cands, &budget)
		if err != nil {
			return nil, skipped, err
		}
		all = all && complete
		skipped = append(skipped, notes...)
	}
	if !all {
		skipped = append(skipped, tooMany())
	}
	return keys, skipped, nil
}

// MergeRevocations merges into every copy of each key in keys the
// revocations of it, or of its subkeys that made one of sigs, that files,
// the key files its sources gave, hold anywhere (fileRevocations): apart
// from a key, or in a copy go-crypto can't read (a v4 key without a name
// from keys.openpgp.org) or first use drops (FirstUse). Only the subkeys
// that signed are tried, since go-crypto keeps subkeys nobody bound to the
// key: a file full of them would use up maxRevocationChecks, which each key
// has for itself, before the one that counts. notes say what was refused
// or left out, for the verification details.
func MergeRevocations(keys openpgp.EntityList, sigs []Signature, files [][]byte) (notes []string, err error) {
	var cands []loneRevocation
	seen := map[string]bool{}
	for _, data := range files {
		revs, _ := fileRevocations(data) // ReadKeys notes the rest left out
		for _, r := range revs {
			if !seen[r.raw] {
				seen[r.raw] = true
				cands = append(cands, r)
			}
		}
	}
	for _, group := range byPrimary(keys) {
		var signers []*packet.PublicKey
		have := map[string]bool{}
		for _, k := range group {
			for _, s := range sigs {
				if !bytes.Equal(s.Primary, k.PrimaryKey.Fingerprint) {
					continue
				}
				if pk := signerOf(k, s); pk != nil && pk.IsSubkey && !have[string(pk.Fingerprint)] {
					have[string(pk.Fingerprint)] = true
					signers = append(signers, pk)
				}
			}
		}
		budget := maxRevocationChecks
		refused, complete, err := mergeLone(group, signers, cands, &budget)
		if err != nil {
			return notes, err
		}
		notes = append(notes, refused...)
		if !complete {
			notes = append(notes, tooMany())
		}
	}
	return notes, nil
}

// subkeysOf returns the subkeys any copy of one key, group, lists, each
// once.
func subkeysOf(group openpgp.EntityList) []*packet.PublicKey {
	var subs []*packet.PublicKey
	have := map[string]bool{}
	for _, k := range group {
		for _, sk := range k.Subkeys {
			if !have[string(sk.PublicKey.Fingerprint)] {
				have[string(sk.PublicKey.Fingerprint)] = true
				subs = append(subs, sk.PublicKey)
			}
		}
	}
	return subs
}

// byPrimary groups the copies of each key in keys by primary fingerprint,
// in the order each key first comes.
func byPrimary(keys openpgp.EntityList) []openpgp.EntityList {
	var groups []openpgp.EntityList
	at := map[string]int{}
	for _, k := range keys {
		f := string(k.PrimaryKey.Fingerprint)
		i, ok := at[f]
		if !ok {
			i = len(groups)
			at[f] = i
			groups = append(groups, nil)
		}
		groups[i] = append(groups[i], k)
	}
	return groups
}

// mergeLone merges into every copy of one key, group, the revocations
// among cands that its primary key signed (matchRevocations), of the key
// or of one of subs. notes say what Merge refused; complete is false when
// budget ran out.
func mergeLone(group openpgp.EntityList, subs []*packet.PublicKey, cands []loneRevocation, budget *int) (notes []string, complete bool, err error) {
	m, complete := matchRevocations(group[0].PrimaryKey, subs, cands, budget)
	for _, k := range group {
		fresh := m.of(k)
		if fresh == nil {
			continue
		}
		_, rejected, err := Merge(k, fresh)
		if err != nil {
			return notes, complete, err
		}
		for _, r := range rejected {
			notes = append(notes, refusal(k.PrimaryKey.Fingerprint, r))
		}
	}
	return notes, complete, nil
}

// The armored blocks a key file may hold: keys, and revocations armored as
// signatures.
const (
	keyBlock = "PGP PUBLIC KEY BLOCK"
	sigBlock = "PGP SIGNATURE"
)

// keyBlocks returns the blocks of binary packets in a key file: each
// armored block's whose type is among types, or the whole file when it has
// none; skipped says which blocks couldn't be read.
func keyBlocks(data []byte, types ...string) (blocks [][]byte, skipped []string) {
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))
	text := joinedArmor(data)
	count := 0
	for _, t := range types {
		count += armorBlocks(text, t)
	}
	if count == 0 {
		return [][]byte{data}, nil
	}
	// One buffered reader for every block: armor.Decode reads ahead.
	r := bufio.NewReader(bytes.NewReader(text))
	for {
		block, err := armor.Decode(r)
		if errors.Is(err, io.EOF) {
			if lost := count - len(blocks); lost > 0 {
				skipped = append(skipped, fmt.Sprintf("%d armored block(s) relup can't read", lost))
			}
			return blocks, skipped
		}
		if err != nil {
			return blocks, append(skipped, "a block that can't be read: "+err.Error())
		}
		if !slices.Contains(types, block.Type) {
			continue
		}
		body, err := io.ReadAll(block.Body)
		if err != nil {
			// Counted as read: it was found, not lost.
			blocks = append(blocks, nil)
			skipped = append(skipped, "a block that can't be read: "+err.Error())
			continue
		}
		blocks = append(blocks, body)
	}
}

func noKey(skipped []string) error {
	if len(skipped) == 0 {
		return ErrNoKey
	}
	return fmt.Errorf("%w: %s", ErrNoKey, strings.Join(skipped, "; "))
}

// readKeyBlock reads the keys in one block of packets, saying what it
// skipped: go-crypto's error, or how many of the primary keys in the block
// it left out without one. A block with no key at all (a revocation
// published on its own) is said to be one.
func readKeyBlock(data []byte) (openpgp.EntityList, []string) {
	if len(data) == 0 {
		return nil, nil // keyBlocks said why
	}
	if countPrimaryKeys(data) == 0 {
		return nil, []string{"a block with no key in it"}
	}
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
// as far as the packets can be read: those go-crypto can't read too (a
// v3 key, which old KEYS files hold, or a v5 key), since ReadKeyRing
// skips them without a word.
func countPrimaryKeys(data []byte) int {
	n := 0
	eachPacket(data, func(p packet.Packet) {
		if u, ok := p.(*packet.UnsupportedPacket); ok {
			p = u.IncompletePacket
		}
		if pk, ok := p.(*packet.PublicKey); ok && !pk.IsSubkey {
			n++
		}
	})
	return n
}

// eachPacket calls fn with each packet of a block that go-crypto can read
// (an UnsupportedPacket for one it knows but can't use). Like go-crypto's
// own readers it goes on past a packet whose body it can't parse. It stops
// at the end of the block, or when the reader is left where no packet can
// start: no further on, or at a byte without its top bit set, which every
// packet header has. go-crypto's reader ends with io.EOF at a packet whose
// body is empty and must not be (a marker packet with no body); eachPacket
// goes on after it, with a new reader.
func eachPacket(b []byte, fn func(packet.Packet)) {
	br := bytes.NewReader(b)
	r := packet.NewReader(br)
	for {
		start := len(b) - br.Len()
		p, err := r.NextWithUnsupported()
		if errors.Is(err, io.EOF) {
			if br.Len() == 0 || len(b)-br.Len() == start {
				return
			}
			r = packet.NewReader(br)
			continue
		}
		if err != nil {
			// The next packet starts where the reader is; every header
			// byte has its top bit set.
			if rest := len(b) - br.Len(); rest == start || rest == len(b) || b[rest]&0x80 == 0 {
				return
			}
			continue
		}
		fn(p)
	}
}

// SerializeKey returns key's public packets, as relup stores the trusted
// key in state.json (6b.4): in go-crypto's order, with each signature
// written by sigPacket. User IDs are written sorted by name.
func SerializeKey(key *openpgp.Entity) ([]byte, error) {
	var buf bytes.Buffer
	if err := writeKey(&buf, key); err != nil {
		return nil, fmt.Errorf("saving a key: %v", err)
	}
	return buf.Bytes(), nil
}

func writeKey(w *bytes.Buffer, key *openpgp.Entity) error {
	sigs := func(lists ...[]*packet.VerifiableSignature) error {
		for _, list := range lists {
			for _, v := range list {
				p, err := sigPacket(v.Packet)
				if err != nil {
					return err
				}
				w.Write(p)
			}
		}
		return nil
	}
	if err := key.PrimaryKey.Serialize(w); err != nil {
		return err
	}
	if err := sigs(key.Revocations, key.DirectSignatures); err != nil {
		return err
	}
	names := make([]string, 0, len(key.Identities))
	for name := range key.Identities {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		id := key.Identities[name]
		if err := id.UserId.Serialize(w); err != nil {
			return err
		}
		if err := sigs(id.Revocations, id.SelfCertifications, id.OtherCertifications); err != nil {
			return err
		}
	}
	for _, sk := range key.Subkeys {
		if err := sk.PublicKey.Serialize(w); err != nil {
			return err
		}
		if err := sigs(sk.Revocations, sk.Bindings); err != nil {
			return err
		}
	}
	return nil
}

// sigPacket returns s as one packet whose header gives its body's real
// length. go-crypto's Serialize writes the signed area as it was read, but
// computes the header's length from the subpackets written again in their
// shortest form: when a signature's maker wrote a length in more octets
// than needed (RFC 9580, 5.2.3.7, allows it), go-crypto's packet doesn't
// read back.
func sigPacket(s *packet.Signature) ([]byte, error) {
	var buf bytes.Buffer
	if err := s.Serialize(&buf); err != nil {
		return nil, err
	}
	p := buf.Bytes()
	var h int // go-crypto's header: a new-format tag, then 1, 2 or 5 length octets
	switch {
	case len(p) < 2 || p[0]&0xc0 != 0xc0:
		return nil, errors.New("writing a signature: not a new-format packet")
	case p[1] < 192:
		h = 2
	case p[1] < 224:
		h = 3
	case p[1] == 255:
		h = 6
	default:
		return nil, errors.New("writing a signature: a partial length")
	}
	if len(p) < h {
		return nil, errors.New("writing a signature: cut short")
	}
	return slices.Concat(newHeader(p[0], len(p)-h), p[h:]), nil
}

// newHeader returns a new-format packet header (RFC 9580, 4.2.1) for a
// body of n bytes, tag being the header's first octet.
func newHeader(tag byte, n int) []byte {
	switch {
	case n < 192:
		return []byte{tag, byte(n)} //nolint:gosec // G115: n < 192
	case n < 8384:
		return []byte{tag, byte((n-192)>>8) + 192, byte(n - 192)} //nolint:gosec // G115: 192 <= n < 8384
	}
	return []byte{tag, 0xff, byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)} //nolint:gosec // G115: a signature from a key file of at most a few MiB
}

// KeyThatSigned returns the key among keys whose good signature is among
// sigs: the only one relup uses and trusts from a file with several keys
// (6b.2); nil if none signed. The key is its bare primary key with every
// copy of it in keys merged in (Merge), since a file may hold the same key
// more than once (an old export, then a newer one): it has Merge's limits
// and no other people's certifications. notes say what Merge refused, for
// the verification details (6c.9).
func KeyThatSigned(keys openpgp.EntityList, sigs []Signature) (key *openpgp.Entity, notes []string, err error) {
	for _, s := range sigs {
		if s.Result != SigGood {
			continue
		}
		for _, k := range keys {
			if !bytes.Equal(k.PrimaryKey.Fingerprint, s.Primary) {
				continue
			}
			c, err := freshCopy(k)
			if err != nil {
				return nil, nil, err
			}
			if key == nil {
				key = &openpgp.Entity{PrimaryKey: c.PrimaryKey, Identities: map[string]*openpgp.Identity{}}
			}
			_, rejected, err := Merge(key, c)
			if err != nil {
				return nil, nil, err
			}
			for _, r := range rejected {
				notes = append(notes, refusal(k.PrimaryKey.Fingerprint, r))
			}
		}
		if key != nil {
			// What Merge refused may leave a key go-crypto won't read
			// (a v4 key with no user ID), one without the subkey that
			// signed (a binding refused), or one whose signing key it
			// keeps wasn't valid at the signature's date (an extension
			// refused); such a key isn't returned.
			if _, err := freshCopy(key); err != nil {
				return nil, notes, fmt.Errorf("the key that signed can't be kept: %v", err)
			}
			signer := signerOf(key, s)
			if signer == nil {
				return nil, notes, errors.New("the key that signed can't be kept: its signing key was refused")
			}
			if err := ValidAt(key, signer.Fingerprint, s.Created); err != nil {
				return nil, notes, fmt.Errorf("the key that signed can't be kept: with what relup keeps of it, it wasn't valid at the signature's date: %v", err)
			}
			return key, notes, nil
		}
	}
	return nil, nil, nil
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
// signature: by its fingerprint when the signature names one, otherwise by
// its 16-digit key ID (6b.3). Either finds the whole key from a subkey's
// too.
func KeyServerPath(issuer []byte, keyID uint64) (string, bool) {
	switch {
	case len(issuer) > 0:
		return "/vks/v1/by-fingerprint/" + strings.ToUpper(hex.EncodeToString(issuer)), true
	case keyID != 0:
		return fmt.Sprintf("/vks/v1/by-keyid/%016X", keyID), true
	}
	return "", false
}

// FetchKeyFile gets the key file a source has: keys.openpgp.org's for a
// signature's issuer, or the user's link (6b.2). None there fails with
// ErrNoKey.
func FetchKeyFile(ctx context.Context, f *fetch.Client, src KeySource, issuer []byte, keyID uint64) ([]byte, error) {
	var data []byte
	var err error
	switch src.Kind {
	case FromKeyServer:
		path, ok := KeyServerPath(issuer, keyID)
		if !ok {
			return nil, fmt.Errorf("%w: the signature names no key", ErrNoKey)
		}
		data, err = f.KeyServer(ctx, path)
	case FromLink:
		data, err = f.KeyLink(ctx, src.Link)
	default:
		return nil, fmt.Errorf("keys from %v aren't fetched", src)
	}
	var status *fetch.StatusError
	if errors.As(err, &status) && status.Status == http.StatusNotFound {
		return nil, fmt.Errorf("%w at %v", ErrNoKey, src)
	}
	return data, err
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
	Fingerprint []byte   // the primary key's
	Owners      []string // the user IDs it claims, sorted
	// Confirmed are the owners whose email keys.openpgp.org confirmed: the
	// ones its own copy of the key holds (it publishes no others). Facts
	// leaves it empty: a key merged from several sources may claim more,
	// so the caller fills it from that copy.
	Confirmed []string
	Source    KeySource // where it came from
	Created   time.Time
}

// Facts returns the first-use facts of key from src at now. Only user IDs
// the key certified and didn't revoke by now are its owner claims: go-crypto
// lists every user ID in the key, signed or not.
func Facts(key *openpgp.Entity, src KeySource, now time.Time) KeyFacts {
	return KeyFacts{
		Fingerprint: key.PrimaryKey.Fingerprint,
		Owners:      validOwners(key, now),
		Source:      src,
		Created:     key.PrimaryKey.CreationTime,
	}
}

// maxOwner is how many characters of an owner relup shows and keeps: real
// ones are far shorter, and a user ID may be of any length.
const maxOwner = 200

// ShortOwner returns a key's owner as relup shows and saves it: valid
// UTF-8 (a user ID can be any bytes, and JSON takes nothing else), and one
// over maxOwner characters cut in the middle, so the email address at its
// end stays.
func ShortOwner(owner string) string {
	r := []rune(strings.ToValidUTF8(owner, "\uFFFD"))
	if len(r) <= maxOwner {
		return string(r)
	}
	return string(r[:maxOwner/2-1]) + "…" + string(r[len(r)-maxOwner/2:])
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
// revocation, once seen, stays. Other people's certifications are never
// taken.
//
// Duplicates are found by what the signature covers (signedPart): its
// kind, algorithms and signed area, for that user ID or subkey. Anyone
// can change the rest (the unsigned area, a v4 signature's hash tag, how
// its numbers are written) and keep it valid.
//
// Size limits: anyone can pad what the key signed, and whoever holds the
// key can sign more. A signature with an unsigned area over maxUnsigned,
// or one that would take the stored key over maxKeySize, is rejected,
// except a revocation of the key or a subkey: one is never refused for
// size (a full key must still take its revocation), and its unsigned area,
// over maxUnsigned, is dropped instead (nothing there counts). Added
// signatures are new objects: go-crypto caches a check's result on them.
// changed reports whether anything was added; rejected lists what fresh
// had that was refused.
func Merge(stored, fresh *openpgp.Entity) (changed bool, rejected []string, err error) {
	pk := stored.PrimaryKey
	if !bytes.Equal(pk.Fingerprint, fresh.PrimaryKey.Fingerprint) {
		return false, nil, errors.New("a different primary key")
	}
	have := signedParts(stored)
	size := keySize(stored)
	add := func(list *[]*packet.VerifiableSignature, of string, s *packet.Signature, what string, revocation bool, check func(*packet.Signature) error) {
		signed, unsigned, n, ok := signedPart(s)
		if !ok {
			rejected = append(rejected, what+": a signature relup can't read")
			return
		}
		id := of + "\x00" + string(signed)
		if have[id] {
			return
		}
		switch {
		case unsigned > maxUnsigned && revocation:
			bare, err := withoutUnsigned(s)
			if err != nil {
				rejected = append(rejected, what+": "+err.Error())
				return
			}
			s = bare
			_, _, n, _ = signedPart(s)
		case unsigned > maxUnsigned:
			rejected = append(rejected, fmt.Sprintf("%s: %d bytes of unsigned data", what, unsigned))
			return
		case size+n > maxKeySize && !revocation:
			rejected = append(rejected, fmt.Sprintf("%s: the key would grow over %d bytes", what, maxKeySize))
			return
		}
		if err := check(s); err != nil {
			rejected = append(rejected, what+": "+err.Error())
			return
		}
		*list = append(*list, packet.NewVerifiableSig(s))
		have[id] = true
		size += n
		changed = true
	}
	for _, r := range fresh.Revocations {
		add(&stored.Revocations, "", r.Packet, "a key revocation", true, pk.VerifyRevocationSignature)
	}
	for _, d := range fresh.DirectSignatures {
		add(&stored.DirectSignatures, "", d.Packet, "a direct-key signature", false, pk.VerifyDirectKeySignature)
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
		byKey := func(s *packet.Signature) error { return pk.VerifyUserIdSignature(name, pk, s) }
		for _, s := range fid.SelfCertifications {
			add(&sid.SelfCertifications, "uid "+name, s.Packet, "a certification of "+name, false, byKey)
		}
		for _, s := range fid.Revocations {
			add(&sid.Revocations, "uid "+name, s.Packet, "a revocation of "+name, false, byKey)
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
		fpr := Fingerprint(fs.PublicKey.Fingerprint)
		what := "subkey " + fpr
		for _, b := range fs.Bindings {
			add(&ss.Bindings, "subkey "+fpr, b.Packet, "a binding of "+what, false, func(s *packet.Signature) error { return pk.VerifyKeySignature(fs.PublicKey, s) })
		}
		for _, r := range fs.Revocations {
			add(&ss.Revocations, "subkey "+fpr, r.Packet, "a revocation of "+what, true, func(s *packet.Signature) error { return pk.VerifySubkeyRevocationSignature(s, fs.PublicKey) })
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

// signedParts returns what each signature in key covers, as Merge keys
// it: the user ID or subkey it belongs to, then its signedPart.
func signedParts(key *openpgp.Entity) map[string]bool {
	have := map[string]bool{}
	note := func(of string, list []*packet.VerifiableSignature) {
		for _, v := range list {
			if signed, _, _, ok := signedPart(v.Packet); ok {
				have[of+"\x00"+string(signed)] = true
			}
		}
	}
	note("", key.Revocations)
	note("", key.DirectSignatures)
	for name, id := range key.Identities {
		note("uid "+name, id.SelfCertifications)
		note("uid "+name, id.Revocations)
	}
	for _, sk := range key.Subkeys {
		fpr := Fingerprint(sk.PublicKey.Fingerprint)
		note("subkey "+fpr, sk.Bindings)
		note("subkey "+fpr, sk.Revocations)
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

// signedPart returns what s covers as written out (RFC 9580, 5.2.3): its
// version, kind, algorithms and signed area, without the unsigned area,
// the hash tag, the salt or the signature's numbers, which anyone can
// change in a valid signature (go-crypto checks no v4 hash tag, and reads
// a number with leading zeros or a wrong bit count as the same number).
// It also returns the unsigned area's size and s's whole size. ok is
// false for a signature go-crypto can't write out, or of a version whose
// layout relup doesn't know (only v4 and v6 are read).
func signedPart(s *packet.Signature) (signed []byte, unsigned, size int, ok bool) {
	body, unsignedAt, _, unsigned, size, ok := sigLayout(s)
	if !ok {
		return nil, 0, 0, false
	}
	return slices.Clone(body[:unsignedAt]), unsigned, size, true
}

// withoutUnsigned returns a copy of s with an empty unsigned area: the
// same signature, since nothing there is signed.
func withoutUnsigned(s *packet.Signature) (*packet.Signature, error) {
	body, unsignedAt, lenSize, unsigned, _, ok := sigLayout(s)
	if !ok {
		return nil, errors.New("a signature relup can't read")
	}
	nb := slices.Concat(body[:unsignedAt], make([]byte, lenSize), body[unsignedAt+lenSize+unsigned:])
	n := len(nb)
	p, err := packet.Read(bytes.NewReader(slices.Concat(newHeader(0xc2, n), nb)))
	if err != nil {
		return nil, fmt.Errorf("dropping its unsigned data: %v", err)
	}
	bare, ok := p.(*packet.Signature)
	if !ok {
		return nil, errors.New("dropping its unsigned data: not a signature")
	}
	return bare, nil
}

// sigLayout returns s's body as go-crypto writes it, where its unsigned
// area's length starts, that length's own size, the area's size, and s's
// whole size; ok is false if s can't be written out or isn't a v4 or v6
// signature.
func sigLayout(s *packet.Signature) (body []byte, unsignedAt, lenSize, unsigned, size int, ok bool) {
	all, err := sigPacket(s)
	if err != nil {
		return nil, 0, 0, 0, 0, false
	}
	body, ok = packetBody(all)
	if !ok {
		return nil, 0, 0, 0, 0, false
	}
	switch s.Version {
	case 4:
		lenSize = 2
	case 6:
		lenSize = 4
	default:
		return nil, 0, 0, 0, 0, false
	}
	hashedStart := 4 + lenSize
	if len(body) < hashedStart {
		return nil, 0, 0, 0, 0, false
	}
	hashed := 0
	for _, b := range body[4:hashedStart] {
		hashed = hashed<<8 | int(b)
	}
	unsignedAt = hashedStart + hashed
	if len(body) < unsignedAt+lenSize {
		return nil, 0, 0, 0, 0, false
	}
	for _, b := range body[unsignedAt : unsignedAt+lenSize] {
		unsigned = unsigned<<8 | int(b)
	}
	if len(body) < unsignedAt+lenSize+unsigned {
		return nil, 0, 0, 0, 0, false
	}
	return body, unsignedAt, lenSize, unsigned, len(all), true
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
	// Refreshed: the source the key first came from (key_from) gave it;
	// false means "key not refreshed" in the summary.
	Refreshed bool
	// Notes say, for the verification details, what each source gave
	// (a line each: the key, with something new or nothing new; not
	// there; or why it failed), what was skipped in a source's file and
	// what was refused.
	Notes []string
}

// Refresh merges into key what each of its sources has now (6b.10): each
// of sources (keys.openpgp.org by the primary fingerprint, the user's
// link), and each key file of the new release in releaseFiles (name to
// contents). Merge adds only what the primary key signed, from every copy
// of the key a source has, and, once every source is read, from the
// revocations the sources hold apart from the key (matchRevocations), so
// a subkey one source adds is matched with a revocation from another.
// Only the source the key first came from, from, refreshes it
// (Refreshed); the others still add what they have. A source that fails
// is noted and skipped, since an outage must not stop every update; only
// a stop (Ctrl-C) ends the refresh, with its error and what was merged so
// far, revocations included, which the caller still saves.
func Refresh(ctx context.Context, f *fetch.Client, key *openpgp.Entity, sources []KeySource, releaseFiles map[string][]byte, from SourceKind) (Refreshed, error) {
	var r Refreshed
	noted := map[string]bool{}
	note := func(format string, args ...any) {
		n := fmt.Sprintf(format, args...)
		if !noted[n] {
			noted[n] = true
			r.Notes = append(r.Notes, n)
		}
	}
	fpr := key.PrimaryKey.Fingerprint
	// refuse notes a refusal (refusal) once, whichever source or path it
	// came by: the same key file often holds it twice (ReadKeys, then the
	// merge), and several sources may serve it.
	refused := map[string]bool{}
	refuse := func(src, n string) {
		if !refused[n] {
			refused[n] = true
			note("%s: %s", src, n)
		}
	}
	merge := func(src string, fresh *openpgp.Entity) bool {
		changed, rejected, err := Merge(key, fresh)
		if err != nil {
			note("%s: %v", src, err)
			return false
		}
		r.Changed = r.Changed || changed
		for _, x := range rejected {
			refuse(src, refusal(fpr, x))
		}
		return changed
	}
	var cands []loneRevocation
	seen := map[string]bool{}
	revocations := func() {
		subs := make([]*packet.PublicKey, 0, len(key.Subkeys))
		for _, sk := range key.Subkeys {
			subs = append(subs, sk.PublicKey)
		}
		budget := maxRevocationChecks
		m, complete := matchRevocations(key.PrimaryKey, subs, cands, &budget)
		if !complete {
			note("%s", tooMany())
		}
		if fresh := m.of(key); fresh != nil && merge("revocations published apart from the key", fresh) {
			note("revocations published apart from the key: something new")
		}
	}
	// read merges what one source's file has; failed prefixes the note
	// when it has no key.
	read := func(src KeySource, data []byte, failed string) {
		lone, _ := fileRevocations(data) // ReadKeys notes the rest left out
		for _, c := range lone {
			if !seen[c.raw] {
				seen[c.raw] = true
				cands = append(cands, c)
			}
		}
		keys, skipped, err := ReadKeys(data)
		if err != nil { // its error says what was skipped
			note("%v: %s%v", src, failed, err)
			return
		}
		for _, s := range skipped {
			if strings.HasPrefix(s, refusedNote) {
				refuse(src.String(), s)
				continue
			}
			note("%v: skipped %s", src, s)
		}
		found, changed := false, false
		for _, k := range keys {
			if bytes.Equal(k.PrimaryKey.Fingerprint, fpr) {
				found = true
				changed = merge(src.String(), k) || changed
			}
		}
		switch {
		case !found:
			note("%v: the trusted key isn't there", src)
		case changed:
			note("%v: the key, with something new", src)
		default:
			note("%v: the key, nothing new", src)
		}
		r.Refreshed = r.Refreshed || found && src.Kind == from
	}
	for _, src := range sources {
		data, err := FetchKeyFile(ctx, f, src, fpr, 0)
		if ctx.Err() != nil {
			revocations()
			return r, ctx.Err()
		}
		if err != nil {
			note("%v: key not refreshed: %v", src, err)
			continue
		}
		read(src, data, "key not refreshed: ")
	}
	names := make([]string, 0, len(releaseFiles))
	for name := range releaseFiles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		read(KeySource{Kind: FromRelease, Link: name}, releaseFiles[name], "")
	}
	revocations()
	return r, nil
}

// The limits on revocations published apart from a key (fileRevocations,
// matchRevocations): a real key file holds a handful, and a subkey
// revocation doesn't say which subkey it revokes, so each is checked
// against every subkey until one matches.
const (
	// read from one file for each key they name as their issuer
	maxLoneRevocations = 64
	// signature checks for all the keys of one file (ReadKeys), or for one
	// key over all its sources (MergeRevocations, Refresh)
	maxRevocationChecks = 1024
)

// refusedNote starts the note on what Merge refused (refusal).
const refusedNote = "not kept, key "

// refusal is the note on what Merge refused of the key with primary
// fingerprint fpr: "not kept, key <FPR>: a binding of subkey …: 8195
// bytes of unsigned data". A key file may hold several keys, so the note
// names which.
func refusal(fpr []byte, what string) string {
	return refusedNote + Fingerprint(fpr) + ": " + what
}

// leftOut and tooMany are the notes when a limit is reached.
func leftOut() string {
	return fmt.Sprintf("more than %d revocations of one key: the rest left out", maxLoneRevocations)
}

func tooMany() string {
	return fmt.Sprintf("revocations published apart from a key that took over %d checks to match: the rest left out", maxRevocationChecks)
}

// loneRevocation is a key or subkey revocation read from a key file apart
// from a key: raw is the packet as sigPacket writes it, signed what it
// covers (signedPart).
type loneRevocation struct {
	sig    *packet.Signature
	raw    string
	signed string
}

// fileRevocations returns the key and subkey revocations in a key file,
// wherever they are (eachPacket): published on their own (a revocation
// certificate, a block with no key, armored as a key or as a signature),
// inside a key, or after a key's packets, where go-crypto drops them
// without a word. Copies with the same bytes count once, and at most
// maxLoneRevocations are returned for each issuer named, so other keys'
// in a file of many don't crowd one out; more says there were others. One
// that names no issuer (matchRevocations takes none), or that relup can't
// write out (Merge would refuse it), is left out.
func fileRevocations(data []byte) (revs []loneRevocation, more bool) {
	seen := map[string]bool{}
	named := map[string]int{} // revocations by the issuer they name
	blocks, _ := keyBlocks(data, keyBlock, sigBlock)
	for _, b := range blocks {
		eachPacket(b, func(p packet.Packet) {
			s, ok := p.(*packet.Signature)
			if !ok || s.SigType != packet.SigTypeKeyRevocation && s.SigType != packet.SigTypeSubkeyRevocation {
				return
			}
			raw, err := sigPacket(s)
			signed, _, _, ok := signedPart(s)
			if err != nil || !ok || seen[string(raw)] {
				return
			}
			seen[string(raw)] = true
			issuer := string(s.IssuerFingerprint)
			if issuer == "" {
				if s.IssuerKeyId == nil {
					return
				}
				issuer = fmt.Sprintf("%016X", *s.IssuerKeyId)
			}
			if named[issuer] == maxLoneRevocations {
				more = true
				return
			}
			named[issuer]++
			revs = append(revs, loneRevocation{sig: s, raw: string(raw), signed: string(signed)})
		})
	}
	return revs, more
}

// matched holds the revocations matchRevocations found: of the key, and
// of each subkey by its fingerprint.
type matched struct {
	key []string // raw packets
	sub map[string][]string
}

// matchRevocations returns the revocations among revs that pk signed: of
// pk itself, or of one of subkeys, found by checking it against each. A
// revocation counts only if it names pk as its issuer, by fingerprint or
// key ID. Each check takes one from budget; complete is false when the
// budget ran out before every revocation was checked. Those of pk itself
// are checked first: they cost one check each. Revocations covering
// the same thing for the same key or subkey count once.
func matchRevocations(pk *packet.PublicKey, subkeys []*packet.PublicKey, revs []loneRevocation, budget *int) (m matched, complete bool) {
	m.sub = map[string][]string{}
	seen := map[string]bool{} // the key or subkey, then signed
	ofKey := func(r loneRevocation) bool { return r.sig.SigType == packet.SigTypeKeyRevocation }
	ordered := slices.Clone(revs)
	slices.SortStableFunc(ordered, func(a, b loneRevocation) int {
		switch {
		case ofKey(a) && !ofKey(b):
			return -1
		case ofKey(b) && !ofKey(a):
			return 1
		}
		return 0
	})
	for _, r := range ordered {
		s := r.sig
		names := len(s.IssuerFingerprint) > 0 && bytes.Equal(s.IssuerFingerprint, pk.Fingerprint) ||
			len(s.IssuerFingerprint) == 0 && s.IssuerKeyId != nil && *s.IssuerKeyId == pk.KeyId
		if !names {
			continue
		}
		switch s.SigType {
		case packet.SigTypeKeyRevocation:
			id := string(pk.Fingerprint) + "\x00" + r.signed
			if seen[id] {
				continue
			}
			if *budget <= 0 {
				return m, false
			}
			*budget--
			if pk.VerifyRevocationSignature(s) == nil {
				seen[id] = true
				m.key = append(m.key, r.raw)
			}
		case packet.SigTypeSubkeyRevocation:
			for _, sk := range subkeys {
				id := string(sk.Fingerprint) + "\x00" + r.signed
				if seen[id] {
					continue
				}
				if *budget <= 0 {
					return m, false
				}
				*budget--
				if pk.VerifySubkeyRevocationSignature(s, sk) == nil {
					seen[id] = true
					f := string(sk.Fingerprint)
					m.sub[f] = append(m.sub[f], r.raw)
					break
				}
			}
		}
	}
	return m, true
}

// of returns, as a key to merge into k, the revocations m holds of k's
// primary key and of the subkeys k has, each subkey with k's own bindings
// so Merge can match it; nil if none. Every signature is read anew from
// its packet: go-crypto caches a check's result on a signature, so no
// two keys share one.
func (m matched) of(k *openpgp.Entity) *openpgp.Entity {
	fresh := &openpgp.Entity{PrimaryKey: k.PrimaryKey}
	found := false
	read := func(raws []string) []*packet.VerifiableSignature {
		var out []*packet.VerifiableSignature
		for _, raw := range raws {
			if p, err := packet.Read(strings.NewReader(raw)); err == nil {
				if s, ok := p.(*packet.Signature); ok {
					out = append(out, packet.NewVerifiableSig(s))
				}
			}
		}
		return out
	}
	if revs := read(m.key); len(revs) > 0 {
		fresh.Revocations, found = revs, true
	}
	for _, sk := range k.Subkeys {
		if revs := read(m.sub[string(sk.PublicKey.Fingerprint)]); len(revs) > 0 {
			fresh.Subkeys = append(fresh.Subkeys, openpgp.Subkey{Primary: fresh, PublicKey: sk.PublicKey, Bindings: sk.Bindings, Revocations: revs})
			found = true
		}
	}
	if !found {
		return nil
	}
	return fresh
}
