package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
	sqlitedriver "github.com/ncruces/go-sqlite3/driver"
	"github.com/ncruces/go-sqlite3/ext/fts5"
)

// dfTempDir is a t.TempDir whose path the patient-data gate passes: Data Factory reads every stored path
// whole (D3g), and about one in ten of Go's <Test><random>/<seq> names joins into an ID-shaped number.
func dfTempDir(t *testing.T) string {
	t.Helper()
	for range 50 {
		if dir := t.TempDir(); phiguard.Check(phiguard.Field{Name: "path", Text: dir}) == nil {
			return dir
		}
	}
	t.Fatal("every temp folder holds an ID-shaped number; is TMPDIR named with one?")
	return ""
}

func writeDFTestJSONL(t *testing.T, path string, rows []any) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for _, r := range rows {
		raw, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		sb.Write(raw)
		sb.WriteByte('\n')
	}
	if err := os.WriteFile(path, []byte(sb.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDataFactoryEndToEndAndAdminGate(t *testing.T) {
	t.Parallel()
	tmp := dfTempDir(t)
	dfDir := filepath.Join(tmp, "store")
	fakeHome := filepath.Join(tmp, "home")
	secretKey := "sk-" + strings.Repeat("z", 30)

	writeDFTestJSONL(t, filepath.Join(fakeHome, ".claude/projects/demo/s1.jsonl"), []any{
		map[string]any{"type": "user", "timestamp": "2026-11-26T00:00:00Z", "cwd": "/work/obserp", "message": map[string]any{
			"role":    "user",
			"content": strings.Repeat("Explain Thai VAT 7% calculation for desktop invoices with ", 2) + secretKey,
		}},
		map[string]any{"type": "assistant", "message": map[string]any{
			"role":    "assistant",
			"model":   "claude-sonnet",
			"content": []any{map[string]any{"type": "text", "text": "Compute integer satang VAT 7% inside PostgreSQL."}},
		}},
	})
	writeDFTestJSONL(t, filepath.Join(fakeHome, ".codex/sessions/2026/11/26/r1.jsonl"), []any{
		map[string]any{"type": "session_meta", "payload": map[string]any{"cwd": "/work/client-secret"}},
		map[string]any{"type": "response_item", "timestamp": "2026-11-26T01:00:00Z", "payload": map[string]any{
			"type": "message", "role": "user", "content": []any{map[string]any{"type": "input_text", "text": "Confidential client architecture review notes"}},
		}},
		map[string]any{"type": "response_item", "payload": map[string]any{
			"type": "message", "role": "assistant", "content": []any{map[string]any{"type": "output_text", "text": "Reviewed client layout."}},
		}},
	})

	rt, ts := startBoundTestDaemon(t, daemonConfig{
		DataFactoryDir:        dfDir,
		DataFactorySourceHome: fakeHome,
	})
	client := &http.Client{Timeout: 10 * time.Second}
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	ownerCookie := loginFixtureDaemon(t, ts, client)

	// 1. Collect picks up Claude Code + Codex and redacts secretKey.
	colRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/collect", map[string]any{}, ownerCookie)
	colBody := readAllClose(t, colRes)
	if colRes.StatusCode != http.StatusOK || !strings.Contains(string(colBody), `"claude-code"`) || !strings.Contains(string(colBody), `"codex"`) {
		t.Fatalf("POST /collect = (%d, %s)", colRes.StatusCode, colBody)
	}
	if strings.Contains(string(colBody), secretKey) {
		t.Fatal("secretKey leaked into collect overview response")
	}

	// 2. Overview & search & session viewer.
	ovRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/data-factory/overview", nil, ownerCookie)
	ovBody := readAllClose(t, ovRes)
	if ovRes.StatusCode != http.StatusOK || !strings.Contains(string(ovBody), `"train_ready":true`) {
		t.Fatalf("GET /overview = (%d, %s)", ovRes.StatusCode, ovBody)
	}

	srchRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/data-factory/search?q=satang&source=claude-code", nil, ownerCookie)
	srchBody := readAllClose(t, srchRes)
	if srchRes.StatusCode != http.StatusOK || !strings.Contains(string(srchBody), "[REDACTED]") && !strings.Contains(string(srchBody), "satang") {
		t.Fatalf("GET /search = (%d, %s)", srchRes.StatusCode, srchBody)
	}

	sessRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/data-factory/session?source=claude-code&session=s1", nil, ownerCookie)
	sessBody := readAllClose(t, sessRes)
	if sessRes.StatusCode != http.StatusOK || !strings.Contains(string(sessBody), "[REDACTED]") || strings.Contains(string(sessBody), secretKey) {
		t.Fatalf("GET /session = (%d, %s)", sessRes.StatusCode, sessBody)
	}

	badSess := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/data-factory/session?source=..&session=s1", nil, ownerCookie)
	_ = readAllClose(t, badSess)
	if badSess.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on traversal session query, got %d", badSess.StatusCode)
	}

	// 3. Multipart import of a ChatGPT zip export.
	var zipBuf bytes.Buffer
	zw := zip.NewWriter(&zipBuf)
	fw, _ := zw.Create("conversations.json")
	rawExport, _ := json.Marshal([]any{
		map[string]any{
			"conversation_id": "cg-http-1",
			"mapping": map[string]any{
				"m1": map[string]any{"message": map[string]any{
					"author":      map[string]any{"role": "user"},
					"content":     map[string]any{"parts": []any{strings.Repeat("Summarize Thai accounting retention rules cleanly ", 2)}},
					"create_time": 1700000000,
				}},
				"m2": map[string]any{"message": map[string]any{
					"author":      map[string]any{"role": "assistant"},
					"content":     map[string]any{"parts": []any{"Keep Thai tax invoices for 5 years."}},
					"create_time": 1700000010,
				}},
			},
		},
	})
	_, _ = fw.Write(rawExport)
	_ = zw.Close()

	var mpBody bytes.Buffer
	mw := multipart.NewWriter(&mpBody)
	part, _ := mw.CreateFormFile("file", "chatgpt-export.zip")
	_, _ = part.Write(zipBuf.Bytes())
	_ = mw.Close()

	impReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/data-factory/import", &mpBody)
	impReq.Header.Set("Origin", ts.URL)
	impReq.Header.Set("Sec-Fetch-Site", "same-origin")
	impReq.Header.Set("Content-Type", mw.FormDataContentType())
	impReq.AddCookie(ownerCookie)
	impRes, err := client.Do(impReq)
	if err != nil {
		t.Fatal(err)
	}
	impText := readAllClose(t, impRes)
	if impRes.StatusCode != http.StatusOK || !strings.Contains(string(impText), `"imported":1`) {
		t.Fatalf("POST /import = (%d, %s)", impRes.StatusCode, impText)
	}

	// 4. OCR folder index: only a folder inside the configured home is read (D3 F18).
	outsideDir := filepath.Join(tmp, "outside-ocr")
	for _, dir := range []string{filepath.Join(fakeHome, "ocrset"), outsideDir} {
		_ = os.MkdirAll(dir, 0o755)
		_ = os.WriteFile(filepath.Join(dir, "receipt.jpg"), []byte("img"), 0o600)
		writeDFTestJSONL(t, filepath.Join(dir, "train.jsonl"), []any{
			map[string]any{"image": "receipt.jpg", "text": "ใบกำกับภาษี"},
		})
	}
	outRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/ocr", map[string]any{"folder": outsideDir}, ownerCookie)
	if outBody := readAllClose(t, outRes); outRes.StatusCode != http.StatusBadRequest || !strings.Contains(string(outBody), "invalid_root") {
		t.Fatalf("POST /ocr outside home = (%d, %s)", outRes.StatusCode, outBody)
	}
	ocrDir := filepath.Join(fakeHome, "ocrset")
	ocrRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/ocr", map[string]any{"folder": ocrDir}, ownerCookie)
	ocrBody := readAllClose(t, ocrRes)
	if ocrRes.StatusCode != http.StatusOK || !strings.Contains(string(ocrBody), `"train":1`) {
		t.Fatalf("POST /ocr = (%d, %s)", ocrRes.StatusCode, ocrBody)
	}

	// 5. Exclude folder + remove exclusion.
	exRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/exclude", map[string]any{"folder": "/work/client-secret"}, ownerCookie)
	exBody := readAllClose(t, exRes)
	if exRes.StatusCode != http.StatusOK || !strings.Contains(string(exBody), `"sessions_deleted":1`) {
		t.Fatalf("POST /exclude = (%d, %s)", exRes.StatusCode, exBody)
	}
	delExRes := doSameOriginReq(t, client, http.MethodDelete, ts.URL, "/api/v2/ai/data-factory/exclude?folder=/work/client-secret", nil, ownerCookie)
	delExBody := readAllClose(t, delExRes)
	if delExRes.StatusCode != http.StatusOK || !strings.Contains(string(delExBody), `"excluded":[]`) {
		t.Fatalf("DELETE /exclude = (%d, %s)", delExRes.StatusCode, delExBody)
	}

	// 6. Manual log, export, download (valid + invalid kind), and reveal enum check.
	logRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/log", map[string]any{
		"source":   "grok",
		"prompt":   "Summarize Thai WHT PND.53 rules for vendor services",
		"response": "Apply 3% WHT on service fees above 1,000 THB.",
		"model":    "grok-4",
	}, ownerCookie)
	logBody := readAllClose(t, logRes)
	if logRes.StatusCode != http.StatusOK || !strings.Contains(string(logBody), `"ok":true`) {
		t.Fatalf("POST /log = (%d, %s)", logRes.StatusCode, logBody)
	}
	phiRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/log", map[string]any{
		"source":   "grok",
		"prompt":   "Outstanding balance for patient 1101700230708?",
		"response": "1,200 THB is still open.",
	}, ownerCookie)
	if phiBody := readAllClose(t, phiRes); phiRes.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(phiBody), `"patient_data_blocked"`) {
		t.Fatalf("POST /log with a patient ID = (%d, %s)", phiRes.StatusCode, phiBody)
	}

	expRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/export", map[string]any{}, ownerCookie)
	_ = readAllClose(t, expRes)
	if expRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /export = %d", expRes.StatusCode)
	}

	dlRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/data-factory/download?kind=train", nil, ownerCookie)
	dlBody := readAllClose(t, dlRes)
	if dlRes.StatusCode != http.StatusOK || !strings.Contains(string(dlBody), "integer satang VAT 7%") {
		t.Fatalf("GET /download?kind=train = (%d, %s)", dlRes.StatusCode, dlBody)
	}

	badDL := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/data-factory/download?kind=../../etc/passwd", nil, ownerCookie)
	_ = readAllClose(t, badDL)
	if badDL.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid download kind, got %d", badDL.StatusCode)
	}

	badReveal := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/reveal", map[string]any{"target": "/etc/passwd"}, ownerCookie)
	_ = readAllClose(t, badReveal)
	if badReveal.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on invalid reveal target, got %d", badReveal.StatusCode)
	}

	// 7. Non-admin member gets 403 Forbidden across Data Factory routes.
	memberID := uuid.NewString()
	memberHash, err := nativeauth.HashPasswordArgon2id("Member-Pass-2026!")
	if err != nil {
		t.Fatal(err)
	}
	rt.memAuth.AddUser(nativeauth.UserRecord{
		ID:            memberID,
		Email:         "member@siam.test",
		EncryptedPass: memberHash,
	}, fixtureMembership{
		UserID:  memberID,
		OrgID:   fixtureOrgID,
		OrgName: fixtureOrgName,
		Role:    erpwire.Member,
	}, nil, nil)
	mLogin := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]any{
		"email":    "member@siam.test",
		"password": "Member-Pass-2026!",
	}, nil)
	_ = readAllClose(t, mLogin)
	memberCookie := findSessionCookie(mLogin, "obserp_session")
	if memberCookie == nil {
		for _, c := range mLogin.Cookies() {
			memberCookie = c
			break
		}
	}
	if memberCookie == nil {
		t.Fatal("missing member session cookie")
	}

	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v2/ai/data-factory/overview"},
		{http.MethodPost, "/api/v2/ai/data-factory/collect"},
		{http.MethodGet, "/api/v2/ai/data-factory/download?kind=train"},
	} {
		fRes := doSameOriginReq(t, client, tc.method, ts.URL, tc.path, map[string]any{}, memberCookie)
		_ = readAllClose(t, fRes)
		if fRes.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for member on %s %s, got %d", tc.method, tc.path, fRes.StatusCode)
		}
	}
}

