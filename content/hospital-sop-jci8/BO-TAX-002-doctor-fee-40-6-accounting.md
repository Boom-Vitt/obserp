---
id: BO-TAX-002
title: Doctor Fee (DF) Accounting and Withholding Tax — Section 40(6), 40(2) and 40(1)
title_th: การบัญชีค่าแพทย์ (DF) และภาษีเงินได้หัก ณ ที่จ่าย — เงินได้พึงประเมินตามมาตรา 40(6) 40(2) และ 40(1)
standards: Revenue Code Sec. 40(1), 40(2), 40(6), 50(1), 50 bis; Revenue Department Order Tor Por 4/2528; Royal Decree No. 11; TFRS 15
version: 1.0
effective: 2027-01-01
owner: Tax Manager with Medical Affairs (contracts) and Accounts Payable / ผู้จัดการฝ่ายภาษี ร่วมกับฝ่ายบริหารงานแพทย์ (สัญญา) และฝ่ายบัญชีเจ้าหนี้
status: DRAFT-TEMPLATE
keywords: doctor fee, DF, ค่าแพทย์, ค่าตอบแทนแพทย์, withholding tax, WHT, ภาษีหัก ณ ที่จ่าย, เงินได้พึงประเมิน, มาตรา 40(6), มาตรา 40(2), มาตรา 40(1), วิชาชีพอิสระ, การประกอบโรคศิลปะ, ภ.ง.ด.1, ภ.ง.ด.3, ภ.ง.ด.53, PND.1, PND.3, PND.53, 50 ทวิ, withholding certificate, ท.ป.4/2528, principal vs agent, TFRS 15, HELD_INSURANCE, guaranteed minimum, ประกันรายได้ขั้นต่ำ, facility-use fee, ค่าใช้สถานที่
---

# BO-TAX-002 — Doctor Fee (DF) Accounting and Withholding Tax — Section 40(6), 40(2) and 40(1) / การบัญชีค่าแพทย์ (DF) และภาษีเงินได้หัก ณ ที่จ่าย — เงินได้พึงประเมินตามมาตรา 40(6) 40(2) และ 40(1)

## 1. Purpose / วัตถุประสงค์

This procedure defines how the Hospital classifies physician remuneration for personal income tax — Revenue Code Sec. 40(1), 40(2) or 40(6) — and how the ERP computes, accrues, holds, pays and reports doctor fees (DF) and the related withholding tax. It ensures that each contract is classified by its real substance, that revenue and DF payable are presented correctly (5.4), that the right tax is withheld and remitted on the right return, and that every satang of DF can be traced from the billing line to the payment and the withholding certificate.

ระเบียบปฏิบัติฉบับนี้กำหนดวิธีที่โรงพยาบาลจำแนกค่าตอบแทนแพทย์ตามประเภทเงินได้พึงประเมินเพื่อภาษีเงินได้บุคคลธรรมดา คือ มาตรา 40(1) 40(2) หรือ 40(6) แห่งประมวลรัษฎากร และวิธีที่ระบบ ERP คำนวณ ตั้งค้างจ่าย พักจ่าย จ่าย และรายงานค่าแพทย์ (DF) พร้อมภาษีเงินได้หัก ณ ที่จ่ายที่เกี่ยวข้อง เพื่อให้สัญญาแต่ละฉบับถูกจำแนกตามสาระที่แท้จริง รายได้และค่าแพทย์ค้างจ่ายแสดงถูกต้อง (ข้อ 5.4) มีการหักและนำส่งภาษีถูกจำนวนและถูกแบบ และตรวจสอบย้อนค่าแพทย์ทุกสตางค์ได้ตั้งแต่รายการเรียกเก็บจนถึงการจ่ายเงินและหนังสือรับรองการหักภาษี ณ ที่จ่าย

## 2. Scope / ขอบเขต

This procedure applies to all remuneration the Hospital pays to physicians — full-time, part-time, visiting and locum — whether contracted as individuals or through a juristic person, and to the units that handle it: Medical Affairs, the Tax Manager, Accounts Payable, Payroll, revenue accounting and credit control. VAT on facility-use fees is in BO-TAX-001, license expiry in BO-SQE-001, and payer collection and write-off authority in BO-GHA-001.

Out of scope: clinical decisions and patient records stay in the HIS (see BO-GOV-001). DF is computed from HIS billing lines by `encounter_ref`, physician code and DF item only; no clinical data enters the ERP. Clinical privileges are decided by the Medical Director and the Credentials Committee, not by the ERP. A physician's own income tax return is the physician's responsibility; the Hospital gives no personal tax advice.

ระเบียบปฏิบัตินี้ใช้กับค่าตอบแทนทุกประเภทที่โรงพยาบาลจ่ายให้แพทย์ ทั้งแพทย์ประจำ แพทย์ part-time แพทย์ที่ปรึกษา และแพทย์เวรแทน ไม่ว่าทำสัญญาในนามบุคคลธรรมดาหรือผ่านนิติบุคคล และใช้กับหน่วยงานที่เกี่ยวข้อง ได้แก่ ฝ่ายบริหารงานแพทย์ ผู้จัดการฝ่ายภาษี ฝ่ายบัญชีเจ้าหนี้ งานเงินเดือน งานบัญชีรายได้ และงานติดตามหนี้ ส่วนภาษีมูลค่าเพิ่มของค่าใช้สถานที่อยู่ใน BO-TAX-001 การหมดอายุของใบอนุญาตอยู่ใน BO-SQE-001 และการเก็บเงินจากผู้จ่ายเงินกับอำนาจตัดหนี้สูญอยู่ใน BO-GHA-001

นอกขอบเขต: การตัดสินใจทางคลินิกและเวชระเบียนผู้ป่วยอยู่ในระบบ HIS (ดู BO-GOV-001) การคำนวณ DF ใช้เฉพาะรายการเรียกเก็บจาก HIS ที่ระบุด้วย `encounter_ref` รหัสแพทย์ และรายการ DF เท่านั้น ไม่มีข้อมูลทางคลินิกเข้าสู่ ERP สิทธิการรักษา (clinical privileges) ตัดสินโดยผู้อำนวยการฝ่ายแพทย์และคณะกรรมการ Credentials ไม่ใช่โดย ERP การยื่นแบบภาษีเงินได้ของแพทย์เป็นหน้าที่ของแพทย์เอง โรงพยาบาลไม่ให้คำปรึกษาภาษีส่วนบุคคล

## 3. Definitions / คำจำกัดความ

- DF (doctor fee) — the professional-fee component of a bill that is attributable to an identified physician.
- Sec. 40(1), 40(2) and 40(6) income — the three types of assessable income into which physician remuneration can fall: employment income; income from a position, office or hire of work; and income from the independent practice of a liberal profession (the healing arts). See 5.1.
- Withholding tax (WHT) — income tax the Hospital deducts when it pays and remits on PND.1, PND.3 or PND.53; the payee receives a withholding certificate under Sec. 50 bis.
- Principal and agent — the TFRS 15 assessment of whether the Hospital itself provides the physician's service to the patient (gross revenue) or arranges for the physician to provide it (facility fee only).
- Facility-use fee — the Hospital's charge to an independent physician for using its facilities; it is the Hospital's revenue.
- Share rate and bps — the physician's share of billed DF in basis points; 10,000 bps = 100%; THB 1.00 = 100 satang.

