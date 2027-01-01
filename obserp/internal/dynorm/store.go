package dynorm

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Backend defines the common persistence contract shared by MemoryStore (fixture/mobile)
// and PGStore (Forced-RLS PostgreSQL).
type Backend interface {
	Persistence() string
	ListModels(ctx context.Context) ([]ModelWithFields, error)
	GetModel(ctx context.Context, modelKey string) (ModelWithFields, error)
	UpsertModel(ctx context.Context, req ModelUpsert, actorUserID string, now time.Time) (ModelWithFields, error)
	UpsertField(ctx context.Context, req FieldUpsert, actorUserID string, now time.Time) (ModelWithFields, error)
	ArchiveField(ctx context.Context, modelKey, fieldKey, actorUserID string, now time.Time) (ModelWithFields, error)
	InstallTemplate(ctx context.Context, templateID, actorUserID string, now time.Time) (ModelWithFields, error)
	SearchRecords(ctx context.Context, req SearchRequest) (SearchResult, error)
	GroupRecords(ctx context.Context, req GroupRequest) (GroupResult, error)
	UpsertRecord(ctx context.Context, req RecordUpsert, actorUserID string, now time.Time) (Record, error)
	ArchiveRecord(ctx context.Context, modelKey, id, actorUserID string, expectedRevision int64, now time.Time) (Record, error)
	// ListAudit returns the newest events first, of one model or, without a modelKey, of every model but those in
	// skip. Skipped events do not use up the limit.
	ListAudit(ctx context.Context, modelKey string, limit int, skip ...string) ([]AuditEvent, error)
}

// MemoryStore implements Backend in-memory with strict org bounds for fixture and offline tests.
type MemoryStore struct {
	mu      sync.RWMutex
	models  map[string]*Model
	fields  map[string]map[string]*Field
	records map[string]map[string]*Record
	audit   []AuditEvent
	nextSeq int64
}

func NewMemoryStore(seedDemo bool, now time.Time) (*MemoryStore, error) {
	s := &MemoryStore{
		models:  make(map[string]*Model),
		fields:  make(map[string]map[string]*Field),
		records: make(map[string]map[string]*Record),
	}
	if seedDemo {
		for _, def := range starterTemplates() {
			if _, err := s.InstallTemplate(context.Background(), def.meta.ID, "system:demo", now); err != nil {
				return nil, err
			}
			for _, rec := range def.sample {
				if _, err := s.UpsertRecord(context.Background(), rec, "system:demo", now); err != nil {
					return nil, err
				}
			}
		}
	}
	return s, nil
}

func (s *MemoryStore) Persistence() string { return "memory" }

func (s *MemoryStore) ListModels(_ context.Context) ([]ModelWithFields, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]ModelWithFields, 0, len(s.models))
	for key, m := range s.models {
		if m.ArchivedAt != nil {
			continue
		}
		out = append(out, s.bundleModelLocked(key))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ModelKey < out[j].ModelKey })
	return out, nil
}

func (s *MemoryStore) GetModel(_ context.Context, modelKey string) (ModelWithFields, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.models[strings.TrimSpace(modelKey)]
	if !ok || m.ArchivedAt != nil {
		return ModelWithFields{}, fail(ErrNotFound, "model_not_found", "dynamic model not found")
	}
	return s.bundleModelLocked(m.ModelKey), nil
}

func (s *MemoryStore) bundleModelLocked(modelKey string) ModelWithFields {
	m := cloneModel(*s.models[modelKey])
	var fl []Field
	for _, f := range s.fields[modelKey] {
		fl = append(fl, cloneField(*f))
	}
	sortFields(fl)
	count := 0
	for _, r := range s.records[modelKey] {
		if r.ArchivedAt == nil {
			count++
		}
	}
	return ModelWithFields{Model: m, Fields: fl, RecordCount: count}
}

