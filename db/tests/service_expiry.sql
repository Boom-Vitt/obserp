-- Local pgTAP fixture only: model an agreement accepted before its validity
-- ended. Restore enforcement before exercising the real command; rollback all.
begin;
create extension if not exists pgtap with schema extensions;
select plan(3);
-- Self-contained fixture (cleanup 266): the seed workspace, owner and client this file used to borrow from seed.sql.
insert into auth.users(id,email,email_confirmed_at) values('b0000000-0000-0000-0000-000000000001','synthetic-seed-owner@example.invalid',now()) on conflict do nothing;
insert into public.organizations(id,name,slug) values('a0000000-0000-0000-0000-000000000001','Synthetic seed workspace','synthetic-seed-workspace') on conflict do nothing;
insert into public.memberships(org_id,user_id,role) values('a0000000-0000-0000-0000-000000000001','b0000000-0000-0000-0000-000000000001','owner') on conflict do nothing;
select set_config('request.jwt.claims','{"aal":"aal1","role":"authenticated","sub":"b0000000-0000-0000-0000-000000000001"}',true);
insert into public.clients(id,org_id,name) values('c0000000-0000-0000-0000-000000000001','a0000000-0000-0000-0000-000000000001','Synthetic seed client') on conflict do nothing;
insert into public.quotes(id,org_id,client_id,number)
values('ee200000-0000-4000-8000-000000000001','a0000000-0000-0000-0000-000000000001','c0000000-0000-0000-0000-000000000001','EXPIRED-ACCEPTED-TEST');
insert into public.quote_items(org_id,quote_id,description,quantity,unit_price_satang) values('a0000000-0000-0000-0000-000000000001','ee200000-0000-4000-8000-000000000001','Past agreement',1,1000);
update public.quotes set status='sent' where id='ee200000-0000-4000-8000-000000000001';
update public.quotes set status='accepted' where id='ee200000-0000-4000-8000-000000000001';
set constraints all immediate;
alter table public.quotes disable trigger guard_quote_record;
update public.quotes set valid_until=current_date-1 where id='ee200000-0000-4000-8000-000000000001';
alter table public.quotes enable trigger guard_quote_record;
select set_config('request.jwt.claim.sub','b0000000-0000-0000-0000-000000000001',true);
select lives_ok($$select public.convert_accepted_quote('a0000000-0000-0000-0000-000000000001','ee200000-0000-4000-8000-000000000001','ee200000-0000-4000-8000-000000000002')$$,'accepted agreement can convert after its validity date');
select is((select count(*) from public.invoices where source_quote_id='ee200000-0000-4000-8000-000000000001'),1::bigint,'one invoice from the still-valid acceptance');
select is((select count(*) from public.quote_conversion_requests where key='ee200000-0000-4000-8000-000000000002'),1::bigint,'successful command retains its idempotency claim');
select * from finish();
rollback;
