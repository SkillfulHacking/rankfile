package webauthn

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sort"
	"testing"
)

// --- a minimal CBOR encoder for building authenticator fixtures ---

func encHead(major byte, n uint64) []byte {
	switch {
	case n < 24:
		return []byte{major<<5 | byte(n)}
	case n < 256:
		return []byte{major<<5 | 24, byte(n)}
	case n < 65536:
		return binary.BigEndian.AppendUint16([]byte{major<<5 | 25}, uint16(n))
	default:
		return binary.BigEndian.AppendUint32([]byte{major<<5 | 26}, uint32(n))
	}
}

func enc(v any) []byte {
	switch x := v.(type) {
	case int:
		if x >= 0 {
			return encHead(0, uint64(x))
		}
		return encHead(1, uint64(-1-x))
	case []byte:
		return append(encHead(2, uint64(len(x))), x...)
	case string:
		return append(encHead(3, uint64(len(x))), x...)
	case map[any]any:
		keys := make([]any, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return string(enc(keys[i])) < string(enc(keys[j])) })
		out := encHead(5, uint64(len(x)))
		for _, k := range keys {
			out = append(out, enc(k)...)
			out = append(out, enc(x[k])...)
		}
		return out
	}
	panic("unsupported")
}

const (
	rpID   = "example.github.io"
	origin = "https://example.github.io"
)

var cfg = Config{RPID: rpID, RPName: "Test", Origins: []string{origin}}

type authenticator struct {
	credID []byte
	cose   []byte
	sign   func([]byte) []byte
	count  uint32
}

func newES256(t *testing.T) *authenticator {
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	x, y := make([]byte, 32), make([]byte, 32)
	k.X.FillBytes(x)
	k.Y.FillBytes(y)
	cose := enc(map[any]any{1: 2, 3: -7, -1: 1, -2: x, -3: y})
	return &authenticator{credID: []byte("cred-es256-0001"), cose: cose, sign: func(m []byte) []byte {
		h := sha256.Sum256(m)
		s, _ := ecdsa.SignASN1(rand.Reader, k, h[:])
		return s
	}}
}

func newEd25519(t *testing.T) *authenticator {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	cose := enc(map[any]any{1: 1, 3: -8, -1: 6, -2: []byte(pub)})
	return &authenticator{credID: []byte("cred-ed25519-1"), cose: cose, sign: func(m []byte) []byte { return ed25519.Sign(priv, m) }}
}

func clientDataJSON(typ, challenge, org string) []byte {
	b, _ := json.Marshal(map[string]any{"type": typ, "challenge": challenge, "origin": org, "crossOrigin": false})
	return b
}

func (a *authenticator) authData(flags byte, withCred bool) []byte {
	h := sha256.Sum256([]byte(rpID))
	out := append([]byte(nil), h[:]...)
	out = append(out, flags)
	out = binary.BigEndian.AppendUint32(out, a.count)
	if withCred {
		out = append(out, make([]byte, 16)...) // AAGUID
		out = binary.BigEndian.AppendUint16(out, uint16(len(a.credID)))
		out = append(out, a.credID...)
		out = append(out, a.cose...)
	}
	return out
}

func (a *authenticator) register(challenge, org string) CredentialJSON {
	var c CredentialJSON
	c.Type = "public-key"
	c.RawID = Encode(a.credID)
	c.ID = c.RawID
	c.Response.ClientDataJSON = Encode(clientDataJSON("webauthn.create", challenge, org))
	c.Response.AttestationObject = Encode(enc(map[any]any{"fmt": "none", "attStmt": map[any]any{}, "authData": a.authData(flagUP|flagUV|flagAT, true)}))
	return c
}

func (a *authenticator) login(challenge, org string) CredentialJSON {
	a.count++
	ad := a.authData(flagUP|flagUV, false)
	cdj := clientDataJSON("webauthn.get", challenge, org)
	h := sha256.Sum256(cdj)
	var c CredentialJSON
	c.Type = "public-key"
	c.RawID = Encode(a.credID)
	c.ID = c.RawID
	c.Response.ClientDataJSON = Encode(cdj)
	c.Response.AuthenticatorData = Encode(ad)
	c.Response.Signature = Encode(a.sign(append(append([]byte(nil), ad...), h[:]...)))
	c.Response.UserHandle = Encode([]byte("user-1"))
	return c
}

func TestRoundTrip(t *testing.T) {
	for name, mk := range map[string]func(*testing.T) *authenticator{"ES256": newES256, "EdDSA": newEd25519} {
		t.Run(name, func(t *testing.T) {
			a := mk(t)
			reg, err := cfg.FinishRegistration(a.register("chal-reg", origin), "chal-reg")
			if err != nil {
				t.Fatalf("register: %v", err)
			}
			res, err := cfg.FinishLogin(a.login("chal-login", origin), "chal-login", reg.PublicKey, reg.SignCount)
			if err != nil {
				t.Fatalf("login: %v", err)
			}
			if string(res.UserHandle) != "user-1" || res.SignCount != 1 {
				t.Fatalf("unexpected result %+v", res)
			}
		})
	}
}

func TestRejections(t *testing.T) {
	a := newES256(t)
	reg, err := cfg.FinishRegistration(a.register("c1", origin), "c1")
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func() error{
		"wrong challenge on register": func() error { _, err := cfg.FinishRegistration(a.register("c1", origin), "other"); return err },
		"wrong origin on register": func() error {
			_, err := cfg.FinishRegistration(a.register("c1", "https://evil.example"), "c1")
			return err
		},
		"wrong origin on login": func() error {
			_, err := cfg.FinishLogin(a.login("c2", "https://evil.example"), "c2", reg.PublicKey, 0)
			return err
		},
		"bad signature": func() error {
			c := a.login("c3", origin)
			sig, _ := b64.DecodeString(c.Response.Signature)
			sig[len(sig)-1] ^= 0xff
			c.Response.Signature = Encode(sig)
			_, err := cfg.FinishLogin(c, "c3", reg.PublicKey, 0)
			return err
		},
		"counter regression": func() error {
			_, err := cfg.FinishLogin(a.login("c4", origin), "c4", reg.PublicKey, 9999)
			return err
		},
		"wrong RP ID": func() error {
			other := Config{RPID: "other.example", Origins: []string{origin}}
			_, err := other.FinishLogin(a.login("c5", origin), "c5", reg.PublicKey, 0)
			return err
		},
		"create used for get": func() error {
			_, err := cfg.FinishLogin(a.register("c6", origin), "c6", reg.PublicKey, 0)
			return err
		},
		"key from another credential": func() error {
			b := newEd25519(t)
			_, err := cfg.FinishLogin(a.login("c7", origin), "c7", b.cose, 0)
			return err
		},
	}
	for name, f := range cases {
		if err := f(); !errors.Is(err, ErrVerify) {
			t.Errorf("%s: expected ErrVerify, got %v", name, err)
		}
	}
}

func TestCBORRejectsGarbage(t *testing.T) {
	for _, b := range [][]byte{{}, {0x5f}, {0xbf}, {0x9f}, {0xc0, 0x00}, {0x7b, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, {0xa1, 0x01}} {
		if _, _, err := decodeCBOR(b); err == nil {
			t.Errorf("expected error for % x", b)
		}
	}
}

func FuzzCBOR(f *testing.F) {
	f.Add(enc(map[any]any{1: 2, "a": []byte{1, 2}}))
	f.Fuzz(func(t *testing.T, b []byte) { _, _, _ = decodeCBOR(b) })
}
