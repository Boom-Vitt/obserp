package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// stageBranchNativeBundle builds a temporary portable bundle backed by OBSERP_PG_BIN
// and this checkout's packaging/postgres/prelude-after-auth.sql and db/migrations/*.sql,
// so native Postgres tests always exercise unmerged workspace migrations.
func stageBranchNativeBundle(t *testing.T) string {
	t.Helper()
	pgBin := strings.TrimSpace(os.Getenv("OBSERP_PG_BIN"))
	if pgBin == "" {
		t.Skip("set OBSERP_PG_BIN to run native Postgres proof")
	}
	base, err := os.MkdirTemp("", "branch-bundle-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	repoRoot, err := stageNativeBundle(base, pgBin)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_NATIVE_TEST_BUNDLE", base)
	return repoRoot
}

// stageNativeBundle writes that bundle into base and returns the checkout root.
func stageNativeBundle(base, pgBin string) (string, error) {
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		return "", err
	}
	stagePG := filepath.Join(base, "postgres")
	stageMig := filepath.Join(stagePG, "migrations")
	if err := os.MkdirAll(stageMig, 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(base, "obserpd"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		return "", err
	}
	pgRoot := filepath.Dir(pgBin)
	for _, sub := range []string{"bin", "lib", "share", "include"} {
		src := filepath.Join(pgRoot, sub)
		if _, statErr := os.Stat(src); statErr == nil {
			if err := os.Symlink(src, filepath.Join(stagePG, sub)); err != nil {
				return "", err
			}
		}
	}
	copyFile := func(src, dst string) error {
		raw, err := os.ReadFile(src)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, raw, 0o600)
	}
	if err := copyFile(filepath.Join(repoRoot, "packaging", "postgres", "prelude-after-auth.sql"), filepath.Join(stagePG, "prelude-after-auth.sql")); err != nil {
		return "", err
	}
	entries, err := os.ReadDir(filepath.Join(repoRoot, "db", "migrations"))
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".sql") {
			if err := copyFile(filepath.Join(repoRoot, "db", "migrations", entry.Name()), filepath.Join(stageMig, entry.Name())); err != nil {
				return "", err
			}
		}
	}
	return repoRoot, nil
}

