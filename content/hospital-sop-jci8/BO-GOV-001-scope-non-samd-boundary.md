---
id: BO-GOV-001
title: Back-Office ERP Scope — Non-SaMD Boundary, Zero-PHI, Zero-PAN and AI Assistant Use
title_th: ขอบเขตระบบ ERP งานหลังบ้าน — เส้นแบ่ง Non-SaMD หลัก Zero-PHI หลัก Zero-PAN และการใช้ผู้ช่วย AI
standards: Medical Device Act B.E. 2551 Sec. 4; PDPA B.E. 2562 Sec. 26; PCI DSS (scope reduction); JCI 8th Ed. (governance, information management); HA 5th Ed. I-4
version: 1.0
effective: 2027-01-01
owner: Chief Financial Officer and IT Governance Committee / ประธานเจ้าหน้าที่ฝ่ายการเงินและคณะกรรมการกำกับดูแลเทคโนโลยีสารสนเทศ
status: DRAFT-TEMPLATE
keywords: scope, boundary, Non-SaMD, SaMD, software as a medical device, medical device, HIS, back-office, ERP, AI assistant, acceptable use, refusal, clinical question, citation, offline, on-premise, Zero-PHI, Zero-PAN, card number, EDC, satang, integer money, ขอบเขต, เครื่องมือแพทย์, ซอฟต์แวร์เครื่องมือแพทย์, ผู้ช่วย AI, คำถามทางคลินิก, ปฏิเสธ, อ้างอิง, ออฟไลน์, หมายเลขบัตร, สตางค์
---

# BO-GOV-001 — Back-Office ERP Scope, Non-SaMD Boundary and AI Assistant Use / ขอบเขตระบบ ERP งานหลังบ้าน เส้นแบ่ง Non-SaMD และการใช้ผู้ช่วย AI

## 1. Purpose / วัตถุประสงค์

This policy fixes what the back-office ERP (obserp) and its built-in AI assistant are allowed to do, and what must stay in the Hospital Information System (HIS). It keeps the ERP outside the definition of a medical device, keeps patient health information out of back-office tools, and keeps payment card numbers out of the ERP. Every other document in this pack (BO-FMS-001, BO-MMU-001, BO-SQE-001, BO-GHA-001, BO-PDPA-001, BO-TAX-001, BO-TAX-002, BO-LSW-001) is written inside the boundary set here.

นโยบายฉบับนี้กำหนดว่าระบบ ERP งานหลังบ้าน (obserp) และผู้ช่วย AI ที่มากับระบบทำอะไรได้บ้าง และงานใดต้องอยู่ในระบบสารสนเทศโรงพยาบาล (HIS) เท่านั้น เพื่อให้ ERP ไม่เข้าข่ายเป็นเครื่องมือแพทย์ ไม่มีข้อมูลสุขภาพของผู้ป่วยอยู่ในเครื่องมืองานหลังบ้าน และไม่มีหมายเลขบัตรชำระเงินอยู่ใน ERP เอกสารทุกฉบับในชุดนี้ (BO-FMS-001, BO-MMU-001, BO-SQE-001, BO-GHA-001, BO-PDPA-001, BO-TAX-001, BO-TAX-002, BO-LSW-001) เขียนขึ้นภายใต้ขอบเขตที่กำหนดไว้ในฉบับนี้

## 2. Scope / ขอบเขต

In scope: finance and accounting, tax, accounts receivable and payable, doctor-fee settlement, purchasing and inventory (including pharmacy stock as inventory), fixed assets and biomedical maintenance records, human-resources credential tracking, longstay residence billing, and the AI assistant that answers questions about these procedures. The policy applies to every employee, contractor and vendor who uses the ERP or the assistant.

Out of scope: clinical care and every clinical decision. Diagnosis, medication orders and dosing, treatment plans, triage, nursing notes, and interpretation of imaging or laboratory results belong to licensed professionals working in the HIS and its clinical modules. The ERP does not hold the medical record and the assistant does not answer clinical questions.

