---
id: BO-FMS-001
title: Biomedical Equipment Management — CMMS, Preventive Maintenance and Calibration
title_th: การบริหารจัดการเครื่องมือแพทย์ — ระบบ CMMS การบำรุงรักษาเชิงป้องกัน และการสอบเทียบ
standards: JCI 8th Ed. FMS (medical equipment management); HA 5th Ed. II-3 (environment of care, equipment); Medical Device Act B.E. 2551
version: 1.0
effective: 2027-01-01
owner: Biomedical Engineering / ฝ่ายวิศวกรรมชีวการแพทย์
status: DRAFT-TEMPLATE
keywords: CMMS, biomedical engineering, วิศวกรรมชีวการแพทย์, medical equipment, เครื่องมือแพทย์, asset tag, ป้ายรหัสสินทรัพย์, risk classification, ระดับความเสี่ยง, preventive maintenance, PM, บำรุงรักษาเชิงป้องกัน, calibration, สอบเทียบ, สติกเกอร์สอบเทียบ, out of tolerance, OOT, work order, ใบสั่งงาน, แจ้งซ่อม, downtime, loaner, เครื่องสำรอง, field safety notice, recall, เรียกคืนเครื่องมือแพทย์, ISO/IEC 17025, IEC 62353, decommissioning, ปลดระวาง
---

# BO-FMS-001 — Biomedical Equipment Management — CMMS, Preventive Maintenance and Calibration / การบริหารจัดการเครื่องมือแพทย์ — ระบบ CMMS การบำรุงรักษาเชิงป้องกัน และการสอบเทียบ

## 1. Purpose / วัตถุประสงค์

This SOP defines how the Hospital registers, inspects, maintains, calibrates and retires medical equipment through the CMMS module of the ERP (obserp). The aim is that every device in service is uniquely identified, risk-classified, maintained on schedule, calibrated with traceable results, and carries a complete service and cost history. It supports the medical equipment management program described in the JCI 8th Ed. FMS chapter and HA Standards 5th Ed. Part II-3, and the Hospital's obligations under the Medical Device Act B.E. 2551. Time limits and percentages in this document are Hospital policy targets unless a law is named.

เอกสารฉบับนี้กำหนดวิธีการขึ้นทะเบียน ตรวจรับ บำรุงรักษา สอบเทียบ และปลดระวางเครื่องมือแพทย์ของโรงพยาบาลผ่านโมดูล CMMS ในระบบ ERP (obserp) เพื่อให้เครื่องมือทุกเครื่องที่ใช้งานอยู่มีรหัสประจำเครื่อง ได้รับการจัดระดับความเสี่ยง บำรุงรักษาตามรอบ มีผลสอบเทียบที่สอบกลับได้ และมีประวัติการซ่อมบำรุงพร้อมต้นทุนครบถ้วน เอกสารนี้รองรับแผนงานบริหารจัดการเครื่องมือแพทย์ตามมาตรฐาน JCI ฉบับที่ 8 หมวด FMS และมาตรฐาน HA ฉบับที่ 5 ตอนที่ II-3 รวมถึงหน้าที่ของโรงพยาบาลตามพระราชบัญญัติเครื่องมือแพทย์ พ.ศ. 2551 กำหนดเวลาและร้อยละที่ระบุในเอกสารเป็นเป้าหมายตามนโยบายโรงพยาบาล เว้นแต่จะอ้างถึงกฎหมายโดยตรง

## 2. Scope / ขอบเขต

This SOP applies to all medical equipment that the Hospital owns, leases, borrows, receives on trial or holds under reagent-rental and consignment arrangements, at every site, from acquisition to disposal. It binds Biomedical Engineering, user departments, Procurement, Finance (fixed assets and accounts payable), the Quality Department and external service vendors.

Out of scope: clinical decisions on whether and how a device is used for a patient, alarm limits, interpretation of readings, and the clinical look-back after an out-of-tolerance finding. These belong to the clinical team and are recorded in the HIS; the CMMS holds no patient data (see BO-GOV-001). Building utility systems and general IT hardware follow their own procedures. Storage rules for medicines kept in monitored refrigerators are in BO-MMU-001; only the calibration of their probes is covered here.

เอกสารนี้ใช้กับเครื่องมือแพทย์ทุกรายการที่โรงพยาบาลเป็นเจ้าของ เช่า ยืม รับมาทดลองใช้ หรือรับวางตามสัญญาเช่าเครื่องพร้อมน้ำยาและสัญญาฝากขาย ในทุกสาขา ตั้งแต่การจัดหาจนถึงการจำหน่ายออก ผู้เกี่ยวข้องได้แก่ ฝ่ายวิศวกรรมชีวการแพทย์ หน่วยงานผู้ใช้ ฝ่ายจัดซื้อ ฝ่ายการเงินและบัญชี (สินทรัพย์ถาวรและเจ้าหนี้การค้า) ฝ่ายคุณภาพ และผู้ให้บริการภายนอก

นอกขอบเขต: การตัดสินใจทางคลินิกว่าจะใช้เครื่องมือกับผู้ป่วยหรือไม่และอย่างไร การตั้งค่าสัญญาณเตือน การแปลผลค่าที่เครื่องอ่านได้ และการทบทวนย้อนหลังทางคลินิกเมื่อพบผลสอบเทียบเกินเกณฑ์ เป็นหน้าที่ของทีมผู้ดูแลผู้ป่วยและบันทึกในระบบ HIS โดยระบบ CMMS ไม่เก็บข้อมูลผู้ป่วย (ดู BO-GOV-001) ระบบสาธารณูปโภคของอาคารและอุปกรณ์ IT ทั่วไปให้ปฏิบัติตามระเบียบของงานนั้น ๆ ส่วนข้อกำหนดการเก็บรักษายาในตู้เย็นที่เฝ้าระวังอุณหภูมิให้ดู BO-MMU-001 เอกสารนี้ครอบคลุมเฉพาะการสอบเทียบหัววัดของตู้ดังกล่าว

## 3. Definitions / คำจำกัดความ

