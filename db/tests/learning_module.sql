-- Administrator-only, disposable fully migrated database. Never run against live data.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.lid(n integer) returns uuid language sql immutable as $$
  select ('1ea40000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.lid(1),'learn-owner@example.invalid',now()),
  (pg_temp.lid(2),'learn-member@example.invalid',now()),
  (pg_temp.lid(3),'learn-other@example.invalid',now()),
  (pg_temp.lid(4),'learn-outsider@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.lid(10),'learning fixture','learning-fixture'),
  (pg_temp.lid(20),'learning other fixture','learning-other-fixture');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.lid(10),pg_temp.lid(1),'owner'),
  (pg_temp.lid(10),pg_temp.lid(2),'member'),
  (pg_temp.lid(20),pg_temp.lid(3),'owner');

-- Fixtures only: a platform course, org 10's own course, org 20's own course and an unpublished one.
insert into public.learning_courses(id,org_id,track,title_th,title_en,published) values
  (pg_temp.lid(100),null,'ai_basics','พื้นฐาน AI','AI basics',true),
  (pg_temp.lid(110),pg_temp.lid(10),'product','คอร์สบริษัท','Company course',true),
  (pg_temp.lid(120),pg_temp.lid(20),'product','คอร์สอื่น','Other course',true),
  (pg_temp.lid(130),null,'product','ร่าง','Draft',false);
insert into public.learning_lessons(id,course_id,sort,stage,kind,title_th,title_en,duration_s,practice_check,video_url) values
  (pg_temp.lid(200),pg_temp.lid(100),1,'start','video','ดู','Watch',100,null,'https://example.invalid/watch.mp4'),
  (pg_temp.lid(201),pg_temp.lid(100),2,'try','quiz','ลอง','Try',null,null,null),
  (pg_temp.lid(202),pg_temp.lid(100),3,'apply','practice','ใช้จริง','Apply',null,'first_client',null),
  (pg_temp.lid(210),pg_temp.lid(110),1,'start','interactive','ของบริษัท','Own',null,null,null),
  (pg_temp.lid(220),pg_temp.lid(120),1,'start','interactive','ของคนอื่น','Other',null,null,null),
  (pg_temp.lid(230),pg_temp.lid(130),1,'start','interactive','ร่าง','Draft',null,null,null);
insert into public.learning_quiz_questions(lesson_id,sort,prompt_th,prompt_en,choices_th,choices_en,correct_choice,explanation_th,explanation_en) values
  (pg_temp.lid(201),1,'ข้อหนึ่ง','One','{ก,ข}','{a,b}',1,'secret-explanation-1','secret-explanation-1'),
  (pg_temp.lid(201),2,'ข้อสอง','Two','{ก,ข,ค}','{a,b,c}',2,'secret-explanation-2','secret-explanation-2');

select is((select count(*) from pg_class where oid in ('public.learning_courses'::regclass,'public.learning_lessons'::regclass,
  'public.learning_quiz_questions'::regclass,'public.learning_progress'::regclass,'public.learning_quiz_attempts'::regclass)
  and relrowsecurity and relforcerowsecurity),5::bigint,'all learning tables enable and force RLS');
select ok(not has_table_privilege('authenticated','public.learning_quiz_questions','SELECT'),'learners cannot read the answer key table');
select ok(not has_table_privilege('authenticated','public.learning_quiz_attempts','INSERT'),'learners cannot forge attempts');
select ok(not has_table_privilege('authenticated','public.learning_progress','UPDATE'),'learners cannot forge progress');
select ok(not has_function_privilege('anon','public.learning_command(uuid,jsonb)','execute'),'anonymous command denied');
select ok(not has_function_privilege('authenticated','private.learning_practice_done(uuid,uuid,text,timestamptz)','execute'),'practice helper is internal');
select throws_ok($$insert into public.learning_quiz_questions(lesson_id,prompt_th,prompt_en,choices_th,choices_en,correct_choice)
  values(pg_temp.lid(201),'x','x','{a,b}','{a,b}',2)$$,'23514',null,'answer key must point at an existing choice');

-- Member of org 10.
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.lid(2))::text,true);
set local role authenticated;
select throws_ok($$select count(*) from public.learning_quiz_questions$$,'42501',null,'member reads no questions directly');
select is((select count(*) from jsonb_array_elements(public.learning_catalog(pg_temp.lid(10))->'courses') c where (c->>'id')::uuid in (pg_temp.lid(100),pg_temp.lid(110))),2::bigint,'catalog includes published platform courses and own workspace courses');
select is((select count(*) from jsonb_array_elements(public.learning_catalog(pg_temp.lid(10))->'courses') c where (c->>'id')::uuid in (pg_temp.lid(120),pg_temp.lid(130))),0::bigint,'catalog excludes other workspaces'' and unpublished courses');
select unalike(public.learning_catalog(pg_temp.lid(10))::text,'%correct_choice%','catalog never carries answer keys');
select unalike(public.learning_catalog(pg_temp.lid(10))::text,'%secret-explanation%','catalog never carries explanations');
select unalike(public.learning_command(pg_temp.lid(10),jsonb_build_object('operation','start','lesson_id',pg_temp.lid(201)))::text,'%correct_choice%','starting a quiz never exposes answer keys');
select is(jsonb_array_length(public.learning_command(pg_temp.lid(10),jsonb_build_object('operation','start','lesson_id',pg_temp.lid(201)))->'questions'),2,'starting a quiz returns its questions');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.lid(10),jsonb_build_object('operation','start','lesson_id',pg_temp.lid(220))),'22023',null,'another workspace''s course is invisible');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.lid(10),jsonb_build_object('operation','start','lesson_id',pg_temp.lid(230))),'22023',null,'unpublished courses are invisible');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.lid(20),jsonb_build_object('operation','start','lesson_id',pg_temp.lid(200))),'42501',null,'non-members are refused');

