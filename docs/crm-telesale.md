# โทรขายผ่านโทรศัพท์ตั้งโต๊ะใน obserp

เปิด **ลูกค้าสัมพันธ์ → โทรขาย** หรือ `/telesale` ในแถบเมนูและเขต CRM ของโลกบริษัท ใช้ลูกค้าและผู้ติดต่อเดิม รวมดีลและกิจกรรมติดตามผล ไม่ต้องย้ายสมุดรายชื่อ

## เปิดใช้งานโดยผู้ดูแล

1. สำรองข้อมูล แล้วให้ผู้ดูแลฐานข้อมูลตรวจและใช้ `db/migrations/20261111100200_crm_telesale.sql` ห้ามให้ AI หรือบัญชีรับไฟล์ใช้บัญชีผู้ดูแลฐานข้อมูล
2. ให้ผู้ดูแลทดสอบ `db/tests/crm_telesale.sql` ในฐานข้อมูลทดสอบด้วยบทบาทจริง ตรวจสิทธิ์อ่านและปฏิเสธการเขียนของบัญชีรับไฟล์ รวมสิทธิ์ฟังก์ชันเก่าที่อาจสืบทอดจาก PUBLIC
3. ตั้ง `OBSERP_TELESALE_ROOT` เป็นพาธสัมบูรณ์ของโฟลเดอร์ส่วนตัวนอก `public/` และโฟลเดอร์เว็บ เจ้าของโฟลเดอร์ต้องเป็นผู้รัน ERP สิทธิ์ `0700` ทุกโฟลเดอร์แม่ต้องมีอยู่จริง ไม่มี symbolic link
4. ติดตั้ง `ffmpeg` และ `ffprobe` บนเครื่องเซิร์ฟเวอร์ macOS ใช้ `/opt/homebrew/bin/ffprobe` โดยปริยาย หรือกำหนด `OBSERP_FFPROBE` เป็นพาธ executable ที่ผู้ดูแลเชื่อถือ
5. ตั้ง origin ที่เชื่อถือได้ตามการตั้งค่า ERP เดิม เช่น `OBSERP_LOCAL_ORIGIN=http://127.0.0.1:3100` คำขอจากเว็บใช้ session และการตรวจยืนยันตัวตนเดิม
6. สำหรับ bridge ให้ผู้ดูแลออก JWT ที่ลงลายมือชื่อด้วยระบบ auth เดิม มี `role=telesale_ingest_reader`, `sub=<assigned user UUID>`, `org_id=<workspace UUID>`, `exp=<expiry epoch seconds>` บทบาทนี้ไม่มี LOGIN, INHERIT หรือ BYPASSRLS และอ่านได้เฉพาะข้อมูลอุปกรณ์และฟิลด์ยินยอมของสายที่มอบหมาย ไม่มีสิทธิ์เขียนตารางหรือเรียกฟังก์ชันเปลี่ยนข้อมูล
   JWT อ่านอย่างเดียวต้องมี `aal` จากการยืนยันตัวตนที่ตรวจสอบแล้วด้วย นโยบาย MFA ใหม่ปฏิเสธ token ที่ไม่มีหรือไม่รู้จัก assurance claim ใช้ `aal1` ได้เฉพาะผู้ใช้ที่ยังไม่ได้ยืนยันปัจจัย MFA หากเปิด MFA แล้วต้องมีการยืนยันแบบ `aal2` ผ่านระบบออก credential ที่องค์กรอนุมัติ ห้ามเติม `aal2` เองเพื่อข้ามการตรวจ ผู้ดูแลต้องทดสอบด้วย identity จริงก่อนเปิด bridge และปิดไว้หากยังไม่มีวิธีออก credential ที่ยืนยัน assurance ได้
