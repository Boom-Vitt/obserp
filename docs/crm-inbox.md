# กล่องข้อความลูกค้า obserp

## Saved replies and response SLA

Apply `20261116103222_inbox_response_sla.sql` after the existing inbox migrations on an isolated test database before installing it on a live system. Run `db/tests/inbox_response_sla.sql` to verify business time, lifecycle behavior and access controls with synthetic fixtures.

Saved replies support `{{customer_name}}` or the existing `{{name}}`, `{{order_no}}`, `{{agent}}` and `{{org}}`. Enter the order number in the composer before selecting a saved reply. This is an explicit value, since the inbox has no sales-order record to look it up from. Substitution runs once as plain text. The composer and message history escape text through React; messages sent to a channel retain their original characters. Review the expanded reply before sending. Unknown placeholders remain visible. Expanded replies longer than 2,000 characters must be shortened.

Owners and administrators configure each channel under **Business hours and channel SLA** in the inbox. A missing or disabled policy produces no timers. Set separate first-response and resolution targets in business minutes, a weekday set and one opening/closing window in `Asia/Bangkok`. Outside that window, including unselected weekdays, elapsed time stops increasing. Targets breach at the configured minute and warn at 80 percent. Members can read policies and use replies, but cannot edit SLA policy. Accountants cannot access inbox clocks.

Each conversation has one clock pair per configured channel. The first eligible inbound message starts both clocks. Only a confirmed `sent` reply on that same channel satisfies first response, timed when its delivery receipt is stored; `sending` and `unknown` do not. Closing freezes both clocks and removes the conversation from the active breached view. A late confirmed response remains a breach until the conversation closes. Reopening starts a new cycle. An inbound reopen starts at its arrival time, so delayed platform events cannot revive old-cycle messages; a manual reopen waits for a new inbound message. Pending status continues counting business time. Identity merges and splits follow their current destination conversation and its cycle anchor.

**Breached conversations** searches the full authorized message history before returning a page of up to 100 conversations. It can find older breaches outside the normal latest-100 list. Channel, status and text filters then narrow the loaded list. Timer calculations also use full history, rather than the selected conversation's current page of 100 messages. The open inbox refreshes every 10 seconds. A failed clock query makes the inbox unavailable instead of presenting an empty or healthy result.

This slice evaluates the current policy when reading clocks. Policy edits recalculate displayed outcomes, including closed conversations. Existing closed conversations use their previous update timestamp as the migrated closing time. Existing sent messages use their previous message timestamp as the migrated delivery time. Historical policy/cycle snapshots, holiday exceptions, overnight shifts, alternate timezones and notification delivery are follow-up work. No scheduler or background notification service is added.

ทุกช่องทางปิดโดยค่าเริ่มต้น ผู้ดูแลบันทึกข้อมูลรับรองและทดสอบ API จริงผ่านก่อนเปิดใช้ ข้อความเข้าเก็บอัตโนมัติหลังตรวจลายเซ็น และตอบกลับจากกล่องเดียวได้ผ่าน LINE, Facebook Messenger, Shopee, TikTok Shop และ Lazada ไม่มีการเปิด ERP สู่อินเทอร์เน็ตอัตโนมัติ

## เริ่มใช้งาน

