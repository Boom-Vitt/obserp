package bundle

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
)

func testNativePasskeyRelyingParties(t *testing.T, ctx context.Context, data string) {
	t.Helper()
	keys, err := ensureLocalKeys(data)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := nativeAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 10 * time.Second}
	request := func(base, method, path, token, origin string, body any) []byte {
		t.Helper()
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		r.Header.Set(proxyTokenHeader, proof)
		r.Header.Set(webAuthnOriginHeader, origin)
		response, err := client.Do(r)
		if err != nil {
			t.Fatalf("native passkey request failed: %v", err)
		}
		defer response.Body.Close()
		result, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode < 200 || response.StatusCode >= 300 {
			t.Fatalf("native passkey %s %s returned HTTP %d (body omitted)", method, path, response.StatusCode)
		}
		return result
	}
	gateway := "http://" + localAPIListenAddr()
	credentials := map[string]any{"email": "passkey-" + uuid.NewString() + "@example.test", "password": "Passkey-fixture-" + uuid.NewString(), "email_confirm": true}
	request(gateway, http.MethodPost, "/auth/v1/admin/users", keys.service, "", credentials)
	local := "http://127.0.0.1:" + os.Getenv("OBSERP_LOCAL_AUTH_PORT")
	var session struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(request(local, http.MethodPost, "/token?grant_type=password", "", "", credentials), &session); err != nil || session.AccessToken == "" {
		t.Fatal("local Auth did not issue a session")
	}
	request(gateway, http.MethodGet, "/auth/v1/user", session.AccessToken, "", nil)
	for _, tc := range []struct{ origin, rp string }{{"http://localhost:55400", "localhost"}, {"https://erp.example.test", "erp.example.test"}} {
		var factor struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(request(gateway, http.MethodPost, "/auth/v1/factors", session.AccessToken, "", map[string]string{"factor_type": "webauthn", "friendly_name": "Native " + tc.rp}), &factor); err != nil || factor.ID == "" {
			t.Fatal("could not create synthetic passkey factor")
		}
		var challenge struct {
			WebAuthn struct {
				Options struct {
					PublicKey struct {
						RP struct {
							ID string `json:"id"`
						} `json:"rp"`
					} `json:"publicKey"`
				} `json:"credential_options"`
			} `json:"webauthn"`
		}
		if err := json.Unmarshal(request(gateway, http.MethodPost, "/auth/v1/factors/"+factor.ID+"/challenge", session.AccessToken, tc.origin, map[string]any{}), &challenge); err != nil || challenge.WebAuthn.Options.PublicKey.RP.ID != tc.rp {
			t.Fatal("native Auth selected the wrong relying party")
		}
		// Passkey sign-in: the pinned Auth must have it switched on, and each origin gets its own relying party.
		var signIn struct {
			ChallengeID string `json:"challenge_id"`
			Options     struct {
				RPID string `json:"rpId"`
			} `json:"options"`
		}
		if err := json.Unmarshal(request(gateway, http.MethodPost, "/auth/v1/passkeys/authentication/options", "", tc.origin, map[string]any{}), &signIn); err != nil || signIn.ChallengeID == "" || signIn.Options.RPID != tc.rp {
			t.Fatal("native Auth did not offer passkey sign-in for this relying party")
		}
		var registration struct {
			Options struct {
				RP struct {
					ID string `json:"id"`
				} `json:"rp"`
				AuthenticatorSelection struct {
					ResidentKey string `json:"residentKey"`
				} `json:"authenticatorSelection"`
			} `json:"options"`
		}
		if err := json.Unmarshal(request(gateway, http.MethodPost, "/auth/v1/passkeys/registration/options", session.AccessToken, tc.origin, map[string]any{}), &registration); err != nil || registration.Options.RP.ID != tc.rp || registration.Options.AuthenticatorSelection.ResidentKey != "required" {
			t.Fatal("native Auth did not offer sign-in passkey registration for this relying party")
		}
	}
	stopExtraPIDs(data)
	if _, err := os.Stat(filepath.Join(data, "auth-local.pid")); !os.IsNotExist(err) {
		t.Fatal("local Auth process record survived cleanup")
	}
}
