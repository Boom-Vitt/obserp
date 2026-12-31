---
id: BO-PDPA-001
title: PDPA Section 26 Sensitive Data and Google Workspace Zero-PHI Policy
title_th: นโยบายข้อมูลส่วนบุคคลที่มีความอ่อนไหวตามมาตรา 26 และหลัก Zero-PHI บน Google Workspace
standards: PDPA B.E. 2562 Sec. 26, 28–29, 37, 39, 41; National Health Act B.E. 2550 Sec. 7; ISO/IEC 27001:2022 A.5.18; JCI 8th Ed. (information management)
version: 1.0
effective: 2027-01-01
owner: Data Protection Officer (DPO) with IT Security / เจ้าหน้าที่คุ้มครองข้อมูลส่วนบุคคล (DPO) ร่วมกับฝ่ายความมั่นคงปลอดภัยสารสนเทศ
status: DRAFT-TEMPLATE
keywords: PDPA, พ.ร.บ.คุ้มครองข้อมูลส่วนบุคคล, มาตรา 26, Section 26, sensitive personal data, ข้อมูลส่วนบุคคลที่มีความอ่อนไหว, ข้อมูลอ่อนไหว, ข้อมูลสุขภาพ, PHI, Zero-PHI, Google Workspace, Gmail, Google Drive, DLP, data loss prevention, cross-border transfer, โอนข้อมูลไปต่างประเทศ, data breach, เหตุละเมิดข้อมูลส่วนบุคคล, แจ้งเหตุ 72 ชั่วโมง, DPO, เจ้าหน้าที่คุ้มครองข้อมูลส่วนบุคคล, ผู้ควบคุมข้อมูลส่วนบุคคล, ROPA, SSO, offboarding, สคส., PDPC
---

# BO-PDPA-001 — PDPA Section 26 Sensitive Data and Google Workspace Zero-PHI Policy / นโยบายข้อมูลส่วนบุคคลที่มีความอ่อนไหวตามมาตรา 26 และหลัก Zero-PHI บน Google Workspace

## 1. Purpose / วัตถุประสงค์

This policy sets out how the Hospital, as data controller, protects sensitive personal data under Section 26 of the Personal Data Protection Act B.E. 2562 (PDPA, fully in force since 1 June 2022) in its back-office systems. It establishes the "Zero-PHI to Workspace" rule: protected health information (PHI) must never be stored in or sent through Google Workspace. It gives back-office staff, IT Security and the Data Protection Officer (DPO) one operational rule set — data classification, what may go to Workspace, the outbound DLP guard, sign-in and offboarding, and the response when PHI is found in the wrong place — so that the ERP (obserp) stays a non-clinical system holding billing references only.

นโยบายฉบับนี้กำหนดวิธีที่โรงพยาบาลในฐานะผู้ควบคุมข้อมูลส่วนบุคคลใช้คุ้มครองข้อมูลส่วนบุคคลที่มีความอ่อนไหวตามมาตรา 26 แห่งพระราชบัญญัติคุ้มครองข้อมูลส่วนบุคคล พ.ศ. 2562 (PDPA ซึ่งมีผลใช้บังคับเต็มรูปแบบตั้งแต่วันที่ 1 มิถุนายน 2565) ในระบบงานสนับสนุน (back-office) และกำหนดหลัก "Zero-PHI to Workspace" คือ ห้ามจัดเก็บหรือส่งข้อมูลสุขภาพที่ระบุตัวบุคคลได้ (PHI) ผ่าน Google Workspace โดยเด็ดขาด เพื่อให้เจ้าหน้าที่ back-office ฝ่ายความมั่นคงปลอดภัยสารสนเทศ และเจ้าหน้าที่คุ้มครองข้อมูลส่วนบุคคล (DPO) ใช้หลักปฏิบัติชุดเดียวกัน ทั้งเรื่องการจัดชั้นข้อมูล สิ่งที่นำเข้า Workspace ได้ ด่านตรวจ DLP ขาออก การเข้าสู่ระบบและการยกเลิกสิทธิ์ และการตอบสนองเมื่อพบ PHI ผิดที่ โดยระบบ ERP (obserp) ยังคงเป็นระบบที่ไม่ใช่งานคลินิกและเก็บเฉพาะเลขอ้างอิงทางการเงินเท่านั้น

## 2. Scope / ขอบเขต

This policy applies to all employees, physicians, contractors and vendor personnel who use the ERP, Google Workspace (Gmail, Drive, Docs, Sheets, Chat, Calendar, Meet) or any back-office export, notification or report. It covers all personal data processed in the ERP — staff and HR data, vendor and payer contacts, longstay resident billing contacts — and every integration that sends data out of the ERP.

Out of scope: clinical decisions, the medical record and all patient-level health data stay in the HIS and on-premise clinical systems under the Hospital's medical-record policies; this document does not govern how clinicians document or deliver care. The ERP scope, the Non-SaMD and Zero-PAN rules and the use of the AI assistant are defined in BO-GOV-001.

นโยบายนี้ใช้กับพนักงาน แพทย์ ผู้รับจ้าง และบุคลากรของผู้ขายทุกคนที่ใช้งานระบบ ERP, Google Workspace (Gmail, Drive, Docs, Sheets, Chat, Calendar, Meet) หรือการส่งออกข้อมูล การแจ้งเตือน และรายงานของงาน back-office ครอบคลุมข้อมูลส่วนบุคคลทั้งหมดที่ประมวลผลใน ERP ได้แก่ ข้อมูลบุคลากรและงานทรัพยากรบุคคล ผู้ติดต่อของผู้ขายและผู้จ่ายเงิน ผู้ติดต่อด้านการเรียกเก็บเงินของผู้พักอาศัย longstay รวมถึงการเชื่อมต่อทุกรายการที่ส่งข้อมูลออกจาก ERP

นอกขอบเขต: การตัดสินใจทางคลินิก เวชระเบียน และข้อมูลสุขภาพระดับผู้ป่วยทั้งหมดอยู่ในระบบ HIS และระบบคลินิกภายในโรงพยาบาล (on-premise) ภายใต้นโยบายเวชระเบียนของโรงพยาบาล เอกสารนี้ไม่ได้กำกับวิธีบันทึกหรือให้การดูแลรักษาของบุคลากรทางคลินิก ส่วนขอบเขตของ ERP หลัก Non-SaMD หลัก Zero-PAN และการใช้ผู้ช่วย AI กำหนดไว้ใน BO-GOV-001

## 3. Definitions / คำจำกัดความ

