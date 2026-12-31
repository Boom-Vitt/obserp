---
id: BO-MMU-001
title: Pharmacy Inventory Control — FEFO, Cold Chain 2–8 °C and Lot Recall
title_th: การควบคุมคลังยา — FEFO ระบบลูกโซ่ความเย็น 2–8 °C และการเรียกคืนยาตาม lot
standards: JCI 8th Ed. MMU (storage, recall); HA 5th Ed. II-6 (medication management system); Drug Act B.E. 2510
version: 1.0
effective: 2027-01-01
owner: Pharmacy Department (inventory) with Finance / ฝ่ายเภสัชกรรม (งานคลังยา) ร่วมกับฝ่ายการเงินและบัญชี
status: DRAFT-TEMPLATE
keywords: pharmacy inventory, คลังยา, FEFO, First Expired First Out, หมดอายุก่อนจ่ายก่อน, lot, วันหมดอายุ, near expiry, ยาใกล้หมดอายุ, cold chain, ลูกโซ่ความเย็น, ตู้เย็นยา, temperature excursion, อุณหภูมิออกนอกช่วง, data logger, quarantine, กักกัน, QUAR-EXP, QUAR-TEMP, lot recall, เรียกคืนยา, mock recall, TMT, goods receipt, รับยาเข้าคลัง, controlled substances, cycle count, ตรวจนับ, write-off, ตัดจำหน่าย
---

# BO-MMU-001 — Pharmacy Inventory Control — FEFO, Cold Chain 2–8 °C and Lot Recall / การควบคุมคลังยา — FEFO ระบบลูกโซ่ความเย็น 2–8 °C และการเรียกคืนยาตาม lot

## 1. Purpose / วัตถุประสงค์

This SOP sets the back-office rules for the medicine inventory that the Pharmacy Department holds in the ERP (obserp): receiving, storage, FEFO issue, expiry control, the 2–8 °C cold chain, lot recall logistics and stock accounting. The aim is that every unit in stock is traceable by lot and expiry date, stored within its labelled conditions, issued earliest-expiry first, and removed from use quickly when it expires, suffers a temperature excursion or is recalled, with the financial effect recorded in integer satang. It supports the medication storage and recall expectations of the JCI 8th Ed. MMU chapter and HA Standards 5th Ed. Part II-6, and the Hospital's duties under the Drug Act B.E. 2510. Time limits and percentages are Hospital policy targets unless a law is named.

เอกสารฉบับนี้กำหนดหลักเกณฑ์งานหลังบ้านสำหรับคลังยาของฝ่ายเภสัชกรรมในระบบ ERP (obserp) ครอบคลุมการรับยาเข้าคลัง การเก็บรักษา การจ่ายแบบ FEFO การควบคุมวันหมดอายุ ระบบลูกโซ่ความเย็น 2–8 °C การจัดการเรียกคืนยาตาม lot และการบัญชีสินค้าคงคลัง เพื่อให้ยาทุกหน่วยในคลังสอบย้อนได้ตาม lot และวันหมดอายุ เก็บรักษาตามสภาวะที่ฉลากกำหนด จ่ายรุ่นที่หมดอายุก่อนออกก่อน และถูกนำออกจากการใช้งานโดยเร็วเมื่อหมดอายุ อุณหภูมิออกนอกช่วง หรือถูกเรียกคืน พร้อมบันทึกผลกระทบทางการเงินเป็นจำนวนเต็มหน่วยสตางค์ เอกสารนี้รองรับข้อกำหนดด้านการเก็บรักษาและการเรียกคืนยาตามมาตรฐาน JCI ฉบับที่ 8 หมวด MMU และมาตรฐาน HA ฉบับที่ 5 ตอนที่ II-6 รวมถึงหน้าที่ของโรงพยาบาลตามพระราชบัญญัติยา พ.ศ. 2510 กำหนดเวลาและร้อยละในเอกสารเป็นเป้าหมายตามนโยบายโรงพยาบาล เว้นแต่จะอ้างถึงกฎหมายโดยตรง

## 2. Scope / ขอบเขต

This SOP applies to all medicines, vaccines and other pharmaceutical products stocked by the Pharmacy Department, in the central pharmacy store, satellite pharmacies, ward stock and emergency stock locations at every site. It covers inventory and back-office activities only: receiving, storage, FEFO, expiry, cold chain, recall logistics, counts and stock accounting. It binds pharmacists and pharmacy store staff, ward stock custodians, Procurement, Finance and Biomedical Engineering.

Out of scope: prescribing, dosing, substitution decisions, drug-interaction checks and patient counselling. These are clinical activities performed in the HIS/CPOE under the professional judgement of the physician and the pharmacist. The ERP holds no patient records and links stock movements only by an opaque encounter_ref (see BO-GOV-001).

เอกสารนี้ใช้กับยา วัคซีน และผลิตภัณฑ์ยาอื่นทุกรายการที่ฝ่ายเภสัชกรรมสำรองไว้ ทั้งในคลังยากลาง ห้องยาย่อย ยาสำรองบนหอผู้ป่วย และจุดสำรองยาฉุกเฉินในทุกสาขา โดยครอบคลุมเฉพาะงานคลังและงานหลังบ้าน ได้แก่ การรับ การเก็บรักษา FEFO วันหมดอายุ ลูกโซ่ความเย็น การจัดการเรียกคืน การตรวจนับ และการบัญชีสินค้าคงคลัง ผู้เกี่ยวข้องได้แก่ เภสัชกรและเจ้าหน้าที่คลังยา ผู้ดูแลยาสำรองของหน่วยงาน ฝ่ายจัดซื้อ ฝ่ายการเงินและบัญชี และฝ่ายวิศวกรรมชีวการแพทย์

นอกขอบเขต: การสั่งใช้ยา การกำหนดขนาดยา การตัดสินใจเปลี่ยนรายการยาทดแทน การตรวจสอบอันตรกิริยาระหว่างยา และการให้คำแนะนำผู้ป่วย เป็นงานทางคลินิกที่ทำในระบบ HIS/CPOE ภายใต้ดุลยพินิจทางวิชาชีพของแพทย์และเภสัชกร ระบบ ERP ไม่เก็บข้อมูลผู้ป่วย และเชื่อมรายการเคลื่อนไหวของยาด้วย encounter_ref แบบไม่ระบุตัวตนเท่านั้น (ดู BO-GOV-001)

## 3. Definitions / คำจำกัดความ

