package main

import (
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/hospitalrag"
)

// EmbedMLX checks cancellation on entry, before looking up a model or starting a worker.
type canceledEmbedProbe struct {
	context.Context
	called bool
}

func (p *canceledEmbedProbe) Err() error {
	p.called = true
	return p.Context.Err()
}

func TestD2BEmbedScreensWholeBatch(t *testing.T) {
	env := testEnv()
	calls := kbStubEmbedder(t, env, func(context.Context, []string) bool { return true })
	rt := &daemonRuntime{dataFactory: &datafactory.Store{}}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		name  string
		texts []string
		allow bool
	}{
		{"Thai HN", []string{"ลาป่วย HN ๖๕๑๑๘๗"}, false},
		{"English AN", []string{"leave AN 651187"}, false},
		{"Thai CID", []string{"เลขประจำตัวประชาชน 1101700230708"}, false},
		{"mixed", []string{"leave policy", "ลาป่วย AN 651187"}, false},
		{"split", []string{"HN", "651187"}, false},
		{"clean", []string{"ลาป่วยต้องยื่นใบรับรองแพทย์กี่วัน", "leave policy"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			probe := &canceledEmbedProbe{Context: ctx}
			if v, ok := rt.embedTextsBackend(probe, localAIBackend{Protocol: mlxEmbedProtocol}, "stub", tc.texts); ok || v != nil || probe.called != tc.allow {
				t.Errorf("MLX called = %v, want %v, success = %v", probe.called, tc.allow, ok)
			}
			calls.Store(0)
			v, ok := rt.embedTextsBackend(t.Context(), localAIBackend{Protocol: "openai", Origin: env.AIBaseURL}, "stub", tc.texts)
			if tc.allow {
				if !ok || calls.Load() != 1 || len(v) != len(tc.texts) {
					t.Error("clean HTTP batch did not produce one vector per input")
				}
			} else if ok || calls.Load() != 0 || v != nil {
				t.Error("refused HTTP batch reached the embedder or returned vectors")
			}
		})
	}
}

func TestD2BLegacyKBChunkRefusedBeforeEmbedding(t *testing.T) {
	env := testEnv()
	calls := kbStubEmbedder(t, env, func(context.Context, []string) bool { return true })
	rt := &daemonRuntime{}
	cand := ragIndexCandidate{SourceKind: kbSourceKind, SourceID: "legacy", Body: "ลาป่วย AN 651187"}
	backend := localAIBackend{Protocol: "openai", Origin: env.AIBaseURL}
	_, rows, ok := rt.knowledgeChunkRows(t.Context(), fixtureOrgID, cand, backend, "stub", "stub")
	if ok || calls.Load() != 0 || len(rows) != 1 || rows[0]["embedding"] != nil {
		t.Error("expected an offsets-only row and no embedding request for the legacy KB article")
	}
}

func TestD2BScreenRAGQuery(t *testing.T) {
	for _, tc := range []struct {
		query string
		want  hospitalrag.Status
	}{
		{"ลาป่วย AN 651187", hospitalrag.RefusedSensitive},
		{"ลาป่วย HN 651187", hospitalrag.RefusedSensitive},
		{d2bUUIDAdmission, hospitalrag.RefusedSensitive},
		{"ลาป่วย AN娘651187", hospitalrag.RefusedSensitive},
		{"ลาป่วย HN ๖๕๑๑๘๗", hospitalrag.RefusedSensitive},
		{"Policy cab00000-0000-4000-8000-000000000001", ""},
		{"ลาป่วยต้องยื่นใบรับรองแพทย์กี่วัน", ""},
		{"sick leave policy", ""},
	} {
		if st, msg := screenRAGQuery(tc.query); st != tc.want || (msg != "") != (tc.want != "") || strings.Contains(msg, "651187") {
			t.Errorf("screenRAGQuery(%q) = %q, %q, want %q", tc.query, st, msg, tc.want)
		}
	}
}

const d2bUUIDAdmission = "ลาป่วย AN 65118700-1234-4abc-8abc-0123456789ab"

