begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.tc(n integer) returns uuid language sql immutable as $$
  select ('32100000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id) select pg_temp.tc(n) from generate_series(1,6) n;
insert into public.organizations(id,name,slug) values(pg_temp.tc(10),'Synthetic call team','synthetic-call-team'),(pg_temp.tc(20),'Synthetic other team','synthetic-other-team');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.tc(10),pg_temp.tc(1),'owner'),(pg_temp.tc(10),pg_temp.tc(2),'member'),
  (pg_temp.tc(10),pg_temp.tc(3),'member'),(pg_temp.tc(20),pg_temp.tc(4),'owner'),
  (pg_temp.tc(10),pg_temp.tc(5),'accountant'),(pg_temp.tc(10),pg_temp.tc(6),'admin');
update public.user_roles set role_key='telesale' where org_id=pg_temp.tc(10) and user_id in (pg_temp.tc(2), pg_temp.tc(3));
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.tc(1))::text,true);
set local role authenticated;
insert into public.telesale_dispositions(id,org_id,outcome,label_th,label_en) values
  (pg_temp.tc(100),pg_temp.tc(10),'callback','โทรกลับ','Callback'),
  (pg_temp.tc(101),pg_temp.tc(10),'no_answer','ไม่รับสาย','No answer');
insert into public.telesale_targets(org_id,agent_id,daily_calls,daily_connects,daily_conversions) values
  (pg_temp.tc(10),pg_temp.tc(2),40,10,2),(pg_temp.tc(10),pg_temp.tc(3),20,5,1);
select is((select count(*)::integer from public.telesale_target_history),2,'target creation records effective-day snapshots');
update public.telesale_targets set daily_calls=50 where agent_id=pg_temp.tc(2);
select is((select daily_calls from public.telesale_target_history where agent_id=pg_temp.tc(2)),50,'same-day edits replace the daily snapshot');
select is((select count(*)::integer from public.telesale_target_history where agent_id=pg_temp.tc(2)),1,'same-day edits do not duplicate history');
select throws_ok($$insert into public.telesale_targets(org_id,agent_id) values(pg_temp.tc(10),pg_temp.tc(4))$$,'42501',null,'foreign agents cannot receive a target');
select throws_ok($$insert into public.telesale_targets(org_id,agent_id) values(pg_temp.tc(10),pg_temp.tc(5))$$,'42501',null,'accountants cannot receive a target');
select throws_ok($$update public.telesale_target_history set daily_calls=999$$,'42501',null,'history cannot be edited directly');
select throws_ok($$insert into public.telesale_target_history(org_id,agent_id,effective_date,daily_calls,daily_connects,daily_conversions) values(pg_temp.tc(10),pg_temp.tc(2),current_date,1,1,1)$$,'42501',null,'history cannot be forged');
select throws_ok($$update public.telesale_targets set daily_calls=-1 where agent_id=pg_temp.tc(2)$$,'23514',null,'target counts reject negative values');
reset role;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.tc(4))::text,true);
set local role authenticated;
insert into public.telesale_dispositions(id,org_id,outcome,label_th,label_en) values(pg_temp.tc(200),pg_temp.tc(20),'no_answer','ไม่รับสาย','Other no answer');
select is((select count(*)::integer from public.telesale_dispositions),1,'dispositions are workspace scoped');
select is((select count(*)::integer from public.telesale_targets),0,'targets are workspace scoped');
select is((select count(*)::integer from public.telesale_target_history),0,'history is workspace scoped');
reset role;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.tc(2))::text,true);
set local role authenticated;
select is((select count(*)::integer from public.telesale_targets),1,'agents read only their own targets');
select is((select count(*)::integer from public.telesale_target_history),1,'agents read only their own history');
select is((select count(*)::integer from public.telesale_dispositions),2,'agents read workspace dispositions');
select throws_ok($$insert into public.telesale_dispositions(org_id,outcome,label_th,label_en) values(pg_temp.tc(10),'sale','ขาย','Sale')$$,'42501',null,'agents cannot configure dispositions');
with changed as (update public.telesale_targets set daily_calls=999 returning 1)
select is((select count(*)::integer from changed),0,'agents cannot change targets');
insert into public.telesale_calls(id,org_id,agent_id,number,started_at) values(pg_temp.tc(300),pg_temp.tc(10),pg_temp.tc(2),'+6621234567',now()-interval '2 hours');
select throws_ok($$update public.telesale_calls set outcome='no_answer',ended_at=now() where id=pg_temp.tc(300)$$,'23514',null,'configured dispositions cannot be bypassed');
select throws_ok($$update public.telesale_calls set outcome='sale',disposition_id=pg_temp.tc(101),ended_at=now() where id=pg_temp.tc(300)$$,'23514',null,'disposition and outcome must agree');
select throws_ok($$update public.telesale_calls set outcome='no_answer',disposition_id=pg_temp.tc(200),ended_at=now() where id=pg_temp.tc(300)$$,'23514',null,'foreign dispositions are rejected');
update public.telesale_calls set outcome='no_answer',disposition_id=pg_temp.tc(101),ended_at=now() where id=pg_temp.tc(300);
select is((select outcome from public.telesale_calls where id=pg_temp.tc(300)),'no_answer','active workspace disposition accepts its outcome');
insert into public.telesale_calls(id,org_id,agent_id,number,started_at,ended_at,consent,outcome,disposition_id,follow_up_at) values
  (pg_temp.tc(301),pg_temp.tc(10),pg_temp.tc(2),'+6621234567',now()-interval '2 hours',now()-interval '1 hour','declined','callback',pg_temp.tc(100),now()-interval '30 minutes'),
  (pg_temp.tc(302),pg_temp.tc(10),pg_temp.tc(2),'+6621234567',now()-interval '2 hours',now()-interval '1 hour','declined','callback',pg_temp.tc(100),now()+interval '2 hours'),
  (pg_temp.tc(303),pg_temp.tc(10),pg_temp.tc(2),'+6621234567',now()-interval '2 hours',now()-interval '1 hour','declined','callback',pg_temp.tc(100),now()-interval '10 minutes');
