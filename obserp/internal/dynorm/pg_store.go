package dynorm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore persists Dynamic ORM models, fields, records, and append-only audit logs in
// PostgreSQL using Forced Row Level Security and the locked boombignose_app role.
type PGStore struct {
	pool *pgxpool.Pool
	org  string
	mu   sync.Mutex
}

// OpenPGStore initializes a tenant-scoped PGStore, optionally seeding starter templates once
// for a newly created workspace when demo is true.
func OpenPGStore(ctx context.Context, pool *pgxpool.Pool, orgID string, demo bool, now time.Time) (*PGStore, error) {
	if pool == nil || strings.TrimSpace(orgID) == "" {
		return nil, fail(ErrInvalid, "invalid_pg_store", "PGStore requires pool and organization id")
	}
	s := &PGStore{pool: pool, org: orgID}
	if demo {
		var hasModels bool
		err := s.tx(ctx, pgx.ReadOnly, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `select exists(select 1 from public.orm_models where organization_id = $1)`, s.org).Scan(&hasModels)
		})
		if err != nil {
			return nil, err
		}
		if !hasModels {
			for _, def := range starterTemplates() {
				if _, err := s.InstallTemplate(ctx, def.meta.ID, "system:demo", now); err != nil {
					return nil, err
				}
				for _, rec := range def.sample {
					if _, err := s.UpsertRecord(ctx, rec, "system:demo", now); err != nil {
						return nil, err
					}
				}
			}
		}
	}
	return s, nil
}

func (s *PGStore) Persistence() string { return "postgres" }

func (s *PGStore) tx(ctx context.Context, mode pgx.TxAccessMode, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{AccessMode: mode}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select set_config('role', 'boombignose_app', true), set_config('app.organization_id', $1, true)`, s.org); err != nil {
			return err
		}
		return fn(tx)
	})
}

func (s *PGStore) lockOrgTx(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtext('dynorm:' || $1))`, s.org)
	return err
}

func (s *PGStore) appendAuditTx(ctx context.Context, tx pgx.Tx, action, modelKey, recordID, actor string, rev int64, summary map[string]any, now time.Time) error {
	var seq int64
	if err := tx.QueryRow(ctx, `select coalesce(max(seq), 0) + 1 from private.orm_audit_events where organization_id = $1`, s.org).Scan(&seq); err != nil {
		return err
	}
	sumJSON, err := marshalJSONOrEmptyObj(summary)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `insert into private.orm_audit_events (organization_id, seq, action, model_key, record_id, actor_user_id, revision, summary, created_at)
		values ($1, $2, $3, $4, nullif($5, ''), $6, $7, $8, $9)`,
		s.org, seq, action, modelKey, recordID, actor, rev, sumJSON, now)
	return err
}