func TestStaffNoCRMNative(t *testing.T) {
	repoRoot := stageBranchNativeBundle(t)
	ctx, tdb, db := startCRMTestPostgres(t)

	for _, mig := range []string{"20261231098900_staff_table_roles.sql", "20261231098910_staff_own_records.sql"} {
		var migApplied bool
		if err := db.QueryRow(ctx, `select exists(select 1 from public.erp_schema_migrations where filename = $1)`, mig).Scan(&migApplied); err != nil || !migApplied {
			t.Fatalf("expected %s installed; got %v err=%v", mig, migApplied, err)
		}
	}

	orgID := uuid.NewString()
	ownerID := uuid.NewString()
	checkerID := uuid.NewString()
	clientID := uuid.NewString()
	contactID := uuid.NewString()
	dealID := uuid.NewString()
	connID := uuid.NewString()
	threadID := uuid.NewString()
	identityID := uuid.NewString()
	queueID := uuid.NewString()
	salesQueueID := uuid.NewString()
	crmManagerQueueID := uuid.NewString()
	salesDncContactID := uuid.NewString()
	customDncContactID := uuid.NewString()

	password := uuid.NewString()
	passHash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}

	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}

	execSQL(`INSERT INTO auth.users(id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
		VALUES ($1::uuid, 'nocrm-owner@synthetic.invalid', $2, now(), '{"segment":"business"}'::jsonb),
		       ($3::uuid, 'nocrm-checker@synthetic.invalid', $2, now(), '{"segment":"business"}'::jsonb)`,
		ownerID, passHash, checkerID)
	execSQL(`INSERT INTO public.organizations(id, name, slug) VALUES ($1::uuid, 'Staff No CRM Proof', $2)`, orgID, "staff-no-crm-"+orgID[:8])
	execSQL(`INSERT INTO public.memberships(org_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'owner'), ($1::uuid, $3::uuid, 'admin')`, orgID, ownerID, checkerID)
	execSQL(`INSERT INTO public.org_sites(org_id, site_code, name) VALUES ($1::uuid, '00000', 'HQ') ON CONFLICT DO NOTHING`, orgID)

	execSQL(`INSERT INTO public.roles (key, name_en, name_th, base_role, position, org_id)
		SELECT 'custom_950000000001', 'Telesale agent', 'ผู้โทรขาย', 'member', max(position) + 1, $1::uuid FROM public.roles`, orgID)
	execSQL(`INSERT INTO public.role_permissions (role_key, permission_key) VALUES
		('custom_950000000001', 'clients:access'),
		('custom_950000000001', 'telesale:access'),
		('custom_950000000001', 'telesale:create')`)

	type accountSpec struct {
		key   string
		roles []string
		bind  string
	}
	accounts := []accountSpec{
		{key: "member", roles: []string{"member"}},
		{key: "sales", roles: []string{"sales"}, bind: "sales"},
		{key: "telesale", roles: []string{"telesale"}, bind: "telesale"},
		{key: "crm_manager", roles: []string{"crm_manager"}, bind: "crm_manager"},
		{key: "member_sales", roles: []string{"member", "sales"}, bind: "sales"},
		{key: "tele_no_client_edit", roles: []string{"custom_950000000001"}, bind: "custom_950000000001"},
	}
	userIDs := map[string]string{}
	for _, acc := range accounts {
		uid := uuid.NewString()
		userIDs[acc.key] = uid
		execSQL(`INSERT INTO auth.users(id, email, encrypted_password, email_confirmed_at, raw_user_meta_data) VALUES ($1::uuid, $2, $3, now(), '{"segment":"business"}'::jsonb)`,
			uid, acc.key+"@synthetic.invalid", passHash)
		execSQL(`INSERT INTO public.memberships(org_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'member')`, orgID, uid)
		execSQL(`DELETE FROM public.user_roles WHERE org_id = $1::uuid AND user_id = $2::uuid`, orgID, uid)
		for _, roleKey := range acc.roles {
			execSQL(`INSERT INTO public.user_roles(org_id, user_id, role_key) VALUES ($1::uuid, $2::uuid, $3)`, orgID, uid, roleKey)
		}
		if acc.bind != "" {
			tx, txErr := db.Begin(ctx)
			if txErr != nil {
				t.Fatal(txErr)
			}
			if _, err := tx.Exec(ctx, `SELECT set_config('request.jwt.claim.sub', $1, true)`, ownerID); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO public.staff_role_bindings(org_id, user_id, role_key, site_codes)
				VALUES ($1::uuid, $2::uuid, $3, '{00000}')`, orgID, uid, acc.bind); err != nil {
				t.Fatalf("draft binding %s: %v", acc.key, err)
			}
			if _, err := tx.Exec(ctx, `SELECT set_config('request.jwt.claim.sub', $1, true)`, checkerID); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, `UPDATE public.staff_role_bindings SET active = true, approved_by = $1::uuid
				WHERE org_id = $2::uuid AND user_id = $3::uuid AND role_key = $4`, checkerID, orgID, uid, acc.bind); err != nil {
				t.Fatalf("approve binding %s: %v", acc.key, err)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
		}
	}

	execSQL(`INSERT INTO public.clients(id, org_id, name) VALUES ($1::uuid, $2::uuid, 'Seed CRM Client')`, clientID, orgID)
	execSQL(`INSERT INTO public.contacts(id, org_id, client_id, name, email, phone) VALUES
		($1::uuid, $2::uuid, $3::uuid, 'Seed Contact', 'lead@synthetic.invalid', '+66812345678'),
		($4::uuid, $2::uuid, $3::uuid, 'Sales DNC Contact', 'dnc-sales@synthetic.invalid', '+66812340002'),
		($5::uuid, $2::uuid, $3::uuid, 'Custom DNC Contact', 'dnc-custom@synthetic.invalid', '+66812340003')`,
		contactID, orgID, clientID, salesDncContactID, customDncContactID)
	execSQL(`INSERT INTO public.deals(id, org_id, client_id, title, stage, value_satang) VALUES ($1::uuid, $2::uuid, $3::uuid, 'Seed Deal', 'lead', 500000)`, dealID, orgID, clientID)
	execSQL(`INSERT INTO public.inbox_connections(id, org_id, channel, status, revision, tested_revision, tested_at, enabled) VALUES ($1::uuid, $2::uuid, 'line', 'connected', $1::uuid, $1::uuid, now(), true)`, connID, orgID)
	execSQL(`INSERT INTO public.inbox_threads(id, org_id, title, status, last_inbound_at) VALUES ($1::uuid, $2::uuid, 'Seed Inbox Thread', 'open', now())`, threadID, orgID)
	execSQL(`INSERT INTO public.inbox_identities(id, org_id, thread_id, connection_id, user_id, conversation_id, display_name) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, 'ext-cust-1', 'conv-1', 'Customer Line')`, identityID, orgID, threadID, connID)
	execSQL(`INSERT INTO public.inbox_messages(org_id, identity_id, connection_id, direction, kind, body, delivery, happened_at) VALUES ($1::uuid, $2::uuid, $3::uuid, 'in', 'text', 'Hello CRM', 'received', now())`, orgID, identityID, connID)
	{
		tx, txErr := db.Begin(ctx)
		if txErr != nil {
			t.Fatal(txErr)
		}
		claims := fmt.Sprintf(`{"sub":%q,"role":"authenticated","aal":"aal2"}`, ownerID)
		if _, err := tx.Exec(ctx, `SELECT set_config('request.jwt.claims', $1, true), set_config('request.jwt.claim.sub', $2, true)`, claims, ownerID); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO public.telesale_queue(id, org_id, contact_id, agent_id, priority, done) VALUES
			($1::uuid, $2::uuid, $3::uuid, $4::uuid, 10, false),
			($5::uuid, $2::uuid, $3::uuid, $6::uuid, 10, false),
			($7::uuid, $2::uuid, $3::uuid, $8::uuid, 10, false)`,
			queueID, orgID, contactID, userIDs["telesale"], salesQueueID, userIDs["sales"], crmManagerQueueID, userIDs["crm_manager"]); err != nil {
			t.Fatalf("seed telesale_queue: %v", err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	const probePath = "/api/v2/test/crm-tools-probe"
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{
		CookieMasterKey: testDaemonKey(95),
		ConfigureRoutes: func(rt *daemonRuntime, _ *authHandlers, routes map[string]http.Handler) {
			routes[probePath] = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reqCtx, actor, err := rt.actorResolver(r)
				if err != nil {
					rpcutil.WriteError(w, err)
					return
				}
				var tracker agent.TaintTracker
				salesOut, salesSummary, _, salesOK := rt.executeAgentTool(reqCtx, r, actor, &tracker, &chatMemoryTurn{}, rt.now(), "observe_sales_team", `{}`)
				inboxOut, inboxSummary, _, inboxOK := rt.executeAgentTool(reqCtx, r, actor, &tracker, &chatMemoryTurn{}, rt.now(), "observe_crm_inbox", `{}`)
				erpCtx := rt.collectAssistantERPContext(reqCtx, actor)
				rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
					"sales_ok":      salesOK,
					"sales_summary": salesSummary,
					"sales_out":     salesOut,
					"inbox_ok":      inboxOK,
					"inbox_summary": inboxSummary,
					"inbox_out":     inboxOut,
					"erp_ctx":       erpCtx,
				})
			})
		},
	}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()

	cookies := map[string]*http.Cookie{}
	for _, acc := range accounts {
		res := doSameOriginReq(t, ts.Client(), http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
			"email": acc.key + "@synthetic.invalid", "password": password,
		}, nil)
		body := readAllClose(t, res)
		cookie := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || cookie == nil {
			t.Fatalf("login %s failed: %d %s", acc.key, res.StatusCode, body)
		}
		cookies[acc.key] = cookie
	}
	call := func(who, method, path string, body any) (int, string) {
		t.Helper()
		res := doSameOriginReq(t, ts.Client(), method, ts.URL, path, body, cookies[who])
		return res.StatusCode, string(readAllClose(t, res))
	}

	// 1. Plain member holds zero CRM permissions, is refused on all four CRM data routes, and gets neither CRM chat tool.
	if code, raw := call("member", http.MethodGet, "/api/auth/session", nil); code != http.StatusOK {
		t.Fatalf("member session = %d %s", code, raw)
	} else {
		var sess struct{ Permissions []string }
		if err := json.Unmarshal([]byte(raw), &sess); err != nil {
			t.Fatal(err)
		}
		for _, p := range sess.Permissions {
			mod, _, _ := strings.Cut(p, ":")
			if slices.Contains([]string{"clients", "crm_inbox", "deals", "telesale"}, mod) {
				t.Fatalf("member session unexpectedly holds CRM permission %q", p)
			}
		}
	}

	for _, tc := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/v2/commercial/clients", nil},
		{http.MethodPost, "/api/v2/commercial/clients", map[string]any{"name": "Denied", "phone": "0810000000"}},
		{http.MethodGet, "/api/v2/commercial/crm", nil},
		{http.MethodGet, "/api/v2/commercial/deals", nil},
		{http.MethodPost, "/api/v2/commercial/deals", map[string]any{"title": "Denied", "value_satang": 100, "owner_name": "Staff"}},
		{http.MethodPatch, "/api/v2/commercial/deals", map[string]any{"id": dealID, "stage": "won"}},
		{http.MethodGet, "/api/v2/commercial/telesale", nil},
		{http.MethodGet, "/api/v2/commercial/telesale?view=queue", nil},
		{http.MethodPost, "/api/v2/commercial/telesale", map[string]any{"number": "0811111111", "disposition": "no_answer"}},
		{http.MethodPost, "/api/v2/commercial/telesale", map[string]any{}},
		{http.MethodPost, "/api/v2/commercial/telesale?view=queue", map[string]any{"contact_id": contactID, "priority": 10}},
		{http.MethodPost, "/api/v2/commercial/telesale?view=queue", map[string]any{}},
		{http.MethodGet, "/api/v2/commercial/inbox/overview", nil},
		{http.MethodGet, "/api/v2/commercial/inbox/thread?thread_id=" + threadID, nil},
		{http.MethodPost, "/api/v2/commercial/inbox/send", map[string]any{"thread_id": threadID, "identity_id": identityID, "body": "denied"}},
		{http.MethodPost, "/api/v2/commercial/inbox/command", map[string]any{"command": "read", "thread_id": threadID}},
	} {
		code, raw := call("member", tc.method, tc.path, tc.body)
		if code != http.StatusForbidden {
			t.Fatalf("plain member %s %s = %d %s, want 403", tc.method, tc.path, code, raw)
		}
	}

	for _, statusPath := range []string{"/api/v2/ai/status", "/api/v2/ai/harness/status"} {
		code, raw := call("member", http.MethodGet, statusPath, nil)
		if code != http.StatusOK || strings.Contains(raw, "observe_crm_inbox") || strings.Contains(raw, "observe_sales_team") {
			t.Fatalf("plain member %s offered CRM chat tool: %d %s", statusPath, code, raw)
		}
	}
	if code, raw := call("member", http.MethodGet, probePath, nil); code != http.StatusOK {
		t.Fatalf("member probe = %d %s", code, raw)
	} else {
		var out struct {
			SalesOK bool           `json:"sales_ok"`
			InboxOK bool           `json:"inbox_ok"`
			ERPCtx  map[string]any `json:"erp_ctx"`
		}
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		if out.SalesOK || out.InboxOK {
			t.Fatalf("plain member executed CRM chat tools: %s", raw)
		}
		if _, ok := out.ERPCtx["clients"]; ok {
			t.Fatalf("collectAssistantERPContext leaked clients to plain member: %s", raw)
		}
		if _, ok := out.ERPCtx["deals"]; ok {
			t.Fatalf("collectAssistantERPContext leaked deals to plain member: %s", raw)
		}
	}

	// Direct PostgreSQL RLS check as plain member: zero rows readable, writes raise 42501.
	tx, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var sessionID string
	if err := db.QueryRow(ctx, `SELECT id::text FROM auth.sessions WHERE user_id = $1::uuid ORDER BY created_at DESC LIMIT 1`, userIDs["member"]).Scan(&sessionID); err != nil {
		t.Fatal(err)
	}
	claims := fmt.Sprintf(`{"sub":%q,"session_id":%q,"role":"authenticated","aal":"aal2"}`, userIDs["member"], sessionID)
	if _, err := tx.Exec(ctx, `SELECT set_config('request.jwt.claims', $1, true), set_config('request.jwt.claim.sub', $2, true)`, claims, userIDs["member"]); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SET LOCAL ROLE authenticated`); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"clients", "contacts", "deals", "inbox_threads", "telesale_queue", "telesale_calls"} {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM public.`+tbl+` WHERE org_id = $1::uuid`, orgID).Scan(&n); err != nil {
			t.Fatalf("member RLS select %s: %v", tbl, err)
		}
		if n != 0 {
			t.Fatalf("plain member saw %d rows in %s, want 0", n, tbl)
		}
	}
	for _, insSQL := range []string{
		fmt.Sprintf(`INSERT INTO public.clients(org_id, name) VALUES (%q, 'Denied SQL Client')`, orgID),
		fmt.Sprintf(`INSERT INTO public.deals(org_id, client_id, title) VALUES (%q, %q, 'Denied SQL Deal')`, orgID, clientID),
		fmt.Sprintf(`INSERT INTO public.telesale_queue(org_id, contact_id) VALUES (%q, %q)`, orgID, contactID),
	} {
		if _, err := tx.Exec(ctx, `SAVEPOINT w`); err != nil {
			t.Fatal(err)
		}
		_, err := tx.Exec(ctx, strings.ReplaceAll(insSQL, `"`, `'`))
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
			t.Fatalf("expected 42501 on %s, got %v", insSQL, err)
		}
		if _, err := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT w`); err != nil {
			t.Fatal(err)
		}
	}
	_ = tx.Rollback(ctx)

	// 2. sales, crm_manager, telesale, and combined member+sales accounts retain their CRM access and tools.
	for _, salesWho := range []string{"sales", "member_sales", "crm_manager"} {
		for _, getPath := range []string{"/api/v2/commercial/clients", "/api/v2/commercial/crm", "/api/v2/commercial/deals", "/api/v2/commercial/inbox/overview"} {
			if code, raw := call(salesWho, http.MethodGet, getPath, nil); code != http.StatusOK {
				t.Fatalf("%s GET %s = %d %s", salesWho, getPath, code, raw)
			}
		}
		if code, raw := call(salesWho, http.MethodPost, "/api/v2/commercial/clients", map[string]any{"name": "Client by " + salesWho, "phone": "0819998888", "site_code": "00000"}); code != http.StatusCreated {
			t.Fatalf("%s POST client = %d %s", salesWho, code, raw)
		}
		if code, raw := call(salesWho, http.MethodPost, "/api/v2/commercial/deals", map[string]any{"title": "Deal by " + salesWho, "value_satang": 250000, "owner_name": salesWho, "site_code": "00000"}); code != http.StatusCreated {
			t.Fatalf("%s POST deal = %d %s", salesWho, code, raw)
		} else {
			var created struct {
				Item map[string]any `json:"item"`
			}
			if err := json.Unmarshal([]byte(raw), &created); err != nil || created.Item["id"] == nil {
				t.Fatalf("%s decode deal: %v %s", salesWho, err, raw)
			}
			if pCode, pRaw := call(salesWho, http.MethodPatch, "/api/v2/commercial/deals", map[string]any{"id": fmt.Sprint(created.Item["id"]), "stage": "proposal"}); pCode != http.StatusOK {
				t.Fatalf("%s PATCH deal = %d %s", salesWho, pCode, pRaw)
			}
		}
		if code, raw := call(salesWho, http.MethodGet, "/api/v2/ai/harness/status", nil); code != http.StatusOK || !strings.Contains(raw, "observe_crm_inbox") || !strings.Contains(raw, "observe_sales_team") {
			t.Fatalf("%s missing CRM chat tools: %d %s", salesWho, code, raw)
		}
		if code, raw := call(salesWho, http.MethodGet, probePath, nil); code != http.StatusOK || !strings.Contains(raw, `"sales_ok":true`) || !strings.Contains(raw, `"inbox_ok":true`) {
			t.Fatalf("%s executeAgentTool CRM tools failed: %d %s", salesWho, code, raw)
		}
	}
	for _, salesWho := range []string{"sales", "member_sales"} {
		for _, getPath := range []string{"/api/v2/commercial/telesale", "/api/v2/commercial/telesale?view=queue"} {
			if code, raw := call(salesWho, http.MethodGet, getPath, nil); code != http.StatusOK {
				t.Fatalf("%s GET %s = %d %s", salesWho, getPath, code, raw)
			}
		}
		callBody := map[string]any{"number": "+66812345678", "disposition": "no_answer"}
		if salesWho == "sales" {
			callBody["queue_id"] = salesQueueID
			callBody["contact_id"] = contactID
		}
		if code, raw := call(salesWho, http.MethodPost, "/api/v2/commercial/telesale", callBody); code != http.StatusCreated {
			t.Fatalf("%s POST telesale log call = %d %s", salesWho, code, raw)
		}
		if salesWho == "sales" {
			var salesQueueDone, mgrQueueDone bool
			if err := db.QueryRow(ctx, `SELECT done FROM public.telesale_queue WHERE id = $1::uuid`, salesQueueID).Scan(&salesQueueDone); err != nil || !salesQueueDone {
				t.Fatalf("expected sales own queue item %s done=true after logging call; got %v err=%v", salesQueueID, salesQueueDone, err)
			}
			if code, raw := call("sales", http.MethodPost, "/api/v2/commercial/telesale", map[string]any{
				"queue_id": crmManagerQueueID, "contact_id": contactID, "number": "+66812345678", "disposition": "no_answer",
			}); code != http.StatusNotFound {
				t.Fatalf("sales closing another agent's queue item = %d %s, want 404", code, raw)
			}
			if err := db.QueryRow(ctx, `SELECT done FROM public.telesale_queue WHERE id = $1::uuid`, crmManagerQueueID).Scan(&mgrQueueDone); err != nil || mgrQueueDone {
				t.Fatalf("expected crm_manager queue item %s still done=false; got %v err=%v", crmManagerQueueID, mgrQueueDone, err)
			}
		}
		if code, raw := call(salesWho, http.MethodPost, "/api/v2/commercial/telesale?view=queue", map[string]any{"contact_id": contactID, "agent_id": userIDs[salesWho], "priority": 10}); code != http.StatusForbidden {
			t.Fatalf("%s POST telesale assign lead = %d %s, want 403", salesWho, code, raw)
		}
	}

	// Mark crmManagerQueueID done as crm_manager before the allowed self-assignment check on contactID.
	if code, raw := call("crm_manager", http.MethodPost, "/api/v2/commercial/telesale", map[string]any{
		"queue_id": crmManagerQueueID, "contact_id": contactID, "number": "+66812345678", "disposition": "no_answer",
	}); code != http.StatusCreated {
		t.Fatalf("crm_manager POST telesale log own queue = %d %s", code, raw)
	}

	for _, teleWho := range []string{"telesale", "crm_manager"} {
		if code, raw := call(teleWho, http.MethodGet, "/api/v2/commercial/telesale?view=queue", nil); code != http.StatusOK {
			t.Fatalf("%s GET telesale queue = %d %s", teleWho, code, raw)
		}
		callBody := map[string]any{"number": "0812223333", "disposition": "no_answer"}
		if teleWho == "telesale" {
			callBody = map[string]any{"queue_id": queueID, "contact_id": contactID, "number": "+66812345678", "disposition": "no_answer"}
		}
		if code, raw := call(teleWho, http.MethodPost, "/api/v2/commercial/telesale", callBody); code != http.StatusCreated {
			t.Fatalf("%s POST telesale = %d %s", teleWho, code, raw)
		}
		code, raw := call(teleWho, http.MethodPost, "/api/v2/commercial/telesale?view=queue", map[string]any{"contact_id": contactID, "agent_id": userIDs[teleWho], "priority": 10})
		if code != http.StatusCreated {
			t.Fatalf("%s POST telesale assign lead = %d %s, want 201", teleWho, code, raw)
		}
		var assigned struct {
			Item map[string]any `json:"item"`
		}
		if err := json.Unmarshal([]byte(raw), &assigned); err != nil || assigned.Item["id"] == nil {
			t.Fatalf("%s decode assigned queue item: %v %s", teleWho, err, raw)
		}
		var rowExists bool
		if err := db.QueryRow(ctx, `SELECT exists(SELECT 1 FROM public.telesale_queue WHERE id = $1::uuid AND org_id = $2::uuid AND contact_id = $3::uuid AND agent_id = $4::uuid AND NOT done)`,
			fmt.Sprint(assigned.Item["id"]), orgID, contactID, userIDs[teleWho]).Scan(&rowExists); err != nil || !rowExists {
			t.Fatalf("%s assigned queue row missing in PostgreSQL: exists=%v err=%v", teleWho, rowExists, err)
		}
	}

	// 2b. Do-not-call opt-out & own-queue SQL guard: sales and a custom role without clients:edit always
	// mark contacts.do_not_call on dnc, cannot clear do_not_call afterwards, and sales cannot edit queue fields.
	for _, dncCase := range []struct {
		who, cID, phone, wantName string
	}{
		{"sales", salesDncContactID, "+66812340002", "Sales DNC Contact"},
		{"tele_no_client_edit", customDncContactID, "+66812340003", "Custom DNC Contact"},
	} {
		if code, raw := call(dncCase.who, http.MethodPost, "/api/v2/commercial/telesale", map[string]any{
			"contact_id": dncCase.cID, "number": dncCase.phone, "disposition": "do_not_contact",
		}); code != http.StatusCreated {
			t.Fatalf("%s POST telesale dnc = %d %s", dncCase.who, code, raw)
		}
		var dncFlag bool
		var gotName, gotPhone string
		if err := db.QueryRow(ctx, `SELECT do_not_call, name, phone FROM public.contacts WHERE id = $1::uuid`, dncCase.cID).Scan(&dncFlag, &gotName, &gotPhone); err != nil || !dncFlag || gotName != dncCase.wantName || gotPhone != dncCase.phone {
			t.Fatalf("%s dnc contact state = (%v, %q, %q) err=%v", dncCase.who, dncFlag, gotName, gotPhone, err)
		}
	}
	if code, raw := call("tele_no_client_edit", http.MethodPost, "/api/v2/commercial/clients", map[string]any{"name": "Denied Create", "phone": "0819991111"}); code != http.StatusForbidden {
		t.Fatalf("tele_no_client_edit POST /api/v2/commercial/clients = %d %s, want 403", code, raw)
	}
	if code, raw := call("sales", http.MethodPost, "/api/v2/commercial/telesale", map[string]any{
		"contact_id": uuid.NewString(), "number": "+66812349999", "disposition": "do_not_contact",
	}); code != http.StatusNotFound {
		t.Fatalf("sales POST telesale dnc on unknown contact = %d %s, want 404", code, raw)
	}
	if code, raw := call("sales", http.MethodPatch, "/api/v2/commercial/clients", map[string]any{"id": clientID, "do_not_call": false}); code != http.StatusMethodNotAllowed {
		t.Fatalf("sales PATCH /api/v2/commercial/clients to clear do_not_call = %d %s, want 405", code, raw)
	}
	for _, sqlCase := range []struct {
		who   string
		stmts []string
	}{
		{"sales", []string{
			fmt.Sprintf(`UPDATE public.contacts SET do_not_call = false WHERE id = %q`, salesDncContactID),
			fmt.Sprintf(`UPDATE public.telesale_queue SET priority = 99 WHERE id = %q`, salesQueueID),
		}},
		{"tele_no_client_edit", []string{
			fmt.Sprintf(`UPDATE public.contacts SET do_not_call = false WHERE id = %q`, customDncContactID),
			fmt.Sprintf(`UPDATE public.contacts SET lead_status = 'qualified' WHERE id = %q`, customDncContactID),
			fmt.Sprintf(`UPDATE public.contacts SET do_not_call = true WHERE id = %q`, contactID),
		}},
	} {
		func(who string, stmts []string) {
			sqlTx, sErr := db.Begin(ctx)
			if sErr != nil {
				t.Fatal(sErr)
			}
			defer func() { _ = sqlTx.Rollback(ctx) }()
			var sessID string
			if err := db.QueryRow(ctx, `SELECT id::text FROM auth.sessions WHERE user_id = $1::uuid ORDER BY created_at DESC LIMIT 1`, userIDs[who]).Scan(&sessID); err != nil {
				t.Fatal(err)
			}
			roleClaims := fmt.Sprintf(`{"sub":%q,"session_id":%q,"role":"authenticated","aal":"aal2"}`, userIDs[who], sessID)
			if _, err := sqlTx.Exec(ctx, `SELECT set_config('request.jwt.claims', $1, true), set_config('request.jwt.claim.sub', $2, true)`, roleClaims, userIDs[who]); err != nil {
				t.Fatal(err)
			}
			if _, err := sqlTx.Exec(ctx, `SET LOCAL ROLE authenticated`); err != nil {
				t.Fatal(err)
			}
			for _, sqlStmt := range stmts {
				if _, err := sqlTx.Exec(ctx, `SAVEPOINT s`); err != nil {
					t.Fatal(err)
				}
				_, err := sqlTx.Exec(ctx, strings.ReplaceAll(sqlStmt, `"`, `'`))
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
					t.Fatalf("expected 42501 for %s on %s, got %v", who, sqlStmt, err)
				}
				if _, err := sqlTx.Exec(ctx, `ROLLBACK TO SAVEPOINT s`); err != nil {
					t.Fatal(err)
				}
			}
		}(sqlCase.who, sqlCase.stmts)
	}
	var stillDNC bool
	if err := db.QueryRow(ctx, `SELECT do_not_call FROM public.contacts WHERE id = $1::uuid`, salesDncContactID).Scan(&stillDNC); err != nil || !stillDNC {
		t.Fatalf("sales DNC flag unexpectedly cleared: got %v err=%v", stillDNC, err)
	}

	// 3. Query and pin per-role permission counts for the four CRM modules after migration.
	rows, err := db.Query(ctx, `
		SELECT split_part(rp.permission_key, ':', 1) AS module, rp.role_key, count(*)::int AS cnt
		FROM public.role_permissions rp
		JOIN public.roles r ON r.key = rp.role_key AND r.org_id IS NULL
		WHERE split_part(rp.permission_key, ':', 1) IN ('clients', 'crm_inbox', 'deals', 'telesale')
		GROUP BY 1, 2
		ORDER BY 1, 3 DESC, 2`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	gotCounts := map[string]map[string]int{}
	for rows.Next() {
		var mod, role string
		var cnt int
		if err := rows.Scan(&mod, &role, &cnt); err != nil {
			t.Fatal(err)
		}
		if gotCounts[mod] == nil {
			gotCounts[mod] = map[string]int{}
		}
		gotCounts[mod][role] = cnt
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	wantCounts := map[string]map[string]int{
		"clients": {
			"owner": 5, "admin": 5, "clinic_staff": 5, "practitioner": 5,
			"crm_manager": 4, "sales": 3, "telesale": 3, "contact_center": 3,
			"longstay_crm": 3, "accountant": 2, "pos_clinic_desk": 2, "marketing": 1, "ar_claims_acct": 1,
		},
		"crm_inbox": {
			"owner": 5, "admin": 5, "clinic_staff": 5,
			"crm_manager": 4, "contact_center": 3, "sales": 2, "telesale": 1,
		},
		"deals": {
			"owner": 5, "admin": 5,
			"crm_manager": 4, "sales": 3, "telesale": 3, "longstay_crm": 3, "marketing": 1,
		},
		"telesale": {
			"owner": 5, "admin": 5,
			"crm_manager": 4, "telesale": 3, "sales": 2,
		},
	}
	for mod, want := range wantCounts {
		got := gotCounts[mod]
		if got["member"] != 0 || len(got) != len(want) {
			t.Fatalf("%s role counts mismatch: got=%v want=%v", mod, got, want)
		}
		for role, cnt := range want {
			if got[role] != cnt {
				t.Fatalf("%s role %s count=%d, want %d (all=%v)", mod, role, got[role], cnt, got)
			}
		}
		t.Logf("role counts for %s: %v", mod, got)
	}

	// 4. When run with tap-bundle (pgtap installed), run check_rls.sql and all affected pgTAP files too.
	pgBin := strings.TrimSpace(os.Getenv("OBSERP_PG_BIN"))
	if _, err := os.Stat(filepath.Join(filepath.Dir(pgBin), "share", "extension", "pgtap.control")); err == nil {
		t.Run("pgtap", func(t *testing.T) {
			adminPW, err := os.ReadFile(filepath.Join(tdb.dataDir+".secrets", "admin.password"))
			if err != nil {
				t.Fatal(err)
			}
			var dbName string // this test's clone on the shared cluster
			if err := db.QueryRow(ctx, `select current_database()`).Scan(&dbName); err != nil {
				t.Fatal(err)
			}
			execSQL(`CREATE SCHEMA IF NOT EXISTS extensions;
				GRANT USAGE ON SCHEMA extensions TO PUBLIC;
				CREATE EXTENSION IF NOT EXISTS pgtap WITH SCHEMA extensions;
				CREATE EXTENSION IF NOT EXISTS pgrowlocks WITH SCHEMA extensions;
				ALTER TABLE auth.users ADD COLUMN IF NOT EXISTS phone text;
				ALTER DATABASE ` + dbName + ` SET search_path TO public, extensions;`)
			connURL := fmt.Sprintf("postgresql://boombignose:%s@127.0.0.1:%s/%s?sslmode=disable",
				strings.TrimSpace(string(adminPW)), tdb.port, dbName)
			psql := filepath.Join(pgBin, "psql")
			sqlFiles := []string{
				"db/audit/check_rls.sql",
				"db/tests/builtin_role_matrix.sql",
				"db/tests/rbac_roles.sql",
				"db/tests/custom_role_actions.sql",
				"db/tests/workspace_user_lifecycle.sql",
				"db/tests/sensitive_tax_ids.sql",
				"db/tests/crm_consent.sql",
				"db/tests/crm_fixes.sql",
				"db/tests/crm_guardrails.sql",
				"db/tests/crm_inbox.sql",
				"db/tests/crm_telesale.sql",
				"db/tests/telesale_completion.sql",
				"db/tests/telesale_assigned_only.sql",
				"db/tests/customer_segments.sql",
				"db/tests/customer_segments_completion.sql",
				"db/tests/deal_next_activity.sql",
				"db/tests/lead_scoring_assignment.sql",
				"db/tests/rls_initplan_parity.sql",
			}
			execSQL("DELETE FROM public.staff_role_bindings WHERE org_id = $1::uuid", orgID)
			execSQL("DELETE FROM public.organizations WHERE id = $1::uuid", orgID)
			execSQL("DELETE FROM public.roles WHERE key = 'custom_950000000001'")
			execSQL("DELETE FROM auth.users WHERE email LIKE '%@synthetic.invalid'")
			for _, rel := range sqlFiles {
				cmd := exec.Command(psql, connURL, "-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1", "-f", filepath.Join(repoRoot, rel))
				out, runErr := cmd.CombinedOutput()
				text := string(out)
				if runErr != nil || strings.Contains(text, "\nnot ok ") || strings.HasPrefix(text, "not ok ") {
					t.Fatalf("%s failed (err=%v):\n%s", rel, runErr, text)
				}
			}
		})
	}
}
