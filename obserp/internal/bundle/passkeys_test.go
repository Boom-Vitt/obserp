package bundle

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestOfflinePasskeyOriginsAndPorts(t *testing.T) {
	isolatedPorts(t)
	t.Setenv("OBSERP_ERP_URL", "")
	if localERPOrigin() != "http://localhost:3100" {
		t.Fatal("desktop Auth must default to localhost")
	}
	for _, origin := range []string{"http://erp.example.test", "https://127.0.0.1:8443", "https://user@erp.example.test", "https://erp.example.test/login"} {
		if webAuthnRelyingParty(origin) != nil {
			t.Errorf("invalid RP accepted: %s", origin)
		}
	}
	cfg, err := ValidateConfig(localERPOrigin())
	if err != nil || cfg.NeedsLocalAuth() {
		t.Fatal("a local-only install needs just one Auth instance")
	}
	primary := strings.Join(authProcessEnv("migrations", "synthetic"), "\n")
	if !strings.Contains(primary, "GOTRUE_WEBAUTHN_RP_ID=localhost\n") || !strings.Contains(primary, "GOTRUE_WEBAUTHN_RP_ORIGINS=http://localhost:3100") {
		t.Fatal("local Auth must use the exact localhost RP")
	}
	if !strings.Contains(primary, "GOTRUE_PASSKEY_ENABLED=true\n") {
		t.Fatal("local Auth must offer passkey sign-in")
	}
	t.Setenv("OBSERP_ERP_URL", "http://127.0.0.1:3100")
	if numeric := strings.Join(authProcessEnv("migrations", "synthetic"), "\n"); strings.Contains(numeric, "GOTRUE_PASSKEY_ENABLED") || strings.Contains(numeric, "GOTRUE_WEBAUTHN_RP_ID") {
		t.Fatal("a numeric address has no relying party, so passkey sign-in must stay off")
	}
	t.Setenv("OBSERP_ERP_URL", "")
	t.Setenv("OBSERP_PUBLIC_ORIGIN", "https://erp.example.test")
	cfg, err = ValidateConfig(localERPOrigin())
	if err != nil || !cfg.NeedsLocalAuth() {
		t.Fatal("private HTTPS must retain a separate localhost RP")
	}
	for _, instance := range []struct{ origin, port, rp string }{{cfg.AppOrigin(), cfg.AuthPort, "erp.example.test"}, {cfg.ERPOrigin, cfg.LocalAuthPort, "localhost"}} {
		seen := map[string]string{}
		for _, item := range authProcessEnvFor("migrations", "synthetic", cfg, instance.origin, instance.port) {
			key, value, _ := strings.Cut(item, "=")
			if _, exists := seen[key]; exists {
				t.Fatalf("duplicate Auth environment setting %s", key)
			}
			seen[key] = value
		}
		if seen["GOTRUE_PASSKEY_ENABLED"] != "true" {
			t.Fatal("each relying party must offer passkey sign-in")
		}
		if seen["GOTRUE_API_PORT"] != instance.port || seen["GOTRUE_WEBAUTHN_RP_ID"] != instance.rp || seen["GOTRUE_WEBAUTHN_RP_ORIGINS"] != instance.origin || seen["GOTRUE_API_HOST"] != "127.0.0.1" || seen["GOTRUE_JWT_SECRET"] != "synthetic" {
			t.Fatal("Auth instance did not retain its own loopback port and RP")
		}
	}
	for _, port := range []string{cfg.AuthPort, cfg.APIPort, cfg.RESTPort, cfg.PGPort, "3100", "0", "65536", "invalid"} {
		t.Setenv("OBSERP_LOCAL_AUTH_PORT", port)
		if _, err := ValidateConfig(localERPOrigin()); err == nil {
			t.Errorf("invalid local Auth port accepted: %s", port)
		}
	}
}

