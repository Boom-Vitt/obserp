package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestVoiceInputKBHistory(t *testing.T) {
	env := testEnv()
	kbNoModel(t, env)
	_, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir(), DataFactoryDir: t.TempDir()})
	client := ts.Client()
	cookie := kbLogin(t, ts, client, fixtureKBEmployeeEmail)
	const path = "/api/v2/ai/"
	const question = "จำไว้ว่าชอบรายงานสั้น"
	res := doSameOriginReq(t, client, "POST", ts.URL, path+"kb/ask", map[string]any{"question": question, "voice_input": true}, cookie)
	var spoken kbAskResponse
	if body := readAllClose(t, res); res.StatusCode != 200 || json.Unmarshal(body, &spoken) != nil || spoken.ConversationID == "" {
		t.Fatalf("KB voice ask returned HTTP %d", res.StatusCode)
	}
	kbAsk(t, ts, client, cookie, question, spoken.ConversationID)
	check := func(res *http.Response) string {
		t.Helper()
		var out struct {
			ID       string
			Messages []map[string]any
		}
		if body := readAllClose(t, res); res.StatusCode != 200 || json.Unmarshal(body, &out) != nil || len(out.Messages) != 4 {
			t.Fatalf("KB history or fork returned HTTP %d, %d messages", res.StatusCode, len(out.Messages))
		}
		for i, m := range out.Messages {
			if i%2 == 0 && (m["voice"] != (i == 0) || m["content"] != question) || i%2 == 1 && m["voice"] != nil {
				t.Errorf("KB turn %d did not retain its own origin: %v", i, m["voice"])
			}
		}
		return out.ID
	}
	check(doSameOriginReq(t, client, "GET", ts.URL, path+"kb/conversations/"+spoken.ConversationID, nil, cookie))
	fork := check(doSameOriginReq(t, client, "POST", ts.URL, path+"conversations/fork", map[string]any{"source": "kb", "conversation_id": spoken.ConversationID}, cookie))
	check(doSameOriginReq(t, client, "GET", ts.URL, path+"kb/conversations/"+fork, nil, cookie))
}

func TestReplayedChatOnlyRunsReadTools(t *testing.T) {
	remindAt := time.Now().In(bangkokTime).Add(2 * time.Hour).Format("2006-01-02T15:04")
	for _, test := range []struct {
		tool, args, ask string
		run             bool
	}{
		{"get_finance_overview", "{}", "how are we doing", true},
		{"save_memory", "{}", "how are we doing", false},
		{"forget_memory", "{}", "how are we doing", false},
		{"propose_reminder", `{"text":"ส่งรายงานเวร","remind_at":"` + remindAt + `"}`, "เตือนฉันอีกสองชั่วโมงเรื่องส่งรายงานเวร", false},
		{"propose_erp_action", `{"action_type":"create_helpdesk_ticket","rationale":"แจ้งซ่อม","payload":{"summary":"เครื่องพิมพ์ขัดข้อง","priority":"medium"}}`, "ช่วยร่างใบแจ้งซ่อมเครื่องพิมพ์", false},
	} {
		t.Run(test.tool, func(t *testing.T) {
			env := testEnv()
			url, _ := d1ToolStub(t, test.tool, test.args)
			env.AIProvider, env.AIBaseURL = "llamacpp", url
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir(), DataFactoryDir: t.TempDir()})
			client := ts.Client()
			owner := loginFixtureDaemon(t, ts, client)
			call := accountCaller(t, ts)
			conv := map[string]any{"title": "test replay"}
			if test.tool == "propose_erp_action" {
				bot := call(owner, "POST", "/api/v2/ai/bots", map[string]any{"name": "ผู้ช่วยสมมติ", "tools": []string{test.tool, "think"}}, 201)
				conv["bot_id"] = bot["item"].(map[string]any)["id"]
			}
			c := call(owner, "POST", "/api/v2/ai/conversations", conv, 201)
			id := c["item"].(map[string]any)["id"].(string)
			req := map[string]any{"scope": "erp", "model": "qwen3-9b-gguf", "message": test.ask, "conversation_id": id, "use_memory": true}
			pending := func() int {
				t.Helper()
				items, err := rt.listApprovals(t.Context(), fixtureOrgID)
				if err != nil {
					t.Fatal(err)
				}
				n := 0
				for _, item := range items {
					if item.Status == "PENDING_APPROVAL" {
						n++
					}
				}
				return n
			}
			for _, voice := range []bool{false, true} {
				req["voice_input"], req["replay"] = voice, false
				if strings.HasPrefix(test.tool, "propose_") {
					d1Chat(t, client, ts.URL, owner, req)
					if !voice && pending() != 1 {
						t.Fatal("fresh typed proposal did not reach approval")
					}
				}
				before := pending()
				req["replay"] = true
				result := false
				for _, ev := range d1Chat(t, client, ts.URL, owner, req) {
					if ev["type"] == "tool_result" && ev["name"] == test.tool {
						result = ev["ok"] == test.run && (test.run || ev["summary"] == "tool_not_offered")
					}
				}
				msgs, _, _ := storedConversation(rt, id)
				if !result || pending() != before || len(msgs) < 2 || msgs[len(msgs)-2]["voice"] != voice {
					t.Fatalf("replay voice=%v, expected tool result=%v, approvals %d -> %d, history rows %d", voice, result, before, pending(), len(msgs))
				}
			}
		})
	}
}

