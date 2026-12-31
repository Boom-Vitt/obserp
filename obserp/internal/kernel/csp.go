package kernel

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"strings"
)

type cspNonceKey struct{}

// CSPOptions controls scheme upgrades and explicit WebSocket connect-src allowlisting.
type CSPOptions struct {
	HTTPS       bool
	ConnectHost string
}

// CSPNonce retrieves the cryptographic nonce assigned to ctx, or empty if unset.
func CSPNonce(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	nonce, _ := ctx.Value(cspNonceKey{}).(string)
	return nonce
}

// WithCSPNonce attaches nonce to ctx for downstream handlers and templates.
func WithCSPNonce(ctx context.Context, nonce string) context.Context {
	return context.WithValue(ctx, cspNonceKey{}, nonce)
}

// NewNonce generates a 128-bit cryptographic CSP nonce suitable for script-src/style-src.
func NewNonce() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawStdEncoding.EncodeToString(raw[:]), nil
}

// BuildCSP returns a strict Content-Security-Policy header value with no
// 'unsafe-eval', no script 'unsafe-inline', and no wildcard connect-src.
func BuildCSP(nonce string, opts CSPOptions) string {
	cleanNonce := sanitizeDirectiveToken(nonce)
	connectSrc := "'self'"
	if host := sanitizeDirectiveToken(opts.ConnectHost); host != "" && !strings.Contains(host, "*") {
		if opts.HTTPS {
			connectSrc += " wss://" + host
		} else {
			connectSrc += " ws://" + host + " wss://" + host
		}
	}
	directives := []string{
		"default-src 'self'",
		"base-uri 'none'",
		"object-src 'none'",
		"frame-ancestors 'none'",
		"form-action 'self'",
		"script-src 'self' 'nonce-" + cleanNonce + "'",
		"style-src 'self' 'nonce-" + cleanNonce + "'",
		"img-src 'self' data: blob:",
		"font-src 'self' data:",
		"connect-src " + connectSrc,
	}
	if opts.HTTPS {
		directives = append(directives, "upgrade-insecure-requests")
	}
	return strings.Join(directives, "; ")
}

// ApplySecurityHeaders applies obserpd's strict CSP and clickjacking/MIME/isolation headers.
func ApplySecurityHeaders(h http.Header, nonce string, opts CSPOptions) {
	h.Set("Content-Security-Policy", BuildCSP(nonce, opts))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	// Microphone is first-party only, for spoken questions to the local whisper endpoint.
	h.Set("Permissions-Policy", "camera=(), microphone=(self), geolocation=(), payment=(), usb=()")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	if opts.HTTPS {
		h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
	}
}

func sanitizeDirectiveToken(s string) string {
	s = strings.TrimSpace(s)
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b <= 0x20 || b == 0x7f || b == ';' || b == ',' || b == '\'' || b == '"' {
			return ""
		}
	}
	return s
}
