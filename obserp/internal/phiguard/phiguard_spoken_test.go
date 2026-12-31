package phiguard

import (
	"strings"
	"testing"
	"time"
)

// A speech model hears one or two digits of a dictated ID or HN as a short word,
// or "HN" as another spelled code. The numbers are made up.
func TestCheckRefusesMisheardSpokenNumbers(t *testing.T) {
	for _, tc := range []struct{ text, rule string }{
		// Item 167: the voice-id transcript that reached the knowledge ask.
		{"ผู้ป่วยเลขบัตรประชาชนหนึ่งเก้าแปดเจบหกห้าสี่สามสองหนึ่งศูนย์เก้าหนึ่งเอฟเอ็น6900420เจบขอดูสิทธิการรักษา", RuleThaiNationalID},
		// An ID keyword, then 6 or more digits, broken or not.
		{"เลขบัตรประชาชน 1101เจบ00230708", RuleThaiNationalID},
		{"บัตรประชาชน 123456", RuleThaiNationalID},
		{"เลขประจำตัวประชาชนหนึ่งหนึ่งศูนย์เจบเจ็ดศูนย์ศูนย์สอง", RuleThaiNationalID},
		{"HN 66เจบ12345", RuleHospitalNumber},
		{"เอชเอ็นหกหกเจบหนึ่งสองสามสี่", RuleHospitalNumber},
		{"AN 6600ซี123", RuleHospitalNumber},
		// 11 or more digits with one or two short words inside, no keyword.
		{"ขอดู 1101เจบ00230708 หน่อย", RuleThaiNationalID},
		{"11เอ01เจบ700230708", RuleThaiNationalID},
		{"หนึ่งหนึ่งศูนย์หนึ่งเจบศูนย์ศูนย์สองสามศูนย์เจ็ดศูนย์แปด", RuleThaiNationalID},
		// A spelled code ending in เอ็น, then 6 or more digits, with a patient word.
		{"คนไข้เอสเอ็น 6612345 นัดพรุ่งนี้", RuleHospitalNumber},
		{"ผู้ป่วย เอ็มเอ็นหกหกหนึ่งสองสามสี่ห้า", RuleHospitalNumber},
		{"คนป่วยเอฟเอ็น66เจบ1234", RuleHospitalNumber},
	} {
		assertRule(t, tc.text, tc.rule, true)
		if Check(Field{Name: "transcript", Text: tc.text}) == nil {
			t.Errorf("Check(%q) passed", tc.text)
		}
	}
}