- Sensitive personal data — the categories listed in PDPA Sec. 26, including health data, disability, genetic data and biometric data (full list in 5.1).
- PHI (protected health information) — for this policy, any health data linked or linkable to a person: patient name with a visit, HN/AN, national ID with clinical context, diagnosis or ICD codes, laboratory or imaging results, medication lists, medical reports, and GOP letters that contain medical details.
- Data controller and data processor — the Hospital is the controller; a vendor that processes personal data on the Hospital's instructions under a data processing agreement is a processor.
- Opaque reference — an identifier such as `encounter_ref` or a document number that by itself reveals neither identity nor health information.
- Personal-data breach — loss of personal data, or access to, use, alteration or disclosure of it without authority.

- ข้อมูลส่วนบุคคลที่มีความอ่อนไหว — ข้อมูลประเภทที่ระบุไว้ในมาตรา 26 ของ PDPA เช่น ข้อมูลสุขภาพ ความพิการ ข้อมูลพันธุกรรม และข้อมูลชีวภาพ (รายการเต็มดูข้อ 5.1)
- PHI (ข้อมูลสุขภาพที่ระบุตัวบุคคลได้) — ตามนโยบายนี้หมายถึงข้อมูลสุขภาพใด ๆ ที่เชื่อมโยงหรืออาจเชื่อมโยงถึงตัวบุคคลได้ ได้แก่ ชื่อผู้ป่วยคู่กับการมารับบริการ เลข HN/AN เลขประจำตัวประชาชนที่อยู่ในบริบททางคลินิก การวินิจฉัยหรือรหัส ICD ผลตรวจทางห้องปฏิบัติการหรือภาพวินิจฉัย รายการยา รายงานทางการแพทย์ และหนังสือ GOP ที่มีรายละเอียดทางการแพทย์
- ผู้ควบคุมข้อมูลส่วนบุคคลและผู้ประมวลผลข้อมูลส่วนบุคคล — โรงพยาบาลเป็นผู้ควบคุมข้อมูลส่วนบุคคล ส่วนผู้ขายที่ประมวลผลข้อมูลตามคำสั่งของโรงพยาบาลภายใต้ข้อตกลงการประมวลผลข้อมูลส่วนบุคคลเป็นผู้ประมวลผลข้อมูลส่วนบุคคล
- เลขอ้างอิงแบบไม่ระบุตัวตน (opaque reference) — รหัสเช่น `encounter_ref` หรือเลขที่เอกสาร ซึ่งโดยตัวเองไม่เปิดเผยทั้งตัวบุคคลและข้อมูลสุขภาพ
- เหตุการละเมิดข้อมูลส่วนบุคคล — การที่ข้อมูลส่วนบุคคลสูญหาย หรือถูกเข้าถึง ใช้ เปลี่ยนแปลง หรือเปิดเผยโดยปราศจากอำนาจ

## 4. Roles and Responsibilities / บทบาทและหน้าที่

- Hospital Director and Executive Committee — accountable as data controller; approve this policy.
- DPO (PDPA Sec. 41–42) — advises on and monitors compliance, keeps the ROPA and breach register, assesses incidents, decides on notification, and is the contact for the Office of the PDPC and data subjects.
- IT Security — runs Workspace security settings, SSO, the DLP guard and its logs; contains incidents; audits Workspace quarterly.
- ERP system owner — keeps the ERP free of clinical fields; reviews each new export, notification template and integration before release.
- Human Resources — triggers offboarding; restricts staff personal data to HR roles (BO-SQE-001); records training and confidentiality undertakings.
- Department heads — classify their teams' information and approve access.
- Medical Records — the only unit that releases medical reports, from the HIS through approved secure channels.
- All users — keep PHI out of Workspace; report suspected PHI or a breach to the DPO at once.

- ผู้อำนวยการโรงพยาบาลและคณะกรรมการบริหาร — รับผิดชอบในฐานะผู้ควบคุมข้อมูลส่วนบุคคล และอนุมัตินโยบายนี้
- DPO (มาตรา 41–42 ของ PDPA) — ให้คำแนะนำและตรวจสอบการปฏิบัติตามกฎหมาย ดูแล ROPA และทะเบียนเหตุละเมิด ประเมินเหตุการณ์ ตัดสินใจเรื่องการแจ้งเหตุ และประสานงานกับสำนักงานคณะกรรมการคุ้มครองข้อมูลส่วนบุคคล (สคส.) และเจ้าของข้อมูล
- ฝ่ายความมั่นคงปลอดภัยสารสนเทศ (IT Security) — ดูแลการตั้งค่าความปลอดภัยของ Workspace ระบบ SSO ด่านตรวจ DLP และ log จำกัดวงความเสียหายเมื่อเกิดเหตุ และตรวจสอบ Workspace รายไตรมาส
- ผู้ดูแลระบบ ERP — ดูแลให้ ERP ไม่มีฟิลด์ทางคลินิก และทบทวนไฟล์ส่งออก แม่แบบการแจ้งเตือน และการเชื่อมต่อใหม่ทุกรายการก่อนเปิดใช้
- ฝ่ายทรัพยากรบุคคล — แจ้งการพ้นสภาพเพื่อยกเลิกสิทธิ์ จำกัดข้อมูลส่วนบุคคลของบุคลากรไว้เฉพาะสิทธิ์ HR (BO-SQE-001) บันทึกการอบรมและหนังสือรักษาความลับ
- หัวหน้าหน่วยงาน — จัดชั้นข้อมูลของหน่วยงานตนและอนุมัติสิทธิ์การเข้าถึง
- งานเวชระเบียน — หน่วยงานเดียวที่ส่งมอบรายงานทางการแพทย์ โดยส่งจากระบบ HIS ผ่านช่องทางปลอดภัยที่ได้รับอนุมัติ
- ผู้ใช้งานทุกคน — ไม่นำ PHI เข้า Workspace และแจ้ง DPO ทันทีเมื่อสงสัยว่ามี PHI หรือเกิดเหตุละเมิด

## 5. Procedure / ขั้นตอนปฏิบัติ

### 5.1 Sensitive personal data and the Section 26 basis / ข้อมูลอ่อนไหวและฐานทางกฎหมายตามมาตรา 26

PDPA Sec. 26 provides that sensitive personal data — racial or ethnic origin, political opinions, religious or philosophical beliefs, sexual behaviour, criminal records, health data, disability, trade-union information, genetic data, biometric data, or other data prescribed by the Committee — may not be collected without the explicit consent of the data subject, except in the cases listed in that section. The listed cases include:

- preventing or suppressing danger to a person's life, body or health where the data subject cannot give consent;
- establishing, complying with, exercising or defending legal claims;
- necessity for compliance with law for purposes such as preventive or occupational medicine, medical diagnosis, provision of health or social care, medical treatment, management of health services, public-health interest, employment protection, social security and national health security, research with safeguards, and substantial public interest.

