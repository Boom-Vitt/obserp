package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
)

func TestDataFactoryLifecycleRBACPIIAndUndo(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: dfTempDir(t)})
	client := &http.Client{Timeout: 5 * time.Second}

	// Unauthenticated request fails closed.
	unauth := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/data-factory/runs", nil, nil)
	_ = unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", unauth.StatusCode)
	}

	ownerCookie := loginFixtureDaemon(t, ts, client)

	// Member setup for RBAC + PII stripping check.
	passHash, err := nativeauth.HashPasswordArgon2id("Member-DF-2026!")
	if err != nil {
		t.Fatal(err)
	}
	memID := uuid.NewString()
	rt.memAuth.AddUser(
		nativeauth.UserRecord{ID: memID, Email: "member-df@test.local", EncryptedPass: passHash},
		fixtureMembership{UserID: memID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Member},
		nil,
		nil,
	)
	mLogin := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": "member-df@test.local", "password": "Member-DF-2026!",
	}, nil)
	_ = readAllClose(t, mLogin)
	memberCookie := mLogin.Cookies()[0]

	// Owner records a chat_message run with 2 valid rows and 1 invalid row.
	recRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/data-factory/command", map[string]any{
		"command": "record",
		"data": map[string]any{
			"dataset": "chat_message",
			"parser":  "chat_text",
			"file": map[string]any{
				"name":  "team-chat.txt",
				"bytes": 180,
			},
			"rows": []map[string]any{
				{
					"row":     1,
					"key":     "chat-1",
					"raw":     "2026-11-25 09:00 Somchai: Approved quotation",
					"cleaned": map[string]any{"sent_at": "2026-11-25T09:00:00+07:00", "author": "Somchai", "text": "Approved quotation"},
				},
				{
					"row":     2,
					"key":     "chat-2",
					"raw":     "2026-11-25 09:05 Nida: Dispatched order",
					"cleaned": map[string]any{"sent_at": "2026-11-25T09:05:00+07:00", "author": "Nida", "text": "Dispatched order"},
				},
				{
					"row":    3,
					"raw":    "corrupt line",
					"issues": []string{"Missing timestamp"},
				},
			},
		},
	}, ownerCookie)
	recBody := readAllClose(t, recRes)
	if recRes.StatusCode != http.StatusOK || !strings.Contains(string(recBody), `"cleaned":2`) || !strings.Contains(string(recBody), `"rejected":1`) {
		t.Fatalf("expected 200 recorded run with cleaned=2 rejected=1, got %d %s", recRes.StatusCode, recBody)
	}
	var recorded struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(recBody, &recorded); err != nil || recorded.ID == "" {
		t.Fatalf("missing recorded run id in %s", recBody)
	}

	// Recording again with same source key marks duplicate instead of double-counting.
	dupRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/data-factory/command", map[string]any{
		"command": "record",
		"data": map[string]any{
			"dataset": "chat_message",
			"parser":  "chat_text",
			"file":    map[string]any{"name": "team-chat-2.txt", "bytes": 90},
			"rows": []map[string]any{
				{
					"row":     1,
					"key":     "chat-1",
					"raw":     "2026-11-25 09:00 Somchai: Approved quotation",
					"cleaned": map[string]any{"sent_at": "2026-11-25T09:00:00+07:00", "author": "Somchai", "text": "Approved quotation"},
				},
			},
		},
	}, ownerCookie)
	dupBody := string(readAllClose(t, dupRes))
	if dupRes.StatusCode != http.StatusOK || !strings.Contains(dupBody, `"duplicates":1`) {
		t.Fatalf("expected duplicate=1 on re-import, got %d %s", dupRes.StatusCode, dupBody)
	}

	// Add a technology_ops user who holds Data Factory access without owner/admin PII or lineage management.
	techID := uuid.NewString()
	rt.memAuth.AddUser(
		nativeauth.UserRecord{ID: techID, Email: "techops-df@test.local", EncryptedPass: passHash},
		fixtureMembership{
			UserID:     techID,
			OrgID:      fixtureOrgID,
			OrgName:    fixtureOrgName,
			Role:       erpwire.Member,
			RoleGrants: []erpwire.RoleGrant{{RoleKey: "technology_ops"}},
		},
		nil,
		nil,
	)
	tLogin := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": "techops-df@test.local", "password": "Member-DF-2026!",
	}, nil)
	_ = readAllClose(t, tLogin)
	techOpsCookie := findSessionCookie(tLogin, kernel.DefaultCookieName)
	if tLogin.StatusCode != http.StatusOK || techOpsCookie == nil {
		t.Fatalf("techops login failed: %d", tLogin.StatusCode)
	}

	// Plain member is forbidden across every /api/v2/data-factory route and command.
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v2/data-factory/runs", nil},
		{http.MethodGet, "/api/v2/data-factory/dataset", nil},
		{http.MethodGet, "/api/v2/data-factory/dataset?include_pii=true", nil},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "list"}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "dataset"}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "export"}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "keys"}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "lineage", "data": map[string]any{"id": recorded.ID}}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "record", "data": map[string]any{}}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "undo", "data": map[string]any{"id": recorded.ID}}},
	} {
		denyRes := doSameOriginReq(t, client, tc.method, ts.URL, tc.path, tc.body, memberCookie)
		denyBody := string(readAllClose(t, denyRes))
		if denyRes.StatusCode != http.StatusForbidden {
			t.Fatalf("expected member 403 on %s %s (%v), got %d %s", tc.method, tc.path, tc.body, denyRes.StatusCode, denyBody)
		}
	}

	// technology_ops can read runs (can_manage=false) and masked dataset, while PII and modifications stay 403.
	techRuns := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/data-factory/runs", nil, techOpsCookie)
	techRunsBody := string(readAllClose(t, techRuns))
	if techRuns.StatusCode != http.StatusOK || !strings.Contains(techRunsBody, `"can_manage":false`) || !strings.Contains(techRunsBody, `"chat_message"`) {
		t.Fatalf("expected techops runs 200 with can_manage=false, got %d %s", techRuns.StatusCode, techRunsBody)
	}
	techDataset := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/data-factory/dataset", nil, techOpsCookie)
	techBody := string(readAllClose(t, techDataset))
	if techDataset.StatusCode != http.StatusOK || strings.Contains(techBody, "Somchai") || strings.Contains(techBody, "Approved quotation") {
		t.Fatalf("expected techops dataset to strip PII, got %d %s", techDataset.StatusCode, techBody)
	}
	denyPII := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/data-factory/dataset?include_pii=true", nil, techOpsCookie)
	_ = readAllClose(t, denyPII)
	if denyPII.StatusCode != http.StatusForbidden {
		t.Fatalf("expected techops include_pii 403, got %d", denyPII.StatusCode)
	}
	for _, cmd := range []string{"keys", "lineage", "record", "undo"} {
		denyCmd := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/data-factory/command", map[string]any{
			"command": cmd, "data": map[string]any{"id": recorded.ID},
		}, techOpsCookie)
		_ = readAllClose(t, denyCmd)
		if denyCmd.StatusCode != http.StatusForbidden {
			t.Fatalf("expected techops command %s 403, got %d", cmd, denyCmd.StatusCode)
		}
	}

	// Owner sees runs with can_manage=true, can include PII, and can undo the run.
	ownerRuns := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/data-factory/runs", nil, ownerCookie)
	ownerRunsBody := string(readAllClose(t, ownerRuns))
	if ownerRuns.StatusCode != http.StatusOK || !strings.Contains(ownerRunsBody, `"can_manage":true`) {
		t.Fatalf("expected owner runs 200 with can_manage=true, got %d %s", ownerRuns.StatusCode, ownerRunsBody)
	}
	ownerDataset := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/data-factory/dataset?include_pii=true", nil, ownerCookie)
	ownerBody := string(readAllClose(t, ownerDataset))
	if ownerDataset.StatusCode != http.StatusOK || !strings.Contains(ownerBody, "Somchai") {
		t.Fatalf("expected owner dataset with include_pii=true to include Somchai, got %d %s", ownerDataset.StatusCode, ownerBody)
	}

	undoRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/data-factory/command", map[string]any{
		"command": "undo",
		"data":    map[string]any{"id": recorded.ID},
	}, ownerCookie)
	undoBody := string(readAllClose(t, undoRes))
	if undoRes.StatusCode != http.StatusOK || !strings.Contains(undoBody, `"state":"reverted"`) {
		t.Fatalf("expected 200 reverted undo, got %d %s", undoRes.StatusCode, undoBody)
	}
}

