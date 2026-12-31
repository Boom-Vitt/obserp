-- Administrator-only, disposable fully migrated database. Never run against live data.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.arcade_id(n integer) returns uuid language sql immutable as $$
  select ('ca110000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.arcade_id(1),'arcade-owner@example.invalid',now()),
  (pg_temp.arcade_id(2),'arcade-member@example.invalid',now()),
  (pg_temp.arcade_id(3),'arcade-peer@example.invalid',now()),
  (pg_temp.arcade_id(4),'arcade-outsider@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.arcade_id(10),'obserp fixture','company-arcade-fixture'),
  (pg_temp.arcade_id(20),'obserp other fixture','company-arcade-other-fixture');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.arcade_id(10),pg_temp.arcade_id(1),'owner'),
  (pg_temp.arcade_id(10),pg_temp.arcade_id(2),'member'),
  (pg_temp.arcade_id(10),pg_temp.arcade_id(3),'accountant'),
  (pg_temp.arcade_id(20),pg_temp.arcade_id(4),'owner');

select is((select count(*) from pg_class where oid in (
  'public.company_ranking_settings'::regclass,'public.company_ranking_opt_out'::regclass,
  'public.company_quiz_questions'::regclass,'public.company_quiz_answers'::regclass,
  'public.company_game_sessions'::regclass,'public.company_game_solutions'::regclass,
  'public.company_points_ledger'::regclass) and relrowsecurity and relforcerowsecurity),7::bigint,'all new tables enable and force RLS');
select ok(not has_function_privilege('anon','public.company_arcade_command(uuid,jsonb)','execute'),'anonymous command execution denied');
select ok(not has_table_privilege('authenticated','public.company_points_ledger','INSERT'),'human role cannot forge ledger rows');
select is(private.company_ranking_score('{"sales":1000000,"activities":0,"documents":0,"tasks":0,"games":0}',
  '{"sales":30,"activities":20,"documents":20,"tasks":20,"games":10}',
  '{"sales":10,"activities":40,"documents":30,"tasks":20,"games":500}'),30.00::numeric,'prolific sales are capped to their weighted share');
select is(private.company_ranking_score('{"sales":5,"activities":20,"documents":15,"tasks":10,"games":250}',
  '{"sales":30,"activities":20,"documents":20,"tasks":20,"games":10}',
  '{"sales":10,"activities":40,"documents":30,"tasks":20,"games":500}'),50.00::numeric,'mixed fixture agrees with TypeScript reference');
select ok(not private.company_metric_config('{"sales":1}',1,1000000),'incomplete metric settings fail');
select ok(not private.company_metric_config(null,1,1000000),'missing metric settings fail');
select ok(not private.company_metric_config('[]',1,1000000),'array metric settings fail');
select ok(not private.company_metric_config('{"sales":0,"activities":1,"documents":1,"tasks":1,"games":1}',1,1000000),'zero caps fail');

select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.arcade_id(1))::text,true);
set local role authenticated;
select lives_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"question","locale":"th","prompt":"ชื่อระบบคืออะไร","choices":["obserp","ระบบตัวอย่าง"],"correct_choice":0}')$$,'admin authors Thai multiple choice');
select lives_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"question","locale":"en","prompt":"Which system do we use?","choices":["obserp","Example system"],"correct_choice":0}')$$,'admin authors English multiple choice');
select throws_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"question","locale":"en","prompt":"Invalid","choices":["one","two"],"correct_choice":3}')$$,'22023',null,'answer must be an existing choice');
select throws_ok($$select public.company_arcade_command(pg_temp.arcade_id(20),'{"operation":"start","game":"quiz","locale":"th"}')$$,'42501',null,'staff role in one org grants no access to another');