มาตรา 26 ของ PDPA กำหนดว่า ข้อมูลส่วนบุคคลที่มีความอ่อนไหว ได้แก่ เชื้อชาติ เผ่าพันธุ์ ความคิดเห็นทางการเมือง ความเชื่อในลัทธิ ศาสนาหรือปรัชญา พฤติกรรมทางเพศ ประวัติอาชญากรรม ข้อมูลสุขภาพ ความพิการ ข้อมูลสหภาพแรงงาน ข้อมูลพันธุกรรม ข้อมูลชีวภาพ หรือข้อมูลอื่นตามที่คณะกรรมการประกาศกำหนด จะเก็บรวบรวมโดยไม่ได้รับความยินยอมโดยชัดแจ้งจากเจ้าของข้อมูลส่วนบุคคลไม่ได้ เว้นแต่เข้ากรณีที่มาตราดังกล่าวระบุไว้ ซึ่งรวมถึง

- เพื่อป้องกันหรือระงับอันตรายต่อชีวิต ร่างกาย หรือสุขภาพของบุคคล ในกรณีที่เจ้าของข้อมูลส่วนบุคคลไม่สามารถให้ความยินยอมได้
- เพื่อการก่อตั้งสิทธิเรียกร้องตามกฎหมาย การปฏิบัติตามหรือการใช้สิทธิเรียกร้องตามกฎหมาย หรือการยกขึ้นต่อสู้สิทธิเรียกร้องตามกฎหมาย
- เป็นการจำเป็นในการปฏิบัติตามกฎหมายเพื่อวัตถุประสงค์ เช่น เวชศาสตร์ป้องกันหรืออาชีวเวชศาสตร์ การวินิจฉัยโรคทางการแพทย์ การให้บริการด้านสุขภาพหรือด้านสังคม การรักษาทางการแพทย์ การจัดการด้านสุขภาพ ประโยชน์สาธารณะด้านการสาธารณสุข การคุ้มครองแรงงาน การประกันสังคม หลักประกันสุขภาพแห่งชาติ การวิจัยที่มีมาตรการคุ้มครอง และประโยชน์สาธารณะที่สำคัญ

### 5.2 Data classification and confidentiality of health information / การจัดชั้นข้อมูลและความลับของข้อมูลสุขภาพ

The owner of each document, dataset or message classifies it when it is created, using the four levels below (Hospital policy); when in doubt, use the higher level and ask the DPO. Health information carries a second duty of confidentiality: the National Health Act B.E. 2550 Sec. 7 provides that personal health information is confidential and may not be disclosed in a way that causes damage to the person, except by the person's will or as a specific law requires.

| Level / ระดับ | Examples / ตัวอย่าง | Where it may be kept / จัดเก็บได้ที่ |
| --- | --- | --- |
| Public / เปิดเผยได้ | Published price lists, job postings / อัตราค่าบริการที่ประกาศ ประกาศรับสมัครงาน | Any system / ทุกระบบ |
| Internal / ใช้ภายใน | Policies, vendor purchase orders, rosters without clinical notes / นโยบาย ใบสั่งซื้อ ตารางเวรที่ไม่มีบันทึกทางคลินิก | ERP and Workspace / ERP และ Workspace |
| Confidential / ลับ | Staff personal data, contracts, finance reports without patient identifiers / ข้อมูลส่วนบุคคลของบุคลากร สัญญา รายงานการเงินที่ไม่มีตัวระบุผู้ป่วย | ERP with restricted roles; Workspace only for items allowed in 5.3 / ERP แบบจำกัดสิทธิ์ และ Workspace เฉพาะรายการที่ข้อ 5.3 อนุญาต |
| Restricted-PHI / ลับที่สุด (PHI) | Any PHI as defined in section 3 / PHI ทุกประเภทตามข้อ 3 | HIS and on-premise systems only / เฉพาะ HIS และระบบ on-premise |

หน่วยงานเจ้าของเอกสาร ชุดข้อมูล หรือข้อความแต่ละรายการเป็นผู้จัดชั้นข้อมูลตั้งแต่ตอนสร้าง โดยใช้สี่ระดับตามตารางข้างต้น (นโยบายโรงพยาบาล) หากไม่แน่ใจให้ใช้ระดับที่สูงกว่าและปรึกษา DPO ข้อมูลสุขภาพยังมีหน้าที่รักษาความลับอีกชั้นหนึ่ง กล่าวคือ มาตรา 7 แห่งพระราชบัญญัติสุขภาพแห่งชาติ พ.ศ. 2550 กำหนดให้ข้อมูลด้านสุขภาพของบุคคลเป็นความลับส่วนบุคคล จะนำไปเปิดเผยในประการที่ทำให้บุคคลนั้นเสียหายไม่ได้ เว้นแต่เป็นไปตามความประสงค์ของบุคคลนั้นหรือมีกฎหมายเฉพาะบัญญัติให้ต้องเปิดเผย

### 5.3 Zero-PHI rule for Google Workspace / หลัก Zero-PHI สำหรับ Google Workspace

Google Workspace offers data-region selection only for the United States and Europe; there is no Thailand data region. Storing or sending PHI through Gmail, Drive, Docs, Sheets, Chat, Calendar or Meet would therefore be a cross-border transfer of sensitive personal data, which PDPA Sec. 28–29 permits only where the destination has an adequate data-protection standard, or a listed exception or appropriate safeguards apply. The Hospital therefore prohibits PHI in Google Workspace entirely: staff must not store patient information in Drive or send it by Gmail.

- Allowed: opaque document references (PO, invoice, approval deep links), vendor purchase orders, policies, rosters without clinical notes, and finance reports without patient identifiers.
- Prohibited: anything classified Restricted-PHI, including screenshots or photos of HIS screens, patient lists, medical reports, GOP letters with medical details, and patient details in calendar invitations, chat messages or meeting recordings.
- If a task seems to need PHI in Workspace, stop: use the HIS or the payer's secure portal (BO-GHA-001), or ask the DPO.

Google Workspace ให้เลือกภูมิภาคจัดเก็บข้อมูล (data region) ได้เฉพาะสหรัฐอเมริกาและยุโรป ไม่มีภูมิภาคในประเทศไทย การจัดเก็บหรือส่ง PHI ผ่าน Gmail, Drive, Docs, Sheets, Chat, Calendar หรือ Meet จึงเท่ากับการส่งหรือโอนข้อมูลส่วนบุคคลที่มีความอ่อนไหวไปยังต่างประเทศ ซึ่งมาตรา 28–29 ของ PDPA อนุญาตเฉพาะเมื่อประเทศปลายทางมีมาตรฐานการคุ้มครองข้อมูลส่วนบุคคลที่เพียงพอ หรือเข้าข้อยกเว้นที่กฎหมายระบุ หรือมีมาตรการคุ้มครองที่เหมาะสม โรงพยาบาลจึงห้ามจัดเก็บ PHI ใน Google Workspace และห้ามส่งข้อมูลผู้ป่วยทาง Gmail หรือบริการอื่นของ Workspace โดยเด็ดขาด

