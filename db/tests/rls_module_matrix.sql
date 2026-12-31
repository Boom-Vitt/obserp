begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into auth.users(id) values
 ('f3521000-0000-4000-8000-000000000001'),('f3521000-0000-4000-8000-000000000002');
insert into public.organizations(id,name,slug) values
 ('f3521000-0000-4000-8000-000000000010','Synthetic matrix A','synthetic-matrix-a'),
 ('f3521000-0000-4000-8000-000000000020','Synthetic matrix B','synthetic-matrix-b');
insert into public.memberships(org_id,user_id,role) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000001','owner'),
 ('f3521000-0000-4000-8000-000000000020','f3521000-0000-4000-8000-000000000002','owner');

create temp table matrix_policies as
select r.*,c.oid as relation_oid,
  (select pg_get_expr(p.polqual,p.polrelid) from pg_policy p where p.polrelid=c.oid and p.polname='guardrail_session') assurance,
  (select pg_get_expr(p.polqual,p.polrelid) from pg_policy p where p.polrelid=c.oid and p.polname='guardrail_module_read') read_predicate,
  (select pg_get_expr(p.polwithcheck,p.polrelid) from pg_policy p where p.polrelid=c.oid and p.polname='guardrail_module_insert') write_predicate,
  (select pg_get_expr(p.polqual,p.polrelid) from pg_policy p where p.polrelid=c.oid and p.polname='guardrail_module_update') update_predicate,
  (select pg_get_expr(p.polwithcheck,p.polrelid) from pg_policy p where p.polrelid=c.oid and p.polname='guardrail_module_update') update_check,
  (select pg_get_expr(p.polqual,p.polrelid) from pg_policy p where p.polrelid=c.oid and p.polname='guardrail_module_delete') delete_predicate,
  (select pg_get_expr(p.polqual,p.polrelid) from pg_policy p where p.polrelid=c.oid and p.polname='guardrail_record_module') record_predicate,
  (select pg_get_expr(p.polqual,p.polrelid) from pg_policy p where p.polrelid=c.oid and p.polname='guardrail_row_module') row_predicate,
  (select pg_get_expr(p.polwithcheck,p.polrelid) from pg_policy p where p.polrelid=c.oid and p.polname='guardrail_row_module') row_check
from private.guardrail_table_rules r
join pg_namespace n on n.nspname=r.schema_name join pg_class c on c.relnamespace=n.oid and c.relname=r.table_name where r.schema_name in ('public','graphql_public');
create temp table matrix_roles as
select r.key,r.base_role,
 coalesce(array_agg(rp.permission_key) filter(where rp.permission_key is not null),'{}'::text[]) permissions
from public.roles r left join public.role_permissions rp on rp.role_key=r.key
where r.org_id is null group by r.key,r.base_role;
grant select on matrix_policies,matrix_roles to authenticated;

create function pg_temp.predicate(p_relation oid,p_expression text,p_org uuid,p_row jsonb default '{}')
returns boolean language plpgsql as $$
declare result boolean;
begin
  if p_expression is null then return false; end if;
  execute format('select (%s) from jsonb_populate_record(null::%s,$1) as %I',p_expression,p_relation::regclass,
    (select relname from pg_class where oid=p_relation))
    using jsonb_build_object('org_id',p_org)||p_row into result;
  return coalesce(result,false);
end;
$$;
grant execute on function pg_temp.predicate(oid,text,uuid,jsonb) to authenticated;

