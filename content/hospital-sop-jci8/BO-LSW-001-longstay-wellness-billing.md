---
id: BO-LSW-001
title: Longstay Wellness Residence — Package Billing, Deposits and Revenue Recognition
title_th: ที่พักอาศัยระยะยาวเชิงสุขภาพ (Longstay Wellness Residence) — การเรียกเก็บค่าแพ็กเกจ เงินประกัน และการรับรู้รายได้
standards: TFRS 15; Revenue Code Sec. 77/1, 78/1, 81(1)(ญ), 86/4, 86/10; Immigration Act B.E. 2522 Sec. 38; PDPA B.E. 2562
version: 1.0
effective: 2027-01-01
owner: Longstay Business Unit Finance / งานการเงินหน่วยธุรกิจ Longstay
status: DRAFT-TEMPLATE
keywords: longstay, long stay, ลองสเตย์, wellness residence, เวลเนส, ที่พักระยะยาว, พำนักระยะยาว, ผู้พักอาศัย, resident, package billing, ค่าแพ็กเกจรายเดือน, security deposit, เงินประกัน, deferred revenue, รายได้รับล่วงหน้า, contract liability, TFRS 15, revenue recognition, การรับรู้รายได้, proration, คิดตามสัดส่วนวัน, VAT 7%, ภาษีมูลค่าเพิ่ม, tax invoice, ใบกำกับภาษี, credit note, ใบลดหนี้, TM.30, ตม.30, refund, คืนเงิน, add-on services, termination
---

# BO-LSW-001 — Longstay Wellness Residence — Package Billing, Deposits and Revenue Recognition / ที่พักอาศัยระยะยาวเชิงสุขภาพ — การเรียกเก็บค่าแพ็กเกจ เงินประกัน และการรับรู้รายได้

## 1. Purpose / วัตถุประสงค์

This procedure governs billing and accounting for residents of the Hospital's Longstay Wellness Residence: contract set-up, the refundable security deposit, monthly package invoices billed in advance, VAT, daily revenue recognition under TFRS 15, add-on services, credits, termination and refunds. It ensures that non-medical residence services are invoiced with 7% VAT at the correct tax point, that advance billings stay in contract liability until the service is delivered, that deposits remain a liability until refunded or applied, and that medical services delivered by the Hospital stay outside the package invoice. All amounts are integer satang with half-up rounding.

ระเบียบปฏิบัตินี้กำกับการเรียกเก็บเงินและการบันทึกบัญชีสำหรับผู้พักอาศัยใน Longstay Wellness Residence ของโรงพยาบาล ครอบคลุมการตั้งสัญญา เงินประกันที่ต้องคืน การออกใบแจ้งหนี้ค่าแพ็กเกจรายเดือนล่วงหน้า ภาษีมูลค่าเพิ่ม การรับรู้รายได้รายวันตาม TFRS 15 บริการเสริม การลดหนี้ การบอกเลิกสัญญา และการคืนเงิน เพื่อให้มั่นใจว่าบริการที่พักซึ่งไม่ใช่บริการทางการแพทย์ถูกเรียกเก็บภาษีมูลค่าเพิ่ม 7% ตรงตามจุดความรับผิด ค่าบริการที่เรียกเก็บล่วงหน้าคงอยู่ในหนี้สินที่เกิดจากสัญญาจนกว่าจะให้บริการ เงินประกันคงเป็นหนี้สินจนกว่าจะคืนหรือนำไปหักชำระ และบริการทางการแพทย์ที่โรงพยาบาลให้บริการอยู่นอกใบแจ้งหนี้แพ็กเกจ ทุกจำนวนเงินเป็นจำนวนเต็มหน่วยสตางค์และปัดเศษแบบปัดครึ่งขึ้น (half-up)

## 2. Scope / ขอบเขต

This SOP applies to every residence and wellness agreement of the Longstay business unit, from contract set-up to the final refund after move-out. It covers the monthly package fee, the security deposit, add-on services, bundles that contain a medical check-up voucher, credit notes, refunds and receipts in THB or foreign currency. It binds the roles in section 4.

Out of scope: clinical decisions, health assessments, care plans and patient records stay in the HIS. Medical services to a resident are delivered and billed by the Hospital through the HIS as VAT-exempt medical services and are not part of the package invoice; the ERP links them only by opaque encounter_ref and stores no health data — see BO-GOV-001. Immigration advice is also out of scope: the resident's own 90-day report (TM.47) is the resident's obligation. Mixed-VAT rules are in BO-TAX-001 and foreign-currency conversion in BO-GHA-001.

ระเบียบนี้ใช้กับสัญญาพักอาศัยและบริการเวลเนสทุกฉบับของหน่วยธุรกิจ Longstay ตั้งแต่การตั้งสัญญาจนถึงการคืนเงินครั้งสุดท้ายหลังย้ายออก ครอบคลุมค่าแพ็กเกจรายเดือน เงินประกัน บริการเสริม แพ็กเกจรวมที่มีบัตรกำนัลตรวจสุขภาพ ใบลดหนี้ การคืนเงิน และการรับชำระทั้งเงินบาทและเงินตราต่างประเทศ ผู้ปฏิบัติคือบทบาทตามข้อ 4

นอกขอบเขต: การตัดสินใจทางคลินิก การประเมินสุขภาพ แผนการดูแล และเวชระเบียน อยู่ใน HIS เท่านั้น บริการทางการแพทย์ที่ให้แก่ผู้พักอาศัยเป็นบริการของโรงพยาบาลซึ่งเรียกเก็บผ่าน HIS ในฐานะบริการทางการแพทย์ที่ได้รับยกเว้นภาษีมูลค่าเพิ่ม และไม่รวมอยู่ในใบแจ้งหนี้แพ็กเกจ ERP เชื่อมโยงด้วย encounter_ref แบบไม่ระบุตัวตนเท่านั้นและไม่เก็บข้อมูลสุขภาพ ดู BO-GOV-001 การให้คำแนะนำด้านการตรวจคนเข้าเมืองอยู่นอกขอบเขตเช่นกัน โดยการรายงานตัว 90 วัน (ตม.47) เป็นหน้าที่ของผู้พักอาศัยเอง ส่วนหลักเกณฑ์ภาษีมูลค่าเพิ่มแบบผสมอยู่ใน BO-TAX-001 และการแปลงค่าเงินตราต่างประเทศอยู่ใน BO-GHA-001

## 3. Definitions / คำจำกัดความ

The terms below have the same meaning in the agreement templates, the ERP and this SOP.

คำศัพท์ต่อไปนี้มีความหมายเดียวกันทั้งในแบบสัญญา ระบบ ERP และระเบียบปฏิบัตินี้

