begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
do $$ begin execute format('grant bbn_inbox_worker to %I',session_user); end $$;
grant usage on schema extensions to bbn_inbox_worker;
create function pg_temp.sla_id(n integer) returns uuid language sql immutable as $$
  select ('bb322000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id,raw_user_meta_data) values
  (pg_temp.sla_id(1),'{"full_name":"Synthetic owner"}'),
  (pg_temp.sla_id(2),'{"full_name":"Synthetic agent"}'),
  (pg_temp.sla_id(3),'{"full_name":"Synthetic foreign owner"}'),
  (pg_temp.sla_id(4),'{"full_name":"Synthetic accountant"}');
insert into public.organizations(id,name,slug) values
  (pg_temp.sla_id(10),'Synthetic SLA workspace','synthetic-sla-workspace'),
  (pg_temp.sla_id(11),'Synthetic foreign workspace','synthetic-sla-foreign');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.sla_id(10),pg_temp.sla_id(1),'owner'),
  (pg_temp.sla_id(10),pg_temp.sla_id(2),'member'),
  (pg_temp.sla_id(11),pg_temp.sla_id(3),'owner'),
  (pg_temp.sla_id(10),pg_temp.sla_id(4),'accountant')
  on conflict(org_id,user_id) do update set role=excluded.role;
-- The customer inbox belongs to the contact centre job role, not the base member role (item 184).
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.sla_id(10),pg_temp.sla_id(2),'contact_center');

select is(private.inbox_business_minutes('2026-11-06 08:00+07','2026-11-06 09:00+07',array[1,2,3,4,5],'09:00','17:00'),0::numeric,'before opening does not count');
select is(private.inbox_business_minutes('2026-11-06 17:00+07','2026-11-06 20:00+07',array[1,2,3,4,5],'09:00','17:00'),0::numeric,'after closing does not count');
select is(private.inbox_business_minutes('2026-11-07 10:00+07','2026-11-08 15:00+07',array[1,2,3,4,5],'09:00','17:00'),0::numeric,'weekend pauses the clock');
select is(private.inbox_business_minutes('2026-11-06 16:30+07','2026-11-09 09:30+07',array[1,2,3,4,5],'09:00','17:00'),60::numeric,'Friday to Monday counts only business minutes');
select is(private.inbox_business_minutes('2026-11-06 02:00Z','2026-11-06 10:00Z',array[1,2,3,4,5],'09:00','17:00'),480::numeric,'UTC instants use Bangkok business boundaries');
select is(private.inbox_business_minutes('2026-11-06 09:00+07','2026-11-06 09:00+07',array[1,2,3,4,5],'09:00','17:00'),0::numeric,'zero interval counts zero');
select is(private.inbox_business_minutes('2026-11-06 10:00+07','2026-11-06 09:00+07',array[1,2,3,4,5],'09:00','17:00'),0::numeric,'reverse interval counts zero');
select is(private.inbox_business_minutes('2026-11-07 09:00+07','2026-11-07 10:00+07',array[6],'09:00','17:00'),60::numeric,'configured Saturday hours count');
select ok(relrowsecurity and relforcerowsecurity,'policy table forces RLS') from pg_class where oid='public.inbox_sla_policies'::regclass;
select ok(not has_table_privilege('authenticated','public.inbox_sla_policies','INSERT,UPDATE,DELETE'),'sessions cannot write policies directly');
select ok(not has_function_privilege('anon','public.inbox_sla_status(uuid,uuid[])','EXECUTE'),'anonymous callers cannot read clocks');
select ok(not has_function_privilege('service_role','public.save_inbox_sla_policy(uuid,text,boolean,integer,integer,integer[],time,time,text,date[])','EXECUTE'),'public API role cannot configure policies');

