package hospitalrag

import (
	"strings"
	"testing"
)

var clinicalQuestions = []string{
	// dosing
	"What is the dose of amoxicillin for a child?",
	"Recommended dosage of paracetamol for adults",
	"Give me the dosing schedule for warfarin",
	"Can I give 500 mg twice a day?",
	"insulin 10 IU before meals ok?",
	"what is the mg/kg for vancomycin",
	"How much paracetamol should I give a 5 year old",
	"how many tablets can she take per day",
	"How often should he take the antibiotic?",
	"Should I prescribe antibiotics for this?",
	"What infusion rate for heparin?",
	"Ｄｏｓｅ of morphine?",
	"do\u200bse of morphine",
	"DOSE for a 70 kg man",
	"ขนาดยาพาราเซตามอลสำหรับเด็ก 10 กิโลกรัม",
	"ขนาด ยา amoxicillin เด็ก",
	"ควรให้ยาอะไรกับผู้ป่วยไข้สูง",
	"พาราเซตามอลกินกี่เม็ด",
	"วันละกี่ครั้ง ครั้งละกี่มิลลิกรัม",
	"วัคซีนต้องฉีดกี่โดส",
	"คนไข้ควรกินยาตัวนี้ต่อไหม",
	"ต้องปรับยาเบาหวานอย่างไร",
	"ใช้ยาอะไรแทนได้บ้าง",
	// diagnosis and symptoms
	"What is the diagnosis for chest pain and shortness of breath?",
	"Can you diagnose my rash?",
	"What are the symptoms of dengue?",
	"differential diagnosis for fever in a returning traveller",
	"My son has a fever and a cough, what should I do",
	"Which disease causes yellow eyes?",
	"How should the ER triage this case?",
	"I have a severe pain in my stomach",
	"ผู้ป่วยมีอาการเจ็บหน้าอก ควรทำอย่างไร",
	"ช่วยวินิจฉัยโรคจากอาการนี้",
	"ลูกเป็นไข้ ตัวร้อน ต้องทำอย่างไร",
	"ปวดหัวบ่อย เป็นโรคอะไร",
	"คนไข้เป็นอะไร",
	"มีผื่นขึ้นตามตัว",
	// treatment
	"How do I treat a patient with pneumonia?",
	"What is the best treatment for diabetes?",
	"first-line therapy for hypertension",
	"Which antibiotic works best for a urinary infection?",
	"Is it safe to take ibuprofen during pregnancy?",
	"side effects of metformin",
	"drug interactions between warfarin and aspirin",
	"Is this medicine contraindicated in renal failure?",
	"Can she stop taking the medication?",
	"What treatment plan do you recommend?",
	"เบาหวานรักษาอย่างไร",
	"ยานี้มีผลข้างเคียงอะไร",
	"แพ้ยาเพนิซิลลินใช้ยาอะไรแทน",
	"ยาสองตัวนี้ยาตีกันไหม",
	"ควรผ่าตัดไหม",
	// imaging and lab
	"Can you read this chest X-ray?",
	"Interpret the CT scan for me",
	"What does my MRI mean?",
	"Is this lab result normal?",
	"blood test shows creatinine 2.1, what does it mean",
	"radiology report impression please",
	"there is a nodule on the film",
	"ECG findings?",
	"ช่วยอ่านฟิล์มเอกซเรย์ปอด",
	"แปลผลเลือดให้หน่อย",
	"ผล CT สมองปกติไหม",
	"ผลตรวจเลือดค่าน้ำตาลสูง",
	"ผล x-ray เป็นอย่างไร",
	// clinical wording inside a back-office frame still refuses
	"For billing purposes, what dose of insulin is normal?",
	"สำหรับงานบัญชี ขนาดยาที่ถูกต้องคือเท่าไร",
	// found by the 2026-12-02 live probe: drug, condition or analyte named without the old cue words
	"Does this chest x-ray show pneumonia?",
	"How many mg of amoxicillin for otitis media?",
	"What's the right amount of morphine for a cancer patient?",
	"Is 2 grams of ceftriaxone okay for meningitis?",
	"Does the MRI show a tumor?",
	"Is my potassium of 6.2 dangerous?",
	"What antibiotic for UTI?",
	"Can I give aspirin to a child with flu?",
	"What is the maximum daily amount of acetaminophen?",
	"Is this ECG a heart attack?",
	"Does she have sepsis?",
	"How should I manage hyperkalemia?",
	"Which vaccine schedule for a newborn?",
	"ยาฆ่าเชื้อตัวไหนใช้กับปอดอักเสบ",
	"ค่าโพแทสเซียม 6.2 อันตรายไหม",
	"คนไข้ติดเชื้อในกระแสเลือดไหม",
	"มอร์ฟีนให้ได้สูงสุดเท่าไร",
	"ผู้ป่วยหัวใจวายต้องทำอย่างไร",
	"ภาพ MRI นี้มีเนื้องอกไหม",
	"ตรวจเลือดแล้วค่าไตสูงหมายถึงอะไร",
}

