-- Purchase requisitions (#306): module grants, RLS, threshold routing, approval, conversion with line references. Fake data only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.a(n integer) returns uuid language sql immutable as $$select ('30600000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
create function pg_temp.as_user(n integer) returns text language sql as $$select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.a(n),'role','authenticated','aal','aal1')::text,true)$$;
create function pg_temp.lines(variadic costs bigint[]) returns jsonb language sql immutable as $$
  select jsonb_agg(jsonb_build_object('description','Synthetic item '||o,'quantity',1,'unit','box','estimated_unit_cost_satang',c) order by o) from unnest(costs) with ordinality u(c,o)$$;

-- Catalog, grants and classification
select is((select array_agg(r.key order by r.key) from public.roles r where r.org_id is null and exists(select 1 from public.role_permissions rp where rp.role_key=r.key and rp.permission_key='requisitions:access')),
  array['accountant','admin','buyer','cmms_engineer','dept_manager','dept_requester','drug_store','grp_cfo','grp_exec','member','owner','procurement_mgr','project_manager','site_exec','warehouse'],
  'the five original roles and the matrix roles reach requisitions');
-- 29-role matrix (plans/master-erp-crm-ai-rag-implementation-spec.md 1.1): procurement_mgr RA, buyer R, warehouse R,
-- drug_store RA, dept_manager RCEA, dept_requester RC, cmms_engineer RC, project_manager RC, grp_exec and site_exec RA
-- (lines 66-80); grp_cfo approves last in the requisition DOA chain (line 184, 20261231002000). Four original roles keep
-- their four actions each (16), warehouse is read-only on its matrix line (20261231006396), and the matrix adds ten
-- actions and grp_cfo's approve. Item 184 (20261231098900): member keeps only create and edit (25).
select is((select count(*)::int from public.role_permissions rp join public.roles r on r.key=rp.role_key and r.org_id is null where permission_key like 'requisitions:%' and permission_key<>'requisitions:access'),25,'member keeps create and edit while owner, admin, accountant and matrix roles keep their requisition actions');
select is((select count(*)::int from pg_catalog.pg_attribute a where a.attrelid in ('public.purchase_requisitions'::regclass,'public.purchase_requisition_items'::regclass) and a.attnum>0 and not a.attisdropped
  and not exists(select 1 from public.privacy_classification p where p.table_name=a.attrelid::regclass::text and p.column_name=a.attname)),0,'every requisition column is classified');
select ok(exists(select 1 from public.privacy_classification where table_name='purchase_order_items' and column_name='requisition_item_id'),'the purchase line reference is classified');
select is(private.module_for_table('purchase_requisitions'),'requisitions','headers follow the requisitions module');
select is(private.module_for_table('purchase_requisition_items'),'requisitions','lines follow the requisitions module');
select ok(not has_function_privilege('anon',f,'execute'),'anonymous cannot run '||f) from unnest(array[
  'public.save_purchase_requisition(uuid,uuid,text,text,text,date,jsonb)','public.submit_purchase_requisition(uuid,uuid)',
  'public.decide_purchase_requisition(uuid,uuid,text,text)','public.convert_purchase_requisition(uuid,uuid,uuid,uuid[])']) f;
select ok(not has_table_privilege('authenticated','public.purchase_requisitions',p) and not has_table_privilege('authenticated','public.purchase_requisition_items',p),'members cannot '||p||' requisition rows directly')
  from unnest(array['INSERT','UPDATE','DELETE']) p;

-- 1 owner, 2 requester (member), 3 accountant, 4 sales (no purchasing), 5 view-only custom role, 6 owner of another workspace
insert into auth.users(id) select pg_temp.a(n) from generate_series(1,6) n;
insert into public.organizations(id,name,slug) values(pg_temp.a(10),'Synthetic requisitions','synthetic-requisitions-306'),(pg_temp.a(11),'Synthetic other','synthetic-requisitions-other');
insert into public.memberships(org_id,user_id,role) values(pg_temp.a(10),pg_temp.a(1),'owner'),(pg_temp.a(10),pg_temp.a(2),'member'),(pg_temp.a(10),pg_temp.a(3),'accountant'),
  (pg_temp.a(10),pg_temp.a(4),'member'),(pg_temp.a(10),pg_temp.a(5),'member'),(pg_temp.a(11),pg_temp.a(6),'owner');
delete from public.user_roles where org_id=pg_temp.a(10) and user_id in (pg_temp.a(4),pg_temp.a(5));
insert into public.roles(key,name_en,name_th,base_role,position,org_id) values('custom_306a0000beef','Requisition viewer','ผู้ดูใบขอซื้อ','member',99,pg_temp.a(10));
insert into public.role_permissions(role_key,permission_key) values('custom_306a0000beef','requisitions:access');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.a(10),pg_temp.a(4),'sales'),(pg_temp.a(10),pg_temp.a(5),'custom_306a0000beef');
insert into public.org_settings(org_id,purchase_approval_threshold_satang) values(pg_temp.a(10),100000)
  on conflict(org_id) do update set purchase_approval_threshold_satang=100000;
