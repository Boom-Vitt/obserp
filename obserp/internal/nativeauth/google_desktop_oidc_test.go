package nativeauth

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testGoogleClientID = "1234567890-desktop.apps.googleusercontent.com"
	testHospitalDomain = "hospital.example"
)

var (
	googleTestKey = sync.OnceValue(func() *rsa.PrivateKey { return mustRSAKey() })
	attackerKey   = sync.OnceValue(func() *rsa.PrivateKey { return mustRSAKey() })
)

func mustRSAKey() *rsa.PrivateKey {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	return key
}

func b64(v any) string {
	raw, _ := json.Marshal(v)
	return base64.RawURLEncoding.EncodeToString(raw)
}

func signRS256(key *rsa.PrivateKey, kid string, claims map[string]any) string {
	input := b64(map[string]string{"alg": "RS256", "kid": kid}) + "." + b64(claims)
	digest := sha256.Sum256([]byte(input))
	sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	return input + "." + base64.RawURLEncoding.EncodeToString(sig)
}

// fakeGoogleIdP is Google's token endpoint and JWKS for one test.
type fakeGoogleIdP struct {
	t   *testing.T
	srv *httptest.Server
	now time.Time

	mu        sync.Mutex
	challenge string // code_challenge the test saw in the authorization URL
	redirect  string
	// mint builds the ID token from the default (valid) claims.
	mint func(claims map[string]any) string
}

func newFakeGoogleIdP(t *testing.T) *fakeGoogleIdP {
	t.Helper()
	idp := &fakeGoogleIdP{t: t, now: time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)}
	idp.mint = func(claims map[string]any) string { return signRS256(googleTestKey(), "kid-1", claims) }
	mux := http.NewServeMux()
	mux.HandleFunc("/certs", func(w http.ResponseWriter, _ *http.Request) {
		pub := googleTestKey().PublicKey
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "kid": "kid-1", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(pub.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(pub.E)).Bytes()),
		}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		idp.mu.Lock()
		challenge, redirect, mint := idp.challenge, idp.redirect, idp.mint
		idp.mu.Unlock()
		// Google would refuse the exchange without the verifier that matches the S256 challenge.
		if r.Method != http.MethodPost || r.PostForm.Get("grant_type") != "authorization_code" ||
			r.PostForm.Get("code") != "auth-code-1" || r.PostForm.Get("client_id") != testGoogleClientID ||
			r.PostForm.Get("redirect_uri") != redirect ||
			VerifyPKCE(r.PostForm.Get("code_verifier"), challenge, "S256") != nil {
			t.Errorf("unexpected token request: %v", r.PostForm)
			http.Error(w, "invalid_grant", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": mint(idp.claims()), "access_token": "ya29.unused"})
	})
	idp.srv = httptest.NewTLSServer(mux)
	t.Cleanup(idp.srv.Close)
	return idp
}

// claims returns a valid ID token payload; idp.nonce is filled in by start.
func (idp *fakeGoogleIdP) claims() map[string]any {
	idp.mu.Lock()
	defer idp.mu.Unlock()
	return map[string]any{
		"iss": "https://accounts.google.com", "aud": testGoogleClientID, "azp": testGoogleClientID,
		"sub": "110169484474386276334", "email": "Nurse.A@hospital.example", "email_verified": true,
		"hd": testHospitalDomain, "name": "Nurse A", "nonce": idp.nonce(),
		"iat": idp.now.Unix(), "exp": idp.now.Add(time.Hour).Unix(),
	}
}

var flowNonce sync.Map // *fakeGoogleIdP -> nonce

func (idp *fakeGoogleIdP) nonce() string {
	v, _ := flowNonce.Load(idp)
	s, _ := v.(string)
	return s
}

func (idp *fakeGoogleIdP) config() GoogleDesktopOIDC {
	return GoogleDesktopOIDC{
		ClientID:     testGoogleClientID,
		ClientSecret: "desktop-client-secret",
		HostedDomain: testHospitalDomain,
		AuthURL:      idp.srv.URL + "/auth",
		TokenURL:     idp.srv.URL + "/token",
		JWKSURL:      idp.srv.URL + "/certs",
		HTTPClient:   idp.srv.Client(),
		Now:          func() time.Time { return idp.now },
	}
}