func (s *MemoryStore) UpsertModel(_ context.Context, req ModelUpsert, actorUserID string, now time.Time) (ModelWithFields, error) {
	parsed, err := validateModelUpsert(req)
	if err != nil {
		return ModelWithFields{}, err
	}
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	existing := s.models[parsed.ModelKey]
	if existing == nil {
		if len(s.models) >= maxModels {
			return ModelWithFields{}, fail(ErrFull, "models_limit", "maximum custom models reached for workspace")
		}
		parsed.Revision = 1
		parsed.CreatedAt = now
		parsed.UpdatedAt = now
		mCopy := cloneModel(parsed)
		s.models[parsed.ModelKey] = &mCopy
		s.fields[parsed.ModelKey] = make(map[string]*Field)
		s.records[parsed.ModelKey] = make(map[string]*Record)
	} else {
		if req.ExpectedRevision > 0 && req.ExpectedRevision != existing.Revision {
			return ModelWithFields{}, fail(ErrConflict, "revision_conflict", "model definition changed in another session")
		}
		if existing.Module == "hospital" {
			parsed.ZeroPHI = true
		}
		parsed.Revision = existing.Revision + 1
		parsed.CreatedAt = existing.CreatedAt
		parsed.UpdatedAt = now
		mCopy := cloneModel(parsed)
		s.models[parsed.ModelKey] = &mCopy
	}
	s.appendAuditLocked("model_upsert", parsed.ModelKey, "", actorUserID, parsed.Revision, map[string]any{"module": parsed.Module}, now)
	return s.bundleModelLocked(parsed.ModelKey), nil
}

func (s *MemoryStore) UpsertField(_ context.Context, req FieldUpsert, actorUserID string, now time.Time) (ModelWithFields, error) {
	key := strings.TrimSpace(req.ModelKey)
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.models[key]
	if m == nil || m.ArchivedAt != nil {
		return ModelWithFields{}, fail(ErrNotFound, "model_not_found", "dynamic model not found")
	}
	curFields := mapToFieldSlice(s.fields[key])
	parsed, err := validateFieldUpsert(*m, req, curFields)
	if err != nil {
		return ModelWithFields{}, err
	}
	if parsed.TargetModel != "" && parsed.TargetModel != key {
		tm := s.models[parsed.TargetModel]
		if tm == nil || tm.ArchivedAt != nil {
			return ModelWithFields{}, fail(ErrNotFound, "target_model_not_found", "relation target_model does not exist")
		}
	}
	fMap := s.fields[key]
	if existing := fMap[parsed.FieldKey]; existing == nil {
		if len(fMap) >= maxFieldsPerModel {
			return ModelWithFields{}, fail(ErrFull, "fields_limit", "maximum fields reached for model")
		}
		parsed.CreatedAt = now
		parsed.UpdatedAt = now
	} else {
		parsed.CreatedAt = existing.CreatedAt
		parsed.UpdatedAt = now
	}
	fCopy := cloneField(parsed)
	fMap[parsed.FieldKey] = &fCopy
	if parsed.FieldType == FieldComputed {
		allFields := mapToFieldSlice(fMap)
		for _, rec := range s.records[key] {
			if comp, cErr := EvaluateComputedFields(allFields, rec.Data); cErr == nil {
				rec.Computed = comp
			}
		}
	}
	s.appendAuditLocked("field_upsert", key, "", actorUserID, m.Revision, map[string]any{"field_key": parsed.FieldKey, "field_type": parsed.FieldType}, now)
	return s.bundleModelLocked(key), nil
}

