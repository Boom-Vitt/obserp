-- #216 third slice, schema. Commands are in 20261202095000_migration_toolkit_commands.sql:
--   * rollback of every data migration batch (state 'reverted', its journals and snapshots);
--   * open AR/AP items carried into the ERP at cutover;
--   * the cutover sign-off and opening-balance lock.
alter table public.migration_batches
  drop constraint migration_batches_entity_check,
  add constraint migration_batches_entity_check check (entity in ('gl_account','vendor','product','opening_balance','open_ar','open_ap','stock_on_hand')),
  drop constraint migration_batches_state_check,
  add constraint migration_batches_state_check check (state in ('approved','imported','reverted')),
  add column reverted_at timestamptz,
  add column reverted_by uuid references auth.users(id),
  -- Opening balance journals of the batch, then their reversals. Balances sum over these entries.
  add column journal_ids uuid[] not null default '{}';
create index migration_batches_reverter on public.migration_batches(reverted_by);
-- The destination row as imported. Rollback removes only rows still equal to it.
alter table public.migration_records add column snapshot jsonb;

-- Legacy open documents carried into the ERP at cutover: the subledger behind the AR/AP control
-- accounts of the opening balances. They are not tax documents and are not reissued as invoices.
create table public.migration_open_items (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  kind text not null check (kind in ('ar','ap')),
  client_id uuid,
  vendor_id uuid,
  document_ref text not null check (length(document_ref) between 1 and 100 and document_ref=btrim(document_ref)),
  document_date date not null check (isfinite(document_date)),
  due_date date check (isfinite(due_date)),
  open_satang bigint not null check (open_satang between 1 and 9007199254740991),
  account_code text not null,
  unique(org_id,id),
  foreign key(org_id,client_id) references public.clients(org_id,id),
  foreign key(org_id,vendor_id) references public.vendors(org_id,id),
  foreign key(org_id,account_code) references public.gl_accounts(org_id,code),
  check ((kind='ar' and client_id is not null and vendor_id is null) or (kind='ap' and vendor_id is not null and client_id is null))
);
create index migration_open_items_client on public.migration_open_items(org_id,client_id);
create index migration_open_items_vendor on public.migration_open_items(org_id,vendor_id);
create index migration_open_items_account on public.migration_open_items(org_id,account_code);

create table public.migration_cutovers (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  freeze_date date not null check (isfinite(freeze_date)),
  set_by uuid not null references auth.users(id),
  owner_signed_by uuid references auth.users(id),
  owner_signed_at timestamptz,
  accountant_signed_by uuid references auth.users(id),
  accountant_signed_at timestamptz,
  locked_at timestamptz,
  check ((owner_signed_by is null)=(owner_signed_at is null)),
  check ((accountant_signed_by is null)=(accountant_signed_at is null)),
  check (locked_at is null or (owner_signed_at is not null and accountant_signed_at is not null))
);
create index migration_cutovers_set_by on public.migration_cutovers(set_by);
create index migration_cutovers_owner on public.migration_cutovers(owner_signed_by);
create index migration_cutovers_accountant on public.migration_cutovers(accountant_signed_by);

alter table public.migration_open_items enable row level security;
alter table public.migration_open_items force row level security;
alter table public.migration_cutovers enable row level security;
alter table public.migration_cutovers force row level security;
revoke all on public.migration_open_items,public.migration_cutovers from public,anon,authenticated,service_role;
grant select on public.migration_open_items,public.migration_cutovers to authenticated;
create policy staff_read on public.migration_open_items for select to authenticated using(private.is_org_staff(org_id));
create policy finance_read on public.migration_cutovers for select to authenticated using(private.is_org_finance(org_id));
insert into private.guardrail_table_rules(schema_name,table_name,access_kind,read_modules,write_modules,reason) values
 ('public','migration_open_items','module',array['import'],array['import'],'Legacy open AR/AP items imported at cutover'),
 ('public','migration_cutovers','module',array['import'],array['import'],'Migration cutover sign-off and opening-balance lock');
do $$
declare t text;
begin
  foreach t in array array['migration_open_items','migration_cutovers'] loop
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id))',t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using(private.has_any_module(org_id,''{import}''::text[]))',t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check(private.has_any_module(org_id,''{import}''::text[]))',t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using(private.has_any_module(org_id,''{import}''::text[])) with check(private.has_any_module(org_id,''{import}''::text[]))',t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using(private.has_any_module(org_id,''{import}''::text[]))',t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using(private.has_module_action(org_id,''import'',''access''))',t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()',t);
  end loop;
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.table_name,c.column_name,case when c.column_name in ('client_id','vendor_id','set_by','owner_signed_by','accountant_signed_by') then 'personal' else 'internal' end,'unverified',true
from information_schema.columns c where c.table_schema='public' and c.table_name in ('migration_open_items','migration_cutovers');
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
 ('migration_batches','reverted_at','internal','unverified',true),
 ('migration_batches','reverted_by','personal','unverified',true),
 ('migration_batches','journal_ids','internal','unverified',true),
 ('migration_records','snapshot','sensitive','unverified',true);
