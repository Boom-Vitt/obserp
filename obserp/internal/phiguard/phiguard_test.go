package phiguard

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// thaiID appends the Mod-11 check digit to twelve digits.
func thaiID(first12 string) string {
	sum := 0
	for i := 0; i < 12; i++ {
		sum += int(first12[i]-'0') * (13 - i)
	}
	return first12 + string(rune('0'+(11-sum%11)%10))
}

func dashedThaiID(v string) string {
	return fmt.Sprintf("%s-%s-%s-%s-%s", v[0:1], v[1:5], v[5:10], v[10:12], v[12:13])
}

func rulesOf(text string) []string {
	return RuleNames(Scan(Field{Name: "body", Text: text}))
}

func assertRule(t *testing.T, text, rule string, want bool) {
	t.Helper()
	got := false
	for _, r := range rulesOf(text) {
		got = got || r == rule
	}
	if got != want {
		t.Errorf("rule %s fired=%v, want %v, for %q (all: %v)", rule, got, want, text, rulesOf(text))
	}
}

func assertClean(t *testing.T, text string) {
	t.Helper()
	if rules := rulesOf(text); len(rules) != 0 {
		t.Errorf("clean text %q was blocked by %v", text, rules)
	}
}

func TestThaiNationalIDMod11(t *testing.T) {
	id := thaiID("110170023070")
	thaiDigits := strings.Map(func(r rune) rune { return '๐' + (r - '0') }, id)
	for _, text := range []string{
		"เลขบัตร " + id,
		"ID " + dashedThaiID(id) + " on file",
		"ID " + strings.ReplaceAll(dashedThaiID(id), "-", " "),
		"เลขประจำตัวประชาชน " + thaiDigits,
		"ID " + id[:6] + "​" + id[6:],                          // zero-width space
		"ID " + strings.ReplaceAll(dashedThaiID(id), "-", "–"), // en dash
		"refs 0812345678 " + id,                                // next to another number
		"stateless " + thaiID("010058900001"),                  // 0…89… series
		"migrant " + thaiID("001234567890"),                    // 00… series
		// A formatted ID next to a phone number or a date shares its digit run.
		"เลขบัตร " + dashedThaiID(id) + " 02-123-4567",
		"2026-12-02 " + dashedThaiID(id),
		"https://erp.hospital.example/people?id=" + id[:6] + "%2D" + id[6:], // percent-encoded dash
	} {
		assertRule(t, text, RuleThaiNationalID, true)
	}

	wrongCheck := id[:12] + string(rune('0'+(int(id[12]-'0')+1)%10))
	for _, text := range []string{
		"เลข " + wrongCheck,                           // Mod-11 fails: not a national ID
		"Vendor Tax ID " + thaiID("010555123456"),     // juristic person, must appear on tax invoices
		"Tel 02-123-4567, mobile 081-234-5678",        // phone numbers
		"Account 123-4-56789-0, total 1250000 satang", // bank account, integer satang
		"Approve PO-2026-000123 before 2026-12-21",
	} {
		assertRule(t, text, RuleThaiNationalID, false)
	}
}

func TestHospitalNumbers(t *testing.T) {
	for _, text := range []string{
		"HN-1234567", "HN 12-345678", "hn:6501234", "H.N. 1234567", "ผู้ป่วยHN๑๒๓๔๕๖๗",
		"AN 6600123", "AN 66/00123", "an-6600123",
		"HN=1234567", "HN no. 1234567", "HN (1234567)", "HN_1234567", "AN: 6600123",
		"https://erp.hospital.example/patients?hn=6501234", "https://erp.hospital.example/hn/6501234?an=6600123",
		"HN%3A%201234567", "HN 105", "AN:2026/876",
	} {
		assertRule(t, text, RuleHospitalNumber, true)
	}
	for _, text := range []string{
		"an 2026 budget plan", "PLAN-12345", "CHN-12345 cable", "Approve PO-2026-000123", "JOHN 12345",
	} {
		assertRule(t, text, RuleHospitalNumber, false)
	}
}

