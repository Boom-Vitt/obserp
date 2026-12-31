-- Own money, own approver, and a person's receipts in their data request (20261231100523_review_gaps.sql, and the own-approver rule in …519 and …522).
-- Synthetic people only; calls are made as the app makes them.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$ select ('b5230000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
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
create function pg_temp.assign(n integer,employee integer,approver integer,o uuid default pg_temp.org(),days integer default null) returns text language sql as $$
  select pg_temp.try(n,format('public.hr_set_leave_allowance(%L,%L,%s,%L,%L)',o,pg_temp.u(employee),pg_temp.yr(),pg_temp.u(approver),days)) $$;

-- 1 owner, 2 admin, 3 and 5 HR for BKK, 4 the approver, 6 and 7 staff, 20 the only administrator of another workspace, 21 staff there.
insert into auth.users(id,email) select pg_temp.u(n),'gaps'||n||'@synthetic.invalid' from generate_series(1,21) n;
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic gaps','synthetic-gaps'),(pg_temp.u(901),'Synthetic one admin','synthetic-gaps-one');
insert into public.org_branches(org_id,branch_code,name,address,active) values(pg_temp.org(),'00001','BKK','-',true);
insert into public.org_sites(org_id,site_code,name) values(pg_temp.org(),'00001','BKK') on conflict do nothing;
insert into public.memberships(org_id,user_id,role)
  select pg_temp.org(),pg_temp.u(n),(case n when 1 then 'owner' when 2 then 'admin' else 'member' end)::public.role_enum from generate_series(1,8) n
  union all select pg_temp.u(901),pg_temp.u(n),(case n when 20 then 'owner' else 'member' end)::public.role_enum from generate_series(20,21) n;
insert into public.profiles(id,full_name) select pg_temp.u(n),'P'||lpad(n::text,2,'0') from generate_series(1,21) n on conflict(id) do update set full_name=excluded.full_name;
insert into public.hr_ssf_employees(id,org_id,member_id,employee_code,full_name,hire_date,home_branch)
  select pg_temp.u(100+n),pg_temp.org(),pg_temp.u(n),'A'||n,'E'||n,'2020-01-01','00001' from unnest('{3,4,5,6,7}'::integer[]) n;
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.org(),pg_temp.u(3),'hr'),(pg_temp.org(),pg_temp.u(5),'hr');
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(2))::text,true);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,department_codes,requested_by)
  select pg_temp.org(),pg_temp.u(n),'hr','{00001}','{}',pg_temp.u(2) from unnest('{3,5}'::integer[]) n;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(1))::text,true);
update public.staff_role_bindings set active=true,approved_by=pg_temp.u(1) where org_id=pg_temp.org();

-- ── Nobody chooses who approves for them ────────────────────────────────────
create function pg_temp.listed(n integer,o uuid,who integer) returns jsonb language sql as $$
  select p-'branch' from jsonb_array_elements(pg_temp.call(n,format('public.hr_approvers(%L)',o))->'people') p where p->>'id'=pg_temp.u(who)::text $$;
select is(pg_temp.assign(3,3,4),'P0001 Ask another administrator to set your own approver','HR does not choose its own approver');
select is(pg_temp.assign(2,2,4),'P0001 Ask another administrator to set your own approver','nor an admin while there is another');
select is((select count(*) from public.hr_leave_allowances where org_id=pg_temp.org()),0::bigint,'a refusal writes nothing');
select is(pg_temp.assign(6,6,4),'P0001 HR administrator access required','staff are told what they were told before');
select is(pg_temp.listed(3,pg_temp.org(),3),jsonb_build_object('id',pg_temp.u(3),'name','P03','approver_id',null,'approver_name',null,'own',true,'ask',jsonb_build_array('P05')),'the list says that somebody else sets it, and who can');
select is(pg_temp.listed(2,pg_temp.org(),2)->'ask','["P01"]','an admin is sent to the owner');
select is(pg_temp.listed(3,pg_temp.org(),6)-'id',jsonb_build_object('name','P06','approver_id',null,'approver_name',null,'own',false,'ask','[]'::jsonb),'for a colleague nobody is named');
select is(pg_temp.assign(5,3,4)||pg_temp.assign(1,2,4)||pg_temp.assign(2,1,4)||pg_temp.assign(3,6,4),'okokokok','others set them');
select is(pg_temp.assign(20,20,21,pg_temp.u(901)),'ok','the only administrator sets their own');
select is(pg_temp.listed(20,pg_temp.u(901),20)->'own','false','and the list lets them');
select is((select meta->'own' from public.audit_log where org_id=pg_temp.u(901) and entity='hr_leave_allowance'),'true','and the record says so');
select is((select bool_or((meta->>'own')::boolean) from public.audit_log where org_id=pg_temp.org() and entity='hr_leave_allowance'),false,'which it does not say of anybody else');

