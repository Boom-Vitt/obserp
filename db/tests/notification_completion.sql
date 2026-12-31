-- Synthetic fixtures on an isolated fully migrated database only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.n370(n integer) returns uuid language sql immutable as $$
 select ('b3700000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.n370_as(n integer) returns void language sql as $$
 select set_config('request.jwt.claims',json_build_object('sub',pg_temp.n370(n),'role','authenticated','aal','aal2','session_id',pg_temp.n370(n+1000))::text,true);
$$;
insert into auth.users(id,email,email_confirmed_at) values
 (pg_temp.n370(1),'notification-owner'||chr(64)||'example.invalid',now()),
 (pg_temp.n370(2),'notification-member'||chr(64)||'example.invalid',now()),
 (pg_temp.n370(3),'notification-outsider'||chr(64)||'example.invalid',now());
insert into auth.sessions(id,user_id,created_at,updated_at) values
 (pg_temp.n370(1001),pg_temp.n370(1),now(),now()),(pg_temp.n370(1002),pg_temp.n370(2),now(),now()),
 (pg_temp.n370(1003),pg_temp.n370(3),now(),now());
insert into public.organizations(id,name,slug) values
 (pg_temp.n370(10),'Synthetic notification completion','notification-completion-fixture'),
 (pg_temp.n370(20),'Synthetic foreign notification workspace','notification-completion-foreign');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.n370(10),pg_temp.n370(1),'owner'),(pg_temp.n370(10),pg_temp.n370(2),'member'),
 (pg_temp.n370(20),pg_temp.n370(3),'owner');
-- HR events reach recipients with HR access, which members no longer hold (20261231070400): employee 2 has the hr role.
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.n370(10),pg_temp.n370(2),'hr');
select ok(not has_table_privilege('authenticated','public.notification_defaults','INSERT'),'defaults are command-only');
select ok(not has_function_privilege('anon','public.set_notification_preference(uuid,text,text,boolean)','EXECUTE'),'anonymous preferences denied');
select ok(not has_function_privilege('authenticated','public.claim_notification_email()','EXECUTE'),'members cannot claim recipient addresses');
select ok(not has_function_privilege('authenticated','public.maintain_notifications()','EXECUTE'),'members cannot run maintenance');
select ok(has_function_privilege('service_role','public.claim_notification_email()','EXECUTE'),'worker can claim delivery');
select is((select count(*) from pg_class where oid in ('public.notification_defaults'::regclass,'private.notification_email_deliveries'::regclass,'private.notification_reminders'::regclass) and relrowsecurity and relforcerowsecurity),3::bigint,'new tables force RLS');

select pg_temp.n370_as(1);
set local role authenticated;
select lives_ok($$select public.set_notification_default(pg_temp.n370(10),'ticket_due','email',true)$$,'staff sets workspace email default');
select lives_ok($$select public.set_notification_default(pg_temp.n370(10),'ticket_due','push',true)$$,'staff sets workspace push default');
select throws_ok($$select public.set_notification_default(pg_temp.n370(10),'unknown_event','email',true)$$,'23514',null,'defaults reject unknown events');
select throws_ok($$select public.set_notification_default(pg_temp.n370(10),'ticket_due',null,true)$$,'22023',null,'defaults reject missing channel');
select is((select email::text||push::text from public.notification_defaults where event='ticket_due'),'truetrue','channel edits preserve other defaults');
select pg_temp.n370_as(2);
select is((select count(*) from public.notification_defaults),1::bigint,'member can read workspace defaults');
select throws_ok($$select public.set_notification_default(pg_temp.n370(10),'ticket_due','email',false)$$,'42501',null,'member cannot set workspace defaults');
select lives_ok($$select public.set_notification_preference(pg_temp.n370(10),'ticket_due','in_app',false)$$,'member opts out in-app');
select is((select in_app::text||email::text||push::text from public.notification_preferences where event='ticket_due'),'falsetruetrue','first edit snapshots other inherited defaults');
select lives_ok($$select public.set_notification_preference(pg_temp.n370(10),'ticket_due','email',true)$$,'member enables email');
select throws_ok($$select public.set_notification_preference(pg_temp.n370(20),'ticket_due','email',true)$$,'42501',null,'preferences reject foreign workspace');
select pg_temp.n370_as(3);
select is((select count(*) from public.notification_defaults),0::bigint,'foreign workspace cannot read defaults');
reset role;
insert into private.mobile_push_devices(org_id,user_id,device_token,language,session_id)
 values(pg_temp.n370(10),pg_temp.n370(2),repeat('a',64),'en',pg_temp.n370(1002));
