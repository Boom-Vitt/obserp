package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
	"weak"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/gworkspace"
	"github.com/Boom-Vitt/obserp/internal/harnessdb"
	"github.com/Boom-Vitt/obserp/internal/hospital"
	"github.com/Boom-Vitt/obserp/internal/localai"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/google/uuid"
	"golang.org/x/text/unicode/norm"
)

const (
	maxMemoriesPerUser  = 100
	maxMemoryRunes      = 500
	minMemoryRunes      = 3
	rollingTurnTrigger  = 14
	rollingRecentWindow = 10
	rollingChunkWindow  = 6 // OBSERP_AI_PREFIX_REUSE: roll down to this many live messages once past the trigger
)

var (
	memorySecretPattern = regexp.MustCompile(`(?i)(?:api[_ -]?key|password|secret|token|cookie|bearer\s+[a-z0-9._-]{8,}|-----begin\s+[a-z ]*private\s+key-----|sk-[a-z0-9]{16,}|ghp_[a-z0-9]{16,}|eyj[a-z0-9_-]{12,}\.[a-z0-9_-]{8,}|รหัสผ่าน|รหัสลับ)`)
	memoryLongDigitsRe  = regexp.MustCompile(`[0-9]{9,}`)
	memorySepStripRe    = regexp.MustCompile(`[\s\-–—_.,:/()]+`)
	memoryEmailRedactRe = regexp.MustCompile(`[a-zA-Z0-9._%+\-]+@[a-zA-Z0-9.\-]+\.[a-zA-Z]{2,}`)
	memoryHNRedactRe    = regexp.MustCompile(`\b(?i:h\.?n\.?|a\.?n\.?)\s*(?i:no\.?|number|เลขที่)?[\s:#.\-=/]*\d[\d/\-]{2,}`)

	rememberEnRe     = regexp.MustCompile(`(?is)^(?:please\s+)?(?:remember\s+(?:that|this)\s*:?\s*|remember\s*:\s*|keep\s+in\s+mind\s+(?:that\s+)?)(.+)$`)
	forgetEnRe       = regexp.MustCompile(`(?is)^(?:please\s+)?(?:forget\s+(?:(?:about|that)\b\s*:?\s*)?|delete\s+memory\s+(?:about|of)\s+)(.+)$`)
	thaiCommandSepRe = regexp.MustCompile(`^\s*[:：]?\s*`)
)

// thaiMemoryCommands are the Thai save and forget phrases, longest first, read on the raw start of the message
// (AU1 R5): the word splitter joins a phrase's last word with the fact's first (ว่า+การ = ว่าการ), so it reads only
// the fact's words.
var thaiMemoryCommands = func() [][2]string {
	var out [][2]string
	for _, help := range []string{"", "ช่วย"} {
		for _, p := range []string{"จำไว้ว่า", "จำไว้", "จำว่า", "จำ"} {
			out = append(out, [2]string{help + p, "remember"})
		}
		for _, v := range []string{"ลืม", "ลบความจำ", "ไม่ต้องจำ", "เลิกจำ"} {
			out = append(out, [2]string{help + v + "เรื่อง", "forget"}, [2]string{help + v, "forget"})
		}
	}
	slices.SortStableFunc(out, func(a, b [2]string) int { return len(b[0]) - len(a[0]) })
	return out
}()

// thaiCommandRunOns are words that run on from a glued phrase's ending though the dictionary splits them off:
// จำ|ได้ไหม asks a question, เรื่อง|ราว is one noun. That phrase is no request and a shorter one is tried
// (ลืม + เรื่องราว...).
var thaiCommandRunOns = map[string][]string{
	"จำ":     {"ได้"},
	"เรื่อง": {"ราว"},
}

// thaiMemoryCommand reads a Thai save or forget phrase at the start of s, after a polite opener, and gives the words
// after it. Bare จำ takes a space or colon: glued it starts จำเป็น, จำนวน. unsure: the fact is glued to จำ or ลืม
// and a dictionary word runs across the verb's end (จำ|ลองใน or จำลอง|ใน, ลืม|ตาราง or ลืมตา|ราง), so where the
// fact starts is a guess either way and chat asks before it saves or forgets anything (AU1 R7: R6 broke the tie
// by word count and so saved ลองในระบบทดสอบ from จำลอง and missed รายชื่อ after จำราย).
func thaiMemoryCommand(s string) (action, rest string, unsure bool) {
	for _, polite := range []string{"กรุณา", "รบกวน"} {
		s = strings.TrimSpace(strings.TrimPrefix(s, polite))
	}
	for _, c := range thaiMemoryCommands {
		after, ok := strings.CutPrefix(s, c[0])
		if !ok {
			continue
		}
		sep := thaiCommandSepRe.FindString(after)
		if sep == "" && (c[0] == "จำ" || runsOn(c[0], after)) {
			continue
		}
		crosses := sep == "" && (strings.HasSuffix(c[0], "จำ") || strings.HasSuffix(c[0], "ลืม")) && wordRunsPast(c[0], after)
		if crosses && factStartsUnread(after) {
			continue
		}
		if rest = strings.TrimSpace(after[len(sep):]); rest != "" {
			return c[1], rest, crosses
		}
	}
	return "", "", false
}

func runsOn(phrase, after string) bool {
	for end, words := range thaiCommandRunOns {
		if strings.HasSuffix(phrase, end) && slices.ContainsFunc(words, func(w string) bool { return strings.HasPrefix(after, w) }) {
			return true
		}
	}
	return strings.HasSuffix(phrase, "เรื่อง") && !wordBoundary(phrase+after, len(phrase))
}

// factStartsUnread reports that a fact cut off a glued verb starts on a letter no dictionary word reads (จำ|แนก
// leaves แ): only the longer word (จำแนก) reads, so the phrase is no request.
func factStartsUnread(after string) bool {
	toks := wordTokens(after)
	return len(toks) > 0 && toks[0].thai && utf8.RuneCountInString(after[toks[0].start:toks[0].end]) == 1
}

type aiMemoryItem struct {
	ID                   string  `json:"id"`
	OrgID                string  `json:"org_id"`
	UserID               string  `json:"user_id"`
	AgentID              string  `json:"agent_id,omitempty"`
	Content              string  `json:"content"`
	Kind                 string  `json:"kind"`
	Tier                 string  `json:"tier"`
	SubjectKey           string  `json:"subject_key,omitempty"`
	Confidence           float64 `json:"confidence"`
	Revision             int64   `json:"revision"`
	ValidFrom            string  `json:"valid_from"`
	ValidTo              string  `json:"valid_to,omitempty"`
	SupersededBy         string  `json:"superseded_by,omitempty"`
	SourceConversationID string  `json:"source_conversation_id,omitempty"`
	CreatedAt            string  `json:"created_at,omitempty"`
	UpdatedAt            string  `json:"updated_at,omitempty"`
	MatchSource          string  `json:"match_source,omitempty"`
	Score                float64 `json:"score,omitempty"`
}

type memoryTemporalMeta struct {
	Tier         string `json:"tier"`
	SubjectKey   string `json:"subject_key,omitempty"`
	ValidFrom    string `json:"valid_from"`
	ValidTo      string `json:"valid_to,omitempty"`
	SupersededBy string `json:"superseded_by,omitempty"`
}

type memoryWriteOptions struct {
	Tier          string
	Subject       string
	Source        string
	AdminApproved bool
}

type erpActionProposal struct {
	ID                   string         `json:"id"`
	OrgID                string         `json:"org_id"`
	ProposedByUserID     string         `json:"proposed_by_user_id"`
	ProposedByLabel      string         `json:"proposed_by_label,omitempty"`
	ActionType           string         `json:"action_type"`
	Payload              map[string]any `json:"payload"`
	SourceUnavailable    bool           `json:"source_unavailable,omitempty"`
	WriteOffSatang       int64          `json:"write_off_satang,omitempty"` // set for the list only, so the approver sees it
	Rationale            string         `json:"rationale"`
	Status               string         `json:"status"`
	LedgerMutated        bool           `json:"ledger_mutated"`
	ExecutedRecordRef    string         `json:"executed_record_ref,omitempty"`
	Tainted              bool           `json:"tainted"`
	TaintSources         []string       `json:"taint_sources,omitempty"`
	FlaggedCheckerReview bool           `json:"flagged_checker_review"`
	CreatedAt            string         `json:"created_at"`
	DecidedAt            string         `json:"decided_at,omitempty"`
	DecidedByUserID      string         `json:"decided_by_user_id,omitempty"`
	DecisionNote         string         `json:"decision_note,omitempty"`
}

// ERPSuiteOverviewProvider allows an external module package (e.g. erpmodules) to supply
// live ERP overview snapshots to get_erp_suite_overview without editing daemonRuntime.
type ERPSuiteOverviewProvider func(ctx context.Context, actor erpwire.Actor, domain string) (map[string]any, bool, error)