- DF (ค่าแพทย์) — ส่วนของค่าบริการในใบแจ้งค่าบริการที่เป็นค่าวิชาชีพของแพทย์ซึ่งระบุตัวได้
- เงินได้ตามมาตรา 40(1) 40(2) และ 40(6) — เงินได้พึงประเมินสามประเภทที่ค่าตอบแทนแพทย์อาจจัดอยู่ ได้แก่ เงินได้เนื่องจากการจ้างแรงงาน เงินได้เนื่องจากหน้าที่หรือตำแหน่งงานที่ทำหรือจากการรับทำงานให้ และเงินได้จากวิชาชีพอิสระ (การประกอบโรคศิลปะ) ดูข้อ 5.1
- ภาษีเงินได้หัก ณ ที่จ่าย (WHT) — ภาษีเงินได้ที่โรงพยาบาลหักไว้เมื่อจ่ายเงินและนำส่งด้วยแบบ ภ.ง.ด.1 ภ.ง.ด.3 หรือ ภ.ง.ด.53 โดยผู้รับเงินได้รับหนังสือรับรองการหักภาษี ณ ที่จ่ายตามมาตรา 50 ทวิ
- ตัวการและตัวแทน — การประเมินตาม TFRS 15 ว่าโรงพยาบาลเป็นผู้ให้บริการของแพทย์แก่ผู้ป่วยเอง (รับรู้รายได้เต็มจำนวน) หรือเป็นผู้จัดให้แพทย์เป็นผู้ให้บริการ (รับรู้เฉพาะค่าใช้สถานที่)
- ค่าใช้สถานที่ (facility-use fee) — ค่าบริการที่โรงพยาบาลเรียกเก็บจากแพทย์อิสระสำหรับการใช้สถานที่และสิ่งอำนวยความสะดวก ซึ่งเป็นรายได้ของโรงพยาบาล
- อัตราส่วนแบ่งและ bps — ส่วนแบ่งของแพทย์จาก DF ที่เรียกเก็บ กำหนดเป็น basis point โดย 10,000 bps = ร้อยละ 100 และ 1.00 บาท = 100 สตางค์

## 4. Roles and Responsibilities / บทบาทและหน้าที่

- Tax Manager — approves the classification of each contract template and contract, owns WHT codes, reviews and files the withholding returns, and confirms the treatment where the Hospital collects fees as the physician's agent.
- Medical Affairs — negotiates and maintains physician contracts, completes the classification checklist and enters the DF contract record.
- Accounts Payable (AP) — runs DF payment runs, withholds tax, issues Sec. 50 bis certificates and prepares PND.3 and PND.53.
- Payroll — pays Sec. 40(1) and 40(2) income, withholds under Sec. 50(1) and prepares PND.1 and PND.1 Kor.
- Revenue accounting and credit control — post DF accruals and principal or agent entries, apply payer receipts that release held DF, and reconcile the DF accounts.
- CFO — approves payment runs, retroactive rate changes, manual adjustments and the year-end reconciliation.

- ผู้จัดการฝ่ายภาษี — อนุมัติการจำแนกประเภทเงินได้ของแม่แบบสัญญาและสัญญาแต่ละฉบับ รับผิดชอบรหัสภาษีหัก ณ ที่จ่าย สอบทานและยื่นแบบ และยืนยันแนวปฏิบัติกรณีโรงพยาบาลรับเงินแทนแพทย์ในฐานะตัวแทน
- ฝ่ายบริหารงานแพทย์ — เจรจาและดูแลสัญญาแพทย์ จัดทำแบบตรวจสอบการจำแนกประเภทเงินได้ และบันทึกข้อมูลสัญญา DF
- ฝ่ายบัญชีเจ้าหนี้ (AP) — ประมวลผลรอบการจ่าย DF หักภาษี ออกหนังสือรับรองตามมาตรา 50 ทวิ และจัดทำแบบ ภ.ง.ด.3 และ ภ.ง.ด.53
- งานเงินเดือน (Payroll) — จ่ายเงินได้ตามมาตรา 40(1) และ 40(2) หักภาษีตามมาตรา 50(1) และจัดทำแบบ ภ.ง.ด.1 และ ภ.ง.ด.1ก
- งานบัญชีรายได้และงานติดตามหนี้ — บันทึกการตั้งค้างจ่าย DF และรายการแบบตัวการหรือตัวแทน ตัดรับชำระจากผู้จ่ายเงินซึ่งทำให้ปล่อย DF ที่พักไว้ และกระทบยอดบัญชี DF
- CFO — อนุมัติรอบการจ่าย การเปลี่ยนอัตราย้อนหลัง รายการปรับปรุงด้วยมือ และการกระทบยอดสิ้นปี

## 5. Procedure / ขั้นตอนปฏิบัติ

### 5.1 Classify each physician contract / การจำแนกประเภทเงินได้ของสัญญาแพทย์

Physician remuneration falls into one of three types of assessable income according to the real substance of the arrangement, not the title of the contract. The Revenue Department has published practice guidance on physicians' income, so Medical Affairs completes the checklist below (Hospital policy) for every new or amended contract, and the Tax Manager reviews each contract template and approves the classification before activation.

| Indicators / ข้อบ่งชี้ | Income type / ประเภทเงินได้ | Withholding and return / การหักภาษีและแบบ |
| --- | --- | --- |
| Fixed salary, working hours, benefits, subordination / เงินเดือนประจำ เวลาทำงาน สวัสดิการ การอยู่ใต้บังคับบัญชา | Sec. 40(1) | Sec. 50(1); PND.1 and annual PND.1 Kor / มาตรา 50(1) ยื่น ภ.ง.ด.1 และ ภ.ง.ด.1ก รายปี |
| Hospital sets the fee, bills as its own service, pays per shift, case or share / โรงพยาบาลกำหนดค่าบริการ เรียกเก็บเป็นบริการของตนเอง จ่ายตามเวร ตามราย หรือเป็นส่วนแบ่ง | Sec. 40(2) | Sec. 50(1); PND.1 / มาตรา 50(1) ยื่น ภ.ง.ด.1 |
| Independent practice: physician sets or agrees the professional fee, bears professional risk, uses facilities under a facility-use agreement, DF identified per physician on the bill / ประกอบวิชาชีพอิสระ แพทย์กำหนดหรือตกลงค่าวิชาชีพเอง รับความเสี่ยงทางวิชาชีพเอง ใช้สถานที่ตามสัญญาใช้สถานที่ และแสดง DF แยกรายแพทย์ในใบแจ้งค่าบริการ | Sec. 40(6) | 3% under Order Tor Por 4/2528 when the Hospital pays the fee; PND.3, or PND.53 for a juristic person / หัก 3% ตามคำสั่งกรมสรรพากรที่ ท.ป.4/2528 เมื่อโรงพยาบาลเป็นผู้จ่าย ยื่น ภ.ง.ด.3 หรือ ภ.ง.ด.53 กรณีนิติบุคคล |

