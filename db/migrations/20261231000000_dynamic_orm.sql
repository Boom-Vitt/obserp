-- RLS-safe Dynamic ORM metadata, custom records, and append-only audit trail.
-- Zero runtime DDL: custom models (x_*), typed fields, computed int64 satang
-- formulas, workflow states, and records live in tenant-isolated PostgreSQL tables
-- governed by Forced Row Level Security and the locked boombignose_app role.

create schema if not exists private;

do $$
begin
  if not exists (select 1 from pg_roles where rolname = 'boombignose_app') then
    create role boombignose_app nologin noinherit nosuperuser nocreatedb nocreaterole noreplication nobypassrls;
  elsif exists (
    select 1 from pg_roles
    where rolname = 'boombignose_app'
      and (rolcanlogin or rolsuper or rolcreatedb or rolcreaterole or rolreplication or rolbypassrls or rolinherit)
  ) then
    raise exception 'boombignose_app must remain a locked non-privileged role';
  end if;
  if exists (select 1 from pg_roles where rolname = 'boombignose_rest') then
    grant boombignose_app to boombignose_rest;
  end if;
end
$$;

create table if not exists public.orm_models (
  organization_id text not null check (length(organization_id) between 1 and 128),
  model_key text not null check (model_key ~ '^x_[a-z][a-z0-9_]{1,46}$'),
  label_en text not null check (length(label_en) between 1 and 120),
  label_th text not null check (length(label_th) between 1 and 120),
  module text not null check (module in ('accounting', 'supply', 'ops', 'hr', 'hospital', 'custom')),
  extends_target text check (extends_target is null or extends_target ~ '^[a-z][a-z0-9_]{1,47}$'),
  zero_phi boolean not null default true,
  read_cap text not null check (read_cap in ('record:write', 'profit:view', 'payment:verify', 'inventory:manage', 'settings:manage', 'audit:view')),
  write_cap text not null check (write_cap in ('record:write', 'profit:view', 'payment:verify', 'inventory:manage', 'settings:manage', 'audit:view')),
  states jsonb not null default '[]'::jsonb,
  transitions jsonb not null default '{}'::jsonb,
  revision bigint not null default 1 check (revision > 0),
  archived_at timestamptz,
  created_at timestamptz not null,
  updated_at timestamptz not null,
  primary key (organization_id, model_key)
);

create table if not exists public.orm_fields (
  organization_id text not null check (length(organization_id) between 1 and 128),
  model_key text not null,
  field_key text not null check (field_key ~ '^[a-z][a-z0-9_]{1,47}$'),
  label_en text not null check (length(label_en) between 1 and 120),
  label_th text not null check (length(label_th) between 1 and 120),
  field_type text not null check (field_type in ('text', 'integer', 'satang', 'bps', 'boolean', 'date', 'datetime', 'selection', 'many2one', 'many2many', 'computed')),
  required boolean not null default false,
  unique_in_org boolean not null default false,
  readonly boolean not null default false,
  default_value jsonb,
  options jsonb not null default '[]'::jsonb,
  target_model text check (target_model is null or target_model ~ '^x_[a-z][a-z0-9_]{1,46}$'),
  formula text check (formula is null or length(formula) <= 256),
  privacy_class text not null default 'internal' check (privacy_class in ('internal', 'personal', 'sensitive')),
  sort_order integer not null default 0,
  archived_at timestamptz,
  created_at timestamptz not null,
  updated_at timestamptz not null,
  primary key (organization_id, model_key, field_key),
  foreign key (organization_id, model_key) references public.orm_models (organization_id, model_key)
);

create table if not exists public.orm_records (
  organization_id text not null check (length(organization_id) between 1 and 128),
  model_key text not null,
  id text not null check (id ~ '^[A-Za-z0-9][A-Za-z0-9_.:-]{1,63}$'),
  target_ref text check (target_ref is null or target_ref ~ '^[A-Za-z0-9][A-Za-z0-9_.:/#-]{0,63}$'),
  state text check (state is null or state ~ '^[a-z][a-z0-9_]{0,39}$'),
  data jsonb not null default '{}'::jsonb,
  computed jsonb not null default '{}'::jsonb,
  revision bigint not null default 1 check (revision > 0),
  created_by text not null check (length(created_by) between 1 and 128),
  updated_by text not null check (length(updated_by) between 1 and 128),
  archived_at timestamptz,
  created_at timestamptz not null,
  updated_at timestamptz not null,
  primary key (organization_id, model_key, id),
  foreign key (organization_id, model_key) references public.orm_models (organization_id, model_key)
);

create index if not exists orm_records_state_idx
  on public.orm_records (organization_id, model_key, state);
create index if not exists orm_records_target_ref_idx
  on public.orm_records (organization_id, model_key, target_ref)
  where target_ref is not null;
create index if not exists orm_records_data_gin
  on public.orm_records using gin (data jsonb_path_ops);

create table if not exists private.orm_audit_events (
  organization_id text not null check (length(organization_id) between 1 and 128),
  seq bigint not null check (seq > 0),
  action text not null check (action in ('model_upsert', 'field_upsert', 'field_archive', 'template_install', 'record_create', 'record_update', 'record_archive')),
  model_key text not null,
  record_id text,
  actor_user_id text not null check (length(actor_user_id) between 1 and 128),
  revision bigint not null default 1 check (revision > 0),
  summary jsonb not null default '{}'::jsonb,
  created_at timestamptz not null,
  primary key (organization_id, seq)
);

