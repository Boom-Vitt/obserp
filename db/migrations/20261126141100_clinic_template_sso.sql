-- Note templates are created after the workspace SSO policy backfill.
drop policy if exists workspace_sso_session on public.clinic_note_templates;
create policy workspace_sso_session on public.clinic_note_templates
  as restrictive for all to authenticated
  using(private.workspace_sso_allowed(org_id))
  with check(private.workspace_sso_allowed(org_id));