| Term / คำศัพท์ | Definition | คำจำกัดความ |
|---|---|---|
| CMMS | Computerized maintenance management system: the ERP module holding the equipment inventory, schedules, work orders and service history | ระบบบริหารงานซ่อมบำรุงด้วยคอมพิวเตอร์ เป็นโมดูลใน ERP ที่เก็บทะเบียนเครื่องมือ แผนงาน ใบสั่งงาน และประวัติการซ่อมบำรุง |
| Asset tag / ป้ายรหัสสินทรัพย์ | Unique Hospital identifier fixed to the device and linked to the fixed-asset register | รหัสประจำเครื่องที่ไม่ซ้ำกัน ติดบนตัวเครื่องและผูกกับทะเบียนสินทรัพย์ถาวร |
| PM | Preventive maintenance: planned inspection, testing and servicing at a fixed interval | การบำรุงรักษาเชิงป้องกัน คือการตรวจ ทดสอบ และบำรุงรักษาตามแผนในรอบเวลาที่กำหนด |
| Calibration / การสอบเทียบ | Comparison of the device reading with a reference standard traceable to national standards | การเปรียบเทียบค่าที่เครื่องอ่านได้กับมาตรฐานอ้างอิงที่สอบกลับได้ถึงมาตรฐานแห่งชาติ |
| As-found / as-left | Readings recorded before and after adjustment | ค่าที่วัดได้ก่อนการปรับแต่ง และค่าที่วัดได้หลังการปรับแต่ง |
| OOT | Out of tolerance: an as-found value outside the acceptance limit set for the device | ค่า as-found ที่อยู่นอกเกณฑ์ยอมรับซึ่งกำหนดไว้สำหรับเครื่องนั้น |
| Downtime | Time a device is unavailable, from the fault report to its return to service | ระยะเวลาที่เครื่องใช้งานไม่ได้ นับจากแจ้งเหตุขัดข้องจนส่งคืนใช้งาน |
| Field safety notice (FSN) | Manufacturer's notice of a safety corrective action or recall for a device | หนังสือแจ้งจากผู้ผลิตเรื่องการแก้ไขด้านความปลอดภัยหรือการเรียกคืนเครื่องมือแพทย์ |

## 4. Roles and Responsibilities / บทบาทและหน้าที่

| Role / บทบาท | Responsibilities | หน้าที่ |
|---|---|---|
| Head of Biomedical Engineering / หัวหน้าฝ่ายวิศวกรรมชีวการแพทย์ | Owns the equipment program, risk classification and annual PM and calibration plan; verifies work orders; reports KPIs | รับผิดชอบแผนงานเครื่องมือแพทย์ การจัดระดับความเสี่ยง แผน PM และสอบเทียบประจำปี ตรวจรับรองใบสั่งงาน และรายงานตัวชี้วัด |
| Biomedical technician / ช่างเครื่องมือแพทย์ | Performs inspection, PM, calibration and repair; records findings, labour minutes and parts | ตรวจรับ ทำ PM สอบเทียบ และซ่อม พร้อมบันทึกผล นาทีแรงงาน และอะไหล่ |
| User department head / หัวหน้าหน่วยงานผู้ใช้ | Custodian of devices in the unit; reports faults; releases devices for PM; keeps red-tagged devices out of use | ดูแลเครื่องมือในหน่วยงาน แจ้งเหตุขัดข้อง ส่งเครื่องเข้า PM ตามนัด และงดใช้เครื่องที่ติดป้ายแดง |
| Procurement / ฝ่ายจัดซื้อ | Purchase orders, service contracts and vendor qualification | ออกใบสั่งซื้อ จัดทำสัญญาบริการ และประเมินคุณสมบัติผู้ขาย |
| Finance / ฝ่ายการเงินและบัญชี | Fixed-asset register, depreciation and retirement journals; matches vendor invoices to work orders | ดูแลทะเบียนสินทรัพย์ถาวร ค่าเสื่อมราคา และรายการตัดจำหน่าย รวมถึงจับคู่ใบแจ้งหนี้ผู้ขายกับใบสั่งงาน |
| Quality Department / ฝ่ายคุณภาพ | Receives OOT and recall close-out reports; maintains the JCI measurable-element crosswalk; audits the program | รับรายงานปิดเรื่อง OOT และการเรียกคืน ดูแลตารางเทียบข้อกำหนดย่อยของ JCI และตรวจติดตามแผนงาน |
| Service vendor / ผู้ให้บริการภายนอก | Services equipment under the contract SLA and hands over a service report for every visit (5.9) | ให้บริการตาม SLA ในสัญญา และส่งมอบรายงานบริการทุกครั้งที่เข้าปฏิบัติงาน (ข้อ 5.9) |

## 5. Procedure / ขั้นตอนปฏิบัติ

### 5.1 Asset Registration and Asset Tag / การขึ้นทะเบียนเครื่องมือและป้ายรหัสสินทรัพย์

Every medical device is registered in the CMMS before it is released to a user department, whether purchased, leased, donated, borrowed or on trial.

1. Procurement or the receiving unit notifies Biomedical Engineering on delivery; no device goes to a care area without an asset tag.
2. Biomedical Engineering creates the asset record: asset tag, device category, manufacturer, model, serial number, lot (where applicable), location, owning cost center, ownership type, purchase order reference, acquisition cost in satang and warranty end date.
3. A capitalised device is linked one-to-one to its number in the fixed-asset register kept by Finance; leased, borrowed and trial devices are flagged as non-owned.
4. The barcode or QR asset tag is fixed to the device, and every move between departments is recorded as a transfer so the asset can be located by model, serial number or lot.

เครื่องมือแพทย์ทุกเครื่องต้องขึ้นทะเบียนใน CMMS ก่อนส่งมอบให้หน่วยงานผู้ใช้ ไม่ว่าจะได้มาโดยการซื้อ เช่า รับบริจาค ยืม หรือทดลองใช้

1. ฝ่ายจัดซื้อหรือหน่วยงานที่รับของแจ้งฝ่ายวิศวกรรมชีวการแพทย์ทันทีที่เครื่องมาถึง ห้ามนำเครื่องที่ยังไม่มีป้ายรหัสสินทรัพย์เข้าพื้นที่ให้บริการ
2. ฝ่ายวิศวกรรมชีวการแพทย์สร้างทะเบียนเครื่อง ประกอบด้วย รหัสสินทรัพย์ ประเภทเครื่องมือ ผู้ผลิต รุ่น หมายเลขเครื่อง (serial number) lot (ถ้ามี) สถานที่ตั้ง ศูนย์ต้นทุนเจ้าของเครื่อง ประเภทการถือครอง เลขที่ใบสั่งซื้อ ราคาทุนเป็นหน่วยสตางค์ และวันสิ้นสุดการรับประกัน
3. เครื่องที่บันทึกเป็นสินทรัพย์ต้องผูกแบบหนึ่งต่อหนึ่งกับเลขที่ในทะเบียนสินทรัพย์ถาวรของฝ่ายบัญชี ส่วนเครื่องเช่า เครื่องยืม และเครื่องทดลองใช้ให้ระบุว่าไม่ใช่สินทรัพย์ของโรงพยาบาล
4. ติดป้ายรหัสสินทรัพย์แบบบาร์โค้ดหรือ QR บนตัวเครื่อง และบันทึกการย้ายเครื่องระหว่างหน่วยงานทุกครั้งเป็นรายการโอนย้าย เพื่อให้ค้นหาเครื่องได้จากรุ่น หมายเลขเครื่อง หรือ lot

### 5.2 Risk Classification and Preventive Maintenance Interval / การจัดระดับความเสี่ยงและรอบการบำรุงรักษาเชิงป้องกัน (PM)

