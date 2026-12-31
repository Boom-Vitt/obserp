package erpcore

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrNoWorkspace  = errors.New("workspace onboarding required")
	ErrInvalidInput = errors.New("invalid application input")
	ErrConflict     = errors.New("record changed or conflicts with existing data")
)

// DatabaseError intentionally excludes query text, parameter values, details,
// hints and server addresses. Domain handlers can map a safe SQL state/constraint
// to their validated user-facing action feedback without leaking a failed row.
type DatabaseError struct {
	State      string
	Constraint string
	business   string
	cause      error
}

func (e *DatabaseError) Error() string { return "database operation could not be completed" }

func (e *DatabaseError) SQLState() string        { return e.State }
func (e *DatabaseError) ConstraintName() string  { return e.Constraint }
func (e *DatabaseError) BusinessMessage() string { return e.business }
func (e *DatabaseError) Unwrap() error           { return e.cause }

func databaseError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return erpwire.ErrNotFound
	}
	var postgres *pgconn.PgError
	if errors.As(err, &postgres) {
		var cause error
		switch postgres.Code {
		case "42501", "25006":
			cause = erpwire.ErrForbidden
		case "23505", "40001", "40P01":
			cause = ErrConflict
		case "23502", "23503", "23514", "22003", "22P02", "22007", "22008":
			cause = ErrInvalidInput
		}
		constraint := postgres.ConstraintName
		if constraint != "" && !identifier(constraint) {
			constraint = ""
		}
		return &DatabaseError{State: postgres.Code, Constraint: constraint, business: businessMessage(postgres.Code, postgres.Message), cause: cause}
	}
	return &DatabaseError{}
}

type txStarter interface {
	BeginTx(ctx context.Context, txOptions pgx.TxOptions) (pgx.Tx, error)
}

type Store struct {
	pool      txStarter
	auth      *Authenticator
	schema    publicSchema
	operators map[string]struct{}
}

func NewStore(ctx context.Context, pool *pgxpool.Pool, auth *Authenticator, operatorUserIDs []string) (*Store, error) {
	if pool == nil || auth == nil {
		return nil, errors.New("Go store requires the private database and live authenticator")
	}
	operators := make(map[string]struct{}, len(operatorUserIDs))
	for _, id := range operatorUserIDs {
		if uuid.Validate(id) != nil {
			return nil, errors.New("invalid native operator configuration")
		}
		operators[id] = struct{}{}
	}
	schema, err := loadPublicSchema(ctx, pool)
	if err != nil {
		return nil, err
	}
	return &Store{pool: pool, auth: auth, schema: schema, operators: operators}, nil
}

// Correlated with the verified workspace s.org_id inside the RLS-bound
// transaction. An empty result is a known empty assignment set.
const roleGrantsSQL = `(select coalesce(jsonb_agg(to_jsonb(g) order by g.position,g.role_key), '[]'::jsonb)
from (select u.role_key, r.position, b.active is false as inactive, b.site_codes,
             b.department_codes, coalesce(b.approval_limit_satang,0) as approval_limit_satang,
             case when b.role_key is null and u.role_key in ('owner','admin','grp_cfo')
               then array(select os.site_code from public.org_sites os where os.org_id=u.org_id order by os.site_code) end as org_wide_sites,
             array(select rp.permission_key from public.role_permissions rp where rp.role_key=u.role_key order by rp.permission_key) as permissions
      from public.user_roles u
      join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
      left join public.staff_role_bindings b on (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)
      where u.org_id=s.org_id and u.user_id=auth.uid()) g)`

// The saved operating site, unvalidated; erpwire.BindActor checks it against the grants read beside it.
const operatingSiteSQL = `coalesce(public.operating_site_choice(s.org_id), '')`

const workspaceAccessSQL = `select public.my_permissions(s.org_id), ` + roleGrantsSQL + `, ` + operatingSiteSQL + ` from (select $1::uuid as org_id) s`

