-- Synthetic fixtures only. Run against an isolated database with all migrations.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id,email,email_confirmed_at) values
  ('f3350000-0000-4000-8000-000000000001','report-owner'||chr(64)||'example.invalid',now()),
  ('f3350000-0000-4000-8000-000000000002','report-member'||chr(64)||'example.invalid',now()),
  ('f3350000-0000-4000-8000-000000000003','report-foreign'||chr(64)||'example.invalid',now()),
  ('f3350000-0000-4000-8000-000000000004','report-removed'||chr(64)||'example.invalid',now());
insert into public.organizations(id,name,slug) values
  ('f3350000-0000-4000-8000-000000000010','Synthetic reports A','synthetic-reports-a'),
  ('f3350000-0000-4000-8000-000000000020','Synthetic reports B','synthetic-reports-b');
insert into public.memberships(org_id,user_id,role) values
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000001','owner'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','member'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000004','member'),
  ('f3350000-0000-4000-8000-000000000020','f3350000-0000-4000-8000-000000000003','owner');
-- An operational report includes finance metrics, which the member role no longer reads (20261231090300), and
-- customer figures, which belong to the sales job role (item 184). Members hold no finance or reports (20261231070400)
-- and no stock (20261231091000), so the recipient also holds accountant and dept_manager.
insert into public.user_roles(org_id,user_id,role_key) values
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','grp_exec'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','accountant'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','dept_manager'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','sales');

select ok(not has_function_privilege('authenticated','public.claim_report_deliveries()','EXECUTE'),'session users cannot claim deliveries');
select ok(not has_function_privilege('anon','public.prepare_report_delivery(uuid,uuid,jsonb)','EXECUTE'),'anonymous users cannot authorize delivery');
select ok(has_column_privilege('service_role','public.invoice_tax_replacements','snapshot','SELECT'),'report worker can read replacement snapshots');
select ok(not has_table_privilege('service_role','public.invoice_tax_replacements','INSERT,UPDATE,DELETE'),'report worker cannot write replacement records');
set local role service_role;
select lives_ok('select org_id,invoice_id,number,snapshot,issued_at from public.invoice_tax_replacements limit 0','report worker can read exactly the replacement columns used by shared exports');
select throws_ok('select issued_by from public.invoice_tax_replacements limit 0','42501',null,'report worker cannot read replacement columns outside the export contract');
select lives_ok('select fiscal_end_month,notes from public.year_end_preferences order by org_id limit 0','report worker can read fiscal settings used by the shared year-end export');
reset role;
select ok(not has_column_privilege('authenticated','public.report_deliveries','payload','SELECT'),'report bytes are private worker state');
select ok(not has_column_privilege('authenticated','public.report_deliveries','recipient_address','SELECT'),'addresses are private worker state');
select is((select count(*) from information_schema.columns c left join public.privacy_classification p
  on p.table_name=c.table_name and p.column_name=c.column_name
  where c.table_schema='public' and c.table_name in ('report_schedules','report_deliveries') and p.table_name is null),0::bigint,'all schedule and delivery columns have privacy classifications');
select is((select protection from public.privacy_classification where table_name='report_deliveries' and column_name='payload'),'unverified','report snapshot is not falsely declared encrypted');
select is(private.next_report_date('2028-01-31','monthly','2028-01-31'),'2028-02-29'::date,'monthly clamps in a leap year');
select is(private.next_report_date('2027-01-31','monthly','2027-02-28'),'2027-03-31'::date,'monthly restores the anchor after February');
select is(private.next_report_date('2027-01-31','monthly','2027-03-01'),'2027-03-31'::date,'late runs keep the next future anchor in this month');
select is(private.next_report_date('2027-01-01','weekly','2027-01-11'),'2027-01-15'::date,'weekly keeps the original weekday after downtime');
select is(private.next_report_date('2027-01-01','daily','2027-01-11'),'2027-01-12'::date,'daily coalesces missed dates');

create temp table report_test_state(schedule uuid,claim jsonb,delivery uuid,lease uuid);
grant all on report_test_state to authenticated,service_role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3350000-0000-4000-8000-000000000001","aal":"aal1"}',true);
set local role authenticated;
insert into report_test_state(schedule) select public.save_report_schedule(
  'f3350000-0000-4000-8000-000000000010','Synthetic report','monthly',
  (now() at time zone 'Asia/Bangkok')::date,array['f3350000-0000-4000-8000-000000000002'::uuid],'th');