ค่าตอบแทนแพทย์จัดเป็นเงินได้พึงประเมินประเภทใดประเภทหนึ่งในสามประเภท โดยพิจารณาจากสาระที่แท้จริงของข้อตกลง ไม่ใช่ชื่อของสัญญา กรมสรรพากรได้เผยแพร่แนวปฏิบัติเกี่ยวกับเงินได้ของแพทย์ไว้ ฝ่ายบริหารงานแพทย์จึงต้องจัดทำแบบตรวจสอบตามตาราง (นโยบายโรงพยาบาล) สำหรับสัญญาใหม่หรือสัญญาที่แก้ไขทุกฉบับ และผู้จัดการฝ่ายภาษีต้องทบทวนแม่แบบสัญญาทุกฉบับและอนุมัติการจำแนกก่อนเปิดใช้

### 5.2 Set up contract master data / การตั้งค่าข้อมูลหลักของสัญญาแพทย์

Each active contract has one DF contract record, entered by Medical Affairs and approved by the Tax Manager (maker-checker). A contract cannot be activated while the physician's license status is `EXPIRED` (BO-SQE-001). Rate changes apply from a future date only; a retroactive change needs CFO approval and an adjustment run. The record holds:

- physician code (the code used on HIS billing lines), contracting party type (individual or juristic person), taxpayer ID and bank account — restricted personal data (BO-PDPA-001);
- income classification, accounting model (principal or agent), WHT code and return type (PND.1, PND.3 or PND.53);
- share rates in basis points per DF item group, contract tiers where the rate changes above an agreed monthly volume, and the guaranteed minimum income, if any;
- payment terms (pay-when-billed, or pay-when-collected for insurer and GOP invoices), the write-off rule, and for Sec. 40(6) contracts the facility-use fee basis and its tax code (default `VAT7`, BO-TAX-001).

สัญญาที่ใช้งานอยู่แต่ละฉบับมีข้อมูลสัญญา DF หนึ่งรายการ ซึ่งฝ่ายบริหารงานแพทย์เป็นผู้บันทึกและผู้จัดการฝ่ายภาษีเป็นผู้อนุมัติ (maker-checker) สัญญาจะเปิดใช้ไม่ได้ขณะที่สถานะใบอนุญาตของแพทย์เป็น `EXPIRED` (BO-SQE-001) การเปลี่ยนอัตรามีผลตั้งแต่วันในอนาคตเท่านั้น การเปลี่ยนย้อนหลังต้องได้รับอนุมัติจาก CFO และทำเป็นรอบปรับปรุง ข้อมูลสัญญาประกอบด้วย

- รหัสแพทย์ (รหัสเดียวกับในรายการเรียกเก็บของ HIS) ประเภทคู่สัญญา (บุคคลธรรมดาหรือนิติบุคคล) เลขประจำตัวผู้เสียภาษีอากร และบัญชีธนาคาร ซึ่งเป็นข้อมูลส่วนบุคคลที่จำกัดสิทธิ์ (BO-PDPA-001)
- ประเภทเงินได้ รูปแบบบัญชี (ตัวการหรือตัวแทน) รหัสภาษีหัก ณ ที่จ่าย และแบบที่ยื่น (ภ.ง.ด.1 ภ.ง.ด.3 หรือ ภ.ง.ด.53)
- อัตราส่วนแบ่งเป็น basis point ตามกลุ่มรายการ DF ขั้นอัตราตามสัญญาเมื่อปริมาณต่อเดือนเกินที่ตกลง และการประกันรายได้ขั้นต่ำ (ถ้ามี)
- เงื่อนไขการจ่าย (จ่ายเมื่อเรียกเก็บ หรือจ่ายเมื่อเก็บเงินได้สำหรับใบแจ้งหนี้บริษัทประกันและ GOP) หลักเกณฑ์กรณีตัดหนี้สูญ และสำหรับสัญญาตามมาตรา 40(6) ให้ระบุฐานค่าใช้สถานที่และรหัสภาษี (ค่าเริ่มต้น `VAT7` ตาม BO-TAX-001)

### 5.3 Compute and accrue DF / การคำนวณและตั้งค้างจ่าย DF

DF is computed from HIS billing lines identified by `encounter_ref`, physician code and DF item — no clinical data is transferred. When a bill is finalised in the HIS, the interface sends each DF line with its billed amount in satang, payer type and invoice reference, and the ERP creates a DF record in status `ACCRUED`.

```
physician_share  = round_half_up(df_billed × share_bps ÷ 10,000) = (2 × df_billed × share_bps + 10,000) div 20,000
hospital_portion = df_billed − physician_share
```

- Rounding is half-up at the satang on each DF line; the Hospital portion is the remainder, so the two always sum to the billed amount. Tiered rates follow the rule in the contract record, and the tier used is shown on each line.
- Every day the count and total of DF lines received must equal the HIS control total; a difference blocks the accrual batch until revenue accounting resolves it.

DF คำนวณจากรายการเรียกเก็บของ HIS ที่ระบุด้วย `encounter_ref` รหัสแพทย์ และรายการ DF โดยไม่มีการส่งข้อมูลทางคลินิก เมื่อปิดใบแจ้งค่าบริการใน HIS ระบบเชื่อมต่อจะส่งรายการ DF แต่ละบรรทัดพร้อมจำนวนเงินที่เรียกเก็บเป็นสตางค์ ประเภทผู้จ่ายเงิน และเลขอ้างอิงใบแจ้งหนี้ แล้ว ERP สร้างรายการ DF ในสถานะ `ACCRUED` ตามสูตรข้างต้น

- ปัดเศษแบบ half-up ที่ระดับสตางค์ในแต่ละบรรทัด DF ส่วนของโรงพยาบาลคือเศษที่เหลือ ทั้งสองส่วนจึงรวมกันเท่ากับยอดที่เรียกเก็บเสมอ อัตราแบบขั้นใช้ตามหลักเกณฑ์ในข้อมูลสัญญา และระบบแสดงขั้นที่ใช้ในแต่ละบรรทัด
- ทุกวัน จำนวนรายการและยอดรวมของ DF ที่ได้รับต้องเท่ากับยอดควบคุมจาก HIS หากมีผลต่าง ระบบจะระงับชุดการตั้งค้างจ่ายจนกว่างานบัญชีรายได้จะแก้ไขแล้วเสร็จ

### 5.4 Principal versus agent accounting / การบันทึกบัญชีแบบตัวการหรือตัวแทน

The accounting model for doctor fees (DF) follows the TFRS 15 principal-versus-agent assessment recorded on the contract. For Sec. 40(1) and 40(2) arrangements the Hospital is principal: it provides the service to the patient, so the whole bill is Hospital revenue (gross) and DF is cost of service. For Sec. 40(6) arrangements judged as agent, the DF collected is a liability to the physician (DF payable) and the Hospital recognises only its facility fee as revenue. Where the Hospital merely collects the physician's fee from patients as the physician's agent, the treatment is confirmed by the Tax Manager per contract. VAT: DF for medical services is not subject to VAT; the facility-use fee charged to an independent physician is a service by the Hospital to the physician, with default tax code `VAT7` confirmed by the Tax Manager per contract (BO-TAX-001).

```
Principal: Dr. Cash/AR                  Cr. Medical service revenue (gross)
           Dr. Cost of service — DF     Cr. DF payable
Agent:     Dr. Cash/AR                  Cr. DF payable
                                        Cr. Facility-fee revenue
```

