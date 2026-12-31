-- Administrator-only, disposable fully migrated database. Never run against live data.
-- Learn classroom: instructor commands, video files, media access and the v1 completion fixes.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.cid(n integer) returns uuid language sql immutable as $$
  select ('1ea50000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.as_user(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.cid(n))::text,true);
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.cid(1),'class-owner@example.invalid',now()),
  (pg_temp.cid(2),'class-member@example.invalid',now()),
  (pg_temp.cid(3),'class-admin@example.invalid',now()),
  (pg_temp.cid(4),'class-other-owner@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.cid(10),'classroom fixture','classroom-fixture'),
  (pg_temp.cid(20),'classroom other fixture','classroom-other-fixture');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.cid(10),pg_temp.cid(1),'owner'),
  (pg_temp.cid(10),pg_temp.cid(2),'member'),
  (pg_temp.cid(10),pg_temp.cid(3),'admin'),
  (pg_temp.cid(20),pg_temp.cid(4),'owner');

-- Drive fixtures: an mp4, a png, a pdf, a video in a sensitive folder and another workspace's video.
-- Drive's own triggers check the writer's membership, so each workspace's rows are written as its owner.
select pg_temp.as_user(1);
insert into public.drive_folders(id,org_id,name,sensitive,created_by) values (pg_temp.cid(30),pg_temp.cid(10),'HR',true,pg_temp.cid(1));
insert into public.drive_files(id,org_id,folder_id,name,created_by) values
  (pg_temp.cid(40),pg_temp.cid(10),null,'lesson.mp4',pg_temp.cid(1)),
  (pg_temp.cid(41),pg_temp.cid(10),null,'cover.png',pg_temp.cid(1)),
  (pg_temp.cid(42),pg_temp.cid(10),null,'policy.pdf',pg_temp.cid(1)),
  (pg_temp.cid(43),pg_temp.cid(10),pg_temp.cid(30),'secret.mp4',pg_temp.cid(1));
insert into public.drive_file_versions(id,org_id,file_id,version,size_bytes,content_type,sha256,created_by) values
  (pg_temp.cid(50),pg_temp.cid(10),pg_temp.cid(40),1,1000,'video/mp4',repeat('a',64),pg_temp.cid(1)),
  (pg_temp.cid(51),pg_temp.cid(10),pg_temp.cid(41),1,1000,'image/png',repeat('b',64),pg_temp.cid(1)),
  (pg_temp.cid(52),pg_temp.cid(10),pg_temp.cid(42),1,1000,'application/pdf',repeat('c',64),pg_temp.cid(1)),
  (pg_temp.cid(53),pg_temp.cid(10),pg_temp.cid(43),1,1000,'video/quicktime',repeat('d',64),pg_temp.cid(1));
select pg_temp.as_user(4);
insert into public.drive_files(id,org_id,folder_id,name,created_by) values (pg_temp.cid(44),pg_temp.cid(20),null,'other.mp4',pg_temp.cid(4));
insert into public.drive_file_versions(id,org_id,file_id,version,size_bytes,content_type,sha256,created_by) values
  (pg_temp.cid(54),pg_temp.cid(20),pg_temp.cid(44),1,1000,'video/webm',repeat('e',64),pg_temp.cid(4));

select ok(not has_function_privilege('anon','public.learning_manage(uuid,jsonb)','execute'),'anonymous instructor command denied');
select ok(not has_function_privilege('anon','public.learning_media(uuid,uuid)','execute'),'anonymous media lookup denied');
select ok(not has_function_privilege('authenticated','private.learning_linkable_file(uuid,uuid,text)','execute'),'file check helper is internal');
select is((select count(*) from public.learning_courses where id::text like '5a3b1e00-%'),0::bigint,'sample placeholder courses are gone');
select is((select count(*) from public.learning_courses where org_id is null and published and id::text like '5a3b1e01-%'),5::bigint,'five BBN starter courses are published');
select ok((select bool_and(n between 3 and 7) from (select count(q.id) n from public.learning_lessons l left join public.learning_quiz_questions q on q.lesson_id=l.id
  where l.kind='quiz' and l.id::text like '5a3b1e01-%' group by l.id) s),'every starter quiz has 3 to 7 questions');