Biomedical Engineering assigns a risk class to each asset at registration, based on the function of the equipment, the consequence of failure, its maintenance needs and its incident history. The class sets the preventive maintenance (PM) interval (Hospital policy, table below): High-risk medical equipment has PM every 6 months, Medium-risk equipment every 12 months, and Low-risk equipment per the manufacturer's recommendation or run-to-inspect. Where the manufacturer specifies a shorter interval, the shorter interval applies. A change of risk class or interval needs approval from the Head of Biomedical Engineering with a recorded reason, and the classification is reviewed once a year.

ฝ่ายวิศวกรรมชีวการแพทย์กำหนดระดับความเสี่ยงของเครื่องมือแต่ละเครื่องตั้งแต่ขึ้นทะเบียน โดยพิจารณาจากหน้าที่การทำงานของเครื่อง ผลกระทบเมื่อเครื่องขัดข้อง ความต้องการด้านการบำรุงรักษา และประวัติอุบัติการณ์ ระดับความเสี่ยงเป็นตัวกำหนดรอบการบำรุงรักษาเชิงป้องกัน (PM) ตามนโยบายโรงพยาบาลในตารางด้านล่าง กล่าวคือ เครื่องมือแพทย์ความเสี่ยงสูงต้องทำ PM ทุก 6 เดือน ความเสี่ยงปานกลางทุก 12 เดือน และความเสี่ยงต่ำทำตามคำแนะนำของผู้ผลิตหรือตรวจเมื่อใช้งาน หากผู้ผลิตกำหนดรอบที่สั้นกว่า ให้ใช้รอบที่สั้นกว่า การเปลี่ยนระดับความเสี่ยงหรือรอบ PM ต้องได้รับอนุมัติจากหัวหน้าฝ่ายวิศวกรรมชีวการแพทย์พร้อมบันทึกเหตุผล และให้ทบทวนการจัดระดับปีละครั้ง

| Risk class / ระดับความเสี่ยง | Equipment / ลักษณะเครื่องมือ | PM interval / รอบ PM |
|---|---|---|
| High / สูง | Life-support and critical equipment / เครื่องช่วยชีวิตและเครื่องมือวิกฤต | Every 6 months / ทุก 6 เดือน |
| Medium / ปานกลาง | Equipment whose failure interrupts or delays service / เครื่องมือที่เมื่อขัดข้องแล้วทำให้บริการหยุดชะงักหรือล่าช้า | Every 12 months / ทุก 12 เดือน |
| Low / ต่ำ | Simple equipment with minimal consequence of failure / เครื่องมือพื้นฐานที่ขัดข้องแล้วมีผลกระทบน้อย | Per manufacturer or run-to-inspect / ตามคำแนะนำของผู้ผลิต หรือตรวจเมื่อใช้งาน (run-to-inspect) |

### 5.3 Incoming Inspection and Acceptance Test / การตรวจรับและทดสอบก่อนใช้งานครั้งแรก

No new, repaired off-site, borrowed or trial device is used before it passes incoming inspection by Biomedical Engineering.

1. Check the delivery against the purchase order: model, serial number, accessories, manuals, warranty terms and the vendor's evidence of Thai FDA authorisation of the device under the Medical Device Act B.E. 2551.
2. Carry out a visual inspection, a functional test against the manufacturer's checklist and, for medical electrical equipment, an electrical safety test following IEC 62353.
3. For measuring devices, perform the first calibration or record a valid certificate (see 5.5).
4. Record the result in an acceptance work order. On a pass, the asset is set to in service, the green sticker is applied and the first PM and calibration due dates are generated; Finance uses the verified record to place the asset in service in the fixed-asset register. On a fail, the device is red-tagged and returned to the vendor through Procurement.

เครื่องใหม่ เครื่องที่ส่งซ่อมภายนอก เครื่องยืม และเครื่องทดลองใช้ ต้องผ่านการตรวจรับโดยฝ่ายวิศวกรรมชีวการแพทย์ก่อนนำไปใช้งานทุกครั้ง

1. ตรวจของที่ส่งมอบเทียบกับใบสั่งซื้อ ได้แก่ รุ่น หมายเลขเครื่อง อุปกรณ์ประกอบ คู่มือ เงื่อนไขการรับประกัน และหลักฐานจากผู้ขายว่าเครื่องมือได้รับอนุญาตจากสำนักงานคณะกรรมการอาหารและยา (อย.) ตามพระราชบัญญัติเครื่องมือแพทย์ พ.ศ. 2551
2. ตรวจสภาพภายนอก ทดสอบการทำงานตาม checklist ของผู้ผลิต และทดสอบความปลอดภัยทางไฟฟ้าตามแนวทาง IEC 62353 สำหรับเครื่องมือแพทย์ที่ใช้ไฟฟ้า
3. เครื่องมือวัดต้องสอบเทียบครั้งแรก หรือบันทึกใบรับรองผลการสอบเทียบที่ยังไม่หมดอายุ (ดูข้อ 5.5)
4. บันทึกผลในใบสั่งงานตรวจรับ หากผ่าน ให้ปรับสถานะเครื่องเป็นพร้อมใช้งาน ติดสติกเกอร์สีเขียว และให้ระบบสร้างวันครบกำหนด PM และสอบเทียบครั้งแรก โดยฝ่ายบัญชีใช้บันทึกที่ผ่านการรับรองแล้วเป็นหลักฐานเริ่มใช้งานสินทรัพย์ในทะเบียนสินทรัพย์ถาวร หากไม่ผ่าน ให้ติดป้ายแดงและส่งคืนผู้ขายผ่านฝ่ายจัดซื้อ

### 5.4 PM Scheduling and Work Orders / การวางแผน PM และใบสั่งงาน

The CMMS builds the annual PM plan from each asset's risk class and last completed date and opens PM work orders at the start of the month in which they fall due. A PM is on time when it is completed within that calendar month; the Hospital policy target is ≥ 95.00% of scheduled PM completed on time and 100% for High-risk equipment (section 7). The checklist comes from the manufacturer's service manual, and every work order follows the status flow in the table below. A device the user department cannot release is recorded as not released, with the reason, and rescheduled within the same month; an overdue PM on High-risk equipment is escalated to the department head and the Head of Biomedical Engineering.

