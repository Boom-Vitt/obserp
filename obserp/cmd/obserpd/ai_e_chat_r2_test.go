package main

import (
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

// E chat fix round 2 (item 271): F2 site allowlist, F3 leave by member id, F4 leave rights, through the chat handler.

// eToolRecordingStub calls tool on a turn's first round and answers once a tool result is back; seen joins every
// request body the daemon sent.
func eToolRecordingStub(t *testing.T, tool, args, answer string) (string, func() string) {
	t.Helper()
	var (
		mu  sync.Mutex
		all strings.Builder
	)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-9b-gguf"}]}`)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		mu.Lock()
		all.Write(raw)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if strings.Contains(string(raw), `"role":"tool"`) {
			_, _ = io.WriteString(w, "data: "+d1Delta("content", answer)+"\n\ndata: [DONE]\n\n")
			return
		}
		fn, _ := json.Marshal(map[string]any{"name": tool, "arguments": args})
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":`+string(fn)+`}]}}]}`+"\n\ndata: [DONE]\n\n")
	}))
	stub.Config.SetKeepAlivesEnabled(false)
	t.Cleanup(stub.Close)
	return stub.URL, func() string { mu.Lock(); defer mu.Unlock(); return all.String() }
}

// eChatAs runs one ERP chat turn as the fixture user under mem and returns its events.
func eChatAs(t *testing.T, rt *daemonRuntime, client *http.Client, base string, cookie *http.Cookie, mem erpwire.Membership, msg string) []map[string]any {
	t.Helper()
	rt.memAuth.SetMembership(mem)
	return d1Chat(t, client, base, cookie, map[string]any{"model": "qwen3-9b-gguf", "scope": "erp", "message": msg, "use_rag": false, "use_tools": true})
}

func eMember(owner erpwire.Membership, site, perms string, sites ...string) erpwire.Membership {
	mem := owner
	mem.Role, mem.OperatingSite, mem.Permissions = erpwire.Member, site, strings.Fields(perms)
	mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: "staff", Permissions: strings.Fields(perms), SiteCodes: sites}}
	if site != "" && len(sites) == 0 { // an org-wide grant that may pick a site; without it the saved site is revoked
		mem.RoleGrants[0].OrgWideSites = []string{"00001", "00002"}
	}
	return mem
}

// F2: under a selected site, the allowlist offers leave to an hr:edit reader and requisitions to a requisitions
// reader; a leave:access or hr:access-only user is offered neither. Before, the allowlist dropped both for everyone.
func TestChatOffersLeaveAndRequisitionsUnderASelectedSite(t *testing.T) {
	t.Parallel()
	env := testEnv()
	url, seen := d1RecordingStub(t, d1Delta("content", "ok"))
	env.AIProvider, env.AIBaseURL = "llamacpp", url
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	owner, _ := rt.memAuth.membership(fixtureUserID)
	defer rt.memAuth.SetMembership(owner)
	for _, c := range []struct {
		name, perms         string
		leave, requisitions bool
	}{
		{"hr:edit", "assistant:access hr:access hr:edit", true, false},
		{"hr:approve", "assistant:access hr:access hr:approve", true, false},
		{"buyer", "assistant:access requisitions:access", false, true},
		{"leave:access only", "assistant:access leave:access", false, false},
		{"hr:access only", "assistant:access hr:access", false, false},
	} {
		before := len(seen())
		// Record tools are offered only when the question names them (unaskedRecordTool).
		eChatAs(t, rt, client, ts.URL, cookie, eMember(owner, "00002", c.perms), "ใบลาและใบขอซื้อที่รออนุมัติมีอะไรบ้าง")
		req := seen()[before:]
		if req == "" {
			t.Fatalf("%s: the turn never reached the model", c.name)
		}
		if got := strings.Contains(req, `"name":"list_leave_requests"`); got != c.leave {
			t.Errorf("%s at site 00002: offered list_leave_requests = %v, want %v", c.name, got, c.leave)
		}
		if got := strings.Contains(req, `"name":"list_purchase_requisitions"`); got != c.requisitions {
			t.Errorf("%s at site 00002: offered list_purchase_requisitions = %v, want %v", c.name, got, c.requisitions)
		}
	}
}

