begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.rid(n int) returns uuid language sql immutable as $$ select ('bc300000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
insert into auth.users(id,raw_user_meta_data) values (pg_temp.rid(1),'{"full_name":"Synthetic owner"}'),(pg_temp.rid(2),'{"full_name":"Synthetic member"}'),(pg_temp.rid(3),'{"full_name":"Synthetic accountant"}');
insert into public.organizations(id,name,slug) values(pg_temp.rid(10),'Synthetic reconciliation','synthetic-reconciliation'),(pg_temp.rid(20),'Synthetic foreign','synthetic-reconciliation-foreign');
insert into public.memberships(org_id,user_id,role) values(pg_temp.rid(10),pg_temp.rid(1),'owner'),(pg_temp.rid(10),pg_temp.rid(2),'member'),(pg_temp.rid(10),pg_temp.rid(3),'accountant');
insert into public.clients(id,org_id,name) values(pg_temp.rid(30),pg_temp.rid(10),'Synthetic buyer');
insert into public.payments(id,org_id,client_id,amount_satang,paid_at,verification_reference,verification_state,verified_by,command_key)
select pg_temp.rid(n),pg_temp.rid(10),pg_temp.rid(30),case when n in (51,52) then 10000 when n=53 then 20000 else 30000 end,'2026-01-15 00:00:00+00',case when n=50 then 'Syn-Thetic Normalized' when n in (51,52) then 'SYNTHETIC-AMBIGUOUS' else 'SYNTHETIC-SPLIT' end,'verified',pg_temp.rid(1),pg_temp.rid(n+100) from generate_series(50,54) n;
insert into public.payments(id,org_id,client_id,amount_satang,paid_at,verification_reference,verification_state) values(pg_temp.rid(55),pg_temp.rid(10),pg_temp.rid(30),10000,'2026-01-15','SYNTHETIC-UNVERIFIED','legacy_unverified');
insert into public.payments(id,org_id,client_id,amount_satang,paid_at,verification_reference,verification_state,verified_by,command_key)
values(pg_temp.rid(56),pg_temp.rid(10),pg_temp.rid(30),10000,'2026-01-15','----','verified',pg_temp.rid(1),pg_temp.rid(156));
insert into public.vendor_payment_runs(id,org_id,request_key,run_year,run_seq,run_no,paid_on,bill_count,gross_satang,wht_satang,net_satang)
values(pg_temp.rid(60),pg_temp.rid(10),pg_temp.rid(160),2026,1,'PAY-2026-000001','2026-01-15',1,10500,500,10000),
(pg_temp.rid(61),pg_temp.rid(10),pg_temp.rid(161),2026,2,'PAY-2026-000002','2026-01-15',1,20000,0,20000),
(pg_temp.rid(62),pg_temp.rid(10),pg_temp.rid(162),2026,3,'PAY-2026-000003','2026-01-15',1,30000,0,30000);
set local role authenticated;
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.rid(1),'role','authenticated','aal','aal2')::text,true);
select set_config('test.statement',public.import_bank_statement_with_rules(pg_temp.rid(10),'Synthetic bank','Synthetic reconciliation',0,'[
 {"booked_on":"2026-01-15","amount_satang":30000,"reference":"SYNTHETICNORMALIZED"},
 {"booked_on":"2026-01-15","amount_satang":10000,"reference":"SYNTHETIC-AMBIGUOUS"},
 {"booked_on":"2026-01-15","amount_satang":50000,"reference":"SYNTHETIC-SPLIT"},
 {"booked_on":"2026-01-15","amount_satang":-10000,"reference":"PAY2026000001"},
 {"booked_on":"2026-01-15","amount_satang":-50000,"reference":"SYNTHETIC-OUTGOING-SPLIT"},
 {"booked_on":"2026-01-15","amount_satang":1,"reference":"SYNTHETIC-OPEN"},
 {"booked_on":"2026-01-16","amount_satang":10000,"reference":"SYNTHETIC-OUTSIDE"}
]','normalized')::text,true);
create function pg_temp.line(ref text) returns uuid language sql as $$ select id from public.bank_lines where org_id=pg_temp.rid(10) and statement_id=current_setting('test.statement')::uuid and reference=ref $$;
create function pg_temp.targets(ids int[],kind text default 'receipt') returns jsonb language sql as $$ select jsonb_agg(jsonb_build_object('kind',kind,'id',pg_temp.rid(n))) from unnest(ids) n $$;
select is((select matched_payment_id from public.bank_lines where id=pg_temp.line('SYNTHETICNORMALIZED')),pg_temp.rid(50),'normalized rules auto-match a receipt');
select ok((select reconciled_at is not null from public.bank_lines where id=pg_temp.line('PAY2026000001')),'outgoing matches net vendor run amount and normalized run number');
select is((select count(*)::int from public.bank_line_allocations),2,'auto matching records auditable targets');
select is((select count(*)::int from public.bank_lines where reconciled_at is null),5,'ambiguous, split, and unmatched lines stay open');
select lives_ok($$select public.match_bank_line(pg_temp.rid(10),pg_temp.line('SYNTHETIC-AMBIGUOUS'),pg_temp.rid(52))$$,'explicit choice resolves ambiguous receipt');
select throws_ok($$select public.reconcile_bank_line(pg_temp.rid(10),pg_temp.line('SYNTHETIC-SPLIT'),pg_temp.targets(array[53]))$$,'P0001','Selected amounts must equal the bank line exactly','partial totals rejected');
select is((select count(*)::int from public.bank_line_allocations where line_id=pg_temp.line('SYNTHETIC-SPLIT')),0,'failed split leaves no partial allocations');
select throws_ok($$select public.reconcile_bank_line(pg_temp.rid(10),pg_temp.line('SYNTHETIC-SPLIT'),pg_temp.targets(array[52,53]))$$,'P0001','Target is already matched','receipt cannot be reused in a split');
select throws_ok($$select public.reconcile_bank_line(pg_temp.rid(10),pg_temp.line('SYNTHETIC-SPLIT'),pg_temp.targets(array[55]))$$,'P0001','Available verified receipt or vendor payment run required','unverified receipts rejected');
select throws_ok($$select public.reconcile_bank_line(pg_temp.rid(10),pg_temp.line('SYNTHETIC-OUTSIDE'),pg_temp.targets(array[51]))$$,'P0001','Target direction or date does not match this bank line','manual selection preserves statement date window');
select lives_ok($$select public.reconcile_bank_line(pg_temp.rid(10),pg_temp.line('SYNTHETIC-SPLIT'),pg_temp.targets(array[53,54]))$$,'incoming split allocates two whole receipts');
select is((select sum(amount_satang) from public.bank_line_allocations where line_id=pg_temp.line('SYNTHETIC-SPLIT')),50000::numeric,'split allocations sum exactly to source line');
select ok((select reconciled_at is not null and matched_payment_id is null from public.bank_lines where id=pg_temp.line('SYNTHETIC-SPLIT')),'split retains source line without inventing a receipt identifier');
select throws_ok($$select public.note_bank_line(pg_temp.rid(10),pg_temp.line('SYNTHETIC-SPLIT'),'Synthetic note')$$,'P0001','Matched bank line does not take a close note','split is reconciled for note controls');
select throws_ok($$select public.reconcile_bank_line(pg_temp.rid(10),pg_temp.line('SYNTHETIC-SPLIT'),pg_temp.targets(array[53,54]))$$,'P0001','Bank line is already matched','reconciled line cannot match twice');
select throws_ok($$select public.reconcile_bank_line(pg_temp.rid(10),pg_temp.line('SYNTHETIC-OUTGOING-SPLIT'),pg_temp.targets(array[51]))$$,'P0001','Target direction or date does not match this bank line','outgoing cannot consume incoming receipt');
select lives_ok($$select public.reconcile_bank_line(pg_temp.rid(10),pg_temp.line('SYNTHETIC-OUTGOING-SPLIT'),pg_temp.targets(array[61,62],'vendor_run'))$$,'outgoing splits across vendor payment runs');
select is((select sum(amount_satang) from public.bank_line_allocations where line_id=pg_temp.line('SYNTHETIC-OUTGOING-SPLIT')),-50000::numeric,'outgoing split uses net paid amounts');
select lives_ok($$select public.save_bank_matching_rule(pg_temp.rid(10),(select account_id from public.bank_statements where id=current_setting('test.statement')::uuid),7,'exact')$$,'users can edit saved rules without importing');
select is((select reference_mode from public.bank_statements where id=current_setting('test.statement')::uuid),'normalized','rule edits preserve statement snapshot');
select is((select date_window_days from public.bank_accounts where label='Synthetic bank'),7,'account default changes');
select throws_ok($$select public.save_bank_matching_rule(pg_temp.rid(10),(select account_id from public.bank_statements where id=current_setting('test.statement')::uuid),32,'exact')$$,'P0001','Invalid matching rule','rule bounds enforced by database');
select is((select count(*)::int from public.journal_entries where org_id=pg_temp.rid(10)),0,'reconciliation does not post journals');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.rid(2),'role','authenticated','aal','aal2')::text,true);
select throws_ok($$select public.reconcile_bank_line(pg_temp.rid(10),pg_temp.rid(999),'[]')$$,'42501','Finance permission required','member cannot reconcile');
select throws_ok($$select public.save_bank_matching_rule(pg_temp.rid(10),pg_temp.rid(999),3,'exact')$$,'42501','Finance permission required','member cannot edit rules');
select is((select count(*)::int from public.bank_line_allocations),0,'member cannot read allocations');
select throws_ok($$insert into public.bank_line_allocations(org_id,line_id,payment_id,amount_satang) values(pg_temp.rid(10),pg_temp.rid(999),pg_temp.rid(51),10000)$$,'42501',null,'direct allocation writes denied');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.rid(3),'role','authenticated','aal','aal2')::text,true);
select throws_ok($$select public.reconcile_bank_line(pg_temp.rid(20),pg_temp.rid(999),'[]')$$,'42501','Finance permission required','foreign tenant cannot reconcile');
select is((select count(*)::int from public.bank_line_allocations),7,'accountant can read all reconciled evidence');
select set_config('test.empty_reference',public.import_bank_statement_with_rules(pg_temp.rid(10),'Synthetic punctuation','Synthetic punctuation',0,'[{"booked_on":"2026-01-15","amount_satang":10000,"reference":"---"}]','normalized')::text,true);
select ok((select reconciled_at is null from public.bank_lines where statement_id=current_setting('test.empty_reference')::uuid),'empty normalized keys remain unmatched');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.rid(1),'role','authenticated')::text,true);
select throws_ok($$select public.reconcile_bank_line(pg_temp.rid(10),pg_temp.rid(999),'[]')$$,'42501','Finance permission required','missing assurance cannot reconcile');
reset role;
delete from public.user_roles where org_id=pg_temp.rid(10) and user_id=pg_temp.rid(3);
set local role authenticated;
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.rid(3),'role','authenticated','aal','aal2')::text,true);
select ok(not ('finance:access'=any(public.my_permissions(pg_temp.rid(10)))),'fixture withholds finance module assignment');
select is((select count(*)::int from public.bank_line_allocations),0,'finance module grant is required to read allocations');
select throws_ok($$select public.reconcile_bank_line(pg_temp.rid(10),pg_temp.rid(999),'[]')$$,'42501','Finance permission required','module-less accountant cannot reconcile through RPC');
select throws_ok($$select public.save_bank_matching_rule(pg_temp.rid(10),pg_temp.rid(999),3,'exact')$$,'42501','Finance permission required','module-less accountant cannot edit matching rules');
select * from finish();
rollback;
