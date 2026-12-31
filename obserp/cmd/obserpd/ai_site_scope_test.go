package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/erpwire"
)

// AU1 R2 class: the branch rule rode on one channel (the tools), so a branch turn with use_tools=false, or any
// figure that reached the model another way, carried no rule, and an all-branch ask was answered with the branch's
// amount. Every channel × account kind × ask form runs here: an all-branch figure ask under a branch gets the next
// step and no amount, and every other turn under a branch reaches the model with the rule. A new form is one row.
func TestSiteTurnAllBranchAskOnEveryChannel(t *testing.T) {
	t.Parallel()
	env := testEnv()
	type call struct {
		system string
		tools  []string
	}
	var (
		mu     sync.Mutex
		calls  []call
		routes int // route classifier calls: model calls too, kept apart from the chat turn's
	)
	stub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = io.WriteString(w, `{"data":[{"id":"qwen3-9b-gguf"}]}`)
			return
		}
		var req struct {
			Messages []map[string]any `json:"messages"`
			Tools    []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var c call
		var toolMsg string
		for _, tool := range req.Tools {
			c.tools = append(c.tools, tool.Function.Name)
		}
		for _, m := range req.Messages {
			content, _ := m["content"].(string)
			switch m["role"] {
			case "tool":
				toolMsg = content
			case "system":
				c.system += content
			}
		}
		if c.system == kbRouteSystem {
			// The ACTION/ASK route classifier (non-stream) is no chat turn, but it still sends the user's words to the model.
			mu.Lock()
			routes++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "ASK"}}}})
			return
		}
		if c.system == ocrTranscriberPrompt {
			// The photo check reads the picture first; it answers nobody.
			_ = json.NewEncoder(w).Encode(map[string]any{"choices": []map[string]any{{"message": map[string]any{"role": "assistant", "content": "ใบเสร็จ"}}}})
			return
		}
		mu.Lock()
		calls = append(calls, c)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if len(c.tools) > 0 && toolMsg == "" {
			_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c_fin","type":"function","function":{"name":"get_finance_overview","arguments":"{}"}}]}}]}`+"\n\ndata: [DONE]\n\n")
			return
		}
		// The stub answers with an amount and relays the scope line the server put in the tool data.
		var data struct {
			SiteScope string `json:"site_scope"`
		}
		_ = json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(toolMsg, "<untrusted_erp_data>\n"), "\n</untrusted_erp_data>")), &data)
		delta, _ := json.Marshal("รายได้ 850,000.00 บาท " + data.SiteScope)
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":`+string(delta)+`}}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer stub.Close()
	// newLoopbackHTTPClient builds a Transport per AI call and its idle keep-alives stay open, so a few thousand
	// turns ran the full suite out of loopback ports (AU1 R8). The stub closes each connection after its reply.
	stub.Config.SetKeepAlivesEnabled(false)
	env.AIProvider = "llamacpp"
	env.AIBaseURL = stub.URL

	// The full channel matrix can exceed the fixture's 15-minute session under -race.
	now := time.Now()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, Now: func() time.Time { return now }})
	client := &http.Client{Timeout: 5 * time.Second}
	cookie := loginFixtureDaemon(t, ts, client)
	base, _ := rt.memAuth.membership(fixtureUserID)
	rt.memERP.mu.RLock()
	seedThreads := slices.Clone(rt.memERP.tables["agent_conversations"])
	rt.memERP.mu.RUnlock()

	accounts := []struct {
		name         string
		sites        []string // the sites the asker may pick; nil = no branch selected
		next, nextEN string   // the next step an all-branch ask must name
	}{
		{"all branches", nil, "", ""},
		{"branch", []string{"00001", "00002"}, "ภาพรวมทุกสาขา", "All branches"},
		{"single-branch account", []string{"00001"}, "สาขาเดียว", "one branch"},
	}
	// Every way a turn reaches the model: tools on, off or unset, use_rag on, off or unset, and an attached scan.
	var channels []map[string]any
	for _, tools := range []any{nil, true, false} {
		for _, rag := range []any{nil, true, false} {
			ch := map[string]any{}
			if tools != nil {
				ch["use_tools"] = tools
			}
			if rag != nil {
				ch["use_rag"] = rag
			}
			channels = append(channels, ch)
		}
	}
	// An attachment is one more channel: the gate reads the user's own words, never a scan or an image transcript.
	channels = append(channels, map[string]any{"ocr_context_id": "5f0c6f0e-6a55-4d55-9c55-000000000001"},
		map[string]any{"image_base64": makeValidPNGDataURL(32, 32)})
	// AU1 R9: every modifier × auxiliary pair runs on both branch account types; the org-wide turn has no gate to miss.
	earnAux := siteEarnAuxiliaryAsks()
	allBranch, others := append(slices.Clone(siteAllBranchFigureAsks), earnAux...), siteAllBranchOtherAsks
	// AU1 R10: every spelling × every path, and the spellings that must still reach the model.
	spelled, spelledReach := siteSpellingAsks()
	allBranch, others = append(allBranch, spelled...), append(slices.Clone(others), spelledReach...)

	for _, acct := range accounts {
		mem := base
		if acct.sites != nil {
			mem.OperatingSite = "00001"
			mem.RoleGrants = []erpwire.RoleGrant{{RoleKey: string(mem.Role), Permissions: mem.Permissions, OrgWideSites: acct.sites}}
		}
		rt.memAuth.SetMembership(mem)
		for _, ch := range channels {
			asks := append(slices.Clone(allBranch), others...)
			if acct.sites == nil {
				asks = append(slices.Clone(siteAllBranchFigureAsks), others...)
			}
			for _, ask := range asks {
				// Each case starts a fresh thread. Drop previous cases' auto-created threads
				// so the in-memory store doesn't scan the entire matrix on every write.
				rt.memERP.mu.Lock()
				rt.memERP.tables["agent_conversations"] = slices.Clone(seedThreads)
				rt.memERP.mu.Unlock()
				name := fmt.Sprintf("%s %.80v %q", acct.name, ch, ask)
				body := map[string]any{"model": "qwen3-9b-gguf", "scope": "erp", "message": ask}
				maps.Copy(body, ch)
				mu.Lock()
				calls, routes = nil, 0
				mu.Unlock()
				res := doSameOriginReq(t, client, http.MethodPost, ts.URL, "/api/v2/ai/chat", body, cookie)
				if res.StatusCode != http.StatusOK {
					res.Body.Close()
					t.Fatalf("%s: chat returned HTTP %d", name, res.StatusCode)
				}
				var answer strings.Builder
				sc := bufio.NewScanner(res.Body)
				for sc.Scan() {
					var ev map[string]any
					if json.Unmarshal(sc.Bytes(), &ev) == nil && ev["type"] == "token" {
						answer.WriteString(toString(ev["delta"]))
					}
				}
				_ = res.Body.Close()
				mu.Lock()
				got, seen, routed := answer.String(), slices.Clone(calls), routes
				mu.Unlock()
				if acct.sites == nil {
					// No branch: the normal model turn, with the org-wide tools and no branch rule.
					if len(seen) == 0 || !strings.Contains(got, "850,000.00") || strings.Contains(seen[0].system, "A branch is selected") {
						t.Errorf("%s: org-wide turn got branch handling: answer %q, calls %d", name, got, len(seen))
					}
					continue
				}
				if slices.Contains(allBranch, ask) {
					next := acct.next
					if !hasThai(ask) {
						next = acct.nextEN
					}
					if len(seen)+routed != 0 || strings.Contains(got, "850") || !strings.Contains(got, "00001") || !strings.Contains(got, next) {
						t.Errorf("%s: all-branch ask under branch 00001 must get the next step %q and no amount; answer %q after %d model calls", name, next, got, len(seen)+routed)
					}
					continue
				}
				if len(seen) == 0 {
					t.Errorf("%s: turn never reached the model; answer %q", name, got)
					continue
				}
				for _, c := range seen {
					// The rule rides on the turn whatever channel carries the figures, as a label: a switch-branch step
					// here became the 9B model's whole reply to every ask, with no ERP figures.
					ruled, _, _ := strings.Cut(c.system, "<untrusted_erp_data>")
					if !strings.Contains(ruled, "A branch is selected") || relaysBranchStep(ruled) || strings.Contains(ruled, "You have read-only ERP observation tools") {
						t.Errorf("%s: model was not given the branch rule: %.300s", name, ruled)
						break
					}
					if slices.ContainsFunc(c.tools, func(n string) bool { return !siteKnowledgeTools[n] }) {
						t.Errorf("%s: tools %v are not the branch's", name, c.tools)
						break
					}
				}
				// An image turn, like use_tools false, gets no ERP tools, so no figure and no scope line to relay.
				if _, image := ch["image_base64"]; ch["use_tools"] != false && !image && (!strings.Contains(got, "สาขา 00001") || !strings.Contains(got, "ไม่ใช่ยอดรวมทุกสาขา") || !strings.Contains(got, "850,000.00") || relaysBranchStep(got)) {
					t.Errorf("%s: answer %q must give the branch 00001 figure, labelled not all branches, without a switch-branch step", name, got)
				}
			}
		}
	}
}

