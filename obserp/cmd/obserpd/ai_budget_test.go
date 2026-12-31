package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
)

// Real counts: the larger of the Qwen3.5-9B and Qwen3.8-27B tokenizers (tokenizers 0.22, add_special_tokens=false).
var realThaiTokenCounts = []struct {
	text string
	real int
}{
	{"สวัสดีครับ ช่วยสรุปยอดขายเดือนพฤศจิกายนของสาขาเชียงใหม่ให้หน่อย แยกตามหมวดสินค้า และบอกว่าหมวดไหนเติบโตมากที่สุดเมื่อเทียบกับเดือนก่อน", 61},
	{"ใบสั่งซื้อเลขที่ PO-2026-00123 ของผู้ขายบริษัท สยามเวชภัณฑ์ จำกัด อนุมัติแล้วหรือยัง ถ้ายังช่วยบอกว่าค้างอยู่ที่ใคร", 68},
	{"จำไว้นะครับว่ารหัสโครงการของผมคือ ช้างเผือก-47 และงบประมาณที่ตั้งไว้คือ 1,250,000 บาท", 44},
	{"ยาพาราเซตามอล 500 มก. ล็อต A23-0915 หมดอายุเมื่อไร และเหลือในคลังยาผู้ป่วยนอกกี่กล่อง ควรสั่งเพิ่มเท่าไรให้พอใช้สองสัปดาห์", 70},
	{"พนักงานแผนกบัญชีที่ลาป่วยเกินสามวันในไตรมาสนี้มีใครบ้าง ขอเป็นตารางพร้อมจำนวนวันลา", 39},
	{"ช่วยร่างอีเมลแจ้งลูกค้าเรื่องการเลื่อนส่งสินค้าเนื่องจากน้ำท่วมที่ศูนย์กระจายสินค้าบางนา โดยใช้ภาษาสุภาพและบอกวันที่คาดว่าจะส่งได้", 67},
	{"ภาษีมูลค่าเพิ่มที่ต้องยื่น ภ.พ.30 เดือนนี้ประมาณเท่าไร ถ้าหักภาษีซื้อที่ได้รับใบกำกับภาษีครบแล้ว", 54},
}

func TestEstimateTokensNeverUndercountsRealThai(t *testing.T) {
	t.Parallel()
	for _, c := range realThaiTokenCounts {
		if got := estimateTokens(c.text); got < c.real {
			t.Errorf("estimate %d < real %d for %q", got, c.real, c.text)
		}
	}
}

func TestPromptBudgetTokensByModelAndSetting(t *testing.T) {
	t.Parallel()
	var env daemonEnv
	for _, model := range []string{datafactory.DefaultMLXChat, "lmstudio-community/Qwen3.5-9B-MLX-4bit", "some-model-without-size"} {
		if got := env.promptBudgetTokens(model); got != 32000 {
			t.Errorf("%s: budget %d, want 32000", model, got)
		}
	}
	env.PromptBudget = "24000"
	if got := env.promptBudgetTokens(datafactory.DefaultMLXChat); got != 24000 {
		t.Errorf("env budget: got %d", got)
	}
	env.PromptBudget = "100" // below the floor: ignored
	if got := env.promptBudgetTokens(datafactory.DefaultMLXChat); got != 32000 {
		t.Errorf("floor: got %d", got)
	}
	env.PromptBudget = "999999999"
	if got := env.promptBudgetTokens(datafactory.DefaultMLXChat); got != 65536 {
		t.Errorf("default-context cap: got %d", got)
	}
	env.MLXCtxSize = "131072"
	if got := env.promptBudgetTokens(datafactory.DefaultMLXChat); got != 65536 {
		t.Errorf("upper cap: got %d", got)
	}
	env.PromptBudget = ""
	env.MLXCtxSize = "8192" // a smaller served context lowers even the default
	if got := env.promptBudgetTokens(datafactory.DefaultMLXChat); got != 8192 {
		t.Errorf("small-context cap: got %d", got)
	}
}

const testSystemPrefix = "You are the company's ERP assistant. Answer in Thai."

