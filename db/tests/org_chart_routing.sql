begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.ocr(n integer) returns uuid language sql immutable as $$
  select ('35700000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.ocr_actor(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.ocr(n))::text,true);
$$;
insert into auth.users(id) values(pg_temp.ocr(1)),(pg_temp.ocr(2)),(pg_temp.ocr(3)),(pg_temp.ocr(4)),(pg_temp.ocr(5)),(pg_temp.ocr(6));
insert into public.organizations(id,name,slug) values
  (pg_temp.ocr(10),'Synthetic chart routing','synthetic-chart-routing'),(pg_temp.ocr(20),'Synthetic other chart','synthetic-other-chart');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.ocr(10),pg_temp.ocr(1),'owner'),(pg_temp.ocr(10),pg_temp.ocr(2),'admin'),
  (pg_temp.ocr(10),pg_temp.ocr(3),'member'),(pg_temp.ocr(10),pg_temp.ocr(4),'member'),
  (pg_temp.ocr(10),pg_temp.ocr(5),'member'),(pg_temp.ocr(20),pg_temp.ocr(6),'owner');
-- Members hold no HR grants since 20261231070400; these employees and managers use the HR module through the hr role.
insert into public.user_roles(org_id,user_id,role_key) select pg_temp.ocr(10),pg_temp.ocr(n),'hr' from generate_series(3,5) n;
insert into public.org_positions(id,org_id,title,user_id,reports_to) values
  (pg_temp.ocr(101),pg_temp.ocr(10),'Owner',pg_temp.ocr(1),null),
  (pg_temp.ocr(102),pg_temp.ocr(10),'Administrator',pg_temp.ocr(2),pg_temp.ocr(101)),
  (pg_temp.ocr(103),pg_temp.ocr(10),'Manager',pg_temp.ocr(3),pg_temp.ocr(102)),
  (pg_temp.ocr(104),pg_temp.ocr(10),'Vacant',null,pg_temp.ocr(103)),
  (pg_temp.ocr(105),pg_temp.ocr(10),'Employee',pg_temp.ocr(4),pg_temp.ocr(104));
select is(private.org_default_approver(pg_temp.ocr(10),pg_temp.ocr(4)),pg_temp.ocr(3),'leave defaults to nearest occupied seat through vacancy');
select is(private.org_default_approver(pg_temp.ocr(10),pg_temp.ocr(4),true),pg_temp.ocr(2),'financial review skips managers without approval authority');
select is(private.org_default_approver(pg_temp.ocr(20),pg_temp.ocr(4)),null::uuid,'routing never crosses a workspace');
select is(private.org_default_approver(pg_temp.ocr(10),pg_temp.ocr(1)),null::uuid,'top seat has no self approver');
select ok(not has_function_privilege('authenticated','private.org_default_approver(uuid,uuid,boolean)','EXECUTE'),'private resolver is not callable by clients');
select ok(not has_function_privilege('anon','public.request_purchase_approval(uuid,uuid)','EXECUTE'),'anonymous purchase requests denied');

select pg_temp.ocr_actor(1);
set local role authenticated;
insert into public.org_departments(id,org_id,name) values(pg_temp.ocr(100),pg_temp.ocr(10),'Operations');
insert into public.org_departments(id,org_id,name,parent_id) values(pg_temp.ocr(110),pg_temp.ocr(10),'Support',pg_temp.ocr(100));
update public.org_departments set name='Customer support',name_th='ฝ่ายบริการลูกค้า' where id=pg_temp.ocr(110);
select is((select name_th from public.org_departments where id=pg_temp.ocr(110)),'ฝ่ายบริการลูกค้า','owner renames bilingual department labels');
select throws_ok($$update public.org_departments set parent_id=pg_temp.ocr(110) where id=pg_temp.ocr(100)$$,'23514',null,'department cycle rejected');
select throws_ok($$update public.org_departments set parent_id=id where id=pg_temp.ocr(100)$$,'23514',null,'self parent rejected');
select throws_ok($$insert into public.org_departments(id,org_id,name,parent_id) values(pg_temp.ocr(111),pg_temp.ocr(10),'A',pg_temp.ocr(112)),(pg_temp.ocr(112),pg_temp.ocr(10),'B',pg_temp.ocr(111))$$,'23514',null,'multi-row department cycle rejected');
select public.hr_set_leave_allowance(pg_temp.ocr(10),pg_temp.ocr(4),2090,null,3);
select is((select manager_id from public.hr_leave_allowances where employee_id=pg_temp.ocr(4)),pg_temp.ocr(3),'leave allowance consumes chart default');
select public.hr_set_leave_allowance(pg_temp.ocr(10),pg_temp.ocr(4),2090,pg_temp.ocr(2),3);
select is((select manager_id from public.hr_leave_allowances where employee_id=pg_temp.ocr(4)),pg_temp.ocr(2),'explicit leave manager overrides chart default');
select throws_ok($$select public.hr_set_leave_allowance(pg_temp.ocr(10),pg_temp.ocr(5),2090,null,3)$$,'P0001','Choose a manager or assign a reporting line in the org chart','unseated employee requires an explicit leave manager');
select public.hr_set_leave_allowance(pg_temp.ocr(10),pg_temp.ocr(4),2090,null,3);

