create table public.hr_leave_allowances (
  org_id uuid not null references public.organizations(id) on delete cascade,
  employee_id uuid not null,
  year integer not null check(year between 2000 and 9999),
  manager_id uuid not null,
  quota_days integer not null check(quota_days between 0 and 366),
  updated_at timestamptz not null default now(),
  primary key(org_id,employee_id,year),
  foreign key(org_id,employee_id) references public.memberships(org_id,user_id),
  foreign key(org_id,manager_id) references public.memberships(org_id,user_id),
  check(employee_id<>manager_id)
);
create index hr_leave_allowances_manager_idx on public.hr_leave_allowances(org_id,manager_id,year);

create table public.hr_leave_requests (
  id uuid primary key,
  org_id uuid not null,
  employee_id uuid not null,
  year integer not null,
  leave_date date not null check(isfinite(leave_date)),
  reason text not null check(length(btrim(reason)) between 1 and 1000),
  status text not null default 'pending' check(status in ('pending','approved','rejected','cancelled')),
  decided_by uuid references auth.users(id),
  decided_at timestamptz,
  decision_note text check(length(btrim(decision_note)) between 1 and 1000),
  created_at timestamptz not null default now(),
  foreign key(org_id,employee_id,year) references public.hr_leave_allowances(org_id,employee_id,year) on delete cascade,
  check(year=extract(year from leave_date)),
  check((status in ('approved','rejected'))=(decided_by is not null)),
  check((decided_by is null)=(decided_at is null)),
  check((status='rejected')=(decision_note is not null)),
  check(decided_by is null or decided_by<>employee_id)
);
create index hr_leave_requests_account_idx on public.hr_leave_requests(org_id,employee_id,year,status);
create index hr_leave_requests_decider_idx on public.hr_leave_requests(decided_by);
create unique index hr_leave_requests_active_date_idx on public.hr_leave_requests(org_id,employee_id,leave_date) where status in ('pending','approved');

