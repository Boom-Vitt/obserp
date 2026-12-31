alter table public.ticket_board_columns add column is_blocked boolean not null default false,
  add constraint ticket_column_done_or_blocked check(not (is_done and is_blocked));
grant update(is_blocked) on public.ticket_board_columns to authenticated;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('ticket_board_columns','is_blocked','internal','unverified',true);
create index ops_stale_tickets on public.tickets(org_id,updated_at,id) where not done;
create index ops_report_jobs on public.report_deliveries(org_id,next_attempt_at,id) where status in ('pending','sending','retry','failed');
create index ops_leave_approvals on public.hr_leave_requests(org_id,created_at,id) where status='pending';
create index ops_agent_approvals on public.agent_approvals(org_id,created_at,id) where status='pending';

alter table public.ops_agent_runs drop constraint ops_agent_runs_status_check;
alter table public.ops_agent_runs add constraint ops_agent_runs_status_check check(status in ('running','completed','failed')),
  add column provenance text not null default 'self_reported' check(provenance in ('self_reported','server')),
  add column surface text check(surface in ('agent','chat','native')),
  add column request_count integer not null default 0 check(request_count between 0 and 100),
  add column metered_request_count integer not null default 0 check(metered_request_count between 0 and request_count),
  add column input_tokens bigint check(input_tokens between 0 and 9007199254740991),
  add column output_tokens bigint check(output_tokens between 0 and 9007199254740991);
revoke insert on public.ops_agent_runs from service_role;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'ops_agent_runs',a.attname,'personal','unverified',true from pg_catalog.pg_attribute a
where a.attrelid='public.ops_agent_runs'::regclass and a.attnum>0 and not a.attisdropped
on conflict(table_name,column_name) do nothing;

