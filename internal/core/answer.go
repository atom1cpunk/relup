package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/atom1cpunk/relup/internal/fetch"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/verify"
)

// UI is how core asks the person running relup (GO-PLAN.md §5): the plain
// front end, the TUI, and a scripted fake in core's tests. A security
// question is never answered for the person: --yes doesn't answer it
// (someone there is asked), and with nobody there an implementation fails
// rather than answer.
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
// program with them recorded: a key trusted (trusted_key, key_owner,
// key_from, and in key its public key for state.json) or declined (added to
// declined_keys). After a no, the next key that signed, neither declined
// nor refused, is refreshed, judged and offered in turn (f fetches for
// the refresh); each no declines one more key, so the questions end. A yes
// keeps the keys declined before. With
// no checksum the unverified question follows; after a no to it the
// verdict is Skip, labelled notInstalled. A verdict that would ask with
// nobody there is an error: Decide never gives one, and no question is
// answered for the person (6c.7). On any error the program comes back
// unchanged, so nothing half answered is saved. The caller saves the
// program (SaveTrust, or with a new program).
func Answer(ctx context.Context, ui UI, f *fetch.Client, r VerifyRequest, v Verification) (Verification, store.Program, []byte, error) {
	p := r.Program
	p.DeclinedKeys = slices.Clone(p.DeclinedKeys)
	ask := v.Verdict.Action == verify.AskKey || v.Verdict.Action == verify.AskUnverified
	if ask && !r.Person {
		return v, r.Program, nil, errors.New("a security question with nobody to answer it")
	}
	var key []byte
	for v.Verdict.Action == verify.AskKey {
		if v.Offer == nil || v.first == nil {
			return v, r.Program, nil, errors.New("the first-use question without a key to offer")
		}
		yes, err := ui.TrustKey(ctx, p.Name, v.Offer.Facts, v.Details)
		if err != nil {
			return v, r.Program, nil, err
		}
		o := v.Offer
		fpr := o.Facts.Fingerprint
		v.Offer = nil
		if yes {
			key, err = verify.SerializeKey(o.Key)
			if err != nil {
				return v, r.Program, nil, fmt.Errorf("keeping the key: %w", err)
			}
			p.TrustedKey, p.KeyFrom = verify.Fingerprint(fpr), keyFromName(o.Facts.Source.Kind)
			v.ev.Trusted, v.ev.Key, v.ev.Refreshed = fpr, o.judgement, o.refreshed
			p.KeyOwner = ownerText(cmp.Or(first(o.Facts.Confirmed), first(o.Facts.Owners)))
			v.ev.Owner = p.KeyOwner
			v.Verdict = verify.Decide(v.ev)
			if v.Verdict.Action == verify.Install {
				v.Signed = verify.NewestSigned(v.Findings.Covering, fpr)
			}
			break
		}
		p.DeclinedKeys = append(p.DeclinedKeys, verify.Fingerprint(fpr))
		v.ev.Declined = append(v.ev.Declined, fpr)
		var notes []string
		v.Verdict, v.Offer, v.ev, notes, err = v.first.choose(ctx, f, v.ev)
		if err != nil {
			return v, r.Program, nil, err
		}
		v.keyNotes = append(v.keyNotes, notes...) // Details shows a line once
		v.Details = verify.Details(v.Verdict, v.Findings, r.Release.LeftOut, v.keyNotes)
	}
	if v.Verdict.Action == verify.AskUnverified {
		yes, err := ui.InstallUnverified(ctx, r.Asset.Name)
		if err != nil {
			return v, r.Program, nil, err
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

// trustedOwner returns the owner "signed by …" names for a trusted key
// whose valid owners are owners: the one shown when the user trusted it
// (saved, key_owner) while the key still claims it, otherwise the first.
func trustedOwner(saved string, owners []string) string {
	for _, o := range owners {
		if saved != "" && ownerText(o) == saved {
			return saved
		}
	}
	return ownerText(first(owners))
}

// ownerText returns a key's owner as config.json can hold it: a user ID
// can be any bytes, and JSON takes only valid UTF-8.
func ownerText(owner string) string {
	return strings.ToValidUTF8(owner, "\uFFFD")
}

// first returns the first of s, or "".
func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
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
// config.json, under the lock: its trusted and declined keys in config.json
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
		c.Programs[i].TrustedKey, c.Programs[i].KeyOwner, c.Programs[i].KeyFrom = p.TrustedKey, p.KeyOwner, p.KeyFrom
		c.Programs[i].DeclinedKeys = p.DeclinedKeys
		return nil
	})
	if err != nil {
		return fmt.Errorf("saving the answer about %s's key: %w", p.Name, err)
	}
	return nil
}