func (s *MemoryStore) ArchiveField(_ context.Context, modelKey, fieldKey, actorUserID string, now time.Time) (ModelWithFields, error) {
	key := strings.TrimSpace(modelKey)
	fk := strings.TrimSpace(fieldKey)
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.models[key]
	if m == nil || m.ArchivedAt != nil {
		return ModelWithFields{}, fail(ErrNotFound, "model_not_found", "dynamic model not found")
	}
	f := s.fields[key][fk]
	if f == nil {
		return ModelWithFields{}, fail(ErrNotFound, "field_not_found", "field not found on model")
	}
	preview := make([]Field, 0, len(s.fields[key]))
	for k, item := range s.fields[key] {
		cp := cloneField(*item)
		if k == fk {
			cp.ArchivedAt = &now
		}
		preview = append(preview, cp)
	}
	if err := ValidateComputedDAG(preview); err != nil {
		return ModelWithFields{}, fail(ErrConflict, "field_referenced_by_formula", "archive dependent computed fields first")
	}
	f.ArchivedAt = &now
	f.UpdatedAt = now
	s.appendAuditLocked("field_archive", key, "", actorUserID, m.Revision, map[string]any{"field_key": fk}, now)
	return s.bundleModelLocked(key), nil
}

func (s *MemoryStore) InstallTemplate(ctx context.Context, templateID, actorUserID string, now time.Time) (ModelWithFields, error) {
	def, ok := findTemplate(strings.TrimSpace(templateID))
	if !ok {
		return ModelWithFields{}, ErrTemplateNotFound
	}
	if _, err := s.UpsertModel(ctx, def.model, actorUserID, now); err != nil {
		return ModelWithFields{}, err
	}
	var res ModelWithFields
	for _, f := range def.fields {
		var err error
		res, err = s.UpsertField(ctx, f, actorUserID, now)
		if err != nil {
			return ModelWithFields{}, err
		}
	}
	s.mu.Lock()
	s.appendAuditLocked("template_install", def.model.ModelKey, "", actorUserID, res.Revision, map[string]any{"template_id": def.meta.ID}, now.UTC())
	s.mu.Unlock()
	return res, nil
}

func (s *MemoryStore) SearchRecords(_ context.Context, req SearchRequest) (SearchResult, error) {
	key := strings.TrimSpace(req.ModelKey)
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := s.models[key]
	if m == nil || m.ArchivedAt != nil {
		return SearchResult{}, fail(ErrNotFound, "model_not_found", "dynamic model not found")
	}
	fields := mapToFieldSlice(s.fields[key])
	rawRecs := make([]Record, 0, len(s.records[key]))
	for _, r := range s.records[key] {
		rawRecs = append(rawRecs, cloneRecord(*r))
	}
	items, total, hasMore, err := filterAndSortRecords(rawRecs, fields, req)
	if err != nil {
		return SearchResult{}, err
	}
	res := SearchResult{ModelKey: key, Items: items, Total: total, HasMore: hasMore}
	if req.Expand && len(items) > 0 {
		res.Expanded = expandRelations(fields, items, func(targetModel string) map[string]Record {
			out := make(map[string]Record)
			for id, r := range s.records[targetModel] {
				if r.ArchivedAt == nil {
					out[id] = cloneRecord(*r)
				}
			}
			return out
		})
	}
	return res, nil
}

func (s *MemoryStore) GroupRecords(_ context.Context, req GroupRequest) (GroupResult, error) {
	key := strings.TrimSpace(req.ModelKey)
	s.mu.RLock()
	defer s.mu.RUnlock()
	m := s.models[key]
	if m == nil || m.ArchivedAt != nil {
		return GroupResult{}, fail(ErrNotFound, "model_not_found", "dynamic model not found")
	}
	fields := mapToFieldSlice(s.fields[key])
	rawRecs := make([]Record, 0, len(s.records[key]))
	for _, r := range s.records[key] {
		rawRecs = append(rawRecs, cloneRecord(*r))
	}
	return groupRecordsSlice(rawRecs, fields, req)
}

