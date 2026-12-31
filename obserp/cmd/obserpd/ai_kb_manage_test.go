package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

type kbClient struct {
	t      *testing.T
	ts     *httptest.Server
	client *http.Client
	cookie *http.Cookie
	who    string
}

// call sends one request and fails the test on any 401: every caller here is signed in.
func (c kbClient) call(method, path string, body any, want int) map[string]any {
	c.t.Helper()
	res := doSameOriginReq(c.t, c.client, method, c.ts.URL, path, body, c.cookie)
	raw := readAllClose(c.t, res)
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode != want {
		c.t.Fatalf("%s %s %s: status=%d want %d body=%s", c.who, method, path, res.StatusCode, want, raw)
	}
	out := map[string]any{}
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &out)
	}
	if len(raw) > 0 && raw[0] == '[' {
		var list []any
		_ = json.Unmarshal(raw, &list)
		out["list"] = list
	}
	return out
}

func TestKBManageCapabilityMatrixAndLifecycle(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	httpClient := &http.Client{Timeout: 20 * time.Second}
	as := func(email string) kbClient {
		return kbClient{t, ts, httpClient, kbLogin(t, ts, httpClient, email), email}
	}
	employee, hr, author, approver, auditor, owner :=
		as(fixtureKBEmployeeEmail), as(fixtureKBHREmail), as(fixtureKBAuthorEmail), as(fixtureKBApproverEmail), as(fixtureKBAuditorEmail), as(fixtureEmail)

	perms := func(c kbClient) string {
		ctx := c.call(http.MethodGet, kbManagePrefix+"context", nil, http.StatusOK)
		var out []string
		for _, p := range ctx["permissions"].([]any) {
			out = append(out, p.(string))
		}
		return strings.Join(out, ",")
	}
	for c, want := range map[*kbClient]string{
		&employee: "kb:ask,kb:read", &hr: "kb:ask,kb:read", &author: "kb:ask,kb:author,kb:read",
		&approver: "kb:ask,kb:publish,kb:read", &auditor: "kb:ask,kb:audit,kb:read",
		&owner: "kb:admin,kb:ask,kb:audit,kb:author,kb:publish,kb:read",
	} {
		if got := perms(*c); got != want {
			t.Fatalf("%s permissions = %s, want %s", c.who, got, want)
		}
	}

	// General employees and auditors never reach management; denied signed-in users get 403.
	for _, c := range []kbClient{employee, hr, auditor} {
		c.call(http.MethodGet, kbManagePrefix+"articles", nil, http.StatusForbidden)
		c.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"title": "x", "body": "y", "department_id": fixtureDeptHR}, http.StatusForbidden)
	}
	employee.call(http.MethodGet, kbManagePrefix+"audit", nil, http.StatusForbidden)
	employee.call(http.MethodGet, "/api/v2/kb/articles/"+kbArticleID(16), nil, http.StatusNotFound)

	// The author writes only in HR, and internal and confidential articles need an audience.
	article := map[string]any{"title": "การลาบวช", "category": "ฝ่ายบุคคล", "tags": []string{"ลา"}, "department_id": fixtureDeptHR,
		"body": "พนักงานลาบวชได้ 15 วันทำงานโดยได้รับค่าจ้าง ต้องยื่นใบลาบวชล่วงหน้าอย่างน้อย 30 วัน", "suggested_question": "ลาบวชได้กี่วัน"}
	itArticle := map[string]any{"title": "ติดตั้งเครื่องพิมพ์", "body": "ติดตั้งไดรเวอร์จากศูนย์ซอฟต์แวร์", "department_id": fixtureDeptIT}
	author.call(http.MethodPost, kbManagePrefix+"articles", itArticle, http.StatusForbidden)
	for _, level := range []string{"internal", "confidential"} {
		author.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"title": "x", "body": "y", "department_id": fixtureDeptHR, "confidentiality": level}, http.StatusBadRequest)
	}
	delete(article, "department_id")
	created := author.call(http.MethodPost, kbManagePrefix+"articles", article, http.StatusCreated)
	article["department_id"] = fixtureDeptHR
	id, _ := created["id"].(string)
	if created["status"] != "draft" || created["audience_everyone"] != true || created["confidentiality"] != "general" || id == "" {
		t.Fatalf("new draft = %+v", created)
	}
	path := kbManagePrefix + "articles/" + id
	article["body"] = article["body"].(string) + " และแนบหนังสือรับรองจากวัด"
	author.call(http.MethodPut, path, article, http.StatusOK)
	employee.call(http.MethodGet, "/api/v2/kb/articles/"+id, nil, http.StatusNotFound)
	auditor.call(http.MethodGet, path, nil, http.StatusForbidden)
	author.call(http.MethodPost, path+"/publish", map[string]any{}, http.StatusForbidden)
	author.call(http.MethodPost, path+"/submit", map[string]any{}, http.StatusOK)
	author.call(http.MethodPut, path, article, http.StatusBadRequest)

	// The approver reviews: a send-back needs a reason, then publishes the resubmission.
	queue := approver.call(http.MethodGet, kbManagePrefix+"articles?status=in_review", nil, http.StatusOK)
	if !slices.ContainsFunc(queue["articles"].([]any), func(a any) bool { return a.(map[string]any)["id"] == id }) {
		t.Fatalf("review queue misses the submitted article: %+v", queue)
	}
	approver.call(http.MethodPost, path+"/send_back", map[string]any{}, http.StatusBadRequest)
	back := approver.call(http.MethodPost, path+"/send_back", map[string]any{"reason": "ระบุเอกสารประกอบ"}, http.StatusOK)
	if back["status"] != "draft" || back["review_note"] != "ระบุเอกสารประกอบ" {
		t.Fatalf("sent back = %+v", back)
	}
	author.call(http.MethodPost, path+"/submit", map[string]any{}, http.StatusOK)
	if published := approver.call(http.MethodPost, path+"/publish", map[string]any{}, http.StatusOK); published["status"] != "published" {
		t.Fatalf("published = %+v", published)
	}

	// Separation of duties: the owner holds kb:publish but cannot approve their own draft.
	own := owner.call(http.MethodPost, kbManagePrefix+"articles", itArticle, http.StatusCreated)
	ownPath := kbManagePrefix + "articles/" + own["id"].(string)
	owner.call(http.MethodPost, ownPath+"/submit", map[string]any{}, http.StatusOK)
	owner.call(http.MethodPost, ownPath+"/publish", map[string]any{}, http.StatusForbidden)
	approver.call(http.MethodPost, ownPath+"/publish", map[string]any{}, http.StatusOK)

	// The employee's ถาม AI answer now cites the article.
	resp := kbAsk(t, ts, httpClient, employee.cookie, "ลาบวชได้กี่วัน", "")
	if resp.Refused || !kbCites(resp, id) {
		t.Fatalf("published article not cited: %+v", resp)
	}
	employee.call(http.MethodGet, "/api/v2/kb/articles/"+id, nil, http.StatusOK)

	// Auditor: read-only audit and history.
	audit := auditor.call(http.MethodGet, kbManagePrefix+"audit", nil, http.StatusOK)
	asks, _ := audit["asks"].([]any)
	if len(asks) == 0 || asks[0].(map[string]any)["question"] != "ลาบวชได้กี่วัน" || asks[0].(map[string]any)["asker"] == fixtureKBEmployeeID {
		t.Fatalf("audit asks = %+v", asks)
	}
	auditor.call(http.MethodPost, path+"/archive", map[string]any{}, http.StatusForbidden)
	history := auditor.call(http.MethodGet, path+"/history", nil, http.StatusOK)
	var actions []string
	for _, h := range history["list"].([]any) {
		actions = append(actions, h.(map[string]any)["action"].(string))
	}
	if strings.Join(actions, ",") != "create,edit,submit,send_back,submit,publish" {
		t.Fatalf("history = %v", actions)
	}

	// Narrowing the audience hides it from the employee but not from an accountant, and stays published.
	approver.call(http.MethodPost, path+"/audience", map[string]any{"confidentiality": "internal", "audience_roles": []string{"accountant"}}, http.StatusOK)
	employee.call(http.MethodGet, "/api/v2/kb/articles/"+id, nil, http.StatusNotFound)
	hr.call(http.MethodGet, "/api/v2/kb/articles/"+id, nil, http.StatusOK)
	// Widening it again goes back to review, and whoever widened it cannot approve it.
	if got := owner.call(http.MethodPost, path+"/audience", map[string]any{"confidentiality": "general", "audience_everyone": true}, http.StatusOK); got["status"] != "in_review" {
		t.Fatalf("widened article = %+v", got)
	}
	owner.call(http.MethodPost, path+"/publish", map[string]any{}, http.StatusForbidden)
	approver.call(http.MethodPost, path+"/publish", map[string]any{}, http.StatusOK)

	// Archiving takes it out of answers.
	approver.call(http.MethodPost, path+"/archive", map[string]any{}, http.StatusOK)
	if resp := kbAsk(t, ts, httpClient, employee.cookie, "ลาบวชได้กี่วัน", ""); kbCites(resp, id) {
		t.Fatalf("archived article still cited: %+v", resp)
	}

	// Author departments belong to kb:admin.
	approver.call(http.MethodPut, kbManagePrefix+"authors/"+fixtureKBAuthorID, map[string]any{"department_ids": []string{fixtureDeptIT}}, http.StatusForbidden)
	owner.call(http.MethodPut, kbManagePrefix+"authors/"+fixtureKBAuthorID, map[string]any{"department_ids": []string{fixtureDeptHR, fixtureDeptIT}}, http.StatusNoContent)
	author.call(http.MethodPost, kbManagePrefix+"articles", itArticle, http.StatusCreated)
}