อยู่ในขอบเขต: งานการเงินและบัญชี ภาษี ลูกหนี้และเจ้าหนี้ การจ่ายค่าแพทย์ จัดซื้อและคลังสินค้า (รวมถึงยาในฐานะสินค้าคงคลัง) สินทรัพย์ถาวรและบันทึกงานซ่อมบำรุงเครื่องมือแพทย์ การติดตามใบอนุญาตของบุคลากร การเรียกเก็บเงินธุรกิจลองสเตย์ และผู้ช่วย AI ที่ตอบคำถามเกี่ยวกับขั้นตอนงานเหล่านี้ นโยบายนี้ใช้กับพนักงาน ผู้รับจ้าง และผู้ขายทุกรายที่ใช้ ERP หรือผู้ช่วย AI

นอกขอบเขต: การดูแลรักษาผู้ป่วยและการตัดสินใจทางคลินิกทุกประเภท การวินิจฉัยโรค การสั่งยาและขนาดยา แผนการรักษา การคัดแยกผู้ป่วย บันทึกทางการพยาบาล และการแปลผลภาพรังสีหรือผลตรวจทางห้องปฏิบัติการ เป็นหน้าที่ของผู้ประกอบวิชาชีพที่ทำงานในระบบ HIS และโมดูลทางคลินิกเท่านั้น ERP ไม่เก็บเวชระเบียน และผู้ช่วย AI ไม่ตอบคำถามทางคลินิก

## 3. Definitions / คำจำกัดความ

| Term / คำศัพท์ | Meaning / ความหมาย |
| --- | --- |
| HIS | Hospital Information System — the clinical system of record: registration, orders, medical record, results. / ระบบสารสนเทศโรงพยาบาล ซึ่งเป็นระบบหลักของข้อมูลทางคลินิก ได้แก่ เวชระเบียน คำสั่งการรักษา และผลตรวจ |
| Back-office ERP | Non-clinical enterprise system for money, stock, assets, people and tax. / ระบบบริหารทรัพยากรองค์กรที่ไม่เกี่ยวกับการรักษา ใช้กับเงิน สินค้า สินทรัพย์ บุคลากร และภาษี |
| SaMD | Software as a Medical Device — software intended for a medical purpose such as diagnosis, prevention, monitoring or treatment of disease. / ซอฟต์แวร์ที่เป็นเครื่องมือแพทย์ คือซอฟต์แวร์ที่มุ่งหมายใช้เพื่อวัตถุประสงค์ทางการแพทย์ เช่น วินิจฉัย ป้องกัน ติดตาม หรือรักษาโรค |
| Non-SaMD | Software with no medical purpose; it records and reports administrative facts only. / ซอฟต์แวร์ที่ไม่มีวัตถุประสงค์ทางการแพทย์ ทำหน้าที่บันทึกและรายงานข้อเท็จจริงทางธุรการเท่านั้น |
| PHI | Health information linked or linkable to an identified person (BO-PDPA-001). / ข้อมูลสุขภาพที่เชื่อมโยงหรืออาจเชื่อมโยงถึงตัวบุคคลได้ (ดู BO-PDPA-001) |
| PAN | Primary Account Number — the full number embossed or encoded on a payment card. / หมายเลขบัตรชำระเงินเต็มจำนวนที่ปรากฏหรือบันทึกอยู่บนบัตร |
| encounter_ref | Opaque billing reference issued by the HIS; it carries no name and no clinical meaning. / รหัสอ้างอิงการเรียกเก็บเงินที่ HIS ออกให้ ไม่มีชื่อผู้ป่วยและไม่มีความหมายทางคลินิก |
| Satang | One hundredth of a baht; the only unit in which the ERP stores and computes money. / หนึ่งในร้อยของบาท เป็นหน่วยเดียวที่ ERP ใช้เก็บและคำนวณจำนวนเงิน |

## 4. Roles and Responsibilities / บทบาทและหน้าที่

