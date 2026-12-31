-- #257: tax and national IDs are masked for readers, encrypted at rest and
-- revealed only on purpose with an audit event. Fake values only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.tx(n integer) returns uuid language sql immutable as $$select ('25790000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
create function pg_temp.tx_cipher(v text default '1') returns text language sql immutable as $$select 'p1.'||v||'.'||repeat('A',16)||'.'||repeat('B',22)||'.'||repeat('C',20)$$;
create function pg_temp.tx_lookup(n integer, k text default 'a') returns text language sql immutable as $$select repeat(k,64)||'.'||lpad(n::text,64,'0')$$;
create function pg_temp.tx_login(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('sub',pg_temp.tx(n),'session_id',pg_temp.tx(n+50),'role','authenticated','aal','aal2')::text,true)
$$;
grant execute on function pg_temp.tx(integer), pg_temp.tx_login(integer) to authenticated;
insert into auth.users(id) select pg_temp.tx(n) from generate_series(1,5) n;
insert into auth.sessions(id,user_id,created_at,updated_at) select pg_temp.tx(n+50),pg_temp.tx(n),now(),now() from generate_series(1,5) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at) select pg_temp.tx(n+70),pg_temp.tx(n),'totp','verified',now(),now() from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.tx(10),'Synthetic Tax Workspace','synthetic-tax-ids'),(pg_temp.tx(11),'Synthetic Foreign Workspace','synthetic-tax-foreign');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.tx(10),pg_temp.tx(1),'owner'),(pg_temp.tx(10),pg_temp.tx(2),'accountant'),
  (pg_temp.tx(10),pg_temp.tx(3),'member'),(pg_temp.tx(11),pg_temp.tx(4),'owner'),(pg_temp.tx(10),pg_temp.tx(5),'member');
-- A warehouse role has no finance module, so it cannot ask for an issuance reveal.
delete from public.user_roles where org_id=pg_temp.tx(10) and user_id=pg_temp.tx(5);
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.tx(10),pg_temp.tx(5),'warehouse');

-- Writes keep working; plaintext never stays in the readable column.
insert into public.clients(id,org_id,name,tax_id,billing_address) values(pg_temp.tx(20),pg_temp.tx(10),'Synthetic Buyer','0000000000001','1 Example Road');
insert into public.vendors(id,org_id,name,tax_id) values(pg_temp.tx(21),pg_temp.tx(10),'Synthetic Vendor','0000000000002');
select pg_temp.tx_login(1);
select public.update_business_profile(pg_temp.tx(10),'Synthetic Seller','1 Seller Road','0000000000003','not_registered');
select public.payroll_set_tax_profile(pg_temp.tx(10),pg_temp.tx(3),2090,true,'0000000000004',0);
select public.payroll_set_tax_profile(pg_temp.tx(10),pg_temp.tx(3),2090,false,'xxxxxxxxxx004',0);
select is((select tax_id from public.clients where id=pg_temp.tx(20)),'xxxxxxxxxx001','client column holds only the mask');
select is((select tax_id from public.vendors where id=pg_temp.tx(21)),'xxxxxxxxxx002','vendor column holds only the mask');
select is((select tax_id from public.org_settings where org_id=pg_temp.tx(10)),'xxxxxxxxxx003','organization column holds only the mask');
select is((select tax_id from public.payroll_tax_profiles where employee_id=pg_temp.tx(3) and tax_year=2090),'xxxxxxxxxx004','payroll column holds only the mask');
select is((select legacy from public.protected_tax_ids where source='payroll' and record_id=pg_temp.tx(3) and record_year=2090),'0000000000004','a payroll upsert resubmitting the mask keeps the ID');
select is((select count(*) from public.protected_tax_ids where org_id=pg_temp.tx(10) and legacy is not null),4::bigint,'values wait as server-only legacy until the server encrypts them');
select ok(not has_table_privilege('authenticated','public.protected_tax_ids','select'),'sessions cannot read protected tax IDs');
select ok(not has_table_privilege('anon','public.protected_tax_ids','select'),'anonymous callers cannot read protected tax IDs');
select ok(not has_table_privilege('service_role','public.protected_tax_ids','select'),'even the service role reads only through commands');
select ok(not has_function_privilege('authenticated','public.tax_id_protect_batch(uuid,uuid,jsonb,integer)','execute'),'sessions cannot fetch legacy plaintext');
select ok(not has_function_privilege('authenticated','public.tax_id_protect_commit(uuid,uuid,text,uuid,integer,text,text,text)','execute'),'sessions cannot fabricate envelopes');
select ok(not has_function_privilege('authenticated','private.tax_id_for_issue(uuid,text,uuid,integer)','execute'),'sessions cannot call the issuance reader');
select ok(not has_function_privilege('anon','public.reveal_tax_ids(uuid,text,jsonb)','execute'),'anonymous callers cannot reveal');