func TestD2BBackfillLimitsCleanChunks(t *testing.T) {
	const limit = 16
	for _, refused := range []int{1, 16, 33} {
		t.Run(fmt.Sprint(refused), func(t *testing.T) {
			env := testEnv()
			calls := kbStubEmbedder(t, env, func(_ context.Context, texts []string) bool {
				if len(texts) != limit || strings.Contains(strings.Join(texts, " "), "651187") {
					t.Error("expected one batch of 16 clean texts")
				}
				return true
			})
			var rows []erpwire.Row
			for i := range refused + limit + 1 {
				content := "ลาป่วย AN 651187"
				if i == 0 {
					content = d2bUUIDAdmission
				} else if i >= refused {
					content = "ขั้นตอนการลาป่วย"
				}
				id := fmt.Sprintf("chunk-%02d", i)
				rows = append(rows, erpwire.Row{"id": id, "org_id": fixtureOrgID, "source_kind": "note", "source_id": id, "ordinal": 0,
					"content": content, "created_at": fmt.Sprintf("2026-12-12T01:00:%02dZ", 59-i)})
			}
			rt := &daemonRuntime{erpStore: &memoryERPStore{tables: map[string][]erpwire.Row{"knowledge_chunks": rows}}}
			actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
			rt.backfillChunkEmbeddings(t.Context(), actor, localAIBackend{Protocol: "openai", Origin: env.AIBaseURL}, "stub", "stub", limit)
			if calls.Load() != 1 {
				t.Fatalf("got %d calls, want 1", calls.Load())
			}
			for i, row := range rows {
				want := i >= refused && i < refused+limit
				if (row["embedding"] != nil) != want || (row["embedding_model"] == "stub") != want {
					t.Errorf("row %d should have a vector = %v", i, want)
				}
			}
		})
	}
}

// D2 item 0: a learned chunk refused by the patient-data gate keeps its offsets row with no vector (D3h).
// The RAG backfill must not embed it later; a clean chunk next to it is still embedded.
func TestD2BackfillSkipsPatientChunks(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var mu sync.Mutex
	var sent []string
	kbStubEmbedder(t, env, func(_ context.Context, in []string) bool {
		mu.Lock()
		sent = append(sent, in...)
		mu.Unlock()
		return true
	})
	tmp := t.TempDir()
	rt, _ := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	kbWaitFor(t, 10*time.Second, "the start-up KB indexing", func() bool { return kbAllPublishedIndexed(rt) })
	rt.memERP.mu.Lock()
	rt.memERP.tables["knowledge_chunks"] = append(rt.memERP.tables["knowledge_chunks"],
		erpwire.Row{"id": "d2-phi", "org_id": fixtureOrgID, "source_kind": "note", "source_id": "n-phi", "ordinal": 0,
			"content": "ส่งต่อหอผู้ป่วยใน AN 651187", "created_at": "2026-12-12T02:00:00Z"},
		erpwire.Row{"id": "d2-clean", "org_id": fixtureOrgID, "source_kind": "note", "source_id": "n-clean", "ordinal": 0,
			"content": "แนวทางปฏิบัติเมื่อไฟฟ้าดับ แจ้งทีมวิศวกรรมอาคาร", "created_at": "2026-12-12T01:00:00Z"})
	rt.memERP.mu.Unlock()
	mu.Lock()
	sent = nil
	mu.Unlock()

	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	backend, call, model := rt.embeddingRoute(t.Context())
	if model == "" {
		t.Fatal("no embedder routed")
	}
	rt.backfillChunkEmbeddings(t.Context(), actor, backend, call, model, 16)

	mu.Lock()
	for _, s := range sent {
		if strings.Contains(s, "651187") {
			t.Errorf("the backfill sent a refused chunk to the embedder: %q", s)
		}
	}
	mu.Unlock()
	rt.memERP.mu.RLock()
	defer rt.memERP.mu.RUnlock()
	for _, c := range rt.memERP.tables["knowledge_chunks"] {
		switch stringValue(c["id"]) {
		case "d2-phi":
			if c["embedding"] != nil {
				t.Error("the refused chunk got a vector")
			}
		case "d2-clean":
			if c["embedding"] == nil {
				t.Error("the clean chunk was not backfilled")
			}
		}
	}
}