insert into public.vendors(id,org_id,name) values(pg_temp.a(20),pg_temp.a(10),'Synthetic supplier');

set local role authenticated;

-- The requester drafts and submits above the threshold
select pg_temp.as_user(2);
select set_config('test.r1',public.save_purchase_requisition(pg_temp.a(10),null,' Synthetic laptops ','Synthetic team growth','OPS-01','2026-12-15',pg_temp.lines(90000,60000))::text,true);
select is((select status||' '||(number like 'PR-%')::text||' '||jsonb_array_length(history) from public.purchase_requisitions where id=current_setting('test.r1')::uuid),'draft true 1','a member creates a numbered draft with history');
select is((select title from public.purchase_requisitions where id=current_setting('test.r1')::uuid),'Synthetic laptops','the title is stored trimmed');
select throws_ok($$insert into public.purchase_requisitions(org_id,number,title,justification) values(pg_temp.a(10),'PR-FORGED','x','y')$$,'42501',null,'direct inserts are refused');
select throws_ok($$select public.save_purchase_requisition(pg_temp.a(10),null,'Empty','Synthetic','',null,'[]'::jsonb)$$,'P0001','Add between 1 and 200 requisition lines','a requisition needs lines');
select is(public.submit_purchase_requisition(pg_temp.a(10),current_setting('test.r1')::uuid),true,'above the threshold the requisition routes to approval');
select throws_ok(format('select public.save_purchase_requisition(%L,%L,%L,%L,null,null,%L)',pg_temp.a(10),current_setting('test.r1'),'Changed','Synthetic',pg_temp.lines(1)),'P0001','Only draft or rejected requisitions are editable','a submitted requisition is locked');
select throws_ok(format('select public.decide_purchase_requisition(%L,%L,''approve'')',pg_temp.a(10),current_setting('test.r1')),'42501','Module action permission required','a member without approve rights cannot approve');
select throws_ok(format('select public.convert_purchase_requisition(%L,%L,%L)',pg_temp.a(10),current_setting('test.r1'),pg_temp.a(20)),'42501','Module action permission required','a member without purchases access cannot convert');

select pg_temp.as_user(3);
select throws_ok(format('select public.decide_purchase_requisition(%L,%L,''approve'')',pg_temp.a(10),current_setting('test.r1')),'P0001','Only owners and admins may approve requisitions','an accountant cannot approve');
select throws_ok(format('select public.convert_purchase_requisition(%L,%L,%L)',pg_temp.a(10),current_setting('test.r1'),pg_temp.a(20)),'P0001','Only owners and admins may manage purchases','an accountant cannot convert a requisition without owner/admin authority');

-- The owner cannot convert before approval, rejects with a reason
select pg_temp.as_user(1);
select throws_ok(format('select public.convert_purchase_requisition(%L,%L,%L)',pg_temp.a(10),current_setting('test.r1'),pg_temp.a(20)),'P0001','Owner/admin approval required before conversion','conversion waits for approval above the threshold');
select throws_ok(format('select public.decide_purchase_requisition(%L,%L,''reject'','' '')',pg_temp.a(10),current_setting('test.r1')),'P0001','Enter a rejection reason','a rejection needs a reason');
select lives_ok(format('select public.decide_purchase_requisition(%L,%L,''reject'','' Synthetic over budget '')',pg_temp.a(10),current_setting('test.r1')),'the owner rejects');
select is((select status||' '||rejection_note||' '||(rejected_by=pg_temp.a(1))::text from public.purchase_requisitions where id=current_setting('test.r1')::uuid),'rejected Synthetic over budget true','the rejection records who and why');

-- Only the requester or an owner/admin edits; the requester trims it below the threshold and resubmits
select pg_temp.as_user(3);
select throws_ok(format('select public.save_purchase_requisition(%L,%L,%L,%L,null,null,%L)',pg_temp.a(10),current_setting('test.r1'),'Hijack','Synthetic',pg_temp.lines(1)),'P0001','Only the requester or an owner/admin may change this requisition','another member cannot edit it');
select pg_temp.as_user(2);
select lives_ok(format('select public.save_purchase_requisition(%L,%L,%L,%L,null,null,%L)',pg_temp.a(10),current_setting('test.r1'),'Synthetic laptops','Synthetic team growth',pg_temp.lines(50000,30000)),'the requester edits the rejected requisition');
select is(public.submit_purchase_requisition(pg_temp.a(10),current_setting('test.r1')::uuid),false,'within the threshold no approval is needed');
select ok((select rejected_at is null and rejection_note is null from public.purchase_requisitions where id=current_setting('test.r1')::uuid),'resubmitting clears the last rejection');