alter table public.orm_models enable row level security;
alter table public.orm_models force row level security;
alter table public.orm_fields enable row level security;
alter table public.orm_fields force row level security;
alter table public.orm_records enable row level security;
alter table public.orm_records force row level security;
alter table private.orm_audit_events enable row level security;
alter table private.orm_audit_events force row level security;

revoke all on public.orm_models, public.orm_fields, public.orm_records from public;
revoke all on private.orm_audit_events from public;

do $$
declare r text;
begin
  foreach r in array array['anon', 'authenticated', 'service_role'] loop
    if exists (select 1 from pg_roles where rolname = r) then
      execute format('revoke all on public.orm_models, public.orm_fields, public.orm_records from %I', r);
      execute format('revoke all on private.orm_audit_events from %I', r);
    end if;
  end loop;
end
$$;

grant usage on schema public, private to boombignose_app;
grant select, insert, update on public.orm_models, public.orm_fields, public.orm_records to boombignose_app;
grant select, insert on private.orm_audit_events to boombignose_app;

do $$
declare t text;
begin
  foreach t in array array['orm_models', 'orm_fields', 'orm_records'] loop
    execute format('create policy tenant_read on public.%I for select to boombignose_app using (organization_id = (select current_setting(''app.organization_id'', true)))', t);
    execute format('create policy tenant_insert on public.%I for insert to boombignose_app with check (organization_id = (select current_setting(''app.organization_id'', true)))', t);
    execute format('create policy tenant_update on public.%I for update to boombignose_app using (organization_id = (select current_setting(''app.organization_id'', true))) with check (organization_id = (select current_setting(''app.organization_id'', true)))', t);
  end loop;
end
$$;

create policy tenant_read on private.orm_audit_events for select to boombignose_app
  using (organization_id = (select current_setting('app.organization_id', true)));
create policy tenant_insert on private.orm_audit_events for insert to boombignose_app
  with check (organization_id = (select current_setting('app.organization_id', true)));

do $$
declare t text;
begin
  if to_regclass('private.guardrail_table_rules') is null then
    return;
  end if;
  foreach t in array array['orm_models', 'orm_fields', 'orm_records'] loop
    insert into private.guardrail_table_rules (schema_name, table_name, access_kind, read_modules, write_modules, reason)
    values ('public', t, 'shared', array[]::text[], array[]::text[], 'obserpd dynamic orm metadata/records store; no API grants, locked to boombignose_app per-org RLS');
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))', t);
  end loop;
end
$$;

do $$
begin
  if to_regclass('public.privacy_classification') is null then
    return;
  end if;
  insert into public.privacy_classification
    (table_name, column_name, classification, protection, review_required)
  select table_name, column_name, classification, 'unverified', true
  from (values
    ('orm_models', 'organization_id', 'internal'),
    ('orm_models', 'model_key', 'internal'),
    ('orm_models', 'label_en', 'internal'),
    ('orm_models', 'label_th', 'internal'),
    ('orm_models', 'module', 'internal'),
    ('orm_models', 'extends_target', 'internal'),
    ('orm_models', 'zero_phi', 'internal'),
    ('orm_models', 'read_cap', 'internal'),
    ('orm_models', 'write_cap', 'internal'),
    ('orm_models', 'states', 'internal'),
    ('orm_models', 'transitions', 'internal'),
    ('orm_models', 'revision', 'internal'),
    ('orm_models', 'archived_at', 'internal'),
    ('orm_models', 'created_at', 'internal'),
    ('orm_models', 'updated_at', 'internal'),
    ('orm_fields', 'organization_id', 'internal'),
    ('orm_fields', 'model_key', 'internal'),
    ('orm_fields', 'field_key', 'internal'),
    ('orm_fields', 'label_en', 'internal'),
    ('orm_fields', 'label_th', 'internal'),
    ('orm_fields', 'field_type', 'internal'),
    ('orm_fields', 'required', 'internal'),
    ('orm_fields', 'unique_in_org', 'internal'),
    ('orm_fields', 'readonly', 'internal'),
    ('orm_fields', 'default_value', 'internal'),
    ('orm_fields', 'options', 'internal'),
    ('orm_fields', 'target_model', 'internal'),
    ('orm_fields', 'formula', 'internal'),
    ('orm_fields', 'privacy_class', 'internal'),
    ('orm_fields', 'sort_order', 'internal'),
    ('orm_fields', 'archived_at', 'internal'),
    ('orm_fields', 'created_at', 'internal'),
    ('orm_fields', 'updated_at', 'internal'),
    ('orm_records', 'organization_id', 'internal'),
    ('orm_records', 'model_key', 'internal'),
    ('orm_records', 'id', 'internal'),
    ('orm_records', 'target_ref', 'internal'),
    ('orm_records', 'state', 'internal'),
    ('orm_records', 'data', 'sensitive'),
    ('orm_records', 'computed', 'internal'),
    ('orm_records', 'revision', 'internal'),
    ('orm_records', 'created_by', 'personal'),
    ('orm_records', 'updated_by', 'personal'),
    ('orm_records', 'archived_at', 'internal'),
    ('orm_records', 'created_at', 'internal'),
    ('orm_records', 'updated_at', 'internal')
  ) as columns(table_name, column_name, classification)
  on conflict (table_name, column_name) do nothing;
end
$$;
