package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/gworkspace"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	gwStatusPath   = "/api/v2/integrations/google-workspace/status"
	gwDLPCheckPath = "/api/v2/integrations/google-workspace/dlp-check"

	gwDefaultSyncInterval = 5 * time.Minute
)

// gwBannedUntil marks an offboarded account. It is a fixed instant so that a
// shorter ban already on the account is extended once and then left alone,
// and finite because the auth store cannot read 'infinity'.
var gwBannedUntil = time.Date(9999, 12, 31, 0, 0, 0, 0, time.UTC)

// gworkspaceIntegration is the Google Workspace state of one daemon. It is
// configured from OBSERP_GWORKSPACE_* and OBSERP_SMTP_RELAY_* once at start.
type gworkspaceIntegration struct {
	rt           *daemonRuntime
	domain       string
	ssoReady     bool
	relay        gworkspace.RelayConfig
	relayError   string
	audit        *gworkspace.AuditLog
	auditOnDisk  bool
	guard        *gworkspace.Guard
	syncer       *gworkspace.Syncer // nil when offboarding sync is not configured
	syncError    string
	syncInterval time.Duration
}

// registerGWorkspaceRoutes wires the Google Workspace endpoints and, when a
// Directory service account is configured, starts the offboarding sync, which
// stops with ctx.
func registerGWorkspaceRoutes(ctx context.Context, routes map[string]http.Handler, rt *daemonRuntime) {
	newGWorkspaceIntegration(rt, os.Getenv).register(ctx, routes)
}

func (gw *gworkspaceIntegration) register(ctx context.Context, routes map[string]http.Handler) {
	routes[gwStatusPath] = http.HandlerFunc(gw.handleStatus)
	routes[gwDLPCheckPath] = http.HandlerFunc(gw.handleDLPCheck)
	if gw.syncer != nil {
		go gw.syncer.Run(ctx, gw.syncInterval, func(err error) {
			log.Printf("obserpd gworkspace: offboarding sync: %v", err)
		})
	}
}

func newGWorkspaceIntegration(rt *daemonRuntime, getenv func(string) string) *gworkspaceIntegration {
	env := func(name string) string { return strings.TrimSpace(getenv("OBSERP_GWORKSPACE_" + name)) }
	gw := &gworkspaceIntegration{
		rt:           rt,
		domain:       strings.ToLower(env("DOMAIN")),
		syncInterval: gwDefaultSyncInterval,
	}
	gw.ssoReady = gw.domain != "" && env("OIDC_CLIENT_ID") != ""

	auditPath := ""
	if rt.dataDir != "" {
		auditPath = filepath.Join(rt.dataDir, "gworkspace", "security-events.jsonl")
	}
	audit, err := gworkspace.OpenAuditLog(auditPath)
	if errors.Is(err, gworkspace.ErrAuditChainBroken) {
		// Keep the damaged file as evidence and start a new chain, so one bad
		// line does not stop every later event from reaching disk.
		aside := auditPath + ".broken-" + rt.now().UTC().Format("20060102T150405Z")
		log.Printf("obserpd gworkspace: %v; moving the file to %s and starting a new chain", err, filepath.Base(aside))
		if err = os.Rename(auditPath, aside); err == nil {
			audit, err = gworkspace.OpenAuditLog(auditPath)
		}
	}
	if err != nil {
		// Keep guarding and recording in memory; the status endpoint shows the downgrade.
		log.Printf("obserpd gworkspace: audit log unavailable, events kept in memory only: %v", err)
		audit, _ = gworkspace.OpenAuditLog("")
		auditPath = ""
	}
	gw.audit, gw.auditOnDisk = audit, auditPath != ""
	gw.guard = &gworkspace.Guard{Audit: audit, Now: rt.now}

	if gw.relay, err = gworkspace.RelayConfigFromEnv(getenv); err != nil {
		gw.relayError = "invalid_relay_config"
		log.Printf("obserpd gworkspace: %v", err)
	}

	if keyFile := env("SA_KEY_FILE"); keyFile != "" {
		if gw.syncError = gw.configureSync(keyFile, env("ADMIN_SUBJECT"), env("SYNC_INTERVAL")); gw.syncError != "" {
			log.Printf("obserpd gworkspace: offboarding sync disabled: %s", gw.syncError)
		}
	}
	return gw
}

