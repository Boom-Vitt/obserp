-- Yearly leave days, asking for leave and deciding it (20261231100522_leave_quotas.sql). Synthetic people only; calls are made as the app makes them.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$ select ('b5220000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
create function pg_temp.org() returns uuid language sql immutable as $$ select pg_temp.u(900) $$;
create function pg_temp.yr() returns integer language sql stable as $$ select extract(year from now() at time zone 'Asia/Bangkok')::integer $$;
create function pg_temp.call(n integer,q text) returns jsonb language plpgsql as $$
declare r jsonb;
begin
  perform set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(n))::text,true);
  set local role authenticated;
  execute 'select to_jsonb(('||q||'))' into r;
  reset role;
  return r;
end $$;
-- 'ok', or "SQLSTATE message".
create function pg_temp.try(n integer,q text) returns text language plpgsql as $$
begin
  perform pg_temp.call(n,q);
  return 'ok';
exception when others then return sqlstate||' '||sqlerrm;
end $$;
create function pg_temp.quota(n integer,employee integer,days integer,y integer default pg_temp.yr()) returns text language sql as $$
  select pg_temp.try(n,format('public.hr_set_leave_quota(%L,%L,%s,%L)',pg_temp.org(),pg_temp.u(employee),y,days)) $$;
create function pg_temp.approver(employee integer,approver integer) returns text language sql as $$
  select pg_temp.try(1,format('public.hr_set_leave_allowance(%L,%L,%s,%L,null)',pg_temp.org(),pg_temp.u(employee),pg_temp.yr(),pg_temp.u(approver))) $$;
create function pg_temp.ask(n integer,day date,days integer default 1,type integer default null,half boolean default false) returns text language sql as $$
  select pg_temp.try(n,format('public.erp_ess_submit(%L,''leave'',%L,%s,0,0,null,%L,%L)',pg_temp.org(),day,days,case when type is not null then pg_temp.u(type) end,half)) $$;
create function pg_temp.decide(n integer,request uuid,status text,note text default null) returns text language sql as $$
  select pg_temp.try(n,format('public.hr_transition_leave(%L,%L,%L,%L)',pg_temp.org(),request,status,note)) $$;
create function pg_temp.me(n integer) returns jsonb language sql as $$ select pg_temp.call(n,format('public.erp_ess_me(%L)',pg_temp.org())) $$;
create function pg_temp.request(n integer,day date) returns uuid language sql as $$
  select id from public.hr_leave_requests where org_id=pg_temp.org() and employee_id=pg_temp.u(n) and leave_date=day order by status='pending' desc,id limit 1 $$;
-- "type left/of" for this year, as one person sees it.
create function pg_temp.days(n integer) returns text language sql as $$
  select string_agg((b->>'leave_type')||' '||(b->>'remaining_days')::numeric::real||'/'||(b->>'entitled_days')::numeric::real,' ' order by i)
  from jsonb_array_elements(pg_temp.me(n)->'leave_balances') with ordinality x(b,i) where (b->>'year')::integer=pg_temp.yr() $$;
create function pg_temp.listed(n integer,y integer default pg_temp.yr()) returns text language sql as $$
  select string_agg((p->>'name')||'='||coalesce(p->>'quota_days','-')||case when (p->>'own')::boolean then '*' else '' end,' ' order by i)
  from jsonb_array_elements(pg_temp.call(n,format('public.hr_leave_quotas(%L,%s)',pg_temp.org(),y))->'people') with ordinality x(p,i) $$;
create function pg_temp.d(m integer,dd integer) returns date language sql as $$ select make_date(pg_temp.yr(),m,dd) $$;

