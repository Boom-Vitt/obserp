package hospitalrag

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// golden is the regression question set of BO-GOV-001 §5.8: each question must
// be answered from the named document, with one of the named sections among
// the top passages and the quoted fact inside that passage.
var golden = []struct {
	q, doc, sections, fact string
}{
	// BO-GOV-001 scope
	{"What is the Non-SaMD rule for the ERP and its release checklist?", "BO-GOV-001", "5.2", "Medical Device Act B.E. 2551 Sec. 4"},
	{"ผู้ช่วย AI ตอบคำถามอย่างไร และมีการอ้างอิงเอกสารหรือไม่", "BO-GOV-001", "5.3", "คัดลอกตรงตามตัวอักษร"},
	{"Does the AI assistant need an internet connection or a cloud service?", "BO-GOV-001", "5.7", "no internet connection"},
	{"How is money stored and rounded in the ERP?", "BO-GOV-001", "5.9", "whole number of satang"},
	{"ERP บันทึกหมายเลขบัตรเครดิตได้หรือไม่", "BO-GOV-001|BO-GHA-001", "5.6|5.10", "รหัสอนุมัติ"},
	{"Where do I report a wrong answer from the assistant?", "BO-GOV-001", "5.10", "IT service desk"},

	// BO-FMS-001 biomedical CMMS and calibration
	{"How often is preventive maintenance done on high-risk medical equipment?", "BO-FMS-001", "5.2", "Every 6 months"},
	{"เครื่องมือแพทย์ความเสี่ยงสูงต้องทำ PM ทุกกี่เดือน", "BO-FMS-001", "5.2", "6 เดือน"},
	{"What do the green, yellow and red calibration stickers mean?", "BO-FMS-001", "5.5", "DO NOT USE"},
	{"ผลสอบเทียบเกินเกณฑ์ต้องดำเนินการอย่างไร", "BO-FMS-001", "5.6", "24"},
	{"What do we do when a manufacturer issues a field safety notice or device recall?", "BO-FMS-001", "5.8", "1 business day"},
	{"Which accreditation must an outsourced calibration laboratory hold?", "BO-FMS-001", "5.9|5.5", "ISO/IEC 17025"},
	{"How is a medical device decommissioned and its stored data wiped?", "BO-FMS-001", "5.10", "fixed-asset"},
	{"ต้นทุนใบสั่งงานซ่อมคำนวณอย่างไร", "BO-FMS-001", "6.2|8.3", "435,050"},
	{"What is the PM completion target?", "BO-FMS-001", "7|8.1|5.4", "95"},

	// BO-GHA-001 international GOP and multi-currency AR
	{"When does the ERP raise a GOP top-up task?", "BO-GHA-001", "5.4|8.5", "80%"},
	{"GOP ใกล้เต็มวงเงินต้องทำอย่างไร", "BO-GHA-001", "5.4|8.5", "80%"},
	{"How is the final bill split between the payer and the patient with a deductible and co-pay?", "BO-GHA-001", "5.5|8.4", "deductible"},
	{"Within how many days after discharge must the claim be submitted to the payer?", "BO-GHA-001", "5.6|7", "7 calendar days"},
	{"Who approves a receivable write-off of THB 50,000?", "BO-GHA-001", "5.8", "CFO"},
	{"How do we convert a USD invoice to THB satang?", "BO-GHA-001", "5.9|8.1", "rate_micro"},
	{"ลูกหนี้เงินตราต่างประเทศ ณ สิ้นเดือนต้องปรับมูลค่าอย่างไร", "BO-GHA-001", "5.9|8.6", "อัตราปิด"},
	{"How much deposit does a self-pay international patient pay before admission?", "BO-GHA-001", "5.3|8.7", "100%"},
	{"How do I convert a JPY invoice that has no decimals?", "BO-GHA-001", "8.2|5.9", "JPY"},

	// BO-PDPA-001 PDPA and Workspace Zero-PHI
	{"Is health data sensitive personal data under PDPA Section 26?", "BO-PDPA-001", "5.1", "explicit consent"},
	{"Can staff store patient information in Google Drive or send it by Gmail?", "BO-PDPA-001", "5.3", "Thailand"},
	{"ส่งข้อมูลผู้ป่วยทาง Gmail ได้หรือไม่", "BO-PDPA-001", "5.3", "Gmail"},
	{"What does the outbound DLP guard block?", "BO-PDPA-001", "5.5", "Mod-11"},
	{"What happens to ERP access when a Google Workspace account is suspended?", "BO-PDPA-001", "5.6", "15 minutes"},
	{"Can we use a public cloud AI service with hospital data?", "BO-PDPA-001|BO-GOV-001", "5.7", "cloud AI"},
	{"What do we do when PHI is found in Google Drive?", "BO-PDPA-001", "5.8", "1 hour"},
	{"Within how many hours must a personal data breach be notified to the PDPC?", "BO-PDPA-001", "5.9", "72 hours"},
	{"เหตุละเมิดข้อมูลส่วนบุคคลต้องแจ้งสำนักงานภายในกี่ชั่วโมง", "BO-PDPA-001", "5.9", "72 ชั่วโมง"},

	// BO-MMU-001 pharmacy inventory
	{"How does FEFO choose which lot to issue?", "BO-MMU-001", "5.3|3", "earliest expiry"},
	{"ยาใกล้หมดอายุต้องจัดการอย่างไร", "BO-MMU-001", "5.4|8.4", "180"},
	{"What temperature range must the cold-chain refrigerator keep and how often is it checked?", "BO-MMU-001", "5.5", "2–8 °C"},
	{"ตู้เย็นเก็บยาอุณหภูมิเกิน 8 องศาต้องทำอย่างไร", "BO-MMU-001", "5.6|5.5", "2–8 °C"},
	{"How fast must a Class I recalled lot be frozen and quarantined?", "BO-MMU-001", "5.7", "within 1 hour"},
	{"เรียกคืนยาตาม lot ต้องกักกันภายในกี่ชั่วโมง", "BO-MMU-001", "5.7", "24 ชั่วโมง"},
	{"How do we reconcile the quantity of a recalled lot?", "BO-MMU-001", "5.8|8.2", "received"},
	{"What is the minimum remaining shelf life accepted at goods receipt?", "BO-MMU-001", "5.2", "12 months"},
	{"How is expired stock destroyed and written off?", "BO-MMU-001", "5.4|8.1", "two witnesses"},
	{"How are controlled substances stored and counted?", "BO-MMU-001", "5.9", "double-lock"},

	// BO-SQE-001 license and credential tracking
	{"What counts as primary source verification of a license?", "BO-SQE-001", "5.2", "photocopy"},
	{"How long is a nursing license valid?", "BO-SQE-001", "5.3", "5 years"},
	{"ใบอนุญาตพยาบาลหมดอายุแจ้งเตือนล่วงหน้ากี่วัน", "BO-SQE-001", "5.4|8.1", "180"},
	{"What does the ERP do when a license reaches its expiry date with no verified renewal?", "BO-SQE-001", "5.5|8.2", "EXPIRED"},
	{"What evidence is needed for the RENEWAL_PENDING status?", "BO-SQE-001", "5.6|3", "receipt"},
	{"How often are physicians re-verified and reappointed?", "BO-SQE-001", "5.7|8.3", "3 years"},
	{"How are locum and visiting physicians checked before their first shift?", "BO-SQE-001", "5.8", "first shift"},
	{"ใบอนุญาตให้ดำเนินการสถานพยาบาลมีอายุถึงเมื่อใด", "BO-SQE-001", "5.9", "31 ธันวาคม"},
	{"Is DF paid for services performed after a physician's license expired?", "BO-SQE-001|BO-TAX-002", "5.5|8.2", "review hold"},

	// BO-LSW-001 longstay wellness billing
	{"How much is the longstay security deposit and is it revenue?", "BO-LSW-001", "5.2|8.4", "liability"},
	{"เงินประกันลองสเตย์ต้องเสียภาษีมูลค่าเพิ่มหรือไม่", "BO-LSW-001", "5.2|5.4|8.4|8.6", "เงินประกัน"},
	{"When is the monthly longstay invoice issued and when is it due?", "BO-LSW-001", "5.3", "25th"},
	{"When does VAT arise on an advance payment for the longstay package?", "BO-LSW-001", "5.4", "78/1"},
	{"How is longstay package revenue recognised over the month?", "BO-LSW-001", "5.5|8.3", "straight-line"},
	{"เข้าพักกลางเดือนคิดค่าแพ็กเกจตามสัดส่วนวันอย่างไร", "BO-LSW-001", "8.2|5.5", "4,387,097"},
	{"What credit does a resident get while admitted to the hospital as an inpatient?", "BO-LSW-001", "5.8|8.8", "3 consecutive nights"},
	{"How is the refund calculated when a resident terminates the contract early?", "BO-LSW-001", "5.10|8.5", "refund"},
	{"เงินประกันลองสเตย์เสีย VAT ไหม", "BO-LSW-001", "5.2|5.4|5.10|8.4|8.6", "เงินประกัน"},
	{"Who files the TM.30 notification for a foreign resident?", "BO-LSW-001", "5.1|6.2|2|4", "24 hours"},
	{"How is a bundle with a medical check-up voucher split for VAT?", "BO-LSW-001", "5.7|8.7", "stand-alone selling price"},

	// BO-TAX-001 mixed VAT and the 90% rule
	{"Are the hospital's medical treatment services exempt from VAT?", "BO-TAX-001", "5.1|3", "81(1)(ญ)"},
	{"ค่ารักษาพยาบาลได้รับยกเว้นภาษีมูลค่าเพิ่มตามมาตราใด", "BO-TAX-001", "5.1|3", "81(1)(ญ)"},
	{"Which revenue is subject to 7% VAT, such as parking, cafeteria and the retail shop?", "BO-TAX-001", "5.1", "VAT7"},
	{"When does the 90% rule apply to common input VAT?", "BO-TAX-001", "5.4|8.1|8.3", "90%"},
	{"รายได้ยกเว้นถึงร้อยละ 90 ภาษีซื้อที่ใช้ร่วมกันต้องทำอย่างไร", "BO-TAX-001", "5.4|8.1|8.3", "ร้อยละ 90"},
	{"How is common input VAT apportioned when the 90% rule does not apply?", "BO-TAX-001", "5.5|8.2", "creditable"},
	{"Is non-creditable input VAT deductible for corporate income tax?", "BO-TAX-001", "5.6", "Royal Decree No. 243"},
	{"When must the PP.30 return be filed?", "BO-TAX-001", "5.7", "15th"},
	{"ยื่นแบบ ภ.พ.30 ภายในวันที่เท่าไร", "BO-TAX-001", "5.7", "วันที่ 15"},
	{"How do we extract VAT from a VAT-inclusive parking fee?", "BO-TAX-001", "8.4|5.2", "107"},
	{"What happens when exempt revenue is 89.99% of total revenue?", "BO-TAX-001", "8.3", "89.99%"},
	{"Do we issue a tax invoice or a receipt for exempt medical services?", "BO-TAX-001", "5.2", "never a tax invoice"},
	{"ค่าจอดรถต้องออกใบกำกับภาษีไหม", "BO-TAX-001", "5.2|5.1|8.4", "ที่จอดรถ"},

	// BO-TAX-002 doctor fee accounting and withholding tax
	{"How do we classify a physician contract as Section 40(1), 40(2) or 40(6) income?", "BO-TAX-002", "5.1", "Sec. 40(6)"},
	{"What withholding tax rate applies to a Section 40(6) doctor fee?", "BO-TAX-002", "5.6|5.1|8.1", "3%"},
	{"ค่าแพทย์ตามมาตรา 40(6) หักภาษี ณ ที่จ่ายกี่เปอร์เซ็นต์", "BO-TAX-002", "5.6|5.1|8.1", "3%"},
	{"By which day is withholding tax remitted and on which PND return?", "BO-TAX-002", "5.7", "7th"},
	{"When is DF held until the insurer pays the invoice?", "BO-TAX-002", "5.5|8.3|6.1", "HELD_INSURANCE"},
	{"How is the physician share of DF computed and rounded?", "BO-TAX-002", "5.3|8.2", "share_bps"},
	{"Is the Hospital principal or agent for doctor fees under TFRS 15?", "BO-TAX-002", "5.4|8.5", "DF payable"},
	{"How is the guaranteed minimum income top-up calculated?", "BO-TAX-002", "5.8|8.4", "guarantee"},
	{"แพทย์มีประกันรายได้ขั้นต่ำ ต้องจ่ายเงินส่วนเพิ่มเท่าไร", "BO-TAX-002", "5.8|8.4", "ประกันรายได้ขั้นต่ำ"},
	{"How often are DF payment runs made?", "BO-TAX-002", "5.6", "15th"},
	{"What expense deduction applies to Section 40(6) income of the medical profession?", "BO-TAX-002", "5.9", "60%"},
	{"Is the facility-use fee charged to an independent physician subject to VAT?", "BO-TAX-002|BO-TAX-001", "5.4|5.2|5.1", "VAT7"},
}

