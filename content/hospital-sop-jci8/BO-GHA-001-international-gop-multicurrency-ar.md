---
id: BO-GHA-001
title: International Patient Billing — Guarantee of Payment (GOP) and Multi-Currency Accounts Receivable
title_th: การเรียกเก็บเงินผู้ป่วยต่างชาติ — หนังสือรับรองการชำระเงิน (GOP) และลูกหนี้หลายสกุลเงิน
standards: GHA (Global Healthcare Accreditation, medical travel) — financial transparency; JCI 8th Ed. (patient billing information); TAS 21; PDPA B.E. 2562
version: 1.0
effective: 2027-01-01
owner: International Patient Finance, Finance & Accounting / งานการเงินผู้ป่วยต่างชาติ ฝ่ายการเงินและบัญชี
status: DRAFT-TEMPLATE
keywords: GOP, LOG, guarantee of payment, letter of guarantee, หนังสือรับรองการชำระเงิน, international patient, ผู้ป่วยต่างชาติ, medical travel, payer, บริษัทประกัน, assistance company, deposit, เงินมัดจำ, top-up, เพิ่มวงเงิน, deductible, co-pay, ส่วนร่วมจ่าย, bill split, แยกบิล, multi-currency, อัตราแลกเปลี่ยน, FX gain loss, TAS 21, accounts receivable, ลูกหนี้, DSO, write-off, ตัดหนี้สูญ, Zero-PAN
---

# BO-GHA-001 — International Patient Billing — Guarantee of Payment (GOP) and Multi-Currency Accounts Receivable / การเรียกเก็บเงินผู้ป่วยต่างชาติ — หนังสือรับรองการชำระเงิน (GOP) และลูกหนี้หลายสกุลเงิน

## 1. Purpose / วัตถุประสงค์

This procedure sets out how the Hospital gives international patients and their payers clear financial information before, during and after a stay; how it secures a Guarantee of Payment (GOP) or a deposit before extending credit; how the final bill is split, claimed and collected; and how receivables in foreign currencies are measured in the books. Every amount is held as integer satang (or the integer minor unit of the invoice currency), converted at a recorded exchange rate, and traceable from the written estimate to final settlement. The procedure supports the financial-transparency expectations of the GHA programme for medical travel services, TAS 21 and the Hospital's Zero-PHI and Zero-PAN rules (BO-GOV-001, BO-PDPA-001).

ระเบียบปฏิบัตินี้กำหนดแนวทางที่โรงพยาบาลใช้ให้ข้อมูลทางการเงินที่ชัดเจนแก่ผู้ป่วยต่างชาติและผู้รับผิดชอบค่าใช้จ่าย (payer) ทั้งก่อน ระหว่าง และหลังการเข้ารับบริการ การได้รับหนังสือรับรองการชำระเงิน (GOP) หรือเงินมัดจำก่อนให้เครดิต การแยกบิล การวางบิลและการรับชำระ ตลอดจนการวัดมูลค่าลูกหนี้ที่เป็นเงินตราต่างประเทศในสมุดบัญชี ทุกจำนวนเงินจัดเก็บเป็นจำนวนเต็มหน่วยสตางค์ (หรือหน่วยย่อยของสกุลเงินตามใบแจ้งหนี้) แปลงค่าด้วยอัตราแลกเปลี่ยนที่บันทึกไว้ และตรวจสอบย้อนกลับได้ตั้งแต่ใบประมาณการค่าใช้จ่ายจนถึงการรับชำระครบถ้วน ระเบียบนี้รองรับหลักความโปร่งใสทางการเงินของโปรแกรม GHA สำหรับบริการ medical travel มาตรฐานการบัญชี ฉบับที่ 21 (TAS 21) และนโยบาย Zero-PHI และ Zero-PAN ของโรงพยาบาล (BO-GOV-001, BO-PDPA-001)

## 2. Scope / ขอบเขต

This SOP applies to every international patient, self-pay or funded by a third party, from first enquiry to final settlement. It covers written estimates, the GOP register, deposits, running-bill monitoring, discharge billing, claims, receivable follow-up, foreign-exchange accounting, write-offs and refunds. It binds the roles in section 4. Domestic payers that issue a GOP follow the same controls.

Out of scope: clinical decisions, treatment plans, medical necessity, medical reports and patient records stay in the HIS under the clinical team and Medical Records. The ERP holds only opaque billing references (encounter_ref, payer, cost center, satang amounts) — see BO-GOV-001. VAT on non-medical items is covered by BO-TAX-001, doctor-fee (DF) holds tied to uncollected payer invoices by BO-TAX-002, and longstay residents by BO-LSW-001.

ระเบียบนี้ใช้กับผู้ป่วยต่างชาติทุกราย ทั้งที่ชำระเงินเองและที่มีบุคคลที่สามรับผิดชอบค่าใช้จ่าย ตั้งแต่การสอบถามครั้งแรกจนถึงการรับชำระครบถ้วน ครอบคลุมใบประมาณการค่าใช้จ่าย ทะเบียน GOP เงินมัดจำ การติดตามยอดค่าใช้จ่ายสะสม การออกบิลเมื่อจำหน่าย การวางบิล การติดตามลูกหนี้ การบันทึกบัญชีอัตราแลกเปลี่ยน การตัดหนี้สูญ และการคืนเงิน ผู้ปฏิบัติคือบทบาทตามข้อ 4 กรณี payer ในประเทศที่ออก GOP ให้ใช้การควบคุมเดียวกัน

นอกขอบเขต: การตัดสินใจทางคลินิก แผนการรักษา ความจำเป็นทางการแพทย์ รายงานทางการแพทย์ และเวชระเบียน อยู่ใน HIS ภายใต้ความรับผิดชอบของทีมแพทย์และงานเวชระเบียนเท่านั้น ERP เก็บเฉพาะข้อมูลอ้างอิงทางการเงินแบบไม่ระบุตัวตน (encounter_ref, payer, ศูนย์ต้นทุน และจำนวนเงินหน่วยสตางค์) ดู BO-GOV-001 ส่วนภาษีมูลค่าเพิ่มของรายการที่ไม่ใช่บริการทางการแพทย์อยู่ใน BO-TAX-001 การพักจ่ายค่าตอบแทนแพทย์ (DF) ที่ผูกกับใบแจ้งหนี้ payer ที่ยังเก็บเงินไม่ได้อยู่ใน BO-TAX-002 และผู้พักอาศัย Longstay อยู่ใน BO-LSW-001

## 3. Definitions / คำจำกัดความ

Terms used in the ERP and in this SOP:

คำศัพท์ที่ใช้ใน ERP และระเบียบปฏิบัตินี้

| Term / คำศัพท์ | Definition (EN) | คำจำกัดความ (TH) |
|---|---|---|
| GOP / LOG | Guarantee of Payment / Letter of Guarantee: a written undertaking by a payer (insurer, assistance company, embassy or corporate payer) to pay covered charges | หนังสือรับรองการชำระเงินที่ payer (บริษัทประกันภัย บริษัท assistance สถานทูต หรือองค์กรคู่สัญญา) ออกให้ เพื่อรับรองการชำระค่าใช้จ่ายที่คุ้มครอง |
| Cap and validity | Maximum amount guaranteed, in the GOP currency, and the dates between which the GOP may be used | วงเงินรับรองสูงสุดตามสกุลเงินของ GOP และช่วงวันที่ที่ GOP มีผล |
| Exclusions | Items the payer will not pay; billed to the patient | รายการที่ payer ไม่รับผิดชอบ เรียกเก็บจากผู้ป่วย |
| Deductible | Fixed amount of eligible charges borne by the patient before the payer pays | ค่าเสียหายส่วนแรก คือจำนวนเงินคงที่ที่ผู้ป่วยรับผิดชอบก่อนที่ payer จะจ่าย |
| Co-payment | The patient's share, in basis points (bps), of eligible charges after the deductible | ส่วนร่วมจ่ายของผู้ป่วย คิดเป็น bps ของยอดที่คุ้มครองหลังหักค่าเสียหายส่วนแรก |
| Functional currency | Thai baht (THB); the books are kept in THB under the Accounting Act B.E. 2543 | เงินบาท ซึ่งเป็นสกุลเงินที่ใช้จัดทำบัญชีตามพระราชบัญญัติการบัญชี พ.ศ. 2543 |
| rate_micro | Exchange rate as an integer: THB per one foreign-currency unit × 1,000,000 | อัตราแลกเปลี่ยนแบบจำนวนเต็ม คือจำนวนบาทต่อ 1 หน่วยเงินตราต่างประเทศ คูณ 1,000,000 |
| encounter_ref | Opaque billing reference linking an ERP record to a HIS visit; it carries no personal or clinical data | รหัสอ้างอิงทางการเงินแบบไม่ระบุตัวตนที่เชื่อมรายการใน ERP กับการรับบริการใน HIS ไม่มีข้อมูลส่วนบุคคลหรือข้อมูลทางคลินิก |

