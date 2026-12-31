-- Chat reminders, slice 1 of the acting desktop chat (owner, 2026-12-07).
-- The report scheduler gains a 'reminder' kind instead of a second scheduler: a 'once' cadence, a
-- timestamptz next run, and a validated {text} payload in report_filters. A reminder is delivered in-app
-- (a public.notifications 'agent_completed' row, which the /ws bus pushes to the desktop app's native
-- notification), never by email. obserpd claims and delivers as ai_action_worker with the existing lease.
-- The maker stores a reminder only by confirming the AI's proposal (save_reminder runs as the maker).

alter table public.report_schedules drop constraint report_schedules_report_kind_check;
alter table public.report_schedules add constraint report_schedules_report_kind_check
  check (report_kind in ('operational','financial','vat','wht','accountant_pack','year_end','support','reminder'));
alter table public.report_schedules drop constraint report_schedules_cadence_check;
alter table public.report_schedules add constraint report_schedules_cadence_check
  check (cadence in ('daily','weekly','monthly','once'));
alter table public.report_schedules add column next_run_at timestamptz;

-- Exactly {"text": "..."}: 1-200 characters, no control characters.
create function private.valid_reminder_payload(p jsonb)
returns boolean language sql immutable set search_path='' as $$
  select coalesce(jsonb_typeof(p)='object'
    and (select array_agg(k) from jsonb_object_keys(p) k)=array['text']
    and jsonb_typeof(p->'text')='string'
    and length(btrim(p->>'text')) between 1 and 200
    and p->>'text' !~ '[[:cntrl:]]', false);
$$;
revoke all on function private.valid_reminder_payload(jsonb) from public,anon,authenticated,service_role;

alter table public.report_schedules drop constraint report_schedules_filters_check;
alter table public.report_schedules add constraint report_schedules_filters_check check (
  case when report_kind='reminder' then private.valid_reminder_payload(report_filters) and cadence='once'
      and next_run_at is not null and recipient_ids=array[created_by]
    else private.valid_report_filters(report_kind,report_filters) and cadence<>'once' end);
create index report_schedules_reminders_due on public.report_schedules(next_run_at) where enabled and report_kind='reminder';

-- A reminder is the maker's own: report staff keep reading report definitions, not other people's reminders.
create policy report_schedules_own_reminders on public.report_schedules as restrictive for select to authenticated
  using (report_kind<>'reminder' or created_by=(select auth.uid()));
-- A reminder's delivery is its recipient's alone. Definer, because under the restrictive policy above a
-- subquery would not see someone else's reminder and would take it for a report.
create function private.is_reminder_schedule(p_schedule uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.report_schedules s where s.id=p_schedule and s.report_kind='reminder');
$$;
revoke all on function private.is_reminder_schedule(uuid) from public,anon,service_role;
grant execute on function private.is_reminder_schedule(uuid) to authenticated;
create policy report_deliveries_own_reminders on public.report_deliveries as restrictive for select to authenticated
  using (recipient_id=(select auth.uid()) or not private.is_reminder_schedule(schedule_id));
create or replace function private.erp_own_report_schedules(p_org uuid)
returns table(id uuid,org_id uuid,created_by uuid,name text,report_kind text,cadence text)
language sql stable security definer set search_path='' as $$
  select s.id,s.org_id,s.created_by,s.name,s.report_kind,s.cadence from public.report_schedules s
  where s.org_id=p_org and s.created_by=(select auth.uid()) and s.report_kind<>'reminder'
    and (select private.session_assurance_allowed()) and private.workspace_sso_allowed(p_org)
    and private.erp_scope_allows(p_org,'{reports}','access','{}','{}')
$$;

