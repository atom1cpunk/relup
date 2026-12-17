// Package verifytest makes OpenPGP keys and signatures for tests
// (GO-PLAN.md §7): v4 and v6 keys with a signing subkey, detached
// signatures (binary or text, armored or not, at a chosen date) and
// clearsigned messages. Signatures that real projects publish, made by
// gpg, are in internal/verify/testdata.
package verifytest

import (
	"bytes"
	"cmp"
	"crypto"
	"testing"
	"time"

	"github.com/ProtonMail/go-crypto/openpgp/armor"
	"github.com/ProtonMail/go-crypto/openpgp/clearsign"
	"github.com/ProtonMail/go-crypto/openpgp/packet"
	openpgp "github.com/ProtonMail/go-crypto/openpgp/v2"
)

// Config returns go-crypto's settings for making keys and signatures at
// time at: Ed25519, v6 or v4.
func Config(at time.Time, v6 bool) *packet.Config {
	c := &packet.Config{Time: func() time.Time { return at }, V6Keys: v6, DefaultHash: crypto.SHA256}
	if v6 {
		c.Algorithm = packet.PubKeyAlgoEd25519
	} else {
		c.Algorithm = packet.PubKeyAlgoEdDSA
		c.Curve = packet.Curve25519
	}
	return c
}

// NewKey makes a key created at created, named name ("" for none), with a
// signing subkey. Signatures are made by the subkey, as projects' are.
func NewKey(t testing.TB, name string, v6 bool, created time.Time) *openpgp.Entity {
	t.Helper()
	c := Config(created, v6)
	var e *openpgp.Entity
	var err error
	if name == "" {
		e, err = openpgp.NewEntityWithoutId(c)
	} else {
		e, err = openpgp.NewEntity(name, "", "release@example.invalid", c)
	}
	if err != nil {
		t.Fatalf("making a key (v6 %v): %v", v6, err)
	}
	if err := e.AddSigningSubkey(c); err != nil {
		t.Fatal(err)
	}
	return e
}

// SigningSubkey returns key's signing subkey.
func SigningSubkey(t testing.TB, key *openpgp.Entity) *openpgp.Subkey {
	t.Helper()
	for i := range key.Subkeys {
		for _, b := range key.Subkeys[i].Bindings {
			if b.Packet.FlagSign {
				return &key.Subkeys[i]
			}
		}
	}
	t.Fatal("the key has no signing subkey")
	return nil
}

