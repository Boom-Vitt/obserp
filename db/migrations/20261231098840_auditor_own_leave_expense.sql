-- Owner decision 2026-12-08: an internal auditor files and reads their own leave and their own expense through
-- employee self-service, and reads their own statement. This is the one exception to the auditor no-write rule, and it
-- grants nothing: internal_audit keeps its read-only role_permissions (check_auditor_grant and assert_role_separation
-- still refuse every mutating grant), and only these own-record paths accept the auditor. Overtime stays refused, no
-- decision command (approve, reject, mark paid) changes, and every other write stays closed to an auditor.
-- Ported from #1013 (20261231094500) onto the chain bodies: erp_ess_me keeps payslip deductions and per-type
-- leave balances, hr_submit_leave keeps per-type quotas. Safe to re-run on a database that already applied that file.
begin;

-- Holds internal_audit in this workspace, on an allowed session. Callers file or read only auth.uid()'s own records.
create or replace function private.auditor_self_service(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org) and private.workspace_sso_allowed(p_org) and private.session_assurance_allowed()
    and exists(select 1 from public.user_roles where org_id=p_org and user_id=auth.uid() and role_key='internal_audit')
$$;
revoke all on function private.auditor_self_service(uuid) from public,anon,service_role;
-- The statement view runs as the caller.
grant execute on function private.auditor_self_service(uuid) to authenticated;

-- The module guard runs as the caller even inside definer commands, so the auditor's own rows need a mark it can trust:
-- erp_ess_submit writes one row for its own transaction (clients cannot write this table) and removes it before it
-- returns. While it stands, the guard accepts that caller's own pending leave row and expense create or edit; approve,
-- delete and every other module stay refused.
-- Rule (pr-ci 2026-12-08): the expense exemption in require_module_action checks no row ownership. It is safe only
-- because the mark exists solely inside the erp_ess_submit body, where every write is the caller's own claim. No later
-- change may run any other expense write while the mark stands.
create table if not exists private.auditor_own_writes (
  txid bigint primary key,
  org_id uuid not null,
  user_id uuid not null
);
alter table private.auditor_own_writes enable row level security;
revoke all on private.auditor_own_writes from public, anon, authenticated, service_role;

