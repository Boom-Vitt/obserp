---
id: BO-SQE-001
title: Professional License and Credential Expiry Tracking
title_th: การติดตามวันหมดอายุใบอนุญาตประกอบวิชาชีพและเอกสารรับรองคุณสมบัติบุคลากร
standards: JCI 8th Ed. SQE (credentials, primary source verification); HA 5th Ed. I-5 and II-2; professional council acts
version: 1.0
effective: 2027-01-01
owner: Human Resources with Medical Affairs (Credentials Committee office) / ฝ่ายทรัพยากรบุคคล ร่วมกับฝ่ายการแพทย์ (สำนักงานคณะกรรมการ Credentials)
status: DRAFT-TEMPLATE
keywords: professional license, ใบอนุญาตประกอบวิชาชีพ, ใบประกอบวิชาชีพ, license expiry, ใบอนุญาตหมดอายุ, credential, credentialing, primary source verification, PSV, ตรวจสอบจากแหล่งต้นทาง, แพทยสภา, สภาการพยาบาล, สภาเภสัชกรรม, ทันตแพทยสภา, CNEU, reappointment, ต่ออายุใบอนุญาต, RENEWAL_PENDING, EXPIRED, locum, แพทย์ part-time, BLS, ACLS, work permit, ใบอนุญาตทำงาน, DF hold, rostering, ตารางเวร, ใบอนุญาตสถานพยาบาล
---

# BO-SQE-001 — Professional License and Credential Expiry Tracking / การติดตามวันหมดอายุใบอนุญาตประกอบวิชาชีพและเอกสารรับรองคุณสมบัติบุคลากร

## 1. Purpose / วัตถุประสงค์

This SOP defines how the Hospital records, verifies and tracks the expiry of professional licenses and other credentials in the ERP (obserp), so that no one practises at the Hospital without a valid license verified from the primary source. The ERP keeps the credential master record, sends alerts before expiry and applies the back-office consequences of an expired license: removal from the eligible list exported to rostering, a block on new DF contract activation and a review hold on DF. It supports the credential verification and reappointment expectations of the JCI 8th Ed. SQE chapter and HA Standards 5th Ed. Parts I-5 and II-2. Alert days, grace limits and percentages are Hospital policy targets unless a law or council rule is named.

เอกสารฉบับนี้กำหนดวิธีบันทึก ตรวจสอบ และติดตามวันหมดอายุของใบอนุญาตประกอบวิชาชีพและเอกสารรับรองคุณสมบัติอื่นในระบบ ERP (obserp) เพื่อไม่ให้มีผู้ใดปฏิบัติงานวิชาชีพในโรงพยาบาลโดยไม่มีใบอนุญาตที่ยังมีผลและผ่านการตรวจสอบจากแหล่งต้นทาง ระบบ ERP ทำหน้าที่เก็บทะเบียนคุณสมบัติบุคลากร แจ้งเตือนล่วงหน้าก่อนหมดอายุ และดำเนินการด้านงานหลังบ้านเมื่อใบอนุญาตหมดอายุ ได้แก่ การนำชื่อออกจากรายชื่อผู้มีสิทธิ์ปฏิบัติงานที่ส่งให้ระบบจัดตารางเวร การระงับการเปิดใช้สัญญา DF ใหม่ และการพักจ่าย DF เพื่อทบทวน เอกสารนี้รองรับข้อกำหนดด้านการตรวจสอบคุณสมบัติและการแต่งตั้งซ้ำตามมาตรฐาน JCI ฉบับที่ 8 หมวด SQE และมาตรฐาน HA ฉบับที่ 5 ตอนที่ I-5 และ II-2 จำนวนวันแจ้งเตือน ระยะผ่อนผัน และร้อยละในเอกสารเป็นเป้าหมายตามนโยบายโรงพยาบาล เว้นแต่จะอ้างถึงกฎหมายหรือข้อบังคับของสภาวิชาชีพโดยตรง

## 2. Scope / ขอบเขต

This SOP applies to everyone who needs a license or certificate to work at the Hospital: physicians, dentists, nurses and midwives, pharmacists, medical technologists, physical therapists and other licensed or certified staff, whether full-time, part-time, locum, visiting or outsourced. It also covers the Hospital's own licenses under the Sanatorium Act B.E. 2541 and other expiring items such as BLS/ACLS certificates, work permits and visas, and professional indemnity cover.

Out of scope: the granting, limiting or withdrawal of clinical privileges, competence assessment and clinical performance review. These are decided by the Medical Director and the Credentials Committee and recorded in the credentialing system / HIS. The ERP holds no patient data and records only the back-office consequence (see BO-GOV-001). Recruitment and payroll follow their own HR procedures.

เอกสารนี้ใช้กับบุคลากรทุกคนที่ต้องมีใบอนุญาตหรือใบรับรองในการปฏิบัติงานที่โรงพยาบาล ได้แก่ แพทย์ ทันตแพทย์ พยาบาลและผดุงครรภ์ เภสัชกร นักเทคนิคการแพทย์ นักกายภาพบำบัด และบุคลากรอื่นที่ต้องมีใบอนุญาตหรือใบรับรอง ทั้งที่เป็นพนักงานประจำ part-time แพทย์เวร (locum) แพทย์ที่ปรึกษา และบุคลากรจากผู้ให้บริการภายนอก รวมถึงใบอนุญาตของโรงพยาบาลเองตามพระราชบัญญัติสถานพยาบาล พ.ศ. 2541 และเอกสารที่มีวันหมดอายุอื่น เช่น ใบรับรอง BLS/ACLS ใบอนุญาตทำงานและวีซ่า และประกันความรับผิดทางวิชาชีพ

นอกขอบเขต: การให้ การจำกัด หรือการเพิกถอนสิทธิการทำเวชปฏิบัติ (clinical privileges) การประเมินสมรรถนะ และการทบทวนผลการปฏิบัติงานทางคลินิก เป็นอำนาจของผู้อำนวยการแพทย์และคณะกรรมการ Credentials และบันทึกในระบบ credentialing / HIS ระบบ ERP ไม่เก็บข้อมูลผู้ป่วย และบันทึกเฉพาะผลที่เกิดกับงานหลังบ้าน (ดู BO-GOV-001) ส่วนการสรรหาและการจ่ายเงินเดือนให้ปฏิบัติตามระเบียบของฝ่ายทรัพยากรบุคคล

## 3. Definitions / คำจำกัดความ