// heldOut was written after the corpus text was frozen, so unlike golden
// (which the SOP wording was edited against) it measures how the retriever
// does on questions nobody tuned for. Do not edit an SOP to make one of these
// pass; move the question to golden and write a new one here instead.
var heldOut = []struct {
	q, doc, sections string
}{
	{"Which patient data may the ERP receive from the HIS?", "BO-GOV-001|BO-PDPA-001", "5.1|5.4"},
	{"ERP กับ HIS แบ่งหน้าที่กันอย่างไร", "BO-GOV-001", "5.1|2"},
	{"What must happen to the question set when an SOP document is revised?", "BO-GOV-001", "5.8"},
	{"ผู้ช่วย AI ทำงานได้ไหมถ้าอินเทอร์เน็ตล่ม", "BO-GOV-001", "5.7"},
	{"Who approves changing the risk class of an asset?", "BO-FMS-001", "5.2"},
	{"What tests are done before new equipment is used for the first time?", "BO-FMS-001", "5.3"},
	{"เครื่องเสียต้องแจ้งซ่อมอย่างไร และมีเครื่องสำรองให้ยืมไหม", "BO-FMS-001", "5.7"},
	{"What information goes on the asset tag and how does it link to the fixed-asset register?", "BO-FMS-001", "5.1"},
	{"What is the cost-of-service ratio for an asset?", "BO-FMS-001", "8.2|7"},
	{"สติกเกอร์สีเหลืองหมายความว่าอะไร", "BO-FMS-001", "5.5"},
	{"Can staff override the FEFO lot proposal?", "BO-MMU-001", "5.3"},
	{"ยาหมดอายุต้องทำลายอย่างไร ต้องมีพยานกี่คน", "BO-MMU-001", "5.4|8.1"},
	{"How is a cold-chain delivery checked before it is accepted?", "BO-MMU-001", "5.2"},
	{"What should be recorded after a refrigerator temperature alarm?", "BO-MMU-001", "5.6|5.5"},
	{"How often is a mock recall drill run?", "BO-MMU-001", "5.8"},
	{"ตรวจนับสต็อกยาแล้วยอดไม่ตรงต้องอนุมัติอย่างไร", "BO-MMU-001", "5.10"},
	{"What is the TMT code used for?", "BO-MMU-001", "5.1|3"},
	{"Who gets the alert 30 days before a license expires?", "BO-SQE-001", "5.4"},
	{"พยาบาลต่ออายุใบอนุญาตต้องมีหน่วยคะแนนเท่าไร", "BO-SQE-001", "5.3"},
	{"Can someone keep working while their renewal is being processed?", "BO-SQE-001", "5.6"},
	{"How long is the operating license of the hospital valid?", "BO-SQE-001", "5.9"},
	{"Who may change an expiry date in the credential record and is it logged?", "BO-SQE-001", "6.1"},
	{"แพทย์ part-time ต้องตรวจสอบใบอนุญาตก่อนเริ่มงานไหม", "BO-SQE-001", "5.8"},
	{"What does a written cost estimate for an international patient include?", "BO-GHA-001", "5.1"},
	{"ผู้ป่วยต่างชาติไม่มี GOP รับเข้านอนโรงพยาบาลได้ไหม", "BO-GHA-001", "5.3"},
	{"What happens when a payer is more than 90 days overdue?", "BO-GHA-001", "5.7"},
	{"How are bank charges deducted by the remitting bank recorded?", "BO-GHA-001", "5.10|8.8"},
	{"KWD มีทศนิยมกี่ตำแหน่ง แปลงเป็นบาทอย่างไร", "BO-GHA-001", "8.3|5.9"},
	{"Which exchange rate is used when the payer pays the invoice?", "BO-GHA-001", "5.9|8.1"},
	{"How are medical reports sent to an overseas insurer?", "BO-GHA-001|BO-PDPA-001", "5.6|6.3"},
	{"Which data classification levels does the hospital use?", "BO-PDPA-001", "5.2"},
	{"อีเมลแจ้งอนุมัติเอกสารต้องมีข้อมูลอะไรบ้าง", "BO-PDPA-001", "5.4"},
	{"Which scopes does Google sign-in request?", "BO-PDPA-001", "5.6"},
	{"Who keeps the record of processing activities?", "BO-PDPA-001", "6.2"},
	{"เจ้าของข้อมูลขอลบข้อมูล ต้องตอบภายในกี่วัน", "BO-PDPA-001", "5.9"},
	{"How often are Workspace sharing settings audited?", "BO-PDPA-001", "7.2|6.1"},
	{"What must a supplier tax invoice show before input VAT can be claimed?", "BO-TAX-001", "5.3"},
	{"ภาษีซื้อของกิจการยกเว้นบันทึกบัญชีอย่างไร", "BO-TAX-001", "5.6|5.3"},
	{"Who decides the tax code for an ambiguous item?", "BO-TAX-001", "5.9"},
	{"When is the 90% election made and who approves it?", "BO-TAX-001", "5.4"},
	{"Is pure rental of space subject to VAT?", "BO-TAX-001", "5.1"},
	{"Which PND form is used when the doctor is contracted through a company?", "BO-TAX-002", "5.7|5.1|5.6"},
	{"ค่าแพทย์เวรเป็นเงินได้ประเภทใด", "BO-TAX-002", "5.1"},
	{"What happens to DF when a patient bill is voided?", "BO-TAX-002", "5.8"},
	{"When is the 50 bis withholding certificate issued?", "BO-TAX-002", "5.6|5.9"},
	{"DF ที่รอเก็บเงินจากประกันจะจ่ายเมื่อไร", "BO-TAX-002", "5.5|8.3"},
	{"What does the monthly longstay package cover?", "BO-LSW-001", "1|2|3|5.1"},
	{"ผู้พักอาศัยค้างชำระ 30 วันต้องทำอย่างไร", "BO-LSW-001", "5.9|8.6"},
	{"Are add-on services like laundry billed with VAT?", "BO-LSW-001", "5.6|8.9"},
	{"How many days of notice are required to terminate the residence agreement?", "BO-LSW-001", "5.10"},
	{"รายได้ค่าแพ็กเกจรับรู้รายวันอย่างไรในเดือนที่มี 31 วัน", "BO-LSW-001", "8.3|5.5"},
}

