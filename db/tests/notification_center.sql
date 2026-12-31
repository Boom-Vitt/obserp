-- Administrator-only, disposable fully migrated database. Never run against live data.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.nc(n integer) returns uuid language sql immutable as $$
  select ('a3700000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.act_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.nc(n))::text,true);
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.nc(1),'notify-owner@example.invalid',now()),
  (pg_temp.nc(2),'notify-member@example.invalid',now()),
  (pg_temp.nc(3),'notify-outsider@example.invalid',now()),
  (pg_temp.nc(4),'notify-invitee@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.nc(10),'obserp notify fixture','notify-fixture'),
  (pg_temp.nc(20),'obserp other notify fixture','notify-other-fixture');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.nc(10),pg_temp.nc(1),'owner'),
  (pg_temp.nc(10),pg_temp.nc(2),'member'),
  (pg_temp.nc(20),pg_temp.nc(3),'owner');
insert into public.projects(id,org_id,name,status) values (pg_temp.nc(100),pg_temp.nc(10),'Fixture rollout','in_progress');

select is((select count(*) from pg_class where oid in ('public.notifications'::regclass,'public.notification_preferences'::regclass)
  and relrowsecurity and relforcerowsecurity),2::bigint,'both tables enable and force RLS');
select is((select count(*) from public.privacy_classification where table_name in ('notifications','notification_preferences')),21::bigint,'all notification columns are registered in privacy_classification');
select ok(not has_table_privilege('anon','public.notifications','SELECT'),'anonymous cannot read the feed');
select ok(not has_table_privilege('anon','public.notification_preferences','SELECT'),'anonymous cannot read preferences');
select ok(not has_table_privilege('authenticated','public.notifications','INSERT'),'members cannot write the feed directly');
select ok(not has_function_privilege('authenticated','private.notify(uuid,uuid,uuid,text,text,text,uuid)','EXECUTE'),'members cannot call the feed writer');
select is((select count(*) from public.role_permissions where permission_key='notifications:access'),18::bigint,'the ten original built-in roles and the eight roles that receive workflow items hold the notifications module');

-- A ticket assigned to the owner lands in the owner's center.
select pg_temp.act_as(1);
set local role authenticated;
select lives_ok($$insert into public.ticket_board_columns(org_id,key,label,position,is_done) values
  (pg_temp.nc(10),'todo','To do',0,false),(pg_temp.nc(10),'shipped','Shipped',1,true)$$,'owner sets up the board');
select pg_temp.act_as(2);
select lives_ok($$insert into public.tickets(id,org_id,project_id,title,status,assignee)
  values (pg_temp.nc(501),pg_temp.nc(10),pg_temp.nc(100),'Fixture ticket one','todo',pg_temp.nc(1))$$,'member assigns a ticket to the owner');
select is((select count(*) from public.notifications),0::bigint,'a member cannot read another member''s notifications');

select pg_temp.act_as(1);
select is((select count(*) from public.notifications),1::bigint,'the assignee sees one notification');
select is((select event from public.notifications),'ticket_assigned','it carries the ticket event');
select is((select link from public.notifications),'/tickets/'||pg_temp.nc(501),'it links to the ticket');
select is((select actor_id from public.notifications),pg_temp.nc(2),'it names the member who assigned it');
select throws_ok($$update public.notifications set message='edited'$$,'42501',null,'a recipient cannot rewrite a notification');
select throws_ok($$delete from public.notifications$$,'42501',null,'a recipient cannot delete a notification');
update public.notifications set read_at=now();
select is((select count(*) from public.ticket_notifications where read_at is null),0::bigint,'reading it in the center marks the ticket notification read');

-- Preferences are per member and per event.
select lives_ok($$insert into public.notification_preferences(org_id,user_id,event,in_app) values (pg_temp.nc(10),pg_temp.nc(1),'ticket_status_changed',false)$$,'owner switches one event off in-app');
select is((select email::text||push::text from public.notification_preferences),'falsefalse','email and push start off');
-- The statement the app sends when a member flips one channel.
select lives_ok($$insert into public.notification_preferences(org_id,user_id,event,email) values (pg_temp.nc(10),pg_temp.nc(1),'ticket_status_changed',true)
  on conflict (org_id,user_id,event) do update set org_id=excluded.org_id,user_id=excluded.user_id,event=excluded.event,email=excluded.email$$,'saving one channel upserts the member''s row');