func TestCardPANLuhn(t *testing.T) {
	for _, text := range []string{
		"4111111111111111", "card 4111 1111 1111 1111 exp", "4111-1111-1111-1111",
		"card 4111 1111 1111 1111 12/27", "4111-1111-1111-1111 123", // followed by expiry or CVV
		"ref 2026 3782 822463 10005 thanks", // Amex 4-6-5 after another number
		"378282246310005",                   // Amex
		"30569309025904",                    // Diners
		"4222222222222",                     // legacy 13-digit Visa
		"5555555555554444",                  // Mastercard
		"6011111111111117",                  // Discover
	} {
		assertRule(t, text, RuleCardPAN, true)
	}
	for _, text := range []string{
		"4111111111111112",               // Luhn fails
		"1234567890123456",               // not a card prefix
		"barcode 8850999320016",          // EAN-13
		"qty 1200 3500 4700 1250 pieces", // a row of small numbers
	} {
		assertRule(t, text, RuleCardPAN, false)
	}
	if validPAN("0000000000000000") || validPAN("411111111111") {
		t.Error("validPAN accepted an implausible number")
	}
}

func TestICD10OnlyInClinicalContext(t *testing.T) {
	for _, text := range []string{
		"ICD-10: E11.9", "Dx J18.9", "รหัสโรค A09", "principal diagnosis I10",
		"Dx J189", "ICD-10 E119", // written without the dot
		"PDx: U07.1", // the U chapter (COVID-19)
		"dx e11.9",
	} {
		assertRule(t, text, RuleICD10, true)
	}
	for _, text := range []string{
		"Vitamin B12, shelf A12", "Bracket model T20.5 x 40 pcs", "ICD-10 mapping table is ready",
		"diagnostic probe model T20.5 for ward A12", // "diagnostic" is procurement wording, not a diagnosis
	} {
		assertRule(t, text, RuleICD10, false)
	}
}

func TestClinicalTermsAndPatientIdentity(t *testing.T) {
	for _, text := range []string{
		"diagnosis attached", "ผลการวินิจฉัย", "ขอสำเนาเวชระเบียน", "HIV", "ผลตรวจ", "ผลตรวจเลือดออกแล้ว",
		"ผลตรวจนับเม็ดเลือด", // a blood count, not a stock count
		"GOP patient list", "lab results ready", "ใบรับรองแพทย์",
	} {
		assertRule(t, text, RuleClinicalTerm, true)
	}
	for _, text := range []string{
		"Patient name: Somchai", "Patient: Somchai Jaidee", "patient Mr. Somchai", "ผู้ป่วย นายสมชาย ใจดี",
		"ชื่อผู้ป่วย สมชาย", "คนไข้คุณสมศรี", "DOB 12/01/2530", "วันเกิด: ๑๒ ม.ค. ๒๕๓๐", "date of birth 1990-01-12",
	} {
		assertRule(t, text, RulePatientIdentity, true)
	}
	// Back-office wording that must keep flowing.
	for _, text := range []string{
		"PO for diagnostic ultrasound probe",
		"ผลตรวจสอบภายในไตรมาส 3", "ผลตรวจรับพัสดุ GRN-2026-0042", "ผลตรวจนับสต็อกคลังยา",
		"รายได้ผู้ป่วยนอก ประจำเดือน", "ค่าอาหารผู้ป่วยใน", "patient MRI room maintenance",
		"Payroll run PAY-2026-11 is ready for approval",
	} {
		assertClean(t, text)
	}
}

