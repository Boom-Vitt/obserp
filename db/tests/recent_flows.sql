-- Native psql fixture for public.recent_flows, the hospital scene's flows (#944). Every failed assertion aborts.
\set ON_ERROR_STOP on
begin;
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('94400000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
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
create function pg_temp.flows(org integer) returns setof jsonb language sql as $$
  select jsonb_array_elements(public.recent_flows(pg_temp.k(org))->'flows')
$$;
create function pg_temp.modules(org integer) returns text[] language sql as $$
  select coalesce(array_agg(distinct f->>'module' order by f->>'module'),'{}') from pg_temp.flows(org) f
$$;

-- 1 owner, 2 admin, 3 plain staff (the fixture employee's grants: dashboard, assistant, documents), 4 department requester, 5 HR manager, 6 HR manager bound to site A, 7 peer owner,
-- 8 clinic desk (the only one holding clinic:access, the patient registry: owners do not by default),
-- 9 the base staff role ('member', unbound) with the requester role bound to site A, as the demo's QA employee,
-- 12 HR manager bound to site A who also holds an unbound buyer grant, 13 accountant (the hr read key and the payroll
-- desk, no HR role), 14 HR staff (the built-in 'hr' role), 15 department manager (approves requisitions and claims),
-- 16 buyer whose binding to site A is still pending, reading purchasing through a custom role, 17 payroll specialist
-- (the payroll desk, with or without the accountant's payroll keys).
insert into auth.users(id) select pg_temp.k(n) from unnest(array[1,2,3,4,5,6,7,8,9,12,13,14,15,16,17]) n;
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.k(n+100),pg_temp.k(n),now(),now() from unnest(array[1,2,3,4,5,6,7,8,9,12,13,14,15,16,17]) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from unnest(array[1,2,3,4,5,6,7,8,9,12,13,14,15,16,17]) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.k(10),'Flows test','recent-flows-test'),(pg_temp.k(11),'Flows peer','recent-flows-peer');
insert into public.memberships(org_id,user_id,role)
  select pg_temp.k(10),pg_temp.k(n),(case n when 1 then 'owner' when 2 then 'admin' when 13 then 'accountant' else 'member' end)::public.role_enum
  from unnest(array[1,2,3,4,5,6,8,9,12,13,14,15,16,17]) n
  union all select pg_temp.k(11),pg_temp.k(7),'owner'::public.role_enum;
insert into public.org_sites(org_id,site_code,name) values (pg_temp.k(10),'A','Site A');

-- Every allowlisted pair once (1-22 minutes old), each carrying an id, actor, email, summary, meta and amount.
insert into public.audit_log(org_id,actor_id,actor_email,entity,entity_id,action,summary,meta,created_at)
select pg_temp.k(10),pg_temp.k(1),'owner@example.test',split_part(pair,':',1),pg_temp.k(500+n::int),split_part(pair,':',2),
  'Synthetic 9,999 baht for Somchai',jsonb_build_object('amount_satang',999900),now()-make_interval(mins=>n::int)
from unnest(array[
  'purchase_requisition:submitted','purchase_order:received','purchase_order:bill_created','purchase_order:ocr_confirmed',
  'stocktake:stocktake_posted','quote:quote_converted','invoice:invoice_issued','invoice:pos_checked_out',
  'payment_claim:payment_claim_submitted','payment:payment_verified','expense_claim:created','expense_claim:ocr_confirmed',
  'agent_approval:agent_ocr_draft_confirmed','hr_leave_request:submitted','hr_leave_request:approved','hr_leave_request:rejected',
  'hr_overtime_request:submitted','hr_overtime_request:approved','hr_overtime_request:rejected','payroll_run:posted',
  'clinic_appointment:created','product:stock_transferred']) with ordinality p(pair,n);
-- Newest of all, so a leak would surface first: kinds and actions outside the allowlist, and another workspace's rows.
insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,created_at)
select pg_temp.k(10),pg_temp.k(1),e,pg_temp.k(600),a,'Never shown',now()
from (values ('journal','journal_draft_posted'),('hr_employee','read'),('health_record','health_record_registered'),
  ('privacy_consent','consent'),('client','credit_override'),('purchase_order','updated'),('data_factory_run','data_factory_recorded')) v(e,a)
union all values
  (pg_temp.k(11),pg_temp.k(7),'invoice',pg_temp.k(700),'invoice_issued','Peer',now()),
  (pg_temp.k(11),pg_temp.k(7),'hr_leave_request',pg_temp.k(701),'submitted','Peer',now());
-- Outside the seven-day window, and thirty older payments to reach the cap.
insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,created_at)
values (pg_temp.k(10),pg_temp.k(5),'hr_leave_request',pg_temp.k(702),'submitted','Too old',now()-interval '8 days');
insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,created_at)
select pg_temp.k(10),pg_temp.k(1),'payment',pg_temp.k(800+n),'payment_verified','Older payment',now()-interval '1 day'-make_interval(mins=>n)
from generate_series(1,30) n;
-- The base staff member's own expense claim and requisition; every other row above is someone else's.
insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,created_at) values
  (pg_temp.k(10),pg_temp.k(9),'expense_claim',pg_temp.k(900),'created','Own claim',now()-interval '30 minutes'),
  (pg_temp.k(10),pg_temp.k(9),'purchase_requisition',pg_temp.k(901),'submitted','Own requisition',now()-interval '31 minutes'),
  (pg_temp.k(10),pg_temp.k(16),'purchase_order',pg_temp.k(902),'received','Own receipt',now()-interval '32 minutes');

