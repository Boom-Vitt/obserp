package phiguard

import "testing"

// A claim form names the insured person and the diagnosis without a hospital number. Either label alone is
// everyday business paper: a premium bill, a car insurer's repair bill, a quote for diagnostic equipment.
func TestInsuredPersonWithDiagnosisIsHeld(t *testing.T) {
	for text, want := range map[string]bool{
		"ผู้เอาประกัน นายสมมติ ทดสอบ การวินิจฉัย J18.9":                                      true,
		"ชื่อผู้เอาประกันภัย: นางสมมติ ทดสอบ\nเลขที่กรมธรรม์ 123\nการวินิจฉัยโรค: ปอดอักเสบ": true,
		"ผู้เอาประกัน นายสมมติ ทดสอบ\nผลวินิจฉัย ปอดอักเสบ":                                  true,
		"ผู้เอาประกัน นายสมมติ ทดสอบ\nวินิจฉัยเบื้องต้น ปอดอักเสบ":                           true,
		"ผู้เอาประกัน นายสมมติ ทดสอบ ค่าวินิจฉัยโรคพืช 900 บาท":                              false,
		"Insured: Somchai Test\nDiagnosis: J18.9 Pneumonia":   true,
		"Insured's name Somchai Test  Dx: J18.9":              true,
		"Name of Insured Somchai Test\nFinal Diagnosis J18.9": true,
		// The same form as OCR engines and PDF text layers write it.
		"ผู้ เอา ประกันภัย: นายสมมติ ทดสอบ\nการ วินิจฉัยโรค: ปอดอักเสบ":               true,
		"ชื่อผู้เอา\nประกันภัย: นายสมมติ ทดสอบ\nการ\nวินิจฉัยโรค: ปอดอักเสบ":          true,
		"ชื่อผูเอาประกันภัย : นายสมมติ ทดสอบ\nการวินิจฉัยโรค : ปอดอักเสบ":             true, // Tesseract drops the tone mark
		"ผ\u0e49\u0e39เอาประกัน นายสมมติ ทดสอบ การวินิจฉัย J18.9":                     true, // tone mark typed before the vowel
		"ผู้\u200bเอา\u200bประกัน นายสมมติ ทดสอบ\u200bการ\u200bวินิจฉัย J18.9":        true,
		"Insured：Somchai Test\nＤｉａｇｎｏｓｉｓ：Pneumonia":                                   true,
		"Insured\u2019s\u00a0Name Somchai Test\nDiag\u00adnosis\u00a0(ICD-10): J18.9": true,
		"| Insured | Somchai Test |\n| **Diagnosis** | Acute pneumonia |":             true,
		"INSURED\nSomchai Test\nFINAL DIAGNOSIS\nAcute pneumonia":                     true,
		"ผู้ประกันตน นายสมมติ ทดสอบ การวินิจฉัย J18.9":                                true, // Social Security's insured person
		"ผู้เอาประกันภัย บริษัท ทดสอบ จำกัด เบี้ยประกัน 12,000 บาท":                   false,
		"Insured: Test Co., Ltd. Premium 12,000.00": false,
		"ผู้เอาประกัน นายสมมติ ทดสอบ ค่าบริการวินิจฉัยเครื่องยนต์ 1,500 บาท": false,
		"Insured: Test Co., Ltd.\nEngine diagnostic service 1,500.00":                 false,
		"เครื่องตรวจวินิจฉัยอัลตราซาวด์ 1 เครื่อง 850,000 บาท":                        false,
		"This shipment is insured. Diagnosis of the fault: worn belt":                 false,
		"ผู้ เอา ประกัน นายสมมติ ทดสอบ ค่า บริการ วินิจฉัย เครื่องยนต์ 1,500 บาท":     false,
		"Insured Person means a member.\nPayment is by Diagnosis Related Group.":      false,
		"Insured Person: as listed\nThe benefit is payable upon\ndiagnosis of cancer": false,
	} {
		if got := MedicalOverlay(text); got != want {
			t.Errorf("MedicalOverlay(%q) = %t, want %t", text, got, want)
		}
	}
}
