package main

import (
	"context"
	"errors"
	"time"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/store"
)

// cmdSelfUpdate replaces relup with its newest release: a pre-release with
// the newest of any kind, otherwise the newest that isn't a pre-release. A
// development build has no place among them, so it's never replaced.
func cmdSelfUpdate(ctx context.Context, a *app, _ []string) (code int) {
	if !a.version.Release {
		return a.fail("this is a %s, which doesn't update itself", a.version)
	}
	// Before waiting for the lock: another run may replace the file.
	path, err := a.executable()
	if err != nil {
		return a.fail("finding %s's own file: %v", name, err)
	}
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	_, sys, err := a.target()
	if err != nil {
		return a.fail("%v", err)
	}
	s, hasToken := a.session(true, 0)
	defer func() {
		if ctx.Err() == nil { // stopped: nothing more is said
			a.tokenNotes(s, hasToken)
		}
	}()
	c, asset, found, err := core.FindSelf(ctx, s, selfRepoID, a.version.Version, a.goarch)
	if ctx.Err() != nil {
		return exitFailure // stopped: main's exit code says how
	}
	if err != nil {
		return a.fail("%v", err)
	}
	if !found {
		a.say("%s %s is the newest version.\n", name, a.version)
		return exitOK
	}
	in, err := a.installer(l, sys)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() {
		if err := in.Close(); err != nil {
			code = a.fail("%v", err)
		}
	}()
	p := store.Program{Name: name, RepoID: selfRepoID}
	ready, code := a.prepare(ctx, in, s, p, c, asset)
	if code != exitOK {
		return code
	}
	if err := in.PlaceSelf(ctx, p, ready, path); err != nil {
		if ctx.Err() != nil && errors.Is(err, context.Cause(ctx)) {
			return exitFailure
		}
		return a.fail("%v", err)
	}
	a.sayDone(asset.Digest, "Updated %s from %s to %s", name, a.version, c.Version)
	return exitOK
}

// selfNoteAge is how old GitHub's answer may be for selfNote, so that it
// rarely costs a request.
const selfNoteAge = time.Hour

// selfNote says when there's a newer relup. It's only a note: what goes wrong
// isn't said.
func (a *app) selfNote(ctx context.Context) {
	if !a.version.Release || a.flags.quiet {
		return
	}
	s, _ := a.session(true, selfNoteAge)
	c, _, found, err := core.FindSelf(ctx, s, selfRepoID, a.version.Version, a.goarch)
	if err == nil && found && ctx.Err() == nil {
		a.say("%s %s is available: '%s self-update' installs it.\n", name, c.Version, name)
	}
}