select set_config('request.jwt.claims',json_build_object('role','authenticated','sub',pg_temp.arcade_id(2))::text,true);
select throws_ok($$select public.company_arcade_snapshot(pg_temp.arcade_id(10))$$,'42501',null,'ranking denies a session with missing assurance');
select throws_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"start","game":"quiz","locale":"th"}')$$,'42501',null,'game commands deny a session with missing assurance');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.arcade_id(2))::text,true);
select is(jsonb_array_length(public.company_arcade_snapshot(pg_temp.arcade_id(10))->'rows'),1,'admins-only default still returns own rank');
select is((select count(*) from public.company_quiz_questions),0::bigint,'member cannot read question bank');
select is((select count(*) from public.company_quiz_answers),0::bigint,'member cannot read answers');
select is((select count(*) from public.company_game_solutions),0::bigint,'member cannot read session solutions');
select throws_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"settings"}')$$,'42501',null,'members cannot configure ranking');
select throws_ok($$select public.company_arcade_snapshot(pg_temp.arcade_id(20))$$,'42501',null,'cross-org ranking denied');
select lives_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"start","game":"quiz","locale":"th"}')$$,'member starts daily quiz');
select unalike(public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"start","game":"quiz","locale":"th"}')::text,'%correct_choice%','resuming a quiz never exposes answer keys');
select is((select count(*) from public.company_game_sessions),1::bigint,'two starts resume the same daily quiz');
reset role;
update public.company_game_sessions set started_at=clock_timestamp()-interval '5 seconds',available_at=clock_timestamp()-interval '5 seconds'
  where org_id=pg_temp.arcade_id(10) and user_id=pg_temp.arcade_id(2);
set local role authenticated;
select is((public.company_arcade_command(pg_temp.arcade_id(10),jsonb_build_object('operation','finish','session_id',
  (select id from public.company_game_sessions where game='quiz'),'answer','[0]'::jsonb,'score',99999))->>'points')::integer,20,'server checks the answer and ignores supplied score');
select is((public.company_arcade_command(pg_temp.arcade_id(10),jsonb_build_object('operation','finish','session_id',
  (select id from public.company_game_sessions where game='quiz'),'answer','[1]'::jsonb))->>'points')::integer,20,'retry returns settled points without changing the result');
select is((select count(*) from public.company_points_ledger),1::bigint,'retry awards exactly once');
select is(public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"start","game":"quiz","locale":"en"}')->'session'->>'finished','true','language switching cannot buy another daily quiz');
select lives_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"start","game":"reaction","locale":"th"}')$$,'reaction starts with server delay');
select is((public.company_arcade_command(pg_temp.arcade_id(10),jsonb_build_object('operation','finish','session_id',
  (select id from public.company_game_sessions where game='reaction'),'answer',''))->>'points')::integer,0,'premature reaction is consumed for zero points');
select throws_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"start","game":"typing","locale":"th"}')$$,'P0001',null,'rapid starts are rate-limited across games');
reset role;

-- Fixture-only settlement data to exercise the shared daily cap without waiting.
insert into public.company_game_sessions(id,org_id,user_id,game,day,started_at,available_at,expires_at,finished_at,challenge)
  select pg_temp.arcade_id(n),pg_temp.arcade_id(10),pg_temp.arcade_id(2),'typing',(now() at time zone 'Asia/Bangkok')::date,
    now()-interval '10 seconds',now()-interval '10 seconds',now()+interval '10 minutes',now(),'{}' from generate_series(100,101) n;
insert into public.company_points_ledger(session_id,org_id,user_id,day,points)
  select pg_temp.arcade_id(n),pg_temp.arcade_id(10),pg_temp.arcade_id(2),(now() at time zone 'Asia/Bangkok')::date,case when n=100 then 100 else 75 end from generate_series(100,101) n;
update public.company_game_sessions set started_at=least(available_at,clock_timestamp()-interval '10 seconds') where org_id=pg_temp.arcade_id(10);
set local role authenticated;
select lives_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"start","game":"typing","locale":"en"}')$$,'typing starts');
reset role;
update public.company_game_sessions set started_at=clock_timestamp()-interval '5 seconds',available_at=clock_timestamp()-interval '2 seconds' where finished_at is null and game='typing';
set local role authenticated;
select is((public.company_arcade_command(pg_temp.arcade_id(10),jsonb_build_object('operation','finish','session_id',
  (select id from public.company_game_sessions where game='typing' and finished_at is null),'answer','Together we build a better company'))->>'points')::integer,5,'typing award is clipped to remaining daily budget');
