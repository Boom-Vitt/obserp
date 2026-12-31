-- Run only against an isolated database with synthetic records and all migrations.
begin;
set local time zone 'Asia/Bangkok';
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.com_id(n integer) returns uuid language sql immutable as $$
  select ('30400000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.com_actor(n integer) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.com_id(n),'role','authenticated','aal','aal2')::text,true);
end;
$$;
select is(private.commission_earned(0,'[{"from_satang":0,"rate_bps":500}]'),0::numeric,'No payment earns no commission');
select is(private.commission_earned(10000,'[{"from_satang":0,"rate_bps":500},{"from_satang":10000,"rate_bps":700}]'),500::numeric,'First tier boundary uses first marginal rate');
select is(private.commission_earned(15000,'[{"from_satang":0,"rate_bps":500},{"from_satang":10000,"rate_bps":700}]'),850::numeric,'Second tier applies only above threshold');
select is(private.commission_earned(30000,'[{"from_satang":0,"rate_bps":500},{"from_satang":10000,"rate_bps":700},{"from_satang":20000,"rate_bps":1000}]'),2200::numeric,'Multiple tiers calculate marginal commission');
select is(private.commission_earned(1,'[{"from_satang":0,"rate_bps":5000}]'),1::numeric,'Half satang rounds up once');
select is(private.commission_earned(-15000,'[{"from_satang":0,"rate_bps":500},{"from_satang":10000,"rate_bps":700}]'),-850::numeric,'Net negative paid revenue reverses from the lowest tier');
select is(private.commission_earned(9007199254740991,'[{"from_satang":0,"rate_bps":10000}]'),9007199254740991::numeric,'Large safe money remains exact');
select ok(not private.valid_commission_tiers('[{"from_satang":0,"rate_bps":500},{"from_satang":0,"rate_bps":700}]'),'Duplicate thresholds refused');
select ok(not private.valid_commission_tiers('[{"from_satang":0,"rate_bps":10001}]'),'Rates over 100 percent refused');
select ok(not has_table_privilege('authenticated','public.commission_plans','INSERT,UPDATE,DELETE'),'Plans can only be created through authorized command');
select ok(not has_table_privilege('authenticated','public.invoice_commission_assignments','INSERT,UPDATE,DELETE'),'Assignments cannot be changed directly');
select ok(not has_table_privilege('authenticated','public.commission_plan_members','INSERT,UPDATE,DELETE'),'Plan members cannot be changed directly');
select ok(not has_table_privilege('authenticated','public.commission_plan_excluded_products','INSERT,UPDATE,DELETE'),'Plan exclusions cannot be changed directly');
select ok(not has_function_privilege('anon','public.commission_report(uuid,date,date)','EXECUTE'),'Anonymous report access refused');
select is((select count(*) from information_schema.columns c left join public.privacy_classification p
  on p.table_name=c.table_name and p.column_name=c.column_name where c.table_schema='public'
  and c.table_name in ('commission_plans','invoice_commission_assignments','commission_plan_members','commission_plan_excluded_products') and p.table_name is null),0::bigint,'Every commission column has a privacy classification');
select is((select count(*) from public.privacy_classification where table_name in ('commission_plans','invoice_commission_assignments','commission_plan_members','commission_plan_excluded_products')
  and classification='personal' and protection='unverified' and review_required),17::bigint,'Commission terms are personal data with protection awaiting review');

insert into auth.users(id) values(pg_temp.com_id(1)),(pg_temp.com_id(2)),(pg_temp.com_id(3)),(pg_temp.com_id(4)),(pg_temp.com_id(5)),(pg_temp.com_id(6));
insert into public.organizations(id,name,slug) values(pg_temp.com_id(10),'Synthetic commission A','commission-a'),(pg_temp.com_id(11),'Synthetic commission B','commission-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.com_id(10),pg_temp.com_id(1),'owner'),(pg_temp.com_id(10),pg_temp.com_id(2),'member'),
  (pg_temp.com_id(10),pg_temp.com_id(3),'accountant'),(pg_temp.com_id(11),pg_temp.com_id(4),'owner'),
  (pg_temp.com_id(11),pg_temp.com_id(5),'member'),(pg_temp.com_id(11),pg_temp.com_id(6),'member');
insert into public.clients(id,org_id,name) values(pg_temp.com_id(20),pg_temp.com_id(10),'Synthetic buyer'),(pg_temp.com_id(21),pg_temp.com_id(11),'Synthetic team buyer');
insert into public.products(id,org_id,name) values(pg_temp.com_id(60),pg_temp.com_id(11),'Synthetic commissionable item'),(pg_temp.com_id(61),pg_temp.com_id(11),'Synthetic excluded item'),(pg_temp.com_id(62),pg_temp.com_id(10),'Synthetic foreign item');
insert into public.invoices(id,org_id,client_id,number,issue_date) values
  (pg_temp.com_id(30),pg_temp.com_id(10),pg_temp.com_id(20),'SYNTHETIC-COM-1',current_date-2),
  (pg_temp.com_id(31),pg_temp.com_id(10),pg_temp.com_id(20),'SYNTHETIC-COM-2',current_date-2);
insert into public.invoice_items(id,org_id,invoice_id,description,unit_price_satang) values
  (pg_temp.com_id(40),pg_temp.com_id(10),pg_temp.com_id(30),'Synthetic service',100000),
  (pg_temp.com_id(41),pg_temp.com_id(10),pg_temp.com_id(31),'Synthetic service',100000);
select pg_temp.com_actor(1);
set local role authenticated;
select public.update_business_profile(pg_temp.com_id(10),'Synthetic seller','Synthetic address',null,'not_registered');
select public.create_commission_plan(pg_temp.com_id(10),'Synthetic tiered plan','[{"from_satang":0,"rate_bps":500},{"from_satang":50000,"rate_bps":700}]',jsonb_build_array(jsonb_build_object('user_id',pg_temp.com_id(2),'share_bps',10000)),'invoice','{}');
select throws_ok($$select public.create_commission_plan(pg_temp.com_id(10),'Foreign member','[{"from_satang":0,"rate_bps":500}]',jsonb_build_array(jsonb_build_object('user_id',pg_temp.com_id(4),'share_bps',10000)),'invoice','{}')$$,'23503',null,'Salesperson must belong to plan workspace');
select throws_ok($$select public.assign_invoice_commission(pg_temp.com_id(10),pg_temp.com_id(30),(select id from public.commission_plans where org_id=pg_temp.com_id(10)))$$,'P0001','Only issued ordinary invoices without deposits are supported','Draft assignment refused');
select public.issue_invoice(pg_temp.com_id(10),pg_temp.com_id(30),(select version from public.invoices where id=pg_temp.com_id(30)),pg_temp.com_id(50));
select public.issue_invoice(pg_temp.com_id(10),pg_temp.com_id(31),(select version from public.invoices where id=pg_temp.com_id(31)),pg_temp.com_id(51));
select lives_ok($$select public.assign_invoice_commission(pg_temp.com_id(10),pg_temp.com_id(30),(select id from public.commission_plans where org_id=pg_temp.com_id(10)))$$,'Issued unpaid invoice receives plan');
select is(public.commission_report(pg_temp.com_id(10),current_date-2,current_date),'[]'::jsonb,'Issued invoice alone creates no report commission');
select lives_ok($$select public.assign_invoice_commission(pg_temp.com_id(10),pg_temp.com_id(30),(select id from public.commission_plans where org_id=pg_temp.com_id(10)))$$,'Prepayment assignment retry is idempotent');
select public.submit_internal_payment_claim(pg_temp.com_id(10),pg_temp.com_id(30),100000,'Synthetic receipt',pg_temp.com_id(52));
select is(public.commission_report(pg_temp.com_id(10),current_date-2,current_date),'[]'::jsonb,'Unverified payment claim earns nothing');
select public.review_payment_claim_with_evidence(pg_temp.com_id(10),(select id from public.payment_claims where org_id=pg_temp.com_id(10)),100000,'Synthetic bank evidence',pg_temp.com_id(53),'verified',current_date-1,'transfer');
reset role;
-- Move synthetic allocation creation to yesterday to exercise a later-period credit.
update public.payment_allocations set created_at=(current_date-1)::timestamptz where org_id=pg_temp.com_id(10);
set local role authenticated;
select is((public.commission_report(pg_temp.com_id(10),current_date-1,current_date-1)->0->>'commission_satang'),'6000','Verified full payment accrues exact marginal commission');
select public.issue_credit_note(pg_temp.com_id(10),pg_temp.com_id(30),'[{"invoice_item_id":"30400000-0000-4000-8000-000000000040","amount_satang":30000}]','Synthetic return',pg_temp.com_id(54));
select is((public.commission_report(pg_temp.com_id(10),current_date,current_date)->0->>'commission_satang'),'-2100','Credit allocation release reverses top marginal commission today');
select is((public.commission_report(pg_temp.com_id(10),current_date,current_date)->0->>'paid_satang'),'-30000','Credit release is counted once');
select is((public.commission_report(pg_temp.com_id(10),current_date-1,current_date-1)->0->>'commission_satang'),'6000','Later credit leaves earlier period unchanged');
select public.reverse_payment(pg_temp.com_id(10),(select id from public.payments where org_id=pg_temp.com_id(10) and amount_satang>0),'Synthetic bounced receipt',current_date,pg_temp.com_id(55));
select is((public.commission_report(pg_temp.com_id(10),current_date,current_date)->0->>'commission_satang'),'-6000','Credit then reversal offsets exact original commission without duplicate reversal');
select throws_ok($$select public.assign_invoice_commission(pg_temp.com_id(10),pg_temp.com_id(30),(select id from public.commission_plans where org_id=pg_temp.com_id(10)))$$,'P0001','Assign commission before any payment or credit note','Cannot assign after reversed payments');
select throws_ok($$select public.commission_report(pg_temp.com_id(10),current_date,current_date-1)$$,'P0001','Invalid commission report period','Invalid period refused at DB boundary');

select public.assign_invoice_commission(pg_temp.com_id(10),pg_temp.com_id(31),(select id from public.commission_plans where org_id=pg_temp.com_id(10)));
select public.submit_internal_payment_claim(pg_temp.com_id(10),pg_temp.com_id(31),40000,'Synthetic partial receipt',pg_temp.com_id(56));
select public.review_payment_claim_with_evidence(pg_temp.com_id(10),(select id from public.payment_claims where org_id=pg_temp.com_id(10) and invoice_id=pg_temp.com_id(31)),40000,'Synthetic partial evidence',pg_temp.com_id(57),'verified',current_date,'transfer');
select is((select value->>'commission_satang' from jsonb_array_elements(public.commission_report(pg_temp.com_id(10),current_date,current_date)) where value->>'invoice_id'=pg_temp.com_id(31)::text),'2000','Partial payment accrues only its paid amount');
select public.issue_credit_note(pg_temp.com_id(10),pg_temp.com_id(31),'[{"invoice_item_id":"30400000-0000-4000-8000-000000000041","amount_satang":30000}]','Synthetic unpaid correction',pg_temp.com_id(58));
select is((select value->>'commission_satang' from jsonb_array_elements(public.commission_report(pg_temp.com_id(10),current_date,current_date)) where value->>'invoice_id'=pg_temp.com_id(31)::text),'2000','Unpaid credit preserves commission on retained allocated cash');
select public.issue_credit_note(pg_temp.com_id(10),pg_temp.com_id(31),'[{"invoice_item_id":"30400000-0000-4000-8000-000000000041","amount_satang":70000}]','Synthetic remaining correction',pg_temp.com_id(59));
select is((select count(*) from jsonb_array_elements(public.commission_report(pg_temp.com_id(10),current_date,current_date)) where value->>'invoice_id'=pg_temp.com_id(31)::text),0::bigint,'Full same-day credit nets the partial paid commission to zero');

-- Team plan in a VAT-registered workspace: 66.67/33.33 split, monthly tiers, one excluded product, 3% withholding.
reset role;
insert into public.invoices(id,org_id,client_id,number,issue_date,wht_rate_bps) values
  (pg_temp.com_id(32),pg_temp.com_id(11),pg_temp.com_id(21),'SYNTHETIC-COM-3',current_date,300),
  (pg_temp.com_id(33),pg_temp.com_id(11),pg_temp.com_id(21),'SYNTHETIC-COM-4',current_date,0);
select pg_temp.com_actor(4);
set local role authenticated;
select public.update_tax_business_profile(pg_temp.com_id(11),'Synthetic team seller','Synthetic address','1234567890123',true,700,false,'Head office');
insert into public.invoice_items(id,org_id,invoice_id,product_id,description,unit,unit_price_satang,tax_rate_bps) values
  (pg_temp.com_id(42),pg_temp.com_id(11),pg_temp.com_id(32),pg_temp.com_id(60),'Synthetic commissionable line','piece',100000,700),
  (pg_temp.com_id(43),pg_temp.com_id(11),pg_temp.com_id(32),pg_temp.com_id(61),'Synthetic excluded line','piece',100000,700),
  (pg_temp.com_id(44),pg_temp.com_id(11),pg_temp.com_id(33),pg_temp.com_id(60),'Synthetic commissionable line','piece',50000,0);
create function pg_temp.com_team(shares integer[]) returns jsonb language sql as $$
  select jsonb_build_array(jsonb_build_object('user_id',pg_temp.com_id(5),'share_bps',shares[1]),jsonb_build_object('user_id',pg_temp.com_id(6),'share_bps',shares[2]));
$$;
create function pg_temp.com_row(invoice integer,member integer,field text) returns text language sql as $$
  select value->>field from jsonb_array_elements(public.commission_report(pg_temp.com_id(11),current_date,current_date))
  where value->>'invoice_id'=pg_temp.com_id(invoice)::text and value->>'salesperson_id'=pg_temp.com_id(member)::text;
$$;
select throws_ok($$select public.create_commission_plan(pg_temp.com_id(11),'Short shares','[{"from_satang":0,"rate_bps":500}]',pg_temp.com_team('{6667,3332}'),'month','{}')$$,'P0001','Commission plan shares must total 100 percent','Team shares must total exactly 100 percent');
select throws_ok($$select public.create_commission_plan(pg_temp.com_id(11),'Foreign teammate','[{"from_satang":0,"rate_bps":500}]',jsonb_build_array(jsonb_build_object('user_id',pg_temp.com_id(5),'share_bps',5000),jsonb_build_object('user_id',pg_temp.com_id(2),'share_bps',5000)),'month','{}')$$,'23503',null,'Every team member must belong to the plan workspace');
select throws_ok($$select public.create_commission_plan(pg_temp.com_id(11),'Foreign product','[{"from_satang":0,"rate_bps":500}]',pg_temp.com_team('{6667,3333}'),'month',array[pg_temp.com_id(62)])$$,'23503',null,'Excluded products must belong to the plan workspace');
select throws_ok($$select public.create_commission_plan(pg_temp.com_id(11),'Unknown basis','[{"from_satang":0,"rate_bps":500}]',pg_temp.com_team('{6667,3333}'),'year','{}')$$,'23514',null,'Unknown tier basis refused');
select is((select count(*) from public.commission_plans where org_id=pg_temp.com_id(11)),0::bigint,'Refused plans leave no partial rows');
select public.create_commission_plan(pg_temp.com_id(11),'Synthetic team plan','[{"from_satang":0,"rate_bps":500},{"from_satang":50000,"rate_bps":1000}]',pg_temp.com_team('{6667,3333}'),'month',array[pg_temp.com_id(61),pg_temp.com_id(61)]);
select is((select count(*) from public.commission_plan_excluded_products where org_id=pg_temp.com_id(11)),1::bigint,'Repeated exclusions are stored once');
select public.issue_invoice(pg_temp.com_id(11),pg_temp.com_id(32),(select version from public.invoices where id=pg_temp.com_id(32)),pg_temp.com_id(70));
select public.issue_invoice(pg_temp.com_id(11),pg_temp.com_id(33),(select version from public.invoices where id=pg_temp.com_id(33)),pg_temp.com_id(71));
select is((select (total_satang,vat_satang,wht_satang,amount_satang)::text from public.invoices where id=pg_temp.com_id(32)),'(214000,14000,6000,208000)','Synthetic taxed invoice carries VAT and withholding');
select lives_ok($$select public.assign_invoice_commission(pg_temp.com_id(11),pg_temp.com_id(32),(select id from public.commission_plans where org_id=pg_temp.com_id(11)))$$,'Invoice with VAT and withholding receives a team plan');
select public.assign_invoice_commission(pg_temp.com_id(11),pg_temp.com_id(33),(select id from public.commission_plans where org_id=pg_temp.com_id(11)));
select public.submit_internal_payment_claim(pg_temp.com_id(11),pg_temp.com_id(32),208000,'Synthetic taxed receipt',pg_temp.com_id(72));
select public.review_payment_claim_with_evidence(pg_temp.com_id(11),(select id from public.payment_claims where org_id=pg_temp.com_id(11) and invoice_id=pg_temp.com_id(32)),208000,'Synthetic taxed evidence',pg_temp.com_id(73),'verified',current_date,'transfer');
-- Cash 208,000 covers a 200,000 pre-VAT base; half is excluded, so 100,000 earns 2,500 + 5,000.
select is(pg_temp.com_row(32,5,'commission_satang'),'5001','Largest share absorbs the indivisible satang of the team commission');
select is(pg_temp.com_row(32,6,'commission_satang'),'2499','Smaller share is truncated to whole satang');
select is(pg_temp.com_row(32,5,'paid_satang')::bigint+pg_temp.com_row(32,6,'paid_satang')::bigint,208000::bigint,'Member paid shares add up to the cash received');
select public.submit_internal_payment_claim(pg_temp.com_id(11),pg_temp.com_id(33),50000,'Synthetic second receipt',pg_temp.com_id(74));
select public.review_payment_claim_with_evidence(pg_temp.com_id(11),(select id from public.payment_claims where org_id=pg_temp.com_id(11) and invoice_id=pg_temp.com_id(33)),50000,'Synthetic second evidence',pg_temp.com_id(75),'verified',current_date,'transfer');
select is(pg_temp.com_row(33,5,'commission_satang')::bigint+pg_temp.com_row(33,6,'commission_satang')::bigint,5000::bigint,'Monthly tiers continue from earlier invoices of the plan: second invoice earns the top rate');
select is(pg_temp.com_row(32,5,'commission_satang'),'5001','Later invoice leaves the earlier invoice commission unchanged');
select public.issue_credit_note(pg_temp.com_id(11),pg_temp.com_id(33),'[{"invoice_item_id":"30400000-0000-4000-8000-000000000044","amount_satang":20000}]','Synthetic team return',pg_temp.com_id(76));
select is(pg_temp.com_row(33,5,'commission_satang')::bigint+pg_temp.com_row(33,6,'commission_satang')::bigint,3000::bigint,'Credit note reverses team commission at the monthly top rate');
select is(pg_temp.com_row(33,6,'commission_satang'),'999','Reversed team commission keeps whole-satang member shares');
select pg_temp.com_actor(5);
select is((select count(*) from public.commission_plan_members)+(select count(*) from public.commission_plan_excluded_products),0::bigint,'Member RLS hides team shares and exclusions');
select throws_ok($$select public.commission_report(pg_temp.com_id(11),current_date,current_date)$$,'P0001','Finance commission permission required','Team member cannot read the commission report');
select pg_temp.com_actor(1);

select pg_temp.com_actor(2);
select throws_ok($$select public.create_commission_plan(pg_temp.com_id(10),'Denied','[{"from_satang":0,"rate_bps":500}]',jsonb_build_array(jsonb_build_object('user_id',pg_temp.com_id(2),'share_bps',10000)),'invoice','{}')$$,'P0001','Commission management permission required','Member cannot create plans');
select throws_ok($$select public.commission_report(pg_temp.com_id(10),current_date-2,current_date)$$,'P0001','Finance commission permission required','Member cannot read commissions');
select is((select count(*) from public.commission_plans),0::bigint,'Member RLS hides plans');
select pg_temp.com_actor(3);
select lives_ok($$select public.commission_report(pg_temp.com_id(10),current_date-2,current_date)$$,'Accountant can report');
select throws_ok($$select public.create_commission_plan(pg_temp.com_id(10),'Denied','[{"from_satang":0,"rate_bps":500}]',jsonb_build_array(jsonb_build_object('user_id',pg_temp.com_id(2),'share_bps',10000)),'invoice','{}')$$,'P0001','Commission management permission required','Accountant cannot change compensation');
select pg_temp.com_actor(4);
select throws_ok($$select public.commission_report(pg_temp.com_id(10),current_date-2,current_date)$$,'P0001','Finance commission permission required','Foreign owner cannot report another workspace');
select throws_ok($$select public.assign_invoice_commission(pg_temp.com_id(11),pg_temp.com_id(31),pg_temp.com_id(99))$$,'P0001','Invoice unavailable','Foreign invoice assignment denied');
reset role;
delete from public.user_roles where org_id=pg_temp.com_id(10) and user_id=pg_temp.com_id(3);
select pg_temp.com_actor(3);
set local role authenticated;
select throws_ok($$select public.commission_report(pg_temp.com_id(10),current_date-2,current_date)$$,'P0001','Finance commission permission required','Role without finance module access is denied server-side');
select * from finish();
rollback;