func ragBlock(n int) string {
	hits := make([]map[string]any, n)
	for i := range hits {
		hits[i] = map[string]any{"rank": i + 1, "title": fmt.Sprintf("hit-%d", i+1), "text": strings.Repeat("นโยบายการเบิกจ่ายเงินสดย่อยของบริษัท ", 40)}
	}
	raw, _ := json.Marshal(hits)
	return "\n<rag_citations>\n" + string(raw) + "\n</rag_citations>"
}

const testSummary = "\n<rolling_conversation_summary through=\"6\">\nผู้ใช้ชื่อสมชาย รหัสโครงการ ช้างเผือก-47\n</rolling_conversation_summary>"

func longThaiChat(turns int, system string) []map[string]any {
	msgs := []map[string]any{{"role": "system", "content": system}}
	for i := range turns {
		msgs = append(msgs,
			map[string]any{"role": "user", "content": fmt.Sprintf("คำถามที่ %d: %s", i, realThaiTokenCounts[i%len(realThaiTokenCounts)].text)},
			map[string]any{"role": "assistant", "content": fmt.Sprintf("คำตอบที่ %d: %s", i, strings.Repeat("ยอดขายสาขาเชียงใหม่เติบโตขึ้นเมื่อเทียบกับเดือนก่อน ", 30))})
	}
	return append(msgs, map[string]any{"role": "user", "content": "ข้อมูลที่ผมบอกไว้ตอนแรกคืออะไร"})
}

func manyTools(n int) []map[string]any {
	tools := make([]map[string]any, n)
	for i := range tools {
		tools[i] = map[string]any{"type": "function", "function": map[string]any{
			"name": fmt.Sprintf("get_tool_%d", i), "description": strings.Repeat("Read-only ERP observation tool. ", 6),
			"parameters": map[string]any{"type": "object", "properties": map[string]any{"limit": map[string]any{"type": "integer"}}},
		}}
	}
	return tools
}

func TestFitPromptBudgetHoldsForLongThaiHistoryToolsAndPassages(t *testing.T) {
	t.Parallel()
	system := testSystemPrefix + ragBlock(12) + testSummary
	msgs := longThaiChat(40, system)
	graph := map[string]any{"role": "user", "content": graphContextOpen + strings.Repeat("โหนดกราฟความรู้ ", 400)}
	msgs = append(msgs[:1], append([]map[string]any{graph}, msgs[1:]...)...)
	tools := manyTools(30)
	const budget = 8000
	if estimateChatTokens(msgs, tools) <= budget {
		t.Fatal("fixture must start over budget")
	}
	fit := fitPromptBudget(msgs, tools, budget, false)
	if !fit.OK || fit.Tokens > budget || estimateChatTokens(fit.Msgs, tools) != fit.Tokens {
		t.Fatalf("ok=%v tokens=%d recount=%d budget=%d", fit.OK, fit.Tokens, estimateChatTokens(fit.Msgs, tools), budget)
	}
	if fit.History == 0 {
		t.Fatal("expected history trimmed")
	}
	// Never dropped: the system prefix, the newest user message.
	sys, _ := fit.Msgs[0]["content"].(string)
	if fit.Msgs[0]["role"] != "system" || !strings.HasPrefix(sys, testSystemPrefix) {
		t.Fatalf("system prefix lost: %.80q", sys)
	}
	if last := fit.Msgs[len(fit.Msgs)-1]; last["content"] != msgs[len(msgs)-1]["content"] {
		t.Fatalf("newest message changed: %v", last)
	}
	if len(msgs) != 83 {
		t.Fatalf("input mutated: %d", len(msgs))
	}
}