| Term / คำศัพท์ | Definition | คำจำกัดความ |
|---|---|---|
| FEFO | First Expired, First Out: the lot with the earliest expiry date is issued first | หมดอายุก่อน จ่ายก่อน คือการจ่าย lot ที่มีวันหมดอายุเร็วที่สุดออกก่อน |
| Lot | Manufacturer's batch identifier, recorded on every stock movement | รหัสรุ่นการผลิตของผู้ผลิต ซึ่งบันทึกกำกับทุกรายการเคลื่อนไหวของสต็อก |
| TMT code | Thai Medicines Terminology code, the key of the item master | รหัสยามาตรฐานของไทย (บัญชีข้อมูลยาและรหัสยามาตรฐานของไทย) ใช้เป็นรหัสหลักของทะเบียนรายการยา |
| Cold chain / ลูกโซ่ความเย็น | Unbroken storage and transport at 2–8 °C from the vendor to the point of issue | การเก็บรักษาและขนส่งที่อุณหภูมิ 2–8 °C อย่างต่อเนื่องตั้งแต่ผู้ขายจนถึงจุดจ่าย |
| `QUAR-EXP` | Quarantine location for expired stock; not dispensable | ตำแหน่งกักกันสำหรับยาหมดอายุ จ่ายไม่ได้ |
| `QUAR-TEMP` | Quarantine status for stock exposed to a temperature excursion, pending the pharmacist's decision | สถานะกักกันสำหรับยาที่ผ่านเหตุอุณหภูมิออกนอกช่วง รอผลพิจารณาของเภสัชกร |
| `QUAR-RECALL` | Quarantine location for recalled lots awaiting return or destruction | ตำแหน่งกักกันสำหรับ lot ที่ถูกเรียกคืน รอส่งคืนผู้ขายหรือทำลาย |
| encounter_ref | Opaque billing reference of a visit; carries no patient identity | เลขอ้างอิงทางการเงินของการรับบริการแต่ละครั้ง ไม่มีข้อมูลระบุตัวผู้ป่วย |

## 4. Roles and Responsibilities / บทบาทและหน้าที่

| Role / บทบาท | Responsibilities | หน้าที่ |
|---|---|---|
| Chief Pharmacist / หัวหน้าฝ่ายเภสัชกรรม | Owns this SOP; approves short-dated receipts, recall class, destruction and adjustments within authority | เป็นเจ้าของเอกสารนี้ อนุมัติการรับยาอายุสั้น ระดับการเรียกคืน การทำลาย และการปรับปรุงยอดตามอำนาจอนุมัติ |
| Inventory pharmacist / เภสัชกรงานคลังยา | Runs receiving, FEFO, near-expiry review, quarantine and recalls; evaluates temperature excursions | ดูแลการรับยา FEFO การทบทวนยาใกล้หมดอายุ การกักกัน และการเรียกคืน รวมถึงพิจารณาเหตุอุณหภูมิออกนอกช่วง |
| Pharmacy store staff / เจ้าหน้าที่คลังยา | Receive, put away, pick and count under pharmacist supervision; keep the temperature log | รับ จัดเก็บ หยิบ และตรวจนับภายใต้การกำกับของเภสัชกร และบันทึกอุณหภูมิ |
| Ward stock custodian / ผู้ดูแลยาสำรองของหน่วยงาน | Stores ward stock as labelled; returns near-expiry and recalled stock to the pharmacy | เก็บยาสำรองตามฉลาก และส่งคืนยาใกล้หมดอายุและยาที่ถูกเรียกคืนให้ฝ่ายเภสัชกรรม |
| Procurement / ฝ่ายจัดซื้อ | Purchase orders; return and exchange terms in vendor contracts | ออกใบสั่งซื้อ และกำหนดเงื่อนไขการคืนและแลกเปลี่ยนยาในสัญญากับผู้ขาย |
| Finance / ฝ่ายการเงินและบัญชี | Three-way match, stock valuation, witness of destruction, write-off journals, count observation | จับคู่เอกสารสามทาง ตีราคาสินค้าคงคลัง เป็นพยานการทำลาย บันทึกรายการตัดจำหน่าย และสังเกตการณ์การตรวจนับ |
| Biomedical Engineering / ฝ่ายวิศวกรรมชีวการแพทย์ | Maintains refrigerators and calibrates probes and loggers (BO-FMS-001) | บำรุงรักษาตู้เย็น และสอบเทียบหัววัดและ data logger (BO-FMS-001) |

## 5. Procedure / ขั้นตอนปฏิบัติ

### 5.1 Item Master and Storage Classes / ทะเบียนรายการยาและประเภทการจัดเก็บ

Every stocked item has one item-master record keyed by its TMT code. It holds the Hospital item code, description and pack unit as per TMT, lot-tracked and expiry-tracked flags (both mandatory for medicines), storage class, controlled-substance and high-alert flags (for segregation and labelling only), approved vendors and the tax code under BO-TAX-001. A new item or a change of storage class is entered by one pharmacist and approved by a second. Each ERP storage location carries one storage class, and the ERP rejects put-away into a location of a different class.

ยาทุกรายการที่สำรองต้องมีทะเบียนรายการยา (item master) หนึ่งรายการ โดยใช้รหัส TMT เป็นรหัสหลัก ประกอบด้วย รหัสรายการของโรงพยาบาล ชื่อรายการและหน่วยบรรจุตาม TMT การกำหนดให้ติดตาม lot และวันหมดอายุ (บังคับทั้งสองอย่างสำหรับยา) ประเภทการจัดเก็บ การระบุว่าเป็นยาควบคุมหรือยาความเสี่ยงสูง (ใช้เพื่อการแยกเก็บและติดฉลากเท่านั้น) ผู้ขายที่อนุมัติ และรหัสภาษีตาม BO-TAX-001 การเพิ่มรายการใหม่หรือเปลี่ยนประเภทการจัดเก็บต้องบันทึกโดยเภสัชกรหนึ่งคนและอนุมัติโดยเภสัชกรอีกคน ตำแหน่งจัดเก็บแต่ละแห่งใน ERP มีประเภทการจัดเก็บเพียงประเภทเดียว และระบบไม่ยอมให้จัดเก็บยาเข้าตำแหน่งที่ต่างประเภท

| Storage class / ประเภทการจัดเก็บ | Condition / สภาวะ | Control / การควบคุม |
|---|---|---|
| Ambient / อุณหภูมิห้อง | As labelled / ตามฉลาก | Room temperature and humidity log / บันทึกอุณหภูมิและความชื้นของห้อง |
| Cool / ที่เย็น | As labelled / ตามฉลาก | Cool room with logger / ห้องเย็นพร้อมเครื่องบันทึกอุณหภูมิ |
| Cold chain / ลูกโซ่ความเย็น | 2–8 °C | Refrigerator with continuous logger and alarm (5.5) / ตู้เย็นเก็บยาพร้อม data logger และสัญญาณเตือน (ข้อ 5.5) |
| Frozen / แช่แข็ง | As labelled / ตามฉลาก | Freezer with continuous logger and alarm / ตู้แช่แข็งพร้อม data logger และสัญญาณเตือน |
| Controlled / ยาควบคุม | As labelled, double lock / ตามฉลาก และล็อกสองชั้น | Restricted access and shift count (5.9) / จำกัดผู้เข้าถึงและตรวจนับทุกเวร (ข้อ 5.9) |

