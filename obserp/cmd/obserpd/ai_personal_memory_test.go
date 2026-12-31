package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

func TestMemoryToolTurnScope(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	save := `{"content":"Use violet notebooks"}`
	for _, test := range []struct {
		name, prompt, tool, args, reason string
		enabled, readFirst               bool
	}{
		// Codex AU1 R4: words that only contain the fact are not a request to keep it (was allowed before R4).
		{"words without a request", "For reports: Use violet notebooks", "save_memory", save, "explicit_remember_required", true, false},
		{"different words", "Use amber notebooks", "save_memory", save, "explicit_remember_required", true, false},
		{"request names a longer fact", "Remember that: Use violet notebooks for reports", "save_memory", save, "explicit_remember_required", true, false},
		{"different request", "Remember that: Use amber notebooks", "save_memory", save, "explicit_remember_required", true, false},
		{"remember request", "Remember that: Use violet notebooks", "save_memory", save, "", true, false},
		{"Thai remember request", "จำไว้ว่า Use violet notebooks นะครับ", "save_memory", save, "", true, false},
		{"Thai near miss", "ช่วยจำแนกว่า Use violet notebooks", "save_memory", save, "explicit_remember_required", true, false},
		// Codex AU1 R5: ว่า+การ is one word to the splitter, yet the request is clear.
		{"Thai phrase glued to its fact", "จำไว้ว่าการประชุมเริ่มเก้าโมง", "save_memory", `{"content":"การประชุมเริ่มเก้าโมง"}`, "", true, false},
		{"Thai phrase and a space", "จำไว้ว่า ชอบสีฟ้า", "save_memory", `{"content":"ชอบสีฟ้า"}`, "", true, false},
		// The recalled text taints the turn (r2), so CaMeL refuses the write before the lock does.
		{"after recall", "Use violet notebooks", "save_memory", save, "camel_blocked_under_untrusted_taint", true, true},
		{"memory off", "Use violet notebooks", "save_memory", save, "memory_disabled", false, false},
		{"no forget request", "Which notebook do I use?", "forget_memory", `{"phrase":"violet notebooks"}`, "explicit_forget_required", true, false},
		{"different forget target", "Forget about amber notebooks", "forget_memory", `{"phrase":"violet notebooks"}`, "explicit_forget_required", true, false},
		{"health detail", "Remember that: Synthetic record mentions a diagnosis", "save_memory", `{"content":"Synthetic record mentions a diagnosis"}`, "memory_sensitive_content", true, false},
		{"Thai health detail", "จำไว้ว่าข้อมูลสมมติระบุโรคเบาหวาน", "save_memory", `{"content":"ข้อมูลสมมติระบุโรคเบาหวาน"}`, "memory_sensitive_content", true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			turn := chatMemoryTurn{enabled: test.enabled, prompt: test.prompt}
			var tracker agent.TaintTracker
			if test.readFirst {
				rt.executeAgentTool(t.Context(), nil, actor, &tracker, &turn, time.Now(), "recall_memory", "{}")
			}
			_, reason, _, ok := rt.executeAgentTool(t.Context(), nil, actor, &tracker, &turn, time.Now(), test.tool, test.args)
			if ok != (test.reason == "") || !ok && reason != test.reason {
				t.Fatalf("ok=%v reason=%q, expected %q", ok, reason, test.reason)
			}
		})
	}
	var tracker agent.TaintTracker
	turn := chatMemoryTurn{enabled: true, prompt: "Remember that: Use violet notebooks"}
	for i := 0; i < 4; i++ {
		_, reason, _, ok := rt.executeAgentTool(t.Context(), nil, actor, &tracker, &turn, time.Now(), "save_memory", save)
		if ok != (i < 3) || i == 3 && reason != "memory_turn_limit" {
			t.Fatalf("write %d: %v, %q", i+1, ok, reason)
		}
	}
}

func TestExplicitMemoryIntent(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ message, action, target string }{
		{"จำไว้ว่าชอบรายงานสั้น", "remember", "ชอบรายงานสั้น"},
		{"ช่วยจำวันประชุม", "remember", "วันประชุม"},
		{"จำเป็นต้องทำอะไรบ้าง", "", ""},
		{"จำได้ไหมว่าใช้รายงานอะไร", "", ""},
		{"Forget about: violet notebooks", "forget", "violet notebooks"},
		{`ลืมเรื่อง "AU1 check: ชอบสรุปสั้น" ได้เลย`, "forget", "AU1 check: ชอบสรุปสั้น"},
		{`ช่วยจำไว้ว่า "ชอบรายงานสั้น"`, "remember", "ชอบรายงานสั้น"},
		{"ลืมเรื่องรายงานสั้นได้เลยครับ", "forget", "รายงานสั้น"},
		{"จำไว้ว่าชอบสรุปเป็นข้อ ๆ นะคะ", "remember", "ชอบสรุปเป็นข้อ ๆ"},
		// AU1c: คะ and นะ also end words; glued to one they stay (โยคะ, ชนะ).
		{"จำไว้ว่าชอบโยคะ", "remember", "ชอบโยคะ"},
		{"จำไว้ว่าชอบโยคะนะ", "remember", "ชอบโยคะ"},
		{"ลืมเรื่องชอบโยคะครับ", "forget", "ชอบโยคะ"},
		{"ลืมเรื่องทีมชนะคะ", "forget", "ทีมชนะ"},
		// Codex AU1 R4: เวียดนาม ends in นาม but is not the naming word นาม, so ครับ is a tail.
		{"ลืมเรื่องชอบอาหารเวียดนามครับ", "forget", "ชอบอาหารเวียดนาม"},
		{"จำไว้ว่าชอบอาหารเวียดนามนะคะ", "remember", "ชอบอาหารเวียดนาม"},
		{"ลืม HN-1234567", "forget", "HN-1234567"},
		// A verb inside a longer word is not the verb (จำแนก, ลืมตา, จำหน่าย).
		{"ช่วยจำแนกประเภทลูกค้า", "", ""},
		{"ลืมตาดูโลก", "", ""},
		{"เลิกจำหน่ายสินค้า", "", ""},
		{"ไม่ต้องจำหน่ายให้ลูกค้ารายนี้", "", ""},
		{"ช่วยจำหน่ายสินค้า", "", ""},
		{"จำหน่ายสินค้าได้เลย", "", ""},
	} {
		if action, target := detectExplicitMemoryIntent(tc.message); action != tc.action || target != tc.target {
			t.Errorf("intent for %q = %q, %q", tc.message, action, target)
		}
	}
}