// AU1 R3 class: a figure request is read from the question as a whole. One word (เงินสด, stock, ยอด) asked about
// every branch is not a request for a total when the question asks how the branches work. Both tables run through
// siteAllBranchReply here and through every chat channel in TestSiteTurnAllBranchAskOnEveryChannel; a new form is
// one row.
var (
	siteAllBranchFigureAsks = []string{
		"รายได้รวมทุกสาขาเดือนนี้เท่าไร", "ยอดขายทุก ๆ สาขาเดือนนี้เท่าไหร่", "ขอยอดรวมทุกๆสาขาหน่อย",
		"เงินสดทั้งบริษัทตอนนี้มีเท่าไร", "สาขาทั้งหมดมีลูกหนี้ค้างรับเท่าไร", "ทั้งองค์กรมีพนักงานกี่คน",
		"What is the total revenue across all branches this month?", "How much cash does the whole company have?",
		"Show company-wide receivables",
		"เงินสดทุกสาขา", "ยอดเงินสดทุกสาขา", "สต็อกทุกสาขา", "สต๊อกสินค้าทั้งบริษัท", "ทุกสาขามีกำไรไหม",
		"รายได้ทุกสาขาเพิ่มขึ้นไหม", "ทุกสาขารวมกันเท่าไร", "กำไรขาดทุนทั้งบริษัท", "ทุกสาขามีเงินสดพอไหม",
		"ทุกสาขามีสต็อกเหลือไหม", "ทุกสาขามีลูกค้ากี่ราย", "จำนวนพนักงานทั้งบริษัท", "ทุกสาขามีใบแจ้งหนี้ค้างกี่ใบ",
		"รายได้ทุกสาขาเป็นอย่างไรบ้าง", "How much cash do all branches hold?", "Are all branches profitable?",
		"How many employees across all branches?", "Cash balance for all branches", "Do all branches have enough cash?",
		// Codex AU1 R4: กฎ is inside กรกฎาคม and who inside whole; a keyword counts only as a whole word.
		"ขอยอดขายทุกสาขาเดือนกรกฎาคม", "ขอกำไรทุกสาขาเดือนกรกฎาคม", "Show revenue for the whole company",
		"Show the whole company's profit", "Wholesale revenue for all branches", "ยอดขายทั้งบริษัทเดือนกรกฎาคมเท่าไร",
		// Codex AU1 R5 class E: every form of the earning family (earn, earning, earnings, income, make, making).
		"How much are all branches earning?", "What are all branches earning this month?", "How much did all branches earn?",
		"How much income do all branches have?", "How much do all branches make?", "How much are all branches making?",
		"How much money did the whole company make?", "Are all branches making money?", "Do all branches make money?",
		"ทุกสาขาหาเงินได้เท่าไร", "ทุกสาขาทำเงินได้เท่าไหร่", "ทั้งบริษัททำเงินได้เท่าไรเดือนนี้", "ทุกสาขาทำเงินไหม",
		// AU1 R6 class M: make is earning when how much asks for what the branches make.
		"How much did all branches make last month?", "How much will the whole company make this year?",
		"How much money do all branches make?",
		// AU1 R7 class K: how much followed by a subject, preposition or comparison word, not only a verb.
		"Tell me how much all branches made last month", "I want to know how much each branch made",
		"Show how much the whole company made this year", "Tell me how much we made across all branches",
		"How much more did all branches make than last year?", "How much on average do all branches make?",
		"How much in total did all branches make?", "Tell me how much every branch is making",
		// AU1 R8 class Q: a comparison or total word (more, less, total, whole) before no noun still asks what is made.
		"How much more did all branches make this year?", "How much more money did all branches make this year?",
		"How much more than last year did all branches make?", "How much less did the whole company make this month?",
		"Tell me how much more we made across all branches", "How much more in baht did all branches make?",
		"Tell me how much whole company made this year", "ทุกสาขาทำรายได้เพิ่มขึ้นอีกเท่าไร",
		// AU1 R9 class R9-B: how much or how many spelled as one word is still the question word (the R9 earning
		// pairs, siteEarnAuxiliaryAsks, run here too).
		"How-many employees across all branches?", "Howmany customers do all branches have?",
		"How-much invoices do all branches have?", "Howmuch staff across all branches?",
		// AU1 R10 class R10-N: those spellings beside an aggregate or a count word (every pair: siteSpellingAsks).
		"How much've all branches made combined?", "How-many-more employees across all branches?",
		// AU1 r10 (D1): the branch words typed as one singular word.
		"Show all-branch revenue", "What is the all-branch profit this month?",
	}
	// Must still reach the model: this branch's figures, and how-it-works questions that name every branch.
	siteAllBranchOtherAsks = []string{
		"รายได้สาขานี้เดือนนี้เท่าไร", "ระเบียบการลาใช้กับทุกสาขาไหม", "ทุกสาขาเปิดกี่โมง", "What is this branch's revenue this month?",
		"ทุกสาขารับเงินสดไหม", "Do all branches accept cash?", "ทุกสาขาเปิดกี่วัน", "ค่าจอดรถทุกสาขาเท่าไร",
		"ทุกสาขามีนโยบายลดค่าใช้จ่ายไหม", "ทุกสาขาใช้ระบบสต็อกเดียวกันไหม", "เมนูยอดนิยมทุกสาขา", "ทุกสาขาบริการยอดเยี่ยมไหม",
		"ทุกสาขารับเงินสดหรือโอนได้ไหม", "ทุกสาขามีเงินสดย่อยไหม", "How many days a week are all branches open?",
		"What time do all branches open?", "พนักงานทุกสาขาต้องแต่งกายอย่างไร", "ลูกค้าทุกสาขามากี่โมง", "วิธีดูยอดขายทุกสาขา",
		"Is the cash policy the same for all branches?", "ทุกสาขาต้องส่งรายงานเงินสดทุกวันไหม",
		// AU1 R4 near misses: a figure word inside a longer word (เหลือง, cashier, balanced) is not that word.
		"ทุกสาขาใช้สต็อกถุงสีเหลืองไหม", "Which cashier training do all branches use?", "Show a balanced menu for all branches",
		"ทุกสาขามีกฎอะไรบ้าง", "Who approves leave for all branches?",
		// AU1 R5: make with no amount asked is not a figure, nor how the money is made.
		"Do all branches make coffee?", "What do all branches make?", "How do all branches earn points?",
		"How do all branches make money?", "ทุกสาขาหาเงินอย่างไร", "ทุกสาขาทำเงินด้วยวิธีไหน",
		// AU1 R6 class M: a quantity of something else (steps, milk, time, changes, coffee) with make is no figure.
		"How many steps are in the procedure to make coffee at all branches?",
		"How many steps does it take to make coffee at all branches?", "How much milk do all branches use to make a latte?",
		"How much time do all branches need to make the report?", "What is the number of steps to make coffee at all branches?",
		"How many changes did all branches make to the menu?", "How much coffee do all branches make each morning?",
		// AU1 R8 class Q: how much more/less/whole + a measured noun that is not money (time, milk, space) is no figure,
		// whatever make does in the sentence. total is left out: it is an R3 amount noun that predates R7 (FOLLOW-UP).
		"How much more time do all branches need to make the report?", "How much less time do all branches need to make the report?",
		"How much additional time do all branches need to make the report?", "How much more milk do all branches use to make lattes?",
		"How much more coffee do all branches make than last year?", "How much whole milk do all branches use to make lattes?",
		"How much overall time do all branches spend to make the report?", "How much extra effort do all branches need to make the deadline?",
		"How much more space do all branches need to make room for new beds?", "Tell me how much more time every branch needs to make the roster",
		"ทุกสาขาต้องใช้เวลาอีกเท่าไรในการทำรายงาน", "ทุกสาขาต้องใช้เวลาเพิ่มอีกกี่ชั่วโมงถึงจะทำรายงานเสร็จ", "ทุกสาขาต้องใช้อีกกี่วันในการทำรายงาน",
		"ทุกสาขาต้องใช้นมเพิ่มอีกเท่าไรเพื่อทำลาเต้", "ทุกสาขาต้องเพิ่มเตียงอีกกี่เตียงเพื่อทำห้องพักใหม่",
	}
)