// Actor authenticates the request, then chooses the preferred workspace ONLY
// from live memberships (otherwise the stable first membership, as before).
// A deactivated membership is not live: its member has no workspace to open.
// No browser/model role or workspace name is accepted as authority.
func (s *Store) Actor(request *http.Request) (context.Context, erpwire.Actor, error) {
	if s.auth.localMode() {
		token, err := s.auth.requestToken(request)
		if err != nil {
			return request.Context(), erpwire.Actor{}, err
		}
		preferred := ""
		if cookie, err := request.Cookie("active_org"); err == nil {
			preferred = cookie.Value
		}
		tx, identity, actor, err := s.beginVerifiedTx(request.Context(), token, preferred, true)
		if err != nil {
			return request.Context(), erpwire.Actor{}, err
		}
		finished := false
		defer rollbackUnlessFinished(tx.tx, &finished)
		if err := tx.tx.Commit(request.Context()); err != nil {
			return request.Context(), erpwire.Actor{}, databaseError(err)
		}
		finished = true
		state := &verifiedRequest{token: token, identity: identity}
		return context.WithValue(request.Context(), verifiedRequestKey{}, state), actor, nil
	}
	ctx, identity, err := s.auth.RequestIdentity(request)
	if err != nil {
		return ctx, erpwire.Actor{}, err
	}
	preferred := ""
	if cookie, err := request.Cookie("active_org"); err == nil {
		preferred = cookie.Value
	}
	transaction, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return ctx, erpwire.Actor{}, databaseError(err)
	}
	finished := false
	defer rollbackUnlessFinished(transaction, &finished)
	if err := bindIdentity(ctx, transaction, identity); err != nil {
		return ctx, erpwire.Actor{}, err
	}
	var membership erpwire.Membership
	membership.UserID = identity.UserID
	var role string
	err = transaction.QueryRow(ctx, `select m.org_id::text, m.role::text, o.name
from public.memberships m join public.organizations o on o.id=m.org_id
where m.user_id=$1::uuid and m.deactivated_at is null
order by case when m.org_id::text=$2 then 0 else 1 end, m.created_at, m.org_id
limit 1`, identity.UserID, preferred).Scan(&membership.OrgID, &role, &membership.OrgName)
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, erpwire.Actor{}, ErrNoWorkspace
	}
	if err != nil {
		return ctx, erpwire.Actor{}, databaseError(err)
	}
	membership.Role = erpwire.Role(role)
	if err := transaction.QueryRow(ctx, workspaceAccessSQL, membership.OrgID).Scan(&membership.Permissions, &membership.RoleGrants, &membership.OperatingSite); err != nil {
		return ctx, erpwire.Actor{}, databaseError(err)
	}
	_, operator := s.operators[identity.UserID]
	actor, err := erpwire.BindActor(identity, membership, operator, s.auth.now())
	if err != nil {
		return ctx, erpwire.Actor{}, err
	}
	if err := transaction.Commit(ctx); err != nil {
		return ctx, erpwire.Actor{}, databaseError(err)
	}
	finished = true
	return ctx, actor, nil
}

func bindIdentity(ctx context.Context, tx pgx.Tx, identity erpwire.VerifiedIdentity) error {
	claims, err := json.Marshal(struct {
		SessionID string            `json:"session_id,omitempty"`
		Subject   string            `json:"sub"`
		Role      string            `json:"role"`
		Email     string            `json:"email"`
		Assurance erpwire.Assurance `json:"aal"`
		Expires   int64             `json:"exp"`
	}{identity.SessionID, identity.UserID, "authenticated", identity.Email, identity.Assurance, identity.ExpiresAt.Unix()})
	if err != nil {
		return erpwire.ErrAuthUnavailable
	}
	if _, err := tx.Exec(ctx, "set local role authenticated"); err != nil {
		return databaseError(err)
	}
	_, err = tx.Exec(ctx, `select set_config('request.jwt.claims',$1,true), set_config('request.jwt.claim.sub',$2,true), set_config('request.jwt.claim.role','authenticated',true)`, string(claims), identity.UserID)
	return databaseError(err)
}

