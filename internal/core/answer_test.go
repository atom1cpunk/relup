package core

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"

	"github.com/atom1cpunk/relup/internal/github/githubtest"
	"github.com/atom1cpunk/relup/internal/store"
	"github.com/atom1cpunk/relup/internal/verify"
	"github.com/atom1cpunk/relup/internal/verify/verifytest"
)

// scriptedUI answers the questions it is given, in order, and records
// every question asked. A question beyond its script fails the test: no
// question is answered by default.
type scriptedUI struct {
	t       *testing.T
	answers []bool
	asked   []string
}

func (u *scriptedUI) answer(q string) (bool, error) {
	u.asked = append(u.asked, q)
	if len(u.answers) == 0 {
		u.t.Errorf("asked %q with no answer scripted", q)
		return false, context.Canceled
	}
	a := u.answers[0]
	u.answers = u.answers[1:]
	return a, nil
}

func (u *scriptedUI) TrustKey(_ context.Context, program string, f verify.KeyFacts, _ []string) (bool, error) {
	return u.answer("trust " + program + " " + verify.Fingerprint(f.Fingerprint))
}

func (u *scriptedUI) InstallUnverified(_ context.Context, file string) (bool, error) {
	return u.answer("unverified " + file)
}

// answerCase is a release for TestAnswer: one program file, signed or not,
// with or without a digest.
func answerCase(t *testing.T, key *openpgp.Entity, digest bool) verifyRun {
	program := []byte("app 1.0")
	file := githubtest.Asset{ID: 100, Name: "app-1.0-x86_64.AppImage", Data: program, NoDigest: !digest}
	vr := verifyRun{assets: []githubtest.Asset{file}, keyServer: map[string][]byte{}}
	if key != nil {
		vr.assets = append(vr.assets, githubtest.Asset{ID: 101, Name: file.Name + ".asc", Data: verifytest.Sign(t, key, program, verifytest.SignOptions{At: verifyT0.Add(time.Hour), Armor: true})})
		pub := verifytest.Public(t, key)
		vr.keyServer["/vks/v1/by-fingerprint/"+verify.Fingerprint(key.PrimaryKey.Fingerprint)] = pub
		vr.keyServer["/vks/v1/by-fingerprint/"+verify.Fingerprint(verifytest.SigningSubkey(t, key).PublicKey.Fingerprint)] = pub
	}
	return vr
}

// TestAnswer checks the questions and what each answer records and
// decides (6b.3, 6b.4, 6c.4).
func TestAnswer(t *testing.T) {
	key := verifytest.NewKey(t, "App", false, verifyT0)
	fpr := verify.Fingerprint(key.PrimaryKey.Fingerprint)
	trustQ := "trust app " + fpr
	unverifiedQ := "unverified app-1.0-x86_64.AppImage"
	tests := []struct {
		name     string
		vr       verifyRun
		answers  []bool
		asked    []string
		action   verify.Action
		label    string
		trusted  string
		from     string
		declined string
	}{
		{"the key trusted", answerCase(t, key, true), []bool{true}, []string{trustQ},
			verify.Install, "signed by App <release@example.invalid>", fpr, "keyserver", ""},
		{"the key declined, a digest", answerCase(t, key, true), []bool{false}, []string{trustQ},
			verify.Install, "signature not trusted (checksum ✓)", "", "", fpr},
		{"the key declined, no checksum, then yes", answerCase(t, key, false), []bool{false, true}, []string{trustQ, unverifiedQ},
			verify.Install, "not signed, no checksum", "", "", fpr},
		{"the key declined, no checksum, then no", answerCase(t, key, false), []bool{false, false}, []string{trustQ, unverifiedQ},
			verify.Skip, notInstalled, "", "", fpr},
		{"the key trusted, no checksum", answerCase(t, key, false), []bool{true}, []string{trustQ},
			verify.Install, "signed by App <release@example.invalid>", fpr, "keyserver", ""},
		{"unverified, yes", answerCase(t, nil, false), []bool{true}, []string{unverifiedQ},
			verify.Install, "not signed, no checksum", "", "", ""},
		{"unverified, no", answerCase(t, nil, false), []bool{false}, []string{unverifiedQ},
			verify.Skip, notInstalled, "", "", ""},
		{"nothing to ask", answerCase(t, nil, true), nil, nil,
			verify.Install, "not signed (checksum ✓)", "", "", ""},
	}
	for _, tt := range tests {
		tt.vr.person = true
		req, v, err := tt.vr.runReq(t)
		if err != nil {
			t.Fatalf("Verify(%s) = %v", tt.name, err)
		}
		ui := &scriptedUI{t: t, answers: tt.answers}
		got, p, keyData, err := Answer(t.Context(), ui, req, v)
		if err != nil {
			t.Errorf("Answer(%s) = %v", tt.name, err)
			continue
		}
		if diff := cmp.Diff(tt.asked, ui.asked); diff != "" {
			t.Errorf("Answer(%s) questions mismatch (-want +got):\n%s", tt.name, diff)
		}
		if got.Verdict.Action != tt.action || got.Verdict.Label != tt.label || p.TrustedKey != tt.trusted || p.KeyFrom != tt.from || p.DeclinedKey != tt.declined {
			t.Errorf("Answer(%s) = %v %q, trusted %q from %q, declined %q; want %v %q, trusted %q from %q, declined %q",
				tt.name, got.Verdict.Action, got.Verdict.Label, p.TrustedKey, p.KeyFrom, p.DeclinedKey, tt.action, tt.label, tt.trusted, tt.from, tt.declined)
		}
		if (keyData != nil) != (tt.trusted != "") || (tt.trusted != "") != !got.Signed.IsZero() {
			t.Errorf("Answer(%s) key %d bytes, signed %v; want a key and a signing date only when trusted", tt.name, len(keyData), got.Signed)
		}
		if got.Details[len(got.Details)-1] != "result: "+tt.label {
			t.Errorf("Answer(%s) details end %q, want the result %q", tt.name, got.Details[len(got.Details)-1], tt.label)
		}
	}
}

