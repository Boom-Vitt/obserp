package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/jackc/pgx/v5"
)

type webAuthnChallenge struct {
	Challenge string
	ExpiresAt time.Time
}

type oidcPending struct {
	Verifier  string
	ExpiresAt time.Time
}

type signupCapableStore interface {
	IsSignupOpen(ctx context.Context) (bool, error)
	CreateUser(ctx context.Context, email, encryptedPassword, segment, orgName string) (nativeauth.UserRecord, error)
	FinishSignup(ctx context.Context, userID string) error
	InstallFirstTOTP(ctx context.Context, userID, sessionID, factorID, seed string, recoveryHashes []string, now time.Time) error
	TOTPRequired(ctx context.Context) (bool, error)
}

type authHandlerConfig struct {
	ResolveActor       rpcutil.ActorResolver
	CustomSession      func(context.Context, erpwire.Actor, map[string]any) error
	SessionInboxAccess func(context.Context, string, erpwire.Actor) bool
	Svc                *nativeauth.Service
	Store              nativeauth.AuthStore
	Vault              *kernel.CookieVault
	OIDCStates         *nativeauth.OIDCStateStore
	OIDCVerify         *nativeauth.OIDCVerifyConfig
	OIDCAuthURL        string
	OIDCClientID       string
	OIDCTokenExchange  func(ctx context.Context, code, pkceVerifier, redirectURI string) (string, error)
	BindHost           func(rawHost string) (string, bool)
	ResolveOrg         func(ctx context.Context, accessToken, preferredOrgID string) string
	ResolveOrgInfo     func(ctx context.Context, accessToken, preferredOrgID string) (string, string)
	ResolveRole        func(ctx context.Context, accessToken, preferredOrgID string) erpwire.Role
	ResolveInboxAccess func(ctx context.Context, accessToken, sessionID, preferredOrgID string) bool
	ProvisionWorkspace func(ctx context.Context, userID, email, sessionID, aal, orgName string) (string, error)
	HTTPS              bool
	AccessTTL          time.Duration
	Now                func() time.Time
	SurfaceMode        string
	SignupClosed       bool // OBSERP_ALLOW_SIGNUP=0
	Hospital           bool // OBSERP_HOSPITAL=1
}

type authHandlers struct {
	resolveActor       rpcutil.ActorResolver
	customSession      func(context.Context, erpwire.Actor, map[string]any) error
	sessionInboxAccess func(context.Context, string, erpwire.Actor) bool
	svc                *nativeauth.Service
	store              nativeauth.AuthStore
	vault              *kernel.CookieVault
	oidcStates         *nativeauth.OIDCStateStore
	oidcVerify         *nativeauth.OIDCVerifyConfig
	oidcAuthURL        string
	oidcClientID       string
	oidcTokenExchange  func(ctx context.Context, code, pkceVerifier, redirectURI string) (string, error)
	bindHost           func(rawHost string) (string, bool)
	resolveOrg         func(ctx context.Context, accessToken, preferredOrgID string) string
	resolveOrgInfo     func(ctx context.Context, accessToken, preferredOrgID string) (string, string)
	resolveRole        func(ctx context.Context, accessToken, preferredOrgID string) erpwire.Role
	resolveInboxAccess func(ctx context.Context, accessToken, sessionID, preferredOrgID string) bool
	provisionWorkspace func(ctx context.Context, userID, email, sessionID, aal, orgName string) (string, error)
	https              bool
	accessTTL          time.Duration
	now                func() time.Time
	surfaceMode        string
	signupClosed       bool
	hospital           bool
	passwords          *bundle.PasswordLimiter
	recordLogin        func(event, identity, scope, ip string)

	mu            sync.Mutex
	webauthnChals map[string]webAuthnChallenge
	oidcVerifiers map[string]oidcPending
	enrollments   map[string]ownerEnrollment
	failures      map[string]secondStepFailures
}

