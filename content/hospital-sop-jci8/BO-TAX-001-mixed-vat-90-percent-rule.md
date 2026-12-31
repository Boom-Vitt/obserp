---
id: BO-TAX-001
title: Hospital Mixed VAT — Exempt Medical Services, VATable Revenue and the 90% Rule for Common Input VAT
title_th: ภาษีมูลค่าเพิ่มของโรงพยาบาล — บริการรักษาพยาบาลที่ได้รับยกเว้น รายได้ที่ต้องเสียภาษี และหลักเกณฑ์ร้อยละ 90 สำหรับภาษีซื้อที่ใช้ร่วมกัน
standards: Revenue Code Sec. 77/1, 81(1)(ญ), 81(1)(ฌ), 81(1)(ต), 82/3, 82/5, 82/6, 86/4; Director-General Notification on VAT No. 29; Royal Decree No. 243
version: 1.0
effective: 2027-01-01
owner: Tax Manager, Finance & Accounting / ผู้จัดการฝ่ายภาษี ฝ่ายการเงินและบัญชี
status: DRAFT-TEMPLATE
keywords: VAT, ภาษีมูลค่าเพิ่ม, mixed VAT, exempt medical services, บริการรักษาพยาบาลยกเว้นภาษีมูลค่าเพิ่ม, มาตรา 81(1)(ญ), input VAT, ภาษีซื้อ, output VAT, ภาษีขาย, common input VAT, ภาษีซื้อที่ใช้ร่วมกัน, apportionment, เฉลี่ยภาษีซื้อ, 90% rule, หลักเกณฑ์ร้อยละ 90, ประกาศอธิบดี ฉบับที่ 29, มาตรา 82/6, ภาษีซื้อต้องห้าม, non-creditable input VAT, PP.30, ภ.พ.30, tax invoice, ใบกำกับภาษี, tax code, EXEMPT_MED, VAT7, satang, bps
---

# BO-TAX-001 — Hospital Mixed VAT — Exempt Medical Services, VATable Revenue and the 90% Rule for Common Input VAT / ภาษีมูลค่าเพิ่มของโรงพยาบาล — บริการรักษาพยาบาลที่ได้รับยกเว้น รายได้ที่ต้องเสียภาษี และหลักเกณฑ์ร้อยละ 90 สำหรับภาษีซื้อที่ใช้ร่วมกัน

## 1. Purpose / วัตถุประสงค์

This policy defines how the Hospital — a VAT registrant that runs both a VAT-exempt medical business and VATable non-medical businesses — assigns tax codes to revenue, attributes input VAT on purchases and treats common input VAT, including the annual election under the "90% rule" of the Director-General Notification on VAT (No. 29). Its aim is that output VAT, creditable input VAT and non-creditable input VAT are computed in the ERP in integer satang, the same way every month, with a documented decision trail that supports the monthly PP.30 return and any Revenue Department audit.

นโยบายฉบับนี้กำหนดวิธีที่โรงพยาบาล ซึ่งเป็นผู้ประกอบการจดทะเบียนภาษีมูลค่าเพิ่มที่ประกอบทั้งกิจการรักษาพยาบาลที่ได้รับยกเว้นภาษีมูลค่าเพิ่มและกิจการอื่นที่ต้องเสียภาษีมูลค่าเพิ่ม ใช้กำหนดรหัสภาษีของรายได้ จำแนกภาษีซื้อของรายการซื้อ และปฏิบัติต่อภาษีซื้อที่ใช้ร่วมกัน รวมถึงการเลือกใช้ "หลักเกณฑ์ร้อยละ 90" ประจำปีตามประกาศอธิบดีกรมสรรพากร เกี่ยวกับภาษีมูลค่าเพิ่ม (ฉบับที่ 29) เพื่อให้ภาษีขาย ภาษีซื้อที่นำมาหักได้ และภาษีซื้อที่นำมาหักไม่ได้ คำนวณในระบบ ERP เป็นจำนวนเต็มสตางค์ด้วยวิธีเดียวกันทุกเดือน และมีหลักฐานการตัดสินใจรองรับแบบ ภ.พ.30 รายเดือนและการตรวจสอบของกรมสรรพากร

## 2. Scope / ขอบเขต

This policy applies to every revenue item-master line, sales document, purchase invoice and VAT journal of the Hospital and its business units: hospital services, retail shop and cosmetics counter, cafeteria and food court, parking, tenant space and utilities, training courses and the longstay wellness residence. It binds Finance & Accounting, Billing, Accounts Payable, Procurement and business-unit cashiers. Longstay package rules are in BO-LSW-001, doctor fees and facility-use fees in BO-TAX-002, and foreign-currency invoicing in BO-GHA-001.

Out of scope: clinical decisions and patient records stay in the HIS (see BO-GOV-001). Whether a service is medical treatment is determined on the clinical side and reflected in the HIS service catalogue; ERP users only apply the tax code mapped to the billing item. Withholding tax (BO-TAX-002) and other taxes are not covered, except the corporate-income-tax treatment of non-creditable input VAT in 5.6.

นโยบายนี้ใช้กับรายการรายได้ใน item master เอกสารขาย ใบแจ้งหนี้ซื้อ และรายการบัญชีภาษีมูลค่าเพิ่มทุกรายการของโรงพยาบาลและหน่วยธุรกิจ ได้แก่ บริการของโรงพยาบาล ร้านค้าปลีกและเคาน์เตอร์เครื่องสำอาง โรงอาหารและศูนย์อาหาร ที่จอดรถ พื้นที่และสาธารณูปโภคของผู้เช่า หลักสูตรอบรม และที่พัก longstay wellness ผู้ปฏิบัติตาม ได้แก่ ฝ่ายการเงินและบัญชี ฝ่ายเรียกเก็บเงิน ฝ่ายบัญชีเจ้าหนี้ ฝ่ายจัดซื้อ และพนักงานเก็บเงินของหน่วยธุรกิจ หลักเกณฑ์ของแพ็กเกจ longstay อยู่ใน BO-LSW-001 ค่าแพทย์และค่าใช้สถานที่อยู่ใน BO-TAX-002 และการออกใบแจ้งหนี้สกุลเงินต่างประเทศอยู่ใน BO-GHA-001

นอกขอบเขต: การตัดสินใจทางคลินิกและเวชระเบียนผู้ป่วยอยู่ในระบบ HIS (ดู BO-GOV-001) การพิจารณาว่าบริการใดเป็นการรักษาพยาบาลเป็นหน้าที่ของฝ่ายคลินิกและสะท้อนอยู่ในรายการบริการของ HIS ผู้ใช้ ERP เพียงใช้รหัสภาษีที่ผูกกับรายการเรียกเก็บเท่านั้น เอกสารนี้ไม่ครอบคลุมภาษีเงินได้หัก ณ ที่จ่าย (BO-TAX-002) และภาษีอื่น ยกเว้นการปฏิบัติทางภาษีเงินได้นิติบุคคลสำหรับภาษีซื้อที่นำมาหักไม่ได้ตามข้อ 5.6

## 3. Definitions / คำจำกัดความ