// start begins a flow and returns it with the parameters of its authorization URL.
func (idp *fakeGoogleIdP) start(t *testing.T) (*GoogleDesktopFlow, url.Values) {
	t.Helper()
	flow, err := idp.config().Start()
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	t.Cleanup(flow.Close)
	u, err := url.Parse(flow.AuthURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	idp.mu.Lock()
	idp.challenge, idp.redirect = q.Get("code_challenge"), flow.RedirectURI
	idp.mu.Unlock()
	flowNonce.Store(idp, q.Get("nonce"))
	return flow, q
}

// browserReturn plays the browser following Google's redirect to the loopback URI.
func browserReturn(t *testing.T, flow *GoogleDesktopFlow, params url.Values) int {
	t.Helper()
	res, err := http.Get(flow.RedirectURI + "?" + params.Encode())
	if err != nil {
		t.Fatalf("loopback callback failed: %v", err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

func waitFlow(t *testing.T, flow *GoogleDesktopFlow) (GoogleIdentity, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return flow.Wait(ctx)
}

func TestGWorkspaceDesktopOIDCLoopbackPKCES256SignIn(t *testing.T) {
	idp := newFakeGoogleIdP(t)
	flow, q := idp.start(t)

	redirect, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || redirect.Scheme != "http" || redirect.Hostname() != "127.0.0.1" || redirect.Port() == "" || redirect.Path != "/oauth2/callback" {
		t.Fatalf("redirect_uri = %q, want an ephemeral http://127.0.0.1 port", q.Get("redirect_uri"))
	}
	if q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 {
		t.Fatalf("PKCE parameters = %q / %q, want S256", q.Get("code_challenge_method"), q.Get("code_challenge"))
	}
	if q.Get("response_type") != "code" || q.Get("client_id") != testGoogleClientID || q.Get("hd") != testHospitalDomain ||
		q.Get("scope") != "openid email profile" || len(q.Get("state")) < 32 || len(q.Get("nonce")) < 32 {
		t.Fatalf("authorization URL parameters = %v", q)
	}
	if strings.Contains(flow.AuthURL, flow.verifier) {
		t.Fatal("authorization URL leaks the PKCE verifier")
	}

	if status := browserReturn(t, flow, url.Values{"state": {q.Get("state")}, "code": {"auth-code-1"}}); status != http.StatusOK {
		t.Fatalf("callback status = %d, want 200", status)
	}
	identity, err := waitFlow(t, flow)
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	want := GoogleIdentity{Subject: "110169484474386276334", Email: "nurse.a@hospital.example", HostedDomain: testHospitalDomain, Name: "Nurse A"}
	if identity != want {
		t.Fatalf("identity = %+v, want %+v", identity, want)
	}
	// Wait releases the loopback port.
	if conn, err := net.DialTimeout("tcp", flow.host, time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("loopback listener still open after Wait")
	}
}

func TestGWorkspaceDesktopOIDCRejectsAccountsOutsideHostedDomain(t *testing.T) {
	for name, hd := range map[string]any{
		"another Workspace":  "evil.example",
		"consumer gmail.com": nil, // personal accounts carry no hd claim
		"lookalike suffix":   "hospital.example.evil.example",
	} {
		t.Run(name, func(t *testing.T) {
			idp := newFakeGoogleIdP(t)
			idp.mint = func(claims map[string]any) string {
				if hd == nil {
					delete(claims, "hd")
				} else {
					claims["hd"] = hd
				}
				claims["email"] = "attacker@" + testHospitalDomain // the address alone proves nothing
				return signRS256(googleTestKey(), "kid-1", claims)
			}
			flow, q := idp.start(t)
			if status := browserReturn(t, flow, url.Values{"state": {q.Get("state")}, "code": {"auth-code-1"}}); status != http.StatusForbidden {
				t.Fatalf("callback status = %d, want 403", status)
			}
			if identity, err := waitFlow(t, flow); !errors.Is(err, ErrHostedDomainMismatch) || identity != (GoogleIdentity{}) {
				t.Fatalf("Wait = (%+v, %v), want ErrHostedDomainMismatch", identity, err)
			}
		})
	}
}

func TestGWorkspaceDesktopOIDCRejectsForgedIDTokens(t *testing.T) {
	pubDER := x509.MarshalPKCS1PublicKey(&googleTestKey().PublicKey)
	for name, mint := range map[string]func(map[string]any) string{
		"wrong nonce":    func(c map[string]any) string { c["nonce"] = "replayed"; return signRS256(googleTestKey(), "kid-1", c) },
		"other audience": func(c map[string]any) string { c["aud"] = "other-app"; return signRS256(googleTestKey(), "kid-1", c) },
		"other azp":      func(c map[string]any) string { c["azp"] = "other-app"; return signRS256(googleTestKey(), "kid-1", c) },
		"other issuer": func(c map[string]any) string {
			c["iss"] = "https://evil.example"
			return signRS256(googleTestKey(), "kid-1", c)
		},
		"expired": func(c map[string]any) string { c["exp"] = c["iat"]; return signRS256(googleTestKey(), "kid-1", c) },
		"issued in future": func(c map[string]any) string {
			c["iat"] = c["exp"]
			return signRS256(googleTestKey(), "kid-1", c)
		},
		"unverified email": func(c map[string]any) string {
			c["email_verified"] = false
			return signRS256(googleTestKey(), "kid-1", c)
		},
		"no subject":   func(c map[string]any) string { delete(c, "sub"); return signRS256(googleTestKey(), "kid-1", c) },
		"attacker key": func(c map[string]any) string { return signRS256(attackerKey(), "kid-1", c) },
		"unknown kid":  func(c map[string]any) string { return signRS256(googleTestKey(), "kid-2", c) },
		"alg none": func(c map[string]any) string {
			return b64(map[string]string{"alg": "none", "kid": "kid-1"}) + "." + b64(c) + "."
		},
		"HS256 keyed with the public key": func(c map[string]any) string {
			input := b64(map[string]string{"alg": "HS256", "kid": "kid-1"}) + "." + b64(c)
			mac := hmac.New(sha256.New, pubDER)
			mac.Write([]byte(input))
			return input + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
		},
		"not a JWT": func(map[string]any) string { return "not-a-jwt" },
	} {
		t.Run(name, func(t *testing.T) {
			idp := newFakeGoogleIdP(t)
			idp.mint = mint
			flow, q := idp.start(t)
			if status := browserReturn(t, flow, url.Values{"state": {q.Get("state")}, "code": {"auth-code-1"}}); status != http.StatusForbidden {
				t.Fatalf("callback status = %d, want 403", status)
			}
			if identity, err := waitFlow(t, flow); !errors.Is(err, ErrInvalidIDToken) || identity != (GoogleIdentity{}) {
				t.Fatalf("Wait = (%+v, %v), want ErrInvalidIDToken", identity, err)
			}
		})
	}
}

func TestGWorkspaceDesktopOIDCStateIsSingleUse(t *testing.T) {
	idp := newFakeGoogleIdP(t)
	flow, q := idp.start(t)

	// A guessed state is refused and does not cancel the pending sign-in.
	if status := browserReturn(t, flow, url.Values{"state": {"guessed-state"}, "code": {"auth-code-1"}}); status != http.StatusBadRequest {
		t.Fatalf("forged state status = %d, want 400", status)
	}
	if status := browserReturn(t, flow, url.Values{"code": {"auth-code-1"}}); status != http.StatusBadRequest {
		t.Fatalf("missing state status = %d, want 400", status)
	}
	valid := url.Values{"state": {q.Get("state")}, "code": {"auth-code-1"}}
	if status := browserReturn(t, flow, valid); status != http.StatusOK {
		t.Fatalf("valid callback status = %d, want 200", status)
	}
	// Replaying the same redirect is refused.
	if status := browserReturn(t, flow, valid); status != http.StatusBadRequest {
		t.Fatalf("replayed state status = %d, want 400", status)
	}
	if _, err := waitFlow(t, flow); err != nil {
		t.Fatalf("Wait failed after forged attempts: %v", err)
	}
}

func TestGWorkspaceDesktopOIDCCallbackSurfaceIsMinimal(t *testing.T) {
	idp := newFakeGoogleIdP(t)
	flow, q := idp.start(t)
	valid := url.Values{"state": {q.Get("state")}, "code": {"auth-code-1"}}.Encode()

	post, err := http.Post(flow.RedirectURI+"?"+valid, "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = post.Body.Close()
	other, err := http.Get("http://" + flow.host + "/other?" + valid)
	if err != nil {
		t.Fatal(err)
	}
	_ = other.Body.Close()
	// A DNS-rebinding page reaches the port under its own host name.
	rebind, _ := http.NewRequest(http.MethodGet, flow.RedirectURI+"?"+valid, nil)
	rebind.Host = "attacker.example"
	rebound, err := http.DefaultClient.Do(rebind)
	if err != nil {
		t.Fatal(err)
	}
	_ = rebound.Body.Close()
	if post.StatusCode != http.StatusNotFound || other.StatusCode != http.StatusNotFound || rebound.StatusCode != http.StatusNotFound {
		t.Fatalf("statuses = POST %d, other path %d, foreign host %d; want 404s", post.StatusCode, other.StatusCode, rebound.StatusCode)
	}

	// None of those consumed the state: the real redirect still works.
	if status := browserReturn(t, flow, url.Values{"state": {q.Get("state")}, "code": {"auth-code-1"}}); status != http.StatusOK {
		t.Fatalf("valid callback status = %d, want 200", status)
	}
	if _, err := waitFlow(t, flow); err != nil {
		t.Fatal(err)
	}
}

func TestGWorkspaceDesktopOIDCDeniedExpiredAndCancelled(t *testing.T) {
	idp := newFakeGoogleIdP(t)

	flow, q := idp.start(t)
	if status := browserReturn(t, flow, url.Values{"state": {q.Get("state")}, "error": {"access_denied"}}); status != http.StatusForbidden {
		t.Fatalf("denied callback status = %d, want 403", status)
	}
	if _, err := waitFlow(t, flow); !errors.Is(err, ErrGoogleSignInDenied) {
		t.Fatalf("Wait = %v, want ErrGoogleSignInDenied", err)
	}

	flow, q = idp.start(t)
	idp.now = idp.now.Add(googleFlowTTL + time.Second) // the user left the browser tab open too long
	if status := browserReturn(t, flow, url.Values{"state": {q.Get("state")}, "code": {"auth-code-1"}}); status != http.StatusForbidden {
		t.Fatalf("expired callback status = %d, want 403", status)
	}
	if _, err := waitFlow(t, flow); !errors.Is(err, ErrStateExpired) {
		t.Fatalf("Wait = %v, want ErrStateExpired", err)
	}

	flow, _ = idp.start(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := flow.Wait(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Wait = %v, want context.Canceled", err)
	}
	if conn, err := net.DialTimeout("tcp", flow.host, time.Second); err == nil {
		_ = conn.Close()
		t.Fatal("loopback listener still open after a cancelled Wait")
	}
}

func TestGWorkspaceDesktopOIDCCloseBeforeServeReleasesPort(t *testing.T) {
	// On one CPU the Serve goroutine has not run yet when Close is called.
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	flow, _ := newFakeGoogleIdP(t).start(t)
	flow.Close()
	ln, err := net.Listen("tcp", flow.host)
	if err != nil {
		t.Fatalf("port still held after Close: %v", err)
	}
	_ = ln.Close()
}

func TestGWorkspaceDesktopOIDCConfigFailsClosed(t *testing.T) {
	valid := GoogleDesktopOIDC{ClientID: testGoogleClientID, HostedDomain: testHospitalDomain}
	for name, mutate := range map[string]func(*GoogleDesktopOIDC){
		"no hosted domain": func(c *GoogleDesktopOIDC) { c.HostedDomain = " " },
		"no client id":     func(c *GoogleDesktopOIDC) { c.ClientID = "" },
		"plain http token": func(c *GoogleDesktopOIDC) { c.TokenURL = "http://oauth2.googleapis.com/token" },
		"plain http keys":  func(c *GoogleDesktopOIDC) { c.JWKSURL = "http://www.googleapis.com/oauth2/v3/certs" },
		"plain http auth":  func(c *GoogleDesktopOIDC) { c.AuthURL = "http://accounts.google.com/o/oauth2/v2/auth" },
	} {
		cfg := valid
		mutate(&cfg)
		if flow, err := cfg.Start(); err == nil {
			flow.Close()
			t.Errorf("%s: Start accepted the config", name)
		}
	}

	flow, err := valid.Start()
	if err != nil {
		t.Fatalf("default Google endpoints rejected: %v", err)
	}
	defer flow.Close()
	if !strings.HasPrefix(flow.AuthURL, "https://accounts.google.com/o/oauth2/v2/auth?") {
		t.Fatalf("default AuthURL = %q", flow.AuthURL)
	}
	// A valid token with no hd must never match, even for a config whose
	// hosted domain was left empty (which Start refuses to run with).
	idp := newFakeGoogleIdP(t)
	cfg := idp.config()
	cfg.HostedDomain = ""
	claims := idp.claims()
	claims["nonce"] = "n-1"
	delete(claims, "hd")
	if _, err := cfg.verifyIDToken(context.Background(), signRS256(googleTestKey(), "kid-1", claims), "n-1"); !errors.Is(err, ErrHostedDomainMismatch) {
		t.Fatalf("empty hosted domain verified an hd-less token: %v", err)
	}
}
