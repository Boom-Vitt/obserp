-- BBN starter courses for Learn, replacing the "[ตัวอย่าง]" placeholders of 20261209040000.
-- Platform content (org_id null), Thai and English. Video fields stay empty: until BBN adds a video
-- each lesson reads as an article. Fixed ids (5a3b1e01-...) so later migrations can update these rows.

-- Placeholders: their learner rows first (progress and attempts keep lessons without cascade).
delete from public.learning_quiz_attempts where lesson_id in (select id from public.learning_lessons where course_id in ('5a3b1e00-0000-4000-8000-000000000001','5a3b1e00-0000-4000-8000-000000000002'));
delete from public.learning_progress where lesson_id in (select id from public.learning_lessons where course_id in ('5a3b1e00-0000-4000-8000-000000000001','5a3b1e00-0000-4000-8000-000000000002'));
delete from public.learning_courses where id in ('5a3b1e00-0000-4000-8000-000000000001','5a3b1e00-0000-4000-8000-000000000002');

insert into public.learning_courses(id,org_id,track,module_key,title_th,title_en,summary_th,summary_en,sort,published) values
  ('5a3b1e01-0000-4000-8000-000000000001',null,'product',null,'เริ่มต้นใช้งาน obserp','Getting started with obserp',
   'รู้จักระบบในหนึ่งชั่วโมง: ข้อมูลอยู่ที่ไหน หน้าจอหลักใช้อย่างไร ใครเห็นอะไรได้บ้าง แล้วใส่ข้อมูลจริงชิ้นแรกของบริษัท',
   'Learn the system in under an hour: where your data lives, how the main screens work, who can see what, then enter your first real record.',1,true),
  ('5a3b1e01-0000-4000-8000-000000000002',null,'product','clients','ลูกค้า (CRM): เก็บลูกค้าและติดตามการขาย','Clients (CRM): keep customers and follow up sales',
   'เก็บข้อมูลลูกค้าและผู้ติดต่อไว้ที่เดียว ติดตามดีลทีละขั้น และบันทึกทุกการคุยงานไม่ให้หลุด',
   'Keep clients and contacts in one place, move deals stage by stage, and log every conversation so nothing slips.',2,true),
  ('5a3b1e01-0000-4000-8000-000000000003',null,'product','quotes','ใบเสนอราคา → ใบแจ้งหนี้','From quote to invoice',
   'ทำใบเสนอราคาให้ถูกตั้งแต่แรก ส่งให้ลูกค้าอนุมัติ แล้วแปลงเป็นใบแจ้งหนี้โดยไม่ต้องพิมพ์ซ้ำ',
   'Write a correct quote, get it accepted, then turn it into an invoice without retyping anything.',3,true),
  ('5a3b1e01-0000-4000-8000-000000000004',null,'product','expenses','ใบเบิกค่าใช้จ่าย','Expense claims',
   'เบิกเงินที่สำรองจ่ายไปอย่างถูกขั้นตอน: สร้างใบเบิก แนบใบเสร็จ ส่งอนุมัติ และติดตามจนได้รับเงิน',
   'Claim money you paid for work the right way: create a claim, attach receipts, send it for approval and follow it until it is paid.',4,true),
  ('5a3b1e01-0000-4000-8000-000000000005',null,'ai_basics','assistant','AI เบื้องต้นสำหรับคนทำงาน','AI basics for everyday work',
   'เข้าใจว่า AI คืออะไร เขียนคำสั่งให้ได้งาน ใช้ ERP AI ของ obserp กับข้อมูลบริษัท และใช้อย่างปลอดภัยตาม PDPA',
   'Understand what AI is, write prompts that get results, use obserp''s ERP AI with your company data, and stay safe and PDPA-compliant.',5,true);

insert into public.learning_lessons(id,course_id,sort,stage,kind,title_th,title_en,body_th,body_en,duration_s,practice_check) values
-- 1. Getting started
('5a3b1e01-0000-4000-8000-000000000101','5a3b1e01-0000-4000-8000-000000000001',1,'start','video',
 'obserp คืออะไร และข้อมูลของบริษัทอยู่ที่ไหน','What obserp is and where your data lives',
$t$obserp คือระบบ ERP สำหรับธุรกิจไทย ที่รวมงานขาย ลูกค้า เอกสาร การเงิน ค่าใช้จ่าย โปรเจกต์ และทีมงานไว้ในฐานข้อมูลเดียว ทุกคนในบริษัทจึงเห็นตัวเลขชุดเดียวกัน ไม่ต้องส่งไฟล์ Excel ไปมา

## ข้อมูลอยู่ที่เครื่องของบริษัท
เมื่อใช้แอปเดสก์ท็อป ฐานข้อมูล ไฟล์ในไดรฟ์ และ AI ทำงานบนเครื่องของบริษัทเอง ไม่ได้ฝากไว้บนคลาวด์ของผู้ให้บริการ สมาชิกที่อยู่นอกออฟฟิศเข้าใช้ผ่านเครือข่ายส่วนตัว (tailnet) ที่ผู้ดูแลตั้งให้

## งานหลักที่ทำได้
- ลูกค้า ผู้ติดต่อ ดีล และกิจกรรมการขาย
- ใบเสนอราคา ใบแจ้งหนี้ ใบเสร็จ และใบกำกับภาษี
- ใบเบิกค่าใช้จ่าย การอนุมัติ และรายงาน
- โปรเจกต์ งาน บันทึกเวลา และแชททีม
- ERP AI และการอ่านเอกสารด้วย OCR ที่รันบนเครื่อง

> เริ่มจากเมนูที่ใช้ทุกวันก่อน ไม่ต้องเปิดใช้ทุกโมดูลพร้อมกัน ผู้ดูแลเปิดหรือปิดเมนูให้แต่ละบทบาทได้$t$,
$t$obserp is an ERP for Thai businesses. Sales, clients, documents, finance, expenses, projects and your team share one database, so everyone sees the same numbers and nobody emails spreadsheets around.

## Your data stays on the company's machine
With the desktop app, the database, drive files and AI run on your company's own computer, not on a vendor's cloud. Members outside the office connect over a private network (a tailnet) that your administrator sets up.

## What you can do
- Clients, contacts, deals and sales activities
- Quotes, invoices, receipts and tax invoices
- Expense claims, approvals and reports
- Projects, tasks, timesheets and team chat
- ERP AI and document OCR running on the machine

> Start with the menus you use every day. You do not need every module at once; administrators can turn menus on or off per role.$t$,240,null),
('5a3b1e01-0000-4000-8000-000000000102','5a3b1e01-0000-4000-8000-000000000001',2,'start','video',
 'รู้จักหน้าจอ: เมนู การค้นหา และภาษา','Find your way: menus, search and language',
$t$## แถบเมนูด้านซ้าย
เมนูแบ่งเป็นกลุ่ม เช่น ขาย ปฏิบัติการ การเงิน และพื้นที่ทำงาน คุณจะเห็นเฉพาะเมนูที่บทบาทของคุณใช้ได้ ถ้าหาเมนูไม่เจอ อาจเป็นเพราะยังไม่ได้รับสิทธิ์ ให้ถามผู้ดูแลองค์กร

## ค้นหาและไปยังหน้าใดก็ได้
กด Ctrl + K (หรือ ⌘ + K บน Mac) เพื่อเปิดช่องค้นหาคำสั่ง พิมพ์ชื่อลูกค้า เลขเอกสาร หรือชื่อเมนู แล้วกด Enter เพื่อไปหน้านั้นทันที ใช้ได้แม้แป้นพิมพ์เป็นภาษาไทย

## ภาษาและธีม
สลับภาษาไทย/อังกฤษ และธีมสว่าง/มืดได้จากปุ่มบนแถบด้านบน ชื่อเอกสารและข้อมูลที่คุณพิมพ์ไม่เปลี่ยนตามภาษา

## การแจ้งเตือน
กระดิ่งด้านบนรวมงานที่รอคุณ เช่น ใบเบิกที่รออนุมัติ หรือข้อความที่มีคนกล่าวถึงคุณ

> ลองกด Ctrl + K แล้วพิมพ์ “เรียนรู้” เพื่อกลับมาหน้านี้ได้ทุกเมื่อ$t$,
$t$## The sidebar
Menus are grouped, for example Sell, Operate, Money and Workspace. You only see the menus your role may use. If a menu is missing, you probably do not have access yet; ask a workspace administrator.

## Jump anywhere
Press Ctrl + K (⌘ + K on a Mac) to open the command search. Type a client name, a document number or a menu name and press Enter to go straight there. It works with a Thai keyboard layout too.

## Language and theme
Switch between Thai and English, and between light and dark, from the buttons in the top bar. Names and data you type do not change with the language.

## Notifications
The bell in the top bar collects what is waiting for you, such as claims to approve or messages that mention you.

> Try Ctrl + K and type “Learn” to come back here any time.$t$,180,null),
('5a3b1e01-0000-4000-8000-000000000103','5a3b1e01-0000-4000-8000-000000000001',3,'start','video',
 'บทบาทและสิทธิ์: ใครเห็นอะไรได้บ้าง','Roles and access: who sees what',
$t$ทุกคนในองค์กรมีบทบาท (role) ที่กำหนดว่าเห็นเมนูใดและทำอะไรได้ ระบบตรวจสิทธิ์ทั้งบนหน้าจอและในฐานข้อมูล จึงไม่มีทางเห็นข้อมูลที่ไม่ได้รับสิทธิ์ แม้จะรู้ลิงก์ก็ตาม

## บทบาทหลัก
- เจ้าของ (owner): ตั้งค่าทุกอย่าง เชิญหรือปิดบัญชีสมาชิก
- ผู้ดูแล (admin): จัดการทีม เมนู และอนุมัติงานสำคัญ เช่น แปลงใบเสนอราคาเป็นใบแจ้งหนี้
- นักบัญชี (accountant): งานการเงินและเอกสารบัญชี
- สมาชิก (member): งานประจำวันตามเมนูที่ได้รับ

## ความปลอดภัยของบัญชี
เจ้าของ ผู้ดูแล และฝ่ายการเงินต้องเปิดการยืนยันตัวตนสองขั้นตอน (แอปยืนยันตัวตนบนมือถือ) ทุกการแก้ไขสำคัญมีบันทึกว่าใครทำเมื่อไร

> อย่าใช้บัญชีร่วมกัน แต่ละคนควรมีบัญชีของตัวเอง เพื่อให้บันทึกการทำงานถูกต้องและปิดสิทธิ์ได้ทันทีเมื่อมีคนลาออก$t$,
$t$Everyone in the workspace has a role that decides which menus they see and what they can do. Access is checked on screen and again in the database, so nobody sees data they are not allowed to, even with a link.

## The main roles
- Owner: every setting; invites and deactivates members
- Admin: manages the team and menus, and approves important steps such as turning a quote into an invoice
- Accountant: finance and accounting documents
- Member: day-to-day work in the menus they were given

## Account safety
Owners, admins and finance roles must turn on two-step verification (an authenticator app on the phone). Every important change records who made it and when.

> Never share an account. Each person needs their own, so the history is accurate and access can be removed the day someone leaves.$t$,180,null),
('5a3b1e01-0000-4000-8000-000000000104','5a3b1e01-0000-4000-8000-000000000001',4,'try','quiz',
 'แบบทดสอบ: พื้นฐาน obserp','Quiz: obserp basics',
 'ตอบ 4 ข้อ ได้ 3 ข้อขึ้นไปถือว่าผ่าน ทำซ้ำได้','Answer 4 questions; 3 or more passes. You can retry.',120,null),
