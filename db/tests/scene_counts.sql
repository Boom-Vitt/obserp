-- Native psql fixture for public.scene_counts, the hospital scene's counts (#944, ruling 4c). Every failed assertion
-- aborts. For each value: a caller without the right gets the key absent, and a caller with it gets the real count.
\set ON_ERROR_STOP on
begin;
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('94c00000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.actor(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.k(n),
    'aal','aal2','session_id',pg_temp.k(n+100))::text,true)
$$;
create function pg_temp.expect(value boolean,label text) returns text language plpgsql as $$
begin
  if value is distinct from true then raise exception 'Failed: %',label; end if;
  return 'ok - '||label;
end $$;
create function pg_temp.expect_error(statement text,code text,label text) returns text language plpgsql as $$
begin
  begin execute statement;
  exception when others then
    if sqlstate=code then return 'ok - '||label; end if;
    raise;
  end;
  raise exception 'Expected %: %',code,label;
end $$;
-- The counts the given caller reads in workspace 10, and their keys.
create function pg_temp.counts(n integer) returns jsonb language plpgsql as $$
begin
  perform pg_temp.actor(n);
  return public.scene_counts(pg_temp.k(10));
end $$;
create function pg_temp.keys(n integer) returns text[] language sql as $$
  select coalesce(array_agg(k order by k),'{}') from jsonb_object_keys(pg_temp.counts(n)) k
$$;
create function pg_temp.today() returns date language sql stable as $$ select (now() at time zone 'Asia/Bangkok')::date $$;
create function pg_temp.at(days integer,hours numeric) returns timestamptz language sql stable as $$
  select (pg_temp.today()+days)::timestamp at time zone 'Asia/Bangkok'+make_interval(secs=>hours*3600)
$$;

-- 1 owner, 2 admin (later without records access), 3 plain staff (dashboard, assistant, documents), 4 meetings and
-- chat reader, 5 clinic desk, 6 clinic desk bound to site A, 7 peer owner, 13 accountant (a finance desk), 14 meetings
-- and chat reader in no live meeting, 15 site executive bound to site A and department ER.
insert into auth.users(id) select pg_temp.k(n) from unnest(array[1,2,3,4,5,6,7,13,14,15]) n;
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.k(n+100),pg_temp.k(n),now(),now() from unnest(array[1,2,3,4,5,6,7,13,14,15]) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from unnest(array[1,2,3,4,5,6,7,13,14,15]) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.k(10),'Scene test','scene-counts-test'),(pg_temp.k(11),'Scene peer','scene-counts-peer');
insert into public.memberships(org_id,user_id,role)
  select pg_temp.k(10),pg_temp.k(n),(case n when 1 then 'owner' when 2 then 'admin' when 13 then 'accountant' else 'member' end)::public.role_enum
  from unnest(array[1,2,3,4,5,6,13,14,15]) n
  union all select pg_temp.k(11),pg_temp.k(7),'owner'::public.role_enum;
insert into public.org_sites(org_id,site_code,name) values (pg_temp.k(10),'A','Site A'),(pg_temp.k(10),'B','Site B');

-- Holidays: today in workspace 10, yesterday in the peer workspace.
insert into public.hr_leave_holidays(org_id,day,name) values
  (pg_temp.k(10),pg_temp.today(),'Synthetic holiday'),(pg_temp.k(11),pg_temp.today()-1,'Peer holiday');
-- Meetings: today scheduled, today live, today cancelled, tomorrow, live since yesterday, and a live peer meeting.
insert into public.video_meetings(id,org_id,title,scheduled_start,scheduled_end,scheduled_date,status,organizer_id)
select pg_temp.k(300+n),pg_temp.k(org),'Synthetic meeting',pg_temp.at(d,10),pg_temp.at(d,11),pg_temp.today()+d,s,pg_temp.k(who)
from (values (1,10,0,'scheduled',1),(2,10,0,'live',1),(3,10,0,'cancelled',1),(4,10,1,'scheduled',1),(5,10,-1,'live',1),
  (6,11,0,'live',7)) v(n,org,d,s,who);