-- Edits: the unchanged mask keeps the value; another mask or a malformed ID is refused.
update public.clients set name='Synthetic Buyer Renamed',tax_id='xxxxxxxxxx001' where id=pg_temp.tx(20);
select is((select legacy from public.protected_tax_ids where record_id=pg_temp.tx(20)),'0000000000001','resubmitting the mask keeps the stored ID');
select throws_ok($$update public.clients set tax_id='xxxxxxxxxx999' where id=pg_temp.tx(20)$$,'23514',null,'a different mask cannot replace the ID');
select throws_ok($$update public.clients set tax_id='123' where id=pg_temp.tx(20)$$,'23514',null,'a client ID must have 13 digits');
select throws_ok($$update public.vendors set tax_id='xxxxxxx123' where id=pg_temp.tx(21)$$,'23514',null,'a vendor ID cannot be set to a mask');
select lives_ok($$select public.update_business_profile(pg_temp.tx(10),'Synthetic Seller','1 Seller Road','xxxxxxxxxx003','not_registered')$$,'the business profile form may resubmit its mask');
select is((select legacy from public.protected_tax_ids where source='org' and record_id=pg_temp.tx(10)),'0000000000003','the profile mask keeps the seller ID');
select throws_ok($$select public.update_business_profile(pg_temp.tx(10),'Synthetic Seller','1 Seller Road','xxxxxxxxxx777','not_registered')$$,'P0001','Invalid business profile','another mask is not a tax ID');
select lives_ok($$select public.save_tax_invoice_template(pg_temp.tx(10),'{"seller_phone":"","branch_code":"00000","copy_label":""}'::jsonb)$$,'an upsert that omits the ID keeps it');
select is((select count(*) from public.protected_tax_ids where source='org' and record_id=pg_temp.tx(10)),1::bigint,'the seller ID survives unrelated profile upserts');

-- Readers: sessions see masks; the protected table is closed.
set local role authenticated;
select pg_temp.tx_login(3);
select is((select count(*)::int from public.clients where id=pg_temp.tx(20)),0,'a plain member without clients sees no clients');
select throws_ok($$select legacy from public.protected_tax_ids$$,'42501',null,'direct SQL cannot read legacy values');
select throws_ok($$select * from public.reveal_tax_ids(pg_temp.tx(10),'tax_filing','[{"source":"client","id":"25790000-0000-4000-8000-000000000020"}]')$$,'42501',null,'a member cannot reveal for filing');
select throws_ok($$select * from public.reveal_tax_ids(pg_temp.tx(10),'payroll_filing','[{"source":"org","id":"25790000-0000-4000-8000-000000000010"}]')$$,'42501',null,'payroll filing needs payroll access');
select throws_ok($$select * from public.reveal_tax_ids(pg_temp.tx(10),'tax_invoice','[{"source":"client","id":"25790000-0000-4000-8000-000000000020"}]')$$,'42501',null,'a member without finance cannot ask for an issuance reveal');
select pg_temp.tx_login(2);
select is((select legacy from public.reveal_tax_ids(pg_temp.tx(10),'tax_invoice','[{"source":"client","id":"25790000-0000-4000-8000-000000000020"}]')),null,'issuance reveal never returns plaintext to a session');
select pg_temp.tx_login(2);
select is((select tax_id from public.clients where id=pg_temp.tx(20)),'xxxxxxxxxx001','an accountant lists the client mask');
select pg_temp.tx_login(5);
select throws_ok($$select * from public.reveal_tax_ids(pg_temp.tx(10),'tax_invoice','[{"source":"client","id":"25790000-0000-4000-8000-000000000020"}]')$$,'42501',null,'a role without finance cannot ask for an issuance reveal');
select pg_temp.tx_login(4);
select is((select count(*) from public.reveal_tax_ids(pg_temp.tx(11),'tax_filing','[{"source":"client","id":"25790000-0000-4000-8000-000000000020"}]')),0::bigint,'another workspace cannot reach these IDs');
select pg_temp.tx_login(2);
select throws_ok($$select * from public.reveal_tax_ids(pg_temp.tx(10),'tax_filing','[{"source":"payroll","id":"25790000-0000-4000-8000-000000000020"}]')$$,'22023',null,'a filing purpose is limited to its sources');
select throws_ok($$select * from public.reveal_tax_ids(pg_temp.tx(10),'marketing','[{"source":"client","id":"25790000-0000-4000-8000-000000000020"}]')$$,'22023',null,'an unknown purpose is refused');
select is((select legacy from public.reveal_tax_ids(pg_temp.tx(10),'tax_filing','[{"source":"client","id":"25790000-0000-4000-8000-000000000020"}]')),'0000000000001','an accountant reveals a legacy value for filing');
reset role;
select is((select count(*) from public.security_events where org_id=pg_temp.tx(10) and event='field_revealed' and target_type='tax_id'),2::bigint,'each reveal leaves a durable audit event');
select ok((select bool_and(meta->>'purpose' in ('tax_invoice','tax_filing')) from public.security_events where org_id=pg_temp.tx(10) and event='field_revealed'),'the audit records the purpose');
select ok(not exists(select 1 from public.security_events where org_id=pg_temp.tx(10) and meta::text ~ '000000000000[0-9]'),'audit events contain no ID values');

