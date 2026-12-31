-- Who approves for whom (20261231100519_staff_approvers.sql). Synthetic people only; calls are made as the app makes them.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$ select ('b5190000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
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
create function pg_temp.assign(n integer,employee integer,approver integer) returns text language sql as $$
  select pg_temp.try(n,format('public.hr_set_leave_allowance(%L,%L,%s,%L,null)',pg_temp.org(),pg_temp.u(employee),pg_temp.yr(),pg_temp.u(approver))) $$;
create function pg_temp.claim(n integer,amount bigint default 12300) returns uuid language plpgsql as $$
declare id uuid:=gen_random_uuid();
begin
  return (pg_temp.call(n,format('select claim_id from public.capture_expense_claim(%L,%L,%L,current_date,%L,%L,%s)',pg_temp.org(),id,'Taxi','other','Taxi',amount))#>>'{}')::uuid;
end $$;
create function pg_temp.send(n integer,claim uuid) returns text language sql as $$
  select pg_temp.try(n,format('public.transition_expense_claim(%L,%L,%L)',pg_temp.org(),claim,'submitted')) $$;
create function pg_temp.decide(n integer,claim uuid) returns text language sql as $$
  select pg_temp.try(n,format('public.transition_expense_claim(%L,%L,%L)',pg_temp.org(),claim,'approved')) $$;
create function pg_temp.ess(n integer,kind text,day date,days integer,minutes integer,amount bigint) returns text language sql as $$
  select pg_temp.try(n,format('public.erp_ess_submit(%L,%L,%L,%s,%s,%s,null)',pg_temp.org(),kind,day,days,minutes,amount)) $$;
create function pg_temp.balances(n integer) returns jsonb language sql as $$ select pg_temp.call(n,format('public.erp_ess_me(%L)',pg_temp.org()))->'leave_balances' $$;
-- The list as one person sees it: "person>approver", people without one first.
create function pg_temp.listed(n integer) returns text language sql as $$
  select string_agg((p->>'name')||'>'||coalesce(p->>'approver_name','-'),' ' order by i)
  from jsonb_array_elements(pg_temp.call(n,format('public.hr_approvers(%L)',pg_temp.org()))->'people') with ordinality x(p,i) $$;
create function pg_temp.row_of(employee integer,y integer) returns text language sql as $$
  select right(manager_id::text,2)||'/'||quota_days||case when approver_only then '/approver only' else '' end
  from public.hr_leave_allowances where org_id=pg_temp.org() and employee_id=pg_temp.u(employee) and year=y $$;

-- 1 owner, 2 admin, 3 HR for BKK, 4 heads, 5 another head, 6-9 staff at BKK, 10 staff at HKT, 11 no employee record, 12 plain accountant,
-- 13 left, 20 another workspace.
insert into auth.users(id,email) select pg_temp.u(n),'approver'||n||'@synthetic.invalid' from generate_series(1,20) n;
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic approvers','synthetic-approvers'),(pg_temp.u(901),'Synthetic other','synthetic-approvers-other');
insert into public.org_branches(org_id,branch_code,name,address,active) values(pg_temp.org(),'00001','BKK','-',true),(pg_temp.org(),'00002','HKT','-',true);
insert into public.org_sites(org_id,site_code,name) values(pg_temp.org(),'00001','BKK'),(pg_temp.org(),'00002','HKT') on conflict do nothing;
insert into public.memberships(org_id,user_id,role)
  select pg_temp.org(),pg_temp.u(n),(case n when 1 then 'owner' when 2 then 'admin' when 12 then 'accountant' else 'member' end)::public.role_enum from generate_series(1,13) n
  union all select pg_temp.u(901),pg_temp.u(20),'owner';
insert into public.profiles(id,full_name) select pg_temp.u(n),'P'||lpad(n::text,2,'0') from generate_series(1,20) n on conflict(id) do update set full_name=excluded.full_name;
insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,hire_date,home_branch)
  select pg_temp.u(100+n),pg_temp.org(),pg_temp.u(n),'A'||n,'E'||n,'2020-01-01',case when n=10 then '00002' else '00001' end from generate_series(1,10) n;
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(3),'hr');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(2))::text,true);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes,requested_by) values(pg_temp.org(),pg_temp.u(3),'hr','{00001}','{}',pg_temp.u(2));
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(1))::text,true);
update public.staff_role_bindings set active=true,approved_by=pg_temp.u(1) where org_id=pg_temp.org();
update public.memberships set deactivated_at=now() where org_id=pg_temp.org() and user_id=pg_temp.u(13);

