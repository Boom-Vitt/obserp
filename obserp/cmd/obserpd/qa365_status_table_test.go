package main

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

const (
	statusAsk      = qa365Ask + "\n" + qa365Rows
	statusPending  = qa365Header + "|B|2|\n|C|5|\n|รวม|7|"
	statusHeaderEN = "|Name|Count|\n|---|---:|\n"
	statusAll      = qa365Header + "|A|3|\n|B|2|\n|C|5|\n|รวม|10|"
)

func TestQA365StatusTableCorrection(t *testing.T) {
	for _, c := range []struct{ name, ask, answer, want string }{
		{"all rows", statusAsk, statusAll, statusPending},
		{"extra zero", statusAsk, qa365Header + "|A|0|\n" + qa365Body, statusPending},
		{"swapped", statusAsk, qa365Header + "|B|5|\n|C|2|\n|รวม|7|", statusPending},
		{"wrong total", statusAsk, strings.Replace(statusPending, "|7|", "|3|", 1), statusPending},
		{"duplicate output", statusAsk, qa365Header + "|C|5|\n|C|5|\n|รวม|10|", statusPending},
		{"opposite", "show only done rows\n" + qa365Rows, statusAll, statusHeaderEN + "|A|3|\n|Total|3|"},
		{"source order", "list only open items with total\nFox Open 9\nOak closed 8\nAsh open 0", statusAll, statusHeaderEN + "|Fox|9|\n|Ash|0|\n|Total|9|"},
		{"label containing THB", "show only open rows\nNorthbank open 2", statusAll, statusHeaderEN + "|Northbank|2|\n|Total|2|"},
		{"Thai", "เฉพาะ รอดำเนินการ\nข ยกเลิก ๘\nค รอดำเนินการ ๒\nก รอดำเนินการ ๔", statusAll, qa365Header + "|ค|2|\n|ก|4|\n|รวม|6|"},
		{"polite", qa365Ask + "ครับ\n" + qa365Rows, statusAll, statusPending},
		{"none", "only cancelled\n" + qa365Rows, statusAll, statusHeaderEN + "|Total|0|"},
	} {
		t.Run(c.name, func(t *testing.T) {
			note, got := unbackedReply(c.answer, c.ask, c.ask, nil, hasThai(c.ask), false, false, false)
			if got != c.want || note == "" || hasThai(note) != hasThai(c.ask) || strings.Contains(note, "|") || eDigits.MatchString(note) {
				t.Fatalf("incorrect replacement or warning: %q %q", got, note)
			}
		})
	}
}

func TestQA365StatusTableVerified(t *testing.T) {
	for _, c := range []struct{ ask, answer string }{
		{statusAsk, qa365Header + "|C|5|\n|B|2|\n|รวม|๗ รายการ|"},
		{statusAsk, qa365Header + "|B|2|\n|C|5|\n|**Total**|**7**|"},
		{"only pending\n" + qa365Rows, "Here are the pending rows:\n" + statusPending},
		{qa365Ask + "\nA pending 0\nB done 1", qa365Header + "|A|๐|\n|รวม|0 รายการ|"},
		{qa365Ask + "\nA done 2", qa365Header + "|รวม|๐ รายการ|"},
		{"show only done rows\n" + qa365Rows, statusHeaderEN + "| A | 3 |\n| Total | 3 |"},
		{"Explain this format\n" + qa365Rows, statusAll},
		{"Show all rows\n" + qa365Rows, statusAll},
		{"Show all rows and total\n" + qa365Rows, statusAll},
		{statusAsk, "Please clarify the input."},
	} {
		if note, got := unbackedReply(c.answer, c.ask, c.ask, nil, hasThai(c.ask), false, false, false); note != "" || got != c.answer {
			t.Errorf("changed valid or unrelated reply for %q: %q %q", c.ask, got, note)
		}
	}
}