func newAuthHandlers(cfg authHandlerConfig) (*authHandlers, error) {
	if cfg.Svc == nil || cfg.Store == nil || cfg.Vault == nil {
		return nil, errors.New("obserpd: auth handler requires service, store, and cookie vault")
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	ttl := cfg.AccessTTL
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	bindHost := cfg.BindHost
	if bindHost == nil {
		bindHost = func(raw string) (string, bool) {
			trimmed := strings.ToLower(strings.TrimSpace(raw))
			return trimmed, trimmed != ""
		}
	}
	oidcStates := cfg.OIDCStates
	if oidcStates == nil {
		oidcStates = nativeauth.NewOIDCStateStore()
	}
	// Only the configured store may receive lookup data. Do not open a
	// bundle database for a fixture, a phone or a different profile.
	var auditQuery loginAuditQuery
	if pg, ok := cfg.Store.(*PGAuthStore); ok && pg.pool != nil {
		auditQuery = pg.pool.QueryRow
	}
	return &authHandlers{
		resolveActor:       cfg.ResolveActor,
		sessionInboxAccess: cfg.SessionInboxAccess,
		customSession:      cfg.CustomSession,
		svc:                cfg.Svc,
		store:              cfg.Store,
		vault:              cfg.Vault,
		oidcStates:         oidcStates,
		oidcVerify:         cfg.OIDCVerify,
		oidcAuthURL:        strings.TrimSpace(cfg.OIDCAuthURL),
		oidcClientID:       strings.TrimSpace(cfg.OIDCClientID),
		oidcTokenExchange:  cfg.OIDCTokenExchange,
		bindHost:           bindHost,
		resolveOrg:         cfg.ResolveOrg,
		resolveOrgInfo:     cfg.ResolveOrgInfo,
		resolveRole:        cfg.ResolveRole,
		resolveInboxAccess: cfg.ResolveInboxAccess,
		provisionWorkspace: cfg.ProvisionWorkspace,
		https:              cfg.HTTPS,
		accessTTL:          ttl,
		now:                nowFn,
		surfaceMode:        cmp.Or(cfg.SurfaceMode, "full"),
		signupClosed:       cfg.SignupClosed,
		hospital:           cfg.Hospital,
		passwords:          bundle.NewPasswordLimiter(nowFn),
		recordLogin:        loginRecorder(auditQuery),
		webauthnChals:      make(map[string]webAuthnChallenge),
		oidcVerifiers:      make(map[string]oidcPending),
		enrollments:        make(map[string]ownerEnrollment),
		failures:           make(map[string]secondStepFailures),
	}, nil
}

func (h *authHandlers) registerRoutes(routes map[string]http.Handler) {
	routes["/api/auth/login"] = http.HandlerFunc(h.handleLogin)
	routes["/api/auth/change-password"] = http.HandlerFunc(h.handleChangePassword)
	routes["/api/auth/invite/redeem"] = http.HandlerFunc(h.handleRedeemInvite)
	routes["/api/auth/logout"] = http.HandlerFunc(h.handleLogout)
	routes["/api/auth/session"] = http.HandlerFunc(h.handleSession)
	routes["/api/auth/signup-status"] = http.HandlerFunc(h.handleSignupStatus)
	routes["/api/auth/signup"] = http.HandlerFunc(h.handleSignup)
	routes["/api/auth/mfa/totp"] = http.HandlerFunc(h.handleMFATOTP)
	routes[ownerEnrollmentPath] = http.HandlerFunc(h.handleOwnerEnrollment)
	routes["/api/auth/mfa/recovery"] = http.HandlerFunc(h.handleMFARecovery)
	routes["/api/auth/mfa/webauthn"] = http.HandlerFunc(h.handleMFAWebAuthn)
	routes["/api/auth/oidc/start"] = http.HandlerFunc(h.handleOIDCStart)
	routes["/api/auth/oidc/callback"] = http.HandlerFunc(h.handleOIDCCallback)
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type loginAuditQuery func(context.Context, string, ...any) pgx.Row

func loginRecorder(query loginAuditQuery) func(event, identity, scope, ip string) {
	return func(event, identity, scope, ip string) {
		if query != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			// Check before passing lookup values to avoid failed-statement logs
			// containing parameters when the database role lacks permission.
			const permission = "select pg_catalog.has_function_privilege('public.record_login_event(text,text,text,text,text)', 'EXECUTE')"
			const record = "select public.record_login_event($1,$2,$3,$4,null) is not null"
			var allowed, stored bool
			if query(ctx, permission).Scan(&allowed) == nil && allowed &&
				query(ctx, record, event, identity, scope, ip).Scan(&stored) == nil && stored {
				return
			}
		}
		// Restricted database roles cannot always execute record_login_event.
		// Neither request metadata nor a database error belongs in the fallback.
		log.Printf("obserpd auth: event=%s scope=%s audit=log_only", event, scope)
	}
}

// Both sign-in and changing the current password verify the same credential.
// Charge only the verifier outcome, not a later MFA, vault, or workspace error.
func (h *authHandlers) checkPassword(w http.ResponseWriter, r *http.Request, email string, verify func() error) bool {
	identity := "email:" + strings.ToLower(strings.TrimSpace(email))
	// The native listener has no authenticated forwarding header.
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := "unknown"
	if peer := net.ParseIP(host); peer != nil {
		ip = peer.String()
	}
	finish, retry, lockouts := h.passwords.Begin(identity, ip)
	if retry > 0 {
		for _, scope := range lockouts {
			h.recordLogin("lockout", identity, scope, ip)
		}
		writeTooManyAttempts(w, (retry + time.Second - 1).Truncate(time.Second))
		return false
	}
	status := http.StatusInternalServerError
	defer func() { finish(status) }()
	err := verify()
	switch {
	case err == nil:
		status = http.StatusOK
		return true
	case errors.Is(err, nativeauth.ErrInvalidCredentials), errors.Is(err, nativeauth.ErrUserBanned):
		status = http.StatusUnauthorized
		h.recordLogin("sign_in_failed", identity, "account", ip)
		h.writeAuthError(w, nativeauth.ErrInvalidCredentials)
	case errors.Is(err, erpwire.ErrBadArguments):
		rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "password_unchanged"})
	case errors.Is(err, erpwire.ErrAuthUnavailable), errors.Is(err, nativeauth.ErrSessionRevoked):
		h.writeAuthError(w, err)
	default:
		log.Printf("obserpd auth: password verification failed internally (%T)", err)
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "auth_error"})
	}
	return false
}