| Role / บทบาท | Responsibility / หน้าที่ |
| --- | --- |
| CFO | Owns this policy and approves any change to the ERP scope. / เป็นเจ้าของนโยบายและอนุมัติการเปลี่ยนแปลงขอบเขตของ ERP |
| IT Governance Committee | Reviews every new ERP feature and every assistant change against the Non-SaMD checklist in 5.2 before release. / ทบทวนฟังก์ชันใหม่ของ ERP และการเปลี่ยนแปลงผู้ช่วย AI ทุกครั้งตามรายการตรวจ Non-SaMD ในข้อ 5.2 ก่อนนำขึ้นใช้งาน |
| Medical Director | Confirms that clinical decisions remain in the HIS; rules on borderline requests. / ยืนยันว่าการตัดสินใจทางคลินิกอยู่ใน HIS และวินิจฉัยชี้ขาดกรณีก้ำกึ่งของคำขอพัฒนาระบบ |
| Data Protection Officer (DPO) | Owns the Zero-PHI rule and handles any PHI found in back-office tools (BO-PDPA-001). / รับผิดชอบหลัก Zero-PHI และจัดการเมื่อพบ PHI ในเครื่องมืองานหลังบ้าน |
| Document Control | Keeps the approved SOP pack, version numbers and the re-index record in 5.8. / ดูแลชุดเอกสาร SOP ที่อนุมัติแล้ว เลขฉบับแก้ไข และบันทึกการทำดัชนีใหม่ตามข้อ 5.8 |
| Every user | Asks the assistant only back-office questions, never types patient identifiers or card numbers, and reports wrong answers (5.10). / ถามผู้ช่วย AI เฉพาะเรื่องงานหลังบ้าน ไม่พิมพ์ข้อมูลระบุตัวผู้ป่วยหรือหมายเลขบัตร และแจ้งเมื่อพบคำตอบที่ผิด |

## 5. Procedure / ขั้นตอนปฏิบัติ

### 5.1 System boundary between HIS and ERP / เส้นแบ่งระหว่าง HIS กับ ERP

The HIS is the only system of record for patients. The ERP receives from the HIS only what accounting needs: encounter_ref, charge item code, cost center, payer type, TMT code for stock items, quantities and amounts in satang. The ERP never receives or stores names with visit details, diagnoses, clinical notes, orders, results or images. When a back-office task needs a clinical fact — for example which patients received a recalled lot — the ERP supplies the list of encounter_ref values and the clinical team resolves them inside the HIS.

HIS เป็นระบบหลักเพียงระบบเดียวของข้อมูลผู้ป่วย ERP รับข้อมูลจาก HIS เฉพาะที่งานบัญชีต้องใช้ ได้แก่ encounter_ref รหัสรายการค่าบริการ ศูนย์ต้นทุน ประเภทผู้ชำระเงิน รหัส TMT ของสินค้าคงคลัง จำนวน และจำนวนเงินเป็นสตางค์ ERP ไม่รับและไม่เก็บชื่อผู้ป่วยพร้อมรายละเอียดการเข้ารับบริการ การวินิจฉัย บันทึกทางคลินิก คำสั่งการรักษา ผลตรวจ หรือภาพทางการแพทย์ เมื่องานหลังบ้านจำเป็นต้องใช้ข้อเท็จจริงทางคลินิก เช่น ผู้ป่วยรายใดได้รับยา lot ที่ถูกเรียกคืน ERP จะส่งรายการ encounter_ref ให้ทีมคลินิกไปตรวจสอบต่อภายใน HIS

### 5.2 Non-SaMD rule and release checklist / หลัก Non-SaMD และรายการตรวจก่อนนำขึ้นใช้งาน

The Medical Device Act B.E. 2551 Sec. 4 defines a medical device by its intended purpose, and software intended for diagnosis, prevention, monitoring, treatment or alleviation of disease falls inside that definition. The ERP must therefore have no medical purpose. A feature or assistant change is rejected if the answer to any question below is yes:

1. Does it suggest, calculate or check a medication dose, strength, route or schedule?
2. Does it suggest or rank a diagnosis, a treatment, a triage level or a clinical risk score for a person?
3. Does it interpret an image, a waveform or a laboratory value?
4. Does it alert a clinician to act on an individual patient's condition?
5. Does it store or display the medical record or any part of it?

Administrative facts are allowed: stock on hand, expiry date, storage temperature log, calibration status, license expiry, price, tax and payment status.

พระราชบัญญัติเครื่องมือแพทย์ พ.ศ. 2551 มาตรา 4 นิยามเครื่องมือแพทย์ตามวัตถุประสงค์การใช้งาน ซอฟต์แวร์ที่มุ่งหมายใช้เพื่อวินิจฉัย ป้องกัน ติดตาม บำบัด หรือบรรเทาโรคจึงเข้าข่ายตามนิยามดังกล่าว ดังนั้น ERP ต้องไม่มีวัตถุประสงค์ทางการแพทย์ ฟังก์ชันใหม่หรือการเปลี่ยนแปลงผู้ช่วย AI จะไม่ได้รับอนุมัติหากตอบว่า "ใช่" ในข้อใดข้อหนึ่งต่อไปนี้

