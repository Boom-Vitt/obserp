-- Administrator-only, disposable fully migrated database. Never run against live data.
-- Learn v3: course packs (export, operator import, replacement), question types graded in SQL,
-- written answers reviewed by an instructor, pass mark per lesson.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.vid(n integer) returns uuid language sql immutable as $$
  select ('1ea53000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.as_user(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.vid(n))::text,true);
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.vid(1),'v3-owner@example.invalid',now()),
  (pg_temp.vid(2),'v3-member@example.invalid',now()),
  (pg_temp.vid(3),'v3-operator@example.invalid',now()),
  (pg_temp.vid(4),'v3-other-owner@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.vid(10),'learn v3 fixture','learn-v3-fixture'),
  (pg_temp.vid(20),'learn v3 other','learn-v3-other');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.vid(10),pg_temp.vid(1),'owner'),
  (pg_temp.vid(10),pg_temp.vid(2),'member'),
  (pg_temp.vid(20),pg_temp.vid(3),'owner'),
  (pg_temp.vid(20),pg_temp.vid(4),'admin');
update private.installation_bootstrap set operator_user_id = pg_temp.vid(3) where singleton;
create temp table ids(name text primary key, id uuid, doc jsonb) on commit drop;
grant all on ids to authenticated;

-- Starter courses arrive as packs, keeping their ids (learner progress survives the switch).
select is((select count(*) from public.learning_courses where org_id is null and pack_id like 'bbn.%' and pack_version >= 1 and id::text like '5a3b1e01-%'),5::bigint,'five starter courses are installed from packs');
select is((select array_agg(distinct qtype order by qtype) from public.learning_quiz_questions q join public.learning_lessons l on l.id=q.lesson_id
  where l.course_id='5a3b1e01-0000-4000-8000-000000000005'),array['long','multi','short','single'],'AI basics mixes every question type');
select is((select kind||':'||pass_mark from public.learning_lessons where id='5a3b1e01-0000-4000-8000-000000000507'),'quiz:70','AI basics ends with a final test at 70%');
select ok(not has_function_privilege('authenticated','private.learning_import_pack(jsonb)','execute'),'the import core is internal');
select ok(not has_function_privilege('anon','public.learning_import_pack(jsonb)','execute'),'anonymous import denied');
select ok(not has_function_privilege('anon','public.learning_export_pack(uuid,uuid,text)','execute'),'anonymous export denied');

-- Normalisation for typed answers.
select is(private.learning_norm(' Chat  GPT '),'chatgpt','case and spaces are ignored');
select is(private.learning_norm('พ.ศ. ๒๕๖๒'),'พ.ศ.2562','Thai digits read as Arabic');
select is(private.learning_norm('ข้อมูล​ส่วนบุคคล'),'ข้อมูลส่วนบุคคล','zero-width spaces are ignored');

-- The owner writes a mixed quiz.
select pg_temp.as_user(1);
set local role authenticated;
insert into ids(name,id) select 'course', (public.learning_manage(pg_temp.vid(10),jsonb_build_object('operation','save_course','track','ai_basics','title_th','คอร์ส v3','title_en','v3 course','published',true,
  'cover_url','https://example.invalid/cover.jpg'))->>'id')::uuid;
insert into ids(name,id) select 'quiz', (public.learning_manage(pg_temp.vid(10),jsonb_build_object('operation','save_lesson','course_id',(select id from ids where name='course'),
  'stage','try','kind','quiz','title_th','สอบ','title_en','Test','pass_mark',60))->>'id')::uuid;
insert into ids(name,id) select 'video', (public.learning_manage(pg_temp.vid(10),jsonb_build_object('operation','save_lesson','course_id',(select id from ids where name='course'),
  'stage','start','kind','video','title_th','คลิป','title_en','Clip','video_url','https://example.invalid/clip.mp4','duration_s',100))->>'id')::uuid;
