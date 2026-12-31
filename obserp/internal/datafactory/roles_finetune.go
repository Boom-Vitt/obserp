package datafactory

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"hash/fnv"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// BotRole configures either an untuned baseline control model or a specialized local bot role
// that can curate domain datasets, maintain Graph-Vector memory, and run local fine-tuning.
// HoldsPatientData screens a stored role before chat: a role saved before the gate can still carry patient data (D3c).
func (r BotRole) HoldsPatientData() bool {
	return phiguard.Check(phiguard.Field{Name: "name", Text: r.Name}, phiguard.Field{Name: "description", Text: r.Description}, phiguard.Field{Name: "system_prompt", Text: r.SystemPrompt}) != nil
}

type BotRole struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Domain            string   `json:"domain"`
	Description       string   `json:"description"`
	SystemPrompt      string   `json:"system_prompt"`
	BaseModel         string   `json:"base_model"`
	ActiveModel       string   `json:"active_model"`
	IsBaseline        bool     `json:"is_baseline"`
	FilterKeywords    []string `json:"filter_keywords"`
	GraphBudgetTokens int      `json:"graph_budget_tokens"`
	Temperature       float64  `json:"temperature"`
	TrainExamples     int      `json:"train_examples"`
	ValidExamples     int      `json:"valid_examples"`
	FeedbackCount     int      `json:"feedback_count"`
	Status            string   `json:"status"` // "baseline" | "ready" | "finetuned"
	LastFineTunedAt   string   `json:"last_finetuned_at,omitempty"`
	UpdatedAt         string   `json:"updated_at"`
}

// CreateRoleInput creates or updates a specialized BotRole.
type CreateRoleInput struct {
	ID                string   `json:"id"`
	Name              string   `json:"name"`
	Domain            string   `json:"domain"`
	Description       string   `json:"description"`
	SystemPrompt      string   `json:"system_prompt"`
	BaseModel         string   `json:"base_model"`
	FilterKeywords    []string `json:"filter_keywords"`
	GraphBudgetTokens int      `json:"graph_budget_tokens"`
	Temperature       float64  `json:"temperature"`
}

// RoleDatasetSummary describes the redacted train/valid JSONL files built for one BotRole.
type RoleDatasetSummary struct {
	RoleID        string `json:"role_id"`
	DatasetDir    string `json:"dataset_dir"`
	TrainFile     string `json:"train_file"`
	ValidFile     string `json:"valid_file"`
	TrainExamples int    `json:"train_examples"`
	ValidExamples int    `json:"valid_examples"`
	DomainMatches int    `json:"domain_matches"`
	FeedbackPairs int    `json:"feedback_pairs"`
	PatientData   int    `json:"patient_data"`
}

// FineTuneCapabilities reports which local training/specialization runners are available on this host.
type FineTuneCapabilities struct {
	DirectMLXOnly bool `json:"direct_mlx_only,omitempty"`
	MLXLoRA       bool `json:"mlx_lora"`
	LlamaFineTune bool `json:"llama_finetune"`
}

// FineTuneOptions configures a local fine-tuning / specialization run for a non-baseline BotRole.
type FineTuneOptions struct {
	RoleID    string `json:"role_id"`
	Method    string `json:"method"` // "mlx_lora" | "llama_finetune"
	BaseModel string `json:"base_model"`
	Iters     int    `json:"iters"`
	GGUFPath  string `json:"gguf_path"`
}

// FineTuneRun records the provenance, metrics, and output model of a local fine-tuning run.
type FineTuneRun struct {
	ID            string `json:"id"`
	RoleID        string `json:"role_id"`
	Method        string `json:"method"`
	BaseModel     string `json:"base_model"`
	OutputModel   string `json:"output_model"`
	Status        string `json:"status"` // "running" | "completed" | "failed"
	TrainExamples int    `json:"train_examples"`
	ValidExamples int    `json:"valid_examples"`
	DatasetDir    string `json:"dataset_dir"`
	ArtifactPath  string `json:"artifact_path,omitempty"`
	LogText       string `json:"log_text,omitempty"`
	Error         string `json:"error,omitempty"`
	DurationMS    int64  `json:"duration_ms"`
	StartedAt     string `json:"started_at"`
	FinishedAt    string `json:"finished_at,omitempty"`
}

// ChatMessage is one message turn in chat JSONL training data.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type rolePairCandidate struct {
	prompt     string
	response   string
	score      int
	isFeedback bool
}

const DerivedModelPrefix = "obserp-df-"

// CanonicalModelName lowercases a model reference and adds the implicit :latest tag so
// short and tagged references compare equal.
func CanonicalModelName(model string) string {
	s := strings.ToLower(strings.TrimSpace(model))
	if s == "" {
		return ""
	}
	digest := ""
	if at := strings.IndexByte(s, '@'); at >= 0 {
		digest = s[at:]
		s = s[:at]
	}
	if s != "" && digest == "" {
		colon := strings.LastIndexByte(s, ':')
		slash := strings.LastIndexByte(s, '/')
		if colon <= slash {
			s += ":latest"
		}
	}
	return s + digest
}

// IsDerivedModelName reports whether model refers to a Data-Factory-derived model tag,
// with or without an explicit tag.
func IsDerivedModelName(model string) bool {
	canon := CanonicalModelName(model)
	if canon == "" {
		return false
	}
	if at := strings.IndexByte(canon, '@'); at >= 0 {
		canon = canon[:at]
	}
	colon := strings.LastIndexByte(canon, ':')
	slash := strings.LastIndexByte(canon, '/')
	repo := canon
	if colon > slash {
		repo = canon[:colon]
	}
	if strings.HasPrefix(repo, DerivedModelPrefix) || strings.HasPrefix(repo, "obserp-") {
		return true
	}
	if slash >= 0 && slash+1 < len(repo) {
		seg := repo[slash+1:]
		return strings.HasPrefix(seg, DerivedModelPrefix) || strings.HasPrefix(seg, "obserp-")
	}
	return false
}

// DerivedModelNamespace returns a stable 12-hex store identifier scoped to this canonical absolute store root.
func (s *Store) DerivedModelNamespace() string {
	root := ""
	if s != nil {
		root = strings.TrimSpace(s.Root)
	}
	if root != "" {
		if abs, err := filepath.Abs(root); err == nil {
			root = abs
		}
		if resolved, err := filepath.EvalSymlinks(root); err == nil && resolved != "" {
			root = resolved
		}
		root = filepath.Clean(root)
	}
	sum := sha256.Sum256([]byte(root))
	return hex.EncodeToString(sum[:6])
}

// DerivedModelTag returns the store-namespaced local model name for a specialized role.
func (s *Store) DerivedModelTag(roleID string) string {
	return fmt.Sprintf("%s%s-%s:latest", DerivedModelPrefix, s.DerivedModelNamespace(), CleanName(roleID))
}

// OwnsDerivedModel checks that modelName canonically matches this store's namespace and was recorded in this store.
// A derived checkpoint is the owner's AI data (no shared build activates one), so a shared viewer owns none.
func (s *Store) OwnsDerivedModel(ctx context.Context, modelName string) bool {
	canon := CanonicalModelName(modelName)
	if s == nil || !OwnerView(ctx) || !IsDerivedModelName(canon) || strings.Contains(canon, "@") {
		return false
	}
	wantPrefix := strings.ToLower(DerivedModelPrefix + s.DerivedModelNamespace() + "-")
	if !strings.HasPrefix(canon, wantPrefix) {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return false
	}
	rows, err := db.QueryContext(ctx, `
		SELECT active_model FROM gv_bot_roles WHERE active_model != ''
		UNION ALL
		SELECT output_model FROM gv_finetune_runs WHERE status = 'completed' AND output_model != ''`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var candidate string
		if rows.Scan(&candidate) == nil && CanonicalModelName(candidate) == canon {
			return true
		}
	}
	return false
}

// ResolveModelInInventory matches requested against verified local model names using canonical normalization.
func ResolveModelInInventory(requested string, inventory []string) (string, bool) {
	trimmed := strings.TrimSpace(requested)
	if trimmed == "" || strings.Contains(strings.ToLower(trimmed), "cloud") {
		return "", false
	}
	wantCanon := CanonicalModelName(trimmed)
	for _, item := range inventory {
		cleanItem := strings.TrimSpace(item)
		if cleanItem == "" || strings.Contains(strings.ToLower(cleanItem), "cloud") {
			continue
		}
		if CanonicalModelName(cleanItem) == wantCanon {
			return cleanItem, true
		}
	}
	return "", false
}

var defaultSeedRoles = []BotRole{
	{
		ID:                "base_nofinetune",
		Name:              "Base Open-Source (No Fine-Tune Control)",
		Domain:            "baseline",
		Description:       "Untuned open-source baseline control with zero Graph-Vector enrichment or LoRA/domain adaptation for honest A/B benchmarking.",
		SystemPrompt:      "You are a helpful open-source AI assistant running locally with no domain specialization or memory retrieval.",
		IsBaseline:        true,
		FilterKeywords:    []string{},
		GraphBudgetTokens: 0,
		Temperature:       0.3,
		Status:            "baseline",
	},
	{
		ID:                "erp_accountant",
		Name:              "Thai ERP, VAT & CFO Specialist",
		Domain:            "erp_accounting",
		Description:       "Specializes in Thai VAT 7%, WHT PND.3/53, satang-exact accounting ledgers, invoices, cashflow, and Cream Ledger ERP terminology.",
		SystemPrompt:      "You are obserp's specialized Thai ERP & Accounting AI. Use exact integer satang math when converting THB amounts, distinguish VAT 7% vs WHT PND.3/53 clearly, cite verified local Graph-Vector evidence, and answer concisely in the user's language (Thai or English).",
		FilterKeywords:    []string{"vat", "wht", "satang", "invoice", "ledger", "accounting", "pnd", "tax", "cashflow", "ภาษี", "ใบกำกับภาษี", "ลูกหนี้", "เจ้าหนี้", "บัญชี", "สตางค์", "กระแสเงินสด"},
		GraphBudgetTokens: 2048,
		Temperature:       0.2,
		Status:            "ready",
	},
	{
		ID:                "code_architect",
		Name:              "Repo & Systems Engineer Specialist",
		Domain:            "engineering",
		Description:       "Trained on local Go, TypeScript/React, PostgreSQL/SQLite, and code review briefs to handle coding tasks locally without paid API burn.",
		SystemPrompt:      "You are obserp's local Principal Systems Engineer. Ground every fix or design in verified codebase chunks from Graph-Vector retrieval, preserve integer money invariants, follow Ponytail (smallest complete change), and cite exact file/symbol names.",
		FilterKeywords:    []string{"func ", "go test", "typescript", "sql", "refactor", "api", "endpoint", "bug", "error", "obserp", "sqlite", "postgres", "vitest", "handler"},
		GraphBudgetTokens: 2560,
		Temperature:       0.2,
		Status:            "ready",
	},
	{
		ID:                "sales_crm",
		Name:              "Sales, Quotes & CRM Executive",
		Domain:            "sales_crm",
		Description:       "Automates Thai/English customer inquiries, quotations, deal pipeline follow-ups, and margin-safe commercial responses.",
		SystemPrompt:      "You are obserp's CRM & Sales Executive AI. Write warm, clear, commercially accurate responses in Thai or English, protect profit margins, cite product/quote context cleanly, and never hallucinate prices or discounts.",
		FilterKeywords:    []string{"crm", "quote", "deal", "customer", "pipeline", "sales", "ลูกค้า", "ใบเสนอราคา", "ยอดขาย", "กำไร", "margin"},
		GraphBudgetTokens: 1792,
		Temperature:       0.3,
		Status:            "ready",
	},
	{
		ID:                "ocr_specialist",
		Name:              "Thai Receipt & Document OCR Specialist",
		Domain:            "ocr_vision",
		Description:       "Focuses on Thai tax invoice, receipt, Tax ID, branch, and satang line-item extraction with zero leakage from held-out eval splits.",
		SystemPrompt:      "You are obserp's Document & Thai Receipt OCR Specialist. Extract exact vendor, Tax ID, date, document number, subtotal, VAT 7%, WHT, and total satang fields faithfully from raw OCR evidence without inventing numbers.",
		FilterKeywords:    []string{"ocr", "receipt", "tax invoice", "tax_id", "branch", "ใบเสร็จ", "ใบกำกับภาษี", "เลขประจำตัวผู้เสียภาษี", "typhoon"},
		GraphBudgetTokens: 1536,
		Temperature:       0.1,
		Status:            "ready",
	},
	{
		ID:                "router_compressor",
		Name:              "Prompt Router & Session Compressor",
		Domain:            "cost_routing",
		Description:       "Classifies easy vs frontier prompts and distills long coding/ERP threads locally before calling paid frontier models.",
		SystemPrompt:      "You are a fast local Prompt Router & Context Compressor. Classify whether a task fits local execution or requires frontier escalation, and compress long context into concise, structured technical bullets preserving all identifiers and decisions.",
		FilterKeywords:    []string{"summary", "summarize", "steer", "handoff", "route", "compact", "context", "สรุป", "handoff"},
		GraphBudgetTokens: 1024,
		Temperature:       0.15,
		Status:            "ready",
	},
}

