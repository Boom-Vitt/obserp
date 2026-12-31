-- Operator-entered policy values. No statutory entitlement or background scheduler is implied.
create table public.hr_leave_types (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null,
  name text not null check(length(btrim(name)) between 1 and 120),
  active boolean not null default true,
  primary key(org_id,id)
);
create table public.hr_leave_holidays (
  org_id uuid not null references public.organizations(id) on delete cascade,
  day date not null check(isfinite(day) and extract(year from day) between 2000 and 9999),
  name text not null check(length(btrim(name)) between 1 and 120),
  primary key(org_id,day)
);
create table public.hr_leave_policies (
  org_id uuid not null references public.organizations(id) on delete cascade,
  year integer not null check(year between 2000 and 9999),
  exclude_weekends boolean not null default false,
  monthly_half_days integer not null default 0 check(monthly_half_days between 0 and 60),
  carry_limit_half_days integer not null default 0 check(carry_limit_half_days between 0 and 732),
  primary key(org_id,year)
);
alter table public.hr_leave_allowances
  add column accrued_half_days integer not null default 0 check(accrued_half_days between 0 and 732),
  add column accrued_month integer not null default 0 check(accrued_month between 0 and 12),
  add column carried_half_days integer not null default 0 check(carried_half_days between 0 and 732),
  add column carried_out_half_days integer not null default 0 check(carried_out_half_days between 0 and 732),
  add column carry_applied boolean not null default false;
alter table public.hr_leave_requests
  add column type_id uuid,
  add column charged_half_days integer,
  add foreign key(org_id,type_id) references public.hr_leave_types(org_id,id);
update public.hr_leave_requests set charged_half_days=case when half_day then 1 else 2*(extra_days+1) end;
alter table public.hr_leave_requests alter column charged_half_days set not null;
alter table public.hr_leave_requests add check(charged_half_days between 1 and 732);
create index hr_leave_requests_type_idx on public.hr_leave_requests(org_id,type_id);

