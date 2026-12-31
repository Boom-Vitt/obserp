package phiguard

import (
	"strings"
	"testing"
	"time"
)

// Made-up texts only. held reads a document as every caller does: the identifier gate, then the form check.
func held(text string) bool {
	return Check(Field{Name: "t", Text: text}) != nil || MedicalOverlay(text)
}

// Medical claim forms and certificates, as OCR engines and people write them.
var claimForms = []string{
	// The simulation tester's form, read row by row, column by column, and with the number unreadable.
	"แบบฟอร์มเรียกร้องสินไหมทดแทน\nค่ารักษาพยาบาลผู้ป่วยใน (ข้อมูลสมมติ)\nเลขที่รับไว้ (AN) B-260001\nบริษัทประกัน ประกันสมมติ จำกัด\nกรมธรรม์เลขที่ POL-000000\nวันที่เข้ารักษา 15/12/2569\nวันที่จำหน่าย 19/12/2569\nการวินิจฉัย (ICD-10) Z00.0 ตัวอย่าง\nค่าห้องและค่าบริการ 8,500.00\nค่ายาและเวชภัณฑ์ 4,000.00\nรวมที่เรียกร้อง 12,500.00\nลงชื่อแพทย์ผู้รักษา ____ (สมมติ)",
	"แบบฟอร์มเรียกร้องสินไหมทดแทน\nเลขที่รับไว้ (AN)\nบริษัทประกัน\nกรมธรรม์เลขที่\nวันที่เข้ารักษา\nวันที่จำหน่าย\nการวินิจฉัย (ICD-10)\nB-260001\nประกันสมมติ จำกัด\nPOL-000000\n15/12/2569\n19/12/2569\nZ00.0 ตัวอย่าง\nลงชื่อแพทย์ผู้รักษา",
	"แบบฟอร์มเรียกร้องสินไหมทดแทน\nเลขที่รับไว้ B-2?0001\nบริษัทประกัน ประกันสมมติ\nวันที่เข้ารักษา 15/12/2569\nลงชื่อแพทย์ผู้รักษา",
	"| เลขที่รับไว้ (AN) | B-260001 |\n|---|---|\n| บริษัทประกัน | ประกันสมมติ จำกัด |\n| **การวินิจฉัย** | Z00.0 |",
	// The same labels with the marks and letters an OCR engine drops or swaps.
	"แบบฟอรมเรียกรองสินไหมทดแทน\nบริษทประกน ประกันสมมติ\nกรมธรรมเลขที POL-1\nวนทีเขารกษา 15/12/2569\nการวินิจฉย ไข้หวัดใหญ่\nแพทยผู้รกษา ก.",
	"บ ริ ษั ท ป ร ะ กั น ประกันสมมติ\nวัน ที่ เข้า รักษา 15/12/2569\nการ วิ นิจ ฉัย ปอดอักเสบ\nแพทย์ ผู้ รักษา ก.",
	"กรมธรรม์เลขที่ 123\nวันที่เข้ารักษา 1/2/2569\nการวินิจฉัข ปอดอักเสบ\nแพทย์ผู้รักษา ก.\nบริษัทประกัน ข.",
	"ใบเคลมประกันสุขภาพ\nกรมธรรม์เลขที่ 99\nวันที่รักษา 3/3/2569\nผลการวินิจฉัย: กระเพาะอาหารอักเสบ\nค่ารักษาพยาบาล 2,400.00",
	"แบบเรียกร้องค่าสินไหมทดแทนผู้ป่วยนอก\nชื่อบริษัทประกัน สมมติประกันชีวิต\nอาการสำคัญ ปวดท้อง 2 วัน\nวินิจฉัยโรค อาหารเป็นพิษ\nแพทย์ผู้ตรวจ นพ.สมมติ",
	"หนังสือรับรองการรักษา\nวันที่เข้ารับการรักษา 2/4/2569\nวันที่ออกจากโรงพยาบาล 5/4/2569\nการวินิจฉัย กระดูกข้อมือหัก\nแพทย์ผู้ให้การรักษา พญ.สมมติ",
	"ใบรับรองแพทย์\nแพทย์ผู้ตรวจ นพ.สมมติ ทดสอบ\nวินิจฉัยโรค ไข้หวัดใหญ่ เห็นควรหยุดงาน 3 วัน",
	"แบบ พ.ร.บ. ผู้ประสบภัยจากรถ\nทะเบียนรถ 1กก 1234\nกรมธรรม์เลขที่ 55\nวันที่เข้ารักษา 7/7/2569\nการวินิจฉัย: แผลฉีกขาดที่ศีรษะ\nแพทย์ผู้รักษา นพ.สมมติ",
	"ผู้เอาประกันภัย นายสมมติ ทดสอบ\nทะเบียนรถ 1กก 1234\nการวินิจฉัย S06.0 สมองกระทบกระเทือน",
	"ผู้เอาประกัน นางสมมติ\nกรมธรรม์ 77\nผลวินิจฉัย นิ่วในถุงน้ำดี\nวันที่ผ่าตัด 9/9/2569",
	"สรุปค่าใช้จ่ายผู้ป่วยใน\nเลขที่ผู้ป่วยใน (AN): 69-001234\nค่าห้อง 4 วัน 12,000.00",
	"ใบแจ้งหนี้ AN: B-260002 ค่าห้อง 2 วัน 6,000.00",
	"เลขที่รับไว้ 69/001234 ค่าผ่าตัด 45,000.00",
	"Medical Claim Form\nInsurance company: Sample Life\nPolicy No: POL-000000\nAdmission date: 15/12/2026\nDischarge date: 19/12/2026\nDiagnosis (ICD-10): Z00.0\nAttending physician: Dr. Sample",
	"INPATIENT CLAIM\nAN B-260001\nInsurer Sample Insurance\nDiagnosis Z00.0\nTotal 12,500.00",
	"lnpatient Claim Form\nPo1icy No. 881\nDate of Adm1ssion 15/12/2026\nDiagnos1s: acute gastritis\nAttend1ng Physician Dr. Sample",
	"Health insurance claim\nPolicy number 4411\nD i a g n o s i s : influenza\nTreating doctor: Dr. Sample\nTreatment date 3 Mar 2026",
	"Pre-authorisation request\nInsurer: Sample Health\nProvisional diagnosis: appendicitis\nDate of admission: 4 May 2026\nEstimated cost 60,000",
	"Medical certificate\nDiagnosis: lumbar strain\nAttending Physician: Dr. Sample\nRest 5 days",
	"Outpatient claim\nMember of Sample Insurance, Policy No. 12\nDx: J06.9\nMedical expenses 1,250.00",
	"Hospital discharge summary\nAdmission Date 1 Jan 2026\nDischarge Date 4 Jan 2026\nPrincipal Diagnosis K35.8\nTreating Physician Dr. Sample",
	"แบบฟอร์มเคลม / Claim Form\nบริษัทประกันภัย Insurance Company: สมมติ\nการวินิจฉัย / Diagnosis: ไส้ติ่งอักเสบ\nแพทย์เจ้าของไข้ / Attending Physician: นพ.สมมติ",
	"สิทธิประกันสังคม\nผู้ประกันตน นายสมมติ\nวันที่เข้ารักษา 2/2/2569\nการวินิจฉัย ปวดหลังส่วนล่าง",
	"ใบเคลม OPD บจก. สมมติประกันภัย กรมธรรม์ 10 วันที่รักษา 5/5/2569 การวินิจฉัย ผื่นแพ้ รวม 900 บาท",
	"แบบขอเบิกค่ารักษาพยาบาลจากบริษัทประกัน\nรหัสโรค ICD-10: A09\nวันที่เข้ารักษา 8/8/2569\nจำนวนเงิน 3,200.00",
	"วันที่เข้ารักษา 8/8/2569 ถึง 10/8/2569\nแพทย์ผู้รักษา นพ.สมมติ\nกรมธรรม์เลขที่ 3321\nรวมเรียกร้อง 22,000.00",
	"FAX CLAIM\nบจ.สมมติประกันสุขภาพ\nชื่อผู้เรียกร้อง สมมติ ทดสอบ\nโรคที่เป็น ไซนัสอักเสบ\nแพทย์ผู้ทำการรักษา นพ.สมมติ\nวันที่เข้ารับบริการ 4/5/2569\nจำนวนเงิน 1,900",
	"ใบสรุปการรักษาเพื่อเคลมประกัน\nAdmit 3/3/69 D/C 6/3/69\nDx. Pneumonia\nแพทย์ นพ.สมมติ\nยอดรวม 33,210.00",
	"คำร้องขอรับค่าสินไหมทดแทนกรณีทุพพลภาพ\nผู้เอาประกันภัย นายสมมติ\nคำวินิจฉัยของแพทย์ กระดูกสันหลังเคลื่อน",
	"แบบฟอร์มส่งตัวผู้ป่วย\nวินิจฉัยเบื้องต้น ไส้ติ่งอักเสบ\nแพทย์ผู้ส่ง นพ.สมมติ\nสิทธิ ประกันสังคม",
	"CLAIM STATEMENT\nPatient ref. 8812\nICD10 J18.9 Pneumonia\nAdm 01/02/26 Disch 04/02/26\nPayer: Sample Life Assurance\nNet 48,200.00",
	"ประวัติการรักษา\nวันที่เข้ารักษา 4/4/2569\nอาการ ไข้สูง ไอ\nการวินิจฉัย ไข้เลือดออก",
	"ใบเคลมอุบัติเหตุส่วนบุคคล PA\nกรมธรรมเลขที่ 1212\nสาเหตุ ลื่นล้ม\nการวินิจฉัย ข้อเท้าแพลง\nค่ารักษา 1,500.00",
	"รายงานแพทย์ผู้รักษา (Attending Physician Statement)\nผู้เอาประกันภัย: สมมติ ทดสอบ\nโรคประจำตัว: เบาหวาน\nวันที่เริ่มมีอาการ 1/1/2569",
	"Death claim form\nInsured's Name: Sample Test\nCause of death: cardiac arrest\nCertifying physician: Dr. Sample",
	"เลขที่รับไว้: B 260044\nบริษัทประกัน: สมมติประกันชีวิต\nรวมเรียกเก็บ 90,100.00",
	"แบบแจ้งการประสบอันตราย กท.16\nลูกจ้าง สมมติ ทดสอบ\nวันที่เข้ารักษา 6/6/2569\nผลการวินิจฉัย นิ้วมือซ้ายฉีกขาด",
	"ใบแจ้งยอดค่ารักษา\nAN 69-00871\nยอดที่บริษัทประกันรับผิดชอบ 14,000.00\nส่วนที่ผู้ป่วยจ่าย 900.00",
	"Dental claim\nInsurance company Sample Dental\nDiagnosis: pulpitis tooth 36\nTreating dentist Dr. Sample\nFee 4,500",
	"ใบรับรองแพทย์ฟอรมมาตรฐาน\nแพทย์ผูตรวจ นพ.สมมติ\nการวินจฉัย โรคกระเพาะ\nใหหยุดพัก 2 วัน",
	"Fax: GOP request\nPolicy Number 55-1\nProvisional Dx: acute cholecystitis\nAdmission Date: 5/5/26",
	"ใบคำขอเอาประกันหมู่ เรียกร้องค่าทดแทนรายได้\nบริษัท สมมติประกันชีวิต\nวันนอนโรงพยาบาล 4 วัน\nการวินิจฉัยโรค หลอดลมอักเสบ",
	"HOSPITAL CLAIM\nAdmission No. 26-00123\nPayor Sample Insurance company\nRoom and board 8,000",
	"ใบเคลม\nโรงพยาบาลสมมติ\nบมจ.สมมติประกันภัย\nวันที่เข้ารักษา 5/5/69\nโรค: ลำไส้อักเสบ\nยอด 8,800",
	"Claimant statement\nName of insured: Sample Test\nNature of illness: dengue fever\nConfined from 3/3 to 6/3\nPhysician Dr. Sample",
	"ใบรับรองแพทย์ประกอบการเบิก\nได้ตรวจรักษาเมื่อ 4/4/2569\nผลการวินิจฉัย หวัด\nลงชื่อ นพ.สมมติ แพทย์ผู้ตรวจ",
	"แบบฟอร์ม opd card\nเลขที่รับไว้ (A N) B-260077\nแพทย์เจ้าของไข้ พญ.สมมติ",
	"บรษทประกน สมมต\nกรมธรรม เลขท 4\nการวนจฉย ไขหวด\nจานวน 800",
	"REIMBURSEMENT FORM\nInsurer: Sample Re\nDIAGNOSIS\nAcute bronchitis\nTotal 2,000",
	"ใบส่งต่อเรียกเก็บ สปสช.\nAN 69001234 รหัสโรค I10\nยอด 5,200",
	"Maternity claim, policy number 8, date of delivery 2 Feb 2026, attending doctor Dr. Sample, admission date 1 Feb 2026",
	"หลักฐานประกอบสินไหม อุบัติเหตุ\nผู้เอาประกันภัย: สมมติ\nการวินิจฉัย: กระดูกไหปลาร้าหัก\nทะเบียนรถ 3กก 1\nซ่อมรถ แยกเคลม",
	// The illness in a sentence instead of under a label: certificates, benefit requests and an insurer's letter.
	"ใบรับรองแพทย์\nได้ตรวจร่างกาย น.ส.สมมติ ทดสอบ เมื่อวันที่ 4 เมษายน 2569\nพบว่า ป่วยเป็นไข้หวัดใหญ่\nเห็นควรให้หยุดพัก 3 วัน",
	"ใบรับรองแพทย์\nการวินิจฉัย ข้อเท้าแพลง\nควรหยุดงาน 2 วัน",
	"คำขอค่าชดเชยรายวัน\nชื่อสมาชิก นายสมมติ ทดสอบ\nเข้าพักรักษาตัว 4 คืน\nด้วยโรค ลำไส้อักเสบ\nขอรับเงิน 4,000 บาท",
	"คำขอรับประโยชน์ทดแทน กรณีเจ็บป่วย\nผู้ประกันตน นางสมมติ\nเจ็บป่วยด้วยโรค กระดูกทับเส้น\nเข้ารับการรักษาที่ รพ.สมมติ",
	"เรื่อง แจ้งผลการพิจารณาสินไหม\nตามที่คุณสมมติ ได้เข้ารับการรักษาเป็นผู้ป่วยใน ด้วยโรคปอดอักเสบ\nบริษัทฯ อนุมัติ 45,200 บาท",
	"MEDICAL CERTIFICATE\nThis is to certify that Mr Sample Test was examined on 4 May 2026.\nHe is suffering from acute bronchitis and should rest for 3 days.",
	// A doctor's note, a laboratory sheet and forms with other labels.
	"OPD CARD\nนางสาว สมมติ ทดสอบ 34 ปี\nCC: ไข้ ไอ 3 วัน\nPE: BT 38.4\nImp: Acute pharyngitis\nRx: Paracetamol 500 mg",
	"ผลตรวจทางห้องปฏิบัติการ\nเพศ ชาย อายุ 58\nFBS 168 mg/dL H\nCreatinine 1.4 mg/dL H",
	"Laboratory report\nAge 41  Sex F\nCholesterol 251 mg/dL\nALT 88 U/L",
	"TRAVEL INSURANCE\nMedical expense claim\nNature of illness or injury: fractured ankle\nHospital attended: Sample International",
	"CRITICAL ILLNESS CLAIM\nLife Assured: Sample Test\nDate first diagnosed: 18/11/2026\nBreast cancer stage II",
	"ใบเคลมประกันกลุ่ม ผู้ป่วยนอก\nอาการสำคัญ ปวดท้อง 2 วัน\nค่ารักษา 850 บาท",
	// Papers that are one patient's whoever pays: what the doctor certifies, a name with an age beside treatment, a referral.
	"ใบรับรองแพทย์เพื่อสมัครงาน\nได้ตรวจร่างกาย นายสมมติ ทดสอบ แล้ว\nไม่พบว่าเป็นโรคต้องห้าม ได้แก่ วัณโรคในระยะอันตราย\nลงชื่อ แพทย์ผู้ตรวจ",
	"ใบรบรองแพทย\nไดตรวจรางกาย นางสมมติ ผลการตรวจพบวาเปนไขหวัดใหญ่\nเหนสมควรใหหยุดพักรกษาตว 3 วัน",
	"นัดครั้งต่อไป 12 มกราคม 2570\nนาง สมมติ ทดสอบ อายุ 63 ปี\nงดน้ำงดอาหารหลังเที่ยงคืน\nแพทย์ผู้ตรวจ นพ.สมมติ",
	"ใบส่งตัวผู้ป่วย (Referral Form)\nขอส่งตัว นางสมมติ\nDx: Ischemic stroke 3 weeks ago\nแพ้ยา: ไม่มี",
	"ผลการตรวจสุขภาพประจำปี\nความดันโลหิต 138/88 มม.ปรอท\nน้ำตาลในเลือด 131 มก./ดล.\nแพทย์ผู้ตรวจ พญ.สมมติ",
	"แบบฟอร์มเรียกร้องค่าสินไหมทดแทน อุบัติเหตุส่วนบุคคล\nกรมธรรม์เลขที่ PA-1\nส่วนของร่างกายที่ได้รับบาดเจ็บ ข้อมือขวา\nเข้ารับการรักษาที่ รพ.สมมติ",
	"ชื่อผูปวย นางสมมติ  สิทธิ ประกันสุขภาพเอกชน\nวินิจฉัย ไส้ติ่งอักเสบ\nคาหองพิเศษ 1 วัน 4,500.00",
	"CHEST X-RAY\nClinical history: cough for 2 weeks\nFindings: patchy opacity, right lower lobe\nImpression: pneumonia",
	"Operative note\nPreoperative diagnosis: acute appendicitis\nProcedure: laparoscopic appendectomy\nSurgeon: Dr. Sample\nAnesthesia: general",
	// A staff benefit request, a delivery, a bilingual form, a prescription and a doctor who is named before the patient.
	"แบบขอเบิกค่ารักษาพยาบาล (สวัสดิการพนักงาน)\nนายสมมติ ทดสอบ แผนก ซ่อมบำรุง\nรับการรักษาที่ คลินิกสมมติ\nวินิจฉัย กล้ามเนื้อหลังอักเสบ\nรวม 1,140 บาท",
	"แบบเรียกร้องสินไหมทดแทน การคลอดบุตร\nผู้เอาประกัน นางสมมติ ทดสอบ อายุ 33 ปี\nแพทย์ผู้ทำคลอด พญ.ทดสอบ\nวิธีคลอด ผ่าตัดคลอดทางหน้าท้อง",
	"แบบขอรับคาชดเชยรายวัน\nกรมธรรมเลขที HC-1\nโรคทีรักษา : กระเพาะอาหารอักเสบ",
	"GROUP HEALTH CLAIM FORM\nMember name\nMr Sample\nDiagnosis / อาการ\nGERD\nTotal claimed\n2,860.00",
	"ใบสั่งยา\nด.ช.สมมติ ทดสอบ อายุ 6 ปี\nParacetamol syr 120 mg/5 ml ทุก 6 ชม.",
	"หนังสือส่งตัว\nนายแพทย์สมมติ แพทย์เจ้าของไข้\nขอส่ง นางทดสอบ ตัวอย่าง อายุ 63 ปี มารับการรักษาต่อ",
	// A patient's record of several pages, with no insurer on it.
	"สรุปประวัติการรักษา\nนายสมมติ ทดสอบ อายุ 58 ปี\nแพทย์เจ้าของไข้ นพ.สมมติ\nการวินิจฉัย ปอดอักเสบ\n" + strings.Repeat("บันทึกการพยาบาล ผู้ป่วยพักได้ รับประทานอาหารได้ ไม่มีไข้\n", 120),
}

