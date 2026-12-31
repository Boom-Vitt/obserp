begin;
create temporary table ops_test_counter (n integer not null);
insert into ops_test_counter values(0);
grant all on ops_test_counter to authenticated;
create function pg_temp.ops_ok(p_condition boolean,p_label text) returns text language plpgsql as $$
declare n integer;
begin
  if p_condition is distinct from true then raise exception 'Failed: %',p_label; end if;
  update ops_test_counter c set n=c.n+1 returning c.n into n;
  return 'ok '||n||' - '||p_label;
end $$;
create function pg_temp.ops_denied(p_sql text) returns boolean language plpgsql as $$
begin
  execute p_sql;
  return false;
exception when insufficient_privilege then return true;
end $$;
select '1..49';

insert into auth.users(id) values
  ('f3720000-0000-4000-8000-000000000001'),
  ('f3720000-0000-4000-8000-000000000002'),
  ('f3720000-0000-4000-8000-000000000003'),
  ('f3720000-0000-4000-8000-000000000004');
insert into public.organizations(id,name,slug) values
  ('f3720000-0000-4000-8000-000000000010','Synthetic ops A','synthetic-ops-a'),
  ('f3720000-0000-4000-8000-000000000020','Synthetic ops B','synthetic-ops-b');
insert into public.memberships(org_id,user_id,role) values
  ('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000001','owner'),
  ('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000002','member'),
  ('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000003','accountant'),
  ('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000004','admin');
insert into public.projects(id,org_id,name,status) values
  ('f3720000-0000-4000-8000-000000000030','f3720000-0000-4000-8000-000000000010','Synthetic paused project','paused'),
  ('f3720000-0000-4000-8000-000000000031','f3720000-0000-4000-8000-000000000020','Foreign paused project','paused');
insert into public.project_tasks(org_id,project_id,title,updated_at)
  select 'f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000030','Synthetic stale task '||n,now()-interval '8 days' from generate_series(1,21) n;
insert into public.project_tasks(org_id,project_id,title,done,updated_at) values
  ('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000030','Synthetic done task',true,now()-interval '8 days'),
  ('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000030','Synthetic fresh task',false,now()),
  ('f3720000-0000-4000-8000-000000000020','f3720000-0000-4000-8000-000000000031','Foreign stale task',false,now()-interval '8 days');
insert into public.expense_claims(org_id,number,employee,title,status,submitted_at) values
  ('f3720000-0000-4000-8000-000000000010','EXP-SYNTHETIC-1','f3720000-0000-4000-8000-000000000002','Synthetic overdue claim','submitted',now()-interval '8 days'),
  ('f3720000-0000-4000-8000-000000000010','EXP-SYNTHETIC-2','f3720000-0000-4000-8000-000000000002','Synthetic recent claim','submitted',now());
insert into public.outbound_events(id,org_id,event_type,status,attempts,next_attempt_at,lease_token,lease_expires_at) values
  ('f3720000-0000-4000-8000-000000000040','f3720000-0000-4000-8000-000000000010','synthetic.failed','failed',3,now()+interval '1 hour',null,null),
  ('f3720000-0000-4000-8000-000000000041','f3720000-0000-4000-8000-000000000010','synthetic.leased','failed',2,now(),gen_random_uuid(),now()+interval '1 hour'),
  ('f3720000-0000-4000-8000-000000000042','f3720000-0000-4000-8000-000000000010','synthetic.delivered','delivered',1,now(),null,null),
  ('f3720000-0000-4000-8000-000000000043','f3720000-0000-4000-8000-000000000010','synthetic.stale','queued',2,now()-interval '16 minutes',gen_random_uuid(),now()-interval '1 minute'),
  ('f3720000-0000-4000-8000-000000000044','f3720000-0000-4000-8000-000000000020','synthetic.foreign','failed',1,now(),null,null);
insert into public.ops_agent_runs(org_id,actor_id,status,duration_ms,cost_satang,created_at) values
  ('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000001','completed',50,123,now()),
  ('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000001','failed',100,null,now()),
  ('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000001','completed',100,999,now()-interval '31 days'),
  ('f3720000-0000-4000-8000-000000000020',null,'completed',100,999,now());