-- ── The dead end, and HR opening it ─────────────────────────────────────────
create temporary table made(k text primary key,id uuid);
insert into made values('a',pg_temp.claim(6));
select is(pg_temp.send(6,(select id from made where k='a')),'P0001 Ask an administrator to assign your manager for this year','without an approver a claim cannot be sent');
select is(pg_temp.assign(3,6,4),'ok','HR sets an approver without a leave quota');
select is(pg_temp.row_of(6,pg_temp.yr()),'04/0/approver only','and the row says that no quota was set');
select is(pg_temp.send(6,(select id from made where k='a')),'ok','the claim can now be sent');
select is((select only_user from public.work_items i join public.workflow_cases c on c.id=i.case_id where c.subject_id=(select id from made where k='a')),pg_temp.u(4),'to the approver''s work list');
select is(pg_temp.decide(5,(select id from made where k='a')),'P0001 Expense claim unavailable','nobody else decides it');
select is(pg_temp.assign(3,6,5),'ok','the approver changes while the claim waits');
select is(public.fire_late_work() is not null,true,'the poller runs');
select is((select only_user from public.work_items i join public.workflow_cases c on c.id=i.case_id where c.subject_id=(select id from made where k='a')),pg_temp.u(5),'the work follows the new approver');
select is(pg_temp.decide(4,(select id from made where k='a')),'P0001 Expense claim unavailable','the old approver no longer decides it');
select is(pg_temp.decide(5,(select id from made where k='a')),'ok','the new one does');
select is((select string_agg((meta->>'previous')||'>'||(meta->>'approver'),' ' order by created_at,id) from public.audit_log where org_id=pg_temp.org() and entity='hr_leave_allowance' and entity_id=pg_temp.u(6) and actor_id=pg_temp.u(3)
    and meta->>'previous' is not null),pg_temp.u(4)||'>'||pg_temp.u(5),'the change is audited with both names');
select is((select count(*) from public.audit_log where org_id=pg_temp.org() and entity='hr_leave_allowance' and entity_id=pg_temp.u(6)),2::bigint,'every assignment is audited');

-- ── Who may set it, and whom ────────────────────────────────────────────────
select is(pg_temp.assign(1,7,4),'ok','the owner may');
select is(pg_temp.assign(2,8,4),'ok','an admin may');
select is(pg_temp.assign(6,7,4),'P0001 HR administrator access required','staff may not');
select is(pg_temp.assign(12,7,4),'P0001 HR administrator access required','an accountant who only reads HR may not');
select is(pg_temp.assign(20,7,4),'P0001 HR administrator access required','nor may another workspace');
select is(pg_temp.assign(3,10,4),'P0001 HR administrator access required','HR of one branch does not set it for another');
select is(pg_temp.assign(3,11,4),'P0001 HR administrator access required','nor for a person without an employee record');
select is(pg_temp.assign(2,11,4),'ok','an admin does');
select is(pg_temp.assign(2,20,4),'P0001 HR administrator access required','but not for a person of another workspace');
select matches(pg_temp.assign(2,7,7),'^23514','nobody approves for themselves');
select is(pg_temp.assign(2,7,13),'P0001 Choose an active leave manager','the approver has not left');
select is(pg_temp.assign(2,7,20),'P0001 Choose someone who can approve expenses','the approver is a member');
select is(pg_temp.assign(2,7,12),'P0001 Choose someone who can approve expenses','and may approve expenses');
select is(pg_temp.try(3,format('public.hr_set_leave_allowance(%L,%L,%s,%L,5)',pg_temp.org(),pg_temp.u(10),pg_temp.yr(),pg_temp.u(4))),'P0001 HR administrator access required','nor does it set a quota there');

-- A valid approver can leave or lose approval rights during the assignment year.
savepoint lost_approver;
create function pg_temp.assigned(n integer) returns text language sql as $$
  select pg_temp.call(n,format('public.my_expense_approver(%L)',pg_temp.org()))->>'assigned' $$;
create function pg_temp.me_assigned(n integer) returns text language sql as $$
  select pg_temp.call(n,format('public.erp_ess_me(%L)',pg_temp.org()))#>>'{approver,assigned}' $$;
insert into made values('direct',pg_temp.claim(7,1200)),('ocr',pg_temp.claim(7,1300)),('before',pg_temp.claim(7,1400));
insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by)
  select a,pg_temp.org(),'expense_claim',id,pg_temp.org()||'/expense_claim/'||id||'/'||a,'Synthetic.png',15,'image/png',pg_temp.u(7)
  from made cross join unnest(array[pg_temp.u(501),pg_temp.u(502)]) a where k='ocr';
