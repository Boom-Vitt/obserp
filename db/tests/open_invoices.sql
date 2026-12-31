begin;
create extension if not exists pgtap with schema extensions;
select plan(6);

insert into auth.users(id,email,email_confirmed_at) values
  ('ab000000-0000-4000-8000-000000000001','open-member@example.test',now()),
  ('ab000000-0000-4000-8000-000000000002','open-outsider@example.test',now());
insert into organizations(id,name,slug) values('ab000000-0000-4000-8000-000000000010','Synthetic open invoices','synthetic-open-invoices');
insert into memberships(org_id,user_id,role) values('ab000000-0000-4000-8000-000000000010','ab000000-0000-4000-8000-000000000001','owner');
insert into clients(id,org_id,name) values('ab000000-0000-4000-8000-000000000011','ab000000-0000-4000-8000-000000000010','Synthetic buyer');
insert into invoices(id,org_id,client_id,number,status,amount_satang) values
  ('ab000000-0000-4000-8000-000000000021','ab000000-0000-4000-8000-000000000010','ab000000-0000-4000-8000-000000000011','OPEN-1','draft',50000),
  ('ab000000-0000-4000-8000-000000000022','ab000000-0000-4000-8000-000000000010','ab000000-0000-4000-8000-000000000011','OPEN-2','draft',70000),
  ('ab000000-0000-4000-8000-000000000023','ab000000-0000-4000-8000-000000000010','ab000000-0000-4000-8000-000000000011','OPEN-3','draft',70000),
  ('ab000000-0000-4000-8000-000000000024','ab000000-0000-4000-8000-000000000010','ab000000-0000-4000-8000-000000000011','OPEN-4','draft',40000),
  ('ab000000-0000-4000-8000-000000000025','ab000000-0000-4000-8000-000000000010','ab000000-0000-4000-8000-000000000011','OPEN-5','cancelled',90000);

select set_config('request.jwt.claims','{"role":"authenticated","sub":"ab000000-0000-4000-8000-000000000001"}',true);
select public.update_business_profile('ab000000-0000-4000-8000-000000000010','Synthetic open seller','Synthetic address',null,'not_registered');
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang)
  select org_id,id,'Synthetic service',amount_satang from public.invoices where id in ('ab000000-0000-4000-8000-000000000021','ab000000-0000-4000-8000-000000000022','ab000000-0000-4000-8000-000000000023');
select public.issue_invoice(org_id,id,version,gen_random_uuid()) from public.invoices where id in ('ab000000-0000-4000-8000-000000000021','ab000000-0000-4000-8000-000000000022','ab000000-0000-4000-8000-000000000023');
insert into payments(org_id,invoice_id,amount_satang,verification_state,verified_by,verification_reference,command_key) values
  ('ab000000-0000-4000-8000-000000000010','ab000000-0000-4000-8000-000000000022',20000,'verified','ab000000-0000-4000-8000-000000000001','partial receipt',gen_random_uuid()),
  ('ab000000-0000-4000-8000-000000000010','ab000000-0000-4000-8000-000000000023',70000,'verified','ab000000-0000-4000-8000-000000000001','full receipt',gen_random_uuid());
insert into public.payment_allocations(org_id,payment_id,invoice_id,amount_satang)
  select org_id,id,invoice_id,amount_satang from public.payments where org_id='ab000000-0000-4000-8000-000000000010' and verification_state='verified';

select results_eq($$select invoice_id,outstanding_satang from open_invoices
  where org_id='ab000000-0000-4000-8000-000000000010' order by invoice_id$$,
  $$values ('ab000000-0000-4000-8000-000000000021'::uuid,50000::bigint),('ab000000-0000-4000-8000-000000000022'::uuid,50000::bigint)$$,
  'issued unpaid and partly paid invoices remain open with the outstanding balance');
select is((select count(*) from open_invoices where org_id='ab000000-0000-4000-8000-000000000010'),2::bigint,'fully paid, draft and cancelled invoices are excluded');

select set_config('request.jwt.claims','{"role":"authenticated","sub":"ab000000-0000-4000-8000-000000000002"}',true);
set local role authenticated;
select is((select count(*) from open_invoices where org_id='ab000000-0000-4000-8000-000000000010'),0::bigint,'non-members see no open invoices');
reset role;

set local role anon;
select throws_ok('select * from open_invoices','42501',null,'anon cannot read open invoices');
reset role;
select ok(not has_table_privilege('anon','public.open_invoices','select'),'anon has no select grant on open_invoices');
select ok(has_table_privilege('authenticated','public.open_invoices','select'),'authenticated has select grant on open_invoices');

select * from finish();
rollback;
