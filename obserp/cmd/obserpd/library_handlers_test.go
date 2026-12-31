package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/erpcore"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

func seedLibraryUsers(t *testing.T, rt *daemonRuntime, ts *httptest.Server, client *http.Client) (ownerCookie, employeeCookie, accountantCookie *http.Cookie) {
	t.Helper()
	ownerCookie = loginFixtureDaemon(t, ts, client)
	passHash, err := nativeauth.HashPasswordArgon2id("Lib-Test-2026!")
	if err != nil {
		t.Fatal(err)
	}
	loginAs := func(email string, role erpwire.Role, perms []string) *http.Cookie {
		t.Helper()
		uid := uuid.NewString()
		rt.memAuth.AddUser(
			nativeauth.UserRecord{ID: uid, Email: email, EncryptedPass: passHash},
			fixtureMembership{UserID: uid, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: role, Permissions: perms},
			nil, nil,
		)
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
			"email": email, "password": "Lib-Test-2026!",
		}, nil)
		_ = readAllClose(t, res)
		if res.StatusCode != http.StatusOK || len(res.Cookies()) == 0 {
			t.Fatalf("login %s failed: status %d", email, res.StatusCode)
		}
		return res.Cookies()[0]
	}
	employeeCookie = loginAs("lib-emp@test.local", erpwire.Member, []string{"kb:read", "kb:ask", "dashboard:access"})
	accountantCookie = loginAs("lib-acc@test.local", erpwire.Accountant, []string{"kb:read", "kb:ask", "finance:access", "dashboard:access"})
	return ownerCookie, employeeCookie, accountantCookie
}

func TestLibraryCategoriesAndVectorCoverage(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: dfTempDir(t)})
	client := &http.Client{Timeout: 5 * time.Second}

	// Unauthenticated fails closed.
	unauth := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/categories", nil, nil)
	_ = unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", unauth.StatusCode)
	}

	ownerCookie, empCookie, _ := seedLibraryUsers(t, rt, ts, client)
	pubID := uuid.NewString()
	secID := uuid.NewString()
	voiceID := uuid.NewString()
	noteID := uuid.NewString()

	rt.memERP.mu.Lock()
	draftID := uuid.NewString()
	archivedID := uuid.NewString()
	rt.memERP.tables["kb_articles"] = []erpwire.Row{
		{
			"id": pubID, "org_id": fixtureOrgID, "title": "Annual Leave Policy", "body": "Employees get 10 days annual leave.",
			"category": "HR", "tags": []string{"leave"}, "status": "published", "confidentiality": "general",
			"updated_at": "2026-12-10T10:00:00Z",
		},
		{
			"id": secID, "org_id": fixtureOrgID, "title": "Accountant Closing Secret", "body": "Restricted ledger instructions.",
			"category": "Finance", "tags": []string{"close"}, "status": "published", "confidentiality": "internal",
			"audience_roles": []string{"accountant"}, "updated_at": "2026-12-10T11:00:00Z",
		},
		{
			"id": voiceID, "org_id": fixtureOrgID, "title": "Shift Handover Summary", "body": "Transcribed note with zero audio stored.",
			"category": "Ops", "tags": []string{"voice-kb"}, "status": "published", "confidentiality": "general",
			"updated_at": "2026-12-10T12:00:00Z",
		},
		{
			"id": draftID, "org_id": fixtureOrgID, "title": "Unpublished Draft SOP", "body": "Work in progress draft.",
			"category": "HR", "tags": []string{"draft"}, "status": "draft", "confidentiality": "general",
			"updated_at": "2026-12-10T13:00:00Z",
		},
		{
			"id": archivedID, "org_id": fixtureOrgID, "title": "Retired Legacy Policy", "body": "Archived policy no longer active.",
			"category": "HR", "tags": []string{"legacy"}, "status": "archived", "confidentiality": "general",
			"updated_at": "2026-12-10T14:00:00Z",
		},
	}
	rt.memERP.tables["knowledge_notes"] = []erpwire.Row{
		{
			"id": noteID, "org_id": fixtureOrgID, "slug": "onboarding-note", "title": "Onboarding Checklist",
			"body": "Setup workstation and badge.", "kind": "note", "visibility": "workspace", "updated_at": "2026-12-10T09:00:00Z",
		},
	}
	rt.memERP.tables["knowledge_chunks"] = []erpwire.Row{
		{
			"id": uuid.NewString(), "org_id": fixtureOrgID, "source_kind": "kb_article", "source_id": pubID,
			"ordinal": 0, "span_start": 0, "span_end": 35, "content": "Employees get 10 days annual leave.",
			"embedding_model": "nomic-embed-text", "created_at": "2026-12-10T10:05:00Z",
		},
	}
	rt.memERP.mu.Unlock()

	// Owner sees both public and accountant-restricted SOP articles (2 SOP total, 1 embedded -> 50%) plus voice_kb & erp_entities.
	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/categories", nil, ownerCookie)
	body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("owner categories failed %d: %s", res.StatusCode, body)
	}
	var ownerCats libraryCategoriesResponse
	if err := json.Unmarshal(body, &ownerCats); err != nil {
		t.Fatal(err)
	}
	byID := func(cats []libraryCategory, id string) *libraryCategory {
		for i := range cats {
			if cats[i].ID == id {
				return &cats[i]
			}
		}
		return nil
	}
	sop := byID(ownerCats.Categories, "sop_policies")
	if sop == nil || sop.TotalSources != 2 || sop.EmbeddedSources != 1 || sop.VectorCoveragePct != 50 {
		t.Fatalf("unexpected owner SOP category: %+v", sop)
	}
	if strings.Contains(string(body), draftID) || strings.Contains(string(body), archivedID) {
		t.Fatalf("draft or archived kb_articles must be excluded from library categories: %s", body)
	}
	voice := byID(ownerCats.Categories, "voice_kb")
	if voice == nil || voice.TotalSources != 1 {
		t.Fatalf("expected 1 voice_kb article, got %+v", voice)
	}
	erpCat := byID(ownerCats.Categories, "erp_entities")
	if erpCat == nil || len(erpCat.LockedSources) == 0 || erpCat.LockedSources[0].ID != "health_records" {
		t.Fatalf("expected locked health_records notice on erp_entities, got %+v", erpCat)
	}
	if !ownerCats.Summary.CanEditLinks {
		t.Fatalf("expected owner can_edit_links=true")
	}

	// Ordinary employee MUST NOT see restricted secID, so SOP total=1, embedded=1, coverage=100%, can_edit_links=false.
	empRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/categories", nil, empCookie)
	empBody := readAllClose(t, empRes)
	if empRes.StatusCode != http.StatusOK {
		t.Fatalf("employee categories failed %d: %s", empRes.StatusCode, empBody)
	}
	if strings.Contains(string(empBody), secID) || strings.Contains(string(empBody), "Accountant Closing Secret") {
		t.Fatalf("restricted article leaked to ordinary employee: %s", empBody)
	}
	var empCats libraryCategoriesResponse
	if err := json.Unmarshal(empBody, &empCats); err != nil {
		t.Fatal(err)
	}
	empSOP := byID(empCats.Categories, "sop_policies")
	if empSOP == nil || empSOP.TotalSources != 1 || empSOP.EmbeddedSources != 1 || empSOP.VectorCoveragePct != 100 {
		t.Fatalf("unexpected employee SOP category: %+v", empSOP)
	}
	if empCats.Summary.CanEditLinks {
		t.Fatalf("expected ordinary employee can_edit_links=false")
	}

	// Harness mode omits erp_entities shelf completely.
	rtH, tsH := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: dfTempDir(t), SurfaceMode: "harness"})
	ownerH := loginFixtureDaemon(t, tsH, client)
	_ = rtH
	hRes := doSameOriginReq(t, client, http.MethodGet, tsH.URL, "/api/v2/library/categories", nil, ownerH)
	hBody := readAllClose(t, hRes)
	var hCats libraryCategoriesResponse
	if err := json.Unmarshal(hBody, &hCats); err != nil {
		t.Fatal(err)
	}
	if byID(hCats.Categories, "erp_entities") != nil {
		t.Fatalf("harness mode must hide erp_entities category: %s", hBody)
	}
}

