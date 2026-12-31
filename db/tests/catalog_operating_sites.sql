-- Native psql fixture. Every failed assertion aborts; role assignments go through dual control.
\set ON_ERROR_STOP on
begin;
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('63006340-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.actor(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.k(n),
    'aal','aal2','session_id',pg_temp.k(n+100))::text,true)
$$;
create function pg_temp.expect(value boolean,label text) returns text language plpgsql as $$
begin
  if value is distinct from true then raise exception 'Failed: %',label; end if;
  return 'ok - '||label;
end $$;
create function pg_temp.expect_error(statement text,code text,label text) returns text language plpgsql as $$
begin
  begin execute statement;
  exception when others then
    if sqlstate=code then return 'ok - '||label; end if;
    raise;
  end;
  raise exception 'Expected %: %',code,label;
end $$;

insert into auth.users(id) select pg_temp.k(n) from generate_series(1,5) n;
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.k(n+100),pg_temp.k(n),now(),now() from generate_series(1,5) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.k(10),'Operating site test','catalog-operating-site-test'),(pg_temp.k(11),'Peer','catalog-operating-site-peer');
insert into public.memberships(org_id,user_id,role)
  select pg_temp.k(10),pg_temp.k(n),(case n when 1 then 'owner' when 4 then 'member' else 'admin' end)::public.role_enum
  from generate_series(1,5) n;
insert into public.org_sites(org_id,site_code,name) values
  (pg_temp.k(10),'A','Site A'),(pg_temp.k(10),'B','Site B'),(pg_temp.k(11),'PEER','Peer site');
insert into public.hospital_department_catalog(org_id,department_code,name) values (pg_temp.k(10),'OPS','Operations');
insert into public.products(org_id,sku,name,is_stockable,operating_site_code)
  select pg_temp.k(10),name,name,true,site from (values ('A','A'),('B','B'),('shared',null)) f(name,site);
insert into public.vendors(org_id,name,operating_site_code) select org_id,name,operating_site_code
  from public.products where org_id=pg_temp.k(10);
-- Stock in a warehouse with no branch: a stock reader bound to a branch never sees it; only staff not bound to a branch do
-- (owner answer of 2026-12-11 on item 266, reading B; 20261231099500).
insert into public.warehouses(id,org_id,code,name) values (pg_temp.k(60),pg_temp.k(10),'W60','No-branch warehouse');
insert into public.stock_balances(org_id,product_id,warehouse_id,quantity)
  select org_id,id,pg_temp.k(60),5 from public.products where org_id=pg_temp.k(10);
select pg_temp.expect((select count(*)=2 from public.privacy_classification where table_name in ('products','vendors')
    and column_name='operating_site_code' and classification='internal' and protection='metadata'),
  'both operating-site columns have privacy classifications');
select pg_temp.expect_error($$insert into public.products(org_id,name,operating_site_code)
  values(pg_temp.k(10),'peer','PEER')$$,'23503','product site must belong to its organization');
select pg_temp.expect_error($$insert into public.vendors(org_id,name,operating_site_code)
  values(pg_temp.k(10),'peer','PEER')$$,'23503','vendor site must belong to its organization');
select pg_temp.expect(has_function_privilege('authenticated','private.effective_operating_site(uuid)','execute')
  and not has_function_privilege('anon','private.effective_operating_site(uuid)','execute')
  and not has_function_privilege('service_role','private.effective_operating_site(uuid)','execute'),
  'only the authenticated application role may execute the effective-site helper');

set local role authenticated;
select pg_temp.expect(private.effective_operating_site(pg_temp.k(10)) is null,'absent subject has no effective site');
select pg_temp.actor(1);
\set writer 'admin'
select public.save_custom_role(pg_temp.k(10),null,'Scoped lookup','Scoped lookup',
  '{inventory:access,requisitions:access,requisitions:create}') as reader \gset
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),array[:'writer']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),array[:'reader']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(5),array[:'writer',:'reader']);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes)
  values(pg_temp.k(10),pg_temp.k(3),:'writer','{A,B}','{OPS}'),
        (pg_temp.k(10),pg_temp.k(4),:'reader','{A}','{OPS}'),
        (pg_temp.k(10),pg_temp.k(5),:'reader','{A}','{OPS}'),
        (pg_temp.k(10),pg_temp.k(5),:'writer','{B}','{OPS}');