func (s *PGStore) ListModels(ctx context.Context) ([]ModelWithFields, error) {
	var models []Model
	fieldsByModel := make(map[string][]Field)
	counts := make(map[string]int)

	err := s.tx(ctx, pgx.ReadOnly, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select model_key, label_en, label_th, module, coalesce(extends_target,''), zero_phi, read_cap, write_cap, states, transitions, revision, archived_at, created_at, updated_at
			from public.orm_models where organization_id = $1 and archived_at is null order by model_key`, s.org)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			m, sErr := scanModel(rows)
			if sErr != nil {
				return sErr
			}
			models = append(models, m)
		}
		if err := rows.Err(); err != nil {
			return err
		}

		fRows, err := tx.Query(ctx, `select model_key, field_key, label_en, label_th, field_type, required, unique_in_org, readonly, default_value, options, coalesce(target_model,''), coalesce(formula,''), privacy_class, sort_order, archived_at, created_at, updated_at
			from public.orm_fields where organization_id = $1 order by model_key, sort_order, field_key`, s.org)
		if err != nil {
			return err
		}
		defer fRows.Close()
		for fRows.Next() {
			f, fErr := scanField(fRows)
			if fErr != nil {
				return fErr
			}
			fieldsByModel[f.ModelKey] = append(fieldsByModel[f.ModelKey], f)
		}
		if err := fRows.Err(); err != nil {
			return err
		}

		cRows, err := tx.Query(ctx, `select model_key, count(*)::int from public.orm_records where organization_id = $1 and archived_at is null group by model_key`, s.org)
		if err != nil {
			return err
		}
		defer cRows.Close()
		for cRows.Next() {
			var mk string
			var cnt int
			if cErr := cRows.Scan(&mk, &cnt); cErr != nil {
				return cErr
			}
			counts[mk] = cnt
		}
		return cRows.Err()
	})
	if err != nil {
		return nil, err
	}

	out := make([]ModelWithFields, 0, len(models))
	for _, m := range models {
		fl := fieldsByModel[m.ModelKey]
		sortFields(fl)
		out = append(out, ModelWithFields{Model: m, Fields: fl, RecordCount: counts[m.ModelKey]})
	}
	return out, nil
}

func (s *PGStore) GetModel(ctx context.Context, modelKey string) (ModelWithFields, error) {
	key := strings.TrimSpace(modelKey)
	var out ModelWithFields
	err := s.tx(ctx, pgx.ReadOnly, func(tx pgx.Tx) error {
		var err error
		out, err = s.getModelTx(ctx, tx, key)
		return err
	})
	return out, err
}

func (s *PGStore) getModelTx(ctx context.Context, tx pgx.Tx, key string) (ModelWithFields, error) {
	row := tx.QueryRow(ctx, `select model_key, label_en, label_th, module, coalesce(extends_target,''), zero_phi, read_cap, write_cap, states, transitions, revision, archived_at, created_at, updated_at
		from public.orm_models where organization_id = $1 and model_key = $2 and archived_at is null`, s.org, key)
	m, err := scanModel(row)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ModelWithFields{}, fail(ErrNotFound, "model_not_found", "dynamic model not found")
		}
		return ModelWithFields{}, err
	}
	fl, err := s.loadFieldsTx(ctx, tx, key)
	if err != nil {
		return ModelWithFields{}, err
	}
	var count int
	if err := tx.QueryRow(ctx, `select count(*)::int from public.orm_records where organization_id = $1 and model_key = $2 and archived_at is null`, s.org, key).Scan(&count); err != nil {
		return ModelWithFields{}, err
	}
	return ModelWithFields{Model: m, Fields: fl, RecordCount: count}, nil
}

func (s *PGStore) loadFieldsTx(ctx context.Context, tx pgx.Tx, modelKey string) ([]Field, error) {
	rows, err := tx.Query(ctx, `select model_key, field_key, label_en, label_th, field_type, required, unique_in_org, readonly, default_value, options, coalesce(target_model,''), coalesce(formula,''), privacy_class, sort_order, archived_at, created_at, updated_at
		from public.orm_fields where organization_id = $1 and model_key = $2 order by sort_order, field_key`, s.org, modelKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Field
	for rows.Next() {
		f, fErr := scanField(rows)
		if fErr != nil {
			return nil, fErr
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *PGStore) UpsertModel(ctx context.Context, req ModelUpsert, actorUserID string, now time.Time) (ModelWithFields, error) {
	parsed, err := validateModelUpsert(req)
	if err != nil {
		return ModelWithFields{}, err
	}
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out ModelWithFields
	err = s.tx(ctx, pgx.ReadWrite, func(tx pgx.Tx) error {
		if lErr := s.lockOrgTx(ctx, tx); lErr != nil {
			return lErr
		}
		if err := s.upsertModelTx(ctx, tx, parsed, req.ExpectedRevision, actorUserID, now, true); err != nil {
			return err
		}
		var gErr error
		out, gErr = s.getModelTx(ctx, tx, parsed.ModelKey)
		return gErr
	})
	return out, err
}

func (s *PGStore) upsertModelTx(ctx context.Context, tx pgx.Tx, parsed Model, expectedRev int64, actor string, now time.Time, writeAudit bool) error {
	var curRev int64
	var curMod string
	err := tx.QueryRow(ctx, `select revision, module from public.orm_models where organization_id = $1 and model_key = $2`, s.org, parsed.ModelKey).Scan(&curRev, &curMod)
	isNew := errors.Is(err, pgx.ErrNoRows)
	if err != nil && !isNew {
		return err
	}
	if isNew {
		var cnt int
		if err := tx.QueryRow(ctx, `select count(*)::int from public.orm_models where organization_id = $1`, s.org).Scan(&cnt); err != nil {
			return err
		}
		if cnt >= maxModels {
			return fail(ErrFull, "models_limit", "maximum custom models reached for workspace")
		}
		parsed.Revision = 1
	} else {
		if expectedRev > 0 && expectedRev != curRev {
			return fail(ErrConflict, "revision_conflict", "model definition changed in another session")
		}
		if curMod == "hospital" {
			parsed.ZeroPHI = true
		}
		parsed.Revision = curRev + 1
	}

	statesJSON, _ := json.Marshal(emptySliceIfNil(parsed.States))
	transJSON, _ := marshalJSONOrEmptyObj(parsed.Transitions)
	if isNew {
		_, err = tx.Exec(ctx, `insert into public.orm_models
			(organization_id, model_key, label_en, label_th, module, extends_target, zero_phi, read_cap, write_cap, states, transitions, revision, created_at, updated_at)
			values ($1, $2, $3, $4, $5, nullif($6, ''), $7, $8, $9, $10, $11, 1, $12, $12)`,
			s.org, parsed.ModelKey, parsed.LabelEN, parsed.LabelTH, parsed.Module, parsed.ExtendsTarget, parsed.ZeroPHI, parsed.ReadCap, parsed.WriteCap, statesJSON, transJSON, now)
	} else {
		_, err = tx.Exec(ctx, `update public.orm_models
			set label_en=$3, label_th=$4, module=$5, extends_target=nullif($6,''), zero_phi=$7, read_cap=$8, write_cap=$9, states=$10, transitions=$11, revision=$12, archived_at=null, updated_at=$13
			where organization_id=$1 and model_key=$2`,
			s.org, parsed.ModelKey, parsed.LabelEN, parsed.LabelTH, parsed.Module, parsed.ExtendsTarget, parsed.ZeroPHI, parsed.ReadCap, parsed.WriteCap, statesJSON, transJSON, parsed.Revision, now)
	}
	if err != nil {
		return mapPGError(err)
	}
	if writeAudit {
		return s.appendAuditTx(ctx, tx, "model_upsert", parsed.ModelKey, "", actor, parsed.Revision, map[string]any{"module": parsed.Module}, now)
	}
	return nil
}

func (s *PGStore) UpsertField(ctx context.Context, req FieldUpsert, actorUserID string, now time.Time) (ModelWithFields, error) {
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out ModelWithFields
	err := s.tx(ctx, pgx.ReadWrite, func(tx pgx.Tx) error {
		if err := s.lockOrgTx(ctx, tx); err != nil {
			return err
		}
		if err := s.upsertFieldTx(ctx, tx, req, actorUserID, now, true); err != nil {
			return err
		}
		var gErr error
		out, gErr = s.getModelTx(ctx, tx, strings.TrimSpace(req.ModelKey))
		return gErr
	})
	return out, err
}

func (s *PGStore) upsertFieldTx(ctx context.Context, tx pgx.Tx, req FieldUpsert, actor string, now time.Time, writeAudit bool) error {
	key := strings.TrimSpace(req.ModelKey)
	mw, err := s.getModelTx(ctx, tx, key)
	if err != nil {
		return err
	}
	parsed, err := validateFieldUpsert(mw.Model, req, mw.Fields)
	if err != nil {
		return err
	}
	if parsed.TargetModel != "" && parsed.TargetModel != key {
		var ok bool
		if err := tx.QueryRow(ctx, `select exists(select 1 from public.orm_models where organization_id=$1 and model_key=$2 and archived_at is null)`, s.org, parsed.TargetModel).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return fail(ErrNotFound, "target_model_not_found", "relation target_model does not exist")
		}
	}
	exists := false
	for _, f := range mw.Fields {
		if f.FieldKey == parsed.FieldKey {
			exists = true
			break
		}
	}
	if !exists && len(mw.Fields) >= maxFieldsPerModel {
		return fail(ErrFull, "fields_limit", "maximum fields reached for model")
	}
	var defJSON []byte
	if parsed.DefaultValue != nil {
		defJSON, _ = json.Marshal(parsed.DefaultValue)
	}
	optsJSON, _ := json.Marshal(emptySliceIfNil(parsed.Options))
	_, err = tx.Exec(ctx, `insert into public.orm_fields
		(organization_id, model_key, field_key, label_en, label_th, field_type, required, unique_in_org, readonly, default_value, options, target_model, formula, privacy_class, sort_order, archived_at, created_at, updated_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, nullif($12,''), nullif($13,''), $14, $15, null, $16, $16)
		on conflict (organization_id, model_key, field_key) do update set
		label_en=excluded.label_en, label_th=excluded.label_th, field_type=excluded.field_type,
		required=excluded.required, unique_in_org=excluded.unique_in_org, readonly=excluded.readonly,
		default_value=excluded.default_value, options=excluded.options, target_model=excluded.target_model,
		formula=excluded.formula, privacy_class=excluded.privacy_class, sort_order=excluded.sort_order,
		archived_at=null, updated_at=excluded.updated_at`,
		s.org, key, parsed.FieldKey, parsed.LabelEN, parsed.LabelTH, string(parsed.FieldType),
		parsed.Required, parsed.UniqueInOrg, parsed.Readonly, defJSON, optsJSON,
		parsed.TargetModel, parsed.Formula, parsed.PrivacyClass, parsed.SortOrder, now)
	if err != nil {
		return mapPGError(err)
	}
	if parsed.FieldType == FieldComputed {
		updatedFields, err := s.loadFieldsTx(ctx, tx, key)
		if err != nil {
			return err
		}
		recs, err := s.loadRecordsTx(ctx, tx, key)
		if err != nil {
			return err
		}
		for _, rec := range recs {
			if comp, cErr := EvaluateComputedFields(updatedFields, rec.Data); cErr == nil {
				cJSON, _ := marshalJSONOrEmptyObj(comp)
				if _, uErr := tx.Exec(ctx, `update public.orm_records set computed=$4 where organization_id=$1 and model_key=$2 and id=$3`,
					s.org, key, rec.ID, cJSON); uErr != nil {
					return uErr
				}
			}
		}
	}
	if writeAudit {
		return s.appendAuditTx(ctx, tx, "field_upsert", key, "", actor, mw.Revision, map[string]any{"field_key": parsed.FieldKey, "field_type": parsed.FieldType}, now)
	}
	return nil
}

func (s *PGStore) ArchiveField(ctx context.Context, modelKey, fieldKey, actorUserID string, now time.Time) (ModelWithFields, error) {
	key := strings.TrimSpace(modelKey)
	fk := strings.TrimSpace(fieldKey)
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out ModelWithFields
	err := s.tx(ctx, pgx.ReadWrite, func(tx pgx.Tx) error {
		if err := s.lockOrgTx(ctx, tx); err != nil {
			return err
		}
		mw, err := s.getModelTx(ctx, tx, key)
		if err != nil {
			return err
		}
		found := false
		preview := make([]Field, 0, len(mw.Fields))
		for _, f := range mw.Fields {
			cp := cloneField(f)
			if f.FieldKey == fk {
				found = true
				cp.ArchivedAt = &now
			}
			preview = append(preview, cp)
		}
		if !found {
			return fail(ErrNotFound, "field_not_found", "field not found on model")
		}
		if err := ValidateComputedDAG(preview); err != nil {
			return fail(ErrConflict, "field_referenced_by_formula", "archive dependent computed fields first")
		}
		if _, err := tx.Exec(ctx, `update public.orm_fields set archived_at=$4, updated_at=$4 where organization_id=$1 and model_key=$2 and field_key=$3`,
			s.org, key, fk, now); err != nil {
			return err
		}
		if err := s.appendAuditTx(ctx, tx, "field_archive", key, "", actorUserID, mw.Revision, map[string]any{"field_key": fk}, now); err != nil {
			return err
		}
		out, err = s.getModelTx(ctx, tx, key)
		return err
	})
	return out, err
}

func (s *PGStore) InstallTemplate(ctx context.Context, templateID, actorUserID string, now time.Time) (ModelWithFields, error) {
	def, ok := findTemplate(strings.TrimSpace(templateID))
	if !ok {
		return ModelWithFields{}, ErrTemplateNotFound
	}
	parsedModel, err := validateModelUpsert(def.model)
	if err != nil {
		return ModelWithFields{}, err
	}
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out ModelWithFields
	err = s.tx(ctx, pgx.ReadWrite, func(tx pgx.Tx) error {
		if err := s.lockOrgTx(ctx, tx); err != nil {
			return err
		}
		if err := s.upsertModelTx(ctx, tx, parsedModel, 0, actorUserID, now, false); err != nil {
			return err
		}
		for _, f := range def.fields {
			if err := s.upsertFieldTx(ctx, tx, f, actorUserID, now, false); err != nil {
				return err
			}
		}
		mw, err := s.getModelTx(ctx, tx, def.model.ModelKey)
		if err != nil {
			return err
		}
		if err := s.appendAuditTx(ctx, tx, "template_install", def.model.ModelKey, "", actorUserID, mw.Revision, map[string]any{"template_id": def.meta.ID}, now); err != nil {
			return err
		}
		out = mw
		return nil
	})
	return out, err
}

func (s *PGStore) loadRecordsTx(ctx context.Context, tx pgx.Tx, modelKey string) ([]Record, error) {
	rows, err := tx.Query(ctx, `select model_key, id, coalesce(target_ref,''), coalesce(state,''), data, computed, revision, created_by, updated_by, archived_at, created_at, updated_at
		from public.orm_records where organization_id=$1 and model_key=$2`, s.org, modelKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Record
	for rows.Next() {
		r, rErr := scanRecord(rows)
		if rErr != nil {
			return nil, rErr
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *PGStore) SearchRecords(ctx context.Context, req SearchRequest) (SearchResult, error) {
	key := strings.TrimSpace(req.ModelKey)
	var res SearchResult
	err := s.tx(ctx, pgx.ReadOnly, func(tx pgx.Tx) error {
		mw, err := s.getModelTx(ctx, tx, key)
		if err != nil {
			return err
		}
		rawRecs, err := s.loadRecordsTx(ctx, tx, key)
		if err != nil {
			return err
		}
		items, total, hasMore, err := filterAndSortRecords(rawRecs, mw.Fields, req)
		if err != nil {
			return err
		}
		res = SearchResult{ModelKey: key, Items: items, Total: total, HasMore: hasMore}
		if req.Expand && len(items) > 0 {
			res.Expanded = expandRelations(mw.Fields, items, func(targetModel string) map[string]Record {
				tRecs, tErr := s.loadRecordsTx(ctx, tx, targetModel)
				if tErr != nil {
					return nil
				}
				m := make(map[string]Record, len(tRecs))
				for _, r := range tRecs {
					if r.ArchivedAt == nil {
						m[r.ID] = r
					}
				}
				return m
			})
		}
		return nil
	})
	return res, err
}

func (s *PGStore) GroupRecords(ctx context.Context, req GroupRequest) (GroupResult, error) {
	key := strings.TrimSpace(req.ModelKey)
	var res GroupResult
	err := s.tx(ctx, pgx.ReadOnly, func(tx pgx.Tx) error {
		mw, err := s.getModelTx(ctx, tx, key)
		if err != nil {
			return err
		}
		rawRecs, err := s.loadRecordsTx(ctx, tx, key)
		if err != nil {
			return err
		}
		res, err = groupRecordsSlice(rawRecs, mw.Fields, req)
		return err
	})
	return res, err
}

func (s *PGStore) UpsertRecord(ctx context.Context, req RecordUpsert, actorUserID string, now time.Time) (Record, error) {
	key := strings.TrimSpace(req.ModelKey)
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out Record
	err := s.tx(ctx, pgx.ReadWrite, func(tx pgx.Tx) error {
		if err := s.lockOrgTx(ctx, tx); err != nil {
			return err
		}
		mw, err := s.getModelTx(ctx, tx, key)
		if err != nil {
			return err
		}
		recID := strings.TrimSpace(req.ID)
		var existing *Record
		if recID == "" {
			recID = generateRecordID()
		} else {
			if !recordIDRe.MatchString(recID) {
				return fail(ErrInvalid, "invalid_record_id", "invalid record id format")
			}
			row := tx.QueryRow(ctx, `select model_key, id, coalesce(target_ref,''), coalesce(state,''), data, computed, revision, created_by, updated_by, archived_at, created_at, updated_at
				from public.orm_records where organization_id=$1 and model_key=$2 and id=$3`, s.org, key, recID)
			found, rErr := scanRecord(row)
			if rErr == nil {
				existing = &found
			} else if !errors.Is(rErr, pgx.ErrNoRows) {
				return rErr
			}
		}
		if existing == nil && mw.RecordCount >= maxRecordsPerModel {
			return fail(ErrFull, "records_limit", "maximum records reached for model")
		}

		allCurRecs, err := s.loadRecordsTx(ctx, tx, key)
		if err != nil {
			return err
		}
		next, err := prepareRecordUpsert(mw.Model, mw.Fields, existing, recID, req, actorUserID, now, func(targetModel, id string) bool {
			var ok bool
			_ = tx.QueryRow(ctx, `select exists(select 1 from public.orm_records where organization_id=$1 and model_key=$2 and id=$3 and archived_at is null)`, s.org, targetModel, id).Scan(&ok)
			return ok
		}, func(fieldKey string, val any, selfID string) bool {
			for _, other := range allCurRecs {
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
			return err
		}

		dataJSON, _ := marshalJSONOrEmptyObj(next.Data)
		compJSON, _ := marshalJSONOrEmptyObj(next.Computed)
		if existing == nil {
			_, err = tx.Exec(ctx, `insert into public.orm_records
				(organization_id, model_key, id, target_ref, state, data, computed, revision, created_by, updated_by, created_at, updated_at)
				values ($1, $2, $3, nullif($4,''), nullif($5,''), $6, $7, 1, $8, $9, $10, $10)`,
				s.org, key, next.ID, next.TargetRef, next.State, dataJSON, compJSON, next.CreatedBy, next.UpdatedBy, now)
		} else {
			tag, uErr := tx.Exec(ctx, `update public.orm_records
				set target_ref=nullif($4,''), state=nullif($5,''), data=$6, computed=$7, revision=revision+1, updated_by=$8, archived_at=null, updated_at=$9
				where organization_id=$1 and model_key=$2 and id=$3 and revision=$10`,
				s.org, key, next.ID, next.TargetRef, next.State, dataJSON, compJSON, next.UpdatedBy, now, existing.Revision)
			if uErr != nil {
				return mapPGError(uErr)
			}
			if tag.RowsAffected() != 1 {
				return fail(ErrConflict, "revision_conflict", "record changed in another session")
			}
		}
		if err != nil {
			return mapPGError(err)
		}
		action := "record_create"
		if existing != nil {
			action = "record_update"
		}
		if err := s.appendAuditTx(ctx, tx, action, key, next.ID, next.UpdatedBy, next.Revision, map[string]any{"state": next.State}, now); err != nil {
			return err
		}
		out = next
		return nil
	})
	return out, err
}

func (s *PGStore) ArchiveRecord(ctx context.Context, modelKey, id, actorUserID string, expectedRevision int64, now time.Time) (Record, error) {
	key := strings.TrimSpace(modelKey)
	recID := strings.TrimSpace(id)
	now = now.UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out Record
	err := s.tx(ctx, pgx.ReadWrite, func(tx pgx.Tx) error {
		if err := s.lockOrgTx(ctx, tx); err != nil {
			return err
		}
		row := tx.QueryRow(ctx, `select model_key, id, coalesce(target_ref,''), coalesce(state,''), data, computed, revision, created_by, updated_by, archived_at, created_at, updated_at
			from public.orm_records where organization_id=$1 and model_key=$2 and id=$3 and archived_at is null`, s.org, key, recID)
		found, err := scanRecord(row)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return fail(ErrNotFound, "record_not_found", "record not found")
			}
			return err
		}
		if expectedRevision > 0 && expectedRevision != found.Revision {
			return fail(ErrConflict, "revision_conflict", "record changed in another session")
		}
		tag, err := tx.Exec(ctx, `update public.orm_records set archived_at=$4, revision=revision+1, updated_by=$5, updated_at=$4
			where organization_id=$1 and model_key=$2 and id=$3 and revision=$6`,
			s.org, key, recID, now, actorUserID, found.Revision)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fail(ErrConflict, "revision_conflict", "record changed in another session")
		}
		found.ArchivedAt = &now
		found.Revision++
		found.UpdatedBy = actorUserID
		found.UpdatedAt = now
		if err := s.appendAuditTx(ctx, tx, "record_archive", key, recID, actorUserID, found.Revision, nil, now); err != nil {
			return err
		}
		out = found
		return nil
	})
	return out, err
}

func (s *PGStore) ListAudit(ctx context.Context, modelKey string, limit int, skip ...string) ([]AuditEvent, error) {
	filter := strings.TrimSpace(modelKey)
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var out []AuditEvent
	err := s.tx(ctx, pgx.ReadOnly, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `select seq, action, model_key, coalesce(record_id,''), actor_user_id, revision, summary, created_at
			from private.orm_audit_events where organization_id=$1 and ($2 = '' or model_key=$2)
			and model_key <> all(coalesce($4::text[], '{}')) order by seq desc limit $3`,
			s.org, filter, limit, skip)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var ev AuditEvent
			var sumRaw []byte
			if err := rows.Scan(&ev.Seq, &ev.Action, &ev.ModelKey, &ev.RecordID, &ev.ActorUserID, &ev.Revision, &sumRaw, &ev.CreatedAt); err != nil {
				return err
			}
			ev.Summary, _ = decodeJSONMapExact(sumRaw)
			out = append(out, ev)
		}
		return rows.Err()
	})
	return out, err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanModel(row rowScanner) (Model, error) {
	var m Model
	var statesRaw, transRaw []byte
	if err := row.Scan(
		&m.ModelKey, &m.LabelEN, &m.LabelTH, &m.Module, &m.ExtendsTarget, &m.ZeroPHI,
		&m.ReadCap, &m.WriteCap, &statesRaw, &transRaw, &m.Revision, &m.ArchivedAt, &m.CreatedAt, &m.UpdatedAt,
	); err != nil {
		return Model{}, err
	}
	_ = json.Unmarshal(statesRaw, &m.States)
	_ = json.Unmarshal(transRaw, &m.Transitions)
	if m.States == nil {
		m.States = []string{}
	}
	if m.Transitions == nil {
		m.Transitions = map[string][]string{}
	}
	return m, nil
}

func scanField(row rowScanner) (Field, error) {
	var f Field
	var ft string
	var defRaw, optsRaw []byte
	if err := row.Scan(
		&f.ModelKey, &f.FieldKey, &f.LabelEN, &f.LabelTH, &ft,
		&f.Required, &f.UniqueInOrg, &f.Readonly, &defRaw, &optsRaw,
		&f.TargetModel, &f.Formula, &f.PrivacyClass, &f.SortOrder, &f.ArchivedAt, &f.CreatedAt, &f.UpdatedAt,
	); err != nil {
		return Field{}, err
	}
	f.FieldType = FieldType(ft)
	_ = json.Unmarshal(optsRaw, &f.Options)
	if len(defRaw) > 0 && string(defRaw) != "null" {
		dec := json.NewDecoder(bytes.NewReader(defRaw))
		dec.UseNumber()
		_ = dec.Decode(&f.DefaultValue)
	}
	return f, nil
}

func scanRecord(row rowScanner) (Record, error) {
	var r Record
	var dataRaw, compRaw []byte
	if err := row.Scan(
		&r.ModelKey, &r.ID, &r.TargetRef, &r.State, &dataRaw, &compRaw,
		&r.Revision, &r.CreatedBy, &r.UpdatedBy, &r.ArchivedAt, &r.CreatedAt, &r.UpdatedAt,
	); err != nil {
		return Record{}, err
	}
	var err error
	r.Data, err = decodeJSONMapExact(dataRaw)
	if err != nil {
		return Record{}, err
	}
	r.Computed, err = decodeJSONMapExact(compRaw)
	if err != nil {
		return Record{}, err
	}
	return r, nil
}

func decodeJSONMapExact(raw []byte) (map[string]any, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	out := make(map[string]any)
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	for k, v := range out {
		if num, ok := v.(json.Number); ok {
			if n, err := coerceExactInt64(num); err == nil {
				out[k] = n
			}
		}
	}
	return out, nil
}

func marshalJSONOrEmptyObj(v any) ([]byte, error) {
	if v == nil {
		return []byte("{}"), nil
	}
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return []byte("{}"), err
	}
	return b, nil
}

func emptySliceIfNil[T any](in []T) []T {
	if in == nil {
		return []T{}
	}
	return in
}

func mapPGError(err error) error {
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	switch pgErr.Code {
	case "23505":
		return fail(ErrConflict, "unique_violation", "duplicate record or key")
	case "42501":
		return fail(ErrForbidden, "rls_forbidden", "database row-level security refused operation")
	case "23514", "23503":
		return fail(ErrInvalid, "constraint_violation", "database constraint refused invalid metadata or reference")
	default:
		return err
	}
}

var _ Backend = (*PGStore)(nil)
var _ Backend = (*MemoryStore)(nil)