select private.notify(pg_temp.n370(10),pg_temp.n370(2),null,'ticket_due','Synthetic due notice','/tickets');
select is((select count(*) from public.notifications where org_id=pg_temp.n370(10) and event='ticket_due'),0::bigint,'in-app opt-out suppresses feed only');
select is((select count(*) from private.notification_email_deliveries where org_id=pg_temp.n370(10)),1::bigint,'email queues independently of in-app opt-out');
select is((select count(*) from private.mobile_push_deliveries q join private.mobile_push_devices d on d.id=q.device_id where d.org_id=pg_temp.n370(10)),1::bigint,'push queues independently of in-app opt-out');
create temp table email_claim as select * from public.claim_notification_email();
select is((select count(*) from email_claim where event='ticket_due'),1::bigint,'worker leases queued event');
select is((select count(*) from public.claim_notification_email()),0::bigint,'leased event cannot be claimed twice');
select is(public.finish_notification_email((select id from email_claim),(select lease_token from email_claim),'delivered'),true,'matching lease acknowledges delivery');
select is(public.finish_notification_email((select id from email_claim),(select lease_token from email_claim),'delivered'),false,'acknowledgement replay is harmless');
select private.notify(pg_temp.n370(10),pg_temp.n370(2),null,'ticket_due','Synthetic retry notice','/tickets');
create temp table retry_claim as select * from public.claim_notification_email();
select is(public.finish_notification_email((select id from retry_claim),gen_random_uuid(),'delivered'),false,'wrong lease cannot acknowledge an email');
select throws_ok($$select public.finish_notification_email((select id from retry_claim),(select lease_token from retry_claim),null)$$,'22023',null,'missing delivery outcome is rejected');
select is(public.finish_notification_email((select id from retry_claim),(select lease_token from retry_claim),'retry'),true,'temporary failure schedules a retry');
select is((select count(*) from public.claim_notification_email()),0::bigint,'retry waits until backoff expires');
update private.notification_email_deliveries set available_at=now()-interval '1 second' where id=(select id from retry_claim);
create temp table retry_again as select * from public.claim_notification_email();
select is((select attempts from private.notification_email_deliveries where id=(select id from retry_again)),2,'retry increments bounded attempt count');
select is(public.finish_notification_email((select id from retry_claim),(select lease_token from retry_claim),'delivered'),false,'expired lease cannot acknowledge a new attempt');
select is(public.finish_notification_email((select id from retry_again),(select lease_token from retry_again),'delivered'),true,'retried delivery can finish');
select private.notify(pg_temp.n370(10),pg_temp.n370(2),null,'ticket_due','Synthetic expired notice','/tickets');
update private.notification_email_deliveries set expires_at=now()-interval '1 second';
select is((select count(*) from public.claim_notification_email()),0::bigint,'expired delivery is discarded');
select private.notify(pg_temp.n370(10),pg_temp.n370(2),null,'ticket_due','Synthetic second notice','/tickets');
select pg_temp.n370_as(2);
set local role authenticated;
select public.set_notification_preference(pg_temp.n370(10),'ticket_due','email',false);
select public.set_notification_preference(pg_temp.n370(10),'ticket_due','push',false);
reset role;
select is((select count(*) from public.claim_notification_email()),0::bigint,'worker discards email after preference revocation');
select is((select count(*) from public.claim_mobile_push()),0::bigint,'worker discards push after preference revocation');

