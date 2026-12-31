package nativeauth

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	// ErrPKCEDowngrade rejects non-S256 PKCE code challenge methods.
	ErrPKCEDowngrade = errors.New("nativeauth: PKCE requires S256")
	// ErrInvalidPKCE rejects invalid verifiers or challenge mismatches.
	ErrInvalidPKCE = errors.New("nativeauth: invalid PKCE verifier")
	// ErrStateNotFoundOrReplayed rejects missing or reused OIDC state tokens.
	ErrStateNotFoundOrReplayed = errors.New("nativeauth: OIDC state missing or replayed")
	// ErrStateExpired rejects expired OIDC login states.
	ErrStateExpired = errors.New("nativeauth: OIDC state expired")
	// ErrInvalidIDToken rejects invalid signature, issuer, audience, expiry, nonce, or unverified email.
	ErrInvalidIDToken = errors.New("nativeauth: invalid OIDC ID token")
)

// PKCEPair holds a CSPRNG code_verifier and its RFC 7636 S256 code_challenge.
type PKCEPair struct {
	Verifier  string
	Challenge string
	Method    string
}

// GeneratePKCE mints an S256 PKCE verifier/challenge pair.
func GeneratePKCE() (PKCEPair, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return PKCEPair{}, err
	}
	verifier := base64.RawURLEncoding.EncodeToString(raw[:])
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])
	return PKCEPair{
		Verifier:  verifier,
		Challenge: challenge,
		Method:    "S256",
	}, nil
}

// VerifyPKCE strictly requires method == "S256" and verifies SHA-256(verifier) == challenge.
func VerifyPKCE(verifier, challenge, method string) error {
	if method != "S256" {
		return ErrPKCEDowngrade
	}
	if len(verifier) < 43 || len(verifier) > 128 || challenge == "" {
		return ErrInvalidPKCE
	}
	for i := 0; i < len(verifier); i++ {
		c := verifier[i]
		isValid := (c >= 'A' && c <= 'Z') ||
			(c >= 'a' && c <= 'z') ||
			(c >= '0' && c <= '9') ||
			c == '-' || c == '.' || c == '_' || c == '~'
		if !isValid {
			return ErrInvalidPKCE
		}
	}
	sum := sha256.Sum256([]byte(verifier))
	computed := base64.RawURLEncoding.EncodeToString(sum[:])
	if subtle.ConstantTimeCompare([]byte(computed), []byte(challenge)) != 1 {
		return ErrInvalidPKCE
	}
	return nil
}

// OIDCState captures single-use authorization request state bound to nonce + PKCE + OrgID.
type OIDCState struct {
	State         string
	Nonce         string
	PKCEChallenge string
	OrgID         string
	ExpiresAt     time.Time
}

// OIDCStateStore manages single-use OIDC authorization state lifetimes.
type OIDCStateStore struct {
	mu      sync.Mutex
	entries map[string]OIDCState
}

// NewOIDCStateStore constructs an empty single-use OIDC state tracker.
func NewOIDCStateStore() *OIDCStateStore {
	return &OIDCStateStore{entries: make(map[string]OIDCState)}
}

// Issue creates and stores a fresh cryptographic state and nonce paired with pkceChallenge.
func (s *OIDCStateStore) Issue(orgID, pkceChallenge string, ttl time.Duration, now time.Time) (OIDCState, error) {
	if pkceChallenge == "" || ttl <= 0 {
		return OIDCState{}, ErrInvalidPKCE
	}
	stateTok, err := randomURLToken(24)
	if err != nil {
		return OIDCState{}, err
	}
	nonceTok, err := randomURLToken(24)
	if err != nil {
		return OIDCState{}, err
	}
	entry := OIDCState{
		State:         stateTok,
		Nonce:         nonceTok,
		PKCEChallenge: pkceChallenge,
		OrgID:         orgID,
		ExpiresAt:     now.Add(ttl),
	}
	s.mu.Lock()
	s.entries[entry.State] = entry
	s.mu.Unlock()
	return entry, nil
}

// Consume atomically removes state, checks expiry, and validates pkceVerifier under S256.
func (s *OIDCStateStore) Consume(state, pkceVerifier string, now time.Time) (OIDCState, error) {
	s.mu.Lock()
	entry, ok := s.entries[state]
	if ok {
		delete(s.entries, state)
	}
	s.mu.Unlock()
	if !ok {
		return OIDCState{}, ErrStateNotFoundOrReplayed
	}
	if !now.Before(entry.ExpiresAt) {
		return OIDCState{}, ErrStateExpired
	}
	if err := VerifyPKCE(pkceVerifier, entry.PKCEChallenge, "S256"); err != nil {
		return OIDCState{}, err
	}
	return entry, nil
}

// OIDCVerifyConfig constrains ID token signature keys, issuer, audience, nonce, and verified email matching.
type OIDCVerifyConfig struct {
	Issuer        string
	Audience      string
	ExpectedNonce string
	ExpectedEmail string
	HMACKey       []byte
	ECDSAKeys     map[string]*ecdsa.PublicKey
	EdDSAKeys     map[string]ed25519.PublicKey
}

