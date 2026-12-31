-- Planner scope fixture: two sites, two teams. 10 owner and 11 admin hold no binding (org-wide),
-- 12 a site_exec signed for N/OPS, 13 a dept_requester placed at N/OPS, 14 a buyer without planner rights.
create function pg_temp.pid(n int) returns uuid language sql immutable as $$
  select ('c0580000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.pid(1),'Planner scope test','planner-scope-test');
insert into public.org_sites(org_id,site_code,name) values (pg_temp.pid(1),'N','สาขาเหนือ'),(pg_temp.pid(1),'S','สาขาใต้');
insert into public.hospital_department_catalog(org_id,department_code,name)
  values (pg_temp.pid(1),'OPS','ทีมปฏิบัติการ'),(pg_temp.pid(1),'FIN','ทีมงบประมาณ');
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.pid(n),'planner'||n||'@synthetic.invalid',now() from generate_series(10,14) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.pid(1),pg_temp.pid(n),
  (case n when 10 then 'owner' when 11 then 'admin' else 'member' end)::public.role_enum from generate_series(10,14) n;
delete from public.user_roles where org_id=pg_temp.pid(1) and user_id in (pg_temp.pid(12),pg_temp.pid(13),pg_temp.pid(14));
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.pid(1),pg_temp.pid(12),'site_exec'),(pg_temp.pid(1),pg_temp.pid(13),'dept_requester'),(pg_temp.pid(1),pg_temp.pid(14),'buyer');
insert into public.org_positions(id,org_id,user_id,title)
  select gen_random_uuid(),pg_temp.pid(1),pg_temp.pid(n),'ตำแหน่ง '||n from generate_series(12,13) n;
select set_config('request.jwt.claim.sub',pg_temp.pid(10)::text,true);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes) values
  (pg_temp.pid(1),pg_temp.pid(12),'site_exec','{N}','{OPS}'),(pg_temp.pid(1),pg_temp.pid(13),'dept_requester','{N}','{OPS}');
select set_config('request.jwt.claim.sub',pg_temp.pid(11)::text,true);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id=pg_temp.pid(1);
