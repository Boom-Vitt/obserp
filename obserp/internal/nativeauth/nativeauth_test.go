package nativeauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/fxamacker/cbor/v2"
	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/scrypt"
)

type unavailableIdentityStore struct {
	*memAuthStore
	failSession bool
}

func (s unavailableIdentityStore) GetUserByEmail(context.Context, string) (UserRecord, error) {
	return UserRecord{}, context.DeadlineExceeded
}
func (s unavailableIdentityStore) GetUserByID(context.Context, string) (UserRecord, error) {
	return UserRecord{}, context.DeadlineExceeded
}
func (s unavailableIdentityStore) GetSession(ctx context.Context, id string) (SessionRecord, error) {
	if s.failSession {
		return SessionRecord{}, context.DeadlineExceeded
	}
	return s.memAuthStore.GetSession(ctx, id)
}
func TestTemporaryIdentityFailureDuringSignInAndStepUp(t *testing.T) {
	store := unavailableIdentityStore{memAuthStore: &memAuthStore{sessions: map[string]SessionRecord{"s": {ID: "s", UserID: "u"}}}}
	svc, err := NewService(ServiceConfig{Store: &store, HS256Key: make([]byte, 32)})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SignInPassword(context.Background(), "fixture@example.test", "unused"); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("password lookup: %v", err)
	}
	for _, failSession := range []bool{true, false} {
		store.failSession = failSession
		if _, err := svc.StepUpTOTP(context.Background(), "s", "f", "", TOTPOptions{}); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("step up (session failure=%v): %v", failSession, err)
		}
	}
}

type memAuthStore struct {
	users      map[string]UserRecord
	sessions   map[string]SessionRecord
	factors    map[string][]MFAFactorRecord
	identities map[string]IdentityRecord
}

func (m *memAuthStore) GetUserByEmail(_ context.Context, email string) (UserRecord, error) {
	for _, u := range m.users {
		if strings.EqualFold(u.Email, email) {
			return u, nil
		}
	}
	return UserRecord{}, ErrInvalidCredentials
}

func (m *memAuthStore) GetUserByID(_ context.Context, userID string) (UserRecord, error) {
	u, ok := m.users[userID]
	if !ok {
		return UserRecord{}, ErrInvalidCredentials
	}
	return u, nil
}

func (m *memAuthStore) GetSession(_ context.Context, sessionID string) (SessionRecord, error) {
	s, ok := m.sessions[sessionID]
	if !ok {
		return SessionRecord{}, ErrSessionRevoked
	}
	return s, nil
}

func (m *memAuthStore) CreateSession(_ context.Context, sess SessionRecord) error {
	m.sessions[sess.ID] = sess
	return nil
}

func (m *memAuthStore) UpdateSessionAAL(_ context.Context, sessionID string, aal erpwire.Assurance) error {
	s, ok := m.sessions[sessionID]
	if !ok {
		return ErrSessionRevoked
	}
	s.AAL = aal
	m.sessions[sessionID] = s
	return nil
}

func (m *memAuthStore) RevokeSession(_ context.Context, sessionID string, at time.Time) error {
	s, ok := m.sessions[sessionID]
	if !ok {
		return ErrSessionRevoked
	}
	s.RevokedAt = &at
	m.sessions[sessionID] = s
	return nil
}

func (m *memAuthStore) ListVerifiedFactors(_ context.Context, userID string) ([]MFAFactorRecord, error) {
	out := make([]MFAFactorRecord, 0)
	for _, f := range m.factors[userID] {
		if f.Status == "verified" {
			out = append(out, f)
		}
	}
	return out, nil
}

func (m *memAuthStore) UpdateWebAuthnSignCount(_ context.Context, factorID string, signCount uint32) error {
	for uid, list := range m.factors {
		for i := range list {
			if list[i].ID == factorID {
				list[i].SignCount = signCount
				m.factors[uid] = list
				return nil
			}
		}
	}
	return ErrFactorNotFound
}

