-- Workflow engine (docs/plans/workflow-engine-spec.md, ticket A): when one role finishes, the next role gets the
-- work, with a deadline, one alert and a clear end. Ticket B (…517) adds setup, test, publish, pause, live, metrics.
--
-- * All access is through the functions below: RLS is forced and no API role holds a grant on the five tables.
-- * The server runs every caller in a REPEATABLE READ transaction. Each write first updates workflow_cases.revision,
--   so two people finishing parallel steps collide (40001, retried by the server) instead of both missing the join.
-- * Time is a parameter (p_now) of every private engine function, and a case with is_test sends nothing, writes no
--   audit row and is invisible to callers and to the poller. A test run opens a case with private.workflow_open(…,
--   p_test => true), closes items with private.work_complete, moves the clock with private.work_alert_late(p_now,
--   p_case), and rolls its sub-transaction back, so the append-only events never need deleting.
-- * Event kinds: queued, skipped, taken, released, returned (sent back to the first role), problem, done
--   (detail.outcome; detail.goto when it sends work back), superseded (a later round replaced it), cancelled,
--   reassigned (another expense manager), late, seen (the person it was cancelled under, or taken from, knows), handed_over (from_user
--   to to_user, or to the team), undone (Done taken back), withdrawn (its follow-up work ended), restored (work that a
--   result had replaced is back). detail always holds step and round; seq is the order things happened in.
-- * A recheck item names in not_user the person who finished the step it checks; a table constraint keeps it from them.

-- ── Permission module, roles and grants ─────────────────────────────────────
-- Every module exposes the same five actions (custom roles rely on it); nothing uses workflows:delete.
insert into public.permissions(key,name_en,name_th)
select 'workflows:'||action,'Workflows · '||action,'ขั้นตอนงาน · '||label_th
from (values ('access','อ่าน'),('create','สร้าง'),('edit','แก้ไข'),('approve','อนุมัติ'),('delete','ลบ')) a(action,label_th);

insert into public.roles(key,name_en,name_th,base_role,position)
select key,name_en,name_th,'member',(select max(position) from public.roles)+n
from (values
  (1,'ward_nurse','Ward nurse','พยาบาลประจำหอผู้ป่วย'),
  (2,'ward_head','Ward head','หัวหน้าหอผู้ป่วย'),
  (3,'pharmacist','Pharmacist','เภสัชกร'),
  (4,'pharmacy_head','Pharmacy head','หัวหน้าห้องยา'),
  (5,'ipd_billing','Inpatient billing','การเงินผู้ป่วยใน'),
  (6,'cashier','Cashier','แคชเชียร์')) r(n,key,name_en,name_th);

insert into public.role_permissions(role_key,permission_key)
select r,'workflows:'||a from unnest(array['owner','admin']) r,unnest(array['access','create','edit','approve','delete']) a
union all
-- The IT and AI team edits, tests, pauses and resumes; publishing needs someone with workflows:approve.
select 'technology_ops','workflows:'||a from unnest(array['access','create','edit']) a
union all
-- The claims officer and the accounting manager receive discharge work, and a login may hold only that role.
select r,k from unnest(array['ward_nurse','ward_head','pharmacist','pharmacy_head','ipd_billing','cashier',
  'ar_claims_acct','acct_manager']) r,unnest(array['work:access','notifications:access']) k;

-- ── Notification events ─────────────────────────────────────────────────────
do $$
declare t record;
  listed constant text[]:=array['ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in',
    'approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached',
    'telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled','hr_approval_requested',
    'hr_request_changed','hr_employee_due','invitation_expiring','meeting_invited','ticket_due','inbox_assigned',
    'work_approval_requested','chat_mentioned','work_assigned','work_queued','work_late','work_cancelled','work_moved'];
begin
  for t in select * from (values ('public.notifications','notifications_event_check',true),
    ('public.notification_preferences','notification_preferences_event_check',true),
    ('public.notification_defaults','notification_defaults_event_check',true),
    -- HR events stay out of mobile push.
    ('private.mobile_push_deliveries','mobile_push_deliveries_event_check',false)) v(tbl,con,hr) loop
    execute format('alter table %s drop constraint %I',t.tbl,t.con);
    execute format('alter table %s add constraint %I check (event in (%s))',t.tbl,t.con,
      (select string_agg(quote_literal(e),',') from unnest(listed) e where t.hr or e not like 'hr\_%'));
  end loop;
end $$;

-- From 20261231098820; only the last branch changes.
create or replace function private.notification_event_permission(p_event text)
returns text language sql immutable set search_path='' as $$
 select case
  when p_event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','ticket_due') then 'tickets:access'
  when p_event in ('new_sign_in','invitation_accepted','invitation_expiring') then 'notifications:access'
  when p_event in ('approval_requested','agent_completed') then 'assistant:access'
  when p_event='ocr_completed' then 'documents:access'
  when p_event in ('chat_message','chat_mentioned') then 'chat:access'
  when p_event in ('inbox_sla_warning','inbox_sla_breached','inbox_assigned') then 'crm_inbox:access'
  when p_event='telesale_callback' then 'telesale:access'
  when p_event in ('appointment_booked','appointment_rescheduled','appointment_cancelled') then 'appointments:access'
  when p_event in ('hr_approval_requested','hr_request_changed') then 'leave:access'
  when p_event='hr_employee_due' then 'hr:access'
  when p_event='meeting_invited' then 'meetings:access'
  when p_event in ('work_approval_requested','work_assigned','work_queued','work_late','work_cancelled','work_moved') then 'work:access'
 end;
$$;
revoke all on function private.notification_event_permission(text) from public,anon,authenticated,service_role;

-- From 20261208010000; only the event list changes.
create or replace function private.notification_source_pairs()
returns table(org_id uuid, event text) language sql stable security definer set search_path = '' rows 30 as $$
  select m.org_id, e.event
  from (
    select mm.org_id, mm.user_id, mm.role from public.memberships mm
    where mm.user_id = (select auth.uid()) and mm.deactivated_at is null
      and exists (select 1 from public.user_roles u join public.role_permissions r on r.role_key = u.role_key
        where u.org_id = mm.org_id and u.user_id = mm.user_id and r.permission_key = 'notifications:access')
  ) m
  cross join unnest(array['ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in',
    'approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached',
    'telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled','hr_approval_requested',
    'hr_request_changed','hr_employee_due','invitation_expiring','meeting_invited','ticket_due','inbox_assigned',
    'work_approval_requested','chat_mentioned','work_assigned','work_queued','work_late','work_cancelled','work_moved']::text[]) e(event)
  where (e.event <> all ('{approval_requested,work_approval_requested,invitation_accepted,invitation_expiring,hr_employee_due}'::text[])
      or m.role in ('owner', 'admin'))
    and exists (select 1 from public.user_roles u join public.role_permissions r on r.role_key = u.role_key
      where u.org_id = m.org_id and u.user_id = m.user_id and r.permission_key = private.notification_event_permission(e.event));
$$;
revoke all on function private.notification_source_pairs() from public,anon,service_role;
grant execute on function private.notification_source_pairs() to authenticated;

-- ── Tables ──────────────────────────────────────────────────────────────────
create table public.workflow_definitions(
  org_id uuid not null references public.organizations(id) on delete cascade,
  key text not null check(key ~ '^[a-z][a-z0-9_]{1,39}$'),
  name_th text not null check(length(btrim(name_th)) between 1 and 120),
  name_en text not null check(length(btrim(name_en)) between 1 and 120),
  live_version_id uuid,
  paused boolean not null default false,
  paused_by uuid references auth.users(id) on delete set null,
  paused_at timestamptz,
  paused_reason text check(paused_reason in ('system_down','wrong_steps','other')),
  primary key(org_id,key)
);
create table public.workflow_versions(
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  key text not null,
  version integer not null check(version>0),
  status text not null default 'draft' check(status in ('draft','published','retired')),
  definition jsonb not null check(jsonb_typeof(definition)='object' and octet_length(definition::text)<=65536),
  editors uuid[] not null default '{}',
  updated_at timestamptz not null default now(),
  updated_by uuid references auth.users(id) on delete set null,
  tested_at timestamptz,
  tested_by uuid references auth.users(id) on delete set null,
  published_by uuid references auth.users(id) on delete set null,
  published_at timestamptz,
  foreign key(org_id,key) references public.workflow_definitions(org_id,key) on delete cascade,
  unique(org_id,key,version),
  unique(org_id,key,id),
  unique(org_id,id)
);
create unique index workflow_versions_one_draft on public.workflow_versions(org_id,key) where status='draft';
create index workflow_versions_updated_by on public.workflow_versions(updated_by);
create index workflow_versions_tested_by on public.workflow_versions(tested_by);
create index workflow_versions_published_by on public.workflow_versions(published_by);
alter table public.workflow_definitions add constraint workflow_definitions_live_version
  foreign key(org_id,key,live_version_id) references public.workflow_versions(org_id,key,id);
create index workflow_definitions_live on public.workflow_definitions(org_id,key,live_version_id);
create index workflow_definitions_paused_by on public.workflow_definitions(paused_by);

create table public.workflow_cases(
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  key text not null,
  version_id uuid not null,
  site_code text,
  -- An admission or claim number, never a name.
  reference text not null check(reference ~ '^[A-Za-z0-9][A-Za-z0-9/_-]{0,39}$'),
  facts jsonb not null default '{}' check(jsonb_typeof(facts)='object'),
  subject_type text check(subject_type in ('expense_claim')),
  subject_id uuid,
  event_key text not null check(length(event_key) between 1 and 400),
  status text not null default 'open' check(status in ('open','done','cancelled')),
  is_test boolean not null default false,
  opened_by uuid references auth.users(id) on delete set null,
  opened_at timestamptz not null default now(),
  closed_at timestamptz,
  -- Starting the same admission again is final, even if the new case is then cancelled.
  restarted boolean not null default false,
  -- Who cancelled it, and why when a person did (public.cancel_case).
  closed_by uuid references auth.users(id) on delete set null,
  cancel_reason text check(cancel_reason in ('wrong_number','patient_stays','transferred','died','other')),
  -- Every write to a case or its items updates this first; see the header.
  revision bigint not null default 0,
  check((subject_type is null)=(subject_id is null)),
  check((status='open')=(closed_at is null)),
  check(status='cancelled' or (closed_by is null and cancel_reason is null)),
  foreign key(org_id,key,version_id) references public.workflow_versions(org_id,key,id),
  foreign key(org_id,site_code) references public.org_sites(org_id,site_code),
  unique(org_id,id),
  unique(org_id,event_key)
);
create index workflow_cases_version on public.workflow_cases(org_id,key,version_id,status);
create index workflow_cases_site on public.workflow_cases(org_id,site_code);
create index workflow_cases_opened_by on public.workflow_cases(opened_by);
create index workflow_cases_closed_by on public.workflow_cases(closed_by);
create unique index workflow_cases_one_open_subject on public.workflow_cases(org_id,subject_type,subject_id)
  where status='open' and subject_id is not null;
-- One open case per admission, also when two people start it at once.
create unique index workflow_cases_one_open_reference on public.workflow_cases(org_id,key,reference,site_code) nulls not distinct
  where status='open' and subject_id is null and not is_test;
create index workflow_cases_previous on public.workflow_cases(org_id,key,reference,site_code)
  where status in ('open','done') and not restarted and subject_id is null and not is_test;

create table public.work_items(
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  case_id uuid not null,
  step_key text not null,
  round integer not null check(round>0),
  -- Reopening and changing hands keep the item and round, but invalidate the previous holding.
  attempt integer not null default 0 check(attempt>=0),
  -- Null when the work belongs to one person (only_user) instead of a role.
  role_key text,
  origin_role_key text,
  site_code text,
  only_user uuid references auth.users(id) on delete set null,
  status text not null check(status in ('queued','taken','done','skipped','cancelled','withdrawn')),
  superseded boolean not null default false,
  -- The item whose result replaced this one, so undoing that result brings it back.
  superseded_by uuid,
  assignee uuid references auth.users(id) on delete set null,
  -- Who finished it; null when the system did.
  done_by uuid references auth.users(id) on delete set null,
  -- On a recheck: who finished the step it checks, in this round.
  not_user uuid references auth.users(id) on delete set null,
  triage boolean not null default false,
  problem_reason text check(problem_reason in ('waiting_person','missing_information','system_down','wrong_queue','other')),
  outcome text,
  back_reason text check(back_reason in ('missing_information','wrong_information','missing_document','wrong_amount','other')),
  -- The item whose result sent the work here.
  back_from uuid,
  -- The case was cancelled under this person, who has not confirmed seeing it.
  tell_user uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  taken_at timestamptz,
  done_at timestamptz,
  due_at timestamptz,
  alerted_at timestamptz,
  constraint work_items_second_person check(not_user is null or (assignee is distinct from not_user and done_by is distinct from not_user)),
  foreign key(org_id,case_id) references public.workflow_cases(org_id,id) on delete cascade,
  unique(org_id,id),
  foreign key(org_id,back_from) references public.work_items(org_id,id),
  foreign key(org_id,superseded_by) references public.work_items(org_id,id)
);
-- One live row per step of a case, so a repeated advance cannot add a second one.
create unique index work_items_one_live on public.work_items(case_id,step_key) where not superseded;
create index work_items_case on public.work_items(org_id,case_id);
create index work_items_open on public.work_items(org_id,role_key) where status in ('queued','taken');
create index work_items_due on public.work_items(due_at) where status in ('queued','taken') and alerted_at is null;
create index work_items_only_user on public.work_items(only_user,status);
create index work_items_assignee on public.work_items(assignee,status);
create index work_items_done_by on public.work_items(done_by,done_at);
create index work_items_not_user on public.work_items(not_user);
create index work_items_tell_user on public.work_items(tell_user);
create index work_items_back_from on public.work_items(org_id,back_from);
create index work_items_superseded_by on public.work_items(org_id,superseded_by);

create table public.work_item_events(
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  work_item_id uuid not null,
  seq bigint generated always as identity,
  actor_id uuid references auth.users(id) on delete set null,
  -- Only where work left or reached a person without their own press: who had it (handed_over, withdrawn), and who has it now (handed_over, reversed; null: the team).
  from_user uuid references auth.users(id) on delete set null,
  to_user uuid references auth.users(id) on delete set null,
  kind text not null check(kind in ('queued','skipped','taken','released','returned','problem','done','superseded','cancelled','reassigned','late','seen',
    'handed_over','undone','reversed','withdrawn','restored')),
  from_status text,
  to_status text,
  detail jsonb not null default '{}' check(jsonb_typeof(detail)='object'),
  at timestamptz not null default now(),
  -- No cascade: an item with history cannot be deleted on its own.
  foreign key(org_id,work_item_id) references public.work_items(org_id,id)
);
create index work_item_events_item on public.work_item_events(org_id,work_item_id,at);
create index work_item_events_actor on public.work_item_events(actor_id);
create index work_item_events_from_user on public.work_item_events(from_user);
create index work_item_events_to_user on public.work_item_events(to_user);