func (s *Store) RoleDir(roleID string) string {
	return filepath.Join(s.Root, "roles", CleanName(roleID))
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// EnsureDefaultBotRoles idempotently seeds base_nofinetune and the 5 specialized obserp roles.
func (s *Store) EnsureDefaultBotRoles(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := phiguard.Prepare(ctx, tx, `
		INSERT INTO gv_bot_roles(
			id, name, domain, description, system_prompt, base_model, active_model,
			is_baseline, filter_keywords_json, graph_budget_tokens, temperature,
			train_examples, valid_examples, feedback_count, status, last_finetuned_at, updated_at,
			shared_status, shared_updated_at
		) VALUES (?, ?, ?, ?, ?, '', '', ?, ?, ?, ?, 0, 0, 0, ?, '', ?, ?, ?)
		ON CONFLICT(id) DO NOTHING`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, r := range defaultSeedRoles {
		kwRaw, _ := json.Marshal(r.FilterKeywords)
		if _, err := stmt.Exec(ctx,
			r.ID, r.Name, r.Domain, r.Description, r.SystemPrompt,
			boolToInt(r.IsBaseline), string(kwRaw), r.GraphBudgetTokens, r.Temperature,
			r.Status, now, r.Status, now,
		); err != nil {
			return err
		}
	}
	if bundle.DirectMLXOnly() {
		for _, id := range []string{"erp_accountant", "code_architect"} {
			var base, active, sharedBase string
			if err := tx.QueryRowContext(ctx, "SELECT base_model,active_model,shared_base_model FROM gv_bot_roles WHERE id=?", id).Scan(&base, &active, &sharedBase); err != nil {
				return err
			}
			nextBase, nextActive, nextSharedBase := base, active, sharedBase
			if base == "" || retiredSmallQwen(base) {
				nextBase = DefaultMLXChat
			}
			if sharedBase == "" || retiredSmallQwen(sharedBase) {
				nextSharedBase = DefaultMLXChat
			}
			if retiredSmallQwen(active) || CanonicalModelName(active) == CanonicalModelName(s.DerivedModelTag(id)) {
				nextActive = ""
			}
			if nextBase != base || nextActive != active || nextSharedBase != sharedBase {
				_, err := phiguard.Exec(ctx, tx, `UPDATE gv_bot_roles SET base_model=?,active_model=?,shared_base_model=?,status=CASE WHEN active_model<>? AND ?='' THEN 'ready' ELSE status END,shared_status=CASE WHEN active_model<>? AND ?='' THEN 'ready' ELSE shared_status END,updated_at=?,shared_updated_at=? WHERE id=?`, nextBase, nextActive, nextSharedBase, nextActive, nextActive, nextActive, nextActive, now, now, id)
				if err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

func retiredSmallQwen(name string) bool {
	switch CanonicalModelName(name) {
	case "qwen3.5:4b", "qwen3.5:4b-q4_k_m":
		return true
	}
	return false
}

func scanBotRoleRow(scanner interface{ Scan(...any) error }) (BotRole, error) {
	var r BotRole
	var isBase int
	var kwRaw string
	err := scanner.Scan(
		&r.ID, &r.Name, &r.Domain, &r.Description, &r.SystemPrompt,
		&r.BaseModel, &r.ActiveModel, &isBase, &kwRaw,
		&r.GraphBudgetTokens, &r.Temperature, &r.TrainExamples,
		&r.ValidExamples, &r.FeedbackCount, &r.Status,
		&r.LastFineTunedAt, &r.UpdatedAt,
	)
	if err != nil {
		return BotRole{}, err
	}
	r.IsBaseline = isBase != 0
	_ = json.Unmarshal([]byte(kwRaw), &r.FilterKeywords)
	if r.FilterKeywords == nil {
		r.FilterKeywords = []string{}
	}
	return r, nil
}

// ListBotRoles returns all configured bot roles ordered with baseline first, then newest/specialized.
func (s *Store) ListBotRoles(ctx context.Context) ([]BotRole, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := s.EnsureDefaultBotRoles(ctx); err != nil {
		return nil, err
	}
	db, err := s.openGraphDB()
	if err != nil {
		return nil, err
	}
	rows, err := phiguard.Query(ctx, db, `
		SELECT id, name, domain, description, system_prompt, `+roleViewCols(ctx)+`
		FROM gv_bot_roles
		ORDER BY is_baseline DESC, feedback_count DESC, train_examples DESC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	roles := make([]BotRole, 0, 8)
	for rows.Next() {
		r, err := scanBotRoleRow(rows)
		if err != nil {
			return nil, err
		}
		roles = append(roles, r)
	}
	return roles, rows.Err()
}

// GetBotRole fetches one bot role by ID after ensuring default seed roles exist.
func (s *Store) GetBotRole(ctx context.Context, id string) (BotRole, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanID := CleanName(strings.TrimSpace(id))
	if cleanID == "" || cleanID == "unknown" {
		return BotRole{}, false, nil
	}
	if err := s.EnsureDefaultBotRoles(ctx); err != nil {
		return BotRole{}, false, err
	}
	db, err := s.openGraphDB()
	if err != nil {
		return BotRole{}, false, err
	}
	row := phiguard.QueryRow(ctx, db, `
		SELECT id, name, domain, description, system_prompt, `+roleViewCols(ctx)+`
		FROM gv_bot_roles WHERE id = ?`, cleanID)
	r, err := scanBotRoleRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return BotRole{}, false, nil
	}
	if err != nil {
		return BotRole{}, false, err
	}
	return r, true, nil
}

// UpsertBotRole creates or updates a specialized custom role (never overwrites baseline invariant).
func (s *Store) UpsertBotRole(ctx context.Context, in CreateRoleInput) (BotRole, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := s.EnsureDefaultBotRoles(ctx); err != nil {
		return BotRole{}, err
	}
	name := strings.TrimSpace(in.Name)
	sysPrompt := strings.TrimSpace(in.SystemPrompt)
	if name == "" || sysPrompt == "" {
		return BotRole{}, errors.New("role name and system_prompt are required")
	}
	rawID := strings.TrimSpace(in.ID)
	adding := rawID == ""
	if adding {
		rawID = strings.ToLower(name)
	}
	id := CleanName(strings.ToLower(strings.ReplaceAll(rawID, " ", "_")))
	if adding && (id == "" || id == "unknown") {
		// A Thai-only name cleans to nothing; give it a stable id from the name.
		sum := sha256.Sum256([]byte(name))
		id = "role_" + hex.EncodeToString(sum[:4])
	}
	if id == "" || id == "unknown" {
		return BotRole{}, errors.New("valid role id required")
	}
	if _, exists, err := s.GetBotRole(ctx, id); err != nil {
		return BotRole{}, err
	} else if adding && exists {
		return BotRole{}, fmt.Errorf("role %q already exists; edit it by id", id)
	}
	if id == "base_nofinetune" {
		return BotRole{}, errors.New("cannot modify immutable base_nofinetune control role")
	}
	if IsDerivedModelName(in.BaseModel) {
		return BotRole{}, errors.New("base_model must be a non-derived base model")
	}

	domain := strings.TrimSpace(in.Domain)
	if domain == "" {
		domain = "custom"
	}
	budget := in.GraphBudgetTokens
	if budget <= 0 {
		budget = 2048
	}
	if budget > 8192 {
		budget = 8192
	}
	temp := in.Temperature
	if temp <= 0 {
		temp = 0.25
	}
	if temp > 1.2 {
		temp = 1.2
	}
	cleanKW := make([]string, 0, len(in.FilterKeywords))
	for _, kw := range in.FilterKeywords {
		trimmed := strings.TrimSpace(kw)
		if trimmed != "" {
			cleanKW = append(cleanKW, trimmed)
		}
	}
	// Every stored string passes the gate: the system prompt is copied into every training row and benchmark call,
	// and the id, domain, base model and keywords are stored beside it (D3e). The id is checked as typed and as
	// stored, since cleaning turns punctuation into "-" (HN@651187 became hn-651187). Keywords are stored as
	// typed, since matching lowers case anyway and lower case hid an AN and a Latin name from the gate (D3f).
	fields := []phiguard.Field{{Name: "name", Text: name}, {Name: "description", Text: in.Description}, {Name: "system_prompt", Text: sysPrompt},
		{Name: "id", Text: rawID}, {Name: "id", Text: id}, {Name: "domain", Text: domain}, {Name: "base_model", Text: in.BaseModel}}
	for _, kw := range cleanKW {
		fields = append(fields, phiguard.Field{Name: "filter_keyword", Text: kw})
	}
	// The keywords are stored as one list, so they are also read together: "HN" and "651187" (D3h).
	fields = append(fields, phiguard.Field{Name: "filter_keywords", Text: strings.Join(cleanKW, " ")})
	if err := phiguard.Check(fields...); err != nil {
		return BotRole{}, err
	}
	kwRaw, _ := json.Marshal(cleanKW)
	now := time.Now().UTC().Format(time.RFC3339)

	db, err := s.openGraphDB()
	if err != nil {
		return BotRole{}, err
	}
	// An add never replaces: two adds of one name both pass the exists check above (D3c).
	conflict := `ON CONFLICT(id) DO NOTHING`
	if !adding {
		conflict = `ON CONFLICT(id) DO UPDATE SET
			name=excluded.name,
			domain=excluded.domain,
			description=excluded.description,
			system_prompt=excluded.system_prompt,
			base_model=CASE WHEN excluded.base_model != '' THEN excluded.base_model ELSE gv_bot_roles.base_model END,
			shared_base_model=CASE WHEN excluded.base_model != '' THEN excluded.base_model ELSE gv_bot_roles.shared_base_model END,
			filter_keywords_json=excluded.filter_keywords_json,
			graph_budget_tokens=excluded.graph_budget_tokens,
			temperature=excluded.temperature,
			updated_at=excluded.updated_at,
			shared_updated_at=excluded.updated_at`
	}
	res, err := phiguard.Exec(ctx, db, `
		INSERT INTO gv_bot_roles(
			id, name, domain, description, system_prompt, base_model, active_model,
			is_baseline, filter_keywords_json, graph_budget_tokens, temperature,
			train_examples, valid_examples, feedback_count, status, last_finetuned_at, updated_at,
			shared_base_model, shared_status, shared_updated_at
		) VALUES (?, ?, ?, ?, ?, ?, '', 0, ?, ?, ?, 0, 0, 0, 'ready', '', ?, ?, 'ready', ?)
		`+conflict,
		id, name, domain, strings.TrimSpace(in.Description), sysPrompt,
		strings.TrimSpace(in.BaseModel), string(kwRaw), budget, temp, now,
		strings.TrimSpace(in.BaseModel), now,
	)
	if err != nil {
		return BotRole{}, err
	}
	if n, err := res.RowsAffected(); adding && (err != nil || n == 0) {
		return BotRole{}, fmt.Errorf("role %q already exists; edit it by id", id)
	}
	role, _, err := s.GetBotRole(ctx, id)
	return role, err
}

// DeleteBotRole removes a custom or specialized role and its generated role artifact directory.
func (s *Store) DeleteBotRole(ctx context.Context, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanID := CleanName(strings.TrimSpace(id))
	if cleanID == "base_nofinetune" {
		return errors.New("cannot delete base_nofinetune control role")
	}
	db, err := s.openGraphDB()
	if err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM gv_finetune_runs WHERE role_id = ?`, cleanID); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM gv_benchmark_runs WHERE role_id = ?`, cleanID); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM gv_bot_roles WHERE id = ? AND is_baseline = 0`, cleanID); err != nil {
		return err
	}
	_ = os.RemoveAll(s.RoleDir(cleanID))
	return nil
}

func scoreCandidateForRole(prompt, response, source string, role BotRole) (int, bool) {
	isFeedback := source == "role-feedback-"+role.ID
	lower := strings.ToLower(prompt + " " + response)
	score := 0
	if isFeedback {
		score += 100
	}
	if strings.HasPrefix(source, "role-feedback-") && !isFeedback {
		score -= 20
	}
	for _, kw := range role.FilterKeywords {
		if kw != "" && strings.Contains(lower, strings.ToLower(kw)) {
			score += 15
		}
	}
	if role.Domain == "erp_accounting" && thaiRunePattern.MatchString(prompt) {
		score += 5
	}
	return score, isFeedback
}

func isExcludedPath(raw string, excluded []string) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(excluded) == 0 {
		return false
	}
	if IsExcluded(trimmed, excluded) {
		return true
	}
	for _, form := range canonicalFolderForms(trimmed) {
		if IsExcluded(form, excluded) {
			return true
		}
	}
	return false
}

func textMentionsExcludedPath(text string, excluded []string) bool {
	if strings.TrimSpace(text) == "" || len(excluded) == 0 {
		return false
	}
	lower := strings.ToLower(text)
	for _, ex := range excluded {
		clean := strings.TrimSpace(ex)
		if clean == "" {
			continue
		}
		if strings.Contains(lower, strings.ToLower(filepath.Clean(clean))) {
			return true
		}
		for _, form := range canonicalFolderForms(clean) {
			if form != "" && strings.Contains(lower, strings.ToLower(form)) {
				return true
			}
		}
	}
	return false
}

func (s *Store) ensurePrivateDir(relParts ...string) (string, error) {
	if s == nil || strings.TrimSpace(s.Root) == "" {
		return "", errors.New("store root is required")
	}
	cur := filepath.Clean(s.Root)
	rootInfo, err := os.Lstat(cur)
	if os.IsNotExist(err) {
		if mkErr := phiguard.MkdirAll(cur, "", 0o700); mkErr != nil {
			return "", mkErr
		}
		rootInfo, err = os.Lstat(cur)
	}
	if err != nil {
		return "", err
	}
	if rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return "", errors.New("store root must be a non-symlink directory")
	}
	if runtime.GOOS != "windows" && rootInfo.Mode().Perm()&0o077 != 0 {
		dir, err := filepath.EvalSymlinks(cur)
		if err != nil {
			return "", err
		}
		dir, err = filepath.Abs(dir)
		if err != nil {
			return "", err
		}
		checkInfo := rootInfo
		for checkInfo.Mode().Perm()&0o077 != 0 {
			parent := filepath.Dir(dir)
			if parent == dir {
				return "", errors.New("store directory requires a private directory (0700)")
			}
			dir = parent
			checkInfo, err = os.Stat(dir)
			if err != nil {
				return "", err
			}
		}
	}
	root, rel := cur, ""
	for _, part := range relParts {
		cleanPart := strings.TrimSpace(part)
		if cleanPart == "" || cleanPart == "." || cleanPart == ".." || strings.ContainsRune(cleanPart, filepath.Separator) {
			return "", fmt.Errorf("invalid private subdirectory %q", part)
		}
		cur, rel = filepath.Join(cur, cleanPart), filepath.Join(rel, cleanPart)
		info, err := os.Lstat(cur)
		if os.IsNotExist(err) {
			if mkErr := phiguard.MkdirAll(root, rel, 0o700); mkErr != nil {
				return "", mkErr
			}
			info, err = os.Lstat(cur)
		}
		if err != nil {
			return "", err
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", fmt.Errorf("refusing symlink or non-directory path %s", cur)
		}
		if runtime.GOOS != "windows" {
			if err := os.Chmod(cur, 0o700); err != nil {
				return "", fmt.Errorf("chmod 0700 %s: %w", cur, err)
			}
		}
	}
	return cur, nil
}

func ensureNotSymlinkFile(path string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("refusing symlink or non-regular file %s", path)
	}
	return nil
}

// BuildRoleDataset curates redacted, deduplicated training/validation chat JSONL splits for one role
// strictly honoring exclude.txt and leaving held-out OCR test splits out.
func (s *Store) BuildRoleDataset(ctx context.Context, roleID string) (RoleDatasetSummary, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	role, found, err := s.GetBotRole(ctx, roleID)
	if err != nil {
		return RoleDatasetSummary{}, err
	}
	if !found {
		return RoleDatasetSummary{}, fmt.Errorf("role %q not found", roleID)
	}
	// A role saved before the gate may carry patient data in the system prompt that every row repeats.
	if err := phiguard.Check(phiguard.Field{Name: "system_prompt", Text: role.SystemPrompt}); err != nil {
		return RoleDatasetSummary{}, err
	}

	excluded, err := s.readExclusions()
	if err != nil {
		return RoleDatasetSummary{}, fmt.Errorf("read exclusions: %w", err)
	}
	seenDigest := make(map[[16]byte]bool, 512)
	var domainCands []rolePairCandidate
	var fallbackCands []rolePairCandidate
	feedbackPairs := 0
	heldRaw := 0 // rows the gate holds before Redact; counted with patient_data below

	// 1. Stream local agent sessions & role-feedback logs. Both are the owner's, so a shared viewer's dataset skips them.
	var sessionFiles []fileWithMTime
	if OwnerView(ctx) {
		sessionFiles = s.sessionFilesByMTimeDesc()
	}
	for _, item := range sessionFiles {
		if ctx.Err() != nil {
			break
		}
		src := filepath.Base(filepath.Dir(item.path))
		recs, rErr := readRecords(item.path, 0)
		if rErr != nil || len(recs) == 0 {
			continue
		}
		skippedExcluded := false
		for _, r := range recs {
			if r.CWD != nil && isExcludedPath(*r.CWD, excluded) {
				skippedExcluded = true
				break
			}
		}
		if skippedExcluded {
			continue
		}

		for _, pair := range Pairs(recs) {
			// Check reads the pair before Redact: a masked ID no longer holds, so masking would keep it.
			if phiguard.Check(phiguard.Field{Name: "prompt", Text: pair[0]}, phiguard.Field{Name: "response", Text: pair[1]}) != nil {
				heldRaw++
				continue
			}
			p := Redact(strings.TrimSpace(pair[0]))
			ans := Redact(strings.TrimSpace(pair[1]))
			if len([]rune(p)) < 12 || len([]rune(ans)) < 12 {
				continue
			}
			if IsOrchestrationNoise(p) || IsOrchestrationNoise(ans) {
				continue
			}
			// Clip excessively long single turns so short-context training pairs stay balanced.
			if len([]rune(p)) > 1600 {
				p = string([]rune(p)[:1600]) + "..."
			}
			if len([]rune(ans)) > 2200 {
				ans = string([]rune(ans)[:2200]) + "..."
			}
			dig := promptDigest(p)
			if seenDigest[dig] {
				continue
			}
			seenDigest[dig] = true

			sc, isFB := scoreCandidateForRole(p, ans, src, role)
			if isFB {
				feedbackPairs++
			}
			cand := rolePairCandidate{prompt: p, response: ans, score: sc, isFeedback: isFB}
			if sc > 0 {
				domainCands = append(domainCands, cand)
			} else if len(fallbackCands) < 400 {
				fallbackCands = append(fallbackCands, cand)
			}
		}
		if len(domainCands) >= 600 {
			break
		}
	}

	// 2. Include non-test OCR training pairs for ocr_specialist / erp_accountant with provenance enforcement.
	if role.ID == "ocr_specialist" || role.Domain == "ocr_vision" || role.ID == "erp_accountant" {
		ocrFiles := s.ocrManifests(excluded)
		for _, op := range ocrFiles {
			_ = readJSONLLines(op, func(row map[string]any) bool {
				if row["split"] == "test" {
					return true
				}
				txt, _ := row["text"].(string)
				img, _ := row["image"].(string)
				_, verified, excludedHit := ocrRowProvenance(row, excluded)
				if strings.TrimSpace(img) == "" {
					return true
				}
				if len(excluded) > 0 && (!verified || excludedHit) {
					return true
				}
				if holdsPatientData(txt) {
					heldRaw++
					return true
				}
				txt = Redact(strings.TrimSpace(txt))
				if txt == "" {
					return true
				}
				p := fmt.Sprintf("Extract Thai document/receipt text cleanly for image `%s`", filepath.Base(img))
				dig := promptDigest(p + ":" + txt)
				if seenDigest[dig] {
					return true
				}
				seenDigest[dig] = true
				domainCands = append(domainCands, rolePairCandidate{
					prompt:   p,
					response: txt,
					score:    25,
				})
				return len(domainCands) < 650
			})
		}
	}

	// 3. Also pull distilled task_memory checkpoints from graph_vector.db using the shared transitive exclusion closure.
	// Task memory is owner-only, so only the owner's dataset reads it (openGraphDB returns the cached handle).
	if db, dErr := s.openGraphDB(); dErr == nil && OwnerView(ctx) {
		var closure graphExclusionClosure
		if len(excluded) > 0 {
			var pErr error
			closure, pErr = s.computeExcludedGraphNodes(ctx, db, excluded)
			if pErr != nil {
				return RoleDatasetSummary{}, pErr
			}
		}
		type memRow struct {
			id      string
			label   string
			path    string
			content string
		}
		var memRows []memRow
		if rows, qErr := db.QueryContext(ctx, `SELECT id, label, path, content FROM gv_nodes WHERE kind = 'task_memory' ORDER BY updated_at DESC LIMIT 60`); qErr == nil {
			for rows.Next() {
				var mr memRow
				if rows.Scan(&mr.id, &mr.label, &mr.path, &mr.content) == nil && strings.TrimSpace(mr.content) != "" {
					memRows = append(memRows, mr)
				}
			}
			_ = rows.Close()
		}
		for _, mr := range memRows {
			if len(excluded) > 0 && closure.excludedNodes[mr.id] {
				continue
			}

			if holdsPatientData(mr.label) || holdsPatientData(mr.content) {
				heldRaw++
				continue
			}
			lbl := Redact(strings.TrimSpace(mr.label))
			cnt := Redact(strings.TrimSpace(mr.content))
			if IsOrchestrationNoise(lbl) || IsOrchestrationNoise(cnt) {
				continue
			}
			dig := promptDigest(lbl)
			if !seenDigest[dig] {
				seenDigest[dig] = true
				sc, _ := scoreCandidateForRole(lbl, cnt, "task_memory", role)
				c := rolePairCandidate{prompt: "Summarize verified workspace task findings for: " + lbl, response: cnt, score: sc + 10}
				if sc > 0 {
					domainCands = append(domainCands, c)
				} else if len(fallbackCands) < 400 {
					fallbackCands = append(fallbackCands, c)
				}
			}
		}
	}

	// Pairs the patient-data gate flags never reach a split, so no fine-tune sees them.
	flagged := func(c rolePairCandidate) bool {
		return phiguard.Check(phiguard.Field{Name: "prompt", Text: c.prompt}, phiguard.Field{Name: "response", Text: c.response}) != nil
	}
	before := len(domainCands) + len(fallbackCands)
	domainCands = slices.DeleteFunc(domainCands, flagged)
	fallbackCands = slices.DeleteFunc(fallbackCands, flagged)
	patientData := before - len(domainCands) - len(fallbackCands) + heldRaw

	sort.SliceStable(domainCands, func(i, j int) bool {
		return domainCands[i].score > domainCands[j].score
	})

	selected := make([]rolePairCandidate, 0, min(500, len(domainCands)+len(fallbackCands)))
	selected = append(selected, domainCands...)
	if len(selected) < 20 && len(fallbackCands) > 0 {
		need := min(len(fallbackCands), 40-len(selected))
		if need > 0 {
			selected = append(selected, fallbackCands[:need]...)
		}
	}
	if len(selected) > 500 {
		selected = selected[:500]
	}

	// Deterministic hash split into train (85%) and held-out valid (15%), guaranteeing valid set when >= 6 rows.
	var trainRows, validRows []rolePairCandidate
	for _, c := range selected {
		h := fnv.New32a()
		_, _ = h.Write([]byte(c.prompt))
		if h.Sum32()%100 < 15 {
			validRows = append(validRows, c)
		} else {
			trainRows = append(trainRows, c)
		}
	}
	if len(selected) >= 6 && len(validRows) == 0 {
		move := min(3, len(trainRows)/3)
		validRows = append(validRows, trainRows[len(trainRows)-move:]...)
		trainRows = trainRows[:len(trainRows)-move]
	}

	// A scan cut short by cancellation must not replace the dataset with its partial rows.
	if err := ctx.Err(); err != nil {
		return RoleDatasetSummary{}, err
	}
	// Each scope writes and reads its own files, so an owner build never replaces a shared one.
	dirParts, countCols := []string{"roles", CleanName(role.ID)}, "train_examples=?, valid_examples=?, updated_at=?"
	if !OwnerView(ctx) {
		dirParts, countCols = append(dirParts, "shared"), "shared_train_examples=?, shared_valid_examples=?, shared_updated_at=?"
	}
	roleDir, err := s.ensurePrivateDir(dirParts...)
	if err != nil {
		return RoleDatasetSummary{}, err
	}

	writeChatJSONL := func(outPath string, rows []rolePairCandidate) error {
		if err := ensureNotSymlinkFile(outPath); err != nil {
			return err
		}
		var buf strings.Builder
		for _, c := range rows {
			lineBytes, mErr := json.Marshal(map[string]any{
				"messages": []ChatMessage{
					{Role: "system", Content: role.SystemPrompt},
					{Role: "user", Content: c.prompt},
					{Role: "assistant", Content: c.response},
				},
			})
			if mErr != nil {
				continue
			}
			buf.Write(lineBytes)
			buf.WriteByte('\n')
		}
		return writeScreened(filepath.Dir(outPath), filepath.Base(outPath), []byte(buf.String()))
	}

	trainPath := filepath.Join(roleDir, "train.jsonl")
	validPath := filepath.Join(roleDir, "valid.jsonl")
	if err := writeChatJSONL(trainPath, trainRows); err != nil {
		return RoleDatasetSummary{}, err
	}
	if err := writeChatJSONL(validPath, validRows); err != nil {
		return RoleDatasetSummary{}, err
	}

	db, err := s.openGraphDB()
	if err == nil {
		now := time.Now().UTC().Format(time.RFC3339)
		_, _ = phiguard.Exec(ctx, db, `
			UPDATE gv_bot_roles SET `+countCols+` WHERE id=?`,
			len(trainRows), len(validRows), now, role.ID,
		)
	}

	return RoleDatasetSummary{
		RoleID:        role.ID,
		DatasetDir:    roleDir,
		TrainFile:     trainPath,
		ValidFile:     validPath,
		TrainExamples: len(trainRows),
		ValidExamples: len(validRows),
		DomainMatches: len(domainCands),
		FeedbackPairs: feedbackPairs,
		PatientData:   patientData,
	}, nil
}

// RecordRoleFeedback logs an approved turn for a specialized role and enriches Graph-Vector memory.
func (s *Store) RecordRoleFeedback(ctx context.Context, roleID, prompt, response, model string) (BotRole, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	role, found, err := s.GetBotRole(ctx, roleID)
	if err != nil {
		return BotRole{}, err
	}
	if !found {
		return BotRole{}, fmt.Errorf("role %q not found", roleID)
	}
	if role.IsBaseline {
		return BotRole{}, errors.New("baseline_role_cannot_accept_training_feedback")
	}
	// Check the originals: masking first hides an HN from the gate and saves the turn as an approved example.
	if err := phiguard.Check(phiguard.Field{Name: "prompt", Text: prompt}, phiguard.Field{Name: "response", Text: response}); err != nil {
		return BotRole{}, err
	}
	cleanP := Redact(strings.TrimSpace(prompt))
	cleanR := Redact(strings.TrimSpace(response))
	if cleanP == "" || cleanR == "" {
		return BotRole{}, errors.New("prompt and response are required")
	}

	if _, err := s.Log("role-feedback-"+role.ID, cleanP, cleanR, strings.TrimSpace(model)); err != nil {
		return BotRole{}, err
	}

	memID := newUniqueID("task_memory:role_feedback:" + role.ID)
	_ = s.UpsertMemoryNode(ctx, memID, fmt.Sprintf("Feedback [%s]", role.Name), cleanP+"\n\nApproved Answer:\n"+cleanR, role.Domain+" approved exemplar", nil, nil)

	db, err := s.openGraphDB()
	if err == nil {
		now := time.Now().UTC().Format(time.RFC3339)
		_, _ = phiguard.Exec(ctx, db, `UPDATE gv_bot_roles SET feedback_count = feedback_count + 1, updated_at = ? WHERE id = ?`, now, role.ID)
	}
	_, _ = s.BuildRoleDataset(ctx, role.ID)
	updated, _, err := s.GetBotRole(ctx, role.ID)
	return updated, err
}

const mlxRuntimeStaticInspectScript = `import ast, importlib.metadata, importlib.util, json, os, re, sys
if 'site' in sys.modules:
    raise SystemExit('site module must not initialize under -S')
stdlib_paths = [p for p in sys.path if p]
site_pkg = os.path.realpath(sys.argv[1])
sys.path.append(site_pkg)
spec = importlib.util.find_spec('mlx_lm')
if spec is None or not spec.origin:
    raise SystemExit('mlx_lm not found in prevalidated site-packages')
prefix = os.path.realpath(sys.prefix)
origin = os.path.realpath(spec.origin)
if os.path.commonpath([site_pkg, origin]) != site_pkg:
    raise SystemExit('mlx_lm origin escapes prevalidated site-packages')
pkg_dir = os.path.dirname(origin)
version = ''
try:
    for dist in importlib.metadata.distributions(path=[site_pkg]):
        name = str(dist.metadata.get('Name', '')).lower().replace('_', '-')
        if name == 'mlx-lm':
            loc = os.path.realpath(str(dist.locate_file('')))
            if os.path.commonpath([site_pkg, loc]) == site_pkg:
                version = str(dist.version)
                break
except Exception:
    pass
if not version:
    for rel in ('_version.py', '__init__.py'):
        cand = os.path.join(pkg_dir, rel)
        if os.path.islink(cand) or not os.path.isfile(cand):
            continue
        with open(cand, encoding='utf-8') as f:
            tree = ast.parse(f.read(), filename=cand)
        for node in ast.walk(tree):
            if isinstance(node, ast.Assign):
                for t in node.targets:
                    if isinstance(t, ast.Name) and t.id == '__version__' and isinstance(node.value, ast.Constant) and isinstance(node.value.value, str):
                        version = node.value.value
                        break
            if version:
                break
        if version:
            break
m = re.match(r'^(\d+)\.(\d+)\.(\d+)', version)
if not m or tuple(int(g) for g in m.groups()) < (0, 32, 2):
    raise SystemExit('untrusted or missing mlx-lm>=0.32.2 version')
def check_file(name, require_cfg_false):
    fp = os.path.join(pkg_dir, name)
    if os.path.islink(fp) or not os.path.isfile(fp):
        raise SystemExit(f'missing or symlinked {name}')
    with open(fp, encoding='utf-8') as f:
        src = f.read()
    tree = ast.parse(src, filename=fp)
    found_cfg_false = False
    for node in ast.walk(tree):
        if require_cfg_false and isinstance(node, ast.Assign):
            for t in node.targets:
                if isinstance(t, ast.Name) and t.id == 'CONFIG_DEFAULTS' and isinstance(node.value, ast.Dict):
                    for k, v in zip(node.value.keys, node.value.values):
                        if isinstance(k, ast.Constant) and k.value == 'trust_remote_code':
                            if isinstance(v, ast.Constant) and v.value is False:
                                found_cfg_false = True
                            else:
                                raise SystemExit(f'{name} CONFIG_DEFAULTS trust_remote_code not False')
        if isinstance(node, ast.Call):
            for kw in node.keywords:
                if kw.arg == 'trust_remote_code' and isinstance(kw.value, ast.Constant) and kw.value.value is True:
                    raise SystemExit(f'{name} enables trust_remote_code kwarg')
            if isinstance(node.func, ast.Attribute) and node.func.attr == 'add_argument':
                if any(isinstance(a, ast.Constant) and a.value == '--trust-remote-code' for a in node.args):
                    for kw in node.keywords:
                        if kw.arg == 'default' and isinstance(kw.value, ast.Constant) and kw.value.value is True:
                            raise SystemExit(f'{name} parser defaults --trust-remote-code to True')
    if require_cfg_false and not found_cfg_false:
        raise SystemExit(f'{name} missing literal CONFIG_DEFAULTS trust_remote_code=False')
    if re.search(r'''["']?trust_remote_code["']?\s*[:=]\s*True\b''', src):
        raise SystemExit(f'{name} contains literal trust_remote_code=True')
check_file('lora.py', True)
check_file('generate.py', False)
print(json.dumps({
    'executable': os.path.abspath(sys.executable),
    'real_executable': os.path.realpath(sys.executable),
    'prefix': prefix,
    'site_packages': site_pkg,
    'origin': origin,
    'pkg_dir': pkg_dir,
    'version': version,
    'stdlib_paths': stdlib_paths,
}))
`

const mlxNoSiteBootstrap = `import runpy, sys
if 'site' in sys.modules:
    raise SystemExit('site module must not initialize under -S')
sys.path.append(sys.argv[1])
sys.argv = ['mlx_lm'] + sys.argv[2:]
runpy.run_module('mlx_lm', run_name='__main__', alter_sys=True)
`

type verifiedMLXRuntime struct {
	PythonPath     string   `json:"-"`
	Executable     string   `json:"executable"`
	RealExecutable string   `json:"real_executable"`
	Prefix         string   `json:"prefix"`
	SitePackages   string   `json:"site_packages"`
	Origin         string   `json:"origin"`
	PkgDir         string   `json:"pkg_dir"`
	Version        string   `json:"version"`
	StdlibPaths    []string `json:"stdlib_paths"`
}

func validateCleanPolicyPathInput(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("policy path must not be empty")
	}
	if strings.ContainsAny(raw, "\r\n\x00") {
		return "", errors.New("policy path must not contain CR, LF, or NUL bytes")
	}
	if raw != strings.TrimSpace(raw) {
		return "", errors.New("policy path must not have leading or trailing whitespace")
	}
	if strings.HasPrefix(raw, "#") {
		return "", errors.New("policy path must not start with #")
	}
	if strings.Contains(raw, "..") || !filepath.IsAbs(raw) {
		return "", errors.New("policy path must be a clean absolute path without '..'")
	}
	return filepath.Clean(raw), nil
}

func sanitizedMLXEnv(homeDir string) []string {
	if strings.TrimSpace(homeDir) == "" {
		homeDir = "/var/empty"
	}
	return []string{
		"HOME=" + homeDir,
		"PATH=/usr/bin:/bin",
		"LANG=en_US.UTF-8",
		"LC_ALL=en_US.UTF-8",
		"HF_HUB_OFFLINE=1",
		"TRANSFORMERS_OFFLINE=1",
		"HF_DATASETS_OFFLINE=1",
	}
}

type trustedPathKind uint8

const (
	trustedPathAny trustedPathKind = iota
	trustedPathDir
	trustedPathExecFile
)

// resolveTrustedPathHops resolves rawPath component-by-component and symlink-hop-by-hop,
// enforcing non-writable (0o022 == 0) root/current-user ownership at every intermediate directory
// and hop target before any child process or file inspection uses it.
func resolveTrustedPathHops(rawPath string, kind trustedPathKind) (string, error) {
	cleanPath, err := validateCleanPolicyPathInput(rawPath)
	if err != nil {
		return "", err
	}
	if runtime.GOOS == "windows" {
		resolved, sErr := filepath.EvalSymlinks(cleanPath)
		if sErr != nil {
			return "", sErr
		}
		return verifyNoWritableAncestors(resolved, false)
	}

	checkSafeEntry := func(p string, info fs.FileInfo, needDir, needExec bool) error {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("path component %s must not be a symlink", p)
		}
		if info.Mode().Perm()&0o022 != 0 || !isOwnedByRootOrCurrentUser(info) {
			return fmt.Errorf("path component %s has unsafe ownership or group/world write bits (%o)", p, info.Mode().Perm())
		}
		switch {
		case needDir && !info.IsDir():
			return fmt.Errorf("path component %s is not a directory", p)
		case needExec && (!info.Mode().IsRegular() || !executableByUs(p)):
			return fmt.Errorf("resolved executable target %s has unsafe type or permissions (%o)", p, info.Mode().Perm())
		case !needDir && !needExec && !info.IsDir() && !info.Mode().IsRegular():
			return fmt.Errorf("path %s must be a regular file or directory", p)
		}
		return nil
	}

	rootInfo, rErr := os.Lstat("/")
	if rErr != nil {
		return "", fmt.Errorf("stat root directory: %w", rErr)
	}
	if err := checkSafeEntry("/", rootInfo, true, false); err != nil {
		return "", err
	}

	splitSegs := func(p string) []string {
		var out []string
		for _, seg := range strings.Split(p, string(os.PathSeparator)) {
			if seg == "" || seg == "." {
				continue
			}
			out = append(out, seg)
		}
		return out
	}

	pending := splitSegs(cleanPath)
	cur := "/"
	hops := 0

	for len(pending) > 0 {
		seg := pending[0]
		pending = pending[1:]
		if seg == ".." {
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, seg)
		info, lErr := os.Lstat(next)
		if lErr != nil {
			return "", lErr
		}
		if info.Mode()&os.ModeSymlink != 0 {
			if !isOwnedByRootOrCurrentUser(info) {
				return "", fmt.Errorf("symlink %s has untrusted owner", next)
			}
			hops++
			if hops > 32 {
				return "", fmt.Errorf("too many symlink hops resolving %s", cleanPath)
			}
			target, rlErr := os.Readlink(next)
			if rlErr != nil {
				return "", rlErr
			}
			if target == "" || strings.IndexByte(target, 0) >= 0 {
				return "", fmt.Errorf("invalid symlink target at %s", next)
			}
			targetSegs := splitSegs(target)
			if strings.HasPrefix(target, string(os.PathSeparator)) {
				cur = "/"
			}
			pending = append(targetSegs, pending...)
			continue
		}
		if len(pending) > 0 {
			if err := checkSafeEntry(next, info, true, false); err != nil {
				return "", err
			}
			cur = next
			continue
		}
		if err := checkSafeEntry(next, info, kind == trustedPathDir, kind == trustedPathExecFile); err != nil {
			return "", err
		}
		return next, nil
	}

	if kind == trustedPathExecFile {
		return "", fmt.Errorf("resolved target %s must be a regular executable file", cur)
	}
	return cur, nil
}