| Term / คำศัพท์ | Definition (EN) | คำจำกัดความ (TH) |
|---|---|---|
| Monthly package / แพ็กเกจรายเดือน | Accommodation, meals, housekeeping, wellness activities (fitness, non-medical wellness programmes) and a non-medical care assistant for one fee | ที่พัก อาหาร บริการแม่บ้าน กิจกรรมเวลเนส (ฟิตเนสและโปรแกรมเวลเนสที่ไม่ใช่การแพทย์) และผู้ช่วยดูแลที่ไม่ใช่บริการทางการแพทย์ ในค่าบริการเดียว |
| Security deposit / เงินประกัน | Refundable amount equal to 2 months of package fee, held as a liability | เงินที่ต้องคืน เท่ากับค่าแพ็กเกจ 2 เดือน บันทึกเป็นหนี้สิน |
| Contract liability / หนี้สินที่เกิดจากสัญญา | Deferred revenue: fees billed or received in advance for service not yet delivered (TFRS 15) | รายได้รับล่วงหน้า คือค่าบริการที่เรียกเก็บหรือรับล่วงหน้าสำหรับบริการที่ยังไม่ได้ให้ (TFRS 15) |
| Stand-alone selling price (SSP) / ราคาขายแบบเอกเทศ | The price at which a component is sold separately; the basis for splitting a bundle price | ราคาที่ขายองค์ประกอบนั้นแยกต่างหาก ใช้เป็นฐานปันส่วนราคาแพ็กเกจรวม |
| Tax point / จุดความรับผิด | The moment output VAT on a service becomes due under Revenue Code Sec. 78/1 | เวลาที่ภาษีขายของการให้บริการถึงกำหนดตามประมวลรัษฎากร มาตรา 78/1 |
| TM.30 / ตม.30 | Notification by the accommodation provider of a foreign national's arrival (Immigration Act B.E. 2522 Sec. 38) | การแจ้งรับคนต่างด้าวเข้าพักอาศัยโดยผู้ให้ที่พัก (พ.ร.บ.คนเข้าเมือง พ.ศ. 2522 มาตรา 38) |

## 4. Roles and Responsibilities / บทบาทและหน้าที่

Each role acts only within its ERP permission set; one person may not both prepare and approve the same document.

แต่ละบทบาทปฏิบัติงานภายใต้สิทธิ์ใน ERP ที่กำหนดไว้เท่านั้น และบุคคลเดียวกันจะจัดทำและอนุมัติเอกสารฉบับเดียวกันไม่ได้

| Role / บทบาท | Responsibility (EN) | หน้าที่ (TH) |
|---|---|---|
| Contract Desk / งานสัญญา | Prepares the agreement and creates the resident account: package code, fee, term, visa type and expiry | จัดทำสัญญาและสร้างบัญชีผู้พักอาศัย ได้แก่ รหัสแพ็กเกจ ค่าบริการ ระยะสัญญา ประเภทและวันหมดอายุวีซ่า |
| Residence Front Office / แผนกต้อนรับ Residence | Records arrival and departure, files TM.30 within 24 hours, posts add-on charges and absence dates | บันทึกวันเข้าและวันออก แจ้ง ตม.30 ภายใน 24 ชั่วโมง บันทึกบริการเสริมและช่วงวันที่ไม่อยู่ |
| Longstay BU Finance / งานการเงิน Longstay | Issues invoices, tax invoices and credit notes, collects, manages deposits and reconciles deferred revenue | ออกใบแจ้งหนี้ ใบกำกับภาษี และใบลดหนี้ รับชำระ ดูแลเงินประกัน และกระทบยอดรายได้รับล่วงหน้า |
| General Ledger Accounting / งานบัญชีแยกประเภท | Reviews the daily recognition run, month-end reconciliations and the intercompany charge | ตรวจสอบการรับรู้รายได้รายวัน การกระทบยอดสิ้นเดือน และรายการระหว่างหน่วยงาน |
| Tax Manager / ผู้จัดการภาษี | Decides tax codes, tax-point questions and bundle allocations (BO-TAX-001) | ตัดสินรหัสภาษี ประเด็นจุดความรับผิด และการปันส่วนแพ็กเกจรวม (BO-TAX-001) |
| Residence Manager / ผู้จัดการ Residence | Approves damage assessments and leads the service review at 30 days overdue | อนุมัติการประเมินความเสียหาย และนำการทบทวนการให้บริการเมื่อค้างชำระ 30 วัน |
| CFO | Approves the SSP table, deposit application and exceptions | อนุมัติตาราง SSP การนำเงินประกันมาหักชำระ และข้อยกเว้น |

## 5. Procedure / ขั้นตอนปฏิบัติ

### 5.1 Contract Set-Up and Resident Account / การตั้งสัญญาและบัญชีผู้พักอาศัย

1. From the signed agreement the Contract Desk creates the resident account: package code, monthly fee ex-VAT in satang, start date, minimum term and billing currency (THB).
2. Visa type (for example Non-Immigrant O-A, O-X or LTR) and visa expiry are recorded only to align the contract term and renewal reminders. The ERP gives no immigration advice.
3. The emergency contact is personal data under PDPA and is visible to a restricted role only. Health data is not stored in the ERP; anything about a resident's health stays in the HIS.
4. On arrival of a foreign resident the Residence Front Office files the TM.30 notification within 24 hours (Immigration Act B.E. 2522 Sec. 38). The ERP stores only the notification date and reference.
5. Longstay BU Finance activates the account (maker-checker) after the agreement, the deposit and the first payment are verified.

1. งานสัญญาสร้างบัญชีผู้พักอาศัยจากสัญญาที่ลงนามแล้ว ได้แก่ รหัสแพ็กเกจ ค่าบริการรายเดือนก่อนภาษีมูลค่าเพิ่ม (หน่วยสตางค์) วันเริ่มสัญญา ระยะสัญญาขั้นต่ำ และสกุลเงินที่เรียกเก็บ (บาท)
2. ประเภทวีซ่า (เช่น Non-Immigrant O-A, O-X หรือ LTR) และวันหมดอายุวีซ่า บันทึกไว้เพื่อจัดระยะสัญญาและการแจ้งเตือนต่ออายุให้สอดคล้องกันเท่านั้น ERP ไม่ให้คำแนะนำด้านการตรวจคนเข้าเมือง
3. ผู้ติดต่อกรณีฉุกเฉินเป็นข้อมูลส่วนบุคคลตาม PDPA เปิดให้เห็นเฉพาะบทบาทที่จำกัด ERP ไม่เก็บข้อมูลสุขภาพ ข้อมูลใดที่เกี่ยวกับสุขภาพของผู้พักอาศัยอยู่ใน HIS เท่านั้น
4. เมื่อผู้พักอาศัยชาวต่างชาติเข้าพัก แผนกต้อนรับ Residence แจ้ง ตม.30 ภายใน 24 ชั่วโมง (พ.ร.บ.คนเข้าเมือง พ.ศ. 2522 มาตรา 38) ERP เก็บเฉพาะวันที่แจ้งและเลขอ้างอิง
5. งานการเงิน Longstay เปิดใช้งานบัญชี (maker-checker) หลังตรวจสอบสัญญา เงินประกัน และการชำระงวดแรกแล้ว

### 5.2 Security Deposit / เงินประกัน

The security deposit equals 2 months of the package fee and is collected before move-in. It is refundable and is recorded as a liability, `Resident security deposits`; it is not revenue and, while it is refundable, it is not a VAT base. The resident receives a deposit receipt, not a tax invoice.

