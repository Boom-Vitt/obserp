package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/cas"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/kernel"
	"github.com/Boom-Vitt/obserp/internal/modules/workspace"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func g6LoginRole(t *testing.T, rt *daemonRuntime, tsURL string, client *http.Client, email, password string, role erpwire.Role, roleKey string, perms []string) *http.Cookie {
	t.Helper()
	hash, err := nativeauth.HashPasswordArgon2id(password)
	if err != nil {
		t.Fatalf("hash password for %s: %v", email, err)
	}
	uid := uuid.NewString()
	rt.memAuth.AddUser(nativeauth.UserRecord{
		ID:            uid,
		Email:         email,
		EncryptedPass: hash,
	}, fixtureMembership{
		UserID:      uid,
		OrgID:       fixtureOrgID,
		OrgName:     fixtureOrgName,
		Role:        role,
		Permissions: perms,
		RoleGrants:  []erpwire.RoleGrant{{RoleKey: roleKey, Permissions: perms}},
	}, nil, nil)

	res := doSameOriginReq(t, client, http.MethodPost, tsURL, "/api/auth/login", map[string]string{
		"email":    email,
		"password": password,
	}, nil)
	body := readAllClose(t, res)
	c := findSessionCookie(res, kernel.DefaultCookieName)
	if res.StatusCode != http.StatusOK || c == nil {
		t.Fatalf("login %s failed: status=%d body=%s", email, res.StatusCode, body)
	}
	return c
}