-- In a live meeting: admitted, connected and seen in the last 30 seconds. Users 2 (stale) and 3 (waiting) are not.
-- Users 4 and 5 are in live meeting 5; user 14 is admitted only to meeting 1, which is not live.
insert into public.video_meeting_participants(org_id,meeting_id,user_id,admission_status,peer_session_id,joined_at,last_seen_at)
select pg_temp.k(org),pg_temp.k(300+m),pg_temp.k(who),a,pg_temp.k(400+r),now()-interval '20 minutes',now()-make_interval(secs=>ago)
from (values (1,10,2,1,'admitted',5),(2,10,2,2,'admitted',300),(3,10,2,3,'waiting',5),(4,10,5,4,'admitted',5),
  (5,10,5,5,'admitted',5),(7,10,1,14,'admitted',5),(6,11,6,7,'admitted',5)) v(r,org,m,who,a,ago);
-- Chat: user 4 last read channel 1 an hour ago and channel 2 ten minutes ago. The owner opens the channels (a guard
-- checks the caller's chat access).
select pg_temp.actor(1);
insert into public.chat_channels(id,org_id,kind,name,created_by) values
  (pg_temp.k(500),pg_temp.k(10),'public','General',pg_temp.k(1)),(pg_temp.k(501),pg_temp.k(10),'private','Ops',pg_temp.k(1));
insert into public.chat_channel_members(org_id,channel_id,user_id,last_read_at) values
  (pg_temp.k(10),pg_temp.k(500),pg_temp.k(4),now()-interval '1 hour'),(pg_temp.k(10),pg_temp.k(501),pg_temp.k(4),now()-interval '10 minutes'),
  (pg_temp.k(10),pg_temp.k(500),pg_temp.k(1),now()),(pg_temp.k(10),pg_temp.k(501),pg_temp.k(1),now());
-- Unread for user 4: three in channel 1 and two in channel 2. Not unread: one read before, one deleted, one of its own.
insert into public.chat_messages(id,org_id,channel_id,author_id,body,created_at,deleted_at)
select pg_temp.k(600+n),pg_temp.k(10),pg_temp.k(c),pg_temp.k(who),'Synthetic message',now()-make_interval(mins=>ago),
  case when gone then now() end
from (values (1,500,1,30,false),(2,500,1,29,false),(3,500,1,28,false),(4,501,1,5,false),(5,501,1,4,false),
  (6,500,1,120,false),(7,500,1,20,true),(8,500,4,15,false)) v(n,c,who,ago,gone);
-- Reminders: user 4 has two today, one tomorrow and one yesterday; the owner has one today.
insert into public.chat_reminders(org_id,channel_id,message_id,user_id,remind_at)
select pg_temp.k(10),pg_temp.k(500),pg_temp.k(601),pg_temp.k(who),pg_temp.at(d,h)
from (values (4,0,1),(4,0,23),(4,1,1),(4,-1,23),(1,0,12)) v(who,d,h);
-- Clinic: three active rooms (two at site A, one at B) and an inactive one. Booked in the current hour: rooms 1 and 3.
insert into public.clinic_rooms(org_id,id,name,active,site_code) values
  (pg_temp.k(10),pg_temp.k(701),'Room 1',true,'A'),(pg_temp.k(10),pg_temp.k(702),'Room 2',true,'A'),
  (pg_temp.k(10),pg_temp.k(703),'Room 3',true,'B'),(pg_temp.k(10),pg_temp.k(704),'Room 4',false,'A');
insert into public.clinic_services(org_id,id,name,slot_minutes) values (pg_temp.k(10),pg_temp.k(710),'Synthetic visit',30);
insert into public.clients(id,org_id,name) values (pg_temp.k(720),pg_temp.k(10),'Synthetic patient');
insert into public.clinic_appointments(org_id,client_id,practitioner_id,room_id,service_id,starts_at,ends_at,status)
select pg_temp.k(10),pg_temp.k(720),pg_temp.k(who),pg_temp.k(room),pg_temp.k(710),
  date_trunc('hour',now())+make_interval(mins=>m),date_trunc('hour',now())+make_interval(mins=>m+30),s
from (values (1,701,10,'booked'),(2,702,10,'cancelled'),(3,703,20,'booked'),(5,702,70,'booked'),(13,704,10,'booked')) v(who,room,m,s);
-- AI conversations updated today: user 3's one (its other is from yesterday) and the owner's; one in the peer workspace.
insert into public.agent_conversations(org_id,user_id,title,updated_at)
select pg_temp.k(org),pg_temp.k(who),'Synthetic chat',at
from (values (10,3,now()),(10,3,pg_temp.at(0,0)-interval '1 hour'),(10,1,now()),(11,7,now())) v(org,who,at);
-- Budgets: OPD's newest year is 2027 at two sites (25 percent), ER 75 percent, LAB has no budget; 2026 is ignored.
insert into public.hospital_department_catalog(org_id,department_code,name) values
  (pg_temp.k(10),'OPD','Synthetic outpatients'),(pg_temp.k(10),'ER','Synthetic emergency'),(pg_temp.k(10),'LAB','Synthetic lab');
insert into public.department_budgets(org_id,site_code,department_code,fiscal_year,budget_satang,spent_satang) values
  (pg_temp.k(10),'A','OPD',2026,1000,900),(pg_temp.k(10),'A','OPD',2027,1000,250),(pg_temp.k(10),'B','OPD',2027,1000,250),
  (pg_temp.k(10),'A','ER',2027,2000,1500),(pg_temp.k(10),'A','LAB',2027,0,0);

select pg_temp.expect(has_function_privilege('authenticated','public.scene_counts(uuid)','execute')
  and not has_function_privilege('anon','public.scene_counts(uuid)','execute')
  and not has_function_privilege('service_role','public.scene_counts(uuid)','execute'),'only signed-in members may call it');
select pg_temp.expect((select provolatile='s' and prosecdef from pg_proc where oid='public.scene_counts(uuid)'::regprocedure),
  'a stable definer: it cannot write');

set local role authenticated;
select pg_temp.actor(1);
select public.save_custom_role(pg_temp.k(10),null,'Plain staff','Plain staff','{dashboard:access,assistant:access,documents:access}') as plain \gset
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),array[:'plain']);
select public.save_custom_role(pg_temp.k(10),null,'Meetings and chat','Meetings and chat','{meetings:access,chat:access}') as talk \gset
select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),array[:'talk']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(14),array[:'talk']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(5),array['pos_clinic_desk']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(6),array['pos_clinic_desk']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(15),array['site_exec']);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes) values
  (pg_temp.k(10),pg_temp.k(6),'pos_clinic_desk','{A}',default),(pg_temp.k(10),pg_temp.k(15),'site_exec','{A}','{ER}');