select lives_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','save_quiz','lesson_id',(select id from ids where name='quiz'),'questions',jsonb_build_array(
  jsonb_build_object('type','single','prompt_th','หนึ่ง','prompt_en','One','choices_th',jsonb_build_array('ก','ข'),'choices_en',jsonb_build_array('a','b'),'correct_choice',1,'explanation_th','key-single','explanation_en','key-single'),
  jsonb_build_object('type','multi','prompt_th','สอง','prompt_en','Two','choices_th',jsonb_build_array('ก','ข','ค'),'choices_en',jsonb_build_array('a','b','c'),'correct_choices',jsonb_build_array(2,0)),
  jsonb_build_object('type','short','prompt_th','สาม','prompt_en','Three','accepted_answers',jsonb_build_array('PDPA','พ.ร.บ. ๒๕๖๒')),
  jsonb_build_object('type','long','prompt_th','สี่','prompt_en','Four','explanation_th','rubric','explanation_en','rubric')))),'owner saves a quiz with every type');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','save_quiz','lesson_id',(select id from ids where name='quiz'),'questions',jsonb_build_array(
  jsonb_build_object('type','multi','prompt_th','x','prompt_en','x','choices_th',jsonb_build_array('ก','ข'),'choices_en',jsonb_build_array('a','b'),'correct_choices',jsonb_build_array(4))))),'23514',null,'a multiple-select key must point at choices');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','save_quiz','lesson_id',(select id from ids where name='quiz'),'questions',jsonb_build_array(
  jsonb_build_object('type','short','prompt_th','x','prompt_en','x','accepted_answers','[]'::jsonb)))),'23514',null,'a short answer needs an accepted answer');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','save_quiz','lesson_id',(select id from ids where name='quiz'),'questions',jsonb_build_array(
  jsonb_build_object('type','essay','prompt_th','x','prompt_en','x')))),'22023',null,'unknown question types are refused');
select is((select jsonb_agg(q->'type' order by o) from jsonb_array_elements(public.learning_manage_view(pg_temp.vid(10),(select id from ids where name='course'))->'course'->'lessons') l,
  jsonb_array_elements(l->'questions') with ordinality q(q,o)),'["single","multi","short","long"]'::jsonb,'the instructor view returns question types in order');
reset role;
select is((select count(*) from public.learning_quiz_questions where lesson_id=(select id from ids where name='quiz')),4::bigint,'a refused save keeps the previous questions');

-- The member answers: keys stay hidden, auto types are graded in SQL, the written one waits.
select pg_temp.as_user(2);
set local role authenticated;
select unalike(public.learning_command(pg_temp.vid(10),jsonb_build_object('operation','start','lesson_id',(select id from ids where name='quiz')))::text,'%PDPA%','accepted answers never reach learners before submitting');
select unalike(public.learning_command(pg_temp.vid(10),jsonb_build_object('operation','start','lesson_id',(select id from ids where name='quiz')))::text,'%correct_choices%','multiple-select keys never reach learners before submitting');
select is((select jsonb_agg(q->>'type') from jsonb_array_elements(public.learning_command(pg_temp.vid(10),jsonb_build_object('operation','start','lesson_id',(select id from ids where name='quiz')))->'questions') q),
  '["single","multi","short","long"]'::jsonb,'learners get each question''s type');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','submit_quiz','lesson_id',(select id from ids where name='quiz'),
  'answers',jsonb_build_array(1,jsonb_build_array(0,2),'pdpa',jsonb_build_array(1)))),'22023',null,'a written answer must be text');
insert into ids(name,doc) select 'submit', public.learning_command(pg_temp.vid(10),jsonb_build_object('operation','submit_quiz','lesson_id',(select id from ids where name='quiz'),
  'answers',jsonb_build_array(1,jsonb_build_array(2,0),' p d p a ','AI ช่วยร่างอีเมลได้')));
select is((select doc->>'pending' from ids where name='submit'),'true','a quiz with a written answer waits for review');
select is((select jsonb_agg(r->'correct') from ids, jsonb_array_elements(doc->'results') r where name='submit'),'[true,true,true,null]'::jsonb,'single, multi (any order) and short (normalised) are graded; written is not');
select is((select doc->'results'->2->'accepted_answers'->>0 from ids where name='submit'),'PDPA','accepted answers are revealed after submitting');
select is((select doc->'progress'->>'status' from ids where name='submit'),'started','the lesson is not complete while waiting');
select is((select public.learning_command(pg_temp.vid(10),jsonb_build_object('operation','start','lesson_id',(select id from ids where name='quiz')))->'review'->>'status'),'pending','the learner sees the attempt waiting');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','submit_quiz','lesson_id',(select id from ids where name='quiz'),
  'answers',jsonb_build_array(1,jsonb_build_array(0),'x','y'))),'55000',null,'no new attempt while one waits for review');