func TestG6_FourCoreAIFunctions(t *testing.T) {
	t.Parallel()

	// Lightweight loopback AI stub: proves all 4 Core AI HTTP contracts with zero MLX model load.
	rt, ts, client, ownerCookie := setupMLXVisionDaemon(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "mlx-community/Qwen3.8-27B-4bit")
		case "/v1/chat/completions":
			raw, _ := io.ReadAll(r.Body)
			body := string(raw)
			switch {
			case strings.Contains(body, "scene_type") || strings.Contains(body, "objects"):
				writeOpenAIReply(w, false, `{
					"summary": "พบอุปกรณ์สำนักงานบนโต๊ะทำงาน",
					"summary_th": "พบอุปกรณ์สำนักงานบนโต๊ะทำงาน",
					"summary_en": "Office equipment detected on a desk.",
					"scene_type": "office_desk",
					"objects": [
						{"label": "Laptop", "category": "electronics", "count": 1, "confidence": 0.95, "notes": "Aluminum laptop"}
					]
				}`)
			case strings.Contains(body, "invoice") || strings.Contains(body, "accounting") || strings.Contains(body, "vendor"):
				writeOpenAIReply(w, false, `{
					"document_type": "invoice",
					"vendor_name": "บริษัท สยามซัพพลาย จำกัด",
					"invoice_number": "INV-2026-0346",
					"invoice_date": "2026-12-15",
					"currency": "THB",
					"total_amount": 12500.00,
					"raw_text": "ใบแจ้งหนี้ INV-2026-0346 ยอดรวม 12,500 บาท"
				}`)
			default:
				writeOpenAIReply(w, false, "ขั้นตอนการทำงานสำหรับคำสั่งซื้อคือสร้างใบขอซื้อและส่งอนุมัติตามวงเงินที่กำหนด")
			}
		default:
			http.NotFound(w, r)
		}
	})

	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatalf("BindWorkspace: %v", err)
	}
	// Wire the "ocr" role to the same lightweight loopback stub used for "vision" (zero MLX model load).
	rt.rolePlans.mu.Lock()
	if len(rt.rolePlans.plan) > 0 {
		ocrPlan := rt.rolePlans.plan[len(rt.rolePlans.plan)-1]
		ocrPlan.Role = "ocr"
		rt.rolePlans.plan = append(rt.rolePlans.plan, ocrPlan)
	}
	rt.rolePlans.mu.Unlock()

	// Seed a published KB article with Thai Sara Am (ำ) words for search/KB/RAG verification.
	rt.memERP.mu.Lock()
	rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], erpwire.Row{
		"id":         uuid.NewString(),
		"org_id":     fixtureOrgID,
		"title":      "ขั้นตอนการทำงานและการออกคำสั่งซื้อ 2026",
		"category":   "procurement",
		"status":     "published",
		"body":       "ขั้นตอนการทำงานสำหรับคำสั่งซื้อสินค้า: พนักงานสร้างใบขอซื้อ (PR) ระบุรายการสินค้าและส่งผู้อนุมัติตามวงเงินคำสั่งซื้อ",
		"updated_at": time.Now().UTC().Format(time.RFC3339),
	})
	rt.memERP.mu.Unlock()

	// 1. Helpdesk / KB (including Thai ำ normalization: composed ำ vs decomposed ํ+า).
	code, _, raw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/ai/knowledge", nil)
	if code != http.StatusOK {
		t.Fatalf("GET /api/v2/ai/knowledge = %d (%s), want 200", code, raw)
	}
	for _, tc := range []struct {
		name  string
		query string
	}{
		{"composed_sara_am_order", "คำสั่งซื้อ"},
		{"decomposed_sara_am_order", "ค\u0e4d\u0e32สั่งซื้อ"},
		{"composed_sara_am_workflow", "ขั้นตอนการทำงาน"},
	} {
		qURL := "/api/v2/ai/knowledge/search?q=" + url.QueryEscape(tc.query)
		st, body, sRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, qURL, nil)
		if st != http.StatusOK {
			t.Fatalf("%s GET /api/v2/ai/knowledge/search = %d (%s), want 200", tc.name, st, sRaw)
		}
		hits, _ := body["hits"].([]any)
		if len(hits) == 0 {
			t.Fatalf("%s expected >=1 hit for %q, got 0 (raw=%s)", tc.name, tc.query, sRaw)
		}
	}

	stKB, _, kbRaw := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/ai/kb/ask", map[string]any{
		"question": "ขั้นตอนการทำงานของคำสั่งซื้อมีอะไรบ้าง",
	})
	if stKB != http.StatusOK {
		t.Fatalf("POST /api/v2/ai/kb/ask = %d (%s), want 200", stKB, kbRaw)
	}
	stKBPHI, _, kbPHIRaw := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/ai/kb/ask", map[string]any{
		"question": "ตรวจสอบประวัติผู้ป่วย HN-554421",
	})
	if stKBPHI != http.StatusUnprocessableEntity {
		t.Fatalf("POST /api/v2/ai/kb/ask PHI = %d (%s), want 422", stKBPHI, kbPHIRaw)
	}

	stRAG, _, ragRaw := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/ai/rag/search", map[string]any{
		"query":      "คำสั่งซื้อ",
		"auto_index": true,
	})
	if stRAG != http.StatusOK {
		t.Fatalf("POST /api/v2/ai/rag/search = %d (%s), want 200", stRAG, ragRaw)
	}

	// 2. OCR / Image -> Digital DB.
	stEng, _, engRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/ai/ocr/engines", nil)
	if stEng != http.StatusOK {
		t.Fatalf("GET /api/v2/ai/ocr/engines = %d (%s), want 200", stEng, engRaw)
	}
	stHist, _, histRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/ai/ocr/history", nil)
	if stHist != http.StatusOK {
		t.Fatalf("GET /api/v2/ai/ocr/history = %d (%s), want 200", stHist, histRaw)
	}
	pngDataURL := makeValidPNGDataURL(32, 32)
	// Verify full OCR scan & extraction contract (200 OK via PDF text path, zero heavy MLX) + PHI & cloud refusals.
	stOCR, _, ocrRaw := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/ai/ocr/scan", map[string]any{
		"text":         "ใบกำกับภาษี เลขที่ INV-2026-0346 บริษัท สยามซัพพลาย จำกัด ยอดรวม 12,500.00 บาท",
		"filename":     "supplier-invoice-2026.pdf",
		"mode":         "accounting",
		"save_history": false,
	})
	if stOCR != http.StatusOK {
		t.Fatalf("POST /api/v2/ai/ocr/scan = %d (%s), want 200", stOCR, ocrRaw)
	}
	stOCRCloud, _, ocrCloudRaw := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/ai/ocr/scan", map[string]any{
		"image_base64": pngDataURL,
		"filename":     "supplier-invoice-2026.png",
		"model":        "gpt-cloud-vision",
		"mode":         "accounting",
	})
	if stOCRCloud != http.StatusForbidden {
		t.Fatalf("POST /api/v2/ai/ocr/scan cloud model = %d (%s), want 403", stOCRCloud, ocrCloudRaw)
	}
	stOCRPHI, _, ocrPHIRaw := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/ai/ocr/scan", map[string]any{
		"image_base64": pngDataURL,
		"filename":     "HN-554421-lab.png",
		"mode":         "general",
	})
	if stOCRPHI != http.StatusUnprocessableEntity {
		t.Fatalf("POST /api/v2/ai/ocr/scan PHI filename = %d (%s), want 422", stOCRPHI, ocrPHIRaw)
	}

	// 3. Object Identification.
	stVis, visBody, visRaw := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/ai/vision/identify", map[string]any{
		"image_base64": pngDataURL,
		"filename":     "office-desk.png",
		"prompt":       "Identify office items",
	})
	if stVis != http.StatusOK {
		t.Fatalf("POST /api/v2/ai/vision/identify = %d (%s), want 200", stVis, visRaw)
	}
	if objs, _ := visBody["objects"].([]any); len(objs) == 0 {
		t.Fatalf("POST /api/v2/ai/vision/identify expected >=1 object, got %s", visRaw)
	}
	stVisPHI, _, visPHIRaw := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/ai/vision/identify", map[string]any{
		"image_base64": pngDataURL,
		"filename":     "desk.png",
		"prompt":       "ตรวจข้อมูล HN-554421",
	})
	if stVisPHI != http.StatusUnprocessableEntity {
		t.Fatalf("POST /api/v2/ai/vision/identify PHI = %d (%s), want 422", stVisPHI, visPHIRaw)
	}

	// 4. Voice-to-KB: verify structured non-5xx contract without loading heavy MLX ASR.
	voiceReq, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/voice/transcribe", bytes.NewReader([]byte("not-audio")))
	if err != nil {
		t.Fatal(err)
	}
	voiceReq.Header.Set("Origin", ts.URL)
	voiceReq.Header.Set("Sec-Fetch-Site", "same-origin")
	voiceReq.Header.Set("Content-Type", "application/octet-stream")
	voiceReq.AddCookie(ownerCookie)
	voiceRes, err := client.Do(voiceReq)
	if err != nil {
		t.Fatalf("POST /api/v2/ai/voice/transcribe: %v", err)
	}
	voiceBody := readAllClose(t, voiceRes)
	if voiceRes.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("POST /api/v2/ai/voice/transcribe unsupported media = %d (%s), want 415", voiceRes.StatusCode, voiceBody)
	}
	stVoiceGet, _, voiceGetRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/ai/voice/transcribe", nil)
	if stVoiceGet != http.StatusMethodNotAllowed {
		t.Fatalf("GET /api/v2/ai/voice/transcribe = %d (%s), want 405", stVoiceGet, voiceGetRaw)
	}
}

