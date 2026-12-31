-- Item 63 (20261231006400): private.erp_scope_allows lets an owner or admin without a site binding act at every
-- site and department (matrix line 80, exec_platform group/system scope), so cost-centre posting and procurement
-- follow the same rule as the quote list, sale conversion and Longstay. Only an unbound owner may approve any amount
-- (20261231020200): an unbound admin keeps the approval-limit check, so money keeps separation of duties. A bound
-- owner or admin keeps its signed scope, and every other role still needs a binding that lists the site.
-- An unbound grp_cfo reads (only) at every site too (20261231098930). obserp/internal/erpwire/access_test.go
-- mirrors these cases.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('e5c00000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.act(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.k(n),
    'session_id',pg_temp.k(n+100),'aal','aal2','role','authenticated')::text,true)::text;
$$;
insert into auth.users(id) select pg_temp.k(n) from generate_series(1,5) n;
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.k(n+100),pg_temp.k(n),now(),now() from generate_series(1,5) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values (pg_temp.k(10),'Synthetic scope root','synthetic-scope-root');
-- 1 owner and 2 admin without bindings, 3 dept_manager bound to North/A, 4 admin bound to North/A, 5 grp_cfo unbound.
insert into public.memberships(org_id,user_id,role)
select pg_temp.k(10),pg_temp.k(n),(case n when 1 then 'owner' when 3 then 'member' when 5 then 'member' else 'admin' end)::public.role_enum
from generate_series(1,5) n;
insert into public.org_sites values (pg_temp.k(10),'N','North'),(pg_temp.k(10),'S','South');
insert into public.hospital_department_catalog values (pg_temp.k(10),'A','Department A'),(pg_temp.k(10),'B','Department B');
insert into public.department_budgets(org_id,site_code,department_code,fiscal_year,budget_satang)
  values (pg_temp.k(10),'S','B',2027,1000000),(pg_temp.k(10),'N','A',2027,1000000000);
insert into public.products(org_id,name,sku,unit,type,is_stockable,cost_satang)
  values (pg_temp.k(10),'Synthetic gauze','GAUZE-1','box','goods',true,500);

set local role authenticated;
select pg_temp.act(1);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),'{dept_manager}');
select public.set_member_roles(pg_temp.k(10),pg_temp.k(5),'{grp_cfo}');
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes,approval_limit_satang) values
  (pg_temp.k(10),pg_temp.k(3),'dept_manager','{N}','{A}',100000),
  (pg_temp.k(10),pg_temp.k(4),'admin','{N}','{A}',100000);
select pg_temp.act(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id=pg_temp.k(10);

select pg_temp.act(1);
select lives_ok($$select public.reserve_department_budget(pg_temp.k(10),'S','B',2027,250000)$$,
  'an owner without a binding posts a commitment to the South/B cost centre');
select is((select committed_satang from public.department_budgets where org_id=pg_temp.k(10) and site_code='S'),250000::bigint,
  'the South/B budget carries the owner''s commitment');
select lives_ok($$select public.erp_requisition_item(pg_temp.k(10),'S','B','GAUZE-1')$$,
  'an owner without a binding raises a requisition line at the South site');

select pg_temp.act(3);
select ok((select bool_and(active) from public.staff_role_bindings where org_id=pg_temp.k(10)),'both bindings are signed and active');
select throws_ok($$select public.reserve_department_budget(pg_temp.k(10),'S','B',2027,1000)$$,'42501',null,
  'a dept_manager bound to North/A cannot post to the South/B cost centre');
select throws_ok($$select public.erp_requisition_item(pg_temp.k(10),'S','B','GAUZE-1')$$,'42501',null,
  'a dept_manager bound to North/A cannot raise a requisition line at South');
select is(public.erp_requisition_item(pg_temp.k(10),'N','A','GAUZE-1')->>'sku','GAUZE-1',
  'the dept_manager still raises a requisition line inside its binding');

select pg_temp.act(4);
select throws_ok($$select public.reserve_department_budget(pg_temp.k(10),'S','B',2027,1000)$$,'42501',null,
  'an admin bound to North/A keeps its signed scope and cannot post at South');

select lives_ok($$select public.reserve_department_budget(pg_temp.k(10),'N','A',2027,90000)$$,
  'an admin bound to North/A approves within its 100000 limit');

select pg_temp.act(1);
select lives_ok($$select public.reserve_department_budget(pg_temp.k(10),'N','A',2027,50000000)$$,
  'an owner without a binding approves a commitment above every signed limit');
select pg_temp.act(2);
select throws_ok($$select public.reserve_department_budget(pg_temp.k(10),'N','A',2027,50000000)$$,'42501',null,
  'an admin without a binding is refused the same amount: no signed limit, no approval');
select is((select committed_satang from public.department_budgets where org_id=pg_temp.k(10) and site_code='N'),50090000::bigint,
  'North/A carries only the bound admin''s and the owner''s commitments');


-- 20261231098930 (owner 2026-12-10): an unbound grp_cfo is group-level finance, so it reads every site and
-- department, but approves only inside a binding like any other role.
select pg_temp.act(5);
select ok(private.erp_scope_allows(pg_temp.k(10),'{finance}','access','{S}','{B}'),
  'an unbound grp_cfo reads finance at every site and department');
select ok(not private.erp_scope_allows(pg_temp.k(10),'{finance}','approve','{S}','{}'),
  'an unbound grp_cfo approves at no site');
select ok(not private.erp_scope_allows(pg_temp.k(10),'{finance}','approve','{}','{}',1),
  'an unbound grp_cfo approves no amount');
select pg_temp.act(3);
select ok(not private.erp_scope_allows(pg_temp.k(10),'{requisitions}','access','{S}','{}'),
  'a dept_manager bound to North reads nothing at South');

select * from finish();
rollback;
