# ตรวจเอกสารบัญชีด้วย obserp

## อ่านและยืนยันเอกสาร

1. เปิด **ค่าใช้จ่าย** แล้วเปิดคำขอฉบับร่างของคุณ หรือเปิด **จัดซื้อ** แล้วเลือกใบสั่งซื้อที่มีรายการรับของจริง
2. เปิดส่วนอ่านใบเสร็จหรืออ่านบิล เลือก PDF, JPG, PNG หรือถ่ายภาพจากกล้อง ถ้าเป็นลายมือให้เลือก **ลายมือ**
3. ตรวจภาพต้นฉบับเทียบกับฟอร์มด้านข้าง แก้ชื่อผู้ขาย เลขภาษี สาขา เลขเอกสาร วันที่ ยอดก่อน VAT, VAT, WHT ยอดรวม และรายการสินค้าที่อ่านได้ ลบรายการสินค้าที่อ่านเกิน
4. ทำเครื่องหมายว่าตรวจทุกช่องและภาพ OCR ตรงกับต้นฉบับแล้ว กด **ยืนยันผลตรวจและเติมฟอร์ม** ระบบเก็บไฟล์ต้นฉบับ ภาพที่ใช้ OCR และค่าก่อนแก้เทียบกับค่าที่ยืนยัน
5. ตรวจฟอร์มเดิมแล้วกด **Add line** หรือ **Create bill** การอ่านและยืนยัน OCR ไม่สร้างรายการบัญชี ไม่อนุมัติ และไม่จ่ายเงิน

สมาชิกทั่วไปใช้ OCR กับคำขอค่าใช้จ่ายฉบับร่างของตนเองได้ บิลจัดซื้อและหน้าตรวจเทียบใช้สิทธิ์เจ้าขององค์กร ผู้ดูแล หรือนักบัญชี หน้า `/documents/ocr` เก็บคิวและฉบับร่างที่บันทึกข้ามการใช้งาน สมาชิกเห็นเอกสารของตน ผู้มีสิทธิ์บัญชีร่วมตรวจคิวในองค์กรได้ การตรวจคิวไม่สร้างรายการ ERP

คะแนนรายช่องใช้จัดลำดับการตรวจ ไม่ใช่ความน่าจะเป็นที่ผ่านการสอบเทียบ ขอบสีส้มหรือทองหมายถึงข้อมูลไม่ทราบหรือควรตรวจเพิ่ม เลขภาษีตรวจ checksum ไทย 13 หลัก วันที่รองรับปี พ.ศ. เลขไทย และชื่อเดือนหรืออักษรย่อไทย ยอดเงินเป็นสตางค์จำนวนเต็ม ตรวจยอดก่อน VAT บวก VAT กับยอดรวม และเทียบ VAT 7% ด้วยส่วนต่างไม่เกิน 2 สตางค์ เอกสารยกเว้นภาษีหรือมีอัตราอื่นต้องตรวจด้วยคน แต่ละหน้าของ PDF แยกผลตรวจ ระบบไม่รวมยอดหลายหน้าเอง

ยอดรวมหมายถึงยอดรวม VAT ก่อนหัก WHT ระบบไม่แปลงสกุลเงิน เอกสารสกุลอื่นต้องกรอกในกระบวนการที่รองรับเอง รายการสินค้า OCR เป็นหลักฐานช่วยตรวจ ไม่แทนจำนวนรับของจริงของใบสั่งซื้อ การแก้ฟอร์ม ERP ภายหลังไม่เปลี่ยนผลยืนยัน OCR ที่เก็บไว้ ถ้าต้องสร้างผลยืนยันชุดใหม่ให้สแกนใหม่

## ตรวจเทียบและปิดประเด็น

เปิด `/audit/crosscheck` จากหน้า Audit แล้วกด **ตรวจเทียบข้อมูลปัจจุบัน** เลือกตัวกรองสถานะ ความรุนแรง ประเภท และผู้รับผิดชอบ เปิดต้นฉบับหรือรายการเปรียบเทียบจากแต่ละผลตรวจ

