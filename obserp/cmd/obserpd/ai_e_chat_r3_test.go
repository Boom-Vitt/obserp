package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// E chat fix round 3 (item 271). Each class is one table: a later finding of the same kind is one more row.

// Class B: a question in an area the user cannot read is refused unless it asks how the work is done or asks for a
// task; before, only listed phrasings were refused, so "ใบลาที่รออนุมัติมีอะไรบ้าง" reached the model.
func TestChatR3RefusesAnyAskInAnUnreadableArea(t *testing.T) {
	t.Parallel()
	const invented = "สมชาย ลาป่วย"
	env := testEnv()
	url, seen := d1RecordingStub(t, d1Delta("content", invented))
	env.AIProvider, env.AIBaseURL = "llamacpp", url
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	owner, _ := rt.memAuth.membership(fixtureUserID)
	defer rt.memAuth.SetMembership(owner)
	hrOnly := eMember(owner, "", "assistant:access hr:access")
	leaveOnly := eMember(owner, "", "assistant:access leave:access")
	hrEdit := eMember(owner, "", "assistant:access hr:access hr:edit")
	refused := func(reply string) bool {
		return strings.Contains(reply, "ไม่มีสิทธิ์") || strings.Contains(reply, "no access")
	}
	for _, c := range []struct {
		mem    erpwire.Membership
		ask    string
		refuse bool
	}{
		{hrOnly, "ใบลาที่รออนุมัติมีอะไรบ้าง", true},
		{hrOnly, "ใบลาของสมชายอนุมัติหรือยัง", true},
		{hrOnly, "มีใบลารออนุมัติไหม", true},
		{hrOnly, "ขอดูใบลาได้ไหม", true},
		{hrOnly, "ใบลาล่าสุด", true},
		{hrOnly, "what leave requests are pending", true},
		{hrOnly, "can I see the leave requests", true},
		{hrOnly, "ค่าเดินทางเดือนนี้อนุมัติหรือยัง", true},
		{hrOnly, "ขอดูใบเบิกค่าเดินทาง", true},
		{hrOnly, "show expense claims", true},
		{hrOnly, "ใบแจ้งหนี้ค้างชำระมีอะไรบ้าง", true},
		{hrOnly, "ร่างอีเมลแจ้งรายชื่อคนลาวันนี้", true},
		{leaveOnly, "ใบลาที่รออนุมัติมีอะไรบ้าง", true},
		{leaveOnly, "ใบลาของทีมรออนุมัติอยู่ไหม", true},
		// must still reach the model
		{leaveOnly, "ขั้นตอนการลาป่วยทำอย่างไร", false},
		{leaveOnly, "วิธียื่นใบลา", false},
		{leaveOnly, "ลาก่อนนะ ขอบคุณ", false},
		{leaveOnly, "ฉันเหลือวันลากี่วัน", false},
		{leaveOnly, "ใบลาของฉันอนุมัติหรือยัง", false},
		{hrOnly, "ลาป่วยต้องมีใบรับรองแพทย์ไหม", false},
		{hrOnly, "what is the leave policy", false},
		{hrOnly, "how do I request leave", false},
		{hrOnly, "เบิกค่าแท็กซี่ได้ไหม", false},
		{hrOnly, "ร่างอีเมลขอบคุณผู้ขาย", false},
		{hrOnly, "ค่าเบี้ยเลี้ยงคืออะไร", false},
		{hrEdit, "ใบลาที่รออนุมัติมีอะไรบ้าง", false},
	} {
		before := len(seen())
		reply := eAnswer(eChatAs(t, rt, client, ts.URL, cookie, c.mem, c.ask))
		if seen()[before:] == "" {
			t.Errorf("%q: the turn never reached the model", c.ask)
		}
		if c.refuse && (!refused(reply) || strings.Contains(reply, "สมชาย")) {
			t.Errorf("%q got %q, want the refusal and none of the model's text", c.ask, reply)
		}
		if !c.refuse && (refused(reply) || !strings.Contains(reply, invented)) {
			t.Errorf("%q got %q, want the model's answer", c.ask, reply)
		}
	}
}