-- 1 owner, 2 admin, 3 HR for BKK, 4 and 5 heads, 6-8 staff at BKK, 9 new at BKK since July, 10 staff at HKT, 11 no employee record,
-- 12 may approve expenses but not leave, 20 another workspace with one owner.
insert into auth.users(id,email) select pg_temp.u(n),'quota'||n||'@synthetic.invalid' from generate_series(1,21) n;
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic quotas','synthetic-quotas'),(pg_temp.u(901),'Synthetic one admin','synthetic-quotas-one');
insert into public.org_branches(org_id,branch_code,name,address,active) values(pg_temp.org(),'00001','BKK','-',true),(pg_temp.org(),'00002','HKT','-',true);
insert into public.org_sites(org_id,site_code,name) values(pg_temp.org(),'00001','BKK'),(pg_temp.org(),'00002','HKT') on conflict do nothing;
insert into public.memberships(org_id,user_id,role)
  select pg_temp.org(),pg_temp.u(n),(case n when 1 then 'owner' when 2 then 'admin' else 'member' end)::public.role_enum from generate_series(1,12) n
  union all select pg_temp.u(901),pg_temp.u(n),(case n when 20 then 'owner' else 'member' end)::public.role_enum from generate_series(20,21) n;
insert into public.profiles(id,full_name) select pg_temp.u(n),'P'||lpad(n::text,2,'0') from generate_series(1,21) n on conflict(id) do update set full_name=excluded.full_name;
insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,hire_date,home_branch)
  select pg_temp.u(100+n),pg_temp.org(),pg_temp.u(n),'A'||n,'E'||n,case when n=9 then pg_temp.d(7,1) else '2020-01-01' end,case when n=10 then '00002' else '00001' end
  from unnest(array[3,4,5,6,7,8,9,10]) n;
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(3),'hr');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(2))::text,true);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes,requested_by) values(pg_temp.org(),pg_temp.u(3),'hr','{00001}','{}',pg_temp.u(2));
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(1))::text,true);
update public.staff_role_bindings set active=true,approved_by=pg_temp.u(1) where org_id=pg_temp.org();
select is(string_agg(pg_temp.approver(n,case when n in (3,4) then 5 else 4 end),' '),'ok ok ok ok ok ok ok','approvers are set') from unnest(array[3,4,5,6,7,9,10]) n;

-- ── The dead end, and HR opening it ─────────────────────────────────────────
select is(pg_temp.ask(6,pg_temp.d(12,1)),'OBL03 No leave allowance set for this year','without a quota nobody can ask');
select is(pg_temp.days(6),null,'and no days are shown');
select is(pg_temp.me(6)->'approver','{"assigned": true, "name": "P04"}','though the approver is');
select is(pg_temp.me(8)->'approver','{"assigned": false, "name": null}','or that one is missing');
select is(pg_temp.quota(3,6,10),'ok','HR sets a quota');
select is(pg_temp.days(6),'annual 10/10','and the person sees it');
select is(pg_temp.ask(6,pg_temp.d(12,1),2),'ok','and can ask');
select is(pg_temp.days(6),'annual 8/10','a waiting request already counts');

-- ── Who may set it, and whom ────────────────────────────────────────────────
select is(pg_temp.quota(6,7,10),'P0001 HR administrator access required','staff may not');
select is(pg_temp.quota(20,7,10),'P0001 HR administrator access required','nor another workspace');
select is(pg_temp.quota(3,10,10),'P0001 HR administrator access required','HR of one branch does not set it for another');
select is((select count(*) from public.hr_leave_allowances where org_id=pg_temp.org() and year=pg_temp.yr()+1),0::bigint,'a refusal writes nothing');
select is(pg_temp.quota(3,10,10,pg_temp.yr()+1),'P0001 HR administrator access required','for next year neither');
select is((select count(*) from public.hr_leave_allowances where org_id=pg_temp.org() and year=pg_temp.yr()+1),0::bigint,'and that writes nothing too');
select is(pg_temp.quota(2,10,10),'ok','an admin does');
select is(pg_temp.quota(3,3,30),'P0001 Ask another administrator to set your own leave days','HR does not set its own');
select is(pg_temp.approver(2,1),'ok','the admin has an approver');
select is(pg_temp.quota(2,2,30),'P0001 Ask another administrator to set your own leave days','nor an admin while there is another');
select is(pg_temp.try(2,format('public.hr_set_leave_allowance(%L,%L,%s,%L,30)',pg_temp.org(),pg_temp.u(2),pg_temp.yr(),pg_temp.u(1))),'P0001 Ask another administrator to set your own leave days','by neither function');
select is(pg_temp.quota(1,2,12),'ok','the other one does');
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days,approver_only) values(pg_temp.u(901),pg_temp.u(20),pg_temp.yr(),pg_temp.u(21),0,true);
select is(pg_temp.try(20,format('public.hr_set_leave_quota(%L,%L,%s,9)',pg_temp.u(901),pg_temp.u(20),pg_temp.yr())),'ok','the only administrator sets their own');
select is((select (meta->>'own')::boolean from public.audit_log where org_id=pg_temp.u(901) and entity='hr_leave_allowance'),true,'and the record says so');
select is(pg_temp.quota(3,8,10),'P0001 Set an approver first','a person without an approver gets one first');
select is(pg_temp.quota(3,7,367),'P0001 Invalid leave quota','not more days than a year has');
select is(pg_temp.quota(3,7,-1),'P0001 Invalid leave quota','nor fewer than none');
select is(pg_temp.quota(3,7,null),'P0001 Invalid leave quota','nor an empty number');
select is(pg_temp.quota(3,7,10,pg_temp.yr()-1),'P0001 Invalid leave quota','a closed year stays');
select is(pg_temp.quota(3,7,10,pg_temp.yr()+2),'P0001 Invalid leave quota','and only next year can be prepared');