// Voice input (/api/v2/ai/voice/transcribe, feat/kb-assistant-voice) gates on
// AuthorizeModule("assistant", "access"); every KB fixture user must pass it.
func TestKBFixtureUsersPassTheVoiceGate(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{})
	now := time.Now()
	for _, id := range []string{fixtureKBEmployeeID, fixtureKBHRID, fixtureKBAuthorID, fixtureKBApproverID, fixtureKBAuditorID} {
		mem, ok := rt.memERP.auth.membership(id)
		if !ok {
			t.Fatalf("%s has no membership", id)
		}
		// Same binding as newMemoryActorResolver.
		actor, err := erpwire.BindActor(erpwire.VerifiedIdentity{UserID: id, SessionID: "s", Assurance: erpwire.AAL1, ExpiresAt: now.Add(time.Hour), FactorStateKnown: true}, erpwire.Membership{
			UserID: mem.UserID, OrgID: mem.OrgID, OrgName: mem.OrgName, Role: mem.Role, Permissions: fixtureKBPermissions(mem),
		}, false, now)
		if err != nil {
			t.Fatalf("%s: bind actor: %v", id, err)
		}
		if err := actor.AuthorizeModule("assistant", "access", now); err != nil {
			t.Fatalf("%s: voice gate would answer 403: %v", id, err)
		}
	}
}