| Term / คำศัพท์ | Definition | คำจำกัดความ |
|---|---|---|
| Credential / เอกสารรับรองคุณสมบัติ | A license, certificate or permit that a person must hold to perform a role | ใบอนุญาต ใบรับรอง หรือเอกสารอนุญาตที่บุคลากรต้องมีเพื่อปฏิบัติงานในตำแหน่งนั้น |
| PSV | Primary source verification: confirmation obtained directly from the body that issued the credential | การตรวจสอบจากแหล่งต้นทาง คือการยืนยันข้อมูลโดยตรงกับหน่วยงานผู้ออกเอกสาร |
| Reappointment / การแต่งตั้งซ้ำ | Periodic review and renewal of a medical staff appointment, at least every 3 years | การทบทวนและต่ออายุการแต่งตั้งแพทย์ตามรอบ อย่างน้อยทุก 3 ปี |
| `ACTIVE` | Verified from the primary source and not expired | ผ่าน PSV แล้วและยังไม่หมดอายุ |
| `RENEWAL_PENDING` | Renewal submitted, council receipt on file, grace limit approved by the Director | ยื่นต่ออายุแล้ว มีหลักฐานการยื่นจากสภาวิชาชีพ และผู้อำนวยการอนุมัติระยะผ่อนผัน |
| `EXPIRED` | Validity has ended; the ERP controls in 5.5 apply | สิ้นอายุแล้ว และระบบใช้การควบคุมตามข้อ 5.5 |
| Eligible list / รายชื่อผู้มีสิทธิ์ปฏิบัติงาน | ERP export of staff holding a valid credential, used by rostering | รายชื่อบุคลากรที่มีเอกสารยังมีผล ซึ่ง ERP ส่งออกให้ระบบจัดตารางเวร |
| DF | Doctor fee, accounted for under BO-TAX-002 | ค่าตอบแทนแพทย์ ซึ่งบันทึกบัญชีตาม BO-TAX-002 |

## 4. Roles and Responsibilities / บทบาทและหน้าที่

| Role / บทบาท | Responsibilities | หน้าที่ |
|---|---|---|
| HR Credentials Officer / เจ้าหน้าที่ทะเบียนใบอนุญาต ฝ่ายทรัพยากรบุคคล | Maintains credential records, performs PSV, follows up alerts, issues the monthly report | ดูแลทะเบียนคุณสมบัติ ทำ PSV ติดตามการแจ้งเตือน และจัดทำรายงานประจำเดือน |
| Medical Affairs, Credentials Committee office / ฝ่ายการแพทย์ สำนักงานคณะกรรมการ Credentials | Compiles appointment and reappointment files of medical staff; records committee decisions in the credentialing system | จัดทำแฟ้มแต่งตั้งและแต่งตั้งซ้ำของแพทย์ และบันทึกมติคณะกรรมการในระบบ credentialing |
| Medical Director, Nursing Director / ผู้อำนวยการแพทย์ ผู้อำนวยการฝ่ายการพยาบาล | Receive escalations; decide grace limits and privileges for their staff | รับเรื่องที่ยกระดับ และตัดสินใจเรื่องระยะผ่อนผันและสิทธิการปฏิบัติงานของบุคลากรในสังกัด |
| Department head, line manager / หัวหน้าหน่วยงาน ผู้บังคับบัญชา | Act on alerts, plan roster cover, keep staff with an `EXPIRED` credential off duty | ดำเนินการตามการแจ้งเตือน วางแผนกำลังคนทดแทน และไม่จัดเวรให้ผู้ที่เอกสารมีสถานะ `EXPIRED` |
| Employee / บุคลากร | Renews on time; gives HR the council receipt and the renewed license details | ต่ออายุให้ทันกำหนด และส่งหลักฐานการยื่นและรายละเอียดใบอนุญาตฉบับใหม่ให้ฝ่ายทรัพยากรบุคคล |
| Tax Manager, Accounts Payable / ผู้จัดการภาษี งานเจ้าหนี้การค้า | Apply and release the DF review hold (BO-TAX-002) | พักจ่ายและปล่อยจ่าย DF ที่อยู่ระหว่างทบทวน (BO-TAX-002) |
| DPO, IT Security / เจ้าหน้าที่คุ้มครองข้อมูลส่วนบุคคล ฝ่ายความปลอดภัยสารสนเทศ | Restricted HR role, access reviews and account offboarding (BO-PDPA-001) | กำกับสิทธิ์ HR แบบจำกัด ทบทวนสิทธิ์การเข้าถึง และการปิดบัญชีผู้ใช้เมื่อพ้นสภาพ (BO-PDPA-001) |

## 5. Procedure / ขั้นตอนปฏิบัติ

### 5.1 Credential Master Record / ทะเบียนคุณสมบัติบุคลากร

HR keeps one record per credential in the ERP; a person may hold several (license, specialty certificate, BLS/ACLS card, work permit). A person cannot be confirmed as started, placed on the eligible list or given an active DF contract until the required records are `ACTIVE`.

Each record holds the staff ID, profession and position; credential type; license or certificate number; issuing council or authority; issue date; expiry date, or a no-fixed-expiry flag with the next re-verification date; council status; PSV date, verifier and evidence document reference; and the credential status (`ACTIVE`, `RENEWAL_PENDING`, `EXPIRED`). The name on the license must match the HR record; a difference, for example after a change of name, is resolved against the council's record before the credential is set to `ACTIVE`.

ฝ่ายทรัพยากรบุคคลบันทึกเอกสารรับรองคุณสมบัติหนึ่งรายการต่อหนึ่งเอกสารใน ERP โดยบุคลากรหนึ่งคนอาจมีหลายรายการ (ใบอนุญาต วุฒิบัตรเฉพาะทาง บัตร BLS/ACLS ใบอนุญาตทำงาน) ระบบจะยังไม่ยืนยันวันเริ่มงาน ไม่ใส่ชื่อในรายชื่อผู้มีสิทธิ์ปฏิบัติงาน และไม่เปิดใช้สัญญา DF จนกว่ารายการที่จำเป็นจะมีสถานะ `ACTIVE`

แต่ละรายการประกอบด้วย รหัสพนักงาน วิชาชีพและตำแหน่ง ประเภทเอกสาร เลขที่ใบอนุญาตหรือใบรับรอง สภาวิชาชีพหรือหน่วยงานผู้ออก วันที่ออก วันหมดอายุ หรือระบุว่าไม่มีวันหมดอายุพร้อมวันตรวจสอบซ้ำครั้งถัดไป สถานะตามทะเบียนสภา วันที่ทำ PSV ผู้ตรวจสอบ และเลขอ้างอิงเอกสารหลักฐาน รวมถึงสถานะของรายการ (`ACTIVE`, `RENEWAL_PENDING`, `EXPIRED`) ทั้งนี้ ชื่อในใบอนุญาตต้องตรงกับทะเบียนของฝ่ายทรัพยากรบุคคล หากไม่ตรง เช่น มีการเปลี่ยนชื่อ ต้องตรวจสอบกับทะเบียนของสภาวิชาชีพให้เรียบร้อยก่อนปรับสถานะเป็น `ACTIVE`