select is((select sum(points) from public.company_points_ledger),200::bigint,'all games share 200 points/day');
select is((public.company_arcade_snapshot(pg_temp.arcade_id(10),'games')->'rows'->0->>'game_points')::integer,200,'all-time game points come from settled ledger');
select lives_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"opt_out","hidden":true}')$$,'member opts out');
select is(jsonb_array_length(public.company_arcade_snapshot(pg_temp.arcade_id(10),'games')->'rows'),1,'opted-out member still sees own rank');

select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.arcade_id(1))::text,true);
select is(jsonb_array_length(public.company_arcade_snapshot(pg_temp.arcade_id(10),'games')->'rows'),3,'admin sees all members including opt-outs');
select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"settings","settings":{"weights":{"sales":30,"activities":20,"documents":20,"tasks":20,"games":10},"caps":{"sales":10,"activities":40,"documents":30,"tasks":20,"games":500},"visibility":"everyone","top_n":1}}');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.arcade_id(3))::text,true);
select is(jsonb_array_length(public.company_arcade_snapshot(pg_temp.arcade_id(10),'games')->'rows'),2,'public ranking hides opted-out peer');
select throws_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"settings"}')$$,'42501',null,'accountant is not a ranking admin');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.arcade_id(1))::text,true);
select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"settings","settings":{"weights":{"sales":0,"activities":0,"documents":0,"tasks":0,"games":0},"caps":{"sales":10,"activities":40,"documents":30,"tasks":20,"games":500},"visibility":"top_n","top_n":1}}');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.arcade_id(3))::text,true);
select is(jsonb_array_length(public.company_arcade_snapshot(pg_temp.arcade_id(10),'weekly')->'rows'),2,'top one returns at most one peer plus self even when every score ties');
select throws_ok($$insert into public.company_points_ledger(session_id,org_id,user_id,day,points) values(pg_temp.arcade_id(500),pg_temp.arcade_id(10),pg_temp.arcade_id(3),current_date,100)$$,'42501',null,'client ledger injection denied');
select throws_ok($$select public.company_arcade_command(pg_temp.arcade_id(10),'{"operation":"finish","session_id":"ca110000-0000-4000-8000-000000000100","answer":""}')$$,'22023',null,'cannot settle another employee session');

reset role;
-- Server-pinned completion time: no fabricated historical completion and no editable timestamp.
insert into public.projects(id,org_id,name) values(pg_temp.arcade_id(30),pg_temp.arcade_id(10),'obserp task fixture');
insert into public.project_tasks(id,org_id,project_id,title,assignee,due_date,done,status,completed_at)
  values(pg_temp.arcade_id(31),pg_temp.arcade_id(10),pg_temp.arcade_id(30),'Task',pg_temp.arcade_id(2),current_date,true,'done','2000-01-01');
select ok((select completed_at>'2000-01-02' from public.project_tasks where id=pg_temp.arcade_id(31)),'task completion timestamp is server controlled');
update public.project_tasks set completed_at='2000-01-01' where id=pg_temp.arcade_id(31);
select ok((select completed_at>'2000-01-02' from public.project_tasks where id=pg_temp.arcade_id(31)),'editing done task cannot forge its completion time');

-- Disposable ERP fixtures prove the snapshot reads source rows, period and tenant scope.
insert into public.memberships(org_id,user_id,role) values(pg_temp.arcade_id(20),pg_temp.arcade_id(2),'member');
insert into public.clients(id,org_id,name) values
  (pg_temp.arcade_id(40),pg_temp.arcade_id(10),'obserp client fixture'),
  (pg_temp.arcade_id(41),pg_temp.arcade_id(20),'obserp other client fixture');
insert into public.deals(id,org_id,client_id,title,stage,owner) values
  (pg_temp.arcade_id(42),pg_temp.arcade_id(10),pg_temp.arcade_id(40),'Won fixture','won',pg_temp.arcade_id(2)),
  (pg_temp.arcade_id(43),pg_temp.arcade_id(10),pg_temp.arcade_id(40),'Open fixture','lead',pg_temp.arcade_id(2)),
  (pg_temp.arcade_id(44),pg_temp.arcade_id(20),pg_temp.arcade_id(41),'Other workspace won fixture','won',pg_temp.arcade_id(2));