-- ── Changes ─────────────────────────────────────────────────────────────────
select is(pg_temp.quota(3,6,1),'P0001 Quota cannot be below reserved days','not below what is used or waiting');
select is(pg_temp.days(6),'annual 8/10','and the old number stays');
select is(pg_temp.quota(3,6,2),'ok','exactly what is used is allowed');
select is(pg_temp.quota(3,6,12),'ok','more as well');
select is(pg_temp.quota(3,6,12),'ok','the same number again');
select is((select string_agg(coalesce(meta->>'previous_quota_days','-')||'>'||(meta->>'quota_days'),' ' order by (meta->>'quota_days')::integer) from public.audit_log
  where org_id=pg_temp.org() and entity='hr_leave_allowance' and entity_id=pg_temp.u(6) and actor_id=pg_temp.u(3) and created_at is not null and meta ? 'quota_days'),'10>2 ->10 2>12',
  'each change is recorded with who, when, before and after, and no change is not');

-- ── The list, and next year ─────────────────────────────────────────────────
select is(pg_temp.listed(3),'P03=-* P04=- P05=- P07=- P08=- P09=- P06=12','HR sees its branch, people without a quota first, and which one is itself');
select is(pg_temp.listed(1),'P01=-* P03=- P04=- P05=- P07=- P08=- P09=- P11=- P12=- P02=12 P06=12 P10=10','the owner sees everyone');
select matches(pg_temp.try(6,format('public.hr_leave_quotas(%L,%s)',pg_temp.org(),pg_temp.yr())),'^42501','staff cannot read it');
select matches(pg_temp.try(20,format('public.hr_leave_quotas(%L,%s)',pg_temp.org(),pg_temp.yr())),'^42501','nor another workspace');
select is((select p-'id' from jsonb_array_elements(pg_temp.call(3,format('public.hr_leave_quotas(%L,%s)',pg_temp.org(),pg_temp.yr()+1))->'people') p where p->>'name'='P06'),
  '{"name":"P06","branch":"BKK","approver":true,"quota_days":null,"used_days":0,"extra_days":0,"previous_days":12,"own":false}','next year starts empty and shows this year''s number');
select is(pg_temp.call(3,format('public.hr_leave_quotas(%L,%s)',pg_temp.org(),pg_temp.yr()))->'years',
  jsonb_build_array(jsonb_build_object('year',pg_temp.yr(),'missing',6),jsonb_build_object('year',pg_temp.yr()+1,'missing',7)),'both years say how many are missing');
select is(pg_temp.quota(3,6,12,pg_temp.yr()+1),'ok','HR confirms next year');
select is((select right(manager_id::text,2) from public.hr_leave_allowances where org_id=pg_temp.org() and employee_id=pg_temp.u(6) and year=pg_temp.yr()+1),'04','with the approver of this year');
select is(pg_temp.ask(6,make_date(pg_temp.yr()+1,1,5)),'ok','and leave in January can be asked for now');