create or replace function private.auditor_own_write(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select exists(select 1 from private.auditor_own_writes where txid=txid_current() and org_id=p_org and user_id=auth.uid())
$$;
revoke all on function private.auditor_own_write(uuid) from public,anon,service_role;
-- The guard trigger and require_module_action run as the caller.
grant execute on function private.auditor_own_write(uuid) to authenticated;

create or replace function private.require_module_action(p_org_id uuid, p_module text, p_action text)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.has_module_action(p_org_id,p_module,p_action)
    and not (p_module='expenses' and p_action in ('create','edit') and private.auditor_own_write(p_org_id)) then
    raise exception 'Module action permission required' using errcode='42501';
  end if;
end;
$$;

-- Leave rows map to the hr module; the own pending insert also passes under the mark.
drop trigger if exists guard_module_insert on public.hr_leave_requests;
create trigger guard_module_insert before insert on public.hr_leave_requests for each row
  when (not coalesce(new.employee_id=auth.uid() and new.status='pending'
    and (private.erp_employee_leave_create(new.org_id) or private.auditor_own_write(new.org_id)),false))
  execute function private.guard_module_action();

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


-- erp_ess_submit: an auditor files only leave and expense (no overtime) under the mark; the rest is unchanged.
create or replace function public.erp_ess_submit(p_org_id uuid,p_kind text,p_date date,p_days integer,p_minutes integer,p_amount bigint,p_receipt uuid)
returns jsonb language plpgsql security definer set search_path='' as $$
declare request uuid:=gen_random_uuid(); win uuid; actual bigint; module text:=case p_kind when 'expense' then 'expenses' else 'leave' end;
begin
  if not private.workspace_sso_allowed(p_org_id) or not private.session_assurance_allowed() then raise insufficient_privilege; end if;
  if not private.has_module_action(p_org_id,module,'create') then
    -- An auditor files only their own leave or expense; the mark ends with this command.
    if p_kind not in ('leave','expense') or not private.auditor_self_service(p_org_id) then raise insufficient_privilege; end if;
    insert into private.auditor_own_writes(txid,org_id,user_id) values(txid_current(),p_org_id,auth.uid()) on conflict do nothing;
  end if;
  if p_days is null or p_minutes is null or p_amount is null or p_date is null or not isfinite(p_date) then raise exception 'Missing date' using errcode='23514'; end if;
  case p_kind
    when 'leave' then
      if p_days not between 1 and 366 or p_minutes<>0 or p_amount<>0 or p_receipt is not null then raise check_violation; end if;
      -- No leave allowance (days and manager) for that year: OBL03 when HR holds a record for the caller, else OBL01.
      -- The kernel tells them which one to ask HR for.
      if not exists(select 1 from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid() and year=extract(year from p_date)::integer) then
        if exists(select 1 from public.hr_ssf_employees where org_id=p_org_id and member_id=auth.uid()) then
          raise exception 'No leave allowance set for this year' using errcode='OBL03';
        end if;
        raise exception 'Employee record not linked for leave' using errcode='OBL01';
      end if;
      perform public.hr_submit_leave(p_org_id,request,p_date,'Employee self-service',p_date+p_days-1,false,null);
    when 'ot' then
      if p_minutes not between 1 and 1440 or p_days<>0 or p_amount<>0 or p_receipt is not null then raise check_violation; end if;
      select id into win from public.hr_overtime_windows where org_id=p_org_id and p_date between starts_on and ends_on and max_minutes>=p_minutes order by starts_on desc,id limit 1;
      if win is null then raise exception 'No overtime window' using errcode='23514'; end if;
      perform public.hr_submit_overtime(p_org_id,request,win,p_date,p_minutes,'Employee self-service');
    when 'expense' then
      if p_amount not between 1 and 9007199254740991 or p_days<>0 or p_minutes<>0 then raise check_violation; end if;
      if p_receipt is not null then
        select c.id into request from public.ocr_documents o join public.expense_claims c on (c.org_id,c.id)=(o.org_id,o.record_id)
          where o.org_id=p_org_id and o.id=p_receipt and o.record_type='expense_claim' and c.employee=auth.uid() and o.created_by=auth.uid();
        if request is null then raise insufficient_privilege; end if;
        select sum(amount_satang) into actual from public.expense_lines where org_id=p_org_id and claim_id=request
          having min(spent_on)=p_date and max(spent_on)=p_date;
        if actual is distinct from p_amount then raise check_violation; end if;
      else
        select claim_id into strict request from public.capture_expense_claim(p_org_id,request,'Employee expense',p_date,'other','Employee self-service',p_amount);
      end if;
      -- OBL02: transition_expense_claim routes to this year's assigned manager; without one, ask HR for an approver.
      -- The raise also rolls back a claim captured above.
      if not exists(select 1 from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid()
          and year=extract(year from now() at time zone 'Asia/Bangkok')::integer and manager_id is not null) then
        raise exception 'No approver assigned for expenses' using errcode='OBL02';
      end if;
      perform public.transition_expense_claim(p_org_id,request,'submitted');
    else raise check_violation;
  end case;
  delete from private.auditor_own_writes where txid=txid_current();
  return jsonb_build_object('id',request,'kind',p_kind,'status','PENDING');
end $$;

-- The statement and its view: the auditor reads their own, like any leave:access holder.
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


create or replace view public.erp_employee_statement with (security_invoker=true) as
select m.org_id,public.erp_ess_me(m.org_id) as statement from public.memberships m
where m.user_id=(select auth.uid())
  and (private.has_module_action(m.org_id,'leave','access') or private.auditor_self_service(m.org_id));

commit;