func (s *MemoryStore) UpsertRecord(_ context.Context, req RecordUpsert, actorUserID string, now time.Time) (Record, error) {
	key := strings.TrimSpace(req.ModelKey)
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.models[key]
	if m == nil || m.ArchivedAt != nil {
		return Record{}, fail(ErrNotFound, "model_not_found", "dynamic model not found")
	}
	fields := mapToFieldSlice(s.fields[key])
	recID := strings.TrimSpace(req.ID)
	var existing *Record
	if recID == "" {
		recID = generateRecordID()
	} else {
		if !recordIDRe.MatchString(recID) {
			return Record{}, fail(ErrInvalid, "invalid_record_id", "invalid record id format")
		}
		existing = s.records[key][recID]
	}
	if existing == nil && len(s.records[key]) >= maxRecordsPerModel {
		return Record{}, fail(ErrFull, "records_limit", "maximum records reached for model")
	}

	next, err := prepareRecordUpsert(*m, fields, existing, recID, req, actorUserID, now, func(targetModel, id string) bool {
		if target := s.records[targetModel][id]; target != nil && target.ArchivedAt == nil {
			return true
		}
		return false
	}, func(fieldKey string, val any, selfID string) bool {
		for _, other := range s.records[key] {
			if other.ArchivedAt != nil || other.ID == selfID {
				continue
			}
			if ov, ok := other.Data[fieldKey]; ok && valuesEqual(ov, val) {
				return true
			}
		}
		return false
	})
	if err != nil {
		return Record{}, err
	}
	rCopy := cloneRecord(next)
	s.records[key][next.ID] = &rCopy
	action := "record_create"
	if existing != nil {
		action = "record_update"
	}
	s.appendAuditLocked(action, key, next.ID, actorUserID, next.Revision, map[string]any{"state": next.State}, now)
	return cloneRecord(next), nil
}

func (s *MemoryStore) ArchiveRecord(_ context.Context, modelKey, id, actorUserID string, expectedRevision int64, now time.Time) (Record, error) {
	key := strings.TrimSpace(modelKey)
	recID := strings.TrimSpace(id)
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.models[key]
	if m == nil || m.ArchivedAt != nil {
		return Record{}, fail(ErrNotFound, "model_not_found", "dynamic model not found")
	}
	existing := s.records[key][recID]
	if existing == nil || existing.ArchivedAt != nil {
		return Record{}, fail(ErrNotFound, "record_not_found", "record not found")
	}
	if expectedRevision > 0 && expectedRevision != existing.Revision {
		return Record{}, fail(ErrConflict, "revision_conflict", "record changed in another session")
	}
	cp := cloneRecord(*existing)
	cp.ArchivedAt = &now
	cp.Revision++
	cp.UpdatedBy = actorUserID
	cp.UpdatedAt = now
	s.records[key][recID] = &cp
	s.appendAuditLocked("record_archive", key, recID, actorUserID, cp.Revision, nil, now)
	return cloneRecord(cp), nil
}

func (s *MemoryStore) ListAudit(_ context.Context, modelKey string, limit int, skip ...string) ([]AuditEvent, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	filter := strings.TrimSpace(modelKey)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	out := make([]AuditEvent, 0, min(limit, len(s.audit)))
	for i := len(s.audit) - 1; i >= 0 && len(out) < limit; i-- {
		ev := s.audit[i]
		if (filter != "" && ev.ModelKey != filter) || slices.Contains(skip, ev.ModelKey) {
			continue
		}
		out = append(out, ev)
	}
	return out, nil
}

func (s *MemoryStore) appendAuditLocked(action, modelKey, recordID, actor string, rev int64, summary map[string]any, now time.Time) {
	s.nextSeq++
	if len(s.audit) >= maxAuditEvents {
		s.audit = s.audit[1:]
	}
	s.audit = append(s.audit, AuditEvent{
		Seq:         s.nextSeq,
		Action:      action,
		ModelKey:    modelKey,
		RecordID:    recordID,
		ActorUserID: actor,
		Revision:    rev,
		Summary:     summary,
		CreatedAt:   now,
	})
}

