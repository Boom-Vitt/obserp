-- #366 follow-up: ticket-board assignments use the same advisory triage as project tasks.
-- task_id now identifies the routed work item and source names its table, so the existing API, revision checks,
-- guardrails, member budgets, owner overrides and override audit cover both sources. Routing still executes nothing.

alter table public.work_routing add column source text not null default 'project_task' check(source in ('project_task','ticket'));
alter table public.work_routing drop constraint work_routing_task_id_fkey;
alter table public.work_routing add column project_task_id uuid generated always as (case when source='project_task' then task_id end) stored;
alter table public.work_routing add column ticket_id uuid generated always as (case when source='ticket' then task_id end) stored;
-- Tenant-consistent links: a routing row can only describe a work item in its own workspace.
alter table public.work_routing
  add constraint work_routing_project_task_fkey foreign key(org_id,project_task_id) references public.project_tasks(org_id,id) on delete cascade,
  add constraint work_routing_ticket_fkey foreign key(org_id,ticket_id) references public.tickets(org_id,id) on delete cascade,
  add constraint work_routing_source_key unique(task_id,source);
create index work_routing_project_task_idx on public.work_routing(org_id,project_task_id);
create index work_routing_ticket_idx on public.work_routing(org_id,ticket_id);
create index work_routing_page_idx on public.work_routing(org_id,updated_at desc,task_id);

alter table public.work_routing_overrides add column source text not null default 'project_task' check(source in ('project_task','ticket'));
alter table public.work_routing_overrides drop constraint work_routing_overrides_task_id_fkey;
alter table public.work_routing_overrides add constraint work_routing_overrides_routing_fkey
  foreign key(task_id,source) references public.work_routing(task_id,source) on delete cascade;
drop index public.work_routing_override_task_idx;
create index work_routing_override_task_idx on public.work_routing_overrides(task_id,source);
create index work_routing_override_page_idx on public.work_routing_overrides(org_id,created_at desc,id desc);

-- Owner scheduling: the cron caller may run often; each workspace spaces its AI triage calls by this interval.
create table public.work_routing_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  interval_minutes integer not null default 0 check(interval_minutes between 0 and 1440),
  last_triage_at timestamptz,
  updated_by uuid references auth.users(id) on delete set null,
  updated_at timestamptz not null default now()
);
create index work_routing_settings_updated_by_idx on public.work_routing_settings(updated_by);
alter table public.work_routing_settings enable row level security;
alter table public.work_routing_settings force row level security;
revoke all on public.work_routing_settings from public,anon,authenticated,service_role;
grant select on public.work_routing_settings to authenticated;
create policy routing_settings_read on public.work_routing_settings for select to authenticated using(private.routing_owner(org_id));
create policy guardrail_session on public.work_routing_settings as restrictive for all to authenticated
  using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.work_routing_settings as restrictive for select to authenticated using(private.has_any_module(org_id,'{projects}'::text[]));
create policy guardrail_module_insert on public.work_routing_settings as restrictive for insert to authenticated with check(private.has_any_module(org_id,'{projects}'::text[]));
create policy guardrail_module_update on public.work_routing_settings as restrictive for update to authenticated
  using(private.has_any_module(org_id,'{projects}'::text[])) with check(private.has_any_module(org_id,'{projects}'::text[]));
create policy guardrail_module_delete on public.work_routing_settings as restrictive for delete to authenticated using(private.has_any_module(org_id,'{projects}'::text[]));
create policy module_view on public.work_routing_settings as restrictive for select to authenticated using(private.has_module_action(org_id,'projects','access'));
create policy workspace_sso_session on public.work_routing_settings as restrictive for all to authenticated
  using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id));
create trigger guard_module_action before insert or update or delete on public.work_routing_settings
  for each row execute function private.guard_module_action();
insert into private.guardrail_table_rules values
  ('public','work_routing_settings','module','{projects}','{projects}','Owner routing schedule; written through set_work_routing_interval');

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('work_routing','source','personal','unverified',true),('work_routing','project_task_id','personal','unverified',true),
  ('work_routing','ticket_id','personal','unverified',true),('work_routing_overrides','source','personal','unverified',true),
  ('work_routing_settings','org_id','internal','unverified',true),('work_routing_settings','interval_minutes','internal','unverified',true),
  ('work_routing_settings','last_triage_at','internal','unverified',true),('work_routing_settings','updated_by','personal','unverified',true),
  ('work_routing_settings','updated_at','internal','unverified',true)