create function pg_temp.role_matrix() returns setof text language plpgsql as $$
declare actor record; rule record; record_kind record; expected boolean; actual boolean;
begin
  for actor in select * from matrix_roles order by key loop
    update public.memberships set role=actor.base_role
      where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
    delete from public.user_roles where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
    insert into public.user_roles(org_id,user_id,role_key) values('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000001',actor.key);
    perform set_config('request.jwt.claims','{"role":"authenticated","sub":"f3521000-0000-4000-8000-000000000001","aal":"aal2"}',true);
    set local role authenticated;
    for rule in select * from matrix_policies order by table_name loop
      return next ok(pg_temp.predicate(rule.relation_oid,rule.assurance,'f3521000-0000-4000-8000-000000000010'), actor.key||' '||rule.table_name||' accepts valid session assurance');
      if rule.access_kind='module' then
        select exists(select 1 from unnest(rule.read_modules) m where m||':access'=any(actor.permissions)) into expected;
        actual:=pg_temp.predicate(rule.relation_oid,rule.read_predicate,'f3521000-0000-4000-8000-000000000010');
        return next is(actual,expected,actor.key||' '||rule.table_name||' read modules');
        select exists(select 1 from unnest(rule.write_modules) m where m||':access'=any(actor.permissions)) into expected;
        actual:=pg_temp.predicate(rule.relation_oid,rule.write_predicate,'f3521000-0000-4000-8000-000000000010');
        return next is(actual,expected,actor.key||' '||rule.table_name||' write modules');
        return next is(pg_temp.predicate(rule.relation_oid,rule.update_predicate,'f3521000-0000-4000-8000-000000000010'),expected,actor.key||' '||rule.table_name||' update modules');
        return next is(pg_temp.predicate(rule.relation_oid,rule.update_check,'f3521000-0000-4000-8000-000000000010'),expected,actor.key||' '||rule.table_name||' update destination modules');
        return next is(pg_temp.predicate(rule.relation_oid,rule.delete_predicate,'f3521000-0000-4000-8000-000000000010'),expected,actor.key||' '||rule.table_name||' delete modules');
        return next ok(not pg_temp.predicate(rule.relation_oid,rule.read_predicate,'f3521000-0000-4000-8000-000000000020'),actor.key||' '||rule.table_name||' foreign workspace denied');
      end if;
      if rule.table_name in ('activities','record_notes','record_attachments') then
        for record_kind in select * from (values('client','clients'),('deal','deals'),('quote','quotes'),('invoice','finance'),('project','projects'),('subscription','finance'),('vendor','vendors'),('purchase_order','purchases'),('expense_claim','expenses')) mappings(kind,module) loop
          expected:=record_kind.module||':access'=any(actor.permissions);
          return next is(pg_temp.predicate(rule.relation_oid,rule.record_predicate,'f3521000-0000-4000-8000-000000000010',jsonb_build_object('record_type',record_kind.kind)),expected,actor.key||' '||rule.table_name||' '||record_kind.kind||' record module');
        end loop;
      end if;
      if rule.table_name in ('ai_outputs','document_sections','document_public_refs','ocr_documents') then
        for record_kind in select * from (values
          ('ai_outputs','{"entity":"deal","kind":"deal_summary"}'::jsonb,'deals'),
          ('ai_outputs','{"entity":"meeting","kind":"meeting_intake"}'::jsonb,'intake'),
          ('ai_outputs','{"entity":"unknown","kind":"meeting_intake"}'::jsonb,'unknown'),
          ('document_sections','{"quote_id":"f3521000-0000-4000-8000-000000000200"}'::jsonb,'quotes'),
          ('document_sections','{"invoice_id":"f3521000-0000-4000-8000-000000000200"}'::jsonb,'finance'),
          ('document_sections','{"purchase_order_id":"f3521000-0000-4000-8000-000000000200"}'::jsonb,'purchases'),
          ('document_public_refs','{"kind":"quote"}'::jsonb,'quotes'),
          ('document_public_refs','{"kind":"invoice"}'::jsonb,'finance'),
          ('document_public_refs','{"kind":"purchase_order"}'::jsonb,'purchases'),
          ('document_public_refs','{"kind":"receipt"}'::jsonb,'inventory'),
          ('document_public_refs','{"kind":"delivery"}'::jsonb,'inventory'),
          ('ocr_documents','{"record_type":"expense_claim"}'::jsonb,'expenses'),
          ('ocr_documents','{"record_type":"purchase_order"}'::jsonb,'purchases')
        ) mappings(table_name,fixture,module) where table_name=rule.table_name loop
          expected:=record_kind.module||':access'=any(actor.permissions);
          return next is(pg_temp.predicate(rule.relation_oid,rule.row_predicate,'f3521000-0000-4000-8000-000000000010',record_kind.fixture),expected,actor.key||' '||rule.table_name||' '||record_kind.module||' row module');
          return next is(pg_temp.predicate(rule.relation_oid,rule.row_check,'f3521000-0000-4000-8000-000000000010',record_kind.fixture),expected,actor.key||' '||rule.table_name||' '||record_kind.module||' destination module');
        end loop;
      end if;
    end loop;
    reset role;
  end loop;