- Output VAT and input VAT — output VAT is the VAT the Hospital charges on its VATable supplies; input VAT is the VAT suppliers charge the Hospital on its purchases.
- Exempt business — supplies exempt from VAT under Revenue Code Sec. 81, chiefly the medical treatment services of a sanatorium under Sec. 81(1)(ญ).
- VATable business — non-medical supplies subject to VAT at 7% (current rate).
- Common input VAT — input VAT on purchases shared by both businesses, such as utilities, building maintenance, IT and administration.
- Apportionment — splitting common input VAT into a creditable and a non-creditable part under Sec. 82/6 and the Director-General Notification on VAT (No. 29).
- Non-creditable input VAT — input VAT that may not be credited against output VAT, including prohibited input tax under Sec. 82/5.
- PP.30, satang and bps — PP.30 is the monthly VAT return; THB 1.00 = 100 satang; 1 bps = 0.01%.

- ภาษีขายและภาษีซื้อ — ภาษีขาย (output VAT) คือภาษีมูลค่าเพิ่มที่โรงพยาบาลเรียกเก็บจากการขายสินค้าหรือให้บริการที่ต้องเสียภาษี ส่วนภาษีซื้อ (input VAT) คือภาษีมูลค่าเพิ่มที่ผู้ขายเรียกเก็บจากโรงพยาบาลเมื่อซื้อสินค้าหรือรับบริการ
- กิจการที่ได้รับยกเว้น — การขายหรือให้บริการที่ได้รับยกเว้นภาษีมูลค่าเพิ่มตามมาตรา 81 แห่งประมวลรัษฎากร โดยหลักคือบริการรักษาพยาบาลของสถานพยาบาลตามมาตรา 81(1)(ญ)
- กิจการที่ต้องเสียภาษีมูลค่าเพิ่ม — การขายหรือให้บริการที่ไม่ใช่การรักษาพยาบาล ซึ่งเสียภาษีในอัตราร้อยละ 7 (อัตราปัจจุบัน)
- ภาษีซื้อที่ใช้ร่วมกัน (common input VAT) — ภาษีซื้อของรายจ่ายที่ใช้ร่วมกันทั้งสองกิจการ เช่น ค่าสาธารณูปโภค ค่าบำรุงรักษาอาคาร ไอที และงานบริหาร
- การเฉลี่ยภาษีซื้อ — การแบ่งภาษีซื้อที่ใช้ร่วมกันเป็นส่วนที่นำมาหักได้และส่วนที่นำมาหักไม่ได้ ตามมาตรา 82/6 และประกาศอธิบดีกรมสรรพากร เกี่ยวกับภาษีมูลค่าเพิ่ม (ฉบับที่ 29)
- ภาษีซื้อที่นำมาหักไม่ได้ — ภาษีซื้อที่ไม่ให้นำมาหักออกจากภาษีขาย รวมถึงภาษีซื้อต้องห้ามตามมาตรา 82/5
- ภ.พ.30 สตางค์ และ bps — ภ.พ.30 (PP.30) คือแบบแสดงรายการภาษีมูลค่าเพิ่มรายเดือน 1.00 บาท = 100 สตางค์ และ 1 bps = ร้อยละ 0.01

## 4. Roles and Responsibilities / บทบาทและหน้าที่

- CFO — approves the annual 90% rule election, the year-end true-up and this policy.
- Tax Manager — owns tax codes and attribution rules, approves the tax code of every new or changed revenue item, runs the annual ratio test, issues documented tax-code decisions, and reviews and files PP.30.
- Billing and business-unit cashiers — issue the correct document: a receipt for exempt medical services, a tax invoice for VATable sales.
- Accounts Payable (AP) — checks supplier tax invoices and records the input-VAT attribution on every purchase line, using the cost center and intended use that the requesting department states on the purchase request.
- General Ledger (GL) accountant — runs the monthly apportionment, posts VAT journals and reconciles the VAT control accounts.
- Internal Audit — tests tax codes, attributions and one month's apportionment each quarter.

- CFO — อนุมัติการเลือกใช้หลักเกณฑ์ร้อยละ 90 ประจำปี การปรับปรุงสิ้นปี และนโยบายฉบับนี้
- ผู้จัดการฝ่ายภาษี — รับผิดชอบรหัสภาษีและหลักการจำแนกภาษีซื้อ อนุมัติรหัสภาษีของรายการรายได้ที่เปิดใหม่หรือแก้ไขทุกรายการ ทดสอบสัดส่วนรายได้ประจำปี ออกคำวินิจฉัยรหัสภาษีเป็นลายลักษณ์อักษร สอบทานและยื่นแบบ ภ.พ.30
- ฝ่ายเรียกเก็บเงินและพนักงานเก็บเงินของหน่วยธุรกิจ — ออกเอกสารให้ถูกประเภท คือ ใบเสร็จรับเงินสำหรับบริการรักษาพยาบาลที่ได้รับยกเว้น และใบกำกับภาษีสำหรับรายการที่ต้องเสียภาษี
- ฝ่ายบัญชีเจ้าหนี้ (AP) — ตรวจใบกำกับภาษีของผู้ขายและบันทึกการจำแนกภาษีซื้อทุกบรรทัดรายการซื้อ โดยอาศัยศูนย์ต้นทุนและวัตถุประสงค์การใช้งานที่หน่วยงานผู้ขอซื้อระบุไว้ในใบขอซื้อ
- นักบัญชีแยกประเภททั่วไป (GL) — ประมวลผลการเฉลี่ยภาษีซื้อรายเดือน บันทึกรายการภาษีมูลค่าเพิ่ม และกระทบยอดบัญชีคุมภาษี
- ฝ่ายตรวจสอบภายใน — ทดสอบรหัสภาษี การจำแนกภาษีซื้อ และการเฉลี่ยภาษีซื้อหนึ่งเดือนทุกไตรมาส

## 5. Procedure / ขั้นตอนปฏิบัติ

### 5.1 Classify revenue and assign tax codes / การจำแนกรายได้และกำหนดรหัสภาษี

Every revenue item-master line carries exactly one tax code approved by the Tax Manager. Non-medical revenue such as the retail shop, the cafeteria and parking is subject to VAT at 7% (current rate) and carries tax code `VAT7`. Sec. 81(1)(ฌ) separately exempts specified liberal-profession services, including the practice of the healing arts, which is relevant to physicians' own professional fees (BO-TAX-002).

| Tax code / รหัสภาษี | Used for / ใช้กับ | Basis / ฐานอ้างอิง |
| --- | --- | --- |
| `EXEMPT_MED` | Medical treatment services of the Hospital as a sanatorium / บริการรักษาพยาบาลของโรงพยาบาลในฐานะสถานพยาบาล | Sec. 81(1)(ญ) |
| `VAT7` | Retail shop and cosmetics counter, cafeteria and food court, parking service fees, space service fees and utilities recharged to tenants, training courses for outsiders, longstay wellness packages (BO-LSW-001), facility-use fees charged to independent physicians / ร้านค้าปลีกและเคาน์เตอร์เครื่องสำอาง โรงอาหารและศูนย์อาหาร ค่าบริการที่จอดรถ ค่าบริการพื้นที่และค่าสาธารณูปโภคที่เรียกเก็บจากผู้เช่า หลักสูตรอบรมบุคคลภายนอก แพ็กเกจ longstay wellness และค่าใช้สถานที่ที่เรียกเก็บจากแพทย์อิสระ | VAT 7% (current rate) / ร้อยละ 7 (อัตราปัจจุบัน) |
| `EXEMPT_RENT` | Pure rental of immovable property / การให้เช่าอสังหาริมทรัพย์โดยแท้ | Sec. 81(1)(ต) |
| `OUT_OF_SCOPE` | Receipts that are not consideration for a supply, such as refundable deposits / เงินรับที่ไม่ใช่ค่าตอบแทนจากการขายหรือให้บริการ เช่น เงินประกันที่ต้องคืน | Tax Manager decision / คำวินิจฉัยของผู้จัดการฝ่ายภาษี |