-- ── Nobody pays out to themselves ───────────────────────────────────────────
insert into public.hr_benefit_types(org_id,id,name,annual_limit_satang) select o,pg_temp.u(50),'Wellness',500000 from unnest(array[pg_temp.org(),pg_temp.u(901)]) o;
insert into public.hr_benefit_claims(org_id,id,employee_id,year,type_id,spent_on,amount_satang,description,status,decided_by,decided_at)
  select o,pg_temp.u(60+n),pg_temp.u(n),pg_temp.yr(),pg_temp.u(50),make_date(pg_temp.yr(),1,5),1000,'Glasses','approved',pg_temp.u(by),now()
  from (values(pg_temp.org(),1,4),(pg_temp.org(),2,4),(pg_temp.u(901),20,21)) v(o,n,by);
create function pg_temp.pay(n integer,claim integer,o uuid default pg_temp.org()) returns text language sql as $$
  select pg_temp.try(n,format('public.hr_transition_request(%L,%L,%L,%L)',o,'benefit',pg_temp.u(60+claim),'paid')) $$;
select is(pg_temp.pay(2,2),'P0001 Ask another administrator to pay your own claim','an admin does not pay their own benefit claim');
select is(pg_temp.pay(1,1),'P0001 Ask another administrator to pay your own claim','nor the owner');
select is((select string_agg(status,' ') from public.hr_benefit_claims where org_id=pg_temp.org()),'approved approved','both still wait to be paid');
select is(pg_temp.pay(1,2)||pg_temp.pay(2,1),'okok','each pays the other');
select is(pg_temp.pay(20,20,pg_temp.u(901)),'ok','the only administrator is not locked out');
select is((select string_agg(right(entity_id::text,2)||' '||coalesce(meta->>'own','-'),', ' order by entity_id) from public.audit_log where entity='hr_benefit_claim' and action='paid' and org_id in (pg_temp.org(),pg_temp.u(901))),
  '61 false, 62 false, 80 true','and the record says which one was their own');

