// Package dynorm implements a Zero-DDL, RLS-safe Dynamic ORM engine for obserp.
// Custom models (x_*), typed fields, deterministic int64 satang computed formulas,
// state-machine workflows, Odoo-style domain search/read_group, and append-only audit
// logs persist either in memory (fixture/mobile) or PostgreSQL under Forced RLS.
package dynorm

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// MaxSafeSatang matches JS Number.MAX_SAFE_INTEGER used across obserp accounting/hospital modules.
	MaxSafeSatang int64 = 9007199254740991

	maxModels          = 64
	maxFieldsPerModel  = 64
	maxRecordsPerModel = 5000
	maxAuditEvents     = 2000
	maxMany2ManyRefs   = 50
)

var (
	ErrInvalid   = errors.New("dynorm: invalid input")
	ErrNotFound  = errors.New("dynorm: record not found")
	ErrConflict  = errors.New("dynorm: conflict")
	ErrForbidden = errors.New("dynorm: forbidden")
	ErrFull      = errors.New("dynorm: store capacity reached")

	// ErrTemplateNotFound is the answer for a starter template that does not exist or is not offered.
	ErrTemplateNotFound = fail(ErrNotFound, "template_not_found", "unknown Dynamic ORM template")
	// ErrModelNotFound is the answer for a model that does not exist or is hidden.
	ErrModelNotFound = fail(ErrNotFound, "model_not_found", "unknown Dynamic ORM model")
)

// Error pairs a machine-readable code with a safe fixed/structural message that
// never echoes sensitive user values.
type Error struct {
	Kind error
	Code string
	Msg  string
}

func (e *Error) Error() string { return e.Msg }
func (e *Error) Unwrap() error { return e.Kind }

func fail(kind error, code, msg string) error {
	return &Error{Kind: kind, Code: code, Msg: msg}
}

type FieldType string

const (
	FieldText      FieldType = "text"
	FieldInteger   FieldType = "integer"
	FieldSatang    FieldType = "satang"
	FieldBPS       FieldType = "bps"
	FieldBoolean   FieldType = "boolean"
	FieldDate      FieldType = "date"
	FieldDateTime  FieldType = "datetime"
	FieldSelection FieldType = "selection"
	FieldMany2One  FieldType = "many2one"
	FieldMany2Many FieldType = "many2many"
	FieldComputed  FieldType = "computed"
)

var ValidFieldTypes = []FieldType{
	FieldText,
	FieldInteger,
	FieldSatang,
	FieldBPS,
	FieldBoolean,
	FieldDate,
	FieldDateTime,
	FieldSelection,
	FieldMany2One,
	FieldMany2Many,
	FieldComputed,
}

var ValidModules = []string{"accounting", "supply", "ops", "hr", "hospital", "custom"}

var ValidCapabilities = []string{
	"record:write",
	"profit:view",
	"payment:verify",
	"inventory:manage",
	"settings:manage",
	"audit:view",
}

// ExtensibleTargets lists core ERP and Hospital anchor tables that x_* models can
// link to via target_ref without adding columns to static SQL tables at runtime.
var ExtensibleTargets = []string{
	"invoices",
	"clients",
	"purchase_orders",
	"fixed_assets",
	"hospital_his_events",
	"doctor_fees",
	"pharmacy_lots",
	"longstay_contracts",
	"cmms_work_orders",
}

var (
	modelKeyRe  = regexp.MustCompile(`^x_[a-z][a-z0-9_]{1,46}$`)
	fieldKeyRe  = regexp.MustCompile(`^[a-z][a-z0-9_]{1,47}$`)
	stateRe     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	recordIDRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{1,63}$`)
	targetRefRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:/#-]{0,63}$`)
)

var reservedFieldKeys = map[string]struct{}{
	"id":          {},
	"state":       {},
	"revision":    {},
	"target_ref":  {},
	"archived_at": {},
	"created_at":  {},
	"updated_at":  {},
	"created_by":  {},
	"updated_by":  {},
	"model_key":   {},
}

var blockedPHITokens = []string{
	"patient_name",
	"patient_id",
	"citizen_id",
	"national_id",
	"thai_id",
	"passport_no",
	"diagnosis",
	"icd10",
	"icd_10",
	"prescription",
	"dosage",
	"lab_result",
	"vital_sign",
	"blood_pressure",
	"clinical_note",
	"card_number",
	"cvv",
	"cvc",
	"expiry_mm_yy",
}

