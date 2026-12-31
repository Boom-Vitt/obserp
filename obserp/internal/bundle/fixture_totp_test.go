package bundle

import (
	"encoding/base64"
	"testing"
	"time"
)

func TestFixtureTotpCodeMatchesAuthenticator(t *testing.T) {
	at := time.UnixMilli(1_700_000_010_000)
	code, err := totpCode("JBSWY3DPEHPK3PXP", at)
	if err != nil {
		t.Fatal(err)
	}
	if code != "367665" {
		t.Fatalf("totp code = %s", code)
	}
	same, err := totpCode("jbswy3dpehpk3pxp", at.Add(29*time.Second))
	if err != nil || same != code {
		t.Fatalf("code changed inside the 30s window: %s %v", same, err)
	}
	next, err := totpCode("JBSWY3DPEHPK3PXP", at.Add(30*time.Second))
	if err != nil || next == code || next != "870960" {
		t.Fatalf("next window code = %s %v", next, err)
	}
	if _, err := totpCode("!!!!", time.Unix(0, 0)); err == nil {
		t.Fatal("invalid secret was accepted")
	}
}

func TestTotpWindowDelayLeavesAUsableWindow(t *testing.T) {
	base := time.Unix(1_700_000_010, 0).UTC()
	if got := totpWindowDelay(base); got != 0 {
		t.Fatalf("middle of window delayed %s", got)
	}
	late := base.Truncate(30 * time.Second).Add(27 * time.Second)
	if got := totpWindowDelay(late); got != 4*time.Second {
		t.Fatalf("late window delay = %s", got)
	}
}

func TestJWTStringClaimReadsAssurance(t *testing.T) {
	// Built from JSON in the test so the source has no encoded token.
	part := func(raw string) string { return base64.RawURLEncoding.EncodeToString([]byte(raw)) }
	token := part(`{"alg":"none"}`) + "." + part(`{"aal":"aal2","sub":"user"}`) + "." + part(`{}`)
	if got, ok := jwtStringClaim(token, "aal"); !ok || got != "aal2" {
		t.Fatalf("aal claim = %q %v", got, ok)
	}
	if _, ok := jwtStringClaim("not-a-jwt", "aal"); ok {
		t.Fatal("malformed token produced a claim")
	}
}