## 4. Roles and Responsibilities / บทบาทและหน้าที่

Each role acts only within its ERP permission set.

แต่ละบทบาทปฏิบัติงานภายใต้สิทธิ์ใน ERP ที่กำหนดเท่านั้น

| Role / บทบาท | Responsibility (EN) | หน้าที่ (TH) |
|---|---|---|
| International Service Center (ISC) / ศูนย์บริการผู้ป่วยต่างชาติ | Issues estimates, requests GOPs and top-ups; financial contact for patient and payer | ออกใบประมาณการ ขอ GOP และขอเพิ่มวงเงิน ติดต่อผู้ป่วยและ payer เรื่องการเงิน |
| International Patient Finance / งานการเงินผู้ป่วยต่างชาติ | Maintains the GOP register, verifies terms, splits bills, submits claims | ดูแลทะเบียน GOP ตรวจเงื่อนไข แยกบิล และส่งเอกสารเรียกเก็บ |
| Admission and Cashier / แผนกรับผู้ป่วยในและการเงินรับ | Financial clearance, deposits, patient-portion collection, EDC settlement reconciliation | ตรวจหลักประกันทางการเงิน รับเงินมัดจำและส่วนของผู้ป่วย กระทบยอด settlement ของ EDC |
| Credit Control / งานบริหารลูกหนี้ | Ages receivables, follows up at 30, 60 and 90 days, manages disputes and payer holds | จัดอายุหนี้ ติดตามที่ 30, 60 และ 90 วัน ดูแลข้อโต้แย้งและการระงับเครดิต |
| General Ledger Accounting / งานบัญชีแยกประเภท | Loads exchange rates, runs revaluation and ECL, reconciles AR and deposits | นำเข้าอัตราแลกเปลี่ยน ปรับมูลค่าและตั้ง ECL กระทบยอดลูกหนี้และเงินมัดจำ |
| Treasury / งานบริหารเงิน | Identifies remittances, records bank charges, executes refunds | ตรวจเงินโอนเข้า บันทึกค่าธรรมเนียมธนาคาร ดำเนินการคืนเงิน |
| Medical Records / งานเวชระเบียน | Releases medical reports from the HIS via the payer's secure portal | ส่งรายงานทางการแพทย์จาก HIS ผ่านพอร์ทัลที่ปลอดภัยของ payer |
| Finance Manager, CFO and Executive Committee / ผู้จัดการฝ่ายการเงิน CFO และคณะกรรมการบริหาร | Approve overrides, refunds and write-offs within their authority (5.8) | อนุมัติการยกเว้น การคืนเงิน และการตัดหนี้สูญตามอำนาจ (ข้อ 5.8) |

## 5. Procedure / ขั้นตอนปฏิบัติ

### 5.1 Pre-Arrival Written Estimate / ใบประมาณการค่าใช้จ่ายก่อนเดินทาง

1. Before travel or admission ISC issues a written estimate from the ERP price list for the package or service group that the clinical team has requested in the HIS. The ERP prices billing items only; it never derives an estimate from clinical information.
2. The estimate shows a range in THB (lower and upper bound), the issue date, a validity of 30 days (Hospital policy), what is included and what is excluded — for example a longer stay than estimated, services added during the stay, charges of accompanying persons, non-medical items, and bank or card fees.
3. THB is the authoritative currency. A foreign-currency figure is indicative only and shows its rate date.
4. Each estimate is saved as `estimate_ref` with a version number and linked to the encounter_ref. A revision creates a new version; earlier versions are never overwritten.

1. ก่อนผู้ป่วยเดินทางหรือเข้ารับบริการ ISC ออกใบประมาณการค่าใช้จ่ายเป็นลายลักษณ์อักษรจากอัตราค่าบริการใน ERP ตามแพ็กเกจหรือกลุ่มบริการที่ทีมแพทย์ระบุไว้ใน HIS โดย ERP คิดราคารายการเรียกเก็บเท่านั้น ไม่นำข้อมูลทางคลินิกมาคำนวณ
2. ใบประมาณการแสดงช่วงราคาเป็นเงินบาท (ขั้นต่ำและขั้นสูง) วันที่ออก อายุใบประมาณการ 30 วัน (นโยบายโรงพยาบาล) รายการที่รวมและรายการที่ไม่รวม เช่น การพักนานกว่าที่ประมาณไว้ บริการที่เพิ่มระหว่างพัก ค่าใช้จ่ายของผู้ติดตาม รายการที่ไม่ใช่บริการทางการแพทย์ และค่าธรรมเนียมธนาคารหรือบัตร
3. จำนวนเงินบาทเป็นจำนวนที่ใช้อ้างอิงเป็นหลัก ตัวเลขสกุลเงินอื่นเป็นเพียงค่าโดยประมาณและต้องระบุวันที่ของอัตราแลกเปลี่ยนกำกับ
4. ใบประมาณการแต่ละฉบับบันทึกเป็น `estimate_ref` พร้อมเลขเวอร์ชันและผูกกับ encounter_ref เมื่อปรับประมาณการให้สร้างเวอร์ชันใหม่ ห้ามบันทึกทับฉบับเดิม

### 5.2 GOP Request, Receipt and Register / การขอ การรับ และการลงทะเบียน GOP

1. ISC requests the GOP through the payer's portal once the appointment is confirmed; the register entry starts as `REQUESTED`.
2. On receipt, International Patient Finance confirms the payer has a contract in force and records the terms: `RECEIVED`.
3. A second finance officer verifies the entry against the letter (maker-checker) and sets it `ACTIVE`. Only an `ACTIVE` GOP supports credit.
4. Register fields: `gop_ref`, payer, encounter_ref (opaque), cap amount and currency, validity dates, deductible, co-pay bps, exclusions text, status. Flow: `REQUESTED → RECEIVED → ACTIVE → TOP_UP_REQUESTED → EXHAUSTED/EXPIRED → BILLED → SETTLED`.
5. A GOP letter may contain medical details: it is filed in the HIS document store and the ERP keeps only its reference. Exclusions text is written as billing categories, never a diagnosis, and GOP letters never go through Gmail or Drive (BO-PDPA-001).

