package phiguard

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// Every input review-970 found getting through is refused. The IDs are made-up
// numbers chosen to pass the Mod-11 digit, never a real person's.
func TestCheckRefusesReviewBypasses(t *testing.T) {
	for i, s := range []string{
		"เลข 1.1017.00230.70.8",
		"id 1/1017/00230/70/8",
		"id 1  1017  00230  70  8",
		"หนึ่ง หนึ่ง ศูนย์ 1700230708",
		"เลขประจำตัวผู้ป่วย 6612345",
		"รหัสผู้ป่วย 6612345",
		"ส่งต่อ 6612345/67 พรุ่งนี้",
		"คนไข้ John Smith",
		"ผู้ป่วยJohn Smith",
		"AN 691210-0001",
		"AN: 6612345",
		"ร้านป้าแดง ลูกค้า 1101700230708 ยอด 120.00",
		"Tax ID: n/a ; เลขบัตรประชาชนผู้ป่วย 1101700230708",
		"tax no. ok, id 1101700230708",
		"tin can 1101700230708",
		"Tax ID 3109900123453 ผู้ป่วย 1101700230708",
	} {
		if Check(Field{Name: "t", Text: s}) == nil {
			t.Errorf("case %d passed the gate", i)
		}
	}
}

// Every input review-970 found wrongly refused passes.
func TestCheckPassesReceiptsAndDocumentNumbers(t *testing.T) {
	for i, s := range []string{
		// Sole proprietor: a personal 13-digit number printed as the shop's tax ID.
		"ร้านป้าแดง เลขประจำตัวผู้เสียภาษี 1101700230708 ยอดรวม 120.00",
		"Tax ID: 3109900123453 ร้านมะลิ",
		"TIN 1-1017-00230-70-8 total 55.00",
		// Company receipt.
		"บริษัท สาธิต จำกัด เลขประจำตัวผู้เสียภาษีอากร 0105559012342 สำนักงานใหญ่",
		// Document numbers.
		"Invoice AN-2024001 ยอด 500.00",
		"PO No. A.N. 5531",
		"AN 2024 report",
		"ใบลาป่วย แนบใบรับรองแพทย์ ลาได้กี่วัน",
	} {
		if err := Check(Field{Name: "t", Text: s}); err != nil {
			t.Errorf("case %d refused: %v", i, err)
		}
	}
}

// Ordinary words around ผู้ป่วย, คนไข้ and patient, and the whole hospital-demo
// knowledge pack (questions, titles and article bodies), never trip the gate.
func TestCheckPassesOrdinaryPhrasesAndHospitalDemoPack(t *testing.T) {
	phrases := []string{
		"ผู้ป่วยนอก", "ผู้ป่วยใน", "ผู้ป่วยฉุกเฉิน", "ผู้ป่วยทุกราย", "ผู้ป่วยติดเตียง", "ผู้ป่วยวิกฤต",
		"ผู้ป่วยเด็ก", "ผู้ป่วยสูงอายุ", "ผู้ป่วยเบาหวาน", "ผู้ป่วยโรคไต", "ผู้ป่วยรายใหม่", "ผู้ป่วยนัด",
		"ผู้ป่วยส่งต่อ", "ผู้ป่วยแพ้ยา", "ผู้ป่วยนอนเตียง", "ผู้ป่วยที่เดินไม่ได้", "หอผู้ป่วยใน ชั้น 2",
		"คนไข้นอก", "คนไข้ใน", "คนไข้ใหม่", "คนไข้นัด", "คนไข้ทุกคน", "ญาติคนไข้", "คนไข้ติดเตียง",
		"การส่งต่อผู้ป่วย", "ความปลอดภัยของผู้ป่วย", "สิทธิผู้ป่วย", "ผู้ป่วยติดเชื้อ", "ผู้ป่วยแยกโรค",
		"patient safety", "patient care", "Patient Safety Goals", "Patient Care Team", "patient transfer",
		"patient rights", "Patient Identification policy", "patient experience", "outpatient clinic",
		"inpatient ward", "patient flow", "patient education", "Patient Satisfaction Survey",
		"ผู้ป่วย COVID-19", "ผู้ป่วย 3 ราย", "คนไข้ 20 คนต่อวัน",
	}
	for i, s := range phrases {
		if err := Check(Field{Name: "t", Text: s}); err != nil {
			t.Errorf("phrase %d %q refused: %v", i, s, err)
		}
	}
	files, _ := filepath.Glob("../../../scripts/seed/hospital-demo/articles/*.json")
	files = append(files, "../../../scripts/seed/hospital-demo/eval.json")
	n := 0
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		var walk func(any)
		walk = func(v any) {
			switch x := v.(type) {
			case string:
				n++
				if err := Check(Field{Name: "pack", Text: x}); err != nil {
					t.Errorf("%s: %q refused: %v", filepath.Base(path), x, err)
				}
			case []any:
				for _, e := range x {
					walk(e)
				}
			case map[string]any:
				for _, e := range x {
					walk(e)
				}
			}
		}
		walk(v)
	}
	if n < 100 {
		t.Fatalf("read only %d strings from the pack", n)
	}
}

func TestValidHospitalNumber(t *testing.T) {
	for s, want := range map[string]bool{"12345/66": true, "691210-0001": true, "5531": false, "2024": false, "12345678901": false} {
		if ValidHospitalNumber(s) != want {
			t.Errorf("%s: want %v", s, want)
		}
	}
}