select pg_temp.actor(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id=pg_temp.k(10);

select pg_temp.actor(3);
select pg_temp.expect(private.effective_operating_site(pg_temp.k(10)) is null,'multiple live sites without selection');
select pg_temp.expect((select count(*)=3 from public.products where org_id=pg_temp.k(10))
  and (select count(*)=3 from public.vendors where org_id=pg_temp.k(10)),'no selection includes both signed sites and shared');
select pg_temp.expect_error($$select public.select_operating_site(pg_temp.k(10),'INVALID')$$,'42501','invalid choice rejected');
select pg_temp.expect_error($$insert into public.vendors(org_id,name) values(pg_temp.k(10),'invalid shared')$$,'42501','bound writer cannot create shared');
insert into public.vendors(org_id,name,operating_site_code) values(pg_temp.k(10),'explicit','B');
select pg_temp.expect((select operating_site_code='B' from public.vendors where name='explicit'),'explicit signed site works without selection');

select public.select_operating_site(pg_temp.k(10),'A');
select pg_temp.expect(private.effective_operating_site(pg_temp.k(10))='A' and
  private.effective_operating_site(pg_temp.k(11)) is null,'live saved A and no cross-tenant selection');
select pg_temp.expect((select array_agg(name order by name)=array['A','shared'] from public.products where org_id=pg_temp.k(10))
  and (select array_agg(name order by name)=array['A','shared'] from public.vendors where org_id=pg_temp.k(10)),
  'selected A sees only A and shared in both base tables');
select pg_temp.expect((select count(*)=0 from public.erp_inventory_item_directory where org_id=pg_temp.k(10)),
  'a site-bound caller sees no stock in a warehouse without a branch (owner answer of 2026-12-11 on item 266)');
select pg_temp.expect(public.erp_requisition_item(pg_temp.k(10),'A','OPS','A') is not null
  and public.erp_requisition_item(pg_temp.k(10),'A','OPS','B') is null
  and public.erp_requisition_item(pg_temp.k(10),'A','OPS','shared') is not null,
  'authorized site and department can resolve its own SKU and shared SKU');
select pg_temp.expect_error($$select public.erp_requisition_item(pg_temp.k(10),'B','OPS','shared')$$,'42501','request site must agree with selection');
select pg_temp.expect_error($$select public.erp_requisition_item(pg_temp.k(10),'A','OTHER','shared')$$,'42501','department grant still required');
insert into public.products(org_id,name) values(pg_temp.k(10),'implicit product');
insert into public.vendors(org_id,name) values(pg_temp.k(10),'implicit vendor');
select pg_temp.expect((select operating_site_code='A' and home_branch is null from public.products where name='implicit product')
  and (select operating_site_code='A' from public.vendors where name='implicit vendor'),'selected site stamped independently of statutory branch');
select pg_temp.expect_error($$insert into public.products(org_id,name,operating_site_code) values(pg_temp.k(10),'other','B')$$,
  '42501','selected A rejects explicit B');
select pg_temp.expect_error($$update public.products set operating_site_code=null where name='A'$$,'42501','cannot declassify scoped product');
select pg_temp.expect_error($$update public.vendors set operating_site_code='B' where name='A'$$,'42501','retagging to an unselected site fails');
select pg_temp.expect_error($$delete from public.vendors where name='B'$$,'42501','existing table-level delete restriction remains');
select public.select_operating_site(pg_temp.k(10),'B');
select pg_temp.expect((select array_agg(name order by name)=array['B','shared'] from public.products where org_id=pg_temp.k(10))
  and (select array_agg(name order by name)=array['B','explicit','shared'] from public.vendors where org_id=pg_temp.k(10)),
  'selected B sees only B and shared in both base tables');

select pg_temp.actor(4);
select pg_temp.expect(private.effective_operating_site(pg_temp.k(10))='A' and public.operating_site_choice(pg_temp.k(10)) is null,
  'sole signed site resolves without saving');
select pg_temp.expect((select count(*)=0 from public.products where org_id=pg_temp.k(10)) and
  (select count(*)=0 from public.vendors where org_id=pg_temp.k(10)) and
  (select count(*)=0 from public.erp_inventory_item_directory where org_id=pg_temp.k(10)),
  'projection-only role cannot open either base catalog; bound to A, it sees no no-branch stock (owner answer of 2026-12-11 on item 266)');
select pg_temp.expect_error($$insert into public.products(org_id,name) values(pg_temp.k(10),'forbidden')$$,'42501','selection cannot confer product creation');

select pg_temp.actor(5);
select public.select_operating_site(pg_temp.k(10),'A');
select pg_temp.expect_error($$insert into public.vendors(org_id,name,operating_site_code) values(pg_temp.k(10),'split','A')$$,
  '42501','site on one grant and create on another cannot be combined');
select pg_temp.actor(1);
update public.staff_role_bindings set requested_by=auth.uid(),active=false,approved_by=null
  where org_id=pg_temp.k(10) and user_id=pg_temp.k(5) and role_key=:'reader';
select pg_temp.actor(5);
select pg_temp.expect(public.operating_site_choice(pg_temp.k(10))='A' and private.effective_operating_site(pg_temp.k(10))='B',
  'revoked saved A falls back to sole live B');
insert into public.vendors(org_id,name) values(pg_temp.k(10),'sole');
select pg_temp.expect((select operating_site_code='B' from public.vendors where name='sole'),'sole eligible site stamped on insert');
select pg_temp.actor(1);
update public.staff_role_bindings set requested_by=auth.uid(),active=false,approved_by=null
  where org_id=pg_temp.k(10) and user_id=pg_temp.k(5) and role_key=:'writer';
select pg_temp.actor(5);
select pg_temp.expect(private.effective_operating_site(pg_temp.k(10)) is null and
  (select count(*)=0 from public.vendors where operating_site_code is not null),'all revoked grants remove effective site and scoped reads');
select pg_temp.expect_error($$insert into public.vendors(org_id,name) values(pg_temp.k(10),'stale')$$,'42501','stale saved choice cannot default shared');
select pg_temp.actor(1);
insert into public.vendors(org_id,name) values(pg_temp.k(10),'legacy');
select pg_temp.expect((select operating_site_code is null from public.vendors where name='legacy'),
  'unbound legacy owner can create shared with no operating site');
-- A signed custom product creator is still a member, so tenant_insert remains decisive.
select public.save_custom_role(pg_temp.k(10),null,'Catalog contributor','Catalog contributor',
  '{products:access,products:create}') as contributor \gset
select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),array[:'contributor']);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes)
  values(pg_temp.k(10),pg_temp.k(4),:'contributor','{A}');
