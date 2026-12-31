-- Run in a migrated disposable database. Exercise the same RLS, JWT and role RPC paths as clients.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('ec310000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.act(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.k(n),
    'session_id',pg_temp.k(n+100),'aal','aal2','role','authenticated')::text,true)::text;
$$;
insert into auth.users(id) select pg_temp.k(n) from generate_series(1,7) n;
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.k(n+100),pg_temp.k(n),now(),now() from generate_series(1,7) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from generate_series(1,7) n;
insert into public.organizations(id,name,slug) values (pg_temp.k(10),'Scope A','w4-scope-a');
insert into public.memberships(org_id,user_id,role)
select pg_temp.k(10),pg_temp.k(n),(case n when 1 then 'owner' when 2 then 'admin' else 'member' end)::public.role_enum
from generate_series(1,7) n;
set local role authenticated;
select pg_temp.act(1);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),'{telesale}');
select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),'{buyer}');
select public.set_member_roles(pg_temp.k(10),pg_temp.k(5),'{internal_audit}');
select public.set_member_roles(pg_temp.k(10),pg_temp.k(6),'{dept_manager}');
select public.set_member_roles(pg_temp.k(10),pg_temp.k(7),'{quality_dms}');
insert into public.org_sites values (pg_temp.k(10),'N','North'),(pg_temp.k(10),'S','South');
insert into public.hospital_department_catalog values (pg_temp.k(10),'A','Department A'),(pg_temp.k(10),'B','Department B');
insert into public.department_budgets(org_id,site_code,department_code,fiscal_year,budget_satang)
values(pg_temp.k(10),'N','A',2027,150);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes,approval_limit_satang) values
  (pg_temp.k(10),pg_temp.k(4),'buyer','{N}','{}',0),
  (pg_temp.k(10),pg_temp.k(6),'dept_manager','{N}','{A}',100),
  (pg_temp.k(10),pg_temp.k(3),'telesale','{N}','{A}',0);
select throws_ok($$update public.staff_role_bindings set active=true,approved_by=auth.uid()
  where user_id=pg_temp.k(4)$$,'23514',null,'maker cannot countersign an assignment');
select throws_ok($$update public.staff_role_bindings set site_codes='{FAKE}' where user_id=pg_temp.k(4)$$,
 '23514',null,'unknown site cannot enter a binding');
select pg_temp.act(2);
select throws_ok($$update public.staff_role_bindings set active=true,approved_by=auth.uid(),approval_limit_satang=500
  where user_id=pg_temp.k(6)$$,'42501',null,'checker cannot increase the proposed amount while signing');
update public.staff_role_bindings set active=true,approved_by=auth.uid();
select is((select count(*) from public.staff_role_bindings where active),3::bigint,'distinct checker activates three drafts');
select throws_ok($$select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),'{buyer,warehouse}')$$,
 '23514',null,'an unscoped receiving role conflicts with a North buyer');
select throws_ok($$select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),'{ap_accountant,treasury_asset}')$$,
 '23514',null,'AP and treasury cannot be assigned together');
select throws_ok($$select public.set_member_roles(pg_temp.k(10),pg_temp.k(5),'{internal_audit,buyer}')$$,
 '23514',null,'auditor cannot acquire a purchasing writer role');
select pg_temp.act(1);
-- Install disjoint roles and their approvals atomically, then try overlapping an existing pair.
set constraints public.check_assignment_separation deferred;
select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),'{buyer,warehouse}');
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes)
  values(pg_temp.k(10),pg_temp.k(4),'warehouse','{S}');
select pg_temp.act(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where role_key='warehouse';
set constraints public.check_assignment_separation immediate;
select is((select count(*) from public.staff_role_bindings where user_id=pg_temp.k(4) and active),2::bigint,
 'buyer and receiver can hold disjoint approved sites');
create function pg_temp.overlap_sites() returns void language plpgsql as $$
begin
  set constraints public.check_assignment_separation deferred;
  perform pg_temp.act(1);
  update public.staff_role_bindings set active=false,approved_by=null,requested_by=auth.uid(),site_codes='{N}' where role_key='warehouse';
  perform pg_temp.act(2);
  update public.staff_role_bindings set active=true,approved_by=auth.uid() where role_key='warehouse';
  set constraints public.check_assignment_separation immediate;
end $$;
select throws_ok('select pg_temp.overlap_sites()','23514',null,'signed buyer and warehouse bindings at the same site are refused');
select pg_temp.act(1);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(5),array['internal_audit',
 public.save_custom_role(pg_temp.k(10),null,'Audit reader','ตรวจสอบ',array['finance:access'])]);
create function pg_temp.audit_custom() returns text language sql as $$
  select role_key from public.user_roles where user_id=pg_temp.k(5) and role_key like 'custom_%';
$$;
select throws_ok($$select public.save_custom_role(pg_temp.k(10),pg_temp.audit_custom(),'Audit reader','ตรวจสอบ',
 '{finance:access,finance:edit}')$$,'23514',null,'editing an already assigned custom role cannot escalate an auditor');
reset role;
select throws_ok($$insert into public.role_permissions values('internal_audit','inventory:approve')$$,
 '23514',null,'auditor matrix rejects supply write grants');

set local role authenticated;
select pg_temp.act(6);
select is(public.reserve_department_budget(pg_temp.k(10),'N','A',2027,100),100::bigint,'exact DOA limit reserves funds');
select throws_ok($$select public.reserve_department_budget(pg_temp.k(10),'N','A',2027,101)$$,'42501',null,'over-limit approval refused');
select throws_ok($$select public.reserve_department_budget(pg_temp.k(10),'S','A',2027,1)$$,'42501',null,'wrong site refused');
select throws_ok($$select public.reserve_department_budget(pg_temp.k(10),'N','B',2027,1)$$,'42501',null,'wrong cost center refused');
select throws_ok($$select public.reserve_department_budget(pg_temp.k(10),'N','A',2027,51)$$,'23514',null,'commitment cannot exceed available budget');
select is((select committed_satang from public.department_budgets),100::bigint,'rejected requests leave committed funds unchanged');