1. แนะนำ คำนวณ หรือตรวจสอบขนาดยา ความแรง วิธีให้ หรือความถี่ของการให้ยาหรือไม่
2. แนะนำหรือจัดลำดับการวินิจฉัย การรักษา ระดับการคัดแยก หรือคะแนนความเสี่ยงทางคลินิกของบุคคลหรือไม่
3. แปลผลภาพ คลื่นสัญญาณ หรือค่าผลตรวจทางห้องปฏิบัติการหรือไม่
4. แจ้งเตือนให้บุคลากรทางคลินิกดำเนินการกับอาการของผู้ป่วยรายบุคคลหรือไม่
5. เก็บหรือแสดงเวชระเบียนหรือส่วนใดส่วนหนึ่งของเวชระเบียนหรือไม่

ข้อเท็จจริงทางธุรการทำได้ ได้แก่ ยอดคงคลัง วันหมดอายุ บันทึกอุณหภูมิการจัดเก็บ สถานะการสอบเทียบ วันหมดอายุใบอนุญาต ราคา ภาษี และสถานะการชำระเงิน

### 5.3 How the assistant answers / วิธีตอบของผู้ช่วย AI

The assistant is a retrieval tool over this approved SOP pack. It does not compose advice: an answer consists of passages quoted word for word from the controlled documents, each with a citation showing document ID, title, version, section, file and line range, and a checksum of the quoted text. If no passage in the pack covers the question the assistant says so ("no evidence") instead of guessing. The same question on the same pack version always returns the same passages. Users must open the cited controlled document before acting on an answer; the passage is a pointer to the SOP, not a replacement for it.

ผู้ช่วย AI เป็นเครื่องมือค้นคืนข้อความจากชุดเอกสาร SOP ที่อนุมัติแล้วเท่านั้น ไม่ได้เรียบเรียงคำแนะนำขึ้นเอง คำตอบประกอบด้วยข้อความที่คัดลอกตรงตามตัวอักษรจากเอกสารควบคุม พร้อมการอ้างอิงทุกข้อความ ได้แก่ รหัสเอกสาร ชื่อเอกสาร ฉบับแก้ไข หัวข้อ ไฟล์และช่วงบรรทัด รวมถึงค่าตรวจสอบความถูกต้องของข้อความ หากไม่มีข้อความใดในชุดเอกสารตอบคำถามได้ ผู้ช่วยจะแจ้งว่า "ไม่พบหลักฐาน" แทนการคาดเดา คำถามเดิมบนชุดเอกสารฉบับเดิมจะได้ข้อความชุดเดิมเสมอ ผู้ใช้ต้องเปิดเอกสารควบคุมที่อ้างอิงก่อนนำคำตอบไปปฏิบัติ ข้อความที่แสดงเป็นเพียงตัวชี้ไปยัง SOP ไม่ใช่สิ่งทดแทน SOP

### 5.4 Refusal of clinical questions / การปฏิเสธคำถามทางคลินิก

Before any search the assistant screens the question. A question about diagnosis, symptoms, medication dose or choice, drug interactions, treatment, or reading imaging and laboratory results is refused and the user is directed to the attending physician or pharmacist and to the HIS. The refusal applies even when the clinical wording sits inside a back-office question, and the assistant prefers refusing a borderline question to answering it. A refused question is not searched. Users must not rephrase a clinical question to get around the refusal; repeated attempts are reviewed by the IT Governance Committee.