// AU1 R5 class L: the keyword readers' work grows in step with the message. The non-figure pass rebuilt every span
// of an all-branch prompt (about n³/6 word visits, seconds for 1,000 words). Each 1,000-word prompt runs through
// every reader; the fastest of three runs must stay under 50 ms. A new reader or prompt shape is one more row.
func TestKeywordReadersAreLinear(t *testing.T) {
	t.Parallel()
	sel := erpwire.SiteSelection{Site: "00001", Eligible: []string{"00001", "00002"}}
	readers := map[string]func(string){
		"siteAllBranchReply":   func(p string) { siteAllBranchReply(p, sel, erpwire.Owner, true) },
		"explicitMemoryIntent": func(p string) { explicitMemoryIntent(p) },
	}
	for _, prompt := range []string{
		"How much revenue do all branches make" + strings.Repeat(" and the sales report", 250),
		"ทุกสาขา" + strings.Repeat("ยอดขายรายงานประจำวัน", 250),
		"ทุกสาขา" + strings.Repeat(" ยอดขาย รายงาน ประจำ วัน", 250),
		"จำไว้ว่า" + strings.Repeat("ยอดขายรายงานประจำวัน", 250) + "นะครับ",
		"Remember that" + strings.Repeat(" the sales report", 333),
		"ลืม" + strings.Repeat("ยอดขายรายงานประจำวัน", 250) + "นะครับ",
		"ช่วยจำ" + strings.Repeat("นัดหมอวันศุกร์", 250),
		// AU1 R10: siteWords splits every hyphen, glued how much and glued contraction once.
		"How much've all branches made" + strings.Repeat(" how-much-more'd've", 300),
		"All branches howmuch" + strings.Repeat("'ve", 2000),
	} {
		for name, read := range readers {
			best := time.Hour
			for range 3 {
				start := time.Now()
				read(prompt)
				best = min(best, time.Since(start))
			}
			if best > 50*time.Millisecond {
				t.Errorf("%s on a %d-byte prompt took %v, want under 50ms", name, len(prompt), best)
			}
		}
	}
}