('5a3b1e01-0000-4000-8000-000000000105','5a3b1e01-0000-4000-8000-000000000001',5,'apply','practice',
 'ใส่ข้อมูลจริงชิ้นแรก: เพิ่มลูกค้า 1 ราย','Your first real record: add one client',
$t$ถึงเวลาใช้กับงานจริงแล้ว เลือกลูกค้าที่บริษัทกำลังคุยงานอยู่ 1 ราย แล้วเพิ่มเข้าระบบ

1. กดปุ่ม “ไปเพิ่มลูกค้า” ด้านล่าง
2. กรอกชื่อบริษัทหรือชื่อลูกค้า และข้อมูลที่รู้ เช่น เบอร์โทร อีเมล เลขผู้เสียภาษี
3. กดบันทึก แล้วกลับมาที่บทเรียนนี้
4. กด “ตรวจผล” ระบบจะตรวจว่ามีลูกค้าที่คุณเพิ่มหลังเปิดบทเรียนนี้

> ใช้ข้อมูลจริงเท่านั้น ข้อมูลทดสอบจะปนกับรายงานของบริษัท$t$,
$t$Time to use it for real. Pick one client your company is talking to right now and add them.

1. Press “Add a client” below
2. Enter the company or person's name and what you know, such as phone, email and tax ID
3. Save, then come back to this lesson
4. Press “Check”: the system looks for a client you added after opening this lesson

> Use real data only. Test records end up in the company's reports.$t$,300,'first_client'),
-- 2. Clients (CRM)
('5a3b1e01-0000-4000-8000-000000000201','5a3b1e01-0000-4000-8000-000000000002',1,'start','video',
 'ทำไมต้องเก็บลูกค้าไว้ที่เดียว','Why clients belong in one place',
$t$เมื่อข้อมูลลูกค้ากระจายอยู่ในโทรศัพท์ของเซลส์ ไลน์ส่วนตัว และไฟล์ Excel บริษัทจะเสียลูกค้าเมื่อมีคนลาออก และไม่มีใครรู้ว่าลูกค้าแต่ละรายคุยถึงไหนแล้ว

## สี่อย่างที่ทำงานด้วยกัน
- ลูกค้า (client): บริษัทหรือบุคคลที่ซื้อจากเรา พร้อมที่อยู่และเลขผู้เสียภาษีสำหรับออกเอกสาร
- ผู้ติดต่อ (contact): คนที่เราคุยด้วยในบริษัทลูกค้า
- ดีล (deal): โอกาสขายหนึ่งครั้ง มีมูลค่าและขั้นตอน
- กิจกรรม (activity): การโทร อีเมล ประชุม โน้ต และนัดติดตาม

## ได้อะไร
หน้าลูกค้าหนึ่งหน้าแสดงทุกอย่าง: ดีลที่เปิดอยู่ ใบเสนอราคา ใบแจ้งหนี้ และไทม์ไลน์ว่าใครคุยอะไรไว้ คนที่มารับงานต่อจึงเริ่มได้ทันที$t$,
$t$When client details live in salespeople's phones, private chats and spreadsheets, the company loses customers when someone leaves, and nobody knows where each conversation stands.

## Four things that work together
- Client: the company or person who buys from you, with the address and tax ID used on documents
- Contact: the people you talk to at that client
- Deal: one sales opportunity, with a value and a stage
- Activity: calls, emails, meetings, notes and follow-ups

## What you get
One client page shows everything: open deals, quotes, invoices and a timeline of who discussed what. Whoever takes over can start immediately.$t$,180,null),
('5a3b1e01-0000-4000-8000-000000000202','5a3b1e01-0000-4000-8000-000000000002',2,'start','video',
 'เพิ่มลูกค้าและผู้ติดต่อให้ครบ','Add clients and contacts properly',
$t$## ข้อมูลที่ควรกรอกตั้งแต่แรก
- ชื่อตามที่ใช้ออกเอกสาร (ชื่อจดทะเบียน)
- เลขประจำตัวผู้เสียภาษี 13 หลัก และสาขา ถ้าลูกค้าต้องการใบกำกับภาษีเต็มรูป
- ที่อยู่สำหรับออกเอกสาร
- ผู้ติดต่อหลัก พร้อมเบอร์โทรและอีเมล

## ความยินยอมตาม PDPA
ข้อมูลผู้ติดต่อเป็นข้อมูลส่วนบุคคล บันทึกความยินยอมรับข่าวสารการตลาดไว้ในหน้าผู้ติดต่อ และส่งข่าวสารเฉพาะคนที่ยินยอมแล้วเท่านั้น

## ไม่สร้างซ้ำ
ก่อนเพิ่มลูกค้าใหม่ ค้นหาชื่อด้วย Ctrl + K ก่อนเสมอ ลูกค้าเดียวกันที่ถูกสร้างสองครั้งทำให้ยอดขายและหนี้ค้างแยกเป็นสองก้อน

> ข้อมูลภาษีที่ถูกต้องตั้งแต่หน้าลูกค้า จะถูกดึงไปใส่ในใบเสนอราคาและใบแจ้งหนี้อัตโนมัติ$t$,
$t$## Fill these in from the start
- The name used on documents (the registered name)
- The 13-digit tax ID and branch, if the client needs full tax invoices
- The billing address
- The main contact, with phone and email

## PDPA consent
Contact details are personal data. Record marketing consent on the contact, and send marketing only to people who agreed.

## Do not create duplicates
Before adding a client, always search the name with Ctrl + K. The same client created twice splits sales and unpaid balances in two.

> Correct tax details on the client flow into quotes and invoices automatically.$t$,210,null),
('5a3b1e01-0000-4000-8000-000000000203','5a3b1e01-0000-4000-8000-000000000002',3,'try','video',
 'ดีลและกิจกรรม: ติดตามงานขายไม่ให้หลุด','Deals and activities: never drop a follow-up',
$t$## ดีลเดินไปทีละขั้น
ดีลเริ่มที่ “ลูกค้าเป้าหมาย” แล้วเลื่อนไปตามขั้น เช่น ติดต่อแล้ว สำรวจความต้องการ เสนอราคา ต่อรอง จนจบที่ “ปิดการขายได้” หรือ “ไม่สำเร็จ” การเลื่อนขั้นอย่างตรงไปตรงมาทำให้ยอดคาดการณ์บนแดชบอร์ดเชื่อถือได้

## บันทึกทุกการคุยงานเป็นกิจกรรม
หลังโทรหรือประชุม ให้บันทึกกิจกรรมสั้น ๆ: คุยอะไร ลูกค้าต้องการอะไร และขั้นต่อไปคืออะไร ตั้งวันนัดติดตาม แล้วระบบจะเตือนเมื่อถึงกำหนด

1. เปิดหน้าลูกค้าหรือดีล
2. เพิ่มกิจกรรม เลือกประเภท เช่น โทร ประชุม หรือโน้ต
3. เขียนสรุป 2–3 บรรทัด และวันติดตามครั้งถัดไป

> กฎง่าย ๆ: ทุกดีลที่ยังเปิดอยู่ ต้องมีนัดติดตามครั้งถัดไปเสมอ$t$,
$t$## Deals move stage by stage
A deal starts as a lead and moves through stages such as contacted, discovery, proposal and negotiation, ending as won or lost. Moving deals honestly keeps the dashboard forecast trustworthy.

## Log every conversation as an activity
After a call or meeting, log a short activity: what you discussed, what the client needs and the next step. Set a follow-up date and the system reminds you when it is due.

1. Open the client or the deal
2. Add an activity and choose its type, such as call, meeting or note
3. Write a two- or three-line summary and the next follow-up date

> A simple rule: every open deal always has a next follow-up.$t$,210,null),
('5a3b1e01-0000-4000-8000-000000000204','5a3b1e01-0000-4000-8000-000000000002',4,'try','quiz',
 'แบบทดสอบ: ลูกค้าและการขาย','Quiz: clients and sales',
 'ตอบ 5 ข้อ ได้ 4 ข้อขึ้นไปถือว่าผ่าน','Answer 5 questions; 4 or more passes.',150,null),
('5a3b1e01-0000-4000-8000-000000000205','5a3b1e01-0000-4000-8000-000000000002',5,'apply','practice',
 'สร้างดีลจริง 1 รายการ','Create one real deal',
$t$เลือกโอกาสขายที่กำลังคุยอยู่จริง แล้วสร้างเป็นดีล

1. กด “ไปสร้างดีล”
2. เลือกลูกค้า ตั้งชื่อดีลให้รู้ว่าขายอะไร ใส่มูลค่าโดยประมาณ และขั้นปัจจุบัน
3. บันทึก แล้วกลับมากด “ตรวจผล”$t$,
$t$Pick a sales opportunity you are really working on and create it as a deal.

1. Press “Create a deal”
2. Choose the client, name the deal after what you are selling, enter an estimated value and the current stage
3. Save, then come back and press “Check”$t$,300,'first_deal'),
('5a3b1e01-0000-4000-8000-000000000206','5a3b1e01-0000-4000-8000-000000000002',6,'apply','practice',
 'บันทึกการคุยงานจริงเป็นกิจกรรม','Log a real conversation as an activity',
$t$นึกถึงการโทรหรือประชุมกับลูกค้าครั้งล่าสุด แล้วบันทึกเป็นกิจกรรม

1. เปิดหน้าลูกค้ารายนั้น
2. เพิ่มกิจกรรม สรุปสิ่งที่คุยและขั้นต่อไป พร้อมวันนัดติดตาม
3. กลับมากด “ตรวจผล”$t$,
$t$Think of your last call or meeting with a client and log it as an activity.

1. Open that client's page
2. Add an activity with what you discussed, the next step and a follow-up date
3. Come back and press “Check”$t$,240,'first_activity'),
-- 3. Quote to invoice
('5a3b1e01-0000-4000-8000-000000000301','5a3b1e01-0000-4000-8000-000000000003',1,'start','video',
 'เส้นทางเอกสารขาย ตั้งแต่เสนอราคาจนรับเงิน','The sales document path, from quote to payment',
$t$เอกสารขายใน obserp ต่อกันเป็นเส้นเดียว ข้อมูลจึงถูกพิมพ์ครั้งเดียวแล้วส่งต่อ ไม่ต้องคัดลอกซ้ำ

1. ใบเสนอราคา (ร่าง) สร้างและตรวจภายในทีม
2. ส่งให้ลูกค้า สถานะเป็น “ส่งแล้ว”
3. ลูกค้าตอบรับ บันทึกเป็น “อนุมัติแล้ว” หรือ “ปฏิเสธ” ถ้าเกินวันยืนราคาจะ “หมดอายุ”
4. แปลงใบเสนอราคาที่อนุมัติแล้วเป็นใบแจ้งหนี้
5. รับชำระเงินและออกใบเสร็จ

## ทำไมต้องตามขั้นตอน
ใบเสนอราคาที่ส่งแล้วแก้ย้อนหลังไม่ได้ เพื่อให้ตัวเลขที่ลูกค้าเห็นกับในระบบตรงกันเสมอ ถ้าต้องเปลี่ยนราคา ให้ทำฉบับใหม่

> การแปลงเป็นใบแจ้งหนี้เป็นงานของเจ้าของหรือผู้ดูแลองค์กร เพราะเป็นจุดที่เริ่มมีภาระทางบัญชี$t$,
$t$Sales documents in obserp form one path, so data is typed once and carried forward instead of copied.

1. A draft quote is written and checked inside the team
2. It is sent to the client and becomes “sent”
3. The client answers: record it as “accepted” or “declined”; past its validity it “expires”
4. An accepted quote is converted into an invoice
5. Payment is recorded and a receipt issued

## Why the steps matter
A sent quote cannot be edited afterwards, so what the client saw always matches the system. If the price changes, make a new quote.

> Converting to an invoice is for workspace owners and admins, because that is where accounting obligations begin.$t$,210,null),
('5a3b1e01-0000-4000-8000-000000000302','5a3b1e01-0000-4000-8000-000000000003',2,'start','video',
 'ทำใบเสนอราคาให้ถูกตั้งแต่แรก','Write the quote right the first time',
$t$## สิ่งที่ต้องมีในใบเสนอราคา
- ลูกค้า: เลือกจากรายชื่อ ที่อยู่และเลขผู้เสียภาษีจะมาเอง
- รายการ: ชื่อสินค้าหรือบริการ จำนวน หน่วย และราคาต่อหน่วย
- ส่วนลด ถ้ามี
- ภาษีมูลค่าเพิ่ม 7% ระบบคำนวณให้จากรายการ
- วันยืนราคา และเงื่อนไขการชำระเงิน

## ภาษีหัก ณ ที่จ่าย
งานบริการที่ลูกค้าเป็นนิติบุคคลมักหักภาษี ณ ที่จ่าย (เช่น 3% สำหรับค่าบริการ) แจ้งลูกค้าในเงื่อนไขให้ชัดเจน ยอดที่จะได้รับจริงจะน้อยกว่ายอดรวม

## ตรวจก่อนส่ง
1. ชื่อและที่อยู่ลูกค้าถูกต้อง
2. จำนวนเงินรวมตรงกับที่คุยไว้
3. วันยืนราคาสมเหตุสมผล เช่น 30 วัน

> เปิดตัวอย่าง PDF ดูก่อนส่งทุกครั้ง ลูกค้าเห็นแบบเดียวกันนั้น$t$,
$t$## What a quote needs
- Client: pick from the list; address and tax ID fill in
- Lines: product or service, quantity, unit and unit price
- Any discount
- 7% VAT, calculated from the lines
- How long the price is valid, and payment terms

## Withholding tax
Corporate clients often withhold tax on services (for example 3% on service fees). Say so clearly in the terms: the amount you actually receive is lower than the total.

## Check before sending
1. The client's name and address are right
2. The total matches what you agreed
3. The validity is reasonable, such as 30 days

> Always open the PDF preview before sending. That is exactly what the client sees.$t$,240,null),
('5a3b1e01-0000-4000-8000-000000000303','5a3b1e01-0000-4000-8000-000000000003',3,'try','video',
 'จากใบเสนอราคาที่อนุมัติ สู่ใบแจ้งหนี้','From an accepted quote to an invoice',
$t$เมื่อลูกค้าตอบรับ เปิดใบเสนอราคาแล้วบันทึกว่า “อนุมัติแล้ว” จากนั้นเจ้าของหรือผู้ดูแลกด “แปลงเป็นใบแจ้งหนี้”

## แปลงได้หลายแบบ
- ทั้งใบ: ทุกรายการไปอยู่ในใบแจ้งหนี้เดียว
- บางรายการหรือบางจำนวน: สำหรับงานที่ส่งมอบเป็นงวด
- เงินมัดจำ: เป็นจำนวนเงินหรือเป็นเปอร์เซ็นต์ของยอดรวม

ระบบผูกใบแจ้งหนี้กับใบเสนอราคาต้นทางไว้ จึงเห็นได้ว่าเรียกเก็บไปแล้วเท่าไร เหลืออีกเท่าไร

## หลังออกใบแจ้งหนี้
ส่งใบแจ้งหนี้ให้ลูกค้า ติดตามจากรายการค้างชำระ และเมื่อได้รับเงินให้บันทึกการชำระเพื่อออกใบเสร็จ ถ้าออกผิด ให้ยกเลิกใบแจ้งหนี้แทนการแก้ไข ประวัติจะถูกเก็บไว้ครบ$t$,
$t$When the client agrees, open the quote and record it as accepted. Then an owner or admin presses “Convert to invoice”.

## Ways to convert
- Whole quote: every line on one invoice
- Some lines or quantities: for work delivered in stages
- Deposit: a fixed amount or a percentage of the total

The invoice stays linked to its quote, so you can see how much has been billed and how much is left.

## After the invoice
Send it to the client, follow it in the outstanding list, and record the payment when it arrives to issue a receipt. If an invoice is wrong, cancel it instead of editing it; the history is kept.$t$,210,null),
('5a3b1e01-0000-4000-8000-000000000304','5a3b1e01-0000-4000-8000-000000000003',4,'try','quiz',
 'แบบทดสอบ: ใบเสนอราคาและใบแจ้งหนี้','Quiz: quotes and invoices',
 'ตอบ 5 ข้อ ได้ 4 ข้อขึ้นไปถือว่าผ่าน','Answer 5 questions; 4 or more passes.',150,null),
('5a3b1e01-0000-4000-8000-000000000305','5a3b1e01-0000-4000-8000-000000000003',5,'apply','practice',
 'ทำใบเสนอราคาจริง 1 ใบ','Write one real quote',
$t$ทำใบเสนอราคาให้ลูกค้าจริง (เก็บเป็นฉบับร่างไว้ก่อนได้ ยังไม่ต้องส่ง)

1. กด “ไปสร้างใบเสนอราคา”
2. เลือกลูกค้า เพิ่มรายการอย่างน้อย 1 รายการ ตรวจ VAT และยอดรวม
3. บันทึก แล้วกลับมากด “ตรวจผล”$t$,
$t$Write a quote for a real client (keeping it as a draft is fine; you do not have to send it yet).

1. Press “Create a quote”
2. Choose the client, add at least one line, and check the VAT and total
3. Save, then come back and press “Check”$t$,420,'first_quote'),
-- 4. Expense claims
('5a3b1e01-0000-4000-8000-000000000401','5a3b1e01-0000-4000-8000-000000000004',1,'start','video',
 'การเบิกค่าใช้จ่ายทำงานอย่างไร','How expense claims work',
$t$เมื่อคุณจ่ายเงินส่วนตัวไปเพื่องานของบริษัท เช่น ค่าเดินทาง ค่าที่พัก หรือค่าอุปกรณ์ ให้เบิกคืนผ่านใบเบิกค่าใช้จ่าย

## เส้นทางของใบเบิก
1. ร่าง: คุณสร้างใบเบิกและเพิ่มรายการที่จ่ายไป
2. ส่งอนุมัติ: ใบเบิกไปที่หัวหน้าผู้อนุมัติที่กำหนดไว้ให้คุณ
3. อนุมัติหรือไม่อนุมัติ: ถ้าไม่อนุมัติ คุณจะเห็นเหตุผลและแก้ไขส่งใหม่ได้
4. จ่ายแล้ว: ฝ่ายการเงินโอนเงินคืนและบันทึกในระบบ

## ผู้อนุมัติ
เจ้าของหรือผู้ดูแลกำหนดผู้อนุมัติให้แต่ละคนในหน้าฝ่ายบุคคล ไม่มีใครอนุมัติใบเบิกของตัวเองได้ ถ้าส่งไม่ได้เพราะยังไม่มีผู้อนุมัติ ให้แจ้งผู้ดูแล

> เบิกให้เร็วหลังจ่าย ใบเสร็จยังอยู่ครบ และบัญชีปิดงบได้ตรงเดือน$t$,
$t$When you pay for company work with your own money, such as travel, hotels or equipment, claim it back with an expense claim.

## A claim's path
1. Draft: you create the claim and add what you paid
2. Submitted: it goes to the approver assigned to you
3. Approved or rejected: if rejected you see the reason and can fix and resubmit it
4. Paid: finance transfers the money back and records it

## Approvers
Owners or admins assign each person's approver on the HR page. Nobody can approve their own claim. If you cannot submit because no approver is set, tell an administrator.

> Claim soon after paying: receipts are still at hand and the books close on time.$t$,180,null),
('5a3b1e01-0000-4000-8000-000000000402','5a3b1e01-0000-4000-8000-000000000004',2,'start','video',
 'กรอกรายการและแนบใบเสร็จให้ผ่านในครั้งเดียว','Fill in lines and receipts so it passes first time',
$t$## แต่ละรายการต้องมี
- วันที่จ่าย
- หมวดหมู่ เช่น เดินทาง อาหาร หรืออุปกรณ์
- จำนวนเงิน (บาท)
- รายละเอียดสั้น ๆ ว่าจ่ายเพื่องานอะไร
- โปรเจกต์ ถ้าค่าใช้จ่ายนี้จะเรียกเก็บต่อจากลูกค้า

## สแกนใบเสร็จ
ใช้ “สแกนใบเสร็จ” เพื่อให้ระบบอ่านวันที่และจำนวนเงินจากรูปถ่ายให้ การอ่านทำบนเครื่องของบริษัท และเป็นเพียงข้อเสนอ ตรวจตัวเลขกับใบเสร็จจริงทุกครั้งก่อนบันทึก

## ก่อนกดส่ง
1. มีอย่างน้อย 1 รายการ
2. ยอดรวมตรงกับใบเสร็จทั้งหมด
3. รายละเอียดอ่านแล้วผู้อนุมัติเข้าใจทันทีโดยไม่ต้องถาม

> “ค่าแท็กซี่ไปประชุมลูกค้า ABC เรื่องติดตั้งระบบ” ดีกว่า “ค่าเดินทาง” เสมอ$t$,
$t$## Each line needs
- The date you paid
- A category, such as travel, meals or equipment
- The amount in baht
- A short description of what the work was
- The project, if the cost will be billed on to a client

## Scan the receipt
Use “Scan receipt” to read the date and amount from a photo. Reading happens on the company's machine and is only a suggestion: always compare the numbers with the real receipt before saving.

## Before you submit
1. There is at least one line
2. The total matches all the receipts
3. An approver understands each description without asking

> “Taxi to client ABC's installation meeting” always beats “travel”.$t$,210,null),
('5a3b1e01-0000-4000-8000-000000000403','5a3b1e01-0000-4000-8000-000000000004',3,'try','quiz',
 'แบบทดสอบ: การเบิกค่าใช้จ่าย','Quiz: expense claims',
 'ตอบ 4 ข้อ ได้ 3 ข้อขึ้นไปถือว่าผ่าน','Answer 4 questions; 3 or more passes.',120,null),
('5a3b1e01-0000-4000-8000-000000000404','5a3b1e01-0000-4000-8000-000000000004',4,'apply','practice',
 'สร้างใบเบิกจริง 1 ใบ','Create one real expense claim',
$t$ถ้ามีค่าใช้จ่ายที่สำรองจ่ายไปและยังไม่ได้เบิก ให้เบิกตอนนี้เลย

1. กด “ไปเบิกค่าใช้จ่าย” แล้วสร้างใบเบิก
2. เพิ่มรายการพร้อมใบเสร็จ
3. ส่งอนุมัติ (หรือเก็บเป็นร่างไว้ก่อนก็ได้) แล้วกลับมากด “ตรวจผล”$t$,
$t$If you paid for something and have not claimed it yet, claim it now.

1. Press “Submit an expense” and create a claim
2. Add the lines with receipts
3. Submit it (or keep it as a draft for now), then come back and press “Check”$t$,300,'first_expense'),
-- 5. AI basics
('5a3b1e01-0000-4000-8000-000000000501','5a3b1e01-0000-4000-8000-000000000005',1,'start','video',
 'AI คืออะไร ทำอะไรได้ และทำอะไรไม่ได้','What AI is, and what it can and cannot do',
$t$AI ที่เราคุยด้วยเป็นภาษา เช่น ระบบแชท เรียกว่าโมเดลภาษาขนาดใหญ่ (LLM) มันเรียนรู้จากข้อความจำนวนมหาศาล แล้วเดาคำถัดไปที่น่าจะถูกต้องที่สุด จึงเขียนได้ลื่นไหลเหมือนคน

## งานที่ AI ช่วยได้ดี
- ร่างอีเมล ข้อความติดตามลูกค้า และสรุปการประชุม
- สรุปเอกสารยาว หรือดึงประเด็นสำคัญ
- แปลไทย–อังกฤษ และปรับภาษาให้สุภาพหรือกระชับ
- อ่านเอกสารจากรูปถ่าย (OCR) แล้วเตรียมข้อมูลให้กรอก

## สิ่งที่ต้องระวัง
- AI ตอบผิดได้อย่างมั่นใจ เรียกว่า “หลอน” (hallucination) โดยเฉพาะตัวเลข ชื่อ และข้อกฎหมาย
- AI ไม่รู้ข้อมูลของบริษัท เว้นแต่ระบบจะส่งข้อมูลนั้นให้
- AI ไม่ได้รับผิดชอบงานแทนคุณ คนที่กดส่งคือผู้รับผิดชอบ

> คิดว่า AI เป็นผู้ช่วยมือใหม่ที่ขยันมาก: ให้ร่างได้ แต่ต้องตรวจก่อนใช้ทุกครั้ง$t$,
$t$The AI you chat with in plain language is a large language model (LLM). It learned from an enormous amount of text and predicts the most likely next words, which is why it writes fluently, like a person.

## Where AI helps
- Drafting emails, client follow-ups and meeting notes
- Summarizing long documents or pulling out key points
- Translating Thai–English and making text more polite or concise
- Reading documents from photos (OCR) and preparing the data to enter

## What to watch out for
- AI can be confidently wrong, called “hallucination”, especially with numbers, names and legal points
- AI knows nothing about your company unless the system gives it that data
- AI does not take responsibility for you: whoever presses send is responsible

> Think of AI as a very keen new assistant: let it draft, but check everything before you use it.$t$,240,null),
('5a3b1e01-0000-4000-8000-000000000502','5a3b1e01-0000-4000-8000-000000000005',2,'start','video',
 'เขียนคำสั่ง (prompt) ให้ได้งานจริง','Write prompts that get real work done',
$t$คำสั่งที่ดีบอกให้ครบเหมือนสั่งงานเพื่อนร่วมงานคนใหม่ จำง่าย ๆ ด้วย 5 ส่วน

1. บทบาท: “ช่วยในฐานะเซลส์ B2B ที่สุภาพ”
2. งาน: “ร่างอีเมลติดตามใบเสนอราคา”
3. บริบท: “ลูกค้าคือบริษัท ABC ส่งใบเสนอราคาไปเมื่อวันจันทร์ ยังไม่ตอบ”
4. รูปแบบ: “ไม่เกิน 5 บรรทัด ภาษาไทย ลงท้ายด้วยคำถามนัดคุย”
5. ตัวอย่าง: แนบอีเมลที่เคยเขียนแล้วชอบ ให้ AI เลียนแบบน้ำเสียง

## ปรับต่อได้เรื่อย ๆ
ถ้าผลยังไม่ตรง ไม่ต้องเริ่มใหม่ บอกสิ่งที่อยากเปลี่ยน เช่น “สั้นกว่านี้” “เป็นกันเองขึ้น” หรือ “เพิ่มวันที่ส่งมอบ”

## สิ่งที่ไม่ควรใส่
ข้อมูลส่วนบุคคลหรือความลับที่งานนี้ไม่จำเป็นต้องใช้ เช่น เลขบัตรประชาชน หรือเงินเดือนพนักงาน

> คำสั่งยาวขึ้นนิดเดียว แต่ได้งานที่ใช้ได้เลย คุ้มกว่าแก้หลายรอบ$t$,
$t$A good prompt says everything you would tell a new colleague. Remember five parts:

1. Role: “Act as a polite B2B salesperson”
2. Task: “Draft a follow-up email about a quote”
3. Context: “The client is ABC Co.; we sent the quote on Monday and have not heard back”
4. Format: “At most five lines, in Thai, ending with a question proposing a call”
5. Example: paste an email you liked so the AI copies its tone

## Keep refining
If the result is not right, do not start over. Say what to change: “shorter”, “friendlier”, “add the delivery date”.

## What to leave out
Personal or confidential data the task does not need, such as ID card numbers or staff salaries.

> A slightly longer prompt that gives usable work beats many rounds of fixing.$t$,240,null),
('5a3b1e01-0000-4000-8000-000000000503','5a3b1e01-0000-4000-8000-000000000005',3,'try','video',
 'ใช้ ERP AI ของ obserp กับข้อมูลบริษัท','Use obserp''s ERP AI with your company data',
$t$ERP AI (เมนู “แชท AI องค์กร”) ต่างจากแชท AI ทั่วไปตรงที่มันตอบจากข้อมูลในระบบของบริษัท และเห็นเฉพาะข้อมูลที่คุณมีสิทธิ์เห็นเท่านั้น

## ตัวอย่างคำถามที่ใช้ได้จริง
- “ดีลไหนที่ยังไม่มีนัดติดตามบ้าง”
- “สรุปความเคลื่อนไหวของลูกค้า ABC เดือนนี้”
- “ใบแจ้งหนี้ที่เกินกำหนดชำระมีอะไรบ้าง”
- “ช่วยร่างข้อความติดตามลูกค้ารายนี้จากกิจกรรมล่าสุด”

## ความสามารถอื่น
- ผู้ช่วย AI (AI agents) สำหรับงานเฉพาะทาง พร้อมการอนุมัติก่อนทำงานสำคัญ
- คลังความรู้: ความจำส่วนตัวที่คุณยืนยันแล้ว ตรวจแก้หรือลบได้
- ร่างบิลและสมุดรายวันจากเอกสาร OCR ให้นักบัญชีตรวจ

## ทำงานบนเครื่องของบริษัท
AI ของ obserp รันบนเครื่องของบริษัท ไม่มีการส่งข้อมูลไปคลาวด์สำรอง ผู้ดูแลเป็นคนเลือกดาวน์โหลดโมเดลเอง ผลลัพธ์ทุกอย่างเป็นข้อเสนอให้คนตรวจก่อนใช้

> ถามให้เจาะจง ระบุชื่อลูกค้า ช่วงเวลา หรือเลขเอกสาร จะได้คำตอบที่แม่นกว่า$t$,
$t$ERP AI (the “ERP AI” menu) differs from a general chatbot: it answers from your company's data in the system, and it only sees what you are allowed to see.

## Questions that work
- “Which deals have no follow-up scheduled?”
- “Summarize what happened with client ABC this month”
- “Which invoices are overdue?”
- “Draft a follow-up message for this client from the latest activity”

## More it can do
- AI agents for specific jobs, with approval before important actions
- Knowledge: private memories you confirmed, which you can edit or delete
- Bill and journal drafts from OCR'd documents for an accountant to review

## It runs on the company's machine
obserp's AI runs on your company's computer with no cloud fallback; administrators choose which models to download. Everything it produces is a suggestion for a person to check.

> Be specific: name the client, the period or the document number for sharper answers.$t$,270,null),
('5a3b1e01-0000-4000-8000-000000000504','5a3b1e01-0000-4000-8000-000000000005',4,'try','video',
 'ใช้ AI อย่างปลอดภัย และเป็นส่วนตัว','Use AI safely and privately',
$t$## ข้อมูลส่วนบุคคล (PDPA)
ชื่อ เบอร์โทร อีเมล เลขบัตรประชาชน และข้อมูลสุขภาพ เป็นข้อมูลส่วนบุคคล ห้ามคัดลอกไปใส่ในบริการ AI สาธารณะบนอินเทอร์เน็ต เพราะข้อมูลออกนอกบริษัทและอาจถูกเก็บไว้ ใช้ ERP AI ในระบบแทน ซึ่งทำงานบนเครื่องของบริษัทและเคารพสิทธิ์การเข้าถึง

## ตรวจก่อนใช้ทุกครั้ง
1. ตัวเลข: ยอดเงิน วันที่ และจำนวน ตรงกับเอกสารจริงหรือไม่
2. ชื่อ: ชื่อลูกค้าและผู้ติดต่อถูกต้องหรือไม่
3. คำมั่นสัญญา: AI ไม่ได้ให้สัญญาเรื่องราคาหรือวันส่งที่บริษัทไม่ได้ตกลง

## ระวังคำสั่งแฝง
เอกสารหรืออีเมลจากภายนอกอาจซ่อนข้อความที่สั่งให้ AI ทำสิ่งอื่น ถ้า AI เสนอให้ทำอะไรแปลก ๆ เช่น ส่งข้อมูลออกไปข้างนอก ให้หยุดและแจ้งผู้ดูแล

## งานที่ต้องให้คนตัดสินใจ
การอนุมัติเงิน ภาษี สัญญา และเรื่องบุคคล ใช้ AI ช่วยเตรียมข้อมูลได้ แต่คนต้องเป็นผู้ตัดสินใจ

> หลักเดียวที่ต้องจำ: ถ้าไม่กล้าส่งข้อความนี้ให้คนนอกบริษัทอ่าน ก็อย่าส่งให้ AI ภายนอก$t$,
$t$## Personal data (PDPA)
Names, phone numbers, emails, ID card numbers and health details are personal data. Never paste them into public AI services on the internet: the data leaves the company and may be kept. Use the ERP AI in the system instead; it runs on the company's machine and respects access rights.

## Check before every use
1. Numbers: do amounts, dates and quantities match the real documents?
2. Names: are client and contact names right?
3. Promises: the AI has not promised prices or dates the company did not agree to

## Watch for hidden instructions
Documents or emails from outside can hide text telling the AI to do something else. If the AI suggests something odd, such as sending data outside, stop and tell an administrator.

## Decisions stay with people
Approving money, tax, contracts and people matters: AI may prepare the information, but a person decides.

> One rule to remember: if you would not send it to someone outside the company, do not send it to an outside AI.$t$,240,null),
('5a3b1e01-0000-4000-8000-000000000505','5a3b1e01-0000-4000-8000-000000000005',5,'try','quiz',
 'แบบทดสอบ: AI เบื้องต้น','Quiz: AI basics',
 'ตอบ 5 ข้อ ได้ 4 ข้อขึ้นไปถือว่าผ่าน','Answer 5 questions; 4 or more passes.',150,null),
('5a3b1e01-0000-4000-8000-000000000506','5a3b1e01-0000-4000-8000-000000000005',6,'apply','practice',
 'ให้ AI ช่วยร่างโน้ตติดตามลูกค้า แล้วบันทึกจริง','Let AI draft a follow-up note, then log it',
$t$ใช้ AI กับงานจริงหนึ่งชิ้น

1. เปิดเมนู “แชท AI องค์กร” แล้วขอให้ช่วยสรุปหรือร่างโน้ตติดตามลูกค้าที่คุณดูแล โดยใช้หลัก 5 ส่วนจากบทก่อน
2. อ่านตรวจ แก้ตัวเลขและชื่อให้ถูกต้อง
3. เปิดหน้าลูกค้ารายนั้น แล้วบันทึกโน้ตเป็นกิจกรรม
4. กลับมากด “ตรวจผล”

> ถ้าเมนู AI ยังไม่เปิดให้คุณ ให้ร่างเองตามหลัก 5 ส่วน แล้วบันทึกเป็นกิจกรรมได้เช่นกัน$t$,
$t$Use AI on one real piece of work.

1. Open the “ERP AI” menu and ask it to summarize or draft a follow-up note for a client you handle, using the five-part prompt from the earlier lesson
2. Read it and fix any numbers and names
3. Open that client's page and log the note as an activity
4. Come back and press “Check”

> If the AI menu is not enabled for you, draft it yourself with the five parts and log it as an activity.$t$,420,'first_activity');

insert into public.learning_quiz_questions(lesson_id,sort,prompt_th,prompt_en,choices_th,choices_en,correct_choice,explanation_th,explanation_en) values
-- Getting started
('5a3b1e01-0000-4000-8000-000000000104',1,'เมื่อใช้แอปเดสก์ท็อป ข้อมูลของบริษัทเก็บอยู่ที่ไหน','With the desktop app, where is the company''s data kept?',
 array['บนเครื่องของบริษัทเอง','บนคลาวด์ของผู้ให้บริการ','ในอีเมลของเจ้าของ'],array['On the company''s own machine','On the vendor''s cloud','In the owner''s email'],0,
 'ฐานข้อมูล ไฟล์ และ AI ทำงานบนเครื่องของบริษัท','The database, files and AI run on the company''s machine.'),
('5a3b1e01-0000-4000-8000-000000000104',2,'วิธีที่เร็วที่สุดในการไปหน้าลูกค้ารายหนึ่งคืออะไร','What is the fastest way to open a particular client?',
 array['เลื่อนหาในเมนูทีละหน้า','กด Ctrl + K แล้วพิมพ์ชื่อลูกค้า','ขอให้ผู้ดูแลส่งลิงก์ให้'],array['Scroll through the menus page by page','Press Ctrl + K and type the client''s name','Ask an administrator for a link'],1,
 'Ctrl + K (⌘ + K บน Mac) ค้นหาได้ทั้งเมนู ลูกค้า และเอกสาร','Ctrl + K (⌘ + K on a Mac) searches menus, clients and documents.'),
('5a3b1e01-0000-4000-8000-000000000104',3,'ถ้าหาเมนูที่ต้องใช้ไม่เจอ ควรทำอย่างไร','A menu you need is missing. What should you do?',
 array['ใช้บัญชีของเพื่อนร่วมงาน','ถามผู้ดูแลองค์กรเรื่องสิทธิ์','ติดตั้งแอปใหม่'],array['Use a colleague''s account','Ask a workspace administrator about access','Reinstall the app'],1,
 'เมนูแสดงตามบทบาท ผู้ดูแลเพิ่มสิทธิ์ให้ได้ และห้ามใช้บัญชีร่วมกัน','Menus follow your role; an administrator can grant access. Never share accounts.'),
('5a3b1e01-0000-4000-8000-000000000104',4,'บทบาทใดต้องเปิดการยืนยันตัวตนสองขั้นตอน','Which roles must use two-step verification?',
 array['เฉพาะสมาชิกทั่วไป','เจ้าของ ผู้ดูแล และฝ่ายการเงิน','ไม่มีใครต้องเปิด'],array['Only regular members','Owners, admins and finance roles','Nobody'],1,
 'บทบาทที่เข้าถึงการตั้งค่าและการเงินต้องปลอดภัยเป็นพิเศษ','Roles with settings and money access need extra protection.'),
-- Clients
('5a3b1e01-0000-4000-8000-000000000204',1,'ข้อใดคือ “ดีล”','Which of these is a “deal”?',
 array['บริษัทที่ซื้อจากเรา','โอกาสขายหนึ่งครั้ง มีมูลค่าและขั้นตอน','บันทึกการโทรหนึ่งครั้ง'],array['A company that buys from us','One sales opportunity with a value and a stage','One logged phone call'],1,
 'ลูกค้าคือบริษัท ดีลคือโอกาสขาย ส่วนการโทรคือกิจกรรม','The client is the company, the deal is the opportunity, the call is an activity.'),
('5a3b1e01-0000-4000-8000-000000000204',2,'ก่อนเพิ่มลูกค้าใหม่ควรทำอะไรก่อน','What should you do before adding a new client?',
 array['ค้นหาก่อนว่ามีอยู่แล้วหรือไม่','สร้างใหม่ได้เลยทุกครั้ง','ถามลูกค้าว่าเคยซื้อหรือไม่'],array['Search whether they already exist','Always create a new one','Ask the client whether they bought before'],0,
 'ลูกค้าซ้ำทำให้ยอดขายและหนี้ค้างแยกเป็นสองก้อน','Duplicates split sales and balances in two.'),
('5a3b1e01-0000-4000-8000-000000000204',3,'ข้อมูลใดจำเป็นถ้าลูกค้าต้องการใบกำกับภาษีเต็มรูป','What is needed if the client wants full tax invoices?',
 array['สีประจำบริษัท','เลขผู้เสียภาษี 13 หลัก สาขา และที่อยู่','วันเกิดของผู้ติดต่อ'],array['The company colours','The 13-digit tax ID, branch and address','The contact''s birthday'],1,
 'ข้อมูลภาษีจากหน้าลูกค้าถูกดึงไปใส่ในเอกสารให้อัตโนมัติ','Tax details on the client flow into documents automatically.'),
('5a3b1e01-0000-4000-8000-000000000204',4,'หลังโทรคุยกับลูกค้า ควรทำอะไร','What should you do after a call with a client?',
 array['จำไว้ในใจ','บันทึกกิจกรรมพร้อมขั้นต่อไปและวันนัดติดตาม','ส่งไลน์บอกหัวหน้าอย่างเดียว'],array['Keep it in your head','Log an activity with the next step and a follow-up date','Only message your manager'],1,
 'กิจกรรมทำให้ทั้งทีมเห็นประวัติ และระบบเตือนเมื่อถึงวันติดตาม','Activities show the team the history, and the system reminds you on the follow-up date.'),
('5a3b1e01-0000-4000-8000-000000000204',5,'ส่งข่าวสารการตลาดให้ผู้ติดต่อได้เมื่อใด','When may you send marketing to a contact?',
 array['เมื่อมีอีเมลของเขา','เมื่อเขาให้ความยินยอมตาม PDPA แล้ว','ได้ทุกเมื่อ'],array['Whenever you have their email','Once they have given PDPA consent','Any time'],1,
 'บันทึกความยินยอมไว้ในหน้าผู้ติดต่อ และส่งเฉพาะคนที่ยินยอม','Record consent on the contact and send only to those who agreed.'),
-- Quotes
('5a3b1e01-0000-4000-8000-000000000304',1,'ใบเสนอราคาที่ส่งให้ลูกค้าแล้ว ต้องการเปลี่ยนราคา ควรทำอย่างไร','A sent quote needs a new price. What do you do?',
 array['แก้ไขใบเดิม','ทำใบเสนอราคาฉบับใหม่','ลบใบเดิมทิ้ง'],array['Edit the original','Make a new quote','Delete the original'],1,
 'ใบที่ส่งแล้วแก้ย้อนหลังไม่ได้ ตัวเลขที่ลูกค้าเห็นจึงตรงกับในระบบเสมอ','Sent quotes cannot be edited, so what the client saw always matches the system.'),
('5a3b1e01-0000-4000-8000-000000000304',2,'ใครแปลงใบเสนอราคาเป็นใบแจ้งหนี้ได้','Who can convert a quote into an invoice?',
 array['สมาชิกทุกคน','เจ้าของหรือผู้ดูแลองค์กร','ลูกค้า'],array['Every member','Workspace owners or admins','The client'],1,
 'เป็นจุดที่เริ่มมีภาระทางบัญชี จึงจำกัดสิทธิ์ไว้','That is where accounting obligations begin, so access is limited.'),
('5a3b1e01-0000-4000-8000-000000000304',3,'ใบเสนอราคาต้องอยู่ในสถานะใดจึงแปลงเป็นใบแจ้งหนี้ได้','Which status must a quote have before it can become an invoice?',
 array['ร่าง','อนุมัติแล้ว','หมดอายุ'],array['Draft','Accepted','Expired'],1,
 'ลูกค้าต้องตอบรับก่อน แล้วบันทึกเป็นอนุมัติแล้ว','The client must agree first, recorded as accepted.'),
('5a3b1e01-0000-4000-8000-000000000304',4,'งานส่งมอบเป็นงวด ควรแปลงใบเสนอราคาอย่างไร','Work is delivered in stages. How do you convert the quote?',
 array['แปลงบางรายการหรือบางจำนวน หรือเป็นเงินมัดจำ','ต้องแปลงทั้งใบเสมอ','พิมพ์ใบแจ้งหนี้ใหม่เอง'],array['Convert some lines or quantities, or a deposit','Always convert the whole quote','Type a new invoice by hand'],0,
 'ระบบผูกกับใบเสนอราคาต้นทาง จึงเห็นยอดที่เรียกเก็บแล้วและที่เหลือ','It stays linked to the quote, so billed and remaining amounts are visible.'),
('5a3b1e01-0000-4000-8000-000000000304',5,'ใบแจ้งหนี้ออกผิด ควรทำอย่างไร','An invoice was issued with a mistake. What do you do?',
 array['ยกเลิกใบแจ้งหนี้ แล้วออกใหม่','แก้ไขตัวเลขในใบเดิม','ปล่อยไว้'],array['Cancel it and issue a new one','Edit the numbers in place','Leave it'],0,
 'การยกเลิกเก็บประวัติไว้ครบ ตรวจสอบย้อนหลังได้','Cancelling keeps the full history for audit.'),
-- Expenses
('5a3b1e01-0000-4000-8000-000000000403',1,'ใครอนุมัติใบเบิกของคุณ','Who approves your expense claim?',
 array['ตัวคุณเอง','ผู้อนุมัติที่ผู้ดูแลกำหนดไว้ให้คุณ','ใครก็ได้ในบริษัท'],array['You','The approver an administrator assigned to you','Anyone in the company'],1,
 'ไม่มีใครอนุมัติใบเบิกของตัวเองได้','Nobody can approve their own claim.'),
('5a3b1e01-0000-4000-8000-000000000403',2,'ใบเบิกถูกไม่อนุมัติ จะเกิดอะไรขึ้น','Your claim is rejected. What happens?',
 array['ต้องเริ่มใหม่ทั้งหมด','เห็นเหตุผล แล้วแก้ไขส่งใหม่ได้','ไม่มีทางเบิกได้อีก'],array['You start over from scratch','You see the reason and can fix and resubmit it','It can never be claimed'],1,
 'ผู้อนุมัติต้องระบุเหตุผล รายการที่บันทึกไว้ยังอยู่ครบ','The approver gives a reason; your saved lines stay.'),
('5a3b1e01-0000-4000-8000-000000000403',3,'ผลจาก “สแกนใบเสร็จ” ควรใช้อย่างไร','How should you use the result of “Scan receipt”?',
 array['เชื่อได้ทันทีไม่ต้องตรวจ','ตรวจตัวเลขกับใบเสร็จจริงก่อนบันทึก','ห้ามใช้'],array['Trust it without checking','Check the numbers against the real receipt before saving','Never use it'],1,
 'OCR เป็นข้อเสนอ คนต้องตรวจก่อนใช้','OCR is a suggestion; a person checks it.'),
('5a3b1e01-0000-4000-8000-000000000403',4,'รายละเอียดรายการแบบใดดีที่สุด','Which line description is best?',
 array['ค่าเดินทาง','ค่าแท็กซี่ไปประชุมลูกค้า ABC เรื่องติดตั้งระบบ','จ่ายแล้ว'],array['Travel','Taxi to client ABC''s installation meeting','Paid'],1,
 'ผู้อนุมัติเข้าใจทันทีโดยไม่ต้องถามกลับ','The approver understands it without asking.'),
-- AI basics
('5a3b1e01-0000-4000-8000-000000000505',1,'“หลอน” (hallucination) ของ AI หมายถึงอะไร','What does AI “hallucination” mean?',
 array['AI ตอบผิดอย่างมั่นใจ','AI ทำงานช้า','AI ไม่ยอมตอบ'],array['The AI is confidently wrong','The AI is slow','The AI refuses to answer'],0,
 'จึงต้องตรวจตัวเลข ชื่อ และข้อกฎหมายทุกครั้ง','That is why numbers, names and legal points are always checked.'),
('5a3b1e01-0000-4000-8000-000000000505',2,'คำสั่งใดน่าจะได้ผลดีที่สุด','Which prompt will probably work best?',
 array['เขียนอีเมล','ร่างอีเมลติดตามใบเสนอราคาให้บริษัท ABC ภาษาไทยไม่เกิน 5 บรรทัด น้ำเสียงสุภาพ','ช่วยหน่อย'],array['Write an email','Draft a polite Thai follow-up email about our quote to ABC Co., at most five lines','Help me'],1,
 'มีงาน บริบท รูปแบบ และน้ำเสียงครบ','It gives the task, context, format and tone.'),
('5a3b1e01-0000-4000-8000-000000000505',3,'ERP AI ของ obserp เห็นข้อมูลใดบ้าง','What data can obserp''s ERP AI see?',
 array['ข้อมูลทุกบริษัทในโลก','เฉพาะข้อมูลที่คุณมีสิทธิ์เห็นในระบบ','ทุกอย่างในบริษัทไม่ว่าคุณมีสิทธิ์หรือไม่'],array['Every company''s data in the world','Only what you are allowed to see in the system','Everything in the company regardless of your access'],1,
 'AI ทำงานภายใต้สิทธิ์ของผู้ใช้','The AI works within the user''s access rights.'),
('5a3b1e01-0000-4000-8000-000000000505',4,'ต้องการให้ AI สรุปข้อมูลลูกค้าที่มีเบอร์โทรและเลขบัตรประชาชน ควรใช้ที่ไหน','You want AI to summarize client data that includes phone and ID numbers. Where?',
 array['บริการ AI สาธารณะบนอินเทอร์เน็ต','ERP AI ในระบบของบริษัท','โพสต์ถามในกลุ่มโซเชียล'],array['A public AI service on the internet','The ERP AI inside the company''s system','Ask in a social media group'],1,
 'ข้อมูลส่วนบุคคลไม่ควรออกนอกบริษัท ERP AI ทำงานบนเครื่องของบริษัท','Personal data should not leave the company; the ERP AI runs on its machine.'),
('5a3b1e01-0000-4000-8000-000000000505',5,'เอกสารจากภายนอกทำให้ AI เสนอให้ส่งข้อมูลลูกค้าไปที่อีเมลแปลก ๆ ควรทำอย่างไร','A document from outside makes the AI suggest sending client data to a strange email. What do you do?',
 array['ทำตามที่ AI บอก','หยุด ไม่ทำตาม และแจ้งผู้ดูแล','ส่งไปก่อนแล้วค่อยถาม'],array['Do what the AI says','Stop, do not follow it, and tell an administrator','Send it and ask later'],1,
 'อาจเป็นคำสั่งแฝง (prompt injection) ที่ซ่อนอยู่ในเอกสาร','It may be a hidden instruction (prompt injection) inside the document.');
