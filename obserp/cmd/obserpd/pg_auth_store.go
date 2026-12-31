package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	errIdentityNotFound   = errors.New("pg_auth_store: identity not found")
	errSignupClosed       = errors.New("pg_auth_store: signup closed")
	errEmailAlreadyExists = errors.New("pg_auth_store: email already exists")
)

// PGAuthStore is a parameterized pgxpool-backed implementation of nativeauth.AuthStore
// operating directly over PostgreSQL auth.users, auth.sessions, auth.identities, and auth.mfa_factors.
type PGAuthStore struct {
	pool *pgxpool.Pool
}

// NewPGAuthStore initializes a PGAuthStore backed by pool.
func NewPGAuthStore(pool *pgxpool.Pool) (*PGAuthStore, error) {
	if pool == nil {
		return nil, errors.New("pg_auth_store: pgxpool is required")
	}
	return &PGAuthStore{pool: pool}, nil
}

// GetUserByEmail fetches a non-deleted auth.users row by normalized email.
func (s *PGAuthStore) GetUserByEmail(ctx context.Context, email string) (nativeauth.UserRecord, error) {
	norm := strings.ToLower(strings.TrimSpace(email))
	if norm == "" {
		return nativeauth.UserRecord{}, nativeauth.ErrInvalidCredentials
	}
	var rec nativeauth.UserRecord
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, COALESCE(email, ''), COALESCE(encrypted_password, ''), banned_until,
		       COALESCE(raw_app_meta_data->>'obserp_pending_workspace',''),
          COALESCE(raw_app_meta_data->>'obserp_must_change_password'='true',false)
		FROM auth.users
		WHERE lower(btrim(email)) = $1 AND deleted_at IS NULL
		LIMIT 1
	`, norm).Scan(&rec.ID, &rec.Email, &rec.EncryptedPass, &rec.BannedUntil, &rec.PendingWorkspace, &rec.MustChangePassword)
	if errors.Is(err, pgx.ErrNoRows) {
		return nativeauth.UserRecord{}, nativeauth.ErrInvalidCredentials
	}
	if err != nil {
		return nativeauth.UserRecord{}, err
	}
	rec.MFAMode = "enroll_first_login"
	return rec, nil
}

// GetUserByID fetches a non-deleted auth.users row by UUID.
func (s *PGAuthStore) GetUserByID(ctx context.Context, userID string) (nativeauth.UserRecord, error) {
	if uuid.Validate(userID) != nil {
		return nativeauth.UserRecord{}, nativeauth.ErrInvalidCredentials
	}
	var rec nativeauth.UserRecord
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, COALESCE(email, ''), COALESCE(encrypted_password, ''), banned_until,
		       COALESCE(raw_app_meta_data->>'obserp_pending_workspace',''),
          COALESCE(raw_app_meta_data->>'obserp_must_change_password'='true',false)
		FROM auth.users
		WHERE id = $1::uuid AND deleted_at IS NULL
		LIMIT 1
	`, userID).Scan(&rec.ID, &rec.Email, &rec.EncryptedPass, &rec.BannedUntil, &rec.PendingWorkspace, &rec.MustChangePassword)
	if errors.Is(err, pgx.ErrNoRows) {
		return nativeauth.UserRecord{}, nativeauth.ErrInvalidCredentials
	}
	if err != nil {
		return nativeauth.UserRecord{}, err
	}
	rec.MFAMode = "enroll_first_login"
	return rec, nil
}