1. ผู้ดูแลฐานข้อมูลตรวจสอบและติดตั้ง migration `20261111120000_crm_inbox.sql` และ `20261111120100_crm_inbox_runtime.sql` ตามลำดับ แล้วรัน `db/tests/crm_inbox.sql` บนฐานข้อมูลทดสอบ ใช้ฐานข้อมูลทดสอบแยกก่อนติดตั้งในระบบใช้งานจริง
2. สำรองกุญแจพร้อมฐานข้อมูล เดสก์ท็อปสร้างกุญแจ AES-256-GCM ใน `OBSERP_DATA/crm-inbox.key` และข้อมูลรับรองคำสั่งภายในใน `OBSERP_DATA/inbox-worker.key` ด้วยสิทธิ์ `0600` การติดตั้งเซิร์ฟเวอร์ใช้ `OBSERP_INBOX_KEY` (base64 ของกุญแจสุ่ม 32 ไบต์) และ `OBSERP_INBOX_WORKER_TOKEN` ตามรายละเอียดด้านล่าง
3. ผู้ดูแลกำหนด `OBSERP_INBOX_PUBLIC_URL` เป็น HTTPS origin ของ ERP และตั้ง reverse proxy หรือ Tailscale Funnel ที่เจ้าของเลือกเอง แพลตฟอร์มต้องเรียก HTTPS นี้ได้ ไม่มี listener, พอร์ต, tunnel หรือ proxy ใหม่จากฟีเจอร์นี้
4. เปิด **ตั้งค่า > ช่องทาง CRM** (`/settings/channels`) ด้วย owner/admin กรอกข้อมูลแล้วกด **เชื่อมต่อ** ระบบบันทึกแบบเข้ารหัส ทดสอบ และเปิดใช้เมื่อผ่าน สำหรับช่องทาง OAuth จะพาไปอนุญาตร้านค้า แลกรหัส ทดสอบโทเคนและเปิดให้อัตโนมัติเมื่อกลับมา
5. คัดลอก webhook URL ไปตั้งในแพลตฟอร์ม เปิด event subscription/permissions ให้ครบ สำหรับ Meta ใช้ URL เดียวกันรับ GET challenge และ POST ข้อความ การทดสอบยังไม่ผ่านหรือปิดช่องทางจะตอบ 404

กด **บันทึกข้อมูลรับรอง** เพื่อบันทึกโดยยังไม่เปิดใช้; **ทดสอบการเชื่อมต่อ** เรียก authenticated API จริง; **เปิดช่องทางที่ทดสอบแล้ว** ใช้ผลทดสอบของข้อมูลรับรอง revision ปัจจุบันเท่านั้น; **ปิดช่องทาง** หยุดส่งและรับ ข้อมูลรับรองที่บันทึกแล้วไม่ถูกส่งกลับ browser ช่องว่างในฟอร์มหมายถึงเก็บค่าเดิม การบันทึกใหม่ปิดช่องทางและยกเลิกผลทดสอบเดิมเสมอ

สถานะแสดง ยังไม่ตั้งค่า / กำลังตรวจสอบ / ทดสอบผ่านแต่ปิดอยู่ / เชื่อมต่อแล้ว / error / โทเคนใกล้หมดอายุ หาก refresh ล้มเหลว ช่องทางปิดและแสดง error ให้ใช้ **เชื่อมต่อ/อนุญาต** ใหม่ OAuth callback ใช้ state สุ่มที่เก็บ hash ฝั่งเซิร์ฟเวอร์ อายุ 10 นาที ใช้ครั้งเดียว และตรวจสิทธิ์ผู้ดูแลปัจจุบัน จึงรองรับการเริ่มจาก localhost ของเดสก์ท็อปแล้วกลับผ่าน HTTPS สาธารณะโดยไม่ต้องมี cookie ที่ public origin

## ตั้งค่าแต่ละแพลตฟอร์ม