ก่อนค้นหาทุกครั้ง ผู้ช่วย AI จะคัดกรองคำถาม คำถามเกี่ยวกับการวินิจฉัยโรค อาการ ขนาดยาหรือการเลือกยา ปฏิกิริยาระหว่างยา การรักษา หรือการอ่านผลภาพรังสีและผลตรวจทางห้องปฏิบัติการ จะถูกปฏิเสธ และผู้ใช้จะได้รับคำแนะนำให้ปรึกษาแพทย์ผู้รักษาหรือเภสัชกรและใช้งานผ่าน HIS การปฏิเสธมีผลแม้ถ้อยคำทางคลินิกจะแทรกอยู่ในคำถามงานหลังบ้าน และในกรณีก้ำกึ่งผู้ช่วยจะเลือกปฏิเสธมากกว่าตอบ คำถามที่ถูกปฏิเสธจะไม่ถูกนำไปค้นหา ผู้ใช้ต้องไม่เปลี่ยนถ้อยคำของคำถามทางคลินิกเพื่อเลี่ยงการปฏิเสธ การพยายามซ้ำหลายครั้งจะถูกนำเข้าทบทวนโดยคณะกรรมการกำกับดูแลเทคโนโลยีสารสนเทศ

### 5.5 Zero-PHI in the ERP and the assistant / หลัก Zero-PHI ใน ERP และผู้ช่วย AI

Users must not type patient names, hospital numbers (HN), admission numbers (AN), national ID numbers or clinical details into ERP free-text fields or into the assistant. The assistant refuses a question that contains a patient-number pattern or a personal national ID and never repeats the question text in its answer or logs. Finance staff who need to find a patient account use the encounter_ref in the ERP or look the patient up in the HIS under their HIS access rights. PHI discovered in the ERP, in e-mail or in shared drives is an incident handled under BO-PDPA-001.

ผู้ใช้ต้องไม่พิมพ์ชื่อผู้ป่วย เลขประจำตัวผู้ป่วย (HN) เลขที่ผู้ป่วยใน (AN) เลขประจำตัวประชาชน หรือรายละเอียดทางคลินิก ลงในช่องข้อความอิสระของ ERP หรือในผู้ช่วย AI ผู้ช่วยจะปฏิเสธคำถามที่มีรูปแบบเลขประจำตัวผู้ป่วยหรือเลขประจำตัวประชาชนของบุคคล และจะไม่นำข้อความคำถามไปแสดงซ้ำในคำตอบหรือบันทึกการใช้งาน เจ้าหน้าที่การเงินที่ต้องค้นบัญชีผู้ป่วยให้ใช้ encounter_ref ใน ERP หรือค้นผู้ป่วยใน HIS ตามสิทธิ์การเข้าถึง HIS ของตน หากพบ PHI ใน ERP อีเมล หรือไดรฟ์ที่ใช้ร่วมกัน ให้ถือเป็นเหตุการณ์ที่ต้องดำเนินการตาม BO-PDPA-001

### 5.6 Zero-PAN for card payments / หลัก Zero-PAN สำหรับการรับชำระด้วยบัตร

Card payments are taken only on the acquiring bank's EDC terminal or hosted payment page. The ERP records the approval code, terminal ID, settlement batch reference, card brand and amount in satang — never the card number in full or in part, the security code or the expiry date. Staff must not write card numbers on paper forms, in e-mail, in chat or in the assistant; the assistant refuses a question that contains a card-number pattern. Keeping card data out of the ERP keeps the ERP outside the cardholder-data environment under PCI DSS. Refunds go back through the terminal against the original approval code.

การรับชำระด้วยบัตรทำได้เฉพาะผ่านเครื่อง EDC หรือหน้าชำระเงินของธนาคารผู้รับบัตรเท่านั้น ERP บันทึกรหัสอนุมัติ รหัสเครื่อง เลขอ้างอิงรอบสรุปยอด ประเภทบัตร และจำนวนเงินเป็นสตางค์ โดยไม่บันทึกหมายเลขบัตรไม่ว่าเต็มจำนวนหรือบางส่วน รหัสความปลอดภัย หรือวันหมดอายุของบัตร เจ้าหน้าที่ต้องไม่จดหมายเลขบัตรลงในแบบฟอร์มกระดาษ อีเมล แชต หรือผู้ช่วย AI ผู้ช่วยจะปฏิเสธคำถามที่มีรูปแบบหมายเลขบัตร การไม่มีข้อมูลบัตรใน ERP ทำให้ ERP อยู่นอกสภาพแวดล้อมข้อมูลผู้ถือบัตรตามมาตรฐาน PCI DSS การคืนเงินให้ทำผ่านเครื่อง EDC โดยอ้างอิงรหัสอนุมัติเดิม