// TestKBAudiencePickerOnTheFixture: an author gets the audience choices, restricts an
// article to one department or one branch, and only members inside it get it cited.
func TestKBAudiencePickerOnTheFixture(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	httpClient := &http.Client{Timeout: 20 * time.Second}
	as := func(email string) kbClient {
		return kbClient{t, ts, httpClient, kbLogin(t, ts, httpClient, email), email}
	}
	employee, hr, author, approver := as(fixtureKBEmployeeEmail), as(fixtureKBHREmail), as(fixtureKBAuthorEmail), as(fixtureKBApproverEmail)

	aud, _ := author.call(http.MethodGet, kbManagePrefix+"context", nil, http.StatusOK)["audience"].(map[string]any)
	if got := fmt.Sprint(len(asSlice(aud["departments"])), len(asSlice(aud["branches"])), aud["roles"]); got != "2 2 [owner admin member accountant]" {
		t.Fatalf("author audience choices = %+v", aud)
	}
	if got := employee.call(http.MethodGet, kbManagePrefix+"context", nil, http.StatusOK); got["audience"] != nil {
		t.Fatalf("employee got audience choices: %+v", got)
	}

	publish := func(article map[string]any) string {
		id := author.call(http.MethodPost, kbManagePrefix+"articles", article, http.StatusCreated)["id"].(string)
		author.call(http.MethodPost, kbManagePrefix+"articles/"+id+"/submit", map[string]any{}, http.StatusOK)
		approver.call(http.MethodPost, kbManagePrefix+"articles/"+id+"/publish", map[string]any{}, http.StatusOK)
		return id
	}
	hrOnly := publish(map[string]any{"title": "การสอบสวนทางวินัย", "department_id": fixtureDeptHR, "confidentiality": "internal",
		"body": "การสอบสวนทางวินัยต้องตั้งคณะกรรมการสามคน และแจ้งล่วงหน้าเจ็ดวัน", "audience_department_ids": []string{fixtureDeptHR}})
	const q = "สอบสวนทางวินัยต้องตั้งคณะกรรมการกี่คน"
	if resp := kbAsk(t, ts, httpClient, hr.cookie, q, ""); resp.Refused || !kbCites(resp, hrOnly) {
		t.Fatalf("HR member: department article not cited: %+v", resp)
	}
	if resp := kbAsk(t, ts, httpClient, employee.cookie, q, ""); !resp.Refused || kbCites(resp, hrOnly) {
		t.Fatalf("member outside HR got the HR article: %+v", resp)
	}
	if s := fmt.Sprint(employee.call(http.MethodGet, "/api/v2/ai/kb/suggestions", nil, http.StatusOK)); strings.Contains(s, hrOnly) {
		t.Fatalf("employee is suggested the HR article: %s", s)
	}
	if s := fmt.Sprint(hr.call(http.MethodGet, "/api/v2/ai/kb/suggestions", nil, http.StatusOK)); !strings.Contains(s, hrOnly) {
		t.Fatalf("HR member is not suggested the HR article: %s", s)
	}

	branchOnly := publish(map[string]any{"title": "ที่จอดรถสำนักงานใหญ่", "department_id": fixtureDeptHR, "confidentiality": "internal",
		"body": "ที่จอดรถสำนักงานใหญ่ต้องลงทะเบียนป้ายทะเบียนกับรปภ.", "audience_branch_codes": []string{fixtureBranchHQ}})
	const pq = "ลงทะเบียนป้ายทะเบียนที่จอดรถที่ไหน"
	if resp := kbAsk(t, ts, httpClient, employee.cookie, pq, ""); resp.Refused || !kbCites(resp, branchOnly) {
		t.Fatalf("head-office member: branch article not cited: %+v", resp)
	}
	if resp := kbAsk(t, ts, httpClient, hr.cookie, pq, ""); kbCites(resp, branchOnly) {
		t.Fatalf("member of another branch got the head-office article: %+v", resp)
	}
}