-- Server encryption: bounded batches, compare-and-swap, stable lookup key.
set local role service_role;
select throws_ok($$select * from public.tax_id_protect_batch(pg_temp.tx(10),pg_temp.tx(2),null,10)$$,'42501',null,'migration needs an owner or admin');
select throws_ok($$select * from public.tax_id_protect_batch(pg_temp.tx(10),pg_temp.tx(4),'[]'::jsonb,10)$$,'42501',null,'a foreign actor cannot protect this workspace');
select is((select count(*) from public.tax_id_protect_batch(pg_temp.tx(10),pg_temp.tx(1),null,10)),4::bigint,'the owner migration sees each legacy value');
select is((select legacy from public.tax_id_protect_batch(pg_temp.tx(10),pg_temp.tx(3),'[{"source":"client","id":"25790000-0000-4000-8000-000000000020","year":0}]'::jsonb,10)),'0000000000001','a write protects just its own rows');
select is(public.tax_id_protect_commit(pg_temp.tx(10),pg_temp.tx(1),'client',pg_temp.tx(20),0,'stale',pg_temp.tx_cipher(),pg_temp.tx_lookup(1)),false,'a stale value cannot be overwritten');
select is(public.tax_id_protect_commit(pg_temp.tx(10),pg_temp.tx(1),'client',pg_temp.tx(20),0,'0000000000001',pg_temp.tx_cipher(),pg_temp.tx_lookup(1)),true,'the envelope atomically replaces the legacy value');
select is(public.tax_id_protect_commit(pg_temp.tx(10),pg_temp.tx(1),'client',pg_temp.tx(20),0,'0000000000001',pg_temp.tx_cipher(),pg_temp.tx_lookup(1)),false,'a retry is idempotent');
select throws_ok($$select public.tax_id_protect_commit(pg_temp.tx(10),pg_temp.tx(1),'vendor',pg_temp.tx(21),0,'0000000000002',pg_temp.tx_cipher(),pg_temp.tx_lookup(2,'b'))$$,'55000',null,'a replacement lookup key fails closed');
select throws_ok($$select public.tax_id_protect_commit(pg_temp.tx(10),pg_temp.tx(1),'vendor',pg_temp.tx(21),0,'0000000000002','p1.not-an-envelope',pg_temp.tx_lookup(2))$$,'22023',null,'a malformed envelope is refused');
select is(public.tax_id_protect_commit(pg_temp.tx(10),pg_temp.tx(1),'org',pg_temp.tx(10),0,'0000000000003',pg_temp.tx_cipher(),pg_temp.tx_lookup(3)),true,'the seller ID is encrypted');
reset role;
select ok((select ciphertext is not null and legacy is null and ciphertext !~ '0000000000001' from public.protected_tax_ids where record_id=pg_temp.tx(20)),'direct privileged SQL holds only the envelope');
select is((select count(*) from public.audit_log where org_id=pg_temp.tx(10) and entity='tax_id' and action='encrypted'),2::bigint,'each encryption is audited');
select is((select purpose from private.privacy_encrypted_fields where source='tax_id' and id=pg_temp.tx(20)::text),'tax_id.client','key rotation covers protected tax IDs');
set local role authenticated;
select pg_temp.tx_login(2);
select ok((select ciphertext is not null and legacy is null from public.reveal_tax_ids(pg_temp.tx(10),'tax_filing','[{"source":"client","id":"25790000-0000-4000-8000-000000000020"}]')),'an encrypted ID is revealed only as an envelope');
reset role;

