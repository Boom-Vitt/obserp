package erpcore

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestSSOSessionIDComesFromTheLiveVerifiedToken(t *testing.T) {
	const userID = "34300000-0000-4000-8000-000000000001"
	const sessionID = "34300000-0000-4000-8000-000000000101"
	accepted := true
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/user" || r.Header.Get("Authorization") == "" || !accepted {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		fmt.Fprintf(w, `{"id":%q,"factors":[]}`, userID)
	}))
	defer provider.Close()
	auth, err := NewAuthenticator(AuthConfig{Origin: provider.URL})
	if err != nil {
		t.Fatal(err)
	}
	fixture := func(session string) string {
		body, err := json.Marshal(map[string]any{"sub": userID, "role": "authenticated", "aal": "aal1", "exp": time.Now().Add(time.Hour).Unix(), "session_id": session})
		if err != nil {
			t.Fatal(err)
		}
		return "e30." + base64.RawURLEncoding.EncodeToString(body) + ".fixture"
	}
	identity, err := auth.VerifyToken(context.Background(), fixture(sessionID))
	if err != nil || identity.SessionID != sessionID {
		t.Fatalf("verified session binding lost: %+v, %v", identity, err)
	}
	if _, err = auth.VerifyToken(context.Background(), fixture("not-a-session")); !errors.Is(err, erpwire.ErrUnauthenticated) {
		t.Fatalf("malformed session accepted: %v", err)
	}
	accepted = false
	if _, err = auth.VerifyToken(context.Background(), fixture(sessionID)); !errors.Is(err, erpwire.ErrUnauthenticated) {
		t.Fatalf("unverified session claims accepted: %v", err)
	}
}