// Shared validation, relation resolution, uniqueness, state machine, and computed
// field evaluation used identically by MemoryStore and PGStore.
func prepareRecordUpsert(
	model Model,
	fields []Field,
	existing *Record,
	recID string,
	req RecordUpsert,
	actorUserID string,
	now time.Time,
	existsInModel func(targetModel, id string) bool,
	duplicateUnique func(fieldKey string, val any, selfID string) bool,
) (Record, error) {
	if existing != nil && req.ExpectedRevision > 0 && req.ExpectedRevision != existing.Revision {
		return Record{}, fail(ErrConflict, "revision_conflict", "record changed in another session")
	}
	if strings.TrimSpace(actorUserID) == "" {
		actorUserID = "system"
	}

	targetRef := strings.TrimSpace(req.TargetRef)
	if existing != nil && req.TargetRef == "" {
		targetRef = existing.TargetRef
	}
	if targetRef != "" && !targetRefRe.MatchString(targetRef) {
		return Record{}, fail(ErrInvalid, "invalid_target_ref", "invalid target_ref format")
	}

	nextState, err := resolveState(model, existing, req.State)
	if err != nil {
		return Record{}, err
	}

	fieldMap := make(map[string]Field, len(fields))
	for _, f := range fields {
		if f.ArchivedAt == nil {
			fieldMap[f.FieldKey] = f
		}
	}

	mergedData := make(map[string]any)
	if existing != nil {
		for k, v := range existing.Data {
			mergedData[k] = v
		}
	} else {
		for _, f := range fieldMap {
			if f.DefaultValue != nil {
				mergedData[f.FieldKey] = f.DefaultValue
			}
		}
	}

	for rawKey, rawVal := range req.Data {
		f, ok := fieldMap[rawKey]
		if !ok {
			return Record{}, fail(ErrInvalid, "unknown_field", fmt.Sprintf("unknown field %s", rawKey))
		}
		if f.FieldType == FieldComputed {
			continue // computed fields are always server-derived
		}
		if existing != nil && f.Readonly {
			oldVal, hadOld := existing.Data[rawKey]
			if hadOld && !valuesEqual(oldVal, rawVal) {
				return Record{}, fail(ErrInvalid, "readonly_field", fmt.Sprintf("field %s is read-only after creation", rawKey))
			}
		}
		if rawVal == nil {
			delete(mergedData, rawKey)
			continue
		}
		coerced, cErr := coerceScalarValue(f, rawVal)
		if cErr != nil {
			return Record{}, cErr
		}
		if f.FieldType == FieldMany2One {
			tid := coerced.(string)
			if !existsInModel(f.TargetModel, tid) {
				return Record{}, fail(ErrInvalid, "broken_relation", fmt.Sprintf("related %s record %s not found", f.TargetModel, tid))
			}
		} else if f.FieldType == FieldMany2Many {
			for _, tid := range coerced.([]string) {
				if !existsInModel(f.TargetModel, tid) {
					return Record{}, fail(ErrInvalid, "broken_relation", fmt.Sprintf("related %s record %s not found", f.TargetModel, tid))
				}
			}
		}
		mergedData[rawKey] = coerced
	}

	for _, f := range fieldMap {
		if f.FieldType == FieldComputed {
			continue
		}
		val, present := mergedData[f.FieldKey]
		emptyStr := false
		if s, ok := val.(string); ok && strings.TrimSpace(s) == "" {
			emptyStr = true
		}
		if f.Required && (!present || val == nil || emptyStr) {
			return Record{}, fail(ErrInvalid, "missing_required_field", fmt.Sprintf("field %s is required", f.FieldKey))
		}
		if f.UniqueInOrg && present && val != nil && !emptyStr {
			if duplicateUnique(f.FieldKey, val, recID) {
				return Record{}, fail(ErrConflict, "unique_violation", fmt.Sprintf("duplicate value for unique field %s", f.FieldKey))
			}
		}
	}

	computed, err := EvaluateComputedFields(fields, mergedData)
	if err != nil {
		return Record{}, err
	}

	rev := int64(1)
	createdAt := now
	createdBy := actorUserID
	if existing != nil {
		rev = existing.Revision + 1
		createdAt = existing.CreatedAt
		createdBy = existing.CreatedBy
	}
	return Record{
		ModelKey:  model.ModelKey,
		ID:        recID,
		TargetRef: targetRef,
		State:     nextState,
		Data:      mergedData,
		Computed:  computed,
		Revision:  rev,
		CreatedBy: createdBy,
		UpdatedBy: actorUserID,
		CreatedAt: createdAt,
		UpdatedAt: now,
	}, nil
}

