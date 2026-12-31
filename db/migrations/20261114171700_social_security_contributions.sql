create table public.hr_ssf_policies (
  org_id uuid not null references public.organizations(id) on delete cascade,
  effective_month text not null check(effective_month ~ '^[0-9]{4}-(0[1-9]|1[0-2])$' and substring(effective_month from 1 for 4)::integer between 2000 and 9999),
  min_wage_satang bigint not null check(min_wage_satang between 0 and 10000000000),
  wage_cap_satang bigint not null check(wage_cap_satang > 0 and wage_cap_satang >= min_wage_satang and wage_cap_satang <= 10000000000),
  employee_rate_bps integer not null check(employee_rate_bps between 0 and 10000),
  employer_rate_bps integer not null check(employer_rate_bps between 0 and 10000),
  rounding_mode text not null default 'whole_baht' check(rounding_mode in ('whole_baht','satang')),
  employer_account_no text check(employer_account_no is null or length(btrim(employer_account_no)) between 1 and 30),
  branch_code text not null default '000000' check(length(btrim(branch_code)) between 1 and 20),
  updated_by_id uuid references auth.users(id) on delete set null,
  updated_at timestamptz not null default now(),
  primary key(org_id,effective_month)
);
create index hr_ssf_policies_updated_by_idx on public.hr_ssf_policies(updated_by_id);

create table public.hr_ssf_employees (
  id uuid primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  member_id uuid,
  employee_code text not null check(length(btrim(employee_code)) between 1 and 40),
  title_prefix text check(title_prefix is null or length(btrim(title_prefix)) between 1 and 40),
  full_name text not null check(length(btrim(full_name)) between 1 and 160),
  ssf_number text not null check(ssf_number ~ '^[0-9]{13}$'),
  hire_date date not null check(isfinite(hire_date) and extract(year from hire_date) between 2000 and 9999),
  termination_date date check(termination_date is null or (isfinite(termination_date) and termination_date >= hire_date and extract(year from termination_date) between 2000 and 9999)),
  termination_reason text check((termination_date is null) = (termination_reason is null) and (termination_reason is null or termination_reason in ('resigned','contract_ended','dismissed','retired','deceased','other'))),
  hospital_note text check(hospital_note is null or length(btrim(hospital_note)) between 1 and 160),
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique(org_id,id),
  unique(org_id,employee_code),
  unique(org_id,ssf_number),
  foreign key(org_id,member_id) references public.memberships(org_id,user_id)
);
create index hr_ssf_employees_member_idx on public.hr_ssf_employees(org_id,member_id);
create unique index hr_ssf_employees_member_uidx on public.hr_ssf_employees(org_id,member_id) where member_id is not null;
create index hr_ssf_employees_dates_idx on public.hr_ssf_employees(org_id,hire_date,termination_date);

create table public.hr_ssf_monthly_wages (
  org_id uuid not null references public.organizations(id) on delete cascade,
  month text not null check(month ~ '^[0-9]{4}-(0[1-9]|1[0-2])$' and substring(month from 1 for 4)::integer between 2000 and 9999),
  employee_id uuid not null,
  gross_wage_satang bigint not null check(gross_wage_satang between 0 and 10000000000),
  updated_by_id uuid references auth.users(id) on delete set null,
  updated_at timestamptz not null default now(),
  primary key(org_id,month,employee_id),
  foreign key(org_id,employee_id) references public.hr_ssf_employees(org_id,id) on delete cascade
);
create index hr_ssf_monthly_wages_employee_idx on public.hr_ssf_monthly_wages(org_id,employee_id);
create index hr_ssf_monthly_wages_updated_by_idx on public.hr_ssf_monthly_wages(updated_by_id);