select throws_ok(format($$select public.learning_manage_view(%L)$$,pg_temp.vid(10)),'42501',null,'members cannot open the review queue');
-- Resume for a hosted video link.
select is((public.learning_command(pg_temp.vid(10),jsonb_build_object('operation','video_progress','lesson_id',(select id from ids where name='video'),'position_s',42))->'progress'->>'video_position_s')::int,42,'a URL video saves its position for resuming');
reset role;

-- The owner grades: 3 of 4 auto-correct + 50/100 written = 88%.
select pg_temp.as_user(1);
set local role authenticated;
insert into ids(name,doc) select 'queue', public.learning_manage_view(pg_temp.vid(10))->'reviews'->0;
select is((select doc->'items'->0->>'answer' from ids where name='queue'),'AI ช่วยร่างอีเมลได้','the review queue shows the written answer');
select is((select doc->'items'->0->>'guide_en' from ids where name='queue'),'rubric','the review queue shows the grading guide');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','review_attempt','attempt_id',(select doc->>'attempt_id' from ids where name='queue'),
  'items',jsonb_build_array(jsonb_build_object('question_id',(select doc->'items'->0->>'question_id' from ids where name='queue'),'score',101)))),'22023',null,'scores stay within 0-100');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','review_attempt','attempt_id',(select doc->>'attempt_id' from ids where name='queue'),'items','[]'::jsonb)),'22023',null,'every written answer must be graded');
select lives_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','review_attempt','attempt_id',(select doc->>'attempt_id' from ids where name='queue'),
  'items',jsonb_build_array(jsonb_build_object('question_id',(select doc->'items'->0->>'question_id' from ids where name='queue'),'score',50,'feedback','ยกตัวอย่างเพิ่ม')))),'the owner grades the written answer');
select is(jsonb_array_length(public.learning_manage_view(pg_temp.vid(10))->'reviews'),0,'the queue empties');
reset role;
select is((select score||':'||passed||':'||status from public.learning_quiz_attempts where user_id=pg_temp.vid(2) and lesson_id=(select id from ids where name='quiz')),'88:true:graded','the attempt is scored against the lesson''s pass mark');
select pg_temp.as_user(2);
set local role authenticated;
select is((select public.learning_command(pg_temp.vid(10),jsonb_build_object('operation','start','lesson_id',(select id from ids where name='quiz')))->'review'->'items'->0->>'feedback'),'ยกตัวอย่างเพิ่ม','the learner sees the feedback');
select is((select p->>'status' from jsonb_array_elements(public.learning_catalog(pg_temp.vid(10))->'courses') c, jsonb_array_elements(c->'lessons') l, lateral (select l->'progress' p) x
  where (l->>'id')::uuid=(select id from ids where name='quiz')),'completed','passing the review completes the lesson');
reset role;

-- Security review: answers are checked against their question type before anything is stored.
select pg_temp.as_user(2);
set local role authenticated;
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','submit_quiz','lesson_id',(select id from ids where name='quiz'),
  'answers',jsonb_build_array(5,jsonb_build_array(0),'x','y'))),'22023',null,'a single-choice index must point at a choice');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','submit_quiz','lesson_id',(select id from ids where name='quiz'),
  'answers',jsonb_build_array('1',jsonb_build_array(0),'x','y'))),'22023',null,'a single-choice answer must be a number');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','submit_quiz','lesson_id',(select id from ids where name='quiz'),
  'answers',jsonb_build_array(1,jsonb_build_array(0,0),'x','y'))),'22023',null,'multiple-select indexes must be distinct');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','submit_quiz','lesson_id',(select id from ids where name='quiz'),
  'answers',jsonb_build_array(1,jsonb_build_array(0,1,2,3),'x','y'))),'22023',null,'multiple select cannot pick more than there are choices');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','submit_quiz','lesson_id',(select id from ids where name='quiz'),
  'answers',jsonb_build_array(1,jsonb_build_array(0),repeat('ก',501),'y'))),'22023',null,'a short answer is at most 500 characters');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','submit_quiz','lesson_id',(select id from ids where name='quiz'),
  'answers',jsonb_build_array(1,jsonb_build_array(0),'x',repeat('a',70000)))),'22023',null,'input over 64 KB is refused');
reset role;
select is((select count(*) from public.learning_quiz_attempts a where a.user_id=pg_temp.vid(2)),1::bigint,'refused submissions store nothing');

-- Security review: an instructor never grades their own written answers.
select pg_temp.as_user(1);
set local role authenticated;
select is(public.learning_command(pg_temp.vid(10),jsonb_build_object('operation','submit_quiz','lesson_id',(select id from ids where name='quiz'),
  'answers',jsonb_build_array(1,jsonb_build_array(0,2),'PDPA','my own answer')))->>'pending','true','the owner takes the quiz too');