-- Who may keep a reminder, checked when it is saved and again when it fires: an active member who may
-- receive AI notifications (notifications and assistant modules), whose account is not banned or deleted.
create function private.reminder_allowed(p_org uuid,p_user uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select private.mobile_push_allowed(p_org,p_user,'agent_completed')
    and exists(select 1 from auth.users u where u.id=p_user and u.deleted_at is null and (u.banned_until is null or u.banned_until<=now()));
$$;
revoke all on function private.reminder_allowed(uuid,uuid) from public,anon,authenticated,service_role;

-- obserpd switches to this role for one call (like kb_indexer); no API identity is granted it.
do $$ begin
  if not exists (select 1 from pg_roles where rolname='ai_action_worker') then
    create role ai_action_worker nologin noinherit nosuperuser nocreatedb nocreaterole noreplication nobypassrls;
  end if;
  if exists (select 1 from pg_roles where rolname='boombignose_rest') then grant ai_action_worker to boombignose_rest; end if;
end $$;
grant usage on schema public to ai_action_worker;

-- The maker confirms the AI's proposal. p_id is the proposal's UUID, so a retried confirmation stores one reminder.
create function public.save_reminder(p_org_id uuid,p_id uuid,p_text text,p_at timestamptz)
returns uuid language plpgsql security definer set search_path='' as $$
declare me uuid:=auth.uid(); result uuid; due_day date:=(p_at at time zone 'Asia/Bangkok')::date;
begin
  if me is null or not private.session_assurance_allowed() or not private.reminder_allowed(p_org_id,me) then
    raise exception 'Reminders require AI assistant access' using errcode='42501';
  end if;
  if p_id is null or p_at is null or p_at<now()-interval '5 minutes' or p_at>now()+interval '366 days'
    or not private.valid_reminder_payload(jsonb_build_object('text',p_text)) then
    raise exception 'Invalid reminder' using errcode='22023';
  end if;
  insert into public.report_schedules(id,org_id,created_by,name,report_kind,report_filters,cadence,starts_on,next_run_on,next_run_at,recipient_ids,lang)
    values(p_id,p_org_id,me,'Reminder','reminder',jsonb_build_object('text',btrim(p_text)),'once',due_day,due_day,p_at,array[me],'th')
    on conflict (id) do nothing returning id into result;
  if result is null then
    if exists(select 1 from public.report_schedules where id=p_id and org_id=p_org_id and created_by=me and report_kind='reminder') then return p_id; end if;
    raise exception 'Reminder not found' using errcode='42501';
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,me,'agent_tool',p_id,'confirmed','Confirmed an AI reminder',
      jsonb_build_object('tool','propose_reminder','result','confirmed','remind_at',p_at));
  return p_id;
end;
$$;
revoke all on function public.save_reminder(uuid,uuid,text,timestamptz) from public,anon,service_role;
grant execute on function public.save_reminder(uuid,uuid,text,timestamptz) to authenticated;

create function public.cancel_reminder(p_org_id uuid,p_id uuid)
returns boolean language plpgsql security definer set search_path='' as $$
declare me uuid:=auth.uid();
begin
  if me is null or not private.is_org_member(p_org_id) then raise exception 'Reminder not found' using errcode='42501'; end if;
  update public.report_schedules set enabled=false,archived_at=now()
    where id=p_id and org_id=p_org_id and created_by=me and report_kind='reminder' and archived_at is null;
  if not found then raise exception 'Reminder not found' using errcode='P0002'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,me,'agent_tool',p_id,'cancelled','Cancelled an AI reminder',jsonb_build_object('tool','propose_reminder','result','cancelled'));
  return true;
end;
$$;
revoke all on function public.cancel_reminder(uuid,uuid) from public,anon,service_role;
grant execute on function public.cancel_reminder(uuid,uuid) to authenticated;

-- The caller's own reminders, newest first. missed = it fired more than two minutes late (the app was closed).
create function public.my_reminders(p_org_id uuid)
returns jsonb language sql stable security definer set search_path='' as $$
  select coalesce(jsonb_agg(r order by r.remind_at desc),'[]'::jsonb) from (
    select s.id,s.report_filters->>'text' as text,s.next_run_at as remind_at,d.sent_at,
      case when s.archived_at is not null then 'cancelled'
        when d.status='sent' and d.sent_at>s.next_run_at+interval '2 minutes' then 'missed'
        when d.status='sent' then 'sent'
        when d.status in ('skipped','failed') then 'not_sent'
        else 'pending' end as status
    from public.report_schedules s
    left join public.report_deliveries d on d.schedule_id=s.id
    where s.org_id=p_org_id and s.created_by=(select auth.uid()) and s.report_kind='reminder'
      and private.is_org_member(p_org_id)
    order by s.next_run_at desc limit 200) r;
