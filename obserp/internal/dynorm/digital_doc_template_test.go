package dynorm

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDigitalDocumentTemplateInstallAndFullTextPersistence(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

	var found *TemplateMeta
	for _, meta := range Templates() {
		if meta.ID == "enterprise_digital_document" {
			m := meta
			found = &m
			break
		}
	}
	if found == nil {
		t.Fatalf("expected enterprise_digital_document template in Templates()")
	}
	if found.ModelKey != "x_digital_document" || found.FieldCount != 10 {
		t.Fatalf("unexpected template meta: %+v", *found)
	}
	if found.Module == "hospital" {
		t.Fatalf("expected general-enterprise module, got %q", found.Module)
	}

	store, err := NewMemoryStore(false, now)
	if err != nil {
		t.Fatalf("NewMemoryStore: %v", err)
	}
	mw, err := store.InstallTemplate(ctx, "enterprise_digital_document", "user-1", now)
	if err != nil {
		t.Fatalf("InstallTemplate: %v", err)
	}
	if mw.ModelKey != "x_digital_document" || len(mw.Fields) != 10 {
		t.Fatalf("unexpected installed model: key=%s fields=%d", mw.ModelKey, len(mw.Fields))
	}

	gotFields := make(map[string]FieldType, len(mw.Fields))
	for _, f := range mw.Fields {
		gotFields[f.FieldKey] = f.FieldType
	}
	expectedKeys := []string{
		"title",
		"document_type",
		"document_date",
		"reference_no",
		"counterparty",
		"full_text",
		"extracted_fields_json",
		"source_ocr_id",
		"tags",
		"confidence",
	}
	for _, key := range expectedKeys {
		if _, ok := gotFields[key]; !ok {
			t.Fatalf("missing expected field %q on x_digital_document", key)
		}
	}

	longText := strings.Repeat("เอกสารใบแจ้งหนี้และรายละเอียดสินค้าบริการสำหรับธุรกิจทั่วไป 1234567890 ", 16)
	if len([]rune(longText)) <= 500 {
		t.Fatalf("test fixture must exceed 500 chars, got %d", len([]rune(longText)))
	}
	fieldsJSON := `{"vendor":"บริษัท ทดสอบ จำกัด","documentNumber":"INV-2026-0099","totalSatang":150000}`

	rec, err := store.UpsertRecord(ctx, RecordUpsert{
		ModelKey: "x_digital_document",
		State:    "draft",
		Data: map[string]any{
			"title":                 "ใบแจ้งหนี้ INV-2026-0099",
			"document_type":         "accounting",
			"document_date":         "2026-12-13",
			"reference_no":          "INV-2026-0099",
			"counterparty":          "บริษัท ทดสอบ จำกัด",
			"full_text":             longText,
			"extracted_fields_json": fieldsJSON,
			"source_ocr_id":         "scan-abc-123",
			"tags":                  "accounting, invoice",
			"confidence":            int64(9250),
		},
	}, "user-1", now)
	if err != nil {
		t.Fatalf("UpsertRecord: %v", err)
	}
	if rec.ID == "" {
		t.Fatalf("expected generated record ID")
	}

	res, err := store.SearchRecords(ctx, SearchRequest{
		ModelKey: "x_digital_document",
		Domain: []Predicate{
			{Field: "full_text", Op: "ilike", Value: "รายละเอียดสินค้าบริการ"},
		},
	})
	if err != nil {
		t.Fatalf("SearchRecords: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("expected 1 matching record, got %d", len(res.Items))
	}
	if got := res.Items[0].Data["full_text"]; got != longText {
		t.Fatalf("full_text truncated or altered: got %d runes, want %d", len([]rune(got.(string))), len([]rune(longText)))
	}
	if got := res.Items[0].Data["extracted_fields_json"]; got != fieldsJSON {
		t.Fatalf("extracted_fields_json mismatch: got %v", got)
	}
}