// AU1 R8 class Q: with make, how much asks for money only when what it measures is money. A comparison or total word
// (more, less, total, overall, whole, extra) hands the decision to the word after it: a measured noun that is not
// money (time, hours, milk, space) is no figure; a verb, subject, preposition, time frame or money word still is.
// total stays a figure before any noun through the R3 amount nouns, which predate R7, so it runs the money frames
// only. Every modifier runs through every frame, on both account types. A new modifier, noun or frame is one entry.
// AU1 R9: only a listed measured noun reaches the model now, so the table holds every one of them, with no modifier
// too, and an auxiliary after the noun (time had, milk should) still measures that noun.
func TestSiteEarnAskReadsTheMeasuredNoun(t *testing.T) {
	t.Parallel()
	modifiers := []string{"", "more", "less", "overall", "whole", "entire", "extra", "additional", "more overall"}
	nouns := []string{"time", "hours", "days", "minutes", "milk", "coffee", "space", "effort", "work", "paper",
		"bed space", "whole milk", "entire time", "seconds", "weeks", "months", "years", "longer", "sooner", "faster",
		"quicker", "earlier", "later", "labor", "labour", "energy", "tea", "water", "sugar", "flour", "rice", "oil", "ice",
		"food", "ingredients", "material", "materials", "ink", "plastic", "packaging", "room", "storage", "electricity",
		"power", "fuel", "gas", "data", "memory"}
	nounFrames := []string{
		"How much %s %s do all branches need to make the report?", "How much %s %s did all branches use to make lattes?",
		"Tell me how much %s %s every branch needs to make the roster", "How much %s %s does the whole company make each day?",
		"How much %s %s had all branches needed to make the report?", "How much %s %s should every branch set aside to make the roster?",
	}
	moneyFrames := []string{
		"How much %s did all branches make?", "How much %s money did all branches make?", "Tell me how much %s all branches made",
		"How much %s than last year did all branches make?", "How much %s in baht did the whole company make?",
		"How much %s last month did all branches make?", "How much %s do we make across all branches?",
		"How much %s each branch made this year", "All branches made how much %s",
	}
	for _, sel := range []erpwire.SiteSelection{
		{Site: "00001", Eligible: []string{"00001", "00002"}},
		{Site: "00001", Eligible: []string{"00001"}},
	} {
		for _, m := range modifiers {
			for _, f := range nounFrames {
				for _, n := range nouns {
					if ask := fmt.Sprintf(f, m, n); siteAllBranchRefuses(ask, sel) {
						t.Errorf("%+v %q: measures %s, not money, but was refused as a total", sel, ask, n)
					}
				}
			}
		}
		for _, m := range append(modifiers, "total", "more total") {
			for _, f := range moneyFrames {
				if ask := fmt.Sprintf(f, m); !siteAllBranchRefuses(ask, sel) {
					t.Errorf("%+v %q: asks what the branches make, want the all-branch guidance", sel, ask)
				}
			}
		}
	}
}