// GetSession fetches an auth.sessions row by session UUID.
func (s *PGAuthStore) GetSession(ctx context.Context, sessionID string) (nativeauth.SessionRecord, error) {
	if uuid.Validate(sessionID) != nil {
		return nativeauth.SessionRecord{}, nativeauth.ErrSessionRevoked
	}
	var (
		rec    nativeauth.SessionRecord
		aalStr string
	)
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, user_id::text, COALESCE(aal::text, 'aal1'), not_after
		FROM auth.sessions
		WHERE id = $1::uuid
		LIMIT 1
	`, sessionID).Scan(&rec.ID, &rec.UserID, &aalStr, &rec.NotAfter)
	if errors.Is(err, pgx.ErrNoRows) {
		return nativeauth.SessionRecord{}, nativeauth.ErrSessionRevoked
	}
	if err != nil {
		return nativeauth.SessionRecord{}, err
	}
	rec.AAL = erpwire.Assurance(aalStr)
	return rec, nil
}

func normalizeAssurance(raw erpwire.Assurance) (string, error) {
	switch string(raw) {
	case "", string(erpwire.AAL1):
		return string(erpwire.AAL1), nil
	case string(erpwire.AAL2):
		return string(erpwire.AAL2), nil
	case "aal3":
		return "aal3", nil
	default:
		return "", errors.New("pg_auth_store: unsupported session assurance level")
	}
}

// CreateSession inserts a new auth.sessions row.
func (s *PGAuthStore) CreateSession(ctx context.Context, sess nativeauth.SessionRecord) error {
	if uuid.Validate(sess.ID) != nil || uuid.Validate(sess.UserID) != nil {
		return errors.New("pg_auth_store: valid session and user UUIDs required")
	}
	aal, err := normalizeAssurance(sess.AAL)
	if err != nil {
		return err
	}
	var notAfter any
	if sess.NotAfter != nil {
		t := sess.NotAfter.UTC()
		notAfter = &t
	}
	// SimpleProtocol binds strings as unknown literals so both slim TEXT columns
	// and upgraded GoTrue auth.aal_level enum columns accept writes identically.
	_, err = s.pool.Exec(ctx, `
		INSERT INTO auth.sessions (id, user_id, aal, not_after, created_at, updated_at)
		VALUES ($1::uuid, $2::uuid, $3, $4::timestamptz, now(), now())
	`, pgx.QueryExecModeSimpleProtocol, sess.ID, sess.UserID, aal, notAfter)
	return err
}

// UpdateSessionAAL upgrades or sets a session's assurance level in auth.sessions.
func (s *PGAuthStore) UpdateSessionAAL(ctx context.Context, sessionID string, aal erpwire.Assurance) error {
	if uuid.Validate(sessionID) != nil {
		return nativeauth.ErrSessionRevoked
	}
	level, err := normalizeAssurance(aal)
	if err != nil {
		return err
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE auth.sessions
		SET aal = $2, updated_at = now()
		WHERE id = $1::uuid
	`, pgx.QueryExecModeSimpleProtocol, sessionID, level)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nativeauth.ErrSessionRevoked
	}
	return nil
}