รูปแบบบัญชีของค่าแพทย์ (DF) เป็นไปตามผลการประเมินตัวการหรือตัวแทนตาม TFRS 15 ที่บันทึกไว้ในสัญญา สำหรับข้อตกลงตามมาตรา 40(1) และ 40(2) โรงพยาบาลเป็นตัวการ คือเป็นผู้ให้บริการแก่ผู้ป่วยเอง ค่าบริการทั้งจำนวนจึงเป็นรายได้ของโรงพยาบาล (แสดงยอดเต็ม) และ DF เป็นต้นทุนบริการ ส่วนข้อตกลงตามมาตรา 40(6) ที่ประเมินว่าโรงพยาบาลเป็นตัวแทน DF ที่เก็บได้ถือเป็นหนี้สินต่อแพทย์ (ค่าแพทย์ค้างจ่าย) และโรงพยาบาลรับรู้รายได้เฉพาะค่าใช้สถานที่ กรณีที่โรงพยาบาลเพียงรับค่าแพทย์จากผู้ป่วยแทนแพทย์ในฐานะตัวแทน ให้ผู้จัดการฝ่ายภาษียืนยันแนวปฏิบัติเป็นรายสัญญา ด้านภาษีมูลค่าเพิ่ม DF สำหรับบริการทางการแพทย์ไม่อยู่ในข่ายต้องเสียภาษีมูลค่าเพิ่ม ส่วนค่าใช้สถานที่ที่เรียกเก็บจากแพทย์อิสระเป็นบริการที่โรงพยาบาลให้แก่แพทย์ มีรหัสภาษีเริ่มต้นเป็น `VAT7` และผู้จัดการฝ่ายภาษียืนยันเป็นรายสัญญา (BO-TAX-001)

### 5.5 Insurance hold and license review hold / การพักจ่ายรอเก็บเงินจากบริษัทประกันและการพักจ่ายเพื่อทบทวนใบอนุญาต

Insurance hold: where the contract is pay-when-collected, the portion of DF that relates to insurer or GOP invoices not yet collected moves from `ACCRUED` to `HELD_INSURANCE`. When AR applies the payer's receipt to the invoice, the ERP releases the matching DF to `PAYABLE` for the next payment run; a partial receipt releases DF in the same proportion. Short payments and denials follow the contract rule and the payer reason code (BO-GHA-001).

License review hold: DF is not paid for services performed after a physician's license has expired until the case has been reviewed. DF for services dated after the license expiry date is placed on review hold and excluded from payment runs (BO-SQE-001). It is released only after the credentials office records the verified renewal or the decision of the Medical Director and Credentials Committee; the ERP does not decide privileges. DF with no hold moves from `ACCRUED` to `PAYABLE` at the cut-off of each payment run.

การพักจ่ายรอเก็บเงินจากบริษัทประกัน: หากสัญญากำหนดให้จ่ายเมื่อเก็บเงินได้ DF ส่วนที่เกี่ยวกับใบแจ้งหนี้ของบริษัทประกันหรือ GOP ที่ยังเก็บเงินไม่ได้จะย้ายจาก `ACCRUED` ไปเป็น `HELD_INSURANCE` เมื่องานลูกหนี้ตัดรับชำระของผู้จ่ายเงินกับใบแจ้งหนี้ ERP จะปล่อย DF ที่ตรงกันเป็น `PAYABLE` เพื่อจ่ายในรอบถัดไป หากรับชำระบางส่วน ให้ปล่อย DF ตามสัดส่วนเดียวกัน กรณีจ่ายขาดหรือปฏิเสธการจ่ายให้เป็นไปตามเงื่อนไขในสัญญาและรหัสเหตุผลของผู้จ่ายเงิน (BO-GHA-001)

การพักจ่ายเพื่อทบทวนใบอนุญาต: โรงพยาบาลยังไม่จ่าย DF สำหรับบริการที่ให้หลังใบอนุญาตของแพทย์หมดอายุจนกว่าจะทบทวนแล้วเสร็จ โดย DF ของบริการที่ลงวันที่หลังวันหมดอายุของใบอนุญาตจะถูกพักเพื่อทบทวนและไม่นำเข้ารอบการจ่าย (BO-SQE-001) จะปล่อยได้ต่อเมื่อสำนักงาน Credentials บันทึกการต่ออายุที่ตรวจสอบแล้ว หรือบันทึกมติของผู้อำนวยการฝ่ายแพทย์และคณะกรรมการ Credentials โดย ERP ไม่ได้เป็นผู้ตัดสินสิทธิการรักษา ส่วน DF ที่ไม่ถูกพักจะย้ายจาก `ACCRUED` เป็น `PAYABLE` ณ เวลาตัดยอดของแต่ละรอบการจ่าย

### 5.6 Payment run and withholding tax / รอบการจ่าย DF และการหักภาษี ณ ที่จ่าย

DF payment runs take place twice a month, on the 15th and at month-end (Hospital policy). AP selects all `PAYABLE` lines at cut-off, the ERP produces a statement per physician, and after AP Manager and CFO approval the bank file is released and the lines move to `PAID`.

- Section 40(6) doctor fees: the withholding tax rate is 3% under Revenue Department Order Tor Por 4/2528 when the Hospital pays the fee — `wht = round_half_up(payable × 3 ÷ 100)`, `net = payable − wht`. Tax is withheld at payment on the amount actually paid in that run, not at accrual and not on held amounts (8.3).
- Sec. 40(1) and 40(2): tax is withheld under Sec. 50(1) through Payroll and reported on PND.1; the computation is per current regulation — verify with the Tax Manager.
- A withholding certificate under Sec. 50 bis is issued for every payment, and annually for employment income, generated by the ERP from the payment record.
- The statement shows DF lines by `encounter_ref`, billed amount, share bps, holds, tax withheld and net — no patient name or clinical detail.

รอบการจ่าย DF มีเดือนละสองครั้ง คือวันที่ 15 และวันสิ้นเดือน (นโยบายโรงพยาบาล) AP เลือกรายการ `PAYABLE` ทั้งหมด ณ เวลาตัดยอด ERP ออกใบแจ้งยอดรายแพทย์ และเมื่อผู้จัดการ AP และ CFO อนุมัติแล้วจึงส่งไฟล์โอนเงินให้ธนาคารและรายการเปลี่ยนเป็น `PAID`

- ค่าแพทย์ตามมาตรา 40(6): โรงพยาบาลหักภาษี ณ ที่จ่ายในอัตราร้อยละ 3 ตามคำสั่งกรมสรรพากรที่ ท.ป.4/2528 เมื่อเป็นผู้จ่ายค่าแพทย์ โดย `wht = round_half_up(payable × 3 ÷ 100)` และ `net = payable − wht` ภาษีหัก ณ เวลาที่จ่าย จากจำนวนที่จ่ายจริงในรอบนั้น ไม่หักตอนตั้งค้างจ่ายและไม่หักจากยอดที่พักไว้ (ข้อ 8.3)
- มาตรา 40(1) และ 40(2): หักภาษีตามมาตรา 50(1) ผ่านงานเงินเดือนและยื่นแบบ ภ.ง.ด.1 วิธีคำนวณให้เป็นไปตามกฎหมายปัจจุบัน โดยตรวจสอบกับผู้จัดการฝ่ายภาษี
- ออกหนังสือรับรองการหักภาษี ณ ที่จ่ายตามมาตรา 50 ทวิ ทุกครั้งที่จ่าย และออกเป็นรายปีสำหรับเงินได้จากการจ้างแรงงาน โดย ERP สร้างจากรายการจ่ายเงิน
- ใบแจ้งยอดแสดงรายการ DF ตาม `encounter_ref` จำนวนที่เรียกเก็บ อัตราส่วนแบ่ง (bps) ยอดที่พัก ภาษีที่หัก และยอดสุทธิ โดยไม่มีชื่อผู้ป่วยหรือรายละเอียดทางคลินิก

