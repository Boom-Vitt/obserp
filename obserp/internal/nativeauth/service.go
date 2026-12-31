package nativeauth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
)

var (
	// ErrUserBanned rejects sign-in for banned accounts (auth.users.banned_until).
	ErrUserBanned = errors.New("nativeauth: user account is suspended")
	// ErrSessionRevoked rejects revoked or expired auth.sessions records.
	ErrSessionRevoked = errors.New("nativeauth: session is revoked or expired")
	// ErrFactorNotFound rejects missing or unverified auth.mfa_factors records.
	ErrFactorNotFound = errors.New("nativeauth: verified MFA factor not found")
)

// GuestMFA is retained solely to reject legacy requests.
const GuestMFA = "exempt_demo_guest"

// UserRecord mirrors auth.users fields needed for upgrade continuity.
type UserRecord struct {
	MustChangePassword bool
	MFAMode            string
	PendingWorkspace   string `json:"-"` // server-owned first-signup intent, cleared after admission
	ID                 string
	Email              string
	EncryptedPass      string
	BannedUntil        *time.Time
}

// SessionRecord mirrors auth.sessions rows consumed by public.session_context.
type SessionRecord struct {
	ID        string
	UserID    string
	AAL       erpwire.Assurance
	NotAfter  *time.Time
	RevokedAt *time.Time
}

// IdentityRecord mirrors auth.identities rows linked to an existing auth.users account.
type IdentityRecord struct {
	ID            string
	UserID        string
	Provider      string
	Email         string
	EmailVerified bool
}

// MFAFactorRecord mirrors auth.mfa_factors rows for TOTP and WebAuthn passkeys.
type MFAFactorRecord struct {
	ID            string
	UserID        string
	FactorType    string // "totp" or "webauthn"
	Status        string // "verified" or "unverified"
	TOTPSeed      string
	COSEPublicKey []byte
	SignCount     uint32
}

// AuthStore abstracts persistence over PostgreSQL auth.users, auth.sessions, auth.identities, and auth.mfa_factors.
type AuthStore interface {
	GetUserByEmail(ctx context.Context, email string) (UserRecord, error)
	GetUserByID(ctx context.Context, userID string) (UserRecord, error)
	GetSession(ctx context.Context, sessionID string) (SessionRecord, error)
	CreateSession(ctx context.Context, sess SessionRecord) error
	UpdateSessionAAL(ctx context.Context, sessionID string, aal erpwire.Assurance) error
	RevokeSession(ctx context.Context, sessionID string, at time.Time) error
	ListVerifiedFactors(ctx context.Context, userID string) ([]MFAFactorRecord, error)
	UpdateWebAuthnSignCount(ctx context.Context, factorID string, signCount uint32) error
	GetVerifiedEmailIdentity(ctx context.Context, userID, provider string) (IdentityRecord, error)
}

// ServiceConfig configures local JWT signing and timing policies for nativeauth.Service.
type ServiceConfig struct {
	Store       AuthStore
	HS256Key    []byte
	ES256Key    *ecdsa.PrivateKey
	ES256KeyID  string
	AccessTTL   time.Duration
	ReplayGuard *TOTPReplayGuard
	OIDCStates  *OIDCStateStore
	Now         func() time.Time
}

// Service provides password, TOTP step-up, WebAuthn step-up, OIDC sign-in, and JWT minting
// without Supabase GoTrue runtime processes.
type Service struct {
	store     AuthStore
	hs256Key  []byte
	es256Key  *ecdsa.PrivateKey
	es256KID  string
	accessTTL time.Duration
	replay    *TOTPReplayGuard
	oidcState *OIDCStateStore
	now       func() time.Time
	refresh   refreshState
}