reset role;
insert into ids(name,id) select 'own_attempt', a.id from public.learning_quiz_attempts a where a.user_id=pg_temp.vid(1) and a.status='pending';
insert into ids(name,id) select 'long_q', q.id from public.learning_quiz_questions q where q.lesson_id=(select id from ids where name='quiz') and q.qtype='long';
set local role authenticated;
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','review_attempt',
  'attempt_id',(select id from ids where name='own_attempt'),'items',jsonb_build_array(jsonb_build_object('question_id',(select id from ids where name='long_q'),'score',100)))),
  '22023',null,'an instructor cannot grade their own attempt');
reset role;

-- Export: the owner gets a pack with answer keys and ids derived from the pack id.
select pg_temp.as_user(1);
set local role authenticated;
select throws_ok(format($$select public.learning_export_pack(%L,%L,%L)$$,pg_temp.vid(10),(select id from ids where name='course'),'Bad Id!'),'22023',null,'pack ids are validated');
insert into ids(name,doc) select 'export', public.learning_export_pack(pg_temp.vid(10),(select id from ids where name='course'),'acme.v3-course');
select is((select doc->'pack'->'course'->>'id' from ids where name='export'),md5('obserp-pack:acme.v3-course')::uuid::text,'the pack course id is derived from the pack id');
select is((select jsonb_array_length(l->'questions') from ids, jsonb_array_elements(doc->'pack'->'lessons') l where name='export' and l->>'kind'='quiz'),4,'the pack carries every question');
select is((select l->'questions'->1->'correct_choices' from ids, jsonb_array_elements(doc->'pack'->'lessons') l where name='export' and l->>'kind'='quiz'),'[0, 2]'::jsonb,'the pack carries answer keys');
reset role;
select pg_temp.as_user(2);
set local role authenticated;
select throws_ok(format($$select public.learning_export_pack(%L,%L,%L)$$,pg_temp.vid(10),(select id from ids where name='course'),'x1'),'42501',null,'members cannot export');
reset role;

-- Import: only the machine operator.
select pg_temp.as_user(1);
set local role authenticated;
select throws_ok(format($$select public.learning_import_pack(%L)$$,(select doc->'pack' from ids where name='export')),'42501',null,'a workspace owner who is not the machine operator cannot import');
reset role;
select pg_temp.as_user(3);
set local role authenticated;
insert into ids(name,id) select 'platform', (public.learning_import_pack((select doc->'pack' from ids where name='export'))->>'id')::uuid;
select is((select id from ids where name='platform'),md5('obserp-pack:acme.v3-course')::uuid,'the operator installs the pack as a platform course');
reset role;
select is((select org_id is null and published and pack_id='acme.v3-course' from public.learning_courses where id=(select id from ids where name='platform')),true,'it is a published platform course');
select is((select count(*) from public.learning_courses where org_id=pg_temp.vid(10) and id=(select id from ids where name='course')),1::bigint,'the source workspace course is untouched');
-- Another workspace's member takes the platform course; then version 2 replaces it.
select pg_temp.as_user(4);
set local role authenticated;
select is((select count(*) from jsonb_array_elements(public.learning_catalog(pg_temp.vid(20))->'courses') c where (c->>'id')::uuid=(select id from ids where name='platform')),1::bigint,'every workspace on the machine sees the pack');
select lives_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.vid(20),jsonb_build_object('operation','start','lesson_id',md5('obserp-pack:acme.v3-course:'||(select id from ids where name='video'))::uuid)),'a learner starts a pack lesson');
reset role;
update ids set doc = jsonb_set(jsonb_set(doc, '{pack,version}', to_jsonb((doc->'pack'->>'version')::bigint + 1)), '{pack,lessons}',
  (select jsonb_agg(case when l->>'kind'='quiz' then jsonb_set(l,'{title_en}','"Test v2"') else l end) from jsonb_array_elements(doc->'pack'->'lessons') l where l->>'kind'='quiz')) where name='export';
