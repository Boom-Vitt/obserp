begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.fs_id(n integer) returns uuid language sql immutable as $$
  select ('a3320000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.budget(code text, m date) returns bigint language sql as $$
  select amount_satang from public.gl_budgets where org_id = pg_temp.fs_id(10) and account_code = code and month = m;
$$;

-- Fake workspaces and users only.
insert into auth.users(id) values (pg_temp.fs_id(1)),(pg_temp.fs_id(2)),(pg_temp.fs_id(3)),(pg_temp.fs_id(4));
insert into public.organizations(id,name,slug) values (pg_temp.fs_id(10),'Synthetic budget workshop','synthetic-budget-332'),(pg_temp.fs_id(11),'Synthetic other workshop','synthetic-budget-other-332');
insert into public.memberships(org_id,user_id,role) values
(pg_temp.fs_id(10),pg_temp.fs_id(1),'owner'),(pg_temp.fs_id(10),pg_temp.fs_id(2),'accountant'),
(pg_temp.fs_id(10),pg_temp.fs_id(3),'member'),(pg_temp.fs_id(11),pg_temp.fs_id(4),'owner');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.fs_id(1))::text,true);
set local role authenticated;
select lives_ok($$select public.install_thai_sme_chart(pg_temp.fs_id(10))$$,'owner installs chart');

-- Saving, changing and clearing budget amounts.
select is(public.set_gl_budgets(pg_temp.fs_id(10),'[{"accountCode":"4100","month":"2026-03","amountSatang":500000},{"accountCode":"6100","month":"2026-03","amountSatang":80000}]'),2,'owner saves two budget amounts');
select is(pg_temp.budget('4100','2026-03-01'),500000::bigint,'income budget stored on the first day of the month');
select is(public.set_gl_budgets(pg_temp.fs_id(10),'[{"accountCode":"4100","month":"2026-03","amountSatang":650000}]'),1,'owner changes an amount');
select is(pg_temp.budget('4100','2026-03-01'),650000::bigint,'changed amount replaces the old one');
select is(public.set_gl_budgets(pg_temp.fs_id(10),'[{"accountCode":"6100","month":"2026-03","amountSatang":0}]'),1,'a zero amount is accepted');
select is(pg_temp.budget('6100','2026-03-01'),null,'a zero amount clears the month');
select is((select count(*) from public.audit_log where org_id=pg_temp.fs_id(10) and action='budget_set'),3::bigint,'each save is logged');

-- Rows the command refuses.
select throws_ok($$select public.set_gl_budgets(pg_temp.fs_id(10),'[{"accountCode":"1110","month":"2026-03","amountSatang":100}]')$$,'P0001','Budget account is not an income or expense account on the chart.','balance sheet account rejected');
select throws_ok($$select public.set_gl_budgets(pg_temp.fs_id(10),'[{"accountCode":"9999","month":"2026-03","amountSatang":100}]')$$,'P0001','Budget account is not an income or expense account on the chart.','unknown account rejected');
select throws_ok($$select public.set_gl_budgets(pg_temp.fs_id(10),'[{"accountCode":"4100","month":"2026-13","amountSatang":100}]')$$,'P0001','Budget rows are not valid.','month that is not real rejected');
select throws_ok($$select public.set_gl_budgets(pg_temp.fs_id(10),'[{"accountCode":"4100","month":"2026-03","amountSatang":"1.5"}]')$$,'P0001','Budget rows are not valid.','fraction of a satang rejected');
select throws_ok($$select public.set_gl_budgets(pg_temp.fs_id(10),'[{"accountCode":"4100","month":"2026-03","amountSatang":10000000000000}]')$$,'P0001','Budget rows are not valid.','amount past the limit rejected');
select throws_ok($$select public.set_gl_budgets(pg_temp.fs_id(10),'[]')$$,'P0001','Budget rows are not valid.','empty list rejected');
select throws_ok($$select public.set_gl_budgets(pg_temp.fs_id(10),'{"accountCode":"4100"}')$$,'P0001','Budget rows are not valid.','object instead of a list rejected');
select is(pg_temp.budget('4100','2026-03-01'),650000::bigint,'refused rows change nothing');
select throws_ok($$insert into public.gl_budgets(org_id,account_code,month,amount_satang) values (pg_temp.fs_id(10),'4100','2026-05-01',100)$$,'42501',null,'direct budget write denied');
select throws_ok($$delete from public.gl_budgets where org_id=pg_temp.fs_id(10)$$,'42501',null,'direct budget delete denied');

-- Finance roles only, inside their own workspace.
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.fs_id(3))::text,true);
select throws_ok($$select public.set_gl_budgets(pg_temp.fs_id(10),'[{"accountCode":"4100","month":"2026-03","amountSatang":1}]')$$,'P0001','Only owners, admins, and accountants can set budgets','member cannot set a budget');
select is((select count(*) from public.gl_budgets where org_id=pg_temp.fs_id(10)),0::bigint,'member cannot read budgets');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.fs_id(4))::text,true);
select throws_ok($$select public.set_gl_budgets(pg_temp.fs_id(10),'[{"accountCode":"4100","month":"2026-03","amountSatang":1}]')$$,'P0001','Only owners, admins, and accountants can set budgets','other workspace owner cannot set a budget');
select is((select count(*) from public.gl_budgets where org_id=pg_temp.fs_id(10)),0::bigint,'other workspace owner cannot read budgets');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.fs_id(2))::text,true);
select is(public.set_gl_budgets(pg_temp.fs_id(10),'[{"accountCode":"5100","month":"2025-12","amountSatang":-1200}]'),1,'accountant saves a budget amount');
select is((select count(*) from public.gl_budgets where org_id=pg_temp.fs_id(10)),2::bigint,'accountant reads the workspace budgets');

-- The workbook download is recorded like the other support downloads.
select lives_ok($$select public.record_support_export(pg_temp.fs_id(10),'financial_statements_xlsx','2026-03-31',repeat('c',64),4096)$$,'workbook export recorded');
select lives_ok($$select public.record_support_export(pg_temp.fs_id(10),'financial_statements_csv','2026-03',repeat('d',64),120)$$,'earlier export kinds still recorded');
select throws_ok($$select public.record_support_export(pg_temp.fs_id(10),'financial_statements_doc','2026-03',repeat('e',64),120)$$,'P0001',null,'unknown export kind still refused');

select * from finish();
rollback;
