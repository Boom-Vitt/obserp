-- Branch finance (item 251): one finance record per branch 00000, 00001 and none (organisation-wide).
-- Users: 10 owner, 11 accountant unbound, 12 accountant bound to 00001, 13 grp_cfo unbound, 14 owner who approves,
-- 15 grp_exec unbound, 16 grp_exec bound to 00001, 17 owner bound to 00001, 18 grp_cfo bound to 00001,
-- 120 procurement_mgr, 121 buyer, 122 warehouse, 123 internal_audit, 126 site_exec (all unbound),
-- 124 buyer bound to 00001, 125 warehouse bound to 00001, 127 accountant and 128 owner, each bound to 00000 and 00001 with no site chosen.
create function pg_temp.bf_id(n int) returns uuid language sql immutable as $$
  select ('c1841000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
create temp table bfu on commit drop as select n from generate_series(10,18) n union all select n from generate_series(120,128) n;
insert into public.organizations(id,name,slug) values (pg_temp.bf_id(1),'Branch finance test','branch-finance-test');
insert into auth.users(id,email,email_confirmed_at) select pg_temp.bf_id(n),'r184f'||n||'@synthetic.invalid',now() from bfu;
insert into public.memberships(org_id,user_id,role) select pg_temp.bf_id(1),pg_temp.bf_id(n),
  (case when n in (10,14,17,128) then 'owner' when n in (11,12,127) then 'accountant' else 'member' end)::public.role_enum from bfu;
delete from public.user_roles where user_id in (select pg_temp.bf_id(n) from bfu where n not in (10,14,17,128));
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.bf_id(1),pg_temp.bf_id(11),'accountant'),(pg_temp.bf_id(1),pg_temp.bf_id(12),'accountant'),
  (pg_temp.bf_id(1),pg_temp.bf_id(13),'grp_cfo'),(pg_temp.bf_id(1),pg_temp.bf_id(15),'grp_exec'),(pg_temp.bf_id(1),pg_temp.bf_id(16),'grp_exec'),
  (pg_temp.bf_id(1),pg_temp.bf_id(18),'grp_cfo'),
  (pg_temp.bf_id(1),pg_temp.bf_id(120),'procurement_mgr'),(pg_temp.bf_id(1),pg_temp.bf_id(121),'buyer'),(pg_temp.bf_id(1),pg_temp.bf_id(122),'warehouse'),
  (pg_temp.bf_id(1),pg_temp.bf_id(123),'internal_audit'),(pg_temp.bf_id(1),pg_temp.bf_id(124),'buyer'),(pg_temp.bf_id(1),pg_temp.bf_id(125),'warehouse'),
  (pg_temp.bf_id(1),pg_temp.bf_id(126),'site_exec'),(pg_temp.bf_id(1),pg_temp.bf_id(127),'accountant');
insert into public.org_branches(org_id,branch_code,name) values (pg_temp.bf_id(1),'00000','Head office'),(pg_temp.bf_id(1),'00001','Branch 1')
  on conflict do nothing;
insert into public.org_sites(org_id,site_code,name) values (pg_temp.bf_id(1),'00000','Head office'),(pg_temp.bf_id(1),'00001','Branch 1')
  on conflict do nothing;
select set_config('request.jwt.claim.sub',pg_temp.bf_id(10)::text,true);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes) values
  (pg_temp.bf_id(1),pg_temp.bf_id(12),'accountant','{00001}'),(pg_temp.bf_id(1),pg_temp.bf_id(16),'grp_exec','{00001}'),
  (pg_temp.bf_id(1),pg_temp.bf_id(17),'owner','{00001}'),(pg_temp.bf_id(1),pg_temp.bf_id(18),'grp_cfo','{00001}'),
  (pg_temp.bf_id(1),pg_temp.bf_id(124),'buyer','{00001}'),(pg_temp.bf_id(1),pg_temp.bf_id(125),'warehouse','{00001}'),
  (pg_temp.bf_id(1),pg_temp.bf_id(127),'accountant','{00000,00001}'),
  (pg_temp.bf_id(1),pg_temp.bf_id(128),'owner','{00000,00001}');
select set_config('request.jwt.claim.sub',pg_temp.bf_id(14)::text,true);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id=pg_temp.bf_id(1);
select set_config('request.jwt.claim.sub','',true);
insert into auth.sessions(id,user_id,aal,not_after) select pg_temp.bf_id(n+100),pg_temp.bf_id(n),'aal1',now()+interval '1 hour' from bfu;
insert into public.clients(org_id,id,name) values (pg_temp.bf_id(1),pg_temp.bf_id(20),'Branch client');
insert into public.vendors(org_id,id,name) values (pg_temp.bf_id(1),pg_temp.bf_id(21),'Branch vendor');
-- Finance documents go straight in as issued records; their workflow triggers would demand the issue commands.
select set_config('session_replication_role','replica',true);
-- tag B0 = branch 00000, B1 = branch 00001, ORG = no branch (shared by the whole organisation).
create temp table bf(n int, tag text, branch text) on commit drop;
insert into bf values (0,'B0','00000'),(1,'B1','00001'),(2,'ORG',null);
insert into public.invoices(org_id,id,client_id,number,status,branch_code,amount_satang)
  select pg_temp.bf_id(1),pg_temp.bf_id(30+n),pg_temp.bf_id(20),'INV-R184-'||tag,'sent',branch,(100000::bigint<<n) from bf;