on conflict do nothing;

-- Ticket rows also require the tickets module, as the ticket board itself does.
drop policy routing_read on public.work_routing;
create policy routing_read on public.work_routing for select to authenticated
  using(private.routing_visible(org_id,assignee) and (source='project_task' or private.has_any_module(org_id,'{tickets}'::text[])));
drop policy routing_feedback_read on public.work_routing_overrides;
create policy routing_feedback_read on public.work_routing_overrides for select to authenticated
  using(private.routing_visible(org_id,assignee) and (source='project_task' or private.has_any_module(org_id,'{tickets}'::text[])));

-- Text the guardrails read, and the project client that makes work customer-facing. A ticket's description and labels
-- count as well as its title. p_lock serializes classification as the first slice did: project first, then the item.
create function private.routing_subject(p_org uuid,p_task uuid,p_source text,p_lock boolean,out title text,out detail text,out client uuid)
language plpgsql security definer set search_path='' as $$
declare project uuid;
begin
  if p_source='ticket' then select k.project_id into project from public.tickets k where k.id=p_task and k.org_id=p_org;
  else select t.project_id into project from public.project_tasks t where t.id=p_task and t.org_id=p_org; end if;
  if p_lock then
    perform 1 from public.projects p where p.org_id=p_org and p.id=project for update;
    if p_source='ticket' then perform 1 from public.tickets k where k.id=p_task and k.org_id=p_org for update;
    else perform 1 from public.project_tasks t where t.id=p_task and t.org_id=p_org for update; end if;
  end if;
  if p_source='ticket' then
    select k.title,concat_ws(' ',nullif(k.description,''),nullif(array_to_string(k.labels,' '),'')),p.client_id into title,detail,client
      from public.tickets k join public.projects p on p.id=k.project_id and p.org_id=k.org_id where k.id=p_task and k.org_id=p_org;
  else
    select t.title,'',p.client_id into title,detail,client
      from public.project_tasks t join public.projects p on p.id=t.project_id and p.org_id=t.org_id where t.id=p_task and t.org_id=p_org;
  end if;
end $$;
revoke all on function private.routing_subject(uuid,uuid,text,boolean) from public,anon,authenticated,service_role;

-- A missing work item is never internal. The regex rules read the full text, not the truncated model input.
create function private.routing_guard_category(p_category text,p_title text,p_detail text,p_client uuid) returns text
language sql immutable set search_path='' as $$
  select case when p_title is null then 'unknown' else private.routing_category(p_category,concat_ws(' ',p_title,p_detail),p_client) end;
$$;
revoke all on function private.routing_guard_category(text,text,text,uuid) from public,anon,authenticated,service_role;

-- Ticket work also needs the assignee to hold the tickets module. Membership and project rules stay in routing_assignee_allowed.
create function private.routing_source_allowed(p_org uuid,p_user uuid,p_source text) returns boolean
language sql stable security definer set search_path='' as $$
  select private.routing_assignee_allowed(p_org,p_user) and (p_source='project_task' or (p_source='ticket' and exists(
    select 1 from public.user_roles ur join public.role_permissions rp on rp.role_key=ur.role_key and rp.permission_key='tickets:access'
    where ur.org_id=p_org and ur.user_id=p_user)));
$$;
revoke all on function private.routing_source_allowed(uuid,uuid,text) from public,anon,authenticated,service_role;

-- Owner commands on ticket routing also need the tickets module.
create function private.routing_owner_for(p_org uuid,p_task uuid) returns text
language plpgsql stable security definer set search_path='' as $$
declare src text;
begin
  if not private.routing_owner(p_org) then raise exception 'Owner access required' using errcode='42501'; end if;
  select w.source into src from public.work_routing w where w.task_id=p_task and w.org_id=p_org;
  if src='ticket' and not private.has_any_module(p_org,'{tickets}'::text[]) then raise exception 'Ticket access required' using errcode='42501'; end if;
  return coalesce(src,'project_task');