-- ── Other kinds of leave ────────────────────────────────────────────────────
create function pg_temp.kind(n integer,name text,days integer) returns text language sql as $$
  select pg_temp.try(n,format('public.hr_set_leave_type(%L,%L,%L)',pg_temp.org(),name,days)) $$;
create function pg_temp.kind_id(name text) returns uuid language sql as $$ select id from public.hr_leave_types t where t.org_id=pg_temp.org() and t.name=kind_id.name $$;
create function pg_temp.ask_kind(n integer,day date,days integer,name text) returns text language sql as $$
  select pg_temp.try(n,format('public.erp_ess_submit(%L,''leave'',%L,%s,0,0,null,%L)',pg_temp.org(),day,days,pg_temp.kind_id(name))) $$;
select is(pg_temp.kind(3,'ลาป่วย',30),'P0001 HR administrator access required','a kind of leave is for the whole workspace, so branch HR does not set it');
select is(pg_temp.kind(2,' ลาป่วย ',30),'ok','an admin does');
select is(pg_temp.kind(2,'ลาพักร้อน',5),'P0001 Invalid leave type','annual leave is set for each person');
select is(pg_temp.kind(2,'ลากิจ',null),'P0001 Leave type unavailable','only a kind that exists can be closed');
select is(pg_temp.me(7)->'leave_types',jsonb_build_array(jsonb_build_object('id',pg_temp.kind_id('ลาป่วย'),'name','ลาป่วย','own_days',true)),'staff can choose it');
select is(pg_temp.ask_kind(7,pg_temp.d(11,2),3,'ลาป่วย'),'ok','sick leave needs no annual quota');
select is(pg_temp.days(7),'ลาป่วย 27/30','and has days of its own');
select is(pg_temp.ask_kind(8,pg_temp.d(11,2),1,'ลาป่วย'),'OBL03 No leave allowance set for this year','but it needs someone who decides it');
select is(pg_temp.kind(2,'ลาป่วย',2),'P0001 Quota cannot be below reserved days','not below what somebody used');
select is(pg_temp.kind(2,'ลาป่วย',40),'ok','more is fine');
select is((select count(*) from public.hr_leave_types where org_id=pg_temp.org()),1::bigint,'the same name is the same kind');
select is(pg_temp.kind(2,'ลาป่วย',null),'ok','it can be closed');
select is(pg_temp.ask_kind(7,pg_temp.d(11,9),1,'ลาป่วย'),'P0001 Leave type unavailable','and then not asked for');
select is(pg_temp.kind(2,'ลาป่วย',30),'ok','and opened again');
select is((select count(*) from public.audit_log where org_id=pg_temp.org() and entity='hr_leave_type' and actor_id=pg_temp.u(2)),4::bigint,'each change is recorded');

-- ── Half days, and someone who started in July ──────────────────────────────
select is(pg_temp.ask(6,pg_temp.d(12,8),1,null,true),'ok','half a day');
select is(pg_temp.days(6),'annual 9.5/12 ลาป่วย 30/30','counts as half');
select matches(pg_temp.ask(6,pg_temp.d(12,9),2,null,true),'Invalid leave request','two half days are not one request');
select is(pg_temp.quota(3,9,5),'ok','HR decides the days of someone new');
select is(pg_temp.ask(9,pg_temp.d(6,30)),'P0001 Leave dates are outside the employment period','who cannot take leave before starting');
select is(pg_temp.ask(9,pg_temp.d(7,1),6),'P0001 No leave quota remaining','nor more than that');
select is(pg_temp.ask(9,pg_temp.d(7,1),5),'ok','but all of it');

-- ── Deciding and cancelling ─────────────────────────────────────────────────
select is((select string_agg((r->>'name')||' '||(r->>'kind')||' '||coalesce(r->>'leave_type','-')||' '||(r->>'days')::numeric::real||' '||(r->>'date')||'/'||(r->>'end_date'),', ' order by r->>'name',r->>'date')
    from jsonb_array_elements(pg_temp.me(4)->'decisions') r where (r->>'date')::date<make_date(pg_temp.yr()+1,1,1)),
  format('P06 leave - 2 %s-12-01/%1$s-12-02, P06 leave - 0.5 %1$s-12-08/%1$s-12-08, P07 leave ลาป่วย 3 %1$s-11-02/%1$s-11-04, P09 leave - 5 %1$s-07-01/%1$s-07-05',pg_temp.yr()),'the approver sees what waits');