func TestLibraryGraphZeroLeakageAndEgo(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: dfTempDir(t)})
	client := &http.Client{Timeout: 5 * time.Second}
	ownerCookie, empCookie, accCookie := seedLibraryUsers(t, rt, ts, client)

	docA := uuid.NewString()
	docB := uuid.NewString()
	linkID := uuid.NewString()

	rt.memERP.mu.Lock()
	rt.memERP.tables["kb_articles"] = []erpwire.Row{
		{
			"id": docA, "org_id": fixtureOrgID, "title": "Public Doc A", "body": "General policy A",
			"category": "SOP", "status": "published", "confidentiality": "general", "updated_at": "2026-12-10T10:00:00Z",
		},
		{
			"id": docB, "org_id": fixtureOrgID, "title": "Restricted Doc B", "body": "Accountant only B",
			"category": "Finance", "status": "published", "confidentiality": "internal", "audience_roles": []string{"accountant"},
			"updated_at": "2026-12-10T11:00:00Z",
		},
	}
	rt.memERP.tables["knowledge_graph_links"] = []erpwire.Row{
		{
			"id": linkID, "org_id": fixtureOrgID,
			"src_kind": "kb_article", "src_id": docA,
			"dst_kind": "kb_article", "dst_id": docB,
			"relation": "references", "created_at": "2026-12-10T11:05:00Z",
		},
	}
	rt.memERP.mu.Unlock()

	fetchGraph := func(cookie *http.Cookie, qs string) libraryGraphResponse {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/graph"+qs, nil, cookie)
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("graph %s failed %d: %s", qs, res.StatusCode, body)
		}
		var g libraryGraphResponse
		if err := json.Unmarshal(body, &g); err != nil {
			t.Fatal(err)
		}
		return g
	}
	findNode := func(g libraryGraphResponse, id string) *libraryGraphNode {
		for i := range g.Nodes {
			if g.Nodes[i].ID == id {
				return &g.Nodes[i]
			}
		}
		return nil
	}

	// Owner & accountant see Doc A -> Doc B manual edge (Doc A degree = 2: belongs_to category + references Doc B).
	ownerG := fetchGraph(ownerCookie, "")
	if findNode(ownerG, "kb_article:"+docB) == nil {
		t.Fatalf("owner should see Restricted Doc B in graph")
	}
	if n := findNode(ownerG, "kb_article:"+docA); n == nil || n.Degree != 2 {
		t.Fatalf("expected owner Doc A degree=2, got %+v", n)
	}
	accG := fetchGraph(accCookie, "?ego_id="+docA)
	if accG.Mode != "ego" || findNode(accG, "kb_article:"+docB) == nil {
		t.Fatalf("accountant ego graph should include Restricted Doc B: %+v", accG)
	}

	// Ordinary employee MUST NOT see Doc B OR the A->B edge, AND Doc A's degree MUST be 1 (only category belongs_to)!
	empG := fetchGraph(empCookie, "")
	if findNode(empG, "kb_article:"+docB) != nil {
		t.Fatalf("restricted Doc B leaked into employee graph")
	}
	for _, e := range empG.Edges {
		if e.Src == "kb_article:"+docB || e.Dst == "kb_article:"+docB || e.ID == linkID {
			t.Fatalf("restricted edge leaked to employee: %+v", e)
		}
	}
	if n := findNode(empG, "kb_article:"+docA); n == nil || n.Degree != 1 {
		t.Fatalf("employee Doc A degree must exclude hidden edge (want 1), got %+v", n)
	}

	// Category filter works and stays bounded.
	catG := fetchGraph(empCookie, "?category=sop_policies&limit=50")
	if catG.Mode != "category" || len(catG.Nodes) > 50 {
		t.Fatalf("unexpected category graph: mode=%s nodes=%d", catG.Mode, len(catG.Nodes))
	}
}