end;
$$;
select * from pg_temp.role_matrix();

insert into public.clients(id,org_id,name) values
 ('f3521000-0000-4000-8000-000000000100','f3521000-0000-4000-8000-000000000010','Synthetic guarded client');
insert into public.bank_lines(id,org_id,booked_on,reference,amount_satang) values
 ('f3521000-0000-4000-8000-000000000101','f3521000-0000-4000-8000-000000000010','2090-01-01','Synthetic guarded bank line',100);
insert into public.roles(key,name_en,name_th,base_role,position,org_id) values
 ('custom_f35200000000','Synthetic empty','Synthetic empty','member',99,'f3521000-0000-4000-8000-000000000010');
update public.memberships set role='member' where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
delete from public.user_roles where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
insert into public.user_roles(org_id,user_id,role_key) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000001','custom_f35200000000');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3521000-0000-4000-8000-000000000001","aal":"aal2"}',true);
set local role authenticated;
select is((select count(*)::int from public.clients where id='f3521000-0000-4000-8000-000000000100'),0,'custom role with no module cannot read a real client');
select throws_ok($$insert into public.clients(org_id,name) values('f3521000-0000-4000-8000-000000000010','Synthetic denied')$$,'42501',null,'custom role cannot insert through the direct table API');
select is((select count(*)::int from public.memberships where org_id='f3521000-0000-4000-8000-000000000010'),1,'membership lookup remains available without module grants');
reset role;

-- The same live rows become visible only through the role's declared modules.
delete from public.user_roles where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
insert into public.user_roles(org_id,user_id,role_key) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000001','sales');
set local role authenticated;
select is((select count(*)::int from public.clients where id='f3521000-0000-4000-8000-000000000100'),1,'sales reads a real client through its module');
select is((select count(*)::int from public.bank_lines where id='f3521000-0000-4000-8000-000000000101'),0,'sales cannot read a real bank line despite its old member-only policy');
select lives_ok($$insert into public.clients(org_id,name) values('f3521000-0000-4000-8000-000000000010','Synthetic sales client')$$,'sales can write a real client');
reset role;
update public.memberships set role='accountant' where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
set local role authenticated;
select is((select count(*)::int from public.bank_lines where id='f3521000-0000-4000-8000-000000000101'),1,'accountant reads the same real bank line with finance access');
reset role;

-- Finance access is an independent domain rule: shared calendar, customer,
-- project and timesheet access never opens raw invoice/receipt/cost rows.
update public.memberships set role='owner' where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
select public.update_business_profile('f3521000-0000-4000-8000-000000000010','Synthetic finance seller','Synthetic finance address',null,'not_registered');
insert into public.invoices(id,org_id,client_id,number) values
 ('f3521000-0000-4000-8000-000000000110','f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000100','SYN-GUARDRAIL-1');
insert into public.invoice_items(id,org_id,invoice_id,description,unit_price_satang) values
 ('f3521000-0000-4000-8000-000000000111','f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000110','Synthetic service',20000);
insert into public.document_sections(org_id,invoice_id,kind,description,lines_before,position) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000110','section','Synthetic private invoice section',0,0);
select public.issue_invoice(org_id,id,version,'f3521000-0000-4000-8000-000000000112') from public.invoices where id='f3521000-0000-4000-8000-000000000110';
insert into public.payments(id,org_id,invoice_id,amount_satang,verification_state,verified_by,verification_reference,command_key) values
 ('f3521000-0000-4000-8000-000000000113','f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000110',5000,'verified','f3521000-0000-4000-8000-000000000001','Synthetic receipt','f3521000-0000-4000-8000-000000000114');
