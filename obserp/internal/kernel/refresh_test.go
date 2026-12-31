package kernel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// TestRefreshHookTransientErrorKeepsCookie checks the kernel side of transparent refresh:
// a transient failure (e.g. database down) must not log the user out, a denial clears the
// cookie, and a WebSocket upgrade never consumes the refresh token.
func TestRefreshHookTransientErrorKeepsCookie(t *testing.T) {
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	vault, err := NewCookieVault(testMasterKey(3), CookieVaultOptions{Now: clock})
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := vault.Seal(SessionTokens{
		AccessToken:      "at",
		RefreshToken:     "rt",
		UserID:           "u",
		SessionID:        "s",
		IssuedAt:         now,
		ExpiresAt:        now.Add(15 * time.Minute),
		RefreshExpiresAt: now.Add(24 * time.Hour),
	}, "127.0.0.1:3100")
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(16 * time.Minute)

	var refreshErr error
	calls := 0
	var seen bool
	srv, err := NewServer(Config{
		AllowedHosts: []string{"127.0.0.1"},
		Vault:        vault,
		NativeRoutes: map[string]http.Handler{"/api/x": http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, seen = SessionFromContext(r.Context())
		})},
		Now: clock,
		Refresh: func(_ context.Context, expired SessionTokens) (SessionTokens, error) {
			calls++
			if expired.RefreshToken != "rt" {
				t.Errorf("refresh got rt=%q", expired.RefreshToken)
			}
			return SessionTokens{}, refreshErr
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	do := func(path string, ws bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:3100"+path, nil)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Cookie", DefaultCookieName+"="+sealed)
		if ws {
			req.Header.Set("Upgrade", "websocket")
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}

	refreshErr = errors.New("database unavailable")
	if rec := do("/api/x", false); rec.Header().Get("Set-Cookie") != "" || seen {
		t.Fatalf("transient refresh error: Set-Cookie=%q session=%v, want cookie kept and no session", rec.Header().Get("Set-Cookie"), seen)
	}
	refreshErr = fmt.Errorf("%w: revoked", ErrInvalidSessionCookie)
	if rec := do("/api/x", false); rec.Result().Cookies()[0].MaxAge >= 0 || seen {
		t.Fatal("denied refresh did not clear the cookie")
	}
	before := calls
	_ = do("/api/x", true)
	if calls != before {
		t.Fatal("WebSocket upgrade consumed the refresh token")
	}
}