func TestG6_BotHarnessLibraryGraphAndERPHub(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	rt.env.HospitalDemo = "1"
	client := &http.Client{Timeout: 10 * time.Second}

	ownerCookie := loginFixtureDaemon(t, ts, client)
	memberCookie := g6LoginRole(t, rt, ts.URL, client, "g6-member@siam.test", "G6-Member-2026!", erpwire.Member, "member", []string{
		"assistant:access", "assistant:create", "assistant:edit",
	})

	// 1. Custom Bot Harness: 3 system default bots, catalog, CRUD, ACL non-escalation, PHI 422.
	stBots, _, botsRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/ai/bots", nil)
	if stBots != http.StatusOK {
		t.Fatalf("GET /api/v2/ai/bots = %d (%s), want 200", stBots, botsRaw)
	}
	var botsOut struct {
		Items      []aiBotItem `json:"items"`
		CanPublish bool        `json:"can_publish"`
	}
	if err := json.Unmarshal([]byte(botsRaw), &botsOut); err != nil {
		t.Fatalf("decode /api/v2/ai/bots: %v", err)
	}
	if len(botsOut.Items) < 3 || !botsOut.CanPublish {
		t.Fatalf("expected >=3 default bots & can_publish=true, got len=%d can_publish=%v", len(botsOut.Items), botsOut.CanPublish)
	}
	slugs := map[string]bool{}
	for _, b := range botsOut.Items {
		slugs[b.Slug] = true
	}
	for _, want := range []string{"obserp-general", "knowledge-sop", "erp-assistant"} {
		if !slugs[want] {
			t.Fatalf("missing default system bot %q", want)
		}
	}

	stCat, _, catRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/ai/bots/catalog", nil)
	if stCat != http.StatusOK {
		t.Fatalf("GET /api/v2/ai/bots/catalog = %d (%s), want 200", stCat, catRaw)
	}

	// Custom bot create -> get -> delete.
	stCreate, _, createRaw := hospitalCall(t, ts, ownerCookie, http.MethodPost, "/api/v2/ai/bots", map[string]any{
		"name":        "G6 Smoke Bot",
		"icon_key":    "bot",
		"description": "Procurement SOP helper",
		"visibility":  "private",
	})
	if stCreate != http.StatusOK && stCreate != http.StatusCreated {
		t.Fatalf("POST /api/v2/ai/bots = %d (%s), want 200/201", stCreate, createRaw)
	}
	var created struct {
		Item aiBotItem `json:"item"`
	}
	if err := json.Unmarshal([]byte(createRaw), &created); err != nil || created.Item.ID == "" {
		t.Fatalf("decode created bot: err=%v raw=%s", err, createRaw)
	}
	stDel, _, delRaw := hospitalCall(t, ts, ownerCookie, http.MethodDelete, "/api/v2/ai/bots/"+created.Item.ID, nil)
	if stDel != http.StatusOK {
		t.Fatalf("DELETE /api/v2/ai/bots/%s = %d (%s), want 200", created.Item.ID, stDel, delRaw)
	}

	// ACL non-escalation: member cannot publish org-wide bot (403).
	stEsc, _, escRaw := hospitalCall(t, ts, memberCookie, http.MethodPost, "/api/v2/ai/bots", map[string]any{
		"name":       "Unauthorized Org Bot",
		"icon_key":   "briefcase",
		"visibility": "org",
	})
	if stEsc != http.StatusForbidden {
		t.Fatalf("member publish org bot = %d (%s), want 403", stEsc, escRaw)
	}

	// PHI refusal (422) on bot creation and memories.
	for _, tc := range []struct {
		name string
		path string
		body map[string]any
	}{
		{"bot_hn", "/api/v2/ai/bots", map[string]any{"name": "Bot PHI", "description": "เคส HN-554421"}},
		{"bot_thai_nid", "/api/v2/ai/bots", map[string]any{"name": "Bot NID", "soul_md": "เลขบัตรประชาชน 1-1007-00123-45-6"}},
		{"memory_hn", "/api/v2/ai/memories", map[string]any{"content": "Follow up case HN-554421 next week", "kind": "fact", "tier": "semantic"}},
	} {
		st, _, raw := hospitalCall(t, ts, ownerCookie, http.MethodPost, tc.path, tc.body)
		if st != http.StatusUnprocessableEntity {
			t.Fatalf("%s POST %s = %d (%s), want 422", tc.name, tc.path, st, raw)
		}
	}
	stMemList, _, memListRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/ai/memories", nil)
	if stMemList != http.StatusOK {
		t.Fatalf("GET /api/v2/ai/memories = %d (%s), want 200", stMemList, memListRaw)
	}

	// 2. Data Library & Knowledge Graph.
	stLibCat, libCatBody, libCatRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/library/categories", nil)
	if stLibCat != http.StatusOK {
		t.Fatalf("GET /api/v2/library/categories = %d (%s), want 200", stLibCat, libCatRaw)
	}
	if cats, _ := libCatBody["categories"].([]any); len(cats) == 0 {
		t.Fatalf("GET /api/v2/library/categories returned 0 categories: %s", libCatRaw)
	}
	stGraph, graphBody, graphRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/library/graph", nil)
	if stGraph != http.StatusOK {
		t.Fatalf("GET /api/v2/library/graph = %d (%s), want 200", stGraph, graphRaw)
	}
	if nodes, _ := graphBody["nodes"].([]any); len(nodes) == 0 {
		t.Fatalf("GET /api/v2/library/graph returned 0 nodes: %s", graphRaw)
	}
	if _, hasEdges := graphBody["edges"]; !hasEdges {
		t.Fatalf("GET /api/v2/library/graph missing edges field: %s", graphRaw)
	}

	// 3. Complete ERP Hub & Procurement Requisitions.
	stHub, hubBody, hubRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/erp/hub-summary", nil)
	if stHub != http.StatusOK {
		t.Fatalf("GET /api/v2/erp/hub-summary = %d (%s), want 200", stHub, hubRaw)
	}
	if len(hubRaw) >= 2048 {
		t.Fatalf("GET /api/v2/erp/hub-summary too large: %d bytes", len(hubRaw))
	}
	mods, _ := hubBody["modules"].(map[string]any)
	for _, want := range []string{"finance", "inventory", "erp_suite", "hr", "studio", "requisitions"} {
		if _, ok := mods[want]; !ok {
			t.Fatalf("hub-summary missing module %q (got %s)", want, hubRaw)
		}
	}
	stOver, overBody, overRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/erp/overview", nil)
	if stOver != http.StatusOK || overBody["demo"] != true {
		t.Fatalf("GET /api/v2/erp/overview = %d demo=%v (%s), want 200 demo=true", stOver, overBody["demo"], overRaw)
	}
	for _, section := range []string{"accounting", "supply_chain", "operations", "hr"} {
		sec, ok := overBody[section].(map[string]any)
		if !ok || len(sec) == 0 {
			t.Fatalf("GET /api/v2/erp/overview missing or empty ERP suite section %q", section)
		}
	}
	stReq, reqBody, reqRaw := hospitalCall(t, ts, ownerCookie, http.MethodGet, "/api/v2/erp/procurement/requisitions", nil)
	if stReq != http.StatusOK {
		t.Fatalf("GET /api/v2/erp/procurement/requisitions = %d (%s), want 200", stReq, reqRaw)
	}
	if _, ok := reqBody["requisitions"].([]any); !ok {
		t.Fatalf("GET /api/v2/erp/procurement/requisitions missing requisitions array: %s", reqRaw)
	}
}

