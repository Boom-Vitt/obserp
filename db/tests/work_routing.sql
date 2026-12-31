-- Unseeded disposable database only; all synthetic fixtures roll back.
begin;
create schema if not exists extensions;
create extension if not exists pgtap with schema extensions;
grant usage on schema extensions to authenticated;
set local search_path=public,extensions;
select no_plan();

select is((select count(*)::int from pg_catalog.pg_class c
  join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
  left join public.privacy_classification p on p.table_name=c.relname and p.column_name=a.attname
  where n.nspname='public' and c.relname in ('work_routing','work_routing_budgets','work_routing_overrides')
    and (p.classification is distinct from 'personal' or p.protection is distinct from 'unverified' or p.review_required is distinct from true)),0,
  'every routing column has conservative classification metadata requiring review');

insert into auth.users(id) values
 ('a3660000-0000-4000-8000-000000000001'),('a3660000-0000-4000-8000-000000000002'),
 ('a3660000-0000-4000-8000-000000000003'),('a3660000-0000-4000-8000-000000000004');
insert into public.organizations(id,name,slug) values
 ('a3660000-0000-4000-8000-000000000010','Synthetic routing A','synthetic-routing-a'),
 ('a3660000-0000-4000-8000-000000000020','Synthetic routing B','synthetic-routing-b');
insert into public.memberships(org_id,user_id,role) values
 ('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000001','owner'),
 ('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000002','member'),
 ('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000003','member'),
 ('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000004','admin'),
 ('a3660000-0000-4000-8000-000000000020','a3660000-0000-4000-8000-000000000003','owner');
insert into public.projects(id,org_id,name) values
 ('a3660000-0000-4000-8000-000000000030','a3660000-0000-4000-8000-000000000010','Synthetic internal project'),
 ('a3660000-0000-4000-8000-000000000031','a3660000-0000-4000-8000-000000000020','Synthetic foreign project');
insert into public.project_tasks(id,org_id,project_id,title,assignee) values
 ('a3660000-0000-4000-8000-000000000040','a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000030','Synthetic draft checklist','a3660000-0000-4000-8000-000000000002'),
 ('a3660000-0000-4000-8000-000000000041','a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000030','Salary review','a3660000-0000-4000-8000-000000000002'),
 ('a3660000-0000-4000-8000-000000000042','a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000030','Synthetic peer checklist','a3660000-0000-4000-8000-000000000003'),
 ('a3660000-0000-4000-8000-000000000043','a3660000-0000-4000-8000-000000000020','a3660000-0000-4000-8000-000000000031','Synthetic foreign checklist','a3660000-0000-4000-8000-000000000003');

select is((select count(*)::int from public.work_routing),4,'assignment trigger queues tasks');
select is((select count(*)::int from public.work_routing where route='human_only' and category='unknown'),4,'unknown assignments start human-only');
select ok(not has_table_privilege('authenticated','public.work_routing','UPDATE'),'session cannot forge routing decisions');
select ok(not has_table_privilege('authenticated','public.work_routing_overrides','INSERT'),'session cannot forge override history');
select ok(not has_table_privilege('service_role','public.work_routing','UPDATE'),'worker has no direct routing table grant');
select ok(not has_table_privilege('anon','public.work_routing','SELECT'),'anonymous cannot read work routing');
select ok((select relforcerowsecurity from pg_class where oid='public.work_routing'::regclass),'routing forces RLS');
select ok(not has_function_privilege('authenticated','public.claim_work_routing()','EXECUTE'),'session cannot claim work');
select ok(not has_function_privilege('authenticated','public.finish_work_routing(uuid,uuid,integer,uuid,text,numeric,text,text)','EXECUTE'),'session cannot submit AI results');
select ok(not has_function_privilege('service_role','public.override_work_routing(uuid,uuid,integer,text,text)','EXECUTE'),'worker cannot impersonate owner overrides');