select pg_temp.actor(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id=pg_temp.k(10);
-- Security events: the role changes above wrote their own, so count from here. Three more in the last 24 hours here
-- count; one older, one in the peer workspace and one with no workspace do not. The break-glass row counts only for a
-- caller who also has records access.
select (pg_temp.counts(1)->>'security_events_24h')::int as events_before \gset
reset role;
insert into public.security_events(org_id,actor_id,event,source,created_at)
select pg_temp.k(org),pg_temp.k(1),'role_changed','role',now()-make_interval(hours=>ago)
from (values (10,1),(10,2),(10,23),(10,25),(11,1)) v(org,ago);
insert into public.security_events(org_id,event,source,created_at) values (null,'host_started','operator',now());
insert into public.security_events(org_id,actor_id,event,source,created_at)
  values (pg_temp.k(10),pg_temp.k(1),'break_glass_opened','break_glass',now()-interval '3 hours');
-- User 2 stays the workspace's admin but holds base staff's role only, so it has no records access.
delete from public.user_roles where org_id=pg_temp.k(10) and user_id=pg_temp.k(2);
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.k(10),pg_temp.k(2),'member');
set local role authenticated;

select pg_temp.expect(pg_temp.keys(3)=array['ai_conversations_today','holiday_today'],
  'plain staff gets only the holiday answer and its own AI conversations');
select pg_temp.expect(jsonb_typeof(pg_temp.counts(3)->'holiday_today')='boolean'
  and (pg_temp.counts(3)->>'holiday_today')::boolean and (pg_temp.counts(3)->>'ai_conversations_today')::int=1,
  'today is a holiday on the HR calendar (a plain yes or no), and one of its two conversations was updated today');
