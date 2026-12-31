-- The roles, schemas and default grants the migrations and tests expect, on a plain PostgreSQL 16
-- cluster. pg-stack.sh runs this once as the bootstrap superuser, before the auth schema file and the
-- ERP migrations. :'password' is the job's random password.

-- postgres as the Supabase image leaves it: not a superuser, but it owns the database, creates roles
-- and bypasses RLS. Migrations and tests connect as postgres.
create role postgres login createdb createrole replication bypassrls password :'password';
alter database postgres owner to postgres;
alter database postgres set search_path = "$user", public, extensions;

-- The API roles inherit what is granted to them, as Supabase has made them since 2023 and as the
-- desktop bundle makes them; the audits look for privileges reached that way.
create role anon nologin;
create role authenticated nologin;
create role service_role nologin bypassrls;
-- On PostgreSQL 15 createrole alone let postgres grant these roles on; 16 asks for the admin option.
grant anon, authenticated, service_role to postgres with admin option;
-- Supabase lets postgres set this one superuser parameter; tests use it to skip triggers.
grant set on parameter session_replication_role to postgres;
-- The installed product's auth owner. The auth schema file hands every auth object to it; postgres
-- gets the owner's rights on them (tests drop triggers there) and may hand new auth tables to the role, as
-- the installed product's superuser does when it runs the same migrations.
create role boombignose_auth nologin;
create schema auth authorization boombignose_auth;
grant boombignose_auth to postgres with inherit true, set true;
grant usage on schema auth to postgres, anon, authenticated, service_role;

create schema extensions authorization postgres;
grant usage on schema extensions to anon, authenticated, service_role;
create extension pgcrypto with schema extensions;
-- Supabase lets postgres create and drop pgvector and pgrowlocks (a CRM test creates it if missing);
-- here only a superuser may create them, so postgres creates them as one and owns them as there.
alter role postgres superuser;
set role postgres;
create extension vector with schema extensions;
create extension pgrowlocks with schema extensions;
reset role;
alter role postgres nosuperuser;

-- Supabase's defaults for whatever postgres creates in public; migrations revoke from there.
alter default privileges for role postgres in schema public grant all on tables to anon, authenticated, service_role;
alter default privileges for role postgres in schema public grant all on sequences to anon, authenticated, service_role;
alter default privileges for role postgres in schema public grant all on functions to anon, authenticated, service_role;

-- Storage's tables with the Storage API's columns. Nothing serves files here; migrations add buckets
-- and policies, and tests write rows. postgres owns them so it may add policies, as it may there.
set role postgres;
create schema storage;
grant usage on schema storage to anon, authenticated, service_role;
create table storage.buckets (
  id text primary key,
  name text not null unique,
  owner uuid,
  owner_id text,
  created_at timestamptz default now(),
  updated_at timestamptz default now(),
  public boolean default false,
  avif_autodetection boolean default false,
  file_size_limit bigint,
  allowed_mime_types text[]
);
create table storage.objects (
  id uuid primary key default gen_random_uuid(),
  bucket_id text references storage.buckets(id),
  name text,
  owner uuid,
  owner_id text,
  created_at timestamptz default now(),
  updated_at timestamptz default now(),
  last_accessed_at timestamptz default now(),
  metadata jsonb,
  path_tokens text[] generated always as (string_to_array(name, '/')) stored,
  version text,
  user_metadata jsonb,
  unique (bucket_id, name)
);
alter table storage.buckets enable row level security;
alter table storage.objects enable row level security;
grant all on storage.buckets, storage.objects to anon, authenticated, service_role;
reset role;
