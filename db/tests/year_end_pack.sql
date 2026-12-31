begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.ye_id(n integer) returns uuid language sql immutable as $$
  select ('a3340000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.net(code text, through date) returns numeric language sql as $$
  select coalesce(sum(l.debit_satang) - sum(l.credit_satang), 0)
    from public.journal_lines l join public.journal_entries e on e.id = l.entry_id
    where l.org_id = pg_temp.ye_id(10) and l.account_code = code and e.entry_date <= through;
$$;

-- Fake workspaces and users only.
insert into auth.users(id) values (pg_temp.ye_id(1)),(pg_temp.ye_id(2)),(pg_temp.ye_id(3)),(pg_temp.ye_id(4));
insert into public.organizations(id,name,slug) values (pg_temp.ye_id(10),'Synthetic year-end workshop','synthetic-year-end-334'),(pg_temp.ye_id(11),'Synthetic other workshop','synthetic-year-end-other-334');
insert into public.memberships(org_id,user_id,role) values
(pg_temp.ye_id(10),pg_temp.ye_id(1),'owner'),(pg_temp.ye_id(10),pg_temp.ye_id(2),'accountant'),
(pg_temp.ye_id(10),pg_temp.ye_id(3),'member'),(pg_temp.ye_id(11),pg_temp.ye_id(4),'owner');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.ye_id(1))::text,true);
set local role authenticated;
select lives_ok($$select public.install_thai_sme_chart(pg_temp.ye_id(10))$$,'owner installs chart');

-- Statement line mapping.
select is((select statement_line from public.gl_accounts where org_id=pg_temp.ye_id(10) and code='1110'),'asset_cash','installed account starts on a statement line');
select is((select count(*) from public.gl_accounts where org_id=pg_temp.ye_id(10) and statement_line is null),0::bigint,'every installed account is mapped');
select lives_ok($$select public.set_statement_line(pg_temp.ye_id(10),'6100','expense_selling')$$,'owner remaps an account');
select is((select statement_line from public.gl_accounts where org_id=pg_temp.ye_id(10) and code='6100'),'expense_selling','mapping stored');
select lives_ok($$select public.set_statement_line(pg_temp.ye_id(10),'6100','')$$,'owner clears a mapping');
select is((select statement_line from public.gl_accounts where org_id=pg_temp.ye_id(10) and code='6100'),null,'mapping cleared');
select throws_ok($$select public.set_statement_line(pg_temp.ye_id(10),'6100','asset_cash')$$,'P0001','Statement line does not fit this account.','line of another kind rejected');
select throws_ok($$select public.set_statement_line(pg_temp.ye_id(10),'6100','expense_goodwill')$$,'P0001','Statement line does not fit this account.','unknown line rejected');
select throws_ok($$select public.set_statement_line(pg_temp.ye_id(10),'9999','expense_other')$$,'P0001','Account is not on the chart.','unknown account rejected');
select throws_ok($$update public.gl_accounts set statement_line='expense_other' where org_id=pg_temp.ye_id(10) and code='6100'$$,'42501',null,'direct mapping write denied');
select is((select count(*) from public.audit_log where org_id=pg_temp.ye_id(10) and action='statement_line_set'),2::bigint,'each mapping change is logged');

-- Closing entry.
select throws_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2020-12-31')$$,'P0001','Post a journal only into a closed period.','open year rejected');
select lives_ok($$select public.update_finance_lock_date(pg_temp.ye_id(10),'2022-12-31')$$,'owner closes three synthetic years');
select throws_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2023-12-31')$$,'P0001','Post a journal only into a closed period.','year after the lock rejected');
select throws_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2020-12-30')$$,'P0001','Choose the last day of the financial year.','mid-month date rejected');
select throws_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2020-12-31')$$,'P0001','Nothing to close for this year.','empty year rejected');
select is((select count(*) from public.journal_entries where org_id=pg_temp.ye_id(10)),0::bigint,'rejected closing leaves no journal');
select lives_ok($$select public.post_draft_journal(pg_temp.ye_id(10),'2020-03-10','Synthetic sale','[{"accountCode":"1110","debitSatang":50000,"creditSatang":0},{"accountCode":"4100","debitSatang":0,"creditSatang":50000}]')$$,'sale posted');
select lives_ok($$select public.post_draft_journal(pg_temp.ye_id(10),'2020-04-10','Synthetic cost','[{"accountCode":"5100","debitSatang":12000,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":12000}]')$$,'cost posted');
select lives_ok($$select public.post_draft_journal(pg_temp.ye_id(10),'2020-05-10','Synthetic expense','[{"accountCode":"6100","debitSatang":8000,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":8000}]')$$,'expense posted');
select lives_ok($$select public.post_draft_journal(pg_temp.ye_id(10),'2021-02-10','Synthetic next-year sale','[{"accountCode":"1110","debitSatang":7000,"creditSatang":0},{"accountCode":"4100","debitSatang":0,"creditSatang":7000}]')$$,'next-year sale posted');