1. ISC ขอ GOP ผ่านพอร์ทัลของ payer เมื่อยืนยันนัดหมายแล้ว รายการในทะเบียนเริ่มที่สถานะ `REQUESTED`
2. เมื่อได้รับ GOP งานการเงินผู้ป่วยต่างชาติตรวจว่าสัญญากับ payer ยังมีผล แล้วบันทึกเงื่อนไข สถานะเป็น `RECEIVED`
3. เจ้าหน้าที่การเงินคนที่สองตรวจทานรายการเทียบกับหนังสือ (maker-checker) แล้วปรับเป็น `ACTIVE` เฉพาะ GOP สถานะ `ACTIVE` เท่านั้นที่ใช้ให้เครดิตได้
4. ข้อมูลในทะเบียน: `gop_ref`, payer, encounter_ref (ไม่ระบุตัวตน), วงเงินและสกุลเงิน, วันที่มีผล, ค่าเสียหายส่วนแรก, ส่วนร่วมจ่ายเป็น bps, ข้อความข้อยกเว้น และสถานะ ลำดับสถานะ: `REQUESTED → RECEIVED → ACTIVE → TOP_UP_REQUESTED → EXHAUSTED/EXPIRED → BILLED → SETTLED`
5. หนังสือ GOP อาจมีรายละเอียดทางการแพทย์ จึงเก็บตัวหนังสือในคลังเอกสารของ HIS และ ERP เก็บเฉพาะรหัสอ้างอิง ข้อความข้อยกเว้นให้เขียนเป็นหมวดรายการเรียกเก็บ ห้ามระบุการวินิจฉัย และห้ามส่งหรือเก็บหนังสือ GOP ผ่าน Gmail หรือ Drive (BO-PDPA-001)

### 5.3 Admission Financial Clearance and Deposits / การตรวจสอบหลักประกันทางการเงินก่อนรับเข้าและเงินมัดจำ

No patient is admitted on credit without an `ACTIVE` GOP or a deposit. The ERP will not set a billing account to payer credit unless the linked GOP is `ACTIVE` and its validity covers the admission date; an override needs the Finance Manager and a reason code, and is logged. Financial clearance never delays emergency care: the decision to treat belongs to the clinical team, and the account is cleared retrospectively on the next business day (Hospital policy).

Self-pay international patients pay a deposit of 100% of the lower bound of the estimate before admission (Hospital policy). Where a GOP cap is below that lower bound, a deposit for the difference is collected from the patient. The deposit is a liability (customer deposit), not revenue: `Dr. Bank or EDC clearing — Cr. Customer deposits`. A deposit receipt is issued and the deposit is applied to the final bill at discharge.

ห้ามรับผู้ป่วยเข้าพักแบบเครดิตหากไม่มี GOP สถานะ `ACTIVE` หรือเงินมัดจำ ERP จะไม่ให้ตั้งบัญชีเรียกเก็บเป็นประเภทเครดิต payer เว้นแต่ GOP ที่ผูกไว้มีสถานะ `ACTIVE` และช่วงวันที่มีผลครอบคลุมวันรับเข้า การยกเว้นต้องได้รับอนุมัติจากผู้จัดการฝ่ายการเงินพร้อมรหัสเหตุผล และระบบบันทึกร่องรอยไว้ ทั้งนี้การตรวจสอบหลักประกันทางการเงินต้องไม่ทำให้การดูแลผู้ป่วยฉุกเฉินล่าช้า การตัดสินใจให้การรักษาเป็นของทีมแพทย์ และให้ดำเนินการด้านการเงินย้อนหลังภายในวันทำการถัดไป (นโยบายโรงพยาบาล)

ผู้ป่วยต่างชาติที่ชำระเงินเองต้องวางเงินมัดจำ 100% ของประมาณการขั้นต่ำก่อนรับเข้า (นโยบายโรงพยาบาล) หากวงเงิน GOP ต่ำกว่าประมาณการขั้นต่ำ ให้เรียกเก็บเงินมัดจำจากผู้ป่วยเท่ากับส่วนต่าง เงินมัดจำเป็นหนี้สิน (เงินมัดจำรับจากลูกค้า) ไม่ใช่รายได้ บันทึกบัญชี `Dr. เงินฝากธนาคารหรือ EDC clearing — Cr. เงินมัดจำรับจากลูกค้า` พร้อมออกใบรับเงินมัดจำ และนำไปหักกับบิลสุดท้ายเมื่อจำหน่าย

### 5.4 Running-Bill Monitoring and Top-Up / การติดตามยอดค่าใช้จ่ายสะสมและการขอเพิ่มวงเงิน

1. Billing lines arrive from the HIS by encounter_ref, and the ERP totals unbilled charges for every open GOP at least daily.
2. When unbilled charges reach 80% of the GOP cap the ERP raises a top-up task. Integer test: `running_bill_satang × 10,000 ≥ 8,000 × cap_satang`. A foreign-currency cap is compared at the latest stored reference rate; the GOP currency amount stays binding.
3. International Patient Finance requests the top-up from the payer on the same business day (Hospital policy). The GOP moves to `TOP_UP_REQUESTED` and back to `ACTIVE` once the revised cap is recorded and verified.
4. If the cap is reached without a top-up the GOP becomes `EXHAUSTED`; if the validity date passes it becomes `EXPIRED`. Later charges are the patient's responsibility; a further deposit is requested. ISC reports the financial status only; how care continues is decided by the physician and the patient.

1. รายการค่าใช้จ่ายส่งมาจาก HIS ตาม encounter_ref และ ERP รวมยอดที่ยังไม่ออกบิลของ GOP ที่เปิดอยู่อย่างน้อยวันละครั้ง
2. เมื่อยอดค่าใช้จ่ายที่ยังไม่ออกบิลถึง 80% ของวงเงิน GOP ERP สร้างงานขอเพิ่มวงเงิน (top-up task) โดยทดสอบด้วยจำนวนเต็ม `running_bill_satang × 10,000 ≥ 8,000 × cap_satang` วงเงินที่เป็นเงินตราต่างประเทศให้เปรียบเทียบด้วยอัตราอ้างอิงล่าสุดในระบบ โดยจำนวนที่ผูกพันยังเป็นสกุลเงินตาม GOP
3. งานการเงินผู้ป่วยต่างชาติส่งคำขอเพิ่มวงเงินถึง payer ภายในวันทำการเดียวกัน (นโยบายโรงพยาบาล) สถานะ GOP เปลี่ยนเป็น `TOP_UP_REQUESTED` และกลับเป็น `ACTIVE` เมื่อบันทึกและตรวจทานวงเงินที่ปรับแล้ว
4. หากค่าใช้จ่ายเต็มวงเงินโดยยังไม่ได้รับการเพิ่มวงเงิน GOP เปลี่ยนเป็น `EXHAUSTED` หากพ้นวันที่มีผลเปลี่ยนเป็น `EXPIRED` ค่าใช้จ่ายหลังจากนั้นเป็นความรับผิดชอบของผู้ป่วยและให้เรียกเงินมัดจำเพิ่ม ISC แจ้งเฉพาะสถานะทางการเงิน ส่วนการรักษาจะดำเนินต่ออย่างไรเป็นการตัดสินใจของแพทย์และผู้ป่วย

### 5.5 Discharge Billing and Bill Split / การออกบิลเมื่อจำหน่ายและการแยกบิล

At discharge the final bill received from the HIS billing interface is split in the ERP into a payer portion and a patient portion, in this fixed order and in integer satang:

1. Non-covered items (exclusions) go to the patient; eligible amount = final bill − non-covered items.
2. The deductible goes to the patient.
3. Co-pay = `round_half_up((eligible − deductible) × copay_bps ÷ 10,000)`, paid by the patient.
4. Payer portion = eligible − deductible − co-pay; any amount above the GOP cap moves to the patient. Control check: payer portion + patient portion = final bill, to the satang.

The patient portion is collected before discharge; the deposit is applied first and any excess is refunded (5.10). The payer invoice is issued in THB unless the payer contract requires another currency (5.9), and the GOP status changes to `BILLED`. Tax codes for non-medical items follow BO-TAX-001.

เมื่อจำหน่ายผู้ป่วย บิลสุดท้ายที่รับจากระบบเรียกเก็บของ HIS จะถูกแยกใน ERP เป็นส่วนของ payer และส่วนของผู้ป่วย ตามลำดับต่อไปนี้ โดยคำนวณเป็นจำนวนเต็มหน่วยสตางค์

