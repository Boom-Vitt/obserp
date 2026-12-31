package erpwire

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrUnauthenticated = errors.New("authentication required")
	ErrForbidden       = errors.New("operation not permitted")
	ErrStepUpRequired  = errors.New("verified multi-factor session required")
	ErrAuthUnavailable = errors.New("authentication assurance unavailable")
	ErrIdentityChanged = errors.New("workspace membership or identity changed")
	ErrNotFound        = errors.New("record not found")
)

type Assurance string

const (
	AAL1 Assurance = "aal1"
	AAL2 Assurance = "aal2"
)

// VerifiedIdentity is produced only by live authentication of the SAME bearer
// token whose claims supply subject, assurance and expiry. Decoded JWT payloads,
// request JSON, browser role flags and model output are not verified identities.
// FactorStateKnown is true only after a successful live factor-state read.
// No bearer token or provider/admin credential belongs in this public contract.
type VerifiedIdentity struct {
	SessionID         string
	UserID            string
	Email             string
	Assurance         Assurance
	ExpiresAt         time.Time
	FactorStateKnown  bool
	HasVerifiedFactor bool
}

// Membership comes from a live, RLS-bound database lookup, never a client-supplied
// role, org name or permissions. Its user must match the authenticated subject.
type Membership struct {
	UserID      string
	OrgID       string
	OrgName     string
	Role        Role
	Permissions []string
	// Nil is the legacy, unscoped membership contract. A database snapshot
	// with no assignments must supply an empty (non-nil) slice.
	RoleGrants []RoleGrant
	// OperatingSite is the member's saved site choice. BindActor honors it
	// only while a live grant in RoleGrants covers it.
	OperatingSite string
}

// Actor is request authority, not a DTO: its private fields cannot be populated
// by JSON decoding. A zero Actor cannot authorize ERP reads or writes.
// Stores must recheck identity expiry, live membership/role and MFA before each
// transaction, including a later tool call in the same long-running AI request.
type Actor struct {
	userID            string
	email             string
	orgID             string
	orgName           string
	role              Role
	assurance         Assurance
	expiresAt         time.Time
	hasVerifiedFactor bool
	operator          bool
	permissions       map[string]struct{}
	grants            []RoleGrant
	auditor           bool
	selection         SiteSelection
	// capabilities holds the catalog keys outside the module actions (kb:ask, kb:publish, ...).
	// They are membership-wide, so site-bound module access rules never filter them.
	capabilities map[string]struct{}
}

// BindActor is called after live provider authentication and active-workspace
// membership verification. machineOperator is resolved separately from trusted
// native operator configuration; being a workspace owner does not grant it.
func BindActor(identity VerifiedIdentity, membership Membership, machineOperator bool, now time.Time) (Actor, error) {
	if uuid.Validate(identity.UserID) != nil || identity.ExpiresAt.IsZero() || !now.Before(identity.ExpiresAt) {
		return Actor{}, ErrUnauthenticated
	}
	if !identity.FactorStateKnown || (identity.Assurance != AAL1 && identity.Assurance != AAL2) {
		return Actor{}, ErrAuthUnavailable
	}
	if identity.HasVerifiedFactor && identity.Assurance != AAL2 {
		return Actor{}, ErrStepUpRequired
	}
	if membership.UserID != identity.UserID || uuid.Validate(membership.OrgID) != nil || !membership.Role.Valid() {
		return Actor{}, ErrForbidden
	}
	a := Actor{
		userID: identity.UserID, email: identity.Email,
		orgID: membership.OrgID, orgName: membership.OrgName, role: membership.Role,
		assurance: identity.Assurance, expiresAt: identity.ExpiresAt,
		hasVerifiedFactor: identity.HasVerifiedFactor, operator: machineOperator,
		capabilities: catalogCapabilities(membership.Permissions),
	}
	a.bindAccess(membership)
	return a, nil
}

func (a Actor) UserID() string          { return a.userID }
func (a Actor) Email() string           { return a.email }
func (a Actor) OrgID() string           { return a.orgID }
func (a Actor) OrgName() string         { return a.orgName }
func (a Actor) Role() Role              { return a.role }
func (a Actor) HasVerifiedFactor() bool { return a.hasVerifiedFactor }
func (a Actor) Assurance() Assurance    { return a.assurance }
func (a Actor) Operator() bool          { return a.operator }
func (a Actor) ExpiresAt() time.Time    { return a.expiresAt }

// Validate checks the immutable binding, not live membership revocation. The
// authenticated store must check the latter again inside each transaction.
func (a Actor) Validate(now time.Time) error {
	if a.userID == "" || a.orgID == "" || !a.role.Valid() || !now.Before(a.expiresAt) {
		return ErrUnauthenticated
	}
	if a.hasVerifiedFactor && a.assurance != AAL2 {
		return ErrStepUpRequired
	}
	return nil
}

// Authorize treats an empty capability as an ordinary authenticated workspace
// operation. A nonempty unknown capability fails closed.
func (a Actor) Authorize(capability Capability, now time.Time) error {
	if err := a.Validate(now); err != nil {
		return err
	}
	if capability != "" && !Can(a.role, capability) {
		return ErrForbidden
	}
	if a.auditor && capability != "" && capability != "audit:view" && capability != "profit:view" {
		return ErrForbidden
	}
	return nil
}

// Auditor reports an internal_audit grant, which drops every mutating module action.
func (a Actor) Auditor() bool { return a.auditor }

type ownRecordKey struct{}

// WithOwnRecordWrite marks the self-service command that files the caller's own leave or expense. The store lets an
// auditor write only under this mark (owner 2026-12-08), and erp_ess_submit checks the same in SQL. Set it nowhere else.
func WithOwnRecordWrite(ctx context.Context) context.Context {
	return context.WithValue(ctx, ownRecordKey{}, true)
}

// OwnRecordWrite reports the WithOwnRecordWrite mark.
func OwnRecordWrite(ctx context.Context) bool { return ctx.Value(ownRecordKey{}) == true }

// HasPermission reports whether the live database permission snapshot holds
// key, for catalog capabilities outside the module actions (e.g. "kb:publish").
func (a Actor) HasPermission(key string) bool {
	_, ok := a.capabilities[key]
	return ok
}

func catalogCapabilities(keys []string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, key := range keys {
		module, action, _ := strings.Cut(key, ":")
		switch action {
		case "", "access", "create", "edit", "approve", "delete":
			continue // module actions go through AuthorizeModule
		}
		if module != "" {
			out[key] = struct{}{}
		}
	}
	return out
}

// AuthorizeModule checks the live database permission snapshot in addition to
// identity. Callers retain their existing capability and record-level checks.
func (a Actor) AuthorizeModule(module, action string, now time.Time) error {
	if err := a.Validate(now); err != nil {
		return err
	}
	switch action {
	case "access", "create", "edit", "approve", "delete":
	default:
		return ErrForbidden
	}
	if _, ok := a.permissions[module+":access"]; !ok {
		return ErrForbidden
	}
	if _, ok := a.permissions[module+":"+action]; !ok {
		return ErrForbidden
	}
	return nil
}