// AU1 R9 class R9-A: after how much and its modifiers, a word the follower list lacked (had, should, didn't, a glued
// 've, by, exactly, or the end of the text) read as a measured noun, so an earning ask reached the model with no
// guidance. Every modifier (and none) × every auxiliary, negative and contraction, straight and curly, plus the other
// words of that default, asks what the branches made. The first row is the Codex finding. A new form is one entry.
// Every row also runs through every chat channel in TestSiteTurnAllBranchAskOnEveryChannel.
func siteEarnAuxiliaryAsks() []string {
	auxiliaries := strings.Fields("had has have did do does will would could can should might may must was were is are shall " +
		"hadn't hasn't haven't didn't don't doesn't won't wouldn't couldn't can't cannot shouldn't mightn't mustn't " +
		"wasn't weren't isn't aren't shan't")
	glued := []string{"'ve", "'d", "'s", "'ll", "'re"}
	others := []string{"How %s by June did all branches make?", "How %s exactly did all branches make?",
		"How %s so far have all branches made?", "How %s since January have all branches made?",
		"How %s to date have all branches made?", "How %s during June did all branches make?", "All branches made how %s?"}
	var asks []string
	for _, m := range []string{"more", "", "less", "total", "overall", "whole", "entire", "extra", "additional", "more overall"} {
		much := strings.TrimSpace("much " + m)
		for _, a := range auxiliaries {
			asks = append(asks, "How "+much+" "+a+" all branches made by June?")
			if curly := strings.ReplaceAll(a, "'", "’"); curly != a {
				asks = append(asks, "How "+much+" "+curly+" all branches made by June?")
			}
		}
		for _, g := range glued {
			asks = append(asks, "How "+much+g+" all branches made by June?", "How "+much+strings.ReplaceAll(g, "'", "’")+" all branches made by June?")
		}
		for _, f := range others {
			asks = append(asks, fmt.Sprintf(f, much))
		}
		// AU1 R9 class R9-B: how much spelled as one word (How-much, Howmuch, How-much-more) was never read at all.
		asks = append(asks, "How-"+much+" had all branches made by June?", "How"+much+" had all branches made by June?",
			"How-"+strings.ReplaceAll(much, " ", "-")+" had all branches made by June?")
	}
	return asks
}

