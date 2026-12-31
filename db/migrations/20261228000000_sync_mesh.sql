-- Mobile offline synchronization mesh state: enrolled Ed25519 devices,
-- branch-scoped lease TTL bounds (8..168h, default 72h), single-use intent
-- nonces, and PDPA erase_person CryptoErase tombstones.

create table public.mobile_sync_devices (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  device_id text not null check (length(btrim(device_id)) between 1 and 128),
  ed25519_public_key bytea not null check (octet_length(ed25519_public_key) = 32),
  allowed_branches text[] not null default '{}',
  lease_ttl_hours integer not null default 72 check (lease_ttl_hours between 8 and 168),
  revoked_at timestamptz,
  created_at timestamptz not null default now(),
  unique (org_id, device_id),
  foreign key (org_id, user_id) references public.memberships(org_id, user_id) on delete cascade
);

create index mobile_sync_devices_user_id_idx
  on public.mobile_sync_devices(user_id);
create index mobile_sync_devices_org_user_idx
  on public.mobile_sync_devices(org_id, user_id);

alter table public.mobile_sync_devices enable row level security;
alter table public.mobile_sync_devices force row level security;

create policy mobile_sync_devices_member_select
  on public.mobile_sync_devices
  for select
  to authenticated
  using (
    exists (
      select 1 from public.memberships m
      where m.org_id = mobile_sync_devices.org_id
        and m.user_id = (select auth.uid())
        and m.deactivated_at is null
    )
  );

create policy mobile_sync_devices_owner_manage
  on public.mobile_sync_devices
  for all
  to authenticated
  using (user_id = (select auth.uid()))
  with check (user_id = (select auth.uid()));

create table public.mobile_sync_tombstones (
  seq bigserial primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  entity_kind text not null check (entity_kind in ('client', 'patient', 'contact')),
  subject_id uuid not null,
  erase_nonce text not null check (length(btrim(erase_nonce)) between 8 and 128),
  erased_at timestamptz not null default now()
);

create index mobile_sync_tombstones_org_seq_idx
  on public.mobile_sync_tombstones(org_id, seq);

alter table public.mobile_sync_tombstones enable row level security;
alter table public.mobile_sync_tombstones force row level security;

create policy mobile_sync_tombstones_member_select
  on public.mobile_sync_tombstones
  for select
  to authenticated
  using (
    exists (
      select 1 from public.memberships m
      where m.org_id = mobile_sync_tombstones.org_id
        and m.user_id = (select auth.uid())
        and m.deactivated_at is null
    )
  );

create table public.mobile_intent_nonces (
  org_id uuid not null references public.organizations(id) on delete cascade,
  device_id text not null check (length(btrim(device_id)) between 1 and 128),
  nonce text not null check (length(btrim(nonce)) between 8 and 128),
  expires_at timestamptz not null,
  consumed_at timestamptz not null default now(),
  primary key (org_id, device_id, nonce)
);

alter table public.mobile_intent_nonces enable row level security;
alter table public.mobile_intent_nonces force row level security;

create policy mobile_intent_nonces_member_select
  on public.mobile_intent_nonces
  for select
  to authenticated
  using (
    exists (
      select 1 from public.memberships m
      where m.org_id = mobile_intent_nonces.org_id
        and m.user_id = (select auth.uid())
        and m.deactivated_at is null
    )
  );

create or replace function public.record_sync_crypto_erase(
  p_org uuid,
  p_kind text,
  p_subject uuid
)
returns bigint
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_seq bigint;
begin
  if p_org is null or p_subject is null or p_kind not in ('client', 'patient', 'contact') then
    raise exception 'invalid crypto erase arguments';
  end if;

  if not exists (
    select 1
    from public.memberships m
    where m.org_id = p_org
      and m.user_id = (select auth.uid())
      and m.deactivated_at is null
  ) then
    raise exception 'unauthorized organization for sync crypto erase';
  end if;

  insert into public.mobile_sync_tombstones (org_id, entity_kind, subject_id, erase_nonce)
  values (p_org, p_kind, p_subject, replace(pg_catalog.gen_random_uuid()::text, '-', ''))
  returning seq into v_seq;

  return v_seq;
end;
$$;

revoke all on function public.record_sync_crypto_erase(uuid, text, uuid) from public, anon;
grant execute on function public.record_sync_crypto_erase(uuid, text, uuid) to authenticated;

revoke all on public.mobile_sync_devices, public.mobile_sync_tombstones, public.mobile_intent_nonces
  from public, anon, authenticated, service_role;
grant select, insert, update, delete on public.mobile_sync_devices to authenticated;
grant select on public.mobile_sync_tombstones, public.mobile_intent_nonces to authenticated;

insert into private.guardrail_table_rules (schema_name, table_name, access_kind, read_modules, write_modules, reason) values
  ('public', 'mobile_sync_devices', 'shared', array[]::text[], array[]::text[], 'Enrolled mobile sync mesh devices; own-device and workspace-member scoped'),
  ('public', 'mobile_sync_tombstones', 'shared', array[]::text[], array[]::text[], 'Mobile sync PDPA crypto-erase tombstones; workspace-member read, command-only writes'),
  ('public', 'mobile_intent_nonces', 'shared', array[]::text[], array[]::text[], 'Single-use mobile offline intent nonces; workspace-member read, server writes');

do $$
declare t text;
begin
  foreach t in array array['mobile_sync_devices', 'mobile_sync_tombstones', 'mobile_intent_nonces'] loop
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))', t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[])) with check (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))', t);
  end loop;
end;
$$;

insert into public.privacy_classification (table_name, column_name, classification, protection, review_required)
select c.table_name, c.column_name,
  case when c.column_name in ('user_id', 'device_id', 'subject_id') then 'personal' else 'internal' end,
  'unverified', true
from information_schema.columns c
where c.table_schema = 'public'
  and c.table_name in ('mobile_sync_devices', 'mobile_sync_tombstones', 'mobile_intent_nonces')
on conflict do nothing;