ระบบเทียบค่าใช้จ่าย บิลผู้ขาย VAT ซื้อ WHT ซื้อ สมุดรายวัน และรายการธนาคารด้วยยอดเงิน วัน เลขภาษี ผู้ขาย เลขเอกสาร และความเชื่อมโยงกับรายการเดิม ใช้ส่วนต่าง 2 สตางค์กับช่วงเวลา 7 วัน การจับคู่เพียงยอดและวันที่หรือพบหลายรายการจะยังต้องให้คนตรวจ ไม่มีการผูกบัญชีหรือธนาคารอัตโนมัติ เอกสารจัดซื้อและค่าใช้จ่ายจับคู่ธนาคารขาออก ส่วนขาเข้าที่ไม่มีใบเสร็จรองรับจะขึ้นขาดหลักฐาน

ผลตรวจครอบคลุมยอดเงิน VAT และ WHT ไม่ตรง เอกสารซ้ำ ไฟล์ซ้ำ ขาดหลักฐานตั้งแต่ 1,000 บาท และเอกสารยังจับคู่ไม่ได้ ธนาคารขาออกเทียบยอดสุทธิหลังหัก WHT ที่ทราบ ส่วนค่าใช้จ่ายและสมุดรายวันเทียบยอดรวมก่อนหัก บิลที่แบ่งหลายหมวดค่าใช้จ่ายถูกรวมยอดตามบิลก่อนเปรียบเทียบ หลักฐานแนบเดิมนับเป็นเอกสารรองรับด้วย

เมื่อแก้ไขหรือละเว้นประเด็น ให้ระบุเหตุผลและผู้รับผิดชอบที่มีสิทธิ์บัญชี ผลที่หลักฐานเปลี่ยนจะเปิดใหม่ หน้าที่เปิดค้างต้องโหลดใหม่ก่อนยืนยัน ถ้าไม่พบผลเดิมในรอบล่าสุด ระบบเก็บเป็นผลจากรอบก่อนพร้อมสถานะและเหตุผลเดิม เปิดดูได้ด้วยตัวเลือก **รวมผลจากรอบก่อน**

## ข้อมูลในเครื่องและข้อจำกัด

ไฟล์เก็บในพื้นที่แนบไฟล์เดิมของเครื่องด้วยชื่อ UUID และสิทธิ์ส่วนตัว เมทาดาทาและผลตรวจมีขอบเขตองค์กร นักบัญชีเปิดเฉพาะต้นฉบับและภาพที่ผูกกับผล OCR ขององค์กรได้ การเข้าถึงผ่านเครือข่ายส่วนตัวส่งไฟล์ไปยังเครื่อง ERP ที่ใช้งานอยู่ เอกสารไม่ถูกส่งไปบริการโมเดลภายนอก ไม่มีการเปิด port หรือดาวน์โหลดโมเดลอัตโนมัติ

เก็บต้นฉบับได้ไม่เกิน 10 MiB และภาพ OCR ไม่เกิน 3 MiB ต่อหน้า PDF ไม่เกิน 12 หน้า ใช้ข้อจำกัดขนาดภาพเดิม 20 MP ก่อนย่อและ 4 MP หลังย่อ HEIC แปลงเป็น JPEG เฉพาะเบราว์เซอร์ที่อ่านได้และเก็บ JPEG ที่แปลงแล้ว ถ้าไม่รองรับให้แปลงเป็น JPG หรือ PNG ก่อน ผล OCR ที่ยังไม่ยืนยันอยู่ในหน่วยความจำไม่เกิน 30 นาทีและหายเมื่อเซิร์ฟเวอร์เริ่มใหม่

ระบบเลือก hybrid เมื่อมี Tesseract ไทยและอังกฤษร่วมกับโมเดลภาพใน Ollama บน `127.0.0.1` จากนั้นใช้ vision, Tesseract หรือกรอกเองตามเครื่องมือที่พร้อม งานลายมือใช้ vision หรือกรอกเอง ตั้ง `BBN_TESSDATA_DIR` เป็นโฟลเดอร์ข้อมูลภาษาไทยและอังกฤษได้ ค่าเริ่มต้นบน Mac ตรวจ `~/.cache/boombignose/tessdata` ก่อนข้อมูลภาษาที่ติดตั้งไว้ ผลประเมิน ตัวเลข และคำสั่งรันซ้ำอยู่ที่ [ผลประเมิน OCR](audit-ocr-evaluation.md) ชุดทดสอบยังไม่มีลายมือจริง