ระบบ CMMS จัดทำแผน PM ประจำปีจากระดับความเสี่ยงและวันที่ทำ PM ครั้งล่าสุดของแต่ละเครื่อง และเปิดใบสั่งงาน PM ในวันแรกของเดือนที่ครบกำหนด งาน PM ถือว่าเสร็จตามกำหนดเมื่อทำเสร็จภายในเดือนปฏิทินนั้น โดยเป้าหมายตามนโยบายโรงพยาบาลคือทำ PM เสร็จตามกำหนด ≥ 95.00% ของแผน และ 100% สำหรับเครื่องมือความเสี่ยงสูง (ดูหัวข้อ 7) รายการตรวจใช้ checklist จากคู่มือบริการของผู้ผลิต และใบสั่งงานทุกใบเดินตามสถานะในตารางด้านล่าง เครื่องที่หน่วยงานผู้ใช้ยังส่งมอบให้ทำ PM ไม่ได้ ให้บันทึกว่าไม่ได้รับเครื่องพร้อมเหตุผลและนัดใหม่ภายในเดือนเดียวกัน ส่วน PM ของเครื่องมือความเสี่ยงสูงที่เกินกำหนด ให้รายงานหัวหน้าหน่วยงานและหัวหน้าฝ่ายวิศวกรรมชีวการแพทย์

| Status / สถานะ | Meaning / ความหมาย |
|---|---|
| `OPEN` | Created from the plan or a user request and assigned / สร้างจากแผนงานหรือคำขอของผู้ใช้ และมอบหมายช่างแล้ว |
| `IN_PROGRESS` | Work started, labour time running / เริ่มงานแล้วและเริ่มนับเวลาแรงงาน |
| `WAITING_PARTS` | On hold for parts or vendor, with reason and expected date / พักงานรออะไหล่หรือผู้ขาย พร้อมเหตุผลและวันที่คาดว่าจะได้รับ |
| `COMPLETED` | Checklist, readings, labour minutes and parts recorded by the technician / ช่างบันทึก checklist ค่าที่วัดได้ นาทีแรงงาน และอะไหล่ครบแล้ว |
| `VERIFIED` | Reviewed by a second person, device returned to the user, cost posted / ผู้ตรวจสอบคนที่สองรับรองแล้ว ส่งคืนเครื่องให้ผู้ใช้ และบันทึกต้นทุนแล้ว |

### 5.5 Calibration and Status Stickers / การสอบเทียบและสติกเกอร์สถานะ

Measuring and energy-delivering devices are calibrated at the interval recorded in the CMMS, set from the manufacturer's recommendation and the risk class.

- In-house calibration uses reference instruments that are themselves calibrated by an ISO/IEC 17025 accredited laboratory, traceable to national standards (NIMT).
- Each record holds the certificate number, the reference instrument and its certificate, measurement points, tolerance, as-found and as-left values, measurement uncertainty, technician, date and next due date; the certificate is attached to the work order.
- The sticker on the device shows its status (table below). A device past the due date on its green sticker must not be used for measurement until it is recalibrated (Hospital policy).

เครื่องมือวัดและเครื่องมือที่ปล่อยพลังงานต้องสอบเทียบตามรอบที่บันทึกใน CMMS ซึ่งกำหนดจากคำแนะนำของผู้ผลิตและระดับความเสี่ยง

- การสอบเทียบภายในใช้เครื่องมือมาตรฐานอ้างอิงที่ผ่านการสอบเทียบจากห้องปฏิบัติการที่ได้รับการรับรอง ISO/IEC 17025 และสอบกลับได้ถึงมาตรฐานแห่งชาติ (สถาบันมาตรวิทยาแห่งชาติ — NIMT)
- บันทึกแต่ละครั้งประกอบด้วย เลขที่ใบรับรอง เครื่องมือมาตรฐานที่ใช้และใบรับรองของเครื่องนั้น จุดที่วัด เกณฑ์ยอมรับ ค่า as-found และ as-left ค่าความไม่แน่นอนของการวัด ผู้สอบเทียบ วันที่ และวันครบกำหนดครั้งถัดไป พร้อมแนบใบรับรองไว้กับใบสั่งงาน
- สติกเกอร์บนตัวเครื่องแสดงสถานะตามตารางด้านล่าง เครื่องที่เลยวันครบกำหนดบนสติกเกอร์สีเขียวแล้ว ห้ามใช้วัดค่าจนกว่าจะสอบเทียบใหม่ (นโยบายโรงพยาบาล)

| Sticker / สติกเกอร์ | Meaning / ความหมาย |
|---|---|
| Green / เขียว | Calibrated, shows the calibration date and due date / สอบเทียบผ่าน ระบุวันที่สอบเทียบและวันครบกำหนด |
| Yellow / เหลือง | Limited use, restriction written on the sticker / ใช้งานได้แบบมีข้อจำกัด โดยระบุข้อจำกัดบนสติกเกอร์ |
| Red / แดง | DO NOT USE / ห้ามใช้งาน |

### 5.6 Out-of-Tolerance Handling / การจัดการเมื่อผลสอบเทียบเกินเกณฑ์ (OOT)

An as-found value outside tolerance, or a failed safety test, is handled as follows.

1. The technician applies the red tag (DO NOT USE) at once, moves the device to the Biomedical quarantine area and sets the asset to quarantined in the CMMS.
2. Biomedical Engineering opens an OOT record linked to the work order: asset tag, parameter, tolerance, as-found value, date of the last in-tolerance calibration and the departments that used the device since then.
3. The department head is notified within 24 hours (Hospital policy) by an ERP task naming only the asset and the period at risk.
4. The clinical look-back on affected patients is decided and carried out by the clinical team in the HIS. The ERP/CMMS holds no patient data; it records the acknowledgement and the clinical team's document reference.
5. The device returns to service with a green sticker only after as-left values pass; otherwise it goes to repair (5.7) or decommissioning (5.10). The Head of Biomedical Engineering closes the OOT record with the root cause and copies the Quality Department.

เมื่อค่า as-found อยู่นอกเกณฑ์ยอมรับ หรือเครื่องไม่ผ่านการทดสอบความปลอดภัย ให้ดำเนินการดังนี้

1. ช่างติดป้ายแดง (ห้ามใช้งาน) ทันที ย้ายเครื่องไปยังพื้นที่กักแยกของฝ่ายวิศวกรรมชีวการแพทย์ และปรับสถานะเครื่องใน CMMS เป็นกักแยก
2. ฝ่ายวิศวกรรมชีวการแพทย์เปิดบันทึก OOT ผูกกับใบสั่งงาน ระบุรหัสสินทรัพย์ พารามิเตอร์ เกณฑ์ยอมรับ ค่า as-found วันที่สอบเทียบผ่านครั้งล่าสุด และหน่วยงานที่ใช้เครื่องนับจากวันนั้น
3. แจ้งหัวหน้าหน่วยงานภายใน 24 ชั่วโมง (นโยบายโรงพยาบาล) ผ่านงานแจ้งเตือนใน ERP โดยระบุเฉพาะเครื่องและช่วงเวลาที่มีความเสี่ยง
4. การทบทวนย้อนหลังในผู้ป่วยที่อาจได้รับผลกระทบ เป็นการตัดสินใจและการดำเนินการของทีมผู้ดูแลผู้ป่วยในระบบ HIS ทั้งนี้ ERP/CMMS ไม่เก็บข้อมูลผู้ป่วย บันทึกเพียงการรับทราบและเลขอ้างอิงเอกสารของทีมคลินิก
5. เครื่องจะกลับมาใช้งานพร้อมสติกเกอร์สีเขียวได้ต่อเมื่อค่า as-left ผ่านเกณฑ์ มิฉะนั้นให้ส่งซ่อม (ข้อ 5.7) หรือปลดระวาง (ข้อ 5.10) จากนั้นหัวหน้าฝ่ายวิศวกรรมชีวการแพทย์ปิดบันทึก OOT พร้อมระบุสาเหตุ และสำเนาแจ้งฝ่ายคุณภาพ

