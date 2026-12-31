-- API requests match lib/auth.ts: only known assurance levels are usable. AAL1 remains
-- sufficient until a live factor is verified; enrolled users must reach AAL2.
-- CREATE OR REPLACE preserves function ownership and existing policy callers.
create or replace function private.session_assurance_allowed()
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select case
    -- SECURITY DEFINER changes current_user; these retain the caller's context.
    -- Seeds carry a synthetic actor but no AAL. SET ROLE API calls never qualify.
    when session_user in ('postgres', 'boombignose')
      and pg_catalog.current_setting('role', true) in ('none', 'postgres', 'boombignose') then true
    when (select auth.uid()) is null then false
    when (select auth.jwt() ->> 'aal') = 'aal2' then true
    when (select auth.jwt() ->> 'aal') = 'aal1' then not exists (
      select 1 from auth.mfa_factors as factor
      where factor.user_id = (select auth.uid()) and factor.status = 'verified'
    )
    else false
  end;
$$;
revoke all on function private.session_assurance_allowed() from public, anon, service_role;
grant execute on function private.session_assurance_allowed() to authenticated;

create or replace function private.is_org_member(target_org uuid)
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select exists (
    select 1 from public.memberships
    where org_id = target_org and user_id = (select auth.uid())
  ) and (select private.session_assurance_allowed());
$$;
revoke execute on function private.is_org_member(uuid) from public, anon;
grant execute on function private.is_org_member(uuid) to authenticated;

create or replace function private.is_org_staff(target_org uuid)
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select exists (
    select 1 from public.memberships
    where org_id = target_org and user_id = (select auth.uid())
      and role in ('owner', 'admin')
  ) and (select private.session_assurance_allowed());
$$;
revoke all on function private.is_org_staff(uuid) from public, anon;
grant execute on function private.is_org_staff(uuid) to authenticated;

create or replace function private.is_org_finance(target_org uuid)
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select exists (
    select 1 from public.memberships
    where org_id = target_org and user_id = (select auth.uid())
      and role in ('owner', 'admin', 'accountant')
  ) and (select private.session_assurance_allowed());
$$;
revoke all on function private.is_org_finance(uuid) from public, anon, service_role;
grant execute on function private.is_org_finance(uuid) to authenticated;