$$;
revoke all on function public.my_reminders(uuid) from public,anon,service_role;
grant execute on function public.my_reminders(uuid) to authenticated;

-- The claim body of 20261119110000 with a kind filter and the reminder rules: a reminder is due at its
-- next_run_at, queues once, and is re-checked against private.reminder_allowed instead of report access.
create function public.claim_report_deliveries(p_kinds text[])
returns jsonb language plpgsql security definer set search_path='' as $$
declare s public.report_schedules; d public.report_deliveries; today date:=(now() at time zone 'Asia/Bangkok')::date; result jsonb:='[]'; allowed boolean;
begin
  if p_kinds is null or cardinality(p_kinds)=0 then raise exception 'Invalid kinds' using errcode='22023'; end if;
  if pg_catalog.current_setting('role',true)='ai_action_worker' and p_kinds<>array['reminder'] then
    raise exception 'The AI worker claims reminders only' using errcode='42501';
  end if;
  for s in select * from public.report_schedules rs where rs.enabled and rs.archived_at is null and rs.report_kind=any(p_kinds)
    and case when rs.report_kind='reminder'
      then rs.next_run_at<=now() and not exists(select 1 from public.report_deliveries x where x.schedule_id=rs.id)
      else rs.next_run_on<=today and now()>=(rs.next_run_on+time '09:00') at time zone 'Asia/Bangkok' end
    order by rs.next_run_on,rs.id limit 50 for update skip locked
  loop
    insert into public.report_deliveries(schedule_id,org_id,recipient_id,occurrence,schedule_revision)
      select s.id,s.org_id,u,s.next_run_on,s.revision from unnest(s.recipient_ids) u on conflict do nothing;
    -- Missed periods coalesce into one current report, not an email backlog.
    if s.cadence<>'once' then
      update public.report_schedules set next_run_on=private.next_report_date(s.starts_on,s.cadence,today) where id=s.id;
    end if;
  end loop;
  for d in select rd.* from public.report_deliveries rd join public.report_schedules k on k.id=rd.schedule_id
    where rd.status in ('pending','sending','retry') and k.report_kind=any(p_kinds)
    and rd.next_attempt_at<=now() and (rd.lease_until is null or rd.lease_until<=now())
    order by rd.next_attempt_at,rd.id limit 20 for update of rd skip locked
  loop
    if d.attempts>=3 or d.first_attempt_at<=now()-interval '23 hours' then
      update public.report_deliveries set status='failed',payload=null,recipient_address=null,last_error='Retry limit or safe retry window reached',lease_token=null,lease_until=null where id=d.id;
      continue;
    end if;
    select * into s from public.report_schedules where id=d.schedule_id;
    allowed:=case when s.report_kind='reminder' then private.reminder_allowed(s.org_id,s.created_by)
      else private.report_definition_member(s.org_id,s.created_by,s.report_kind,true) and private.report_definition_member(s.org_id,d.recipient_id,s.report_kind) end;
    if not s.enabled or s.archived_at is not null or d.schedule_revision<>s.revision or not(d.recipient_id=any(s.recipient_ids)) or not allowed then
      update public.report_deliveries set status='skipped',payload=null,recipient_address=null,last_error='Schedule paused or report access revoked',lease_token=null,lease_until=null where id=d.id;
      if s.report_kind='reminder' and s.archived_at is null then
        insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
          values(s.org_id,s.created_by,'agent_tool',s.id,'skipped','An AI reminder did not fire: the maker no longer has access',jsonb_build_object('tool','propose_reminder','result','skipped'));
      end if;
      continue;
    end if;
    update public.report_deliveries set status='sending',attempts=attempts+1,first_attempt_at=coalesce(first_attempt_at,now()),
      lease_token=gen_random_uuid(),lease_until=now()+interval '5 minutes' where id=d.id returning * into d;
    result:=result||jsonb_build_array(jsonb_build_object('id',d.id,'orgId',d.org_id,'leaseToken',d.lease_token,'occurrence',d.occurrence,'name',s.name,'lang',s.lang,'hasPayload',d.payload is not null,'orgName',(select name from public.organizations where id=s.org_id),'reportOn',d.report_on,'reportKind',s.report_kind,'format',s.attachment_format,'filters',case when s.report_kind='reminder' then null else s.report_filters end));
  end loop;
  return result;
