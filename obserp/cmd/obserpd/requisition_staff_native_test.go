package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func stageRequisitionPGBundle(t *testing.T) (bundle.Layout, string, string) {
	t.Helper()
	pgBin := strings.TrimSpace(os.Getenv("OBSERP_PG_BIN"))
	if pgBin == "" {
		t.Skip("set OBSERP_PG_BIN to run TestPlainStaffRequisitionNative")
	}
	if _, err := os.Stat(filepath.Join(pgBin, "postgres")); err != nil {
		t.Fatalf("OBSERP_PG_BIN=%q lacks postgres binary: %v", pgBin, err)
	}
	pgRoot := filepath.Dir(pgBin)
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}

	base, err := os.MkdirTemp("", "req-staff-")
	if err != nil {
		t.Fatal(err)
	}
	stage := filepath.Join(base, "bundle")
	stagePG := filepath.Join(stage, "postgres")
	stageMig := filepath.Join(stagePG, "migrations")
	if err := os.MkdirAll(stageMig, 0o700); err != nil {
		_ = os.RemoveAll(base)
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })

	if err := os.WriteFile(filepath.Join(stage, "obserpd"), []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"bin", "lib", "share", "include"} {
		src := filepath.Join(pgRoot, sub)
		if _, statErr := os.Stat(src); statErr == nil {
			if err := os.Symlink(src, filepath.Join(stagePG, sub)); err != nil {
				t.Fatal(err)
			}
		}
	}
	copyRegular := func(src, dst string) {
		t.Helper()
		raw, rErr := os.ReadFile(src)
		if rErr != nil {
			t.Fatal(rErr)
		}
		if wErr := os.WriteFile(dst, raw, 0o600); wErr != nil {
			t.Fatal(wErr)
		}
	}
	copyRegular(filepath.Join(repoRoot, "packaging", "postgres", "prelude-after-auth.sql"), filepath.Join(stagePG, "prelude-after-auth.sql"))
	migSrc := filepath.Join(repoRoot, "db", "migrations")
	entries, err := os.ReadDir(migSrc)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		copyRegular(filepath.Join(migSrc, entry.Name()), filepath.Join(stageMig, entry.Name()))
	}

	layout, err := bundle.Discover(stage)
	if err != nil || layout.Postgres == "" {
		t.Fatalf("Discover staged bundle failed: layout=%+v err=%v", layout, err)
	}
	return layout, pgRoot, repoRoot
}

