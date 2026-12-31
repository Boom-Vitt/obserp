package bundle

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

// Mail transport and Apple push settings the operator puts in the launcher environment. ChildEnv
// passes them only to the bundled Next server: Auth, PostgREST and model processes build their own
// allowlisted environments, and no value is ever an argument, a log line or part of an error.
var (
	apnsIdentifier = regexp.MustCompile(`^[A-Z0-9]{10}$`)
	apnsTopic      = regexp.MustCompile(`^[a-zA-Z0-9.-]{1,200}$`)
)

func isDeliverySetting(key string) bool {
	switch key {
	case "RESEND_API_KEY", "EMAIL_FROM", "SIGN_IN_EMAIL_ENABLED", "MOBILE_PUSH_ENABLED",
		"APNS_KEY_ID", "APNS_TEAM_ID", "APNS_TOPIC", "APNS_ENVIRONMENT", "APNS_PRIVATE_KEY":
		return true
	}
	return false
}

// deliverySetting validates one setting. A blank value is left unset; an invalid one is an error
// that names the setting only.
func deliverySetting(key, value string) (string, bool, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", false, nil
	}
	ok := false
	switch key {
	case "RESEND_API_KEY":
		ok = len(value) <= 256 && printableToken(value)
	case "EMAIL_FROM":
		ok = len(value) <= 320 && !hasControl(value)
	case "SIGN_IN_EMAIL_ENABLED", "MOBILE_PUSH_ENABLED":
		ok = value == "0" || value == "1"
	case "APNS_KEY_ID", "APNS_TEAM_ID":
		ok = apnsIdentifier.MatchString(value)
	case "APNS_TOPIC":
		ok = apnsTopic.MatchString(value)
	case "APNS_ENVIRONMENT":
		ok = value == "sandbox" || value == "production"
	case "APNS_PRIVATE_KEY":
		ok = len(value) <= 8192 && !strings.ContainsRune(value, 0) &&
			strings.HasPrefix(value, "-----BEGIN PRIVATE KEY-----") && strings.HasSuffix(value, "-----END PRIVATE KEY-----")
	}
	if !ok {
		return "", false, errors.New(key + " is not a valid delivery setting")
	}
	return value, true, nil
}

func printableToken(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] <= ' ' || value[i] >= 0x7f {
			return false
		}
	}
	return true
}

func hasControl(value string) bool {
	return strings.ContainsFunc(value, func(r rune) bool { return r < ' ' || r == 0x7f })
}

var errUpdateFeed = errors.New("OBSERP_UPDATE_FEED_URL must be an HTTPS URL without credentials, query or fragment")

// UpdateFeedURL validates the optional public release feed and returns it with a trailing slash.
// "" means the default GitHub release endpoint.
func UpdateFeedURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if strings.ContainsAny(raw, "?#%\\ \t\r\n\x00") || strings.Contains(raw, "..") {
		return "", errUpdateFeed
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil || u.Opaque != "" || u.RawPath != "" {
		return "", errUpdateFeed
	}
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
	}
	return u.String(), nil
}