var blockedPHIExactKeys = map[string]struct{}{
	"hn":        {},
	"cid":       {},
	"pan":       {},
	"dob":       {},
	"allergies": {},
	"symptoms":  {},
}

// Model defines a metadata-driven entity (x_*), optional workflow states, and RBAC capabilities.
type Model struct {
	ModelKey      string              `json:"model_key"`
	LabelEN       string              `json:"label_en"`
	LabelTH       string              `json:"label_th"`
	Module        string              `json:"module"`
	ExtendsTarget string              `json:"extends_target,omitempty"`
	ZeroPHI       bool                `json:"zero_phi"`
	ReadCap       string              `json:"read_cap"`
	WriteCap      string              `json:"write_cap"`
	States        []string            `json:"states"`
	Transitions   map[string][]string `json:"transitions"`
	Revision      int64               `json:"revision"`
	ArchivedAt    *time.Time          `json:"archived_at,omitempty"`
	CreatedAt     time.Time           `json:"created_at"`
	UpdatedAt     time.Time           `json:"updated_at"`
}

// Field defines one typed attribute or computed int64 satang formula on a Model.
type Field struct {
	ModelKey     string   `json:"model_key"`
	FieldKey     string   `json:"field_key"`
	LabelEN      string   `json:"label_en"`
	LabelTH      string   `json:"label_th"`
	FieldType    FieldType `json:"field_type"`
	Required     bool     `json:"required"`
	UniqueInOrg  bool     `json:"unique_in_org"`
	Readonly     bool     `json:"readonly"`
	DefaultValue any      `json:"default_value,omitempty"`
	Options      []string `json:"options,omitempty"`
	TargetModel  string   `json:"target_model,omitempty"`
	Formula      string   `json:"formula,omitempty"`
	PrivacyClass string   `json:"privacy_class"`
	SortOrder    int      `json:"sort_order"`
	ArchivedAt   *time.Time `json:"archived_at,omitempty"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// ModelWithFields bundles a Model with its ordered fields and active record count.
type ModelWithFields struct {
	Model
	Fields      []Field `json:"fields"`
	RecordCount int     `json:"record_count"`
}

// Record holds one dynamic row inside an org-isolated Model.
type Record struct {
	ModelKey   string         `json:"model_key"`
	ID         string         `json:"id"`
	TargetRef  string         `json:"target_ref,omitempty"`
	State      string         `json:"state,omitempty"`
	Data       map[string]any `json:"data"`
	Computed   map[string]any `json:"computed,omitempty"`
	Revision   int64          `json:"revision"`
	CreatedBy  string         `json:"created_by"`
	UpdatedBy  string         `json:"updated_by"`
	ArchivedAt *time.Time     `json:"archived_at,omitempty"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
}