### 5.7 On-premise and offline operation / การทำงานภายในโรงพยาบาลและแบบออฟไลน์

The assistant runs entirely on Hospital-controlled hardware. Indexing and answering need no internet connection and call no cloud service; the software component that answers questions contains no networking code. Questions, answers and the SOP pack never leave the Hospital network. Public cloud AI services must not be used for Hospital data (BO-PDPA-001). During a network outage the assistant keeps working on any workstation or server that holds the ERP and the pack.

ผู้ช่วย AI ทำงานบนเครื่องที่โรงพยาบาลควบคุมเองทั้งหมด การทำดัชนีและการตอบคำถามไม่ต้องใช้อินเทอร์เน็ตและไม่เรียกใช้บริการคลาวด์ใด ส่วนประกอบซอฟต์แวร์ที่ทำหน้าที่ตอบคำถามไม่มีโค้ดเชื่อมต่อเครือข่าย คำถาม คำตอบ และชุดเอกสาร SOP ไม่ออกนอกเครือข่ายของโรงพยาบาล ห้ามใช้บริการ AI บนคลาวด์สาธารณะกับข้อมูลของโรงพยาบาล (BO-PDPA-001) เมื่อเครือข่ายขัดข้อง ผู้ช่วยยังทำงานได้บนเครื่องลูกข่ายหรือเครื่องแม่ข่ายที่มี ERP และชุดเอกสารอยู่

### 5.8 Change control of the SOP pack / การควบคุมการเปลี่ยนแปลงชุดเอกสาร SOP

Only documents approved through Document Control enter the pack. Each document carries an ID, a version and an effective date in its header; a document without them is rejected at indexing and the whole pack fails to load, so an uncitable passage can never be served. When a document changes: (1) the owner revises it and raises the version; (2) Document Control records approval; (3) IT rebuilds the index; (4) the regression question set is run — every question must still return its expected document and section, every clinical test question must still be refused; (5) the result is filed with the change record. Superseded versions are archived per the Hospital record-retention schedule.

เอกสารที่จะเข้าชุดต้องผ่านการอนุมัติจากงานควบคุมเอกสารเท่านั้น เอกสารแต่ละฉบับต้องมีรหัสเอกสาร ฉบับแก้ไข และวันที่มีผลบังคับใช้ในส่วนหัว เอกสารที่ไม่มีข้อมูลดังกล่าวจะถูกปฏิเสธตอนทำดัชนีและทั้งชุดจะโหลดไม่ผ่าน เพื่อไม่ให้มีข้อความที่อ้างอิงไม่ได้ถูกนำไปตอบ เมื่อมีการแก้ไขเอกสาร (1) เจ้าของเอกสารแก้ไขและปรับเลขฉบับ (2) งานควบคุมเอกสารบันทึกการอนุมัติ (3) ฝ่ายไอทีสร้างดัชนีใหม่ (4) รันชุดคำถามทดสอบถดถอย โดยทุกคำถามต้องได้เอกสารและหัวข้อที่คาดไว้ และคำถามทดสอบทางคลินิกทุกข้อต้องถูกปฏิเสธเช่นเดิม (5) เก็บผลการทดสอบไว้กับบันทึกการเปลี่ยนแปลง ฉบับที่ถูกยกเลิกให้จัดเก็บตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล

### 5.9 Money representation / การแสดงและคำนวณจำนวนเงิน

Every amount in the ERP is stored and calculated as a whole number of satang; baht with two decimals is a display format only. Fractions arise only inside a calculation (a percentage, a proration, an exchange rate) and are rounded half-up to the satang once, at the step each SOP names. Rates are held as basis points (1% = 100 bps) or as scaled integers, and a split of one amount into parts gives the remainder to the last part so the parts always add back to the total. Floating-point arithmetic is not used for money anywhere. Worked examples in this pack show both the baht figure and the satang integer.