1. รายการที่ไม่คุ้มครอง (ข้อยกเว้น) เป็นส่วนของผู้ป่วย และยอดที่คุ้มครอง (eligible) = บิลสุดท้าย − รายการที่ไม่คุ้มครอง
2. ค่าเสียหายส่วนแรกเป็นส่วนของผู้ป่วย
3. ส่วนร่วมจ่าย = `round_half_up((eligible − deductible) × copay_bps ÷ 10,000)` ผู้ป่วยเป็นผู้ชำระ
4. ส่วนของ payer = eligible − deductible − co-pay หากเกินวงเงิน GOP ส่วนที่เกินโอนเป็นส่วนของผู้ป่วย จุดตรวจสอบ: ส่วนของ payer + ส่วนของผู้ป่วย = บิลสุดท้าย ตรงกันทุกสตางค์

ส่วนของผู้ป่วยต้องเรียกเก็บให้ครบก่อนออกจากโรงพยาบาล โดยนำเงินมัดจำมาหักก่อนและคืนส่วนที่เกิน (ข้อ 5.10) ใบแจ้งหนี้ payer ออกเป็นเงินบาท เว้นแต่สัญญากับ payer กำหนดสกุลเงินอื่น (ข้อ 5.9) และสถานะ GOP เปลี่ยนเป็น `BILLED` รหัสภาษีของรายการที่ไม่ใช่บริการทางการแพทย์เป็นไปตาม BO-TAX-001

### 5.6 Claim Submission to the Payer / การส่งเอกสารเรียกเก็บเงินไปยัง payer

1. International Patient Finance submits the claim within 7 calendar days of discharge (Hospital policy) with the invoice, the GOP and the itemised bill.
2. Medical reports required by the payer are released from the HIS by Medical Records through the payer's secure portal — never by Gmail or Drive (BO-PDPA-001). The ERP stores only the document reference and the release date.
3. Disclosure to a payer abroad is a transfer of sensitive personal data. The legal basis under PDPA Sec. 26 and the transfer basis under Sec. 28–29 are confirmed under BO-PDPA-001 before any report is sent.
4. The ERP claim record holds `claim_ref`, submission date, channel, document checklist and the payer's acknowledgement reference. A claim returned as incomplete is corrected and re-submitted within 3 business days (Hospital policy).

1. งานการเงินผู้ป่วยต่างชาติส่งเอกสารเรียกเก็บภายใน 7 วันปฏิทินนับจากวันจำหน่าย (นโยบายโรงพยาบาล) ประกอบด้วยใบแจ้งหนี้ GOP และใบแจ้งรายการค่าใช้จ่ายโดยละเอียด
2. รายงานทางการแพทย์ที่ payer ต้องการ ให้งานเวชระเบียนส่งจาก HIS ผ่านพอร์ทัลที่ปลอดภัยของ payer เท่านั้น ห้ามส่งทาง Gmail หรือ Drive (BO-PDPA-001) ERP เก็บเฉพาะรหัสอ้างอิงเอกสารและวันที่ส่ง
3. การเปิดเผยข้อมูลแก่ payer ในต่างประเทศเป็นการโอนข้อมูลส่วนบุคคลที่มีความอ่อนไหว ต้องยืนยันฐานทางกฎหมายตามมาตรา 26 และฐานการโอนตามมาตรา 28–29 แห่ง พ.ร.บ.คุ้มครองข้อมูลส่วนบุคคล พ.ศ. 2562 ตาม BO-PDPA-001 ก่อนส่งรายงานใด ๆ
4. ระเบียนการเรียกเก็บใน ERP ประกอบด้วย `claim_ref` วันที่ส่ง ช่องทาง รายการตรวจสอบเอกสาร และเลขรับเรื่องของ payer เอกสารที่ถูกตีกลับว่าไม่ครบให้แก้ไขและส่งใหม่ภายใน 3 วันทำการ (นโยบายโรงพยาบาล)

### 5.7 AR Follow-Up, Disputes and Short Payments / การติดตามลูกหนี้ ข้อโต้แย้ง และการชำระไม่ครบ

Credit Control ages payer receivables from the invoice date and follows up (Hospital policy): at 30 days a statement and reminder to the payer's claims contact; at 60 days escalation to the payer's account manager and the Finance Manager; at 90 days a formal demand and CFO review. A payer more than 90 days overdue goes on credit-control hold: its new GOPs are not accepted and its patients pay a deposit until the balance is cleared.

A short payment is matched and the difference coded with one reason: non-covered, tariff difference, missing document or bank charge. Non-covered amounts are re-billed to the patient; tariff differences are checked against the contract price list and credited (Hospital error) or disputed; missing documents are re-sent; bank charges are expensed (5.10). Each dispute has an owner and a due date in the ERP.

งานบริหารลูกหนี้จัดอายุหนี้ของ payer นับจากวันที่ใบแจ้งหนี้ และติดตามดังนี้ (นโยบายโรงพยาบาล) ครบ 30 วัน ส่งใบแจ้งยอดและหนังสือเตือนถึงผู้ประสานงานสินไหมของ payer ครบ 60 วัน ยกระดับถึงผู้จัดการบัญชีลูกค้าของ payer และผู้จัดการฝ่ายการเงิน ครบ 90 วัน ออกหนังสือทวงถามอย่างเป็นทางการและเสนอ CFO ทบทวน payer ที่ค้างชำระเกิน 90 วันจะถูกระงับเครดิต (credit-control hold) คือไม่รับ GOP ใหม่ของ payer รายนั้น และผู้ป่วยต้องวางเงินมัดจำจนกว่าจะชำระยอดค้าง

เมื่อได้รับชำระต่ำกว่าใบแจ้งหนี้ ให้จับคู่รายการและระบุรหัสเหตุผลของส่วนต่าง ได้แก่ รายการไม่คุ้มครอง (non-covered) ส่วนต่างอัตราค่าบริการ (tariff difference) เอกสารไม่ครบ (missing document) หรือค่าธรรมเนียมธนาคาร (bank charge) รายการไม่คุ้มครองให้เรียกเก็บจากผู้ป่วย ส่วนต่างอัตราค่าบริการให้ตรวจกับราคาตามสัญญาแล้วออกใบลดหนี้ (กรณีโรงพยาบาลผิดพลาด) หรือโต้แย้งกลับ เอกสารไม่ครบให้ส่งเพิ่ม และค่าธรรมเนียมธนาคารให้บันทึกเป็นค่าใช้จ่าย (ข้อ 5.10) ทุกข้อโต้แย้งต้องมีผู้รับผิดชอบและวันครบกำหนดใน ERP

### 5.8 Write-Off Authority and Expected Credit Loss / อำนาจอนุมัติตัดหนี้สูญและค่าเผื่อผลขาดทุนด้านเครดิต

A receivable is written off only after documented collection effort and with approval under this matrix (Hospital policy), per write-off request: up to THB 10,000.00 (1,000,000 satang) — Finance Manager; above that and up to THB 100,000.00 (10,000,000 satang) — CFO; above THB 100,000.00 — Executive Committee. Requests may not be split to stay under a threshold; the ERP totals open requests per payer account. Tax deductibility of a bad debt is assessed separately — per current regulation, verify with the Tax Manager.

Expected credit loss (ECL) is provided monthly under TFRS 9 with a provision matrix by aging bucket (0–30, 31–60, 61–90 and over 90 days from invoice date). Rates are held in bps in the ERP rate table, based on the Hospital's loss history and approved by the CFO each year: `ecl_satang = round_half_up(balance_satang × rate_bps ÷ 10,000)`. Disputed balances and payers on hold are assessed individually.