func TestLibraryGraphDetailRoundTripByBranch(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir(), DataFactoryDir: dfTempDir(t)})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	article, east, west := uuid.NewString(), uuid.NewString(), uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["kb_articles"] = []erpwire.Row{
		{"id": article, "org_id": fixtureOrgID, "status": "published", "confidentiality": "general", "title": "Shared guide", "body": "Shared summary"},
	}
	rt.memERP.tables["notes"] = []erpwire.Row{
		{"id": east, "org_id": fixtureOrgID, "title": "East guide", "body": "East summary"},
		{"id": west, "org_id": fixtureOrgID, "title": "West guide", "body": "West summary"},
	}
	rt.memERP.tables["knowledge_document_acls"] = []erpwire.Row{
		{"org_id": fixtureOrgID, "source_kind": "note", "source_id": east, "visibility": "module_scoped", "allowed_modules": []string{"notes"}, "site_codes": []string{"00001"}},
		{"org_id": fixtureOrgID, "source_kind": "note", "source_id": west, "visibility": "module_scoped", "allowed_modules": []string{"notes"}, "site_codes": []string{"00002"}},
	}
	rt.memERP.mu.Unlock()

	get := func(site, path string, want int) []byte {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, ts.URL+"/api/v2/library/"+path, nil)
		req.AddCookie(cookie)
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("X-Obserp-Operating-Org", fixtureOrgID)
		req.Header.Set("X-Obserp-Operating-Site", site)
		w := httptest.NewRecorder()
		rt.server.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("site %s GET %s returned %d, want %d", site, path, w.Code, want)
		}
		return w.Body.Bytes()
	}
	for _, tc := range []struct{ site, visible, hidden string }{{"00001", east, west}, {"00002", west, east}} {
		res := doSameOriginReqWithOrg(t, client, http.MethodPut, ts.URL, "/api/v2/workspace/branches/current", map[string]any{"site_code": tc.site}, cookie)
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Fatalf("select site %s: %d", tc.site, res.StatusCode)
		}
		var graph libraryGraphResponse
		raw := get(tc.site, "graph", http.StatusOK)
		if err := json.Unmarshal(raw, &graph); err != nil || strings.Contains(string(raw), tc.hidden) {
			t.Fatalf("invalid or out-of-scope graph for %s: %v", tc.site, err)
		}
		seen := map[string]bool{}
		for _, n := range graph.Nodes {
			if n.SourceID != article && n.SourceID != tc.visible {
				continue
			}
			var detail libraryNodeDetailResponse
			if err := json.Unmarshal(get(tc.site, "node?kind="+n.Kind+"&id="+n.SourceID, http.StatusOK), &detail); err != nil {
				t.Fatal(err)
			}
			d := detail.Node
			if d.ID != n.ID || d.Kind != n.Kind || d.SourceID != n.SourceID || d.Title != n.Label || d.Summary != n.Summary {
				t.Fatalf("graph/detail mismatch for %s on %s", n.ID, tc.site)
			}
			seen[n.ID] = true
		}
		if !seen["kb_article:"+article] || !seen["knowledge_note:"+tc.visible] {
			t.Fatalf("expected shared article and selected site note on %s", tc.site)
		}
		const node = "node?kind=knowledge_note&id="
		if string(get(tc.site, node+tc.hidden, http.StatusNotFound)) != string(get(tc.site, node+uuid.NewString(), http.StatusNotFound)) {
			t.Fatal("unavailable and unknown detail must be indistinguishable")
		}
	}
	get("00001", "node?kind=knowledge_note&id="+east, http.StatusConflict)
}

func TestLibraryNodeDetailAndManualLinks(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: dfTempDir(t)})
	client := &http.Client{Timeout: 5 * time.Second}
	ownerCookie, empCookie, _ := seedLibraryUsers(t, rt, ts, client)

	docA := uuid.NewString()
	docB := uuid.NewString()
	docSecret := uuid.NewString()

	rt.memERP.mu.Lock()
	rt.memERP.tables["kb_articles"] = []erpwire.Row{
		{
			"id": docA, "org_id": fixtureOrgID, "title": "Leave Policy Guide", "body": "Annual leave request procedure.",
			"category": "HR", "status": "published", "confidentiality": "general", "updated_at": "2026-12-10T10:00:00Z",
		},
		{
			"id": docB, "org_id": fixtureOrgID, "title": "Leave Approval Workflow", "body": "Managers approve leave requests.",
			"category": "HR", "status": "published", "confidentiality": "general", "updated_at": "2026-12-10T10:30:00Z",
		},
		{
			"id": docSecret, "org_id": fixtureOrgID, "title": "Executive Audit Secret", "body": "Restricted audit notes.",
			"category": "Finance", "status": "published", "confidentiality": "internal", "audience_roles": []string{"accountant"},
			"updated_at": "2026-12-10T11:00:00Z",
		},
	}
	rt.memERP.tables["knowledge_chunks"] = []erpwire.Row{
		{
			"id": uuid.NewString(), "org_id": fixtureOrgID, "source_kind": "kb_article", "source_id": docA,
			"ordinal": 0, "span_start": 0, "span_end": 31, "title": "Leave Policy Guide",
			"content": "Annual leave request procedure.", "embedding_model": "nomic-embed-text", "created_at": "2026-12-10T10:01:00Z",
		},
		{
			"id": uuid.NewString(), "org_id": fixtureOrgID, "source_kind": "kb_article", "source_id": docB,
			"ordinal": 0, "span_start": 0, "span_end": 32, "title": "Leave Approval Workflow",
			"content": "Managers approve leave requests.", "embedding_model": "nomic-embed-text", "created_at": "2026-12-10T10:31:00Z",
		},
	}
	rt.memERP.mu.Unlock()

	// Employee cannot create manual links (403).
	forbRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/library/links", map[string]any{
		"src_kind": "kb_article", "src_id": docA, "dst_kind": "kb_article", "dst_id": docB, "relation": "references",
	}, empCookie)
	_ = readAllClose(t, forbRes)
	if forbRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for employee link creation, got %d", forbRes.StatusCode)
	}

	// Self-link rejected (400).
	selfRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/library/links", map[string]any{
		"src_kind": "kb_article", "src_id": docA, "dst_kind": "kb_article", "dst_id": docA, "relation": "related",
	}, ownerCookie)
	_ = readAllClose(t, selfRes)
	if selfRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for self-link, got %d", selfRes.StatusCode)
	}

	// Owner creates manual link A -> B (201).
	createRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/library/links", map[string]any{
		"src_kind": "kb_article", "src_id": docA, "dst_kind": "kb_article", "dst_id": docB, "relation": "references",
	}, ownerCookie)
	createBody := readAllClose(t, createRes)
	if createRes.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 creating link, got %d: %s", createRes.StatusCode, createBody)
	}
	var created struct {
		Link struct {
			ID string `json:"id"`
		} `json:"link"`
	}
	if err := json.Unmarshal(createBody, &created); err != nil || created.Link.ID == "" {
		t.Fatalf("invalid create link response: %s", createBody)
	}

	// Duplicate POST /api/v2/library/links returns 409 Conflict (not 500 or duplicate row).
	dupRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/library/links", map[string]any{
		"src_kind": "kb_article", "src_id": docA, "dst_kind": "kb_article", "dst_id": docB, "relation": "references",
	}, ownerCookie)
	dupBody := readAllClose(t, dupRes)
	if dupRes.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 for duplicate link, got %d: %s", dupRes.StatusCode, dupBody)
	}

	// GET /api/v2/library/node returns chunks, outgoing link, and on-demand top-5 vector neighbors.
	nodeRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/node?kind=kb_article&id="+docA, nil, ownerCookie)
	nodeBody := readAllClose(t, nodeRes)
	if nodeRes.StatusCode != http.StatusOK {
		t.Fatalf("node detail failed %d: %s", nodeRes.StatusCode, nodeBody)
	}
	var detail libraryNodeDetailResponse
	if err := json.Unmarshal(nodeBody, &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Chunks) != 1 || detail.Chunks[0].Status != "embedded" || detail.Chunks[0].EmbeddingModel != "nomic-embed-text" {
		t.Fatalf("unexpected chunks: %+v", detail.Chunks)
	}
	if len(detail.Outgoing) != 1 || detail.Outgoing[0].SourceID != docB || detail.Outgoing[0].Relation != "references" {
		t.Fatalf("unexpected outgoing links: %+v", detail.Outgoing)
	}
	if len(detail.VectorNeighbors) == 0 || detail.VectorNeighbors[0].SourceID != docB {
		t.Fatalf("expected docB in on-demand vector neighbors, got %+v", detail.VectorNeighbors)
	}

	// Employee cannot inspect restricted docSecret (404, zero leakage).
	secNodeRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/node?kind=kb_article&id="+docSecret, nil, empCookie)
	_ = readAllClose(t, secNodeRes)
	if secNodeRes.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for hidden node, got %d", secNodeRes.StatusCode)
	}

	// Owner deletes the manual link (200).
	delRes := doSameOriginReq(t, client, http.MethodDelete, ts.URL, "/api/v2/library/links?id="+created.Link.ID, nil, ownerCookie)
	_ = readAllClose(t, delRes)
	if delRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 deleting link, got %d", delRes.StatusCode)
	}
}

