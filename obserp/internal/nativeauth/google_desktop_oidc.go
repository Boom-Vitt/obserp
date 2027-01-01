package nativeauth

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Google's OpenID Connect endpoints.
const (
	googleAuthURL  = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenURL = "https://oauth2.googleapis.com/token"
	googleJWKSURL  = "https://www.googleapis.com/oauth2/v3/certs"

	// Non-sensitive scopes only: an Internal app that asks for these needs no
	// Google verification and no CASA assessment.
	googleDesktopScopes = "openid email profile"
	googleCallbackPath  = "/oauth2/callback"
	googleFlowTTL       = 10 * time.Minute
)

var (
	// ErrHostedDomainMismatch rejects an otherwise valid Google account that is
	// not in the company's Workspace (wrong `hd` claim, or none at all as for
	// consumer gmail.com accounts).
	ErrHostedDomainMismatch = errors.New("nativeauth: Google account is outside the company Workspace domain")
	// ErrGoogleSignInDenied reports that the user or Google refused the request.
	ErrGoogleSignInDenied = errors.New("nativeauth: Google sign-in was cancelled or refused")
)

// GoogleDesktopOIDC signs a desktop user in with the company's Google
// Workspace Internal app using the RFC 8252 loopback redirect and PKCE S256.
type GoogleDesktopOIDC struct {
	ClientID string
	// ClientSecret of a "Desktop app" OAuth client. Google's token endpoint
	// asks for it, but it is not confidential (RFC 8252 section 8.5): PKCE,
	// state and nonce protect the flow.
	ClientSecret string
	HostedDomain string // required, e.g. example.co.th

	AuthURL, TokenURL, JWKSURL string // empty = Google
	HTTPClient                 *http.Client
	Now                        func() time.Time
}

// GoogleIdentity is the verified result of a sign-in.
type GoogleIdentity struct {
	Subject      string // immutable Google user ID; the key auto-offboarding matches on
	Email        string
	HostedDomain string
	Name         string
}

// GoogleDesktopFlow is one pending sign-in. Open AuthURL in the system
// browser (never an embedded webview), then call Wait.
type GoogleDesktopFlow struct {
	AuthURL     string
	RedirectURI string

	cfg      GoogleDesktopOIDC
	states   *OIDCStateStore
	verifier string
	nonce    string
	host     string
	ln       net.Listener
	srv      *http.Server
	result   chan googleFlowResult
}

type googleFlowResult struct {
	identity GoogleIdentity
	err      error
}

// Start binds an ephemeral loopback port and prepares the authorization URL.
// It fails closed when the client ID or the hosted domain is missing.
func (g GoogleDesktopOIDC) Start() (*GoogleDesktopFlow, error) {
	if g.AuthURL == "" {
		g.AuthURL = googleAuthURL
	}
	if g.TokenURL == "" {
		g.TokenURL = googleTokenURL
	}
	if g.JWKSURL == "" {
		g.JWKSURL = googleJWKSURL
	}
	if g.HTTPClient == nil {
		g.HTTPClient = &http.Client{Timeout: 15 * time.Second}
	}
	if g.Now == nil {
		g.Now = time.Now
	}
	g.HostedDomain = strings.ToLower(strings.TrimSpace(g.HostedDomain))
	if g.ClientID == "" || g.HostedDomain == "" {
		return nil, errors.New("nativeauth: Google desktop sign-in needs a client ID and a hosted domain")
	}
	for _, raw := range []string{g.AuthURL, g.TokenURL, g.JWKSURL} {
		if u, err := url.Parse(raw); err != nil || u.Scheme != "https" || u.Host == "" {
			return nil, errors.New("nativeauth: Google OIDC endpoints must be https")
		}
	}

	pkce, err := GeneratePKCE()
	if err != nil {
		return nil, err
	}
	states := NewOIDCStateStore()
	st, err := states.Issue("", pkce.Challenge, googleFlowTTL, g.Now())
	if err != nil {
		return nil, err
	}
	// RFC 8252 section 7.3: the IP literal, not "localhost", on a port chosen by the OS.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	f := &GoogleDesktopFlow{
		RedirectURI: "http://" + ln.Addr().String() + googleCallbackPath,
		cfg:         g,
		states:      states,
		verifier:    pkce.Verifier,
		nonce:       st.Nonce,
		host:        ln.Addr().String(),
		ln:          ln,
		result:      make(chan googleFlowResult, 1),
	}
	f.AuthURL = g.AuthURL + "?" + url.Values{
		"response_type":         {"code"},
		"client_id":             {g.ClientID},
		"redirect_uri":          {f.RedirectURI},
		"scope":                 {googleDesktopScopes},
		"state":                 {st.State},
		"nonce":                 {st.Nonce},
		"code_challenge":        {pkce.Challenge},
		"code_challenge_method": {pkce.Method},
		"hd":                    {g.HostedDomain}, // a hint to Google; the ID token's hd claim is what is enforced
		"prompt":                {"select_account"},
	}.Encode()
	f.srv = &http.Server{Handler: http.HandlerFunc(f.handleCallback), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = f.srv.Serve(ln) }()
	return f, nil
}

// Wait blocks until the browser returns to the loopback redirect or ctx ends,
// then releases the port.
func (f *GoogleDesktopFlow) Wait(ctx context.Context) (GoogleIdentity, error) {
	defer f.Close()
	select {
	case res := <-f.result:
		return res.identity, res.err
	case <-ctx.Done():
		return GoogleIdentity{}, ctx.Err()
	}
}