// RevokeSession immediately expires sessionID at at, together with its refresh tokens, so
// neither nativeauth nor PostgreSQL public.session_context accepts it afterwards.
func (s *PGAuthStore) RevokeSession(ctx context.Context, sessionID string, at time.Time) error {
	if uuid.Validate(sessionID) != nil {
		return nativeauth.ErrSessionRevoked
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	var ended int
	err := s.pool.QueryRow(ctx, `
		WITH ended AS (
			UPDATE auth.sessions
			SET not_after = LEAST(COALESCE(not_after, $2), $2), updated_at = $2
			WHERE id = $1::uuid
			RETURNING 1
		), tokens AS (
			UPDATE auth.refresh_tokens SET revoked = true, updated_at = $2
			WHERE session_id = $1::uuid AND revoked = false
		)
		SELECT count(*) FROM ended
	`, sessionID, at.UTC()).Scan(&ended)
	if err != nil {
		return err
	}
	if ended == 0 {
		return nativeauth.ErrSessionRevoked
	}
	return nil
}

// ReplaceRefreshToken revokes the refresh tokens of every session that has ended, revokes
// sessionID's active ones, stores newHash as its only active token, and drops the user's
// tokens of sessions dead for over two days.
func (s *PGAuthStore) ReplaceRefreshToken(ctx context.Context, sessionID, userID, newHash string) error {
	if uuid.Validate(sessionID) != nil {
		return nativeauth.ErrSessionRevoked
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// Expiry has no event of its own, so each sign-in sweeps for it. The sweep comes first so
	// concurrent sign-ins lock these rows in the same order before their per-user rows.
	if _, err := tx.Exec(ctx, `
		UPDATE auth.refresh_tokens t SET revoked = true, updated_at = now()
		FROM auth.sessions s
		WHERE t.session_id = s.id AND t.revoked = false AND s.not_after <= now()
	`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE auth.refresh_tokens SET revoked = true, updated_at = now()
		WHERE session_id = $1::uuid AND revoked = false
	`, sessionID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		DELETE FROM auth.refresh_tokens
		WHERE user_id = $1 AND session_id <> $2::uuid AND updated_at < now() - interval '2 days'
	`, userID, sessionID); err != nil {
		return err
	}
	if err := insertRefreshToken(ctx, tx, sessionID, userID, newHash); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// RotateRefreshToken atomically revokes oldHash (an active token of sessionID) and stores newHash.
func (s *PGAuthStore) RotateRefreshToken(ctx context.Context, sessionID, userID, oldHash, newHash string) error {
	if uuid.Validate(sessionID) != nil {
		return nativeauth.ErrRefreshTokenInvalid
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	tag, err := tx.Exec(ctx, `
		UPDATE auth.refresh_tokens SET revoked = true, updated_at = now()
		WHERE token = $1 AND session_id = $2::uuid AND revoked = false
	`, oldHash, sessionID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		var known bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM auth.refresh_tokens WHERE token = $1 AND session_id = $2::uuid)
		`, oldHash, sessionID).Scan(&known); err != nil {
			return err
		}
		if known {
			return nativeauth.ErrRefreshTokenReused
		}
		return nativeauth.ErrRefreshTokenInvalid
	}
	if err := insertRefreshToken(ctx, tx, sessionID, userID, newHash); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// insertRefreshToken writes only columns shared by the slim schema and GoTrue's auth.refresh_tokens.
func insertRefreshToken(ctx context.Context, tx pgx.Tx, sessionID, userID, hash string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO auth.refresh_tokens (token, user_id, session_id, revoked, created_at, updated_at)
		VALUES ($1, $2, $3::uuid, false, now(), now())
	`, hash, userID, sessionID)
	return err
}

// ListVerifiedFactors returns all verified auth.mfa_factors rows for userID.
func (s *PGAuthStore) ListVerifiedFactors(ctx context.Context, userID string) ([]nativeauth.MFAFactorRecord, error) {
	if uuid.Validate(userID) != nil {
		return nil, nativeauth.ErrInvalidCredentials
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id::text, user_id::text, factor_type::text, status::text,
		       COALESCE(secret, ''), to_jsonb(f) -> 'web_authn_credential'
		FROM auth.mfa_factors f
		WHERE user_id = $1::uuid AND status::text = 'verified'
		ORDER BY created_at ASC, id ASC
	`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var factors []nativeauth.MFAFactorRecord
	for rows.Next() {
		var (
			rec        nativeauth.MFAFactorRecord
			webauthnJB []byte
		)
		if err := rows.Scan(&rec.ID, &rec.UserID, &rec.FactorType, &rec.Status, &rec.TOTPSeed, &webauthnJB); err != nil {
			return nil, err
		}
		if len(webauthnJB) > 0 && string(webauthnJB) != "null" {
			rec.COSEPublicKey, rec.SignCount = parseWebAuthnCredentialJSON(webauthnJB)
		}
		factors = append(factors, rec)
	}
	return factors, rows.Err()
}

// UpdateWebAuthnSignCount persists the incremented authenticator signCount in auth.mfa_factors.
func (s *PGAuthStore) UpdateWebAuthnSignCount(ctx context.Context, factorID string, signCount uint32) error {
	if uuid.Validate(factorID) != nil {
		return nativeauth.ErrFactorNotFound
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE auth.mfa_factors
		SET web_authn_credential = CASE
			WHEN web_authn_credential ? 'authenticator'
				THEN jsonb_set(web_authn_credential, '{authenticator,sign_count}', to_jsonb($2::bigint), true)
			ELSE jsonb_set(COALESCE(web_authn_credential, '{}'::jsonb), '{Authenticator,SignCount}', to_jsonb($2::bigint), true)
		END,
		updated_at = now()
		WHERE id = $1::uuid AND factor_type::text = 'webauthn'
	`, factorID, int64(signCount))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nativeauth.ErrFactorNotFound
	}
	return nil
}

// GetVerifiedEmailIdentity reads an auth.identities record linked to userID and provider.
func (s *PGAuthStore) GetVerifiedEmailIdentity(ctx context.Context, userID, provider string) (nativeauth.IdentityRecord, error) {
	cleanProvider := strings.TrimSpace(provider)
	if uuid.Validate(userID) != nil || cleanProvider == "" {
		return nativeauth.IdentityRecord{}, errIdentityNotFound
	}
	var rec nativeauth.IdentityRecord
	err := s.pool.QueryRow(ctx, `
		SELECT id::text, user_id::text, provider,
		       COALESCE(identity_data ->> 'email', ''),
		       COALESCE((identity_data -> 'email_verified') = 'true'::jsonb, false)
		FROM auth.identities
		WHERE user_id = $1::uuid AND provider = $2
		LIMIT 1
	`, userID, cleanProvider).Scan(&rec.ID, &rec.UserID, &rec.Provider, &rec.Email, &rec.EmailVerified)
	if errors.Is(err, pgx.ErrNoRows) {
		return nativeauth.IdentityRecord{}, errIdentityNotFound
	}
	if err != nil {
		return nativeauth.IdentityRecord{}, err
	}
	return rec, nil
}

func parseWebAuthnCredentialJSON(raw []byte) ([]byte, uint32) {
	var payload struct {
		PublicKey      string `json:"PublicKey"`
		PublicKeySnake string `json:"public_key"`
		SignCount      uint32 `json:"sign_count"`
		Authenticator  *struct {
			SignCount uint32 `json:"SignCount"`
		} `json:"Authenticator"`
		AuthenticatorSnake *struct {
			SignCount uint32 `json:"sign_count"`
		} `json:"authenticator"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return nil, 0
	}
	pk := payload.PublicKey
	if pk == "" {
		pk = payload.PublicKeySnake
	}
	var cose []byte
	if pk != "" {
		for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.RawURLEncoding, base64.URLEncoding} {
			if decoded, err := enc.DecodeString(pk); err == nil {
				cose = decoded
				break
			}
		}
	}
	signCount := payload.SignCount
	if payload.Authenticator != nil {
		signCount = payload.Authenticator.SignCount
	} else if payload.AuthenticatorSnake != nil {
		signCount = payload.AuthenticatorSnake.SignCount
	}
	return cose, signCount
}

// IsSignupOpen reports whether the installation still allows public owner signup.
func (s *PGAuthStore) IsSignupOpen(ctx context.Context) (bool, error) {
	var open bool
	err := s.pool.QueryRow(ctx, `SELECT public.installation_signup_open()`).Scan(&open)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "42883" {
		// A legacy schema without the bootstrap function still admits only its first account.
		err = s.pool.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM auth.users)`).Scan(&open)
	}
	if err != nil {
		return false, err
	}
	return open, nil
}

// CreateUser registers a new email+password account when installation signup is open.
func (s *PGAuthStore) CreateUser(ctx context.Context, email, encryptedPassword, segment, orgName string) (nativeauth.UserRecord, error) {
	normEmail := strings.ToLower(strings.TrimSpace(email))
	if normEmail == "" || strings.TrimSpace(encryptedPassword) == "" {
		return nativeauth.UserRecord{}, errors.New("pg_auth_store: email and password hash required")
	}
	seg := strings.TrimSpace(segment)
	if seg == "" {
		seg = "business"
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nativeauth.UserRecord{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var hasBootstrapHook bool
	if err := tx.QueryRow(ctx, `SELECT to_regprocedure('public.installation_before_user_created(jsonb)') IS NOT NULL`).Scan(&hasBootstrapHook); err != nil {
		return nativeauth.UserRecord{}, err
	}

	userID := uuid.NewString()
	if hasBootstrapHook {
		eventJSON, err := json.Marshal(map[string]any{
			"user": map[string]any{
				"id":           userID,
				"email":        normEmail,
				"app_metadata": map[string]any{"provider": "email"},
			},
		})
		if err != nil {
			return nativeauth.UserRecord{}, err
		}
		var hookRespJSON string
		if err := tx.QueryRow(ctx, `SELECT public.installation_before_user_created($1::jsonb)::text`, string(eventJSON)).Scan(&hookRespJSON); err != nil {
			return nativeauth.UserRecord{}, mapPGSignupErr(err)
		}
		var hookResp struct {
			Error *struct {
				HTTPCode int    `json:"http_code"`
				Message  string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal([]byte(hookRespJSON), &hookResp) == nil && hookResp.Error != nil {
			return nativeauth.UserRecord{}, errSignupClosed
		}
	} else {
		// Before the bootstrap trigger existed, serialize the first account check with inserts.
		if _, err := tx.Exec(ctx, `LOCK TABLE auth.users IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return nativeauth.UserRecord{}, err
		}
		var hasAnyUser bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth.users)`).Scan(&hasAnyUser); err != nil {
			return nativeauth.UserRecord{}, err
		}
		if hasAnyUser {
			return nativeauth.UserRecord{}, errSignupClosed
		}
	}

	var duplicate bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM auth.users WHERE lower(btrim(email)) = $1 AND deleted_at IS NULL)`, normEmail).Scan(&duplicate); err != nil {
		return nativeauth.UserRecord{}, err
	}
	if duplicate {
		return nativeauth.UserRecord{}, errEmailAlreadyExists
	}

	userMetaJSON, err := json.Marshal(map[string]any{"segment": seg})
	if err != nil {
		return nativeauth.UserRecord{}, err
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO auth.users (
			id, instance_id, aud, role, email, encrypted_password,
			email_confirmed_at, raw_app_meta_data, raw_user_meta_data, created_at, updated_at
		) VALUES (
			$1::uuid, '00000000-0000-0000-0000-000000000000'::uuid, 'authenticated', 'authenticated',
			$2, $3, now(), '{"provider":"email","providers":["email"]}'::jsonb || jsonb_build_object('obserp_pending_workspace',$5::text), $4::jsonb, now(), now()
		)
	`, userID, normEmail, encryptedPassword, string(userMetaJSON), orgName); err != nil {
		return nativeauth.UserRecord{}, mapPGSignupErr(err)
	}

	identJSON, err := json.Marshal(map[string]any{
		"sub":            userID,
		"email":          normEmail,
		"email_verified": true,
	})
	if err != nil {
		return nativeauth.UserRecord{}, err
	}

	var hasProviderIDCol bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM information_schema.columns
			WHERE table_schema = 'auth' AND table_name = 'identities' AND column_name = 'provider_id'
		)
	`).Scan(&hasProviderIDCol); err != nil {
		return nativeauth.UserRecord{}, err
	}
	if hasProviderIDCol {
		if _, err := tx.Exec(ctx, `
			INSERT INTO auth.identities (id, user_id, provider_id, identity_data, provider, created_at, updated_at)
			VALUES ($1::uuid, $2::uuid, $3, $4::jsonb, 'email', now(), now())
		`, uuid.NewString(), userID, userID, string(identJSON)); err != nil {
			return nativeauth.UserRecord{}, mapPGSignupErr(err)
		}
	} else {
		if _, err := tx.Exec(ctx, `
			INSERT INTO auth.identities (id, user_id, identity_data, provider)
			VALUES ($1::uuid, $2::uuid, $3::jsonb, 'email')
		`, uuid.NewString(), userID, string(identJSON)); err != nil {
			return nativeauth.UserRecord{}, mapPGSignupErr(err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nativeauth.UserRecord{}, mapPGSignupErr(err)
	}
	return nativeauth.UserRecord{
		ID:               userID,
		Email:            normEmail,
		EncryptedPass:    encryptedPassword,
		PendingWorkspace: orgName,
	}, nil
}

func mapPGSignupErr(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505":
			return errEmailAlreadyExists
		case "42501":
			return errSignupClosed
		}
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "signup is closed") || strings.Contains(msg, "already has a workspace") {
		return errSignupClosed
	}
	return err
}

var _ nativeauth.AuthStore = (*PGAuthStore)(nil)

func (s *PGAuthStore) UpdateUserPasswordAndClearMustChange(ctx context.Context, id, expected, hash, keepSessionID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	tag, err := tx.Exec(ctx, `update auth.users set encrypted_password=$3,updated_at=now(),
 raw_app_meta_data=coalesce(raw_app_meta_data,'{}')||'{"obserp_must_change_password":false}'::jsonb
 where id=$1 and encrypted_password=$2 and deleted_at is null and (banned_until is null or banned_until<=now())
 and exists(select from auth.sessions where user_id=$1 and id=$4 and (not_after is null or not_after>now()))`, id, expected, hash, keepSessionID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return nativeauth.ErrInvalidCredentials
	}
	if _, err = revokeUserSessions(ctx, tx, id, &keepSessionID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (s *PGAuthStore) RedeemInvite(ctx context.Context, digest, hash string) (string, error) {
	var email string
	err := s.pool.QueryRow(ctx, "select coalesce(public.redeem_account_invite($1,$2),'')", digest, hash).Scan(&email)
	if err == nil && email == "" {
		err = nativeauth.ErrInvalidCredentials
	}
	return email, err
}

func (s *PGAuthStore) CreateOrgMemberUser(ctx context.Context, orgID, actorUserID string, params accountChange) (accountMember, error) {
	params.Action = "create"
	if params.ID == "" {
		params.ID = uuid.NewString()
	}
	m, _, err := s.changeAccount(ctx, orgID, actorUserID, params)
	return m, err
}

func (s *PGAuthStore) SuspendUser(ctx context.Context, org, actor, id string) (accountMember, int, error) {
	active := false
	return s.changeAccount(ctx, org, actor, accountChange{ID: id, Action: "status", accountRequest: accountRequest{Active: &active}})
}

func (s *PGAuthStore) UnsuspendUser(ctx context.Context, org, actor, id string) (accountMember, int, error) {
	active := true
	return s.changeAccount(ctx, org, actor, accountChange{ID: id, Action: "status", accountRequest: accountRequest{Active: &active}})
}

// Expire both session and refresh records before committing the account mutation.
func (s *PGAuthStore) RevokeAllUserSessions(ctx context.Context, tx pgx.Tx, id string) (int, error) {
	return revokeUserSessions(ctx, tx, id, nil)
}

func revokeUserSessions(ctx context.Context, tx pgx.Tx, id string, keepSessionID *string) (int, error) {
	var count int
	err := tx.QueryRow(ctx, `with targets as (
 select id from auth.sessions where user_id=$1 and id is distinct from $2::uuid
 ), ended as (
 update auth.sessions set not_after=now(),updated_at=now() where id in(select id from targets)
 and (not_after is null or not_after>now()) returning 1
 ), tokens as (
 update auth.refresh_tokens set revoked=true,updated_at=now() where not revoked and session_id in(select id from targets)
 ) select count(*) from ended`, id, keepSessionID).Scan(&count)
	return count, err
}

func (s *PGAuthStore) changeAccount(ctx context.Context, org, actor string, c accountChange) (accountMember, int, error) {
	var m accountMember
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return m, 0, err
	}
	defer tx.Rollback(ctx)
	// Only the native auth database role can call this function. It locks and
	// checks both memberships and the workspace policy inside this transaction.
	err = tx.QueryRow(ctx, `select public.manage_org_member($1,$2,$3::jsonb,$4,$5,$6)`, org, actor, c, c.PasswordHash, c.InviteHash, c.Expires).Scan(&m)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) {
			switch {
			case pgErr.Message == "demote_owner_before_suspend":
				err = errDemoteOwner
			case pgErr.Message == "last_owner_protected":
				err = errLastOwner
			case pgErr.Message == "email_already_exists" || pgErr.Code == "23505" && pgErr.TableName == "users":
				err = ErrEmailExists
			case pgErr.Code == "42501":
				err = erpwire.ErrForbidden
			case pgErr.Code == "P0002":
				err = erpwire.ErrNotFound
			case pgErr.Code == "22023" || pgErr.Code == "23514" || pgErr.Code == "23503":
				err = errAccountInput
			}
		}
		return m, 0, err
	}
	revoked := 0
	if c.Action == "reset-password" || c.Action == "status" && !*c.Active {
		revoked, err = s.RevokeAllUserSessions(ctx, tx, c.ID)
		if err != nil {
			return m, 0, err
		}
	}
	return m, revoked, tx.Commit(ctx)
}