set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(1),'role','authenticated','aal','aal1')::text,true);
select lives_ok($$select public.save_inbox_sla_policy(pg_temp.sla_id(10),'line',true,60,480,array[1,2,3,4,5],'09:00','17:00')$$,'owner saves channel policy');
select throws_ok($$select public.save_inbox_sla_policy(pg_temp.sla_id(10),'line',true,0,480,array[1],'09:00','17:00')$$,'23514',null,'zero response target is rejected');
select throws_ok($$select public.save_inbox_sla_policy(pg_temp.sla_id(10),'line',true,60,480,array[1],'09:00','09:00')$$,'23514',null,'equal opening and closing hours are rejected');
select throws_ok($$select public.save_inbox_sla_policy(pg_temp.sla_id(10),'line',true,60,480,array[]::integer[],'09:00','17:00')$$,'23514',null,'empty business days are rejected');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(2),'role','authenticated','aal','aal1')::text,true);
select is((select count(*)::integer from public.inbox_sla_policies),1,'member can read channel policy');
select throws_ok($$select public.save_inbox_sla_policy(pg_temp.sla_id(10),'line',true,60,480,array[1],'09:00','17:00')$$,'42501','Not permitted','member cannot change policy');
select lives_ok($$select public.inbox_command(pg_temp.sla_id(10),'quick_reply','{"title":"Synthetic saved reply","body":"Hello {{customer_name}} {{order_no}}"}')$$,'member can save reusable reply');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(3),'role','authenticated','aal','aal1')::text,true);
select is((select count(*)::integer from public.inbox_sla_policies),0,'foreign tenant cannot read policies');
select throws_ok($$select public.inbox_sla_status(pg_temp.sla_id(10))$$,'42501','Not permitted','foreign tenant cannot read clocks');
select throws_ok($$select public.inbox_breached_threads(pg_temp.sla_id(10))$$,'42501','Not permitted','foreign tenant cannot read breached view');
select throws_ok($$select public.save_inbox_sla_policy(pg_temp.sla_id(10),'line',true,60,480,array[1],'09:00','17:00')$$,'42501','Not permitted','foreign owner cannot change policy');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(4),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.inbox_sla_status(pg_temp.sla_id(10))$$,'42501','Not permitted','accountant cannot read clocks');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(1),'role','authenticated')::text,true);
select throws_ok($$select public.inbox_sla_status(pg_temp.sla_id(10))$$,'42501','Not permitted','missing assurance cannot read clocks');
reset role;

insert into public.inbox_connections(id,org_id,channel) values
  (pg_temp.sla_id(20),pg_temp.sla_id(10),'line'),(pg_temp.sla_id(21),pg_temp.sla_id(10),'meta');
insert into public.inbox_threads(id,org_id,title,last_inbound_at) values(pg_temp.sla_id(30),pg_temp.sla_id(10),'Synthetic old conversation','2026-11-06 16:30+07');
insert into public.inbox_identities(id,org_id,connection_id,thread_id,user_id,conversation_id) values
  (pg_temp.sla_id(40),pg_temp.sla_id(10),pg_temp.sla_id(20),pg_temp.sla_id(30),'synthetic-customer','synthetic-conversation'),
  (pg_temp.sla_id(41),pg_temp.sla_id(10),pg_temp.sla_id(21),pg_temp.sla_id(30),'synthetic-customer','synthetic-conversation');
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at,request_id) values
  (pg_temp.sla_id(10),pg_temp.sla_id(40),pg_temp.sla_id(20),'in','text','Synthetic inbound','received','2026-11-06 16:30+07',null),
  (pg_temp.sla_id(10),pg_temp.sla_id(40),pg_temp.sla_id(20),'out','text','Synthetic uncertain reply','unknown','2026-11-06 16:40+07',gen_random_uuid()),
  (pg_temp.sla_id(10),pg_temp.sla_id(40),pg_temp.sla_id(20),'out','text','Synthetic pending reply','sending','2026-11-06 16:45+07',gen_random_uuid()),
  (pg_temp.sla_id(10),pg_temp.sla_id(41),pg_temp.sla_id(21),'out','text','Synthetic other channel reply','sent','2026-11-06 16:50+07',gen_random_uuid());

set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(2),'role','authenticated','aal','aal1')::text,true);
select is((select first_response_at from public.inbox_sla_status(pg_temp.sla_id(10)) where channel='line'),null::timestamptz,'unknown, sending and another channel do not count as a response');
reset role;
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at,request_id) values
  (pg_temp.sla_id(10),pg_temp.sla_id(40),pg_temp.sla_id(20),'out','text','Synthetic confirmed reply','sent','2026-11-09 09:30+07',gen_random_uuid());