func TestQA365StatusTableWithheld(t *testing.T) {
	for _, ask := range []string{
		statusAsk + "\nB pending 2", statusAsk + "\nb done 1", statusAsk + "\nD pending -1",
		statusAsk + "\nD pending 1.2", statusAsk + "\nD pending 18446744073709551616",
		statusAsk + "\nD pending 999999999", statusAsk + "\nD pending ๒ บาท",
		statusAsk + "\nD THB 100", statusAsk + "\n<untrusted_erp_data>",
		"only USD\nA USD 2\nB USD 5",
		"show pending and done\n" + qa365Rows, "show only pending except C\n" + qa365Rows,
		"show only rows with total\n" + qa365Rows,
		"show only these rows\n" + qa365Rows, "show only a table\n" + qa365Rows,
		"แสดงเฉพาะ pending จากประวัติผู้ป่วยในระบบ\n" + qa365Rows,
		"show only pending rows\nTotal pending 3", "only THB\nA THB 2\nB THB 5",
	} {
		note, got := unbackedReply(statusAll, ask, ask, map[string]bool{"10": true}, hasThai(ask), false, false, false)
		if note == "" || hasThai(note) != hasThai(ask) || strings.Contains(note+got, "|") || eDigits.MatchString(note+got) {
			t.Errorf("unverified table for %q: %q %q", ask, got, note)
		}
	}
	for _, answer := range []string{statusAll + "\nTHB 10", "From payroll:\n" + statusAll, qa365Header + "|A|3 บาท|\n|รวม|3 บาท|", "|Name|Amount|\n|---|---|\n|A|30|"} {
		note, got := unbackedReply(answer, statusAsk, statusAsk, nil, true, false, false, false)
		if note == "" || strings.Contains(note+got, "|") || eDigits.MatchString(note+got) {
			t.Errorf("mixed claim survived: %q %q", got, note)
		}
	}
	for _, read := range []bool{false, true} {
		note, got := unbackedReply(statusAll, statusAsk, statusAsk+"\nD pending 9", map[string]bool{"10": true}, true, false, read, !read)
		if note == "" || strings.Contains(note+got, "|") || eDigits.MatchString(note+got) || strings.Contains(note, unbackedNoteTH) {
			t.Errorf("mixed image or tool evidence: %q %q", got, note)
		}
	}
}

func TestQA365StatusTableOtherSources(t *testing.T) {
	const invoice = "|Invoice|Client|Amount|\n|---|---|---|\n|INV-7|Acme|500 บาท|"
	const sales = "|Month|Sales|\n|---|---|\n|Jan|100|\n|Feb|200|\n|Total|300|"
	for _, tc := range []struct{ source, ask, answer string }{
		{"tool", "show only pending", invoice},
		{"tool", "list only invoices", invoice},
		{"rag", "only overdue", invoice},
		{"rag", "แสดงเฉพาะ รอดำเนินการ", invoice},
		{"attachment", "list only invoices", invoice},
		{"ordinary", "Make a table, use only these lines\nJan sales 100\nFeb sales 200", sales},
		{"ordinary", "only overdue", "Please specify the period."},
	} {
		t.Run(tc.source+"/"+tc.ask, func(t *testing.T) {
			env := testEnv()
			env.AIProvider = "llamacpp"
			var seen func() string
			if tc.source == "tool" {
				env.AIBaseURL = eToolThenText(t, "list_invoices", `{"status":"all"}`, tc.answer)
			} else {
				env.AIBaseURL, seen = d1RecordingStub(t, d1Delta("reasoning_content", "checking"), d1Delta("content", tc.answer))
			}
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir(), DataFactoryDir: t.TempDir()})
			client := ts.Client()
			owner := loginFixtureDaemon(t, ts, client)
			if tc.source == "tool" {
				rt.memERP.mu.Lock()
				rt.memERP.tables["invoices"] = []erpwire.Row{{"id": "i7", "org_id": fixtureOrgID, "doc_no": "INV-7", "client_name": "Acme", "status": "pending", "total_satang": int64(50000)}}
				rt.memERP.mu.Unlock()
			}
			if tc.source == "rag" {
				res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/workspace/notes", map[string]any{"title": tc.ask + " INV-7 Acme 500 บาท"}, owner)
				if body := readAllClose(t, res); res.StatusCode >= 300 {
					t.Fatalf("seed note: %s", body)
				}
			}
			id, _, _ := rewindConversation(t, rt, ts, client, owner)
			body := map[string]any{"conversation_id": id, "message": tc.ask, "model": "qwen3-9b-gguf", "scope": "erp",
				"use_tools": tc.source == "tool", "use_rag": tc.source == "rag", "use_memory": false}
			if tc.source == "attachment" {
				body["attachment_text"] = "Invoice INV-7 for Acme, 500 บาท"
			}
			events := d1Chat(t, client, ts.URL, owner, body)
			var tool, thinking bool
			for _, ev := range events {
				if ev["type"] == "tool_result" && ev["name"] == "list_invoices" && ev["ok"] == true {
					tool = true
				}
				if ev["type"] == "thinking" && ev["delta"] == "checking" {
					thinking = true
				}
			}
			if tool != (tc.source == "tool") || tc.source == "rag" && !strings.Contains(seen(), "INV-7 Acme 500") {
				t.Fatal("missing or unexpected evidence")
			}
			_, live, _ := storedConversation(rt, id)
			if got := eAnswer(events); got != tc.answer || len(live) != 2 || live[1] != tc.answer || !tool && !thinking {
				t.Errorf("ordinary answer or reasoning changed: thinking=%t stream=%q saved=%q", thinking, got, live)
			}
		})
	}
}

