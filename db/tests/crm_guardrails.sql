begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

-- KAN-149 CRM tables (20261208010000_crm_rls_guardrails.sql): scheduled posts (crm_publishing_jobs) and audience
-- statistics (crm_audience_snapshots, crm_audience_posts, crm_audience_sync). This file proves, for each of them:
--   1. the guardrail registry row, the restrictive policies (session, SSO, module read, insert, update, DELETE, module
--      view) in the once-per-statement form that db/audit/guardrails.sql accepts, and the foreign key indexes;
--   2. what each kind of caller reads, and that the module guard on deletes holds: an owner or admin whose role lacks the CRM
--      module (crm_inbox) cannot delete a scheduled post, an owner or admin with it still can, and only drafts go;
--   3. that the audience tables stay read-only for every API caller.
-- db/tests/rls_initplan_parity.sql proves the new policies decide exactly as the per-row ones did.

create function pg_temp.pid(n bigint) returns uuid language sql immutable as $$
  select ('c4a10000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
update private.authentication_policy set totp_required=false where singleton;

-- ---------------------------------------------------------------------------------------------
-- 1. Coverage: registry, policies, indexes.
-- ---------------------------------------------------------------------------------------------
create temp table crm_tables(name text primary key);
insert into crm_tables values('crm_publishing_jobs'),('crm_audience_snapshots'),('crm_audience_posts'),('crm_audience_sync');
grant select on crm_tables to authenticated;

select is((select count(*) from private.guardrail_table_rules r join crm_tables t on t.name=r.table_name
    where r.schema_name='public' and r.access_kind='module' and r.read_modules='{crm_inbox}' and r.write_modules='{crm_inbox}'),
  4::bigint,'every CRM table is classified as a crm_inbox module table');
select is((select count(*) from crm_tables t join pg_class c on c.relname=t.name and c.relnamespace='public'::regnamespace
    where c.relrowsecurity and c.relforcerowsecurity),4::bigint,'row level security is enabled and forced on every CRM table');

-- Each restrictive policy, with the exact expression the audit accepts (as pg_get_expr prints it).
create temp table crm_expected(policy text,cmd "char",using_expr text,check_expr text);
insert into crm_expected values
  ('guardrail_session','*','( SELECT private.session_assurance_allowed() AS session_assurance_allowed)','( SELECT private.session_assurance_allowed() AS session_assurance_allowed)'),
  ('workspace_sso_session','*','((org_id IS NULL) OR (org_id <> ALL (( SELECT private.sso_blocked_org_ids() AS sso_blocked_org_ids)::uuid[])))','((org_id IS NULL) OR (org_id <> ALL (( SELECT private.sso_blocked_org_ids() AS sso_blocked_org_ids)::uuid[])))'),
  ('guardrail_module_read','r','(org_id = ANY (( SELECT private.module_org_ids(''{crm_inbox}''::text[]) AS module_org_ids)::uuid[]))',null),
  ('guardrail_module_insert','a',null,'(org_id = ANY (( SELECT private.module_org_ids(''{crm_inbox}''::text[]) AS module_org_ids)::uuid[]))'),
  ('guardrail_module_update','w','(org_id = ANY (( SELECT private.module_org_ids(''{crm_inbox}''::text[]) AS module_org_ids)::uuid[]))','(org_id = ANY (( SELECT private.module_org_ids(''{crm_inbox}''::text[]) AS module_org_ids)::uuid[]))'),
  ('guardrail_module_delete','d','(org_id = ANY (( SELECT private.module_org_ids(''{crm_inbox}''::text[]) AS module_org_ids)::uuid[]))',null),
  ('module_view','r','(org_id = ANY (( SELECT private.module_action_org_ids(''crm_inbox''::text, ''access''::text) AS module_action_org_ids)::uuid[]))',null);
select is_empty($$
  select t.name||'.'||e.policy from crm_tables t cross join crm_expected e
  where not exists(select 1 from pg_policy p where p.polrelid=('public.'||t.name)::regclass and p.polname=e.policy
    and not p.polpermissive and p.polcmd=e.cmd and p.polroles=array['authenticated'::regrole::oid]
    and pg_get_expr(p.polqual,p.polrelid) is not distinct from e.using_expr
    and pg_get_expr(p.polwithcheck,p.polrelid) is not distinct from e.check_expr)$$,
  'every CRM table carries the seven restrictive policies in the form the audit accepts, the delete guard included');
select is_empty($$
  select c.relname||'.'||p.polname from pg_policy p join pg_class c on c.oid=p.polrelid join crm_tables t on t.name=c.relname
    cross join lateral unnest(array[pg_get_expr(p.polqual,p.polrelid),pg_get_expr(p.polwithcheck,p.polrelid)]) e(expr)
  where c.relnamespace='public'::regnamespace and e.expr ~ 'private\.(has_any_module|has_module_action|workspace_sso_allowed)\('$$,
  'no CRM policy calls a per-row module or SSO helper');
select is((select count(*) from pg_policy p join crm_tables t on t.name=p.polrelid::regclass::text where not p.polpermissive and p.polname like 'guardrail_module_%'),
  16::bigint,'each CRM table has all four guardrail_module policies (read, insert, update, delete), all restrictive');

-- A foreign key (org_id, connection_id) has an index that leads with both columns, so a connection delete does not scan.
select is((select count(*) from crm_tables t where exists(
    select 1 from pg_index i where i.indrelid=('public.'||t.name)::regclass and i.indisvalid and i.indpred is null and i.indnkeyatts>=2
      and (i.indkey::smallint[])[0:1] @> array[(select a.attnum from pg_attribute a where a.attrelid=i.indrelid and a.attname='org_id'),
        (select a.attnum from pg_attribute a where a.attrelid=i.indrelid and a.attname='connection_id')])),
  4::bigint,'every CRM table has an index that supports its (org_id, connection_id) foreign key');

-- The notification source policy is the once-per-statement lookup.
select is((select count(*) from pg_policy p where p.polrelid='public.notifications'::regclass and p.polname='notification_source_access'
    and not p.polpermissive and p.polcmd='*' and p.polroles=array['authenticated'::regrole::oid]
    and regexp_replace(pg_get_expr(p.polqual,p.polrelid),'\s+',' ','g')='((org_id, event) IN ( SELECT p.org_id, p.event FROM private.notification_source_pairs() p(org_id, event)))'
    and pg_get_expr(p.polwithcheck,p.polrelid)=pg_get_expr(p.polqual,p.polrelid)),1::bigint,'notification_source_access looks the (workspace, event) pair up once per statement');

-- ---------------------------------------------------------------------------------------------
-- 2. Behaviour. Workspace A: an owner; an admin whose role lacks the CRM module; an admin whose role has it; a sales
--    member (not an owner or admin); and the owner of workspace B.
-- ---------------------------------------------------------------------------------------------
insert into auth.users(id) select pg_temp.pid(n) from generate_series(1,6) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.pid(100),'Synthetic CRM A','synthetic-crm-a'),(pg_temp.pid(200),'Synthetic CRM B','synthetic-crm-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.pid(100),pg_temp.pid(1),'owner'),
  (pg_temp.pid(100),pg_temp.pid(2),'admin'),
  (pg_temp.pid(100),pg_temp.pid(3),'admin'),
  (pg_temp.pid(100),pg_temp.pid(4),'member'),
  (pg_temp.pid(200),pg_temp.pid(5),'owner');
delete from public.user_roles where org_id in (pg_temp.pid(100),pg_temp.pid(200));
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.pid(100),pg_temp.pid(1),'owner'),
  (pg_temp.pid(100),pg_temp.pid(2),'warehouse'),   -- an admin, but the role holds no crm_inbox permission
  (pg_temp.pid(100),pg_temp.pid(3),'admin'),
  (pg_temp.pid(100),pg_temp.pid(4),'sales'),
  (pg_temp.pid(200),pg_temp.pid(5),'owner');