select pg_temp.ops_ok(not has_table_privilege('authenticated','public.ops_agent_runs','INSERT'),'authenticated actors cannot assert costs');
select pg_temp.ops_ok(not has_function_privilege('anon','public.ops_health_snapshot(uuid)','EXECUTE'),'anonymous snapshot denied');
select pg_temp.ops_ok(not has_function_privilege('service_role','public.retry_ops_job(uuid,uuid)','EXECUTE'),'machine role cannot impersonate a repair actor');
select pg_temp.ops_ok((select relrowsecurity and relforcerowsecurity from pg_class where oid='public.ops_agent_runs'::regclass),'usage forces RLS');
select pg_temp.ops_ok((select count(*)=13 and bool_and(classification='personal' and protection='unverified' and review_required)
  from public.privacy_classification where table_name='ops_agent_runs'),'usage columns registered for conservative privacy review');

select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3720000-0000-4000-8000-000000000001","aal":"aal1"}',true);
set local role authenticated;
select pg_temp.ops_ok((public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>>'{sections,stale,count}')::int=21,'full stale count excludes done fresh and foreign tasks');
select pg_temp.ops_ok(jsonb_array_length(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>'{sections,stale,items}')=20,'risk detail is bounded');
select pg_temp.ops_ok(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>>'{sections,blocked,count}'='1','only active workspace paused projects');
select pg_temp.ops_ok(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>>'{sections,approval,count}'='1','approval age threshold');
select pg_temp.ops_ok(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>>'{jobs,count}'='2','live leases and delivered jobs excluded');
select pg_temp.ops_ok(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>'{agent}' @> '{"runs":2,"unmetered_runs":1,"known_cost_satang":"123"}','cost distinguishes known unmetered and old foreign runs');
select pg_temp.ops_ok(pg_temp.ops_denied($q$select public.ops_health_snapshot('f3720000-0000-4000-8000-000000000020')$q$),'foreign workspace snapshot denied');
select pg_temp.ops_ok(not public.retry_ops_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000041'),'live lease repair refused');
select pg_temp.ops_ok(not public.retry_ops_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000042'),'delivered repair refused');
select pg_temp.ops_ok(not public.retry_ops_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000044'),'foreign job repair refused');
select pg_temp.ops_ok(public.retry_ops_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000040'),'failed job requeued');
select pg_temp.ops_ok(not public.retry_ops_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000040'),'replayed repair is a no-op');
select pg_temp.ops_ok((select status='queued' and attempts=3 and lease_token is null from public.outbound_events where id='f3720000-0000-4000-8000-000000000040'),'repair preserves attempts and clears lease');
select pg_temp.ops_ok((select count(*)=1 from public.audit_log where org_id='f3720000-0000-4000-8000-000000000010' and action='retry_queued'),'one atomic repair audit entry');
select pg_temp.ops_ok(public.retry_ops_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000043'),'expired lease is repairable');

reset role;
-- Built-in matrix rows are guarded against updates and deletes (#340); this test revokes them on purpose.
alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions where role_key='owner' and permission_key in ('projects:access','tickets:access','automation:access','assistant:access','reports:access','finance:access','notifications:access','work:access');
alter table public.role_permissions enable trigger guard_role_permissions;
set local role authenticated;
select pg_temp.ops_ok(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>'{sections,stale}' is null and public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')->'jobs'='null'::jsonb,'module revocation suppresses source data');
select pg_temp.ops_ok((select count(*)=0 from public.ops_agent_runs),'module revocation also enforces raw usage RLS');
select pg_temp.ops_ok(pg_temp.ops_denied($q$select public.retry_ops_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000040')$q$),'repair requires automation module');

reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3720000-0000-4000-8000-000000000002","aal":"aal1"}',true);
set local role authenticated;
select pg_temp.ops_ok(pg_temp.ops_denied($q$select public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')$q$),'member denied ops summary');
select public.record_ops_agent_run('f3720000-0000-4000-8000-000000000010','completed',50);
select pg_temp.ops_ok((select count(*)=0 from public.ops_agent_runs),'member cannot read usage even after own metadata recording');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3720000-0000-4000-8000-000000000003","aal":"aal1"}',true);
set local role authenticated;
select pg_temp.ops_ok(pg_temp.ops_denied($q$select public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')$q$),'accountant denied owner summary');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3720000-0000-4000-8000-000000000004","aal":"aal1"}',true);
set local role authenticated;
select pg_temp.ops_ok(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>>'{sections,stale,count}'='21','admin can read summary');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3720000-0000-4000-8000-000000000004","aal":"unknown"}',true);
set local role authenticated;
select pg_temp.ops_ok(pg_temp.ops_denied($q$select public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')$q$),'unknown session assurance fails closed');
reset role;
select pg_temp.ops_ok((select cost_satang is null and actor_id='f3720000-0000-4000-8000-000000000002' from public.ops_agent_runs where actor_id='f3720000-0000-4000-8000-000000000002'),'metadata RPC pins actor and leaves cost unknown');

insert into public.ticket_board_columns(org_id,key,label,position,is_blocked) values
  ('f3720000-0000-4000-8000-000000000010','waiting_external','Synthetic dependency',0,true);
insert into public.tickets(id,org_id,project_id,reporter,title,status,created_at,updated_at) values
  ('f3720000-0000-4000-8000-000000000050','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000030','f3720000-0000-4000-8000-000000000002','Synthetic blocked ticket','waiting_external',now()-interval '8 days',now()-interval '8 days');
insert into public.work_proposals(id,org_id,proposed_by,source,title,body,created_at) values
  ('f3720000-0000-4000-8000-000000000051','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000002','member','Synthetic overdue review','Synthetic only',now()-interval '8 days');
insert into public.report_schedules(id,org_id,created_by,name,cadence,starts_on,next_run_on,recipient_ids,lang) values
  ('f3720000-0000-4000-8000-000000000060','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000004','Synthetic report','daily',current_date,current_date,array['f3720000-0000-4000-8000-000000000004'::uuid],'en');
insert into public.report_deliveries(id,schedule_id,org_id,recipient_id,occurrence,status,attempts,next_attempt_at,first_attempt_at,lease_until) values
  ('f3720000-0000-4000-8000-000000000061','f3720000-0000-4000-8000-000000000060','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000004',current_date,'sending',1,now()-interval '20 minutes',now()-interval '1 hour',now()-interval '1 minute'),
  ('f3720000-0000-4000-8000-000000000062','f3720000-0000-4000-8000-000000000060','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000004',current_date-1,'sending',1,now()-interval '20 minutes',now()-interval '1 hour',now()+interval '1 hour'),
  ('f3720000-0000-4000-8000-000000000063','f3720000-0000-4000-8000-000000000060','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000004',current_date-2,'failed',3,now()-interval '20 minutes',now()-interval '1 hour',null),
  ('f3720000-0000-4000-8000-000000000064','f3720000-0000-4000-8000-000000000060','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000004',current_date-3,'retry',1,now()-interval '20 minutes',now()-interval '24 hours',null);
select pg_temp.ops_ok(not has_function_privilege('authenticated','public.record_ops_runtime_run(uuid,uuid,uuid,text,text,integer,jsonb)','EXECUTE'),'browser cannot assert trusted runtime usage');
select pg_temp.ops_ok(not has_table_privilege('service_role','public.ops_agent_runs','INSERT'),'trusted runtime recorder is the sole service insertion path');
select set_config('request.jwt.claims','{"role":"service_role"}',true);
set local role service_role;
select public.record_ops_runtime_run('f3720000-0000-4000-8000-000000000070','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000004','chat','running',0,'{"calls":0,"metered":0,"input":null,"output":null}');
select public.record_ops_runtime_run('f3720000-0000-4000-8000-000000000071','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000004','agent','running',0,'{"calls":0,"metered":0,"input":null,"output":null}');
select public.record_ops_runtime_run('f3720000-0000-4000-8000-000000000070','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000004','chat','failed',50,'{"calls":3,"metered":2,"input":30,"output":5}');
select public.record_ops_runtime_run('f3720000-0000-4000-8000-000000000070','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000004','chat','failed',50,'{"calls":3,"metered":2,"input":30,"output":5}');
reset role;
select pg_temp.ops_ok((select count(*)=1 and min(request_count)=3 and min(metered_request_count)=2 and min(input_tokens)=30 and bool_and(cost_satang is null) from public.ops_agent_runs where id='f3720000-0000-4000-8000-000000000070'),'finalization is idempotent and never asserts operating cost');
select pg_temp.ops_ok(pg_temp.ops_denied($q$select public.record_ops_runtime_run('f3720000-0000-4000-8000-000000000072','f3720000-0000-4000-8000-000000000020','f3720000-0000-4000-8000-000000000004','chat','completed',50,'{"calls":0,"metered":0,"input":null,"output":null}')$q$),'trusted recorder rejects foreign membership');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3720000-0000-4000-8000-000000000004","aal":"aal1"}',true);
set local role authenticated;
select pg_temp.ops_ok(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>>'{sections,stale,count}'='22','stale tickets extend the full count');
select pg_temp.ops_ok(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>>'{sections,blocked,count}'='2','custom blocked columns extend paused work without name inference');
select pg_temp.ops_ok(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>>'{sections,approval,count}'='2','overdue work reviews extend expense approvals');
select pg_temp.ops_ok(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>'{agent}' @> '{"trusted_runs":2,"incomplete_runs":1,"request_count":3,"metered_request_count":2,"input_tokens":"30","output_tokens":"5","provider_fee_satang":"0"}','runtime reconciliation separates incomplete and partially measured turns');
select pg_temp.ops_ok(not public.retry_ops_queue_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000062','report'),'live report lease cannot be stolen');
select pg_temp.ops_ok(not public.retry_ops_queue_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000063','report'),'exhausted report is never resurrected');
select pg_temp.ops_ok(not public.retry_ops_queue_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000064','report'),'report deduplication window is preserved');
select pg_temp.ops_ok(pg_temp.ops_denied($q$select public.retry_ops_queue_job('f3720000-0000-4000-8000-000000000020','f3720000-0000-4000-8000-000000000061','report')$q$),'foreign report repair is denied');
select pg_temp.ops_ok(public.retry_ops_queue_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000061','report'),'expired report lease requeues once');
select pg_temp.ops_ok(not public.retry_ops_queue_job('f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000061','report'),'report repair replay is a no-op');
reset role;
select pg_temp.ops_ok((select attempts=1 and first_attempt_at=now()-interval '1 hour' and lease_token is null from public.report_deliveries where id='f3720000-0000-4000-8000-000000000061'),'report repair retains attempts and safe retry identity');
select pg_temp.ops_ok((select count(*)=1 from public.audit_log where entity='report_delivery' and entity_id='f3720000-0000-4000-8000-000000000061' and action='retry_queued'),'report repair audit is atomic and once only');
reset role;

update public.ticket_board_columns set is_done=true,is_blocked=false where org_id='f3720000-0000-4000-8000-000000000010' and key='waiting_external';
set local role authenticated;
select pg_temp.ops_ok(public.ops_health_snapshot('f3720000-0000-4000-8000-000000000010')#>>'{sections,stale,count}'='21','done column hides existing unfinished flags from stale signals');
reset role;
create role ops_test_restricted nologin noinherit nobypassrls;
grant authenticated,ops_runtime_writer to ops_test_restricted;
grant usage on schema public to ops_test_restricted;
select pg_temp.ops_ok(not pg_has_role('ops_test_restricted','service_role','MEMBER'),'native telemetry does not grant broad service authority');
select pg_temp.ops_ok(not has_table_privilege('ops_runtime_writer','public.ops_agent_runs','INSERT'),'native telemetry has no direct table insertion privilege');
grant ops_test_restricted to current_user;
set local role ops_test_restricted;
set local role ops_runtime_writer;
select public.record_ops_runtime_run('f3720000-0000-4000-8000-000000000073','f3720000-0000-4000-8000-000000000010','f3720000-0000-4000-8000-000000000004','native','completed',50,'{"calls":1,"metered":1,"input":7,"output":3}');
reset role;
select pg_temp.ops_ok((select provenance='server' and surface='native' and input_tokens=7 from public.ops_agent_runs where id='f3720000-0000-4000-8000-000000000073'),'restricted native telemetry role can write the fixed command');
rollback;