select pg_temp.expect(pg_temp.keys(4)=array['chat_unread','holiday_today','meeting_people','meetings_live','meetings_today','reminders_today'],
  'a meetings and chat reader gets those counts and nothing else');
select pg_temp.expect(pg_temp.counts(4)@>'{"meetings_today":2,"meetings_live":2,"meeting_people":2}',
  'meetings today leave out the cancelled one; live counts its own status; people are those admitted, connected and seen
   in the live meeting it is admitted to');
select pg_temp.expect(pg_temp.keys(14)=array['chat_unread','holiday_today','meetings_live','meetings_today','reminders_today'],
  'a meetings reader in no live meeting gets no people count, not a zero');
select pg_temp.expect(pg_temp.counts(4)@>'{"chat_unread":5,"reminders_today":2}',
  'unread are others'' undeleted messages after its last read; reminders are its own due today');
select pg_temp.expect(pg_temp.counts(5)@>'{"exam_rooms":3,"exam_rooms_booked":2}'
  and not pg_temp.counts(5) ?| array['security_events_24h','budget_use','ai_conversations_today_org','meetings_today','meeting_people'],
  'the clinic desk counts active rooms and the rooms booked this hour, and nothing it has no right to (it is in a live
   meeting, but holds no meetings right)');
select pg_temp.expect(not pg_temp.counts(6) ?| array['exam_rooms','exam_rooms_booked'],
  'a clinic desk bound to a site gets no organisation-wide room counts');
select pg_temp.expect(pg_temp.counts(13)->'budget_use'='[]'::jsonb
  and not pg_temp.counts(13) ?| array['security_events_24h','ai_conversations_today_org'],
  'an accountant with no binding reads no budget row, as budget_read gives it none; no security or organisation totals');
select pg_temp.expect(pg_temp.keys(15)=array['budget_use','holiday_today'] and pg_temp.counts(15)->'budget_use'='[75]'::jsonb,
  'a site executive bound to site A and ER reads ER''s budget use and no other department''s (not OPD''s 25 at site A),
   and nothing organisation-wide');
select pg_temp.expect(pg_temp.counts(1)@>'{"budget_use":[75,25],"meeting_people":3}'
  and (pg_temp.counts(1)->>'security_events_24h')::int=:events_before+4,
  'the owner reads the last 24 hours of security events with the break-glass row, budget use, and the people in every
   live meeting (an owner hosts them all)');
select pg_temp.expect(not pg_temp.counts(1) ? 'ai_conversations_today_org' and pg_temp.counts(1)->'ai_conversations_today'='1'::jsonb,
  'the owner gets no organisation-wide AI conversation count, only its own (one of the two updated today)');
select pg_temp.actor(2);
select pg_temp.expect(not 'records:access'=any(public.my_permissions(pg_temp.k(10))),'user 2 is an admin without records access');
select pg_temp.expect((pg_temp.counts(2)->>'security_events_24h')::int=(pg_temp.counts(1)->>'security_events_24h')::int-1
  and pg_temp.counts(2)->'budget_use'='[75,25]'::jsonb,
  'an admin without records access counts every event but the break-glass row, and still reads every budget row');
select pg_temp.expect(not pg_temp.counts(3) ?| array['security_events_24h','budget_use','chat_unread','meetings_today','exam_rooms'],
  'absent, not zero, without the right');
select pg_temp.expect(pg_temp.counts(1)::text !~* '[0-9a-f]{8}-[0-9a-f]{4}|@|synthetic|OPD|"ER"|LAB|satang',
  'no id, email, name, department code or amount anywhere in the body');
select pg_temp.actor(7);
select pg_temp.expect(public.scene_counts(pg_temp.k(11))->>'holiday_today'='false','yesterday''s holiday is not today''s');
select pg_temp.expect_error($$select public.scene_counts(pg_temp.k(10))$$,'42501','another workspace''s owner is refused');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.k(4),'aal','aal1',
  'session_id',pg_temp.k(104))::text,true);
select pg_temp.expect_error($$select public.scene_counts(pg_temp.k(10))$$,'42501','a session without its second sign-in step is refused');
reset role;
rollback;