type runtimeFrontierState struct {
	dataDir string
	memPath string
	aprPath string
	nowFn   func() time.Time

	memMu     sync.RWMutex
	memLoaded bool
	memMeta   map[string]memoryTemporalMeta

	aprMu     sync.Mutex
	aprLoaded bool
	approvals []erpActionProposal

	hospMu    sync.Mutex
	hospBooks map[string]*hospital.Book

	forgetMu      sync.Mutex
	forgetPending map[string]bulkForgetPending // bulk forget confirm token -> listing (ai_bulk_forget.go)

	gwOnce  sync.Once
	gwGuard *gworkspace.Guard
	gwAudit *gworkspace.AuditLog

	erpProviderMu sync.RWMutex
	erpProvider   ERPSuiteOverviewProvider
}

var (
	frontierRegistryMu sync.Mutex
	frontierRegistry   = map[weak.Pointer[daemonRuntime]]*runtimeFrontierState{}
)

func frontierStateFor(rt *daemonRuntime) *runtimeFrontierState {
	if rt == nil {
		return &runtimeFrontierState{
			memMeta:   map[string]memoryTemporalMeta{},
			hospBooks: map[string]*hospital.Book{},
		}
	}
	wp := weak.Make(rt)
	frontierRegistryMu.Lock()
	defer frontierRegistryMu.Unlock()
	if st, ok := frontierRegistry[wp]; ok {
		return st
	}
	nowFn := rt.now
	if nowFn == nil {
		nowFn = time.Now
	}
	st := &runtimeFrontierState{
		dataDir:   rt.dataDir,
		nowFn:     nowFn,
		memMeta:   map[string]memoryTemporalMeta{},
		hospBooks: map[string]*hospital.Book{},
	}
	if rt.dataDir != "" {
		st.memPath = filepath.Join(rt.dataDir, "ai_memory_bitemporal.json")
		st.aprPath = filepath.Join(rt.dataDir, "ai_approvals.json")
	}
	frontierRegistry[wp] = st
	runtime.AddCleanup(rt, func(w weak.Pointer[daemonRuntime]) {
		frontierRegistryMu.Lock()
		delete(frontierRegistry, w)
		frontierRegistryMu.Unlock()
	}, wp)
	return st
}

// RegisterERPSuiteOverviewProvider binds a live ERP suite snapshot provider for rt.
func RegisterERPSuiteOverviewProvider(rt *daemonRuntime, fn ERPSuiteOverviewProvider) {
	st := frontierStateFor(rt)
	st.erpProviderMu.Lock()
	st.erpProvider = fn
	st.erpProviderMu.Unlock()
}

func memoryTemporalKey(orgID, userID, memoryID string) string {
	return orgID + "\x00" + userID + "\x00" + memoryID
}

func (s *runtimeFrontierState) ensureMemLoadedLocked() {
	if s.memLoaded {
		return
	}
	s.memLoaded = true
	if s.memPath == "" {
		return
	}
	raw, err := os.ReadFile(s.memPath)
	if err != nil {
		return
	}
	var decoded map[string]memoryTemporalMeta
	if json.Unmarshal(raw, &decoded) == nil && decoded != nil {
		s.memMeta = decoded
	}
}

func (s *runtimeFrontierState) persistMemLocked() {
	if s.memPath == "" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(s.memPath), 0o700); err != nil {
		return
	}
	data, err := json.Marshal(s.memMeta)
	if err != nil {
		return
	}
	_ = os.WriteFile(s.memPath, data, 0o600)
}

func (s *runtimeFrontierState) getMemoryMeta(orgID, userID, memoryID string) (memoryTemporalMeta, bool) {
	s.memMu.Lock()
	defer s.memMu.Unlock()
	s.ensureMemLoadedLocked()
	meta, ok := s.memMeta[memoryTemporalKey(orgID, userID, memoryID)]
	return meta, ok
}

func (s *runtimeFrontierState) setMemoryMeta(orgID, userID, memoryID string, meta memoryTemporalMeta) {
	s.memMu.Lock()
	defer s.memMu.Unlock()
	s.ensureMemLoadedLocked()
	s.memMeta[memoryTemporalKey(orgID, userID, memoryID)] = meta
	s.persistMemLocked()
}

func (s *runtimeFrontierState) deleteMemoryMeta(orgID, userID, memoryID string) {
	s.memMu.Lock()
	defer s.memMu.Unlock()
	s.ensureMemLoadedLocked()
	key := memoryTemporalKey(orgID, userID, memoryID)
	if _, exists := s.memMeta[key]; exists {
		delete(s.memMeta, key)
		s.persistMemLocked()
	}
}

func (rt *daemonRuntime) isMemorySuperseded(orgID, userID, memoryID string) bool {
	if orgID == "" || userID == "" || memoryID == "" {
		return false
	}
	meta, ok := frontierStateFor(rt).getMemoryMeta(orgID, userID, memoryID)
	return ok && meta.ValidTo != ""
}

func composeThaiNormalized(raw string) string {
	s := norm.NFKC.String(raw)
	s = strings.ReplaceAll(s, "\u0E4D\u0E32", "\u0E33")
	return s
}

func collapseMemoryWhitespace(raw string) string {
	s := composeThaiNormalized(raw)
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(strings.TrimSpace(s)), " ")
}

func normalizeMemoryDigits(raw string) string {
	thaiMap := strings.Map(func(r rune) rune {
		if r >= '๐' && r <= '๙' {
			return '0' + r - '๐'
		}
		return r
	}, raw)
	return memorySepStripRe.ReplaceAllString(thaiMap, "")
}

func redactInlineMemoryPII(cleaned string) string {
	redacted := memoryHNRedactRe.ReplaceAllString(cleaned, "[REDACTED_HN]")
	redacted = memoryEmailRedactRe.ReplaceAllString(redacted, "[REDACTED_EMAIL]")
	return collapseMemoryWhitespace(redacted)
}

func validateMemoryContent(raw string) (string, string) {
	cleaned := collapseMemoryWhitespace(raw)
	runeCount := len([]rune(cleaned))
	if runeCount == 0 {
		return "", "memory_empty"
	}
	if runeCount < minMemoryRunes {
		return "", "memory_too_short"
	}
	if runeCount > maxMemoryRunes {
		return "", "memory_too_long"
	}
	if memorySecretPattern.MatchString(cleaned) {
		return "", "memory_secret_blocked"
	}
	if memoryLongDigitsRe.MatchString(normalizeMemoryDigits(cleaned)) {
		return "", "memory_pii_digits_blocked"
	}
	if botXMLDelimiterRe.MatchString(cleaned) || !agent.InspectPromptSafety(cleaned).Safe {
		return "", "memory_injection_blocked"
	}
	if phiguard.Check(phiguard.Field{Name: "memory", Text: cleaned}) != nil || phiguard.MentionsHealth(cleaned) {
		return "", "memory_sensitive_content"
	}
	redacted := redactInlineMemoryPII(cleaned)
	if len([]rune(redacted)) < minMemoryRunes {
		return "", "memory_too_short"
	}
	return redacted, ""
}

// screenMemoryBundleCombined checks tab-joined active memories (whole and pairwise against the incoming
// entry in both orders) to block split-payload PHI, secret, digit-PII, XML-delimiter, and prompt-injection attacks.
func screenMemoryBundleCombined(contents []string) string {
	if len(contents) <= 1 {
		return ""
	}
	checkJoined := func(joined string) string {
		if phiguard.Check(phiguard.Field{Name: "memory_bundle", Text: joined}) != nil || phiguard.MentionsHealth(joined) {
			return "memory_sensitive_content"
		}
		if memorySecretPattern.MatchString(joined) {
			return "memory_secret_blocked"
		}
		if memoryLongDigitsRe.MatchString(normalizeMemoryDigits(joined)) {
			return "memory_pii_digits_blocked"
		}
		if botXMLDelimiterRe.MatchString(joined) || !agent.InspectPromptSafety(joined).Safe {
			return "memory_injection_blocked"
		}
		return ""
	}
	if reason := checkJoined(strings.Join(contents, "\t")); reason != "" {
		return reason
	}
	last := contents[len(contents)-1]
	for _, prev := range contents[:len(contents)-1] {
		if reason := checkJoined(prev + "\t" + last); reason != "" {
			return reason
		}
		if reason := checkJoined(last + "\t" + prev); reason != "" {
			return reason
		}
	}
	return ""
}

func normalizeMemoryKind(raw string) (string, bool) {
	k := strings.ToLower(strings.TrimSpace(raw))
	switch k {
	case "", "fact":
		return "fact", true
	case "preference":
		return "preference", true
	case "decision":
		return "decision", true
	case "procedure":
		return "decision", true
	case "correction":
		return "fact", true
	default:
		return "", false
	}
}

