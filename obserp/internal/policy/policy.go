// Package policy is the local-only gate for obserp.
// A runtime endpoint is allowed only when it is unset or on the loopback
// interface. Cloud model hosts and hosted Supabase are refused.
package policy

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// ErrNotLocal is returned when a URL would leave the machine.
var ErrNotLocal = errors.New("refusing non-local endpoint")

// AllowEndpoint accepts an empty value or an http(s) URL whose host is
// localhost, 127.0.0.1, or ::1. The raw value is never included in the error.
func AllowEndpoint(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ErrNotLocal
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ErrNotLocal
	}
	if !isLoopback(u.Hostname()) {
		return ErrNotLocal
	}
	return nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// CheckEnv refuses cloud model credentials and any non-loopback service URL.
// Errors name the variable only. Values are never copied into the error.
// The operator's mail transport key (RESEND_API_KEY) is a delivery setting the
// owner approved for desktop installs; bundle.ChildEnv validates it and passes
// it only to the bundled ERP server.
func CheckEnv(getenv func(string) string) error {
	for _, name := range []string{
		"OPENROUTER_API_KEY",
		"OPENAI_API_KEY",
		"ANTHROPIC_API_KEY",
	} {
		if strings.TrimSpace(getenv(name)) != "" {
			return fmt.Errorf("%s is set; cloud calls are refused", name)
		}
	}
	for _, name := range []string{
		"NEXT_PUBLIC_SUPABASE_URL",
		"N8N_OUTBOUND_URL",
		"OBSERP_ERP_URL",
		"AI_BASE_URL",
	} {
		if err := AllowEndpoint(getenv(name)); err != nil {
			return fmt.Errorf("%s: %w", name, ErrNotLocal)
		}
	}
	if err := AllowEndpoint(getenv("OBSERP_UPDATE_URL")); err != nil {
		return fmt.Errorf("OBSERP_UPDATE_URL: %w", ErrNotLocal)
	}
	return nil
}