func rollbackUnlessFinished(tx pgx.Tx, finished *bool) {
	if *finished {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = tx.Rollback(ctx)
}

type transaction struct {
	tx       pgx.Tx
	store    *Store
	actor    erpwire.Actor
	deadline time.Time
}

type readTransaction struct{ transaction *transaction }
type writeTransaction struct{ transaction *transaction }

func derefString(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// beginVerifiedTx verifies the bearer JWT locally with 0 GoTrue HTTP hops,
// starts ONE repeatable-read transaction, binds SET LOCAL ROLE authenticated +
// verified JWT claims, and resolves live session, ban, MFA factor, and
// active workspace authority via public.session_context in that same transaction.
func (s *Store) beginVerifiedTx(ctx context.Context, token string, preferredOrgID string, readOnly bool) (*transaction, erpwire.VerifiedIdentity, erpwire.Actor, error) {
	claims, err := s.auth.verifyLocalJWT(token)
	if err != nil {
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, err
	}
	if s.pool == nil {
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, errors.New("store pool unavailable")
	}
	mode := pgx.ReadWrite
	if readOnly {
		mode = pgx.ReadOnly
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: mode})
	if err != nil {
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, databaseError(err)
	}
	transferred := false
	defer rollbackUnlessFinished(tx, &transferred)
	if err := bindIdentity(ctx, tx, erpwire.VerifiedIdentity{
		SessionID: claims.SessionID,
		UserID:    claims.Subject,
		Email:     claims.Email,
		Assurance: claims.Assurance,
		ExpiresAt: time.Unix(claims.Expires, 0).UTC(),
	}); err != nil {
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, err
	}
	var preferred any
	if uuid.Validate(preferredOrgID) == nil {
		preferred = preferredOrgID
	}
	mfaRequired := !s.auth.mfaOptional
	var (
		sessionValid    bool
		userID          *string
		sessionID       *string
		email           *string
		assurance       *string
		hasVerifiedTOTP bool
		orgID           *string
		orgName         *string
		role            *string
		permissions     []string
		roleGrants      []erpwire.RoleGrant
		operatingSite   string
		segment         *string
		locale          *string
		displayMode     *string
		ssoOrgID        *string
	)
	err = tx.QueryRow(ctx,
		`select session_valid, user_id::text, session_id, email, assurance, has_verified_totp, org_id::text, org_name, role::text, permissions, segment, locale, display_mode, sso_org_id::text, `+roleGrantsSQL+`, `+operatingSiteSQL+` from public.session_context($1::uuid, $2::boolean) s`,
		preferred, mfaRequired,
	).Scan(&sessionValid, &userID, &sessionID, &email, &assurance, &hasVerifiedTOTP, &orgID, &orgName, &role, &permissions, &segment, &locale, &displayMode, &ssoOrgID, &roleGrants, &operatingSite)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, erpwire.ErrUnauthenticated
	}
	if err != nil {
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, databaseError(err)
	}
	uid := derefString(userID)
	if !sessionValid || uid == "" || uid != claims.Subject {
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, erpwire.ErrUnauthenticated
	}
	switch derefString(assurance) {
	case "allowed":
	case "step-up", "enroll":
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, erpwire.ErrStepUpRequired
	case "unavailable":
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, erpwire.ErrAuthUnavailable
	default:
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, erpwire.ErrAuthUnavailable
	}
	resolvedOrg := derefString(orgID)
	if resolvedOrg == "" {
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, ErrNoWorkspace
	}
	_, _, _, _ = segment, locale, displayMode, ssoOrgID
	identity := erpwire.VerifiedIdentity{
		SessionID:         claims.SessionID,
		UserID:            uid,
		Email:             derefString(email),
		Assurance:         claims.Assurance,
		ExpiresAt:         time.Unix(claims.Expires, 0).UTC(),
		FactorStateKnown:  true,
		HasVerifiedFactor: hasVerifiedTOTP,
	}
	if sid := derefString(sessionID); sid != "" {
		identity.SessionID = sid
	}
	_, operator := s.operators[identity.UserID]
	actor, err := erpwire.BindActor(identity, erpwire.Membership{
		UserID:        identity.UserID,
		OrgID:         resolvedOrg,
		OrgName:       derefString(orgName),
		Role:          erpwire.Role(derefString(role)),
		Permissions:   permissions,
		RoleGrants:    roleGrants,
		OperatingSite: operatingSite,
	}, operator, s.auth.now())
	if err != nil {
		return nil, erpwire.VerifiedIdentity{}, erpwire.Actor{}, err
	}
	transferred = true
	return &transaction{tx: tx, store: s, actor: actor, deadline: identity.ExpiresAt}, identity, actor, nil
}

