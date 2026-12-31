-- The HR self-service and leave policy tables are created after the workspace-wide SSO policy sweep (20261122150000).
do $$ declare t text; begin
  foreach t in array array['hr_overtime_windows','hr_overtime_requests','hr_benefit_types','hr_benefit_claims','hr_benefit_receipts','hr_policies','hr_leave_types','hr_leave_holidays','hr_leave_policies'] loop
    execute format('drop policy if exists workspace_sso_session on public.%I',t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id))',t);
  end loop;
end $$;
