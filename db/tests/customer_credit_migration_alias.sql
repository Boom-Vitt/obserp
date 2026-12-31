begin;
create schema if not exists supabase_migrations;
create table if not exists supabase_migrations.schema_migrations(version text primary key,name text);
insert into supabase_migrations.schema_migrations(version,name)
  values('20261118050000','customer_credit_lifecycle')
  on conflict(version) do update set name=excluded.name;
do $$
declare actor uuid := gen_random_uuid(); org uuid := gen_random_uuid(); buyer uuid := gen_random_uuid();
begin
  insert into auth.users(id) values(actor);
  insert into public.organizations(id,name,slug) values(org,'Synthetic credit upgrade','credit-upgrade-'||org);
  insert into public.memberships(org_id,user_id,role) values(org,actor,'owner');
  insert into public.clients(id,org_id,name) values(buyer,org,'Synthetic upgrade buyer');
  insert into public.credit_overrides(org_id,client_id,document_kind,document_id,reason,snapshot,created_by)
    values(org,buyer,'invoice',gen_random_uuid(),'Synthetic historical override','{"amountSatang":123}',actor);
  update public.credit_overrides set consumed_txid=987654321 where org_id=org;
end;
$$;
create temp table credit_upgrade_before as
  select 'private.transaction_credit_checks'::regclass::oid queue_oid,
    'private.finish_document_credit(text,uuid)'::regprocedure::oid finalizer_oid,
    (select to_jsonb(m) from supabase_migrations.schema_migrations m where version='20261118050000') receipt,
    pg_get_functiondef('public.issue_invoice(uuid,uuid,integer,uuid)'::regprocedure) issue_definition,
    pg_get_functiondef('public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid,text,text,text,text)'::regprocedure) checkout_definition,
    (select jsonb_agg(to_jsonb(o) order by id) from public.credit_overrides o) overrides,
    (select proacl from pg_proc where oid='private.credit_issue_invoice_base(uuid,uuid,integer,uuid)'::regprocedure) base_acl;
\ir ../migrations/20261118050001_customer_credit_lifecycle.sql
\ir ../migrations/20261118050001_customer_credit_lifecycle.sql

do $$
begin
  if not exists(select 1 from credit_upgrade_before
    where queue_oid='private.transaction_credit_checks'::regclass::oid
      and finalizer_oid='private.finish_document_credit(text,uuid)'::regprocedure::oid
      and receipt=(select to_jsonb(m) from supabase_migrations.schema_migrations m where version='20261118050000')
      and issue_definition=pg_get_functiondef('public.issue_invoice(uuid,uuid,integer,uuid)'::regprocedure)
      and checkout_definition=pg_get_functiondef('public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid,text,text,text,text)'::regprocedure)
      and overrides is not distinct from (select jsonb_agg(to_jsonb(o) order by id) from public.credit_overrides o)
      and base_acl is not distinct from (select proacl from pg_proc where oid='private.credit_issue_invoice_base(uuid,uuid,integer,uuid)'::regprocedure)) then
    raise exception 'Historical version replay changed existing credit schema, data, receipt or privileges';
  end if;
  if not exists(select 1 from supabase_migrations.schema_migrations where version='20261118050000' and name='customer_credit_lifecycle') then
    raise exception 'Historical credit migration receipt was removed';
  end if;
end;
$$;
rollback;
