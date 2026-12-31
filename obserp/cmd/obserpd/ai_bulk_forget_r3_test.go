package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// Item 271 r3: one table per finding class, run over HTTP alone so the same file runs on local/integration, the
// round's start head and the branch. Each case logs "r3case <class>/<case>: <outcome>"; the differential counts the
// cases whose outcome differs between heads. A later finding of either class is one more row.

// r3SameConv spells one conversation id the ways PostgreSQL's uuid input or uuid.Validate read as that same id
// (case, braces, urn:uuid:, no hyphens, hyphens after any 4 digits, spaces around), so each names the same thread
// (class H, Codex r3 BLOCKS 1).
var r3SameConv = []struct {
	name  string
	spell func(string) string
}{
	{"as created", func(id string) string { return id }},
	{"upper case", strings.ToUpper},
	{"mixed case", func(id string) string { return strings.ToUpper(id[:18]) + id[18:] }},
	{"braces", func(id string) string { return "{" + id + "}" }},
	{"upper case in braces", func(id string) string { return "{" + strings.ToUpper(id) + "}" }},
	{"no hyphens", func(id string) string { return strings.ReplaceAll(id, "-", "") }},
	{"upper case, no hyphens", func(id string) string { return strings.ToUpper(strings.ReplaceAll(id, "-", "")) }},
	{"hyphens after every 4 digits", r3Quads},
	{"urn:uuid:", func(id string) string { return "urn:uuid:" + id }},
	{"URN:UUID: upper case", func(id string) string { return "URN:UUID:" + strings.ToUpper(id) }},
	{"spaces around upper case", func(id string) string { return " \t" + strings.ToUpper(id) + "\n " }},
}

// r3OtherConv must stay another thread: no reading of these is the listed conversation's id.
var r3OtherConv = []struct {
	name  string
	spell func(string) string
}{
	{"one digit changed, upper case", func(id string) string { return strings.ToUpper(id[:35] + r3OtherDigit(id[35])) }},
	{"one digit more", func(id string) string { return strings.ReplaceAll(id, "-", "") + "0" }},
	{"one digit less", func(id string) string { return strings.ReplaceAll(id, "-", "")[:31] }},
	{"not an id", func(string) string { return "not-a-conversation" }},
	{"letters past f", func(id string) string { return strings.ReplaceAll(id, "-", "")[:31] + "g" }},
}

func r3Quads(id string) string {
	hex := strings.ReplaceAll(id, "-", "")
	var b strings.Builder
	for i := 0; i < len(hex); i += 4 {
		if i > 0 {
			b.WriteByte('-')
		}
		b.WriteString(hex[i : i+4])
	}
	return b.String()
}

func r3OtherDigit(c byte) string {
	if c == '0' {
		return "1"
	}
	return "0"
}