### 5.2 Primary Source Verification / การตรวจสอบจากแหล่งต้นทาง (PSV)

Primary source verification (PSV) of a license or other credential is completed at hire, at every renewal and at every reappointment, before the event takes effect.

1. HR verifies the license directly with the primary source, meaning the council that issued it, through the council's online registry or a written confirmation from the council. A photocopy of the license supplied by the employee alone does not count as primary source verification.
2. An HR Credentials Officer, never the credential holder, records the verification date, the verifier and an evidence document reference (registry printout or council letter) held in the restricted HR document store of the ERP.
3. A mismatch in name, number, status or expiry date is escalated on the same day to the Medical Director or Nursing Director, and the record stays unverified.
4. Qualifications issued abroad are verified with the issuing institution or authority; HR records each follow-up, and the Director decides whether the start date moves.

การตรวจสอบใบอนุญาตและเอกสารรับรองคุณสมบัติจากแหล่งต้นทาง (primary source verification — PSV) ต้องทำให้เสร็จเมื่อรับเข้าทำงาน ทุกครั้งที่ต่ออายุ และทุกครั้งที่แต่งตั้งซ้ำ ก่อนที่เหตุการณ์นั้นจะมีผล

1. ฝ่ายทรัพยากรบุคคลตรวจสอบใบอนุญาตกับแหล่งต้นทางโดยตรง คือสภาวิชาชีพผู้ออกใบอนุญาต ผ่านระบบตรวจสอบทะเบียนออนไลน์ของสภาหรือหนังสือยืนยันจากสภา สำเนาใบอนุญาตที่บุคลากรนำมาแสดงเพียงอย่างเดียวไม่ถือเป็นการตรวจสอบจากแหล่งต้นทาง
2. เจ้าหน้าที่ทะเบียนใบอนุญาตของฝ่ายทรัพยากรบุคคล ซึ่งต้องไม่ใช่เจ้าของเอกสารเอง บันทึกวันที่ตรวจสอบ ผู้ตรวจสอบ และเลขอ้างอิงเอกสารหลักฐาน (ผลพิมพ์จากทะเบียนสภาหรือหนังสือจากสภา) โดยเก็บไว้ในคลังเอกสาร HR แบบจำกัดสิทธิ์ของ ERP
3. หากชื่อ เลขที่ สถานะ หรือวันหมดอายุไม่ตรงกัน ให้รายงานผู้อำนวยการแพทย์หรือผู้อำนวยการฝ่ายการพยาบาลภายในวันเดียวกัน และคงสถานะรายการว่ายังไม่ผ่านการตรวจสอบ
4. คุณวุฒิที่ออกในต่างประเทศให้ตรวจสอบกับสถาบันหรือหน่วยงานผู้ออก ฝ่ายทรัพยากรบุคคลบันทึกการติดตามทุกครั้ง และผู้อำนวยการเป็นผู้ตัดสินใจว่าจะเลื่อนวันเริ่มงานหรือไม่

### 5.3 License Types and Validity / ประเภทใบอนุญาตและอายุ

The ERP tracks each license by the rule of its issuing council (table below). The expiry date recorded is always the one shown by the issuing council's primary source, never a date calculated by HR. Where the primary source shows no expiry date, the license is tracked by status and re-verification date in the same way as for physicians (5.7).

ระบบ ERP ติดตามใบอนุญาตแต่ละประเภทตามหลักเกณฑ์ของสภาวิชาชีพผู้ออก (ตามตารางด้านล่าง) วันหมดอายุที่บันทึกต้องเป็นวันที่แสดงในแหล่งต้นทางของสภาวิชาชีพเสมอ ไม่ใช่วันที่ฝ่ายทรัพยากรบุคคลคำนวณเอง หากแหล่งต้นทางไม่ระบุวันหมดอายุ ให้ติดตามด้วยสถานะและวันตรวจสอบซ้ำเช่นเดียวกับแพทย์ (ข้อ 5.7)

| Profession / วิชาชีพ | Issuing council / สภาวิชาชีพ | Validity tracked / อายุที่ติดตาม |
|---|---|---|
| Physician / แพทย์ | Medical Council / แพทยสภา | Generally no fixed expiry; status re-verified at appointment and each reappointment / โดยทั่วไปไม่กำหนดวันหมดอายุ ตรวจสอบสถานะเมื่อแต่งตั้งและทุกครั้งที่แต่งตั้งซ้ำ |
| Nurse and midwife / พยาบาลและผดุงครรภ์ | Thailand Nursing and Midwifery Council / สภาการพยาบาล | 5 years; renewal requires 50 CNEU per 5 years / 5 ปี การต่ออายุต้องมีหน่วยคะแนนการศึกษาต่อเนื่อง 50 CNEU ต่อ 5 ปี |
| Pharmacist / เภสัชกร | Pharmacy Council / สภาเภสัชกรรม | Typically 5 years, with continuing education / โดยทั่วไป 5 ปี และต้องมีการศึกษาต่อเนื่อง |
| Dentist / ทันตแพทย์ | Dental Council / ทันตแพทยสภา | Typically 5 years for newer licenses / โดยทั่วไป 5 ปีสำหรับใบอนุญาตรุ่นใหม่ |
| Medical technologist / นักเทคนิคการแพทย์ | Medical Technology Council / สภาเทคนิคการแพทย์ | Typically 5 years, with continuing education / โดยทั่วไป 5 ปี และต้องมีการศึกษาต่อเนื่อง |
| Physical therapist / นักกายภาพบำบัด | Physical Therapy Council / สภากายภาพบำบัด | Typically 5 years, with continuing education / โดยทั่วไป 5 ปี และต้องมีการศึกษาต่อเนื่อง |

### 5.4 Alert Schedule and Escalation / กำหนดการแจ้งเตือนและการยกระดับ

The ERP sends alerts 180, 90, 60, 30 and 7 days before the expiry date (Hospital policy), counted in calendar days back from the expiry date (8.1). Each alert is an ERP task plus an opaque e-mail deep link that shows no license number (BO-PDPA-001). Alerts stop once the renewed license has been verified by PSV and the new expiry date is recorded. At 30 days the alert is escalated to the department head and the Medical or Nursing Director.