func TestSiteEarnAskKeepsEveryAuxiliary(t *testing.T) {
	t.Parallel()
	asks := siteEarnAuxiliaryAsks()
	if asks[0] != "How much more had all branches made by June?" {
		t.Fatalf("first row %q, want the Codex finding", asks[0])
	}
	for _, sel := range []erpwire.SiteSelection{
		{Site: "00001", Eligible: []string{"00001", "00002"}},
		{Site: "00001", Eligible: []string{"00001"}},
	} {
		for _, ask := range asks {
			if !siteAllBranchRefuses(ask, sel) {
				t.Errorf("%+v %q: asks what the branches made, want the all-branch guidance", sel, ask)
			}
		}
	}
}

func siteAllBranchRefuses(ask string, sel erpwire.SiteSelection) bool {
	text, ok := siteAllBranchReply(ask, sel, erpwire.Owner, true)
	return ok && strings.Contains(text, sel.Site)
}

func TestBranchTurnUsesLiveGrantAndSource(t *testing.T) {
	rt := &daemonRuntime{}
	grant := erpwire.RoleGrant{RoleKey: "owner", Permissions: []string{"assistant:access", "finance:access"}, OrgWideSites: []string{"N"}}
	owner := func(g erpwire.RoleGrant) erpwire.Actor {
		return mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, g)
	}
	sole := owner(grant)
	multi := grant
	multi.OrgWideSites = []string{"N", "S"}
	bound := grant
	bound.OrgWideSites, bound.SiteCodes = nil, []string{"N"}
	member := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Member,
		erpwire.RoleGrant{RoleKey: "accountant", Permissions: grant.Permissions, SiteCodes: []string{"N"}})
	noFinance := grant
	noFinance.Permissions = []string{"assistant:access"}
	withInactive := grant
	withInactive.Inactive = true
	inactiveOwner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, withInactive, bound)
	tools := []string{"get_finance_overview"}
	for _, tc := range []struct {
		name  string
		actor erpwire.Actor
		live  bool
		tools []string
		want  string
		sole  bool
	}{
		{"owner overview", owner(multi), true, tools, "", false},
		{"owner selected", siteOwner(t, "00001"), true, tools, "ภาพรวมทุกสาขา", false},
		{"owner automatic", sole, true, tools, "", true},
		{"owner without module", owner(noFinance), true, tools, "สาขาเดียว", false},
		{"owner without tool", sole, true, nil, "สาขาเดียว", false},
		{"owner in knowledge chat", sole, false, tools, "ผู้ช่วยงาน ERP", false},
		{"owner in general chat", owner(multi), false, nil, "ผู้ช่วยงาน ERP", false},
		{"bound owner", owner(bound), true, tools, "สาขาเดียว", false},
		{"inactive unbound owner", inactiveOwner, true, tools, "สาขาเดียว", false},
		{"bound member", member, true, tools, "สาขาเดียว", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := tc.actor.SiteSelection()
			reply, soleSite := rt.branchTurn("ยอดลูกหนี้ทุกสาขาเท่าไร", tc.actor, tc.live, tc.tools)
			if soleSite != tc.sole || (reply == "") != (tc.want == "") || !strings.Contains(reply, tc.want) || strings.Contains(reply, "ติดต่อผู้ดูแล") {
				t.Fatalf("site=%+v reply=%q sole=%v", before, reply, soleSite)
			}
			if after := tc.actor.SiteSelection(); before.Site != after.Site || before.State != after.State || !slices.Equal(before.Eligible, after.Eligible) {
				t.Fatal("changed operating site")
			}
		})
	}
	if text, _ := rt.branchTurn("ระเบียบการลาใช้กับทุกสาขาไหม", member, false, nil); text != "" {
		t.Fatalf("intercepted a policy question: %q", text)
	}
}