### 5.2 Goods Receipt / การรับยาเข้าคลัง

The Pharmacy Department receives stock only against an approved purchase order, and a pharmacist checks every delivery before it becomes usable stock.

1. Check vendor, item (TMT code), quantity, lot number, expiry date and package integrity against the purchase order and delivery note, plus the certificate of analysis where required.
2. Hospital policy: reject a lot with less than 12 months of remaining shelf life unless the Chief Pharmacist approves; the approval and reason are recorded on the goods receipt.
3. Cold-chain deliveries are checked against the transporter's temperature logger before acceptance; if it shows readings outside 2–8 °C, the delivery is refused or held as `QUAR-TEMP` (5.6). Accepted cold-chain items are put away within 30 minutes of receipt (Hospital policy), and the ERP records both times.
4. The goods receipt posts quantity, lot and expiry date; Finance pays the invoice after a three-way match of purchase order, goods receipt and invoice.

ฝ่ายเภสัชกรรมรับยาเข้าคลังเฉพาะรายการที่มีใบสั่งซื้อซึ่งอนุมัติแล้ว และเภสัชกรต้องตรวจรับทุกครั้งก่อนที่ยาจะเป็นสต็อกพร้อมใช้

1. ตรวจผู้ขาย รายการยา (รหัส TMT) จำนวน เลข lot วันหมดอายุ และสภาพบรรจุภัณฑ์ เทียบกับใบสั่งซื้อและใบส่งของ รวมถึงใบรับรองผลการวิเคราะห์ (certificate of analysis) ในรายการที่กำหนด
2. นโยบายโรงพยาบาล: ไม่รับ lot ที่มีอายุคงเหลือน้อยกว่า 12 เดือน เว้นแต่หัวหน้าฝ่ายเภสัชกรรมอนุมัติ โดยบันทึกการอนุมัติและเหตุผลไว้ในใบรับสินค้า
3. ยาในระบบลูกโซ่ความเย็น (cold chain) ต้องตรวจข้อมูลจากเครื่องบันทึกอุณหภูมิของผู้ขนส่งก่อนรับ หากพบค่าอยู่นอกช่วง 2–8 °C ให้ปฏิเสธการรับ หรือรับไว้ในสถานะ `QUAR-TEMP` (ข้อ 5.6) ยาที่รับแล้วต้องจัดเก็บเข้าตู้ภายใน 30 นาทีนับจากเวลารับ (นโยบายโรงพยาบาล) โดย ERP บันทึกเวลาทั้งสองจุด
4. ใบรับสินค้าบันทึกจำนวน lot และวันหมดอายุ ฝ่ายการเงินจ่ายชำระเมื่อจับคู่ใบสั่งซื้อ ใบรับสินค้า และใบแจ้งหนี้ครบสามทาง (three-way match)

### 5.3 FEFO Issue and Override / การจ่ายแบบ FEFO และการ override

FEFO (First Expired, First Out) applies to every issue, transfer and replenishment pick.

- The ERP always proposes the lot with the earliest expiry date, and staff scan the lot barcode at the pick to confirm it. On the shelf, the earliest-expiring stock sits at the front and new receipts behind it.
- Picking any other lot is an override and needs a reason code (proposed lot damaged, lot under investigation, lot not physically accessible, specific lot requested by a pharmacist). Overrides are listed for the Chief Pharmacist every month.
- The ERP blocks issue from lots that are expired, quarantined or frozen for recall.
- Ward stock returned to the pharmacy re-enters stock with its original lot and expiry date only after a pharmacist confirms it is fit to restock, which is a professional decision.

หลัก FEFO (First Expired, First Out — หมดอายุก่อน จ่ายก่อน) ใช้กับการเบิกจ่าย การโอนย้าย และการหยิบเติมยาทุกรายการ

- ERP เสนอ lot ที่มีวันหมดอายุเร็วที่สุดเสมอ และเจ้าหน้าที่สแกนบาร์โค้ด lot ขณะหยิบเพื่อยืนยัน บนชั้นวางให้วางยาที่หมดอายุก่อนไว้ด้านหน้า และยาที่รับเข้าใหม่ไว้ด้านหลัง
- การหยิบ lot อื่นถือเป็นการ override ต้องระบุรหัสเหตุผล (lot ที่ระบบเสนอชำรุด lot อยู่ระหว่างตรวจสอบ lot หยิบไม่ได้ทางกายภาพ หรือเภสัชกรระบุ lot เฉพาะ) และรายการ override สรุปเสนอหัวหน้าฝ่ายเภสัชกรรมทุกเดือน
- ERP ไม่ยอมให้เบิกจ่ายจาก lot ที่หมดอายุ ถูกกักกัน หรือถูกระงับเพื่อเรียกคืน
- ยาสำรองที่หน่วยงานส่งคืนจะกลับเข้าสต็อกด้วย lot และวันหมดอายุเดิมได้ต่อเมื่อเภสัชกรยืนยันว่าเหมาะสมที่จะนำกลับมาใช้ ซึ่งเป็นการตัดสินใจทางวิชาชีพ

### 5.4 Near-Expiry Bands and Expired Stock / ช่วงยาใกล้หมดอายุและยาหมดอายุ

A daily ERP job computes the days to expiry (expiry date minus today) of every lot and assigns the band in the table below (Hospital policy); a lot is expired from the day after its expiry date. The inventory pharmacist reviews the near-expiry list every month. Expired stock is destroyed with two witnesses, a pharmacist and a Finance representative, who sign the destruction record (item, lot, quantity, value in satang, method and date); Finance then posts the write-off journal (8.1).

ทุกวัน ERP คำนวณจำนวนวันก่อนหมดอายุ (วันหมดอายุ ลบ วันที่ปัจจุบัน) ของทุก lot และจัดช่วงตามตารางด้านล่าง (นโยบายโรงพยาบาล) โดยถือว่า lot หมดอายุตั้งแต่วันถัดจากวันหมดอายุ เภสัชกรงานคลังยาทบทวนรายการยาใกล้หมดอายุทุกเดือน ยาหมดอายุต้องทำลายโดยมีพยานสองคน คือเภสัชกรและผู้แทนฝ่ายการเงิน ลงนามในบันทึกการทำลาย (รายการ lot จำนวน มูลค่าเป็นสตางค์ วิธีทำลาย และวันที่) จากนั้นฝ่ายบัญชีบันทึกรายการตัดจำหน่าย (ข้อ 8.1)