select pg_temp.ocr_actor(4);
select public.hr_submit_leave(pg_temp.ocr(10),pg_temp.ocr(300),'2090-01-01','Synthetic whole day');
select throws_ok($$select public.hr_transition_leave(pg_temp.ocr(10),pg_temp.ocr(300),'approved')$$,'P0001','Only the assigned manager may decide leave','default does not allow self approval');
select pg_temp.ocr_actor(3);
select lives_ok($$select public.hr_transition_leave(pg_temp.ocr(10),pg_temp.ocr(300),'approved')$$,'chart manager can approve leave with existing assigned-manager rule');
select throws_ok($$select public.request_purchase_approval(pg_temp.ocr(10),pg_temp.ocr(400))$$,'P0001','Purchase administrator access required','chart manager gains no purchasing authority');
update public.org_departments set name='Unauthorized' where id=pg_temp.ocr(110);
select is((select name from public.org_departments where id=pg_temp.ocr(110)),'Customer support','member cannot rename a department');
reset role;
insert into public.org_departments(id,org_id,name) values(pg_temp.ocr(200),pg_temp.ocr(20),'Other workspace');
select pg_temp.ocr_actor(1);
set local role authenticated;
select throws_ok($$update public.org_departments set parent_id=pg_temp.ocr(200) where id=pg_temp.ocr(110)$$,'23503',null,'cross-workspace department parent rejected');
delete from public.org_departments where id=pg_temp.ocr(100);
select is((select parent_id from public.org_departments where id=pg_temp.ocr(110)),null::uuid,'deleting parent preserves child department');
reset role;

insert into public.vendors(id,org_id,name) values(pg_temp.ocr(390),pg_temp.ocr(10),'Synthetic vendor');
insert into public.purchase_orders(id,org_id,number,vendor_id,created_by) values(pg_temp.ocr(400),pg_temp.ocr(10),'PO-SYNTHETIC-357',pg_temp.ocr(390),pg_temp.ocr(3));
insert into public.purchase_order_items(org_id,purchase_order_id,description,quantity,unit_cost_satang) values(pg_temp.ocr(10),pg_temp.ocr(400),'Synthetic supplies',1,10000);
insert into public.expense_claims(id,org_id,number,employee,title) values
  (pg_temp.ocr(500),pg_temp.ocr(10),'EXP-SYNTHETIC-357',pg_temp.ocr(4),'Synthetic claim'),
  (pg_temp.ocr(501),pg_temp.ocr(10),'EXP-SYNTHETIC-358',pg_temp.ocr(5),'Synthetic fallback'),
  (pg_temp.ocr(502),pg_temp.ocr(10),'EXP-SYNTHETIC-359',pg_temp.ocr(4),'Synthetic inactive manager');
insert into public.expense_lines(org_id,claim_id,spent_on,description,amount_satang) values
  (pg_temp.ocr(10),pg_temp.ocr(500),'2090-01-01','Synthetic item',10000),
  (pg_temp.ocr(10),pg_temp.ocr(501),'2090-01-01','Synthetic fallback item',10000),
  (pg_temp.ocr(10),pg_temp.ocr(502),'2090-01-02','Synthetic active review',10000);