รายการรายได้ใน item master ทุกรายการต้องมีรหัสภาษีหนึ่งรหัสที่ผู้จัดการฝ่ายภาษีอนุมัติ รายได้ที่ไม่ใช่การรักษาพยาบาล เช่น ร้านค้าปลีก โรงอาหาร และที่จอดรถ ต้องเสียภาษีมูลค่าเพิ่มในอัตราร้อยละ 7 (อัตราปัจจุบัน) และใช้รหัสภาษี `VAT7` ทั้งนี้ มาตรา 81(1)(ฌ) ยกเว้นภาษีมูลค่าเพิ่มสำหรับบริการวิชาชีพอิสระบางประเภทเป็นอีกกรณีหนึ่ง ซึ่งรวมถึงการประกอบโรคศิลปะ และเกี่ยวข้องกับค่าวิชาชีพของแพทย์เอง (BO-TAX-002)

### 5.2 Issue sales documents and record output VAT / การออกเอกสารขายและบันทึกภาษีขาย

Billing and cashiers issue either a receipt or a tax invoice, according to the tax code of each line: exempt medical services get a receipt, and VATable sales get a tax invoice.

- Exempt medical services: a receipt, never a tax invoice; no output VAT is recorded.
- VATable supplies: a full tax invoice with the particulars required by Sec. 86/4, or an abbreviated tax invoice for retail sales such as the shop, cafeteria and parking. For VAT-inclusive retail prices, `vat = round_half_up(gross × 7 ÷ 107)` and `net = gross − vat`, computed per document in satang (8.4).
- Tax point (Sec. 78, 78/1): for goods, on delivery; for services, when payment is received. The ERP posts output VAT on the tax-point date even when revenue is recognised on another date.
- Mixed bills and corrections: each line keeps its own tax code, VAT is computed on `VAT7` lines only, and the document shows VATable and exempt amounts separately. A posted tax invoice is never edited; corrections are made by credit or debit note per current regulation — verify with the Tax Manager.

ฝ่ายเรียกเก็บเงินและพนักงานเก็บเงินออกใบเสร็จรับเงินหรือใบกำกับภาษีตามรหัสภาษีของแต่ละรายการ โดยบริการรักษาพยาบาลที่ได้รับยกเว้นออกใบเสร็จรับเงิน ส่วนรายการที่ต้องเสียภาษีมูลค่าเพิ่มออกใบกำกับภาษี

- บริการรักษาพยาบาลที่ได้รับยกเว้น: ออกใบเสร็จรับเงิน ห้ามออกใบกำกับภาษี และไม่บันทึกภาษีขาย
- รายการที่ต้องเสียภาษีมูลค่าเพิ่ม: ออกใบกำกับภาษีเต็มรูปที่มีรายการครบตามมาตรา 86/4 หรือใบกำกับภาษีอย่างย่อสำหรับการขายปลีก เช่น ร้านค้า โรงอาหาร และที่จอดรถ สำหรับราคาขายปลีกที่รวมภาษีแล้ว ใช้ `vat = round_half_up(gross × 7 ÷ 107)` และ `net = gross − vat` คำนวณต่อเอกสารเป็นสตางค์ (ข้อ 8.4)
- ความรับผิดในการเสียภาษี (มาตรา 78 และ 78/1): การขายสินค้าเกิดเมื่อส่งมอบ การให้บริการเกิดเมื่อได้รับชำระค่าบริการ ERP บันทึกภาษีขายในวันที่เกิดความรับผิด แม้จะรับรู้รายได้ทางบัญชีในวันอื่น
- ใบแจ้งค่าบริการที่มีรายการหลายประเภทและการแก้ไขเอกสาร: แต่ละรายการใช้รหัสภาษีของตนเอง คำนวณภาษีเฉพาะรายการ `VAT7` และเอกสารต้องแสดงยอดที่ต้องเสียภาษีแยกจากยอดที่ได้รับยกเว้น ห้ามแก้ไขใบกำกับภาษีที่บันทึกแล้ว ให้แก้ไขด้วยใบลดหนี้หรือใบเพิ่มหนี้ตามกฎหมายปัจจุบัน โดยตรวจสอบกับผู้จัดการฝ่ายภาษี

### 5.3 Attribute input VAT on purchases / การจำแนกภาษีซื้อของรายการซื้อ

Accounts Payable records one attribution on every purchase line that carries VAT. The default follows the receiving cost center; AP may override it with a reason, and the Tax Manager reviews overrides monthly. Before input VAT is treated as creditable, AP checks that the supplier's tax invoice is in the Hospital's name and shows the Hospital's 13-digit taxpayer identification number and the correct head-office or branch designation. A defective tax invoice is returned for replacement, and its VAT is held as non-creditable until a valid one arrives. Other cases of prohibited input tax under Sec. 82/5 are per current regulation — verify with the Tax Manager.

| Attribution / การจำแนก | Meaning / ความหมาย | Treatment / การปฏิบัติ |
| --- | --- | --- |
| `DIRECT_VATABLE` | Used only in the VATable business / ใช้ในกิจการที่ต้องเสียภาษีมูลค่าเพิ่มเท่านั้น | Creditable in PP.30 / นำมาหักในแบบ ภ.พ.30 ได้ |
| `DIRECT_EXEMPT` | Used only in the exempt medical business / ใช้ในกิจการรักษาพยาบาลที่ได้รับยกเว้นเท่านั้น | Not creditable; becomes cost or expense / นำมาหักไม่ได้ ให้ถือเป็นต้นทุนหรือค่าใช้จ่าย |
| `COMMON` | Shared: utilities, building maintenance, IT, administration / ใช้ร่วมกัน เช่น สาธารณูปโภค บำรุงรักษาอาคาร ไอที งานบริหาร | Apportioned under Sec. 82/6, or the 90% rule (5.4, 5.5) / เฉลี่ยตามมาตรา 82/6 หรือใช้หลักเกณฑ์ร้อยละ 90 |

ฝ่ายบัญชีเจ้าหนี้บันทึกการจำแนกภาษีซื้อหนึ่งประเภทในทุกบรรทัดรายการซื้อที่มีภาษีมูลค่าเพิ่ม ค่าเริ่มต้นเป็นไปตามศูนย์ต้นทุนของหน่วยงานผู้รับสินค้าหรือบริการ โดย AP เปลี่ยนได้เมื่อระบุเหตุผล และผู้จัดการฝ่ายภาษีทบทวนรายการที่เปลี่ยนทุกเดือน ก่อนถือว่าภาษีซื้อนำมาหักได้ AP ต้องตรวจว่าใบกำกับภาษีของผู้ขายออกในนามโรงพยาบาล แสดงเลขประจำตัวผู้เสียภาษีอากร 13 หลักของโรงพยาบาล และระบุสำนักงานใหญ่หรือสาขาถูกต้อง ใบกำกับภาษีที่บกพร่องให้ส่งคืนผู้ขายเพื่อออกใหม่ และให้พักภาษีซื้อนั้นเป็นส่วนที่นำมาหักไม่ได้จนกว่าจะได้รับฉบับที่ถูกต้อง ส่วนภาษีซื้อต้องห้ามกรณีอื่นตามมาตรา 82/5 ให้เป็นไปตามกฎหมายปัจจุบัน โดยตรวจสอบกับผู้จัดการฝ่ายภาษี