### 5.7 Corrective Maintenance, Downtime and Loaner Equipment / การซ่อมแก้ไข เวลาหยุดใช้งาน และเครื่องสำรอง

Users report a fault through the CMMS request screen or the Biomedical hotline and red-tag the faulty device. A corrective work order is opened as `OPEN` with a priority taken from the asset's risk class.

- Downtime runs from the fault report until the work order is `COMPLETED` and the device is returned; time in `WAITING_PARTS` is included and reported separately.
- A loaner from the Hospital pool or a vendor is registered as a temporary asset with its own tag and passes incoming inspection (5.3) before use; the loan is closed when the device is returned.
- After any repair that affects measurement or electrical safety, calibration or the safety test is repeated before the device is returned.
- When repair is uneconomic or parts are no longer supported, Biomedical Engineering proposes replacement with the cost history from the CMMS (5.10).

ผู้ใช้แจ้งเหตุขัดข้องผ่านหน้าจอแจ้งซ่อมใน CMMS หรือสายด่วนของฝ่ายวิศวกรรมชีวการแพทย์ พร้อมติดป้ายแดงที่เครื่องชำรุด ระบบเปิดใบสั่งงานซ่อมในสถานะ `OPEN` โดยกำหนดลำดับความเร่งด่วนตามระดับความเสี่ยงของเครื่อง

- เวลาหยุดใช้งาน (downtime) นับตั้งแต่แจ้งเหตุจนใบสั่งงานเป็น `COMPLETED` และส่งคืนเครื่องแล้ว โดยรวมช่วงที่อยู่ในสถานะ `WAITING_PARTS` และรายงานช่วงดังกล่าวแยกต่างหาก
- เครื่องสำรองจากคลังกลางของโรงพยาบาลหรือจากผู้ขาย ให้ขึ้นทะเบียนเป็นสินทรัพย์ชั่วคราวพร้อมป้ายของตนเอง และผ่านการตรวจรับ (ข้อ 5.3) ก่อนใช้งาน เมื่อส่งคืนเครื่องแล้วจึงปิดรายการยืม
- หลังการซ่อมที่กระทบต่อการวัดค่าหรือความปลอดภัยทางไฟฟ้า ต้องสอบเทียบหรือทดสอบความปลอดภัยซ้ำก่อนส่งคืนเครื่อง
- หากการซ่อมไม่คุ้มค่าหรือผู้ผลิตเลิกสนับสนุนอะไหล่ ฝ่ายวิศวกรรมชีวการแพทย์เสนอจัดหาทดแทนพร้อมประวัติต้นทุนจาก CMMS (ข้อ 5.10)

### 5.8 Hazard Notices and Device Recalls / ประกาศแจ้งเตือนความปลอดภัยและการเรียกคืนเครื่องมือแพทย์

Sources are manufacturer field safety notices, Thai FDA device recall announcements and internal incident reports.

1. Biomedical Engineering logs each notice in the CMMS recall register and acknowledges it within 1 business day (Hospital policy).
2. The CMMS inventory is searched by model, serial number and lot to locate all affected assets, including loaners, trial devices and spare parts in store; a nil result is recorded as not affected.
3. Affected devices are red-tagged and quarantined, or the corrective action in the notice is carried out under one work order per asset. User departments are informed by ERP task; any clinical follow-up is decided by the clinical team in the HIS.
4. Procurement returns the reply form to the manufacturer, and Biomedical Engineering sends a close-out report to the Quality Department: assets affected, located and actioned, dates and open items. The register entry closes only when every affected asset has an action recorded.

แหล่งที่มาของประกาศได้แก่ หนังสือแจ้งเตือนความปลอดภัยจากผู้ผลิต (field safety notice) ประกาศเรียกคืนเครื่องมือแพทย์ของ อย. และรายงานอุบัติการณ์ภายใน

1. ฝ่ายวิศวกรรมชีวการแพทย์ลงทะเบียนประกาศทุกฉบับในทะเบียนการเรียกคืนของ CMMS และตอบรับทราบภายใน 1 วันทำการ (นโยบายโรงพยาบาล)
2. ค้นทะเบียนเครื่องมือใน CMMS ด้วยรุ่น หมายเลขเครื่อง และ lot เพื่อระบุเครื่องที่ได้รับผลกระทบทั้งหมด รวมถึงเครื่องสำรอง เครื่องทดลองใช้ และอะไหล่ในคลัง หากไม่พบให้บันทึกว่าไม่ได้รับผลกระทบ
3. เครื่องที่ได้รับผลกระทบให้ติดป้ายแดงและกักแยก หรือดำเนินการแก้ไขตามประกาศโดยเปิดใบสั่งงานหนึ่งใบต่อหนึ่งเครื่อง พร้อมแจ้งหน่วยงานผู้ใช้ผ่านงานแจ้งเตือนใน ERP ส่วนการติดตามทางคลินิกเป็นการตัดสินใจของทีมผู้ดูแลผู้ป่วยในระบบ HIS
4. ฝ่ายจัดซื้อส่งแบบตอบกลับให้ผู้ผลิต และฝ่ายวิศวกรรมชีวการแพทย์ส่งรายงานปิดเรื่องให้ฝ่ายคุณภาพ ระบุจำนวนเครื่องที่ได้รับผลกระทบ ที่ค้นพบ และที่ดำเนินการแล้ว พร้อมวันที่และเรื่องคงค้าง ทะเบียนจะปิดได้เมื่อเครื่องที่ได้รับผลกระทบทุกเครื่องมีบันทึกการดำเนินการแล้วเท่านั้น

### 5.9 Service Contracts, Vendor SLA and Spare Parts / สัญญาบริการ SLA ของผู้ให้บริการ และอะไหล่

- Service contracts are registered in the ERP with the assets covered, period, contract value in satang, number of PM visits and response and repair times; the ERP alerts Biomedical Engineering and Procurement 90 days before the contract ends (Hospital policy).
- An outsourced calibration vendor must hold ISO/IEC 17025 accreditation covering the parameter measured; the accreditation scope and its expiry are kept in the vendor record, and certificates from a non-accredited source are not accepted.
- Vendor work on site is recorded by Biomedical Engineering as a work order with the vendor's service report attached; Finance pays the invoice only after it is matched to the purchase order and the `VERIFIED` work order.
- Spare parts are held in the Biomedical store location of the ERP inventory with minimum and maximum levels, issued to a work order at inventory cost, counted periodically, and quarantined when affected by a recall.