การตัดจำหน่ายลูกหนี้ทำได้เมื่อมีหลักฐานการติดตามทวงถามครบถ้วนและได้รับอนุมัติตามอำนาจอนุมัติต่อคำขอดังนี้ (นโยบายโรงพยาบาล) ไม่เกิน 10,000.00 บาท (1,000,000 สตางค์) ผู้จัดการฝ่ายการเงิน เกินกว่านั้นแต่ไม่เกิน 100,000.00 บาท (10,000,000 สตางค์) CFO และเกิน 100,000.00 บาท คณะกรรมการบริหาร ห้ามแบ่งคำขอเพื่อให้ต่ำกว่าวงเงินอนุมัติ โดย ERP รวมยอดคำขอที่ค้างอยู่ตามบัญชี payer ส่วนการหักหนี้สูญเป็นรายจ่ายทางภาษีให้พิจารณาแยกต่างหากตามหลักเกณฑ์ปัจจุบัน โดยตรวจสอบกับผู้จัดการภาษี

ค่าเผื่อผลขาดทุนด้านเครดิตที่คาดว่าจะเกิดขึ้น (ECL) ตั้งทุกเดือนตาม TFRS 9 โดยใช้ตารางอัตราตามช่วงอายุหนี้ (0–30, 31–60, 61–90 และเกิน 90 วันนับจากวันที่ใบแจ้งหนี้) อัตราเก็บเป็น bps ในตารางอัตราของ ERP อ้างอิงประวัติการสูญเสียของโรงพยาบาลและ CFO อนุมัติทุกปี `ecl_satang = round_half_up(balance_satang × rate_bps ÷ 10,000)` ยอดที่มีข้อโต้แย้งและ payer ที่ถูกระงับเครดิตให้ประเมินเป็นรายกรณี

### 5.9 Multi-Currency Invoicing, Receipts and Revaluation / การออกใบแจ้งหนี้ การรับชำระ และการปรับมูลค่าลูกหนี้หลายสกุลเงิน

1. Invoices are denominated in THB by default. When a payer contract requires a foreign-currency invoice, the ERP stores the document amount in integer minor units of that currency (USD cents; JPY has 0 decimals; KWD has 3 decimals) plus the THB satang equivalent.
2. The exchange rate is the Bank of Thailand reference rate of the invoice date, stored as `rate_micro` (an integer scaled by 1,000,000). If no rate is published for a date, the most recent published rate is used (Hospital policy).
3. Conversion: `thb_satang = round_half_up(amount_minor × rate_micro × 100 ÷ (10^minor_decimals × 1,000,000))`.
4. A receipt is translated at the rate of the receipt date; the difference is posted to realised FX gain or loss.
5. At month-end, open foreign-currency receivables are revalued at the closing rate; the difference is posted to unrealised FX gain or loss and reversed on day 1 of the next month (TAS 21).

1. ใบแจ้งหนี้ออกเป็นเงินบาทเป็นหลัก เมื่อสัญญากับ payer กำหนดให้ออกเป็นเงินตราต่างประเทศ ERP เก็บจำนวนเงินตามเอกสารเป็นจำนวนเต็มในหน่วยย่อยของสกุลเงินนั้น (USD เป็นเซนต์ JPY ไม่มีทศนิยม KWD มีทศนิยม 3 ตำแหน่ง) ควบคู่กับมูลค่าเทียบเท่าเป็นสตางค์
2. อัตราแลกเปลี่ยนใช้อัตราอ้างอิงของธนาคารแห่งประเทศไทย ณ วันที่ใบแจ้งหนี้ เก็บเป็น `rate_micro` (จำนวนเต็มที่คูณด้วย 1,000,000) หากวันใดไม่มีการประกาศอัตรา ให้ใช้อัตราที่ประกาศล่าสุดก่อนหน้า (นโยบายโรงพยาบาล)
3. สูตรแปลงค่า: `thb_satang = round_half_up(amount_minor × rate_micro × 100 ÷ (10^minor_decimals × 1,000,000))`
4. เงินรับชำระแปลงค่าด้วยอัตรา ณ วันที่รับเงิน ผลต่างบันทึกเป็นกำไรหรือขาดทุนจากอัตราแลกเปลี่ยนที่เกิดขึ้นจริง
5. ณ สิ้นเดือน ลูกหนี้เงินตราต่างประเทศที่ยังค้างอยู่ให้ปรับมูลค่าด้วยอัตราปิด ผลต่างบันทึกเป็นกำไรหรือขาดทุนจากอัตราแลกเปลี่ยนที่ยังไม่เกิดขึ้นจริง และกลับรายการในวันที่ 1 ของเดือนถัดไป (TAS 21)

### 5.10 Card Payments, Bank Charges and Refunds / การรับชำระด้วยบัตร ค่าธรรมเนียมธนาคาร และการคืนเงิน

- Card payments are taken only on the bank's EDC terminal or payment gateway. The ERP records the approval code, terminal ID, settlement batch reference and amount only — never the card number, security code or expiry date — and staff do not write card details in notes, e-mail or ERP remarks (Zero-PAN, BO-GOV-001).
- The Cashier reconciles every EDC settlement batch to ERP receipts daily; differences are cleared on the next business day (Hospital policy).
- Charges deducted by remitting or intermediary banks are posted to bank-charge expense when the receipt is applied; they are not left as open AR.
- Excess deposits are refunded within 14 days (Hospital policy) to the original payment channel: a card refund goes through the same acquirer quoting the original approval code, a transfer goes back to the remitting account. Refunds need Finance Manager approval and are never paid to a third party.

- การรับชำระด้วยบัตรทำผ่านเครื่อง EDC ของธนาคารหรือ payment gateway เท่านั้น ERP บันทึกเฉพาะรหัสอนุมัติ (approval code) หมายเลขเครื่อง (terminal ID) เลขอ้างอิงชุด settlement และจำนวนเงิน ไม่บันทึกหมายเลขบัตร รหัสความปลอดภัย หรือวันหมดอายุ และห้ามเจ้าหน้าที่จดข้อมูลบัตรลงในบันทึก อีเมล หรือช่องหมายเหตุของ ERP (Zero-PAN, BO-GOV-001)
- Cashier กระทบยอด settlement ของเครื่อง EDC ทุกชุดกับใบเสร็จใน ERP ทุกวัน ผลต่างต้องเคลียร์ภายในวันทำการถัดไป (นโยบายโรงพยาบาล)
- ค่าธรรมเนียมที่ธนาคารผู้โอนหรือธนาคารตัวกลางหักไว้ ให้บันทึกเป็นค่าธรรมเนียมธนาคารเมื่อจับคู่รับชำระ ไม่ปล่อยค้างเป็นลูกหนี้
- เงินมัดจำส่วนเกินคืนภายใน 14 วัน (นโยบายโรงพยาบาล) ผ่านช่องทางเดิมที่รับชำระ กรณีบัตรให้คืนผ่านธนาคารผู้รับบัตรรายเดิมโดยอ้างอิงรหัสอนุมัติเดิม กรณีเงินโอนให้คืนเข้าบัญชีที่โอนมา การคืนเงินต้องได้รับอนุมัติจากผู้จัดการฝ่ายการเงิน และห้ามจ่ายให้บุคคลที่สาม

## 6. ERP Controls and Records / การควบคุมในระบบ ERP และบันทึก

### 6.1 System Controls / การควบคุมในระบบ

- Integer money: every amount is int64 satang or the integer minor unit of the document currency. No floating-point values are stored; rounding is half-up at the satang and only at the points defined in this SOP.
- Maker-checker and audit trail: GOP activation and cap changes, rate-table loads by General Ledger Accounting, write-offs and refunds each need a second user; a rate cannot be typed on a document. Statuses move only along the defined flow, and every change records the user, the time and the before and after values.
- Data minimisation: the ERP holds encounter_ref, payer, cost center and amounts — no diagnosis, no medical report, no GOP letter image. Outbound e-mails and exports pass the DLP guard, and task notifications are opaque deep links without patient identifiers (BO-PDPA-001).