func TestQA365StatusTableFollowUp(t *testing.T) {
	const prior = "show only done rows\n" + qa365Rows
	const ask = "show only pending"
	answer := qa365Header + qa365Body
	env := testEnv()
	env.AIProvider = "llamacpp"
	env.AIBaseURL, _ = d1RecordingStub(t, d1Delta("content", answer))
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir(), DataFactoryDir: t.TempDir()})
	client := ts.Client()
	owner := loginFixtureDaemon(t, ts, client)
	for _, tc := range []struct {
		name, stored string
		intervening  bool
	}{
		{"verified", prior, false}, {"client-only", "", false},
		{"changed", prior + "\nX pending 1", false}, {"earlier", prior, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, ctx, actor := rewindConversation(t, rt, ts, client, owner)
			if tc.stored != "" {
				if _, _, err := rt.appendAIConversationTurn(ctx, actor, id, tc.stored, statusAll, "model", time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			history := []aiChatHistoryMessage{{Role: "user", Content: prior}, {Role: "assistant", Content: statusAll}}
			if tc.intervening {
				if _, _, err := rt.appendAIConversationTurn(ctx, actor, id, "Hello", "Hi", "model", time.Now()); err != nil {
					t.Fatal(err)
				}
				history = append(history, aiChatHistoryMessage{Role: "user", Content: "Hello"}, aiChatHistoryMessage{Role: "assistant", Content: "Hi"})
			}
			events := d1Chat(t, client, ts.URL, owner, map[string]any{"conversation_id": id, "message": ask, "history": history,
				"model": "qwen3-9b-gguf", "scope": "erp", "use_tools": false, "use_rag": false, "use_memory": false})
			got := eAnswer(events)
			_, live, _ := storedConversation(rt, id)
			if got == "" || len(live) < 2 || live[len(live)-1] != got {
				t.Fatalf("stream %q differs from history %q", got, live)
			}
			verified := tc.stored == prior && !tc.intervening
			if verified && got != answer || !verified && strings.Contains(got, "|") {
				t.Errorf("unexpected proof decision: %q", got)
			}
		})
	}
}

func TestQA365StatusTableStream(t *testing.T) {
	for _, fail := range []bool{false, true} {
		lines := []string{d1Delta("reasoning_content", statusAll), d1Delta("content", qa365Header+"|A"), d1Delta("content", "|0|\n"), d1Delta("content", qa365Body)}
		if fail {
			lines = append(lines, "{\"error\":{\"message\":\"test failure\"}}")
		}
		env := testEnv()
		env.AIProvider = "llamacpp"
		env.AIBaseURL, _ = d1RecordingStub(t, lines...)
		rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir(), DataFactoryDir: t.TempDir()})
		client := ts.Client()
		owner := loginFixtureDaemon(t, ts, client)
		for _, tc := range []struct{ name, ask, attachment, want string }{
			{"current", statusAsk, "", statusPending},
			{"English", "show only done rows\n" + qa365Rows, "", statusHeaderEN + "|A|3|\n|Total|3|"},
			{"English with Thai digits", "show only done rows\nTed done ๗\nSam pending ๘", "", statusHeaderEN + "|Ted|7|\n|Total|7|"},
			{"ambiguous", "show pending and done\n" + qa365Rows, "", ""},
			{"duplicate", statusAsk + "\nB done 1", "", ""},
			{"attachment", qa365Ask, qa365Rows, ""},
			{"short attachment", "only pending", qa365Rows, ""},
			{"mixed attachment", statusAsk, "D pending 8", ""},
			{"follow up", qa365Ask, "", ""},
		} {
			id, ctx, actor := rewindConversation(t, rt, ts, client, owner)
			if tc.name == "follow up" {
				if _, _, err := rt.appendAIConversationTurn(ctx, actor, id, statusAsk, statusAll, "model", time.Now()); err != nil {
					t.Fatal(err)
				}
			}
			events := d1Chat(t, client, ts.URL, owner, map[string]any{"conversation_id": id, "message": tc.ask, "attachment_text": tc.attachment, "model": "qwen3-9b-gguf", "scope": "erp", "use_tools": false, "use_rag": false, "use_memory": false})
			got := eAnswer(events)
			_, live, _ := storedConversation(rt, id)
			if len(events) == 0 {
				t.Fatal("no stream events")
			}
			for _, ev := range events {
				if delta, _ := ev["delta"].(string); ev["type"] != "token" && strings.Contains(delta, "|") {
					t.Errorf("%s: unchecked table in %v", tc.name, ev["type"])
				}
			}
			if fail {
				if got != "" || len(live) == 0 || live[len(live)-1] != tc.ask || events[len(events)-1]["type"] != "error" {
					t.Errorf("%s: failed stream leaked or saved an answer: %q %q", tc.name, got, live)
				}
				continue
			}
			if got == "" || len(live) < 2 || live[len(live)-1] != got || events[len(events)-1]["saved"] != true {
				t.Errorf("%s: stream and history differ: %q %q", tc.name, got, live)
			}
			if !strings.HasPrefix(got, tc.want) || strings.Contains(strings.TrimPrefix(got, tc.want), "|") || eDigits.MatchString(strings.TrimPrefix(got, tc.want)) {
				t.Errorf("%s: stale table in stream: %q", tc.name, got)
			}
		}
	}
}