func TestLibraryNodeVectorNeighborsZeroSharedWords(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: dfTempDir(t)})
	client := &http.Client{Timeout: 30 * time.Second}
	ownerCookie, _, _ := seedLibraryUsers(t, rt, ts, client)

	docSrc := uuid.NewString()
	docSemantic := uuid.NewString()
	docLexicalOnly := uuid.NewString()

	vecA := make([]float32, 32)
	vecA[0], vecA[1] = 1.0, 0.2
	vecSimilar := make([]float32, 32)
	vecSimilar[0], vecSimilar[1] = 0.98, 0.21
	vecOrthogonal := make([]float32, 32)
	vecOrthogonal[7] = 1.0

	rt.memERP.mu.Lock()
	rt.memERP.tables["kb_articles"] = []erpwire.Row{
		{
			"id": docSrc, "org_id": fixtureOrgID, "title": "Quantum Flux Calibration", "body": "Cryogenic coil stability handbook.",
			"category": "Ops", "status": "published", "confidentiality": "general", "updated_at": "2026-12-10T10:00:00Z",
		},
		{
			"id": docSemantic, "org_id": fixtureOrgID, "title": "คู่มือเบิกค่าเดินทาง", "body": "แนบใบเสร็จรับเงินภายในเจ็ดวันทำการ",
			"category": "HR", "status": "published", "confidentiality": "general", "updated_at": "2026-12-10T10:05:00Z",
		},
		{
			"id": docLexicalOnly, "org_id": fixtureOrgID, "title": "Quantum Flux Archive", "body": "Quantum flux unrelated archive entry.",
			"category": "Ops", "status": "published", "confidentiality": "general", "updated_at": "2026-12-10T10:10:00Z",
		},
	}
	rt.memERP.tables["knowledge_chunks"] = []erpwire.Row{
		{
			"id": uuid.NewString(), "org_id": fixtureOrgID, "source_kind": "kb_article", "source_id": docSrc,
			"ordinal": 0, "span_start": 0, "span_end": 34, "title": "Quantum Flux Calibration",
			"content": "Cryogenic coil stability handbook.", "embedding_model": "nomic-embed-text",
			"embedding": vecA, "created_at": "2026-12-10T10:01:00Z",
		},
		{
			"id": uuid.NewString(), "org_id": fixtureOrgID, "source_kind": "kb_article", "source_id": docSemantic,
			"ordinal": 0, "span_start": 0, "span_end": 34, "title": "คู่มือเบิกค่าเดินทาง",
			"content": "แนบใบเสร็จรับเงินภายในเจ็ดวันทำการ", "embedding_model": "nomic-embed-text",
			"embedding": vecSimilar, "created_at": "2026-12-10T10:06:00Z",
		},
		{
			"id": uuid.NewString(), "org_id": fixtureOrgID, "source_kind": "kb_article", "source_id": docLexicalOnly,
			"ordinal": 0, "span_start": 0, "span_end": 37, "title": "Quantum Flux Archive",
			"content": "Quantum flux unrelated archive entry.", "embedding_model": "nomic-embed-text",
			"embedding": vecOrthogonal, "created_at": "2026-12-10T10:11:00Z",
		},
	}
	rt.memERP.mu.Unlock()

	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/node?kind=kb_article&id="+docSrc, nil, ownerCookie)
	body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("node detail failed %d: %s", res.StatusCode, body)
	}
	var detail libraryNodeDetailResponse
	if err := json.Unmarshal(body, &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.VectorNeighbors) == 0 || detail.VectorNeighbors[0].SourceID != docSemantic {
		t.Fatalf("expected zero-shared-word vector neighbor %s ranked first, got %+v", docSemantic, detail.VectorNeighbors)
	}
}

type libraryNeighborInterceptStore struct {
	erpwire.Store
	readCalls           atomic.Int32
	neighborReadTxNum   atomic.Int32
	neighborHadDeadline atomic.Bool
	onKnowledgeSearch   func(ctx context.Context, args erpwire.Row) (json.RawMessage, error)
}

func (s *libraryNeighborInterceptStore) Read(ctx context.Context, actor erpwire.Actor, fn func(erpwire.ReadTx) error) error {
	txNum := s.readCalls.Add(1)
	return s.Store.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		return fn(&libraryNeighborInterceptTx{ReadTx: tx, store: s, txNum: txNum})
	})
}

type libraryNeighborInterceptTx struct {
	erpwire.ReadTx
	store *libraryNeighborInterceptStore
	txNum int32
}

func (tx *libraryNeighborInterceptTx) ReadRPC(ctx context.Context, name string, args erpwire.Row) (json.RawMessage, error) {
	if name == "knowledge_search" {
		tx.store.neighborReadTxNum.CompareAndSwap(0, tx.txNum)
		if _, ok := ctx.Deadline(); ok {
			tx.store.neighborHadDeadline.Store(true)
		}
		if tx.store.onKnowledgeSearch != nil {
			return tx.store.onKnowledgeSearch(ctx, args)
		}
	}
	return tx.ReadTx.ReadRPC(ctx, name, args)
}