func normalizeMemoryTier(raw string) (string, bool) {
	t := strings.ToLower(strings.TrimSpace(raw))
	switch t {
	case "", "semantic":
		return "semantic", true
	case "episodic", "procedural":
		return t, true
	default:
		return "", false
	}
}

// enforceMemoryTierPolicy blocks OWASP ASI06 persistent procedural rule injection
// unless explicitly approved by an organization Owner or Admin outside tool loops.
func enforceMemoryTierPolicy(actor erpwire.Actor, tier string, opts memoryWriteOptions) string {
	if tier != "procedural" {
		return ""
	}
	if opts.Source == "agent_tool" || !opts.AdminApproved || (actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin) {
		return "asi06_unapproved_procedural_memory_blocked"
	}
	return ""
}

func deriveMemorySubjectKey(content, explicitSubject string) string {
	if sub := strings.ToLower(collapseMemoryWhitespace(explicitSubject)); sub != "" {
		return sub
	}
	cleaned := collapseMemoryWhitespace(content)
	if cleaned == "" {
		return ""
	}
	lower := strings.ToLower(cleaned)
	for _, sep := range []string{": ", " = ", " คือ ", " เท่ากับ ", " เป็น ", " is ", " are ", " equals ", " was "} {
		if idx := strings.Index(lower, sep); idx > 0 {
			prefix := strings.TrimSpace(strings.TrimRight(lower[:idx], ":-,"))
			rLen := len([]rune(prefix))
			if rLen >= 3 && rLen <= 90 {
				return prefix
			}
		}
	}
	return ""
}

func memoryLexicalTopicWords(s string) map[string]struct{} {
	words := localai.LexicalWords(strings.ToLower(composeThaiNormalized(s)))
	out := make(map[string]struct{}, len(words))
	for _, w := range words {
		if len([]rune(w)) < 2 {
			continue
		}
		allDigits := true
		for _, r := range w {
			if !unicode.IsDigit(r) {
				allDigits = false
				break
			}
		}
		if !allDigits {
			out[w] = struct{}{}
		}
	}
	return out
}

func memoriesConflictOnSemanticSubject(existing aiMemoryItem, newCleaned, newKind, newSubjectKey string) bool {
	if existing.ValidTo != "" || existing.Tier != "semantic" {
		return false
	}
	if strings.EqualFold(collapseMemoryWhitespace(existing.Content), newCleaned) {
		return false
	}
	existingSubject := existing.SubjectKey
	if existingSubject == "" {
		existingSubject = deriveMemorySubjectKey(existing.Content, "")
	}
	if newSubjectKey != "" && existingSubject != "" && existingSubject == newSubjectKey {
		return true
	}
	if existing.Kind != newKind {
		return false
	}
	wA := memoryLexicalTopicWords(existing.Content)
	wB := memoryLexicalTopicWords(newCleaned)
	minLen := min(len(wA), len(wB))
	if minLen < 3 {
		return false
	}
	overlap := 0
	for w := range wA {
		if _, ok := wB[w]; ok {
			overlap++
		}
	}
	return overlap >= 3 && float64(overlap)/float64(minLen) >= 0.65
}

func formatConfidenceNumber(raw json.RawMessage, fallback string) (json.Number, float64, bool) {
	if len(bytes.TrimSpace(raw)) == 0 {
		f, _ := strconv.ParseFloat(fallback, 64)
		return json.Number(fallback), f, true
	}
	s := strings.TrimSpace(strings.Trim(string(raw), `"`))
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f < 0 || f > 1 {
		return "", 0, false
	}
	formatted := strconv.FormatFloat(f, 'f', 2, 64)
	return json.Number(formatted), f, true
}

func memoryHarnessNamespace(orgID, userID string) string {
	return "memory:" + orgID + ":" + userID
}

func (rt *daemonRuntime) syncMemoryToHarness(ctx context.Context, item aiMemoryItem) {
	if rt.harnessDB == nil || item.ID == "" || item.OrgID == "" || item.UserID == "" {
		return
	}
	if item.AgentID != "" || item.ValidTo != "" {
		rt.deleteMemoryFromHarness(ctx, item.OrgID, item.UserID, item.ID)
		return
	}
	_ = rt.harnessDB.SaveMemory(ctx, harnessdb.MemoryRecord{
		ID:    item.ID,
		OrgID: memoryHarnessNamespace(item.OrgID, item.UserID),
		Title: item.Kind,
		Body:  item.Content,
	})
}

func (rt *daemonRuntime) deleteMemoryFromHarness(ctx context.Context, orgID, userID, memoryID string) {
	if rt.harnessDB == nil || memoryID == "" || orgID == "" || userID == "" {
		return
	}
	_ = rt.harnessDB.DeleteMemory(ctx, memoryHarnessNamespace(orgID, userID), memoryID)
	_ = rt.harnessDB.DeleteMemory(ctx, "rag_user:"+orgID+":"+userID, "memory:"+memoryID+":0")
}

func rowToMemoryItem(row erpwire.Row) aiMemoryItem {
	conf := 1.0
	switch c := row["confidence"].(type) {
	case json.Number:
		if parsed, err := c.Float64(); err == nil {
			conf = parsed
		}
	case string:
		if parsed, err := strconv.ParseFloat(c, 64); err == nil {
			conf = parsed
		}
	case float64:
		conf = c
	}
	kind := stringValue(row["kind"])
	if kind == "" {
		kind = "preference"
	}
	return aiMemoryItem{
		ID:                   stringValue(row["id"]),
		OrgID:                stringValue(row["org_id"]),
		UserID:               stringValue(row["user_id"]),
		AgentID:              stringValue(row["agent_id"]),
		Content:              stringValue(row["content"]),
		Kind:                 kind,
		Confidence:           conf,
		Revision:             int64Value(row["revision"]),
		SourceConversationID: stringValue(row["source_conversation_id"]),
		CreatedAt:            formatAnyTime(row["created_at"]),
		UpdatedAt:            formatAnyTime(row["updated_at"]),
	}
}

func formatAnyTime(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case string:
		return t
	case time.Time:
		return t.UTC().Format(time.RFC3339)
	default:
		return fmt.Sprint(t)
	}
}

func memoryAtSite(row erpwire.Row, site string) bool {
	sites := parseJSONStringSlice(row["site_codes"])
	return len(sites) == 0 || slices.Contains(sites, site)
}

func (rt *daemonRuntime) listActorMemories(ctx context.Context, actor erpwire.Actor) ([]aiMemoryItem, error) {
	if rt.erpStore == nil {
		return nil, erpwire.ErrAuthUnavailable
	}
	var sel erpwire.Selection
	err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		var txErr error
		sel, txErr = tx.Select(ctx, erpwire.Select{
			Table:   "agent_memories",
			Columns: []string{"id", "org_id", "user_id", "content", "kind", "confidence", "revision", "agent_id", "source_conversation_id", "site_codes", "created_at", "updated_at"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
			},
			Order: []erpwire.Order{{Column: "updated_at", Descending: true}, {Column: "id", Descending: true}},
			Limit: maxMemoriesPerUser,
		})
		return txErr
	})
	if err != nil {
		return nil, err
	}
	items := make([]aiMemoryItem, 0, len(sel.Rows))
	st := frontierStateFor(rt)
	for _, row := range sel.Rows {
		if !memoryAtSite(row, actor.SiteSelection().Site) {
			continue
		}
		item := rowToMemoryItem(row)
		item.Tier = "semantic"
		item.ValidFrom = item.CreatedAt
		if item.ValidFrom == "" {
			item.ValidFrom = item.UpdatedAt
		}
		if meta, ok := st.getMemoryMeta(item.OrgID, item.UserID, item.ID); ok {
			if meta.Tier != "" {
				item.Tier = meta.Tier
			}
			item.SubjectKey = meta.SubjectKey
			if meta.ValidFrom != "" {
				item.ValidFrom = meta.ValidFrom
			}
			item.ValidTo = meta.ValidTo
			item.SupersededBy = meta.SupersededBy
		} else {
			item.SubjectKey = deriveMemorySubjectKey(item.Content, "")
		}
		items = append(items, item)
		rt.syncMemoryToHarness(ctx, item)
	}
	return items, nil
}