### 5.7 Remit and file withholding returns / การนำส่งภาษีและยื่นแบบ

Withholding tax is remitted by the 7th of the following month; the e-filing deadline is per the current Revenue Department announcement. Hospital policy: returns are drafted from the ERP WHT ledger by business day 3, the "WHT payable" balance per return type is reconciled to the draft with a difference of 0 satang, the Tax Manager reviews, and the filing receipt is archived with the return. A payment is reported in the return of the month in which it is paid, whatever the service date. The filing date of PND.1 Kor is per current regulation — verify with the Tax Manager.

| Return / แบบ | Covers / ใช้กับ | Prepared by / ผู้จัดทำ |
| --- | --- | --- |
| PND.1 (ภ.ง.ด.1) | Sec. 40(1) and 40(2) income / เงินได้ตามมาตรา 40(1) และ 40(2) | Payroll |
| PND.3 (ภ.ง.ด.3) | Sec. 40(6) fees paid to individuals / ค่าแพทย์ตามมาตรา 40(6) ที่จ่ายให้บุคคลธรรมดา | AP |
| PND.53 (ภ.ง.ด.53) | Fees paid where the contracting party is a juristic person / ค่าแพทย์ที่จ่ายเมื่อคู่สัญญาเป็นนิติบุคคล | AP |
| PND.1 Kor (ภ.ง.ด.1ก) | Annual return for employment income reported on PND.1 / แบบรายปีของเงินได้จากการจ้างแรงงานที่ยื่นตาม ภ.ง.ด.1 | Payroll |

ภาษีเงินได้หัก ณ ที่จ่ายต้องนำส่งภายในวันที่ 7 ของเดือนถัดไป ส่วนกำหนดเวลายื่นทางอินเทอร์เน็ตให้เป็นไปตามประกาศกรมสรรพากรฉบับปัจจุบัน นโยบายโรงพยาบาลกำหนดให้จัดทำร่างแบบจากบัญชีแยกประเภทภาษีหัก ณ ที่จ่ายใน ERP ภายในวันทำการที่ 3 กระทบยอดบัญชี "ภาษีหัก ณ ที่จ่ายค้างนำส่ง" แยกตามประเภทแบบกับร่างแบบให้ผลต่างเท่ากับ 0 สตางค์ ให้ผู้จัดการฝ่ายภาษีสอบทาน และจัดเก็บหลักฐานการยื่นไว้กับแบบ รายการจ่ายให้รายงานในแบบของเดือนที่จ่ายเงิน ไม่ว่าบริการจะลงวันที่ใด ส่วนกำหนดยื่นแบบ ภ.ง.ด.1ก ให้เป็นไปตามกฎหมายปัจจุบัน โดยตรวจสอบกับผู้จัดการฝ่ายภาษี

### 5.8 Adjustments, write-offs and guaranteed minimum / การปรับปรุง การตัดหนี้สูญ และการประกันรายได้ขั้นต่ำ

- Voids and credit notes: when a billing line is voided or credited in the HIS, the ERP reverses DF in the same proportion as the original share. If the DF has already been paid, the reversal is netted against the physician's next run and shown on the statement; any correction of tax already remitted is per current regulation — verify with the Tax Manager.
- Write-offs: when a patient bill is written off as uncollectible, the write-off rule in the contract decides whether DF is clawed back; approval of the write-off itself follows the Finance authority matrix (BO-GHA-001).
- Guaranteed minimum income: at month-end the ERP compares the earned share with the guarantee, `top_up = max(0, guarantee − earned_share)`. The top-up is the difference paid by the Hospital and is taxed per the contract's classification (8.4). Manual adjustments need a reason code, a supporting document and CFO approval; posted DF is never edited.

- การยกเลิกรายการและใบลดหนี้: เมื่อรายการเรียกเก็บถูกยกเลิกหรือลดหนี้ใน HIS ERP จะกลับรายการ DF ในสัดส่วนเดียวกับส่วนแบ่งเดิม หากจ่าย DF ไปแล้ว ให้หักกลบกับรอบการจ่ายถัดไปของแพทย์และแสดงในใบแจ้งยอด ส่วนการแก้ไขภาษีที่นำส่งไปแล้วให้เป็นไปตามกฎหมายปัจจุบัน โดยตรวจสอบกับผู้จัดการฝ่ายภาษี
- การตัดหนี้สูญ: เมื่อตัดหนี้ค่ารักษาของผู้ป่วยเป็นหนี้สูญ ให้ใช้หลักเกณฑ์ในสัญญาตัดสินว่าจะเรียกคืน DF หรือไม่ ส่วนการอนุมัติตัดหนี้สูญเป็นไปตามตารางอำนาจอนุมัติของฝ่ายการเงิน (BO-GHA-001)
- การประกันรายได้ขั้นต่ำ: ทุกสิ้นเดือน ERP เปรียบเทียบส่วนแบ่งที่แพทย์ได้รับกับยอดประกัน โดย `top_up = max(0, guarantee − earned_share)` เงินส่วนเพิ่มคือผลต่างที่โรงพยาบาลเป็นผู้จ่าย และเสียภาษีตามประเภทเงินได้ของสัญญา (ข้อ 8.4) รายการปรับปรุงด้วยมือต้องมีรหัสเหตุผล เอกสารประกอบ และการอนุมัติของ CFO ห้ามแก้ไข DF ที่บันทึกแล้วโดยตรง

### 5.9 Year-end certificates and reconciliation / หนังสือรับรองและการกระทบยอดสิ้นปี

After the December payment runs, the Tax Manager leads the year-end close of DF and withholding tax. For reference when explaining a certificate: Sec. 40(6) income of the medical profession may take a flat expense deduction of 60% under Royal Decree No. 11, or actual expenses; Sec. 40(2) income takes an expense deduction of 50% but not more than THB 100,000.00 combined with Sec. 40(1) income.

1. Certificates: the ERP totals each physician's payments and tax withheld for the calendar year by income type; AP and Payroll issue the Sec. 50 bis summary per physician, and Payroll prepares PND.1 Kor. Statutory dates are per current regulation — verify with the Tax Manager.
2. Reconciliation: the DF expense, DF payable and WHT payable accounts are reconciled to the twelve months of PND returns and to the DF sub-ledger (`ACCRUED`, `HELD_INSURANCE`, `PAYABLE`); the target difference is 0 satang, and the CFO signs the working paper.
3. Contract review: Medical Affairs and the Tax Manager re-confirm the classification of every active contract.