func verifyNoWritableAncestors(path string, allowLeafSymlink bool) (string, error) {
	cleanPath, err := validateCleanPolicyPathInput(path)
	if err != nil {
		return "", err
	}
	checkAncestors := func(dir string) error {
		var chain []string
		cur := filepath.Clean(dir)
		for {
			chain = append(chain, cur)
			next := filepath.Dir(cur)
			if next == cur {
				break
			}
			cur = next
		}
		for i := len(chain) - 1; i >= 0; i-- {
			anc := chain[i]
			info, lErr := os.Lstat(anc)
			if lErr != nil {
				return fmt.Errorf("stat ancestor %s: %w", anc, lErr)
			}
			if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
				return fmt.Errorf("ancestor %s must be a direct non-symlink directory", anc)
			}
			if runtime.GOOS != "windows" {
				if info.Mode().Perm()&0o022 != 0 || !isOwnedByRootOrCurrentUser(info) {
					return fmt.Errorf("ancestor directory %s has unsafe ownership or group/world write bits (%o)", anc, info.Mode().Perm())
				}
			}
		}
		return nil
	}

	if err := checkAncestors(filepath.Dir(cleanPath)); err != nil {
		return "", err
	}
	leafInfo, err := os.Lstat(cleanPath)
	if err != nil {
		return "", err
	}
	if leafInfo.Mode()&os.ModeSymlink != 0 {
		if !allowLeafSymlink {
			return "", fmt.Errorf("path %s must not be a symlink", cleanPath)
		}
		return resolveTrustedPathHops(cleanPath, trustedPathExecFile)
	}
	if leafInfo.IsDir() {
		if runtime.GOOS != "windows" {
			if leafInfo.Mode().Perm()&0o022 != 0 || !isOwnedByRootOrCurrentUser(leafInfo) {
				return "", fmt.Errorf("directory %s has unsafe ownership or group/world write bits (%o)", cleanPath, leafInfo.Mode().Perm())
			}
		}
		return cleanPath, nil
	}
	if !leafInfo.Mode().IsRegular() {
		return "", fmt.Errorf("path %s must be a regular file", cleanPath)
	}
	if runtime.GOOS != "windows" {
		if leafInfo.Mode().Perm()&0o022 != 0 || !isOwnedByRootOrCurrentUser(leafInfo) {
			return "", fmt.Errorf("file %s has unsafe ownership or group/world write bits (%o)", cleanPath, leafInfo.Mode().Perm())
		}
	}
	return cleanPath, nil
}

