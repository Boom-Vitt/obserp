-- Native hospital back-office writes are replayed with the HIS book. The
-- event log is only available through the capability-checked native API.
create table private.hospital_workflow_events (
  organization_id text not null check (length(organization_id) between 1 and 128),
  seq bigint not null check (seq > 0),
  kind text not null check (kind in ('doctor_fee', 'mixed_vat', 'dispense', 'longstay', 'amortise', 'void_amortisation')),
  record_ref text not null check (length(record_ref) between 1 and 160),
  payload jsonb not null,
  record jsonb not null,
  created_at timestamptz not null,
  primary key (organization_id, seq),
  unique (organization_id, kind, record_ref)
);

alter table private.hospital_workflow_events enable row level security;
alter table private.hospital_workflow_events force row level security;
revoke all on private.hospital_workflow_events from public, anon, authenticated, service_role;
grant usage on schema private to boombignose_app;
grant select, insert on private.hospital_workflow_events to boombignose_app;

create policy tenant_read on private.hospital_workflow_events for select to boombignose_app
  using (organization_id = (select current_setting('app.organization_id', true)));
create policy tenant_append on private.hospital_workflow_events for insert to boombignose_app
  with check (organization_id = (select current_setting('app.organization_id', true)));