// configureSync returns a coarse error code, or "" once gw.syncer is ready.
func (gw *gworkspaceIntegration) configureSync(keyFile, adminSubject, interval string) string {
	if gw.domain == "" {
		return "domain_required"
	}
	if gw.rt.mobileMode {
		return "not_supported_on_mobile" // the directory key belongs on the server, never on a handset
	}
	if interval != "" {
		d, err := time.ParseDuration(interval)
		if err != nil || d < time.Minute {
			return "invalid_sync_interval"
		}
		gw.syncInterval = d
	}
	info, err := os.Stat(keyFile)
	if err != nil {
		return "service_account_key_unreadable"
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "service_account_key_permissions" // must be 0600: it can read the whole staff directory
	}
	raw, err := os.ReadFile(keyFile)
	if err != nil {
		return "service_account_key_unreadable"
	}
	account, err := gworkspace.ParseServiceAccountJSON(raw)
	if err != nil {
		return "service_account_key_invalid"
	}
	client, err := gworkspace.NewDirectoryClient(gworkspace.DirectoryConfig{
		Domain: gw.domain, AdminSubject: adminSubject, Account: account, Now: gw.rt.now,
	})
	if err != nil {
		return "service_account_key_invalid"
	}
	revoker := newGWorkspaceRevoker(gw.rt)
	if revoker == nil {
		return "no_account_store"
	}
	gw.syncer = &gworkspace.Syncer{Lister: client, Revoker: revoker, Audit: gw.audit, Now: gw.rt.now}
	return ""
}

// requireAdmin fails closed: 401 without a session, 403 below owner/admin.
func (gw *gworkspaceIntegration) requireAdmin(w http.ResponseWriter, r *http.Request) (context.Context, erpwire.Actor, bool) {
	ctx, actor, ok := rpcutil.RequireActor(w, r, gw.rt.actorResolver, gw.rt.now(), "")
	if !ok {
		return ctx, actor, false
	}
	if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Only organization owners or admins can view the Google Workspace integration.",
		})
		return ctx, actor, false
	}
	return ctx, actor, true
}

func gwTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC().Format(time.RFC3339)
}

// handleStatus reports configuration and health. It never returns a secret,
// a token, a key path or an email address of an offboarded user.
func (gw *gworkspaceIntegration) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodGet) {
		return
	}
	if _, _, ok := gw.requireAdmin(w, r); !ok {
		return
	}
	var st gworkspace.SyncStatus
	if gw.syncer != nil {
		st = gw.syncer.Status()
	}
	auditStorage := "memory"
	if gw.auditOnDisk {
		auditStorage = "hash_chained_file"
	}
	auditEntries, auditHead := gw.audit.Head()
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"domain": gw.domain,
		"sso": map[string]any{
			"mode":                     "oidc_internal_app",
			"configured":               gw.ssoReady,
			"flow":                     "rfc8252_loopback_pkce_s256",
			"scopes":                   []string{"openid", "email", "profile"},
			"hosted_domain_enforced":   true,
			"casa_assessment_required": false,
		},
		"directory_sync": map[string]any{
			"configured":        gw.syncer != nil,
			"config_error":      gw.syncError,
			"matched_by":        "google_user_id",
			"interval_seconds":  int(gw.syncInterval / time.Second),
			"last_run_at":       gwTime(st.LastRunAt),
			"last_success_at":   gwTime(st.LastSuccessAt),
			"last_error":        st.LastError,
			"offboarded_users":  st.Offboarded,
			"unlinked_users":    st.Unlinked,
			"accounts_disabled": st.AccountsDisabled,
			"sessions_revoked":  st.SessionsRevoked,
		},
		"smtp_relay": map[string]any{
			"configured":        gw.relay.Configured() && gw.relayError == "",
			"config_error":      gw.relayError,
			"host":              gw.relay.Host,
			"port":              gw.relay.Port,
			"from":              gw.relay.From,
			"starttls_required": true,
			"auth_mode":         gw.relay.AuthMode(),
			"dry_run":           gw.relay.DryRun,
		},
		"dlp_guard": map[string]any{
			"active":        true,
			"rules":         phiguard.Rules,
			"blocked_total": gw.guard.Blocked(),
		},
		// Record entries and head outside this server to be able to show later
		// that the trail was not cut short.
		"audit": map[string]any{
			"storage": auditStorage,
			"entries": auditEntries,
			"head":    auditHead,
		},
		"restricted_scopes": []string{},
	})
}