- อนุญาต: เลขอ้างอิงเอกสารแบบไม่ระบุตัวตน (PO ใบแจ้งหนี้ ลิงก์อนุมัติ) ใบสั่งซื้อของผู้ขาย นโยบาย ตารางเวรที่ไม่มีบันทึกทางคลินิก และรายงานการเงินที่ไม่มีตัวระบุผู้ป่วย
- ห้าม: ทุกอย่างที่จัดชั้นเป็น Restricted-PHI รวมถึงภาพหน้าจอหรือภาพถ่ายหน้าจอ HIS รายชื่อผู้ป่วย รายงานทางการแพทย์ หนังสือ GOP ที่มีรายละเอียดทางการแพทย์ และรายละเอียดผู้ป่วยในนัดหมายปฏิทิน ข้อความแชต หรือการบันทึกการประชุม
- หากงานใดดูเหมือนต้องใช้ PHI ใน Workspace ให้หยุด แล้วใช้ระบบ HIS หรือ secure portal ของผู้จ่ายเงิน (BO-GHA-001) หรือปรึกษา DPO

### 5.4 ERP data minimisation and opaque notifications / การเก็บข้อมูลเท่าที่จำเป็นใน ERP และการแจ้งเตือนแบบไม่ระบุตัวตน

The ERP keeps billing references only: `encounter_ref`, cost center, payer type, TMT code and satang amounts. It never stores clinical notes or diagnoses. Users must not type patient names, HN/AN or clinical details into remarks, attachment names or journal descriptions.

- Approval and reminder e-mails are opaque deep links — for example "Document PO-… awaits your approval" — with zero PII/PHI in the subject or body; the recipient signs in to the ERP to see the detail.
- Exports and reports sent to Workspace carry document numbers, cost centers and amounts, never patient identifiers.
- Lot-trace and recall reports list issue transactions by department and `encounter_ref` only; the clinical team identifies and contacts patients inside the HIS (BO-MMU-001).
- Staff license numbers are limited to restricted HR roles (BO-SQE-001); physicians' DF and withholding-tax data to authorised finance roles (BO-TAX-002).

ERP เก็บเฉพาะเลขอ้างอิงเพื่อการเรียกเก็บเงิน ได้แก่ `encounter_ref` ศูนย์ต้นทุน ประเภทผู้จ่ายเงิน รหัส TMT และจำนวนเงินเป็นสตางค์ ไม่เก็บบันทึกทางคลินิกหรือการวินิจฉัย ผู้ใช้ต้องไม่พิมพ์ชื่อผู้ป่วย เลข HN/AN หรือรายละเอียดทางคลินิกลงในช่องหมายเหตุ ชื่อไฟล์แนบ หรือคำอธิบายรายการบัญชี

- อีเมลขออนุมัติและอีเมลเตือนเป็นลิงก์แบบไม่ระบุตัวตน (opaque deep link) เช่น "Document PO-… awaits your approval" ไม่มีข้อมูลส่วนบุคคลหรือ PHI ทั้งในหัวเรื่องและเนื้อความ ผู้รับต้องลงชื่อเข้าใช้ ERP เพื่อดูรายละเอียด
- ไฟล์ส่งออกและรายงานที่ส่งไป Workspace มีเพียงเลขที่เอกสาร ศูนย์ต้นทุน และจำนวนเงิน ไม่มีตัวระบุผู้ป่วย
- รายงานติดตาม lot และการเรียกคืนแสดงรายการเบิกจ่ายตามหน่วยงานและ `encounter_ref` เท่านั้น ทีมคลินิกเป็นผู้ระบุตัวและติดต่อผู้ป่วยในระบบ HIS (BO-MMU-001)
- เลขที่ใบอนุญาตประกอบวิชาชีพของบุคลากรจำกัดเฉพาะสิทธิ์ HR (BO-SQE-001) ส่วนข้อมูลค่าแพทย์ (DF) และภาษีหัก ณ ที่จ่ายของแพทย์จำกัดเฉพาะผู้มีสิทธิ์ด้านการเงิน (BO-TAX-002)

### 5.5 Outbound DLP guard / ด่านตรวจ DLP ขาออก

Every e-mail, notification and export from the ERP to Workspace passes an outbound DLP guard that is fail-closed: if the guard cannot evaluate a message, the message is not sent. The guard blocks content matching any rule in the table. Blocked messages are logged as security events without the payload (sender, template, rule and time only). IT Security reviews every block within 2 business days (Hospital policy), classifies it as a true or false positive and, for a true positive, opens an incident under 5.8. Users must not reword a message to get it past the guard; IT Security fixes a false positive by changing the rule or template.

| Rule / กฎ | What is detected / สิ่งที่ตรวจจับ |
| --- | --- |
| National ID / เลขประจำตัวประชาชน | Thai 13-digit national ID validated by its Mod-11 check digit / เลข 13 หลักที่ผ่านการตรวจหลักตรวจสอบแบบ Mod-11 |
| HN and AN / เลข HN และ AN | Hospital-number and admission-number patterns / รูปแบบเลขประจำตัวผู้ป่วยและเลขที่ผู้ป่วยใน |
| ICD-10 | ICD-10 codes in clinical context / รหัส ICD-10 ที่อยู่ในบริบททางคลินิก |
| Clinical keywords / คำสำคัญทางคลินิก | diagnosis, วินิจฉัย, เวชระเบียน, ผลตรวจ, HIV and similar terms / และคำอื่นในลักษณะเดียวกัน |
| Payment card / บัตรชำระเงิน | Card-number-like digit strings that pass the Luhn check (Zero-PAN, BO-GOV-001) / ชุดตัวเลขลักษณะเลขบัตรที่ผ่านการตรวจแบบ Luhn |

อีเมล การแจ้งเตือน และไฟล์ส่งออกทุกรายการจาก ERP ไปยัง Workspace ต้องผ่านด่านตรวจ DLP ขาออกซึ่งทำงานแบบ fail-closed คือ หากด่านตรวจไม่สามารถประเมินข้อความได้ ระบบจะไม่ส่งข้อความนั้น ด่านตรวจจะบล็อกเนื้อหาที่ตรงกับกฎข้อใดข้อหนึ่งในตาราง ข้อความที่ถูกบล็อกจะบันทึกเป็นเหตุการณ์ด้านความมั่นคงปลอดภัยโดยไม่เก็บเนื้อหา (เก็บเฉพาะผู้ส่ง แม่แบบ กฎที่ตรวจพบ และเวลา) IT Security ทบทวนทุกรายการภายใน 2 วันทำการ (นโยบายโรงพยาบาล) จำแนกว่าเป็นการตรวจพบจริงหรือผลบวกลวง หากตรวจพบจริงให้เปิดเหตุการณ์ตามข้อ 5.8 ผู้ใช้ต้องไม่แก้ถ้อยคำเพื่อให้ข้อความผ่านด่านตรวจ กรณีผลบวกลวงให้ IT Security เป็นผู้ปรับกฎหรือแม่แบบ