| ช่องทาง | ข้อมูลที่ต้องกรอกและขั้นตอน |
| --- | --- |
| LINE | เปิด Messaging API ของบัญชีทางการ กรอก `channelId`, `channelSecret`, `channelAccessToken` แบบ long-lived; `botUserId` เป็นตัวตรวจสอบบัญชีเสริมถ้ามี ทดสอบผ่าน `/v2/bot/info` แล้วลงทะเบียน webhook และเปิดรับ message events |
| Facebook Messenger | กรอก `appId`, `appSecret`, `pageId`, `pageAccessToken`, `verifyToken` ใช้ page access token ที่มีสิทธิ์ส่งข้อความ สมัครรับ messages ของเพจ ตั้ง callback และ verify token ให้ตรงกัน ทดสอบ page ID ผ่าน Graph API v24.0 สิทธิ์ profile และช่วงเวลาตอบกลับขึ้นกับแพลตฟอร์ม |
| Shopee | แอป Open Platform v2 ต้องมี seller-chat permission กรอก `partnerId`, `partnerKey`, `shopId` แล้ว authorize ร้านค้า ใช้ host ทางการ `partner.shopeemobile.com` ซึ่งรองรับร้านค้าของแอปนี้ ไม่มีช่องรับ arbitrary host ให้ส่ง key ออกไปยังที่อื่น ERP สร้าง webhook URL จาก public origin ให้ตรงกับ URL ที่ลงทะเบียน ใช้ shop info เป็นการทดสอบ |
| TikTok Shop | กรอก `appKey`, `appSecret`, `serviceId`, `shopId`, `shopCipher`, region `row` หรือ `us` ขอ `seller.customer_service` และ `seller.authorization.info` ลงทะเบียน OAuth callback ที่แสดงในหน้าตั้งค่า ใช้ seller authorization และ seller token (`user_type=0`) ทดสอบว่ารายการร้านค้ามี ID/cipher ตรงกัน |
| Lazada | กรอก `appKey`, `appSecret`, `sellerId`, region `th`, `sg`, `my`, `ph`, `id` หรือ `vn` แอปต้องมี IM permission ลงทะเบียน callback แล้ว authorize ร้านค้า ทดสอบด้วย `/seller/get` และเทียบ seller ID |

OAuth callback คือ `<public-origin>/api/crm-inbox/oauth/<connection-id>` ส่วน webhook คือ `<public-origin>/api/crm-inbox/webhooks/<random-connection-key>` หน้าตั้งค่าแสดง URL พร้อมปุ่มคัดลอก ต้องลงทะเบียน URL ให้ตรงกับแพลตฟอร์มทุกตัวอักษร

สำหรับโทเคนที่มีอยู่แล้ว กรอก access/refresh token และ `expiresAt` เป็น Unix milliseconds ได้ โทเคนจาก OAuth แปลงหน่วยให้อัตโนมัติ Shopee/Lazada expiry เป็นระยะวินาที ส่วน TikTok Shop เป็น absolute Unix seconds ระบบ refresh ก่อนหมดอายุ 5 นาทีระหว่างส่ง ดึง profile และ Test โดยใช้ database lease ป้องกันหลาย process หมุนโทเคนพร้อมกัน ผลทดสอบ/refresh เก่าทับข้อมูลที่ผู้ดูแลเพิ่งแก้ไม่ได้ ไม่มี scheduler ใหม่หรือ network call ขณะยังไม่ตั้งค่าช่องทาง

## ใช้กล่องข้อความ

เปิด `/crm/inbox` ใน CRM หรือจากลิงก์กล่องข้อความในโซน CRM ของออฟฟิศ 3D แสดง 100 บทสนทนาล่าสุด และ 500 ข้อความล่าสุดของบทสนทนาที่เลือก ลิงก์ตรงยังเปิดบทสนทนาที่เก่ากว่า 100 รายการได้ หน้าจอที่เปิดอยู่รีเฟรชทุก 10 วินาที

owner/admin/member ส่งข้อความ จัดผู้รับผิดชอบ แท็ก สถานะ open/pending/closed ทำเครื่องหมายอ่านแล้ว เพิ่มบันทึกภายใน และเชื่อมผู้ติดต่อ/ดีล/ใบเสนอราคา/เอกสารขายได้ บัญชี accountant ไม่มีสิทธิ์กล่องข้อความ คำตอบด่วนรองรับ `{{name}}`, `{{agent}}`, `{{org}}` บันทึกภายในแยกจากข้อความที่ส่งให้ลูกค้า