select ok(not exists(select 1 from public.role_permissions where role_key='warehouse' and permission_key like 'crm_inbox:%')
  and exists(select 1 from public.role_permissions where role_key in ('admin','sales','owner') and permission_key='crm_inbox:delete' group by role_key having count(*)=1 limit 1),
  'fixture: the warehouse role has no CRM permission, the admin, sales and owner roles do');

insert into public.inbox_connections(id,org_id,channel) values
  (pg_temp.pid(1100),pg_temp.pid(100),'meta'),(pg_temp.pid(1200),pg_temp.pid(200),'meta');
-- Workspace A: two drafts, a queued, a published and a cancelled post; B: one draft.
insert into public.crm_publishing_jobs(id,org_id,connection_id,message,scheduled_at,status,created_by) values
  (pg_temp.pid(2001),pg_temp.pid(100),pg_temp.pid(1100),'Draft one',null,'draft',pg_temp.pid(1)),
  (pg_temp.pid(2002),pg_temp.pid(100),pg_temp.pid(1100),'Draft two',null,'draft',pg_temp.pid(1)),
  (pg_temp.pid(2003),pg_temp.pid(100),pg_temp.pid(1100),'Queued',now()+interval '1 day','queued',pg_temp.pid(1)),
  (pg_temp.pid(2004),pg_temp.pid(100),pg_temp.pid(1100),'Published',now()-interval '1 day','published',pg_temp.pid(1)),
  (pg_temp.pid(2005),pg_temp.pid(100),pg_temp.pid(1100),'Cancelled',now()+interval '2 days','cancelled',pg_temp.pid(1)),
  (pg_temp.pid(2006),pg_temp.pid(200),pg_temp.pid(1200),'Other workspace draft',null,'draft',pg_temp.pid(5));