insert into public.ocr_documents(id,org_id,record_type,record_id,attachment_id,raster_attachment_id,page,total_pages,
  source_sha256,raster_sha256,original_fields,confirmed_fields,field_meta,model,warnings,created_by,review_key)
  select pg_temp.u(503),pg_temp.org(),'expense_claim',id,pg_temp.u(501),pg_temp.u(502),1,1,
    repeat('a',64),repeat('b',64),'{}','{}','{}','synthetic','[]',pg_temp.u(7),gen_random_uuid() from made where k='ocr';
select is(pg_temp.send(7,(select id from made where k='before')),'ok','submit while the assigned manager can decide');
savepoint inactive;
update public.memberships set deactivated_at=now() where org_id=pg_temp.org() and user_id=pg_temp.u(4);
select is(pg_temp.assigned(7),'false','the expense page hides a deactivated manager');
select is(pg_temp.me_assigned(7),'false','self-service hides a deactivated manager');
select is(pg_temp.send(7,(select id from made where k='direct')),'P0001 Ask an administrator to assign your manager for this year','the expense submit command rejects a deactivated manager');
select is(pg_temp.ess(7,'expense',current_date,0,0,1500),'OBL02 No approver assigned for expenses','manual self-service also rejects a deactivated manager');
select is(pg_temp.try(7,format('public.erp_ess_submit(%L,''expense'',current_date,0,0,1300,%L)',pg_temp.org(),pg_temp.u(503))),
  'OBL02 No approver assigned for expenses','linked OCR also rejects a deactivated manager');
select is((select count(*) from public.expense_claims where employee=pg_temp.u(7) and status='submitted'),1::bigint,'no silent submission through any route');
rollback to inactive;
savepoint binding;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(2))::text,true);
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(4),'hr');
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes)
  values(pg_temp.org(),pg_temp.u(4),'hr','{00001}');
select ok(private.hr_can_approve(pg_temp.org(),pg_temp.u(4)),'the unbound member role still qualifies when HR is inactive');
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes)
  values(pg_temp.org(),pg_temp.u(4),'member','{00001}');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(1))::text,true);
update public.staff_role_bindings set active=true,approved_by=pg_temp.u(1)
  where org_id=pg_temp.org() and user_id=pg_temp.u(4) and role_key='member';
select ok(private.hr_can_approve(pg_temp.org(),pg_temp.u(4)),'active member still qualifies with a separate inactive role');
savepoint active_member;
select is(pg_temp.decide(4,(select id from made where k='before')),'ok','the remaining active member role can approve an existing submission');
rollback to active_member;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(2))::text,true);
update public.staff_role_bindings set active=false,approved_by=null
  where org_id=pg_temp.org() and user_id=pg_temp.u(4) and role_key='member';
select is(pg_temp.assigned(7)||pg_temp.me_assigned(7),'falsefalse','neither statement offers a manager with only inactive bindings');
select is(pg_temp.ess(7,'expense',current_date,0,0,1500),'OBL02 No approver assigned for expenses','inactive bindings cannot receive a new request');
select is(pg_temp.decide(4,(select id from made where k='before')),'P0001 Only the assigned manager may decide expense claims','a binding disabled after submission no longer permits approval');
select is((select status::text from public.expense_claims where id=(select id from made where k='before')),'submitted','the request remains pending for a replacement');
select is(pg_temp.assign(2,7,4),'P0001 Choose someone who can approve expenses','HR cannot assign an inactive role');
rollback to binding;
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(4);
insert into public.roles(key,org_id,base_role,position,name_en,name_th) values('custom_b51900000001',pg_temp.org(),'member',99,'View expense','ดูใบเบิก');
insert into public.role_permissions(role_key,permission_key) values('custom_b51900000001','expenses:access');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(4),'custom_b51900000001');
select is(pg_temp.decide(4,(select id from made where k='before')),'P0001 Only the assigned manager may decide expense claims','access without approval no longer permits a decision');
select is(pg_temp.try(4,format('public.transition_expense_claim(%L,%L,''rejected'',''edit'')',pg_temp.org(),(select id from made where k='before'))),
  'P0001 Only the assigned manager may decide expense claims','access alone cannot return a claim either');