- สัญญาบริการต้องลงทะเบียนใน ERP ระบุเครื่องที่ครอบคลุม ระยะเวลา มูลค่าสัญญาเป็นหน่วยสตางค์ จำนวนครั้งที่เข้าทำ PM เวลาตอบสนองและเวลาซ่อม โดย ERP แจ้งเตือนฝ่ายวิศวกรรมชีวการแพทย์และฝ่ายจัดซื้อล่วงหน้า 90 วันก่อนสัญญาสิ้นสุด (นโยบายโรงพยาบาล)
- ผู้ให้บริการสอบเทียบภายนอกต้องได้รับการรับรอง ISO/IEC 17025 ครอบคลุมพารามิเตอร์ที่สอบเทียบ ให้เก็บขอบข่ายการรับรองและวันหมดอายุไว้ในทะเบียนผู้ขาย และไม่รับใบรับรองจากแหล่งที่ไม่ได้รับการรับรอง
- งานที่ผู้ขายเข้าทำในโรงพยาบาล ฝ่ายวิศวกรรมชีวการแพทย์ต้องบันทึกเป็นใบสั่งงานพร้อมแนบรายงานบริการของผู้ขาย ฝ่ายการเงินจ่ายเงินได้เมื่อจับคู่ใบแจ้งหนี้กับใบสั่งซื้อและใบสั่งงานสถานะ `VERIFIED` แล้วเท่านั้น
- อะไหล่จัดเก็บในคลังของฝ่ายวิศวกรรมชีวการแพทย์ในระบบสินค้าคงคลังของ ERP โดยกำหนดระดับต่ำสุดและสูงสุด เบิกเข้าใบสั่งงานด้วยราคาทุนของคลัง ตรวจนับเป็นระยะ และกักแยกเมื่อเกี่ยวข้องกับการเรียกคืน

### 5.10 Decommissioning and Disposal / การปลดระวางและจำหน่ายเครื่องมือ

A device is decommissioned when it is beyond economic repair, no longer supported by the manufacturer, obsolete, recalled without remedy or replaced.

1. Biomedical Engineering raises a decommissioning request with a condition report and the cost history; approval follows the Hospital's fixed-asset disposal authority.
2. The device is removed from service and red-tagged, and its open PM and calibration schedules are cancelled.
3. For equipment with data storage, stored data is wiped or the storage medium destroyed, with a wipe record, before the device leaves the Hospital (BO-PDPA-001).
4. The disposal route (trade-in, sale, donation, return to lessor or scrap) is recorded, and hazardous components are handled per the issuing authority's rules. Finance then posts the fixed-asset retirement journal, removing cost and accumulated depreciation and recognising any gain or loss on disposal; the CMMS status becomes retired and the history is kept.

เครื่องมือจะถูกปลดระวางเมื่อซ่อมไม่คุ้มค่า ผู้ผลิตเลิกสนับสนุน ล้าสมัย ถูกเรียกคืนโดยไม่มีวิธีแก้ไข หรือมีเครื่องใหม่ทดแทนแล้ว

1. ฝ่ายวิศวกรรมชีวการแพทย์จัดทำคำขอปลดระวางพร้อมรายงานสภาพเครื่องและประวัติต้นทุน การอนุมัติเป็นไปตามอำนาจอนุมัติจำหน่ายสินทรัพย์ถาวรของโรงพยาบาล
2. นำเครื่องออกจากการใช้งานและติดป้ายแดง พร้อมยกเลิกแผน PM และสอบเทียบที่ยังเปิดอยู่
3. เครื่องที่มีหน่วยเก็บข้อมูล ต้องลบข้อมูลหรือทำลายสื่อบันทึกพร้อมจัดทำบันทึกการลบข้อมูลก่อนนำเครื่องออกจากโรงพยาบาล (BO-PDPA-001)
4. บันทึกวิธีจำหน่าย (trade-in ขาย บริจาค ส่งคืนผู้ให้เช่า หรือจำหน่ายเป็นซาก) และดำเนินการกับส่วนประกอบที่เป็นวัตถุอันตรายตามข้อกำหนดของหน่วยงานผู้กำกับดูแล จากนั้นฝ่ายบัญชีบันทึกรายการตัดจำหน่ายสินทรัพย์ถาวร โดยล้างราคาทุนและค่าเสื่อมราคาสะสม และรับรู้กำไรหรือขาดทุนจากการจำหน่าย สถานะใน CMMS เปลี่ยนเป็นปลดระวางและเก็บประวัติไว้

## 6. ERP Controls and Records / การควบคุมในระบบ ERP และบันทึก

### 6.1 System Controls / การควบคุมในระบบ

- An asset cannot be set to in service without an asset tag, risk class, cost center and a `VERIFIED` acceptance work order.
- A work order cannot move to `COMPLETED` without the checklist result, labour minutes and parts; `VERIFIED` must be set by a user other than the technician who did the work.
- A calibration work order requires as-found and as-left values and the certificate attachment; an out-of-tolerance entry forces an OOT record and the quarantined status. A recall register entry cannot be closed while an affected asset has no recorded action.
- Changes to risk class, PM interval, due dates and status are written to the audit trail with user, time and before/after values.
- The CMMS has no patient-identifying field; e-mail notifications are opaque deep links showing the work order number only (BO-PDPA-001).

- ระบบไม่ยอมให้ปรับสถานะเครื่องเป็นพร้อมใช้งาน หากยังไม่มีรหัสสินทรัพย์ ระดับความเสี่ยง ศูนย์ต้นทุน และใบสั่งงานตรวจรับสถานะ `VERIFIED`
- ใบสั่งงานจะเป็น `COMPLETED` ไม่ได้หากยังไม่บันทึกผล checklist นาทีแรงงาน และอะไหล่ ส่วนสถานะ `VERIFIED` ต้องบันทึกโดยผู้ใช้ที่ไม่ใช่ช่างผู้ปฏิบัติงานนั้น
- ใบสั่งงานสอบเทียบต้องมีค่า as-found และ as-left พร้อมแนบใบรับรอง เมื่อบันทึกค่าเกินเกณฑ์ ระบบบังคับเปิดบันทึก OOT และปรับสถานะเครื่องเป็นกักแยก ส่วนทะเบียนการเรียกคืนจะปิดไม่ได้หากยังมีเครื่องที่ได้รับผลกระทบซึ่งไม่มีบันทึกการดำเนินการ
- การแก้ไขระดับความเสี่ยง รอบ PM วันครบกำหนด และสถานะ ถูกบันทึกใน audit trail พร้อมผู้ใช้ เวลา และค่าก่อน–หลัง
- CMMS ไม่มีช่องข้อมูลที่ระบุตัวผู้ป่วย อีเมลแจ้งเตือนเป็นลิงก์แบบไม่เปิดเผยรายละเอียด แสดงเฉพาะเลขที่ใบสั่งงาน (BO-PDPA-001)