หลังรอบการจ่ายของเดือนธันวาคม ผู้จัดการฝ่ายภาษีเป็นผู้นำการปิดบัญชีสิ้นปีของ DF และภาษีหัก ณ ที่จ่าย ข้อมูลประกอบการอธิบายหนังสือรับรอง: เงินได้ตามมาตรา 40(6) ของวิชาชีพการประกอบโรคศิลปะหักค่าใช้จ่ายเป็นการเหมาได้ร้อยละ 60 ตามพระราชกฤษฎีกา (ฉบับที่ 11) หรือหักตามจริง ส่วนเงินได้ตามมาตรา 40(2) หักค่าใช้จ่ายได้ร้อยละ 50 แต่รวมกับเงินได้ตามมาตรา 40(1) แล้วต้องไม่เกิน 100,000.00 บาท

1. หนังสือรับรอง: ERP รวมยอดเงินที่จ่ายและภาษีที่หักของแพทย์แต่ละรายตลอดปีปฏิทินแยกตามประเภทเงินได้ AP และงานเงินเดือนออกสรุปหนังสือรับรองตามมาตรา 50 ทวิ รายแพทย์ และงานเงินเดือนจัดทำแบบ ภ.ง.ด.1ก กำหนดเวลาตามกฎหมายให้เป็นไปตามกฎหมายปัจจุบัน โดยตรวจสอบกับผู้จัดการฝ่ายภาษี
2. การกระทบยอด: กระทบยอดบัญชีค่าใช้จ่าย DF ค่าแพทย์ค้างจ่าย และภาษีหัก ณ ที่จ่ายค้างนำส่ง กับแบบ ภ.ง.ด. ทั้งสิบสองเดือนและกับบัญชีย่อย DF (`ACCRUED`, `HELD_INSURANCE`, `PAYABLE`) โดยเป้าหมายผลต่างเท่ากับ 0 สตางค์ และ CFO ลงนามกระดาษทำการ
3. การทบทวนสัญญา: ฝ่ายบริหารงานแพทย์และผู้จัดการฝ่ายภาษียืนยันการจำแนกประเภทเงินได้ของสัญญาที่ใช้งานอยู่ทุกฉบับอีกครั้ง

## 6. ERP Controls and Records / การควบคุมในระบบ ERP และบันทึก

### 6.1 DF statuses and system controls / สถานะ DF และการควบคุมในระบบ

A DF record moves through the statuses below only by system events — bill finalised, receipt applied, run approved — never by manual edit. Contract records are maker-checker, and Medical Affairs (contracts), AP (payments) and the Tax Manager (returns) are segregated roles. All amounts are int64 satang with half-up rounding, and rates are in bps. The HIS interface accepts `encounter_ref`, physician code, DF item and amounts only and rejects free text; statement notifications are opaque links that pass the DLP guard (BO-PDPA-001). Every rate change, hold, release and adjustment is written to the audit trail with user, time and before and after values.

| Status / สถานะ | Meaning / ความหมาย |
| --- | --- |
| `ACCRUED` | Service billed in the HIS and DF computed / เรียกเก็บใน HIS แล้วและคำนวณ DF แล้ว |
| `HELD_INSURANCE` | Portion relating to insurer or GOP invoices not yet collected, where the contract says pay-when-collected / ส่วนที่เกี่ยวกับใบแจ้งหนี้บริษัทประกันหรือ GOP ที่ยังเก็บเงินไม่ได้ ตามสัญญาแบบจ่ายเมื่อเก็บเงินได้ |
| `PAYABLE` | Released for the next payment run / ปล่อยเพื่อจ่ายในรอบการจ่ายถัดไป |
| `PAID` | Paid, with tax withheld and certificate issued / จ่ายแล้ว หักภาษีและออกหนังสือรับรองแล้ว |

รายการ DF เปลี่ยนสถานะตามตารางได้ด้วยเหตุการณ์ของระบบเท่านั้น คือ ปิดใบแจ้งค่าบริการ ตัดรับชำระ และอนุมัติรอบการจ่าย ไม่สามารถแก้ไขสถานะด้วยมือ ข้อมูลสัญญาใช้หลัก maker-checker และแยกหน้าที่ระหว่างฝ่ายบริหารงานแพทย์ (สัญญา) AP (การจ่ายเงิน) และผู้จัดการฝ่ายภาษี (แบบภาษี) จำนวนเงินทั้งหมดเป็น int64 สตางค์ ปัดเศษแบบ half-up และอัตราเป็น bps ระบบเชื่อมต่อกับ HIS รับเฉพาะ `encounter_ref` รหัสแพทย์ รายการ DF และจำนวนเงิน และปฏิเสธข้อความอิสระ การแจ้งเตือนใบแจ้งยอดเป็นลิงก์แบบไม่ระบุตัวตนที่ผ่านด่านตรวจ DLP (BO-PDPA-001) การเปลี่ยนอัตรา การพัก การปล่อย และการปรับปรุงทุกรายการบันทึกใน audit trail พร้อมผู้ใช้ เวลา และค่าก่อนและหลัง

### 6.2 Records and retention / บันทึกและระยะเวลาการเก็บรักษา

All records below are accounting or tax documents: they are kept for at least 5 years under the Accounting Act B.E. 2543, and tax records for the period required by the Revenue Code. Physician contracts and the audit trail follow the Hospital record-retention schedule but are never kept for a shorter time than the payments they support. Access is limited to authorised finance and Medical Affairs roles because the records contain physicians' personal data (BO-PDPA-001).

| Record / บันทึก | Owner / ผู้รับผิดชอบ |
| --- | --- |
| Physician contracts and classification checklists / สัญญาแพทย์และแบบตรวจสอบการจำแนกประเภทเงินได้ | Medical Affairs, Tax Manager |
| DF accrual batches and HIS control totals / ชุดการตั้งค้างจ่าย DF และยอดควบคุมจาก HIS | Revenue accounting |
| Payment-run approvals, statements and bank files / การอนุมัติรอบการจ่าย ใบแจ้งยอด และไฟล์โอนเงิน | AP |
| PND.1, PND.3, PND.53 and PND.1 Kor with filing receipts / แบบ ภ.ง.ด.1 ภ.ง.ด.3 ภ.ง.ด.53 และ ภ.ง.ด.1ก พร้อมหลักฐานการยื่น | Tax Manager, Payroll |
| Sec. 50 bis certificates / หนังสือรับรองการหักภาษี ณ ที่จ่ายตามมาตรา 50 ทวิ | AP, Payroll |
| Hold, release and adjustment log; year-end reconciliation / บันทึกการพัก การปล่อย และการปรับปรุง กับการกระทบยอดสิ้นปี | Revenue accounting, CFO |

บันทึกทั้งหมดตามตารางเป็นเอกสารทางบัญชีหรือภาษี ให้เก็บไว้ไม่น้อยกว่า 5 ปีตามพระราชบัญญัติการบัญชี พ.ศ. 2543 และเก็บเอกสารภาษีตามระยะเวลาที่ประมวลรัษฎากรกำหนด สัญญาแพทย์และ audit trail ให้เป็นไปตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล แต่ต้องไม่สั้นกว่าระยะเวลาเก็บของรายการจ่ายที่เกี่ยวข้อง การเข้าถึงจำกัดเฉพาะผู้มีสิทธิ์ด้านการเงินและฝ่ายบริหารงานแพทย์ เนื่องจากบันทึกเหล่านี้มีข้อมูลส่วนบุคคลของแพทย์ (BO-PDPA-001)