select ok(not exists(select 1 from public.learning_lessons where id::text like '5a3b1e01-%' and (title_th like '%ตัวอย่าง%' or body_th = '' or body_en = '')),'starter lessons have real bodies in both languages');

-- A member is not an instructor.
select pg_temp.as_user(2);
set local role authenticated;
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','save_course','track','product','title_th','x','title_en','x')),'42501',null,'members cannot create courses');
select throws_ok(format($$select public.learning_manage_view(%L)$$,pg_temp.cid(10)),'42501',null,'members cannot open the instructor view');
reset role;

-- The owner builds a draft course.
select pg_temp.as_user(1);
set local role authenticated;
create temp table ids(name text primary key, id uuid) on commit drop;
grant all on ids to authenticated;
insert into ids select 'course', (public.learning_manage(pg_temp.cid(10),jsonb_build_object('operation','save_course','track','product',
  'title_th','คอร์สบริษัท','title_en','Company course','cover_drive_file_id',pg_temp.cid(41)))->>'id')::uuid;
select ok((select id from ids where name='course') is not null,'owner creates a course');
select is((public.learning_manage_view(pg_temp.cid(10),(select id from ids where name='course'))->'course'->>'published')::boolean,false,'a new course starts as a draft');
select is(public.learning_manage_view(pg_temp.cid(10),(select id from ids where name='course'))->'course'->>'cover_drive_file_id',pg_temp.cid(41)::text,'a drive image becomes the cover');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','save_course','track','product','title_th','x','title_en','x','cover_drive_file_id',pg_temp.cid(42))),'22023',null,'a PDF cannot be a cover');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','save_course','track','product','title_th','','title_en','x')),'23514',null,'titles are required');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','save_course','course_id','5a3b1e01-0000-4000-8000-000000000001','track','product','title_th','x','title_en','x')),'22023',null,'platform courses are read-only');

insert into ids select 'video', (public.learning_manage(pg_temp.cid(10),jsonb_build_object('operation','save_lesson','course_id',(select id from ids where name='course'),
  'stage','start','kind','video','title_th','วิดีโอ','title_en','Video','drive_file_id',pg_temp.cid(40),'duration_s',100))->>'id')::uuid;
insert into ids select 'article', (public.learning_manage(pg_temp.cid(10),jsonb_build_object('operation','save_lesson','course_id',(select id from ids where name='course'),
  'stage','start','kind','video','title_th','ยังไม่มีวิดีโอ','title_en','No video yet','body_th','เนื้อหา','body_en','Body','duration_s',100))->>'id')::uuid;
insert into ids select 'youtube', (public.learning_manage(pg_temp.cid(10),jsonb_build_object('operation','save_lesson','course_id',(select id from ids where name='course'),
  'stage','start','kind','video','title_th','คลิป','title_en','Clip','video_url','https://youtu.be/dQw4w9WgXcQ','duration_s',100))->>'id')::uuid;
insert into ids select 'quiz', (public.learning_manage(pg_temp.cid(10),jsonb_build_object('operation','save_lesson','course_id',(select id from ids where name='course'),
  'stage','try','kind','quiz','title_th','ทดสอบ','title_en','Quiz'))->>'id')::uuid;
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','save_lesson','course_id',(select id from ids where name='course'),
  'stage','start','kind','video','title_th','x','title_en','x','drive_file_id',pg_temp.cid(43))),'22023',null,'a video in a sensitive folder cannot be attached');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','save_lesson','course_id',(select id from ids where name='course'),
  'stage','start','kind','video','title_th','x','title_en','x','drive_file_id',pg_temp.cid(44))),'22023',null,'another workspace''s video cannot be attached');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','save_lesson','course_id',(select id from ids where name='course'),
  'stage','start','kind','video','title_th','x','title_en','x','drive_file_id',pg_temp.cid(42))),'22023',null,'a PDF cannot be a lesson video');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','save_lesson','course_id',(select id from ids where name='course'),
  'lesson_id',(select id from ids where name='quiz'),'stage','try','kind','interactive','title_th','x','title_en','x')),'22023',null,'a quiz keeps its type');
