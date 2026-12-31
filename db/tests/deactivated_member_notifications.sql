-- Synthetic fixtures on an isolated fully migrated database only.
-- #765: a deactivated member gets nothing on any channel (in-app feed, email
-- queue, push queue), their paired device is suspended, and reactivating them
-- resumes delivery on the same device without replaying what was skipped.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.d765(n integer) returns uuid language sql immutable as $$
 select ('b7650000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
-- The owner signs in without a session row, as in workspace_user_lifecycle.sql.
create function pg_temp.d765_as(n integer) returns void language sql as $$
 select set_config('request.jwt.claims',json_build_object('sub',pg_temp.d765(n),'role','authenticated','aal','aal1')::text,true);
$$;
-- Feed rows for a message / queued email / queued push, for one member.
create function pg_temp.d765_count(p_user integer,p_message text) returns text language sql as $$
 select (select count(*) from public.notifications where recipient_id=pg_temp.d765(p_user) and message=p_message)::text||'/'||
  (select count(*) from private.notification_email_deliveries where recipient_id=pg_temp.d765(p_user))::text||'/'||
  (select count(*) from private.mobile_push_deliveries q join private.mobile_push_devices d on d.id=q.device_id
    where d.user_id=pg_temp.d765(p_user))::text;
$$;
grant execute on function pg_temp.d765(integer),pg_temp.d765_as(integer) to authenticated;

-- 1 owner, 2 member who is deactivated and reactivated, 3 member who stays active.
insert into auth.users(id,email,email_confirmed_at) values
 (pg_temp.d765(1),'deactivated-notify-owner'||chr(64)||'example.invalid',now()),
 (pg_temp.d765(2),'deactivated-notify-member'||chr(64)||'example.invalid',now()),
 (pg_temp.d765(3),'deactivated-notify-peer'||chr(64)||'example.invalid',now());
-- Sessions before memberships, so these fixture sign-ins notify no workspace.
insert into auth.sessions(id,user_id,created_at,updated_at) values
 (pg_temp.d765(1002),pg_temp.d765(2),now(),now()),(pg_temp.d765(1003),pg_temp.d765(3),now(),now());
insert into public.organizations(id,name,slug) values(pg_temp.d765(10),'Synthetic deactivated notifications','deactivated-notify-fixture');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.d765(10),pg_temp.d765(1),'owner'),(pg_temp.d765(10),pg_temp.d765(2),'member'),(pg_temp.d765(10),pg_temp.d765(3),'member');
insert into public.notification_preferences(org_id,user_id,event,in_app,email,push) values
 (pg_temp.d765(10),pg_temp.d765(2),'ticket_due',true,true,true),(pg_temp.d765(10),pg_temp.d765(3),'ticket_due',true,true,true);
insert into private.mobile_push_devices(id,org_id,user_id,device_token,language,session_id) values
 (pg_temp.d765(20),pg_temp.d765(10),pg_temp.d765(2),repeat('d',64),'th',pg_temp.d765(1002)),
 (pg_temp.d765(30),pg_temp.d765(10),pg_temp.d765(3),repeat('e',64),'en',pg_temp.d765(1003));

-- Active: one delivery on every channel.
select private.notify(pg_temp.d765(10),pg_temp.d765(2),null,'ticket_due','Synthetic before deactivation','/tickets');
select private.notify(pg_temp.d765(10),pg_temp.d765(3),null,'ticket_due','Synthetic peer notice','/tickets');
select is(pg_temp.d765_count(2,'Synthetic before deactivation'),'1/1/1','an active member gets an in-app, email and push delivery');

-- Deactivation through the existing command.
select pg_temp.d765_as(1);
set local role authenticated;
select lives_ok(format('select public.set_member_active(%L,%L,false)',pg_temp.d765(10),pg_temp.d765(2)),'the owner deactivates the member');
reset role;
select is(pg_temp.d765_count(2,'Synthetic before deactivation'),'1/0/0','deactivation drops queued email and push but keeps the feed history');
select ok((select suspended_at is not null from private.mobile_push_devices where id=pg_temp.d765(20)),'deactivation suspends the member''s push registration');
select is((select count(*) from private.mobile_push_devices where id=pg_temp.d765(20)),1::bigint,'the suspended registration is kept for reactivation');
select is(pg_temp.d765_count(3,'Synthetic peer notice'),'1/1/1','an active teammate''s deliveries are untouched');
select ok((select suspended_at is null from private.mobile_push_devices where id=pg_temp.d765(30)),'an active teammate''s registration stays live');