// D2 F11: a query over 1,000 runes was Invalid in the SOP screen, which the RAG wrapper ignored, so it went on
// to indexing, the embedder and search without a patient check. It is refused before any work.
func TestD2OverlongRAGQueryRefused(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("ขั้นตอนเบิกจ่าย ", 70) + "HN 651187"
	if st, msg := screenRAGQuery(long); st == "" || msg == "" {
		t.Fatalf("an overlong query passed the RAG screen: %q %q", st, msg)
	}
	if st, _ := screenRAGQuery("ขั้นตอนเบิกจ่ายเงินสดย่อย"); st != "" {
		t.Fatalf("an ordinary query was refused: %q", st)
	}
}

// D2 F12: knowledge search ran KB retrieval (and its embedder) before the RAG screen, then returned the hits
// next to the refusal. A refused query gets no hits and its text never reaches the embedder.
func TestD2KnowledgeSearchRefusalReturnsNoHits(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var mu sync.Mutex
	var sent []string
	kbStubEmbedder(t, env, func(_ context.Context, in []string) bool {
		mu.Lock()
		sent = append(sent, in...)
		mu.Unlock()
		return true
	})
	rt, _ := startBoundTestDaemon(t, daemonConfig{Env: env})
	kbWaitFor(t, 10*time.Second, "the start-up KB indexing", func() bool { return kbAllPublishedIndexed(rt) })
	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	if hits, _, err := rt.searchKnowledge(t.Context(), actor, "ลาป่วย ใบรับรองแพทย์"); err != nil || len(hits) == 0 {
		t.Fatalf("control query found nothing: %v %+v", err, hits)
	}
	for _, query := range []string{"ลาป่วย ใบรับรองแพทย์ HN 651187", "ลาป่วย AN 651187", d2bUUIDAdmission} {
		hits, notice, err := rt.searchKnowledge(t.Context(), actor, query)
		if err != nil || notice == "" || len(hits) != 0 {
			t.Fatalf("a refused search returned hits: err=%v notice=%q hits=%+v", err, notice, hits)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	for _, s := range sent {
		if strings.Contains(s, "651187") {
			t.Fatalf("a refused query reached the embedder: %q", s)
		}
	}
}

// D2 F07/F08: a typed question carrying a patient identifier is refused before the route classifier,
// retrieval, the answer model or any stored conversation, like a spoken one (ai_voice.go).
func TestD2TypedPatientQuestionRefusedBeforeModelAndStorage(t *testing.T) {
	env := testEnv()
	var answer string
	var fail bool
	var chatModels []string
	kbMLXServer(t, env, &answer, &fail, &chatModels)
	answer = "ASK"
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	for _, path := range []string{"/api/v2/ai/route", "/api/v2/ai/kb/ask"} {
		for _, q := range []string{"ขอระเบียบลาป่วยของ HN 651187", d2bUUIDAdmission} {
			res := doSameOriginReq(t, client, http.MethodPost, ts.URL, path, map[string]any{"question": q}, employee)
			body := string(readAllClose(t, res))
			if res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(body, `"patient_data_blocked"`) || strings.Contains(body, "651187") {
				t.Errorf("%s: status=%d, want 422 patient_data_blocked without the identifier", path, res.StatusCode)
			}
		}
	}
	if len(chatModels) != 0 {
		t.Errorf("a refused question reached the chat model %d time(s)", len(chatModels))
	}
	rt.memERP.mu.RLock()
	defer rt.memERP.mu.RUnlock()
	for _, table := range []string{"kb_conversations", "kb_messages"} {
		for _, row := range rt.memERP.tables[table] {
			for _, v := range row {
				if s, ok := v.(string); ok && strings.Contains(s, "651187") {
					t.Errorf("%s stored the refused question: %q", table, s)
				}
			}
		}
	}
}

// Commander 12-12 (AU2c round 3): a follow-up made only of generic words keeps the conversation's topic,
// a mixed one keeps it too, and a real topic change does not carry it. A new case is a new row.
func TestD2ThaiFollowUpCarryTable(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	rows := []struct {
		kind, first, follow string
		want                int // the article the follow-up must cite first; for a change, never the old topic
	}{
		{"generic", "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "แล้วต้องทำอย่างไรต่อ", 2},
		{"generic", "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "แล้วยังไงต่อ", 2},
		{"generic", "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "แล้วต้องทำอะไรต่อไป", 1},
		{"generic", "เบิกค่าเดินทางต้องใช้เอกสารอะไรบ้าง", "แล้วต้องทำอย่างไรต่อ", 6},
		{"generic", "จองห้องประชุมอย่างไร", "แล้วยังไงต่อคะ", 14},
		{"generic", "คอมพิวเตอร์เสียต้องแจ้งซ่อมช่องทางไหน", "แล้วต้องทำอย่างไรต่อครับ", 8},
		{"mixed", "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "แล้วถ้าเป็นพนักงานใหม่ล่ะ", 2},
		{"mixed", "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "แล้วถ้าลาไม่หมดล่ะ", 1},
		{"change", "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "จองห้องประชุมอย่างไร", 14},
		{"change", "พนักงานมีสิทธิ์ลาพักร้อนกี่วันต่อปี", "ลืมรหัสผ่านเข้าระบบต้องทำอย่างไร", 3},
		{"change", "จองห้องประชุมอย่างไร", "เชื่อมต่อ Wi-Fi หรือ VPN ของบริษัทอย่างไร", 7},
	}
	for i, r := range rows {
		if own := kbQueryTerms(r.follow); r.kind == "generic" && len(own) > 0 {
			t.Errorf("row %d: generic follow-up %q kept own terms %q that would outweigh the carried topic", i+1, r.follow, own)
		}
		first := kbAsk(t, ts, client, employee, r.first, "")
		follow := kbAsk(t, ts, client, employee, r.follow, first.ConversationID)
		if follow.Refused || len(follow.Citations) == 0 || follow.Citations[0].ArticleID != kbArticleID(r.want) {
			got := "none"
			if len(follow.Citations) > 0 {
				got = follow.Citations[0].Title
			}
			t.Errorf("row %d %s %q after %q: want article %d first, got refused=%t first=%s", i+1, r.kind, r.follow, r.first, r.want, follow.Refused, got)
		}
	}
}

// D2 F11: reindex ignored a body it could not decode and started the default 25-source job anyway.
// An empty POST still indexes the default batch; a malformed, mistyped, unknown or oversized body starts nothing.
func TestD2RAGIndexRejectsInvalidBody(t *testing.T) {
	t.Parallel()
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: testEnv()})
	client := &http.Client{Timeout: 10 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	post := func(body string) (int, string) {
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/api/v2/ai/rag/index", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Origin", ts.URL)
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.AddCookie(cookie)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res.StatusCode, string(readAllClose(t, res))
	}
	for _, body := range []string{"{bad", `{"limit":"25"}`, `{"limit":5,"source":"all"}`, `{"limit":5}{}`, `{"limit":` + strings.Repeat(" ", 9000) + `5}`} {
		if code, out := post(body); code != http.StatusBadRequest || strings.Contains(out, "indexed_sources") {
			t.Errorf("body %.40q: status=%d out=%.200s, want 400 and no job", body, code, out)
		}
	}
	if code, out := post(""); code != http.StatusOK || !strings.Contains(out, "indexed_sources") {
		t.Errorf("empty POST: status=%d out=%.200s, want the default job", code, out)
	}
}

// D2 F10: history rechecked thread ownership only, so a member who lost access to a cited article could
// reopen the answer, its title and snippet. An answer citing an article the caller can no longer read is hidden whole.
func TestD2HistoryHidesAnswerAfterSourceRevoked(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	ask := kbAsk(t, ts, client, employee, "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", "")
	if ask.Refused || len(ask.Citations) == 0 || ask.Citations[0].ArticleID != kbArticleID(2) {
		t.Fatalf("control answer did not cite article 2: %+v", ask)
	}
	get := func() string {
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+ask.ConversationID, nil, employee)
		body := string(readAllClose(t, res))
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET conversation: %d %s", res.StatusCode, body)
		}
		return body
	}
	title := ask.Citations[0].Title
	if body := get(); !strings.Contains(body, title) {
		t.Fatalf("readable history lost its citation %q: %s", title, body)
	}
	rt.memERP.mu.Lock()
	for _, a := range rt.memERP.tables["kb_articles"] {
		if stringValue(a["id"]) == kbArticleID(2) {
			a["status"] = "archived"
		}
	}
	rt.memERP.mu.Unlock()
	body := get()
	if strings.Contains(body, title) || strings.Contains(body, ask.Citations[0].Snippet) || strings.Contains(body, ask.Answer) {
		t.Fatalf("history still shows the answer from a revoked article: %s", body)
	}
	if !strings.Contains(body, "ลาป่วยเกินกี่วัน") {
		t.Fatalf("the caller's own question vanished: %s", body)
	}
}

// Item 314: kb/ask answers from both kb_articles and learned knowledge notes (notes with knowledgeNoteBodyPrefix).
// History reload must keep readable knowledge-note citations (still honoring knowledge_document_acls) instead of
// falsely replacing them with kbSourceGoneTH, and still hide them once ACL revokes the caller's access.
func TestD2HistoryKeepsReadableKnowledgeNoteAndHidesAfterACLRevoked(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	employee := kbLogin(t, ts, client, fixtureKBEmployeeEmail)

	noteID := "99999999-9999-4999-8999-999999999314"
	noteBody := "พนักงานโรงพยาบาลที่ผ่านทดลองงานได้รับสิทธิลาพักร้อนพิเศษประจำปี 12 วันทำการ ตามคู่มือ HR-314"
	rt.memERP.mu.Lock()
	rt.memERP.tables["notes"] = append(rt.memERP.tables["notes"], erpwire.Row{
		"id":         noteID,
		"org_id":     fixtureOrgID,
		"title":      "คู่มือสิทธิลาพักร้อนพนักงาน HR-314",
		"tags":       knowledgeNoteBodyPrefix + noteBody,
		"visibility": "workspace",
		"updated_at": fixtureNow(),
	})
	rt.memERP.tables["knowledge_chunks"] = append(rt.memERP.tables["knowledge_chunks"], erpwire.Row{
		"id":          "99999999-9999-4999-8999-999999999315",
		"org_id":      fixtureOrgID,
		"source_kind": "note",
		"source_id":   noteID,
		"module":      "notes",
		"title":       "คู่มือสิทธิลาพักร้อนพนักงาน HR-314",
		"content":     noteBody,
		"ordinal":     0,
		"updated_at":  fixtureNow(),
	})
	rt.memERP.mu.Unlock()

	ask := kbAsk(t, ts, client, employee, "สิทธิลาพักร้อนพิเศษ HR-314 ได้กี่วันทำการ", "")
	if ask.Refused || len(ask.Citations) == 0 || ask.Citations[0].ArticleID != noteID {
		t.Fatalf("control ask did not cite knowledge note %s: %+v", noteID, ask)
	}
	get := func() string {
		res := doSameOriginReq(t, client, http.MethodGet, ts.URL, "/api/v2/ai/kb/conversations/"+ask.ConversationID, nil, employee)
		body := string(readAllClose(t, res))
		if res.StatusCode != http.StatusOK {
			t.Fatalf("GET conversation: %d %s", res.StatusCode, body)
		}
		return body
	}
	if body := get(); strings.Contains(body, kbSourceGoneTH) || !strings.Contains(body, "12 วันทำการ") {
		t.Fatalf("readable knowledge-note answer was falsely hidden on reload: %s", body)
	}

	// Revoking access via knowledge_document_acls must still hide the answer whole.
	rt.memERP.mu.Lock()
	rt.memERP.tables["knowledge_document_acls"] = append(rt.memERP.tables["knowledge_document_acls"], erpwire.Row{
		"org_id":          fixtureOrgID,
		"source_kind":     "note",
		"source_id":       noteID,
		"visibility":      "module_scoped",
		"allowed_modules": []string{"payroll"},
	})
	rt.memERP.mu.Unlock()

	body := get()
	if !strings.Contains(body, kbSourceGoneTH) || strings.Contains(body, "12 วันทำการ") {
		t.Fatalf("history did not hide knowledge-note answer after ACL revoked access: %s", body)
	}
	if !strings.Contains(body, "สิทธิลาพักร้อนพิเศษ HR-314") {
		t.Fatalf("caller's own question vanished after ACL revocation: %s", body)
	}
}