| Band / ช่วง | Days to expiry / จำนวนวันก่อนหมดอายุ | Action / การดำเนินการ |
|---|---|---|
| Amber, near expiry / สีเหลืองอำพัน ใกล้หมดอายุ | ≤ 180 days / ≤ 180 วัน | Try vendor exchange or return, or inter-ward transfer / ประสานแลกเปลี่ยนหรือคืนผู้ขาย หรือโอนระหว่างหอผู้ป่วย |
| Orange / สีส้ม | ≤ 90 days / ≤ 90 วัน | Return to vendor per contract, or move to a fast-moving location / คืนผู้ขายตามสัญญา หรือย้ายไปจุดที่มีอัตราการใช้สูง |
| Red / สีแดง | ≤ 30 days / ≤ 30 วัน | Remove from dispensing locations / นำออกจากจุดจ่ายยา |
| Expired / หมดอายุ | Past the expiry date / เลยวันหมดอายุแล้ว | Move to `QUAR-EXP`; not dispensable; destroy with two witnesses and write off / ย้ายเข้า `QUAR-EXP` จ่ายไม่ได้ ทำลายโดยมีพยานสองคน และตัดจำหน่าย |

### 5.5 Cold-Chain Storage 2–8 °C / การเก็บรักษายาในระบบลูกโซ่ความเย็น 2–8 °C

Cold-chain items are kept at 2–8 °C in pharmaceutical refrigerators that are registered assets in the CMMS.

- Each refrigerator has a continuous data logger with a local and remote alarm, and staff also read and sign the temperature log at least twice daily, at the start and end of the day (current, minimum and maximum).
- Alarm thresholds are set at the limits of the 2–8 °C range and reach the pharmacist on duty 24 hours a day; door-open alarms are enabled. Logger probes and thermometers are calibrated under BO-FMS-001 and carry a valid green sticker.
- Refrigerators are on the emergency power circuit. A designated backup refrigerator is kept ready, and stock is moved to it when a unit fails or power cannot be restored.
- Door-open discipline: open briefly, do not overfill, keep stock away from the walls, and never store food or specimens.

ยาในระบบลูกโซ่ความเย็น (cold chain) ต้องเก็บที่อุณหภูมิ 2–8 °C ในตู้เย็นเก็บยาซึ่งขึ้นทะเบียนเป็นสินทรัพย์ใน CMMS

- ตู้เย็นทุกตู้ติดตั้ง data logger บันทึกอุณหภูมิต่อเนื่องพร้อมสัญญาณเตือนทั้งที่ตู้และระยะไกล และเจ้าหน้าที่ต้องอ่านค่าและลงชื่อในแบบบันทึกอุณหภูมิอย่างน้อยวันละสองครั้ง คือต้นวันและสิ้นวัน (ค่าปัจจุบัน ค่าต่ำสุด และค่าสูงสุด)
- ตั้งค่าสัญญาณเตือนที่ขอบเขตของช่วง 2–8 °C โดยแจ้งถึงเภสัชกรเวรตลอด 24 ชั่วโมง และเปิดใช้สัญญาณเตือนประตูเปิดค้าง หัววัดของ data logger และเทอร์โมมิเตอร์ต้องผ่านการสอบเทียบตาม BO-FMS-001 และมีสติกเกอร์สีเขียวที่ยังไม่เลยกำหนด
- ตู้เย็นต้องต่อกับวงจรไฟฟ้าสำรองฉุกเฉิน และมีตู้เย็นสำรองที่กำหนดไว้พร้อมใช้ เมื่อตู้ขัดข้องหรือไฟฟ้ายังไม่กลับมา ให้ย้ายยาไปตู้สำรอง
- วินัยการเปิดประตู: เปิดเท่าที่จำเป็น ไม่บรรจุยาแน่นเกินไป วางยาไม่ชิดผนังตู้ และห้ามเก็บอาหารหรือสิ่งส่งตรวจ

### 5.6 Temperature Excursion / เหตุอุณหภูมิออกนอกช่วง

Any reading outside 2–8 °C is a temperature excursion, whether it is found on the data logger, the manual log or a transport logger.

1. Move the affected stock to `QUAR-TEMP` status at once: do not use, do not discard. Keep it at 2–8 °C in a working refrigerator, labelled as quarantined.
2. Record the start and end time, duration, minimum and maximum temperature, refrigerator asset tag, and the lots and quantities affected.
3. A pharmacist evaluates the event using the manufacturer's stability data and decides to release or destroy each lot. This is a professional decision: the ERP records only the outcome and its document reference, and blocks dispensing and issue from the quarantined lots until the pharmacist releases them.
4. Lots to be destroyed follow 5.4 with the reason code temperature excursion. An equipment fault is raised as a work order to Biomedical Engineering (BO-FMS-001), and the event is reported to the Quality Department.

ค่าอุณหภูมิที่อ่านได้นอกช่วง 2–8 °C ทุกกรณีถือเป็นเหตุอุณหภูมิออกนอกช่วง ไม่ว่าจะพบจาก data logger แบบบันทึกด้วยมือ หรือเครื่องบันทึกระหว่างขนส่ง

1. ย้ายยาที่ได้รับผลกระทบเข้าสถานะ `QUAR-TEMP` ทันที ห้ามใช้และห้ามทิ้ง ให้เก็บไว้ที่ 2–8 °C ในตู้เย็นที่ใช้งานได้ พร้อมติดป้ายกักกัน
2. บันทึกเวลาเริ่มและสิ้นสุด ระยะเวลา อุณหภูมิต่ำสุดและสูงสุด รหัสสินทรัพย์ของตู้เย็น รวมถึง lot และจำนวนที่ได้รับผลกระทบ
3. เภสัชกรประเมินเหตุการณ์โดยใช้ข้อมูลความคงสภาพจากผู้ผลิต และตัดสินใจว่าจะปล่อยใช้หรือทำลายแต่ละ lot ซึ่งเป็นการตัดสินใจทางวิชาชีพ ERP บันทึกเพียงผลการตัดสินใจและเลขอ้างอิงเอกสาร และไม่ยอมให้จ่ายหรือเบิกจาก lot ที่ถูกกักกันจนกว่าเภสัชกรจะปล่อยสถานะ
4. lot ที่ต้องทำลายให้ดำเนินการตามข้อ 5.4 โดยใช้รหัสเหตุผลอุณหภูมิออกนอกช่วง หากเกิดจากเครื่องขัดข้อง ให้เปิดใบสั่งงานถึงฝ่ายวิศวกรรมชีวการแพทย์ (BO-FMS-001) และรายงานเหตุการณ์ต่อฝ่ายคุณภาพ