select is((select count(*)::int from public.report_schedules),1,'owner sees the saved report');
select throws_ok($$select public.save_report_schedule('f3350000-0000-4000-8000-000000000010','Bad','daily',current_date,array['f3350000-0000-4000-8000-000000000003'::uuid],'en')$$,
  'P0001','Invalid schedule or recipients without report access','cross-workspace recipients are refused');
select throws_ok($$insert into public.report_schedules(org_id,created_by,name,cadence,starts_on,next_run_on,recipient_ids,lang) values('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000001','Bypass','daily',current_date,current_date,array['f3350000-0000-4000-8000-000000000002'::uuid],'en')$$,
  '42501',null,'direct schedule writes cannot bypass command validation');

select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3350000-0000-4000-8000-000000000003","aal":"aal1"}',true);
select is((select count(*)::int from public.report_schedules),0,'foreign workspace cannot read schedules');
select throws_ok(format('select public.set_report_schedule_enabled(%L,%L,false)','f3350000-0000-4000-8000-000000000020',(select schedule from report_test_state)),
  'P0001','Report schedule not found','foreign workspace cannot pause a schedule');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3350000-0000-4000-8000-000000000002","aal":"aal1"}',true);
select throws_ok($$select public.save_report_schedule('f3350000-0000-4000-8000-000000000010','Denied','daily',current_date,array['f3350000-0000-4000-8000-000000000002'::uuid],'th')$$,
  'P0001','Report scheduling requires workspace administration and report access','members cannot schedule reports');

reset role;
update public.report_schedules set recipient_ids=recipient_ids||'f3350000-0000-4000-8000-000000000004'::uuid;
delete from auth.users where id='f3350000-0000-4000-8000-000000000004';
update public.report_schedules set next_run_on=(now() at time zone 'Asia/Bangkok')::date-1;
set local role service_role;
update report_test_state set claim=public.claim_report_deliveries()->0;
select is((select status from public.report_deliveries where recipient_id='f3350000-0000-4000-8000-000000000004'),'skipped','a hard-deleted recipient is logged without blocking other deliveries');
reset role;
delete from public.report_deliveries where recipient_id='f3350000-0000-4000-8000-000000000004';
set local role service_role;
update report_test_state set delivery=(claim->>'id')::uuid,lease=(claim->>'leaseToken')::uuid;
select ok((select delivery is not null from report_test_state),'due occurrence is claimed');
select is(jsonb_array_length(public.claim_report_deliveries()),0,'another worker cannot reclaim an active lease or duplicate an occurrence');
select is(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),'{"subject":"Frozen synthetic report"}')->'payload',
  '{"subject":"Frozen synthetic report"}'::jsonb,'initial payload is frozen');
select ok(public.finish_report_delivery((select delivery from report_test_state),(select lease from report_test_state),false),'unsuccessful attempt is recorded');
select is((select status from public.report_deliveries),'retry','failure schedules a retry');
select is((select attempts from public.report_deliveries),1,'attempt counter is durable');

reset role;
update public.report_deliveries set next_attempt_at=now()-interval '1 minute';
set local role service_role;
update report_test_state set claim=public.claim_report_deliveries()->0;
update report_test_state set lease=(claim->>'leaseToken')::uuid;
select is((select (claim->>'hasPayload')::boolean from report_test_state),true,'retry advertises the frozen payload');
select is(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),'{"subject":"Changed data"}')->'payload',
  '{"subject":"Frozen synthetic report"}'::jsonb,'retries cannot change the body under one idempotency key');

reset role;
delete from public.user_roles where org_id='f3350000-0000-4000-8000-000000000010' and user_id='f3350000-0000-4000-8000-000000000002';
set local role service_role;
select is(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),null),null::jsonb,'recipient module revocation after claim prevents sending');
select is((select status from public.report_deliveries),'skipped','revocation is logged');

reset role;
insert into public.user_roles(org_id,user_id,role_key) values('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','member'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','grp_exec'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','accountant'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','dept_manager'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','sales');
update public.report_deliveries set status='pending',attempts=0,payload=null,recipient_address=null,lease_token=null,lease_until=null,next_attempt_at=now();
delete from public.user_roles where org_id='f3350000-0000-4000-8000-000000000010' and user_id='f3350000-0000-4000-8000-000000000001';
set local role service_role;
select is(jsonb_array_length(public.claim_report_deliveries()),0,'revoked creator module access prevents claims');
select is((select status from public.report_deliveries),'skipped','creator revocation is logged');