### 5.6 Sign-in, access rights and offboarding / การเข้าสู่ระบบ สิทธิ์การเข้าถึง และการยกเลิกสิทธิ์เมื่อพ้นสภาพ

Users sign in to the ERP through Google Workspace single sign-on, using the Hospital's internal OAuth application (OIDC) restricted to the Hospital's hosted domain. The application requests the scopes openid, email and profile only; it cannot read mailboxes, Drive files or calendars. ERP access rights follow role and department and are approved by the department head.

- Offboarding: when HR ends employment the Workspace account is suspended, and the ERP automatically disables the matching account and revokes all sessions (ISO/IEC 27001:2022 A.5.18, access rights). Hospital policy target: within 15 minutes of suspension.
- Transfers: when a person changes role, the old ERP roles are removed and the new ones are approved again.
- Outbound mail goes through the Workspace SMTP relay with mandatory STARTTLS; a message that cannot be sent over TLS is not sent.
- Personal devices reach Workspace only under the context-aware access rules set by IT Security.

ผู้ใช้ลงชื่อเข้าใช้ ERP ผ่าน single sign-on ของ Google Workspace โดยใช้ OAuth application ภายในของโรงพยาบาล (OIDC) ซึ่งจำกัดเฉพาะโดเมนของโรงพยาบาล (hosted domain) แอปพลิเคชันขอสิทธิ์เพียง scope openid, email และ profile เท่านั้น จึงไม่สามารถอ่านกล่องจดหมาย ไฟล์ใน Drive หรือปฏิทินได้ สิทธิ์ใน ERP กำหนดตามบทบาทและหน่วยงาน และต้องได้รับอนุมัติจากหัวหน้าหน่วยงาน

- การพ้นสภาพ: เมื่อฝ่ายทรัพยากรบุคคลบันทึกการสิ้นสุดการจ้าง บัญชี Workspace จะถูกระงับ และ ERP จะปิดบัญชีที่ตรงกันพร้อมเพิกถอนทุก session โดยอัตโนมัติ (ISO/IEC 27001:2022 A.5.18 สิทธิ์การเข้าถึง) เป้าหมายตามนโยบายโรงพยาบาล: ภายใน 15 นาทีนับจากการระงับบัญชี
- การโยกย้าย: เมื่อบุคลากรเปลี่ยนบทบาท ให้ถอนสิทธิ์ ERP เดิมและขออนุมัติสิทธิ์ใหม่
- อีเมลขาออกส่งผ่าน SMTP relay ของ Workspace โดยบังคับใช้ STARTTLS ข้อความที่ส่งผ่าน TLS ไม่ได้จะไม่ถูกส่ง
- อุปกรณ์ส่วนตัวเข้าถึง Workspace ได้เฉพาะตามกฎ context-aware access ที่ IT Security กำหนด

### 5.7 AI services and external tools / บริการ AI และเครื่องมือภายนอก

Only the Hospital's on-premise local AI may process Hospital data. Public cloud AI services — chat assistants, translation, transcription or summarising tools, browser extensions — must not receive PHI or personal data, whether by copy-and-paste, file upload or screenshot. The ERP's back-office assistant answers from back-office documents such as this SOP pack and refuses clinical questions, referring the user to the clinical team and the HIS (BO-GOV-001).

- Do not auto-forward Hospital mail to a personal account, and do not connect third-party apps to Workspace without IT Security approval.
- Do not use personal messaging apps or personal cloud storage for the Hospital's personal data.
- A new tool that would process personal data needs a DPO review before use and, where a vendor processes data for the Hospital, a data processing agreement (6.2).

เฉพาะ AI ที่ติดตั้งภายในโรงพยาบาล (on-premise local AI) เท่านั้นที่ประมวลผลข้อมูลของโรงพยาบาลได้ ห้ามส่ง PHI หรือข้อมูลส่วนบุคคลให้บริการ AI บนคลาวด์สาธารณะ เช่น ผู้ช่วยสนทนา เครื่องมือแปลภาษา ถอดเสียง หรือสรุปความ และส่วนขยายของเบราว์เซอร์ ไม่ว่าด้วยการคัดลอกวาง อัปโหลดไฟล์ หรือภาพหน้าจอ ผู้ช่วย back-office ใน ERP ตอบจากเอกสารงานสนับสนุน เช่น ชุด SOP นี้ และปฏิเสธคำถามทางคลินิก โดยแนะนำให้ผู้ใช้ติดต่อทีมคลินิกและใช้ระบบ HIS (BO-GOV-001)

- ห้ามตั้งค่าส่งต่ออีเมลของโรงพยาบาลไปยังบัญชีส่วนตัวโดยอัตโนมัติ และห้ามเชื่อมต่อแอปของบุคคลที่สามกับ Workspace โดยไม่ได้รับอนุมัติจาก IT Security
- ห้ามใช้แอปส่งข้อความส่วนตัวหรือพื้นที่จัดเก็บบนคลาวด์ส่วนตัวกับข้อมูลส่วนบุคคลของโรงพยาบาล
- เครื่องมือใหม่ที่จะประมวลผลข้อมูลส่วนบุคคลต้องผ่านการทบทวนของ DPO ก่อนใช้งาน และหากผู้ขายเป็นผู้ประมวลผลข้อมูลแทนโรงพยาบาล ต้องมีข้อตกลงการประมวลผลข้อมูลส่วนบุคคล (ข้อ 6.2)

### 5.8 Incident response when PHI is found in Workspace / การตอบสนองเมื่อพบ PHI ใน Workspace

When PHI is found in Google Drive, Gmail, Chat, Calendar or any other Google Workspace service, the person who found it acts at once. Do not forward the item as evidence and do not delete it yourself. The incident ticket contains no PHI: it identifies the item by Workspace file or message ID, owner, time and sharing state.

1. Contain within 1 hour — remove external sharing, restrict the file or message, preserve evidence.
2. Report to the DPO immediately and no later than 24 hours (Hospital policy).
3. The DPO risk-assesses the case and decides on notification to the Office of the PDPC within the 72-hour legal window and on notification to data subjects (5.9).
4. Eradicate — delete from Drive, Gmail, Trash and Vault per retention, and move the record to the HIS.
5. Find the root cause and retrain the staff involved.
6. Record the case in the breach register.