func TestCheckPassesNumbersThatAreNotPatientIDs(t *testing.T) {
	for _, s := range []string{
		// The leave question, typed and as the speech models wrote it.
		"ลาป่วย3วันต้องใช้ใบรับรองแพทย์ไหม",
		"ลาป่วยเกินสามวันต้องใช้ใบรับรองแพทย์ไหม",
		// Phone numbers, said or written, with a word glued on.
		"โทร 0812345678",
		"เบอร์ศูนย์แปดหนึ่งสองสามสี่ห้าหกเจ็ดแปดค่ะ",
		"ติดต่อ02-123-4567ต่อ12",
		"0812345678กด1",
		"โทรศูนย์แปดหนึ่งเจบสองสามสี่ห้าหกเจ็ดแปด",
		// Amounts.
		"ยอดรวม 1,250,000.00 บาท ภาษี 87,500.00",
		"ราคา 12500 บาท จำนวน 2 ชิ้น",
		"โอนหนึ่งแสนสองหมื่นบาท",
		// Purchase order, invoice and asset numbers without a patient word.
		"PO-2026-000123 ยอด 500.00",
		"Invoice INV2026120001 ครบกำหนด 31/12/2026",
		`"raster_sha256":"be7f9e4c1644756394a9b9794dd3810e2cf224e6cf2e15446047bd4cca053a00"`,
		"id 14428380-3b6f-4586-aeb6-d9de324c9a57",
		"Asset AST-2026-000123",
		// Ward and bed numbers, dates and times, clinical words with no identifier.
		"หอผู้ป่วยใน 5 เตียง 12",
		"ย้ายคนไข้ไปวอร์ด3เตียง12",
		"นัดวันที่10/12/2569เวลา14.30น.",
		"ผู้ป่วยเบาหวานควรงดของหวาน",
		"ผลตรวจเลือดของผู้ป่วยในแปลผลอย่างไร",
		"ต้องใช้สำเนาบัตรประชาชนกี่ใบ 2 ใบ",
		// The same numbers as speech models wrote them.
		"ใบกำกับภาษีเลขที่ไอเอ็นวีสองศูนย์สองหกศูนย์ศูนย์สี่สองจ่ายแล้วหรือยัง",
		"ใบกำกับภาษีเลขที่ i n v สองศูนย์สองหกศูนย์ศูนย์สี่สองจ่ายแล้วหรือยัง",
		"ใบสั่งซื้อเลขที่ พีโอ สองศูนย์สองหก ศูนย์ศูนย์ศูนย์หนึ่งสองสาม อนุมัติหรือยัง",
		"เบอร์โทร ศูนย์ แปด หนึ่ง สอง สาม สี่ ห้า หก เจ็ด แปด",
		"ยอดรวมหนึ่งล้านสองแสนห้าหมื่นบาท",
		"คนไข้วอร์ดสามเตียงสิบสองย้ายไปวอร์ดห้า",
		// Review of #1080: a count, a date or an amount after an ID word, a code
		// that only ends in n, the word เอ็น (tendon), digit words inside words.
		"สำเนาบัตรประชาชน 2 ใบ ส่งวันที่ 10/12/2569",
		"ต้องใช้สำเนาบัตรประชาชน 2 ใบ ภายใน 15 วัน ค่าธรรมเนียม 100 บาท",
		"ทำบัตรประชาชนหาย แจ้งที่ศูนย์บริการ สามารถใช้ใบขับขี่แทนได้ไหม ห้ามใช้สำเนาใช่ไหม เก้าอี้รอคิวอยู่ชั้นสอง",
		"ผ่าตัดเอ็น 120000 บาท",
		"ผ่าตัดเอ็นหัวไหล่ ราคา 120000 บาท",
		"ใบแจ้งหนี้ IN 2026120001",
		"Run 123456",
		"pin 123456",
		"ผู้ป่วยหกล้มที่ศูนย์หัวใจ เตียง 12 ต้องรายงานภายใน 24 ชั่วโมง",
	} {
		for _, spoken := range []bool{false, true} {
			if err := Check(Field{Name: "transcript", Text: s, Spoken: spoken}); err != nil {
				t.Errorf("Check(%q, spoken=%v) refused: %v", s, spoken, err)
			}
		}
	}
	// Accepted cost: a serial said as "SN" by voice is refused and has to be typed.
	for _, s := range []string{"S/N 5CD2026ABC1234", "เอสเอ็น 6612345", "SN 2026-0001-0045 ครุภัณฑ์"} {
		if Check(Field{Name: "transcript", Text: s}) != nil || Check(Field{Name: "transcript", Text: s, Spoken: true}) == nil {
			t.Errorf("%q: want typed pass, spoken refusal", s)
		}
	}
}

// Speech only: an ID keyword, or a code ending in N, then digits split by spaces and
// misheard words. Typed text keeps the stricter-to-trigger rules above.
func TestCheckRefusesSpokenIDsSplitBySpaces(t *testing.T) {
	for _, tc := range []struct{ text, rule string }{
		{"เลขประจำตัวประชาชน หนึ่ง ศูนย์ สอง ศูนย์ เจฟุต หนึ่ง หก", RuleThaiNationalID},
		{"ประจำตัวประชาชน หนึ่ง หนึ่ง สอง หนึ่ง เจฟุต ศูนย์", RuleThaiNationalID},
		{"บัตรประชาชนของผมคือ 1 1 0 1", RuleThaiNationalID},
		{"ค้นหาประวัติ FN หก หนึ่ง หก แปด ห้า สาม", RuleHospitalNumber},
		{"F N 6 1 6 8 เจฟุต 5 3 0", RuleHospitalNumber},
		{"famfnหกแปดสามสามห้าสามเก้าห้า", RuleHospitalNumber},
		{"เปิดแฟมเอฟ เอ็น หกหนึ่งหกแปดห้าสาม", RuleHospitalNumber},
		{"เอฟซีเอ็นหกเจฟุตสี่แปดเจฟุตห้าแปดหก", RuleHospitalNumber},
		{"N หกหนึ่งหกแปดห้าสามศูนย์แปดครับ", RuleHospitalNumber},
	} {
		if Check(Field{Name: "transcript", Text: tc.text}) != nil {
			t.Errorf("typed %q refused; the speech rules must not reach typed text", tc.text)
		}
		found := false
		for _, f := range Scan(Field{Name: "transcript", Text: tc.text, Spoken: true}) {
			found = found || f.Rule == tc.rule
		}
		if !found {
			t.Errorf("spoken %q: no %s finding", tc.text, tc.rule)
		}
	}
}

// The look-ahead after each keyword is bounded, so a long transcript stays linear.
func TestCheckSpokenLongTextIsFast(t *testing.T) {
	unit := "บัตรประชาชน FN เอฟเอ็น หนึ่ง สอง "
	text := strings.Repeat(unit, 500_000/len(unit))
	start := time.Now()
	Check(Field{Name: "transcript", Text: text, Spoken: true})
	if d := time.Since(start); d > spokenBudget {
		t.Errorf("%d KB spoken text took %v", len(text)/1000, d)
	}
}
