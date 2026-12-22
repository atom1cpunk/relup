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
// from its sources (one that fails is a note) and valid at the release's
// date.
type KeyOffer struct {
	Key *openpgp.Entity
	// Facts are what the question shows; Facts.Source is pinned as
	// key_from, and Facts.Confirmed are only the owners keys.openpgp.org's
	// own copy holds.
	Facts verify.KeyFacts
	// judgement is the key's at the release's date (JudgeSignatures),
	// which passed; refreshed, whether its refresh reached the source it
	// is pinned from (Refreshed.Refreshed).
	judgement verify.KeyJudgement
	refreshed bool
}

// candidates are the keys found at first use for a release's signatures,
// with the strongest source each primary key was found at.
type candidates struct {
	keys    openpgp.EntityList
	sources map[string]verify.KeySource // by primary fingerprint
	// confirmed are, by primary fingerprint, the owners of the copies
	// keys.openpgp.org served: the only ones whose email it confirmed.
	confirmed map[string][]string
	notes     []string // what each source gave, for the details
	// files are the key files the sources gave, strongest first, for the
	// revocations in copies that aren't in keys (compromise).
	files [][]byte
	// asked are the issuers keys.openpgp.org was asked for, by fingerprint;
	// serverDown, that it failed.
	asked      map[string]bool
	serverDown bool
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
		if src.Kind != verify.FromKeyServer {
			continue
		}
		for _, o := range verify.Facts(k, src, now).Owners {
			if !slices.Contains(c.confirmed[fpr], o) {
				c.confirmed[fpr] = append(c.confirmed[fpr], o)
			}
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
	c := candidates{sources: map[string]verify.KeySource{}, confirmed: map[string][]string{}, asked: map[string]bool{}}
	note := func(src verify.KeySource, format string, args ...any) {
		c.notes = append(c.notes, fmt.Sprintf("%v: ", src)+fmt.Sprintf(format, args...))
	}
	read := func(src verify.KeySource, data []byte) {
		c.files = append(c.files, data)
		keys, skipped, err := verify.ReadKeys(data)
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
	}
	fetchFrom := func(src verify.KeySource, issuer []byte, keyID uint64) error {
		data, err := verify.FetchKeyFile(ctx, f, src, issuer, keyID)
		switch {
		case ctx.Err() != nil:
			return context.Cause(ctx)
		case errors.Is(err, verify.ErrNoKey):
			note(src, "none")
		case err != nil:
			note(src, "%v", err)
			c.serverDown = c.serverDown || src.Kind == verify.FromKeyServer
		default:
			read(src, data)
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
		c.asked[string(s.Issuer)] = true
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
		read(verify.KeySource{Kind: verify.FromRelease, Link: name}, releaseKeys[name])
	}
	return c, nil
}

// A firstUse is what choosing a key at first use needs, kept so the
// choice can run again after a no (Answer).
type firstUse struct {
	link        string
	c           candidates
	found       verify.Findings
	releaseKeys map[string][]byte
	now         time.Time
}

// compromise returns the judgement naming a compromise when a key found
// for a signature covering the file is revoked as compromised by any
// source (6b.11): it blocks before anything is offered, with or without
// someone there, and whether or not go-crypto checked the signature with a
// copy that says so. The revocations every source's file holds are merged
// into every copy first (MergeRevocations), so one in a copy relup can't
// use, or published on its own, counts too. keys.openpgp.org is asked here
// for a key's primary fingerprint when it was only asked for the subkey
// that signed, which it may not know yet; a failure there is a note.
func (u *firstUse) compromise(ctx context.Context, f *fetch.Client) (verify.KeyJudgement, bool, error) {
	var signed openpgp.EntityList
	for _, k := range u.c.keys {
		if slices.ContainsFunc(u.found.Covering, func(s verify.Signature) bool {
			return (s.Result == verify.SigGood || s.Result == verify.SigBad) && bytes.Equal(s.Primary, k.PrimaryKey.Fingerprint)
		}) {
			signed = append(signed, k)
		}
	}
	files := u.c.files
	server := verify.KeySource{Kind: verify.FromKeyServer}
	for _, k := range signed {
		fpr := string(k.PrimaryKey.Fingerprint)
		if u.c.serverDown || u.c.asked[fpr] || u.c.sources[fpr].Kind == verify.FromKeyServer {
			continue
		}
		u.c.asked[fpr] = true
		data, err := verify.FetchKeyFile(ctx, f, server, k.PrimaryKey.Fingerprint, 0)
		switch {
		case ctx.Err() != nil:
			return verify.KeyJudgement{}, false, context.Cause(ctx)
		case err == nil:
			files = append(files, data)
		case !errors.Is(err, verify.ErrNoKey):
			u.c.notes = append(u.c.notes, fmt.Sprintf("%v: %v", server, err))
			u.c.serverDown = true
		}
	}
	notes, err := verify.MergeRevocations(signed, u.found.Covering, files)
	u.c.notes = append(u.c.notes, notes...)
	if err != nil {
		return verify.KeyJudgement{}, false, err
	}
	for _, k := range signed {
		if j := verify.JudgeSignatures(k, u.found.Covering, u.found.Released, u.now); j.Compromised {
			return j, true, nil
		}
	}
	return verify.KeyJudgement{}, false, nil
}

// choose runs the first-use decision (S3.6): Decide; when it would ask
// about a key, that key, made from every copy the sources gave
// (KeyThatSigned), is refreshed from every source and judged at the
// release's date; one that can't be kept, or fails, is refused (a
// compromise blocks, 6b.11) and Decide runs again, so the next key that
// signed may be offered. Each pass refuses one more key, so the loop ends.
// It returns the verdict, the key offered (nil unless the verdict asks
// about it), the evidence with the refusals, and what the sources and the
// refreshes said.
func (u *firstUse) choose(ctx context.Context, f *fetch.Client, ev verify.Evidence) (verify.Verdict, *KeyOffer, verify.Evidence, []string, error) {
	notes := slices.Clone(u.c.notes)
	for {
		v := verify.Decide(ev)
		if v.Action != verify.AskKey {
			return v, nil, ev, notes, nil
		}
		refuse := func(why string) {
			notes = append(notes, fmt.Sprintf("key %s not offered: %s", verify.Fingerprint(v.Offer), why))
			ev.Refused = append(ev.Refused, v.Offer)
		}
		var sigs []verify.Signature
		for _, s := range u.found.Covering {
			if bytes.Equal(s.Primary, v.Offer) {
				sigs = append(sigs, s)
			}
		}
		key, kept, err := verify.KeyThatSigned(u.c.keys, sigs)
		notes = append(notes, kept...)
		switch {
		case err != nil:
			refuse(err.Error())
			continue
		case key == nil:
			refuse("no copy of it could be kept")
			continue
		}
		src := u.c.sources[string(v.Offer)]
		sources := []verify.KeySource{{Kind: verify.FromKeyServer}}
		if u.link != "" {
			sources = append(sources, verify.KeySource{Kind: verify.FromLink, Link: u.link})
		}
		r, err := verify.Refresh(ctx, f, key, sources, u.releaseKeys, src.Kind)
		notes = append(notes, r.Notes...)
		if err != nil {
			return verify.Verdict{}, nil, ev, notes, err
		}
		j := verify.JudgeSignatures(key, u.found.Covering, u.found.Released, u.now)
		switch {
		case j.Compromised:
			ev.Key = j
			continue
		case !j.OK:
			refuse(j.Reason)
			continue
		}
		facts := verify.Facts(key, src, u.now)
		for _, o := range facts.Owners {
			if slices.Contains(u.c.confirmed[string(v.Offer)], o) {
				facts.Confirmed = append(facts.Confirmed, o)
			}
		}
		return v, &KeyOffer{Key: key, Facts: facts, judgement: j, refreshed: r.Refreshed}, ev, notes, nil
	}
}
