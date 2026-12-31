-- Keep legacy metadata and accounts intact. All members now follow the workspace MFA policy.
create or replace function public.account_guest_exempt(u uuid) returns boolean
language sql stable security definer set search_path='' as $$ select false $$;