// Class C: under a server refusal no write tool runs: a staged reminder or a saved memory carried the model's text
// past the refusal and replaced it. An allowed turn still stages its reminder.
func TestChatR3NoWritesUnderARefusal(t *testing.T) {
	t.Parallel()
	at := time.Now().In(bangkokTime).Add(2 * time.Hour).Format("2006-01-02T15:04")
	for _, c := range []struct {
		name, tool, args, ask string
		hrOnly                bool
	}{
		{"reminder under refusal", "propose_reminder", `{"text":"ค่าเดินทาง 9,999 บาท","remind_at":"` + at + `"}`, "ค่าเดินทางเดือนนี้เท่าไร", true},
		{"memory under refusal", "save_memory", `{"content":"ค่าเดินทาง 9,999 บาท","kind":"fact"}`, "ค่าเดินทางเดือนนี้เท่าไร", true},
		{"reminder allowed", "propose_reminder", `{"text":"ส่งรายงานเวร","remind_at":"` + at + `"}`, "เตือนฉันส่งรายงานเวรอีกสองชั่วโมง", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := testEnv()
			env.AIProvider = "llamacpp"
			env.AIBaseURL, _ = eToolRecordingStub(t, c.tool, c.args, "ค่าเดินทาง 9,999 บาท")
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
			client := &http.Client{Timeout: 5 * time.Second}
			cookie := loginFixtureDaemon(t, ts, client)
			owner, _ := rt.memAuth.membership(fixtureUserID)
			mem := owner
			if c.hrOnly {
				mem = eMember(owner, "", "assistant:access hr:access")
			}
			evs := eChatAs(t, rt, client, ts.URL, cookie, mem, c.ask)
			staged := false
			for _, ev := range evs {
				raw, _ := json.Marshal(ev)
				staged = staged || ev["type"] == "approval_event"
				if c.hrOnly && strings.Contains(string(raw), "9,999") {
					t.Errorf("an event carries the model's figure under the refusal: %s", raw)
				}
			}
			if !c.hrOnly {
				if !staged {
					t.Fatalf("an allowed reminder was not staged: %v", evs)
				}
				return
			}
			if reply := eAnswer(evs); staged || !strings.Contains(reply, "ไม่มีสิทธิ์") {
				t.Errorf("staged %v, reply %q: want the refusal and nothing staged", staged, reply)
			}
			actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
			items, _ := rt.listActorMemories(t.Context(), actor)
			for _, it := range items {
				if strings.Contains(it.Content, "9,999") {
					t.Errorf("a memory was saved under the refusal: %q", it.Content)
				}
			}
		})
	}
}

