package kernel

import (
	"net/http"
	"testing"
)

// The knowledge assistant records spoken questions in the app's own page; nothing else may
// use the microphone, and camera/location/payment/USB stay off.
func TestPermissionsPolicyAllowsOnlyFirstPartyMicrophone(t *testing.T) {
	h := http.Header{}
	ApplySecurityHeaders(h, "n", CSPOptions{})
	want := "camera=(), microphone=(self), geolocation=(), payment=(), usb=()"
	if got := h.Get("Permissions-Policy"); got != want {
		t.Fatalf("Permissions-Policy = %q, want %q", got, want)
	}
	if got := h.Get("X-Frame-Options"); got != "DENY" {
		t.Fatalf("X-Frame-Options = %q; framing must stay blocked so no other origin inherits the microphone", got)
	}
}