7. ตั้ง `OBSERP_TELESALE_READ_URL` เป็นฐาน REST ภายในเครื่อง เช่น `http://127.0.0.1:3001/rest/v1` โดยใช้พอร์ตของระบบที่มีอยู่จริง ตรวจพาธกับการติดตั้งก่อนใช้ ไม่เปิดบริการเพิ่ม ตั้ง `OBSERP_TELESALE_READ_KEYS` เป็น JSON mapping จาก device UUID ไปยัง JWT อ่านอย่างเดียวของพนักงานนั้น หรือใช้ `OBSERP_TELESALE_READ_KEY` สำหรับการติดตั้งพนักงานคนเดียว เก็บค่าใน environment ส่วนตัว ไม่ใส่ในซอร์สหรือหน้าจอ
8. ผู้ดูแลองค์กรสร้างสคริปต์ไทยและอังกฤษ แคมเปญ และคิว กำหนดพนักงาน ลำดับความสำคัญ และเวลาโทรครั้งถัดไป สร้าง token เครื่องบันทึกให้พนักงานโดยระบุวันหมดอายุ รหัสลับแสดงครั้งเดียว ยกเลิกได้ในหน้าเดิม

ข้อมูลคำขอ API ใช้ฐานข้อมูลอ่านอย่างเดียว การรับไฟล์เขียนเฉพาะพื้นที่ staging ส่วนตัวในดิสก์ เมื่อพนักงานเปิดโต๊ะโทรขาย session ของพนักงานจะรับเหตุการณ์ จับคู่ผู้ติดต่อ และบันทึกหรือเชื่อมประวัติสายด้วยสิทธิ์ปกติของผู้ใช้ การปิดโต๊ะจะหยุดการเชื่อมข้อมูลอัตโนมัติ แต่ไฟล์ที่รับแล้วอยู่ใน staging รอผู้ใช้ ไม่มีงานเบื้องหลังที่แอบใช้บัญชีฐานข้อมูลสิทธิ์สูง

## ต่อกล่องบันทึกสาย USB

ใช้ **USB telephone line recorder / phone-line audio interface** ที่ออกแบบสำหรับสายโทรศัพท์ analog โดยเฉพาะ เลือกรุ่นที่มีสัญญาณ off-hook, on-hook และ caller-ID หากต้องการควบคุมอัตโนมัติ อินพุต USB audio ธรรมดาไม่รับประกันสัญญาณดังกล่าว

```text
ช่องสายโทรศัพท์บนผนัง
          |
     LINE ของกล่องบันทึกสาย
          |
     PHONE ของกล่องบันทึกสาย
          |
     โทรศัพท์ตั้งโต๊ะ analog

กล่องบันทึกสาย -- USB --> Mac -- ส่งคำขอ --> ERP เดิม
```

อย่าต่อสายโทรศัพท์ที่มีแรงดันเข้าช่องไมโครโฟนโดยตรง ใช้กล่องแยกวงจรที่เหมาะกับระบบสายของสถานที่ และคู่มือการต่อสายของอุปกรณ์

1. ใน macOS เลือกอินพุต USB จาก **System Settings → Sound → Input** ตรวจระดับเสียงทั้งสองฝั่งของสาย
2. อนุญาต microphone ให้โปรแกรม terminal ที่เรียก bridge ใน **Privacy & Security → Microphone** ต้องตรวจสิทธิ์และคุณภาพเสียงบนเครื่องจริง
3. แสดงรายการอินพุตด้วย `python3 scripts/telesale/bridge.py --list-inputs` ตัวเลขอินพุตอาจเปลี่ยนเมื่อเสียบอุปกรณ์ใหม่
4. สร้างไฟล์ตั้งค่าภายในโฟลเดอร์ส่วนตัว เช่น `device.json` กำหนดสิทธิ์ `0600` และใส่ `url`, `device_id`, `secret`, `input` ตัวอย่างโครงสร้างต่อไปนี้ใช้ placeholder เท่านั้น

```json
{"url":"http://127.0.0.1:3100","device_id":"<device UUID>","secret":"<secret shown once>","input":"<audio input index>"}
```