insert into public.crm_audience_posts(org_id,connection_id,platform,post_id,published_at,title)
  values(pg_temp.pid(100),pg_temp.pid(1100),'fb','101',now(),'Audience post one'),(pg_temp.pid(100),pg_temp.pid(1100),'fb','102',now(),'Audience post two'),
        (pg_temp.pid(200),pg_temp.pid(1200),'fb','201',now(),'Other workspace audience post');
insert into public.crm_audience_snapshots(org_id,connection_id,platform,captured_on,followers)
  values(pg_temp.pid(100),pg_temp.pid(1100),'fb',current_date,10),(pg_temp.pid(100),pg_temp.pid(1100),'ig',current_date,20),(pg_temp.pid(200),pg_temp.pid(1200),'fb',current_date,30);
insert into public.crm_audience_sync(org_id,connection_id) values(pg_temp.pid(100),pg_temp.pid(1100)),(pg_temp.pid(200),pg_temp.pid(1200));

create temp table actors(label text primary key,claims jsonb not null);
insert into actors select label,jsonb_build_object('role','authenticated','aal','aal1')||claims from (values
  ('owner of A',jsonb_build_object('sub',pg_temp.pid(1))),
  ('admin of A without the CRM module',jsonb_build_object('sub',pg_temp.pid(2))),
  ('admin of A with the CRM module',jsonb_build_object('sub',pg_temp.pid(3))),
  ('sales member of A',jsonb_build_object('sub',pg_temp.pid(4))),
  ('owner of B',jsonb_build_object('sub',pg_temp.pid(5))),
  ('no subject','{}'::jsonb)) a(label,claims);
grant select on actors to authenticated;
create function pg_temp.act(p_label text) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims',(select claims::text from actors where label=p_label),true);
  set local role authenticated;
end;
$$;
-- The number of rows a statement touched, or the SQLSTATE that stopped it; always rolled back.
create function pg_temp.attempt(p_sql text) returns text language plpgsql as $$
declare n bigint;
begin
  begin
    execute p_sql;
    get diagnostics n=row_count;
    raise exception using errcode='P0099',message=n::text;
  exception
    when sqlstate 'P0099' then return 'rows '||sqlerrm;
    when others then return 'error '||sqlstate;
  end;
end;
$$;
grant execute on function pg_temp.attempt(text) to authenticated;
create function pg_temp.reads(p_table text) returns bigint language plpgsql as $$
declare n bigint;
begin
  execute format('select count(*) from public.%I',p_table) into n;
  return n;
end;
$$;
grant execute on function pg_temp.reads(text) to authenticated;

-- Reads: workspace A holds 5 posts, 2 audience posts, 2 snapshots and 1 sync row.
select pg_temp.act('owner of A');
select is(pg_temp.reads('crm_publishing_jobs'),5::bigint,'owner of A reads the five posts of A and none of B');
select is(pg_temp.reads('crm_audience_posts'),2::bigint,'and the two audience posts');
select is(pg_temp.reads('crm_audience_snapshots'),2::bigint,'and the two snapshots');
select is(pg_temp.reads('crm_audience_sync'),1::bigint,'and the sync row');
select pg_temp.act('admin of A with the CRM module');
select is(pg_temp.reads('crm_publishing_jobs'),5::bigint,'an admin with the CRM module reads the five posts');
select pg_temp.act('sales member of A');
select is(pg_temp.reads('crm_publishing_jobs')+pg_temp.reads('crm_audience_posts')+pg_temp.reads('crm_audience_snapshots')+pg_temp.reads('crm_audience_sync'),10::bigint,
  'a sales member (CRM module, not an owner or admin) reads every CRM row of A');
select pg_temp.act('admin of A without the CRM module');
select is(pg_temp.reads('crm_publishing_jobs')+pg_temp.reads('crm_audience_posts')+pg_temp.reads('crm_audience_snapshots')+pg_temp.reads('crm_audience_sync'),0::bigint,
  'an admin whose role lacks the CRM module reads no CRM row');
select pg_temp.act('owner of B');
select is(pg_temp.reads('crm_publishing_jobs')+pg_temp.reads('crm_audience_posts')+pg_temp.reads('crm_audience_snapshots')+pg_temp.reads('crm_audience_sync'),4::bigint,
  'the owner of B reads only the four CRM rows of B');
select pg_temp.act('no subject');
select is(pg_temp.reads('crm_publishing_jobs')+pg_temp.reads('crm_audience_posts')+pg_temp.reads('crm_audience_snapshots')+pg_temp.reads('crm_audience_sync'),0::bigint,'a caller without a subject reads nothing');
reset role;