func (rt *daemonRuntime) ensureMemoryConversationID(ctx context.Context, actor erpwire.Actor, preferredID string) (string, error) {
	trimmed := strings.TrimSpace(preferredID)
	if trimmed != "" && (rt.appPool == nil || uuid.Validate(trimmed) == nil) {
		var found string
		err := rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
			sel, txErr := tx.Select(ctx, erpwire.Select{
				Table:   "agent_conversations",
				Columns: []string{"id", "site_code"},
				Where: []erpwire.Predicate{
					{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
					{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
					{Column: "id", Op: erpwire.Equal, Value: trimmed},
					{Column: "agent_id", Op: erpwire.Equal, Value: nil},
				},
				Limit: 1,
			})
			if txErr != nil {
				return txErr
			}
			if len(sel.Rows) > 0 && stringValue(sel.Rows[0]["site_code"]) == actor.SiteSelection().Site {
				found = stringValue(sel.Rows[0]["id"])
			}
			return nil
		})
		if err == nil && found != "" {
			return found, nil
		}
	}

	var existingID string
	_ = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		sel, txErr := tx.Select(ctx, erpwire.Select{
			Table:   "agent_conversations",
			Columns: []string{"id", "agent_id", "title", "site_code"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
			},
			Order: []erpwire.Order{{Column: "updated_at", Descending: true}},
			Limit: 20,
		})
		if txErr != nil {
			return txErr
		}
		for _, row := range sel.Rows {
			if stringValue(row["site_code"]) != actor.SiteSelection().Site {
				continue
			}
			if row["agent_id"] != nil && stringValue(row["agent_id"]) != "" {
				continue
			}
			if stringValue(row["title"]) == "Long-term Memory Ledger" {
				existingID = stringValue(row["id"])
				return nil
			}
		}
		for _, row := range sel.Rows {
			if stringValue(row["site_code"]) != actor.SiteSelection().Site {
				continue
			}
			if row["agent_id"] == nil || stringValue(row["agent_id"]) == "" {
				existingID = stringValue(row["id"])
				return nil
			}
		}
		return nil
	})
	if existingID != "" {
		return existingID, nil
	}

	var createdID string
	err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		inserted, txErr := tx.Insert(ctx, erpwire.Insert{
			Table: "agent_conversations",
			Rows: []erpwire.Row{{
				"org_id":    actor.OrgID(),
				"user_id":   actor.UserID(),
				"title":     "Long-term Memory Ledger",
				"site_code": actor.SiteSelection().Site,
				"messages":  json.RawMessage("[]"),
				"revision":  0,
			}},
			Returning: []string{"id"},
		})
		if txErr != nil {
			return txErr
		}
		if len(inserted) > 0 {
			createdID = stringValue(inserted[0]["id"])
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if createdID == "" {
		return "", erpwire.ErrNotFound
	}
	return createdID, nil
}

func (rt *daemonRuntime) createMemoryRecord(
	ctx context.Context,
	actor erpwire.Actor,
	rawContent string,
	rawKind string,
	confNum json.Number,
	convID string,
	now time.Time,
) (aiMemoryItem, bool, string, error) {
	return rt.createMemoryRecordWithOptions(ctx, actor, rawContent, rawKind, confNum, convID, now, memoryWriteOptions{
		Tier:   "semantic",
		Source: "agent_tool",
	})
}

func (rt *daemonRuntime) createMemoryRecordWithOptions(
	ctx context.Context,
	actor erpwire.Actor,
	rawContent string,
	rawKind string,
	confNum json.Number,
	convID string,
	now time.Time,
	opts memoryWriteOptions,
) (aiMemoryItem, bool, string, error) {
	cleaned, reason := validateMemoryContent(rawContent)
	if reason != "" {
		return aiMemoryItem{}, false, reason, erpwire.ErrBadArguments
	}
	if phiguard.Check(phiguard.Field{Name: "memory", Text: cleaned}) != nil || phiguard.MentionsHealth(cleaned) {
		return aiMemoryItem{}, false, "memory_sensitive_content", erpwire.ErrBadArguments
	}
	kind, okKind := normalizeMemoryKind(rawKind)
	if !okKind {
		return aiMemoryItem{}, false, "invalid_memory_kind", erpwire.ErrBadArguments
	}
	tier, okTier := normalizeMemoryTier(opts.Tier)
	if !okTier {
		return aiMemoryItem{}, false, "invalid_memory_tier", erpwire.ErrBadArguments
	}
	if blockReason := enforceMemoryTierPolicy(actor, tier, opts); blockReason != "" {
		return aiMemoryItem{}, false, blockReason, erpwire.ErrBadArguments
	}
	subjectKey := deriveMemorySubjectKey(cleaned, opts.Subject)

	existing, err := rt.listActorMemories(ctx, actor)
	if err != nil {
		return aiMemoryItem{}, false, "read_failed", err
	}
	lowerCleaned := strings.ToLower(cleaned)
	activeContents := make([]string, 0, len(existing)+1)
	for _, item := range existing {
		if item.AgentID == "" && item.ValidTo == "" {
			if strings.ToLower(collapseMemoryWhitespace(item.Content)) == lowerCleaned && item.Tier == tier {
				return item, true, "", nil
			}
			activeContents = append(activeContents, item.Content)
		}
	}
	if len(existing) >= maxMemoriesPerUser {
		return aiMemoryItem{}, false, "memory_limit_reached", erpwire.ErrBadArguments
	}
	if splitReason := screenMemoryBundleCombined(append(activeContents, cleaned)); splitReason != "" {
		return aiMemoryItem{}, false, splitReason, erpwire.ErrBadArguments
	}

	resolvedConvID, err := rt.ensureMemoryConversationID(ctx, actor, convID)
	if err != nil {
		return aiMemoryItem{}, false, "conversation_required", err
	}

	var proposalID string
	err = rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		inserted, txErr := tx.Insert(ctx, erpwire.Insert{
			Table: "agent_memory_proposals",
			Rows: []erpwire.Row{{
				"org_id":          actor.OrgID(),
				"user_id":         actor.UserID(),
				"conversation_id": resolvedConvID,
				"content":         cleaned,
			}},
			Returning: []string{"id"},
		})
		if txErr != nil {
			return txErr
		}
		if len(inserted) == 0 {
			return erpwire.ErrNotFound
		}
		proposalID = stringValue(inserted[0]["id"])
		if _, txErr = tx.Command(ctx, "confirm_agent_memory", erpwire.Row{
			"p_org_id":      actor.OrgID(),
			"p_proposal_id": proposalID,
		}); txErr != nil {
			return txErr
		}
		if _, txErr = tx.Command(ctx, "edit_agent_memory", erpwire.Row{
			"p_org_id":     actor.OrgID(),
			"p_memory_id":  proposalID,
			"p_revision":   0,
			"p_content":    cleaned,
			"p_kind":       kind,
			"p_confidence": confNum,
		}); txErr != nil {
			return txErr
		}
		return nil
	})
	if err != nil {
		return aiMemoryItem{}, false, "persist_failed", err
	}

	nowISO := now.UTC().Format(time.RFC3339)
	st := frontierStateFor(rt)
	st.setMemoryMeta(actor.OrgID(), actor.UserID(), proposalID, memoryTemporalMeta{
		Tier:       tier,
		SubjectKey: subjectKey,
		ValidFrom:  nowISO,
	})

	// Bi-temporal conflict resolution (Zep/Graphiti): non-destructively invalidate
	// prior active semantic facts on the same subject instead of silent overwrite.
	if tier == "semantic" {
		for _, prev := range existing {
			if prev.AgentID == "" && memoriesConflictOnSemanticSubject(prev, cleaned, kind, subjectKey) {
				prevFrom := prev.ValidFrom
				if prevFrom == "" {
					prevFrom = prev.CreatedAt
				}
				if prevFrom == "" {
					prevFrom = nowISO
				}
				prevSub := prev.SubjectKey
				if prevSub == "" {
					prevSub = subjectKey
				}
				st.setMemoryMeta(actor.OrgID(), actor.UserID(), prev.ID, memoryTemporalMeta{
					Tier:         prev.Tier,
					SubjectKey:   prevSub,
					ValidFrom:    prevFrom,
					ValidTo:      nowISO,
					SupersededBy: proposalID,
				})
				rt.deleteMemoryFromHarness(ctx, actor.OrgID(), actor.UserID(), prev.ID)
			}
		}
	}

	confFloat, _ := strconv.ParseFloat(string(confNum), 64)
	created := aiMemoryItem{
		ID:                   proposalID,
		OrgID:                actor.OrgID(),
		UserID:               actor.UserID(),
		Content:              cleaned,
		Kind:                 kind,
		Tier:                 tier,
		SubjectKey:           subjectKey,
		Confidence:           confFloat,
		Revision:             1,
		ValidFrom:            nowISO,
		SourceConversationID: resolvedConvID,
		CreatedAt:            nowISO,
		UpdatedAt:            nowISO,
	}
	rt.syncMemoryToHarness(ctx, created)
	return created, false, "", nil
}