end $$;
revoke all on function private.routing_owner_for(uuid,uuid) from public,anon,authenticated,service_role;

create or replace function private.enqueue_work_routing() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.assignee is not null and not exists(select 1 from public.memberships where org_id=new.org_id and user_id=new.assignee) then
    raise exception 'Choose a current workspace member' using errcode='23514';
  end if;
  -- Every source shares one routing key, so a project task cannot reuse a ticket's identifier.
  if tg_op='INSERT' and exists(select 1 from public.tickets where id=new.id) then
    raise exception 'Work item identifier is already in use' using errcode='23505';
  end if;
  if tg_op='UPDATE' and new.assignee is not distinct from old.assignee and new.title=old.title and new.project_id=old.project_id and new.org_id=old.org_id then return new; end if;
  if new.assignee is null and not exists(select 1 from public.work_routing where task_id=new.id and source='project_task') then return new; end if;
  insert into public.work_routing(task_id,source,org_id,assignee,state,reason)
    values(new.id,'project_task',new.org_id,new.assignee,case when new.assignee is null then 'completed' else 'pending' end,case when new.assignee is null then 'unassigned' else 'pending' end)
  on conflict(task_id) do update set org_id=excluded.org_id,assignee=excluded.assignee,category='unknown',state=excluded.state,
    route='human_only',reason=excluded.reason,confidence=null,revision=public.work_routing.revision+1,claim_id=null,lease_until=null,updated_at=now()
    where public.work_routing.source='project_task';
  if not found then raise exception 'Work item identifier is already in use' using errcode='23505'; end if;
  return new;
end $$;

create function private.enqueue_ticket_routing() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if tg_op='INSERT' and exists(select 1 from public.project_tasks where id=new.id) then
    raise exception 'Work item identifier is already in use' using errcode='23505';
  end if;
  if tg_op='UPDATE' and new.assignee is not distinct from old.assignee and new.title=old.title and new.description=old.description
    and new.labels=old.labels and new.project_id=old.project_id and new.org_id=old.org_id then return new; end if;
  if new.assignee is null and not exists(select 1 from public.work_routing where task_id=new.id and source='ticket') then return new; end if;
  insert into public.work_routing(task_id,source,org_id,assignee,state,reason)
    values(new.id,'ticket',new.org_id,new.assignee,case when new.assignee is null then 'completed' else 'pending' end,case when new.assignee is null then 'unassigned' else 'pending' end)
  on conflict(task_id) do update set org_id=excluded.org_id,assignee=excluded.assignee,category='unknown',state=excluded.state,
    route='human_only',reason=excluded.reason,confidence=null,revision=public.work_routing.revision+1,claim_id=null,lease_until=null,updated_at=now()
    where public.work_routing.source='ticket';
  if not found then raise exception 'Work item identifier is already in use' using errcode='23505'; end if;
  return new;
end $$;
revoke all on function private.enqueue_ticket_routing() from public,anon,authenticated,service_role;
create trigger enqueue_ticket_routing after insert or update of assignee,title,description,labels,project_id,org_id on public.tickets
  for each row execute function private.enqueue_ticket_routing();
insert into public.work_routing(task_id,source,org_id,assignee)
  select k.id,'ticket',k.org_id,k.assignee from public.tickets k
  where k.assignee is not null and not exists(select 1 from public.work_routing w where w.task_id=k.id)
on conflict do nothing;

create or replace function private.routing_project_change() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.client_id is distinct from old.client_id then
    update public.work_routing r set category='unknown',state=case when r.assignee is null then 'completed' else 'pending' end,
      route='human_only',reason='project_changed',confidence=null,revision=r.revision+1,claim_id=null,lease_until=null,updated_at=now()
      where r.org_id=new.org_id and r.task_id in (
        select t.id from public.project_tasks t where t.project_id=new.id
        union all select k.id from public.tickets k where k.org_id=new.org_id and k.project_id=new.id);
  end if;
  return new;
end $$;