end;
$$;
revoke all on function public.claim_report_deliveries(text[]) from public,anon,authenticated;
grant execute on function public.claim_report_deliveries(text[]) to service_role,ai_action_worker;

-- The email worker's call keeps its meaning: report kinds only.
create or replace function public.claim_report_deliveries()
returns jsonb language sql security definer set search_path='' as $$
  select public.claim_report_deliveries(array['operational','financial','vat','wht','accountant_pack','year_end','support']);
$$;

-- Fires one leased reminder: re-checks the maker, writes the in-app notification, finishes the delivery and
-- audits it in one transaction, so a lease that expires after a crash cannot notify twice.
create function public.deliver_reminder(p_id uuid,p_lease uuid)
returns jsonb language plpgsql security definer set search_path='' as $$
declare d public.report_deliveries; s public.report_schedules; late boolean; nid uuid;
begin
  select * into d from public.report_deliveries where id=p_id and lease_token=p_lease and status='sending' and lease_until>now() for update;
  if not found then return null; end if;
  select * into s from public.report_schedules where id=d.schedule_id for share;
  if s.report_kind<>'reminder' then raise exception 'Not a reminder' using errcode='22023'; end if;
  if not s.enabled or s.archived_at is not null or d.schedule_revision<>s.revision or not private.reminder_allowed(s.org_id,s.created_by) then
    update public.report_deliveries set status='skipped',last_error='Reminder cancelled or access removed',lease_token=null,lease_until=null where id=d.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(s.org_id,s.created_by,'agent_tool',s.id,'skipped','An AI reminder did not fire: cancelled or access removed',jsonb_build_object('tool','propose_reminder','result','skipped'));
    return jsonb_build_object('status','skipped');
  end if;
  late:=now()>s.next_run_at+interval '2 minutes';
  insert into public.notifications(org_id,recipient_id,event,message,link)
    values(s.org_id,s.created_by,'agent_completed',left(case when late then 'เตือนที่เลยเวลา: ' else 'เตือนความจำ: ' end||(s.report_filters->>'text'),500),'/reminders')
    returning id into nid;
  perform public.finish_report_delivery(d.id,p_lease,true);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(s.org_id,s.created_by,'agent_tool',s.id,case when late then 'missed' else 'fired' end,'An AI reminder fired',
      jsonb_build_object('tool','propose_reminder','result',case when late then 'missed' else 'fired' end,'notification_id',nid));
  return jsonb_build_object('status',case when late then 'missed' else 'sent' end,'notificationId',nid,'orgId',s.org_id,'userId',s.created_by);
end;
$$;
revoke all on function public.deliver_reminder(uuid,uuid) from public,anon,authenticated;
grant execute on function public.deliver_reminder(uuid,uuid) to service_role,ai_action_worker;

-- obserpd records the tool calls that do not reach the database as the maker (staged, refused, rejected).
create function public.record_agent_tool_call(p_org_id uuid,p_actor uuid,p_tool text,p_result text,p_summary text,p_entity uuid default null)
returns void language plpgsql security definer set search_path='' as $$
begin
  if p_org_id is null or p_tool is null or p_tool!~'^[a-z_]{1,64}$' or p_result is null or p_result not in ('staged','refused','rejected')
    or p_summary is null or length(btrim(p_summary)) not between 1 and 300 then
    raise exception 'Invalid agent tool record' using errcode='22023';
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,p_actor,'agent_tool',p_entity,p_result,btrim(p_summary),jsonb_build_object('tool',p_tool,'result',p_result));
end;
$$;
revoke all on function public.record_agent_tool_call(uuid,uuid,text,text,text,uuid) from public,anon,authenticated;
grant execute on function public.record_agent_tool_call(uuid,uuid,text,text,text,uuid) to service_role,ai_action_worker;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.table_name,c.column_name,'personal','unverified',true
from information_schema.columns c
where c.table_schema='public' and c.table_name='report_schedules' and c.column_name='next_run_at'
  and not exists(select 1 from public.privacy_classification p where p.table_name=c.table_name and p.column_name=c.column_name);