var _ = httptest.NewRecorder
var _ = io.Discard

func TestDataFactoryAdvisorEndToEnd(t *testing.T) {
	t.Parallel()
	env := testEnv()
	tmp := dfTempDir(t)
	dfDir := filepath.Join(tmp, "store")
	fakeHome := filepath.Join(tmp, "home")

	writeDFTestJSONL(t, filepath.Join(fakeHome, ".claude/projects/demo/s1.jsonl"), []any{
		map[string]any{"type": "user", "timestamp": "2026-11-10T00:00:00Z", "cwd": filepath.Join(fakeHome, "work/obserp"), "message": map[string]any{
			"role":    "user",
			"content": "fix sql ledger VAT calculation and refactor endpoint tests",
		}},
		map[string]any{"type": "assistant", "message": map[string]any{
			"role": "assistant", "model": "claude-sonnet-4-5",
			"content": []any{map[string]any{"type": "text", "text": "Updated VAT query in PostgreSQL."}},
		}},
	})
	_ = os.MkdirAll(filepath.Join(fakeHome, "datasets"), 0o755)
	_ = os.WriteFile(filepath.Join(fakeHome, "datasets", "sales.csv"), []byte("date,amount\n2026-11-01,5000\n"), 0o600)

	var (
		mu             sync.Mutex
		localAICalls   int
		capturedPrompt string
	)
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:9b-q4_K_M")
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			mu.Lock()
			localAICalls++
			capturedPrompt = req.text(1)
			mu.Unlock()
			writeOpenAIReply(w, req.Stream, "### Local AI Strategy\n1. Train a 10M router from scratch (RouteLLM arXiv:2406.18665).\n2. Fine-tune Qwen3.5-9B with MLX LoRA.")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()

	mockArXiv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><feed xmlns="http://www.w3.org/2005/Atom"><entry><id>http://arxiv.org/abs/2611.99999v1</id><published>2026-11-24T00:00:00Z</published><title>Hybrid Local Router</title><summary>Cut API cost cleanly.</summary><author><name>Alice</name></author></entry></feed>`)
	}))
	defer mockArXiv.Close()

	mockHF := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[{"id":"mlx-community/Qwen3-8B-4bit","downloads":25000,"likes":180,"pipeline_tag":"text-generation","tags":["mlx"]}]`)
	}))
	defer mockHF.Close()

	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{
		Env:                   env,
		DataFactoryDir:        dfDir,
		DataFactorySourceHome: fakeHome,
		AdvisorArXivURL:       mockArXiv.URL,
		AdvisorHFURL:          mockHF.URL,
	})
	client := &http.Client{Timeout: 10 * time.Second}
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	ownerCookie := loginFixtureDaemon(t, ts, client)

	// Collect first so sessions exist in store.
	colRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/collect", map[string]any{}, ownerCookie)
	_ = readAllClose(t, colRes)
	if colRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /collect status=%d", colRes.StatusCode)
	}

	// Analyze with Local AI + mocked live arXiv & HF trends.
	anRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/advisor/analyze", map[string]any{
		"include_internet": true,
		"use_local_ai":     true,
		"locale":           "en",
	}, ownerCookie)
	anBody := readAllClose(t, anRes)
	if anRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /advisor/analyze = (%d, %s)", anRes.StatusCode, anBody)
	}
	text := string(anBody)
	if !strings.Contains(text, `"used":true`) ||
		!strings.Contains(text, `"from_scratch"`) ||
		!strings.Contains(text, `"finetune"`) ||
		!strings.Contains(text, `"arXiv:2611.99999"`) ||
		!strings.Contains(text, `"mlx-community/Qwen3-8B-4bit"`) {
		t.Fatalf("unexpected advisor analyze payload: %s", text)
	}
	if localAICalls != 1 || !strings.Contains(capturedPrompt, "sales.csv") && !strings.Contains(capturedPrompt, "datasets") {
		t.Fatalf("local AI call unexpected: calls=%d prompt=%s", localAICalls, capturedPrompt)
	}

	// Cached GET returns has_report: true.
	getRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/data-factory/advisor", nil, ownerCookie)
	getBody := readAllClose(t, getRes)
	if getRes.StatusCode != http.StatusOK || !strings.Contains(string(getBody), `"has_report":true`) {
		t.Fatalf("GET /advisor = (%d, %s)", getRes.StatusCode, getBody)
	}

	// A report that cannot be saved is an error, not a 200 that the next GET does not have (D3 F19).
	reportFile := rt.dataFactory.AdvisorReportFile()
	if err := os.Remove(reportFile); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(reportFile, "blocked"), 0o700); err != nil {
		t.Fatal(err)
	}
	failRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/advisor/analyze", map[string]any{"include_internet": false, "use_local_ai": false}, ownerCookie)
	if failBody := readAllClose(t, failRes); failRes.StatusCode != http.StatusInternalServerError || !strings.Contains(string(failBody), "advisor_save_failed") {
		t.Fatalf("advisor save failure = (%d, %s)", failRes.StatusCode, failBody)
	}
	if err := os.RemoveAll(reportFile); err != nil {
		t.Fatal(err)
	}

	// Non-admin member gets 403 Forbidden.
	memberID := uuid.NewString()
	memberHash, err := nativeauth.HashPasswordArgon2id("Member-Pass-2026!")
	if err != nil {
		t.Fatal(err)
	}
	rt.memAuth.AddUser(nativeauth.UserRecord{
		ID:            memberID,
		Email:         "member-advisor@siam.test",
		EncryptedPass: memberHash,
	}, fixtureMembership{
		UserID:  memberID,
		OrgID:   fixtureOrgID,
		OrgName: fixtureOrgName,
		Role:    erpwire.Member,
	}, nil, nil)
	mLogin := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]any{
		"email":    "member-advisor@siam.test",
		"password": "Member-Pass-2026!",
	}, nil)
	_ = readAllClose(t, mLogin)
	memberCookie := findSessionCookie(mLogin, "obserp_session")
	if memberCookie == nil {
		for _, c := range mLogin.Cookies() {
			memberCookie = c
			break
		}
	}
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v2/ai/data-factory/advisor"},
		{http.MethodPost, "/api/v2/ai/data-factory/advisor/analyze"},
	} {
		fRes := doSameOriginReq(t, client, tc.method, ts.URL, tc.path, map[string]any{}, memberCookie)
		_ = readAllClose(t, fRes)
		if fRes.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for member on %s %s, got %d", tc.method, tc.path, fRes.StatusCode)
		}
	}
}

func TestDataFactoryGraphPipelineAndLongTermTasks(t *testing.T) {
	t.Parallel()
	env := testEnv()
	tmp := dfTempDir(t)
	dfDir := filepath.Join(tmp, "store")
	fakeHome := filepath.Join(tmp, "home")
	proj := filepath.Join(fakeHome, "obserp-work")
	_ = os.MkdirAll(proj, 0o755)
	_ = os.WriteFile(filepath.Join(proj, "graph_engine.go"), []byte("package engine\n// ComputeProfitMargin tracks Cream Ledger VAT and profit.\nfunc ComputeProfitMargin(rev int64) int64 { return rev / 2 }\n"), 0o600)
	_ = os.WriteFile(filepath.Join(proj, "notes.md"), []byte("# Local Workflow Notes\nUse Graph-Vector retrieval to cut Claude and Codex costs.\n"), 0o600)

	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:9b-q4_K_M", "nomic-embed-text:latest")
		case "/v1/embeddings":
			var req struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			vecs := make([][]float32, len(req.Input))
			for i := range req.Input {
				v := make([]float32, 32)
				v[0] = 0.8
				v[1] = 0.3
				vecs[i] = v
			}
			writeOpenAIEmbeddings(w, vecs)
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			reply := "Step digest: ComputeProfitMargin grounded in graph_engine.go."
			if strings.Contains(req.text(0), "Synthesize the final actionable executive report") {
				reply = "## Final Report\n- Local Graph-Vector workflow verified cleanly."
			}
			writeOpenAIReply(w, req.Stream, reply)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()

	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{
		Env:                   env,
		DataFactoryDir:        dfDir,
		DataFactorySourceHome: fakeHome,
	})
	client := &http.Client{Timeout: 15 * time.Second}
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	ownerCookie := loginFixtureDaemon(t, ts, client)

	// An unknown-length request must preserve the caller's source opt-outs.
	req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/data-factory/pipeline/run", io.NopCloser(strings.NewReader(`{"include_disk":false,"include_sessions":false,"include_ocr":false}`)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", ts.URL)
	req.Header.Set("Content-Type", "application/json")
	req.AddCookie(ownerCookie)
	noSources, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	noSourcesBody := readAllClose(t, noSources)
	if noSources.StatusCode != http.StatusBadRequest || !strings.Contains(string(noSourcesBody), "no_pipeline_sources") {
		t.Fatalf("empty source selection = %d %s", noSources.StatusCode, noSourcesBody)
	}

	// Unconfirmed root and unconfirmed POST /roots must be refused before confirmation.
	unconfRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run", map[string]any{
		"roots": []string{proj},
		"sync":  true,
	}, ownerCookie)
	unconfBody := readAllClose(t, unconfRes)
	if unconfRes.StatusCode != http.StatusForbidden || !strings.Contains(string(unconfBody), "unconfirmed_root") {
		t.Fatalf("expected 403 unconfirmed_root before confirming proj, got (%d, %s)", unconfRes.StatusCode, unconfBody)
	}
	noConfirmRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/roots", map[string]any{
		"roots":   []string{proj},
		"confirm": false,
	}, ownerCookie)
	_ = readAllClose(t, noConfirmRes)
	if noConfirmRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 when confirm=false, got %d", noConfirmRes.StatusCode)
	}

	// Confirm proj via HTTP before running pipeline.
	confirmRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/roots", map[string]any{
		"roots":   []string{proj},
		"confirm": true,
	}, ownerCookie)
	confirmBody := readAllClose(t, confirmRes)
	if confirmRes.StatusCode != http.StatusOK || !strings.Contains(string(confirmBody), filepath.Base(proj)) {
		t.Fatalf("POST /pipeline/roots = (%d, %s)", confirmRes.StatusCode, confirmBody)
	}

	// 1. Run Graph-Vector Pipeline synchronously (#1).
	pRes1 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run", map[string]any{
		"roots": []string{proj},
		"sync":  true,
	}, ownerCookie)
	pBody1 := readAllClose(t, pRes1)
	if pRes1.StatusCode != http.StatusOK {
		t.Fatalf("POST /pipeline/run #1 = (%d, %s)", pRes1.StatusCode, pBody1)
	}
	var pOut1 struct {
		Run   datafactory.PipelineRun `json:"run"`
		Stats datafactory.GraphStats  `json:"stats"`
	}
	if err := json.Unmarshal(pBody1, &pOut1); err != nil {
		t.Fatal(err)
	}
	if pOut1.Run.Status != "completed" || pOut1.Run.NodesWritten == 0 || pOut1.Run.EdgesWritten == 0 || !strings.HasPrefix(pOut1.Run.EmbedMode, "neural:") {
		t.Fatalf("unexpected pipeline run #1: %+v", pOut1.Run)
	}

	// 2. Run Pipeline synchronously (#2) -> skipped_unchanged > 0.
	pRes2 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run", map[string]any{
		"roots": []string{proj},
		"sync":  true,
	}, ownerCookie)
	pBody2 := readAllClose(t, pRes2)
	var pOut2 struct {
		Run datafactory.PipelineRun `json:"run"`
	}
	_ = json.Unmarshal(pBody2, &pOut2)
	if pRes2.StatusCode != http.StatusOK || pOut2.Run.SkippedUnchanged == 0 {
		t.Fatalf("expected skipped_unchanged > 0 on run #2, got (%d, %+v)", pRes2.StatusCode, pOut2.Run)
	}

	// 3. Query budgeted Graph-Vector ContextPack.
	qRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/graph/query", map[string]any{
		"query":         "ComputeProfitMargin Cream Ledger",
		"budget_tokens": 700,
		"hops":          2,
	}, ownerCookie)
	qBody := readAllClose(t, qRes)
	var qPack datafactory.ContextPack
	_ = json.Unmarshal(qBody, &qPack)
	if qRes.StatusCode != http.StatusOK || qPack.UsedTokens > 700 || len(qPack.Nodes) == 0 {
		t.Fatalf("unexpected graph/query = (%d, %+v)", qRes.StatusCode, qPack)
	}

	// 4. Create + execute 2-step Long-Term Task cleanly & verify checkpointed task_memory recall.
	tRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/tasks", map[string]any{
		"title":                 "Audit Profit Margin Pipeline",
		"goal":                  "Analyze ComputeProfitMargin and summarize cost savings",
		"context_budget_tokens": 1280,
		"auto_start":            true,
		"sync":                  true,
		"steps": []map[string]string{
			{"title": "Inspect graph_engine.go", "query": "ComputeProfitMargin"},
			{"title": "Summarize cost workflow", "query": "Graph-Vector retrieval"},
		},
	}, ownerCookie)
	tBody := readAllClose(t, tRes)
	var tOut struct {
		Task datafactory.LongTermTask `json:"task"`
	}
	_ = json.Unmarshal(tBody, &tOut)
	if tRes.StatusCode != http.StatusOK || tOut.Task.Status != "completed" || tOut.Task.WorkingMemory == "" || tOut.Task.FinalOutput == "" || len(tOut.Task.Steps) != 2 {
		t.Fatalf("unexpected task completion = (%d, %s)", tRes.StatusCode, tBody)
	}
	for _, st := range tOut.Task.Steps {
		if st.Status != "done" {
			t.Fatalf("expected step done, got %+v", st)
		}
	}

	// Subsequent graph query discovers persisted task_memory node.
	qRes2 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/graph/query", map[string]any{
		"query":         "Final Report ComputeProfitMargin",
		"budget_tokens": 700,
		"hops":          2,
	}, ownerCookie)
	qBody2 := readAllClose(t, qRes2)
	if !strings.Contains(string(qBody2), "task_memory") {
		t.Fatalf("expected task_memory node in subsequent graph/query: %s", qBody2)
	}

	// 5. Member role receives 403 Forbidden across all new graph/pipeline/task routes.
	memberID := uuid.NewString()
	memberHash, _ := nativeauth.HashPasswordArgon2id("Member-Pass-2026!")
	rt.memAuth.AddUser(nativeauth.UserRecord{
		ID:            memberID,
		Email:         "member-graph@siam.test",
		EncryptedPass: memberHash,
	}, fixtureMembership{
		UserID:  memberID,
		OrgID:   fixtureOrgID,
		OrgName: fixtureOrgName,
		Role:    erpwire.Member,
	}, nil, nil)
	mLogin := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]any{
		"email":    "member-graph@siam.test",
		"password": "Member-Pass-2026!",
	}, nil)
	_ = readAllClose(t, mLogin)
	memberCookie := findSessionCookie(mLogin, "obserp_session")
	if memberCookie == nil {
		for _, c := range mLogin.Cookies() {
			memberCookie = c
			break
		}
	}
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v2/ai/data-factory/graph/stats"},
		{http.MethodGet, "/api/v2/ai/data-factory/graph/view"},
		{http.MethodPost, "/api/v2/ai/data-factory/graph/query"},
		{http.MethodGet, "/api/v2/ai/data-factory/pipeline/roots"},
		{http.MethodPost, "/api/v2/ai/data-factory/pipeline/roots"},
		{http.MethodPost, "/api/v2/ai/data-factory/pipeline/run"},
		{http.MethodGet, "/api/v2/ai/data-factory/tasks"},
	} {
		fRes := doSameOriginReq(t, client, tc.method, ts.URL, tc.path, map[string]any{}, memberCookie)
		_ = readAllClose(t, fRes)
		if fRes.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for member on %s %s, got %d", tc.method, tc.path, fRes.StatusCode)
		}
	}
}

func TestDataFactoryRequiresLocalWorkspaceBinding(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := ts.Client()
	path := "/api/v2/ai/data-factory/tasks"
	check := func(cookie *http.Cookie, want int) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, path, nil, cookie)
		_ = readAllClose(t, res)
		if res.StatusCode != want {
			t.Fatalf("tasks status=%d, want %d", res.StatusCode, want)
		}
	}
	owner := loginFixtureDaemon(t, ts, client)
	check(nil, http.StatusUnauthorized)
	check(owner, http.StatusForbidden)
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	check(owner, http.StatusOK)

	hash, err := nativeauth.HashPasswordArgon2id("Fixture-Workspace-2026!")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		role erpwire.Role
		org  string
		want int
	}{
		{erpwire.Admin, fixtureOrgID, http.StatusOK},
		{erpwire.Member, fixtureOrgID, http.StatusForbidden},
		{erpwire.Owner, uuid.NewString(), http.StatusForbidden},
		{erpwire.Admin, uuid.NewString(), http.StatusForbidden},
	} {
		id := uuid.NewString()
		email := id + "@example.invalid"
		rt.memAuth.AddUser(nativeauth.UserRecord{ID: id, Email: email, EncryptedPass: hash}, fixtureMembership{UserID: id, OrgID: tc.org, OrgName: "Fixture", Role: tc.role}, nil, nil)
		login := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": email, "password": "Fixture-Workspace-2026!"}, nil)
		_ = readAllClose(t, login)
		cookie := findSessionCookie(login, rt.vault.Name())
		if cookie == nil {
			t.Fatal("missing fixture session")
		}
		check(cookie, tc.want)
	}
}

// seedDerivedRoleModel makes roleID serve this store's derived model, as stores written before this change can.
func seedDerivedRoleModel(t *testing.T, rt *daemonRuntime, roleID, baseModel string) string {
	t.Helper()
	tag := rt.dataFactory.DerivedModelTag(roleID)
	db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(rt.dataFactory.GraphDBFile())+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	res, err := db.Exec(`UPDATE gv_bot_roles SET base_model=?, active_model=?, status='finetuned' WHERE id=?`, baseModel, tag, roleID)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("role %s not found", roleID)
	}
	return tag
}

func TestDataFactoryBotRolesFineTuneAndBenchmark(t *testing.T) {
	t.Parallel()
	env := testEnv()
	tmp := dfTempDir(t)
	dfDir := filepath.Join(tmp, "store")
	_ = os.MkdirAll(dfDir, 0o700)
	fakeHome := filepath.Join(tmp, "home")
	proj := filepath.Join(fakeHome, "obserp")
	_ = os.MkdirAll(proj, 0o755)
	_ = os.WriteFile(filepath.Join(proj, "vat.go"), []byte("package vat\nfunc CalcVAT7(satang int64) int64 { return (satang * 7) / 100 }\n"), 0o600)

	tmpStore := datafactory.NewStore(dfDir)
	wantTag := tmpStore.DerivedModelTag("erp_accountant")
	_ = tmpStore.Close()

	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:4b-q4_K_M", wantTag)
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			reply := "Generic response without VAT formula."
			if strings.EqualFold(req.Model, wantTag) {
				reply = "ยอดฐานภาษี 1,000,000 สตางค์ VAT 7% = 70,000 สตางค์ หัก ณ ที่จ่าย 3% ภ.ง.ด.53 = 30,000 สตางค์"
			}
			writeOpenAIReply(w, req.Stream, reply)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()

	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{
		Env:                   env,
		DataFactoryDir:        dfDir,
		DataFactorySourceHome: fakeHome,
	})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 15 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)

	// 1. Seeded roles returned cleanly.
	rRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/data-factory/roles", nil, ownerCookie)
	rBody := readAllClose(t, rRes)
	if rRes.StatusCode != http.StatusOK || !strings.Contains(string(rBody), "base_nofinetune") || !strings.Contains(string(rBody), "erp_accountant") {
		t.Fatalf("GET /roles = (%d, %s)", rRes.StatusCode, rBody)
	}

	// 2. Reject fine-tune on base_nofinetune control.
	badFT := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/roles/finetune", map[string]any{
		"role_id":    "base_nofinetune",
		"base_model": "qwen3.5:4b-q4_K_M",
	}, ownerCookie)
	_ = readAllClose(t, badFT)
	if badFT.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 fine-tuning baseline control, got %d", badFT.StatusCode)
	}

	// 3. Feedback, then a fine-tuned model active on erp_accountant.
	fbRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/roles/feedback", map[string]any{
		"role_id":  "erp_accountant",
		"prompt":   "คำนวณ VAT 7% และ ภ.ง.ด.53 จาก 10000 บาท",
		"response": "ยอดฐานภาษี 1,000,000 สตางค์ VAT 7% = 70,000 สตางค์ ภ.ง.ด.53 = 30,000 สตางค์",
	}, ownerCookie)
	fbBody := readAllClose(t, fbRes)
	if fbRes.StatusCode != http.StatusOK || !strings.Contains(string(fbBody), `"feedback_count":1`) {
		t.Fatalf("POST /roles/feedback = (%d, %s)", fbRes.StatusCode, fbBody)
	}

	seedDerivedRoleModel(t, rt, "erp_accountant", "qwen3.5:4b-q4_K_M")

	// 4. 3-way benchmark produces opensource_base, opensource_finetuned (+positive delta), and gemini_4_carbon.
	bRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/benchmark", map[string]any{
		"role_id":     "erp_accountant",
		"base_model":  "qwen3.5:4b-q4_K_M",
		"max_samples": 2,
	}, ownerCookie)
	bBody := readAllClose(t, bRes)
	var bOut struct {
		Report datafactory.BenchmarkReport `json:"report"`
	}
	_ = json.Unmarshal(bBody, &bOut)
	if bRes.StatusCode != http.StatusOK || len(bOut.Report.Tracks) != 3 || bOut.Report.Tracks[1].QualityDeltaVsBase <= 0 {
		t.Fatalf("POST /benchmark = (%d, %s)", bRes.StatusCode, bBody)
	}

	// 5. Foreign org / member rejected (403).
	memberID := uuid.NewString()
	mHash, _ := nativeauth.HashPasswordArgon2id("Member-Pass-2026!")
	rt.memAuth.AddUser(nativeauth.UserRecord{
		ID: memberID, Email: "member-roles@siam.test", EncryptedPass: mHash,
	}, fixtureMembership{UserID: memberID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Member}, nil, nil)
	mLogin := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": "member-roles@siam.test", "password": "Member-Pass-2026!"}, nil)
	_ = readAllClose(t, mLogin)
	memberCookie := findSessionCookie(mLogin, rt.vault.Name())
	fRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/data-factory/roles", nil, memberCookie)
	_ = readAllClose(t, fRes)
	if fRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for member on /roles, got %d", fRes.StatusCode)
	}
}

func TestDataFactoryDerivedModelOwnershipEnforced(t *testing.T) {
	t.Parallel()
	env := testEnv()
	tmp := dfTempDir(t)
	dfDir := filepath.Join(tmp, "store")
	_ = os.MkdirAll(dfDir, 0o700)
	fakeHome := filepath.Join(tmp, "home")
	projDir := filepath.Join(fakeHome, "proj")
	_ = os.MkdirAll(projDir, 0o755)
	_ = os.WriteFile(filepath.Join(projDir, "vat.go"), []byte("package vat\n// CalcVAT7 satang vat ledger\n"), 0o600)

	tmpStore := datafactory.NewStore(dfDir)
	wantTag := tmpStore.DerivedModelTag("erp_accountant")
	_ = tmpStore.Close()
	otherDir := filepath.Join(tmp, "other-store")
	_ = os.MkdirAll(otherDir, 0o700)
	otherStore := datafactory.NewStore(otherDir)
	foreignEmbedTag := otherStore.DerivedModelTag("embed_bot")
	_ = otherStore.Close()
	if foreignEmbedTag == wantTag {
		t.Fatalf("expected distinct derived tags across two stores, got %q", foreignEmbedTag)
	}

	var (
		mu            sync.Mutex
		chatCalls     int
		embedCalls    int
		lastChatModel string
	)
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			// Deliberately serve ONLY derived models (including a foreign embedding derived model) to prove default selection and auto-embeddings never use them.
			writeOpenAIModels(w, wantTag, foreignEmbedTag)
		case "/v1/embeddings":
			mu.Lock()
			embedCalls++
			mu.Unlock()
			http.Error(w, "derived embedding forbidden", http.StatusForbidden)
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			mu.Lock()
			chatCalls++
			lastChatModel = req.Model
			mu.Unlock()
			writeOpenAIReply(w, req.Stream, "ok")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{
		Env:                   env,
		DataFactoryDir:        dfDir,
		DataFactorySourceHome: fakeHome,
	})
	client := &http.Client{Timeout: 15 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)

	// 1. Unbound owner cannot use explicit derived model tag in /api/v2/ai/chat.
	res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"message": "hello",
		"model":   wantTag,
	}, ownerCookie)
	_ = readAllClose(t, res)
	if res.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unbound explicit derived model, got %d", res.StatusCode)
	}

	// Bind workspace & record fine-tuned role in store.
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.dataFactory.RecordRoleFeedback(t.Context(), "erp_accountant", "VAT satang", "70000 satang", wantTag); err != nil {
		t.Fatal(err)
	}
	seedDerivedRoleModel(t, rt, "erp_accountant", "qwen3.5:4b-q4_K_M")

	hash, _ := nativeauth.HashPasswordArgon2id("Sec-Member-2026!")
	memberID := uuid.NewString()
	rt.memAuth.AddUser(nativeauth.UserRecord{ID: memberID, Email: "member-own@siam.test", EncryptedPass: hash}, fixtureMembership{UserID: memberID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Member}, nil, nil)
	mLog := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": "member-own@siam.test", "password": "Sec-Member-2026!"}, nil)
	_ = readAllClose(t, mLog)
	memberCookie := findSessionCookie(mLog, rt.vault.Name())

	foreignID := uuid.NewString()
	rt.memAuth.AddUser(nativeauth.UserRecord{ID: foreignID, Email: "foreign-own@siam.test", EncryptedPass: hash}, fixtureMembership{UserID: foreignID, OrgID: uuid.NewString(), OrgName: "Other", Role: erpwire.Owner}, nil, nil)
	fLog := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": "foreign-own@siam.test", "password": "Sec-Member-2026!"}, nil)
	_ = readAllClose(t, fLog)
	foreignCookie := findSessionCookie(fLog, rt.vault.Name())

	// 2. Member and foreign owner are refused explicit derived tag on /chat and /ocr/scan, and see nothing in /status or /ocr/engines.
	const oneByOnePNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="
	for _, ck := range []*http.Cookie{memberCookie, foreignCookie} {
		cRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{"message": "hi", "model": wantTag}, ck)
		_ = readAllClose(t, cRes)
		if cRes.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for unauthorized derived model chat, got %d", cRes.StatusCode)
		}
		oRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/ocr/scan", map[string]any{"image_base64": oneByOnePNG, "model": wantTag}, ck)
		_ = readAllClose(t, oRes)
		if oRes.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for unauthorized derived model ocr, got %d", oRes.StatusCode)
		}
		eRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/ocr/engines", nil, ck)
		eBody := string(readAllClose(t, eRes))
		if strings.Contains(eBody, wantTag) {
			t.Fatalf("/api/v2/ai/ocr/engines leaked derived model: %s", eBody)
		}
		sRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/status", nil, ck)
		sBody := string(readAllClose(t, sRes))
		if strings.Contains(sBody, wantTag) {
			t.Fatalf("/api/v2/ai/status leaked derived model to unauthorized caller: %s", sBody)
		}
	}

	mu.Lock()
	callsBeforeDefault := chatCalls
	mu.Unlock()
	if callsBeforeDefault != 0 {
		t.Fatalf("unauthorized derived model requests must not reach the model server (hits=%d)", callsBeforeDefault)
	}

	// 3. Default completion fallback (model="") for member must fail closed (503) when the server lists only an unauthorized derived model.
	defRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{"message": "hello"}, memberCookie)
	_ = readAllClose(t, defRes)
	mu.Lock()
	defCalls := chatCalls
	mu.Unlock()
	if defRes.StatusCode != http.StatusServiceUnavailable || defCalls != 0 {
		t.Fatalf("expected 503 with 0 backend calls when no authorized base model exists, got status=%d calls=%d", defRes.StatusCode, defCalls)
	}

	// 4. Equivalent short/qualified derived names + unlisted/remote/foreign-store models denied (403, 0 backend hits); normalized own derived tag allowed (200).
	shortTag := strings.TrimSuffix(wantTag, ":latest")
	for _, equivTag := range []string{wantTag, shortTag, strings.ToUpper(wantTag)} {
		for _, ck := range []*http.Cookie{memberCookie, foreignCookie} {
			eRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{"message": "hi", "model": equivTag}, ck)
			_ = readAllClose(t, eRes)
			if eRes.StatusCode != http.StatusForbidden {
				t.Fatalf("expected 403 for equivalent derived tag %q, got %d", equivTag, eRes.StatusCode)
			}
		}
		bRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"message":     "hi",
			"bot_role_id": "base_nofinetune",
			"model":       equivTag,
		}, ownerCookie)
		_ = readAllClose(t, bRes)
		if bRes.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 pairing base_nofinetune with equivalent tag %q, got %d", equivTag, bRes.StatusCode)
		}
	}

	foreignTag := "obserp-df-000000000000-erp_accountant:latest"
	for _, badModel := range []string{foreignTag, "unlisted-remote:70b", "remote-cloud:70b"} {
		for _, ep := range []struct {
			path string
			body map[string]any
		}{
			{"/api/v2/ai/chat", map[string]any{"message": "hi", "model": badModel}},
			{"/api/v2/ai/ocr/scan", map[string]any{"image_base64": oneByOnePNG, "model": badModel}},
			{"/api/v2/ai/data-factory/advisor/analyze", map[string]any{"include_internet": false, "use_local_ai": true, "model": badModel}},
			{"/api/v2/ai/data-factory/tasks", map[string]any{"goal": "Audit VAT", "use_local_ai": true, "model": badModel}},
			{"/api/v2/ai/data-factory/benchmark", map[string]any{"role_id": "erp_accountant", "base_model": badModel, "finetuned_model": wantTag}},
			{"/api/v2/ai/data-factory/benchmark", map[string]any{"role_id": "erp_accountant", "finetuned_model": badModel}},
		} {
			res := doSameOriginReq(t, client, http.MethodPost, ts.URL, ep.path, ep.body, ownerCookie)
			_ = readAllClose(t, res)
			if res.StatusCode != http.StatusForbidden {
				t.Fatalf("expected 403 on %s for model=%q, got %d", ep.path, badModel, res.StatusCode)
			}
		}
	}

	mu.Lock()
	zeroCallsSoFar := chatCalls
	mu.Unlock()
	if zeroCallsSoFar != 0 {
		t.Fatalf("no denied/unlisted/foreign request may reach the model server (calls=%d)", zeroCallsSoFar)
	}

	okRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"message": "VAT check",
		"model":   shortTag,
	}, ownerCookie)
	_ = readAllClose(t, okRes)
	mu.Lock()
	ownerUsed := lastChatModel
	mu.Unlock()
	if okRes.StatusCode != http.StatusOK || ownerUsed != wantTag {
		t.Fatalf("expected normalized own derived tag %q (got status=%d model=%q)", wantTag, okRes.StatusCode, ownerUsed)
	}

	// 5. Inventory metadata endpoints (/advisor, /graph/stats, /roles, /status) must NOT expose foreign derived models or derived embedding models.
	for _, path := range []string{
		"/api/v2/ai/data-factory/advisor",
		"/api/v2/ai/data-factory/graph/stats",
		"/api/v2/ai/data-factory/roles",
		"/api/v2/ai/status",
	} {
		mRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, path, nil, ownerCookie)
		mBody := string(readAllClose(t, mRes))
		if mRes.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, mRes.StatusCode, mBody)
		}
		if strings.Contains(mBody, foreignEmbedTag) {
			t.Fatalf("GET %s leaked foreign derived model metadata: %s", path, mBody)
		}
		if strings.Contains(mBody, `"default_model":"`+wantTag+`"`) || strings.Contains(mBody, `"default_model":"`+foreignEmbedTag+`"`) {
			t.Fatalf("GET %s advertised derived model as default_model: %s", path, mBody)
		}
	}
	stRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/status", nil, ownerCookie)
	stBody := readAllClose(t, stRes)
	var stOut struct {
		DefaultModel    string   `json:"default_model"`
		EmbeddingModels []string `json:"embedding_models"`
	}
	_ = json.Unmarshal(stBody, &stOut)
	if stOut.DefaultModel != "" || len(stOut.EmbeddingModels) != 0 {
		t.Fatalf("expected empty default_model and embedding_models when only derived tags exist, got %s", stBody)
	}

	// 6. Automatic embeddings (pipeline/run + graph/query) must NOT invoke derived/cloud embedding models (embedCalls == 0).
	if _, err := rt.dataFactory.ConfirmWorkspaceRoots(t.Context(), []string{projDir}); err != nil {
		t.Fatal(err)
	}
	pRun := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run", map[string]any{
		"roots":                 []string{projDir},
		"summarize_communities": false,
		"sync":                  true,
	}, ownerCookie)
	pBody := readAllClose(t, pRun)
	if pRun.StatusCode != http.StatusOK {
		t.Fatalf("POST /pipeline/run = %d %s", pRun.StatusCode, pBody)
	}
	gq := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/graph/query", map[string]any{
		"query": "vat satang",
	}, ownerCookie)
	gqBody := readAllClose(t, gq)
	if gq.StatusCode != http.StatusOK {
		t.Fatalf("POST /graph/query = %d %s", gq.StatusCode, gqBody)
	}
	mu.Lock()
	gotEmbedCalls := embedCalls
	mu.Unlock()
	if gotEmbedCalls != 0 {
		t.Fatalf("automatic embeddings called /v1/embeddings %d times when only derived embedding model existed", gotEmbedCalls)
	}
	derivedOnly := []localModelInfo{
		{Name: wantTag, Capabilities: []string{"completion", "embedding"}},
		{Name: foreignEmbedTag, Capabilities: []string{"completion", "embedding"}},
		{Name: "cloud-embed:latest", Capabilities: []string{"embedding"}},
	}
	if got := chooseEmbeddingModel(derivedOnly); got != "" {
		t.Fatalf("chooseEmbeddingModel selected derived/cloud model %q", got)
	}
	withLocalEmbed := append(derivedOnly, localModelInfo{Name: "nomic-embed-text:latest", Capabilities: []string{"embedding"}})
	if got := chooseEmbeddingModel(withLocalEmbed); got != "nomic-embed-text:latest" {
		t.Fatalf("chooseEmbeddingModel = %q, want nomic-embed-text:latest", got)
	}
}

func TestAIConfiguredDefaultModelPreservedInStatusAndChat(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var (
		mu            sync.Mutex
		lastChatModel string
	)
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:9b-q4_K_M", "custom-configured-base:7b")
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			mu.Lock()
			lastChatModel = req.Model
			mu.Unlock()
			writeOpenAIReply(w, req.Stream, "ok")
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{
		Env:     env,
		ModelID: "custom-configured-base:7b",
	})
	_ = rt
	client := &http.Client{Timeout: 10 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)

	stRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/status", nil, ownerCookie)
	stBody := readAllClose(t, stRes)
	var stOut struct {
		DefaultModel string `json:"default_model"`
	}
	_ = json.Unmarshal(stBody, &stOut)
	if stRes.StatusCode != http.StatusOK || stOut.DefaultModel != "custom-configured-base:7b" {
		t.Fatalf("GET /api/v2/ai/status = (%d, %s), want default_model=custom-configured-base:7b", stRes.StatusCode, stBody)
	}

	chRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"message": "hello",
	}, ownerCookie)
	chBody := readAllClose(t, chRes)
	mu.Lock()
	gotModel := lastChatModel
	mu.Unlock()
	if chRes.StatusCode != http.StatusOK || gotModel != "custom-configured-base:7b" {
		t.Fatalf("POST /api/v2/ai/chat = (%d, %s), the model server got model=%q, want custom-configured-base:7b", chRes.StatusCode, chBody, gotModel)
	}

	inv := []localModelInfo{
		{Name: "qwen3.5:9b-q4_K_M", Capabilities: []string{"completion"}},
		{Name: "custom-configured-base:7b", Capabilities: []string{"completion"}},
	}
	if def := chooseDefaultModel("obserp-df-000000000000-evil:latest", inv); def != "qwen3.5:9b-q4_K_M" {
		t.Fatalf("derived configured model must fall back to base default, got %q", def)
	}
	if def := chooseDefaultModel("remote-cloud:70b", inv); def != "qwen3.5:9b-q4_K_M" {
		t.Fatalf("cloud configured model must fall back to base default, got %q", def)
	}
	rankedInv := append([]localModelInfo{
		{Name: "gemma4:26b", Capabilities: []string{"completion", "vision", "tools", "thinking"}},
		{Name: "qwen3.8:27b", Capabilities: []string{"completion", "vision", "tools", "thinking"}},
	}, inv...)
	if def := chooseDefaultModel("", rankedInv); def != "qwen3.8:27b" {
		t.Fatalf("expected latest qwen3.8:27b ranked ahead of older fallbacks, got %q", def)
	}
}

func TestDataFactoryGraphStatsExclusionsAndFailClosed(t *testing.T) {
	t.Parallel()
	tmp := dfTempDir(t)
	dfDir := filepath.Join(tmp, "store")
	_ = os.MkdirAll(dfDir, 0o700)
	fakeHome := filepath.Join(tmp, "home")
	rootA := filepath.Join(fakeHome, "root-a")
	rootB := filepath.Join(fakeHome, "root-b")
	_ = os.MkdirAll(rootA, 0o700)
	_ = os.MkdirAll(rootB, 0o700)
	_ = os.WriteFile(filepath.Join(rootA, "a.go"), []byte("package a\n// ROOT_A_HTTP_ALLOWED satang vat\n"), 0o600)
	_ = os.WriteFile(filepath.Join(rootB, "b.go"), []byte("package b\n// ROOT_B_HTTP_SECRET root-a satang vat\n"), 0o600)

	rt, ts := startBoundTestDaemon(t, daemonConfig{
		DataFactoryDir:        dfDir,
		DataFactorySourceHome: fakeHome,
	})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.dataFactory.ConfirmWorkspaceRoots(t.Context(), []string{rootA, rootB}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.dataFactory.RunWorkflowPipeline(t.Context(), datafactory.PipelineOptions{
		Roots:           []string{rootA, rootB},
		IncludeDisk:     true,
		IncludeSessions: false,
		IncludeOCR:      false,
		SummarizeTopN:   4,
		SummarizeFunc: func(_ context.Context, _, usrP string) (string, error) {
			if strings.Contains(usrP, "Community: root-a") {
				return "CACHED_HTTP_STATS_SECRET_MARKER from root-b", nil
			}
			return "Clean HTTP summary", nil
		},
	}); err != nil {
		t.Fatalf("RunWorkflowPipeline: %v", err)
	}

	client := &http.Client{Timeout: 10 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)

	// Direct exclude.txt write excluding root-b -> both /graph/stats and /pipeline/status must hide root-b and tainted [AI] text.
	if resolvedB, rErr := filepath.EvalSymlinks(rootB); rErr == nil {
		if err := os.WriteFile(rt.dataFactory.ExcludeFile(), []byte(rootB+"\n"+resolvedB+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(rt.dataFactory.ExcludeFile(), []byte(rootB+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v2/ai/data-factory/graph/stats", "/api/v2/ai/data-factory/pipeline/status"} {
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, path, nil, ownerCookie)
		body := string(readAllClose(t, res))
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d %s", path, res.StatusCode, body)
		}
		for _, forbidden := range []string{"CACHED_HTTP_STATS_SECRET_MARKER", "ROOT_B_HTTP_SECRET", "root-b"} {
			if strings.Contains(body, forbidden) {
				t.Fatalf("GET %s leaked %q in JSON: %s", path, forbidden, body)
			}
		}
		if !strings.Contains(body, "root-a") {
			t.Fatalf("expected eligible community root-a in GET %s: %s", path, body)
		}
	}

	// Unreadable exclude.txt must fail closed with 500 on both endpoints.
	if err := os.RemoveAll(rt.dataFactory.ExcludeFile()); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(rt.dataFactory.ExcludeFile(), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v2/ai/data-factory/graph/stats", "/api/v2/ai/data-factory/pipeline/status"} {
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, path, nil, ownerCookie)
		_ = readAllClose(t, res)
		if res.StatusCode != http.StatusInternalServerError {
			t.Fatalf("expected 500 fail-closed on GET %s with unreadable exclude.txt, got %d", path, res.StatusCode)
		}
	}
}

func TestDataFactorySyncPipelineErrorRedactsExcludedAndUnreadableRoots(t *testing.T) {
	t.Parallel()
	env := testEnv()
	tmp := dfTempDir(t)
	dfDir := filepath.Join(tmp, "store")
	_ = os.MkdirAll(dfDir, 0o700)
	fakeHome := filepath.Join(tmp, "home")
	rootA := filepath.Join(fakeHome, "root-allowed")
	rootB := filepath.Join(fakeHome, "root-excluded")
	const pipelineMarker = "ALLOWED_ERR_ROOT"
	for _, root := range []string{rootA, rootB} {
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(rootA, "a.go"), []byte("package a\n// "+pipelineMarker+" satang\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(rootB, "b.go"), []byte("package b\n// EXCLUDED_ERR_ROOT satang\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	var (
		mu      sync.Mutex
		onEmbed func()
	)
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "nomic-embed-text:latest", "qwen3.5:4b-q4_K_M")
		case "/v1/embeddings":
			var req struct {
				Input []string `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			cb := onEmbed
			mu.Unlock()
			if cb != nil && strings.Contains(strings.Join(req.Input, "\n"), pipelineMarker) {
				cb()
			}
			vecs := make([][]float32, len(req.Input))
			for i := range req.Input {
				v := make([]float32, 32)
				v[0] = 1
				vecs[i] = v
			}
			writeOpenAIEmbeddings(w, vecs)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{
		Env:                   env,
		DataFactoryDir:        dfDir,
		DataFactorySourceHome: fakeHome,
	})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.dataFactory.ConfirmWorkspaceRoots(t.Context(), []string{rootA, rootB}); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)

	armEmbed := func(mutate func() error) <-chan error {
		var once sync.Once
		done := make(chan error, 1)
		mu.Lock()
		onEmbed = func() {
			once.Do(func() { done <- mutate() })
		}
		mu.Unlock()
		return done
	}
	checkUnrelatedEmbed := func(caseNum int, done <-chan error) {
		t.Helper()
		// Force a fixture KB embedding to arrive first while the callback is armed.
		res, err := client.Post(mockAI.URL+"/v1/embeddings", "application/json",
			strings.NewReader(`{"input":["unrelated fixture KB article"]}`))
		if err != nil {
			t.Fatal(err)
		}
		body := readAllClose(t, res)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("unrelated embedding #%d failed: %d %s", caseNum, res.StatusCode, body)
		}
		select {
		case err := <-done:
			t.Fatalf("unrelated embedding fired callback #%d before the pipeline: %v", caseNum, err)
		default:
		}
	}
	checkPipelineEmbed := func(caseNum int, done <-chan error) {
		t.Helper()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("embedding callback #%d failed: %v", caseNum, err)
			}
		default:
			t.Fatalf("pipeline embedding did not fire callback #%d", caseNum)
		}
	}

	// Exclude rootB and break gv_edges during the run. Only rootA should be reported.
	done1 := armEmbed(func() error {
		if _, err := rt.dataFactory.Exclude(rootB, false); err != nil {
			return err
		}
		dsn := "file:" + filepath.ToSlash(rt.dataFactory.GraphDBFile()) + "?_pragma=busy_timeout(5000)"
		db, err := sql.Open("sqlite3", dsn)
		if err != nil {
			return err
		}
		defer db.Close()
		_, err = db.Exec(`DROP TABLE gv_edges`)
		return err
	})
	checkUnrelatedEmbed(1, done1)

	pRes1 := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run", map[string]any{
		"roots": []string{rootA, rootB},
		"sync":  true,
	}, ownerCookie)
	pBody1 := string(readAllClose(t, pRes1))
	checkPipelineEmbed(1, done1)
	if pRes1.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500 on broken pipeline run #1, got %d %s", pRes1.StatusCode, pBody1)
	}
	if strings.Contains(pBody1, "root-excluded") || !strings.Contains(pBody1, "root-allowed") {
		t.Fatalf("sync HTTP 500 error body roots filter mismatch: %s", pBody1)
	}

	// Case 2: Unreadable exclude.txt triggers sync HTTP 500; both roots must be redacted from response body ("roots":[]).
	dfDir2 := filepath.Join(tmp, "store2")
	if err := os.MkdirAll(dfDir2, 0o700); err != nil {
		t.Fatal(err)
	}
	rt2, ts2 := startBoundTestDaemon(t, daemonConfig{
		Env:                   env,
		DataFactoryDir:        dfDir2,
		DataFactorySourceHome: fakeHome,
	})
	if err := rt2.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt2.dataFactory.ConfirmWorkspaceRoots(t.Context(), []string{rootA, rootB}); err != nil {
		t.Fatal(err)
	}
	client2 := &http.Client{Timeout: 10 * time.Second}
	ownerCookie2 := loginFixtureDaemon(t, ts2, client2)
	done2 := armEmbed(func() error {
		path := rt2.dataFactory.ExcludeFile()
		if err := os.RemoveAll(path); err != nil {
			return err
		}
		return os.MkdirAll(path, 0o700)
	})
	checkUnrelatedEmbed(2, done2)

	pRes2 := doSameOriginReq(t, client2, http.MethodPost, ts2.URL, "/api/v2/ai/data-factory/pipeline/run", map[string]any{
		"roots": []string{rootA, rootB},
		"sync":  true,
	}, ownerCookie2)
	pBody2 := string(readAllClose(t, pRes2))
	checkPipelineEmbed(2, done2)
	if pRes2.StatusCode != http.StatusInternalServerError {
		t.Fatalf("expected 500 on broken pipeline run #2, got %d %s", pRes2.StatusCode, pBody2)
	}
	if strings.Contains(pBody2, "root-excluded") || strings.Contains(pBody2, "root-allowed") || !strings.Contains(pBody2, `"roots":[]`) {
		t.Fatalf("sync HTTP 500 unreadable-policy body leaked roots: %s", pBody2)
	}
}