// AuditEvent is an append-only metadata or record lifecycle entry.
type AuditEvent struct {
	Seq         int64          `json:"seq"`
	Action      string         `json:"action"`
	ModelKey    string         `json:"model_key"`
	RecordID    string         `json:"record_id,omitempty"`
	ActorUserID string         `json:"actor_user_id"`
	Revision    int64          `json:"revision"`
	Summary     map[string]any `json:"summary,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
}

// ModelUpsert is the API/service payload to create or update a dynamic model definition.
type ModelUpsert struct {
	ModelKey         string              `json:"model_key"`
	LabelEN          string              `json:"label_en"`
	LabelTH          string              `json:"label_th"`
	Module           string              `json:"module"`
	ExtendsTarget    string              `json:"extends_target,omitempty"`
	ZeroPHI          *bool               `json:"zero_phi,omitempty"`
	ReadCap          string              `json:"read_cap,omitempty"`
	WriteCap         string              `json:"write_cap,omitempty"`
	States           []string            `json:"states,omitempty"`
	Transitions      map[string][]string `json:"transitions,omitempty"`
	ExpectedRevision int64               `json:"expected_revision,omitempty"`
}

// FieldUpsert creates, updates, or archives one field inside a model.
type FieldUpsert struct {
	ModelKey     string    `json:"model_key"`
	Action       string    `json:"action,omitempty"` // "upsert" (default) or "archive"
	FieldKey     string    `json:"field_key"`
	LabelEN      string    `json:"label_en,omitempty"`
	LabelTH      string    `json:"label_th,omitempty"`
	FieldType    FieldType `json:"field_type,omitempty"`
	Required     bool      `json:"required,omitempty"`
	UniqueInOrg  bool      `json:"unique_in_org,omitempty"`
	Readonly     bool      `json:"readonly,omitempty"`
	DefaultValue any       `json:"default_value,omitempty"`
	Options      []string  `json:"options,omitempty"`
	TargetModel  string    `json:"target_model,omitempty"`
	Formula      string    `json:"formula,omitempty"`
	PrivacyClass string    `json:"privacy_class,omitempty"`
	SortOrder    int       `json:"sort_order,omitempty"`
}

// RecordUpsert creates or updates a dynamic record with optional optimistic revision.
type RecordUpsert struct {
	ModelKey         string         `json:"model_key"`
	ID               string         `json:"id,omitempty"`
	TargetRef        string         `json:"target_ref,omitempty"`
	State            string         `json:"state,omitempty"`
	Data             map[string]any `json:"data"`
	ExpectedRevision int64          `json:"expected_revision,omitempty"`
}

func validateModelUpsert(req ModelUpsert) (Model, error) {
	key := strings.TrimSpace(req.ModelKey)
	if !modelKeyRe.MatchString(key) {
		return Model{}, fail(ErrInvalid, "invalid_model_key", "model_key must start with x_ and use 3-48 lowercase letters, digits, or underscores")
	}
	en := strings.TrimSpace(req.LabelEN)
	th := strings.TrimSpace(req.LabelTH)
	if th == "" {
		th = en
	}
	if en == "" || len([]rune(en)) > 120 || len([]rune(th)) > 120 {
		return Model{}, fail(ErrInvalid, "invalid_label", "label_en and label_th are required and at most 120 characters")
	}
	mod := strings.TrimSpace(req.Module)
	if mod == "" {
		mod = "custom"
	}
	if !slices.Contains(ValidModules, mod) {
		return Model{}, fail(ErrInvalid, "invalid_module", "module must be one of accounting, supply, ops, hr, hospital, custom")
	}
	target := strings.TrimSpace(req.ExtendsTarget)
	if target != "" && !slices.Contains(ExtensibleTargets, target) {
		return Model{}, fail(ErrInvalid, "invalid_extends_target", "extends_target is not an extensible core table")
	}
	zeroPHI := true
	if req.ZeroPHI != nil {
		zeroPHI = *req.ZeroPHI
	}
	if mod == "hospital" {
		zeroPHI = true
	}
	readCap := strings.TrimSpace(req.ReadCap)
	if readCap == "" {
		readCap = "record:write"
	}
	writeCap := strings.TrimSpace(req.WriteCap)
	if writeCap == "" {
		writeCap = "record:write"
	}
	if !slices.Contains(ValidCapabilities, readCap) || !slices.Contains(ValidCapabilities, writeCap) {
		return Model{}, fail(ErrInvalid, "invalid_capability", "read_cap and write_cap must be named capabilities")
	}
	states, err := normalizeStates(req.States)
	if err != nil {
		return Model{}, err
	}
	transitions, err := normalizeTransitions(states, req.Transitions)
	if err != nil {
		return Model{}, err
	}
	return Model{
		ModelKey:      key,
		LabelEN:       en,
		LabelTH:       th,
		Module:        mod,
		ExtendsTarget: target,
		ZeroPHI:       zeroPHI,
		ReadCap:       readCap,
		WriteCap:      writeCap,
		States:        states,
		Transitions:   transitions,
	}, nil
}

func normalizeStates(raw []string) ([]string, error) {
	if len(raw) > 24 {
		return nil, fail(ErrInvalid, "too_many_states", "workflow allows at most 24 states")
	}
	out := make([]string, 0, len(raw))
	seen := make(map[string]struct{}, len(raw))
	for _, s := range raw {
		trimmed := strings.TrimSpace(s)
		if !stateRe.MatchString(trimmed) {
			return nil, fail(ErrInvalid, "invalid_state", "workflow states must be lowercase snake_case")
		}
		if _, dup := seen[trimmed]; dup {
			continue
		}
		seen[trimmed] = struct{}{}
		out = append(out, trimmed)
	}
	return out, nil
}

func normalizeTransitions(states []string, raw map[string][]string) (map[string][]string, error) {
	stateSet := make(map[string]struct{}, len(states))
	for _, s := range states {
		stateSet[s] = struct{}{}
	}
	out := make(map[string][]string, len(raw))
	for from, targets := range raw {
		if _, ok := stateSet[from]; !ok {
			return nil, fail(ErrInvalid, "invalid_transition", "transition source state is not defined on model")
		}
		clean := make([]string, 0, len(targets))
		for _, to := range targets {
			if _, ok := stateSet[to]; !ok {
				return nil, fail(ErrInvalid, "invalid_transition", "transition target state is not defined on model")
			}
			if !slices.Contains(clean, to) {
				clean = append(clean, to)
			}
		}
		out[from] = clean
	}
	return out, nil
}

func containsBlockedPHIOrPAN(key, labelEN, labelTH string) bool {
	k := strings.ToLower(strings.TrimSpace(key))
	if _, hit := blockedPHIExactKeys[k]; hit {
		return true
	}
	joined := strings.ToLower(k + " " + labelEN + " " + labelTH)
	for _, tok := range blockedPHITokens {
		if strings.Contains(joined, tok) {
			return true
		}
	}
	return false
}

func validateFieldUpsert(model Model, req FieldUpsert, existingFields []Field) (Field, error) {
	key := strings.TrimSpace(req.FieldKey)
	if !fieldKeyRe.MatchString(key) {
		return Field{}, fail(ErrInvalid, "invalid_field_key", "field_key must be lowercase snake_case (2-48 chars)")
	}
	if _, reserved := reservedFieldKeys[key]; reserved {
		return Field{}, fail(ErrInvalid, "reserved_field_key", "field_key conflicts with reserved system attribute")
	}
	en := strings.TrimSpace(req.LabelEN)
	th := strings.TrimSpace(req.LabelTH)
	if th == "" {
		th = en
	}
	if en == "" || len([]rune(en)) > 120 || len([]rune(th)) > 120 {
		return Field{}, fail(ErrInvalid, "invalid_label", "label_en and label_th are required and at most 120 characters")
	}
	if model.ZeroPHI && containsBlockedPHIOrPAN(key, en, th) {
		return Field{}, fail(ErrInvalid, "zero_phi_guard", "patient identifiers, clinical notes, or payment card fields are forbidden in Zero-PHI/Zero-PAN models")
	}
	if !slices.Contains(ValidFieldTypes, req.FieldType) {
		return Field{}, fail(ErrInvalid, "invalid_field_type", "unsupported field_type")
	}
	priv := strings.TrimSpace(req.PrivacyClass)
	if priv == "" {
		priv = "internal"
	}
	if priv != "internal" && priv != "personal" && priv != "sensitive" {
		return Field{}, fail(ErrInvalid, "invalid_privacy_class", "privacy_class must be internal, personal, or sensitive")
	}

	var opts []string
	if req.FieldType == FieldSelection {
		for _, o := range req.Options {
			trimmed := strings.TrimSpace(o)
			if trimmed == "" || len(trimmed) > 80 {
				return Field{}, fail(ErrInvalid, "invalid_selection_option", "selection options must be non-empty up to 80 chars")
			}
			if !slices.Contains(opts, trimmed) {
				opts = append(opts, trimmed)
			}
		}
		if len(opts) == 0 {
			return Field{}, fail(ErrInvalid, "missing_selection_options", "selection field requires at least one option")
		}
	}

	targetModel := strings.TrimSpace(req.TargetModel)
	if req.FieldType == FieldMany2One || req.FieldType == FieldMany2Many {
		if !modelKeyRe.MatchString(targetModel) {
			return Field{}, fail(ErrInvalid, "invalid_target_model", "relation fields require a valid target_model (x_*)")
		}
	} else {
		targetModel = ""
	}

	formula := strings.TrimSpace(req.Formula)
	readonly := req.Readonly
	required := req.Required
	unique := req.UniqueInOrg
	if req.FieldType == FieldComputed {
		readonly = true
		required = false
		unique = false
		if formula == "" || len(formula) > 256 {
			return Field{}, fail(ErrInvalid, "invalid_formula", "computed field requires a non-empty formula <= 256 chars")
		}
	} else {
		formula = ""
	}

	f := Field{
		ModelKey:     model.ModelKey,
		FieldKey:     key,
		LabelEN:      en,
		LabelTH:      th,
		FieldType:    req.FieldType,
		Required:     required,
		UniqueInOrg:  unique,
		Readonly:     readonly,
		DefaultValue: req.DefaultValue,
		Options:      opts,
		TargetModel:  targetModel,
		Formula:      formula,
		PrivacyClass: priv,
		SortOrder:    req.SortOrder,
	}

	if f.FieldType == FieldComputed {
		merged := mergeFieldPreview(existingFields, f)
		if err := ValidateComputedDAG(merged); err != nil {
			return Field{}, err
		}
	}
	if f.DefaultValue != nil {
		if f.FieldType == FieldComputed || f.FieldType == FieldMany2One || f.FieldType == FieldMany2Many {
			return Field{}, fail(ErrInvalid, "invalid_default", "computed and relation fields cannot carry a static default")
		}
		norm, err := coerceScalarValue(f, f.DefaultValue)
		if err != nil {
			return Field{}, err
		}
		f.DefaultValue = norm
	}
	return f, nil
}

func mergeFieldPreview(existing []Field, next Field) []Field {
	out := make([]Field, 0, len(existing)+1)
	replaced := false
	for _, f := range existing {
		if f.FieldKey == next.FieldKey {
			out = append(out, next)
			replaced = true
			continue
		}
		out = append(out, f)
	}
	if !replaced {
		out = append(out, next)
	}
	return out
}

func coerceExactInt64(v any) (int64, error) {
	switch x := v.(type) {
	case int:
		return checkSafeInt64(int64(x))
	case int32:
		return int64(x), nil
	case int64:
		return checkSafeInt64(x)
	case json.Number:
		s := strings.TrimSpace(x.String())
		if strings.ContainsAny(s, ".eE") {
			return 0, fail(ErrInvalid, "float_forbidden", "decimal numbers are forbidden; use exact integer satang/bps")
		}
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return 0, fail(ErrInvalid, "invalid_integer", "invalid integer value")
		}
		return checkSafeInt64(n)
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || math.Trunc(x) != x {
			return 0, fail(ErrInvalid, "float_forbidden", "decimal numbers are forbidden; use exact integer satang/bps")
		}
		return checkSafeInt64(int64(x))
	default:
		return 0, fail(ErrInvalid, "invalid_integer", "expected exact integer value")
	}
}

func checkSafeInt64(n int64) (int64, error) {
	if n < -MaxSafeSatang || n > MaxSafeSatang {
		return 0, fail(ErrInvalid, "integer_out_of_range", "integer value exceeds safe satang bounds")
	}
	return n, nil
}

func coerceScalarValue(f Field, raw any) (any, error) {
	switch f.FieldType {
	case FieldText:
		s, ok := raw.(string)
		if !ok {
			return nil, fail(ErrInvalid, "invalid_text", fmt.Sprintf("field %s expects text", f.FieldKey))
		}
		if len([]rune(s)) > 2000 {
			return nil, fail(ErrInvalid, "text_too_long", fmt.Sprintf("field %s exceeds 2000 characters", f.FieldKey))
		}
		return s, nil
	case FieldInteger, FieldSatang:
		n, err := coerceExactInt64(raw)
		if err != nil {
			return nil, err
		}
		return n, nil
	case FieldBPS:
		n, err := coerceExactInt64(raw)
		if err != nil {
			return nil, err
		}
		if n < 0 || n > 10000 {
			return nil, fail(ErrInvalid, "invalid_bps", fmt.Sprintf("field %s bps must be between 0 and 10000", f.FieldKey))
		}
		return n, nil
	case FieldBoolean:
		b, ok := raw.(bool)
		if !ok {
			return nil, fail(ErrInvalid, "invalid_boolean", fmt.Sprintf("field %s expects boolean", f.FieldKey))
		}
		return b, nil
	case FieldDate:
		s, ok := raw.(string)
		if !ok {
			return nil, fail(ErrInvalid, "invalid_date", fmt.Sprintf("field %s expects YYYY-MM-DD", f.FieldKey))
		}
		s = strings.TrimSpace(s)
		if _, err := time.Parse(time.DateOnly, s); err != nil {
			return nil, fail(ErrInvalid, "invalid_date", fmt.Sprintf("field %s expects valid YYYY-MM-DD", f.FieldKey))
		}
		return s, nil
	case FieldDateTime:
		s, ok := raw.(string)
		if !ok {
			return nil, fail(ErrInvalid, "invalid_datetime", fmt.Sprintf("field %s expects RFC3339 timestamp", f.FieldKey))
		}
		s = strings.TrimSpace(s)
		if _, err := time.Parse(time.RFC3339, s); err != nil {
			return nil, fail(ErrInvalid, "invalid_datetime", fmt.Sprintf("field %s expects valid RFC3339 timestamp", f.FieldKey))
		}
		return s, nil
	case FieldSelection:
		s, ok := raw.(string)
		if !ok {
			return nil, fail(ErrInvalid, "invalid_selection", fmt.Sprintf("field %s expects string option", f.FieldKey))
		}
		if !slices.Contains(f.Options, s) {
			return nil, fail(ErrInvalid, "invalid_selection", fmt.Sprintf("field %s value is not in allowed options", f.FieldKey))
		}
		return s, nil
	case FieldMany2One:
		s, ok := raw.(string)
		if !ok {
			return nil, fail(ErrInvalid, "invalid_relation", fmt.Sprintf("field %s expects target record id", f.FieldKey))
		}
		s = strings.TrimSpace(s)
		if !recordIDRe.MatchString(s) {
			return nil, fail(ErrInvalid, "invalid_relation", fmt.Sprintf("field %s target id format is invalid", f.FieldKey))
		}
		return s, nil
	case FieldMany2Many:
		var rawIDs []string
		switch xs := raw.(type) {
		case []string:
			rawIDs = xs
		case []any:
			rawIDs = make([]string, 0, len(xs))
			for _, item := range xs {
				s, ok := item.(string)
				if !ok {
					return nil, fail(ErrInvalid, "invalid_relation", fmt.Sprintf("field %s expects array of record ids", f.FieldKey))
				}
				rawIDs = append(rawIDs, s)
			}
		default:
			return nil, fail(ErrInvalid, "invalid_relation", fmt.Sprintf("field %s expects array of record ids", f.FieldKey))
		}
		if len(rawIDs) > maxMany2ManyRefs {
			return nil, fail(ErrInvalid, "too_many_relations", fmt.Sprintf("field %s exceeds %d links", f.FieldKey, maxMany2ManyRefs))
		}
		clean := make([]string, 0, len(rawIDs))
		for _, id := range rawIDs {
			id = strings.TrimSpace(id)
			if !recordIDRe.MatchString(id) {
				return nil, fail(ErrInvalid, "invalid_relation", fmt.Sprintf("field %s target id format is invalid", f.FieldKey))
			}
			if !slices.Contains(clean, id) {
				clean = append(clean, id)
			}
		}
		return clean, nil
	default:
		return nil, fail(ErrInvalid, "invalid_field_type", "cannot supply scalar value for computed field")
	}
}

func resolveState(model Model, existing *Record, requested string) (string, error) {
	req := strings.TrimSpace(requested)
	if len(model.States) == 0 {
		if req != "" {
			return "", fail(ErrInvalid, "workflow_not_configured", "model has no workflow states")
		}
		return "", nil
	}
	if existing == nil {
		if req == "" {
			return model.States[0], nil
		}
		if !slices.Contains(model.States, req) {
			return "", fail(ErrInvalid, "invalid_state", "requested state is not defined on model")
		}
		return req, nil
	}
	cur := existing.State
	if cur == "" {
		cur = model.States[0]
	}
	if req == "" || req == cur {
		return cur, nil
	}
	if !slices.Contains(model.States, req) {
		return "", fail(ErrInvalid, "invalid_state", "requested state is not defined on model")
	}
	allowed := model.Transitions[cur]
	if !slices.Contains(allowed, req) {
		return "", fail(ErrInvalid, "invalid_state_transition", fmt.Sprintf("transition %s -> %s is not allowed", cur, req))
	}
	return req, nil
}