## 7. KPIs and Monitoring / ตัวชี้วัดและการติดตาม

### 7.1 Key performance indicators / ตัวชี้วัดหลัก

The targets below are Hospital policy targets. The Tax Manager and the AP Manager report them to the CFO every month; a missed target is reported with its cause and corrective action.

| KPI / ตัวชี้วัด | Target / เป้าหมาย | Frequency / ความถี่ | Owner / ผู้รับผิดชอบ |
| --- | --- | --- | --- |
| Withholding returns filed and tax remitted on time / ยื่นแบบและนำส่งภาษีหัก ณ ที่จ่ายตรงเวลา | 100% | Monthly / รายเดือน | Tax Manager |
| Sec. 50 bis certificates issued for DF payments / ออกหนังสือรับรอง 50 ทวิ สำหรับการจ่าย DF | 100% | Monthly / รายเดือน | AP |
| Difference between DF sub-ledger and general ledger / ผลต่างบัญชีย่อย DF กับบัญชีแยกประเภท | 0 satang / 0 สตางค์ | Monthly / รายเดือน | Revenue accounting |
| Difference between WHT ledger and PND returns / ผลต่างบัญชีภาษีหัก ณ ที่จ่ายกับแบบ ภ.ง.ด. | 0 satang / 0 สตางค์ | Monthly / รายเดือน | Tax Manager |
| Active contracts with an approved classification checklist / สัญญาที่ใช้งานอยู่มีแบบตรวจสอบการจำแนกที่อนุมัติแล้ว | 100% | Quarterly / รายไตรมาส | Medical Affairs |
| Payments released from license review hold without documented approval / รายการที่ปล่อยจากการพักเพื่อทบทวนใบอนุญาตโดยไม่มีบันทึกอนุมัติ | 0 | Monthly / รายเดือน | AP |

เป้าหมายตามตารางเป็นเป้าหมายตามนโยบายโรงพยาบาล ผู้จัดการฝ่ายภาษีและผู้จัดการ AP รายงานต่อ CFO ทุกเดือน หากไม่บรรลุเป้าหมายข้อใด ให้รายงานพร้อมสาเหตุและการแก้ไข

### 7.2 Monitoring and review / การติดตามและทบทวน

Before each payment run, AP reviews the exception report: lines on license review hold, `HELD_INSURANCE` balances older than 90 days, reversals netted against the run and manual adjustments. Monthly, the Tax Manager signs the reconciliation of WHT payable to the returns, and revenue accounting reconciles DF payable to the sub-ledger. Quarterly, Internal Audit recomputes a sample of DF lines from billed amount to net payment and checks that the classification checklist matches the signed contract. Physicians raise DF disputes within 30 days of the statement (Hospital policy); Medical Affairs answers with billing-line evidence from the ERP, and the clinical record is never opened in the ERP.

ก่อนแต่ละรอบการจ่าย AP ทบทวนรายงานข้อยกเว้น ได้แก่ รายการที่พักเพื่อทบทวนใบอนุญาต ยอด `HELD_INSURANCE` ที่ค้างเกิน 90 วัน รายการกลับรายการที่หักกลบในรอบ และรายการปรับปรุงด้วยมือ รายเดือน ผู้จัดการฝ่ายภาษีลงนามการกระทบยอดภาษีหัก ณ ที่จ่ายค้างนำส่งกับแบบที่ยื่น และงานบัญชีรายได้กระทบยอดค่าแพทย์ค้างจ่ายกับบัญชีย่อย รายไตรมาส ฝ่ายตรวจสอบภายในสุ่มคำนวณรายการ DF ซ้ำตั้งแต่ยอดเรียกเก็บจนถึงยอดจ่ายสุทธิ และตรวจว่าแบบตรวจสอบการจำแนกตรงกับสัญญาที่ลงนาม แพทย์โต้แย้งยอด DF ได้ภายใน 30 วันนับจากวันที่ในใบแจ้งยอด (นโยบายโรงพยาบาล) โดยฝ่ายบริหารงานแพทย์ชี้แจงด้วยหลักฐานรายการเรียกเก็บจาก ERP และไม่เปิดเวชระเบียนใน ERP

## 8. Worked Examples / ตัวอย่างการคำนวณ

### 8.1 Standard Section 40(6) payment / การจ่าย DF ตามมาตรา 40(6) กรณีปกติ

A Section 40(6) doctor fee where the Hospital pays the physician's share and withholds tax at the 3% withholding tax rate. DF billed THB 100,000.00 (10,000,000 satang); physician share 7,000 bps = THB 70,000.00 (7,000,000 satang); WHT 3% = THB 2,100.00 (210,000 satang); net payment THB 67,900.00 (6,790,000 satang).

```
share = 10,000,000 × 7,000 div 10,000 = 7,000,000
wht   = 7,000,000 × 3 div 100 = 210,000
net   = 7,000,000 − 210,000 = 6,790,000
```

ค่าแพทย์ตามมาตรา 40(6) ซึ่งโรงพยาบาลเป็นผู้จ่ายส่วนแบ่งของแพทย์และหักภาษี ณ ที่จ่ายในอัตราร้อยละ 3 โดย DF ที่เรียกเก็บ 100,000.00 บาท (10,000,000 สตางค์) ส่วนแบ่งแพทย์ 7,000 bps = 70,000.00 บาท (7,000,000 สตางค์) ภาษีหัก ณ ที่จ่ายร้อยละ 3 = 2,100.00 บาท (210,000 สตางค์) ยอดจ่ายสุทธิ 67,900.00 บาท (6,790,000 สตางค์)

### 8.2 Half-up rounding / การปัดเศษแบบ half-up

DF billed THB 45,678.90 (4,567,890 satang); share 6,500 bps = 4,567,890 × 6,500 ÷ 10,000 = 2,969,128.5 → half-up 2,969,129 satang (THB 29,691.29); WHT 3% = 89,073.87 → 89,074 satang (THB 890.74); net 2,880,055 satang (THB 28,800.55).

```
share = (2 × 4,567,890 × 6,500 + 10,000) div 20,000 = 59,382,580,000 div 20,000 = 2,969,129
wht   = (2 × 2,969,129 × 3 + 100) div 200 = 17,814,874 div 200 = 89,074
net   = 2,969,129 − 89,074 = 2,880,055
```

DF ที่เรียกเก็บ 45,678.90 บาท (4,567,890 สตางค์) ส่วนแบ่ง 6,500 bps = 4,567,890 × 6,500 ÷ 10,000 = 2,969,128.5 ปัดแบบ half-up เป็น 2,969,129 สตางค์ (29,691.29 บาท) ภาษีหัก ณ ที่จ่ายร้อยละ 3 = 89,073.87 ปัดเป็น 89,074 สตางค์ (890.74 บาท) ยอดสุทธิ 2,880,055 สตางค์ (28,800.55 บาท) การปัดเศษทำสองครั้งแยกกัน คือที่ส่วนแบ่งและที่ภาษี โดยภาษีคำนวณจากส่วนแบ่งที่ปัดแล้ว

### 8.3 Insurance hold / การพักจ่ายรอเก็บเงินจากบริษัทประกัน