select pg_temp.actor(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid()
  where org_id=pg_temp.k(10) and user_id=pg_temp.k(4) and role_key=:'contributor';
select pg_temp.actor(4);
select pg_temp.expect(private.erp_scope_allows(pg_temp.k(10),'{products}','create','{A}','{}') and
  not private.is_org_staff(pg_temp.k(10)), 'signed create grant retains the existing staff boundary');
select pg_temp.expect_error($$insert into public.products(org_id,name,operating_site_code) values(pg_temp.k(10),'nonstaff','A')$$,
  '42501','site grant does not broaden the original staff-only write policy');
select pg_temp.actor(4);
select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.k(4),'role','authenticated',
  'session_id',pg_temp.k(999),'aal','aal2')::text,true);
select pg_temp.expect(private.effective_operating_site(pg_temp.k(10)) is null,'invalid session fails closed');
reset role;
update public.memberships set deactivated_at=now() where org_id=pg_temp.k(10) and user_id=pg_temp.k(4);
set local role authenticated;
select pg_temp.actor(4);
select pg_temp.expect(private.effective_operating_site(pg_temp.k(10)) is null,'deactivated membership has no effective site');
-- The viewed statutory branch remains an independent restriction, even at an authorized operating site.
reset role;
insert into public.org_branches(org_id,branch_code,name) values
  (pg_temp.k(10),'00001','North statutory branch'),(pg_temp.k(10),'00002','South statutory branch');
insert into public.products(org_id,name,home_branch,operating_site_code)
  values(pg_temp.k(10),'statutory test','00002','B');
set local role authenticated;
select pg_temp.actor(3);
select set_config('request.headers',json_build_object('x-bbn-branch',pg_temp.k(10)::text||':00001')::text,true);
select pg_temp.expect(private.effective_operating_site(pg_temp.k(10))='B' and
  not exists(select from public.products where name='statutory test'),'selected operating site cannot bypass the statutory branch filter');
select set_config('request.headers',json_build_object('x-bbn-branch',pg_temp.k(10)::text||':00002')::text,true);
select pg_temp.expect(exists(select from public.products where name='statutory test' and home_branch='00002'
  and operating_site_code='B'),'statutory branch and operating site retain distinct stored values');
rollback;
