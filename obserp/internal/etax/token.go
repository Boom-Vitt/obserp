package etax

import "errors"

// Token signs a SHA-512 digest using RSA PKCS#1 v1.5. Only return the two
// retryable errors below when the device definitely did not sign.
type Token interface {
	SignSHA512(digest []byte) ([]byte, error)
}

var (
	ErrTokenUnavailable = errors.New("etax: device unavailable")
	ErrPINRequired      = errors.New("etax: device authorization required")
)