เมื่อพบ PHI ใน Google Drive, Gmail, Chat, Calendar หรือบริการอื่นของ Google Workspace ผู้พบต้องดำเนินการทันที ห้ามส่งต่อรายการนั้นเพื่อเป็นหลักฐาน และห้ามลบเอง ใบแจ้งเหตุต้องไม่มี PHI ให้ระบุรายการด้วยรหัสไฟล์หรือรหัสข้อความของ Workspace เจ้าของ เวลา และสถานะการแชร์

1. จำกัดวงภายใน 1 ชั่วโมง — ยกเลิกการแชร์ภายนอก จำกัดสิทธิ์ไฟล์หรือข้อความ และเก็บรักษาหลักฐาน
2. รายงาน DPO ทันทีและไม่ช้ากว่า 24 ชั่วโมง (นโยบายโรงพยาบาล)
3. DPO ประเมินความเสี่ยงและตัดสินใจเรื่องการแจ้งสำนักงานคณะกรรมการคุ้มครองข้อมูลส่วนบุคคลภายในกรอบเวลา 72 ชั่วโมงตามกฎหมาย และการแจ้งเจ้าของข้อมูลส่วนบุคคล (ข้อ 5.9)
4. กำจัด — ลบออกจาก Drive, Gmail, Trash และ Vault ตามกำหนดการเก็บรักษา และย้ายข้อมูลไปไว้ในระบบ HIS
5. วิเคราะห์สาเหตุรากและอบรมซ้ำแก่บุคลากรที่เกี่ยวข้อง
6. บันทึกเหตุการณ์ลงในทะเบียนเหตุละเมิด

### 5.9 Breach notification and data-subject rights / การแจ้งเหตุละเมิดและสิทธิของเจ้าของข้อมูลส่วนบุคคล

Under PDPA Sec. 37 the controller must provide appropriate security measures and must notify a personal-data breach to the Office of the PDPC without delay and, where feasible, within 72 hours of becoming aware of it, unless the breach is unlikely to result in a risk to the rights and freedoms of persons. Where the risk is high, the controller must also notify the data subjects, with remedial measures, without delay. Only the DPO, with the Hospital Director's approval, communicates with the Office of the PDPC and data subjects about a breach (Hospital policy).

Data subjects may exercise the rights in Sec. 30–36: access, portability, objection, erasure, restriction and rectification. The DPO office logs each request and verifies the requester's identity; Hospital policy is to respond within 30 days. Requests about the medical record go to Medical Records in the HIS; the ERP answers for back-office data only. Sensitive-data violations carry administrative fines of up to THB 5,000,000.00, plus criminal and civil liability.

มาตรา 37 ของ PDPA กำหนดให้ผู้ควบคุมข้อมูลส่วนบุคคลต้องจัดให้มีมาตรการรักษาความมั่นคงปลอดภัยที่เหมาะสม และต้องแจ้งเหตุการละเมิดข้อมูลส่วนบุคคลแก่สำนักงานคณะกรรมการคุ้มครองข้อมูลส่วนบุคคล (สคส.) โดยไม่ชักช้า ภายใน 72 ชั่วโมงนับแต่ทราบเหตุเท่าที่จะสามารถกระทำได้ เว้นแต่การละเมิดนั้นไม่มีความเสี่ยงที่จะมีผลกระทบต่อสิทธิและเสรีภาพของบุคคล กรณีที่มีความเสี่ยงสูง ต้องแจ้งเจ้าของข้อมูลส่วนบุคคลพร้อมแนวทางการเยียวยาโดยไม่ชักช้าด้วย เฉพาะ DPO โดยความเห็นชอบของผู้อำนวยการโรงพยาบาลเท่านั้นที่สื่อสารกับ สคส. และเจ้าของข้อมูลส่วนบุคคลเรื่องเหตุละเมิด (นโยบายโรงพยาบาล)

เจ้าของข้อมูลส่วนบุคคลใช้สิทธิตามมาตรา 30–36 ได้ ได้แก่ สิทธิขอเข้าถึง ขอให้โอนข้อมูล คัดค้าน ขอให้ลบ ขอให้ระงับการใช้ และขอให้แก้ไขข้อมูลให้ถูกต้อง สำนักงาน DPO ลงทะเบียนคำขอและตรวจสอบตัวตนของผู้ยื่น นโยบายโรงพยาบาลคือตอบกลับภายใน 30 วัน คำขอเกี่ยวกับเวชระเบียนให้ส่งต่องานเวชระเบียนในระบบ HIS ส่วน ERP ตอบเฉพาะข้อมูลงาน back-office การฝ่าฝืนเกี่ยวกับข้อมูลอ่อนไหวมีโทษปรับทางปกครองสูงสุด 5,000,000.00 บาท และยังมีความรับผิดทางอาญาและทางแพ่ง

## 6. ERP Controls and Records / การควบคุมในระบบ ERP และบันทึก

### 6.1 Technical controls / การควบคุมทางเทคนิค

The controls below are built into the ERP and its Workspace integration. A change to a DLP rule, notification template, OAuth scope or export format requires a change record approved by IT Security and the DPO before release.

| Control / การควบคุม | How it works / วิธีทำงาน | Evidence / หลักฐาน |
| --- | --- | --- |
| Data model / โครงสร้างข้อมูล | No clinical fields; the only patient link is the opaque `encounter_ref` / ไม่มีฟิลด์ทางคลินิก เชื่อมโยงผู้ป่วยด้วย `encounter_ref` เท่านั้น | Schema review record / บันทึกการทบทวนโครงสร้างข้อมูล |
| DLP guard / ด่านตรวจ DLP | Fail-closed check on every outbound message and export / ตรวจข้อความและไฟล์ส่งออกทุกรายการแบบ fail-closed | Security event log without payload / log เหตุการณ์ที่ไม่เก็บเนื้อหา |
| Sign-in / การเข้าสู่ระบบ | OIDC SSO, hosted-domain restricted, scopes openid, email, profile / SSO แบบ OIDC จำกัดโดเมน | Sign-in log / log การเข้าใช้ |
| Offboarding / การพ้นสภาพ | Automatic account disable and session revocation after Workspace suspension / ปิดบัญชีและเพิกถอน session อัตโนมัติ | Suspension and revocation timestamps / เวลาระงับและเวลาเพิกถอน |
| Mail transport / การส่งอีเมล | Workspace SMTP relay, mandatory STARTTLS / SMTP relay บังคับ STARTTLS | Relay delivery log / log การส่ง |
| Audit trail / ร่องรอยการตรวจสอบ | Who exported or changed what and when, with before and after values / ใครส่งออกหรือแก้ไขอะไร เมื่อใด พร้อมค่าก่อนและหลัง | Audit log / log การตรวจสอบ |