create or replace function public.configure_work_routing(p_org uuid,p_task uuid,p_revision integer,p_category text)
returns void language plpgsql security definer set search_path='' as $$
declare r public.work_routing; src text; s record;
begin
  src:=private.routing_owner_for(p_org,p_task);
  if p_category is null or p_category not in ('unknown','internal','hr','legal','finance','customer_facing') then raise exception 'Invalid category' using errcode='22023'; end if;
  select * into s from private.routing_subject(p_org,p_task,src,true);
  select * into r from public.work_routing where task_id=p_task and org_id=p_org for update;
  if not found or r.revision is distinct from p_revision then raise exception 'Routing changed; reload' using errcode='40001'; end if;
  update public.work_routing set category=private.routing_guard_category(p_category,s.title,s.detail,s.client),
    state=case when assignee is null then 'completed' else 'pending' end,route='human_only',reason='pending',confidence=null,
    revision=revision+1,claim_id=null,lease_until=null,updated_at=now() where task_id=p_task;
end $$;

create or replace function public.override_work_routing(p_org uuid,p_task uuid,p_revision integer,p_route text,p_reason text)
returns void language plpgsql security definer set search_path='' as $$
declare r public.work_routing; applied text; src text; s record;
begin
  src:=private.routing_owner_for(p_org,p_task);
  if p_route is null or p_route not in ('ai_only','human_with_ai','human_only') or p_reason is null or length(btrim(p_reason)) not between 1 and 500 then raise exception 'Invalid override' using errcode='22023'; end if;
  select * into s from private.routing_subject(p_org,p_task,src,true);
  select * into r from public.work_routing where task_id=p_task and org_id=p_org for update;
  if not found or r.revision is distinct from p_revision then raise exception 'Routing changed; reload' using errcode='40001'; end if;
  applied := case when private.routing_guard_category(r.category,s.title,s.detail,s.client)='internal' and private.routing_source_allowed(p_org,r.assignee,r.source) then p_route else 'human_only' end;
  insert into public.work_routing_overrides(task_id,source,org_id,assignee,actor,category,previous_route,requested_route,applied_route,reason)
    values(p_task,r.source,p_org,r.assignee,auth.uid(),r.category,r.route,p_route,applied,btrim(p_reason));
  update public.work_routing set state='completed',route=applied,reason=case when applied=p_route then 'owner_override' else 'guardrail' end,
    revision=revision+1,claim_id=null,lease_until=null,updated_at=now() where task_id=p_task;
end $$;

create or replace function public.claim_work_routing() returns jsonb
language plpgsql security definer set search_path='' as $$
declare r public.work_routing; s record; reserved boolean:=false; due boolean:=false; claim uuid; feedback jsonb;
begin
  -- Internal work waits while its workspace is inside the owner's interval. Timeouts and guardrail fallbacks never wait.
  select w.* into r from public.work_routing w
    where (w.state='processing' and w.lease_until<now())
      or (w.state='pending' and (w.category<>'internal' or not exists(select 1 from public.work_routing_settings c
        where c.org_id=w.org_id and c.interval_minutes>0 and c.last_triage_at>now()-make_interval(mins=>c.interval_minutes))))
    order by w.updated_at,w.task_id limit 1 for update of w skip locked;
  if not found then return null; end if;
  if r.state='processing' then
    update public.work_routing set state='completed',route='human_only',reason='worker_timeout',claim_id=null,lease_until=null,updated_at=now() where task_id=r.task_id;
    return jsonb_build_object('handled',true);
  end if;
  select * into s from private.routing_subject(r.org_id,r.task_id,r.source,false);
  if private.routing_guard_category(r.category,s.title,s.detail,s.client)<>'internal' or not private.routing_source_allowed(r.org_id,r.assignee,r.source) then
    update public.work_routing set state='completed',route='human_only',reason='guardrail',claim_id=null,lease_until=null,updated_at=now() where task_id=r.task_id;
    return jsonb_build_object('handled',true);
  end if;
  if not exists(select 1 from public.work_routing_budgets where org_id=r.org_id and user_id=r.assignee and remaining>0) then
    update public.work_routing set state='completed',route='human_only',reason='budget_exhausted',updated_at=now() where task_id=r.task_id;
    return jsonb_build_object('handled',true);
  end if;
  if exists(select 1 from public.work_routing_settings where org_id=r.org_id and interval_minutes>0) then
    update public.work_routing_settings set last_triage_at=now() where org_id=r.org_id
      and (last_triage_at is null or last_triage_at<=now()-make_interval(mins=>interval_minutes)) returning true into due;
    -- A concurrent worker took this workspace's slot; leave the item queued.
    if not coalesce(due,false) then return null; end if;
  end if;
  update public.work_routing_budgets set remaining=remaining-1 where org_id=r.org_id and user_id=r.assignee and remaining>0 returning true into reserved;
  if not coalesce(reserved,false) then
    update public.work_routing set state='completed',route='human_only',reason='budget_exhausted',updated_at=now() where task_id=r.task_id;
    return jsonb_build_object('handled',true);
  end if;
  claim:=gen_random_uuid();
  update public.work_routing set state='processing',claim_id=claim,lease_until=now()+interval '2 minutes',updated_at=now() where task_id=r.task_id;
  select coalesce(jsonb_agg(f),'[]'::jsonb) into feedback from (
    select applied_route,reason from public.work_routing_overrides where org_id=r.org_id and assignee=r.assignee and category=r.category
      order by created_at desc,id desc limit 5
  ) f;
  return jsonb_build_object('taskId',r.task_id,'orgId',r.org_id,'assignee',r.assignee,'revision',r.revision,'claimId',claim,
    'category',r.category,'source',r.source,'title',left(s.title,2000),'detail',left(s.detail,2000),'feedback',feedback);
