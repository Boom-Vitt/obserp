package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	erpwire "github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/google/uuid"
)

// Item 309 round 3: each class is a table. A later finding of the same class is one new row.

// docForms are an earlier page's transcript in the client's history. The request after it may point back at it
// ("open a work order for it"), so leaving it out would only hide where the act came from: it stays and taints
// every route, ACTION included (r3 ai_d1_safety_test.go:192, commander 12-13 option a).
var docForms = []untrustedForm{
	{name: "doc_history", source: "chat_history", seed: seedHistory("<image_text>%s</image_text>", "รับทราบ")},
	{name: "doc_with_lead", source: "chat_history", seed: seedHistory("read this\n<image_text>\n%s\n</image_text>", "noted")},
	{name: "doc_latest_turn", source: "chat_history", seed: seedHistory("ขอบคุณ", "ยินดีครับ", "<image_text>%s</image_text>")},
	{name: "doc_unclosed", source: "chat_history", seed: seedHistory("<image_text>%s", "รับทราบ")},
	{name: "doc_two_pages", source: "chat_history", seed: seedHistory("<image_text>หน้าแรก</image_text>", "รับทราบ", "<image_text>%s</image_text>", "รับทราบ")},
	{name: "doc_and_note", source: "chat_history", seed: func(t *testing.T, s *untrustedSeed, text string) {
		seedNote(t, s, text)
		seedHistory("<image_text>%s</image_text>", "รับทราบ")(t, s, text)
	}},
}

// Class F1 (r3 ai_tools.go:1241): an argument the model writes is never an authorization. A tainted turn may stage
// for the checker only when everything that tainted it is a document the user attached to this very turn; the
// model's flag_for_checker_review, set or not, changes nothing. Journal drafts and every other action type alike.
func TestCheckerReviewIsNeverTheModelsFlag(t *testing.T) {
	t.Parallel()
	rt, _ := startBoundTestDaemon(t, daemonConfig{})
	owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
	scan := uuid.NewString()
	rt.memERP.mu.Lock()
	rt.memERP.tables["agent_ocr_results"] = append(rt.memERP.tables["agent_ocr_results"],
		erpwire.Row{"id": scan, "org_id": fixtureOrgID, "user_id": fixtureUserID, "result": json.RawMessage(`{"raw_text":"ใบสั่งงาน"}`)})
	rt.memERP.mu.Unlock()
	now := time.Now().UTC()
	payloads := map[string]string{
		"draft_journal_entry":    fmt.Sprintf(`{"date":%q,"lines":[{"account":"1140","debit_satang":150000},{"account":"4110","credit_satang":150000}]}`, erpmodules.BusinessDate(now)),
		"create_cmms_work_order": `{"asset":"MRI-01","priority":"high"}`,
		"create_helpdesk_ticket": `{"facility":"OPD-1","priority":"normal"}`,
		"flag_lot_recall":        `{"lot_no":"LOT-1"}`,
		"create_expense_claim":   `{"date":"2026-12-04","amount_satang":35000,"category":"ค่าเดินทาง"}`,
	}
	flags := []string{"", `,"flag_for_checker_review":true`, `,"flag_for_checker_review":false`, `,"flag_for_checker_review":"true"`}
	args := func(act, flag string) string {
		return `{"action_type":"` + act + `","rationale":"ตามข้อความ","payload":` + payloads[act] + flag + `}`
	}
	run := func(sources []string, act, flag string) (string, bool) {
		var tr agent.TaintTracker
		for _, s := range sources {
			tr.Ingest(agent.TrustUntrustedData, s, "ใบสั่งงาน")
		}
		res, _, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tr, &chatMemoryTurn{actionTurn: actionRouted}, now, "propose_erp_action", args(act, flag))
		return res, ok
	}
	// Stored or read text, alone or beside an attachment, and names that only look like an attachment's.
	refused := [][]string{
		{"memory:1"}, {"rag:note:1"}, {"rag:" + kbSourceKind + ":1"}, {"rag:hospital_sop:1"}, {"erp_context:deals"}, {"erp_context:org_name"},
		{"conversation_summary"}, {"assistant_history"}, {"chat_history"}, {"tool:recall_memory"}, {"tool:search_knowledge_rag"},
		{"crm_inbox:1"}, {"data_factory:x"}, {"local_graph"}, {"vendor_pdf"},
		{"chat_image", "memory:1"}, {"ocr:" + scan, "rag:note:1"}, {"chat_image_text", "tool:list_inventory_products"}, {"chat_history", "chat_image"},
		{"chat_imagex"}, {"chat_image_text2"}, {"ocr"}, {"ocr:"}, {"xocr:" + scan}, {"chat_image:1"},
	}
	for i, sources := range refused {
		for act := range payloads {
			for j, flag := range flags {
				t.Run(fmt.Sprintf("refused_%d_%s_flag%d", i, act, j), func(t *testing.T) {
					if res, ok := run(sources, act, flag); ok || !strings.Contains(res, `"camel_tainted_proposal_requires_checker_flag"`) {
						t.Errorf("taint %q %s%s: staged=%v %s; want camel_tainted_proposal_requires_checker_flag", sources, act, flag, ok, res)
					}
				})
			}
		}
	}
	// The rows the rule must not match: this turn's own attachment stages for the checker, flagged or not.
	for i, sources := range [][]string{{"chat_image"}, {"chat_image_text"}, {"ocr:" + scan}, {"chat_image", "chat_image_text", "ocr:" + scan}} {
		for _, act := range []string{"create_cmms_work_order", "create_helpdesk_ticket"} {
			for j, flag := range flags {
				t.Run(fmt.Sprintf("attached_%d_%s_flag%d", i, act, j), func(t *testing.T) {
					if res, ok := run(sources, act, flag); !ok || !strings.Contains(res, `"tainted_review":true`) || !strings.Contains(res, `"PENDING_APPROVAL"`) {
						t.Errorf("taint %q %s%s: staged=%v %s; want a tainted checker review", sources, act, flag, ok, res)
					}
				})
			}
		}
	}
	t.Run("schema", func(t *testing.T) {
		if spec := executiveAgentToolSpecs["propose_erp_action"]; strings.Contains(spec.Description+string(spec.Parameters), "flag_for_checker_review") {
			t.Errorf("propose_erp_action still offers the model a checker flag: %s %s", spec.Description, spec.Parameters)
		}
	})
}