### 6.2 Work-Order Cost Capture / การบันทึกต้นทุนใบสั่งงาน

Every work order carries labour minutes, parts cost and the vendor invoice amount in integer satang, and is posted to the cost center of the asset. The internal hourly labour rate is set once a year by Finance, parts are issued at inventory cost, and amounts are rounded half-up at the satang. Example 8.3 works through a work order costing THB 4,350.50 (435,050 satang).

```
labour_cost_satang     = round_half_up(labour_minutes × hourly_rate_satang ÷ 60)
work_order_cost_satang = labour_cost_satang + parts_cost_satang + vendor_invoice_satang
```

- The input-VAT attribution of vendor invoices (`DIRECT_EXEMPT`, `DIRECT_VATABLE` or `COMMON`) follows BO-TAX-001; non-creditable VAT forms part of the cost.
- Work covered by warranty or a service contract is recorded with labour minutes and a vendor cost of 0 satang, so the service history stays complete.

ใบสั่งงานทุกใบต้องมีนาทีแรงงาน ต้นทุนอะไหล่ และยอดใบแจ้งหนี้ผู้ขายเป็นจำนวนเต็มหน่วยสตางค์ และบันทึกเข้าศูนย์ต้นทุนของเครื่องนั้นตามสูตรข้างต้น อัตราค่าแรงภายในต่อชั่วโมงกำหนดโดยฝ่ายการเงินปีละครั้ง อะไหล่เบิกด้วยราคาทุนของคลัง และการปัดเศษใช้วิธีปัดครึ่งขึ้น (half-up) ที่หลักสตางค์ ตัวอย่างในข้อ 8.3 แสดงการคำนวณใบสั่งงานที่มีต้นทุน 4,350.50 บาท (435,050 สตางค์)

- การจัดประเภทภาษีซื้อของใบแจ้งหนี้ผู้ขาย (`DIRECT_EXEMPT`, `DIRECT_VATABLE` หรือ `COMMON`) ให้เป็นไปตาม BO-TAX-001 โดยภาษีซื้อที่ขอคืนไม่ได้ถือเป็นส่วนหนึ่งของต้นทุน
- งานที่อยู่ในระยะรับประกันหรือสัญญาบริการ ให้บันทึกนาทีแรงงานและต้นทุนผู้ขายเป็น 0 สตางค์ เพื่อให้ประวัติการซ่อมบำรุงครบถ้วน

### 6.3 Records and Retention / บันทึกและระยะเวลาจัดเก็บ

The CMMS keeps the asset record, acceptance records, PM and corrective work orders, calibration certificates, OOT records, the recall register with close-out reports, service contracts, loan records and decommissioning and data-wipe records. Vendor invoices, journals and other accounting documents are kept for at least 5 years under the Accounting Act B.E. 2543. Maintenance and calibration history is kept for the life of the asset and after disposal per the Hospital record-retention schedule.

ระบบ CMMS จัดเก็บทะเบียนเครื่องมือ บันทึกตรวจรับ ใบสั่งงาน PM และงานซ่อม ใบรับรองผลการสอบเทียบ บันทึก OOT ทะเบียนการเรียกคืนพร้อมรายงานปิดเรื่อง สัญญาบริการ บันทึกการยืมเครื่อง และบันทึกการปลดระวางและการลบข้อมูล ใบแจ้งหนี้ผู้ขาย รายการบัญชี และเอกสารประกอบการลงบัญชีอื่นให้เก็บไม่น้อยกว่า 5 ปีตามพระราชบัญญัติการบัญชี พ.ศ. 2543 ส่วนประวัติการบำรุงรักษาและสอบเทียบให้เก็บตลอดอายุการใช้งานของเครื่อง และหลังจำหน่ายออกให้เก็บตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล

## 7. KPIs and Monitoring / ตัวชี้วัดและการติดตาม

The Head of Biomedical Engineering reports the KPIs below every month to the Quality Department and the committee responsible for facility management and safety. Targets are Hospital policy. Overdue PM and calibration lists go to department heads every week, and the program is reviewed once a year.

หัวหน้าฝ่ายวิศวกรรมชีวการแพทย์รายงานตัวชี้วัดต่อไปนี้ทุกเดือนต่อฝ่ายคุณภาพและคณะกรรมการที่รับผิดชอบด้านการบริหารอาคารสถานที่และความปลอดภัย เป้าหมายเป็นไปตามนโยบายโรงพยาบาล รายการ PM และสอบเทียบที่เกินกำหนดส่งให้หัวหน้าหน่วยงานทุกสัปดาห์ และทบทวนแผนงานปีละครั้ง

| KPI / ตัวชี้วัด | Formula / สูตร | Target / เป้าหมาย |
|---|---|---|
| PM completion, all equipment / อัตราการทำ PM ตามแผน ทุกเครื่อง | PM completed on time ÷ PM scheduled / จำนวน PM ที่เสร็จตามกำหนด ÷ จำนวน PM ตามแผน | ≥ 95.00% (9,500 bps) |
| PM completion, High-risk / อัตราการทำ PM เครื่องมือความเสี่ยงสูง | Same, High-risk assets only / คำนวณเช่นเดียวกัน เฉพาะเครื่องความเสี่ยงสูง | 100% |
| Calibration on time / การสอบเทียบตามกำหนด | Calibrations done by due date ÷ calibrations due / จำนวนที่สอบเทียบทันกำหนด ÷ จำนวนที่ครบกำหนด | 100% |
| Mean time to repair (MTTR) / เวลาซ่อมเฉลี่ย | Total repair hours ÷ corrective work orders closed / ชั่วโมงซ่อมรวม ÷ จำนวนใบสั่งงานซ่อมที่ปิด | Trend by risk class / ติดตามแนวโน้มตามระดับความเสี่ยง |
| Equipment downtime / เวลาหยุดใช้งานของเครื่อง | Downtime hours per asset per month / ชั่วโมงหยุดใช้งานต่อเครื่องต่อเดือน | Trend, High-risk listed per asset / ติดตามแนวโน้ม เครื่องความเสี่ยงสูงรายงานรายเครื่อง |
| Cost-of-service ratio / อัตราส่วนค่าบำรุงรักษาต่อราคาทุน | Annual maintenance cost ÷ acquisition cost / ค่าบำรุงรักษาต่อปี ÷ ราคาทุน | Trend, input to replacement planning / ติดตามแนวโน้ม ใช้ประกอบแผนจัดหาทดแทน |

## 8. Worked Examples / ตัวอย่างการคำนวณ

### 8.1 PM Compliance / อัตราการทำ PM ตามแผน