savepoint expenses_only;
insert into public.role_permissions(role_key,permission_key) values('custom_b51900000001','expenses:approve');
select is(pg_temp.decide(4,(select id from made where k='before')),'ok','an existing expense decision does not require leave rights');
select is(pg_temp.assigned(7)||pg_temp.me_assigned(7),'truefalse','an existing expense-only approver is not advertised for leave');
select is(pg_temp.send(7,(select id from made where k='direct')),'ok','an existing expense-only assignment still receives new claims');
select is(pg_temp.ess(7,'expense',current_date,0,0,1500),'ok','the same assignment still receives self-service expenses');
select is(pg_temp.assign(2,7,4),'P0001 Choose someone who can approve expenses','HR cannot make a new joint assignment with just expense approval');
update public.hr_leave_allowances set year=pg_temp.yr()-1 where org_id=pg_temp.org() and employee_id=pg_temp.u(8) and year=pg_temp.yr();
select is(pg_temp.assigned(8)||pg_temp.me_assigned(8),'truefalse','the earlier manager is available for expenses only');
select is(pg_temp.ess(8,'expense',current_date,0,0,1600),'ok','expense-only approval carries over as in 519');
select is(pg_temp.row_of(8,pg_temp.yr()),'04/0/approver only','carry-over creates no leave days');
rollback to expenses_only;
select ok(not private.hr_can_approve(pg_temp.org(),pg_temp.u(4)),'the selected manager lost approval rights');
select is(pg_temp.assigned(7),'false','the expense page hides a manager without approval rights');
select is(pg_temp.me_assigned(7),'false','self-service hides a manager without approval rights');
select is(pg_temp.send(7,(select id from made where k='direct')),'P0001 Ask an administrator to assign your manager for this year','the expense submit command rejects a manager without approval rights');
select is(pg_temp.ess(7,'expense',current_date,0,0,1500),'OBL02 No approver assigned for expenses','self-service rejects a manager without approval rights');
select is(pg_temp.try(2,format('public.hr_set_leave_allowance(%L,%L,%s,%L,5)',pg_temp.org(),pg_temp.u(7),pg_temp.yr(),pg_temp.u(4))),
  'P0001 Choose someone who can approve expenses','supplying a quota cannot assign an ineligible manager');
select is(pg_temp.assign(2,7,5),'ok','an eligible replacement can take over');
select is(pg_temp.assigned(7)||pg_temp.me_assigned(7),'truetrue','both views confirm the replacement');
select is(pg_temp.decide(5,(select id from made where k='before')),'ok','the new approver can decide an existing request');
select is(pg_temp.send(7,(select id from made where k='direct')),'ok','the employee can send the retained draft');
rollback to lost_approver;

-- ── The list ────────────────────────────────────────────────────────────────
select is(pg_temp.listed(1),'P01>- P02>- P03>- P04>- P05>- P09>- P10>- P12>- P06>P05 P07>P04 P08>P04 P11>P04','people without an approver come first');
select is(pg_temp.listed(3),'P01>- P02>- P03>- P04>- P05>- P09>- P06>P05 P07>P04 P08>P04','HR sees its branch');
select is((select string_agg(a->>'name',' ' order by a->>'name') from jsonb_array_elements(pg_temp.call(3,format('public.hr_approvers(%L)',pg_temp.org()))->'approvers') a),
  'P01 P02 P03 P04 P05 P06 P07 P08 P09 P10 P11','only active members who may approve are offered');
select is(pg_temp.call(3,format('public.hr_approvers(%L)',pg_temp.org()))-'people'-'approvers','{"every_branch":false,"branches":["BKK"],"elsewhere":[{"name":"P10","branch":"HKT"},{"name":"P11","branch":null},{"name":"P12","branch":null}]}',
  'HR is told which branch was counted, and where the others belong');
select is(pg_temp.call(1,format('public.hr_approvers(%L)',pg_temp.org()))-'people'-'approvers','{"every_branch":true,"branches":["BKK","HKT"],"elsewhere":[]}','the owner counts everyone');
select is((select string_agg(right(s::text,2),' ' order by s) from private.hr_approver_setters(pg_temp.org(),pg_temp.u(6)) s),'03','a person at BKK is told to ask its HR');
select is((select string_agg(right(s::text,2),' ' order by s) from private.hr_approver_setters(pg_temp.org(),pg_temp.u(10)) s),'01 02','a person at HKT, which no HR looks after, the owner or an admin');
select matches(pg_temp.try(6,format('public.hr_approvers(%L)',pg_temp.org())),'^42501','staff cannot read it');
select matches(pg_temp.try(12,format('public.hr_approvers(%L)',pg_temp.org())),'^42501','nor can an accountant');
select matches(pg_temp.try(20,format('public.hr_approvers(%L)',pg_temp.org())),'^42501','nor another workspace');