// Class D: a figure stands only on evidence that states that number: not a substring of a typed number (9120 backed
// 120), not any successful tool call (an empty list backed 47), not a recall's match count (limit 1 backed "1 in all").
func TestChatR3FiguresNeedEvidenceThatStatesThem(t *testing.T) {
	t.Parallel()
	saved := []string{"งบค่าเดินทาง 3,500 บาทต่อเดือน", "ประชุมทีมทุกวันจันทร์"} // with the fixture's two: saved_total 4
	const leaveAsk = "ใบลาที่รออนุมัติมีกี่ใบ"
	for _, c := range []struct {
		name, tool, args, msg, answer, gone string // gone: the figure the stored answer must lose; "" the answer stands
		leaveRows                           int
	}{
		{"typed 9137, invented 137", "", "", "ค่าแท็กซี่ 9137 บาท เบิกได้ไหม", "เบิกได้ 137 บาท", "137 บาท", 0},
		{"typed 1,137, invented 137", "", "", "ค่าแท็กซี่ 1,137 บาท เบิกได้ไหม", "เบิกได้ 137 บาท", "137 บาท", 0},
		{"Thai digits", "", "", "ค่าแท็กซี่ ๙๑๓๗ บาท เบิกได้ไหม", "เบิกได้ ๑๓๗ บาท", "๑๓๗ บาท", 0},
		{"glued unit", "", "", "ค่าแท็กซี่ 9137บาท เบิกได้ไหม", "เบิกได้ 137บาท", "137บาท", 0},
		{"a count inside a typed count", "", "", "ใบเสร็จ 4173 ใบ ต้องส่งไหม", "ต้องส่ง 173 ใบ", "173 ใบ", 0},
		{"empty list, invented count", "list_leave_requests", `{}`, leaveAsk, "มีใบลารออนุมัติ 47 ใบ", "47 ใบ", 0},
		{"two rows, invented count", "list_leave_requests", `{}`, leaveAsk, "มีใบลารออนุมัติ 38 ใบ", "38 ใบ", 2},
		{"recall limit 1, match count as the total", "recall_memory", `{"query":"ความจำ","limit":1}`, "ฉันมีความจำกี่เรื่อง", "มีความจำทั้งหมด 1 รายการ", "1 รายการ", 0},
		// must stand
		{"typed 9137, answered 9,137", "", "", "ค่าแท็กซี่ 9137 บาท เบิกได้ไหม", "เบิกได้ 9,137 บาท", "", 0},
		{"two rows, the list's total", "list_leave_requests", `{}`, leaveAsk, "มีใบลารออนุมัติ 2 ใบ", "", 2},
		{"recall limit 1, the saved total", "recall_memory", `{"query":"ความจำ","limit":1}`, "ฉันมีความจำกี่เรื่อง", "มีความจำทั้งหมด 4 รายการ", "", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := testEnv()
			if c.tool == "" {
				env.AIBaseURL, _ = d1RecordingStub(t, d1Delta("content", c.answer))
			} else {
				env.AIBaseURL = eToolThenText(t, c.tool, c.args, c.answer)
			}
			env.AIProvider = "llamacpp"
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
			actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
			for _, s := range saved {
				if _, _, reason, err := rt.createMemoryRecord(t.Context(), actor, s, "fact", json.Number("0.9"), "", time.Now()); err != nil {
					t.Fatalf("save %q: %v %s", s, err, reason)
				}
			}
			rt.memERP.mu.Lock()
			for _, one := range []string{"deals", "quotes", "products"} { // a one-row list states total 1 in the ERP summary: "1 รายการ" backed by chance
				delete(rt.memERP.tables, one)
			}
			for i := range c.leaveRows {
				id := "e3000000-0000-4000-8000-00000000000" + string(rune('1'+i))
				rt.memERP.tables["employees"] = append(rt.memERP.tables["employees"],
					erpwire.Row{"id": "d3" + id[2:], "member_id": "a3" + id[2:], "org_id": fixtureOrgID, "home_branch": "00001"})
				rt.memERP.tables["leave_requests"] = append(rt.memERP.tables["leave_requests"],
					erpwire.Row{"id": id, "org_id": fixtureOrgID, "employee_id": "a3" + id[2:], "year": 2026, "leave_date": "2026-12-14", "status": "pending"})
			}
			rt.memERP.mu.Unlock()
			client := &http.Client{Timeout: 5 * time.Second}
			cookie := loginFixtureDaemon(t, ts, client)
			reply, stored := eTurnAndStored(t, client, ts.URL, cookie, c.msg)
			if c.gone == "" {
				if reply != c.answer {
					t.Fatalf("a backed answer changed: %q, want %q", reply, c.answer)
				}
				return
			}
			if !strings.HasPrefix(reply, c.answer) || !strings.Contains(reply[len(c.answer):], "ไม่มีข้อมูลยืนยัน") {
				t.Fatalf("reply %q lacks the correction after the answer", reply)
			}
			if strings.Contains(stored, c.gone) {
				t.Fatalf("stored answer %q keeps %q", stored, c.gone)
			}
		})
	}
}

