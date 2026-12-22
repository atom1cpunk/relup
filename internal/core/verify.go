package core

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/github"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/verify"
)

// A VerifyRequest is what checking one downloaded program file needs.
type VerifyRequest struct {
	Program store.Program
	// StoredKey is the trusted key as state.json keeps it; empty while no
	// key is trusted.
	StoredKey []byte
	Release   github.Release
	Asset     github.Asset // the program file
	Path      string       // where it was downloaded (Download)
	// Floor is the date of the installed version's signature (6b.9); zero
	// when there is none.
	Floor time.Time
	// Older: the user asked for an older version (5c.3).
	Older bool
	// Person: someone is there to answer a question (9b.1).
	Person bool
}

// A Verification is what checking a program file found.
type Verification struct {
	Verdict  verify.Verdict
	Findings verify.Findings
	// Details are the verification details (6c.9).
	Details []string
	// Offer is, when the verdict asks the first-use question, the key it
	// offers; nil otherwise.
	Offer *KeyOffer
	// ev, keyNotes and first are what the verdict was decided from, for
	// deciding again once the person answers (Answer); first is nil
	// unless no key is trusted.
	ev       verify.Evidence
	keyNotes []string
	first    *firstUse
	// Signed is the date of the newest good signature by the trusted key,
	// which the install records as the next update's floor (6b.9); zero
	// unless the verdict installs a file signed by it.
	Signed time.Time
}

// Verify checks the program file r.Asset, downloaded at r.Path, by every
// check its release offers (6a, 6b, 6c): GitHub's digest, the checksum
// lists and signature files that may cover it, and, with a trusted key,
// the key refreshed from its sources and the release's key files first
// (RefreshKey), then judged at the release's date; with none, the keys
// that may have made the signatures are looked up for the first-use
// question (lookUpKeys, firstUse.choose). The release's small
// files are downloaded by their IDs, in memory. A file that can't be
// downloaded, or a stop, is an error, never a result with a check left
// out; one over the size limit for small files (15.5) counts as none,
// with a note. now is this computer's clock.
func Verify(ctx context.Context, s *github.Session, f *fetch.Client, l *store.Lock, d store.Dirs, r VerifyRequest, now time.Time) (Verification, error) {
	names := assetNames(r.Release)
	lists := verify.ChecksumLists(names, r.Asset.Name)
	sigs := verify.SignatureFiles(names, r.Asset.Name)
	keyFiles := verify.KeyFiles(names)

	var notes []string
	data := map[string][]byte{}
	get := func(name string) (ok bool, err error) {
		if _, done := data[name]; done {
			return true, nil
		}
		a, found := assetNamed(r.Release, name)
		if !found {
			return false, nil
		}
		b, err := s.DownloadSmall(ctx, r.Program.RepoID, a)
		switch {
		case errors.Is(err, fetch.ErrTooLarge):
			notes = append(notes, fmt.Sprintf("%s: too large to check (%v)", name, err))
			return false, nil
		case err != nil:
			return false, fmt.Errorf("downloading %s to check %s: %w", name, r.Asset.Name, err)
		}
		data[name] = b
		return true, nil
	}

	files := verify.Files{
		File: r.Asset.Name, Path: r.Path, Digest: r.Asset.Digest,
		Uploaded: r.Asset.Uploaded, Published: r.Release.Published,
		Digests: map[string]string{},
	}
	for _, a := range r.Release.Assets {
		files.Digests[a.Name] = a.Digest
	}
	for _, name := range lists {
		ok, err := get(name)
		if err != nil {
			return Verification{}, err
		}
		if ok {
			a, _ := assetNamed(r.Release, name)
			files.Lists = append(files.Lists, verify.Download{Name: name, Data: data[name], Uploaded: a.Uploaded})
		}
	}
	for _, sf := range sigs {
		ok, err := get(sf.Name)
		if err != nil {
			return Verification{}, err
		}
		if ok {
			a, _ := assetNamed(r.Release, sf.Name)
			files.Signatures = append(files.Signatures, verify.Download{Name: sf.Name, Signed: sf.Signed, Data: data[sf.Name], Uploaded: a.Uploaded})
		}
	}
	releaseKeys := map[string][]byte{}
	for _, name := range keyFiles {
		ok, err := get(name)
		if err != nil {
			return Verification{}, err
		}
		if ok {
			releaseKeys[name] = data[name]
		}
	}

	hashes, err := verify.HashFile(ctx, r.Path)
	if err != nil {
		return Verification{}, err
	}
	files.Hashes = hashes

	var key *openpgp.Entity
	var refreshed verify.Refreshed
	if r.Program.TrustedKey != "" {
		key, refreshed, err = RefreshKey(ctx, f, l, d, r.Program, r.StoredKey, releaseKeys)
		if err != nil {
			return Verification{}, err
		}
	}
	var keys openpgp.EntityList
	if key != nil {
		keys = openpgp.EntityList{key}
	}
	found, err := verify.Gather(ctx, keys, files, now)
	if err != nil {
		return Verification{}, err
	}
	keyNotes := refreshed.Notes
	var first *firstUse
	if key == nil {
		// First use: the keys that may have made the signatures, then the
		// checks again with them.
		c, err := lookUpKeys(ctx, f, r.Program.KeyLink, found.Covering, releaseKeys, now)
		if err != nil {
			return Verification{}, err
		}
		if len(c.keys) > 0 {
			found, err = verify.Gather(ctx, c.keys, files, now)
			if err != nil {
				return Verification{}, err
			}
		}
		first = &firstUse{link: r.Program.KeyLink, c: c, releaseKeys: releaseKeys, now: now}
	}
	found.Notes = append(notes, found.Notes...)

	ev := verify.Evidence{
		Digest: found.Digest, Lists: found.Lists, Signatures: found.Covering,
		Floor: r.Floor, Older: r.Older, Refreshed: refreshed.Refreshed,
		Immutable: r.Release.Immutable, Person: r.Person,
	}
	for _, k := range r.Program.DeclinedKeys {
		if declined, err := hex.DecodeString(k); err == nil {
			ev.Declined = append(ev.Declined, declined)
		}
	}
	v := Verification{Findings: found}
	if key != nil {
		ev.Trusted = key.PrimaryKey.Fingerprint
		ev.Key = verify.JudgeSignatures(key, found.Covering, found.Released, now)
		if owners := verify.Facts(key, verify.KeySource{}, now).Owners; len(owners) > 0 {
			ev.Owner = owners[0]
		}
		v.Verdict = verify.Decide(ev)
	} else {
		first.found = found
		j, compromised, err := first.compromise()
		if err != nil {
			return Verification{}, err
		}
		if compromised {
			ev.Key = j
		}
		v.Verdict, v.Offer, ev, keyNotes, err = first.choose(ctx, f, ev)
		if err != nil {
			return Verification{}, err
		}
		v.first = first
	}
	v.ev, v.keyNotes = ev, keyNotes
	v.Details = verify.Details(v.Verdict, found, r.Release.LeftOut, keyNotes)
	if key != nil && v.Verdict.Action == verify.Install {
		v.Signed = verify.NewestSigned(found.Covering, ev.Trusted)
	}
	return v, nil
}

// assetNamed returns r's file called name.
func assetNamed(r github.Release, name string) (github.Asset, bool) {
	for _, a := range r.Assets {
		if a.Name == name {
			return a, true
		}
	}
	return github.Asset{}, false
}