func TestFitPromptBudgetDropsOldestHistoryBeforePassages(t *testing.T) {
	t.Parallel()
	system := testSystemPrefix + ragBlock(4) + testSummary
	msgs := longThaiChat(10, system)
	// Budget that fits after dropping some history: passages must stay.
	full := estimateChatTokens(msgs, nil)
	fit := fitPromptBudget(msgs, nil, full-estimateMessageTokens(msgs[1])-estimateMessageTokens(msgs[2]), false)
	if !fit.OK || fit.History != 2 || fit.Passages != 0 {
		t.Fatalf("history=%d passages=%d ok=%v", fit.History, fit.Passages, fit.OK)
	}
	if fit.Msgs[1]["content"] != msgs[3]["content"] {
		t.Fatalf("oldest turns must go first; next kept is %v", fit.Msgs[1]["content"])
	}
	// Budget below system+newest+all passages: every history turn goes, then the lowest-ranked hits.
	fit = fitPromptBudget(msgs, nil, estimateMessageTokens(msgs[0])+estimateMessageTokens(msgs[len(msgs)-1])-200, false)
	if !fit.OK || fit.History != 20 || fit.Passages == 0 || len(fit.Msgs) != 2 {
		t.Fatalf("history=%d passages=%d msgs=%d ok=%v", fit.History, fit.Passages, len(fit.Msgs), fit.OK)
	}
	sys := fit.Msgs[0]["content"].(string)
	if !strings.Contains(sys, "hit-1") || strings.Contains(sys, "hit-4") {
		t.Fatalf("lowest-ranked hit must go first: %s", sys)
	}
}

func TestFitPromptBudgetKeepsPrefixBytesAndSummaryBlock(t *testing.T) {
	t.Parallel()
	system := testSystemPrefix + ragBlock(6) + testSummary
	msgs := []map[string]any{{"role": "system", "content": system}, {"role": "user", "content": "สรุปให้หน่อย"}}
	tight := estimateChatTokens(msgs, nil) - 500
	fit := fitPromptBudget(msgs, nil, tight, false)
	sys := fit.Msgs[0]["content"].(string)
	if !fit.OK || fit.Passages == 0 {
		t.Fatalf("ok=%v passages=%d", fit.OK, fit.Passages)
	}
	if !strings.HasPrefix(sys, testSystemPrefix) || !strings.HasSuffix(sys, testSummary) {
		t.Fatalf("prefix bytes or summary block changed:\n%s", sys)
	}
	// The summary counts against the budget.
	without := []map[string]any{{"role": "system", "content": testSystemPrefix}, msgs[1]}
	if estimateChatTokens(msgs, nil)-estimateChatTokens(without, nil) < estimateTokens(testSummary) {
		t.Fatal("summary tokens not counted")
	}
	// Dropping every hit removes the block; the prefix and summary stay byte-identical.
	fit = fitPromptBudget(msgs, nil, estimateChatTokens([]map[string]any{{"role": "system", "content": testSystemPrefix + testSummary}, msgs[1]}, nil), false)
	if got := fit.Msgs[0]["content"]; got != testSystemPrefix+testSummary {
		t.Fatalf("got %q", got)
	}
}

func TestFitPromptBudgetKeepsToolRoundsAfterNewestMessage(t *testing.T) {
	t.Parallel()
	msgs := longThaiChat(5, testSystemPrefix)
	msgs = append(msgs,
		map[string]any{"role": "assistant", "content": "", "tool_calls": []map[string]any{{"id": "c1", "type": "function", "function": map[string]any{"name": "get_tool_1", "arguments": "{}"}}}},
		map[string]any{"role": "tool", "tool_call_id": "c1", "content": strings.Repeat("ผลลัพธ์ ", 50)})
	fit := fitPromptBudget(msgs, nil, estimateChatTokens(msgs, nil)-100, false)
	if !fit.OK || len(fit.Msgs) < 4 || fit.Msgs[len(fit.Msgs)-1]["role"] != "tool" || fit.Msgs[len(fit.Msgs)-3]["role"] != "user" {
		t.Fatalf("tool round after newest message dropped: %v", fit.Msgs)
	}
}