func TestLibraryNodeNeighborTimeoutAndErrorGraceful(t *testing.T) {
	prevTimeout := libraryNodeNeighborTimeout
	libraryNodeNeighborTimeout = 80 * time.Millisecond
	t.Cleanup(func() { libraryNodeNeighborTimeout = prevTimeout })

	seedNode := func(t *testing.T, rt *daemonRuntime) (docSrc, docTarget string) {
		t.Helper()
		docSrc = uuid.NewString()
		docTarget = uuid.NewString()
		vec := make([]float32, 32)
		vec[0] = 1.0
		rt.memERP.mu.Lock()
		rt.memERP.tables["kb_articles"] = []erpwire.Row{
			{
				"id": docSrc, "org_id": fixtureOrgID, "title": "Warehouse Safety SOP", "body": "Wear protective gear.",
				"category": "Ops", "status": "published", "confidentiality": "general", "updated_at": "2026-12-10T10:00:00Z",
			},
			{
				"id": docTarget, "org_id": fixtureOrgID, "title": "Incident Escalation Guide", "body": "Notify supervisor.",
				"category": "Ops", "status": "published", "confidentiality": "general", "updated_at": "2026-12-10T10:05:00Z",
			},
		}
		rt.memERP.tables["knowledge_chunks"] = []erpwire.Row{
			{
				"id": uuid.NewString(), "org_id": fixtureOrgID, "source_kind": "kb_article", "source_id": docSrc,
				"ordinal": 0, "span_start": 0, "span_end": 21, "title": "Warehouse Safety SOP",
				"content": "Wear protective gear.", "embedding_model": "nomic-embed-text",
				"embedding": vec, "created_at": "2026-12-10T10:01:00Z",
			},
		}
		rt.memERP.tables["knowledge_graph_links"] = []erpwire.Row{
			{
				"id": uuid.NewString(), "org_id": fixtureOrgID, "src_kind": "kb_article", "src_id": docSrc,
				"dst_kind": "kb_article", "dst_id": docTarget, "relation": "references", "created_at": "2026-12-10T10:02:00Z",
			},
		}
		rt.memERP.mu.Unlock()
		return docSrc, docTarget
	}

	t.Run("timeout_returns_200_fast_with_empty_neighbors", func(t *testing.T) {
		rt, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: dfTempDir(t)})
		client := &http.Client{Timeout: 5 * time.Second}
		ownerCookie, _, _ := seedLibraryUsers(t, rt, ts, client)
		docSrc, docTarget := seedNode(t, rt)

		intercept := &libraryNeighborInterceptStore{
			Store: rt.erpStore,
			onKnowledgeSearch: func(ctx context.Context, _ erpwire.Row) (json.RawMessage, error) {
				<-ctx.Done()
				return nil, ctx.Err()
			},
		}
		rt.erpStore = intercept

		start := time.Now()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/node?kind=kb_article&id="+docSrc, nil, ownerCookie)
		elapsed := time.Since(start)
		body := readAllClose(t, res)

		if res.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK when neighbor RPC times out, got %d: %s", res.StatusCode, body)
		}
		if elapsed > 1500*time.Millisecond {
			t.Fatalf("expected bounded fast response (~80ms), took %v", elapsed)
		}
		if intercept.neighborReadTxNum.Load() < 2 {
			t.Fatalf("expected knowledge_search in isolated Read tx (>=2), got tx #%d", intercept.neighborReadTxNum.Load())
		}
		if !intercept.neighborHadDeadline.Load() {
			t.Fatalf("expected knowledge_search context to have a bounded deadline")
		}
		if !strings.Contains(string(body), `"vector_neighbors":[]`) {
			t.Fatalf("expected non-nil empty vector_neighbors array in JSON, got: %s", body)
		}
		var detail libraryNodeDetailResponse
		if err := json.Unmarshal(body, &detail); err != nil {
			t.Fatal(err)
		}
		if detail.Node.SourceID != docSrc || detail.Node.Title != "Warehouse Safety SOP" {
			t.Fatalf("unexpected node detail: %+v", detail.Node)
		}
		if len(detail.Chunks) != 1 {
			t.Fatalf("expected 1 chunk, got %d", len(detail.Chunks))
		}
		if len(detail.Outgoing) != 1 || detail.Outgoing[0].SourceID != docTarget {
			t.Fatalf("expected 1 outgoing link to %s, got %+v", docTarget, detail.Outgoing)
		}
		if detail.VectorNeighbors == nil || len(detail.VectorNeighbors) != 0 {
			t.Fatalf("expected empty non-nil VectorNeighbors, got %+v", detail.VectorNeighbors)
		}
	})

	t.Run("rpc_error_returns_200_with_empty_neighbors", func(t *testing.T) {
		rt, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: dfTempDir(t)})
		client := &http.Client{Timeout: 5 * time.Second}
		ownerCookie, _, _ := seedLibraryUsers(t, rt, ts, client)
		docSrc, docTarget := seedNode(t, rt)

		intercept := &libraryNeighborInterceptStore{
			Store: rt.erpStore,
			onKnowledgeSearch: func(_ context.Context, _ erpwire.Row) (json.RawMessage, error) {
				return nil, errors.New("simulated pgvector error")
			},
		}
		rt.erpStore = intercept

		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/node?kind=kb_article&id="+docSrc, nil, ownerCookie)
		body := readAllClose(t, res)

		if res.StatusCode != http.StatusOK {
			t.Fatalf("expected 200 OK when neighbor RPC errors, got %d: %s", res.StatusCode, body)
		}
		if intercept.neighborReadTxNum.Load() < 2 {
			t.Fatalf("expected knowledge_search in isolated Read tx (>=2), got tx #%d", intercept.neighborReadTxNum.Load())
		}
		if !strings.Contains(string(body), `"vector_neighbors":[]`) {
			t.Fatalf("expected non-nil empty vector_neighbors array in JSON, got: %s", body)
		}
		var detail libraryNodeDetailResponse
		if err := json.Unmarshal(body, &detail); err != nil {
			t.Fatal(err)
		}
		if detail.Node.SourceID != docSrc || len(detail.Chunks) != 1 || len(detail.Outgoing) != 1 || detail.Outgoing[0].SourceID != docTarget {
			t.Fatalf("expected intact node/chunks/outgoing on RPC error, got %+v", detail)
		}
		if detail.VectorNeighbors == nil || len(detail.VectorNeighbors) != 0 {
			t.Fatalf("expected empty non-nil VectorNeighbors, got %+v", detail.VectorNeighbors)
		}
	})
}

