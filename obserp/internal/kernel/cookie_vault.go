package kernel

import (
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

const (
	// DefaultCookieName is used on non-HTTPS loopback listeners where browsers reject __Host- cookies.
	DefaultCookieName = "obserp_session"
	// HostCookieName enforces the RFC 6265bis __Host- prefix on HTTPS/Tailnet listeners.
	HostCookieName = "__Host-obserp_session"

	vaultCookiePrefix   = "v1."
	vaultHKDFInfo       = "obserp-kernel-cookie-vault-v1"
	maxCookieValueBytes = 4096
)

var (
	// ErrNoSessionCookie indicates the request carries no session vault cookie.
	ErrNoSessionCookie = errors.New("kernel: session cookie absent")
	// ErrDuplicateSessionCookie indicates a smuggled duplicate session cookie was detected.
	ErrDuplicateSessionCookie = errors.New("kernel: duplicate session cookie refused")
	// ErrInvalidSessionCookie indicates the session cookie failed format, AEAD, or AAD verification.
	ErrInvalidSessionCookie = errors.New("kernel: invalid session cookie")
	// ErrExpiredSessionCookie indicates the decrypted session cookie has expired.
	ErrExpiredSessionCookie = errors.New("kernel: session cookie expired")
)

// SessionTokens stores encrypted server-side session credentials sealed inside
// the opaque HttpOnly cookie vault. Access/refresh tokens are never exposed to DOM JavaScript.
type SessionTokens struct {
	AccessToken  string    `json:"at"`
	RefreshToken string    `json:"rt,omitempty"`
	UserID       string    `json:"uid"`
	OrgID        string    `json:"oid,omitempty"`
	SessionID    string    `json:"sid,omitempty"`
	AAL          string    `json:"aal,omitempty"`
	IssuedAt     time.Time `json:"iat"`
	ExpiresAt    time.Time `json:"exp"`
	// RefreshExpiresAt bounds how long RefreshToken may renew an expired access token.
	RefreshExpiresAt time.Time `json:"rexp,omitempty"`
}

// refreshable reports whether tokens still carry a usable refresh token at now.
func (t SessionTokens) refreshable(now time.Time) bool {
	return t.RefreshToken != "" && now.Before(t.RefreshExpiresAt)
}

// CookieVaultOptions configures CookieVault naming, Secure attribute, key rotation, and clock.
type CookieVaultOptions struct {
	Secure             bool
	CookieName         string
	PreviousMasterKeys [][]byte
	Now                func() time.Time
	// AccessTokenLive optionally checks the embedded access token's own lifetime.
	AccessTokenLive func(SessionTokens, time.Time) bool
}

// CookieVault seals and opens SessionTokens in opaque HttpOnly; SameSite=Strict cookies
// using XChaCha20-Poly1305 keyed via HKDF-SHA256 with host/cookie AAD binding.
type CookieVault struct {
	cookieName      string
	secure          bool
	primary         cipher.AEAD
	allKeys         []cipher.AEAD
	now             func() time.Time
	accessTokenLive func(SessionTokens, time.Time) bool
}

// NewCookieVault initializes a CookieVault from a 32+ byte master secret and optional rotation keys.
func NewCookieVault(masterKey []byte, opts CookieVaultOptions) (*CookieVault, error) {
	primary, err := deriveVaultAEAD(masterKey)
	if err != nil {
		return nil, err
	}
	all := make([]cipher.AEAD, 0, 1+len(opts.PreviousMasterKeys))
	all = append(all, primary)
	for _, prev := range opts.PreviousMasterKeys {
		if len(prev) == 0 {
			continue
		}
		aead, err := deriveVaultAEAD(prev)
		if err != nil {
			return nil, fmt.Errorf("previous key: %w", err)
		}
		all = append(all, aead)
	}
	name := strings.TrimSpace(opts.CookieName)
	if name == "" {
		if opts.Secure {
			name = HostCookieName
		} else {
			name = DefaultCookieName
		}
	}
	if strings.HasPrefix(name, "__Host-") && !opts.Secure {
		return nil, errors.New("kernel: __Host- cookie prefix requires Secure mode")
	}
	if (&http.Cookie{Name: name, Value: "v"}).Valid() != nil {
		return nil, errors.New("kernel: invalid cookie name")
	}
	clock := opts.Now
	if clock == nil {
		clock = time.Now
	}
	return &CookieVault{
		cookieName:      name,
		secure:          opts.Secure,
		primary:         primary,
		allKeys:         all,
		now:             clock,
		accessTokenLive: opts.AccessTokenLive,
	}, nil
}

func deriveVaultAEAD(masterKey []byte) (cipher.AEAD, error) {
	if len(masterKey) < 32 {
		return nil, errors.New("kernel: cookie vault master key must be at least 32 bytes")
	}
	derived, err := hkdf.Key(sha256.New, masterKey, nil, vaultHKDFInfo, chacha20poly1305.KeySize)
	if err != nil {
		return nil, err
	}
	defer clear(derived)
	return chacha20poly1305.NewX(derived)
}

// Name returns the vault's configured cookie name.
func (v *CookieVault) Name() string {
	return v.cookieName
}

func (v *CookieVault) aad(binding string) []byte {
	return []byte("obserp-vault-v1|" + v.cookieName + "|" + strings.ToLower(strings.TrimSpace(binding)))
}

// Seal encrypts tokens into an opaque cookie value bound via AEAD AAD to binding (the host).
func (v *CookieVault) Seal(tokens SessionTokens, binding string) (string, error) {
	if v == nil || v.primary == nil {
		return "", ErrInvalidSessionCookie
	}
	binding = strings.TrimSpace(binding)
	if tokens.AccessToken == "" || binding == "" {
		return "", ErrInvalidSessionCookie
	}
	now := v.now()
	if !now.Before(tokens.ExpiresAt) {
		return "", ErrExpiredSessionCookie
	}
	plaintext, err := json.Marshal(tokens)
	if err != nil {
		return "", err
	}
	defer clear(plaintext)
	nonce := make([]byte, chacha20poly1305.NonceSizeX)
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := make([]byte, chacha20poly1305.NonceSizeX, chacha20poly1305.NonceSizeX+len(plaintext)+v.primary.Overhead())
	copy(sealed, nonce)
	sealed = v.primary.Seal(sealed, nonce, plaintext, v.aad(binding))
	value := vaultCookiePrefix + base64.RawURLEncoding.EncodeToString(sealed)
	if len(value) > maxCookieValueBytes {
		return "", errors.New("kernel: sealed session cookie exceeds size budget")
	}
	return value, nil
}

// Open verifies, decrypts, and validates expiration of a sealed cookie value bound to binding.
// When the access token expired but the sealed refresh token is still within RefreshExpiresAt,
// Open returns the tokens together with ErrExpiredSessionCookie so the caller can refresh them.
func (v *CookieVault) Open(cookieValue, binding string, now time.Time) (SessionTokens, error) {
	if v == nil || len(v.allKeys) == 0 {
		return SessionTokens{}, ErrInvalidSessionCookie
	}
	binding = strings.TrimSpace(binding)
	if binding == "" || len(cookieValue) == 0 || len(cookieValue) > maxCookieValueBytes {
		return SessionTokens{}, ErrInvalidSessionCookie
	}
	encoded, ok := strings.CutPrefix(cookieValue, vaultCookiePrefix)
	if !ok || encoded == "" {
		return SessionTokens{}, ErrInvalidSessionCookie
	}
	raw, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return SessionTokens{}, ErrInvalidSessionCookie
	}
	minLen := chacha20poly1305.NonceSizeX + v.primary.Overhead()
	if len(raw) < minLen {
		return SessionTokens{}, ErrInvalidSessionCookie
	}
	nonce := raw[:chacha20poly1305.NonceSizeX]
	ciphertext := raw[chacha20poly1305.NonceSizeX:]
	aad := v.aad(binding)

	var plaintext []byte
	decrypted := false
	for _, aead := range v.allKeys {
		pt, err := aead.Open(nil, nonce, ciphertext, aad)
		if err == nil {
			plaintext = pt
			decrypted = true
			break
		}
	}
	if !decrypted {
		return SessionTokens{}, ErrInvalidSessionCookie
	}
	defer clear(plaintext)

	var tokens SessionTokens
	if json.Unmarshal(plaintext, &tokens) != nil || tokens.AccessToken == "" {
		return SessionTokens{}, ErrInvalidSessionCookie
	}
	if now.IsZero() {
		now = v.now()
	}
	if !now.Before(tokens.ExpiresAt) || (v.accessTokenLive != nil && !v.accessTokenLive(tokens, now)) {
		if tokens.refreshable(now) {
			return tokens, ErrExpiredSessionCookie
		}
		return SessionTokens{}, ErrExpiredSessionCookie
	}
	return tokens, nil
}