ระบบ ERP แจ้งเตือนล่วงหน้า 180, 90, 60, 30 และ 7 วันก่อนวันหมดอายุ (นโยบายโรงพยาบาล) โดยนับย้อนหลังเป็นวันตามปฏิทินจากวันหมดอายุ (ข้อ 8.1) การแจ้งเตือนแต่ละครั้งเป็นงานใน ERP พร้อมอีเมลแบบลิงก์ที่ไม่แสดงเลขที่ใบอนุญาต (BO-PDPA-001) และจะหยุดเมื่อใบอนุญาตฉบับต่ออายุผ่าน PSV และบันทึกวันหมดอายุใหม่แล้ว เมื่อเหลือ 30 วัน ระบบยกระดับการแจ้งเตือนถึงหัวหน้าหน่วยงานและผู้อำนวยการแพทย์หรือผู้อำนวยการฝ่ายการพยาบาล

| Days before expiry / วันก่อนหมดอายุ | Recipients / ผู้รับ | Expected action / สิ่งที่ต้องดำเนินการ |
|---|---|---|
| 180 | Employee, line manager, HR / บุคลากร ผู้บังคับบัญชา ฝ่ายทรัพยากรบุคคล | Plan the renewal and check continuing-education credits / วางแผนต่ออายุและตรวจสอบหน่วยคะแนนการศึกษาต่อเนื่อง |
| 90 | Same as at 180 days / เช่นเดียวกับที่ 180 วัน | Submit the renewal application to the council / ยื่นคำขอต่ออายุต่อสภาวิชาชีพ |
| 60 | Same as at 180 days / เช่นเดียวกับที่ 180 วัน | HR checks the council receipt / ฝ่ายทรัพยากรบุคคลตรวจหลักฐานการยื่นจากสภา |
| 30 | Above plus department head and Medical or Nursing Director / กลุ่มข้างต้น และหัวหน้าหน่วยงาน ผู้อำนวยการแพทย์หรือผู้อำนวยการฝ่ายการพยาบาล | Roster contingency; Director reviews any `RENEWAL_PENDING` request / เตรียมแผนกำลังคนทดแทน และผู้อำนวยการพิจารณาคำขอ `RENEWAL_PENDING` |
| 7 | Same as at 30 days / เช่นเดียวกับที่ 30 วัน | Final warning; roster cover confirmed / แจ้งเตือนครั้งสุดท้าย และยืนยันผู้ปฏิบัติงานทดแทน |

### 5.5 License Expiry and the EXPIRED Status / ใบอนุญาตหมดอายุและสถานะ EXPIRED

When a license or other credential reaches its expiry date with no verified renewal on record, the ERP sets its status to `EXPIRED` on that day and applies these controls automatically.

- The person is removed from the eligible list exported to rostering.
- Activation of a new DF contract for the person is blocked.
- DF is not paid for services that a physician or dentist performed after the license expired until the case is reviewed: unpaid DF for services dated after the expiry date is put on review hold (BO-TAX-002).
- HR, the department head and the Medical or Nursing Director are notified by ERP task.

The ERP does not decide clinical privileges. The Medical Director and the Credentials Committee decide on privileges, and that decision is recorded in the credentialing system / HIS. A license that expired without renewal stays `EXPIRED`: the status returns to `ACTIVE` only after HR completes PSV of the renewed license, and release of DF on hold follows BO-TAX-002. Any shift worked on an expired license is reported to the Quality Department as an incident.

เมื่อใบอนุญาตหรือเอกสารรับรองคุณสมบัติถึงวันหมดอายุ และยังไม่มีการต่ออายุที่ผ่านการตรวจสอบ ระบบ ERP ปรับสถานะรายการเป็น `EXPIRED` ในวันนั้น และดำเนินการควบคุมต่อไปนี้โดยอัตโนมัติ

- นำชื่อออกจากรายชื่อผู้มีสิทธิ์ปฏิบัติงานที่ส่งออกให้ระบบจัดตารางเวร
- ระงับการเปิดใช้สัญญา DF ฉบับใหม่ของบุคคลนั้น
- ไม่จ่าย DF สำหรับบริการที่แพทย์หรือทันตแพทย์ให้หลังใบอนุญาตหมดอายุจนกว่าจะทบทวนเสร็จ โดย DF ที่ยังไม่จ่ายสำหรับบริการที่ลงวันที่หลังวันหมดอายุจะถูกพักจ่ายเพื่อทบทวน (BO-TAX-002)
- แจ้งฝ่ายทรัพยากรบุคคล หัวหน้าหน่วยงาน และผู้อำนวยการแพทย์หรือผู้อำนวยการฝ่ายการพยาบาลผ่านงานใน ERP

ระบบ ERP ไม่ได้เป็นผู้ตัดสินสิทธิการทำเวชปฏิบัติ ผู้อำนวยการแพทย์และคณะกรรมการ Credentials เป็นผู้ตัดสินใจ และบันทึกผลในระบบ credentialing / HIS ใบอนุญาตที่หมดอายุโดยไม่ได้ต่ออายุจะคงสถานะ `EXPIRED` โดยสถานะจะกลับเป็น `ACTIVE` ได้ต่อเมื่อฝ่ายทรัพยากรบุคคลทำ PSV ของใบอนุญาตฉบับต่ออายุเสร็จแล้วเท่านั้น ส่วนการปล่อยจ่าย DF ที่พักไว้ให้เป็นไปตาม BO-TAX-002 หากพบการปฏิบัติงานในเวรใดขณะใบอนุญาตหมดอายุ ให้รายงานฝ่ายคุณภาพเป็นอุบัติการณ์

### 5.6 Renewal in Progress — RENEWAL_PENDING / ระหว่างรอผลการต่ออายุ — RENEWAL_PENDING

`RENEWAL_PENDING` covers the period in which the renewal has been submitted but the council has not yet issued the renewed license.

- The status requires the council's receipt for the renewal application as evidence, recorded by document reference; a statement from the employee is not enough.
- It is never automatic. The Medical Director or Nursing Director decides case by case and sets a grace limit with an end date, taking the issuing council's rules into account (per current regulation — verify with Medical Affairs).
- While the approved grace limit runs, the eligible list shows the person as renewal pending so that roster planners can see it.
- HR checks the council registry until the renewed license appears, then completes PSV and sets `ACTIVE` with the new expiry date.
- If the grace end date passes without PSV, the ERP sets `EXPIRED` and the controls in 5.5 apply.

สถานะ `RENEWAL_PENDING` ใช้ในช่วงที่ยื่นต่ออายุแล้ว แต่สภาวิชาชีพยังไม่ออกใบอนุญาตฉบับต่ออายุ

