package kernel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSessionExpiryResponse(t *testing.T) {
	now := time.Unix(10000, 0)
	for _, tc := range []struct {
		name, method    string
		access, refresh time.Duration
		want            int
	}{
		{"live denial", http.MethodGet, time.Minute, time.Hour, 401},
		{"absolute expiry", http.MethodGet, -time.Hour, -time.Minute, 401},
		{"read crosses expiry", http.MethodGet, -time.Minute, time.Hour, 307},
		{"write crosses expiry", http.MethodPost, -time.Minute, time.Hour, 503},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(tc.method, "/api/v2/finance/overview?limit=1", nil)
			w := sessionExpiryWriter{ResponseWriter: rec, request: req, now: func() time.Time { return now }, session: SessionTokens{ExpiresAt: now.Add(tc.access), RefreshExpiresAt: now.Add(tc.refresh), RefreshToken: "fixture"}, admissionCookies: []string{"admission=1"}}
			w.Header().Add("Set-Cookie", "denial=1")
			http.Error(&w, "original denial", http.StatusUnauthorized)
			if rec.Code != tc.want {
				t.Fatalf("got %d, want %d", rec.Code, tc.want)
			}
			replaced := tc.want != 401
			if strings.Contains(rec.Body.String(), "original denial") == replaced {
				t.Fatalf("incorrect denial body")
			}
			if (rec.Header().Get("Set-Cookie") == "admission=1") != replaced {
				t.Fatal("incorrect cookie")
			}
			if (rec.Header().Get("Location") == req.URL.RequestURI()) != (tc.want == 307) {
				t.Fatal("incorrect redirect")
			}
		})
	}
}