func (h *authHandlers) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	var req loginRequest
	if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if strings.TrimSpace(req.Email) == "" || req.Password == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "email_and_password_required"})
		return
	}
	var res nativeauth.AuthResult
	if !h.checkPassword(w, r, req.Email, func() error {
		var err error
		res, err = h.svc.SignInPassword(r.Context(), req.Email, req.Password)
		return err
	}) {
		return
	}
	if h.enrollInstead(w, r, res) {
		return
	}
	if res.User.PendingWorkspace != "" && !res.NeedsMFA {
		h.admitSignup(w, r, res, http.StatusOK)
		return
	}
	if err := h.writeVaultSession(w, r, res); err != nil {
		log.Printf("obserpd auth: session seal failed: %v", err)
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "session_seal_failed"})
		return
	}
}

// enrollInstead answers with an enrollment ticket, and no session, when the account owes a first factor.
func (h *authHandlers) enrollInstead(w http.ResponseWriter, r *http.Request, res nativeauth.AuthResult) bool {
	enroll, err := h.mustEnroll(r.Context(), res.NeedsMFA)
	if err != nil {
		h.writeAuthError(w, err)
		return true
	}
	if enroll {
		h.beginOwnerEnrollment(w, r, res)
	}
	return enroll
}

func (h *authHandlers) handleLogout(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	if sess, ok := kernel.SessionFromContext(r.Context()); ok && sess.SessionID != "" {
		_ = h.svc.RevokeSession(r.Context(), sess.SessionID)
	}
	if ticket, err := r.Cookie(enrollmentCookie); err == nil {
		h.mu.Lock()
		delete(h.enrollments, ticket.Value)
		h.mu.Unlock()
		h.clearEnrollmentCookie(w)
	}
	h.vault.ClearCookie(w)
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":            true,
		"authenticated": false,
	})
}

func (h *authHandlers) handleSession(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	sess, ok := kernel.SessionFromContext(r.Context())
	if !ok || sess.SessionID == "" || sess.UserID == "" {
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]any{
			"authenticated": false,
			"error":         "authentication_required",
		})
		return
	}
	now := h.now().UTC()
	liveSess, err := h.store.GetSession(r.Context(), sess.SessionID)
	if err != nil && !errors.Is(err, nativeauth.ErrSessionRevoked) {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	if err != nil || liveSess.UserID != sess.UserID || liveSess.RevokedAt != nil || (liveSess.NotAfter != nil && !now.Before(*liveSess.NotAfter)) {
		h.vault.ClearCookie(w)
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]any{
			"authenticated": false,
			"error":         "authentication_required",
		})
		return
	}
	user, err := h.store.GetUserByID(r.Context(), sess.UserID)
	if err != nil && !errors.Is(err, nativeauth.ErrInvalidCredentials) {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	if err != nil || (user.BannedUntil != nil && now.Before(*user.BannedUntil)) {
		h.vault.ClearCookie(w)
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]any{
			"authenticated": false,
			"error":         "authentication_required",
		})
		return
	}
	factors, err := h.store.ListVerifiedFactors(r.Context(), user.ID)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "session_lookup_failed"})
		return
	}
	// A session from before the policy applied to this account ends; signing in again leads to enrollment.
	if enroll, err := h.mustEnroll(r.Context(), len(factors) > 0); err != nil || enroll {
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "session_lookup_failed"})
			return
		}
		h.vault.ClearCookie(w)
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]any{"authenticated": false, "error": "enrollment_required"})
		return
	}
	needsMFA := len(factors) > 0 && liveSess.AAL != erpwire.AAL2
	var actor erpwire.Actor
	actorCtx := r.Context()
	inboxAccess := false
	if !needsMFA && !user.MustChangePassword && h.resolveActor != nil {
		ctx, resolved, err := h.resolveActor(r.WithContext(kernel.WithSession(r.Context(), sess)))
		switch {
		case errors.Is(err, erpcore.ErrNoWorkspace), errors.Is(err, erpwire.ErrForbidden):
			// A verified session without a usable membership has no access.
		case errors.Is(err, erpwire.ErrStepUpRequired):
			needsMFA = true
		case err != nil:
			rpcutil.WriteError(w, err)
			return
		case resolved.UserID() != user.ID:
			rpcutil.WriteError(w, erpwire.ErrIdentityChanged)
			return
		default:
			actor = resolved
			actorCtx = ctx
			if h.sessionInboxAccess != nil {
				inboxAccess = h.sessionInboxAccess(ctx, liveSess.ID, actor)
			}
		}
	}
	access := actor.Access()
	// KB navigation uses the management capabilities checked by handleKBManage, separate from module actions.
	for _, key := range []string{"kb:admin", "kb:audit", "kb:author", "kb:publish"} {
		if actor.HasPermission(key) {
			access.Permissions = append(access.Permissions, key)
		}
	}
	slices.Sort(access.Permissions)
	payload := map[string]any{
		"authenticated":         true,
		"user_id":               user.ID,
		"email":                 user.Email,
		"org_id":                actor.OrgID(),
		"org_name":              actor.OrgName(),
		"session_id":            liveSess.ID,
		"aal":                   string(liveSess.AAL),
		"needs_mfa":             needsMFA,
		"must_change_password":  user.MustChangePassword,
		"mfa_mode":              cmp.Or(user.MFAMode, "enroll_first_login"),
		"inbox_access":          inboxAccess,
		"roles":                 access.Roles,
		"permissions":           access.Permissions,
		"default_home":          access.DefaultHome,
		"allowed_sites":         access.AllowedSites,
		"allowed_departments":   access.AllowedDepartments,
		"approval_limit_satang": access.ApprovalLimitSatang,
		"surface_mode":          h.surfaceMode,
		"hospital":              h.hospital,
	}
	if actor.Role() != "" {
		payload["role"] = string(actor.Role())
		if h.customSession != nil {
			if err := h.customSession(actorCtx, actor, payload); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
		}
	}
	payload["operating_site"] = nil
	if access.OperatingSite != "" {
		payload["operating_site"] = access.OperatingSite
	}
	rpcutil.WriteJSON(w, http.StatusOK, payload)
}

