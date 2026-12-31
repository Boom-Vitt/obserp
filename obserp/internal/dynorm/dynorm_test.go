package dynorm

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestMemoryStoreLifecycleValidationAndComputed(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	store, err := NewMemoryStore(false, now)
	if err != nil {
		t.Fatalf("NewMemoryStore: %v", err)
	}

	// Install Hospital Biomed template.
	mw, err := store.InstallTemplate(ctx, "hospital_biomed_calibration", "user-1", now)
	if err != nil {
		t.Fatalf("InstallTemplate: %v", err)
	}
	if mw.ModelKey != "x_biomed_calibration" || len(mw.Fields) != 8 || !mw.ZeroPHI {
		t.Fatalf("unexpected installed template model: %+v", mw)
	}

	// Refuse PHI / PAN fields on hospital Zero-PHI models.
	for _, blocked := range []FieldUpsert{
		{ModelKey: "x_biomed_calibration", FieldKey: "patient_name", LabelEN: "Patient Name", FieldType: FieldText},
		{ModelKey: "x_biomed_calibration", FieldKey: "hn", LabelEN: "HN", FieldType: FieldText},
		{ModelKey: "x_biomed_calibration", FieldKey: "card_number", LabelEN: "Card", FieldType: FieldText},
		{ModelKey: "x_biomed_calibration", FieldKey: "notes", LabelEN: "Diagnosis Summary", FieldType: FieldText},
	} {
		if _, err := store.UpsertField(ctx, blocked, "user-1", now); !errors.Is(err, ErrInvalid) {
			t.Fatalf("expected ErrInvalid for PHI/PAN field %+v, got %v", blocked, err)
		}
	}

	// Create valid record and verify server-evaluated computed satang (7% VAT half-up).
	rec1, err := store.UpsertRecord(ctx, RecordUpsert{
		ModelKey:  "x_biomed_calibration",
		ID:        "CAL-100",
		TargetRef: "FA-MRI-01",
		Data: map[string]any{
			"asset_code":      "FA-MRI-01",
			"department":      "RADIOLOGY",
			"next_cal_date":   "2026-12-30",
			"cal_cost_satang": json.Number("100001"), // 7% = 7000.07 -> 7000
		},
	}, "user-1", now)
	if err != nil {
		t.Fatalf("UpsertRecord: %v", err)
	}
	if rec1.State != "scheduled" || rec1.Computed["vat_satang"] != int64(7000) || rec1.Computed["total_satang"] != int64(107001) {
		t.Fatalf("unexpected record state/computed: %+v", rec1)
	}

	// Refuse float on satang field.
	if _, err := store.UpsertRecord(ctx, RecordUpsert{
		ModelKey: "x_biomed_calibration",
		ID:       "CAL-101",
		Data: map[string]any{
			"asset_code":      "FA-MRI-02",
			"department":      "ICU",
			"next_cal_date":   "2026-12-31",
			"cal_cost_satang": 10.5,
		},
	}, "user-1", now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid on float satang, got %v", err)
	}

	// Enforce unique_in_org constraint.
	if _, err := store.UpsertRecord(ctx, RecordUpsert{
		ModelKey: "x_biomed_calibration",
		ID:       "CAL-102",
		Data: map[string]any{
			"asset_code":    "FA-MRI-01",
			"department":    "ICU",
			"next_cal_date": "2026-12-31",
		},
	}, "user-1", now); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on duplicate unique field, got %v", err)
	}

	// Add second valid record in ICU.
	if _, err := store.UpsertRecord(ctx, RecordUpsert{
		ModelKey: "x_biomed_calibration",
		ID:       "CAL-103",
		Data: map[string]any{
			"asset_code":      "FA-ICU-09",
			"department":      "ICU",
			"next_cal_date":   "2026-12-28",
			"cal_cost_satang": int64(250000),
		},
	}, "user-1", now); err != nil {
		t.Fatalf("UpsertRecord CAL-103: %v", err)
	}

	// Optimistic revision check and invalid workflow transition refusal.
	if _, err := store.UpsertRecord(ctx, RecordUpsert{
		ModelKey:         "x_biomed_calibration",
		ID:               "CAL-100",
		ExpectedRevision: 99,
		Data:             map[string]any{"cert_no": "X"},
	}, "user-1", now); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on stale revision, got %v", err)
	}

	// Valid transition scheduled -> calibrated, invalid calibrated -> quarantined directly.
	rec1Upd, err := store.UpsertRecord(ctx, RecordUpsert{
		ModelKey:         "x_biomed_calibration",
		ID:               "CAL-100",
		State:            "calibrated",
		ExpectedRevision: 1,
		Data:             map[string]any{"cert_no": "CERT-99"},
	}, "user-2", now.Add(time.Minute))
	if err != nil || rec1Upd.Revision != 2 || rec1Upd.State != "calibrated" {
		t.Fatalf("expected calibrated rev 2, got %+v err=%v", rec1Upd, err)
	}
	if _, err := store.UpsertRecord(ctx, RecordUpsert{
		ModelKey: "x_biomed_calibration",
		ID:       "CAL-100",
		State:    "quarantined",
	}, "user-2", now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid on disallowed transition calibrated -> quarantined, got %v", err)
	}

	// Search domain (ilike + computed > + read_group pivot).
	sr, err := store.SearchRecords(ctx, SearchRequest{
		ModelKey: "x_biomed_calibration",
		Domain: []Predicate{
			{Field: "department", Op: "=", Value: "ICU"},
			{Field: "total_satang", Op: ">=", Value: int64(200000)},
		},
	})
	if err != nil || sr.Total != 1 || sr.Items[0].ID != "CAL-103" {
		t.Fatalf("unexpected domain search result: %+v err=%v", sr, err)
	}

	grp, err := store.GroupRecords(ctx, GroupRequest{
		ModelKey:  "x_biomed_calibration",
		GroupBy:   "department",
		AggFields: []string{"cal_cost_satang", "total_satang"},
	})
	if err != nil || grp.TotalCount != 2 || len(grp.Groups) != 2 || grp.Totals["total_satang"] != 107001+267500 {
		t.Fatalf("unexpected group result: %+v err=%v", grp, err)
	}

	// Archive record hides from default search & audit preserves history.
	if _, err := store.ArchiveRecord(ctx, "x_biomed_calibration", "CAL-103", "user-2", 1, now); err != nil {
		t.Fatalf("ArchiveRecord: %v", err)
	}
	srAfter, err := store.SearchRecords(ctx, SearchRequest{ModelKey: "x_biomed_calibration"})
	if err != nil || srAfter.Total != 1 {
		t.Fatalf("expected 1 active record after archive, got %+v err=%v", srAfter, err)
	}
	audit, err := store.ListAudit(ctx, "x_biomed_calibration", 20)
	if err != nil || len(audit) < 4 || audit[0].Action != "record_archive" {
		t.Fatalf("unexpected audit log: %+v err=%v", audit, err)
	}
}