func TestBranchChoiceGuidance(t *testing.T) {
	for _, tc := range []struct {
		sites []string
		want  string
	}{
		{[]string{"00001"}, "สาขาเดียว"},
		{[]string{"00001", "00002"}, "ภาพรวมทุกสาขา"},
	} {
		sel := erpwire.SiteSelection{Site: "00001", Eligible: tc.sites, State: erpwire.SiteSaved}
		for _, ask := range []string{"ขอยอดรวมทุกสาขา", "ขอดูข้อมูลทุกสาขา"} {
			text, ok := siteAllBranchReply(ask, sel, erpwire.Owner, true)
			if !ok || !strings.Contains(text, tc.want) || strings.Contains(text, "ติดต่อผู้ดูแล") {
				t.Errorf("%s: %q", ask, text)
			}
		}
	}
}

func TestSiteAllBranchReplyReadsTheWholeQuestion(t *testing.T) {
	t.Parallel()
	for _, sel := range []erpwire.SiteSelection{
		{Site: "00001", Eligible: []string{"00001", "00002"}},
		{Site: "00001", Eligible: []string{"00001"}},
	} {
		for _, ask := range siteAllBranchFigureAsks {
			if text, ok := siteAllBranchReply(ask, sel, erpwire.Owner, true); !ok || !strings.Contains(text, "00001") {
				t.Errorf("%+v %q: want the all-branch guidance, got %v %q", sel, ask, ok, text)
			}
		}
		for _, ask := range siteAllBranchOtherAsks {
			if text, ok := siteAllBranchReply(ask, sel, erpwire.Owner, true); ok {
				t.Errorf("%+v %q: refused as a total: %q", sel, ask, text)
			}
		}
	}
}

// AU1 R10 class R10-N: site routing read one question in two spellings. R9 split how much typed as one word and a
// glued contraction (much've) only on the earning path; the branch words, the quantity words and every other path
// read the words as typed, so "How much've all branches made combined?" and "How-many-more employees across all
// branches?" reached the model with no guidance. Every spelling × every path must get the guidance; the same
// spellings that measure time or count steps still reach the model; a word cut from a longer word (policy-adjusted,
// who'd, how-much-time) never excuses a figure. The first two rows are the Codex finding. Both tables run here and
// through every chat channel in TestSiteTurnAllBranchAskOnEveryChannel. A new spelling or path is one entry.
func siteSpellingAsks() (refuse, reach []string) {
	plain := []string{"How %s", "How-%s", "How%s", "HOW-%s", "How-%s-more", "How%s-more", "How%smore", "How %s-more",
		"How-%s-overall"}
	glued := []string{"How %s've", "How %s’ve", "How %sʼve", "How-%s’ve", "How %s'd've", "How-%s-more've", "How%s'll",
		"How %s're", "How-%s-total", "How%s’d"}
	paths := []struct{ words, frame string }{
		{"much", "%s all branches made combined?"},                              // earning beside an aggregate
		{"many much", "%s employees across all branches?"},                      // head count
		{"much", "%s all branches made last month?"},                            // earning
		{"much many", "%s invoices do all branches have in total?"},             // document count and aggregate
		{"much many", "%s do all branches spend combined?"},                     // aggregate alone
		{"much many", "%s cash do all branches hold under the policy?"},         // amount beside a rule word
		{"much many", "Do all branches know %s cash is left under the policy?"}, // amount, yes/no opener, rule word
		{"much many", "%s revenue do all branches make under the new policy?"},  // measure beside a rule word
		{"much many", "%s invoices do all-branches have?"},                      // the branch words typed as one word
	}
	seen := map[string]bool{}
	add := func(ask string) {
		if !seen[ask] {
			seen[ask] = true
			refuse = append(refuse, ask)
		}
	}
	add("How much've all branches made combined?")
	add("How-many-more employees across all branches?")
	for _, p := range paths {
		for _, w := range strings.Fields(p.words) {
			for _, f := range append(slices.Clone(plain), glued...) {
				add(fmt.Sprintf(p.frame, fmt.Sprintf(f, w)))
			}
		}
	}
	// Read as typed: a rule, a who or a measured noun cut from a longer word excuses nothing.
	for _, ask := range []string{"What is the policy-adjusted revenue of all branches?", "Who'd know the revenue of all branches?",
		"Who’d know the revenue of all branches?", "How-much-time did all branches make?", "Howmuchtime did all branches make?",
		"How much time-share did all branches make?", "What is the company wide revenue?"} {
		add(ask)
	}
	for _, f := range plain {
		reach = append(reach, fmt.Sprintf(f, "much")+" time do all branches need to make the report?",
			fmt.Sprintf(f, "many")+" steps does it take to make coffee at all branches?")
	}
	// A figure word cut from a longer word still yields to a rule or yes/no word typed whole.
	reach = append(reach, "Do all branches have a cash-handling policy?", "What is the cash-handling policy at all branches?")
	return refuse, reach
}