func expandRelations(fields []Field, items []Record, fetchModel func(string) map[string]Record) map[string]map[string]Record {
	needed := make(map[string]map[string]struct{})
	for _, f := range fields {
		if f.ArchivedAt != nil || (f.FieldType != FieldMany2One && f.FieldType != FieldMany2Many) {
			continue
		}
		for _, item := range items {
			raw, ok := item.Data[f.FieldKey]
			if !ok || raw == nil {
				continue
			}
			if needed[f.TargetModel] == nil {
				needed[f.TargetModel] = make(map[string]struct{})
			}
			switch v := raw.(type) {
			case string:
				if v != "" {
					needed[f.TargetModel][v] = struct{}{}
				}
			default:
				for _, id := range toStringSlice(v) {
					if id != "" {
						needed[f.TargetModel][id] = struct{}{}
					}
				}
			}
		}
	}
	if len(needed) == 0 {
		return nil
	}
	expanded := make(map[string]map[string]Record, len(needed))
	for targetModel, ids := range needed {
		all := fetchModel(targetModel)
		subset := make(map[string]Record, len(ids))
		for id := range ids {
			if rec, ok := all[id]; ok {
				subset[id] = rec
			}
		}
		if len(subset) > 0 {
			expanded[targetModel] = subset
		}
	}
	if len(expanded) == 0 {
		return nil
	}
	return expanded
}

func valuesEqual(a, b any) bool {
	if an, errA := coerceExactInt64(a); errA == nil {
		if bn, errB := coerceExactInt64(b); errB == nil {
			return an == bn
		}
		return false
	}
	as := toStringSlice(a)
	bs := toStringSlice(b)
	if as != nil || bs != nil {
		return slices.Equal(as, bs)
	}
	return fmt.Sprintf("%v", a) == fmt.Sprintf("%v", b)
}

func generateRecordID() string {
	var buf [6]byte
	_, _ = rand.Read(buf[:])
	return "REC-" + strings.ToUpper(hex.EncodeToString(buf[:]))
}

func mapToFieldSlice(m map[string]*Field) []Field {
	out := make([]Field, 0, len(m))
	for _, f := range m {
		out = append(out, cloneField(*f))
	}
	sortFields(out)
	return out
}

func sortFields(fl []Field) {
	sort.Slice(fl, func(i, j int) bool {
		if fl[i].SortOrder != fl[j].SortOrder {
			return fl[i].SortOrder < fl[j].SortOrder
		}
		return fl[i].FieldKey < fl[j].FieldKey
	})
}

func cloneModel(m Model) Model {
	m.States = slices.Clone(m.States)
	tr := make(map[string][]string, len(m.Transitions))
	for k, v := range m.Transitions {
		tr[k] = slices.Clone(v)
	}
	m.Transitions = tr
	return m
}

func cloneField(f Field) Field {
	f.Options = slices.Clone(f.Options)
	return f
}

func cloneRecord(r Record) Record {
	data := make(map[string]any, len(r.Data))
	for k, v := range r.Data {
		if sl := toStringSlice(v); sl != nil {
			data[k] = slices.Clone(sl)
		} else {
			data[k] = v
		}
	}
	comp := make(map[string]any, len(r.Computed))
	for k, v := range r.Computed {
		comp[k] = v
	}
	r.Data = data
	r.Computed = comp
	return r
}