If the deposit is applied against fees it becomes payment for services: VAT applies at that point, a tax invoice is issued on the application date, and the application needs CFO approval (5.9). The deposit is never netted against receivables in reports. Each month Longstay BU Finance reconciles the deposit sub-ledger by resident to the general ledger; the difference must be 0 satang.

เงินประกันเท่ากับค่าแพ็กเกจ 2 เดือน เรียกเก็บก่อนเข้าพัก เป็นเงินที่ต้องคืน จึงบันทึกเป็นหนี้สินในบัญชี `เงินประกันรับจากผู้พักอาศัย` ไม่ใช่รายได้ และตราบที่ยังต้องคืนก็ไม่เป็นฐานภาษีมูลค่าเพิ่ม ผู้พักอาศัยได้รับใบรับเงินประกัน ไม่ใช่ใบกำกับภาษี

หากนำเงินประกันมาหักชำระค่าบริการ เงินนั้นถือเป็นการชำระค่าบริการ ภาษีมูลค่าเพิ่มจึงเกิดขึ้น ณ จุดนั้น ต้องออกใบกำกับภาษีในวันที่นำมาหัก และต้องได้รับอนุมัติจาก CFO (ข้อ 5.9) ห้ามแสดงเงินประกันหักกลบกับลูกหนี้ในรายงาน ทุกเดือนงานการเงิน Longstay กระทบยอดบัญชีย่อยเงินประกันรายผู้พักอาศัยกับบัญชีแยกประเภท ผลต่างต้องเท่ากับ 0 สตางค์

### 5.3 Billing Cycle and Advance Invoicing / รอบการเรียกเก็บและการออกใบแจ้งหนี้ล่วงหน้า

1. The monthly fee is billed in advance: the invoice for the next month is issued on the 25th and is due on the 1st (Hospital policy). The document issued on the 25th is a billing invoice, not a tax invoice; it shows the fee ex-VAT, VAT 7% and the total.
2. The ERP billing run creates invoices for all active contracts. Before posting, Longstay BU Finance reviews the exception list: move-ins, terminations, fee changes and credit notes to apply.
3. Posting: `Dr. AR — residents; Cr. Contract liability; Cr. Output VAT not yet due`. No revenue is recognised at invoicing.
4. A first partial month is prorated by actual calendar days (5.5) and billed at move-in.

1. ค่าบริการรายเดือนเรียกเก็บล่วงหน้า โดยออกใบแจ้งหนี้ของเดือนถัดไปในวันที่ 25 และครบกำหนดชำระวันที่ 1 (นโยบายโรงพยาบาล) เอกสารที่ออกวันที่ 25 เป็นใบแจ้งหนี้ ไม่ใช่ใบกำกับภาษี แสดงค่าบริการก่อนภาษี ภาษีมูลค่าเพิ่ม 7% และยอดรวม
2. ระบบ ERP ประมวลผลรอบเรียกเก็บเพื่อสร้างใบแจ้งหนี้ของสัญญาที่ยังมีผลทุกฉบับ ก่อนบันทึกบัญชี งานการเงิน Longstay ตรวจรายการข้อยกเว้น ได้แก่ ผู้เข้าพักใหม่ การบอกเลิกสัญญา การเปลี่ยนค่าบริการ และใบลดหนี้ที่ต้องนำมาหัก
3. การบันทึกบัญชี: `Dr. ลูกหนี้ผู้พักอาศัย; Cr. หนี้สินที่เกิดจากสัญญา; Cr. ภาษีขายที่ยังไม่ถึงกำหนดชำระ` โดยยังไม่รับรู้รายได้ ณ วันออกใบแจ้งหนี้
4. เดือนแรกที่เข้าพักไม่เต็มเดือนให้คิดตามสัดส่วนจำนวนวันตามปฏิทินจริง (ข้อ 5.5) และเรียกเก็บเมื่อเข้าพัก

### 5.4 VAT and Tax Invoices / ภาษีมูลค่าเพิ่มและใบกำกับภาษี

- All package components are non-medical services and carry VAT at 7% (tax code `VAT7`).
- Under Revenue Code Sec. 78/1 the tax point for a service arises when payment is received, or earlier if a tax invoice is issued or the service is used. The Hospital therefore issues the tax invoice when payment is received; an advance payment triggers output VAT at receipt even though the revenue is still deferred.
- The tax invoice carries the particulars required by Sec. 86/4 and is reported in the PP.30 return of the month of receipt (BO-TAX-001).
- Medical services delivered by the Hospital are VAT-exempt under Sec. 81(1)(ญ); they are billed through the HIS with a receipt and never appear on a package tax invoice.
- An issued tax invoice is never edited or deleted. A reduction is made only by credit note under Sec. 86/10.

- องค์ประกอบของแพ็กเกจทั้งหมดเป็นบริการที่ไม่ใช่บริการทางการแพทย์ จึงเสียภาษีมูลค่าเพิ่ม 7% (รหัสภาษี `VAT7`)
- ตามประมวลรัษฎากร มาตรา 78/1 จุดความรับผิดของการให้บริการเกิดขึ้นเมื่อได้รับชำระค่าบริการ หรือเมื่อออกใบกำกับภาษีหรือมีการใช้บริการหากเกิดขึ้นก่อน โรงพยาบาลจึงออกใบกำกับภาษีเมื่อได้รับชำระเงิน เงินรับล่วงหน้าทำให้เกิดภาษีขายทันทีที่รับเงิน แม้รายได้ยังเป็นรายได้รับล่วงหน้า
- ใบกำกับภาษีต้องมีรายการครบตามมาตรา 86/4 และนำไปรายงานในแบบ ภ.พ.30 ของเดือนที่รับเงิน (BO-TAX-001)
- บริการทางการแพทย์ที่โรงพยาบาลให้บริการได้รับยกเว้นภาษีมูลค่าเพิ่มตามมาตรา 81(1)(ญ) เรียกเก็บผ่าน HIS โดยออกใบเสร็จรับเงิน และไม่ปรากฏในใบกำกับภาษีค่าแพ็กเกจ
- ใบกำกับภาษีที่ออกแล้วห้ามแก้ไขหรือลบ การลดยอดทำได้โดยออกใบลดหนี้ตามมาตรา 86/10 เท่านั้น

### 5.5 Revenue Recognition and Proration / การรับรู้รายได้และการคิดตามสัดส่วนวัน

1. Advance billing sits in contract liability and is recognised daily, straight-line, over the service month (TFRS 15): `daily = fee_satang div days_in_month` (integer division). The remainder satang is recognised on the last day so that the month totals the fee exactly.
2. The daily run posts `Dr. Contract liability; Cr. Package revenue` per resident to the Longstay cost center.
3. A partial month is prorated by actual calendar days: `prorated = round_half_up(fee_satang × billable_days ÷ days_in_month)`. Billable days run from the move-in date to the last service day, both inclusive.
4. At month-end the contract liability must equal fees billed for future service days only. A reconciliation difference other than 0 satang is investigated before the period is closed.