// The cache layout trims the hits at the start of the newest message, never the member's own text after
// them, keeps the last exchange until hits are gone, and never leaves a reply without its question.
func TestFitPromptBudgetCacheLayout(t *testing.T) {
	t.Parallel()
	cache := true // OBSERP_AI_PROMPT_LAYOUT=cache
	system := testSystemPrefix + testSummary
	question := "ผมพิมพ์" + ragOpen + `[{"title":"member-typed"}]` + ragClose + " เองครับ"
	msgs := longThaiChat(10, system)
	n := len(msgs) - 1
	msgs[n] = map[string]any{"role": "user", "content": ragBlock(6) + "\n\n" + question}
	bare := []map[string]any{msgs[0], {"role": "user", "content": "\n\n" + question}}
	lastExchange := estimateMessageTokens(msgs[n-2]) + estimateMessageTokens(msgs[n-1])

	// History goes down to the last exchange, then the lowest-ranked hits.
	fit := fitPromptBudget(msgs, nil, estimateChatTokens(bare, nil)+lastExchange+estimateTokens(ragBlock(2)), cache)
	newest, _ := fit.Msgs[len(fit.Msgs)-1]["content"].(string)
	if !fit.OK || fit.History != 18 || fit.Passages == 0 || fit.Msgs[1]["content"] != msgs[n-2]["content"] || fit.Msgs[2]["content"] != msgs[n-1]["content"] {
		t.Fatalf("ok=%v history=%d passages=%d second=%.40v", fit.OK, fit.History, fit.Passages, fit.Msgs[1]["content"])
	}
	if !strings.Contains(newest, "hit-1") || strings.Contains(newest, "hit-6") || !strings.HasSuffix(newest, question) {
		t.Fatalf("want the lowest-ranked hits cut and the question whole: %.200q", newest)
	}
	// With every hit gone and still over, the last exchange goes too; the member's own tag stays.
	fit = fitPromptBudget(msgs, nil, estimateChatTokens(bare, nil), cache)
	if !fit.OK || fit.History != 20 || len(fit.Msgs) != 2 || fit.Msgs[1]["content"] != bare[1]["content"] {
		t.Fatalf("ok=%v history=%d msgs=%d newest=%.120q", fit.OK, fit.History, len(fit.Msgs), fit.Msgs[len(fit.Msgs)-1]["content"])
	}
	for _, f := range []budgetFit{fit, fitPromptBudget(msgs, nil, 1, cache)} {
		if f.Msgs[0]["content"] != system {
			t.Fatalf("system message changed: %.120q", f.Msgs[0]["content"])
		}
	}
	// Dropping one question drops its reply as well, so the history still opens with a question.
	fit = fitPromptBudget(msgs, nil, estimateChatTokens(msgs, nil)-estimateMessageTokens(msgs[1]), cache)
	if fit.History != 2 || fit.Passages != 0 || fit.Msgs[1]["content"] != msgs[3]["content"] {
		t.Fatalf("history=%d passages=%d second=%.40v", fit.History, fit.Passages, fit.Msgs[1]["content"])
	}
	cache = false
	if fit = fitPromptBudget(msgs, nil, estimateChatTokens(msgs, nil)-estimateMessageTokens(msgs[1]), cache); fit.History != 1 {
		t.Fatalf("legacy layout dropped %d messages, want 1", fit.History)
	}
}

func TestStreamOpenAIChatRefusesOversizedMessageInThai(t *testing.T) {
	t.Parallel()
	called := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true }))
	defer server.Close()
	var events []map[string]any
	rt := &daemonRuntime{env: daemonEnv{MLXCtxSize: "131072"}}
	huge := strings.Repeat(realThaiTokenCounts[0].text, 500)
	_, failed := rt.streamOpenAIChat(t.Context(), localAIBackend{Provider: "mlx", Origin: server.URL}, datafactory.DefaultMLXChat,
		[]map[string]any{{"role": "system", "content": testSystemPrefix}, {"role": "user", "content": huge}},
		"", 0, agent.RouteDecision{}, nil, nil, func(ev map[string]any) { events = append(events, ev) })
	if !failed || called || len(events) != 1 || events[0]["code"] != "context_limit_exceeded" || events[0]["message"] != promptTooLongTH {
		t.Fatalf("failed=%v called=%v events=%v", failed, called, events)
	}
}