### 5.7 Lot Recall — Classes and Quarantine / การเรียกคืนยาตาม lot — ระดับและการกักกัน

Recall sources are the manufacturer or distributor, Thai FDA recall announcements and internal quality complaints. The inventory pharmacist registers each recall in the ERP with its source, notice reference, TMT code, lots, class and time received. The class stated by the source is used; where none is stated, the Chief Pharmacist assigns it. The time limits in the table are Hospital policy and run from receipt of the notice.

1. Freeze: on registration the ERP blocks the recalled lot for issue, dispensing picks and transfers other than to quarantine.
2. Trace: the ERP lot-trace report lists the on-hand quantity by location and all issue transactions by department and encounter_ref (opaque).
3. Quarantine: stock is collected from every location on the report, including ward stock and emergency stock, into `QUAR-RECALL`, where it is segregated and labelled.
4. Clinical hand-off: the clinical team uses the encounter_ref list to identify and contact patients inside the HIS. Whether and how patients are contacted is a clinical decision; it is not made or stored in the ERP.

แหล่งที่มาของการเรียกคืนได้แก่ ผู้ผลิตหรือผู้จัดจำหน่าย ประกาศเรียกคืนของ อย. และข้อร้องเรียนด้านคุณภาพภายใน เภสัชกรงานคลังยาลงทะเบียนการเรียกคืนทุกครั้งใน ERP โดยระบุแหล่งที่มา เลขที่หนังสือ รหัส TMT lot ระดับ และเวลาที่ได้รับแจ้ง ระดับให้ใช้ตามที่แหล่งที่มาระบุ หากไม่ระบุให้หัวหน้าฝ่ายเภสัชกรรมเป็นผู้กำหนด กำหนดเวลาในตารางเป็นนโยบายโรงพยาบาล และนับจากเวลาที่ได้รับแจ้ง

1. ระงับ: เมื่อลงทะเบียนแล้ว ERP ระงับ lot ที่ถูกเรียกคืน ทำให้เบิกจ่าย หยิบจ่าย และโอนย้ายไม่ได้ ยกเว้นการโอนเข้าตำแหน่งกักกัน
2. สอบย้อน: รายงาน lot-trace ของ ERP แสดงยอดคงเหลือแยกตามตำแหน่ง และรายการเบิกจ่ายทั้งหมดแยกตามหน่วยงานและ encounter_ref (ไม่ระบุตัวตน)
3. กักกัน: รวบรวมยาจากทุกตำแหน่งในรายงาน รวมถึงยาสำรองบนหอผู้ป่วยและยาฉุกเฉิน เข้า `QUAR-RECALL` โดยแยกเก็บและติดป้าย
4. ส่งต่อข้อมูลให้ทีมคลินิก: ทีมผู้ดูแลผู้ป่วยใช้รายการ encounter_ref เพื่อระบุและติดต่อผู้ป่วยภายในระบบ HIS การจะติดต่อผู้ป่วยหรือไม่และอย่างไรเป็นการตัดสินใจทางคลินิก ซึ่งไม่ได้ทำหรือจัดเก็บใน ERP

| Class / ระดับ | Time limit / กำหนดเวลา |
|---|---|
| Class I, serious risk / ระดับ I ความเสี่ยงร้ายแรง | Lot frozen in the ERP within 1 hour; all locations physically quarantined within 24 hours / ระงับ lot ใน ERP ภายใน 1 ชั่วโมง และกักกันยาจากทุกตำแหน่งภายใน 24 ชั่วโมง |
| Class II / ระดับ II | Quarantine completed within 48 hours / กักกันให้เสร็จภายใน 48 ชั่วโมง |
| Class III / ระดับ III | Quarantine completed within 5 business days / กักกันให้เสร็จภายใน 5 วันทำการ |

### 5.8 Recall Reconciliation, Vendor Return and Mock Recall / การกระทบยอด การคืนผู้ขาย และการซ้อมเรียกคืน

A recall is closed only after the quantity of the lot is reconciled.

```
variance = received − issued − on-hand − returned     (must be 0)
```

- received = total quantity of the lot on goods receipts; issued = quantity dispensed or consumed and not recoverable; returned = quantity brought back from wards and departments into `QUAR-RECALL`; on-hand = quantity counted at pharmacy storage locations.
- A variance other than 0 is recounted and investigated, and any adjustment is approved under 5.10.
- Quarantined stock is returned to the vendor with a return document by lot, and Finance matches the vendor's credit note to it; stock the vendor does not take back is destroyed under 5.4. The inventory pharmacist then sends a close-out report to the Chief Pharmacist and the Quality Department.
- A mock recall drill is run at least once a year; the target is 100% of on-hand stock located within 4 hours.

การเรียกคืนจะปิดเรื่องได้ต่อเมื่อกระทบยอดจำนวนของ lot ครบถ้วนตามสูตรข้างต้น โดยผลต่าง (variance) ต้องเท่ากับ 0

- received คือจำนวนรับเข้าทั้งหมดของ lot ตามใบรับสินค้า issued คือจำนวนที่จ่ายหรือใช้ไปแล้วและเรียกคืนไม่ได้ returned คือจำนวนที่รับคืนจากหอผู้ป่วยและหน่วยงานเข้า `QUAR-RECALL` และ on-hand คือจำนวนที่ตรวจนับได้ ณ ตำแหน่งจัดเก็บของฝ่ายเภสัชกรรม
- หากผลต่างไม่เท่ากับ 0 ให้ตรวจนับซ้ำและสอบสวนหาสาเหตุ การปรับปรุงยอดต้องอนุมัติตามข้อ 5.10
- ยาที่กักกันส่งคืนผู้ขายพร้อมเอกสารส่งคืนที่ระบุ lot และฝ่ายการเงินจับคู่ใบลดหนี้ของผู้ขายกับเอกสารดังกล่าว ยาที่ผู้ขายไม่รับคืนให้ทำลายตามข้อ 5.4 จากนั้นเภสัชกรงานคลังยาส่งรายงานปิดเรื่องให้หัวหน้าฝ่ายเภสัชกรรมและฝ่ายคุณภาพ
- ซ้อมเรียกคืนยา (mock recall) อย่างน้อยปีละ 1 ครั้ง เป้าหมายคือค้นพบยาคงเหลือครบ 100% ภายใน 4 ชั่วโมง

### 5.9 Controlled Substances / ยาเสพติดให้โทษและวัตถุออกฤทธิ์

Controlled substances are subject to the storage and accounting obligations of the Narcotics Code B.E. 2564 as well as this SOP. The pharmacist in charge maintains the statutory registers and reports; their detail follows current regulation — verify with the Chief Pharmacist.