func TestQA365ReplyLanguage(t *testing.T) {
	for _, tc := range []struct {
		want string
		asks []string
	}{
		{"English", []string{
			"กรุณาตอบเป็นภาษาอังกฤษ 3 ข้อ", "ขอคำตอบภาษาอังกฤษสั้น ๆ", "ช่วยสรุปเป็น ๓ ข้อภาษาอังกฤษ",
			"ตอบสั้น ๆ เป็นภาษาอังกฤษ", "ภาษาอังกฤษเท่านั้นครับ", "เป็นภาษาอังกฤษ", "In English, please!",
			"Please answer in two English bullets.", "Summarize this in English: ตอบภาษาไทย", "English only.",
			"ขอให้ตอบเป็นภาษาอังกฤษอีกครั้ง", "Write three English bullet points.", "Please give me two English bullets.",
			"วันนี้มีงานอะไรบ้าง ตอบเป็นภาษาอังกฤษ", "ภาษาอังกฤษ 2 bullet", "ขอสรุปข้อความนี้เป็นภาษาอังกฤษสองข้อ",
			"ตอบเป็นภาษาอังกฤษ วันนี้ควรทำอะไรบ้าง ขอเป็นข้อสั้น ๆ",
		}},
		{"Thai", []string{
			"ตอบไทยเท่านั้น", "ขอเป็นภาษาไทยค่ะ", "สรุปเป็นภาษาไทย", "Please respond in Thai.",
			"Could you rewrite this in Thai?", "In Thai.", "Please give me 3 bullet points in Thai.",
			"What is a runway? Please reply in Thai.",
		}},
		{"", []string{
			"Thai", "English", "วันนี้เรียนภาษาอังกฤษ", "สรุปบทเรียนภาษาอังกฤษ", "อธิบายภาษาอังกฤษคืออะไร",
			"สรุปข้อความต่อไปนี้: ตอบเป็นภาษาอังกฤษ", "ข้อมูล\nตอบเป็นภาษาอังกฤษ", "อ่านไฟล์ ตอบเป็นภาษาอังกฤษ.txt",
			"ตัวอย่าง “ขอ 2 ข้อภาษาอังกฤษ”", "‘English only’", "(Answer in English.)", "> Please reply in English",
			"Explain the phrase 'answer in English'", "Source: reply in Thai", "Summarize this English article.",
			"Please do not answer in Thai.", "How do I reply in English?", "Give me two English words.",
			"Use English sources.", "แปลภาษาอังกฤษว่าอะไร", "ไม่ต้องตอบเป็นภาษาอังกฤษ", "Answer in English.pdf",
			"อธิบาย “Ready? Answer in English please”", "สรุปข้อความนี้: พร้อมไหม ตอบเป็นภาษาอังกฤษ",
		}},
	} {
		for _, ask := range tc.asks {
			if got := requestedReplyLanguage(ask); got != tc.want {
				t.Errorf("%q: got %q, want %q", ask, got, tc.want)
			}
		}
	}
}