func TestRelationsExpandAndFormulaDAGProtection(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	store, _ := NewMemoryStore(false, now)

	_, err := store.UpsertModel(ctx, ModelUpsert{
		ModelKey: "x_vendor_group", LabelEN: "Vendor Group", Module: "supply",
	}, "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = store.UpsertField(ctx, FieldUpsert{ModelKey: "x_vendor_group", FieldKey: "name", LabelEN: "Name", FieldType: FieldText, Required: true}, "u1", now)
	grpRec, err := store.UpsertRecord(ctx, RecordUpsert{
		ModelKey: "x_vendor_group", ID: "VG-1", Data: map[string]any{"name": "Biomed Tier A"},
	}, "u1", now)
	if err != nil {
		t.Fatal(err)
	}

	_, err = store.UpsertModel(ctx, ModelUpsert{
		ModelKey: "x_service_line", LabelEN: "Service Line", Module: "supply",
	}, "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.UpsertField(ctx, FieldUpsert{
		ModelKey: "x_service_line", FieldKey: "group_id", LabelEN: "Group", FieldType: FieldMany2One, TargetModel: "x_vendor_group", Required: true,
	}, "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.UpsertField(ctx, FieldUpsert{ModelKey: "x_service_line", FieldKey: "base_satang", LabelEN: "Base", FieldType: FieldSatang}, "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.UpsertField(ctx, FieldUpsert{ModelKey: "x_service_line", FieldKey: "fee_satang", LabelEN: "Fee", FieldType: FieldComputed, Formula: "min(bps(base_satang, 500), 50000)"}, "u1", now)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.UpsertField(ctx, FieldUpsert{ModelKey: "x_service_line", FieldKey: "net_satang", LabelEN: "Net", FieldType: FieldComputed, Formula: "base_satang + fee_satang"}, "u1", now)
	if err != nil {
		t.Fatal(err)
	}

	// Refuse cyclic dependency.
	if _, err := store.UpsertField(ctx, FieldUpsert{
		ModelKey: "x_service_line", FieldKey: "fee_satang", LabelEN: "Fee", FieldType: FieldComputed, Formula: "net_satang + 1",
	}, "u1", now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid on cycle, got %v", err)
	}
	// Refuse archiving field used by computed formula.
	if _, err := store.ArchiveField(ctx, "x_service_line", "base_satang", "u1", now); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict archiving referenced field, got %v", err)
	}
	// Refuse dangling relation target.
	if _, err := store.UpsertRecord(ctx, RecordUpsert{
		ModelKey: "x_service_line", ID: "SL-BAD", Data: map[string]any{"group_id": "VG-MISSING"},
	}, "u1", now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid on missing FK target, got %v", err)
	}

	slRec, err := store.UpsertRecord(ctx, RecordUpsert{
		ModelKey: "x_service_line", ID: "SL-1", Data: map[string]any{"group_id": grpRec.ID, "base_satang": int64(2000000)},
	}, "u1", now)
	if err != nil || slRec.Computed["fee_satang"] != int64(50000) || slRec.Computed["net_satang"] != int64(2050000) {
		t.Fatalf("unexpected relation/computed record: %+v err=%v", slRec, err)
	}

	res, err := store.SearchRecords(ctx, SearchRequest{ModelKey: "x_service_line", Expand: true})
	if err != nil || res.Expanded["x_vendor_group"][grpRec.ID].Data["name"] != "Biomed Tier A" {
		t.Fatalf("expected expanded relation record, got %+v err=%v", res, err)
	}
}