### 5.4 Annual ratio test and the 90% rule election / การทดสอบสัดส่วนรายได้ประจำปีและการเลือกใช้หลักเกณฑ์ร้อยละ 90

Under the Director-General Notification on VAT (No. 29), if revenue from the VAT-exempt business in the previous accounting year is 90% or more of total revenue, the operator may elect to treat all common input VAT as non-creditable, with no apportionment. Conversely, if revenue from the VATable business is 90% or more of total revenue, all common input VAT may be credited. Hospital policy:

1. After the previous year's ledger is closed and before the first PP.30 of the new year, the Tax Manager extracts previous-year revenue by tax code. Which accounts enter the two totals follows the Notification — per current regulation, verify with the Tax Manager.
2. The ERP runs the test in integers: `rule applies ⇔ exempt_revenue_satang × 10,000 ≥ 9,000 × total_revenue_satang` (cross-multiplication, no division, no floats).
3. The Tax Manager records the result and the election in a VAT election memo and the CFO approves it. The election is made once per accounting year and applied consistently for the whole year.

ตามประกาศอธิบดีกรมสรรพากร เกี่ยวกับภาษีมูลค่าเพิ่ม (ฉบับที่ 29) หากรายได้ของกิจการที่ได้รับยกเว้นภาษีมูลค่าเพิ่มในรอบระยะเวลาบัญชีปีที่ผ่านมามีตั้งแต่ร้อยละ 90 ขึ้นไปของรายได้ทั้งหมด ผู้ประกอบการมีสิทธิเลือกถือภาษีซื้อที่ใช้ร่วมกันทั้งหมดเป็นภาษีซื้อที่นำมาหักไม่ได้โดยไม่ต้องเฉลี่ย ในทางกลับกัน หากรายได้ของกิจการที่ต้องเสียภาษีมูลค่าเพิ่มมีตั้งแต่ร้อยละ 90 ขึ้นไปของรายได้ทั้งหมด ก็นำภาษีซื้อที่ใช้ร่วมกันมาหักได้ทั้งหมด นโยบายโรงพยาบาลกำหนดดังนี้

1. เมื่อปิดบัญชีปีก่อนแล้วและก่อนยื่น ภ.พ.30 ฉบับแรกของปีใหม่ ผู้จัดการฝ่ายภาษีดึงยอดรายได้ปีก่อนแยกตามรหัสภาษี บัญชีรายได้ที่นำมารวมในยอดทั้งสองให้เป็นไปตามประกาศฯ ตามกฎหมายปัจจุบัน โดยตรวจสอบกับผู้จัดการฝ่ายภาษี
2. ERP ทดสอบด้วยจำนวนเต็ม: `rule applies ⇔ exempt_revenue_satang × 10,000 ≥ 9,000 × total_revenue_satang` (คูณไขว้ ไม่หาร ไม่ใช้ทศนิยมลอยตัว)
3. ผู้จัดการฝ่ายภาษีบันทึกผลและการเลือกใช้สิทธิในบันทึกการเลือกใช้หลักเกณฑ์ (VAT election memo) และ CFO อนุมัติ การเลือกใช้สิทธิทำปีละครั้งต่อรอบระยะเวลาบัญชี และใช้อย่างสม่ำเสมอตลอดทั้งปี

### 5.5 Monthly apportionment of common input VAT / การเฉลี่ยภาษีซื้อที่ใช้ร่วมกันรายเดือน

When the 90% rule does not apply or is not elected, the `COMMON` input VAT of each tax month is apportioned under Sec. 82/6 and Notification No. 29, normally by the previous accounting year's revenue ratio, with a true-up to the actual ratio after year-end (5.8).

```
creditable     = round_half_up(common_input_vat × vatable_revenue ÷ total_revenue)
non_creditable = common_input_vat − creditable
round_half_up(a ÷ b) = (2 × a + b) div (2 × b)
```

- All operands are integer satang; the remainder method makes the two parts always sum exactly to the common input VAT.
- The ratio is stored once a year in the VAT period table and can be changed only by the Tax Manager with CFO approval. The job runs once per tax month after AP cut-off and produces a worksheet listing every `COMMON` line, the ratio used and both results.
- Input VAT on building construction follows the floor-area method in the Notification; such projects are flagged at purchase-order stage and handled by the Tax Manager.

เมื่อไม่เข้าหลักเกณฑ์ร้อยละ 90 หรือไม่ได้เลือกใช้ ให้เฉลี่ยภาษีซื้อ `COMMON` ของแต่ละเดือนภาษีตามมาตรา 82/6 และประกาศอธิบดีฯ (ฉบับที่ 29) โดยปกติใช้สัดส่วนรายได้ของรอบระยะเวลาบัญชีปีที่ผ่านมา แล้วปรับปรุงให้เป็นไปตามสัดส่วนจริงหลังสิ้นปี (ข้อ 5.8) ตามสูตรข้างต้น

- ตัวเลขทุกตัวเป็นจำนวนเต็มสตางค์ และวิธีเศษคงเหลือทำให้สองส่วนรวมกันเท่ากับภาษีซื้อที่ใช้ร่วมกันพอดีเสมอ
- สัดส่วนบันทึกปีละครั้งในตารางงวดภาษีมูลค่าเพิ่ม แก้ไขได้เฉพาะผู้จัดการฝ่ายภาษีโดย CFO อนุมัติ ระบบประมวลผลเดือนละครั้งหลังปิดรับเอกสาร AP และออกกระดาษทำการที่แสดงรายการ `COMMON` ทุกบรรทัด สัดส่วนที่ใช้ และผลลัพธ์ทั้งสองส่วน
- ภาษีซื้อจากการก่อสร้างอาคารให้เฉลี่ยตามพื้นที่อาคารตามประกาศฯ โดยระบุโครงการตั้งแต่ขั้นใบสั่งซื้อ และให้ผู้จัดการฝ่ายภาษีเป็นผู้ดำเนินการ

### 5.6 Account for non-creditable input VAT / การบันทึกบัญชีภาษีซื้อที่นำมาหักไม่ได้

Non-creditable input VAT — from `DIRECT_EXEMPT` lines, from the non-creditable share of `COMMON` lines, or the whole of `COMMON` under the 90% election — is cleared out of the input VAT accounts every month (Dr. Non-creditable input VAT expense, Cr. Input VAT — common).

- Operating purchases: posted to "Non-creditable input VAT expense" in the cost center of the purchase.
- Capital purchases and inventory: capitalised with the asset and depreciated with it (fixed-asset register; BO-FMS-001 for medical equipment), or included in inventory cost for the exempt business (BO-MMU-001).
- Corporate income tax: non-creditable apportioned input VAT is deductible as an expense under Revenue Code Sec. 65 ter (6 bis) with Royal Decree No. 243; any other case is per current regulation — verify with the Tax Manager.