select pg_temp.expect(has_function_privilege('authenticated','public.recent_flows(uuid)','execute')
  and not has_function_privilege('anon','public.recent_flows(uuid)','execute')
  and not has_function_privilege('service_role','public.recent_flows(uuid)','execute'),'only signed-in members may call it');
select pg_temp.expect((select provolatile='s' and prosecdef from pg_proc where oid='public.recent_flows(uuid)'::regprocedure),
  'a stable definer: it cannot write');

set local role authenticated;
select pg_temp.actor(1);
select public.save_custom_role(pg_temp.k(10),null,'Plain staff','Plain staff','{dashboard:access,assistant:access,documents:access}') as plain \gset
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),array[:'plain']);
select public.save_custom_role(pg_temp.k(10),null,'Purchase reader','Purchase reader','{purchases:access}') as reader \gset
select public.set_member_roles(pg_temp.k(10),pg_temp.k(16),array['buyer',:'reader']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(9),array['member','dept_requester']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(15),array['dept_manager']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),array['dept_requester']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(5),array['hr_manager']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(6),array['hr_manager']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(12),array['hr_manager','buyer']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(8),array['pos_clinic_desk']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(14),array['hr']);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(17),array['payroll_specialist']);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes)
  values(pg_temp.k(10),pg_temp.k(6),'hr_manager','{A}'),(pg_temp.k(10),pg_temp.k(12),'hr_manager','{A}'),
    (pg_temp.k(10),pg_temp.k(9),'dept_requester','{A}');
select pg_temp.actor(2);
update public.staff_role_bindings set active=true,approved_by=auth.uid() where org_id=pg_temp.k(10);

select pg_temp.actor(1);
-- Requested after the approvals above, so the buyer's binding stays pending.
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes) values(pg_temp.k(10),pg_temp.k(16),'buyer','{A}');
select pg_temp.expect((select array_agg(k order by k) from jsonb_object_keys(public.recent_flows(pg_temp.k(10))) k)=array['cap','flows','hr_role','window_days']
  and public.recent_flows(pg_temp.k(10))->>'window_days'='7' and public.recent_flows(pg_temp.k(10))->>'cap'='24'
  and public.recent_flows(pg_temp.k(10))->>'hr_role'='true',
  'the body holds the seven-day window, the cap of 24, the HR role answer (an owner holds one) and the flows');
select pg_temp.expect((select bool_and((select array_agg(k order by k) from jsonb_object_keys(f) k)=array['action','at','kind','module'])
  and count(*)=24 from pg_temp.flows(10) f),'the owner gets the cap, each row only module, kind, action and time');
select pg_temp.expect(public.recent_flows(pg_temp.k(10))::text !~* '[0-9a-f]{8}-[0-9a-f]{4}|@|somchai|9,999|999900|summary|actor|email|meta|amount|name',
  'no id, actor, email, summary, meta, amount or name anywhere in the body');
select pg_temp.expect((select bool_and(previous is null or previous>=at) from (select (f->>'at')::timestamptz at,
  lag((f->>'at')::timestamptz) over (order by n) previous from pg_temp.flows(10) with ordinality x(f,n)) s),'newest first');
select pg_temp.expect((select count(distinct (f->>'kind')||':'||(f->>'action'))=21 from pg_temp.flows(10) f)
  and pg_temp.modules(10)=array['assistant','expenses','finance','hr','inventory','payroll','pos','purchases','quotes','requisitions'],
  'the owner sees every allowlisted kind of the modules it can open; appointments need the patient registry');
select pg_temp.expect((select array_agg(f->>'module') from pg_temp.flows(10) f where f->>'kind'='product')=array['inventory'],
  'a stock transfer comes under inventory, with only its kind, action and time');
select pg_temp.expect(not exists(select from pg_temp.flows(10) f where f->>'kind' in
    ('journal','hr_employee','health_record','privacy_consent','client','data_factory_run') or f->>'action'='updated')
  and (select count(*)=2 from pg_temp.flows(10) f where f->>'kind'||':'||(f->>'action') in ('invoice:invoice_issued','hr_leave_request:submitted')),
  'nothing outside the allowlist and nothing from another workspace');