func (s *Store) beginActor(ctx context.Context, actor erpwire.Actor, readOnly bool) (*transaction, error) {
	if s.auth.localMode() {
		if err := actor.Validate(s.auth.now()); err != nil {
			return nil, err
		}
		state, ok := ctx.Value(verifiedRequestKey{}).(*verifiedRequest)
		if !ok || state == nil || state.token == "" {
			return nil, erpwire.ErrUnauthenticated
		}
		tx, _, liveActor, err := s.beginVerifiedTx(ctx, state.token, actor.OrgID(), readOnly)
		if err != nil {
			if errors.Is(err, ErrNoWorkspace) {
				return nil, erpwire.ErrIdentityChanged
			}
			return nil, err
		}
		if liveActor.UserID() != actor.UserID() || liveActor.OrgID() != actor.OrgID() ||
			liveActor.Role() != actor.Role() || liveActor.Assurance() != actor.Assurance() || !actor.SameAccess(liveActor) {
			rollbackCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = tx.tx.Rollback(rollbackCtx)
			cancel()
			return nil, erpwire.ErrIdentityChanged
		}
		return tx, nil
	}
	if err := actor.Validate(s.auth.now()); err != nil {
		return nil, err
	}
	identity, err := s.auth.reverify(ctx)
	if err != nil {
		return nil, err
	}
	if identity.UserID != actor.UserID() || identity.Assurance != actor.Assurance() || identity.Email != actor.Email() {
		return nil, erpwire.ErrIdentityChanged
	}
	if !identity.FactorStateKnown {
		return nil, erpwire.ErrAuthUnavailable
	}
	if identity.HasVerifiedFactor && identity.Assurance != erpwire.AAL2 {
		return nil, erpwire.ErrStepUpRequired
	}
	mode := pgx.ReadWrite
	if readOnly {
		mode = pgx.ReadOnly
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: mode})
	if err != nil {
		return nil, databaseError(err)
	}
	transferred := false
	defer rollbackUnlessFinished(tx, &transferred)
	if err := bindIdentity(ctx, tx, identity); err != nil {
		return nil, err
	}
	var role string
	err = tx.QueryRow(ctx, `select role::text from public.memberships where user_id=$1::uuid and org_id=$2::uuid and deactivated_at is null`, identity.UserID, actor.OrgID()).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, erpwire.ErrIdentityChanged
	}
	if err != nil {
		return nil, databaseError(err)
	}
	if erpwire.Role(role) != actor.Role() {
		return nil, erpwire.ErrIdentityChanged
	}
	membership := erpwire.Membership{UserID: actor.UserID(), OrgID: actor.OrgID(), OrgName: actor.OrgName(), Role: actor.Role()}
	if err := tx.QueryRow(ctx, workspaceAccessSQL, actor.OrgID()).Scan(&membership.Permissions, &membership.RoleGrants, &membership.OperatingSite); err != nil {
		return nil, databaseError(err)
	}
	liveActor, err := erpwire.BindActor(identity, membership, actor.Operator(), s.auth.now())
	if err != nil {
		return nil, err
	}
	if !actor.SameAccess(liveActor) {
		return nil, erpwire.ErrIdentityChanged
	}
	transferred = true
	return &transaction{tx: tx, store: s, actor: liveActor, deadline: identity.ExpiresAt}, nil
}

func (s *Store) Read(ctx context.Context, actor erpwire.Actor, operation func(erpwire.ReadTx) error) error {
	if operation == nil {
		return ErrInvalidInput
	}
	tx, err := s.beginActor(ctx, actor, true)
	if err != nil {
		return err
	}
	finished := false
	defer rollbackUnlessFinished(tx.tx, &finished)
	if err := operation(&readTransaction{transaction: tx}); err != nil {
		return err
	}
	if err := actor.Validate(s.auth.now()); err != nil {
		return err
	}
	if err := tx.tx.Commit(ctx); err != nil {
		return databaseError(err)
	}
	finished = true
	return nil
}