-- The work an alert is about, so the alert is read when the work is gone. An opaque id: the text and the link say nothing.
alter table public.notifications add column work_item_id uuid,
  add foreign key(org_id,work_item_id) references public.work_items(org_id,id) on delete cascade;
create index notifications_work_item on public.notifications(org_id,work_item_id);
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('notifications','work_item_id','internal','unverified',true);
-- Body as in 20261202071000; only the work item is new.
drop function private.notification_emit(uuid,uuid,uuid,text,text,text,uuid,uuid,text);
create function private.notification_emit(p_org uuid,p_recipient uuid,p_actor uuid,p_event text,p_message text,p_link text,
 p_ticket uuid default null,p_invitation uuid default null,p_source text default null,p_work_item uuid default null)
returns void language plpgsql security definer set search_path='' as $$
declare source uuid:=gen_random_uuid();
begin
 if not private.mobile_push_allowed(p_org,p_recipient,p_event) then return; end if;
 if private.notification_choice(p_org,p_recipient,p_event,'in_app') then
  insert into public.notifications(id,org_id,recipient_id,actor_id,event,message,link,ticket_notification_id,invitation_id,work_item_id)
  values(source,p_org,p_recipient,p_actor,p_event,left(btrim(p_message),500),p_link,p_ticket,p_invitation,p_work_item);
 end if;
 if p_event not like 'hr\_%' and p_event<>'new_sign_in' and private.notification_choice(p_org,p_recipient,p_event,'email') then
  insert into private.notification_email_deliveries(id,org_id,recipient_id,event,source_key)
  values(source,p_org,p_recipient,p_event,coalesce(p_source,source::text)) on conflict do nothing;
 end if;
 if p_event not like 'hr\_%' and private.notification_choice(p_org,p_recipient,p_event,'push') then
  insert into private.mobile_push_deliveries(device_id,event,source_key)
  select d.id,p_event,coalesce(p_source,source::text) from private.mobile_push_devices d
  where d.org_id=p_org and d.user_id=p_recipient and d.suspended_at is null on conflict do nothing;
 end if;
end $$;
revoke all on function private.notification_emit(uuid,uuid,uuid,text,text,text,uuid,uuid,text,uuid) from public,anon,authenticated,service_role;

-- Append-only for every role, the owner of the table included. The only exceptions are the table's own foreign keys:
-- removing the whole workspace, and clearing a person when that account is erased (as public.security_events does).
create function private.guard_work_item_events() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if tg_op='DELETE' and not exists(select 1 from public.organizations where id=old.org_id) then return old; end if;
  if tg_op='UPDATE' and (to_jsonb(new)-array['actor_id','from_user','to_user'])=(to_jsonb(old)-array['actor_id','from_user','to_user'])
    and not exists(select 1 from (values (old.actor_id,new.actor_id),(old.from_user,new.from_user),(old.to_user,new.to_user)) p(was,is_now)
      where is_now is distinct from was and (is_now is not null or exists(select 1 from auth.users where id=was))) then return new; end if;
  raise exception 'Work history is append-only' using errcode='42501';
end $$;
revoke all on function private.guard_work_item_events() from public,anon,authenticated,service_role;
create trigger guard_work_item_events before update or delete on public.work_item_events
  for each row execute function private.guard_work_item_events();
create trigger guard_work_item_events_truncate before truncate on public.work_item_events
  for each statement execute function private.guard_work_item_events();

-- Taken, finished, replaced or cancelled: the item's alerts are read for everyone who got them, in the same transaction. Back
-- in a queue, a late alert still holds, and private.work_notify then tells whoever can take it now. "Passed on" is for the person
-- it was taken from: it stays until they confirm it, get the work again, or the work is gone. A trigger, because a person who does
-- the work may not edit other people's notifications (private.guard_module_action).
create function private.work_alerts_read() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  update public.notifications set read_at=now() where org_id=new.org_id and work_item_id=new.work_item_id and read_at is null
    and case when new.kind='seen' then recipient_id=new.actor_id
      when event='work_moved' then new.kind in ('cancelled','superseded','withdrawn') or recipient_id=case new.kind when 'taken' then new.actor_id else new.to_user end
      else new.to_status<>'queued' or event='work_queued' end;
  return null;
end $$;
revoke all on function private.work_alerts_read() from public,anon,authenticated,service_role;
create trigger work_alerts_read after insert on public.work_item_events
  for each row when(new.kind not in ('queued','skipped','late')) execute function private.work_alerts_read();

-- "Mark all read": the caller's own notices up to the newest one on the screen, within the limits of public.read_ai_inbox (…509).
create function public.read_all_ai_inbox(p_org_id uuid,p_until timestamptz,p_assistant_only boolean) returns void
language plpgsql security invoker set search_path='' as $$
begin
 perform private.require_ai_inbox(p_org_id);
 update public.notifications set read_at=now()
 where org_id=p_org_id and recipient_id=auth.uid() and read_at is null and created_at<=p_until
   and ((p_assistant_only is false and private.ai_inbox_erp(p_org_id))
        or (event='agent_completed' and (link='/reminders' or ai_routine_id is not null)));
end $$;
revoke all on function public.read_all_ai_inbox(uuid,timestamptz,boolean) from public,anon,service_role;
grant execute on function public.read_all_ai_inbox(uuid,timestamptz,boolean) to authenticated;

do $$ declare t text; begin
  foreach t in array array['workflow_definitions','workflow_versions','workflow_cases','work_items','work_item_events'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('create policy server_only on public.%I as restrictive for all using(false) with check(false)',t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated
      using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated
      using(org_id is null or org_id<>all((select private.sso_blocked_org_ids())::uuid[]))
      with check(org_id is null or org_id<>all((select private.sso_blocked_org_ids())::uuid[]))',t);
    insert into public.rls_table_registry values(t);
    insert into private.guardrail_table_rules values('public',t,'server_only','{}','{}','Workflow engine rows; access only through definer functions');
  end loop;
end $$;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select table_name,column_name,case when column_name in ('paused_by','editors','tested_by','published_by','reference','facts',
    'subject_id','event_key','opened_by','closed_by','cancel_reason','only_user','assignee','done_by','not_user','tell_user','actor_id','from_user','to_user','updated_by','detail') then 'personal' else 'internal' end,'unverified',true
from information_schema.columns where table_schema='public'
  and table_name in ('workflow_definitions','workflow_versions','workflow_cases','work_items','work_item_events');

-- ── Built-in workflows ──────────────────────────────────────────────────────
-- The source of the locked steps. An organisation gets its own rows on first use (private.workflow_ensure):
-- expense_approval live, because it only mirrors the existing rule; anything else as a draft to test and publish.
-- Minutes are the starting assumptions of docs/plans/hospital-claim-loop.md; record_reply has no figure there
-- ("per insurer"), so it starts at 120.
create function private.workflow_templates()
returns table(key text,name_th text,name_en text,definition jsonb) language sql immutable set search_path='' as $$
  values ('expense_approval','อนุมัติค่าใช้จ่าย','Expense approval','{"trigger":"expense_submitted","facts":[],"steps":[
    {"key":"review","block":"task","name_th":"ตรวจและอนุมัติค่าใช้จ่าย","name_en":"Review the expense","role":null,"assignee":"expense_manager",
     "after":[],"when":null,"minutes":480,"escalate_role":"admin","place":"obserp",
     "outcomes":[{"key":"approved","name_th":"อนุมัติ","name_en":"Approved"},{"key":"rejected","name_th":"ส่งคืน","name_en":"Returned"}],
     "max_rounds":null,"locked":true,"skill":null}]}'::jsonb),
  ('discharge','เตรียมผู้ป่วยกลับบ้าน','Discharge','{"trigger":"manual",
   "facts":[{"key":"insured","name_th":"มีประกัน","name_en":"Insured"}],"steps":[
    {"key":"summary","block":"task","name_th":"ลงนามสรุปการรักษา","name_en":"Sign the summary","role":"practitioner","assignee":null,
     "after":[],"when":null,"minutes":60,"escalate_role":"ward_head","place":"his",
     "outcomes":[{"key":"done","name_th":"เสร็จแล้ว","name_en":"Done"}],"max_rounds":null,"locked":false,"skill":null},
    {"key":"medicine","block":"task","name_th":"เตรียมยากลับบ้าน","name_en":"Prepare take-home medicine","role":"pharmacist","assignee":null,
     "after":[],"when":null,"minutes":30,"escalate_role":"pharmacy_head","place":"his",
     "outcomes":[{"key":"done","name_th":"เสร็จแล้ว","name_en":"Done"}],"max_rounds":null,"locked":false,"skill":null},
    {"key":"bill","block":"task","name_th":"ปิดบิล","name_en":"Close the bill","role":"ipd_billing","assignee":null,
     "after":["medicine"],"when":null,"minutes":20,"escalate_role":"acct_manager","place":"his",
     "outcomes":[{"key":"done","name_th":"เสร็จแล้ว","name_en":"Done"}],"max_rounds":null,"locked":false,"skill":null},
    {"key":"teach","block":"task","name_th":"สอนการดูแลที่บ้าน","name_en":"Teach home care","role":"ward_nurse","assignee":null,
     "after":["medicine"],"when":null,"minutes":20,"escalate_role":"ward_head","place":"obserp",
     "outcomes":[{"key":"done","name_th":"เสร็จแล้ว","name_en":"Done"}],"max_rounds":null,"locked":false,"skill":null},
    {"key":"check_pack","block":"task","name_th":"ตรวจชุดเอกสารเคลม","name_en":"Check the claim pack","role":"ar_claims_acct","assignee":null,
     "after":["summary","bill"],"when":{"fact":"insured","is":true},"minutes":15,"escalate_role":"acct_manager","place":"obserp",
     "outcomes":[{"key":"done","name_th":"เอกสารครบ","name_en":"Pack complete"}],"max_rounds":3,"locked":true,"skill":null},
    {"key":"send","block":"task","name_th":"ส่งให้บริษัทประกัน","name_en":"Send to the insurer","role":"ar_claims_acct","assignee":null,
     "after":["check_pack"],"when":{"fact":"insured","is":true},"minutes":10,"escalate_role":"acct_manager","place":"obserp",
     "outcomes":[{"key":"done","name_th":"ส่งแล้ว","name_en":"Sent"}],"max_rounds":3,"locked":false,"skill":null},
    {"key":"record_reply","block":"task","name_th":"บันทึกคำตอบบริษัทประกัน","name_en":"Record the insurer reply","role":"ar_claims_acct","assignee":null,
     "after":["send"],"when":{"fact":"insured","is":true},"minutes":120,"escalate_role":"acct_manager","place":"obserp",
     "outcomes":[{"key":"accept","name_th":"รับตามผล","name_en":"Accept"},{"key":"patient_pays","name_th":"ผู้ป่วยจ่ายเอง","name_en":"Patient pays"},
      {"key":"more_info","name_th":"ขอข้อมูลเพิ่ม","name_en":"More information needed","goto":"check_pack"}],"max_rounds":3,"locked":true,"skill":null},
    {"key":"collect","block":"task","name_th":"เก็บเงินส่วนผู้ป่วย","name_en":"Collect the patient share","role":"cashier","assignee":null,
     "after":["bill","record_reply"],"when":null,"minutes":10,"escalate_role":"acct_manager","place":"his",
     "outcomes":[{"key":"done","name_th":"เสร็จแล้ว","name_en":"Done"}],"max_rounds":null,"locked":true,"skill":null},
    {"key":"release","block":"task","name_th":"ให้ผู้ป่วยกลับบ้าน","name_en":"Release the patient","role":"ward_nurse","assignee":null,
     "after":["collect","teach"],"when":null,"minutes":10,"escalate_role":"ward_head","place":"obserp",
     "outcomes":[{"key":"done","name_th":"กลับบ้านแล้ว","name_en":"Released"}],"max_rounds":null,"locked":true,"skill":null}]}'::jsonb)
$$;

create function private.workflow_ensure(p_org uuid) returns void
language plpgsql security definer set search_path='' as $$
declare t record; v uuid;
begin
  for t in select * from private.workflow_templates() x
    where not exists(select 1 from public.workflow_definitions d where d.org_id=p_org and d.key=x.key) loop
    insert into public.workflow_definitions(org_id,key,name_th,name_en) values(p_org,t.key,t.name_th,t.name_en) on conflict do nothing;
    continue when not found;
    if t.key='expense_approval' then
      insert into public.workflow_versions(org_id,key,version,status,definition,published_at)
        values(p_org,t.key,1,'published',t.definition,now()) returning id into v;
      update public.workflow_definitions set live_version_id=v where org_id=p_org and key=t.key;
    else
      insert into public.workflow_versions(org_id,key,version,definition) values(p_org,t.key,1,t.definition);
    end if;
  end loop;
end $$;

-- ── Who may do what ─────────────────────────────────────────────────────────
-- The helpers asked once per item or person are plpgsql, which keeps their query plans: Postgres 16 plans a nested sql function again on
-- every call, and that made every list five times slower.
-- The site rule of private.erp_scope_allows for any person, not only the caller: notifications, triage and alerts ask
-- about others. A pending (inactive) binding grants nothing, as there.
create function private.work_member(p_org uuid,p_user uuid) returns boolean
language plpgsql stable security definer set search_path='' as $$
begin
  return exists(select 1 from public.memberships where org_id=p_org and user_id=p_user and deactivated_at is null)
    and exists(select 1 from public.user_roles u join public.role_permissions p on p.role_key=u.role_key and p.permission_key='work:access'
      where u.org_id=p_org and u.user_id=p_user);
end $$;
create function private.work_role_at(p_org uuid,p_user uuid,p_role text,p_site text) returns boolean
language plpgsql stable security definer set search_path='' as $$
begin
  return private.work_member(p_org,p_user) and exists(
    select 1 from public.user_roles u
    left join public.staff_role_bindings b using(org_id,user_id,role_key)
    join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=p_org)
    where u.org_id=p_org and u.user_id=p_user and u.role_key=p_role and (b.role_key is null or b.active)
      and (p_site is null or p_site=any(b.site_codes) or (b.role_key is null and exists(
        select 1 from public.user_roles o left join public.staff_role_bindings ob using(org_id,user_id,role_key)
        where o.org_id=p_org and o.user_id=p_user and o.role_key in ('owner','admin') and ob.role_key is null))));