5. รัน `python3 scripts/telesale/bridge.py --config /absolute/private/device.json` และเปิดโต๊ะโทรขายของพนักงานที่มอบหมาย Bridge ส่งคำขอออกเท่านั้น ไม่มี listening socket และไม่เปิดพอร์ต
6. โทรออกจากโทรศัพท์จริง ใช้ลิงก์ `tel:` เมื่อระบบปฏิบัติการมี dial handler ที่กำหนดไว้ ลิงก์นี้ไม่รับประกันว่าโทรศัพท์ analog จะกดหมายเลขเอง
7. อ่านข้อความแจ้งบันทึกเสียง แล้วระบุความยินยอมของสาย กด **บันทึกเสียง** และ **หยุด** หากไม่มีสัญญาณ hook จากฮาร์ดแวร์ เมื่อมีหลายอุปกรณ์ ให้เลือกอุปกรณ์ที่รับเสียงของพนักงานก่อน

### รับ off-hook และ caller-ID

`SignalDriver` ใน `bridge.py` เป็น interface ส่วน `ManualDriver` อ่าน JSON ทีละบรรทัดจาก stdin หรือ `--signals /absolute/path` และ `MockDriver` ใช้ทดสอบ ตั้ง `hook_signals=true` ในไฟล์ตั้งค่าเมื่ออุปกรณ์มีสัญญาณ hook โดยเฉพาะเมื่ออ่านจาก stdin ไม่เดารหัส HID หรือ serial ที่แต่ละอุปกรณ์ใช้ อะแดปเตอร์ของอุปกรณ์ต้องแปลงสัญญาณ hook และหมายเลข FSK หรือ DTMF ที่ถอดรหัสแล้วเป็นรูปแบบนี้

```json
{"kind":"ringing","number":"021234567","direction":"incoming"}
{"kind":"off_hook","number":"021234567","direction":"incoming"}
{"kind":"on_hook","number":"021234567","direction":"incoming"}
```

Bridge สร้าง call UUID ที่คงเดิมตลอดสายนั้น ส่ง caller-ID ให้โต๊ะ และหยุดเมื่อวางสาย สัญญาณ off-hook เริ่มบันทึกอัตโนมัติเฉพาะเมื่อสายนั้นได้รับความยินยอมแล้ว มิฉะนั้นพนักงานต้องยืนยันที่โต๊ะก่อน กล่องที่แสดงเฉพาะ USB audio ใช้ Record/Stop แบบ manual ได้ อะแดปเตอร์ HID หรือ serial ของรุ่นจริงยังต้องพัฒนาและทดสอบตาม protocol ของอุปกรณ์

เสียงเป็น WAV PCM mono 16 kHz หยุดเมื่อถึงขนาด 128 MiB หรือเวลา 4 ชั่วโมงอย่างใดอย่างหนึ่งก่อน PCM อาจถึงขนาดก่อนเวลาสูงสุด หากส่งไม่ได้ bridge เก็บเสียงและ metadata ส่วนตัวไว้ใน `telesale-audio/` ข้างไฟล์ตั้งค่า ใช้ `--spool /private/directory` เพื่อเปลี่ยนที่เก็บ และ `--retry /private/directory/<id>.wav` เพื่อส่งใหม่หลังตรวจความยินยอม เมื่อ ERP ยืนยันการรับ ไฟล์สำเนาใน bridge จะถูกลบ ต้องทบทวนและลบไฟล์ค้างในเครื่องบันทึกตามนโยบายองค์กรด้วย

## ใช้ ATA และ PBX ภายในองค์กร

```text
โทรศัพท์ analog -- ช่อง FXS ของ ATA -- LAN -- SIP PBX ในองค์กร
                                             |
                                  recording file + CDR JSON
                                             |
                                     ERP ingest เดิม
```

ลงทะเบียน ATA กับ SIP PBX ภายใน LAN หรือเครื่องที่องค์กรดูแล เปิดการบันทึกเฉพาะหลังได้รับความยินยอม ให้ PBX ส่งออกไฟล์เสียงและ CDR เป็นไฟล์ในเครื่อง โดยไม่เปิด PBX บนอินเทอร์เน็ต บันทึก call ID ของสายที่ได้รับความยินยอมใน ERP ไว้ใน CDR เพื่อจับคู่ได้แน่นอน