func (m *memAuthStore) GetVerifiedEmailIdentity(_ context.Context, userID, provider string) (IdentityRecord, error) {
	rec, ok := m.identities[userID+":"+provider]
	if !ok {
		return IdentityRecord{}, errors.New("not found")
	}
	return rec, nil
}

func TestPasswordVerificationParityAllFormats(t *testing.T) {
	fixturePass := "correct-horse-staple-2026!"

	// 1. bcrypt $2a$ and $2y$ normalization
	rawBcrypt, err := bcrypt.GenerateFromPassword([]byte(fixturePass), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	bcrypt2a := string(rawBcrypt)
	bcrypt2y := "$2y$" + strings.TrimPrefix(bcrypt2a, "$2a$")
	bcrypt2b := "$2b$" + strings.TrimPrefix(bcrypt2a, "$2a$")

	for _, hashStr := range []string{bcrypt2a, bcrypt2y, bcrypt2b} {
		ok, err := VerifyPassword(fixturePass, hashStr)
		if err != nil || !ok {
			t.Fatalf("bcrypt %s verify failed: ok=%v err=%v", hashStr[:4], ok, err)
		}
		if bad, _ := VerifyPassword("wrong-pass", hashStr); bad {
			t.Fatalf("bcrypt %s accepted wrong pass", hashStr[:4])
		}
	}

	// 2. argon2id
	argonHash, err := HashPasswordArgon2id(fixturePass)
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := VerifyPassword(fixturePass, argonHash); err != nil || !ok {
		t.Fatalf("argon2id verify failed: ok=%v err=%v", ok, err)
	}
	if bad, _ := VerifyPassword("wrong-pass", argonHash); bad {
		t.Fatal("argon2id accepted wrong pass")
	}

	// Verify weak argon2 parameters are rejected fail-closed.
	weakSalt := base64.RawStdEncoding.EncodeToString([]byte("1234567890123456"))
	weakSum := base64.RawStdEncoding.EncodeToString(argon2.IDKey([]byte(fixturePass), []byte("1234567890123456"), 1, 1024, 1, 32))
	weakArgon := fmt.Sprintf("$argon2id$v=19$m=1024,t=1,p=1$%s$%s", weakSalt, weakSum)
	if ok, err := VerifyPassword(fixturePass, weakArgon); ok || !errors.Is(err, ErrUnsupportedHash) {
		t.Fatalf("weak argon2 params not rejected: ok=%v err=%v", ok, err)
	}

	// 3. scrypt ($scrypt$N=...)
	scryptSalt := []byte("0123456789abcdef")
	scryptSum, err := scrypt.Key([]byte(fixturePass), scryptSalt, 16384, 8, 1, 32)
	if err != nil {
		t.Fatal(err)
	}
	scryptEncoded := fmt.Sprintf(
		"$scrypt$N=16384,r=8,p=1$%s$%s",
		base64.RawStdEncoding.EncodeToString(scryptSalt),
		base64.RawStdEncoding.EncodeToString(scryptSum),
	)
	if ok, err := VerifyPassword(fixturePass, scryptEncoded); err != nil || !ok {
		t.Fatalf("scrypt verify failed: ok=%v err=%v", ok, err)
	}
	if bad, _ := VerifyPassword("wrong-pass", scryptEncoded); bad {
		t.Fatal("scrypt accepted wrong pass")
	}

	// 4. Plaintext or unknown hash fails closed.
	if ok, err := VerifyPassword(fixturePass, "plaintext-password"); ok || !errors.Is(err, ErrUnsupportedHash) {
		t.Fatalf("plaintext hash accepted: ok=%v err=%v", ok, err)
	}
}

func TestRFC6238TOTPAndReplayWindow(t *testing.T) {
	// RFC 6238 Appendix B test seed ASCII "12345678901234567890" encoded dynamically as Base32.
	seedBase32 := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte("12345678901234567890"))
	t59 := time.Unix(59, 0).UTC()
	codeSHA1, err := GenerateTOTP(seedBase32, t59, TOTPOptions{Digits: 8, Period: 30, Algorithm: "SHA1"})
	if err != nil || codeSHA1 != "94287082" {
		t.Fatalf("RFC 6238 SHA1 vector mismatch at t=59: got %q err=%v", codeSHA1, err)
	}

	guard := NewTOTPReplayGuard()
	step, err := VerifyTOTP("factor-1", seedBase32, codeSHA1, t59, TOTPOptions{Digits: 8, Period: 30, Algorithm: "SHA1"}, guard)
	if err != nil || step != 1 {
		t.Fatalf("valid TOTP rejected: step=%d err=%v", step, err)
	}
	// Exact same code within same/next step must be refused by replay guard.
	if _, err := VerifyTOTP("factor-1", seedBase32, codeSHA1, t59.Add(5*time.Second), TOTPOptions{Digits: 8, Period: 30, Algorithm: "SHA1"}, guard); !errors.Is(err, ErrTOTPReplayed) {
		t.Fatalf("replayed TOTP was not blocked: %v", err)
	}
	// Clock skew -1/+1 step still accepted for a newer step.
	t90 := time.Unix(90, 0).UTC()
	nextCode, err := GenerateTOTP(seedBase32, t90, TOTPOptions{Digits: 8, Period: 30, Algorithm: "SHA1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyTOTP("factor-1", seedBase32, nextCode, t59.Add(65*time.Second), TOTPOptions{Digits: 8, Period: 30, Algorithm: "SHA1"}, guard); err != nil {
		t.Fatalf("forward skew step failed: %v", err)
	}
}

func buildTestWebAuthnAssertion(
	t *testing.T,
	privES256 *ecdsa.PrivateKey,
	privEd ed25519.PrivateKey,
	rpID, origin, challenge string,
	flags byte,
	signCount uint32,
) (WebAuthnAssertion, []byte) {
	t.Helper()
	var coseMap map[int64]any
	if privES256 != nil {
		var xb, yb [32]byte
		privES256.PublicKey.X.FillBytes(xb[:])
		privES256.PublicKey.Y.FillBytes(yb[:])
		coseMap = map[int64]any{1: int64(2), 3: int64(-7), -1: int64(1), -2: xb[:], -3: yb[:]}
	} else {
		pub := privEd.Public().(ed25519.PublicKey)
		coseMap = map[int64]any{1: int64(1), 3: int64(-8), -1: int64(6), -2: []byte(pub)}
	}
	coseBytes, err := cbor.Marshal(coseMap)
	if err != nil {
		t.Fatal(err)
	}

	cdBytes, _ := json.Marshal(map[string]any{
		"type":        "webauthn.get",
		"challenge":   challenge,
		"origin":      origin,
		"crossOrigin": false,
	})
	authData := make([]byte, 37)
	rpHash := sha256.Sum256([]byte(rpID))
	copy(authData[:32], rpHash[:])
	authData[32] = flags
	binary.BigEndian.PutUint32(authData[33:37], signCount)

	cdHash := sha256.Sum256(cdBytes)
	msg := append(append([]byte(nil), authData...), cdHash[:]...)
	var sig []byte
	if privES256 != nil {
		digest := sha256.Sum256(msg)
		sig, err = ecdsa.SignASN1(rand.Reader, privES256, digest[:])
		if err != nil {
			t.Fatal(err)
		}
	} else {
		sig = ed25519.Sign(privEd, msg)
	}
	return WebAuthnAssertion{
		ClientDataJSON:    cdBytes,
		AuthenticatorData: authData,
		Signature:         sig,
	}, coseBytes
}

func TestWebAuthnPasskeyRPIDOriginAndRollbackChecks(t *testing.T) {
	privEC, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	_, privEd, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	assertionEC, coseEC := buildTestWebAuthnAssertion(t, privEC, nil, "localhost", "https://localhost:3100", "chal-abc-123", 0x05, 4)
	expEC := WebAuthnExpected{
		RPID:                    "localhost",
		AllowedOrigins:          []string{"https://localhost:3100"},
		Challenge:               "chal-abc-123",
		COSEPublicKey:           coseEC,
		PreviousSignCount:       3,
		RequireUserVerification: true,
	}
	newCount, err := VerifyPasskeyAssertion(assertionEC, expEC)
	if err != nil || newCount != 4 {
		t.Fatalf("ES256 passkey failed: count=%d err=%v", newCount, err)
	}

	// Cloned/rolled-back signCount must fail with ErrSignCountRollback.
	expRollback := expEC
	expRollback.PreviousSignCount = 4
	if _, err := VerifyPasskeyAssertion(assertionEC, expRollback); !errors.Is(err, ErrSignCountRollback) {
		t.Fatalf("expected ErrSignCountRollback, got %v", err)
	}

	// Wrong origin & wrong RP-ID must fail.
	expBadOrigin := expEC
	expBadOrigin.AllowedOrigins = []string{"https://evil.example"}
	if _, err := VerifyPasskeyAssertion(assertionEC, expBadOrigin); !errors.Is(err, ErrInvalidAssertion) {
		t.Fatalf("wrong origin accepted: %v", err)
	}
	expBadRP := expEC
	expBadRP.RPID = "evil.example"
	if _, err := VerifyPasskeyAssertion(assertionEC, expBadRP); !errors.Is(err, ErrInvalidAssertion) {
		t.Fatalf("wrong RP-ID accepted: %v", err)
	}

	// Ed25519 COSE EdDSA key also supported cleanly.
	assertionEd, coseEd := buildTestWebAuthnAssertion(t, nil, privEd, "127.0.0.1", "http://127.0.0.1:3100", "chal-ed", 0x05, 1)
	if _, err := VerifyPasskeyAssertion(assertionEd, WebAuthnExpected{
		RPID:                    "127.0.0.1",
		AllowedOrigins:          []string{"http://127.0.0.1:3100"},
		Challenge:               "chal-ed",
		COSEPublicKey:           coseEd,
		RequireUserVerification: true,
	}); err != nil {
		t.Fatalf("EdDSA passkey failed: %v", err)
	}
}

func TestOIDCPKCENonceAndLegacyUpgradeContinuityWithErpcore(t *testing.T) {
	now := time.Date(2026, 11, 25, 3, 30, 0, 0, time.UTC)
	pkce, err := GeneratePKCE()
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyPKCE(pkce.Verifier, pkce.Challenge, "plain"); !errors.Is(err, ErrPKCEDowngrade) {
		t.Fatalf("expected ErrPKCEDowngrade, got %v", err)
	}

	privES, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hsKey := make([]byte, 32)
	_, _ = rand.Read(hsKey)

	legacyPass := "legacy-user-password-99!"
	legacyBcrypt, err := bcrypt.GenerateFromPassword([]byte(legacyPass), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	seedBytes := []byte("legacytotpseed123456")
	totpSeed := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(seedBytes)

	const (
		userID   = "11111111-1111-4111-8111-111111111111"
		orgID    = "22222222-2222-4222-8222-222222222222"
		factorID = "33333333-3333-4333-8333-333333333333"
	)

	store := &memAuthStore{
		users: map[string]UserRecord{
			userID: {ID: userID, Email: "owner@obserp.local", EncryptedPass: string(legacyBcrypt)},
		},
		sessions: make(map[string]SessionRecord),
		factors: map[string][]MFAFactorRecord{
			userID: {{ID: factorID, UserID: userID, FactorType: "totp", Status: "verified", TOTPSeed: totpSeed}},
		},
		identities: map[string]IdentityRecord{
			userID + ":google": {ID: "id-1", UserID: userID, Provider: "google", Email: "owner@obserp.local", EmailVerified: true},
		},
	}

	oidcStore := NewOIDCStateStore()
	svc, err := NewService(ServiceConfig{
		Store:      store,
		HS256Key:   hsKey,
		ES256Key:   privES,
		ES256KeyID: "k-upgrade",
		OIDCStates: oidcStore,
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Legacy user signs in with existing Supabase bcrypt password -> gets aal1 with NeedsMFA=true.
	res1, err := svc.SignInPassword(context.Background(), "owner@obserp.local", legacyPass)
	if err != nil || !res1.NeedsMFA || res1.Session.AAL != erpwire.AAL1 {
		t.Fatalf("SignInPassword failed: %+v err=%v", res1, err)
	}

	// 2. User completes TOTP step-up on existing verified factor -> elevates to aal2.
	otp, err := GenerateTOTP(totpSeed, now, TOTPOptions{})
	if err != nil {
		t.Fatal(err)
	}
	res2, err := svc.StepUpTOTP(context.Background(), res1.Session.ID, factorID, otp, TOTPOptions{})
	if err != nil || res2.Session.AAL != erpwire.AAL2 {
		t.Fatalf("StepUpTOTP failed: %+v err=%v", res2, err)
	}

	// 3. Existing erpcore.NewAuthenticator verifies the nativeauth ES256 token directly (0 HTTP hops!).
	auth, err := erpcore.NewAuthenticator(erpcore.AuthConfig{
		CookieName:      "sb-obserp",
		Now:             func() time.Time { return now },
		ECDSAPublicKeys: map[string]*ecdsa.PublicKey{"k-upgrade": &privES.PublicKey},
	})
	if err != nil {
		t.Fatal(err)
	}
	verified, err := auth.VerifyToken(context.Background(), res2.AccessToken)
	if err != nil || verified.UserID != userID || verified.SessionID != res2.Session.ID || verified.Assurance != erpwire.AAL2 {
		t.Fatalf("erpcore rejected nativeauth JWT: %+v err=%v", verified, err)
	}

	// 4. OIDC single-use state + PKCE S256 + ID Token + replay blocking.
	st, err := oidcStore.Issue(orgID, pkce.Challenge, 5*time.Minute, now)
	if err != nil {
		t.Fatal(err)
	}
	idpKey := make([]byte, 32)
	_, _ = rand.Read(idpKey)
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	pay, _ := json.Marshal(map[string]any{
		"sub":            "google-sub-1",
		"iss":            "https://accounts.google.com",
		"aud":            "obserp-desktop",
		"nonce":          st.Nonce,
		"email":          "owner@obserp.local",
		"email_verified": true,
		"nbf":            now.Unix(),
		"exp":            now.Add(10 * time.Minute).Unix(),
	})
	sigInput := hdr + "." + base64.RawURLEncoding.EncodeToString(pay)
	idTok := signHS256Test(idpKey, sigInput)

	oidcRes, err := svc.CompleteOIDCSignIn(context.Background(), st.State, pkce.Verifier, idTok, OIDCVerifyConfig{
		Issuer:   "https://accounts.google.com",
		Audience: "obserp-desktop",
		HMACKey:  idpKey,
	})
	if err != nil || oidcRes.User.ID != userID {
		t.Fatalf("OIDC sign-in failed: %v", err)
	}
	// Replay same OIDC state fails closed.
	if _, err := svc.CompleteOIDCSignIn(context.Background(), st.State, pkce.Verifier, idTok, OIDCVerifyConfig{
		Issuer:   "https://accounts.google.com",
		Audience: "obserp-desktop",
		HMACKey:  idpKey,
	}); !errors.Is(err, ErrStateNotFoundOrReplayed) {
		t.Fatalf("replayed OIDC state accepted: %v", err)
	}
	// Test RevokeSession blocks subsequent StepUpTOTP on revoked session.
	if err := svc.RevokeSession(context.Background(), res1.Session.ID); err != nil {
		t.Fatalf("RevokeSession failed: %v", err)
	}
	otp2, _ := GenerateTOTP(totpSeed, now.Add(30*time.Second), TOTPOptions{})
	if _, err := svc.StepUpTOTP(context.Background(), res1.Session.ID, factorID, otp2, TOTPOptions{}); !errors.Is(err, ErrSessionRevoked) {
		t.Fatalf("revoked session allowed step-up: %v", err)
	}
}

func signHS256Test(key []byte, input string) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte(input))
	return input + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
