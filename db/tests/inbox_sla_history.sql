begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
do $$ begin execute format('grant bbn_inbox_worker to %I',session_user); end $$;
grant usage on schema extensions to bbn_inbox_worker;
create function pg_temp.sh_id(n integer) returns uuid language sql immutable as $$
  select ('bb322100-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id) select pg_temp.sh_id(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.sh_id(10),'Synthetic SLA history','synthetic-sla-history'),
  (pg_temp.sh_id(11),'Synthetic foreign history','synthetic-sla-history-foreign');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.sh_id(10),pg_temp.sh_id(1),'owner'),(pg_temp.sh_id(10),pg_temp.sh_id(2),'member'),
  (pg_temp.sh_id(11),pg_temp.sh_id(3),'owner'),(pg_temp.sh_id(10),pg_temp.sh_id(4),'accountant')
  on conflict(org_id,user_id) do update set role=excluded.role;
-- The customer inbox belongs to the contact centre job role, not the base member role (item 184).
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.sh_id(10),pg_temp.sh_id(2),'contact_center');

select is(private.inbox_business_minutes('2026-11-06 23:00+07','2026-11-07 03:00+07',array[5],'22:00','06:00','Asia/Bangkok','{}'),240::numeric,'overnight tail belongs to the shift start weekday');
select is(private.inbox_business_minutes('2026-11-07 01:00+07','2026-11-07 03:00+07',array[5],'22:00','06:00','Asia/Bangkok','{}'),120::numeric,'early morning includes the previous business day shift');
select is(private.inbox_business_minutes('2026-11-07 23:00+07','2026-11-08 03:00+07',array[5],'22:00','06:00','Asia/Bangkok','{}'),0::numeric,'unconfigured shift-start weekday does not count');
select is(private.inbox_business_minutes('2026-11-06 22:00+07','2026-11-07 06:00+07',array[5],'22:00','06:00','Asia/Bangkok',array['2026-11-07'::date]),120::numeric,'holiday removes the next-day portion of an overnight shift');
select is(private.inbox_business_minutes('2026-11-06 22:00+07','2026-11-07 06:00+07',array[5],'22:00','06:00','Asia/Bangkok',array['2026-11-06'::date]),360::numeric,'holiday removes only its local-date portion');
select is(private.inbox_business_minutes('2026-11-06 08:00Z','2026-11-06 18:00Z',array[5],'09:00','17:00','Europe/London',array['2026-11-06'::date]),0::numeric,'holiday pauses a daytime clock in the selected timezone');
select is(private.inbox_business_minutes('2026-03-08 00:00-05','2026-03-08 04:00-04',array[7],'00:00','04:00','America/New_York','{}'),180::numeric,'spring DST counts actual elapsed business minutes');
select is(private.inbox_business_minutes('2026-11-01 00:00-04','2026-11-01 04:00-05',array[7],'00:00','04:00','America/New_York','{}'),300::numeric,'autumn DST counts the repeated hour');
select is(private.inbox_business_minutes('2026-11-06 10:00Z','2026-11-06 09:00Z',array[5],'09:00','17:00','UTC','{}'),0::numeric,'reverse calendar interval stays zero');
select is(private.inbox_business_minutes('2026-11-06 00:00Z','2026-11-07 00:00Z',array[5],'00:00','24:00','UTC','{}'),1440::numeric,'legacy midnight closing preserves a full business day');
select ok(relrowsecurity and relforcerowsecurity,'history table forces RLS') from pg_class where oid='public.inbox_sla_cycles'::regclass;
select ok(not has_table_privilege('authenticated','public.inbox_sla_cycles','INSERT,UPDATE,DELETE'),'members cannot change cycle snapshots');
select ok(not has_function_privilege('authenticated','public.dispatch_inbox_sla_notifications()','EXECUTE'),'sessions cannot dispatch cross-workspace notifications');
select ok(not has_function_privilege('service_role','public.dispatch_inbox_sla_notifications()','EXECUTE'),'API role cannot dispatch notifications');
select ok(has_function_privilege('bbn_inbox_worker','public.dispatch_inbox_sla_notifications()','EXECUTE'),'narrow inbox worker can dispatch');