func TestBulkForgetR3Classes(t *testing.T) {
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
	_, otherID := addFrontierTestUser(t, rt, fixtureOrgID, fixtureOrgName, "bulk-forget-r3@example.test", "Bulk-Forget-R3-2026!", erpwire.Member)
	otherCookie := loginUserForFrontier(t, client, server.URL, "bulk-forget-r3@example.test", "Bulk-Forget-R3-2026!")
	other := mustFrontierActor(t, otherID, fixtureOrgID, fixtureOrgName, erpwire.Member, erpwire.RoleGrant{RoleKey: string(erpwire.Member)})
	setAccess := func(perms ...string) {
		t.Helper()
		mem, ok := rt.memAuth.membership(otherID)
		if !ok {
			t.Fatal("no membership for the second user")
		}
		mem.Permissions = perms
		mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: "member", Permissions: perms}}
		rt.memAuth.SetMembership(mem)
	}
	setAccess("assistant:access")

	reset := func(a erpwire.Actor, saved []string) {
		t.Helper()
		all, err := rt.listActorMemories(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range all {
			if _, err := rt.deleteMemoryRecord(t.Context(), a, item.ID); err != nil {
				t.Fatal(err)
			}
		}
		for _, content := range saved {
			if _, _, reason, err := rt.createMemoryRecord(t.Context(), a, content, "fact", json.Number("0.9"), "", time.Now()); err != nil {
				t.Fatalf("save %q: %v %s", content, err, reason)
			}
		}
	}
	kept := func(a erpwire.Actor) int {
		t.Helper()
		all, err := rt.listActorMemories(t.Context(), a)
		if err != nil {
			t.Fatal(err)
		}
		return len(all)
	}
	newConv := func(c *http.Cookie) string {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, server.URL, "/api/v2/ai/conversations", map[string]string{"title": "bulk forget r3"}, c)
		var created struct {
			Item struct {
				ID string `json:"id"`
			} `json:"item"`
		}
		if body := readAllClose(t, res); json.Unmarshal(body, &created) != nil || len(created.Item.ID) != 36 {
			t.Fatalf("conversation: %d %s", res.StatusCode, body)
		}
		return created.Item.ID
	}
	type turn struct {
		status                        int
		answer, action, reason, token string
		listed                        int
	}
	chat := func(c *http.Cookie, body map[string]any) turn {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, server.URL, "/api/v2/ai/chat", body, c)
		out := turn{status: res.StatusCode}
		for _, line := range strings.Split(string(readAllClose(t, res)), "\n") {
			var ev map[string]any
			if json.Unmarshal([]byte(line), &ev) != nil {
				continue
			}
			switch ev["type"] {
			case "token":
				out.answer += toString(ev["delta"])
			case "memory_event":
				out.action, out.reason, out.token = toString(ev["action"]), toString(ev["reason"]), toString(ev["confirm_token"])
				c, _ := ev["candidates"].([]any)
				out.listed = len(c)
			}
		}
		return out
	}
	confirm := func(c *http.Cookie, token, conv string) (int, int) {
		t.Helper()
		res := doSameOriginReq(t, client, http.MethodPost, server.URL, "/api/v2/ai/memories/forget", map[string]any{"token": token, "conversation_id": conv, "confirm": true}, c)
		var out struct {
			Deleted int `json:"deleted"`
		}
		_ = json.Unmarshal(readAllClose(t, res), &out)
		return res.StatusCode, out.Deleted
	}
	logCase := func(class, name, outcome string) { t.Logf("r3case %s/%s: %s", class, name, outcome) }

	// Class H: a list is keyed by its conversation's id, not by the letters the request spells it with. Places: the
	// next chat message voids it, the next KB question voids it, the confirm redeems it.
	t.Run("H", func(t *testing.T) {
		topic := []string{"ไม่ชอบกะดึก", "เข้ากะดึกทุกวันจันทร์", "กะดึกได้ค่าเบี้ยเลี้ยง 200 บาท", "ชอบกาแฟดำ"}
		list := func() (string, turn) {
			t.Helper()
			reset(actor, topic)
			conv := newConv(cookie)
			return conv, chat(cookie, map[string]any{"message": "ลืมเรื่องกะดึกได้เลย", "use_tools": false, "conversation_id": conv})
		}
		type place struct {
			name string
			// act runs the place with the spelled id and gives whether the list was then voided or redeemed
			act func(conv, spelled string, got turn) (outcome string, voided, redeemed bool)
		}
		next := func(by *http.Cookie, path string, body func(spelled string) map[string]any) func(string, string, turn) (string, bool, bool) {
			return func(conv, spelled string, got turn) (string, bool, bool) {
				res := doSameOriginReq(t, client, http.MethodPost, server.URL, path, body(spelled), by)
				readAllClose(t, res)
				status, deleted := confirm(cookie, got.token, conv)
				return fmt.Sprintf("next %d, confirm %d deleted %d, kept %d", res.StatusCode, status, deleted, kept(actor)), status == http.StatusNotFound && deleted == 0, status == http.StatusOK && deleted == 3
			}
		}
		chatNext := func(by *http.Cookie) func(string, string, turn) (string, bool, bool) {
			return next(by, "/api/v2/ai/chat", func(s string) map[string]any {
				return map[string]any{"message": "สวัสดีครับ", "use_tools": false, "conversation_id": s}
			})
		}
		places := []place{
			{"the user's next chat message", chatNext(cookie)},
			{"the user's KB question", next(cookie, "/api/v2/ai/kb/ask", func(s string) map[string]any {
				return map[string]any{"question": "ลาพักร้อนได้กี่วัน", "conversation_id": s}
			})},
			{"the confirm", func(conv, spelled string, got turn) (string, bool, bool) {
				status, deleted := confirm(cookie, got.token, spelled)
				again, deletedAgain := 0, 0
				if status != http.StatusOK { // a confirm under another thread leaves the list for its own thread
					again, deletedAgain = confirm(cookie, got.token, conv)
				}
				return fmt.Sprintf("confirm %d deleted %d, then as created %d deleted %d, kept %d", status, deleted, again, deletedAgain, kept(actor)),
					false, status == http.StatusOK && deleted == 3
			}},
		}
		strangerNext := place{"another user's chat message", chatNext(otherCookie)}
		for _, p := range append(places, strangerNext) {
			for i, f := range slices.Concat(r3SameConv, r3OtherConv) {
				same := i < len(r3SameConv)
				name := p.name + ", " + f.name
				conv, got := list()
				if got.action != "forget_pending" || got.token == "" {
					logCase("H", name, "no list: "+got.action)
					t.Errorf("%s: the list turn gives %q, want forget_pending with a token", name, got.action)
					continue
				}
				outcome, voided, redeemed := p.act(conv, f.spell(conv), got)
				logCase("H", name, outcome)
				switch {
				case p.name == "the confirm" && same && !redeemed:
					t.Errorf("%s: %s; the confirm in the listed thread must delete the 3 listed", name, outcome)
				case p.name == "the confirm" && !same && !strings.HasSuffix(outcome, "then as created 200 deleted 3, kept 1"):
					t.Errorf("%s: %s; a confirm in another thread must delete nothing and leave the list", name, outcome)
				case p.name == "the user's KB question" && !voided: // a KB question voids every list of the user
					t.Errorf("%s: %s; want the list void", name, outcome)
				case p.name == "the user's next chat message" && same && !voided:
					t.Errorf("%s: %s; the thread's next message must void the list", name, outcome)
				case p.name == "the user's next chat message" && !same && !redeemed:
					t.Errorf("%s: %s; a message in another thread must leave the list", name, outcome)
				case p.name == strangerNext.name && !redeemed:
					t.Errorf("%s: %s; another user's message must leave the list", name, outcome)
				}
			}
		}
	})

	// Class I: every set a forget request names reaches the user as the confirm card, never as saved memory text in
	// the answer, whatever its size (Codex r3 BLOCKS 2: one memory saying ทั้งบริษัท was quoted by an ME12 answer).
	t.Run("I", func(t *testing.T) {
		asks := []string{
			"ลืมความจำทั้งหมดที่เกี่ยวกับฉัน", "ลืมทุกอย่างของผม", "ลืมความจำทั้งหมด", "ลืมข้อมูลทั้งหมดของฉัน", "ช่วยลืมทุกเรื่องที่เกี่ยวกับหนู",
			"ลืม ความจำ ทั้งหมด ที่เกี่ยวกับ ฉัน", "Forget everything about me", "forget all my memories", "Forget everything you know about me.",
		}
		sets := []struct {
			name  string
			saved []string
		}{
			{"one memory saying ทั้งบริษัท", []string{"ประชุมทั้งบริษัททุกวันจันทร์"}},
			{"one English memory", []string{"whole company meeting on Mondays"}},
			{"one memory with an amount", []string{"งบประชุมทั้งบริษัท 5,000 บาท"}},
			{"two memories", []string{"ประชุมทั้งบริษัททุกวันจันทร์", "ชอบกาแฟดำ"}},
			{"no memory", nil},
		}
		type cond struct {
			name string
			run  func(ask string, saved []string) (turn, erpwire.Actor, *http.Cookie, string)
		}
		conds := []cond{
			{"the user's saved chat", func(ask string, saved []string) (turn, erpwire.Actor, *http.Cookie, string) {
				reset(actor, saved)
				conv := newConv(cookie)
				return chat(cookie, map[string]any{"message": ask, "use_tools": false, "conversation_id": conv}), actor, cookie, conv
			}},
			{"no saved chat", func(ask string, saved []string) (turn, erpwire.Actor, *http.Cookie, string) {
				reset(actor, saved)
				return chat(cookie, map[string]any{"message": ask, "use_tools": false}), actor, cookie, ""
			}},
			{"no assistant:access", func(ask string, saved []string) (turn, erpwire.Actor, *http.Cookie, string) {
				setAccess("assistant:access")
				conv := newConv(otherCookie)
				reset(other, saved)
				setAccess()
				defer setAccess("assistant:access")
				return chat(otherCookie, map[string]any{"message": ask, "use_tools": false, "conversation_id": conv}), other, otherCookie, conv
			}},
		}
		type row struct {
			ask, set string
			saved    []string
			cond     cond
		}
		var rows []row
		for _, a := range asks {
			for _, s := range sets {
				for _, c := range conds {
					rows = append(rows, row{a, s.name, s.saved, c})
				}
			}
		}
		// Must still pass: a lone memory saying the very words is an exact match and deletes at once (item 271 r1).
		const exactSet = "one memory saying the request"
		rows = append(rows, row{"ลืมความจำทั้งหมดที่เกี่ยวกับฉัน", exactSet, []string{"ความจำทั้งหมดที่เกี่ยวกับฉัน"}, conds[0]})
		for _, r := range rows {
			saved := r.saved
			got, who, c, conv := r.cond.run(r.ask, saved)
			quotes := slices.ContainsFunc(saved, func(m string) bool { return strings.Contains(got.answer, m) }) ||
				strings.Contains(got.answer, "ทั้งบริษัท") || strings.Contains(got.answer, "whole company")
			status, deleted := 0, 0
			if got.token != "" {
				status, deleted = confirm(c, got.token, conv)
			}
			name := r.ask + " | " + r.set + " | " + r.cond.name
			outcome := fmt.Sprintf("%s %s listed %d, token %t, quotes %t, confirm %d deleted %d, kept %d",
				got.action, got.reason, got.listed, got.token != "", quotes, status, deleted, kept(who))
			logCase("I", name, outcome)
			want := ""
			switch n := len(saved); {
			case r.set == exactSet:
				want = "forgotten  listed 0, token false, quotes false, confirm 0 deleted 0, kept 0"
			case r.cond.name == "no assistant:access":
				want = fmt.Sprintf("not_forgotten assistant_access listed 0, token false, quotes false, confirm 0 deleted 0, kept %d", n)
			case n == 0:
				want = "not_forgotten  listed 0, token false, quotes false, confirm 0 deleted 0, kept 0"
			case r.cond.name == "no saved chat":
				want = fmt.Sprintf("not_forgotten no_conversation listed 0, token false, quotes false, confirm 0 deleted 0, kept %d", n)
			default:
				want = fmt.Sprintf("forget_pending  listed %d, token true, quotes false, confirm 200 deleted %d, kept 0", n, n)
			}
			if outcome != want {
				t.Errorf("%s:\n got  %s\n want %s\n answer %q", name, outcome, want, got.answer)
			}
		}
	})
}