insert into public.activities(org_id,client_id,type,owner,created_at) values
  (pg_temp.arcade_id(10),pg_temp.arcade_id(40),'call',pg_temp.arcade_id(2),now()),
  (pg_temp.arcade_id(10),pg_temp.arcade_id(40),'note',pg_temp.arcade_id(2),now()),
  (pg_temp.arcade_id(10),pg_temp.arcade_id(40),'call',pg_temp.arcade_id(2),now()-interval '2 months'),
  (pg_temp.arcade_id(20),pg_temp.arcade_id(41),'call',pg_temp.arcade_id(2),now());
insert into public.expense_claims(org_id,number,employee,title,status,submitted_at,decided_by,decided_at)
  values(pg_temp.arcade_id(10),'ARCADE-EXPENSE',pg_temp.arcade_id(2),'Private expense fixture','approved',now(),pg_temp.arcade_id(1),now());
update public.project_tasks set due_date=(now() at time zone 'Asia/Bangkok')::date where id=pg_temp.arcade_id(31);
insert into public.project_tasks(org_id,project_id,title,assignee,due_date,done,status) values
  (pg_temp.arcade_id(10),pg_temp.arcade_id(30),'Late fixture',pg_temp.arcade_id(2),(now() at time zone 'Asia/Bangkok')::date-1,true,'done'),
  (pg_temp.arcade_id(10),pg_temp.arcade_id(30),'Open fixture',pg_temp.arcade_id(2),(now() at time zone 'Asia/Bangkok')::date,false,'todo'),
  (pg_temp.arcade_id(10),pg_temp.arcade_id(30),'Undated fixture',pg_temp.arcade_id(2),null,true,'done');

update public.company_ranking_settings set visibility='admins',
  caps='{"sales":10,"activities":10,"documents":10,"tasks":10,"games":1000}',
  weights='{"sales":1,"activities":0,"documents":0,"tasks":0,"games":0}' where org_id=pg_temp.arcade_id(10);
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.arcade_id(2))::text,true);
set local role authenticated;
select is((public.company_arcade_snapshot(pg_temp.arcade_id(10))->'rows'->0->>'score')::numeric,10::numeric,'sales count the owned won deal, excluding open deals and the same actor in another org');
reset role;
update public.company_ranking_settings set weights='{"sales":0,"activities":1,"documents":0,"tasks":0,"games":0}' where org_id=pg_temp.arcade_id(10);
set local role authenticated;
select is((public.company_arcade_snapshot(pg_temp.arcade_id(10))->'rows'->0->>'score')::numeric,20::numeric,'weekly activities include the logged call and note, excluding old and cross-org rows');
select is((public.company_arcade_snapshot(pg_temp.arcade_id(10),'monthly')->'rows'->0->>'score')::numeric,20::numeric,'monthly activities also respect source timestamps and workspace scope');
reset role;
update public.company_ranking_settings set weights='{"sales":0,"activities":0,"documents":1,"tasks":0,"games":0}' where org_id=pg_temp.arcade_id(10);
set local role authenticated;
select is((public.company_arcade_snapshot(pg_temp.arcade_id(10))->'rows'->0->>'score')::numeric,10::numeric,'document work credits the actual expense employee');
select unalike(public.company_arcade_snapshot(pg_temp.arcade_id(10))::text,'%Private expense fixture%','ranking never returns expense contents');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.arcade_id(1))::text,true);
select is((select (r->>'score')::numeric from jsonb_array_elements(public.company_arcade_snapshot(pg_temp.arcade_id(10))->'rows') r where r->>'user_id'=pg_temp.arcade_id(1)::text),10::numeric,'expense review credits its actual reviewer');
reset role;
update public.company_ranking_settings set weights='{"sales":0,"activities":0,"documents":0,"tasks":1,"games":0}' where org_id=pg_temp.arcade_id(10);
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.arcade_id(2))::text,true);
set local role authenticated;
select is((public.company_arcade_snapshot(pg_temp.arcade_id(10))->'rows'->0->>'score')::numeric,10::numeric,'task score includes the actual on-time completion, excluding late, undated and open tasks');
reset role;
select * from finish();
rollback;