// OIDCClaims represents verified ID token identity claims.
type OIDCClaims struct {
	Subject       string
	Issuer        string
	Audience      string
	Email         string
	EmailVerified bool
	Nonce         string
	IssuedAt      int64
	NotBefore     int64
	ExpiresAt     int64
}

type rawOIDCClaims struct {
	Subject       string   `json:"sub"`
	Issuer        string   `json:"iss"`
	AudienceRaw   any      `json:"aud"`
	Email         string   `json:"email"`
	EmailVerified *bool    `json:"email_verified"`
	Nonce         string   `json:"nonce"`
	IssuedAt      int64    `json:"iat"`
	NotBefore     int64    `json:"nbf"`
	ExpiresAt     int64    `json:"exp"`
	AudList       []string `json:"-"`
}

// VerifyIDToken cryptographically validates an OIDC ID token (HS256, ES256, or EdDSA)
// and enforces iss, aud, exp, nbf, nonce, email_verified=true, and ExpectedEmail parity.
func VerifyIDToken(token string, cfg OIDCVerifyConfig, now time.Time) (OIDCClaims, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return OIDCClaims{}, ErrInvalidIDToken
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return OIDCClaims{}, ErrInvalidIDToken
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return OIDCClaims{}, ErrInvalidIDToken
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sigBytes) == 0 {
		return OIDCClaims{}, ErrInvalidIDToken
	}

	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(headerBytes, &hdr); err != nil {
		return OIDCClaims{}, ErrInvalidIDToken
	}
	signingInput := []byte(parts[0] + "." + parts[1])

	switch hdr.Alg {
	case "HS256":
		if len(cfg.HMACKey) < 32 {
			return OIDCClaims{}, ErrInvalidIDToken
		}
		mac := hmac.New(sha256.New, cfg.HMACKey)
		_, _ = mac.Write(signingInput)
		if !hmac.Equal(sigBytes, mac.Sum(nil)) {
			return OIDCClaims{}, ErrInvalidIDToken
		}
	case "ES256":
		pub := cfg.ECDSAKeys[hdr.Kid]
		if pub == nil || pub.Curve != elliptic.P256() || len(sigBytes) != 64 {
			return OIDCClaims{}, ErrInvalidIDToken
		}
		digest := sha256.Sum256(signingInput)
		r := new(big.Int).SetBytes(sigBytes[:32])
		s := new(big.Int).SetBytes(sigBytes[32:])
		if !ecdsa.Verify(pub, digest[:], r, s) {
			return OIDCClaims{}, ErrInvalidIDToken
		}
	case "EdDSA":
		pub := cfg.EdDSAKeys[hdr.Kid]
		if len(pub) != ed25519.PublicKeySize || !ed25519.Verify(pub, signingInput, sigBytes) {
			return OIDCClaims{}, ErrInvalidIDToken
		}
	default:
		return OIDCClaims{}, ErrInvalidIDToken
	}

	var raw rawOIDCClaims
	if err := json.Unmarshal(payloadBytes, &raw); err != nil {
		return OIDCClaims{}, ErrInvalidIDToken
	}
	if raw.Subject == "" || raw.Issuer != cfg.Issuer || cfg.Issuer == "" {
		return OIDCClaims{}, ErrInvalidIDToken
	}
	if !audienceMatches(raw.AudienceRaw, cfg.Audience) {
		return OIDCClaims{}, ErrInvalidIDToken
	}
	unixNow := now.UTC().Unix()
	if raw.ExpiresAt <= unixNow || (raw.NotBefore != 0 && unixNow < raw.NotBefore) {
		return OIDCClaims{}, ErrInvalidIDToken
	}
	if cfg.ExpectedNonce == "" || subtle.ConstantTimeCompare([]byte(raw.Nonce), []byte(cfg.ExpectedNonce)) != 1 {
		return OIDCClaims{}, ErrInvalidIDToken
	}
	if raw.EmailVerified == nil || !*raw.EmailVerified {
		return OIDCClaims{}, ErrInvalidIDToken
	}
	email := strings.ToLower(strings.TrimSpace(raw.Email))
	if email == "" {
		return OIDCClaims{}, ErrInvalidIDToken
	}
	if cfg.ExpectedEmail != "" && email != strings.ToLower(strings.TrimSpace(cfg.ExpectedEmail)) {
		return OIDCClaims{}, ErrInvalidIDToken
	}

	return OIDCClaims{
		Subject:       raw.Subject,
		Issuer:        raw.Issuer,
		Audience:      cfg.Audience,
		Email:         email,
		EmailVerified: true,
		Nonce:         raw.Nonce,
		IssuedAt:      raw.IssuedAt,
		NotBefore:     raw.NotBefore,
		ExpiresAt:     raw.ExpiresAt,
	}, nil
}

func audienceMatches(raw any, want string) bool {
	if want == "" || raw == nil {
		return false
	}
	switch v := raw.(type) {
	case string:
		return v == want
	case []any:
		strs := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if !ok {
				return false
			}
			strs = append(strs, s)
		}
		return slices.Contains(strs, want)
	default:
		return false
	}
}

func randomURLToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