func (rt *daemonRuntime) updateMemoryRecordWithOptions(
	ctx context.Context,
	actor erpwire.Actor,
	memoryID string,
	revision int64,
	rawContent string,
	rawKind string,
	confNum json.Number,
	now time.Time,
	opts memoryWriteOptions,
) (aiMemoryItem, string, error) {
	cleaned, reason := validateMemoryContent(rawContent)
	if reason != "" {
		return aiMemoryItem{}, reason, erpwire.ErrBadArguments
	}
	kind, okKind := normalizeMemoryKind(rawKind)
	if !okKind {
		return aiMemoryItem{}, "invalid_memory_kind", erpwire.ErrBadArguments
	}
	if strings.TrimSpace(memoryID) == "" || (rt.appPool != nil && uuid.Validate(memoryID) != nil) {
		return aiMemoryItem{}, "invalid_memory_id", erpwire.ErrBadArguments
	}

	st := frontierStateFor(rt)
	prevMeta, hasPrev := st.getMemoryMeta(actor.OrgID(), actor.UserID(), memoryID)
	tierRaw := opts.Tier
	if strings.TrimSpace(tierRaw) == "" && hasPrev && prevMeta.Tier != "" {
		tierRaw = prevMeta.Tier
	}
	tier, okTier := normalizeMemoryTier(tierRaw)
	if !okTier {
		return aiMemoryItem{}, "invalid_memory_tier", erpwire.ErrBadArguments
	}
	if blockReason := enforceMemoryTierPolicy(actor, tier, opts); blockReason != "" {
		return aiMemoryItem{}, blockReason, erpwire.ErrBadArguments
	}
	if existing, lErr := rt.listActorMemories(ctx, actor); lErr == nil {
		activeContents := make([]string, 0, len(existing)+1)
		for _, item := range existing {
			if item.ID != memoryID && item.AgentID == "" && item.ValidTo == "" {
				activeContents = append(activeContents, item.Content)
			}
		}
		if splitReason := screenMemoryBundleCombined(append(activeContents, cleaned)); splitReason != "" {
			return aiMemoryItem{}, splitReason, erpwire.ErrBadArguments
		}
	}

	err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		_, txErr := tx.Command(ctx, "edit_agent_memory", erpwire.Row{
			"p_org_id":     actor.OrgID(),
			"p_memory_id":  memoryID,
			"p_revision":   revision,
			"p_content":    cleaned,
			"p_kind":       kind,
			"p_confidence": confNum,
		})
		return txErr
	})
	if err != nil {
		return aiMemoryItem{}, "update_failed", err
	}

	nowISO := now.UTC().Format(time.RFC3339)
	validFrom := nowISO
	if hasPrev && prevMeta.ValidFrom != "" {
		validFrom = prevMeta.ValidFrom
	}
	subjectKey := deriveMemorySubjectKey(cleaned, opts.Subject)
	if subjectKey == "" && hasPrev {
		subjectKey = prevMeta.SubjectKey
	}
	st.setMemoryMeta(actor.OrgID(), actor.UserID(), memoryID, memoryTemporalMeta{
		Tier:         tier,
		SubjectKey:   subjectKey,
		ValidFrom:    validFrom,
		ValidTo:      prevMeta.ValidTo,
		SupersededBy: prevMeta.SupersededBy,
	})

	confFloat, _ := strconv.ParseFloat(string(confNum), 64)
	updated := aiMemoryItem{
		ID:           memoryID,
		OrgID:        actor.OrgID(),
		UserID:       actor.UserID(),
		Content:      cleaned,
		Kind:         kind,
		Tier:         tier,
		SubjectKey:   subjectKey,
		Confidence:   confFloat,
		Revision:     revision + 1,
		ValidFrom:    validFrom,
		ValidTo:      prevMeta.ValidTo,
		SupersededBy: prevMeta.SupersededBy,
		UpdatedAt:    nowISO,
	}
	rt.syncMemoryToHarness(ctx, updated)
	return updated, "", nil
}

func (rt *daemonRuntime) deleteMemoryRecord(ctx context.Context, actor erpwire.Actor, memoryID string) (aiMemoryItem, error) {
	if strings.TrimSpace(memoryID) == "" || (rt.appPool != nil && uuid.Validate(memoryID) != nil) {
		return aiMemoryItem{}, erpwire.ErrBadArguments
	}
	var deletedItem aiMemoryItem
	err := rt.erpStore.Write(ctx, actor, func(tx erpwire.WriteTx) error {
		deleted, txErr := tx.Delete(ctx, "agent_memories", []erpwire.Predicate{
			{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
			{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
			{Column: "id", Op: erpwire.Equal, Value: memoryID},
		}, []string{"id", "org_id", "user_id", "content", "kind", "confidence", "revision"})
		if txErr != nil {
			return txErr
		}
		if len(deleted) == 0 {
			return erpwire.ErrNotFound
		}
		deletedItem = rowToMemoryItem(deleted[0])
		return nil
	})
	if err != nil {
		return aiMemoryItem{}, err
	}
	st := frontierStateFor(rt)
	if meta, ok := st.getMemoryMeta(actor.OrgID(), actor.UserID(), memoryID); ok {
		deletedItem.Tier = meta.Tier
		deletedItem.SubjectKey = meta.SubjectKey
		deletedItem.ValidFrom = meta.ValidFrom
		deletedItem.ValidTo = meta.ValidTo
		deletedItem.SupersededBy = meta.SupersededBy
		st.deleteMemoryMeta(actor.OrgID(), actor.UserID(), memoryID)
	} else {
		deletedItem.Tier = "semantic"
	}
	rt.deleteMemoryFromHarness(ctx, actor.OrgID(), actor.UserID(), memoryID)
	return deletedItem, nil
}

func (rt *daemonRuntime) recallRelevantMemories(ctx context.Context, actor erpwire.Actor, query string, limit int) []aiMemoryItem {
	if limit <= 0 {
		limit = 6
	}
	all, err := rt.listActorMemories(ctx, actor)
	if err != nil || len(all) == 0 {
		return nil
	}
	active := make([]aiMemoryItem, 0, len(all))
	for _, item := range all {
		if item.AgentID == "" && item.ValidTo == "" {
			active = append(active, item)
		}
	}
	if len(active) == 0 {
		return nil
	}
	terms := tokenizeRAGTerms(query)
	ftsMatches := make(map[string]bool)
	if rt.harnessDB != nil && len(terms) > 0 {
		ns := memoryHarnessNamespace(actor.OrgID(), actor.UserID())
		for _, term := range terms[:min(5, len(terms))] {
			if recs, fErr := rt.harnessDB.SearchFTS(ctx, ns, term, 12); fErr == nil {
				for _, rec := range recs {
					ftsMatches[rec.ID] = true
				}
			}
		}
	}

	scored := make([]aiMemoryItem, 0, len(active))
	for idx, item := range active {
		score := item.Confidence*0.2 + float64(len(active)-idx)/float64(max(1, len(active)))*0.15
		lowerBody := strings.ToLower(composeThaiNormalized(item.Content))
		overlap := 0
		for _, term := range terms {
			if strings.Contains(lowerBody, term) {
				overlap++
			}
		}
		score += float64(overlap) * 1.2
		matchSrc := "recent"
		if overlap > 0 {
			matchSrc = "lexical"
		}
		if ftsMatches[item.ID] {
			score += 1.0
			matchSrc = "fts5"
		}
		item.MatchSource = matchSrc
		item.Score = score
		scored = append(scored, item)
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].Score != scored[j].Score {
			return scored[i].Score > scored[j].Score
		}
		return scored[i].UpdatedAt > scored[j].UpdatedAt
	})
	if len(scored) > limit {
		scored = scored[:limit]
	}
	return scored
}

func detectExplicitMemoryIntent(prompt string) (action, text string) {
	action, forms := explicitMemoryIntent(prompt)
	if action == "" {
		return "", ""
	}
	return action, forms[len(forms)-1]
}

// explicitMemoryIntent gives every reading of the fact a request names, from the words as typed to the fact with
// its polite tail and quotes dropped (the last), so forget can require an exact match without guessing a reading.
func explicitMemoryIntent(prompt string) (action string, forms []string) {
	trimmed := strings.TrimSpace(composeThaiNormalized(prompt))
	if action, rest, unsure := thaiMemoryCommand(trimmed); action != "" {
		if unsure {
			return "", nil // no consent until the user confirms the fact (unsureMemoryCommand)
		}
		return action, memoryIntentForms(rest)
	}
	for _, in := range []struct {
		action string
		re     *regexp.Regexp
	}{{"remember", rememberEnRe}, {"forget", forgetEnRe}} {
		// The phrase ends on a whole word: "Remember Thatcher?" and "Remember that's fine" are no request (AU1 R6).
		if m := in.re.FindStringSubmatchIndex(trimmed); m != nil && strings.TrimSpace(trimmed[m[2]:m[3]]) != "" && wordBoundary(trimmed, m[2]) {
			return in.action, memoryIntentForms(trimmed[m[2]:m[3]])
		}
	}
	return "", nil
}

