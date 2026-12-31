begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
select is(count(*) filter(where c.relrowsecurity and c.relforcerowsecurity and not has_table_privilege('anon',c.oid,'select') and not has_table_privilege('service_role',c.oid,'select')),16::bigint,'all tables registered and forced, no anonymous or service reads')
from public.rls_table_registry r join pg_class c on c.relname=r.table_name and c.relnamespace='public'::regnamespace
where r.table_name in ('data_factory_ingest_queue','data_factory_connectors','ai_bot_versions','ai_bot_eval_cases','ai_bot_benchmark_runs','ai_bot_benchmark_results','workflow_baselines','workflow_telemetry_events','ai_micro_feedback','user_satisfaction_surveys','optimization_backlog_items','org_custom_roles','org_user_custom_roles','agent_conversations','agent_memories','ai_bot_memories');
create function pg_temp.g(n int) returns uuid language sql immutable as $$
 select ('d3580000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.login(n int) returns void language sql as $$
 select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.g(n))::text,true)
$$;
insert into auth.users(id) select pg_temp.g(n) from generate_series(1,6) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
select gen_random_uuid(),pg_temp.g(n),'totp','verified',now(),now() from generate_series(1,6) n;
insert into public.organizations(id,name,slug) values(pg_temp.g(10),'Factory','factory-358');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.g(10),pg_temp.g(1),'owner'),(pg_temp.g(10),pg_temp.g(2),'member'),(pg_temp.g(10),pg_temp.g(3),'member');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.g(10),pg_temp.g(2),'technology_ops');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.g(10),pg_temp.g(4),'admin'),(pg_temp.g(10),pg_temp.g(5),'member'),(pg_temp.g(10),pg_temp.g(6),'member');
delete from public.user_roles where user_id=pg_temp.g(6);
insert into public.user_roles(org_id,user_id,role_key) values
 (pg_temp.g(10),pg_temp.g(5),'grp_exec'),(pg_temp.g(10),pg_temp.g(6),'internal_audit');
insert into public.ai_micro_feedback(org_id,user_id,message_id,helpful) values(pg_temp.g(10),pg_temp.g(1),'rated',true);
insert into public.user_satisfaction_surveys(org_id,anonymous,dedup_hash,csat_score,speed_vs_traditional)
 values(pg_temp.g(10),true,repeat('d',64),4,5);
update public.workspace_it_policies set it_can_train_bots=false,it_can_manage_external_apis=false where org_id=pg_temp.g(10);
select pg_temp.login(4);
set local role authenticated;
select lives_ok($$insert into public.data_factory_ingest_queue(org_id,source_kind,redacted_prompt,redacted_reply,prompt_sha256)
 values(pg_temp.g(10),'upload','hello','hi',repeat('a',64))$$,'admin stages uploads');
select lives_ok($$insert into public.data_factory_connectors(org_id,name,kind) values(pg_temp.g(10),'test','webhook_push')$$,'admin manages connectors');
select is((select count(*) from public.data_factory_ingest_queue),1::bigint,'admin reads examples');
select is((select count(*) from public.data_factory_connectors),1::bigint,'admin reads connectors');
select is((select count(*) from public.workflow_baselines),8::bigint,'admin reads baselines');
select is((select count(*) from public.ai_micro_feedback),1::bigint,'admin reads feedback');
select pg_temp.login(1);
update public.workspace_it_policies set it_can_train_bots=true,it_can_view_staff_chats_redacted=true;
insert into public.data_factory_ingest_queue(id,org_id,source_kind,redacted_prompt,redacted_reply,prompt_sha256)
 values(pg_temp.g(21),pg_temp.g(10),'chat','owner chat','reply',repeat('b',64)),
       (pg_temp.g(22),pg_temp.g(10),'correction','owner correction','reply',repeat('c',64));
select is((select count(*) from public.data_factory_ingest_queue where is_owner_private),2::bigint,'owner can see the two private examples');
select pg_temp.login(3);
insert into public.data_factory_ingest_queue(id,org_id,source_kind,redacted_prompt,redacted_reply,prompt_sha256)
 values(pg_temp.g(23),pg_temp.g(10),'chat','shared chat','reply',repeat('d',64));