```json
{"call_id":"<ERP call UUID>","number":"+6621234567","direction":"incoming","started_at":"2026-11-11T03:00:00Z","ended_at":"2026-11-11T03:01:00Z","consent":"given"}
```

ส่งด้วย `python3 scripts/telesale/push-pbx.py --config /private/device.json --cdr /private/call.json --audio /private/call.wav` สคริปต์ไม่ลบไฟล์ต้นทางของ PBX ต้องจัด retention ของ PBX แยกต่างหาก ตัวอย่างนี้รับ CDR JSON ตามรูปแบบที่ระบุ ผู้ดูแลต้องแปลงฟิลด์และเขตเวลาจาก PBX ของตน ไม่ใช้ cloud PBX

## อัปโหลดเองและใช้งานโต๊ะ

เลือกผู้ติดต่อจากคิวหรือสมุดรายชื่อ เริ่มสาย ระบุยินยอมหรือปฏิเสธ แล้วใช้อัปโหลดไฟล์ในแผงบันทึกเสียง รับ WAV, MP3, M4A, OGG, AAC และ FLAC เซิร์ฟเวอร์ตรวจ magic bytes, audio streams และระยะเวลาจริง ไม่เชื่อ extension หรือ MIME จากผู้ส่ง

Caller-ID รูปแบบ `0x`, `+66` และ `0066` ถูกแปลงเป็นหมายเลขเดียวกัน จับคู่กับ `contacts.phone` ขององค์กร ลูกค้าเชื่อมผ่านผู้ติดต่อ เนื่องจากตาราง clients ไม่มีฟิลด์โทรศัพท์ หากตรงหลายผู้ติดต่อ ระบบไม่เดาว่าเป็นใคร หมายเลขที่ไม่พบมีปุ่มสร้างลีดใน CRM เดิม ต้องสร้างหรือเชื่อมผู้ติดต่อก่อนใช้ disposition ห้ามโทร

บันทึกผลสายและโน้ต ปุ่มโทรกลับสร้างหรือปรับกิจกรรม follow-up เดิมอย่างเป็นชุดเดียวกัน ใช้วันตาม `Asia/Bangkok` คิวห้ามโทรไม่ถูกกดโทรออก สถิติต่อวัน สัปดาห์ที่เริ่มวันจันทร์ และเดือน ใช้เวลาไทย ฟังก์ชัน typed `getAgentTelesaleStats` อยู่ที่ `lib/telesale/queries.ts` สำหรับการนำจำนวนสายไปใช้ภายหลัง ค่า `talkSeconds` วัดเวลาจากเริ่มถึงจบสายที่มี disposition ว่าติดต่อได้ จึงรวมช่วงรอและเตรียมสาย เป็นค่าประมาณเวลาสาย ไม่ได้ตรวจจับช่วงที่พูดจริง ยังไม่พบ metric registry ของคะแนนพนักงานในฐานซอร์สนี้

## รูปแบบ API

ใช้ route ของแอปเดิม ไม่มี server หรือ port ใหม่

| วิธีและพาธ | ตัวตน | ผล |
| --- | --- | --- |
| `GET /api/telesale/ingest` | session พนักงาน | เหตุการณ์ staging ของตนเอง |
| `POST /api/telesale/ingest` | session หรือ device token | รับ signal หรือ multipart audio |
| `POST /api/telesale/ingest` | session | ส่งคำสั่ง Record/Stop ให้เครื่องที่มอบหมาย |
| `POST /api/telesale/ingest` ด้วย `{"kind":"poll"}` | device token | อ่านคำสั่งที่ยังไม่หมดอายุ |
| `GET /api/telesale/recordings/<id>` | session + RLS | เล่นเสียง รองรับ byte range |
| พาธเล่นเสียงพร้อม `?download=1` | owner หรือ admin | ดาวน์โหลดและลง access journal |