// Public returns key's public part, as a project publishes it, armored.
func Public(t testing.TB, key *openpgp.Entity) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := armor.Encode(&buf, "PGP PUBLIC KEY BLOCK", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := key.Serialize(w); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// SignOptions say how to sign.
type SignOptions struct {
	At    time.Time // the signature's date
	Text  bool      // a text signature (0x01) instead of binary (0x00)
	Armor bool      // armored, as ".asc" files are
}

// Sign returns a detached signature of data by key's signing subkey.
func Sign(t testing.TB, key *openpgp.Entity, data []byte, o SignOptions) []byte {
	t.Helper()
	c := Config(o.At, key.PrimaryKey.Version == 6)
	c.SigningKeyId = SigningSubkey(t, key).PublicKey.KeyId
	var buf bytes.Buffer
	params := &openpgp.SignParams{TextSig: o.Text, Config: c}
	var err error
	if o.Armor {
		err = openpgp.ArmoredDetachSign(&buf, []*openpgp.Entity{key}, bytes.NewReader(data), params)
	} else {
		err = openpgp.DetachSignWithParams(&buf, []*openpgp.Entity{key}, bytes.NewReader(data), params)
	}
	if err != nil {
		t.Fatalf("signing: %v", err)
	}
	return buf.Bytes()
}

// Clearsign returns text clearsigned by key's signing subkey at at.
func Clearsign(t testing.TB, key *openpgp.Entity, text []byte, at time.Time) []byte {
	t.Helper()
	c := Config(at, key.PrimaryKey.Version == 6)
	var buf bytes.Buffer
	w, err := clearsign.Encode(&buf, SigningSubkey(t, key).PrivateKey, c)
	if err != nil {
		t.Fatalf("clearsigning: %v", err)
	}
	if _, err := w.Write(text); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// RawOptions say how SignRaw signs.
type RawOptions struct {
	At   time.Time   // the signature's date
	Text bool        // a text signature
	Hash crypto.Hash // the hash; SHA-256 when 0, with go-crypto's salt notation
}

// SignRaw returns a detached signature of data made by priv, built packet
// by packet: unlike Sign, it signs whatever the key's state at that date
// (an expired or revoked key, a backdated date), as an attacker holding
// the key could.
func SignRaw(t testing.TB, priv *packet.PrivateKey, data []byte, o RawOptions) []byte {
	t.Helper()
	c := Config(o.At, priv.Version == 6)
	if o.Hash != 0 {
		// go-crypto's salt notation has no length for old hashes (SHA-1).
		off := false
		c.NonDeterministicSignaturesViaNotation = &off
	}
	sig := &packet.Signature{
		Version:           priv.Version,
		SigType:           packet.SigTypeBinary,
		PubKeyAlgo:        priv.PubKeyAlgo,
		Hash:              cmp.Or(o.Hash, crypto.SHA256),
		CreationTime:      o.At,
		IssuerFingerprint: priv.Fingerprint,
	}
	if o.Text {
		sig.SigType = packet.SigTypeText
	}
	if priv.Version != 6 {
		id := priv.KeyId
		sig.IssuerKeyId = &id
	}
	h, err := sig.PrepareSign(c)
	if err != nil {
		t.Fatal(err)
	}
	if o.Text {
		w := openpgp.NewCanonicalTextHash(h)
		_, _ = w.Write(data)
	} else {
		_, _ = h.Write(data)
	}
	if err := sig.Sign(h, priv, c); err != nil {
		t.Fatalf("signing: %v", err)
	}
	var buf bytes.Buffer
	if err := sig.Serialize(&buf); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// ExtendSubkey gives sub, a subkey of key, a new binding signature made at
// at with lifetime (from the subkey's creation), as a project extends a
// subkey's expiry; go-crypto's ReSign keeps the old lifetime.
func ExtendSubkey(t testing.TB, key *openpgp.Entity, sub *openpgp.Subkey, at time.Time, lifetime time.Duration) {
	t.Helper()
	c := Config(at, key.PrimaryKey.Version == 6)
	old := sub.Bindings[len(sub.Bindings)-1].Packet
	secs := uint32(lifetime / time.Second) //nolint:gosec // G115: test lifetimes are days
	binding := &packet.Signature{
		Version:                   old.Version,
		SigType:                   packet.SigTypeSubkeyBinding,
		PubKeyAlgo:                key.PrimaryKey.PubKeyAlgo,
		Hash:                      old.Hash,
		CreationTime:              at,
		IssuerKeyId:               old.IssuerKeyId,
		IssuerFingerprint:         key.PrimaryKey.Fingerprint,
		FlagsValid:                true,
		FlagSign:                  old.FlagSign,
		FlagEncryptCommunications: old.FlagEncryptCommunications,
		FlagEncryptStorage:        old.FlagEncryptStorage,
		KeyLifetimeSecs:           &secs,
	}
	if old.EmbeddedSignature != nil {
		back := &packet.Signature{
			Version:           old.EmbeddedSignature.Version,
			SigType:           packet.SigTypePrimaryKeyBinding,
			PubKeyAlgo:        sub.PublicKey.PubKeyAlgo,
			Hash:              old.EmbeddedSignature.Hash,
			CreationTime:      at,
			IssuerKeyId:       old.EmbeddedSignature.IssuerKeyId,
			IssuerFingerprint: sub.PublicKey.Fingerprint,
		}
		if err := back.CrossSignKey(sub.PublicKey, key.PrimaryKey, sub.PrivateKey, c); err != nil {
			t.Fatalf("back-signing: %v", err)
		}
		binding.EmbeddedSignature = back
	}
	if err := binding.SignKey(sub.PublicKey, key.PrivateKey, c); err != nil {
		t.Fatalf("binding: %v", err)
	}
	sub.Bindings = append(sub.Bindings, packet.NewVerifiableSig(binding))
}

// RevokeUserID adds to key a revocation of its user ID name, made at at.
func RevokeUserID(t testing.TB, key *openpgp.Entity, name string, at time.Time) {
	t.Helper()
	pk := key.PrimaryKey
	sig := &packet.Signature{
		Version:           pk.Version,
		SigType:           packet.SigTypeCertificationRevocation,
		PubKeyAlgo:        pk.PubKeyAlgo,
		Hash:              crypto.SHA256,
		CreationTime:      at,
		IssuerFingerprint: pk.Fingerprint,
	}
	if pk.Version != 6 {
		id := pk.KeyId
		sig.IssuerKeyId = &id
	}
	if err := sig.SignUserId(name, pk, key.PrivateKey, Config(at, pk.Version == 6)); err != nil {
		t.Fatalf("revoking %s: %v", name, err)
	}
	id := key.Identities[name]
	id.Revocations = append(id.Revocations, packet.NewVerifiableSig(sig))
}