profile ที่แพลตฟอร์มอนุญาตถูกดึงและบันทึกบน identity หลังเก็บข้อความสำเร็จ แก้ชื่อ/อีเมล/โทรศัพท์ได้ที่แผงลูกค้า ระบบเสนอผู้ติดต่อและบทสนทนาที่มีอีเมลหรือโทรศัพท์ตรงกัน (รวมรูปแบบ 0 และ +66 ของเบอร์ไทย) ให้ตรวจสอบก่อนเชื่อมหรือรวม ไม่มีการรวมจากข้อมูลคล้ายกันอัตโนมัติ ผู้ซื้อคนเดิมที่เริ่ม conversation ใหม่ในช่องทางเดียวกันยังอยู่ใน customer thread เดิม

**รวม** ย้าย identity links และประวัติข้อความไปยังบทสนทนาเป้าหมาย พร้อมเก็บผู้ติดต่อที่เชื่อมไว้ หากปลายทางมีผู้ติดต่ออยู่แล้วจะคงปลายทางไว้ **แยก** ย้าย identity ที่เลือกไปบทสนทนาใหม่โดยไม่ลบข้อความ บันทึกภายในยังอยู่กับบทสนทนาต้นทาง การอ่าน/เวลา inbound ถูกคำนวณใหม่หลังย้าย ตัวตนของแต่ละช่องทางผูกกับ contact ผ่าน thread ไม่มีตาราง sales orders แยกใน baseline นี้ จึงเชื่อมใบแจ้งหนี้เป็นเอกสารขาย

ทุกการส่งใช้ `request_id` claim ก่อนเรียก API ป้องกันการส่งซ้ำ หาก HTTP ขาดการเชื่อมต่อจนไม่ทราบผล บันทึกเป็น `unknown` และไม่ retry อัตโนมัติ ตรวจสอบช่องทางต้นทางก่อนส่งใหม่ การ merge ระหว่างรอ HTTP ไม่ทำให้ final receipt สูญหาย

## ขอบเขตข้อมูลและสิทธิ์

ตารางใหม่ทุกตาราง ENABLE/FORCE RLS ตรวจ membership และ role ของ org ข้อมูลรับรองจัดการโดย owner/admin เท่านั้น ไม่มีสิทธิ์เขียนตารางตรงให้ anon หรือ authenticated การตั้งค่าและคำสั่งผู้ใช้ตรวจ org/role และ session assurance ผ่าน helper เดิมใน SQL อีกครั้ง

เส้นทาง webhook ตรวจลายเซ็น raw body ก่อน normalize แล้วเรียก **RPC ingress ที่ให้สิทธิ์เพียง signature เดียว** ภายใต้ private application role `bbn_inbox_worker` เท่านั้น RPC ล็อก connection ที่มีอยู่ เปิดใช้งาน channel และ revision ตรงกัน จำกัดขนาด/เวลา derive org จาก connection และบันทึก raw event/thread/message ใน transaction เดียว unique platform message ID ต่อ connection กันซ้ำ ไม่รับ org จาก payload และไม่ตอบ 200 จน commit สำเร็จ storage failure ตอบ 503 เพื่อให้แพลตฟอร์ม retry

`bbn_inbox_worker` เป็น NOLOGIN/NOINHERIT/NOBYPASSRLS ไม่มี table CRUD หรือ generic query gateway รับ EXECUTE เฉพาะคำสั่งภายในที่กำหนดและมี fixed `search_path` Public API/AI database identities ยังคง read-only และไม่รับ role/credential นี้ บนเดสก์ท็อป private token สร้างด้วย installation JWT secret เดิม สำหรับ server deployment ผู้ดูแลออก JWT ที่มี `role=bbn_inbox_worker` ลงนามด้วย secret ของฐานข้อมูล ERP **ภายในเครื่อง** และส่งให้ process ฝั่งเซิร์ฟเวอร์เท่านั้น ห้ามใช้ admin/service-role token แทน และห้ามใส่ `NEXT_PUBLIC_` การเรียก DB command ปฏิเสธ host ที่ไม่ใช่ loopback