-- Issuance reads legacy values itself and needs the server's proof for encrypted ones.
select is(private.tax_id_for_issue(pg_temp.tx(10),'vendor',pg_temp.tx(21)),'0000000000002','issuance reads a legacy value');
select throws_ok($$select private.tax_id_for_issue(pg_temp.tx(10),'client',pg_temp.tx(20))$$,'55000',null,'an encrypted value without proof fails closed');
select set_config('request.headers',jsonb_build_object('x-obserp-tax-reveal',jsonb_build_array(jsonb_build_object('s','client','i',pg_temp.tx(20),'y',0,'v','0000000000999','l',pg_temp.tx_lookup(1)))::text)::text,true);
select throws_ok($$select private.tax_id_for_issue(pg_temp.tx(10),'client',pg_temp.tx(20))$$,'55000',null,'a substituted value does not match the stored mask');
select set_config('request.headers',jsonb_build_object('x-obserp-tax-reveal',jsonb_build_array(jsonb_build_object('s','client','i',pg_temp.tx(20),'y',0,'v','0000000000001','l',pg_temp.tx_lookup(9)))::text)::text,true);
select throws_ok($$select private.tax_id_for_issue(pg_temp.tx(10),'client',pg_temp.tx(20))$$,'55000',null,'a guessed lookup is refused');
select set_config('request.headers','not json',true);
select throws_ok($$select private.tax_id_for_issue(pg_temp.tx(10),'client',pg_temp.tx(20))$$,'55000',null,'a malformed header fails closed');
select set_config('request.headers','',true);
select set_config('obserp.tax_reveal',jsonb_build_array(jsonb_build_object('s','client','i',pg_temp.tx(20),'y',0,'v','0000000000001','l',pg_temp.tx_lookup(1)))::text,true);
select is(private.tax_id_for_issue(pg_temp.tx(10),'client',pg_temp.tx(20)),'0000000000001','a command parameter carries the proof for many payees');
select set_config('obserp.tax_reveal','',true);

-- End to end: an invoice snapshot keeps the full seller and buyer IDs.
insert into public.invoices(id,org_id,client_id,number) values(pg_temp.tx(30),pg_temp.tx(10),pg_temp.tx(20),'TAX-ID-DRAFT');
insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang) values(pg_temp.tx(10),pg_temp.tx(30),'Synthetic service',100000);
select pg_temp.tx_login(1);
select throws_ok($$select public.issue_invoice(pg_temp.tx(10),pg_temp.tx(30),(select version from public.invoices where id=pg_temp.tx(30)),pg_temp.tx(31))$$,'55000',null,'issuing without the server reveal fails closed and burns nothing');
select is((select count(*) from public.invoice_snapshots where invoice_id=pg_temp.tx(30)),0::bigint,'no snapshot was written');
select set_config('request.headers',jsonb_build_object('x-obserp-tax-reveal',jsonb_build_array(
  jsonb_build_object('s','org','i',pg_temp.tx(10),'y',0,'v','0000000000003','l',pg_temp.tx_lookup(3)),
  jsonb_build_object('s','client','i',pg_temp.tx(20),'y',0,'v','0000000000001','l',pg_temp.tx_lookup(1)))::text)::text,true);
select lives_ok($$select public.issue_invoice(pg_temp.tx(10),pg_temp.tx(30),(select version from public.invoices where id=pg_temp.tx(30)),pg_temp.tx(31))$$,'the server-revealed IDs issue the invoice');
select is((select snapshot->'seller'->>'taxId'||'/'||(snapshot->'buyer'->>'taxId') from public.invoice_snapshots where invoice_id=pg_temp.tx(30)),'0000000000003/0000000000001','the issued snapshot carries the full IDs');
select set_config('request.headers','',true);

-- Clearing or deleting removes the protected value.
update public.vendors set tax_id=null where id=pg_temp.tx(21);
select is((select count(*) from public.protected_tax_ids where record_id=pg_temp.tx(21)),0::bigint,'clearing the ID removes the protected value');
delete from public.payroll_tax_profiles where employee_id=pg_temp.tx(3);
select is((select count(*) from public.protected_tax_ids where source='payroll'),0::bigint,'deleting the row removes the protected value');

-- A failed audit blocks the reveal result.
create function pg_temp.tx_reject_audit() returns trigger language plpgsql as $$begin raise exception 'Synthetic tax ID audit failure'; end$$;
create trigger synthetic_tax_id_audit_failure before insert on public.security_events for each row execute function pg_temp.tx_reject_audit();
set local role authenticated;
select pg_temp.tx_login(1);
select throws_ok($$select * from public.reveal_tax_ids(pg_temp.tx(10),'tax_filing','[{"source":"org","id":"25790000-0000-4000-8000-000000000010"}]')$$,'P0001','Synthetic tax ID audit failure','failed audit blocks the reveal');
reset role;
select * from finish();
rollback;