func verifySymlinkableDirAncestors(dir string) (string, error) {
	return resolveTrustedPathHops(dir, trustedPathDir)
}

// validateTrustedBasePythonTree validates all base stdlib/archive/native inputs under
// <baseRoot>/lib and verifies every symlink hop stays inside baseRoot before launching Python.
func validateTrustedBasePythonTree(baseRoot string) error {
	cleanBase, err := verifyNoWritableAncestors(baseRoot, false)
	if err != nil {
		return err
	}
	baseLib, err := verifyNoWritableAncestors(filepath.Join(cleanBase, "lib"), false)
	if err != nil {
		return fmt.Errorf("untrusted base python lib directory: %w", err)
	}
	return filepath.WalkDir(baseLib, func(path string, _ fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		lInfo, lErr := os.Lstat(path)
		if lErr != nil {
			return lErr
		}
		if lInfo.Mode()&os.ModeSymlink != 0 {
			if runtime.GOOS != "windows" && !isOwnedByRootOrCurrentUser(lInfo) {
				return fmt.Errorf("base python stdlib symlink %s has untrusted owner", path)
			}
			target, tErr := resolveTrustedPathHops(path, trustedPathAny)
			if tErr != nil {
				return fmt.Errorf("untrusted base python stdlib symlink %s: %w", path, tErr)
			}
			rel, relErr := filepath.Rel(cleanBase, target)
			if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
				return fmt.Errorf("base python stdlib symlink %s escapes interpreter root %s", path, cleanBase)
			}
			tInfo, tStatErr := os.Lstat(target)
			if tStatErr != nil || tInfo.Mode()&os.ModeSymlink != 0 {
				return fmt.Errorf("untrusted base python stdlib symlink target %s", target)
			}
			if tInfo.IsDir() {
				relLib, relLibErr := filepath.Rel(baseLib, target)
				if relLibErr != nil || relLib == ".." || strings.HasPrefix(relLib, ".."+string(filepath.Separator)) || filepath.IsAbs(relLib) {
					return fmt.Errorf("base python stdlib directory symlink %s resolves outside scanned lib tree %s", path, baseLib)
				}
			}
			return nil
		}
		if !lInfo.IsDir() && !lInfo.Mode().IsRegular() {
			return fmt.Errorf("non-regular file %s refused in base python stdlib", path)
		}
		if runtime.GOOS != "windows" && (lInfo.Mode().Perm()&0o022 != 0 || !isOwnedByRootOrCurrentUser(lInfo)) {
			return fmt.Errorf("base python stdlib entry %s has unsafe ownership or group/world write bits (%o)", path, lInfo.Mode().Perm())
		}
		return nil
	})
}