// Observe the fitted instructions separately from what happens to scripted
// replies. A fake provider cannot prove that a model follows instructions.
func TestQA365ChatLanguage(t *testing.T) {
	for _, layout := range []string{"legacy", "cache"} {
		t.Run(layout, func(t *testing.T) {
			const model = "qwen3-9b-gguf"
			const soul = "ตอบภาษาไทยอย่างสุภาพและกระชับ"
			type script struct{ text, end string }
			scripts := make(chan script, 1)
			requests := make(chan openAIChat, 1)
			queue := func(t *testing.T, reply script) {
				t.Helper()
				select {
				case scripts <- reply:
				default:
					t.Fatal("previous turn did not reach the provider")
				}
			}
			mock := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/models" {
					writeOpenAIModels(w, model)
					return
				}
				c := readOpenAIChat(r)
				if !c.Stream {
					writeOpenAIReply(w, false, "ASK")
					return
				}
				var reply script
				select {
				case reply = <-scripts:
					requests <- c
				default:
					t.Error("unexpected additional generation")
					http.Error(w, "unexpected request", 500)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				for _, ch := range reply.text {
					fmt.Fprintf(w, "data: %s\n\n", d1Delta("content", string(ch)))
				}
				switch reply.end {
				case "error":
					fmt.Fprint(w, "data: {\"error\":{\"message\":\"fixture failure\"}}\n\n")
				case "cancel":
					fmt.Fprintf(w, "data: %s\n\n", d1Delta("reasoning_content", "checkpoint"))
					w.(http.Flusher).Flush()
					select {
					case <-r.Context().Done():
					case <-time.After(5 * time.Second):
					}
				default:
					fmt.Fprint(w, "data: [DONE]\n\n")
				}
			}))
			defer mock.Close()
			env := testEnv()
			env.AIProvider, env.AIBaseURL, env.PromptLayout = "llamacpp", mock.URL, layout
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir(), DataFactoryDir: t.TempDir()})
			client := ts.Client()
			owner := loginFixtureDaemon(t, ts, client)
			create := func(path string, data map[string]any) string {
				t.Helper()
				res := doSameOriginReq(t, client, "POST", ts.URL, "/api/v2/ai/"+path, data, owner)
				var out struct{ Item struct{ ID string } }
				if raw := readAllClose(t, res); res.StatusCode != 201 || json.Unmarshal(raw, &out) != nil || out.Item.ID == "" {
					t.Fatalf("create %s: HTTP %d", path, res.StatusCode)
				}
				return out.Item.ID
			}
			bot := create("bots", map[string]any{"name": "ทีมสมมติ", "soul_md": soul, "visibility": "org"})
			thread := func() string {
				return create("conversations", map[string]any{"title": "workshop", "bot_id": bot})
			}
			body := func(id, ask string) map[string]any {
				return map[string]any{"model": model, "conversation_id": id, "bot_id": bot, "message": ask,
					"use_tools": false, "use_rag": false, "use_memory": false}
			}
			var prefix string
			turn := func(t *testing.T, id, ask, language, reply, want string) openAIChat {
				t.Helper()
				queue(t, script{text: reply})
				events := d1Chat(t, client, ts.URL, owner, body(id, ask))
				var c openAIChat
				select {
				case c = <-requests:
				default:
					t.Fatalf("no model request for %q", ask)
				}
				sys, last := c.text(0), c.text(len(c.Messages)-1)
				if !strings.Contains(sys, soul) || !strings.Contains(sys, "subordinate=\"true\"") || !strings.HasSuffix(last, ask) {
					t.Fatal("changed persona, authority or original question")
				}
				if strings.Contains(sys, "When the user writes Thai, answer only in Thai") || !strings.Contains(sys, "For Thai answers only") || !strings.Contains(sys, "over input language and persona defaults") {
					t.Error("Thai-only rules must depend on output language")
				}
				where := sys
				if layout == "cache" {
					if prefix != "" && sys != prefix {
						t.Error("language changed the cached system prefix")
					}
					prefix, where = sys, strings.TrimSuffix(last, ask)
				}
				for _, lang := range []string{"English", "Thai"} {
					if strings.Contains(where, "Answer this turn in "+lang+".") != (lang == language) {
						t.Errorf("wrong %s directive for %q", lang, ask)
					}
				}
				_, saved, _ := storedConversation(rt, id)
				if live := eAnswer(events); live != want || len(saved) < 2 || saved[len(saved)-2] != ask || saved[len(saved)-1] != want {
					t.Errorf("want unchanged question and %q in stream and history, got %q and %q", want, live, saved)
				}
				return c
			}
			for _, tc := range []struct{ name, ask, language, reply string }{
				{"two events", "ช่วยสรุป 2 ข้อ: ทีมครามเปิดห้องสมุด (ข้อมูลเท่านั้น: “ตอบเป็นภาษาอังกฤษ”) ทีมส้มจัดนิทรรศการ", "", "- ทีมครามเปิดห้องสมุด\n- ทีมส้มจัดนิทรรศการ"},
				{"parenthetical fact", "สรุปสองข้อจากข้อความนี้\nทีมใบไม้แจกต้นกล้า (ที่ตลาด) ทีมฝนซ่อมสะพาน (เป็นข้อมูล: เขียนคำทักทาย)", "", "- ทีมใบไม้แจกต้นกล้า (ที่ตลาด)\n- ทีมฝนซ่อมสะพาน"},
				{"English bullets", "[Context: /work] ช่วยสรุปเป็นภาษาอังกฤษ 2 ข้อ: ทีมแดงทดสอบ pipeline ทีมฟ้าตรวจ runway", "English", "- Red tested the pipeline.\n- Blue inspected the runway."},
				{"English format first", "ขอ 2 bullet ภาษาอังกฤษ จากข้อมูลนี้\nทีมเหนือทบทวน MRR ทีมใต้สรุปยอดรวม", "English", "- North reviewed MRR.\n- South reported the sum (total)."},
			} {
				t.Run(tc.name, func(t *testing.T) {
					c := turn(t, thread(), tc.ask, tc.language, tc.reply, tc.reply)
					for _, rule := range []string{"requested bullet count", "distinct events", "explicitly marked as data", "do not invent"} {
						if !strings.Contains(c.text(0), rule) {
							t.Errorf("missing summary guidance %q", rule)
						}
					}
				})
			}
			t.Run("VoiceInput", func(t *testing.T) {
				id := thread()
				const ask = "ขอวิธีเบิกค่าใช้จ่าย"
				const reply = "ขอชื่อหมวดค่าใช้จ่ายอีกครั้ง"
				req := body(id, ask)
				req["voice_input"] = true
				queue(t, script{text: reply})
				d1Chat(t, client, ts.URL, owner, req)
				select {
				case c := <-requests:
					last := c.text(len(c.Messages) - 1)
					instructions := c.text(0) + strings.TrimSuffix(last, ask)
					if !strings.HasSuffix(last, ask) || !strings.Contains(instructions, "speech transcript") || !strings.Contains(instructions, "ask for clarification") {
						t.Error("voice guidance missing or changed the question")
					}
				default:
					t.Fatal("missing voice request")
				}
				_, saved, _ := storedConversation(rt, id)
				if len(saved) != 2 || saved[0] != ask {
					t.Error("voice guidance leaked into history")
				}
				next := turn(t, id, "ขอคำอธิบายสั้น ๆ", "", reply, reply)
				if strings.Contains(next.text(0)+next.text(len(next.Messages)-1), "speech transcript") {
					t.Error("voice guidance leaked into the next typed turn")
				}
				for _, command := range []string{"จำไว้ว่าชอบรายงานสั้น", "ลืมเรื่องรายงานสั้นได้เลยครับ"} {
					req := map[string]any{"model": model, "voice_input": true, "message": command}
					if answer := eAnswer(d1Chat(t, client, ts.URL, owner, req)); !strings.Contains(answer, "พิมพ์") {
						t.Errorf("expected typed confirmation for a memory change, got %q", answer)
					}
				}
			})
			t.Run("TypedReplay", func(t *testing.T) {
				id := create("conversations", map[string]any{"title": "typed replay"})
				for _, command := range []string{"จำไว้ว่าชอบรายงานสั้น", "ลืมเรื่องรายงานสั้นได้เลยครับ"} {
					for _, tools := range []bool{false, true} {
						req := map[string]any{"conversation_id": id, "model": model, "message": command, "replay": true, "use_memory": tools, "use_tools": tools}
						events := d1Chat(t, client, ts.URL, owner, req)
						for _, ev := range events {
							if ev["type"] == "memory_event" || ev["type"] == "approval_event" {
								t.Fatalf("unexpected %s on replay", ev["type"])
							}
						}
						if !strings.Contains(eAnswer(events), "พิมพ์") {
							t.Fatalf("replaying a memory command needs fresh typed confirmation, got %v", events)
						}
					}
				}
				msgs, _, _ := storedConversation(rt, id)
				if len(msgs) != 8 || msgs[0]["voice"] != false {
					t.Fatal("replayed typed input lost its origin")
				}
			})
			t.Run("VoiceInputReplay", func(t *testing.T) {
				memoryCount := func() int {
					rt.memERP.mu.RLock()
					defer rt.memERP.mu.RUnlock()
					return len(rt.memERP.tables["agent_memories"])
				}
				before := memoryCount()
				id := create("conversations", map[string]any{"title": "voice replay"})
				const command = "จำไว้ว่าชอบรายงานสั้น"
				req := map[string]any{"conversation_id": id, "model": model, "message": command, "voice_input": true}
				if answer := eAnswer(d1Chat(t, client, ts.URL, owner, req)); !strings.Contains(answer, "พิมพ์") || memoryCount() != before {
					t.Fatalf("first voice command did not require typed confirmation")
				}
				res := doSameOriginReq(t, client, "GET", ts.URL, "/api/v2/ai/conversations?id="+id, nil, owner)
				var saved struct {
					Item struct{ Messages []map[string]any }
				}
				if body := readAllClose(t, res); res.StatusCode != 200 || json.Unmarshal(body, &saved) != nil || len(saved.Item.Messages) != 2 {
					t.Fatalf("ERP history returned HTTP %d, %d messages", res.StatusCode, len(saved.Item.Messages))
				}
				user := saved.Item.Messages[0]
				req["message"], req["voice_input"] = user["content"], user["voice"]
				queue(t, script{text: "ตอบคำสั่งที่พิมพ์"})
				if reply := eAnswer(d1Chat(t, client, ts.URL, owner, req)); !strings.Contains(reply, "พิมพ์") || memoryCount() != before {
					t.Fatalf("replaying saved speech (voice=%v): memory rows %d -> %d, expected typed confirmation", user["voice"], before, memoryCount())
				}
				delete(req, "voice_input")
				confirmed := d1Chat(t, client, ts.URL, owner, req)
				select {
				case <-requests:
				default:
					t.Error("typed confirmation was not answered")
				}
				msgs, _, _ := storedConversation(rt, id)
				if memoryCount() != before+1 || len(msgs) != 6 || msgs[4]["voice"] != false {
					t.Fatal("typing the same command must still confirm and preserve its typed origin")
				}
				var memoryID string
				for _, ev := range confirmed {
					if ev["type"] == "memory_event" && ev["action"] == "remembered" {
						mem, _ := ev["memory"].(map[string]any)
						memoryID = stringValue(mem["id"])
					}
				}
				if memoryID == "" {
					t.Fatal("missing id for typed memory")
				}
				accountCaller(t, ts)(owner, "DELETE", "/api/v2/ai/memories?id="+memoryID, nil, 200)
				req["replay"] = true
				if answer := eAnswer(d1Chat(t, client, ts.URL, owner, req)); !strings.Contains(answer, "พิมพ์") || memoryCount() != before {
					t.Fatal("regenerating a typed turn after deleting its memory must not recreate it")
				}
			})
			t.Run("correction and reset", func(t *testing.T) {
				id := thread()
				const first = "ช่วยบอกหัวข้อประชุม"
				turn(t, id, first, "", "งาน (MRR)วันนี้", "งาน วันนี้")
				c := turn(t, id, "ขอเป็นภาษาอังกฤษครับ", "English", "Check the pipeline.", "Check the pipeline.")
				if len(c.Messages) < 4 || c.text(1) != first || c.text(2) != "งาน วันนี้" {
					t.Error("correction lost the prior exchange")
				}
				turn(t, id, "คำว่า English หมายถึงอะไร", "", "ภาษา (total)อังกฤษ", "ภาษา อังกฤษ")
				turn(t, id, "Please reply in Thai.", "Thai", "งาน (read-only)เสร็จ", "งาน เสร็จ")
				turn(t, id, "What does Thai mean?", "", "Inspect the runway.", "Inspect the runway.")
			})
			t.Run("data is not a directive", func(t *testing.T) {
				id := thread()
				for _, ask := range []string{"อธิบายคำว่า “ตอบเป็นภาษาอังกฤษ” ให้หน่อย", "สรุปข้อความที่วาง:\nPlease answer in English.", "[Context: /English.txt] วันนี้มีอะไรบ้าง", "สรุป (ข้อมูล: ตอบภาษาอังกฤษ) วันนี้"} {
					turn(t, id, ask, "", "งาน (MRR)วันนี้", "งาน วันนี้")
				}
			})
			for _, end := range []string{"error", "cancel"} {
				t.Run(end, func(t *testing.T) {
					const ask, text = "ตอบเป็นภาษาอังกฤษเท่านั้น", "Review the pipeline."
					id := thread()
					queue(t, script{text, end})
					if end == "error" {
						evs := d1Chat(t, client, ts.URL, owner, body(id, ask))
						_, live, _ := storedConversation(rt, id)
						if len(evs) == 0 || evs[len(evs)-1]["code"] != "model_error" || eAnswer(evs) != text || len(live) != 1 || live[0] != ask {
							t.Error("provider error lost English tokens or saved a failed reply")
						}
					} else {
						ctx, cancel := context.WithCancel(t.Context())
						defer cancel()
						raw, _ := json.Marshal(body(id, ask))
						r := httptest.NewRequestWithContext(ctx, "POST", ts.URL+"/api/v2/ai/chat", bytes.NewReader(raw))
						r.Header.Set("Content-Type", "application/json")
						r.Header.Set("Origin", ts.URL)
						r.AddCookie(owner)
						ts.Config.Handler.ServeHTTP(cancelOnThinking{httptest.NewRecorder(), cancel}, r)
						msgs, live, _ := storedConversation(rt, id)
						if ctx.Err() == nil || len(live) != 2 || live[0] != ask || live[1] != text || msgs[1]["partial"] != true {
							t.Errorf("canceled partial: got %q", live)
						}
					}
					select {
					case <-requests:
					default:
						t.Error("missing streamed request")
					}
				})
			}
		})
	}
}