select is((select in_app::text||email::text||push::text from public.notification_preferences),'falsetruefalse','and leaves the other channels as they were');
select throws_ok($$insert into public.notification_preferences(org_id,user_id,event) values (pg_temp.nc(10),pg_temp.nc(2),'ticket_assigned')$$,'42501',null,'a member cannot set another member''s preferences');
select throws_ok($$insert into public.notification_preferences(org_id,user_id,event) values (pg_temp.nc(10),pg_temp.nc(1),'no_such_event')$$,'23514',null,'unknown events are rejected');
select throws_ok($$insert into public.notification_preferences(org_id,user_id,event) values (pg_temp.nc(20),pg_temp.nc(1),'ticket_assigned')$$,'42501',null,'preferences cannot be written into another workspace');

select pg_temp.act_as(2);
select is((select count(*) from public.notification_preferences),0::bigint,'a member cannot read another member''s preferences');
select lives_ok($$update public.tickets set status='shipped' where id=pg_temp.nc(501)$$,'member moves the owner''s ticket');
select lives_ok($$insert into public.tickets(id,org_id,project_id,title,status,assignee)
  values (pg_temp.nc(502),pg_temp.nc(10),pg_temp.nc(100),'Fixture ticket two','todo',pg_temp.nc(1))$$,'member assigns a second ticket');

select pg_temp.act_as(1);
select is((select count(*) from public.ticket_notifications where kind='status_changed'),1::bigint,'the ticket board still records the status change');
select is((select count(*) from public.notifications where event='ticket_status_changed'),0::bigint,'the switched-off event stays out of the center');
select is((select count(*) from public.notifications where read_at is null),1::bigint,'the second assignment arrives unread');
update public.ticket_notifications set read_at=now() where ticket_id=pg_temp.nc(502);
select is((select count(*) from public.notifications where read_at is null),0::bigint,'reading it on the ticket board marks the center copy read');

-- The inviter hears when an invitation is accepted.
select lives_ok($$insert into public.invitations(org_id,email,role,token,invited_by,expires_at)
  values (pg_temp.nc(10),'notify-invitee@example.invalid','member','notify-invite-token',pg_temp.nc(1),now()+interval '7 days')$$,'owner invites a new member');
select pg_temp.act_as(4);
select is(public.accept_workspace_invitation('notify-invite-token'),pg_temp.nc(10),'the invitee accepts');
select is((select count(*) from public.notifications),0::bigint,'the new member starts with an empty center');
select pg_temp.act_as(1);
select is((select message from public.notifications where event='invitation_accepted'),'notify-invitee@example.invalid','the inviter is told who accepted');
select is((select actor_id::text||' '||link from public.notifications where event='invitation_accepted'),pg_temp.nc(4)::text||' /settings','with the new member and a link to settings');

-- Other workspaces see nothing.
select pg_temp.act_as(3);
select is((select count(*) from public.notifications),0::bigint,'another workspace cannot read the feed');
select is((select count(*) from public.notification_preferences),0::bigint,'another workspace cannot read preferences');

-- The writer never fails its source, and rows stay inside the app and the workspace.
reset role;
select lives_ok($$select private.notify(pg_temp.nc(10),pg_temp.nc(3),null,'ticket_assigned','Not a member','/tickets')$$,'notifying a non-member is a no-op');
select is((select count(*) from public.notifications where recipient_id=pg_temp.nc(3)),0::bigint,'and writes nothing');
select throws_ok($$insert into public.notifications(org_id,recipient_id,event,message,link) values (pg_temp.nc(10),pg_temp.nc(1),'ticket_assigned','Off-site','//example.invalid/x')$$,'23514',null,'a link cannot leave the app');
delete from public.tickets where id=pg_temp.nc(502);
select is((select count(*) from public.notifications where link='/tickets/'||pg_temp.nc(502)),0::bigint,'deleting a ticket removes its notifications');
delete from public.memberships where org_id=pg_temp.nc(10) and user_id=pg_temp.nc(1);
select is((select count(*) from public.notifications where recipient_id=pg_temp.nc(1))+(select count(*) from public.notification_preferences where user_id=pg_temp.nc(1)),0::bigint,'removing a member removes their feed and preferences');

select * from finish();
rollback;
