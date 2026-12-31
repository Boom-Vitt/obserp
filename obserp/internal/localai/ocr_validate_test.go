package localai

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// All IDs below are made up: sequential digits picked to pass or fail Mod-11 on purpose.
func TestCheckThaiID(t *testing.T) {
	for _, c := range []struct{ name, id, want string }{
		{"valid", "1234567890121", ""},
		{"valid with separators", "1-2345-67890-12-1", ""},
		{"valid with leading zero", "0105550123451", ""},
		{"valid in Thai digits", "๑๒๓๔๕๖๗๘๙๐๑๒๑", ""},
		{"wrong check digit", "1234567890122", ReasonIDCheckDigit},
		{"wrong check digit, leading zero", "0105550123452", ReasonIDCheckDigit},
		{"all zeros", "0000000000000", ReasonIDCheckDigit},
		{"twelve digits", "123456789012", ReasonIDLength},
		{"fourteen digits", "12345678901211", ReasonIDLength},
		{"letters", "12345678901a1", ReasonIDLength},
	} {
		if got := CheckThaiID(c.id); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCheckHNAndAN(t *testing.T) {
	for _, c := range []struct {
		name  string
		check func(string) string
		value string
		ok    bool
	}{
		{"HN six digits", CheckHN, "000123", true},
		{"HN Thai digits", CheckHN, "๐๐๐๑๒๓", true},
		{"HN seven digits", CheckHN, "1234567", true},
		{"HN ten digits", CheckHN, "1234567890", true},
		{"HN slash year", CheckHN, "12345/66", true},
		{"HN space year", CheckHN, "12345 66", true},
		{"HN year-prefixed", CheckHN, "66-012345", true},
		{"HN five digits", CheckHN, "00123", false},
		{"HN five digits with a year", CheckHN, "1234/5", false},
		{"HN eleven digits", CheckHN, "12345678901", false},
		{"HN two separators", CheckHN, "12-34-56", false},
		{"HN one-digit part", CheckHN, "123456-7", false},
		{"AN encounter", CheckAN, "691210-0001", true},
		{"AN six digits", CheckAN, "691210", true},
		{"AN short run number", CheckAN, "691210-001", true},
		{"AN four digits", CheckAN, "6912", false},
		{"AN two separators", CheckAN, "691210-0001-2", false},
	} {
		if got := c.check(c.value); (got == "") != c.ok {
			t.Errorf("%s: got %q", c.name, got)
		}
	}
}

var reviewDay = time.Date(2026, 12, 10, 9, 0, 0, 0, bangkok)

func TestCheckDocumentDate(t *testing.T) {
	for _, c := range []struct{ name, date, want string }{
		{"ISO", "2026-11-07", ""},
		{"Buddhist d/m/y", "30/11/2569", ""},
		{"Buddhist two-digit year", "30/11/69", ""},
		{"Gregorian two-digit year", "10/12/26", ""},
		{"Gregorian two-digit leap day", "29/02/24", ""},
		{"Gregorian two-digit non-leap year", "29/02/25", ReasonDateImpossible},
		{"Thai digits and Thai month", "๗ พ.ย. ๒๕๖๙", ""},
		{"English month", "03 Dec 2026", ""},
		{"today", "10/12/2569", ""},
		{"leap day", "29/02/2567", ""},
		{"impossible Buddhist date", "31/02/2569", ReasonDateImpossible},
		{"not a leap year", "29/02/2568", ReasonDateImpossible},
		{"month thirteen", "01/13/2569", ReasonDateImpossible},
		{"day zero", "0/11/2569", ReasonDateImpossible},
		{"future Buddhist date", "11/12/2569", ReasonDateFuture},
		{"future Gregorian date", "2027-01-05", ReasonDateFuture},
		{"future two-digit year", "01/01/70", ReasonDateFuture},
		{"unreadable", "สิ้นเดือน", ""},
	} {
		if got := CheckDocumentDate(c.date, reviewDay); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	// Late evening UTC is already tomorrow in Bangkok.
	if got := CheckDocumentDate("2026-12-11", time.Date(2026, 12, 10, 18, 0, 0, 0, time.UTC)); got != "" {
		t.Errorf("Bangkok day: got %q", got)
	}
}

func TestCheckAmounts(t *testing.T) {
	m := func(v int64) *int64 { return &v }
	line := func(total int64) OCRLineItem { return OCRLineItem{TotalSatang: m(total)} }
	for _, c := range []struct {
		name string
		f    OCRFields
		text string
		want []string
	}{
		{"consistent", OCRFields{SubtotalSatang: m(100000), VATSatang: m(7000), TotalSatang: m(107000)}, "", nil},
		{"VAT rounded half up", OCRFields{SubtotalSatang: m(1234565), VATSatang: m(86420), TotalSatang: m(1320985)}, "", nil},
		{"VAT-inclusive total only", OCRFields{VATSatang: m(3333), TotalSatang: m(50949)}, "", nil},
		{"VAT-inclusive lines", OCRFields{SubtotalSatang: m(100000), VATSatang: m(7000), TotalSatang: m(107000), LineItems: []OCRLineItem{line(53500), line(53500)}}, "", nil},
		{"lines with satang rounding", OCRFields{SubtotalSatang: m(30000), VATSatang: m(2100), TotalSatang: m(32100), LineItems: []OCRLineItem{line(10000), line(10001), line(10001)}}, "", nil},
		{"zero-rated", OCRFields{SubtotalSatang: m(50000), VATSatang: m(0), TotalSatang: m(50000)}, "", nil},
		{"mixed VAT with a VATable base", OCRFields{VATSatang: m(17500), TotalSatang: m(357500)}, "Exempt amount 900.00\nVATable amount 2,500.00\nVAT 7% 175.00", nil},
		{"withholding", OCRFields{SubtotalSatang: m(2500000), WHTSatang: m(75000), TotalSatang: m(2425000)}, "", nil},
		{"wrong VAT", OCRFields{SubtotalSatang: m(100000), VATSatang: m(8000), TotalSatang: m(108000)}, "", []string{"vatSatang"}},
		{"wrong total", OCRFields{SubtotalSatang: m(100000), VATSatang: m(7000), TotalSatang: m(117000)}, "", []string{"totalSatang"}},
		{"lines miss the subtotal", OCRFields{SubtotalSatang: m(100000), VATSatang: m(7000), TotalSatang: m(107000), LineItems: []OCRLineItem{line(40000), line(40000)}}, "", []string{"subtotalSatang"}},
	} {
		got := CheckAmounts(c.f, c.text)
		if len(got) != len(c.want) {
			t.Errorf("%s: got %v, want %v", c.name, got, c.want)
			continue
		}
		for _, key := range c.want {
			if got[key] == "" {
				t.Errorf("%s: %s not flagged (%v)", c.name, key, got)
			}
		}
	}
}

// The four seeded documents from the task: each must flag exactly the misread field.
var seededDocuments = []struct{ name, text, flag, reason string }{
	{"wrong VAT", "ร้านทดสอบ\nเลขประจำตัวผู้เสียภาษี 1234567890121\nวันที่ 01/12/2569\nยอดก่อนภาษี 1,000.00\nภาษีมูลค่าเพิ่ม 7% 80.00\nรวมทั้งสิ้น 1,080.00 บาท", "vatSatang", ReasonVATRate},
	{"wrong ID check digit", "ร้านทดสอบ\nเลขประจำตัวผู้เสียภาษี 1234567890122\nวันที่ 01/12/2569\nยอดก่อนภาษี 1,000.00\nภาษีมูลค่าเพิ่ม 7% 70.00\nรวมทั้งสิ้น 1,070.00 บาท", "taxId", ReasonIDCheckDigit},
	{"wrong total", "ร้านทดสอบ\nเลขประจำตัวผู้เสียภาษี 1234567890121\nวันที่ 01/12/2569\nยอดก่อนภาษี 1,000.00\nภาษีมูลค่าเพิ่ม 7% 70.00\nรวมทั้งสิ้น 1,170.00 บาท", "totalSatang", ReasonTotalSum},
	{"impossible Buddhist date", "ร้านทดสอบ\nเลขประจำตัวผู้เสียภาษี 1234567890121\nวันที่ 31/02/2569\nยอดก่อนภาษี 1,000.00\nภาษีมูลค่าเพิ่ม 7% 70.00\nรวมทั้งสิ้น 1,070.00 บาท", "date", ReasonDateImpossible},
}

func TestSeededDocumentsAreFlagged(t *testing.T) {
	for _, doc := range seededDocuments {
		f, warnings := ParseFallbackFields(doc.text, nil)
		flags := FieldFlags(f, f, doc.text, warnings, reviewDay)
		if len(flags) != 1 || flags[doc.flag] != doc.reason {
			t.Errorf("%s: flags %v, want only %s", doc.name, flags, doc.flag)
		}
	}
}

func TestFieldFlagsLabelsAndAgreement(t *testing.T) {
	s := func(v string) *string { return &v }
	m := func(v int64) *int64 { return &v }
	text := "คลินิกทดสอบ\nสแกนAN 12\nHN: 12345\nAN 691210-0001\nเลขประจำตัวประชาชน 1234567890122\nTotal 100.00"
	flags := FieldFlags(OCRFields{}, OCRFields{}, text, nil, reviewDay)
	if flags["hn"] != ReasonHNFormat || flags["citizenId"] != ReasonIDCheckDigit || flags["an"] != "" {
		t.Errorf("labels: %v", flags)
	}
	if flags = FieldFlags(OCRFields{}, OCRFields{}, "ผู้ป่วย (AN 12-34-56)", nil, reviewDay); flags["an"] != ReasonANFormat {
		t.Errorf("malformed AN after Thai text and a bracket: %v", flags)
	}
	for _, reason := range flags {
		if strings.Contains(reason, "12345") || strings.Contains(reason, "691210") {
			t.Errorf("reason repeats a value: %q", reason)
		}
	}
	model := OCRFields{Date: s("2026-12-01"), TotalSatang: m(10000), TaxID: s("1234567890121")}
	regex := OCRFields{Date: s("2026-11-01"), TotalSatang: m(10000), TaxID: s("1-2345-67890-12-1")}
	flags = FieldFlags(model, regex, "", []string{"vat: suggestion conflicts with the printed label; left unknown."}, reviewDay)
	if len(flags) != 2 || flags["date"] != ReasonDisagree || flags["vatSatang"] != ReasonDisagree {
		t.Errorf("agreement: %v", flags)
	}
	// A clean document: no flags, the scan behaves as before.
	clean := "ร้านทดสอบ\nเลขประจำตัวผู้เสียภาษี 1234567890121\nวันที่ 01/12/2569\nยอดก่อนภาษี 1,000.00\nภาษีมูลค่าเพิ่ม 7% 70.00\nรวมทั้งสิ้น 1,070.00 บาท"
	f, warnings := ParseFallbackFields(clean, nil)
	if flags := FieldFlags(f, f, clean, warnings, reviewDay); len(flags) != 0 {
		t.Errorf("clean document flagged: %v", flags)
	}
	if flags := FieldFlags(OCRFields{Currency: s("USD")}, OCRFields{}, "Subtotal 100.00\nVAT 9.00\nTotal 109.00", nil, reviewDay); len(flags) != 0 {
		t.Errorf("foreign currency amounts checked: %v", flags)
	}
}

// Ordinary receipts and charts that used to need a confirmation every time. All values are made up.
func TestRealisticReceiptsRaiseNoFlags(t *testing.T) {
	for name, text := range map[string]string{
		"whole-baht cash rounding":   "ร้านข้าวทดสอบ\nเลขประจำตัวผู้เสียภาษี 1234567890121\nวันที่ 05/12/2569\nยอดก่อนภาษี 158.42\nภาษีมูลค่าเพิ่ม 7% 11.09\nรวมทั้งสิ้น 170.00 บาท",
		"quarter-baht cash rounding": "ร้านสะดวกซื้อทดสอบ\nเลขประจำตัวผู้เสียภาษี 1234567890121\nวันที่ 05/12/2569\nยอดก่อนภาษี 93.27\nภาษีมูลค่าเพิ่ม 7% 6.53\nรวมทั้งสิ้น 99.75 บาท",
		"service charge":             "Test Restaurant Co., Ltd.\nTax ID 0105559012342\nDate 05/12/2569\nSubtotal 1,200.00\nService Charge 10% 120.00\nVAT 7% 92.40\nTotal 1,412.40",
		"discount line":              "ร้านวัสดุทดสอบ\nเลขประจำตัวผู้เสียภาษี 0105559012342\nวันที่ 05/12/2569\nรวมเงิน 800.00\nส่วนลด 10% -80.00\nภาษีมูลค่าเพิ่ม 7% 50.40\nรวมทั้งสิ้น 770.40 บาท",
		"withholding tax":            "บริษัท ทดสอบบริการ จำกัด\nเลขประจำตัวผู้เสียภาษี 0105559012342\nวันที่ 05/12/2569\nค่าบริการทำความสะอาด 10,000.00\nยอดก่อนภาษี 10,000.00\nภาษีมูลค่าเพิ่ม 7% 700.00\nหักภาษี ณ ที่จ่าย 3% 300.00\nยอดชำระสุทธิ 10,400.00 บาท",
		"Gregorian two-digit year":   "Test Shop\nTax ID 1234567890121\nDate 29/02/24\nSubtotal 100.00\nVAT 7% 7.00\nTotal 107.00",
		"hospital numbers":           "โรงพยาบาลทดสอบ\nHN 1234567\nHN: 12345/66\nHN 12345 66\nHN-000123\nHN 1234567 1,500.00\nAN 691210-0001\nAN: 6900123456\nวันที่ 05/12/2569\nรวมทั้งสิ้น 2,000.00 บาท",
		"HN and AN inside words":     "SCAN 12 PLAN 1234 JOHN 99\nสแกนAN 12\nเบอร์โทรHN 5\nวันที่ 05/12/2569\nรวมทั้งสิ้น 2,000.00 บาท",
	} {
		f, warnings := ParseFallbackFields(text, nil)
		if flags := FieldFlags(f, f, text, warnings, reviewDay); len(flags) != 0 {
			t.Errorf("%s: false alarm %v", name, flags)
		}
	}
}

// No false alarms: every stored OCR fixture of a correct document raises zero flags.
func TestStoredOCRFixturesRaiseNoFlags(t *testing.T) {
	now := time.Now()
	checked := 0
	check := func(name, text string) {
		checked++
		f, warnings := ParseFallbackFields(text, nil)
		if flags := FieldFlags(f, f, text, warnings, now); len(flags) != 0 {
			t.Errorf("%s: false alarm %v", name, flags)
		}
	}
	layouts, _ := filepath.Glob("../../../evals/thai_erp_bench/data/suites/v0/invoices/*.layout.json")
	if len(layouts) == 0 {
		t.Fatal("bench layouts not found")
	}
	for _, path := range layouts {
		var doc struct {
			Runs []struct{ Text string } `json:"runs"`
		}
		raw, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(raw, &doc) != nil {
			t.Fatalf("%s: unreadable", path)
		}
		lines := make([]string, 0, len(doc.Runs))
		for _, run := range doc.Runs {
			lines = append(lines, run.Text)
		}
		check(filepath.Base(path), strings.Join(lines, "\n"))
	}
	var truth map[string]OCRFields
	raw, err := os.ReadFile("../../../bench/results/ai/receipts/truth.json")
	if err != nil || json.Unmarshal(raw, &truth) != nil {
		t.Fatal("receipt truth unreadable")
	}
	// bench/ai/receipts.py draws tax IDs as random digits (no check digit) and dates anywhere in
	// 2026, so those two flags are expected by construction; amounts must never be flagged.
	expected := 0
	for name, f := range truth {
		checked++
		flags := FieldFlags(f, f, "", nil, now)
		if !ValidThaiTaxID(*f.TaxID) && flags["taxId"] == ReasonIDCheckDigit {
			delete(flags, "taxId")
			expected++
		}
		if *f.Date > now.In(bangkok).Format("2006-01-02") && flags["date"] == ReasonDateFuture {
			delete(flags, "date")
			expected++
		}
		if len(flags) != 0 {
			t.Errorf("%s: false alarm %v", name, flags)
		}
	}
	t.Logf("receipt truth: %d flags expected by construction", expected)
	for name, text := range map[string]string{
		"e2e mock scan":    "ร้านมะลิ\nรวม 125.50",
		"flattened mixed":  "Vendor  Exempt amount 900.00  VATable amount 2,500.00  Subtotal 3,400.00  VAT 7% 175.00  Grand total THB 3,575.00",
		"escaped WHT rows": `โรงพยาบาล\nเลขที่ WHT-703\nหักภาษี ณ ที่จ่าย 3% 750.00\nยอดชำระสุทธิ 24,250.00 บาท`,
		"vat7 multi-item":  "บริษัท เมติคอล ชัพพลาย จำกัด (สำนักงานใหญ่)\n\nเลขประจำตัวผู้เสียภาษี 0105559012342\n\nเลขที่ INV-2569/11-0042\n\nวันที่ 7 พฤศจิกายน 2569\n\n<table><tr><td>ถุงมือยางในไตรส์</td><td>3</td><td>1,234.56</td><td>3,703.68</td></tr></table>\n\nรวมเงิน 12,345.65\n\nภาษีมูลค่าเพิ่ม 7% 864.20\n\nจำนวนเงินรวมทั้งสิ้น 13,209.85 บาท",
		"mixed vat":        "Bangkok Pharma Trading Co., Ltd. (Head Office)\nTax ID 0105548123458\nDate 2026-11-15\nExempt amount 900.00\nVATable amount 2,500.00\nVAT 7% 175.00\nGrand total THB 3,575.00",
		"40(6) wht":        "ใบแจ้งค่าตอบแทนแพทย์ (มาตรา 40(6))\n\nเลขประจำตัวผู้เสียภาษี 3100500123458\n\nวันที่ 30/11/2569\n\nค่าตอบแทนวิชาชีพเวชกรรม 25,000.00\n\nหักภาษี ณ ที่จ่าย 3% 750.00\n\nยอดชำระสุทธิ 24,250.00 บาท",
		"thai digits":      "เลขประจำตัวผู้เสียภาษี 0993500007777\n\nวันที่ ๗ พ.ย. ๒๕๖๙\n\nค่าสอบเทียบเครื่องวัดความดัน ๑,๐๐๐.-\n\nภาษีมูลค่าเพิ่ม ๗% ๗๐.-\n\nรวมทั้งสิ้น ๑,๐๗๐.- บาท",
		"baht sign":        "Siam Surgical Co., Ltd.\nTax ID 0105567000013 Branch 00002\nDate 03 Dec 2026\nSubtotal ฿ 1,070.00\nVAT 7% ฿ 74.90\nTotal ฿ 1,144.90",
	} {
		check(name, text)
	}
	t.Logf("%d stored fixtures checked", checked)
}

func TestPendingFlags(t *testing.T) {
	s := func(v string) *string { return &v }
	m := func(v int64) *int64 { return &v }
	fixes := map[string]OCRFields{
		"wrong VAT":                {VATSatang: m(7000), TotalSatang: m(107000)},
		"wrong ID check digit":     {TaxID: s("1-2345-67890-12-1")},
		"wrong total":              {TotalSatang: m(107000)},
		"impossible Buddhist date": {Date: s("2026-12-01")},
	}
	// Each confirmation carries the value confirmed, as the form sends it; an edit after it is checked again.
	confirmations := map[string]map[string]string{
		"wrong VAT":                {"vatSatang": "8000"},
		"wrong ID check digit":     {"taxId": "1-2345-67890-12-2"},
		"wrong total":              {"totalSatang": "117000"},
		"impossible Buddhist date": {"date": "31/02/2569"},
	}
	edits := map[string]OCRFields{
		"wrong VAT":                {VATSatang: m(8500)},
		"wrong ID check digit":     {TaxID: s("1234567890123")},
		"wrong total":              {TotalSatang: m(118000)},
		"impossible Buddhist date": {Date: s("2099-01-01")},
	}
	for _, doc := range seededDocuments {
		f, warnings := ParseFallbackFields(doc.text, nil)
		flags := FieldFlags(f, f, doc.text, warnings, reviewDay)
		if got := PendingFlags(f, OCRFields{}, flags, doc.text, nil, reviewDay); got[doc.flag] != doc.reason {
			t.Errorf("%s: unhandled flag not pending: %v", doc.name, got)
		}
		if got := PendingFlags(f, f, flags, doc.text, nil, reviewDay); len(got) != 1 {
			t.Errorf("%s: resending the scanned values counts as a fix: %v", doc.name, got)
		}
		confirmedDate := OCRFields{} // the date document is saved with the date as printed
		if doc.flag == "date" {
			confirmedDate.Date = s("31/02/2569")
		}
		if got := PendingFlags(f, confirmedDate, flags, doc.text, confirmations[doc.name], reviewDay); len(got) != 0 {
			t.Errorf("%s: confirmed flag still pending: %v", doc.name, got)
		}
		if got := PendingFlags(f, edits[doc.name], flags, doc.text, confirmations[doc.name], reviewDay); got[doc.flag] == "" {
			t.Errorf("%s: confirmed field edited afterwards was not checked again: %v", doc.name, got)
		}
		if got := PendingFlags(f, confirmedDate, flags, doc.text, map[string]string{doc.flag: "1"}, reviewDay); got[doc.flag] == "" {
			t.Errorf("%s: confirmation of another value accepted: %v", doc.name, got)
		}
		// A field the save leaves out (the form box was empty) is confirmed as printed.
		if doc.flag != "date" {
			if got := PendingFlags(f, OCRFields{}, flags, doc.text, map[string]string{doc.flag: ""}, reviewDay); len(got) != 0 {
				t.Errorf("%s: confirmed field left out of the save still pending: %v", doc.name, got)
			}
		}
		if got := PendingFlags(f, fixes[doc.name], flags, doc.text, nil, reviewDay); len(got) != 0 {
			t.Errorf("%s: corrected flag still pending: %v", doc.name, got)
		}
	}
	doc := seededDocuments[1]
	f, _ := ParseFallbackFields(doc.text, nil)
	flags := FieldFlags(f, f, doc.text, nil, reviewDay)
	if got := PendingFlags(f, OCRFields{TaxID: s("1234567890123")}, flags, doc.text, nil, reviewDay); got["taxId"] != ReasonIDCheckDigit {
		t.Errorf("wrong correction accepted: %v", got)
	}
	// Fixing only the VAT leaves the printed total short: the new total flag must be handled too.
	doc = seededDocuments[0]
	f, _ = ParseFallbackFields(doc.text, nil)
	flags = FieldFlags(f, f, doc.text, nil, reviewDay)
	got := PendingFlags(f, OCRFields{VATSatang: m(7000)}, flags, doc.text, nil, reviewDay)
	if len(got) != 1 || got["totalSatang"] != ReasonTotalSum {
		t.Errorf("VAT fix that breaks the total: %v", got)
	}
	if got := PendingFlags(f, OCRFields{Date: s("2099-01-01")}, nil, doc.text, nil, reviewDay); got["date"] != ReasonDateFuture {
		t.Errorf("new flag raised by a correction of an unflagged field: %v", got)
	}
	// Withholding tax: an invoice printed gross, paid net of 3% WHT. The net total with its WHT
	// passes the re-check; the same net total without any WHT does not.
	gross := "บริษัท ทดสอบบริการ จำกัด\nเลขประจำตัวผู้เสียภาษี 0105559012342\nวันที่ 05/12/2569\nยอดก่อนภาษี 10,000.00\nภาษีมูลค่าเพิ่ม 7% 700.00\nรวมทั้งสิ้น 10,700.00 บาท"
	f, warnings := ParseFallbackFields(gross, nil)
	if flags = FieldFlags(f, f, gross, warnings, reviewDay); len(flags) != 0 {
		t.Fatalf("gross invoice: %v", flags)
	}
	if got := PendingFlags(f, OCRFields{TotalSatang: m(1040000), WHTSatang: m(30000)}, flags, gross, nil, reviewDay); len(got) != 0 {
		t.Errorf("net total saved with its WHT: %v", got)
	}
	if got := PendingFlags(f, OCRFields{TotalSatang: m(1040000)}, flags, gross, nil, reviewDay); got["totalSatang"] != ReasonTotalSum {
		t.Errorf("net total saved without WHT: %v", got)
	}
}