select is((public.learning_command(pg_temp.lid(10),jsonb_build_object('operation','submit_quiz','lesson_id',pg_temp.lid(201),'answers','[1,0]'::jsonb))->>'score')::int,50,'half right scores 50 in SQL');
select is((public.learning_command(pg_temp.lid(10),jsonb_build_object('operation','submit_quiz','lesson_id',pg_temp.lid(201),'answers','[1,2]'::jsonb))->>'passed')::boolean,true,'all right passes');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.lid(10),jsonb_build_object('operation','submit_quiz','lesson_id',pg_temp.lid(201),'answers','[1]'::jsonb)),'22023',null,'answer count must match');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.lid(10),jsonb_build_object('operation','complete','lesson_id',pg_temp.lid(201))),'55000',null,'a quiz completes only by passing');
select throws_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.lid(10),jsonb_build_object('operation','complete','lesson_id',pg_temp.lid(200))),'55000',null,'an unwatched video cannot complete');
select lives_ok(format($$select public.learning_command(%L,%L)$$,pg_temp.lid(10),jsonb_build_object('operation','video_progress','lesson_id',pg_temp.lid(200),'position_s',90)),'video progress records');
select is(public.learning_command(pg_temp.lid(10),jsonb_build_object('operation','complete','lesson_id',pg_temp.lid(200)))->'progress'->>'status','completed','a watched video completes');
select is((public.learning_command(pg_temp.lid(10),jsonb_build_object('operation','check_practice','lesson_id',pg_temp.lid(202)))->>'passed')::boolean,false,'practice fails without a real record');
reset role;
insert into public.clients(org_id,name,owner,created_at) values(pg_temp.lid(10),'Older client',pg_temp.lid(2),now()-interval '1 day');
set local role authenticated;
select is((public.learning_command(pg_temp.lid(10),jsonb_build_object('operation','check_practice','lesson_id',pg_temp.lid(202)))->>'passed')::boolean,false,'records from before the lesson started do not count');
reset role;
insert into public.clients(org_id,name,owner) values(pg_temp.lid(10),'Learning practice client',pg_temp.lid(2));
set local role authenticated;
select is((public.learning_command(pg_temp.lid(10),jsonb_build_object('operation','check_practice','lesson_id',pg_temp.lid(202)))->>'passed')::boolean,true,'practice passes from the learner''s own record');
select throws_ok(format($$select public.learning_stats(%L)$$,pg_temp.lid(10)),'42501',null,'members cannot read workspace stats');

-- Owner of org 10.
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.lid(1))::text,true);
select is((select (s->>'attempts')::int from jsonb_array_elements(public.learning_stats(pg_temp.lid(10))->'lessons') s where (s->>'lesson_id')::uuid=pg_temp.lid(201)),2,'stats count quiz attempts');
select is((select (s->>'completed')::int from jsonb_array_elements(public.learning_stats(pg_temp.lid(10))->'members') s where (s->>'user_id')::uuid=pg_temp.lid(2)),3,'stats count a member''s completed lessons');
select throws_ok(format($$select public.learning_stats(%L)$$,pg_temp.lid(20)),'42501',null,'stats are refused across workspaces');
reset role;
select is((select count(*) from public.learning_quiz_attempts where user_id=pg_temp.lid(2)),2::bigint,'every submission is kept');

select * from finish();
rollback;
