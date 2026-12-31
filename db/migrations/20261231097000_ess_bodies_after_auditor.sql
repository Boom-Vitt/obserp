-- 20261231094500 (#1013, the auditor's own leave and expense) replaced public.erp_ess_me and public.hr_submit_leave with
-- the bodies on its base (#1008), older than #982 (20261231080400, payslip deductions) and #985 (20261231090100,
-- per-type leave balances and quotas). On an install with those, self-service payslips lost their deductions, leave
-- balances lost their per-type entries and pending/approved fields, and a leave type with its own quota fell back to
-- the annual allowance. This restores the 20261231090100 bodies exactly, plus #1013's auditor_self_service gate (one
-- line in erp_ess_me, two in hr_submit_leave). Its version must stay as is when it moves onto #1013: the demo records it.
begin;

create or replace function public.erp_ess_me(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare employee uuid:=auth.uid(); result jsonb;
begin
  if employee is null or not private.workspace_sso_allowed(p_org_id) or not private.session_assurance_allowed()
    or not (private.has_module_action(p_org_id,'leave','access') or private.auditor_self_service(p_org_id))
  then raise insufficient_privilege; end if;
  select jsonb_build_object(
    'payslips',coalesce((select jsonb_agg(jsonb_build_object('period',to_char(s.period_month,'YYYY-MM'),'gross_satang',s.gross_satang,
      'net_pay_satang',s.net_satang,'wht_satang',(select coalesce(sum((l->>'amountSatang')::bigint),0)
        from jsonb_array_elements(s.lines) l where l->>'code'='withholding_tax'),
      'deductions',(select coalesce(jsonb_agg(jsonb_build_object('code',d.code,'amount_satang',d.amount)
          order by array_position(array['social_security','withholding_tax','other'],d.code),d.code),'[]'::jsonb)
        from (select l->>'code' code,sum((l->>'amountSatang')::bigint) amount from jsonb_array_elements(s.lines) l
          where l->>'type'='deduction' group by 1) d)) order by s.pay_date desc,s.id)
      from public.payroll_my_payslips(p_org_id) s),'[]'::jsonb),
    'leave_balances',coalesce((
      with annual_type as (
        select t.id, btrim(t.name) as name
        from public.hr_leave_types t
        where t.org_id=p_org_id and t.active and t.quota_days is null
          and (btrim(t.name)='ลาพักร้อน' or lower(btrim(t.name)) in ('annual','annual leave'))
        order by case when btrim(t.name)='ลาพักร้อน' then 0 else 1 end, t.id
        limit 1
      ),
      allowances as (
        select a.year, a.quota_days, a.accrued_half_days, a.carried_half_days, a.carried_out_half_days
        from public.hr_leave_allowances a
        where a.org_id=p_org_id and a.employee_id=employee
      ),
      years as (
        select year from allowances
        union
        select extract(year from (now() at time zone 'Asia/Bangkok'))::integer
        where not exists (select 1 from allowances)
      ),
      fixed_types as (
        select t.id, btrim(t.name) as name, t.quota_days,
          case btrim(t.name)
            when 'ลาพักร้อน' then 1
            when 'ลาป่วย' then 2
            when 'ลากิจ' then 3
            when 'ลาคลอดบุตร' then 4
            when 'ลาคลอด' then 4
            when 'ลาอุปสมบท' then 5
            else 6 end as ord
        from public.hr_leave_types t
        where t.org_id=p_org_id and t.active and t.quota_days is not null
      ),
      entries as (
        select a.year, 0 as ord, coalesce((select name from annual_type),'annual') as leave_type, '' as name_key, a.year::text||'-annual' as tie,
          (2*a.quota_days+a.accrued_half_days+a.carried_half_days-a.carried_out_half_days
            -private.hr_leave_reserved(p_org_id,employee,a.year))/2.0 as remaining_days
        from allowances a
        union all
        select y.year, ft.ord, ft.name as leave_type, ft.name as name_key, ft.id::text as tie,
          (2*ft.quota_days
            -coalesce((select sum(r.charged_half_days) from public.hr_leave_requests r
              where r.org_id=p_org_id and r.employee_id=employee and r.year=y.year and r.status in ('pending','approved')
                and r.type_id=ft.id),0))/2.0 as remaining_days
        from years y cross join fixed_types ft
      )
      select jsonb_agg(jsonb_build_object('year',year,'leave_type',leave_type,'remaining_days',remaining_days)
        order by year desc, ord, name_key, tie)
      from entries
    ),'[]'::jsonb),
    'requests',coalesce((select jsonb_agg(jsonb_strip_nulls(to_jsonb(q)) order by date desc,id) from (
      select id,'leave' kind,leave_date date,upper(status::text) status,charged_half_days/2.0 days,null::integer minutes,null::bigint amount_satang
        from public.hr_leave_requests where org_id=p_org_id and employee_id=employee
      union all select id,'ot',work_date,upper(status::text),null,minutes,null from public.hr_overtime_requests where org_id=p_org_id and employee_id=employee
      union all select c.id,'expense',min(l.spent_on),case c.status when 'submitted' then 'PENDING' else upper(c.status::text) end,null,null,sum(l.amount_satang)::bigint
        from public.expense_claims c join public.expense_lines l on (l.org_id,l.claim_id)=(c.org_id,c.id)
        where c.org_id=p_org_id and c.employee=auth.uid() group by c.id) q),'[]'::jsonb)) into result;
  return result;
end $$;

create or replace function public.hr_submit_leave(p_org_id uuid,p_id uuid,p_leave_date date,p_reason text,p_end_date date default null,p_half_day boolean default false,p_type_id uuid default null)
returns uuid language plpgsql security definer set search_path='' as $$
declare account public.hr_leave_allowances; existing public.hr_leave_requests; ltype public.hr_leave_types;
  leave_year integer:=extract(year from p_leave_date);
  last_day date:=coalesce(p_end_date,p_leave_date); half boolean:=coalesce(p_half_day,false); extra integer; units integer;
begin
  if not (private.hr_access(p_org_id) or private.erp_employee_leave_create(p_org_id) or private.auditor_self_service(p_org_id)) then raise exception 'HR access required'; end if;
  if p_id is null or p_leave_date is null or not isfinite(p_leave_date) or not isfinite(last_day) or last_day<p_leave_date
    or extract(year from last_day)<>leave_year or (half and last_day<>p_leave_date)
    or nullif(btrim(p_reason),'') is null or length(btrim(p_reason))>1000 then raise exception 'Invalid leave request'; end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text||':leave-policy',0));
  select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid() and year=leave_year for update;
  if not found then raise exception 'Ask an administrator to set your annual leave allowance'; end if;
  if not (private.hr_access(p_org_id) or private.erp_employee_leave_create(p_org_id) or private.auditor_self_service(p_org_id)) then raise exception 'HR access required'; end if;
  extra:=last_day-p_leave_date;
  select * into existing from public.hr_leave_requests where id=p_id;
  if found then
    if existing.org_id<>p_org_id or existing.employee_id<>auth.uid() or existing.leave_date<>p_leave_date or existing.reason<>btrim(p_reason)
      or existing.extra_days<>extra or existing.half_day<>half or existing.type_id is distinct from p_type_id then raise exception 'Leave request retry conflict'; end if;
    return existing.id;
  end if;
  if p_type_id is not null then
    select * into ltype from public.hr_leave_types where org_id=p_org_id and id=p_type_id and active;
    if not found then raise exception 'Leave type unavailable'; end if;
  end if;
  if not private.hr_employed_on(p_org_id,auth.uid(),p_leave_date) or not private.hr_employed_on(p_org_id,auth.uid(),last_day) then raise exception 'Leave dates are outside the employment period'; end if;
  if exists(select 1 from public.hr_leave_requests r where r.org_id=p_org_id and r.employee_id=auth.uid() and r.status in ('pending','approved')
    and r.leave_date<=last_day and r.leave_date+r.extra_days>=p_leave_date) then raise exception 'Leave dates overlap another request'; end if;
  select count(*)::integer*(case when half then 1 else 2 end) into units
    from generate_series(0,extra) d where not exists(select 1 from public.hr_leave_holidays h where h.org_id=p_org_id and h.day=p_leave_date+d)
    and (not coalesce((select exclude_weekends from public.hr_leave_policies where org_id=p_org_id and year=leave_year),false) or extract(isodow from p_leave_date+d)<6);
  if units=0 then raise exception 'Choose at least one working date'; end if;
  if p_type_id is not null and ltype.quota_days is not null then
    if coalesce((select sum(charged_half_days) from public.hr_leave_requests
      where org_id=p_org_id and employee_id=auth.uid() and year=leave_year
        and status in ('pending','approved') and type_id=p_type_id),0)+units > ltype.quota_days*2 then
      raise exception 'No leave quota remaining';
    end if;
  elsif private.hr_leave_reserved(p_org_id,auth.uid(),leave_year)+units > account.quota_days*2+account.accrued_half_days+account.carried_half_days-account.carried_out_half_days then
    raise exception 'No leave quota remaining';
  end if;
  insert into public.hr_leave_requests(id,org_id,employee_id,year,leave_date,extra_days,half_day,type_id,charged_half_days,reason)
    values(p_id,p_org_id,auth.uid(),leave_year,p_leave_date,extra,half,p_type_id,units,btrim(p_reason));
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(p_org_id,auth.uid(),'hr_leave_request',p_id,'submitted','Submitted a leave request');
  return p_id;
end;
$$;

commit;
