-- GL reports may be readable through a different grant than the one needed to write.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('ac050000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.actor(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.k(n),'aal','aal1')::text,true)
$$;
insert into auth.users(id) select pg_temp.k(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values (pg_temp.k(10),'Synthetic GL scope','synthetic-gl-scope');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.k(10),pg_temp.k(1),'owner'),(pg_temp.k(10),pg_temp.k(2),'admin'),
  (pg_temp.k(10),pg_temp.k(3),'accountant'),(pg_temp.k(10),pg_temp.k(4),'admin');
insert into public.org_sites(org_id,site_code,name) values (pg_temp.k(10),'00001','Branch 1');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.k(10),pg_temp.k(3),'acct_manager');
insert into public.vendors(id,org_id,name) values (pg_temp.k(20),pg_temp.k(10),'Synthetic supplier');
insert into public.costs(id,org_id,category,amount_satang,input_vat_satang,input_vat_rate,incurred_on,vendor,vendor_id,bill_number,bill_date,due_date,purchase_cost_kind)
  values (pg_temp.k(21),pg_temp.k(10),'other',107000,7000,7,'2024-11-05','Synthetic supplier',pg_temp.k(20),'SCOPE-1','2024-11-05','2024-11-20','bill');
select pg_temp.actor(1);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes) values
  (pg_temp.k(10),pg_temp.k(3),'acct_manager','{00001}'),(pg_temp.k(10),pg_temp.k(4),'admin','{00001}');
