-- Account sessions remain owned by the sign-in service. No credentials are exposed.
create or replace function private.session_assurance_allowed()
returns boolean language sql stable security definer set search_path = '' as $$
  select case
    when session_user in ('postgres', 'boombignose')
      and pg_catalog.current_setting('role', true) in ('none', 'postgres', 'boombignose') then true
    when (select auth.uid()) is null then false
    -- Legacy externally minted contexts may omit session_id; native sessions may not outlive their row.
    when (select auth.jwt()) ? 'session_id' and not exists (
      select 1 from auth.sessions s where s.user_id = (select auth.uid())
        and s.id::text = (select auth.jwt() ->> 'session_id')
        and (s.not_after is null or s.not_after > now())
    ) then false
    when (select auth.jwt() ->> 'aal') = 'aal2' then true
    when (select auth.jwt() ->> 'aal') = 'aal1' then not exists (
      select 1 from auth.mfa_factors factor
      where factor.user_id = (select auth.uid()) and factor.status = 'verified'
    )
    else false
  end;
$$;

create policy memberships_live_session on public.memberships as restrictive for all to authenticated
  using ((select private.session_assurance_allowed()))
  with check ((select private.session_assurance_allowed()));

create function private.require_account_session()
returns uuid language plpgsql stable security definer set search_path = '' as $$
declare current_id uuid;
begin
  select s.id into current_id from auth.sessions s
    where s.user_id = (select auth.uid()) and s.id::text = (select auth.jwt() ->> 'session_id')
      and (s.not_after is null or s.not_after > now());
  if current_id is null or not private.session_assurance_allowed() then
    raise exception 'A live verified account session is required' using errcode = '42501';
  end if;
  return current_id;
end;
$$;
revoke all on function private.require_account_session() from public, anon, authenticated, service_role;

create function public.list_my_sessions()
returns table(id uuid, created_at timestamptz, refreshed_at timestamptz, device_type text, is_current boolean)
language plpgsql stable security definer set search_path = '' as $$
declare current_id uuid := private.require_account_session();
begin
  return query select s.id, s.created_at, coalesce(s.refreshed_at at time zone 'UTC', s.updated_at, s.created_at),
    case when coalesce(s.user_agent, '') ~* '(android|iphone|ipad|mobile|dart)' then 'mobile'
      when coalesce(s.user_agent, '') ~* '(windows|macintosh|linux|desktop)' then 'desktop'
      else 'browser' end,
    s.id = current_id
  from auth.sessions s where s.user_id = (select auth.uid()) and (s.not_after is null or s.not_after > now())
  order by s.created_at desc nulls last, s.id;
end;
$$;
revoke all on function public.list_my_sessions() from public, anon, service_role;
grant execute on function public.list_my_sessions() to authenticated;

create function public.revoke_my_sessions(p_session_id uuid)
returns table(revoked_count integer, signed_out boolean)
language plpgsql security definer set search_path = '' as $$
declare current_id uuid := private.require_account_session(); deleted integer;
begin
  delete from auth.sessions s where s.user_id = (select auth.uid()) and (p_session_id is null or s.id = p_session_id);
  get diagnostics deleted = row_count;
  return query select deleted, deleted > 0 and (p_session_id is null or p_session_id = current_id);
end;
$$;
revoke all on function public.revoke_my_sessions(uuid) from public, anon, service_role;
grant execute on function public.revoke_my_sessions(uuid) to authenticated;

alter table public.notifications drop constraint notifications_event_check,
  add constraint notifications_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in'));
alter table public.notification_preferences drop constraint notification_preferences_event_check,
  add constraint notification_preferences_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in'));

create function private.notify_account_sign_in()
returns trigger language plpgsql security definer set search_path = '' as $$
declare workspace uuid;
begin
  for workspace in select m.org_id from public.memberships m where m.user_id = new.user_id loop
    perform private.notify(workspace, new.user_id, null, 'new_sign_in',
      'ตรวจสอบเซสชัน หากคุณไม่ได้เข้าสู่ระบบ / Review your sessions if you did not sign in.', '/settings/security');
  end loop;
  return null;
end;
$$;
revoke all on function private.notify_account_sign_in() from public, anon, authenticated, service_role;
create trigger notify_account_sign_in after insert on auth.sessions
  for each row execute function private.notify_account_sign_in();