-- ── Leave reads nothing new from an approver ────────────────────────────────
insert into public.hr_leave_types(org_id,id,name,quota_days) values(pg_temp.org(),pg_temp.u(50),'ลาป่วย',30);
select is(pg_temp.balances(7),pg_temp.balances(9),'balances are those of a person without any row');
select is(pg_temp.balances(7),jsonb_build_array(jsonb_build_object('year',pg_temp.yr(),'leave_type','ลาป่วย','remaining_days',30.0,'entitled_days',30,'annual',false)),'so no annual leave of zero days appears');
select is(pg_temp.ess(7,'leave',make_date(pg_temp.yr(),12,1),1,0,0),'OBL03 No leave allowance set for this year','and leave is refused for the same reason as before');
select is(pg_temp.ess(9,'leave',make_date(pg_temp.yr(),12,1),1,0,0),'OBL03 No leave allowance set for this year','as for a person without any row');
select is(pg_temp.try(2,format('public.hr_leave_policy_command(%L,%L,%L)',pg_temp.org(),'save_leave_policy',
  json_build_object('year',pg_temp.yr(),'exclude_weekends',false,'monthly_half_days',2,'carry_limit_half_days',4))),'ok','a leave policy');
select is(pg_temp.try(2,format('public.hr_leave_policy_command(%L,%L,%L)',pg_temp.org(),'accrue_leave',
  json_build_object('year',pg_temp.yr(),'employee_id',pg_temp.u(7)))),'P0001 Set the annual allowance first','gives no days to a person without a quota');
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) values(pg_temp.org(),pg_temp.u(9),pg_temp.yr(),pg_temp.u(4),7);
select is(pg_temp.assign(3,9,5),'ok','changing an approver');
select is(pg_temp.row_of(9,pg_temp.yr()),'05/7','keeps the quota');
select is(pg_temp.try(1,format('public.hr_set_leave_allowance(%L,%L,%s,%L,6)',pg_temp.org(),pg_temp.u(8),pg_temp.yr(),pg_temp.u(4))),'ok','a quota set later');
select is(pg_temp.row_of(8,pg_temp.yr()),'04/6','makes it a full allowance');

-- ── A new year ──────────────────────────────────────────────────────────────
delete from public.hr_leave_allowances where org_id=pg_temp.org() and employee_id in (pg_temp.u(7),pg_temp.u(8),pg_temp.u(9),pg_temp.u(11));
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) values
  (pg_temp.org(),pg_temp.u(7),pg_temp.yr()-3,pg_temp.u(5),9),(pg_temp.org(),pg_temp.u(7),pg_temp.yr()-2,pg_temp.u(4),9),
  (pg_temp.org(),pg_temp.u(8),pg_temp.yr()-1,pg_temp.u(4),9),(pg_temp.org(),pg_temp.u(9),pg_temp.yr()-1,pg_temp.u(13),9),
  (pg_temp.org(),pg_temp.u(11),pg_temp.yr()-1,pg_temp.u(4),9);
select is(pg_temp.listed(1),'P01>- P02>- P03>- P04>- P05>- P09>- P10>- P12>- P06>P05 P07>P04 P08>P04 P11>P04','the list shows who will be carried over, and not a person who left');
insert into made values('new',pg_temp.claim(7)),('left',pg_temp.claim(9));
select is(pg_temp.send(7,(select id from made where k='new')),'ok','the first claim of the year is sent');
select is(pg_temp.row_of(7,pg_temp.yr()),'04/0/approver only','to the latest earlier approver, with no quota of its own');
select is((select only_user from public.work_items i join public.workflow_cases c on c.id=i.case_id where c.subject_id=(select id from made where k='new')),pg_temp.u(4),'whose work list gets it');
select is(pg_temp.decide(4,(select id from made where k='new')),'ok','and who decides it');
select is((select summary from public.audit_log where org_id=pg_temp.org() and entity='hr_leave_allowance' and entity_id=pg_temp.u(7) and actor_id=pg_temp.u(7)),'Carried the approver over from an earlier year','the carry-over is audited');
select is(pg_temp.send(9,(select id from made where k='left')),'P0001 Ask an administrator to assign your manager for this year','an approver who left is not carried over');
select is(pg_temp.row_of(9,pg_temp.yr()),null,'and nothing is written');
select is(pg_temp.ess(8,'expense',current_date,0,0,5000),'ok','an expense from the self-service page carries it too');
select is(pg_temp.row_of(8,pg_temp.yr()),'04/0/approver only','the same way');
savepoint second_bill;
create temporary table earlier as select id,number from public.expense_claims
  where org_id=pg_temp.org() and employee=pg_temp.u(8) and status='submitted';
select is((select x->>'claim_no' from jsonb_array_elements(pg_temp.call(8,format('public.erp_ess_me(%L)',pg_temp.org()))->'requests') x
  where x->>'id'=(select id::text from earlier)),(select number from earlier),'employees can distinguish each receipt in their own list');
