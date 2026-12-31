-- Profile preferences exist before workspace membership during first-owner setup.
-- Add assurance to the existing own/shared-row policies without narrowing that scope.
-- The shared helper is defined by 20261111090000_org_membership_mfa.sql.

drop policy if exists profiles_mfa_assurance on public.profiles;
create policy profiles_mfa_assurance on public.profiles
  as restrictive for all to authenticated
  using ((select private.session_assurance_allowed()))
  with check ((select private.session_assurance_allowed()));