ภาษีซื้อที่นำมาหักไม่ได้ ไม่ว่าจากรายการ `DIRECT_EXEMPT` จากส่วนที่นำมาหักไม่ได้ของรายการ `COMMON` หรือจากรายการ `COMMON` ทั้งจำนวนเมื่อเลือกใช้หลักเกณฑ์ร้อยละ 90 ต้องโอนออกจากบัญชีภาษีซื้อทุกเดือน (เดบิต ค่าใช้จ่ายภาษีซื้อที่นำมาหักไม่ได้ เครดิต ภาษีซื้อที่ใช้ร่วมกัน)

- รายจ่ายดำเนินงาน: บันทึกเข้าบัญชี "ค่าใช้จ่ายภาษีซื้อที่นำมาหักไม่ได้" ในศูนย์ต้นทุนของรายการซื้อ
- รายจ่ายลงทุนและสินค้าคงคลัง: รวมเป็นต้นทุนของสินทรัพย์และตัดค่าเสื่อมราคาไปพร้อมกัน (ทะเบียนสินทรัพย์ถาวร และ BO-FMS-001 สำหรับเครื่องมือแพทย์) หรือรวมเป็นต้นทุนสินค้าคงคลังของกิจการที่ได้รับยกเว้น (BO-MMU-001)
- ภาษีเงินได้นิติบุคคล: ภาษีซื้อส่วนที่เฉลี่ยแล้วนำมาหักไม่ได้ ถือเป็นรายจ่ายได้ตามมาตรา 65 ตรี (6 ทวิ) แห่งประมวลรัษฎากร ประกอบพระราชกฤษฎีกา (ฉบับที่ 243) กรณีอื่นให้เป็นไปตามกฎหมายปัจจุบัน โดยตรวจสอบกับผู้จัดการฝ่ายภาษี

### 5.7 Monthly close and PP.30 filing / การปิดบัญชีรายเดือนและการยื่นแบบ ภ.พ.30

PP.30 is filed monthly by the 15th of the following month; the e-filing deadline is per the current Revenue Department announcement. The internal due dates below are Hospital policy. The filing pack holds the output and input tax reports, the apportionment worksheet, the reconciliation and the filing receipt; a reconciliation difference other than 0 satang blocks step 5 until it is explained.

| Step / ขั้นตอน | Owner / ผู้รับผิดชอบ | Due / กำหนด |
| --- | --- | --- |
| 1. AP cut-off; every purchase line of the tax month has an attribution / ปิดรับเอกสารซื้อ ทุกบรรทัดมีการจำแนกภาษีซื้อ | AP | Business day 3 / วันทำการที่ 3 |
| 2. Output VAT report by tax code agrees with the sales ledgers / รายงานภาษีขายตามรหัสภาษีตรงกับบัญชีขาย | Billing, GL | Business day 4 / วันทำการที่ 4 |
| 3. Run the apportionment or the 90% rule posting / ประมวลผลการเฉลี่ยภาษีซื้อหรือบันทึกตามหลักเกณฑ์ร้อยละ 90 | GL | Business day 5 / วันทำการที่ 5 |
| 4. Reconcile VAT control accounts to the draft PP.30 / กระทบยอดบัญชีคุมภาษีกับร่างแบบ ภ.พ.30 | GL | Business day 6 / วันทำการที่ 6 |
| 5. Review and approve / สอบทานและอนุมัติ | Tax Manager | Business day 8 / วันทำการที่ 8 |
| 6. File PP.30, pay and archive the filing pack / ยื่นแบบ ชำระภาษี และจัดเก็บชุดเอกสาร | Tax Manager | By the statutory deadline / ภายในกำหนดตามกฎหมาย |

แบบ ภ.พ.30 ยื่นเป็นรายเดือนภายในวันที่ 15 ของเดือนถัดไป ส่วนกำหนดเวลายื่นทางอินเทอร์เน็ตให้เป็นไปตามประกาศกรมสรรพากรฉบับปัจจุบัน กำหนดภายในตามตารางเป็นนโยบายโรงพยาบาล ชุดเอกสารการยื่นแบบประกอบด้วยรายงานภาษีขาย รายงานภาษีซื้อ กระดาษทำการเฉลี่ยภาษีซื้อ การกระทบยอด และหลักฐานการยื่นแบบ หากผลต่างการกระทบยอดไม่เท่ากับ 0 สตางค์ ระบบจะไม่ให้ผ่านขั้นตอนที่ 5 จนกว่าจะอธิบายผลต่างได้

### 5.8 Year-end true-up / การปรับปรุงตามสัดส่วนรายได้จริงเมื่อสิ้นปี

Where common input VAT was apportioned during the year with the previous year's ratio, the Tax Manager recomputes it after year-end with the actual revenue ratio of the year just ended. For a year in which the 90% rule was elected, nothing was apportioned month by month; whether any year-end adjustment is then required is per current regulation — verify with the Tax Manager.

1. After the year's ledger is closed, extract actual VATable revenue and total revenue by tax code and recompute `creditable` for the year's total `COMMON` input VAT with the actual ratio, using the integer formula in 5.5.
2. Compare the result with the sum of the monthly creditable amounts; the difference is the true-up, either additional credit or a reduction of credit.
3. Post the true-up journal and reflect it in the VAT return of the period the Notification specifies — the period, form and any related charges are per current regulation; verify with the Tax Manager.
4. The CFO signs the true-up working paper, and the same data feeds the new year's ratio test (5.4).

กรณีที่เฉลี่ยภาษีซื้อที่ใช้ร่วมกันระหว่างปีด้วยสัดส่วนของปีก่อน ผู้จัดการฝ่ายภาษีต้องคำนวณใหม่หลังสิ้นปีด้วยสัดส่วนรายได้จริงของปีที่เพิ่งสิ้นสุด สำหรับปีที่เลือกใช้หลักเกณฑ์ร้อยละ 90 จะไม่มีการเฉลี่ยรายเดือน ส่วนจะต้องปรับปรุงเมื่อสิ้นปีหรือไม่ให้เป็นไปตามกฎหมายปัจจุบัน โดยตรวจสอบกับผู้จัดการฝ่ายภาษี

1. เมื่อปิดบัญชีประจำปีแล้ว ดึงยอดรายได้ที่ต้องเสียภาษีมูลค่าเพิ่มและรายได้รวมที่เกิดขึ้นจริงแยกตามรหัสภาษี แล้วคำนวณ `creditable` ของภาษีซื้อ `COMMON` รวมทั้งปีใหม่ด้วยสัดส่วนจริง โดยใช้สูตรจำนวนเต็มตามข้อ 5.5
2. เปรียบเทียบกับผลรวมของส่วนที่นำมาหักได้รายเดือน ผลต่างคือยอดปรับปรุง ซึ่งอาจเป็นเครดิตเพิ่มหรือเครดิตลดลง
3. บันทึกรายการปรับปรุงและแสดงในแบบภาษีมูลค่าเพิ่มของงวดที่ประกาศฯ กำหนด ทั้งนี้ งวด แบบที่ใช้ และภาระที่เกี่ยวข้องให้เป็นไปตามกฎหมายปัจจุบัน โดยตรวจสอบกับผู้จัดการฝ่ายภาษี
4. CFO ลงนามกระดาษทำการปรับปรุง และใช้ข้อมูลชุดเดียวกันทดสอบสัดส่วนของปีใหม่ (ข้อ 5.4)