// Voice, OCR and Data Factory call Check: it refuses a patient identifier, a card
// number or text it cannot scan, never a clinical word or an ICD-10 code alone.
func TestCheckRefusesIdentifiersNotClinicalWords(t *testing.T) {
	for _, tc := range []struct{ text, refusedBy string }{
		{"ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", ""},
		{"ผลตรวจสต็อกยาประจำเดือน", ""},
		{"ใบเสร็จค่ายา 128.50 บาท ร้านมะลิ", ""},
		{"รหัสโรค E11.9 เบิกประกันได้ไหม", ""},
		{"ผู้ป่วย HN 105 นัดติดตามเบาหวาน", RuleHospitalNumber},
		{"ใบรับรองแพทย์ของผู้ป่วยนางสมศรี มีสุข", RulePatientIdentity},
		{"ย้ายเตียง AN 6700123 ไปตึกสอง", RuleHospitalNumber},
		{"เลขบัตรประชาชน " + thaiID("110170023070"), RuleThaiNationalID},
		{"ค่ายา 128.50 บาท บัตร 4111 1111 1111 1111", RuleCardPAN},
		{string([]byte{'P', 'K', 3, 4, 0xff}), RuleUnscannable},
	} {
		got, want := "", ""
		if err := Check(Field{Name: "transcript", Text: tc.text}); err != nil {
			got = err.Error()
		}
		if tc.refusedBy != "" {
			want = fmt.Sprintf("%v (%s)", ErrBlocked, tc.refusedBy)
		}
		if got != want {
			t.Errorf("Check(%q) = %q, want %q", tc.text, got, want)
		}
	}
	// Scan still reports the clinical word: the Google Workspace guard refuses on it.
	assertRule(t, "ลาป่วยเกินกี่วันต้องใช้ใบรับรองแพทย์", RuleClinicalTerm, true)
}

func TestScanFailsClosedOnBinaryAndNeverEchoesContent(t *testing.T) {
	utf16le := []byte{}
	for _, b := range []byte("HN-1234567 " + thaiID("110170023070")) {
		utf16le = append(utf16le, b, 0) // valid UTF-8, but every other byte is NUL
	}
	for name, payload := range map[string][]byte{
		"export.xlsx":      {'P', 'K', 3, 4, 0xff, 0xfe},
		"utf16-no-bom.csv": utf16le,
	} {
		findings := Scan(Field{Name: name, Text: string(payload)})
		if len(findings) != 1 || findings[0].Rule != RuleUnscannable || findings[0].Field != name {
			t.Fatalf("%s findings = %+v, want unscannable", name, findings)
		}
	}

	id := thaiID("310170023070")
	err := Check(Field{Name: "body", Text: "ID " + id})
	raw, _ := json.Marshal(Scan(Field{Name: "body", Text: "ID " + id}))
	if !errors.Is(err, ErrBlocked) || !strings.Contains(err.Error(), RuleThaiNationalID) {
		t.Fatalf("Check error = %v, want ErrBlocked naming %s", err, RuleThaiNationalID)
	}
	if strings.Contains(err.Error(), id) || strings.Contains(string(raw), id) {
		t.Fatal("a refusal leaked the matched identifier")
	}
}

// Thai forms that labels, OCR and dictation produce. An ASR transcript reads an
// ID or HN aloud one digit word at a time and spells out "HN".
func TestThaiPatientDataForms(t *testing.T) {
	id := thaiID("110123456789")
	for rule, texts := range map[string][]string{
		RuleHospitalNumber: {
			"เลขที่ผู้ป่วยนอก ๖๕๑๒๓๔๕", "เลขที่ผู้ป่วยใน: 6600123", "เลขเวชระเบียน 12-345678", "hospital number 6512345",
			"เอชเอ็น หก ห้า หนึ่ง สอง สาม สี่ ห้า", "เอ เอ็น หก หก ศูนย์ ศูนย์ หนึ่ง สอง สาม",
		},
		RuleThaiNationalID: {
			strings.Map(func(r rune) rune { return '๐' + (r - '0') }, id), // Thai digits, no label
			"เลขบัตร หนึ่ง หนึ่ง ศูนย์ หนึ่ง สอง สาม สี่ ห้า หก เจ็ด แปด เก้า เจ็ด",
			"หนึ่งหนึ่งศูนย์หนึ่งสองสามสี่ห้าหกเจ็ดแปดเก้าเจ็ด",
		},
		RulePatientIdentity: {
			"ผู้ป่วยนายสมชาย ใจดี", "คนไข้ชื่อ สมหญิง รักดี", "ผู้ป่วย เด็กหญิงมาลี ใจงาม", "ชื่อ-นามสกุลผู้ป่วย มาลี ใจงาม",
		},
	} {
		for _, text := range texts {
			assertRule(t, text, rule, true)
		}
	}
	// Words that start with a digit word, and short runs, stay words.
	for _, text := range []string{"สามารถส่งของได้ภายในสองสามวัน", "เก้าอี้ 4 ตัว", "ศูนย์บริการ หนึ่ง แห่ง"} {
		assertClean(t, text)
	}
}

