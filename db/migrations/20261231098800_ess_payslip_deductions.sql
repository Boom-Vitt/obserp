-- /self-service showed income, tax and net only, so income minus tax did not equal net: the social security
-- deduction was hidden. Each payslip now also lists its deduction lines summed by code (social security,
-- withholding tax, other), so the page shows net = income minus every deduction. The rest of erp_ess_me is unchanged.
create or replace function public.erp_ess_me(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare employee uuid:=auth.uid(); result jsonb;
begin
  if employee is null or not private.workspace_sso_allowed(p_org_id) or not private.session_assurance_allowed()
    or not private.has_module_action(p_org_id,'leave','access') then raise insufficient_privilege; end if;
  select jsonb_build_object(
    'payslips',coalesce((select jsonb_agg(jsonb_build_object('period',to_char(s.period_month,'YYYY-MM'),'gross_satang',s.gross_satang,
      'net_pay_satang',s.net_satang,'wht_satang',(select coalesce(sum((l->>'amountSatang')::bigint),0)
        from jsonb_array_elements(s.lines) l where l->>'code'='withholding_tax'),
      'deductions',(select coalesce(jsonb_agg(jsonb_build_object('code',d.code,'amount_satang',d.amount)
          order by array_position(array['social_security','withholding_tax','other'],d.code),d.code),'[]'::jsonb)
        from (select l->>'code' code,sum((l->>'amountSatang')::bigint) amount from jsonb_array_elements(s.lines) l
          where l->>'type'='deduction' group by 1) d)) order by s.pay_date desc,s.id)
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
