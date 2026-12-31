begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.s(n integer) returns uuid language sql immutable as $$
  select ('34600000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
insert into auth.users(id) values (pg_temp.s(1)),(pg_temp.s(2)),(pg_temp.s(3));
insert into public.organizations(id,name,slug) values
  (pg_temp.s(10),'Synthetic capture workspace','synthetic-capture'),
  (pg_temp.s(11),'Foreign synthetic capture workspace','synthetic-capture-foreign');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.s(10),pg_temp.s(1),'member'),(pg_temp.s(10),pg_temp.s(2),'member'),(pg_temp.s(11),pg_temp.s(3),'owner');
select ok(not has_function_privilege('anon','public.capture_expense_claim(uuid,uuid,text,date,public.cost_category,text,bigint)','execute'),'anonymous cannot capture');
select ok(not has_table_privilege('authenticated','public.expense_claims','update'),'client keys cannot be rewritten directly');
select is((select count(*)::int from public.privacy_classification where table_name='expense_claims' and column_name='client_key'),1,'the client key is classified');

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.s(1))::text,true);
set local role authenticated;
select set_config('test.first',(select claim_id::text from public.capture_expense_claim(pg_temp.s(10),pg_temp.s(100),'Synthetic taxi','2026-11-12','other','Synthetic taxi',12050)),true);
select is((select claim_id from public.capture_expense_claim(pg_temp.s(10),pg_temp.s(100),'Synthetic taxi','2026-11-12','other','Synthetic taxi',12050)),current_setting('test.first')::uuid,'a retry returns the first claim');
select is((select created from public.capture_expense_claim(pg_temp.s(10),pg_temp.s(100),'Synthetic taxi','2026-11-12','other','Synthetic taxi',12050)),false,'a retry reports that nothing new was created');
select is((select count(*)::int from public.expense_claims where client_key=pg_temp.s(100)),1,'retries leave one claim');
select is((select count(*)::int from public.expense_lines where claim_id=current_setting('test.first')::uuid),1,'retries leave one line');
select is((select status::text||':'||title from public.expense_claims where id=current_setting('test.first')::uuid),'draft:Synthetic taxi','a capture is a draft claim');
select is((select amount_satang::text||':'||spent_on::text||':'||category::text from public.expense_lines where claim_id=current_setting('test.first')::uuid),'12050:2026-11-12:other','the line keeps the captured amount, date and category');
select is((select created from public.capture_expense_claim(pg_temp.s(10),pg_temp.s(101),'Synthetic paper','2026-11-12','other','Synthetic paper',4500)),true,'another key makes another claim');
select throws_ok($$select public.capture_expense_claim(pg_temp.s(10),pg_temp.s(102),'Synthetic free','2026-11-12','other','Synthetic free',0)$$,'23514',null,'zero amount rejected');
select is((select count(*)::int from public.expense_claims where client_key=pg_temp.s(102)),0,'a rejected capture leaves no claim behind');
select throws_ok($$select public.capture_expense_claim(pg_temp.s(10),null,'Synthetic keyless','2026-11-12','other','Synthetic keyless',100)$$,'P0001','Client key required','a capture needs its key');

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.s(2))::text,true);
select is((select created from public.capture_expense_claim(pg_temp.s(10),pg_temp.s(100),'Synthetic lunch','2026-11-12','other','Synthetic lunch',9900)),true,'a key is scoped to its claimant');
select is((select count(*)::int from public.expense_claims),1,'a teammate sees only their own capture');

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.s(3))::text,true);
select throws_ok($$select public.capture_expense_claim(pg_temp.s(10),pg_temp.s(100),'Synthetic cross tenant','2026-11-12','other','Synthetic cross tenant',100)$$,'P0001','Workspace membership required','cross tenant capture rejected');
reset role;
-- One metadata row wins even when two requests uploaded separate immutable objects.
insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by,capture_key)
values(pg_temp.s(200),pg_temp.s(10),'expense_claim',current_setting('test.first')::uuid,
  pg_temp.s(10)::text||'/expense_claim/'||current_setting('test.first')||'/'||pg_temp.s(200)::text,
  'Synthetic receipt.jpg',15,'image/jpeg',pg_temp.s(1),pg_temp.s(100));
select throws_ok($$insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by,capture_key)
  values(pg_temp.s(201),pg_temp.s(10),'expense_claim',current_setting('test.first')::uuid,
  pg_temp.s(10)::text||'/expense_claim/'||current_setting('test.first')||'/'||pg_temp.s(201)::text,
  'Synthetic receipt.jpg',15,'image/jpeg',pg_temp.s(1),pg_temp.s(100))$$,
  '23505',null,'the same capture cannot attach its receipt twice');
select is((select count(*)::int from public.record_attachments where capture_key=pg_temp.s(100)),1,'the winning receipt remains');

insert into public.roles(key,name_en,name_th,base_role,position,org_id)
values('custom_346000000000','Synthetic no expenses','Synthetic no expenses','member',99,pg_temp.s(10));
delete from public.user_roles where org_id=pg_temp.s(10) and user_id=pg_temp.s(1);
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.s(10),pg_temp.s(1),'custom_346000000000');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal2','sub',pg_temp.s(1))::text,true);
set local role authenticated;
select throws_ok($$select public.capture_expense_claim(pg_temp.s(10),pg_temp.s(100),'Synthetic replay','2026-11-12','other','Synthetic replay',12050)$$,
  'P0001','Expenses access required','a revoked module cannot replay an existing capture');
select throws_ok($$select public.capture_expense_claim(pg_temp.s(10),pg_temp.s(105),'Synthetic denied','2026-11-12','other','Synthetic denied',12050)$$,
  'P0001','Expenses access required','a role without expenses cannot create a capture');
reset role;
select * from finish();
rollback;