// An invoice prints product barcodes and the seller's juristic tax ID. Neither is a person.
func TestInvoiceBarcodeAndJuristicTaxIDPass(t *testing.T) {
	const barcode = "8850990000069" // GS1 Thailand EAN-13
	if thaiID(barcode[:12]) != barcode {
		t.Fatal("the barcode must also pass Mod-11, or this test proves nothing")
	}
	assertClean(t, "ใบกำกับภาษี เลขประจำตัวผู้เสียภาษี 0105559012342 สำนักงานใหญ่\n"+
		"บาร์โค้ด "+barcode+" ยาพาราเซตามอล 500 มก. 2 กล่อง 120.00 บาท")
}

// Item 271 (AU3 finding 1): the vision JSON key "taxId" and the buyer label
// เลขประจำตัวผู้เสียภาษีผู้ซื้อ are not tax-ID labels, so only the number's shape
// decides. A juristic ID passes; a person's ID, including the 00… and 0…89… series
// DOPA issues to migrant and stateless persons, stays blocked. The 00… numbers the
// demo pack prints as vendor tax IDs are in that person series, so its two AU3
// documents stay blocked: the fix belongs in the demo-pack generator, not the gate.
func TestTaxIDOutsideTaxLabels(t *testing.T) {
	forms := map[string]func(id string) Field{
		"vision json": func(id string) Field {
			return Field{Name: "vision_fields", Text: `{"vendor":"บริษัท สาธิต จำกัด","taxId":"` + id + `","totalSatang":12000}`}
		},
		"buyer label": func(id string) Field {
			return Field{Name: "ocr_text", Text: "ผู้ซื้อ: โรงพยาบาลสาธิต\nเลขประจำตัวผู้เสียภาษีผู้ซื้อ: " + id + "\nสาขาผู้ซื้อ: สำนักงานใหญ่"}
		},
	}
	for form, field := range forms {
		for _, id := range []string{thaiID("010555901234"), thaiID("099400016301")} { // DBD company, RD-issued
			if err := Check(field(id)); err != nil {
				t.Errorf("%s: juristic %s refused: %v", form, id, err)
			}
		}
		for _, id := range []string{
			thaiID("110170023070"), // Thai national: the patient printed as the buyer
			thaiID("000990000007"), // 00…: migrant series (the demo pack's vendor tax ID)
			thaiID("010058900001"), // 0…89…: stateless series
		} {
			if Check(field(id)) == nil {
				t.Errorf("%s: person %s passed the gate", form, id)
			}
		}
	}

	// The two AU3 documents, checked the way the OCR handler checks them.
	for name, fs := range map[string][]Field{
		"TI-00020.pdf.png": {{Name: "ocr_text", Text: "โทร 0-2000-1333 เลขประจำตัวผู้เสียภาษีอากร 0009900000048 สำนักงานใหญ่\n" +
			"ผู้ซื้อ: โรงพยาบาลสาธิตนครธารา\nเลขประจำตัวผู้เสียภาษีผู้ซื้อ: 0009900009991\nสาขาผู้ซื้อ: สำนักงานใหญ่\n" +
			"อ้างอิงใบสั่งซื้อ: PO-2569-0014\nกระดาษบันทึก ECG\nข้อมูลสาธิต (synthetic demo) - ไม่ใช่ข้อมูลผู้ป่วยจริง"}},
		"receipt.png": {
			{Name: "ocr_text", Text: "บริษัท ตัวอย่างไอที จำกัด\nใบเสร็จรับเงิน/ใบกำกับภาษีอย่างย่อ\nTAX ID 0009900000072 (สำนักงานใหญ่)\n" +
				"เลขที่ RC7-00007 POS#4\nวันที่ 9 พ.ย. 2569 พนักงาน 31\nVAT 7%\nTOTAL 120,579.91"},
			{Name: "vision_fields", Text: `{"vendor":"บริษัท ตัวอย่างไอที จำกัด","taxId":"0009900000072","totalSatang":12057991}`},
		},
	} {
		if Check(fs...) == nil {
			t.Errorf("AU3 %s passed: its 00… tax ID is in the migrant-person series", name)
		}
	}
}