1. ค่าบริการที่เรียกเก็บล่วงหน้าบันทึกไว้ในหนี้สินที่เกิดจากสัญญา และรับรู้เป็นรายได้รายวันแบบเส้นตรงตลอดเดือนที่ให้บริการ (TFRS 15) `daily = fee_satang div days_in_month` (หารแบบจำนวนเต็ม) เศษสตางค์ที่เหลือรับรู้ในวันสุดท้าย เพื่อให้ยอดรวมทั้งเดือนเท่ากับค่าบริการพอดี
2. งานประมวลผลรายวันบันทึก `Dr. หนี้สินที่เกิดจากสัญญา; Cr. รายได้ค่าแพ็กเกจ` รายผู้พักอาศัย เข้าศูนย์ต้นทุน Longstay
3. เดือนที่ให้บริการไม่เต็มเดือนคิดตามจำนวนวันตามปฏิทินจริง `prorated = round_half_up(fee_satang × billable_days ÷ days_in_month)` โดยนับวันที่คิดค่าบริการตั้งแต่วันเข้าพักถึงวันสุดท้ายที่ให้บริการ รวมทั้งสองวัน
4. ณ สิ้นเดือน ยอดหนี้สินที่เกิดจากสัญญาต้องเท่ากับค่าบริการที่เรียกเก็บแล้วสำหรับวันให้บริการในอนาคตเท่านั้น หากผลต่างการกระทบยอดไม่เท่ากับ 0 สตางค์ ต้องตรวจสอบให้เสร็จก่อนปิดงวด

### 5.6 Add-On Services / บริการเสริม

1. Laundry extras, excursions, guest meals and wellness add-ons are posted daily to the resident's folio with item code, quantity and price ex-VAT, supported by a slip signed or confirmed by the resident.
2. Add-ons are billed at month-end on one invoice with 7% VAT computed on the invoice net total: `vat = round_half_up(net_satang × 7 ÷ 100)`. Revenue is recognised on the day the service is delivered; nothing is deferred.
3. A disputed charge is resolved by the Residence Manager before the next billing run; a correction after the tax invoice is issued is made by credit note.
4. Services delivered by Hospital clinical departments are never posted as add-ons; they are billed through the HIS.

1. ค่าซักรีดส่วนเกิน ทัศนศึกษา อาหารสำหรับแขก และบริการเวลเนสเสริม บันทึกเข้าบัญชีค่าใช้จ่ายของผู้พักอาศัย (folio) ทุกวัน พร้อมรหัสรายการ จำนวน และราคาก่อนภาษี โดยมีใบบันทึกรายการที่ผู้พักอาศัยลงนามหรือยืนยัน
2. บริการเสริมเรียกเก็บสิ้นเดือนในใบแจ้งหนี้ฉบับเดียว พร้อมภาษีมูลค่าเพิ่ม 7% ซึ่งคำนวณจากยอดสุทธิของใบแจ้งหนี้ `vat = round_half_up(net_satang × 7 ÷ 100)` รายได้รับรู้ในวันที่ให้บริการ ไม่มีการรอตัดบัญชี
3. รายการที่ผู้พักอาศัยโต้แย้ง ผู้จัดการ Residence ต้องพิจารณาให้เสร็จก่อนรอบเรียกเก็บถัดไป หากออกใบกำกับภาษีแล้วให้แก้ไขด้วยใบลดหนี้
4. บริการที่แผนกทางคลินิกของโรงพยาบาลเป็นผู้ให้ ห้ามบันทึกเป็นบริการเสริม ต้องเรียกเก็บผ่าน HIS

### 5.7 Bundles with a Medical Check-Up Voucher / แพ็กเกจรวมที่มีบัตรกำนัลตรวจสุขภาพ

1. Where a bundle includes a medical check-up voucher, the transaction price is split by stand-alone selling price (TFRS 15): `non_medical = round_half_up(price × ssp_non_medical ÷ (ssp_non_medical + ssp_medical))` and `medical = price − non_medical`, so the two parts always add up exactly.
2. Each line carries its own tax code: the non-medical part is `VAT7`; the medical part is provided by the Hospital and is VAT-exempt (`EXEMPT_MED`).
3. The medical part stays in contract liability until the Hospital delivers the check-up — confirmed by an encounter_ref from the HIS, without any result or clinical detail — or until the voucher expires under the agreement.
4. The CFO approves the SSP table each year and the Tax Manager confirms the tax codes of every bundle before it is sold (BO-TAX-001). What the check-up contains is decided by the Hospital's clinical team; the ERP holds only the voucher code and value.

1. แพ็กเกจรวมที่มีบัตรกำนัลตรวจสุขภาพ ให้ปันส่วนราคาของรายการตามราคาขายแบบเอกเทศ (SSP) ตาม TFRS 15 `non_medical = round_half_up(price × ssp_non_medical ÷ (ssp_non_medical + ssp_medical))` และ `medical = price − non_medical` เพื่อให้สองส่วนรวมกันเท่ากับราคาพอดีเสมอ
2. แต่ละบรรทัดมีรหัสภาษีของตนเอง ส่วนที่ไม่ใช่การแพทย์ใช้ `VAT7` ส่วนบริการทางการแพทย์ให้บริการโดยโรงพยาบาลและได้รับยกเว้นภาษีมูลค่าเพิ่ม (`EXEMPT_MED`)
3. ส่วนบริการทางการแพทย์คงอยู่ในหนี้สินที่เกิดจากสัญญาจนกว่าโรงพยาบาลจะให้บริการตรวจสุขภาพ ซึ่งยืนยันด้วย encounter_ref จาก HIS โดยไม่มีผลตรวจหรือรายละเอียดทางคลินิก หรือจนกว่าบัตรกำนัลหมดอายุตามสัญญา
4. CFO อนุมัติตาราง SSP ทุกปี และผู้จัดการภาษียืนยันรหัสภาษีของแพ็กเกจรวมทุกแบบก่อนเปิดขาย (BO-TAX-001) รายการตรวจในบัตรกำนัลกำหนดโดยทีมแพทย์ของโรงพยาบาล ERP เก็บเฉพาะรหัสและมูลค่าบัตรกำนัล

### 5.8 Hospitalisation Absence Credit / การลดหนี้ค่าอาหารระหว่างเข้าพักรักษาในโรงพยาบาล

1. When a resident is admitted as an inpatient for more than 3 consecutive nights (Hospital policy), the meal component of the package is credited. Accommodation is not credited, because the unit stays reserved for the resident.
2. The Residence Front Office records the absence dates and the opaque encounter_ref. No reason for admission, diagnosis or ward is entered in the ERP.
3. Credit = daily meal rate in the package price schedule × nights of the stay, plus the related VAT. Hospital policy credits every night of a qualifying stay; a stay of 3 nights or fewer earns no credit.
4. Longstay BU Finance issues a credit note under Sec. 86/10 that refers to the original tax invoice and applies it to the next invoice or refunds it. The Hospital's medical charges for the stay are billed through the HIS and are never offset against the package.