### 5.9 Ambiguous items and tax-code decisions / รายการที่ไม่ชัดเจนและการวินิจฉัยรหัสภาษี

Staff never guess a tax code. An item that mixes medical and non-medical elements, or is new to the item master, is escalated to the Tax Manager through a tax-code decision request with the contract or price list attached. The Tax Manager answers within 5 business days (Hospital policy) with a documented decision — tax code per line, basis and effective date — stored against the item and reused for identical items; until then the item stays inactive and cannot be billed. Typical cases:

- aesthetic products and other items sold over the counter, health-check packages sold together with non-medical items, and longstay bundles that include a medical check-up voucher (BO-LSW-001);
- space agreements that combine pure rental (exempt under Sec. 81(1)(ต)) with service fees and recharged utilities (VATable);
- facility-use fees charged to independent physicians — default `VAT7`, confirmed by the Tax Manager per contract (BO-TAX-002).

พนักงานต้องไม่คาดเดารหัสภาษี รายการที่มีทั้งส่วนที่เป็นการรักษาพยาบาลและส่วนที่ไม่ใช่ หรือรายการใหม่ใน item master ให้ส่งคำขอวินิจฉัยรหัสภาษีถึงผู้จัดการฝ่ายภาษีพร้อมแนบสัญญาหรือใบราคา ผู้จัดการฝ่ายภาษีตอบภายใน 5 วันทำการ (นโยบายโรงพยาบาล) เป็นคำวินิจฉัยลายลักษณ์อักษรที่ระบุรหัสภาษีรายบรรทัด ฐานอ้างอิง และวันที่มีผล ซึ่งระบบเก็บไว้กับรายการและใช้ซ้ำกับรายการลักษณะเดียวกัน ระหว่างรอคำวินิจฉัย รายการนั้นยังไม่เปิดใช้และเรียกเก็บเงินไม่ได้ กรณีที่พบบ่อย ได้แก่

- ผลิตภัณฑ์ความงามและสินค้าอื่นที่ขายหน้าเคาน์เตอร์ แพ็กเกจตรวจสุขภาพที่ขายรวมกับรายการที่ไม่ใช่การรักษาพยาบาล และชุดบริการ longstay ที่รวมบัตรกำนัลตรวจสุขภาพ (BO-LSW-001)
- สัญญาพื้นที่ที่มีทั้งค่าเช่าอสังหาริมทรัพย์โดยแท้ (ยกเว้นตามมาตรา 81(1)(ต)) และค่าบริการกับค่าสาธารณูปโภคที่เรียกเก็บ (ต้องเสียภาษี)
- ค่าใช้สถานที่ที่เรียกเก็บจากแพทย์อิสระ ซึ่งมีค่าเริ่มต้นเป็น `VAT7` และผู้จัดการฝ่ายภาษียืนยันเป็นรายสัญญา (BO-TAX-002)

## 6. ERP Controls and Records / การควบคุมในระบบ ERP และบันทึก

### 6.1 System controls / การควบคุมในระบบ

- A tax code is mandatory on every revenue item and an attribution on every purchase line with VAT; a document cannot be posted without them.
- Changes to tax codes, attribution defaults, the annual ratio or the election need Tax Manager approval (maker-checker) and are written to the audit trail with before and after values.
- All VAT amounts are int64 satang; the ratio test uses cross-multiplication and rounding is half-up; the VAT engine uses no floating-point arithmetic.
- Tax-invoice numbers are sequential per branch and document type, and posted tax documents are immutable. Closed tax months are locked; a late document is handled under the Tax Manager's instruction per current regulation.
- VAT reports carry document numbers, cost centers and amounts only; any patient link is the opaque `encounter_ref` (BO-PDPA-001).

- รายการรายได้ทุกรายการต้องมีรหัสภาษี และบรรทัดรายการซื้อที่มีภาษีมูลค่าเพิ่มทุกบรรทัดต้องมีการจำแนกภาษีซื้อ มิฉะนั้นจะบันทึกเอกสารไม่ได้
- การเปลี่ยนรหัสภาษี ค่าเริ่มต้นของการจำแนก สัดส่วนประจำปี หรือการเลือกใช้หลักเกณฑ์ ต้องได้รับอนุมัติจากผู้จัดการฝ่ายภาษี (maker-checker) และบันทึกใน audit trail พร้อมค่าก่อนและหลัง
- จำนวนภาษีมูลค่าเพิ่มทั้งหมดเป็น int64 สตางค์ การทดสอบสัดส่วนใช้การคูณไขว้ ปัดเศษแบบ half-up และไม่ใช้เลขทศนิยมลอยตัวในการคำนวณภาษี
- เลขที่ใบกำกับภาษีเรียงลำดับตามสาขาและประเภทเอกสาร และเอกสารภาษีที่บันทึกแล้วแก้ไขไม่ได้ เดือนภาษีที่ปิดแล้วถูกล็อก เอกสารที่มาล่าช้าให้ดำเนินการตามคำสั่งของผู้จัดการฝ่ายภาษีตามกฎหมายปัจจุบัน
- รายงานภาษีมูลค่าเพิ่มมีเพียงเลขที่เอกสาร ศูนย์ต้นทุน และจำนวนเงิน การเชื่อมโยงถึงผู้ป่วยมีเพียง `encounter_ref` แบบไม่ระบุตัวตน (BO-PDPA-001)

### 6.2 Records and retention / บันทึกและระยะเวลาการเก็บรักษา

All records below are accounting or tax documents: they are kept for at least 5 years under the Accounting Act B.E. 2543, and tax records for the period required by the Revenue Code. The audit trail of master-data changes follows the Hospital record-retention schedule but is never shorter than the documents it supports.

| Record / บันทึก | Owner / ผู้รับผิดชอบ |
| --- | --- |
| Tax invoices issued and received, credit and debit notes / ใบกำกับภาษีขายและซื้อ ใบลดหนี้ ใบเพิ่มหนี้ | Billing, AP |
| Output and input tax reports, PP.30 filing packs / รายงานภาษีขาย รายงานภาษีซื้อ และชุดเอกสาร ภ.พ.30 | Tax Manager |
| VAT election memo and annual ratio test / บันทึกการเลือกใช้หลักเกณฑ์และผลทดสอบสัดส่วนประจำปี | Tax Manager |
| Apportionment worksheets and true-up working papers / กระดาษทำการเฉลี่ยภาษีซื้อและการปรับปรุงสิ้นปี | GL |
| Tax-code decision register / ทะเบียนคำวินิจฉัยรหัสภาษี | Tax Manager |
| Audit trail of tax-code and attribution changes / audit trail การเปลี่ยนรหัสภาษีและการจำแนก | ERP system owner / ผู้ดูแลระบบ ERP |

