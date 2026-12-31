package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMemberPurchasesQuotesGrantPostgres(t *testing.T) {
	env := testEnv()
	base, err := os.MkdirTemp("", "obserp-member-pq-pg-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	stageMemberFinanceTestBundle(t, base)

	tdb := useTestDatabase(t)

	pgData := tdb.dataDir
	dfDir := filepath.Join(base, "df")
	for _, dir := range []string{pgData, dfDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	env.PublicOrigin = ""
	env.AllowSignup = "0"
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"
	t.Setenv("DATA_FACTORY_HOME", dfDir)

	var (
		mu            sync.Mutex
		lastChatSys   string
		lastChatMsgs  []map[string]any
		lastChatTools []string
	)
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:4b-q4_K_M")
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			if !req.Stream {
				writeOpenAIReply(w, false, "คำตอบจากคลังความรู้ [1]")
				return
			}
			mu.Lock()
			lastChatSys = req.text(0)
			lastChatMsgs = req.Messages
			lastChatTools = nil
			for _, tool := range req.Tools {
				lastChatTools = append(lastChatTools, tool.Function.Name)
			}
			mu.Unlock()
			writeOpenAIReply(w, true, "ตอบตามสิทธิ์เรียบร้อย")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	adminURL := tdb.adminURL
	adminPool, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("connect admin pool: %v", err)
	}
	defer adminPool.Close()

	jwtSecret, err := bundle.ReadLocalJWTSecret(pgData)
	if err != nil {
		t.Fatalf("ReadLocalJWTSecret: %v", err)
	}

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := adminPool.Exec(ctx, q, args...); err != nil {
			t.Fatalf("seed SQL (%s): %v", q, err)
		}
	}

	// 1. Verify exact role_permissions changes: member loses purchases:* and quotes:* while keeping requisitions:*
	// and expenses:*; clinic_staff loses all five quotes:* keys; telesale gains quotes:edit; accountant (quotes:RC),
	// procurement and sales roles stay unchanged.
	queryPerms := func(roleKey, prefix string) []string {
		t.Helper()
		rows, qErr := adminPool.Query(ctx, `SELECT permission_key FROM public.role_permissions WHERE role_key = $1 AND permission_key LIKE $2 ORDER BY 1`, roleKey, prefix)
		if qErr != nil {
			t.Fatalf("query perms(%s,%s): %v", roleKey, prefix, qErr)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var k string
			if err := rows.Scan(&k); err != nil {
				t.Fatal(err)
			}
			out = append(out, k)
		}
		return out
	}
	for _, spec := range []struct {
		role, prefix string
		want         []string
	}{
		{"member", "purchases:%", nil},
		{"member", "quotes:%", nil},
		{"member", "requisitions:%", []string{"requisitions:access", "requisitions:create", "requisitions:edit"}},
		// Item 184 staff table (20261231098900): expenses:approve decides only for the people HR assigned.
		{"member", "expenses:%", []string{"expenses:access", "expenses:approve", "expenses:create", "expenses:edit"}},
		{"telesale", "quotes:%", []string{"quotes:access", "quotes:create", "quotes:edit"}},
		{"clinic_staff", "quotes:%", nil},
		{"accountant", "quotes:%", []string{"quotes:access", "quotes:create"}},
		{"accountant", "purchases:%", []string{"purchases:access", "purchases:approve", "purchases:create", "purchases:delete", "purchases:edit"}},
		{"procurement_mgr", "purchases:%", []string{"purchases:access", "purchases:approve", "purchases:create", "purchases:edit"}},
		{"buyer", "purchases:%", []string{"purchases:access", "purchases:create", "purchases:edit"}},
		{"warehouse", "purchases:%", []string{"purchases:access"}},
		{"sales", "quotes:%", []string{"quotes:access", "quotes:create", "quotes:edit"}},
		{"crm_manager", "quotes:%", []string{"quotes:access", "quotes:approve", "quotes:create", "quotes:edit"}},
	} {
		if got := queryPerms(spec.role, spec.prefix); !slices.Equal(got, spec.want) {
			t.Fatalf("role %s %s = %v, want %v", spec.role, spec.prefix, got, spec.want)
		}
	}

	password := "SecPQ-Pass-2026!"
	passHash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}

	orgID := uuid.NewString()
	ownerID := uuid.NewString()
	plainID := uuid.NewString()
	procMgrID := uuid.NewString()
	buyerID := uuid.NewString()
	whID := uuid.NewString()
	salesID := uuid.NewString()
	crmMgrID := uuid.NewString()
	telesaleID := uuid.NewString()
	memberTeleID := uuid.NewString()
	nurseID := uuid.NewString()
	acctID := uuid.NewString()

	type pgUser struct {
		id, email, sid, baseRole string
		roleKeys                 []string
	}
	users := []pgUser{
		{ownerID, "pq-owner@hospital.invalid", uuid.NewString(), "owner", []string{"owner"}},
		{plainID, "pq-plain@hospital.invalid", uuid.NewString(), "member", []string{"member"}},
		{procMgrID, "pq-procmgr@hospital.invalid", uuid.NewString(), "member", []string{"member", "procurement_mgr"}},
		{buyerID, "pq-buyer@hospital.invalid", uuid.NewString(), "member", []string{"member", "buyer"}},
		{whID, "pq-warehouse@hospital.invalid", uuid.NewString(), "member", []string{"warehouse"}},
		{salesID, "pq-sales@hospital.invalid", uuid.NewString(), "member", []string{"sales"}},
		{crmMgrID, "pq-crmmgr@hospital.invalid", uuid.NewString(), "member", []string{"member", "crm_manager"}},
		{telesaleID, "pq-telesale@hospital.invalid", uuid.NewString(), "member", []string{"telesale"}},
		{memberTeleID, "pq-member-telesale@hospital.invalid", uuid.NewString(), "member", []string{"member", "telesale"}},
		{nurseID, "pq-nurse@hospital.invalid", uuid.NewString(), "member", []string{"member", "clinic_staff"}},
		{acctID, "pq-accountant@hospital.invalid", uuid.NewString(), "accountant", []string{"accountant"}},
	}

	exec(`DO $$ BEGIN IF to_regclass($q$private.authentication_policy$q$) IS NOT NULL THEN UPDATE private.authentication_policy SET totp_required = false WHERE singleton; END IF; END $$`)
	exec(`INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, 'Sec PQ PG Hospital', 'sec-pq-pg-' || $1)`, orgID)

	for _, u := range users {
		exec(`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_app_meta_data, raw_user_meta_data)
			VALUES ($1::uuid, $2, $3, now(), '{"provider":"email","providers":["email"]}', '{"segment":"business"}'::jsonb)`, u.id, u.email, passHash)
		exec(`INSERT INTO auth.sessions (id, user_id, aal, not_after, created_at, updated_at)
			VALUES ($1::uuid, $2::uuid, 'aal2', now() + interval '1 hour', now(), now())`, u.sid, u.id)
		exec(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, $3::public.role_enum)`, orgID, u.id, u.baseRole)
		// Trigger on memberships seeds ('member'); replace with exact user_roles slice under test.
		exec(`DELETE FROM public.user_roles WHERE org_id = $1::uuid AND user_id = $2::uuid`, orgID, u.id)
		for _, rk := range u.roleKeys {
			exec(`INSERT INTO public.user_roles (org_id, user_id, role_key) VALUES ($1::uuid, $2::uuid, $3)`, orgID, u.id, rk)
		}
	}

	// Departments & positions for department-scoped KB articles.
	procDeptID, salesDeptID := uuid.NewString(), uuid.NewString()
	exec(`INSERT INTO public.org_departments (id, org_id, name, name_th) VALUES
		($1::uuid, $3::uuid, 'Procurement', 'จัดซื้อ'),
		($2::uuid, $3::uuid, 'Sales', 'ฝ่ายขาย')`, procDeptID, salesDeptID, orgID)
	exec(`INSERT INTO public.org_positions (org_id, department_id, title, user_id) VALUES
		($1::uuid, $2::uuid, 'Buyer', $3::uuid),
		($1::uuid, $4::uuid, 'Sales Rep', $5::uuid)`, orgID, procDeptID, buyerID, salesDeptID, salesID)

	clientID := uuid.NewString()
	telesaleClientID := uuid.NewString()
	salesQuoteID := uuid.NewString()
	unassignedQuoteID := uuid.NewString()
	vendorID := uuid.NewString()
	poID := uuid.NewString()

	exec(`INSERT INTO public.clients (id, org_id, name, owner) VALUES
		($1::uuid, $3::uuid, 'บริษัท สยามโพรเคียวเมนต์ จำกัด', NULL),
		($2::uuid, $3::uuid, 'บริษัท ลูกค้าเทเลเซลล์ จำกัด', $4::uuid)`,
		clientID, telesaleClientID, orgID, telesaleID)
	exec(`INSERT INTO public.quotes (id, org_id, client_id, number, owner, status, notes) VALUES
		($1::uuid, $3::uuid, $4::uuid, 'QT-SALE-8899', $5::uuid, 'draft', 'QT-SALE-8899 ใบเสนอราคาผู้ป่วยองค์กร'),
		($2::uuid, $3::uuid, $4::uuid, 'QT-UNASSIGNED-8899', NULL, 'draft', 'QT-UNASSIGNED-8899 คิวงานขายส่วนกลาง')`,
		salesQuoteID, unassignedQuoteID, orgID, clientID, salesID)
	exec(`INSERT INTO public.quote_items (org_id, quote_id, description, quantity, unit_price_satang, amount_satang) VALUES
		($1::uuid, $2::uuid, 'แพ็กเกจตรวจสุขภาพ QT-SALE-8899', 1, 250000, 250000),
		($1::uuid, $3::uuid, 'แพ็กเกจคิวส่วนกลาง QT-UNASSIGNED-8899', 1, 180000, 180000)`,
		orgID, salesQuoteID, unassignedQuoteID)
	exec(`UPDATE public.quotes SET status = 'sent' WHERE id IN ($1::uuid, $2::uuid) AND org_id = $3::uuid`, salesQuoteID, unassignedQuoteID, orgID)

	exec(`INSERT INTO public.vendors (id, org_id, name, payment_terms_days) VALUES ($1::uuid, $2::uuid, 'บริษัท ซัพพลายกลาง จำกัด', 30)`, vendorID, orgID)
	exec(`INSERT INTO public.purchase_orders (id, org_id, number, vendor_id, status, notes, created_by)
		VALUES ($1::uuid, $2::uuid, 'PO-00000-2026-8899', $3::uuid, 'draft', 'PO-00000-2026-8899 ใบสั่งซื้อเวชภัณฑ์คลังกลาง', $4::uuid)`,
		poID, orgID, vendorID, ownerID)
	exec(`INSERT INTO public.purchase_order_items (org_id, purchase_order_id, description, quantity, unit_cost_satang)
		VALUES ($1::uuid, $2::uuid, 'เวชภัณฑ์คลังกลาง PO-00000-2026-8899', 10, 50000)`, orgID, poID)

	staffArtID, procArtID, salesArtID := uuid.NewString(), uuid.NewString(), uuid.NewString()
	exec(`INSERT INTO public.kb_articles (id, org_id, title, category, tags, body, status, audience_roles, audience_department_ids) VALUES
		($1::uuid, $4::uuid, 'นโยบายการเบิกค่าเดินทางพนักงานทั่วไป', 'สวัสดิการ', ARRAY['HDG-STAFF-8899'], 'พนักงานเบิกค่าเดินทางปฏิบัติงานได้ตามใบเสร็จไม่เกิน 600 บาทต่อวัน', 'published', '{}', '{}'),
		($2::uuid, $4::uuid, 'ระเบียบจัดซื้อ PO-00000-2026-8899 คลังกลาง', 'จัดซื้อ', ARRAY['HDG-PROC-8899'], 'เจ้าหน้าที่จัดซื้อตรวจสอบใบสั่งซื้อ PO-00000-2026-8899 และตรวจรับสามทางทุกสัปดาห์', 'published', '{}', ARRAY[$5::uuid]),
		($3::uuid, $4::uuid, 'แนวทางใบเสนอราคา QT-SALE-8899 ฝ่ายขาย', 'ฝ่ายขาย', ARRAY['HDG-QUO-8899'], 'พนักงานขายจัดทำและติดตามใบเสนอราคา QT-SALE-8899 ภายใน 48 ชั่วโมง', 'published', '{}', ARRAY[$6::uuid])`,
		staffArtID, procArtID, salesArtID, orgID, procDeptID, salesDeptID)

	noteID := uuid.NewString()
	exec(`INSERT INTO public.knowledge_notes (id, org_id, slug, title, body, visibility, author_id, updated_by)
		VALUES ($1::uuid, $2::uuid, 'staff-req-guide', 'คู่มือขอซื้อภายในสำหรับพนักงาน', 'พนักงานทุกคนยื่นคำขอซื้อผ่านเมนูขอซื้อภายในได้โดยไม่ต้องเปิดใบสั่งซื้อเอง', 'workspace', $3::uuid, $3::uuid)`,
		noteID, orgID, ownerID)

	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{
		Env:             env,
		DataFactoryDir:  dfDir,
		CookieMasterKey: testDaemonKey(88),
	}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()

	svc, err := nativeauth.NewService(nativeauth.ServiceConfig{
		Store:    rt.authStore,
		HS256Key: jwtSecret,
	})
	if err != nil {
		t.Fatal(err)
	}

	httpClient := &http.Client{Timeout: 15 * time.Second}
	cookies := map[string]*http.Cookie{}
	byEmail := map[string]pgUser{}
	for _, u := range users {
		byEmail[u.email] = u
		res := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
			"email": u.email, "password": password,
		}, nil)
		body := readAllClose(t, res)
		c := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || c == nil {
			t.Fatalf("login %s: status=%d body=%s", u.email, res.StatusCode, body)
		}
		cookies[u.email] = c
	}

	resolveUser := func(u pgUser) (context.Context, *http.Request, erpwire.Actor) {
		tok, err := svc.MintAccessJWT(
			nativeauth.UserRecord{ID: u.id, Email: u.email},
			nativeauth.SessionRecord{ID: u.sid, UserID: u.id, AAL: erpwire.AAL2},
		)
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/chat", nil)
		req.Host = strings.TrimPrefix(ts.URL, "http://")
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Authorization", "Bearer "+tok)
		aCtx, actor, err := rt.actorResolver(req)
		if err != nil {
			t.Fatalf("actorResolver %s: %v", u.email, err)
		}
		return aCtx, req, actor
	}

	withAuthUserTx := func(u pgUser, fn func(pgx.Tx)) {
		t.Helper()
		tx, err := adminPool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		claims, _ := json.Marshal(map[string]any{"sub": u.id, "session_id": u.sid, "role": "authenticated", "aal": "aal2"})
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE authenticated`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('request.jwt.claim.sub', $1, true), set_config('request.jwt.claim.role', 'authenticated', true), set_config('request.jwt.claims', $2, true)`, u.id, string(claims)); err != nil {
			t.Fatal(err)
		}
		fn(tx)
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Index general RAG chunks as owner.
	idxRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/rag/index", map[string]any{"limit": 30}, cookies["pq-owner@hospital.invalid"])
	idxBody := readAllClose(t, idxRes)
	if idxRes.StatusCode != http.StatusOK || !strings.Contains(string(idxBody), `"ok":true`) {
		t.Fatalf("POST /api/v2/ai/rag/index: status=%d body=%s", idxRes.StatusCode, idxBody)
	}
	for _, kind := range []string{"purchase_order", "quote", "note"} {
		var cnt int
		if err := adminPool.QueryRow(ctx, `SELECT count(*)::int FROM public.knowledge_chunks WHERE org_id = $1::uuid AND source_kind = $2`, orgID, kind).Scan(&cnt); err != nil || cnt == 0 {
			t.Fatalf("expected indexed %s chunk, count=%d err=%v", kind, cnt, err)
		}
	}

	// 2. Plain member: session permissions, HTTP pages/APIs (403), direct PG tables (0 rows), /erp-suite PO/RFQ gates,
	// RAG search, kb/ask, chat meta + system prompt + model messages, AI metrics, and agent tools.
	sRes := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/auth/session", nil, cookies["pq-plain@hospital.invalid"])
	sBody := readAllClose(t, sRes)
	var sess struct {
		Permissions []string `json:"permissions"`
	}
	if sRes.StatusCode != http.StatusOK || json.Unmarshal(sBody, &sess) != nil {
		t.Fatalf("plain GET /api/auth/session: %d %s", sRes.StatusCode, sBody)
	}
	if slices.Contains(sess.Permissions, "purchases:access") || slices.Contains(sess.Permissions, "quotes:access") ||
		!slices.Contains(sess.Permissions, "requisitions:access") || !slices.Contains(sess.Permissions, "expenses:access") {
		t.Fatalf("plain session permissions unexpected: %v", sess.Permissions)
	}

	for _, ep := range []struct {
		method, path string
		body         any
	}{
		{http.MethodGet, "/api/v2/finance/purchases", nil},
		{http.MethodGet, "/api/v2/finance/quotes", nil},
		{http.MethodPost, "/api/v2/finance/quotes", map[string]any{"quote_no": "QT-DENIED", "client_name": "X", "subtotal_satang": 1000}},
		{http.MethodPost, "/api/v2/erp/supply/purchase-orders", map[string]any{"no": "PO-SUITE-DENIED"}},
		{http.MethodPost, "/api/v2/erp/procurement/rfq-award", map[string]any{"id": "PR-DENIED"}},
	} {
		res := doSameOriginReq(t, httpClient, ep.method, ts.URL, ep.path, ep.body, cookies["pq-plain@hospital.invalid"])
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusForbidden {
			t.Fatalf("plain %s %s = %d, want 403 (%s)", ep.method, ep.path, res.StatusCode, body)
		}
	}

	erpOvRes := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/erp/overview", nil, cookies["pq-plain@hospital.invalid"])
	erpOvBody := readAllClose(t, erpOvRes)
	if erpOvRes.StatusCode != http.StatusOK {
		t.Fatalf("plain GET /api/v2/erp/overview = %d (%s)", erpOvRes.StatusCode, erpOvBody)
	}
	var erpOv map[string]any
	if err := json.Unmarshal(erpOvBody, &erpOv); err != nil {
		t.Fatal(err)
	}
	if sc, ok := erpOv["supply_chain"].(map[string]any); ok {
		for _, hiddenKey := range []string{"purchase_orders", "rfqs", "blanket_agreements", "purchase_orders_count"} {
			if _, leaked := sc[hiddenKey]; leaked {
				t.Fatalf("plain /api/v2/erp/overview leaked supply_chain.%s: %s", hiddenKey, erpOvBody)
			}
		}
	}

	withAuthUserTx(byEmail["pq-plain@hospital.invalid"], func(tx pgx.Tx) {
		for _, q := range []string{
			`SELECT count(*)::int FROM public.purchase_orders`,
			`SELECT count(*)::int FROM public.purchase_order_items`,
			`SELECT count(*)::int FROM public.quotes`,
			`SELECT count(*)::int FROM public.quote_items`,
			`SELECT count(*)::int FROM public.knowledge_chunks WHERE source_kind IN ('purchase_order', 'quote')`,
		} {
			var cnt int
			if err := tx.QueryRow(ctx, q).Scan(&cnt); err != nil || cnt != 0 {
				t.Fatalf("plain PG query %q got count=%d err=%v", q, cnt, err)
			}
		}
		for _, neg := range []struct {
			name, sql string
			args      []any
		}{
			{"read erp_book_events", `SELECT count(*)::int FROM public.erp_book_events`, nil},
			{"insert purchase_orders", `INSERT INTO public.purchase_orders (org_id, number, vendor_id) VALUES ($1::uuid, 'PO-PG-DENIED', $2::uuid)`, []any{orgID, vendorID}},
			{"insert quotes", `INSERT INTO public.quotes (org_id, client_id, number) VALUES ($1::uuid, $2::uuid, 'QT-PG-DENIED')`, []any{orgID, clientID}},
		} {
			if _, err := tx.Exec(ctx, `SAVEPOINT sp_neg`); err != nil {
				t.Fatal(err)
			}
			var err error
			if strings.HasPrefix(neg.sql, "SELECT") {
				var c int
				err = tx.QueryRow(ctx, neg.sql, neg.args...).Scan(&c)
			} else {
				_, err = tx.Exec(ctx, neg.sql, neg.args...)
			}
			if err == nil {
				t.Fatalf("expected plain authenticated %s to fail", neg.name)
			}
			if _, rbErr := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT sp_neg`); rbErr != nil {
				t.Fatal(rbErr)
			}
		}
	})

	for _, query := range []string{"PO-00000-2026-8899 เวชภัณฑ์คลังกลาง", "QT-SALE-8899 ใบเสนอราคา", "QT-UNASSIGNED-8899 คิวงานขาย"} {
		ragRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/rag/search", map[string]any{"query": query, "limit": 10}, cookies["pq-plain@hospital.invalid"])
		ragBody := readAllClose(t, ragRes)
		if ragRes.StatusCode != http.StatusOK {
			t.Fatalf("plain rag/search(%q) = %d %s", query, ragRes.StatusCode, ragBody)
		}
		var parsed ragSearchResult
		if err := json.Unmarshal(ragBody, &parsed); err != nil {
			t.Fatal(err)
		}
		for _, h := range parsed.Hits {
			if h.SourceKind == "purchase_order" || h.SourceKind == "quote" || h.Module == "purchases" || h.Module == "quotes" {
				t.Fatalf("plain rag/search(%q) leaked hit: %+v", query, h)
			}
		}
	}
	noteRagRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/rag/search", map[string]any{"query": "คู่มือขอซื้อภายในสำหรับพนักงาน", "limit": 8}, cookies["pq-plain@hospital.invalid"])
	noteRagBody := readAllClose(t, noteRagRes)
	if noteRagRes.StatusCode != http.StatusOK || !strings.Contains(string(noteRagBody), `"source_kind":"note"`) {
		t.Fatalf("plain rag/search lost workspace note: %d %s", noteRagRes.StatusCode, noteRagBody)
	}

	for _, kbQ := range []string{"ระเบียบจัดซื้อ PO-00000-2026-8899 คลังกลาง", "แนวทางใบเสนอราคา QT-SALE-8899 ฝ่ายขาย"} {
		resp := kbAsk(t, ts, httpClient, cookies["pq-plain@hospital.invalid"], kbQ, "")
		if !resp.Refused || len(resp.Citations) != 0 {
			t.Fatalf("plain kb/ask(%q) leaked restricted article: %+v", kbQ, resp)
		}
	}
	staffKB := kbAsk(t, ts, httpClient, cookies["pq-plain@hospital.invalid"], "นโยบายการเบิกค่าเดินทางพนักงานทั่วไป เบิกได้เท่าไร", "")
	if staffKB.Refused || !kbCites(staffKB, staffArtID) {
		t.Fatalf("plain kb/ask lost general staff KB article: %+v", staffKB)
	}

	mu.Lock()
	lastChatSys, lastChatMsgs, lastChatTools = "", nil, nil
	mu.Unlock()
	chatRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"model": "qwen3.5:4b-q4_K_M", "scope": "erp", "use_rag": true, "use_tools": true,
		"message": "ตรวจสอบใบสั่งซื้อ PO-00000-2026-8899 และใบเสนอราคา QT-SALE-8899 QT-UNASSIGNED-8899",
	}, cookies["pq-plain@hospital.invalid"])
	if chatRes.StatusCode != http.StatusOK {
		t.Fatalf("plain POST /api/v2/ai/chat = %d %s", chatRes.StatusCode, readAllClose(t, chatRes))
	}
	var metaLine string
	var meta struct {
		ERPSummary map[string]any `json:"erp_summary"`
		RAGHits    []ragHit       `json:"rag_hits"`
	}
	sc := bufio.NewScanner(chatRes.Body)
	for sc.Scan() {
		line := sc.Text()
		var ev map[string]any
		if json.Unmarshal([]byte(line), &ev) == nil && ev["type"] == "meta" {
			metaLine = line
			_ = json.Unmarshal([]byte(line), &meta)
		}
	}
	_ = chatRes.Body.Close()
	if metaLine == "" {
		t.Fatal("plain chat missing meta event")
	}
	for _, h := range meta.RAGHits {
		if h.SourceKind == "purchase_order" || h.SourceKind == "quote" || h.Module == "purchases" || h.Module == "quotes" {
			t.Fatalf("plain chat meta.rag_hits leaked PO/quote: %+v", h)
		}
	}
	if _, hasQuotes := meta.ERPSummary["quotes"]; hasQuotes {
		t.Fatalf("plain chat meta.erp_summary leaked quotes: %v", meta.ERPSummary)
	}
	if _, hasClients := meta.ERPSummary["clients"]; hasClients { // plain staff hold no CRM (item 184 staff table)
		t.Fatalf("plain chat meta.erp_summary leaked clients: %v", meta.ERPSummary)
	}
	mu.Lock()
	var nonUserMsgs []map[string]any
	for _, m := range lastChatMsgs {
		if m["role"] != "user" {
			nonUserMsgs = append(nonUserMsgs, m)
		}
	}
	nonUserRaw, _ := json.Marshal(nonUserMsgs)
	sysCopy := lastChatSys
	mu.Unlock()
	for _, secret := range []string{"PO-00000-2026-8899", "QT-SALE-8899", "QT-UNASSIGNED-8899"} {
		if strings.Contains(metaLine, secret) || strings.Contains(string(nonUserRaw), secret) {
			t.Fatalf("plain chat context leaked %s: meta=%s msgs=%s", secret, metaLine, nonUserRaw)
		}
	}
	if !strings.Contains(sysCopy, "no permission for purchase orders") || !strings.Contains(sysCopy, "no permission for quotations") {
		t.Fatalf("plain chat system prompt missing refusal rules: %s", sysCopy)
	}

	metricsRes := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/workspace/blueprint", nil, cookies["pq-plain@hospital.invalid"])
	metricsBody := readAllClose(t, metricsRes)
	var metricsResp struct {
		Metrics map[string]any `json:"metrics"`
	}
	if metricsRes.StatusCode != http.StatusOK || json.Unmarshal(metricsBody, &metricsResp) != nil {
		t.Fatalf("plain GET /api/v2/workspace/blueprint = %d %s", metricsRes.StatusCode, metricsBody)
	}
	if int64Value(metricsResp.Metrics["quotesTotal"]) != 0 || int64Value(metricsResp.Metrics["quotesOpen"]) != 0 || int64Value(metricsResp.Metrics["invoicesTotal"]) != 0 {
		t.Fatalf("plain /api/v2/workspace/blueprint leaked quotes/invoices totals: %s", metricsBody)
	}

	var tracker agent.TaintTracker
	plainCtx, plainReq, plainActor := resolveUser(byEmail["pq-plain@hospital.invalid"])
	ragToolOut, _, _, ragToolOK := rt.executeAgentTool(plainCtx, plainReq, plainActor, &tracker, nil, time.Now(), "search_knowledge_rag", `{"query":"PO-00000-2026-8899 QT-SALE-8899","limit":10}`)
	if !ragToolOK || strings.Contains(ragToolOut, `"source_kind":"purchase_order"`) || strings.Contains(ragToolOut, `"source_kind":"quote"`) {
		t.Fatalf("plain search_knowledge_rag leaked PO/quote: ok=%v out=%s", ragToolOK, ragToolOut)
	}
	suiteOut, _, _, suiteOK := rt.executeAgentTool(plainCtx, plainReq, plainActor, &tracker, nil, time.Now(), "get_erp_suite_overview", `{"domain":"all"}`)
	if !suiteOK || strings.Contains(suiteOut, `"purchase_orders"`) || strings.Contains(suiteOut, `"purchase_orders_count"`) || strings.Contains(suiteOut, `"rfqs_count"`) {
		t.Fatalf("plain get_erp_suite_overview leaked purchase orders: ok=%v out=%s", suiteOK, suiteOut)
	}

	// 3. Procurement roles (procurement_mgr, buyer, warehouse) keep the purchases module. Unbound they read the whole
	// organisation (owner 2026-12-11); bound to 00001 in step 7 they no longer see the HQ order (owner 2026-12-10).
	// Quote roles (sales, crm_manager) keep serving as on main.
	checkPOs := func(email string, cookie *http.Cookie, want bool) {
		res := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/purchases", nil, cookie)
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusOK || strings.Contains(string(body), "PO-00000-2026-8899") != want {
			t.Fatalf("%s GET /api/v2/finance/purchases (want PO %v): status=%d body=%s", email, want, res.StatusCode, body)
		}
		// The buyer's KB article quotes the number, so only the purchase_order source kind tells the PO apart.
		ragRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/rag/search", map[string]any{"query": "PO-00000-2026-8899", "limit": 8}, cookie)
		ragBody := readAllClose(t, ragRes)
		if ragRes.StatusCode != http.StatusOK || strings.Contains(string(ragBody), `"source_kind":"purchase_order"`) != want {
			t.Fatalf("%s rag/search (want PO hit %v): status=%d body=%s", email, want, ragRes.StatusCode, ragBody)
		}
		uCtx, uReq, uActor := resolveUser(byEmail[email])
		uSuite, _, _, uOK := rt.executeAgentTool(uCtx, uReq, uActor, &tracker, nil, time.Now(), "get_erp_suite_overview", `{"domain":"all"}`)
		if !uOK || !strings.Contains(uSuite, `"purchase_orders_count"`) {
			t.Fatalf("%s get_erp_suite_overview missing purchase_orders_count: ok=%v out=%s", email, uOK, uSuite)
		}
	}
	for _, email := range []string{"pq-procmgr@hospital.invalid", "pq-buyer@hospital.invalid", "pq-warehouse@hospital.invalid"} {
		checkPOs(email, cookies[email], true)
	}
	buyerKB := kbAsk(t, ts, httpClient, cookies["pq-buyer@hospital.invalid"], "ระเบียบจัดซื้อ PO-00000-2026-8899 คลังกลาง", "")
	if buyerKB.Refused || !kbCites(buyerKB, procArtID) {
		t.Fatalf("buyer kb/ask missing procurement article: %+v", buyerKB)
	}

	for _, email := range []string{"pq-sales@hospital.invalid", "pq-crmmgr@hospital.invalid"} {
		packet := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/quotes/"+salesQuoteID+"/print", nil, cookies[email])
		raw := string(readAllClose(t, packet))
		if packet.StatusCode != 200 || !strings.Contains(packet.Header.Get("Cache-Control"), "no-store") || !strings.Contains(raw, "แพ็กเกจตรวจสุขภาพ QT-SALE-8899") || !strings.Contains(raw, "250000") || strings.Contains(raw, "ใบเสนอราคาผู้ป่วยองค์กร") || strings.Contains(raw, "tax_id") || strings.Contains(raw, "UNASSIGNED") {
			t.Fatalf("scoped quote print returned status %d or wrong columns", packet.StatusCode)
		}
		res := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/quotes", nil, cookies[email])
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusOK || !strings.Contains(string(body), "QT-SALE-8899") || !strings.Contains(string(body), "QT-UNASSIGNED-8899") {
			t.Fatalf("%s GET /api/v2/finance/quotes missing quotes: status=%d body=%s", email, res.StatusCode, body)
		}
		ragRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/rag/search", map[string]any{"query": "QT-SALE-8899", "limit": 8}, cookies[email])
		ragBody := readAllClose(t, ragRes)
		if ragRes.StatusCode != http.StatusOK || !strings.Contains(string(ragBody), `"source_kind":"quote"`) || !strings.Contains(string(ragBody), "QT-SALE-8899") {
			t.Fatalf("%s rag/search missing quote hit: status=%d body=%s", email, ragRes.StatusCode, ragBody)
		}
		cRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"model": "qwen3.5:4b-q4_K_M", "scope": "erp", "use_rag": true, "use_tools": false,
			"message": "สรุปใบเสนอราคา QT-SALE-8899",
		}, cookies[email])
		var qMeta struct {
			ERPSummary map[string]any `json:"erp_summary"`
			RAGHits    []ragHit       `json:"rag_hits"`
		}
		qSC := bufio.NewScanner(cRes.Body)
		for qSC.Scan() {
			var ev map[string]any
			if json.Unmarshal(qSC.Bytes(), &ev) == nil && ev["type"] == "meta" {
				_ = json.Unmarshal(qSC.Bytes(), &qMeta)
			}
		}
		_ = cRes.Body.Close()
		if _, hasQuotes := qMeta.ERPSummary["quotes"]; !hasQuotes || !slices.ContainsFunc(qMeta.RAGHits, func(h ragHit) bool { return h.SourceKind == "quote" }) {
			t.Fatalf("%s chat meta missing quotes summary/hits: summary=%v hits=%+v", email, qMeta.ERPSummary, qMeta.RAGHits)
		}
	}
	salesKB := kbAsk(t, ts, httpClient, cookies["pq-sales@hospital.invalid"], "แนวทางใบเสนอราคา QT-SALE-8899 ฝ่ายขาย", "")
	if salesKB.Refused || !kbCites(salesKB, salesArtID) {
		t.Fatalf("sales kb/ask missing sales article: %+v", salesKB)
	}

	// 4. telesale creates, edits (quote + items), and sends (draft -> sent) its own draft quote, and only sees its own quotes.
	telePost := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/finance/quotes", map[string]any{
		"quote_no":        "QT-TELE-8899",
		"client_name":     "บริษัท ลูกค้าเทเลเซลล์ จำกัด",
		"subtotal_satang": 150000,
	}, cookies["pq-telesale@hospital.invalid"])
	telePostBody := readAllClose(t, telePost)
	if telePost.StatusCode != http.StatusOK && telePost.StatusCode != http.StatusCreated {
		t.Fatalf("telesale POST /api/v2/finance/quotes failed: status=%d body=%s", telePost.StatusCode, telePostBody)
	}
	var teleCreated struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(telePostBody, &teleCreated); err != nil || teleCreated.ID == "" {
		var nested struct {
			Item struct {
				ID string `json:"id"`
			} `json:"item"`
		}
		_ = json.Unmarshal(telePostBody, &nested)
		teleCreated.ID = nested.Item.ID
	}
	if teleCreated.ID == "" {
		t.Fatalf("could not extract telesale quote id from %s", telePostBody)
	}
	withAuthUserTx(byEmail["pq-telesale@hospital.invalid"], func(tx pgx.Tx) {
		if _, err := tx.Exec(ctx, `UPDATE public.quote_items SET description = 'แพ็กเกจปรับปรุงใหม่ QT-TELE-8899' WHERE org_id = $1::uuid AND quote_id = $2::uuid`, orgID, teleCreated.ID); err != nil {
			t.Fatalf("telesale edit quote_items failed: %v", err)
		}
		var newStatus string
		if err := tx.QueryRow(ctx, `UPDATE public.quotes SET notes = 'ส่งโดยเทเลเซล QT-TELE-8899', status = 'sent' WHERE org_id = $1::uuid AND id = $2::uuid RETURNING status`, orgID, teleCreated.ID).Scan(&newStatus); err != nil || newStatus != "sent" {
			t.Fatalf("telesale edit/send own quote failed: status=%q err=%v", newStatus, err)
		}
	})
	teleGet := readAllClose(t, doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/quotes", nil, cookies["pq-telesale@hospital.invalid"]))
	if !strings.Contains(string(teleGet), "QT-TELE-8899") || strings.Contains(string(teleGet), "QT-SALE-8899") || strings.Contains(string(teleGet), "QT-UNASSIGNED-8899") {
		t.Fatalf("telesale GET /api/v2/finance/quotes scope mismatch: %s", teleGet)
	}

	// Re-index as owner and confirm telesale finds its own sent quote via RAG without seeing sales/unassigned quotes.
	_ = readAllClose(t, doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/rag/index", map[string]any{"limit": 30}, cookies["pq-owner@hospital.invalid"]))
	teleRag := readAllClose(t, doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/rag/search", map[string]any{"query": "QT-TELE-8899 QT-UNASSIGNED-8899", "limit": 10}, cookies["pq-telesale@hospital.invalid"]))
	var teleRagParsed ragSearchResult
	if err := json.Unmarshal(teleRag, &teleRagParsed); err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(teleRagParsed.Hits, func(h ragHit) bool { return strings.Contains(h.Content, "QT-TELE-8899") }) ||
		slices.ContainsFunc(teleRagParsed.Hits, func(h ragHit) bool {
			return strings.Contains(h.Content, "QT-UNASSIGNED-8899") || strings.Contains(h.Content, "QT-SALE-8899")
		}) {
		t.Fatalf("telesale rag/search scope mismatch: %s", teleRag)
	}

	// 5. member + telesale in user_roles no longer opens the org-wide unassigned quote queue.
	_, _, mtActor := resolveUser(byEmail["pq-member-telesale@hospital.invalid"])
	if mtActor.HoldsModuleBeyond("quotes", "telesale") {
		t.Fatal("expected member+telesale HoldsModuleBeyond(quotes, telesale) == false after member lost quotes")
	}
	withAuthUserTx(byEmail["pq-member-telesale@hospital.invalid"], func(tx pgx.Tx) {
		var visibleCnt int
		if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM public.quotes WHERE org_id = $1::uuid AND id IN ($2::uuid, $3::uuid)`, orgID, unassignedQuoteID, salesQuoteID).Scan(&visibleCnt); err != nil || visibleCnt != 0 {
			t.Fatalf("member+telesale saw %d unassigned/other quotes in PG, want 0 (err=%v)", visibleCnt, err)
		}
	})
	mtQuotes := readAllClose(t, doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/quotes", nil, cookies["pq-member-telesale@hospital.invalid"]))
	if strings.Contains(string(mtQuotes), "QT-UNASSIGNED-8899") || strings.Contains(string(mtQuotes), "QT-SALE-8899") {
		t.Fatalf("member+telesale GET /api/v2/finance/quotes leaked unassigned or other seller quote: %s", mtQuotes)
	}
	mtRag := readAllClose(t, doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/rag/search", map[string]any{"query": "QT-UNASSIGNED-8899", "limit": 10}, cookies["pq-member-telesale@hospital.invalid"]))
	var mtRagParsed ragSearchResult
	if err := json.Unmarshal(mtRag, &mtRagParsed); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(mtRagParsed.Hits, func(h ragHit) bool {
		return h.SourceKind == "quote" || strings.Contains(h.Content, "QT-UNASSIGNED-8899")
	}) {
		t.Fatalf("member+telesale rag/search leaked unassigned quote: %s", mtRag)
	}

	// 6. Plain member staff purchase request through the requisitions module still works.
	withAuthUserTx(byEmail["pq-plain@hospital.invalid"], func(tx pgx.Tx) {
		var reqID string
		if err := tx.QueryRow(ctx,
			`SELECT public.save_purchase_requisition($1::uuid, null, 'ขอซื้อวัสดุสำนักงาน', 'ใช้ในงานประจำวัน', 'OPEX-01', current_date + 7, '[{"description":"กระดาษ A4","quantity":5,"unit":"box","estimated_unit_cost_satang":12000}]'::jsonb)::text`,
			orgID,
		).Scan(&reqID); err != nil || reqID == "" {
			t.Fatalf("plain save_purchase_requisition failed: reqID=%q err=%v", reqID, err)
		}
		var needsApproval bool
		if err := tx.QueryRow(ctx, `SELECT public.submit_purchase_requisition($1::uuid, $2::uuid)`, orgID, reqID).Scan(&needsApproval); err != nil {
			t.Fatalf("plain submit_purchase_requisition failed: %v", err)
		}
		var st string
		if err := tx.QueryRow(ctx, `SELECT status FROM public.purchase_requisitions WHERE org_id = $1::uuid AND id = $2::uuid`, orgID, reqID).Scan(&st); err != nil || st != "submitted" {
			t.Fatalf("plain read purchase_requisitions status=%q err=%v", st, err)
		}
	})
	reqPost := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ops/requisitions", map[string]any{
		"req_no":       "REQ-STAFF-8899",
		"department":   "OPD",
		"requested_by": "Staff Member",
	}, cookies["pq-plain@hospital.invalid"])
	reqPostBody := readAllClose(t, reqPost)
	if reqPost.StatusCode != http.StatusCreated && reqPost.StatusCode != http.StatusOK {
		t.Fatalf("plain POST /api/v2/ops/requisitions failed: status=%d body=%s", reqPost.StatusCode, reqPostBody)
	}
	reqGet := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/ops/requisitions", nil, cookies["pq-plain@hospital.invalid"])
	reqGetBody := readAllClose(t, reqGet)
	if reqGet.StatusCode != http.StatusOK || !strings.Contains(string(reqGetBody), `"department":"OPD"`) || !strings.Contains(string(reqGetBody), `"requested_by":"Staff Member"`) || !strings.Contains(string(reqGetBody), `"req_no":"PR-`) {
		t.Fatalf("plain GET /api/v2/ops/requisitions failed: status=%d body=%s", reqGet.StatusCode, reqGetBody)
	}

	// 7. Branch-bound quote holders (sales, crm_manager, telesale at 00001) create a draft,
	// list it back, open it by id, and get branch_code = "00001" while 00002 cannot see it.
	t.Run("BranchBoundHoldersCreateListAndOpenOwnDraft", func(t *testing.T) {
		exec(`INSERT INTO public.org_branches (org_id, branch_code, name, active) VALUES
			($1::uuid, '00000', 'HQ', true),
			($1::uuid, '00001', 'Branch 00001', true),
			($1::uuid, '00002', 'Branch 00002', true)
			ON CONFLICT (org_id, branch_code) DO UPDATE SET active = true`, orgID)
		exec(`INSERT INTO public.org_sites (org_id, site_code, name) VALUES
			($1::uuid, '00000', 'HQ'),
			($1::uuid, '00001', 'Branch 00001'),
			($1::uuid, '00002', 'Branch 00002')
			ON CONFLICT (org_id, site_code) DO NOTHING`, orgID)

		otherBranchSalesID := uuid.NewString()
		otherSID := uuid.NewString()
		otherEmail := "pq-sales-b2@hospital.invalid"
		checkerID := uuid.NewString()
		checkerSID := uuid.NewString()
		checkerEmail := "pq-checker@hospital.invalid"
		for _, nu := range []pgUser{
			{otherBranchSalesID, otherEmail, otherSID, "member", []string{"sales"}},
			{checkerID, checkerEmail, checkerSID, "admin", []string{"admin"}},
		} {
			exec(`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_app_meta_data, raw_user_meta_data)
				VALUES ($1::uuid, $2, $3, now(), '{"provider":"email","providers":["email"]}', '{"segment":"business"}'::jsonb)`,
				nu.id, nu.email, passHash)
			exec(`INSERT INTO auth.sessions (id, user_id, aal, not_after, created_at, updated_at)
				VALUES ($1::uuid, $2::uuid, 'aal2', now() + interval '1 hour', now(), now())`, nu.sid, nu.id)
			exec(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, $3::public.role_enum)`, orgID, nu.id, nu.baseRole)
			exec(`DELETE FROM public.user_roles WHERE org_id = $1::uuid AND user_id = $2::uuid`, orgID, nu.id)
			exec(`INSERT INTO public.user_roles (org_id, user_id, role_key) VALUES ($1::uuid, $2::uuid, $3)`, orgID, nu.id, nu.roleKeys[0])
		}

		bindHolder := func(uid, roleKey, site string) {
			reqClaims, _ := json.Marshal(map[string]any{"sub": checkerID, "role": "authenticated", "aal": "aal2"})
			appClaims, _ := json.Marshal(map[string]any{"sub": ownerID, "role": "authenticated", "aal": "aal2"})
			exec(fmt.Sprintf(`BEGIN;
				SELECT set_config('request.jwt.claims', '%s', true);
				INSERT INTO public.staff_role_bindings (org_id, user_id, role_key, site_codes, department_codes, requested_by)
				VALUES ('%s'::uuid, '%s'::uuid, '%s', ARRAY['%s'], '{}', '%s'::uuid)
				ON CONFLICT DO NOTHING;
				SELECT set_config('request.jwt.claims', '%s', true);
				UPDATE public.staff_role_bindings SET active = true, approved_by = '%s'::uuid
				WHERE org_id = '%s'::uuid AND user_id = '%s'::uuid AND role_key = '%s' AND NOT active;
			COMMIT;`, string(reqClaims), orgID, uid, roleKey, site, checkerID, string(appClaims), ownerID, orgID, uid, roleKey))
		}
		bindHolder(salesID, "sales", "00001")
		bindHolder(crmMgrID, "crm_manager", "00001")
		bindHolder(telesaleID, "telesale", "00001")
		bindHolder(otherBranchSalesID, "sales", "00002")

		loginCookie := func(email string) *http.Cookie {
			res := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
				"email": email, "password": password,
			}, nil)
			body := readAllClose(t, res)
			c := findSessionCookie(res, rt.vault.Name())
			if res.StatusCode != http.StatusOK || c == nil {
				t.Fatalf("re-login %s: status=%d body=%s", email, res.StatusCode, body)
			}
			return c
		}

		// Bound to branch 00001, the procurement roles lose the HQ purchase order they read unbound in step 3.
		for _, u := range []struct{ id, role, email string }{
			{procMgrID, "procurement_mgr", "pq-procmgr@hospital.invalid"},
			{buyerID, "buyer", "pq-buyer@hospital.invalid"},
			{whID, "warehouse", "pq-warehouse@hospital.invalid"},
		} {
			bindHolder(u.id, u.role, "00001")
			checkPOs(u.email, loginCookie(u.email), false)
		}

		// Re-login after binding changes so actors reflect 00001 and 00002 bindings.
		b2Cookie := loginCookie(otherEmail)
		for _, h := range []struct {
			user       pgUser
			clientName string
		}{
			{byEmail["pq-sales@hospital.invalid"], "ลูกค้าสาขา00001-Sales"},
			{byEmail["pq-crmmgr@hospital.invalid"], "ลูกค้าสาขา00001-CRM"},
			{byEmail["pq-telesale@hospital.invalid"], "ลูกค้าสาขา00001-Telesale"},
		} {
			cid := uuid.NewString()
			exec(`INSERT INTO public.clients (id, org_id, name, owner, site_code) VALUES ($1::uuid, $2::uuid, $3, $4::uuid, '00001')`,
				cid, orgID, h.clientName, h.user.id)
			cookie := loginCookie(h.user.email)
			createRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/finance/quotes", map[string]any{
				"client_name":     h.clientName,
				"subtotal_satang": 150000,
			}, cookie)
			createBody := readAllClose(t, createRes)
			if createRes.StatusCode != http.StatusCreated {
				t.Fatalf("%s create branch quote failed: status=%d body=%s", h.user.email, createRes.StatusCode, createBody)
			}
			var created struct {
				Item struct {
					ID         string `json:"id"`
					QuoteNo    string `json:"quote_no"`
					BranchCode string `json:"branch_code"`
				} `json:"item"`
			}
			if err := json.Unmarshal(createBody, &created); err != nil {
				t.Fatalf("%s unmarshal create quote: %v (%s)", h.user.email, err, createBody)
			}
			if created.Item.ID == "" || created.Item.BranchCode != "00001" || !strings.HasPrefix(created.Item.QuoteNo, "QUO-00001-") {
				t.Fatalf("%s quote expected branch_code=00001 and QUO-00001-*, got %+v", h.user.email, created.Item)
			}

			// List via GET /api/v2/finance/quotes
			listRes := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/quotes", nil, cookie)
			listBody := readAllClose(t, listRes)
			if listRes.StatusCode != http.StatusOK || !strings.Contains(string(listBody), created.Item.ID) || !strings.Contains(string(listBody), created.Item.QuoteNo) {
				t.Fatalf("%s list quotes missing own draft %s: %s", h.user.email, created.Item.ID, listBody)
			}

			// Open via GET /api/v2/finance/quotes?id=<id>
			openRes := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/quotes?id="+created.Item.ID, nil, cookie)
			openBody := readAllClose(t, openRes)
			if openRes.StatusCode != http.StatusOK || !strings.Contains(string(openBody), created.Item.ID) || !strings.Contains(string(openBody), `"branch_code":"00001"`) {
				t.Fatalf("%s open quote %s failed: status=%d body=%s", h.user.email, created.Item.ID, openRes.StatusCode, openBody)
			}

			// Direct PG RLS check for branch_code = '00001'
			withAuthUserTx(h.user, func(tx pgx.Tx) {
				var bc string
				if err := tx.QueryRow(ctx, `SELECT coalesce(branch_code, '') FROM public.quotes WHERE org_id = $1::uuid AND id = $2::uuid`, orgID, created.Item.ID).Scan(&bc); err != nil || bc != "00001" {
					t.Fatalf("%s direct PG read quote branch_code=%q err=%v", h.user.email, bc, err)
				}
			})

			// 00002 branch-bound holder cannot see 00001 draft.
			b2List := readAllClose(t, doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/quotes", nil, b2Cookie))
			if strings.Contains(string(b2List), created.Item.ID) {
				t.Fatalf("00002 sales holder saw 00001 draft %s: %s", created.Item.ID, b2List)
			}
		}
	})

	// 8. clinic_staff loses all five quote grants (cannot list, create, open, or find quotes),
	// while accountant keeps quotes:access + quotes:create unchanged.
	t.Run("ClinicStaffDeniedAndAccountantKeepsQuotes", func(t *testing.T) {
		nurseCookie := cookies["pq-nurse@hospital.invalid"]
		for _, ep := range []struct {
			method, path string
			body         any
		}{
			{http.MethodGet, "/api/v2/finance/quotes", nil},
			{http.MethodGet, "/api/v2/finance/quotes?id=" + unassignedQuoteID, nil},
			{http.MethodGet, "/api/v2/finance/quotes?id=" + salesQuoteID, nil},
			{http.MethodGet, "/api/v2/finance/quotes/" + salesQuoteID + "/print", nil},
			{http.MethodPost, "/api/v2/finance/quotes", map[string]any{"client_name": "บริษัท สยามโพรเคียวเมนต์ จำกัด", "subtotal_satang": 120000}},
		} {
			res := doSameOriginReq(t, httpClient, ep.method, ts.URL, ep.path, ep.body, nurseCookie)
			body := readAllClose(t, res)
			if res.StatusCode != http.StatusForbidden {
				t.Fatalf("clinic_staff %s %s = %d, want 403 (%s)", ep.method, ep.path, res.StatusCode, body)
			}
		}
		for _, q := range []string{"QT-UNASSIGNED-8899", "QT-SALE-8899"} {
			nurseRag := readAllClose(t, doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/rag/search", map[string]any{
				"query": q, "limit": 10,
			}, nurseCookie))
			var nurseRagParsed ragSearchResult
			if err := json.Unmarshal(nurseRag, &nurseRagParsed); err != nil {
				t.Fatal(err)
			}
			for _, h := range nurseRagParsed.Hits {
				if h.SourceKind == "quote" || h.Module == "quotes" ||
					strings.Contains(h.Content, "QT-UNASSIGNED-8899") || strings.Contains(h.Content, "QT-SALE-8899") {
					t.Fatalf("clinic_staff rag/search(%q) leaked quote hit: %+v", q, h)
				}
			}
		}
		withAuthUserTx(byEmail["pq-nurse@hospital.invalid"], func(tx pgx.Tx) {
			var cnt int
			if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM public.quotes WHERE org_id = $1::uuid`, orgID).Scan(&cnt); err != nil || cnt != 0 {
				t.Fatalf("clinic_staff PG quotes count=%d err=%v, want 0", cnt, err)
			}
			if _, err := tx.Exec(ctx, `SAVEPOINT sp_nurse`); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(ctx, `INSERT INTO public.quotes (org_id, client_id, number) VALUES ($1::uuid, $2::uuid, 'QT-NURSE-DENIED')`, orgID, clientID); err == nil {
				t.Fatal("expected clinic_staff direct INSERT into public.quotes to fail")
			}
			if _, rbErr := tx.Exec(ctx, `ROLLBACK TO SAVEPOINT sp_nurse`); rbErr != nil {
				t.Fatal(rbErr)
			}
		})

		acctCookie := cookies["pq-accountant@hospital.invalid"]
		acctList := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/quotes", nil, acctCookie)
		acctListBody := readAllClose(t, acctList)
		if acctList.StatusCode != http.StatusOK ||
			!strings.Contains(string(acctListBody), "QT-UNASSIGNED-8899") ||
			strings.Contains(string(acctListBody), "QT-SALE-8899") {
			t.Fatalf("accountant GET /api/v2/finance/quotes unexpected: status=%d body=%s", acctList.StatusCode, acctListBody)
		}
		acctCreate := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/finance/quotes", map[string]any{
			"quote_no":        "QT-ACCT-8899",
			"client_name":     "บริษัท สยามโพรเคียวเมนต์ จำกัด",
			"subtotal_satang": 210000,
		}, acctCookie)
		acctCreateBody := readAllClose(t, acctCreate)
		if acctCreate.StatusCode != http.StatusCreated {
			t.Fatalf("accountant POST /api/v2/finance/quotes failed: status=%d body=%s", acctCreate.StatusCode, acctCreateBody)
		}
		var acctCreated struct {
			Item struct {
				ID      string `json:"id"`
				QuoteNo string `json:"quote_no"`
			} `json:"item"`
		}
		if err := json.Unmarshal(acctCreateBody, &acctCreated); err != nil || acctCreated.Item.ID == "" {
			t.Fatalf("accountant unmarshal created quote: %v (%s)", err, acctCreateBody)
		}
		acctOpen := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/quotes?id="+acctCreated.Item.ID, nil, acctCookie)
		acctOpenBody := readAllClose(t, acctOpen)
		if acctOpen.StatusCode != http.StatusOK || !strings.Contains(string(acctOpenBody), acctCreated.Item.ID) {
			t.Fatalf("accountant open own quote failed: status=%d body=%s", acctOpen.StatusCode, acctOpenBody)
		}
		acctRag := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/rag/search", map[string]any{
			"query": "QT-UNASSIGNED-8899", "limit": 8,
		}, acctCookie)
		acctRagBody := readAllClose(t, acctRag)
		if acctRag.StatusCode != http.StatusOK ||
			!strings.Contains(string(acctRagBody), `"source_kind":"quote"`) ||
			!strings.Contains(string(acctRagBody), "QT-UNASSIGNED-8899") ||
			strings.Contains(string(acctRagBody), "QT-SALE-8899") {
			t.Fatalf("accountant rag/search unexpected quote hits: status=%d body=%s", acctRag.StatusCode, acctRagBody)
		}
	})
}