// NewService validates signing material and initializes a Service.
func NewService(cfg ServiceConfig) (*Service, error) {
	if cfg.Store == nil {
		return nil, errors.New("nativeauth: store is required")
	}
	if len(cfg.HS256Key) == 0 && cfg.ES256Key == nil {
		return nil, errors.New("nativeauth: HS256Key or ES256Key is required")
	}
	if len(cfg.HS256Key) > 0 && len(cfg.HS256Key) < 32 {
		return nil, errors.New("nativeauth: HS256 signing key must be at least 32 bytes")
	}
	if cfg.ES256Key != nil && (cfg.ES256Key.Curve != elliptic.P256() || strings.TrimSpace(cfg.ES256KeyID) == "") {
		return nil, errors.New("nativeauth: ES256Key requires P-256 curve and non-empty ES256KeyID")
	}
	ttl := cfg.AccessTTL
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	replay := cfg.ReplayGuard
	if replay == nil {
		replay = NewTOTPReplayGuard()
	}
	oidcState := cfg.OIDCStates
	if oidcState == nil {
		oidcState = NewOIDCStateStore()
	}
	clock := cfg.Now
	if clock == nil {
		clock = time.Now
	}
	return &Service{
		store:     cfg.Store,
		hs256Key:  append([]byte(nil), cfg.HS256Key...),
		es256Key:  cfg.ES256Key,
		es256KID:  cfg.ES256KeyID,
		accessTTL: ttl,
		replay:    replay,
		oidcState: oidcState,
		now:       clock,
	}, nil
}

// AuthResult contains the minted JWT, existing or newly created SessionRecord, and UserRecord.
type AuthResult struct {
	AccessToken string
	Session     SessionRecord
	User        UserRecord
	NeedsMFA    bool
	// RecoveryCodes are shown once, in the response that completes enrollment; only hashes are stored.
	RecoveryCodes []string
	// RecoveryCodesLeft is set after a recovery code was spent.
	RecoveryCodesLeft *int
}

// SignInPassword authenticates an existing auth.users row by email+password and issues an aal1 session
// (requiring step-up to aal2 whenever verified MFA factors exist).
func (s *Service) SignInPassword(ctx context.Context, email, plainPassword string) (AuthResult, error) {
	now := s.now()
	user, err := s.store.GetUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		return AuthResult{}, identityLookupError(err, ErrInvalidCredentials)
	}
	if user.BannedUntil != nil && now.Before(*user.BannedUntil) {
		return AuthResult{}, ErrUserBanned
	}
	ok, err := VerifyPassword(plainPassword, user.EncryptedPass)
	if err != nil || !ok {
		return AuthResult{}, ErrInvalidCredentials
	}
	factors, err := s.store.ListVerifiedFactors(ctx, user.ID)
	if err != nil {
		return AuthResult{}, err
	}
	exp := now.Add(24 * time.Hour)
	sess := SessionRecord{
		ID:       uuid.NewString(),
		UserID:   user.ID,
		AAL:      erpwire.AAL1,
		NotAfter: &exp,
	}
	if err := s.store.CreateSession(ctx, sess); err != nil {
		return AuthResult{}, err
	}
	jwtStr, err := s.MintAccessJWT(user, sess)
	if err != nil {
		return AuthResult{}, err
	}
	return AuthResult{
		AccessToken: jwtStr,
		Session:     sess,
		User:        user,
		NeedsMFA:    len(factors) > 0,
	}, nil
}

// StepUpTOTP validates a verified TOTP factor (with replay blocking) and upgrades sessionID to aal2.
func (s *Service) StepUpTOTP(ctx context.Context, sessionID, factorID, code string, opts TOTPOptions) (AuthResult, error) {
	now := s.now()
	user, sess, factor, err := s.loadVerifiedFactor(ctx, sessionID, factorID, "totp", now)
	if err != nil {
		return AuthResult{}, err
	}
	if _, err := VerifyTOTP(factor.ID, factor.TOTPSeed, code, now, opts, s.replay); err != nil {
		return AuthResult{}, err
	}
	if err := s.store.UpdateSessionAAL(ctx, sess.ID, erpwire.AAL2); err != nil {
		return AuthResult{}, err
	}
	sess.AAL = erpwire.AAL2
	jwtStr, err := s.MintAccessJWT(user, sess)
	if err != nil {
		return AuthResult{}, err
	}
	return AuthResult{AccessToken: jwtStr, Session: sess, User: user}, nil
}