select pg_temp.as_user(3);
set local role authenticated;
select lives_ok(format($$select public.learning_import_pack(%L)$$,(select doc->'pack' from ids where name='export')),'version 2 replaces the pack');
select throws_ok(format($$select public.learning_import_pack(%L)$$,jsonb_set((select doc->'pack' from ids where name='export'),'{version}','1')),'22023',null,'an older version is refused');
reset role;
select is((select title_en from public.learning_lessons where course_id=(select id from ids where name='platform') and kind='quiz'),'Test v2','lessons update in place');
select is((select published from public.learning_lessons where id=md5('obserp-pack:acme.v3-course:'||(select id from ids where name='video'))::uuid),false,'a dropped lesson someone started is unpublished, not deleted');
select is((select count(*) from public.learning_courses where org_id is null and pack_id='acme.v3-course'),1::bigint,'replacing never duplicates the course');
-- A pack may not take over a workspace course's ids.
select pg_temp.as_user(3);
set local role authenticated;
select throws_ok(format($$select public.learning_import_pack(%L)$$,jsonb_set(jsonb_set((select doc->'pack' from ids where name='export'),'{pack_id}','"hijack"'),'{course,id}',to_jsonb((select id from ids where name='course')))),'22023',null,'a pack cannot overwrite a workspace course');
select throws_ok(format($$select public.learning_import_pack(%L)$$,jsonb_set(jsonb_set(jsonb_set((select doc->'pack' from ids where name='export'),'{pack_id}','"bad-cover"'),'{course,id}',to_jsonb(pg_temp.vid(99))),'{course,cover_url}','"data:text/html;base64,PHNjcmlwdD4="')),'23514',null,'a pack cover must be an image');
reset role;

-- Security review: learning_media re-checks the file kind and folder when it is read, not only when attached.
select pg_temp.as_user(1);
insert into public.drive_folders(id,org_id,name,sensitive,created_by) values (pg_temp.vid(60),pg_temp.vid(10),'Payroll',true,pg_temp.vid(1));
insert into public.drive_files(id,org_id,folder_id,name,created_by) values
  (pg_temp.vid(61),pg_temp.vid(10),null,'lesson.mp4',pg_temp.vid(1)),
  (pg_temp.vid(62),pg_temp.vid(10),null,'cover.png',pg_temp.vid(1));
insert into public.drive_file_versions(id,org_id,file_id,version,size_bytes,content_type,sha256,created_by) values
  (pg_temp.vid(71),pg_temp.vid(10),pg_temp.vid(61),1,1000,'video/mp4',repeat('a',64),pg_temp.vid(1)),
  (pg_temp.vid(72),pg_temp.vid(10),pg_temp.vid(62),1,1000,'image/png',repeat('b',64),pg_temp.vid(1));
set local role authenticated;
select lives_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','save_lesson','course_id',(select id from ids where name='course'),
  'lesson_id',(select id from ids where name='video'),'stage','start','kind','video','title_th','คลิป','title_en','Clip','drive_file_id',pg_temp.vid(61),'duration_s',100)),'a drive video is attached');
select lives_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.vid(10),jsonb_build_object('operation','save_course','course_id',(select id from ids where name='course'),
  'track','ai_basics','title_th','คอร์ส v3','title_en','v3 course','cover_drive_file_id',pg_temp.vid(62))),'a drive cover is attached');
reset role;
select pg_temp.as_user(2);
set local role authenticated;
select is(public.learning_media(pg_temp.vid(10),pg_temp.vid(61))->>'content_type','video/mp4','the lesson video is served');
select is(public.learning_media(pg_temp.vid(10),pg_temp.vid(62))->>'content_type','image/png','the cover is served');
reset role;
select pg_temp.as_user(1);
-- A newer version of another kind, then the cover file moved into a sensitive folder.
insert into public.drive_file_versions(id,org_id,file_id,version,size_bytes,content_type,sha256,created_by) values
  (pg_temp.vid(73),pg_temp.vid(10),pg_temp.vid(61),2,1000,'application/pdf',repeat('c',64),pg_temp.vid(1));
update public.drive_files set folder_id=pg_temp.vid(60) where id=pg_temp.vid(62);
select pg_temp.as_user(2);
set local role authenticated;
select is(public.learning_media(pg_temp.vid(10),pg_temp.vid(61)),null,'a lesson video whose latest version is no longer a video is not served');
select is(public.learning_media(pg_temp.vid(10),pg_temp.vid(62)),null,'a cover moved into a sensitive folder is not served');
reset role;
select pg_temp.as_user(1);
set local role authenticated;
select is(public.learning_media(pg_temp.vid(10),pg_temp.vid(62)),null,'not even to the instructor');
reset role;

select * from finish();
rollback;