// unsureMemoryCommand gives the action and fact of a Thai command whose fact boundary is a guess (thaiMemoryCommand),
// for chat to confirm instead of saving or forgetting.
func unsureMemoryCommand(prompt string) (action, fact string) {
	if action, rest, unsure := thaiMemoryCommand(strings.TrimSpace(composeThaiNormalized(prompt))); unsure {
		forms := memoryIntentForms(rest)
		return action, forms[len(forms)-1]
	}
	return "", ""
}

// memoryConfirmReply asks the user to confirm the fact an unsure command would save or forget, with the spaced
// command that does it. It echoes the user's words, so the patient-data gate screens it like forgetNotDoneReply.
func memoryConfirmReply(action, fact string) string {
	verb := "จำ"
	if action == "forget" {
		verb = "ลืม"
	}
	return redactImageReply(`ต้องการให้` + verb + `ว่า "` + fact + `" ไหม ถ้าใช่ พิมพ์: ` + verb + ` ` + fact)
}

// memoryTailParticles are the polite closers a Thai memory request ends with, alone or chained (นะครับ, หน่อยนะคะ).
var memoryTailParticles = wordKeys("ครับ", "ค่ะ", "คะ", "จ้ะ", "นะ", "หน่อย", "ได้เลย")

// memoryNamingWords introduce a name, so a particle-like word after them is the name (ลูกค้าชื่อหน่อย), not a tail.
var memoryNamingWords = wordKeys("ชื่อ", "ชื่อเล่น", "เรียก", "นาม")

// memoryIntentForms drops the polite tail and quotes a Thai request wraps around the fact
// (`ลืมเรื่อง "X" ได้เลยครับ`), so forget can match the saved text and remember saves only X (the last form).
// คะ, นะ and หน่อย also end words (โยคะ, ชนะ) and นาม ends เวียดนาม: a particle or naming word counts only as
// whole words (wordTokens), so a whole chain goes (รายงานสั้นนะครับ) and those words stay (AU1 R2, R4); after a
// naming word it is the name and stays (AU1 R3).
func memoryIntentForms(raw string) []string {
	s := strings.TrimSpace(raw)
	forms := []string{s}
	toks := wordTokens(s)
	for len(toks) > 0 && toks[len(toks)-1].end == len(s) {
		j := -1
		for _, p := range memoryTailParticles {
			if j = wordSuffix(toks, p); j >= 0 {
				break
			}
		}
		if j <= 0 {
			break
		}
		named := toks[:j]
		if named[j-1].key == "ว่า" {
			named = named[:j-1]
		}
		if slices.ContainsFunc(memoryNamingWords, func(w string) bool { return wordSuffix(named, w) >= 0 }) {
			break
		}
		s = strings.TrimSpace(s[:toks[j].start])
		toks = toks[:j]
		forms = append(forms, s)
	}
	if r := []rune(s); len(r) > 2 && strings.ContainsRune(`"“'«`, r[0]) && strings.ContainsRune(`"”'»`, r[len(r)-1]) {
		forms = append(forms, strings.TrimSpace(string(r[1:len(r)-1])))
	}
	return forms
}

// findMemoryToForget reads the user's forget request and deletes nothing itself; see forgetMatch.
func (rt *daemonRuntime) findMemoryToForget(ctx context.Context, actor erpwire.Actor, prompt string) (aiMemoryItem, bool, []aiMemoryItem, bool) {
	all, err := rt.listActorMemories(ctx, actor)
	if err != nil {
		return aiMemoryItem{}, false, nil, false
	}
	_, forms := explicitMemoryIntent(prompt)
	return forgetMatch(all, forms, forgetsTopic(prompt))
}

// forgetsTopic reports a forget request that names a subject (ลืมเรื่อง X, forget about X) rather than one saved
// fact (ลืม X, forget X): see forgetMatch (item 271 r2).
func forgetsTopic(prompt string) bool {
	trimmed := strings.TrimSpace(composeThaiNormalized(prompt))
	if action, rest, _ := thaiMemoryCommand(trimmed); action == "forget" {
		return strings.HasSuffix(strings.TrimRight(strings.TrimSuffix(trimmed, rest), " \t:："), "เรื่อง")
	}
	m := forgetEnRe.FindStringSubmatchIndex(trimmed)
	return m != nil && strings.Contains(strings.ToLower(trimmed[:m[2]]), "about")
}

// forgetMatch gives the one active memory whose saved text equals a reading of the forget request, case and
// spacing aside, when the request names no other. A request names the memories equal to one of its readings; when
// it names none, or forgets a topic (ลืมเรื่อง X, forget about X), also every memory carrying all its words, a
// one-letter A or ๒ included (item 271 r2: กะดึก beside its three shift memories, project A is not project B). So
// ลืมกาแฟดำ deletes กาแฟดำ beside กาแฟดำเย็น (AU1 R3) and ลืมเรื่องกาแฟดำ names both. Several named give no match
// and go together on chat's one confirm (named, item 271 ME04, ME12), as does everything about me. Otherwise no
// match, and the memories sharing at least half the request's words to ask about: a guess never deletes (AU1 R3).
func forgetMatch(all []aiMemoryItem, forms []string, topic bool) (aiMemoryItem, bool, []aiMemoryItem, bool) {
	key := func(s string) string { return strings.ToLower(collapseMemoryWhitespace(s)) }
	wanted := map[string]bool{}
	for _, f := range forms {
		if k := key(f); k != "" {
			wanted[k] = true
		}
	}
	if len(wanted) == 0 {
		return aiMemoryItem{}, false, nil, false
	}
	var words []string // whole words only: งาน is not a word of รายงาน, views not of reviews (AU1 R4)
	for _, t := range wordTokens(key(forms[len(forms)-1])) {
		words = append(words, t.key)
	}
	type closeItem struct {
		item aiMemoryItem
		hits int
	}
	var exact []aiMemoryItem
	var near []closeItem
	for _, item := range all {
		if item.AgentID != "" || item.ValidTo != "" {
			continue
		}
		content := key(item.Content)
		if wanted[content] {
			exact = append(exact, item)
			continue
		}
		hits, have := 0, map[string]bool{}
		for _, t := range wordTokens(content) {
			have[t.key] = true
		}
		for _, w := range words {
			if have[w] {
				hits++
			}
		}
		if hits > 0 && hits*2 >= len(words) {
			near = append(near, closeItem{item, hits})
		}
	}
	candidates := []aiMemoryItem{}
	// "everything about me" names every active memory of the user (ME12), and is read before an exact match: a
	// memory saying those very words is one of them, deleted alone only when it is the only one (item 271 r1).
	if forgetsEverything(forms[len(forms)-1]) {
		for _, item := range all {
			if item.AgentID == "" && item.ValidTo == "" {
				candidates = append(candidates, item)
			}
		}
		if len(candidates) > 1 || len(exact) == 0 {
			return aiMemoryItem{}, false, candidates, true
		}
	}
	slices.SortStableFunc(near, func(a, b closeItem) int { return b.hits - a.hits })
	named := exact
	if topic || len(exact) == 0 {
		named = slices.Clone(exact) // one shared word is another subject: กะว่า (intend) or ตอนดึก is not กะดึก
		for _, c := range near {
			if c.hits == len(words) {
				named = append(named, c.item)
			}
		}
	}
	switch {
	case len(named) == 1 && len(exact) == 1:
		return exact[0], true, nil, false
	case len(named) > 1:
		return aiMemoryItem{}, false, named, true
	}
	for _, c := range near[:min(len(near), 5)] {
		candidates = append(candidates, c.item)
	}
	return aiMemoryItem{}, false, candidates, false
}

// forgetNotDoneReply tells the user nothing was deleted, lists the close memories and says how to delete one,
// in the language of the request. It echoes the user's words, so the patient-data gate screens it before it is
// shown or saved (AU1 R4). Without candidates it reads true for none and for several exact matches alike.
func forgetNotDoneReply(prompt, target string, candidates []aiMemoryItem) string {
	quoted := make([]string, len(candidates))
	for i, c := range candidates {
		quoted[i] = `"` + maskMemoryText(c.Content) + `"`
	}
	list := strings.Join(quoted, ", ")
	var reply string
	switch {
	case hasThai(prompt) && len(candidates) > 0:
		reply = `ยังไม่ได้ลบความจำใด เพราะไม่มีรายการเดียวที่ตรงกับ "` + target + `" พอดี รายการที่ใกล้เคียง: ` + list +
			` หากต้องการลบรายการใด พิมพ์ "ลืม" ตามด้วยข้อความของรายการนั้นให้ครบ`
	case hasThai(prompt):
		reply = `ยังไม่ได้ลบความจำใด เพราะไม่มีความจำรายการเดียวที่ตรงกับ "` + target + `" พอดี ตรวจข้อความแล้วพิมพ์ "ลืม" ตามด้วยข้อความของความจำให้ครบ`
	case len(candidates) > 0:
		reply = `Nothing was forgotten: no single saved memory matches "` + target + `" exactly. Close matches: ` + list +
			`. To forget one, send "forget" followed by its full text.`
	default:
		reply = `Nothing was forgotten: no single saved memory matches "` + target + `" exactly. Check the wording and send "forget" followed by the memory's full text.`
	}
	return redactImageReply(reply)
}