// AU1 R2 class: the fact was cut from a Thai polite tail by character rules, so a compound tail (รายงานสั้นนะครับ)
// kept นะ while a word ending in a particle's letters (โยคะ, ชนะ) had to stay. Every verb × fact × tail × quoting
// gives the fact back on both the remember and the forget path. A new tail or fact is one more row.
func TestMemoryIntentTailForms(t *testing.T) {
	t.Parallel()
	verbs := []struct{ prefix, action string }{
		{"จำไว้ว่า", "remember"}, {"ช่วยจำไว้ว่า", "remember"}, {"จำว่า", "remember"}, {"จำ: ", "remember"},
		{"ลืมเรื่อง", "forget"}, {"ช่วยลืมเรื่อง", "forget"}, {"ลืม", "forget"}, {"ไม่ต้องจำเรื่อง", "forget"},
		{"เลิกจำ", "forget"}, {"ลบความจำเรื่อง", "forget"},
	}
	// Facts whose last word ends in a particle's letters (โยคะ, ชนะ), carry ำ, ๆ, digits or English, or end in a name.
	facts := []string{"รายงานสั้น", "ชอบโยคะ", "ทีมชนะ", "กาแฟดำ", "ลูกค้าคนสำคัญ", "ส่งรายงานทุกวันศุกร์",
		"สรุปเป็นข้อ ๆ", "AU1 check: ชอบสรุปสั้น", "violet notebooks", "ประชุมทุกวันจันทร์ 9 โมง",
		// AU1 R3: a name after ชื่อ is part of the fact even when it reads like a particle.
		"ลูกค้าชื่อหน่อย", "ลูกค้าชื่อนะ", "เพื่อนชื่อเล่นว่าจ้ะ",
		// AU1 R4: a word that ends in a naming word's letters (เวียดนาม, สนาม) is not a naming word.
		"ชอบอาหารเวียดนาม", "นัดเจอที่สนาม", "ลูกค้านามสกุลดี"}
	tails := []string{"", "ครับ", "ค่ะ", "คะ", "นะ", "จ้ะ", "หน่อย", "ได้เลย", "นะครับ", "นะคะ", "นะจ้ะ", "หน่อยนะ",
		"หน่อยครับ", "หน่อยนะคะ", "ได้เลยครับ", "ได้เลยนะคะ", " นะครับ", " ครับ", " ได้เลยค่ะ"}
	for _, v := range verbs {
		for _, fact := range facts {
			for _, tail := range tails {
				for _, body := range []string{fact, `"` + fact + `"`, "“" + fact + "” "} {
					msg, read := v.prefix+body+tail, detectExplicitMemoryIntent
					if v.prefix == "เลิกจำ" && body == "รายงานสั้น" {
						read = unsureMemoryCommand // AU1 R7: เลิกจำ|ราย also reads เลิกจำราย|งาน, so chat confirms this fact first
					}
					if action, target := read(msg); action != v.action || target != fact {
						t.Errorf("%q = %q, %q; want %q, %q", msg, action, target, v.action, fact)
					}
				}
			}
		}
	}
	// Never a request (AU1 R7: at most a confirmation): questions, and verbs read into a longer word.
	for _, msg := range []string{"จำเป็นต้องทำอะไรบ้าง", "จำได้ไหมว่าใช้รายงานอะไร", "ช่วยจำแนกประเภทลูกค้า", "ลืมตาดูโลก",
		"เลิกจำหน่ายสินค้า", "ไม่ต้องจำหน่ายให้ลูกค้ารายนี้", "ช่วยจำหน่ายสินค้าหน่อยครับ", "ลบความจำเป็นออก"} {
		if action, target := detectExplicitMemoryIntent(msg); action != "" {
			t.Errorf("%q = %q, %q; want no memory intent", msg, action, target)
		}
	}
}