do $$ declare t text; begin
  foreach t in array array['hr_leave_types','hr_leave_holidays','hr_leave_policies'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select on public.%I to authenticated',t);
    execute format('create policy hr_read on public.%I for select to authenticated using(private.hr_access(org_id))',t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using(private.has_any_module(org_id,''{hr}''::text[]))',t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check(private.has_any_module(org_id,''{hr}''::text[]))',t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using(private.has_any_module(org_id,''{hr}''::text[])) with check(private.has_any_module(org_id,''{hr}''::text[]))',t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using(private.has_any_module(org_id,''{hr}''::text[]))',t);
    insert into private.guardrail_table_rules values('public',t,'module','{hr}','{hr}','HR leave policy; command-only writes');
  end loop;
end $$;

create or replace function private.hr_leave_reserved(p_org uuid,p_employee uuid,p_year integer)
returns integer language sql stable security definer set search_path='' as $$
  select coalesce(sum(charged_half_days),0)::integer from public.hr_leave_requests
  where org_id=p_org and employee_id=p_employee and year=p_year and status in ('pending','approved');
$$;
create or replace function public.hr_set_leave_allowance(p_org_id uuid,p_employee_id uuid,p_year integer,p_manager_id uuid,p_quota_days integer)
returns void language plpgsql security definer set search_path='' as $$
declare account public.hr_leave_allowances; manager uuid;
begin
  if not private.hr_access(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  manager:=coalesce(p_manager_id,private.org_default_approver(p_org_id,p_employee_id));
  if manager is null then raise exception 'Choose a manager or assign a reporting line in the org chart'; end if;
  if exists(select 1 from public.memberships where org_id=p_org_id and user_id=manager and deactivated_at is not null) then raise exception 'Choose an active leave manager'; end if;
  insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
    values(p_org_id,p_employee_id,p_year,manager,0) on conflict(org_id,employee_id,year) do nothing;
  select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=p_employee_id and year=p_year for update;
  if not private.hr_access(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  if p_quota_days*2+account.accrued_half_days+account.carried_half_days-account.carried_out_half_days<private.hr_leave_reserved(p_org_id,p_employee_id,p_year) then raise exception 'Quota cannot be below reserved days'; end if;
  update public.hr_leave_allowances set manager_id=manager,quota_days=p_quota_days,updated_at=now() where org_id=p_org_id and employee_id=p_employee_id and year=p_year;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_leave_allowance',p_employee_id,'updated','Updated annual leave allowance');
end;
$$;

-- An explicit administrator command applies elapsed complete months and transfers unused days once.
create function public.hr_leave_policy_command(p_org_id uuid,p_command text,p_data jsonb)
returns void language plpgsql security definer set search_path='' as $$
declare account public.hr_leave_allowances; prior public.hr_leave_allowances; policy public.hr_leave_policies;
  yr integer; emp uuid; months integer; credit integer; today date:=(now() at time zone 'Asia/Bangkok')::date;
begin
  if not private.hr_access(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  -- Serializes policy edits with accrual and calendar-dependent submissions in this workspace.
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text||':leave-policy',0));
  if p_command='save_leave_type' then
    insert into public.hr_leave_types(org_id,id,name,active) values(p_org_id,(p_data->>'id')::uuid,btrim(p_data->>'name'),coalesce((p_data->>'active')::boolean,true))
      on conflict(org_id,id) do update set name=excluded.name,active=excluded.active;
  elsif p_command='save_holiday' then
    insert into public.hr_leave_holidays(org_id,day,name) values(p_org_id,(p_data->>'day')::date,btrim(p_data->>'name')) on conflict(org_id,day) do update set name=excluded.name;
  elsif p_command='delete_holiday' then
    delete from public.hr_leave_holidays where org_id=p_org_id and day=(p_data->>'day')::date;
  elsif p_command='save_leave_policy' then
    yr:=(p_data->>'year')::integer;
    if exists(select 1 from public.hr_leave_allowances where org_id=p_org_id and year=yr and (accrued_month>0 or carry_applied)) then raise exception 'Accrual and carry policy is locked after applying credits'; end if;
    insert into public.hr_leave_policies(org_id,year,exclude_weekends,monthly_half_days,carry_limit_half_days)
      values(p_org_id,yr,(p_data->>'exclude_weekends')::boolean,(p_data->>'monthly_half_days')::integer,(p_data->>'carry_limit_half_days')::integer)
      on conflict(org_id,year) do update set exclude_weekends=excluded.exclude_weekends,monthly_half_days=excluded.monthly_half_days,carry_limit_half_days=excluded.carry_limit_half_days;
  elsif p_command in ('accrue_leave','carry_leave') then
    yr:=(p_data->>'year')::integer; emp:=(p_data->>'employee_id')::uuid;
    select * into policy from public.hr_leave_policies where org_id=p_org_id and year=yr;
    if not found then raise exception 'Set the annual leave policy first'; end if;
    -- Always lock years in order, including the source year of a carry transfer.
    if p_command='carry_leave' then
      select * into prior from public.hr_leave_allowances where org_id=p_org_id and employee_id=emp and year=yr-1 for update;
      if not found or make_date(yr,1,1)>today then raise exception 'Carry-over needs a completed source year'; end if;
    end if;
    select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=emp and year=yr for update;
    if not found then raise exception 'Set the annual allowance first'; end if;
    if p_command='accrue_leave' then
      months:=case when yr<extract(year from today) then 12 when yr=extract(year from today) then extract(month from today)::integer-1 else 0 end;
      credit:=greatest(0,months-account.accrued_month)*policy.monthly_half_days;
      update public.hr_leave_allowances set accrued_half_days=accrued_half_days+credit,accrued_month=greatest(accrued_month,months),updated_at=now() where org_id=p_org_id and employee_id=emp and year=yr;
    elsif not account.carry_applied then
      credit:=least(policy.carry_limit_half_days,greatest(0,prior.quota_days*2+prior.accrued_half_days+prior.carried_half_days-prior.carried_out_half_days-private.hr_leave_reserved(p_org_id,emp,yr-1)));
      update public.hr_leave_allowances set carried_out_half_days=carried_out_half_days+credit,updated_at=now() where org_id=p_org_id and employee_id=emp and year=yr-1;
      update public.hr_leave_allowances set carried_half_days=credit,carry_applied=true,updated_at=now() where org_id=p_org_id and employee_id=emp and year=yr;
    end if;
  else raise exception 'Invalid leave policy command'; end if;
  insert into public.audit_log(org_id,actor_id,entity,action,summary) values(p_org_id,auth.uid(),'hr_leave_policy','updated','Changed leave policy or applied leave credits');
end;
$$;
revoke all on function public.hr_leave_policy_command(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.hr_leave_policy_command(uuid,text,jsonb) to authenticated;

drop function public.hr_submit_leave(uuid,uuid,date,text,date,boolean);
create function public.hr_submit_leave(p_org_id uuid,p_id uuid,p_leave_date date,p_reason text,p_end_date date default null,p_half_day boolean default false,p_type_id uuid default null)
returns uuid language plpgsql security definer set search_path='' as $$
declare account public.hr_leave_allowances; existing public.hr_leave_requests; leave_year integer:=extract(year from p_leave_date);
  last_day date:=coalesce(p_end_date,p_leave_date); half boolean:=coalesce(p_half_day,false); extra integer; units integer;
begin
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  if p_id is null or p_leave_date is null or not isfinite(p_leave_date) or not isfinite(last_day) or last_day<p_leave_date
    or extract(year from last_day)<>leave_year or (half and last_day<>p_leave_date)
    or nullif(btrim(p_reason),'') is null or length(btrim(p_reason))>1000 then raise exception 'Invalid leave request'; end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text||':leave-policy',0));
  select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid() and year=leave_year for update;
  if not found then raise exception 'Ask an administrator to set your annual leave allowance'; end if;
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  extra:=last_day-p_leave_date;
  select * into existing from public.hr_leave_requests where id=p_id;
  if found then
    if existing.org_id<>p_org_id or existing.employee_id<>auth.uid() or existing.leave_date<>p_leave_date or existing.reason<>btrim(p_reason)
      or existing.extra_days<>extra or existing.half_day<>half or existing.type_id is distinct from p_type_id then raise exception 'Leave request retry conflict'; end if;
    return existing.id;
  end if;
  if p_type_id is not null and not exists(select 1 from public.hr_leave_types where org_id=p_org_id and id=p_type_id and active) then raise exception 'Leave type unavailable'; end if;
  if not private.hr_employed_on(p_org_id,auth.uid(),p_leave_date) or not private.hr_employed_on(p_org_id,auth.uid(),last_day) then raise exception 'Leave dates are outside the employment period'; end if;
  if exists(select 1 from public.hr_leave_requests r where r.org_id=p_org_id and r.employee_id=auth.uid() and r.status in ('pending','approved')
    and r.leave_date<=last_day and r.leave_date+r.extra_days>=p_leave_date) then raise exception 'Leave dates overlap another request'; end if;
  select count(*)::integer*(case when half then 1 else 2 end) into units
    from generate_series(0,extra) d where not exists(select 1 from public.hr_leave_holidays h where h.org_id=p_org_id and h.day=p_leave_date+d)
    and (not coalesce((select exclude_weekends from public.hr_leave_policies where org_id=p_org_id and year=leave_year),false) or extract(isodow from p_leave_date+d)<6);
  if units=0 then raise exception 'Choose at least one working date'; end if;
  if private.hr_leave_reserved(p_org_id,auth.uid(),leave_year)+units>account.quota_days*2+account.accrued_half_days+account.carried_half_days-account.carried_out_half_days then raise exception 'No leave quota remaining'; end if;
  insert into public.hr_leave_requests(id,org_id,employee_id,year,leave_date,extra_days,half_day,type_id,charged_half_days,reason)
    values(p_id,p_org_id,auth.uid(),leave_year,p_leave_date,extra,half,p_type_id,units,btrim(p_reason));
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(p_org_id,auth.uid(),'hr_leave_request',p_id,'submitted','Submitted a leave request');
  return p_id;
end;
$$;
revoke all on function public.hr_submit_leave(uuid,uuid,date,text,date,boolean,uuid) from public,anon,service_role;
grant execute on function public.hr_submit_leave(uuid,uuid,date,text,date,boolean,uuid) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relname in ('hr_leave_types','hr_leave_holidays','hr_leave_policies','hr_leave_allowances','hr_leave_requests') and c.relkind='r' on conflict do nothing;
