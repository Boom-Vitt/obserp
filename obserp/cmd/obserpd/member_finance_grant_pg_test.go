package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	"github.com/jackc/pgx/v5/pgxpool"
)

func stageMemberFinanceTestBundle(t *testing.T, base string) bundle.Layout {
	t.Helper()
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	pgBin := os.Getenv("OBSERP_PG_BIN")
	if pgBin == "" && bundleDir != "" {
		candidate := filepath.Join(bundleDir, "postgres", "bin")
		if info, err := os.Stat(filepath.Join(candidate, "postgres")); err == nil && !info.IsDir() {
			pgBin = candidate
		}
	}
	if pgBin == "" {
		const appPGBin = "/Applications/obserp.app/Contents/Resources/bundle/postgres/bin"
		if info, err := os.Stat(filepath.Join(appPGBin, "postgres")); err == nil && !info.IsDir() {
			pgBin = appPGBin
		}
	}
	if pgBin == "" {
		t.Skip("set OBSERP_PG_BIN or OBSERP_NATIVE_TEST_BUNDLE to run member finance grant PostgreSQL test")
	}

	// Always stage the checkout's own prelude and migrations so 20261231090300_member_role_no_finance.sql applies.
	repoRoot, _ := filepath.Abs(filepath.Join("..", "..", ".."))
	prelude := filepath.Join(repoRoot, "packaging", "postgres", "prelude-after-auth.sql")
	migSrc := filepath.Join(repoRoot, "db", "migrations")
	if _, err := os.Stat(prelude); err != nil {
		t.Skipf("missing repo postgres prelude %q: %v", prelude, err)
	}
	staged := filepath.Join(base, "bundle")
	migDst := filepath.Join(staged, "postgres", "migrations")
	if err := os.MkdirAll(migDst, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"bin", "lib", "share"} {
		src := filepath.Join(filepath.Dir(pgBin), sub)
		if _, err := os.Stat(src); err == nil {
			if err := os.Symlink(src, filepath.Join(staged, "postgres", sub)); err != nil {
				t.Fatal(err)
			}
		}
	}
	preludeBytes, err := os.ReadFile(prelude)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staged, "postgres", "prelude-after-auth.sql"), preludeBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(migSrc)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".sql") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(migSrc, ent.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(migDst, ent.Name()), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(staged, "obserpd"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	t.Setenv("OBSERP_PG_BIN", pgBin)
	t.Setenv("OBSERP_DATA", "")
	layout, err := bundle.Discover(staged)
	if err != nil || layout.Postgres == "" {
		t.Skipf("staged bundle %q lacks portable Postgres: %v", staged, err)
	}
	return layout
}

func TestMemberFinanceGrantAndStaffFlowsPostgres(t *testing.T) {
	env := testEnv()
	base, err := os.MkdirTemp("", "obserp-member-fin-pg-")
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
		forceToolCall string // one streamed reply calls this tool by name
	)
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "SuraponOCR/typhoon-ocr2-0.8b:latest", "qwen3.5:4b-q4_K_M")
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			sysText := req.text(0)
			if !req.Stream && req.ResponseFormat != nil {
				writeOpenAIReply(w, false, `{"vendor":"Pharmacy Supply Ltd.","date":"2026-12-05","documentNumber":"INV-OCR-7788","description":"Medical Supplies","taxId":"0105559999996","branch":"00001","currency":"THB","subtotal":"350.00","vat":"0.00","wht":null,"total":"350.00","lineItems":[{"description":"Medical Supplies","quantity":"1","unitPrice":"350.00","total":"350.00"}]}`)
				return
			}
			if !req.Stream && strings.Contains(sysText, "OCR transcriber") {
				writeOpenAIReply(w, false, "Pharmacy Supply Ltd.\nTax ID: 0105559999996\nReceipt No: INV-OCR-7788\nDate: 2026-12-05\nMedical Supplies 350.00 THB\nTotal: 350.00 THB")
				return
			}
			if !req.Stream {
				writeOpenAIReply(w, false, "คำตอบจากฐานความรู้ [1]")
				return
			}
			mu.Lock()
			lastChatSys = sysText
			lastChatMsgs = req.Messages
			lastChatTools = nil
			for _, tool := range req.Tools {
				lastChatTools = append(lastChatTools, tool.Function.Name)
			}
			call := forceToolCall
			forceToolCall = ""
			mu.Unlock()
			if call != "" {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c_force","type":"function","function":{"name":"`+call+`","arguments":"{}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
				return
			}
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

	// 1. Verify member has no finance:* grant while finance/admin/owner roles retain theirs.
	var memberFinCount int
	if err := adminPool.QueryRow(ctx, `SELECT count(*)::int FROM public.role_permissions WHERE role_key = 'member' AND permission_key LIKE 'finance:%'`).Scan(&memberFinCount); err != nil || memberFinCount != 0 {
		t.Fatalf("expected 0 finance:* grants on member, got count=%d err=%v", memberFinCount, err)
	}
	for _, roleKey := range []string{"owner", "admin", "accountant", "grp_cfo", "acct_manager", "ar_claims_acct", "ap_accountant", "tax_accountant", "treasury_asset", "internal_audit", "grp_exec", "site_exec"} {
		var hasFin bool
		if err := adminPool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM public.role_permissions WHERE role_key = $1 AND permission_key = 'finance:access')`, roleKey).Scan(&hasFin); err != nil || !hasFin {
			t.Fatalf("expected finance:access retained on %s (has=%v err=%v)", roleKey, hasFin, err)
		}
	}

	password := "SecFix-Pass-2026!"
	passHash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}

	orgID := uuid.NewString()
	ownerID := uuid.NewString()
	hrID := uuid.NewString()
	acctID := uuid.NewString()
	acctMgrID := uuid.NewString()
	nurseID := uuid.NewString()
	plainID := uuid.NewString()

	type pgUser struct {
		id, email, sid, baseRole, roleKey, site, dept string
	}
	users := []pgUser{
		{ownerID, "sec-owner@hospital.invalid", uuid.NewString(), "owner", "owner", "", ""},
		{hrID, "sec-hr@hospital.invalid", uuid.NewString(), "member", "hr_manager", "00000", "HR"},
		// Bound to HQ: a bound accountant reads only its branch (owner 2026-12-10); unbound it would read all.
		{acctID, "sec-acct@hospital.invalid", uuid.NewString(), "accountant", "accountant", "00000", "FIN"},
		{acctMgrID, "sec-acctmgr@hospital.invalid", uuid.NewString(), "member", "acct_manager", "00000", "FIN"},
		{nurseID, "sec-nurse@hospital.invalid", uuid.NewString(), "member", "clinic_staff", "00001", "IPD"},
		{plainID, "sec-plain@hospital.invalid", uuid.NewString(), "member", "member", "", ""},
	}

	exec(`DO $$ BEGIN IF to_regclass($q$private.authentication_policy$q$) IS NOT NULL THEN UPDATE private.authentication_policy SET totp_required = false WHERE singleton; END IF; END $$`)
	exec(`INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, 'Sec Member PG Hospital', 'sec-member-pg-' || $1)`, orgID)
	exec(`INSERT INTO public.org_branches (org_id, branch_code, name, address, active) VALUES
		($1::uuid, '00000', 'HQ', 'Bangkok', true),
		($1::uuid, '00001', 'Branch 1', 'Bangkok', true) ON CONFLICT DO NOTHING`, orgID)
	exec(`INSERT INTO public.org_sites (org_id, site_code, name) VALUES
		($1::uuid, '00000', 'HQ'),
		($1::uuid, '00001', 'Branch 1') ON CONFLICT DO NOTHING`, orgID)
	exec(`INSERT INTO public.hospital_department_catalog (org_id, department_code, name) VALUES
		($1::uuid, 'FIN', 'Finance'), ($1::uuid, 'IPD', 'IPD'), ($1::uuid, 'HR', 'HR') ON CONFLICT DO NOTHING`, orgID)

	for _, u := range users {
		exec(`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_app_meta_data, raw_user_meta_data)
			VALUES ($1::uuid, $2, $3, now(), '{"provider":"email","providers":["email"]}', '{"segment":"business"}'::jsonb)`, u.id, u.email, passHash)
		exec(`INSERT INTO auth.sessions (id, user_id, aal, not_after, created_at, updated_at)
			VALUES ($1::uuid, $2::uuid, 'aal2', now() + interval '1 hour', now(), now())`, u.sid, u.id)
		exec(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, $3::public.role_enum)`, orgID, u.id, u.baseRole)
		if u.roleKey != "" {
			exec(`INSERT INTO public.user_roles (org_id, user_id, role_key) VALUES ($1::uuid, $2::uuid, $3) ON CONFLICT DO NOTHING`, orgID, u.id, u.roleKey)
		}
	}
	for _, u := range users {
		if u.site != "" && u.dept != "" {
			claimsReq, _ := json.Marshal(map[string]any{"sub": hrID, "role": "authenticated", "aal": "aal2"})
			claimsApp, _ := json.Marshal(map[string]any{"sub": ownerID, "role": "authenticated", "aal": "aal2"})
			exec(fmt.Sprintf(`BEGIN;
				SELECT set_config('request.jwt.claims', '%s', true);
				INSERT INTO public.staff_role_bindings (org_id, user_id, role_key, site_codes, department_codes, requested_by)
				VALUES ('%s'::uuid, '%s'::uuid, '%s', ARRAY['%s'], ARRAY['%s'], '%s'::uuid) ON CONFLICT DO NOTHING;
				SELECT set_config('request.jwt.claims', '%s', true);
				UPDATE public.staff_role_bindings SET active = true, approved_by = '%s'::uuid
				WHERE org_id = '%s'::uuid AND user_id = '%s'::uuid AND role_key = '%s' AND NOT active;
			COMMIT;`, string(claimsReq), orgID, u.id, u.roleKey, u.site, u.dept, hrID, string(claimsApp), ownerID, orgID, u.id, u.roleKey))
		}
		if u.site != "" {
			claimsUser, _ := json.Marshal(map[string]any{"sub": u.id, "role": "authenticated", "aal": "aal2"})
			exec(fmt.Sprintf(`BEGIN;
				SELECT set_config('request.jwt.claims', '%s', true);
				SELECT public.select_operating_site('%s'::uuid, '%s');
			COMMIT;`, string(claimsUser), orgID, u.site))
		}
	}
	// Seed financial settings, client + issued invoice, quote, vendor + purchase order, KB articles, and workspace note.
	ownerClaims, _ := json.Marshal(map[string]any{"sub": ownerID, "session_id": users[0].sid, "role": "authenticated", "aal": "aal2"})
	exec(fmt.Sprintf(`BEGIN;
		SET LOCAL ROLE authenticated;
		SELECT set_config('request.jwt.claim.sub', '%s', true),
		       set_config('request.jwt.claim.role', 'authenticated', true),
		       set_config('request.jwt.claims', '%s', true);
		SELECT public.update_tax_business_profile('%s'::uuid, 'โรงพยาบาลสาธิต กรุ๊ป', 'กรุงเทพมหานคร', '0107559999999', 'registered'::text, 700, false, 'สำนักงานใหญ่');
		SELECT public.update_financial_settings('%s'::uuid, 'Sec Member PG Hospital', 85000000, 1250000);
	COMMIT;`, ownerID, string(ownerClaims), orgID, orgID))

	clientID := uuid.NewString()
	invID := uuid.NewString()
	quoteID := uuid.NewString()
	vendorID := uuid.NewString()
	poID := uuid.NewString()
	exec(`INSERT INTO public.clients (id, org_id, name) VALUES ($1::uuid, $2::uuid, 'บริษัท คู่สัญญาเอกชน จำกัด')`, clientID, orgID)
	exec(`INSERT INTO public.invoices (id, org_id, client_id, number, status, issue_date, due_date, discount_satang, prices_include_vat, wht_rate_bps, amount_satang, notes)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'DRAFT-FIN-7788', 'draft', '2026-12-01', '2026-12-31', 0, false, 0, 0, 'INV-FIN-7788 ค่าบริการตรวจสุขภาพบริษัทคู่สัญญา')`,
		invID, orgID, clientID)
	exec(`INSERT INTO public.invoice_items (org_id, invoice_id, description, quantity, unit_price_satang, amount_satang, tax_rate_bps)
		VALUES ($1::uuid, $2::uuid, 'ค่าตรวจวิเคราะห์ห้องปฏิบัติการ INV-FIN-7788', 1, 1500000, 1500000, 0)`,
		orgID, invID)
	exec(fmt.Sprintf(`BEGIN;
		SET LOCAL ROLE authenticated;
		SELECT set_config('request.jwt.claim.sub', '%s', true),
		       set_config('request.jwt.claim.role', 'authenticated', true),
		       set_config('request.jwt.claims', '%s', true);
		SELECT public.issue_invoice('%s'::uuid, '%s'::uuid, version, '%s'::uuid)
		FROM public.invoices WHERE id = '%s'::uuid AND org_id = '%s'::uuid;
	COMMIT;`, ownerID, string(ownerClaims), orgID, invID, uuid.NewString(), invID, orgID))
	var invNumber string
	if err := adminPool.QueryRow(ctx, `SELECT number FROM public.invoices WHERE id = $1::uuid AND org_id = $2::uuid`, invID, orgID).Scan(&invNumber); err != nil || invNumber == "" || invNumber == "DRAFT-FIN-7788" {
		t.Fatalf("expected issued invoice number, got %q err=%v", invNumber, err)
	}

	exec(`INSERT INTO public.quotes (id, org_id, client_id, number, status, notes)
		VALUES ($1::uuid, $2::uuid, $3::uuid, 'QT-SALE-7788', 'draft', 'QT-SALE-7788 ใบเสนอราคาตรวจสุขภาพประจำปี')`,
		quoteID, orgID, clientID)
	exec(`INSERT INTO public.quote_items (org_id, quote_id, description, quantity, unit_price_satang, amount_satang)
		VALUES ($1::uuid, $2::uuid, 'แพ็กเกจตรวจสุขภาพองค์กร QT-SALE-7788', 1, 250000, 250000)`, orgID, quoteID)
	exec(`UPDATE public.quotes SET status = 'sent' WHERE id = $1::uuid AND org_id = $2::uuid`, quoteID, orgID)

	exec(`INSERT INTO public.vendors (id, org_id, name, payment_terms_days) VALUES ($1::uuid, $2::uuid, 'บริษัท เวชภัณฑ์กลาง จำกัด', 30)`, vendorID, orgID)
	// HQ-numbered: the accountant is bound to 00000 and reads only its branch's orders (owner rule 2026-12-10).
	exec(`INSERT INTO public.purchase_orders (id, org_id, number, vendor_id, status, notes, created_by)
		VALUES ($1::uuid, $2::uuid, 'PO-00000-2026-7788', $3::uuid, 'draft', 'PO-00000-2026-7788 ใบสั่งซื้อเวชภัณฑ์คลังกลาง', $4::uuid)`,
		poID, orgID, vendorID, ownerID)
	exec(`INSERT INTO public.purchase_order_items (org_id, purchase_order_id, description, quantity, unit_cost_satang)
		VALUES ($1::uuid, $2::uuid, 'เวชภัณฑ์ประจำหอผู้ป่วย PO-00000-2026-7788', 10, 50000)`, orgID, poID)

	travelArtID, finArtID := uuid.NewString(), uuid.NewString()
	exec(`INSERT INTO public.kb_articles (id, org_id, title, category, tags, body, status, audience_roles) VALUES
		($1::uuid, $3::uuid, 'นโยบายการเบิกค่าเดินทางพนักงาน', 'สวัสดิการ', ARRAY['HDG-EXP-001'], 'พนักงานทุกคนสามารถเบิกค่าเดินทางตามใบเสร็จจริงได้ไม่เกิน 500 บาทต่อเที่ยว', 'published', '{}'),
		($2::uuid, $3::uuid, 'ระเบียบตรวจสอบใบแจ้งหนี้ลูกหนี้องค์กร INV-FIN-7788', 'การเงิน', ARRAY['HDG-FIN-7788'], 'ฝ่ายการเงินต้องตรวจสอบยอดค้างชำระใบแจ้งหนี้ลูกหนี้องค์กร INV-FIN-7788 ทุกสิ้นเดือน', 'published', ARRAY['accountant'])`,
		travelArtID, finArtID, orgID)

	noteID := uuid.NewString()
	exec(`INSERT INTO public.knowledge_notes (id, org_id, slug, title, body, visibility, author_id, updated_by)
		VALUES ($1::uuid, $2::uuid, 'staff-claim-guide', 'คู่มือส่งเอกสารเบิกจ่ายภายใน', 'พนักงานส่งเอกสารเบิกค่าใช้จ่ายผ่านเมนูเบิกค่าใช้จ่ายภายในวันที่ 25 ของทุกเดือน', 'workspace', $3::uuid, $3::uuid)`,
		noteID, orgID, ownerID)

	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{
		Env:             env,
		DataFactoryDir:  dfDir,
		CookieMasterKey: testDaemonKey(77),
	}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	// This test serves only a mocked OCR endpoint; keep the local image check separate from OCR.
	rt.photoReviewer = fixturePhotoReview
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
	for _, u := range users {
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

	byEmail := map[string]pgUser{}
	for _, u := range users {
		byEmail[u.email] = u
	}

	// Index general RAG chunks as owner (invoice, quote, PO, note) and verify index wrote chunks.
	idxRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/rag/index", map[string]any{"limit": 30}, cookies["sec-owner@hospital.invalid"])
	idxBody := readAllClose(t, idxRes)
	if idxRes.StatusCode != http.StatusOK || !strings.Contains(string(idxBody), `"ok":true`) {
		t.Fatalf("POST /api/v2/ai/rag/index: status=%d body=%s", idxRes.StatusCode, idxBody)
	}
	var invChunkCount int
	if err := adminPool.QueryRow(ctx, `SELECT count(*)::int FROM public.knowledge_chunks WHERE org_id = $1::uuid AND source_kind = 'invoice' AND source_id = $2::uuid`, orgID, invID).Scan(&invChunkCount); err != nil || invChunkCount == 0 {
		t.Fatalf("expected indexed invoice chunk, count=%d err=%v", invChunkCount, err)
	}

	// Verify /api/auth/session omits finance:access for plain and nurse, and keeps it for accountant and acct_manager.
	for email, wantFin := range map[string]bool{
		"sec-plain@hospital.invalid":   false,
		"sec-nurse@hospital.invalid":   false,
		"sec-acct@hospital.invalid":    true,
		"sec-acctmgr@hospital.invalid": true,
	} {
		sRes := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/auth/session", nil, cookies[email])
		sBody := readAllClose(t, sRes)
		var sess struct {
			Permissions []string `json:"permissions"`
		}
		if sRes.StatusCode != http.StatusOK || json.Unmarshal(sBody, &sess) != nil {
			t.Fatalf("%s GET /api/auth/session: %d %s", email, sRes.StatusCode, sBody)
		}
		if got := slices.Contains(sess.Permissions, "finance:access"); got != wantFin {
			t.Fatalf("%s session finance:access=%v, want %v (perms=%v)", email, got, wantFin, sess.Permissions)
		}
	}

	// 2. Finance HTTP APIs refuse plain/nurse with 403 and succeed for accountant/acct_manager.
	for _, email := range []string{"sec-plain@hospital.invalid", "sec-nurse@hospital.invalid"} {
		for _, path := range []string{"/api/v2/finance/overview", "/api/v2/finance/invoices"} {
			res := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, path, nil, cookies[email])
			body := readAllClose(t, res)
			if res.StatusCode != http.StatusForbidden {
				t.Fatalf("%s GET %s = %d, want 403 (%s)", email, path, res.StatusCode, body)
			}
		}
		convRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/erp/conversions",
			map[string]any{"source_type": "quote", "source_id": "", "target": "invoice"}, cookies[email])
		convBody := readAllClose(t, convRes)
		if convRes.StatusCode != http.StatusForbidden {
			t.Fatalf("%s quote->invoice conversion = %d, want 403 (%s)", email, convRes.StatusCode, convBody)
		}
	}
	// Neither holds an organisation-wide finance grant, so the organisation cash
	// balance stays hidden (owner 2026-12-10, migration 20261231098930).
	for _, email := range []string{"sec-acct@hospital.invalid", "sec-acctmgr@hospital.invalid"} {
		ovRes := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/overview", nil, cookies[email])
		ovBody := readAllClose(t, ovRes)
		if ovRes.StatusCode != http.StatusOK || !strings.Contains(string(ovBody), `"cash_balance_known":false`) || strings.Contains(string(ovBody), "850000") {
			t.Fatalf("%s GET /api/v2/finance/overview = %d (%s)", email, ovRes.StatusCode, ovBody)
		}
		invRes := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/invoices", nil, cookies[email])
		invBody := readAllClose(t, invRes)
		if invRes.StatusCode != http.StatusOK || !strings.Contains(string(invBody), invNumber) {
			t.Fatalf("%s GET /api/v2/finance/invoices = %d (%s)", email, invRes.StatusCode, invBody)
		}
	}

	// 3. Route A (kb/ask): member without finance gets zero finance records; accountant still gets finance KB article;
	// general travel policy KB article still answers for nurse.
	for _, email := range []string{"sec-plain@hospital.invalid", "sec-nurse@hospital.invalid"} {
		resp := kbAsk(t, ts, httpClient, cookies[email], "ระเบียบตรวจสอบใบแจ้งหนี้ลูกหนี้องค์กร INV-FIN-7788", "")
		if !resp.Refused || len(resp.Citations) != 0 || strings.Contains(resp.Answer, "INV-FIN-7788") {
			t.Fatalf("%s kb/ask leaked finance KB article: %+v", email, resp)
		}
	}
	acctKB := kbAsk(t, ts, httpClient, cookies["sec-acct@hospital.invalid"], "ระเบียบตรวจสอบใบแจ้งหนี้ลูกหนี้องค์กร INV-FIN-7788", "")
	if acctKB.Refused || !kbCites(acctKB, finArtID) {
		t.Fatalf("accountant kb/ask missing finance KB article: %+v", acctKB)
	}
	nurseKB := kbAsk(t, ts, httpClient, cookies["sec-nurse@hospital.invalid"], "นโยบายการเบิกค่าเดินทางพนักงาน เบิกได้เท่าไร", "")
	if nurseKB.Refused || !kbCites(nurseKB, travelArtID) {
		t.Fatalf("nurse kb/ask lost general travel policy article: %+v", nurseKB)
	}

	// 4. Route B (chat stream meta.rag_hits + model prompt context + offered tools):
	// plain & nurse get zero invoice/finance records (plain staff hold no CRM or products either);
	// accountant & acct_manager get INV-FIN-7788 in meta.rag_hits and model context plus finance tools.
	for _, email := range []string{"sec-plain@hospital.invalid", "sec-nurse@hospital.invalid"} {
		mu.Lock()
		lastChatSys, lastChatMsgs, lastChatTools = "", nil, nil
		mu.Unlock()
		res := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"model": "qwen3.5:4b-q4_K_M", "scope": "erp", "use_rag": true, "use_tools": true,
			"message": "ตรวจสอบใบแจ้งหนี้ INV-FIN-7788 ค่าบริการตรวจสุขภาพบริษัทคู่สัญญา",
		}, cookies[email])
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s POST /api/v2/ai/chat = %d: %s", email, res.StatusCode, readAllClose(t, res))
		}
		var metaLine string
		var meta struct {
			ERPSummary map[string]any `json:"erp_summary"`
			RAGHits    []ragHit       `json:"rag_hits"`
			Tools      []string       `json:"tools"`
		}
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			line := sc.Text()
			var ev map[string]any
			if json.Unmarshal([]byte(line), &ev) == nil && ev["type"] == "meta" {
				metaLine = line
				_ = json.Unmarshal([]byte(line), &meta)
			}
		}
		_ = res.Body.Close()
		if metaLine == "" {
			t.Fatalf("%s chat stream missing meta event", email)
		}
		for _, h := range meta.RAGHits {
			if h.SourceKind == "invoice" || h.Module == "finance" {
				t.Fatalf("%s meta.rag_hits leaked finance hit: %+v", email, h)
			}
		}
		if strings.Contains(metaLine, "INV-FIN-7788") {
			t.Fatalf("%s meta event contains invoice content: %s", email, metaLine)
		}
		if _, hasFin := meta.ERPSummary["finance"]; hasFin {
			t.Fatalf("%s meta.erp_summary leaked finance snapshot: %v", email, meta.ERPSummary)
		}
		if _, hasInvs := meta.ERPSummary["invoices"]; hasInvs {
			t.Fatalf("%s meta.erp_summary leaked invoices: %v", email, meta.ERPSummary)
		}
		// Nurse is branch-selected (siteKnowledge=true) so erpContext is nil; plain staff hold no CRM (item 184 staff table).
		if email == "sec-plain@hospital.invalid" {
			if _, hasClients := meta.ERPSummary["clients"]; hasClients {
				t.Fatalf("%s meta.erp_summary leaked clients to plain staff: %v", email, meta.ERPSummary)
			}
		}
		if slices.Contains(meta.Tools, "get_finance_overview") || slices.Contains(meta.Tools, "list_invoices") {
			t.Fatalf("%s meta.tools offered finance tools: %v", email, meta.Tools)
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
		toolsCopy := slices.Clone(lastChatTools)
		mu.Unlock()
		if len(nonUserMsgs) == 0 || strings.Contains(string(nonUserRaw), "INV-FIN-7788") || strings.Contains(string(nonUserRaw), invNumber) || strings.Contains(string(nonUserRaw), "850,000") || strings.Contains(string(nonUserRaw), `"cash_baht"`) {
			t.Fatalf("%s model context leaked finance/invoice data: %s", email, nonUserRaw)
		}
		if !strings.Contains(sysCopy, "no permission for company finance or invoices") {
			t.Fatalf("%s system prompt missing finance refusal rule: %s", email, sysCopy)
		}
		if slices.Contains(toolsCopy, "get_finance_overview") || slices.Contains(toolsCopy, "list_invoices") {
			t.Fatalf("%s model tool definitions included finance tools: %v", email, toolsCopy)
		}
	}

	for _, email := range []string{"sec-acct@hospital.invalid", "sec-acctmgr@hospital.invalid"} {
		mu.Lock()
		lastChatSys, lastChatMsgs = "", nil
		mu.Unlock()
		res := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"model": "qwen3.5:4b-q4_K_M", "scope": "erp", "use_rag": true, "use_tools": true,
			"message": "ตรวจสอบใบแจ้งหนี้ INV-FIN-7788 ค่าบริการตรวจสุขภาพบริษัทคู่สัญญา",
		}, cookies[email])
		var meta struct {
			ERPSummary map[string]any `json:"erp_summary"`
			RAGHits    []ragHit       `json:"rag_hits"`
			Tools      []string       `json:"tools"`
		}
		sc := bufio.NewScanner(res.Body)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil && ev["type"] == "meta" {
				_ = json.Unmarshal(sc.Bytes(), &meta)
			}
		}
		_ = res.Body.Close()
		if !slices.ContainsFunc(meta.RAGHits, func(h ragHit) bool {
			return h.SourceKind == "invoice" && strings.Contains(h.Content, "INV-FIN-7788")
		}) {
			t.Fatalf("%s finance asker meta.rag_hits missing INV-FIN-7788 invoice hit: %+v", email, meta.RAGHits)
		}
		if !slices.Contains(meta.Tools, "get_finance_overview") {
			t.Fatalf("%s finance asker missing get_finance_overview tool: %v", email, meta.Tools)
		}
		// Both askers have a branch selected, so siteKnowledgeToolNames leaves list_invoices out of chat;
		// the tool itself is still checked directly below.
		mu.Lock()
		sysCopy := lastChatSys
		mu.Unlock()
		if !strings.Contains(sysCopy, "INV-FIN-7788") {
			t.Fatalf("%s finance asker system context missing INV-FIN-7788: %s", email, sysCopy)
		}
	}

	// 5. Route C (agent tools): search_knowledge_rag, get_finance_overview, list_invoices, get_erp_suite_overview.
	var tracker agent.TaintTracker
	for _, email := range []string{"sec-plain@hospital.invalid", "sec-nurse@hospital.invalid"} {
		aCtx, aReq, aActor := resolveUser(byEmail[email])
		out, _, _, ok := rt.executeAgentTool(aCtx, aReq, aActor, &tracker, nil, time.Now(), "search_knowledge_rag", `{"query":"INV-FIN-7788 ค่าบริการตรวจสุขภาพ"}`)
		if !ok {
			t.Fatalf("%s search_knowledge_rag failed: %s", email, out)
		}
		var parsed ragSearchResult
		if err := json.Unmarshal([]byte(out), &parsed); err != nil {
			t.Fatal(err)
		}
		hitsAndCites, _ := json.Marshal(struct {
			Hits      []ragHit      `json:"hits"`
			Citations []ragCitation `json:"citations"`
		}{parsed.Hits, parsed.Citations})
		if slices.ContainsFunc(parsed.Hits, func(h ragHit) bool { return h.SourceKind == "invoice" || h.Module == "finance" }) ||
			strings.Contains(string(hitsAndCites), "INV-FIN-7788") || strings.Contains(string(hitsAndCites), invNumber) {
			t.Fatalf("%s search_knowledge_rag leaked invoice hit: %s", email, out)
		}
		for _, toolName := range []string{"get_finance_overview", "list_invoices"} {
			tOut, reason, _, tOK := rt.executeAgentTool(aCtx, aReq, aActor, &tracker, nil, time.Now(), toolName, `{}`)
			if tOK || reason != "role_unauthorized" {
				t.Fatalf("%s %s unexpectedly allowed: ok=%v reason=%q out=%s", email, toolName, tOK, reason, tOut)
			}
		}
		suiteOut, _, _, suiteOK := rt.executeAgentTool(aCtx, aReq, aActor, &tracker, nil, time.Now(), "get_erp_suite_overview", `{"domain":"all"}`)
		if !suiteOK || strings.Contains(suiteOut, `"accounting"`) || strings.Contains(suiteOut, "INV-FIN-7788") {
			t.Fatalf("%s get_erp_suite_overview should omit accounting: ok=%v out=%s", email, suiteOK, suiteOut)
		}
	}

	for _, email := range []string{"sec-acct@hospital.invalid", "sec-acctmgr@hospital.invalid"} {
		aCtx, aReq, aActor := resolveUser(byEmail[email])
		ragOut, _, _, ok := rt.executeAgentTool(aCtx, aReq, aActor, &tracker, nil, time.Now(), "search_knowledge_rag", `{"query":"INV-FIN-7788 ค่าบริการตรวจสุขภาพ"}`)
		if !ok || !strings.Contains(ragOut, `"source_kind":"invoice"`) || !strings.Contains(ragOut, "INV-FIN-7788") {
			t.Fatalf("%s finance search_knowledge_rag missing invoice hit: ok=%v out=%s", email, ok, ragOut)
		}
		finOut, _, _, okFin := rt.executeAgentTool(aCtx, aReq, aActor, &tracker, nil, time.Now(), "get_finance_overview", `{}`)
		if !okFin || strings.Contains(finOut, "850,000") {
			t.Fatalf("%s get_finance_overview failed: ok=%v out=%s", email, okFin, finOut)
		}
		invToolOut, _, _, okInv := rt.executeAgentTool(aCtx, aReq, aActor, &tracker, nil, time.Now(), "list_invoices", `{}`)
		if !okInv || !strings.Contains(invToolOut, invNumber) {
			t.Fatalf("%s list_invoices failed: ok=%v out=%s", email, okInv, invToolOut)
		}
	}

	// 6. Accountant retains quotes & purchases grants while plain member gets zero invoice/quote/PO hits.
	acctCtx, acctReq, acctActor := resolveUser(byEmail["sec-acct@hospital.invalid"])
	acctPQOut, _, _, acctPQOK := rt.executeAgentTool(acctCtx, acctReq, acctActor, &tracker, nil, time.Now(), "search_knowledge_rag", `{"query":"QT-SALE-7788 PO-00000-2026-7788","limit":10}`)
	if !acctPQOK || !strings.Contains(acctPQOut, `"source_kind":"quote"`) || !strings.Contains(acctPQOut, `"source_kind":"purchase_order"`) {
		t.Fatalf("accountant search_knowledge_rag quote/PO check: ok=%v out=%s", acctPQOK, acctPQOut)
	}
	plainCtx, plainReq, plainActor := resolveUser(byEmail["sec-plain@hospital.invalid"])
	pqOut, _, _, pqOK := rt.executeAgentTool(plainCtx, plainReq, plainActor, &tracker, nil, time.Now(), "search_knowledge_rag", `{"query":"QT-SALE-7788 PO-00000-2026-7788","limit":10}`)
	if !pqOK || strings.Contains(pqOut, `"source_kind":"quote"`) || strings.Contains(pqOut, `"source_kind":"purchase_order"`) || strings.Contains(pqOut, `"source_kind":"invoice"`) {
		t.Fatalf("plain search_knowledge_rag quote/PO/invoice leak check: ok=%v out=%s", pqOK, pqOut)
	}

	// 7. Kept staff flows (own-records rules & non-finance modules, tested as nurse/plain on PostgreSQL):
	// (a) Own receipt OCR scan + OCR history (nurse sees hers; plain does not).
	ocrRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/ocr/scan", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32),
		"filename":     "nurse-receipt.png",
		"mode":         "accounting",
		"model":        "SuraponOCR/typhoon-ocr2-0.8b:latest",
	}, cookies["sec-nurse@hospital.invalid"])
	ocrBody := readAllClose(t, ocrRes)
	if ocrRes.StatusCode != http.StatusOK || !strings.Contains(string(ocrBody), "INV-OCR-7788") {
		t.Fatalf("nurse OCR scan failed: status=%d body=%s", ocrRes.StatusCode, ocrBody)
	}
	var nurseScan struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(ocrBody, &nurseScan); err != nil || nurseScan.ID == "" {
		t.Fatalf("nurse OCR scan has no id: %v %s", err, ocrBody)
	}
	nurseHist := readAllClose(t, doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/ai/ocr/history", nil, cookies["sec-nurse@hospital.invalid"]))
	if !strings.Contains(string(nurseHist), "INV-OCR-7788") {
		t.Fatalf("nurse OCR history missing her own scan: %s", nurseHist)
	}
	plainHist := readAllClose(t, doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/ai/ocr/history", nil, cookies["sec-plain@hospital.invalid"]))
	if strings.Contains(string(plainHist), "INV-OCR-7788") {
		t.Fatalf("plain saw nurse's private OCR history: %s", plainHist)
	}

	// (b) Own expense claim via HTTP (/api/v2/finance/expenses) + agent list_expenses + spoken AI claim approval.
	// A reviewed receipt naming no stored scan of hers is refused before the real one is saved.
	unknownRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/finance/expenses", map[string]any{
		"claim_no": "EXP-NURSE-00", "category": "ค่าเวชภัณฑ์ฉุกเฉิน",
		"reviewed_receipt": map[string]any{"scan_id": uuid.NewString(), "spent_on": "2026-12-05", "total_satang": 35000},
	}, cookies["sec-nurse@hospital.invalid"])
	if unknownBody := readAllClose(t, unknownRes); unknownRes.StatusCode != http.StatusNotFound {
		t.Fatalf("nurse expense from an unknown scan: status=%d body=%s (want 404)", unknownRes.StatusCode, unknownBody)
	}
	expCreateRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/finance/expenses", map[string]any{
		"claim_no": "EXP-NURSE-01",
		"category": "ค่าเวชภัณฑ์ฉุกเฉิน",
		"reviewed_receipt": map[string]any{
			"scan_id":      nurseScan.ID, // a reviewed receipt must name a scan she stored
			"spent_on":     "2026-12-05",
			"total_satang": 35000,
		},
	}, cookies["sec-nurse@hospital.invalid"])
	expCreateBody := readAllClose(t, expCreateRes)
	if (expCreateRes.StatusCode != http.StatusOK && expCreateRes.StatusCode != http.StatusCreated) || !strings.Contains(string(expCreateBody), "350.00") {
		t.Fatalf("nurse POST /api/v2/finance/expenses failed: status=%d body=%s", expCreateRes.StatusCode, expCreateBody)
	}
	nurseCtx, nurseReq, nurseActor := resolveUser(byEmail["sec-nurse@hospital.invalid"])
	nurseExpTool, _, _, okExpTool := rt.executeAgentTool(nurseCtx, nurseReq, nurseActor, &tracker, nil, time.Now(), "list_expenses", `{"status":"all"}`)
	if !okExpTool || !strings.Contains(nurseExpTool, "EXP-") || !strings.Contains(nurseExpTool, "350.00") {
		t.Fatalf("nurse list_expenses failed: ok=%v out=%s", okExpTool, nurseExpTool)
	}
	plainExpList := readAllClose(t, doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/expenses", nil, cookies["sec-plain@hospital.invalid"]))
	if strings.Contains(string(plainExpList), "ค่าเวชภัณฑ์ฉุกเฉิน") {
		t.Fatalf("plain read nurse's own expense claim: %s", plainExpList)
	}

	// Spoken AI expense claim (#953): staged and confirmed by nurse alone; plain gets 403 confirming nurse's proposal.
	proposal, code, _ := rt.stageERPActionProposal(nurseActor, &tracker, false, false, "create_expense_claim",
		map[string]any{"date": "2026-12-05", "amount_satang": float64(42000), "category": "ค่าเดินทางส่งต่อผู้ป่วย"}, "ขอเบิกค่าเดินทาง", time.Now())
	if code != "" {
		t.Fatalf("stage nurse expense proposal failed: %s", code)
	}
	denyRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/approvals/decide",
		map[string]any{"id": proposal.ID, "decision": "approve"}, cookies["sec-plain@hospital.invalid"])
	_ = denyRes.Body.Close()
	if denyRes.StatusCode != http.StatusForbidden {
		t.Fatalf("plain confirming nurse proposal = %d, want 403", denyRes.StatusCode)
	}
	okDecideRes := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/approvals/decide",
		map[string]any{"id": proposal.ID, "decision": "approve"}, cookies["sec-nurse@hospital.invalid"])
	okDecideBody := readAllClose(t, okDecideRes)
	if okDecideRes.StatusCode != http.StatusOK || !strings.Contains(string(okDecideBody), `"status":"APPROVED"`) || !strings.Contains(string(okDecideBody), `"executed_record_ref":"EXP-`) {
		t.Fatalf("nurse confirming own expense proposal failed: status=%d body=%s", okDecideRes.StatusCode, okDecideBody)
	}

	// (c) Shared workspace note; /reports belongs to the job roles that own it, not staff (item 184 staff table).
	notesRes := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/workspace/notes", nil, cookies["sec-nurse@hospital.invalid"])
	notesBody := readAllClose(t, notesRes)
	if notesRes.StatusCode != http.StatusOK || !strings.Contains(string(notesBody), "คู่มือส่งเอกสารเบิกจ่ายภายใน") {
		t.Fatalf("nurse GET /api/v2/workspace/notes failed: status=%d body=%s", notesRes.StatusCode, notesBody)
	}
	repRes := doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, "/api/v2/finance/reports", nil, cookies["sec-nurse@hospital.invalid"])
	repBody := readAllClose(t, repRes)
	if repRes.StatusCode != http.StatusForbidden || strings.Contains(string(repBody), "cash_baht") || strings.Contains(string(repBody), "850000") {
		t.Fatalf("nurse GET /api/v2/finance/reports want 403 without a snapshot: status=%d body=%s", repRes.StatusCode, repBody)
	}

	// (d) Site-knowledge tools (#site-knowledge-role-tools): a branch-bound asker is offered the list tools whose rows
	// carry the list routes' branch filter; rows equal the asker's own route and never show the other branch.
	exec(`INSERT INTO public.invoices (org_id, client_id, number, status, issue_date, due_date, discount_satang, prices_include_vat, wht_rate_bps, amount_satang, branch_code)
		VALUES ($1::uuid, $2::uuid, 'DRAFT-BR0-7788', 'draft', '2026-12-01', '2026-12-31', 0, false, 0, 0, '00000'),
		       ($1::uuid, $2::uuid, 'DRAFT-BR1-7788', 'draft', '2026-12-01', '2026-12-31', 0, false, 0, 0, '00001')`, orgID, clientID)
	exec(`INSERT INTO public.products (org_id, name, home_branch) VALUES ($1::uuid, 'BR0-PROD-7788', '00000'), ($1::uuid, 'BR1-PROD-7788', '00001')`, orgID)
	// The 00001 claim is the nurse's: the acctmgr's page and tool must both leave it out.
	exec(`INSERT INTO public.expense_claims (org_id, number, employee, title) VALUES
		($1::uuid, 'EXP-00000-2026-9001', $2::uuid, 'BR0-EXP-7788'), ($1::uuid, 'EXP-00001-2026-9001', $3::uuid, 'BR1-EXP-7788')`, orgID, acctMgrID, nurseID)
	chatTools := func(email string, useRAG bool) []string {
		res := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"model": "qwen3.5:4b-q4_K_M", "scope": "erp", "use_rag": useRAG, "use_tools": true, "message": "สรุปรายการของสาขา",
		}, cookies[email])
		var meta struct {
			Tools []string `json:"tools"`
		}
		sc := bufio.NewScanner(res.Body)
		sc.Buffer(make([]byte, 0, 1<<20), 1<<24)
		for sc.Scan() {
			var ev map[string]any
			if json.Unmarshal(sc.Bytes(), &ev) == nil && ev["type"] == "meta" {
				_ = json.Unmarshal(sc.Bytes(), &meta)
			}
		}
		_ = res.Body.Close()
		return meta.Tools
	}
	type siteCase struct {
		email, tool, route, mine, other string
		branchPage                      bool // the asker's page is branch-limited (products: every member holds products:access org-wide)
	}
	for _, c := range []siteCase{
		{"sec-acctmgr@hospital.invalid", "list_invoices", "/api/v2/finance/invoices", "DRAFT-BR0-7788", "DRAFT-BR1-7788", true},
		{"sec-acctmgr@hospital.invalid", "list_expenses", "/api/v2/finance/expenses", "BR0-EXP-7788", "BR1-EXP-7788", true},
		{"sec-nurse@hospital.invalid", "list_inventory_products", "/api/v2/ops/products", "BR1-PROD-7788", "BR0-PROD-7788", false},
	} {
		if tools := chatTools(c.email, true); !slices.Contains(tools, c.tool) {
			t.Fatalf("%s site-knowledge meta.tools lacks %s: %v", c.email, c.tool, tools)
		}
		route := string(readAllClose(t, doSameOriginReq(t, httpClient, http.MethodGet, ts.URL, c.route, nil, cookies[c.email])))
		cCtx, cReq, cActor := resolveUser(byEmail[c.email])
		out, _, _, ok := rt.executeAgentTool(cCtx, cReq, cActor, &tracker, nil, time.Now(), c.tool, `{"status":"all"}`)
		if !ok || !strings.Contains(route, c.mine) || !strings.Contains(out, c.mine) {
			t.Fatalf("%s %s missing own-branch row %q: ok=%v tool=%s route=%s", c.email, c.tool, c.mine, ok, out, route)
		}
		// #1006 narrows tools to the selected site while the page sends no site_code, so the tool may show fewer rows than the page (reported to its reviewer); it must never show more.
		if strings.Contains(route, c.other) && !strings.Contains(out, c.other) {
			t.Logf("%s %s shows fewer rows than its page: %q missing", c.email, c.tool, c.other)
		}
		if (!strings.Contains(route, c.other) && strings.Contains(out, c.other)) || (c.branchPage && strings.Contains(out, c.other)) {
			t.Fatalf("%s %s leaked other-branch row %q: tool=%s route=%s", c.email, c.tool, c.other, out, route)
		}
	}
	// Roles without the right still are not offered finance tools; the nurse is not offered org-wide tools either.
	nurseTools := chatTools("sec-nurse@hospital.invalid", true)
	for _, banned := range []string{"get_finance_overview", "list_invoices", "observe_sales_team", "list_team_activity", "get_erp_suite_overview"} {
		if slices.Contains(nurseTools, banned) {
			t.Fatalf("nurse site-knowledge meta.tools offered %s: %v", banned, nurseTools)
		}
	}
	// The no-site asker keeps the full role list; a site-bound asker gets only the allowlist whatever use_rag says.
	if tools := chatTools("sec-plain@hospital.invalid", true); !slices.ContainsFunc(tools, func(n string) bool { return !siteKnowledgeTools[n] }) {
		t.Fatalf("no-site asker lost its full tool list: %v", tools)
	}
	for _, email := range []string{"sec-acctmgr@hospital.invalid", "sec-nurse@hospital.invalid"} {
		tools := chatTools(email, false)
		if len(tools) == 0 || slices.ContainsFunc(tools, func(n string) bool { return !siteKnowledgeTools[n] }) {
			t.Fatalf("%s use_rag=false is not held to the site allowlist: %v", email, tools)
		}
	}
	// A granted tool the site mode did not offer is refused when the model calls it by name.
	aCtx, aReq, aActor := resolveUser(byEmail["sec-acctmgr@hospital.invalid"])
	granted := ""
	for _, n := range []string{"observe_sales_team", "list_team_activity", "get_erp_suite_overview", "observe_crm_inbox"} {
		if _, _, _, ok := rt.executeAgentTool(aCtx, aReq, aActor, &tracker, nil, time.Now(), n, `{}`); ok && !siteKnowledgeTools[n] {
			granted = n
			break
		}
	}
	if granted == "" {
		t.Fatal("acctmgr holds no granted tool outside the site allowlist to call by name")
	}
	mu.Lock()
	forceToolCall = granted
	mu.Unlock()
	res := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"model": "qwen3.5:4b-q4_K_M", "scope": "erp", "use_rag": true, "use_tools": true, "message": "สรุปรายการของสาขา",
	}, cookies["sec-acctmgr@hospital.invalid"])
	stream := string(readAllClose(t, res))
	if strings.Contains(stream, `"tool_call"`) && strings.Contains(stream, granted) {
		t.Fatalf("site mode ran %s, which it did not offer: %s", granted, stream)
	}
	// Owner rule 2026-12-07: stock and lot expiry belong to the job roles that own stock, so the nurse (member +
	// clinic_staff, no inventory:access) gets no lots from any warehouse, branch-bound or not.
	exec(`INSERT INTO public.warehouses (org_id, code, name, home_branch) VALUES ($1::uuid, 'WH-BR0-7788', 'BR0 store', '00000')`, orgID)
	exec(`INSERT INTO public.stock_lots (org_id, product_id, warehouse_id, lot_number, expiry_date, quantity)
		SELECT $1::uuid, p.id, w.id, 'LOT-' || w.code || '-7788', current_date + 30, 5
		FROM public.products p JOIN public.warehouses w ON w.org_id = p.org_id AND w.code IN ('MAIN', 'WH-BR0-7788')
		WHERE p.org_id = $1::uuid AND p.name = 'BR1-PROD-7788'`, orgID)
	nCtx, nReq, nActor := resolveUser(byEmail["sec-nurse@hospital.invalid"])
	out, _, _, ok := rt.executeAgentTool(nCtx, nReq, nActor, &tracker, nil, time.Now(), "list_inventory_products", `{}`)
	if !ok || strings.Contains(out, "LOT-") || !strings.Contains(out, `"near_expiry_lots":[]`) {
		t.Fatalf("nurse without inventory:access got near-expiry lots: ok=%v tool=%s", ok, out)
	}
}