// StepUpPasskey validates a WebAuthn assertion (RP-ID, origin, challenge, signCount) and upgrades sessionID to aal2.
func (s *Service) StepUpPasskey(ctx context.Context, sessionID, factorID string, assertion WebAuthnAssertion, expected WebAuthnExpected) (AuthResult, error) {
	now := s.now()
	user, sess, factor, err := s.loadVerifiedFactor(ctx, sessionID, factorID, "webauthn", now)
	if err != nil {
		return AuthResult{}, err
	}
	expected.COSEPublicKey = factor.COSEPublicKey
	expected.PreviousSignCount = factor.SignCount
	newCount, err := VerifyPasskeyAssertion(assertion, expected)
	if err != nil {
		return AuthResult{}, err
	}
	if err := s.store.UpdateWebAuthnSignCount(ctx, factor.ID, newCount); err != nil {
		return AuthResult{}, err
	}
	if err := s.store.UpdateSessionAAL(ctx, sess.ID, erpwire.AAL2); err != nil {
		return AuthResult{}, err
	}
	sess.AAL = erpwire.AAL2
	jwtStr, err := s.MintAccessJWT(user, sess)
	if err != nil {
		return AuthResult{}, err
	}
	return AuthResult{AccessToken: jwtStr, Session: sess, User: user}, nil
}

// CompleteOIDCSignIn validates single-use OIDC state/PKCE/nonce + ID token and checks verified identity parity.
func (s *Service) CompleteOIDCSignIn(ctx context.Context, state, pkceVerifier, idToken string, cfg OIDCVerifyConfig) (AuthResult, error) {
	now := s.now()
	st, err := s.oidcState.Consume(state, pkceVerifier, now)
	if err != nil {
		return AuthResult{}, err
	}
	cfg.ExpectedNonce = st.Nonce
	claims, err := VerifyIDToken(idToken, cfg, now)
	if err != nil {
		return AuthResult{}, err
	}
	user, err := s.store.GetUserByEmail(ctx, claims.Email)
	if err != nil {
		return AuthResult{}, ErrInvalidCredentials
	}
	if user.BannedUntil != nil && now.Before(*user.BannedUntil) {
		return AuthResult{}, ErrUserBanned
	}
	idRec, err := s.store.GetVerifiedEmailIdentity(ctx, user.ID, "google")
	if err == nil {
		if !idRec.EmailVerified || strings.ToLower(strings.TrimSpace(idRec.Email)) != strings.ToLower(strings.TrimSpace(user.Email)) {
			return AuthResult{}, ErrInvalidIDToken
		}
	}
	factors, err := s.store.ListVerifiedFactors(ctx, user.ID)
	if err != nil {
		return AuthResult{}, err
	}
	exp := now.Add(24 * time.Hour)
	sess := SessionRecord{
		ID:       uuid.NewString(),
		UserID:   user.ID,
		AAL:      erpwire.AAL1,
		NotAfter: &exp,
	}
	if err := s.store.CreateSession(ctx, sess); err != nil {
		return AuthResult{}, err
	}
	jwtStr, err := s.MintAccessJWT(user, sess)
	if err != nil {
		return AuthResult{}, err
	}
	return AuthResult{
		AccessToken: jwtStr,
		Session:     sess,
		User:        user,
		NeedsMFA:    len(factors) > 0,
	}, nil
}

// RevokeSession marks sessionID revoked at current service clock time.
func (s *Service) RevokeSession(ctx context.Context, sessionID string) error {
	if strings.TrimSpace(sessionID) == "" {
		return ErrSessionRevoked
	}
	return s.store.RevokeSession(ctx, sessionID, s.now().UTC())
}

// MintAccessJWT produces a signed access JWT matching public.session_context and erpcore.Authenticator claims.
func (s *Service) MintAccessJWT(user UserRecord, sess SessionRecord) (string, error) {
	now := s.now().UTC()
	payload := struct {
		SessionID string            `json:"session_id"`
		Subject   string            `json:"sub"`
		Role      string            `json:"role"`
		Email     string            `json:"email"`
		Assurance erpwire.Assurance `json:"aal"`
		NotBefore int64             `json:"nbf"`
		Expires   int64             `json:"exp"`
	}{
		SessionID: sess.ID,
		Subject:   user.ID,
		Role:      "authenticated",
		Email:     user.Email,
		Assurance: sess.AAL,
		NotBefore: now.Unix(),
		Expires:   now.Add(s.accessTTL).Unix(),
	}
	pb, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}

	if s.es256Key != nil {
		hb, _ := json.Marshal(map[string]string{"alg": "ES256", "typ": "JWT", "kid": s.es256KID})
		input := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(pb)
		digest := sha256.Sum256([]byte(input))
		r, sigS, err := ecdsa.Sign(rand.Reader, s.es256Key, digest[:])
		if err != nil {
			return "", err
		}
		sig := make([]byte, 64)
		r.FillBytes(sig[:32])
		sigS.FillBytes(sig[32:])
		return input + "." + base64.RawURLEncoding.EncodeToString(sig), nil
	}

	hb, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	input := base64.RawURLEncoding.EncodeToString(hb) + "." + base64.RawURLEncoding.EncodeToString(pb)
	mac := hmac.New(sha256.New, s.hs256Key)
	_, _ = mac.Write([]byte(input))
	return input + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

