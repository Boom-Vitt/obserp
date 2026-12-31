insert into private.guardrail_table_rules values
  ('public','breach_incident_revisions','shared','{}','{}','Owner/admin incident settings; existing staff-only reads and command-only writes remain'),
  ('public','breach_incident_events','shared','{}','{}','Owner/admin incident settings; existing staff-only reads and command-only writes remain');

create policy guardrail_session on public.breach_incident_revisions as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy guardrail_session on public.breach_incident_events as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
