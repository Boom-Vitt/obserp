// Package nativeauth implements native Go authentication directly over existing
// Supabase auth tables (auth.users, auth.sessions, auth.identities, auth.mfa_factors),
// supporting bcrypt/argon2id/scrypt passwords, RFC 6238 TOTP with replay blocking,
// WebAuthn passkeys, OIDC PKCE/nonce ID tokens, and continuity AAL1/AAL2 JWT minting.
package nativeauth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/scrypt"
)

var (
	// ErrUnsupportedHash rejects missing, plaintext, or unsupported password hashes.
	ErrUnsupportedHash = errors.New("nativeauth: unsupported password hash format")
	// ErrInvalidCredentials rejects empty, overlong, or mismatched passwords.
	ErrInvalidCredentials = errors.New("nativeauth: invalid credentials")
)

const (
	argonMemoryKiB = 64 * 1024
	argonTimeCost  = 3
	argonThreads   = 1
	argonKeyLen    = 32
	saltLenBytes   = 16
)

// HashPasswordArgon2id hashes plaintext with a random 16-byte salt using Argon2id.
func HashPasswordArgon2id(plain string) (string, error) {
	if plain == "" {
		return "", ErrInvalidCredentials
	}
	salt := make([]byte, saltLenBytes)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	sum := argon2.IDKey([]byte(plain), salt, argonTimeCost, argonMemoryKiB, argonThreads, argonKeyLen)
	return fmt.Sprintf(
		"$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemoryKiB,
		argonTimeCost,
		argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(sum),
	), nil
}

// VerifyPassword verifies plain against bcrypt ($2a/$2b/$2y), $argon2id$, or $scrypt$ hashes.
func VerifyPassword(plain, encodedHash string) (bool, error) {
	if plain == "" || encodedHash == "" {
		return false, ErrInvalidCredentials
	}
	switch {
	case strings.HasPrefix(encodedHash, "$2a$") || strings.HasPrefix(encodedHash, "$2b$") || strings.HasPrefix(encodedHash, "$2y$"):
		return verifyBcrypt(plain, encodedHash)
	case strings.HasPrefix(encodedHash, "$argon2id$"):
		return verifyArgon2id(plain, encodedHash)
	case strings.HasPrefix(encodedHash, "$scrypt$"):
		return verifyScrypt(plain, encodedHash)
	default:
		return false, ErrUnsupportedHash
	}
}

func verifyBcrypt(plain, encoded string) (bool, error) {
	if len(plain) > 72 {
		return false, ErrInvalidCredentials
	}
	normalized := encoded
	if strings.HasPrefix(normalized, "$2y$") {
		normalized = "$2a$" + normalized[4:]
	}
	err := bcrypt.CompareHashAndPassword([]byte(normalized), []byte(plain))
	if err == nil {
		return true, nil
	}
	if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		return false, nil
	}
	if errors.Is(err, bcrypt.ErrPasswordTooLong) {
		return false, ErrInvalidCredentials
	}
	return false, ErrUnsupportedHash
}

func verifyArgon2id(plain, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false, ErrUnsupportedHash
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false, ErrUnsupportedHash
	}
	params, err := parseParamPairs(parts[3])
	if err != nil {
		return false, ErrUnsupportedHash
	}
	mem := params["m"]
	iters := params["t"]
	threads := params["p"]
	if mem < 16*1024 || mem > 512*1024 || iters < 1 || iters > 32 || threads < 1 || threads > 16 {
		return false, ErrUnsupportedHash
	}
	salt, err := decodeFlexibleBase64(parts[4])
	if err != nil || len(salt) < 8 {
		return false, ErrUnsupportedHash
	}
	expected, err := decodeFlexibleBase64(parts[5])
	if err != nil || len(expected) < 16 {
		return false, ErrUnsupportedHash
	}
	derived := argon2.IDKey([]byte(plain), salt, uint32(iters), uint32(mem), uint8(threads), uint32(len(expected)))
	return subtle.ConstantTimeCompare(derived, expected) == 1, nil
}

func verifyScrypt(plain, encoded string) (bool, error) {
	parts := strings.Split(encoded, "$")
	if len(parts) != 5 || parts[1] != "scrypt" {
		return false, ErrUnsupportedHash
	}
	params, err := parseParamPairs(parts[2])
	if err != nil {
		return false, ErrUnsupportedHash
	}
	var costN int
	if nVal, ok := params["N"]; ok {
		costN = nVal
	} else if lnVal, ok := params["ln"]; ok && lnVal >= 14 && lnVal <= 20 {
		costN = 1 << uint(lnVal)
	}
	r := params["r"]
	p := params["p"]
	if costN < 16384 || costN > 1<<20 || (costN&(costN-1)) != 0 || r < 1 || r > 64 || p < 1 || p > 16 {
		return false, ErrUnsupportedHash
	}
	salt, err := decodeFlexibleBase64(parts[3])
	if err != nil || len(salt) < 8 {
		return false, ErrUnsupportedHash
	}
	expected, err := decodeFlexibleBase64(parts[4])
	if err != nil || len(expected) < 16 {
		return false, ErrUnsupportedHash
	}
	derived, err := scrypt.Key([]byte(plain), salt, costN, r, p, len(expected))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(derived, expected) == 1, nil
}

func parseParamPairs(raw string) (map[string]int, error) {
	out := make(map[string]int)
	for _, pair := range strings.Split(raw, ",") {
		k, v, ok := strings.Cut(pair, "=")
		if !ok || k == "" {
			return nil, ErrUnsupportedHash
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return nil, ErrUnsupportedHash
		}
		out[k] = n
	}
	return out, nil
}

func decodeFlexibleBase64(s string) ([]byte, error) {
	if s == "" {
		return nil, errors.New("empty base64")
	}
	if strings.ContainsRune(s, '=') {
		return base64.StdEncoding.DecodeString(s)
	}
	return base64.RawStdEncoding.DecodeString(s)
}