select pg_temp.n370_as(1);
insert into public.invitations(id,org_id,email,role,token,invited_by,expires_at) values
 (pg_temp.n370(300),pg_temp.n370(10),'synthetic-invitee'||chr(64)||'example.invalid','member','synthetic-notification-invite',pg_temp.n370(1),now()+interval '12 hours');
select public.maintain_notifications();
select is((select count(*) from public.notifications where event='invitation_expiring' and invitation_id=pg_temp.n370(300)),1::bigint,'expiring invitation reaches its inviter with resend reference');
select public.maintain_notifications();
select is((select count(*) from public.notifications where event='invitation_expiring' and invitation_id=pg_temp.n370(300)),1::bigint,'repeated maintenance does not repeat reminder');
update public.invitations set expires_at=now()+interval '6 hours' where id=pg_temp.n370(300);
select public.maintain_notifications();
select is((select count(*) from public.notifications where event='invitation_expiring' and invitation_id=pg_temp.n370(300)),2::bigint,'renewed expiry starts a new reminder cycle');
insert into public.notifications(org_id,recipient_id,event,message,link,read_at) values
 (pg_temp.n370(10),pg_temp.n370(1),'new_sign_in','Synthetic old read notice','/notifications',now()-interval '91 days'),
 (pg_temp.n370(10),pg_temp.n370(1),'new_sign_in','Synthetic unread notice','/notifications',null),
 (pg_temp.n370(10),pg_temp.n370(1),'new_sign_in','Synthetic recent read notice','/notifications',now()-interval '1 day');
select public.maintain_notifications();
select is((select count(*) from public.notifications where message='Synthetic old read notice'),0::bigint,'retention removes only old read notifications');
select is((select count(*) from public.notifications where message in ('Synthetic unread notice','Synthetic recent read notice')),2::bigint,'unread and recent notifications survive retention');

insert into public.projects(id,org_id,name,status) values(pg_temp.n370(100),pg_temp.n370(10),'Synthetic notification project','in_progress');
insert into public.ticket_board_columns(org_id,key,label,position,is_done) values(pg_temp.n370(10),'todo','To do',0,false);
insert into public.tickets(id,org_id,project_id,title,status,assignee,due_date) values
 (pg_temp.n370(101),pg_temp.n370(10),pg_temp.n370(100),'Synthetic due ticket','todo',pg_temp.n370(1),(now() at time zone 'Asia/Bangkok')::date);
select public.maintain_notifications();
select public.maintain_notifications();
select is((select count(*) from public.notifications where recipient_id=pg_temp.n370(1) and event='ticket_due'),1::bigint,'due ticket sends one notification per assignee and date');
insert into public.work_proposals(id,org_id,proposed_by,source,title,body) values
 (pg_temp.n370(201),pg_temp.n370(10),pg_temp.n370(2),'member','Synthetic proposal','Synthetic proposal body');
select is((select count(*) from public.notifications where recipient_id=pg_temp.n370(1) and event='work_approval_requested'),1::bigint,'work review queue notifies staff');
insert into public.inbox_threads(id,org_id,title,assigned_to) values
 (pg_temp.n370(202),pg_temp.n370(10),'Synthetic inbox thread',pg_temp.n370(1));
select is((select count(*) from public.notifications where recipient_id=pg_temp.n370(1) and event='inbox_assigned'),1::bigint,'customer inbox assignment notifies assignee');
update public.inbox_threads set title='Synthetic renamed thread' where id=pg_temp.n370(202);
select is((select count(*) from public.notifications where org_id=pg_temp.n370(10) and event='inbox_assigned'),1::bigint,'unrelated inbox edit does not repeat assignment');
insert into public.video_meetings(id,org_id,title,scheduled_start,scheduled_end,scheduled_date,organizer_id) values
 (pg_temp.n370(203),pg_temp.n370(10),'Synthetic meeting',now()+interval '1 day',now()+interval '25 hours',current_date+1,pg_temp.n370(1));