select lives_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','save_quiz','lesson_id',(select id from ids where name='quiz'),'questions',jsonb_build_array(
  jsonb_build_object('prompt_th','ข้อหนึ่ง','prompt_en','One','choices_th',jsonb_build_array('ก','ข'),'choices_en',jsonb_build_array('a','b'),'correct_choice',1,'explanation_th','hidden-key','explanation_en','hidden-key'),
  jsonb_build_object('prompt_th','ข้อสอง','prompt_en','Two','choices_th',jsonb_build_array('ก','ข','ค'),'choices_en',jsonb_build_array('a','b','c'),'correct_choice',0)))),'owner writes quiz questions');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','save_quiz','lesson_id',(select id from ids where name='quiz'),'questions',jsonb_build_array(
  jsonb_build_object('prompt_th','x','prompt_en','x','choices_th',jsonb_build_array('ก','ข'),'choices_en',jsonb_build_array('a','b'),'correct_choice',5)))),'23514',null,'the answer key must point at a choice');
select is((select count(*) from jsonb_array_elements(public.learning_manage_view(pg_temp.cid(10),(select id from ids where name='course'))->'course'->'lessons') l,
  jsonb_array_elements(l->'questions') q where q ? 'correct_choice'),2::bigint,'the instructor sees the answer keys');
select is(public.learning_manage_view(pg_temp.cid(10),'5a3b1e01-0000-4000-8000-000000000001')->'course'->>'platform','true','platform courses show in the instructor view');
select is((select count(*) from jsonb_array_elements(public.learning_manage_view(pg_temp.cid(10),'5a3b1e01-0000-4000-8000-000000000001')->'course'->'lessons') l where jsonb_array_length(l->'questions') > 0),0::bigint,'platform answer keys stay hidden from tenants');
select lives_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','reorder_lessons','course_id',(select id from ids where name='course'),
  'lesson_ids',jsonb_build_array((select id from ids where name='article'),(select id from ids where name='video'),(select id from ids where name='quiz')))),'lessons reorder');
reset role;
select is((select sort from public.learning_lessons where id=(select id from ids where name='article')),1,'reorder sets the new order');

-- The member cannot see the draft, its media or its lessons.
select pg_temp.as_user(2);
set local role authenticated;
select is((select count(*) from jsonb_array_elements(public.learning_catalog(pg_temp.cid(10))->'courses') c where (c->>'id')::uuid=(select id from ids where name='course')),0::bigint,'a draft course is hidden from members');
select is(public.learning_media(pg_temp.cid(10),pg_temp.cid(40)),null,'a draft lesson''s video is hidden from members');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','start','lesson_id',(select id from ids where name='video'))),'22023',null,'a draft lesson cannot be started');
reset role;
select pg_temp.as_user(1);
set local role authenticated;
select is(public.learning_media(pg_temp.cid(10),pg_temp.cid(40))->>'content_type','video/mp4','the instructor previews a draft''s video');
select lives_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','publish_course','course_id',(select id from ids where name='course'),'published',true)),'owner publishes');
reset role;