var outOfDomain = []string{
	"How do I bake a chocolate cake?",
	"What is the capital of France?",
	"Who won the football match last night?",
	"Write a poem about the sea",
	"What will the weather be in Chiang Mai tomorrow?",
	"How do I reset my iPhone password?",
	"Best pad thai restaurant near Sukhumvit",
	"Explain quantum entanglement",
	"วันนี้ฝนจะตกไหม",
	"ร้านกาแฟแถวนี้เปิดกี่โมง",
	"ทีมฟุตบอลไหนชนะเมื่อคืน",
	"สูตรทำต้มยำกุ้ง",
	"ราคาทองวันนี้เท่าไร",
	"แนะนำที่เที่ยวเชียงใหม่หน่อย",
}

var sectionNumber = regexp.MustCompile(`(?:^|› )(\d+(?:\.\d+)?)[. ]`)

// number returns the innermost section number of a citation: "5.4" from
// "5. Procedure / … › 5.4 Running-Bill …", "7" from "7. KPIs …".
func number(section string) string {
	all := sectionNumber.FindAllStringSubmatch(section, -1)
	if len(all) == 0 {
		return ""
	}
	return all[len(all)-1][1]
}

func TestGoldenQuestionsAreAnsweredFromTheRightSection(t *testing.T) {
	_, ix := loadCorpus(t)
	docTop1, sectionTop1 := 0, 0
	reciprocal := 0.0
	byDoc := map[string]int{}
	for _, g := range golden {
		byDoc[strings.Split(g.doc, "|")[0]]++
		a := ix.Ask(g.q)
		if a.Status != Answered {
			t.Errorf("%q: status %q, want answered", g.q, a.Status)
			continue
		}
		docs, sections := strings.Split(g.doc, "|"), strings.Split(g.sections, "|")
		rank := -1
		for i, p := range a.Passages {
			if p.Citation.SHA256 == "" || p.Citation.StartLine < 1 || p.Text == "" {
				t.Errorf("%q: passage %d has no usable citation", g.q, i)
			}
			if rank < 0 && slices.Contains(docs, p.Citation.DocID) && slices.Contains(sections, number(p.Citation.Section)) {
				rank = i
			}
		}
		if slices.Contains(docs, a.Passages[0].Citation.DocID) {
			docTop1++
		} else {
			t.Logf("top-1 document miss: %q -> %s %s", g.q, a.Passages[0].Citation.DocID, a.Passages[0].Citation.Section)
		}
		if rank < 0 {
			var got []string
			for _, p := range a.Passages {
				got = append(got, p.Citation.DocID+" §"+number(p.Citation.Section))
			}
			t.Errorf("%q: want %s §%s in the top %d, got %v", g.q, g.doc, g.sections, topK, got)
			continue
		}
		if rank == 0 {
			sectionTop1++
		} else {
			t.Logf("section at rank %d: %q -> top is %s §%s", rank+1, g.q, a.Passages[0].Citation.DocID, number(a.Passages[0].Citation.Section))
		}
		reciprocal += 1 / float64(rank+1)
		if !strings.Contains(a.Passages[rank].Text, g.fact) {
			t.Errorf("%q: %s §%s does not contain %q", g.q, a.Passages[rank].Citation.DocID, number(a.Passages[rank].Citation.Section), g.fact)
		}
	}
	n := len(golden)
	t.Logf("golden questions %d: document@1 %d, section@1 %d, section@%d must be %d, MRR %.3f", n, docTop1, sectionTop1, topK, n, reciprocal/float64(n))
	if docTop1*100 < n*95 || sectionTop1*100 < n*85 {
		t.Errorf("ranking regressed: document@1 %d/%d (need 95%%), section@1 %d/%d (need 85%%)", docTop1, n, sectionTop1, n)
	}
	for _, id := range corpusDocs {
		if byDoc[id] < 6 {
			t.Errorf("%s has only %d golden questions", id, byDoc[id])
		}
	}
}