insert into public.video_meeting_participants(org_id,meeting_id,user_id,role,invited) values
 (pg_temp.n370(10),pg_temp.n370(203),pg_temp.n370(2),'attendee',true);
select is((select count(*) from public.notifications where recipient_id=pg_temp.n370(2) and event='meeting_invited'),1::bigint,'meeting invitation notifies invited member');
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) values
 (pg_temp.n370(10),pg_temp.n370(2),2099,pg_temp.n370(1),2);
insert into public.hr_leave_requests(id,org_id,employee_id,year,leave_date,reason,charged_half_days) values
 (pg_temp.n370(204),pg_temp.n370(10),pg_temp.n370(2),2099,'2099-01-01','Synthetic leave reason',2);
update public.hr_leave_requests set status='approved',decided_by=pg_temp.n370(1),decided_at=now() where id=pg_temp.n370(204);
select is((select count(*) from public.notifications where recipient_id=pg_temp.n370(1) and event='hr_approval_requested'),1::bigint,'leave request notifies its manager once');
select is((select count(*) from public.notifications where recipient_id=pg_temp.n370(2) and event='hr_request_changed'),1::bigint,'leave decision notifies employee exactly once');
select ok(not exists(select 1 from public.notifications where message like '%Synthetic leave reason%'),'leave reason stays out of notification payload');

insert into public.activities(id,org_id,type,body,owner) values
 (pg_temp.n370(205),pg_temp.n370(10),'follow_up','Synthetic assigned activity',pg_temp.n370(2));
select is((select count(*) from public.notifications where recipient_id=pg_temp.n370(2) and event='work_assigned'),1::bigint,'work inbox assignment notifies its owner');
update public.activities set body='Synthetic edited activity' where id=pg_temp.n370(205);
select is((select count(*) from public.notifications where org_id=pg_temp.n370(10) and event='work_assigned'),1::bigint,'unrelated activity edits do not repeat assignment');

-- Counts are feed rows for the event in total / email and push rows for one source.
-- Main's chat levels decide recipients: 2 muted ('none'), 4 'mentions', 5 'all'.
insert into auth.users(id,email,email_confirmed_at) values
 (pg_temp.n370(4),'notification-mentions'||chr(64)||'example.invalid',now()),
 (pg_temp.n370(5),'notification-all'||chr(64)||'example.invalid',now());
-- Sessions before memberships, so these fixture sign-ins notify no workspace.
insert into auth.sessions(id,user_id,created_at,updated_at) values
 (pg_temp.n370(1004),pg_temp.n370(4),now(),now()),(pg_temp.n370(1005),pg_temp.n370(5),now(),now());
insert into public.memberships(org_id,user_id,role) values(pg_temp.n370(10),pg_temp.n370(4),'member'),(pg_temp.n370(10),pg_temp.n370(5),'member');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.n370(10),pg_temp.n370(4),'hr');
insert into public.notification_preferences(org_id,user_id,event,in_app,email,push) values
 (pg_temp.n370(10),pg_temp.n370(4),'chat_mentioned',true,true,true),(pg_temp.n370(10),pg_temp.n370(4),'chat_message',true,true,true),
 (pg_temp.n370(10),pg_temp.n370(5),'chat_message',true,true,true),(pg_temp.n370(10),pg_temp.n370(5),'chat_mentioned',true,true,true),
 (pg_temp.n370(10),pg_temp.n370(2),'chat_mentioned',true,true,true);
insert into private.mobile_push_devices(org_id,user_id,device_token,language,session_id) values
 (pg_temp.n370(10),pg_temp.n370(4),repeat('b',64),'en',pg_temp.n370(1004)),(pg_temp.n370(10),pg_temp.n370(5),repeat('c',64),'en',pg_temp.n370(1005));
insert into public.chat_channels(id,org_id,kind,name,created_by) values
 (pg_temp.n370(210),pg_temp.n370(10),'public','Synthetic mention channel',pg_temp.n370(1));