1. เมื่อผู้พักอาศัยเข้าพักรักษาเป็นผู้ป่วยในเกิน 3 คืนติดต่อกัน (นโยบายโรงพยาบาล) ให้ลดหนี้ส่วนค่าอาหารของแพ็กเกจ ส่วนค่าที่พักไม่ลด เพราะห้องยังสำรองไว้ให้ผู้พักอาศัย
2. แผนกต้อนรับ Residence บันทึกช่วงวันที่ไม่อยู่และ encounter_ref แบบไม่ระบุตัวตน ห้ามบันทึกสาเหตุการเข้ารักษา การวินิจฉัย หรือหอผู้ป่วยใน ERP
3. จำนวนที่ลด = อัตราค่าอาหารต่อวันตามตารางราคาแพ็กเกจ × จำนวนคืนที่เข้าพักรักษา บวกภาษีมูลค่าเพิ่มที่เกี่ยวข้อง นโยบายโรงพยาบาลให้ลดทุกคืนของการเข้าพักรักษาที่เข้าเกณฑ์ หากไม่เกิน 3 คืนไม่มีการลดหนี้
4. งานการเงิน Longstay ออกใบลดหนี้ตามมาตรา 86/10 โดยอ้างอิงใบกำกับภาษีเดิม แล้วนำไปหักกับใบแจ้งหนี้ถัดไปหรือคืนเงิน ส่วนค่ารักษาพยาบาลของโรงพยาบาลเรียกเก็บผ่าน HIS และไม่นำมาหักกลบกับค่าแพ็กเกจ

### 5.9 Late Payment and Collection / การชำระล่าช้าและการติดตามหนี้

1. The fee is due on the 1st. At 7 days overdue Longstay BU Finance sends a written reminder with the statement of account.
2. At 30 days overdue the Residence Manager and Longstay BU Finance hold a service review with the resident or the representative named in the agreement and agree a payment plan in writing.
3. The security deposit is applied to overdue fees only with CFO approval. On application VAT becomes due and a tax invoice is issued (5.2).
4. Any restriction of services follows the agreement and is decided by the Residence Manager; the ERP never suspends a service automatically. Collection actions and promises to pay are logged on the resident account.

1. ค่าบริการครบกำหนดวันที่ 1 เมื่อค้างชำระ 7 วัน งานการเงิน Longstay ส่งหนังสือเตือนพร้อมใบแจ้งยอด
2. เมื่อค้างชำระ 30 วัน ผู้จัดการ Residence และงานการเงิน Longstay ประชุมทบทวนการให้บริการกับผู้พักอาศัยหรือผู้แทนที่ระบุในสัญญา และตกลงแผนการชำระเป็นลายลักษณ์อักษร
3. การนำเงินประกันมาหักชำระค่าบริการค้างทำได้เมื่อ CFO อนุมัติเท่านั้น เมื่อนำมาหักแล้วภาษีมูลค่าเพิ่มถึงกำหนดและต้องออกใบกำกับภาษี (ข้อ 5.2)
4. การจำกัดบริการใด ๆ ให้เป็นไปตามสัญญาและเป็นการตัดสินใจของผู้จัดการ Residence ระบบ ERP ไม่ระงับบริการโดยอัตโนมัติ การติดตามและคำมั่นว่าจะชำระให้บันทึกในบัญชีผู้พักอาศัย

### 5.10 Termination, Refund and Deposit Return / การบอกเลิกสัญญา การคืนเงิน และการคืนเงินประกัน

1. Termination requires 30 days' notice (Hospital policy). Once the contract end date is recorded, the billing run creates no invoice beyond it.
2. Prepaid days that are not used are refunded pro-rata: `used = round_half_up(fee × days_used ÷ days_in_month)`, refund ex-VAT = fee − used, and a credit note (Sec. 86/10) reverses VAT equal to the original VAT minus the VAT on the used portion.
3. After move-out the unit is inspected with the resident. Damages are deducted only when supported by a signed inspection report and cost evidence; the tax treatment of any amount retained is confirmed by the Tax Manager.
4. The deposit, less documented damages, is refunded within 30 days after move-out to a bank account in the resident's own name, with a final statement showing fees, add-ons, credit notes, the refund and the deposit.

1. การบอกเลิกสัญญาต้องแจ้งล่วงหน้า 30 วัน (นโยบายโรงพยาบาล) เมื่อบันทึกวันสิ้นสุดสัญญาแล้ว รอบเรียกเก็บจะไม่สร้างใบแจ้งหนี้หลังวันดังกล่าว
2. วันที่ชำระล่วงหน้าแล้วแต่ไม่ได้ใช้บริการให้คืนเงินตามสัดส่วน `used = round_half_up(fee × days_used ÷ days_in_month)` เงินคืนก่อนภาษี = fee − used และออกใบลดหนี้ (มาตรา 86/10) เพื่อกลับภาษีมูลค่าเพิ่มเท่ากับภาษีเดิมหักด้วยภาษีของส่วนที่ใช้บริการแล้ว
3. หลังย้ายออกให้ตรวจสภาพห้องร่วมกับผู้พักอาศัย การหักค่าเสียหายทำได้เมื่อมีรายงานการตรวจที่ลงนามและหลักฐานค่าใช้จ่ายเท่านั้น ส่วนภาระภาษีของจำนวนที่หักไว้ให้ผู้จัดการภาษียืนยัน
4. เงินประกันหลังหักค่าเสียหายที่มีหลักฐาน คืนภายใน 30 วันหลังย้ายออก เข้าบัญชีธนาคารในชื่อของผู้พักอาศัยเอง พร้อมใบสรุปบัญชีสุดท้ายที่แสดงค่าบริการ บริการเสริม ใบลดหนี้ เงินคืน และเงินประกัน

## 6. ERP Controls and Records / การควบคุมในระบบ ERP และบันทึก

### 6.1 Payment Channels and Zero-PAN / ช่องทางรับชำระและ Zero-PAN

- Residents pay by bank transfer, international transfer, or card on the bank's EDC terminal or payment link only. The ERP records the approval code, terminal ID, settlement batch reference and amount — never a card number, security code or expiry date (Zero-PAN, BO-GOV-001). Recurring-payment instructions are held by the bank or payment provider, not by the Hospital.
- Foreign-currency receipts by international transfer are converted to THB satang under BO-GHA-001 at the Bank of Thailand reference rate of the receipt date. Charges deducted by remitting banks are posted to bank-charge expense and are not carried as open AR.
- Receipts are matched to invoices on the day they are identified and the tax invoice is issued on that date. Unidentified receipts are held as unapplied cash until matched.

- ผู้พักอาศัยชำระได้ด้วยการโอนเงินผ่านธนาคาร การโอนเงินระหว่างประเทศ หรือบัตรผ่านเครื่อง EDC ของธนาคารหรือ payment link เท่านั้น ERP บันทึกเฉพาะรหัสอนุมัติ หมายเลขเครื่อง เลขอ้างอิงชุด settlement และจำนวนเงิน ไม่บันทึกหมายเลขบัตร รหัสความปลอดภัย หรือวันหมดอายุ (Zero-PAN, BO-GOV-001) คำสั่งตัดชำระอัตโนมัติเก็บอยู่ที่ธนาคารหรือผู้ให้บริการชำระเงิน ไม่ใช่ที่โรงพยาบาล
- เงินรับเป็นเงินตราต่างประเทศจากการโอนระหว่างประเทศ ให้แปลงเป็นสตางค์ตาม BO-GHA-001 ด้วยอัตราอ้างอิงของธนาคารแห่งประเทศไทย ณ วันที่รับเงิน ค่าธรรมเนียมที่ธนาคารผู้โอนหักไว้บันทึกเป็นค่าธรรมเนียมธนาคาร ไม่ปล่อยค้างเป็นลูกหนี้
- เงินรับให้จับคู่กับใบแจ้งหนี้ในวันที่ระบุรายการได้ และออกใบกำกับภาษีในวันนั้น เงินรับที่ยังระบุไม่ได้ให้พักเป็นเงินรับรอจับคู่จนกว่าจะจับคู่ได้

