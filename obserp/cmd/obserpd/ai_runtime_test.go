package main

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/nativeauth"
	"github.com/google/uuid"
)

func TestOpenAIV1LlamaServerAndMLXChatRAGOCR(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var (
		mu             sync.Mutex
		sawSlot        bool
		sawCachePrompt bool
		sawEmbedCall   bool
		chatModel      string
		graphAsData    bool
	)
	mockOpenAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			_, _ = io.WriteString(w, `{"data":[
				{"id":"qwen3-4b-gguf"},
				{"id":"nomic-embed-gguf"},
				{"id":"qwen3-vl-4b"},
				{"id":"cloud-leak-model"}
			]}`)
		case "/v1/embeddings":
			mu.Lock()
			sawEmbedCall = true
			mu.Unlock()
			var req struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			type embItem struct {
				Index     int       `json:"index"`
				Embedding []float32 `json:"embedding"`
			}
			vec := make([]float32, 32)
			for i := range vec {
				vec[i] = 0.25
			}
			items := make([]embItem, len(req.Input))
			for i := range req.Input {
				items[i] = embItem{Index: i, Embedding: vec}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": items})
		case "/v1/chat/completions":
			var req struct {
				Model       string           `json:"model"`
				Stream      bool             `json:"stream"`
				IDSlot      *int             `json:"id_slot"`
				CachePrompt *bool            `json:"cache_prompt"`
				Messages    []map[string]any `json:"messages"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			mu.Lock()
			chatModel = req.Model
			for _, message := range req.Messages {
				if content, _ := message["content"].(string); strings.Contains(content, "<local_graph_vector_context>") && strings.Contains(content, "GraphFixtureMarker") {
					if message["role"] != "user" {
						t.Errorf("graph excerpt arrived as %v", message["role"])
					}
					graphAsData = true
				}
			}
			if req.IDSlot != nil && *req.IDSlot >= 0 {
				sawSlot = true
			}
			if req.CachePrompt != nil && *req.CachePrompt {
				sawCachePrompt = true
			}
			mu.Unlock()

			if !req.Stream {
				// Vision OCR or structured extraction response
				msgText := `{"vendor":"Siam Coffee Co","documentNumber":"INV-2026-99","totalSatang":10700}`
				if len(req.Messages) > 0 {
					if sys, ok := req.Messages[0]["content"].(string); ok && strings.Contains(sys, "transcriber") {
						msgText = "Siam Coffee Co\nDoc: INV-2026-99\nTotal: 107.00"
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"choices": []map[string]any{{
						"message": map[string]any{
							"role":    "assistant",
							"content": msgText,
						},
					}},
				})
				return
			}

			w.Header().Set("Content-Type", "text/event-stream")
			flusher, _ := w.(http.Flusher)
			for _, line := range []string{
				`data: {"choices":[{"delta":{"reasoning_content":"Checking llama.cpp slot..."}}]}`,
				`data: {"choices":[{"delta":{"content":"ตอบกลับผ่าน "}}]}`,
				`data: {"choices":[{"delta":{"content":"llama.cpp Metal สำเร็จ"}}]}`,
				`data: [DONE]`,
			} {
				_, _ = io.WriteString(w, line+"\n\n")
				if flusher != nil {
					flusher.Flush()
				}
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockOpenAI.Close()

	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockOpenAI.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	if err := rt.dataFactory.UpsertMemoryNode(t.Context(), "task:test", "GraphFixtureMarker", "GraphFixtureMarker", "GraphFixtureMarker", nil, nil); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)

	// 1. /api/v2/ai/status reports provider=llamacpp, protocol=openai, and filters cloud models.
	res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/status", nil, cookie)
	statusBody := string(readAllClose(t, res))
	if res.StatusCode != http.StatusOK || !strings.Contains(statusBody, `"provider":"llamacpp"`) ||
		!strings.Contains(statusBody, `"protocol":"openai"`) ||
		!strings.Contains(statusBody, "qwen3-4b-gguf") ||
		strings.Contains(statusBody, "cloud-leak-model") {
		t.Fatalf("unexpected llamacpp /api/v2/ai/status: %d %s", res.StatusCode, statusBody)
	}

	// 2. RAG index & search call /v1/embeddings cleanly.
	ragIdxRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/rag/index", map[string]any{"limit": 10}, cookie)
	ragIdxBody := string(readAllClose(t, ragIdxRes))
	if ragIdxRes.StatusCode != http.StatusOK {
		t.Fatalf("rag/index = %d %s", ragIdxRes.StatusCode, ragIdxBody)
	}
	ragSearchRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/rag/search?q=coffee", nil, cookie)
	ragSearchBody := string(readAllClose(t, ragSearchRes))
	if ragSearchRes.StatusCode != http.StatusOK || !sawEmbedCall {
		t.Fatalf("rag/search = %d embed=%v %s", ragSearchRes.StatusCode, sawEmbedCall, ragSearchBody)
	}

	// 3. Streaming chat passes id_slot & cache_prompt and translates SSE to NDJSON.
	chatRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"model":   "qwen3-4b-gguf",
		"message": "วิเคราะห์ยอดขายล่าสุด GraphFixtureMarker หน่อยครับ",
		"scope":   "erp",
	}, cookie)
	defer chatRes.Body.Close()
	if chatRes.StatusCode != http.StatusOK {
		t.Fatalf("chat = %d", chatRes.StatusCode)
	}
	var sawMetaProvider, sawThinking, sawToken, sawDone bool
	sc := bufio.NewScanner(chatRes.Body)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev map[string]any
		if json.Unmarshal([]byte(line), &ev) != nil {
			continue
		}
		switch ev["type"] {
		case "meta":
			if ev["tainted"] != true {
				t.Error("expected graph context to taint the turn")
			}
			if ev["provider"] == "llamacpp" {
				sawMetaProvider = true
			}
		case "thinking":
			sawThinking = true
		case "token":
			sawToken = true
		case "done":
			sawDone = true
		}
	}
	mu.Lock()
	if !graphAsData {
		t.Error("expected graph excerpts in a data message")
	}
	gotSlot, gotCache, gotModel := sawSlot, sawCachePrompt, chatModel
	mu.Unlock()
	if !sawMetaProvider || !sawThinking || !sawToken || !sawDone || !gotSlot || !gotCache || gotModel != "qwen3-4b-gguf" {
		t.Fatalf("SSE->NDJSON or llama params mismatch: meta=%v think=%v tok=%v done=%v slot=%v cache=%v model=%q",
			sawMetaProvider, sawThinking, sawToken, sawDone, gotSlot, gotCache, gotModel)
	}

	// A different workspace owner may chat but must receive no local graph context.
	uid := uuid.NewString()
	email := "other-owner@example.invalid"
	pw := "Other-Workspace-2026!"
	hash, err := nativeauth.HashPasswordArgon2id(pw)
	if err != nil {
		t.Fatal(err)
	}
	rt.memAuth.AddUser(nativeauth.UserRecord{ID: uid, Email: email, EncryptedPass: hash}, fixtureMembership{UserID: uid, OrgID: uuid.NewString(), OrgName: "Other", Role: erpwire.Owner}, nil, nil)
	login := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{"email": email, "password": pw}, nil)
	_ = readAllClose(t, login)
	other := findSessionCookie(login, rt.vault.Name())
	if other == nil {
		t.Fatal("missing other owner session")
	}
	mu.Lock()
	graphAsData = false
	mu.Unlock()
	otherChat := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]string{"message": "GraphFixtureMarker"}, other)
	otherBody := string(readAllClose(t, otherChat))
	if otherChat.StatusCode != http.StatusOK || !strings.Contains(otherBody, `"graph_vector_tokens":0`) || strings.Contains(otherBody, "task:test") {
		t.Fatal("unexpected graph metadata for other workspace")
	}
	mu.Lock()
	if graphAsData {
		t.Error("foreign workspace graph reached the model")
	}
	mu.Unlock()

	// 4. Non-loopback AI_BASE_URL fails closed.
	rt.env.AIBaseURL = "https://api.openai.com"
	badRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{"message": "hi"}, cookie)
	_ = badRes.Body.Close()
	if badRes.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 for remote AI_BASE_URL, got %d", badRes.StatusCode)
	}
}

func TestMLXPreSendContextGuardRefusesOversizedPrompt(t *testing.T) {
	t.Parallel()
	env := testEnv()
	calledUpstream := false
	mockMLX := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-4b-mlx"}]}`)
			return
		}
		calledUpstream = true
		http.Error(w, "should not be called", http.StatusBadRequest)
	}))
	defer mockMLX.Close()

	env.AIProvider = "mlx"
	env.MLXHost = mockMLX.URL
	env.MLXCtxSize = "2048"

	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)

	hugeMsg := strings.Repeat("บัญชีไทยทดสอบขนาดบริบท ", 450)
	chatRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
		"model":   "qwen3-4b-mlx",
		"message": hugeMsg,
		"scope":   "general",
	}, cookie)
	body := string(readAllClose(t, chatRes))
	if chatRes.StatusCode != http.StatusOK || !strings.Contains(body, "context_limit_exceeded") {
		t.Fatalf("expected context_limit_exceeded stream error, got %d %s", chatRes.StatusCode, body)
	}
	if calledUpstream {
		t.Fatal("oversized MLX prompt must be blocked before calling upstream server")
	}
}