select is(pg_temp.ess(8,'expense',current_date,0,0,5000),'OBE01 Review the matching expense claims','a new form cannot silently repeat a pending receipt');
select is(pg_temp.decide(4,(select id from earlier)),'ok','the first receipt was approved');
select is(pg_temp.ess(8,'expense',current_date,0,0,5000),'OBE01 Review the matching expense claims','an approved receipt still needs review');
create function pg_temp.review(n integer) returns text language sql as $$
  select x->>'reviewed' from jsonb_array_elements(pg_temp.call(n,format('public.erp_ess_me(%L)',pg_temp.org()))->'expense_reviews') x
    where x->>'date'=current_date::text and x->>'amount_satang'='5000' $$;
alter table earlier add column reviewed text;
update earlier set reviewed=pg_temp.review(8);
select matches((select reviewed from earlier),'^[0-9a-f]{64}$','the employee receives one compact acknowledgment for the matching set');
create function pg_temp.separate_expense(n integer,prior text,day date default current_date,seller text default 'City cab',doc text default 'S-112') returns text language sql as $$
  select pg_temp.try(n,format('public.erp_ess_submit(%L,''expense'',%L,0,0,5000,null,p_expense=>%L::jsonb)',pg_temp.org(),day,
    jsonb_build_object('reviewed',prior,'category','Taxi','vendor',seller,'document_no',doc))) $$;
select is(pg_temp.separate_expense(8,repeat('f',64)),'OBE01 Review the matching expense claims','a different receipt cannot acknowledge this one');
select is(pg_temp.separate_expense(8,(select reviewed from earlier)),'ok','a second real receipt on the same day can be submitted after review');
select is((select c.title||' '||r.vendor||' '||r.document_no from public.expense_claims c join public.expense_receipts r on (c.org_id,c.id)=(r.org_id,r.claim_id)
  where c.org_id=pg_temp.org() and c.employee=pg_temp.u(8) and c.status='submitted'),'Taxi City cab S-112','the approver sees identifiers on the first submission');
select is(pg_temp.separate_expense(8,(select reviewed from earlier)),'OBE01 Review the matching expense claims','replaying a stale acknowledgment cannot create another claim');
savepoint identical_bill;
create temporary table numbered as select id from public.expense_claims where org_id=pg_temp.org() and employee=pg_temp.u(8) and status='submitted';
select is(pg_temp.separate_expense(8,pg_temp.review(8)),'OBE02 This receipt has already been submitted','a fresh confirmation cannot repeat a pending receipt');
select is(pg_temp.decide(4,(select id from numbered)),'ok','approve the numbered receipt');
select is(pg_temp.separate_expense(8,pg_temp.review(8)),'OBE02 This receipt has already been submitted','an approved receipt cannot be resubmitted under another number');
select is(pg_temp.try(1,format('public.transition_expense_claim(%L,%L,''paid'')',pg_temp.org(),(select id from numbered))),'ok','pay the numbered receipt');
select is(pg_temp.separate_expense(8,pg_temp.review(8)),'OBE02 This receipt has already been submitted','a paid receipt cannot be repeated either');
select is((select count(*) from public.expense_claims where org_id=pg_temp.org() and employee=pg_temp.u(8)),2::bigint,'no duplicate claim or draft was left behind');
select is(pg_temp.separate_expense(8,null,current_date-1),'ok','the same identifiers on a different day are allowed');
select is(pg_temp.separate_expense(8,pg_temp.review(8),seller=>'รถรับส่งสาธิต'),'ok','another seller can use the same number');
select is(pg_temp.separate_expense(8,pg_temp.review(8),seller=>E'\u00a0รถรับส่งสาธิต\u3000'),'OBE02 This receipt has already been submitted','outer whitespace cannot disguise the same Thai seller');
select is(pg_temp.separate_expense(8,pg_temp.review(8),doc=>'s-112'),'ok','receipt numbers keep their original case');
select is(pg_temp.separate_expense(8,pg_temp.review(8),doc=>E'\t'),'ok','a missing document number allows a separate bill');
select is(pg_temp.separate_expense(8,pg_temp.review(8),doc=>E'\t'),'ok','two blank numbers never prove an exact match');
rollback to identical_bill;
savepoint similar_number;
select is(pg_temp.ess(8,'expense',current_date,0,0,5000),'OBE01 Review the matching expense claims','even a different till must be reviewed');
select is(pg_temp.try(8,format('public.erp_ess_submit(%L,''expense'',current_date,0,0,5000,null,p_expense=>%L::jsonb)',pg_temp.org(),
  jsonb_build_object('reviewed',pg_temp.review(8),'vendor','City CAB','document_no','S112'))),'ok','S-112 and S112 can be different receipts after explicit review');
