// Package webauthn implements the relying-party checks for passkeys (WebAuthn Level 2)
// with the Go standard library only.
//
// Scope, on purpose: attestation conveyance "none" (attestation statements are not
// verified, which is the normal choice for consumer sign-in), and the three
// algorithms browsers and platform authenticators use: ES256 (-7), EdDSA (-8) and
// RS256 (-257). Everything a relying party must check for sign-in safety is checked:
// type, challenge, origin, cross-origin flag, RP ID hash, user-presence (and
// user-verification when required), signature, and signature-counter regressions.
package webauthn

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
)

const (
	AlgES256 = -7
	AlgEdDSA = -8
	AlgRS256 = -257

	flagUP = 0x01
	flagUV = 0x04
	flagAT = 0x40
	flagED = 0x80
)

var (
	ErrVerify = errors.New("webauthn: verification failed")
	b64       = base64.RawURLEncoding
)

// Config describes this relying party.
type Config struct {
	RPID      string   // e.g. "skillfulhacking.github.io"
	RPName    string   // shown by the authenticator
	Origins   []string // exact origins pages may call from, e.g. "https://skillfulhacking.github.io"
	RequireUV bool
}

// CredentialJSON is PublicKeyCredential.toJSON() as sent by browsers.
type CredentialJSON struct {
	ID       string `json:"id"`
	RawID    string `json:"rawId"`
	Type     string `json:"type"`
	Response struct {
		ClientDataJSON    string `json:"clientDataJSON"`
		AttestationObject string `json:"attestationObject"`
		AuthenticatorData string `json:"authenticatorData"`
		Signature         string `json:"signature"`
		UserHandle        string `json:"userHandle"`
	} `json:"response"`
}

type clientData struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin bool   `json:"crossOrigin"`
}

// NewChallenge returns 32 random bytes encoded for the browser.
func NewChallenge(rand func([]byte) error) (string, error) {
	b := make([]byte, 32)
	if err := rand(b); err != nil {
		return "", err
	}
	return b64.EncodeToString(b), nil
}

func (c Config) checkClientData(raw []byte, wantType, challenge string) error {
	var cd clientData
	if err := json.Unmarshal(raw, &cd); err != nil {
		return fmt.Errorf("%w: client data: %v", ErrVerify, err)
	}
	if cd.Type != wantType {
		return fmt.Errorf("%w: type %q", ErrVerify, cd.Type)
	}
	if subtle.ConstantTimeCompare([]byte(cd.Challenge), []byte(challenge)) != 1 {
		return fmt.Errorf("%w: challenge mismatch", ErrVerify)
	}
	if !slices.Contains(c.Origins, cd.Origin) {
		return fmt.Errorf("%w: origin %q not allowed", ErrVerify, cd.Origin)
	}
	if cd.CrossOrigin {
		return fmt.Errorf("%w: cross-origin call", ErrVerify)
	}
	return nil
}

type authData struct {
	rpIDHash  []byte
	flags     byte
	signCount uint32
	credID    []byte
	coseKey   []byte
}

func parseAuthData(b []byte, wantCred bool) (*authData, error) {
	if len(b) < 37 {
		return nil, fmt.Errorf("%w: authenticator data too short", ErrVerify)
	}
	ad := &authData{rpIDHash: b[:32], flags: b[32], signCount: binary.BigEndian.Uint32(b[33:37])}
	rest := b[37:]
	if ad.flags&flagAT != 0 {
		if len(rest) < 18 {
			return nil, fmt.Errorf("%w: attested data too short", ErrVerify)
		}
		l := int(binary.BigEndian.Uint16(rest[16:18]))
		rest = rest[18:]
		if l == 0 || l > 1023 || len(rest) < l {
			return nil, fmt.Errorf("%w: bad credential id length", ErrVerify)
		}
		ad.credID = append([]byte(nil), rest[:l]...)
		rest = rest[l:]
		_, n, err := decodeCBOR(rest)
		if err != nil {
			return nil, fmt.Errorf("%w: credential key: %v", ErrVerify, err)
		}
		ad.coseKey = append([]byte(nil), rest[:n]...)
		rest = rest[n:]
	} else if wantCred {
		return nil, fmt.Errorf("%w: no attested credential", ErrVerify)
	}
	if ad.flags&flagED != 0 {
		_, n, err := decodeCBOR(rest)
		if err != nil {
			return nil, fmt.Errorf("%w: extensions: %v", ErrVerify, err)
		}
		rest = rest[n:]
	}
	if len(rest) != 0 {
		return nil, fmt.Errorf("%w: trailing authenticator data", ErrVerify)
	}
	return ad, nil
}