create function private.hr_access(target_org uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select private.is_org_member(target_org) and 'hr:access'=any(public.my_permissions(target_org));
$$;
revoke all on function private.hr_access(uuid) from public,anon,service_role;
grant execute on function private.hr_access(uuid) to authenticated;

alter table public.hr_leave_allowances enable row level security;
alter table public.hr_leave_allowances force row level security;
alter table public.hr_leave_requests enable row level security;
alter table public.hr_leave_requests force row level security;
revoke all on public.hr_leave_allowances,public.hr_leave_requests from anon,authenticated,service_role;
grant select on public.hr_leave_allowances,public.hr_leave_requests to authenticated;
create policy hr_leave_allowances_read on public.hr_leave_allowances for select to authenticated
  using(private.hr_access(org_id) and (employee_id=(select auth.uid()) or manager_id=(select auth.uid()) or private.is_org_staff(org_id)));
create policy hr_leave_requests_read on public.hr_leave_requests for select to authenticated
  using(exists(select 1 from public.hr_leave_allowances a where a.org_id=hr_leave_requests.org_id and a.employee_id=hr_leave_requests.employee_id and a.year=hr_leave_requests.year));

create function public.hr_set_leave_allowance(p_org_id uuid,p_employee_id uuid,p_year integer,p_manager_id uuid,p_quota_days integer)
returns void language plpgsql security definer set search_path='' as $$
declare reserved integer;
begin
  if not private.hr_access(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
    values(p_org_id,p_employee_id,p_year,p_manager_id,0) on conflict(org_id,employee_id,year) do nothing;
  perform 1 from public.hr_leave_allowances where org_id=p_org_id and employee_id=p_employee_id and year=p_year for update;
  if not private.hr_access(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  select count(*) into reserved from public.hr_leave_requests where org_id=p_org_id and employee_id=p_employee_id and year=p_year and status in ('pending','approved');
  if p_quota_days<reserved then raise exception 'Quota cannot be below reserved days'; end if;
  update public.hr_leave_allowances set manager_id=p_manager_id,quota_days=p_quota_days,updated_at=now() where org_id=p_org_id and employee_id=p_employee_id and year=p_year;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_leave_allowance',p_employee_id,'updated','Updated annual leave allowance');
end;
$$;

create function public.hr_submit_leave(p_org_id uuid,p_id uuid,p_leave_date date,p_reason text)
returns uuid language plpgsql security definer set search_path='' as $$
declare account public.hr_leave_allowances; existing public.hr_leave_requests; reserved integer; leave_year integer:=extract(year from p_leave_date);
begin
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  if p_id is null or p_leave_date is null or not isfinite(p_leave_date) or nullif(btrim(p_reason),'') is null or length(btrim(p_reason))>1000 then raise exception 'Invalid leave request'; end if;
  select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid() and year=leave_year for update;
  if not found then raise exception 'Ask an administrator to set your annual leave allowance'; end if;
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  select * into existing from public.hr_leave_requests where id=p_id;
  if found then
    if existing.org_id<>p_org_id or existing.employee_id<>auth.uid() or existing.leave_date<>p_leave_date or existing.reason<>btrim(p_reason) then raise exception 'Leave request retry conflict'; end if;
    return existing.id;
  end if;
  select count(*) into reserved from public.hr_leave_requests where org_id=p_org_id and employee_id=auth.uid() and year=leave_year and status in ('pending','approved');
  if reserved>=account.quota_days then raise exception 'No leave quota remaining'; end if;
  insert into public.hr_leave_requests(id,org_id,employee_id,year,leave_date,reason) values(p_id,p_org_id,auth.uid(),leave_year,p_leave_date,btrim(p_reason));
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_leave_request',p_id,'submitted','Submitted a whole-day leave request');
  return p_id;
end;
$$;

create function public.hr_transition_leave(p_org_id uuid,p_id uuid,p_status text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare request public.hr_leave_requests; account public.hr_leave_allowances; actor uuid:=auth.uid();
begin
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  select * into request from public.hr_leave_requests where org_id=p_org_id and id=p_id;
  if not found then raise exception 'Leave request unavailable'; end if;
  -- Every command locks the allowance first, so quota reservations and configuration serialize.
  select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=request.employee_id and year=request.year for update;
  select * into request from public.hr_leave_requests where org_id=p_org_id and id=p_id for update;
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  if p_status='cancelled' then
    if request.employee_id<>actor then raise exception 'Only the employee may cancel leave'; end if;
  elsif p_status in ('approved','rejected') then
    if request.employee_id=actor or account.manager_id<>actor then raise exception 'Only the assigned manager may decide leave'; end if;
  else raise exception 'Invalid leave transition'; end if;
  if request.status=p_status then return; end if;
  if request.status<>'pending' then raise exception 'Only pending leave may change'; end if;
  if p_status='rejected' and (nullif(btrim(p_note),'') is null or length(btrim(p_note))>1000) then raise exception 'Rejection note required, at most 1000 characters'; end if;
  update public.hr_leave_requests set status=p_status,
    decided_by=case when p_status='cancelled' then null else actor end,
    decided_at=case when p_status='cancelled' then null else now() end,
    decision_note=case when p_status='rejected' then btrim(p_note) else null end
    where org_id=p_org_id and id=p_id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,actor,'hr_leave_request',p_id,p_status,'Changed a whole-day leave request status');
end;
$$;
revoke all on function public.hr_set_leave_allowance(uuid,uuid,integer,uuid,integer),public.hr_submit_leave(uuid,uuid,date,text),public.hr_transition_leave(uuid,uuid,text,text) from public,anon,service_role;
grant execute on function public.hr_set_leave_allowance(uuid,uuid,integer,uuid,integer),public.hr_submit_leave(uuid,uuid,date,text),public.hr_transition_leave(uuid,uuid,text,text) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relname in ('hr_leave_allowances','hr_leave_requests') and c.relkind='r'
on conflict do nothing;
