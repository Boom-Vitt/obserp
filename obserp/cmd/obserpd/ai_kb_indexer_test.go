package main

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// kbSlowEmbedder serves a loopback embedder that takes delay per call, like MLX on a large KB.
func kbSlowEmbedder(t *testing.T, env *daemonEnv, delay time.Duration) *atomic.Int64 {
	t.Helper()
	return kbStubEmbedder(t, env, func(ctx context.Context, _ []string) bool {
		select {
		case <-time.After(delay):
			return true
		case <-ctx.Done(): // the daemon gave up on the call
			return false
		}
	})
}

// kbStubEmbedder serves a loopback embedder that answers a call once wait(call context, inputs)
// returns true, and drops it when wait returns false.
func kbStubEmbedder(t *testing.T, env *daemonEnv, wait func(context.Context, []string) bool) *atomic.Int64 {
	t.Helper()
	var calls atomic.Int64
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "stub-embed:latest")
		case "/v1/embeddings":
			calls.Add(1)
			var req struct {
				Input []string `json:"input"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			if !wait(r.Context(), req.Input) {
				return
			}
			vecs := make([][]float32, len(req.Input))
			for i, text := range req.Input {
				// Only words match: chunks (behind their "[source | section]" header) and questions get
				// vectors in disjoint halves, so every similarity is 0. A random vector over all of them,
				// seeded by a chunk holding a fresh article id, sometimes cleared kbMinVectorEvidence.
				h := fnv.New64a()
				_, _ = io.WriteString(h, text)
				r := rand.New(rand.NewPCG(h.Sum64(), 0))
				vecs[i] = make([]float32, 32)
				half := vecs[i][:16]
				if strings.HasPrefix(text, "[") {
					half = vecs[i][16:]
				}
				for d := range half {
					half[d] = float32(r.NormFloat64())
				}
			}
			writeOpenAIEmbeddings(w, vecs)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(mock.Close)
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mock.URL
	return &calls
}

func kbWaitFor(t *testing.T, d time.Duration, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("not within %s: %s", d, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func kbAllPublishedIndexed(rt *daemonRuntime) bool {
	rt.memERP.mu.RLock()
	defer rt.memERP.mu.RUnlock()
	indexed := map[string]bool{}
	for _, c := range rt.memERP.tables["knowledge_chunks"] {
		if stringValue(c["source_kind"]) == kbSourceKind {
			indexed[stringValue(c["source_id"])] = true
		}
	}
	for _, a := range rt.memERP.tables["kb_articles"] {
		if stringValue(a["status"]) == "published" && !indexed[stringValue(a["id"])] {
			return false
		}
	}
	return true
}

// TestKBBackgroundIndexerIndexesAtStart: the daemon indexes every published article on its own,
// before anyone asks, and never a draft or an archived one.
func TestKBBackgroundIndexerIndexesAtStart(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	rt, _ := startBoundTestDaemon(t, daemonConfig{Env: env})
	kbWaitFor(t, 10*time.Second, "every published article indexed without an ask", func() bool { return kbAllPublishedIndexed(rt) })
	if kbChunkCount(rt, kbArticleID(16)) != 0 || kbChunkCount(rt, kbArticleID(17)) != 0 {
		t.Fatal("the background indexer indexed a draft or an archived article")
	}
}

// TestCloseBoundsTheKBIndexerWait: Close cancels the indexer and waits at most kbIndexStopWait.
// The indexer is inside a call to a slow embedder; once that call is cancelled its store write is
// held, as an in-process MLX embed waits on its own lock, so Close must give up on it.
func TestCloseBoundsTheKBIndexerWait(t *testing.T) {
	t.Parallel()
	env := testEnv()
	calls := kbSlowEmbedder(t, env, time.Minute)
	rt, _ := startBoundTestDaemon(t, daemonConfig{Env: env})
	kbWaitFor(t, 10*time.Second, "the indexer inside an embedder call", func() bool { return calls.Load() > 0 })
	rt.memERP.mu.Lock()
	start := time.Now()
	rt.Close()
	took := time.Since(start)
	rt.memERP.mu.Unlock()
	if took > kbIndexStopWait+time.Second {
		t.Fatalf("Close took %s with the indexer blocked; the bound is %s", took, kbIndexStopWait)
	}
	if took < kbIndexStopWait/2 {
		t.Fatalf("Close took %s: the indexer was not blocked, so the test misses the bound", took)
	}
}

// TestKBBackgroundIndexKeepsTheAudience: the background indexer writes chunks of the restricted
// article (it indexes every published article), yet a member outside its audience never gets them,
// by search or by ask; a member in the audience does.
func TestKBBackgroundIndexKeepsTheAudience(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	restricted := kbArticleID(15)
	kbWaitFor(t, 10*time.Second, "the restricted article indexed in the background", func() bool { return kbChunkCount(rt, restricted) > 0 })

	search := func(userID string) (ids []string) {
		tx := &memoryERPTx{store: rt.memERP, actorOrgID: fixtureOrgID, actorUserID: userID}
		raw, err := tx.ReadRPC(t.Context(), "knowledge_search", map[string]any{"p_org_id": fixtureOrgID,
			"p_terms": []string{"เงินเดือน", "ผู้บริหาร", "กระบอกเงินเดือน"}, "p_source_kinds": []string{kbSourceKind}})
		if err != nil {
			t.Fatal(err)
		}
		var hits []kbHit
		_ = json.Unmarshal(raw, &hits)
		for _, h := range hits {
			ids = append(ids, h.SourceID)
		}
		return ids
	}
	for _, id := range []string{fixtureKBEmployeeID, fixtureKBCustomID} {
		if got := search(id); strings.Contains(strings.Join(got, ","), restricted) {
			t.Fatalf("member %s outside the audience found the restricted article: %v", id, got)
		}
	}
	if got := search(fixtureKBHRID); !strings.Contains(strings.Join(got, ","), restricted) {
		t.Fatalf("HR (in the audience) did not find the restricted article: %v", got)
	}

	client := &http.Client{Timeout: 20 * time.Second}
	question := "โครงสร้างเงินเดือนผู้บริหารเป็นอย่างไร"
	for _, email := range []string{fixtureKBEmployeeEmail, fixtureKBCustomEmail} {
		if r := kbAsk(t, ts, client, kbLogin(t, ts, client, email), question, ""); !r.Refused || kbCites(r, restricted) {
			t.Fatalf("%s outside the audience was answered from the restricted article: %+v", email, r)
		}
	}
	if r := kbAsk(t, ts, client, kbLogin(t, ts, client, fixtureKBHREmail), question, ""); r.Refused || !kbCites(r, restricted) {
		t.Fatalf("HR was not answered from the restricted article: %+v", r)
	}
}

// TestKBPublishIndexesInTheBackground: publishing returns before the embedder has run, and the
// article becomes answerable (with vectors) shortly after.
func TestKBPublishIndexesInTheBackground(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbSlowEmbedder(t, env, 1500*time.Millisecond)
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	httpClient := &http.Client{Timeout: 30 * time.Second}
	as := func(email string) kbClient {
		return kbClient{t, ts, httpClient, kbLogin(t, ts, httpClient, email), email}
	}
	author, approver := as(fixtureKBAuthorEmail), as(fixtureKBApproverEmail)
	created := author.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"title": "การลาไปรับปริญญา", "category": "ฝ่ายบุคคล",
		"department_id": fixtureDeptHR, "body": "พนักงานลาไปรับปริญญาได้ 1 วันทำงานโดยได้รับค่าจ้าง ยื่นใบลาล่วงหน้า 7 วัน"}, http.StatusCreated)
	id := created["id"].(string)
	path := kbManagePrefix + "articles/" + id
	author.call(http.MethodPost, path+"/submit", map[string]any{}, http.StatusOK)

	start := time.Now()
	approver.call(http.MethodPost, path+"/publish", map[string]any{}, http.StatusOK)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("publishing waited %s for indexing; the embedder takes 1.5 s a call", took)
	}
	kbWaitFor(t, 60*time.Second, "the published article indexed with vectors", func() bool {
		rt.memERP.mu.RLock()
		defer rt.memERP.mu.RUnlock()
		for _, c := range rt.memERP.tables["knowledge_chunks"] {
			if stringValue(c["source_id"]) == id && stringValue(c["embedding_model"]) == "stub-embed:latest" {
				return true
			}
		}
		return false
	})
	employee := as(fixtureKBEmployeeEmail)
	if r := kbAsk(t, ts, httpClient, employee.cookie, "ลาไปรับปริญญาได้กี่วัน", ""); r.Refused || !kbCites(r, id) {
		t.Fatalf("the published article does not answer: %+v", r)
	}

	// Archiving takes it out of search at once.
	approver.call(http.MethodPost, path+"/archive", map[string]any{}, http.StatusOK)
	if n := kbChunkCount(rt, id); n != 0 {
		t.Fatalf("archiving left %d chunks", n)
	}
	if r := kbAsk(t, ts, httpClient, employee.cookie, "ลาไปรับปริญญาได้กี่วัน", ""); kbCites(r, id) {
		t.Fatalf("the archived article still answers: %+v", r)
	}
}

// TestKBAskIndexBackstopIsBounded: with a backlog of articles waiting for a slow embedder, an
// article published now is indexed ahead of the backlog and answers the next ask; an ask about an
// article still in the backlog returns after about kbAskIndexBudget and says the knowledge base is
// still being prepared; once the indexer has caught up it answers.
func TestKBAskIndexBackstopIsBounded(t *testing.T) {
	t.Parallel()
	env := testEnv()
	// The backlog (articles 201-241) embeds one article per step and all at once after open, so the
	// test, not the clock, decides how far the indexer got. Questions and other articles pass at once.
	step, open := make(chan struct{}), make(chan struct{})
	kbStubEmbedder(t, env, func(ctx context.Context, input []string) bool {
		if !slices.ContainsFunc(input, func(s string) bool { return strings.Contains(s, "7b000000-0000-4000-8000-0000000002") }) {
			return true
		}
		select {
		case <-step:
		case <-open:
		case <-ctx.Done():
			return false
		}
		return true
	})
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	kbWaitFor(t, 30*time.Second, "the demo KB indexed", func() bool { return kbAllPublishedIndexed(rt) })

	rt.memERP.mu.Lock()
	for n := 201; n <= 240; n++ {
		a := fixtureKBArticle(n, fmt.Sprintf("ตารางเวรรักษาความปลอดภัยอาคาร %d", n), "อาคาร", "", fmt.Sprintf("เวรรักษาความปลอดภัยอาคาร %d เปลี่ยนกะทุก 8 ชั่วโมง", n))
		a["updated_at"] = "2026-11-02T00:00:00Z"
		rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], a)
	}
	old := fixtureKBArticle(241, "โครงการ Zephyr7", "อาคาร", "", "Zephyr7 คือโครงการแลกแต้มของพนักงาน แต้ม Zephyr7 ใช้แลกบัตรจอดรถได้")
	old["updated_at"] = "2026-11-01T00:00:00Z" // the last in the backlog
	rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], old)
	rt.memERP.mu.Unlock()
	rt.kbIndexRequest(fixtureOrgID) // the indexer now holds the newest backlog article at the gate

	client := &http.Client{Timeout: 60 * time.Second}
	as := func(email string) kbClient { return kbClient{t, ts, client, kbLogin(t, ts, client, email), email} }
	author, approver, employee := as(fixtureKBAuthorEmail), as(fixtureKBApproverEmail), as(fixtureKBEmployeeEmail)
	id := author.call(http.MethodPost, kbManagePrefix+"articles", map[string]any{"title": "การลาไปรับปริญญา", "category": "ฝ่ายบุคคล",
		"department_id": fixtureDeptHR, "body": "พนักงานลาไปรับปริญญาได้ 1 วันทำงานโดยได้รับค่าจ้าง ยื่นใบลาล่วงหน้า 7 วัน"}, http.StatusCreated)["id"].(string)
	author.call(http.MethodPost, kbManagePrefix+"articles/"+id+"/submit", map[string]any{}, http.StatusOK)
	approver.call(http.MethodPost, kbManagePrefix+"articles/"+id+"/publish", map[string]any{}, http.StatusOK)
	select { // let the held backlog article finish; the indexer must then take the published one first
	case step <- struct{}{}:
	case <-time.After(30 * time.Second):
		t.Fatal("the indexer never asked to embed a backlog article")
	}
	kbWaitFor(t, 30*time.Second, "the published article indexed ahead of the backlog", func() bool { return kbChunkCount(rt, id) > 0 })

	// The gate keeps the backlog pass from finishing, so each ask below returns only through the
	// budget; an unbounded wait would hang until the client timeout fails it.
	ask := func(q string) kbAskResponse { return kbAsk(t, ts, client, employee.cookie, q, "") }
	if r := ask("ลาไปรับปริญญาได้กี่วัน"); r.Refused || !kbCites(r, id) {
		t.Fatalf("the article published a moment ago did not answer: %+v", r)
	}
	oldID := old["id"].(string)
	if r := ask("Zephyr7 คืออะไร"); !r.Refused || !strings.Contains(r.Answer, kbPreparingText) {
		t.Fatalf("an ask about a backlog article must be refused with the preparing note: %+v", r)
	}
	if n := kbChunkCount(rt, oldID); n != 0 {
		t.Fatalf("the gate let the oldest backlog article through (%d chunks)", n)
	}
	close(open)
	kbWaitFor(t, 60*time.Second, "the background indexer caught up", func() bool { return kbAllPublishedIndexed(rt) })
	if r := ask("Zephyr7 คืออะไร"); r.Refused || !kbCites(r, oldID) || strings.Contains(r.Answer, kbPreparingText) {
		t.Fatalf("after indexing the backlog article answers: %+v", r)
	}
}

// kbThousandArticles adds 999 published, unindexed articles to the fixture, each about a policy with
// its own code, older than anything published through the API.
func kbThousandArticles(rt *daemonRuntime) {
	topics := []string{"การเบิกค่าเดินทาง", "การลาพักผ่อน", "การใช้รถส่วนกลาง", "การสั่งซื้อวัสดุสำนักงาน", "การรักษาความปลอดภัยข้อมูล",
		"การทำงานล่วงเวลา", "การเบิกค่ารักษาพยาบาล", "การฝึกอบรมภายนอก", "การยืมทรัพย์สินบริษัท", "การรับรองลูกค้า"}
	rt.memERP.mu.Lock()
	defer rt.memERP.mu.Unlock()
	for n := 1001; n <= 1999; n++ {
		topic := topics[n%len(topics)]
		a := fixtureKBArticle(n, fmt.Sprintf("%s นโยบาย P-%04d", topic, n), "นโยบาย", "", fmt.Sprintf(
			"นโยบาย P-%04d ว่าด้วย%s ฉบับปรับปรุง ใช้กับพนักงานทุกสาขา ผู้ขอต้องกรอกแบบฟอร์มในระบบและแนบหลักฐานให้ครบ "+
				"หัวหน้างานอนุมัติภายใน %d วันทำงาน ฝ่ายบัญชีตรวจเอกสารและจ่ายภายในรอบเงินเดือนถัดไป วงเงินต่อครั้งไม่เกิน %d บาท "+
				"กรณีเกินวงเงินต้องได้รับอนุมัติจากผู้อำนวยการฝ่าย เอกสารที่ไม่ครบจะถูกส่งกลับให้แก้ไขภายใน 7 วัน", n, topic, 1+n%5, 1000*(1+n%20)))
		if n == 1500 { // one older article the others do not resemble
			a = fixtureKBArticle(n, "การขอใช้ที่จอดรถจักรยานยนต์ของพนักงาน", "อาคาร", "",
				"พนักงานขอบัตรจอดรถจักรยานยนต์ได้ที่ฝ่ายอาคาร ใช้สำเนาทะเบียนรถและบัตรพนักงาน บัตรมีอายุ 1 ปี ค่าบัตร 100 บาท")
		}
		a["updated_at"] = "2026-11-20T08:00:00Z"
		rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], a)
	}
}

// TestKBThousandArticleAskLatency measures an employee's ask while 1,000 published articles wait for
// the in-process MLX embedder. Live: OBSERP_KB_EVAL_MLX names the embedding checkpoint and
// OBSERP_KB_LATENCY is "publish" (999 pending, then one article published through the API) or
// "restart" (a daemon that starts with 1,000 pending). Run each in its own process so the embedder
// starts cold.
func TestKBThousandArticleAskLatency(t *testing.T) {
	t.Parallel()
	env := testEnv()
	scenario := os.Getenv("OBSERP_KB_LATENCY")
	if scenario == "" {
		t.Skip("set OBSERP_KB_LATENCY=publish|restart and OBSERP_KB_EVAL_MLX")
	}
	kbNoModel(t, env)
	if !kbEvalEmbedder(t, env) {
		t.Skip("set OBSERP_KB_EVAL_MLX to the embedding checkpoint")
	}
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	kbEvalPrepare(t, rt)
	client := &http.Client{Timeout: 10 * time.Minute}
	as := func(email string) kbClient { return kbClient{t, ts, client, kbLogin(t, ts, client, email), email} }
	employee := as(fixtureKBEmployeeEmail)
	ask := func(what, q, want string) {
		start := time.Now()
		r := kbAsk(t, ts, client, employee.cookie, q, "")
		t.Logf("%s: %s, cited=%v refused=%v preparing=%v", what, time.Since(start).Round(time.Millisecond),
			kbCites(r, want), r.Refused, strings.Contains(r.Answer, kbPreparingText))
	}
	const targetQ = "เบิกค่าฉีดวัคซีนไข้หวัดใหญ่ได้เท่าไร"
	target := map[string]any{"title": "การเบิกค่าฉีดวัคซีนไข้หวัดใหญ่", "category": "ฝ่ายบุคคล", "department_id": fixtureDeptHR,
		"body": "พนักงานเบิกค่าฉีดวัคซีนไข้หวัดใหญ่ได้ปีละ 1 ครั้ง ไม่เกิน 800 บาท แนบใบเสร็จจากสถานพยาบาลในระบบเบิกสวัสดิการภายใน 30 วัน"}
	old := fixtureKBArticle(1500, "", "", "", "")["id"].(string)
	const oldQ = "ขอบัตรจอดรถจักรยานยนต์ต้องใช้เอกสารอะไร"

	var start time.Time
	switch scenario {
	case "publish":
		kbWaitFor(t, 5*time.Minute, "the demo KB indexed", func() bool { return kbAllPublishedIndexed(rt) })
		ask("normal ask (demo KB indexed)", "ลาพักร้อนได้ปีละกี่วัน", kbArticleID(1))
		kbThousandArticles(rt)
		author, approver := as(fixtureKBAuthorEmail), as(fixtureKBApproverEmail)
		id := author.call(http.MethodPost, kbManagePrefix+"articles", target, http.StatusCreated)["id"].(string)
		author.call(http.MethodPost, kbManagePrefix+"articles/"+id+"/submit", map[string]any{}, http.StatusOK)
		start = time.Now()
		approver.call(http.MethodPost, kbManagePrefix+"articles/"+id+"/publish", map[string]any{}, http.StatusOK)
		t.Logf("publish request: %s", time.Since(start).Round(time.Millisecond))
		ask("first ask right after publish, about the new article (1,000 pending)", targetQ, id)
		ask("next ask, about an older pending article", oldQ, old)
	case "restart":
		kbThousandArticles(rt)
		rt.memERP.mu.Lock()
		a := fixtureKBArticle(2000, target["title"].(string), "ฝ่ายบุคคล", "", target["body"].(string))
		rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], a)
		rt.memERP.mu.Unlock()
		start = time.Now()
		rt.kbIndexRequest(fixtureOrgID) // what kbIndexStart does at daemon start
		ask("first ask right after start, about the newest article (1,000 pending)", targetQ, a["id"].(string))
		ask("next ask, about an older pending article", oldQ, old)
	default:
		t.Fatalf("unknown scenario %q", scenario)
	}
	kbWaitFor(t, 30*time.Minute, "every article indexed", func() bool { return kbAllPublishedIndexed(rt) })
	t.Logf("every published article indexed %s after the start", time.Since(start).Round(time.Second))
	ask("ask after indexing finished, about the older article", oldQ, old)
}