func TestG6_XetCASDedupAndDriveDownload(t *testing.T) {
	t.Parallel()
	dataDir := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: dataDir})
	client := &http.Client{Timeout: 10 * time.Second}

	ownerCookie := loginFixtureDaemon(t, ts, client)
	adminCookie := g6LoginRole(t, rt, ts.URL, client, "g6-cas-admin@siam.test", "G6-Admin-2026!", erpwire.Admin, "admin", nil)
	staffCookie := g6LoginRole(t, rt, ts.URL, client, "g6-cas-staff@siam.test", "G6-Staff-2026!", erpwire.Member, "member", []string{"drive:access"})

	// Build a 256 KiB synthetic non-PHI KB document with realistic line variation.
	var baseBuf bytes.Buffer
	for i := 0; baseBuf.Len() < 256*1024; i++ {
		fmt.Fprintf(&baseBuf, "SOP-2026-%05d | นโยบายการจัดซื้อและตรวจรับสินค้า | แผนกคลังพัสดุ | รอบตรวจนับ %03d\n", i, i%97)
	}
	v1Bytes := baseBuf.Bytes()[:256*1024]
	prefix := bytes.Repeat([]byte("REV-2026-12-15-HEADER-UPDATE-LINE\n"), 31)[:1024]
	v2Bytes := append(append([]byte(nil), prefix...), v1Bytes...)

	if _, _, _, err := rt.dataFactory.SaveKnowledgeUploadFor(fixtureOrgID, fixtureUserID, "policy", "sop-v1.txt", "", bytes.NewReader(v1Bytes)); err != nil {
		t.Fatalf("SaveKnowledgeUploadFor v1 failed: %v", err)
	}
	if _, _, _, err := rt.dataFactory.SaveKnowledgeUploadFor(fixtureOrgID, fixtureUserID, "policy", "sop-v2.txt", "", bytes.NewReader(v2Bytes)); err != nil {
		t.Fatalf("SaveKnowledgeUploadFor v2 failed: %v", err)
	}

	// Non-admin staff -> 403 Forbidden.
	stStaff, _, staffRaw := hospitalCall(t, ts, staffCookie, http.MethodGet, "/api/v2/storage/cas-stats", nil)
	if stStaff != http.StatusForbidden {
		t.Fatalf("staff GET /api/v2/storage/cas-stats = %d (%s), want 403", stStaff, staffRaw)
	}

	// Owner & Admin -> 200 OK with dedup_ratio > 1.5.
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
	}{
		{"owner", ownerCookie},
		{"admin", adminCookie},
	} {
		st, _, raw := hospitalCall(t, ts, tc.cookie, http.MethodGet, "/api/v2/storage/cas-stats", nil)
		if st != http.StatusOK {
			t.Fatalf("%s GET /api/v2/storage/cas-stats = %d (%s), want 200", tc.name, st, raw)
		}
		var stats casStatsResponse
		if err := json.Unmarshal([]byte(raw), &stats); err != nil {
			t.Fatalf("unmarshal cas-stats: %v", err)
		}
		if stats.OrgID != fixtureOrgID || !stats.Initialized || stats.Driver != cas.DriverName() || stats.StoredFiles < 2 || stats.DedupRatio <= 1.5 {
			t.Fatalf("%s unexpected CAS stats (want dedup_ratio > 1.5): %+v", tc.name, stats)
		}
		if tc.name == "owner" {
			t.Logf("G6 CAS stats: driver=%s stored_files=%d unique_chunks=%d logical_bytes=%d stored_bytes=%d dedup_ratio=%.2f",
				stats.Driver, stats.StoredFiles, stats.UniqueChunks, stats.LogicalBytes, stats.StoredBytes, stats.DedupRatio)
		}
	}

	// Store a Drive version in CAS and verify GET /api/v2/workspace/drive/{id} serves exact verified bytes.
	driveFileID := uuid.NewString()
	driveVerID := uuid.NewString()
	drivePayload := bytes.Repeat([]byte("obserp quarterly procurement ledger clean text\n"), 200)
	casRes, err := workspace.StoreDriveVersionCAS(rt.casRoot, fixtureOrgID, driveFileID, driveVerID, bytes.NewReader(drivePayload), true)
	if err != nil {
		t.Fatalf("StoreDriveVersionCAS failed: %v", err)
	}
	rt.memERP.mu.Lock()
	rt.memERP.tables["drive_files"] = append(rt.memERP.tables["drive_files"], erpwire.Row{
		"id": driveFileID, "org_id": fixtureOrgID, "name": "g6-cas-ledger.txt", "trashed_at": nil,
	})
	rt.memERP.tables["drive_file_versions"] = append(rt.memERP.tables["drive_file_versions"], erpwire.Row{
		"id": driveVerID, "org_id": fixtureOrgID, "file_id": driveFileID,
		"version": int64(1), "size_bytes": casRes.SizeBytes, "content_type": "text/plain", "sha256": casRes.SHA256,
	})
	rt.memERP.mu.Unlock()

	dlRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/workspace/drive/"+driveFileID, nil, ownerCookie)
	dlBytes := readAllClose(t, dlRes)
	if dlRes.StatusCode != http.StatusOK || !bytes.Equal(dlBytes, drivePayload) || dlRes.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("GET /api/v2/workspace/drive/%s failed: status=%d len=%d want=%d nosniff=%q",
			driveFileID, dlRes.StatusCode, len(dlBytes), len(drivePayload), dlRes.Header.Get("X-Content-Type-Options"))
	}
}