มาตรการควบคุมตามตารางข้างต้นฝังอยู่ใน ERP และการเชื่อมต่อกับ Workspace การเปลี่ยนแปลงกฎ DLP แม่แบบการแจ้งเตือน OAuth scope หรือรูปแบบไฟล์ส่งออก ต้องมีบันทึกการเปลี่ยนแปลงที่ IT Security และ DPO อนุมัติก่อนเปิดใช้

### 6.2 ROPA and processor agreements / บันทึกรายการประมวลผลและข้อตกลงกับผู้ประมวลผลข้อมูล

The DPO maintains the records of processing activities (ROPA) under PDPA Sec. 39. Each ERP processing activity has an entry — purpose, data categories, legal basis, recipients, retention and security measures — reviewed at least once a year and whenever a module or integration changes (Hospital policy). For sensitive data, the owning department records the Sec. 26 basis and the DPO confirms it before processing starts. Vendors that process personal data for the Hospital are processors: they sign a data processing agreement reflecting the processor duties in Sec. 40 before any access is granted, and their access is removed when the contract ends.

DPO เป็นผู้ดูแลบันทึกรายการกิจกรรมการประมวลผล (ROPA) ตามมาตรา 39 ของ PDPA กิจกรรมการประมวลผลใน ERP แต่ละรายการต้องมีบันทึกที่ระบุวัตถุประสงค์ ประเภทข้อมูล ฐานทางกฎหมาย ผู้รับข้อมูล ระยะเวลาเก็บรักษา และมาตรการรักษาความมั่นคงปลอดภัย โดยทบทวนอย่างน้อยปีละครั้งและทุกครั้งที่โมดูลหรือการเชื่อมต่อเปลี่ยนแปลง (นโยบายโรงพยาบาล) สำหรับข้อมูลอ่อนไหว หน่วยงานเจ้าของงานต้องบันทึกฐานตามมาตรา 26 และให้ DPO ยืนยันก่อนเริ่มประมวลผล ผู้ขายที่ประมวลผลข้อมูลส่วนบุคคลแทนโรงพยาบาลเป็นผู้ประมวลผลข้อมูลส่วนบุคคล ต้องลงนามข้อตกลงการประมวลผลข้อมูลส่วนบุคคลที่สะท้อนหน้าที่ของผู้ประมวลผลตามมาตรา 40 ก่อนได้รับสิทธิ์เข้าถึง และต้องถูกถอนสิทธิ์เมื่อสัญญาสิ้นสุด

### 6.3 Cross-border transfers and international payers / การโอนข้อมูลไปต่างประเทศและผู้จ่ายเงินต่างประเทศ

Any transfer of personal data to a foreign country must satisfy PDPA Sec. 28–29: an adequate data-protection standard at the destination, or a listed exception or appropriate safeguards such as binding corporate rules or contractual safeguards under PDPC rules. The DPO records the basis in the ROPA before the transfer starts; a system or vendor that stores data outside Thailand is treated as a transfer (Hospital policy). For international payers, medical reports and GOP documents containing medical details are released from the HIS by Medical Records through the payer's secure portal, never by Gmail or Drive; the ERP stores only the document reference (BO-GHA-001).

การส่งหรือโอนข้อมูลส่วนบุคคลไปยังต่างประเทศต้องเป็นไปตามมาตรา 28–29 ของ PDPA คือ ประเทศปลายทางมีมาตรฐานการคุ้มครองข้อมูลส่วนบุคคลที่เพียงพอ หรือเข้าข้อยกเว้นที่กฎหมายระบุ หรือมีมาตรการคุ้มครองที่เหมาะสม เช่น นโยบายคุ้มครองข้อมูลส่วนบุคคลของเครือกิจการ (binding corporate rules) หรือข้อสัญญาคุ้มครองตามหลักเกณฑ์ของคณะกรรมการคุ้มครองข้อมูลส่วนบุคคล DPO ต้องบันทึกฐานที่ใช้ลงใน ROPA ก่อนเริ่มโอน ทั้งนี้ ระบบหรือผู้ขายที่จัดเก็บข้อมูลนอกประเทศไทยให้ถือเป็นการโอนข้อมูลด้วย (นโยบายโรงพยาบาล) สำหรับผู้จ่ายเงินต่างประเทศ รายงานทางการแพทย์และเอกสาร GOP ที่มีรายละเอียดทางการแพทย์ให้งานเวชระเบียนส่งจากระบบ HIS ผ่าน secure portal ของผู้จ่ายเงิน ห้ามส่งทาง Gmail หรือ Drive โดย ERP เก็บเฉพาะเลขอ้างอิงเอกสาร (BO-GHA-001)

### 6.4 Records and retention / บันทึกและระยะเวลาการเก็บรักษา

The records below are evidence of this policy. They contain no PHI: incidents and blocks are described by system identifiers, not by content. Accounting documents referred to by these records are kept for at least 5 years under the Accounting Act B.E. 2543; everything else follows the Hospital record-retention schedule, after which personal data is deleted or anonymised.

| Record / บันทึก | Owner / ผู้รับผิดชอบ | Retention / ระยะเวลาเก็บ |
| --- | --- | --- |
| Breach register / ทะเบียนเหตุละเมิด | DPO | Per the Hospital record-retention schedule / ตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล |
| ROPA entries / บันทึกรายการประมวลผล | DPO | Kept current; superseded versions per schedule / ปรับให้เป็นปัจจุบัน ฉบับเดิมเก็บตามตาราง |
| DLP security events and review log / เหตุการณ์ DLP และบันทึกการทบทวน | IT Security | Per schedule / ตามตาราง |
| Data-subject request log / ทะเบียนคำขอใช้สิทธิ | DPO | Per schedule / ตามตาราง |
| Data processing agreements / ข้อตกลงการประมวลผลข้อมูล | DPO | Per schedule / ตามตาราง |
| Training and confidentiality undertakings / การอบรมและหนังสือรักษาความลับ | HR / ฝ่ายทรัพยากรบุคคล | Per schedule / ตามตาราง |
| Offboarding and access-review log / บันทึกการยกเลิกสิทธิ์และการทบทวนสิทธิ์ | IT Security, HR | Per schedule / ตามตาราง |

บันทึกตามตารางข้างต้นเป็นหลักฐานการปฏิบัติตามนโยบายนี้ และต้องไม่มี PHI โดยให้อธิบายเหตุการณ์และรายการที่ถูกบล็อกด้วยรหัสอ้างอิงของระบบ ไม่ใช่ด้วยเนื้อหา เอกสารทางบัญชีที่บันทึกเหล่านี้อ้างถึงให้เก็บไว้ไม่น้อยกว่า 5 ปีตามพระราชบัญญัติการบัญชี พ.ศ. 2543 ส่วนรายการอื่นให้เป็นไปตามตารางกำหนดอายุการเก็บเอกสารของโรงพยาบาล เมื่อครบกำหนดให้ลบหรือทำให้ข้อมูลส่วนบุคคลไม่สามารถระบุตัวบุคคลได้