- Storage is double-locked, with keys or access codes held by designated pharmacists and an access log.
- Stock is counted at every shift handover by the outgoing and incoming staff together and compared with the ERP balance by lot. Any discrepancy is escalated to the Chief Pharmacist on the same day and investigated.
- Every receipt, issue, return and destruction is posted in the ERP by lot and confirmed by a second person.
- Expired or damaged controlled stock stays under double lock in a `QUAR-EXP` location until it is destroyed under the legally required procedure.

ยาเสพติดให้โทษและวัตถุออกฤทธิ์ (controlled substances) ต้องปฏิบัติตามหน้าที่ด้านการเก็บรักษาและการจัดทำบัญชีตามประมวลกฎหมายยาเสพติด พ.ศ. 2564 ควบคู่กับเอกสารฉบับนี้ เภสัชกรผู้รับผิดชอบเป็นผู้จัดทำบัญชีและรายงานตามกฎหมาย โดยรายละเอียดให้เป็นไปตามกฎระเบียบที่ใช้บังคับในปัจจุบัน ซึ่งต้องตรวจสอบกับหัวหน้าฝ่ายเภสัชกรรม

- จัดเก็บในที่ล็อกสองชั้น โดยกุญแจหรือรหัสเข้าถึงอยู่กับเภสัชกรที่ได้รับมอบหมาย และมีบันทึกการเข้าถึง
- ตรวจนับทุกครั้งที่ส่งเวร โดยผู้ส่งเวรและผู้รับเวรนับร่วมกันและเทียบกับยอดใน ERP ตาม lot หากพบยอดไม่ตรง ให้รายงานหัวหน้าฝ่ายเภสัชกรรมภายในวันเดียวกันและสอบสวนหาสาเหตุ
- การรับ จ่าย รับคืน และทำลายทุกรายการต้องบันทึกใน ERP ตาม lot และยืนยันโดยบุคคลที่สอง
- ยาควบคุมที่หมดอายุหรือชำรุด ให้เก็บในตำแหน่ง `QUAR-EXP` ภายในที่ล็อกสองชั้น จนกว่าจะทำลายตามขั้นตอนที่กฎหมายกำหนด

### 5.10 Cycle Counts, Adjustments and Valuation / การตรวจนับ การปรับปรุงยอด และการตีราคาสินค้าคงคลัง

Stock accuracy is maintained by cycle counts through the year and a full count at year-end observed by Finance.

- Counts are blind: the counter sees item, lot and location but not the system quantity. A variance is recounted by a second person before any adjustment, and the person who counts never approves the adjustment.
- Adjustments and write-offs are approved by value per item and lot (Hospital policy): up to THB 10,000.00 (1,000,000 satang) by the Chief Pharmacist with the Finance Manager; up to THB 100,000.00 (10,000,000 satang) by the CFO; above that by the Executive Committee.
- Inventory is carried at cost in integer satang under the Hospital's accounting policy. A write-off uses the unit cost carried for the lot and a reason code: expired, temperature excursion, damaged, recall not credited or count variance. At month-end Finance reviews near-expiry and slow-moving stock for any allowance the accounting policy requires.

ความถูกต้องของสต็อกควบคุมด้วยการตรวจนับหมุนเวียน (cycle count) ตลอดปี และการตรวจนับทั้งคลังเมื่อสิ้นปีโดยมีฝ่ายการเงินสังเกตการณ์

- การตรวจนับเป็นแบบ blind count คือผู้นับเห็นรายการ lot และตำแหน่ง แต่ไม่เห็นยอดในระบบ หากมีผลต่างต้องให้บุคคลที่สองนับซ้ำก่อนปรับปรุงยอด และผู้ตรวจนับต้องไม่เป็นผู้อนุมัติการปรับปรุงยอด
- การปรับปรุงยอดและการตัดจำหน่ายอนุมัติตามมูลค่าต่อรายการและ lot (นโยบายโรงพยาบาล) ดังนี้ ไม่เกิน 10,000.00 บาท (1,000,000 สตางค์) โดยหัวหน้าฝ่ายเภสัชกรรมร่วมกับผู้จัดการฝ่ายการเงิน ไม่เกิน 100,000.00 บาท (10,000,000 สตางค์) โดย CFO และเกินกว่านั้นโดยคณะกรรมการบริหาร
- สินค้าคงคลังบันทึกด้วยราคาทุนเป็นจำนวนเต็มหน่วยสตางค์ตามนโยบายการบัญชีของโรงพยาบาล การตัดจำหน่ายใช้ต้นทุนต่อหน่วยที่บันทึกไว้ของ lot นั้น พร้อมรหัสเหตุผล ได้แก่ หมดอายุ อุณหภูมิออกนอกช่วง ชำรุด เรียกคืนแต่ไม่ได้รับใบลดหนี้ หรือผลต่างจากการตรวจนับ และทุกสิ้นเดือนฝ่ายการเงินทบทวนยาใกล้หมดอายุและยาเคลื่อนไหวช้าเพื่อพิจารณาตั้งค่าเผื่อตามนโยบายการบัญชี

## 6. ERP Controls and Records / การควบคุมในระบบ ERP และบันทึก

### 6.1 System Controls / การควบคุมในระบบ

- Lot and expiry date are mandatory on every goods receipt line, and a lot with less than 12 months of remaining shelf life cannot be received without the Chief Pharmacist's approval.
- Every pick starts from the FEFO lot proposal, and an override requires a reason code. Issue and dispensing picks are blocked for expired lots, lots frozen for recall and stock in `QUAR-EXP`, `QUAR-TEMP` or `QUAR-RECALL`; releasing `QUAR-TEMP` needs the pharmacist role and a document reference.
- The storage class of the item must match that of the put-away location. Duties are segregated: ordering and receiving, counting and approving, and entering and approving master data are done by different users.
- Lot status changes, expiry date edits and adjustments are written to the audit trail with user, time and before/after values.

- เลข lot และวันหมดอายุเป็นข้อมูลบังคับในทุกบรรทัดของใบรับสินค้า และ lot ที่มีอายุคงเหลือน้อยกว่า 12 เดือนรับเข้าไม่ได้หากไม่มีการอนุมัติจากหัวหน้าฝ่ายเภสัชกรรม
- การหยิบทุกครั้งเริ่มจาก lot ที่ระบบเสนอตามหลัก FEFO และการ override ต้องระบุรหัสเหตุผล ระบบไม่ยอมให้เบิกจ่ายหรือหยิบจ่ายจาก lot ที่หมดอายุ lot ที่ถูกระงับเพื่อเรียกคืน และสต็อกใน `QUAR-EXP`, `QUAR-TEMP` หรือ `QUAR-RECALL` การปล่อยสถานะ `QUAR-TEMP` ต้องใช้สิทธิ์เภสัชกรและมีเลขอ้างอิงเอกสาร
- ประเภทการจัดเก็บของรายการยาต้องตรงกับประเภทของตำแหน่งที่จัดเก็บ และมีการแบ่งแยกหน้าที่ โดยการสั่งซื้อกับการรับ การตรวจนับกับการอนุมัติ และการบันทึกกับการอนุมัติข้อมูลหลัก ต้องทำโดยผู้ใช้คนละคน
- การเปลี่ยนสถานะ lot การแก้ไขวันหมดอายุ และการปรับปรุงยอด ถูกบันทึกใน audit trail พร้อมผู้ใช้ เวลา และค่าก่อน–หลัง