// Item 271 follow-up: DBD reissued 138 company numbers that equalled a non-Thai
// person's ID (digits 6-7 00 or 89, digit 8 0), setting digit 8 to 1. Unlabelled,
// the old 00 shape and every 0…89… number are persons, in OCR text, vision JSON and
// ASR runs a misheard word splits; the reissued 00 shape and companies pass.
func TestDBDPersonSeries(t *testing.T) {
	forms := map[string]func(id string) Field{
		"vision json": func(id string) Field { return Field{Name: "vision_fields", Text: `{"taxId":"` + id + `"}`} },
		"plain text": func(id string) Field {
			return Field{Name: "ocr_text", Text: "ผู้ซื้อ " + id + " สำนักงานใหญ่"}
		},
		"broken run": func(id string) Field {
			return Field{Name: "ocr_text", Text: "ผู้ซื้อ " + id[:7] + "อ้า" + id[7:]}
		},
	}
	for form, field := range forms {
		// DBD notice: old 00 number, old 89 number, and its reissue (89 stays blocked at any digit 8).
		for _, id := range []string{"0102000000036", "0102489000011", "0102489100016"} {
			if Check(field(id)) == nil {
				t.Errorf("%s: person-series %s passed the gate", form, id)
			}
		}
		for _, id := range []string{"0102000100014", "0105559012342"} { // reissue of 0102000000036, company
			if err := Check(field(id)); err != nil {
				t.Errorf("%s: company %s refused: %v", form, id, err)
			}
		}
	}
	// After a tax label the number passes, as review-970 keeps for sole proprietors.
	if err := Check(Field{Name: "ocr_text", Text: "ห้างหุ้นส่วนสามัญนิติบุคคล ย่งง้วนฮง เลขประจำตัวผู้เสียภาษีอากร 0102489100016"}); err != nil {
		t.Errorf("labelled reissue refused: %v", err)
	}
}

// Codex review of item 271: a phone-shaped first group (020200000…) and a speech
// window after an ID keyword each exempted the whole number; the person series is
// blocked there as everywhere else, and a company number still passes.
func TestPersonSeriesInSplitAndSpokenNumbers(t *testing.T) {
	for _, tc := range []struct {
		id     string
		person bool
	}{
		{"0202000000035", true}, {"0202489100015", true}, // DBD 00 0… and 89 series
		{"0105559012342", false}, {"0102000100014", false}, // companies
		{"0202489100016", false}, // serial: fails the checksum (check digit 5)
	} {
		for _, f := range []Field{
			{Name: "ocr_text", Text: "ผู้ซื้อ " + tc.id[:9] + "อ้า" + tc.id[9:]},
			{Name: "transcript", Text: "เลขบัตรประชาชน " + tc.id[:4] + " เจบ " + tc.id[4:], Spoken: true},
			{Name: "transcript", Text: "SN " + tc.id, Spoken: true},
		} {
			if err := Check(f); (err != nil) != tc.person {
				t.Errorf("%q spoken=%v: blocked=%v, want %v", f.Text, f.Spoken, err != nil, tc.person)
			}
		}
	}
}