func TestPlainStaffRequisitionNative(t *testing.T) {
	t.Parallel()
	env := testEnv()
	layout, pgRoot, repoRoot := stageRequisitionPGBundle(t)

	tdb := useTestDatabase(t)

	env.PublicOrigin = ""
	env.MFAOptional = "1"

	pgData := tdb.dataDir

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	adminURL := tdb.adminURL
	db, err := pgxpool.New(ctx, adminURL)
	if err != nil {
		t.Fatalf("pgxpool.New: %v", err)
	}
	defer db.Close()

	var migApplied bool
	if err := db.QueryRow(ctx, "select exists(select from public.erp_schema_migrations where filename='20261231098920_requisition_unbound_placement.sql')").Scan(&migApplied); err != nil || !migApplied {
		t.Fatalf("expected 20261231098920_requisition_unbound_placement.sql installed; got %v err=%v", migApplied, err)
	}

	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	signedSeed := func(actorID, q string, args ...any) {
		t.Helper()
		tx, txErr := db.Begin(ctx)
		if txErr != nil {
			t.Fatal(txErr)
		}
		defer tx.Rollback(ctx)
		if _, err := tx.Exec(ctx, "select set_config('request.jwt.claim.sub',$1,true)", actorID); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	org := uuid.NewString()
	owner := uuid.NewString()
	checker := uuid.NewString()
	staffA := uuid.NewString()
	staffB := uuid.NewString()
	unplacedBoth := uuid.NewString()
	unplacedNoSite := uuid.NewString()
	unplacedNoDept := uuid.NewString()
	hkManager := uuid.NewString()
	customReqOnly := uuid.NewString()
	deptHK := uuid.NewString()
	empB := uuid.NewString()

	execSQL("update private.authentication_policy set totp_required=false where singleton")
	execSQL("insert into public.organizations(id,name,slug) values($1,'Staff Requisition Org','staff-req-org')", org)
	execSQL("insert into public.org_branches(org_id,branch_code,name) values($1,'00002','Laundry Branch'),($1,'00003','Housekeeping Branch')", org)
	execSQL("insert into public.org_sites(org_id,site_code,name) values($1,'00002','Laundry Site'),($1,'00003','Housekeeping Site')", org)
	execSQL("insert into public.org_departments(id,org_id,name,name_th) values($1,$2,'Housekeeping En','งานทำความสะอาด')", deptHK, org)
	execSQL("insert into public.hospital_department_catalog(org_id,department_code,name) values($1,'HK','งานทำความสะอาด'),($1,'LDY','ซักรีด')", org)
	year := time.Now().In(time.FixedZone("ICT", 7*3600)).Year()
	execSQL("insert into public.department_budgets(org_id,site_code,department_code,fiscal_year,budget_satang) values($1,'00003','HK',$2,1000000),($1,'00002','LDY',$2,1000000)", org, year)
	execSQL("insert into public.products(org_id,sku,name,unit,type,is_stockable,active,cost_satang) values($1,'SKU-LINEN','Bleach Linen','bottle','goods',true,true,4750)", org)

	type acct struct {
		id, email, sessID, role string
	}
	accounts := []acct{
		{owner, "owner@staffreq.test", uuid.NewString(), "owner"},
		{checker, "checker@staffreq.test", uuid.NewString(), "owner"},
		{staffA, "staffa@staffreq.test", uuid.NewString(), "member"},
		{staffB, "staffb@staffreq.test", uuid.NewString(), "member"},
		{unplacedBoth, "unplacedboth@staffreq.test", uuid.NewString(), "member"},
		{unplacedNoSite, "unplacednosite@staffreq.test", uuid.NewString(), "member"},
		{unplacedNoDept, "unplacednodept@staffreq.test", uuid.NewString(), "member"},
		{hkManager, "hkmanager@staffreq.test", uuid.NewString(), "member"},
		{customReqOnly, "customreqonly@staffreq.test", uuid.NewString(), "member"},
	}
	sessByUser := map[string]acct{}
	for _, a := range accounts {
		execSQL("insert into auth.users(id,email,email_confirmed_at) values($1,$2,now())", a.id, a.email)
		execSQL("insert into public.memberships(org_id,user_id,role) values($1,$2,$3)", org, a.id, a.role)
		execSQL("insert into auth.sessions(id,user_id,aal,not_after) values($1,$2,'aal1',now()+interval '1 hour')", a.sessID, a.id)
		sessByUser[a.id] = a
	}

	for _, pair := range [][2]string{{owner, checker}, {checker, owner}} {
		signedSeed(pair[0], "insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes,approval_limit_satang) values($1,$2,'owner','{00002,00003}','{HK,LDY}',5000000)", org, pair[0])
		signedSeed(pair[1], "update public.staff_role_bindings set active=true,approved_by=$3 where org_id=$1 and user_id=$2", org, pair[0], pair[1])
	}

	// staffA: unbound member resolved via hr_ssf_employees.home_branch='00003' and org_positions -> 'งานทำความสะอาด' ('HK')
	execSQL("insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,ssf_number,hire_date,home_branch) values($1,$2,$3,'EMP-A','Staff A','1000000000001','2024-01-01','00003')", uuid.NewString(), org, staffA)
	execSQL("insert into public.org_positions(id,org_id,department_id,title,user_id) values($1,$2,$3,'Cleaner',$4)", uuid.NewString(), org, deptHK, staffA)

	// staffB: unbound member resolved via hr_ssf_employees.home_branch='00002' and hr_employee_records.department='LDY'
	execSQL("insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,ssf_number,hire_date,home_branch) values($1,$2,$3,'EMP-B','Staff B','1000000000002','2024-01-01','00002')", empB, org, staffB)
	execSQL("insert into public.hr_employee_records(org_id,employee_id,position,department) values($1,$2,'Attendant','LDY')", org, empB)

	// unplacedNoSite: department only via org_positions; unplacedNoDept: branch only via hr_ssf_employees
	execSQL("insert into public.org_positions(id,org_id,department_id,title,user_id) values($1,$2,$3,'Temp Cleaner',$4)", uuid.NewString(), org, deptHK, unplacedNoSite)
	execSQL("insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,ssf_number,hire_date,home_branch) values($1,$2,$3,'EMP-NOD','No Dept','1000000000003','2024-01-01','00003')", uuid.NewString(), org, unplacedNoDept)

	// hkManager: dept_manager bound to 00003 / HK with approval limit 500000
	signedSeed(owner, "select public.set_member_roles($1::uuid,$2::uuid,'{dept_manager}'::text[])", org, hkManager)
	signedSeed(owner, "insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes,approval_limit_satang) values($1,$2,'dept_manager','{00003}','{HK}',500000)", org, hkManager)
	signedSeed(checker, "update public.staff_role_bindings set active=true,approved_by=$3 where org_id=$1 and user_id=$2 and role_key='dept_manager'", org, hkManager, checker)

	// customReqOnly: custom role with requisitions:access & requisitions:create only (no purchases:*), placed at 00003 / HK
	txRole, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := txRole.Exec(ctx, "select set_config('request.jwt.claim.sub',$1,true)", owner); err != nil {
		t.Fatal(err)
	}
	var customRole string
	if err := txRole.QueryRow(ctx, "select public.save_custom_role($1::uuid,null,'Req only','Req only','{requisitions:access,requisitions:create}'::text[])", org).Scan(&customRole); err != nil {
		t.Fatal(err)
	}
	if _, err := txRole.Exec(ctx, "select public.set_member_roles($1::uuid,$2::uuid,array[$3::text])", org, customReqOnly, customRole); err != nil {
		t.Fatal(err)
	}
	if err := txRole.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	execSQL("insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,ssf_number,hire_date,home_branch) values($1,$2,$3,'EMP-CUS','Custom Req','1000000000004','2024-01-01','00003')", uuid.NewString(), org, customReqOnly)
	execSQL("insert into public.org_positions(id,org_id,department_id,title,user_id) values($1,$2,$3,'Req Only',$4)", uuid.NewString(), org, deptHK, customReqOnly)

	// Direct SQL check on public.erp_requisition_item for staffA
	txSQL, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer txSQL.Rollback(ctx)
	if _, err := txSQL.Exec(ctx, "set local role authenticated"); err != nil {
		t.Fatal(err)
	}
	claimsA, _ := json.Marshal(map[string]string{
		"role": "authenticated", "sub": staffA, "aal": "aal1", "session_id": sessByUser[staffA].sessID,
	})
	if _, err := txSQL.Exec(ctx, "select set_config('request.jwt.claims',$1,true)", string(claimsA)); err != nil {
		t.Fatal(err)
	}
	var resolvedItemJSON string
	if err := txSQL.QueryRow(ctx, "select public.erp_requisition_item($1::uuid,'','','SKU-LINEN')::text", org).Scan(&resolvedItemJSON); err != nil {
		t.Fatalf("direct SQL erp_requisition_item failed: %v", err)
	}
	var sqlItem map[string]any
	if err := json.Unmarshal([]byte(resolvedItemJSON), &sqlItem); err != nil {
		t.Fatal(err)
	}
	if sqlItem["site_code"] != "00003" || sqlItem["department_code"] != "HK" {
		t.Fatalf("SQL resolved wrong placement: %v", sqlItem)
	}
	if _, hasCost := sqlItem["unit_cost_satang"]; hasCost {
		t.Fatalf("SQL leaked unit_cost_satang: %s", resolvedItemJSON)
	}
	_ = txSQL.Rollback(ctx)

	// Guard against multi-row active hr_ssf_employees (e.g. rehire if member_uidx is ever relaxed).
	empRehire := uuid.NewString()
	_, dupErr := db.Exec(ctx, "insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,ssf_number,hire_date,home_branch) values($1,$2,$3,'EMP-A2','Staff A Rehire','1000000000099','2025-01-01','00003')", empRehire, org, staffA)
	if dupErr == nil || !strings.Contains(dupErr.Error(), "SQLSTATE 23505") {
		t.Fatalf("expected duplicate active member insert to fail with SQLSTATE 23505; got %v", dupErr)
	}
	txRehire, err := db.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer txRehire.Rollback(ctx)
	if _, err := txRehire.Exec(ctx, "drop index public.hr_ssf_employees_member_uidx"); err != nil {
		t.Fatal(err)
	}
	if _, err := txRehire.Exec(ctx, "insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,ssf_number,hire_date,home_branch) values($1,$2,$3,'EMP-A2','Staff A Rehire','1000000000099','2025-01-01','00003')", empRehire, org, staffA); err != nil {
		t.Fatal(err)
	}
	if _, err := txRehire.Exec(ctx, "set local role authenticated"); err != nil {
		t.Fatal(err)
	}
	if _, err := txRehire.Exec(ctx, "select set_config('request.jwt.claims',$1,true)", string(claimsA)); err != nil {
		t.Fatal(err)
	}
	var sameSiteJSON string
	if err := txRehire.QueryRow(ctx, "select public.erp_requisition_item($1::uuid,'','','SKU-LINEN')::text", org).Scan(&sameSiteJSON); err != nil {
		t.Fatalf("same-site multi-row rehire erp_requisition_item failed: %v", err)
	}
	var sameSiteItem map[string]any
	if err := json.Unmarshal([]byte(sameSiteJSON), &sameSiteItem); err != nil {
		t.Fatal(err)
	}
	if sameSiteItem["site_code"] != "00003" || sameSiteItem["department_code"] != "HK" {
		t.Fatalf("same-site multi-row rehire resolved wrong placement: %v", sameSiteItem)
	}
	if _, err := txRehire.Exec(ctx, "reset role"); err != nil {
		t.Fatal(err)
	}
	if _, err := txRehire.Exec(ctx, "update public.hr_ssf_employees set home_branch='00002' where id=$1", empRehire); err != nil {
		t.Fatal(err)
	}
	if _, err := txRehire.Exec(ctx, "set local role authenticated"); err != nil {
		t.Fatal(err)
	}
	if _, err := txRehire.Exec(ctx, "select set_config('request.jwt.claims',$1,true)", string(claimsA)); err != nil {
		t.Fatal(err)
	}
	var ambiguousJSON string
	ambiguousErr := txRehire.QueryRow(ctx, "select public.erp_requisition_item($1::uuid,'','','SKU-LINEN')::text", org).Scan(&ambiguousJSON)
	if ambiguousErr == nil || !strings.Contains(ambiguousErr.Error(), "SQLSTATE P0001") || !strings.Contains(ambiguousErr.Error(), "บัญชีนี้ยังไม่ได้กำหนดสาขาปฏิบัติงาน จึงยังส่งใบขอซื้อไม่ได้") {
		t.Fatalf("distinct-site multi-row rehire expected P0001 Thai missing-site refusal; got %v json=%s", ambiguousErr, ambiguousJSON)
	}
	_ = txRehire.Rollback(ctx)

	startDaemon := func() (*daemonRuntime, *httptest.Server, map[string]string) {
		t.Helper()
		rt, bErr := buildDaemon(ctx, tdb.config(daemonConfig{
			Env:             env,
			CookieMasterKey: testDaemonKey(64),
		}), "")
		if bErr != nil {
			t.Fatalf("buildDaemon: %v", bErr)
		}
		ts := httptest.NewServer(rt.server)
		jwtSecret, sErr := bundle.ReadLocalJWTSecret(pgData)
		if sErr != nil {
			rt.Close()
			ts.Close()
			t.Fatalf("ReadLocalJWTSecret: %v", sErr)
		}
		svc, nErr := nativeauth.NewService(nativeauth.ServiceConfig{
			Store:    rt.authStore,
			HS256Key: jwtSecret,
		})
		if nErr != nil {
			rt.Close()
			ts.Close()
			t.Fatalf("nativeauth.NewService: %v", nErr)
		}
		toks := make(map[string]string, len(accounts))
		for _, a := range accounts {
			tok, mErr := svc.MintAccessJWT(
				nativeauth.UserRecord{ID: a.id, Email: a.email},
				nativeauth.SessionRecord{ID: a.sessID, UserID: a.id, AAL: erpwire.AAL1},
			)
			if mErr != nil {
				rt.Close()
				ts.Close()
				t.Fatalf("MintAccessJWT(%s): %v", a.email, mErr)
			}
			toks[a.id] = tok
		}
		return rt, ts, toks
	}

	client := &http.Client{Timeout: 10 * time.Second}
	call := func(ts *httptest.Server, toks map[string]string, userID, method, path string, body any) (int, []byte) {
		t.Helper()
		var bodyReader *bytes.Reader
		if body != nil {
			raw, mErr := json.Marshal(body)
			if mErr != nil {
				t.Fatal(mErr)
			}
			bodyReader = bytes.NewReader(raw)
		} else {
			bodyReader = bytes.NewReader(nil)
		}
		req, rErr := http.NewRequest(method, ts.URL+path, bodyReader)
		if rErr != nil {
			t.Fatal(rErr)
		}
		req.Header.Set("Authorization", "Bearer "+toks[userID])
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		res, dErr := client.Do(req)
		if dErr != nil {
			t.Fatal(dErr)
		}
		return res.StatusCode, readAllClose(t, res)
	}
	decodeReqList := func(raw []byte) []map[string]any {
		t.Helper()
		var out struct {
			Requisitions []map[string]any `json:"requisitions"`
		}
		if err := json.Unmarshal(raw, &out); err != nil {
			t.Fatalf("decode requisitions list %q: %v", raw, err)
		}
		return out.Requisitions
	}
	reqIDs := func(items []map[string]any) []string {
		ids := make([]string, 0, len(items))
		for _, it := range items {
			ids = append(ids, fmt.Sprint(it["id"]))
		}
		slices.Sort(ids)
		return ids
	}

	rt, ts, toks := startDaemon()
	closedFirst := false
	defer func() {
		if !closedFirst {
			ts.Close()
			rt.Close()
		}
	}()

	// Condition (b): unplaced members get 422 with clear Thai message and zero filed rows.
	for _, tc := range []struct {
		userID string
		want   string
	}{
		{unplacedBoth, "บัญชีนี้ยังไม่ได้กำหนดสาขาปฏิบัติงานและแผนกสังกัด จึงยังส่งใบขอซื้อไม่ได้"},
		{unplacedNoSite, "บัญชีนี้ยังไม่ได้กำหนดสาขาปฏิบัติงาน จึงยังส่งใบขอซื้อไม่ได้"},
		{unplacedNoDept, "บัญชีนี้ยังไม่ได้กำหนดแผนกสังกัด จึงยังส่งใบขอซื้อไม่ได้"},
	} {
		code, raw := call(ts, toks, tc.userID, http.MethodPost, "/api/v2/erp/procurement/requisitions", map[string]any{
			"id": "PR-UNPLACED", "sku": "SKU-LINEN", "qty": 1, "unit_price_satang": 1200,
		})
		if code != http.StatusUnprocessableEntity || !strings.Contains(string(raw), tc.want) {
			t.Fatalf("unplaced %s got %d %s; want 422 containing %q", tc.userID, code, raw, tc.want)
		}
	}
	var evCount int
	if err := db.QueryRow(ctx, "select count(*) from public.erp_book_events where organization_id=$1 and kind='request_purchase'", org).Scan(&evCount); err != nil || evCount != 0 {
		t.Fatalf("unplaced refusals stored events: count=%d err=%v", evCount, err)
	}
	if code, raw := call(ts, toks, unplacedBoth, http.MethodGet, "/api/v2/erp/procurement/requisitions", nil); code != 200 || len(decodeReqList(raw)) != 0 {
		t.Fatalf("unplacedBoth GET got %d %s", code, raw)
	}

	// Condition (a): staffA omitted & spoofed placement stamp '00003'/'HK', staffB stamps '00002'/'LDY', no unit_cost_satang leaked.
	checkPosted := func(userID string, body map[string]any, wantSite, wantDept string) {
		t.Helper()
		code, raw := call(ts, toks, userID, http.MethodPost, "/api/v2/erp/procurement/requisitions", body)
		if code != http.StatusOK {
			t.Fatalf("POST requisition %v got %d %s", body["id"], code, raw)
		}
		if strings.Contains(string(raw), "unit_cost_satang") || strings.Contains(string(raw), "4750") {
			t.Fatalf("response leaked catalog cost: %s", raw)
		}
		var item map[string]any
		if err := json.Unmarshal(raw, &item); err != nil {
			t.Fatal(err)
		}
		if item["site_code"] != wantSite || item["department_code"] != wantDept || item["status"] != "PENDING" {
			t.Fatalf("unexpected requisition %v: got %v", body["id"], item)
		}
	}
	checkPosted(staffA, map[string]any{
		"id": "PR-STAFF-A", "sku": "SKU-LINEN", "qty": 2, "unit_price_satang": 1200,
	}, "00003", "HK")
	checkPosted(staffA, map[string]any{
		"id": "PR-STAFF-A-SPOOF", "site_code": "00002", "department_code": "LDY",
		"sku": "SKU-LINEN", "qty": 1, "unit_price_satang": 1200,
	}, "00003", "HK")
	checkPosted(staffB, map[string]any{
		"id": "PR-STAFF-B", "sku": "SKU-LINEN", "qty": 3, "unit_price_satang": 1200,
	}, "00002", "LDY")

	var postedCount, leakedPayloads int
	if err := db.QueryRow(ctx, "select count(*), count(*) filter (where coalesce((payload #>> '{catalog_item,unit_cost_satang}')::bigint, 0) <> 0 or payload::text like '%4750%') from public.erp_book_events where organization_id=$1 and kind='request_purchase'", org).Scan(&postedCount, &leakedPayloads); err != nil || postedCount != 3 || leakedPayloads != 0 {
		t.Fatalf("erp_book_events count/leak check failed: posted=%d leaked=%d err=%v", postedCount, leakedPayloads, err)
	}

	// Own-only visibility for plain staff & cross-user boundaries.
	code, raw := call(ts, toks, staffA, http.MethodGet, "/api/v2/erp/procurement/requisitions", nil)
	if code != 200 {
		t.Fatalf("staffA GET got %d %s", code, raw)
	}
	listA := decodeReqList(raw)
	if !slices.Equal(reqIDs(listA), []string{"PR-STAFF-A", "PR-STAFF-A-SPOOF"}) {
		t.Fatalf("staffA saw wrong requisitions: %v", reqIDs(listA))
	}
	for _, it := range listA {
		if it["can_approve"] != false {
			t.Fatalf("staffA unexpectedly saw can_approve=true: %v", it)
		}
	}

	code, raw = call(ts, toks, staffB, http.MethodGet, "/api/v2/erp/procurement/requisitions", nil)
	if code != 200 || !slices.Equal(reqIDs(decodeReqList(raw)), []string{"PR-STAFF-B"}) {
		t.Fatalf("staffB GET got %d %s", code, raw)
	}

	// Approval & award refusals for plain staff.
	for _, targetID := range []string{"PR-STAFF-A", "PR-STAFF-B"} {
		if c, b := call(ts, toks, staffA, http.MethodPost, "/api/v2/erp/procurement/requisitions/approve", map[string]any{"id": targetID}); c != http.StatusForbidden {
			t.Fatalf("staffA approve %s got %d %s; want 403", targetID, c, b)
		}
	}
	if c, b := call(ts, toks, staffA, http.MethodPost, "/api/v2/erp/procurement/rfq-award", map[string]any{
		"id": "PR-STAFF-A", "quotes": []map[string]any{{"vendor": "V1", "unit_price_satang": 1000, "lead_time_days": 1}, {"vendor": "V2", "unit_price_satang": 1100, "lead_time_days": 2}},
	}); c != http.StatusForbidden {
		t.Fatalf("staffA rfq-award got %d %s; want 403", c, b)
	}

	// Custom role with requisitions:access & requisitions:create only: allowed requisition, 403 purchase order.
	checkPosted(customReqOnly, map[string]any{
		"id": "PR-CUSTOM", "sku": "SKU-LINEN", "qty": 1, "unit_price_satang": 1200,
	}, "00003", "HK")
	if c, b := call(ts, toks, customReqOnly, http.MethodGet, "/api/v2/erp/procurement/requisitions", nil); c != 200 || !slices.Equal(reqIDs(decodeReqList(b)), []string{"PR-CUSTOM"}) {
		t.Fatalf("customReqOnly GET got %d %s", c, b)
	}
	po := erpmodules.PurchaseOrder{No: "PO-FORBID", Date: "2026-12-21", Supplier: "Supplier", Lines: []erpmodules.POLine{{SKU: "SKU-LINEN", Qty: 1, UnitPriceSatang: 1200}}}
	if c, b := call(ts, toks, customReqOnly, http.MethodPost, "/api/v2/erp/supply/purchase-orders", po); c != http.StatusForbidden {
		t.Fatalf("customReqOnly POST purchase-orders got %d %s; want 403", c, b)
	}

	// Scoped dept_manager sees HK requisitions only (not PR-STAFF-B) and can approve PR-STAFF-A.
	code, raw = call(ts, toks, hkManager, http.MethodGet, "/api/v2/erp/procurement/requisitions", nil)
	if code != 200 {
		t.Fatalf("hkManager GET got %d %s", code, raw)
	}
	hkList := decodeReqList(raw)
	if !slices.Equal(reqIDs(hkList), []string{"PR-CUSTOM", "PR-STAFF-A", "PR-STAFF-A-SPOOF"}) {
		t.Fatalf("hkManager saw wrong requisitions: %v", reqIDs(hkList))
	}
	for _, it := range hkList {
		if it["can_approve"] != true {
			t.Fatalf("hkManager expected can_approve=true for %v", it["id"])
		}
	}
	if c, b := call(ts, toks, hkManager, http.MethodPost, "/api/v2/erp/procurement/requisitions/approve", map[string]any{"id": "PR-STAFF-A"}); c != http.StatusOK || !strings.Contains(string(b), `"APPROVED"`) {
		t.Fatalf("hkManager approve PR-STAFF-A got %d %s", c, b)
	}

	// Condition (c): legacy /api/v2/ops/requisitions stores and preserves purchase_requisitions rows.
	cLeg, bLeg := call(ts, toks, owner, http.MethodPost, "/api/v2/ops/requisitions", map[string]any{
		"req_no": "PR-LEG-1", "department": "ICU", "requested_by": "Legacy Staff",
	})
	if cLeg != http.StatusCreated {
		t.Fatalf("owner POST /api/v2/ops/requisitions got %d %s", cLeg, bLeg)
	}
	var createdLeg struct {
		Item map[string]any `json:"item"`
	}
	if err := json.Unmarshal(bLeg, &createdLeg); err != nil {
		t.Fatalf("decode POST /api/v2/ops/requisitions %q: %v", bLeg, err)
	}
	legReqNo := fmt.Sprint(createdLeg.Item["req_no"])
	if legReqNo == "" || legReqNo == "<nil>" {
		t.Fatalf("expected non-empty req_no from POST /api/v2/ops/requisitions: %s", bLeg)
	}
	if c, b := call(ts, toks, owner, http.MethodGet, "/api/v2/ops/requisitions", nil); c != http.StatusOK || !strings.Contains(string(b), legReqNo) || !strings.Contains(string(b), "Legacy Staff") {
		t.Fatalf("owner GET /api/v2/ops/requisitions got %d %s", c, b)
	}
	var legSQLCount int
	if err := db.QueryRow(ctx, "select count(*) from public.purchase_requisitions where org_id=$1 and budget_line='PR-LEG-1'", org).Scan(&legSQLCount); err != nil || legSQLCount != 1 {
		t.Fatalf("expected 1 row in public.purchase_requisitions for PR-LEG-1: count=%d err=%v", legSQLCount, err)
	}

	// Restart daemon against the same PostgreSQL data directory and verify persistence.
	ts.Close()
	rt.Close()
	closedFirst = true

	rt2, ts2, toks2 := startDaemon()
	defer func() {
		ts2.Close()
		rt2.Close()
	}()

	code, raw = call(ts2, toks2, staffA, http.MethodGet, "/api/v2/erp/procurement/requisitions", nil)
	if code != 200 {
		t.Fatalf("post-restart staffA GET got %d %s", code, raw)
	}
	listA2 := decodeReqList(raw)
	if !slices.Equal(reqIDs(listA2), []string{"PR-STAFF-A", "PR-STAFF-A-SPOOF"}) {
		t.Fatalf("post-restart staffA saw wrong requisitions: %v", reqIDs(listA2))
	}
	for _, it := range listA2 {
		if it["id"] == "PR-STAFF-A" && (it["status"] != "APPROVED" || it["site_code"] != "00003" || it["department_code"] != "HK") {
			t.Fatalf("post-restart PR-STAFF-A state unexpected: %v", it)
		}
	}
	if code, raw = call(ts2, toks2, staffB, http.MethodGet, "/api/v2/erp/procurement/requisitions", nil); code != 200 || !slices.Equal(reqIDs(decodeReqList(raw)), []string{"PR-STAFF-B"}) {
		t.Fatalf("post-restart staffB GET got %d %s", code, raw)
	}
	if code, raw = call(ts2, toks2, owner, http.MethodGet, "/api/v2/ops/requisitions", nil); code != http.StatusOK || !strings.Contains(string(raw), legReqNo) || !strings.Contains(string(raw), "Legacy Staff") {
		t.Fatalf("post-restart owner GET /api/v2/ops/requisitions got %d %s", code, raw)
	}

	t.Run("SQL_Files", func(t *testing.T) {
		psql := filepath.Join(filepath.Dir(layout.Postgres), "psql")
		runSQLFile := func(rel string) {
			t.Helper()
			cmd := exec.CommandContext(ctx, psql, "--no-password", "--no-psqlrc", "-v", "ON_ERROR_STOP=1", adminURL, "-f", filepath.Join(repoRoot, rel))
			// pgTAP lives in the extensions schema, and a failed assertion does not change psql's exit code.
			cmd.Env = append(os.Environ(), `PGOPTIONS=-c search_path="$user",public,extensions`)
			out, cmdErr := cmd.CombinedOutput()
			if cmdErr != nil || strings.Contains(string(out), " not ok ") {
				t.Fatalf("psql %s failed: %v\n%s", rel, cmdErr, out)
			}
		}
		runSQLFile(filepath.Join("db", "tests", "catalog_operating_sites.sql"))

		pgtapControl := filepath.Join(pgRoot, "share", "extension", "pgtap.control")
		if _, err := os.Stat(pgtapControl); err != nil {
			t.Logf("pgtap extension not installed at %s; skipping pgtap SQL files erp_scope_owner_org_wide.sql and purchase_requisitions.sql", pgtapControl)
			return
		}
		runSQLFile(filepath.Join("db", "tests", "erp_scope_owner_org_wide.sql"))
		runSQLFile(filepath.Join("db", "tests", "purchase_requisitions.sql"))
	})
}