func (h *authHandlers) publicSignupStore() (signupCapableStore, bool) {
	store, ok := h.store.(signupCapableStore)
	return store, ok && !h.signupClosed
}

func (h *authHandlers) handleSignupStatus(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	store, ok := h.publicSignupStore()
	if !ok {
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"open": false})
		return
	}
	open, err := store.IsSignupOpen(r.Context())
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "signup_status_failed"})
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"open": open})
}

type signupRequest struct {
	Email         string `json:"email"`
	Password      string `json:"password"`
	OrgName       string `json:"org_name"`
	WorkspaceName string `json:"workspace_name"`
	Segment       string `json:"segment"`
}

func validateSignupPassword(password string) string {
	if len(password) < 10 {
		return "Password must be at least 10 characters."
	}
	if len(password) > 128 {
		return "Password must be 128 characters or fewer."
	}
	var hasUpper, hasLower, hasDigit, hasSymbol bool
	for _, r := range password {
		switch {
		case unicode.IsUpper(r):
			hasUpper = true
		case unicode.IsLower(r):
			hasLower = true
		case unicode.IsDigit(r):
			hasDigit = true
		default:
			hasSymbol = true
		}
	}
	if !hasUpper || !hasLower {
		return "Password must include both uppercase and lowercase letters."
	}
	if !hasDigit {
		return "Password must include at least one number."
	}
	if !hasSymbol {
		return "Password must include at least one symbol."
	}
	return ""
}

func normalizeSignupSegment(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "individual", "personal", "freelance":
		return "individual"
	case "clinic", "medical", "healthcare":
		return "clinic"
	case "agency", "studio":
		return "agency"
	default:
		return "business"
	}
}

func (h *authHandlers) handleSignup(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	store, ok := h.publicSignupStore()
	if !ok {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "signup_closed", "message": "Public signup is closed. Ask an owner or admin for an invitation."})
		return
	}
	var req signupRequest
	if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	addr, err := mail.ParseAddress(strings.TrimSpace(req.Email))
	if err != nil || addr == nil || !strings.Contains(addr.Address, "@") {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_email", "message": "Enter a valid email address."})
		return
	}
	rawOrg := strings.TrimSpace(req.OrgName)
	if rawOrg == "" {
		rawOrg = strings.TrimSpace(req.WorkspaceName)
	}
	orgName, okOrg := rpcutil.CleanText(rawOrg, 100, false)
	if !okOrg || orgName == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_org_name", "message": "Company or workspace name is required (1-100 characters)."})
		return
	}
	if pwReason := validateSignupPassword(req.Password); pwReason != "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "weak_password", "message": pwReason})
		return
	}
	open, err := store.IsSignupOpen(r.Context())
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "signup_status_failed"})
		return
	}
	if !open {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "signup_closed", "message": "Public signup is closed. Ask an owner or admin for an invitation."})
		return
	}
	passHash, err := nativeauth.HashPasswordArgon2id(req.Password)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "auth_error"})
		return
	}
	segment := normalizeSignupSegment(req.Segment)
	user, err := store.CreateUser(r.Context(), addr.Address, passHash, segment, orgName)
	if err != nil {
		switch {
		case errors.Is(err, errSignupClosed):
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "signup_closed", "message": "Public signup is closed. Ask an owner or admin for an invitation."})
		case errors.Is(err, errEmailAlreadyExists):
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "email_already_exists", "message": "An account with this email already exists."})
		default:
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "signup_failed"})
		}
		return
	}

	res, err := h.svc.SignInPassword(r.Context(), user.Email, req.Password)
	if err != nil {
		h.writeAuthError(w, err)
		return
	}

	h.admitSignup(w, r, res, http.StatusCreated)
}

func (h *authHandlers) admitSignup(w http.ResponseWriter, r *http.Request, res nativeauth.AuthResult, status int) {
	orgName := res.User.PendingWorkspace
	store, ok := h.store.(signupCapableStore)
	if !ok || orgName == "" || h.provisionWorkspace == nil {
		rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "workspace_provision_failed"})
		return
	}
	orgID, err := h.provisionWorkspace(r.Context(), res.User.ID, res.User.Email, res.Session.ID, string(res.Session.AAL), orgName)
	if err != nil {
		msg := strings.ToLower(err.Error())
		switch {
		case strings.Contains(msg, "already has a workspace"), strings.Contains(msg, "first account"), strings.Contains(msg, "signup is closed"):
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "signup_closed", "message": "This installation already has a workspace. Ask an owner or admin for an invitation."})
		case strings.Contains(msg, "verified account session required") && res.Session.AAL == erpwire.AAL1 && !res.NeedsMFA:
			h.beginOwnerEnrollment(w, r, res)
		default:
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "workspace_provision_failed"})
		}
		return
	}
	if err := store.FinishSignup(r.Context(), res.User.ID); err != nil {
		rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "workspace_provision_failed"})
		return
	}
	if err := h.writeVaultSessionStatus(w, r, res, status, orgID, orgName); err != nil {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "untrusted_host"})
		return
	}
}