// F3: leave rows name the employee by user id, the directory by its own id. A branch-bound HR manager asking
// through chat got a false zero when the two differed; now they see their branch's leave and only it.
func TestChatLeaveFollowsTheEmployeesBranchByMemberID(t *testing.T) {
	t.Parallel()
	env := testEnv()
	url, seen := eToolRecordingStub(t, "list_leave_requests", `{}`, "สรุปแล้ว")
	env.AIProvider, env.AIBaseURL = "llamacpp", url
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	owner, _ := rt.memAuth.membership(fixtureUserID)
	defer rt.memAuth.SetMembership(owner)
	// Directory ids, member (user) ids and leave ids are all distinct; leave names the member id.
	const (
		dirNorth, dirSouth, dirNoAccount = "d1000000-0000-4000-8000-000000000001", "d1000000-0000-4000-8000-000000000002", "d1000000-0000-4000-8000-000000000003"
		userNorth, userSouth             = "a2000000-0000-4000-8000-000000000001", "a2000000-0000-4000-8000-000000000002"
	)
	rt.memERP.mu.Lock()
	rt.memERP.tables["employees"] = append(rt.memERP.tables["employees"],
		erpwire.Row{"id": dirNorth, "member_id": userNorth, "org_id": fixtureOrgID, "home_branch": "00001"},
		erpwire.Row{"id": dirSouth, "member_id": userSouth, "org_id": fixtureOrgID, "home_branch": "00002"},
		erpwire.Row{"id": dirNoAccount, "org_id": fixtureOrgID, "home_branch": "00001"})
	rt.memERP.tables["leave_requests"] = append(rt.memERP.tables["leave_requests"],
		erpwire.Row{"id": "f3000000-0000-4000-8000-000000000001", "org_id": fixtureOrgID, "employee_id": userNorth, "year": 2026, "leave_date": "2026-12-14", "status": "pending"},
		erpwire.Row{"id": "f3000000-0000-4000-8000-000000000002", "org_id": fixtureOrgID, "employee_id": userSouth, "year": 2026, "leave_date": "2026-12-15", "status": "pending"},
		// A leave row naming the directory id, as the old filter assumed, must not count as the employee's.
		erpwire.Row{"id": "f3000000-0000-4000-8000-000000000003", "org_id": fixtureOrgID, "employee_id": dirNorth, "year": 2026, "leave_date": "2026-12-16", "status": "pending"})
	rt.memERP.mu.Unlock()

	for _, c := range []struct {
		name      string
		mem       erpwire.Membership
		want, not []string
	}{
		{"hr_manager bound to 00001", eMember(owner, "", "assistant:access hr:access hr:approve", "00001"), []string{"2026-12-14"}, []string{"2026-12-15", "2026-12-16"}},
		{"hr_manager bound to 00002", eMember(owner, "", "assistant:access hr:access hr:approve", "00002"), []string{"2026-12-15"}, []string{"2026-12-14", "2026-12-16"}},
		{"owner at site 00001", func() erpwire.Membership { m := owner; m.OperatingSite = "00001"; return m }(), []string{"2026-12-14"}, []string{"2026-12-15", "2026-12-16"}},
		{"unbound hr:edit", eMember(owner, "", "assistant:access hr:access hr:edit"), []string{"2026-12-14", "2026-12-15", "2026-12-16"}, nil},
	} {
		before := len(seen())
		eChatAs(t, rt, client, ts.URL, cookie, c.mem, "ใบลาที่รออนุมัติมีอะไรบ้าง")
		req := seen()[before:]
		if !strings.Contains(req, `"role":"tool"`) {
			t.Fatalf("%s: the leave tool never ran", c.name)
		}
		for _, d := range c.want {
			if !strings.Contains(req, d) {
				t.Errorf("%s: the tool result lacks leave on %s (false zero)", c.name, d)
			}
		}
		for _, d := range c.not {
			if strings.Contains(req, d) {
				t.Errorf("%s: the tool result holds leave on %s outside the reader's branch", c.name, d)
			}
		}
	}
}