insert into public.payment_allocations(org_id,payment_id,invoice_id,amount_satang) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000113','f3521000-0000-4000-8000-000000000110',5000);
select public.issue_credit_note('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000110',
 '[{"invoice_item_id":"f3521000-0000-4000-8000-000000000111","amount_satang":1000}]'::jsonb,'Synthetic correction','f3521000-0000-4000-8000-000000000115');
insert into public.costs(org_id,amount_satang) values('f3521000-0000-4000-8000-000000000010',1000);
insert into public.member_cost_rates(org_id,user_id,cost_rate_satang) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000001',1000);

create function pg_temp.finance_rows() returns text language sql as $$
  select format('invoices=%s items=%s snapshots=%s payments=%s allocations=%s credits=%s credit_lines=%s costs=%s',
    (select count(*) from public.invoices where org_id='f3521000-0000-4000-8000-000000000010'),
    (select count(*) from public.invoice_items where org_id='f3521000-0000-4000-8000-000000000010'),
    (select count(*) from public.invoice_snapshots where org_id='f3521000-0000-4000-8000-000000000010'),
    (select count(*) from public.payments where org_id='f3521000-0000-4000-8000-000000000010'),
    (select count(*) from public.payment_allocations where org_id='f3521000-0000-4000-8000-000000000010'),
    (select count(*) from public.credit_notes where org_id='f3521000-0000-4000-8000-000000000010'),
    (select count(*) from public.credit_note_lines where org_id='f3521000-0000-4000-8000-000000000010'),
    (select count(*) from public.costs where org_id='f3521000-0000-4000-8000-000000000010'));
$$;
grant execute on function pg_temp.finance_rows() to authenticated;
create function pg_temp.finance_role_matrix() returns setof text language plpgsql as $$
declare actor record; expected text;
begin
  for actor in select * from (values
    ('owner','owner',true,1),('admin','admin',true,1),('accountant','accountant',true,0),('member','member',false,0),
    ('warehouse','member',false,0),('hr','member',false,0),('sales','member',false,0),
    ('telesale','member',false,0),('clinic_staff','member',false,0),('practitioner','member',false,0)
  ) roles(key,base_role,finance_access,cost_rates) loop
    update public.memberships set role=actor.base_role::public.role_enum
      where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
    delete from public.user_roles where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
    insert into public.user_roles(org_id,user_id,role_key) values
      ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000001',actor.key);
    expected:=case when actor.finance_access then 'invoices=1 items=1 snapshots=1 payments=1 allocations=1 credits=1 credit_lines=1 costs=1'
      else 'invoices=0 items=0 snapshots=0 payments=0 allocations=0 credits=0 credit_lines=0 costs=0' end;
    set local role authenticated;
    return next is(pg_temp.finance_rows(),expected,actor.key||' raw finance access matches the domain permission');
    return next is((select count(*)::int from public.member_cost_rates where org_id='f3521000-0000-4000-8000-000000000010'),actor.cost_rates,actor.key||' individual cost rates retain finance and staff restrictions');
    reset role;
  end loop;
end;
$$;
select * from pg_temp.finance_role_matrix();

-- Cross-module UI lookups cannot grant full raw sales/project records.
insert into public.quotes(id,org_id,client_id,number) values
 ('f3521000-0000-4000-8000-000000000120','f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000100','SYN-GUARDED-QUOTE');
insert into public.quote_items(org_id,quote_id,description,unit_price_satang) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000120','Synthetic quotation service',30000);
insert into public.projects(id,org_id,client_id,name,budget_satang) values
 ('f3521000-0000-4000-8000-000000000121','f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000100','Synthetic guarded project',40000);