end $$;

create or replace function public.finish_work_routing(p_org uuid,p_task uuid,p_revision integer,p_claim uuid,p_route text,p_confidence numeric,p_failure text,p_category text)
returns boolean language plpgsql security definer set search_path='' as $$
declare r public.work_routing; s record; allowed boolean; applied text; why text;
begin
  select * into r from public.work_routing where org_id=p_org and task_id=p_task for update;
  if not found or r.state<>'processing' or r.revision is distinct from p_revision or r.claim_id is distinct from p_claim or r.lease_until<=now() then return false; end if;
  select * into s from private.routing_subject(p_org,p_task,r.source,false);
  allowed:= private.routing_guard_category(r.category,s.title,s.detail,s.client)='internal' and private.routing_source_allowed(r.org_id,r.assignee,r.source);
  applied:='human_only'; why:='guardrail';
  if allowed then
    if p_failure='unsafe_input' then why:='unsafe_input';
    elsif p_failure is not null then why:='ai_unavailable';
    elsif p_category is null or p_category not in ('unknown','internal','hr','legal','finance','customer_facing') then why:='invalid_response';
    elsif p_category<>'internal' then why:='guardrail';
    elsif p_route is null or p_route not in ('ai_only','human_with_ai','human_only') or p_confidence is null or p_confidence not between 0 and 1 then why:='invalid_response';
    elsif p_confidence<0.8 then why:='low_confidence';
    else applied:=p_route; why:='agent_recommendation'; end if;
  end if;
  update public.work_routing set state='completed',route=applied,reason=why,
    category=case when allowed and p_failure is null and p_category in ('unknown','hr','legal','finance','customer_facing') then p_category else category end,
    confidence=case when p_confidence between 0 and 1 then p_confidence else null end,
    claim_id=null,lease_until=null,updated_at=now() where task_id=p_task;
  return true;
end $$;

create function public.set_work_routing_interval(p_org uuid,p_minutes integer)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.routing_owner(p_org) then raise exception 'Owner access required' using errcode='42501'; end if;
  if p_minutes is null or p_minutes not between 0 and 1440 then raise exception 'Invalid interval' using errcode='22023'; end if;
  insert into public.work_routing_settings(org_id,interval_minutes,updated_by) values(p_org,p_minutes,auth.uid())
    on conflict(org_id) do update set interval_minutes=excluded.interval_minutes,updated_by=excluded.updated_by,updated_at=now();
end $$;
revoke all on function public.set_work_routing_interval(uuid,integer) from public,anon,service_role;
grant execute on function public.set_work_routing_interval(uuid,integer) to authenticated;
