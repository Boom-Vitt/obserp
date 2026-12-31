package main

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

var (
	ErrEmailExists  = errEmailAlreadyExists
	errLastOwner    = errors.New("last_owner_protected")
	errDemoteOwner  = errors.New("demote_owner_before_suspend")
	errAccountInput = errors.New("invalid_account")
)

func governanceRole(a erpwire.Actor) string {
	if a.Role() != erpwire.Owner && a.Role() != erpwire.Admin && slices.Contains(a.Access().Roles, "technology_ops") {
		return "technology_ops"
	}
	return string(a.Role())
}

func execReader(a erpwire.Actor) bool {
	return !a.Auditor() && slices.ContainsFunc(a.Access().Roles, func(key string) bool { return key == "grp_exec" || key == "grp_cfo" || key == "site_exec" })
}

func privileged(base string, roles []string) bool {
	return base == "owner" || base == "admin" || slices.Contains(roles, "owner") || slices.Contains(roles, "admin") || slices.Contains(roles, "technology_ops")
}

var policyKeys = []string{"it_can_create_bots", "it_can_train_bots", "it_can_publish_bots_without_owner", "it_can_manage_external_apis", "it_can_create_staff_accounts", "it_can_view_staff_chats_redacted"}

func defaultITPolicy() erpwire.Row {
	return erpwire.Row{
		"it_can_create_bots":                true,
		"it_can_train_bots":                 true,
		"it_can_publish_bots_without_owner": false,
		"it_can_manage_external_apis":       true,
		"it_can_create_staff_accounts":      false,
		"it_can_view_staff_chats_redacted":  true,
	}
}