select pg_temp.actor(5);
select pg_temp.expect(pg_temp.modules(10)=array['hr','payroll'] and (select count(*)=7 from pg_temp.flows(10)),
  'an HR manager sees the HR desk and payroll kinds only, and not the eight-day-old request');
select pg_temp.actor(14);
select pg_temp.expect('hr'=any(pg_temp.modules(10)) and public.recent_flows(pg_temp.k(10))->>'hr_role'='true',
  'HR staff, an HR role, gets the HR desk rows and people by position');
select pg_temp.actor(13);
select pg_temp.expect(not ('hr'=any(pg_temp.modules(10))) and public.recent_flows(pg_temp.k(10))->>'hr_role'='false',
  'an accountant with the hr read key gets no HR desk rows and no people by position: they need an HR role');
select pg_temp.actor(17);
select pg_temp.expect((select array_agg((f->>'kind')||':'||(f->>'action')) from pg_temp.flows(10) f)=array['payroll_run:posted'],
  'payroll flows follow the payroll desk: the payroll specialist gets the owner''s posted payroll run, and nothing else');
select pg_temp.actor(9);
select pg_temp.expect((select array_agg(f->>'kind' order by f->>'kind') from pg_temp.flows(10) f)=array['expense_claim','purchase_requisition']
  and public.recent_flows(pg_temp.k(10))->>'hr_role'='false',
  'the base staff member, as the demo''s QA employee, sees its own claim and requisition and none of other people''s rows');
select pg_temp.actor(15);
select pg_temp.expect((select count(*)=3 from pg_temp.flows(10) f where f->>'kind'='expense_claim')
  and (select count(*)=2 from pg_temp.flows(10) f where f->>'kind'='purchase_requisition'),
  'a department manager, an approver on both, still sees everyone''s expense claims and requisitions');
select pg_temp.actor(16);
select pg_temp.expect((select array_agg((f->>'kind')||':'||(f->>'action')) from pg_temp.flows(10) f)=array['purchase_order:received'],
  'a buyer whose binding is still pending is not a desk: with the purchasing read key it gets only its own receipt');
select pg_temp.actor(4);
select pg_temp.expect(pg_temp.modules(10)='{}','a department requester may file but not process: none of other people''s claims or requisitions');
select pg_temp.actor(3);
select pg_temp.expect(pg_temp.modules(10)='{}' and public.recent_flows(pg_temp.k(10))->>'hr_role'='false',
  'plain staff with the assistant read key only gets none of other people''s rows and no HR role');
select pg_temp.actor(8);
select pg_temp.expect(pg_temp.modules(10)=array['appointments','pos'],'a clinic desk with the patient registry sees appointments and checkouts');
select pg_temp.actor(6);
select pg_temp.expect(public.recent_flows(pg_temp.k(10))->'flows'='[]'::jsonb and public.recent_flows(pg_temp.k(10))->>'hr_role'='true',
  'a viewer bound to one branch with the HR key gets no unbranched rows (audit rows carry no branch), and still people by position');
select pg_temp.actor(12);
select pg_temp.expect(pg_temp.modules(10)=array['purchases'],
  'per module: the unbound buyer, a purchasing desk, gets purchasing rows; requisitions it may only read give only its own; the HR grant bound to one branch gives none');
select pg_temp.actor(2);
select pg_temp.expect(pg_temp.modules(10) @> array['finance','hr','payroll'],'an unbound admin still gets the unbranched rows');
select pg_temp.actor(7);
select pg_temp.expect_error($$select public.recent_flows(pg_temp.k(10))$$,'42501','a caller outside the workspace is refused');
select pg_temp.expect((select count(*)=2 from pg_temp.flows(11)),'the peer owner sees its own two rows only');
-- Fail closed: a member whose session lacks the second sign-in step, or the workspace's required single sign-on, is refused.
select set_config('request.jwt.claims',jsonb_build_object('role','authenticated','sub',pg_temp.k(5),'aal','aal1',
  'session_id',pg_temp.k(105))::text,true);
select pg_temp.expect_error($$select public.recent_flows(pg_temp.k(10))$$,'42501','a session without its second sign-in step is refused');
reset role;
insert into public.workspace_sso(org_id,enabled,require_sso) values(pg_temp.k(10),true,true);
set local role authenticated;
select pg_temp.actor(5);
select pg_temp.expect_error($$select public.recent_flows(pg_temp.k(10))$$,'42501','a member outside the required single sign-on is refused');
select pg_temp.actor(1);
select pg_temp.expect(jsonb_array_length(public.recent_flows(pg_temp.k(10))->'flows')=24,
  'the owner keeps access under required single sign-on, as everywhere else');
rollback;