func (c Config) checkAuthData(ad *authData) error {
	want := sha256.Sum256([]byte(c.RPID))
	if subtle.ConstantTimeCompare(ad.rpIDHash, want[:]) != 1 {
		return fmt.Errorf("%w: RP ID mismatch", ErrVerify)
	}
	if ad.flags&flagUP == 0 {
		return fmt.Errorf("%w: user not present", ErrVerify)
	}
	if c.RequireUV && ad.flags&flagUV == 0 {
		return fmt.Errorf("%w: user not verified", ErrVerify)
	}
	return nil
}

// Registered is a newly created credential to store.
type Registered struct {
	ID        []byte
	PublicKey []byte
	Alg       int
	SignCount uint32
}

// FinishRegistration verifies navigator.credentials.create() output.
func (c Config) FinishRegistration(cred CredentialJSON, challenge string) (*Registered, error) {
	if cred.Type != "public-key" {
		return nil, fmt.Errorf("%w: credential type", ErrVerify)
	}
	cdj, err := b64.DecodeString(cred.Response.ClientDataJSON)
	if err != nil {
		return nil, fmt.Errorf("%w: clientDataJSON encoding", ErrVerify)
	}
	if err := c.checkClientData(cdj, "webauthn.create", challenge); err != nil {
		return nil, err
	}
	ao, err := b64.DecodeString(cred.Response.AttestationObject)
	if err != nil {
		return nil, fmt.Errorf("%w: attestationObject encoding", ErrVerify)
	}
	obj, n, err := decodeCBOR(ao)
	if err != nil || n != len(ao) {
		return nil, fmt.Errorf("%w: attestation object", ErrVerify)
	}
	m, ok := obj.(map[any]any)
	if !ok {
		return nil, fmt.Errorf("%w: attestation object shape", ErrVerify)
	}
	raw, ok := m["authData"].([]byte)
	if !ok {
		return nil, fmt.Errorf("%w: missing authData", ErrVerify)
	}
	// Attestation statements (fmt/attStmt) are intentionally not verified: we requested "none".
	ad, err := parseAuthData(raw, true)
	if err != nil {
		return nil, err
	}
	if err := c.checkAuthData(ad); err != nil {
		return nil, err
	}
	rawID, err := b64.DecodeString(cred.RawID)
	if err != nil || subtle.ConstantTimeCompare(rawID, ad.credID) != 1 {
		return nil, fmt.Errorf("%w: credential id mismatch", ErrVerify)
	}
	_, alg, err := parseCOSEKey(ad.coseKey)
	if err != nil {
		return nil, err
	}
	return &Registered{ID: ad.credID, PublicKey: ad.coseKey, Alg: alg, SignCount: ad.signCount}, nil
}

// Assertion is the result of a successful sign-in check.
type Assertion struct {
	CredentialID []byte
	UserHandle   []byte
	SignCount    uint32
}

// ParseAssertionIDs extracts the credential id and user handle so the caller can look up the stored key.
func ParseAssertionIDs(cred CredentialJSON) (credID, userHandle []byte, err error) {
	credID, err = b64.DecodeString(cred.RawID)
	if err != nil || len(credID) == 0 {
		return nil, nil, fmt.Errorf("%w: rawId", ErrVerify)
	}
	if cred.Response.UserHandle != "" {
		userHandle, err = b64.DecodeString(cred.Response.UserHandle)
		if err != nil {
			return nil, nil, fmt.Errorf("%w: userHandle", ErrVerify)
		}
	}
	return credID, userHandle, nil
}