insert into public.chat_channel_members(org_id,channel_id,user_id,notify) values
 (pg_temp.n370(10),pg_temp.n370(210),pg_temp.n370(1),'all'),(pg_temp.n370(10),pg_temp.n370(210),pg_temp.n370(2),'none'),
 (pg_temp.n370(10),pg_temp.n370(210),pg_temp.n370(4),'mentions'),(pg_temp.n370(10),pg_temp.n370(210),pg_temp.n370(5),'all');
create function pg_temp.n370_count(p_user integer,p_event text,p_source integer) returns text language sql as $$
 select (select count(*) from public.notifications where recipient_id=pg_temp.n370(p_user) and event=p_event)::text||'/'||
  (select count(*) from private.notification_email_deliveries where recipient_id=pg_temp.n370(p_user) and event=p_event and source_key=pg_temp.n370(p_source)::text)::text||'/'||
  (select count(*) from private.mobile_push_deliveries q join private.mobile_push_devices d on d.id=q.device_id
    where d.user_id=pg_temp.n370(p_user) and q.event=p_event and q.source_key=pg_temp.n370(p_source)::text)::text;
$$;
select pg_temp.n370_as(1);
insert into public.chat_messages(id,org_id,channel_id,author_id,body,mentions) values
 (pg_temp.n370(211),pg_temp.n370(10),pg_temp.n370(210),pg_temp.n370(1),'Synthetic direct mention',array[pg_temp.n370(1),pg_temp.n370(2),pg_temp.n370(4)]);
select is((select count(*) from public.notifications where event in ('chat_message','chat_mentioned') and recipient_id=pg_temp.n370(2)),0::bigint,'channel mute silences direct mentions, as on main');
select is((select count(*) from public.notifications where event in ('chat_message','chat_mentioned') and recipient_id=pg_temp.n370(1)),0::bigint,'self mention does not notify');
select is(pg_temp.n370_count(4,'chat_mentioned',211),'1/1/1','mentioned member gets exactly one in-app, email and push delivery');
select is(pg_temp.n370_count(4,'chat_message',211),'0/0/0','mentioned member does not also receive generic message');
select is(pg_temp.n370_count(5,'chat_message',211),'1/1/1','all-messages member gets exactly one delivery per channel');
insert into public.chat_messages(id,org_id,channel_id,author_id,body) values
 (pg_temp.n370(213),pg_temp.n370(10),pg_temp.n370(210),pg_temp.n370(1),'Synthetic plain message');
select is(pg_temp.n370_count(4,'chat_message',213),'0/0/0','mentions-only member skips plain messages');
select is(pg_temp.n370_count(5,'chat_message',213),'2/1/1','all-messages member hears plain messages once');
insert into public.chat_messages(id,org_id,channel_id,author_id,body,broadcast) values
 (pg_temp.n370(214),pg_temp.n370(10),pg_temp.n370(210),pg_temp.n370(1),'Synthetic channel broadcast','channel');
select is(pg_temp.n370_count(4,'chat_message',214),'1/1/1','@channel reaches mentions-only member once');
select is((select count(*) from public.notifications where recipient_id=pg_temp.n370(2) and event in ('chat_message','chat_mentioned')),0::bigint,'@channel does not reach a muted member');
select public.chat_revise_message(pg_temp.n370(211),0,'Synthetic mention removed',false,'{}');
select is((select count(*) from public.claim_notification_email() where event='chat_mentioned'),0::bigint,'email claim discards removed mention');
select is((select count(*) from public.claim_mobile_push() where event='chat_mentioned'),0::bigint,'push claim discards removed mention');
select public.chat_revise_message(pg_temp.n370(211),1,'Synthetic mention restored',false,array[pg_temp.n370(4)]);
select is((select count(*) from public.notifications where event='chat_mentioned' and recipient_id=pg_temp.n370(4)),1::bigint,'removing and restoring mention does not duplicate notification');
insert into public.chat_messages(id,org_id,channel_id,author_id,body) values
 (pg_temp.n370(212),pg_temp.n370(10),pg_temp.n370(210),pg_temp.n370(1),'Synthetic message before mention');