reset role;
insert into public.user_roles(org_id,user_id,role_key) values('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000001','owner');
update public.report_deliveries set status='retry',attempts=3,next_attempt_at=now();
set local role service_role;
select is(jsonb_array_length(public.claim_report_deliveries()),0,'retry exhaustion does not send again');
select is((select status from public.report_deliveries),'failed','retry exhaustion is logged');
reset role;
update public.report_deliveries set status='retry',attempts=1,first_attempt_at=now()-interval '24 hours',next_attempt_at=now();
set local role service_role;
select is(jsonb_array_length(public.claim_report_deliveries()),0,'expired deduplication window does not send again');
select is((select status from public.report_deliveries),'failed','expired retries are logged');
reset role;
update public.report_deliveries set status='sending',attempts=1,first_attempt_at=now(),lease_until=now()-interval '1 minute',next_attempt_at=now();
set local role service_role;
update report_test_state set claim=public.claim_report_deliveries()->0;
update report_test_state set lease=(claim->>'leaseToken')::uuid;
select ok((select lease is not null from report_test_state),'expired lease is reclaimed within the safe retry window');
select is(public.prepare_report_delivery((select delivery from report_test_state),gen_random_uuid(),null),null::jsonb,'a stale lease cannot authorize a send');

reset role;
delete from public.memberships where org_id='f3350000-0000-4000-8000-000000000010' and user_id='f3350000-0000-4000-8000-000000000002';
set local role service_role;
select is(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),null),null::jsonb,'removed member cannot receive the report');
reset role;
insert into public.memberships(org_id,user_id,role) values('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','member');
insert into public.user_roles(org_id,user_id,role_key) values('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','grp_exec'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','accountant'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','dept_manager'),
  ('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','sales');
update public.report_deliveries set status='sending',attempts=1,first_attempt_at=now(),lease_token=(select lease from report_test_state),lease_until=now()+interval '5 minutes';
update public.report_schedules set enabled=false;
set local role service_role;
select is(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),null),null::jsonb,'pausing after a claim prevents sending');
reset role;
update public.report_schedules set enabled=true;
update public.report_deliveries set status='sending',schedule_revision=(select revision from public.report_schedules limit 1),lease_token=(select lease from report_test_state),lease_until=now()+interval '5 minutes';
set local role service_role;
select ok(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),'{"subject":"Synthetic snapshot"}') is not null,'restored access permits a fresh attempt');
reset role;
update auth.users set email='changed'||chr(64)||'example.invalid' where id='f3350000-0000-4000-8000-000000000002';
set local role service_role;
select is(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),null),null::jsonb,'address changes prevent retrying a frozen payload to another address');
reset role;
update public.report_deliveries set status='sending',lease_token=(select lease from report_test_state),lease_until=now()+interval '5 minutes',payload='{"subject":"Synthetic snapshot"}',recipient_address='changed'||chr(64)||'example.invalid';
set local role service_role;
select ok(public.finish_report_delivery((select delivery from report_test_state),(select lease from report_test_state),true),'successful delivery is recorded');
select is((select status from public.report_deliveries),'sent','successful delivery becomes terminal');
select ok((select payload is null and recipient_address is null from public.report_deliveries),'terminal delivery clears snapshot bytes and address');
reset role;
-- Definition validation is repeated at the database boundary.
select ok(not private.valid_report_filters('financial','{"period":{"mode":"fixed","from":"1899-12-01","to":"1900-01-31"}}'),'financial dates outside the existing loader range are refused');
select ok(private.valid_report_filters('financial','{"period":{"mode":"fixed","from":"2026-01-02","to":"2026-03-04"}}'),'financial statements accept custom dates');
select ok(not private.valid_report_filters('vat','{"period":{"mode":"fixed","from":"2026-02-01","to":"2026-02-30"}}'),'impossible calendar dates are refused');
select ok(not private.valid_report_filters('vat','{"period":{"mode":"rolling","months":2,"offset":0}}'),'monthly reports refuse multi-month filters');
select ok(not private.valid_report_filters('financial','{"period":{"mode":"rolling","months":1,"offset":0},"url":"untrusted"}'),'unknown report filter keys are refused');
select ok(not private.valid_report_filters('wht','{"period":{"mode":"rolling","months":1,"offset":0},"form":"other"}'),'unknown WHT forms are refused');
select ok(not has_function_privilege('anon','public.archive_report_schedule(uuid,uuid)','EXECUTE'),'anonymous cannot remove schedules');