select pg_temp.actor(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id=pg_temp.k(10);
create function pg_temp.report(m text default '2024-11') returns jsonb language sql as $$
  select public.org_gl_close(pg_temp.k(10),m)
$$;
create function pg_temp.run(op text, args jsonb default '{}', m text default '2024-11') returns jsonb language sql as $$
  select public.org_gl_close(pg_temp.k(10),m,jsonb_build_object('action',op,'version',pg_temp.report(m)->>'version')||args)
$$;
set local role authenticated;
select pg_temp.actor(1);
select public.install_thai_sme_chart(pg_temp.k(10));
select pg_temp.actor(3);
select is(pg_temp.report()->>'status','open','unbound accountant plus branch manager can read the company report');
select throws_ok($$select pg_temp.run('start')$$,'42501',null,'branch manager cannot start a company checklist');
select is(pg_temp.report()->'actions','[]'::jsonb,'no unusable checklist action on the company report');
select pg_temp.actor(4);
select is(pg_temp.report()->'actions','[]'::jsonb,'branch-bound admin cannot start either');
select pg_temp.actor(2);
select ok(pg_temp.run('start')->'actions' ? 'task','unbound admin can start');
select public.update_month_end_task(pg_temp.k(10),'2024-11',task_key,pg_temp.k(2),true)
  from public.month_end_tasks where org_id=pg_temp.k(10) and period='2024-11-01';
-- A paid stock reimbursement is the only pending document in this historical close.
savepoint claim_only;
reset role;
delete from public.costs where id=pg_temp.k(21);
insert into public.expense_claims(id,org_id,number,employee,title,status,submitted_at,decided_by,decided_at,paid_at)
  values(pg_temp.k(22),pg_temp.k(10),'EXP-22',pg_temp.k(1),'Supplies','paid','2024-11-01',pg_temp.k(2),'2024-11-04 18:00Z','2024-11-10');
insert into public.expense_lines(org_id,claim_id,spent_on,category,description,amount_satang)
  values(pg_temp.k(10),pg_temp.k(22),'2024-10-21','inventory','Stock',9900);
set local role authenticated;
select is(pg_temp.report()->>'pending_documents','1','the paid claim alone needs posting');
select ok(pg_temp.report()->'actions' ? 'cutoff','a claim alone permits setting the closed-only cutoff');
savepoint normal_policy;
select public.update_accounting_close_policy(pg_temp.k(10),'{"requireNoPendingDocuments":false}');
select is(public.accounting_period_blockers(pg_temp.k(10),'2024-11'),'[]'::jsonb,'the standard policy can still allow ordinary unposted claims');
rollback to normal_policy;
select lives_ok($$select pg_temp.run('cutoff')$$,'the cutoff can be set before posting');
select is(pg_temp.report()->'pending_items',jsonb_build_array(jsonb_build_object('kind','expense_claim','number','EXP-22',
  'id',pg_temp.k(22),'day','2024-11-05','amount_satang','9900')),'only the claim number, approval day and total are exposed');
select pg_temp.actor(4);
select throws_ok($$select pg_temp.run('post',jsonb_build_object('document_kind','expense_claim','document_id',pg_temp.k(22)))$$,
  '42501',null,'a branch admin cannot post a company claim');
select pg_temp.actor(2);
select lives_ok($$select pg_temp.run('post',jsonb_build_object('document_kind','expense_claim','document_id',pg_temp.k(22)))$$,
  'the authorized preparer posts the claim through close');
select is(pg_temp.report()->>'pending_documents','0','the claim clears exactly once');
select is(pg_temp.report()->>'monthly_profit_satang','0','stock does not reduce the monthly result');
select is(pg_temp.report()->>'profit_satang','0','stock does not reduce the fiscal result');

-- An accrual does not choose a payment account. Reconcile an explicit cash
-- settlement with the posted ledger, independently of the configured snapshot.
savepoint cash;
select pg_temp.actor(1);
select public.update_financial_settings(pg_temp.k(10),'Synthetic GL scope',9100,null);
select public.post_draft_journal(pg_temp.k(10),'2024-11-01','Opening cash',
  '[{"accountCode":"1110","debitSatang":400000,"creditSatang":0},{"accountCode":"3100","debitSatang":0,"creditSatang":400000}]');
select is((select r->>'balance_satang' from jsonb_array_elements(pg_temp.report()->'rows') r where r->>'code'='2180'),
  '-9900','the claim posts to accrued expenses');
select public.post_draft_journal(pg_temp.k(10),'2024-11-10','Confirmed cash settlement',
  '[{"accountCode":"2180","debitSatang":9900,"creditSatang":0},{"accountCode":"1110","debitSatang":0,"creditSatang":9900}]');
select is((select r->>'balance_satang' from jsonb_array_elements(pg_temp.report()->'rows') r where r->>'code'='2180'),
  '0','cash settlement clears the accrual');
select is((select r->>'balance_satang' from jsonb_array_elements(pg_temp.report()->'rows') r where r->>'code'='1110'),
  '390100','cash reflects the actual settlement exactly once');
select is(public.assistant_finance_snapshot(pg_temp.k(10))->>'cash_balance_satang','9100','configured operational cash is unchanged');
select is(pg_temp.report()->>'profit_satang','0','paying for stock does not expense it');
rollback to cash;

-- Before 521 a claimant could reopen a posted return and clear its decision date.
-- Recreate that legacy state. No reversal date may be inferred from the journal.
savepoint sealed;
select pg_temp.run('submit')->>'status';
select pg_temp.actor(1);
select pg_temp.run('approve')->>'status';
create temp table sealed_month as select pg_temp.report() as book;
reset role;
update public.expense_claims set status='draft',submitted_at=null,decided_by=null,decided_at=null,paid_at=null
  where id=pg_temp.k(22);
set local role authenticated;
select ok(pg_temp.report()=(select book from sealed_month),'a legacy reopening leaves the sealed report unchanged');
select is(pg_temp.run('lock')->>'status','final_locked','the previously approved proof is still valid');
select is(pg_temp.report()->>'pending_documents','0','a locked month keeps its original pending count');
select ok(pg_temp.report('2024-12')->'blockers' ? 'legacy_claim','a later open period still sees the unresolved return');
rollback to sealed;
reset role;
update public.expense_claims set status='draft',submitted_at=null,decided_by=null,decided_at=null,paid_at=null
  where id=pg_temp.k(22);
set local role authenticated;
select pg_temp.actor(1);
select throws_ok($$insert into public.expense_lines(org_id,claim_id,spent_on,category,description,amount_satang)
  values(pg_temp.k(10),pg_temp.k(22),'2024-11-21','other','Extra',1)$$,
  'P0001','Reverse the previous posting before changing this claim','a posted legacy draft cannot gain a new line');
select throws_ok($$delete from public.expense_lines where claim_id=pg_temp.k(22)$$,
  'P0001','Reverse the previous posting before changing this claim','a posted legacy draft cannot lose a line');
select pg_temp.actor(2);
select is(pg_temp.report('2024-10')->>'pending_documents','0','an earlier month is unaffected');
select is(pg_temp.report()->>'pending_documents','1','an undated legacy reversal is still outstanding');
select ok(pg_temp.report()->'blockers' ?& array['pending','legacy_claim'],'finance must confirm the missing date');
select is(pg_temp.report()->'pending_items','[]'::jsonb,'no action offers a made-up date');
select is(pg_temp.report()->>'locked_through','2024-11-30','the operational cutoff stays in place');
select is(pg_temp.report()->'actions','[]'::jsonb,'the cutoff does not allow a silent close');
select throws_ok($$select pg_temp.run('submit')$$,'P0001','Action unavailable','the GL refuses submission');
select ok(pg_temp.report('2024-12')->'blockers' ? 'legacy_claim','the exception carries into later open periods');
savepoint mixed;
reset role;
insert into public.expense_claims(id,org_id,number,employee,title,status,submitted_at,decided_by,decided_at)
  values(pg_temp.k(24),pg_temp.k(10),'EXP-24',pg_temp.k(1),'Delivery','approved','2024-11-06',pg_temp.k(2),'2024-11-07');
insert into public.expense_lines(org_id,claim_id,spent_on,category,description,amount_satang)
  values(pg_temp.k(10),pg_temp.k(24),'2024-11-05','other','Delivery',4001);
set local role authenticated;
select is(pg_temp.report()->>'pending_documents','2','both dated and undated items count');
select is(jsonb_array_length(pg_temp.report()->'pending_items'),1,'only the dated item can be confirmed');
select throws_ok($$select pg_temp.run('post',jsonb_build_object('document_kind','expense_claim_reversal','document_id',pg_temp.k(22)))$$,
  'P0001','Document unavailable','a second postable item never enables an undated reversal');
select is(pg_temp.run('post',jsonb_build_object('document_kind','expense_claim','document_id',pg_temp.k(24)))->'actions',
  '[]'::jsonb,'a dated item can post without clearing the unresolved return');
rollback to mixed;
select public.submit_accounting_period(pg_temp.k(10),'2024-11',null);
select pg_temp.actor(1);
select throws_like($$select public.approve_accounting_period(pg_temp.k(10),'2024-11',null)$$,
  '%ยังไม่ลงบัญชี%','the standard accounting approval also refuses an undated reversal');
savepoint optional_documents;
select public.update_accounting_close_policy(pg_temp.k(10),'{"requireNoPendingDocuments":false}');
select throws_like($$select public.approve_accounting_period(pg_temp.k(10),'2024-11',null)$$,
  '%ยืนยันวันกลับบัญชี%','a missing reversal date remains a blocker even if ordinary documents may wait');
rollback to optional_documents;
savepoint wrong_scope;
select pg_temp.actor(4);
select throws_ok($$select public.reverse_purchase_document(pg_temp.k(10),'expense_claim',pg_temp.k(22),'2024-11-26','Verified')$$,
  '42501',null,'a branch administrator cannot choose the company reversal date');
rollback to wrong_scope;
select pg_temp.actor(2);
select throws_ok($$select public.reverse_purchase_document(pg_temp.k(10),'expense_claim',pg_temp.k(22),null,'Verified')$$,
  'P0001','Enter a journal date.','an explicit date is mandatory');
select throws_ok($$select public.reverse_purchase_document(pg_temp.k(10),'expense_claim',pg_temp.k(22),'2024-11-04','Verified')$$,
  'P0001','A reversal cannot be dated before the posting it reverses.','the original journal remains the earliest possible date');
create temp table confirmed as select public.reverse_purchase_document(pg_temp.k(10),'expense_claim',pg_temp.k(22),
  '2024-11-26','Finance verified') as id;
select is((select j.entry_date from public.journal_entries j join public.document_postings d on d.reversal_entry_id=j.id and d.org_id=j.org_id
  where d.doc_id=pg_temp.k(22) and j.id=(select id from confirmed)),'2024-11-26'::date,'the reversal link bears the confirmed date');
select ok(exists(select from public.audit_log where org_id=pg_temp.k(10) and entity_id=(select id from confirmed)
  and actor_id=pg_temp.k(2) and action='journal_draft_posted' and meta->>'source'='reversal'
  and summary like '%Finance verified%' and close_chain_sha256 is not null),'the audit chain records the finance actor and reason');
select is((select count(*) from jsonb_array_elements(pg_temp.report()->'rows') r where (r->>'balance_satang')::numeric<>0),
  0::bigint,'stock and accrual both net to zero');
select throws_ok($$select public.reverse_purchase_document(pg_temp.k(10),'expense_claim',pg_temp.k(22),'2024-11-26','Retry')$$,
  'P0001','This document has no posting to reverse.','recovery cannot post twice');
select is(pg_temp.report()->>'pending_documents','0','a verified reversal clears the exception');
select is(pg_temp.report('2024-12')->>'pending_documents','0','the exception no longer carries forward');
select ok(not (pg_temp.report()->'blockers' ? 'legacy_claim'),'the finance warning clears');
rollback to claim_only;
select pg_temp.actor(4);
select is(pg_temp.report()->'actions','[]'::jsonb,'branch admin sees neither task nor cutoff');
select pg_temp.actor(2);
select ok(pg_temp.run('cutoff')->'actions' ? 'post','unbound admin sets cutoff and may post');
select pg_temp.actor(4);
select is(pg_temp.report()->'actions','[]'::jsonb,'branch admin cannot post pending documents');
select pg_temp.actor(2);
select ok(pg_temp.run('post',jsonb_build_object('document_kind','vendor_bill','document_id',pg_temp.k(21)))->'actions' ? 'submit','posting enables submission');
select pg_temp.actor(3);
select is(pg_temp.report()->'actions','[]'::jsonb,'branch manager cannot submit');
select pg_temp.actor(2);
select is(pg_temp.run('submit')->>'status','in_review','unbound admin submits');
select pg_temp.actor(4);
select throws_ok($$select pg_temp.run('approve')$$,'42501',null,'branch admin approval stays forbidden');
select is(pg_temp.report()->'actions','[]'::jsonb,'no review, return or approval for branch admin');
select pg_temp.actor(1);
select is(pg_temp.run('approve')->>'status','closed','owner approves');
select pg_temp.actor(4);
select throws_ok($$select pg_temp.run('lock')$$,'42501',null,'branch admin lock stays forbidden');
select is(pg_temp.report()->'actions','[]'::jsonb,'no lock for branch admin');
select pg_temp.actor(1);
select is(pg_temp.run('lock')->>'status','final_locked','owner locks');

-- Close a mixed December reimbursement through to the next fiscal opening.
reset role;
insert into public.expense_claims(id,org_id,number,employee,title,status,submitted_at,decided_by,decided_at)
  values(pg_temp.k(23),pg_temp.k(10),'EXP-23',pg_temp.k(1),'Supplies','approved','2024-11-29',pg_temp.k(2),'2024-11-30 18:00Z');
insert into public.expense_lines(org_id,claim_id,spent_on,category,description,amount_satang) values
  (pg_temp.k(10),pg_temp.k(23),'2024-11-21','inventory','Stock',9900),
  (pg_temp.k(10),pg_temp.k(23),'2024-11-21','other','Delivery',4001);
set local role authenticated;
select pg_temp.actor(2);
select ok(pg_temp.run('start',m=>'2024-12')->'actions' ? 'task','the claim falls in December in Bangkok');
select public.update_month_end_task(pg_temp.k(10),'2024-12',task_key,pg_temp.k(2),true)
  from public.month_end_tasks where org_id=pg_temp.k(10) and period='2024-12-01';
select ok(pg_temp.run('cutoff',m=>'2024-12')->'actions' ? 'post','a mixed claim remains actionable at year end');
select is(pg_temp.run('post',jsonb_build_object('document_kind','expense_claim','document_id',pg_temp.k(23)),'2024-12')->>'monthly_profit_satang',
  '-4001','only the non-stock lines reduce December profit');
select is(pg_temp.run('submit',m=>'2024-12')->>'profit_satang','-104001','fiscal profit includes November expense and December delivery once');
select pg_temp.actor(1);
select is(pg_temp.run('approve',m=>'2024-12')->>'transfer_state','posted','the year-end transfer is verified');
select is(pg_temp.run('lock',m=>'2024-12')->>'retained_satang','104001','the final lock carries the loss to retained earnings');
select is((select x->>'opening_satang' from jsonb_array_elements(pg_temp.report('2025-01')->'rows') x where x->>'code'='1160'),
  '9900','the stock asset survives year end');
select is(pg_temp.report('2025-01')->>'profit_satang','0','next fiscal year starts with no repeated expense');

-- Operational burn follows the receipt date. Only a journal in the approval period changes the GL.
select public.set_posting_settings(pg_temp.k(10),'open_only','manual','manual','manual');
create temp table locked as select pg_temp.report() as ledger,
  (public.assistant_finance_snapshot(pg_temp.k(10),'2024-11-15') ->> 'monthly_burn_satang')::bigint as burn;
select pg_temp.actor(2);
select public.hr_set_leave_allowance(pg_temp.k(10),pg_temp.k(1),extract(year from now() at time zone 'Asia/Bangkok')::integer,pg_temp.k(2),null);
select pg_temp.actor(1);
create temp table late as select claim_id from public.capture_expense_claim(pg_temp.k(10),gen_random_uuid(),
  'Taxi','2024-11-05','other','Late receipt',5200);
select public.transition_expense_claim(pg_temp.k(10),claim_id,'submitted') from late;
select pg_temp.actor(2);
select public.transition_expense_claim(pg_temp.k(10),claim_id,'approved') from late;
select pg_temp.actor(1);
select is((public.assistant_finance_snapshot(pg_temp.k(10),'2024-11-15')->>'monthly_burn_satang')::bigint-(select burn from locked),
  5200::bigint,'the historical operational report includes this late cost by receipt date');
select is(public.assistant_finance_snapshot(pg_temp.k(10))->>'monthly_burn_satang','0','no duplicate burn in the approval month');
create function pg_temp.current_ledger() returns jsonb language sql as $$
  select public.org_gl_close(pg_temp.k(10),to_char(now() at time zone 'Asia/Bangkok','YYYY-MM'))
$$;
select is(pg_temp.current_ledger()->>'monthly_profit_satang','0','approval alone does not change manual GL profit');
select public.post_purchase_document(pg_temp.k(10),'expense_claim',claim_id) from late;
select is(pg_temp.report(),(select ledger from locked),'the entire locked report and its review version remain unchanged');
select is(pg_temp.current_ledger()->>'monthly_profit_satang','-5200','the approval month recognizes the posted cost');
select is(pg_temp.current_ledger()->>'profit_satang','-5200','the fiscal result counts the late cost once');
select * from finish();
rollback;
