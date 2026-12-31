package main

import "testing"

func TestOCRTemplateRawDate(t *testing.T) {
	for _, tt := range []struct{ name, kind, raw, want string }{
		{"serial", "date", "45291", ""},
		{"serial with time", "date", "45291.5", ""},
		{"scientific", "date", "4.52915E+04", ""},
		{"ISO date", "date", "2026-12-20", "2026-12-20"},
		{"Thai date", "date", "๒๐/๑๒/๒๕๖๙", "๒๐/๑๒/๒๕๖๙"},
		{"untyped", "", "45291", "45291"},
		{"text", "text", "45291", "45291"},
		{"number", "number", "45291.5", "45291.5"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			template := ocrTemplate{Fields: []ocrTemplateField{{"date", "วันที่", tt.kind}, {"total", "ยอดรวม", "number"}}}
			got := template.extract("วันที่ | ยอดรวม\nวันที่: " + tt.raw + " · ยอดรวม: 45291.5")
			if got[0]["value"] != tt.want || got[1]["value"] != "45291.5" {
				t.Fatalf("extracted fields = %v", got)
			}
		})
	}
}

func TestOCRTemplateTable(t *testing.T) {
	template := ocrTemplate{Fields: []ocrTemplateField{{"vendor", "ผู้ขาย", "text"}, {"total", "ยอดรวม", "number"}}}
	for _, tt := range []struct{ name, text, vendor, total string }{
		{"Word", "ผู้ขาย | ยอดรวม\nร้านสมมติ | 245.00", "ร้านสมมติ", "245.00"},
		{"Excel", "ผู้ขาย | ยอดรวม\nผู้ขาย: ร้านสมมติ · ยอดรวม: 245.00", "ร้านสมมติ", "245.00"},
		{"CSV", "ยอดรวม,ผู้ขาย\r\n\"1,245.00\",\"ร้าน, สมมติ\"", "ร้าน, สมมติ", "1,245.00"},
		{"TSV keys", "TOTAL\tvendor\n๒๔๕.๐๐\tร้านสมมติ", "ร้านสมมติ", "๒๔๕.๐๐"},
		{"vertical Word", "ผู้ขาย | ร้านสมมติ\nยอดรวม | 245.00", "ร้านสมมติ", "245.00"},
		{"vertical TSV", "ผู้ขาย\tร้านสมมติ\nยอดรวม\t245.00", "ร้านสมมติ", "245.00"},
		{"labels", "ผู้ขาย: ร้าน, สมมติ\nยอดรวม: 1,245.00", "ร้าน, สมมติ", "1,245.00"},
		{"header only", "ผู้ขาย | ยอดรวม", "", ""},
		{"multiple records", "ผู้ขาย\tยอดรวม\nร้าน ก\t245.00\nร้าน ข\t555.00", "", ""},
		{"duplicate column", "ผู้ขาย | ยอดรวม | total\nร้าน ก | 245.00 | 555.00", "", ""},
		{"missing cell", "ผู้ขาย | ยอดรวม\nร้าน ก", "", ""},
		{"extra cell", "ผู้ขาย,ยอดรวม\nร้าน ก,245.00,555.00", "", ""},
		{"different Excel labels", "ผู้ขาย | ยอดรวม\nผู้ขาย: ร้าน ก · ภาษี: 5.00", "", ""},
		{"ambiguous columns", "ผู้ขาย | ยอดรวม | ยอดสุทธิ\nร้าน ก | 245.00 | 555.00", "", ""},
		{"multiple Excel records", "ผู้ขาย | ยอดรวม\nผู้ขาย: ร้าน ก · ยอดรวม: 245.00\nผู้ขาย: ร้าน ข · ยอดรวม: 555.00", "", ""},
		{"multiline CSV", "ผู้ขาย,ยอดรวม\nร้าน ก,\"245.00\n555.00\"", "", ""},
		{"repeated headings", "ผู้ขาย | ยอดรวม\nผู้ขาย | ยอดรวม", "", ""},
		{"partial Excel row", "ผู้ขาย | ยอดรวม\nยอดรวม: 245.00 | 555.00", "", ""},
		{"preface Thai", "ใบเสร็จ\nผู้ขาย | ยอดรวม\nร้านสมมติ | 245.00", "ร้านสมมติ", "245.00"},
		{"preface Excel", "ใบเสร็จ\n\nผู้ขาย | ยอดรวม\nผู้ขาย: ร้านสมมติ · ยอดรวม: 245.00", "ร้านสมมติ", "245.00"},
		{"preface TSV", "ฉบับทดสอบ\r\nผู้ขาย\tยอดรวม\r\nร้านสมมติ\t245.00", "ร้านสมมติ", "245.00"},
		{"preface CSV", "ใบเสร็จ, ฉบับทดสอบ\nผู้ขาย,ยอดรวม\nร้านสมมติ,245.00", "ร้านสมมติ", "245.00"},
		{"preface Markdown", "# ใบเสร็จ\n\n| ผู้ขาย | ยอดรวม |\n|:---|---:|\n| ร้านสมมติ | 245.00 |", "ร้านสมมติ", "245.00"},
		{"preface simple Markdown", "ใบเสร็จ\nผู้ขาย | ยอดรวม\n--- | ---\nร้านสมมติ | 245.00", "ร้านสมมติ", "245.00"},
		{"preface multiple rows", "ใบเสร็จ\nผู้ขาย | ยอดรวม\nร้าน ก | 245.00\nร้าน ข | 555.00", "", ""},
		{"preface repeated heading", "ใบเสร็จ\nผู้ขาย | ยอดรวม\nผู้ขาย | ยอดรวม", "", ""},
		{"preface only header", "ใบเสร็จ\nผู้ขาย | ยอดรวม", "", ""},
		{"preface partial", "ใบเสร็จ\nผู้ขาย | ราคา\nร้านสมมติ | 245.00", "", ""},
		{"preface one known column", "ผู้ขาย\tราคา\nร้านสมมติ\t245.00", "", ""},
		{"preface extra column", "ใบเสร็จ\nผู้ขาย | รายการ | ยอดรวม\nร้านสมมติ | น้ำ | 245.00", "", ""},
		{"preface vertical", "ใบเสร็จ\nผู้ขาย | ร้านสมมติ\nยอดรวม | 245.00", "ร้านสมมติ", "245.00"},
		{"preface partial spaced", "ใบเสร็จ\nผู้ขาย | ราคา\n\nร้านสมมติ | 245.00", "", ""},
		{"preface partial missing value", "ใบเสร็จ\nผู้ขาย | ราคา\nร้านสมมติ", "", ""},
		{"preface partial repeated", "ใบเสร็จ\nผู้ขาย | ราคา\nผู้ขาย | ราคา", "", ""},
		{"preface mixed vertical", "ใบเสร็จ\nผู้ขาย | ร้านสมมติ\nยอดรวม: 245.00", "ร้านสมมติ", "245.00"},
		{"preface empty Markdown", "# ใบเสร็จ\n| ผู้ขาย | ยอดรวม |\n|:---|---:|", "", ""},
		{"preface alternate headings", "ใบเสร็จ\nผู้ขาย | ยอดรวม\nvendor | total", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := template.extract(tt.text)
			if len(got) != 2 || got[0]["value"] != tt.vendor || got[1]["value"] != tt.total {
				t.Fatalf("extracted fields = %v", got)
			}
		})
	}
}

func TestOCRTemplateTableSource(t *testing.T) {
	template := ocrTemplate{Fields: []ocrTemplateField{{"vendor", "ผู้ขาย", "text"}, {"total", "ยอดรวม", "number"}}}
	for _, tt := range []struct{ text, source string }{
		{"ใบเสร็จ\nผู้ขาย | ยอดรวม\nร้าน ก | 245.00", "table"},
		{"ใบเสร็จ\nผู้ขาย | ยอดรวม\nร้าน ก | 245.00\nร้าน ข | 555.00", "table"},
		{"ผู้ขาย\tราคา\nร้าน ก\t245.00", "table"},
		{"ใบเสร็จ\nผู้ขาย | ร้าน ก\nยอดรวม | 245.00", ""},
		{"ผู้ขาย: ร้าน ก\nยอดรวม: 245.00", ""},
		{"บันทึกทั่วไป", ""},
	} {
		for _, row := range template.extract(tt.text) {
			if source, ok := row["source"]; source != tt.source || ok != (tt.source != "") {
				t.Errorf("unexpected source for %q: %v", tt.text, row)
			}
		}
	}
}
