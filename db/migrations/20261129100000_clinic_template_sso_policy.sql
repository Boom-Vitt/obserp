-- main also adds this policy in 20261126141100_clinic_template_sso.sql; replace it instead of failing on a second create.
drop policy if exists workspace_sso_session on public.clinic_note_templates;
create policy workspace_sso_session on public.clinic_note_templates
  as restrictive for all to authenticated
  using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id));
