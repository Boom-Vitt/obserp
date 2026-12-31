package nativeauth

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strings"

	"github.com/fxamacker/cbor/v2"
)

var (
	// ErrInvalidAssertion rejects malformed clientDataJSON, authenticatorData, RP-ID, origin, or signature.
	ErrInvalidAssertion = errors.New("nativeauth: invalid WebAuthn assertion")
	// ErrSignCountRollback rejects cloned/rolled-back authenticator signCount values.
	ErrSignCountRollback = errors.New("nativeauth: WebAuthn signCount rollback detected")
)

// WebAuthnAssertion contains raw authenticator response components from navigator.credentials.get.
type WebAuthnAssertion struct {
	ClientDataJSON    []byte
	AuthenticatorData []byte
	Signature         []byte
}

// WebAuthnExpected holds trusted RP parameters and stored COSE public key for verification.
type WebAuthnExpected struct {
	RPID                    string
	AllowedOrigins          []string
	Challenge               string
	COSEPublicKey           []byte
	PreviousSignCount       uint32
	RequireUserVerification bool
}

type clientDataPayload struct {
	Type        string `json:"type"`
	Challenge   string `json:"challenge"`
	Origin      string `json:"origin"`
	CrossOrigin *bool  `json:"crossOrigin,omitempty"`
}

// VerifyPasskeyAssertion enforces clientDataJSON origin/challenge checks, authenticatorData
// RP-ID hash + UP/UV flags + monotonic signCount, COSE ES256/EdDSA key decoding, and signature verification.
func VerifyPasskeyAssertion(req WebAuthnAssertion, expected WebAuthnExpected) (uint32, error) {
	if strings.TrimSpace(expected.RPID) == "" || len(expected.AllowedOrigins) == 0 || expected.Challenge == "" {
		return 0, ErrInvalidAssertion
	}
	if len(req.ClientDataJSON) == 0 || len(req.AuthenticatorData) < 37 || len(req.Signature) == 0 {
		return 0, ErrInvalidAssertion
	}

	var cd clientDataPayload
	if err := json.Unmarshal(req.ClientDataJSON, &cd); err != nil {
		return 0, ErrInvalidAssertion
	}
	if cd.Type != "webauthn.get" {
		return 0, ErrInvalidAssertion
	}
	if cd.CrossOrigin != nil && *cd.CrossOrigin {
		return 0, ErrInvalidAssertion
	}
	if subtle.ConstantTimeCompare([]byte(cd.Challenge), []byte(expected.Challenge)) != 1 {
		return 0, ErrInvalidAssertion
	}
	if !slices.Contains(expected.AllowedOrigins, cd.Origin) {
		return 0, ErrInvalidAssertion
	}

	wantRPIDHash := sha256.Sum256([]byte(expected.RPID))
	if subtle.ConstantTimeCompare(req.AuthenticatorData[:32], wantRPIDHash[:]) != 1 {
		return 0, ErrInvalidAssertion
	}
	flags := req.AuthenticatorData[32]
	if flags&0x01 == 0 {
		return 0, ErrInvalidAssertion
	}
	if expected.RequireUserVerification && flags&0x04 == 0 {
		return 0, ErrInvalidAssertion
	}

	signCount := binary.BigEndian.Uint32(req.AuthenticatorData[33:37])
	if (expected.PreviousSignCount > 0 || signCount > 0) && signCount <= expected.PreviousSignCount {
		return 0, ErrSignCountRollback
	}

	clientHash := sha256.Sum256(req.ClientDataJSON)
	signedPayload := make([]byte, len(req.AuthenticatorData)+len(clientHash))
	copy(signedPayload, req.AuthenticatorData)
	copy(signedPayload[len(req.AuthenticatorData):], clientHash[:])

	if err := verifyCOSESignature(expected.COSEPublicKey, signedPayload, req.Signature); err != nil {
		return 0, err
	}
	return signCount, nil
}

func verifyCOSESignature(coseBytes, signedPayload, signature []byte) error {
	var rawMap map[int64]any
	if err := cbor.Unmarshal(coseBytes, &rawMap); err != nil {
		return ErrInvalidAssertion
	}
	kty, ok1 := coseInt(rawMap[1])
	alg, ok3 := coseInt(rawMap[3])
	crv, okCrv := coseInt(rawMap[-1])
	if !ok1 || !ok3 || !okCrv {
		return ErrInvalidAssertion
	}

	switch {
	case kty == 2 && alg == -7 && crv == 1:
		xBytes, okX := rawMap[-2].([]byte)
		yBytes, okY := rawMap[-3].([]byte)
		if !okX || !okY || len(xBytes) != 32 || len(yBytes) != 32 {
			return ErrInvalidAssertion
		}
		uncompressed := make([]byte, 65)
		uncompressed[0] = 0x04
		copy(uncompressed[1:33], xBytes)
		copy(uncompressed[33:65], yBytes)
		if _, err := ecdh.P256().NewPublicKey(uncompressed); err != nil {
			return ErrInvalidAssertion
		}
		pub := &ecdsa.PublicKey{
			Curve: elliptic.P256(),
			X:     new(big.Int).SetBytes(xBytes),
			Y:     new(big.Int).SetBytes(yBytes),
		}
		digest := sha256.Sum256(signedPayload)
		if !ecdsa.VerifyASN1(pub, digest[:], signature) {
			return ErrInvalidAssertion
		}
		return nil

	case kty == 1 && alg == -8 && crv == 6:
		xBytes, okX := rawMap[-2].([]byte)
		if !okX || len(xBytes) != ed25519.PublicKeySize {
			return ErrInvalidAssertion
		}
		if !ed25519.Verify(ed25519.PublicKey(xBytes), signedPayload, signature) {
			return ErrInvalidAssertion
		}
		return nil

	default:
		return ErrInvalidAssertion
	}
}

func coseInt(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case uint64:
		if n > 1<<62 {
			return 0, false
		}
		return int64(n), true
	default:
		return 0, false
	}
}