func TestNativePasskeyProxySelectsOnlyTrustedLocalCeremonies(t *testing.T) {
	isolatedPorts(t)
	t.Setenv("OBSERP_ERP_URL", "http://localhost:55400")
	t.Setenv("OBSERP_PUBLIC_ORIGIN", "https://erp.example.test")
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(webAuthnOriginHeader) != "" || r.Header.Get(proxyTokenHeader) != "" {
			t.Error("internal routing proof leaked upstream")
		}
		w.Header().Set("X-Test-RP", "localhost")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer local.Close()
	localURL, _ := url.Parse(local.URL)
	t.Setenv("OBSERP_LOCAL_AUTH_PORT", localURL.Port())
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(webAuthnOriginHeader) != "" {
			t.Error("untrusted routing marker leaked upstream")
		}
		w.Header().Set("X-Test-RP", "private-https")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer primary.Close()
	u, _ := url.Parse(primary.URL)
	proxy := newPrefixProxy("/auth/v1", u)
	token, err := nativeAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	path := "/auth/v1/factors/11111111-1111-4111-8111-111111111111/"
	for _, tc := range []struct{ name, method, path, origin, proof, peer, rp string }{
		{"local challenge", "POST", path + "challenge", "http://localhost:55400", token, "127.0.0.1:1234", "localhost"},
		{"local verify", "POST", path + "verify", "http://localhost:55400", token, "[::1]:1234", "localhost"},
		{"private HTTPS", "POST", path + "challenge", "https://erp.example.test", token, "127.0.0.1:1234", "private-https"},
		{"forged proof", "POST", path + "challenge", "http://localhost:55400", "forged", "127.0.0.1:1234", "private-https"},
		{"remote peer", "POST", path + "challenge", "http://localhost:55400", token, "198.51.100.7:1234", "private-https"},
		{"unknown origin", "POST", path + "challenge", "https://unknown.example.test", token, "127.0.0.1:1234", "private-https"},
		{"wrong method", "GET", path + "challenge", "http://localhost:55400", token, "127.0.0.1:1234", "private-https"},
		{"wrong endpoint", "POST", "/auth/v1/token", "http://localhost:55400", token, "127.0.0.1:1234", "private-https"},
		{"invalid factor", "POST", "/auth/v1/factors/not-a-factor/challenge", "http://localhost:55400", token, "127.0.0.1:1234", "private-https"},
		{"local sign-in options", "POST", "/auth/v1/passkeys/authentication/options", "http://localhost:55400", token, "127.0.0.1:1234", "localhost"},
		{"local sign-in verify", "POST", "/auth/v1/passkeys/authentication/verify", "http://localhost:55400", token, "[::1]:1234", "localhost"},
		{"local registration options", "POST", "/auth/v1/passkeys/registration/options", "http://localhost:55400", token, "127.0.0.1:1234", "localhost"},
		{"local registration verify", "POST", "/auth/v1/passkeys/registration/verify", "http://localhost:55400", token, "127.0.0.1:1234", "localhost"},
		{"private HTTPS sign-in", "POST", "/auth/v1/passkeys/authentication/options", "https://erp.example.test", token, "127.0.0.1:1234", "private-https"},
		{"forged sign-in proof", "POST", "/auth/v1/passkeys/authentication/verify", "http://localhost:55400", "forged", "127.0.0.1:1234", "private-https"},
		{"remote sign-in peer", "POST", "/auth/v1/passkeys/authentication/options", "http://localhost:55400", token, "198.51.100.7:1234", "private-https"},
		{"passkey list", "GET", "/auth/v1/passkeys", "http://localhost:55400", token, "127.0.0.1:1234", "private-https"},
		{"passkey removal", "DELETE", "/auth/v1/passkeys/11111111-1111-4111-8111-111111111111", "http://localhost:55400", token, "127.0.0.1:1234", "private-https"},
		{"unknown passkey ceremony", "POST", "/auth/v1/passkeys/signup/options", "http://localhost:55400", token, "127.0.0.1:1234", "private-https"},
		{"unknown passkey step", "POST", "/auth/v1/passkeys/authentication/other", "http://localhost:55400", token, "127.0.0.1:1234", "private-https"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, "http://gateway"+tc.path, strings.NewReader("{}"))
			r.RemoteAddr = tc.peer
			r.Header.Set(webAuthnOriginHeader, tc.origin)
			r.Header.Set(proxyTokenHeader, tc.proof)
			w := httptest.NewRecorder()
			proxy.ServeHTTP(w, r)
			if w.Code != http.StatusNoContent || w.Header().Get("X-Test-RP") != tc.rp {
				t.Fatalf("wrong RP selection: %d %s", w.Code, w.Header().Get("X-Test-RP"))
			}
		})
	}
}

func TestERPCommandKeepsLocalhostAsTrustedBrowserOrigin(t *testing.T) {
	isolatedPorts(t)
	cmd, err := ERPCommand(Layout{Node: "/runtime/node", Server: "/runtime/server.js"}, "http://localhost:55400", nil)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]string{}
	for _, item := range cmd.Env {
		key, value, _ := strings.Cut(item, "=")
		values[key] = value
	}
	if values["OBSERP_LOCAL_ORIGIN"] != "http://localhost:55400" || values["NEXT_PUBLIC_APP_URL"] != "http://localhost:55400" || values["OBSERP_BACKEND_ORIGIN"] != "http://127.0.0.1:55400" {
		t.Fatal("localhost browser origin was replaced by a numeric listen address")
	}
}

func TestLocalPasskeyRoutingUsesBrowserNormalizedOrigin(t *testing.T) {
	proof, err := nativeAuthToken()
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "http://gateway/auth/v1/factors/11111111-1111-4111-8111-111111111111/challenge", nil)
	r.RemoteAddr = "127.0.0.1:1234"
	r.Header.Set(proxyTokenHeader, proof)
	r.Header.Set(webAuthnOriginHeader, "http://localhost")
	if !localWebAuthnRequest(r, RuntimeConfig{ERPOrigin: "http://LOCALHOST:80", PublicOrigin: "https://erp.example.test"}) {
		t.Fatal("browser normalization must not select the private HTTPS RP")
	}
}