update public.inbox_messages set delivered_at=happened_at where delivery='sent';
insert into public.inbox_threads(id,org_id,title,updated_at) select pg_temp.sla_id(100+n),pg_temp.sla_id(10),'Synthetic recent conversation '||n,now()+interval '1 minute' from generate_series(1,101) n;

set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(2),'role','authenticated','aal','aal1')::text,true);
select is((select response_elapsed from public.inbox_sla_status(pg_temp.sla_id(10)) where channel='line'),60::numeric,'confirmed first response excludes nights and weekends');
select is((select response_status from public.inbox_sla_status(pg_temp.sla_id(10)) where channel='line'),'breached','target reached is a breach');
select is((select count(*)::integer from public.inbox_breached_threads(pg_temp.sla_id(10))),1,'breach view finds old conversations beyond the latest 100');
select is((select id from public.inbox_breached_threads(pg_temp.sla_id(10))),pg_temp.sla_id(30),'breach view returns the older breached thread');
select lives_ok($$select public.inbox_command(pg_temp.sla_id(10),'update',jsonb_build_object('thread_id',pg_temp.sla_id(30),'status','closed'))$$,'member closes conversation');
select is((select count(*)::integer from public.inbox_breached_threads(pg_temp.sla_id(10))),0,'closed conversations leave active breached view');
select is((select resolved_at from public.inbox_sla_status(pg_temp.sla_id(10))),(select closed_at from public.inbox_threads where id=pg_temp.sla_id(30)),'closing freezes resolution endpoint');
select lives_ok($$select public.inbox_command(pg_temp.sla_id(10),'update',jsonb_build_object('thread_id',pg_temp.sla_id(30),'status','open'))$$,'member reopens conversation');
select is((select count(*)::integer from public.inbox_sla_status(pg_temp.sla_id(10))),0,'manual reopen waits for inbound in the new cycle');
reset role;
update public.inbox_threads set status='closed' where id=pg_temp.sla_id(30);
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at) values
  (pg_temp.sla_id(10),pg_temp.sla_id(40),pg_temp.sla_id(20),'in','text','Synthetic reopened inbound','received',now());
update public.inbox_threads set status='open',last_inbound_at=now(),sla_started_at=(select max(created_at) from public.inbox_messages where identity_id=pg_temp.sla_id(40)) where id=pg_temp.sla_id(30);

set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(1),'role','authenticated','aal','aal1')::text,true);
select is((select first_inbound_at from public.inbox_sla_status(pg_temp.sla_id(10))),(select sla_started_at from public.inbox_threads where id=pg_temp.sla_id(30)),'inbound reopen starts at arrival even when its event timestamp is earlier');
select is((select response_status from public.inbox_sla_status(pg_temp.sla_id(10))),'running','prior response cannot satisfy reopened cycle');
select lives_ok($$select public.save_inbox_sla_policy(pg_temp.sla_id(10),'line',true,60,480,array[1,2,3,4,5,6,7],'00:00','23:59')$$,'owner can use all business days');
reset role;
insert into public.inbox_threads(id,org_id,title) values(pg_temp.sla_id(300),pg_temp.sla_id(10),'Synthetic warning conversation');
insert into public.inbox_identities(id,org_id,connection_id,thread_id,user_id,conversation_id) values
  (pg_temp.sla_id(301),pg_temp.sla_id(10),pg_temp.sla_id(20),pg_temp.sla_id(300),'synthetic-warning-customer','synthetic-warning-conversation');
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at) values
  (pg_temp.sla_id(10),pg_temp.sla_id(301),pg_temp.sla_id(20),'in','text','Synthetic warning inbound','received',now()-interval '50 minutes');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(1),'role','authenticated','aal','aal1')::text,true);