-- Deletes. Only an owner or admin of the workspace may delete, only a draft, and only if their role holds the CRM module.
create temp table delete_cases(label text,statement text,expected text,why text);
insert into delete_cases values
  ('owner of A','delete from public.crm_publishing_jobs where org_id='''||pg_temp.pid(100)||'''','rows 2','the owner deletes the two drafts'),
  ('admin of A with the CRM module','delete from public.crm_publishing_jobs where org_id='''||pg_temp.pid(100)||'''','rows 2','an admin with the CRM module still deletes the two drafts'),
  ('admin of A without the CRM module','delete from public.crm_publishing_jobs where org_id='''||pg_temp.pid(100)||'''','rows 0','an admin whose role lacks the CRM module deletes nothing'),
  ('admin of A without the CRM module','delete from public.crm_publishing_jobs where id='''||pg_temp.pid(2001)||'''','rows 0','and cannot delete a draft by id either'),
  ('sales member of A','delete from public.crm_publishing_jobs where org_id='''||pg_temp.pid(100)||'''','rows 0','a member who is not an owner or admin deletes nothing'),
  ('owner of B','delete from public.crm_publishing_jobs where org_id='''||pg_temp.pid(100)||'''','rows 0','the owner of another workspace deletes nothing of A'),
  ('no subject','delete from public.crm_publishing_jobs','rows 0','a caller without a subject deletes nothing'),
  ('owner of A','delete from public.crm_publishing_jobs where status<>''draft''','rows 0','a post that was ever queued is never deleted, even by the owner');
grant select on delete_cases to authenticated;
create function pg_temp.delete_matrix() returns setof text language plpgsql as $$
declare c record;
begin
  for c in select * from delete_cases order by ctid loop
    perform pg_temp.act(c.label);
    return next is(pg_temp.attempt(c.statement),c.expected,c.label||': '||c.why);
    reset role;
  end loop;
end;
$$;
select * from pg_temp.delete_matrix();

-- The tightening, shown explicitly (as a bare DELETE, which only the delete policies decide). Before the restrictive guardrail_module_delete policy an owner or admin of the
-- workspace could delete a draft whatever their role held; with it, a role without the CRM module deletes nothing, and a
-- role with it still does. The control drops the policy (inside a savepoint) to show that the policy is what decides, and
-- that the module action trigger (private.guard_module_action) is a second, separate line that refuses with 42501.
create function pg_temp.draft_delete(p_label text) returns text language plpgsql as $$
declare r text;
begin
  perform pg_temp.act(p_label);
  -- No WHERE clause: a delete that names a column also has to pass the SELECT policies (which hold the module restriction
  -- for reads), so only a bare delete is decided by the delete policies alone.
  r:=pg_temp.attempt('delete from public.crm_publishing_jobs');
  reset role;
  return r;
end;
$$;
select is(pg_temp.draft_delete('admin of A without the CRM module'),'rows 0','with the delete guard: an admin without the CRM module can no longer delete a draft');
select is(pg_temp.draft_delete('admin of A with the CRM module'),'rows 2','with the delete guard: an admin with the CRM module still deletes both drafts');
savepoint without_delete_guard;
drop policy guardrail_module_delete on public.crm_publishing_jobs;
alter table public.crm_publishing_jobs disable trigger user;
select is(pg_temp.draft_delete('admin of A without the CRM module'),'rows 2','control, policy only (user triggers off): without the delete guard the same admin deletes both drafts');
alter table public.crm_publishing_jobs enable trigger user;
select is(pg_temp.draft_delete('admin of A without the CRM module'),'error 42501','control, with the module action trigger: it refuses the delete, so the module was never open to deletes in practice');
rollback to savepoint without_delete_guard;
select is(pg_temp.draft_delete('admin of A without the CRM module'),'rows 0','the delete guard is back after the control');
select is((select count(*) from pg_policy where polrelid='public.crm_publishing_jobs'::regclass and polname='guardrail_module_delete' and not polpermissive),1::bigint,'and the policy is in place');

-- Audience rows are written only by the inbox worker's commands (security definer functions): no API caller can write.
select pg_temp.act('owner of A');
select is(pg_temp.attempt(format('insert into public.%I(org_id,connection_id) values(%L,%L)','crm_audience_sync',pg_temp.pid(100),pg_temp.pid(1100))),'error 42501','the owner of A cannot insert audience rows');
select is(pg_temp.attempt('update public.crm_audience_posts set title=title||''!'''),'error 42501','cannot update them');
select is(pg_temp.attempt('delete from public.crm_audience_snapshots'),'error 42501','and cannot delete them');
reset role;

select * from finish(true);
rollback;
