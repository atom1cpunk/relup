package verify

import (
	"bytes"
	"errors"
	"slices"
	"time"

	pgperrors "github.com/ProtonMail/go-crypto/openpgp/errors"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
)

// ReleaseDate returns the date the date rules judge a release by (6b.6):
// the later of its publication time and the upload time of each file
// used (every file downloaded for the check: the program file, its
// signatures and checksum lists), since files can be added to a published
// release later. It is zero, unknown, when published or any upload time
// is: the date rules would fail open on a file left out.
func ReleaseDate(published time.Time, uploaded ...time.Time) time.Time {
	if published.IsZero() {
		return time.Time{}
	}
	date := published
	for _, u := range uploaded {
		if u.IsZero() {
			return time.Time{}
		}
		if u.After(date) {
			date = u
		}
	}
	return date
}

// A KeyJudgement is the trusted key judged at a release's date (6b.6,
// 6b.11), for the key that made a signature: the primary key or one of
// its subkeys.
type KeyJudgement struct {
	// OK: the key was valid at the release's date and isn't revoked as
	// compromised.
	OK bool
	// Reason says why not, for the verification details (6c.9); empty
	// when OK.
	Reason string
	// Compromised: not OK because the key or the signing subkey was
	// revoked as compromised, with no reason or an unknown one (6b.11).
	Compromised bool
	// UnknownDate: not OK because the release's date is unknown.
	UnknownDate bool
	// Notes say what changed after the release's date and doesn't count
	// against it: the key has expired since, or was revoked as superseded
	// or retired since.
	Notes []string
}

// JudgeKey judges key at released, a release's date (ReleaseDate), for
// the key with fingerprint signer that made its signature (6b.6, 6b.11):
//   - a revocation of the primary key or of signer as compromised, with no
//     reason or an unknown one, counts at any date;
//   - one as superseded or retired counts if it was made at or before
//     released; after it, it is a note;
//   - the key must be valid at released by go-crypto's rules (ValidAt):
//     not expired, with valid self-signatures and bindings; expired since
//     then is a note (now is the time of the check).
//
// The signature's own date is the signer's choice, so it is never the
// date judged here. An unknown release date fails: the rules can't be
// applied.
func JudgeKey(key *openpgp.Entity, signer []byte, released, now time.Time) KeyJudgement {
	if released.IsZero() {
		return KeyJudgement{Reason: "the release's date is unknown, so the key can't be judged at it", UnknownDate: true}
	}
	if c, ok := compromise(key, signer); ok {
		return c
	}
	var j KeyJudgement
	revs := Revocations(key)
	slices.SortFunc(revs, func(a, b Revocation) int { return a.Created.Compare(b.Created) })
	for _, r := range revs {
		if !bytes.Equal(r.Key, key.PrimaryKey.Fingerprint) && !bytes.Equal(r.Key, signer) {
			continue
		}
		what := keyName(key, r.Key)
		switch {
		case r.Compromised():
		case !r.Created.After(released):
			return KeyJudgement{Reason: what + " was " + revokedAs(r) + " on " + day(r.Created) + ", on or before the release's date (" + day(released) + ")"}
		default:
			j.Notes = append(j.Notes, what+" was "+revokedAs(r)+" since, on "+day(r.Created))
		}
	}
	if err := ValidAt(key, signer, released); err != nil {
		if errors.Is(err, pgperrors.ErrKeyExpired) {
			return KeyJudgement{Reason: expiredName(key, signer) + " had expired by the release's date (" + day(released) + ")"}
		}
		return KeyJudgement{Reason: "the key wasn't valid at the release's date (" + day(released) + "): " + err.Error()}
	}
	if expiredAt(key, signer, now) {
		j.Notes = append(j.Notes, expiredName(key, signer)+" has expired since")
	}
	j.OK = true
	return j
}

// expiredAt reports whether the key with fingerprint signer, key's
// primary key or one of its subkeys, had expired at at. Its revocations
// are left out: go-crypto reports a revoked key as revoked, never as
// expired.
func expiredAt(key *openpgp.Entity, signer []byte, at time.Time) bool {
	c, err := freshCopy(key)
	if err != nil {
		return false
	}
	c.Revocations = nil
	for i := range c.Subkeys {
		c.Subkeys[i].Revocations = nil
	}
	return errors.Is(ValidAt(c, signer, at), pgperrors.ErrKeyExpired)
}

// compromise returns the judgement on key when its primary key or the
// key with fingerprint signer was revoked as compromised, with no reason
// or an unknown one: it counts at any date (6b.11). The oldest such
// revocation is named.
func compromise(key *openpgp.Entity, signer []byte) (KeyJudgement, bool) {
	revs := Revocations(key)
	slices.SortFunc(revs, func(a, b Revocation) int { return a.Created.Compare(b.Created) })
	for _, r := range revs {
		if !r.Compromised() || !bytes.Equal(r.Key, key.PrimaryKey.Fingerprint) && !bytes.Equal(r.Key, signer) {
			continue
		}
		return KeyJudgement{Reason: keyName(key, r.Key) + " was " + revokedAs(r) + " on " + day(r.Created), Compromised: true}, true
	}
	return KeyJudgement{}, false
}

// keyName names key's key with fingerprint fpr for the verification
// details: "the key" for the primary key, "the signing subkey <FPR>"
// otherwise, so the details say which of several failed.
func keyName(key *openpgp.Entity, fpr []byte) string {
	if bytes.Equal(fpr, key.PrimaryKey.Fingerprint) {
		return "the key"
	}
	return "the signing subkey " + Fingerprint(fpr)
}

// expiredName names what may have expired when signer made a signature:
// the key alone, or the key or its signing subkey (either one's expiry
// makes go-crypto refuse the subkey).
func expiredName(key *openpgp.Entity, signer []byte) string {
	if bytes.Equal(signer, key.PrimaryKey.Fingerprint) {
		return "the key"
	}
	return "the key or its signing subkey " + Fingerprint(signer)
}

// revokedAs says how r revoked its key: "revoked as compromised".
func revokedAs(r Revocation) string {
	switch {
	case !r.HasReason || r.Reason == packet.NoReason:
		return "revoked with no reason given (counted as compromised)"
	case r.Reason == packet.KeyCompromised:
		return "revoked as compromised"
	case r.Reason == packet.KeySuperseded:
		return "revoked as superseded"
	case r.Reason == packet.KeyRetired:
		return "revoked as retired"
	default:
		return "revoked for an unknown reason (counted as compromised)"
	}
}

// day writes t as the details show a date: 2026-03-02, in UTC.
func day(t time.Time) string {
	return t.UTC().Format(time.DateOnly)
}

// NewestSigned returns the date of the newest good signature among sigs
// by the key with primary fingerprint trusted: with several, the newest
// is recorded with the install and is the floor the next update's must
// pass (6b.9). Zero if there is none.
func NewestSigned(sigs []Signature, trusted []byte) time.Time {
	var newest time.Time
	for _, s := range sigs {
		if s.Result == SigGood && bytes.Equal(s.Primary, trusted) && s.Created.After(newest) {
			newest = s.Created
		}
	}
	return newest
}