func validateTrustedVenvBeforeLaunch(cleanPy string) (resolvedBin, venvRoot, sitePackagesDir string, err error) {
	if filepath.Base(filepath.Dir(cleanPy)) != "bin" {
		return "", "", "", errors.New("MLX python interpreter must reside in <venv>/bin")
	}
	resolvedBin, err = verifyNoWritableAncestors(cleanPy, true)
	if err != nil {
		return "", "", "", fmt.Errorf("untrusted MLX python path: %w", err)
	}
	statInfo, stErr := os.Lstat(resolvedBin)
	if stErr != nil || statInfo.Mode()&os.ModeSymlink != 0 || !statInfo.Mode().IsRegular() || !executableByUs(resolvedBin) {
		return "", "", "", errors.New("MLX python interpreter is not a direct executable regular file")
	}
	venvRoot = filepath.Dir(filepath.Dir(cleanPy))
	if _, err := verifyNoWritableAncestors(venvRoot, false); err != nil {
		return "", "", "", fmt.Errorf("untrusted MLX venv root: %w", err)
	}
	evalVenvRoot, eErr := filepath.EvalSymlinks(venvRoot)
	if eErr != nil || evalVenvRoot != venvRoot {
		return "", "", "", errors.New("MLX venv root must be canonical without symlinked components")
	}

	baseRoot := filepath.Dir(filepath.Dir(resolvedBin))
	if err := validateTrustedBasePythonTree(baseRoot); err != nil {
		return "", "", "", fmt.Errorf("untrusted base python stdlib tree: %w", err)
	}

	cfgPath := filepath.Join(venvRoot, "pyvenv.cfg")
	if _, err := verifyNoWritableAncestors(cfgPath, false); err != nil {
		return "", "", "", fmt.Errorf("untrusted pyvenv.cfg: %w", err)
	}
	cfgInfo, cfgStErr := os.Lstat(cfgPath)
	if cfgStErr != nil || !cfgInfo.Mode().IsRegular() || cfgInfo.Size() <= 0 || cfgInfo.Size() > 64*1024 {
		return "", "", "", errors.New("invalid pyvenv.cfg size or type")
	}
	cfgBytes, cfgReadErr := os.ReadFile(cfgPath)
	if cfgReadErr != nil {
		return "", "", "", fmt.Errorf("read pyvenv.cfg: %w", cfgReadErr)
	}
	for _, line := range strings.Split(string(cfgBytes), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		k, v, hasEq := strings.Cut(trimmed, "=")
		if !hasEq {
			continue
		}
		key := strings.TrimSpace(k)
		val := strings.TrimSpace(v)
		if strings.EqualFold(key, "include-system-site-packages") && strings.EqualFold(val, "true") {
			return "", "", "", errors.New("pyvenv.cfg with include-system-site-packages = true is refused")
		}
		if strings.EqualFold(key, "home") && val != "" {
			if _, hErr := verifySymlinkableDirAncestors(val); hErr != nil {
				return "", "", "", fmt.Errorf("untrusted pyvenv.cfg home path: %w", hErr)
			}
		}
	}

	venvBin := filepath.Join(venvRoot, "bin")
	walkErr := filepath.WalkDir(venvRoot, func(path string, _ fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		lInfo, lErr := os.Lstat(path)
		if lErr != nil {
			return lErr
		}
		loName := strings.ToLower(lInfo.Name())
		switch loName {
		case "sitecustomize.py", "sitecustomize.pyc", "usercustomize.py", "usercustomize.pyc":
			return fmt.Errorf("custom startup file %q is refused inside MLX venv", lInfo.Name())
		}
		if lInfo.Mode()&os.ModeSymlink != 0 {
			if runtime.GOOS != "windows" && !isOwnedByRootOrCurrentUser(lInfo) {
				return fmt.Errorf("symlink %s has untrusted owner", path)
			}
			if filepath.Dir(path) == venvBin && strings.HasPrefix(lInfo.Name(), "python") {
				target, tErr := resolveTrustedPathHops(path, trustedPathExecFile)
				if tErr != nil || target != resolvedBin {
					return fmt.Errorf("venv python symlink %s targets unexpected or untrusted interpreter", lInfo.Name())
				}
				return nil
			}
			target, tErr := resolveTrustedPathHops(path, trustedPathAny)
			if tErr != nil {
				return fmt.Errorf("untrusted symlink inside venv: %w", tErr)
			}
			rel, relErr := filepath.Rel(evalVenvRoot, target)
			if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
				return fmt.Errorf("symlink %s escapes MLX venv boundary", path)
			}
			return nil
		}
		if !lInfo.IsDir() && !lInfo.Mode().IsRegular() {
			return fmt.Errorf("non-regular file %s is refused inside MLX venv", path)
		}
		if runtime.GOOS != "windows" && (lInfo.Mode().Perm()&0o022 != 0 || !isOwnedByRootOrCurrentUser(lInfo)) {
			return fmt.Errorf("venv entry %s has unsafe ownership or group/world write bits (%o)", path, lInfo.Mode().Perm())
		}
		if !lInfo.IsDir() && strings.HasSuffix(loName, ".pth") {
			if lInfo.Size() > 64*1024 {
				return fmt.Errorf(".pth file %s exceeds max size", lInfo.Name())
			}
			pthBytes, pErr := os.ReadFile(path)
			if pErr != nil {
				return pErr
			}
			for _, pLine := range strings.Split(string(pthBytes), "\n") {
				pt := strings.TrimSpace(pLine)
				if pt == "" || strings.HasPrefix(pt, "#") {
					continue
				}
				if strings.HasPrefix(pt, "import ") || strings.HasPrefix(pt, "import\t") {
					continue
				}
				candDir := pt
				if !filepath.IsAbs(candDir) {
					candDir = filepath.Join(filepath.Dir(path), candDir)
				}
				candDir = filepath.Clean(candDir)
				rel, relErr := filepath.Rel(evalVenvRoot, candDir)
				if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
					return fmt.Errorf(".pth path entry %q escapes MLX venv boundary", pt)
				}
				if _, vErr := verifyNoWritableAncestors(candDir, false); vErr != nil {
					return fmt.Errorf("untrusted .pth path entry %q: %w", pt, vErr)
				}
			}
		}
		return nil
	})
	if walkErr != nil {
		return "", "", "", walkErr
	}

	candSites, _ := filepath.Glob(filepath.Join(venvRoot, "lib", "python*", "site-packages"))
	if len(candSites) != 1 {
		return "", "", "", errors.New("expected exactly one isolated site-packages directory in MLX venv")
	}
	sitePackagesDir, err = verifyNoWritableAncestors(candSites[0], false)
	if err != nil {
		return "", "", "", fmt.Errorf("untrusted venv site-packages directory: %w", err)
	}
	for _, modFile := range []string{"__init__.py", "lora.py", "generate.py"} {
		if _, err := verifyNoWritableAncestors(filepath.Join(sitePackagesDir, "mlx_lm", modFile), false); err != nil {
			return "", "", "", fmt.Errorf("untrusted mlx_lm module file %s: %w", modFile, err)
		}
	}
	return resolvedBin, venvRoot, sitePackagesDir, nil
}

func validatePrivatePolicyFile(s *Store, policyPath string) error {
	if s == nil || strings.TrimSpace(s.Root) == "" {
		return errors.New("store root is required")
	}
	cleanRoot := filepath.Clean(s.Root)
	rootInfo, rErr := os.Lstat(cleanRoot)
	if rErr != nil || rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return errors.New("store root must be a direct non-symlink directory")
	}
	if runtime.GOOS != "windows" && (rootInfo.Mode().Perm()&0o022 != 0 || !isOwnedByRootOrCurrentUser(rootInfo)) {
		return errors.New("store root ownership or group/world write permissions untrusted")
	}
	info, err := os.Lstat(policyPath)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return fmt.Errorf("policy file %s must be a direct non-symlink regular file", filepath.Base(policyPath))
	}
	if runtime.GOOS != "windows" && (info.Mode().Perm()&0o077 != 0 || !isOwnedByRootOrCurrentUser(info)) {
		return fmt.Errorf("policy file %s must have private 0600 ownership and permissions", filepath.Base(policyPath))
	}
	return nil
}

func readPrivatePolicyLines(s *Store, policyPath string) ([]string, error) {
	if err := validatePrivatePolicyFile(s, policyPath); err != nil {
		return nil, err
	}
	raw, err := os.ReadFile(policyPath)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if bytes.IndexByte(raw, '\r') >= 0 || bytes.IndexByte(raw, 0) >= 0 {
		return nil, fmt.Errorf("policy file %s contains disallowed CR or NUL byte", filepath.Base(policyPath))
	}
	var out []string
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		cleanLine, pErr := validateCleanPolicyPathInput(line)
		if pErr != nil {
			return nil, fmt.Errorf("invalid entry in %s: %w", filepath.Base(policyPath), pErr)
		}
		out = append(out, cleanLine)
	}
	return out, nil
}

func verifyTrustedStdlibPath(sp, baseRoot string) error {
	cleanSP, err := validateCleanPolicyPathInput(sp)
	if err != nil {
		return err
	}
	baseLib := filepath.Join(baseRoot, "lib")
	assertUnderBaseLib := func(resolved string) error {
		rel, rErr := filepath.Rel(baseLib, resolved)
		if rErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return fmt.Errorf("stdlib path %s resolves outside trusted interpreter lib tree %s", resolved, baseLib)
		}
		return nil
	}
	lInfo, lErr := os.Lstat(cleanSP)
	if lErr != nil {
		if os.IsNotExist(lErr) && strings.HasSuffix(strings.ToLower(cleanSP), ".zip") {
			resolvedParent, pErr := verifySymlinkableDirAncestors(filepath.Dir(cleanSP))
			if pErr != nil {
				return pErr
			}
			return assertUnderBaseLib(resolvedParent)
		}
		return lErr
	}
	if lInfo.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("stdlib path %s must not itself be a symlink", cleanSP)
	}
	if lInfo.IsDir() {
		resolvedSP, dErr := verifySymlinkableDirAncestors(cleanSP)
		if dErr != nil {
			return dErr
		}
		return assertUnderBaseLib(resolvedSP)
	}
	if lInfo.Mode().IsRegular() && strings.HasSuffix(strings.ToLower(cleanSP), ".zip") {
		if runtime.GOOS != "windows" && (lInfo.Mode().Perm()&0o022 != 0 || !isOwnedByRootOrCurrentUser(lInfo)) {
			return fmt.Errorf("stdlib archive %s has unsafe ownership or write bits (%o)", cleanSP, lInfo.Mode().Perm())
		}
		resolvedParent, pErr := verifySymlinkableDirAncestors(filepath.Dir(cleanSP))
		if pErr != nil {
			return pErr
		}
		return assertUnderBaseLib(resolvedParent)
	}
	return fmt.Errorf("unexpected stdlib path entry type: %s", cleanSP)
}