func TestLibraryGraphPrioritizesManualLinksUnderCap(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataFactoryDir: dfTempDir(t)})
	client := &http.Client{Timeout: 30 * time.Second}
	ownerCookie, _, _ := seedLibraryUsers(t, rt, ts, client)

	deptID := uuid.NewString()
	articles := make([]erpwire.Row, 0, 120)
	articleIDs := make([]string, 0, 120)
	for i := 0; i < 120; i++ {
		id := uuid.NewString()
		articleIDs = append(articleIDs, id)
		// Group every 5 articles under 2 tags so structural belongs_to (120) + owned_by (120) + shared_tag (~192) > 400 edges.
		tags := []string{
			fmt.Sprintf("grp-a-%d", i/5),
			fmt.Sprintf("grp-b-%d", (i+2)/5),
			fmt.Sprintf("grp-c-%d", i%30),
		}
		articles = append(articles, erpwire.Row{
			"id": id, "org_id": fixtureOrgID, "title": fmt.Sprintf("Dense SOP %03d", i),
			"body": "Dense graph node", "category": "SOP", "tags": tags, "status": "published",
			"confidentiality": "general", "department_id": deptID,
			"updated_at": fmt.Sprintf("2026-12-10T10:%02d:00Z", i%60),
		})
	}
	notes := make([]erpwire.Row, 0, 18)
	noteIDs := make([]string, 0, 18)
	for i := 0; i < 18; i++ {
		nid := uuid.NewString()
		noteIDs = append(noteIDs, nid)
		notes = append(notes, erpwire.Row{
			"id": nid, "org_id": fixtureOrgID, "slug": fmt.Sprintf("dense-note-%02d", i),
			"title": fmt.Sprintf("Dense Note %02d", i), "body": "Dense note", "kind": "note",
			"visibility": "workspace", "updated_at": "2026-12-10T12:00:00Z",
		})
	}
	noteLinks := make([]erpwire.Row, 0, 18*17)
	var noteLinkID string
	for i := 0; i < len(noteIDs); i++ {
		for j := 0; j < len(noteIDs); j++ {
			if i == j {
				continue
			}
			id := uuid.NewString()
			if noteLinkID == "" {
				noteLinkID = id
			}
			noteLinks = append(noteLinks, erpwire.Row{
				"id": id, "org_id": fixtureOrgID, "source_note_id": noteIDs[i],
				"target_kind": "note", "target_id": noteIDs[j], "display_label": "link",
				"created_at": "2026-12-10T12:02:00Z",
			})
		}
	}
	manualID := uuid.NewString()

	rt.memERP.mu.Lock()
	rt.memERP.tables["org_departments"] = []erpwire.Row{
		{"id": deptID, "org_id": fixtureOrgID, "name": "Operations", "created_at": "2026-12-01T00:00:00Z"},
	}
	rt.memERP.tables["kb_articles"] = articles
	rt.memERP.tables["knowledge_notes"] = notes
	rt.memERP.tables["knowledge_note_links"] = noteLinks
	rt.memERP.tables["knowledge_graph_links"] = []erpwire.Row{
		{"id": manualID, "org_id": fixtureOrgID, "src_kind": "kb_article", "src_id": articleIDs[0], "dst_kind": "kb_article", "dst_id": articleIDs[1], "relation": "supersedes", "created_at": "2026-12-10T12:03:00Z"},
	}
	rt.memERP.mu.Unlock()

	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/graph", nil, ownerCookie)
	body := readAllClose(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("dense graph failed %d: %s", res.StatusCode, body)
	}
	var g libraryGraphResponse
	if err := json.Unmarshal(body, &g); err != nil {
		t.Fatal(err)
	}
	if len(g.Edges) != 400 {
		t.Fatalf("expected dense graph to hit 400-edge cap, got %d edges", len(g.Edges))
	}
	var sawManual, sawNoteLink bool
	for _, e := range g.Edges {
		if e.ID == manualID && e.Manual {
			sawManual = true
		}
		if e.ID == noteLinkID {
			sawNoteLink = true
		}
	}
	if !sawManual || !sawNoteLink {
		t.Fatalf("expected manual link (%v) and note link (%v) preserved ahead of structural edges at 400-edge cap", sawManual, sawNoteLink)
	}
}

func TestLibraryHelpers(t *testing.T) {
	t.Parallel()
	// erpcore decodes jsonb_build_object real[] rows with UseNumber() as []any of json.Number.
	raw := []any{json.Number("0.5"), json.Number("-0.25"), float64(1.0), float32(0.125)}
	got := parseFloat32Slice(raw)
	if len(got) != 4 || got[0] != 0.5 || got[1] != -0.25 || got[2] != 1.0 || got[3] != 0.125 {
		t.Fatalf("unexpected parseFloat32Slice result: %+v", got)
	}
	if !isPGUniqueViolation(&erpcore.DatabaseError{State: "23505"}) {
		t.Fatalf("expected SQLSTATE 23505 to be recognized as unique violation")
	}
	if isPGUniqueViolation(&erpcore.DatabaseError{State: "42501"}) {
		t.Fatalf("expected SQLSTATE 42501 not to be recognized as unique violation")
	}
}