type totpStepUpRequest struct {
	FactorID string `json:"factor_id"`
	Code     string `json:"code"`
}

func (h *authHandlers) handleMFATOTP(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	sess, ok := kernel.SessionFromContext(r.Context())
	if !ok || sess.SessionID == "" {
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication_required"})
		return
	}
	var req totpStepUpRequest
	if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if strings.TrimSpace(req.Code) == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "totp_code_required"})
		return
	}
	factorID := strings.TrimSpace(req.FactorID)
	if factorID == "" {
		factors, err := h.store.ListVerifiedFactors(r.Context(), sess.UserID)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "factor_lookup_failed"})
			return
		}
		for _, f := range factors {
			if f.FactorType == "totp" {
				factorID = f.ID
				break
			}
		}
	}
	if factorID == "" {
		h.writeAuthError(w, nativeauth.ErrFactorNotFound)
		return
	}
	if h.secondStepLocked(w, sess.UserID) {
		return
	}
	res, err := h.svc.StepUpTOTP(r.Context(), sess.SessionID, factorID, req.Code, nativeauth.TOTPOptions{})
	if h.recordSecondStep(w, sess.UserID, errors.Is(err, nativeauth.ErrInvalidTOTPCode)) {
		return
	}
	if err != nil {
		h.writeAuthError(w, err)
		return
	}
	if res.User.PendingWorkspace != "" {
		h.admitSignup(w, r, res, http.StatusOK)
		return
	}
	if err := h.writeVaultSession(w, r, res); err != nil {
		log.Printf("obserpd auth: session seal failed: %v", err)
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "session_seal_failed"})
		return
	}
}

type webAuthnVerifyRequest struct {
	FactorID                string `json:"factor_id"`
	Challenge               string `json:"challenge"`
	ClientDataJSON          string `json:"client_data_json"`
	AuthenticatorData       string `json:"authenticator_data"`
	Signature               string `json:"signature"`
	RequireUserVerification bool   `json:"require_user_verification"`
}

func (h *authHandlers) handleMFAWebAuthn(w http.ResponseWriter, r *http.Request) {
	sess, ok := kernel.SessionFromContext(r.Context())
	if !ok || sess.SessionID == "" {
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "authentication_required"})
		return
	}
	canonicalHost, hostOK := h.bindHost(r.Host)
	if !hostOK {
		rpcutil.WriteJSON(w, http.StatusMisdirectedRequest, map[string]string{"error": "untrusted_host"})
		return
	}
	rpID := hostnameFromHost(canonicalHost)
	origin := h.originForHost(canonicalHost)

	switch r.Method {
	case http.MethodGet:
		chal, err := randomURLToken(32)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "entropy_unavailable"})
			return
		}
		now := h.now().UTC()
		h.mu.Lock()
		h.pruneExpiredLocked(now)
		h.webauthnChals[sess.SessionID] = webAuthnChallenge{
			Challenge: chal,
			ExpiresAt: now.Add(5 * time.Minute),
		}
		h.mu.Unlock()
		factors, _ := h.store.ListVerifiedFactors(r.Context(), sess.UserID)
		var factorIDs []string
		for _, f := range factors {
			if f.FactorType == "webauthn" {
				factorIDs = append(factorIDs, f.ID)
			}
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"challenge": chal,
			"rp_id":     rpID,
			"origin":    origin,
			"factors":   factorIDs,
		})

	case http.MethodPost:
		var req webAuthnVerifyRequest
		if err := rpcutil.DecodeJSON(r, 32*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if !h.consumeWebAuthnChallenge(sess.SessionID, req.Challenge) {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "invalid_or_expired_webauthn_challenge"})
			return
		}
		clientData, err := decodeFlexibleBytes(req.ClientDataJSON)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_client_data_json"})
			return
		}
		authData, err := decodeFlexibleBytes(req.AuthenticatorData)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_authenticator_data"})
			return
		}
		sig, err := decodeFlexibleBytes(req.Signature)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_signature"})
			return
		}
		factorID := strings.TrimSpace(req.FactorID)
		if factorID == "" {
			factors, fErr := h.store.ListVerifiedFactors(r.Context(), sess.UserID)
			if fErr != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "factor_lookup_failed"})
				return
			}
			for _, f := range factors {
				if f.FactorType == "webauthn" {
					factorID = f.ID
					break
				}
			}
		}
		if factorID == "" {
			h.writeAuthError(w, nativeauth.ErrFactorNotFound)
			return
		}
		res, err := h.svc.StepUpPasskey(
			r.Context(),
			sess.SessionID,
			factorID,
			nativeauth.WebAuthnAssertion{
				ClientDataJSON:    clientData,
				AuthenticatorData: authData,
				Signature:         sig,
			},
			nativeauth.WebAuthnExpected{
				RPID:                    rpID,
				AllowedOrigins:          []string{origin},
				Challenge:               req.Challenge,
				RequireUserVerification: req.RequireUserVerification,
			},
		)
		if err != nil {
			h.writeAuthError(w, err)
			return
		}
		if err := h.writeVaultSession(w, r, res); err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "session_seal_failed"})
			return
		}

	default:
		rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost)
	}
}