credential และ raw event ใช้ AES-256-GCM ผูก org/connection และ raw digest เป็น AAD กุญแจอยู่นอกฐานข้อมูล ไม่มี token ใน log, client bundle หรือผลลัพธ์หลังบันทึก สำรองกุญแจอย่างปลอดภัย; ทำหายจะถอดข้อมูลเก่าไม่ได้ Raw event มีอายุเริ่มต้น 7 วัน สูงสุด 30 วัน แถวหมดอายุอ่านไม่ได้และถูก purge เมื่อ ingest หรือเมื่อเรียก endpoint cron/outbox ที่มีอยู่แล้ว หากต้องการลบของช่องทางที่ไม่มี traffic ตามเวลา ให้ผู้ดูแลใช้ scheduler เดิมเรียก cron/outbox ด้วยการยืนยันสิทธิ์เดิม การ purge แบ่ง batch 10,000 รายการ และล้าง OAuth state หมดอายุด้วย Message dedupe key เก็บถาวร

ข้อมูลเก็บใน ERP ภายในเครื่อง การเชื่อมต่อที่เลือกส่งข้อความและข้อมูลรับรองตาม API ของแพลตฟอร์มนั้น ไม่มีบริการรวมแชทภายนอก ไม่มี third-party logo image assets ไม่ดาวน์โหลด attachment หรือรันโมเดลอัตโนมัติ

## API contracts และรายการตรวจต่อ

Host/path/version/signing constants รวมในไฟล์ของแต่ละ adapter ใต้ `lib/crm-inbox/adapters/` ใช้ HTTPS เท่านั้น ปฏิเสธ redirects จำกัดเวลา 15 วินาทีและ response 1 MiB รองรับส่ง text ทั้งห้าช่องทาง รับ image เป็นประเภทข้อความโดยไม่ดาวน์โหลดไฟล์; ยังไม่รองรับส่ง image