- จำนวนเงินเป็นจำนวนเต็ม: ทุกจำนวนเก็บเป็น int64 หน่วยสตางค์ หรือหน่วยย่อยของสกุลเงินตามเอกสาร ไม่เก็บค่าแบบทศนิยมลอยตัว การปัดเศษใช้วิธีปัดครึ่งขึ้น (half-up) ที่หลักสตางค์ และปัดเฉพาะจุดที่ระเบียบนี้กำหนด
- Maker-checker และร่องรอยการตรวจสอบ: การเปิดใช้งาน GOP และการแก้ไขวงเงิน การนำเข้าตารางอัตราแลกเปลี่ยนโดยงานบัญชีแยกประเภท การตัดหนี้สูญ และการคืนเงิน ต้องมีผู้ใช้คนที่สองตรวจทาน และผู้ใช้พิมพ์อัตราเองบนเอกสารไม่ได้ สถานะเปลี่ยนได้ตามลำดับที่กำหนดเท่านั้น และทุกการเปลี่ยนแปลงบันทึกผู้ใช้ เวลา และค่าก่อนและหลัง
- การเก็บข้อมูลเท่าที่จำเป็น: ERP เก็บ encounter_ref, payer, ศูนย์ต้นทุน และจำนวนเงิน ไม่เก็บการวินิจฉัย รายงานทางการแพทย์ หรือภาพหนังสือ GOP อีเมลขาออกและไฟล์ส่งออกต้องผ่าน DLP guard และการแจ้งเตือนงานเป็น deep link ที่ไม่มีข้อมูลระบุตัวผู้ป่วย (BO-PDPA-001)

### 6.2 Records and Retention / บันทึกและระยะเวลาจัดเก็บ

Accounting documents are kept for at least 5 years under the Accounting Act B.E. 2543 and tax records as the Revenue Code requires; other records follow the Hospital record-retention schedule.

เอกสารประกอบการลงบัญชีเก็บไม่น้อยกว่า 5 ปีตามพระราชบัญญัติการบัญชี พ.ศ. 2543 เอกสารภาษีเก็บตามที่ประมวลรัษฎากรกำหนด ส่วนบันทึกอื่นเก็บตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล

| Record / บันทึก | Kept in / จัดเก็บที่ | Retention / ระยะเวลาจัดเก็บ |
|---|---|---|
| Written estimate, all versions / ใบประมาณการทุกเวอร์ชัน | ERP | Hospital record-retention schedule / ตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล |
| GOP register entry and versions / รายการทะเบียน GOP และเวอร์ชัน | ERP; letter in the HIS document store / ตัวหนังสืออยู่ในคลังเอกสารของ HIS | Hospital record-retention schedule / ตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล |
| Invoices, receipts, deposit receipts, credit notes and journals / ใบแจ้งหนี้ ใบเสร็จ ใบรับเงินมัดจำ ใบลดหนี้ และรายการบัญชี | ERP | ≥ 5 years / ไม่น้อยกว่า 5 ปี |
| Exchange-rate table and revaluation runs / ตารางอัตราแลกเปลี่ยนและผลการปรับมูลค่า | ERP | ≥ 5 years, with the journals they support / ไม่น้อยกว่า 5 ปี พร้อมรายการบัญชีที่เกี่ยวข้อง |
| EDC settlement reports and reconciliations / รายงาน settlement ของ EDC และการกระทบยอด | ERP and Cashier / ERP และ Cashier | ≥ 5 years / ไม่น้อยกว่า 5 ปี |
| Write-off requests and approvals / คำขอและการอนุมัติตัดหนี้สูญ | ERP | ≥ 5 years / ไม่น้อยกว่า 5 ปี |
| Claim log, dispute log and follow-up notes / ทะเบียนการเรียกเก็บ ทะเบียนข้อโต้แย้ง และบันทึกการติดตาม | ERP | Hospital record-retention schedule / ตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล |

### 6.3 Month-End Close Checks / การตรวจสอบก่อนปิดบัญชีสิ้นเดือน

Before the period is closed General Ledger Accounting confirms that: the receivable sub-ledger by payer and the customer-deposit sub-ledger by encounter_ref each agree with the general ledger to the satang; the EDC clearing account holds only batches awaiting bank settlement; receipts that could not be matched are held as unapplied cash and cleared within 5 business days (Hospital policy); the revaluation run covered every open foreign-currency invoice and its reversal is scheduled for day 1; and the ECL run used the approved rate table. Revaluation journals are system-generated; a manual FX journal needs CFO approval.

ก่อนปิดงวด งานบัญชีแยกประเภทยืนยันว่า บัญชีย่อยลูกหนี้ราย payer และบัญชีย่อยเงินมัดจำราย encounter_ref ตรงกับบัญชีแยกประเภททุกสตางค์ บัญชี EDC clearing มีเฉพาะชุดรายการที่รอธนาคารโอนเงินเข้า เงินรับที่จับคู่ไม่ได้พักไว้เป็นเงินรับรอจับคู่ (unapplied cash) และเคลียร์ภายใน 5 วันทำการ (นโยบายโรงพยาบาล) การปรับมูลค่าครอบคลุมใบแจ้งหนี้เงินตราต่างประเทศที่ค้างอยู่ทุกฉบับและตั้งกลับรายการในวันที่ 1 แล้ว และการคำนวณ ECL ใช้ตารางอัตราที่อนุมัติ รายการปรับมูลค่าสร้างโดยระบบ การบันทึกรายการอัตราแลกเปลี่ยนด้วยมือต้องได้รับอนุมัติจาก CFO

## 7. KPIs and Monitoring / ตัวชี้วัดและการติดตาม

The Finance Manager reviews the indicators below monthly with ISC and Credit Control, and the CFO reports receivable aging, FX gain or loss and write-offs to the Executive Committee each quarter. All targets are Hospital policy values set by the CFO and reviewed annually; ratios are computed in basis points with integer arithmetic. A result below target for two consecutive months requires a corrective action plan recorded in the ERP.

ผู้จัดการฝ่ายการเงินทบทวนตัวชี้วัดด้านล่างทุกเดือนร่วมกับ ISC และงานบริหารลูกหนี้ และ CFO รายงานอายุหนี้ กำไรหรือขาดทุนจากอัตราแลกเปลี่ยน และการตัดหนี้สูญต่อคณะกรรมการบริหารทุกไตรมาส เป้าหมายทั้งหมดเป็นค่าตามนโยบายโรงพยาบาลที่ CFO กำหนดและทบทวนทุกปี อัตราส่วนคำนวณเป็น bps ด้วยเลขจำนวนเต็ม หากผลต่ำกว่าเป้าหมายติดต่อกัน 2 เดือน ต้องจัดทำแผนแก้ไขและบันทึกใน ERP

| KPI / ตัวชี้วัด | Formula / สูตร | Target (Hospital policy) / เป้าหมาย (นโยบายโรงพยาบาล) | Frequency / ความถี่ |
|---|---|---|---|
| GOP obtained before admission / ได้รับ GOP ก่อนรับเข้า | payer-credit admissions with an ACTIVE GOP at admission × 10,000 ÷ all payer-credit admissions | ≥ 9,800 bps (98.00%) | Monthly / รายเดือน |
| DSO, international payers / ระยะเวลาเก็บหนี้เฉลี่ยของ payer ต่างชาติ | closing AR × days in period ÷ credit billings in period | ≤ 60 days / ไม่เกิน 60 วัน | Monthly / รายเดือน |
| Claims submitted within 7 days / ส่งเอกสารเรียกเก็บภายใน 7 วัน | claims submitted ≤ 7 calendar days after discharge × 10,000 ÷ all claims | ≥ 9,500 bps (95.00%) | Monthly / รายเดือน |
| Denial and short-payment rate / อัตราการปฏิเสธและชำระไม่ครบ | (denied + short-paid satang) × 10,000 ÷ claimed satang | ≤ 300 bps (3.00%) | Monthly / รายเดือน |
| Unapplied cash / เงินรับรอจับคู่ | unapplied receipts older than 5 business days | THB 0.00 | Weekly / รายสัปดาห์ |