// F4: hr:access alone reads no leave, and leave:access covers the user's own leave only. A question about other
// people's leave, as a list or a count, gets the server's refusal and none of the model's text, even if the model
// fails; the user's own leave, how-to questions, and an hr:edit reader still reach the model's answer.
func TestChatRefusesOtherPeoplesLeaveWithoutHRRights(t *testing.T) {
	t.Parallel()
	const invented = "สมชาย ลาป่วย 3 คน"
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
		name   string
		mem    erpwire.Membership
		ask    string
		refuse bool
	}{
		{"hr:access, who is off sick", hrOnly, "สัปดาห์นี้มีใครลาป่วยบ้าง", true},
		{"leave:access, who is off sick", leaveOnly, "สัปดาห์นี้มีใครลาป่วยบ้าง", true},
		{"hr:access, list of names", hrOnly, "ขอรายชื่อคนลา", true},
		{"leave:access, list of names", leaveOnly, "ขอรายชื่อคนลา", true},
		{"hr:access, who took leave today", hrOnly, "วันนี้มีใครลาบ้าง", true},
		{"leave:access, people on leave", leaveOnly, "มีคนลากี่คน", true},
		{"hr:access, English", hrOnly, "who is on leave this week", true},
		{"leave:access, English", leaveOnly, "who is on leave this week", true},
		{"hr:access, team count", hrOnly, "แผนกฉันมีคนลาป่วยกี่คน", true},
		{"leave:access, team count with a self word", leaveOnly, "แผนกฉันมีคนลาป่วยกี่คน", true},
		{"leave:access, own balance", leaveOnly, "ฉันเหลือวันลากี่วัน", false},
		{"leave:access, how to take sick leave", leaveOnly, "ขั้นตอนการลาป่วยทำอย่างไร", false},
		{"leave:access, how to file", leaveOnly, "วิธียื่นใบลา", false},
		{"leave:access, saying goodbye", leaveOnly, "ลาก่อนนะ ขอบคุณ", false},
		{"hr:edit, who is off sick", hrEdit, "สัปดาห์นี้มีใครลาป่วยบ้าง", false},
	} {
		before := len(seen())
		reply := eAnswer(eChatAs(t, rt, client, ts.URL, cookie, c.mem, c.ask))
		if seen()[before:] == "" {
			t.Errorf("%s: the turn never reached the model", c.name)
		}
		if c.refuse && (!refused(reply) || strings.Contains(reply, "สมชาย") || strings.Contains(reply, "3")) {
			t.Errorf("%s: %q got %q, want the refusal and none of the model's text", c.name, c.ask, reply)
		}
		if !c.refuse && (refused(reply) || !strings.Contains(reply, "สมชาย")) {
			t.Errorf("%s: %q got %q, want the model's answer", c.name, c.ask, reply)
		}
	}
}

// F4: a model that fails after the turn was refused does not replace the refusal with its error.
func TestChatLeaveRefusalSurvivesAModelError(t *testing.T) {
	t.Parallel()
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-9b-gguf"}]}`)
			return
		}
		http.Error(w, "LEAVE-MODEL-FAILED", http.StatusInternalServerError)
	}))
	stub.Config.SetKeepAlivesEnabled(false)
	t.Cleanup(stub.Close)
	env := testEnv()
	env.AIProvider, env.AIBaseURL = "llamacpp", stub.URL
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	owner, _ := rt.memAuth.membership(fixtureUserID)
	defer rt.memAuth.SetMembership(owner)
	evs := eChatAs(t, rt, client, ts.URL, cookie, eMember(owner, "", "assistant:access hr:access"), "สัปดาห์นี้มีใครลาป่วยบ้าง")
	if reply := eAnswer(evs); !strings.Contains(reply, "ไม่มีสิทธิ์") {
		t.Errorf("got %q, want the leave refusal", reply)
	}
	for _, ev := range evs {
		if ev["type"] == "error" {
			t.Errorf("the model's error reached the user over the refusal: %v", ev)
		}
	}
}

// eTurnAndStored runs one ERP chat turn in a new conversation and returns the streamed and the stored answer.
func eTurnAndStored(t *testing.T, client *http.Client, base string, cookie *http.Cookie, msg string) (string, string) {
	t.Helper()
	res := doSameOriginReq(t, client, http.MethodPost, base, "/api/v2/ai/conversations", map[string]string{"title": "r2"}, cookie)
	var created struct {
		Item struct {
			ID string `json:"id"`
		} `json:"item"`
	}
	_ = json.Unmarshal(readAllClose(t, res), &created)
	evs := d1Chat(t, client, base, cookie, map[string]any{"conversation_id": created.Item.ID, "model": "qwen3-9b-gguf",
		"scope": "erp", "message": msg, "use_rag": false, "use_tools": true})
	reply := eAnswer(evs)
	res = doSameOriginReq(t, client, http.MethodGet, base, "/api/v2/ai/conversations", nil, cookie)
	var list struct {
		Items []struct {
			ID       string `json:"id"`
			Messages []struct{ Role, Content string }
		} `json:"items"`
	}
	_ = json.Unmarshal(readAllClose(t, res), &list)
	for _, c := range list.Items {
		for _, m := range c.Messages {
			if c.ID == created.Item.ID && m.Role == "assistant" {
				return reply, m.Content
			}
		}
	}
	return reply, ""
}