Of the THB 70,000.00 share in 8.1, THB 40,000.00 relates to insurer invoices not yet collected: `HELD_INSURANCE` 4,000,000 satang and `PAYABLE` THB 30,000.00 (3,000,000 satang). WHT is withheld at payment: 3% × 30,000.00 = THB 900.00 (90,000 satang); net paid now THB 29,100.00 (2,910,000 satang). When the insurer later pays in full, the held THB 40,000.00 is released and paid with WHT of THB 1,200.00 (120,000 satang), net THB 38,800.00 (3,880,000 satang).

```
now  : payable = 7,000,000 − 4,000,000 = 3,000,000; wht = 3,000,000 × 3 div 100 = 90,000; net = 2,910,000
later: wht = 4,000,000 × 3 div 100 = 120,000; net = 4,000,000 − 120,000 = 3,880,000
check: wht 90,000 + 120,000 = 210,000; net 2,910,000 + 3,880,000 = 6,790,000 (same totals as 8.1)
```

จากส่วนแบ่ง 70,000.00 บาทในข้อ 8.1 มี 40,000.00 บาทที่เกี่ยวกับใบแจ้งหนี้บริษัทประกันซึ่งยังเก็บเงินไม่ได้ จึงเป็น `HELD_INSURANCE` 4,000,000 สตางค์ และ `PAYABLE` 30,000.00 บาท (3,000,000 สตางค์) ภาษีหัก ณ เวลาที่จ่าย คือร้อยละ 3 × 30,000.00 = 900.00 บาท (90,000 สตางค์) ยอดจ่ายสุทธิในรอบนี้ 29,100.00 บาท (2,910,000 สตางค์) เมื่อบริษัทประกันชำระเต็มจำนวนในภายหลัง ระบบปล่อยยอดที่พักไว้ 40,000.00 บาท และจ่ายโดยหักภาษี 1,200.00 บาท (120,000 สตางค์) ยอดสุทธิ 38,800.00 บาท (3,880,000 สตางค์)

### 8.4 Guaranteed minimum top-up / เงินส่วนเพิ่มตามการประกันรายได้ขั้นต่ำ

Guarantee THB 150,000.00 per month (15,000,000 satang); earned share THB 132,500.00 (13,250,000 satang); top-up THB 17,500.00 (1,750,000 satang). The top-up is the difference paid by the Hospital and is taxed per the contract's classification. In a month where the earned share equals or exceeds the guarantee, the top-up is 0.

```
top_up = max(0, 15,000,000 − 13,250,000) = 1,750,000
```

ยอดประกันรายได้ 150,000.00 บาทต่อเดือน (15,000,000 สตางค์) ส่วนแบ่งที่แพทย์ได้รับ 132,500.00 บาท (13,250,000 สตางค์) เงินส่วนเพิ่มจึงเท่ากับ 17,500.00 บาท (1,750,000 สตางค์) เงินส่วนเพิ่มคือผลต่างที่โรงพยาบาลเป็นผู้จ่าย และเสียภาษีตามประเภทเงินได้ของสัญญา เดือนใดที่ส่วนแบ่งเท่ากับหรือสูงกว่ายอดประกัน เงินส่วนเพิ่มเท่ากับ 0

### 8.5 Journal entries under the agent model / รายการบัญชีตามรูปแบบตัวแทน

Journal sketch for 8.1 under the agent model. On billing: Dr. Cash/AR 100,000.00; Cr. DF payable 70,000.00; Cr. Facility-fee revenue 30,000.00. On payment: Dr. DF payable 70,000.00; Cr. WHT payable (PND.3) 2,100.00; Cr. Bank 67,900.00. VAT on the facility-use fee, where the Tax Manager confirms tax code `VAT7` for the contract, follows BO-TAX-001 and is not shown in this sketch.

```
Billing : Dr. Cash/AR                 100,000.00
              Cr. DF payable                        70,000.00
              Cr. Facility-fee revenue              30,000.00
Payment : Dr. DF payable               70,000.00
              Cr. WHT payable (PND.3)                2,100.00
              Cr. Bank                              67,900.00
```

ตัวอย่างรายการบัญชีของข้อ 8.1 ตามรูปแบบตัวแทน เมื่อเรียกเก็บ: เดบิต เงินสดหรือลูกหนี้ 100,000.00 บาท เครดิต ค่าแพทย์ค้างจ่าย 70,000.00 บาท และเครดิต รายได้ค่าใช้สถานที่ 30,000.00 บาท เมื่อจ่ายเงิน: เดบิต ค่าแพทย์ค้างจ่าย 70,000.00 บาท เครดิต ภาษีหัก ณ ที่จ่ายค้างนำส่ง (ภ.ง.ด.3) 2,100.00 บาท และเครดิต ธนาคาร 67,900.00 บาท ส่วนภาษีมูลค่าเพิ่มของค่าใช้สถานที่ กรณีผู้จัดการฝ่ายภาษียืนยันรหัสภาษี `VAT7` สำหรับสัญญานั้น ให้เป็นไปตาม BO-TAX-001 และไม่ได้แสดงในตัวอย่างนี้

## 9. References / เอกสารอ้างอิง

- Revenue Code — Sec. 40(1), 40(2), 40(6), 50(1) and 50 bis.
- Revenue Department Order Tor Por 4/2528; Royal Decree No. 11; Revenue Department practice guidance on physicians' income (the current text is held by the Tax Manager).
- TFRS 15 — principal versus agent; Accounting Act B.E. 2543 — retention of accounting documents.
- Sibling documents: BO-GOV-001 (scope, Non-SaMD, Zero-PAN), BO-TAX-001 (VAT on facility-use fees), BO-SQE-001 (license expiry and review hold), BO-GHA-001 (payer collection and write-off authority), BO-PDPA-001 (physicians' personal data, Zero-PHI).

- ประมวลรัษฎากร — มาตรา 40(1) 40(2) 40(6) 50(1) และ 50 ทวิ
- คำสั่งกรมสรรพากรที่ ท.ป.4/2528 พระราชกฤษฎีกา (ฉบับที่ 11) และแนวปฏิบัติของกรมสรรพากรเกี่ยวกับเงินได้ของแพทย์ (ฉบับปัจจุบันเก็บไว้ที่ผู้จัดการฝ่ายภาษี)
- TFRS 15 — ตัวการและตัวแทน และพระราชบัญญัติการบัญชี พ.ศ. 2543 — การเก็บรักษาเอกสารทางบัญชี
- เอกสารที่เกี่ยวข้อง: BO-GOV-001 (ขอบเขต Non-SaMD Zero-PAN), BO-TAX-001 (ภาษีมูลค่าเพิ่มของค่าใช้สถานที่), BO-SQE-001 (การหมดอายุของใบอนุญาตและการพักจ่ายเพื่อทบทวน), BO-GHA-001 (การเก็บเงินจากผู้จ่ายเงินและอำนาจตัดหนี้สูญ), BO-PDPA-001 (ข้อมูลส่วนบุคคลของแพทย์และ Zero-PHI)

## 10. Revision History / ประวัติการแก้ไข

| Version / ฉบับที่ | Date / วันที่ | Description / รายละเอียด | Author / ผู้จัดทำ |
| --- | --- | --- | --- |
| 1.0 | 2026-12-02 | Initial draft template | Document Control |