In one month 300 PM work orders were scheduled and 285 were completed on time, which meets the ≥ 95.00% target exactly. With 284 completed the result would be 9,467 bps (94.67%, half-up) and below target. Of the 300 scheduled, 120 were High-risk and all 120 were completed on time, so High-risk compliance is 10,000 bps (100%).

```
pm_bps = completed_on_time × 10,000 ÷ scheduled = 285 × 10,000 ÷ 300 = 9,500 bps = 95.00%
```

ในหนึ่งเดือนมีใบสั่งงาน PM ตามแผน 300 ใบ และทำเสร็จตามกำหนด 285 ใบ คำนวณตามสูตรข้างต้นได้ 9,500 bps หรือ 95.00% ซึ่งผ่านเป้าหมาย ≥ 95.00% พอดี หากทำเสร็จเพียง 284 ใบ ผลจะเป็น 9,467 bps (94.67% ปัดครึ่งขึ้น) ซึ่งต่ำกว่าเป้าหมาย ทั้งนี้ ใน 300 ใบดังกล่าวเป็นเครื่องมือความเสี่ยงสูง 120 ใบ และทำเสร็จตามกำหนดครบทั้ง 120 ใบ อัตราของเครื่องมือความเสี่ยงสูงจึงเท่ากับ 10,000 bps (100%)

### 8.2 Cost-of-Service Ratio / อัตราส่วนค่าบำรุงรักษาต่อราคาทุน

Annual maintenance cost of an equipment group is THB 1,250,000.00 (125,000,000 satang) and its acquisition cost is THB 25,000,000.00 (2,500,000,000 satang). The ratio is reported per asset and per equipment group and supports the repair-or-replace decision in 5.10.

```
cos_bps = annual_maintenance_satang × 10,000 ÷ acquisition_cost_satang
        = 125,000,000 × 10,000 ÷ 2,500,000,000 = 500 bps = 5.00%
```

ค่าบำรุงรักษาต่อปีของกลุ่มเครื่องมือเท่ากับ 1,250,000.00 บาท (125,000,000 สตางค์) และราคาทุนเท่ากับ 25,000,000.00 บาท (2,500,000,000 สตางค์) คำนวณตามสูตรข้างต้นได้ 500 bps หรือ 5.00% อัตราส่วนนี้รายงานทั้งรายเครื่องและรายกลุ่มเครื่องมือ และใช้ประกอบการตัดสินใจซ่อมหรือจัดหาทดแทนตามข้อ 5.10

### 8.3 Work-Order Cost / ต้นทุนใบสั่งงาน

A corrective work order takes 90 labour minutes at THB 600.00 per hour (60,000 satang per hour) and uses parts costing THB 3,450.50 (345,050 satang); there is no vendor invoice. The total of THB 4,350.50 (435,050 satang) is posted to the cost center of the asset when the work order is `VERIFIED`.

```
labour_cost     = 90 × 60,000 ÷ 60 = 90,000 satang   (THB 900.00)
parts_cost      = 345,050 satang                     (THB 3,450.50)
work_order_cost = 90,000 + 345,050 = 435,050 satang  (THB 4,350.50)
```

ใบสั่งงานซ่อมใช้เวลาแรงงาน 90 นาที อัตรา 600.00 บาทต่อชั่วโมง (60,000 สตางค์ต่อชั่วโมง) และใช้อะไหล่มูลค่า 3,450.50 บาท (345,050 สตางค์) โดยไม่มีใบแจ้งหนี้จากผู้ขาย ค่าแรงเท่ากับ 900.00 บาท (90,000 สตางค์) รวมกับค่าอะไหล่เป็นต้นทุนใบสั่งงาน 4,350.50 บาท (435,050 สตางค์) ยอดนี้บันทึกเข้าศูนย์ต้นทุนของเครื่องเมื่อใบสั่งงานเป็นสถานะ `VERIFIED`

## 9. References / เอกสารอ้างอิง

- JCI 8th Ed., FMS chapter — medical equipment management (program, inventory, inspection, testing and maintenance, hazard notices and recalls). Chapter-level citation only; the measurable-element crosswalk is maintained by the Quality Department.
- HA Standards 5th Ed., Part II-3 — environment of care (equipment and utilities).
- Medical Device Act B.E. 2551 and Thai FDA device recall and field safety notices; Sanatorium Act B.E. 2541; Accounting Act B.E. 2543 (retention of accounting documents).
- ISO/IEC 17025 (calibration laboratory accreditation) with traceability to national standards (NIMT); IEC 62353 (recurrent electrical safety test of medical electrical equipment).
- Related SOPs: BO-GOV-001 (scope, Non-SaMD, AI assistant use), BO-MMU-001 (cold-chain storage), BO-PDPA-001 (data wipe, opaque notifications), BO-TAX-001 (input VAT attribution).

- มาตรฐาน JCI ฉบับที่ 8 หมวด FMS — การบริหารจัดการเครื่องมือแพทย์ (แผนงาน ทะเบียนเครื่องมือ การตรวจ ทดสอบ และบำรุงรักษา ประกาศแจ้งเตือนและการเรียกคืน) อ้างอิงระดับหมวดเท่านั้น ตารางเทียบข้อกำหนดย่อย (measurable element) ดูแลโดยฝ่ายคุณภาพ
- มาตรฐาน HA ฉบับที่ 5 ตอนที่ II-3 สิ่งแวดล้อมในการดูแลผู้ป่วย (เครื่องมือและระบบสาธารณูปโภค)
- พ.ร.บ.เครื่องมือแพทย์ พ.ศ. 2551 และประกาศเรียกคืนหรือแจ้งเตือนความปลอดภัยเครื่องมือแพทย์ของ อย. พ.ร.บ.สถานพยาบาล พ.ศ. 2541 และ พ.ร.บ.การบัญชี พ.ศ. 2543 (การเก็บรักษาเอกสารทางบัญชี)
- ISO/IEC 17025 (การรับรองห้องปฏิบัติการสอบเทียบ) และการสอบกลับได้ถึงมาตรฐานแห่งชาติ (สถาบันมาตรวิทยาแห่งชาติ) และ IEC 62353 (การทดสอบความปลอดภัยทางไฟฟ้าตามรอบของเครื่องมือแพทย์ที่ใช้ไฟฟ้า)
- เอกสารที่เกี่ยวข้อง: BO-GOV-001 (ขอบเขต Non-SaMD และการใช้ผู้ช่วย AI) BO-MMU-001 (การเก็บรักษาแบบลูกโซ่ความเย็น) BO-PDPA-001 (การลบข้อมูลและการแจ้งเตือนแบบไม่เปิดเผยรายละเอียด) BO-TAX-001 (การจัดประเภทภาษีซื้อ)

## 10. Revision History / ประวัติการแก้ไข

| Version / ฉบับที่ | Date / วันที่ | Change / รายละเอียด | Approved by / ผู้อนุมัติ |
|---|---|---|---|
| 1.0 | 2026-12-02 | Initial draft template | Document Control |