### 6.2 Data Minimisation and Records / ข้อมูลที่ ERP จัดเก็บและการเก็บรักษาบันทึก

The ERP inventory holds only the TMT code, lot, expiry date, quantity, location, cost center, payer type, opaque encounter_ref and satang amounts; it holds no patient identity, prescription detail or clinical note. The lot-trace report is restricted to the pharmacist role and is handed to the clinical team inside the Hospital's own systems, never through Gmail or Drive, and e-mail notifications are opaque deep links (BO-PDPA-001). Goods receipts, vendor invoices, credit notes, destruction records that support a write-off and inventory journals are accounting documents kept for at least 5 years under the Accounting Act B.E. 2543. Temperature logs, excursion records, recall files, count sheets and mock recall reports are kept per the Hospital record-retention schedule, and controlled-substance registers per current regulation — verify with the Chief Pharmacist.

ระบบสินค้าคงคลังของ ERP เก็บเฉพาะรหัส TMT lot วันหมดอายุ จำนวน ตำแหน่ง ศูนย์ต้นทุน ประเภทผู้ชำระเงิน encounter_ref แบบไม่ระบุตัวตน และจำนวนเงินหน่วยสตางค์ โดยไม่เก็บข้อมูลระบุตัวผู้ป่วย รายละเอียดคำสั่งใช้ยา หรือบันทึกทางคลินิก รายงาน lot-trace จำกัดสิทธิ์เฉพาะเภสัชกร และส่งต่อให้ทีมผู้ดูแลผู้ป่วยภายในระบบของโรงพยาบาลเท่านั้น ห้ามส่งผ่าน Gmail หรือ Drive ส่วนอีเมลแจ้งเตือนเป็นลิงก์แบบไม่เปิดเผยรายละเอียด (BO-PDPA-001) ใบรับสินค้า ใบแจ้งหนี้ผู้ขาย ใบลดหนี้ บันทึกการทำลายที่ใช้ประกอบการตัดจำหน่าย และรายการบัญชีสินค้าคงคลัง เป็นเอกสารประกอบการลงบัญชี ต้องเก็บไม่น้อยกว่า 5 ปีตามพระราชบัญญัติการบัญชี พ.ศ. 2543 ส่วนแบบบันทึกอุณหภูมิ บันทึกเหตุอุณหภูมิออกนอกช่วง แฟ้มการเรียกคืน ใบตรวจนับ และรายงานการซ้อมเรียกคืน ให้เก็บตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล และบัญชียาเสพติดให้โทษและวัตถุออกฤทธิ์ให้เก็บตามกฎระเบียบที่ใช้บังคับในปัจจุบัน โดยตรวจสอบกับหัวหน้าฝ่ายเภสัชกรรม

## 7. KPIs and Monitoring / ตัวชี้วัดและการติดตาม

The Chief Pharmacist reports the KPIs below every month to the Pharmacy and Therapeutics Committee and to Finance. Targets are Hospital policy; where no figure is shown, the target is set each year by the Chief Pharmacist and the CFO.

หัวหน้าฝ่ายเภสัชกรรมรายงานตัวชี้วัดต่อไปนี้ทุกเดือนต่อคณะกรรมการเภสัชกรรมและการบำบัด และฝ่ายการเงินและบัญชี เป้าหมายเป็นไปตามนโยบายโรงพยาบาล รายการที่ไม่ได้ระบุตัวเลขให้หัวหน้าฝ่ายเภสัชกรรมและ CFO กำหนดเป้าหมายเป็นรายปี

| KPI / ตัวชี้วัด | Formula / สูตร | Target / เป้าหมาย |
|---|---|---|
| Expired-stock write-off / มูลค่ายาหมดอายุที่ตัดจำหน่าย | Write-off value ÷ average inventory value, in bps / มูลค่าตัดจำหน่าย ÷ มูลค่าสินค้าคงคลังเฉลี่ย หน่วย bps | Set each year / กำหนดรายปี |
| Cold-chain excursions / เหตุอุณหภูมิออกนอกช่วง | Number of excursion events per month / จำนวนเหตุต่อเดือน | Every event closed with a pharmacist decision / ทุกเหตุปิดด้วยผลพิจารณาของเภสัชกร |
| Recall quarantine on time / การกักกันยาเรียกคืนทันกำหนด | Recalls quarantined within the class time limit ÷ recalls received / จำนวนที่กักกันทันกำหนดของระดับ ÷ จำนวนการเรียกคืนที่ได้รับ | 100% |
| Mock recall / การซ้อมเรียกคืน | On-hand located within 4 hours ÷ on-hand of the drill lot / จำนวนที่ค้นพบภายใน 4 ชั่วโมง ÷ ยอดคงเหลือของ lot ที่ซ้อม | 100% |
| FEFO override rate / อัตราการ override FEFO | Overridden pick lines ÷ total pick lines, in bps / จำนวนบรรทัดที่ override ÷ จำนวนบรรทัดหยิบทั้งหมด หน่วย bps | Set each year / กำหนดรายปี |
| Stock accuracy / ความแม่นยำของสต็อก | Count lines with zero variance ÷ count lines counted / จำนวนบรรทัดที่นับตรง ÷ จำนวนบรรทัดที่ตรวจนับ | Set each year / กำหนดรายปี |

## 8. Worked Examples / ตัวอย่างการคำนวณ

### 8.1 Write-Off of an Expired Lot / การตัดจำหน่าย lot ที่หมดอายุ

A lot of 24 units carried at THB 1,250.50 per unit (125,050 satang) expires and is destroyed with two witnesses. The journal is posted to the cost center of the storage location, with the destruction record as the supporting document.

```
write_off_satang = quantity × unit_cost_satang = 24 × 125,050 = 3,001,200 satang (THB 30,012.00)

Dr. Inventory loss — expired     30,012.00
    Cr. Inventory                     30,012.00
```

