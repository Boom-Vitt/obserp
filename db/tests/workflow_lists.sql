-- My work, the team list and the open cases of a hospital with thousands of open items: each shows exactly what asking the access
-- rules about every single item gives, and shows it fast (docs/plans/workflow-engine-spec.md; 20261231100516). Synthetic data only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$ select ('b5250000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
create function pg_temp.org() returns uuid language sql immutable as $$ select pg_temp.u(900) $$;
create function pg_temp.sign_in(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.u(n))::text,true) $$;
create function pg_temp.call(n integer,q text) returns jsonb language plpgsql as $$
declare r jsonb;
begin
  perform pg_temp.sign_in(n);
  set local role authenticated;
  execute 'select to_jsonb(('||q||'))' into r;
  reset role;
  return r;
end $$;

-- 1 owner, 2 admin, 3 admin of HKT only, 12 IT. HKT has no ward head and no pharmacy head; nobody heads anything at CNX.
create temp table people(n integer,role_key text,sites text[]);
insert into people values (1,'owner',null),(2,'admin',null),(3,'admin','{HKT}'),(4,'ward_nurse','{BKK}'),(5,'ward_nurse','{BKK,HKT}'),(6,'practitioner','{BKK}'),
  (7,'ward_head','{BKK}'),(8,'ward_nurse','{BKK}'),(8,'ward_head','{BKK}'),(9,'pharmacist','{BKK,HKT}'),(10,'ar_claims_acct','{BKK,HKT}'),(11,'acct_manager','{BKK,HKT}'),
  (12,'technology_ops',null),(13,'cashier','{CNX}'),(14,'pharmacy_head','{BKK}'),(2,'practitioner','{HKT}'),(15,'ward_nurse','{BKK}');
insert into auth.users(id,email,email_confirmed_at) select distinct pg_temp.u(n),'synthetic-wfl-'||n||'@example.invalid',now() from people;
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic busy hospital','synthetic-wf-lists');
insert into public.org_sites(org_id,site_code,name) select pg_temp.org(),s,'Synthetic '||s from unnest(array['BKK','HKT','CNX']) s;
insert into public.memberships(org_id,user_id,role) select distinct pg_temp.org(),pg_temp.u(n),(case n when 1 then 'owner' when 2 then 'admin' when 3 then 'admin' else 'member' end)::public.role_enum from people;
insert into public.user_roles(org_id,user_id,role_key) select pg_temp.org(),pg_temp.u(n),role_key from people on conflict do nothing;
select pg_temp.sign_in(1);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,requested_by) select pg_temp.org(),pg_temp.u(n),role_key,sites,pg_temp.u(1) from people where sites is not null and n<>15;
select pg_temp.sign_in(2);
update public.staff_role_bindings set active=true,approved_by=pg_temp.u(2) where org_id=pg_temp.org() and user_id<>pg_temp.u(2);
do $$ declare draft uuid:=pg_temp.call(1,format('public.workflow_draft(%L,%L)',pg_temp.org(),'discharge'))->>'version_id'; begin
  perform pg_temp.call(1,format('public.test_workflow(%L,%L)',pg_temp.org(),draft)),pg_temp.call(1,format('public.publish_workflow(%L,%L)',pg_temp.org(),draft));
end $$;

-- Open items in every state the rules tell apart, one per case: site, step, late or not, waiting for owners, passed to the supervisor, a person's
-- own work, a recheck of one's own work, taken or not.
create function pg_temp.seed(p_from integer,p_to integer) returns void language sql as $$
  with step as (select x,row_number() over() as k from public.workflow_definitions d join public.workflow_versions v on v.id=d.live_version_id cross join jsonb_array_elements(v.definition->'steps') x
      where d.org_id=pg_temp.org() and d.key='discharge'),
    c as (insert into public.workflow_cases(org_id,key,version_id,site_code,reference,facts,event_key,opened_by)
      select pg_temp.org(),'discharge',d.live_version_id,(array['BKK','HKT','CNX'])[1+g%3],'AN-'||g,'{"insured":true}','seed:'||g,pg_temp.u(4+g%7)
      from generate_series(p_from,p_to) g join public.workflow_definitions d on d.org_id=pg_temp.org() and d.key='discharge' returning *),
    g as (select c.*,substr(reference,4)::integer as g from c)
  insert into public.work_items(org_id,case_id,step_key,round,role_key,origin_role_key,site_code,only_user,not_user,triage,due_at,created_at,status,assignee,taken_at)
    select org_id,id,x->>'key',1,case when g%17=0 then null when g%23=0 then 'admin' when g%7=0 then x->>'escalate_role' else x->>'role' end,x->>'role',site_code,
      case when g%17=0 then pg_temp.u(2+g%9) end,case when g%13=0 and g%4<>0 then pg_temp.u(4+g%7) end,g%10=0,now()+make_interval(mins=>case when g/3%3=0 then -g%500-1 else 5+g%500 end),
      now()-interval '1 hour',case when g%4=0 then 'taken' else 'queued' end,case when g%4=0 then pg_temp.u(4+g/4%8) end,case when g%4=0 then now() end
    from g join step on k=1+g/9%9 $$;
select pg_temp.seed(1,190);
analyze public.work_items; analyze public.workflow_cases;
select is((select count(distinct (i.site_code,i.step_key)) from public.work_items i where org_id=pg_temp.org()),27::bigint,'every step waits at every site');