end $$;
create function private.work_admin_at(p_org uuid,p_user uuid,p_site text) returns boolean
language plpgsql stable security definer set search_path='' as $$
begin
  return private.work_role_at(p_org,p_user,'owner',p_site) or private.work_role_at(p_org,p_user,'admin',p_site);
end $$;
-- Everyone holding one of the roles at the site, or the one named person; never p_not, whose own work a recheck would be.
create function private.work_people(p_org uuid,p_roles text[],p_site text,p_only uuid default null,p_not uuid default null) returns setof uuid
language plpgsql stable security definer set search_path='' as $$
begin
  return query select distinct u.user_id from public.user_roles u
  where u.org_id=p_org and u.user_id is distinct from p_not and case when p_only is not null then u.user_id=p_only and private.work_member(p_org,u.user_id)
    else u.role_key=any(p_roles) and private.work_role_at(p_org,u.user_id,u.role_key,p_site) end;
end $$;
create function private.workflow_step(p_case uuid,p_step text) returns jsonb
language plpgsql stable security definer set search_path='' as $$
begin
  return (select s from public.workflow_cases c join public.workflow_versions v on v.org_id=c.org_id and v.id=c.version_id,
    jsonb_array_elements(v.definition->'steps') s where c.id=p_case and s->>'key'=p_step);
end $$;
-- Whether a case with these answers needs a step: its condition holds, and a recheck also needs the step it checks.
create function private.workflow_runs(p_steps jsonb,p_step jsonb,p_facts jsonb) returns boolean
language sql immutable set search_path='' as $$
  select coalesce((p_step->'when'='null' or p_facts->(p_step->'when'->>'fact')=p_step->'when'->'is') and (not p_step ? 'recheck_of'
    or exists(select 1 from jsonb_array_elements(p_steps) c where c->>'key'=p_step->>'recheck_of'
      and (c->'when'='null' or p_facts->(c->'when'->>'fact')=c->'when'->'is'))),false)
$$;
-- Who supervises a step: its escalate_role at the site, or owners and admins when nobody holds it.
create function private.work_supervisors(w public.work_items) returns setof uuid
language plpgsql stable security definer set search_path='' as $$
begin
  return query select private.work_people(w.org_id,array[private.workflow_step(w.case_id,w.step_key)->>'escalate_role'],w.site_code);
  if not found then return query select private.work_people(w.org_id,array['owner','admin'],w.site_code); end if;
end $$;
-- The step's supervising role at the site, when it is a role of the staff and not owner or admin.
create function private.work_head(w public.work_items,p_user uuid) returns boolean
language plpgsql stable security definer set search_path='' as $$
begin
  return (select coalesce(h.role not in ('owner','admin') and private.work_role_at(w.org_id,p_user,h.role,w.site_code),false)
  from (select private.workflow_step(w.case_id,w.step_key)->>'escalate_role' as role) h);
end $$;
-- A role's work that came to this owner or admin: nobody there can do it, it was moved to them, or it is late and the step
-- has no supervisor at the site. They see no other case number and do no other step (unless they hold its role).
create function private.work_escalated(w public.work_items,p_user uuid) returns boolean
language plpgsql stable security definer set search_path='' as $$
begin
  -- Only live work can acquire late access. Completed work keeps its original decision time.
  if w.role_key is null or not (w.triage or w.role_key in ('owner','admin') or
      coalesce(w.due_at<=case when w.status in ('queued','taken') then now() else w.done_at end,false))
      or not private.work_admin_at(w.org_id,p_user,w.site_code) then return false; end if;
  return w.triage or w.role_key in ('owner','admin') or not exists(select 1 from private.work_supervisors(w) s where private.work_head(w,s));
end $$;
-- Holds the place the item waits for. One person's work is never anyone else's.
create function private.work_eligible(w public.work_items,p_user uuid) returns boolean
language plpgsql stable security definer set search_path='' as $$
begin
  return case when w.only_user is not null then w.only_user=p_user and private.work_member(w.org_id,p_user)
    else private.work_role_at(w.org_id,p_user,w.role_key,w.site_code) or private.work_escalated(w,p_user) end;
end $$;
-- May act on it: eligible, and not the person whose own work it would recheck.
create function private.work_can_act(w public.work_items,p_user uuid) returns boolean
language plpgsql stable security definer set search_path='' as $$
begin
  return p_user is distinct from w.not_user and private.work_eligible(w,p_user);
