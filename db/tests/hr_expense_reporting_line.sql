-- Synthetic data only. Run after all migrations in a disposable database.
begin;
create function pg_temp.e(n integer) returns uuid language sql immutable as $$select ('369e0000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
create function pg_temp.as_employee(n integer) returns text language sql as $$select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.e(n),'role','authenticated','aal','aal2')::text,true)$$;
create function pg_temp.assert_expense(ok boolean,label text) returns void language plpgsql as $$begin if ok is distinct from true then raise exception 'FAILED: %',label;end if;end$$;
create function pg_temp.refuse_expense(statement text,pattern text) returns void language plpgsql as $$
begin
  begin execute statement;exception when others then
    if sqlerrm ~ pattern then return;end if;
    raise exception 'Unexpected error: % (expected %)',sqlerrm,pattern;
  end;
  raise exception 'Expected refusal: %',statement;
end$$;
insert into auth.users(id) select pg_temp.e(n) from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values(pg_temp.e(10),'Synthetic expense reporting line','synthetic-expense-reporting-line'),(pg_temp.e(20),'Synthetic other workspace','synthetic-expense-other');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.e(10),pg_temp.e(1),'owner'),(pg_temp.e(10),pg_temp.e(2),'member'),(pg_temp.e(10),pg_temp.e(3),'member'),(pg_temp.e(10),pg_temp.e(4),'member'),(pg_temp.e(20),pg_temp.e(5),'owner');
set local role authenticated;
select pg_temp.as_employee(2);
select set_config('test.expense',public.create_expense_claim(pg_temp.e(10),'Synthetic travel')::text,true);
insert into public.expense_lines(org_id,claim_id,spent_on,description,amount_satang)
 values(pg_temp.e(10),current_setting('test.expense')::uuid,'2090-02-01','Synthetic taxi',12345);
insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by)
 values(pg_temp.e(30),pg_temp.e(10),'expense_claim',current_setting('test.expense')::uuid,
 pg_temp.e(10)||'/expense_claim/'||current_setting('test.expense')||'/'||pg_temp.e(30),'synthetic-receipt.txt',9,'text/plain',pg_temp.e(2));
select pg_temp.refuse_expense($$select public.transition_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'submitted')$$,'assign your manager');
select pg_temp.as_employee(1);
select public.hr_set_leave_allowance(pg_temp.e(10),pg_temp.e(2),extract(year from now() at time zone 'Asia/Bangkok')::integer,pg_temp.e(3),0);
select pg_temp.as_employee(2);
select public.transition_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'submitted');
select pg_temp.refuse_expense($$select public.transition_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'approved')$$,'assigned manager');
select pg_temp.as_employee(1);
select pg_temp.refuse_expense($$select public.approve_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid)$$,'assigned manager');
select pg_temp.as_employee(4);
select pg_temp.assert_expense((select count(*)=0 from public.expense_claims where id=current_setting('test.expense')::uuid),'unassigned member cannot read a claim');
select pg_temp.assert_expense((select count(*)=0 from public.expense_lines where claim_id=current_setting('test.expense')::uuid),'unassigned member cannot read lines');
select pg_temp.assert_expense((select count(*)=0 from public.record_attachments where id=pg_temp.e(30)),'unassigned member cannot read receipt metadata');
select pg_temp.assert_expense((select count(*)=0 from public.expense_approval_assignments(pg_temp.e(10))),'unassigned member cannot read approval assignments');
select pg_temp.as_employee(3);
select pg_temp.assert_expense((select count(*)=1 from public.expense_claims where id=current_setting('test.expense')::uuid),'a member manager reads the submitted claim');
select pg_temp.assert_expense((select count(*)=1 from public.expense_lines where claim_id=current_setting('test.expense')::uuid),'the manager reads claim lines');
select pg_temp.assert_expense((select count(*)=1 from public.record_attachments where id=pg_temp.e(30)),'the manager reads receipt metadata');
select public.approve_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'Synthetic policy checked');
select public.approve_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'Synthetic policy checked');
select pg_temp.assert_expense((select count(*)=0 from public.costs where expense_claim_id=current_setting('test.expense')::uuid),'member manager without finance sees no raw cost rows');
select pg_temp.as_employee(1);
select pg_temp.assert_expense((select count(*)=1 and sum(amount_satang)=12345 from public.costs where expense_claim_id=current_setting('test.expense')::uuid),'approval retries create costs once');
select pg_temp.as_employee(3);
select pg_temp.refuse_expense($$select public.transition_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'paid')$$,'owner or admin');
select pg_temp.as_employee(1);
select public.hr_set_leave_allowance(pg_temp.e(10),pg_temp.e(2),extract(year from now() at time zone 'Asia/Bangkok')::integer,pg_temp.e(4),0);
select pg_temp.as_employee(3);
select pg_temp.assert_expense((select count(*)=0 from public.expense_claims where id=current_setting('test.expense')::uuid),'old manager loses claim visibility immediately');
select pg_temp.assert_expense((select count(*)=0 from public.record_attachments where id=pg_temp.e(30)),'old manager loses receipt visibility immediately');
select pg_temp.refuse_expense($$select public.transition_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'rejected','Synthetic')$$,'unavailable');
select pg_temp.as_employee(4);
select public.transition_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'rejected','Synthetic correction');
select pg_temp.as_employee(1);
select pg_temp.assert_expense((select count(*)=0 from public.costs where expense_claim_id=current_setting('test.expense')::uuid),'manager rejection reverses costs');
select pg_temp.as_employee(2);
select public.transition_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'draft');
select public.transition_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'submitted');
select pg_temp.as_employee(4);
select public.transition_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'approved');
select pg_temp.as_employee(1);
select public.transition_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'paid');
select pg_temp.assert_expense((select bool_and(paid_at is not null) from public.costs where expense_claim_id=current_setting('test.expense')::uuid),'staff payment stamps the costs');
select pg_temp.as_employee(5);
select pg_temp.assert_expense((select count(*)=0 from public.expense_approval_assignments(pg_temp.e(10))),'cross-tenant approval assignments are hidden');
select pg_temp.refuse_expense($$select public.transition_expense_claim(pg_temp.e(10),current_setting('test.expense')::uuid,'paid')$$,'Expense access required');
rollback;
