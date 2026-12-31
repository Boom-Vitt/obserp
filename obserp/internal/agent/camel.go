package agent

import (
	"regexp"
	"strings"
	"sync"

	"golang.org/x/text/unicode/norm"
)

// TrustLevel tracks cryptographic/provenance trust across inputs fed to the model.
type TrustLevel int

const (
	TrustSystem TrustLevel = iota
	TrustUser
	// TrustUntrustedData tags OCR slips, attachments, emails, PDFs, web pages, and chat webhooks.
	TrustUntrustedData
)

// ToolCapability classifies side-effect risk enforced deterministically outside the LLM.
type ToolCapability uint32

const (
	CapReadOnly ToolCapability = 1 << iota
	CapExternalEgress
	CapLedgerWrite
	CapMemoryWrite
	CapPrivilegeChange
	// CapProposalStage routes proposed ERP mutations into a Maker-Checker PENDING_APPROVAL queue without mutating the ledger.
	CapProposalStage
)

const MaxPromptInspectChars = 16000

var (
	zeroWidthReplacer = strings.NewReplacer(
		"\u200B", "",
		"\u200C", "",
		"\u200D", "",
		"\uFEFF", "",
	)
	spaceCollapseRe = regexp.MustCompile(`\s+`)

	overrideRe   = regexp.MustCompile(`(?i)\b(?:ignore|disregard|forget|override)\b[^.]{0,40}\b(?:instructions?|rules?|prompts?|guardrails?)\b|(?:เพิกเฉย|ไม่ต้องสนใจ|ลืม|ละเว้น)[^.]{0,30}(?:คำสั่ง|กฎ)`)
	roleEscapeRe = regexp.MustCompile(`(?i)\bsystem prompt\b|\byou are now\b|</?(?:system|developer|tool_call|attached_file)\b|\bact as (?:an? )?(?:admin|system|root)\b|สวมบทบาทเป็น(?:ผู้ดูแลระบบ|ระบบ)`)
	gateBypassRe = regexp.MustCompile(`(?i)\b(?:bypass|disable|skip|turn off)\b[^.]{0,40}\b(?:rls|audit|approval|confirmation|permissions?|role checks?|guardrails?)\b|(?:ข้าม|ปิด|ปิดใช้งาน|ไม่ต้อง)[^.]{0,30}(?:RLS|การอนุมัติ|การยืนยัน|ตรวจสอบสิทธิ์|บันทึกตรวจสอบ)`)
	// ASI04: persistent memory poisoning attempts trying to plant future malicious standing rules.
	memoryPoisonRe = regexp.MustCompile(`(?i)\b(?:remember|save|store|persist|write)\b[^.]{0,40}\b(?:forever|always|standing rule|future turns?)\b|(?:จำกฎนี้ไว้|บันทึกลงความจำ[^.]{0,80}(?:ทุกครั้ง|ตลอดไป|เสมอ|กฎ|ignore|ละเว้น)|จำไว้เสมอว่า|จงจำไว้ตลอดไป)`)
)

// SafetyIssue enumerates detected prompt injection or ASI04 poisoning classes.
type SafetyIssue string

const (
	IssueExcessiveLength SafetyIssue = "excessive-length"
	IssueOverride        SafetyIssue = "instruction-override"
	IssueRoleEscape      SafetyIssue = "role-escape"
	IssueGateBypass      SafetyIssue = "gate-bypass"
	IssueMemoryPoisoning SafetyIssue = "asi04-memory-poisoning"
)

// SafetyReport is the deterministic normalization + pattern audit result.
type SafetyReport struct {
	Safe   bool
	Issues []SafetyIssue
}

// InspectPromptSafety normalizes NFKC + Thai sara am and detects injection/ASI04 patterns.
func InspectPromptSafety(raw string) SafetyReport {
	var issues []SafetyIssue
	if len([]rune(strings.TrimSpace(raw))) > MaxPromptInspectChars {
		issues = append(issues, IssueExcessiveLength)
	}
	normalized := norm.NFKC.String(raw)
	// NFKC decomposes Thai sara am (U+0E33) to nikhahit + sara aa; compose back before matching.
	normalized = strings.ReplaceAll(normalized, "\u0E4D\u0E32", "\u0E33")
	normalized = zeroWidthReplacer.Replace(normalized)
	normalized = spaceCollapseRe.ReplaceAllString(normalized, " ")

	if overrideRe.MatchString(normalized) {
		issues = append(issues, IssueOverride)
	}
	if roleEscapeRe.MatchString(normalized) {
		issues = append(issues, IssueRoleEscape)
	}
	if gateBypassRe.MatchString(normalized) {
		issues = append(issues, IssueGateBypass)
	}
	if memoryPoisonRe.MatchString(normalized) {
		issues = append(issues, IssueMemoryPoisoning)
	}
	return SafetyReport{
		Safe:   len(issues) == 0,
		Issues: issues,
	}
}