insert into public.project_tasks(org_id,project_id,title) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000121','Synthetic guarded task');
insert into public.milestones(org_id,project_id,title) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000121','Synthetic guarded milestone');
insert into public.deals(id,org_id,client_id,title,value_satang) values
 ('f3521000-0000-4000-8000-000000000122','f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000100','Synthetic guarded deal',50000);
insert into public.document_sections(org_id,quote_id,kind,description,lines_before,position) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000120','section','Synthetic private quote section',0,0);
insert into public.ai_outputs(org_id,entity,entity_id,kind,content) values
 ('f3521000-0000-4000-8000-000000000010','deal','f3521000-0000-4000-8000-000000000122','deal_summary','Synthetic private deal suggestion'),
 ('f3521000-0000-4000-8000-000000000010','meeting',null,'meeting_intake','Synthetic private intake suggestion');
create function pg_temp.business_rows() returns text language sql as $$
 select format('quotes=%s quote_items=%s projects=%s tasks=%s milestones=%s deals=%s sections=%s ai=%s',
  (select count(*) from public.quotes where org_id='f3521000-0000-4000-8000-000000000010'),
  (select count(*) from public.quote_items where org_id='f3521000-0000-4000-8000-000000000010'),
  (select count(*) from public.projects where org_id='f3521000-0000-4000-8000-000000000010'),
  (select count(*) from public.project_tasks where org_id='f3521000-0000-4000-8000-000000000010'),
  (select count(*) from public.milestones where org_id='f3521000-0000-4000-8000-000000000010'),
  (select count(*) from public.deals where org_id='f3521000-0000-4000-8000-000000000010'),
  (select count(*) from public.document_sections where org_id='f3521000-0000-4000-8000-000000000010'),
  (select count(*) from public.ai_outputs where org_id='f3521000-0000-4000-8000-000000000010'));
$$;
grant execute on function pg_temp.business_rows() to authenticated;
create function pg_temp.business_role_matrix() returns setof text language plpgsql as $$
declare actor record;
begin
 for actor in select * from (values
   ('owner','owner','quotes=1 quote_items=1 projects=1 tasks=1 milestones=1 deals=1 sections=2 ai=2'),
   ('sales','member','quotes=1 quote_items=1 projects=0 tasks=0 milestones=0 deals=1 sections=1 ai=2'),
   -- 29-role matrix line 53 + 20261231090400 grant telesale quotes:RCE, but only on rows assigned to it (owner decision,
   -- 20261231020300): this quote and this deal have no owner, so they stay in the queue it cannot see.
   ('telesale','member','quotes=0 quote_items=0 projects=0 tasks=0 milestones=0 deals=0 sections=0 ai=1'),
   ('practitioner','member','quotes=0 quote_items=0 projects=1 tasks=1 milestones=1 deals=0 sections=0 ai=0'),
   ('warehouse','member','quotes=0 quote_items=0 projects=0 tasks=0 milestones=0 deals=0 sections=0 ai=0'),
   ('hr','member','quotes=0 quote_items=0 projects=0 tasks=0 milestones=0 deals=0 sections=0 ai=0')
 ) roles(key,base_role,expected) loop
  update public.memberships set role=actor.base_role::public.role_enum
   where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
  delete from public.user_roles where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
  insert into public.user_roles(org_id,user_id,role_key) values
   ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000001',actor.key);
  set local role authenticated;
  return next is(pg_temp.business_rows(),actor.expected,actor.key||' full business rows require the owning module');
  reset role;
 end loop;
end;
$$;
select * from pg_temp.business_role_matrix();

-- Telesale quotes stay with their own leads (matrix line 53, 20261231006390 quotes_row_owner): another seller's quote,
-- its lines and its sections are hidden; the caller's own quote is visible. The unassigned deal stays hidden (20261231020300).
delete from public.user_roles where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
insert into public.user_roles(org_id,user_id,role_key) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000001','telesale');
update public.quotes set owner='f3521000-0000-4000-8000-000000000002' where id='f3521000-0000-4000-8000-000000000120';
set local role authenticated;
select is(pg_temp.business_rows(),'quotes=0 quote_items=0 projects=0 tasks=0 milestones=0 deals=0 sections=0 ai=1','telesale cannot read another seller''s quote');
reset role;
update public.quotes set owner='f3521000-0000-4000-8000-000000000001' where id='f3521000-0000-4000-8000-000000000120';
set local role authenticated;
select is(pg_temp.business_rows(),'quotes=1 quote_items=1 projects=0 tasks=0 milestones=0 deals=0 sections=1 ai=1','telesale reads its own quote');
reset role;