| ช่องทาง | Signature และแหล่งทางการ |
| --- | --- |
| LINE | HMAC-SHA256 raw body, base64 ใน `x-line-signature`; [Messaging API](https://developers.line.biz/en/reference/messaging-api/) |
| Meta | HMAC-SHA256 raw body, `sha256=` hex ใน `X-Hub-Signature-256`; verify-token GET challenge; [Messenger Platform](https://developers.facebook.com/docs/messenger-platform/) |
| Shopee | HMAC-SHA256 partner key บน callback URL + `|` + raw body; shop requests ลงนาม partner id + path + timestamp + access token + shop id; authorization/token request ไม่ต่อ access token/shop id; [Signing/push](https://open.shopee.com/developer-guide/18), [Authorization](https://open.shopee.com/developer-guide/20) |
| TikTok Shop | Webhook HMAC-SHA256 app secret บน app key + raw body; request path + sorted query + exact JSON หุ้มด้วย secret; [Send](https://partner.tiktokshop.com/docv2/page/send-message-202606), [Inbound](https://partner.tiktokshop.com/docv2/page/14-new-message), [Profile](https://partner.tiktokshop.com/docv2/page/get-conversation-202601), [Authorization](https://partner.us.tiktokshop.com/docv2/page/create-your-app) |
| Lazada | Push HMAC-SHA256 บน app key + raw body เป็น lowercase hex; REST path + sorted params เป็น uppercase hex; [Signing](https://open.lazada.com/apps/doc/doc?docId=108068&nodeId=10400), [IM](https://open.lazada.com/apps/doc/doc?docId=120971), [Push](https://open.lazada.com/apps/doc/doc?docId=121553) |

เจ้าของอนุญาตให้ใช้ public-known API shapes เมื่อเอกสาร partner ถูกจำกัดสิทธิ์ รายการต่อไปนี้มี `TODO-VERIFY` ใน source และ mock tests; ต้องเทียบกับสัญญา API ของแอปจริงก่อนอ้าง live acceptance:

| จุดต้องตรวจต่อ | Shape ที่ใช้ | หลักฐาน/ขอบเขต |
| --- | --- | --- |
| Shopee chat send/receipt | `/api/v2/sellerchat/send_message`, `{to_id,message_type:"text",content:{text}}`, `response.message_id` | [Partner API](https://open.shopee.com/opservice/api/v1/doc/api/?version=2&api_name=v2.sellerchat.send_message) ถูก permission gate ณ 2026-11-11 |
| Shopee conversation profile | `/api/v2/sellerchat/get_conversation_list`, bounded `page_size=100,offset=0`, `conversations`/`conversation_list` พร้อม `to_id,to_name` | Partner-gated schema/pagination; ถ้าไม่พบผู้ซื้อในหน้านี้ใช้ชื่อจาก inbound หรือรหัสผู้ซื้อ ไม่สร้าง phone/email ขึ้นเอง |

LINE/Meta ใช้ platform user ID ดึง profile, TikTok ใช้ BUYER participant ของ conversation, Lazada ใช้ session buyer/title ไม่มี API ใดในงานนี้สมมติว่ามี phone/email ถ้าไม่ได้รับจริง การดึง profile ไม่สำเร็จไม่ทำให้ข้อความที่ commit แล้วหาย

## Desktop และการตรวจสอบ

เดสก์ท็อปปัจจุบันรัน bundled Next server ที่ :3100 จึงใช้ pipeline เดียวกันทุกขั้น ไม่เพิ่ม listener ฝั่ง Go ลงทะเบียนทุก Next route/operation พร้อม role/origin checks, Meta GET challenge, signature verification และ concrete scoped/encrypted ingress ผ่าน `InboxSQLCommands` Native dispatcher ที่ยังไม่ถูกใช้ใน production ของ repo มี `InboxHumanRuntime` injection boundary เช่น runtime interface อื่น; ไม่ได้อ้างว่าตัว dispatcher นี้มี channel HTTP transport แยกครบจาก Next

จาก root รัน `pnpm lint`, `pnpm typecheck`, `pnpm test --maxWorkers=2` และ `cd obserp && go test ./...` การติดตั้งใหม่ใช้ `pnpm install --frozen-lockfile`; ชุดทดสอบภาพต้อง `pnpm build:raster` (Go raster decoder ไม่ใช่โมเดล)

ตรวจ SQL โดยไม่ต่อฐานข้อมูลด้วย `python scripts/check-inbox-sql.py` ใน interpreter ที่มี `pglast>=5.10` ตัวตรวจ parse ทุก SQL statement และทุก PL/pgSQL function/DO body รวม self-check กรณี CASE ภายใน IF ไม่ตรวจสิทธิ์จริงแทน SQL tests

Vitest ใช้ mock fetch ครบ signature pass/fail, inbound fixtures, send shape/signing, OAuth exchange/refresh, profile และ lightweight probe ทั้งห้าช่องทาง มี production Next webhook/OAuth tests และ Connect/member-send/uncertain-delivery regressions SQL tests และ `e2e/crm-inbox.spec.ts` ใช้ฐานข้อมูลทดสอบแยกที่ติดตั้ง migration แล้ว CI รัน inbox SQL พร้อม MFA SQL ก่อน build และทดสอบ core flows การทดสอบแพลตฟอร์มจริงต้องใช้แอปและร้านค้าของเจ้าของเอง

## Saved replies and response SLA (#322)

Saved replies support `{{customer_name}}` and `{{order_no}}` alongside the existing name, agent and organization variables. Enter an order number in the composer when needed. Values remain plain text and React escapes them when rendered.

Owners and administrators configure first-response and resolution targets per channel in **Business hours and channel SLA**. Choose business weekdays, an IANA timezone such as `Asia/Bangkok` or `Europe/London`, a daily opening and closing time, and up to 366 holiday dates. An earlier closing time means an overnight shift ending the next day. Weekdays belong to the shift's starting date. Holidays pause the entire local date, including the tail of an overnight shift. The database converts local boundaries to instants, so daylight saving changes count actual elapsed business minutes.

Each customer identity keeps its cycle's schedule and targets. Policy changes and disabling a channel's policy affect new cycles. Existing cycles keep their snapshots until closed. A confirmed outbound delivery in the same channel completes first response; pending or uncertain deliveries do not. Closure freezes resolution. Reopening waits for the next inbound, and delayed inbound that reopens a closed conversation starts at receipt time. Merging and splitting identities carries their cycles. The current display selects the most overdue cycle per channel, and **SLA cycle history** shows the latest 100 identity cycles with their individual settings. Legacy records are marked as estimated snapshots of the policy available at upgrade; earlier policies and already discarded cycles cannot be reconstructed.

Warnings at 80% and breaches are delivered to the existing in-app notification center. The eligible assigned agent receives them; otherwise eligible active owners and administrators receive them. Recipients need inbox and notification access. In-app preferences apply, and repeated dispatches deliver each cycle, metric and threshold only once per recipient. These events do not send customer messages, email or mobile push.

After applying the migration, configure the installation's existing scheduler to call `POST /api/cron/inbox-sla` every minute with its existing `X-Cron-Secret` authorization. The server needs the same private inbox-worker provisioning as ingestion. The endpoint returns the number of notifications, rejects missing authorization and reports unavailable delivery with status 503. It is separate from the external automation outbox, so installations without inbox-worker provisioning keep their existing automation delivery. No scheduler or live installation is changed by this feature.

Regression coverage is in `db/tests/inbox_response_sla.sql`, `db/tests/inbox_sla_history.sql`, and `lib/crm-inbox/`. The SQL suites use synthetic records only and include overnight, holiday, DST, cycle history, identity movement, delivery and permission tests.

## Admin inbox (#360)

The inbox now filters the loaded conversation list by channel, status, and customer/title or tag search. A merged conversation appears once and matches each of its historical channels, including disabled connections. Conversation links and browser history preserve these filters. Reopening the same conversation preserves reply and note drafts; opening a different conversation resets them. Counts show unread **conversations**, both in the filtered list and in the loaded list; they are not unread message counts or organization-wide totals. Read markers compare timestamps as instants, including timezone offsets. Use **Mark read** to update the existing personal read marker.

Press `Alt+S` to focus search or `Alt+R` to focus the reply composer when focus is outside editing controls. These shortcuts do not send messages and ignore composition, repeated or already handled events, and conflicting modifiers. The existing inline replies, quick replies, assignee/status controls, and internal notes continue to use the same server authorization and send pipeline.

Identities and personal read markers are scoped to displayed conversations. Identity loading checks the exact result count and fails visibly on truncation. Conversation pages contain 100 rows plus an explicitly opened off-page thread. Message pages contain 100 rows, newest page first with chronological display inside each page; note pages contain 50 rows. Stable timestamp/ID ordering resolves ties. Newer/Older links preserve the selection, filters and other page positions without resetting same-thread drafts. Opening another conversation resets its message/note pages and drafts. Filters and unread counts describe the loaded page, not organization totals.

Teams reuse organization departments and remain independent of an individual assignee. Team and channel order-reference saves update only their requested fields, preserving concurrent changes to the other field. The composer can save a channel order reference and reuse it in saved replies. The customer panel shows the latest 20 references linked to the same contact, with links back to those conversations. These are staff-entered external references; the baseline has no ERP customer sales-order table. The panel also shows the latest 20 invoices for the stored contact's client, including date, status and amount, with links to source documents and the existing customer record for older history. Finance capability is required for invoice summaries. Missing customer linkage produces empty history.

The marketing status reads the same consent record used by #323. Missing consent is displayed as not recorded and is ineligible for broadcast lists; withdrawn consent is also excluded. Client capability is required to view consent, contact suggestions or aggregated customer order history. Inbox-only roles receive no contact suggestions but retain related-conversation suggestions; both suggestion RPCs require inbox capability and the existing session assurance checks. The existing two-click unsubscribe action records an audited withdrawal and the existing segment/broadcast matcher immediately excludes it. Consent grants still require the existing privacy administrator command and evidence. The inbox composer remains an individual customer-support reply path; marketing list preparation uses the linked consent-filtered segment page and does not send broadcasts from the inbox.

Approved DSR erasure reuses the shared stored-contact erasure action from #254/#245. It withdraws existing marketing grants and clears all references directly linked to the matched contact. For other threads already in the verified-subject scope, the CRM helper clears references containing known subject identifiers and preserves opaque order IDs. `20261119065036_inbox_personal_data_references.sql` extends both shared helpers after those migrations. Synthetic DSR regressions verify clearing, withdrawal and unchanged unrelated/foreign records. Retaining metadata still needs the organization's policy review.

The direct stored-contact/client erasure and scheduled personal-data retention paths from #245 also clear saved references on that contact's linked threads and withdraw existing marketing grants with a counts-only erasure audit. Unlike broader verified-subject matching, these commands erase the entire explicitly linked contact scope, including opaque references. JSON/CSV contact exports include saved references even when a thread has no channel identity. `20261119065036_inbox_personal_data_references.sql` extends those shared commands without opening private helper access. Deploy the matching app and migration together because the export response validator includes the new section. `20261120040036_inbox_retention_command_locks.sql` keeps both manual and actorless scheduled retention locked before contact writes while preserving the shared agent-tool audit retention category and report fields. Unrelated contacts, consent purposes and financial documents remain subject to their existing rules.

Owners/admins can save separate organization-approved message and note periods, in days, with a policy approval reference. The periods reuse `privacy_retention` purposes `crm_inbox_messages` and `crm_inbox_notes`. No duration is seeded or presented as a legal default. Expiry uses server storage `created_at`, not the platform timestamp. Restrictive read policies hide overdue unredacted rows immediately, even if cleanup has not run. The existing worker-only `purge_inbox_raw_events()` also clears at most 1,000 message bodies and 1,000 note bodies per call. Repeated calls finish a backlog. Cleared rows have `erased_at`, and the UI displays a translated removal marker. Message IDs, platform/request dedupe keys, direction, delivery state and SLA timestamps remain, including uncertain delivery receipts. Increasing a period cannot restore previously cleared content; a cleanup transaction evaluates its policy snapshot.

Apply `20261117064236_inbox_admin_completion.sql` after the existing migrations in an isolated test install first. The existing authenticated outbox scheduler invokes physical cleanup; this change creates no scheduled job. Confirm that the installation has its private inbox worker configured and that repeated scheduler calls clear an expired synthetic backlog. The current outbox handler treats inbox cleanup as best effort, so a successful outbox response alone does not prove erasure. This policy covers inbox message/note bodies, not every customer field, external platform copy or backup. Retention periods and metadata handling still need the organization's review. These controls do not establish regulatory compliance.

`db/tests/inbox_admin_completion.sql` covers routing, tenant and capability restrictions, shared consent/unsubscribe behavior, customer-scoped invoices, paging, immediate read expiry, bounded redaction and retained transport metadata. Existing SLA and #323 tests cover business hours and broadcast eligibility. Unit/render tests use synthetic conversations; browser checks exercise the actual Inbox with simulated backend actions. Connected-channel and deployment-scheduler acceptance require an owner-controlled test installation.