// TestLibraryPostgresRLSProof runs against a real migrated PostgreSQL cluster when
// OBSERP_PG_BIN and OBSERP_NATIVE_TEST_BUNDLE are set: verifies DB guardrails, FK indexes,
// domain coverage, zero-leakage RLS on public.knowledge_graph_links, and live /api/v2/library/* HTTP calls.
func TestLibraryPostgresRLSProof(t *testing.T) {
	t.Parallel()
	bundleDir := os.Getenv("OBSERP_NATIVE_TEST_BUNDLE")
	if os.Getenv("OBSERP_PG_BIN") == "" || bundleDir == "" {
		t.Skip("set OBSERP_PG_BIN and OBSERP_NATIVE_TEST_BUNDLE to run the Library PostgreSQL RLS proof")
	}
	layout, err := bundle.Discover(bundleDir)
	if err != nil || layout.Postgres == "" {
		t.Skipf("bundle %q lacks portable Postgres: %v", bundleDir, err)
	}
	tdb := useTestDatabase(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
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

	// 1. Verify schema audit invariants directly on the migrated DB.
	repoRoot := filepath.Clean(filepath.Join("..", "..", ".."))
	readSQL := func(rel string) string {
		b, rErr := os.ReadFile(filepath.Join(repoRoot, rel))
		if rErr != nil {
			t.Fatalf("read %s: %v", rel, rErr)
		}
		return string(b)
	}
	auditConn, err := admin.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer auditConn.Release()
	for _, rel := range []string{"db/audit/rls.sql", "db/audit/guardrails.sql", "db/audit/domains.sql", "db/audit/catalog.sql"} {
		if _, err := auditConn.Exec(ctx, readSQL(rel)); err != nil {
			t.Fatalf("load audit view %s: %v", rel, err)
		}
	}
	checkZero := func(label, q string) {
		t.Helper()
		var n int
		var detail string
		if err := auditConn.QueryRow(ctx, q).Scan(&n, &detail); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if n != 0 {
			t.Fatalf("%s failed (%d): %s", label, n, detail)
		}
	}
	checkZero("rls_gaps", `SELECT count(*)::int, coalesce(string_agg(relation_name||':'||gap, '; '), '') FROM schema_audit_rls_gaps`)
	checkZero("guardrail_gaps", `SELECT count(*)::int, coalesce(string_agg(relation_name||':'||gap, '; '), '') FROM schema_audit_guardrail_gaps`)
	checkZero("fk_indexes", `SELECT count(*)::int, coalesce(string_agg(table_name||':'||constraint_name, '; '), '') FROM schema_audit_foreign_keys WHERE cardinality(supporting_indexes) = 0`)
	checkZero("table_domains", `SELECT count(*)::int, coalesce(string_agg(c.relname, ', '), '') FROM pg_class c JOIN pg_namespace ns ON ns.oid = c.relnamespace WHERE ns.nspname = 'public' AND c.relkind IN ('r','p') AND NOT EXISTS (SELECT 1 FROM schema_audit_domains d WHERE d.table_name = c.relname)`)

	// 2. Verify zero-leakage RLS directly in Postgres for public.knowledge_graph_links AND live HTTP /api/v2/library/*.
	orgA, orgB := uuid.NewString(), uuid.NewString()
	ownerA, staffA, accA, ownerB := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()
	deptA := uuid.NewString()
	docA, docB, docC, docDraft := uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()

	password := "Lib-PG-Proof-2026!"
	passHash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatal(err)
	}
	exec(`INSERT INTO auth.users(id, email, encrypted_password, email_confirmed_at, raw_user_meta_data) VALUES
		($1,'o1@t.invalid',$5,now(),'{"segment":"business"}'::jsonb),
		($2,'s1@t.invalid',$5,now(),'{"segment":"business"}'::jsonb),
		($3,'a1@t.invalid',$5,now(),'{"segment":"business"}'::jsonb),
		($4,'o2@t.invalid',$5,now(),'{"segment":"business"}'::jsonb)`, ownerA, staffA, accA, ownerB, passHash)
	exec(`INSERT INTO public.organizations(id, name, slug) VALUES ($1,'LibOrgA',$3),($2,'LibOrgB',$4)`, orgA, orgB, "lib-org-a-"+orgA[:8], "lib-org-b-"+orgB[:8])
	exec(`INSERT INTO public.memberships(org_id, user_id, role) VALUES ($1,$2,'owner'),($1,$3,'member'),($1,$4,'accountant'),($5,$6,'owner')`, orgA, ownerA, staffA, accA, orgB, ownerB)
	exec(`INSERT INTO public.org_departments(id, org_id, name) VALUES ($1,$2,'Engineering')`, deptA, orgA)
	// docA and docC share ZERO words in title/body; docDraft is draft and must be excluded from Library.
	exec(`INSERT INTO public.kb_articles(id, org_id, title, body, category, status, confidentiality, audience_roles, department_id) VALUES
		($1,$5,'Quantum Flux Manual','Cryogenic coil alignment procedure','SOP','published','general','{}',$6),
		($2,$5,'Restricted Doc B','Accountant-only ledger close procedure','Finance','published','internal','{accountant}',NULL),
		($3,$5,'คู่มือเบิกค่าเดินทาง','แนบใบเสร็จรับเงินภายในเจ็ดวันทำการ','HR','published','general','{}',NULL),
		($4,$5,'Unpublished Draft Policy','Internal draft not published yet','SOP','draft','general','{}',$6)`, docA, docB, docC, docDraft, orgA, deptA)

	// Seed matching pgvector embeddings on docA & docC so cosine similarity connects them despite zero shared words.
	vecSim := make([]float32, 32)
	vecSim[0], vecSim[1] = 1.0, 0.15
	exec(`INSERT INTO public.knowledge_chunks(org_id, source_kind, source_id, source_sha256, ordinal, span_start, span_end, embedding, embedding_model)
		SELECT a.org_id, 'kb_article', a.id, encode(sha256(convert_to(s.body, 'UTF8')), 'hex'), 0, 0, char_length(s.body), $3::real[], 'nomic-embed-text'
		FROM public.kb_articles a
		CROSS JOIN LATERAL private.knowledge_source('kb_article', a.id) s
		WHERE a.org_id = $1 AND a.id IN ($2::uuid, $4::uuid)`, orgA, docA, vecSim, docC)

	asUser := func(uid string, fn func(tx pgx.Tx)) {
		t.Helper()
		tx, tErr := admin.Begin(ctx)
		if tErr != nil {
			t.Fatal(tErr)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		claims := fmt.Sprintf(`{"role":"authenticated","aal":"aal1","sub":%q}`, uid)
		if _, err := tx.Exec(ctx, `SELECT set_config('request.jwt.claims', $1, true)`, claims); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE authenticated`); err != nil {
			t.Fatal(err)
		}
		fn(tx)
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}

	// Owner inserts Public Doc A -> Restricted Doc B edge.
	asUser(ownerA, func(tx pgx.Tx) {
		if _, err := tx.Exec(ctx, `INSERT INTO public.knowledge_graph_links(org_id, src_kind, src_id, dst_kind, dst_id, relation) VALUES ($1,'kb_article',$2,'kb_article',$3,'references')`, orgA, docA, docB); err != nil {
			t.Fatalf("owner insert link: %v", err)
		}
	})

	// Ordinary staff MUST see 0 edges AND degree 0 on Doc A, and cannot insert a link.
	asUser(staffA, func(tx pgx.Tx) {
		var cnt int
		if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM public.knowledge_graph_links WHERE org_id = $1`, orgA).Scan(&cnt); err != nil || cnt != 0 {
			t.Fatalf("staff edge count want 0, got %d (err=%v)", cnt, err)
		}
		var deg int
		if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM public.knowledge_graph_links WHERE src_id = $1 OR dst_id = $1`, docA).Scan(&deg); err != nil || deg != 0 {
			t.Fatalf("staff Doc A degree want 0, got %d (err=%v)", deg, err)
		}
		var healthVis bool
		if err := tx.QueryRow(ctx, `SELECT private.knowledge_source_visible('health_record', $1)`, docA).Scan(&healthVis); err != nil || healthVis {
			t.Fatalf("health_record must never be visible: %v (err=%v)", healthVis, err)
		}
	})

	// Accountant (authorized role) sees the Doc A -> Doc B edge (count = 1).
	asUser(accA, func(tx pgx.Tx) {
		var cnt int
		if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM public.knowledge_graph_links WHERE org_id = $1`, orgA).Scan(&cnt); err != nil || cnt != 1 {
			t.Fatalf("accountant edge count want 1, got %d (err=%v)", cnt, err)
		}
	})

	// Cross-org owner sees 0 edges.
	asUser(ownerB, func(tx pgx.Tx) {
		var cnt int
		if err := tx.QueryRow(ctx, `SELECT count(*)::int FROM public.knowledge_graph_links`).Scan(&cnt); err != nil || cnt != 0 {
			t.Fatalf("cross-org edge count want 0, got %d (err=%v)", cnt, err)
		}
	})

	// 3. Boot real daemon against live Postgres and verify HTTP /api/v2/library/* end-to-end.
	env := testEnv()
	env.PublicOrigin = ""
	env.MFAOptional = "1"
	env.TailscaleCLI = "none"
	kbNoModel(t, env)
	rt, err := buildDaemon(ctx, tdb.config(daemonConfig{Env: env, CookieMasterKey: testDaemonKey(134)}), "")
	if err != nil {
		t.Fatalf("buildDaemon: %v", err)
	}
	defer rt.Close()
	ts := httptest.NewServer(rt.server)
	defer ts.Close()
	client := &http.Client{Timeout: 30 * time.Second}
	loginPG := func(email string) *http.Cookie {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
			"email": email, "password": password,
		}, nil)
		b := readAllClose(t, res)
		cookie := findSessionCookie(res, rt.vault.Name())
		if res.StatusCode != http.StatusOK || cookie == nil {
			t.Fatalf("login %s failed: %d %s", email, res.StatusCode, b)
		}
		return cookie
	}
	ownerCookie := loginPG("o1@t.invalid")
	staffCookie := loginPG("s1@t.invalid")

	// GET /api/v2/library/categories: draft excluded, 3 published SOP articles (2 embedded -> 66%).
	catRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/categories", nil, ownerCookie)
	catBody := readAllClose(t, catRes)
	if catRes.StatusCode != http.StatusOK {
		t.Fatalf("live PG categories failed %d: %s", catRes.StatusCode, catBody)
	}
	if strings.Contains(string(catBody), docDraft) || strings.Contains(string(catBody), "Unpublished Draft Policy") {
		t.Fatalf("draft kb_article leaked into live PG /api/v2/library/categories: %s", catBody)
	}
	var cats libraryCategoriesResponse
	if err := json.Unmarshal(catBody, &cats); err != nil {
		t.Fatal(err)
	}
	var sopCat *libraryCategory
	for i := range cats.Categories {
		if cats.Categories[i].ID == "sop_policies" {
			sopCat = &cats.Categories[i]
			break
		}
	}
	if sopCat == nil || sopCat.TotalSources != 3 || sopCat.EmbeddedSources != 2 {
		t.Fatalf("unexpected live PG sop_policies counts: %+v", sopCat)
	}

	// GET /api/v2/library/graph: real org_departments hub + owned_by edge MUST be present (BLOCK #1 proof).
	graphRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/graph", nil, ownerCookie)
	graphBody := readAllClose(t, graphRes)
	if graphRes.StatusCode != http.StatusOK {
		t.Fatalf("live PG graph failed %d: %s", graphRes.StatusCode, graphBody)
	}
	if strings.Contains(string(graphBody), docDraft) {
		t.Fatalf("draft kb_article leaked into live PG /api/v2/library/graph")
	}
	var g libraryGraphResponse
	if err := json.Unmarshal(graphBody, &g); err != nil {
		t.Fatal(err)
	}
	deptHubID := "dept:" + deptA
	docANodeID := "kb_article:" + docA
	var sawDeptHub, sawOwnedBy bool
	for _, n := range g.Nodes {
		if n.ID == deptHubID && n.Kind == "department" && n.Label == "Engineering" {
			sawDeptHub = true
		}
	}
	for _, e := range g.Edges {
		if e.Src == docANodeID && e.Dst == deptHubID && e.Relation == "owned_by" {
			sawOwnedBy = true
		}
	}
	if !sawDeptHub || !sawOwnedBy {
		t.Fatalf("expected live PG department hub (%v) and owned_by edge (%v) in graph; nodes=%d edges=%d", sawDeptHub, sawOwnedBy, len(g.Nodes), len(g.Edges))
	}

	// Ordinary staff sees zero leakage of Restricted Doc B over live HTTP graph.
	staffGraphRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/graph", nil, staffCookie)
	staffGraphBody := readAllClose(t, staffGraphRes)
	if staffGraphRes.StatusCode != http.StatusOK {
		t.Fatalf("live PG staff graph failed %d: %s", staffGraphRes.StatusCode, staffGraphBody)
	}
	if strings.Contains(string(staffGraphBody), docB) {
		t.Fatalf("restricted docB leaked to staff over live PG HTTP graph")
	}

	// GET /api/v2/library/node: live pgvector cosine neighbor finds docC despite zero shared words (BLOCK #2 proof).
	var vectorExt bool
	_ = admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'vector')`).Scan(&vectorExt)
	nodeRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/library/node?kind=kb_article&id="+docA, nil, ownerCookie)
	nodeBody := readAllClose(t, nodeRes)
	if nodeRes.StatusCode != http.StatusOK {
		t.Fatalf("live PG node detail failed %d: %s", nodeRes.StatusCode, nodeBody)
	}
	var detail libraryNodeDetailResponse
	if err := json.Unmarshal(nodeBody, &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.Chunks) != 1 || detail.Chunks[0].Status != "embedded" {
		t.Fatalf("expected 1 embedded chunk on docA, got %+v", detail.Chunks)
	}
	if vectorExt {
		if len(detail.VectorNeighbors) == 0 || detail.VectorNeighbors[0].SourceID != docC {
			t.Fatalf("expected live PG pgvector neighbor %s (zero shared words), got %+v", docC, detail.VectorNeighbors)
		}
	} else {
		t.Log("pgvector extension absent in this Postgres build; vector leg checked via unit test & pgvector-enabled cluster")
	}

	// POST /api/v2/library/links duplicate hits real Postgres 23505 -> 409 Conflict.
	linkPayload := map[string]any{
		"src_kind": "kb_article", "src_id": docA, "dst_kind": "kb_article", "dst_id": docC, "relation": "related",
	}
	mk1 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/library/links", linkPayload, ownerCookie)
	mk1Body := readAllClose(t, mk1)
	if mk1.StatusCode != http.StatusCreated {
		t.Fatalf("live PG create link failed %d: %s", mk1.StatusCode, mk1Body)
	}
	var mk1Parsed struct {
		Link struct {
			ID string `json:"id"`
		} `json:"link"`
	}
	if err := json.Unmarshal(mk1Body, &mk1Parsed); err != nil || mk1Parsed.Link.ID == "" {
		t.Fatalf("unexpected live PG create link response: %s", mk1Body)
	}
	mk2 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/library/links", linkPayload, ownerCookie)
	mk2Body := readAllClose(t, mk2)
	if mk2.StatusCode != http.StatusConflict {
		t.Fatalf("expected live PG duplicate link 409 Conflict, got %d: %s", mk2.StatusCode, mk2Body)
	}

	// Delete target docC (making the link orphaned) and verify owner can still DELETE the orphaned link via HTTP.
	exec(`DELETE FROM public.kb_articles WHERE id = $1::uuid`, docC)
	delOrphan := doSameOriginReq(t, client, http.MethodDelete, ts.URL, "/api/v2/library/links?id="+mk1Parsed.Link.ID, nil, ownerCookie)
	delOrphanBody := readAllClose(t, delOrphan)
	if delOrphan.StatusCode != http.StatusOK {
		t.Fatalf("expected live PG DELETE orphaned link 200, got %d: %s", delOrphan.StatusCode, delOrphanBody)
	}
}