func TestDataFactoryClassGateBlocksPlainStaffAndKeepsScopedHomeCounts(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: filepath.Join(t.TempDir(), "1101700230708")}) // the server's own path digits are no patient ID (D3i class R)
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	kbWaitFor(t, 10*time.Second, "the start-up KB indexing", func() bool { return kbAllPublishedIndexed(rt) })

	client := &http.Client{Timeout: 5 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)
	employeeCookie := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	// Add a dept_requester staff user mirroring the demo QA general employee.
	passHash, err := nativeauth.HashPasswordArgon2id("Dept-Requester-2026!")
	if err != nil {
		t.Fatal(err)
	}
	qaID := uuid.NewString()
	qaPerms := []string{"requisitions:access", "requisitions:create", "leave:access", "expenses:access", "tickets:access", "documents:access", "planner:access"}
	rt.memAuth.AddUser(
		nativeauth.UserRecord{ID: qaID, Email: "qa-staff@test.local", EncryptedPass: passHash},
		fixtureMembership{
			UserID:      qaID,
			OrgID:       fixtureOrgID,
			OrgName:     fixtureOrgName,
			Role:        erpwire.Member,
			Permissions: qaPerms,
			RoleGrants:  []erpwire.RoleGrant{{RoleKey: "dept_requester", SiteCodes: []string{"00001"}, Permissions: qaPerms}},
		},
		nil,
		nil,
	)
	qaLogin := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": "qa-staff@test.local", "password": "Dept-Requester-2026!",
	}, nil)
	_ = readAllClose(t, qaLogin)
	qaCookie := findSessionCookie(qaLogin, kernel.DefaultCookieName)
	if qaLogin.StatusCode != http.StatusOK || qaCookie == nil {
		t.Fatalf("dept_requester login failed: %d", qaLogin.StatusCode)
	}

	// Owner gets 200 across all Data Factory read and lineage routes.
	for _, tc := range []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v2/data-factory/runs", nil},
		{http.MethodGet, "/api/v2/data-factory/dataset", nil},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "list"}},
		{http.MethodGet, "/api/v2/ai/data-factory/overview", nil},
		{http.MethodGet, "/api/v2/ai/data-factory/advisor", nil},
		{http.MethodGet, "/api/v2/ai/data-factory/graph/stats", nil},
		{http.MethodGet, "/api/v2/ai/data-factory/pipeline/status", nil},
		{http.MethodGet, "/api/v2/ai/data-factory/tasks", nil},
		{http.MethodGet, "/api/v2/ai/data-factory/roles", nil},
		{http.MethodGet, "/api/v2/ai/data-factory/benchmark", nil},
	} {
		res := doSameOriginReq(t, client, tc.method, ts.URL, tc.path, tc.body, ownerCookie)
		body := string(readAllClose(t, res))
		if res.StatusCode != http.StatusOK {
			t.Fatalf("owner %s %s = %d %s, want 200", tc.method, tc.path, res.StatusCode, body)
		}
	}

	// Plain staff callers get 403 across every Data Factory lineage and local AI Data Factory route.
	staffRoutes := []struct {
		method string
		path   string
		body   any
	}{
		{http.MethodGet, "/api/v2/data-factory/runs", nil},
		{http.MethodGet, "/api/v2/data-factory/dataset", nil},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "list"}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "dataset"}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "export"}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "record"}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "undo"}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "keys"}},
		{http.MethodPost, "/api/v2/data-factory/command", map[string]any{"command": "lineage"}},
		{http.MethodGet, "/api/v2/ai/data-factory/overview", nil},
		{http.MethodPost, "/api/v2/ai/data-factory/collect", map[string]any{}},
		{http.MethodGet, "/api/v2/ai/data-factory/search?q=" + url.QueryEscape("test"), nil},
		{http.MethodGet, "/api/v2/ai/data-factory/session?source=s&session=1", nil},
		{http.MethodPost, "/api/v2/ai/data-factory/import", map[string]any{}},
		{http.MethodPost, "/api/v2/ai/data-factory/ocr", map[string]any{}},
		{http.MethodPost, "/api/v2/ai/data-factory/export", map[string]any{}},
		{http.MethodGet, "/api/v2/ai/data-factory/download?kind=train", nil},
		{http.MethodGet, "/api/v2/ai/data-factory/exclude", nil},
		{http.MethodPost, "/api/v2/ai/data-factory/log", map[string]any{}},
		{http.MethodGet, "/api/v2/ai/data-factory/mcp", nil},
		{http.MethodPost, "/api/v2/ai/data-factory/reveal", map[string]any{}},
		{http.MethodGet, "/api/v2/ai/data-factory/advisor", nil},
		{http.MethodPost, "/api/v2/ai/data-factory/advisor/analyze", map[string]any{}},
		{http.MethodGet, "/api/v2/ai/data-factory/graph/stats", nil},
		{http.MethodPost, "/api/v2/ai/data-factory/graph/query", map[string]any{}},
		{http.MethodPost, "/api/v2/ai/data-factory/pipeline/run", map[string]any{}},
		{http.MethodGet, "/api/v2/ai/data-factory/pipeline/status", nil},
		{http.MethodGet, "/api/v2/ai/data-factory/tasks", nil},
		{http.MethodPost, "/api/v2/ai/data-factory/tasks/run", map[string]any{}},
		{http.MethodPost, "/api/v2/ai/data-factory/tasks/pause", map[string]any{}},
		{http.MethodGet, "/api/v2/ai/data-factory/roles", nil},
		{http.MethodPost, "/api/v2/ai/data-factory/roles/dataset", map[string]any{}},
		{http.MethodPost, "/api/v2/ai/data-factory/roles/finetune", map[string]any{}},
		{http.MethodPost, "/api/v2/ai/data-factory/roles/feedback", map[string]any{}},
		{http.MethodGet, "/api/v2/ai/data-factory/benchmark", nil},
	}
	for _, staff := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{"employee", employeeCookie},
		{"dept_requester", qaCookie},
	} {
		for _, tc := range staffRoutes {
			res := doSameOriginReq(t, client, tc.method, ts.URL, tc.path, tc.body, staff.cookie)
			body := string(readAllClose(t, res))
			if res.StatusCode != http.StatusForbidden {
				t.Fatalf("%s %s %s (%v) = %d %s, want 403", staff.name, tc.method, tc.path, tc.body, res.StatusCode, body)
			}
			// The refusal a user may see is a Thai sentence with a next step (AU2), never English only.
			if strings.HasPrefix(tc.path, "/api/v2/ai/data-factory/graph/") && !strings.Contains(body, dataFactoryForbiddenText) {
				t.Fatalf("%s %s %s refusal = %s, want the Thai sentence", staff.name, tc.method, tc.path, body)
			}
		}
	}

	// GET /api/v2/ai/home keeps only caller-scoped knowledge counts and hides workspace devices from plain staff.
	readHome := func(cookie *http.Cookie) map[string]any {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/home", nil, cookie)
		body := readAllClose(t, res)
		var out map[string]any
		if res.StatusCode != http.StatusOK || json.Unmarshal(body, &out) != nil {
			t.Fatalf("GET /api/v2/ai/home = %d %s", res.StatusCode, body)
		}
		return out
	}
	// Linked devices are the phones paired with this desktop: two here, one with another workspace.
	for _, org := range []string{fixtureOrgID, fixtureOrgID, uuid.NewString()} {
		if err := rt.appendPairedDevice(t.Context(), pairedDeviceRecord{ID: uuid.NewString(), OrgID: org, Name: "iPhone", Platform: "ios"}); err != nil {
			t.Fatal(err)
		}
	}
	addFrontierTestUser(t, rt, fixtureOrgID, fixtureOrgName, "df-admin@test.local", "Admin-Pass-2026!", erpwire.Admin)
	adminCookie := loginUserForFrontier(t, client, ts.URL, "df-admin@test.local", "Admin-Pass-2026!")
	for _, who := range []struct {
		name   string
		cookie *http.Cookie
		want   any
	}{
		{"owner", ownerCookie, float64(2)},
		{"admin", adminCookie, float64(2)},
		{"employee", employeeCookie, nil},
		{"dept_requester", qaCookie, nil},
	} {
		edge, _ := readHome(who.cookie)["edge"].(map[string]any)
		if got, present := edge["linked_devices"]; got != who.want || !present {
			t.Fatalf("%s ai/home edge.linked_devices = %v (present %v), want %v", who.name, got, present, who.want)
		}
	}

	ownerHome := readHome(ownerCookie)
	empHome := readHome(employeeCookie)
	ownerDF, _ := ownerHome["data_factory"].(map[string]any)
	empDF, _ := empHome["data_factory"].(map[string]any)
	if ownerDF["documents"] != float64(15) {
		t.Fatalf("expected owner ai/home data_factory.documents=15, got %+v", ownerDF)
	}
	if empDF["documents"] != float64(14) {
		t.Fatalf("expected employee ai/home data_factory.documents=14 (excluding restricted article), got %+v", empDF)
	}
	empEdge, _ := empHome["edge"].(map[string]any)
	if empEdge["linked_devices"] != nil {
		t.Fatalf("expected plain employee ai/home edge.linked_devices nil, got %+v", empEdge)
	}
}