select is((select string_agg(document_no,',' order by document_no) from public.expense_receipts where org_id=pg_temp.org() and document_key='s112'),
  'S-112,S112','both original identifiers reach the approver');
select is((select string_agg((x->>'vendor')||' '||(x->>'document_no'),',' order by x->>'document_no')
  from jsonb_array_elements(pg_temp.call(8,format('public.erp_ess_me(%L)',pg_temp.org()))->'requests') x where x->>'kind'='expense'),
  'City cab S-112,City CAB S112','the employee can compare the unmodified seller and receipt number before confirming');
select ok(pg_temp.call(7,format('public.erp_ess_me(%L)',pg_temp.org()))::text !~ 'City cab|S-112|S112','a co-worker cannot see either receipt');
rollback to similar_number;
select is(pg_temp.try(1,format('public.transition_expense_claim(%L,%L,''paid'')',pg_temp.org(),(select id from earlier))),'ok','a different person marks the approved expense paid');
select is(pg_temp.ess(8,'expense',current_date,0,0,5000),'OBE01 Review the matching expense claims','a paid claim stays in the review set');
select is(pg_temp.separate_expense(8,(select reviewed from earlier),current_date-1),'OBE01 Review the matching expense claims','a confirmation cannot follow the user to another date');
select is((select count(*)::integer from public.expense_claims where org_id=pg_temp.org() and employee=pg_temp.u(8) and status in ('submitted','approved','paid')),2,'exactly two separate receipts left');
select ok(not exists(select from jsonb_array_elements(pg_temp.call(7,format('public.erp_ess_me(%L)',pg_temp.org()))->'requests') x
  where x->>'claim_no'=(select number from earlier)),'a co-worker cannot see these numbers');
select is(pg_temp.try(4,format('public.transition_expense_claim(%L,%L,%L,%L)',pg_temp.org(),
  (select id from public.expense_claims where org_id=pg_temp.org() and employee=pg_temp.u(8) and status='submitted'),'rejected','Include the original')),'ok','the other receipt can be returned');
select is((select x->>'note' from jsonb_array_elements(pg_temp.call(8,format('public.erp_ess_me(%L)',pg_temp.org()))->'requests') x
  where x->>'kind'='expense' and x->>'status'='REJECTED'),'Include the original','the employee sees why it was returned in their list');
select is(pg_temp.separate_expense(8,(select reviewed from earlier)),'ok','a returned bill does not occupy the next separate submission');
select is(left(pg_temp.try(8,format('public.erp_ess_submit(%L,''leave'',current_date,1,0,0,null,p_expense=>%L::jsonb)',pg_temp.org(),
  jsonb_build_object('category','Taxi'))),5),'23514','a leave request cannot attach manual receipt data');
select is(pg_temp.review(7),null,'a co-worker cannot acknowledge someone else''s matching claims');
select is(pg_temp.ess(7,'expense',current_date,0,0,5000),'ok','another employee has an independent first receipt');
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(7);
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(7),'internal_audit');
select is(pg_temp.ess(7,'expense',current_date,0,0,5000),'OBE01 Review the matching expense claims','an auditor also reviews their own earlier claim');
select matches(pg_temp.separate_expense(7,pg_temp.review(7)),'^42501','an auditor cannot supply manual receipt details');
select is(pg_temp.try(7,format('public.erp_ess_submit(%L,''expense'',current_date,0,0,5000,null,p_expense=>%L::jsonb)',pg_temp.org(),
  jsonb_build_object('reviewed',pg_temp.review(7)))),'ok','an auditor may acknowledge a separate bill of their own');
select ok(not exists(select from private.auditor_own_writes where txid=txid_current()),'no auditor exception survives submission');
rollback to second_bill;

-- A description is not a choice of accounting treatment. Include an English enum value and a Thai label.
savepoint accounting;
select is(pg_temp.try(1,format('public.install_thai_sme_chart(%L)',pg_temp.org())),'ok','install the synthetic chart');
select is(pg_temp.try(1,format('public.set_posting_settings(%L,''open_only'',''manual'',''manual'',''manual'')',pg_temp.org())),'ok','allow posting in this open month');
create function pg_temp.burn() returns bigint language sql as $$
  select (pg_temp.call(1,format('public.assistant_finance_snapshot(%L,current_date::timestamp at time zone ''Asia/Bangkok'')',pg_temp.org()))->>'monthly_burn_satang')::bigint $$;