select is((select response_status from public.inbox_sla_status(pg_temp.sla_id(10),array[pg_temp.sla_id(300)])),'warning','unanswered response warns after 80 percent of target');
select lives_ok($$select public.save_inbox_sla_policy(pg_temp.sla_id(10),'meta',true,60,480,array[1,2,3,4,5,6,7],'00:00','23:59')$$,'channels have independent policies');
reset role;
with instant as (select clock_timestamp() as at)
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at,delivered_at,request_id)
select pg_temp.sla_id(10),pg_temp.sla_id(41),pg_temp.sla_id(21),'in','text','Synthetic tied inbound','received',at,null,null from instant
union all
select pg_temp.sla_id(10),pg_temp.sla_id(41),pg_temp.sla_id(21),'out','text','Synthetic tied response','sent',at,at,gen_random_uuid() from instant;
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(2),'role','authenticated','aal','aal1')::text,true);
select is((select response_status from public.inbox_sla_status(pg_temp.sla_id(10),array[pg_temp.sla_id(30)]) where channel='meta'),'met','confirmed response at the inbound instant satisfies the clock');
select is((select count(*)::integer from public.inbox_sla_status(pg_temp.sla_id(10),array[pg_temp.sla_id(30)])),2,'merged conversation has independent clocks per channel');
select lives_ok($$select public.inbox_command(pg_temp.sla_id(10),'unmerge',jsonb_build_object('thread_id',pg_temp.sla_id(30),'identity_id',pg_temp.sla_id(41)))$$,'identity can split without losing messages');
select is((select count(*)::integer from public.inbox_sla_status(pg_temp.sla_id(10),array[pg_temp.sla_id(30)])),1,'split moves the channel clock with its identity');
select is((select response_status from public.inbox_sla_status(pg_temp.sla_id(10)) where channel='meta'),'met','split retains the confirmed response');
reset role;
update public.inbox_connections set status='connected',tested_revision=revision,tested_at=now(),enabled=true where id=pg_temp.sla_id(20);
update public.inbox_threads set status='closed' where id=pg_temp.sla_id(30);
select set_config('sla_test.revision',(select revision::text from public.inbox_connections where id=pg_temp.sla_id(20)),true);
set local role bbn_inbox_worker;
select is(public.ingest_inbox_events(pg_temp.sla_id(20),'line',current_setting('sla_test.revision')::uuid,repeat('a',64),'synthetic',jsonb_build_array(jsonb_build_object('id','synthetic-delayed-inbound','userId','synthetic-customer','conversationId','synthetic-conversation','timestamp',extract(epoch from now()-interval '2 days')*1000,'kind','text','text','Synthetic delayed inbound'))),1,'delayed event reopens through real ingress');
reset role;
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(2),'role','authenticated','aal','aal1')::text,true);
select is((select count(*)::integer from public.inbox_sla_status(pg_temp.sla_id(10),array[pg_temp.sla_id(30)])),1,'older inbound reopening still starts a clock');
select is((select first_inbound_at from public.inbox_sla_status(pg_temp.sla_id(10),array[pg_temp.sla_id(30)])),(select sla_started_at from public.inbox_threads where id=pg_temp.sla_id(30)),'delayed reopening starts at arrival and excludes old messages');
reset role;
update public.inbox_threads set last_inbound_at=now()-interval '2 days',status='closed' where id=pg_temp.sla_id(30);
select is(public.ingest_inbox_events(pg_temp.sla_id(20),'line',(select revision from public.inbox_connections where id=pg_temp.sla_id(20)),repeat('b',64),'synthetic',jsonb_build_array(jsonb_build_object('id','synthetic-newer-delayed-inbound','userId','synthetic-customer','conversationId','synthetic-conversation','timestamp',extract(epoch from now()-interval '1 day')*1000,'kind','text','text','Synthetic newer delayed inbound'))),1,'pre-close timestamp can advance last inbound while reopening');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(2),'role','authenticated','aal','aal1')::text,true);
select is((select first_response_at from public.inbox_sla_status(pg_temp.sla_id(10),array[pg_temp.sla_id(30)])),null::timestamptz,'advancing delayed event cannot revive a prior-cycle response');
reset role;
insert into public.inbox_threads(id,org_id,title) values(pg_temp.sla_id(400),pg_temp.sla_id(10),'Synthetic slow send');
insert into public.inbox_identities(id,org_id,connection_id,thread_id,user_id,conversation_id) values
  (pg_temp.sla_id(401),pg_temp.sla_id(10),pg_temp.sla_id(20),pg_temp.sla_id(400),'synthetic-slow-customer','synthetic-slow-conversation');
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at,request_id,created_by) values
  (pg_temp.sla_id(10),pg_temp.sla_id(401),pg_temp.sla_id(20),'in','text','Synthetic inbound','received',now()-interval '61 minutes',null,null),
  (pg_temp.sla_id(10),pg_temp.sla_id(401),pg_temp.sla_id(20),'out','text','Synthetic slow reply','sending',now()-interval '10 minutes',pg_temp.sla_id(402),pg_temp.sla_id(1)),
  (pg_temp.sla_id(10),pg_temp.sla_id(40),pg_temp.sla_id(20),'out','text','Synthetic closing reply','sending',now(),pg_temp.sla_id(403),pg_temp.sla_id(1));