update public.report_schedules set enabled=false;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3350000-0000-4000-8000-000000000001","aal":"aal1"}',true);
set local role authenticated;
select throws_ok($$select public.save_report_schedule('f3350000-0000-4000-8000-000000000010','No finance','daily',(now() at time zone 'Asia/Bangkok')::date,array['f3350000-0000-4000-8000-000000000002'::uuid],'en','financial','{"period":{"mode":"rolling","months":1,"offset":1}}','pdf')$$,'P0001','Invalid schedule or recipients without report access','financial report recipients must have a finance base role');
select throws_ok($$select public.save_report_schedule('f3350000-0000-4000-8000-000000000010','Bad format','daily',(now() at time zone 'Asia/Bangkok')::date,array['f3350000-0000-4000-8000-000000000002'::uuid],'en','operational','{"period":{"mode":"rolling","months":6,"offset":0}}','html')$$,'P0001','Invalid schedule or recipients without report access','database refuses an unsupported attachment format');
update report_test_state set schedule=public.save_report_schedule('f3350000-0000-4000-8000-000000000010','Synthetic editable','weekly',(now() at time zone 'Asia/Bangkok')::date,array['f3350000-0000-4000-8000-000000000002'::uuid],'en');
reset role;
update public.report_schedules set starts_on='2026-01-31',cadence='monthly',next_run_on=(now() at time zone 'Asia/Bangkok')::date-1 where id=(select schedule from report_test_state);
set local role service_role;
update report_test_state set claim=public.claim_report_deliveries()->0;
update report_test_state set delivery=(claim->>'id')::uuid,lease=(claim->>'leaseToken')::uuid;
select is((select claim->>'format' from report_test_state),'csv','claims carry the stored attachment format');
select is((select claim->>'reportOn' from report_test_state),((now() at time zone 'Asia/Bangkok')::date)::text,'missed dates coalesce to a stable current reporting date');
reset role;
create temp table report_next_anchor as select next_run_on from public.report_schedules where id=(select schedule from report_test_state);
grant select on report_next_anchor to authenticated;
set local role authenticated;
select lives_ok(format('select public.save_report_schedule(%L,%L,%L,%L,array[%L::uuid],%L,%L,%L::jsonb,%L,%L)',
  'f3350000-0000-4000-8000-000000000010','Synthetic renamed','monthly','2026-01-31','f3350000-0000-4000-8000-000000000002','en','operational','{"period":{"mode":"rolling","months":6,"offset":0}}','pdf',(select schedule from report_test_state)), 'editing a historic monthly anchor is allowed without restarting it');
