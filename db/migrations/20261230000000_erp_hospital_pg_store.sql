-- Durable books behind obserpd's /api/v2/erp/* and /api/v2/hospital/* routes when the daemon runs on
-- PostgreSQL (internal/erpmodules/pg_store.go and internal/hospital/pg_store.go). Fixture and mobile
-- daemons keep their books in memory and never touch these tables.
--
-- Each accepted write is one event row, replayed through the same Go rules when a book is loaded, plus
-- normalized rows to query: journal entries and lines, closed periods, and HIS messages. Event and
-- projection rows commit in one transaction. Every amount is bigint satang inside the JSON-safe range.
--
-- Tenancy: every row carries organization_id, and row level security (forced, so the table owner is
-- held to it too) admits only the rows of the organisation the transaction names in the
-- app.organization_id setting. The daemon takes the locked role boombignose_app per transaction; it may
-- read and append, never update or delete. The file also runs on a bare PostgreSQL (the Go store
-- tests), so statements that need Supabase roles or the private guardrail registry are guarded.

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
  -- The native daemon logs in as boombignose_rest and switches to boombignose_app per transaction.
  if exists (select 1 from pg_roles where rolname = 'boombignose_rest') then
    grant boombignose_app to boombignose_rest;
  end if;
end
$$;

-- The write log of the ERP book: seq 1 opens the book (empty or the demonstration), each later row is one
-- accepted write. payload is the request and created_at the instant the book ran it, so a replay is exact.
-- idempotency_key names the record the write created or settled (JE-000012, 2026-11, WO-00004).
create table if not exists public.erp_book_events (
  id bigserial primary key,
  organization_id text not null check (length(organization_id) between 1 and 128),
  seq bigint not null check (seq > 0),
  kind text not null check (kind ~ '^[a-z][a-z_]{0,39}$'),
  idempotency_key text check (length(idempotency_key) between 1 and 128),
  payload jsonb not null,
  created_at timestamptz not null,
  unique (organization_id, seq)
);

-- Posted journal entries; a correction is a new entry that names the one it reverses.
create table if not exists public.erp_journal_entries (
  organization_id text not null,
  entry_id text not null check (entry_id ~ '^JE-[0-9]{6,}$'),
  entry_date date not null,
  memo text check (length(memo) <= 200),
  total_satang bigint not null check (total_satang between 1 and 9007199254740991),
  posted_at timestamptz not null,
  reversal_of text check (reversal_of ~ '^JE-[0-9]{6,}$'),
  event_seq bigint not null,
  primary key (organization_id, entry_id),
  foreign key (organization_id, event_seq) references public.erp_book_events (organization_id, seq)
);
create index if not exists erp_journal_entries_event_idx on public.erp_journal_entries (organization_id, event_seq);

create table if not exists public.erp_journal_lines (
  organization_id text not null,
  entry_id text not null,
  line_no integer not null check (line_no between 1 and 100),
  account text not null check (account ~ '^[0-9]{4}$'),
  debit_satang bigint not null check (debit_satang <= 9007199254740991),
  credit_satang bigint not null check (credit_satang <= 9007199254740991),
  primary key (organization_id, entry_id, line_no),
  foreign key (organization_id, entry_id) references public.erp_journal_entries (organization_id, entry_id),
  check (debit_satang >= 0 and credit_satang >= 0),
  check ((debit_satang > 0) <> (credit_satang > 0))
);

-- One row per month a close locked; the lock date covers that month and every earlier one.
create table if not exists public.erp_closed_periods (
  organization_id text not null,
  period_ym text not null check (period_ym ~ '^20[0-9]{2}-(0[1-9]|1[0-2])$'),
  lock_date date not null,
  closed_at timestamptz not null,
  event_seq bigint not null,
  primary key (organization_id, period_ym),
  foreign key (organization_id, event_seq) references public.erp_book_events (organization_id, seq)
);
create index if not exists erp_closed_periods_event_idx on public.erp_closed_periods (organization_id, event_seq);

