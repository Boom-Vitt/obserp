# ป้ายกำกับและการคัดแยก issue / Labels and triage

ใช้ป้ายที่มีอยู่ใน repository เพื่อบอกประเภท ระบบที่พบปัญหา ส่วนงาน ความเร่งด่วน และสถานะ
ห้ามใส่ข้อมูลบริษัทจริงหรือรายละเอียดช่องโหว่ใน issue สาธารณะ
แจ้งช่องโหว่ผ่าน [รายงานส่วนตัว](https://github.com/Boom-Vitt/obserp/security/advisories/new)
ตาม [นโยบายความปลอดภัย](../../.github/SECURITY.md)

Use the existing labels below. Report vulnerabilities privately, with synthetic reproduction data.

## ประเภท / Type

เลือกประเภทหลักหนึ่งป้าย / Choose one primary type.

| Label | ใช้เมื่อ / Meaning |
| --- | --- |
| `bug` | พฤติกรรมผิดจากที่ควรเป็น / Incorrect behavior |
| `feature` | ความสามารถใหม่หรือการปรับวิธีทำงาน / New or changed capability |
| `documentation` | เอกสารหรือตัวอย่างต้องแก้ / Documentation change |
| `chore` | งานดูแลเครื่องมือหรือ repository / Repository maintenance |
| `security` | งานด้านความปลอดภัยที่เปิดเผยได้แล้ว / Public-safe security follow-up |

`security` ไม่ใช่ช่องรับรายงานลับ ส่งรายละเอียดช่องโหว่ทาง private advisory ก่อนเสมอ
ป้ายเดิม `enhancement` อาจยังมาจากฟอร์มเก่า ผู้คัดแยกเปลี่ยนเป็น `feature` เมื่อทบทวน
/ A `security` label does not make an issue private. During triage, replace legacy `enhancement` with `feature`.

## ระบบปฏิบัติการ / OS

| Label | ระบบ / Platform |
| --- | --- |
| `os:windows` | Windows |
| `os:macos` | macOS |
| `os:linux` | Linux |
| `os:ios` | iOS หรือ iPadOS |

Workflow `issue-os-labeler.yml` อ่านคำตอบใต้หัวข้อ OS, Operating system หรือ ระบบปฏิบัติการ
เมื่อเปิด แก้ไข หรือเปิด issue อีกครั้ง คำตอบที่รู้จักจะแทนป้าย `os:*` เดิมด้วยป้ายเดียว
ให้เลือกระบบที่ใช้ทำซ้ำปัญหา และเขียนระบบอื่นที่ได้รับผลกระทบในเนื้อหา

The labeler reads Markdown form headings in either language. A recognized answer selects one OS label.
Missing or unknown answers preserve existing labels for manual triage.

## ส่วนงาน / Area

| Label | ขอบเขต / Scope |
| --- | --- |
| `area:frontend` | หน้าจอเว็บและการโต้ตอบ / Web UI |
| `area:backend` | API และตรรกะฝั่ง server / Server behavior |
| `area:database` | Schema, migrations และ RLS / Database changes |
| `area:desktop` | Go/Wails, installer และตัวอัปเดต / Desktop app |
| `area:mobile` | Flutter, WebView และการเชื่อมต่อ / Mobile app |
| `area:accounting` | VAT, WHT, ใบแจ้งหนี้ และการรับจ่าย / Accounting |
| `area:crm` | ลูกค้า งานขาย และ telesale / CRM and calls |
| `area:ai-ocr` | ข้อมูลเข้าออก AI และการอ่านเอกสาร / AI and OCR |
| `area:i18n-thai` | ภาษาไทย การตัดคำ และข้อความล้น / Thai text and layout |
| `area:ci` | GitHub Actions และขั้นตอนตรวจงาน / CI |

เมื่อฟอร์มมีหัวข้อ Area หรือ ส่วนที่เกี่ยวข้อง workflow จะจับคู่ค่ากับป้ายที่ระบุไว้เท่านั้น
ใช้ชื่อภาษาอังกฤษตามตารางเป็นต้นคำตอบ เช่น `Desktop (Go/Wails)` หรือ `area:desktop`
คำตอบที่รู้จักจะแทนป้าย `area:*` เดิม ส่วนคำตอบว่างหรือไม่รู้จักจะคงป้ายเดิม
ผู้คัดแยกเพิ่มส่วนงานที่เกี่ยวข้องเพิ่มเติมได้ แต่การแก้คำตอบในฟอร์มจะเลือกส่วนงานหลักใหม่

An area dropdown is optional. Recognized values replace area labels. Unknown values never create labels.

## ความเร่งด่วน / Priority

| Label | เกณฑ์ / Criteria |
| --- | --- |
| `priority:p0` | ระบบหยุดวงกว้าง ข้อมูลสูญหาย หรือเข้าถึงข้อมูลข้ามองค์กร ต้องประเมินทันที / Widespread outage, data loss, or tenant breach |
| `priority:p1` | งานสำคัญทำต่อไม่ได้และไม่มีทางเลี่ยงที่ปลอดภัย / Critical work blocked without a safe workaround |
| `priority:p2` | มีผลต่อผู้ใช้ แต่ยังทำงานต่อด้วยทางเลี่ยงได้ / Impact with a workable alternative |
| `priority:p3` | ข้อบกพร่องเล็กน้อยหรือการปรับปรุงที่รอได้ / Minor defect or improvement |

ผู้ดูแลกำหนด priority ตามผลกระทบและเลือกหนึ่งป้าย รายงานที่อาจเป็นช่องโหว่ให้ย้ายการสืบค้นไปช่องทางส่วนตัว
/ Maintainers choose one priority based on impact. Keep security investigation private.

## สถานะ / Status

| Label | ขั้นตอน / Meaning |
| --- | --- |
| `status:triage` | รอทบทวนข้อมูลและขอบเขต / Awaiting triage |
| `status:ready-to-fix` | ทำซ้ำได้ มีขอบเขตและเกณฑ์รับงาน / Ready for implementation |
| `status:in-progress` | มีผู้รับผิดชอบกำลังแก้ / Work assigned and started |
| `status:blocked` | ติดเงื่อนไขหรือ dependency ที่ระบุแล้ว / Blocked with a recorded reason |
| `status:waiting-reporter` | รอข้อมูลที่ผู้รายงานต้องเพิ่ม / Awaiting reporter details |
| `status:needs-owner` | Requires a recorded owner-only action, such as a physical-device or account check |

คงสถานะปัจจุบันหนึ่งป้าย ลบสถานะก่อนหน้าเมื่อเปลี่ยนขั้นตอน
Workflow เติม `status:triage` เฉพาะ issue เปิดใหม่ที่ยังไม่มีสถานะ การแก้ไขและเปิดใหม่ไม่รีเซ็ตสถานะ
/ Keep one current status. Edits and reopen events preserve the triage decision.

The automated reporter also supplies `status:triage` at creation. The scheduled
[operations monitor](./OPERATIONS.md) repairs missing or conflicting statuses
on all open issues, excluding PRs. A reproduced release regression deliberately
returns the reopened issue to triage. Reserve in-progress through the shared
admission workflow before launching a fixer.

## ป้ายเสริม / Additional labels

| Label | ใช้เมื่อ / Meaning |
| --- | --- |
| `needs-repro` | ยังขาดขั้นตอนหรือหลักฐานทำซ้ำ / Reproduction missing |
| `qa-auto` | รายงานจากระบบ QA อัตโนมัติ ให้ผู้ดูแลตรวจความถูกต้องและคัดแยก / Automated QA report requiring review |
| `release-feedback` | พบจากการทดลองรุ่นที่ระบุ / Feedback tied to a release |
| `good first issue` | ขอบเขตเล็ก มีขั้นตอนและผู้ช่วยทบทวน / Bounded task with guidance |
| `help wanted` | เปิดรับผู้ร่วมแก้ / Contributions welcome |

## คัดแยกจนปิดงาน / Triage flow

1. ตรวจว่ารายงานเหมาะกับพื้นที่สาธารณะ ถ้าสงสัยช่องโหว่ให้หยุดลงรายละเอียดและส่ง private advisory
2. อ่านรุ่น OS ขั้นตอนทำซ้ำ และหลักฐานจากข้อมูลสมมติ เลือก type, area, OS และ priority ตามข้อมูลจริง
3. ถ้าข้อมูลไม่พอ เพิ่ม `needs-repro` และเปลี่ยนสถานะเป็น `status:waiting-reporter` พร้อมคำถามเฉพาะจุด
4. เมื่อทำซ้ำได้ ลบ `needs-repro` ระบุเกณฑ์รับงาน แล้วใช้ `status:ready-to-fix` เมื่อเริ่มแก้ให้ใช้ `status:in-progress`
5. ถ้าติดเงื่อนไข ให้ใช้ `status:blocked` และระบุสิ่งที่ต้องปลด เมื่อปลดแล้วกลับสู่สถานะที่ตรงกับงาน
6. เชื่อม PR ด้วย `Fixes #` ตรวจคำสั่งทดสอบและ OS ที่ทดสอบจริง ก่อนปิด issue พร้อมผลตรวจและรุ่นที่มีวิธีแก้

Review public safety first, confirm reproduction, assign scope and priority, then track one status until the fix is verified.
For `qa-auto`, validate the report before advancing it from triage to ready-to-fix.