บันทึกทั้งหมดตามตารางเป็นเอกสารทางบัญชีหรือภาษี ให้เก็บไว้ไม่น้อยกว่า 5 ปีตามพระราชบัญญัติการบัญชี พ.ศ. 2543 และเก็บเอกสารภาษีตามระยะเวลาที่ประมวลรัษฎากรกำหนด ส่วน audit trail ของการเปลี่ยนข้อมูลหลักให้เป็นไปตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล แต่ต้องไม่สั้นกว่าเอกสารที่ audit trail นั้นรองรับ

## 7. KPIs and Monitoring / ตัวชี้วัดและการติดตาม

### 7.1 Key performance indicators / ตัวชี้วัดหลัก

The targets below are Hospital policy targets. The Tax Manager reports them to the CFO every month with the PP.30 filing pack; any missed target is reported with its cause and corrective action.

| KPI / ตัวชี้วัด | Target / เป้าหมาย | Frequency / ความถี่ | Owner / ผู้รับผิดชอบ |
| --- | --- | --- | --- |
| PP.30 filed and paid on time / ยื่นแบบ ภ.พ.30 และชำระภาษีตรงเวลา | 100% | Monthly / รายเดือน | Tax Manager |
| Difference between VAT control accounts and PP.30 / ผลต่างบัญชีคุมภาษีกับแบบ ภ.พ.30 | 0 satang / 0 สตางค์ | Monthly / รายเดือน | GL |
| Purchase lines without attribution at AP cut-off / บรรทัดรายการซื้อที่ไม่มีการจำแนก ณ วันปิดรับเอกสาร | 0 | Monthly / รายเดือน | AP |
| Attribution overrides reviewed by the Tax Manager / รายการที่เปลี่ยนการจำแนกได้รับการทบทวน | 100% | Monthly / รายเดือน | Tax Manager |
| Tax-code decisions answered within 5 business days / คำวินิจฉัยรหัสภาษีตอบภายใน 5 วันทำการ | ≥ 95.00% (9,500 bps) | Quarterly / รายไตรมาส | Tax Manager |

เป้าหมายตามตารางเป็นเป้าหมายตามนโยบายโรงพยาบาล ผู้จัดการฝ่ายภาษีรายงานต่อ CFO ทุกเดือนพร้อมชุดเอกสาร ภ.พ.30 หากไม่บรรลุเป้าหมายข้อใด ให้รายงานพร้อมสาเหตุและการแก้ไข

### 7.2 Monitoring and review / การติดตามและทบทวน

Monthly, the Tax Manager reviews attribution overrides and the largest `COMMON` lines and signs the reconciliation of the VAT control accounts to PP.30. Quarterly, Internal Audit samples revenue items per tax code and purchase lines per attribution, and independently recomputes one month's apportionment to the satang. Annually, the ratio test, the election memo and the true-up are completed and approved, and the Tax Manager confirms the VAT rate in force and updates the `VAT7` rate table if it changes. Letters and audit requests from the Revenue Department are handled only by the Tax Manager and the CFO.

รายเดือน ผู้จัดการฝ่ายภาษีทบทวนรายการที่เปลี่ยนการจำแนกและรายการ `COMMON` ที่มีมูลค่าสูงสุด และลงนามการกระทบยอดบัญชีคุมภาษีกับแบบ ภ.พ.30 รายไตรมาส ฝ่ายตรวจสอบภายในสุ่มตรวจรายการรายได้ตามรหัสภาษีและรายการซื้อตามการจำแนก และคำนวณการเฉลี่ยภาษีซื้อหนึ่งเดือนซ้ำอย่างอิสระให้ตรงกันถึงระดับสตางค์ รายปี ต้องทดสอบสัดส่วน จัดทำบันทึกการเลือกใช้หลักเกณฑ์ และปรับปรุงสิ้นปีให้แล้วเสร็จและได้รับอนุมัติ โดยผู้จัดการฝ่ายภาษียืนยันอัตราภาษีมูลค่าเพิ่มที่ใช้บังคับและปรับตารางอัตราของ `VAT7` หากอัตราเปลี่ยน ส่วนหนังสือและคำขอตรวจสอบจากกรมสรรพากรให้ผู้จัดการฝ่ายภาษีและ CFO เป็นผู้ดำเนินการเท่านั้น

## 8. Worked Examples / ตัวอย่างการคำนวณ

### 8.1 The 90% rule applies / กรณีเข้าหลักเกณฑ์ร้อยละ 90

Previous-year exempt medical revenue THB 1,850,000,000.00 (185,000,000,000 satang), VATable revenue THB 150,000,000.00 (15,000,000,000 satang), total THB 2,000,000,000.00 (200,000,000,000 satang). The exempt ratio is 9,250 bps = 92.50% ≥ 90%, so the rule applies. Having elected it, the Hospital treats all common input VAT of the month, THB 1,234,567.89 (123,456,789 satang), as non-creditable.

```
185,000,000,000 × 10,000 = 1,850,000,000,000,000 ≥ 9,000 × 200,000,000,000 = 1,800,000,000,000,000 → rule applies
exempt ratio = 185,000,000,000 × 10,000 div 200,000,000,000 = 9,250 bps
Dr. Non-creditable input VAT expense    1,234,567.89
    Cr. Input VAT — common                  1,234,567.89
```

รายได้จากบริการรักษาพยาบาลที่ได้รับยกเว้นของปีก่อน 1,850,000,000.00 บาท (185,000,000,000 สตางค์) รายได้ที่ต้องเสียภาษีมูลค่าเพิ่ม 150,000,000.00 บาท (15,000,000,000 สตางค์) รวม 2,000,000,000.00 บาท (200,000,000,000 สตางค์) สัดส่วนรายได้ที่ได้รับยกเว้นเท่ากับ 9,250 bps = ร้อยละ 92.50 ซึ่งไม่น้อยกว่าร้อยละ 90 จึงเข้าหลักเกณฑ์ เมื่อโรงพยาบาลเลือกใช้หลักเกณฑ์แล้ว ภาษีซื้อที่ใช้ร่วมกันของเดือนทั้งจำนวน 1,234,567.89 บาท (123,456,789 สตางค์) เป็นภาษีซื้อที่นำมาหักไม่ได้ และบันทึกเป็นค่าใช้จ่ายตามรายการบัญชีข้างต้น

### 8.2 The rule does not apply and input VAT is apportioned / กรณีไม่เข้าหลักเกณฑ์และต้องเฉลี่ยภาษีซื้อ

Exempt revenue THB 1,780,000,000.00 (178,000,000,000 satang), VATable revenue THB 220,000,000.00 (22,000,000,000 satang), total THB 2,000,000,000.00 (200,000,000,000 satang): 8,900 bps = 89.00%, below 90%, so the rule does not apply. The month's common input VAT of 123,456,789 satang is apportioned: creditable 13,580,247 satang (THB 135,802.47) and non-creditable 109,876,542 satang (THB 1,098,765.42).

```
creditable     = 123,456,789 × 22,000,000,000 ÷ 200,000,000,000 = 13,580,246.79 → half-up 13,580,247 satang
integer form   = (2 × 123,456,789 × 22,000,000,000 + 200,000,000,000) div (2 × 200,000,000,000) = 13,580,247
non_creditable = 123,456,789 − 13,580,247 = 109,876,542 satang (check: 13,580,247 + 109,876,542 = 123,456,789)
Dr. Input VAT — creditable (PP.30)        135,802.47
Dr. Non-creditable input VAT expense    1,098,765.42
    Cr. Input VAT — common                  1,234,567.89
```