// AU1 R5 class C: a command phrase was found by segmenting the whole message, so a fact whose first syllable runs on
// from the phrase's last word (ว่า+การ = ว่าการ, ว่า+ที่ = ว่าที่) was no request, though จำไว้ว่า ชอบสีฟ้า was. The
// phrase is read on the raw start of the message; the splitter reads only the fact's words. Every phrase × fact ×
// separator × tail runs through the reader chat uses and the save and forget tool gate, and the reviewer's
// sentences run through chat. A new phrase, fact or near miss is one row.
func TestMemoryCommandPhraseOnRawText(t *testing.T) {
	t.Parallel()
	env := testEnv()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			writeOpenAIModels(w, "qwen3.5:4b-q4_K_M")
			return
		}
		writeOpenAIReply(w, readOpenAIChat(r).Stream, "model turn")
	}))
	defer model.Close()
	env.AIProvider, env.AIBaseURL = "llamacpp", model.URL
	rt, server := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	client := &http.Client{Timeout: 10 * time.Second}
	cookie := loginFixtureDaemon(t, server, client)
	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())

	phrases := []struct{ prefix, action string }{
		{"จำไว้ว่า", "remember"}, {"ช่วยจำไว้ว่า", "remember"}, {"จำว่า", "remember"}, {"ช่วยจำว่า", "remember"},
		{"จำไว้", "remember"}, {"ช่วยจำไว้", "remember"}, {"ช่วยจำ", "remember"}, {"จำ", "remember"},
		{"กรุณาจำไว้ว่า", "remember"}, {"รบกวนช่วยจำว่า", "remember"},
		{"ลืม", "forget"}, {"ลืมเรื่อง", "forget"}, {"ช่วยลืม", "forget"}, {"ช่วยลืมเรื่อง", "forget"},
		{"ไม่ต้องจำ", "forget"}, {"ไม่ต้องจำเรื่อง", "forget"}, {"เลิกจำ", "forget"}, {"เลิกจำเรื่อง", "forget"},
		{"ลบความจำ", "forget"}, {"ลบความจำเรื่อง", "forget"}, {"รบกวนลืมเรื่อง", "forget"},
	}
	// Facts whose first syllable the splitter joins to ว่า (ว่าการ, ว่าที่, ว่าความ, ว่ากล่าว, ว่าง) and plain ones.
	facts := []string{"การประชุมเริ่มเก้าโมง", "ชอบสีฟ้า", "ที่ประชุมอยู่ชั้นสาม", "ความลับห้ามบอกลูกค้า",
		"กล่าวขอบคุณลูกค้าทุกครั้ง", "งานเริ่มเก้าโมง", "การบ้านส่งวันศุกร์"}
	gate := func(msg, action, fact string) string {
		t.Helper()
		tool, args := "save_memory", map[string]string{"content": fact}
		if action == "forget" {
			tool, args = "forget_memory", map[string]string{"phrase": fact}
		}
		raw, _ := json.Marshal(args)
		var tracker agent.TaintTracker
		_, reason, _, _ := rt.executeAgentTool(t.Context(), nil, actor, &tracker, &chatMemoryTurn{enabled: true, prompt: msg}, time.Now(), tool, string(raw))
		return reason
	}
	for _, p := range phrases {
		for _, sep := range []string{"", " ", ": "} {
			if p.prefix == "จำ" && sep == "" {
				continue // bare จำ takes a space or colon: glued it starts จำเป็น, จำนวน
			}
			for _, fact := range facts {
				for _, tail := range []string{"", "ครับ", "นะคะ", " ได้เลยค่ะ"} {
					msg := p.prefix + sep + fact + tail
					if action, target := detectExplicitMemoryIntent(msg); action != p.action || target != fact {
						t.Errorf("%q = %q, %q; want %q, %q", msg, action, target, p.action, fact)
					}
					if reason := gate(msg, p.action, fact); reason == "explicit_"+p.action+"_required" {
						t.Errorf("tool gate refused %q for %q: %s", fact, msg, reason)
					}
				}
			}
		}
	}
	// Every reading below runs through the reader chat uses, the save and forget tool gate, and chat itself. An
	// empty action is no request: nothing may be saved or forgotten. A new form or near miss is one row.
	chat := func(msg string) (action, content, reply string) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, server.URL, "/api/v2/ai/chat", map[string]any{"message": msg, "use_tools": false}, cookie)
		for _, line := range strings.Split(string(readAllClose(t, res)), "\n") {
			var ev map[string]any
			if json.Unmarshal([]byte(line), &ev) != nil {
				continue
			}
			switch ev["type"] {
			case "memory_event":
				mem, _ := ev["memory"].(map[string]any)
				action, content = toString(ev["action"]), toString(mem["content"])
			case "token":
				reply += toString(ev["delta"])
			}
		}
		return action, content, reply
	}
	for _, tc := range []struct{ msg, action, target string }{
		// AU1 R5: a run-on word with เรื่อง keeps it (เรื่องราว), and a space after a verb ends it (ลืม ตาราง).
		{"ลืมเรื่องราวเก่าได้เลย", "forget", "เรื่องราวเก่า"},
		{"ไม่ต้องจำเรื่องราวนี้นะ", "forget", "เรื่องราวนี้"},
		{"ลืม ตารางเวรเก่า", "forget", "ตารางเวรเก่า"},
		{"ช่วยจำ ได้เงินทุกวันศุกร์", "remember", "ได้เงินทุกวันศุกร์"},
		// The reviewer's AU1 R5 sentences.
		{"จำไว้ว่าการประชุมเริ่มเก้าโมง", "remember", "การประชุมเริ่มเก้าโมง"},
		{"จำไว้ว่า ชอบสีฟ้า", "remember", "ชอบสีฟ้า"},
		{"จำไว้ว่าที่ประชุมอยู่ชั้นสามนะครับ", "remember", "ที่ประชุมอยู่ชั้นสาม"},
		{"ลืมเรื่องการประชุมเริ่มเก้าโมงครับ", "forget", "การประชุมเริ่มเก้าโมง"},
		// AU1 R6 class T: a glued fact is a request when no dictionary word runs across the verb's end (จำ|นัด).
		{"ช่วยจำนัดหมอวันศุกร์", "remember", "นัดหมอวันศุกร์"},
		{"ช่วยจำนามสกุลลูกค้าคนใหม่", "remember", "นามสกุลลูกค้าคนใหม่"},
		// AU1 R6 class E: an English phrase ends on a whole word, so the fact starts on one.
		{"Remember that Thatcher was prime minister", "remember", "Thatcher was prime minister"},
		{"Please remember this: violet notebooks", "remember", "violet notebooks"},
		{"Remember: the meeting starts at nine", "remember", "the meeting starts at nine"},
		{"Keep in mind that this branch opens at ten", "remember", "this branch opens at ten"},
		{"Forget about the thistle tea order", "forget", "the thistle tea order"},
		{"Forget Thatcher", "forget", "Thatcher"},
		// Reviewer sentences from AU1 R1-R6 whose reading is certain.
		{"จำไว้ว่ารายงานสั้นนะครับ", "remember", "รายงานสั้น"}, {"จำไว้ว่าลูกค้าชื่อหน่อย", "remember", "ลูกค้าชื่อหน่อย"},
		{"ลืมกาแฟดำหน่อย", "forget", "กาแฟดำ"}, {"ลืมเรื่องงาน", "forget", "งาน"},
		{"ลืมเรื่องชอบอาหารเวียดนามครับ", "forget", "ชอบอาหารเวียดนาม"}, {"ลืมเรื่องชอบโยคะครับ", "forget", "ชอบโยคะ"},
		{"ลืมเรื่องรายงานสั้นนะครับ", "forget", "รายงานสั้น"}, {"ลืมเรื่องลูกค้าชื่อหน่อย", "forget", "ลูกค้าชื่อหน่อย"},
		// No request: bare จำ glued, a fact the dictionary cannot start (จำ|แนก leaves แ), and questions (AU1 R5).
		{"จำเป็นต้องทำอะไรบ้าง", "", ""}, {"จำได้ไหมว่าใช้รายงานอะไร", "", ""}, {"ช่วยจำแนกประเภทลูกค้า", "", ""},
		{"จำหน่ายสินค้าได้เลย", "", ""}, {"ช่วยจำแนกว่าการประชุมเริ่มเก้าโมง", "", ""},
		{"จำนวนสินค้าเท่าไร", "", ""}, {"ช่วยจำได้ไหมว่าประชุมกี่โมง", "", ""}, {"กรุณาจำแนกประเภทลูกค้า", "", ""},
		{"รบกวนจำหน่ายสินค้าให้ลูกค้ารายนี้", "", ""},
		// AU1 R6 class E: that, this or that's running on into the next letters.
		{"Remember Thatcher?", "", ""}, {"Please remember Thatcher?", "", ""}, {"Remember Thatcher was PM", "", ""},
		{"Remember thistle tea?", "", ""}, {"Remember that's fine", "", ""}, {"Forget that's what I said", "", ""},
	} {
		if action, target := detectExplicitMemoryIntent(tc.msg); action != tc.action || target != tc.target {
			t.Errorf("%q = %q, %q; want %q, %q", tc.msg, action, target, tc.action, tc.target)
		}
		if tc.action == "" {
			// Whatever fact the model names, down to any tail of the message (นำทอง), the gate refuses it.
			for i := range tc.msg {
				for _, a := range []string{"remember", "forget"} {
					if reason := gate(tc.msg, a, strings.TrimSpace(tc.msg[i:])); reason != "explicit_"+a+"_required" {
						t.Errorf("tool gate %s %q for %q: %q, want explicit_%s_required", a, tc.msg[i:], tc.msg, reason, a)
					}
				}
			}
			if action, content, _ := chat(tc.msg); action != "" {
				t.Errorf("chat %q: memory %q %q, want none", tc.msg, action, content)
			}
			continue
		}
		if reason := gate(tc.msg, tc.action, tc.target); reason == "explicit_"+tc.action+"_required" {
			t.Errorf("tool gate refused %q for %q: %s", tc.target, tc.msg, reason)
		}
		want := "remembered"
		if tc.action == "forget" {
			if action, _, _ := chat("จำไว้ว่า " + tc.target); action != "remembered" {
				t.Errorf("chat could not save %q to forget it: %q", tc.target, action)
			}
			want = "forgotten"
		}
		if action, content, _ := chat(tc.msg); action != want || content != tc.target {
			t.Errorf("chat %q: memory %q %q, want %q %q", tc.msg, action, content, want, tc.target)
		}
	}
	// AU1 R7 class T7: a fact glued to จำ or ลืม where a dictionary word also runs across the verb's end (จำลอง|ใน
	// or จำ|ลองใน, จำราย|ชื่อ or จำ|รายชื่อ, ลืมตา|ราง or ลืม|ตาราง). Either reading is a guess, so chat saves and
	// forgets nothing and asks with the fact the command would take; the spaced command it offers then works.
	for _, tc := range []struct{ msg, action, fact string }{
		// Codex AU1 R7.
		{"ช่วยจำลองในระบบทดสอบ", "remember", "ลองในระบบทดสอบ"},
		{"ลบความจำรายชื่อทีมเก่า", "forget", "รายชื่อทีมเก่า"},
		// AU1 R6 requests the word-count tie-break read one way.
		{"ลืมตารางเวรเก่า", "forget", "ตารางเวรเก่า"}, {"ช่วยลืมตารางเวรเก่าครับ", "forget", "ตารางเวรเก่า"},
		{"ลืมตัวเลขยอดขายเก่า", "forget", "ตัวเลขยอดขายเก่า"}, {"ช่วยจำรายงานสั้นนะครับ", "remember", "รายงานสั้น"},
		{"ช่วยจำนำเสนอวันจันทร์", "remember", "นำเสนอวันจันทร์"},
		// AU1 R5 and R6 phrases the tie-break read as one longer word (จำหน่าย, จำกัด, จำนำ, ลืมตา, จำเป็น).
		{"ลืมตาดูโลก", "forget", "ตาดูโลก"}, {"เลิกจำหน่ายสินค้า", "forget", "หน่ายสินค้า"},
		{"ไม่ต้องจำหน่ายให้ลูกค้ารายนี้", "forget", "หน่ายให้ลูกค้ารายนี้"}, {"ช่วยจำหน่ายสินค้าหน่อยครับ", "remember", "หน่ายสินค้า"},
		{"ลบความจำเป็นออก", "forget", "เป็นออก"}, {"ช่วยจำกัดสิทธิ์ผู้ใช้", "remember", "กัดสิทธิ์ผู้ใช้"},
		{"ลืมตัวไปหน่อย", "forget", "ตัวไป"}, {"เลิกจำกัดจำนวน", "forget", "กัดจำนวน"}, {"ไม่ต้องจำกัดเวลา", "forget", "กัดเวลา"},
		{"ช่วยจำลองสถานการณ์", "remember", "ลองสถานการณ์"}, {"ไม่ต้องจำเลย", "forget", "เลย"},
		{"ช่วยจำนำทอง", "remember", "นำทอง"}, {"ไม่ต้องจำนำทอง", "forget", "นำทอง"}, {"เลิกจำนำทองแล้ว", "forget", "นำทองแล้ว"},
		{"ช่วยจำนองบ้านให้หน่อย", "remember", "นองบ้านให้"}, {"ช่วยจำเลยคดีนี้ด้วย", "remember", "เลยคดีนี้ด้วย"},
		{"ไม่ต้องจำยอมนะ", "forget", "ยอม"},
	} {
		if action, target := detectExplicitMemoryIntent(tc.msg); action != "" {
			t.Errorf("%q = %q, %q; want a confirmation, not a request", tc.msg, action, target)
		}
		if action, fact := unsureMemoryCommand(tc.msg); action != tc.action || fact != tc.fact {
			t.Errorf("unsure %q = %q, %q; want %q, %q", tc.msg, action, fact, tc.action, tc.fact)
		}
		for i := range tc.msg {
			for _, a := range []string{"remember", "forget"} {
				if reason := gate(tc.msg, a, strings.TrimSpace(tc.msg[i:])); reason != "explicit_"+a+"_required" {
					t.Errorf("tool gate %s %q for %q: %q, want explicit_%s_required", a, tc.msg[i:], tc.msg, reason, a)
				}
			}
		}
		verb, done := "จำ", "remembered"
		if tc.action == "forget" {
			if action, _, _ := chat("จำไว้ว่า " + tc.fact); action != "remembered" {
				t.Errorf("chat could not save %q: %q", tc.fact, action)
			}
			verb, done = "ลืม", "forgotten"
		}
		if action, content, reply := chat(tc.msg); action != "" || reply != memoryConfirmReply(tc.action, tc.fact) {
			t.Errorf("chat %q: memory %q %q, reply %q; want no memory and %q", tc.msg, action, content, reply, memoryConfirmReply(tc.action, tc.fact))
		}
		// A forget confirmation kept the memory: the offered command still finds it.
		if action, content, _ := chat(verb + " " + tc.fact); action != done || content != tc.fact {
			t.Errorf("chat %q after confirming %q: memory %q %q, want %s %q", verb+" "+tc.fact, tc.msg, action, content, done, tc.fact)
		}
	}
}

