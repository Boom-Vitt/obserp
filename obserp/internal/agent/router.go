package agent

import (
	"strings"

	"golang.org/x/text/unicode/norm"
)

// ThinkingTier classifies compute budget dynamically per query complexity.
type ThinkingTier int

const (
	// TierZero handles trivial status checks or direct command lookups with zero reasoning tokens.
	TierZero ThinkingTier = iota
	// TierMinimal handles ordinary conversational CRUD or single-step questions with a tight thinking cap.
	TierMinimal
	// TierHigh enables deep reasoning only for multi-step finance, reconciliation, tax, or audit tasks.
	TierHigh
)

// RouteDecision captures the chosen reasoning tier and llama-server parameters.
type RouteDecision struct {
	Tier              ThinkingTier
	Effort            string
	MaxThinkingTokens int
	SkipLLM           bool
	Reason            string
}

var zeroTierTokens = map[string]bool{
	"ping": true, "health": true, "status": true, "ok": true, "help": true, "/help": true,
	"hello": true, "hi": true, "สวัสดี": true, "ขอบคุณ": true, "ครับ": true, "ค่ะ": true,
}

var highReasoningMarkers = []string{
	"reconcil", "journal", "trial balance", "balance sheet", "audit",
	"payroll", "variance", "forecast", "withholding", "vat", "tax",
	"close period", "reopen", "analyze", "compare", "multi-step", "sql",
	"กระทบยอด", "ปิดงวด", "เปิดงวด", "งบทดลอง", "งบดุล", "งบกำไรขาดทุน",
	"หัก ณ ที่จ่าย", "ภาษีมูลค่าเพิ่ม", "ภาษี", "เงินเดือน", "ตรวจบัญชี",
	"สมุดรายวัน", "วิเคราะห์", "เปรียบเทียบ",
}

// RouteThinkingEffort selects TierZero / TierMinimal / TierHigh based on normalized prompt signals.
func RouteThinkingEffort(prompt string, requiresTools bool) RouteDecision {
	cleaned := strings.ToLower(strings.TrimSpace(norm.NFKC.String(prompt)))
	cleaned = strings.ReplaceAll(cleaned, "\u0E4D\u0E32", "\u0E33")

	if !requiresTools && (cleaned == "" || zeroTierTokens[cleaned]) {
		return RouteDecision{
			Tier:              TierZero,
			Effort:            "none",
			MaxThinkingTokens: 0,
			SkipLLM:           cleaned == "ping" || cleaned == "health" || cleaned == "status",
			Reason:            "trivial_deterministic_query",
		}
	}

	for _, marker := range highReasoningMarkers {
		if strings.Contains(cleaned, marker) {
			return RouteDecision{
				Tier:              TierHigh,
				Effort:            "high",
				MaxThinkingTokens: 4096,
				Reason:            "high_complexity_erp_domain",
			}
		}
	}

	if len([]rune(cleaned)) > 240 && strings.Count(cleaned, "\n") >= 2 {
		return RouteDecision{
			Tier:              TierHigh,
			Effort:            "high",
			MaxThinkingTokens: 4096,
			Reason:            "multi_clause_prompt",
		}
	}

	return RouteDecision{
		Tier:              TierMinimal,
		Effort:            "minimal",
		MaxThinkingTokens: 256,
		Reason:            "standard_conversational_turn",
	}
}