func TestDataFactoryRecordDropsPatientRows(t *testing.T) {
	t.Parallel()
	_, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: dfTempDir(t)})
	client := &http.Client{Timeout: 5 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/data-factory/command", map[string]any{
		"command": "record",
		"data": map[string]any{
			"dataset": "chat_message", "parser": "chat_text",
			"file": map[string]any{"name": "ward-chat.txt", "bytes": 120},
			"rows": []map[string]any{
				{"row": 1, "key": "c1", "raw": "09:00 Nida: Dispatched order", "cleaned": map[string]any{"sent_at": "2026-11-25T09:00:00+07:00", "author": "Nida", "text": "Dispatched order"}},
				{"row": 2, "key": "c2", "raw": "09:05 Nida: ผู้ป่วย HN 6612345/67 มาแล้ว", "cleaned": map[string]any{"sent_at": "2026-11-25T09:05:00+07:00", "author": "Nida", "text": "ผู้ป่วย HN 6612345/67 มาแล้ว"}},
			},
		},
	}, ownerCookie)
	body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"patient_data":1`) || !strings.Contains(string(body), `"raw":1`) {
		t.Fatalf("want 200 with one row kept and one held, got %d %s", res.StatusCode, body)
	}
	runs := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/data-factory/runs", nil, ownerCookie)
	if b := readAllClose(t, runs); strings.Contains(string(b), "6612345") {
		t.Fatal("held row was stored")
	}
}

func TestDataFactoryRecordServerDigestNeverTriggersPhiguard(t *testing.T) {
	t.Parallel()
	var badNano int64 = -1
	for i := int64(1); i <= 20000; i++ {
		sum := sha256.Sum256([]byte(fmt.Sprintf("chat_message:ward-chat.txt:1:%d", i)))
		if phiguard.ScreenRow(hex.EncodeToString(sum[:])) != nil {
			badNano = i
			break
		}
	}
	if badNano < 0 {
		t.Fatal("no server-generated sha256 digest tripped phiguard.ScreenRow")
	}
	_, ts := startBoundTestDaemon(t, daemonConfig{
		DataFactoryDir: dfTempDir(t),
		Now:            func() time.Time { return time.Unix(0, badNano) },
	})
	client := &http.Client{Timeout: 5 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/data-factory/command", map[string]any{
		"command": "record",
		"data": map[string]any{
			"dataset": "chat_message", "parser": "chat_text",
			"file": map[string]any{"name": "ward-chat.txt", "bytes": 60},
			"rows": []map[string]any{
				{"row": 1, "key": "c1", "raw": "09:00 Nida: Dispatched order", "cleaned": map[string]any{"sent_at": "2026-11-25T09:00:00+07:00", "author": "Nida", "text": "Dispatched order"}},
			},
		},
	}, ownerCookie)
	body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK || !strings.Contains(string(body), `"raw":1`) {
		t.Fatalf("server-generated sha256 must not trigger 422, got %d %s", res.StatusCode, body)
	}
	// A caller-supplied 64-byte sha256 carrying PHI must still be screened and refused with 422.
	phiRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/data-factory/command", map[string]any{
		"command": "record",
		"data": map[string]any{
			"dataset": "chat_message", "parser": "chat_text",
			"file": map[string]any{"name": "ward-chat.txt", "bytes": 60, "sha256": fmt.Sprintf("%-64s", "3109900123453")},
			"rows": []map[string]any{
				{"row": 1, "key": "c2", "raw": "09:05 Nida: Dispatched order", "cleaned": map[string]any{"sent_at": "2026-11-25T09:05:00+07:00", "author": "Nida", "text": "Dispatched order"}},
			},
		},
	}, ownerCookie)
	phiBody := string(readAllClose(t, phiRes))
	if phiRes.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(phiBody, `"patient_data_blocked"`) || strings.Contains(phiBody, "3109900123453") {
		t.Fatalf("caller-supplied PHI sha256 must return 422 without leaking ID, got %d %s", phiRes.StatusCode, phiBody)
	}
}