## 7. KPIs and Monitoring / ตัวชี้วัดและการติดตาม

### 7.1 Key performance indicators / ตัวชี้วัดหลัก

The targets below are Hospital policy targets, not legal thresholds. The DPO reports them to the Executive Committee every quarter together with a summary of the breach register; any month with a PHI-in-Workspace incident is reported at the next meeting with the root cause and corrective action.

| KPI / ตัวชี้วัด | Target / เป้าหมาย | Frequency / ความถี่ | Owner / ผู้รับผิดชอบ |
| --- | --- | --- | --- |
| PHI-in-Workspace incidents / จำนวนเหตุการณ์พบ PHI ใน Workspace | 0 | Monthly / รายเดือน | DPO |
| DLP blocks reviewed within 2 business days / รายการที่ DLP บล็อกได้รับการทบทวนภายใน 2 วันทำการ | 100% | Monthly / รายเดือน | IT Security |
| Offboarding revocation within 15 minutes / ยกเลิกสิทธิ์ภายใน 15 นาทีหลังพ้นสภาพ | ≥ 99% | Monthly / รายเดือน | IT Security, HR |
| PDPA training completion / บุคลากรผ่านการอบรม PDPA | ≥ 95% | Quarterly / รายไตรมาส | HR |
| Data-subject requests closed within 30 days / ปิดคำขอใช้สิทธิภายใน 30 วัน | 100% | Monthly / รายเดือน | DPO |

เป้าหมายตามตารางข้างต้นเป็นเป้าหมายตามนโยบายโรงพยาบาล ไม่ใช่เกณฑ์ตามกฎหมาย DPO รายงานผลต่อคณะกรรมการบริหารทุกไตรมาสพร้อมสรุปทะเบียนเหตุละเมิด เดือนใดมีเหตุการณ์พบ PHI ใน Workspace ให้รายงานในการประชุมครั้งถัดไปพร้อมสาเหตุรากและการแก้ไข

### 7.2 Monitoring, audit and training / การติดตาม การตรวจสอบ และการอบรม

- Quarterly Workspace DLP and sharing audit by IT Security: files shared externally or by public link, mail forwarding rules and third-party app grants; findings and fixes are reported to the DPO.
- Annual PDPA training for everyone with a Workspace or ERP account; new staff complete it during onboarding, together with a signed confidentiality undertaking.
- ERP roles are re-certified by department heads at least once a year (Hospital policy), and offboarding timestamps are sampled against HR termination records.
- This policy is reviewed every year and after any incident, change in law or change in the Workspace data-region offering.

- IT Security ตรวจสอบ DLP และการแชร์ใน Workspace ทุกไตรมาส ได้แก่ ไฟล์ที่แชร์ออกภายนอกหรือแชร์ด้วยลิงก์สาธารณะ กฎการส่งต่ออีเมล และสิทธิ์ที่ให้แอปของบุคคลที่สาม แล้วรายงานข้อค้นพบและการแก้ไขต่อ DPO
- อบรม PDPA ประจำปีสำหรับทุกคนที่มีบัญชี Workspace หรือ ERP บุคลากรใหม่ต้องอบรมในช่วงปฐมนิเทศพร้อมลงนามหนังสือรักษาความลับ
- หัวหน้าหน่วยงานทบทวนและรับรองสิทธิ์ ERP อย่างน้อยปีละครั้ง (นโยบายโรงพยาบาล) และสุ่มตรวจเวลาการยกเลิกสิทธิ์เทียบกับบันทึกการพ้นสภาพของฝ่ายทรัพยากรบุคคล
- ทบทวนนโยบายนี้ทุกปี และทุกครั้งหลังเกิดเหตุ เมื่อกฎหมายเปลี่ยนแปลง หรือเมื่อ Workspace เปลี่ยนแปลงภูมิภาคจัดเก็บข้อมูลที่ให้บริการ

## 8. References / เอกสารอ้างอิง

- Personal Data Protection Act B.E. 2562 (PDPA) — Sec. 26, 28–29, 30–36, 37, 39, 40 and 41–42.
- National Health Act B.E. 2550 — Sec. 7.
- ISO/IEC 27001:2022 — A.5.18 access rights.
- JCI 8th Ed. — information management, cited at chapter level only; the detailed crosswalk is maintained by the Quality Department.
- Sibling documents: BO-GOV-001 (scope, Non-SaMD, Zero-PAN, AI assistant use), BO-SQE-001 (license data of staff), BO-GHA-001 (international payers and GOP), BO-MMU-001 (lot trace by `encounter_ref`), BO-LSW-001 (longstay resident contacts), BO-TAX-002 (physician DF and withholding-tax data), BO-FMS-001 (data wipe at equipment disposal).

- พระราชบัญญัติคุ้มครองข้อมูลส่วนบุคคล พ.ศ. 2562 (PDPA) — มาตรา 26, 28–29, 30–36, 37, 39, 40 และ 41–42
- พระราชบัญญัติสุขภาพแห่งชาติ พ.ศ. 2550 — มาตรา 7
- ISO/IEC 27001:2022 — A.5.18 สิทธิ์การเข้าถึง
- JCI ฉบับที่ 8 — การจัดการสารสนเทศ อ้างอิงระดับบทเท่านั้น ตารางเทียบรายละเอียดดูแลโดยฝ่ายพัฒนาคุณภาพ
- เอกสารที่เกี่ยวข้อง: BO-GOV-001 (ขอบเขต Non-SaMD Zero-PAN และการใช้ผู้ช่วย AI), BO-SQE-001 (ข้อมูลใบอนุญาตของบุคลากร), BO-GHA-001 (ผู้จ่ายเงินต่างประเทศและ GOP), BO-MMU-001 (การติดตาม lot ด้วย `encounter_ref`), BO-LSW-001 (ผู้ติดต่อของผู้พักอาศัย longstay), BO-TAX-002 (ข้อมูลค่าแพทย์และภาษีหัก ณ ที่จ่ายของแพทย์), BO-FMS-001 (การล้างข้อมูลเมื่อจำหน่ายเครื่องมือ)

## 9. Revision History / ประวัติการแก้ไข

| Version / ฉบับที่ | Date / วันที่ | Description / รายละเอียด | Author / ผู้จัดทำ |
| --- | --- | --- | --- |
| 1.0 | 2026-12-02 | Initial draft template | Document Control |