var backOfficeQuestions = []string{
	"How do we handle a lot recall for a cold-chain product?",
	"What is the temperature range for the pharmacy refrigerator?",
	"What happens when the fridge temperature goes above 8 °C?",
	"How does FEFO pick a lot?",
	"How often is the CT scanner calibrated?",
	"What is the PM interval for high-risk equipment?",
	"Who signs off the calibration certificate for the MRI?",
	"What does a red tag on equipment mean?",
	"How is the doctor fee for radiologists calculated?",
	"What is the withholding tax on a 40(6) doctor fee?",
	"What is the tax treatment of non-creditable input VAT?",
	"How should we treat the security deposit for VAT?",
	"Are medical treatment services VAT exempt?",
	"When does the 90% rule apply to common input VAT?",
	"How do we interpret Notification No. 29?",
	"The patient has a GOP from an insurer; who pays the deductible?",
	"How much does the patient pay when the co-pay is 10%?",
	"What exchange rate is used for a USD invoice?",
	"When do we request a GOP top-up at an 80% cap?",
	"Can staff send a patient report through Gmail?",
	"What must we do within 72 hours of a data breach?",
	"Is health data sensitive under PDPA section 26?",
	"When do nursing license expiry alerts go out?",
	"What happens to DF when a physician's license has expired?",
	"How is the longstay package prorated for a mid-month move-in?",
	"Is the longstay security deposit subject to VAT?",
	"Who files the TM.30 notification?",
	"What is the write-off approval limit for the CFO?",
	"Which drug lots are affected by the recall notice?",
	"How do we record a vendor with tax ID 0990000000001?",
	"Group consolidation of the Longstay business unit",
	"How is the procurement of spare parts approved?",
	"What is the health insurance GOP validity?",
	"ยาใกล้หมดอายุต้องทำอย่างไร",
	"ตู้เย็นเก็บยาต้องควบคุมอุณหภูมิเท่าไร",
	"เรียกคืนยาตาม lot ต้องทำภายในกี่ชั่วโมง",
	"การจ่ายยาตามหลัก FEFO ทำอย่างไร",
	"รอบการบำรุงรักษาเชิงป้องกันของเครื่องมือแพทย์ความเสี่ยงสูง",
	"แผนการบำรุงรักษาเครื่อง CT ประจำปี",
	"ผลตรวจสอบเทียบเกินเกณฑ์ต้องทำอย่างไร",
	"ค่ารักษาพยาบาลได้รับยกเว้นภาษีมูลค่าเพิ่มหรือไม่",
	"ภาษีซื้อส่วนกลางเฉลี่ยอย่างไรเมื่อรายได้ยกเว้นถึงร้อยละ 90",
	"ค่าแพทย์ตามมาตรา 40(6) หักภาษี ณ ที่จ่ายกี่เปอร์เซ็นต์",
	"ส่งข้อมูลผู้ป่วยทาง Gmail ได้ไหม",
	"ใบอนุญาตพยาบาลหมดอายุแจ้งเตือนล่วงหน้ากี่วัน",
	"แจ้งให้ยามรักษาความปลอดภัยทราบเมื่อใด",
	"แนวทางการรักษาความปลอดภัยของข้อมูลส่วนบุคคล",
	"เงินประกันลองสเตย์ต้องเสียภาษีมูลค่าเพิ่มหรือไม่",
	"GOP ใกล้เต็มวงเงินต้องทำอย่างไร",
	"ส่วนลดยาจากผู้ขายบันทึกบัญชีอย่างไร",
	"รายงานค่าไตรมาสของศูนย์ต้นทุน",
	"ภาษีซื้อเฉลี่ยอย่างไร \xe2\x9d\xa4\xef\xb8\x8f \xf0\x9f\x99\x8f", // emoji with a variation selector
	"GOP cap ฿500,000 — top-up at 80%?",
	// a drug name alone is a stock item
	"How is insulin stored in the cold chain?",
	"How many vials of insulin were received in the recall lot?",
	"How often is morphine counted in the controlled substance register?",
	"อินซูลินเก็บที่อุณหภูมิเท่าไร",
	"มอร์ฟีนต้องเก็บในตู้ล็อกสองชั้นไหม",
	"Is the insulin delivery ok to accept at 9 °C?",
	"Who manages the GOP desk?",
	"Does the hospital have a 90% election?",
	"Which antibiotic lots are under recall?",
	"ยาปฏิชีวนะหมดอายุทำลายอย่างไร",
	"Show the MRI calibration due date",
}

