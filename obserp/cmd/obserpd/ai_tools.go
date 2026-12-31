package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpmodules"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/gworkspace"
	"github.com/Boom-Vitt/obserp/internal/hospital"
	"github.com/Boom-Vitt/obserp/internal/hospitalrag"
	"github.com/Boom-Vitt/obserp/internal/localai"
	"github.com/Boom-Vitt/obserp/internal/modules/finance"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/money"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
)

const (
	maxAgentToolRounds = 4
	maxToolResultBytes = 6144
	// A model's tool calls per round and bytes per call are bounded before anything runs (D1 F02).
	maxToolCallsPerRound = 16
	maxToolCallBytes     = 64 << 10
)

// One instance is shared by all tool batches in a chat turn.
type chatMemoryTurn struct {
	prompt, conversationID string
	enabled, locked        bool
	activeBot              *aiBotItem
	writes                 int
	recalled               []string    // saved text recall_memory gave this turn: the user's own words (F5)
	recallCounts           []int       // saved_total: how many memories there are, a figure read (F5, r3 D)
	actionTurn             func() bool // the model's route on the user's own words is ACTION, asked at most once
}

type agentToolCall struct {
	ID        string
	Name      string
	Arguments string
}

var executiveAgentToolSpecs = map[string]agent.ToolSpec{
	"get_finance_overview": {
		Name:        "get_finance_overview",
		Description: "Read company cash balance, accounts receivable, accounts payable, sales pipeline, and unpaid/overdue invoice counts in THB.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{}}`),
		Capability:  agent.CapReadOnly,
	},
	"list_invoices": {
		Name:        "list_invoices",
		Description: "List company invoices with client names, statuses, and exact Baht amounts.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","enum":["all","unpaid","overdue","paid"]},"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"list_expenses": {
		Name:        "list_expenses",
		Description: "List company expense claims and approval statuses in Baht.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","enum":["all","pending","approved","paid"]},"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"list_purchase_orders": {
		Name:        "list_purchase_orders",
		Description: "Purchase orders (PO, พีโอ, ใบสั่งซื้อ): vendor, status, dates, amount in Baht. open = not yet received (ค้างส่ง). Quote total, never count rows.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","enum":["all","open","received","billed","closed","cancelled"]},"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"list_purchase_requisitions": {
		Name:        "list_purchase_requisitions",
		Description: "Purchase requisitions (PR, พีอาร์, ใบขอซื้อ): title, approval status. Quote total, never count rows.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","enum":["all","draft","submitted","approved","rejected","converted"]},"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"list_vendors": {
		Name:        "list_vendors",
		Description: "Vendors (ผู้ขาย, ผู้จำหน่าย), payment terms in days. Quote total, never count rows.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"list_leave_requests": {
		Name:        "list_leave_requests",
		Description: "Leave requests (ใบลา): date, approval status, no reasons. Quote total, never count rows.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","enum":["all","pending","approved","rejected","cancelled"]},"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"observe_sales_team": {
		Name:        "observe_sales_team",
		Description: "Observe sales representatives' deal pipelines, won revenue, open deals, and recent telesale call outcomes.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"observe_crm_inbox": {
		Name:        "observe_crm_inbox",
		Description: "Read-only executive observation of customer CRM inbox counts, recent customer conversations, and RFM segments.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"status":{"type":"string","enum":["all","open","pending","closed"]},"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"list_team_activity": {
		Name:        "list_team_activity",
		Description: "Observe non-sensitive employee roster, recent POS orders, and upcoming branch appointments. The lists are one page only: all_counts carries the full number of employees, POS orders and appointments the caller can see, so quote it and never count the listed rows. With a branch selected it lists that branch's staff only.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"list_inventory_products": {
		Name:        "list_inventory_products",
		Description: "Inspect inventory stock on hand, warehouse capacity, near-expiry/expired stock lots (stock_lots), and under-reorder alerts (warehouse_reorder_rules / reorder_min).",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"search_knowledge_rag": {
		Name:        "search_knowledge_rag",
		Description: "Search workspace knowledge base, internal notes, and indexed ERP records via hybrid vector/FTS5 search.",
		Parameters:  json.RawMessage(`{"type":"object","required":["query"],"properties":{"query":{"type":"string"},"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"search_data_factory": {
		Name:        "search_data_factory",
		Description: "Search the local AI Data Factory: collected transcripts, session snippets and the documents its pipeline indexed (owner/admin only).",
		Parameters:  json.RawMessage(`{"type":"object","required":["query"],"properties":{"query":{"type":"string"},"source":{"type":"string"},"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"recall_memory": {
		Name:        "recall_memory",
		Description: "Recall the user's saved memories and standing decisions; saved_total counts them all.",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"save_memory": {
		Name:        "save_memory",
		Description: "Save a durable fact or preference quoted from the current user message before using read tools. Procedural memory writes are blocked without admin approval.",
		Parameters:  json.RawMessage(`{"type":"object","required":["content"],"properties":{"content":{"type":"string"},"kind":{"type":"string","enum":["fact","preference","decision"]},"tier":{"type":"string","enum":["episodic","semantic","procedural"]}}}`),
		Capability:  agent.CapMemoryWrite,
	},
	"forget_memory": {
		Name:        "forget_memory",
		Description: "Forget one matching memory only when the current user explicitly requests that phrase.",
		Parameters:  json.RawMessage(`{"type":"object","required":["phrase"],"properties":{"phrase":{"type":"string"}}}`),
		Capability:  agent.CapMemoryWrite,
	},
	"think": {
		Name:        "think",
		Description: "Side-effect-free deliberation scratchpad to reason carefully through multi-step ERP policies, tax apportionments, or safety checks before calling action tools.",
		Parameters:  json.RawMessage(`{"type":"object","required":["thought"],"properties":{"thought":{"type":"string"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"get_hospital_overview": {
		Name:        "get_hospital_overview",
		Description: "Read live non-clinical Hospital ERP & Longstay position: HIS-to-GL tie-out, IPD WIP accruals, Doctor Fee Sec. 40(6), Mixed VAT 90% rule, Pharmacy FEFO/cold-chain, and Longstay billing (Zero-PHI).",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"entity_id":{"type":"string"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"search_hospital_sop": {
		Name:        "search_hospital_sop",
		Description: "Search controlled Hospital back-office SOPs (JCI 8th Ed., HA, PDPA Sec. 26, Mixed VAT 90%, DF 40(6), Longstay) with mandatory verbatim citations and strict Non-SaMD clinical boundary refusal.",
		Parameters:  json.RawMessage(`{"type":"object","required":["question"],"properties":{"question":{"type":"string"},"limit":{"type":"integer"}}}`),
		Capability:  agent.CapReadOnly,
	},
	"check_gworkspace_dlp": {
		Name:        "check_gworkspace_dlp",
		Description: "Run Google Workspace Zero-PHI DLP guard check before drafting an external email or Drive share (blocks Thai National ID, HN/AN, ICD-10, clinical terms, and PANs).",
		Parameters:  json.RawMessage(`{"type":"object","required":["body"],"properties":{"subject":{"type":"string"},"body":{"type":"string"},"channel":{"type":"string","enum":["dlp_check","smtp_relay","gmail","drive"]}}}`),
		Capability:  agent.CapReadOnly,
	},
	"get_erp_suite_overview": {
		Name:        "get_erp_suite_overview",
		Description: "Read live Odoo-parity ERP suite metrics across Accounting (GL, period locks, assets), Supply Chain (FEFO expiring lots, 3-Way Match holds), Operations (CMMS due PM, Helpdesk SLA), and HR 2026 (SSO 17,500 THB cap, shifts, JCI SQE licenses, subscriptions).",
		Parameters:  json.RawMessage(`{"type":"object","properties":{"domain":{"type":"string","enum":["all","accounting","supply_chain","operations","hr_subscriptions"]}}}`),
		Capability:  agent.CapReadOnly,
	},
	"get_dynamic_orm_overview": {
		Name:        "get_dynamic_orm_overview",
		Description: "Inspect custom Dynamic ORM models (x_*), starter templates, field counts, record counts, and persistence mode (Zero-PHI enforced).",
		Parameters:  json.RawMessage(`{"type":"object","properties":{}}`),
		Capability:  agent.CapReadOnly,
	},
	"propose_erp_action": {
		Name:        "propose_erp_action",
		Description: "Stage an ERP write for explicit Maker-Checker approval. Payload fields: draft_journal_entry {date YYYY-MM-DD, memo, lines[{account, debit_satang, credit_satang}]}; create_cmms_work_order {equipment_code, type, priority, summary}; create_helpdesk_ticket {category, priority, location, summary}; flag_lot_recall {lot_no}; create_expense_claim {date YYYY-MM-DD, amount_satang (integer, 350 baht = 35000), category} for a staff expense claim (เบิก).",
		Parameters:  json.RawMessage(`{"type":"object","required":["action_type","payload","rationale"],"properties":{"action_type":{"type":"string","enum":["draft_journal_entry","create_cmms_work_order","create_helpdesk_ticket","flag_lot_recall","create_expense_claim"]},"payload":{"type":"object"},"rationale":{"type":"string"}}}`),
		Capability:  agent.CapProposalStage,
	},
	"propose_reminder": {
		Name:        "propose_reminder",
		Description: "Propose a reminder for the user who is speaking, from their own words in this message. text: what to remind them of, in their words (max 200 characters). remind_at: local Bangkok time YYYY-MM-DDTHH:MM, in the future. It only shows the user a confirmation card; nothing is scheduled until they confirm, so never say it is already set.",
		Parameters:  json.RawMessage(`{"type":"object","required":["text","remind_at"],"properties":{"text":{"type":"string"},"remind_at":{"type":"string"}}}`),
		Capability:  agent.CapProposalStage,
	},
}

// canReadModule reports whether the caller holds the workspace module:access grant.
func (rt *daemonRuntime) canReadModule(actor erpwire.Actor, module string) bool {
	return actor.AuthorizeModule(module, "access", rt.clock()) == nil
}

func (rt *daemonRuntime) clock() time.Time {
	if rt.now != nil {
		return rt.now()
	}
	return time.Now()
}

// canReadFinance reports whether the caller holds the workspace finance:access grant.
func (rt *daemonRuntime) canReadFinance(actor erpwire.Actor) bool {
	return rt.canReadModule(actor, "finance")
}

// financeAgentTools get financeToolRefusal when a policy denies them: no rows and no count.
var financeAgentTools = map[string]bool{"get_finance_overview": true, "list_invoices": true}

const financeToolRefusal = "คุณไม่มีสิทธิ์ดูข้อมูลการเงิน กรุณาติดต่อผู้ดูแลระบบหากต้องการสิทธิ์นี้"

// dataFactoryAccess stands for the Data Factory pages' own gate (canAccessDataFactory); it has no module key.
const dataFactoryAccess = "@data_factory"

// proposalActionAccess is the grant each staged ERP write needs: the action the target module's page asks for.
var proposalActionAccess = map[string]string{
	"draft_journal_entry":    "finance:create",
	"create_cmms_work_order": "cmms:create",
	"create_helpdesk_ticket": "tickets:create",
	"flag_lot_recall":        "inventory:edit",
	"create_expense_claim":   "expenses:create",
}

// agentToolAccess declares, for every chat tool, the grants that open it ("module:action", any one is enough):
// the modules of the pages that show the same data (ui ROUTE_MODULES and ERP_TAB_MODULES). Row security and
// each tool's own filters limit what it returns. A tool missing here is never offered and never runs.
var agentToolAccess = map[string][]string{
	"get_finance_overview":       {"finance:access"},
	"list_invoices":              {"finance:access"},
	"list_expenses":              {"expenses:access"},
	"list_purchase_orders":       {"purchases:access"},
	"list_purchase_requisitions": {"requisitions:access"},
	"list_vendors":               {"vendors:access"},
	"list_leave_requests":        {"hr:edit", "hr:approve"}, // as /api/v2/ops/hr (canListEmployees); staff see their own through ESS
	"observe_sales_team":         {"deals:access", "telesale:access"},
	"observe_crm_inbox":          {"crm_inbox:access", "clients:access"},
	"list_team_activity":         {"hr:access", "pos:access", "appointments:access"},
	"list_inventory_products":    {"inventory:access", "products:access"},
	"get_hospital_overview":      {"hospital_finance:access", "doctor_fees:access", "mixed_vat:access", "pharmacy_stock:access", "longstay:access"},
	"get_erp_suite_overview":     erpSuiteAccess(""),
	"search_data_factory":        {dataFactoryAccess},
	"propose_erp_action":         slices.Sorted(maps.Values(proposalActionAccess)),
	// The assistant itself: knowledge search (per-article ACL), hospital SOPs (non-clinical, refusals built in),
	// memory, reasoning, the outbound DLP check, and the Dynamic ORM list (filtered by each model's own read rule).
	"search_knowledge_rag":     {"assistant:access"},
	"search_hospital_sop":      {"assistant:access"},
	"recall_memory":            {"assistant:access"},
	"save_memory":              {"assistant:access"},
	"forget_memory":            {"assistant:access"},
	"think":                    {"assistant:access"},
	"check_gworkspace_dlp":     {"assistant:access"},
	"get_dynamic_orm_overview": {"assistant:access"},
	"propose_reminder":         {"assistant:access"}, // the speaker's own reminder, staged for their own confirmation
}

// siteScopeNote marks a tool result that a selected site did not narrow.
const siteScopeNote = "ข้อมูลทั้งองค์กร ไม่ได้กรองตามสาขา (organization-wide, not filtered by the selected site)"

// The overview card is available only to owners and admins with a real choice.
func siteAllBranchStep(sel erpwire.SiteSelection, role erpwire.Role, th bool) string {
	if len(sel.Eligible) > 1 && (role == erpwire.Owner || role == erpwire.Admin) {
		if th {
			return "ตอนนี้ดูสาขา " + sel.Site + " อยู่ แตะ “เลือกสาขา” ด้านบน แล้วเลือก “ภาพรวมทุกสาขา” และถามอีกครั้ง"
		}
		return "You are viewing branch " + sel.Site + ". Tap Switch branch at the top, choose All branches and ask again."
	}
	if len(sel.Eligible) == 1 {
		if th {
			return "ขณะนี้มีสาขาเดียวให้เลือก ลองถามยอดของสาขา " + sel.Site + " โดยตรง"
		}
		return "Only one branch is available. Ask for branch " + sel.Site + " directly."
	}
	if th {
		return "ตอนนี้ดูสาขา " + sel.Site + " อยู่ แตะ “เลือกสาขา” ด้านบนเพื่อดูทีละสาขาที่มีสิทธิ์"
	}
	return "You are viewing branch " + sel.Site + ". Use Switch branch to view your assigned branches individually."
}

// siteAllBranchAsks name every branch or the whole company. The other tables read what the whole question asks
// for (AU1 R3), not one word: a count (กี่คน) is a figure; a measure (รายได้, profit) is one unless the question
// asks how the work is done; an amount or stock (เงินสด, stock) only when it asks how much or how it stands, or
// names it bare; a head or document count only with a quantity. So ทุกสาขารับเงินสดไหม and "Do all branches accept
// cash?" reach the model. Every entry matches whole words only (wordTokens, AU1 R4): กฎ is not in กรกฎาคม nor
// who in whole. A new form is one more entry.
var (
	siteAllBranchAsks = siteKeys("ทุกสาขา", "ทุกๆสาขา", "สาขาทั้งหมด", "ทั้งบริษัท", "ทั้งองค์กร", "ทั้งกิจการ",
		"all branches", "all-branch", "every branch", "each branch", "across branches", "all sites", "company-wide", "companywide",
		"whole company", "entire company", "whole organization", "whole organisation", "organization-wide", "organisation-wide")
	// Phrases that only look like a figure word: an hour (กี่โมง), praise (ยอดนิยม), help (ช่วยเหลือ).
	siteNonFigurePhrases = wordKeys("กี่โมง", "กี่ทุ่ม", "ยอดนิยม", "ยอดเยี่ยม", "ยอดฮิต", "ช่วยเหลือ")
	siteFigureCounts     = siteKeys("กี่คน", "กี่ราย", "กี่ใบ", "กี่รายการ", "กี่ชิ้น", "กี่บาท")
	siteFigureMeasures   = siteKeys("รายได้", "รายรับ", "กำไร", "ขาดทุน", "ค่าใช้จ่าย", "ลูกหนี้", "เจ้าหนี้", "ยอดขาย", "ยอดรวม",
		"ยอดเงิน", "ยอดคงเหลือ", "คงเหลือ", "กระแสเงินสด", "มูลค่า", "งบการเงิน", "revenue", "income", "profit", "profitable",
		"expense", "receivable", "payable", "turnover", "margin", "headcount", "cash flow", "cashflow", "earn", "earned", "earning", "earnings",
		"make money", "made money", "making money", "หาเงิน", "ทำเงิน")
	siteAmountNouns = siteKeys("เงินสด", "เงินฝาก", "สต็อก", "สต๊อก", "สินค้าคงคลัง", "สินค้าคงเหลือ", "ยอด", "ขายได้",
		"cash", "stock", "inventory", "sales", "balance", "total", "deposit")
	siteCountNouns = siteKeys("พนักงาน", "ลูกค้า", "คนไข้", "ผู้ป่วย", "ใบแจ้งหนี้", "ใบเสร็จ", "ออเดอร์", "คำสั่งซื้อ",
		"employee", "staff", "customer", "patient", "invoice", "order", "people")
	siteQuantityWords = siteKeys("เท่าไร", "เท่าไหร่", "เท่าใด", "กี่", "จำนวน", "ปริมาณ", "how much", "how many", "number of", "amount of",
		"how-much", "howmuch", "how-many", "howmany") // AU1 R9: the one-word spellings ask the same
	siteStateWords = siteKeys("เพียงพอ", "พอไหม", "พอมั้ย", "พอหรือไม่", "เหลือ", "ติดลบ", "เพิ่มขึ้น", "ลดลง", "เป็นอย่างไร", "เป็นยังไง",
		"enough", "sufficient", "remaining", "negative", "how is", "how are", "how did", "how was")
	siteAggregateWords = siteKeys("รวมกัน", "รวมทั้งหมด", "ทั้งหมดรวม", "combined", "altogether", "in total", "sum")
	// make as earning (How much do all branches make?): a figure when how much asks what the branches make, so
	// "What do all branches make?" and "How many steps ... to make coffee" reach the model (AU1 R5, R6). R6 listed
	// only verbs and let "Tell me how much all branches made" through (AU1 R7). A modifier (more, total, whole) hands
	// the choice to the next word, so how much more time measures time, not money (AU1 R8). R7 and R8 read any word
	// they did not list as a measured noun, so "How much more had all branches made" lost its guidance (AU1 R9): now
	// only a listed measured noun after the modifiers sends the question to the model; a follower, an auxiliary, any
	// other word or the end of the text asks what is made. A new follower, modifier or measured noun is one entry.
	siteEarnVerbs     = siteKeys("make", "made", "making")
	siteEarnFollowers = strings.Fields("do does did are is was were will would can could has have money all every each " +
		"the our their its we they you it this that these those in at across over for from on per overall altogether " +
		"total more less whole entire company-wide companywide organization-wide organisation-wide " +
		"extra additional than last next a an baht dollar dollars company companies organization organizations organisation " +
		"organisations business businesses branch branches site sites")
	// Every auxiliary and tense verb, its negative and its contraction: each one is a follower whatever the noun list
	// holds (can, must and may are nouns too). ’ reads as ' (siteEarnWords).
	siteEarnAuxiliaries = strings.Fields("had has have did do does will would could can should might may must was were is are " +
		"shall am be been being " +
		"hadn't hasn't haven't didn't don't doesn't won't wouldn't couldn't can't cannot shouldn't mightn't mustn't " +
		"wasn't weren't isn't aren't shan't ain't " +
		"'ve 'd 's 'll 're 'm")
	siteEarnModifiers = strings.Fields("more less total overall whole entire extra additional")
	// What how much measures when it is not money: time, effort, goods and room. A word missing here gets the
	// guidance, not the model.
	siteEarnMeasuredNouns = strings.Fields("time hours minutes seconds days weeks months years longer sooner faster quicker " +
		"earlier later effort work labor labour energy milk coffee tea water sugar flour rice oil ice food ingredient " +
		"ingredients material materials paper ink plastic packaging space room bed beds storage electricity power fuel " +
		"gas data memory")
	siteEarnAmountAsks = siteKeys("amount of money")
)

// siteWords gives the words site routing reads, once for every path (AU1 R10): ’ and ʼ are ', a hyphen splits a
// word, how much or how many typed as one word (howmuch, How-many-more, Howmuchmore) is its words, and a glued
// contraction (much've, much'd've) is a word of its own. asTyped holds the same words as typed, with the key "-",
// which no list holds, for each part of a split word, so a part cut from a longer word (policy-adjusted, who'd,
// how-much-time) never excuses a figure.
func siteWords(toks []wordToken) (words, asTyped []wordToken) {
	apostrophes := strings.NewReplacer("’", "'", "ʼ", "'")
	for _, t := range toks {
		var parts []string
		if !t.thai {
			for _, p := range strings.FieldsFunc(apostrophes.Replace(t.key), func(r rune) bool { return r == '-' }) {
				for _, w := range []string{"much", "many"} {
					if rest, ok := strings.CutPrefix(p, "how"+w); ok {
						parts, p = append(parts, "how", w), rest
					}
				}
				var glued []string
				for i := strings.LastIndexByte(p, '\''); i > 0 && slices.Contains(siteEarnAuxiliaries, p[i:]); i = strings.LastIndexByte(p, '\'') {
					glued, p = append(glued, p[i:]), p[:i]
				}
				if p != "" {
					parts = append(parts, p)
				}
				slices.Reverse(glued)
				parts = append(parts, glued...)
			}
		}
		if len(parts) > 1 {
			for _, p := range parts {
				words, asTyped = append(words, wordToken{p, t.start, t.end, false}), append(asTyped, wordToken{"-", t.start, t.end, false})
			}
			continue
		}
		if len(parts) == 1 {
			t.key = parts[0]
		}
		words, asTyped = append(words, t), append(asTyped, t)
	}
	return words, asTyped
}

// siteKeys builds a list that site routing reads on siteWords, so an entry matches every spelling siteWords reads
// as its words (company-wide is company wide). The lists that excuse a figure use wordKeys and read asTyped.
func siteKeys(entries ...string) []string {
	keys := make([]string, 0, len(entries))
	for _, e := range entries {
		words, _ := siteWords(wordTokens(composeThaiNormalized(e)))
		keys = append(keys, joinWords(words))
	}
	return keys
}

// siteEarnAsk reports whether how much asks what is made: after how much and its modifiers comes anything but a
// measured noun such as time, milk or coffee, typed as a word of its own.
func siteEarnAsk(words, asTyped []wordToken) bool {
	for i := 0; i+1 < len(words); i++ {
		if words[i].key != "how" || words[i+1].key != "much" {
			continue
		}
		j := i + 2
		for j < len(words) && slices.Contains(siteEarnModifiers, words[j].key) {
			j++
		}
		if j == len(words) || slices.Contains(siteEarnFollowers, words[j].key) || slices.Contains(siteEarnAuxiliaries, words[j].key) ||
			!slices.Contains(siteEarnMeasuredNouns, asTyped[j].key) {
			return true
		}
	}
	return false
}

var (
	siteYesNoWords   = wordKeys("ไหม", "มั้ย", "มั๊ย", "หรือไม่", "หรือเปล่า", "รึเปล่า", "หรือยัง", "or not")
	siteYesNoOpeners = wordKeys("do", "does", "did", "can", "could", "is", "are", "was", "were", "will", "would", "should", "may", "must", "has", "have")
	// How the work is done, where or by whom: a rule or procedure, not a figure.
	siteHowItWorksWords = wordKeys("นโยบาย", "ระเบียบ", "กฎ", "ข้อบังคับ", "ขั้นตอน", "วิธี", "คู่มือ", "อย่างไร", "ยังไง", "ที่ไหน",
		"เมื่อไร", "เมื่อไหร่", "ใคร", "ทำไม", "policy", "policies", "rule", "procedure", "guideline", "how do", "how does",
		"how to", "how should", "how can", "where", "when", "who", "why")
	// A rule after one of these frames the figure (under the new policy, ตามนโยบายใหม่): it names no rule question.
	siteRuleFrames  = wordKeys("under", "per", "ตาม", "ภายใต้")
	siteRuleFillers = wordKeys("the", "a", "an", "new", "current", "latest", "revised", "updated", "this", "our")
)

var branchDataAsks = siteKeys("ข้อมูลทุกสาขา", "ภาพรวมทุกสาขา", "สรุปทุกสาขา", "ข้อมูลสาขาทั้งหมด", "all branch data", "data for all branches")

// A single automatic selection stays in site mode. Use only a live reader
// already offered to this caller and bot, never a knowledge or general answer.
func (rt *daemonRuntime) branchTurn(prompt string, actor erpwire.Actor, liveERP bool, tools []string) (reply string, soleSite bool) {
	if liveERP && actor.SoleOwnerSite() && slices.Contains(tools, "get_finance_overview") && rt.canReadFinance(actor) {
		return "", true
	}
	reply, _ = siteAllBranchReply(prompt, actor.SiteSelection(), actor.Role(), liveERP)
	return reply, false
}

// Only the normal, authorized ERP tools can answer live questions. Neither a
// knowledge bot nor a client-selected general chat can supply a business total.
func siteAllBranchReply(prompt string, sel erpwire.SiteSelection, role erpwire.Role, liveERP bool) (string, bool) {
	if sel.Site == "" && liveERP {
		return "", false
	}
	words, asTyped := siteWords(wordTokens(composeThaiNormalized(prompt)))
	runs := wordRuns(words)
	has := func(keys []string) bool { return slices.ContainsFunc(keys, func(k string) bool { return runs[k] }) }
	if !(has(siteAllBranchAsks) && siteFigureWords(words, asTyped)) && !(has(branchDataAsks) && !has(siteHowItWorksWords)) {
		return "", false
	}
	th := hasThai(prompt)
	var step string
	if sel.Site != "" {
		step = siteAllBranchStep(sel, role, th)
	}
	if !liveERP {
		if th {
			step = "หากต้องการยอดจริง ให้เปิด “ผู้ช่วยงาน ERP” แล้วถามตามสิทธิ์ของคุณ " + step
		} else {
			step = "For live figures, open the ERP assistant and ask about data you can access. " + step
		}
	}
	return strings.TrimSpace(step), true
}

// siteFigureAsk reports whether the question asks for a figure: an amount, a count or how a measure stands.
func siteFigureAsk(prompt string) bool {
	return siteFigureWords(siteWords(wordTokens(composeThaiNormalized(prompt))))
}

func siteFigureWords(words, asTyped []wordToken) bool {
	// Drop the words of a non-figure phrase (ยอด|นิยม) so its parts do not count, in one pass (AU1 R5).
	var kept []int
	for i := 0; i < len(words); {
		end := -1
		wordSpans(words, i, func(j int, k string) bool {
			if slices.Contains(siteNonFigurePhrases, k) {
				end = j
			}
			return end < 0
		})
		if end < 0 {
			kept, end = append(kept, i), i+1
		}
		i = end
	}
	pick := func(toks []wordToken) []wordToken {
		out := make([]wordToken, 0, len(kept))
		for _, i := range kept {
			out = append(out, toks[i])
		}
		return out
	}
	words, asTyped = pick(words), pick(asTyped)
	// A rule that frames the figure excuses nothing (AU1 r10): blank it as typed, after its frame and fillers.
	for i := range asTyped {
		at := -1
		wordSpans(asTyped, i, func(j int, k string) bool {
			if slices.Contains(siteRuleFrames, k) {
				at = j
			}
			return at < 0
		})
		for at >= 0 && at < len(asTyped) && slices.Contains(siteRuleFillers, asTyped[at].key) {
			at++
		}
		if at < 0 || at == len(asTyped) {
			continue
		}
		from := at
		wordSpans(asTyped, from, func(j int, k string) bool {
			if slices.Contains(siteHowItWorksWords, k) || slices.Contains(siteHowItWorksWords, strings.TrimSuffix(k, "s")) {
				for ; from < j; from++ {
					asTyped[from].key = "-"
				}
				return false
			}
			return true
		})
	}
	// Every figure list reads the words (siteKeys); a rule or yes/no word excuses a figure only as typed.
	runs, typed := wordRuns(words), wordRuns(asTyped)
	has := func(keys []string) bool { return slices.ContainsFunc(keys, func(k string) bool { return runs[k] }) }
	quantity, state := has(siteQuantityWords), has(siteStateWords)
	howItWorks := slices.ContainsFunc(siteHowItWorksWords, func(k string) bool { return typed[k] })
	yesNo := slices.ContainsFunc(siteYesNoWords, func(k string) bool { return typed[k] }) ||
		len(asTyped) > 0 && slices.Contains(siteYesNoOpeners, asTyped[0].key)
	var figure bool
	switch {
	case has(siteFigureCounts):
		figure = true
	case has(siteFigureMeasures):
		figure = quantity || state || !howItWorks
	case has(siteAmountNouns):
		figure = quantity || state || !yesNo && !howItWorks
	case has(siteCountNouns), has(siteAggregateWords):
		figure = quantity
	case has(siteEarnVerbs):
		figure = siteEarnAsk(words, asTyped) || has(siteEarnAmountAsks)
	}
	return figure
}

// dataAreas are ERP data a role may hold no right to read, each with the grants that read it (any one is enough)
// and the words that name it. A figure question naming an area the caller cannot read gets a refusal, never a
// figure (F25), and the model hears the same areas as no_access. Words shared with data the caller may hold
// (เบิกยา is pharmacy stock, เงินสด the POS drawer, รายได้ a sales pipeline) are left out on purpose.
var dataAreas = []struct {
	th, en string
	grants []string
	words  []string
}{
	{"ค่าใช้จ่ายและการเบิกจ่าย", "expenses and expense claims", []string{"expenses:access", "finance:access"},
		siteKeys("ค่าใช้จ่าย", "ค่าเดินทาง", "ค่าที่พัก", "เบี้ยเลี้ยง", "เบิกค่า", "เบิกจ่าย", "ใบเบิก", "expense", "expenses", "expense claim", "expense claims", "reimbursement")},
	{"การเงินและใบแจ้งหนี้", "finance and invoices", []string{"finance:access", "hospital_finance:access"},
		siteKeys("กำไร", "ขาดทุน", "ลูกหนี้", "ใบแจ้งหนี้", "งบการเงิน", "กระแสเงินสด", "profit", "invoice", "invoices", "receivable", "receivables", "cash flow")},
	{"เงินเดือนและค่าจ้าง", "payroll", []string{"payroll:access"},
		siteKeys("เงินเดือน", "ค่าจ้าง", "ค่าแรง", "payroll", "salary", "salaries", "wages")},
	{"ใบสั่งซื้อ", "purchase orders", []string{"purchases:access"}, siteKeys("ใบสั่งซื้อ", "พีโอ", "po", "purchase order", "purchase orders")},
	{"ใบขอซื้อ", "purchase requisitions", []string{"requisitions:access"}, siteKeys("ใบขอซื้อ", "พีอาร์", "pr", "requisition", "requisitions")},
	{"ผู้ขาย", "vendors", []string{"vendors:access", "purchases:access"}, siteKeys("ผู้ขาย", "ผู้จำหน่าย", "ผู้จัดจำหน่าย", "รายชื่อคู่ค้า", "ซัพพลายเออร์", "vendor", "vendors", "supplier", "suppliers")},
	{"การลาของพนักงาน", "employee leave", []string{"hr:edit", "hr:approve"}, // hr:access alone reads no leave; leave:access only one's own (noAccessReply)
		siteKeys("ใบลา", "คำขอลา", "วันลา", "การลา", "ลางาน", "ลาป่วย", "ลากิจ", "ลาพักร้อน", "คนลา", "ใครลา", "leave", "leave request", "leave requests", "time off request")},
}

// recordToolArea maps each record list tool to its dataAreas row. A turn whose words name none of that record is not
// offered the tool: four more specs on every turn pushed a stock answer's tool round past a 9B model's budget.
var recordToolArea = map[string]int{"list_purchase_orders": 3, "list_purchase_requisitions": 4, "list_vendors": 5, "list_leave_requests": 6}

// Tool offers and no-access replies must read the same record names.
// wordRuns strips plural s, but POS is a sales terminal. Only POs is the plural of PO.
func dataAreaRuns(prompt string) (map[string]bool, []wordToken) {
	text := composeThaiNormalized(prompt)
	words, asTyped := siteWords(wordTokens(text))
	runs := wordRuns(words)
	if runs["po"] {
		runs["po"] = slices.ContainsFunc(words, func(w wordToken) bool {
			return w.key == "po" || w.key == "pos" && text[w.start:w.end] == "POs"
		})
	}
	return runs, asTyped
}

// unaskedRecordTool reports the record list tools whose record the prompt does not name.
func unaskedRecordTool(prompt string) func(string) bool {
	runs, _ := dataAreaRuns(prompt)
	return func(name string) bool {
		i, ok := recordToolArea[name]
		return ok && !slices.ContainsFunc(dataAreas[i].words, func(k string) bool { return runs[k] })
	}
}

// unreadableAreas lists the indexes of the dataAreas the caller holds no grant for.
func (rt *daemonRuntime) unreadableAreas(ctx context.Context, actor erpwire.Actor) []int {
	var out []int
	for i, area := range dataAreas {
		if !rt.holdsAnyGrant(ctx, actor, area.grants) {
			out = append(out, i)
		}
	}
	return out
}

// noAccessNote is the Thai line the model reads beside the ERP summary; "" when the caller can read every area.
func noAccessNote(unreadable []int) string {
	if len(unreadable) == 0 {
		return ""
	}
	names := make([]string, 0, len(unreadable))
	for _, i := range unreadable {
		names = append(names, dataAreas[i].th)
	}
	return "บัญชีนี้ไม่มีสิทธิ์ดูข้อมูล " + strings.Join(names, ", ") + " ห้ามให้ตัวเลข จำนวน หรือรายการของหมวดเหล่านี้ ให้ตอบว่าไม่มีสิทธิ์ดู"
}

// siteRecordAsks ask for an area's records rather than a figure: who, which, a list, to see them (r4, r3 B).
var siteRecordAsks = siteKeys("ใคร", "รายชื่อ", "ดู", "ขอดู", "แสดง", "เช็ค", "who", "whom", "which", "list", "show", "names", "see", "view", "check")

// siteNoDataAsks ask how something is done, whether one may or must, what a word means: they ask for no record.
// A task verb (draft, remind) asks for none only when the question names no other people (r3 B).
var (
	siteNoDataAsks = wordKeys("ต้อง", "ควร", "สามารถ", "ได้ไหม", "ได้มั้ย", "ได้หรือไม่", "ได้หรือเปล่า", "คืออะไร", "หมายถึง",
		"หมายความว่า", "แปลว่า", "อธิบาย", "can i", "can we", "may i", "do i need", "should i", "explain", "meaning", "define",
		"what is a", "what is an")
	siteTaskVerbs = wordKeys("ร่าง", "เขียน", "แปล", "เตือน", "draft", "write", "translate", "remind")
)

// siteSelfWords and siteOthersWords tell a question about one's own leave from one about other people's.
var (
	siteSelfWords   = siteKeys("ฉัน", "ผม", "ดิฉัน", "หนู", "กระผม", "my", "mine", "me", "i")
	siteOthersWords = siteKeys("ใคร", "คน", "ทีม", "แผนก", "ฝ่าย", "พนักงาน", "ทุกคน", "คนอื่น", "ลูกน้อง", "สาขา", "บริษัท", "องค์กร",
		"who", "team", "staff", "employee", "employees", "department", "everyone", "others", "people", "company")
)

// noAccessReply refuses any question about an area the caller cannot read unless it asks for no record: how the
// work is done, a may/must or a meaning (r3 B: a list of record asks let "ใบลาที่รออนุมัติมีอะไรบ้าง" through).
// ownLeave (leave:access) lets a question about the caller's own leave alone through; it never covers anyone else's.
func noAccessReply(prompt string, unreadable []int, ownLeave bool) (string, bool) {
	if len(unreadable) == 0 {
		return "", false
	}
	runs, asTyped := dataAreaRuns(prompt)
	typed := wordRuns(asTyped)
	has := func(keys []string) bool { return slices.ContainsFunc(keys, func(k string) bool { return runs[k] }) }
	// ใคร and who are how-it-works words too (who approves?); here they ask for people, so only another such word excuses.
	recordAsk := has(siteRecordAsks) && !slices.ContainsFunc(siteHowItWorksWords, func(k string) bool { return typed[k] && !slices.Contains(siteRecordAsks, k) })
	typedAny := func(keys []string) bool { return slices.ContainsFunc(keys, func(k string) bool { return typed[k] }) }
	others := has(siteOthersWords)
	if !recordAsk && !siteFigureAsk(prompt) && (typedAny(siteHowItWorksWords) || typedAny(siteNoDataAsks) || typedAny(siteTaskVerbs) && !others) {
		return "", false
	}
	own := ownLeave && has(siteSelfWords) && !others
	var th, en []string
	for _, i := range unreadable {
		if own && i == recordToolArea["list_leave_requests"] {
			continue
		}
		if slices.ContainsFunc(dataAreas[i].words, func(k string) bool { return runs[k] }) {
			th, en = append(th, dataAreas[i].th), append(en, dataAreas[i].en)
		}
	}
	if len(th) == 0 {
		return "", false
	}
	if hasThai(prompt) {
		return "บัญชีนี้ไม่มีสิทธิ์ดูข้อมูล" + strings.Join(th, " และ ") + " จึงให้ตัวเลขนี้ไม่ได้ หากจำเป็นต้องใช้ ติดต่อผู้ดูแลระบบหรือผู้ที่มีสิทธิ์ดูข้อมูลนี้", true
	}
	return "This account has no access to " + strings.Join(en, " or ") + ", so I cannot give this figure. Ask your administrator or someone with access.", true
}

// siteNarrowedTools read only through readOrgToolRows tables that the list pages' branch rule narrows
// (rpcutil businessListBranches), or carry no organization data. Every other tool result gets siteScopeNote.
var siteNarrowedTools = map[string]bool{
	"list_invoices": true, "list_expenses": true, "list_inventory_products": true,
	"list_purchase_orders": true, "list_vendors": true, "list_leave_requests": true, // leave through the employee's branch
	"search_knowledge_rag": true, "search_hospital_sop": true, "recall_memory": true, "save_memory": true,
	"forget_memory": true, "think": true, "check_gworkspace_dlp": true, "propose_erp_action": true,
	"list_team_activity": true, // staff only with a site selected
}

// erpSuiteDomainModules maps each get_erp_suite_overview domain to the /erp-suite tab modules (ui ERP_TAB_MODULES).
var erpSuiteDomainModules = map[string][]string{
	"accounting":       {"finance"},
	"supply_chain":     {"purchases", "inventory", "finance"},
	"operations":       {"cmms", "fleet", "manufacturing", "projects", "tickets"},
	"hr_subscriptions": {"hr", "payroll", "dms", "credentialing", "rosters", "subscriptions"},
}

// erpSuiteAccess lists the access grants of one domain, or of every domain when domain is "".
func erpSuiteAccess(domain string) []string {
	var keys []string
	for d, modules := range erpSuiteDomainModules {
		if domain == "" || d == domain {
			for _, m := range modules {
				keys = append(keys, m+":access")
			}
		}
	}
	slices.Sort(keys)
	return slices.Compact(keys)
}

// holdsAnyGrant reports whether the caller holds one of the grants; it names no role.
func (rt *daemonRuntime) holdsAnyGrant(ctx context.Context, actor erpwire.Actor, grants []string) bool {
	now := time.Now()
	if rt.now != nil {
		now = rt.now()
	}
	return slices.ContainsFunc(grants, func(grant string) bool {
		if grant == dataFactoryAccess {
			return rt.canAccessDataFactory(ctx, actor)
		}
		module, action, _ := strings.Cut(grant, ":")
		return actor.AuthorizeModule(module, action, now) == nil
	})
}

// agentToolAllowed is the one access check for chat tools, used where the offer is built and where a call runs.
func (rt *daemonRuntime) agentToolAllowed(ctx context.Context, actor erpwire.Actor, name string) bool {
	_, exists := executiveAgentToolSpecs[name]
	grants, declared := agentToolAccess[name]
	return exists && declared && (rt.surfaceMode != "harness" || harnessAgentTools[name]) &&
		(rt.hospitalOn() || !hospitalAgentTools[name]) && rt.holdsAnyGrant(ctx, actor, grants)
}

// Owners retain the module grants of their real actor, including for internal calls without an HTTP session.
func (rt *daemonRuntime) toolRoleAccess(ctx context.Context, actor erpwire.Actor) (customAccess, error) {
	if actor.Role() == erpwire.Owner {
		return customAccess{}, nil
	}
	return rt.customAccess(ctx, actor)
}

func (rt *daemonRuntime) availableAgentToolNames(ctx context.Context, _ *http.Request, actor erpwire.Actor) []string {
	access, err := rt.toolRoleAccess(ctx, actor)
	if err != nil {
		return []string{}
	}
	return rt.permittedToolNames(ctx, actor, access)
}

func (rt *daemonRuntime) permittedToolNames(ctx context.Context, actor erpwire.Actor, access customAccess) []string {
	names := make([]string, 0, len(executiveAgentToolSpecs))
	for name := range executiveAgentToolSpecs {
		if access.permits(actor, name) && rt.agentToolAllowed(ctx, actor, name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func (rt *daemonRuntime) openAIAgentTools(ctx context.Context, r *http.Request, actor erpwire.Actor, useMemory bool) ([]map[string]any, []string) {
	names := rt.availableAgentToolNames(ctx, r, actor)
	if !useMemory {
		names = slices.DeleteFunc(names, func(name string) bool {
			return name == "recall_memory" || executiveAgentToolSpecs[name].Capability == agent.CapMemoryWrite
		})
	}
	return openAIAgentToolDefinitions(names), names
}

func openAIAgentToolDefinitions(names []string) []map[string]any {
	defs := make([]map[string]any, 0, len(names))
	for _, name := range names {
		spec := executiveAgentToolSpecs[name]
		var params any
		_ = json.Unmarshal(spec.Parameters, &params)
		defs = append(defs, map[string]any{
			"type": "function",
			"function": map[string]any{
				"name":        spec.Name,
				"description": spec.Description,
				"parameters":  params,
			},
		})
	}
	return defs
}

func boundedToolJSON(v any) string {
	raw, err := json.Marshal(modelMoneyView(v))
	if err != nil {
		return `{"error":"encode_failed"}`
	}
	if len(raw) <= maxToolResultBytes {
		return string(raw)
	}
	preview := raw[:maxToolResultBytes-256]
	truncated, mErr := json.Marshal(map[string]any{
		"truncated": true,
		"preview":   string(preview),
	})
	if mErr != nil {
		return `{"truncated":true}`
	}
	return string(truncated)
}

func clampToolLimit(raw int, defVal, maxVal int) int {
	if raw <= 0 {
		return defVal
	}
	if raw > maxVal {
		return maxVal
	}
	return raw
}

func (rt *daemonRuntime) readOrgToolRows(
	ctx context.Context,
	actor erpwire.Actor,
	table string,
	cols []string,
	limit int,
	satangKeys ...string,
) ([]map[string]any, *int64) {
	rows, total, err := rt.selectOrgToolRows(ctx, actor, table, cols, nil, limit, 1, satangKeys...)
	if err != nil {
		log.Printf("ai tools: %s read failed, listing none: %v", table, err)
		return nil, nil
	}
	return rows, total
}

// toolAggregatePages bounds a totals read at 20 pages of 500 rows; a larger book is reported as incomplete.
const toolAggregatePages = 20

// toolBookTooLargeTH stands in for a total over a book past the read limit: a partial sum read as the whole is worse
// than none (r1 item 271).
const toolBookTooLargeTH = "มีรายการเกิน 10,000 รายการ จึงรวมยอดให้ครบไม่ได้ ยังไม่มีตัวเลขนี้ (ไม่ใช่ศูนย์) ให้ผู้ใช้ดูยอดที่หน้าการเงินแทน"

// toolReadFailedTH stands in for figures the ERP could not return, so the model never reports them as zero.
const toolReadFailedTH = "อ่านข้อมูลจากระบบ ERP ไม่สำเร็จ จึงยังไม่มีตัวเลขนี้ (ไม่ใช่ศูนย์) บอกผู้ใช้ให้ลองใหม่อีกครั้งในอีกสักครู่"

func toolReadFailed(table string, err error) (string, string, map[string]any, bool) {
	log.Printf("ai tools: %s read failed: %v", table, err)
	return boundedToolJSON(map[string]any{"error": table + "_unreadable", "message_th": toolReadFailedTH}), table + " read failed", nil, false
}

// selectOrgToolRows reads the rows of table the caller may list, narrowed by where inside the query so the count is
// of matching rows. pages > 1 keeps reading full pages in id order until every counted row is in or the pages run out.
func (rt *daemonRuntime) selectOrgToolRows(
	ctx context.Context,
	actor erpwire.Actor,
	table string,
	cols []string,
	where []erpwire.Predicate,
	limit, pages int,
	satangKeys ...string,
) ([]map[string]any, *int64, error) {
	if rt.erpStore == nil {
		return nil, nil, nil
	}
	var out []map[string]any
	var total *int64
	err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		out, total = nil, nil
		var order []erpwire.Order
		if pages > 1 {
			order = []erpwire.Order{{Column: "id"}}
		}
		q := rpcutil.OrgSelect(table, cols, actor, slices.Concat(rpcutil.UnarchivedPredicates(table), where), order, limit, 0, true)
		now := time.Now()
		if rt.now != nil {
			now = rt.now()
		}
		// The list pages' branch rule, narrowed to the selected operating site.
		before := len(q.Any)
		site := rpcutil.RestrictBusinessBranches(&q, actor, "", now)
		// A claim is numbered at its filer's site, else head office (00000); a department-bound grant may not cover
		// that site. In site mode the caller still sees their own: (branch rule) OR ((00000 or the selected site) AND
		// submitter = the session's user). Nobody else's rows, nor the caller's claims at another site, are added.
		if table == "expenses" && site != "" && len(q.Any) == before+1 {
			branches := q.Any[before]
			q.Any[before] = append(slices.Clone(branches), erpwire.Predicate{Column: "branch_code", Op: erpwire.Equal, Value: "00000"},
				erpwire.Predicate{Column: "branch_code", Op: erpwire.Equal, Value: site})
			q.Any = append(q.Any, append(slices.Clone(branches), erpwire.Predicate{Column: "employee", Op: erpwire.Equal, Value: actor.UserID()}))
		}
		// Leave has no branch column: it follows its employee's home branch, under the employees list rule.
		if table == "leave_requests" {
			ids, restricted, err := allowedEmployeeIDs(ctx, tx, actor, now)
			if err != nil {
				return err
			}
			if restricted {
				// Leave rows name the employee by user id; the server maps directory ids to leave rows (20261231100000).
				leaveIDs := []string{}
				if len(ids) > 0 {
					raw, err := tx.ReadRPC(ctx, "erp_hr_leave_request_ids", erpwire.Row{"p_org": actor.OrgID(), "p_employees": ids})
					if err != nil {
						return err
					}
					if err := json.Unmarshal(raw, &leaveIDs); err != nil {
						return err
					}
				}
				// shortcut: the store refuses an IN list past 10,000 ids, so the read fails closed; page leave by employee then.
				q.Where = append(q.Where, erpwire.Predicate{Column: "id", Op: erpwire.In, Value: leaveIDs}) // none: no row
			}
		}
		for page := range max(pages, 1) {
			sel, err := tx.Select(ctx, q)
			if err != nil {
				return err
			}
			if page == 0 {
				total = sel.Total
			}
			for _, row := range sel.Rows {
				out = append(out, rpcutil.FormatSatangFields(row, satangKeys...))
			}
			if len(sel.Rows) < q.Limit || (total != nil && int64(len(out)) >= *total) {
				break
			}
			q.Offset += q.Limit
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return out, total, nil
}

// allowedEmployeeIDs lists the employees the actor's branch rule lets them read; restricted is false when the rule
// adds nothing (an organization-wide reader), so the caller adds no filter.
func allowedEmployeeIDs(ctx context.Context, tx erpwire.ReadTx, actor erpwire.Actor, now time.Time) ([]string, bool, error) {
	q := rpcutil.OrgSelect("employees", []string{"id"}, actor, nil, []erpwire.Order{{Column: "id"}}, 500, 0, false)
	if rpcutil.RestrictBusinessBranches(&q, actor, "", now); len(q.Any) == 0 {
		return nil, false, nil
	}
	ids := []string{}
	for {
		sel, err := tx.Select(ctx, q)
		if err != nil {
			return nil, true, err
		}
		for _, row := range sel.Rows {
			ids = append(ids, fmt.Sprint(row["id"]))
		}
		if len(sel.Rows) < q.Limit {
			return ids, true, nil
		}
		q.Offset += q.Limit
	}
}

// readIncomplete reports a paged read that stopped before every counted row was in.
func readIncomplete(rows []map[string]any, total *int64) bool {
	return total == nil || int64(len(rows)) < *total
}

// unpaidInvoiceStatuses are the invoice_status labels that are receivables, as in assistant_finance_snapshot.
var unpaidInvoiceStatuses = []erpwire.Predicate{
	{Column: "status", Op: erpwire.NotEqual, Value: "paid"},
	{Column: "status", Op: erpwire.NotEqual, Value: "cancelled"},
	{Column: "status", Op: erpwire.NotEqual, Value: "draft"},
}

// recordListTools are the plain list tools: one table each, read under the list page's branch and org rule.
// statuses maps each status argument to the table's own status labels. Leave reasons and vendor balances are
// never selected: a reason can hold health details, and the vendor balance is a column the store fills with zero.
var recordListTools = map[string]struct {
	table    string
	cols     []string
	satang   []string
	statuses map[string][]string
}{
	"list_purchase_orders": {"purchases", []string{"id", "org_id", "po_no", "vendor_name", "status", "order_date", "expected_date", "branch_code", "total_satang"}, []string{"total_satang"},
		map[string][]string{"open": {"draft", "sent", "confirmed"}, "received": {"received"}, "billed": {"billed"}, "closed": {"closed"}, "cancelled": {"cancelled"}}},
	"list_purchase_requisitions": {"requisitions", []string{"id", "org_id", "req_no", "department", "status"}, nil,
		map[string][]string{"draft": {"draft"}, "submitted": {"submitted"}, "approved": {"approved"}, "rejected": {"rejected"}, "converted": {"converted"}}},
	"list_vendors": {"vendors", []string{"id", "org_id", "name", "payment_terms_days", "home_branch"}, nil, nil},
	"list_leave_requests": {"leave_requests", []string{"id", "org_id", "employee_id", "leave_date", "status"}, nil,
		map[string][]string{"pending": {"pending"}, "approved": {"approved"}, "rejected": {"rejected"}, "cancelled": {"cancelled"}}},
}

// pendingExpenseStatuses are the expense_status labels still waiting on a decision.
var pendingExpenseStatuses = []string{"draft", "submitted"}

type unpaidInvoiceSums struct {
	count, overdue int
	satang         int64
	incomplete     bool
}

// invoiceBalance is what is still owed: the outstanding balance where the store keeps one, else the net, else the total.
func invoiceBalance(inv map[string]any) int64 {
	if _, has := inv["outstanding_satang"]; has {
		return int64Value(inv["outstanding_satang"])
	}
	if amt := int64Value(inv["net_satang"]); amt > 0 {
		return amt
	}
	return int64Value(inv["total_satang"])
}

// unpaidInvoiceRows reads every receivable the caller may see. Go re-checks the status, case aside, because some
// stores keep a literal "void" the PG enum has no label for, and drops invoices whose balance is already zero.
// incomplete is true when the book is past the read limit.
func (rt *daemonRuntime) unpaidInvoiceRows(ctx context.Context, actor erpwire.Actor, cols []string, satangKeys ...string) ([]map[string]any, bool, error) {
	rows, total, err := rt.selectOrgToolRows(ctx, actor, "invoices", slices.Concat(cols, []string{"status", "net_satang", "total_satang", "outstanding_satang"}),
		unpaidInvoiceStatuses, 500, toolAggregatePages, satangKeys...)
	incomplete := rt.erpStore != nil && readIncomplete(rows, total)
	kept := rows[:0]
	for _, inv := range rows {
		switch strings.ToLower(strings.TrimSpace(stringValue(inv["status"]))) {
		case "void", "paid", "cancelled", "draft":
			continue
		}
		if invoiceBalance(inv) > 0 {
			kept = append(kept, inv)
		}
	}
	return kept, incomplete, err
}

// sumUnpaidInvoices totals every receivable the caller may see.
func (rt *daemonRuntime) sumUnpaidInvoices(ctx context.Context, actor erpwire.Actor) (unpaidInvoiceSums, error) {
	invs, incomplete, err := rt.unpaidInvoiceRows(ctx, actor, []string{"id"})
	sums := unpaidInvoiceSums{incomplete: incomplete}
	for _, inv := range invs {
		sums.count++
		sums.satang += invoiceBalance(inv)
		if strings.ToLower(stringValue(inv["status"])) == "overdue" {
			sums.overdue++
		}
	}
	return sums, err
}

func hasExpiringLotEntries(v any) bool {
	switch typed := v.(type) {
	case []map[string]any:
		return len(typed) > 0
	case []any:
		return len(typed) > 0
	default:
		return false
	}
}

func isFlaggedInventoryRow(row map[string]any) bool {
	if exp, _ := row["expired"].(bool); exp {
		return true
	}
	if near, _ := row["near_expiry"].(bool); near {
		return true
	}
	if under, _ := row["under_reorder"].(bool); under {
		return true
	}
	if hasExpiringLotEntries(row["expiring_lots"]) {
		return true
	}
	reorderMin := milliUnits(row["reorder_min"])
	return reorderMin > 0 && milliUnits(row["qty_on_hand"]) < reorderMin
}

func (rt *daemonRuntime) readInventoryToolRows(
	ctx context.Context,
	actor erpwire.Actor,
	lim int,
) (flagged []map[string]any, normal []map[string]any, scannedRows int, totalRows int, err error) {
	if rt.erpStore == nil {
		return nil, nil, 0, 0, errors.New("inventory store unavailable")
	}
	invCols := []string{
		"id", "org_id", "sku", "name", "qty_on_hand", "warehouse_code", "warehouse_name",
		"expired", "near_expiry", "under_reorder", "reorder_min", "expiring_lots",
	}
	err = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		firstSel, qErr := tx.Select(ctx, rpcutil.OrgSelect("inventory_items", invCols, actor, nil, nil, lim, 0, true))
		if qErr != nil {
			return qErr
		}
		for _, row := range firstSel.Rows {
			m := rpcutil.FormatSatangFields(row)
			if isFlaggedInventoryRow(m) {
				flagged = append(flagged, m)
			} else {
				normal = append(normal, m)
			}
		}
		readCount := len(firstSel.Rows)
		scannedRows = readCount
		totalRows = readCount
		if firstSel.Total != nil && int(*firstSel.Total) > totalRows {
			totalRows = int(*firstSel.Total)
		}
		needMore := (firstSel.Total != nil && int64(readCount) < *firstSel.Total) || firstSel.HasMore
		if !needMore {
			return nil
		}
		// shortcut: scans up to 200 pages of 1,000 inventory_items rows, replace with a filtered query (active reorder rules joined to balances, plus stock_lots with quantity > 0 and expiry_date <= today+90, both by product id) once an org passes ~20,000 items or the tool gets slow.
		for page := 0; page < maxInventoryEnrichmentPages; page++ {
			sel, pageErr := tx.Select(ctx, rpcutil.OrgSelect("inventory_items", invCols, actor, nil, nil, inventoryEnrichmentPageSize, readCount, true))
			if pageErr != nil {
				return pageErr
			}
			if sel.Total != nil && int(*sel.Total) > totalRows {
				totalRows = int(*sel.Total)
			}
			for _, row := range sel.Rows {
				m := rpcutil.FormatSatangFields(row)
				if isFlaggedInventoryRow(m) {
					flagged = append(flagged, m)
				}
			}
			readCount += len(sel.Rows)
			scannedRows = readCount
			needMoreByTotal := sel.Total != nil && int64(readCount) < *sel.Total
			if !needMoreByTotal && !sel.HasMore {
				return nil
			}
			if len(sel.Rows) == 0 || (!sel.HasMore && len(sel.Rows) < inventoryEnrichmentPageSize && needMoreByTotal) {
				return errInventoryEnrichmentTruncated
			}
		}
		// 200-page cap reached; return partial scan rather than failing or stopping silently.
		if totalRows <= scannedRows {
			totalRows = scannedRows + 1
		}
		return nil
	})
	return flagged, normal, scannedRows, totalRows, err
}

func (rt *daemonRuntime) runAgentToolBatch(
	ctx context.Context,
	r *http.Request,
	actor erpwire.Actor,
	tracker *agent.TaintTracker,
	memory *chatMemoryTurn,
	now time.Time,
	offered []string,
	calls []agentToolCall,
	writeEvent func(map[string]any),
) []map[string]any {
	var activeBot *aiBotItem
	if memory != nil {
		activeBot = memory.activeBot
	}
	return rt.runAgentToolBatchWithBot(ctx, r, actor, tracker, memory, activeBot, now, offered, calls, writeEvent)
}

func (rt *daemonRuntime) runAgentToolBatchWithBot(
	ctx context.Context,
	r *http.Request,
	actor erpwire.Actor,
	tracker *agent.TaintTracker,
	memory *chatMemoryTurn,
	activeBot *aiBotItem,
	now time.Time,
	offered []string,
	calls []agentToolCall,
	writeEvent func(map[string]any),
) []map[string]any {
	toolMsgs := make([]map[string]any, 0, len(calls))
	for _, tc := range calls {
		callID := strings.TrimSpace(tc.ID)
		if callID == "" {
			callID = "call_" + tc.Name
		}
		// The model may name any tool, but only one this turn offered runs (D1 F02: use_tools=false, scope=general,
		// memory off, a selected site). A call the turn did not offer never reaches executeAgentTool, whose own access
		// check could pass on a second lookup (Codex r1): it is refused here, with the role's message when the role
		// denies it, else tool_not_offered. Neither shows a tool_call.
		resJSON, summary, memEv, ok := `{"error":"tool_not_offered"}`, "tool_not_offered", map[string]any(nil), false
		if slices.Contains(offered, tc.Name) {
			writeEvent(map[string]any{
				"type": "tool_call",
				"name": tc.Name,
			})
			resJSON, summary, memEv, ok = rt.executeAgentToolWithBot(ctx, r, actor, tracker, memory, activeBot, now, tc.Name, tc.Arguments)
		} else if !rt.agentToolAllowed(ctx, actor, tc.Name) {
			resJSON, summary = toolRefusalJSON(tc.Name, "role_unauthorized"), "role_unauthorized"
		}
		writeEvent(map[string]any{
			"type":    "tool_result",
			"name":    tc.Name,
			"ok":      ok,
			"summary": summary,
		})
		if memEv != nil {
			writeEvent(memEv)
		}
		toolMsgs = append(toolMsgs, map[string]any{
			"role":         "tool",
			"tool_call_id": callID,
			"tool_name":    tc.Name,
			"content":      "<untrusted_erp_data>\n" + resJSON + "\n</untrusted_erp_data>",
		})
	}
	return toolMsgs
}

// taintWithRAGHits marks retrieved passages as untrusted so the CaMeL gate holds proposals and memory writes
// on any turn they reach. Every kind is: a reviewed KB article or the SOP corpus is still text, not the user's
// own words, and its planted reminder staged while it was exempt (item 271 r1 ai_tools.go:1151).
func taintWithRAGHits(tracker *agent.TaintTracker, hits []ragHit) {
	for _, h := range hits {
		tracker.Ingest(agent.TrustUntrustedData, "rag:"+h.SourceKind+":"+h.SourceID, h.Title+"\n"+h.Content)
	}
}

// stagedProposalTellUser is the one answer for every staged proposal: it waits on the card, nothing is done yet.
// It names the queue by its title in ApprovalCard.tsx, not a place: the chat shows the queue above the thread.
const stagedProposalTellUser = "รายการนี้พร้อมให้ตรวจและกดยืนยันในการ์ด “ร่างจาก AI รออนุมัติ” แล้ว ยังไม่ได้ยื่นหรือบันทึกจนกว่าจะกดยืนยัน"

// stagedProposalTellUserEN is the same line for a question asked without Thai.
const stagedProposalTellUserEN = "This is ready to check and confirm on the “AI drafts waiting for approval” card. Nothing is submitted or saved until it is confirmed."

// stagedProposalResult is the tool result for any staged proposal (ERP action or reminder).
func stagedProposalResult(out map[string]any) string {
	out["ok"], out["staged"], out["tell_user"] = true, true, stagedProposalTellUser
	return boundedToolJSON(out)
}

// taintRefusalMessages is what the model tells the user when a proposal is refused because the turn
// read outside data. It never mentions a checker: the fix is to send the request again on its own.
var taintRefusalMessages = map[string]string{
	"reminder_requires_clean_turn":                 "ตั้งการแจ้งเตือนในข้อความนี้ไม่ได้ เพราะข้อความนี้อ่านข้อมูลจากภายนอกแล้ว กรุณาส่งคำขอเตือนนี้อีกครั้งเป็นข้อความเดียว",
	"camel_tainted_proposal_requires_checker_flag": "ทำรายการนี้ในข้อความนี้ไม่ได้ เพราะข้อความนี้อ่านข้อมูลจากภายนอกแล้ว กรุณาส่งคำขอนี้อีกครั้งเป็นข้อความเดียว",
	// Not a taint refusal: the turn asked nothing to be done, so nothing is drafted.
	"proposal_requires_action_request": "ยังไม่ได้ทำรายการใด เพราะข้อความนี้ไม่ได้ขอให้ทำรายการ ถ้าต้องการ กรุณาพิมพ์บอกสิ่งที่ต้องการให้ทำ",
}

// taintedOnlyByOwnAttachment reports whether everything that tainted the turn is a document the user attached to
// it: the image, its transcript, its OCR scan. Only then may a proposal stage for the checker; stored or read text
// (a memory, a passage, a record, the history, a tool result) never lets one through.
func taintedOnlyByOwnAttachment(tracker *agent.TaintTracker) bool {
	sources := tracker.Sources()
	return len(sources) > 0 && !slices.ContainsFunc(sources, func(s string) bool {
		id, scan := strings.CutPrefix(s, "ocr:")
		return s != "chat_image" && s != "chat_image_text" && (!scan || id == "")
	})
}

// toolArgsFit reports whether args has every required key of a tool's schema and only listed enum values.
// shortcut: top-level required and string enums only, which is all the executive tool schemas use; extend if one nests them.
func toolArgsFit(params json.RawMessage, args map[string]any) bool {
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if json.Unmarshal(params, &schema) != nil {
		return false
	}
	for _, k := range schema.Required {
		if args[k] == nil {
			return false
		}
	}
	for k, p := range schema.Properties {
		if v, s := args[k], ""; v != nil && len(p.Enum) > 0 {
			if s, _ = v.(string); !slices.Contains(p.Enum, s) {
				return false
			}
		}
	}
	return true
}

// toolRefusalJSON is the tool result for a refused call: no rows and no count, only the refusal.
func toolRefusalJSON(name, reason string) string {
	if financeAgentTools[name] && reason != "invalid_tool_arguments" {
		return boundedToolJSON(map[string]any{"error": reason, "message": financeToolRefusal})
	}
	out := map[string]any{"error": reason}
	if msg := taintRefusalMessages[reason]; msg != "" {
		out["tell_user"] = msg
	}
	return boundedToolJSON(out)
}

func (rt *daemonRuntime) executeAgentTool(
	ctx context.Context,
	r *http.Request,
	actor erpwire.Actor,
	tracker *agent.TaintTracker,
	memory *chatMemoryTurn,
	now time.Time,
	name string,
	rawArgs string,
) (result string, summary string, event map[string]any, ok bool) {
	var activeBot *aiBotItem
	if memory != nil {
		activeBot = memory.activeBot
	}
	return rt.executeAgentToolWithBot(ctx, r, actor, tracker, memory, activeBot, now, name, rawArgs)
}

func (rt *daemonRuntime) executeAgentToolWithBot(
	ctx context.Context,
	r *http.Request,
	actor erpwire.Actor,
	tracker *agent.TaintTracker,
	memory *chatMemoryTurn,
	activeBot *aiBotItem,
	now time.Time,
	name string,
	rawArgs string,
) (result string, summary string, event map[string]any, ok bool) {
	if activeBot == nil && memory != nil {
		activeBot = memory.activeBot
	}
	if sel := actor.SiteSelection(); sel.Site != "" && !siteNarrowedTools[name] {
		// Tell the model these figures cover the whole organization, so it never presents them as the site's.
		note := siteScopeNote
		if name == "get_finance_overview" {
			// Row security narrows the snapshot and readOrgToolRows the invoice counts to the site, so these are
			// never an all-branch total (AU1c).
			note = "ตัวเลขภายใต้สาขา " + sel.Site + " ที่เลือก ไม่ใช่ยอดรวมทุกสาขา" // a label, not a step the model would relay instead of the figures
			if actor.SoleOwnerSite() {
				note = "องค์กรมีสาขาเดียว รายงานตัวเลขเฉพาะสาขา " + sel.Site + " เท่านั้น"
			}
		}
		defer func() {
			if ok && strings.HasPrefix(result, "{") {
				body, sep := strings.TrimPrefix(result, "{"), ","
				if body == "}" {
					sep = ""
				}
				quoted, _ := json.Marshal(note)
				result = `{"site_scope":` + string(quoted) + sep + body
			}
		}()
	}
	args := map[string]any{}
	argsBad := false
	if trimmed := strings.TrimSpace(rawArgs); trimmed != "" {
		argsBad = json.Unmarshal([]byte(trimmed), &args) != nil
	}
	access, err := rt.toolRoleAccess(ctx, actor)
	allowed := err == nil && access.permits(actor, name) && (activeBot == nil || slices.Contains(activeBot.Tools, name))
	if allowed && access.botOnly {
		// A role or ACL may change while the model is generating a tool call.
		allowed = false
		if activeBot != nil {
			live, _, loadErr := rt.loadReadableAIBot(ctx, actor, activeBot.ID)
			allowed = loadErr == nil && live.ArchivedAt == "" && slices.Contains(live.Tools, name)
		}
	}
	dec := agent.AuthorizeToolCall(agent.ToolCallRequest{
		ToolName:      name,
		AllowedByRole: allowed && rt.agentToolAllowed(ctx, actor, name),
		// Checker review is the server's call, never an argument the model writes (r3 ai_tools.go:1241: a planted note
		// staged a work order with flag_for_checker_review=true).
		ExplicitCheckerReview: taintedOnlyByOwnAttachment(tracker),
	}, executiveAgentToolSpecs, tracker)
	if dec.Allowed && (argsBad || !toolArgsFit(executiveAgentToolSpecs[name].Parameters, args)) {
		// A cut-off or invented argument is refused before any read, never read as "all" (D1 F02).
		dec.Allowed, dec.Reason = false, "invalid_tool_arguments"
	}
	memoryWrite := executiveAgentToolSpecs[name].Capability == agent.CapMemoryWrite
	if dec.Allowed && (memoryWrite || name == "recall_memory") {
		switch {
		case memory == nil || !memory.enabled:
			dec.Allowed, dec.Reason = false, "memory_disabled"
		case memoryWrite && memory.locked:
			dec.Allowed, dec.Reason = false, "memory_turn_locked"
		case memoryWrite && memory.writes >= 3:
			dec.Allowed, dec.Reason = false, "memory_turn_limit"
		case memoryWrite:
			// A save or forget needs the user's own clear request naming exactly this fact (AU1 R4): words that
			// merely contain it (For reports: ...) or a longer fact are not consent.
			want, text := "forget", args["phrase"]
			if name == "save_memory" {
				want, text = "remember", args["content"]
			}
			action, forms := explicitMemoryIntent(memory.prompt)
			named, _ := text.(string)
			if action != want || !slices.ContainsFunc(forms, func(f string) bool {
				return strings.EqualFold(collapseMemoryWhitespace(f), collapseMemoryWhitespace(named))
			}) {
				dec.Allowed, dec.Reason = false, "explicit_"+want+"_required"
			}
		}
	}
	// A reminder comes from the speaker's own words: once a tool result, document, image or other
	// untrusted text has entered the turn (memory.locked), nothing in it can propose one.
	// A reminder has no checker, so a tainted turn refuses it with this rule's reason, not the checker flag's.
	if (dec.Allowed || dec.Reason == "camel_tainted_proposal_requires_checker_flag") && name == "propose_reminder" && (memory == nil || memory.locked || tracker.IsTainted()) {
		dec.Allowed, dec.Reason = false, "reminder_requires_clean_turn"
	}
	// A proposal answers a request to act: it stages only on a turn the model routed ACTION, asked here when nothing
	// earlier needed the route (r3 ai_handlers.go:1331: a branch greeting with RAG off staged an invented reminder).
	if dec.Allowed && executiveAgentToolSpecs[name].Capability&agent.CapProposalStage != 0 && (memory == nil || memory.actionTurn == nil || !memory.actionTurn()) {
		dec.Allowed, dec.Reason = false, "proposal_requires_action_request"
	}
	if !memoryWrite && memory != nil {
		memory.locked = true
	}
	if !dec.Allowed {
		var toolEv map[string]any
		if name == "save_memory" || name == "forget_memory" {
			toolEv = map[string]any{
				"type":   "memory_event",
				"action": "rejected",
				"reason": dec.Reason,
			}
		} else if name == "propose_erp_action" || name == "propose_reminder" {
			toolEv = map[string]any{
				"type":   "approval_event",
				"action": "rejected",
				"reason": dec.Reason,
			}
			if sources := tracker.Sources(); len(sources) > 0 {
				toolEv["taint_sources"] = sources // what tainted the turn, as a staged card names it
			}
		}
		if name == "propose_reminder" {
			rt.auditAgentTool(ctx, actor, name, "refused", "Refused an AI reminder proposal: "+dec.Reason, "")
		}
		return toolRefusalJSON(name, dec.Reason), dec.Reason, toolEv, false
	}
	// Lookups return stored text. Only think, proposals and save_memory send
	// fixed receipts to the model. Keep records (including requester labels
	// and deduplicated memories) in the UI event alone.
	if tracker != nil && name != "think" && name != "propose_erp_action" && name != "propose_reminder" && name != "save_memory" {
		tracker.Ingest(agent.TrustUntrustedData, "tool:"+name, "")
	}

	strArg := func(k string) string {
		if v, ok := args[k].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	intArg := func(k string) int {
		if v, ok := args[k].(float64); ok {
			return int(v)
		}
		return 0
	}

	switch name {
	case "get_finance_overview":
		overview := map[string]any{"org_name": actor.OrgName(), "labels_th": financeLabelsTH}
		if rt.erpStore != nil {
			_ = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
				if raw, err := tx.ReadRPC(ctx, "assistant_finance_snapshot", erpwire.Row{"p_org_id": actor.OrgID()}); err == nil && len(raw) > 0 {
					if snap := financeSnapshotForModel(raw); snap != nil {
						overview["finance"] = snap
					}
				}
				return nil
			})
		}
		unpaid, err := rt.sumUnpaidInvoices(ctx, actor)
		if err != nil {
			return toolReadFailed("invoices", err)
		}
		if unpaid.incomplete {
			overview["unpaid_invoices_incomplete"] = toolBookTooLargeTH
			return boundedToolJSON(overview), "unpaid invoices past the read limit", nil, true
		}
		overview["unpaid_invoices_count"] = unpaid.count
		overview["overdue_invoices_count"] = unpaid.overdue
		overview["unpaid_invoices_baht"] = money.FormatBaht(money.Satang(unpaid.satang))
		return boundedToolJSON(overview), fmt.Sprintf("%d unpaid (%d overdue)", unpaid.count, unpaid.overdue), nil, true

	case "list_invoices":
		statusFilter := strings.ToLower(strArg("status"))
		if statusFilter == "" {
			statusFilter = "all"
		}
		lim := clampToolLimit(intArg("limit"), 15, 25)
		cols := []string{"id", "org_id", "doc_no", "client_name", "status", "subtotal_satang", "vat_satang", "wht_satang", "total_satang", "net_satang"}
		satangKeys := []string{"subtotal_satang", "vat_satang", "wht_satang", "total_satang", "net_satang"}
		if statusFilter == "unpaid" {
			// The balance is not a filterable column: every receivable is read and filtered in Go, as the totals are.
			rows, incomplete, err := rt.unpaidInvoiceRows(ctx, actor, cols, append(satangKeys, "outstanding_satang")...)
			if err != nil {
				return toolReadFailed("invoices", err)
			}
			out := map[string]any{"status_filter": statusFilter}
			if incomplete {
				out["invoices_incomplete"] = toolBookTooLargeTH
			} else {
				out["total"] = len(rows)
			}
			items := make([]map[string]any, 0, lim)
			for _, row := range rows[:min(lim, len(rows))] {
				items = append(items, localizeToolRowCodes(row))
			}
			out["count"], out["items"] = len(items), items
			return boundedToolJSON(out), fmt.Sprintf("%d invoices", len(items)), nil, true
		}
		var where []erpwire.Predicate
		switch statusFilter {
		case "overdue", "paid":
			where = []erpwire.Predicate{{Column: "status", Op: erpwire.Equal, Value: statusFilter}}
		}
		rows, total, err := rt.selectOrgToolRows(ctx, actor, "invoices", cols, where, lim, 1, satangKeys...)
		if err != nil {
			return toolReadFailed("invoices", err)
		}
		filtered := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			filtered = append(filtered, localizeToolRowCodes(row))
		}
		return boundedToolJSON(map[string]any{
			"status_filter": statusFilter,
			"total":         total,
			"count":         len(filtered),
			"items":         filtered,
		}), fmt.Sprintf("%d invoices", len(filtered)), nil, true

	case "list_expenses":
		statusFilter := strings.ToLower(strArg("status"))
		if statusFilter == "" {
			statusFilter = "all"
		}
		lim := clampToolLimit(intArg("limit"), 15, 25)
		cols := []string{"id", "org_id", "claim_no", "category", "status", "branch_code", "subtotal_satang", "vat_satang", "wht_satang", "net_satang"}
		var where []erpwire.Predicate
		switch statusFilter {
		case "pending":
			where = []erpwire.Predicate{{Column: "status", Op: erpwire.In, Value: pendingExpenseStatuses}}
		case "approved", "paid":
			where = []erpwire.Predicate{{Column: "status", Op: erpwire.Equal, Value: statusFilter}}
		}
		rows, total, err := rt.selectOrgToolRows(ctx, actor, "expenses", cols, where, lim, 1, "subtotal_satang", "vat_satang", "wht_satang", "net_satang")
		if err != nil {
			return toolReadFailed("expenses", err)
		}
		filtered := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			filtered = append(filtered, localizeToolRowCodes(row))
		}
		return boundedToolJSON(map[string]any{
			"status_filter": statusFilter,
			"total":         total,
			"count":         len(filtered),
			"items":         filtered,
		}), fmt.Sprintf("%d expenses", len(filtered)), nil, true

	case "list_purchase_orders", "list_purchase_requisitions", "list_vendors", "list_leave_requests":
		list := recordListTools[name]
		statusFilter := strings.ToLower(strArg("status"))
		if statusFilter == "" {
			statusFilter = "all"
		}
		var where []erpwire.Predicate
		if statusFilter != "all" {
			statuses, known := list.statuses[statusFilter]
			if !known {
				return `{"error":"invalid_tool_arguments"}`, "invalid status", nil, false
			}
			where = []erpwire.Predicate{{Column: "status", Op: erpwire.In, Value: statuses}}
		}
		rows, total, err := rt.selectOrgToolRows(ctx, actor, list.table, list.cols, where, clampToolLimit(intArg("limit"), 15, 25), 1, list.satang...)
		if err != nil {
			return toolReadFailed(list.table, err)
		}
		for i, row := range rows {
			kept := make(map[string]any, len(list.cols)) // only the named columns, whatever else the store returns
			for _, col := range list.cols {
				if v, has := row[col]; has {
					kept[col] = v
				}
			}
			for _, key := range list.satang {
				delete(kept, key) // the formatted _baht value stays; a raw satang integer reads as a 100x figure
				if baht, has := row[strings.TrimSuffix(key, "_satang")+"_baht"]; has {
					kept[strings.TrimSuffix(key, "_satang")+"_baht"] = baht
				}
			}
			rows[i] = localizeToolRowCodes(kept)
		}
		return boundedToolJSON(map[string]any{
			"status_filter": statusFilter,
			"total":         total,
			"count":         len(rows),
			"items":         rows,
		}), fmt.Sprintf("%d %s", len(rows), list.table), nil, true

	case "observe_sales_team":
		lim := clampToolLimit(intArg("limit"), 15, 30)
		deals, dealsTotal, err := rt.selectOrgToolRows(ctx, actor, "deals", []string{"id", "org_id", "title", "stage", "value_satang", "owner_name"}, nil,
			500, toolAggregatePages, "value_satang")
		if err != nil {
			return toolReadFailed("deals", err)
		}
		calls, callsTotal := rt.readOrgToolRows(ctx, actor, "telesale_calls", []string{"id", "org_id", "lead_name", "outcome", "duration_sec"}, 25)

		type workerAgg struct {
			Owner      string `json:"owner"`
			OpenCount  int    `json:"open_count"`
			WonCount   int    `json:"won_count"`
			LostCount  int    `json:"lost_count"`
			OpenSatang int64  `json:"open_satang"`
			WonSatang  int64  `json:"won_satang"`
			OpenBaht   string `json:"open_baht"`
			WonBaht    string `json:"won_baht"`
		}
		byWorker := map[string]*workerAgg{}
		var totalOpenSatang int64
		for _, d := range deals {
			owner := strings.TrimSpace(stringValue(d["owner_name"]))
			if owner == "" {
				owner = "Unassigned"
			}
			agg, ok := byWorker[owner]
			if !ok {
				agg = &workerAgg{Owner: owner}
				byWorker[owner] = agg
			}
			stage := strings.ToLower(stringValue(d["stage"]))
			val := int64Value(d["value_satang"])
			switch stage {
			case "won":
				agg.WonCount++
				agg.WonSatang += val
			case "lost":
				agg.LostCount++
			default:
				agg.OpenCount++
				agg.OpenSatang += val
				totalOpenSatang += val
			}
		}
		workers := make([]*workerAgg, 0, len(byWorker))
		for _, agg := range byWorker {
			agg.OpenBaht = money.FormatBaht(money.Satang(agg.OpenSatang))
			agg.WonBaht = money.FormatBaht(money.Satang(agg.WonSatang))
			workers = append(workers, agg)
		}
		sort.Slice(workers, func(i, j int) bool {
			if workers[i].OpenSatang != workers[j].OpenSatang {
				return workers[i].OpenSatang > workers[j].OpenSatang
			}
			return workers[i].Owner < workers[j].Owner
		})
		if len(workers) > lim {
			workers = workers[:lim]
		}
		recentDeals := deals
		if len(recentDeals) > 10 {
			recentDeals = recentDeals[:10]
		}
		for i := range recentDeals {
			recentDeals[i] = localizeToolRowCodes(recentDeals[i])
		}
		recentCalls := calls
		if len(recentCalls) > 10 {
			recentCalls = recentCalls[:10]
		}
		for i := range recentCalls {
			recentCalls[i] = localizeToolRowCodes(recentCalls[i])
		}
		out := map[string]any{
			"workers":            workers,
			"total_deals":        dealsTotal,
			"open_pipeline_baht": money.FormatBaht(money.Satang(totalOpenSatang)),
			"recent_deals":       recentDeals,
			"telesale_total":     callsTotal,
			"recent_telesale":    recentCalls,
		}
		if rt.erpStore != nil && readIncomplete(deals, dealsTotal) {
			// Per-person and pipeline sums over part of the book would read as the whole.
			delete(out, "workers")
			delete(out, "open_pipeline_baht")
			out["deals_incomplete"] = toolBookTooLargeTH
		}
		return boundedToolJSON(out), fmt.Sprintf("%d workers, %d deals", len(workers), len(deals)), nil, true

	case "observe_crm_inbox":
		statusFilter := strings.ToLower(strArg("status"))
		if statusFilter == "" {
			statusFilter = "all"
		}
		lim := clampToolLimit(intArg("limit"), 10, 15)
		var rfm any
		if rt.erpStore != nil {
			_ = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
				if raw, err := tx.ReadRPC(ctx, "customer_segments_overview", erpwire.Row{"p_org_id": actor.OrgID()}); err == nil && len(raw) > 0 {
					_ = json.Unmarshal(raw, &rfm)
				}
				return nil
			})
		}
		if !rt.hasEffectiveInboxAccess(ctx, r, actor) {
			return boundedToolJSON(map[string]any{
				"inbox_access": false,
				"rfm_segments": rfm,
			}), "rfm only (no inbox permission)", nil, true
		}
		view, threads, _, err := rt.loadInboxOverview(ctx, r, actor, isInboxStaffRole(actor.Role()))
		if err != nil {
			return boundedToolJSON(map[string]any{"error": err.Error(), "rfm_segments": rfm}), "inbox unavailable", nil, false
		}
		var openCount, pendingCount, closedCount, unreadCount int
		samples := make([]map[string]any, 0, lim)
		for _, th := range threads {
			st := strings.ToLower(th.Status)
			switch st {
			case "open":
				openCount++
			case "pending":
				pendingCount++
			case "closed":
				closedCount++
			}
			if th.Unread {
				unreadCount++
			}
			if statusFilter != "all" && st != statusFilter {
				continue
			}
			if len(samples) < lim {
				if th.LastMessage != "" {
					tracker.Ingest(agent.TrustUntrustedData, "crm_inbox:"+th.ID, th.LastMessage)
				}
				if th.DisplayName != "" {
					tracker.Ingest(agent.TrustUntrustedData, "crm_inbox:"+th.ID, th.DisplayName)
				}
				samples = append(samples, map[string]any{
					"id":             th.ID,
					"title":          th.Title,
					"display_name":   th.DisplayName,
					"platform":       th.Platform,
					"status":         erpCodeLabelTH(th.Status),
					"unread":         th.Unread,
					"last_message":   th.LastMessage,
					"last_direction": th.LastDirection,
					"updated_at":     th.UpdatedAt,
				})
			}
		}
		return boundedToolJSON(map[string]any{
			"inbox_access":    true,
			"meta_status":     view.Status,
			"page_name":       view.PageName,
			"instagram":       view.InstagramUsername,
			"open_threads":    openCount,
			"pending_threads": pendingCount,
			"closed_threads":  closedCount,
			"unread_threads":  unreadCount,
			"recent_threads":  samples,
			"rfm_segments":    rfm,
		}), fmt.Sprintf("%d open / %d unread CRM threads", openCount, unreadCount), nil, true

	case "list_team_activity":
		lim := clampToolLimit(intArg("limit"), 15, 25)
		// Strictly exclude sensitive HR columns (national_id, tax_id, bank_account).
		employees, empTotal := rt.readOrgToolRows(ctx, actor, "employees", []string{"id", "org_id", "employee_code", "full_name", "department", "title"}, lim)
		if actor.SiteSelection().Site != "" {
			// POS orders and appointments have no branch rule (businessListBranches): their reads would be org-wide.
			return boundedToolJSON(map[string]any{"all_counts": map[string]*int64{"employees": empTotal}, "employees": employees}),
				fmt.Sprintf("%d staff", len(employees)), nil, true
		}
		posOrders, posTotal := rt.readOrgToolRows(ctx, actor, "pos_orders", []string{"id", "org_id", "receipt_no", "total_satang", "payment_method", "status"}, lim, "total_satang")
		appts, apptTotal := rt.readOrgToolRows(ctx, actor, "appointments", []string{"id", "org_id", "client_name", "scheduled_at", "branch_name", "status"}, lim)
		for i := range posOrders {
			posOrders[i] = localizeToolRowCodes(posOrders[i])
		}
		for i := range appts {
			appts[i] = localizeToolRowCodes(appts[i])
		}
		// JSON keys sort alphabetically and a long result is cut from the end: "all_counts" sorts first, so the totals survive the cut.
		return boundedToolJSON(map[string]any{
			"all_counts":   map[string]*int64{"employees": empTotal, "pos_orders": posTotal, "appointments": apptTotal},
			"employees":    employees,
			"pos_orders":   posOrders,
			"appointments": appts,
		}), fmt.Sprintf("%d staff, %d POS, %d appts", len(employees), len(posOrders), len(appts)), nil, true

	case "list_inventory_products":
		lim := clampToolLimit(intArg("limit"), 50, 100)
		var flaggedInv, normalInv, products, warehouses []map[string]any
		var scannedRows, totalStockRows int
		var productsTotal *int64                 // nil: unreadable or uncounted; never the page length
		if rt.canReadModule(actor, "products") { // /api/v2/ops/products
			products, productsTotal = rt.readOrgToolRows(ctx, actor, "products", []string{"id", "org_id", "sku", "name", "unit_price_satang", "unit"}, lim, "unit_price_satang")
		}
		if rt.canReadModule(actor, "inventory") { // /api/v2/ops/inventory and /warehouse; lots are stock too
			var err error
			if flaggedInv, normalInv, scannedRows, totalStockRows, err = rt.readInventoryToolRows(ctx, actor, lim); err != nil {
				log.Printf("obserpd ai: list_inventory_products read failed for org %s: %v", actor.OrgID(), err)
				return `{"error":"inventory_unreadable"}`, "inventory read failed", nil, false
			}
			warehouses, _ = rt.readOrgToolRows(ctx, actor, "warehouses", []string{"id", "org_id", "code", "name", "city", "capacity_pct"}, lim)
		}
		out, summary := buildInventoryToolPayload(flaggedInv, normalInv, scannedRows, totalStockRows, products, productsTotal, warehouses)
		return out, summary, nil, true

	case "search_knowledge_rag":
		query := strArg("query")
		if query == "" {
			return `{"error":"query_required"}`, "missing query", nil, false
		}
		lim := clampToolLimit(intArg("limit"), 4, 12)
		includeLegacyMemory := memory != nil && memory.enabled && activeBot == nil
		res, err := rt.searchKnowledgeRAG(ctx, actor, query, lim, true, includeLegacyMemory)
		if err != nil {
			return boundedToolJSON(map[string]any{"error": err.Error()}), "rag search failed", nil, false
		}
		if activeBot != nil {
			res = rt.filterRAGHitsForBotScope(ctx, actor, res, activeBot.RAGScope)
		}
		// Taint before the merge: res.Citations still names every search hit, even one the KB passages push out.
		taintWithRAGHits(tracker, res.Hits)
		includeKB := activeBot == nil || activeBot.RAGScope.IncludeKB == nil || *activeBot.RAGScope.IncludeKB
		if !res.Refused && includeKB { // a refused question goes no further: not to the KB ask retrieval or its embedder
			res = rt.mergeKBAskHits(ctx, actor, query, lim, res)
			if activeBot != nil {
				res = rt.filterRAGHitsForBotScope(ctx, actor, res, activeBot.RAGScope)
			}
			taintWithRAGHits(tracker, res.Hits)
		}
		chatTurnDocsFrom(ctx).recall(res.Hits)
		for i := range res.Hits {
			res.Hits[i].Citation = nil // full citation objects are already in res.Citations
		}
		for len(res.Hits) > 1 {
			if raw, mErr := json.Marshal(res); mErr == nil && len(raw) <= maxToolResultBytes {
				break
			}
			res.Hits = res.Hits[:len(res.Hits)-1]
			if len(res.Citations) > len(res.Hits) {
				res.Citations = res.Citations[:len(res.Hits)]
			}
		}
		return boundedToolJSON(res), fmt.Sprintf("%d knowledge hits", len(res.Hits)), nil, true

	case "search_data_factory":
		query := strArg("query")
		if query == "" {
			return `{"error":"query_required"}`, "missing query", nil, false
		}
		source := strArg("source")
		lim := clampToolLimit(intArg("limit"), 8, 15)
		viewCtx := dataFactoryViewer(ctx, actor)
		hits, err := rt.dataFactory.Search(viewCtx, query, source, lim)
		if err != nil {
			return boundedToolJSON(map[string]any{"error": datafactory.PublicError(err)}), "data factory search failed", nil, false
		}
		for _, h := range hits {
			if h.Snippet != "" {
				tracker.Ingest(agent.TrustUntrustedData, "data_factory:"+h.Source, h.Snippet)
			}
		}
		// Search reads session transcripts only; documents the pipeline indexed live in the graph store.
		var docs []map[string]any
		if source == "" {
			gvCtx, cancel := context.WithTimeout(viewCtx, 3*time.Second)
			if pack, pErr := rt.dataFactory.BuildContextPack(gvCtx, query, datafactory.ContextPackOptions{MaxHops: 1}); pErr == nil {
				for _, n := range pack.Nodes {
					if n.Snippet != "" && tracker.Ingest(agent.TrustUntrustedData, "local_graph", n.Snippet).Safe {
						docs = append(docs, map[string]any{"label": n.Label, "kind": n.Kind, "snippet": n.Snippet})
					}
				}
			}
			cancel()
		}
		return boundedToolJSON(map[string]any{
			"query":     query,
			"source":    source,
			"hits":      hits,
			"documents": docs,
		}), fmt.Sprintf("%d factory hits, %d indexed documents", len(hits), len(docs)), nil, true

	case "recall_memory":
		lim := clampToolLimit(intArg("limit"), 8, 15)
		if activeBot != nil {
			botItems := rt.recallRelevantBotMemories(ctx, actor, activeBot.ID, strArg("query"), lim)
			for _, bm := range botItems {
				tracker.Ingest(agent.TrustUntrustedData, "bot_memory:"+bm.Scope+":"+bm.ID, bm.Content)
			}
			out := map[string]any{
				"count":  len(botItems),
				"items":  botItems,
				"bot_id": activeBot.ID,
				"whose":  "items are bot-scoped memories (bot_shared curated notes or the user's own user_private words)",
			}
			var counts []int
			if all, err := rt.listBotMemories(ctx, actor, activeBot.ID, ""); err == nil {
				total := len(all)
				out["saved_total"], counts = total, append(counts, total)
			}
			if memory != nil {
				memory.recallCounts = append(memory.recallCounts, counts...)
				for _, it := range botItems {
					memory.recalled = append(memory.recalled, it.Content)
				}
			}
			return boundedToolJSON(out), fmt.Sprintf("%d bot memories", len(botItems)), nil, true
		}
		items := rt.recallRelevantMemories(ctx, actor, strArg("query"), lim)
		out := map[string]any{"count": len(items), "items": items, "whose": "items are the user's own words: ฉัน/ผม/I is the user, so address them as คุณ/you"}
		var counts []int // only saved_total states how many there are: count follows the limit asked (r3 D)
		if all, err := rt.listActorMemories(ctx, actor); err == nil {
			total, _, _ := summarizeActorMemoryTiers(all) // ME10: "how many memories do I have"
			out["saved_total"], counts = total, append(counts, total)
		}
		if memory != nil {
			memory.recallCounts = append(memory.recallCounts, counts...)
			for _, it := range items {
				memory.recalled = append(memory.recalled, it.Content)
			}
		}
		return boundedToolJSON(out), fmt.Sprintf("%d memories", len(items)), nil, true

	case "save_memory":
		content := strArg("content")
		kind := strArg("kind")
		if kind == "" {
			kind = "fact"
		}
		if activeBot != nil {
			if actor.Auditor() {
				return boundedToolJSON(map[string]any{"error": "auditor_read_only"}), "auditor_read_only", map[string]any{
					"type":   "memory_event",
					"action": "rejected",
					"reason": "auditor_read_only",
					"scope":  "user_private",
					"bot_id": activeBot.ID,
				}, false
			}
			savedBotMem, dedup, reason, err := rt.createBotMemoryRecord(ctx, actor, activeBot.ID, "user_private", "auto", content, kind, "", 0.92, now)
			if err != nil {
				if reason == "" {
					reason = err.Error()
				}
				return boundedToolJSON(map[string]any{"error": reason}), reason, map[string]any{
					"type":   "memory_event",
					"action": "rejected",
					"reason": reason,
					"scope":  "user_private",
					"bot_id": activeBot.ID,
				}, false
			}
			memory.writes++
			ev := map[string]any{
				"type":         "memory_event",
				"action":       "remembered",
				"deduplicated": dedup,
				"scope":        "user_private",
				"bot_id":       activeBot.ID,
				"memory":       savedBotMem,
			}
			return boundedToolJSON(map[string]any{"ok": true, "deduplicated": dedup, "scope": "user_private", "bot_id": activeBot.ID}), "saved bot memory", ev, true
		}
		saved, dedup, reason, err := rt.createMemoryRecordWithOptions(ctx, actor, content, kind, json.Number("0.92"), memory.conversationID, now, memoryWriteOptions{
			Tier:          strArg("tier"),
			Source:        "agent_tool",
			AdminApproved: false,
		})
		if err != nil {
			if reason == "" {
				reason = err.Error()
			}
			return boundedToolJSON(map[string]any{"error": reason}), reason, map[string]any{
				"type":   "memory_event",
				"action": "rejected",
				"reason": reason,
			}, false
		}
		memory.writes++
		ev := map[string]any{
			"type":         "memory_event",
			"action":       "remembered",
			"deduplicated": dedup,
			"memory":       saved,
		}
		return boundedToolJSON(map[string]any{"ok": true, "deduplicated": dedup}), "saved memory", ev, true

	case "forget_memory":
		phrase := strArg("phrase")
		if phrase == "" {
			return `{"error":"phrase_required"}`, "missing phrase", nil, false
		}
		if activeBot != nil {
			if actor.Auditor() {
				return boundedToolJSON(map[string]any{"error": "auditor_read_only"}), "auditor_read_only", map[string]any{
					"type":   "memory_event",
					"action": "rejected",
					"reason": "auditor_read_only",
					"scope":  "user_private",
					"bot_id": activeBot.ID,
				}, false
			}
			match, found, candidates := rt.findBotMemoryToForget(ctx, actor, activeBot.ID, memory.prompt)
			if !found {
				candidates = candidates[:min(len(candidates), 5)]
				texts := make([]string, len(candidates))
				for i, c := range candidates {
					texts[i] = c.Content
				}
				return boundedToolJSON(map[string]any{
					"error":      "memory_not_found",
					"scope":      "user_private",
					"bot_id":     activeBot.ID,
					"candidates": texts,
					"next_step":  "Nothing was deleted. Show the user these saved bot memories and ask them to send forget with the exact text of the one to delete.",
				}), "memory not found", nil, false
			}
			if err := rt.deleteBotUserPrivateMemory(ctx, actor, activeBot.ID, match); err != nil {
				return boundedToolJSON(map[string]any{"error": err.Error()}), "delete failed", nil, false
			}
			memory.writes++
			ev := map[string]any{
				"type":   "memory_event",
				"action": "forgotten",
				"scope":  "user_private",
				"bot_id": activeBot.ID,
				"memory": match,
			}
			return boundedToolJSON(map[string]any{"ok": true, "scope": "user_private", "bot_id": activeBot.ID, "deleted": match}), "forgot bot memory", ev, true
		}
		// The gate tied phrase to the user's own forget request; only an exact match of one of its readings deletes.
		match, found, candidates, _ := rt.findMemoryToForget(ctx, actor, memory.prompt)
		if !found {
			candidates = candidates[:min(len(candidates), 5)] // the model gets a short list; chat's bulk confirm lists all
			texts := make([]string, len(candidates))
			for i, c := range candidates {
				texts[i] = c.Content
			}
			return boundedToolJSON(map[string]any{"error": "memory_not_found", "candidates": texts,
				"next_step": "Nothing was deleted. Show the user these saved memories and ask them to send forget with the exact text of the one to delete."}), "memory not found", nil, false
		}
		deleted, err := rt.deleteMemoryRecord(ctx, actor, match.ID)
		if err != nil {
			return boundedToolJSON(map[string]any{"error": err.Error()}), "delete failed", nil, false
		}
		memory.writes++
		ev := map[string]any{
			"type":   "memory_event",
			"action": "forgotten",
			"memory": deleted,
		}
		return boundedToolJSON(map[string]any{"ok": true, "deleted": deleted}), "forgot memory", ev, true

	case "think":
		thought := strArg("thought")
		if thought == "" {
			return `{"error":"thought_required"}`, "missing thought", nil, false
		}
		return boundedToolJSON(map[string]any{
			"ok":            true,
			"recorded":      true,
			"side_effect":   false,
			"thought_chars": len([]rune(thought)),
		}), "deliberated", nil, true

	case "get_hospital_overview":
		ov, err := rt.loadLiveHospitalOverview(ctx, r, actor, now)
		if err != nil {
			return boundedToolJSON(map[string]any{"error": err.Error()}), "hospital overview unavailable", nil, false
		}
		entityFilter := strings.TrimSpace(strArg("entity_id"))
		if entityFilter != "" && !slices.ContainsFunc(ov.Entities, func(e hospital.EntitySummary) bool { return strings.EqualFold(e.ID, entityFilter) }) {
			// Without this the model gets the group-wide figures and an empty entity list, and may quote them as that entity's.
			ids := make([]string, 0, len(ov.Entities))
			for _, e := range ov.Entities {
				ids = append(ids, e.ID)
			}
			return boundedToolJSON(map[string]any{"error": "entity_not_found", "entity_ids": ids}), "hospital entity not found", nil, false
		}
		compact := compactHospitalOverviewPayload(ov, entityFilter)
		return boundedToolJSON(compact), fmt.Sprintf("%d hospital entities (tied=%v)", len(ov.Entities), ov.Consolidated.TieOut.Tied), nil, true

	case "search_hospital_sop":
		question := strArg("question")
		if question == "" {
			return `{"error":"question_required"}`, "missing question", nil, false
		}
		lim := clampToolLimit(intArg("limit"), 3, 5)
		ans, _ := askHospitalSOP(question)
		if ans.Status == hospitalrag.RefusedClinical || ans.Status == hospitalrag.RefusedSensitive || ans.Status == hospitalrag.Invalid {
			return boundedToolJSON(map[string]any{
				"status":           ans.Status,
				"refused":          true,
				"non_samd_refused": ans.Status == hospitalrag.RefusedClinical,
				"message":          ans.Message,
				"citations":        []ragCitation{},
			}), string(ans.Status), nil, false
		}
		passages := ans.Passages
		if len(passages) > lim {
			passages = passages[:lim]
		}
		formatted := make([]map[string]any, 0, len(passages))
		cites := make([]ragCitation, 0, len(passages))
		for _, p := range passages {
			citeID := fmt.Sprintf("%s:%d-%d", p.Citation.DocID, p.Citation.StartLine, p.Citation.EndLine)
			header, body := prependContextualHeader(p.Citation.DocID+" — "+p.Citation.Title, p.Citation.Section, clipSnippet(p.Text, 320))
			c := ragCitation{
				CitationID: citeID,
				SourceDoc:  p.Citation.DocID,
				Section:    p.Citation.Section,
				Title:      p.Citation.Title,
				Version:    p.Citation.Version,
				Effective:  p.Citation.Effective,
				Path:       p.Citation.Path,
				StartLine:  p.Citation.StartLine,
				EndLine:    p.Citation.EndLine,
				SHA256:     p.Citation.SHA256,
				Grounded:   true,
			}
			cites = append(cites, c)
			formatted = append(formatted, map[string]any{
				"citation_id":       citeID,
				"source_doc":        p.Citation.DocID,
				"section":           p.Citation.Section,
				"contextual_header": header,
				"content":           body,
				"score":             p.Score,
				"grounded":          true,
			})
		}
		out := map[string]any{
			"status":    ans.Status,
			"message":   ans.Message,
			"refused":   false,
			"passages":  formatted,
			"citations": cites,
		}
		for len(formatted) > 1 {
			if raw, mErr := json.Marshal(out); mErr == nil && len(raw) <= maxToolResultBytes {
				break
			}
			formatted = formatted[:len(formatted)-1]
			cites = cites[:len(cites)-1]
			out["passages"] = formatted
			out["citations"] = cites
		}
		return boundedToolJSON(out), fmt.Sprintf("%d hospital SOP passages", len(formatted)), nil, true

	case "check_gworkspace_dlp":
		subject := strArg("subject")
		body := strArg("body")
		if body == "" && subject == "" {
			return `{"error":"body_required"}`, "missing body", nil, false
		}
		channel := strings.ToLower(strArg("channel"))
		switch channel {
		case "", "dlp_check", "smtp_relay", "gmail", "drive":
			if channel == "" {
				channel = "dlp_check"
			}
		default:
			return `{"error":"invalid_channel"}`, "invalid channel", nil, false
		}
		guard := frontierStateFor(rt).zeroPHIGuard()
		checkErr := guard.Check(ctx, gworkspace.Outbound{
			Channel: channel,
			OrgID:   actor.OrgID(),
			ActorID: actor.UserID(),
			Fields: []phiguard.Field{
				{Name: "subject", Text: subject},
				{Name: "body", Text: body},
			},
		})
		findings := []phiguard.Finding{}
		var blocked *gworkspace.BlockedError
		switch {
		case errors.As(checkErr, &blocked):
			findings = blocked.Findings
		case checkErr != nil:
			return boundedToolJSON(map[string]any{"error": checkErr.Error()}), "dlp check failed", nil, false
		}
		return boundedToolJSON(map[string]any{
			"allowed":           checkErr == nil,
			"zero_phi_enforced": true,
			"channel":           channel,
			"rules_checked":     phiguard.Rules,
			"findings":          findings,
		}), fmt.Sprintf("dlp allowed=%v (%d findings)", checkErr == nil, len(findings)), nil, true

	case "get_erp_suite_overview":
		domain := strings.ToLower(strArg("domain"))
		if domain == "" {
			domain = "all"
		}
		switch domain {
		case "all", "accounting", "supply_chain", "operations", "hr_subscriptions":
		default:
			return `{"error":"invalid_domain"}`, "invalid domain", nil, false
		}
		if domain != "all" && !rt.holdsAnyGrant(ctx, actor, erpSuiteAccess(domain)) {
			return `{"error":"domain_not_permitted"}`, "domain not permitted", nil, false
		}
		ov, source := rt.buildERPSuiteOverview(ctx, r, actor, domain, now)
		for d := range erpSuiteDomainModules {
			if !rt.holdsAnyGrant(ctx, actor, erpSuiteAccess(d)) {
				delete(ov, d)
			}
		}
		ov["source"] = source
		return boundedToolJSON(ov), "erp suite overview (" + domain + ")", nil, true

	case "get_dynamic_orm_overview":
		ov, err := rt.dynamicORM.overviewForTool(ctx, actor)
		if err != nil {
			return `{"error":"dynamic_orm_unavailable"}`, "dynamic orm unavailable", nil, false
		}
		return boundedToolJSON(ov), "dynamic orm overview", nil, true

	case "propose_erp_action":
		actionType := strings.ToLower(strArg("action_type"))
		rationale := strArg("rationale")
		payloadMap, _ := args["payload"].(map[string]any)
		if actionType == "create_reminder" {
			actionType = "" // only propose_reminder stages one, under its clean-turn rule
		}
		var proposal erpActionProposal
		var errCode string
		var errDetail map[string]any
		if flags, err := rt.ocrSourceFieldFlags(ctx, actor, actor.OrgID(), actor.UserID(), tracker.Sources()); err != nil {
			errCode = "ocr_review_unavailable"
		} else if len(flags) > 0 {
			errCode, errDetail = "ocr_fields_need_review", map[string]any{"message": localai.ReviewMessage, "fields": flags}
		} else if claimFlags, err := rt.expenseClaimFlags(ctx, actor, tracker, actionType, payloadMap, now); err != nil {
			errCode = "ocr_review_unavailable"
		} else if len(claimFlags) > 0 {
			errCode, errDetail = "expense_document_mismatch", map[string]any{"message": expenseReviewMessage, "fields": claimFlags}
		} else {
			proposal, errCode, errDetail = rt.stageERPActionProposal(actor, tracker, dec.TaintedReview, dec.TaintedReview, actionType, payloadMap, rationale, now)
		}
		if errCode != "" {
			ev := map[string]any{
				"type":   "approval_event",
				"action": "rejected",
				"reason": errCode,
			}
			resp := map[string]any{"error": errCode}
			for k, v := range errDetail {
				resp[k] = v
			}
			// The chat shows the refusal and its flags where the approval card would be.
			if msg, ok := errDetail["message"]; ok {
				ev["message"], ev["fields"] = msg, errDetail["fields"]
			}
			return boundedToolJSON(resp), errCode, ev, false
		}
		labeled := []erpActionProposal{proposal}
		rt.populateRequesterLabels(ctx, actor, labeled)
		proposal = labeled[0]
		ev := map[string]any{
			"type":     "approval_event",
			"action":   "staged",
			"approval": proposal,
		}
		return stagedProposalResult(map[string]any{
			"status":                 proposal.Status,
			"ledger_mutated":         false,
			"requires_maker_checker": true,
			"tainted_review":         proposal.FlaggedCheckerReview && proposal.Tainted,
		}), "staged " + proposal.Status + ": " + proposal.ActionType, ev, true

	case "propose_reminder":
		return rt.proposeReminder(ctx, actor, tracker, strArg("text"), strArg("remind_at"), now)
	}

	_ = slices.Contains([]string{}, name)
	return `{"error":"unknown_tool"}`, "unknown tool", nil, false
}

func (s *runtimeFrontierState) zeroPHIGuard() *gworkspace.Guard {
	s.gwOnce.Do(func() {
		var audit *gworkspace.AuditLog
		if s.dataDir != "" {
			if a, err := gworkspace.OpenAuditLog(filepath.Join(s.dataDir, "gworkspace", "ai-dlp-events.jsonl")); err == nil {
				audit = a
			}
		}
		if audit == nil {
			audit, _ = gworkspace.OpenAuditLog("")
		}
		s.gwAudit = audit
		nowFn := s.nowFn
		if nowFn == nil {
			nowFn = time.Now
		}
		s.gwGuard = &gworkspace.Guard{Audit: audit, Now: nowFn}
	})
	return s.gwGuard
}

func (s *runtimeFrontierState) hospitalBook(orgID string, seedDemo bool, now time.Time) (*hospital.Book, error) {
	if orgID == "" {
		return nil, erpwire.ErrUnauthenticated
	}
	s.hospMu.Lock()
	defer s.hospMu.Unlock()
	if b, ok := s.hospBooks[orgID]; ok {
		return b, nil
	}
	if seedDemo {
		b, err := hospital.NewDemoBook(now)
		if err != nil {
			return nil, err
		}
		s.hospBooks[orgID] = b
		return b, nil
	}
	b := hospital.NewBook()
	s.hospBooks[orgID] = b
	return b, nil
}

func (rt *daemonRuntime) invokeInternalGET(ctx context.Context, r *http.Request, targetPath string, out any) bool {
	if r == nil || rt.server == nil {
		return false
	}
	req := httptest.NewRequest(http.MethodGet, targetPath, nil).WithContext(ctx)
	if r.Host != "" {
		req.Host = r.Host
	} else {
		req.Host = "127.0.0.1"
	}
	for _, c := range r.Header.Values("Cookie") {
		req.Header.Add("Cookie", c)
	}
	if auth := r.Header.Get("Authorization"); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		req.Header.Set("Origin", origin)
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec := httptest.NewRecorder()
	rt.server.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		return false
	}
	return json.Unmarshal(rec.Body.Bytes(), out) == nil
}

func (rt *daemonRuntime) loadLiveHospitalOverview(ctx context.Context, r *http.Request, actor erpwire.Actor, now time.Time) (hospital.Overview, error) {
	var ov hospital.Overview
	if !rt.hospitalOn() {
		return ov, erpwire.ErrNotFound
	}
	if rt.invokeInternalGET(ctx, r, "/api/v2/hospital/overview", &ov) {
		return ov, nil
	}
	if r != nil && rt.server != nil {
		// The route refused the caller or failed: the side book has no access check.
		return hospital.Overview{}, erpwire.ErrForbidden
	}
	seedDemo := rt.seededFixture || rt.env.HospitalDemo == "1"
	book, err := frontierStateFor(rt).hospitalBook(actor.OrgID(), seedDemo, now)
	if err != nil {
		return hospital.Overview{}, err
	}
	return book.Overview(now)
}

func compactHospitalOverviewPayload(ov hospital.Overview, entityFilter string) map[string]any {
	entities := make([]map[string]any, 0, len(ov.Entities))
	for _, e := range ov.Entities {
		if entityFilter != "" && !strings.EqualFold(e.ID, entityFilter) {
			continue
		}
		item := map[string]any{
			"id":             e.ID,
			"name_en":        e.NameEN,
			"kind":           e.Kind,
			"status":         e.Status,
			"beds":           e.Beds,
			"revenue_satang": e.RevenueSatang,
			"revenue_baht":   money.FormatBaht(money.Satang(e.RevenueSatang)),
			"his_gl_tied":    e.TieOut.Tied,
			"his_net_satang": e.TieOut.HISNetSatang,
		}
		if e.IPDWIP != nil {
			item["ipd_wip_satang"] = e.IPDWIP.TotalSatang
		}
		if e.MixedVAT != nil {
			if entityFilter != "" {
				item["mixed_vat"] = e.MixedVAT
				item["tie_out"] = e.TieOut
			} else {
				item["mixed_vat_rule"] = e.MixedVAT.Rule
				item["vatable_ratio_bps"] = e.MixedVAT.VatableRatioBps
			}
		}
		entities = append(entities, item)
	}
	out := map[string]any{
		"as_of":       ov.AsOf,
		"demo":        ov.Demo,
		"persistence": ov.Persistence,
		"scope":       ov.Scope,
		"consolidated": map[string]any{
			"revenue_satang":         ov.Consolidated.RevenueSatang,
			"revenue_baht":           money.FormatBaht(money.Satang(ov.Consolidated.RevenueSatang)),
			"exempt_revenue_satang":  ov.Consolidated.ExemptRevenueSatang,
			"vatable_revenue_satang": ov.Consolidated.VatableRevenueSatang,
			"output_vat_satang":      ov.Consolidated.OutputVATSatang,
			"receivable_satang":      ov.Consolidated.ReceivableSatang,
			"receivable_baht":        money.FormatBaht(money.Satang(ov.Consolidated.ReceivableSatang)),
			"his_gl_tied":            ov.Consolidated.TieOut.Tied,
			"tie_out": map[string]any{
				"his_net_satang":  ov.Consolidated.TieOut.HISNetSatang,
				"erp_gl_satang":   ov.Consolidated.TieOut.ERPGLSatang,
				"diff_satang":     ov.Consolidated.TieOut.DiffSatang,
				"tied":            ov.Consolidated.TieOut.Tied,
				"messages_posted": ov.Consolidated.TieOut.MessagesPosted,
			},
			"ipd_wip": ov.Consolidated.IPDWIP,
		},
		"entities": entities,
		"pharmacy": map[string]any{
			"lots":               ov.Pharmacy.Lots,
			"stock_levels_count": len(ov.Pharmacy.StockLevels),
			"expiry_alerts":      len(ov.Pharmacy.ExpiryAlerts),
			"recalls":            len(ov.Pharmacy.Recalls),
			"cold_chain_alerts":  len(ov.Pharmacy.ColdChainAlerts),
		},
	}
	if ov.DoctorFees != nil {
		out["doctor_fees_40_6"] = map[string]any{
			"period":        ov.DoctorFees.Period,
			"doctors_count": len(ov.DoctorFees.Doctors),
			"totals":        ov.DoctorFees.Totals,
		}
	}
	if ov.Longstay != nil {
		out["longstay"] = map[string]any{
			"period":          ov.Longstay.Period,
			"contracts_count": len(ov.Longstay.Invoices),
			"vatable_satang":  ov.Longstay.VatableSatang,
			"exempt_satang":   ov.Longstay.ExemptSatang,
			"vat_satang":      ov.Longstay.VATSatang,
			"total_satang":    ov.Longstay.TotalSatang,
			"total_baht":      money.FormatBaht(money.Satang(ov.Longstay.TotalSatang)),
			"occupancy_bps":   ov.Longstay.OccupancyBps,
		}
	}
	return out
}

func (rt *daemonRuntime) buildERPSuiteOverview(
	ctx context.Context,
	r *http.Request,
	actor erpwire.Actor,
	domain string,
	now time.Time,
) (map[string]any, string) {
	st := frontierStateFor(rt)
	st.erpProviderMu.RLock()
	provider := st.erpProvider
	st.erpProviderMu.RUnlock()
	if provider != nil {
		if provided, ok, err := provider(ctx, actor, domain); err == nil && ok && provided != nil {
			return provided, "registered_provider"
		}
	}

	var liveHTTP map[string]any
	if rt.invokeInternalGET(ctx, r, "/api/v2/erp/overview", &liveHTTP) && liveHTTP != nil {
		if domain != "all" {
			if sub, ok := liveHTTP[domain]; ok {
				return map[string]any{"domain": domain, domain: sub}, "erpmodules_http"
			}
		}
		return liveHTTP, "erpmodules_http"
	}

	allowFinance := rt.canReadFinance(actor)
	allowPurchases := rt.canReadModule(actor, "purchases")
	// Counts are the store's own totals (nil, shown as null, when unreadable), never the length of a capped read.
	count := func(table string, where ...erpwire.Predicate) *int64 {
		_, total, err := rt.selectOrgToolRows(ctx, actor, table, []string{"id"}, where, 1, 1)
		if err != nil {
			log.Printf("ai tools: %s count failed: %v", table, err)
			return nil
		}
		return total
	}
	var invoicesTotal, purchasesTotal *int64
	var unpaid unpaidInvoiceSums
	var unpaidErr error
	if allowFinance {
		invoicesTotal = count("invoices")
		unpaid, unpaidErr = rt.sumUnpaidInvoices(ctx, actor)
	}
	pendingExpCount := count("expenses", erpwire.Predicate{Column: "status", Op: erpwire.In, Value: pendingExpenseStatuses})
	if allowPurchases {
		purchasesTotal = count("purchases")
	}
	products, invItems, warehouses := count("products"), count("inventory_items"), count("warehouses")
	employees, projects := count("employees"), count("projects")

	supplyChain := map[string]any{
		"warehouses_count":         warehouses,
		"products_count":           products,
		"inventory_items_count":    invItems,
		"three_way_match_enforced": true,
	}
	if allowPurchases {
		supplyChain["purchase_orders_count"] = purchasesTotal
	}
	hr := map[string]any{
		"employees_count":                  employees,
		"sso_2026_wage_ceiling_satang":     int64(1750000),
		"sso_2026_max_contribution_satang": int64(87500),
		"lpa_no_9_maternity_days":          120,
		"lpa_no_9_paternity_days":          15,
		"lpa_no_9_newborn_care_days":       15,
		"shifts_supported":                 []string{"morning", "afternoon", "night"},
	}
	source := "erp_store_live"
	if rt.hospitalOn() {
		source = "erp_store_and_hospital_live"
		rt.addHospitalFigures(ctx, r, actor, now, supplyChain, hr)
	}
	full := map[string]any{
		"org_id":       actor.OrgID(),
		"domain":       domain,
		"supply_chain": supplyChain,
		"operations": map[string]any{
			"projects_count":          projects,
			"cmms_enabled":            true,
			"helpdesk_sla_enabled":    true,
			"manufacturing_bom_ready": true,
			"fleet_dispatch_ready":    true,
		},
		"hr_subscriptions": hr,
	}
	if allowFinance {
		accounting := map[string]any{
			"invoices_total":         invoicesTotal,
			"unpaid_invoices_count":  unpaid.count,
			"unpaid_invoices_satang": unpaid.satang,
			"unpaid_invoices_baht":   money.FormatBaht(money.Satang(unpaid.satang)),
			"expenses_pending":       pendingExpCount,
			"balanced_gl_enforced":   true,
			"period_locks_supported": true,
			"currency":               "THB",
			"vat_bps":                700,
		}
		if unpaidErr != nil {
			log.Printf("ai tools: unpaid invoices read failed: %v", unpaidErr)
			for _, k := range []string{"unpaid_invoices_count", "unpaid_invoices_satang", "unpaid_invoices_baht"} {
				delete(accounting, k)
			}
			accounting["unpaid_invoices_error"] = toolReadFailedTH
		} else if unpaid.incomplete {
			for _, k := range []string{"unpaid_invoices_count", "unpaid_invoices_satang", "unpaid_invoices_baht"} {
				delete(accounting, k)
			}
			accounting["unpaid_invoices_incomplete"] = toolBookTooLargeTH
		}
		full["accounting"] = accounting
	}
	if domain != "all" {
		if sub, ok := full[domain]; ok {
			return map[string]any{"org_id": actor.OrgID(), "domain": domain, domain: sub}, source
		}
	}
	return full, source
}

func extractSatangInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int64:
		return n, true
	case float64:
		if float64(int64(n)) != n {
			return 0, false
		}
		return int64(n), true
	case json.Number:
		i, err := n.Int64()
		return i, err == nil
	default:
		return 0, false
	}
}

func validateDraftJournalEntryPayload(payload map[string]any) (string, map[string]any) {
	if rawLines, hasLines := payload["lines"]; hasLines {
		lines, ok := rawLines.([]any)
		if !ok || len(lines) == 0 {
			return "unbalanced_journal_entry", map[string]any{"reason": "lines_required"}
		}
		var sumDebit, sumCredit int64
		for _, rawLine := range lines {
			line, okLine := rawLine.(map[string]any)
			if !okLine {
				return "unbalanced_journal_entry", map[string]any{"reason": "invalid_line_format"}
			}
			var d, c int64
			if dv, exists := line["debit_satang"]; exists && dv != nil {
				parsed, okD := extractSatangInt64(dv)
				if !okD || parsed < 0 {
					return "unbalanced_journal_entry", map[string]any{"reason": "invalid_debit_satang"}
				}
				d = parsed
			}
			if cv, exists := line["credit_satang"]; exists && cv != nil {
				parsed, okC := extractSatangInt64(cv)
				if !okC || parsed < 0 {
					return "unbalanced_journal_entry", map[string]any{"reason": "invalid_credit_satang"}
				}
				c = parsed
			}
			sumDebit += d
			sumCredit += c
		}
		if sumDebit <= 0 || sumDebit != sumCredit {
			return "unbalanced_journal_entry", map[string]any{
				"debit_satang":  sumDebit,
				"credit_satang": sumCredit,
			}
		}
		return "", nil
	}

	dv, hasD := payload["debit_satang"]
	cv, hasC := payload["credit_satang"]
	if !hasD || !hasC {
		return "journal_entry_amounts_required", nil
	}
	d, okD := extractSatangInt64(dv)
	c, okC := extractSatangInt64(cv)
	if !okD || !okC || d <= 0 || d != c {
		return "unbalanced_journal_entry", map[string]any{
			"debit_satang":  d,
			"credit_satang": c,
		}
	}
	return "", nil
}

func (s *runtimeFrontierState) ensureApprovalsLoadedLocked() error {
	if s.aprLoaded {
		return nil
	}
	if s.aprPath == "" {
		s.aprLoaded = true
		return nil
	}
	raw, err := os.ReadFile(s.aprPath)
	if errors.Is(err, os.ErrNotExist) {
		s.aprLoaded = true
		return nil
	}
	if err != nil {
		return err
	}
	var decoded []erpActionProposal
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return err
	}
	s.approvals = decoded
	s.aprLoaded = true
	return nil
}

func (s *runtimeFrontierState) persistApprovalsLocked() error {
	if s.aprPath == "" {
		return nil
	}
	dir := filepath.Dir(s.aprPath)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(s.approvals)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(dir, ".ai-approvals-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), s.aprPath)
}

func cloneApprovalProposal(p erpActionProposal) erpActionProposal {
	cp := p
	if len(p.TaintSources) > 0 {
		cp.TaintSources = append([]string(nil), p.TaintSources...)
	}
	if p.Payload != nil {
		raw, err := json.Marshal(p.Payload)
		if err == nil {
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				cp.Payload = m
			}
		}
	}
	return cp
}

func (s *runtimeFrontierState) stageApproval(p erpActionProposal) error {
	s.aprMu.Lock()
	defer s.aprMu.Unlock()
	if err := s.ensureApprovalsLoadedLocked(); err != nil {
		return err
	}
	previous := s.approvals
	s.approvals = append([]erpActionProposal{cloneApprovalProposal(p)}, s.approvals...)
	if len(s.approvals) > 500 {
		s.approvals = s.approvals[:500]
	}
	if err := s.persistApprovalsLocked(); err != nil {
		s.approvals = previous
		return err
	}
	return nil
}

func (s *runtimeFrontierState) approvalsForOrg(orgID string) ([]erpActionProposal, error) {
	s.aprMu.Lock()
	defer s.aprMu.Unlock()
	if err := s.ensureApprovalsLoadedLocked(); err != nil {
		return nil, err
	}
	out := make([]erpActionProposal, 0, len(s.approvals))
	for _, p := range s.approvals {
		if p.OrgID != orgID {
			continue
		}
		out = append(out, cloneApprovalProposal(p))
	}
	return out, nil
}

func (rt *daemonRuntime) listApprovals(ctx context.Context, orgID string) ([]erpActionProposal, error) {
	items, err := frontierStateFor(rt).approvalsForOrg(orgID)
	if err != nil || rt.appPool == nil || !slices.ContainsFunc(items, func(p erpActionProposal) bool {
		return p.Status == "PENDING_APPROVAL"
	}) {
		return items, err
	}
	// PostgreSQL may have committed a decision before a crash interrupted the
	// approval file update. Recover the committed outcome when listing cards.
	if rt.erpParity == nil {
		return nil, erpwire.ErrAuthUnavailable
	}
	_, store, err := rt.erpParity.book(ctx, orgID)
	if err != nil {
		return nil, err
	}
	err = store.View(ctx, func(book *erpmodules.Book) error {
		for i := range items {
			if items[i].Status == "PENDING_APPROVAL" {
				if result, exists := book.ApprovalOutcome(items[i].ID); exists {
					applyApprovalOutcome(&items[i], result)
				}
			}
		}
		return nil
	})
	return items, err
}

func authorizeProposalDecision(actor erpwire.Actor, p erpActionProposal, now time.Time) error {
	if p.OrgID != actor.OrgID() {
		return erpwire.ErrForbidden
	}
	capability := erpWorkCap
	switch p.ActionType {
	case "create_expense_claim":
		if p.ProposedByUserID == "" || actor.UserID() != p.ProposedByUserID {
			return erpwire.ErrForbidden
		}
		return actor.Authorize(capability, now)
	case "create_reminder":
		// Maker-only, no owner/admin path; save_reminder re-checks the maker's rights at confirm time.
		if p.ProposedByUserID == "" || actor.UserID() != p.ProposedByUserID {
			return erpwire.ErrForbidden
		}
		return nil
	case "draft_journal_entry":
		capability = erpPostCap
	case "flag_lot_recall":
		capability = erpStockCap
	case "create_cmms_work_order", "create_helpdesk_ticket":
	default:
		return erpwire.ErrForbidden
	}
	if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
		return erpwire.ErrForbidden
	}
	return actor.Authorize(capability, now)
}

// authorizeJournalApproval is the second person on a drafted journal: never its drafter, who may still reject it,
// and for a patient receivable write-off someone whose approval limit covers it.
func authorizeJournalApproval(actor erpwire.Actor, p erpActionProposal, now time.Time) error {
	if err := actor.CheckSoD(erpwire.ApproveJournal, erpwire.SoDRecord{CreatedBy: p.ProposedByUserID}, now); err != nil {
		return err
	}
	amount, err := draftWriteOffSatang(p)
	if err != nil || amount == 0 {
		return err
	}
	return actor.WithinApprovalLimit("finance", amount, now)
}

// draftWriteOffSatang decodes the whole payload, as the ledger does: it also posts lines under another spelling of
// the key ("Lines").
func draftWriteOffSatang(p erpActionProposal) (int64, error) {
	if p.ActionType != "draft_journal_entry" {
		return 0, nil
	}
	raw, err := json.Marshal(p.Payload)
	if err != nil {
		return 0, err
	}
	var draft struct {
		Lines []erpmodules.JournalLine `json:"lines"`
	}
	if err := json.Unmarshal(raw, &draft); err != nil {
		return 0, erpmodules.ErrApprovalPayload
	}
	return erpmodules.ReceivableWriteOffSatang(draft.Lines), nil
}

func actorCanDecideProposal(actor erpwire.Actor, p erpActionProposal, now time.Time) bool {
	return authorizeProposalDecision(actor, p, now) == nil
}

func proposalVisibleToActor(actor erpwire.Actor, p erpActionProposal, now time.Time) bool {
	if p.OrgID != actor.OrgID() {
		return false
	}
	return (actor.UserID() != "" && p.ProposedByUserID == actor.UserID()) || actorCanDecideProposal(actor, p, now)
}

const fallbackWorkspaceUserLabel = "ผู้ใช้ในองค์กร"

func cleanPersonDisplayName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.Contains(s, "@") || uuid.Validate(s) == nil {
		return ""
	}
	return s
}

func thaiRoleFallbackLabel(roleKey string) string {
	switch strings.TrimSpace(roleKey) {
	case "owner":
		return "เจ้าของ"
	case "admin":
		return "ผู้ดูแลระบบ"
	case "accountant":
		return "นักบัญชี"
	case "technology_ops":
		return "ฝ่ายเทคโนโลยี"
	case "dept_requester":
		return "ผู้ขอซื้อประจำแผนก"
	case "internal_audit":
		return "ผู้ตรวจสอบภายใน"
	case "member":
		return "พนักงาน"
	default:
		return ""
	}
}

func pickMemberRoleLabel(assigned []string, baseRole string, roleTh map[string]string) string {
	resolve := func(key string) string {
		if key == "" {
			return ""
		}
		if th := strings.TrimSpace(roleTh[key]); th != "" {
			return th
		}
		return thaiRoleFallbackLabel(key)
	}
	for _, rk := range assigned {
		if rk == "" || rk == "member" {
			continue
		}
		if lbl := resolve(rk); lbl != "" {
			return lbl
		}
	}
	if lbl := resolve(baseRole); lbl != "" {
		return lbl
	}
	for _, rk := range assigned {
		if lbl := resolve(rk); lbl != "" {
			return lbl
		}
	}
	return ""
}

func (rt *daemonRuntime) populateRequesterLabels(ctx context.Context, actor erpwire.Actor, items []erpActionProposal) {
	if len(items) == 0 {
		return
	}
	names := make(map[string]string)
	roles := make(map[string]string)
	if rt != nil && rt.erpStore != nil && ctx != nil {
		_ = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
			if actor.Role() == erpwire.Owner || actor.Role() == erpwire.Admin {
				raw, err := tx.ReadRPC(ctx, "workspace_acl", erpwire.Row{"p_org_id": actor.OrgID()})
				if err != nil {
					return err
				}
				var acl struct {
					Roles []struct {
						Key string `json:"key"`
						Th  string `json:"th"`
					} `json:"roles"`
					Members []struct {
						ID       string   `json:"id"`
						Name     string   `json:"name"`
						BaseRole string   `json:"base_role"`
						Roles    []string `json:"roles"`
					} `json:"members"`
				}
				if err := json.Unmarshal(raw, &acl); err != nil {
					return err
				}
				roleTh := make(map[string]string, len(acl.Roles))
				for _, r := range acl.Roles {
					if k := strings.TrimSpace(r.Key); k != "" {
						if th := strings.TrimSpace(r.Th); th != "" {
							roleTh[k] = th
						}
					}
				}
				for _, m := range acl.Members {
					if m.ID == "" {
						continue
					}
					if name := cleanPersonDisplayName(m.Name); name != "" {
						names[m.ID] = name
					}
					if roleLabel := pickMemberRoleLabel(m.Roles, m.BaseRole, roleTh); roleLabel != "" {
						roles[m.ID] = roleLabel
					}
				}
				return nil
			}
			if actor.UserID() == "" {
				return nil
			}
			sel, err := tx.Select(ctx, erpwire.Select{
				Table:   "profiles",
				Columns: []string{"id", "full_name"},
				Where:   []erpwire.Predicate{{Column: "id", Op: erpwire.Equal, Value: actor.UserID()}},
				Limit:   1,
			})
			if err != nil {
				return err
			}
			for _, row := range sel.Rows {
				uid := stringValue(row["id"])
				if uid == "" {
					uid = actor.UserID()
				}
				if name := cleanPersonDisplayName(stringValue(row["full_name"])); name != "" {
					names[uid] = name
				}
			}
			return nil
		})
	}
	if rt != nil && rt.memERP != nil {
		rt.memERP.mu.RLock()
		for _, row := range rt.memERP.tables["profiles"] {
			uid := stringValue(row["id"])
			if uid != "" && names[uid] == "" {
				if name := cleanPersonDisplayName(stringValue(row["full_name"])); name != "" {
					names[uid] = name
				}
			}
		}
		rt.memERP.mu.RUnlock()
	}
	if uid := actor.UserID(); uid != "" && roles[uid] == "" {
		if roleLabel := thaiRoleFallbackLabel(string(actor.Role())); roleLabel != "" {
			roles[uid] = roleLabel
		}
	}
	if rt != nil && rt.memAuth != nil {
		for i := range items {
			uid := items[i].ProposedByUserID
			if uid == "" || roles[uid] != "" {
				continue
			}
			if mem, ok := rt.memAuth.membership(uid); ok && (actor.OrgID() == "" || mem.OrgID == actor.OrgID()) {
				assigned := make([]string, 0, len(mem.RoleGrants))
				for _, g := range mem.RoleGrants {
					if !g.Inactive && g.RoleKey != "" {
						assigned = append(assigned, g.RoleKey)
					}
				}
				if roleLabel := pickMemberRoleLabel(assigned, string(mem.Role), nil); roleLabel != "" {
					roles[uid] = roleLabel
				}
			}
		}
	}
	for i := range items {
		uid := items[i].ProposedByUserID
		switch {
		case uid != "" && names[uid] != "":
			items[i].ProposedByLabel = names[uid]
		case uid != "" && roles[uid] != "":
			items[i].ProposedByLabel = roles[uid]
		default:
			if safe := cleanPersonDisplayName(items[i].ProposedByLabel); safe != "" {
				items[i].ProposedByLabel = safe
			} else {
				items[i].ProposedByLabel = fallbackWorkspaceUserLabel
			}
		}
	}
}

// A maker may dismiss a proposal even after its scan goes out of scope.
// Only return the decision envelope in that case. Never edit the stored proposal.
func (rt *daemonRuntime) approvalForDisplay(ctx context.Context, actor erpwire.Actor, p erpActionProposal) erpActionProposal {
	if p.ActionType != "create_expense_claim" || len(p.TaintSources) == 0 {
		return p
	}
	if _, err := rt.ocrSourceFieldFlags(ctx, actor, p.OrgID, p.ProposedByUserID, p.TaintSources); err == nil {
		return p
	}
	return erpActionProposal{
		ID: p.ID, OrgID: p.OrgID, ProposedByUserID: p.ProposedByUserID, ActionType: p.ActionType,
		CreatedAt: p.CreatedAt, DecidedAt: p.DecidedAt, Status: p.Status, LedgerMutated: p.LedgerMutated,
		Payload: map[string]any{}, SourceUnavailable: true,
	}
}

func (rt *daemonRuntime) listApprovalsForActor(ctx context.Context, actor erpwire.Actor, now time.Time) ([]erpActionProposal, error) {
	all, err := rt.listApprovals(ctx, actor.OrgID())
	if err != nil {
		return nil, err
	}
	out := make([]erpActionProposal, 0, len(all))
	for _, item := range all {
		if !proposalVisibleToActor(actor, item, now) {
			continue
		}
		item.WriteOffSatang, _ = draftWriteOffSatang(item) // a payload that cannot be read is refused on approval
		out = append(out, rt.approvalForDisplay(ctx, actor, item))
	}
	rt.populateRequesterLabels(ctx, actor, out)
	return out, nil
}

func applyApprovalOutcome(proposal *erpActionProposal, result erpmodules.ApprovalResult) {
	proposal.Status = "REJECTED"
	if result.Approved {
		proposal.Status = "APPROVED"
	}
	proposal.DecidedAt = result.DecidedAt.Format(time.RFC3339)
	proposal.DecidedByUserID = result.Checker
	proposal.DecisionNote = result.Note
	proposal.ExecutedRecordRef = result.RecordRef
	proposal.LedgerMutated = result.LedgerMutated
}

func (rt *daemonRuntime) decideApproval(ctx context.Context, actor erpwire.Actor, id string, approve bool, note string, now time.Time) (erpActionProposal, error) {
	s := frontierStateFor(rt)
	s.aprMu.Lock()
	defer s.aprMu.Unlock()
	if err := s.ensureApprovalsLoadedLocked(); err != nil {
		return erpActionProposal{}, err
	}
	for i := range s.approvals {
		proposal := s.approvals[i]
		if proposal.OrgID != actor.OrgID() || proposal.ID != id {
			continue
		}
		if proposal.Status != "PENDING_APPROVAL" {
			return erpActionProposal{}, erpmodules.ErrApprovalDecided
		}
		if rt.erpParity == nil {
			return erpActionProposal{}, erpwire.ErrAuthUnavailable
		}
		if err := authorizeProposalDecision(actor, proposal, now); err != nil {
			return erpActionProposal{}, err
		}
		if approve && proposal.ActionType == "draft_journal_entry" {
			if err := authorizeJournalApproval(actor, proposal, now); err != nil {
				return erpActionProposal{}, err
			}
		}
		payload, err := json.Marshal(proposal.Payload)
		if err != nil {
			return erpActionProposal{}, err
		}
		book, store, err := rt.erpParity.book(ctx, actor.OrgID())
		if err != nil {
			return erpActionProposal{}, err
		}
		req := erpmodules.ApprovalDecision{
			ID: id, Action: proposal.ActionType, Approve: approve, Checker: actor.UserID(),
			Note: note, Payload: payload,
		}
		var result erpmodules.ApprovalResult
		switch {
		case proposal.ActionType == "create_expense_claim":
			result, err = rt.decideExpenseClaim(ctx, actor, proposal, approve, note, now)
		case proposal.ActionType == "create_reminder":
			result, err = rt.decideReminder(ctx, actor, proposal, approve, note, now)
		case store != nil:
			result, err = erpmodules.Apply(ctx, store, erpmodules.OpDecideApproval, req, now)
		default:
			result, err = book.DecideApproval(req, now)
		}
		if err != nil {
			return erpActionProposal{}, err
		}
		// The ERP book records both approvals and rejections outside erpwire.Store.Write.
		rt.erpSummaries.invalidate(actor.OrgID())
		previous := proposal
		applyApprovalOutcome(&proposal, result)
		s.approvals[i] = proposal
		if err := s.persistApprovalsLocked(); err != nil {
			s.approvals[i] = previous
			return erpActionProposal{}, err
		}
		return cloneApprovalProposal(proposal), nil
	}
	return erpActionProposal{}, &erpmodules.Error{Kind: erpmodules.ErrNotFound, Code: "approval_not_found", Msg: "the proposal was not found"}
}

// validExpenseClaimPayload checks, before the checker sees it, the exact fields the
// approved claim is built from: a whole positive satang amount and a past or current date.
func validExpenseClaimPayload(payload map[string]any, now time.Time) bool {
	amount, _ := payload["amount_satang"].(float64)
	date, _ := payload["date"].(string)
	category, _ := payload["category"].(string)
	if len(payload) != 3 || amount <= 0 || amount > float64(money.MaxSafeSatang) || amount != math.Trunc(amount) || date > erpmodules.BusinessDate(now) {
		return false
	}
	_, err := finance.ExpenseClaimRow("AI", category, date, uuid.NewString(), int64(amount))
	return err == nil
}

// decideExpenseClaim files a confirmed claim through the finance expense path as the
// speaker (capture_expense_claim takes the claimant from auth.uid()), so only the maker
// confirms it; the manager decision on the claim itself is the control. The approval's
// UUID is the claim's client key, so a retried confirmation cannot post it twice.
func (rt *daemonRuntime) decideExpenseClaim(ctx context.Context, actor erpwire.Actor, p erpActionProposal, approve bool, note string, now time.Time) (erpmodules.ApprovalResult, error) {
	if actor.UserID() != p.ProposedByUserID {
		return erpmodules.ApprovalResult{}, erpwire.ErrForbidden
	}
	result := erpmodules.ApprovalResult{ID: p.ID, Approved: approve, Checker: actor.UserID(), Note: note, DecidedAt: now.UTC()}
	if !approve {
		return result, nil
	}
	if rt.erpStore == nil {
		return result, erpwire.ErrAuthUnavailable
	}
	// A claim staged before the chat check existed may come from a scan with open flags.
	if flags, err := rt.ocrSourceFieldFlags(ctx, actor, p.OrgID, p.ProposedByUserID, p.TaintSources); err != nil {
		if errors.Is(err, erpwire.ErrNotFound) {
			return result, &erpmodules.Error{Kind: erpmodules.ErrNotFound, Code: "ocr_context_unavailable", Msg: "เปิดผลสแกนเดิมไม่ได้ กรุณาตรวจสิทธิ์และไฟล์แนบ"}
		}
		return result, err
	} else if len(flags) > 0 {
		return result, &rpcutil.FieldReviewError{Message: expenseReviewMessage, Fields: flags}
	}
	key := strings.TrimPrefix(p.ID, "apr-")
	amount, _ := p.Payload["amount_satang"].(float64)
	date, _ := p.Payload["date"].(string)
	category, _ := p.Payload["category"].(string)
	row, err := finance.ExpenseClaimRow("AI-"+key[:min(8, len(key))], category, date, key, int64(amount))
	if err != nil {
		return result, erpmodules.ErrApprovalPayload
	}
	row["org_id"] = actor.OrgID()
	var inserted []erpwire.Row
	err = rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		var txErr error
		inserted, txErr = tx.Insert(ctx, erpwire.Insert{Table: "expenses", Rows: []erpwire.Row{row}, Returning: []string{"claim_no"}})
		return txErr
	})
	if err != nil {
		return result, err
	}
	if len(inserted) > 0 {
		result.RecordRef, _ = inserted[0]["claim_no"].(string)
	}
	return result, nil
}

// ownsMakerProposal: the maker alone confirms their own expense claim or reminder.
func (rt *daemonRuntime) ownsMakerProposal(actor erpwire.Actor, id string) bool {
	s := frontierStateFor(rt)
	s.aprMu.Lock()
	defer s.aprMu.Unlock()
	return s.ensureApprovalsLoadedLocked() == nil && slices.ContainsFunc(s.approvals, func(p erpActionProposal) bool {
		return p.ID == id && p.OrgID == actor.OrgID() && p.ProposedByUserID == actor.UserID() && (p.ActionType == "create_expense_claim" || p.ActionType == "create_reminder")
	})
}

func (rt *daemonRuntime) stageERPActionProposal(
	actor erpwire.Actor,
	tracker *agent.TaintTracker,
	taintedReview bool,
	flagForChecker bool,
	actionType string,
	payload map[string]any,
	rationale string,
	now time.Time,
) (erpActionProposal, string, map[string]any) {
	switch actionType {
	case "draft_journal_entry", "create_cmms_work_order", "create_helpdesk_ticket", "flag_lot_recall", "create_expense_claim", "create_reminder":
	default:
		return erpActionProposal{}, "invalid_action_type", nil
	}
	grants := []string{proposalActionAccess[actionType]}
	if actionType == "create_reminder" {
		grants = agentToolAccess["propose_reminder"] // the maker's own reminder, not a module write
	}
	if !rt.holdsAnyGrant(context.Background(), actor, grants) {
		return erpActionProposal{}, "action_not_permitted", nil
	}
	cleanRationale := strings.TrimSpace(composeThaiNormalized(rationale))
	if rLen := len([]rune(cleanRationale)); rLen < 3 || rLen > 1000 {
		return erpActionProposal{}, "invalid_rationale", nil
	}
	if len(payload) == 0 {
		return erpActionProposal{}, "payload_required", nil
	}
	payloadBytes, err := json.Marshal(payload)
	if err != nil {
		return erpActionProposal{}, "invalid_payload", nil
	}
	if !agent.InspectPromptSafety(cleanRationale + "\n" + string(payloadBytes)).Safe {
		return erpActionProposal{}, "proposal_injection_blocked", nil
	}
	if findings := phiguard.Scan(
		phiguard.Field{Name: "rationale", Text: cleanRationale},
		phiguard.Field{Name: "payload", Text: string(payloadBytes)},
	); len(findings) > 0 {
		return erpActionProposal{}, "proposal_zero_phi_blocked", map[string]any{"findings": findings}
	}
	if actionType == "draft_journal_entry" {
		if errCode, detail := validateDraftJournalEntryPayload(payload); errCode != "" {
			return erpActionProposal{}, errCode, detail
		}
	}
	if actionType == "create_expense_claim" && !validExpenseClaimPayload(payload, now) {
		return erpActionProposal{}, "invalid_expense_claim", nil
	}
	if _, _, ok := reminderFromPayload(payload, now); actionType == "create_reminder" && !ok {
		return erpActionProposal{}, "invalid_reminder", nil
	}

	var taintSources []string
	if tracker != nil {
		taintSources = tracker.Sources()
	}
	prop := erpActionProposal{
		ID:                   "apr-" + uuid.NewString(),
		OrgID:                actor.OrgID(),
		ProposedByUserID:     actor.UserID(),
		ProposedByLabel:      "",
		ActionType:           actionType,
		Payload:              payload,
		Rationale:            cleanRationale,
		Status:               "PENDING_APPROVAL",
		LedgerMutated:        false,
		Tainted:              taintedReview || tracker.IsTainted(),
		TaintSources:         taintSources,
		FlaggedCheckerReview: flagForChecker,
		CreatedAt:            now.UTC().Format(time.RFC3339),
	}
	if err := frontierStateFor(rt).stageApproval(prop); err != nil {
		return erpActionProposal{}, "approval_store_unavailable", nil
	}
	return prop, "", nil
}

func (rt *daemonRuntime) handleAIHarnessStatus(defaultModel string, nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet) {
			return
		}
		now := nowFn()
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
		if !ok {
			return
		}
		availableTools := rt.availableAgentToolNames(ctx, r, actor)
		sopIdx, sopDocs := rt.hospitalSOPs()
		var activeMem, supersededMem int
		tierCounts := map[string]int{"episodic": 0, "semantic": 0, "procedural": 0}
		if rt.erpStore != nil {
			if mems, err := rt.listActorMemories(ctx, actor); err == nil {
				activeMem, supersededMem, tierCounts = summarizeActorMemoryTiers(mems)
			}
		}
		approvals, err := rt.listApprovalsForActor(ctx, actor, now)
		if err != nil {
			writeERPError(w, err)
			return
		}
		var pendingCount, approvedCount, rejectedCount int
		for _, a := range approvals {
			switch a.Status {
			case "PENDING_APPROVAL":
				pendingCount++
			case "APPROVED":
				approvedCount++
			case "REJECTED":
				rejectedCount++
			}
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":                true,
			"org_id":            actor.OrgID(),
			"default_model":     defaultModel,
			"mobile_mode":       rt.mobileMode,
			"tools_count":       len(availableTools),
			"pending_approvals": pendingCount,
			"rag": map[string]any{
				"ready":              rt.erpStore != nil || sopIdx != nil,
				"fusion_method":      "rrf_k60",
				"rrf_k":              ragRRFK,
				"contextual_headers": true,
				"grounded_citations": true,
				"hospital_sop_ready": sopIdx != nil,
				"hospital_sop_docs":  sopDocs,
				"non_samd_guard":     true,
				"harness_db_active":  rt.harnessDB != nil,
			},
			"tools": map[string]any{
				"count":                 len(availableTools),
				"names":                 availableTools,
				"aci_poka_yoke":         true,
				"maker_checker_enabled": true,
			},
			"memory": map[string]any{
				"ready":                  rt.erpStore != nil,
				"bitemporal":             true,
				"asi06_procedural_guard": true,
				"active_count":           activeMem,
				"superseded_count":       supersededMem,
				"tiers":                  tierCounts,
			},
			"camel": map[string]any{
				"active":                         true,
				"taint_tracking":                 true,
				"asi04_guard":                    true,
				"direct_ledger_mutation_allowed": false,
			},
			"approvals": map[string]any{
				"pending_count":   pendingCount,
				"approved_count":  approvedCount,
				"rejected_count":  rejectedCount,
				"total_count":     len(approvals),
				"decide_endpoint": "/api/v2/ai/approvals/decide",
			},
		})
	}
}

type approvalDecideRequest struct {
	ID         string `json:"id"`
	ApprovalID string `json:"approval_id"`
	Decision   string `json:"decision"`
	Note       string `json:"note"`
	Reason     string `json:"reason"`
}

func extractApprovalDecideID(urlPath string) string {
	trimmed := strings.TrimSuffix(strings.TrimSpace(urlPath), "/")
	const prefix = "/api/v2/ai/approvals/"
	const suffix = "/decide"
	if !strings.HasPrefix(trimmed, prefix) || !strings.HasSuffix(trimmed, suffix) {
		return ""
	}
	mid := strings.TrimSuffix(strings.TrimPrefix(trimmed, prefix), suffix)
	if mid == "" || strings.Contains(mid, "/") {
		return ""
	}
	return mid
}

func (rt *daemonRuntime) handleAIApprovals(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost) {
			return
		}
		if r.Method == http.MethodPost {
			rt.decideApprovalHTTP(w, r, nowFn())
			return
		}
		now := nowFn()
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
		if !ok {
			return
		}
		statusFilter := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("status")))
		allItems, err := rt.listApprovalsForActor(ctx, actor, now)
		if err != nil {
			writeERPError(w, err)
			return
		}
		items := allItems
		var pendingCount int
		for _, item := range allItems {
			if item.Status == "PENDING_APPROVAL" {
				pendingCount++
			}
		}
		if statusFilter != "" && statusFilter != "ALL" {
			items = slices.DeleteFunc(items, func(item erpActionProposal) bool { return item.Status != statusFilter })
		}
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":            true,
			"org_id":        actor.OrgID(),
			"pending_count": pendingCount,
			"total":         len(items),
			"items":         items,
		})
	}
}

func (rt *daemonRuntime) handleAIApprovalDecide(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		if r.URL.Path != "/api/v2/ai/approvals/decide" && extractApprovalDecideID(r.URL.Path) == "" {
			http.NotFound(w, r)
			return
		}
		rt.decideApprovalHTTP(w, r, nowFn())
	}
}

func (rt *daemonRuntime) decideApprovalHTTP(w http.ResponseWriter, r *http.Request, now time.Time) {
	ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
	if !ok {
		return
	}
	var req approvalDecideRequest
	if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
		rpcutil.WriteError(w, err)
		return
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = strings.TrimSpace(req.ApprovalID)
	}
	if id == "" {
		id = extractApprovalDecideID(r.URL.Path)
	}
	if id == "" {
		id = strings.TrimSpace(r.URL.Query().Get("id"))
	}
	if id == "" {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "approval_id_required"})
		return
	}
	// A speaker confirms their own expense claim or reminder; every other decision needs an owner or admin.
	if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin && !rt.ownsMakerProposal(actor, id) {
		rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{
			"error":   "forbidden",
			"message": "Maker-Checker decision requires organization owner or admin role.",
		})
		return
	}
	var approve bool
	switch strings.ToLower(strings.TrimSpace(req.Decision)) {
	case "approve", "approved":
		approve = true
	case "reject", "rejected":
	default:
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_decision"})
		return
	}
	rawNote := req.Note
	if strings.TrimSpace(rawNote) == "" {
		rawNote = req.Reason
	}
	cleanNote := strings.TrimSpace(composeThaiNormalized(rawNote))
	if len([]rune(cleanNote)) > 500 {
		rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "decision_note_too_long"})
		return
	}
	updated, err := rt.decideApproval(ctx, actor, id, approve, cleanNote, now)
	if err != nil {
		if errors.Is(err, erpwire.ErrForbidden) || errors.Is(err, erpwire.ErrAuthUnavailable) {
			rpcutil.WriteError(w, err)
			return
		}
		writeERPError(w, err)
		return
	}
	labeled := []erpActionProposal{rt.approvalForDisplay(ctx, actor, updated)}
	rt.populateRequesterLabels(ctx, actor, labeled)
	updated = labeled[0]
	rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
		"ok":   true,
		"item": updated,
	})
}

func compactInventoryNum(v float64) any {
	if math.Abs(v-math.Round(v)) < 1e-6 {
		return int64(math.Round(v))
	}
	return math.Round(v*1000) / 1000
}

func buildInventoryToolPayload(flaggedRows, normalRows []map[string]any, scannedRows, totalStockRows int, products []map[string]any, productsTotal *int64, warehouses []map[string]any) (string, string) {
	nearExpiryLots := make([]map[string]any, 0)
	underReorderItems := make([]map[string]any, 0)
	lotlessExpiryInv := make([]map[string]any, 0)
	otherFlaggedInv := make([]map[string]any, 0, len(flaggedRows))
	var expiredItemsCount, nearExpiryItemsCount int

	// The inventory directory returns numeric quantities ("40.000"); give the model whole numbers where they are whole.
	for _, rows := range [][]map[string]any{flaggedRows, normalRows} {
		for _, it := range rows {
			for _, k := range []string{"qty_on_hand", "reorder_min"} {
				if v, ok := it[k]; ok && v != nil {
					it[k] = compactInventoryNum(float64(milliUnits(v)) / 1000)
				}
			}
		}
	}

	for _, it := range flaggedRows {
		sku := strings.TrimSpace(stringValue(it["sku"]))
		name := strings.TrimSpace(stringValue(it["name"]))
		whCode := strings.TrimSpace(stringValue(it["warehouse_code"]))
		whName := strings.TrimSpace(stringValue(it["warehouse_name"]))

		rawLots := it["expiring_lots"]
		delete(it, "expiring_lots")
		var lotList []map[string]any
		switch typed := rawLots.(type) {
		case []map[string]any:
			lotList = typed
		case []any:
			for _, elem := range typed {
				if lm, ok := elem.(map[string]any); ok {
					lotList = append(lotList, lm)
				}
			}
		}
		for _, lm := range lotList {
			expFlag, _ := lm["expired"].(bool)
			entry := map[string]any{
				"sku":         sku,
				"name":        name,
				"lot_number":  strings.TrimSpace(stringValue(lm["lot_number"])),
				"expiry_date": strings.TrimSpace(stringValue(lm["expiry_date"])),
				"quantity":    lm["quantity"],
				"expired":     expFlag,
			}
			if whCode != "" {
				entry["warehouse_code"] = whCode
			}
			if whName != "" {
				entry["warehouse_name"] = whName
			}
			nearExpiryLots = append(nearExpiryLots, entry)
		}

		qty := float64(milliUnits(it["qty_on_hand"])) / 1000
		reorderMin := float64(milliUnits(it["reorder_min"])) / 1000
		underReorder, _ := it["under_reorder"].(bool)
		if !underReorder && reorderMin > 0 && qty < reorderMin {
			underReorder = true
			it["under_reorder"] = true
		}
		if underReorder {
			entry := map[string]any{
				"sku":         sku,
				"name":        name,
				"qty_on_hand": compactInventoryNum(qty),
				"reorder_min": compactInventoryNum(reorderMin),
				"shortfall":   compactInventoryNum(max(0, reorderMin-qty)),
			}
			if whCode != "" {
				entry["warehouse_code"] = whCode
			}
			if whName != "" {
				entry["warehouse_name"] = whName
			}
			underReorderItems = append(underReorderItems, entry)
		}

		isExpired, _ := it["expired"].(bool)
		isNearExpiry, _ := it["near_expiry"].(bool)
		if isExpired {
			expiredItemsCount++
		}
		if isNearExpiry {
			nearExpiryItemsCount++
		}
		if (isExpired || isNearExpiry) && len(lotList) == 0 && !underReorder {
			lotlessExpiryInv = append(lotlessExpiryInv, it)
		} else {
			otherFlaggedInv = append(otherFlaggedInv, it)
		}
	}

	sort.Slice(nearExpiryLots, func(i, j int) bool {
		ei, ej := stringValue(nearExpiryLots[i]["expiry_date"]), stringValue(nearExpiryLots[j]["expiry_date"])
		if ei != ej {
			return ei < ej
		}
		return stringValue(nearExpiryLots[i]["lot_number"]) < stringValue(nearExpiryLots[j]["lot_number"])
	})
	sort.Slice(underReorderItems, func(i, j int) bool {
		return stringValue(underReorderItems[i]["sku"]) < stringValue(underReorderItems[j]["sku"])
	})

	flaggedInv := append(lotlessExpiryInv, otherFlaggedInv...)
	if scannedRows <= 0 {
		scannedRows = len(flaggedInv) + len(normalRows)
	}
	if totalStockRows < scannedRows {
		totalStockRows = scannedRows
	}
	var scanStatus string
	if scannedRows < totalStockRows {
		scanStatus = fmt.Sprintf("scanned %d of %d", scannedRows, totalStockRows)
	}

	prodSlice := products
	normalSlice := normalRows
	whSlice := warehouses
	flaggedSlice := flaggedInv
	lotSlice := nearExpiryLots
	reorderSlice := underReorderItems

	known := len(products) // the products listed, or the catalogue total when the page is shorter (summary and omitted count agree)
	if productsTotal != nil {
		known = max(known, int(*productsTotal))
	}
	buildMap := func() map[string]any {
		invSlice := make([]map[string]any, 0, len(flaggedSlice)+len(normalSlice))
		invSlice = append(invSlice, flaggedSlice...)
		invSlice = append(invSlice, normalSlice...)
		counts := map[string]any{
			"stock_rows_scanned":      scannedRows,
			"stock_rows_total":        totalStockRows,
			"flagged_items_total":     len(flaggedInv),
			"expired_items":           expiredItemsCount,
			"near_expiry_items":       nearExpiryItemsCount,
			"expiring_lots_total":     len(nearExpiryLots),
			"expiring_lots_omitted":   len(nearExpiryLots) - len(lotSlice),
			"under_reorder_total":     len(underReorderItems),
			"under_reorder_omitted":   len(underReorderItems) - len(reorderSlice),
			"inventory_items_omitted": max(0, totalStockRows-len(invSlice)),
		}
		if om := len(flaggedInv) - len(flaggedSlice); om > 0 {
			counts["flagged_items_omitted"] = om
		}
		if productsTotal != nil { // the product catalogue count, zero included; stock rows count each product per warehouse
			counts["products_total"] = int(*productsTotal)
		}
		m := map[string]any{
			"counts":              counts,
			"near_expiry_lots":    lotSlice,
			"under_reorder_items": reorderSlice,
			"warehouses":          whSlice,
			"inventory_items":     invSlice,
		}
		if scanStatus != "" {
			m["scan_status"] = scanStatus
		}
		if len(prodSlice) > 0 {
			m["products"] = prodSlice
		}
		if om := known - len(prodSlice); om > 0 {
			m["products_omitted"] = om
		}
		if om := max(0, totalStockRows-len(invSlice)); om > 0 {
			m["inventory_items_omitted"] = om
		}
		return m
	}

	var lastLen int
	fit := func() ([]byte, bool) {
		raw, err := json.Marshal(modelMoneyView(buildMap()))
		if err != nil {
			lastLen = 0
			return nil, false
		}
		lastLen = len(raw)
		return raw, len(raw) <= maxToolResultBytes
	}

	counted := "products uncounted" // the catalogue count was unreadable or not read: never "0 products"
	if productsTotal != nil {
		counted = fmt.Sprintf("%d products", known)
	}
	summary := fmt.Sprintf("%s, %d/%d stock rows, %d near-expiry lots, %d under-reorder", counted, len(flaggedInv)+len(normalRows), totalStockRows, len(nearExpiryLots), len(underReorderItems))
	if scanStatus != "" {
		summary += " (" + scanStatus + ")"
	}
	if raw, ok := fit(); ok {
		return string(raw), summary
	}
	for len(prodSlice) > 0 {
		prodSlice = prodSlice[:len(prodSlice)/2]
		if len(prodSlice) == 1 {
			prodSlice = nil
		}
		if raw, ok := fit(); ok {
			return string(raw), summary
		}
	}
	for len(normalSlice) > 0 {
		normalSlice = normalSlice[:len(normalSlice)/2]
		if len(normalSlice) == 1 {
			normalSlice = nil
		}
		if raw, ok := fit(); ok {
			return string(raw), summary
		}
	}
	for len(whSlice) > 0 {
		whSlice = whSlice[:len(whSlice)/2]
		if len(whSlice) == 1 {
			whSlice = nil
		}
		if raw, ok := fit(); ok {
			return string(raw), summary
		}
	}
	for len(flaggedSlice) > 0 {
		flaggedSlice = flaggedSlice[:len(flaggedSlice)/2]
		if len(flaggedSlice) == 1 {
			flaggedSlice = nil
		}
		if raw, ok := fit(); ok {
			return string(raw), summary
		}
	}
	for len(lotSlice) > 0 || len(reorderSlice) > 0 {
		over := lastLen - maxToolResultBytes
		step := max(1, over/140)
		if len(lotSlice) >= len(reorderSlice) {
			lotSlice = lotSlice[:max(0, len(lotSlice)-step)]
		} else {
			reorderSlice = reorderSlice[:max(0, len(reorderSlice)-step)]
		}
		if raw, ok := fit(); ok {
			return string(raw), summary
		}
	}
	return boundedToolJSON(buildMap()), summary
}

// replyGate decides what of a chat turn reaches the user: once a proposal stages, the model's
// prose is dropped and the server's fixed confirm line is the answer.
type replyGate struct {
	staged bool
	fixed  string // a server answer the model's turn runs under but never shows: the F25 rights refusal
}

// pass reports whether a streamed event may go to the user now.
func (g *replyGate) pass(ev map[string]any) bool {
	if ev["type"] == "approval_event" && ev["action"] == "staged" {
		g.staged = true
	}
	if g.fixed != "" && (ev["type"] == "thinking" || ev["type"] == "error") {
		return false // reasoning about a figure the user may not see is no more theirs than the answer; the refusal stands
	}
	return !((g.staged || g.fixed != "") && ev["type"] == "token")
}

// final is the fixed server answer, else the fixed confirm line for a staged turn: a refusal is never replaced.
func (g *replyGate) final(thai bool) string {
	if g.fixed != "" {
		return g.fixed
	}
	if thai {
		return stagedProposalTellUser
	}
	return stagedProposalTellUserEN
}
