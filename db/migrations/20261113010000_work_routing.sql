-- Routing recommends who should handle work; it never executes business actions.
create table public.work_routing (
  task_id uuid primary key references public.project_tasks(id) on delete cascade,
  org_id uuid not null references public.organizations(id) on delete cascade,
  assignee uuid references auth.users(id) on delete set null,
  category text not null default 'unknown' check(category in ('unknown','internal','hr','legal','finance','customer_facing')),
  state text not null default 'pending' check(state in ('pending','processing','completed')),
  route text not null default 'human_only' check(route in ('ai_only','human_with_ai','human_only')),
  reason text not null default 'pending',
  confidence numeric check(confidence between 0 and 1),
  revision integer not null default 1,
  claim_id uuid,
  lease_until timestamptz,
  updated_at timestamptz not null default now(),
  check(category = 'internal' or route = 'human_only'),
  check((state='processing' and claim_id is not null and lease_until is not null) or (state<>'processing' and claim_id is null and lease_until is null))
);
create index work_routing_queue_idx on public.work_routing(state,updated_at);
create index work_routing_assignee_idx on public.work_routing(assignee);
create index work_routing_member_idx on public.work_routing(org_id,assignee,updated_at desc);
create table public.work_routing_budgets (
  org_id uuid not null,
  user_id uuid not null,
  remaining integer not null default 0 check(remaining between 0 and 1000),
  primary key(org_id,user_id),
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
create index work_routing_budget_user_idx on public.work_routing_budgets(user_id);
create table public.work_routing_overrides (
  id uuid primary key default gen_random_uuid(),
  task_id uuid not null references public.project_tasks(id) on delete cascade,
  org_id uuid not null references public.organizations(id) on delete cascade,
  assignee uuid references auth.users(id) on delete set null,
  actor uuid references auth.users(id) on delete set null,
  category text not null,
  previous_route text not null,
  requested_route text not null,
  applied_route text not null,
  reason text not null check(length(btrim(reason)) between 1 and 500),
  created_at timestamptz not null default now()
);
create index work_routing_feedback_idx on public.work_routing_overrides(org_id,assignee,category,created_at desc);
create index work_routing_override_task_idx on public.work_routing_overrides(task_id);
create index work_routing_override_assignee_idx on public.work_routing_overrides(assignee);
create index work_routing_override_actor_idx on public.work_routing_overrides(actor);

create function private.routing_category(p_category text,p_title text,p_client uuid) returns text
language sql immutable set search_path='' as $$
  select case
    when p_client is not null or p_title ~* '(customer|client|ลูกค้า)' then 'customer_facing'
    when p_title ~* '(payroll|salary|recruit|human resources|personnel|เงินเดือน|บุคลากร|สรรหา|ฝ่ายบุคคล)' then 'hr'
    when p_title ~* '(legal|contract|lawsuit|กฎหมาย|สัญญา)' then 'legal'
    when p_title ~* '(financ|invoice|payment|tax|accounting|การเงิน|ใบแจ้งหนี้|ชำระ|ภาษี|บัญชี)' then 'finance'
    else p_category end;
$$;
revoke all on function private.routing_category(text,text,uuid) from public,anon,authenticated,service_role;

create function private.routing_assignee_allowed(p_org uuid,p_user uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships m join public.user_roles ur on ur.org_id=m.org_id and ur.user_id=m.user_id
    join public.role_permissions rp on rp.role_key=ur.role_key and rp.permission_key='projects:access'
    where m.org_id=p_org and m.user_id=p_user);
$$;
revoke all on function private.routing_assignee_allowed(uuid,uuid) from public,anon,authenticated,service_role;

create function private.routing_owner(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org) and exists(select 1 from public.memberships where org_id=p_org and user_id=auth.uid() and role='owner')
    and 'projects:access'=any(public.my_permissions(p_org));
$$;
revoke all on function private.routing_owner(uuid) from public,anon,service_role;
grant execute on function private.routing_owner(uuid) to authenticated;

create function private.routing_visible(p_org uuid,p_assignee uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org) and 'projects:access'=any(public.my_permissions(p_org))
    and (p_assignee=auth.uid() or private.routing_owner(p_org));
$$;
revoke all on function private.routing_visible(uuid,uuid) from public,anon,service_role;
grant execute on function private.routing_visible(uuid,uuid) to authenticated;

do $$ declare t text; begin
  foreach t in array array['work_routing','work_routing_budgets','work_routing_overrides'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select on public.%I to authenticated',t);
  end loop;
end $$;
create policy routing_read on public.work_routing for select to authenticated using(private.routing_visible(org_id,assignee));
create policy routing_budget_read on public.work_routing_budgets for select to authenticated using(private.routing_visible(org_id,user_id));
create policy routing_feedback_read on public.work_routing_overrides for select to authenticated using(private.routing_visible(org_id,assignee));

create function private.enqueue_work_routing() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.assignee is not null and not exists(select 1 from public.memberships where org_id=new.org_id and user_id=new.assignee) then
    raise exception 'Choose a current workspace member' using errcode='23514';
  end if;
  if tg_op='UPDATE' and new.assignee is not distinct from old.assignee and new.title=old.title and new.project_id=old.project_id and new.org_id=old.org_id then return new; end if;
  if new.assignee is null and not exists(select 1 from public.work_routing where task_id=new.id) then return new; end if;
  insert into public.work_routing(task_id,org_id,assignee,state,reason)
    values(new.id,new.org_id,new.assignee,case when new.assignee is null then 'completed' else 'pending' end,case when new.assignee is null then 'unassigned' else 'pending' end)
  on conflict(task_id) do update set org_id=excluded.org_id,assignee=excluded.assignee,category='unknown',state=excluded.state,
    route='human_only',reason=excluded.reason,confidence=null,revision=public.work_routing.revision+1,claim_id=null,lease_until=null,updated_at=now();
  return new;
end $$;
revoke all on function private.enqueue_work_routing() from public,anon,authenticated,service_role;
create trigger enqueue_work_routing after insert or update of assignee,title,project_id,org_id on public.project_tasks
  for each row execute function private.enqueue_work_routing();
insert into public.work_routing(task_id,org_id,assignee)
  select t.id,t.org_id,t.assignee from public.project_tasks t join public.memberships m on m.org_id=t.org_id and m.user_id=t.assignee;

create function private.routing_project_change() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.client_id is distinct from old.client_id then
    update public.work_routing r set category='unknown',state=case when r.assignee is null then 'completed' else 'pending' end,
      route='human_only',reason='project_changed',confidence=null,revision=r.revision+1,claim_id=null,lease_until=null,updated_at=now()
      from public.project_tasks t where t.id=r.task_id and t.project_id=new.id;
  end if;
  return new;
end $$;
revoke all on function private.routing_project_change() from public,anon,authenticated,service_role;
create trigger routing_project_change after update of client_id on public.projects for each row execute function private.routing_project_change();

create function public.configure_work_routing(p_org uuid,p_task uuid,p_revision integer,p_category text)
returns void language plpgsql security definer set search_path='' as $$
declare r public.work_routing; client uuid; title text;
begin
  if not private.routing_owner(p_org) then raise exception 'Owner access required' using errcode='42501'; end if;
  if p_category is null or p_category not in ('unknown','internal','hr','legal','finance','customer_facing') then raise exception 'Invalid category' using errcode='22023'; end if;
  -- Serialize client classification before reading the task and routing revision.
  select p.client_id into client from public.projects p where p.org_id=p_org and p.id=(select project_id from public.project_tasks where id=p_task and org_id=p_org) for update;
  select t.title into title from public.project_tasks t where t.id=p_task and t.org_id=p_org for update;
  select p.client_id into client from public.projects p join public.project_tasks t on t.project_id=p.id and t.org_id=p.org_id where t.id=p_task and t.org_id=p_org;
  select * into r from public.work_routing where task_id=p_task and org_id=p_org for update;
  if not found or r.revision is distinct from p_revision then raise exception 'Routing changed; reload' using errcode='40001'; end if;
  update public.work_routing set category=private.routing_category(p_category,title,client),
    state=case when assignee is null then 'completed' else 'pending' end,route='human_only',reason='pending',confidence=null,
    revision=revision+1,claim_id=null,lease_until=null,updated_at=now() where task_id=p_task;
end $$;
revoke all on function public.configure_work_routing(uuid,uuid,integer,text) from public,anon,service_role;
grant execute on function public.configure_work_routing(uuid,uuid,integer,text) to authenticated;

create function public.set_work_routing_budget(p_org uuid,p_user uuid,p_remaining integer)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.routing_owner(p_org) then raise exception 'Owner access required' using errcode='42501'; end if;
  if p_remaining is null or p_remaining not between 0 and 1000 then raise exception 'Invalid budget' using errcode='22023'; end if;
  insert into public.work_routing_budgets(org_id,user_id,remaining) values(p_org,p_user,p_remaining)
    on conflict(org_id,user_id) do update set remaining=excluded.remaining;
end $$;
revoke all on function public.set_work_routing_budget(uuid,uuid,integer) from public,anon,service_role;
grant execute on function public.set_work_routing_budget(uuid,uuid,integer) to authenticated;

create function public.override_work_routing(p_org uuid,p_task uuid,p_revision integer,p_route text,p_reason text)
returns void language plpgsql security definer set search_path='' as $$
declare r public.work_routing; applied text; client uuid; title text;
begin
  if not private.routing_owner(p_org) then raise exception 'Owner access required' using errcode='42501'; end if;
  if p_route is null or p_route not in ('ai_only','human_with_ai','human_only') or p_reason is null or length(btrim(p_reason)) not between 1 and 500 then raise exception 'Invalid override' using errcode='22023'; end if;
  select p.client_id into client from public.projects p where p.org_id=p_org and p.id=(select project_id from public.project_tasks where id=p_task and org_id=p_org) for update;
  select t.title into title from public.project_tasks t where t.id=p_task and t.org_id=p_org for update;
  select p.client_id into client from public.projects p join public.project_tasks t on t.project_id=p.id and t.org_id=p.org_id where t.id=p_task and t.org_id=p_org;
  select * into r from public.work_routing where task_id=p_task and org_id=p_org for update;
  if not found or r.revision is distinct from p_revision then raise exception 'Routing changed; reload' using errcode='40001'; end if;
  applied := case when private.routing_category(r.category,title,client)='internal' and private.routing_assignee_allowed(p_org,r.assignee) then p_route else 'human_only' end;
  insert into public.work_routing_overrides(task_id,org_id,assignee,actor,category,previous_route,requested_route,applied_route,reason)
    values(p_task,p_org,r.assignee,auth.uid(),r.category,r.route,p_route,applied,btrim(p_reason));
  update public.work_routing set state='completed',route=applied,reason=case when applied=p_route then 'owner_override' else 'guardrail' end,
    revision=revision+1,claim_id=null,lease_until=null,updated_at=now() where task_id=p_task;
end $$;
revoke all on function public.override_work_routing(uuid,uuid,integer,text,text) from public,anon,service_role;
grant execute on function public.override_work_routing(uuid,uuid,integer,text,text) to authenticated;

create function public.claim_work_routing() returns jsonb
language plpgsql security definer set search_path='' as $$
declare r public.work_routing; t public.project_tasks; client uuid; reserved boolean:=false; claim uuid; feedback jsonb;
begin
  select * into r from public.work_routing where state='pending' or (state='processing' and lease_until<now())
    order by updated_at,task_id limit 1 for update skip locked;
  if not found then return null; end if;
  select * into t from public.project_tasks where id=r.task_id and org_id=r.org_id;
  select client_id into client from public.projects where id=t.project_id and org_id=r.org_id;
  if r.state='processing' then
    update public.work_routing set state='completed',route='human_only',reason='worker_timeout',claim_id=null,lease_until=null,updated_at=now() where task_id=r.task_id;
    return jsonb_build_object('handled',true);
  end if;
  if private.routing_category(r.category,t.title,client)<>'internal' or not private.routing_assignee_allowed(r.org_id,r.assignee) then
    update public.work_routing set state='completed',route='human_only',reason='guardrail',claim_id=null,lease_until=null,updated_at=now() where task_id=r.task_id;
    return jsonb_build_object('handled',true);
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
    'category',r.category,'title',left(t.title,2000),'feedback',feedback);
end $$;
revoke all on function public.claim_work_routing() from public,anon,authenticated;
grant execute on function public.claim_work_routing() to service_role;

create function public.finish_work_routing(p_org uuid,p_task uuid,p_revision integer,p_claim uuid,p_route text,p_confidence numeric,p_failure text,p_category text)
returns boolean language plpgsql security definer set search_path='' as $$
declare r public.work_routing; client uuid; title text; allowed boolean; applied text; why text;
begin
  select * into r from public.work_routing where org_id=p_org and task_id=p_task for update;
  if not found or r.state<>'processing' or r.revision is distinct from p_revision or r.claim_id is distinct from p_claim or r.lease_until<=now() then return false; end if;
  select p.client_id,t.title into client,title from public.project_tasks t join public.projects p on p.id=t.project_id and p.org_id=t.org_id where t.id=p_task and t.org_id=p_org;
  allowed:= private.routing_category(r.category,title,client)='internal' and private.routing_assignee_allowed(r.org_id,r.assignee);
  applied:='human_only'; why:='guardrail';
  if allowed then
    if p_failure is not null then why:='ai_unavailable';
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
revoke all on function public.finish_work_routing(uuid,uuid,integer,uuid,text,numeric,text,text) from public,anon,authenticated;
grant execute on function public.finish_work_routing(uuid,uuid,integer,uuid,text,numeric,text,text) to service_role;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relname in ('work_routing','work_routing_budgets','work_routing_overrides') and c.relkind='r'
on conflict do nothing;