-- Deactivated: both notification entry points skip the member on every channel.
select private.notify(pg_temp.d765(10),pg_temp.d765(2),null,'ticket_due','Synthetic while deactivated','/tickets');
select private.notification_emit(pg_temp.d765(10),pg_temp.d765(2),null,'ticket_due','Synthetic while deactivated','/tickets',null,null,'synthetic-765-emit');
select is(pg_temp.d765_count(2,'Synthetic while deactivated'),'0/0/0','private.notify and notification_emit skip a deactivated member on all channels');
select ok(not private.mobile_push_allowed(pg_temp.d765(10),pg_temp.d765(2),'ticket_due'),'a deactivated member fails the recipient check');

-- Rows queued around the deactivation (another path or a concurrent write) are
-- dropped by the delivery workers, not sent.
insert into private.notification_email_deliveries(org_id,recipient_id,event,source_key)
 values(pg_temp.d765(10),pg_temp.d765(2),'ticket_due','synthetic-765-raced');
insert into private.mobile_push_deliveries(device_id,event,source_key) values(pg_temp.d765(20),'ticket_due','synthetic-765-raced');
create temp table d765_email as select * from public.claim_notification_email();
create temp table d765_push as select * from public.claim_mobile_push();
select is((select count(*) from d765_email where to_address like 'deactivated-notify-member%'),0::bigint,'the email worker sends nothing to a deactivated member');
select is((select count(*) from d765_push where device_token=repeat('d',64)),0::bigint,'the push worker sends nothing to a deactivated member');
select is(pg_temp.d765_count(2,'Synthetic while deactivated'),'0/0/0','the workers drop the deactivated member''s queued rows');
select is((select count(*) from d765_email where to_address like 'deactivated-notify-peer%'),1::bigint,'the email worker still serves an active teammate');
select is((select count(*) from d765_push where device_token=repeat('e',64)),1::bigint,'the push worker still serves an active teammate');

-- Reactivation through the existing command.
select pg_temp.d765_as(1);
set local role authenticated;
select lives_ok(format('select public.set_member_active(%L,%L,true)',pg_temp.d765(10),pg_temp.d765(2)),'the owner reactivates the member');
reset role;
select ok((select suspended_at is null from private.mobile_push_devices where id=pg_temp.d765(20)),'reactivation restores the same push registration');
select is((select count(*) from public.notifications where recipient_id=pg_temp.d765(2)),1::bigint,'reactivation does not replay skipped in-app notifications');
select is((select count(*) from public.claim_notification_email() where to_address like 'deactivated-notify-member%'),0::bigint,'reactivation does not replay skipped email');
select is((select count(*) from public.claim_mobile_push() where device_token=repeat('d',64)),0::bigint,'reactivation does not replay skipped push');

-- Active again: delivery resumes on every channel.
select private.notify(pg_temp.d765(10),pg_temp.d765(2),null,'ticket_due','Synthetic after reactivation','/tickets');
select is(pg_temp.d765_count(2,'Synthetic after reactivation'),'1/1/1','a reactivated member gets in-app, email and push again');
select is((select count(*) from public.claim_notification_email() where to_address like 'deactivated-notify-member%'),1::bigint,'the email worker delivers to the reactivated member');
select is((select count(*) from public.claim_mobile_push() where device_token=repeat('d',64)),1::bigint,'the push worker delivers to the reactivated member''s device');

-- A suspended device is skipped by the push queue on its own.
update private.mobile_push_devices set suspended_at=now() where id=pg_temp.d765(20);
select private.notify(pg_temp.d765(10),pg_temp.d765(2),null,'ticket_due','Synthetic suspended device','/tickets');
select is((select count(*) from private.mobile_push_deliveries q where q.device_id=pg_temp.d765(20) and q.attempts=0),0::bigint,'no push is queued for a suspended device');

select * from finish();
rollback;