- ต้องมีหลักฐานการรับคำขอต่ออายุจากสภาวิชาชีพ โดยบันทึกเป็นเลขอ้างอิงเอกสาร คำยืนยันของบุคลากรเพียงอย่างเดียวไม่เพียงพอ
- สถานะนี้ไม่เกิดขึ้นโดยอัตโนมัติ ผู้อำนวยการแพทย์หรือผู้อำนวยการฝ่ายการพยาบาลพิจารณาเป็นรายกรณี และกำหนดระยะผ่อนผันพร้อมวันสิ้นสุด โดยคำนึงถึงหลักเกณฑ์ของสภาวิชาชีพผู้ออก (ตามกฎระเบียบที่ใช้บังคับในปัจจุบัน ให้ตรวจสอบกับฝ่ายการแพทย์)
- ระหว่างระยะผ่อนผันที่อนุมัติ รายชื่อผู้มีสิทธิ์ปฏิบัติงานจะแสดงว่าบุคคลนั้นอยู่ระหว่างรอผลการต่ออายุ เพื่อให้ผู้จัดตารางเวรทราบ
- ฝ่ายทรัพยากรบุคคลตรวจสอบทะเบียนของสภาจนกว่าจะปรากฏใบอนุญาตฉบับต่ออายุ จากนั้นทำ PSV และปรับสถานะเป็น `ACTIVE` พร้อมวันหมดอายุใหม่
- หากเลยวันสิ้นสุดระยะผ่อนผันโดยยังไม่มี PSV ระบบปรับสถานะเป็น `EXPIRED` และใช้การควบคุมตามข้อ 5.5

### 5.7 Physicians — Status Re-verification and Reappointment / แพทย์ — การตรวจสอบสถานะซ้ำและการแต่งตั้งซ้ำ

Medical Council licenses generally carry no fixed expiry date, so the ERP tracks the license status (active, suspended or revoked) instead of an expiry date.

- The status is re-verified with the Medical Council at appointment and at each reappointment cycle, which is no longer than 3 years. The ERP holds the next re-verification date and runs the alert schedule in 5.4 against it.
- Specialty board certificates (วุฒิบัตร / หนังสืออนุมัติ) are recorded as separate credentials and verified from the primary source.
- Medical Affairs compiles the reappointment file. The Credentials Committee's decision is recorded in the credentialing system; the ERP stores only the decision date, the next due date and a document reference.
- If the council reports a suspended or revoked status at any time, HR updates the record on the same day, the controls in 5.5 apply and the Medical Director is informed immediately.

ใบอนุญาตประกอบวิชาชีพเวชกรรมของแพทยสภาโดยทั่วไปไม่กำหนดวันหมดอายุ ระบบ ERP จึงติดตามสถานะของใบอนุญาต (ปกติ ถูกพักใช้ หรือถูกเพิกถอน) แทนวันหมดอายุ

- ตรวจสอบสถานะกับแพทยสภาเมื่อแต่งตั้ง และทุกรอบการแต่งตั้งซ้ำซึ่งต้องไม่เกิน 3 ปี โดย ERP เก็บวันตรวจสอบซ้ำครั้งถัดไป และใช้กำหนดการแจ้งเตือนตามข้อ 5.4 กับวันดังกล่าว
- วุฒิบัตรและหนังสืออนุมัติแสดงความรู้ความชำนาญเฉพาะทาง บันทึกเป็นรายการแยก และตรวจสอบจากแหล่งต้นทางเช่นกัน
- ฝ่ายการแพทย์จัดทำแฟ้มแต่งตั้งซ้ำ มติของคณะกรรมการ Credentials บันทึกในระบบ credentialing ส่วน ERP เก็บเพียงวันที่มีมติ วันครบกำหนดครั้งถัดไป และเลขอ้างอิงเอกสาร
- หากสภาแจ้งว่าใบอนุญาตถูกพักใช้หรือเพิกถอนไม่ว่าเมื่อใด ฝ่ายทรัพยากรบุคคลต้องปรับทะเบียนภายในวันเดียวกัน ระบบใช้การควบคุมตามข้อ 5.5 และแจ้งผู้อำนวยการแพทย์ทันที

### 5.8 Locum, Part-Time, Visiting and Outsourced Staff / แพทย์เวร part-time แพทย์ที่ปรึกษา และบุคลากรจากภายนอก

Locum, part-time and visiting physicians and outsourced staff are tracked in the same way as employees, and everything is complete before the first shift.

- The credential record and PSV are completed before the first shift; without them the person is not on the eligible list and a DF contract cannot be activated.
- For outsourced staff the service contract obliges the agency to supply license details, but HR performs PSV itself; the agency's copy is not PSV.
- A visiting physician's DF contract in the ERP is activated only against an `ACTIVE` credential (BO-TAX-002).
- For foreign staff, the work permit and visa are tracked as credentials with the dates shown by the issuing authority, in addition to the professional license.

แพทย์เวร (locum) แพทย์ part-time แพทย์ที่ปรึกษา และบุคลากรจากผู้ให้บริการภายนอก ต้องติดตามด้วยวิธีเดียวกับพนักงานประจำ และต้องดำเนินการให้ครบก่อนเวรแรก

- ต้องบันทึกทะเบียนคุณสมบัติและทำ PSV ให้เสร็จก่อนเวรแรก หากยังไม่ครบ จะไม่มีชื่อในรายชื่อผู้มีสิทธิ์ปฏิบัติงาน และเปิดใช้สัญญา DF ไม่ได้
- สำหรับบุคลากรจากภายนอก สัญญาบริการกำหนดให้บริษัทผู้ให้บริการส่งรายละเอียดใบอนุญาต แต่ฝ่ายทรัพยากรบุคคลต้องทำ PSV เอง สำเนาจากบริษัทไม่ถือเป็น PSV
- สัญญา DF ของแพทย์ที่ปรึกษาใน ERP เปิดใช้ได้เฉพาะเมื่อเอกสารมีสถานะ `ACTIVE` (BO-TAX-002)
- บุคลากรต่างชาติต้องติดตามใบอนุญาตทำงานและวีซ่าเป็นรายการเพิ่มเติมจากใบอนุญาตประกอบวิชาชีพ โดยใช้วันที่ตามที่หน่วยงานผู้ออกระบุ

### 5.9 Hospital Licenses and Other Expiring Items / ใบอนุญาตของโรงพยาบาลและเอกสารอื่นที่มีวันหมดอายุ

The same register and alert schedule (5.4) cover the Hospital's own licenses under the Sanatorium Act B.E. 2541 and the other items in the table. For the Hospital's licenses, alerts also go to the Hospital Director, and the date recorded is the one printed on the license.

ทะเบียนและกำหนดการแจ้งเตือนเดียวกัน (ข้อ 5.4) ใช้กับใบอนุญาตของโรงพยาบาลเองตามพระราชบัญญัติสถานพยาบาล พ.ศ. 2541 และเอกสารอื่นในตาราง สำหรับใบอนุญาตของโรงพยาบาล ให้แจ้งเตือนถึงผู้อำนวยการโรงพยาบาลด้วย และบันทึกวันหมดอายุตามที่ระบุในใบอนุญาต