select is(pg_temp.me(5)->'decisions','[]','another head sees nothing');
select is(pg_temp.me(6)->'decisions','[]','nor does the person who asked');
select is(pg_temp.decide(5,pg_temp.request(6,pg_temp.d(12,1)),'approved'),'P0001 Only the assigned manager may decide leave','or decides it');
select is(pg_temp.decide(4,pg_temp.request(6,pg_temp.d(12,1)),'approved'),'ok','the approver approves');
select is(pg_temp.days(6),'annual 9.5/12 ลาป่วย 30/30','which uses no more days');
select is(pg_temp.decide(4,pg_temp.request(6,pg_temp.d(12,8)),'rejected',' '),'P0001 Rejection note required, at most 1000 characters','a refusal needs a reason');
select is(pg_temp.decide(4,pg_temp.request(6,pg_temp.d(12,8)),'rejected','Too few nurses that day'),'ok','with one it is refused');
select is(pg_temp.days(6),'annual 10/12 ลาป่วย 30/30','and the days come back');
select is((select r->>'note' from jsonb_array_elements(pg_temp.me(6)->'requests') r where r->>'date'=pg_temp.d(12,8)::text),'Too few nurses that day','the person reads why');
select is(pg_temp.ask(6,pg_temp.d(12,8)),'ok','and may ask again for the same day');
select is(pg_temp.decide(7,pg_temp.request(6,pg_temp.d(12,8)),'cancelled'),'P0001 Only the employee may cancel leave','nobody else cancels it');
select is(pg_temp.decide(6,pg_temp.request(6,pg_temp.d(12,8)),'cancelled'),'ok','the person does');
select is(pg_temp.days(6),'annual 10/12 ลาป่วย 30/30','and the days come back');
select is(pg_temp.decide(4,pg_temp.request(6,pg_temp.d(12,8)),'approved'),'P0001 Only pending leave may change','a cancelled request is closed');
select is((select string_agg(distinct link,' ') from public.notifications where org_id=pg_temp.org() and event in ('hr_approval_requested','hr_request_changed')),'/self-service','the alerts open the page where it is decided');
select is((select i->>'link' from jsonb_array_elements(pg_temp.call(4,format('public.ai_inbox(%L,false)',pg_temp.org()))) i where i->>'event'='hr_approval_requested' limit 1),'/self-service','from the inbox too');

-- Overtime waits in the same list.
insert into public.hr_overtime_windows(org_id,id,name,starts_on,ends_on,max_minutes) values(pg_temp.org(),pg_temp.u(70),'Synthetic window',pg_temp.d(1,1),pg_temp.d(12,31),240);
select is(pg_temp.try(6,format('public.erp_ess_submit(%L,''ot'',%L,0,60,0,null)',pg_temp.org(),pg_temp.d(10,1))),'ok','overtime is asked for');
select is((select (r->>'name')||' '||(r->>'date')||' '||(r->>'minutes') from jsonb_array_elements(pg_temp.me(4)->'decisions') r where r->>'kind'='ot'),'P06 '||pg_temp.d(10,1)||' 60','the approver sees it');
select is(pg_temp.try(4,format('public.hr_transition_request(%L,''overtime'',%L,''approved'')',pg_temp.org(),(select id from public.hr_overtime_requests where org_id=pg_temp.org()))),'ok','and decides it');
select ok(not exists(select 1 from jsonb_array_elements(pg_temp.me(4)->'decisions') r where r->>'kind'='ot'),'then it is gone');

-- Whoever is offered as an approver can decide leave as well as expenses.
insert into public.roles(key,org_id,name_th,name_en,base_role,position) values('custom_b52200000001',pg_temp.org(),'อนุมัติเบิก','Expenses only','member',900);
insert into public.role_permissions(role_key,permission_key) select 'custom_b52200000001',k from unnest(array['expenses:access','expenses:approve']) k;
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(12);
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(12),'custom_b52200000001');
select is(pg_temp.approver(7,12),'P0001 Choose someone who can approve expenses','a person who could not decide leave is not made an approver');