func TestHuggingFaceModelPullVerifyListAndDelete(t *testing.T) {
	t.Parallel()
	validGGUF := append([]byte("GGUF"), []byte("\x03\x00\x00\x00test-weights-payload")...)
	sum := sha256.Sum256(validGGUF)
	validETag := hex.EncodeToString(sum[:])

	hfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/google/gemma-4-E4B-it-qat-q4_0-gguf/resolve/main/gemma-4-E4B_q4_0-it.gguf":
			w.Header().Set("X-Linked-Etag", `"`+validETag+`"`)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(validGGUF)
		case "/evil/bad-magic/resolve/main/fake.gguf":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("NOT_A_GGUF_FILE_HTML"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer hfSrv.Close()

	rt, ts := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	rt.hfBaseURL = hfSrv.URL
	rt.hfHTTPClient = hfSrv.Client()
	client := &http.Client{Timeout: 5 * time.Second}
	ownerCookie := loginFixtureDaemon(t, ts, client)

	// Member cannot pull or delete models (403).
	passHash, err := nativeauth.HashPasswordArgon2id("Member-Pass-2026!")
	if err != nil {
		t.Fatal(err)
	}
	memID := uuid.NewString()
	rt.memAuth.AddUser(
		nativeauth.UserRecord{ID: memID, Email: "member-hf@test.local", EncryptedPass: passHash},
		fixtureMembership{UserID: memID, OrgID: fixtureOrgID, OrgName: fixtureOrgName, Role: erpwire.Member},
		nil,
		nil,
	)
	mLogin := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/auth/login", map[string]string{
		"email": "member-hf@test.local", "password": "Member-Pass-2026!",
	}, nil)
	_ = readAllClose(t, mLogin)
	memberCookie := mLogin.Cookies()[0]
	denyPull := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/models/pull", map[string]any{
		"catalog_id": "gemma4-e4b-gguf",
	}, memberCookie)
	_ = denyPull.Body.Close()
	if denyPull.StatusCode != http.StatusForbidden {
		t.Fatalf("expected member pull 403, got %d", denyPull.StatusCode)
	}

	// Owner rejects path traversal or invalid file extension.
	badSpec := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/models/pull", map[string]any{
		"provider": "llamacpp",
		"hf_repo":  "../../etc/passwd",
		"hf_file":  "model.gguf",
	}, ownerCookie)
	_ = badSpec.Body.Close()
	if badSpec.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected invalid repo 400, got %d", badSpec.StatusCode)
	}

	// Valid curated HF pull verifies GGUF magic + SHA-256 and registers installed model.
	pullRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/models/pull", map[string]any{
		"catalog_id": "gemma4-e4b-gguf",
	}, ownerCookie)
	_ = readAllClose(t, pullRes)
	if pullRes.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 on pull, got %d", pullRes.StatusCode)
	}

	deadline := time.Now().Add(5 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		listRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/models", nil, ownerCookie)
		listBody := string(readAllClose(t, listRes))
		if strings.Contains(listBody, `"status":"ready"`) && strings.Contains(listBody, validETag) {
			ready = true
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !ready {
		t.Fatal("expected Hugging Face GGUF download + SHA-256 verification to reach ready state")
	}

	// Invalid non-GGUF file fails closed and is never installed.
	badMagicRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/models/pull", map[string]any{
		"id":       "fake-bad-gguf",
		"provider": "llamacpp",
		"hf_repo":  "evil/bad-magic",
		"hf_file":  "fake.gguf",
	}, ownerCookie)
	_ = readAllClose(t, badMagicRes)
	if badMagicRes.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202, got %d", badMagicRes.StatusCode)
	}
	failed := false
	deadline2 := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline2) {
		listRes := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/models", nil, ownerCookie)
		listBody := string(readAllClose(t, listRes))
		if strings.Contains(listBody, `"id":"fake-bad-gguf"`) && strings.Contains(listBody, `"status":"failed"`) {
			if strings.Contains(listBody, "valid GGUF magic") {
				failed = true
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !failed {
		t.Fatal("expected non-GGUF magic header check to fail closed")
	}

	// Owner can delete installed model.
	delRes := doSameOriginReq(t, client, http.MethodDelete, ts.URL, "/api/v2/ai/models?id=gemma4-e4b-gguf", nil, ownerCookie)
	_ = readAllClose(t, delRes)
	if delRes.StatusCode != http.StatusOK {
		t.Fatalf("DELETE /api/v2/ai/models = %d", delRes.StatusCode)
	}
}

// A server may send the headers first and the body in a later write; the answer must still be read.
func TestRunLocalSingleChatReadsBodySentAfterHeaders(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(200 * time.Millisecond)
		_, _ = io.WriteString(w, `{"choices":[{"message":{"content":"ok"}}]}`)
	}))
	defer srv.Close()

	got, _, err := (&daemonRuntime{}).runLocalSingleChat(t.Context(), localAIBackend{Provider: "mlx", Protocol: "openai", Origin: srv.URL}, "m",
		[]map[string]any{{"role": "user", "content": "x"}}, nil, time.Minute, nil)
	if err != nil || got != "ok" {
		t.Fatalf("runLocalSingleChat = %q, %v; want the body sent after the headers", got, err)
	}
}

