-- Keep OCR accounting confirmation and its trusted decision trail in one transaction.
create function private.audit_agent_ocr_confirmation()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(new.org_id, new.decided_by_id, 'guardrail', new.id, 'tool_confirmed',
      'AI Agent guardrail: propose_ocr_draft confirmed by the user',
      '{"tool":"propose_ocr_draft","risk":"money"}'::jsonb);
  return new;
end;
$$;
revoke all on function private.audit_agent_ocr_confirmation() from public, anon, authenticated, service_role;
create trigger audit_agent_ocr_confirmation after update of status on public.agent_approvals
  for each row when (old.status = 'pending' and new.status = 'approved'
    and new.tool_name = 'propose_ocr_draft')
  execute function private.audit_agent_ocr_confirmation();