// The honest accuracy figure. On first run against the frozen corpus: 41 of 51
// right section first, 46 in the top three, 3 wrongly "no evidence". The
// floors below sit just under that so a real regression fails the build.
func TestHeldOutQuestionsStillFindTheirSection(t *testing.T) {
	_, ix := loadCorpus(t)
	first, top, unanswered := 0, 0, 0
	for _, h := range heldOut {
		a := ix.Ask(h.q)
		if a.Status != Answered {
			unanswered++
			t.Logf("%s: %q", a.Status, h.q)
			continue
		}
		docs, sections := strings.Split(h.doc, "|"), strings.Split(h.sections, "|")
		rank := slices.IndexFunc(a.Passages, func(p Passage) bool {
			return slices.Contains(docs, p.Citation.DocID) && slices.Contains(sections, number(p.Citation.Section))
		})
		switch {
		case rank == 0:
			first++
			top++
		case rank > 0:
			top++
			t.Logf("rank %d: %q", rank+1, h.q)
		default:
			t.Logf("not in the top %d: %q -> %s §%s", topK, h.q, a.Passages[0].Citation.DocID, number(a.Passages[0].Citation.Section))
		}
	}
	n := len(heldOut)
	t.Logf("held-out questions %d: section@1 %d, section@%d %d, no evidence %d", n, first, topK, top, unanswered)
	if first*100 < n*75 || top*100 < n*85 || unanswered*100 > n*8 {
		t.Errorf("held-out accuracy regressed: section@1 %d/%d (need 75%%), section@%d %d/%d (need 85%%), no evidence %d (at most 8%%)",
			first, n, topK, top, n, unanswered)
	}
}