// Run the HTTP handlers and persistence normally. Only local model inference is stubbed.
func TestPersonalMemoryAcrossSessions(t *testing.T) {
	t.Parallel()
	env := testEnv()
	const ownerPref = "Teal notebooks for Tuesday reviews"
	const revised = "Violet notebooks for Thursday reviews"
	const peerPref = "Amber notebooks for Friday reviews"
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			writeOpenAIModels(w, "qwen3.5:4b-q4_K_M")
		case "/v1/chat/completions":
			req := readOpenAIChat(r)
			if len(req.Messages) == 0 {
				http.Error(w, "missing messages", http.StatusBadRequest)
				return
			}
			_, context, _ := strings.Cut(req.text(0), "<recalled_long_term_memory>")
			context, _, _ = strings.Cut(context, "</recalled_long_term_memory>")
			var supplied []string
			for _, fact := range []string{ownerPref, peerPref, revised} {
				if strings.Contains(context, fact) {
					supplied = append(supplied, fact)
				}
			}
			writeOpenAIReply(w, req.Stream, "Model received: "+strings.Join(supplied, ", "))
		default:
			http.NotFound(w, r)
		}
	}))
	defer model.Close()
	env.AIProvider = "llamacpp"
	env.AIBaseURL = model.URL
	cfg := daemonConfig{Env: env, DataDir: t.TempDir()}
	client := &http.Client{Timeout: 10 * time.Second}
	const path = "/api/v2/ai/memories"
	t.Run("signed-in accounts", func(t *testing.T) {
		rt, server := startBoundTestDaemon(t, cfg)
		owner := loginFixtureDaemon(t, server, client)
		addFrontierTestUser(t, rt, fixtureOrgID, fixtureOrgName, "peer@example.invalid", "Synthetic-Peer-34", erpwire.Member)
		peer := loginUserForFrontier(t, client, server.URL, "peer@example.invalid", "Synthetic-Peer-34")

		call := func(who *http.Cookie, method, path string, data any, want int) string {
			t.Helper()
			res := doSameOriginReq(t, client, method, server.URL, path, data, who)
			body := string(readAllClose(t, res))
			if res.StatusCode != want {
				t.Fatalf("%s %s returned %d, want %d: %s", method, path, res.StatusCode, want, body)
			}
			return body
		}
		chat := func(who *http.Cookie, prompt string) string {
			t.Helper()
			// Start a separate conversation with no client history on each call.
			var c struct{ Item struct{ ID string } }
			if err := json.Unmarshal([]byte(call(who, "POST", "/api/v2/ai/conversations", map[string]string{"title": "QA notebooks"}, 201)), &c); err != nil || c.Item.ID == "" {
				t.Fatalf("new chat: %v", err)
			}
			return call(who, "POST", "/api/v2/ai/chat", map[string]any{"message": prompt, "conversation_id": c.Item.ID, "use_tools": false}, 200)
		}
		for _, entry := range []struct {
			who  *http.Cookie
			pref string
		}{{owner, ownerPref}, {peer, peerPref}} {
			if reply := chat(entry.who, "Remember that "+entry.pref); !strings.Contains(reply, `"action":"remembered"`) {
				t.Fatal(reply)
			}
		}
		// Check both inline recall and indexed RAG in fresh authenticated sessions.
		verify := func(who *http.Cookie, want, absent string) {
			t.Helper()
			answer := chat(who, "Which notebooks do I use?")
			if !strings.Contains(answer, "Model received: "+want) {
				t.Fatalf("new conversation did not supply the expected memory to the model: %s", answer)
			}
			for _, result := range []string{answer, call(who, "GET", path, nil, 200), call(who, "GET", "/api/v2/ai/rag/search?q=notebooks", nil, 200)} {
				if !strings.Contains(result, want) || strings.Contains(result, absent) {
					t.Fatalf("want %q, exclude %q: %s", want, absent, result)
				}
			}
		}
		owner = loginFixtureDaemon(t, server, client)
		peer = loginUserForFrontier(t, client, server.URL, "peer@example.invalid", "Synthetic-Peer-34")
		verify(owner, ownerPref, peerPref)
		addFrontierTestUser(t, rt, "88ed43af-0000-4000-9000-000000000003", "Second QA workspace", "other@example.invalid", "Synthetic-Other-34", erpwire.Owner)
		other := loginUserForFrontier(t, client, server.URL, "other@example.invalid", "Synthetic-Other-34")
		if reply := chat(other, "Which notebooks do I use?"); strings.Contains(reply, ownerPref) || strings.Contains(reply, peerPref) {
			t.Fatal("another workspace received a notebook preference")
		}
		// Turning memory off excludes personal facts from RAG as well as direct recall.
		off := call(owner, "POST", "/api/v2/ai/chat", map[string]any{"message": "Which notebooks do I use?", "use_memory": false}, 200)
		if strings.Contains(off, ownerPref) {
			t.Fatal("memory disabled but the chat still returned a saved preference")
		}
		attached := call(owner, "POST", "/api/v2/ai/chat", map[string]any{"message": "Remember that the pink notebook is mine", "ocr_context_id": "unused-fixture-scan"}, 200)
		if strings.Contains(attached, `"action":"remembered"`) || strings.Contains(call(owner, "GET", path, nil, 200), "pink notebook") {
			t.Fatal("an OCR turn wrote a personal memory")
		}
		verify(peer, peerPref, ownerPref)
		var list struct{ Items []aiMemoryItem }
		if err := json.Unmarshal([]byte(call(owner, "GET", path+"?q=Teal", nil, 200)), &list); err != nil || len(list.Items) != 1 {
			t.Fatalf("get preference: %+v, %v", list, err)
		}
		item := list.Items[0]
		patch := map[string]any{"id": item.ID, "content": revised, "revision": item.Revision, "kind": "preference"}
		call(peer, "PATCH", path, patch, 404)
		call(peer, "DELETE", path+"?id="+item.ID, nil, 404)
		call(other, "PATCH", path, patch, 404)
		call(other, "DELETE", path+"?id="+item.ID, nil, 404)
		call(owner, "PATCH", path, patch, 200)
		verify(owner, revised, ownerPref)
		verify(peer, peerPref, revised)
		if raw := chat(owner, "Forget about missing notebooks"); strings.Contains(raw, `"action":"forgotten"`) {
			t.Fatal("Unmatched forget removed a memory")
		}
		if raw := chat(owner, "Forget about "+revised); !strings.Contains(raw, `"action":"forgotten"`) {
			t.Fatal("Explicit forget did not remove the selected memory")
		}
		// AU1c: forgetting ชอบโยคะ read คะ as a particle and deleted an exact ชอบโย the user never named.
		call(owner, "POST", path, map[string]string{"content": "ชอบโย", "kind": "preference"}, 201)
		if raw := chat(owner, "ลืมเรื่องชอบโยคะครับ"); strings.Contains(raw, `"action":"forgotten"`) {
			t.Fatalf("forgetting ชอบโยคะ removed another memory: %s", raw)
		}
		call(owner, "POST", path, map[string]string{"content": "ชอบโยคะ", "kind": "preference"}, 201)
		if raw := chat(owner, "ลืมเรื่องชอบโยคะครับ"); !strings.Contains(raw, `"content":"ชอบโยคะ"`) {
			t.Fatalf("forgetting ชอบโยคะ did not remove it: %s", raw)
		}
		if kept := call(owner, "GET", path, nil, 200); !strings.Contains(kept, `"ชอบโย"`) || strings.Contains(kept, `"ชอบโยคะ"`) {
			t.Fatalf("after forgetting ชอบโยคะ: %s", kept)
		}
		// AU1 R2: a compound tail (นะครับ, หน่อยนะคะ) left นะ on the target, so the saved fact was not found.
		for _, tc := range []struct{ saved, ask string }{
			{"รายงานสั้น", "ลืมเรื่องรายงานสั้นนะครับ"},
			{"กาแฟดำ", "ช่วยลืมกาแฟดำหน่อยนะคะ"},
			{"ทีมชนะ", "ลืมเรื่องทีมชนะนะ"},
		} {
			call(owner, "POST", path, map[string]string{"content": tc.saved, "kind": "preference"}, 201)
			_ = chat(owner, tc.ask)
			if kept := call(owner, "GET", path, nil, 200); strings.Contains(kept, `"content":"`+tc.saved+`"`) {
				t.Fatalf("%q did not forget %q: %s", tc.ask, tc.saved, kept)
			}
		}
		call(owner, "POST", path, map[string]string{"content": "Notebook deletion marker", "kind": "fact"}, 201)
		var marker struct{ Items []aiMemoryItem }
		if err := json.Unmarshal([]byte(call(owner, "GET", path+"?q=deletion", nil, 200)), &marker); err != nil || len(marker.Items) != 1 {
			t.Fatalf("get deletion marker: %v", err)
		}
		call(owner, "DELETE", path+"?id="+marker.Items[0].ID, nil, 200)

		call(owner, "POST", path, map[string]string{"content": "Retained notebook marker", "kind": "preference"}, 201)
	})
	_, server := startBoundTestDaemon(t, cfg)
	owner := loginFixtureDaemon(t, server, client)
	for _, endpoint := range []string{path, "/api/v2/ai/rag/search?q=notebook"} {
		response := doSameOriginReq(t, client, "GET", server.URL, endpoint, nil, owner)
		result := string(readAllClose(t, response))
		if response.StatusCode != 200 || !strings.Contains(result, "Retained notebook marker") {
			t.Fatalf("missing retained preference after restart at %s: %s", endpoint, result)
		}
		for _, gone := range []string{revised, ownerPref, peerPref, "Notebook deletion marker"} {
			if strings.Contains(result, gone) {
				t.Fatalf("unexpected %q after restart at %s: %s", gone, endpoint, result)
			}
		}
	}
}