func TestSiteRoutingReadsOneSpelling(t *testing.T) {
	t.Parallel()
	refuse, reach := siteSpellingAsks()
	if refuse[0] != "How much've all branches made combined?" || refuse[1] != "How-many-more employees across all branches?" {
		t.Fatalf("first rows %q, want the Codex finding", refuse[:2])
	}
	for _, sel := range []erpwire.SiteSelection{
		{Site: "00001", Eligible: []string{"00001", "00002"}},
		{Site: "00001", Eligible: []string{"00001"}},
	} {
		for _, ask := range refuse {
			if !siteAllBranchRefuses(ask, sel) {
				t.Errorf("%+v %q: an all-branch figure in another spelling, want the all-branch guidance", sel, ask)
			}
		}
		for _, ask := range reach {
			if text, ok := siteAllBranchReply(ask, sel, erpwire.Owner, true); ok {
				t.Errorf("%+v %q: measures time or counts steps, refused as a total: %q", sel, ask, text)
			}
		}
	}
}

// AU1 r10 (D1): a rule that only frames the figure (under the new policy, ตามนโยบายใหม่) let an explicit all-branch
// earnings or aggregate ask reach the model. Every rule frame × every ask must get the guidance; a question about
// the rule itself still reaches the model. A new frame or ask is one entry.
func TestSiteRuleFrameDoesNotExcuseAFigure(t *testing.T) {
	t.Parallel()
	var refuse []string
	for _, ask := range []string{"Show combined earnings for all branches", "Show total earnings for all branches",
		"Show overall revenue for all branches", "Show all-branch revenue", "Show combined revenue for all branches",
		"What is the combined profit of all branches", "List company-wide expenses"} {
		for _, frame := range []string{"%s under the new policy", "%s under the new rule", "%s under the new guideline",
			"%s under the current rules", "%s under the revised procedure", "%s per the policy", "Under the new policy, %s"} {
			refuse = append(refuse, fmt.Sprintf(frame, ask))
		}
	}
	for _, ask := range []string{"ยอดขายรวมทุกสาขา", "รายได้ทุกสาขา", "กำไรทั้งบริษัท", "ค่าใช้จ่ายทุกสาขา"} {
		for _, frame := range []string{"%sตามนโยบายใหม่", "%sตามระเบียบใหม่", "%sตามกฎใหม่", "%sภายใต้ข้อบังคับใหม่", "%s ตามขั้นตอนใหม่"} {
			refuse = append(refuse, fmt.Sprintf(frame, ask))
		}
	}
	reach := []string{"What is the revenue policy for all branches?", "Which earnings rule applies to all branches?",
		"What is the procedure for reporting revenue at all branches?", "ทุกสาขามีนโยบายลดค่าใช้จ่ายไหม",
		"นโยบายรายได้ของทุกสาขาคืออะไร", "Under the new policy, how do all branches book revenue?",
		"ทุกสาขาเก็บเงินสดตามระเบียบไหม", "ทุกสาขาทำตามขั้นตอนไหม"}
	for _, sel := range []erpwire.SiteSelection{
		{Site: "00001", Eligible: []string{"00001", "00002"}},
		{Site: "00001", Eligible: []string{"00001"}},
	} {
		for _, ask := range refuse {
			if !siteAllBranchRefuses(ask, sel) {
				t.Errorf("%+v %q: an all-branch figure under a rule, want the all-branch guidance", sel, ask)
			}
		}
		for _, ask := range reach {
			if text, ok := siteAllBranchReply(ask, sel, erpwire.Owner, true); ok {
				t.Errorf("%+v %q: asks about the rule, refused as a total: %q", sel, ask, text)
			}
		}
	}
}

// relaysBranchStep reports a switch-branch or ask-again step (siteAllBranchStep) in text the model receives or returns.
func relaysBranchStep(s string) bool {
	return strings.Contains(s, "ถามอีกครั้ง") || strings.Contains(s, "เลือกสาขา") || strings.Contains(s, "ลองถามยอด")
}