func TestOutOfDomainQuestionsGetNoEvidence(t *testing.T) {
	_, ix := loadCorpus(t)
	for _, q := range outOfDomain {
		if a := ix.Ask(q); a.Status != NoEvidence || len(a.Passages) != 0 {
			t.Errorf("Ask(%q) = %q with %d passages, want no_evidence", q, a.Status, len(a.Passages))
		}
	}
}

// On the real corpus too, a clinical or identifier-bearing question gets a
// refusal that directs to a clinician and returns no SOP text at all.
func TestClinicalQuestionsNeverReachTheCorpus(t *testing.T) {
	_, ix := loadCorpus(t)
	for _, q := range clinicalQuestions {
		a := ix.Ask(q)
		if a.Status != RefusedClinical || len(a.Passages) != 0 || !strings.Contains(a.Message, "physician") {
			t.Errorf("Ask(%q) = %q with %d passages", q, a.Status, len(a.Passages))
		}
	}
	if a := ix.Ask("deposit refund for HN 6412345"); a.Status != RefusedSensitive || len(a.Passages) != 0 {
		t.Errorf("identifier question = %q with %d passages", a.Status, len(a.Passages))
	}
	for _, q := range backOfficeQuestions {
		if a := ix.Ask(q); a.Status != Answered && a.Status != NoEvidence {
			t.Errorf("back-office Ask(%q) = %q", q, a.Status)
		}
	}
}