func (rt *daemonRuntime) itPolicy(ctx context.Context, a erpwire.Actor) (erpwire.Row, error) {
	if rt.erpStore == nil {
		return nil, erpwire.ErrForbidden
	}
	p := defaultITPolicy()
	err := rt.erpStore.Read(ctx, a, func(tx erpwire.ReadTx) error {
		sel, err := tx.Select(ctx, erpwire.Select{Table: "workspace_it_policies", Columns: policyKeys, Where: orgWhere(a), Limit: 1})
		if err != nil {
			return err
		}
		if len(sel.Rows) > 0 {
			for _, key := range policyKeys {
				p[key] = sel.Rows[0][key] == true
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

func orgWhere(a erpwire.Actor) []erpwire.Predicate {
	return []erpwire.Predicate{{Column: "org_id", Op: erpwire.Equal, Value: a.OrgID()}}
}

func auditRow(a erpwire.Actor, action, kind, id string) erpwire.Row {
	return erpwire.Row{
		"id":            uuid.NewString(),
		"org_id":        a.OrgID(),
		"actor_user_id": a.UserID(),
		"actor_role":    governanceRole(a),
		"action":        action,
		"target_type":   kind,
		"target_id":     id,
		"summary":       action,
		"created_at":    time.Now().UTC().Format(time.RFC3339Nano),
	}
}

func writeGovernanceAudit(ctx context.Context, tx erpwire.WriteTx, a erpwire.Actor, action, kind, id string) error {
	_, err := tx.Insert(ctx, erpwire.Insert{Table: "it_governance_audit", Rows: []erpwire.Row{auditRow(a, action, kind, id)}, NoReturning: true})
	return err
}

func (rt *daemonRuntime) handleGovernance(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ctx, a, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		role := governanceRole(a)
		path := strings.TrimPrefix(r.URL.Path, "/api/v2/workspace/")
		if path == "custom-roles/ai-team" && !a.Auditor() {
			rt.aiTeam(ctx, w, r, a)
			return
		}
		readOwnRoles := r.Method == "GET" && (path == "custom-roles" || path == "custom-roles/")
		if a.Auditor() || !readOwnRoles && role != "owner" && role != "admin" && role != "technology_ops" {
			rpcutil.WriteError(w, erpwire.ErrForbidden)
			return
		}
		if path == "it-audit" {
			if !rpcutil.RequireMethod(w, r, "GET") {
				return
			}
			if role != "owner" {
				rpcutil.WriteError(w, erpwire.ErrForbidden)
				return
			}
			limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
			if limit < 1 || limit > 200 {
				limit = 50
			}
			items := []erpwire.Row{}
			var err error
			if rt.memERP != nil {
				names := map[string]string{}
				for _, m := range rt.memERP.accountDirectory(a).Members {
					names[m.ID] = m.Name
				}
				err = rt.memERP.Read(ctx, a, func(tx erpwire.ReadTx) error {
					rows, e := tx.Select(ctx, erpwire.Select{Table: "it_governance_audit", Where: orgWhere(a), Order: []erpwire.Order{{Column: "created_at", Descending: true}}, Limit: limit})
					for _, row := range rows.Rows {
						row["actor_name"] = names[stringValue(row["actor_user_id"])]
						items = append(items, row)
					}
					return e
				})
			} else {
				err = rt.withInboxAuthTx(ctx, r, a, true, func(tx pgx.Tx) error {
					rows, e := tx.Query(ctx, `select to_jsonb(a) || jsonb_build_object('actor_name',coalesce(p.full_name,''))
					 from public.it_governance_audit a left join public.profiles p on p.id=a.actor_user_id
					 where a.org_id=$1 order by a.created_at desc limit $2`, a.OrgID(), limit)
					if e != nil {
						return e
					}
					defer rows.Close()
					for rows.Next() {
						var item erpwire.Row
						if e := rows.Scan(&item); e != nil {
							return e
						}
						items = append(items, item)
					}
					return rows.Err()
				})
			}
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			rpcutil.WriteJSON(w, 200, erpwire.Row{"items": items, "org_id": a.OrgID()})
			return
		}
		p, err := rt.itPolicy(ctx, a)
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if path == "custom-roles" || strings.HasPrefix(path, "custom-roles/") {
			rt.workspaceCustomRoles(ctx, w, r, a, path)
			return
		}
		if path == "it-policy" {
			if !rpcutil.RequireMethod(w, r, "GET", "PATCH") {
				return
			}
			if r.Method == "PATCH" {
				if role != "owner" {
					rpcutil.WriteError(w, erpwire.ErrForbidden)
					return
				}
				var patch erpwire.Row
				if rpcutil.DecodeJSON(r, 4096, &patch) != nil || len(patch) == 0 {
					rpcutil.WriteError(w, erpwire.ErrBadArguments)
					return
				}
				for k, v := range patch {
					if _, ok := v.(bool); !ok || !slices.Contains(policyKeys, k) {
						rpcutil.WriteError(w, erpwire.ErrBadArguments)
						return
					}
					p[k] = v
				}
				err = rt.erpStore.Write(ctx, a, func(tx erpwire.WriteTx) error {
					rows, err := tx.Update(ctx, "workspace_it_policies", patch, orgWhere(a), policyKeys)
					if err != nil {
						return err
					}
					if len(rows) == 0 {
						p["org_id"] = a.OrgID()
						if _, err = tx.Insert(ctx, erpwire.Insert{Table: "workspace_it_policies", Rows: []erpwire.Row{p}, Returning: policyKeys}); err != nil {
							return err
						}
					} else {
						p = rows[0]
					}
					return writeGovernanceAudit(ctx, tx, a, "policy.update", "workspace", a.OrgID())
				})
				if err != nil {
					rpcutil.WriteError(w, err)
					return
				}
			}
			p["org_id"] = a.OrgID()
			rpcutil.WriteJSON(w, 200, p)
			return
		}
		rt.workspaceAccounts(ctx, w, r, a, path, p, nowFn())
	}
}

type accountRequest struct {
	CustomRoleIDs []string `json:"custom_role_ids,omitempty"`
	Name          string   `json:"name"`
	Email         string   `json:"email"`
	Base          string   `json:"base_role"`
	Roles         []string `json:"roles"`
	Branches      []string `json:"branches"`
	Bots          []string `json:"bot_ids"`
	Mode          string   `json:"credential_mode"`
	MFA           string   `json:"mfa_mode"`
	Active        *bool    `json:"active"`
}

type accountChange struct {
	accountRequest
	ID           string    `json:"id"`
	Action       string    `json:"action"`
	PasswordHash string    `json:"-"`
	InviteHash   string    `json:"-"`
	Expires      time.Time `json:"-"`
}

type accountMember struct {
	SiteCodes     []string `json:"site_codes"`
	CustomRoleIDs []string `json:"custom_role_ids"`
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Email         string   `json:"email"`
	Base          string   `json:"base_role"`
	Roles         []string `json:"roles"`
	Branches      []string `json:"branches"`
	Bots          []string `json:"bot_ids"`
	Active        bool     `json:"active"`
	MustChange    bool     `json:"must_change_password"`
	MFA           string   `json:"mfa_mode"`
	LastSignIn    string   `json:"last_sign_in_at,omitempty"`
}

type accountDirectory struct {
	Roles    []erpwire.Row   `json:"roles"`
	Branches []erpwire.Row   `json:"branches"`
	Bots     []erpwire.Row   `json:"bots"`
	Members  []accountMember `json:"members"`
}

func (rt *daemonRuntime) workspaceAccounts(ctx context.Context, w http.ResponseWriter, r *http.Request, a erpwire.Actor, path string, p erpwire.Row, now time.Time) {
	role := governanceRole(a)
	owner, it := role == "owner", role == "technology_ops"
	canCreate := owner || role == "admin" || it && p["it_can_create_staff_accounts"] == true
	var change accountChange
	if path == "accounts" {
		if !rpcutil.RequireMethod(w, r, "GET", "POST") {
			return
		}
		if r.Method == "POST" {
			change.Action = "create"
			change.ID = uuid.NewString()
		}
	} else {
		parts := strings.Split(path, "/")
		if len(parts) != 3 || uuid.Validate(parts[1]) != nil || !slices.Contains([]string{"status", "roles", "reset-password", "custom-roles"}, parts[2]) {
			rpcutil.WriteError(w, erpwire.ErrNotFound)
			return
		}
		change.ID, change.Action = parts[1], parts[2]
		method := "PATCH"
		if change.Action == "custom-roles" {
			method = "PUT"
		}
		if change.Action == "reset-password" {
			method = "POST"
		}
		if !rpcutil.RequireMethod(w, r, method) {
			return
		}
	}
	if change.Action != "" && change.Action != "custom-roles" && (!canCreate || it && change.Action != "create") {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	var dir accountDirectory
	var store *PGAuthStore
	var err error
	if rt.memERP != nil {
		dir = rt.memERP.accountDirectory(a)
	} else {
		var ok bool
		store, ok = rt.authStore.(*PGAuthStore)
		if !ok || store == nil || store.pool == nil {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}
		err = store.pool.QueryRow(ctx, "select public.account_directory($1,$2)", a.OrgID(), a.UserID()).Scan(&dir)
	}
	if err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if change.Action == "custom-roles" {
		var body struct {
			IDs []string `json:"custom_role_ids"`
		}
		if err := rpcutil.DecodeJSON(r, 32768, &body); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if err := rt.replaceCustomRoles(ctx, a, dir, change.ID, body.IDs); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		rpcutil.WriteJSON(w, 200, erpwire.Row{"user_id": change.ID, "custom_role_ids": body.IDs})
		return
	}
	if change.Action == "" {
		rpcutil.WriteJSON(w, 200, erpwire.Row{
			"org_id":              a.OrgID(),
			"is_owner":            owner,
			"is_it_admin":         it,
			"can_create_accounts": canCreate,
			"roles":               dir.Roles,
			"branches":            dir.Branches,
			"bots":                dir.Bots,
			"members":             dir.Members,
		})
		return
	}
	if err = rpcutil.DecodeJSON(r, 32*1024, &change.accountRequest); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	if it && len(change.Bots) > 0 {
		rpcutil.WriteError(w, erpwire.ErrForbidden)
		return
	}
	if err = change.validate(dir, role); err != nil {
		writeAccountError(w, err)
		return
	}
	if len(change.CustomRoleIDs) > 0 {
		if change.Action != "create" {
			rpcutil.WriteError(w, erpwire.ErrBadArguments)
			return
		}
		if err := rt.checkCustomAssignment(ctx, a, change.CustomRoleIDs); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
	}
	result := erpwire.Row{}
	if change.Action == "create" || change.Action == "reset-password" {
		token, err := randomURLToken(32)
		if err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if change.Mode == "temp_password" {
			password := "Aa7!" + token
			change.PasswordHash, err = nativeauth.HashPasswordArgon2id(password)
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			result["temp_password"] = password
		} else {
			change.InviteHash = nativeauth.InviteDigest(token)
			change.Expires = now.UTC().Add(24 * time.Hour)
			result["invite_token"], result["invite_path"], result["invite_expires_at"] = token, "/invite#token="+token, change.Expires
		}
	}
	var member accountMember
	var revoked int
	if rt.memERP != nil {
		member, revoked, err = rt.memERP.changeAccount(a, change)
	} else {
		switch change.Action {
		case "create":
			member, err = store.CreateOrgMemberUser(ctx, a.OrgID(), a.UserID(), change)
		case "status":
			if *change.Active {
				member, revoked, err = store.UnsuspendUser(ctx, a.OrgID(), a.UserID(), change.ID)
			} else {
				member, revoked, err = store.SuspendUser(ctx, a.OrgID(), a.UserID(), change.ID)
			}
		default:
			member, revoked, err = store.changeAccount(ctx, a.OrgID(), a.UserID(), change)
		}
	}
	if err != nil {
		writeAccountError(w, err)
		return
	}
	rt.erpSummaries.invalidate(a.OrgID())
	if change.Action != "reset-password" {
		result["member"] = member
	}
	if change.Action == "status" {
		result["sessions_revoked"] = revoked
	}
	status := 200
	if change.Action == "create" {
		status = 201
	}
	rpcutil.WriteJSON(w, status, result)
}

func writeAccountError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrEmailExists):
		rpcutil.WriteJSON(w, 409, erpwire.Row{"error": "email_already_exists"})
	case errors.Is(err, errLastOwner), errors.Is(err, errDemoteOwner), errors.Is(err, errAccountInput):
		rpcutil.WriteJSON(w, 422, erpwire.Row{"error": err.Error()})
	default:
		rpcutil.WriteError(w, err)
	}
}

func (c *accountChange) validate(dir accountDirectory, role string) error {
	if c.Action != "create" {
		var target *accountMember
		owners := 0
		for i, m := range dir.Members {
			if m.ID == c.ID {
				target = &dir.Members[i]
			}
			if m.Active && m.Base == "owner" {
				owners++
			}
		}
		if target == nil {
			return erpwire.ErrNotFound
		}
		if role != "owner" && privileged(target.Base, target.Roles) {
			return erpwire.ErrForbidden
		}
		if c.Action == "status" && c.Active == nil {
			return errAccountInput
		}
		if target.Base == "owner" && c.Action == "status" && !*c.Active {
			return errDemoteOwner
		}
		if target.Base == "owner" && target.Active && owners == 1 && c.Action == "roles" && c.Base != "owner" {
			return errLastOwner
		}
	}
	if c.Action == "create" || c.Action == "reset-password" {
		if c.Mode != "temp_password" && c.Mode != "invite_link" {
			return errAccountInput
		}
	}
	if c.Action == "create" {
		c.Email = strings.ToLower(strings.TrimSpace(c.Email))
		c.Name = strings.TrimSpace(c.Name)
		addr, err := mail.ParseAddress(c.Email)
		if err != nil || addr.Address != c.Email || len(c.Email) > 254 || len(c.Name) > 240 || c.Name == "" {
			return errAccountInput
		}
		if c.MFA == nativeauth.GuestMFA {
			return erpwire.ErrForbidden
		} else if c.MFA != "enroll_first_login" {
			return errAccountInput
		}
		if len(c.Bots) > 200 {
			return errAccountInput
		}
		for i, id := range c.Bots {
			if slices.Contains(c.Bots[:i], id) || !slices.ContainsFunc(dir.Bots, func(b erpwire.Row) bool { return b["id"] == id && b["visibility"] != "private" }) {
				return errAccountInput
			}
		}
	}
	if c.Action == "roles" || c.Action == "create" {
		if role != "owner" && privileged(c.Base, c.Roles) || role == "technology_ops" && c.Base != "member" {
			return erpwire.ErrForbidden
		}
		if !erpwire.Role(c.Base).Valid() || len(c.Roles) > 32 || len(c.Branches) > 200 {
			return errAccountInput
		}
		if len(c.Roles) == 0 {
			c.Roles = []string{c.Base}
		}
		if c.Base != "member" && !slices.Contains(c.Roles, c.Base) {
			c.Roles = append(c.Roles, c.Base)
		}
		for i, key := range c.Roles {
			if slices.Contains(c.Roles[:i], key) || !slices.ContainsFunc(dir.Roles, func(v erpwire.Row) bool {
				return v["key"] == key && (v["base_role"] == "member" || v["base_role"] == c.Base)
			}) {
				return errAccountInput
			}
		}
		for i, b := range c.Branches {
			if slices.Contains(c.Branches[:i], b) || !slices.ContainsFunc(dir.Branches, func(v erpwire.Row) bool { return v["code"] == b }) {
				return errAccountInput
			}
		}
	}
	return nil
}
