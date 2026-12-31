-- Personal, read-only assistant digests. No invocation, arbitrary payload, external delivery or tool token.
-- save_reminder and cancel_reminder run as the maker. The report table's broad mapping otherwise
-- demands report staff privileges for a member's own one-shot. Keep create/edit guards for both rows.
do $$
declare original text:=pg_get_functiondef('private.module_for_table(text,jsonb)'::regprocedure);
 marker text:=$m$    when p_table in ('report_schedules') then 'reports'$m$;
begin
 if position(marker in original)=0 then raise exception 'Review changed report module mapping'; end if;
 execute replace(original,marker,$m$    when p_table='report_schedules' and p_row->>'report_kind'='reminder'
      and p_row->>'cadence'='once' and p_row->>'created_by'=auth.uid()::text
      and p_row->'recipient_ids'=jsonb_build_array(auth.uid()) then 'assistant'
$m$||marker);
end $$;

create table private.ai_routines (
 id uuid primary key,
 org_id uuid not null,
 user_id uuid not null,
 bot_id uuid not null,
 content text not null check (length(content) between 1 and 100 and content=btrim(content) and content !~ '[[:cntrl:]]'),
 kind text not null check (kind in ('briefing','approvals','due')),
 cadence text not null check (cadence in ('once','daily','weekdays','weekly')),
 revision uuid not null default gen_random_uuid(),
 first_run_at timestamptz not null,
 next_run_at timestamptz not null,
 last_run_at timestamptz,
 retry_at timestamptz,
 enabled boolean not null default true,
 cancelled_at timestamptz,
 unique(org_id,user_id,id),
 foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade,
 foreign key(org_id,bot_id) references public.ai_bots(org_id,id) on delete cascade
);
alter table private.ai_routines enable row level security;
alter table private.ai_routines force row level security;
revoke all on private.ai_routines from public,anon,authenticated,service_role,ai_action_worker;
create trigger ai_routine_content before insert or update of content on private.ai_routines for each row execute function private.validate_agent_memory_content();
create index ai_routines_bot on private.ai_routines(org_id,bot_id);
create index ai_routines_due on private.ai_routines(greatest(next_run_at,retry_at),id) where enabled;

-- The notification is the durable delivery. Preserve the original slot even if the daemon woke late.
alter table public.notifications
 add column ai_routine_id uuid,
 add column ai_routine_due_at timestamptz,
 add check ((ai_routine_id is null)=(ai_routine_due_at is null)),
 add foreign key(org_id,recipient_id,ai_routine_id) references private.ai_routines(org_id,user_id,id) on delete cascade;
create unique index ai_routine_delivery on public.notifications(ai_routine_id,ai_routine_due_at) where ai_routine_id is not null;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
 values('notifications','ai_routine_id','personal','unverified',true),('notifications','ai_routine_due_at','personal','unverified',true);

create function private.require_ai_inbox(p_org uuid) returns void
language plpgsql stable security definer set search_path='' as $$
begin
 if auth.uid() is null or p_org is null or not (p_org=any(private.member_org_ids()))
   or not private.reminder_allowed(p_org,auth.uid()) then raise insufficient_privilege; end if;
end $$;
revoke all on function private.require_ai_inbox(uuid) from public,anon,service_role;
grant execute on function private.require_ai_inbox(uuid) to authenticated;

-- A custom role's ERP tab does not itself grant data access. Source RLS still checks each row.
create function private.ai_inbox_erp_user(p_org uuid,p_user uuid) returns boolean
language sql stable security definer set search_path='' as $$
 select private.governance_role(p_org,p_user)='owner' or coalesce(bool_or(r.allowed_tabs ? 'erp'),true)
 from public.org_user_custom_roles a join public.org_custom_roles r on (r.org_id,r.id)=(a.org_id,a.custom_role_id)
 where a.org_id=p_org and a.user_id=p_user;