// TestNoQuestionUnattended checks that with nobody there no security
// question is ever asked or answered (6c.7): every case that asks someone
// there asks nothing, and Answer refuses a verdict that would ask.
func TestNoQuestionUnattended(t *testing.T) {
	key := verifytest.NewKey(t, "App", false, verifyT0)
	for _, vr := range []verifyRun{answerCase(t, key, true), answerCase(t, key, false), answerCase(t, nil, false), answerCase(t, nil, true)} {
		req, v, err := vr.runReq(t)
		if err != nil {
			t.Fatal(err)
		}
		ui := &scriptedUI{t: t}
		got, _, _, err := Answer(t.Context(), ui, req, v)
		if err != nil || len(ui.asked) != 0 || got.Verdict.Action == verify.AskKey || got.Verdict.Action == verify.AskUnverified {
			t.Errorf("Answer(nobody there, %v %q) = %v %q, asked %q, %v; want no question", v.Verdict.Action, v.Verdict.Label, got.Verdict.Action, got.Verdict.Label, ui.asked, err)
		}
	}
	for _, a := range []verify.Action{verify.AskKey, verify.AskUnverified} {
		ui := &scriptedUI{t: t}
		v := Verification{Verdict: verify.Verdict{Action: a}, Offer: &KeyOffer{}}
		if _, _, _, err := Answer(t.Context(), ui, VerifyRequest{}, v); err == nil || len(ui.asked) != 0 {
			t.Errorf("Answer(%v, nobody there) = %v, asked %q; want an error and no question", a, err, ui.asked)
		}
	}
}

// TestSaveTrust checks that an answer is saved for a program in
// config.json: the key in state.json first, then the fingerprint.
func TestSaveTrust(t *testing.T) {
	dirs, err := store.XDGDirs(func(string) string { return "" }, t.TempDir(), "relup")
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), dirs.LockFile(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Release() }()
	if err := lock.UpdateConfig(dirs, func(c *store.Config) error {
		c.Programs = append(c.Programs, store.Program{Name: "app", RepoID: 1, DeclinedKey: "OLD"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p := store.Program{Name: "app", TrustedKey: "ABCD", KeyFrom: "release"}
	if err := SaveTrust(lock, dirs, p, []byte("key")); err != nil {
		t.Fatalf("SaveTrust() = %v", err)
	}
	c, _, err := store.LoadConfig(dirs)
	if err != nil {
		t.Fatal(err)
	}
	s, _, err := store.LoadState(dirs)
	if err != nil {
		t.Fatal(err)
	}
	want := store.Program{Name: "app", RepoID: 1, Prefixes: []string{}, TrustedKey: "ABCD", KeyFrom: "release"}
	if diff := cmp.Diff(want, c.Programs[0]); diff != "" || string(s.Program("app").Key) != "key" {
		t.Errorf("SaveTrust() config mismatch (-want +got):\n%s state key %q", diff, s.Program("app").Key)
	}
	if err := SaveTrust(lock, dirs, store.Program{Name: "gone"}, nil); err == nil {
		t.Errorf("SaveTrust(a program not in config.json) = nil, want an error")
	}
}