// Class E: a recalled first-person memory came back as "_WORKER_": recall now says whose words they are, and a
// placeholder name never stands in a stored reply; code names with underscores do.
func TestChatR3PlaceholderNeverStands(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		answer, gone string // gone: "" the answer stands
	}{
		{"_WORKER_ ชอบกาแฟดำ", "_WORKER_"},
		{"คุณ _USER_NAME_ มีประชุมวันจันทร์", "_USER_NAME_"},
		{"พนักงาน (_EMPLOYEE_) ลาป่วย", "_EMPLOYEE_"},
		{"_WORKER_ทำงานกะดึก", "_WORKER_"},
		{"I think _WORKER_ likes black coffee", "_WORKER_"},
		// must stand
		{"ตั้ง MAX_RETRY_COUNT ในไฟล์ตั้งค่า", ""},
		{"ฟังก์ชัน __INIT__ เรียกก่อน", ""},
		{"ใช้ชื่อแบบ snake_case", ""},
		{"ตัวแปร _x_ ใช้ชั่วคราว", ""},
	} {
		t.Run(c.answer, func(t *testing.T) {
			t.Parallel()
			env := testEnv()
			env.AIProvider = "llamacpp"
			env.AIBaseURL, _ = d1RecordingStub(t, d1Delta("content", c.answer))
			_, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
			client := &http.Client{Timeout: 5 * time.Second}
			cookie := loginFixtureDaemon(t, ts, client)
			reply, stored := eTurnAndStored(t, client, ts.URL, cookie, "ฉันชอบดื่มอะไร")
			if c.gone == "" {
				if reply != c.answer || stored != c.answer {
					t.Fatalf("a plain answer changed: %q / %q, want %q", reply, stored, c.answer)
				}
				return
			}
			if strings.Contains(stored, c.gone) || !strings.Contains(reply[len(c.answer):], "placeholder") && !strings.Contains(reply[len(c.answer):], "คำแทนที่") {
				t.Fatalf("reply %q, stored %q: want the placeholder dropped and a note", reply, stored)
			}
		})
	}
	t.Run("recall says whose words", func(t *testing.T) {
		t.Parallel()
		env := testEnv()
		env.AIProvider = "llamacpp"
		url, seen := eToolRecordingStub(t, "recall_memory", `{"query":"กาแฟ"}`, "คุณชอบกาแฟดำ")
		env.AIBaseURL = url
		rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
		actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
		if _, _, reason, err := rt.createMemoryRecord(t.Context(), actor, "ฉันชอบกาแฟดำ", "preference", json.Number("0.9"), "", time.Now()); err != nil {
			t.Fatalf("save: %v %s", err, reason)
		}
		client := &http.Client{Timeout: 5 * time.Second}
		cookie := loginFixtureDaemon(t, ts, client)
		eTurnAndStored(t, client, ts.URL, cookie, "ฉันชอบดื่มอะไร")
		for _, framing := range []string{"Remembered text is the user's own unverified words (ฉัน/ผม/I = the user)", "items are the user's own words"} {
			if !strings.Contains(seen(), framing) {
				t.Errorf("the model was not told %q (up-front recall and recall_memory result)", framing)
			}
		}
	})
}

