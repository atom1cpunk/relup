package verify

import (
	"bytes"
	"cmp"
	"slices"
	"time"

	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
)

// An Action is what the policy decides for a file (6c).
type Action int

const (
	// Install: the checks allow it.
	Install Action = iota + 1
	// Block: something failed; nothing is installed, with no override
	// (6c.5).
	Block
	// AskUnverified: no check passed; one short question, default no
	// (6c.4).
	AskUnverified
	// AskKey: a good signature by a key not yet trusted; the first-use
	// question (6b.3).
	AskKey
	// Skip: it would ask, and nobody is there to answer (6c.7).
	Skip
)

func (a Action) String() string {
	switch a {
	case Install:
		return "install"
	case Block:
		return "block"
	case AskUnverified:
		return "ask: unverified"
	case AskKey:
		return "ask: trust the key"
	case Skip:
		return "skip"
	}
	return "unknown"
}

// Evidence is what the policy decides from (6c.8): the facts, gathered
// by its caller.
type Evidence struct {
	Digest Check // GitHub's digest (CheckDigest)
	Lists  Check // the checksum lists (CheckLists)
	// Signatures are those covering the file (Covering), each judged by
	// its Result: unusable ones and those by no key given count as none
	// (6c.3).
	Signatures []Signature
	// Trusted is the trusted key's primary fingerprint; empty when no
	// key is trusted.
	Trusted []byte
	// Owner is the trusted key's owner claim, for the label.
	Owner string
	// Key is the trusted key judged at the release's date for the keys
	// that made its signatures (JudgeSignatures). With no key trusted it
	// names a compromise of any key found that made one of Signatures,
	// offered, declined or neither (S3.6), and only a compromise counts
	// here: it blocks (6b.11).
	Key KeyJudgement
	// Declined are the primary fingerprints of the keys the user
	// declined to trust (6b.3).
	Declined [][]byte
	// Refused are the primary fingerprints of keys found for the
	// signatures that are never offered: not valid at the release's date
	// (JudgeSignatures) for a reason other than a compromise. Like a
	// declined key, the program goes on without one.
	Refused [][]byte
	// Floor is the date of the installed version's signature (6b.9);
	// zero when there is nothing to compare.
	Floor time.Time
	// Older: the user asked for an older version (5c.3), which the floor
	// doesn't apply to.
	Older bool
	// Refreshed: the trusted key's refresh reached the key's own source
	// (Refreshed.Refreshed).
	Refreshed bool
	// Immutable: GitHub marks the release immutable (6c.6).
	Immutable bool
	// Person: someone is there to answer a question (9b.1).
	Person bool
}

// A Verdict is the policy's decision (6c.8): the action, the label the
// summary shows (6c.1–5), and a short reason for each fact, for the
// verification details (6c.9). For the unverified question the label is
// the one a yes installs with; for the first-use question, the one a
// decline leads to: `signature not trusted (checksum ✓)` with a checksum
// that passed, otherwise the unverified question's.
type Verdict struct {
	Action  Action
	Label   string
	Reasons []string
	// Offer is, for the first-use question, the primary fingerprint of
	// the key to offer: the first in the signatures' order that made a
	// good one and is neither declined nor refused.
	Offer []byte
}