select pg_temp.ocr_actor(1);
set local role authenticated;
select public.request_purchase_approval(pg_temp.ocr(10),pg_temp.ocr(400));
select public.request_purchase_approval(pg_temp.ocr(10),pg_temp.ocr(400));
select is((select count(*) from public.activities where record_id=pg_temp.ocr(400) and not done),1::bigint,'purchase request retries leave one active review');
select is((select owner from public.activities where record_id=pg_temp.ocr(400) and not done),pg_temp.ocr(2),'purchase request routes to eligible manager');
select pg_temp.ocr_actor(2);
select public.decide_purchase_order(pg_temp.ocr(10),pg_temp.ocr(400),'reject','Synthetic revision needed');
select is((select count(*) from public.activities where record_id=pg_temp.ocr(400) and not done),0::bigint,'purchase rejection completes routed review even before any approval');
select pg_temp.ocr_actor(1);
select public.request_purchase_approval(pg_temp.ocr(10),pg_temp.ocr(400));
select public.hr_set_leave_allowance(pg_temp.ocr(10),pg_temp.ocr(4),extract(year from now() at time zone 'Asia/Bangkok')::integer,pg_temp.ocr(2),0);
select public.hr_set_leave_allowance(pg_temp.ocr(10),pg_temp.ocr(5),extract(year from now() at time zone 'Asia/Bangkok')::integer,pg_temp.ocr(1),0);
select pg_temp.ocr_actor(4);
select public.transition_expense_claim(pg_temp.ocr(10),pg_temp.ocr(500),'submitted');
select is((select count(*) from public.activities where record_id=pg_temp.ocr(500) and not done),1::bigint,'expense submission creates one manager review');
select is((select owner from public.activities where record_id=pg_temp.ocr(500) and not done),pg_temp.ocr(2),'expense uses explicit annual manager assignment');
select pg_temp.ocr_actor(5);
select public.transition_expense_claim(pg_temp.ocr(10),pg_temp.ocr(501),'submitted');
select is((select count(*) from public.activities where record_id=pg_temp.ocr(501) and not done),1::bigint,'unseated claimant uses explicit annual manager');
select pg_temp.ocr_actor(3);
select throws_ok($$select public.transition_expense_claim(pg_temp.ocr(10),pg_temp.ocr(500),'approved')$$,'P0001','Expense claim unavailable','chart relationship does not expose private expense claim or permit approval');
select pg_temp.ocr_actor(2);
select public.decide_purchase_order(pg_temp.ocr(10),pg_temp.ocr(400),'approve','Synthetic approval comment');
select is((select approval_note from public.purchase_orders where id=pg_temp.ocr(400)),'Synthetic approval comment','chart routing preserves upstream purchase decision comments');
select is((select count(*) from public.activities where record_id=pg_temp.ocr(400) and not done),0::bigint,'purchase approval completes review activities');
select public.transition_expense_claim(pg_temp.ocr(10),pg_temp.ocr(500),'approved');
select is((select count(*) from public.activities where record_id=pg_temp.ocr(500) and not done),0::bigint,'expense approval completes routed activity');
reset role;
update public.memberships set deactivated_at=now() where org_id=pg_temp.ocr(10) and user_id in (pg_temp.ocr(2),pg_temp.ocr(3));
select is(private.org_default_approver(pg_temp.ocr(10),pg_temp.ocr(4)),pg_temp.ocr(1),'inactive leave managers are skipped');
select is(private.org_default_approver(pg_temp.ocr(10),pg_temp.ocr(4),true),pg_temp.ocr(1),'inactive financial manager is skipped for active owner');
select pg_temp.ocr_actor(1);
set local role authenticated;
select throws_ok($$select public.hr_set_leave_allowance(pg_temp.ocr(10),pg_temp.ocr(4),2091,pg_temp.ocr(2),3)$$,'P0001','Choose an active leave manager','explicit inactive manager is rejected');
select public.hr_set_leave_allowance(pg_temp.ocr(10),pg_temp.ocr(4),2091,null,3);
select is((select manager_id from public.hr_leave_allowances where employee_id=pg_temp.ocr(4) and year=2091),pg_temp.ocr(1),'leave default resolves next active ancestor');
select public.request_purchase_approval(pg_temp.ocr(10),pg_temp.ocr(400));
select is((select owner from public.activities where record_id=pg_temp.ocr(400) and not done),pg_temp.ocr(1),'purchase reroutes to active owner');
select public.hr_set_leave_allowance(pg_temp.ocr(10),pg_temp.ocr(4),extract(year from now() at time zone 'Asia/Bangkok')::integer,null,0);
select pg_temp.ocr_actor(4);
select public.transition_expense_claim(pg_temp.ocr(10),pg_temp.ocr(502),'submitted');
select is((select owner from public.activities where record_id=pg_temp.ocr(502) and not done),pg_temp.ocr(1),'refreshed annual assignment routes expense to active chart ancestor');
select pg_temp.ocr_actor(5);
select public.transition_expense_claim(pg_temp.ocr(10),pg_temp.ocr(501),'draft');
select public.transition_expense_claim(pg_temp.ocr(10),pg_temp.ocr(501),'submitted');
select is((select count(*) from public.activities where record_id=pg_temp.ocr(501) and not done),1::bigint,'explicit annual manager still receives reopened expense review');
select pg_temp.ocr_actor(6);
select throws_ok($$select public.request_purchase_approval(pg_temp.ocr(10),pg_temp.ocr(400))$$,'P0001','Purchase administrator access required','another workspace cannot request approval');
select is((select count(*) from public.org_departments where org_id=pg_temp.ocr(10)),0::bigint,'other workspace cannot read department tree');
select * from finish();
rollback;