// Class D (T049): a total is backed only when it equals the sum of the last few backed figures before it in the
// same answer, counted in satang; any other total, and a total of parts nothing backs, is flagged.
func TestChatR3TotalIsASuffixSumOfBackedFigures(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, answer string
		read         []string
		gone         []string // figures the stored answer must lose; none means the answer stays as it is
	}{
		// Must pass.
		{"two parts (T049)", "ค่าที่พัก 500 บาท ค่ารถ 180 บาท รวมค่าเดินทาง = 680 บาท", []string{"500", "180"}, nil},
		{"three parts", "ซักรีด 1,250.00 บาท ทัศนศึกษา 3,500.00 บาท อาหารแขก 890.50 บาท รวม 5,640.50 บาท", []string{"1250", "3500", "890.5"}, nil},
		{"the last two parts", "ซักรีด 1,250.00 บาท ทัศนศึกษา 3,500.00 บาท อาหารแขก 890.50 บาท สองรายการหลังรวม 4,390.50 บาท", []string{"1250", "3500", "890.5"}, nil},
		{"satang, not float", "ค่าแสตมป์ 0.10 บาท ค่าซอง 0.20 บาท รวม 0.30 บาท", []string{"0.1", "0.2"}, nil},
		{"Thai digits", "ค่าที่พัก ๕๐๐ บาท ค่ารถ ๑๘๐ บาท รวม ๖๘๐ บาท", []string{"500", "180"}, nil},
		{"THB before the number", "ซักรีด THB 1,250.00 ทัศนศึกษา THB 3,500.00 รวม THB 4,750.00", []string{"1250", "3500"}, nil},
		// Must be flagged.
		{"invented total", "ค่าที่พัก 500 บาท ค่ารถ 180 บาท รวม = 700 บาท", []string{"500", "180"}, []string{"700 บาท"}},
		{"total of unbacked parts", "ค่าที่พัก 520 บาท ค่ารถ 180 บาท รวม 700 บาท", []string{"180"}, []string{"520 บาท", "700 บาท"}},
		{"not a suffix", "ก 100 บาท ข 200 บาท ค 50 บาท รวม ก กับ ค 150 บาท", []string{"100", "200", "50"}, []string{"150 บาท"}},
		{"total before its parts", "รวม 680 บาท: ค่าที่พัก 500 บาท ค่ารถ 180 บาท", []string{"500", "180"}, []string{"680 บาท"}},
		{"THB before an invented number", "ค่าเดินทาง THB 9,578.50", nil, []string{"9,578.50"}},
		{"one part is no total", "ค่าที่พัก 500 บาท รวม 500.004 บาท", []string{"500"}, []string{"500.004 บาท"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			read := map[string]bool{}
			for _, n := range c.read {
				read[n] = true
			}
			note, stored := unbackedReply(c.answer, "ค่าเดินทางเท่าไร", "ค่าเดินทางเท่าไร", read, true, false, true, false)
			if len(c.gone) == 0 {
				if note != "" || stored != c.answer {
					t.Fatalf("a backed total changed: note %q, stored %q", note, stored)
				}
				return
			}
			for _, g := range c.gone {
				if strings.Contains(stored, g) {
					t.Fatalf("stored %q keeps %q", stored, g)
				}
			}
			if !strings.Contains(stored, unbackedFigureTH) || note == "" {
				t.Fatalf("no correction: note %q, stored %q", note, stored)
			}
		})
	}
}

func TestChatR3PassageFiguresBackOnlyStatedAmounts(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		// Must back.
		{"THB before", `{"snippet":"laundry extras THB 1,250.00 (125,000 satang)"}`, "1250"},
		{"in brackets", `"Net total 564,050 satang (THB 5,640.50)"`, "5640.5"},
		{"Thai unit after", `"ค่าเบี้ยเลี้ยง ๒๔๐ บาท ต่อวัน"`, "240"},
		{"a count", `"แนบสำเนา 3 ฉบับ"`, "3"},
		// Must not back: the digits are part of a code.
		{"invoice number tail", `"INV-00012 ใบ"`, ""},
		{"order number tail", `"PO-0001-23456 รายการ"`, ""},
		{"form code", `"แบบฟอร์ม F12 ฉบับ"`, ""},
		{"slash code", `"เลขที่ 2569/150 บาท"`, ""},
		{"zero-led code", `"เลข 00012 ใบ"`, ""},
		{"Thai zero-led code", `"เลข ๐๐๐๑๒ ใบ"`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			read := map[string]bool{}
			addStatedFigures(read, c.text)
			delete(read, "")
			if c.want == "" && len(read) > 0 || c.want != "" && !read[c.want] {
				t.Fatalf("%s backs %v, want %q", c.text, read, c.want)
			}
		})
	}
}