-- Approval can be withdrawn while the employee's requests still wait.
savepoint pending;
create function pg_temp.leave_at(n integer,d integer) returns text language sql as $$
  select pg_temp.try(6,format('public.hr_submit_leave(%L,%L,%L,''Synthetic'')',pg_temp.org(),pg_temp.u(n),pg_temp.d(10,d))) $$;
create function pg_temp.ot_at(n integer,d integer) returns text language sql as $$
  select pg_temp.try(6,format('public.hr_submit_overtime(%L,%L,%L,%L,60,''Synthetic'')',pg_temp.org(),pg_temp.u(n),pg_temp.u(70),pg_temp.d(10,d))) $$;
create function pg_temp.decide_ot(n integer,s text) returns text language sql as $$
  select pg_temp.try(n,format('public.hr_transition_request(%L,''overtime'',%L,%L,''Synthetic'')',pg_temp.org(),pg_temp.u(72),s)) $$;
select is(pg_temp.leave_at(71,2),'ok','leave filed before a role change');
select is(pg_temp.ot_at(72,3),'ok','overtime filed before a role change');
insert into public.role_permissions(role_key,permission_key) values('custom_b52200000001','leave:access');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(4),'custom_b52200000001');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(2))::text,true);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes) values(pg_temp.org(),pg_temp.u(4),'member','{00001}');
select is(pg_temp.me(4)->'decisions','[]','access alone shows neither leave nor overtime from reports');
select is(pg_temp.decide(4,pg_temp.u(71),'approved'),'P0001 Only the assigned manager may decide leave','inactive approval cannot decide pending leave');
select is(pg_temp.decide_ot(4,'rejected'),'P0001 Only the assigned manager may decide the request','inactive approval cannot return pending overtime');
select is(pg_temp.leave_at(71,2),'ok','an identical leave retry still returns the old request');
select is(pg_temp.ot_at(72,3),'ok','an identical overtime retry still returns the old request');
select is(pg_temp.leave_at(73,4),'OBL02 No approver assigned for leave or overtime','direct leave checks the current assignment');
select is(pg_temp.ot_at(74,5),'OBL02 No approver assigned for leave or overtime','direct overtime checks the current assignment');
select is(pg_temp.ask(6,pg_temp.d(10,6)),'OBL02 No approver assigned for leave or overtime','self-service leave also refuses new requests');
select is(pg_temp.try(6,format('public.erp_ess_submit(%L,''ot'',%L,0,60,0,null)',pg_temp.org(),pg_temp.d(10,7))),
  'OBL02 No approver assigned for leave or overtime','self-service overtime also refuses new requests');
savepoint cancellation;
select is(pg_temp.decide(6,pg_temp.u(71),'cancelled'),'ok','the employee can still cancel leave');
select is(pg_temp.decide_ot(6,'cancelled'),'ok','the employee can still cancel overtime');
rollback to cancellation;
select is(pg_temp.approver(6,5),'ok','HR can redirect existing requests to another manager');
select is(pg_temp.decide(5,pg_temp.u(71),'approved'),'ok','a valid member approves the original leave');
select is(pg_temp.decide_ot(5,'approved'),'ok','a valid member approves the original overtime');
rollback to pending;

select is((select string_agg(p.proname,' ' order by p.proname) from pg_proc p where p.proname in ('hr_leave_quotas','hr_set_leave_quota','hr_set_leave_type','hr_sole_admin','hr_waiting_for','erp_ess_submit')
  and (has_function_privilege('anon',p.oid,'execute') or has_function_privilege('service_role',p.oid,'execute')
    or (p.pronamespace='private'::regnamespace and has_function_privilege('authenticated',p.oid,'execute')))),null,'nothing is callable without signing in');
select is((select count(*) from pg_proc where proname='erp_ess_submit'),1::bigint,'and there is one way to ask');
select * from finish();
rollback;