func asSlice(v any) []any { s, _ := v.([]any); return s }

// TestKBConfidentialOnTheFixture: a confidential article is read by its audience, and by its assigned
// reviewer only while it is in review; the owner outside the audience neither reads it nor sees its answers
// in the audit, and askers there are keyed pseudonyms.
func TestKBConfidentialOnTheFixture(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	httpClient := &http.Client{Timeout: 20 * time.Second}
	as := func(email string) kbClient {
		return kbClient{t, ts, httpClient, kbLogin(t, ts, httpClient, email), email}
	}
	employee, hr, author, approver, owner := as(fixtureKBEmployeeEmail), as(fixtureKBHREmail), as(fixtureKBAuthorEmail), as(fixtureKBApproverEmail), as(fixtureEmail)

	aud, _ := author.call(http.MethodGet, kbManagePrefix+"context", nil, http.StatusOK)["audience"].(map[string]any)
	if !strings.Contains(fmt.Sprint(aud["reviewers"]), fixtureKBApproverID) {
		t.Fatalf("author reviewer choices = %+v", aud["reviewers"])
	}
	id := author.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"title": "แผนปรับโครงสร้างฝ่ายบุคคล", "department_id": fixtureDeptHR,
		"confidentiality": "confidential", "audience_department_ids": []string{fixtureDeptHR},
		"body": "แผนปรับโครงสร้างฝ่ายบุคคลจะยุบตำแหน่งธุรการสองตำแหน่งในไตรมาสหน้า"}, http.StatusCreated)["id"].(string)
	path := kbManagePrefix + "articles/" + id
	author.call(http.MethodPost, path+"/submit", map[string]any{"reviewer_id": fixtureKBEmployeeID}, http.StatusBadRequest)
	author.call(http.MethodPost, path+"/submit", map[string]any{"reviewer_id": fixtureKBApproverID}, http.StatusOK)
	approver.call(http.MethodGet, path, nil, http.StatusOK)
	owner.call(http.MethodGet, path, nil, http.StatusNotFound)
	owner.call(http.MethodPost, path+"/publish", map[string]any{}, http.StatusForbidden)
	approver.call(http.MethodPost, path+"/publish", map[string]any{}, http.StatusOK)
	approver.call(http.MethodGet, path, nil, http.StatusNotFound)

	const q = "ยุบตำแหน่งธุรการกี่ตำแหน่ง"
	if resp := kbAsk(t, ts, httpClient, hr.cookie, q, ""); resp.Refused || !kbCites(resp, id) {
		t.Fatalf("HR member: confidential article not cited: %+v", resp)
	}
	if resp := kbAsk(t, ts, httpClient, employee.cookie, q, ""); kbCites(resp, id) {
		t.Fatalf("member outside HR got the confidential article: %+v", resp)
	}
	audit := owner.call(http.MethodGet, kbManagePrefix+"audit", nil, http.StatusOK)
	for _, a := range asSlice(audit["asks"]) {
		ask := a.(map[string]any)
		if ask["question"] == q && strings.Contains(fmt.Sprint(ask["cited_article_ids"]), id) && ask["answer"] != nil {
			t.Fatalf("confidential answer reached the audit: %+v", ask)
		}
	}
	for _, e := range asSlice(audit["publishing"]) {
		if entry := e.(map[string]any); entry["article_id"] == id && (entry["title"] != nil || entry["confidentiality"] != "confidential") {
			t.Fatalf("confidential title reached an auditor outside the audience: %+v", entry)
		}
	}
}

