package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base32"
	"errors"
	"net/http"
	"net/url"
	"time"

	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const ownerEnrollmentPath = "/api/auth/mfa/totp/enroll"
const enrollmentCookie = "obserp_owner_enrollment"
const enrollmentCookiePath = "/api/auth/"
const enrollmentTTL = 5 * time.Minute

// An enrollment ticket can install the first factor only. The ordinary vault
// cookie is issued after live TOTP verification (and, for a first owner, workspace
// admission). Signup and the sign-in of an existing account without a factor both use it.
type ownerEnrollment struct {
	host, userID, sessionID, seed string
	expires                       time.Time
	attempts                      int
}

func (h *authHandlers) beginOwnerEnrollment(w http.ResponseWriter, r *http.Request, res nativeauth.AuthResult) {
	host, ok := h.bindHost(r.Host)
	if !ok {
		rpcutil.WriteJSON(w, 421, map[string]string{"error": "untrusted_host"})
		return
	}
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	ticket, err := randomURLToken(32)
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	now := h.now()
	setup := ownerEnrollment{host: host, userID: res.User.ID, sessionID: res.Session.ID, seed: base32.StdEncoding.EncodeToString(raw), expires: now.Add(enrollmentTTL)}
	h.mu.Lock()
	for id, e := range h.enrollments {
		if !now.Before(e.expires) || e.userID == setup.userID {
			delete(h.enrollments, id)
		}
	}
	h.enrollments[ticket] = setup
	h.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: enrollmentCookie, Value: ticket, Path: enrollmentCookiePath, Secure: h.https, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: int(enrollmentTTL.Seconds())})
	rpcutil.WriteJSON(w, http.StatusForbidden, map[string]any{
		"authenticated": false, "error": "mfa_required", "setup_key": setup.seed,
		"must_change_password": res.User.MustChangePassword,
		"mfa_mode":             "enroll_first_login",
		"otpauth_uri":          otpauthURI(res.User.Email, setup.seed),
	})
}

// otpauthURI is the Key URI that authenticator apps register (issuer "obserp", SHA-1, 6 digits, 30 s).
func otpauthURI(email, seed string) string {
	q := url.Values{"secret": {seed}, "issuer": {"obserp"}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + url.PathEscape("obserp:"+email) + "?" + q.Encode()
}

func (h *authHandlers) handleOwnerEnrollment(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	cookies := r.CookiesNamed(enrollmentCookie)
	host, ok := h.bindHost(r.Host)
	if !ok || len(cookies) != 1 {
		rpcutil.WriteJSON(w, 401, map[string]string{"error": "enrollment_expired"})
		return
	}
	var input struct {
		Code string `json:"code"`
	}
	if err := rpcutil.DecodeJSON(r, 1024, &input); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if input.Code == "" {
		rpcutil.WriteJSON(w, 400, map[string]string{"error": "totp_code_required"})
		return
	}
	now := h.now()
	ticket := cookies[0].Value
	h.mu.Lock()
	setup, ok := h.enrollments[ticket]
	if !ok || host != setup.host || !now.Before(setup.expires) {
		h.mu.Unlock()
		rpcutil.WriteJSON(w, 401, map[string]string{"error": "enrollment_expired"})
		return
	}
	_, err := nativeauth.VerifyTOTP(setup.sessionID, setup.seed, input.Code, now, nativeauth.TOTPOptions{}, nil)
	setup.attempts++
	if err == nil || setup.attempts >= maxSecondStepFailures {
		delete(h.enrollments, ticket)
	} else {
		h.enrollments[ticket] = setup
	}
	h.mu.Unlock()
	if err != nil && setup.attempts >= maxSecondStepFailures {
		h.clearEnrollmentCookie(w)
		rpcutil.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too_many_attempts"})
		return
	}
	if err != nil {
		rpcutil.WriteJSON(w, 403, map[string]string{"error": "mfa_verification_failed"})
		return
	}
	store, ok := h.store.(signupCapableStore)
	if !ok {
		rpcutil.WriteError(w, errors.New("first-owner store unavailable"))
		return
	}
	codes, hashes, err := nativeauth.NewRecoveryCodes()
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	factorID := uuid.NewString()
	if err := store.InstallFirstTOTP(r.Context(), setup.userID, setup.sessionID, factorID, setup.seed, hashes, now); err != nil {
		h.writeAuthError(w, err)
		return
	}
	res, err := h.svc.StepUpTOTP(r.Context(), setup.sessionID, factorID, input.Code, nativeauth.TOTPOptions{})
	if err != nil {
		h.writeAuthError(w, err)
		return
	}
	res.RecoveryCodes = codes
	h.clearEnrollmentCookie(w)
	if res.User.PendingWorkspace != "" {
		h.admitSignup(w, r, res, http.StatusOK)
		return
	}
	if err := h.writeVaultSession(w, r, res); err != nil {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "untrusted_host"})
	}
}

