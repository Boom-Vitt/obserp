-- The CLI verifies OS-owned cluster credentials before invoking this private command.
create function private.reset_account_two_step(target uuid)
returns void language plpgsql set search_path = '' as $$
begin
  perform 1 from auth.users where id = target for update;
  if not found then raise exception 'Account not found' using errcode = '22023'; end if;
  perform private.log_security_event(null, 'operator', 'mfa_reset', 'success', null,
    'user', target::text, '{"authority":"operating_system"}'::jsonb, null, null);
  insert into public.audit_log(org_id,entity,entity_id,action,summary,meta)
    select org_id,'membership',target,'mfa_reset',
      'Operating-system owner reset two-step verification and revoked account sessions',
      '{"authority":"operating_system"}'::jsonb from public.memberships where user_id=target;
  delete from auth.mfa_factors where user_id=target;
  delete from auth.sessions where user_id=target;
  delete from auth.refresh_tokens where user_id=target::text;
end;
$$;
revoke all on function private.reset_account_two_step(uuid) from public,anon,authenticated,service_role;