// A missing record is a definitive denial. A store outage leaves credentials usable.
func identityLookupError(err, missing error) error {
	if errors.Is(err, missing) {
		return missing
	}
	return errors.Join(erpwire.ErrAuthUnavailable, err)
}

func (s *Service) loadVerifiedFactor(
	ctx context.Context,
	sessionID, factorID, wantType string,
	now time.Time,
) (UserRecord, SessionRecord, MFAFactorRecord, error) {
	sess, err := s.store.GetSession(ctx, sessionID)
	if err != nil {
		return UserRecord{}, SessionRecord{}, MFAFactorRecord{}, identityLookupError(err, ErrSessionRevoked)
	}
	if sess.RevokedAt != nil || (sess.NotAfter != nil && !now.Before(*sess.NotAfter)) {
		return UserRecord{}, SessionRecord{}, MFAFactorRecord{}, ErrSessionRevoked
	}
	user, err := s.store.GetUserByID(ctx, sess.UserID)
	if err != nil {
		return UserRecord{}, SessionRecord{}, MFAFactorRecord{}, identityLookupError(err, ErrInvalidCredentials)
	}
	if user.BannedUntil != nil && now.Before(*user.BannedUntil) {
		return UserRecord{}, SessionRecord{}, MFAFactorRecord{}, ErrUserBanned
	}
	factors, err := s.store.ListVerifiedFactors(ctx, user.ID)
	if err != nil {
		return UserRecord{}, SessionRecord{}, MFAFactorRecord{}, err
	}
	for _, f := range factors {
		if f.ID == factorID && f.FactorType == wantType && f.Status == "verified" {
			return user, sess, f, nil
		}
	}
	return UserRecord{}, SessionRecord{}, MFAFactorRecord{}, ErrFactorNotFound
}

// PasswordStore is optional on legacy sign-in adapters. The expected hash makes
// a change conditional on the credential still being the one just verified.
type PasswordStore interface {
	// Commit the new hash and revoke sibling sessions and refresh tokens atomically.
	UpdateUserPasswordAndClearMustChange(ctx context.Context, userID, expectedHash, newHash, keepSessionID string) error
	RedeemInvite(context.Context, string, string) (string, error)
}

func InviteDigest(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func (s *Service) ChangePassword(ctx context.Context, sessionID, userID, current, next string) error {
	store, ok := s.store.(PasswordStore)
	if !ok {
		return erpwire.ErrAuthUnavailable
	}
	sess, err := s.store.GetSession(ctx, sessionID)
	if err != nil || sess.UserID != userID || sess.RevokedAt != nil || sess.NotAfter != nil && !s.now().Before(*sess.NotAfter) {
		return ErrSessionRevoked
	}
	user, err := s.store.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if user.BannedUntil != nil && s.now().Before(*user.BannedUntil) {
		return ErrUserBanned
	}
	if !user.MustChangePassword || current != "" {
		if valid, err := VerifyPassword(current, user.EncryptedPass); err != nil || !valid {
			return ErrInvalidCredentials
		}
	}
	if same, _ := VerifyPassword(next, user.EncryptedPass); same {
		return erpwire.ErrBadArguments
	}
	hash, err := HashPasswordArgon2id(next)
	if err != nil {
		return err
	}
	return store.UpdateUserPasswordAndClearMustChange(ctx, userID, user.EncryptedPass, hash, sessionID)
}

func (s *Service) RedeemInvite(ctx context.Context, token, password string) (string, error) {
	store, ok := s.store.(PasswordStore)
	if !ok {
		return "", erpwire.ErrAuthUnavailable
	}
	hash, err := HashPasswordArgon2id(password)
	if err != nil {
		return "", err
	}
	return store.RedeemInvite(ctx, InviteDigest(token), hash)
}