func (h *authHandlers) clearEnrollmentCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: enrollmentCookie, Path: enrollmentCookiePath, Secure: h.https, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
}

func (m *memoryAuthStore) FinishSignup(_ context.Context, userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[userID]
	if !ok {
		return nativeauth.ErrInvalidCredentials
	}
	u.PendingWorkspace = ""
	m.users[userID] = u
	return nil
}

func (m *memoryAuthStore) InstallFirstTOTP(_ context.Context, userID, sessionID, factorID, seed string, recoveryHashes []string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[sessionID]
	u := m.users[userID]
	if !ok || sess.UserID != userID || sess.RevokedAt != nil || (sess.NotAfter != nil && !now.Before(*sess.NotAfter)) || (u.BannedUntil != nil && now.Before(*u.BannedUntil)) {
		return nativeauth.ErrSessionRevoked
	}
	for _, f := range m.factors[userID] {
		if f.Status == "verified" {
			return nativeauth.ErrInvalidCredentials
		}
	}
	m.factors[userID] = append(m.factors[userID], nativeauth.MFAFactorRecord{ID: factorID, UserID: userID, FactorType: "totp", Status: "verified", TOTPSeed: seed})
	m.recovery[userID] = append([]string(nil), recoveryHashes...)
	return nil
}

func (m *memoryAuthStore) ConsumeRecoveryCode(_ context.Context, userID, hash string) (int, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	codes := m.recovery[userID]
	for i, h := range codes {
		if subtle.ConstantTimeCompare([]byte(h), []byte(hash)) == 1 {
			m.recovery[userID] = append(codes[:i:i], codes[i+1:]...)
			return len(codes) - 1, true, nil
		}
	}
	return len(codes), false, nil
}

func (s *PGAuthStore) FinishSignup(ctx context.Context, userID string) error {
	_, err := s.pool.Exec(ctx, `update auth.users set raw_app_meta_data=raw_app_meta_data-'obserp_pending_workspace' where id=$1::uuid`, userID)
	return err
}

func (s *PGAuthStore) InstallFirstTOTP(ctx context.Context, userID, sessionID, factorID, seed string, recoveryHashes []string, now time.Time) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// Serialize first-factor installation and recheck both identities under
	// the lock, including revocation between issuing and redeeming the ticket.
	var live bool
	err = tx.QueryRow(ctx, `select true from auth.users u join auth.sessions s on s.user_id=u.id
		where u.id=$1::uuid and s.id=$2::uuid and u.deleted_at is null and (u.banned_until is null or u.banned_until <= $3)
		and (s.not_after is null or s.not_after > $3)
		for update of u,s`, userID, sessionID, now).Scan(&live)
	if errors.Is(err, pgx.ErrNoRows) {
		return nativeauth.ErrSessionRevoked
	}
	if err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `insert into auth.mfa_factors(id,user_id,factor_type,status,secret,created_at,updated_at)
		select $1::uuid,$2::uuid,'totp','verified',$3,now(),now()
		where not exists(select from auth.mfa_factors where user_id=$2::uuid and status='verified')`, factorID, userID, seed)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return nativeauth.ErrInvalidCredentials
	}
	// The set hangs off the TOTP factor, so an operator reset or erasure that deletes the factor cascades to the codes.
	if _, err := tx.Exec(ctx, `with s as (
			insert into auth.mfa_recovery_code_sets(id,user_id,mfa_factor_id) values(gen_random_uuid(),$1::uuid,$2::uuid) returning id)
		insert into auth.mfa_recovery_codes(id,mfa_recovery_code_set_id,code_hash)
		select gen_random_uuid(), s.id, h from s, unnest($3::text[]) h`, userID, factorID, recoveryHashes); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ConsumeRecoveryCode deletes the matching code, so a code can be spent once, and reports how many remain.
func (s *PGAuthStore) ConsumeRecoveryCode(ctx context.Context, userID, hash string) (int, bool, error) {
	var used, left int
	err := s.pool.QueryRow(ctx, `with spent as (
			delete from auth.mfa_recovery_codes c using auth.mfa_recovery_code_sets s
			where c.mfa_recovery_code_set_id=s.id and s.user_id=$1::uuid and c.code_hash=$2 returning c.id)
		select (select count(*) from spent),
		       (select count(*) from auth.mfa_recovery_codes c join auth.mfa_recovery_code_sets s on s.id=c.mfa_recovery_code_set_id where s.user_id=$1::uuid)`,
		userID, hash).Scan(&used, &left)
	if err != nil {
		return 0, false, err
	}
	// The second count reads the snapshot taken before the delete.
	return left - used, used == 1, nil
}

// TOTPRequired reads the installation policy; a schema without the reader keeps the default (required).
func (s *PGAuthStore) TOTPRequired(ctx context.Context) (bool, error) {
	var required bool
	err := s.pool.QueryRow(ctx, `select public.installation_totp_required()`).Scan(&required)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42883" {
		return true, nil
	}
	return required, err
}