// FinishLogin verifies navigator.credentials.get() output against the stored public key.
func (c Config) FinishLogin(cred CredentialJSON, challenge string, coseKey []byte, storedCount uint32) (*Assertion, error) {
	if cred.Type != "public-key" {
		return nil, fmt.Errorf("%w: credential type", ErrVerify)
	}
	credID, uh, err := ParseAssertionIDs(cred)
	if err != nil {
		return nil, err
	}
	cdj, err := b64.DecodeString(cred.Response.ClientDataJSON)
	if err != nil {
		return nil, fmt.Errorf("%w: clientDataJSON encoding", ErrVerify)
	}
	if err := c.checkClientData(cdj, "webauthn.get", challenge); err != nil {
		return nil, err
	}
	rawAD, err := b64.DecodeString(cred.Response.AuthenticatorData)
	if err != nil {
		return nil, fmt.Errorf("%w: authenticatorData encoding", ErrVerify)
	}
	ad, err := parseAuthData(rawAD, false)
	if err != nil {
		return nil, err
	}
	if err := c.checkAuthData(ad); err != nil {
		return nil, err
	}
	sig, err := b64.DecodeString(cred.Response.Signature)
	if err != nil {
		return nil, fmt.Errorf("%w: signature encoding", ErrVerify)
	}
	pub, alg, err := parseCOSEKey(coseKey)
	if err != nil {
		return nil, err
	}
	cdHash := sha256.Sum256(cdj)
	signed := append(append([]byte(nil), rawAD...), cdHash[:]...)
	if err := verifySig(pub, alg, signed, sig); err != nil {
		return nil, err
	}
	if ad.signCount != 0 || storedCount != 0 {
		if ad.signCount <= storedCount {
			return nil, fmt.Errorf("%w: signature counter went backwards (possible cloned authenticator)", ErrVerify)
		}
	}
	return &Assertion{CredentialID: credID, UserHandle: uh, SignCount: ad.signCount}, nil
}

func parseCOSEKey(b []byte) (crypto.PublicKey, int, error) {
	v, n, err := decodeCBOR(b)
	if err != nil || n != len(b) {
		return nil, 0, fmt.Errorf("%w: COSE key", ErrVerify)
	}
	m, ok := v.(map[any]any)
	if !ok {
		return nil, 0, fmt.Errorf("%w: COSE key shape", ErrVerify)
	}
	kty, _ := m[int64(1)].(int64)
	alg, _ := m[int64(3)].(int64)
	switch {
	case kty == 2 && alg == AlgES256:
		crv, _ := m[int64(-1)].(int64)
		x, _ := m[int64(-2)].([]byte)
		y, _ := m[int64(-3)].([]byte)
		if crv != 1 || len(x) != 32 || len(y) != 32 {
			return nil, 0, fmt.Errorf("%w: bad P-256 key", ErrVerify)
		}
		pk := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		if !pk.Curve.IsOnCurve(pk.X, pk.Y) { //nolint:staticcheck // explicit on-curve check before use
			return nil, 0, fmt.Errorf("%w: point not on curve", ErrVerify)
		}
		return pk, AlgES256, nil
	case kty == 1 && alg == AlgEdDSA:
		crv, _ := m[int64(-1)].(int64)
		x, _ := m[int64(-2)].([]byte)
		if crv != 6 || len(x) != ed25519.PublicKeySize {
			return nil, 0, fmt.Errorf("%w: bad Ed25519 key", ErrVerify)
		}
		return ed25519.PublicKey(x), AlgEdDSA, nil
	case kty == 3 && alg == AlgRS256:
		nb, _ := m[int64(-1)].([]byte)
		eb, _ := m[int64(-2)].([]byte)
		if len(nb) < 256 || len(eb) == 0 || len(eb) > 4 {
			return nil, 0, fmt.Errorf("%w: bad RSA key", ErrVerify)
		}
		e := 0
		for _, c := range eb {
			e = e<<8 | int(c)
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(nb), E: e}, AlgRS256, nil
	}
	return nil, 0, fmt.Errorf("%w: unsupported key type %d / alg %d", ErrVerify, kty, alg)
}

func verifySig(pub crypto.PublicKey, alg int, signed, sig []byte) error {
	switch alg {
	case AlgES256:
		h := sha256.Sum256(signed)
		if ecdsa.VerifyASN1(pub.(*ecdsa.PublicKey), h[:], sig) {
			return nil
		}
	case AlgEdDSA:
		if ed25519.Verify(pub.(ed25519.PublicKey), signed, sig) {
			return nil
		}
	case AlgRS256:
		h := sha256.Sum256(signed)
		if rsa.VerifyPKCS1v15(pub.(*rsa.PublicKey), crypto.SHA256, h[:], sig) == nil {
			return nil
		}
	}
	return fmt.Errorf("%w: bad signature", ErrVerify)
}

// PubKeyCredParams lists the algorithms we accept, in preference order.
func PubKeyCredParams() []map[string]any {
	return []map[string]any{
		{"type": "public-key", "alg": AlgES256},
		{"type": "public-key", "alg": AlgEdDSA},
		{"type": "public-key", "alg": AlgRS256},
	}
}

// Encode is the browser's base64url (no padding).
func Encode(b []byte) string { return b64.EncodeToString(b) }