set local role authenticated;
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.ye_id(3))::text,true);
select throws_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2020-12-31')$$,'P0001','Only owners, admins, and accountants can post a year-end closing entry','member cannot close');
select throws_ok($$select public.set_statement_line(pg_temp.ye_id(10),'6100','expense_other')$$,'P0001','Only owners, admins, and accountants can map the chart of accounts','member cannot map');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.ye_id(4))::text,true);
select throws_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2020-12-31')$$,'P0001','Only owners, admins, and accountants can post a year-end closing entry','other workspace owner cannot close');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.ye_id(2))::text,true);
select lives_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2020-12-31')$$,'accountant closes 2020');

select is((select count(*) from public.journal_entries where org_id=pg_temp.ye_id(10) and closing_year_end='2020-12-31' and entry_date='2020-12-31'),1::bigint,'one closing journal dated on the year end');
select is(pg_temp.net('4100','2020-12-31'),0::numeric,'income closed');
select is(pg_temp.net('5100','2020-12-31'),0::numeric,'cost of sales closed');
select is(pg_temp.net('6100','2020-12-31'),0::numeric,'expense closed');
select is(pg_temp.net('3200','2020-12-31'),-30000::numeric,'profit of 300.00 credited to retained earnings');
select is(pg_temp.net('4100','2021-12-31'),-7000::numeric,'next year income untouched');
select is((select statement_line from public.gl_accounts where org_id=pg_temp.ye_id(10) and code='3200'),'equity_retained_earnings','retained earnings account added on its statement line');
select is((select sum(debit_satang)-sum(credit_satang) from public.journal_lines where org_id=pg_temp.ye_id(10)),0::numeric,'all journals balance');
select is((select meta->>'kind' from public.audit_log where org_id=pg_temp.ye_id(10) and action='journal_draft_posted' order by created_at desc, close_chain_seq desc limit 1),'year_end_closing','closing entry is in the close activity log');
select throws_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2020-12-31')$$,'P0001','Nothing to close for this year.','second closing is refused');

-- A late journal into the closed year is swept by a further closing entry.
select lives_ok($$select public.post_draft_journal(pg_temp.ye_id(10),'2020-12-20','Synthetic late expense','[{"accountCode":"6100","debitSatang":2000,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":2000}]')$$,'late expense posted');
select lives_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2020-12-31')$$,'late journal closed');
select is(pg_temp.net('6100','2020-12-31'),0::numeric,'late expense closed');
select is(pg_temp.net('3200','2020-12-31'),-28000::numeric,'retained earnings reduced by the late expense');

-- Years close in order.
select lives_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2021-12-31')$$,'accountant closes 2021');
select is(pg_temp.net('3200','2021-12-31'),-35000::numeric,'second year profit added to retained earnings');
select lives_ok($$select public.post_draft_journal(pg_temp.ye_id(10),'2020-11-20','Synthetic very late expense','[{"accountCode":"6100","debitSatang":1000,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":1000}]')$$,'very late expense posted');
select throws_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2020-12-31')$$,'P0001','A later year is already closed.','earlier year cannot close after a later one');
select lives_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2021-12-31')$$,'latest year sweeps the very late expense');
select is(pg_temp.net('3200','2021-12-31'),-34000::numeric,'retained earnings equals all profit to date');

-- A loss debits retained earnings.
select lives_ok($$select public.post_draft_journal(pg_temp.ye_id(10),'2022-06-10','Synthetic loss year expense','[{"accountCode":"6100","debitSatang":4000,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":4000}]')$$,'loss year expense posted');
select lives_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2022-12-31')$$,'loss year closed');
select is(pg_temp.net('3200','2022-12-31'),-30000::numeric,'loss debited to retained earnings');
select throws_ok($$update public.journal_entries set closing_year_end=null where org_id=pg_temp.ye_id(10)$$,'42501',null,'closing marker cannot be edited');