select public.chat_revise_message(pg_temp.n370(212),0,'Synthetic mention added by edit',false,array[pg_temp.n370(2),pg_temp.n370(4)]);
select is(pg_temp.n370_count(4,'chat_mentioned',212),'2/1/1','editing a message can add its first direct mention');
select is((select count(*) from public.notifications where event='chat_mentioned' and recipient_id=pg_temp.n370(2)),0::bigint,'mention added by edit still respects mute');
update public.chat_channel_members set notify='none' where channel_id=pg_temp.n370(210) and user_id=pg_temp.n370(5);
select is((select count(*) from public.claim_mobile_push() q join private.mobile_push_devices d on d.device_token=q.device_token where d.user_id=pg_temp.n370(5)),0::bigint,'push claim drops messages for a member who muted the channel');

-- One delivery per channel for a sign-in: the push is keyed by the session, the email stays account-level.
insert into public.notification_preferences(org_id,user_id,event,in_app,email,push) values(pg_temp.n370(10),pg_temp.n370(4),'new_sign_in',true,true,true);
insert into auth.sessions(id,user_id,created_at,updated_at) values(pg_temp.n370(1014),pg_temp.n370(4),now(),now());
select is(pg_temp.n370_count(4,'new_sign_in',1014),'1/0/1','sign-in queues one feed row and one push per device, no workspace email');
select is((select count(*) from private.sign_in_email_deliveries where user_id=pg_temp.n370(4)),1::bigint,'sign-in email is queued once on its own account-level queue');

-- HR stays in the in-app feed even when a member turns other channels on.
insert into public.notification_preferences(org_id,user_id,event,in_app,email,push) values(pg_temp.n370(10),pg_temp.n370(4),'hr_request_changed',true,true,true);
select private.notify(pg_temp.n370(10),pg_temp.n370(4),null,'hr_request_changed','Synthetic HR status','/hr');
select is((select count(*) from public.notifications where recipient_id=pg_temp.n370(4) and event='hr_request_changed'),1::bigint,'HR event reaches the feed');
select is((select count(*) from private.notification_email_deliveries where recipient_id=pg_temp.n370(4) and event like 'hr\_%')
 +(select count(*) from private.mobile_push_deliveries where event like 'hr\_%'),0::bigint,'HR event is never emailed or pushed');

-- #342: a deactivated member receives nothing, and what was queued for them is dropped.
insert into public.chat_messages(id,org_id,channel_id,author_id,body,mentions) values
 (pg_temp.n370(215),pg_temp.n370(10),pg_temp.n370(210),pg_temp.n370(1),'Synthetic mention before deactivation',array[pg_temp.n370(4)]);
update public.memberships set deactivated_at=now() where org_id=pg_temp.n370(10) and user_id=pg_temp.n370(4);
insert into public.chat_messages(id,org_id,channel_id,author_id,body,mentions) values
 (pg_temp.n370(216),pg_temp.n370(10),pg_temp.n370(210),pg_temp.n370(1),'Synthetic mention after deactivation',array[pg_temp.n370(4)]);
select private.notify(pg_temp.n370(10),pg_temp.n370(4),null,'ticket_due','Synthetic deactivated notice','/tickets');
select is(pg_temp.n370_count(4,'chat_mentioned',216),'3/0/0','deactivated member gets no chat delivery on any channel');
select is((select count(*) from public.notifications where recipient_id=pg_temp.n370(4) and event='ticket_due'),0::bigint,'deactivated member gets no in-app notification');
select is((select count(*) from public.claim_notification_email() q where q.to_address like 'notification-mentions%'),0::bigint,'email claim drops queued mail for a deactivated member');
select is((select count(*) from public.claim_mobile_push() where device_token=repeat('b',64)),0::bigint,'push claim drops queued push for a deactivated member');
select ok(not private.mobile_push_allowed(pg_temp.n370(10),pg_temp.n370(4),'new_sign_in'),'deactivated member fails the recipient check');