set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sh_id(1),'role','authenticated','aal','aal1')::text,true);
select lives_ok($$select public.save_inbox_sla_policy(pg_temp.sh_id(10),'line',true,60,480,array[1,2,3,4,5,6,7],'00:00','23:59','UTC','{}')$$,'owner configures a timezone calendar');
select lives_ok($$select public.save_inbox_sla_policy(pg_temp.sh_id(10),'meta',true,60,480,array[1],'00:00','24:00','UTC','{}')$$,'valid legacy whole-day policies remain accepted');
select throws_ok($$select public.save_inbox_sla_policy(pg_temp.sh_id(10),'line',true,60,480,array[1],'09:00','17:00','Unknown/Zone','{}')$$,'23514','Invalid business calendar','unknown timezone is rejected');
select throws_ok($$select public.save_inbox_sla_policy(pg_temp.sh_id(10),'line',true,60,480,array[1],'24:00','00:00','UTC','{}')$$,'23514',null,'alternate midnight notation cannot create a zero-duration shift');
select throws_ok($$select public.save_inbox_sla_policy(pg_temp.sh_id(10),'line',true,60,480,array[1],'09:00','17:00','UTC',array[null::date])$$,'23514','Invalid business calendar','null holiday is rejected');
select throws_ok($$select public.save_inbox_sla_policy(pg_temp.sh_id(10),'line',true,60,480,array[1],'09:00','17:00','UTC',array['infinity'::date])$$,'23514','Invalid business calendar','infinite holiday is rejected');
reset role;
insert into public.inbox_connections(id,org_id,channel) values(pg_temp.sh_id(20),pg_temp.sh_id(10),'line');
insert into public.inbox_threads(id,org_id,title,assigned_to) values(pg_temp.sh_id(30),pg_temp.sh_id(10),'Synthetic snapshotted conversation',pg_temp.sh_id(2));
insert into public.inbox_identities(id,org_id,connection_id,thread_id,user_id,conversation_id)
  values(pg_temp.sh_id(40),pg_temp.sh_id(10),pg_temp.sh_id(20),pg_temp.sh_id(30),'synthetic-history-customer','synthetic-history-conversation');
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at)
  values(pg_temp.sh_id(10),pg_temp.sh_id(40),pg_temp.sh_id(20),'in','text','Synthetic history inbound','received',now()-interval '50 minutes');
select is((select count(*)::integer from public.inbox_sla_cycles where identity_id=pg_temp.sh_id(40)),1,'first inbound creates one policy snapshot');
select is((select estimated from public.inbox_sla_cycles where identity_id=pg_temp.sh_id(40)),false,'new cycles are not estimated');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sh_id(1),'role','authenticated','aal','aal1')::text,true);
select is((select response_status from public.inbox_sla_status(pg_temp.sh_id(10),array[pg_temp.sh_id(30)])),'warning','warning uses elapsed time in the snapshotted calendar');
select lives_ok($$select public.save_inbox_sla_policy(pg_temp.sh_id(10),'line',true,120,960,array[1],'22:00','06:00','Europe/London',array['2026-12-25'::date])$$,'owner edits the next-cycle calendar');
select is((select first_response_minutes from public.inbox_sla_status(pg_temp.sh_id(10),array[pg_temp.sh_id(30)])),60,'policy edits do not rewrite the active target');
select is((select timezone from public.inbox_sla_history(pg_temp.sh_id(10),pg_temp.sh_id(30))),'UTC','active history retains the original timezone');
select is((select cardinality(holidays) from public.inbox_sla_history(pg_temp.sh_id(10),pg_temp.sh_id(30))),0,'active history retains the original holidays');
select lives_ok($$select public.inbox_command(pg_temp.sh_id(10),'update',jsonb_build_object('thread_id',pg_temp.sh_id(30),'status','closed'))$$,'closure freezes the cycle');
select set_config('sla_history.closed',(select resolution_elapsed::text from public.inbox_sla_history(pg_temp.sh_id(10),pg_temp.sh_id(30))),true);
select lives_ok($$select public.inbox_command(pg_temp.sh_id(10),'update',jsonb_build_object('thread_id',pg_temp.sh_id(30),'status','open'))$$,'manual reopen starts no clock before inbound');
select is((select count(*)::integer from public.inbox_sla_status(pg_temp.sh_id(10),array[pg_temp.sh_id(30)])),0,'manual reopen does not resurrect a completed clock');
reset role;
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at)
  values(pg_temp.sh_id(10),pg_temp.sh_id(40),pg_temp.sh_id(20),'in','text','Synthetic next cycle','received',now());
