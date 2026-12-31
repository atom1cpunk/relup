package main

import (
	"context"
	"fmt"
	"slices"

	"github.com/atom1cpunk/relup/internal/core"
	"github.com/atom1cpunk/relup/internal/safetext"
	"github.com/atom1cpunk/relup/internal/store"
)

// cmdPin holds a program at the version that's installed, or installs the
// one given, older or newer, and holds it there. A version that couldn't be
// installed isn't pinned; one that was skipped no longer is.
func cmdPin(ctx context.Context, a *app, args []string) int {
	return a.unwatchInstalled(ctx, a.pin(ctx, args))
}

func (a *app) pin(ctx context.Context, args []string) int {
	want := ""
	if len(args) > 1 {
		var err error
		if want, err = versionArg(args[1]); err != nil {
			return a.fail("%v", err)
		}
	}
	return a.withPrograms(ctx, args[:1], func(r *updateRun, us []*updating) int {
		r.exact = true
		u := us[0]
		switch {
		case u.out != outPending: // it failed
			return r.exit
		case u.p.ReportOnly:
			return a.fail("%s: new versions are only reported, so there's nothing to pin", u.p.Name)
		case want == "" && !u.installed():
			return a.fail("%s isn't installed: name the version to install and pin", u.p.Name)
		}
		itself := u.now.What == core.UpdatedItself
		if itself && want == "" {
			return a.fail("%s updated itself, so its version isn't known: name the version to install and pin", u.p.Name)
		}
		if u.installed() && !itself && (want == "" || core.SameVersion(u.have.Version, want)) {
			want = u.have.Version
		} else {
			if err := r.findVersion(ctx, u, want); err != nil {
				return a.fail("pinning another version needs GitHub: %v", err)
			}
			r.install(ctx, us)
			for _, p := range r.undecided {
				a.tell("%s", p)
			}
			switch u.out {
			case outUpdated, outInstalled, outCurrent:
			case outPending: // stopped: main's exit code says how
				return exitFailure
			default:
				return r.exit
			}
			want = u.n.best.Version
		}
		// After a stop too: the version is in place.
		if err := a.pinAt(r.lock, u.p.Name, want); err != nil {
			return a.fail("%v", err)
		}
		a.say("Pinned %s at %s.\n", u.p.Name, want)
		return r.exit
	})
}

// pinAt saves that program is held at ver, which is installed.
func (a *app) pinAt(l *store.Lock, program, ver string) error {
	return a.changeProgram(l, program, func(p *store.Program) {
		p.Pinned = ver
		p.Skipped = slices.DeleteFunc(p.Skipped, func(s string) bool { return core.SameVersion(s, ver) })
	})
}

// versionArg reads a version the user typed: it may be the release's whole
// tag, "v1.2".
func versionArg(arg string) (string, error) {
	_, ver, _, ok := core.SplitTag(arg)
	if !ok {
		return "", fmt.Errorf("%q isn't a version", safetext.Line(arg))
	}
	return ver, nil
}

// findVersion leaves u pending when the version ver can be installed. It
// returns an error when GitHub can't be asked.
func (r *updateRun) findVersion(ctx context.Context, u *updating, ver string) error {
	c, err := core.FindVersion(ctx, r.s, u.p, r.t, ver)
	if err == nil {
		err = c.Search.From.Problem // never installed from a saved answer
	}
	if ctx.Err() != nil {
		r.end(u, outFailed, exitFailure) // stopped: main's exit code says how
		return nil
	}
	if err != nil {
		return err
	}
	if !c.Search.Choice.Found() {
		r.end(u, outFailed, r.fail("%s: no release %s with a file for this system", u.p.Name, ver))
		return nil
	}
	u.found(c)
	if c.MovedTo != "" {
		r.moved(ctx, u, c.MovedTo)
	}
	if u.out == outPending && r.mayReplaceCommand(ctx, u) {
		r.chooseFile(ctx, u)
	}
	return nil
}

// cmdUnpin releases a pinned program: the next update brings the newest
// version.
func cmdUnpin(ctx context.Context, a *app, args []string) int {
	l, err := a.lock(ctx)
	if err != nil {
		return a.fail("%v", err)
	}
	defer func() { _ = l.Release() }()
	cfg, err := a.changingConfig(ctx, l)
	if code, done := a.answered(err); done {
		return code
	}
	i, err := core.FindProgram(cfg, args[0])
	if err != nil {
		return a.fail("%v", err)
	}
	p := cfg.Programs[i]
	if p.Pinned == "" {
		a.say("%s isn't pinned.\n", p.Name)
		return exitOK
	}
	if err := a.changeProgram(l, p.Name, func(p *store.Program) { p.Pinned = "" }); err != nil {
		return a.fail("%v", err)
	}
	a.say("Unpinned %s.\n", p.Name)
	return exitOK
}

// cmdSkip passes over one version of a program: check and update act as if
// it hadn't been released. It must be a release, so a mistyped version is
// noticed; a saved answer will do, since nothing is installed.
func cmdSkip(ctx context.Context, a *app, args []string) int {
	ver, err := versionArg(args[1])
	if err != nil {
		return a.fail("%v", err)
	}
	return a.withPrograms(ctx, args[:1], func(r *updateRun, us []*updating) int {
		u := us[0]
		if u.out != outPending { // it failed
			return r.exit
		}
		if u.installed() && core.SameVersion(u.have.Version, ver) {
			return a.fail("%s %s is installed already", u.p.Name, u.have.Version)
		}
		c, err := core.FindVersion(ctx, r.s, u.p, r.t, ver)
		if ctx.Err() != nil {
			return exitFailure // stopped: main's exit code says how
		}
		if err != nil {
			return a.fail("%v", err)
		}
		if !c.Search.Choice.Found() {
			return a.fail("%s: no release %s with a file for this system", u.p.Name, ver)
		}
		ver = c.Search.Choice.Best.Version
		err = a.changeProgram(r.lock, u.p.Name, func(p *store.Program) {
			if !slices.Contains(p.Skipped, ver) {
				p.Skipped = append(p.Skipped, ver)
			}
		})
		if err != nil {
			return a.fail("%v", err)
		}
		a.say("Skipped %s %s.\n", u.p.Name, ver)
		return exitOK
	})
}