create or replace function public.record_ops_agent_run(p_org_id uuid,p_status text,p_duration_ms integer)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_member(p_org_id) or not ('assistant:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Agent access denied' using errcode='42501'; end if;
  if p_status is null or p_status not in ('completed','failed') then raise exception 'Invalid turn status' using errcode='22023'; end if;
  insert into public.ops_agent_runs(org_id,actor_id,status,duration_ms) values(p_org_id,auth.uid(),p_status,p_duration_ms);
end $$;

do $$ begin
  if not exists(select 1 from pg_roles where rolname='ops_runtime_writer') then
    create role ops_runtime_writer nologin noinherit nobypassrls;
  end if;
end $$;
grant usage on schema public to ops_runtime_writer;

create function public.record_ops_runtime_run(p_run_id uuid,p_org_id uuid,p_actor_id uuid,p_surface text,p_status text,p_duration_ms integer,p_usage jsonb)
returns void language plpgsql security definer set search_path='' as $$
declare calls integer; metered integer; inputs bigint; outputs bigint;
begin
  if p_run_id is null or p_actor_id is null or p_surface is null or p_surface not in ('agent','chat','native')
    or p_status is null or p_status not in ('running','completed','failed')
    or p_duration_ms is null or p_duration_ms not between 0 and 3600000
    or jsonb_typeof(p_usage) is distinct from 'object'
    or exists(select 1 from jsonb_object_keys(p_usage) k where k not in ('calls','metered','input','output')) then
    raise exception 'Invalid runtime metadata' using errcode='22023';
  end if;
  if not exists(select 1 from public.memberships m join public.user_roles u on u.org_id=m.org_id and u.user_id=m.user_id
    join public.role_permissions r on r.role_key=u.role_key and r.permission_key='assistant:access'
    where m.org_id=p_org_id and m.user_id=p_actor_id and m.deactivated_at is null) then
    raise exception 'Agent access denied' using errcode='42501';
  end if;
  if coalesce(p_usage->>'calls','') !~ '^[0-9]{1,3}$' or coalesce(p_usage->>'metered','') !~ '^[0-9]{1,3}$'
    or (p_usage->>'input' is not null and p_usage->>'input' !~ '^[0-9]{1,16}$')
    or (p_usage->>'output' is not null and p_usage->>'output' !~ '^[0-9]{1,16}$') then
    raise exception 'Invalid runtime counts' using errcode='22023';
  end if;
  if current_setting('role',true)='ops_runtime_writer' and auth.uid() is distinct from p_actor_id then
    raise exception 'Runtime actor mismatch' using errcode='42501'; end if;
  calls:=(p_usage->>'calls')::integer; metered:=(p_usage->>'metered')::integer;
  inputs:=(p_usage->>'input')::bigint; outputs:=(p_usage->>'output')::bigint;
  if calls>100 or metered>calls or (metered=0 and (inputs is not null or outputs is not null))
    or (metered>0 and (inputs is null or outputs is null)) then raise exception 'Invalid runtime counts' using errcode='22023'; end if;
  insert into public.ops_agent_runs(id,org_id,actor_id,status,duration_ms,provenance,surface,request_count,metered_request_count,input_tokens,output_tokens)
    values(p_run_id,p_org_id,p_actor_id,p_status,p_duration_ms,'server',p_surface,calls,metered,inputs,outputs)
    on conflict(id) do update set status=excluded.status,duration_ms=excluded.duration_ms,request_count=excluded.request_count,
      metered_request_count=excluded.metered_request_count,input_tokens=excluded.input_tokens,output_tokens=excluded.output_tokens
    where ops_agent_runs.org_id=excluded.org_id and ops_agent_runs.actor_id=excluded.actor_id
      and ops_agent_runs.surface=excluded.surface and ops_agent_runs.provenance='server' and ops_agent_runs.status='running';
end $$;
revoke all on function public.record_ops_runtime_run(uuid,uuid,uuid,text,text,integer,jsonb) from public,anon,authenticated,service_role;
grant execute on function public.record_ops_runtime_run(uuid,uuid,uuid,text,text,integer,jsonb) to service_role,ops_runtime_writer;
do $$ begin
  if exists(select 1 from pg_roles where rolname='boombignose_rest') then
    grant ops_runtime_writer to boombignose_rest;
  end if;
end $$;

create or replace function public.ops_health_snapshot(p_org_id uuid)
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

      union all
      select 'stale',t.id,left(t.title,240),t.updated_at,'/tickets/'||t.id
        from public.tickets t left join public.ticket_board_columns c on c.org_id=t.org_id and c.key=t.status
        where t.org_id=p_org_id and not t.done and not coalesce(c.is_done,false) and t.updated_at<now()-interval '7 days'
          and 'tickets:access'=any(permissions)
      union all
      select 'blocked',t.id,left(t.title,240),t.updated_at,'/tickets/'||t.id
        from public.tickets t join public.ticket_board_columns c on c.org_id=t.org_id and c.key=t.status
        where t.org_id=p_org_id and not t.done and c.is_blocked and not c.is_done and 'tickets:access'=any(permissions)
      union all
      select 'approval',a.id,left(a.title,240),a.created_at,'/assistant/profiles'
        from public.agent_approvals a where a.org_id=p_org_id and a.status='pending' and a.created_at<now()-interval '7 days'
          and 'assistant:access'=any(permissions)
      union all
      select 'approval',w.id,left(w.title,240),w.created_at,'/work?view=review'
        from public.work_proposals w where w.org_id=p_org_id and w.status='pending' and w.created_at<now()-interval '7 days'
          and 'work:access'=any(permissions)
      union all
      select 'approval',h.id,'Leave request',h.created_at,'/hr'
        from public.hr_leave_requests h where h.org_id=p_org_id and h.status='pending' and h.created_at<now()-interval '7 days'
          and 'hr:access'=any(permissions)
      union all
      select 'approval',c.id,'Payment claim',c.created_at,'/finance/invoices/'||c.invoice_id
        from public.payment_claims c where c.org_id=p_org_id and c.status='pending' and c.created_at<now()-interval '7 days'
          and 'finance:access'=any(permissions)
      union all
      select 'approval',r.id,'Finance period reopen',r.created_at,'/settings/finance'
        from public.finance_lock_reopen_requests r where r.org_id=p_org_id and r.status='pending' and r.created_at<now()-interval '7 days'
          and 'finance:access'=any(permissions)
      union all
      select 'approval',b.id,left(b.vendor_reference,240),b.created_at,'/purchases/'||b.purchase_order_id
        from public.vendor_bill_matches b where b.org_id=p_org_id and b.kind='bill' and b.match_status='variance'
          and b.approved_at is null and b.rejected_at is null and b.created_at<now()-interval '7 days'
          and 'purchases:access'=any(permissions) and exists(select 1 from public.costs c where c.org_id=b.org_id and c.vendor_bill_match_id=b.id and c.paid_at is null)
      union all
      select 'approval',p.id,left(p.number,240),p.created_at,'/purchases/'||p.id
        from public.purchase_orders p join public.org_settings s on s.org_id=p.org_id
        where p.org_id=p_org_id and p.status in ('draft','sent') and p.created_at<now()-interval '7 days'
          and 'purchases:access'=any(permissions) and s.purchase_approval_threshold_satang is not null
          and (select coalesce(sum(round(i.quantity*i.unit_cost_satang)),0) from public.purchase_order_items i where i.org_id=p.org_id and i.purchase_order_id=p.id)>s.purchase_approval_threshold_satang
          and (p.approved_at is null or p.approval_snapshot is distinct from private.purchase_approval_content(p.org_id,p.id))
          and p.rejection_snapshot is distinct from private.purchase_approval_content(p.org_id,p.id)
      union all
      select 'approval',q.id,left(q.number,240),q.created_at,'/quotes/'||q.id
        from public.quotes q join public.org_settings s on s.org_id=q.org_id
        where q.org_id=p_org_id and q.status in ('draft','sent') and q.created_at<now()-interval '7 days'
          and 'quotes:access'=any(permissions) and s.discount_approval_threshold_bps is not null
          and q.discount_satang::numeric*10000>s.discount_approval_threshold_bps::numeric*q.subtotal_satang
          and not coalesce(q.discount_decision is not null and q.discount_decided_satang=q.discount_satang and q.discount_decided_subtotal_satang=q.subtotal_satang,false)
    ), ranked as (select *,row_number() over(partition by kind order by since,id) position from risks),
    job_sources as (
      select e.id,e.event_type,e.status::text status,e.attempts,e.created_at,'outbound' source,true repairable,'/automation' href
      from public.outbound_events e where e.org_id=p_org_id and 'automation:access'=any(permissions)
        and (e.lease_expires_at is null or e.lease_expires_at<=now())
        and (e.status='failed' or (e.status='queued' and e.next_attempt_at<now()-interval '15 minutes'))
      union all
      select d.id,'Report delivery',d.status,d.attempts,d.next_attempt_at,'report',
        d.status in ('pending','sending','retry') and d.attempts<3 and (d.first_attempt_at is null or d.first_attempt_at>now()-interval '23 hours')
          and s.enabled and s.archived_at is null and d.schedule_revision=s.revision and d.recipient_id=any(s.recipient_ids)
          and private.report_definition_member(s.org_id,s.created_by,s.report_kind,true)
          and private.report_definition_member(s.org_id,d.recipient_id,s.report_kind),'/reports/schedules'
      from public.report_deliveries d join public.report_schedules s on s.id=d.schedule_id and s.org_id=d.org_id
      where d.org_id=p_org_id and 'reports:access'=any(permissions) and (d.lease_until is null or d.lease_until<=now())
        and (d.status='failed' or (d.status in ('pending','sending','retry') and d.next_attempt_at<now()-interval '15 minutes'))
      union all
      select d.id,'Payment reminder',d.status,0,d.updated_at,'reminder',false,'/finance'
      from public.payment_reminder_deliveries d where d.org_id=p_org_id and 'finance:access'=any(permissions)
        and (d.status='failed' or (d.status='claiming' and d.lease_until<now()))
      union all
      select q.id,'Mobile notification','queued',q.attempts,q.available_at,'push',false,'/notifications'
      from private.mobile_push_deliveries q join private.mobile_push_devices d on d.id=q.device_id
      where d.org_id=p_org_id and 'notifications:access'=any(permissions) and q.available_at<now()-interval '15 minutes'
      union all
      select r.task_id,'Work routing',r.state,0,r.updated_at,'routing',false,'/projects/routing'
      from public.work_routing r where r.org_id=p_org_id and private.routing_owner(p_org_id)
        and 'projects:access'=any(permissions) and r.state in ('pending','processing') and r.updated_at<now()-interval '15 minutes'
        and (r.lease_until is null or r.lease_until<=now())
    ), jobs as (
      select *,row_number() over(order by created_at,source,id) position from job_sources
    ), usage as (
      select count(*) runs,count(*) filter(where status='failed') failures,
        count(*) filter(where cost_satang is null) unmetered_runs,
        sum(cost_satang)::text known_cost_satang,
        count(*) filter(where provenance='server') trusted_runs,
        count(*) filter(where provenance='self_reported') self_reported_runs,
        count(*) filter(where status='running') incomplete_runs,
        coalesce(sum(request_count) filter(where provenance='server'),0) request_count,
        coalesce(sum(metered_request_count) filter(where provenance='server'),0) metered_request_count,
        sum(input_tokens)::text input_tokens,sum(output_tokens)::text output_tokens,
        case when count(*) filter(where provenance='server' and status<>'running')>0 then '0' else null end provider_fee_satang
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
        where (kind in ('stale','blocked') and ('projects:access'=any(permissions) or 'tickets:access'=any(permissions)))
          or (kind='approval' and permissions && array['expenses:access','assistant:access','work:access','hr:access','finance:access','purchases:access','quotes:access'])),
      'jobs',case when permissions && array['automation:access','reports:access','finance:access','notifications:access','work:access'] then jsonb_build_object(
        'count',(select count(*) from jobs),
        'items',coalesce((select jsonb_agg(jsonb_build_object('id',id,'event_type',event_type,'status',status,'attempts',attempts,'created_at',created_at,'source',source,'repairable',repairable,'href',href) order by created_at,id)
          from jobs where position<=20),'[]'::jsonb)) else null end,
      'agent',case when 'assistant:access'=any(permissions) then
        (select jsonb_build_object('runs',runs,'failures',failures,'unmetered_runs',unmetered_runs,'known_cost_satang',known_cost_satang,'window_days',30,'trusted_runs',trusted_runs,'self_reported_runs',self_reported_runs,'incomplete_runs',incomplete_runs,'request_count',request_count,'metered_request_count',metered_request_count,'input_tokens',input_tokens,'output_tokens',output_tokens,'provider_fee_satang',provider_fee_satang) from usage)
        else null end
    )
  );