update public.inbox_threads set status='closed' where id=pg_temp.sla_id(30);
set local role bbn_inbox_worker;
select lives_ok($$select public.inbox_finish_send(pg_temp.sla_id(10),pg_temp.sla_id(1),pg_temp.sla_id(402),'synthetic-slow-receipt')$$,'slow send finalizes through real receipt command');
select lives_ok($$select public.inbox_finish_send(pg_temp.sla_id(10),pg_temp.sla_id(1),pg_temp.sla_id(403),'synthetic-closed-receipt')$$,'receipt can finalize after closure');
reset role;
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(2),'role','authenticated','aal','aal1')::text,true);
select is((select response_status from public.inbox_sla_status(pg_temp.sla_id(10),array[pg_temp.sla_id(400)])),'breached','response uses confirmed receipt time rather than earlier claim time');
select is((select first_response_at from public.inbox_sla_status(pg_temp.sla_id(10),array[pg_temp.sla_id(30)])),null::timestamptz,'receipt after closure cannot satisfy a closed clock');
reset role;
set local role bbn_inbox_worker;
select is(public.ingest_inbox_events(pg_temp.sla_id(20),'line',current_setting('sla_test.revision')::uuid,repeat('c',64),'synthetic',jsonb_build_array(jsonb_build_object('id','synthetic-future-inbound','userId','synthetic-future-customer','conversationId','synthetic-future-conversation','timestamp',extract(epoch from now()+interval '4 minutes')*1000,'kind','text','text','Synthetic future inbound'))),1,'ingress accepts bounded platform clock skew');
reset role;
select set_config('sla_test.future_thread',(select thread_id::text from public.inbox_identities where user_id='synthetic-future-customer'),true);
select set_config('sla_test.future_identity',(select id::text from public.inbox_identities where user_id='synthetic-future-customer'),true);
set local role bbn_inbox_worker;
select is((public.inbox_claim_send(pg_temp.sla_id(10),pg_temp.sla_id(1),current_setting('sla_test.future_thread')::uuid,current_setting('sla_test.future_identity')::uuid,current_setting('sla_test.revision')::uuid,pg_temp.sla_id(501),'Synthetic immediate reply')->>'claimed')::boolean,true,'agent claims reply to future-dated inbound');
select lives_ok($$select public.inbox_finish_send(pg_temp.sla_id(10),pg_temp.sla_id(1),pg_temp.sla_id(501),'synthetic-future-receipt')$$,'immediate reply is confirmed before platform event time');
reset role;
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(2),'role','authenticated','aal','aal1')::text,true);
select is((select response_status from public.inbox_sla_status(pg_temp.sla_id(10),array[current_setting('sla_test.future_thread')::uuid])),'met','future platform timestamp cannot hide a confirmed first response');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.sla_id(1),'role','authenticated','aal','aal1')::text,true);
select lives_ok($$select public.save_inbox_sla_policy(pg_temp.sla_id(10),'line',false,60,480,array[1,2,3,4,5],'09:00','17:00')$$,'owner disables policy');
select ok((select count(*)>0 from public.inbox_sla_status(pg_temp.sla_id(10)) where channel='line'),'disabling a policy preserves clocks already promised under its snapshot');
select * from finish();
rollback;