select pg_temp.login(4);
select is_empty($$select id from public.data_factory_ingest_queue where is_owner_private$$,'admin cannot read owner-private chat or correction');
select is_empty($$update public.data_factory_ingest_queue set status='rejected' where id in (pg_temp.g(21),pg_temp.g(22)) returning id$$,'admin cannot review owner-private examples');
select is((select status from public.data_factory_ingest_queue where id=pg_temp.g(23)),'staging','admin can read eligible staff chat');
select results_eq($$update public.data_factory_ingest_queue set status='approved' where id=pg_temp.g(23) returning status$$,array['approved'],'admin can review eligible staff chat');
select pg_temp.login(1);
select is((select count(*) from public.data_factory_ingest_queue where is_owner_private and status='staging'),2::bigint,'both private examples stayed unchanged');
update public.workspace_it_policies set it_can_view_staff_chats_redacted=false;
select pg_temp.login(4);
select is_empty($$select id from public.data_factory_ingest_queue where id=pg_temp.g(23)$$,'staff chat gate applies to admin');
select is_empty($$update public.data_factory_ingest_queue set status='rejected' where id=pg_temp.g(23) returning id$$,'staff chat gate also protects review');
select pg_temp.login(5);
select is((select count(*) from public.workflow_baselines),8::bigint,'exec reads baselines');
select is((select count(*) from public.ai_micro_feedback),1::bigint,'exec reads feedback');
select is((select count(*) from public.user_satisfaction_surveys),1::bigint,'exec reads surveys');
select is_empty($$update public.workflow_baselines set updated_by=auth.uid() returning id$$,'exec cannot update');
select throws_ok($$insert into public.workflow_baselines default values$$,'42501',null,'exec cannot insert');
select pg_temp.login(3);
select is_empty($$select id from public.workflow_baselines$$,'member cannot read baselines');
select is_empty($$select id from public.ai_micro_feedback$$,'member cannot read other votes');
select pg_temp.login(6);
select is_empty($$select id from public.workflow_baselines$$,'auditor denied');
select is_empty($$select id from public.data_factory_connectors$$,'auditor cannot see connectors');
select pg_temp.login(2);
select throws_ok($$insert into public.org_custom_roles(org_id,slug,name_th,name_en,category)
 values(pg_temp.g(10),'ordinary','สมาชิก','Member','bot_only')$$,'42501',null,'bot permission alone cannot create role');
select pg_temp.login(1);
update public.workspace_it_policies set it_can_create_staff_accounts=true,it_can_create_bots=false;
select pg_temp.login(2);
select throws_ok($$insert into public.org_custom_roles(org_id,slug,name_th,name_en,category)
 values(pg_temp.g(10),'staff','สมาชิก','Staff','bot_only')$$,'42501',null,'IT staff permission does not delegate profiles');
reset role;
insert into public.org_sites(org_id,site_code,name) values(pg_temp.g(10),'A','Alpha');
insert into public.agent_memories(id,org_id,user_id,content,site_codes) values
 (pg_temp.g(41),pg_temp.g(10),pg_temp.g(1),'Alpha only','{A}'),
 (pg_temp.g(42),pg_temp.g(10),pg_temp.g(1),'Beta only','{B}'),
 (pg_temp.g(43),pg_temp.g(10),pg_temp.g(1),'Everywhere','{}');
select pg_temp.login(1);
set local role authenticated;
select is((select array_agg(id order by id) from public.agent_memories),array[pg_temp.g(41),pg_temp.g(43)],'single-site owner reads their own site and shared memories');
reset role;
insert into public.org_sites(org_id,site_code,name) values(pg_temp.g(10),'B','Beta');
set local role authenticated;
select public.select_operating_site(pg_temp.g(10),'B');
select is((select array_agg(id order by id) from public.agent_memories),array[pg_temp.g(42),pg_temp.g(43)],'a real switch drops the other site');
select * from finish();
rollback;