create temporary table baseline as select pg_temp.burn() as amount;
insert into made select label,(pg_temp.call(8,format('public.erp_ess_submit(%L,''expense'',current_date,0,0,%s,null,p_expense=>%L::jsonb)',
  pg_temp.org(),amount,jsonb_build_object('category',label)))->>'id')::uuid from (values ('inventory',4200),('การตลาด',3500)) v(label,amount);
select is((select count(*) from made m join public.expense_claims c on c.id=m.id join public.expense_lines l on l.claim_id=m.id
  where c.title=m.k and l.description=m.k and l.category='other'),2::bigint,'free text labels reach the approver and both manual lines remain other');
select is(pg_temp.try(4,format('public.transition_expense_claim(%L,%L,''rejected'',''Check the total'')',pg_temp.org(),id)),'ok','return the manual inventory receipt')
  from made where k='inventory';
select is(pg_temp.try(8,format('public.save_expense_receipt(%L,%L,null,null,%L,current_date,5200)',pg_temp.org(),id,k)),'ok','the employee corrects the amount alone')
  from made where k='inventory';
select is((select category::text from public.expense_lines where claim_id=(select id from made where k='inventory')),'other','editing the amount preserves the accounting category');
select is(pg_temp.try(8,format('public.transition_expense_claim(%L,%L,''draft'')',pg_temp.org(),id))||pg_temp.send(8,id),'okok','resubmit the corrected manual receipt')
  from made where k='inventory';
select is(pg_temp.decide(4,id),'ok','approve '||k) from made where k in ('inventory','การตลาด');
select is((select sum(amount_satang) from public.costs where category='other' and expense_claim_id in
  (select id from made where k in ('inventory','การตลาด'))),8700::numeric,'both approved costs remain other');
select is(pg_temp.burn()-(select amount from baseline),8700::bigint,'both expenses count toward the monthly burn');
select is(pg_temp.try(1,format('public.post_purchase_document(%L,''expense_claim'',%L)',pg_temp.org(),id)),'ok','post '||k)
  from made where k in ('inventory','การตลาด');
select is((select sum(l.debit_satang) from public.journal_lines l join public.document_postings d using(org_id,entry_id)
  where l.account_code='6100' and d.doc_id in (select id from made where k in ('inventory','การตลาด'))),8700::numeric,'the expense debit agrees with the snapshot');
rollback to accounting;
select is(pg_temp.ess(11,'leave',make_date(pg_temp.yr(),12,1),1,0,0),'OBL01 Employee record not linked for leave','annual leave in a new year still waits for HR''s quota');
select is(pg_temp.try(11,format('public.hr_submit_leave(%L,%L,%L,%L,null,false,%L)',pg_temp.org(),pg_temp.u(60),make_date(pg_temp.yr(),12,1),'Flu',pg_temp.u(50))),'ok','leave whose type has its own quota goes to the carried approver');
select is(pg_temp.try(4,format('public.hr_transition_leave(%L,%L,%L)',pg_temp.org(),pg_temp.u(60),'approved')),'ok','who decides it');

-- A claim sent last year still waits, and next year's leave already has a row: one change moves them all.
insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days) values(pg_temp.org(),pg_temp.u(8),pg_temp.yr()+1,pg_temp.u(4),9),(pg_temp.org(),pg_temp.u(8),pg_temp.yr()-2,pg_temp.u(4),9);
update public.expense_claims set submitted_at=submitted_at-interval '1 year' where org_id=pg_temp.org() and employee=pg_temp.u(8) and status='submitted';
select is(pg_temp.assign(1,8,5),'ok','the approver changes after New Year');
select is((select string_agg(pg_temp.row_of(8,y),' ' order by y) from generate_series(pg_temp.yr()-2,pg_temp.yr()+1) y),'04/9 05/9 05/0/approver only 05/9','last year''s waiting claim and next year follow; a closed year stays');

select ok(not exists(select from unnest(array['anon','authenticated','service_role']) r
  where has_table_privilege(r,'private.expense_submission_fences','select,insert,update,delete')),'the review lock is private');
select is((select string_agg(p.proname,' ' order by p.proname) from pg_proc p where p.proname in ('hr_approvers','hr_approver_people','hr_can_approve','hr_can_approve_for','hr_carry_approver',
  'ess_manual_claim','ess_expense_reviews','touch_expense_draft')
  and (has_function_privilege('anon',p.oid,'execute') or has_function_privilege('service_role',p.oid,'execute')
    or (p.pronamespace='private'::regnamespace and has_function_privilege('authenticated',p.oid,'execute')))),null,'only the list is callable, and only signed in');
select * from finish();
rollback;