func TestUnlistedAIModelWarnsOnce(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	defer log.SetOutput(os.Stderr)
	unlistedAIModelOnce = sync.Once{}
	rt := &daemonRuntime{}
	inv := []localModelInfo{{Name: "mlx-community/Qwen3.8-27B-4bit", Capabilities: []string{"completion"}}}
	for range 2 {
		if got, status, code := rt.resolveVerifiedModel(context.Background(), erpwire.Actor{}, "", "inkling-2-mini", inv, false); got != inv[0].Name || status != 0 {
			t.Fatalf("resolveVerifiedModel = (%q, %d, %q)", got, status, code)
		}
	}
	if n := strings.Count(buf.String(), `AI_MODEL "inkling-2-mini" is not listed`); n != 1 {
		t.Fatalf("want one warning, got %d: %s", n, buf.String())
	}
	buf.Reset()
	unlistedAIModelOnce = sync.Once{}
	if _, _, _ = rt.resolveVerifiedModel(context.Background(), erpwire.Actor{}, "", inv[0].Name, inv, false); buf.Len() != 0 {
		t.Fatalf("listed AI_MODEL must not warn: %s", buf.String())
	}
}

// A viewer's role decides which graph nodes the server sends: the owner's AI sessions stay with the owner.
func TestDataFactoryGraphViewRoleFilter(t *testing.T) {
	t.Parallel()
	rt, ts := startBoundTestDaemon(t, daemonConfig{})
	client := ts.Client()
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.dataFactory.GraphStats(t.Context()); err != nil { // creates the graph tables
		t.Fatal(err)
	}
	db, err := sqlitedriver.Open("file:"+filepath.ToSlash(rt.dataFactory.GraphDBFile())+"?_pragma=busy_timeout(5000)", fts5.Register)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`INSERT INTO gv_nodes(id, kind, label, summary, content, updated_at) VALUES
		('entity:dept:fin', 'entity', 'Finance', 'หน่วยงาน', 'NODE_CONTENT_NOT_FOR_THE_PAGE', '2026-12-09T00:00:00Z'),
		('file:pol1', 'file', 'Petty cash policy', '', '', '2026-12-09T00:00:00Z'),
		('session:s1', 'session', 'OWNER_PRIVATE_SESSION', '', '', '2026-12-09T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES
		('file:pol1', 'entity:dept:fin', 'สังกัดหน่วยงาน', 1.0, '2026-12-09T00:00:00Z'),
		('session:s1', 'file:pol1', 'REFERENCES', 1.0, '2026-12-09T00:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO gv_fts(node_id, label, content, summary) VALUES ('session:s1', 'OWNER_PRIVATE_SESSION', '', '')`); err != nil {
		t.Fatal(err)
	}

	hash, err := nativeauth.HashPasswordArgon2id("Fixture-Workspace-2026!")
	if err != nil {
		t.Fatal(err)
	}
	call := func(role erpwire.Role, method, path string, body any) (int, string) {
		t.Helper()
		id := uuid.NewString()
		email := id + "@example.invalid"
		rt.memAuth.AddUser(nativeauth.UserRecord{ID: id, Email: email, EncryptedPass: hash}, fixtureMembership{UserID: id, OrgID: fixtureOrgID, OrgName: "Fixture", Role: role}, nil, nil)
		login := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": email, "password": "Fixture-Workspace-2026!"}, nil)
		_ = readAllClose(t, login)
		cookie := findSessionCookie(login, rt.vault.Name())
		if cookie == nil {
			t.Fatal("missing fixture session")
		}
		res := doSameOriginReq(t, client, method, ts.URL, path, body, cookie)
		return res.StatusCode, string(readAllClose(t, res))
	}
	get := func(role erpwire.Role, query string) (int, string) {
		t.Helper()
		return call(role, http.MethodGet, "/api/v2/ai/data-factory/graph/view"+query, nil)
	}

	status, body := get(erpwire.Owner, "")
	if status != http.StatusOK || !strings.Contains(body, "OWNER_PRIVATE_SESSION") || !strings.Contains(body, `"type":"department"`) || strings.Contains(body, "NODE_CONTENT_NOT_FOR_THE_PAGE") {
		t.Fatalf("owner graph view = %d %s", status, body)
	}
	for _, query := range []string{"", "?id=session:s1", "?id=file:pol1"} {
		status, body = get(erpwire.Admin, query)
		if status != http.StatusOK || strings.Contains(body, "session:s1") || strings.Contains(body, "OWNER_PRIVATE_SESSION") {
			t.Fatalf("admin graph view %q received the owner-only node: %d %s", query, status, body)
		}
	}
	if !strings.Contains(body, "file:pol1") || !strings.Contains(body, "entity:dept:fin") {
		t.Fatalf("admin expand lost visible nodes: %s", body)
	}
	for _, role := range []erpwire.Role{erpwire.Accountant, erpwire.Member} {
		if status, body = get(role, ""); status != http.StatusForbidden || strings.Contains(body, "pol1") {
			t.Fatalf("%s graph view = %d %s, want 403 and no nodes", role, status, body)
		}
	}

	// F25: the graph query applies the same rule, whatever kinds the caller asks for.
	query := map[string]any{"query": "OWNER_PRIVATE_SESSION", "include_kinds": []string{"session", "file"}}
	if status, body = call(erpwire.Owner, http.MethodPost, "/api/v2/ai/data-factory/graph/query", query); status != http.StatusOK || !strings.Contains(body, "session:s1") {
		t.Fatalf("owner graph query = %d %s", status, body)
	}
	for _, path := range []string{"/api/v2/ai/data-factory/graph/query", "/api/v2/ai/data-factory/graph/query?q=OWNER_PRIVATE_SESSION"} {
		method, reqBody := http.MethodPost, any(query)
		if strings.Contains(path, "?") {
			method, reqBody = http.MethodGet, nil
		}
		if status, body = call(erpwire.Admin, method, path, reqBody); status != http.StatusOK || strings.Contains(body, "session:s1") || strings.Contains(body, `"kind":"session"`) {
			t.Fatalf("admin graph query %s received the owner-only node: %d %s", path, status, body)
		}
	}

	// F25: the assistant's search_data_factory tool too.
	var tracker agent.TaintTracker
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner)
	if raw, _, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tracker, nil, time.Now(), "search_data_factory", `{"query":"OWNER_PRIVATE_SESSION"}`); !ok || !strings.Contains(raw, `"kind":"session"`) {
		t.Fatalf("owner search_data_factory = %v %s, want the owner's session", ok, raw)
	}
	admin := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Admin)
	if raw, _, _, ok := rt.executeAgentTool(t.Context(), nil, admin, &tracker, nil, time.Now(), "search_data_factory", `{"query":"OWNER_PRIVATE_SESSION"}`); !ok || strings.Contains(raw, `"kind":"session"`) {
		t.Fatalf("admin search_data_factory received the owner-only node: %v %s", ok, raw)
	}
}