select is((select count(*)::integer from public.inbox_sla_cycles where identity_id=pg_temp.sh_id(40)),2,'reopened inbound creates a second immutable cycle');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sh_id(1),'role','authenticated','aal','aal1')::text,true);
select is((select first_response_minutes from public.inbox_sla_status(pg_temp.sh_id(10),array[pg_temp.sh_id(30)])),120,'new cycle uses the edited target');
select is((select timezone from public.inbox_sla_history(pg_temp.sh_id(10),pg_temp.sh_id(30)) where resolved_at is null),'Europe/London','new cycle uses the edited timezone');
select is((select resolution_elapsed from public.inbox_sla_history(pg_temp.sh_id(10),pg_temp.sh_id(30)) where resolved_at is not null),current_setting('sla_history.closed')::numeric,'closed elapsed time remains frozen after reopen');
select lives_ok($$select public.inbox_command(pg_temp.sh_id(10),'unmerge',jsonb_build_object('thread_id',pg_temp.sh_id(30),'identity_id',pg_temp.sh_id(40)))$$,'split moves the identity with its history');
select is((select count(*)::integer from public.inbox_sla_history(pg_temp.sh_id(10),pg_temp.sh_id(30))),0,'old thread no longer claims the moved identity history');
reset role;
select set_config('sla_history.split',(select thread_id::text from public.inbox_identities where id=pg_temp.sh_id(40)),true);
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sh_id(1),'role','authenticated','aal','aal1')::text,true);
select is((select count(*)::integer from public.inbox_sla_history(pg_temp.sh_id(10),current_setting('sla_history.split')::uuid)),2,'split preserves both policy snapshots');
select lives_ok($$select public.inbox_command(pg_temp.sh_id(10),'merge',jsonb_build_object('thread_id',current_setting('sla_history.split')::uuid,'target_id',pg_temp.sh_id(30)))$$,'merge moves history back to the target');
select is((select count(*)::integer from public.inbox_sla_history(pg_temp.sh_id(10),pg_temp.sh_id(30))),2,'merge preserves both cycles');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sh_id(3),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.inbox_sla_history(pg_temp.sh_id(10),pg_temp.sh_id(30))$$,'42501','Not permitted','foreign owner cannot read cycle history');
select is((select count(*)::integer from public.inbox_sla_cycles),0,'RLS hides foreign cycle history');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sh_id(4),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.inbox_sla_history(pg_temp.sh_id(10),pg_temp.sh_id(30))$$,'42501','Not permitted','accountant cannot read cycle history');
reset role;

-- Identity-owned clocks must survive a move into a thread with a later reopen epoch.
insert into public.inbox_threads(id,org_id,title,sla_started_at) values
  (pg_temp.sh_id(60),pg_temp.sh_id(10),'Synthetic older source',null),
  (pg_temp.sh_id(61),pg_temp.sh_id(10),'Synthetic reopened target',now()-interval '10 minutes'),
  (pg_temp.sh_id(62),pg_temp.sh_id(10),'Synthetic closed target',null),
  (pg_temp.sh_id(64),pg_temp.sh_id(10),'Synthetic open history target',null);