type gwDLPCheckRequest struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// handleDLPCheck runs a draft through the same guard the relay uses, so an
// admin can see a message with a Thai ID or HN refused and a clean deep link
// allowed. The response names rules only; it never echoes the draft.
func (gw *gworkspaceIntegration) handleDLPCheck(w http.ResponseWriter, r *http.Request) {
	if !rpcutil.RequireMethod(w, r, http.MethodPost) {
		return
	}
	ctx, actor, ok := gw.requireAdmin(w, r)
	if !ok {
		return
	}
	var req gwDLPCheckRequest
	if err := rpcutil.DecodeJSON(r, 256*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	err := gw.guard.Check(ctx, gworkspace.Outbound{
		Channel: "dlp_check",
		OrgID:   actor.OrgID(),
		ActorID: actor.UserID(),
		Fields:  []phiguard.Field{{Name: "subject", Text: req.Subject}, {Name: "body", Text: req.Body}},
	})
	findings := []phiguard.Finding{}
	var blocked *gworkspace.BlockedError
	switch {
	case errors.As(err, &blocked):
		findings = blocked.Findings
		if err != error(blocked) {
			// The block stands, but its audit entry could not be written.
			log.Printf("obserpd gworkspace: blocked payload was not audited: %v", err)
		}
	case err != nil:
		rpcutil.WriteError(w, err)
		return
	}
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"allowed":  err == nil,
		"findings": findings,
	})
}

func newGWorkspaceRevoker(rt *daemonRuntime) gworkspace.SessionRevoker {
	switch {
	case rt.authPool != nil:
		return gwPGRevoker{pool: rt.authPool}
	case rt.memAuth != nil:
		return gwMemoryRevoker{store: rt.memAuth}
	}
	return nil
}

// gwPGRevoker bans the auth.users row linked to a Google identity and expires
// its sessions in one statement, so no session can outlive the ban.
type gwPGRevoker struct{ pool *pgxpool.Pool }

func (v gwPGRevoker) DisableGoogleUser(ctx context.Context, googleUserID string, at time.Time) (gworkspace.RevokeResult, error) {
	var res gworkspace.RevokeResult
	if googleUserID == "" {
		return res, nil // identities without a provider_id must never match
	}
	err := v.pool.QueryRow(ctx, `
		WITH target AS (
			SELECT u.id, (u.banned_until IS NULL OR u.banned_until < $3) AS was_active
			FROM auth.identities i
			JOIN auth.users u ON u.id = i.user_id
			WHERE i.provider = 'google' AND i.provider_id = $1
			LIMIT 1
		), banned AS (
			UPDATE auth.users u SET banned_until = $3
			FROM target t WHERE u.id = t.id AND t.was_active
		), revoked AS (
			UPDATE auth.sessions s SET not_after = $2, updated_at = $2
			FROM target t
			WHERE s.user_id = t.id AND (s.not_after IS NULL OR s.not_after > $2)
			RETURNING 1
		)
		SELECT t.id::text, t.was_active, (SELECT count(*) FROM revoked) FROM target t
	`, googleUserID, at.UTC(), gwBannedUntil).Scan(&res.LocalUserID, &res.Disabled, &res.SessionsRevoked)
	if errors.Is(err, pgx.ErrNoRows) {
		return gworkspace.RevokeResult{}, nil
	}
	return res, err
}

// gwMemoryRevoker is the -memory-fixture equivalent. The fixture identity
// record has no provider_id column, so its ID stands in for the Google user ID.
type gwMemoryRevoker struct{ store *memoryAuthStore }

func (v gwMemoryRevoker) DisableGoogleUser(_ context.Context, googleUserID string, at time.Time) (gworkspace.RevokeResult, error) {
	m := v.store
	m.mu.Lock()
	defer m.mu.Unlock()
	var res gworkspace.RevokeResult
	for _, ident := range m.identities {
		if googleUserID != "" && ident.Provider == "google" && ident.ID == googleUserID {
			res.LocalUserID = ident.UserID
		}
	}
	user, ok := m.users[res.LocalUserID]
	if !ok {
		return gworkspace.RevokeResult{}, nil
	}
	if user.BannedUntil == nil || user.BannedUntil.Before(gwBannedUntil) {
		until := gwBannedUntil
		user.BannedUntil = &until
		m.users[user.ID] = user
		res.Disabled = true
	}
	for id, sess := range m.sessions {
		if sess.UserID == user.ID && sess.RevokedAt == nil && (sess.NotAfter == nil || at.Before(*sess.NotAfter)) {
			sess.RevokedAt, sess.NotAfter = &at, &at
			m.sessions[id] = sess
			res.SessionsRevoked++
		}
	}
	return res, nil
}