func verifyTrustedMLXPython(ctx context.Context, pyPath, workDir string) (verifiedMLXRuntime, error) {
	if runtime.GOOS == "windows" {
		return verifiedMLXRuntime{}, errors.New("mlx_lm is only supported on Apple Silicon macOS")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cleanPy, err := validateCleanPolicyPathInput(pyPath)
	if err != nil {
		return verifiedMLXRuntime{}, err
	}
	resolvedBin, _, sitePackagesDir, vErr := validateTrustedVenvBeforeLaunch(cleanPy)
	if vErr != nil {
		return verifiedMLXRuntime{}, vErr
	}
	baseRoot := filepath.Dir(filepath.Dir(resolvedBin))
	if strings.TrimSpace(workDir) == "" {
		workDir = filepath.Dir(cleanPy)
	}
	safeHome, _ := os.UserHomeDir()
	if strings.TrimSpace(safeHome) == "" {
		safeHome = workDir
	}
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	// Execute the hop-verified non-symlink interpreter binary directly while pinning the venv site-packages boundary.
	cmd, err := phiguard.Command(probeCtx, "", resolvedBin, "-I", "-S", "-c", mlxRuntimeStaticInspectScript, sitePackagesDir)
	if err != nil {
		return verifiedMLXRuntime{}, err
	}
	cmd.Dir = workDir
	cmd.Env = sanitizedMLXEnv(safeHome)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			return verifiedMLXRuntime{}, fmt.Errorf("MLX static runtime verification failed: %w", err)
		}
		return verifiedMLXRuntime{}, fmt.Errorf("MLX static runtime verification failed: %w (%s)", err, msg)
	}
	var rt verifiedMLXRuntime
	if err := json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &rt); err != nil {
		return verifiedMLXRuntime{}, fmt.Errorf("invalid MLX runtime probe output: %w", err)
	}
	if rt.Executable != resolvedBin || rt.RealExecutable != resolvedBin || rt.SitePackages != sitePackagesDir {
		return verifiedMLXRuntime{}, errors.New("MLX runtime interpreter or site-packages mismatch during no-site probe")
	}
	for _, sp := range rt.StdlibPaths {
		if sErr := verifyTrustedStdlibPath(sp, baseRoot); sErr != nil {
			return verifiedMLXRuntime{}, fmt.Errorf("untrusted stdlib sys.path entry %s: %w", sp, sErr)
		}
	}
	if _, err := verifyNoWritableAncestors(rt.Prefix, false); err != nil {
		return verifiedMLXRuntime{}, fmt.Errorf("untrusted MLX interpreter prefix: %w", err)
	}
	if _, err := verifyNoWritableAncestors(rt.PkgDir, false); err != nil {
		return verifiedMLXRuntime{}, fmt.Errorf("untrusted mlx_lm package directory: %w", err)
	}
	if _, err := verifyNoWritableAncestors(rt.Origin, false); err != nil {
		return verifiedMLXRuntime{}, fmt.Errorf("untrusted mlx_lm module origin: %w", err)
	}
	relPkg, relErr := filepath.Rel(sitePackagesDir, rt.PkgDir)
	if relErr != nil || relPkg == "." || relPkg == ".." || strings.HasPrefix(relPkg, ".."+string(filepath.Separator)) || filepath.IsAbs(relPkg) {
		return verifiedMLXRuntime{}, errors.New("mlx_lm package must reside inside prevalidated site-packages")
	}
	for _, fName := range []string{"lora.py", "generate.py"} {
		if _, err := verifyNoWritableAncestors(filepath.Join(rt.PkgDir, fName), false); err != nil {
			return verifiedMLXRuntime{}, fmt.Errorf("untrusted mlx_lm module file %s: %w", fName, err)
		}
	}
	rt.PythonPath = cleanPy
	return rt, nil
}

// TrustMLXRuntime verifies an offline isolated Python environment containing mlx-lm>=0.32.2
// with custom code disabled and records it atomically in trusted_mlx_runtime.txt.
func (s *Store) TrustMLXRuntime(ctx context.Context, pythonPath string) (string, error) {
	unlock, err := s.lockStore()
	if err != nil {
		return "", err
	}
	defer unlock()

	cleanPy, err := validateCleanPolicyPathInput(pythonPath)
	if err != nil {
		return "", err
	}
	evalParent, err := resolveTrustedPathHops(filepath.Dir(cleanPy), trustedPathDir)
	if err != nil {
		return "", fmt.Errorf("invalid MLX python parent directory: %w", err)
	}
	canonicalPy, err := validateCleanPolicyPathInput(filepath.Join(evalParent, filepath.Base(cleanPy)))
	if err != nil {
		return "", err
	}
	privateRoot, err := s.ensurePrivateDir()
	if err != nil {
		return "", err
	}
	if err := validatePrivatePolicyFile(s, s.TrustedMLXRuntimeFile()); err != nil {
		return "", err
	}
	if _, err := verifyTrustedMLXPython(ctx, canonicalPy, privateRoot); err != nil {
		return "", err
	}
	if err := phiguard.WriteFile(filepath.Dir(s.TrustedMLXRuntimeFile()), filepath.Base(s.TrustedMLXRuntimeFile()), []byte(canonicalPy+"\n"), 0o600); err != nil {
		return "", err
	}
	return canonicalPy, nil
}

// UntrustMLXRuntime removes the authorized MLX Python interpreter from trusted_mlx_runtime.txt.
func (s *Store) UntrustMLXRuntime() error {
	unlock, err := s.lockStore()
	if err != nil {
		return err
	}
	defer unlock()

	if err := validatePrivatePolicyFile(s, s.TrustedMLXRuntimeFile()); err != nil {
		return err
	}
	if err := os.Remove(s.TrustedMLXRuntimeFile()); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *Store) resolveTrustedMLXRuntime(ctx context.Context) (verifiedMLXRuntime, error) {
	if err := bundle.CheckLocalModels(); err != nil {
		return verifiedMLXRuntime{}, err
	}
	if runtime.GOOS == "windows" {
		return verifiedMLXRuntime{}, errors.New("mlx_lm is only supported on Apple Silicon macOS")
	}
	lines, err := readPrivatePolicyLines(s, s.TrustedMLXRuntimeFile())
	if err != nil {
		return verifiedMLXRuntime{}, fmt.Errorf("read trusted MLX runtime policy: %w", err)
	}
	if len(lines) != 1 {
		return verifiedMLXRuntime{}, errors.New("trusted MLX runtime interpreter is not configured in trusted_mlx_runtime.txt (authorize one with trust-runtime)")
	}
	return verifyTrustedMLXPython(ctx, lines[0], s.Root)
}

func hasDisallowedModelJSONKey(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		for k, val := range x {
			switch k {
			case "auto_map", "custom_pipelines", "dynamic_modules":
				return true
			}
			if hasDisallowedModelJSONKey(val) {
				return true
			}
		}
	case []any:
		for _, item := range x {
			if hasDisallowedModelJSONKey(item) {
				return true
			}
		}
	}
	return false
}

func checkJSONConfigNoCustomCode(path string, required bool, excluded []string) error {
	if isExcludedPath(path, excluded) {
		return fmt.Errorf("mlx_lora model config %s is excluded by policy", filepath.Base(path))
	}
	info, err := os.Lstat(path)
	if err != nil {
		if !required && os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("mlx_lora local model directory must contain valid %s", filepath.Base(path))
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > 2<<20 {
		return fmt.Errorf("invalid or symlinked model config file %s", filepath.Base(path))
	}
	if runtime.GOOS != "windows" && (info.Mode().Perm()&0o022 != 0 || !isOwnedByRootOrCurrentUser(info)) {
		return fmt.Errorf("model config %s has untrusted ownership or group/world write permissions (%o)", filepath.Base(path), info.Mode().Perm())
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		return fmt.Errorf("unable to read model config file %s", filepath.Base(path))
	}
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("invalid JSON in %s: %w", filepath.Base(path), err)
	}
	if hasDisallowedModelJSONKey(parsed) {
		return fmt.Errorf("refusing custom code key (auto_map/custom_pipelines/dynamic_modules) in %s", filepath.Base(path))
	}
	return nil
}

func canonicalizeUnopenedModelPath(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" || strings.ContainsAny(raw, "\r\n\x00") || raw != strings.TrimSpace(raw) || strings.HasPrefix(raw, "#") || !filepath.IsAbs(raw) || strings.Contains(raw, "..") {
		return "", errors.New("mlx_lora requires an offline local model directory path (remote Hub IDs are refused)")
	}
	cleanRaw := filepath.Clean(raw)
	lInfo, lErr := os.Lstat(cleanRaw)
	if lErr != nil || lInfo.Mode()&os.ModeSymlink != 0 || !lInfo.IsDir() {
		return "", errors.New("mlx_lora requires a direct non-symlink local model directory")
	}
	resolved, symErr := filepath.EvalSymlinks(cleanRaw)
	if symErr != nil {
		return "", fmt.Errorf("mlx_lora offline model directory invalid: %w", symErr)
	}
	resInfo, rErr := os.Lstat(resolved)
	if rErr != nil || resInfo.Mode()&os.ModeSymlink != 0 || !resInfo.IsDir() {
		return "", errors.New("mlx_lora requires a direct non-symlink local model directory")
	}
	cleanResolved, pErr := validateCleanPolicyPathInput(resolved)
	if pErr != nil {
		return "", errors.New("mlx_lora requires an offline local model directory path (remote Hub IDs are refused)")
	}
	return cleanResolved, nil
}

func validateApprovedMLXModelContents(approvedRoot string, excluded []string) error {
	if isExcludedPath(approvedRoot, excluded) {
		return errors.New("mlx_lora local model directory is excluded by policy")
	}
	if _, err := verifyNoWritableAncestors(approvedRoot, false); err != nil {
		return fmt.Errorf("untrusted MLX model ancestor or root permissions: %w", err)
	}
	hasSafetensors := false
	walkErr := filepath.WalkDir(approvedRoot, func(path string, _ fs.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		rel, relErr := filepath.Rel(approvedRoot, path)
		if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return fmt.Errorf("mlx_lora model path %s escaped approved root", path)
		}
		if isExcludedPath(path, excluded) {
			return fmt.Errorf("mlx_lora model artifact %s is excluded by policy", path)
		}
		lInfo, lErr := os.Lstat(path)
		if lErr != nil {
			return lErr
		}
		if lInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink %q is refused inside offline MLX model directory", filepath.Base(path))
		}
		if runtime.GOOS != "windows" && (lInfo.Mode().Perm()&0o022 != 0 || !isOwnedByRootOrCurrentUser(lInfo)) {
			return fmt.Errorf("mlx_lora model entry %q has untrusted ownership or group/world write permissions (%o)", filepath.Base(path), lInfo.Mode().Perm())
		}
		if lInfo.IsDir() {
			return nil
		}
		if !lInfo.Mode().IsRegular() {
			return fmt.Errorf("non-regular file %q is refused inside offline MLX model directory", filepath.Base(path))
		}
		loName := strings.ToLower(lInfo.Name())
		for _, badExt := range []string{".py", ".pyc", ".pyo", ".so", ".dylib"} {
			if strings.HasSuffix(loName, badExt) {
				return fmt.Errorf("custom executable code file %q is refused in offline MLX model directory", lInfo.Name())
			}
		}
		if filepath.Dir(path) == approvedRoot && strings.HasSuffix(loName, ".safetensors") && lInfo.Size() > 0 {
			hasSafetensors = true
		}
		return nil
	})
	if walkErr != nil {
		return walkErr
	}
	if !hasSafetensors {
		return errors.New("mlx_lora local model directory must contain at least one .safetensors weight file")
	}
	if err := checkJSONConfigNoCustomCode(filepath.Join(approvedRoot, "config.json"), true, excluded); err != nil {
		return err
	}
	for _, optJSON := range []string{"tokenizer_config.json", "processor_config.json"} {
		if err := checkJSONConfigNoCustomCode(filepath.Join(approvedRoot, optJSON), false, excluded); err != nil {
			return err
		}
	}
	return nil
}

