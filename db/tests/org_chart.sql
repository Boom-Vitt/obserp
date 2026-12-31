-- Administrator-only, disposable fully migrated database. Never run against live data.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.oc(n integer) returns uuid language sql immutable as $$
  select ('0c357000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.act_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.oc(n))::text,true);
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.oc(1),'chart-owner@example.invalid',now()),
  (pg_temp.oc(2),'chart-member@example.invalid',now()),
  (pg_temp.oc(3),'chart-outsider@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.oc(10),'obserp chart fixture','org-chart-fixture'),
  (pg_temp.oc(20),'obserp other chart fixture','org-chart-other-fixture');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.oc(10),pg_temp.oc(1),'owner'),
  (pg_temp.oc(10),pg_temp.oc(2),'member'),
  (pg_temp.oc(20),pg_temp.oc(3),'owner');
update public.profiles set full_name='Chart Lead' where id=pg_temp.oc(1);

select is((select count(*) from pg_class where oid in ('public.org_departments'::regclass,'public.org_positions'::regclass)
  and relrowsecurity and relforcerowsecurity),2::bigint,'both tables enable and force RLS');
select is((select count(*) from public.privacy_classification where table_name in ('org_departments','org_positions')),16::bigint,'all org chart columns are registered in privacy_classification');
select ok(not has_table_privilege('anon','public.org_positions','SELECT'),'anonymous cannot read the chart');

-- Owner builds: lead <- manager <- clerk, in one department.
select pg_temp.act_as(1);
set local role authenticated;
select lives_ok($$insert into public.org_departments(id,org_id,name,name_th) values (pg_temp.oc(100),pg_temp.oc(10),'Operations','ปฏิบัติการ')$$,'owner adds a department');
select lives_ok($$insert into public.org_positions(id,org_id,title,user_id,department_id) values (pg_temp.oc(101),pg_temp.oc(10),'Lead',pg_temp.oc(1),pg_temp.oc(100))$$,'owner adds the top position');
select lives_ok($$insert into public.org_positions(id,org_id,title,reports_to) values (pg_temp.oc(102),pg_temp.oc(10),'Manager',pg_temp.oc(101))$$,'owner adds a vacant position under it');
select lives_ok($$insert into public.org_positions(id,org_id,title,user_id,reports_to) values (pg_temp.oc(103),pg_temp.oc(10),'Clerk',pg_temp.oc(2),pg_temp.oc(102))$$,'owner seats a member');

select throws_ok($$update public.org_positions set reports_to=pg_temp.oc(103) where id=pg_temp.oc(101)$$,'23514',null,'a position cannot report to someone below it');
select throws_ok($$update public.org_positions set reports_to=id where id=pg_temp.oc(102)$$,'23514',null,'a position cannot report to itself');
select throws_ok($$insert into public.org_positions(id,org_id,title,reports_to) values (pg_temp.oc(104),pg_temp.oc(10),'A',pg_temp.oc(105)),(pg_temp.oc(105),pg_temp.oc(10),'B',pg_temp.oc(104))$$,'23514',null,'a multi-row insert cannot close a reporting loop');
select throws_ok($$insert into public.org_positions(org_id,title,user_id) values (pg_temp.oc(10),'Second seat',pg_temp.oc(2))$$,'23505',null,'a member holds one position');
select throws_ok($$insert into public.org_positions(org_id,title,user_id) values (pg_temp.oc(10),'Stranger',pg_temp.oc(3))$$,'23503',null,'only workspace members can be seated');
select throws_ok($$insert into public.org_positions(org_id,title) values (pg_temp.oc(20),'Elsewhere')$$,'42501',null,'owner cannot write into another workspace');
select lives_ok($$update public.org_positions set reports_to=pg_temp.oc(101) where id=pg_temp.oc(103)$$,'owner moves a reporting line');

-- The chart's headcount and head (org_unit_staff): seated members of the department, and the seated member its
-- other seats report to. A department with no reporting line has no head.
select lives_ok($$update public.org_positions set department_id=pg_temp.oc(100) where id in (pg_temp.oc(102),pg_temp.oc(103))$$,'owner places the seats in the department');
select lives_ok($$insert into public.org_departments(id,org_id,name) values (pg_temp.oc(110),pg_temp.oc(10),'Kitchen')$$,'owner adds a second department');
select lives_ok($$insert into public.org_positions(id,org_id,title,department_id) values (pg_temp.oc(111),pg_temp.oc(10),'Cook',pg_temp.oc(110))$$,'owner adds a vacant seat to it');
select results_eq($$select department_id,headcount,manager_name from public.org_unit_staff(pg_temp.oc(10)) order by department_id$$,
  $$values (pg_temp.oc(100),2,'Chart Lead'::text),(pg_temp.oc(110),0,null::text)$$,'owner reads each department''s seated headcount and head');

-- Members view, never edit.
select pg_temp.act_as(2);
select is((select count(*) from public.org_positions),4::bigint,'member reads the whole chart');
select is((select count(*) from public.org_departments),2::bigint,'member reads departments');
select results_eq($$select department_id,headcount,manager_name from public.org_unit_staff(pg_temp.oc(10)) order by department_id$$,
  $$values (pg_temp.oc(100),2,'Chart Lead'::text),(pg_temp.oc(110),0,null::text)$$,'member reads the same headcount and head');
select throws_ok($$insert into public.org_positions(org_id,title) values (pg_temp.oc(10),'Self-made')$$,'42501',null,'member cannot add positions');
update public.org_positions set reports_to=null where id=pg_temp.oc(103);
select is((select reports_to from public.org_positions where id=pg_temp.oc(103)),pg_temp.oc(101),'member cannot move reporting lines');
delete from public.org_positions where id=pg_temp.oc(103);
delete from public.org_departments where id=pg_temp.oc(100);
select is((select count(*) from public.org_positions),4::bigint,'member cannot delete positions');
select is((select count(*) from public.org_departments),2::bigint,'member cannot delete departments');

-- Other workspaces see nothing.
select pg_temp.act_as(3);
select is((select count(*) from public.org_positions),0::bigint,'another workspace cannot read positions');
select is((select count(*) from public.org_departments),0::bigint,'another workspace cannot read departments');
select is((select count(*) from public.org_unit_staff(pg_temp.oc(10))),0::bigint,'another workspace reads no headcount or head');

-- Removing things leaves the chart intact.
reset role;
delete from public.org_departments where id=pg_temp.oc(100);
select is((select department_id from public.org_positions where id=pg_temp.oc(101)),null::uuid,'deleting a department keeps its positions');
delete from public.memberships where org_id=pg_temp.oc(10) and user_id=pg_temp.oc(2);
select is((select user_id from public.org_positions where id=pg_temp.oc(103)),null::uuid,'removing a member vacates the seat');
select is((select org_id from public.org_positions where id=pg_temp.oc(103)),pg_temp.oc(10),'the vacated seat stays in its workspace');
delete from public.org_positions where id=pg_temp.oc(101);
select is((select count(*) from public.org_positions where org_id=pg_temp.oc(10) and reports_to is null),3::bigint,'deleting a manager leaves the reports on the chart');

select * from finish();
rollback;