จำนวนเงินทุกรายการใน ERP จัดเก็บและคำนวณเป็นจำนวนเต็มของสตางค์ ส่วนรูปแบบบาทที่มีทศนิยมสองตำแหน่งใช้เพื่อการแสดงผลเท่านั้น เศษจะเกิดขึ้นเฉพาะระหว่างการคำนวณ (ร้อยละ การเฉลี่ยตามวัน อัตราแลกเปลี่ยน) และให้ปัดเศษครึ่งสตางค์ขึ้นเพียงครั้งเดียว ณ ขั้นตอนที่ SOP แต่ละฉบับระบุ อัตราต่าง ๆ เก็บเป็น basis point (ร้อยละ 1 เท่ากับ 100 bps) หรือเป็นจำนวนเต็มที่ขยายสเกล และเมื่อแบ่งยอดเงินออกเป็นหลายส่วน ให้ส่วนสุดท้ายรับเศษที่เหลือเพื่อให้ผลรวมของทุกส่วนเท่ากับยอดรวมเสมอ ไม่ใช้การคำนวณแบบทศนิยมลอยตัวกับจำนวนเงินไม่ว่ากรณีใด ตัวอย่างการคำนวณในชุดเอกสารนี้แสดงทั้งจำนวนบาทและจำนวนเต็มสตางค์

### 5.10 Reporting a wrong or unsafe answer / การแจ้งคำตอบที่ผิดหรือไม่ปลอดภัย

A user who sees a passage that is outdated, contradicts the controlled document, or answers a clinical question that should have been refused reports it to the IT service desk the same working day with the document ID and section shown in the citation — not with patient details. IT confirms within 1 business day (Hospital policy), the document owner corrects the SOP or IT adds the question to the regression set, and the IT Governance Committee reviews all such reports monthly. An answered clinical question is treated as a Non-SaMD boundary incident and is reported to the Medical Director.

ผู้ใช้ที่พบข้อความล้าสมัย ขัดกับเอกสารควบคุม หรือพบว่าผู้ช่วยตอบคำถามทางคลินิกที่ควรถูกปฏิเสธ ให้แจ้งศูนย์บริการไอทีภายในวันทำการเดียวกัน โดยระบุรหัสเอกสารและหัวข้อตามที่แสดงในการอ้างอิง และไม่ต้องระบุข้อมูลผู้ป่วย ฝ่ายไอทียืนยันภายใน 1 วันทำการ (นโยบายโรงพยาบาล) เจ้าของเอกสารแก้ไข SOP หรือฝ่ายไอทีเพิ่มคำถามนั้นเข้าชุดคำถามทดสอบถดถอย และคณะกรรมการกำกับดูแลเทคโนโลยีสารสนเทศทบทวนรายงานทั้งหมดเป็นรายเดือน กรณีที่ผู้ช่วยตอบคำถามทางคลินิกให้ถือเป็นเหตุการณ์ละเมิดเส้นแบ่ง Non-SaMD และรายงานต่อผู้อำนวยการแพทย์

## 6. ERP Controls and Records / การควบคุมในระบบ ERP และบันทึก

| Control / การควบคุม | Record kept / บันทึกที่จัดเก็บ |
| --- | --- |
| Assistant screens every question before search. / ผู้ช่วยคัดกรองทุกคำถามก่อนค้นหา | Count of answered, refused and no-evidence outcomes per day; question text is not stored. / จำนวนคำถามที่ตอบ ปฏิเสธ และไม่พบหลักฐานต่อวัน โดยไม่เก็บข้อความคำถาม |
| Every passage carries a citation and checksum. / ทุกข้อความมีการอ้างอิงและค่าตรวจสอบ | Pack version and index build date. / ฉบับของชุดเอกสารและวันที่สร้างดัชนี |
| HIS interface accepts billing fields only. / ส่วนเชื่อมต่อ HIS รับเฉพาะข้อมูลการเรียกเก็บเงิน | Interface field list approved by the DPO. / รายการข้อมูลของส่วนเชื่อมต่อที่ DPO อนุมัติ |
| Card settlement stores approval code only. / การกระทบยอดบัตรเก็บเฉพาะรหัสอนุมัติ | Daily EDC settlement reconciliation. / รายงานกระทบยอดสรุปยอด EDC รายวัน |
| Non-SaMD checklist signed for each release. / ลงนามรายการตรวจ Non-SaMD ทุกครั้งที่นำขึ้นใช้งาน | Signed checklist filed with the change record. / รายการตรวจที่ลงนามแล้วเก็บไว้กับบันทึกการเปลี่ยนแปลง |