| Item / รายการ | Validity / อายุ | Owner / ผู้รับผิดชอบ |
|---|---|---|
| License to operate the business / ใบอนุญาตให้ประกอบกิจการสถานพยาบาล | Valid to 31 December of the 10th year / ใช้ได้ถึงวันที่ 31 ธันวาคมของปีที่ 10 | Hospital Director's office / สำนักผู้อำนวยการโรงพยาบาล |
| License of the operator / ใบอนุญาตให้ดำเนินการสถานพยาบาล | Valid to 31 December of the 2nd year / ใช้ได้ถึงวันที่ 31 ธันวาคมของปีที่ 2 | Licensed operator and HR / ผู้ดำเนินการสถานพยาบาล และฝ่ายทรัพยากรบุคคล |
| BLS and ACLS certificates / ใบรับรอง BLS และ ACLS | 2-year cards / บัตรมีอายุ 2 ปี | Employee and line manager / บุคลากรและผู้บังคับบัญชา |
| Work permit and visa of foreign staff / ใบอนุญาตทำงานและวีซ่าของบุคลากรต่างชาติ | Per issuing authority / ตามที่หน่วยงานผู้ออกกำหนด | HR / ฝ่ายทรัพยากรบุคคล |
| Professional indemnity cover / ประกันความรับผิดทางวิชาชีพ | Period of cover shown on the policy / ตามระยะเวลาคุ้มครองในกรมธรรม์ | Medical Affairs / ฝ่ายการแพทย์ |
| Radiation-worker and other statutory certificates / ใบรับรองผู้ปฏิบัติงานทางรังสีและใบรับรองตามกฎหมายอื่น | Per issuing authority / ตามที่หน่วยงานผู้ออกกำหนด | Department head / หัวหน้าหน่วยงาน |

### 5.10 Offboarding and Workspace Account / การพ้นสภาพและบัญชี Google Workspace

When employment or a contract ends, HR enters the end date in the ERP.

- From the end date the person is removed from the eligible list, the credential records are closed to alerts but kept as history, and DF contracts are end-dated; DF already earned is settled under BO-TAX-002. Any DF on review hold stays on hold until it is released under that SOP.
- The Google Workspace account is suspended when employment ends, and the ERP disables the matching account and revokes its sessions automatically (BO-PDPA-001).
- Access to the credential records of former staff stays limited to the restricted HR role, and the records are kept per the Hospital record-retention schedule.
- If the person returns, PSV is performed again before the first shift; an earlier verification is not reused.

เมื่อสิ้นสุดการจ้างหรือสัญญา ฝ่ายทรัพยากรบุคคลบันทึกวันสิ้นสุดใน ERP

- ตั้งแต่วันสิ้นสุด ระบบนำชื่อออกจากรายชื่อผู้มีสิทธิ์ปฏิบัติงาน ปิดการแจ้งเตือนของรายการเอกสารแต่เก็บไว้เป็นประวัติ และกำหนดวันสิ้นสุดของสัญญา DF ส่วน DF ที่เกิดขึ้นแล้วให้ชำระตาม BO-TAX-002 และ DF ที่ถูกพักจ่ายเพื่อทบทวนยังคงพักไว้จนกว่าจะปล่อยจ่ายตามเอกสารดังกล่าว
- บัญชี Google Workspace ถูกระงับเมื่อสิ้นสุดการจ้าง และ ERP ปิดบัญชีผู้ใช้ที่ตรงกันพร้อมยกเลิกเซสชันทั้งหมดโดยอัตโนมัติ (BO-PDPA-001)
- การเข้าถึงทะเบียนคุณสมบัติของบุคลากรที่พ้นสภาพยังคงจำกัดเฉพาะสิทธิ์ HR แบบจำกัด และเก็บรักษาตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล
- หากบุคคลนั้นกลับมาปฏิบัติงานอีก ต้องทำ PSV ใหม่ก่อนเวรแรก ไม่นำผลการตรวจสอบครั้งก่อนมาใช้ซ้ำ

## 6. ERP Controls and Records / การควบคุมในระบบ ERP และบันทึก

### 6.1 System Controls and Audit Trail / การควบคุมในระบบและ audit trail

- The expiry date, council status and credential status can be changed only by the HR credentials role, and only with a PSV date, a verifier and an evidence document reference.
- Every change is written to the audit trail: who changed it, when, and the values before and after. A change that extends an expiry date is reviewed by a second HR user.
- A daily job computes alert dates and statuses. `RENEWAL_PENDING` cannot be set without a council receipt reference, a Director approval reference and a grace end date.
- The eligible list exported to rostering holds the staff ID, profession, credential status and valid-until date only, with no license number.
- DF contract activation and the DF payment run check the credential status; a review hold is released only under BO-TAX-002.

- วันหมดอายุ สถานะตามทะเบียนสภา และสถานะของรายการ แก้ไขได้เฉพาะผู้มีสิทธิ์ทะเบียนใบอนุญาตของฝ่ายทรัพยากรบุคคล และต้องระบุวันที่ทำ PSV ผู้ตรวจสอบ และเลขอ้างอิงเอกสารหลักฐาน
- การแก้ไขทุกครั้งถูกบันทึกใน audit trail ว่าใครแก้ไข เมื่อใด และค่าก่อน–หลังเป็นอย่างไร การแก้ไขที่ทำให้วันหมดอายุยืดออกต้องผ่านการทบทวนโดยผู้ใช้ HR คนที่สอง
- ระบบประมวลผลวันแจ้งเตือนและสถานะทุกวัน สถานะ `RENEWAL_PENDING` กำหนดไม่ได้หากไม่มีเลขอ้างอิงหลักฐานการยื่นต่อสภา เลขอ้างอิงการอนุมัติของผู้อำนวยการ และวันสิ้นสุดระยะผ่อนผัน
- รายชื่อผู้มีสิทธิ์ปฏิบัติงานที่ส่งออกให้ระบบจัดตารางเวรมีเฉพาะรหัสพนักงาน วิชาชีพ สถานะของเอกสาร และวันที่มีผลถึง โดยไม่มีเลขที่ใบอนุญาต
- การเปิดใช้สัญญา DF และรอบการจ่าย DF ตรวจสอบสถานะของเอกสารทุกครั้ง การปล่อยจ่ายรายการที่พักไว้ทำได้ตาม BO-TAX-002 เท่านั้น

### 6.2 Staff Personal Data / ข้อมูลส่วนบุคคลของบุคลากร