insert into public.invoices(org_id,id,client_id,number,status,operating_site_code,amount_satang)
  values (pg_temp.bf_id(1),pg_temp.bf_id(33),pg_temp.bf_id(20),'INV-R184-SITE1','sent','00001',800000);
insert into public.costs(org_id,id,amount_satang,home_branch,notes)
  select pg_temp.bf_id(1),pg_temp.bf_id(40+n),(1000::bigint<<n),branch,'COST-R184-'||tag from bf;
insert into public.payments(org_id,id,client_id,invoice_id,amount_satang,home_branch,notes)
  select pg_temp.bf_id(1),pg_temp.bf_id(50+n),pg_temp.bf_id(20),pg_temp.bf_id(30+n),100,branch,'PAY-R184-'||tag from bf;
insert into public.quotes(org_id,id,client_id,number)
  select pg_temp.bf_id(1),pg_temp.bf_id(60+n),pg_temp.bf_id(20),coalesce('QUO-'||branch||'-2026-000001','QUO-R184-ORG') from bf;
insert into public.credit_notes(org_id,id,invoice_id,number,issue_date,reason,amount_satang,snapshot,issued_by)
  select pg_temp.bf_id(1),pg_temp.bf_id(70+n),pg_temp.bf_id(30+n),coalesce('CN-'||branch||'-2026-000001','CN-R184-ORG'),
    current_date,'Synthetic credit',10,'{}',pg_temp.bf_id(10) from bf;
insert into public.subscriptions(org_id,id,client_id,name,amount_satang,home_branch,tax_rate_bps,wht_rate_bps,prices_include_vat)
  select pg_temp.bf_id(1),pg_temp.bf_id(80+n),pg_temp.bf_id(20),'SUB-R184-'||tag,500,branch,0,0,false from bf;
insert into public.purchase_orders(org_id,id,number,vendor_id)
  select pg_temp.bf_id(1),pg_temp.bf_id(90+n),coalesce('PO-'||branch||'-2026-000001','PO-R184-ORG'),pg_temp.bf_id(21) from bf;
insert into public.payment_claims(org_id,client_id,invoice_id,amount_satang,reference,idempotency_key,source,submitted_by)
  select pg_temp.bf_id(1),pg_temp.bf_id(20),pg_temp.bf_id(30+n),100,'CLAIM-R184-'||tag,pg_temp.bf_id(95+n),'staff',pg_temp.bf_id(10) from bf;
-- No branch of their own: an advance claim and a payment without an invoice are organisation-wide; a payment on the
-- 00001 invoice follows it.
insert into public.payment_claims(org_id,client_id,amount_satang,reference,idempotency_key,source,submitted_by)
  values (pg_temp.bf_id(1),pg_temp.bf_id(20),100,'CLAIM-R184-ADV',pg_temp.bf_id(98),'staff',pg_temp.bf_id(10));
insert into public.payments(org_id,id,client_id,invoice_id,amount_satang,notes) values
  (pg_temp.bf_id(1),pg_temp.bf_id(53),pg_temp.bf_id(20),null,100,'PAY-R184-ADV'),
  (pg_temp.bf_id(1),pg_temp.bf_id(54),pg_temp.bf_id(20),pg_temp.bf_id(31),100,'PAY-R184-NB1');
insert into public.org_settings(org_id,cash_balance_satang,monthly_burn_satang) values (pg_temp.bf_id(1),85000000,2500)
  on conflict(org_id) do update set cash_balance_satang=excluded.cash_balance_satang,monthly_burn_satang=excluded.monthly_burn_satang;
-- Ledger entries posted from each invoice (posting writes no branch of its own).
insert into public.journal_entries(org_id,id,entry_date,memo,created_by,source_invoice_id)
  select pg_temp.bf_id(1),pg_temp.bf_id(110+n),current_date,'JE-R184-'||tag,pg_temp.bf_id(10),pg_temp.bf_id(30+n) from bf;
insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
  select pg_temp.bf_id(1),pg_temp.bf_id(110+n),l,case l when 1 then '1130' else '4100' end,
    case l when 1 then 777000+n else 0 end,case l when 2 then 777000+n else 0 end
  from bf, generate_series(1,2) l;
-- A manual entry: no branch and no source document, so organisation-wide.
insert into public.journal_entries(org_id,id,entry_date,memo,created_by)
  values (pg_temp.bf_id(1),pg_temp.bf_id(113),current_date,'JE-R184-MANUAL',pg_temp.bf_id(10));
-- Stock lots have no branch: the AI reads them only in the warehouses the asker's warehouse list shows.
insert into public.products(org_id,id,name,type,is_stockable) values (pg_temp.bf_id(1),pg_temp.bf_id(130),'R184 drug','goods',true);
insert into public.warehouses(org_id,id,code,name,home_branch)
  select pg_temp.bf_id(1),pg_temp.bf_id(140+n),'WH-R184-'||tag,'Warehouse '||tag,branch from bf;
insert into public.stock_lots(org_id,product_id,warehouse_id,lot_number,quantity,expiry_date)
  select pg_temp.bf_id(1),pg_temp.bf_id(130),pg_temp.bf_id(140+n),'LOT-R184-'||tag,5,current_date+10 from bf;
-- The inventory directory lists stock on hand, so each warehouse holds a balance of the drug.
insert into public.stock_balances(org_id,product_id,warehouse_id,quantity,average_cost)
  select pg_temp.bf_id(1),pg_temp.bf_id(130),pg_temp.bf_id(140+n),5,0 from bf;