## 8. Worked Examples / ตัวอย่างการคำนวณ

### 8.1 USD Invoice and Realised FX Loss / ใบแจ้งหนี้สกุล USD และขาดทุนจากอัตราแลกเปลี่ยนที่เกิดขึ้นจริง

A payer contract requires an invoice of USD 12,500.00 (1,250,000 cents). The rate on the invoice date is 35.250000 THB/USD (rate_micro 35,250,000): 1,250,000 × 35,250,000 × 100 ÷ (100 × 1,000,000) = 44,062,500 satang = THB 440,625.00. The payer pays USD 12,500.00 when the rate is 34.900000 (rate_micro 34,900,000), which is THB 436,250.00 (43,625,000 satang). Realised FX loss = 44,062,500 − 43,625,000 = 437,500 satang = THB 4,375.00.

สัญญากับ payer กำหนดให้ออกใบแจ้งหนี้ USD 12,500.00 (1,250,000 เซนต์) อัตรา ณ วันที่ใบแจ้งหนี้ 35.250000 บาทต่อ USD (rate_micro 35,250,000) คำนวณ 1,250,000 × 35,250,000 × 100 ÷ (100 × 1,000,000) = 44,062,500 สตางค์ = 440,625.00 บาท ต่อมา payer ชำระ USD 12,500.00 ในวันที่อัตราเท่ากับ 34.900000 (rate_micro 34,900,000) คิดเป็น 436,250.00 บาท (43,625,000 สตางค์) ขาดทุนจากอัตราแลกเปลี่ยนที่เกิดขึ้นจริง = 44,062,500 − 43,625,000 = 437,500 สตางค์ = 4,375.00 บาท

```
Invoice date / วันที่ใบแจ้งหนี้
  Dr. AR — international payer (USD 12,500.00)   440,625.00
      Cr. Patient service revenue                            440,625.00
Receipt date / วันที่รับเงิน
  Dr. Bank                                       436,250.00
  Dr. Realised FX loss                             4,375.00
      Cr. AR — international payer                           440,625.00
```

### 8.2 JPY Invoice with No Decimals / ใบแจ้งหนี้สกุล JPY ซึ่งไม่มีทศนิยม

An invoice of JPY 1,500,000 (0 decimals, so the minor-unit amount is 1,500,000) at 0.235000 THB/JPY (rate_micro 235,000): 1,500,000 × 235,000 × 100 ÷ (1 × 1,000,000) = 35,250,000 satang = THB 352,500.00. The divisor 10^0 = 1 is what distinguishes a zero-decimal currency; using 100 by mistake would understate the invoice a hundredfold.

ใบแจ้งหนี้ JPY 1,500,000 (ไม่มีทศนิยม จำนวนในหน่วยย่อยจึงเท่ากับ 1,500,000) ที่อัตรา 0.235000 บาทต่อ JPY (rate_micro 235,000) คำนวณ 1,500,000 × 235,000 × 100 ÷ (1 × 1,000,000) = 35,250,000 สตางค์ = 352,500.00 บาท ตัวหาร 10^0 = 1 คือจุดที่ต่างจากสกุลเงินอื่น หากใช้ 100 โดยผิดพลาด มูลค่าใบแจ้งหนี้จะต่ำกว่าจริงหนึ่งร้อยเท่า

### 8.3 KWD Invoice with Three Decimals / ใบแจ้งหนี้สกุล KWD ซึ่งมีทศนิยม 3 ตำแหน่ง

An invoice of KWD 2,500.000 (2,500,000 fils, 3 decimals) at 114.750000 THB/KWD (rate_micro 114,750,000): 2,500,000 × 114,750,000 × 100 ÷ (1,000 × 1,000,000) = 28,687,500 satang = THB 286,875.00. With 3 decimals the divisor is 10^3 = 1,000, so the amount is always entered in fils, never as a two-decimal figure. Receipts and month-end revaluation of this invoice follow 8.1 and 8.6 with the same divisor.

ใบแจ้งหนี้ KWD 2,500.000 (2,500,000 ฟิลส์ ทศนิยม 3 ตำแหน่ง) ที่อัตรา 114.750000 บาทต่อ KWD (rate_micro 114,750,000) คำนวณ 2,500,000 × 114,750,000 × 100 ÷ (1,000 × 1,000,000) = 28,687,500 สตางค์ = 286,875.00 บาท เมื่อมีทศนิยม 3 ตำแหน่ง ตัวหารคือ 10^3 = 1,000 จึงต้องบันทึกจำนวนเงินเป็นหน่วยฟิลส์เสมอ ไม่บันทึกเป็นทศนิยม 2 ตำแหน่ง การรับชำระและการปรับมูลค่าสิ้นเดือนของใบแจ้งหนี้นี้ทำตามข้อ 8.1 และ 8.6 โดยใช้ตัวหารเดียวกัน

### 8.4 Bill Split between Payer and Patient / การแยกบิลระหว่าง payer และผู้ป่วย

Final bill THB 440,625.00 (44,062,500 satang). Non-covered items THB 15,625.00 (1,562,500) go to the patient, leaving an eligible amount of THB 425,000.00 (42,500,000). Deductible THB 20,000.00 (2,000,000). Co-pay 10% (1,000 bps) of (eligible − deductible) = 40,500,000 × 1,000 ÷ 10,000 = THB 40,500.00 (4,050,000). Payer portion = 42,500,000 − 2,000,000 − 4,050,000 = THB 364,500.00 (36,450,000). Patient portion = 15,625.00 + 20,000.00 + 40,500.00 = THB 76,125.00 (7,612,500). Check: 36,450,000 + 7,612,500 = 44,062,500.

บิลสุดท้าย 440,625.00 บาท (44,062,500 สตางค์) รายการไม่คุ้มครอง 15,625.00 บาท (1,562,500) เป็นส่วนของผู้ป่วย คงเหลือยอดที่คุ้มครอง 425,000.00 บาท (42,500,000) ค่าเสียหายส่วนแรก 20,000.00 บาท (2,000,000) ส่วนร่วมจ่าย 10% (1,000 bps) ของ (ยอดที่คุ้มครอง − ค่าเสียหายส่วนแรก) = 40,500,000 × 1,000 ÷ 10,000 = 40,500.00 บาท (4,050,000) ส่วนของ payer = 42,500,000 − 2,000,000 − 4,050,000 = 364,500.00 บาท (36,450,000) ส่วนของผู้ป่วย = 15,625.00 + 20,000.00 + 40,500.00 = 76,125.00 บาท (7,612,500) ตรวจสอบ: 36,450,000 + 7,612,500 = 44,062,500

### 8.5 Top-Up Trigger at 80% of the Cap / จุดแจ้งขอเพิ่มวงเงินที่ 80% ของวงเงิน

GOP cap THB 500,000.00 (50,000,000 satang). The top-up task is raised when the running bill is at or above THB 400,000.00 (40,000,000 satang), which is 80% (8,000 bps) of the cap. Integer test: 40,000,000 × 10,000 ≥ 8,000 × 50,000,000 is true, so the task is raised; at 39,999,999 satang the test is false and no task is raised.

วงเงิน GOP 500,000.00 บาท (50,000,000 สตางค์) ระบบสร้างงานขอเพิ่มวงเงินเมื่อยอดค่าใช้จ่ายสะสมตั้งแต่ 400,000.00 บาท (40,000,000 สตางค์) ขึ้นไป ซึ่งเท่ากับ 80% (8,000 bps) ของวงเงิน ทดสอบด้วยจำนวนเต็ม: 40,000,000 × 10,000 ≥ 8,000 × 50,000,000 เป็นจริง จึงสร้างงาน ส่วนที่ 39,999,999 สตางค์ผลทดสอบเป็นเท็จ ระบบยังไม่สร้างงาน