// AU1 R3 class: forget deleted on a guess. A partial match counted as the memory to delete when it was the only one,
// and the name หน่อย was read as a polite tail, so "ลืมเรื่องลูกค้าชื่อหน่อย" deleted ลูกค้าชื่อแดง. Each row runs
// through both places that delete: the explicit chat request and the forget_memory tool. A memory goes only when
// exactly one saved memory equals a reading of the user's words; otherwise nothing goes and the answer lists the
// close ones. A new form is one row.
func TestForgetDeletesOnlyAnExactMatch(t *testing.T) {
	t.Parallel()
	env := testEnv()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			writeOpenAIModels(w, "qwen3.5:4b-q4_K_M")
			return
		}
		writeOpenAIReply(w, readOpenAIChat(r).Stream, "model turn")
	}))
	defer model.Close()
	env.AIProvider, env.AIBaseURL = "llamacpp", model.URL
	rt, server := startBoundTestDaemon(t, daemonConfig{Env: env, DataDir: t.TempDir()})
	client := &http.Client{Timeout: 10 * time.Second}
	cookie := loginFixtureDaemon(t, server, client)
	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())

	rows := []struct {
		saved      []string
		ask        string
		forgotten  string   // the one memory that goes; "" = none may go
		candidates []string // the close memories a no-delete answer lists
	}{
		// Codex AU1 R3: the name หน่อย is not a tail, and ลูกค้าชื่อแดง is only close.
		{[]string{"ลูกค้าชื่อแดง"}, "ลืมเรื่องลูกค้าชื่อหน่อย", "", []string{"ลูกค้าชื่อแดง"}},
		{[]string{"ลูกค้าชื่อแดง"}, "ช่วยลืมเรื่องลูกค้าชื่อนะคะ", "", []string{"ลูกค้าชื่อแดง"}},
		{[]string{"ลูกค้าชื่อแดง"}, "ลืมเรื่องลูกค้าชื่อแดงด้วย", "", []string{"ลูกค้าชื่อแดง"}},
		{[]string{"ส่งรายงานทุกวันศุกร์"}, "ลืมเรื่องรายงาน", "", []string{"ส่งรายงานทุกวันศุกร์"}},
		{[]string{"Violet notebooks for Thursday reviews"}, "Forget about violet notebooks", "", []string{"Violet notebooks for Thursday reviews"}},
		{[]string{"ชอบโย"}, "ลืมเรื่องชอบโยคะครับ", "", []string{"ชอบโย"}},
		// Two readings of the words (with and without หน่อย) each equal a different memory: ask, do not pick; chat
		// lists both behind one confirm (item 271 ME04, TestChatBulkForgetConfirm).
		{[]string{"กาแฟดำ", "กาแฟดำหน่อย"}, "ลืมกาแฟดำหน่อย", "", []string{"กาแฟดำ", "กาแฟดำหน่อย"}},
		{[]string{"ชอบชาเขียว"}, "ลืมเรื่องกาแฟ", "", nil},
		// Must still go: an exact match, with any polite tail, quotes, case or spacing around it.
		{[]string{"ลูกค้าชื่อแดง", "ลูกค้าชื่อหน่อย"}, "ลืมเรื่องลูกค้าชื่อหน่อยครับ", "ลูกค้าชื่อหน่อย", nil},
		{[]string{"ลูกค้าชื่อแดง", "ลูกค้าชื่อนะ"}, "ไม่ต้องจำเรื่องลูกค้าชื่อนะ", "ลูกค้าชื่อนะ", nil},
		{[]string{"Violet notebooks for Thursday reviews"}, "Forget about VIOLET notebooks  for thursday reviews", "Violet notebooks for Thursday reviews", nil},
		{[]string{"กาแฟดำ", "กาแฟดำเย็น"}, "ลืมกาแฟดำ", "กาแฟดำ", nil},
		{[]string{"รายงานสั้น"}, "ลืมเรื่องรายงานสั้นนะครับ", "รายงานสั้น", nil},
		{[]string{"ชอบโย", "ชอบโยคะ"}, "ลืมเรื่องชอบโยคะครับ", "ชอบโยคะ", nil},
		{[]string{"ทีมชนะ"}, "ลืมเรื่องทีมชนะนะ", "ทีมชนะ", nil},
		{[]string{"AU1 check: ชอบสรุปสั้น"}, `ลืมเรื่อง "AU1 check: ชอบสรุปสั้น" ได้เลย`, "AU1 check: ชอบสรุปสั้น", nil},
		// Codex AU1 R4: เวียดนาม is not the naming word นาม, so ครับ is a tail and the exact memory goes.
		{[]string{"ชอบอาหาร", "ชอบอาหารเวียดนาม"}, "ลืมเรื่องชอบอาหารเวียดนามครับ", "ชอบอาหารเวียดนาม", nil},
		{[]string{"นัดเจอที่สนาม"}, "ลืมเรื่องนัดเจอที่สนามนะครับ", "นัดเจอที่สนาม", nil},
		// A close memory shares whole words: งาน inside รายงาน is not the word งาน.
		{[]string{"ส่งรายงานทุกวันศุกร์"}, "ลืมเรื่องงาน", "", nil},
		{[]string{"Thursday reviews"}, "Forget about views", "", nil},
		// A patient number in the request is screened before the answer is shown or saved.
		{[]string{"ส่งรายงานทุกวันศุกร์"}, "ลืม HN-1234567", "", nil},
		{nil, "ลืมเรื่อง HN 1234567 ครับ", "", nil},
		{nil, "Forget about HN-1234567", "", nil},
		{nil, "ลืมเลขบัตร 1 2345 67890 12 3", "", nil},
	}
	base, _ := rt.memAuth.membership(fixtureUserID)
	site := base
	site.OperatingSite = "00001"
	site.RoleGrants = []erpwire.RoleGrant{{RoleKey: string(site.Role), Permissions: site.Permissions, OrgWideSites: []string{"00001", "00002"}}}
	reset := func(saved []string) {
		t.Helper()
		all, err := rt.listActorMemories(t.Context(), actor)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range all {
			if _, err := rt.deleteMemoryRecord(t.Context(), actor, item.ID); err != nil {
				t.Fatal(err)
			}
		}
		for _, content := range saved {
			if _, _, reason, err := rt.createMemoryRecord(t.Context(), actor, content, "fact", json.Number("0.9"), "", time.Now()); err != nil {
				t.Fatalf("save %q: %v %s", content, err, reason)
			}
		}
	}
	kept := func() []string {
		t.Helper()
		all, err := rt.listActorMemories(t.Context(), actor)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, item := range all {
			if item.ValidTo == "" {
				out = append(out, item.Content)
			}
		}
		slices.Sort(out)
		return out
	}
	for _, tc := range rows {
		want := slices.DeleteFunc(slices.Clone(tc.saved), func(s string) bool { return s == tc.forgotten })
		slices.Sort(want)
		// These memories have no site restriction. Both sessions must see the same candidates.
		for _, siteChat := range []bool{false, true} {
			reset(tc.saved)
			if siteChat {
				rt.memAuth.SetMembership(site)
			}
			// In a saved chat, as the client sends it: a list of several is offered only there (item 271 r2, class D).
			var conv struct{ Item struct{ ID string } }
			_ = json.Unmarshal(readAllClose(t, doSameOriginReq(t, client, http.MethodPost, server.URL, "/api/v2/ai/conversations", map[string]string{"title": "forget"}, cookie)), &conv)
			res := doSameOriginReq(t, client, http.MethodPost, server.URL, "/api/v2/ai/chat", map[string]any{"message": tc.ask, "use_tools": false, "conversation_id": conv.Item.ID}, cookie)
			raw := string(readAllClose(t, res))
			rt.memAuth.SetMembership(base)
			var answer string
			var forgot, inEvent []string
			listed, pending := -1, false
			for _, line := range strings.Split(raw, "\n") {
				var ev map[string]any
				if json.Unmarshal([]byte(line), &ev) != nil {
					continue
				}
				switch {
				case ev["type"] == "token":
					answer += toString(ev["delta"])
				case ev["type"] == "memory_event" && ev["action"] == "forgotten":
					mem, _ := ev["memory"].(map[string]any)
					forgot = append(forgot, toString(mem["content"]))
				case ev["type"] == "memory_event" && (ev["action"] == "not_forgotten" || ev["action"] == "forget_pending"):
					c, _ := ev["candidates"].([]any)
					listed, pending = len(c), ev["action"] == "forget_pending"
					for _, m := range c {
						mem, _ := m.(map[string]any)
						inEvent = append(inEvent, toString(mem["content"]))
					}
				}
			}
			if got := kept(); !slices.Equal(got, want) || (tc.forgotten == "") != (len(forgot) == 0) {
				t.Errorf("chat %q site %v with %q: kept %q, forgotten %q; want kept %q", tc.ask, siteChat, tc.saved, got, forgot, want)
			}
			if tc.forgotten != "" {
				continue
			}
			next := "ลืม"
			if !hasThai(tc.ask) {
				next = "forget"
			}
			if pending {
				next = "ยืนยันลบ"
			}
			if !strings.Contains(answer, next) || strings.Contains(answer, "model turn") {
				t.Errorf("chat %q site %v: answer %q must say nothing was deleted and how to delete one", tc.ask, siteChat, answer)
			}
			if redactImageReply(answer) != answer {
				t.Errorf("chat %q site %v: answer %q skips the patient-data gate", tc.ask, siteChat, answer)
			}
			_, said := detectExplicitMemoryIntent(tc.ask)
			// A list of several is quoted by the card from its event, never in the answer (item 271 r2, class F).
			for _, c := range slices.DeleteFunc(slices.Clone(tc.saved), func(c string) bool { return c == said }) {
				near := slices.Contains(tc.candidates, c)
				if shown := strings.Contains(answer, `"`+c+`"`); shown != (near && !pending) {
					t.Errorf("chat %q site %v: answer %q lists %q: %v", tc.ask, siteChat, answer, c, shown)
				}
				if listed := slices.Contains(inEvent, c); listed != near {
					t.Errorf("chat %q site %v: event %q lists %q: %v", tc.ask, siteChat, inEvent, c, listed)
				}
			}
			if want := len(tc.candidates); listed != want {
				t.Errorf("chat %q site %v: not_forgotten or forget_pending event lists %d memories, want %d", tc.ask, siteChat, listed, want)
			}
		}
		// The forget_memory tool, called with the target the request names.
		reset(tc.saved)
		_, target := detectExplicitMemoryIntent(tc.ask)
		args, _ := json.Marshal(map[string]string{"phrase": target})
		var tracker agent.TaintTracker
		result, _, ev, ok := rt.executeAgentTool(t.Context(), nil, actor, &tracker, &chatMemoryTurn{enabled: true, prompt: tc.ask}, time.Now(), "forget_memory", string(args))
		if got := kept(); !slices.Equal(got, want) || ok != (tc.forgotten != "") || ok != (ev != nil) {
			t.Errorf("tool %q with %q: kept %q, ok %v; want kept %q", tc.ask, tc.saved, got, ok, want)
		}
		for _, c := range tc.saved {
			if !ok && strings.Contains(result, c) != slices.Contains(tc.candidates, c) {
				t.Errorf("tool %q: result %s lists %q: %v, want only %q", tc.ask, result, c, strings.Contains(result, c), tc.candidates)
			}
		}
	}
	// The answers saved in the conversation passed the same gate.
	res := doSameOriginReq(t, client, http.MethodGet, server.URL, "/api/v2/ai/conversations", nil, cookie)
	var list struct {
		Items []struct {
			Messages []map[string]any `json:"messages"`
		} `json:"items"`
	}
	if body := readAllClose(t, res); json.Unmarshal(body, &list) != nil {
		t.Fatalf("conversations: %d %s", res.StatusCode, body)
	}
	saved := 0
	for _, it := range list.Items {
		for _, m := range it.Messages {
			if content := toString(m["content"]); m["role"] == "assistant" {
				saved++
				if redactImageReply(content) != content {
					t.Errorf("saved answer %q skips the patient-data gate", content)
				}
			}
		}
	}
	if saved == 0 {
		t.Errorf("no saved answers to check: %+v", list)
	}
}

