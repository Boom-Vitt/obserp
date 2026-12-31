-- Owner decision 2026-12-08: HR staff get a read-only employee directory; the accountant does not (PR #319 rule:
-- social-security reporting only, no personnel list). hr_ssf_employees shows a row without an SSF number only to owner
-- and admin, and hr_employee_records is RPC-only, so the list reads through this definer directory. It is gated on
-- holding an HR role (owner, admin, hr, hr_manager), not on hr:access, which the accountant and credentialing roles
-- also hold, and on the caller's branch scope like erp_inventory_directory (an HR role needs a branch binding, and an
-- employee with no branch is listed to owner and admin only). It returns name, employee code, branch,
-- department, position, employment dates and whether the contract has ended (not its date). No SSF number, national
-- ID, tax ID, bank account or note.
-- Ported from #1016 (20261231094200); safe to re-run on a database that already applied that file.
begin;

create or replace function private.erp_hr_employee_directory(p_org uuid)
returns table(id uuid, org_id uuid, employee_code text, full_name text, home_branch text, department text,
  "position" text, hire_date date, termination_date date, contract_ended boolean)
language sql stable security definer set search_path='' as $$
  select e.id,e.org_id,e.employee_code,e.full_name,e.home_branch,r.department,r.position,e.hire_date,e.termination_date,
    coalesce(r.contract_end<(now() at time zone 'Asia/Bangkok')::date,false)
  from public.hr_ssf_employees e
  left join public.hr_employee_records r on r.org_id=e.org_id and r.employee_id=e.id
  where e.org_id=p_org
    and (select private.session_assurance_allowed()) and private.workspace_sso_allowed(p_org)
    -- Unbound, or bound and active, as in erp_scope_allows: a pending or deactivated HR binding does not count.
    and exists(select 1 from public.user_roles u left join public.staff_role_bindings b using(org_id,user_id,role_key)
      where u.org_id=p_org and u.user_id=(select auth.uid()) and u.role_key in ('owner','admin','hr','hr_manager')
      and (b.role_key is null or b.active))
    -- An employee with no branch is in no HR role's branch scope: owner and admin only, as in the inventory directory.
    and (e.home_branch is not null or exists(select 1 from public.user_roles u where u.org_id=p_org
      and u.user_id=(select auth.uid()) and u.role_key in ('owner','admin')))
    and private.erp_scope_allows(p_org,'{hr}','access',array_remove(array[e.home_branch],null),'{}')
    and private.in_viewed_branch(p_org,e.home_branch)
$$;
revoke all on function private.erp_hr_employee_directory(uuid) from public,anon,service_role;
grant execute on function private.erp_hr_employee_directory(uuid) to authenticated;
create or replace view public.erp_hr_employee_directory with(security_invoker=true) as
  select d.* from public.memberships m cross join lateral private.erp_hr_employee_directory(m.org_id) d
  where m.user_id=(select auth.uid());
revoke all on public.erp_hr_employee_directory from public,anon,authenticated,service_role;
grant select on public.erp_hr_employee_directory to authenticated;

-- Commander ruling 2026-12-08: the social-security report on posted payroll needs the social-security viewer only
-- (hr access and finance membership), not payroll access, so the accountant's filing does not hang on a payroll key.
-- It returns only what the filing needs: member and employee ids, employee name, and the employee and employer
-- social_security contribution totals of posted runs in the month.
create or replace function public.hr_ssf_posted_payroll(p_org_id uuid,p_month text)
returns table(member_id uuid,employee_id uuid,employee_name text,employee_satang bigint,employer_satang bigint)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.hr_ssf_viewer(p_org_id) then
    raise exception 'Social Security report access required';
  end if;
  perform private.ssf_month_start(p_month);
  return query
    select p.employee_id,e.id,max(p.employee_name),
      sum(coalesce((select sum((l->>'amountSatang')::bigint) from jsonb_array_elements(p.lines) l
        where l->>'code'='social_security' and l->>'type'='deduction'),0))::bigint,
      sum(coalesce((select sum((l->>'amountSatang')::bigint) from jsonb_array_elements(p.lines) l
        where l->>'code'='social_security' and l->>'type'='employer'),0))::bigint
    from public.payroll_runs r join public.payroll_payslips p on p.org_id=r.org_id and p.run_id=r.id
      left join public.hr_ssf_employees e on e.org_id=p.org_id and e.member_id=p.employee_id
    where r.org_id=p_org_id and r.status='posted' and r.period_month=private.ssf_month_start(p_month)
    group by p.employee_id,e.id order by p.employee_id;
end;
$$;

commit;
