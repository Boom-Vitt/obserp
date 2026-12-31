create table public.ops_agent_runs (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  actor_id uuid references auth.users(id) on delete set null,
  status text not null check (status in ('completed','failed')),
  duration_ms integer not null check (duration_ms between 0 and 3600000),
  cost_satang bigint check (cost_satang between 0 and 9007199254740991),
  created_at timestamptz not null default now()
);
create index ops_agent_runs_recent on public.ops_agent_runs(org_id,created_at desc);
create index ops_agent_runs_actor on public.ops_agent_runs(actor_id);
alter table public.ops_agent_runs enable row level security;
alter table public.ops_agent_runs force row level security;
revoke all on public.ops_agent_runs from public,anon,authenticated,service_role;
grant select on public.ops_agent_runs to authenticated;
grant select,insert on public.ops_agent_runs to service_role;
create policy ops_agent_runs_read on public.ops_agent_runs for select to authenticated
  using (private.is_org_staff(org_id) and 'dashboard:access'=any(public.my_permissions(org_id))
    and 'assistant:access'=any(public.my_permissions(org_id)));

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'ops_agent_runs',a.attname,'personal','unverified',true
from pg_catalog.pg_attribute a
where a.attrelid='public.ops_agent_runs'::regclass and a.attnum>0 and not a.attisdropped;

-- Record metadata only. Authenticated callers cannot assert a monetary cost.
create function public.record_ops_agent_run(p_org_id uuid,p_status text,p_duration_ms integer)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_member(p_org_id) or not ('assistant:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Agent access denied' using errcode='42501';
  end if;
  insert into public.ops_agent_runs(org_id,actor_id,status,duration_ms)
    values(p_org_id,auth.uid(),p_status,p_duration_ms);
end $$;
revoke all on function public.record_ops_agent_run(uuid,text,integer) from public,anon,service_role;
grant execute on function public.record_ops_agent_run(uuid,text,integer) to authenticated;

create index ops_stale_tasks on public.project_tasks(org_id,updated_at,id) where not done;
create index ops_paused_projects on public.projects(org_id,updated_at,id) where status='paused';
create index ops_pending_approvals on public.expense_claims(org_id,submitted_at,id) where status='submitted';
create index ops_audit_filters on public.audit_log(org_id,entity,action,created_at desc,id);

create function public.ops_health_snapshot(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare permissions text[];
begin
  permissions:=public.my_permissions(p_org_id);
  if not private.is_org_staff(p_org_id) or not ('dashboard:access'=any(permissions)) then
    raise exception 'Ops access denied' using errcode='42501';
  end if;
  return (
    with risks as (
      select 'stale' kind,t.id,left(t.title,240) title,t.updated_at since,'/projects/'||t.project_id href
        from public.project_tasks t where t.org_id=p_org_id and not t.done and t.updated_at<now()-interval '7 days'
          and 'projects:access'=any(permissions)
      union all
      select 'blocked',p.id,left(p.name,240),p.updated_at,'/projects/'||p.id
        from public.projects p where p.org_id=p_org_id and p.status='paused' and 'projects:access'=any(permissions)
      union all
      select 'approval',e.id,left(e.title,240),e.submitted_at,'/expenses/'||e.id
        from public.expense_claims e where e.org_id=p_org_id and e.status='submitted' and e.submitted_at<now()-interval '7 days'
          and 'expenses:access'=any(permissions)
    ), ranked as (select *,row_number() over(partition by kind order by since,id) position from risks),
    jobs as (
      select e.id,e.event_type,e.status,e.attempts,e.created_at,
        row_number() over(order by e.created_at,e.id) position
      from public.outbound_events e where e.org_id=p_org_id and 'automation:access'=any(permissions)
        and (e.lease_expires_at is null or e.lease_expires_at<=now())
        and (e.status='failed' or (e.status='queued' and e.next_attempt_at<now()-interval '15 minutes'))
    ), usage as (
      select count(*) runs,count(*) filter(where status='failed') failures,
        count(*) filter(where cost_satang is null) unmetered_runs,
        sum(cost_satang)::text known_cost_satang
      from public.ops_agent_runs where org_id=p_org_id and created_at>=now()-interval '30 days'
        and 'assistant:access'=any(permissions)
    )
    select jsonb_build_object(
      'observed_at',now(),'threshold_days',7,'job_stale_minutes',15,
      'sections',(select jsonb_object_agg(kind,jsonb_build_object(
        'count',(select count(*) from risks r where r.kind=k.kind),
        'items',coalesce((select jsonb_agg(jsonb_build_object('id',id,'title',title,'since',since,'href',href) order by since,id)
          from ranked r where r.kind=k.kind and position<=20),'[]'::jsonb)))
        from (values('stale'),('blocked'),('approval')) k(kind)
        where (kind in ('stale','blocked') and 'projects:access'=any(permissions))
          or (kind='approval' and 'expenses:access'=any(permissions))),
      'jobs',case when 'automation:access'=any(permissions) then jsonb_build_object(
        'count',(select count(*) from jobs),
        'items',coalesce((select jsonb_agg(jsonb_build_object('id',id,'event_type',event_type,'status',status,'attempts',attempts,'created_at',created_at) order by created_at,id)
          from jobs where position<=20),'[]'::jsonb)) else null end,
      'agent',case when 'assistant:access'=any(permissions) then
        (select jsonb_build_object('runs',runs,'failures',failures,'unmetered_runs',unmetered_runs,'known_cost_satang',known_cost_satang,'window_days',30) from usage)
        else null end
    )
  );
end $$;
revoke all on function public.ops_health_snapshot(uuid) from public,anon,service_role;
grant execute on function public.ops_health_snapshot(uuid) to authenticated;

create function public.retry_ops_job(p_org_id uuid,p_event_id uuid)
returns boolean language plpgsql security definer set search_path='' as $$
declare e public.outbound_events; permissions text[];
begin
  permissions:=public.my_permissions(p_org_id);
  if not private.is_org_staff(p_org_id) or not ('dashboard:access'=any(permissions))
    or not ('automation:access'=any(permissions)) then
    raise exception 'Ops repair access denied' using errcode='42501';
  end if;
  select * into e from public.outbound_events where org_id=p_org_id and id=p_event_id for update;
  if not found or e.status='delivered' or e.lease_expires_at>now() then return false; end if;
  if e.status<>'failed' and not (e.status='queued' and e.next_attempt_at<now()-interval '15 minutes') then return false; end if;
  update public.outbound_events set status='queued',next_attempt_at=now(),lease_token=null,lease_expires_at=null where id=e.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'outbound_event',e.id,'retry_queued','Queued background job retry',jsonb_build_object('attempts',e.attempts));
  return true;
end $$;
revoke all on function public.retry_ops_job(uuid,uuid) from public,anon,service_role;
grant execute on function public.retry_ops_job(uuid,uuid) to authenticated;
