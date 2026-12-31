package main

import (
	"testing"

	"github.com/Boom-Vitt/obserp/internal/localai"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
)

// D3f: every OCR store and send point runs the shared spelling corpus: the MLX hand-off to the field
// extractor, the extracted fields, and the stored scan read back for history, search and chat.
// The upload's file name and read text go to phiguard.Check as they are, which the gate test covers.
func TestVariantCorpusAtEveryOCRPoint(t *testing.T) {
	scans := func(text string) map[string]map[string]any {
		return map[string]map[string]any{
			"stored raw text":  {"raw_text": text, "filename": "slip.png"},
			"stored file name": {"raw_text": "ใบเสร็จ 50 บาท", "filename": text},
			"stored field":     {"raw_text": "ใบเสร็จ 50 บาท", "filename": "slip.png", "fields": map[string]any{"vendor": text}},
		}
	}
	for _, row := range phiguardtest.Blocked() {
		text := row.Text
		if mlxShouldExtract("payment_slip", text) {
			t.Errorf("sent to the extractor: %s", row.Name)
		}
		if phiguard.Check(ocrFieldTexts(localai.OCRFields{Vendor: &text}, "")...) == nil {
			t.Errorf("extracted field passed: %s", row.Name)
		}
		for point, scan := range scans(text) {
			if !ocrResultHeld(scan) {
				t.Errorf("%s shown: %s", point, row.Name)
			}
		}
	}
	for _, row := range phiguardtest.Allowed() {
		text := row.Text
		if !mlxShouldExtract("payment_slip", text) {
			t.Errorf("kept from the extractor: %s", row.Name)
		}
		if err := phiguard.Check(ocrFieldTexts(localai.OCRFields{Vendor: &text}, "")...); err != nil {
			t.Errorf("extracted field refused: %s: %v", row.Name, err)
		}
		for point, scan := range scans(text) {
			if ocrResultHeld(scan) {
				t.Errorf("%s held: %s", point, row.Name)
			}
		}
	}
}

// D3f (Codex): the stored scan was checked as one JSON string. A line break became the two characters \n, so
// "HN 651187" on its own line and a valid English "Tax ID" after a line break lost their word boundary, and the
// tax ID's label was granted to every field equal to it, so a bare file name of the same number was shown.
func TestStoredScanFieldsAreReadOneByOne(t *testing.T) {
	const id = "3109900123453"
	source := "ร้านป้าแดง\nTax ID " + id
	labelled := map[string]any{"raw_text": source, "filename": "slip.png", "fields": map[string]any{"taxId": id}}
	if ocrResultHeld(labelled) {
		t.Error("a tax ID printed under its English label after a line break was held")
	}
	bareName := map[string]any{"raw_text": source, "filename": id, "fields": map[string]any{"taxId": id}}
	if !ocrResultHeld(bareName) {
		t.Error("the same number alone as a file name was shown")
	}
	lineItem := map[string]any{"raw_text": source, "filename": "slip.png", "fields": map[string]any{"taxId": id,
		"lineItems": []any{map[string]any{"description": id}}}}
	if !ocrResultHeld(lineItem) {
		t.Error("the same number alone as a line item was shown")
	}
	if !ocrResultHeld(map[string]any{"raw_text": "ใบนัด\nHN 651187", "filename": "slip.png"}) {
		t.Error("a hospital number on its own line was shown")
	}
}