// TrustMLXModelDir validates a safe local MLX model directory and adds it to trusted_mlx_models.txt.
func (s *Store) TrustMLXModelDir(dir string) (string, error) {
	unlock, err := s.lockStore()
	if err != nil {
		return "", err
	}
	defer unlock()

	if _, err := validateCleanPolicyPathInput(dir); err != nil {
		return "", err
	}
	resolved, err := canonicalizeUnopenedModelPath(dir)
	if err != nil {
		return "", err
	}
	evalCheck, symErr := filepath.EvalSymlinks(resolved)
	if symErr != nil || evalCheck != resolved {
		return "", errors.New("trusted MLX model path contains redirected symlink component")
	}
	excluded, err := s.readExclusions()
	if err != nil {
		return "", fmt.Errorf("read exclusions: %w", err)
	}
	if err := validateApprovedMLXModelContents(resolved, excluded); err != nil {
		return "", err
	}
	if _, err := s.ensurePrivateDir(); err != nil {
		return "", err
	}
	existing, err := readPrivatePolicyLines(s, s.TrustedMLXModelsFile())
	if err != nil {
		return "", err
	}
	seen := make(map[string]bool, len(existing)+1)
	out := make([]string, 0, len(existing)+1)
	for _, item := range existing {
		if !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	if !seen[resolved] {
		out = append(out, resolved)
	}
	body := strings.Join(out, "\n")
	if body != "" {
		body += "\n"
	}
	if err := phiguard.WriteFile(filepath.Dir(s.TrustedMLXModelsFile()), filepath.Base(s.TrustedMLXModelsFile()), []byte(body), 0o600); err != nil {
		return "", err
	}
	return resolved, nil
}

// UntrustMLXModelDir removes a local MLX model directory from trusted_mlx_models.txt.
func (s *Store) UntrustMLXModelDir(dir string) error {
	unlock, err := s.lockStore()
	if err != nil {
		return err
	}
	defer unlock()

	cleanIn, err := validateCleanPolicyPathInput(dir)
	if err != nil {
		return err
	}
	removeSet := map[string]bool{cleanIn: true}
	if lInfo, lErr := os.Lstat(cleanIn); lErr == nil && lInfo.Mode()&os.ModeSymlink == 0 && lInfo.IsDir() {
		if evalDir, eErr := filepath.EvalSymlinks(cleanIn); eErr == nil {
			removeSet[filepath.Clean(evalDir)] = true
		}
	}
	existing, err := readPrivatePolicyLines(s, s.TrustedMLXModelsFile())
	if err != nil {
		return err
	}
	var kept []string
	for _, item := range existing {
		if removeSet[item] {
			continue
		}
		kept = append(kept, item)
	}
	if len(kept) == 0 {
		if err := os.Remove(s.TrustedMLXModelsFile()); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	return phiguard.WriteFile(filepath.Dir(s.TrustedMLXModelsFile()), filepath.Base(s.TrustedMLXModelsFile()), []byte(strings.Join(kept, "\n")+"\n"), 0o600)
}

func (s *Store) validateTrustedMLXModelDir(raw string) (string, error) {
	resolved, err := canonicalizeUnopenedModelPath(raw)
	if err != nil {
		return "", err
	}
	trusted, err := readPrivatePolicyLines(s, s.TrustedMLXModelsFile())
	if err != nil {
		return "", fmt.Errorf("read trusted MLX models policy: %w", err)
	}
	matched := ""
	for _, entry := range trusted {
		if entry == resolved {
			matched = entry
			break
		}
	}
	if matched == "" {
		return "", errors.New("mlx_lora local model directory is not authorized in trusted_mlx_models.txt")
	}
	lInfo, lErr := os.Lstat(matched)
	if lErr != nil || lInfo.Mode()&os.ModeSymlink != 0 || !lInfo.IsDir() {
		return "", errors.New("trusted MLX model entry is missing or replaced by a symlink")
	}
	evalCheck, symErr := filepath.EvalSymlinks(matched)
	if symErr != nil || evalCheck != matched {
		return "", errors.New("trusted MLX model entry was redirected by a symlink")
	}
	excluded, err := s.readExclusions()
	if err != nil {
		return "", fmt.Errorf("read exclusions: %w", err)
	}
	if err := validateApprovedMLXModelContents(matched, excluded); err != nil {
		return "", err
	}
	return matched, nil
}

func (s *Store) validateStoreOwnedMLXAdapterDir(roleID, raw string) (string, error) {
	if s == nil || strings.TrimSpace(s.Root) == "" {
		return "", errors.New("store root is required")
	}
	cleanRole := CleanName(strings.TrimSpace(roleID))
	if cleanRole == "" {
		return "", errors.New("role_id is required for adapter validation")
	}
	adapterDir := strings.TrimSpace(raw)
	if !filepath.IsAbs(adapterDir) || strings.IndexByte(adapterDir, 0) >= 0 || strings.Contains(adapterDir, "..") {
		return "", errors.New("mlx_lora adapter directory must be a clean absolute path")
	}
	cleanRaw := filepath.Clean(adapterDir)
	cleanRoot := filepath.Clean(s.Root)
	rootInfo, rErr := os.Lstat(cleanRoot)
	if rErr != nil || rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return "", errors.New("store root must be a direct non-symlink directory")
	}
	if runtime.GOOS != "windows" && (rootInfo.Mode().Perm()&0o002 != 0 || !isOwnedByRootOrCurrentUser(rootInfo)) {
		return "", errors.New("store root permissions or ownership untrusted")
	}
	rolesDir := filepath.Join(cleanRoot, "roles")
	roleDir := filepath.Join(rolesDir, cleanRole)
	adaptersBase := filepath.Join(roleDir, "adapters")
	leaf := filepath.Base(cleanRaw)
	if leaf == "" || leaf == "." || leaf == ".." || strings.HasPrefix(leaf, ".staging-") || strings.ContainsRune(leaf, filepath.Separator) {
		return "", errors.New("mlx_lora adapter directory must point to a published per-run directory")
	}
	expectedPath := filepath.Join(adaptersBase, leaf)
	if cleanRaw != expectedPath {
		return "", errors.New("mlx_lora adapter directory must reside directly under this store's role adapters directory")
	}
	for _, anc := range []string{rolesDir, roleDir, adaptersBase, cleanRaw} {
		aInfo, aErr := os.Lstat(anc)
		if aErr != nil || aInfo.Mode()&os.ModeSymlink != 0 || !aInfo.IsDir() {
			return "", fmt.Errorf("mlx_lora ancestor %s must be a direct non-symlink directory", filepath.Base(anc))
		}
		if runtime.GOOS != "windows" && aInfo.Mode().Perm()&0o077 != 0 {
			return "", fmt.Errorf("mlx_lora directory %s must have private 0700 permissions", filepath.Base(anc))
		}
	}
	evalRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", fmt.Errorf("store root invalid: %w", err)
	}
	evalAdapter, err := filepath.EvalSymlinks(cleanRaw)
	if err != nil {
		return "", fmt.Errorf("mlx_lora adapter directory invalid: %w", err)
	}
	rel, err := filepath.Rel(evalRoot, evalAdapter)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("mlx_lora adapter directory escaped store containment")
	}
	for _, reqFile := range []string{"adapter_config.json", "adapters.safetensors"} {
		fp := filepath.Join(cleanRaw, reqFile)
		fInfo, fErr := os.Lstat(fp)
		if fErr != nil || fInfo.Mode()&os.ModeSymlink != 0 || !fInfo.Mode().IsRegular() || fInfo.Size() <= 0 {
			return "", fmt.Errorf("mlx_lora adapter directory must contain valid regular %s", reqFile)
		}
		if runtime.GOOS != "windows" && fInfo.Mode().Perm()&0o077 != 0 {
			return "", fmt.Errorf("mlx_lora adapter artifact %s must have private 0600 permissions", reqFile)
		}
	}
	entries, err := os.ReadDir(cleanRaw)
	if err != nil {
		return "", fmt.Errorf("read mlx_lora adapter directory: %w", err)
	}
	for _, ent := range entries {
		fp := filepath.Join(cleanRaw, ent.Name())
		fInfo, fErr := os.Lstat(fp)
		if fErr != nil || fInfo.Mode()&os.ModeSymlink != 0 || !fInfo.Mode().IsRegular() {
			return "", fmt.Errorf("unexpected symlink or non-regular entry %q in adapter directory", ent.Name())
		}
		if runtime.GOOS != "windows" && fInfo.Mode().Perm()&0o077 != 0 {
			return "", fmt.Errorf("adapter entry %q must have private 0600 permissions", ent.Name())
		}
	}
	return cleanRaw, nil
}

// FindCompletedMLXAdapterRun looks up a completed mlx_lora run owned by this store matching roleID and adapterPath.
func (s *Store) FindCompletedMLXAdapterRun(ctx context.Context, roleID, adapterPath string) (FineTuneRun, bool) {
	want := filepath.Clean(strings.TrimSpace(adapterPath))
	if want == "" || want == "." {
		return FineTuneRun{}, false
	}
	runs, err := s.ListFineTuneRuns(ctx, roleID, 50)
	if err != nil {
		return FineTuneRun{}, false
	}
	for _, r := range runs {
		if r.Status == "completed" && r.Method == "mlx_lora" && r.ArtifactPath != "" && filepath.Clean(strings.TrimSpace(r.ArtifactPath)) == want {
			return r, true
		}
	}
	return FineTuneRun{}, false
}

// DetectFineTuneCapabilities inspects local binaries and this store's trusted runtime for MLX LoRA and llama-finetune.
func (s *Store) DetectFineTuneCapabilities() FineTuneCapabilities {
	caps := FineTuneCapabilities{DirectMLXOnly: bundle.DirectMLXOnly()}
	if s != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		if _, err := s.resolveTrustedMLXRuntime(ctx); err == nil {
			caps.MLXLoRA = true
		}
	}
	if bundle.DirectMLXOnly() {
		return caps
	}
	if _, err := exec.LookPath("llama-finetune"); err == nil {
		caps.LlamaFineTune = true
	} else if _, err := os.Stat("/opt/homebrew/bin/llama-finetune"); err == nil {
		caps.LlamaFineTune = true
	}
	return caps
}

func loadChatJSONLExamples(path string, maxRows int) ([]ChatMessage, [][2]string) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil
	}
	defer f.Close()

	var flatMsgs []ChatMessage
	var pairs [][2]string
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var row struct {
			Messages []ChatMessage `json:"messages"`
		}
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		var u, a string
		for _, m := range row.Messages {
			if m.Role == "user" {
				u = strings.TrimSpace(m.Content)
			} else if m.Role == "assistant" {
				a = strings.TrimSpace(m.Content)
			}
		}
		if u == "" || a == "" {
			continue
		}
		pairs = append(pairs, [2]string{u, a})
		if len(pairs) <= maxRows {
			uClip := u
			if len([]rune(uClip)) > 480 {
				uClip = string([]rune(uClip)[:480]) + "..."
			}
			aClip := a
			if len([]rune(aClip)) > 550 {
				aClip = string([]rune(aClip)[:550]) + "..."
			}
			flatMsgs = append(flatMsgs,
				ChatMessage{Role: "user", Content: uClip},
				ChatMessage{Role: "assistant", Content: aClip},
			)
		}
		if maxRows > 0 && len(pairs) >= maxRows {
			break
		}
	}
	return flatMsgs, pairs
}

func saveFineTuneRun(ctx context.Context, db *sql.DB, run FineTuneRun) {
	// A refused log or error (training output can echo the data) is kept as the generic gate message.
	if saveFineTuneRunRow(ctx, db, run) != nil {
		run.LogText, run.Error = "", PublicError(phiguard.ErrBlocked)
		_ = saveFineTuneRunRow(ctx, db, run)
	}
}

func saveFineTuneRunRow(ctx context.Context, db *sql.DB, run FineTuneRun) error {
	_, err := phiguard.Exec(ctx, db, `
		INSERT INTO gv_finetune_runs(
			id, role_id, method, base_model, output_model, status,
			train_examples, valid_examples, dataset_dir, artifact_path, log_text, error,
			duration_ms, started_at, finished_at, shared_view
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			base_model=excluded.base_model,
			output_model=excluded.output_model, status=excluded.status,
			train_examples=excluded.train_examples, valid_examples=excluded.valid_examples,
			dataset_dir=excluded.dataset_dir, artifact_path=excluded.artifact_path,
			log_text=excluded.log_text, error=excluded.error,
			duration_ms=excluded.duration_ms, finished_at=excluded.finished_at`,
		run.ID, run.RoleID, run.Method, run.BaseModel, run.OutputModel, run.Status,
		run.TrainExamples, run.ValidExamples, run.DatasetDir, run.ArtifactPath,
		run.LogText, run.Error, run.DurationMS, run.StartedAt, run.FinishedAt, !OwnerView(ctx),
	)
	return err
}

// roleViewCols selects a role's metadata for the viewer, in scanBotRoleRow order after system_prompt:
// shared viewers read what shared builds wrote and no feedback count, since feedback is owner-only task memory.
func roleViewCols(ctx context.Context) string {
	if OwnerView(ctx) {
		return `base_model, active_model, is_baseline, filter_keywords_json, graph_budget_tokens, temperature,
		       train_examples, valid_examples, feedback_count, status, last_finetuned_at, updated_at`
	}
	// No shared build activates a model, so active_model is owner-only (pre-split rows included).
	return `shared_base_model AS base_model, '' AS active_model, is_baseline, filter_keywords_json, graph_budget_tokens, temperature,
		       shared_train_examples AS train_examples, shared_valid_examples AS valid_examples, 0 AS feedback_count,
		       shared_status AS status, shared_last_finetuned_at AS last_finetuned_at, shared_updated_at AS updated_at`
}