Multipart มีฟิลด์ `metadata` JSON และ `file` เพียงอย่างละหนึ่ง `metadata` มี `kind=recording`, `number`, `direction=incoming|outgoing`, `started_at`, `ended_at`, `source=usb|pbx|manual`, `consent=given` และ `call_id` ที่มีอยู่จริง แนะนำให้ระบุ ID เสมอ หากไม่ระบุ ต้องตรงกับสายเดียวของพนักงาน หมายเลข ทิศทาง และเวลาเริ่มภายใน 5 นาที สายต้องมีความยินยอม given ในฐานข้อมูลก่อนรับไฟล์ ส่วน signals ใช้ kind `ringing|off_hook|on_hook` และ consent `pending` ได้

อุปกรณ์ใช้ `Authorization: Bearer <device UUID>.<secret>` และ headers ต่อไปนี้

```text
X-Telesale-Timestamp: <Unix seconds>
X-Telesale-Nonce: <new UUID for each request>
X-Telesale-Signature: <lowercase hex HMAC-SHA256>

key = SHA256(UTF8(secret)) as raw bytes
message = UTF8(timestamp + "\n" + nonce + "\n") + exact HTTP body bytes
```

ขอบเขตเวลา ±300 วินาที Nonce ถูกจองแบบ exclusive บนดิสก์และคงอยู่ข้ามการเริ่ม process ใหม่ ฐานข้อมูลเก็บ SHA256 ของ secret เท่านั้น ตรวจวันหมดอายุ การยกเลิก และสมาชิกปัจจุบันทุกคำขอ Session POST ต้องผ่าน trusted origin และ MFA ตามระบบเดิม ไม่ใส่ token ใน URL หรือ log รหัสตอบกลับหลักคือ 400 ข้อมูลผิด, 401 token/signature ไม่ผ่าน, 403 สิทธิ์หรือยินยอมไม่ผ่าน, 409 replay/จับคู่กำกวม, 413 เกินขนาด, 415 เสียงไม่ผ่าน และ 503 การตั้งค่าหรือบริการภายในไม่พร้อม

API อ่านฐานข้อมูลอย่างเดียว และเขียน access audit แบบไฟล์ส่วนตัวก่อนส่งเสียง Actions ของผู้ใช้บันทึก row audit ผ่าน trigger ฐานข้อมูล การเล่นเสียงต้องอ่านทั้ง recording และ call consent ผ่าน RLS ทุกครั้ง บัญชี accountant ไม่มีสิทธิ์ telesale พนักงานเห็นสายของตัวเอง ผู้ดูแลเห็นทั้งองค์กร

## ระยะเวลาเก็บและการลบ

เลือก 30, 90, 180, 365 วัน หรือเก็บไว้ โดยปริยาย 90 วัน กด **ลบเสียงที่ครบกำหนด** เพื่อให้ผู้ดูแลลบไฟล์และ row ที่ครบเวลา ไม่มี scheduler เพิ่มเอง การปฏิเสธหรือถอนความยินยอมจะสั่งหยุดเครื่องบันทึก ลบเสียงที่จัดเก็บและไฟล์ staging ของสายนั้น แล้วบันทึก declined การส่งเสียงภายหลังถูกปฏิเสธ หากอุปกรณ์ถูกยกเลิกระหว่าง staging กับการเชื่อมข้อมูล ใช้ปุ่มทิ้งเหตุการณ์หรือไฟล์ที่รับไม่สำเร็จเพื่อล้างรายการค้าง

ไฟล์อยู่ใต้ `<root>/<org UUID>/audio/<recording UUID>` และไม่มี public URL การลบมี deletion journal และ quarantine `.deleting` เพื่อให้ retry หลัง process หยุดได้ กดลบเสียงที่ครบกำหนดอีกครั้งเพื่อทำ deletion jobs ที่ค้างให้เสร็จ Audit อยู่ใน `<root>/<org UUID>/audit/` และฐานข้อมูล เก็บแยกจากเสียงตามนโยบายองค์กร

หาก process หยุดระหว่างถือ lock ระบบจะปฏิเสธการทำงานกับสายนั้นแทนการปลด lock โดยเดา ผู้ดูแลต้องหยุด recorder/ERP ที่เกี่ยวข้อง ตรวจว่าไม่มี process ใช้ lock แล้วนำไฟล์ lock ที่ค้างออกก่อน retry สำรอง root เสียงและฐานข้อมูลพร้อมกัน และรักษาสิทธิ์ไฟล์เดิมเมื่อกู้คืน