// ME10: "how many memories do I have" is answered from recall_memory, which gives the saved total
// besides the memories that match the query.
func TestRecallMemoryGivesTheSavedTotal(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{DataDir: t.TempDir()})
	actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	var tracker agent.TaintTracker
	for _, fact := range []string{"ชอบรายงานสั้น", "ประชุมทุกวันจันทร์"} {
		turn := chatMemoryTurn{enabled: true, prompt: "จำไว้ว่า" + fact}
		if _, reason, _, ok := rt.executeAgentTool(t.Context(), nil, actor, &tracker, &turn, time.Now(), "save_memory", `{"content":"`+fact+`"}`); !ok {
			t.Fatalf("save %q: %s", fact, reason)
		}
	}
	turn := chatMemoryTurn{enabled: true, prompt: "ตอนนี้ฉันมีความจำที่บันทึกไว้กี่รายการ"}
	out, _, _, ok := rt.executeAgentTool(t.Context(), nil, actor, &tracker, &turn, time.Now(), "recall_memory", `{"query":"ความจำ","limit":1}`)
	var got struct {
		SavedTotal *int `json:"saved_total"`
	}
	if !ok || json.Unmarshal([]byte(out), &got) != nil || got.SavedTotal == nil || *got.SavedTotal != 4 { // the fixture keeps two of its own
		t.Fatalf("recall_memory should give saved_total 4 past its limit of 1: ok=%v %s", ok, out)
	}
}