License numbers and credential documents are personal data of staff and are handled under the PDPA. Access is limited to the restricted HR role, and to Medical Affairs for medical staff; line managers see status and dates only. Notifications carry no license number and are opaque deep links. Evidence documents stay in the restricted HR document store of the ERP and are never sent to public cloud AI services. The processing is listed in the Hospital's record of processing activities, and staff exercise their data-subject rights through the DPO (BO-PDPA-001).

เลขที่ใบอนุญาตและเอกสารรับรองคุณสมบัติเป็นข้อมูลส่วนบุคคลของบุคลากร และต้องดำเนินการตามกฎหมายคุ้มครองข้อมูลส่วนบุคคล (PDPA) การเข้าถึงจำกัดเฉพาะสิทธิ์ HR แบบจำกัด และฝ่ายการแพทย์สำหรับข้อมูลของแพทย์ ส่วนผู้บังคับบัญชาเห็นเฉพาะสถานะและวันที่ การแจ้งเตือนไม่แสดงเลขที่ใบอนุญาตและเป็นลิงก์แบบไม่เปิดเผยรายละเอียด เอกสารหลักฐานเก็บในคลังเอกสาร HR แบบจำกัดสิทธิ์ของ ERP และห้ามส่งเข้าบริการ AI บนคลาวด์สาธารณะ การประมวลผลนี้ระบุไว้ในบันทึกรายการกิจกรรมการประมวลผลของโรงพยาบาล และบุคลากรใช้สิทธิของเจ้าของข้อมูลผ่าน DPO (BO-PDPA-001)

### 6.3 Records and Retention / บันทึกและระยะเวลาจัดเก็บ

Credential records, PSV evidence, alert and escalation logs, Director approvals of `RENEWAL_PENDING`, monthly compliance reports and the audit trail are kept per the Hospital record-retention schedule. DF payment and withholding documents linked to a review hold are accounting and tax records; they are kept for at least 5 years under the Accounting Act B.E. 2543 and per the Revenue Code (BO-TAX-002).

ทะเบียนคุณสมบัติ หลักฐาน PSV บันทึกการแจ้งเตือนและการยกระดับ การอนุมัติ `RENEWAL_PENDING` ของผู้อำนวยการ รายงานประจำเดือน และ audit trail ให้เก็บตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล ส่วนเอกสารการจ่าย DF และการหักภาษี ณ ที่จ่ายที่เกี่ยวข้องกับการพักจ่าย เป็นเอกสารทางบัญชีและภาษี ต้องเก็บไม่น้อยกว่า 5 ปีตามพระราชบัญญัติการบัญชี พ.ศ. 2543 และตามประมวลรัษฎากร (BO-TAX-002)

## 7. KPIs and Monitoring / ตัวชี้วัดและการติดตาม

HR sends a monthly credential compliance report to the Quality Committee. It shows the KPIs below, counts by profession and status, items expiring within 90 days (by staff ID only), every `RENEWAL_PENDING` case with its grace end date, and exceptions. Targets are Hospital policy.

ฝ่ายทรัพยากรบุคคลส่งรายงานการปฏิบัติตามข้อกำหนดด้านใบอนุญาตประจำเดือนต่อคณะกรรมการคุณภาพ ประกอบด้วยตัวชี้วัดด้านล่าง จำนวนแยกตามวิชาชีพและสถานะ รายการที่จะหมดอายุภายใน 90 วัน (แสดงเฉพาะรหัสพนักงาน) รายการ `RENEWAL_PENDING` ทุกรายพร้อมวันสิ้นสุดระยะผ่อนผัน และข้อยกเว้น เป้าหมายเป็นไปตามนโยบายโรงพยาบาล

| KPI / ตัวชี้วัด | Formula / สูตร | Target / เป้าหมาย |
|---|---|---|
| Valid verified license / ใบอนุญาตมีผลและผ่านการตรวจสอบ | Practising professionals with a valid verified license ÷ practising professionals / จำนวนผู้ประกอบวิชาชีพที่ใบอนุญาตมีผลและผ่าน PSV ÷ จำนวนผู้ประกอบวิชาชีพที่ปฏิบัติงาน | 100% |
| Shifts worked on an expired license / เวรที่ปฏิบัติงานขณะใบอนุญาตหมดอายุ | Count per month / จำนวนต่อเดือน | 0 |
| PSV before start date / PSV เสร็จก่อนวันเริ่มงาน | New starters with PSV completed before the start date ÷ new starters / จำนวนผู้เริ่มงานใหม่ที่ทำ PSV เสร็จก่อนวันเริ่มงาน ÷ จำนวนผู้เริ่มงานใหม่ | 100% |
| Renewals verified early / การต่ออายุที่ตรวจสอบเสร็จล่วงหน้า | Renewals verified ≥ 30 days before expiry ÷ renewals due / จำนวนที่ตรวจสอบเสร็จ ≥ 30 วันก่อนหมดอายุ ÷ จำนวนที่ครบกำหนดต่ออายุ | ≥ 95% |

## 8. Worked Examples / ตัวอย่างการคำนวณ

### 8.1 Alert Dates for One License / วันแจ้งเตือนของใบอนุญาตหนึ่งฉบับ

A nursing license expires on 2027-09-30. The ERP computes each alert date in calendar days.

```
alert_date = expiry_date − N days,  N = 180, 90, 60, 30, 7
```

ใบอนุญาตประกอบวิชาชีพการพยาบาลฉบับหนึ่งหมดอายุวันที่ 2027-09-30 ระบบ ERP คำนวณวันแจ้งเตือนแต่ละครั้งโดยนับเป็นวันตามปฏิทินตามสูตรข้างต้น ได้ผลตามตาราง

| Days before expiry / วันก่อนหมดอายุ | Alert date / วันแจ้งเตือน | Recipients / ผู้รับ |
|---|---|---|
| 180 | 2027-04-03 | Employee, line manager, HR / บุคลากร ผู้บังคับบัญชา ฝ่ายทรัพยากรบุคคล |
| 90 | 2027-07-02 | Employee, line manager, HR / บุคลากร ผู้บังคับบัญชา ฝ่ายทรัพยากรบุคคล |
| 60 | 2027-08-01 | Employee, line manager, HR / บุคลากร ผู้บังคับบัญชา ฝ่ายทรัพยากรบุคคล |
| 30 | 2027-08-31 | Plus department head and Nursing Director / เพิ่มหัวหน้าหน่วยงานและผู้อำนวยการฝ่ายการพยาบาล |
| 7 | 2027-09-23 | Same as at 30 days / เช่นเดียวกับที่ 30 วัน |

### 8.2 Expiry Day and DF Review Hold / วันหมดอายุและการพักจ่าย DF