type aiMemoryPostRequest struct {
	Content        string          `json:"content"`
	Kind           string          `json:"kind"`
	Tier           string          `json:"tier"`
	Subject        string          `json:"subject"`
	AdminApproved  bool            `json:"admin_approved"`
	Confidence     json.RawMessage `json:"confidence"`
	ConversationID string          `json:"conversation_id"`
}

type aiMemoryPatchRequest struct {
	ID            string          `json:"id"`
	Revision      int64           `json:"revision"`
	Content       string          `json:"content"`
	Kind          string          `json:"kind"`
	Tier          string          `json:"tier"`
	Subject       string          `json:"subject"`
	AdminApproved bool            `json:"admin_approved"`
	Confidence    json.RawMessage `json:"confidence"`
}

func summarizeActorMemoryTiers(items []aiMemoryItem) (activeCount, supersededCount int, tiers map[string]int) {
	tiers = map[string]int{"episodic": 0, "semantic": 0, "procedural": 0}
	for _, item := range items {
		if item.ValidTo == "" {
			activeCount++
		} else {
			supersededCount++
		}
		tier := item.Tier
		if tier == "" {
			tier = "semantic"
		}
		tiers[tier]++
	}
	return activeCount, supersededCount, tiers
}

func (rt *daemonRuntime) handleAIMemories(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodPost, http.MethodPatch, http.MethodDelete) {
			return
		}
		now := nowFn()
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, now, "")
		if !ok {
			return
		}
		if rt.erpStore == nil {
			rpcutil.WriteError(w, erpwire.ErrAuthUnavailable)
			return
		}

		switch r.Method {
		case http.MethodGet:
			items, err := rt.listActorMemories(ctx, actor)
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			activeCount, supersededCount, tierCounts := summarizeActorMemoryTiers(items)
			filterQ := strings.ToLower(strings.TrimSpace(composeThaiNormalized(r.URL.Query().Get("q"))))
			filterKind := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind")))
			filterTier := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("tier")))
			activeOnly := strings.EqualFold(strings.TrimSpace(r.URL.Query().Get("active_only")), "true")
			if filterQ != "" || filterKind != "" || filterTier != "" || activeOnly {
				terms := tokenizeRAGTerms(filterQ)
				filtered := make([]aiMemoryItem, 0, len(items))
				for _, item := range items {
					if activeOnly && item.ValidTo != "" {
						continue
					}
					if filterKind != "" && filterKind != "all" && item.Kind != filterKind {
						continue
					}
					if filterTier != "" && filterTier != "all" && item.Tier != filterTier {
						continue
					}
					if filterQ != "" {
						lowerBody := strings.ToLower(composeThaiNormalized(item.Content))
						matched := strings.Contains(lowerBody, filterQ)
						if !matched && len(terms) > 0 {
							for _, term := range terms {
								if strings.Contains(lowerBody, term) {
									matched = true
									break
								}
							}
						}
						if !matched {
							continue
						}
					}
					filtered = append(filtered, item)
				}
				items = filtered
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"items":                 items,
				"total":                 len(items),
				"active_count":          activeCount,
				"superseded_count":      supersededCount,
				"tiers":                 tierCounts,
				"bitemporal":            true,
				"asi06_procedural_lock": true,
				"max_memories":          maxMemoriesPerUser,
				"harness_db_active":     rt.harnessDB != nil,
				"org_id":                actor.OrgID(),
			})

		case http.MethodPost:
			var req aiMemoryPostRequest
			if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			confNum, _, okConf := formatConfidenceNumber(req.Confidence, "0.90")
			if !okConf {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_confidence"})
				return
			}
			item, dedup, reason, err := rt.createMemoryRecordWithOptions(ctx, actor, req.Content, req.Kind, confNum, req.ConversationID, now, memoryWriteOptions{
				Tier:          req.Tier,
				Subject:       req.Subject,
				Source:        "api",
				AdminApproved: req.AdminApproved,
			})
			if err != nil {
				if errors.Is(err, erpwire.ErrBadArguments) && reason != "" {
					status := http.StatusBadRequest
					switch reason {
					case "asi06_unapproved_procedural_memory_blocked":
						status = http.StatusForbidden
					case "memory_sensitive_content":
						status = http.StatusUnprocessableEntity
					}
					rpcutil.WriteJSON(w, status, map[string]string{"error": reason})
					return
				}
				rpcutil.WriteError(w, err)
				return
			}
			statusCode := http.StatusCreated
			if dedup {
				statusCode = http.StatusOK
			}
			rpcutil.WriteJSON(w, statusCode, map[string]any{
				"item":         item,
				"deduplicated": dedup,
			})

		case http.MethodPatch:
			var req aiMemoryPatchRequest
			if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			confNum, _, okConf := formatConfidenceNumber(req.Confidence, "0.90")
			if !okConf {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_confidence"})
				return
			}
			item, reason, err := rt.updateMemoryRecordWithOptions(ctx, actor, req.ID, req.Revision, req.Content, req.Kind, confNum, now, memoryWriteOptions{
				Tier:          req.Tier,
				Subject:       req.Subject,
				Source:        "api",
				AdminApproved: req.AdminApproved,
			})
			if err != nil {
				if errors.Is(err, erpwire.ErrBadArguments) && reason != "" {
					status := http.StatusBadRequest
					switch reason {
					case "asi06_unapproved_procedural_memory_blocked":
						status = http.StatusForbidden
					case "memory_sensitive_content":
						status = http.StatusUnprocessableEntity
					}
					rpcutil.WriteJSON(w, status, map[string]string{"error": reason})
					return
				}
				rpcutil.WriteError(w, err)
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"item": item})

		case http.MethodDelete:
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			deleted, err := rt.deleteMemoryRecord(ctx, actor, id)
			if err != nil {
				rpcutil.WriteError(w, err)
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"ok":      true,
				"id":      id,
				"deleted": deleted,
			})
		}
	}
}

type conversationSummaryState struct {
	OtherSite  bool
	Through    int
	Live       int                    // live messages among the first Through stored ones: where the summary ends in the live thread
	Thread     []aiChatHistoryMessage // every live stored message, the server copy of the client history
	Summary    string
	Summarizer string
}