-- The download checksum command accepts the year-end pack.
select lives_ok($$select public.record_support_export(pg_temp.ye_id(10),'year_end_pack_csv','2020-12',repeat('a',64),120)$$,'year-end pack export recorded');
select lives_ok($$select public.record_support_export(pg_temp.ye_id(10),'financial_statements_csv','2020-12',repeat('b',64),120)$$,'earlier export kinds still recorded');

-- Workspace settings retain notes separately for every year.
select lives_ok($$select public.save_year_end_preferences(pg_temp.ye_id(10),3,'2020-12-31','Synthetic note for 2020')$$,'accountant saves fiscal month and notes');
select lives_ok($$select public.save_year_end_preferences(pg_temp.ye_id(10),6,'2021-12-31','Synthetic note for 2021')$$,'another year keeps earlier notes');
select is((select fiscal_end_month from public.year_end_preferences where org_id=pg_temp.ye_id(10)),6,'workspace fiscal month saved');
select is((select notes->>'2020-12-31' from public.year_end_preferences where org_id=pg_temp.ye_id(10)),'Synthetic note for 2020','earlier year note preserved');
select throws_ok($$select public.save_year_end_preferences(pg_temp.ye_id(10),13,'2020-12-31','Invalid')$$,'P0001','Invalid year-end preferences.','invalid month refused');
select throws_ok($$update public.year_end_preferences set fiscal_end_month=4 where org_id=pg_temp.ye_id(10)$$,'42501',null,'direct preferences write refused');

select throws_ok($$select public.reverse_year_end_closing(pg_temp.ye_id(10),'2020-12-31')$$,'P0001','Reverse later years first.','cannot reverse an earlier closed year');
select lives_ok($$select public.reverse_year_end_closing(pg_temp.ye_id(10),'2022-12-31')$$,'loss-year closing reversed');
select is(pg_temp.net('3200','2022-12-31'),-34000::numeric,'reversal restores retained earnings without the loss');
select is(pg_temp.net('6100','2022-12-31'),4000::numeric,'reversal restores expense balance');
select throws_ok($$select public.reverse_year_end_closing(pg_temp.ye_id(10),'2022-12-31')$$,'P0001','No active closing entries for this year.','repeat reversal refused');
select lives_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2022-12-31')$$,'year closes again after reversal');
select is(pg_temp.net('3200','2022-12-31'),-30000::numeric,'reclosing restores correct retained earnings');

-- More than 19 nominal accounts close into independently balanced journals.
reset role;
insert into public.gl_accounts(org_id,code,name_th,name_en,kind,statement_line)
select pg_temp.ye_id(10),(6000+i)::text,'ค่าใช้จ่ายจำลอง','Synthetic expense','expense','expense_other' from generate_series(1,40) i;
set local role authenticated;
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.ye_id(1))::text,true);
select lives_ok($$select public.update_finance_lock_date(pg_temp.ye_id(10),'2023-12-31')$$,'extend synthetic close');
do $$ declare i integer; begin for i in 1..40 loop
  perform public.post_draft_journal(pg_temp.ye_id(10),'2023-06-01','Synthetic expense',jsonb_build_array(
    jsonb_build_object('accountCode',(6000+i)::text,'debitSatang',100,'creditSatang',0),
    jsonb_build_object('accountCode','1110','debitSatang',0,'creditSatang',100)));
end loop; end $$;
select lives_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2023-12-31')$$,'40 accounts close without the former cap');
select is((select count(*) from public.journal_entries where org_id=pg_temp.ye_id(10) and closing_year_end='2023-12-31'),3::bigint,'closing split into three journals');
select is((select count(*) from (select l.entry_id from public.journal_lines l join public.journal_entries e on e.id=l.entry_id
  where e.org_id=pg_temp.ye_id(10) and e.closing_year_end='2023-12-31' group by l.entry_id
  having count(*)>20 or count(*)<2 or sum(l.debit_satang)<>sum(l.credit_satang)) invalid),0::bigint,'every split journal balances within line limit');
select is(public.reverse_year_end_closing(pg_temp.ye_id(10),'2023-12-31'),3,'one command reverses the whole split closing');
select is(pg_temp.net('3200','2023-12-31'),-30000::numeric,'split reversal restores retained earnings');
select lives_ok($$select public.post_year_end_closing(pg_temp.ye_id(10),'2023-12-31')$$,'split closing can post again');
select lives_ok($$select public.record_support_export(pg_temp.ye_id(10),'year_end_pack_print','2023-12',repeat('c',64),120)$$,'printable pack checksum recorded');