### 8.6 Month-End Revaluation and Reversal / การปรับมูลค่าสิ้นเดือนและการกลับรายการ

The USD invoice in 8.1 is still open at month-end and the closing rate is 35.100000 (rate_micro 35,100,000): 1,250,000 cents translate to THB 438,750.00 (43,875,000 satang). Unrealised FX loss = 44,062,500 − 43,875,000 = 187,500 satang = THB 1,875.00, posted `Dr. Unrealised FX loss — Cr. AR revaluation adjustment`. On day 1 of the next month the entry is reversed, so the receivable is again carried at THB 440,625.00; when the payer pays at 34.900000 the realised loss is THB 4,375.00 as in 8.1.

ใบแจ้งหนี้ USD ในข้อ 8.1 ยังค้างอยู่ ณ สิ้นเดือน และอัตราปิดเท่ากับ 35.100000 (rate_micro 35,100,000) จำนวน 1,250,000 เซนต์แปลงค่าได้ 438,750.00 บาท (43,875,000 สตางค์) ขาดทุนจากอัตราแลกเปลี่ยนที่ยังไม่เกิดขึ้นจริง = 44,062,500 − 43,875,000 = 187,500 สตางค์ = 1,875.00 บาท บันทึก `Dr. ขาดทุนจากอัตราแลกเปลี่ยนที่ยังไม่เกิดขึ้นจริง — Cr. รายการปรับมูลค่าลูกหนี้` วันที่ 1 ของเดือนถัดไประบบกลับรายการ ลูกหนี้จึงกลับมาแสดงที่ 440,625.00 บาท และเมื่อ payer ชำระที่อัตรา 34.900000 ขาดทุนที่เกิดขึ้นจริงเท่ากับ 4,375.00 บาทตามข้อ 8.1

### 8.7 Deposit and Refund of the Excess / เงินมัดจำและการคืนเงินส่วนเกิน

A self-pay patient receives an estimate of THB 280,000.00–350,000.00. The deposit is 100% of the lower bound, THB 280,000.00 (28,000,000 satang), posted `Dr. Bank — Cr. Customer deposits`. The final bill is THB 263,450.75 (26,345,075 satang). The deposit is applied to the bill and the excess of 28,000,000 − 26,345,075 = 1,654,925 satang = THB 16,549.25 is refunded to the original payment channel within 14 days. Check: 26,345,075 + 1,654,925 = 28,000,000.

ผู้ป่วยที่ชำระเงินเองได้รับใบประมาณการ 280,000.00–350,000.00 บาท เงินมัดจำเท่ากับ 100% ของประมาณการขั้นต่ำ คือ 280,000.00 บาท (28,000,000 สตางค์) บันทึก `Dr. เงินฝากธนาคาร — Cr. เงินมัดจำรับจากลูกค้า` บิลสุดท้ายเท่ากับ 263,450.75 บาท (26,345,075 สตางค์) จึงนำเงินมัดจำมาหักกับบิล และคืนส่วนเกิน 28,000,000 − 26,345,075 = 1,654,925 สตางค์ = 16,549.25 บาท ผ่านช่องทางเดิมที่รับชำระภายใน 14 วัน ตรวจสอบ: 26,345,075 + 1,654,925 = 28,000,000

### 8.8 Payer Receipt Net of a Bank Charge / การรับชำระจาก payer หลังหักค่าธรรมเนียมธนาคาร

The payer remits the payer portion from 8.4, THB 364,500.00 (36,450,000 satang). The remitting bank deducts THB 750.00 (75,000 satang) and the Hospital's bank credits THB 363,750.00 (36,375,000 satang). The receipt is applied in full with reason code bank charge: `Dr. Bank 363,750.00; Dr. Bank-charge expense 750.00; Cr. AR — international payer 364,500.00`. The receivable is closed and the GOP becomes `SETTLED`. Check: 36,375,000 + 75,000 = 36,450,000.

payer โอนชำระส่วนของ payer ตามข้อ 8.4 จำนวน 364,500.00 บาท (36,450,000 สตางค์) ธนาคารผู้โอนหักค่าธรรมเนียม 750.00 บาท (75,000 สตางค์) เงินเข้าบัญชีโรงพยาบาล 363,750.00 บาท (36,375,000 สตางค์) ให้จับคู่รับชำระเต็มจำนวนด้วยรหัสเหตุผลค่าธรรมเนียมธนาคาร บันทึก `Dr. เงินฝากธนาคาร 363,750.00; Dr. ค่าธรรมเนียมธนาคาร 750.00; Cr. ลูกหนี้ payer ต่างชาติ 364,500.00` ปิดรายการลูกหนี้ และสถานะ GOP เปลี่ยนเป็น `SETTLED` ตรวจสอบ: 36,375,000 + 75,000 = 36,450,000

## 9. References / เอกสารอ้างอิง

- Global Healthcare Accreditation (GHA) programme for medical travel services — transparent pricing, written estimates and financial communication across the medical-travel care continuum (cited at chapter level; no standard text is reproduced).
- JCI Accreditation Standards for Hospitals, 8th Edition — patient billing information; the detailed crosswalk is maintained by the Quality Department.
- TAS 21 The Effects of Changes in Foreign Exchange Rates, applied with the Bank of Thailand published reference exchange rates; TFRS 9 — expected credit loss for receivables.
- Accounting Act B.E. 2543 — books kept in THB and retention of accounting documents.
- PDPA B.E. 2562 Sec. 26 and Sec. 28–29 (see BO-PDPA-001).
- Related SOPs: BO-GOV-001, BO-PDPA-001, BO-TAX-001, BO-TAX-002, BO-LSW-001.

- โปรแกรม Global Healthcare Accreditation (GHA) สำหรับบริการ medical travel — การกำหนดราคาที่โปร่งใส ใบประมาณการเป็นลายลักษณ์อักษร และการสื่อสารด้านการเงินตลอดเส้นทางการรับบริการของผู้ป่วยต่างชาติ (อ้างอิงระดับหมวด ไม่คัดลอกข้อความมาตรฐาน)
- มาตรฐาน JCI สำหรับโรงพยาบาล ฉบับที่ 8 — ข้อมูลค่าใช้จ่ายและการเรียกเก็บเงินสำหรับผู้ป่วย โดยฝ่ายคุณภาพเป็นผู้ดูแลตารางเทียบข้อกำหนดโดยละเอียด
- มาตรฐานการบัญชี ฉบับที่ 21 (TAS 21) เรื่อง ผลกระทบจากการเปลี่ยนแปลงของอัตราแลกเปลี่ยนเงินตราต่างประเทศ โดยใช้อัตราแลกเปลี่ยนอ้างอิงที่ธนาคารแห่งประเทศไทยประกาศ และ TFRS 9 — ผลขาดทุนด้านเครดิตที่คาดว่าจะเกิดขึ้นของลูกหนี้
- พระราชบัญญัติการบัญชี พ.ศ. 2543 — การจัดทำบัญชีเป็นเงินบาทและการเก็บรักษาเอกสารบัญชี
- พระราชบัญญัติคุ้มครองข้อมูลส่วนบุคคล พ.ศ. 2562 มาตรา 26 และมาตรา 28–29 (ดู BO-PDPA-001)
- ระเบียบปฏิบัติที่เกี่ยวข้อง: BO-GOV-001, BO-PDPA-001, BO-TAX-001, BO-TAX-002, BO-LSW-001

## 10. Revision History / ประวัติการแก้ไข

| Version / ฉบับที่ | Date / วันที่ | Description / รายละเอียด | Approved by / ผู้อนุมัติ |
|---|---|---|---|
| 1.0 | 2026-12-02 | Initial draft template | Document Control |