-- Every event the feed accepts maps to a real module permission; a missing mapping fails here.
create temp table n370_events as select (regexp_matches(pg_get_constraintdef(oid),'''([a-z_]+)''','g'))[1] as event
 from pg_constraint where conname='notifications_event_check' and conrelid='public.notifications'::regclass;
select cmp_ok((select count(*) from n370_events),'>=',25::bigint,'event list is read from the constraint');
select is((select array_agg(event order by event) from n370_events where private.notification_event_permission(event) is null
  or not exists(select 1 from public.permissions p where p.key=private.notification_event_permission(event))),null,'every notification event maps to a known module permission');
select is((select string_agg(e||'='||private.notification_event_permission(e),' ' order by e) from (values('hr_approval_requested'),('hr_request_changed'),('hr_employee_due')) v(e)),
  'hr_approval_requested=leave:access hr_employee_due=hr:access hr_request_changed=leave:access',
  'leave requests and decisions reach staff through leave access; employee contract alerts stay with HR (20261231098820)');
select is(private.notification_event_permission('not_an_event'),null,'unknown events have no module and are refused');
select ok(not private.mobile_push_allowed(pg_temp.n370(10),pg_temp.n370(1),'not_an_event'),'recipient check fails closed for unmapped events');
select is((select count(*) from n370_events e where not exists(select 1 from pg_constraint c where c.conname in ('notification_preferences_event_check','notification_defaults_event_check')
  and pg_get_constraintdef(c.oid) like '%'''||e.event||'''%' group by e.event having count(*)=2)),0::bigint,'preferences and defaults accept every feed event');

select pg_temp.n370_as(2);
set local role authenticated;
select public.set_notification_preference(pg_temp.n370(10),'meeting_invited','email',true);
reset role;
select private.notify(pg_temp.n370(10),pg_temp.n370(2),null,'meeting_invited','Synthetic permission test','/meetings');
delete from public.user_roles where org_id=pg_temp.n370(10) and user_id=pg_temp.n370(2);
select is((select count(*) from public.claim_notification_email() where event='meeting_invited'),0::bigint,'worker rechecks module permission before delivery');
select pg_temp.n370_as(1);
insert into public.roles(key,name_en,name_th,base_role,position,org_id) values
 ('custom_b37000000000','Synthetic notifications only','บทบาทแจ้งเตือนทดสอบ','member',30000,pg_temp.n370(10));
insert into public.role_permissions(role_key,permission_key) values('custom_b37000000000','notifications:access');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.n370(10),pg_temp.n370(2),'custom_b37000000000');
insert into public.notifications(org_id,recipient_id,event,message,link) values
 (pg_temp.n370(10),pg_temp.n370(2),'ticket_assigned','Synthetic revoked ticket detail','/tickets'),
 (pg_temp.n370(10),pg_temp.n370(2),'new_sign_in','Synthetic account notice','/settings');
select pg_temp.n370_as(2);
set local role authenticated;
select is((select count(*) from public.notifications where event='ticket_assigned'),0::bigint,'revoked source permission hides historical ticket rows');
select is((select count(*) from public.notifications where event='new_sign_in'),1::bigint,'account notice remains visible with notification access');
with changed as(update public.notifications set read_at=now() where event='ticket_assigned' returning id)
select is((select count(*) from changed),0::bigint,'revoked source permission prevents read-state updates');
select throws_ok($$select public.set_notification_preference(pg_temp.n370(10),'ticket_due','email',true)$$,'42501',null,'view-only role cannot change preferences (#340 action gate)');
reset role;
delete from public.user_roles where org_id=pg_temp.n370(10) and user_id=pg_temp.n370(2);

select pg_temp.n370_as(2);
set local role authenticated;
select is((select count(*) from public.notification_defaults),0::bigint,'lost notification module hides defaults');
select throws_ok($$select public.set_notification_preference(pg_temp.n370(10),'ticket_due','email',true)$$,'42501',null,'lost module blocks preference command');
reset role;
select * from finish();
rollback;