select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.ye_id(3))::text,true);
select throws_ok($$select public.reverse_year_end_closing(pg_temp.ye_id(10),'2023-12-31')$$,'P0001','Only finance roles can reverse year-end closing.','member cannot reverse');
select throws_ok($$select public.save_year_end_preferences(pg_temp.ye_id(10),3,'2023-12-31','Denied')$$,'P0001','Only finance roles can change year-end preferences.','member cannot change preferences');
select is((select count(*) from public.year_end_preferences),0::bigint,'member cannot read preferences');
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.ye_id(4))::text,true);
select throws_ok($$select public.reverse_year_end_closing(pg_temp.ye_id(10),'2023-12-31')$$,'P0001','Only finance roles can reverse year-end closing.','foreign owner cannot reverse');
select is((select count(*) from public.year_end_preferences where org_id=pg_temp.ye_id(10)),0::bigint,'foreign owner cannot read preferences');
select ok(not has_function_privilege('anon','public.reverse_year_end_closing(uuid,date)','execute'),'anonymous reversal denied');
select ok(not has_function_privilege('service_role','public.save_year_end_preferences(uuid,integer,date,text)','execute'),'service role cannot bypass preferences command');
reset role;
select is((select access_kind from private.guardrail_table_rules where schema_name='public' and table_name='year_end_preferences'),'module','preferences have reviewed module classification');
select is((select read_modules from private.guardrail_table_rules where schema_name='public' and table_name='year_end_preferences'),array['finance'],'preferences require the finance module');
select is((select count(*) from pg_policy where polrelid='public.year_end_preferences'::regclass and not polpermissive
  and polname in ('guardrail_session','guardrail_module_read','guardrail_module_insert','guardrail_module_update','guardrail_module_delete')),5::bigint,'preferences retain session and module restrictions');