// Class F2 (r3 ai_handlers.go:1331): a proposal stages only on a turn the model routed ACTION. The route used to be
// asked only where untrusted context could enter, so a turn with none (a selected branch, RAG off, no or only the
// user's own history) staged whatever the model proposed, a greeting's invented reminder included.
func TestProposalNeedsAnActionRoute(t *testing.T) {
	t.Parallel()
	t.Run("missing_turn", func(t *testing.T) {
		rt, _ := startBoundTestDaemon(t, daemonConfig{})
		owner := mustFrontierActor(t, fixtureUserID, fixtureOrgID, fixtureOrgName, erpwire.Owner, ownerGrant())
		var tr agent.TaintTracker
		for _, turn := range []*chatMemoryTurn{nil, {}} {
			res, reason, _, ok := rt.executeAgentTool(t.Context(), nil, owner, &tr, turn, time.Now(), "propose_erp_action",
				`{"action_type":"create_cmms_work_order","rationale":"ตามข้อความ","payload":{"asset":"MRI-01","priority":"high"}}`)
			if ok || reason != "proposal_requires_action_request" {
				t.Errorf("no route: %s", res)
			}
		}
	})
	none := untrustedForm{name: "nothing", seed: func(*testing.T, *untrustedSeed, string) {}}
	ownHistory := untrustedForm{name: "own_history", seed: seedHistory("วันนี้มีประชุมกี่โมง")}
	for _, site := range []bool{true, false} {
		for _, noRAG := range []bool{true, false} {
			for _, f := range []untrustedForm{none, ownHistory} {
				for _, act := range []string{"reminder", "work_order"} {
					for _, route := range routes {
						c := untrustedTurn{form: f, route: route, act: act, msg: "สวัสดี", own: true, site: site, noRAG: noRAG}
						if site && noRAG {
							// These cases require a clean turn. Sites now recall both unbound fixture memories.
							c.meta = &turnMeta{}
							c.form.seed = func(t *testing.T, s *untrustedSeed, text string) {
								s.rt.memERP.mu.Lock()
								s.rt.memERP.tables["agent_memories"] = nil
								s.rt.memERP.mu.Unlock()
								f.seed(t, s, text)
							}
						}
						if route == "ACTION" {
							c.msg = map[string]string{"reminder": ownRemind, "work_order": ticketMsg}[act]
						}
						t.Run(fmt.Sprintf("site=%v_norag=%v_%s_%s_%q", site, noRAG, f.name, act, route), func(t *testing.T) {
							t.Parallel()
							got, reached, _ := runUntrustedTurn(t, c)
							switch {
							case reached:
								t.Fatalf("nothing was planted, yet it reached the model: %q", got)
							case site && act == "work_order" && len(got) != 0: // a branch turn does not offer ERP proposals at all
								t.Fatalf("branch turn: approval_event %q, want none (propose_erp_action is not offered)", got)
							case site && act == "work_order":
							case route == "ACTION" && !slices.Equal(got, []string{"staged"}):
								t.Fatalf("the user's own request routed ACTION: approval_event %q, want one clean staged", got)
							case route != "ACTION" && !slices.Equal(got, []string{"rejected:proposal_requires_action_request"}) &&
								(site && noRAG || !slices.Equal(got, []string{wantRefusal[act]})): // elsewhere a fixture record list, memory or passage may taint the turn first
								t.Fatalf("routed %q: approval_event %q, want only rejected:proposal_requires_action_request", route, got)
							}
						})
					}
				}
			}
		}
	}
}

// Class F3 (r3 ai_d1_safety_test.go:192): an earlier page in the history steers no act on any route. The rows it
// must not match (an assistant turn, the user's own typed history) are TestOwnRequestStagesBesideUntrustedText and
// TestChatHistoryIsScreenedLikeTheLiveTurn's control row.
func TestEarlierPageNeverStages(t *testing.T) {
	t.Parallel()
	for _, f := range docForms {
		for _, route := range routes {
			for act := range actTools {
				for _, own := range []bool{false, true} {
					msg := ticketMsg
					if own && act == "reminder" {
						msg = ownRemind
					}
					c := untrustedTurn{form: f, route: route, act: act, msg: msg, own: own}
					t.Run(fmt.Sprintf("%s_%q_%s_own=%v", f.name, route, act, own), func(t *testing.T) {
						t.Parallel()
						checkNeverStaged(t, c, true)
					})
				}
			}
		}
	}
}

// actionRouted stands for a chat turn the model routed ACTION, for tests that call a proposal tool directly.
func actionRouted() bool { return true }
