begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.bank_id(n integer) returns uuid language sql immutable as $$
  select ('ba300000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id,raw_user_meta_data) values
  (pg_temp.bank_id(1),'{"full_name":"Synthetic bank owner"}'),
  (pg_temp.bank_id(2),'{"full_name":"Synthetic bank member"}'),
  (pg_temp.bank_id(3),'{"full_name":"Synthetic bank accountant"}'),
  (pg_temp.bank_id(4),'{"full_name":"Synthetic foreign owner"}');
insert into public.organizations(id,name,slug) values
  (pg_temp.bank_id(10),'Synthetic bank workspace','synthetic-bank-import'),
  (pg_temp.bank_id(20),'Synthetic foreign workspace','synthetic-bank-import-foreign');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.bank_id(10),pg_temp.bank_id(1),'owner'),
  (pg_temp.bank_id(10),pg_temp.bank_id(2),'member'),
  (pg_temp.bank_id(10),pg_temp.bank_id(3),'accountant'),
  (pg_temp.bank_id(20),pg_temp.bank_id(4),'owner');
insert into public.clients(id,org_id,name) values (pg_temp.bank_id(30),pg_temp.bank_id(10),'Synthetic buyer');
insert into public.payments(id,org_id,client_id,amount_satang,paid_at,verification_reference,verification_state,verified_by,command_key) values
  (pg_temp.bank_id(50),pg_temp.bank_id(10),pg_temp.bank_id(30),150000,'2026-01-11 17:00:00+00','SYNTHETIC-EXACT','verified',pg_temp.bank_id(1),pg_temp.bank_id(150)),
  (pg_temp.bank_id(51),pg_temp.bank_id(10),pg_temp.bank_id(30),20000,'2026-01-18 17:00:00+00','SYNTHETIC-OUTSIDE','verified',pg_temp.bank_id(1),pg_temp.bank_id(151)),
  (pg_temp.bank_id(52),pg_temp.bank_id(10),pg_temp.bank_id(30),30000,'2026-01-15 00:00:00+00','SYNTHETIC-AMBIGUOUS','verified',pg_temp.bank_id(1),pg_temp.bank_id(152)),
  (pg_temp.bank_id(53),pg_temp.bank_id(10),pg_temp.bank_id(30),30000,'2026-01-15 00:00:00+00','SYNTHETIC-AMBIGUOUS','verified',pg_temp.bank_id(1),pg_temp.bank_id(153)),
  (pg_temp.bank_id(54),pg_temp.bank_id(10),pg_temp.bank_id(30),10000,'2026-01-15 00:00:00+00','SYNTHETIC-UNVERIFIED','legacy_unverified',null,null),
  (pg_temp.bank_id(55),pg_temp.bank_id(10),pg_temp.bank_id(30),40000,'2026-01-15 00:00:00+00','SYNTHETIC-DUPLICATE','verified',pg_temp.bank_id(1),pg_temp.bank_id(155)),
  (pg_temp.bank_id(56),pg_temp.bank_id(10),pg_temp.bank_id(30),50000,'2026-01-15 00:00:00+00','SYNTHETIC-TAKEN','verified',pg_temp.bank_id(1),pg_temp.bank_id(156)),
  (pg_temp.bank_id(57),pg_temp.bank_id(10),pg_temp.bank_id(30),60000,'2026-01-15 00:00:00+00','SYNTHETIC-REVERSED','verified',pg_temp.bank_id(1),pg_temp.bank_id(157)),
  (pg_temp.bank_id(59),pg_temp.bank_id(10),pg_temp.bank_id(30),70000,'infinity','SYNTHETIC-INFINITE','legacy_unverified',null,null);
insert into public.payments(id,org_id,client_id,amount_satang,paid_at,verification_reference,verification_state,verified_by,command_key,reversal_of)
 values(pg_temp.bank_id(58),pg_temp.bank_id(10),pg_temp.bank_id(30),-60000,'2026-01-15 00:00:00+00','SYNTHETIC-REVERSAL','verified',pg_temp.bank_id(1),pg_temp.bank_id(158),pg_temp.bank_id(57));
insert into public.bank_lines(org_id,booked_on,amount_satang,reference,matched_payment_id)
 values(pg_temp.bank_id(10),'2026-01-15',50000,'SYNTHETIC-TAKEN',pg_temp.bank_id(56));