-- The write log of the hospital book: seq 1 opens it, then every HIS message that reached the ledger,
-- posted, ignored as a replay or rejected. A posted message key is unique in the database, so a message
-- is posted once even past a stale daemon. The key is the ledger's (hospital, sending app, MSH-10 control
-- id): a control id is unique only per sending system, and the nine demonstration hospitals all start at
-- <date>-0001.
create table if not exists public.hospital_his_events (
  id bigserial primary key,
  organization_id text not null check (length(organization_id) between 1 and 128),
  seq bigint not null check (seq > 0),
  kind text not null check (kind in ('open', 'posted', 'duplicate', 'rejected')),
  hospital_id text check (hospital_id ~ '^[A-Za-z0-9][A-Za-z0-9_.:/#-]{0,63}$'),
  sending_app text check (sending_app ~ '^[A-Za-z0-9][A-Za-z0-9_.:/#-]{0,63}$'),
  message_control_id text check (message_control_id ~ '^[A-Za-z0-9][A-Za-z0-9_.:/#-]{0,63}$'),
  business_date date,
  entry_ref text check (length(entry_ref) <= 220),
  net_satang bigint check (net_satang between -9007199254740991 and 9007199254740991),
  payload jsonb,
  created_at timestamptz not null,
  unique (organization_id, seq),
  check (num_nonnulls(hospital_id, sending_app, message_control_id, business_date) = case kind when 'open' then 0 else 4 end),
  check (num_nonnulls(entry_ref, net_satang) = case kind when 'posted' then 2 else 0 end),
  check ((kind in ('open', 'posted')) = (payload is not null))
);
create unique index if not exists hospital_his_events_posted_key
  on public.hospital_his_events (organization_id, hospital_id, sending_app, message_control_id)
  where kind = 'posted';

alter table public.erp_book_events enable row level security;
alter table public.erp_book_events force row level security;
alter table public.erp_journal_entries enable row level security;
alter table public.erp_journal_entries force row level security;
alter table public.erp_journal_lines enable row level security;
alter table public.erp_journal_lines force row level security;
alter table public.erp_closed_periods enable row level security;
alter table public.erp_closed_periods force row level security;
alter table public.hospital_his_events enable row level security;
alter table public.hospital_his_events force row level security;

-- Read and append the rows of the organisation this transaction names; there is no update or delete policy.
do $$
declare t text;
begin
  foreach t in array array['erp_book_events', 'erp_journal_entries', 'erp_journal_lines', 'erp_closed_periods', 'hospital_his_events'] loop
    execute format('create policy tenant_read on public.%I for select to boombignose_app using (organization_id = (select current_setting(''app.organization_id'', true)))', t);
    execute format('create policy tenant_append on public.%I for insert to boombignose_app with check (organization_id = (select current_setting(''app.organization_id'', true)))', t);
  end loop;
end
$$;

revoke all on public.erp_book_events, public.erp_journal_entries, public.erp_journal_lines,
  public.erp_closed_periods, public.hospital_his_events from public;
revoke all on sequence public.erp_book_events_id_seq, public.hospital_his_events_id_seq from public;
-- Supabase's default privileges hand new public tables to its API roles; take them back where they exist.
do $$
declare r text;
begin
  foreach r in array array['anon', 'authenticated', 'service_role'] loop
    if exists (select 1 from pg_roles where rolname = r) then
      execute format('revoke all on public.erp_book_events, public.erp_journal_entries, public.erp_journal_lines, public.erp_closed_periods, public.hospital_his_events from %I', r);
      execute format('revoke all on sequence public.erp_book_events_id_seq, public.hospital_his_events_id_seq from %I', r);
    end if;
  end loop;
end
$$;

grant usage on schema public to boombignose_app;
grant select, insert on public.erp_book_events, public.erp_journal_entries, public.erp_journal_lines,
  public.erp_closed_periods, public.hospital_his_events to boombignose_app;
grant usage on sequence public.erp_book_events_id_seq, public.hospital_his_events_id_seq to boombignose_app;

-- On the full chain, classify the tables for supabase/audit/guardrails.sql: no API role holds a grant, and
-- the session-assurance restriction every exposed table carries is added as well.
do $$
declare t text;
begin
  if to_regclass('private.guardrail_table_rules') is null then
    return;
  end if;
  foreach t in array array['erp_book_events', 'erp_journal_entries', 'erp_journal_lines', 'erp_closed_periods', 'hospital_his_events'] loop
    insert into private.guardrail_table_rules (schema_name, table_name, access_kind, read_modules, write_modules, reason)
    values ('public', t, 'shared', array[]::text[], array[]::text[], 'obserpd book store; no API grants, the daemon role reads and appends one organisation''s rows');
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))', t);
  end loop;
end
$$;