update public.activities set done=true where id=(select follow_up_activity_id from public.telesale_calls where id=pg_temp.tc(303));
select throws_ok($$select public.queue_telesale_callback_reminders()$$,'42501',null,'agents cannot execute privileged reminder scans');
select throws_ok($$select * from private.telesale_callback_reminders$$,'42501',null,'agents cannot read the reminder ledger');
reset role;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.tc(6))::text,true);
set local role authenticated;
update public.telesale_dispositions set active=false where id=pg_temp.tc(101);
select is((select active from public.telesale_dispositions where id=pg_temp.tc(101)),false,'administrators can configure dispositions');
select throws_ok($$insert into public.telesale_calls(org_id,agent_id,number,started_at,ended_at,outcome,disposition_id) values(pg_temp.tc(10),pg_temp.tc(6),'+6621234567',now()-interval '1 minute',now(),'no_answer',pg_temp.tc(101))$$,'23514',null,'inactive dispositions are rejected');
reset role;
select set_config('request.jwt.claims',json_build_object('role','service_role')::text,true);
set local role service_role;
select is((public.queue_telesale_callback_reminders()->>'queued')::integer,1,'only due open callbacks are processed');
select is((public.queue_telesale_callback_reminders()->>'queued')::integer,0,'retries do not repeat a reminder');
reset role;
select is((select count(*)::integer from public.notifications where event='telesale_callback'),1,'the due callback reaches the existing notification center');
select is((select recipient_id from public.notifications where event='telesale_callback'),pg_temp.tc(2),'reminders target the assigned agent');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.tc(2))::text,true);
set local role authenticated;
update public.telesale_calls set follow_up_at=now()-interval '5 minutes' where id=pg_temp.tc(301);
insert into public.notification_preferences(org_id,user_id,event,in_app) values(pg_temp.tc(10),pg_temp.tc(2),'telesale_callback',false);
reset role;
select set_config('request.jwt.claims',json_build_object('role','service_role')::text,true);
set local role service_role;
select is((public.queue_telesale_callback_reminders()->>'queued')::integer,1,'rescheduling allows a new reminder attempt');
select is((public.queue_telesale_callback_reminders()->>'queued')::integer,0,'muted reminders are not retried indefinitely');
reset role;
select is((select count(*)::integer from public.notifications where event='telesale_callback'),1,'in-app notification preferences are respected');
select is((select count(*)::integer from private.telesale_callback_reminders),2,'delivery deduplicates each scheduled instant');
select ok((select bool_and(relrowsecurity and relforcerowsecurity) from pg_class where oid in ('public.telesale_dispositions'::regclass,'public.telesale_targets'::regclass,'public.telesale_target_history'::regclass)),'configuration and history enforce RLS');
delete from public.user_roles where org_id=pg_temp.tc(10) and user_id=pg_temp.tc(2);
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.tc(2))::text,true);
set local role authenticated;
select is((select count(*)::integer from public.telesale_target_history),0,'workspace membership alone cannot bypass telesale module permission');
reset role;
select * from finish();
rollback;