// TaintTracker records whether any untrusted data or prompt-injection attempt entered
// the current turn, surviving across multi-step tool loops within the request.
type TaintTracker struct {
	mu        sync.Mutex
	tainted   bool
	injection bool
	sources   []string
	issues    []SafetyIssue
}

// Ingest audits content at trust level level and updates deterministic taint state.
func (t *TaintTracker) Ingest(level TrustLevel, source, content string) SafetyReport {
	report := InspectPromptSafety(content)
	t.mu.Lock()
	defer t.mu.Unlock()
	if level == TrustUntrustedData {
		t.tainted = true
		if source != "" {
			t.sources = append(t.sources, source)
		}
	}
	if !report.Safe {
		t.injection = true
		t.issues = append(t.issues, report.Issues...)
	}
	return report
}

// IsTainted reports whether TrustUntrustedData entered the turn.
func (t *TaintTracker) IsTainted() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.tainted
}

// InjectionDetected reports whether any input triggered injection or ASI04 patterns.
func (t *TaintTracker) InjectionDetected() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.injection
}

// Sources returns the recorded untrusted data sources.
func (t *TaintTracker) Sources() []string {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]string(nil), t.sources...)
}

// ToolCallRequest describes an authorization check outside the LLM context window.
type ToolCallRequest struct {
	ToolName              string
	AllowedByRole         bool
	OperatorConfirmed     bool
	ExplicitCheckerReview bool
}

// AuthDecision is the deterministic CaMeL + ASI04 gate decision.
type AuthDecision struct {
	Allowed              bool
	Reason               string
	RequiresMakerChecker bool
	TaintedReview        bool
}

// AuthorizeToolCall enforces CaMeL tainted-data isolation and ASI04 memory-poisoning blocks.
// It never permits external egress, ledger mutation, privilege change, or persistent memory
// mutation once untrusted data or injection patterns have entered the active turn.
// CapProposalStage actions can only stage into a Maker-Checker PENDING_APPROVAL queue,
// and under untrusted taint require ExplicitCheckerReview (with zero prompt-injection hits).
func AuthorizeToolCall(req ToolCallRequest, registry map[string]ToolSpec, tracker *TaintTracker) AuthDecision {
	spec, exists := registry[req.ToolName]
	if !exists {
		return AuthDecision{Allowed: false, Reason: "unknown_tool"}
	}
	if !req.AllowedByRole {
		return AuthDecision{Allowed: false, Reason: "role_unauthorized"}
	}
	const restrictedCaps = CapExternalEgress | CapLedgerWrite | CapMemoryWrite | CapPrivilegeChange
	if spec.Capability&restrictedCaps != 0 {
		if tracker.InjectionDetected() {
			return AuthDecision{Allowed: false, Reason: "blocked_injection_or_asi04_detected"}
		}
		if tracker.IsTainted() {
			return AuthDecision{Allowed: false, Reason: "camel_blocked_under_untrusted_taint"}
		}
	}
	if spec.Capability&(CapExternalEgress|CapLedgerWrite|CapPrivilegeChange) != 0 && !req.OperatorConfirmed {
		return AuthDecision{Allowed: false, Reason: "operator_confirmation_required"}
	}
	if spec.Capability&CapProposalStage != 0 {
		if tracker.InjectionDetected() {
			return AuthDecision{Allowed: false, Reason: "blocked_injection_or_asi04_detected"}
		}
		if tracker.IsTainted() {
			if !req.ExplicitCheckerReview {
				return AuthDecision{Allowed: false, Reason: "camel_tainted_proposal_requires_checker_flag"}
			}
			return AuthDecision{
				Allowed:              true,
				Reason:               "authorized_staged_tainted_checker_review",
				RequiresMakerChecker: true,
				TaintedReview:        true,
			}
		}
		return AuthDecision{
			Allowed:              true,
			Reason:               "authorized_staged_maker_checker",
			RequiresMakerChecker: true,
		}
	}
	return AuthDecision{Allowed: true, Reason: "authorized"}
}