lot หนึ่งมียาคงเหลือ 24 หน่วย ต้นทุนหน่วยละ 1,250.50 บาท (125,050 สตางค์) หมดอายุและถูกทำลายโดยมีพยานสองคน มูลค่าตัดจำหน่ายเท่ากับ 24 × 125,050 = 3,001,200 สตางค์ (30,012.00 บาท) บันทึกบัญชีโดยเดบิตผลขาดทุนจากยาหมดอายุ (Inventory loss — expired) 30,012.00 บาท และเครดิตสินค้าคงคลัง (Inventory) 30,012.00 บาท เข้าศูนย์ต้นทุนของตำแหน่งจัดเก็บ โดยใช้บันทึกการทำลายเป็นเอกสารประกอบ

### 8.2 Recall Reconciliation / การกระทบยอดการเรียกคืน

For a recalled lot the Hospital received 1,200 units, issued 870 units and took back 30 units returned from wards. The count at pharmacy storage locations is 300 units, so the variance is 0 and the recall can be closed. The quantity held in `QUAR-RECALL` for return to the vendor is 300 + 30 = 330 units.

```
expected_on_hand = received − issued − returned = 1,200 − 870 − 30 = 300 units
variance         = received − issued − on-hand − returned = 1,200 − 870 − 300 − 30 = 0
```

สำหรับ lot ที่ถูกเรียกคืน โรงพยาบาลรับเข้า 1,200 หน่วย จ่ายออกไปแล้ว 870 หน่วย และรับคืนจากหอผู้ป่วย 30 หน่วย ยอดคงเหลือที่ควรมีเท่ากับ 1,200 − 870 − 30 = 300 หน่วย ตรวจนับ ณ ตำแหน่งจัดเก็บของฝ่ายเภสัชกรรมได้ 300 หน่วย ผลต่างจึงเท่ากับ 0 และปิดเรื่องการเรียกคืนได้ จำนวนที่อยู่ใน `QUAR-RECALL` เพื่อรอส่งคืนผู้ขายเท่ากับ 300 + 30 = 330 หน่วย

### 8.3 Write-Off Ratio / อัตราส่วนมูลค่าตัดจำหน่าย

Write-offs of expired stock in the year are THB 180,000.00 (18,000,000 satang) and average inventory is THB 60,000,000.00 (6,000,000,000 satang). Both figures are taken from the ERP inventory ledger for the same period.

```
write_off_bps = write_off_satang × 10,000 ÷ average_inventory_satang
              = 18,000,000 × 10,000 ÷ 6,000,000,000 = 30 bps = 0.30%
```

มูลค่ายาหมดอายุที่ตัดจำหน่ายในปีเท่ากับ 180,000.00 บาท (18,000,000 สตางค์) และมูลค่าสินค้าคงคลังเฉลี่ยเท่ากับ 60,000,000.00 บาท (6,000,000,000 สตางค์) โดยใช้ตัวเลขจากบัญชีสินค้าคงคลังของ ERP ในงวดเดียวกัน คำนวณตามสูตรข้างต้นได้ 30 bps หรือ 0.30%

### 8.4 Near-Expiry Band Dates / วันที่เข้าช่วงยาใกล้หมดอายุ

A lot has the expiry date 2027-12-31. Counting back in calendar days, it enters the amber band on 2027-07-04 (180 days), the orange band on 2027-10-02 (90 days) and the red band on 2027-12-01 (30 days). It is expired and must be moved to `QUAR-EXP` from 2028-01-01. The daily job in 5.4 applies each change of band on these dates.

lot หนึ่งมีวันหมดอายุ 2027-12-31 เมื่อนับย้อนหลังเป็นวันตามปฏิทิน lot นี้เข้าช่วงสีเหลืองอำพันในวันที่ 2027-07-04 (180 วัน) ช่วงสีส้มในวันที่ 2027-10-02 (90 วัน) และช่วงสีแดงในวันที่ 2027-12-01 (30 วัน) และถือว่าหมดอายุ ต้องย้ายเข้า `QUAR-EXP` ตั้งแต่วันที่ 2028-01-01 โดยงานประมวลผลประจำวันตามข้อ 5.4 จะเปลี่ยนช่วงให้ในวันดังกล่าว

## 9. References / เอกสารอ้างอิง

- JCI 8th Ed., MMU chapter — medication storage and recall. Chapter-level citation only; the measurable-element crosswalk is maintained by the Quality Department.
- HA Standards 5th Ed., Part II-6 — medication management system.
- Drug Act B.E. 2510; Narcotics Code B.E. 2564 (controlled substances — storage and accounting obligations); Thai FDA recall announcements; Accounting Act B.E. 2543 (retention of accounting documents).
- WHO good storage and distribution practices; Thai Medicines Terminology (TMT) codes as the item-master key.
- Related SOPs: BO-GOV-001 (scope, Non-SaMD, AI assistant use), BO-FMS-001 (refrigerators, probe calibration), BO-PDPA-001 (Zero-PHI, opaque notifications), BO-TAX-001 (tax codes).

- มาตรฐาน JCI ฉบับที่ 8 หมวด MMU — การเก็บรักษายาและการเรียกคืนยา อ้างอิงระดับหมวดเท่านั้น ตารางเทียบข้อกำหนดย่อย (measurable element) ดูแลโดยฝ่ายคุณภาพ
- มาตรฐาน HA ฉบับที่ 5 ตอนที่ II-6 ระบบการจัดการด้านยา
- พ.ร.บ.ยา พ.ศ. 2510 ประมวลกฎหมายยาเสพติด พ.ศ. 2564 (หน้าที่ด้านการเก็บรักษาและการจัดทำบัญชียาควบคุม) ประกาศเรียกคืนยาของ อย. และ พ.ร.บ.การบัญชี พ.ศ. 2543 (การเก็บรักษาเอกสารทางบัญชี)
- แนวทางการเก็บรักษาและการกระจายยาที่ดีขององค์การอนามัยโลก (WHO) และรหัส TMT (บัญชีข้อมูลยาและรหัสยามาตรฐานของไทย) ซึ่งใช้เป็นรหัสหลักของทะเบียนรายการยา
- เอกสารที่เกี่ยวข้อง: BO-GOV-001 (ขอบเขต Non-SaMD และการใช้ผู้ช่วย AI) BO-FMS-001 (ตู้เย็นและการสอบเทียบหัววัด) BO-PDPA-001 (Zero-PHI และการแจ้งเตือนแบบไม่เปิดเผยรายละเอียด) BO-TAX-001 (รหัสภาษี)

## 10. Revision History / ประวัติการแก้ไข

| Version / ฉบับที่ | Date / วันที่ | Change / รายละเอียด | Approved by / ผู้อนุมัติ |
|---|---|---|---|
| 1.0 | 2026-12-02 | Initial draft template | Document Control |
