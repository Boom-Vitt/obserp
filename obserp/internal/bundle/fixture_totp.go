package bundle

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// totpCode is the six-digit SHA-1 authenticator code for a base32 secret.
func totpCode(secretBase32 string, at time.Time) (string, error) {
	cleaned := strings.ToUpper(strings.TrimRight(strings.TrimSpace(secretBase32), "="))
	var kept strings.Builder
	for _, char := range cleaned {
		if strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZ234567", char) {
			kept.WriteRune(char)
		}
	}
	key, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(kept.String())
	if err != nil || len(key) == 0 {
		if err == nil {
			err = errors.New("empty authenticator secret")
		}
		return "", err
	}
	var message [8]byte
	binary.BigEndian.PutUint64(message[:], uint64(at.UnixMilli()/30_000))
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(message[:])
	digest := mac.Sum(nil)
	offset := digest[len(digest)-1] & 0xf
	code := (binary.BigEndian.Uint32(digest[offset:offset+4]) & 0x7fffffff) % 1_000_000
	return fmt.Sprintf("%06d", code), nil
}

// totpWindowDelay waits out the last few seconds of a 30s window so the code
// is still current when Auth receives it.
func totpWindowDelay(now time.Time) time.Duration {
	const period = 30 * time.Second
	into := now.Sub(now.Truncate(period))
	if remaining := period - into; remaining < 5*time.Second {
		return remaining + time.Second
	}
	return 0
}

func jwtStringClaim(token, claim string) (string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return "", false
	}
	value, ok := payload[claim].(string)
	return value, ok && value != ""
}
