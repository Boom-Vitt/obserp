-- Personal UI preference, version 1. Bundled startup applies pending ERP migrations.
-- Hosted installs use their normal migration deployment. Safe to replay before journaling.
-- NULL means no account preference; clients default to 2D and may retain a device preference.
alter table public.profiles add column if not exists display_mode text;
do $$
begin
  if not exists (
    select 1 from pg_catalog.pg_constraint
    where conrelid = 'public.profiles'::regclass
      and conname = 'profiles_display_mode_check'
  ) then
    alter table public.profiles add constraint profiles_display_mode_check
      check (display_mode in ('2d', '3d'));
  end if;
end;
$$;
comment on column public.profiles.display_mode is 'Personal display preference: 2d or 3d; NULL uses the client default. Independent of task profile.';

-- Existing profiles_update_own policy restricts the authenticated human session to auth.uid().
-- No table-wide write grant, service role, or AI/API credential is introduced.
grant update (display_mode) on public.profiles to authenticated;

-- Administrator verification with the exact provisioned identities is required:
-- human UI session: own display_mode succeeds; another user's row and ungranted columns fail.
-- Existing locale updates remain permitted by the earlier column grant.
-- AI/API read identities: no UPDATE/INSERT/DELETE, including inherited grants and functions.