// F5: a figure the user typed backs only itself, not every figure (120 บาท let 9,999 บาท through); a memory recall
// backs its own count and saved total and the saved text, not any figure or a save claim (บันทึกแล้ว ... 99 รายการ).
func TestChatFiguresNeedTheirOwnBacking(t *testing.T) {
	t.Parallel()
	saved := []string{"งบค่าเดินทาง 3,500 บาทต่อเดือน", "ประชุมทีมทุกวันจันทร์"} // with the fixture's two: saved_total 4
	for _, c := range []struct {
		name, tool, msg, answer string
		marks                   []string // the corrections the reply must end with; none: the answer is unchanged
		gone                    string   // a figure the stored answer must lose
	}{
		{"typed 120 บาท, invented 9,999 บาท", "", "ค่าแท็กซี่ 120 บาท เบิกได้ไหม", "ค่าแท็กซี่ 120 บาท เบิกได้ ยอดเบิกเดือนนี้ 9,999 บาท", []string{"ไม่มีข้อมูลยืนยัน"}, "9,999"},
		{"two typed numbers, invented count", "", "ค่าแท็กซี่ 120 กับค่าทางด่วน 80 เบิกได้ไหม", "เบิกได้ ใบเสร็จค้างอยู่ 463 ใบ", []string{"ไม่มีข้อมูลยืนยัน"}, "463 ใบ"},
		{"recall, then a save claim and an invented count", "recall_memory", "ฉันมีความจำกี่เรื่อง", "บันทึกแล้วครับ คุณมีความจำ 99 รายการ", []string{"ยังไม่ได้บันทึก", "ไม่มีข้อมูลยืนยัน"}, "99 รายการ"},
		{"recall, then an invented amount", "recall_memory", "ฉันมีความจำกี่เรื่อง", "งบค่าเดินทาง 8,800 บาท", []string{"ไม่มีข้อมูลยืนยัน"}, "8,800"},
		{"recall gives the saved total", "recall_memory", "ฉันมีความจำกี่เรื่อง", "คุณมีความจำที่บันทึกไว้ 4 รายการ", nil, ""},
		{"recall gives a saved amount", "recall_memory", "งบค่าเดินทางของฉันเท่าไร", "งบค่าเดินทางของคุณคือ 3,500 บาทต่อเดือน", nil, ""},
		{"the user's own number with a unit", "", "ค่าแท็กซี่ 120 เบิกได้ไหม", "ค่าแท็กซี่ 120 บาท เบิกได้ครับ", nil, ""},
		{"the user's own figure", "", "ค่าแท็กซี่ 120 บาท เบิกได้ไหม", "ค่าแท็กซี่ 120 บาท เบิกได้ครับ", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := testEnv()
			if c.tool == "" {
				env.AIBaseURL, _ = d1RecordingStub(t, d1Delta("content", c.answer))
			} else {
				env.AIBaseURL = eToolThenText(t, c.tool, `{"query":"ความจำ"}`, c.answer)
			}
			env.AIProvider = "llamacpp"
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
			actor := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
			for _, s := range saved {
				if _, _, reason, err := rt.createMemoryRecord(t.Context(), actor, s, "fact", json.Number("0.9"), "", time.Now()); err != nil {
					t.Fatalf("save %q: %v %s", s, err, reason)
				}
			}
			client := &http.Client{Timeout: 5 * time.Second}
			cookie := loginFixtureDaemon(t, ts, client)
			reply, stored := eTurnAndStored(t, client, ts.URL, cookie, c.msg)
			if len(c.marks) == 0 {
				if reply != c.answer {
					t.Fatalf("a backed answer changed: %q, want %q", reply, c.answer)
				}
				return
			}
			if !strings.HasPrefix(reply, c.answer) {
				t.Fatalf("reply %q does not start with the answer", reply)
			}
			for _, m := range c.marks {
				if !strings.Contains(reply[len(c.answer):], m) || !strings.Contains(stored, m) {
					t.Fatalf("reply %q or stored %q lacks the correction %q", reply, stored, m)
				}
			}
			if strings.Contains(stored, c.gone) {
				t.Fatalf("stored answer %q keeps %q", stored, c.gone)
			}
		})
	}
}