// WriteCookie seals tokens and writes an HttpOnly; SameSite=Strict Set-Cookie header.
// The browser keeps the cookie until the refresh token expires, so an expired access
// token still reaches the kernel and can be refreshed.
func (v *CookieVault) WriteCookie(w http.ResponseWriter, tokens SessionTokens, binding string) error {
	now := v.now()
	value, err := v.Seal(tokens, binding)
	if err != nil {
		return err
	}
	cookieExp := tokens.ExpiresAt
	if tokens.refreshable(now) && tokens.RefreshExpiresAt.After(cookieExp) {
		cookieExp = tokens.RefreshExpiresAt
	}
	remaining := cookieExp.Sub(now)
	maxAge := max(int(remaining.Seconds()), 1)
	http.SetCookie(w, &http.Cookie{
		Name:     v.cookieName,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		Secure:   v.secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   maxAge,
		Expires:  cookieExp.UTC(),
	})
	return nil
}

// ClearCookie expires the vault cookie with matching security attributes.
func (v *CookieVault) ClearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     v.cookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   v.secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   -1,
		Expires:  time.Unix(0, 0).UTC(),
	})
}

// ReadFromRequest strictly parses all raw Cookie headers, failing closed with
// ErrDuplicateSessionCookie if the vault cookie name appears more than once
// across one or multiple Cookie header lines.
func (v *CookieVault) ReadFromRequest(r *http.Request, binding string, now time.Time) (SessionTokens, error) {
	if v == nil || r == nil {
		return SessionTokens{}, ErrInvalidSessionCookie
	}
	cookieLines := r.Header.Values("Cookie")
	if len(cookieLines) == 0 {
		return SessionTokens{}, ErrNoSessionCookie
	}
	var value string
	matches := 0
	for _, line := range cookieLines {
		if hasControlBytes(line) {
			return SessionTokens{}, ErrInvalidSessionCookie
		}
		for part := range strings.SplitSeq(line, ";") {
			part = strings.Trim(part, " \t")
			if part == "" {
				continue
			}
			name, val, ok := strings.Cut(part, "=")
			if !ok {
				continue
			}
			name = strings.Trim(name, " \t")
			if strings.EqualFold(name, v.cookieName) {
				matches++
				if matches > 1 {
					return SessionTokens{}, ErrDuplicateSessionCookie
				}
				val = strings.Trim(val, " \t")
				if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
					val = val[1 : len(val)-1]
				}
				value = val
			}
		}
	}
	if matches == 0 {
		return SessionTokens{}, ErrNoSessionCookie
	}
	return v.Open(value, binding, now)
}

func hasControlBytes(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if (b < 0x20 && b != '\t') || b == 0x7f {
			return true
		}
	}
	return false
}