func TestHuggingFaceMLXPullIsPinnedToCatalogRevision(t *testing.T) {
	t.Parallel()
	var spec hfCatalogModel
	for _, m := range curatedHFCatalog {
		if m.HFRepo == datafactory.DefaultMLXChat {
			spec = m
		}
	}
	if !regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(spec.Revision) {
		t.Fatalf("default MLX chat %q must pin a commit sha, got %q", datafactory.DefaultMLXChat, spec.Revision)
	}
	cfg := []byte(`{"model_type":"qwen3_5"}`)
	var paths []string
	hfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case "/api/models/" + spec.HFRepo + "/tree/" + spec.Revision:
			_ = json.NewEncoder(w).Encode([]map[string]any{{"type": "file", "path": "config.json", "size": len(cfg)}})
		case "/" + spec.HFRepo + "/resolve/" + spec.Revision + "/config.json":
			_, _ = w.Write(cfg)
		default:
			http.NotFound(w, r)
		}
	}))
	defer hfSrv.Close()
	rt := &daemonRuntime{hfBaseURL: hfSrv.URL, hfHTTPClient: hfSrv.Client()}
	dir := t.TempDir()
	if err := rt.downloadHFMLXModel(context.Background(), dir, spec, &hfDownloadJob{}, time.Now); err != nil {
		t.Fatalf("pinned pull failed (requests %v): %v", paths, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "manifests", spec.ID+".json"))
	if err != nil || !strings.Contains(string(raw), spec.Revision) {
		t.Fatalf("manifest must record the pinned revision: %s %v", raw, err)
	}
}
