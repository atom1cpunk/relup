package core

import (
	"context"
	"fmt"

	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/verify"
)

// KeySources returns the sources a program's trusted key is refreshed
// from, besides the new release's key files (6b.10): keys.openpgp.org if
// the key came from there, and the user's link if one was given.
func KeySources(p store.Program) []verify.KeySource {
	var srcs []verify.KeySource
	if p.KeyFrom == "keyserver" {
		srcs = append(srcs, verify.KeySource{Kind: verify.FromKeyServer})
	}
	if p.KeyLink != "" {
		srcs = append(srcs, verify.KeySource{Kind: verify.FromLink, Link: p.KeyLink})
	}
	return srcs
}

// keyFrom returns where p's trusted key first came from (key_from), the
// one source that refreshes it; 0, none, for a value relup doesn't know,
// so the summary says "key not refreshed".
func keyFrom(p store.Program) verify.SourceKind {
	switch p.KeyFrom {
	case "keyserver":
		return verify.FromKeyServer
	case "link":
		return verify.FromLink
	case "release":
		return verify.FromRelease
	}
	return 0
}

// RefreshKey refreshes program p's trusted key, stored as stored in
// state.json, from its sources and the new release's key files
// (releaseFiles, name to contents), just before an update is installed
// (6b.10). Anything new is saved under the lock at once, whatever comes
// of the install, and even when the refresh is stopped, so a revocation
// that blocks it is never forgotten. It returns the key to check the
// update with. A stored key that isn't the trusted one, or a failed save,
// is an error: the update can't be checked.
func RefreshKey(ctx context.Context, f *fetch.Client, l *store.Lock, d store.Dirs, p store.Program, stored []byte, releaseFiles map[string][]byte) (*openpgp.Entity, verify.Refreshed, error) {
	key, err := verify.LoadTrusted(p.TrustedKey, stored)
	if err != nil {
		return nil, verify.Refreshed{}, err
	}
	r, stopped := verify.Refresh(ctx, f, key, KeySources(p), releaseFiles, keyFrom(p))
	if r.Changed {
		// Saved even when the refresh was stopped: a revocation merged
		// from the first source isn't lost to a Ctrl-C during the next.
		data, err := verify.SerializeKey(key)
		if err != nil {
			return nil, r, err
		}
		err = l.UpdateState(d, func(s *store.State) error {
			s.Program(p.Name).Key = data
			return nil
		})
		if err != nil {
			return nil, r, fmt.Errorf("saving the refreshed key: %w", err)
		}
	}
	if stopped != nil {
		return nil, r, stopped
	}
	return key, r, nil
}
