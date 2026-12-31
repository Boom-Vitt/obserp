-- Extend only the existing own-record submission commands to the leave:create grant.
-- Their original quota, reporting-line, calendar, audit and retry rules still apply.
create function private.erp_employee_leave_create(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select private.workspace_sso_allowed(p_org) and private.session_assurance_allowed()
    and private.has_module_action(p_org,'leave','create')
$$;
revoke all on function private.erp_employee_leave_create(uuid) from public,anon,authenticated,service_role;
-- Employees can only insert through the quota-checked commands. Keep the HR
-- action check for all other inserts, updates and deletes on these tables.
do $$
declare relation text;
begin
  foreach relation in array array['hr_leave_requests','hr_overtime_requests'] loop
    execute format('drop trigger guard_module_action on public.%I',relation);
    execute format('create trigger guard_module_action before update or delete on public.%I
      for each row execute function private.guard_module_action()',relation);
    execute format('create trigger guard_module_insert before insert on public.%I for each row
      when (not coalesce(new.employee_id=auth.uid() and new.status=''pending'' and private.erp_employee_leave_create(new.org_id),false))
      execute function private.guard_module_action()',relation);
  end loop;
end $$;
create or replace function public.hr_submit_leave(p_org_id uuid,p_id uuid,p_leave_date date,p_reason text,p_end_date date default null,p_half_day boolean default false,p_type_id uuid default null)
returns uuid language plpgsql security definer set search_path='' as $$
declare account public.hr_leave_allowances; existing public.hr_leave_requests; leave_year integer:=extract(year from p_leave_date);
  last_day date:=coalesce(p_end_date,p_leave_date); half boolean:=coalesce(p_half_day,false); extra integer; units integer;
begin
  if not (private.hr_access(p_org_id) or private.erp_employee_leave_create(p_org_id)) then raise exception 'HR access required'; end if;
  if p_id is null or p_leave_date is null or not isfinite(p_leave_date) or not isfinite(last_day) or last_day<p_leave_date
    or extract(year from last_day)<>leave_year or (half and last_day<>p_leave_date)
    or nullif(btrim(p_reason),'') is null or length(btrim(p_reason))>1000 then raise exception 'Invalid leave request'; end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text||':leave-policy',0));
  select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid() and year=leave_year for update;
  if not found then raise exception 'Ask an administrator to set your annual leave allowance'; end if;
  if not (private.hr_access(p_org_id) or private.erp_employee_leave_create(p_org_id)) then raise exception 'HR access required'; end if;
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
create or replace function public.hr_submit_overtime(p_org_id uuid,p_id uuid,p_window_id uuid,p_work_date date,p_minutes integer,p_reason text)
returns uuid language plpgsql security definer set search_path='' as $$
declare existing public.hr_overtime_requests; win public.hr_overtime_windows; work_year integer:=extract(year from p_work_date);
begin
  if not (private.hr_access(p_org_id) or private.erp_employee_leave_create(p_org_id)) then raise exception 'HR access required'; end if;
  if p_id is null or p_work_date is null or not isfinite(p_work_date) or p_minutes is null
    or nullif(btrim(p_reason),'') is null or length(btrim(p_reason))>1000 then raise exception 'Invalid overtime request'; end if;
  -- The allowance row carries the reporting line and serializes every request of one employee and year.
  perform 1 from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid() and year=work_year for update;
  if not found then raise exception 'Ask an administrator to assign your manager for this year'; end if;
  if not (private.hr_access(p_org_id) or private.erp_employee_leave_create(p_org_id)) then raise exception 'HR access required'; end if;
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

-- Own-record functions bind the employee to the authenticated database session.
create function public.erp_ess_me(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare employee uuid:=auth.uid(); result jsonb;
begin
  if employee is null or not private.workspace_sso_allowed(p_org_id) or not private.session_assurance_allowed()
    or not private.has_module_action(p_org_id,'leave','access') then raise insufficient_privilege; end if;
  select jsonb_build_object(
    'payslips',coalesce((select jsonb_agg(jsonb_build_object('period',to_char(s.period_month,'YYYY-MM'),'gross_satang',s.gross_satang,
      'net_pay_satang',s.net_satang,'wht_satang',(select coalesce(sum((l->>'amountSatang')::bigint),0)
        from jsonb_array_elements(s.lines) l where l->>'code'='withholding_tax')) order by s.pay_date desc,s.id)
      from public.payroll_my_payslips(p_org_id) s),'[]'::jsonb),
    'leave_balances',coalesce((select jsonb_agg(jsonb_build_object('year',a.year,'leave_type','annual','remaining_days',
      (2*a.quota_days+a.accrued_half_days+a.carried_half_days-a.carried_out_half_days-private.hr_leave_reserved(p_org_id,employee,a.year))/2.0) order by a.year desc)
      from public.hr_leave_allowances a where a.org_id=p_org_id and a.employee_id=employee),'[]'::jsonb),
    'requests',coalesce((select jsonb_agg(jsonb_strip_nulls(to_jsonb(q)) order by date desc,id) from (
      select id,'leave' kind,leave_date date,upper(status::text) status,charged_half_days/2.0 days,null::integer minutes,null::bigint amount_satang
        from public.hr_leave_requests where org_id=p_org_id and employee_id=employee
      union all select id,'ot',work_date,upper(status::text),null,minutes,null from public.hr_overtime_requests where org_id=p_org_id and employee_id=employee
      union all select c.id,'expense',min(l.spent_on),case c.status when 'submitted' then 'PENDING' else upper(c.status::text) end,null,null,sum(l.amount_satang)::bigint
        from public.expense_claims c join public.expense_lines l on (l.org_id,l.claim_id)=(c.org_id,c.id)
        where c.org_id=p_org_id and c.employee=auth.uid() group by c.id) q),'[]'::jsonb)) into result;
  return result;
end $$;

create function public.erp_ess_submit(p_org_id uuid,p_kind text,p_date date,p_days integer,p_minutes integer,p_amount bigint,p_receipt uuid)
returns jsonb language plpgsql security definer set search_path='' as $$
declare request uuid:=gen_random_uuid(); win uuid; actual bigint; module text:=case p_kind when 'expense' then 'expenses' else 'leave' end;
begin
  if not private.workspace_sso_allowed(p_org_id) or not private.session_assurance_allowed()
    or not private.has_module_action(p_org_id,module,'create') then raise insufficient_privilege; end if;
  if p_days is null or p_minutes is null or p_amount is null or p_date is null or not isfinite(p_date) then raise exception 'Missing date' using errcode='23514'; end if;
  case p_kind
    when 'leave' then
      if p_days not between 1 and 366 or p_minutes<>0 or p_amount<>0 or p_receipt is not null then raise check_violation; end if;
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
      perform public.transition_expense_claim(p_org_id,request,'submitted');
    else raise check_violation;
  end case;
  return jsonb_build_object('id',request,'kind',p_kind,'status','PENDING');
end $$;
revoke all on function public.erp_ess_me(uuid),public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid) from public,anon,service_role;
grant execute on function public.erp_ess_me(uuid),public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid) to authenticated;

create view public.erp_employee_statement with (security_invoker=true) as
select m.org_id,public.erp_ess_me(m.org_id) as statement from public.memberships m
where m.user_id=(select auth.uid()) and private.has_module_action(m.org_id,'leave','access');
grant select on public.erp_employee_statement to authenticated;
