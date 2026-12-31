package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestKBManagePostgresHTTPProof drives the management API against the real
// schema: role capabilities from user_roles, kb_article_command with separation
// of duties, version history, the audit feed and author department assignment.
// It needs a bundle whose postgres/migrations holds this branch's migrations.
func TestKBManagePostgresHTTPProof(t *testing.T) {
	t.Parallel()
	env := testEnv()
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if os.Getenv("OBSERP_PG_BIN") == "" || bundleDir == "" {
		t.Skip("set OBSERP_PG_BIN and OBSERP_NATIVE_TEST_BUNDLE to run the KB management PostgreSQL proof")
	}
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}
	tdb := useTestDatabase(t)
	env.PublicOrigin = ""
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"
	kbNoModel(t, env)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	admin, err := pgxpool.New(ctx, tdb.adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`UPDATE private.authentication_policy SET totp_required = false WHERE singleton`)

	org, hrDept, itDept := uuid.NewString(), uuid.NewString(), uuid.NewString()
	password := "KB-RBAC-Proof-2026!"
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO public.organizations (id, name, slug) VALUES ($1::uuid, 'KB RBAC Proof', $2)`, org, "kb-rbac-"+org[:8])
	exec(`INSERT INTO public.org_departments (id, org_id, name) VALUES ($1::uuid, $3::uuid, 'HR'), ($2::uuid, $3::uuid, 'IT')`, hrDept, itDept, org)
	users := map[string]string{}
	for _, u := range []struct{ name, base, extra string }{
		{"owner", "owner", ""}, {"employee", "member", ""}, {"hr", "accountant", ""},
		{"author", "member", "knowledge_author"}, {"approver", "member", "knowledge_approver"}, {"auditor", "member", "kb_auditor"},
	} {
		id := uuid.NewString()
		users[u.name] = id
		exec(`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES ($1::uuid, $2, $3, now(), '{"segment":"business"}'::jsonb)`, id, u.name+"@kbm.test", hash)
		exec(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, $3::public.role_enum)`, org, id, u.base)
		if u.extra != "" {
			exec(`INSERT INTO public.user_roles (org_id, user_id, role_key) VALUES ($1::uuid, $2::uuid, $3)`, org, id, u.extra)
		}
	}
	exec(`INSERT INTO private.kb_author_departments (org_id, user_id, department_id) VALUES ($1::uuid, $2::uuid, $3::uuid)`, org, users["author"], hrDept)
	// A member who holds only a custom role without the assistant module, seated in IT, and an HR officer.
	for _, u := range []struct{ name, dept string }{{"custom", itDept}, {"hrstaff", hrDept}} {
		id := uuid.NewString()
		users[u.name] = id
		exec(`INSERT INTO auth.users (id, email, encrypted_password, email_confirmed_at, raw_user_meta_data)
			VALUES ($1::uuid, $2, $3, now(), '{"segment":"business"}'::jsonb)`, id, u.name+"@kbm.test", hash)
		exec(`INSERT INTO public.memberships (org_id, user_id, role) VALUES ($1::uuid, $2::uuid, 'member')`, org, id)
		exec(`INSERT INTO public.org_positions (org_id, department_id, title, user_id) VALUES ($1::uuid, $2::uuid, 'Staff', $3::uuid)`, org, u.dept, id)
	}
	exec(`INSERT INTO public.roles (key, name_en, name_th, base_role, position, org_id)
		SELECT 'custom_730000000001', 'Client viewer', 'ผู้ดูลูกค้า', 'member', max(position) + 1, $1::uuid FROM public.roles`, org)
	exec(`INSERT INTO public.role_permissions (role_key, permission_key) VALUES ('custom_730000000001', 'clients:access')`)
	exec(`DELETE FROM public.user_roles WHERE org_id = $1::uuid AND user_id = $2::uuid`, org, users["custom"])
	exec(`INSERT INTO public.user_roles (org_id, user_id, role_key) VALUES ($1::uuid, $2::uuid, 'custom_730000000001')`, org, users["custom"])

	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{Env: env, CookieMasterKey: testDaemonKey(73)}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	httpClient := &http.Client{Timeout: 30 * time.Second}
	as := func(name string) kbClient {
		res := doSameOriginReq(t, httpClient, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": name + "@kbm.test", "password": password}, nil)
		body := readAllClose(t, res)
		cookie := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || cookie == nil {
			t.Fatalf("login %s: %d %s", name, res.StatusCode, body)
		}
		return kbClient{t, ts, httpClient, cookie, name}
	}
	employee, hr, author, approver, auditor, owner := as("employee"), as("hr"), as("author"), as("approver"), as("auditor"), as("owner")
	custom, hrstaff := as("custom"), as("hrstaff")
	checkSessionKB := func(c kbClient, want string) {
		t.Helper()
		var keys []string
		for _, key := range asSlice(c.call(http.MethodGet, "/api/auth/session", nil, http.StatusOK)["permissions"]) {
			if k := key.(string); strings.HasPrefix(k, "kb:") {
				keys = append(keys, k)
			}
		}
		if got := strings.Join(keys, ","); got != want {
			t.Fatalf("%s session KB permissions = %q, want %q", c.who, got, want)
		}
	}
	checkSessionKB(employee, "")
	checkSessionKB(auditor, "kb:audit")
	checkSessionKB(author, "kb:author")
	checkSessionKB(approver, "kb:publish")
	checkSessionKB(owner, "kb:admin,kb:audit,kb:author,kb:publish")
	auditor.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"department_id": hrDept, "title": "x", "body": "y"}, http.StatusForbidden)
	if got := custom.call(http.MethodGet, kbManagePrefix+"context", nil, http.StatusOK); fmt.Sprint(got["permissions"]) != "[kb:ask kb:read]" {
		t.Fatalf("custom-only member context = %+v", got)
	}

	if got := employee.call(http.MethodGet, kbManagePrefix+"context", nil, http.StatusOK); fmt.Sprint(got["permissions"]) != "[kb:ask kb:read]" {
		t.Fatalf("employee context = %+v", got)
	}
	if got := author.call(http.MethodGet, kbManagePrefix+"context", nil, http.StatusOK); fmt.Sprint(got["permissions"]) != "[kb:ask kb:author kb:read]" ||
		!strings.Contains(fmt.Sprint(got["departments"]), hrDept) || strings.Contains(fmt.Sprint(got["departments"]), itDept) {
		t.Fatalf("author context = %+v", got)
	}
	for _, c := range []kbClient{employee, hr, auditor} {
		c.call(http.MethodGet, kbManagePrefix+"articles", nil, http.StatusForbidden)
	}
	employee.call(http.MethodGet, kbManagePrefix+"audit", nil, http.StatusForbidden)

	article := map[string]any{"title": "การลาบวช", "category": "ฝ่ายบุคคล", "tags": []string{"ลา"}, "department_id": hrDept,
		"body": "พนักงานลาบวชได้ 15 วันทำงานโดยได้รับค่าจ้าง ต้องยื่นใบลาบวชล่วงหน้าอย่างน้อย 30 วัน"}
	author.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"title": "x", "body": "y", "department_id": itDept}, http.StatusForbidden)
	author.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"title": "x", "body": "y", "department_id": hrDept, "confidentiality": "internal"}, http.StatusBadRequest)
	id := author.call(http.MethodPost, kbManagePrefix+"articles", article, http.StatusCreated)["id"].(string)
	path := kbManagePrefix + "articles/" + id
	employee.call(http.MethodGet, "/api/v2/kb/articles/"+id, nil, http.StatusNotFound)
	author.call(http.MethodPost, path+"/publish", map[string]any{}, http.StatusForbidden)
	author.call(http.MethodPost, path+"/submit", map[string]any{}, http.StatusOK)
	approver.call(http.MethodPost, path+"/send_back", map[string]any{}, http.StatusBadRequest)
	approver.call(http.MethodPost, path+"/send_back", map[string]any{"reason": "แนบหนังสือรับรอง"}, http.StatusOK)
	author.call(http.MethodPost, path+"/submit", map[string]any{}, http.StatusOK)
	approver.call(http.MethodPost, path+"/publish", map[string]any{}, http.StatusOK)

	own := owner.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"title": "ตั้งค่าเครื่องพิมพ์", "body": "ติดตั้งไดรเวอร์", "department_id": itDept}, http.StatusCreated)
	owner.call(http.MethodPost, kbManagePrefix+"articles/"+own["id"].(string)+"/submit", map[string]any{}, http.StatusOK)
	owner.call(http.MethodPost, kbManagePrefix+"articles/"+own["id"].(string)+"/publish", map[string]any{}, http.StatusForbidden)

	// Every member asks, custom roles included, and the first ask indexes the article: the general article is cited and suggested.
	if resp := kbAsk(t, ts, httpClient, custom.cookie, "ลาบวชได้กี่วัน", ""); resp.Refused || !kbCites(resp, id) {
		t.Fatalf("custom-only member: general article not cited: %+v", resp)
	}
	if resp := kbAsk(t, ts, httpClient, employee.cookie, "ลาบวชได้กี่วัน", ""); resp.Refused || !kbCites(resp, id) {
		t.Fatalf("published article not cited: %+v", resp)
	}
	// Members cannot write KB chunks; the daemon indexed the article as kb_indexer through kb_index_article.
	var indexed int
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_chunks WHERE source_kind = 'kb_article' AND source_id = $1::uuid`, id).Scan(&indexed); err != nil || indexed == 0 {
		t.Fatalf("indexed chunks of the general article = %d (%v)", indexed, err)
	}
	if got := custom.call(http.MethodGet, "/api/v2/ai/kb/suggestions", nil, http.StatusOK); !strings.Contains(fmt.Sprint(got), id) {
		t.Fatalf("custom-only member suggestions = %+v", got)
	}
	// A department audience: HR staff get the internal HR article, a member outside HR is refused.
	hrOnly := author.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"title": "การสอบสวนทางวินัย", "department_id": hrDept,
		"body": "การสอบสวนทางวินัยต้องตั้งคณะกรรมการสามคน และแจ้งพนักงานล่วงหน้าเจ็ดวัน", "confidentiality": "internal",
		"audience_department_ids": []string{hrDept}}, http.StatusCreated)["id"].(string)
	author.call(http.MethodPost, kbManagePrefix+"articles/"+hrOnly+"/submit", map[string]any{}, http.StatusOK)
	approver.call(http.MethodPost, kbManagePrefix+"articles/"+hrOnly+"/publish", map[string]any{}, http.StatusOK)
	const disciplineQ = "สอบสวนทางวินัยต้องตั้งคณะกรรมการกี่คน"
	if resp := kbAsk(t, ts, httpClient, hrstaff.cookie, disciplineQ, ""); resp.Refused || !kbCites(resp, hrOnly) {
		t.Fatalf("HR staff: department article not cited: %+v", resp)
	}
	if resp := kbAsk(t, ts, httpClient, custom.cookie, disciplineQ, ""); !resp.Refused || kbCites(resp, hrOnly) {
		t.Fatalf("member outside HR got the HR article: %+v", resp)
	}
	approver.call(http.MethodPost, path+"/audience", map[string]any{"confidentiality": "internal", "audience_roles": []string{"accountant"}}, http.StatusOK)
	employee.call(http.MethodGet, "/api/v2/kb/articles/"+id, nil, http.StatusNotFound)
	hr.call(http.MethodGet, "/api/v2/kb/articles/"+id, nil, http.StatusOK)

	audit := auditor.call(http.MethodGet, kbManagePrefix+"audit", nil, http.StatusOK)
	if asks, _ := audit["asks"].([]any); len(asks) != 4 || strings.Contains(fmt.Sprint(asks), users["employee"]) {
		t.Fatalf("audit asks = %+v", audit["asks"])
	}
	// The auditor is outside HR: the HR article's answer and title stay out of the feed.
	for _, a := range asSlice(audit["asks"]) {
		if ask := a.(map[string]any); strings.Contains(fmt.Sprint(ask["cited_article_ids"]), hrOnly) && ask["answer"] != nil {
			t.Fatalf("auditor outside HR read the HR answer: %+v", ask)
		}
	}
	for _, e := range asSlice(audit["publishing"]) {
		if entry := e.(map[string]any); entry["article_id"] == hrOnly && (entry["title"] != nil || entry["confidentiality"] != "internal") {
			t.Fatalf("auditor outside HR read the HR title: %+v", entry)
		}
	}

	// A confidential article: its named reviewer reads and publishes it; the owner outside HR never reads it.
	secret := author.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"title": "แผนปรับโครงสร้าง", "department_id": hrDept,
		"body": "รายชื่อตำแหน่งที่จะยุบในไตรมาสหน้า", "confidentiality": "confidential", "audience_department_ids": []string{hrDept}}, http.StatusCreated)["id"].(string)
	secretPath := kbManagePrefix + "articles/" + secret
	author.call(http.MethodPost, secretPath+"/submit", map[string]any{"reviewer_id": users["employee"]}, http.StatusBadRequest)
	author.call(http.MethodPost, secretPath+"/submit", map[string]any{"reviewer_id": users["approver"]}, http.StatusOK)
	approver.call(http.MethodGet, secretPath, nil, http.StatusOK)
	owner.call(http.MethodGet, secretPath, nil, http.StatusNotFound)
	owner.call(http.MethodPost, secretPath+"/publish", map[string]any{}, http.StatusForbidden)
	approver.call(http.MethodPost, secretPath+"/publish", map[string]any{}, http.StatusOK)
	approver.call(http.MethodGet, secretPath, nil, http.StatusNotFound)
	hrstaff.call(http.MethodGet, "/api/v2/kb/articles/"+secret, nil, http.StatusOK)
	auditor.call(http.MethodPost, path+"/archive", map[string]any{}, http.StatusForbidden)
	var actions []string
	for _, h := range auditor.call(http.MethodGet, path+"/history", nil, http.StatusOK)["list"].([]any) {
		actions = append(actions, h.(map[string]any)["action"].(string))
	}
	if strings.Join(actions, ",") != "create,submit,send_back,submit,publish,audience" {
		t.Fatalf("history = %v", actions)
	}

	approver.call(http.MethodPost, path+"/archive", map[string]any{}, http.StatusOK)
	var chunks int
	if err := admin.QueryRow(ctx, `SELECT count(*) FROM public.knowledge_chunks WHERE source_id = $1::uuid`, id).Scan(&chunks); err != nil || chunks != 0 {
		t.Fatalf("archived article kept %d chunks (%v)", chunks, err)
	}
	if resp := kbAsk(t, ts, httpClient, hr.cookie, "ลาบวชได้กี่วัน", ""); kbCites(resp, id) {
		t.Fatalf("archived article still cited: %+v", resp)
	}

	approver.call(http.MethodPut, kbManagePrefix+"authors/"+users["author"], map[string]any{"department_ids": []string{itDept}}, http.StatusForbidden)
	owner.call(http.MethodPut, kbManagePrefix+"authors/"+users["author"], map[string]any{"department_ids": []string{hrDept, itDept}}, http.StatusNoContent)
	author.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"title": "x", "body": "y", "department_id": itDept}, http.StatusCreated)
	exec(`DELETE FROM public.user_roles WHERE org_id=$1 AND user_id=$2 AND role_key='kb_auditor'`, org, users["auditor"])
	checkSessionKB(auditor, "")
	auditor.call(http.MethodGet, kbManagePrefix+"audit", nil, http.StatusForbidden)
}