-- ── A picture that really goes ──────────────────────────────────────────────
create temporary table made(k text primary key,id uuid);
create function pg_temp.c(k text) returns uuid language sql as $$ select id from made where made.k=c.k $$;
-- A claim of person 6 with a picture, moved along by 6 or the approver.
create function pg_temp.capture(k text) returns void language sql as $$
  insert into made values(k,(pg_temp.call(6,format('select claim_id from public.capture_expense_claim(%L,%L,%L,current_date,%L,%L,100)',pg_temp.org(),gen_random_uuid(),'Taxi','other','Taxi'))#>>'{}')::uuid) $$;
create function pg_temp.receipt(k text,picture integer) returns text language plpgsql as $$
declare bytes bytea:=('picture '||picture)::bytea;
begin
  return pg_temp.try(6,format('public.save_expense_receipt(%L,%L,%L,%L,%L,current_date,%s,%L,%L,%L)',pg_temp.org(),pg_temp.c(k),'Riverside Taxi','T-'||picture,'Taxi',100+picture,encode(sha256(bytes),'hex'),'image/png',encode(bytes,'base64')));
end $$;
create function pg_temp.move(n integer,k text,status text) returns text language sql as $$
  select pg_temp.try(n,format('public.transition_expense_claim(%L,%L,%L,%L)',pg_temp.org(),pg_temp.c(k),status,case when status='rejected' then 'Unreadable' end)) $$;
create function pg_temp.remove(n integer,k text) returns text language sql as $$
  select pg_temp.try(n,format('public.remove_expense_picture(%L,%L)',pg_temp.org(),pg_temp.c(k))) $$;
create function pg_temp.can_remove(n integer,k text) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.expense_seen_before(%L,%L)',pg_temp.org(),pg_temp.c(k)))->'can_remove_picture' $$;
create function pg_temp.pictures() returns text language sql as $$
  select string_agg(made.k||case when r.picture is null then '-' else '+' end,' ' order by made.k) from made join public.expense_receipts r on r.claim_id=made.id $$;
select pg_temp.capture(k) from unnest('{approved,back,draft,keep,sent,withdrawn}'::text[]) k;
select is(string_agg(pg_temp.receipt(k,ascii(k)),' '),'ok ok ok ok ok ok','six claims with a picture') from made;
select is(string_agg(pg_temp.move(n,k,status),' ' order by i),'ok ok ok ok ok ok ok ok','one approved, one returned and opened again, one waiting, one withdrawn') from (values
  (1,6,'approved','submitted'),(2,4,'approved','approved'),(3,6,'back','submitted'),(4,4,'back','rejected'),(5,6,'back','draft'),(6,6,'sent','submitted'),(7,6,'withdrawn','submitted'),(8,6,'withdrawn','draft')) v(i,n,k,status);
select is(pg_temp.can_remove(6,'withdrawn'),'true'::jsonb,'the claimant can still remove the picture after withdrawing');
select is(pg_temp.can_remove(6,'back'),'false'::jsonb,'a returned draft keeps its picture');
select is(pg_temp.can_remove(1,'draft'),null,'the workspace owner gets no removal flag on another person''s draft');
select is(pg_temp.remove(7,'draft'),'P0001 Expense claim unavailable','a colleague cannot remove the picture');
select is(pg_temp.remove(1,'draft'),'P0001 Expense claim unavailable','nor the owner of the workspace');
select is(pg_temp.remove(6,'sent'),'P0001 Expense claim is not open for changes','nor the claimant while it waits');
select is(pg_temp.remove(6,'approved'),'P0001 Expense claim is not open for changes','nor after a decision');
select is(pg_temp.remove(6,'back'),'P0001 Expense claim is not open for changes','and what was returned stays with the reason, opened again or not');
select is(pg_temp.remove(6,'draft')||pg_temp.remove(6,'draft')||pg_temp.remove(6,'withdrawn'),'okokok','the claimant removes it while nobody has decided');
select is(pg_temp.pictures(),'approved+ back+ draft- keep+ sent+ withdrawn-','and it is gone');
select is((select vendor||coalesce(picture_sha256,'')||coalesce(picture_type,'') from public.expense_receipts where claim_id=pg_temp.c('draft')),'Riverside Taxi','with its digest and type, not the seller');
select is((select string_agg(kind||coalesce(' '||changes::text,''),' ' order by id) from public.expense_claim_history where claim_id=pg_temp.c('withdrawn')),'sent withdrawn changed {"picture": false}','the approver who saw it can read that it was removed');
select is((select count(*) from public.expense_claim_history where claim_id=pg_temp.c('draft')),0::bigint,'a draft nobody saw has no history');

-- ── A person's data request ─────────────────────────────────────────────────
create function pg_temp.request(kind text,n integer,command text,record boolean default false) returns jsonb language plpgsql as $$
declare id text; o constant uuid:=pg_temp.org();
begin
  id:=pg_temp.call(1,format('public.dsr_command(%L,%L,%L)',o,'create',jsonb_build_object('type',kind,'receivedOn',current_date,'channel','Synthetic','subject',jsonb_build_object('name','P'||lpad(n::text,2,'0'),case when record then 'employeeId' else 'userId' end,pg_temp.u(case when record then 100+n else n end)))))->>'id';
  perform pg_temp.call(1,format('public.dsr_command(%L,%L,%L)',o,'verify',jsonb_build_object('id',id,'status','verified','method','Synthetic callback')));
  return pg_temp.call(1,format('public.dsr_command(%L,%L,%L)',o,command,jsonb_build_object('id',id)||case when command='erase' then '{"confirmed":true}'::jsonb else '{}' end))->'modules';
end $$;
create temporary table bundle as select n,pg_temp.request('access',n,'export') as m from unnest('{3,4,6,7}'::integer[]) n;
select is((select string_agg(made.k||case when r ? 'picture' then '+' else '-' end,' ' order by made.k) from bundle,jsonb_array_elements(m->'expense_receipts') r join made on made.id=(r->>'claim_id')::uuid where n=6),
  'approved+ back+ draft- keep+ sent+ withdrawn-','the export holds every receipt');
select is((select convert_from(decode(r->>'picture','base64'),'utf8')||' '||(r->>'vendor')||' '||(r->>'document_no')||' '||(r->>'picture_type') from bundle,jsonb_array_elements(m->'expense_receipts') r where n=6 and (r->>'claim_id')::uuid=pg_temp.c('keep')),
  'picture '||ascii('keep')||' Riverside Taxi T-'||ascii('keep')||' image/png','with the picture itself');
select is((select string_agg((h->>'kind')||coalesce(' '||(h->>'note'),''),' ' order by (h->>'id')::bigint) from bundle,jsonb_array_elements(m->'expense_claim_history') h where n=6 and (h->>'claim_id')::uuid=pg_temp.c('back')),'sent returned Unreadable','and why a claim came back');
select is((select jsonb_array_length(m->'expense_receipts')+jsonb_array_length(m->'expense_claim_history') from bundle where n=7),0,'nobody gets a colleague''s');
select is((select (m->'hr_leave_allowances'->0->>'year')||' '||(m->'hr_leave_allowances'->0->>'manager_id') from bundle where n=6),pg_temp.yr()||' '||pg_temp.u(4),'their leave days and approver');
select is((select m->'hr_approver_for' from bundle where n=4),jsonb_build_array(jsonb_build_object('year',pg_temp.yr(),'people',4)),'an approver gets for how many people, not whose days');
select is((select string_agg(distinct (e->>'kind')||' '||(e->>'as'),', ') from bundle,jsonb_array_elements(m->'work_item_events') e where n=4 and e->>'kind'='done'),'done ["actor_id"]','the steps they finished');
select is((select count(*) from bundle,jsonb_array_elements(m->'workflow_cases') e where n=6 and e->'as' ? 'opened_by'),4::bigint,'the work they opened');
select is((select count(*) from bundle where n in (4,6) and (m->'workflow_cases')||(m->'work_items')||(m->'work_item_events') is not null
  and exists(select 1 from generate_series(1,8) o where strpos(((m->'workflow_cases')||(m->'work_items')||(m->'work_item_events'))::text,pg_temp.u(o)::text)>0)),0::bigint,'and no account of anybody else in them');
select ok((select bool_and(not e ? 'reference') from bundle,jsonb_array_elements(m->'workflow_cases') e),'nor the number of a case, which can be a patient''s');
select ok(not exists(select 1 from jsonb_array_elements(pg_temp.request('access',6,'find')->'expense_receipts') r where r ? 'picture'),'a search carries no pictures');

select is((select jsonb_array_length(m->'hr_leave_allowances')||' '||jsonb_array_length(m->'expense_claims')||' '||jsonb_array_length(m->'expense_receipts') from (select pg_temp.request('access',6,'export',true) as m) x),
  '1 0 0','a request about the employee record alone gets the leave days, and no claims as before');

select is((select sum((e->>'count')::integer) from jsonb_array_elements(pg_temp.request('erasure',6,'erase',true)) e
  where e->>'module' in ('expense_receipts','expense_claim_history') and e->>'action'='erased'),0::bigint,
  'employee-only erasure reports no expense deletions even with a linked account');
select is(pg_temp.pictures(),'approved+ back+ draft- keep+ sent+ withdrawn-','employee-only erasure leaves all receipts in place');

create temporary table erased as select pg_temp.request('erasure',6,'erase') as m;
select is(pg_temp.pictures(),'approved+ back+ sent+','erasure deletes the receipts of claims nobody was asked to decide');
select is((select string_agg(distinct made.k,' ' order by made.k) from made join public.expense_claim_history h on h.claim_id=made.id),'approved back sent','and their history');
select is((select string_agg((e->>'module')||' '||(e->>'action')||' '||(e->>'count'),', ' order by i) from erased,jsonb_array_elements(m) with ordinality x(e,i) where e->>'module' in ('expense_receipts','expense_claim_history','hr_leave_allowances','expense_claims')),
  'expense_claims kept 6, expense_receipts erased 3, expense_claim_history erased 3, expense_receipts kept 3, expense_claim_history kept 5, hr_leave_allowances kept 1','and reports what went and what stays');
select ok((select bool_and(length(e->>'reason')>0) from erased,jsonb_array_elements(m) e where e->>'action'='kept'),'with a reason');
select is((select count(*) from public.expense_claims where employee=pg_temp.u(6)),6::bigint,'no claim is deleted');

-- A bundle has a size. The newest pictures go in; the others are named, to be opened one by one.
update public.expense_receipts set picture=convert_to(repeat('x',4194304),'utf8'),updated_at=now()+interval '1 day' where claim_id=pg_temp.c('sent');
insert into public.expense_claims(id,org_id,number,employee,title) select pg_temp.u(200+n),pg_temp.org(),'GAPS-'||n,pg_temp.u(6),'Taxi' from generate_series(1,5) n;
insert into public.expense_receipts(org_id,claim_id,picture,picture_type,picture_sha256,updated_at)
  select pg_temp.org(),pg_temp.u(200+n),convert_to(repeat('y',4194304),'utf8'),'image/png',repeat('a',64),now()-n*interval '1 day' from generate_series(1,5) n;
select is((select count(*) filter(where r ? 'picture')||' in, '||count(*) filter(where (r->>'picture_left_out')::boolean)||' left out' from jsonb_array_elements(pg_temp.request('access',6,'export')->'expense_receipts') r),'6 in, 2 left out','a bundle too large says what it left out');

-- Before …521 a rejection survived in the audit log, even after reopening cleared the decision fields.
select pg_temp.capture('legacy'),pg_temp.capture('reopened');
select is(pg_temp.move(6,'legacy','submitted')||pg_temp.move(4,'legacy','rejected')||
  pg_temp.move(6,'reopened','submitted')||pg_temp.move(4,'reopened','rejected')||pg_temp.move(6,'reopened','draft'),
  'okokokokok','two older claims were returned, one already reopened');
delete from public.expense_claim_history where claim_id in (pg_temp.c('legacy'),pg_temp.c('reopened'));
select is(pg_temp.receipt('legacy',1)||pg_temp.move(6,'legacy','draft')||pg_temp.receipt('reopened',2),
  'okokok','the claimant adds both pictures after the upgrade');
select is(pg_temp.can_remove(6,'legacy'),'false'::jsonb,'a correction alone in history does not offer picture removal');
select is(pg_temp.can_remove(6,'reopened'),'false'::jsonb,'an older decision without history does not offer picture removal');
select is(pg_temp.remove(6,'legacy'),'P0001 Expense claim is not open for changes','a correction does not undo a pre-upgrade decision');
select is(pg_temp.remove(6,'reopened'),'P0001 Expense claim is not open for changes','even an older draft without any history was decided');
select is((select e->>'count' from jsonb_array_elements(pg_temp.request('erasure',6,'erase')) e
  where e->>'module'='expense_receipts' and e->>'action'='kept'),'5','erasure counts the older receipts as retained');
select is(pg_temp.pictures(),'approved+ back+ legacy+ reopened+ sent+','erasure keeps both older receipts and their pictures');

set local role authenticated;
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
  values(pg_temp.org(),auth.uid(),'expense_claim',pg_temp.u(987),'rejected','Synthetic')$$,
  '42501',null,'only the decision command can record a rejection that prevents erasure');
reset role;

select * from finish();
rollback;