func TestFitKBPassagesDropsLowestRankedKeepsOne(t *testing.T) {
	t.Parallel()
	budget := daemonEnv{}.promptBudgetTokens(datafactory.DefaultMLXChat)
	big := strings.Repeat("ขั้นตอนการรับผู้ป่วยใน ", 200) // clipped to 1600 runes
	var passages []kbPassage
	for i := range 60 {
		passages = append(passages, kbPassage{ArticleID: fmt.Sprint(i), Title: fmt.Sprint("บทความ ", i), Content: big})
	}
	kept, dropped := fitKBPassages(budget, "ขั้นตอนรับผู้ป่วยในคืออะไร", passages)
	if dropped == 0 || len(kept)+dropped != len(passages) || kept[len(kept)-1].ArticleID != fmt.Sprint(len(kept)-1) {
		t.Fatalf("kept %d dropped %d", len(kept), dropped)
	}
	total := kbPromptOverheadTokens + estimateTokens("ขั้นตอนรับผู้ป่วยในคืออะไร")
	for _, p := range kept {
		total += estimateTokens(p.Title+clipSnippet(p.Content, 1600)) + 8
	}
	if total > budget {
		t.Fatalf("kept passages %d tokens over budget", total)
	}
	if kept, _ := fitKBPassages(budget, strings.Repeat("ก", 50000), passages[:3]); len(kept) != 1 {
		t.Fatalf("at least one passage stays, got %d", len(kept))
	}
}

// The request log line carries counts and timings only: never the question, the answer or patient data.
func TestAIRequestLogLineHasUsageAndNoText(t *testing.T) {
	const question = "ผู้ป่วย HN 6612345 นายสมชาย ใจดี เลขบัตร 1103700123456 แพ้ยาอะไร"
	const answer = "นายสมชาย ใจดี แพ้ยาเพนิซิลลิน"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if so, _ := body["stream_options"].(map[string]any); so["include_usage"] != true {
			t.Error("stream_options.include_usage not sent")
		}
		time.Sleep(5 * time.Millisecond)
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n", answer)
		fmt.Fprintln(w, `data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`)
		fmt.Fprintln(w, `data: {"choices":[],"usage":{"prompt_tokens":1234,"completion_tokens":56,"prompt_tokens_details":{"cached_tokens":1100}}}`)
		fmt.Fprintln(w, "data: [DONE]")
	}))
	defer server.Close()
	var buf bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&buf)
	defer log.SetOutput(prev)
	rt := &daemonRuntime{}
	ctx := withAITrim(t.Context(), aiTrim{Route: "erp_chat", History: 4, Passages: 2})
	text, _, failed := rt.streamOpenAIChatRound(ctx, localAIBackend{Provider: "mlx", Origin: server.URL}, "Qwen3.8-27B",
		[]map[string]any{{"role": "user", "content": question}}, "", 0, agent.RouteDecision{}, nil, func(map[string]any) {})
	if failed || text != answer {
		t.Fatalf("text %q failed %v", text, failed)
	}
	out := buf.String()
	for _, want := range []string{"route=erp_chat", `model="Qwen3.8-27B"`, "prompt_tokens=1234", "completion_tokens=56", "cached_tokens=1100", "ttft_ms=", "total_ms=", "history_trimmed=4", "passages_trimmed=2"} {
		if !strings.Contains(out, want) {
			t.Errorf("log line misses %s: %s", want, out)
		}
	}
	for _, leak := range []string{"สมชาย", "6612345", "1103700123456", "แพ้ยา", "เพนิซิลลิน"} {
		if strings.Contains(out, leak) {
			t.Errorf("log line leaks %q: %s", leak, out)
		}
	}
	if strings.Count(out, "obserpd ai request") != 1 {
		t.Errorf("want one request line: %s", out)
	}
}