$$;
revoke all on function private.ai_inbox_erp_user(uuid,uuid) from public,anon,authenticated,service_role;
create function private.ai_inbox_erp(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
 select private.ai_inbox_erp_user(p_org,auth.uid());
$$;
revoke all on function private.ai_inbox_erp(uuid) from public,anon,service_role;
grant execute on function private.ai_inbox_erp(uuid) to authenticated;

create function private.my_ai_routine_ids() returns uuid[]
language sql stable security definer set search_path='' as $$
 select array(select s.id from private.ai_routines s join public.ai_bots b on (b.org_id,b.id)=(s.org_id,s.bot_id)
  where s.user_id=(select auth.uid()) and s.cancelled_at is null and b.archived_at is null
    and b.id=any((select private.ai_bot_access_ids('read'))::uuid[]));
$$;
revoke all on function private.my_ai_routine_ids() from public,anon,service_role;
grant execute on function private.my_ai_routine_ids() to authenticated;
create policy ai_inbox_current_bot on public.notifications as restrictive for all to authenticated
 using(ai_routine_id is null or ai_routine_id=any((select private.my_ai_routine_ids())::uuid[]));

create function public.my_ai_routines(p_org_id uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
begin
 perform private.require_ai_inbox(p_org_id);
 return (select coalesce(jsonb_agg(jsonb_strip_nulls(to_jsonb(r)) order by r.enabled desc,r.next_run_at,r.id),'[]')
   from (select id,revision,bot_id,content as title,kind,cadence,next_run_at,last_run_at,enabled from private.ai_routines
     where org_id=p_org_id and user_id=auth.uid() and id=any((select private.my_ai_routine_ids())::uuid[])) r);
end $$;

create function public.save_ai_routine(p_org_id uuid,p_id uuid,p_bot_id uuid,p_title text,p_kind text,p_cadence text,p_next_run_at timestamptz,p_revision uuid default null)
returns void language plpgsql security definer set search_path='' as $$
declare me uuid:=auth.uid(); existing private.ai_routines;
begin
 perform private.require_ai_inbox(p_org_id);
 if not exists(select from public.ai_bots where org_id=p_org_id and id=p_bot_id and archived_at is null
           and id=any((select private.ai_bot_access_ids('read'))::uuid[])) then raise insufficient_privilege; end if;
 if p_id is null or p_title is null or p_title<>btrim(p_title) or length(p_title) not between 1 and 100 or p_title ~ '[[:cntrl:]]'
   or p_kind is null or p_kind not in ('briefing','approvals','due')
   or p_cadence is null or p_cadence not in ('once','daily','weekdays','weekly')
   or p_next_run_at is null or p_next_run_at>now()+interval '366 days'
   or (p_cadence='weekdays' and extract(isodow from p_next_run_at at time zone 'Asia/Bangkok')>5)
 then raise invalid_parameter_value; end if;
 if p_revision is not null then
   -- Serialize edits with delivery. A worker advancing this row invalidates an open form.
   select * into existing from private.ai_routines where id=p_id and org_id=p_org_id and user_id=me
     and bot_id=p_bot_id and cancelled_at is null for update;
   if not found then raise insufficient_privilege; end if;
   if existing.revision<>p_revision then raise unique_violation; end if;
   if p_next_run_at<=clock_timestamp() or (existing.cadence='once' and existing.last_run_at is not null)
     then raise invalid_parameter_value; end if;
   update private.ai_routines set content=p_title,kind=p_kind,cadence=p_cadence,
     first_run_at=p_next_run_at,next_run_at=p_next_run_at,retry_at=null,revision=gen_random_uuid(),
     last_run_at=case when p_cadence<>'once' then last_run_at end
     where id=existing.id;
   return;
 end if;
 insert into private.ai_routines(id,org_id,user_id,bot_id,content,kind,cadence,first_run_at,next_run_at)
 values(p_id,p_org_id,me,p_bot_id,p_title,p_kind,p_cadence,p_next_run_at,p_next_run_at)
 on conflict(id) do nothing;
 if found then
   if p_next_run_at<=now() then raise invalid_parameter_value; end if;
   return;
 end if;
 select * into existing from private.ai_routines where id=p_id and org_id=p_org_id and user_id=me;
 if not found then raise insufficient_privilege; end if;
 if existing.cancelled_at is not null or (existing.bot_id,existing.content,existing.kind,existing.cadence,existing.first_run_at)
  is distinct from (p_bot_id,p_title,p_kind,p_cadence,p_next_run_at) then raise unique_violation; end if;
end $$;

-- Advance in one step over missed occurrences. Bangkok has a fixed offset; keep the local wall clock.
create function private.next_ai_routine_at(cadence text,slot timestamptz,as_of timestamptz) returns timestamptz
language plpgsql immutable strict set search_path='' as $$
declare period interval:=case when cadence='weekly' then interval '168 hours' else interval '24 hours' end;
 candidate timestamptz; weekday int;
begin
 if slot>as_of then return slot; end if;
 if cadence='once' then return null; end if;
 candidate:=slot+period*(1+floor(extract(epoch from as_of-slot)/extract(epoch from period)));
 weekday:=extract(isodow from candidate at time zone 'Asia/Bangkok');
 if cadence='weekdays' and weekday>5 then candidate:=candidate+interval '24 hours'*(8-weekday); end if;
 return candidate;
end $$;
revoke all on function private.next_ai_routine_at(text,timestamptz,timestamptz) from public,anon,authenticated,service_role;

create function public.set_ai_routine_state(p_org_id uuid,p_id uuid,p_enabled boolean) returns void
language plpgsql security definer set search_path='' as $$
declare s private.ai_routines; next_slot timestamptz;
begin
 perform private.require_ai_inbox(p_org_id);
 if p_enabled is null then raise invalid_parameter_value; end if;
 select * into s from private.ai_routines where org_id=p_org_id and user_id=auth.uid() and id=p_id
   and id=any((select private.my_ai_routine_ids())::uuid[]) for update;
 if not found or s.cancelled_at is not null then raise insufficient_privilege; end if;
 if s.enabled=p_enabled then return; end if;
 next_slot:=case when p_enabled then private.next_ai_routine_at(s.cadence,s.next_run_at,now()) else s.next_run_at end;
 if next_slot is null or (p_enabled and s.cadence='once' and s.last_run_at is not null) then raise invalid_parameter_value; end if;
 update private.ai_routines set revision=gen_random_uuid(),enabled=p_enabled,next_run_at=next_slot,retry_at=null where id=s.id;
end $$;

create function public.cancel_ai_routine(p_org_id uuid,p_id uuid) returns void
language plpgsql security definer set search_path='' as $$
begin
 perform private.require_ai_inbox(p_org_id);
 update private.ai_routines set revision=gen_random_uuid(),enabled=false,cancelled_at=coalesce(cancelled_at,now())
 where org_id=p_org_id and user_id=auth.uid() and id=p_id and bot_id=any((select private.ai_bot_access_ids('read'))::uuid[]);
 if not found then raise insufficient_privilege; end if;
end $$;

-- No writer-provided URL leaves the center. Definer helpers above only expose the caller's schedules.
create function public.ai_inbox(p_org_id uuid,p_assistant_only boolean) returns jsonb
language plpgsql stable security invoker set search_path='' as $$
declare me uuid:=auth.uid(); erp boolean:=p_assistant_only is false and private.ai_inbox_erp(p_org_id);
begin
 perform private.require_ai_inbox(p_org_id);
 return (with routines as (
    select (x->>'id')::uuid as id,x->>'bot_id' as bot_id from jsonb_array_elements(public.my_ai_routines(p_org_id)) x
  ), items(id,kind,title,created_at,due_at,read_at,event,link,bot_id,routine_id) as (
    (select n.id,case when r.id is null then 'notification' else 'routine' end,n.message,n.created_at,n.ai_routine_due_at,n.read_at,n.event,
      case when r.id is not null then '/ai?bot_id='||r.bot_id||'&routine_id='||r.id
       when n.link='/reminders' then '/reminders' when n.event in ('agent_completed','approval_requested') then '/ai' end,
      r.bot_id,r.id
    from public.notifications n left join routines r on r.id=n.ai_routine_id
    where n.org_id=p_org_id and n.recipient_id=me and (erp or (n.event='agent_completed' and (n.link='/reminders' or r.id is not null)))
    order by n.read_at nulls first,n.created_at desc,n.id limit 200)
    union all
    select (x->>'id')::uuid,'reminder',x->>'text',(x->>'remind_at')::timestamptz,(x->>'remind_at')::timestamptz,
      null,null,'/reminders',null,null from jsonb_array_elements(public.my_reminders(p_org_id)) x where x->>'status'='pending'
    union all
    (select id,'work',title,created_at,due_date::timestamp at time zone 'Asia/Bangkok',null,'ticket_assigned',null,null,null
      from public.tickets where erp and org_id=p_org_id and assignee=me and not done order by due_date,created_at desc,id limit 100)
    union all
    (select id,'work',coalesce(nullif(left(btrim(body),160),''),type::text),created_at,due_date::timestamp at time zone 'Asia/Bangkok',
      null,'work_assigned',null,null,null from public.activities where erp and org_id=p_org_id and owner=me and not done
      order by due_date,created_at desc,id limit 100)
  )
  select coalesce(jsonb_agg(jsonb_strip_nulls(to_jsonb(i)) order by read_at nulls first,due_at,created_at desc,id),'[]') from items i);
end $$;

create function public.read_ai_inbox(p_org_id uuid,p_id uuid,p_assistant_only boolean) returns void
language plpgsql security invoker set search_path='' as $$
begin
 perform private.require_ai_inbox(p_org_id);
 update public.notifications set read_at=coalesce(read_at,now())
 where org_id=p_org_id and recipient_id=auth.uid() and id=p_id
   and ((p_assistant_only is false and private.ai_inbox_erp(p_org_id))
        or (event='agent_completed' and (link='/reminders' or ai_routine_id is not null)));
 if not found then raise insufficient_privilege; end if;
end $$;

revoke all on function public.ai_inbox(uuid,boolean), public.read_ai_inbox(uuid,uuid,boolean), public.my_ai_routines(uuid),
 public.save_ai_routine(uuid,uuid,uuid,text,text,text,timestamptz,uuid), public.set_ai_routine_state(uuid,uuid,boolean),
 public.cancel_ai_routine(uuid,uuid) from public,anon,service_role;
grant execute on function public.ai_inbox(uuid,boolean), public.read_ai_inbox(uuid,uuid,boolean), public.my_ai_routines(uuid),
 public.save_ai_routine(uuid,uuid,uuid,text,text,text,timestamptz,uuid), public.set_ai_routine_state(uuid,uuid,boolean),
 public.cancel_ai_routine(uuid,uuid) to authenticated;

-- An unattended worker has no JWT or session. Specialize the canonical read query (100505) for
-- one active recipient, retaining its user, role, branch, department and custom-role restrictions.
do $$
declare body text:=(select prosrc from pg_proc where oid='private.ai_bot_access_ids(text)'::regprocedure);
begin
 if position('private.member_org_ids()' in body)=0 or position('auth.uid()' in body)=0 or position('case p_mode' in body)=0
 then raise exception 'Review changed bot ACL before enabling routines'; end if;
 body:=replace(replace(body,'private.member_org_ids()','array[p_org]'),'private.ai_bot_publisher_org_ids()','array[]::uuid[]');
 body:=replace(replace(body,'auth.uid()','p_user'),'case p_mode','case ''read''::text');
 execute format('create function private.ai_routine_bot_ids(p_org uuid,p_user uuid) returns uuid[]
    language sql stable security invoker set search_path='''' as %L',body);
end $$;
revoke all on function private.ai_routine_bot_ids(uuid,uuid) from public,anon,authenticated,service_role;

-- A failed or interrupted batch rejoins behind already-ready work without consuming its slot.
create function public.due_ai_routines() returns table(id uuid,org_id uuid,user_id uuid,kind text)
language sql volatile security definer set search_path='' as $$
 with batch as (
   select s.id from private.ai_routines s
   where s.enabled and greatest(s.next_run_at,s.retry_at)<=now()
   order by greatest(s.next_run_at,s.retry_at),s.id limit 32 for update skip locked
 )
 update private.ai_routines s set retry_at=now()+interval '1 minute'
 from batch where s.id=batch.id returning s.id,s.org_id,s.user_id,s.kind;
$$;

-- The daemon supplies only the number of pending proposals made by this recipient. Names, prompt
-- text and proposal payloads stay out of notification cards, logs and background tasks.
create function public.deliver_ai_routine(p_id uuid,p_org_id uuid,p_user_id uuid,p_approvals int,p_harness boolean,p_reminder_approvals int)
returns boolean language plpgsql security definer set search_path='' as $$
declare s private.ai_routines; next_slot timestamptz; reminders int; unread int; digest text; deliver boolean;
begin
 select * into s from private.ai_routines where id=p_id and org_id=p_org_id and user_id=p_user_id
   and enabled and cancelled_at is null and next_run_at<=now() for update skip locked;
 if not found then return false; end if;
 -- A due-only claim can be edited into a briefing before delivery.
 if s.kind<>'due' and p_approvals is null then return false; end if;
 if not private.reminder_allowed(s.org_id,s.user_id)
    or not exists(select from auth.users u where u.id=s.user_id and coalesce(u.raw_app_meta_data->>'obserp_must_change_password','false')<>'true')
    or not exists(select from public.ai_bots b where b.org_id=s.org_id and b.id=s.bot_id and b.archived_at is null
       and b.id=any((select private.ai_routine_bot_ids(s.org_id,s.user_id))::uuid[])) then
    update private.ai_routines set revision=gen_random_uuid(),enabled=false where id=s.id;
    return false;
 end if;
 deliver:=private.notification_choice(s.org_id,s.user_id,'agent_completed','in_app');
 if deliver then
   select count(*) into reminders from public.report_schedules r where r.org_id=s.org_id and r.created_by=s.user_id
      and r.report_kind='reminder' and r.enabled and r.archived_at is null and r.next_run_at<=now()+interval '24 hours'
      and not exists(select from public.report_deliveries d where d.schedule_id=r.id and d.status in ('sent','failed','skipped'));
   select count(*) into unread from public.notifications n where n.org_id=s.org_id and n.recipient_id=s.user_id
      and n.read_at is null and n.event='agent_completed' and n.link='/reminders';
   if not private.ai_inbox_erp_user(s.org_id,s.user_id) then p_approvals:=p_reminder_approvals; end if;
   digest:=case
    when s.kind='due' then format('เตือนใน 24 ชม. %s · แจ้งเตือนที่ยังไม่อ่าน %s',reminders,unread)
    when s.kind='approvals' and p_harness is false then format('คำขอของฉันรออนุมัติ %s',p_approvals)
    when p_harness is false then format('รออนุมัติ %s · เตือนใน 24 ชม. %s · ยังไม่อ่าน %s',p_approvals,reminders,unread)
    else format('เตือนใน 24 ชม. %s · ยังไม่อ่าน %s',reminders,unread) end;
   insert into public.notifications(org_id,recipient_id,event,message,link,ai_routine_id,ai_routine_due_at)
    values(s.org_id,s.user_id,'agent_completed',s.content||' · '||digest,'/ai?bot_id='||s.bot_id||'&routine_id='||s.id,s.id,s.next_run_at);
 end if;
 next_slot:=private.next_ai_routine_at(s.cadence,s.next_run_at,now());
 update private.ai_routines set revision=gen_random_uuid(),last_run_at=now(),retry_at=null,enabled=next_slot is not null,next_run_at=coalesce(next_slot,next_run_at) where id=s.id;
 return deliver;
end $$;
revoke all on function public.due_ai_routines(), public.deliver_ai_routine(uuid,uuid,uuid,int,boolean,int) from public,anon,authenticated,service_role;
grant execute on function public.due_ai_routines(), public.deliver_ai_routine(uuid,uuid,uuid,int,boolean,int) to ai_action_worker;