end $$;
revoke all on function public.ops_health_snapshot(uuid) from public,anon,service_role;
grant execute on function public.ops_health_snapshot(uuid) to authenticated;


create function public.retry_ops_queue_job(p_org_id uuid,p_event_id uuid,p_source text)
returns boolean language plpgsql security definer set search_path='' as $$
declare d public.report_deliveries; s public.report_schedules; permissions text[]:=public.my_permissions(p_org_id);
begin
  if p_source='outbound' then return public.retry_ops_job(p_org_id,p_event_id); end if;
  if p_source is distinct from 'report' then raise exception 'Unsupported repair source' using errcode='22023'; end if;
  if not private.is_org_staff(p_org_id) or not ('dashboard:access'=any(permissions)) or not ('reports:access'=any(permissions)) then
    raise exception 'Ops repair denied' using errcode='42501'; end if;
  select * into d from public.report_deliveries where org_id=p_org_id and id=p_event_id for update;
  if not found or d.status not in ('pending','sending','retry') or d.attempts>=3
    or d.lease_until>now() or d.next_attempt_at>=now()-interval '15 minutes'
    or d.first_attempt_at<=now()-interval '23 hours' then return false; end if;
  select * into s from public.report_schedules where org_id=p_org_id and id=d.schedule_id for share;
  if not found or not s.enabled or s.archived_at is not null or s.revision<>d.schedule_revision or not d.recipient_id=any(s.recipient_ids)
    or not private.report_definition_member(s.org_id,s.created_by,s.report_kind,true)
    or not private.report_definition_member(s.org_id,d.recipient_id,s.report_kind) then return false; end if;
  update public.report_deliveries set status='retry',next_attempt_at=now(),lease_token=null,lease_until=null where id=d.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'report_delivery',d.id,'retry_queued','Queued report delivery retry',jsonb_build_object('attempts',d.attempts));
  return true;
end $$;
revoke all on function public.retry_ops_queue_job(uuid,uuid,text) from public,anon,service_role;
grant execute on function public.retry_ops_queue_job(uuid,uuid,text) to authenticated;