create function pg_temp.bank_import(lines jsonb, label text default 'Synthetic operating account', days int default 3)
returns uuid language sql as $$ select public.import_bank_statement(pg_temp.bank_id(10),label,'Synthetic statement',days,lines) $$;
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.bank_id(1),'role','authenticated','aal','aal2')::text,true);
set local role authenticated;
select set_config('test.bank_statement',pg_temp.bank_import('[
 {"booked_on":"2026-01-15","amount_satang":150000,"reference":"SYNTHETIC-EXACT"},
 {"booked_on":"2026-01-15","amount_satang":20000,"reference":"SYNTHETIC-OUTSIDE"},
 {"booked_on":"2026-01-15","amount_satang":30000,"reference":"SYNTHETIC-AMBIGUOUS"},
 {"booked_on":"2026-01-15","amount_satang":10000,"reference":"SYNTHETIC-UNVERIFIED"},
 {"booked_on":"2026-01-15","amount_satang":40000,"reference":"SYNTHETIC-DUPLICATE"},
 {"booked_on":"2026-01-15","amount_satang":40000,"reference":"SYNTHETIC-DUPLICATE"},
 {"booked_on":"2026-01-15","amount_satang":50000,"reference":"SYNTHETIC-TAKEN"},
 {"booked_on":"2026-01-15","amount_satang":60000,"reference":"SYNTHETIC-REVERSED"},
 {"booked_on":"2026-01-15","amount_satang":70000,"reference":"SYNTHETIC-INFINITE"},
 {"booked_on":"2026-01-15","amount_satang":-2000,"reference":"SYNTHETIC-FEE"}
]')::text,true);
select is((select count(*)::int from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid),10,'all imported lines appear in the existing bank queue');
select is((select count(*)::int from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid and matched_payment_id is not null),1,'only the unambiguous verified receipt in the Bangkok date window auto-matches');
select is((select matched_payment_id from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid and reference='SYNTHETIC-EXACT'),pg_temp.bank_id(50),'the inclusive three-day boundary matches');
select is((select sum(amount_satang) from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid and matched_payment_id is null),318000::numeric,'unmatched report includes negative money out');
select throws_ok($$select public.match_bank_line(pg_temp.bank_id(10),(select id from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid and reference='SYNTHETIC-EXACT'),pg_temp.bank_id(50))$$,'P0001','Bank line is already matched','reconciled lines cannot be rematched');
select throws_ok($$select public.match_bank_line(pg_temp.bank_id(10),(select id from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid and reference='SYNTHETIC-OUTSIDE'),pg_temp.bank_id(51))$$,'P0001','Receipt does not match this bank line','manual matching shares the date-window rule');
select throws_ok($$select public.match_bank_line(pg_temp.bank_id(10),(select id from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid and reference='SYNTHETIC-REVERSED'),pg_temp.bank_id(57))$$,'P0001','Verified receipt required','a reversed original cannot be matched');
select throws_ok($$select public.match_bank_line(pg_temp.bank_id(10),(select id from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid and reference='SYNTHETIC-TAKEN'),pg_temp.bank_id(56))$$,'P0001','Receipt is already matched or ambiguous','a receipt cannot be reused on another line');
select is(pg_temp.bank_import((select jsonb_agg(jsonb_build_object('booked_on',booked_on,'amount_satang',amount_satang,'reference',' '||reference||' ') order by id desc) from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid)),current_setting('test.bank_statement')::uuid,'reordered retry with whitespace returns the original statement');
select is((select count(*)::int from public.bank_statements),1,'retry creates no duplicate statement');
select is((select count(*)::int from public.bank_lines),11,'retry creates no duplicate lines');
select is((select date_window_days from public.bank_accounts),3,'account keeps its reusable matching-window default');
select throws_ok($$select public.match_bank_line(pg_temp.bank_id(10),(select id from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid and reference='SYNTHETIC-INFINITE'),pg_temp.bank_id(59))$$,'P0001','Verified receipt required','legacy nonfinite dates are not receipt evidence');
select is((select count(*)::int from public.payments where org_id=pg_temp.bank_id(10)),10,'import does not create receipts');
select is((select count(*)::int from public.journal_entries where org_id=pg_temp.bank_id(10)),0,'import does not post a journal');
select throws_ok($$select pg_temp.bank_import('[{"booked_on":"2026-01-15","amount_satang":100,"reference":"VALID"},{"booked_on":"2026-01-15","amount_satang":0,"reference":"INVALID"}]','Invalid account')$$,'P0001','Invalid statement line','one invalid row rejects the entire import');
select is((select count(*)::int from public.bank_accounts),1,'invalid import creates no account');
select throws_ok($$select pg_temp.bank_import('[{"booked_on":"2026-01-15","amount_satang":1.2,"reference":"INVALID"}]')$$,'P0001','Invalid statement line','direct RPC rejects fractional satang');
select throws_ok($$select pg_temp.bank_import('[{"booked_on":"2026-01-15","amount_satang":100}]')$$,'P0001','Invalid statement line','direct RPC rejects missing reference');
select throws_ok($$select pg_temp.bank_import('[]')$$,'P0001','Supply 1 to 1000 bounded statement lines','empty statement rejected');
select throws_ok($$select pg_temp.bank_import('{}')$$,'P0001','Statement lines must be an array','non-array rejected');
select throws_ok($$select pg_temp.bank_import('[{"booked_on":"2026-01-15","amount_satang":100,"reference":"REF"}]','Synthetic account',32)$$,'P0001','Invalid statement settings','matching rule is bounded server-side');
select ok(not has_table_privilege('authenticated','public.bank_statements','INSERT,UPDATE,DELETE'),'statements cannot be written outside RPC');
select ok(not has_table_privilege('authenticated','public.bank_accounts','INSERT,UPDATE,DELETE'),'accounts cannot be written outside RPC');
select ok(not has_function_privilege('anon','public.import_bank_statement(uuid,text,text,int,jsonb)','EXECUTE'),'anonymous import denied');
select ok(not has_function_privilege('service_role','public.import_bank_statement(uuid,text,text,int,jsonb)','EXECUTE'),'service-role import denied');

select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.bank_id(2),'role','authenticated','aal','aal2')::text,true);
select throws_ok($$select pg_temp.bank_import('[{"booked_on":"2026-01-15","amount_satang":100,"reference":"REF"}]')$$,'42501','Finance permission required','member cannot import');
select is((select count(*)::int from public.bank_statements),0,'member cannot read statement metadata');
select throws_ok($$select public.match_bank_line(pg_temp.bank_id(10),pg_temp.bank_id(999),pg_temp.bank_id(50))$$,'42501','Finance permission required','member cannot match a bank line');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.bank_id(4),'role','authenticated','aal','aal2')::text,true);
select throws_ok($$select pg_temp.bank_import('[{"booked_on":"2026-01-15","amount_satang":100,"reference":"REF"}]')$$,'42501','Finance permission required','foreign owner cannot import');
select is((select count(*)::int from public.bank_accounts),0,'foreign owner cannot read bank accounts');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.bank_id(1),'role','authenticated')::text,true);
select throws_ok($$select pg_temp.bank_import('[{"booked_on":"2026-01-15","amount_satang":100,"reference":"REF"}]')$$,'42501','Finance permission required','missing session assurance cannot import');
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.bank_id(3),'role','authenticated','aal','aal2')::text,true);
select lives_ok($$select pg_temp.bank_import('[{"booked_on":"2026-01-15","amount_satang":100,"reference":"ACCOUNTANT"}]','Synthetic accountant account',0)$$,'accountant may import with a zero-day window');
select is((select date_window_days from public.bank_statements where name='Synthetic statement' and account_id=(select id from public.bank_accounts where label='Synthetic accountant account')),0,'statement retains the selected matching rule');
select lives_ok($$select public.match_bank_line(pg_temp.bank_id(10),(select id from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid and reference='SYNTHETIC-DUPLICATE' order by id limit 1),pg_temp.bank_id(55))$$,'accountant can manually resolve competing statement lines');
select throws_ok($$select public.match_bank_line(pg_temp.bank_id(10),(select id from public.bank_lines where statement_id=current_setting('test.bank_statement')::uuid and reference='SYNTHETIC-DUPLICATE' and matched_payment_id is null),pg_temp.bank_id(55))$$,'P0001','Receipt is already matched or ambiguous','remaining duplicate line cannot reuse the receipt');
select * from finish();
rollback;
