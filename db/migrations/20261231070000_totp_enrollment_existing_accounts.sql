-- obserpd signs in through the auth role, which cannot read private.authentication_policy. It needs this one
-- flag to send an account that has no factor to TOTP enrollment instead of issuing an aal1 session.
create or replace function public.installation_totp_required()
returns boolean language sql stable security definer set search_path = '' as $$
  select coalesce((select totp_required from private.authentication_policy where singleton), true);
$$;
revoke all on function public.installation_totp_required() from public, anon, authenticated;
grant execute on function public.installation_totp_required() to service_role;
do $$ begin
  if exists (select from pg_roles where rolname = 'boombignose_auth') then
    grant execute on function public.installation_totp_required() to boombignose_auth;
  end if;
end $$;

-- One-time recovery codes use GoTrue's tables: a set per TOTP factor, one hashed row per code, deleted when
-- spent. Deleting the factor (operator reset, erasure) cascades to its codes. Slim installs created the set
-- table without the factor link and never had the codes table.
do $$ begin
  if to_regclass('auth.mfa_recovery_code_sets') is null then
    create table auth.mfa_recovery_code_sets (
      id uuid primary key,
      user_id uuid not null references auth.users(id) on delete cascade,
      created_at timestamptz default now()
    );
  end if;
  if not exists (select from information_schema.columns where table_schema = 'auth'
      and table_name = 'mfa_recovery_code_sets' and column_name = 'mfa_factor_id') then
    alter table auth.mfa_recovery_code_sets
      add column mfa_factor_id uuid references auth.mfa_factors(id) on delete cascade;
  end if;
  if to_regclass('auth.mfa_recovery_codes') is null then
    create table auth.mfa_recovery_codes (
      id uuid primary key,
      mfa_recovery_code_set_id uuid not null references auth.mfa_recovery_code_sets(id) on delete cascade,
      code_hash text not null,
      created_at timestamptz default now()
    );
    create index mfa_recovery_codes_set_idx on auth.mfa_recovery_codes(mfa_recovery_code_set_id);
  end if;
  if exists (select from pg_roles where rolname = 'boombignose_auth') then
    alter table auth.mfa_recovery_code_sets owner to boombignose_auth;
    alter table auth.mfa_recovery_codes owner to boombignose_auth;
  end if;
end $$;