create function private.hr_ssf_viewer(target_org uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select private.hr_access(target_org) and private.is_org_finance(target_org);
$$;
create function private.hr_ssf_manager(target_org uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select private.hr_access(target_org) and private.is_org_staff(target_org);
$$;
create function private.ssf_month_start(p_month text)
returns date language plpgsql immutable set search_path='' as $$
declare yr integer; mo integer;
begin
  if p_month is null or p_month !~ '^[0-9]{4}-(0[1-9]|1[0-2])$' then
    raise exception 'Choose a month as YYYY-MM from 2000 to 9999' using errcode='22023';
  end if;
  yr := substring(p_month from 1 for 4)::integer;
  mo := substring(p_month from 6 for 2)::integer;
  if yr < 2000 or yr > 9999 then
    raise exception 'Choose a month as YYYY-MM from 2000 to 9999' using errcode='22023';
  end if;
  return make_date(yr, mo, 1);
end;
$$;
revoke all on function private.hr_ssf_viewer(uuid),private.hr_ssf_manager(uuid),private.ssf_month_start(text) from public,anon,service_role;
grant execute on function private.hr_ssf_viewer(uuid),private.hr_ssf_manager(uuid) to authenticated;

alter table public.hr_ssf_policies enable row level security;
alter table public.hr_ssf_policies force row level security;
alter table public.hr_ssf_employees enable row level security;
alter table public.hr_ssf_employees force row level security;
alter table public.hr_ssf_monthly_wages enable row level security;
alter table public.hr_ssf_monthly_wages force row level security;
revoke all on public.hr_ssf_policies,public.hr_ssf_employees,public.hr_ssf_monthly_wages from anon,authenticated,service_role;
grant select on public.hr_ssf_policies,public.hr_ssf_employees,public.hr_ssf_monthly_wages to authenticated;

create policy hr_ssf_policies_read on public.hr_ssf_policies for select to authenticated
  using(private.hr_ssf_viewer(org_id));
create policy hr_ssf_employees_read on public.hr_ssf_employees for select to authenticated
  using(private.hr_ssf_viewer(org_id));
create policy hr_ssf_monthly_wages_read on public.hr_ssf_monthly_wages for select to authenticated
  using(private.hr_ssf_viewer(org_id));

create function public.hr_upsert_ssf_policy(
  p_org_id uuid,
  p_effective_month text,
  p_min_wage_satang bigint,
  p_wage_cap_satang bigint,
  p_employee_rate_bps integer,
  p_employer_rate_bps integer,
  p_rounding_mode text default 'whole_baht',
  p_employer_account_no text default null,
  p_branch_code text default '000000'
) returns void language plpgsql security definer set search_path='' as $$
declare
  clean_account text := nullif(btrim(p_employer_account_no), '');
  clean_branch text := coalesce(nullif(btrim(p_branch_code), ''), '000000');
begin
  if not private.hr_ssf_manager(p_org_id) then raise exception 'HR administrator access required'; end if;
  perform 1 from public.organizations where id=p_org_id for update;
  if not private.hr_ssf_manager(p_org_id) then raise exception 'HR administrator access required'; end if;
  perform private.ssf_month_start(p_effective_month);
  if p_min_wage_satang is null or p_wage_cap_satang is null or p_min_wage_satang < 0 or p_wage_cap_satang <= 0 or p_wage_cap_satang < p_min_wage_satang or p_wage_cap_satang > 10000000000 then
    raise exception 'Invalid Social Security wage bounds';
  end if;
  if p_employee_rate_bps is null or p_employer_rate_bps is null or p_employee_rate_bps not between 0 and 10000 or p_employer_rate_bps not between 0 and 10000 then
    raise exception 'Invalid Social Security contribution rate';
  end if;
  if p_rounding_mode is null or p_rounding_mode not in ('whole_baht','satang') then
    raise exception 'Invalid Social Security rounding mode';
  end if;
  insert into public.hr_ssf_policies(
    org_id,effective_month,min_wage_satang,wage_cap_satang,employee_rate_bps,employer_rate_bps,rounding_mode,employer_account_no,branch_code,updated_by_id,updated_at
  ) values (
    p_org_id,p_effective_month,p_min_wage_satang,p_wage_cap_satang,p_employee_rate_bps,p_employer_rate_bps,p_rounding_mode,clean_account,clean_branch,auth.uid(),now()
  ) on conflict(org_id,effective_month) do update set
    min_wage_satang=excluded.min_wage_satang,
    wage_cap_satang=excluded.wage_cap_satang,
    employee_rate_bps=excluded.employee_rate_bps,
    employer_rate_bps=excluded.employer_rate_bps,
    rounding_mode=excluded.rounding_mode,
    employer_account_no=excluded.employer_account_no,
    branch_code=excluded.branch_code,
    updated_by_id=excluded.updated_by_id,
    updated_at=now();
  insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
    values(p_org_id,auth.uid(),'hr_ssf_policy','updated','Updated Social Security policy configuration',jsonb_build_object('effective_month',p_effective_month));
end;
$$;

create function public.hr_upsert_ssf_employee(
  p_org_id uuid,
  p_id uuid,
  p_employee_code text,
  p_full_name text,
  p_ssf_number text,
  p_hire_date date,
  p_member_id uuid default null,
  p_title_prefix text default null,
  p_termination_date date default null,
  p_termination_reason text default null,
  p_hospital_note text default null
) returns uuid language plpgsql security definer set search_path='' as $$
declare
  existing_org uuid;
  clean_code text := btrim(p_employee_code);
  clean_name text := btrim(p_full_name);
  clean_ssf text := btrim(p_ssf_number);
  clean_title text := nullif(btrim(p_title_prefix), '');
  clean_reason text := nullif(btrim(p_termination_reason), '');
  clean_hospital text := nullif(btrim(p_hospital_note), '');
begin
  if not private.hr_ssf_manager(p_org_id) then raise exception 'HR administrator access required'; end if;
  if p_id is null or clean_code is null or clean_code = '' or clean_name is null or clean_name = '' or clean_ssf is null or clean_ssf !~ '^[0-9]{13}$' or p_hire_date is null or not isfinite(p_hire_date) then
    raise exception 'Invalid Social Security employee details';
  end if;
  if p_termination_date is not null and (not isfinite(p_termination_date) or p_termination_date < p_hire_date) then
    raise exception 'Termination date cannot precede hire date';
  end if;
  if (p_termination_date is null) <> (clean_reason is null) then
    raise exception 'Termination date and reason must be provided together';
  end if;
  perform 1 from public.organizations where id=p_org_id for update;
  if not private.hr_ssf_manager(p_org_id) then raise exception 'HR administrator access required'; end if;
  select org_id into existing_org from public.hr_ssf_employees where id=p_id;
  if found and existing_org <> p_org_id then
    raise exception 'Employee identifier conflict';
  end if;
  if exists (
    select 1 from public.hr_ssf_monthly_wages w
    where w.org_id=p_org_id and w.employee_id=p_id
      and (
        p_hire_date >= (private.ssf_month_start(w.month) + interval '1 month')::date
        or (p_termination_date is not null and p_termination_date < private.ssf_month_start(w.month))
      )
  ) then
    raise exception 'Recorded monthly wages exist outside the employment dates';
  end if;
  insert into public.hr_ssf_employees(
    id,org_id,member_id,employee_code,title_prefix,full_name,ssf_number,hire_date,termination_date,termination_reason,hospital_note,updated_at
  ) values (
    p_id,p_org_id,p_member_id,clean_code,clean_title,clean_name,clean_ssf,p_hire_date,p_termination_date,clean_reason,clean_hospital,now()
  ) on conflict(id) do update set
    member_id=excluded.member_id,
    employee_code=excluded.employee_code,
    title_prefix=excluded.title_prefix,
    full_name=excluded.full_name,
    ssf_number=excluded.ssf_number,
    hire_date=excluded.hire_date,
    termination_date=excluded.termination_date,
    termination_reason=excluded.termination_reason,
    hospital_note=excluded.hospital_note,
    updated_at=now()
    where hr_ssf_employees.org_id=excluded.org_id;
  if not found then raise exception 'Employee identifier conflict'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_ssf_employee',p_id,'updated','Updated Social Security employee record');
  return p_id;
end;
$$;

create function public.hr_record_ssf_monthly_wage(
  p_org_id uuid,
  p_month text,
  p_employee_id uuid,
  p_gross_wage_satang bigint
) returns void language plpgsql security definer set search_path='' as $$
declare
  emp public.hr_ssf_employees;
  m_start date;
  m_end date;
begin
  if not private.hr_ssf_manager(p_org_id) then raise exception 'HR administrator access required'; end if;
  if p_employee_id is null or p_gross_wage_satang is null or p_gross_wage_satang < 0 or p_gross_wage_satang > 10000000000 then
    raise exception 'Invalid monthly gross wage';
  end if;
  m_start := private.ssf_month_start(p_month);
  m_end := (m_start + interval '1 month')::date;
  perform 1 from public.organizations where id=p_org_id for update;
  if not private.hr_ssf_manager(p_org_id) then raise exception 'HR administrator access required'; end if;
  select * into emp from public.hr_ssf_employees where org_id=p_org_id and id=p_employee_id for update;
  if not found then raise exception 'Social Security employee record unavailable'; end if;
  if emp.hire_date >= m_end or (emp.termination_date is not null and emp.termination_date < m_start) then
    raise exception 'Employee is not active in the selected month';
  end if;
  insert into public.hr_ssf_monthly_wages(org_id,month,employee_id,gross_wage_satang,updated_by_id,updated_at)
    values(p_org_id,p_month,p_employee_id,p_gross_wage_satang,auth.uid(),now())
    on conflict(org_id,month,employee_id) do update set
      gross_wage_satang=excluded.gross_wage_satang,
      updated_by_id=excluded.updated_by_id,
      updated_at=now();
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'hr_ssf_monthly_wage',p_employee_id,'recorded','Recorded monthly Social Security wage',jsonb_build_object('month',p_month));
end;
$$;

create function public.hr_record_ssf_export(
  p_org_id uuid,
  p_month text,
  p_kind text,
  p_sha256 text,
  p_bytes integer
) returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.hr_ssf_viewer(p_org_id) then raise exception 'Social Security report access required'; end if;
  perform private.ssf_month_start(p_month);
  if p_kind is null or p_kind not in ('all','contributions','movements') then
    raise exception 'Invalid Social Security export kind';
  end if;
  if p_sha256 is null or p_sha256 !~ '^[0-9a-f]{64}$' or p_bytes is null or p_bytes < 0 or p_bytes > 50000000 then
    raise exception 'Invalid Social Security export checksum';
  end if;
  insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
    values(p_org_id,auth.uid(),'hr_ssf_export','exported','Exported Social Security monthly support file',jsonb_build_object('month',p_month,'kind',p_kind,'sha256',p_sha256,'bytes',p_bytes));
end;
$$;

revoke all on function
  public.hr_upsert_ssf_policy(uuid,text,bigint,bigint,integer,integer,text,text,text),
  public.hr_upsert_ssf_employee(uuid,uuid,text,text,text,date,uuid,text,date,text,text),
  public.hr_record_ssf_monthly_wage(uuid,text,uuid,bigint),
  public.hr_record_ssf_export(uuid,text,text,text,integer)
  from public,anon,service_role;
grant execute on function
  public.hr_upsert_ssf_policy(uuid,text,bigint,bigint,integer,integer,text,text,text),
  public.hr_upsert_ssf_employee(uuid,uuid,text,text,text,date,uuid,text,date,text,text),
  public.hr_record_ssf_monthly_wage(uuid,text,uuid,bigint),
  public.hr_record_ssf_export(uuid,text,text,text,integer)
  to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,
  case
    when c.relname='hr_ssf_policies' then 'internal'
    when c.relname='hr_ssf_employees' and a.attname='ssf_number' then 'sensitive'
    else 'personal'
  end,
  'unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relname in ('hr_ssf_policies','hr_ssf_employees','hr_ssf_monthly_wages') and c.relkind='r'
on conflict do nothing;
