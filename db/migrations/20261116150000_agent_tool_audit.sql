-- AI Agent tool-call audit trail (issue #338).
--
-- Tool calls are appended to public.audit_log with entity 'agent_tool' by the
-- app server, as the acting member. audit_log already has no UPDATE or DELETE
-- policy, so signed-in users cannot change or remove a row.
--
-- A row holds redacted excerpts of tool inputs and outputs, which can cover
-- modules the reader's role cannot open. So these rows are readable by a
-- workspace owner or admin only; accountants keep the rest of the audit log.
create policy agent_tool_audit_staff_only on public.audit_log
  as restrictive for select to authenticated
  using (entity <> 'agent_tool' or private.is_org_staff(org_id));