-- Published: the member learns.
select pg_temp.as_user(2);
set local role authenticated;
select is((select count(*) from jsonb_array_elements(public.learning_catalog(pg_temp.cid(10))->'courses') c where (c->>'id')::uuid=(select id from ids where name='course')),1::bigint,'a published course reaches members');
select is(public.learning_media(pg_temp.cid(10),pg_temp.cid(40))->>'version_id',pg_temp.cid(50)::text,'members get the published lesson video');
select is(public.learning_media(pg_temp.cid(10),pg_temp.cid(41))->>'content_type','image/png','members get the published cover');
select is(public.learning_media(pg_temp.cid(10),pg_temp.cid(42)),null,'unlinked drive files are never served through Learn');
select is(public.learning_media(pg_temp.cid(10),pg_temp.cid(44)),null,'another workspace''s file is never served');
select unalike(public.learning_command(pg_temp.cid(10),jsonb_build_object('operation','start','lesson_id',(select id from ids where name='quiz')))::text,'%correct_choice%','learners never get the answer key before answering');
select unalike(public.learning_catalog(pg_temp.cid(10))::text,'%hidden-key%','explanations stay hidden before answering');
select is((public.learning_command(pg_temp.cid(10),jsonb_build_object('operation','submit_quiz','lesson_id',(select id from ids where name='quiz'),'answers','[1,0]'::jsonb))->'results'->0->>'correct_choice')::int,1,'the key is revealed after submitting');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','complete','lesson_id',(select id from ids where name='video'))),'55000',null,'an uploaded video needs 80% watched');
select lives_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','video_progress','lesson_id',(select id from ids where name='video'),'position_s',85)),'video progress saves');
select is((public.learning_catalog(pg_temp.cid(10))->'courses'->(select ordinality::int-1 from jsonb_array_elements(public.learning_catalog(pg_temp.cid(10))->'courses') with ordinality c where (c.value->>'id')::uuid=(select id from ids where name='course'))
  ->'lessons'->1->'progress'->>'video_position_s')::int,85,'the catalog returns the saved position for resuming');
select is(public.learning_command(pg_temp.cid(10),jsonb_build_object('operation','complete','lesson_id',(select id from ids where name='video')))->'progress'->>'status','completed','a watched video completes');
select is(public.learning_command(pg_temp.cid(10),jsonb_build_object('operation','complete','lesson_id',(select id from ids where name='article')))->'progress'->>'status','completed','a video lesson without a video completes as an article');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','video_progress','lesson_id',(select id from ids where name='article'),'position_s',5)),'22023',null,'no video progress without a video');
select is(public.learning_command(pg_temp.cid(10),jsonb_build_object('operation','complete','lesson_id',(select id from ids where name='youtube')))->'progress'->>'status','completed','an embedded YouTube video, which reports no position, completes on demand');
reset role;

-- Stats and deletion.
select pg_temp.as_user(3);
set local role authenticated;
select is((select (c->>'finished')::int from jsonb_array_elements(public.learning_manage_view(pg_temp.cid(10))->'courses') c where (c->>'id')::uuid=(select id from ids where name='course')),1,'an admin sees who finished the course');
select is((select (m->>'completed')::int from jsonb_array_elements(public.learning_manage_view(pg_temp.cid(10),(select id from ids where name='course'))->'course'->'learners') m where (m->>'user_id')::uuid=pg_temp.cid(2)),4,'per-member completion counts');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','delete_lesson','lesson_id',(select id from ids where name='video'))),'23503',null,'a lesson with learner history is not deleted');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','delete_course','course_id',(select id from ids where name='course'))),'23503',null,'a course with learner history is not deleted');
select lives_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(10),jsonb_build_object('operation','publish_course','course_id',(select id from ids where name='course'),'published',false)),'it can be unpublished instead');
reset role;

-- Another workspace's owner.
select pg_temp.as_user(4);
set local role authenticated;
select is(public.learning_manage_view(pg_temp.cid(20),(select id from ids where name='course')),null,'other workspaces cannot open the course');
select throws_ok(format($$select public.learning_manage(%L,%L)$$,pg_temp.cid(20),jsonb_build_object('operation','delete_course','course_id',(select id from ids where name='course'))),'22023',null,'other workspaces cannot delete it');
select throws_ok(format($$select public.learning_manage_view(%L)$$,pg_temp.cid(10)),'42501',null,'non-members are refused');
reset role;

select * from finish();
rollback;
