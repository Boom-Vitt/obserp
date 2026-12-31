-- The payroll list's run totals (#935): each run with its headcount and the gross, withholding and net of its
-- frozen payslips. It runs with the reader's rights, so the payroll and branch-view RLS of both tables still decide
-- which runs and payslips count.
create view public.payroll_run_totals with (security_invoker=true) as
select r.org_id,r.id,r.kind,r.period_month,r.pay_date,r.status,r.home_branch,
  t.headcount,t.gross_satang,t.wht_satang,t.net_satang
from public.payroll_runs r
cross join lateral (
  select count(*)::integer as headcount,
    coalesce(sum(p.gross_satang),0)::bigint as gross_satang,
    -- payroll_save_run accepts only whole-satang line amounts, the same sum the run's journal posts to 2140.
    coalesce(sum((select sum((l->>'amountSatang')::bigint) from jsonb_array_elements(p.lines) l where l->>'code'='withholding_tax')),0)::bigint as wht_satang,
    coalesce(sum(p.net_satang),0)::bigint as net_satang
  from public.payroll_payslips p
  where p.org_id=r.org_id and p.run_id=r.id
) t;
revoke all on public.payroll_run_totals from public,anon,authenticated,service_role;
grant select on public.payroll_run_totals to authenticated;
