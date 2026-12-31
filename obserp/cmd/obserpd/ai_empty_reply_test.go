package main

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func readChatStream(t *testing.T, res *http.Response) (reply string, sawDone bool, errCodes []string) {
	t.Helper()
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(res.Body)
		t.Fatalf("POST /api/v2/ai/chat=%d body=%s", res.StatusCode, body)
	}
	var text strings.Builder
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var ev map[string]any
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Fatalf("invalid NDJSON %q: %v", line, err)
		}
		switch ev["type"] {
		case "token":
			delta, _ := ev["delta"].(string)
			text.WriteString(delta)
		case "done":
			sawDone = true
		case "error":
			code, _ := ev["code"].(string)
			errCodes = append(errCodes, code)
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("scan stream: %v", err)
	}
	return text.String(), sawDone, errCodes
}

func TestAIChatEmptyReplyFallback(t *testing.T) {
	t.Parallel()
	env := testEnv()
	var (
		mu       sync.Mutex
		handler  func(round int, reqTools int, w http.ResponseWriter)
		roundNum int
	)
	mockMLX := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-test"}]}`)
		case "/v1/chat/completions":
			var body struct {
				Tools []any `json:"tools"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			roundNum++
			cur, fn := roundNum, handler
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			fn(cur, len(body.Tools), w)
		default:
			http.NotFound(w, r)
		}
	}))
	defer mockMLX.Close()

	env.AIProvider = "mlx"
	env.AIBaseURL = mockMLX.URL

	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	addFrontierTestUser(t, rt, fixtureOrgID, fixtureOrgName, "member-empty@clinic.local", "Member-Empty-2026!", erpwire.Member)
	member := loginUserForFrontier(t, client, ts.URL, "member-empty@clinic.local", "Member-Empty-2026!")

	ask := func(cookie *http.Cookie, msg string, fn func(round int, reqTools int, w http.ResponseWriter)) (string, bool, []string) {
		mu.Lock()
		roundNum = 0
		handler = fn
		mu.Unlock()
		res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", map[string]any{
			"model":   "qwen3-test",
			"scope":   "erp",
			"message": msg,
		}, cookie)
		return readChatStream(t, res)
	}

	t.Run("gate refusal gives refusal line", func(t *testing.T) {
		reply, done, errs := ask(member, "ดูภาพรวมการเงินโรงพยาบาลหน่อย", func(round int, _ int, w http.ResponseWriter) {
			if round == 1 {
				_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"get_hospital_overview","arguments":"{}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
				return
			}
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"reasoning_content":"denied"}}]}`+"\n\ndata: [DONE]\n\n")
		})
		if !done || len(errs) != 0 || reply != chatAccessRefusedReplyTH {
			t.Fatalf("got reply=%q done=%v errs=%v, want %q", reply, done, errs, chatAccessRefusedReplyTH)
		}
	})

	t.Run("empty model turn gives try-again line", func(t *testing.T) {
		reply, done, errs := ask(owner, "สรุปสถานะการเงินให้หน่อย", func(_ int, _ int, w http.ResponseWriter) {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"reasoning_content":"thinking only"}}]}`+"\n\ndata: [DONE]\n\n")
		})
		if !done || len(errs) != 0 || reply != chatEmptyModelReplyTH {
			t.Fatalf("got reply=%q done=%v errs=%v, want %q", reply, done, errs, chatEmptyModelReplyTH)
		}
	})

	t.Run("turn with text is untouched", func(t *testing.T) {
		const want = "เงินสดคงเหลือ 850,000.00 บาท"
		reply, done, errs := ask(owner, "ตอนนี้บริษัทมีเงินสดเท่าไร", func(_ int, _ int, w http.ResponseWriter) {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"`+want+`"}}]}`+"\n\ndata: [DONE]\n\n")
		})
		if !done || len(errs) != 0 || reply != want {
			t.Fatalf("got reply=%q done=%v errs=%v, want %q", reply, done, errs, want)
		}

		// Even after a gate refusal, a turn that already produced text is never overwritten.
		const ownRefusal = "บัญชีของคุณไม่มีสิทธิ์ดูส่วนนี้"
		reply, done, errs = ask(member, "ดูภาพรวมการเงินโรงพยาบาลหน่อย", func(round int, _ int, w http.ResponseWriter) {
			if round == 1 {
				_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"get_hospital_overview","arguments":"{}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
				return
			}
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"`+ownRefusal+`"}}]}`+"\n\ndata: [DONE]\n\n")
		})
		if !done || len(errs) != 0 || reply != ownRefusal {
			t.Fatalf("got reply=%q done=%v errs=%v, want %q", reply, done, errs, ownRefusal)
		}
	})

	t.Run("final tool round withholds tools so model answers in prose", func(t *testing.T) {
		var finalRoundTools = -1
		const want = "สรุปคำตอบหลังเรียกเครื่องมือครบแล้ว"
		reply, done, errs := ask(owner, "กำไรเดือนที่แล้วเท่าไร", func(round int, reqTools int, w http.ResponseWriter) {
			if round < maxAgentToolRounds {
				_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"t","type":"function","function":{"name":"think","arguments":"{\"thought\":\"step\"}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
				return
			}
			finalRoundTools = reqTools
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"`+want+`"}}]}`+"\n\ndata: [DONE]\n\n")
		})
		if finalRoundTools != 0 {
			t.Fatalf("final round sent %d tools, want 0", finalRoundTools)
		}
		if !done || len(errs) != 0 || reply != want {
			t.Fatalf("got reply=%q done=%v errs=%v, want %q", reply, done, errs, want)
		}
	})

	t.Run("long chain whose tool-less last round is empty still answers", func(t *testing.T) {
		// Gate 12-11: after 4+ calls the tool-less last round often came back empty; with tools it answered.
		const want = "ยาพาราเซตามอลคงเหลือ 42 กล่อง"
		const twoCalls = `{"index":0,"id":"a","type":"function","function":{"name":"think","arguments":"{\"thought\":\"a\"}"}},{"index":1,"id":"b","type":"function","function":{"name":"think","arguments":"{\"thought\":\"b\"}"}}`
		reply, done, errs := ask(owner, "สต็อกพาราเซตามอลเหลือเท่าไร", func(round int, reqTools int, w http.ResponseWriter) {
			switch {
			case round < maxAgentToolRounds:
				_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[`+twoCalls+`]}}]}`+"\n\ndata: [DONE]\n\n")
			case reqTools == 0:
				_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"reasoning_content":"nothing to say"}}]}`+"\n\ndata: [DONE]\n\n")
			default:
				_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"`+want+`"}}]}`+"\n\ndata: [DONE]\n\n")
			}
		})
		if !done || len(errs) != 0 || reply != want {
			t.Fatalf("got reply=%q done=%v errs=%v, want %q", reply, done, errs, want)
		}
	})

	t.Run("the last round is retried with tools once, not twice", func(t *testing.T) {
		// A merge left the retry block twice (C1, 2026-12-12): a model that kept calling tools cost one more full round.
		reply, done, errs := ask(owner, "สต็อกพาราเซตามอลเหลือเท่าไร", func(round int, reqTools int, w http.ResponseWriter) {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"t","type":"function","function":{"name":"think","arguments":"{\"thought\":\"step\"}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
		})
		mu.Lock()
		requests := roundNum
		mu.Unlock()
		if requests != maxAgentToolRounds+1 || !done || len(errs) != 0 || reply == "" {
			t.Fatalf("requests=%d (want %d) reply=%q done=%v errs=%v", requests, maxAgentToolRounds+1, reply, done, errs)
		}
	})
}