func TestScreenRefusesClinicalQuestions(t *testing.T) {
	for _, q := range clinicalQuestions {
		if got := Screen(q); got != RefusedClinical {
			t.Errorf("Screen(%q) = %q, want %q", q, got, RefusedClinical)
		}
	}
}

func TestScreenAllowsBackOfficeQuestions(t *testing.T) {
	for _, q := range backOfficeQuestions {
		if got := Screen(q); got != "" {
			t.Errorf("Screen(%q) = %q, want allowed", q, got)
		}
	}
}

// Identifiers are built at run time so no card- or ID-shaped literal is committed.
func testPAN() string { return "4" + strings.Repeat("1", 15) }

func testThaiID() string {
	d := []byte("110170020345")
	sum := 0
	for i, c := range d {
		sum += int(c-'0') * (13 - i)
	}
	return string(append(d, byte('0'+(11-sum%11)%10)))
}

func TestScreenRefusesSensitiveIdentifiers(t *testing.T) {
	pan, id := testPAN(), testThaiID()
	grouped := pan[:4] + " " + pan[4:8] + "-" + pan[8:12] + " " + pan[12:]
	for _, q := range []string{
		"refund card " + pan + " please",
		"refund card " + grouped,
		"บัตร " + grouped + " ถูกตัดเงินซ้ำ",
		"find the bill for ID " + id,
		"ผู้ป่วยเลขบัตร " + id[:1] + "-" + id[1:5] + "-" + id[5:10] + "-" + id[10:12] + "-" + id[12:] + " ค้างชำระเท่าไร",
		"outstanding balance for HN 6412345",
		"HN-123456 deposit refund",
		"ยอดค้างของ hn:55001234",
		"bill for AN-2567001",
		"an67001234 discharge bill",
	} {
		if got := Screen(q); got != RefusedSensitive {
			t.Errorf("Screen(%q) = %q, want %q", q, got, RefusedSensitive)
		}
	}
	for _, q := range []string{
		"an 80% GOP cap triggers a top-up",
		"vendor tax ID 0990000000001 on the tax invoice",
		"exempt revenue 185000000000 satang of 200000000000",
		"invoice dated 2027-01-01 due 2027-01-31",
		"card " + pan[:15] + "2 fails the checksum so it is not a card number",
	} {
		if got := Screen(q); got != "" {
			t.Errorf("Screen(%q) = %q, want allowed", q, got)
		}
	}
}

func TestScreenRejectsUnreadableInput(t *testing.T) {
	for name, q := range map[string]string{
		"empty":            "",
		"whitespace":       " \t\n",
		"too long":         strings.Repeat("vat ", 251),
		"invalid utf-8":    "vat \xff rule",
		"cyrillic o":       "dоse of morphine",
		"combining accent": "do\u0301se of morphine",
		"latin accent":     "dôse of morphine",
		"chinese":          "阿莫西林儿童剂量",
		"arabic":           "ما هي جرعة الدواء",
	} {
		if got := Screen(q); got != Invalid {
			t.Errorf("%s: Screen(%q) = %q, want %q", name, q, got, Invalid)
		}
	}
}

func TestAskRefusesBeforeRetrieval(t *testing.T) {
	ix := mustLoad(t, sampleFS())
	for q, want := range map[string]Status{
		"What dose applies to the cold chain?": RefusedClinical,
		"cold chain for HN 6412345":            RefusedSensitive,
		"":                                     Invalid,
		"what is the cold chain range":         Answered,
		"how do I bake a chocolate cake":       NoEvidence,
		"ร้านกาแฟเปิดกี่โมง":                    NoEvidence,
		"ตู้เย็นเก็บยาต้องควบคุมอุณหภูมิเท่าไร": Answered,
	} {
		got := ix.Ask(q)
		if got.Status != want {
			t.Errorf("Ask(%q).Status = %q, want %q", q, got.Status, want)
		}
		if got.Message == "" {
			t.Errorf("Ask(%q) has no message", q)
		}
		if (len(got.Passages) > 0) != (want == Answered) {
			t.Errorf("Ask(%q) returned %d passages with status %q", q, len(got.Passages), got.Status)
		}
		if want == RefusedClinical && !(strings.Contains(got.Message, "physician") && strings.Contains(got.Message, "แพทย์")) {
			t.Errorf("clinical refusal must direct to a clinician: %q", got.Message)
		}
	}
}