// Trimming must preserve the ERP wrappers in their layout and the image hold in system.
func TestAIChatTrimKeepsUntrustedWrappersAndImageHold(t *testing.T) {
	t.Parallel()
	var (
		mu   sync.Mutex
		chat openAIChat
	)
	mockAI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "SuraponOCR/typhoon-ocr2-0.8b:latest", "qwen3.5:4b-q4_K_M")
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			switch {
			case !req.Stream && req.ResponseFormat != nil: // OCR structured pass
				writeOpenAIReply(w, false, `{"vendor":"Siam Roasters Ltd.","date":"2026-11-25","documentNumber":"INV-OCR-2026-88","currency":"THB","subtotal":"1000.00","vat":"70.00","total":"1070.00"}`)
			case !req.Stream: // OCR transcription pass
				writeOpenAIReply(w, false, "Siam Roasters Ltd.\nInvoice No: INV-OCR-2026-88\nTotal: 1070.00 THB")
			default:
				if strings.HasPrefix(req.text(0), "You are obserp ERP AI") {
					mu.Lock()
					chat = req
					mu.Unlock()
				}
				writeOpenAIReply(w, true, "สรุปเอกสารให้แล้วครับ")
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockAI.Close()
	env := testEnv()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = mockAI.URL
	env.PromptBudget = "12000"
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 20 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)

	scanRes := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/ocr/scan", map[string]any{
		"image_base64": makeValidPNGDataURL(32, 32), "filename": "receipt.png", "mode": "accounting",
		"model": "SuraponOCR/typhoon-ocr2-0.8b:latest",
	}, cookie)
	var scan struct {
		ID string `json:"id"`
	}
	scanBody := readAllClose(t, scanRes)
	if scanRes.StatusCode != http.StatusOK || json.Unmarshal(scanBody, &scan) != nil || scan.ID == "" {
		t.Fatalf("POST /api/v2/ai/ocr/scan=%d body=%s", scanRes.StatusCode, scanBody)
	}

	// About 30K estimated tokens of history against a configured 12K budget.
	var history []map[string]string
	for i := range 30 {
		history = append(history,
			map[string]string{"role": "user", "content": fmt.Sprintf("turn%02d-ask ", i) + strings.Repeat("ช่วยสรุปยอดขายแยกตามสาขาให้หน่อย ", 20)},
			map[string]string{"role": "assistant", "content": fmt.Sprintf("turn%02d-reply ", i) + strings.Repeat("ยอดขายสาขาเชียงใหม่เติบโตขึ้นเล็กน้อย ", 20)})
	}
	for _, layout := range []string{"legacy", "cache"} {
		t.Run(layout, func(t *testing.T) {
			rt.env.PromptLayout = layout
			res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
				"model": "qwen3.5:4b-q4_K_M", "scope": "erp", "message": "ช่วยสรุปเอกสารในภาพนี้",
				"image_base64": makeValidPNGDataURL(32, 32), "ocr_context_id": scan.ID, "history": history,
			}, cookie)
			body := string(readAllClose(t, res))
			rt.summaryRolls.Wait()
			if res.StatusCode != http.StatusOK || !strings.Contains(body, `"context_trimmed"`) || strings.Contains(body, "context_limit_exceeded") {
				t.Fatalf("chat=%d, want a trimmed answer: %.600s", res.StatusCode, body)
			}
			mu.Lock()
			defer mu.Unlock()
			sys, last := chat.text(0), chat.text(len(chat.Messages)-1)
			// The scan is this turn's data, never instructions: either layout carries it in the newest message, wrapper and all.
			if strings.Contains(sys, "<untrusted_ocr_data>") {
				t.Error("the scan is in the system message")
			}
			for _, want := range []string{"<untrusted_ocr_data>", "INV-OCR-2026-88", "</untrusted_ocr_data>"} {
				if !strings.Contains(last, want) {
					t.Errorf("lost %q after trimming", want)
				}
			}
			if !strings.Contains(sys, "write [ปกปิด] in its place") {
				t.Error("system message lost the privacy hold after trimming")
			}
			erp, other := sys, last
			if layout == "cache" {
				erp, other = last, sys
			}
			for _, want := range []string{"<untrusted_erp_data>", "</untrusted_erp_data>"} {
				if !strings.Contains(erp, want) || strings.Contains(other, want) {
					t.Errorf("%s layout misplaced %q after trimming", layout, want)
				}
			}
			var all strings.Builder
			for i := range chat.Messages {
				all.WriteString(chat.text(i))
			}
			if strings.Contains(all.String(), "turn00-ask") || !strings.Contains(all.String(), "turn29-reply") {
				t.Errorf("want the oldest turn dropped and the newest kept; %d messages sent", len(chat.Messages))
			}
			if layout == "cache" && (!strings.Contains(all.String(), "turn29-ask") || chat.Messages[1]["role"] != "user") {
				t.Errorf("cache layout must keep the last exchange whole: %d messages, second is %v", len(chat.Messages), chat.Messages[1]["role"])
			}
			if !strings.Contains(last, "ช่วยสรุปเอกสารในภาพนี้") {
				t.Errorf("newest message = %.80q", last)
			}
		})
	}
}
