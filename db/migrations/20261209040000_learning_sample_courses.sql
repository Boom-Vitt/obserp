-- SAMPLE ONLY: one placeholder platform course per learning track so /learn is not empty before BBN writes
-- real lessons. Fixed ids (5a3b1e00-...) so a later migration can delete exactly these rows:
--   delete from public.learning_courses where id in ('5a3b1e00-0000-4000-8000-000000000001','5a3b1e00-0000-4000-8000-000000000002');
-- (lessons and questions cascade; delete learner progress for these lessons first if any exists).
insert into public.learning_courses(id,org_id,track,module_key,title_th,title_en,summary_th,summary_en,sort,published) values
  ('5a3b1e00-0000-4000-8000-000000000001',null,'product','clients','[ตัวอย่าง] เริ่มต้นใช้งานระบบลูกค้า','[Sample] Getting started with clients',
   'คอร์สตัวอย่างเพื่อแสดงหน้าตาบทเรียน ทีม BBN จะใส่เนื้อหาจริงแทนเร็ว ๆ นี้','A sample course that shows the lesson layout. The BBN team will replace it with real content.',1,true),
  ('5a3b1e00-0000-4000-8000-000000000002',null,'ai_basics',null,'[ตัวอย่าง] AI เบื้องต้นสำหรับงานประจำวัน','[Sample] AI basics for everyday work',
   'คอร์สตัวอย่างเพื่อแสดงหน้าตาบทเรียน ทีม BBN จะใส่เนื้อหาจริงแทนเร็ว ๆ นี้','A sample course that shows the lesson layout. The BBN team will replace it with real content.',1,true);

insert into public.learning_lessons(id,course_id,sort,stage,kind,title_th,title_en,body_th,body_en,practice_check) values
  ('5a3b1e00-0000-4000-8000-000000000101','5a3b1e00-0000-4000-8000-000000000001',1,'start','interactive','[ตัวอย่าง] ระบบลูกค้าคืออะไร','[Sample] What the clients list is for',
   'บทเรียนตัวอย่าง: อ่านสั้น ๆ แล้วกด "เข้าใจแล้ว" เพื่อไปขั้นต่อไป','Sample lesson: read this short note, then press "Got it" to move on.',null),
  ('5a3b1e00-0000-4000-8000-000000000102','5a3b1e00-0000-4000-8000-000000000001',2,'try','quiz','[ตัวอย่าง] แบบทดสอบสั้น','[Sample] Quick check',
   'ตอบคำถามตัวอย่างเพื่อดูว่าแบบทดสอบทำงานอย่างไร','Answer the sample questions to see how quizzes work.',null),
  ('5a3b1e00-0000-4000-8000-000000000103','5a3b1e00-0000-4000-8000-000000000001',3,'apply','practice','[ตัวอย่าง] เพิ่มลูกค้ารายแรกของคุณ','[Sample] Add your first client',
   'ไปที่เมนูลูกค้า เพิ่มลูกค้าจริง 1 ราย แล้วกลับมากด "ตรวจผล"','Open Clients, add one real client, then come back and press "Check".','first_client'),
  ('5a3b1e00-0000-4000-8000-000000000201','5a3b1e00-0000-4000-8000-000000000002',1,'start','video','[ตัวอย่าง] AI ช่วยงานอะไรได้บ้าง','[Sample] What AI can help with',
   'วิดีโอจริงจะมาเร็ว ๆ นี้ ตอนนี้กด "ดูจบแล้ว" เพื่อลองขั้นตอนได้','The real video is coming soon. Press "Done watching" to try the flow.',null),
  ('5a3b1e00-0000-4000-8000-000000000202','5a3b1e00-0000-4000-8000-000000000002',2,'try','quiz','[ตัวอย่าง] ทดลองตอบคำถาม AI','[Sample] AI quick check',
   'ตอบคำถามตัวอย่างเพื่อดูว่าแบบทดสอบทำงานอย่างไร','Answer the sample questions to see how quizzes work.',null),
  ('5a3b1e00-0000-4000-8000-000000000203','5a3b1e00-0000-4000-8000-000000000002',3,'apply','practice','[ตัวอย่าง] ใช้ AI กับงานจริง','[Sample] Use AI on real work',
   'บันทึกกิจกรรมจริง 1 รายการ (เช่น โน้ตการโทร) แล้วกลับมากด "ตรวจผล"','Log one real activity (such as a call note), then come back and press "Check".','first_activity');

insert into public.learning_quiz_questions(lesson_id,sort,prompt_th,prompt_en,choices_th,choices_en,correct_choice,explanation_th,explanation_en) values
  ('5a3b1e00-0000-4000-8000-000000000102',1,'[ตัวอย่าง] ข้อมูลลูกค้าควรเก็บไว้ที่ไหน','[Sample] Where should client details live?',
   '{"ในเมนูลูกค้า","ในกระดาษโน้ต"}','{"In Clients","On sticky notes"}',0,'เก็บในเมนูลูกค้าเพื่อให้ทั้งทีมเห็นข้อมูลเดียวกัน','Keep them in Clients so the whole team sees the same record.'),
  ('5a3b1e00-0000-4000-8000-000000000102',2,'[ตัวอย่าง] ใครเห็นลูกค้าในระบบได้บ้าง','[Sample] Who can see clients?',
   '{"ทุกคนบนอินเทอร์เน็ต","สมาชิกที่มีสิทธิ์ในบริษัท"}','{"Anyone online","Members with access"}',1,'เฉพาะสมาชิกที่มีสิทธิ์ในบริษัทเท่านั้น','Only members of your workspace with access.'),
  ('5a3b1e00-0000-4000-8000-000000000202',1,'[ตัวอย่าง] ก่อนส่งงานที่ AI ช่วยร่าง ควรทำอะไร','[Sample] What should you do before sending an AI draft?',
   '{"ส่งทันที","อ่านตรวจทานก่อน"}','{"Send it right away","Review it first"}',1,'AI ช่วยร่างได้ แต่คนต้องตรวจทานก่อนเสมอ','AI can draft, but a person should always review it.');