### 6.2 System Controls and Records / การควบคุมในระบบและบันทึก

- Integer money: fees, VAT, deposits and daily revenue are int64 satang; rounding is half-up at the satang, and remainders go to the last day or the last line as defined in section 5.
- Maker-checker: contract activation, fee changes, credit notes, refunds and deposit application need a second user; every change keeps the user, the time and the before and after values.
- Tax documents: tax invoices and credit notes are numbered in sequence and cannot be edited or deleted.
- Business unit: Longstay is its own business unit and cost center. Hospital shared services are charged to it monthly through an intercompany charge approved by the CFO.
- Retention: accounting documents are kept at least 5 years (Accounting Act B.E. 2543) and tax records as the Revenue Code requires; agreements, TM.30 references and inspection reports follow the Hospital record-retention schedule.

- จำนวนเงินเป็นจำนวนเต็ม: ค่าบริการ ภาษีมูลค่าเพิ่ม เงินประกัน และรายได้รายวัน เก็บเป็น int64 หน่วยสตางค์ ปัดเศษแบบปัดครึ่งขึ้นที่หลักสตางค์ และเศษที่เหลือลงในวันสุดท้ายหรือบรรทัดสุดท้ายตามที่กำหนดในข้อ 5
- Maker-checker: การเปิดใช้งานสัญญา การเปลี่ยนค่าบริการ ใบลดหนี้ การคืนเงิน และการนำเงินประกันมาหักชำระ ต้องมีผู้ใช้คนที่สองตรวจทาน ทุกการเปลี่ยนแปลงบันทึกผู้ใช้ เวลา และค่าก่อนและหลัง
- เอกสารภาษี: ใบกำกับภาษีและใบลดหนี้เรียงเลขที่ตามลำดับ แก้ไขหรือลบไม่ได้
- หน่วยธุรกิจ: Longstay เป็นหน่วยธุรกิจและศูนย์ต้นทุนของตนเอง บริการส่วนกลางของโรงพยาบาลเรียกเก็บรายเดือนด้วยรายการระหว่างหน่วยงาน (intercompany charge) ที่ CFO อนุมัติ
- การจัดเก็บ: เอกสารประกอบการลงบัญชีเก็บไม่น้อยกว่า 5 ปี (พระราชบัญญัติการบัญชี พ.ศ. 2543) เอกสารภาษีเก็บตามที่ประมวลรัษฎากรกำหนด ส่วนสัญญา เลขอ้างอิง ตม.30 และรายงานการตรวจสภาพห้อง เก็บตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล

## 7. KPIs and Monitoring / ตัวชี้วัดและการติดตาม

Longstay BU Finance reports the indicators below to the CFO every month. Targets are Hospital policy values reviewed each year; ratios are computed in basis points with integer arithmetic. A reconciliation difference other than 0 satang blocks the period close until it is explained and corrected.

งานการเงิน Longstay รายงานตัวชี้วัดด้านล่างต่อ CFO ทุกเดือน เป้าหมายเป็นค่าตามนโยบายโรงพยาบาลที่ทบทวนทุกปี อัตราส่วนคำนวณเป็น bps ด้วยเลขจำนวนเต็ม หากผลต่างการกระทบยอดไม่เท่ากับ 0 สตางค์ จะปิดงวดบัญชีไม่ได้จนกว่าจะอธิบายและแก้ไขแล้ว

| KPI / ตัวชี้วัด | Formula / สูตร | Target (Hospital policy) / เป้าหมาย (นโยบายโรงพยาบาล) |
|---|---|---|
| Occupancy / อัตราการเข้าพัก | occupied unit-nights × 10,000 ÷ available unit-nights | Set in the annual budget / ตามงบประมาณประจำปี |
| Billing on time / ออกใบแจ้งหนี้ตรงเวลา | invoices issued on the 25th × 10,000 ÷ invoices due to be issued | 10,000 bps (100.00%) |
| DSO / ระยะเวลาเก็บหนี้เฉลี่ย | closing resident AR × days in period ÷ billings in period | ≤ 5 days / ไม่เกิน 5 วัน |
| Deferred-revenue reconciliation / การกระทบยอดรายได้รับล่วงหน้า | contract liability in the general ledger − unearned days per contract schedule | 0 satang / 0 สตางค์ |
| Deposit liability reconciliation / การกระทบยอดเงินประกัน | deposit sub-ledger by resident − deposit liability in the general ledger, monthly | 0 satang / 0 สตางค์ |

## 8. Worked Examples / ตัวอย่างการคำนวณ

### 8.1 Monthly Package Invoice / ใบแจ้งหนี้ค่าแพ็กเกจรายเดือน

Monthly package THB 85,000.00 ex-VAT (8,500,000 satang). VAT 7% = 8,500,000 × 7 ÷ 100 = 595,000 satang = THB 5,950.00. Invoice total THB 90,950.00 (9,095,000 satang). The invoice is issued on the 25th; the tax invoice is issued when the resident pays, and the output VAT of THB 5,950.00 is reported in the PP.30 of that month.

ค่าแพ็กเกจรายเดือน 85,000.00 บาทก่อนภาษีมูลค่าเพิ่ม (8,500,000 สตางค์) ภาษีมูลค่าเพิ่ม 7% = 8,500,000 × 7 ÷ 100 = 595,000 สตางค์ = 5,950.00 บาท ยอดรวมใบแจ้งหนี้ 90,950.00 บาท (9,095,000 สตางค์) ใบแจ้งหนี้ออกวันที่ 25 ส่วนใบกำกับภาษีออกเมื่อผู้พักอาศัยชำระเงิน และภาษีขาย 5,950.00 บาทรายงานในแบบ ภ.พ.30 ของเดือนที่รับเงิน

```
25th, invoice issued / วันที่ 25 ออกใบแจ้งหนี้
  Dr. AR — residents                   90,950.00
      Cr. Contract liability                        85,000.00
      Cr. Output VAT not yet due                     5,950.00
Payment received, tax invoice issued / รับชำระและออกใบกำกับภาษี
  Dr. Bank                             90,950.00
      Cr. AR — residents                            90,950.00
  Dr. Output VAT not yet due            5,950.00
      Cr. Output VAT                                 5,950.00
```

### 8.2 Move-In Proration / การคิดตามสัดส่วนวันเมื่อเข้าพักกลางเดือน

Move-in on 16 March (31-day month): 16 billable days (16th–31st). 8,500,000 × 16 ÷ 31 = 4,387,096.77… → half-up 4,387,097 satang (THB 43,870.97). VAT 7% = 4,387,097 × 7 ÷ 100 = 307,096.79 → 307,097 satang (THB 3,070.97). Total 4,694,194 satang (THB 46,941.94). The invoice is issued at move-in, and the 4,387,097 satang is then recognised at 274,193 satang per day for 16–30 March and 274,202 satang on 31 March, which absorbs the 9-satang remainder.

