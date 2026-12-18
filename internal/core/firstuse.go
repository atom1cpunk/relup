package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/verify"
)

// A KeyOffer is the key the first-use question offers (6b.3): refreshed
// from every source and valid at the release's date.
type KeyOffer struct {
	Key   *openpgp.Entity
	Facts verify.KeyFacts // what the question shows; Facts.Source is pinned as key_from
	// judgement is the key's at the release's date (JudgeSignatures),
	// which passed.
	judgement verify.KeyJudgement
}

// candidates are the keys found at first use for a release's signatures,
// with the strongest source each primary key was found at.
type candidates struct {
	keys    openpgp.EntityList
	sources map[string]verify.KeySource // by primary fingerprint
	notes   []string                    // what each source gave, for the details
}

func (c *candidates) add(keys openpgp.EntityList, src verify.KeySource, now time.Time) {
	for _, k := range keys {
		if !verify.FirstUse(k, src, now) {
			c.notes = append(c.notes, fmt.Sprintf("%v: key %s without a confirmed owner, not used", src, verify.Fingerprint(k.PrimaryKey.Fingerprint)))
			continue
		}
		c.keys = append(c.keys, k)
		fpr := string(k.PrimaryKey.Fingerprint)
		if _, ok := c.sources[fpr]; !ok {
			c.sources[fpr] = src
		}
	}
}

// lookUpKeys finds the keys that may have made sigs, the signatures
// covering the program file, at first use (6b.2, 6b.3): keys.openpgp.org
// by each signature's issuer, the user's link, and the release's key
// files, strongest first. A source that fails or has no key is noted and
// skipped, since an outage must not stop the check; only a stop is an
// error.
func lookUpKeys(ctx context.Context, f *fetch.Client, link string, sigs []verify.Signature, releaseKeys map[string][]byte, now time.Time) (candidates, error) {
	c := candidates{sources: map[string]verify.KeySource{}}
	note := func(src verify.KeySource, format string, args ...any) {
		c.notes = append(c.notes, fmt.Sprintf("%v: ", src)+fmt.Sprintf(format, args...))
	}
	fetchFrom := func(src verify.KeySource, issuer []byte, keyID uint64) error {
		keys, skipped, err := verify.FetchKeys(ctx, f, src, issuer, keyID)
		if ctx.Err() != nil {
			return context.Cause(ctx)
		}
		for _, s := range skipped {
			note(src, "skipped %s", s)
		}
		switch {
		case errors.Is(err, verify.ErrNoKey):
			note(src, "none")
		case err != nil:
			note(src, "%v", err)
		default:
			c.add(keys, src, now)
		}
		return nil
	}
	server := verify.KeySource{Kind: verify.FromKeyServer}
	asked := map[string]bool{}
	for _, s := range sigs {
		if s.Result != verify.SigNoKey || len(s.Issuer) == 0 && s.KeyID == 0 {
			continue
		}
		id := fmt.Sprintf("%x/%x", s.Issuer, s.KeyID)
		if asked[id] {
			continue
		}
		asked[id] = true
		if err := fetchFrom(server, s.Issuer, s.KeyID); err != nil {
			return c, err
		}
	}
	if len(asked) == 0 {
		return c, nil
	}
	if link != "" {
		if err := fetchFrom(verify.KeySource{Kind: verify.FromLink, Link: link}, nil, 0); err != nil {
			return c, err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(releaseKeys)) {
		src := verify.KeySource{Kind: verify.FromRelease, Link: name}
		keys, skipped, err := verify.ReadKeys(releaseKeys[name])
		for _, s := range skipped {
			note(src, "skipped %s", s)
		}
		if err != nil {
			note(src, "%v", err)
			continue
		}
		c.add(keys, src, now)
	}
	return c, nil
}

// chooseKey runs the first-use decision (S3.6): Decide; when it would ask
// about a key, that key, made from every copy the sources gave
// (KeyThatSigned), is refreshed from every source and judged at the
// release's date; one that can't be kept, or fails, is refused (a
// compromise blocks, 6b.11) and Decide runs again, so the next key that
// signed may be offered. Each pass refuses one more key, so the loop ends.
// It returns the verdict, the key offered (nil unless the verdict asks
// about it) and what the sources and the refresh said.
func chooseKey(ctx context.Context, f *fetch.Client, link string, c candidates, found verify.Findings, ev verify.Evidence, releaseKeys map[string][]byte, now time.Time) (verify.Verdict, *KeyOffer, []string, error) {
	notes := c.notes
	// A key revoked as compromised makes its signatures bad (go-crypto):
	// the block names the compromise (6b.11).
	for _, k := range c.keys {
		if j := verify.JudgeSignatures(k, found.Covering, found.Released, now); j.Compromised && hasBad(found.Covering, k.PrimaryKey.Fingerprint) {
			ev.Key = j
			break
		}
	}
	for {
		v := verify.Decide(ev)
		if v.Action != verify.AskKey {
			return v, nil, notes, nil
		}
		refuse := func(why string) {
			notes = append(notes, fmt.Sprintf("key %s not offered: %s", verify.Fingerprint(v.Offer), why))
			ev.Refused = append(ev.Refused, v.Offer)
		}
		var sigs []verify.Signature
		for _, s := range found.Covering {
			if bytes.Equal(s.Primary, v.Offer) {
				sigs = append(sigs, s)
			}
		}
		key, kept, err := verify.KeyThatSigned(c.keys, sigs)
		notes = append(notes, kept...)
		switch {
		case err != nil:
			refuse(err.Error())
			continue
		case key == nil:
			refuse("no copy of it could be kept")
			continue
		}
		src := c.sources[string(v.Offer)]
		sources := []verify.KeySource{{Kind: verify.FromKeyServer}}
		if link != "" {
			sources = append(sources, verify.KeySource{Kind: verify.FromLink, Link: link})
		}
		r, err := verify.Refresh(ctx, f, key, sources, releaseKeys, src.Kind)
		notes = append(notes, r.Notes...)
		if err != nil {
			return verify.Verdict{}, nil, notes, err
		}
		j := verify.JudgeSignatures(key, found.Covering, found.Released, now)
		switch {
		case j.Compromised:
			ev.Key = j
			continue
		case !j.OK:
			refuse(j.Reason)
			continue
		}
		return v, &KeyOffer{Key: key, Facts: verify.Facts(key, src, now), judgement: j}, notes, nil
	}
}

// hasBad reports whether a bad signature among sigs was made by the key
// with primary fingerprint fpr.
func hasBad(sigs []verify.Signature, fpr []byte) bool {
	return slices.ContainsFunc(sigs, func(s verify.Signature) bool {
		return s.Result == verify.SigBad && bytes.Equal(s.Primary, fpr)
	})
}