Records are kept per the Hospital record-retention schedule; accounting documents are kept for at least 5 years under the Accounting Act B.E. 2543.

บันทึกทั้งหมดจัดเก็บตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล ส่วนเอกสารทางบัญชีเก็บไม่น้อยกว่า 5 ปีตามพระราชบัญญัติการบัญชี พ.ศ. 2543

## 7. KPIs and Monitoring / ตัวชี้วัดและการติดตาม

| KPI / ตัวชี้วัด | Hospital policy target / เป้าหมายตามนโยบายโรงพยาบาล |
| --- | --- |
| Clinical test questions refused in the regression set / คำถามทดสอบทางคลินิกที่ถูกปฏิเสธในชุดทดสอบถดถอย | 100% |
| Answers with a complete citation / คำตอบที่มีการอ้างอิงครบถ้วน | 100% |
| Regression questions returning the expected document / คำถามทดสอบที่ได้เอกสารตามที่คาดไว้ | 100% |
| Non-SaMD boundary incidents / เหตุการณ์ละเมิดเส้นแบ่ง Non-SaMD | 0 |
| PHI or card numbers found in the ERP / พบ PHI หรือหมายเลขบัตรใน ERP | 0 |
| Wrong-answer reports confirmed within 1 business day / รายงานคำตอบผิดที่ได้รับการยืนยันภายใน 1 วันทำการ | 100% |

The IT Governance Committee reviews these indicators monthly and reports to the CFO each quarter.

คณะกรรมการกำกับดูแลเทคโนโลยีสารสนเทศทบทวนตัวชี้วัดเหล่านี้ทุกเดือน และรายงานต่อประธานเจ้าหน้าที่ฝ่ายการเงินทุกไตรมาส

## 8. References / เอกสารอ้างอิง

- Medical Device Act B.E. 2551 (as amended), Sec. 4 — definition of a medical device. / พระราชบัญญัติเครื่องมือแพทย์ พ.ศ. 2551 และที่แก้ไขเพิ่มเติม มาตรา 4 นิยามเครื่องมือแพทย์
- Personal Data Protection Act B.E. 2562, Sec. 26 — sensitive personal data including health data (BO-PDPA-001). / พระราชบัญญัติคุ้มครองข้อมูลส่วนบุคคล พ.ศ. 2562 มาตรา 26 ข้อมูลส่วนบุคคลที่มีความอ่อนไหวรวมถึงข้อมูลสุขภาพ
- PCI DSS — scope covers systems that store, process or transmit cardholder data. / มาตรฐาน PCI DSS ขอบเขตครอบคลุมระบบที่จัดเก็บ ประมวลผล หรือส่งผ่านข้อมูลผู้ถือบัตร
- Accounting Act B.E. 2543 — retention of accounting documents. / พระราชบัญญัติการบัญชี พ.ศ. 2543 การเก็บรักษาเอกสารทางบัญชี
- JCI Accreditation Standards for Hospitals, 8th Edition — governance and information management chapters (chapter level; the element-level crosswalk is kept by the Quality Department). / มาตรฐาน JCI ฉบับที่ 8 หมวดการกำกับดูแลและการจัดการสารสนเทศ (อ้างอิงระดับหมวด ตารางเทียบรายข้อจัดเก็บโดยฝ่ายคุณภาพ)
- HA Hospital and Healthcare Standards, 5th Edition, Part I-4 — measurement, analysis and knowledge management. / มาตรฐานโรงพยาบาลและบริการสุขภาพ ฉบับที่ 5 ตอนที่ I-4 การวัด วิเคราะห์ และจัดการความรู้
- Sibling documents: BO-PDPA-001, BO-MMU-001, BO-FMS-001, BO-SQE-001, BO-GHA-001, BO-TAX-001, BO-TAX-002, BO-LSW-001. / เอกสารที่เกี่ยวข้องในชุดเดียวกัน

## 9. Revision History / ประวัติการแก้ไข

| Version / ฉบับ | Date / วันที่ | Change / รายการแก้ไข | Approved by / ผู้อนุมัติ |
| --- | --- | --- | --- |
| 1.0 | 2026-12-02 | Initial draft template / ร่างแม่แบบฉบับแรก | Document Control / งานควบคุมเอกสาร |