รายได้ที่ได้รับยกเว้น 1,780,000,000.00 บาท (178,000,000,000 สตางค์) รายได้ที่ต้องเสียภาษีมูลค่าเพิ่ม 220,000,000.00 บาท (22,000,000,000 สตางค์) รวม 2,000,000,000.00 บาท (200,000,000,000 สตางค์) คิดเป็น 8,900 bps = ร้อยละ 89.00 ซึ่งต่ำกว่าร้อยละ 90 จึงไม่เข้าหลักเกณฑ์ ต้องเฉลี่ยภาษีซื้อที่ใช้ร่วมกันของเดือนจำนวน 123,456,789 สตางค์ ได้ส่วนที่นำมาหักได้ 13,580,247 สตางค์ (135,802.47 บาท) และส่วนที่นำมาหักไม่ได้ 109,876,542 สตางค์ (1,098,765.42 บาท)

### 8.3 Boundary cases at 90% / กรณีขอบเขตที่ร้อยละ 90

Exempt revenue THB 1,799,800,000.00 of THB 2,000,000,000.00 = 89.99%: the rule does NOT apply and common input VAT is apportioned. Exempt revenue THB 1,800,000,000.00 = exactly 90.00%: the rule applies. Because the test uses "greater than or equal to" on exact integer cross-multiplication, 89.99% is never rounded up to 90%.

```
179,980,000,000 × 10,000 = 1,799,800,000,000,000 < 1,800,000,000,000,000  → does not apply (8,999 bps)
180,000,000,000 × 10,000 = 1,800,000,000,000,000 ≥ 1,800,000,000,000,000  → applies (9,000 bps)
```

รายได้ที่ได้รับยกเว้น 1,799,800,000.00 บาท จากรายได้รวม 2,000,000,000.00 บาท = ร้อยละ 89.99 ไม่เข้าหลักเกณฑ์ ต้องเฉลี่ยภาษีซื้อที่ใช้ร่วมกัน ส่วนรายได้ที่ได้รับยกเว้น 1,800,000,000.00 บาท = ร้อยละ 90.00 พอดี เข้าหลักเกณฑ์ เนื่องจากการทดสอบใช้เครื่องหมาย "มากกว่าหรือเท่ากับ" กับผลคูณไขว้ที่เป็นจำนวนเต็ม ร้อยละ 89.99 จึงไม่มีทางถูกปัดขึ้นเป็นร้อยละ 90

### 8.4 VAT-inclusive retail prices / ราคาขายปลีกที่รวมภาษีมูลค่าเพิ่มแล้ว

VAT is extracted from a VAT-inclusive price with `vat = round_half_up(gross × 7 ÷ 107)` and `net = gross − vat`. Parking THB 535.00 (53,500 satang): VAT 3,500 satang (THB 35.00), net 50,000 satang (THB 500.00). Cafeteria THB 1,000.00 (100,000 satang): VAT 6,542 satang (THB 65.42), net 93,458 satang (THB 934.58).

```
parking  : (2 × 53,500 × 7 + 107) div (2 × 107) = 749,107 div 214 = 3,500; net = 53,500 − 3,500 = 50,000
cafeteria: (2 × 100,000 × 7 + 107) div (2 × 107) = 1,400,107 div 214 = 6,542; net = 100,000 − 6,542 = 93,458
Dr. Cash 1,000.00 / Cr. Cafeteria revenue 934.58 / Cr. Output VAT 65.42
```

การถอดภาษีมูลค่าเพิ่มออกจากราคาที่รวมภาษีแล้วใช้สูตร `vat = round_half_up(gross × 7 ÷ 107)` และ `net = gross − vat` ค่าบริการที่จอดรถ 535.00 บาท (53,500 สตางค์) ได้ภาษีขาย 3,500 สตางค์ (35.00 บาท) และมูลค่าก่อนภาษี 50,000 สตางค์ (500.00 บาท) ส่วนค่าอาหารที่โรงอาหาร 1,000.00 บาท (100,000 สตางค์) ได้ภาษีขาย 6,542 สตางค์ (65.42 บาท) และมูลค่าก่อนภาษี 93,458 สตางค์ (934.58 บาท) โดยบันทึกบัญชีตามรายการข้างต้น

## 9. References / เอกสารอ้างอิง

- Revenue Code — Sec. 77/1 (definitions), 78 and 78/1 (tax point), 81(1)(ญ), 81(1)(ฌ) and 81(1)(ต) (exemptions), 82/3 (VAT computed as output tax less input tax), 82/5 (prohibited input tax), 82/6 (apportionment of input tax), 86/4 (tax invoice particulars) and 65 ter (6 bis).
- Director-General Notification on VAT (No. 29) — apportionment of input tax and the 90% rule; Royal Decree No. 243 — deductibility of non-creditable input VAT.
- Accounting Act B.E. 2543 — retention of accounting documents.
- Sibling documents: BO-GOV-001 (scope, Non-SaMD, Zero-PAN), BO-TAX-002 (doctor fees and facility-use fees), BO-LSW-001 (longstay packages), BO-GHA-001 (foreign-currency invoicing), BO-MMU-001 (inventory cost), BO-FMS-001 (equipment assets), BO-PDPA-001 (Zero-PHI).

- ประมวลรัษฎากร — มาตรา 77/1 (บทนิยาม), 78 และ 78/1 (ความรับผิดในการเสียภาษี), 81(1)(ญ), 81(1)(ฌ) และ 81(1)(ต) (การยกเว้นภาษี), 82/3 (การคำนวณภาษีจากภาษีขายหักด้วยภาษีซื้อ), 82/5 (ภาษีซื้อต้องห้าม), 82/6 (การเฉลี่ยภาษีซื้อ), 86/4 (รายการในใบกำกับภาษี) และ 65 ตรี (6 ทวิ)
- ประกาศอธิบดีกรมสรรพากร เกี่ยวกับภาษีมูลค่าเพิ่ม (ฉบับที่ 29) — การเฉลี่ยภาษีซื้อและหลักเกณฑ์ร้อยละ 90 และพระราชกฤษฎีกา (ฉบับที่ 243) — การถือภาษีซื้อที่นำมาหักไม่ได้เป็นรายจ่าย
- พระราชบัญญัติการบัญชี พ.ศ. 2543 — การเก็บรักษาเอกสารทางบัญชี
- เอกสารที่เกี่ยวข้อง: BO-GOV-001 (ขอบเขต Non-SaMD Zero-PAN), BO-TAX-002 (ค่าแพทย์และค่าใช้สถานที่), BO-LSW-001 (แพ็กเกจ longstay), BO-GHA-001 (ใบแจ้งหนี้สกุลเงินต่างประเทศ), BO-MMU-001 (ต้นทุนสินค้าคงคลัง), BO-FMS-001 (สินทรัพย์เครื่องมือแพทย์), BO-PDPA-001 (Zero-PHI)

## 10. Revision History / ประวัติการแก้ไข

| Version / ฉบับที่ | Date / วันที่ | Description / รายละเอียด | Author / ผู้จัดทำ |
| --- | --- | --- | --- |
| 1.0 | 2026-12-02 | Initial draft template | Document Control |