func (h *authHandlers) handleOIDCStart(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	pkce, err := nativeauth.GeneratePKCE()
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "pkce_generation_failed"})
		return
	}
	now := h.now().UTC()
	orgID := ""
	if sess, ok := kernel.SessionFromContext(r.Context()); ok {
		orgID = sess.OrgID
	}
	st, err := h.oidcStates.Issue(orgID, pkce.Challenge, 5*time.Minute, now)
	if err != nil {
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "oidc_state_issue_failed"})
		return
	}
	h.mu.Lock()
	h.pruneExpiredLocked(now)
	h.oidcVerifiers[st.State] = oidcPending{
		Verifier:  pkce.Verifier,
		ExpiresAt: st.ExpiresAt,
	}
	h.mu.Unlock()

	resp := map[string]any{
		"state":                 st.State,
		"nonce":                 st.Nonce,
		"code_challenge":        pkce.Challenge,
		"code_challenge_method": pkce.Method,
	}
	if h.oidcAuthURL != "" && h.oidcClientID != "" {
		if canonicalHost, ok := h.bindHost(r.Host); ok {
			if u, parseErr := url.Parse(h.oidcAuthURL); parseErr == nil {
				q := u.Query()
				q.Set("response_type", "code")
				q.Set("client_id", h.oidcClientID)
				q.Set("redirect_uri", h.originForHost(canonicalHost)+"/api/auth/oidc/callback")
				q.Set("scope", "openid email profile")
				q.Set("state", st.State)
				q.Set("nonce", st.Nonce)
				q.Set("code_challenge", pkce.Challenge)
				q.Set("code_challenge_method", pkce.Method)
				u.RawQuery = q.Encode()
				resp["authorize_url"] = u.String()
			}
		}
	}
	rpcutil.WriteJSON(w, http.StatusOK, resp)
}

type oidcCallbackRequest struct {
	State        string `json:"state"`
	Code         string `json:"code"`
	IDToken      string `json:"id_token"`
	CodeVerifier string `json:"code_verifier"`
}

func (h *authHandlers) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
		return
	}
	if h.oidcVerify == nil {
		rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "oidc_not_configured"})
		return
	}
	var req oidcCallbackRequest
	if r.Method == http.MethodPost {
		if err := rpcutil.DecodeJSON(r, 32*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
	} else {
		q := r.URL.Query()
		req.State = q.Get("state")
		req.Code = q.Get("code")
		req.IDToken = q.Get("id_token")
		req.CodeVerifier = q.Get("code_verifier")
	}

	req.State = strings.TrimSpace(req.State)
	if req.State == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "oidc_state_required"})
		return
	}

	pending, hasPending := h.popOIDCPending(req.State)
	verifier := strings.TrimSpace(req.CodeVerifier)
	if verifier == "" && hasPending {
		verifier = pending.Verifier
	} else if verifier != "" && hasPending && verifier != pending.Verifier {
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_pkce_verifier"})
		return
	}

	idToken := strings.TrimSpace(req.IDToken)
	if idToken == "" && strings.TrimSpace(req.Code) != "" && h.oidcTokenExchange != nil {
		canonicalHost, ok := h.bindHost(r.Host)
		if !ok {
			rpcutil.WriteJSON(w, http.StatusMisdirectedRequest, map[string]string{"error": "untrusted_host"})
			return
		}
		exchanged, exErr := h.oidcTokenExchange(r.Context(), req.Code, verifier, h.originForHost(canonicalHost)+"/api/auth/oidc/callback")
		if exErr != nil {
			rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "oidc_exchange_failed"})
			return
		}
		idToken = exchanged
	}

	if idToken == "" || verifier == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "oidc_token_and_verifier_required"})
		return
	}

	res, err := h.svc.CompleteOIDCSignIn(r.Context(), req.State, verifier, idToken, *h.oidcVerify)
	if err != nil {
		h.writeAuthError(w, err)
		return
	}
	if h.enrollInstead(w, r, res) {
		return
	}
	if err := h.writeVaultSession(w, r, res); err != nil {
		log.Printf("obserpd auth: session seal failed: %v", err)
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "session_seal_failed"})
		return
	}
}

// refreshSession is the kernel.Config.Refresh hook: it rotates the sealed refresh token of an
// expired cookie and returns the renewed vault tokens. Denials wrap kernel.ErrInvalidSessionCookie.
func (h *authHandlers) refreshSession(ctx context.Context, expired kernel.SessionTokens) (kernel.SessionTokens, error) {
	res, rt, err := h.svc.Refresh(ctx, expired.SessionID, expired.UserID, expired.RefreshToken)
	if errors.Is(err, nativeauth.ErrRefreshTokenInvalid) {
		return kernel.SessionTokens{}, fmt.Errorf("%w: %w", kernel.ErrInvalidSessionCookie, err)
	}
	if err != nil {
		return kernel.SessionTokens{}, err
	}
	now := h.now().UTC()
	fresh := kernel.SessionTokens{
		AccessToken:  res.AccessToken,
		RefreshToken: rt,
		UserID:       expired.UserID,
		OrgID:        expired.OrgID,
		SessionID:    expired.SessionID,
		AAL:          string(res.Session.AAL),
		IssuedAt:     now,
		ExpiresAt:    h.accessExpiry(now, res.Session.NotAfter),
	}
	if res.Session.NotAfter != nil {
		fresh.RefreshExpiresAt = *res.Session.NotAfter
	}
	return fresh, nil
}