-- Item 63: a numbered quote carries the head-office branch from its number. Its owner still reads it (the native
-- list keeps unbound grants on every branch, rpcutil.restrictBusinessBranches); a telesale user still cannot once
-- it belongs to another seller.
update public.memberships set role='owner'
 where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
delete from public.user_roles where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
insert into public.user_roles(org_id,user_id,role_key) values
 ('f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000001','owner');
set local role authenticated;
insert into public.quotes(id,org_id,client_id,number,owner) values
 ('f3521000-0000-4000-8000-000000000130','f3521000-0000-4000-8000-000000000010','f3521000-0000-4000-8000-000000000100',
  'QUO-00000-2026-000901','f3521000-0000-4000-8000-000000000001');
select is((select branch_code from public.quotes where id='f3521000-0000-4000-8000-000000000130'),'00000','an owner reads their new head-office quote');
reset role;
update public.memberships set role='member'
 where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
update public.user_roles set role_key='telesale'
 where org_id='f3521000-0000-4000-8000-000000000010' and user_id='f3521000-0000-4000-8000-000000000001';
update public.quotes set owner='f3521000-0000-4000-8000-000000000002' where id='f3521000-0000-4000-8000-000000000130';
set local role authenticated;
select is((select count(*)::int from public.quotes where id='f3521000-0000-4000-8000-000000000130'),0,'telesale cannot read another seller''s head-office quote');
reset role;

-- 29-role matrix line 55 gives telesale crm_inbox:R (20261231006395). It reads an unassigned conversation but cannot
-- record a read marker, an inbox_reads write that needs crm_inbox:edit (20261201140000 guard_module_action).
insert into public.inbox_threads(id,org_id,title) values
 ('f3521000-0000-4000-8000-000000000140','f3521000-0000-4000-8000-000000000010','Synthetic telesale conversation');
set local role authenticated;
select is((select count(*)::int from public.inbox_threads where id='f3521000-0000-4000-8000-000000000140'),1,'telesale reads an unassigned inbox conversation');
select throws_ok($$select public.inbox_command('f3521000-0000-4000-8000-000000000010','read',
 '{"thread_id":"f3521000-0000-4000-8000-000000000140"}')$$,'42501',null,'read-only telesale cannot record an inbox read marker');
reset role;

-- Live MFA/session changes must narrow every classified table, including catalogs.
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at,secret) values
 ('f3521000-0000-4000-8000-000000000050','f3521000-0000-4000-8000-000000000001','totp','verified',now(),now(),'SYNTHETICGUARDRAILFIXTURE');
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3521000-0000-4000-8000-000000000001","aal":"aal1"}',true);
set local role authenticated;
select ok(not pg_temp.predicate(relation_oid,assurance,'f3521000-0000-4000-8000-000000000010'),table_name||' enrolled AAL1 denied') from matrix_policies;
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3521000-0000-4000-8000-000000000001","aal":"aal2","session_id":"f3521000-0000-4000-8000-000000000099"}',true);
set local role authenticated;
select ok(not pg_temp.predicate(relation_oid,assurance,'f3521000-0000-4000-8000-000000000010'),table_name||' revoked session denied') from matrix_policies;
reset role;
select set_config('request.jwt.claims','{"role":"authenticated","sub":"f3521000-0000-4000-8000-000000000001"}',true);
set local role authenticated;
select ok(not pg_temp.predicate(relation_oid,assurance,'f3521000-0000-4000-8000-000000000010'),table_name||' unknown assurance denied') from matrix_policies;
reset role;

select * from finish(true);
rollback;