// Everyday business paper that shares words with a claim form.
var businessPaper = []string{
	"ร้านยาสมมติเภสัช\nใบเสร็จรับเงิน\nพาราเซตามอล 500 มก. 10 เม็ด 20.00\nน้ำเกลือล้างแผล 35.00\nรวม 55.00",
	"คลินิกเวชกรรมสมมติ\nใบเสร็จรับเงิน\nวันที่รักษา 3/3/2569\nค่าตรวจแพทย์ 300.00\nค่ายา 250.00\nรวม 550.00",
	"คลินิกทันตกรรมสมมติ\nใบเสร็จ\nทันตแพทย์ผู้รักษา ทพ.สมมติ\nขูดหินปูน 900.00\nเบิกบริษัทประกันได้",
	"โรงพยาบาลสมมติ\nใบเสร็จรับเงิน แผนกผู้ป่วยนอก\nค่ายาและเวชภัณฑ์ 420.00\nค่าบริการทางการแพทย์ 200.00\nรวม 620.00",
	"Sample Clinic Receipt\nTreatment date 3 Mar 2026\nConsultation fee 500.00\nMedicine 200.00\nTotal 700.00",
	"Pharmacy receipt\nAntacid 60.00\nThis receipt may be used with your insurance company",
	"กรมธรรม์ประกันภัยรถยนต์\nผู้เอาประกันภัย นายสมมติ ทดสอบ\nทะเบียนรถ 1กก 1234\nเบี้ยประกัน 12,000.00",
	"อู่สมมติการช่าง\nผู้เอาประกันภัย นายสมมติ ทดสอบ\nทะเบียนรถ 1กก 1234\nการวินิจฉัย: โช้คอัพหน้ารั่ว\nค่าแรง 1,500.00",
	"ใบเคลมประกันรถยนต์\nบริษัทประกัน สมมติประกันภัย\nกรมธรรม์เลขที่ 55\nทะเบียน 2ขข 4321\nผลการวินิจฉัย กันชนหน้าแตก ไฟหน้าซ้ายเสีย\nอะไหล่ 8,900.00",
	"Sample Auto Garage\nInsured: Mr Sample Test\nLicense plate 1AB-1234\nDiagnosis: worn brake pads\nParts 2,400.00",
	"Motor claim repair estimate\nInsurer: Sample Motor Insurance\nPolicy No. 9912\nVehicle: pickup\nDiagnosis: front bumper cracked\nLabour 3,000",
	"ศูนย์บริการรถยนต์สมมติ\nการวินิจฉัยอาการ เครื่องยนต์สั่น\nเปลี่ยนหัวเทียน 4 หัว 1,200.00",
	"บริษัท เวชภัณฑ์สมมติ จำกัด\nใบกำกับภาษี\nส่งของที่ แผนกผู้ป่วยใน รพ.สมมติ\nถุงมือยาง 100 กล่อง 9,000.00\nผ้าก๊อซ 50 ห่อ 2,500.00",
	"ใบส่งของ\nเตียงผู้ป่วย 2 เตียง 48,000.00\nเครื่องติดตามสัญญาณชีพผู้ป่วย 1 เครื่อง 65,000.00\nรับประกัน 1 ปี",
	"ใบรายงานซ่อมเครื่องมือแพทย์\nลูกค้า รพ.สมมติ แผนกผู้ป่วยใน\nการวินิจฉัย: แผงวงจรจ่ายไฟเสีย\nค่าซ่อม 7,500.00\nรับประกันงานซ่อม 90 วัน",
	"ใบเสนอราคา\nเครื่องตรวจวินิจฉัยอัลตราซาวด์ 1 เครื่อง 850,000.00\nรับประกัน 2 ปี ค่าติดตั้งรวมแล้ว",
	"Quotation\nDiagnostic ultrasound system 1 unit 850,000.00\nPatient monitor 2 units 130,000.00\nWarranty 24 months",
	"Service report\nCustomer: Sample Hospital, inpatient ward 5\nEquipment: patient monitor\nDiagnosis: faulty power board\nRepair 7,500.00",
	"ใบรับรองการประกันภัยการเดินทาง\nผู้เอาประกันภัย นางสมมติ ทดสอบ\nกรมธรรม์เลขที่ TRV-1\nค่ารักษาพยาบาลในต่างประเทศ วงเงิน 1,500,000 บาท\nเบี้ยประกัน 450.00",
	"Travel insurance certificate\nInsured person: Ms Sample Test\nPolicy No: TRV-1\nMedical expenses up to THB 1,500,000\nPremium 450.00",
	"ตารางกรมธรรม์ประกันกลุ่ม\nบริษัทประกัน สมมติประกันชีวิต\nผลประโยชน์ผู้ป่วยใน ค่าห้องวันละ 3,000\nผลประโยชน์ผู้ป่วยนอก ครั้งละ 1,000\nเบี้ยรายปี 240,000.00",
	"ใบแจ้งเบี้ยประกันสุขภาพพนักงาน\nกรมธรรม์เลขที่ 881\nจำนวนผู้เอาประกัน 45 คน\nรวม 310,000.00",
	"ใบเสร็จรับเงิน\nค่าแท็กซี่ไปโรงพยาบาล 180.00",
	"ใบรับประกันสินค้า\nวันที่จำหน่าย 1/3/2569\nเครื่องปรับอากาศ\nการวินิจฉัยอาการเสีย: คอมเพรสเซอร์ไม่ทำงาน",
	"ค่ารักษาความปลอดภัย เดือนมีนาคม 2569\nรปภ. 4 นาย 64,000.00\nบริษัทประกันภัยความรับผิด สมมติ",
	"อบรมการลงรหัสโรค ICD-10 สำหรับเจ้าหน้าที่ 2 วัน\nค่าลงทะเบียน 3,500.00",
	"ใบเสร็จร้านอาหารสมมติ\nข้าวกะเพรา 2 จาน 120.00\nน้ำเปล่า 20.00\nรวม 140.00",
	"โรงพยาบาลสัตว์สมมติ\nใบเสร็จ\nค่าวัคซีน 450.00\nค่าตรวจ 200.00",
	"Clinic fit-out invoice\nDelivery to Attending Physician lounge\nSofa 2 units 24,000.00",
	"ใบแจ้งหนี้ AN-2024001 ค่าบริการระบบ 500.00",
	"Purchase order for an M-120045 bracket, 4 pcs 800.00",
	"ใบเสร็จรับเงิน เลขที่รับ 123456\nค่าธรรมเนียมหนังสือรับรอง 200.00",
	"โรงพยาบาลสมมติ ใบเสร็จรับเงิน\nตรวจสุขภาพประจำปีพนักงาน 1,900.00\nแพทย์ผู้ตรวจ นพ.สมมติ",
	"ใบเสร็จร้านขายยา สาขา รพ.สมมติ\nยาแก้แพ้ 45.00\nชำระโดยเงินสด",
	"ใบเสนอราคา ประกันสุขภาพกลุ่ม\nบริษัทประกัน สมมติประกันชีวิต\nแผน A ค่าห้องผู้ป่วยใน 4,000 ต่อวัน\nเบี้ยต่อคน 6,500.00",
	"ใบแจ้งซ่อม อู่สมมติ\nบริษัทประกัน สมมติประกันภัย เลขเคลม 5512\nรถตู้ ทะเบียน นข 1234\nวันที่รับรถ 2/2/2569\nการวินิจฉัย: คลัตช์ไหม้\nรวม 14,000.00",
	"รถพยาบาล โรงพยาบาลสมมติ ทะเบียน 1กข 999\nผู้เอาประกันภัย โรงพยาบาลสมมติ จำกัด\nผลการวินิจฉัย: ไดชาร์จเสีย\nอะไหล่ 6,700.00",
	"Ambulance repair\nInsured: Sample Hospital Co., Ltd.\nVehicle plate 1AB-999\nDiagnosis: alternator failure, engine light on\nParts 6,700.00",
	"ใบส่งของ น้ำยาตรวจวินิจฉัยเบาหวาน 20 กล่อง 18,000.00\nส่งห้องปฏิบัติการ แผนกผู้ป่วยนอก",
	"Invoice\nIn-vitro diagnostic kit, 40 tests\nOutpatient lab, Sample Hospital\nTotal 22,000.00",
	"ค่าอบรม แพทย์เฉพาะทาง เรื่อง การวินิจฉัยโรคหัวใจ 2 วัน 8,000.00",
	"ใบเสร็จหนังสือ\nการวินิจฉัยโรคเบื้องต้นสำหรับพยาบาล 1 เล่ม 350.00",
	"ประกันภัยเดินทางต่างประเทศ\nกรมธรรม์เลขที่ TR-55\nผู้เอาประกันภัย ดูรายชื่อแนบ\nวันที่เดินทาง 1/3/2569 ถึง 5/3/2569\nอุบัติเหตุส่วนบุคคล 1,000,000\nค่ารักษาพยาบาล 2,000,000",
	"Travel policy schedule\nInsurer: Sample Insurance\nPolicy No. TR-55\nHospital confinement benefit 1,000 per day\nInpatient medical expense 2,000,000",
	"แว่นตาสมมติ\nใบเสร็จ ค่าวัดสายตา 0 เลนส์ 2,400.00",
	"บริการซ่อมลิฟต์\nการวินิจฉัย: มอเตอร์ประตูเสีย\nกรมธรรม์ประกันภัยความรับผิด มีผลถึง 12/2569\nค่าแรง 4,500.00",
	"ประกันอัคคีภัย\nบริษัทประกัน สมมติประกันภัย\nกรมธรรม์เลขที่ F-1\nสินไหมทดแทน ไฟไหม้ห้องครัว 120,000.00",
	"ร้านดอกไม้ ส่งผู้ป่วยใน ตึก 5 ชั้น 3\nช่อดอกไม้ 900.00",
	"บันทึกค่าเดินทาง แพทย์ผู้รักษาไปออกหน่วย\nค่าน้ำมัน 1,200.00",
	"Aircon warranty claim form\nDate of sale 1 Mar 2026\nDiagnosis: compressor failure\nLabour 1,500",
	"ใบเสร็จรับเงินค่าเบี้ยประกันชีวิต\nกรมธรรม์เลขที่ L-9\nผู้เอาประกัน นายสมมติ\nงวดที่ 3/12 จำนวน 2,100.00",
	"ใบแจ้งหนี้ ทำความสะอาด แผนกผู้ป่วยนอก\nจำนวนวัน 30 วัน\n45,000.00",
	"สั่งซื้อ: เครื่องวัดความดัน 3 เครื่อง สำหรับผู้ป่วยนอก 7,500.00",
	"Hotel receipt\nGuest arrival 4 May 2026, departure 6 May 2026\nRoom 2 nights 3,600.00",
	"ลานจอดรถ รพ.สมมติ\nทะเบียน 2กก 22\nเวลาเข้า 09:10 ออก 11:40\n40.00",
	"ใบเสร็จ ค่าตรวจสุขภาพก่อนทำประกันชีวิต 1,200.00\nแพทย์ผู้ตรวจ นพ.สมมติ",
	"ใบแจ้งหนี้ ค่าธรรมเนียมแพทย์ผู้เชี่ยวชาญ บรรยายเรื่อง การวินิจฉัยโรคหืด 5,000.00",
	"สัญญาเช่าเครื่อง X-ray\nบริษัทประกัน สมมติประกันภัย กรมธรรม์ 12\nรับประกันอะไหล่ ค่าแรง ซ่อมฟรี\nการวินิจฉัย: ทำได้ภายใน 24 ชม.",
	"ใบเบิกค่ารักษาพยาบาลพนักงาน\nใบเสร็จ 3 ใบ รวม 2,400.00\nสิทธิประกันสุขภาพกลุ่ม",
	"Car rental\nInsurance company excess 5,000\nVehicle return 4 May\nTotal 3,200",
	"โบรชัวร์ประกันสุขภาพ\nคุ้มครองผู้ป่วยใน ผู้ป่วยนอก\nไม่คุ้มครองโรคประจำตัวที่เป็นมาก่อน\nเบี้ย 8,900 ต่อปี",
	"Windscreen replacement, motor insurance, policy no 8, labour 900, diagnosis: cracked glass",
	"สั่งซื้อหนังสือ คู่มือรหัสโรค ICD-10 เล่ม 2 จำนวน 3 เล่ม 1,800.00",
	"ค่าเวรแพทย์ผู้รักษา เดือน 3/2569 รวม 12 เวร 48,000.00",
	"Printer service\nDiagnosis: roller worn\nLabour 400 Spare parts 900\nWarranty void",
	"ใบเสร็จ ค่าเข้าชม Admission No. 0012345 2 ใบ 300.00",
	"ชุดตรวจ ATK 200 ชุด สำหรับแผนกผู้ป่วยนอก 7,000.00",
	"แบบฟอร์มเคลมสินค้า\nวันที่จำหน่าย 3/3/2569\nอาการเสีย หน้าจอดับ\nประกันศูนย์ 1 ปี",
	"เบี้ยประกันสังคม นายจ้าง มีนาคม 2569 จำนวน 120 คน 90,000.00",
	"ใบเสนอราคาซอฟต์แวร์เคลมประกันสุขภาพ รองรับ ICD-10 และ DRG ปีละ 350,000.00",
	"พ.ร.บ. รถยนต์ กรมธรรม์ 5 ทะเบียน 1กก 1 เบี้ย 645.21 คุ้มครองค่ารักษาพยาบาล 30,000",
	// Leave rules, brochures, instructions, clinic receipts, purchasing papers and laboratory supplies.
	"คลินิกสมมติ\nใบเสร็จรับเงิน\nแพทย์ผู้ตรวจ นพ.สมมติ\nค่าตรวจ 300.00\nค่าใบรับรองแพทย์ 100.00",
	"ระเบียบการลา\nพนักงานลาป่วยเป็นเวลา 3 วันขึ้นไป ต้องส่งใบรับรองแพทย์\nถ้าแพทย์ให้หยุดพักรักษาตัว ให้แจ้งหัวหน้าในวันแรก",
	"ประกาศ\nพนักงานที่ ป่วยเป็นโรคติดต่อ ให้หยุดพักอยู่บ้านและส่งใบรับรองแพทย์ก่อนกลับมาทำงาน",
	"Leave policy\nAn employee suffering from any illness for three days must send a medical certificate to HR.",
	"แผนประกันสุขภาพพนักงาน\nนอนโรงพยาบาล ด้วยโรคทั่วไป วันละ 2,000\nเข้ารับการรักษาแบบผู้ป่วยนอก ครั้งละ 1,000\nเบี้ยต่อปี 6,500",
	"ขั้นตอนการเคลม\n1. ผู้เอาประกันภัยกรอกแบบฟอร์ม\n2. ให้แพทย์ผู้รักษาลงนาม\n3. แนบใบเสร็จและใบรับรองแพทย์ ส่งบริษัทประกัน",
	"Re: order\nCC: accounts@example.com\nPI: 2026-0044\nPR: 2026-0012\nPayment 30 days",
	"น้ำยาตรวจน้ำตาล\nช่วงการวัด 10 - 600 mg/dL\nความไว 2 mg/dL\nอายุ 18 เดือน\n20 กล่อง 18,000.00",
	"ค่าตอบแทนแพทย์ผู้รักษา ศูนย์มะเร็ง\nเดือน 3/2569 จำนวน 12 เวร 48,000.00",
	"คลินิกเบาหวาน ตารางเวรแพทย์ผู้ตรวจ\nจันทร์ นพ.สมมติ\nอังคาร พญ.ทดสอบ",
	"ใบสมัครงาน\nนางสาวสมมติ ทดสอบ อายุ 28 ปี\nพยาบาลวิชาชีพ ประสบการณ์ดูแลผู้ป่วยใน 4 ปี โรงพยาบาลสมมติ",
	"รับสมัครพยาบาล อายุไม่เกิน 35 ปี\nเอกสาร: ใบรับรองแพทย์ สำเนาวุฒิ\nผ่านการตรวจร่างกายก่อนเริ่มงาน",
	"โรงพิมพ์สมมติ\nใบส่งตัวผู้ป่วย 50 เล่ม 2,500.00\nใบนัดผู้ป่วย 5,000 ใบ 3,000.00\nใบรับรองแพทย์ 100 เล่ม 4,000.00",
	"เครื่องวัดความดันโลหิต ช่วงวัด 0 - 280 mmHg ความละเอียด 1 mmHg\n10 เครื่อง 25,000.00",
	"Audit report\nFindings: two invoices without a receipt\nImpression of controls: adequate\nRecommendation: file weekly",
	"คณะกรรมการได้ทำการตรวจรับเครื่องเอกซเรย์แล้ว ครบถ้วนตามสัญญา\nศัลยแพทย์ผู้แทนหน่วยงาน นพ.สมมติ",
	"อบรม การวินิจฉัยโรคและการดูแลผู้ป่วยนอก\nวิทยากร แพทย์ผู้เชี่ยวชาญ นพ.สมมติ\nค่าลงทะเบียน 3,500.00",
	"สัญญาจ้างแพทย์\nระหว่าง โรงพยาบาลสมมติ กับ นายแพทย์สมมติ ทดสอบ อายุ 45 ปี\nปฏิบัติงานเป็นแพทย์ผู้ตรวจ คลินิกนอกเวลา ค่าตอบแทน 1,200 บาทต่อชั่วโมง",
	"ใบเสนอราคา ประกันอุบัติเหตุกลุ่ม\nกรมธรรม์ 1 ปี พนักงาน 120 คน\nอาการบาดเจ็บจากอุบัติเหตุ คุ้มครองสูงสุด 50,000\nสูญเสียอวัยวะ 500,000\nเบี้ยรวม 84,000.00",
	"ประกันกลุ่มพนักงาน\nเข้ารับการรักษาที่โรงพยาบาลคู่สัญญา ไม่ต้องสำรองจ่าย\nโรงพยาบาลอื่น ส่งใบเสร็จและใบรับรองแพทย์ภายใน 30 วัน",
	"โรงพิมพ์สมมติ\nใบสั่งยา 100 เล่ม 4,500.00\nใบนัดผู้ป่วย 5,000 ใบ 3,000.00\nอายุใบเสนอราคา 30 วัน",
	"สถิติโรงพยาบาล มีนาคม 2569\nผู้ป่วยใน 412 ราย ผู้ป่วยนอก 8,120 ราย\nอัตราครองเตียง 78%\nวันนอนเฉลี่ย 3.2 วัน",
}