## ข้อความแจ้งและ PDPA

ข้อความแนะนำคือ “การสนทนานี้อาจมีการบันทึกเสียงเพื่อให้บริการและติดตามการขาย ... ท่านยินยอมหรือไม่” ปรับให้ระบุวัตถุประสงค์จริง ผู้ควบคุมข้อมูล ช่องทางติดต่อ และระยะเวลาเก็บก่อนใช้จริง ระบบนี้เลือกความยินยอมรายสายเป็นเงื่อนไขบันทึกเสียง องค์กรต้องประเมินฐานกฎหมายและข้อกำหนดของตน แจ้งสิทธิขอเข้าถึง แก้ไข ลบ คัดค้าน จำกัดการใช้ และถอนความยินยอมตามเงื่อนไขกฎหมาย รวมวิธีติดต่อผู้รับผิดชอบ ดู [ตัวบท PDPA มาตรา 19, 23 และ 30–37](https://pdpa.dmh.go.th/news/files/pdpa.pdf) การมี checkbox และ RLS ไม่ใช่การรับรองการปฏิบัติตามกฎหมาย

## การถอดเสียงและข้อจำกัดที่ต้องตรวจจริง

การถอดเสียงปิดไว้ ไม่มีคำขอ cloud STT และไม่เรียกโมเดล AI บน Mac แม้ตรวจพบ executable `whisper-cli` ตามคำสั่งเจ้าของเครื่อง การใช้งานนี้ไม่ติดตั้งหรือรันโมเดล และไม่มี fallback อัตโนมัติ เสียงยังเล่นและจัดการได้ครบโดยไม่ถอดเสียง

ต้องทดสอบเสียงสองฝั่ง off-hook/on-hook, FSK/DTMF caller-ID, microphone permission, PBX export และการกู้คืนกับฮาร์ดแวร์จริง อุปกรณ์บันทึกสายไม่ได้ถูกรายงานว่าเชื่อมต่อในการพัฒนานี้ วิธี SIM/mobile ไม่ใช่เส้นทางหลักของงานนี้

## ตรวจซอร์สและทดสอบ

```sh
pnpm install --frozen-lockfile
pnpm build:raster
pnpm lint
pnpm typecheck
pnpm test --maxWorkers=2
python3 -m unittest discover -s scripts/telesale -p 'test_*.py'
cd obserp && GOMAXPROCS=2 go test -p 2 ./...
```

SQL และ browser E2E ต้องใช้สแตกทดสอบที่ผู้ดูแลใช้ migration แล้ว อ่าน `e2e/telesale.spec.ts` และการตั้งค่าเดิมก่อนรัน ไม่ใช้คำสั่งนี้กับฐานข้อมูลใช้งานจริง

## Callback reminders and target history

Configure your existing scheduler to POST `/api/cron/telesale-reminders` every minute with the existing `X-Cron-Secret` header. Keep the secret in the scheduler's private configuration. The endpoint runs on the bundled ERP server, including desktop installations that use that server. The standalone Go service returns 503 for this privileged worker.

Each run processes up to 500 callbacks at or past their scheduled instant. It notifies the assigned active agent through the existing notification center, respects their notification preferences, and skips completed follow-up activities. Repeated or concurrent runs do not repeat a reminder for the same call and scheduled instant. Rescheduling permits a new reminder. Delivery happens on the next scheduler run, so latency depends on its interval and backlog. No scheduler is installed automatically.

The desk shows agent profile names and a daily report for the last 7 or 30 Bangkok days. Counts use the same call outcomes as today's dashboard. Administrators see their team; agents see their own history. Target changes take effect on the current Bangkok day, and the latest edit on that day wins. Earlier days retain their recorded target. Existing targets are first recorded on the migration day; reports do not invent targets for earlier days. A day with calls and no recorded target shows `Target unknown`.