การแปลง PDF เป็นภาพเกิดในเบราว์เซอร์ การเชื่อมโยงต้นฉบับกับภาพเป็นการยืนยันโดยผู้ตรวจ ทั้งสองไฟล์ถูกเก็บแยกพร้อม hash เพื่อให้ตรวจย้อนกลับได้ ไม่ใช่การรับรองการแปลงโดยเซิร์ฟเวอร์ ไฟล์ที่ยืนยันแล้วใช้รูปแบบการเก็บหลักฐานเดิม ไม่มีการลบหรือเขียนทับอัตโนมัติ ผู้ดูแลต้องจัดการระยะเก็บ การสำรอง และการคุ้มครองข้อมูลส่วนบุคคลตามนโยบายองค์กร

## ก่อนเปิดใช้โดยผู้ดูแล

ให้ผู้ดูแลฐานข้อมูลตรวจและใช้ migration `20261111100000_audit_ocr_crosscheck.sql` แล้วรัน `db/tests/audit_ocr_crosscheck.sql` ด้วยสภาพแวดล้อมทดสอบขององค์กร งานนี้เตรียมไฟล์ SQL เท่านั้น ไม่เขียนฐานข้อมูลหรือใช้สิทธิ์ผู้ดูแลแทนคุณ

ตารางใหม่เปิดและบังคับ RLS คำสั่งยืนยันและแก้สถานะตรวจสมาชิกพร้อมบทบาทในฐานข้อมูล ผล OCR ที่ยืนยันแก้ไขไม่ได้ บทบาท `bbn_audit_reader` เป็นแม่แบบ NOLOGIN ที่อ่านตารางใหม่ได้อย่างเดียว ผู้ดูแลต้องสร้างตัวตนสำหรับ AI และ API แยกจาก session ของคน ตรวจสิทธิ์ที่สืบทอดและ PUBLIC EXECUTE ของฟังก์ชันเดิมทั้งหมด และทดสอบการอ่านที่อนุญาตกับคำสั่งเขียนที่ต้องถูกปฏิเสธด้วยตัวตนจริง ห้ามใช้สิทธิ์เจ้าของหรือข้าม RLS

ข้อมูลใช้ UUID, JSON, วันที่ ISO 8601 ค.ศ. เงินเป็นสตางค์และรหัสสกุลเงินสามตัว ผล OCR มีที่มารายช่องและ hash ของไฟล์ ขอบเขตสิทธิ์สำหรับการอ่านและคำสั่งของคนอยู่ใน migration เดียวกัน คำสั่งยืนยันใช้ review key เพื่อรองรับการลองซ้ำ การประเมินและ unit tests ไม่ยืนยันการติดตั้งจริงหรือการบังคับสิทธิ์ฐานข้อมูลจนกว่าผู้ดูแลจะตรวจครบ

## ผลตรวจซอร์สวันที่ 2026-11-11 หลัง rebase

- `pnpm install --frozen-lockfile` สำเร็จ และ build ตัวตรวจภาพ native แล้ว
- `pnpm lint` สำเร็จ มี warning เดิม 6 รายการ `pnpm typecheck` สำเร็จ
- `pnpm exec vitest run --maxWorkers=2` ผ่านทั้งหมด 2,120 tests ใน 257 ไฟล์ ไม่มีการข้าม test การแก้ migration prefix จาก main ทำให้ failure เดิมหมดไป
- `go test ./...` ผ่านทุก package โดยจำกัดทรัพยากร การถอด integration เดิมใน main ทำให้ registry test ผ่านแล้ว รวมถึง tests ของฟีเจอร์ OCR และการตรวจสิทธิ์ในชั้น store ด้วย driver จำลอง
- เพิ่ม E2E ของหน้า worklist และช่องสแกนแล้ว แต่การเรียกรายการทดสอบยังหยุดที่ไฟล์ `.local-stack/isolation.json` ที่ worktree นี้ไม่มี ไม่ได้เริ่ม stack หรือใช้ฐานข้อมูลจาก worktree อื่น
- SQL tests เตรียมเป็นไฟล์และตรวจ source โดยผู้ตรวจแยกแล้ว ยังไม่ได้ใช้ migration หรือรัน SQL ตามขอบเขตฐานข้อมูลอ่านอย่างเดียว ต้องให้ผู้ดูแลตรวจ RLS และตัวตนจริงก่อนเปิดใช้