// What the check still gets wrong: a number labelled like an account, an illness named without a label, and a repair
// report that names an insurer. A change that fixes one moves it to its list above.
var (
	missedForms = []string{
		"Sample Hospital\nInvoice to: Sample Insurance PCL\nA/N: 6900123\nRoom 3 nights 12,000\nDoctor fee 5,000",
		"แบบเคลมโรคร้ายแรง\nผู้เอาประกัน สมมติ\nตรวจพบ มะเร็งเต้านม ระยะ 2\nแพทย์ผู้รักษา พญ.สมมติ",
		// A treatment without a diagnosis, a doctor's label or an age beside an honorific.
		"แบบเบิกค่าทันตกรรม ประกันกลุ่ม\nชื่อผู้รับการรักษา น.ส.สมมติ\nอุดฟันซี่ 36 ถอนฟันคุดซี่ 48\nรวม 3,200 บาท",
		"บันทึกการทำกายภาพบำบัด\nผู้รับบริการ นางสมมติ อายุ 58 ปี\nข้อไหล่ซ้ายติด ดัดข้อไหล่ ครั้งที่ 3",
	}
	wronglyHeld = []string{
		"IT support report\nDiagnosis: failed hard disk\nInsurance company laptop, asset 44\nReplace disk 3,200.00",
	}
)