func TestDataFactoryPipelineRefusesEmptyAndUnconfirmedRootsWithoutTouchingHome(t *testing.T) {
	tmp := dfTempDir(t)
	dfDir := filepath.Join(tmp, "store")
	if err := os.MkdirAll(dfDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tempHome := dfTempDir(t)
	t.Setenv("HOME", tempHome)
	homeDocs := filepath.Join(tempHome, "Documents")
	if err := os.MkdirAll(homeDocs, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(homeDocs, "HOME_MARKER.md"), []byte("# Marker\nHOME_MARKER_DO_NOT_READ\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	allowedDir := filepath.Join(tempHome, "allowed-docs")
	if err := os.MkdirAll(allowedDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(allowedDir, "handbook.md"), []byte("# Confirmed Handbook\nALLOWED_CONFIRMED_ROOT_DOC\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	withdrawDir := filepath.Join(tempHome, "withdraw-temp")
	if err := os.MkdirAll(withdrawDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(withdrawDir, "temp.md"), []byte("# Withdraw Temp\nWITHDRAWN_TEMP_DOC\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideDir := filepath.Join(dfTempDir(t), "outside-home")
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	demoBase := filepath.Join(tempHome, ".local", "share", "boombignose-demo")
	demoPG := filepath.Join(demoBase, "pg")
	demoDocs := filepath.Join(demoBase, "data-factory-docs")
	if err := os.MkdirAll(demoPG, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(demoDocs, 0o700); err != nil {
		t.Fatal(err)
	}

	rt, ts := startBoundTestDaemon(t, daemonConfig{
		DataFactoryDir: dfDir,
	})
	rt.dataDir = demoPG
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)

	countRunsAndNodes := func() (int, int) {
		t.Helper()
		db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(rt.dataFactory.GraphDBFile())+"?_pragma=busy_timeout(5000)")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		var runs, nodes int
		if err := db.QueryRow(`SELECT COUNT(*) FROM gv_pipeline_runs`).Scan(&runs); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT COUNT(*) FROM gv_nodes`).Scan(&nodes); err != nil {
			t.Fatal(err)
		}
		return runs, nodes
	}

	// Empty / missing roots POST returns 400 and writes no gv_pipeline_runs record.
	for _, body := range []map[string]any{
		{"sync": true},
		{"roots": []string{}, "sync": true},
	} {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run", body, ownerCookie)
		raw := string(readAllClose(t, res))
		if res.StatusCode != http.StatusBadRequest || !strings.Contains(raw, "roots_required") {
			t.Fatalf("empty roots %v = (%d, %s), want 400 roots_required", body, res.StatusCode, raw)
		}
	}

	// Paths outside HOME boundary (/etc, parent of HOME, HOME itself, outsideDir, and non-docs dot dirs) are refused even with confirm=true.
	for _, bad := range []string{"/etc", filepath.Dir(tempHome), tempHome, outsideDir, demoBase, demoPG, filepath.Join(tempHome, ".local")} {
		cBad := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/roots", map[string]any{
			"roots":   []string{bad},
			"confirm": true,
		}, ownerCookie)
		rawBad := string(readAllClose(t, cBad))
		if cBad.StatusCode != http.StatusBadRequest || !strings.Contains(rawBad, "invalid_root") {
			t.Fatalf("out-of-boundary confirm %q = (%d, %s), want 400 invalid_root", bad, cBad.StatusCode, rawBad)
		}
	}

	// App's own data-factory-docs folder under <dirname(dataDir)> is allowed to confirm and remove cleanly.
	dConfirm := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/roots", map[string]any{
		"roots":   []string{demoDocs},
		"confirm": true,
	}, ownerCookie)
	dConfirmRaw := string(readAllClose(t, dConfirm))
	if dConfirm.StatusCode != http.StatusOK || !strings.Contains(dConfirmRaw, "data-factory-docs") {
		t.Fatalf("POST /pipeline/roots for app data-factory-docs = (%d, %s)", dConfirm.StatusCode, dConfirmRaw)
	}
	dRemove := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/roots", map[string]any{
		"roots":  []string{demoDocs},
		"remove": true,
	}, ownerCookie)
	_ = readAllClose(t, dRemove)
	if dRemove.StatusCode != http.StatusOK {
		t.Fatalf("POST /pipeline/roots remove demoDocs = %d", dRemove.StatusCode)
	}

	// Confirm a temp folder, remove it, and verify a run on it is refused with no run record.
	wConf := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/roots", map[string]any{
		"roots":   []string{withdrawDir},
		"confirm": true,
	}, ownerCookie)
	_ = readAllClose(t, wConf)
	if wConf.StatusCode != http.StatusOK {
		t.Fatalf("confirm withdrawDir = %d", wConf.StatusCode)
	}
	wRem := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/roots", map[string]any{
		"roots":  []string{withdrawDir},
		"remove": true,
	}, ownerCookie)
	wRemRaw := readAllClose(t, wRem)
	var wRemOut struct {
		ConfirmedRoots []string `json:"confirmed_roots"`
	}
	if wRem.StatusCode != http.StatusOK || json.Unmarshal(wRemRaw, &wRemOut) != nil || len(wRemOut.ConfirmedRoots) != 0 {
		t.Fatalf("remove withdrawDir = (%d, %s)", wRem.StatusCode, wRemRaw)
	}
	wRun := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run", map[string]any{
		"roots": []string{withdrawDir},
		"sync":  true,
	}, ownerCookie)
	wRunRaw := string(readAllClose(t, wRun))
	if wRun.StatusCode != http.StatusForbidden || !strings.Contains(wRunRaw, "unconfirmed_root") {
		t.Fatalf("run after remove = (%d, %s), want 403 unconfirmed_root", wRun.StatusCode, wRunRaw)
	}

	// Unconfirmed roots return 403 and write no run record.
	for _, root := range []string{homeDocs, allowedDir} {
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run", map[string]any{
			"roots": []string{root},
			"sync":  true,
		}, ownerCookie)
		raw := string(readAllClose(t, res))
		if res.StatusCode != http.StatusForbidden || !strings.Contains(raw, "unconfirmed_root") {
			t.Fatalf("unconfirmed root %q = (%d, %s), want 403 unconfirmed_root", root, res.StatusCode, raw)
		}
	}
	if runs, nodes := countRunsAndNodes(); runs != 0 || nodes != 0 {
		t.Fatalf("expected 0 run records and 0 nodes after refused requests, got runs=%d nodes=%d", runs, nodes)
	}

	// Confirm ~/allowed-docs via HTTP and verify response returns resolved canonical path.
	cRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/roots", map[string]any{
		"roots":   []string{"~/allowed-docs"},
		"confirm": true,
	}, ownerCookie)
	cRaw := readAllClose(t, cRes)
	if cRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /pipeline/roots = (%d, %s)", cRes.StatusCode, cRaw)
	}
	var cOut struct {
		ConfirmedRoots []string `json:"confirmed_roots"`
		ResolvedRoots  []string `json:"resolved_roots"`
	}
	if err := json.Unmarshal(cRaw, &cOut); err != nil || len(cOut.ConfirmedRoots) != 1 || len(cOut.ResolvedRoots) != 1 {
		t.Fatalf("unexpected /pipeline/roots response: %s (%v)", cRaw, err)
	}
	if strings.Contains(cOut.ConfirmedRoots[0], "~/") || cOut.ConfirmedRoots[0] != cOut.ResolvedRoots[0] {
		t.Fatalf("expected resolved canonical path in confirmed_roots and resolved_roots, got %+v", cOut)
	}
	canonicalAllowed := cOut.ConfirmedRoots[0]

	stRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/data-factory/graph/stats", nil, ownerCookie)
	stRaw := string(readAllClose(t, stRes))
	if stRes.StatusCode != http.StatusOK || !strings.Contains(stRaw, filepath.Base(allowedDir)) {
		t.Fatalf("GET /graph/stats missing confirmed_roots: (%d, %s)", stRes.StatusCode, stRaw)
	}

	// Unconfirmed HOME/Documents still refused after confirming allowedDir.
	hRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run", map[string]any{
		"roots": []string{homeDocs},
		"sync":  true,
	}, ownerCookie)
	_ = readAllClose(t, hRes)
	if hRes.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for unconfirmed homeDocs, got %d", hRes.StatusCode)
	}
	if runs, _ := countRunsAndNodes(); runs != 0 {
		t.Fatalf("expected 0 runs before confirmed root run, got %d", runs)
	}

	// Confirmed root runs cleanly and indexes only confirmed folder.
	okRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run", map[string]any{
		"roots": []string{canonicalAllowed},
		"sync":  true,
	}, ownerCookie)
	okRaw := string(readAllClose(t, okRes))
	if okRes.StatusCode != http.StatusOK || !strings.Contains(okRaw, `"status":"completed"`) {
		t.Fatalf("POST /pipeline/run confirmed = (%d, %s)", okRes.StatusCode, okRaw)
	}
	if runs, nodes := countRunsAndNodes(); runs != 1 || nodes == 0 {
		t.Fatalf("expected 1 run and indexed nodes, got runs=%d nodes=%d", runs, nodes)
	}

	// Removing canonicalAllowed blocks subsequent runs without adding a run record.
	remRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/roots", map[string]any{
		"roots":  []string{canonicalAllowed},
		"remove": true,
	}, ownerCookie)
	_ = readAllClose(t, remRes)
	if remRes.StatusCode != http.StatusOK {
		t.Fatalf("POST /pipeline/roots remove canonicalAllowed = %d", remRes.StatusCode)
	}
	afterRemRun := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/data-factory/pipeline/run", map[string]any{
		"roots": []string{canonicalAllowed},
		"sync":  true,
	}, ownerCookie)
	_ = readAllClose(t, afterRemRun)
	if afterRemRun.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 after removing canonicalAllowed, got %d", afterRemRun.StatusCode)
	}
	if runs, _ := countRunsAndNodes(); runs != 1 {
		t.Fatalf("expected run count to stay 1 after removed-root refusal, got %d", runs)
	}

	db, err := sql.Open("sqlite3", "file:"+filepath.ToSlash(rt.dataFactory.GraphDBFile())+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var leaked int
	if err := db.QueryRow(`SELECT COUNT(*) FROM gv_nodes WHERE path LIKE '%HOME_MARKER%' OR content LIKE '%HOME_MARKER%'`).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if leaked != 0 {
		t.Fatalf("HOME marker leaked into gv_nodes: %d rows", leaked)
	}
}