เข้าพักวันที่ 16 มีนาคม (เดือนที่มี 31 วัน) จำนวนวันที่คิดค่าบริการ 16 วัน (วันที่ 16–31) คำนวณ 8,500,000 × 16 ÷ 31 = 4,387,096.77… ปัดครึ่งขึ้นเป็น 4,387,097 สตางค์ (43,870.97 บาท) ภาษีมูลค่าเพิ่ม 7% = 4,387,097 × 7 ÷ 100 = 307,096.79 ปัดเป็น 307,097 สตางค์ (3,070.97 บาท) ยอดรวม 4,694,194 สตางค์ (46,941.94 บาท) ใบแจ้งหนี้ออกเมื่อเข้าพัก และจำนวน 4,387,097 สตางค์รับรู้เป็นรายได้วันละ 274,193 สตางค์สำหรับวันที่ 16–30 มีนาคม และ 274,202 สตางค์ในวันที่ 31 มีนาคม ซึ่งรับเศษที่เหลือ 9 สตางค์ไว้

### 8.3 Daily Recognition in a 31-Day Month / การรับรู้รายได้รายวันในเดือนที่มี 31 วัน

8,500,000 ÷ 31 = 274,193 satang per day (THB 2,741.93) for days 1–30 (= 8,225,790 satang) and 274,210 satang (THB 2,742.10) on day 31, which absorbs the 17-satang remainder; total 8,500,000 satang. Each day the run posts `Dr. Contract liability; Cr. Package revenue`, so the contract liability for the month is exactly 0 after day 31.

8,500,000 ÷ 31 = 274,193 สตางค์ต่อวัน (2,741.93 บาท) สำหรับวันที่ 1–30 (= 8,225,790 สตางค์) และ 274,210 สตางค์ (2,742.10 บาท) ในวันที่ 31 ซึ่งรับเศษที่เหลือ 17 สตางค์ไว้ รวม 8,500,000 สตางค์ ทุกวันระบบบันทึก `Dr. หนี้สินที่เกิดจากสัญญา; Cr. รายได้ค่าแพ็กเกจ` หนี้สินที่เกิดจากสัญญาของเดือนนั้นจึงเท่ากับ 0 พอดีหลังวันที่ 31

### 8.4 Security Deposit Receipt / การรับเงินประกัน

Security deposit: 2 × 85,000.00 = THB 170,000.00 (17,000,000 satang), posted `Dr. Bank; Cr. Resident security deposits (liability)`. No VAT is charged and no tax invoice is issued; the resident receives a deposit receipt. The balance stays in the liability account until it is refunded after move-out (5.10) or applied to fees with CFO approval (8.6).

เงินประกัน: 2 × 85,000.00 = 170,000.00 บาท (17,000,000 สตางค์) บันทึก `Dr. เงินฝากธนาคาร; Cr. เงินประกันรับจากผู้พักอาศัย (หนี้สิน)` ไม่มีภาษีมูลค่าเพิ่มและไม่ออกใบกำกับภาษี ผู้พักอาศัยได้รับใบรับเงินประกัน ยอดนี้คงอยู่ในบัญชีหนี้สินจนกว่าจะคืนหลังย้ายออก (ข้อ 5.10) หรือนำมาหักชำระค่าบริการเมื่อ CFO อนุมัติ (ข้อ 8.6)

### 8.5 Early Termination Refund / การคืนเงินเมื่อบอกเลิกสัญญาก่อนสิ้นเดือน

A 30-day month is prepaid and the resident leaves after 20 days used. Used = 8,500,000 × 20 ÷ 30 = 5,666,667 satang (THB 56,666.67), recognised at 283,333 satang per day for the first 19 days and 283,340 satang on day 20, the last service day. Refund ex-VAT = 8,500,000 − 5,666,667 = 2,833,333 satang (THB 28,333.33). Credit-note VAT = original VAT 595,000 − VAT on the used portion 396,667 = 198,333 satang (THB 1,983.33). Total refund = 2,833,333 + 198,333 = 3,031,666 satang (THB 30,316.66), posted `Dr. Contract liability 28,333.33; Dr. Output VAT 1,983.33; Cr. Bank 30,316.66`.

เดือนที่มี 30 วันชำระล่วงหน้าไว้แล้ว และผู้พักอาศัยย้ายออกหลังใช้บริการ 20 วัน ส่วนที่ใช้บริการ = 8,500,000 × 20 ÷ 30 = 5,666,667 สตางค์ (56,666.67 บาท) ซึ่งรับรู้เป็นรายได้วันละ 283,333 สตางค์ใน 19 วันแรก และ 283,340 สตางค์ในวันที่ 20 ซึ่งเป็นวันสุดท้ายที่ใช้บริการ เงินคืนก่อนภาษี = 8,500,000 − 5,666,667 = 2,833,333 สตางค์ (28,333.33 บาท) ภาษีมูลค่าเพิ่มในใบลดหนี้ = ภาษีเดิม 595,000 − ภาษีของส่วนที่ใช้บริการ 396,667 = 198,333 สตางค์ (1,983.33 บาท) เงินคืนรวม = 2,833,333 + 198,333 = 3,031,666 สตางค์ (30,316.66 บาท) บันทึก `Dr. หนี้สินที่เกิดจากสัญญา 28,333.33; Dr. ภาษีขาย 1,983.33; Cr. เงินฝากธนาคาร 30,316.66`

### 8.6 Deposit Applied to an Overdue Invoice / การนำเงินประกันมาหักชำระใบแจ้งหนี้ค้างชำระ

A monthly invoice of THB 90,950.00 (9,095,000 satang) is 30 days overdue and the CFO approves applying the deposit of THB 170,000.00 (17,000,000 satang): `Dr. Resident security deposits 90,950.00; Cr. AR — residents 90,950.00`. The application is payment for services, so output VAT of THB 5,950.00 (595,000 satang) becomes due and a tax invoice is issued on the application date. Remaining deposit = 17,000,000 − 9,095,000 = 7,905,000 satang = THB 79,050.00.

ใบแจ้งหนี้รายเดือน 90,950.00 บาท (9,095,000 สตางค์) ค้างชำระ 30 วัน และ CFO อนุมัติให้นำเงินประกัน 170,000.00 บาท (17,000,000 สตางค์) มาหักชำระ บันทึก `Dr. เงินประกันรับจากผู้พักอาศัย 90,950.00; Cr. ลูกหนี้ผู้พักอาศัย 90,950.00` การหักชำระถือเป็นการชำระค่าบริการ ภาษีขาย 5,950.00 บาท (595,000 สตางค์) จึงถึงกำหนด และต้องออกใบกำกับภาษีในวันที่นำมาหัก เงินประกันคงเหลือ = 17,000,000 − 9,095,000 = 7,905,000 สตางค์ = 79,050.00 บาท

### 8.7 Bundle Allocation by Stand-Alone Selling Price / การปันส่วนราคาแพ็กเกจรวมตามราคาขายแบบเอกเทศ