insert into public.inbox_identities(id,org_id,connection_id,thread_id,user_id,conversation_id)
  values(pg_temp.sh_id(63),pg_temp.sh_id(10),pg_temp.sh_id(20),pg_temp.sh_id(60),'synthetic-merge-clock','synthetic-merge-clock');
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at)
  values(pg_temp.sh_id(10),pg_temp.sh_id(63),pg_temp.sh_id(20),'in','text','Synthetic older cycle','received',now()-interval '1 hour');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sh_id(1),'role','authenticated','aal','aal1')::text,true);
select public.inbox_command(pg_temp.sh_id(10),'merge',jsonb_build_object('thread_id',pg_temp.sh_id(60),'target_id',pg_temp.sh_id(61)));
select is((select count(*)::integer from public.inbox_sla_status(pg_temp.sh_id(10),array[pg_temp.sh_id(61)])),1,'merging an older cycle into a recently reopened target keeps its clock visible');
reset role;
update public.inbox_threads set status='closed' where id=pg_temp.sh_id(62);
update public.inbox_threads set closed_at=now()-interval '30 minutes' where id=pg_temp.sh_id(62);
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sh_id(1),'role','authenticated','aal','aal1')::text,true);
select public.inbox_command(pg_temp.sh_id(10),'merge',jsonb_build_object('thread_id',pg_temp.sh_id(61),'target_id',pg_temp.sh_id(62)));
select ok((select resolved_at>=now() from public.inbox_sla_history(pg_temp.sh_id(10),pg_temp.sh_id(62))),'merging into an already closed target freezes at the move, not the old closure');
select public.inbox_command(pg_temp.sh_id(10),'merge',jsonb_build_object('thread_id',pg_temp.sh_id(62),'target_id',pg_temp.sh_id(64)));
reset role;
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at)
  values(pg_temp.sh_id(10),pg_temp.sh_id(63),pg_temp.sh_id(20),'in','text','Synthetic delayed moved identity','received',now()-interval '2 hours');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sh_id(1),'role','authenticated','aal','aal1')::text,true);
select is((select count(*)::integer from public.inbox_sla_status(pg_temp.sh_id(10),array[pg_temp.sh_id(64)])),1,'a delayed inbound after moving a completed identity starts a visible cycle');
select ok((select first_inbound_at>=now() from public.inbox_sla_status(pg_temp.sh_id(10),array[pg_temp.sh_id(64)])),'moved identity reopens at receipt instead of reviving an earlier provider timestamp');
reset role;
update public.inbox_threads set status='closed' where id=pg_temp.sh_id(64);

-- Dedicated due cycles keep notification assertions independent of historical cycles above.
update public.inbox_threads set status='closed' where id=pg_temp.sh_id(30);
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sh_id(1),'role','authenticated','aal','aal1')::text,true);
select public.save_inbox_sla_policy(pg_temp.sh_id(10),'line',true,60,480,array[1,2,3,4,5,6,7],'00:00','23:59','UTC','{}');
reset role;
insert into public.inbox_threads(id,org_id,title,assigned_to) values
  (pg_temp.sh_id(31),pg_temp.sh_id(10),'Synthetic warning recipient',pg_temp.sh_id(2)),
  (pg_temp.sh_id(32),pg_temp.sh_id(10),'Synthetic breach fallback',null);
insert into public.inbox_identities(id,org_id,connection_id,thread_id,user_id,conversation_id) values
  (pg_temp.sh_id(41),pg_temp.sh_id(10),pg_temp.sh_id(20),pg_temp.sh_id(31),'synthetic-warning','synthetic-warning'),
  (pg_temp.sh_id(42),pg_temp.sh_id(10),pg_temp.sh_id(20),pg_temp.sh_id(32),'synthetic-breach','synthetic-breach');
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at) values
  (pg_temp.sh_id(10),pg_temp.sh_id(41),pg_temp.sh_id(20),'in','text','Synthetic warning','received',now()-interval '50 minutes'),
  (pg_temp.sh_id(10),pg_temp.sh_id(42),pg_temp.sh_id(20),'in','text','Synthetic breach','received',now()-interval '70 minutes');