// accessExpiry is when a vault cookie minted at now must refresh: the access TTL, capped by
// the session's NotAfter.
func (h *authHandlers) accessExpiry(now time.Time, notAfter *time.Time) time.Time {
	ttl := h.accessTTL
	if ttl <= 0 {
		ttl = 15 * time.Minute
	}
	exp := now.Add(ttl)
	if notAfter != nil && notAfter.Before(exp) {
		exp = *notAfter
	}
	return exp
}

// signInTokens builds the vault tokens for a fresh sign-in (password, OIDC, signup, loopback
// bootstrap): a short-lived access token plus a refresh token valid until the session's NotAfter.
func (h *authHandlers) signInTokens(ctx context.Context, res nativeauth.AuthResult, orgID string) kernel.SessionTokens {
	now := h.now().UTC()
	tokens := kernel.SessionTokens{
		AccessToken: res.AccessToken,
		UserID:      res.User.ID,
		OrgID:       orgID,
		SessionID:   res.Session.ID,
		AAL:         string(res.Session.AAL),
		IssuedAt:    now,
		ExpiresAt:   h.accessExpiry(now, res.Session.NotAfter),
	}
	if res.Session.NotAfter != nil && now.Before(*res.Session.NotAfter) {
		// Without a refresh token the session still works, but only until the access token expires.
		if rt, err := h.svc.IssueRefreshToken(ctx, res.Session); err != nil {
			log.Printf("obserpd auth: refresh token issue failed: %v", err)
		} else if rt != "" {
			tokens.RefreshToken = rt
			tokens.RefreshExpiresAt = *res.Session.NotAfter
		}
	}
	return tokens
}

// accessTokenLive mirrors erpcore's local JWT exp/nbf check. The vault AEAD already
// authenticates the token, so only its lifetime is checked here.
func accessTokenLive(tokens kernel.SessionTokens, now time.Time) bool {
	parts := strings.Split(tokens.AccessToken, ".")
	if len(parts) != 3 {
		return false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		Expires   int64 `json:"exp"`
		NotBefore int64 `json:"nbf"`
	}
	if json.Unmarshal(raw, &claims) != nil {
		return false
	}
	// Leave time for downstream actor and transaction checks on an in-flight request.
	// Near absolute session expiry, rotation cannot extend the remaining lifetime.
	deadline := now
	const dispatchAllowance = 5 * time.Second
	if tokens.RefreshToken != "" && tokens.RefreshExpiresAt.After(now.Add(dispatchAllowance)) {
		deadline = now.Add(dispatchAllowance)
	}
	return claims.Expires > deadline.Unix() && claims.NotBefore <= now.Unix()
}

func (h *authHandlers) writeVaultSession(w http.ResponseWriter, r *http.Request, res nativeauth.AuthResult) error {
	return h.writeVaultSessionStatus(w, r, res, http.StatusOK, "", "")
}

func (h *authHandlers) writeVaultSessionStatus(w http.ResponseWriter, r *http.Request, res nativeauth.AuthResult, statusCode int, fallbackOrgID, fallbackOrgName string) error {
	binding, ok := h.bindHost(r.Host)
	if !ok {
		return errors.New("untrusted host")
	}
	orgID := ""
	orgName := ""
	if h.resolveOrgInfo != nil {
		orgID, orgName = h.resolveOrgInfo(r.Context(), res.AccessToken, preferredOrgCookie(r))
	} else if h.resolveOrg != nil {
		orgID = h.resolveOrg(r.Context(), res.AccessToken, preferredOrgCookie(r))
	}
	if orgID == "" {
		orgID = fallbackOrgID
	}
	if orgName == "" {
		orgName = fallbackOrgName
	}
	if err := h.vault.WriteCookie(w, h.signInTokens(r.Context(), res, orgID), binding); err != nil {
		return err
	}
	var role erpwire.Role
	if h.resolveRole != nil {
		role = h.resolveRole(r.Context(), res.AccessToken, preferredOrgCookie(r))
	}
	if role == "" && fallbackOrgID != "" {
		role = erpwire.Owner
	}
	inboxAccess := false
	if h.resolveInboxAccess != nil {
		prefOrg := preferredOrgCookie(r)
		if prefOrg == "" {
			prefOrg = orgID
		}
		inboxAccess = h.resolveInboxAccess(r.Context(), res.AccessToken, res.Session.ID, prefOrg)
	} else if role != "" {
		inboxAccess = isInboxAgentRole(role)
	}
	payload := map[string]any{
		"authenticated":        true,
		"user_id":              res.User.ID,
		"email":                res.User.Email,
		"org_id":               orgID,
		"org_name":             orgName,
		"session_id":           res.Session.ID,
		"aal":                  string(res.Session.AAL),
		"needs_mfa":            res.NeedsMFA,
		"must_change_password": res.User.MustChangePassword,
		"mfa_mode":             cmp.Or(res.User.MFAMode, "enroll_first_login"),
		"inbox_access":         inboxAccess,
	}
	if role != "" {
		payload["role"] = string(role)
	}
	if len(res.RecoveryCodes) > 0 {
		payload["recovery_codes"] = res.RecoveryCodes
	}
	if res.RecoveryCodesLeft != nil {
		payload["recovery_codes_left"] = *res.RecoveryCodesLeft
	}
	rpcutil.WriteJSON(w, statusCode, payload)
	return nil
}