create function pg_temp.ids(p jsonb) returns text[] language sql as $$ select coalesce(array_agg(x->>'id' order by x->>'id'),'{}') from jsonb_array_elements(p) x $$;
create function pg_temp.open() returns setof public.work_items language sql as $$ select * from public.work_items where org_id=pg_temp.org() and status in ('queued','taken') $$;
create temp table everyone as select distinct n from people;
select is(pg_temp.ids(pg_temp.call(n,format('public.my_work(%L,true)',pg_temp.org()))),
    (select coalesce(array_agg(i.id::text order by i.id::text),'{}') from pg_temp.open() i where ((i.status='queued' or i.assignee=pg_temp.u(n) or i.only_user=pg_temp.u(n)) and private.work_can_act(i,pg_temp.u(n))) or private.work_can_watch(i,pg_temp.u(n))),
    'My work of person '||n||' is what the rules say of each item') from everyone where n<>12 order by n;
select is(pg_temp.ids(pg_temp.call(n,format('public.team_work(%L)',pg_temp.org()))),
    (select coalesce(array_agg(i.id::text order by i.id::text),'{}') from pg_temp.open() i where private.work_can_pass(i,pg_temp.u(n))),'and so is the team list of person '||n) from everyone where n<>12 order by n;
select is(pg_temp.ids(pg_temp.call(n,format('public.my_cases(%L)',pg_temp.org()))->'cases'),
    (select coalesce(array_agg(c.id::text order by c.id::text),'{}') from public.workflow_cases c cross join lateral (select private.case_rights(c.org_id,c.version_id,c.site_code,c.opened_by,pg_temp.u(n))
        ||case when private.case_escalated(c.org_id,c.id,pg_temp.u(n)) then array['admin'] end as held) r
      where c.org_id=pg_temp.org() and (private.case_refusal(held,private.case_progress(c.org_id,c.id)) is null or 'head'=any(held) or ('team'=any(held) and c.opened_by=pg_temp.u(n)))),
    'and the open cases of person '||n) from everyone where n<>12 order by n;
select ok((select count(*)>=11 from everyone where n<>12 and cardinality(pg_temp.ids(pg_temp.call(n,format('public.my_work(%L,true)',pg_temp.org()))))>0),'most of them have work to compare');

-- Every case also has a finished first step that someone may reverse.
create function pg_temp.reversible() returns void language sql as $$
  with i as (insert into public.work_items(org_id,case_id,step_key,round,role_key,origin_role_key,site_code,status,outcome,assignee,done_by,created_at,done_at,due_at)
    select c.org_id,c.id,'medicine',1,'pharmacist','pharmacist',c.site_code,'done','done',pg_temp.u(9),pg_temp.u(9),now()-interval '2 hours',now()-interval '1 hour',now()
    from public.workflow_cases c where c.org_id=pg_temp.org() and c.status='open' and not exists(select 1 from public.work_items x where x.case_id=c.id and x.step_key='medicine') returning *)
  insert into public.work_item_events(org_id,work_item_id,actor_id,kind,from_status,to_status) select org_id,id,done_by,'done','taken','done' from i $$;
select pg_temp.reversible();
create function pg_temp.steps(n integer) returns text[] language sql as $$ select coalesce(array_agg(r->>'id' order by r->>'id'),'{}')
  from jsonb_array_elements(pg_temp.call(n,format('public.my_cases(%L)',pg_temp.org()))->'cases') c cross join jsonb_array_elements(c->'reversible') r $$;
select is(pg_temp.steps(n),(select coalesce(array_agg(i.id::text order by i.id::text),'{}') from public.work_items i where i.org_id=pg_temp.org() and i.status='done'
    and private.work_can_reverse(i,pg_temp.u(n)) and not private.work_reverses_own(i,pg_temp.u(n)) and private.work_reverse_refusal(i) is null),'the steps person '||n||' may reverse') from everyone where n<>12 order by n;

-- Speed, with 5,000 open items and a year of finished work behind them. shortcut: wall-clock limits, about ten times what the slowest takes on
-- a laptop and a fraction of what asking item by item took; raise them if a slow machine ever fails them.
select pg_temp.seed(191,5000),pg_temp.reversible();
with c as (insert into public.workflow_cases(org_id,key,version_id,site_code,reference,facts,event_key,status,closed_at)
    select org_id,key,version_id,site_code,'OLD-'||g,facts,'old:'||g,'done',now()-interval '1 day' from public.workflow_cases cross join generate_series(1,5000) g where event_key='seed:1' returning *)
  insert into public.work_items(org_id,case_id,step_key,round,role_key,origin_role_key,site_code,status,assignee,done_by,created_at,done_at,due_at)
    select c.org_id,c.id,x->>'key',1,x->>'role',x->>'role',c.site_code,'done',pg_temp.u(5),pg_temp.u(5),now()-interval '2 days',now()-interval '1 day',now()-interval '1 day'
    from c join public.workflow_versions v on v.id=c.version_id cross join jsonb_array_elements(v.definition->'steps') x;
analyze public.work_items; analyze public.workflow_cases;
create function pg_temp.seconds(n integer,q text) returns numeric language plpgsql as $$
declare s timestamptz:=clock_timestamp();
begin
  perform pg_temp.call(n,q);
  return round(extract(epoch from clock_timestamp()-s)::numeric,3);
end $$;
select cmp_ok(pg_temp.seconds(n,format('public.%s',format(q,pg_temp.org()))),'<',m,who||' opens '||list||' of a busy hospital') from
  (values (1,'the owner'),(5,'a nurse of two sites'),(7,'the ward head'),(14,'the pharmacy head')) p(n,who) cross join (values ('my_work(%L,true)','My work',1.5),('team_work(%L)','the team list',2.5),('my_cases(%L)','the open cases',1.5)) l(q,list,m);
select * from finish();
rollback;