func TestG6_FiveConcurrentRolesZero5xx(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	rt.env.HospitalDemo = "1"
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatalf("BindWorkspace: %v", err)
	}
	client := &http.Client{Timeout: 15 * time.Second}

	type roleActor struct {
		name        string
		cookie      *http.Cookie
		canCASStats bool
	}
	actors := []roleActor{
		{
			name:        "owner",
			cookie:      loginFixtureDaemon(t, ts, client),
			canCASStats: true,
		},
		{
			name: "admin",
			cookie: g6LoginRole(t, rt, ts.URL, client, "g6-conc-admin@siam.test", "G6-Conc-2026!", erpwire.Admin, "admin", []string{
				"finance:access", "inventory:access", "hr:access", "hr:edit", "assistant:access", "drive:access", "requisitions:access",
			}),
			canCASStats: true,
		},
		{
			name: "finance",
			cookie: g6LoginRole(t, rt, ts.URL, client, "g6-conc-finance@siam.test", "G6-Conc-2026!", erpwire.Accountant, "accountant", []string{
				"finance:access", "assistant:access", "drive:access", "requisitions:access",
			}),
			canCASStats: false,
		},
		{
			name: "hr",
			cookie: g6LoginRole(t, rt, ts.URL, client, "g6-conc-hr@siam.test", "G6-Conc-2026!", erpwire.Member, "hr_manager", []string{
				"hr:access", "hr:edit", "assistant:access", "drive:access",
			}),
			canCASStats: false,
		},
		{
			name: "staff",
			cookie: g6LoginRole(t, rt, ts.URL, client, "g6-conc-staff@siam.test", "G6-Conc-2026!", erpwire.Member, "internal_audit", []string{
				"assistant:access", "drive:access", "requisitions:access",
			}),
			canCASStats: false,
		},
	}

	const rounds = 12
	endpoints := []string{
		"/api/v2/erp/hub-summary",
		"/api/v2/ai/bots",
		"/api/v2/library/graph",
		"/api/v2/ai/knowledge",
		"/api/v2/storage/cas-stats",
	}

	var (
		wg         sync.WaitGroup
		mu         sync.Mutex
		latencies  []time.Duration
		failures   []string
		count5xx   atomic.Int64
		totalCalls atomic.Int64
	)

	started := time.Now()
	for _, a := range actors {
		a := a
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := &http.Client{Timeout: 15 * time.Second}
			for r := 0; r < rounds; r++ {
				for _, ep := range endpoints {
					t0 := time.Now()
					req, err := http.NewRequest(http.MethodGet, ts.URL+ep, nil)
					if err != nil {
						mu.Lock()
						failures = append(failures, fmt.Sprintf("%s %s new req: %v", a.name, ep, err))
						mu.Unlock()
						continue
					}
					req.Header.Set("Origin", ts.URL)
					req.Header.Set("Sec-Fetch-Site", "same-origin")
					req.AddCookie(a.cookie)
					res, err := c.Do(req)
					dt := time.Since(t0)
					totalCalls.Add(1)
					if err != nil {
						mu.Lock()
						failures = append(failures, fmt.Sprintf("%s %s round=%d err=%v", a.name, ep, r, err))
						mu.Unlock()
						continue
					}
					_, _ = io.Copy(io.Discard, res.Body)
					_ = res.Body.Close()

					wantStatus := http.StatusOK
					if (ep == "/api/v2/storage/cas-stats" || ep == "/api/v2/ai/knowledge") && !a.canCASStats {
						wantStatus = http.StatusForbidden
					}
					if res.StatusCode >= 500 {
						count5xx.Add(1)
					}
					mu.Lock()
					latencies = append(latencies, dt)
					if res.StatusCode != wantStatus {
						failures = append(failures, fmt.Sprintf("%s %s round=%d got=%d want=%d", a.name, ep, r, res.StatusCode, wantStatus))
					}
					mu.Unlock()
				}
			}
		}()
	}
	wg.Wait()
	totalDur := time.Since(started)

	slices.Sort(latencies)
	var p95 time.Duration
	if len(latencies) > 0 {
		idx := (len(latencies)*95 - 1) / 100
		if idx < 0 {
			idx = 0
		}
		p95 = latencies[idx]
	}
	t.Logf("G6 Concurrency: roles=%d total_calls=%d http_5xx=%d total_duration=%s p95=%s",
		len(actors), totalCalls.Load(), count5xx.Load(), totalDur.Round(time.Millisecond), p95.Round(time.Microsecond))

	if count5xx.Load() > 0 {
		t.Fatalf("observed %d HTTP 5xx responses under 5-role concurrency; sample failures: %v", count5xx.Load(), failures[:min(len(failures), 5)])
	}
	if len(failures) > 0 {
		t.Fatalf("observed %d RBAC/status mismatches under concurrency; sample: %v", len(failures), failures[:min(len(failures), 5)])
	}
}