// ListFineTuneRuns returns recent local fine-tuning runs optionally filtered by roleID.
func (s *Store) ListFineTuneRuns(ctx context.Context, roleID string, limit int) ([]FineTuneRun, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	db, err := s.openGraphDB()
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	scope := "1" // runs started by the owner (and all runs from before the split) are owner-only
	if !OwnerView(ctx) {
		scope = "shared_view = 1"
	}
	var rows *sql.Rows
	if strings.TrimSpace(roleID) != "" {
		rows, err = phiguard.Query(ctx, db, `
			SELECT id, role_id, method, base_model, output_model, status,
			       train_examples, valid_examples, dataset_dir, artifact_path,
			       log_text, error, duration_ms, started_at, finished_at
			FROM gv_finetune_runs WHERE role_id = ? AND `+scope+` ORDER BY started_at DESC LIMIT ?`, CleanName(roleID), limit)
	} else {
		rows, err = phiguard.Query(ctx, db, `
			SELECT id, role_id, method, base_model, output_model, status,
			       train_examples, valid_examples, dataset_dir, artifact_path,
			       log_text, error, duration_ms, started_at, finished_at
			FROM gv_finetune_runs WHERE `+scope+` ORDER BY started_at DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []FineTuneRun{}
	for rows.Next() {
		var r FineTuneRun
		if err := rows.Scan(
			&r.ID, &r.RoleID, &r.Method, &r.BaseModel, &r.OutputModel, &r.Status,
			&r.TrainExamples, &r.ValidExamples, &r.DatasetDir, &r.ArtifactPath,
			&r.LogText, &r.Error, &r.DurationMS, &r.StartedAt, &r.FinishedAt,
		); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// RunRoleFineTune curates the domain dataset for a non-baseline role and trains it locally
// with Apple Silicon mlx_lm.lora or llama-finetune.
func (s *Store) RunRoleFineTune(ctx context.Context, opts FineTuneOptions) (FineTuneRun, BotRole, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	role, found, err := s.GetBotRole(ctx, opts.RoleID)
	if err != nil {
		return FineTuneRun{}, BotRole{}, err
	}
	if !found {
		return FineTuneRun{}, BotRole{}, fmt.Errorf("role %q not found", opts.RoleID)
	}
	if role.IsBaseline {
		return FineTuneRun{}, role, errors.New("baseline_role_cannot_be_finetuned")
	}

	method := strings.TrimSpace(opts.Method)
	if method == "" && bundle.DirectMLXOnly() {
		method = "mlx_lora"
	}
	if method == "" {
		method = "llama_finetune"
	}
	if bundle.DirectMLXOnly() && method != "mlx_lora" {
		return FineTuneRun{}, role, bundle.ErrDirectMLXOnly
	}
	baseModel := strings.TrimSpace(opts.BaseModel)
	if baseModel == "" {
		baseModel = role.BaseModel
	}
	if baseModel == "" && method != "llama_finetune" {
		return FineTuneRun{}, role, errors.New("base_model is required")
	}
	if bundle.DirectMLXOnly() && method == "mlx_lora" && !filepath.IsAbs(baseModel) {
		hw := bundle.DetectHardware(ctx)
		plan := s.InstalledRolePlan(ctx, HardwareSummary{OS: hw.OS, Arch: hw.Arch, RAMGB: hw.RAMGB})
		choice, ok := DirectChatChoice(plan, baseModel, baseModel == DefaultMLXChat)
		if !ok {
			return FineTuneRun{}, role, errors.New("select a trusted installed MLX chat checkpoint for LoRA")
		}
		baseModel = choice.Path
	}
	if IsDerivedModelName(baseModel) {
		return FineTuneRun{}, role, errors.New("base_model must be a non-derived base model")
	}

	ds, err := s.BuildRoleDataset(ctx, role.ID)
	if err != nil {
		return FineTuneRun{}, role, err
	}

	db, err := s.openGraphDB()
	if err != nil {
		return FineTuneRun{}, role, err
	}

	started := time.Now()
	outputModel := s.DerivedModelTag(role.ID)
	run := FineTuneRun{
		ID:            newUniqueID("ft"),
		RoleID:        role.ID,
		Method:        method,
		BaseModel:     baseModel,
		OutputModel:   outputModel,
		Status:        "running",
		TrainExamples: ds.TrainExamples,
		ValidExamples: ds.ValidExamples,
		DatasetDir:    ds.DatasetDir,
		StartedAt:     started.UTC().Format(time.RFC3339),
	}
	saveFineTuneRun(ctx, db, run)

	failRun := func(cause error) (FineTuneRun, BotRole, error) {
		run.Status = "failed"
		run.Error = PublicError(cause)
		run.DurationMS = time.Since(started).Milliseconds()
		run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		saveFineTuneRun(context.Background(), db, run)
		return run, role, cause
	}

	switch method {
	case "mlx_lora":
		iters := opts.Iters
		if iters <= 0 {
			iters = 100
		}
		if iters > 2000 {
			iters = 2000
		}
		if ds.TrainExamples == 0 {
			return failRun(errors.New("at least 1 training example required for mlx_lora"))
		}
		resolvedModelDir, dirErr := s.validateTrustedMLXModelDir(baseModel)
		if dirErr != nil {
			return failRun(dirErr)
		}
		run.BaseModel = resolvedModelDir
		rt, rtErr := s.resolveTrustedMLXRuntime(ctx)
		if rtErr != nil {
			return failRun(rtErr)
		}
		adaptersParent, adErr := s.ensurePrivateDir("roles", CleanName(role.ID), "adapters")
		if adErr != nil {
			return failRun(adErr)
		}
		stagingDir, mkErr := phiguard.MkdirTemp(adaptersParent, ".staging-"+CleanName(run.ID)+"-*")
		if mkErr != nil {
			return failRun(mkErr)
		}
		cleanupStaging := true
		defer func() {
			if cleanupStaging {
				_ = os.RemoveAll(stagingDir)
			}
		}()
		if runtime.GOOS != "windows" {
			if chErr := os.Chmod(stagingDir, 0o700); chErr != nil {
				return failRun(chErr)
			}
		}
		valBatches := "2"
		if ds.ValidExamples == 0 {
			valBatches = "0"
		}
		loraArgs := []string{
			"-I", "-S", "-c", mlxNoSiteBootstrap, rt.SitePackages, "lora",
			"--model", resolvedModelDir,
			"--train",
			"--data", ds.DatasetDir,
			"--fine-tune-type", "lora",
			"--iters", fmt.Sprint(iters),
			"--batch-size", "1",
			"--num-layers", "8",
			"--max-seq-length", "512",
			"--val-batches", valBatches,
			"--grad-checkpoint",
			"--adapter-path", stagingDir,
			"--mask-prompt",
		}
		safeHome, _ := os.UserHomeDir()
		if strings.TrimSpace(safeHome) == "" {
			safeHome = s.Root
		}
		cmd, cmdErr := phiguard.Command(ctx, s.Root, rt.RealExecutable, loraArgs...)
		if cmdErr != nil {
			return failRun(cmdErr)
		}
		cmd.Dir = stagingDir
		cmd.Env = sanitizedMLXEnv(safeHome)
		outBytes, runErr := cmd.CombinedOutput()
		logStr := string(outBytes)
		if len(logStr) > 8192 {
			logStr = logStr[len(logStr)-8192:]
		}
		run.LogText = logStr
		if runErr != nil {
			return failRun(fmt.Errorf("mlx_lm lora failed: %w", runErr))
		}
		stInfo, stErr := os.Lstat(stagingDir)
		if stErr != nil || stInfo.Mode()&os.ModeSymlink != 0 || !stInfo.IsDir() {
			return failRun(errors.New("mlx_lora staging directory tampered or missing"))
		}
		entries, rErr := os.ReadDir(stagingDir)
		if rErr != nil {
			return failRun(fmt.Errorf("read mlx_lora staging artifacts: %w", rErr))
		}
		for _, ent := range entries {
			fp := filepath.Join(stagingDir, ent.Name())
			fInfo, lErr := os.Lstat(fp)
			if lErr != nil || fInfo.Mode()&os.ModeSymlink != 0 || !fInfo.Mode().IsRegular() {
				return failRun(fmt.Errorf("mlx_lora produced symlink or non-regular artifact %q", ent.Name()))
			}
			if runtime.GOOS != "windows" {
				if chErr := os.Chmod(fp, 0o600); chErr != nil {
					return failRun(fmt.Errorf("chmod 0600 %s: %w", ent.Name(), chErr))
				}
			}
		}
		for _, reqFile := range []string{"adapter_config.json", "adapters.safetensors"} {
			fInfo, lErr := os.Lstat(filepath.Join(stagingDir, reqFile))
			if lErr != nil || fInfo.Mode()&os.ModeSymlink != 0 || !fInfo.Mode().IsRegular() || fInfo.Size() <= 0 {
				return failRun(fmt.Errorf("mlx_lm lora completed without valid regular %s", reqFile))
			}
		}
		if runtime.GOOS != "windows" {
			if chErr := os.Chmod(stagingDir, 0o700); chErr != nil {
				return failRun(chErr)
			}
		}
		publishedDir := filepath.Join(adaptersParent, CleanName(run.ID))
		if _, pubErr := os.Lstat(publishedDir); !os.IsNotExist(pubErr) {
			return failRun(fmt.Errorf("published adapter directory %s already exists", publishedDir))
		}
		if renErr := phiguard.Rename(adaptersParent, filepath.Base(stagingDir), filepath.Base(publishedDir)); renErr != nil {
			return failRun(fmt.Errorf("publish mlx_lora adapter: %w", renErr))
		}
		cleanupStaging = false
		run.OutputModel = ""
		run.ArtifactPath = publishedDir

	case "llama_finetune":
		ggufPath := strings.TrimSpace(opts.GGUFPath)
		if !filepath.IsAbs(ggufPath) || strings.IndexByte(ggufPath, 0) >= 0 || strings.Contains(ggufPath, "..") {
			return failRun(errors.New("valid absolute non-symlink local .gguf path required for llama_finetune"))
		}
		lInfo, lErr := os.Lstat(ggufPath)
		if lErr != nil || lInfo.Mode()&os.ModeSymlink != 0 || !lInfo.Mode().IsRegular() || !strings.HasSuffix(strings.ToLower(ggufPath), ".gguf") {
			return failRun(errors.New("gguf_path must point to a direct non-symlink regular .gguf file"))
		}
		resolvedGGUF, symErr := filepath.EvalSymlinks(ggufPath)
		if symErr != nil {
			return failRun(fmt.Errorf("gguf_path invalid: %w", symErr))
		}
		info, sErr := os.Stat(resolvedGGUF)
		if sErr != nil || !info.Mode().IsRegular() || !strings.HasSuffix(strings.ToLower(resolvedGGUF), ".gguf") {
			return failRun(errors.New("gguf_path must resolve to an existing regular .gguf file"))
		}
		if _, err := s.ensurePrivateDir("roles", CleanName(role.ID)); err != nil {
			return failRun(err)
		}
		bin, bErr := exec.LookPath("llama-finetune")
		if bErr != nil {
			if _, stErr := os.Stat("/opt/homebrew/bin/llama-finetune"); stErr == nil {
				bin = "/opt/homebrew/bin/llama-finetune"
			} else {
				return failRun(errors.New("llama-finetune binary not found"))
			}
		}
		_, pairs := loadChatJSONLExamples(ds.TrainFile, 200)
		if len(pairs) == 0 {
			return failRun(errors.New("no training examples found for llama_finetune"))
		}
		var txtBuf strings.Builder
		for _, p := range pairs {
			fmt.Fprintf(&txtBuf, "<|user|>\n%s\n<|assistant|>\n%s\n\n", p[0], p[1])
		}
		txtPath := filepath.Join(ds.DatasetDir, "train.txt")
		if err := ensureNotSymlinkFile(txtPath); err != nil {
			return failRun(err)
		}
		if err := writeScreened(ds.DatasetDir, "train.txt", []byte(txtBuf.String())); err != nil {
			return failRun(err)
		}
		outGGUF := filepath.Join(ds.DatasetDir, "lora_out.gguf")
		if err := ensureNotSymlinkFile(outGGUF); err != nil {
			return failRun(err)
		}
		cmd, cmdErr := phiguard.Command(ctx, s.Root, bin, "-m", resolvedGGUF, "-f", txtPath, "-o", outGGUF, "--epochs", "1")
		if cmdErr != nil {
			return failRun(cmdErr)
		}
		var combined strings.Builder
		pipe, _ := cmd.StdoutPipe()
		cmd.Stderr = cmd.Stdout
		if sErr := cmd.Start(); sErr != nil {
			return failRun(sErr)
		}
		if pipe != nil {
			raw, _ := io.ReadAll(io.LimitReader(pipe, 16*1024))
			combined.Write(raw)
		}
		if wErr := cmd.Wait(); wErr != nil {
			run.LogText = combined.String()
			return failRun(fmt.Errorf("llama-finetune failed: %w", wErr))
		}
		run.OutputModel = ""
		run.ArtifactPath = outGGUF
		run.LogText = combined.String()

	default:
		return failRun(fmt.Errorf("unsupported fine-tune method %q", method))
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	run.Status = "completed"
	run.DurationMS = time.Since(started).Milliseconds()
	run.FinishedAt = nowStr
	saveFineTuneRun(ctx, db, run)

	recordFineTuneDone(ctx, db, role, run.BaseModel, nowStr)
	updatedRole, _, _ := s.GetBotRole(ctx, role.ID)
	return run, updatedRole, nil
}

// recordFineTuneDone marks role as fine-tuned from baseModel at now; only a shared build is visible to shared viewers.
func recordFineTuneDone(ctx context.Context, db *sql.DB, role BotRole, baseModel, now string) {
	shared := !OwnerView(ctx)
	set := "last_finetuned_at=?2, updated_at=?2"
	if shared {
		set += ", shared_last_finetuned_at=?2, shared_updated_at=?2"
	}
	if strings.TrimSpace(role.ActiveModel) == "" {
		set += ", base_model=?1, status='adapter_ready'"
		if shared {
			set += ", shared_base_model=?1, shared_status='adapter_ready'"
		}
	}
	_, _ = phiguard.Exec(ctx, db, `UPDATE gv_bot_roles SET `+set+` WHERE id=?3`, baseModel, now, role.ID)
}

func stripMLXThinkTags(s string) string {
	out := strings.TrimSpace(s)
	for {
		start := strings.Index(out, "<think>")
		if start < 0 {
			break
		}
		end := strings.Index(out[start:], "</think>")
		if end < 0 {
			out = strings.TrimSpace(out[:start])
			break
		}
		out = strings.TrimSpace(out[:start] + out[start+end+len("</think>"):])
	}
	if !strings.Contains(out, "<think>") {
		if idx := strings.Index(out, "</think>"); idx >= 0 {
			after := strings.TrimSpace(out[idx+len("</think>"):])
			if after != "" {
				out = after
			} else {
				out = strings.TrimSpace(out[:idx])
			}
		}
	}
	return strings.TrimSpace(out)
}

// CallMLXChat runs offline single-turn generation via isolated python3 -I -m mlx_lm generate with an optional verified PEFT LoRA adapter.
func (s *Store) CallMLXChat(ctx context.Context, roleID, modelDir, adapterDir, systemPrompt, userPrompt string, temperature float64) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	resolvedModelDir, err := s.validateTrustedMLXModelDir(modelDir)
	if err != nil {
		return "", err
	}
	var resolvedAdapterDir string
	if trimmedAd := strings.TrimSpace(adapterDir); trimmedAd != "" {
		resolvedAdapterDir, err = s.validateStoreOwnedMLXAdapterDir(roleID, trimmedAd)
		if err != nil {
			return "", err
		}
	}
	rt, rtErr := s.resolveTrustedMLXRuntime(ctx)
	if rtErr != nil {
		return "", rtErr
	}
	if temperature <= 0 {
		temperature = 0.25
	}
	args := []string{"-I", "-S", "-c", mlxNoSiteBootstrap, rt.SitePackages, "generate", "--model", resolvedModelDir}
	if resolvedAdapterDir != "" {
		args = append(args, "--adapter-path", resolvedAdapterDir)
	}
	if strings.TrimSpace(systemPrompt) != "" {
		args = append(args, "--system-prompt", systemPrompt)
	}
	args = append(args, "--prompt", "-", "--max-tokens", "256", "--temp", fmt.Sprintf("%.2f", temperature), "--verbose", "False")
	safeHome, _ := os.UserHomeDir()
	if strings.TrimSpace(safeHome) == "" {
		safeHome = s.Root
	}
	cmd, err := phiguard.Command(ctx, s.Root, rt.RealExecutable, args...)
	if err != nil {
		return "", err
	}
	cmd.Dir = s.Root
	cmd.Stdin = strings.NewReader(userPrompt)
	cmd.Env = sanitizedMLXEnv(safeHome)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := phiguard.Do([]string{systemPrompt, userPrompt}, func() error { return cmd.Run() }); errors.Is(err, phiguard.ErrBlocked) {
		return "", err
	} else if err != nil {
		errStr := strings.TrimSpace(stderr.String())
		if len(errStr) > 1024 {
			errStr = errStr[len(errStr)-1024:]
		}
		return "", fmt.Errorf("mlx_lm generate failed: %w (%s)", err, errStr)
	}
	return stripMLXThinkTags(stdout.String()), nil
}

// executableByUs reports whether obserpd's own user may execute the absolute path p. Mode bits
// alone pass a file such as 0641 owned by us, which only group and others may run.
func executableByUs(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	_, err := exec.LookPath(p)
	return err == nil
}