func (s *Store) Write(ctx context.Context, actor erpwire.Actor, operation func(erpwire.WriteTx) error) error {
	if operation == nil {
		return ErrInvalidInput
	}
	tx, err := s.beginActor(ctx, actor, false)
	if err != nil {
		return err
	}
	finished := false
	defer rollbackUnlessFinished(tx.tx, &finished)
	capability := erpwire.Capability("record:write")
	if tx.actor.Auditor() && erpwire.OwnRecordWrite(ctx) {
		capability = "" // still validates the session; the command itself files only the auditor's own record
	}
	if err := tx.actor.Authorize(capability, s.auth.now()); err != nil {
		return err
	}
	if err := operation(&writeTransaction{transaction: tx}); err != nil {
		return err
	}
	if err := actor.Validate(s.auth.now()); err != nil {
		return err
	}
	if err := tx.tx.Commit(ctx); err != nil {
		return databaseError(err)
	}
	finished = true
	return nil
}

// queryContext honors caller cancellation and never lets a SQL query outlive
// the authenticated bearer. Ordinary HTTP deadlines already tighter than token
// expiry are reused without allocating another timer/context.
func (tx *transaction) queryContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok && !tx.deadline.Before(deadline) {
		return ctx, noCancel
	}
	return context.WithDeadline(ctx, tx.deadline)
}

func noCancel() {}

func (tx *readTransaction) Select(ctx context.Context, query erpwire.Select) (erpwire.Selection, error) {
	return tx.transaction.selectRows(ctx, query)
}
func (tx *writeTransaction) Select(ctx context.Context, query erpwire.Select) (erpwire.Selection, error) {
	return tx.transaction.selectRows(ctx, query)
}
func (tx *readTransaction) ReadRPC(ctx context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	if !readRPCAllowed(name) {
		return nil, erpwire.ErrForbidden
	}
	if name == "clinic_appointment_command" {
		cmd, _ := args["p_command"].(string)
		if cmd != "workspace" {
			return nil, erpwire.ErrForbidden
		}
	}
	return tx.transaction.call(ctx, name, args)
}
func readRPCAllowed(name string) bool {
	switch name {
	case "hospital_desk_queue", "planner_read", "my_work", "team_work", "hand_over_options", "my_cases", "workflow_live", "workflow_metrics", "workflow_today", "workflow_push_registered", "my_expense_approver", "expense_picture", "expense_seen_before":
		return true
	case "workspace_acl", "ai_bot_acl_subjects", "my_reminders", "ai_team", "ai_inbox", "my_ai_routines", "expense_approval_assignments", "read_financial_settings", "assistant_invoice_snapshot", "assistant_finance_snapshot", "assistant_workspace_profiles", "chat_author_names", "chat_discover", "list_finance_lock_reopen_requests", "record_activity_assignees", "audit_crosscheck_assignees", "audit_ocr_attachment", "company_arcade_snapshot", "ops_health_snapshot", "recent_flows", "scene_counts", "customer_segments_overview", "customer_segment_preview", "customer_broadcast_list", "customer_broadcast_status", "learning_catalog", "list_clinic_charts", "clinic_appointment_command", "knowledge_index_candidates", "knowledge_search", "knowledge_vector_available", "kb_article_neighbours", "kb_suggestions", "kb_manage_context", "kb_article_history", "kb_audit_feed", "operating_site_remembered", "crm_assigned_client_ids", "hr_staff_roles", "hr_approvers", "hr_leave_quotas", "org_unit_staff", "erp_lot_trace", "erp_hr_leave_request_ids":
		return true
	default:
		return false
	}
}
func (tx *writeTransaction) Command(ctx context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	return tx.transaction.call(ctx, name, args)
}

var _ erpwire.ReadStore = (*Store)(nil)
var _ erpwire.Store = (*Store)(nil)