select pg_temp.act(7);
insert into public.dms_document_versions(org_id,document_code,version,content_sha256)
  values(pg_temp.k(10),'SOP',1,repeat('a',64));
select throws_ok($$update public.dms_document_versions set approved_by=auth.uid()$$,'42501',null,'DMS author cannot self-approve');
select throws_ok($$update public.dms_document_versions set approved_by=pg_temp.k(1)$$,'42501',null,'DMS author cannot impersonate a checker');
select pg_temp.act(1);
update public.dms_document_versions set approved_by=auth.uid() where document_code='SOP';
select is((select approved_by from public.dms_document_versions),pg_temp.k(1),'independent DMS checker signs the version');

-- Identical source module (notes), content and visibility. Only the document ACL differs.
reset role;
insert into public.knowledge_notes(id,org_id,slug,title,body,kind,visibility,author_id,updated_by)
select pg_temp.k(n),pg_temp.k(10),'scope-'||n,'needle','Scope fixture','note','workspace',pg_temp.k(1),pg_temp.k(1)
from generate_series(30,36) n;
set local role authenticated;
select pg_temp.act(1);
insert into public.knowledge_chunks(org_id,source_kind,source_id,source_sha256,ordinal,span_start,span_end)
  select pg_temp.k(10),source_kind,source_id,source_sha256,0,0,6 from public.knowledge_index_candidates(pg_temp.k(10),50);
insert into public.knowledge_document_acls(org_id,source_kind,source_id,visibility,allowed_modules,site_codes,department_codes,owner_user_id) values
  (pg_temp.k(10),'note',pg_temp.k(30),'org_public','{}','{}','{}',null),
  (pg_temp.k(10),'note',pg_temp.k(31),'module_scoped','{finance}','{}','{}',null),
  (pg_temp.k(10),'note',pg_temp.k(32),'module_scoped','{payroll}','{}','{}',null),
  (pg_temp.k(10),'note',pg_temp.k(33),'department_scoped','{telesale}','{N}','{A}',null),
  (pg_temp.k(10),'note',pg_temp.k(34),'department_scoped','{telesale}','{S}','{A}',null),
  (pg_temp.k(10),'note',pg_temp.k(35),'department_scoped','{telesale}','{N}','{B}',null),
  (pg_temp.k(10),'note',pg_temp.k(36),'owner_private','{}','{}','{}',pg_temp.k(1));
select is((select count(*) from public.knowledge_search(pg_temp.k(10),'{needle}') where source_id in(pg_temp.k(31),pg_temp.k(32))),
  2::bigint,'finance and payroll chunks exist and rank for an authorized owner');
select pg_temp.act(3);
select is((select count(*) from public.knowledge_search(pg_temp.k(10),'{needle}') where source_id in(pg_temp.k(31),pg_temp.k(32))),
  0::bigint,'telesale search returns zero finance and payroll chunks');
select results_eq($$select source_id from public.knowledge_search(pg_temp.k(10),'{needle}') order by source_id$$,
  $$select pg_temp.k(n) from (values (30),(33)) expected(n) order by n$$,
  'telesale finds only the public note and its own site and cost center');
select is((select count(*) from public.knowledge_chunks),2::bigint,'direct chunk reads obey the same ACL');
select is((select count(*) from public.knowledge_index_candidates(pg_temp.k(10),50)),0::bigint,'hidden sources cannot be re-indexed to read their text');
select is((select count(*) from public.knowledge_document_acls),0::bigint,'telesale cannot enumerate document ACL metadata');
select pg_temp.act(1);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),'{payroll_specialist}');
select public.set_member_roles(pg_temp.k(10),pg_temp.k(6),'{hr_manager}');
reset role;
insert into public.payroll_runs(id,org_id,kind,period_month,pay_date,social_security_bps,social_security_cap_satang,created_by)
  values(pg_temp.k(80),pg_temp.k(10),'regular','2027-01-01','2027-01-31',0,0,pg_temp.k(4));
insert into public.payroll_payslips(org_id,run_id,employee_id,employee_name,lines,gross_satang,deduction_satang,net_satang,employer_satang)
  values(pg_temp.k(10),pg_temp.k(80),pg_temp.k(4),'Payroll fixture','[]',100,0,100,0);
select throws_ok($$update public.payroll_runs set status='approved',approved_at=now(),approved_by=pg_temp.k(4) where id=pg_temp.k(80)$$,
  '23514',null,'payroll specialist cannot release own payroll');
select throws_ok($$update public.payroll_runs set status='approved',approved_at=now(),approved_by=pg_temp.k(3) where id=pg_temp.k(80)$$,
  '23514',null,'payroll review requires a designated management role');
select throws_ok($$update public.payroll_runs set status='approved',approved_at=now(),approved_by=pg_temp.k(6) where id=pg_temp.k(80)$$,
  '23514',null,'a different actor cannot sign as the HR manager');
select pg_temp.act(6);
set local role authenticated;
select lives_ok($$select public.payroll_transition_run(pg_temp.k(10),pg_temp.k(80),'approve')$$,
  'an independent HR manager can approve the specialist run through the payroll RPC');
select is((select approved_by from public.payroll_runs where id=pg_temp.k(80)),auth.uid(),'payroll records the signed-in checker');
reset role;
select * from finish(true);
rollback;