// Decide applies the policy (6c) to f. In order:
//   - a digest or checksum list that failed blocks;
//   - with a trusted key: a bad signature by it blocks, and so does no
//     good signature by it, the key not valid at the release's date (Key),
//     or its newest good signature not newer than Floor, unless an older
//     version was asked for (6b.5, 6b.6, 6b.9, 6b.11); a compromise of
//     the key is named first; other keys' signatures are ignored and
//     marked so in the reasons (6b.6); otherwise install, signed;
//   - with none: a bad signature by a key relup found for it blocks (the
//     user's choice, 2026-12-17), a revoked key's included, and so does
//     a compromise of any key found that signed (Key; 6b.11); a good
//     one by a key neither declined nor refused asks the first-use
//     question, or with nobody there carries on as before (6b.3); a
//     refused key is never offered and goes on like a declined one; a
//     digest or list that passed installs (6c.2, 6c.3);
//     otherwise the unverified question (6c.4), skipped with nobody
//     there (6c.7).
func Decide(f Evidence) Verdict {
	var v Verdict
	add := func(r string) {
		if r != "" && !slices.Contains(v.Reasons, r) {
			v.Reasons = append(v.Reasons, r)
		}
	}
	add(f.Digest.Reason)
	add(f.Lists.Reason)
	for _, s := range f.Signatures {
		if len(f.Trusted) > 0 && len(s.Primary) > 0 && !bytes.Equal(s.Primary, f.Trusted) {
			add(sigLine(s) + " (not counted: not the trusted key)")
			continue
		}
		add(sigLine(s))
	}
	if f.Immutable {
		add("immutable release ✓")
	}
	passed := f.Digest.Outcome == Passed || f.Lists.Outcome == Passed
	checksum := func(label string) string {
		if passed {
			return label + " (checksum ✓)"
		}
		return label + ", no checksum"
	}
	decide := func(a Action, label string) Verdict {
		v.Action, v.Label = a, label
		return v
	}

	if f.Digest.Outcome == Failed {
		return decide(Block, "blocked: GitHub's digest doesn't match")
	}
	if f.Lists.Outcome == Failed {
		return decide(Block, "blocked: the checksum list doesn't match")
	}

	if len(f.Trusted) > 0 {
		if !f.Refreshed {
			add("key not refreshed")
		}
		good, bad := 0, 0
		for _, s := range f.Signatures {
			if bytes.Equal(s.Primary, f.Trusted) {
				switch s.Result {
				case SigGood:
					good++
				case SigBad:
					bad++
				}
			}
		}
		switch {
		case f.Key.Compromised:
			add(f.Key.Reason)
			return decide(Block, "blocked: the project reports its key compromised")
		case bad > 0:
			return decide(Block, "blocked: bad signature by the trusted key")
		case good == 0:
			return decide(Block, "blocked: not signed by the trusted key")
		}
		if !f.Key.OK {
			add(f.Key.Reason)
			if f.Key.UnknownDate {
				return decide(Block, "blocked: the release's date is unknown")
			}
			return decide(Block, "blocked: the trusted key wasn't valid at the release's date")
		}
		for _, n := range f.Key.Notes {
			add(n)
		}
		if newest := NewestSigned(f.Signatures, f.Trusted); !f.Floor.IsZero() && !f.Older && !newest.After(f.Floor) {
			add("signed on " + day(newest) + ", not after the version you have, signed " + day(f.Floor) + ": it looks like an old release republished")
			return decide(Block, "blocked: signed no later than the version you have")
		}
		return decide(Install, "signed by "+cmp.Or(f.Owner, Fingerprint(f.Trusted)))
	}

	if f.Key.Compromised {
		add(f.Key.Reason)
		return decide(Block, "blocked: the project reports its key compromised")
	}
	var offer []byte
	declined, refused := false, false
	for _, s := range f.Signatures {
		if len(s.Primary) == 0 {
			continue
		}
		switch {
		case s.Result == SigBad:
			return decide(Block, "blocked: bad signature by the project's key")
		case s.Result != SigGood:
		case in(f.Declined, s.Primary):
			declined = true
		case in(f.Refused, s.Primary):
			refused = true
		case offer == nil:
			offer = s.Primary
		}
	}
	if refused {
		add("signed by a key relup won't offer: not valid at the release's date")
	}
	if offer != nil {
		if f.Person {
			v.Offer = offer
			if passed {
				return decide(AskKey, "signature not trusted (checksum ✓)")
			}
			return decide(AskKey, "not signed, no checksum")
		}
		add("signed by a key not yet trusted: the question waits for a run with someone there")
	}
	label := "not signed"
	if declined || refused {
		label = "signature not trusted"
	}
	switch {
	case passed:
		return decide(Install, checksum(label))
	case f.Person:
		return decide(AskUnverified, "not signed, no checksum")
	default:
		add("no check passed: the question waits for a run with someone there")
		return decide(Skip, "skipped: no checksum or signature")
	}
}

// sigLine says what came of one signature, for the details.
func sigLine(s Signature) string {
	line := "signature"
	if s.File != "" {
		line += " " + s.File
	}
	line += ": " + s.Result.String()
	if s.Reason != "" {
		line += ": " + s.Reason
	}
	return line
}

// JudgeSignatures judges key, the trusted key or at first use the key
// to offer, at released, the release's date, for each key that made a good signature by it among
// sigs (JudgeKey), the key go-crypto checked it with (Signer), never the
// one its unsigned fields name; a good signature whose key key doesn't
// hold fails. A compromise of the primary key, or of the key that made
// any of its good or bad signatures, comes first, whatever the date, so
// the reason names it (6b.11): go-crypto already fails every signature
// by a key revoked as compromised. Then the first other failure, or OK
// with every note.
func JudgeSignatures(key *openpgp.Entity, sigs []Signature, released, now time.Time) KeyJudgement {
	if c, ok := compromise(key, key.PrimaryKey.Fingerprint); ok {
		return c
	}
	j := KeyJudgement{OK: true}
	var failed *KeyJudgement
	for _, s := range sigs {
		if !bytes.Equal(s.Primary, key.PrimaryKey.Fingerprint) || s.Result != SigGood && s.Result != SigBad {
			continue
		}
		signer := signerOf(key, s)
		switch {
		case signer == nil && s.Result == SigGood:
			if failed == nil {
				failed = &KeyJudgement{Reason: "the key that made a signature isn't part of the trusted key"}
			}
			continue
		case signer == nil:
			continue
		case s.Result == SigBad:
			if c, ok := compromise(key, signer.Fingerprint); ok {
				return c
			}
			continue
		}
		sj := JudgeKey(key, signer.Fingerprint, released, now)
		switch {
		case sj.Compromised:
			return sj
		case !sj.OK:
			if failed == nil {
				failed = &sj
			}
		default:
			for _, n := range sj.Notes {
				if !slices.Contains(j.Notes, n) {
					j.Notes = append(j.Notes, n)
				}
			}
		}
	}
	if failed != nil {
		return *failed
	}
	return j
}

// in reports whether keys holds the fingerprint fpr; an empty one in keys
// counts as none.
func in(keys [][]byte, fpr []byte) bool {
	return slices.ContainsFunc(keys, func(k []byte) bool { return len(k) > 0 && bytes.Equal(k, fpr) })
}