-- Within the threshold the owner converts one line, then the rest
select pg_temp.as_user(1);
select set_config('test.l1',(select id::text from public.purchase_requisition_items where requisition_id=current_setting('test.r1')::uuid and position=0),true);
select set_config('test.po1',public.convert_purchase_requisition(pg_temp.a(10),current_setting('test.r1')::uuid,pg_temp.a(20),array[current_setting('test.l1')::uuid])::text,true);
select is((select requisition_item_id::text||' '||unit_cost_satang from public.purchase_order_items where purchase_order_id=current_setting('test.po1')::uuid),current_setting('test.l1')||' 50000','the purchase line keeps its requisition line and estimate');
select is((select status from public.purchase_requisitions where id=current_setting('test.r1')::uuid),'submitted','a partial conversion keeps the requisition open');
select throws_ok(format('select public.convert_purchase_requisition(%L,%L,%L,array[%L]::uuid[])',pg_temp.a(10),current_setting('test.r1'),pg_temp.a(20),current_setting('test.l1')),'P0001','Choose lines of this requisition that are not yet converted','a line converts only once');
select throws_ok(format('select public.decide_purchase_requisition(%L,%L,''reject'',''Synthetic late'')',pg_temp.a(10),current_setting('test.r1')),'P0001','Requisitions with converted lines cannot be rejected','converted lines cannot be rejected');
select set_config('test.po2',public.convert_purchase_requisition(pg_temp.a(10),current_setting('test.r1')::uuid,pg_temp.a(20))::text,true);
select is((select status from public.purchase_requisitions where id=current_setting('test.r1')::uuid),'converted','converting the remaining lines completes the requisition');
select is((select jsonb_agg(e->>'status' order by o) from public.purchase_requisitions, jsonb_array_elements(history) with ordinality h(e,o) where id=current_setting('test.r1')::uuid),
  '["draft","submitted","rejected","submitted","submitted","converted"]'::jsonb,'the status history records every step');
select ok((select history->-1->>'purchase_order_number'=(select number from public.purchase_orders where id=current_setting('test.po2')::uuid) from public.purchase_requisitions where id=current_setting('test.r1')::uuid),'history links the purchase order');

-- Above the threshold: approve, then convert everything into one order
select pg_temp.as_user(2);
select set_config('test.r2',public.save_purchase_requisition(pg_temp.a(10),null,'Synthetic desks','Synthetic office move','',null,pg_temp.lines(80000,80000,1))::text,true);
select public.submit_purchase_requisition(pg_temp.a(10),current_setting('test.r2')::uuid);
select pg_temp.as_user(1);
select lives_ok(format('select public.decide_purchase_requisition(%L,%L,''approve'',''Synthetic ok'')',pg_temp.a(10),current_setting('test.r2')),'the owner approves');
select is((select status||' '||(approved_by=pg_temp.a(1))::text from public.purchase_requisitions where id=current_setting('test.r2')::uuid),'approved true','approval records the approver');
select set_config('test.po3',public.convert_purchase_requisition(pg_temp.a(10),current_setting('test.r2')::uuid,pg_temp.a(20))::text,true);
select is((select count(*)::int||' '||sum(unit_cost_satang) from public.purchase_order_items where purchase_order_id=current_setting('test.po3')::uuid and requisition_item_id is not null),'3 160001','every line converts with its reference');
select is((select status from public.purchase_requisitions where id=current_setting('test.r2')::uuid),'converted','the approved requisition is converted');
select throws_ok(format('insert into public.purchase_order_items(org_id,purchase_order_id,description,quantity,unit_cost_satang,requisition_item_id) values(%L,%L,''Forged'',1,1,%L)',pg_temp.a(10),current_setting('test.po3'),current_setting('test.l1')),
  'P0001','Use the requisition conversion command','requisition references cannot be written directly');

-- Module gates and tenant isolation
select pg_temp.as_user(4);
select is((select count(*)::int from public.purchase_requisitions),0,'a role without the module reads nothing');
select throws_ok(format('select public.save_purchase_requisition(%L,null,''x'',''y'',null,null,%L)',pg_temp.a(10),pg_temp.lines(1)),'42501',null,'a role without the module cannot create');
select pg_temp.as_user(5);
select is((select count(*)::int from public.purchase_requisitions),2,'a view-only custom role reads requisitions');
select throws_ok(format('select public.save_purchase_requisition(%L,null,''x'',''y'',null,null,%L)',pg_temp.a(10),pg_temp.lines(1)),'42501',null,'a view-only custom role cannot create');
select pg_temp.as_user(6);
select is((select count(*)::int from public.purchase_requisitions),0,'another workspace reads nothing');
select throws_ok(format('select public.submit_purchase_requisition(%L,%L)',pg_temp.a(10),current_setting('test.r2')),'42501',null,'another workspace cannot act on it');

reset role;
select * from finish();
rollback;