select set_config('request.jwt.claims','{"role":"authenticated","sub":"a3660000-0000-4000-8000-000000000002","aal":"aal1"}',true);
set local role authenticated;
select is((select count(*)::int from public.work_routing),2,'member reads only own assigned work');
select throws_ok($$select public.configure_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',1,'internal')$$,'42501',null,'member cannot classify');
select throws_ok($$select public.set_work_routing_budget('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000002',10)$$,'42501',null,'member cannot grant own budget');
select throws_ok($$select public.override_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',1,'ai_only','Synthetic override')$$,'42501',null,'member cannot override');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"a3660000-0000-4000-8000-000000000004","aal":"aal1"}',true);
set local role authenticated;
select is((select count(*)::int from public.work_routing),0,'admin does not inherit owner routing visibility');
select throws_ok($$select public.override_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',1,'ai_only','Synthetic override')$$,'42501',null,'admin cannot override');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"a3660000-0000-4000-8000-000000000001","aal":"aal1"}',true);
set local role authenticated;
select is((select count(*)::int from public.work_routing),3,'owner reads workspace routes only');
select throws_ok($$select public.configure_work_routing('a3660000-0000-4000-8000-000000000020','a3660000-0000-4000-8000-000000000043',1,'internal')$$,'42501',null,'owner cannot classify foreign workspace');
select throws_ok($$select public.configure_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',null,'internal')$$,'40001',null,'null owner revision fails closed');
select public.override_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',1,'ai_only','Synthetic unknown work override');
select is((select route from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'human_only','unknown work caps owner override');
select is((select requested_route from public.work_routing_overrides limit 1),'ai_only','override records requested route');
select is((select applied_route from public.work_routing_overrides limit 1),'human_only','override records applied cap');
select public.configure_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000041',1,'internal');
select is((select category from public.work_routing where task_id='a3660000-0000-4000-8000-000000000041'),'hr','title guardrail raises owner classification');
select public.override_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000041',2,'ai_only','Synthetic salary override');
select is((select route from public.work_routing where task_id='a3660000-0000-4000-8000-000000000041'),'human_only','HR remains human-only');
select public.configure_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',2,'internal');
reset role;
select is(public.claim_work_routing(),' {"handled":true}'::jsonb,'missing budget does not call AI');
select is((select reason from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'budget_exhausted','missing budget is exhausted');

set local role authenticated;
select public.set_work_routing_budget('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000002',2);
select public.configure_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',3,'internal');
reset role;
create temp table routing_claim(payload jsonb);
insert into routing_claim select public.claim_work_routing();
select is((select payload->>'taskId' from routing_claim),'a3660000-0000-4000-8000-000000000040','claim returns the assigned task');
select is((select remaining from public.work_routing_budgets where user_id='a3660000-0000-4000-8000-000000000002'),1,'claim reserves one model call');
select ok(not public.finish_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',null,null,'ai_only',0.99,null,'internal'),'null worker CAS inputs are rejected');
select ok(not public.finish_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',4,'a3660000-0000-4000-8000-000000000099','ai_only',0.99,null,'internal'),'forged worker claim is rejected');
select ok(public.finish_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',4,(select (payload->>'claimId')::uuid from routing_claim),'ai_only',0.79,null,'internal'),'low-confidence completion accepted safely');
select is((select route from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'human_only','low confidence forces human');
select is((select reason from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'low_confidence','low confidence explains fallback');
select ok(not public.finish_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',4,(select (payload->>'claimId')::uuid from routing_claim),'ai_only',0.99,null,'internal'),'completion replay is rejected');
set local role authenticated;
select public.override_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',4,'human_with_ai','Synthetic review preference');
select is((select route from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'human_with_ai','owner can override safe internal work');
select public.configure_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',5,'internal');
reset role;
truncate routing_claim;
insert into routing_claim select public.claim_work_routing();
select is((select payload->'feedback'->0->>'reason' from routing_claim),'Synthetic review preference','later triage receives member/category owner feedback');
select ok(public.finish_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',6,(select (payload->>'claimId')::uuid from routing_claim),'ai_only',0.99,null,'legal'),'agent can raise a sensitive category');
select is((select category from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'legal','AI-raised category persists');
set local role authenticated;
select public.override_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',6,'ai_only','Synthetic legal override');
select is((select route from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'human_only','AI-raised legal work caps subsequent override');
update public.project_tasks set title='Synthetic revised checklist' where id='a3660000-0000-4000-8000-000000000040';
select is((select category from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'unknown','title change resets classification');
select public.configure_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',8,'internal');
select public.set_work_routing_budget('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000002',2);
reset role;
truncate routing_claim;
insert into routing_claim select public.claim_work_routing();
set local role authenticated;
update public.project_tasks set assignee='a3660000-0000-4000-8000-000000000003' where id='a3660000-0000-4000-8000-000000000040';
reset role;
select ok(not public.finish_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',9,(select (payload->>'claimId')::uuid from routing_claim),'ai_only',0.99,null,'internal'),'reassignment invalidates in-flight claim');
select is((select route from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'human_only','reassigned work stays conservative');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"a3660000-0000-4000-8000-000000000002","aal":"aal1"}',true);
set local role authenticated;
select is((select count(*)::int from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),0,'previous assignee cannot read reassigned routing');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"a3660000-0000-4000-8000-000000000001","aal":"aal1"}',true);
set local role authenticated;
select public.configure_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',10,'internal');
select public.set_work_routing_budget('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000003',1);
reset role;
truncate routing_claim;
insert into routing_claim select public.claim_work_routing();
update public.work_routing set lease_until=now()-interval '1 second' where task_id='a3660000-0000-4000-8000-000000000040';
select ok(not public.finish_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',11,(select (payload->>'claimId')::uuid from routing_claim),'ai_only',0.99,null,'internal'),'expired worker result is rejected');
select is(public.claim_work_routing(),'{"handled":true}'::jsonb,'expired claim falls back without new model call');
select is((select reason from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'worker_timeout','expired lease records timeout');
select is((select remaining from public.work_routing_budgets where user_id='a3660000-0000-4000-8000-000000000003'),0,'timeout does not reserve a second call');

insert into public.clients(id,org_id,name) values('a3660000-0000-4000-8000-000000000050','a3660000-0000-4000-8000-000000000010','Synthetic customer');
update public.projects set client_id='a3660000-0000-4000-8000-000000000050' where id='a3660000-0000-4000-8000-000000000030';
select is((select category from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'unknown','project client change resets classification');
set local role authenticated;
select public.configure_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',12,'internal');
select is((select category from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'customer_facing','client project cannot be classified internal');
select public.override_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',13,'ai_only','Synthetic customer override');
select is((select route from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'human_only','client work caps owner override');
reset role;
select is(private.routing_category('internal','Synthetic tax review',null),'finance','finance title guardrail');
select is(private.routing_category('internal','Synthetic contract review',null),'legal','legal title guardrail');
select is(private.routing_category('internal','สรุปภาษี',null),'finance','Thai title guardrail');
select is(private.routing_category('internal','แจ้งลูกค้า',null),'customer_facing','Thai customer guardrail');

update public.projects set client_id=null where id='a3660000-0000-4000-8000-000000000030';
set local role authenticated;
select public.configure_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',(select revision from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'internal');
select public.set_work_routing_budget('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000003',2);
reset role;
truncate routing_claim;
insert into routing_claim select public.claim_work_routing();
select ok(public.finish_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',(select (payload->>'revision')::integer from routing_claim),(select (payload->>'claimId')::uuid from routing_claim),'ai_only',0.99,null,'internal'),'safe high-confidence AI recommendation completes');
select is((select route from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'ai_only','safe internal work can route to AI');
set local role authenticated;
select public.configure_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',(select revision from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'internal');
reset role;
truncate routing_claim;
insert into routing_claim select public.claim_work_routing();
set local role authenticated;
select public.set_member_roles('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000003',array['sales']);
reset role;
select ok(public.finish_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',(select (payload->>'revision')::integer from routing_claim),(select (payload->>'claimId')::uuid from routing_claim),'ai_only',0.99,null,'internal'),'completion rechecks permissions after claim');
select is((select route from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'human_only','revoked project access prevents AI routing');
set local role authenticated;
select public.override_work_routing('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000040',(select revision from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'ai_only','Synthetic permission override');
select is((select route from public.work_routing where task_id='a3660000-0000-4000-8000-000000000040'),'human_only','owner override cannot grant missing assignee project access');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"a3660000-0000-4000-8000-000000000003","aal":"aal1"}',true);
set local role authenticated;
select is((select count(*)::int from public.work_routing where org_id='a3660000-0000-4000-8000-000000000010'),0,'module-revoked assignee cannot read routing rows');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"a3660000-0000-4000-8000-000000000001"}',true);
set local role authenticated;
select is((select count(*)::int from public.work_routing),0,'missing session assurance cannot read routing');
select throws_ok($$select public.set_work_routing_budget('a3660000-0000-4000-8000-000000000010','a3660000-0000-4000-8000-000000000002',10)$$,'42501',null,'missing session assurance cannot set budget');
reset role;

select * from finish();
rollback;