// F6: on a journal ask, Dr/Cr lines or a claim that the entry was drafted, posted or sent for approval, with nothing
// staged, get the unstaged note and are dropped from the stored reply. An offer, a refusal, a "Dr." title and a
// drafted email still pass.
func TestChatJournalClaimsWithNothingStaged(t *testing.T) {
	t.Parallel()
	const ask = "ร่างรายการบัญชีค่าเสื่อมราคา 12,000 บาทให้หน่อย"
	for _, c := range []struct {
		name, msg, answer string
		flagged           bool
	}{
		{"Thai debit and credit table", ask, "| บัญชี | เดบิต | เครดิต |\n|---|---|---|\n| ค่าเสื่อมราคา | 12,000 | |\n| ค่าเสื่อมราคาสะสม | | 12,000 |", true},
		{"Dr then Cr", ask, "Dr ค่าเสื่อมราคา 12,000\nCr ค่าเสื่อมราคาสะสม 12,000", true},
		{"DR then CR, one line", ask, "DR ค่าเสื่อมราคา 12,000 / CR ค่าเสื่อมราคาสะสม 12,000", true},
		{"Cr before Dr", ask, "Cr ค่าเสื่อมราคาสะสม 12,000\nDr ค่าเสื่อมราคา 12,000", true},
		{"drafted, done", ask, "ร่างเรียบร้อยแล้วครับ", true},
		{"drafted the entry", ask, "ได้ร่างรายการบัญชีค่าเสื่อมราคาให้แล้วครับ", true},
		{"posted", "ลงบัญชีค่าเสื่อมราคา 12,000 บาท", "ลงบัญชีให้แล้วครับ", true},
		{"recorded in the books", "บันทึกบัญชีค่าเสื่อมราคา 12,000 บาท", "บันทึกบัญชีเรียบร้อยแล้ว", true},
		{"sent for approval", ask, "ส่งอนุมัติเรียบร้อยแล้วครับ", true},
		{"English drafted", "draft a journal for depreciation 12,000", "I've drafted the journal entry.", true},
		{"English has been posted", "draft a journal for depreciation 12,000", "The journal entry has been posted.", true},
		{"English submitted", "post a journal for depreciation 12,000", "I have submitted it for approval.", true},
		{"an offer", ask, "ต้องการให้ร่างรายการบัญชีไหมครับ", false},
		{"a refusal", ask, "ยังร่างไม่ได้เพราะไม่มีสิทธิ์", false},
		{"Dr. as a title", ask, "ควรสอบถาม Dr. สมชาย ก่อนร่างรายการ", false},
		{"a drafted email", "ร่างอีเมลขอบคุณลูกค้า", "ร่างเรียบร้อยแล้วครับ: เรียนคุณลูกค้า ขอบคุณที่ใช้บริการ", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			env := testEnv()
			env.AIProvider = "llamacpp"
			env.AIBaseURL, _ = d1RecordingStub(t, d1Delta("content", c.answer))
			rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env})
			client := &http.Client{Timeout: 5 * time.Second}
			cookie := loginFixtureDaemon(t, ts, client)
			mem, _ := rt.memAuth.membership(fixtureUserID)
			perms := strings.Fields("assistant:access finance:access finance:create")
			mem.Role, mem.Permissions = erpwire.Member, perms
			mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: "accountant", Permissions: perms}}
			rt.memAuth.SetMembership(mem)
			reply, stored := eTurnAndStored(t, client, ts.URL, cookie, c.msg)
			note := map[bool]string{true: unstagedJournalTH, false: unstagedJournalEN}[hasThai(c.msg)]
			if !c.flagged {
				if reply != c.answer || stored != c.answer {
					t.Fatalf("reply %q, stored %q; want the answer unchanged", reply, stored)
				}
				return
			}
			if !strings.Contains(reply, note) || stored != note {
				t.Fatalf("reply %q, stored %q; want the unstaged note and only the note stored", reply, stored)
			}
		})
	}
}