การตรวจ Go source port เดิมถูกยุติแล้ว (#747) การทดสอบจำลองไม่ใช่การยืนยันการใช้งาน Go port แทนเซิร์ฟเวอร์ปัจจุบัน

## ตรวจ syntax ของ migration หลัง CI แจ้งข้อผิดพลาด

CI พบ `syntax error at end of input` ขณะสร้าง `private.valid_ocr_fields` สาเหตุคือ `CASE ... THEN` ที่ไม่ครอบวงเล็บภายในเงื่อนไข `IF` ทำให้ตัวอ่าน PL/pgSQL จบเงื่อนไขที่ `THEN` ของ CASE การแก้ครอบ CASE ด้วยวงเล็บไม่เปลี่ยนเกณฑ์ตรวจข้อมูล

ใช้ตัวตรวจ PostgreSQL 15 แบบไม่เชื่อมฐานข้อมูลได้จากรากโครงการ ข้อมูลแพ็กเกจอยู่ใน cache เครื่องมือภายนอกโครงการ ไม่เพิ่ม dependency ของแอป บน macOS SDK ใหม่ต้องกำหนด macro ตามคำสั่งนี้เพื่อ build parser รุ่นที่ตรงกับ CI

```sh
CFLAGS=-DHAVE_STRCHRNUL=1 uv run --no-project --python 3.12 --with pglast==5.10 python scripts/check-ocr-migration-syntax.py
```

ผลที่รันจริงวันที่ 2026-11-11 คือ SQL ชั้นนอกของ migrations 108 ไฟล์, SQL tests 77 ไฟล์, คำสั่ง SQL ใน `throws_ok` และ `lives_ok` 808 รายการ และ body ของฟังก์ชัน OCR ที่มีปัญหา parse ผ่านด้วย grammar PostgreSQL 15.1 ฟังก์ชันก่อนแก้ล้มเหลวด้วย error เดียวกับ CI ตัวตรวจขยาย `\ir` ภายในโครงการและละ `\connect` จึงไม่สร้างการเชื่อมต่อ ไม่ได้ apply migrations, ตรวจ catalog dependency, ตรวจ body ของฟังก์ชันอื่น หรือรัน pgTAP/RLS จริง ดู [API ของ parser](https://pglast.readthedocs.io/en/v5/api.html)

`pnpm build` ผ่านโดยใช้ endpoint จำลอง `127.0.0.1:1` ที่ไม่มีฐานข้อมูลและไม่มี credential จริง นี่เป็นผล build เท่านั้น ไม่ใช่ผลผ่าน core-flows ฐานข้อมูลและ E2E ยังไม่ได้รันเนื่องจากคำสั่ง developer กำหนดให้ AI อ่านฐานข้อมูลอย่างเดียวและให้ผู้ดูแลเป็นผู้ apply การเปลี่ยนแปลง

ให้ผู้ดูแลรันขั้นตอนนี้เฉพาะ stack ทิ้งชั่วคราว ใน worktree ที่ยังไม่มี `.local-stack` และ `.env.local` คำสั่งแรกปฏิเสธการใช้ข้อมูลเดิม ห้ามเปลี่ยนไปใช้ฐานข้อมูลจริงหรือ `127.0.0.1:54329`

```sh
test ! -e .local-stack && test ! -e .env.local || exit 1
node scripts/worktree-env.mjs 4
node --input-type=module -e 'import {readFileSync} from "node:fs"; const s=JSON.parse(readFileSync(".local-stack/isolation.json","utf8")); if(s.db!==55402 || s.api!==55401 || s.app!==3104) throw Error("Unexpected test ports")'
pnpm exec supabase start --workdir .local-stack --exclude studio,imgproxy,edge-runtime,logflare,vector,supavisor,realtime,storage-api
pnpm exec supabase db reset --local --no-seed --yes --workdir .local-stack
pnpm exec supabase test db --workdir .local-stack
pnpm exec supabase db reset --local --no-seed --yes --workdir .local-stack
pnpm build
pnpm exec playwright install --with-deps chromium
ERP_E2E_CORE=1 OLLAMA_HOST=127.0.0.1:1 pnpm exec playwright test e2e/core-flows.spec.ts
pnpm exec supabase stop --workdir .local-stack
```

`supabase test db` เพิ่มการรัน SQL tests ทุกไฟล์ รวม `audit_ocr_crosscheck.sql` ก่อน reset กลับเป็นฐานข้อมูลว่างสำหรับ core-flows ส่วน workflow ปัจจุบัน `.github/workflows/erp-e2e.yml` รัน start/reset, build และ Playwright แต่ยังไม่เรียก SQL tests เหล่านี้โดยตรง ต้องเก็บผล pgTAP และ E2E จริงก่อนอ้างว่าฐานข้อมูลผ่านการยืนยัน


## Persistent review queue and personal vendor templates

At `/documents/ocr`, each successfully read page is saved with its source and raster in the local pending-file namespace. Saved drafts and Reviewed status survive navigation and server restarts. Members can review their own scans. Owners, administrators and accountants share their workspace queue. Load older scans to browse beyond the first 50 pages. **Save draft** retains corrections without declaring review complete. **Reload queue** replaces unsaved local edits and obtains fresh review tokens. Conflicting edits are rejected until the reviewer reloads. Invalid saved data is quarantined and can be removed without rendering it as a trusted review.

The image and fields retain confidence highlighting. **Mark reviewed** requires explicit acknowledgment and valid reviewed values. A review does not create, approve or post an ERP record. Embedded expense, purchase and payment-slip forms keep their existing session queues and target-specific confirmation checks. Adding another standalone scan preserves unsaved edits in already-open reviews.

**Remove from queue** first marks the page discarded, then deletes only its isolated pending source and raster, and finally removes its metadata. Incomplete cleanup remains visible for retry. Confirmed accounting attachments use a separate immutable namespace and are never deleted by queue removal. Source files are limited to 10 MiB and rasters to 3 MiB per page. Multi-page scans retain a source copy per page. There is no automatic retention scheduler. Remove unused pages to release their pending files. Back up the pending directory with the database if pending scans must survive machine loss.

After comparing every field with the image, optionally select **Remember the corrected vendor name** and confirm review. The template persists for your user in the current workspace. The next scan with the same extracted name, after NFC, whitespace and lowercase normalization, suggests your corrected name. The original OCR name remains in the evidence. The suggestion is highlighted and requires review again. Another user or workspace cannot read or change your template.

Open **Manage personal vendor templates** to edit a corrected vendor name, configure field labels or delete a template. Each literal label must start a line and appear exactly once. Choose values on the same line after the label or on the following line. Supported fields are date, document number, tax ID, branch, subtotal, VAT, total and WHT. The rule extracts the next document's text. It never copies an earlier date, reference, amount or line item. Missing, duplicate, ambiguous or invalid values stay unknown. Non-THB structured currency suppresses monetary suggestions. All suggestions remain highlighted for human review. This is text-layout extraction, not visual coordinate learning or calibrated handwriting recognition.

Name matching does not establish legal vendor identity. Template lookup failure leaves OCR usable with a warning. A missing original vendor cannot produce a template. Embedded-form review tokens expire after 30 minutes. Durable reviews use their saved queue evidence when saving a personal vendor template. Failed scans and uploads stay in browser memory until successfully saved. Retry saving before navigating away. A transport failure can leave unconfirmed pending objects; retrying the same review reuses stable object names rather than duplicating files.

Apply `20261112103037_ocr_vendor_templates.sql`, `20261113030537_ocr_review_queue.sql` and `20261119111037_ocr_queue_guardrails.sql` through the normal migration process. The trusted server inserts only vault-verified, hash-checked evidence. Authenticated database clients cannot insert raw queue evidence or alter file references. Reads and draft edits use ordinary user-scoped RLS. `db/tests/ocr_review_queue.sql` and `ocr_vendor_templates.sql` cover permissions with synthetic identities. `lib/ocr` tests cover next-scan extraction, conflicts, validation and file lifecycle. `pnpm exec playwright test --config playwright.ocr.config.ts` exercises durable drafts, images, review status, template management and cleanup in Thai and English with synthetic handwriting evidence. No OCR model runs in these tests.
