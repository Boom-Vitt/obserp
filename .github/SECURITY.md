# นโยบายความปลอดภัย obserp / Security policy

obserp ใช้กับข้อมูลธุรกิจไทย ทั้งลูกค้า การขาย เอกสารบัญชี และการเชื่อมต่ออุปกรณ์
หากพบทางเข้าถึงข้อมูลหรือควบคุมระบบโดยไม่มีสิทธิ์ โปรดแจ้งเป็นการส่วนตัวก่อน

Report suspected vulnerabilities privately. Keep company data and exploit details out of public issues, discussions, and pull requests.

The [compliance roadmap](../docs/compliance/ROADMAP.md) is a certification-ready plan for deploying organisations. It is not a statement that obserp, or any installation, is certified.

## แจ้งช่องโหว่เป็นการส่วนตัว / Report privately

เปิด [รายงานช่องโหว่ส่วนตัวบน GitHub](https://github.com/Boom-Vitt/obserp/security/advisories/new)
หรือเลือก **Security → Report a vulnerability** ใน repository นี้ เปิดใช้ private vulnerability reporting แล้ว
รายงานจะเข้าสู่การพิจารณาของผู้ดูแลโดยไม่สร้าง issue สาธารณะ

ถ้าใช้ช่องทาง GitHub ไม่ได้ ให้ติดต่อผ่าน [boombignose.org](https://boombignose.org)
เพื่อขอช่องทางรับข้อมูลที่ปลอดภัย ข้อความแรกให้บอกเพียงว่าต้องการแจ้งช่องโหว่ ห้ามแนบข้อมูลลับหรือวิธีโจมตี

Use GitHub private vulnerability reporting. If it is unavailable, ask for a secure contact channel through our website without sending exploit details.

## ข้อมูลที่ช่วยให้ตรวจสอบได้ / What to include

- รุ่น tag และ commit ที่ทดสอบ ระบุ desktop หรือ mobile, OS และวิธีติดตั้ง
- ส่วนที่ได้รับผลกระทบ เช่น route, migration, QR pairing, WebView หรือตัวอัปเดต
- สิทธิ์และเงื่อนไขที่ต้องมีก่อนทดสอบ พร้อมขั้นตอนทำซ้ำหรือ proof of concept ที่สั้นที่สุด
- พฤติกรรมที่คาดหวัง ผลที่พบ และผลกระทบต่อความลับ ความถูกต้อง หรือการใช้งานข้อมูล
- หลักฐานจากบัญชีและข้อมูลสมมติของคุณเอง พร้อมเวลาเกิดเหตุและ log ที่ลบข้อมูลระบุตัวตนแล้ว
- ช่องทางตอบกลับและความประสงค์เรื่องการให้เครดิต

Include the affected version, environment, prerequisites, reproduction, impact, and redacted evidence.
ห้ามส่งรหัสผ่าน service-role key, session, MFA recovery code, QR token ที่ยังใช้ได้ ข้อมูลบริษัทจริง หรือไฟล์เสียงสนทนาจริง
ใช้ token ที่เพิกถอนแล้วหรือค่าตัวอย่างแทน ไม่ต้องอัปเกรด ล้างฐานข้อมูล หรือเข้าถึงข้อมูลผู้อื่นเพื่อพิสูจน์ปัญหา

Use synthetic data and revoked tokens. Do not send live credentials, customer documents, or private recordings.

## เป้าหมายการตอบกลับ / Response targets

นับจากวันที่รายงานเข้าถึงผู้ดูแล เป้าหมายเป็นวันทำการไทย ไม่ใช่ SLA หรือกำหนดรับประกันการออกแพตช์

| ขั้นตอน / Step | เป้าหมาย / Target |
| --- | --- |
| ยืนยันรับเรื่อง / Acknowledge | ภายใน 3 วันทำการ / Within 3 business days |
| ประเมินขอบเขตและความรุนแรงเบื้องต้น / Initial triage | ภายใน 7 วันทำการ / Within 7 business days |
| แจ้งความคืบหน้าระหว่างแก้ / Progress update | อย่างน้อยทุก 14 วันปฏิทิน / At least every 14 calendar days |
| แก้ไขและเปิดเผย / Fix and disclosure | ตกลงตามผลกระทบและการทดสอบที่ต้องใช้ / Agreed after triage |

หากไม่ได้รับการยืนยันในเวลานี้ ให้ตอบในรายงานเดิมเพื่อติดตาม ไม่ต้องเปิด issue สาธารณะ
/ Follow up in the same private report if acknowledgment is late.

## รุ่นที่ได้รับการแก้ / Supported versions

| ผลิตภัณฑ์ / Product | รุ่น / Version | การแก้ช่องโหว่ / Security fixes |
| --- | --- | --- |
| Desktop | แพตช์ล่าสุดใน `boombignose-v1.5.x` / Latest 1.5.x patch | รองรับ / Supported |
| Mobile | แพตช์ล่าสุดใน 1.0.x, tag `v1.0.x` / Latest mobile 1.0.x patch | รองรับ / Supported |
| Desktop และ mobile รุ่นอื่น / Other releases | รุ่นเก่าและรุ่นทดลอง / Older or prerelease builds | ไม่รับประกัน backport / No guaranteed backport |

แก้ source บน `main` แล้วจัดแพตช์ให้สายรุ่นที่รองรับ รายงานปัญหาในรุ่นอื่นได้โดยระบุรุ่นให้ชัด
การมีโค้ดบน `main` ไม่ยืนยันว่าถูกเผยแพร่ ทดสอบกับ installer จริง หรือผ่านการทดสอบบนโทรศัพท์แล้ว

Fixes target the latest supported patch releases. Development source is not proof of a published or device-tested release.

## ขอบเขตที่รับตรวจ / In scope

รับปัญหาในโค้ดและ artifact ของ repository นี้ เมื่ออธิบายผลกระทบด้านความปลอดภัยได้

| ส่วนงาน / Area | ตัวอย่างผลกระทบที่รับตรวจ / Examples |
| --- | --- |
| การจับคู่อุปกรณ์ / Device pairing | QR token รั่ว ใช้ซ้ำหลังหมดอายุ ข้ามการยืนยัน หรือเพิ่มสิทธิ์เกินการเชื่อมต่อ |
| Tailscale Serve และ Funnel | เปิด ERP หรือ service ภายในสู่ผู้ไม่มีสิทธิ์จากการตั้งค่าหรือโค้ดที่เราจัดส่ง |
| Supabase Auth, MFA และ RLS | ข้าม session, membership, MFA หรืออ่านเขียนข้าม workspace ผ่าน policy หรือ privileged path |
| AI และ OCR | ส่งข้อมูลไปปลายทางที่ไม่ได้เลือก ข้ามการตรวจโมเดล อ่านไฟล์เกินสิทธิ์ หรือใช้ผลโมเดลข้ามขอบเขตสิทธิ์ |
| Desktop update และ installer | เปลี่ยน update channel, ใช้ artifact ผิดตัว หรือหลบการตรวจความถูกต้องกับ `SHA256SUMS` |
| Mobile WebView | รั่ว session ผ่าน navigation หรือ bridge, เปิด origin ที่ไม่ควรเชื่อถือ หรือข้ามสิทธิ์ด้วย deep link |
| CRM และ telesale | เข้าถึงหรือส่งออก call recordings และข้อมูลลูกค้าโดยไม่มีสิทธิ์ |
| บัญชีและ audit trail / Accounting | เปลี่ยนยอด VAT/WHT, ใบแจ้งหนี้ หรือการรับจ่ายโดยไม่มีสิทธิ์ ปลอมประวัติ หรือลบหลักฐานที่ควรเก็บ |
| Demo isolation | ใช้ demo หรือ seed เพื่อเข้าถึง tenant อื่น production, secrets หรือระบบ host |
| API และฐานข้อมูล / API and database | ช่องโหว่ใน `app/api/`, migrations, storage access และการแยกข้อมูลระหว่างองค์กร |

Public seed records are intentionally readable where documented. Escaping demo isolation or exposing non-demo data remains in scope.
รายงานความผิดพลาดทางบัญชีทั่วไปผ่าน bug form โดยใช้ข้อมูลสมมติ หากมีการข้ามสิทธิ์หรือแก้ audit trail ให้ใช้ช่องทางส่วนตัว

## ขอบเขตที่ไม่รับตรวจ / Out of scope

- Social engineering, phishing หรือการโจมตีบุคลากร
- การยิง request ปริมาณมากเพื่อทำ DoS หรือรบกวนระบบที่ใช้งานจริง
- ข้อค้นพบที่ต้อง root หรือ jailbreak อุปกรณ์ก่อน และไม่มีช่องโหว่เพิ่มในขอบเขตของแอป
- ช่องโหว่ภายในบริการบุคคลที่สาม ให้แจ้งผู้ให้บริการนั้น ส่วนการเชื่อมต่อที่โค้ดเราทำผิดยังรับตรวจ
- Self-XSS ที่กระทบเฉพาะผู้ป้อน payload เอง และขยายผลไปยังผู้อื่นหรือข้ามสิทธิ์ไม่ได้
- Header ที่ขาดหรือคำแนะนำ hardening โดยไม่มีผลกระทบที่สาธิตได้

Social engineering, volume DoS, root-only findings, third-party service defects, self-XSS without broader impact,
and missing headers without demonstrated impact are outside this policy.
ทดสอบเฉพาะระบบและบัญชีที่คุณมีสิทธิ์ หยุดเมื่อพิสูจน์ผลกระทบได้ ไม่ดึงข้อมูลจริงเพิ่มและไม่ทำลายข้อมูล

<a id="current-source-security-boundaries"></a>

## ขอบเขตความปลอดภัยของ source ปัจจุบัน / Current-source security boundaries

ข้อเท็จจริงต่อไปนี้ช่วยกำหนดผลกระทบ ไม่ใช่การรับรองว่าทุก build หรือทุกเครื่องผ่านการตรวจแล้ว

- **บริการภายใน / Internal services:** Go/Wails desktop หรือ headless Go CLI ดูแล Next.js, PostgreSQL, Auth, PostgREST และ Ollama ผ่าน loopback ที่แยกพอร์ต การเข้าจากภายนอกต้องผ่าน HTTPS ไป ERP ที่ทบทวนแล้ว ห้ามเปิดพอร์ต Auth, REST, DB หรือโมเดลโดยตรง
- **Session และ MFA:** Browser ใช้ relay `/auth/local/*` ที่ same origin cookie ของ `@supabase/ssr` อ่านได้จาก JavaScript ส่วน active-workspace cookie เป็น httpOnly ผู้ที่มี verified MFA factor ต้องมี AAL2 ที่ shared page/API gates ไม่ได้บังคับให้ทุกคนลงทะเบียน MFA หรือยืนยันว่า SQL ทุก policy ตรวจ MFA แบบเดียวกัน
- **สิทธิ์ข้อมูล / Authorization:** งานธุรกิจตรวจ session, membership, capability และ workspace RLS ส่วน service-role ข้าม RLS ได้และอยู่ฝั่ง server เท่านั้น งาน cron, invitation, public token, mobile connection และ network ingest ต้องตรวจสิทธิ์และกำหนด workspace ของตนเอง
- **สิทธิ์เครื่อง / Host operations:** การติดตั้งหรือลบโมเดลและ ASR, อัปเดต desktop, สั่งหน้าต่าง native และสำรองหรือกู้ฐานข้อมูลผ่าน browser ต้องตรวจ session/MFA, owner/admin, mutation Origin และ machine-operator UUID ที่เจ้าของ OS ลงทะเบียน การเป็น workspace owner อย่างเดียวไม่ให้สิทธิ์เปลี่ยน host หรือ dump ทุก workspace
- **ไฟล์และ backup / Storage:** Cluster ใหม่ใช้รหัสสุ่มแยก role กับ SCRAM ส่วน trust cluster เก่าต้องสั่ง offline `secure-db` โดยชัดแจ้ง ไม่มีการ reset ข้อมูลอัตโนมัติ File permissions และ Windows ACL ไม่ใช่การเข้ารหัสดิสก์ HTTPS/Tailscale ป้องกันข้อมูลระหว่างส่ง ผู้ดูแลเครื่องต้องจัดการ disk และ backup encryption
- **AI และ OCR:** Endpoint แบบ loopback กับการตรวจ metadata ปฏิเสธ remote/cloud alias ก่อนส่งข้อมูลธุรกิจ การ pull โมเดลติดต่อ registry ได้ Ollama ที่แอปสั่งรันใช้ no-cloud แต่ daemon ที่จัดการเองและ OS ที่ถูกยึดอยู่นอกคำรับรองนี้ ผล OCR/AI ต้องให้คนตรวจ ไม่ลงบัญชีหรือสลับไป cloud อัตโนมัติ
- **Mobile:** Tailscale device/ACL เป็นเงื่อนไขเพิ่มจาก login/MFA และ invitation ปกติ QR pairing ให้ข้อมูลเชื่อมต่อ ไม่ให้ session หรือ role การ unlink connection ไม่ sign out browser session และการถอดอุปกรณ์จาก tailnet ไม่ลบข้อมูลที่ดาวน์โหลดแล้ว
- **การตรวจเครือข่าย / Network observation:** Network 3D แสดง metadata ไม่ใช่ DLP หรือ firewall และไม่รับประกันว่าไม่มีข้อมูลรั่ว

อ่าน [การติดตั้งและกู้คืน](../docs/obserp/BUNDLE.md#headless-server-installation-and-private-access),
[หน้าที่ด้านข้อมูลและ source references](../docs/PDPA_SECURITY_NOTES.md)
และ [ข้อจำกัด network collector](../obserp/README.md#native-macos-network-collector)
ขอบเขตนี้ไม่ใช่ใบรับรองกฎหมายไทย ความแม่นยำ OCR หลักฐานกู้คืนสำเร็จ หรือผลทดสอบเครื่องจริง

These boundaries describe current source. Operators remain responsible for deployment exposure, disk encryption, backups, and authorized third-party integrations.

## เปิดเผยร่วมกันหลังแก้ไข / Coordinated disclosure

เราจะตรวจรายงานส่วนตัวร่วมกับผู้รายงาน ตกลงวิธีลดผลกระทบ และเตรียมแพตช์สำหรับรุ่นที่รองรับ
ขอให้รอเผยแพร่ขั้นตอนโจมตีจนมีแพตช์หรือถึงวันที่ตกลงร่วมกัน หากต้องเลื่อน เราจะแจ้งเหตุผลและวันติดตามในรายงานเดิม
เมื่อพร้อมจะเผยแพร่ advisory พร้อมรุ่นที่แก้ วิธีลดผลกระทบ และเครดิตตามที่ผู้รายงานยินยอม
ไม่เปิดเผยข้อมูลส่วนบุคคลของผู้รายงานหรือข้อมูลบริษัทที่ติดมากับรายงาน

Agree on a disclosure date in the private report. We will publish the affected versions, fix or mitigation,
and optional reporter credit when disclosure is ready. Response targets do not promise a fixed patch date or a bounty.
