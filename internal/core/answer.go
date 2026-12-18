package core

import (
	"context"
	"errors"
	"fmt"

	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/verify"
)

// UI is how core asks the person running relup (GO-PLAN.md §5): the plain
// front end, the TUI, and a scripted fake in core's tests. A security
// question is never answered for the person: with nobody there, or under
// --yes, an implementation fails rather than answer.
type UI interface {
	// TrustKey asks the first-use question for program's key (6b.3): its
	// facts, with no default and the verification details on request.
	TrustKey(ctx context.Context, program string, facts verify.KeyFacts, details []string) (bool, error)
	// InstallUnverified asks the unverified question for the program file
	// called file (6c.4), default no.
	InstallUnverified(ctx context.Context, file string) (bool, error)
}

// notInstalled is the label when the person said no to the unverified
// question.
const notInstalled = "not installed: no checksum or signature"

// Answer asks the person what v's verdict leaves to them (6b.3, 6c.4)
// and returns the verification decided again with the answers, and the
// program with them recorded: a key trusted (trusted_key, key_from, and
// in key its public key for state.json) or declined (declined_key). A
// decline is decided again, so with no checksum the unverified question
// follows. After a no to that one the verdict is Skip, labelled
// notInstalled. A verdict that would ask with nobody there is an error:
// Decide never gives one, and no question is answered for the person
// (6c.7). The caller saves the program (SaveTrust, or with a new
// program).
func Answer(ctx context.Context, ui UI, r VerifyRequest, v Verification) (Verification, store.Program, []byte, error) {
	p := r.Program
	var key []byte
	ask := v.Verdict.Action == verify.AskKey || v.Verdict.Action == verify.AskUnverified
	if ask && !r.Person {
		return v, p, nil, errors.New("a security question with nobody to answer it")
	}
	if v.Verdict.Action == verify.AskKey {
		if v.Offer == nil {
			return v, p, nil, errors.New("the first-use question without a key to offer")
		}
		yes, err := ui.TrustKey(ctx, p.Name, v.Offer.Facts, v.Details)
		if err != nil {
			return v, p, nil, err
		}
		fpr := v.Offer.Facts.Fingerprint
		if yes {
			key, err = verify.SerializeKey(v.Offer.Key)
			if err != nil {
				return v, p, nil, fmt.Errorf("keeping the key: %w", err)
			}
			p.TrustedKey, p.KeyFrom, p.DeclinedKey = verify.Fingerprint(fpr), keyFromName(v.Offer.Facts.Source.Kind), ""
			v.ev.Trusted, v.ev.Key, v.ev.Refreshed = fpr, v.Offer.judgement, true
			if len(v.Offer.Facts.Owners) > 0 {
				v.ev.Owner = v.Offer.Facts.Owners[0]
			}
		} else {
			p.DeclinedKey = verify.Fingerprint(fpr)
			v.ev.Declined = fpr
		}
		v.Offer = nil
		v.Verdict = verify.Decide(v.ev)
		if yes && v.Verdict.Action == verify.Install {
			v.Signed = verify.NewestSigned(v.Findings.Covering, fpr)
		}
	}
	if v.Verdict.Action == verify.AskUnverified {
		yes, err := ui.InstallUnverified(ctx, r.Asset.Name)
		if err != nil {
			return v, p, key, err
		}
		if yes {
			v.Verdict.Action = verify.Install
		} else {
			v.Verdict.Action, v.Verdict.Label = verify.Skip, notInstalled
		}
	}
	v.Details = verify.Details(v.Verdict, v.Findings, r.Release.LeftOut, v.keyNotes)
	return v, p, key, nil
}

// keyFromName is key_from's value for a source (store.Program.KeyFrom).
func keyFromName(k verify.SourceKind) string {
	switch k {
	case verify.FromKeyServer:
		return "keyserver"
	case verify.FromLink:
		return "link"
	case verify.FromRelease:
		return "release"
	}
	return ""
}

// SaveTrust saves what Answer recorded for p, a program already in
// config.json, under the lock: its trusted or declined key in config.json
// and, when key isn't nil, the trusted key's public key in state.json
// (6b.4). The key is saved first, so a trusted fingerprint never names a
// key state.json lacks.
func SaveTrust(l *store.Lock, d store.Dirs, p store.Program, key []byte) error {
	if key != nil {
		err := l.UpdateState(d, func(s *store.State) error {
			s.Program(p.Name).Key = key
			return nil
		})
		if err != nil {
			return fmt.Errorf("saving the trusted key: %w", err)
		}
	}
	err := l.UpdateConfig(d, func(c *store.Config) error {
		i, err := FindProgram(*c, p.Name)
		if err != nil {
			return err
		}
		c.Programs[i].TrustedKey, c.Programs[i].KeyFrom, c.Programs[i].DeclinedKey = p.TrustedKey, p.KeyFrom, p.DeclinedKey
		return nil
	})
	if err != nil {
		return fmt.Errorf("saving the answer about %s's key: %w", p.Name, err)
	}
	return nil
}