// TestKBCustomRoleOnlyMemberAsksOnTheFixture: a member holding only a custom role (no assistant
// module) still asks ถาม AI and gets a general article cited, and stays out of /kb/manage.
func TestKBCustomRoleOnlyMemberAsksOnTheFixture(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	if mem, _ := rt.memERP.auth.membership(fixtureKBCustomID); slices.Contains(mem.Permissions, "assistant:access") {
		t.Fatalf("custom-only member holds the assistant module: %v", mem.Permissions)
	}
	httpClient := &http.Client{Timeout: 20 * time.Second}
	custom := kbClient{t, ts, httpClient, kbLogin(t, ts, httpClient, fixtureKBCustomEmail), fixtureKBCustomEmail}
	if resp := kbAsk(t, ts, httpClient, custom.cookie, "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", ""); resp.Refused || len(resp.Citations) == 0 {
		t.Fatalf("custom-only member was not answered with a citation: %+v", resp)
	}
	custom.call(http.MethodGet, kbManagePrefix+"articles", nil, http.StatusForbidden)
}

// Every base role holds dashboard:access on Postgres, and the dashboard carries the AI Home; a member
// whose only assignment is a custom role does not.
func TestKBFixtureBaseRolesOpenTheDashboard(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{})
	for _, id := range []string{fixtureKBEmployeeID, fixtureKBHRID, fixtureKBAuthorID, fixtureKBApproverID, fixtureKBAuditorID} {
		if mem, _ := rt.memERP.auth.membership(id); !slices.Contains(mem.Permissions, "dashboard:access") || !slices.Contains(mem.Permissions, "documents:access") {
			t.Fatalf("%s lacks the dashboard or documents (OCR): %v", id, mem.Permissions)
		}
	}
	if mem, _ := rt.memERP.auth.membership(fixtureKBCustomID); slices.Contains(mem.Permissions, "dashboard:access") {
		t.Fatalf("custom-only member holds the dashboard: %v", mem.Permissions)
	}
}