end $$;
-- May only read it: open work in triage (owners and admins), and open late work (the step's supervisor). Decided on
-- every read from the step and the caller's present roles, so it ends with the role, the site or the work.
create function private.work_can_watch(w public.work_items,p_user uuid) returns boolean
language plpgsql stable security definer set search_path='' as $$
begin
  return w.status in ('queued','taken') and ((w.triage and private.work_admin_at(w.org_id,p_user,w.site_code))
    or (w.due_at<=now() and p_user in (select private.work_supervisors(w))));
end $$;
-- May pass a role's work on: whoever supervises the step at the site, and owners and admins there. Whether it is still open is for the caller.
create function private.work_can_pass(w public.work_items,p_user uuid) returns boolean
language plpgsql stable security definer set search_path='' as $$
begin
  return w.role_key is not null and (private.work_admin_at(w.org_id,p_user,w.site_code) or private.work_head(w,p_user));
end $$;
-- Who could do it: the role it waits for, or the step's own role when it was moved to a supervisor; owners and admins in triage. Never not_user.
create function private.work_candidates(w public.work_items) returns setof uuid
language sql stable security definer set search_path='' as $$
  select private.work_people(w.org_id,array[w.role_key,w.origin_role_key]||case when w.triage then array['owner','admin'] end,w.site_code,w.only_user,w.not_user)
$$;
-- May take back somebody's Done: whoever supervises the step at the site (owners and admins where nobody does), and an owner or admin the step
-- had come to. Never not_user, whose own work it rechecks.
create function private.work_can_reverse(w public.work_items,p_user uuid) returns boolean
language plpgsql stable security definer set search_path='' as $$
begin
  return p_user is distinct from w.not_user and (private.work_head(w,p_user) or (private.work_admin_at(w.org_id,p_user,w.site_code)
    and (private.work_eligible(w,p_user) or p_user in (select private.work_supervisors(w)))));
end $$;
-- Their own Done only when nobody else could.
create function private.work_reverses_own(w public.work_items,p_user uuid) returns boolean
language plpgsql stable security definer set search_path='' as $$
begin
  return w.done_by is not distinct from p_user and exists(select 1 from private.work_people(w.org_id,
    array[private.workflow_step(w.case_id,w.step_key)->>'escalate_role','owner','admin'],w.site_code,null,w.not_user) o where o<>p_user and private.work_can_reverse(w,o));
end $$;
-- All open work, sorted into kinds the rules above cannot tell apart, with one item of each to ask them about: a list that asked about
-- every open item of a hospital took seconds. Whatever else a rule ever reads must be grouped here too.
create function private.work_kinds(p_org uuid) returns table(one public.work_items,ids uuid[])
language sql stable security definer rows 100 set search_path='' as $$
  select i,k.ids from (select array_agg(o.id) as ids from public.work_items o join public.workflow_cases c on c.id=o.case_id and not c.is_test
      where o.org_id=p_org and o.status in ('queued','taken')
      group by c.version_id,o.step_key,o.role_key,o.site_code,o.only_user,o.not_user,o.status,o.triage,o.due_at<=now()) k
    join public.work_items i on i.id=k.ids[1]
$$;

-- ── Engine: no permission checks, the clock is a parameter ──────────────────
create function private.work_event(w public.work_items,p_actor uuid,p_kind text,p_from text,p_now timestamptz,p_detail jsonb default '{}',
  p_from_user uuid default null,p_to_user uuid default null)
returns void language plpgsql security definer set search_path='' as $$
begin
  insert into public.work_item_events(org_id,work_item_id,actor_id,from_user,to_user,kind,from_status,to_status,detail,at)
    values(w.org_id,w.id,p_actor,p_from_user,p_to_user,p_kind,p_from,w.status,jsonb_build_object('step',w.step_key,'round',w.round)||p_detail,p_now);
  -- Keep handover and correction details in the work history, outside the broader activity log.
  if p_kind not in ('queued','skipped','superseded','withdrawn','restored') and not (select is_test from public.workflow_cases where id=w.case_id) then
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(w.org_id,p_actor,'work_item',w.id,p_kind,'Work item '||p_kind,jsonb_build_object('case_id',w.case_id,'step',w.step_key,'round',w.round)
        ||case when p_kind in ('done','undone','reversed') then '{}'::jsonb else p_detail-'not_done' end);
  end if;
end $$;

-- p_skip: whoever just let go of it knows.
create function private.work_notify(w public.work_items,p_actor uuid,p_skip uuid default null) returns void
language plpgsql security definer set search_path='' as $$
declare person uuid;
begin
  if exists(select 1 from public.workflow_cases where id=w.case_id and (is_test
    -- The claim already told its manager (hr_approval_requested).
    or (subject_type='expense_claim' and not w.triage and w.only_user is not null))) then return; end if;
  for person in select private.work_people(w.org_id,case when w.triage then array['owner','admin'] else array[w.role_key] end,
      w.site_code,case when w.triage then null else w.only_user end,w.not_user) loop
    continue when person=p_skip;
    perform private.notification_emit(w.org_id,person,p_actor,'work_queued','You have new work. / คุณมีงานใหม่','/my-work',p_work_item=>w.id);
  end loop;
end $$;

-- (Re)queues a live item: recomputes triage, records why and tells whoever can act now.
create function private.work_requeue(w public.work_items,p_actor uuid,p_kind text,p_now timestamptz,p_detail jsonb default '{}')
returns void language plpgsql security definer set search_path='' as $$
declare n public.work_items;
begin
  update public.work_items i set status='queued',assignee=null,taken_at=null,role_key=w.role_key,only_user=w.only_user,
    attempt=i.attempt+case when p_kind in ('undone','reversed') then 0 else 1 end,
    problem_reason=w.problem_reason,
    triage=not exists(select 1 from private.work_people(w.org_id,array[w.role_key],w.site_code,w.only_user,w.not_user))
    where i.id=w.id returning i.* into n;
  perform private.work_event(n,p_actor,p_kind,w.status,p_now,p_detail,case when p_kind='handed_over' then w.assignee end);
  perform private.work_notify(n,p_actor,w.assignee);
end $$;

-- The assigned manager of a claim, as public.transition_expense_claim finds them.
create function private.workflow_expense_manager(p_claim uuid) returns uuid
language sql stable security definer set search_path='' as $$
  select a.manager_id from public.expense_claims c join public.hr_leave_allowances a on a.org_id=c.org_id and a.employee_id=c.employee
    and a.year=extract(year from coalesce(c.submitted_at,now()) at time zone 'Asia/Bangkok')
  where c.id=p_claim
$$;

create function private.workflow_advance(p_case uuid,p_actor uuid,p_now timestamptz) returns void
language plpgsql security definer set search_path='' as $$
declare c public.workflow_cases; steps jsonb; s jsonb; w public.work_items; n public.work_items; changed boolean;
begin
  select * into c from public.workflow_cases where id=p_case;
  if c.status<>'open' then return; end if;
  select v.definition->'steps' into steps from public.workflow_versions v where v.org_id=c.org_id and v.id=c.version_id;
  loop
    changed:=false;
    for s in select value from jsonb_array_elements(steps) loop
      continue when exists(select 1 from public.work_items i where i.case_id=p_case and i.step_key=s->>'key' and not i.superseded);
      w:=null;
      w.org_id:=c.org_id; w.case_id:=p_case; w.step_key:=s->>'key'; w.site_code:=c.site_code;
      select count(*)+1 into w.round from public.work_items i where i.case_id=p_case and i.step_key=w.step_key and i.status<>'withdrawn';
      if not private.workflow_runs(steps,s,c.facts) then
        w.status:='skipped';
      elsif exists(select 1 from jsonb_array_elements_text(case when jsonb_typeof(s->'after')='array' then s->'after' else '[]' end) a(key)
        where not exists(select 1 from public.work_items i where i.case_id=p_case and i.step_key=a.key
          and not i.superseded and i.status in ('done','skipped'))) then
        continue;
      elsif s->>'block'='notify' then
        w.status:='done'; w.role_key:=s->>'role';
      else
        w.status:='queued'; w.origin_role_key:=s->>'role';
        w.due_at:=p_now+make_interval(mins=>(s->>'minutes')::integer);
        if s->>'assignee'='expense_manager' then
          w.only_user:=private.workflow_expense_manager(c.subject_id);
        else
          w.role_key:=case when w.round>(s->>'max_rounds')::integer then coalesce(s->>'escalate_role','admin') else s->>'role' end;
        end if;
        if s ? 'recheck_of' then
          select i.done_by into w.not_user from public.work_items i where i.case_id=p_case and i.step_key=s->>'recheck_of' and not i.superseded;
        end if;
        w.triage:=not exists(select 1 from private.work_people(w.org_id,array[w.role_key],w.site_code,w.only_user,w.not_user));
      end if;
      insert into public.work_items(org_id,case_id,step_key,round,role_key,origin_role_key,site_code,only_user,not_user,status,triage,created_at,done_at,due_at)
        values(w.org_id,w.case_id,w.step_key,w.round,w.role_key,w.origin_role_key,w.site_code,w.only_user,w.not_user,w.status,coalesce(w.triage,false),p_now,
          case when w.status<>'queued' then p_now end,w.due_at)
        returning * into n;
      perform private.work_event(n,p_actor,n.status,null,p_now);
      if n.status<>'skipped' then perform private.work_notify(n,p_actor); end if;
      changed:=true;
    end loop;
    exit when not changed;
  end loop;
  if not exists(select 1 from jsonb_array_elements(steps) x where not exists(select 1 from public.work_items i
      where i.case_id=p_case and i.step_key=x->>'key' and not i.superseded and i.status in ('done','skipped'))) then
    update public.workflow_cases set status='done',closed_at=p_now where id=p_case;
    if not c.is_test then
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(c.org_id,p_actor,'workflow_case',p_case,'done','Workflow case finished');
    end if;
  end if;
end $$;

-- Opens a case of one version. Null when this event already opened one, or the admission or claim has one open. A row
-- another session has just written gives 40001 under REPEATABLE READ, and the server's retry then finds that case.
create function private.workflow_open(p_org uuid,p_version uuid,p_site text,p_reference text,p_facts jsonb,p_event_key text,
  p_actor uuid,p_now timestamptz,p_subject_type text default null,p_subject_id uuid default null,p_test boolean default false) returns uuid
language plpgsql security definer set search_path='' as $$
declare result uuid; previous uuid;
begin
  -- Lock before claiming the reference. A concurrent release can still look open until the lock is acquired.
  if not p_test and p_subject_id is null then
    select c.id into previous from public.workflow_cases c join public.workflow_versions v on v.org_id=c.org_id and v.key=c.key
      where c.org_id=p_org and v.id=p_version and c.reference=p_reference and c.site_code is not distinct from p_site
        and c.status in ('open','done') and not c.restarted and c.subject_id is null and not c.is_test for update of c;
  end if;
  insert into public.workflow_cases(org_id,key,version_id,site_code,reference,facts,subject_type,subject_id,event_key,is_test,opened_by,opened_at)
    select p_org,v.key,v.id,p_site,p_reference,p_facts,p_subject_type,p_subject_id,p_event_key,p_test,p_actor,p_now
    from public.workflow_versions v where v.org_id=p_org and v.id=p_version
    on conflict do nothing returning id into result;
  if result is null then return null; end if;
  if previous is not null then update public.workflow_cases set restarted=true,revision=revision+1 where id=previous; end if;
  if not p_test then
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(p_org,p_actor,'workflow_case',result,'created','Workflow case started');
  end if;
  perform private.workflow_advance(result,p_actor,p_now);
  return result;
end $$;

-- Only a current holder can confirm an individual HIS check. A bulk or unconfirmed return leaves work to verify.
create function private.work_needs_settlement(w public.work_items) returns boolean
language sql stable security definer set search_path='' as $$
  select case when w.attempt>0 and w.step_key in ('collect','send') then coalesce((
    select e.detail->>'reason'='to_correct' from public.work_item_events e where e.org_id=w.org_id and e.work_item_id=w.id
      and e.kind in ('done','undone','reversed') order by e.seq desc limit 1),false)
    or (w.status='queued' and coalesce((
      select e.kind in ('handed_over','problem','returned') or (e.kind='released' and not e.detail @> '{"not_done":true}')
        from public.work_item_events e where e.org_id=w.org_id and e.work_item_id=w.id and e.from_status='taken'
          and e.kind not in ('late','seen') order by e.seq desc limit 1),false)) else false end
$$;

-- Closes a queued or taken item with one of its step's outcomes, then moves the case on.
create function private.work_complete(p_item uuid,p_outcome text,p_actor uuid,p_now timestamptz,p_reason text default null) returns void
language plpgsql security definer set search_path='' as $$
declare w public.work_items; o public.work_items; target text; was text;
begin
  select status into was from public.work_items where id=p_item and status in ('queued','taken');
  if not found then return; end if;
  update public.work_items set status='done',outcome=p_outcome,back_reason=p_reason,done_at=p_now,done_by=p_actor,assignee=coalesce(assignee,p_actor) where id=p_item returning * into w;
  select x->>'goto' into target from jsonb_array_elements(private.workflow_step(w.case_id,w.step_key)->'outcomes') x where x->>'key'=p_outcome;
  perform private.work_event(w,p_actor,'done',was,p_now,jsonb_strip_nulls(jsonb_build_object('outcome',p_outcome,'goto',target,'reason',p_reason)));
  if target is not null then
    if exists(select 1 from public.work_items i where i.case_id=w.case_id and i.step_key='release' and i.status='done' and not i.superseded) then
      raise exception 'patient_released' using errcode='55000';
    end if;
    for o in with recursive steps as (
        select s from public.workflow_cases c join public.workflow_versions v on v.org_id=c.org_id and v.id=c.version_id,
          jsonb_array_elements(v.definition->'steps') s where c.id=w.case_id
      ), down(key) as (select target union select s->>'key' from steps join down on s->'after' ? down.key)
      select i.* from public.work_items i join down on down.key=i.step_key where i.case_id=w.case_id and not i.superseded loop
      -- A send-back is not a supervisor's confirmation of a real-world reversal.
      if o.step_key in ('collect','send') and (o.status='taken' or private.work_needs_settlement(o) or
        (o.status='done' and not (o.step_key='send' and w.step_key='record_reply' and p_outcome='more_info' and target='check_pack'
          and exists(select 1 from public.workflow_cases where id=w.case_id and key='discharge')))) then
        raise exception 'settle_later_work' using errcode='55000';
      end if;
      was:=o.status;
      update public.work_items set superseded=true,superseded_by=w.id,status=case when status in ('queued','taken') then 'cancelled' else status end
        where id=o.id returning * into o;
      perform private.work_event(o,p_actor,'superseded',was,p_now);
    end loop;
  end if;
  perform private.workflow_advance(w.case_id,p_actor,p_now);
  update public.work_items set back_from=w.id where case_id=w.case_id and step_key=target and not superseded;
end $$;

create function private.workflow_cancel(p_case uuid,p_actor uuid,p_now timestamptz,p_reason text default null) returns void
language plpgsql security definer set search_path='' as $$
declare w public.work_items; was text;
begin
  for w in select * from public.work_items where case_id=p_case and status in ('queued','taken') loop
    was:=w.status;
    update public.work_items set status='cancelled' where id=w.id returning * into w;
    perform private.work_event(w,p_actor,'cancelled',was,p_now);
  end loop;
  update public.workflow_cases set status='cancelled',closed_at=p_now,closed_by=p_actor,cancel_reason=p_reason where id=p_case and status='open';
  -- Who and when; never why, because the activity log has many readers.
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    select org_id,p_actor,'workflow_case',id,'cancelled','Workflow case cancelled' from public.workflow_cases where id=p_case;
end $$;

-- One alert per late item, to the step's supervisors. p_case limits it to one (test) case.
create function private.work_alert_late(p_now timestamptz,p_case uuid default null) returns integer
language plpgsql security definer set search_path='' as $$
declare w public.work_items; person uuid; n integer:=0;
begin
  for w in select i.* from public.work_items i join public.workflow_cases c on c.id=i.case_id
    join public.workflow_versions v on v.org_id=c.org_id and v.id=c.version_id
    join public.workflow_definitions d on d.org_id=v.org_id and d.key=v.key
    where i.status in ('queued','taken') and i.alerted_at is null and i.due_at<=p_now
      and case when p_case is null then not c.is_test and not d.paused else c.id=p_case end
    order by i.due_at limit 500 for update of i skip locked loop
    update public.work_items set alerted_at=p_now where id=w.id;
    perform private.work_event(w,null,'late',w.status,p_now);
    if p_case is null then
      for person in select private.work_supervisors(w) loop
        perform private.notification_emit(w.org_id,person,null,'work_late','Work is late. / มีงานเกินเวลา','/my-work',p_work_item=>w.id);
      end loop;
    end if;
    n:=n+1;
  end loop;
  return n;
end $$;

-- ── Expense claims ──────────────────────────────────────────────────────────
-- Makes the case follow the claim. Idempotent, so the poller can repair what a failed trigger left behind.
create function private.workflow_sync_expense(p_org uuid,p_claim uuid,p_actor uuid,p_now timestamptz) returns void
language plpgsql security definer set search_path='' as $$
declare claim public.expense_claims; c public.workflow_cases; d record; w public.work_items; manager uuid;
begin
  select * into claim from public.expense_claims where org_id=p_org and id=p_claim;
  update public.workflow_cases set revision=revision+1 where org_id=p_org and subject_type='expense_claim' and subject_id=p_claim and status='open'
    returning * into c;
  if c.id is null then
    if claim.status is distinct from 'submitted' then return; end if;
    perform private.workflow_ensure(p_org);
    for d in select v.id from public.workflow_definitions f join public.workflow_versions v on v.org_id=f.org_id and v.id=f.live_version_id
      where f.org_id=p_org and not f.paused and v.definition->>'trigger'='expense_submitted' order by f.key limit 1 loop
      -- Each submission is its own event: a claim may be sent back, reopened and submitted again.
      perform private.workflow_open(p_org,d.id,null,claim.number,'{}','expense:'||p_claim||':'||(select count(*)+1
        from public.workflow_cases x where x.org_id=p_org and x.subject_id=p_claim),p_actor,p_now,'expense_claim',p_claim);
    end loop;
    return;
  end if;
  if claim.id is null or claim.status='draft' then perform private.workflow_cancel(c.id,p_actor,p_now); return; end if;
  manager:=private.workflow_expense_manager(p_claim);
  for w in select * from public.work_items i where i.case_id=c.id and i.status in ('queued','taken')
    and private.workflow_step(c.id,i.step_key)->>'assignee'='expense_manager' loop
    if claim.status<>'submitted' then
      perform private.work_complete(w.id,case when claim.status='rejected' then 'rejected' else 'approved' end,p_actor,p_now);
    elsif w.only_user is distinct from manager then
      w.only_user:=manager;
      perform private.work_requeue(w,p_actor,'reassigned',p_now);
    end if;
  end loop;
end $$;

-- A workflow never blocks a claim: any failure here is a server-log warning, and the poller repairs an open case.
create function private.workflow_expense_changed() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if tg_op='UPDATE' and new.status is not distinct from old.status then return null; end if;
  perform private.workflow_sync_expense(new.org_id,new.id,auth.uid(),now());
  return null;
exception when others then
  raise warning 'workflow did not follow expense claim %: % (%)',new.id,sqlerrm,sqlstate;
  return null;
end $$;
create trigger workflow_expense_changed after insert or update of status on public.expense_claims
  for each row execute function private.workflow_expense_changed();

-- ── Losing a role, a site or the membership releases taken work ─────────────
-- Named person: their items, and the queues of the named roles (null: all they hold). No organisation: all open work, as the poller's safety
-- net for what no trigger saw: a custom role losing work access, or the last holder of a role leaving while a step was being queued for it.
create function private.work_recheck(p_org uuid,p_user uuid,p_role text,p_now timestamptz) returns void
language plpgsql security definer set search_path='' as $$
declare w public.work_items;
  -- Null when people erase their own account.
  actor uuid:=(select id from auth.users where id=auth.uid());
begin
  for w in with open as materialized (select i from public.work_items i join public.workflow_cases c on c.id=i.case_id and not c.is_test
      where i.status in ('queued','taken') and (p_org is null or (i.org_id=p_org and (
        i.assignee=p_user or i.only_user=p_user or (i.status='taken' and i.assignee is null)
        or (i.status='queued' and (i.role_key=p_role or (p_role is null and i.role_key in (select u.role_key from public.user_roles u where u.org_id=p_org and u.user_id=p_user)))))))),
    -- Whether anybody can take waiting work is asked once for all that waits for the same people.
    turned as (select unnest(k.ids) as id from (select array_agg((i).id) as ids,(i).org_id,(i).role_key,(i).site_code,(i).only_user,(i).not_user,(i).triage
          from open where (i).status='queued' group by 2,3,4,5,6,7) k
        where k.triage=exists(select 1 from private.work_people(k.org_id,array[k.role_key],k.site_code,k.only_user,k.not_user)))
    select (i).* from open where (i).status='taken' or (i).id in (select id from turned) order by (i).case_id,(i).id loop
    if w.status='taken' then
      continue when w.assignee is not null and private.work_can_act(w,w.assignee);
      update public.workflow_cases set revision=revision+1 where id=w.case_id;
      -- The case may have been waited for while someone finished, gave back or cancelled this very work.
      continue when not exists(select 1 from public.work_items where id=w.id and status='taken' and assignee is not distinct from w.assignee);
      perform private.work_requeue(w,actor,'released',p_now,'{"reason":"access_removed"}');
    else
      -- Unless someone took it or moved it to another role meanwhile.
      update public.work_items set triage=not triage where id=w.id and status='queued' and triage=w.triage and role_key is not distinct from w.role_key returning * into w;
      continue when w.id is null;
      -- Owners and admins stood in, or stand in from now on: the alert moves to whoever can take the work.
      update public.notifications set read_at=now() where org_id=w.org_id and work_item_id=w.id and read_at is null and event='work_queued';
      perform private.work_notify(w,actor);
    end if;
  end loop;
  -- What this person can no longer take or follow up is not theirs to read about.
  update public.notifications n set read_at=now() from public.work_items i
    where n.org_id=p_org and n.recipient_id=p_user and n.read_at is null and i.org_id=n.org_id and i.id=n.work_item_id
      and not case n.event when 'work_late' then private.work_can_watch(i,p_user) else private.work_can_act(i,p_user) end;
end $$;

-- Removing access must never fail because of open work, so a failure is a warning and the poller releases the item.
create function private.work_access_changed() returns trigger
language plpgsql security definer set search_path='' as $$
declare r record;
begin
  if tg_op='DELETE' then r:=old; else r:=new; end if;
  if exists(select 1 from public.organizations where id=r.org_id) then
    perform private.work_recheck(r.org_id,r.user_id,to_jsonb(r)->>'role_key',now());
  end if;
  return null;
exception when others then
  raise warning 'open work was not rechecked after an access change: % (%)',sqlerrm,sqlstate;
  return null;
end $$;
create trigger work_access_changed after update of deactivated_at on public.memberships
  for each row when(old.deactivated_at is distinct from new.deactivated_at) execute function private.work_access_changed();
create trigger work_access_changed after insert or delete on public.user_roles
  for each row execute function private.work_access_changed();
create trigger work_access_changed after insert or update or delete on public.staff_role_bindings
  for each row execute function private.work_access_changed();

-- ── The poller ──────────────────────────────────────────────────────────────
create function public.fire_late_work() returns integer
language plpgsql security definer set search_path='' as $$
declare c record;
begin
  -- What fails here is a warning, as in the triggers: one claim the engine cannot follow must not stop the late alerts of a whole hospital.
  -- Cases whose claim moved on without them, or whose manager changed.
  for c in select k.org_id,k.subject_id from public.workflow_cases k left join public.expense_claims e on e.org_id=k.org_id and e.id=k.subject_id
    where k.status='open' and k.subject_type='expense_claim' and not k.is_test and (e.status is distinct from 'submitted'
      or exists(select 1 from public.work_items i where i.case_id=k.id and i.status in ('queued','taken') and i.only_user is distinct from private.workflow_expense_manager(e.id)
        and private.workflow_step(k.id,i.step_key)->>'assignee'='expense_manager')) limit 500 loop
    begin
      perform private.workflow_sync_expense(c.org_id,c.subject_id,null,now());
    exception when others then raise warning 'workflow did not follow expense claim %: % (%)',c.subject_id,sqlerrm,sqlstate; end;
  end loop;
  begin
    perform private.work_recheck(null,null,null,now());
  exception when others then raise warning 'open work was not rechecked: % (%)',sqlerrm,sqlstate; end;
  return private.work_alert_late(now());
end $$;

-- ── Calls for people ────────────────────────────────────────────────────────
-- The caller, when signed in to this workspace with work access; null otherwise.
create function private.work_caller(p_org uuid) returns uuid
language sql stable security definer set search_path='' as $$
  select auth.uid() where private.session_assurance_allowed() and private.has_module_action(p_org,'work','access')
$$;

create function private.work_item_json(w public.work_items,p_me uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
begin
  return (select jsonb_build_object('id',w.id,'case_id',w.case_id,'reference',c.reference,
    'workflow_key',d.key,'workflow_th',d.name_th,'workflow_en',d.name_en,
    'step_key',w.step_key,'step_th',s.step->>'name_th','step_en',s.step->>'name_en',
    'role_key',w.role_key,'role_th',r.name_th,'role_en',r.name_en,'site_code',w.site_code,
    'site_name',(select name from public.org_sites o where o.org_id=w.org_id and o.site_code=w.site_code),
    'status',w.status,'round',w.round,'attempt',w.attempt,'mine',coalesce(p_me in (w.assignee,w.only_user),false),
    'assignee_name',(select full_name from public.profiles where id=w.assignee),
    'created_at',w.created_at,'taken_at',w.taken_at,'due_at',w.due_at,
    'late',coalesce(w.status in ('queued','taken') and w.due_at<=now(),false),
    'triage',w.status in ('queued','taken') and w.triage,'problem_reason',w.problem_reason,'place',s.step->>'place','recheck',s.step ? 'recheck_of',
    'outcomes',(select jsonb_agg(jsonb_build_object('key',o->>'key','name_th',o->>'name_th','name_en',o->>'name_en'))
      from jsonb_array_elements(s.step->'outcomes') o),
    'link',case when s.step->>'assignee'='expense_manager' then '/expenses/'||c.subject_id end,
    'can_take',w.status='queued' and private.work_can_act(w,p_me),
    'can_finish',coalesce(w.status='taken' and w.assignee=p_me and s.step->>'assignee' is null and private.work_can_act(w,p_me),false),
    'can_pass',w.status in ('queued','taken') and p_me is distinct from w.not_user and private.work_can_pass(w,p_me))
  from public.workflow_cases c join public.workflow_versions v on v.org_id=c.org_id and v.id=c.version_id
  join public.workflow_definitions d on d.org_id=v.org_id and d.key=v.key
  left join public.roles r on r.key=w.role_key
  cross join lateral (select private.workflow_step(c.id,w.step_key) as step) s
  where c.id=w.case_id);
end $$;

-- Who finished the work right before this, and why it came back. It names people, so only public.my_work and the answer to an
-- action add it, for someone who may act on the item or follow it; never an alert, the setup page, Today or a measure.
create function private.work_handover(w public.work_items) returns jsonb
language sql stable security definer set search_path='' as $$
  with recursive steps as materialized (select s,s->>'key' as key,n from public.workflow_cases c join public.workflow_versions v on v.org_id=c.org_id and v.id=c.version_id
      cross join jsonb_array_elements(v.definition->'steps') with ordinality x(s,n) where c.id=w.case_id),
  live as materialized (select i.step_key,i.status,i.done_by,i.done_at from public.work_items i where i.case_id=w.case_id and not i.superseded),
  -- Looks through steps nobody did: skipped ones and notices.
  near(key) as (select a.key from steps t cross join jsonb_array_elements_text(t.s->'after'||coalesce(t.s->'recheck_of','[]')) a(key) where t.key=w.step_key
    union select a.key from near join steps t on t.key=near.key join live l on l.step_key=t.key and (l.status='skipped' or t.s->>'block'='notify')
      cross join jsonb_array_elements_text(t.s->'after') a(key))
  select jsonb_build_object(
    'given',(select jsonb_build_object('name',(select nullif(btrim(full_name),'') from public.profiles where id=e.actor_id),'at',e.at)
      from (select * from public.work_item_events where org_id=w.org_id and work_item_id=w.id and kind in ('taken','handed_over') order by seq desc limit 1) e
      where w.status='taken' and e.to_user=w.assignee and e.actor_id is distinct from e.to_user),
    'reversed',(select jsonb_build_object('name',(select nullif(btrim(full_name),'') from public.profiles where id=e.actor_id),'at',e.at,'reason',e.detail->'reason')
      from (select * from public.work_item_events where org_id=w.org_id and work_item_id=w.id and kind in ('done','reversed') order by seq desc limit 1) e where e.kind='reversed'),
    -- The answer that decided whether the step right before this was needed: a cashier knows whether the patient is insured.
    'answers',(select coalesce(jsonb_agg(jsonb_build_object('name_th',f->>'name_th','name_en',f->>'name_en','value',c.facts->(f->>'key')) order by f->>'key'),'[]')
      from public.workflow_cases c join public.workflow_versions v on v.org_id=c.org_id and v.id=c.version_id cross join jsonb_array_elements(v.definition->'facts') f
      where c.id=w.case_id and exists(select 1 from steps t join steps b on t.s->'after' ? b.key where t.key=w.step_key and t.s->'when'='null' and b.s->'when'->>'fact'=f->>'key')),
    'from',(select coalesce(jsonb_agg(jsonb_build_object('step_th',t.s->>'name_th','step_en',t.s->>'name_en','at',l.done_at,
        'name',(select nullif(btrim(full_name),'') from public.profiles where id=l.done_by)) order by t.n),'[]')
      from near join steps t on t.key=near.key and t.s->>'block'='task' join live l on l.step_key=t.key and l.status='done'),
    'back',(select jsonb_build_object('step_th',t.s->>'name_th','step_en',t.s->>'name_en','at',b.done_at,'reason',b.back_reason,
        'name',(select nullif(btrim(full_name),'') from public.profiles where id=b.done_by),'outcome_th',o->>'name_th','outcome_en',o->>'name_en')
      from public.work_items b join steps t on t.key=b.step_key left join jsonb_array_elements(t.s->'outcomes') o on o->>'key'=b.outcome where b.id=w.back_from))
$$;

-- Ordinary dependencies stop at skipped steps. A send-back replaced the whole branch, including skipped rows.
create function private.work_after(w public.work_items) returns setof public.work_items
language sql stable security definer set search_path='' as $$
  with recursive steps as materialized (select s,private.workflow_runs(v.definition->'steps',s,c.facts) as runs
      from public.workflow_cases c join public.workflow_versions v on v.org_id=c.org_id and v.id=c.version_id
      cross join jsonb_array_elements(v.definition->'steps') s where c.id=w.case_id),
  sent as (select (select o->>'goto' from steps cross join jsonb_array_elements(s->'outcomes') o where s->>'key'=w.step_key and o->>'key'=w.outcome) as target),
  down(key) as (select coalesce(target,s->>'key') from sent left join steps on target is null and runs and s->'after' ? w.step_key where coalesce(target,s->>'key') is not null
    union select s->>'key' from steps join down on s->'after' ? down.key cross join sent where runs or target is not null)
  select i.* from public.work_items i join down on down.key=i.step_key cross join sent
    where i.case_id=w.case_id and i.id<>w.id and i.status<>'withdrawn' and i.superseded_by is distinct from w.id and (sent.target is not null or i.status<>'skipped')
      -- Later in the history, not by the clock: a server may set that back between two people's Done.
      and (select min(e.seq) from public.work_item_events e where e.org_id=i.org_id and e.work_item_id=i.id)
        >(select max(e.seq) from public.work_item_events e where e.org_id=w.org_id and e.work_item_id=w.id and e.kind='done')
$$;
-- Shared by Undo and supervisor reversal. shortcut: "the patient has left" is known by the template's key, as in private.case_progress.
create function private.work_reverse_refusal(w public.work_items,p_undo boolean default false) returns text
language plpgsql stable security definer set search_path='' as $$
declare c public.workflow_cases; refusal text;
begin
  select * into c from public.workflow_cases where id=w.case_id;
  if w.step_key<>'release' and c.status<>'cancelled' and exists(select 1 from public.work_items i where i.case_id=w.case_id and i.step_key='release' and i.status='done' and not i.superseded) then return 'patient_released'; end if;
  if w.status<>'done' or w.outcome is null or w.role_key is null or (w.superseded and w.superseded_by is distinct from w.id) or c.status='cancelled' or c.restarted
    or c.closed_at<=now()-interval '1 day' or (w.step_key='release' and w.done_at<=now()-interval '1 day') then return 'work_changed'; end if;
  -- Only a supervisor may take back work already in someone else's hands.
  if p_undo then
    if exists(select 1 from private.work_after(w) i where i.superseded or i.status='taken' or (i.status='done' and i.outcome is not null)
      or private.work_needs_settlement(i)
      or exists(select 1 from public.work_item_events e where e.org_id=i.org_id and e.work_item_id=i.id and e.kind in ('problem','returned','handed_over','undone','reversed'))) then return 'undo_too_late'; end if;
  -- Avoid walking the dependency graph when nothing in this case could block reversal.
  elsif exists(select 1 from public.work_items i where i.case_id=w.case_id and i.id<>w.id and (i.superseded
      or (i.status='done' and i.outcome is not null) or (i.step_key in ('send','collect') and (i.status='taken' or i.attempt>0)))) then
    select case when bool_or(i.superseded or (i.status='done' and i.outcome is not null)) then 'next_finished'
      when bool_or(i.step_key in ('send','collect') and (i.status='taken' or private.work_needs_settlement(i))) then 'settle_later_work' end
      into refusal from private.work_after(w) i;
    return refusal;
  end if;
  return null;
end $$;
create function private.work_undo_until(w public.work_items,p_user uuid) returns timestamptz
language plpgsql stable security definer set search_path='' as $$
declare minutes constant interval:='5 minutes';
begin
  if w.done_by is distinct from p_user or w.done_at<=now()-minutes or not private.work_can_act(w,p_user) then return null; end if;
  if private.work_reverse_refusal(w,true) is null then return w.done_at+minutes; end if;
  return null;
end $$;
-- The step's supervising role, for someone who has to ask; null when that is an owner or admin.
create function private.work_supervisor_role(w public.work_items) returns jsonb
language sql stable security definer set search_path='' as $$
  select jsonb_build_object('role_th',r.name_th,'role_en',r.name_en) from public.roles r
    where r.key=private.workflow_step(w.case_id,w.step_key)->>'escalate_role' and r.key not in ('owner','admin') and exists(select 1 from private.work_people(w.org_id,array[r.key],w.site_code))
$$;

-- Work taken from this person by a head, or withdrawn because the step before it was reversed, until they confirm it or have it again.
create function private.work_moved(p_org uuid,p_me uuid) returns table(id uuid,moved jsonb)
language sql stable security definer set search_path='' as $$
  select distinct on (e.work_item_id) e.work_item_id,jsonb_build_object('event_id',e.id,'name',(select nullif(btrim(full_name),'') from public.profiles p where p.id=e.actor_id),'at',e.at,
      'to',case when e.to_status='taken' then coalesce((select nullif(btrim(full_name),'') from public.profiles p where p.id=e.to_user),'') end,
      'waits_for',case when e.kind='withdrawn' then (select jsonb_build_object('step_th',s->>'name_th','step_en',s->>'name_en') from public.work_items i
        cross join lateral private.workflow_step(i.case_id,e.detail->>'waits_for') s where i.id=e.work_item_id) end)
    from public.work_item_events e where e.org_id=p_org and e.from_user=p_me and e.kind in ('handed_over','withdrawn') and e.actor_id is distinct from p_me
      and not exists(select 1 from public.work_item_events l where l.org_id=e.org_id and l.work_item_id=e.work_item_id and l.seq>e.seq
        and (l.to_user=p_me or (l.actor_id=p_me and l.kind in ('seen','taken'))))
    order by e.work_item_id,e.seq desc
$$;

create function public.my_work(p_org_id uuid,p_team boolean) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare me uuid:=private.work_caller(p_org_id);
begin
  if me is null then raise exception 'work_forbidden' using errcode='42501'; end if;
  return (with told as materialized (select * from private.work_moved(p_org_id,me)),
    -- Whatever the list may hold, found by an index or by its kind. Only then are the rules asked item by item: in one step, Postgres asks them
    -- about every item the hospital ever finished.
    near as materialized (select i,n.team,t.moved from (select x.id,bool_or(x.team) as team from (
          select unnest(k.ids),true from private.work_kinds(p_org_id) k where p_team and (((k.one).status='queued' and private.work_can_act(k.one,me)) or private.work_can_watch(k.one,me))
          union all select told.id,false from told
          union all select w.id,false from public.work_items w where w.org_id=p_org_id and w.status in ('queued','taken') and (w.assignee=me or w.only_user=me)
          union all select w.id,false from public.work_items w where w.org_id=p_org_id and w.done_by=me and w.done_at>now()-interval '5 minutes') x(id,team) group by x.id) n
        join public.work_items i on i.id=n.id join public.workflow_cases c on c.id=i.case_id and not c.is_test left join told t on t.id=i.id),
    found as (select i as item,coalesce(me in ((i).assignee,(i).only_user),false) as mine,false as gone,moved,null::timestamptz as undo_until from near
        where (i).status in ('queued','taken') and (team or (((i).assignee=me or (i).only_user=me) and private.work_can_act(i,me)) or (moved is not null and private.work_eligible(i,me)))
      -- Finished by the caller a moment ago, or by whoever got it from them.
      union all select i,false,false,moved,u.until from near cross join lateral (select case when (i).done_by=me then private.work_undo_until(i,me) end as until) u
        where (i).status='done' and ((moved is not null and not (i).superseded and private.work_eligible(i,me)) or u.until is not null)
      union all select i,false,false,moved,null from near where (i).status='withdrawn' and moved is not null and private.work_eligible(i,me)
      -- Work cancelled under the caller, until they confirm it.
      union all select i,true,true,null,null from public.work_items i where i.tell_user=me and i.org_id=p_org_id and private.work_eligible(i,me)),
    q as (select * from found order by gone desc,moved is not null desc,mine desc,(item).due_at nulls last limit 200)
    select coalesce(jsonb_agg(private.work_item_json(q.item,me)||jsonb_build_object('handover',private.work_handover(q.item),'moved',q.moved,'undo_until',q.undo_until,
        'supervisor',case when q.undo_until is not null then private.work_supervisor_role(q.item) end,'cancelled',case when q.gone then
        (select jsonb_build_object('name',(select nullif(btrim(full_name),'') from public.profiles where id=c.closed_by),'at',c.closed_at,'reason',c.cancel_reason)
          from public.workflow_cases c where c.id=(q.item).case_id) end)
      order by q.gone desc,q.moved is not null desc,q.mine desc,(q.item).due_at nulls last,(q.item).created_at,(q.item).id),'[]') from q);
end $$;

-- One row for someone who looks after a team. The number is for whoever may do the work or heads the step, not for every owner and admin.
create function private.work_team_json(w public.work_items,p_me uuid) returns jsonb
language sql stable security definer set search_path='' as $$
  select private.work_item_json(w,p_me)||case when private.work_head(w,p_me) or private.work_eligible(w,p_me) then '{}'::jsonb else '{"reference":null,"case_id":null}' end
$$;
-- shortcut: the 500 that are due first; page it if one person ever looks after more open work at once.
create function public.team_work(p_org_id uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare me uuid:=private.work_caller(p_org_id);
begin
  if me is null then raise exception 'work_forbidden' using errcode='42501'; end if;
  return (select coalesce(jsonb_agg(private.work_team_json(q.item,me) order by (q.item).due_at nulls last,(q.item).id),'[]')
    from (select i as item from public.work_items i
      where i.id in (select unnest(k.ids) from private.work_kinds(p_org_id) k where private.work_can_pass(k.one,me)) order by i.due_at nulls last,i.id limit 500) q);
end $$;

-- The item a caller may act on, or (p_pass) pass on, with its case locked against parallel writers. Anything else is "not found".
create function private.work_lock(p_org uuid,p_id uuid,p_pass boolean default false) returns public.work_items
language plpgsql security definer set search_path='' as $$
declare me uuid:=private.work_caller(p_org); w public.work_items;
begin
  select i.* into w from public.work_items i join public.workflow_cases c on c.id=i.case_id and not c.is_test
    where me is not null and i.org_id=p_org and i.id=p_id;
  if w.id is null or not (case when p_pass then private.work_can_pass(w,me) else private.work_eligible(w,me) end) then raise exception 'work_not_found' using errcode='P0002'; end if;
  update public.workflow_cases set revision=revision+1 where id=w.case_id;
  -- Read again: under READ COMMITTED the lock may have waited for someone else's change.
  select * into w from public.work_items where id=p_id;
  if not (case when p_pass then private.work_can_pass(w,me) else private.work_eligible(w,me) end) then raise exception 'work_not_found' using errcode='P0002'; end if;
  if me=w.not_user then raise exception 'own_recheck' using errcode='22023'; end if;
  return w;
end $$;
-- For a change only the holder makes, or (p_queued) anyone who could take the item while it is free.
create function private.work_hold(w public.work_items,p_queued boolean,p_attempt integer) returns void
language plpgsql stable security definer set search_path='' as $$
begin
  if w.attempt is distinct from p_attempt then raise exception 'work_changed' using errcode='55000'; end if;
  if w.status='taken' and w.assignee is distinct from auth.uid() then raise exception 'work_already_taken' using errcode='55000'; end if;
  if w.status<>'taken' and not (p_queued and w.status='queued') then raise exception 'work_changed' using errcode='55000'; end if;
end $$;
create function private.work_decided_here(w public.work_items) returns void
language plpgsql stable security definer set search_path='' as $$
begin
  if private.workflow_step(w.case_id,w.step_key)->>'assignee' is not null then raise exception 'work_decided_elsewhere' using errcode='22023'; end if;
end $$;
-- Nobody else at the branch could do it.
create function private.work_alone(w public.work_items,p_user uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select not exists(select 1 from private.work_candidates(w) c where c<>p_user)
$$;
create function private.work_answer(p_id uuid) returns jsonb
language sql stable security definer set search_path='' as $$
  select private.work_item_json(i,auth.uid())||case when private.work_can_act(i,auth.uid()) or private.work_can_watch(i,auth.uid())
    then jsonb_build_object('handover',private.work_handover(i)) else '{}' end||jsonb_build_object('undo_until',u.until,'supervisor',case when u.until is not null then private.work_supervisor_role(i) end)
    from public.work_items i cross join lateral (select private.work_undo_until(i,auth.uid()) as until) u where i.id=p_id
$$;

create function public.take_work(p_org_id uuid,p_id uuid,p_attempt integer default 0) returns jsonb
language plpgsql security definer set search_path='' as $$
declare w public.work_items:=private.work_lock(p_org_id,p_id); me uuid:=auth.uid();
begin
  perform private.work_hold(w,true,p_attempt);
  if w.status='taken' then return private.work_answer(p_id); end if;
  update public.work_items set status='taken',assignee=me,taken_at=now() where id=p_id and status='queued' returning * into w;
  if not found then raise exception 'work_already_taken' using errcode='55000'; end if;
  perform private.work_event(w,me,'taken','queued',now());
  return private.work_answer(p_id);
end $$;

create function public.release_work(p_org_id uuid,p_id uuid,p_attempt integer default 0,p_not_done boolean default false) returns jsonb
language plpgsql security definer set search_path='' as $$
declare w public.work_items:=private.work_lock(p_org_id,p_id);
begin
  perform private.work_hold(w,false,p_attempt);
  perform private.work_requeue(w,auth.uid(),'released',now(),
    case when w.step_key in ('collect','send') and p_not_done and not private.work_needs_settlement(w)
      then '{"not_done":true}'::jsonb else '{}'::jsonb end);
  return private.work_answer(p_id)||jsonb_build_object('alone',private.work_alone(w,auth.uid()));
end $$;

-- The end of a shift: everything the caller holds for a team, all or none. An expense stays with its one approver.
create function public.release_all_work(p_org_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare me uuid:=private.work_caller(p_org_id); w public.work_items; held record; n integer:=0; alone integer:=0;
begin
  if me is null then raise exception 'work_forbidden' using errcode='42501'; end if;
  for held in select i.id,i.case_id from public.work_items i join public.workflow_cases c on c.id=i.case_id and not c.is_test
    where i.assignee=me and i.org_id=p_org_id and i.status='taken' and i.role_key is not null order by i.case_id,i.id loop
    update public.workflow_cases set revision=revision+1 where id=held.case_id;
    select * into w from public.work_items where id=held.id and status='taken' and assignee=me;
    continue when not found;
    perform private.work_requeue(w,me,'released',now());
    n:=n+1; alone:=alone+private.work_alone(w,me)::integer;
  end loop;
  return jsonb_build_object('released',n,'alone',alone);
end $$;

-- ── Handing over ────────────────────────────────────────────────────────────
create function public.hand_over_options(p_org_id uuid,p_id uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare me uuid:=private.work_caller(p_org_id); w public.work_items;
begin
  select i.* into w from public.work_items i join public.workflow_cases c on c.id=i.case_id and not c.is_test where me is not null and i.org_id=p_org_id and i.id=p_id;
  if w.id is null or not private.work_can_pass(w,me) then raise exception 'work_not_found' using errcode='P0002'; end if;
  if me=w.not_user then raise exception 'own_recheck' using errcode='22023'; end if;
  return (select jsonb_build_object('holder',w.assignee,'holder_name',(select coalesce(nullif(btrim(p.full_name),''),u.email,'?') from auth.users u left join public.profiles p on p.id=u.id where u.id=w.assignee),
      'people',coalesce(jsonb_agg(jsonb_build_object('id',u.id,'name',n.name) order by n.name,u.id),'[]'))
    from private.work_candidates(w) person join auth.users u on u.id=person left join public.profiles p on p.id=u.id
    cross join lateral (select coalesce(nullif(btrim(p.full_name),''),u.email,'?') as name) n where person is distinct from w.assignee);
end $$;

create function public.hand_over_work(p_org_id uuid,p_id uuid,p_to uuid,p_holder uuid,p_attempt integer default 0) returns jsonb
language plpgsql security definer set search_path='' as $$
declare w public.work_items:=private.work_lock(p_org_id,p_id,true); me uuid:=auth.uid(); n public.work_items;
begin
  if w.status not in ('queued','taken') then raise exception 'work_changed' using errcode='55000'; end if;
  if w.attempt is distinct from p_attempt and not coalesce(p_attempt=w.attempt-1 and w.assignee is not distinct from p_to
      and (select e.kind='handed_over' and e.actor_id=me and e.from_user is not distinct from p_holder and e.to_user is not distinct from p_to
        from public.work_item_events e where e.org_id=w.org_id and e.work_item_id=w.id and e.kind not in ('late','seen') order by e.seq desc limit 1),false)
    then raise exception 'work_changed' using errcode='55000'; end if;
  if w.assignee is distinct from p_to then
    -- Never take it from someone the head has not seen.
    if w.assignee is distinct from p_holder then raise exception 'work_changed' using errcode='55000'; end if;
    if p_to is null then
      perform private.work_requeue(w,me,'handed_over',now());
    else
      if not exists(select 1 from private.work_candidates(w) c where c=p_to) then raise exception 'invalid_person' using errcode='22023'; end if;
      n:=w;
      -- Work that was moved to a supervisor goes back to its own team with the person, without its problem.
      if private.work_role_at(w.org_id,p_to,w.role_key,w.site_code) then n.triage:=false;
      elsif private.work_role_at(w.org_id,p_to,w.origin_role_key,w.site_code) then n.triage:=false; n.role_key:=w.origin_role_key; n.problem_reason:=null; end if;
      update public.work_items set status='taken',assignee=p_to,taken_at=now(),attempt=attempt+1,role_key=n.role_key,problem_reason=n.problem_reason,triage=n.triage where id=p_id returning * into n;
      perform private.work_event(n,me,'handed_over',w.status,now(),'{}',w.assignee,p_to);
      if p_to<>me then perform private.notification_emit(w.org_id,p_to,me,'work_queued','You have new work. / คุณมีงานใหม่','/my-work',p_work_item=>w.id); end if;
    end if;
    if w.assignee<>me then
      perform private.notification_emit(w.org_id,w.assignee,me,'work_moved','Work you had is no longer with you. / งานของคุณไม่ได้อยู่กับคุณแล้ว','/my-work',p_work_item=>w.id);
    end if;
  end if;
  return (select private.work_team_json(i,me) from public.work_items i where i.id=p_id);
end $$;

create function public.return_work(p_org_id uuid,p_id uuid,p_attempt integer default 0) returns jsonb
language plpgsql security definer set search_path='' as $$
declare w public.work_items:=private.work_lock(p_org_id,p_id);
begin
  perform private.work_decided_here(w);
  perform private.work_hold(w,true,p_attempt);
  if w.role_key=w.origin_role_key then raise exception 'work_changed' using errcode='55000'; end if;
  w.role_key:=w.origin_role_key; w.problem_reason:=null;
  perform private.work_requeue(w,auth.uid(),'returned',now());
  return private.work_answer(p_id);
end $$;

create function public.finish_work(p_org_id uuid,p_id uuid,p_outcome text,p_reason text default null,p_attempt integer default 0) returns jsonb
language plpgsql security definer set search_path='' as $$
declare w public.work_items:=private.work_lock(p_org_id,p_id); step jsonb:=private.workflow_step(w.case_id,w.step_key); result jsonb;
begin
  perform private.work_decided_here(w);
  -- The same press again, after a lost answer.
  if w.status='done' and w.attempt=p_attempt and w.done_by=auth.uid() and w.outcome=p_outcome and w.back_reason is not distinct from p_reason then return private.work_answer(p_id); end if;
  perform private.work_hold(w,false,p_attempt);
  select o into result from jsonb_array_elements(step->'outcomes') o where o->>'key'=p_outcome;
  if result is null then raise exception 'invalid_outcome' using errcode='22023'; end if;
  -- A recheck says why it sends work back; no other result takes a reason.
  if (case when step ? 'recheck_of' and result ? 'goto'
      then p_reason is null or p_reason not in ('missing_information','wrong_information','missing_document','wrong_amount','other')
      else p_reason is not null end) then raise exception 'invalid_reason' using errcode='22023'; end if;
  perform private.work_complete(p_id,p_outcome,auth.uid(),now(),p_reason);
  -- Sent back more often than the step allows, the work went to its supervisor; whoever sent it would look for it in vain.
  return private.work_answer(p_id)||jsonb_build_object('passed_to',(select jsonb_build_object('role_th',r.name_th,'role_en',r.name_en) from public.work_items i
    join public.roles r on r.key=i.role_key where i.org_id=p_org_id and i.back_from=p_id and not i.superseded and i.role_key<>i.origin_role_key));
end $$;

-- ── Undoing Done, and reversing someone's ───────────────────────────────────
-- Takes back one Done with all that came of it. The case is locked and the caller has checked that it may be: what followed is withdrawn (and whoever
-- had it told), what the result had replaced is restored, and the work is with the person who finished it, or with the team when they can no longer do it.
create function private.work_reopen(w public.work_items,p_actor uuid,p_kind text,p_detail jsonb) returns void
language plpgsql security definer set search_path='' as $$
declare o public.work_items; candidate public.work_items; was text; holder uuid;
begin
  begin
    update public.workflow_cases set status='open',closed_at=null where id=w.case_id and status='done';
    if found then
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(w.org_id,p_actor,'workflow_case',w.case_id,'reopened','Workflow case open again');
    end if;
  -- The number was started again by someone this transaction cannot see yet.
  exception when unique_violation then raise exception '%',case p_kind when 'undone' then 'undo_too_late' else 'work_changed' end using errcode='55000'; end;
  for o in select * from private.work_after(w) loop
    was:=o.status; holder:=case when o.status='taken' then o.assignee end;
    update public.work_items set status='withdrawn',superseded=true where id=o.id returning * into o;
    perform private.work_event(o,p_actor,'withdrawn',was,now(),jsonb_build_object('waits_for',w.step_key),holder);
    if holder<>p_actor then
      perform private.notification_emit(w.org_id,holder,p_actor,'work_moved','Work you had is no longer with you. / งานของคุณไม่ได้อยู่กับคุณแล้ว','/my-work',p_work_item=>o.id);
    end if;
  end loop;
  for o in update public.work_items set superseded=false,superseded_by=null where org_id=w.org_id and superseded_by=w.id returning * loop
    continue when o.id=w.id;
    if o.status='cancelled' then
      o.triage:=not exists(select 1 from private.work_people(o.org_id,array[o.role_key],o.site_code,o.only_user,o.not_user));
    end if;
    -- Eligibility is evaluated for a live holding, without changing the historical state in the event.
    candidate:=o; candidate.status:='taken';
    if o.status='cancelled' and (o.assignee is null or not private.work_can_act(candidate,o.assignee)) then
      perform private.work_requeue(o,p_actor,'restored',now());
    else
      was:=o.status;
      update public.work_items set status=case when status='cancelled' then 'taken' else status end,triage=o.triage,
        attempt=attempt+case when status='cancelled' then 1 else 0 end where id=o.id returning * into o;
      perform private.work_event(o,p_actor,'restored',was,now());
    end if;
  end loop;
  p_detail:=jsonb_strip_nulls(jsonb_build_object('outcome',w.outcome)||p_detail);
  holder:=w.done_by;
  update public.work_items set attempt=attempt+1,done_by=null,done_at=null,outcome=null,back_reason=null,
    triage=not exists(select 1 from private.work_people(w.org_id,array[w.role_key],w.site_code,w.only_user,w.not_user)) where id=w.id returning * into w;
  candidate:=w; candidate.status:='taken';
  if holder is not null and private.work_can_act(candidate,holder) then
    update public.work_items set status='taken',assignee=holder where id=w.id returning * into w;
    perform private.work_event(w,p_actor,p_kind,'done',now(),p_detail,null,nullif(holder,p_actor));
    if holder<>p_actor then perform private.notification_emit(w.org_id,holder,p_actor,'work_queued','You have new work. / คุณมีงานใหม่','/my-work',p_work_item=>w.id); end if;
  else
    perform private.work_requeue(w,p_actor,p_kind,now(),p_detail);
  end if;
end $$;

-- The insurer's papers, the money and the patient are outside this system: for those steps the person states that it did not happen.
-- shortcut: the three steps are known by their template keys, as in private.case_progress.
create function public.undo_work(p_org_id uuid,p_id uuid,p_not_done boolean default false,p_attempt integer default 0) returns jsonb
language plpgsql security definer set search_path='' as $$
declare w public.work_items:=private.work_lock(p_org_id,p_id); me uuid:=auth.uid();
begin
  perform private.work_decided_here(w);
  -- The same press again, after a lost answer.
  if w.status='taken' and w.assignee=me and p_attempt=w.attempt-1 and (w.step_key not in ('send','collect','release') or p_not_done)
      and (select e.kind='undone' and e.actor_id=me from public.work_item_events e where e.org_id=w.org_id and e.work_item_id=w.id and e.kind not in ('late','seen') order by e.seq desc limit 1) then return private.work_answer(p_id); end if;
  if w.attempt is distinct from p_attempt or w.status<>'done' or w.done_by is distinct from me then raise exception 'work_changed' using errcode='55000'; end if;
  if private.work_undo_until(w,me) is null then
    raise exception '%',case when private.work_reverse_refusal(w)='patient_released' then 'patient_released' else 'undo_too_late' end using errcode='55000';
  end if;
  if w.step_key in ('send','collect','release') and p_not_done is not true then raise exception 'undo_unconfirmed' using errcode='22023'; end if;
  perform private.work_reopen(w,me,'undone',jsonb_build_object('not_done',case when w.step_key in ('send','collect','release') then true end));
  return private.work_answer(p_id);
end $$;

-- A supervisor takes back a Done of someone else. For the same three steps they say what really happened outside the system.
create function public.reverse_work(p_org_id uuid,p_id uuid,p_reason text default null,p_attempt integer default 0,p_case_code text default null) returns jsonb
language plpgsql security definer set search_path='' as $$
declare w public.work_items:=private.work_lock(p_org_id,p_id,true); me uuid:=auth.uid(); last public.work_item_events; refusal text;
begin
  if not private.work_can_reverse(w,me) then raise exception 'work_not_found' using errcode='P0002'; end if;
  perform private.work_decided_here(w);
  select * into last from public.work_item_events e where e.org_id=w.org_id and e.work_item_id=w.id and e.kind not in ('late','seen') order by e.seq desc limit 1;
  -- The same press again, after a lost answer.
  if p_attempt is distinct from w.attempt-1 or last.kind is distinct from 'reversed' or last.actor_id is distinct from me or last.detail->>'reason' is distinct from p_reason then
    if w.attempt is distinct from p_attempt then raise exception 'work_changed' using errcode='55000'; end if;
    refusal:=private.work_reverse_refusal(w);
    if refusal is not null then raise exception '%',refusal using errcode='55000'; end if;
    if private.work_reverses_own(w,me) then raise exception 'own_reversal' using errcode='22023'; end if;
    if w.step_key in ('send','collect','release') and p_reason is null then raise exception 'undo_unconfirmed' using errcode='22023'; end if;
    if p_reason is not null and p_reason<>all(case when w.step_key in ('send','collect') then array['not_done','taken_back','to_correct'] when w.step_key='release' then array['not_done','taken_back'] else '{}' end) then
      raise exception 'invalid_reason' using errcode='22023';
    end if;
    -- Match a masked card to the case the ward meant. The code never grants access.
    if p_case_code is not null then
      if lower(p_case_code)<>left(w.case_id::text,8) then raise exception 'invalid_reference' using errcode='22023'; end if;
    elsif not (private.work_head(w,me) or private.work_eligible(w,me)) and not exists (
      select 1 from jsonb_array_elements(public.my_cases(p_org_id)->'cases') c
        where c->>'id'=w.case_id::text and c->>'reference' is not null
    ) then raise exception 'invalid_reference' using errcode='22023'; end if;
    perform private.work_reopen(w,me,'reversed',jsonb_build_object('reason',p_reason));
  end if;
  return (select private.work_team_json(i,me) from public.work_items i where i.id=p_id);
end $$;

create function public.report_work_problem(p_org_id uuid,p_id uuid,p_reason text,p_attempt integer default 0) returns jsonb
language plpgsql security definer set search_path='' as $$
declare w public.work_items:=private.work_lock(p_org_id,p_id);
begin
  perform private.work_decided_here(w);
  perform private.work_hold(w,true,p_attempt);
  if p_reason is null or p_reason not in ('waiting_person','missing_information','system_down','wrong_queue','other') then
    raise exception 'invalid_reason' using errcode='22023';
  end if;
  w.role_key:=coalesce(private.workflow_step(w.case_id,w.step_key)->>'escalate_role','admin'); w.problem_reason:=p_reason;
  perform private.work_requeue(w,auth.uid(),'problem',now(),jsonb_build_object('reason',p_reason));
  return private.work_answer(p_id);
end $$;

-- Roles that let a person start a workflow: those its steps use, the ward head who supervises one, and owner or admin.
create function private.workflow_starters(p_definition jsonb) returns text[]
language sql immutable set search_path='' as $$
  select array['owner','admin']||coalesce(array_agg(distinct r) filter(where r is not null),'{}')
  from jsonb_array_elements(p_definition->'steps') s cross join lateral (values (s->>'role'),(case when s->>'escalate_role'='ward_head' then 'ward_head' end)) x(r)
$$;

create function public.start_options(p_org_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare me uuid:=private.work_caller(p_org_id);
begin
  if me is null then raise exception 'work_forbidden' using errcode='42501'; end if;
  perform private.workflow_ensure(p_org_id);
  return (with live as (
      select d.key,d.name_th,d.name_en,d.paused,d.paused_reason,v.definition,
        array(select s.site_code from public.org_sites s where s.org_id=p_org_id
          and exists(select 1 from unnest(private.workflow_starters(v.definition)) r where private.work_role_at(p_org_id,me,r,s.site_code))) as sites
      from public.workflow_definitions d join public.workflow_versions v on v.org_id=d.org_id and v.id=d.live_version_id
      where d.org_id=p_org_id and v.definition->>'trigger'='manual'
    ), mine as (
      select * from live where cardinality(sites)>0 or (not exists(select 1 from public.org_sites where org_id=p_org_id)
        and exists(select 1 from unnest(private.workflow_starters(definition)) r where private.work_role_at(p_org_id,me,r,null)))
    )
    select jsonb_build_object(
      'workflows',(select coalesce(jsonb_agg(jsonb_build_object('key',key,'name_th',name_th,'name_en',name_en,'facts',definition->'facts') order by name_en,key),'[]') from mine where not paused),
      'sites',(select coalesce(jsonb_agg(jsonb_build_object('site_code',s.site_code,'name',s.name) order by s.name,s.site_code),'[]')
        from public.org_sites s where s.org_id=p_org_id and exists(select 1 from mine where not paused and s.site_code=any(mine.sites))),
      'paused',(select coalesce(jsonb_agg(jsonb_build_object('key',key,'name_th',name_th,'name_en',name_en,'reason',paused_reason) order by name_en,key),'[]') from mine where paused),
      -- More open cases than fit on a phone, for whoever has only a few of them as work: yes or no, never which.
      'many_cases',(select count(*)>3 from (select 1 from mine m join public.workflow_cases c on c.org_id=p_org_id and c.key=m.key and c.status='open' and not c.is_test
        and (c.site_code is null or c.site_code=any(m.sites)) limit 4) x),
      -- Whether the list of a team can hold anything for them.
      'leads',exists(select 1 from unnest(array['owner','admin']||array(select distinct s->>'escalate_role' from live cross join jsonb_array_elements(live.definition->'steps') s)) r
        where private.work_role_at(p_org_id,me,r,null))));
end $$;

-- Read current coverage even if a concurrent role change missed this case before it committed.
-- The case list supplies its grouped result. A single start checks just that case.
create function private.case_needs_staff(p_org uuid,p_case uuid,p_missing uuid[] default null) returns jsonb
language sql stable set search_path='' as $$
  select coalesce(jsonb_agg(jsonb_build_object('name_th',s->>'name_th','name_en',s->>'name_en') order by w.due_at,w.step_key),'[]')
  from public.work_items w cross join lateral private.workflow_step(w.case_id,w.step_key) s
  where w.org_id=p_org and w.case_id=p_case and w.status='queued' and not w.superseded
    and case when p_missing is not null then w.id=any(p_missing)
      else not exists(select 1 from private.work_people(w.org_id,array[w.role_key],w.site_code,w.only_user,w.not_user)) end
$$;

create function public.start_case(p_org_id uuid,p_key text,p_reference text,p_site_code text,p_facts jsonb,p_event_key text) returns jsonb
language plpgsql security definer set search_path='' as $$
declare me uuid:=private.work_caller(p_org_id); d record; result uuid; event text; c public.workflow_cases;
begin
  if me is null then raise exception 'work_forbidden' using errcode='42501'; end if;
  perform private.workflow_ensure(p_org_id);
  select f.paused,v.id,v.definition into d from public.workflow_definitions f join public.workflow_versions v on v.org_id=f.org_id and v.id=f.live_version_id
    where f.org_id=p_org_id and f.key=p_key and v.definition->>'trigger'='manual';
  if not found or (p_site_code is not null and not exists(select 1 from public.org_sites where org_id=p_org_id and site_code=p_site_code)) then
    raise exception 'work_not_found' using errcode='P0002';
  end if;
  -- Work without a site is open to a role everywhere, so a workspace with sites must name one.
  if (p_site_code is null and exists(select 1 from public.org_sites where org_id=p_org_id))
    or not exists(select 1 from unnest(private.workflow_starters(d.definition)) r where private.work_role_at(p_org_id,me,r,p_site_code)) then
    raise exception 'work_forbidden' using errcode='42501';
  end if;
  if d.paused then raise exception 'workflow_paused' using errcode='55000'; end if;
  if p_reference is null or p_reference !~ '^[A-Za-z0-9][A-Za-z0-9/_-]{0,39}$' or length(p_event_key)>200 then raise exception 'invalid_reference' using errcode='22023'; end if;
  -- A phone types an-1 where the wristband says AN-1: one admission, one case.
  p_reference:=upper(p_reference);
  -- Every fact must be answered; a missing "insured" is never guessed.
  if p_facts is null or jsonb_typeof(p_facts)<>'object'
    or array(select k from jsonb_object_keys(p_facts) k order by 1)<>array(select f->>'key' from jsonb_array_elements(d.definition->'facts') f order by 1)
    or exists(select 1 from jsonb_each(p_facts) f where jsonb_typeof(f.value)<>'boolean') then
    raise exception 'invalid_facts' using errcode='22023';
  end if;
  -- Scoped to the workflow and site the caller was just checked for, so a key says nothing about other sites.
  event:=p_key||':'||coalesce(p_site_code,'')||':'||coalesce(nullif(btrim(p_event_key),''),gen_random_uuid()::text);
  result:=private.workflow_open(p_org_id,d.id,p_site_code,p_reference,p_facts,event,me,now());
  if result is not null then return jsonb_build_object('created',true,'case_id',result,'needs_staff',private.case_needs_staff(p_org_id,result)); end if;
  select * into c from public.workflow_cases where org_id=p_org_id and key=p_key and site_code is not distinct from p_site_code and not is_test
    and ((status='open' and subject_id is null and reference=p_reference) or event_key=event)
    -- A cancelled form or a key for another admission cannot be rebound. Otherwise the open admission wins.
    order by (event_key=event and (status='cancelled' or reference is distinct from p_reference)) desc,(status='open') desc limit 1;
  -- The same event for another admission: never answer with someone else's case.
  if c.reference is distinct from p_reference then raise exception 'invalid_reference' using errcode='22023'; end if;
  if c.status='cancelled' then raise exception 'work_changed' using errcode='55000'; end if;
  if c.facts<>p_facts then raise exception 'case_facts_differ' using errcode='55000'; end if;
  -- A lost answer can be retried. Typing somebody else's number must not reveal their active steps.
  return jsonb_build_object('created',false,'case_id',c.id)||case when c.status='open' and c.opened_by=me
      and 'team'=any(private.case_rights(p_org_id,c.version_id,c.site_code,c.opened_by,me))
    then jsonb_build_object('needs_staff',private.case_needs_staff(p_org_id,c.id)) else '{}'::jsonb end;
end $$;

-- ── Cancelling a case ───────────────────────────────────────────────────────
-- A wrong amount or claim is still outstanding when the work goes back to the queue.
-- shortcut: the claim and money steps are known by their template keys; a second built-in workflow with money needs a mark in the definition.
create function private.case_progress(p_org uuid,p_case uuid) returns text
language sql stable security definer set search_path='' as $$
  select case when bool_or(step_key='collect' and (status='taken' or happened)) then 'money'
      when bool_or(step_key in ('send','record_reply') and happened) then 'claim'
      when bool_or(status='done' and outcome is not null) then 'started' else 'none' end
  from (select i.*, (status='done' and outcome is not null) or private.work_needs_settlement(i) as happened
    from public.work_items i where org_id=p_org and case_id=p_case) w
$$;
-- What the caller is to a case: head (ward head), money (supervises the payment step), team (started it, or holds a role of the workflow that the
-- starter holds too). An owner or admin stands in where the site has no head or supervisor. Decided on every call, so it ends with the role or the site.
create function private.case_rights(p_org uuid,p_version uuid,p_site text,p_opener uuid,p_user uuid) returns text[]
language sql stable security definer set search_path='' as $$
  select array_remove(array[
      case when private.work_role_at(p_org,p_user,'ward_head',p_site) then 'head'
        when a.admin and not exists(select 1 from private.work_people(p_org,array['ward_head'],p_site)) then 'cover_head' end,
      case when exists(select 1 from jsonb_array_elements(v.definition->'steps') s where s->>'key'='collect' and (private.work_role_at(p_org,p_user,s->>'escalate_role',p_site)
        or (a.admin and not exists(select 1 from private.work_people(p_org,array[s->>'escalate_role'],p_site))))) then 'money' end,
      case when exists(select 1 from unnest(private.workflow_starters(v.definition)) r where private.work_role_at(p_org,p_user,r,p_site)
        and (p_user=p_opener or (r not in ('owner','admin') and private.work_role_at(p_org,p_opener,r,p_site)))) then 'team' end],null)
  from public.workflow_versions v cross join (select private.work_admin_at(p_org,p_user,p_site) as admin) a where v.org_id=p_org and v.id=p_version
$$;
-- An open step of the case came to this owner or admin, so they see its number and answer for it.
create function private.case_escalated(p_org uuid,p_case uuid,p_user uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.work_items i where i.org_id=p_org and i.case_id=p_case and i.status in ('queued','taken') and private.work_escalated(i,p_user))
$$;
-- Null when someone with these rights may cancel a case this far, else the refusal.
create function private.case_refusal(p_rights text[],p_progress text) returns text
language sql immutable set search_path='' as $$
  select case when 'admin'=any(p_rights) or (p_progress='money' and 'money'=any(p_rights)) or (p_progress<>'money' and p_rights && array['head','cover_head'])
      or (p_progress='none' and 'team'=any(p_rights)) then null
    when not p_rights && array['head','team'] then 'work_not_found'
    when p_progress='money' then 'case_money_taken' else 'case_in_progress' end
$$;

-- shortcut: the newest 500 open cases; search on the server if one workspace ever has more open at once.
create function public.my_cases(p_org_id uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare me uuid:=private.work_caller(p_org_id);
begin
  if me is null then raise exception 'work_forbidden' using errcode='42501'; end if;
  return (with open as materialized (select * from public.workflow_cases where org_id=p_org_id and not is_test and subject_id is null
      -- A recent release can also supply a case code to the ward when no supervisor is assigned.
      and (status='open' or (status='done' and closed_at>now()-interval '1 day'))),
    -- The finished steps this person may reverse: who may is asked once for all that look alike, whether it still can be for each that is left.
    fin as materialized (select i,o.version_id from open o join public.work_items i on i.org_id=p_org_id and i.case_id=o.id and i.status='done' and i.outcome is not null and i.role_key is not null
      and (not i.superseded or i.superseded_by=i.id) and (o.status='open' or i.step_key='release')),
    may as materialized (select ids,private.work_head(one,me) or private.work_eligible(one,me) as numbered from (select array_agg((i).id) as ids,(array_agg(i))[1] as one from fin
        group by version_id,(i).step_key,(i).role_key,(i).site_code,(i).not_user,(i).triage,(i).due_at<=(i).done_at,(i).done_by=me) k
      where private.work_can_reverse(one,me) and not private.work_reverses_own(one,me)),
    back as materialized (select (f.i).case_id,bool_or(m.numbered) as numbered,jsonb_agg(jsonb_build_object('id',(f.i).id,'attempt',(f.i).attempt,'step_key',(f.i).step_key,'step_th',s.step->>'name_th','step_en',s.step->>'name_en',
          'name',(select nullif(btrim(full_name),'') from public.profiles where id=(f.i).done_by),'at',(f.i).done_at) order by (f.i).done_at desc,(f.i).id) as steps
      from may m cross join lateral unnest(m.ids) x(id) join fin f on (f.i).id=x.id cross join lateral (select private.workflow_step((f.i).case_id,(f.i).step_key) as step) s
      where private.work_reverse_refusal(f.i) is null group by (f.i).case_id),
    rights as materialized (select *,private.case_rights(p_org_id,version_id,site_code,opened_by,me) as base from (select distinct version_id,site_code,opened_by from open where status='open') x),
    receipts as materialized (select o.id from open o join fin f on (f.i).case_id=o.id
      where o.status='done' and o.key='discharge' and not o.restarted and (f.i).step_key='release'
        and me in (o.opened_by,(f.i).done_by) and private.work_role_at(p_org_id,me,(f.i).origin_role_key,o.site_code)
        and not exists(select 1 from private.work_supervisors(f.i) s where private.work_head(f.i,s))
        and private.work_reverse_refusal(f.i) is null),
    kinds as materialized (select * from private.work_kinds(p_org_id)),
    came as materialized (select i.case_id from public.work_items i where i.id in (select unnest(k.ids) from kinds k where private.work_escalated(k.one,me))),
    missing as (select i.case_id,array_agg(i.id) as ids from public.work_items i where i.id in (
      select unnest(k.ids) from kinds k where (k.one).status='queued' and not exists(
        select 1 from private.work_people(p_org_id,array[(k.one).role_key],(k.one).site_code,(k.one).only_user,(k.one).not_user)))
      group by i.case_id),
    mine as (select o.*,h.held,private.case_progress(p_org_id,o.id) as progress from open o left join rights r on o.status='open' and r.version_id=o.version_id
      and r.site_code is not distinct from o.site_code and r.opened_by is not distinct from o.opened_by
      cross join lateral (select coalesce(r.base,'{}')||case when o.id in (select case_id from came) then array['admin'] end
        ||case when o.id in (select id from receipts) then array['receipt'] end as held) h where h.held<>'{}' or o.id in (select case_id from back)),
    judged as (select m.*,case when status='open' then private.case_refusal(held,progress) else 'work_changed' end as refusal from mine m),
    shown as (select j.*,b.steps,b.numbered from (select *,refusal is null or 'head'=any(held) or 'receipt'=any(held) or ('team'=any(held) and opened_by=me) as listed from judged) j left join back b on b.case_id=j.id
      where j.listed or b.case_id is not null order by j.status='open' desc,j.opened_at desc,j.id limit 500)
    select jsonb_build_object('cases',coalesce(jsonb_agg(jsonb_build_object('id',s.id,'reference',case when s.listed or s.numbered then s.reference end,'workflow_th',d.name_th,'workflow_en',d.name_en,
        'site_code',s.site_code,'site_name',(select name from public.org_sites o where o.org_id=p_org_id and o.site_code=s.site_code),'opened_at',s.opened_at,'opened_by_name',(select nullif(btrim(full_name),'') from public.profiles where id=s.opened_by),
        'progress',s.progress,'held',(select count(distinct assignee) from public.work_items where org_id=p_org_id and case_id=s.id and status='taken'),
        'needs_staff',case when m.ids is not null and s.status='open' and s.listed and s.held && array['head','team'] then private.case_needs_staff(p_org_id,s.id,m.ids) else '[]'::jsonb end,
        'refusal',s.refusal,'closed_at',s.closed_at,'reversible',coalesce(s.steps,'[]')) order by s.status='open' desc,s.opened_at desc,s.id),'[]'))
      from shown s join public.workflow_definitions d on d.org_id=p_org_id and d.key=s.key left join missing m on m.case_id=s.id);
end $$;

create function public.cancel_case(p_org_id uuid,p_case_id uuid,p_reason text,p_progress text) returns jsonb
language plpgsql security definer set search_path='' as $$
declare me uuid:=private.work_caller(p_org_id); c public.workflow_cases; rights text[]; progress text; refusal text; w public.work_items;
begin
  select * into c from public.workflow_cases where me is not null and org_id=p_org_id and id=p_case_id and not is_test and subject_id is null;
  rights:=private.case_rights(p_org_id,c.version_id,c.site_code,c.opened_by,me)||case when private.case_escalated(p_org_id,c.id,me) then array['admin'] end;
  if rights is null or rights='{}' then raise exception 'work_not_found' using errcode='P0002'; end if;
  -- The lock of every other write. It may have waited for one, so everything below is read after it.
  update public.workflow_cases set revision=revision+1 where id=c.id returning * into c;
  if c.status='cancelled' and c.closed_by=me and c.cancel_reason=p_reason then return jsonb_build_object('case_id',c.id,'reference',c.reference); end if;
  progress:=private.case_progress(p_org_id,c.id);
  refusal:=private.case_refusal(rights,progress);
  if refusal='work_not_found' then raise exception 'work_not_found' using errcode='P0002'; end if;
  if c.status<>'open' then raise exception 'work_changed' using errcode='55000'; end if;
  if refusal is not null then raise exception '%',refusal using errcode='55000'; end if;
  -- Never end more than the person was shown.
  if progress is distinct from p_progress then raise exception 'work_changed' using errcode='55000'; end if;
  if p_reason is null or p_reason not in ('wrong_number','patient_stays','transferred','died','other') then raise exception 'invalid_reason' using errcode='22023'; end if;
  perform private.workflow_cancel(c.id,me,now(),p_reason);
  -- Whoever had the work, or sent the claim or took the money, hears it once each, also when their notifications are off.
  for w in update public.work_items i set tell_user=t.person from (
      select distinct on (p.person) x.id,p.person from public.work_items x cross join lateral (select case x.status when 'done' then x.done_by else x.assignee end as person) p
      where x.org_id=p_org_id and x.case_id=c.id and p.person<>me and private.work_eligible(x,p.person)
        and ((x.status='cancelled' and not x.superseded) or (x.status='done' and x.step_key in ('send','record_reply','collect')))
      order by p.person,x.status='cancelled' desc,x.done_at desc) t where i.id=t.id returning i.* loop
    perform private.notification_emit(p_org_id,w.tell_user,me,'work_cancelled','Work you had was cancelled. / งานของคุณถูกยกเลิก','/my-work',p_work_item=>w.id);
  end loop;
  return jsonb_build_object('case_id',c.id,'reference',c.reference);
end $$;

-- The same answer whatever the id, so it says nothing about other people's work.
create function public.confirm_cancelled_work(p_org_id uuid,p_id uuid,p_event_id uuid default null) returns jsonb
language plpgsql security definer set search_path='' as $$
declare me uuid:=private.work_caller(p_org_id); w public.work_items;
begin
  if me is null then raise exception 'work_forbidden' using errcode='42501'; end if;
  -- A later handover of the same item has its own notice. Recheck after waiting for a concurrent writer.
  perform 1 from public.workflow_cases c join public.work_items i on i.case_id=c.id
    where i.org_id=p_org_id and i.id=p_id and (i.tell_user=me or exists(
      select 1 from public.work_item_events e where e.id=p_event_id and e.work_item_id=i.id and e.from_user=me)) for update of c;
  if not found then return jsonb_build_object('id',p_id); end if;
  update public.work_items i set tell_user=nullif(tell_user,me) where org_id=p_org_id and id=p_id
    and ((p_event_id is null and tell_user=me) or exists(select 1 from private.work_moved(p_org_id,me) m
      where m.id=i.id and m.moved->>'event_id'=p_event_id::text)) returning * into w;
  -- The history keeps that they know; private.work_alerts_read ends the alert.
  if found then perform private.work_event(w,me,'seen',w.status,now()); end if;
  return jsonb_build_object('id',p_id);
end $$;

-- ── Grants ──────────────────────────────────────────────────────────────────
do $$ declare f regprocedure; begin
  for f in select p.oid::regprocedure from pg_proc p where p.pronamespace='private'::regnamespace and p.proname in (
    'workflow_templates','workflow_ensure','work_member','work_role_at','work_admin_at','work_people','workflow_step','workflow_runs','work_supervisors',
    'work_eligible','work_head','work_escalated','work_can_pass','work_candidates','work_kinds','work_alone','work_moved','work_team_json','work_undo_until','work_after','work_can_reverse','work_reverses_own','work_reverse_refusal','work_supervisor_role','work_reopen','work_can_act','work_can_watch','work_event','work_notify','work_requeue','workflow_expense_manager','workflow_advance','workflow_open',
    'work_needs_settlement','work_complete','workflow_cancel','work_alert_late','workflow_sync_expense','workflow_expense_changed','work_recheck','work_access_changed',
    'work_caller','work_item_json','work_handover','work_lock','work_hold','work_decided_here','work_answer','workflow_starters',
    'case_needs_staff','case_progress','case_rights','case_escalated','case_refusal') loop
    execute format('revoke all on function %s from public,anon,authenticated,service_role',f);
  end loop;
end $$;
revoke all on function public.my_work(uuid,boolean),public.team_work(uuid),public.take_work(uuid,uuid,integer),public.release_work(uuid,uuid,integer,boolean),public.release_all_work(uuid),
  public.hand_over_options(uuid,uuid),public.hand_over_work(uuid,uuid,uuid,uuid,integer),public.undo_work(uuid,uuid,boolean,integer),public.reverse_work(uuid,uuid,text,integer,text),public.return_work(uuid,uuid,integer),
  public.finish_work(uuid,uuid,text,text,integer),public.report_work_problem(uuid,uuid,text,integer),public.start_options(uuid),
  public.start_case(uuid,text,text,text,jsonb,text),public.my_cases(uuid),public.cancel_case(uuid,uuid,text,text),public.confirm_cancelled_work(uuid,uuid,uuid),
  public.fire_late_work() from public,anon,authenticated,service_role;
grant execute on function public.my_work(uuid,boolean),public.team_work(uuid),public.take_work(uuid,uuid,integer),public.release_work(uuid,uuid,integer,boolean),public.release_all_work(uuid),
  public.hand_over_options(uuid,uuid),public.hand_over_work(uuid,uuid,uuid,uuid,integer),public.undo_work(uuid,uuid,boolean,integer),public.reverse_work(uuid,uuid,text,integer,text),public.return_work(uuid,uuid,integer),
  public.finish_work(uuid,uuid,text,text,integer),public.report_work_problem(uuid,uuid,text,integer),public.start_options(uuid),
  public.start_case(uuid,text,text,text,jsonb,text),public.my_cases(uuid),public.cancel_case(uuid,uuid,text,text),public.confirm_cancelled_work(uuid,uuid,uuid) to authenticated;
grant execute on function public.fire_late_work() to ai_action_worker;
notify pgrst,'reload schema';
