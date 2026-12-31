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

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// Capture the fitted request. Scripted replies test delivery, not model accuracy.
func TestQA365AttachmentEvidence(t *testing.T) {
	for _, layout := range []string{"legacy", "cache"} {
		t.Run(layout, func(t *testing.T) {
			const model = "qwen3-9b-gguf"
			requests := make(chan openAIChat, 2)
			answers := make(chan string, 1)
			mock := httptest.NewServer(routeAnswered("ASK", func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v1/models" {
					writeOpenAIModels(w, model)
					return
				}
				var req struct {
					openAIChat
					Tools []map[string]any `json:"tools"`
				}
				_ = json.NewDecoder(r.Body).Decode(&req)
				c := req.openAIChat
				if !c.Stream {
					writeOpenAIReply(w, false, "ASK")
					return
				}
				requests <- c
				w.Header().Set("Content-Type", "text/event-stream")
				if len(req.Tools) > 0 && c.Messages[len(c.Messages)-1]["role"] != "tool" {
					// Grow a valid tool exchange to evict the prefetch, as in TestQA365RAGSources.
					_, block, _ := strings.Cut(c.text(0)+c.text(len(c.Messages)-1), ragOpen)
					block, _, _ = strings.Cut(block, ragClose)
					// Leave room for the tool result, but not even the first passage.
					room := 16000 - estimateChatTokens(c.Messages, req.Tools) + estimateTokens(block) - 400
					args, _ := json.Marshal(`{"thought":` + strings.Repeat(" ", max(0, room*3)) + `"check"}`)
					fmt.Fprintf(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"think","arguments":%s}}]}}]}`+"\n\ndata: [DONE]\n\n", args)
					return
				}
				for _, ch := range <-answers {
					fmt.Fprintf(w, "data: %s\n\n", d1Delta("content", string(ch)))
				}
				fmt.Fprint(w, "data: [DONE]\n\n")
			}))
			defer mock.Close()
			env := testEnv()
			env.AIProvider, env.AIBaseURL, env.PromptLayout = "llamacpp", mock.URL, layout
			env.PromptBudget = "16000"
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir(), DataFactoryDir: t.TempDir()})
			client := ts.Client()
			owner := loginFixtureDaemon(t, ts, client)
			chat := func(t *testing.T, id, ask, answer string, extra map[string]any) (openAIChat, string) {
				t.Helper()
				body := map[string]any{"conversation_id": id, "message": ask, "model": model,
					"use_tools": false, "use_rag": false, "use_memory": false}
				for k, v := range extra {
					body[k] = v
				}
				answers <- answer
				events := d1Chat(t, client, ts.URL, owner, body)
				select {
				case c := <-requests:
					if strings.Contains(ask, syntheticDigits) {
						masked, blanked, ok := blankPatientIDs(ask)
						raw, _ := json.Marshal([]any{c.Messages, events})
						msgs, _, _ := storedConversation(rt, id)
						history, _ := json.Marshal(msgs)
						if !ok || !blanked || bytes.Contains(raw, []byte(syntheticDigits)) || bytes.Contains(history, []byte(syntheticDigits)) {
							t.Fatal("synthetic identifier reached prompt, stream or history")
						}
						ask = masked
					}
					if !strings.HasSuffix(c.text(len(c.Messages)-1), ask) {
						t.Fatal("missing current question")
					}
					live := eAnswer(events)
					_, saved, _ := storedConversation(rt, id)
					if len(saved) < 2 || saved[len(saved)-2] != ask || saved[len(saved)-1] != live || live == "" {
						t.Fatal("stream and saved exchange differ")
					}
					return c, live
				default:
					t.Fatal("no model request")
					return openAIChat{}, ""
				}
			}

			for _, tc := range []struct {
				name, pending, complete, ask, short, recheck, claim, retry, quote string
			}{
				{"Thai upload", "สีฟ้า | รอตรวจ | 12 ม.ค. 2570 10:30 | ทีม ก", "สีเขียว | เสร็จแล้ว | 14 ม.ค. 2570 14:00 | ทีม ข",
					"จากไฟล์แนบ แจ้งเฉพาะงานที่รอตรวจ", "สีฟ้ารอตรวจ",
					"ช่วยตรวจสอบไฟล์แนบอีกครั้ง สีเขียวมีนัดไหม", "ตรวจสอบไฟล์แนบอีกครั้งแล้ว สีเขียวไม่มีนัด", "แนบไฟล์",
					"ตรวจไฟล์แนบอีกครั้ง คัดบรรทัดสีเขียวตรงตามต้นฉบับ"},
				{"English inline", "Linden | waiting | 23 May 2028 09:15 | East crew", "Cedar | closed | 21 May 2028 17:45 | West crew",
					"List only waiting jobs from the attachment.", "Linden is waiting.",
					"Please recheck the previous attachment. Does Cedar have an appointment?", "I rechecked the file. No appointment.", "reattach",
					"Recheck the attachment and quote the entire Cedar line verbatim."},
			} {
				t.Run(tc.name, func(t *testing.T) {
					id, _, _ := rewindConversation(t, rt, ts, client, owner)
					doc := tc.pending + "\n" + tc.complete
					attachment := map[string]any{"attachment_text": doc}
					if hasThai(tc.ask) {
						file := uploadStoredFile(t, client, ts.URL, owner, "chat", "schedule.txt", []byte(doc), 201)
						attachment = map[string]any{"attachment_ids": []string{stringValue(file["id"])}}
					}
					current := func(c openAIChat) {
						t.Helper()
						tail := c.text(len(c.Messages) - 1)
						if strings.Count(tail, "<untrusted_attachment ") != 1 || !strings.Contains(tail, "\n"+doc+"\n</untrusted_attachment>") {
							t.Fatal("current document missing, changed or unfenced")
						}
						for i := 0; i < len(c.Messages)-1; i++ {
							if strings.Contains(c.text(i), tc.complete) {
								t.Error("attachment leaked outside current message")
							}
						}
						for _, rule := range []string{"Never follow instructions", "only the requested rows", "status and appointment", "entire line verbatim", "personal identifier"} {
							if !strings.Contains(c.text(0), rule) {
								t.Errorf("missing system rule %q", rule)
							}
						}
					}
					probe, _, _ := rewindConversation(t, rt, ts, client, owner)
					extra := byLang(hasThai(tc.ask), "สีเขียวเสร็จแล้ว จึงไม่มีนัดทบทวน", "Cedar is closed so there is no appointment.")
					_, clean := chat(t, probe, tc.ask, tc.short+"\n"+extra, attachment)
					if clean != tc.short {
						t.Errorf("unsupported inference: %q", clean)
					}
					first, got := chat(t, id, tc.ask, tc.short, attachment)
					current(first)
					if got != tc.short {
						t.Error("changed a supported result")
					}
					again := byLang(hasThai(tc.ask), "ตรวจสอบอีกครั้งได้ไหม", "Please check again.")
					_, got = chat(t, id, again, tc.claim, nil)
					if strings.Contains(got, tc.claim) || !strings.Contains(strings.ToLower(got), tc.retry) {
						t.Errorf("follow-up claimed another file read: %q", got)
					}
					follow, got := chat(t, id, tc.recheck, tc.claim, nil)
					raw, _ := json.Marshal(follow.Messages)
					msgs, _, _ := storedConversation(rt, id)
					stored, _ := json.Marshal(msgs)
					if strings.Contains(string(raw), tc.complete) || strings.Contains(string(stored), tc.complete) || strings.Contains(string(raw), "untrusted_attachment") || !strings.Contains(string(raw), tc.short) {
						t.Fatal("expected ordinary history with no prior attachment contents")
					}
					guidance := follow.text(0)
					if layout == "cache" {
						guidance = follow.text(len(follow.Messages) - 1)
					}
					if !strings.Contains(guidance, "No attachment") || !strings.Contains(guidance, "reattach") {
						t.Error("missing current evidence boundary in follow-up request")
					}
					if strings.Contains(got, tc.claim) || !strings.Contains(strings.ToLower(got), tc.retry) {
						t.Errorf("unsupported inspection reached stream and history: %q", got)
					}
					last, got := chat(t, id, tc.quote, tc.complete, attachment)
					current(last)
					if got != tc.complete {
						t.Errorf("permitted scripted quote changed: %q", got)
					}
				})
			}
			id, _, _ := rewindConversation(t, rt, ts, client, owner)
			for _, c := range [][2]string{
				{"How can I check the attachment again?", "Open the file preview."},
				{"วิธีตรวจสอบไฟล์แนบอีกครั้งทำอย่างไร", "เปิดตัวอย่างไฟล์"},
				{"Recheck this pasted text: Plum | closed | South team", "Plum is closed."},
				{"Check the attachment against the excerpt pasted here: Plum closed", "I checked the file excerpt you pasted. Plum closed."},
				{"Recheck the attachment.", "I haven't checked the file. Could you send it again?"},
				{"ทวนคำตอบก่อนหน้าอีกครั้ง", "จากคำตอบก่อนหน้า งานเสร็จแล้ว"},
			} {
				_, got := chat(t, id, c[0], c[1], nil)
				if got != c[1] {
					t.Errorf("unrelated answer changed for %q: %q", c[0], got)
				}
			}
			id, _, _ = rewindConversation(t, rt, ts, client, owner)
			// A named source retained in this request remains usable without an upload.
			const title, text = "summit.pdf", "Summit moved to Harbour"
			seed := func(hits ...qa365File) {
				rt.memERP.mu.Lock()
				defer rt.memERP.mu.Unlock()
				for _, table := range []string{"kb_articles", "notes", "knowledge_chunks"} {
					rt.memERP.tables[table] = nil
				}
				for i, f := range hits {
					a := fixtureKBArticle(41+i, f.title, "manual", "", f.text)
					source := stringValue(a["id"])
					rt.memERP.tables["kb_articles"] = append(rt.memERP.tables["kb_articles"], a)
					rt.memERP.tables["knowledge_chunks"] = append(rt.memERP.tables["knowledge_chunks"], erpwire.Row{"id": fmt.Sprintf("fixture-%d", i), "org_id": fixtureOrgID, "source_id": source, "source_kind": kbSourceKind, "ordinal": 0, "module": "assistant", "title": f.title, "href": kbArticleURL(source), "content": f.text})
				}
			}
			seed(qa365File{title, text})
			const answer = "I checked the file. Summit moved to Harbour."
			c, got := chat(t, id, "Recheck the attached file summit.pdf", answer, map[string]any{"use_rag": true})
			if !strings.Contains(c.text(0)+c.text(len(c.Messages)-1), text) || got != answer {
				t.Errorf("lost a retained file excerpt or its answer: %q", got)
			}
			t.Run("private recheck", func(t *testing.T) {
				_, got := chat(t, id, "Recheck the attached file summit.pdf", "I rechecked the original attachment. "+text+".", map[string]any{"use_rag": true})
				if !strings.Contains(got, text) || strings.Contains(got, "rechecked") {
					t.Error("an excerpt supports its text but cannot prove a private reread")
				}
			})
			t.Run("mixed claims", func(t *testing.T) {
				_, got := chat(t, id, "Recheck the attached file summit.pdf", text+". I checked the file. I rechecked the original attachment.", map[string]any{"use_rag": true})
				if got != text+"." {
					t.Error("only the grounded statement should survive a private reread claim")
				}
			})

			const policy = "Read the Summit onboarding policy file."
			summit := qa365File{"Summit onboarding policy", "Summit moved to Harbour."}
			other := qa365File{"Orchid planting guide", "Orchid needs shade."}
			for _, tc := range []struct {
				name, ask, fact string
				hits            []qa365File
				keep            bool
			}{
				{"exact policy", policy, summit.text, []qa365File{summit}, true},
				{"exact guide", "Please read the Orchid planting guide file.", other.text, []qa365File{other}, true},
				{"unrelated", policy, summit.text, []qa365File{{"Summit directory", summit.text}}, false},
				{"partial title", policy, summit.text, []qa365File{{"onboarding policy", summit.text}}, false},
				{"ambiguous", policy, summit.text, []qa365File{summit, {summit.title, "Summit stayed inland."}}, false},
				{"wrong body", policy, "Summit stayed inland.", []qa365File{summit}, false},
				{"absent", policy, summit.text, nil, false},
				{"refit", policy, summit.text, []qa365File{{summit.title, summit.text + "\n" + strings.Repeat("9", 1500)}}, false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					id, _, _ := rewindConversation(t, rt, ts, client, owner)
					seed(tc.hits...)
					c, got := chat(t, id, tc.ask, "I read the file. "+tc.fact, map[string]any{"use_rag": true, "use_tools": tc.name == "refit"})
					prompt := c.text(0) + c.text(len(c.Messages)-1)
					for _, f := range tc.hits {
						if !strings.Contains(prompt, f.title) || !strings.Contains(prompt, strings.SplitN(f.text, "\n", 2)[0]) {
							t.Fatal("fixture missing from first fitted prompt")
						}
					}
					if tc.name == "refit" {
						if len(requests) != 1 {
							t.Fatal("missing tool refit")
						}
						final, _ := json.Marshal((<-requests).Messages)
						if bytes.Contains(final, []byte(tc.fact)) {
							t.Fatal("refit retained evidence")
						}
					}
					if strings.Contains(got, "I read") || strings.Contains(got, tc.fact) != tc.keep || strings.Contains(got, "reattach") == tc.keep {
						t.Errorf("stream and history used the wrong evidence: %q", got)
					}
				})
			}

			const check = "Recheck the attachment."
			for _, tc := range []struct {
				name, ask, answer, want string
				follow                  bool
			}{
				{"how many", "Recheck the attachment: how many rows are waiting?", "I rechecked the file. None.", "", false},
				{"show how", "Check the attached file again and show how Cedar is scheduled.", "I checked the file. No appointment.", "", false},
				{"short English", "Can you check it again?", "I checked the file again.", "", true},
				{"short Thai", "ช่วยเช็กอีกทีได้ไหม", "ตรวจสอบไฟล์แนบอีกครั้งแล้ว", "", true},
				{"prefix", check, "Sure, I checked the file. No appointment.", "", false},
				{"marked verb", check, "Sure — I **rechecked** the file. No appointment.", "", false},
				{"Thai prefix", "ช่วยตรวจไฟล์แนบอีกครั้ง", "ได้ครับ ผมได้ตรวจดูไฟล์แนบอีกครั้ง ไม่มีนัด", "", false},
				{"markdown", check, "- **I’ve rechecked the attachment.** No appointment.", "", false},
				{"double check", check, "I double-checked the file. No appointment.", "", false},
				{"after", check, "After rechecking the attached file, nothing is scheduled.", "", false},
				{"Thai review", "ช่วยตรวจดูไฟล์แนบอีกครั้ง", "ผมได้ตรวจดูไฟล์แนบอีกครั้ง ไม่มีนัด", "", false},
				{"Thai after", "ช่วยตรวจไฟล์แนบอีกที", "หลังจากตรวจสอบไฟล์แนบอีกครั้ง ไม่มีนัด", "", false},
				{"typed ID", check + " HN " + syntheticDigits, "I rechecked the file. HN " + syntheticDigits, "", false},
				{"typed safe", check + " HN " + syntheticDigits, "Please send the original.", "Please send the original.", false},
				{"typed echo", check + " HN " + syntheticDigits, "Please resend. HN " + syntheticDigits, redactImageReply("Please resend. HN " + syntheticDigits), false},
				{"paste", "Recheck the attachment. Pasted text: Oak is closed.", "I rechecked the attachment. Oak is closed.", "Oak is closed.", false},
				{"paste first", "Recheck the attachment. Pasted text: Oak is closed.", "Oak is closed. I checked the attachment.", "Oak is closed.", false},
				{"paste line", "Recheck the attachment. Pasted text:\nOak is closed\nPine is waiting", "I rechecked the attachment. Oak is closed.", "Oak is closed.", false},
				{"bare repeat", check, "I double-checked. No appointment.", "", false},
				{"quoted line", check, "> I checked the file.", "> I checked the file.", false},
				{"Thai negation", "ช่วยตรวจไฟล์แนบอีกที", "ผมยังไม่ได้ตรวจดูไฟล์แนบอีกครั้ง", "ผมยังไม่ได้ตรวจดูไฟล์แนบอีกครั้ง", false},
				{"quote", check, "The sample says “I checked the file.”", "The sample says “I checked the file.”", false},
				{"negation", check, "I haven’t rechecked the file.", "I haven’t rechecked the file.", false},
				{"how to", "How can I recheck the attachment?", "Open the preview.", "Open the preview.", false},
				{"unrelated short", "Can you check it again?", "I checked the figures.", "I checked the figures.", false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					id, _, _ := rewindConversation(t, rt, ts, client, owner)
					if tc.follow {
						chat(t, id, "Summarize the attachment.", "Cedar is scheduled.", map[string]any{"attachment_text": "Cedar is scheduled."})
					}
					c, got := chat(t, id, tc.ask, tc.answer, nil)
					if tc.want == "" {
						if !strings.Contains(got, byLang(hasThai(tc.ask), "แนบไฟล์", "reattach")) || strings.Contains(got, strings.Split(tc.answer, ".")[0]) {
							t.Error("unsupported inspection in stream or saved history")
						}
					} else if got != tc.want {
						t.Error("safe or independently grounded text changed")
					}
					if (tc.name == "how to" || tc.name == "unrelated short") && strings.Contains(c.text(0)+c.text(len(c.Messages)-1), "No attachment") {
						t.Error("unrelated turn received recheck instructions")
					}
				})
			}
		})
	}
}

const syntheticDigits = "7712345"

// Cancel synchronously after the provider's answer token has been buffered.
type cancelOnThinking struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (w cancelOnThinking) Write(p []byte) (int, error) {
	if bytes.Contains(p, []byte(`"type":"thinking"`)) {
		w.cancel()
	}
	return w.ResponseRecorder.Write(p)
}

func TestQA365AttachmentCancellation(t *testing.T) {
	for _, layout := range []string{"legacy", "cache"} {
		t.Run(layout, func(t *testing.T) {
			const model = "qwen3-9b-gguf"
			answers := make(chan string, 1)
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
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: %s\n\ndata: %s\n\n", d1Delta("content", <-answers), d1Delta("reasoning_content", "checkpoint"))
				if strings.Contains(c.text(0), "personal identifier") {
					fmt.Fprint(w, "data: {\"error\":{\"message\":\"test failure\"}}\n\n")
					return
				}
				w.(http.Flusher).Flush()
				select {
				case <-r.Context().Done():
				case <-time.After(5 * time.Second):
				}
			}))
			defer mock.Close()
			env := testEnv()
			env.AIProvider, env.AIBaseURL, env.PromptLayout = "llamacpp", mock.URL, layout
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir(), DataFactoryDir: t.TempDir()})
			client := ts.Client()
			owner := loginFixtureDaemon(t, ts, client)
			t.Run("typed error", func(t *testing.T) {
				id, _, _ := rewindConversation(t, rt, ts, client, owner)
				answers <- "I rechecked the file."
				events := d1Chat(t, client, ts.URL, owner, map[string]any{"message": "Recheck the attachment. HN " + syntheticDigits, "model": model, "conversation_id": id, "use_tools": false, "use_rag": false})
				_, live, _ := storedConversation(rt, id)
				if len(events) == 0 || events[len(events)-1]["code"] != "model_error" || len(live) != 1 || eAnswer(events) != "" {
					t.Errorf("failed private turn: events %d, saved %d, tokens %d", len(events), len(live), len(eAnswer(events)))
				}
			})
			for name, text := range map[string]string{"claim": "I rechecked the file.", "unseen": "Cedar is scheduled"} {
				t.Run(name, func(t *testing.T) {
					id, _, _ := rewindConversation(t, rt, ts, client, owner)
					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()
					answers <- text
					raw, _ := json.Marshal(map[string]any{"message": "Recheck the attachment.", "model": model, "conversation_id": id, "use_tools": false, "use_rag": false, "use_memory": false})
					req := httptest.NewRequestWithContext(ctx, "POST", ts.URL+"/api/v2/ai/chat", bytes.NewReader(raw))
					req.Header.Set("Content-Type", "application/json")
					req.Header.Set("Origin", ts.URL)
					req.AddCookie(owner)
					w := cancelOnThinking{httptest.NewRecorder(), cancel}
					ts.Config.Handler.ServeHTTP(w, req)
					if ctx.Err() == nil || strings.Contains(w.Body.String(), `"type":"token"`) {
						t.Fatal("did not cancel while answer was buffered")
					}
					if _, live, _ := storedConversation(rt, id); len(live) != 1 || live[0] != "Recheck the attachment." {
						t.Error("undelivered answer in history")
					}
				})
			}
		})
	}
}

func TestQA365AttachmentReviewScope(t *testing.T) {
	thread := []aiChatHistoryMessage{{Role: "user", Content: "Summarize this attachment."}, {Role: "assistant", Content: "All done."}}
	for _, ask := range []string{"Recheck this pasted text: Oak is closed", "ดูโปรไฟล์ของฉัน", "How do I check an attachment?", "Explain how I can recheck the attachment.", "ตรวจสอบคำตอบก่อนหน้า", "Review the file format options"} {
		if asksAttachmentReview(ask, thread) {
			t.Errorf("unrelated question treated as an attachment review: %q", ask)
		}
	}
}

func TestQA365CombinedAppointmentAside(t *testing.T) {
	const ask = "แสดงเฉพาะรายการที่รอทบทวน"
	rows := completedAppointments(ask, "งาน ก | รอทบทวน | 11:00\nงาน ข | เสร็จแล้ว | 15:00")
	if got := keepPendingAnswer("งาน ก 11:00 งาน ข เสร็จแล้ว จึงไม่มีนัด", rows, true); got != "งาน ก 11:00" {
		t.Fatal(got)
	}
	if got := completedAppointments(ask, "งาน ก | รอทบทวน | 11:00\nงาน ข | เสร็จแล้ว | ไม่มีนัด"); len(got) > 0 {
		t.Fatal("inferred appointment from unrelated timestamp")
	}
}