// Close stops the loopback listener, letting an in-flight callback finish.
func (f *GoogleDesktopFlow) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if f.srv.Shutdown(ctx) != nil {
		_ = f.srv.Close()
	}
	// Shutdown closes only a listener that Serve has already taken over.
	_ = f.ln.Close()
}

func (f *GoogleDesktopFlow) handleCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method != http.MethodGet || r.URL.Path != googleCallbackPath || r.Host != f.host {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	q := r.URL.Query()
	// Consume is single-use and also re-checks the PKCE pair. An unknown or
	// replayed state is refused without ending the flow, so another local
	// process cannot cancel a sign-in by guessing at the port.
	_, err := f.states.Consume(q.Get("state"), f.verifier, f.cfg.Now())
	if errors.Is(err, ErrStateNotFoundOrReplayed) {
		http.Error(w, "This sign-in link is not valid.", http.StatusBadRequest)
		return
	}
	var identity GoogleIdentity
	if err == nil {
		identity, err = f.complete(q)
	}
	if err != nil {
		http.Error(w, "Sign-in failed. Return to obserp and try again.", http.StatusForbidden)
	} else {
		_, _ = io.WriteString(w, "Signed in. You can close this window and return to obserp.\n")
	}
	f.result <- googleFlowResult{identity, err}
}

func (f *GoogleDesktopFlow) complete(q url.Values) (GoogleIdentity, error) {
	code := q.Get("code")
	if q.Get("error") != "" || code == "" {
		return GoogleIdentity{}, ErrGoogleSignInDenied
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {code},
		"client_id":     {f.cfg.ClientID},
		"redirect_uri":  {f.RedirectURI},
		"code_verifier": {f.verifier},
	}
	if f.cfg.ClientSecret != "" {
		form.Set("client_secret", f.cfg.ClientSecret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, f.cfg.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return GoogleIdentity{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// Only the ID token is read; the access token is dropped, never stored.
	var tok struct {
		IDToken string `json:"id_token"`
	}
	if err := f.cfg.getJSON(req, &tok); err != nil {
		return GoogleIdentity{}, fmt.Errorf("nativeauth: Google code exchange failed: %w", err)
	}
	return f.cfg.verifyIDToken(ctx, tok.IDToken, f.nonce)
}

func (g GoogleDesktopOIDC) getJSON(req *http.Request, dst any) error {
	res, err := g.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(dst)
}

// verifyIDToken accepts only an RS256 token signed by a current Google key,
// issued to this client for this nonce, for a verified address in HostedDomain.
func (g GoogleDesktopOIDC) verifyIDToken(ctx context.Context, token, nonce string) (GoogleIdentity, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return GoogleIdentity{}, ErrInvalidIDToken
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	headerBytes, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	payload, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	sig, err3 := base64.RawURLEncoding.DecodeString(parts[2])
	// Pinning RS256 is what stops "none" and HS256-with-the-public-key tokens.
	if err1 != nil || err2 != nil || err3 != nil || json.Unmarshal(headerBytes, &hdr) != nil || hdr.Alg != "RS256" {
		return GoogleIdentity{}, ErrInvalidIDToken
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.JWKSURL, nil)
	if err != nil {
		return GoogleIdentity{}, err
	}
	var jwks struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
		} `json:"keys"`
	}
	if err := g.getJSON(req, &jwks); err != nil {
		return GoogleIdentity{}, fmt.Errorf("nativeauth: Google signing keys unavailable: %w", err)
	}
	var pub *rsa.PublicKey
	for _, k := range jwks.Keys {
		n, errN := base64.RawURLEncoding.DecodeString(k.N)
		e, errE := base64.RawURLEncoding.DecodeString(k.E)
		if k.Kty != "RSA" || k.Kid == "" || k.Kid != hdr.Kid || errN != nil || errE != nil || len(e) == 0 || len(e) > 4 {
			continue
		}
		pub = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	if pub == nil || pub.N.BitLen() < 2048 {
		return GoogleIdentity{}, ErrInvalidIDToken
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig) != nil {
		return GoogleIdentity{}, ErrInvalidIDToken
	}

	var c struct {
		Sub           string `json:"sub"`
		Iss           string `json:"iss"`
		Aud           any    `json:"aud"`
		Azp           string `json:"azp"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		HD            string `json:"hd"`
		Name          string `json:"name"`
		Nonce         string `json:"nonce"`
		Exp           int64  `json:"exp"`
		Iat           int64  `json:"iat"`
	}
	if json.Unmarshal(payload, &c) != nil {
		return GoogleIdentity{}, ErrInvalidIDToken
	}
	now := g.Now().Unix()
	email := strings.ToLower(strings.TrimSpace(c.Email))
	if c.Sub == "" || (c.Iss != "https://accounts.google.com" && c.Iss != "accounts.google.com") ||
		!audienceMatches(c.Aud, g.ClientID) || (c.Azp != "" && c.Azp != g.ClientID) ||
		c.Exp <= now || c.Iat > now+300 ||
		nonce == "" || subtle.ConstantTimeCompare([]byte(c.Nonce), []byte(nonce)) != 1 ||
		!c.EmailVerified || email == "" {
		return GoogleIdentity{}, ErrInvalidIDToken
	}
	if c.HD == "" || !strings.EqualFold(c.HD, g.HostedDomain) {
		return GoogleIdentity{}, ErrHostedDomainMismatch
	}
	return GoogleIdentity{Subject: c.Sub, Email: email, HostedDomain: g.HostedDomain, Name: c.Name}, nil
}