A first-month bundle is sold for THB 100,000.00 ex-VAT (10,000,000 satang) and includes a medical check-up voucher. SSP: package THB 85,000.00 (8,500,000), check-up THB 20,000.00 (2,000,000), total 10,500,000. Non-medical = 10,000,000 × 8,500,000 ÷ 10,500,000 = 8,095,238.09… → 8,095,238 satang (THB 80,952.38). Medical = 10,000,000 − 8,095,238 = 1,904,762 satang (THB 19,047.62), VAT-exempt. VAT 7% on the non-medical part = 566,666.66 → 566,667 satang (THB 5,666.67). Invoice total = 10,000,000 + 566,667 = 10,566,667 satang (THB 105,666.67).

แพ็กเกจรวมเดือนแรกขายในราคา 100,000.00 บาทก่อนภาษีมูลค่าเพิ่ม (10,000,000 สตางค์) และมีบัตรกำนัลตรวจสุขภาพรวมอยู่ด้วย SSP ของแพ็กเกจ 85,000.00 บาท (8,500,000) ของการตรวจสุขภาพ 20,000.00 บาท (2,000,000) รวม 10,500,000 ส่วนที่ไม่ใช่การแพทย์ = 10,000,000 × 8,500,000 ÷ 10,500,000 = 8,095,238.09… ปัดเป็น 8,095,238 สตางค์ (80,952.38 บาท) ส่วนบริการทางการแพทย์ = 10,000,000 − 8,095,238 = 1,904,762 สตางค์ (19,047.62 บาท) ได้รับยกเว้นภาษีมูลค่าเพิ่ม ภาษีมูลค่าเพิ่ม 7% ของส่วนที่ไม่ใช่การแพทย์ = 566,666.66 ปัดเป็น 566,667 สตางค์ (5,666.67 บาท) ยอดรวมใบแจ้งหนี้ = 10,000,000 + 566,667 = 10,566,667 สตางค์ (105,666.67 บาท)

### 8.8 Meal Credit for a Hospital Stay / การลดหนี้ค่าอาหารระหว่างเข้าพักรักษาในโรงพยาบาล

The package price schedule sets the meal component at THB 600.00 per day ex-VAT (60,000 satang). A resident is an inpatient for 5 consecutive nights, which is more than 3: credit = 5 × 60,000 = 300,000 satang (THB 3,000.00); VAT 7% = 21,000 satang (THB 210.00); credit note total 321,000 satang (THB 3,210.00). A stay of 3 nights would earn no credit.

ตารางราคาแพ็กเกจกำหนดส่วนค่าอาหาร 600.00 บาทต่อวันก่อนภาษีมูลค่าเพิ่ม (60,000 สตางค์) ผู้พักอาศัยเข้าพักรักษาเป็นผู้ป่วยใน 5 คืนติดต่อกัน ซึ่งเกิน 3 คืน จำนวนที่ลด = 5 × 60,000 = 300,000 สตางค์ (3,000.00 บาท) ภาษีมูลค่าเพิ่ม 7% = 21,000 สตางค์ (210.00 บาท) ยอดรวมใบลดหนี้ 321,000 สตางค์ (3,210.00 บาท) หากเข้าพักรักษา 3 คืนจะไม่มีการลดหนี้

### 8.9 Month-End Add-On Invoice / ใบแจ้งหนี้บริการเสริมสิ้นเดือน

Add-ons for the month: laundry extras THB 1,250.00 (125,000 satang), an excursion THB 3,500.00 (350,000) and guest meals THB 890.50 (89,050). Net total 564,050 satang (THB 5,640.50). VAT 7% = 564,050 × 7 ÷ 100 = 39,483.5 → half-up 39,484 satang (THB 394.84). Invoice total 603,534 satang (THB 6,035.34).

บริการเสริมของเดือน ได้แก่ ค่าซักรีดส่วนเกิน 1,250.00 บาท (125,000 สตางค์) ทัศนศึกษา 3,500.00 บาท (350,000) และอาหารสำหรับแขก 890.50 บาท (89,050) ยอดสุทธิ 564,050 สตางค์ (5,640.50 บาท) ภาษีมูลค่าเพิ่ม 7% = 564,050 × 7 ÷ 100 = 39,483.5 ปัดครึ่งขึ้นเป็น 39,484 สตางค์ (394.84 บาท) ยอดรวมใบแจ้งหนี้ 603,534 สตางค์ (6,035.34 บาท)

## 9. References / เอกสารอ้างอิง

- TFRS 15 Revenue from Contracts with Customers — performance obligations, contract liability (deferred revenue) and allocation by stand-alone selling price.
- Revenue Code — VAT at 7% on services; Sec. 77/1 (VAT definitions); Sec. 78/1 (tax point for services); Sec. 81(1)(ญ) (exemption for medical services of a licensed sanatorium); Sec. 86/4 (tax invoice particulars); Sec. 86/10 (credit note).
- Immigration Act B.E. 2522 Sec. 38 — notification of a foreign national's arrival within 24 hours (TM.30).
- PDPA B.E. 2562 — resident personal data (see BO-PDPA-001); Accounting Act B.E. 2543 — retention of accounting documents.
- Related SOPs: BO-GOV-001, BO-TAX-001, BO-GHA-001, BO-PDPA-001.

- มาตรฐานการรายงานทางการเงิน ฉบับที่ 15 (TFRS 15) เรื่อง รายได้จากสัญญาที่ทำกับลูกค้า — ภาระที่ต้องปฏิบัติ หนี้สินที่เกิดจากสัญญา (รายได้รับล่วงหน้า) และการปันส่วนตามราคาขายแบบเอกเทศ
- ประมวลรัษฎากร — ภาษีมูลค่าเพิ่ม 7% สำหรับการให้บริการ มาตรา 77/1 (บทนิยามภาษีมูลค่าเพิ่ม) มาตรา 78/1 (จุดความรับผิดของการให้บริการ) มาตรา 81(1)(ญ) (ยกเว้นภาษีสำหรับบริการรักษาพยาบาลของสถานพยาบาล) มาตรา 86/4 (รายการในใบกำกับภาษี) และมาตรา 86/10 (ใบลดหนี้)
- พระราชบัญญัติคนเข้าเมือง พ.ศ. 2522 มาตรา 38 — การแจ้งรับคนต่างด้าวเข้าพักอาศัยภายใน 24 ชั่วโมง (ตม.30)
- พระราชบัญญัติคุ้มครองข้อมูลส่วนบุคคล พ.ศ. 2562 — ข้อมูลส่วนบุคคลของผู้พักอาศัย (ดู BO-PDPA-001) และพระราชบัญญัติการบัญชี พ.ศ. 2543 — การเก็บรักษาเอกสารบัญชี
- ระเบียบปฏิบัติที่เกี่ยวข้อง: BO-GOV-001, BO-TAX-001, BO-GHA-001, BO-PDPA-001

## 10. Revision History / ประวัติการแก้ไข

| Version / ฉบับที่ | Date / วันที่ | Description / รายละเอียด | Approved by / ผู้อนุมัติ |
|---|---|---|---|
| 1.0 | 2026-12-02 | Initial draft template | Document Control |