func (rt *daemonRuntime) loadConversationSummary(ctx context.Context, actor erpwire.Actor, convID string) (conversationSummaryState, bool) {
	if convID == "" || rt.erpStore == nil || (rt.appPool != nil && uuid.Validate(convID) != nil) {
		return conversationSummaryState{}, false
	}
	var state conversationSummaryState
	var found bool
	_ = rt.erpStore.Read(ctx, actor, func(tx erpwire.ReadTx) error {
		// Through indexes the stored array, superseded entries included; the client history lists live ones only.
		conv, err := tx.Select(ctx, erpwire.Select{Table: "agent_conversations", Columns: []string{"id", "messages", "site_code", "bot_id"}, Where: []erpwire.Predicate{
			{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
			{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
			{Column: "id", Op: erpwire.Equal, Value: convID},
		}, Limit: 1})
		if err != nil || len(conv.Rows) == 0 {
			found = false
			return err
		}
		msgs := conversationMessages(conv.Rows[0]["messages"])
		if _, hidden, err := erpHistoryFiles(ctx, tx, actor, conv.Rows[0], false); err != nil || hidden {
			state.OtherSite = true
			return err
		}
		for _, m := range liveConversationMessages(msgs) {
			obj, _ := m.(map[string]any)
			state.Thread = append(state.Thread, aiChatHistoryMessage{Role: stringValue(obj["role"]), Content: stringValue(obj["content"])})
		}
		sel, err := tx.Select(ctx, erpwire.Select{
			Table:   "agent_conversation_summaries",
			Columns: []string{"conversation_id", "through", "summary", "summarizer"},
			Where: []erpwire.Predicate{
				{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
				{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
				{Column: "conversation_id", Op: erpwire.Equal, Value: convID},
			},
			Order: []erpwire.Order{{Column: "through", Descending: true}},
			Limit: 1,
		})
		if err != nil || len(sel.Rows) == 0 {
			return err
		}
		row := sel.Rows[0]
		state.Through = int(int64Value(row["through"]))
		state.Summary = stringValue(row["summary"])
		state.Summarizer = stringValue(row["summarizer"])
		found = state.Through > 0 && state.Summary != ""
		if !found {
			return nil
		}
		state.Live = len(liveConversationMessages(msgs[:min(state.Through, len(msgs))]))
		return nil
	})
	return state, found
}

// maybeRollConversationSummary folds older live turns into the rolling summary. stored is the whole stored
// array at revision rev, superseded entries included: through indexes it, the same index the
// agent_summary_stale trigger compares, so a rewind that stamps a covered entry drops the summary.
// keptFrom is the first client-history message the budget guard still sent; the summary covers every turn before it.
func (rt *daemonRuntime) maybeRollConversationSummary(ctx context.Context, actor erpwire.Actor, convID string, backend localAIBackend, model string, stored []any, rev int, keptFrom int) {
	if convID == "" || rt.erpStore == nil {
		return
	}
	var live []int
	for i, m := range stored {
		if obj, ok := m.(map[string]any); ok && obj["superseded_at"] == nil {
			live = append(live, i)
		}
	}
	if len(live) < 2 || (len(live) <= rollingTurnTrigger && keptFrom == 0) {
		return
	}
	// A live chat cancels ctx to stop the model call; the reads and the write still run.
	store := context.WithoutCancel(ctx)
	window := rollingRecentWindow
	if rt.env.prefixReuse() {
		window = rollingChunkWindow
	}
	// The client history lists live messages only, so keptFrom indexes live.
	targetThrough := live[max(len(live)-window, min(keptFrom, len(live)-1))]
	if targetThrough < 1 || targetThrough > 100 {
		return
	}
	prev, _ := rt.loadConversationSummary(store, actor, convID)
	// Roll in chunks: between rolls the thread start holds still, so the model server reuses its cached history.
	if rt.env.prefixReuse() && keptFrom == 0 && len(live)-sort.SearchInts(live, prev.Through) <= rollingTurnTrigger {
		return
	}
	if targetThrough <= prev.Through {
		return
	}

	var sliceBuf strings.Builder
	for i := prev.Through; i < targetThrough && i < len(stored); i++ {
		m, ok := stored[i].(map[string]any)
		if !ok || m["superseded_at"] != nil {
			continue
		}
		role := stringValue(m["role"])
		content := strings.TrimSpace(stringValue(m["content"]))
		if content == "" {
			continue
		}
		if len([]rune(content)) > 240 {
			content = string([]rune(content)[:240]) + "..."
		}
		sliceBuf.WriteString(role)
		sliceBuf.WriteString(": ")
		sliceBuf.WriteString(content)
		sliceBuf.WriteByte('\n')
	}

	summaryText := strings.TrimSpace(redactImageReply(rt.summarizeViaAIOrExtractive(ctx, backend, model, prev.Summary, sliceBuf.String())))
	if summaryText == "" {
		return
	}
	runes := []rune(summaryText)
	if len(runes) > 1500 {
		summaryText = string(runes[:1500])
	}
	summarizer := model
	if summarizer == "" {
		summarizer = "obserp-extractive"
	}
	if len(summarizer) > 180 {
		summarizer = summarizer[:180]
	}

	owner := []erpwire.Predicate{
		{Column: "org_id", Op: erpwire.Equal, Value: actor.OrgID()},
		{Column: "user_id", Op: erpwire.Equal, Value: actor.UserID()},
		{Column: "id", Op: erpwire.Equal, Value: convID},
		{Column: "revision", Op: erpwire.Equal, Value: rev},
	}
	_ = rt.erpStore.Write(store, actor, func(tx erpwire.WriteTx) error {
		// Lock the conversation at the summarised revision: a rewind since then may have superseded
		// covered turns, and one that commits after this insert drops the summary through the trigger.
		// The revision is written back unchanged, so neither the stale trigger nor the completion push fires.
		locked, err := tx.Update(store, "agent_conversations", erpwire.Row{"revision": rev}, owner, []string{"id"})
		if err != nil || len(locked) == 0 {
			return err
		}
		_, err = tx.Insert(store, erpwire.Insert{
			Table: "agent_conversation_summaries",
			Rows: []erpwire.Row{{
				"conversation_id": convID,
				"org_id":          actor.OrgID(),
				"user_id":         actor.UserID(),
				"through":         targetThrough,
				"summary":         summaryText,
				"summarizer":      summarizer,
			}},
			Returning: []string{"conversation_id", "through"},
		})
		return err
	})
}

func (rt *daemonRuntime) summarizeViaAIOrExtractive(ctx context.Context, backend localAIBackend, model, prevSummary, deltaTurns string) string {
	extractive := func() string {
		var parts []string
		if prevSummary != "" {
			parts = append(parts, prevSummary)
		}
		for _, line := range strings.Split(strings.TrimSpace(deltaTurns), "\n") {
			line = strings.TrimSpace(line)
			if line != "" {
				parts = append(parts, "• "+line)
			}
			if len(parts) >= 8 {
				break
			}
		}
		return strings.Join(parts, "\n")
	}

	if backend.Origin == "" || model == "" {
		return extractive()
	}
	// Runs after the reply, off the hot path, so a 27B model has time to finish.
	reqCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	prompt := "Update the running summary of this earlier ERP conversation in <= 8 bullets. Carry over every fact from the prior summary unless a new turn corrects it, and add the new turns' key points (keep doc numbers, exact Baht amounts, decisions, and facts the user stated such as names, codes, numbers and dates; no speculation).\n"
	if prevSummary != "" {
		prompt += "Prior summary:\n" + prevSummary + "\n\n"
	}
	prompt += "New turns:\n" + deltaTurns

	content, _, err := rt.runLocalSingleChat(reqCtx, backend, model, []map[string]any{
		{"role": "system", "content": "You produce ultra-concise factual working-memory summaries of ERP conversation turns."},
		{"role": "user", "content": prompt},
	}, nil, 60*time.Second, map[string]any{"stream": true, "stream_options": map[string]any{"include_usage": true}})
	if err != nil {
		log.Printf("obserpd ai: conversation summary kept extractive: %v", err)
	}
	if err != nil || content == "" || !agent.InspectPromptSafety(content).Safe {
		return extractive()
	}
	return content
}

// summaryGate keeps rolling-summary model calls out of a live chat's way: a roll starts only while no chat is in
// flight, and a chat that arrives cancels the running one. The cancelled roll still stores the extractive summary,
// so no trimmed turn goes uncovered, and the roll queued at that chat's end hands it to the model as the prior summary.
type summaryGate struct {
	mu     sync.Mutex
	chats  int
	cancel context.CancelFunc           // the running roll's; nil when none runs
	queued map[string]queuedSummaryRoll // one per conversation, the latest revision
}

type queuedSummaryRoll struct {
	ctx context.Context
	run func(context.Context)
}

// chatStarted holds summary rolls back until the returned release runs; release may run more than once.
func (rt *daemonRuntime) chatStarted() func() {
	g := &rt.summaryGate
	g.mu.Lock()
	g.chats++
	if g.cancel != nil {
		g.cancel()
	}
	g.mu.Unlock()
	return sync.OnceFunc(func() {
		g.mu.Lock()
		g.chats--
		g.mu.Unlock()
		rt.startQueuedRoll()
	})
}

func (rt *daemonRuntime) queueSummaryRoll(ctx context.Context, convID string, run func(context.Context)) {
	g := &rt.summaryGate
	g.mu.Lock()
	if g.queued == nil {
		g.queued = map[string]queuedSummaryRoll{}
	}
	if _, ok := g.queued[convID]; !ok {
		rt.summaryRolls.Add(1)
	}
	g.queued[convID] = queuedSummaryRoll{ctx: ctx, run: run}
	g.mu.Unlock()
	rt.startQueuedRoll()
}

// startQueuedRoll starts one queued roll when no chat and no other roll is running.
func (rt *daemonRuntime) startQueuedRoll() {
	g := &rt.summaryGate
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.chats > 0 || g.cancel != nil {
		return
	}
	for convID, roll := range g.queued {
		delete(g.queued, convID)
		ctx, cancel := context.WithCancel(roll.ctx)
		g.cancel = cancel
		go func() {
			defer rt.summaryRolls.Done()
			roll.run(ctx)
			cancel()
			g.mu.Lock()
			g.cancel = nil
			g.mu.Unlock()
			rt.startQueuedRoll()
		}()
		return
	}
}

// Unused import sentinel verification for slices & localai packages
var _ = slices.Contains[[]string, string]
var _ = localai.LexicalWords