func (h *authHandlers) writeAuthError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, erpwire.ErrAuthUnavailable):
		rpcutil.WriteError(w, err)
	case errors.Is(err, nativeauth.ErrUserBanned):
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "user_suspended"})
	case errors.Is(err, nativeauth.ErrInvalidCredentials):
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_credentials"})
	case errors.Is(err, nativeauth.ErrSessionRevoked):
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "session_revoked"})
	case errors.Is(err, nativeauth.ErrFactorNotFound):
		rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "factor_not_found"})
	case errors.Is(err, nativeauth.ErrInvalidTOTPCode), errors.Is(err, nativeauth.ErrInvalidAssertion), errors.Is(err, nativeauth.ErrInvalidRecoveryCode):
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "mfa_verification_failed"})
	case errors.Is(err, nativeauth.ErrTOTPReplayed), errors.Is(err, nativeauth.ErrSignCountRollback):
		rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "mfa_replay_detected"})
	case errors.Is(err, nativeauth.ErrPKCEDowngrade), errors.Is(err, nativeauth.ErrInvalidPKCE),
		errors.Is(err, nativeauth.ErrStateNotFoundOrReplayed), errors.Is(err, nativeauth.ErrStateExpired),
		errors.Is(err, nativeauth.ErrInvalidIDToken):
		rpcutil.WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "oidc_verification_failed"})
	default:
		log.Printf("obserpd auth: internal error: %v", err)
		rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "auth_error"})
	}
}

func (h *authHandlers) consumeWebAuthnChallenge(sessionID, challenge string) bool {
	if sessionID == "" || strings.TrimSpace(challenge) == "" {
		return false
	}
	now := h.now().UTC()
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, ok := h.webauthnChals[sessionID]
	delete(h.webauthnChals, sessionID)
	if !ok || !now.Before(entry.ExpiresAt) {
		return false
	}
	return entry.Challenge == challenge
}

func (h *authHandlers) popOIDCPending(state string) (oidcPending, bool) {
	now := h.now().UTC()
	h.mu.Lock()
	defer h.mu.Unlock()
	entry, ok := h.oidcVerifiers[state]
	delete(h.oidcVerifiers, state)
	if !ok || !now.Before(entry.ExpiresAt) {
		return oidcPending{}, false
	}
	return entry, true
}

func (h *authHandlers) pruneExpiredLocked(now time.Time) {
	for k, v := range h.webauthnChals {
		if !now.Before(v.ExpiresAt) {
			delete(h.webauthnChals, k)
		}
	}
	for k, v := range h.oidcVerifiers {
		if !now.Before(v.ExpiresAt) {
			delete(h.oidcVerifiers, k)
		}
	}
}

func (h *authHandlers) originForHost(canonicalHost string) string {
	scheme := "http"
	if h.https {
		scheme = "https"
	}
	return scheme + "://" + canonicalHost
}

func hostnameFromHost(canonicalHost string) string {
	if host, _, err := net.SplitHostPort(canonicalHost); err == nil {
		return strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	}
	return strings.TrimSuffix(strings.TrimPrefix(canonicalHost, "["), "]")
}

func preferredOrgCookie(r *http.Request) string {
	if c, err := r.Cookie("active_org"); err == nil {
		return c.Value
	}
	return ""
}

func decodeFlexibleBytes(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, errors.New("empty encoded payload")
	}
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("invalid base64 payload")
}

func randomURLToken(nBytes int) (string, error) {
	buf := make([]byte, nBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func (h *authHandlers) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	sess, ok := kernel.SessionFromContext(r.Context())
	if !ok || sess.UserID == "" || sess.SessionID == "" {
		rpcutil.WriteError(w, erpwire.ErrUnauthenticated)
		return
	}
	var req struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if rpcutil.DecodeJSON(r, 4096, &req) != nil || validateSignupPassword(req.New) != "" {
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "invalid_password"})
		return
	}
	user, err := h.store.GetUserByID(r.Context(), sess.UserID)
	if err != nil {
		h.writeAuthError(w, err)
		return
	}
	{
		factors, err := h.store.ListVerifiedFactors(r.Context(), user.ID)
		if err != nil {
			h.writeAuthError(w, err)
			return
		}
		enroll, err := h.mustEnroll(r.Context(), len(factors) > 0)
		if err != nil {
			h.writeAuthError(w, err)
			return
		}
		live, err := h.store.GetSession(r.Context(), sess.SessionID)
		if err != nil || enroll || len(factors) > 0 && live.AAL != erpwire.AAL2 {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
	}
	if !h.checkPassword(w, r, user.Email, func() error {
		return h.svc.ChangePassword(r.Context(), sess.SessionID, sess.UserID, req.Current, req.New)
	}) {
		return
	}
	rpcutil.WriteJSON(w, 200, map[string]bool{"ok": true})
}

func (h *authHandlers) handleRedeemInvite(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	var req struct {
		Token string `json:"token"`
		New   string `json:"new_password"`
	}
	if rpcutil.DecodeJSON(r, 4096, &req) != nil || len(req.Token) != 43 || validateSignupPassword(req.New) != "" {
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "invalid_invite_or_password"})
		return
	}
	email, err := h.svc.RedeemInvite(r.Context(), req.Token, req.New)
	if errors.Is(err, nativeauth.ErrInvalidCredentials) {
		rpcutil.WriteJSON(w, 422, map[string]string{"error": "invalid_or_expired_invite"})
		return
	}
	if err != nil {
		rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
		return
	}
	rpcutil.WriteJSON(w, 200, map[string]any{"ok": true, "email": email})
}