insert into public.notification_preferences(org_id,user_id,event,in_app) values(pg_temp.sh_id(10),pg_temp.sh_id(2),'inbox_sla_warning',false);
set local role bbn_inbox_worker;
select is(public.dispatch_inbox_sla_notifications(),1,'dispatch delivers the breach to the eligible owner fallback and respects opted-out assignee');
select is(public.dispatch_inbox_sla_notifications(),0,'repeat dispatch does not duplicate delivered thresholds');
reset role;
select is((select count(*)::integer from public.notifications where org_id=pg_temp.sh_id(10) and recipient_id=pg_temp.sh_id(1) and event='inbox_sla_breached'),1,'owner receives the unassigned breach');
select is((select count(*)::integer from public.notifications where org_id=pg_temp.sh_id(10) and recipient_id=pg_temp.sh_id(2) and event in ('inbox_sla_warning','inbox_sla_breached')),0,'opted-out assignee receives no warning');
select is((select count(*)::integer from public.notifications where org_id=pg_temp.sh_id(10) and recipient_id=pg_temp.sh_id(4)),0,'accountant receives no inbox notifications');
update public.notification_preferences set in_app=true where org_id=pg_temp.sh_id(10) and user_id=pg_temp.sh_id(2) and event='inbox_sla_warning';
set local role bbn_inbox_worker;
select is(public.dispatch_inbox_sla_notifications(),1,'re-enabling preference delivers an unacknowledged current warning');
select is(public.dispatch_inbox_sla_notifications(),0,'re-enabled warning is also idempotent');
reset role;
select is((select count(*)::integer from public.notifications where org_id=pg_temp.sh_id(10) and recipient_id=pg_temp.sh_id(2) and event='inbox_sla_warning'),1,'assigned eligible agent receives the warning');
update public.memberships set deactivated_at=now() where org_id=pg_temp.sh_id(10) and user_id=pg_temp.sh_id(2);
set local role bbn_inbox_worker;
select is(public.dispatch_inbox_sla_notifications(),1,'a deactivated assignee cannot block the active owner fallback');
reset role;
select is((select count(*)::integer from public.notifications where org_id=pg_temp.sh_id(10) and recipient_id=pg_temp.sh_id(1) and event='inbox_sla_warning'),1,'owner receives warning after assignee deactivation');
select ok(not exists(select 1 from public.notifications where org_id=pg_temp.sh_id(10) and message like '%Synthetic%'),'notifications contain no customer or message content');
select ok(not exists(select 1 from public.notifications where org_id=pg_temp.sh_id(10) and link not like '/crm/inbox?thread=%'),'notifications link to the inbox conversation');
update public.inbox_threads set status='closed' where id in (pg_temp.sh_id(31),pg_temp.sh_id(32));
set local role bbn_inbox_worker;
select is(public.dispatch_inbox_sla_notifications(),0,'closed cycles do not emit more active alerts');
reset role;
insert into public.inbox_threads(id,org_id,title)
  select pg_temp.sh_id(1000+n),pg_temp.sh_id(10),'Synthetic dispatch batch' from generate_series(1,501) n;
insert into public.inbox_identities(id,org_id,connection_id,thread_id,user_id,conversation_id)
  select pg_temp.sh_id(2000+n),pg_temp.sh_id(10),pg_temp.sh_id(20),pg_temp.sh_id(1000+n),'synthetic-batch-'||n,'synthetic-batch-'||n from generate_series(1,501) n;
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at)
  select pg_temp.sh_id(10),pg_temp.sh_id(2000+n),pg_temp.sh_id(20),'in','text','Synthetic batch inbound','received',now()-interval '70 minutes' from generate_series(1,501) n;
set local role bbn_inbox_worker;
select is(public.dispatch_inbox_sla_notifications(),500,'dispatch bounds one batch to 500 deliveries');
select is(public.dispatch_inbox_sla_notifications(),1,'already delivered oldest cycles cannot starve the next batch');
select is(public.dispatch_inbox_sla_notifications(),0,'completed batches remain idempotent');
reset role;
select * from finish();
rollback;