select is((select starts_on from public.report_schedules where id=(select schedule from report_test_state)),'2026-01-31'::date,'editing retains the month-end anchor');
select is((select next_run_on from public.report_schedules where id=(select schedule from report_test_state)),(select next_run_on from report_next_anchor),'editing retains the next date when cadence and anchor are unchanged');
set local role service_role;
select is(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),'{}'),null::jsonb,'an edit invalidates work already claimed under the old definition');
select is((select status from public.report_deliveries where id=(select delivery from report_test_state)),'skipped','edited-definition cancellation is logged');
reset role;
update public.report_schedules set next_run_on=(now() at time zone 'Asia/Bangkok')::date-2 where id=(select schedule from report_test_state);
set local role service_role;
update report_test_state set claim=public.claim_report_deliveries()->0;
update report_test_state set delivery=(claim->>'id')::uuid,lease=(claim->>'leaseToken')::uuid;
select is((select claim->>'format' from report_test_state),'pdf','the next occurrence uses the edited PDF format');
reset role;
update public.report_schedules set recipient_ids=array['f3350000-0000-4000-8000-000000000001'::uuid] where id=(select schedule from report_test_state);
set local role service_role;
select is(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),'{}'),null::jsonb,'removed recipients cannot receive a claimed attachment');
reset role;
update public.report_schedules set recipient_ids=array['f3350000-0000-4000-8000-000000000002'::uuid],next_run_on=(now() at time zone 'Asia/Bangkok')::date-3 where id=(select schedule from report_test_state);
set local role service_role;
update report_test_state set claim=public.claim_report_deliveries()->0;
update report_test_state set delivery=(claim->>'id')::uuid,lease=(claim->>'leaseToken')::uuid;
reset role;
update public.memberships set deactivated_at=now() where org_id='f3350000-0000-4000-8000-000000000010' and user_id='f3350000-0000-4000-8000-000000000002';
set local role service_role;
select is(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),'{}'),null::jsonb,'deactivation after claim prevents delivery');
reset role;
update public.memberships set deactivated_at=null where org_id='f3350000-0000-4000-8000-000000000010' and user_id='f3350000-0000-4000-8000-000000000002';
update public.report_schedules set next_run_on=(now() at time zone 'Asia/Bangkok')::date-4 where id=(select schedule from report_test_state);
set local role service_role;
update report_test_state set claim=public.claim_report_deliveries()->0;
update report_test_state set delivery=(claim->>'id')::uuid,lease=(claim->>'leaseToken')::uuid;
reset role;
insert into public.roles(key,name_en,name_th,base_role,position,org_id) values('custom_f33500000001','Synthetic report role','Synthetic report role','member',335,'f3350000-0000-4000-8000-000000000010');
insert into public.role_permissions(role_key,permission_key) select 'custom_f33500000001',key from public.permissions where key in ('reports:access','clients:access','projects:access','purchases:access','inventory:access','timesheets:access');
delete from public.user_roles where org_id='f3350000-0000-4000-8000-000000000010' and user_id='f3350000-0000-4000-8000-000000000002';
insert into public.user_roles(org_id,user_id,role_key) values('f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','custom_f33500000001');
set local role service_role;
select is(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),'{}'),null::jsonb,'finance source revocation blocks delivery even while reports access remains');
reset role;
insert into public.role_permissions(role_key,permission_key) values('custom_f33500000001','finance:access');
update public.report_schedules set next_run_on=(now() at time zone 'Asia/Bangkok')::date-5 where id=(select schedule from report_test_state);
set local role service_role;
update report_test_state set claim=public.claim_report_deliveries()->0;
update report_test_state set delivery=(claim->>'id')::uuid,lease=(claim->>'leaseToken')::uuid;
set local role authenticated;
select lives_ok(format('select public.archive_report_schedule(%L,%L)','f3350000-0000-4000-8000-000000000010',(select schedule from report_test_state)), 'owner removes the schedule without deleting history');
set local role service_role;
select is(public.prepare_report_delivery((select delivery from report_test_state),(select lease from report_test_state),'{}'),null::jsonb,'archiving invalidates an in-flight claim');
select ok((select archived_at is not null and not enabled from public.report_schedules where id=(select schedule from report_test_state)),'archived schedules stay disabled');
select ok((select count(*)>0 from public.report_deliveries where schedule_id=(select schedule from report_test_state)),'removal retains delivery history');
select is(jsonb_array_length(public.claim_report_deliveries()),0,'archived schedules do not queue new occurrences');
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3350000-0000-4000-8000-000000000003","aal":"aal1"}',true);
set local role authenticated;
select throws_ok(format('select public.archive_report_schedule(%L,%L)','f3350000-0000-4000-8000-000000000020',(select schedule from report_test_state)),'P0001','Report schedule not found','cross-workspace removal is refused');
reset role;

-- A member's reminder delivery stays hidden from an owner who reads every report delivery.
insert into public.report_schedules(id,org_id,created_by,name,report_kind,report_filters,cadence,starts_on,next_run_on,next_run_at,recipient_ids,lang)
  values('f3350000-0000-4000-8000-000000000030','f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002','Reminder','reminder','{"text":"synthetic"}','once',current_date,current_date,now(),array['f3350000-0000-4000-8000-000000000002'::uuid],'th');
insert into public.report_deliveries(schedule_id,org_id,recipient_id,occurrence)
  values('f3350000-0000-4000-8000-000000000030','f3350000-0000-4000-8000-000000000010','f3350000-0000-4000-8000-000000000002',current_date);
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3350000-0000-4000-8000-000000000001","aal":"aal1"}',true);
set local role authenticated;
select ok('reports:access'=any(public.my_permissions('f3350000-0000-4000-8000-000000000010')),'the owner has report access');
select is((select count(*)::int from public.report_deliveries where schedule_id='f3350000-0000-4000-8000-000000000030'),0,'an owner with report access cannot read another user''s reminder delivery');
select ok((select count(*)>0 from public.report_deliveries where schedule_id=(select schedule from report_test_state)),'the owner still reads report deliveries');
reset role;

select * from finish();
rollback;