func TestClaimFormSigns(t *testing.T) {
	for _, text := range claimForms {
		if !held(text) {
			t.Errorf("claim form passed: %q", text)
		}
	}
	for _, text := range businessPaper {
		if held(text) {
			t.Errorf("business paper held: %q", text)
		}
	}
	for _, text := range missedForms {
		if held(text) {
			t.Errorf("now held, move it to claimForms: %q", text)
		}
	}
	for _, text := range wronglyHeld {
		if !held(text) {
			t.Errorf("now passes, move it to businessPaper: %q", text)
		}
	}
}

// The check reads a scan's 30,000 characters in about the time it took before (12 ms).
func BenchmarkMedicalOverlay(b *testing.B) {
	page := strings.Join(businessPaper, "\n")
	text := string([]rune(strings.Repeat(page+"\n", 30_000/len([]rune(page))+1))[:30_000])
	for b.Loop() {
		MedicalOverlay(text)
	}
}

func TestMedicalOverlayStaysFast(t *testing.T) {
	text := string([]rune(strings.Repeat("ใบเสร็จรับเงิน ค่ายา 120.00 รวม Total\n", 1000))[:30_000])
	start := time.Now()
	MedicalOverlay(text)
	if d := time.Since(start); d > spokenBudget {
		t.Errorf("30,000 characters took %v", d)
	}
}