A license has the expiry date 2027-09-30 and no verified renewal is on record. On 2027-09-30 the ERP sets the status to `EXPIRED` and removes the person from the eligible list. For a physician or dentist with a DF contract, unpaid DF for services performed on 2027-10-01 or later goes on review hold and is not paid until the hold is released, while DF for services dated up to 2027-09-30 is not affected by this hold. A renewal counts toward the early-verification KPI only if PSV is recorded on or before 2027-08-31, which is 30 days before expiry.

ใบอนุญาตฉบับหนึ่งมีวันหมดอายุ 2027-09-30 และไม่มีการต่ออายุที่ผ่านการตรวจสอบ ในวันที่ 2027-09-30 ระบบ ERP ปรับสถานะเป็น `EXPIRED` และนำชื่อออกจากรายชื่อผู้มีสิทธิ์ปฏิบัติงาน กรณีแพทย์หรือทันตแพทย์ที่มีสัญญา DF นั้น DF ที่ยังไม่จ่ายสำหรับบริการที่ให้ตั้งแต่วันที่ 2027-10-01 เป็นต้นไปจะถูกพักจ่ายเพื่อทบทวน และยังไม่จ่ายจนกว่าจะปล่อยรายการ ส่วน DF ของบริการที่ลงวันที่ไม่เกิน 2027-09-30 ไม่ได้รับผลจากการพักจ่ายนี้ ทั้งนี้ การต่ออายุจะนับเข้าตัวชี้วัดการตรวจสอบเสร็จล่วงหน้าได้ต่อเมื่อบันทึก PSV ภายในวันที่ 2027-08-31 ซึ่งเป็น 30 วันก่อนวันหมดอายุ

### 8.3 Physician Re-verification Date / วันตรวจสอบซ้ำของแพทย์

A physician's license status was last verified at appointment on 2027-03-15. With a reappointment cycle of 3 years, the next re-verification date is no later than 2030-03-15. The alerts run against that date: 2029-09-16 (180 days), 2029-12-15 (90 days), 2030-01-14 (60 days), 2030-02-13 (30 days) and 2030-03-08 (7 days).

แพทย์ท่านหนึ่งได้รับการตรวจสอบสถานะใบอนุญาตครั้งล่าสุดเมื่อแต่งตั้งในวันที่ 2027-03-15 เมื่อรอบการแต่งตั้งซ้ำคือ 3 ปี วันตรวจสอบซ้ำครั้งถัดไปต้องไม่เกินวันที่ 2030-03-15 ระบบแจ้งเตือนโดยอิงวันดังกล่าว ได้แก่ 2029-09-16 (180 วัน) 2029-12-15 (90 วัน) 2030-01-14 (60 วัน) 2030-02-13 (30 วัน) และ 2030-03-08 (7 วัน)

### 8.4 Early-Verification KPI / ตัวชี้วัดการตรวจสอบเสร็จล่วงหน้า

In one quarter 60 renewals fell due and 57 of them were verified by PSV at least 30 days before the expiry date, which meets the ≥ 95% target exactly. With 56 verified early the result would be 9,333 bps (93.33%, half-up) and below target.

```
kpi_bps = verified_early × 10,000 ÷ renewals_due = 57 × 10,000 ÷ 60 = 9,500 bps = 95.00%
```

ในหนึ่งไตรมาสมีใบอนุญาตครบกำหนดต่ออายุ 60 ฉบับ และฝ่ายทรัพยากรบุคคลทำ PSV เสร็จอย่างน้อย 30 วันก่อนวันหมดอายุ 57 ฉบับ คำนวณตามสูตรข้างต้นได้ 9,500 bps หรือ 95.00% ซึ่งผ่านเป้าหมาย ≥ 95% พอดี หากตรวจสอบเสร็จล่วงหน้าเพียง 56 ฉบับ ผลจะเป็น 9,333 bps (93.33% ปัดครึ่งขึ้น) ซึ่งต่ำกว่าเป้าหมาย

## 9. References / เอกสารอ้างอิง

- JCI 8th Ed., SQE chapter — staff qualifications, credential verification from the primary source, and periodic reappointment of medical staff (at least every 3 years). Chapter-level citation only; the measurable-element crosswalk is maintained by the Quality Department.
- HA Standards 5th Ed., Part I-5 (workforce) and Part II-2 (professional governance).
- Professional councils as primary sources: Medical Council, Thailand Nursing and Midwifery Council, Pharmacy Council, Dental Council, Medical Technology Council and Physical Therapy Council, each under its own professional act (per current regulation — verify with Medical Affairs).
- Sanatorium Act B.E. 2541 (Hospital licenses).
- Accounting Act B.E. 2543 (retention of accounting documents).
- Related SOPs: BO-GOV-001 (scope, Non-SaMD, AI assistant use), BO-TAX-002 (DF accounting and review hold), BO-PDPA-001 (staff personal data, Workspace offboarding).

- มาตรฐาน JCI ฉบับที่ 8 หมวด SQE — คุณสมบัติของบุคลากร การตรวจสอบเอกสารรับรองคุณสมบัติจากแหล่งต้นทาง และการแต่งตั้งซ้ำของแพทย์ตามรอบ (อย่างน้อยทุก 3 ปี) อ้างอิงระดับหมวดเท่านั้น ตารางเทียบข้อกำหนดย่อย (measurable element) ดูแลโดยฝ่ายคุณภาพ
- มาตรฐาน HA ฉบับที่ 5 ตอนที่ I-5 บุคลากร และตอนที่ II-2 การกำกับดูแลด้านวิชาชีพ
- สภาวิชาชีพในฐานะแหล่งต้นทาง ได้แก่ แพทยสภา สภาการพยาบาล สภาเภสัชกรรม ทันตแพทยสภา สภาเทคนิคการแพทย์ และสภากายภาพบำบัด ตามกฎหมายวิชาชีพของแต่ละสภา (ตามกฎระเบียบที่ใช้บังคับในปัจจุบัน ให้ตรวจสอบกับฝ่ายการแพทย์)
- พ.ร.บ.สถานพยาบาล พ.ศ. 2541 (ใบอนุญาตของโรงพยาบาล)
- พ.ร.บ.การบัญชี พ.ศ. 2543 (การเก็บรักษาเอกสารทางบัญชี)
- เอกสารที่เกี่ยวข้อง: BO-GOV-001 (ขอบเขต Non-SaMD และการใช้ผู้ช่วย AI) BO-TAX-002 (การบัญชี DF และการพักจ่ายเพื่อทบทวน) BO-PDPA-001 (ข้อมูลส่วนบุคคลของบุคลากรและการปิดบัญชี Workspace)

## 10. Revision History / ประวัติการแก้ไข

| Version / ฉบับที่ | Date / วันที่ | Change / รายละเอียด | Approved by / ผู้อนุมัติ |
|---|---|---|---|
| 1.0 | 2026-12-02 | Initial draft template | Document Control |