-- The ERP's reviewed GL close is distinct from the operational cutoff required for manual journals.
insert into public.organizations(id,name,slug) values (pg_temp.ye_id(12),'Synthetic GL close','synthetic-gl-close-334');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.ye_id(12),pg_temp.ye_id(1),'owner'), (pg_temp.ye_id(12),pg_temp.ye_id(2),'admin');
create function pg_temp.ye_actor(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','aal','aal1','sub',pg_temp.ye_id(n))::text,true);
$$;
create function pg_temp.ye_cutoff(m text) returns date language plpgsql as $$
declare k text;
begin
  perform public.start_month_end_checklist(pg_temp.ye_id(12),m);
  for k in select task_key from public.month_end_tasks where org_id=pg_temp.ye_id(12) and period=(m||'-01')::date loop
    perform public.update_month_end_task(pg_temp.ye_id(12),m,k,pg_temp.ye_id(1),true);
  end loop;
  return public.close_completed_month(pg_temp.ye_id(12),m);
end;
$$;
create function pg_temp.ye_post(d date, dr text, cr text, amount bigint) returns void language sql as $$
  select public.post_draft_journal(pg_temp.ye_id(12),d,'Synthetic GL transaction',jsonb_build_array(
    jsonb_build_object('accountCode',dr,'debitSatang',amount,'creditSatang',0),
    jsonb_build_object('accountCode',cr,'debitSatang',0,'creditSatang',amount)));
$$;
create function pg_temp.ye_step(m text, actor integer, action text) returns text language plpgsql as $$
declare v text;
begin
  perform pg_temp.ye_actor(actor);
  v := public.org_gl_close(pg_temp.ye_id(12),m)->>'version';
  return public.org_gl_close(pg_temp.ye_id(12),m,jsonb_build_object('action',action,'version',v))->>'status';
end;
$$;
set local role authenticated;
select pg_temp.ye_actor(1);
select public.install_thai_sme_chart(pg_temp.ye_id(12));
select is(pg_temp.ye_cutoff('2024-11'),'2024-11-30'::date,'November operational cutoff');
select pg_temp.ye_post('2024-11-01','1110','3100',1000000);
select pg_temp.ye_post('2024-11-12','1110','4100',345678);
select pg_temp.ye_post('2024-11-30','6100','2110',45678);
select is(public.org_gl_close(pg_temp.ye_id(12),'2024-11')->>'status','open','cutoff still awaits GL review');
select is(pg_temp.ye_step('2024-11',2,'submit'),'in_review','admin submits November');
select is(pg_temp.ye_step('2024-11',1,'approve'),'closed','owner closes November');
select is(pg_temp.ye_step('2024-11',1,'lock'),'final_locked','owner locks November');
select throws_ok($$select pg_temp.ye_post('2024-11-30','1110','4100',1)$$,
  'P0001','This approved GL is closed','locked November refuses a late sale');

select is(pg_temp.ye_cutoff('2024-12'),'2024-12-31'::date,'December operational cutoff');
select pg_temp.ye_post('2024-12-01','1110','4100',200005);
select pg_temp.ye_post('2024-12-02','5100','1110',50002);
select pg_temp.ye_post('2024-12-31','6100','2110',10000);
select is(pg_temp.ye_step('2024-12',2,'submit'),'in_review','admin submits December');
select is(pg_temp.ye_step('2024-12',1,'approve'),'closed','owner closes December and the fiscal year');
select throws_ok($$select pg_temp.ye_step('2024-12',1,'approve')$$,
  'P0001','Action unavailable','second approval cannot post the transfer again');
select is(pg_temp.ye_step('2024-12',1,'lock'),'final_locked','owner locks December');
select throws_ok($$select pg_temp.ye_post('2024-12-31','6100','1110',1)$$,
  'P0001','This approved GL is closed','locked year refuses a late expense');
select is((select count(*) from public.journal_entries where org_id=pg_temp.ye_id(12) and closing_year_end='2024-12-31'),
  1::bigint,'one transfer to retained earnings');

-- Read the same report as the statement screens after both closes, including the new year's opening.
create temp table ye_reports as
  select m, public.org_gl_close(pg_temp.ye_id(12),m) as report from (values ('2024-11'),('2024-12'),('2025-01')) periods(m);
create temp view ye_rows as
  select m,r.* from ye_reports cross join lateral jsonb_to_recordset(report->'rows') as r(
    code text,kind text,opening_satang numeric,debit_satang numeric,credit_satang numeric,
    ytd_debit_satang numeric,ytd_credit_satang numeric,balance_satang numeric,carry_satang numeric);
select results_eq(
  $$select m,report->>'status',report->>'transfer_state',report->>'balanced',report->>'monthly_profit_satang',
           report->>'profit_satang',report->>'retained_satang' from ye_reports order by m$$,
  $$values ('2024-11','final_locked','not_applicable','true','300000','300000','0'),
           ('2024-12','final_locked','posted','true','140003','440003','-440003'),
           ('2025-01','open','not_applicable','true','0','0','-440003')$$,
  'monthly profit survives closing, fiscal profit transfers once and resets in January');
select results_eq(
  $$select m,sum(debit_satang),sum(credit_satang),sum(greatest(balance_satang,0)),sum(greatest(-balance_satang,0))
    from ye_rows group by m order by m$$,
  $$values ('2024-11',1391356::numeric,1391356::numeric,1391356::numeric,1391356::numeric),
           ('2024-12',260007,260007,1601361,1601361), ('2025-01',0,0,1495681,1495681)$$,
  'trial balance shows exact period activity and closing debit and credit balances');
select results_eq(
  $$select m,sum(ytd_credit_satang-ytd_debit_satang) filter(where kind='income'),
             sum(ytd_debit_satang-ytd_credit_satang) filter(where kind='expense')
    from ye_rows group by m order by m$$,
  $$values ('2024-11',345678::numeric,45678::numeric), ('2024-12',545683,105680), ('2025-01',0,0)$$,
  'income statement retains year-to-date revenue and costs, excluding the closing journal');
select results_eq(
  $$select m,sum(balance_satang) filter(where kind='asset'),-sum(balance_satang) filter(where kind='liability'),
             -sum(balance_satang) filter(where kind in ('equity','income','expense'))
    from ye_rows group by m order by m$$,
  $$values ('2024-11',1345678::numeric,45678::numeric,1300000::numeric),
           ('2024-12',1495681,55678,1440003), ('2025-01',1495681,55678,1440003)$$,
  'financial position reconciles assets to payables and equity including profit');
select is((select jsonb_object_agg(code,opening_satang) from ye_rows where m='2025-01'),
  '{"1110":1495681,"2110":-55678,"3100":-1000000,"3200":-440003,"4100":0,"5100":0,"6100":0}'::jsonb,
  'January carries cash, payables, capital and retained earnings with all nominal accounts cleared');
select results_eq($$select code,carry_satang from ye_rows where m='2024-12' order by code$$,
  $$select code,opening_satang from ye_rows where m='2025-01' order by code$$,
  'each December carry equals the next opening');
select is((select count(*) from public.journal_entries where org_id=pg_temp.ye_id(12)),7::bigint,
  'six operating journals and one closing journal, no extra monthly or opening entry');
reset role;
select lives_ok($$set constraints all immediate$$,'deferred journal constraints pass');

select * from finish();
rollback;
