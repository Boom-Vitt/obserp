-- HR self-service completion (#369): multi-day and half-day leave, overtime windows and requests,
-- benefit types and claims with encrypted receipts, HR policies, reporting-line approval,
-- the employment period from employee records and approved overtime for payroll.

-- A linked employee record limits requests to the employment period. Members without a record are not limited.
create function private.hr_employed_on(p_org uuid,p_member uuid,p_day date)
returns boolean language sql stable security definer set search_path='' as $$
  select not exists(select 1 from public.hr_ssf_employees e where e.org_id=p_org and e.member_id=p_member
    and (p_day<e.hire_date or p_day>coalesce(e.termination_date,'infinity'::date)));
$$;
revoke all on function private.hr_employed_on(uuid,uuid,date) from public,anon,authenticated,service_role;

-- Leave: one request covers leave_date through leave_date+extra_days, or half of one day.
alter table public.hr_leave_requests
  add column extra_days integer not null default 0 check(extra_days between 0 and 365),
  add column half_day boolean not null default false,
  add constraint hr_leave_requests_half_day_check check(not half_day or extra_days=0),
  add constraint hr_leave_requests_end_year_check check(year=extract(year from leave_date+extra_days));

-- Reserved quota in half days, so a half-day request needs no fractions.
create function private.hr_leave_reserved(p_org uuid,p_employee uuid,p_year integer)
returns integer language sql stable security definer set search_path='' as $$
  select coalesce(sum(case when half_day then 1 else 2*(extra_days+1) end),0)::integer from public.hr_leave_requests
  where org_id=p_org and employee_id=p_employee and year=p_year and status in ('pending','approved');
$$;
revoke all on function private.hr_leave_reserved(uuid,uuid,integer) from public,anon,authenticated,service_role;

create or replace function public.hr_set_leave_allowance(p_org_id uuid,p_employee_id uuid,p_year integer,p_manager_id uuid,p_quota_days integer)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.hr_access(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
    values(p_org_id,p_employee_id,p_year,p_manager_id,0) on conflict(org_id,employee_id,year) do nothing;
  perform 1 from public.hr_leave_allowances where org_id=p_org_id and employee_id=p_employee_id and year=p_year for update;
  if not private.hr_access(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  if p_quota_days*2<private.hr_leave_reserved(p_org_id,p_employee_id,p_year) then raise exception 'Quota cannot be below reserved days'; end if;
  update public.hr_leave_allowances set manager_id=p_manager_id,quota_days=p_quota_days,updated_at=now() where org_id=p_org_id and employee_id=p_employee_id and year=p_year;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_leave_allowance',p_employee_id,'updated','Updated annual leave allowance');
end;
$$;

drop function public.hr_submit_leave(uuid,uuid,date,text);
create function public.hr_submit_leave(p_org_id uuid,p_id uuid,p_leave_date date,p_reason text,p_end_date date default null,p_half_day boolean default false)
returns uuid language plpgsql security definer set search_path='' as $$
declare account public.hr_leave_allowances; existing public.hr_leave_requests; leave_year integer:=extract(year from p_leave_date);
  last_day date:=coalesce(p_end_date,p_leave_date); half boolean:=coalesce(p_half_day,false); extra integer; units integer;
begin
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  if p_id is null or p_leave_date is null or not isfinite(p_leave_date) or not isfinite(last_day) or last_day<p_leave_date
    or extract(year from last_day)<>leave_year or (half and last_day<>p_leave_date)
    or nullif(btrim(p_reason),'') is null or length(btrim(p_reason))>1000 then raise exception 'Invalid leave request'; end if;
  extra:=last_day-p_leave_date;
  units:=case when half then 1 else 2*(extra+1) end;
  select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid() and year=leave_year for update;
  if not found then raise exception 'Ask an administrator to set your annual leave allowance'; end if;
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  select * into existing from public.hr_leave_requests where id=p_id;
  if found then
    if existing.org_id<>p_org_id or existing.employee_id<>auth.uid() or existing.leave_date<>p_leave_date or existing.reason<>btrim(p_reason)
      or existing.extra_days<>extra or existing.half_day<>half then raise exception 'Leave request retry conflict'; end if;
    return existing.id;
  end if;
  if not private.hr_employed_on(p_org_id,auth.uid(),p_leave_date) or not private.hr_employed_on(p_org_id,auth.uid(),last_day) then
    raise exception 'Leave dates are outside the employment period'; end if;
  if exists(select 1 from public.hr_leave_requests r where r.org_id=p_org_id and r.employee_id=auth.uid() and r.status in ('pending','approved')
    and r.leave_date<=last_day and r.leave_date+r.extra_days>=p_leave_date) then raise exception 'Leave dates overlap another request'; end if;
  if private.hr_leave_reserved(p_org_id,auth.uid(),leave_year)+units>account.quota_days*2 then raise exception 'No leave quota remaining'; end if;
  insert into public.hr_leave_requests(id,org_id,employee_id,year,leave_date,extra_days,half_day,reason)
    values(p_id,p_org_id,auth.uid(),leave_year,p_leave_date,extra,half,btrim(p_reason));
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_leave_request',p_id,'submitted','Submitted a leave request');
  return p_id;
end;
$$;
revoke all on function public.hr_submit_leave(uuid,uuid,date,text,date,boolean) from public,anon,service_role;
grant execute on function public.hr_submit_leave(uuid,uuid,date,text,date,boolean) to authenticated;

-- Overtime may be requested only inside a window an administrator opened.
create table public.hr_overtime_windows (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null,
  name text not null check(length(btrim(name)) between 1 and 120),
  starts_on date not null check(isfinite(starts_on) and extract(year from starts_on) between 2000 and 9999),
  ends_on date not null check(isfinite(ends_on) and extract(year from ends_on) between 2000 and 9999),
  max_minutes integer not null check(max_minutes between 1 and 1440),
  updated_at timestamptz not null default now(),
  primary key(org_id,id),
  check(starts_on<=ends_on)
);
create table public.hr_overtime_requests (
  id uuid primary key,
  org_id uuid not null,
  employee_id uuid not null,
  year integer not null,
  window_id uuid not null,
  work_date date not null check(isfinite(work_date)),
  minutes integer not null check(minutes between 1 and 1440),
  reason text not null check(length(btrim(reason)) between 1 and 1000),
  status text not null default 'pending' check(status in ('pending','approved','rejected','cancelled')),
  decided_by uuid references auth.users(id),
  decided_at timestamptz,
  decision_note text check(length(btrim(decision_note)) between 1 and 1000),
  created_at timestamptz not null default now(),
  foreign key(org_id,employee_id,year) references public.hr_leave_allowances(org_id,employee_id,year) on delete cascade,
  foreign key(org_id,window_id) references public.hr_overtime_windows(org_id,id),
  check(year=extract(year from work_date)),
  check((status in ('approved','rejected'))=(decided_by is not null)),
  check((decided_by is null)=(decided_at is null)),
  check((status='rejected')=(decision_note is not null)),
  check(decided_by is null or decided_by<>employee_id)
);
create index hr_overtime_requests_account_idx on public.hr_overtime_requests(org_id,employee_id,year,status);
create index hr_overtime_requests_window_idx on public.hr_overtime_requests(org_id,window_id);
create index hr_overtime_requests_decider_idx on public.hr_overtime_requests(decided_by);
create index hr_overtime_requests_month_idx on public.hr_overtime_requests(org_id,work_date) where status='approved';
create unique index hr_overtime_requests_active_date_idx on public.hr_overtime_requests(org_id,employee_id,work_date) where status in ('pending','approved');

-- Each benefit type carries one yearly limit per employee, entered by the workspace.
create table public.hr_benefit_types (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null,
  name text not null check(length(btrim(name)) between 1 and 120),
  annual_limit_satang bigint not null check(annual_limit_satang between 1 and 9007199254740991),
  active boolean not null default true,
  updated_at timestamptz not null default now(),
  primary key(org_id,id)
);
create table public.hr_benefit_claims (
  id uuid primary key,
  org_id uuid not null,
  employee_id uuid not null,
  year integer not null,
  type_id uuid not null,
  spent_on date not null check(isfinite(spent_on)),
  amount_satang bigint not null check(amount_satang between 1 and 9007199254740991),
  description text not null check(length(btrim(description)) between 1 and 1000),
  status text not null default 'pending' check(status in ('pending','approved','rejected','cancelled','paid')),
  decided_by uuid references auth.users(id),
  decided_at timestamptz,
  decision_note text check(length(btrim(decision_note)) between 1 and 1000),
  paid_at timestamptz,
  created_at timestamptz not null default now(),
  unique(org_id,id),
  foreign key(org_id,employee_id,year) references public.hr_leave_allowances(org_id,employee_id,year) on delete cascade,
  foreign key(org_id,type_id) references public.hr_benefit_types(org_id,id),
  check(year=extract(year from spent_on)),
  check((status in ('approved','rejected','paid'))=(decided_by is not null)),
  check((decided_by is null)=(decided_at is null)),
  check((status='rejected')=(decision_note is not null)),
  check((status='paid')=(paid_at is not null)),
  check(decided_by is null or decided_by<>employee_id)
);
create index hr_benefit_claims_account_idx on public.hr_benefit_claims(org_id,employee_id,year,type_id,status);
create index hr_benefit_claims_type_idx on public.hr_benefit_claims(org_id,type_id);
create index hr_benefit_claims_decider_idx on public.hr_benefit_claims(decided_by);
-- Receipts are encrypted by the application and leave the database only through hr_benefit_receipt.
create table public.hr_benefit_receipts (
  org_id uuid not null,
  claim_id uuid not null,
  metadata text not null check(octet_length(metadata)<=65536 and metadata ~ '^p1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'),
  ciphertext text not null check(octet_length(ciphertext)<=1400000 and ciphertext ~ '^p2\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'),
  digest text not null check(digest ~ '^[a-f0-9]{64}$'),
  primary key(org_id,claim_id),
  foreign key(org_id,claim_id) references public.hr_benefit_claims(org_id,id) on delete cascade
);

create table public.hr_policies (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null,
  title text not null check(length(btrim(title)) between 1 and 200),
  body text not null check(length(btrim(body)) between 1 and 20000),
  effective_on date not null check(isfinite(effective_on) and extract(year from effective_on) between 2000 and 9999),
  updated_at timestamptz not null default now(),
  primary key(org_id,id)
);

do $$ declare t text; begin
  foreach t in array array['hr_overtime_windows','hr_overtime_requests','hr_benefit_types','hr_benefit_claims','hr_benefit_receipts','hr_policies'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
    if t='hr_benefit_receipts' then
      execute format('create policy rpc_only on public.%I for all to authenticated using(false) with check(false)',t);
      insert into private.guardrail_table_rules values('public',t,'server_only','{}','{}','Encrypted receipts; command-only access');
    else
      execute format('grant select on public.%I to authenticated',t);
      execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using(private.has_any_module(org_id,''{hr}''::text[]))',t);
      execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check(private.has_any_module(org_id,''{hr}''::text[]))',t);
      execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using(private.has_any_module(org_id,''{hr}''::text[])) with check(private.has_any_module(org_id,''{hr}''::text[]))',t);
      execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using(private.has_any_module(org_id,''{hr}''::text[]))',t);
      insert into private.guardrail_table_rules values('public',t,'module','{hr}','{hr}','HR self-service; command-only writes');
    end if;
  end loop;
end $$;
create policy hr_overtime_windows_read on public.hr_overtime_windows for select to authenticated using(private.hr_access(org_id));
create policy hr_benefit_types_read on public.hr_benefit_types for select to authenticated using(private.hr_access(org_id));
create policy hr_policies_read on public.hr_policies for select to authenticated using(private.hr_access(org_id));
-- Requests follow the visibility of the employee's allowance: the employee, the assigned manager and administrators.
create policy hr_overtime_requests_read on public.hr_overtime_requests for select to authenticated
  using(exists(select 1 from public.hr_leave_allowances a where a.org_id=hr_overtime_requests.org_id and a.employee_id=hr_overtime_requests.employee_id and a.year=hr_overtime_requests.year));
create policy hr_benefit_claims_read on public.hr_benefit_claims for select to authenticated
  using(exists(select 1 from public.hr_leave_allowances a where a.org_id=hr_benefit_claims.org_id and a.employee_id=hr_benefit_claims.employee_id and a.year=hr_benefit_claims.year));

create function public.hr_save_setup(p_org_id uuid,p_kind text,p_id uuid,p_data jsonb)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.hr_access(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  if p_id is null then raise exception 'Invalid HR setup'; end if;
  if p_kind='overtime_window' then
    insert into public.hr_overtime_windows(org_id,id,name,starts_on,ends_on,max_minutes)
      values(p_org_id,p_id,btrim(p_data->>'name'),(p_data->>'starts_on')::date,(p_data->>'ends_on')::date,(p_data->>'max_minutes')::integer)
      on conflict(org_id,id) do update set name=excluded.name,starts_on=excluded.starts_on,ends_on=excluded.ends_on,max_minutes=excluded.max_minutes,updated_at=now();
  elsif p_kind='benefit_type' then
    insert into public.hr_benefit_types(org_id,id,name,annual_limit_satang,active)
      values(p_org_id,p_id,btrim(p_data->>'name'),(p_data->>'annual_limit_satang')::bigint,coalesce((p_data->>'active')::boolean,true))
      on conflict(org_id,id) do update set name=excluded.name,annual_limit_satang=excluded.annual_limit_satang,active=excluded.active,updated_at=now();
  elsif p_kind='policy' then
    insert into public.hr_policies(org_id,id,title,body,effective_on)
      values(p_org_id,p_id,btrim(p_data->>'title'),btrim(p_data->>'body'),(p_data->>'effective_on')::date)
      on conflict(org_id,id) do update set title=excluded.title,body=excluded.body,effective_on=excluded.effective_on,updated_at=now();
  elsif p_kind='delete_policy' then
    delete from public.hr_policies where org_id=p_org_id and id=p_id;
    if not found then raise exception 'HR policy unavailable'; end if;
  else raise exception 'Invalid HR setup';
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_'||case p_kind when 'delete_policy' then 'policy' else p_kind end,p_id,case p_kind when 'delete_policy' then 'deleted' else 'updated' end,'Changed HR self-service setup');
end;
$$;

create function public.hr_submit_overtime(p_org_id uuid,p_id uuid,p_window_id uuid,p_work_date date,p_minutes integer,p_reason text)
returns uuid language plpgsql security definer set search_path='' as $$
declare existing public.hr_overtime_requests; win public.hr_overtime_windows; work_year integer:=extract(year from p_work_date);
begin
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  if p_id is null or p_work_date is null or not isfinite(p_work_date) or p_minutes is null
    or nullif(btrim(p_reason),'') is null or length(btrim(p_reason))>1000 then raise exception 'Invalid overtime request'; end if;
  -- The allowance row carries the reporting line and serializes every request of one employee and year.
  perform 1 from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid() and year=work_year for update;
  if not found then raise exception 'Ask an administrator to assign your manager for this year'; end if;
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  select * into existing from public.hr_overtime_requests where id=p_id;
  if found then
    if existing.org_id<>p_org_id or existing.employee_id<>auth.uid() or existing.window_id<>p_window_id or existing.work_date<>p_work_date
      or existing.minutes<>p_minutes or existing.reason<>btrim(p_reason) then raise exception 'Overtime request retry conflict'; end if;
    return existing.id;
  end if;
  select * into win from public.hr_overtime_windows where org_id=p_org_id and id=p_window_id for share;
  if not found or p_work_date<win.starts_on or p_work_date>win.ends_on then raise exception 'Work date is outside the overtime window'; end if;
  if p_minutes<1 or p_minutes>win.max_minutes then raise exception 'Overtime exceeds the window limit'; end if;
  if not private.hr_employed_on(p_org_id,auth.uid(),p_work_date) then raise exception 'Work date is outside the employment period'; end if;
  insert into public.hr_overtime_requests(id,org_id,employee_id,year,window_id,work_date,minutes,reason)
    values(p_id,p_org_id,auth.uid(),work_year,p_window_id,p_work_date,p_minutes,btrim(p_reason));
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_overtime_request',p_id,'submitted','Submitted an overtime request');
  return p_id;
end;
$$;

create function public.hr_submit_benefit_claim(p_org_id uuid,p_id uuid,p_type_id uuid,p_spent_on date,p_amount_satang bigint,p_description text,p_receipt_metadata text,p_receipt_ciphertext text,p_receipt_digest text)
returns uuid language plpgsql security definer set search_path='' as $$
declare existing public.hr_benefit_claims; kind public.hr_benefit_types; used numeric; claim_year integer:=extract(year from p_spent_on);
begin
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  if p_id is null or p_spent_on is null or not isfinite(p_spent_on) or p_amount_satang is null or p_amount_satang<1
    or nullif(btrim(p_description),'') is null or length(btrim(p_description))>1000 then raise exception 'Invalid benefit claim'; end if;
  perform 1 from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid() and year=claim_year for update;
  if not found then raise exception 'Ask an administrator to assign your manager for this year'; end if;
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  select * into existing from public.hr_benefit_claims where id=p_id;
  if found then
    if existing.org_id<>p_org_id or existing.employee_id<>auth.uid() or existing.type_id<>p_type_id or existing.spent_on<>p_spent_on
      or existing.amount_satang<>p_amount_satang or existing.description<>btrim(p_description)
      or p_receipt_digest is null or p_receipt_digest is distinct from (select digest from public.hr_benefit_receipts where org_id=p_org_id and claim_id=p_id) then raise exception 'Benefit claim retry conflict'; end if;
    return existing.id;
  end if;
  select * into kind from public.hr_benefit_types where org_id=p_org_id and id=p_type_id for share;
  if not found or not kind.active then raise exception 'Benefit type unavailable'; end if;
  if not private.hr_employed_on(p_org_id,auth.uid(),p_spent_on) then raise exception 'Receipt date is outside the employment period'; end if;
  select coalesce(sum(amount_satang),0) into used from public.hr_benefit_claims
    where org_id=p_org_id and employee_id=auth.uid() and year=claim_year and type_id=p_type_id and status in ('pending','approved','paid');
  if used+p_amount_satang>kind.annual_limit_satang then raise exception 'Benefit limit exceeded'; end if;
  insert into public.hr_benefit_claims(id,org_id,employee_id,year,type_id,spent_on,amount_satang,description)
    values(p_id,p_org_id,auth.uid(),claim_year,p_type_id,p_spent_on,p_amount_satang,btrim(p_description));
  insert into public.hr_benefit_receipts(org_id,claim_id,metadata,ciphertext,digest) values(p_org_id,p_id,p_receipt_metadata,p_receipt_ciphertext,p_receipt_digest);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_benefit_claim',p_id,'submitted','Submitted a benefit claim with an encrypted receipt');
  return p_id;
end;
$$;

-- One decision command for overtime and benefit claims. The employee cancels, the assigned manager decides,
-- and an administrator marks an approved claim as paid.
create function public.hr_transition_request(p_org_id uuid,p_kind text,p_id uuid,p_status text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare actor uuid:=auth.uid(); employee uuid; request_year integer; state text; manager uuid;
begin
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  if p_kind='overtime' then select employee_id,year into employee,request_year from public.hr_overtime_requests where org_id=p_org_id and id=p_id;
  elsif p_kind='benefit' then select employee_id,year into employee,request_year from public.hr_benefit_claims where org_id=p_org_id and id=p_id;
  else raise exception 'Invalid HR request'; end if;
  if employee is null then raise exception 'HR request unavailable'; end if;
  select manager_id into manager from public.hr_leave_allowances where org_id=p_org_id and employee_id=employee and year=request_year for update;
  if p_kind='overtime' then select status into state from public.hr_overtime_requests where org_id=p_org_id and id=p_id for update;
  else select status into state from public.hr_benefit_claims where org_id=p_org_id and id=p_id for update; end if;
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  if p_status='cancelled' then
    if employee<>actor then raise exception 'Only the employee may cancel the request'; end if;
  elsif p_status in ('approved','rejected') then
    if employee=actor or manager<>actor then raise exception 'Only the assigned manager may decide the request'; end if;
  elsif p_status='paid' and p_kind='benefit' then
    if not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  else raise exception 'Invalid HR transition'; end if;
  if state=p_status then return; end if;
  if state<>(case when p_status='paid' then 'approved' else 'pending' end) then raise exception 'The request is no longer open for this change'; end if;
  if p_status='rejected' and (nullif(btrim(p_note),'') is null or length(btrim(p_note))>1000) then raise exception 'Rejection note required, at most 1000 characters'; end if;
  if p_kind='overtime' then
    update public.hr_overtime_requests set status=p_status,
      decided_by=case when p_status='cancelled' then null else actor end,
      decided_at=case when p_status='cancelled' then null else now() end,
      decision_note=case when p_status='rejected' then btrim(p_note) end
      where org_id=p_org_id and id=p_id;
  elsif p_status='paid' then
    update public.hr_benefit_claims set status='paid',paid_at=now() where org_id=p_org_id and id=p_id;
  else
    update public.hr_benefit_claims set status=p_status,
      decided_by=case when p_status='cancelled' then null else actor end,
      decided_at=case when p_status='cancelled' then null else now() end,
      decision_note=case when p_status='rejected' then btrim(p_note) end
      where org_id=p_org_id and id=p_id;
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,actor,case p_kind when 'overtime' then 'hr_overtime_request' else 'hr_benefit_claim' end,p_id,p_status,'Changed an HR request status');
end;
$$;

-- The encrypted receipt of a claim the caller can see. Every read is audited and fails closed.
create function public.hr_benefit_receipt(p_org_id uuid,p_id uuid)
returns jsonb language plpgsql security definer set search_path='' as $$
declare claim public.hr_benefit_claims; receipt public.hr_benefit_receipts;
begin
  if not private.hr_access(p_org_id) then raise exception 'HR access required'; end if;
  select * into claim from public.hr_benefit_claims where org_id=p_org_id and id=p_id;
  if not found or not (claim.employee_id=auth.uid() or private.is_org_staff(p_org_id) or exists(
    select 1 from public.hr_leave_allowances a where a.org_id=p_org_id and a.employee_id=claim.employee_id and a.year=claim.year and a.manager_id=auth.uid()))
    then raise exception 'Receipt unavailable'; end if;
  select * into receipt from public.hr_benefit_receipts where org_id=p_org_id and claim_id=p_id;
  if not found then raise exception 'Receipt unavailable'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_benefit_claim',p_id,'read','Read encrypted benefit receipt');
  return jsonb_build_object('id',claim.id,'employee_id',claim.employee_id,'metadata',receipt.metadata,'ciphertext',receipt.ciphertext);
end;
$$;

-- Payroll reads approved overtime minutes of one month to fill a new run.
create function public.hr_approved_overtime(p_org_id uuid,p_month date)
returns table(employee_id uuid,minutes bigint) language sql stable security definer set search_path='' as $$
  select r.employee_id,sum(r.minutes)::bigint from public.hr_overtime_requests r
  where private.payroll_access(p_org_id) and r.org_id=p_org_id and r.status='approved'
    and r.work_date>=date_trunc('month',p_month)::date and r.work_date<(date_trunc('month',p_month)+interval '1 month')::date
  group by r.employee_id;
$$;

revoke all on function public.hr_save_setup(uuid,text,uuid,jsonb),public.hr_submit_overtime(uuid,uuid,uuid,date,integer,text),
  public.hr_submit_benefit_claim(uuid,uuid,uuid,date,bigint,text,text,text,text),public.hr_transition_request(uuid,text,uuid,text,text),
  public.hr_benefit_receipt(uuid,uuid),public.hr_approved_overtime(uuid,date) from public,anon,service_role;
grant execute on function public.hr_save_setup(uuid,text,uuid,jsonb),public.hr_submit_overtime(uuid,uuid,uuid,date,integer,text),
  public.hr_submit_benefit_claim(uuid,uuid,uuid,date,bigint,text,text,text,text),public.hr_transition_request(uuid,text,uuid,text,text),
  public.hr_benefit_receipt(uuid,uuid),public.hr_approved_overtime(uuid,date) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,
  case when c.relname='hr_benefit_receipts' and a.attname in ('metadata','ciphertext') then 'sensitive'
    when c.relname in ('hr_overtime_windows','hr_benefit_types','hr_policies') then 'internal' else 'personal' end,
  case when c.relname='hr_benefit_receipts' and a.attname in ('metadata','ciphertext') then 'application_encrypted' else 'unverified' end,true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r'
  and c.relname in ('hr_leave_requests','hr_overtime_windows','hr_overtime_requests','hr_benefit_types','hr_benefit_claims','hr_benefit_receipts','hr_policies')
on conflict do nothing;
