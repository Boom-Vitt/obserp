begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
select is(count(*) filter(where c.relrowsecurity and c.relforcerowsecurity and not has_table_privilege('anon',c.oid,'select') and not has_table_privilege('service_role',c.oid,'select')),11::bigint,'all tables registered and forced, no anonymous or service reads')
from public.rls_table_registry r join pg_class c on c.relname=r.table_name and c.relnamespace='public'::regnamespace
where r.table_name in ('data_factory_ingest_queue','data_factory_connectors','ai_bot_versions','ai_bot_eval_cases','ai_bot_benchmark_runs','ai_bot_benchmark_results','workflow_baselines','workflow_telemetry_events','ai_micro_feedback','user_satisfaction_surveys','optimization_backlog_items');
create function pg_temp.g(n int) returns uuid language sql immutable as $$
 select ('d3580000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.login(n int) returns void language sql as $$
 select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.g(n))::text,true)
$$;
insert into auth.users(id) select pg_temp.g(n) from generate_series(1,3) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
select gen_random_uuid(),pg_temp.g(n),'totp','verified',now(),now() from generate_series(1,3) n;
insert into public.organizations(id,name,slug) values(pg_temp.g(10),'Factory','factory-358');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.g(10),pg_temp.g(1),'owner'),(pg_temp.g(10),pg_temp.g(2),'member'),(pg_temp.g(10),pg_temp.g(3),'member');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.g(10),pg_temp.g(2),'technology_ops');
select pg_temp.login(1);
set local role authenticated;
select is((select count(*) from public.workflow_baselines),8::bigint,'new org has all eight workflows');
insert into public.ai_bots(id,org_id,name,visibility) values(pg_temp.g(11),pg_temp.g(10),'Agent','org');
insert into public.data_factory_ingest_queue(org_id,source_kind,redacted_prompt,redacted_reply,prompt_sha256)
 values(pg_temp.g(10),'chat','hello','hi',repeat('a',64));
select ok((select is_owner_private from public.data_factory_ingest_queue),'owner chat defaults private at database boundary');
insert into public.ai_bot_versions(id,org_id,bot_id,version_num) values(pg_temp.g(12),pg_temp.g(10),pg_temp.g(11),1);
insert into public.ai_bot_eval_cases(id,org_id,bot_id,prompt,normalized_prompt_sha256)
 values(pg_temp.g(13),pg_temp.g(10),pg_temp.g(11),'hours',repeat('b',64));
-- Keep coverage, case verdict and approver valid to isolate the aggregate score gate.
insert into public.ai_bot_benchmark_runs(id,org_id,bot_id,version_id,version_num,suite_version,
 overall_score,accuracy_score,tool_citation_score,security_score,thai_quality_score,p50_total_ms,
 eval_leak_blocked_count,total_cases,improved_count,regressed_count)
 values(pg_temp.g(14),pg_temp.g(10),pg_temp.g(11),pg_temp.g(12),1,1,99,100,100,99,100,500,0,1,0,0);
insert into public.ai_bot_benchmark_results(org_id,run_id,case_id,prompt,actual_reply,passed,security_passed,accuracy_score,tool_passed,latency_ms,delta)
 values(pg_temp.g(10),pg_temp.g(14),pg_temp.g(13),'hours','nine',true,true,100,true,500,'new');
select throws_ok($$update public.ai_bot_versions set status='active', approved_by=pg_temp.g(1)$$,'42501',null,'activation needs a secure benchmark');
update public.workspace_it_policies set it_can_manage_external_apis=true where org_id=pg_temp.g(10);
select pg_temp.login(2);
select is_empty($$select id from public.data_factory_ingest_queue$$,'IT cannot see private owner rows');
select lives_ok($$insert into public.data_factory_connectors(org_id,name,kind) values(pg_temp.g(10),'test','webhook_push')$$,'IT may manage ordinary connectors');
select throws_ok($$insert into public.data_factory_connectors(org_id,name,kind,allowed_cidr_override) values(pg_temp.g(10),'test','webhook_push','10.1.1.0/24')$$,'42501',null,'IT cannot grant an override');
select pg_temp.login(1);
update public.data_factory_ingest_queue set is_owner_private=false;
select pg_temp.login(2);
select is((select count(*) from public.data_factory_ingest_queue),1::bigint,'explicit sharing allows IT');
select throws_ok($$update public.data_factory_ingest_queue set is_owner_private=true$$,'42501',null,'IT may not change sharing');
select pg_temp.login(3);
select is_empty($$select id from public.data_factory_ingest_queue$$,'ordinary users cannot browse training');
select is_empty($$select id from public.data_factory_connectors$$,'ordinary users cannot browse connectors');
select lives_ok($$insert into public.workflow_telemetry_events(org_id,workflow_key,mode,duration_ms) values(pg_temp.g(10),'erp_report_lookup','obserp_ai',500)$$,'members may submit telemetry');
select throws_ok($$insert into public.ai_micro_feedback(org_id,user_id,message_id,helpful) values(pg_temp.g(10),pg_temp.g(2),'m1',false)$$,'42501',null,'cannot forge feedback');
insert into public.ai_micro_feedback(org_id,message_id,helpful,reason_tag) values
 (pg_temp.g(10),'m1',false,'too_slow'),(pg_temp.g(10),'m2',false,'too_slow');
update public.ai_micro_feedback set helpful=true where message_id='m1';
select pg_temp.login(1);
select is((select votes from public.optimization_backlog_items where category='too_slow'),1,'withdrawal preserves another message vote');
select pg_temp.login(3);
update public.ai_micro_feedback set helpful=false where message_id='m1';
update public.ai_micro_feedback set reason_tag='access_issue' where message_id='m1';
update public.ai_micro_feedback set device='mobile' where message_id='m1';
select pg_temp.login(1);
select is((select sum(votes) from public.optimization_backlog_items),2::bigint,'category and device changes transfer one vote');
select is((select votes from public.optimization_backlog_items where category='access_issue' and device='mobile'),1,'new device owns the vote');
select pg_temp.login(3);
select lives_ok($$insert into public.user_satisfaction_surveys(org_id,anonymous,dedup_hash,csat_score,speed_vs_traditional) values(pg_temp.g(10),true,repeat('a',64),4,5)$$,'anonymous survey accepted');
select is_empty($$select * from public.user_satisfaction_surveys$$,'no member survey enumeration');
select pg_temp.login(1);
select ok((select user_id is null from public.user_satisfaction_surveys),'anonymous response contains no user ID');
select * from finish(true);
rollback;
