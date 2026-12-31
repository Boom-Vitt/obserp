-- Ordinary audit writers cannot forge server guardrail decisions or human confirmations.
create policy guardrail_audit_trusted on public.audit_log as restrictive for insert to authenticated
  with check (entity <> 'guardrail');

alter table public.security_events
  drop constraint security_events_source_check,
  add constraint security_events_source_check check
    (source in ('auth','mfa','role','operator','backup','update','data_access','break_glass','guardrail'));

create function private.audit_guardrail_security_event()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  if new.entity = 'guardrail' and new.action in ('tool_deny','tool_confirm','tool_confirmed','tool_flag','rate_limited') then
    perform private.log_security_event(new.org_id, 'guardrail', new.action,
      case when new.action in ('tool_deny','tool_flag','rate_limited') then 'denied' else 'success' end,
      new.actor_id, null, null,
      jsonb_strip_nulls(jsonb_build_object(
        'tool', left(new.meta->>'tool', 100),
        'risk', left(new.meta->>'risk', 32),
        'reason', left(new.meta->>'reason', 100),
        'scope', left(new.meta->>'scope', 32))), null, null);
  end if;
  return new;
end;
$$;
revoke all on function private.audit_guardrail_security_event() from public, anon, authenticated, service_role;
create trigger audit_guardrail_security_event after insert on public.audit_log
  for each row execute function private.audit_guardrail_security_event();

create function private.audit_agent_memory_confirmation()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(new.org_id, auth.uid(), 'guardrail', new.id, 'tool_confirmed',
      'AI Agent guardrail: remember_user confirmed by the user',
      '{"tool":"remember_user","risk":"write"}'::jsonb);
  return new;
end;
$$;
revoke all on function private.audit_agent_memory_confirmation() from public, anon, authenticated, service_role;
create trigger audit_agent_memory_confirmation after update of confirmed_at on public.agent_memory_proposals
  for each row when (old.confirmed_at is null and new.confirmed_at is not null)
  execute function private.audit_agent_memory_confirmation();
