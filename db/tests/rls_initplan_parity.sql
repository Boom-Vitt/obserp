begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

-- Perf F1: the row level security helpers moved from one call per row to one call per statement
-- (db/migrations/20261205010000_rls_initplan_helpers.sql), and F1b hardened them against drift
-- (20261205020000_rls_initplan_hardening.sql: one record type mapping, one list of row-dependent module tables,
-- an SSO set that asks workspace_sso_allowed only about the caller's own workspaces, and the helper pins of
-- db/audit/guardrails.sql).
-- Nothing about who sees or writes which row may change. This file proves it three ways, on a fixture of three
-- workspaces and many kinds of caller (17 callers: 13 with TOTP not required, 4 with TOTP required):
--   1. Each new once-per-statement helper gives the same answer as the per-row helper it replaces, for every
--      caller, workspace, module and action.
--   2. A shadow copy of each representative table, carrying the previous per-row policies, shows each caller
--      exactly the same rows as the real table and allows and denies exactly the same writes.
--   3. The plans no longer contain a per-row helper, and the helper functions keep their grants.

create function pg_temp.pid(n bigint) returns uuid language sql immutable as $$
  select ('f1100000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
-- The disposable database may or may not require TOTP; this test sets it per phase.
update private.authentication_policy set totp_required=false where singleton;

-- Workspaces: A (ordinary), B (ordinary), C (SSO required).
insert into auth.users(id) select pg_temp.pid(n) from generate_series(1,11) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.pid(100),'Synthetic parity A','synthetic-parity-a'),
  (pg_temp.pid(200),'Synthetic parity B','synthetic-parity-b'),
  (pg_temp.pid(300),'Synthetic parity C','synthetic-parity-c');
insert into public.memberships(org_id,user_id,role,deactivated_at) values
  (pg_temp.pid(100),pg_temp.pid(1),'owner',null),
  (pg_temp.pid(100),pg_temp.pid(2),'member',null),
  (pg_temp.pid(100),pg_temp.pid(3),'member',null),
  (pg_temp.pid(100),pg_temp.pid(4),'member',null),
  (pg_temp.pid(100),pg_temp.pid(5),'member',null),
  (pg_temp.pid(200),pg_temp.pid(6),'owner',null),
  (pg_temp.pid(100),pg_temp.pid(7),'member',null),
  (pg_temp.pid(300),pg_temp.pid(7),'member',null),
  (pg_temp.pid(300),pg_temp.pid(8),'owner',null),
  (pg_temp.pid(300),pg_temp.pid(9),'member',null),
  (pg_temp.pid(100),pg_temp.pid(10),'member',null),
  (pg_temp.pid(100),pg_temp.pid(11),'member',null),
  (pg_temp.pid(200),pg_temp.pid(11),'member',null);
-- A role that may open customers, deals and notifications but nothing else, with no create/edit/delete.
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
  values('custom_f11000000003','Synthetic view only','Synthetic view only','member',30991,pg_temp.pid(100));
insert into public.role_permissions(role_key,permission_key) values
  ('custom_f11000000003','clients:access'),('custom_f11000000003','deals:access'),('custom_f11000000003','notifications:access');
delete from public.user_roles where org_id in (pg_temp.pid(100),pg_temp.pid(200),pg_temp.pid(300));
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.pid(100),pg_temp.pid(1),'owner'),
  (pg_temp.pid(100),pg_temp.pid(2),'warehouse'),
  (pg_temp.pid(100),pg_temp.pid(3),'custom_f11000000003'),
  (pg_temp.pid(100),pg_temp.pid(4),'sales'),
  (pg_temp.pid(100),pg_temp.pid(5),'sales'),
  (pg_temp.pid(200),pg_temp.pid(6),'owner'),
  (pg_temp.pid(100),pg_temp.pid(7),'sales'),
  (pg_temp.pid(300),pg_temp.pid(7),'sales'),
  (pg_temp.pid(300),pg_temp.pid(8),'owner'),
  (pg_temp.pid(300),pg_temp.pid(9),'sales'),
  (pg_temp.pid(100),pg_temp.pid(10),'sales'),
  (pg_temp.pid(100),pg_temp.pid(11),'sales'),
  (pg_temp.pid(200),pg_temp.pid(11),'warehouse');
update public.memberships set deactivated_at=now() where org_id=pg_temp.pid(100) and user_id=pg_temp.pid(4);
delete from public.memberships where org_id=pg_temp.pid(100) and user_id=pg_temp.pid(5);
-- The deactivated member of A also has a deactivated membership in the SSO workspace C: tied to it by a membership
-- row, whatever its state, so workspace_sso_allowed (not the shortcut for an untied workspace) decides it.
insert into public.memberships(org_id,user_id,role,deactivated_at) values(pg_temp.pid(300),pg_temp.pid(4),'member',now());

-- Workspace C requires SSO. User 9 holds a valid provider session; users 7 and 8 do not (8 owns C).
insert into auth.custom_oauth_providers(id,provider_type,identifier,name,client_id,client_secret,issuer,cached_discovery)
  values(pg_temp.pid(400),'oidc','custom:ws-'||pg_temp.pid(300)::text,'Synthetic OIDC','synthetic-client','','https://identity.example.test',
    '{"issuer":"https://identity.example.test","authorization_endpoint":"https://identity.example.test/authorize"}');
insert into public.workspace_sso(org_id,enabled,require_sso,provider_registration_id,provider_issuer)
  values(pg_temp.pid(300),true,true,pg_temp.pid(400),'https://identity.example.test');
-- Workspace D also requires SSO, and no caller belongs to it or holds a session for it.
insert into public.organizations(id,name,slug) values(pg_temp.pid(350),'Synthetic parity D','synthetic-parity-d');
insert into public.workspace_sso(org_id,enabled,require_sso) values(pg_temp.pid(350),true,true);
insert into auth.sessions(id,user_id,created_at,updated_at,aal) values(pg_temp.pid(500),pg_temp.pid(9),now(),now(),'aal1');
insert into auth.identities(id,user_id,provider,provider_id,identity_data,created_at,updated_at)
  values(pg_temp.pid(600),pg_temp.pid(9),'custom:ws-'||pg_temp.pid(300)::text,'synthetic-subject-9','{"sub":"synthetic-subject-9"}',now(),now());
insert into private.workspace_sso_sessions(org_id,session_id,user_id,identity_id,provider_subject)
  values(pg_temp.pid(300),pg_temp.pid(500),pg_temp.pid(9),pg_temp.pid(600),'synthetic-subject-9');
-- User 5 (membership revoked in A, no membership anywhere) also holds a valid provider session for C: not a member,
-- yet workspace_sso_allowed(C) is true for them, so the set of blocked workspaces must not simply be "every SSO
-- workspace the caller has no membership row in".
insert into auth.sessions(id,user_id,created_at,updated_at,aal) values(pg_temp.pid(501),pg_temp.pid(5),now(),now(),'aal1');
insert into auth.identities(id,user_id,provider,provider_id,identity_data,created_at,updated_at)
  values(pg_temp.pid(601),pg_temp.pid(5),'custom:ws-'||pg_temp.pid(300)::text,'synthetic-subject-5','{"sub":"synthetic-subject-5"}',now(),now());
insert into private.workspace_sso_sessions(org_id,session_id,user_id,identity_id,provider_subject)
  values(pg_temp.pid(300),pg_temp.pid(501),pg_temp.pid(5),pg_temp.pid(601),'synthetic-subject-5');

-- Rows in every workspace, so a caller that wrongly sees another workspace shows up as extra ids.
insert into public.clients(id,org_id,name)
  select pg_temp.pid(1000+o.n*10+c),pg_temp.pid(o.n*100),'Synthetic parity client '||o.n||'-'||c
  from (values(1),(2),(3)) o(n) cross join generate_series(1,3) c;
insert into public.deals(id,org_id,client_id,title)
  select pg_temp.pid(2000+o.n*10+c),pg_temp.pid(o.n*100),pg_temp.pid(1000+o.n*10+1),'Synthetic parity deal '||o.n||'-'||c
  from (values(1),(2),(3)) o(n) cross join generate_series(1,2) c;
-- Every event of notifications_event_check, read from the constraint itself (not typed again here), so every (caller,
-- workspace, event) combination of the notification source policy has a row, and an event added to the constraint later
-- is compared too: some events need the owner or admin role, and each comes from its own module.
create temp table parity_events as
  select distinct m[1] as event
  from pg_constraint c cross join lateral regexp_matches(pg_get_constraintdef(c.oid),'''([a-z][a-z0-9_]*)''::text','g') m
  where c.conrelid='public.notifications'::regclass and c.conname='notifications_event_check';
grant select on parity_events to authenticated;
select cmp_ok((select count(*) from parity_events),'>=',25::bigint,'the fixture reads the events of notifications_event_check from the constraint');
select is((select count(*) from parity_events where private.notification_event_permission(event) is null),0::bigint,'every event the constraint allows comes from a module');
insert into public.notifications(id,org_id,recipient_id,event,message)
  select pg_temp.pid(30000+row_number() over()),m.org_id,m.user_id,e.event,'Synthetic parity notification'
  from public.memberships m cross join parity_events e
  where m.org_id in (pg_temp.pid(100),pg_temp.pid(200),pg_temp.pid(300));
-- The CRM tables of KAN-149 (scheduled posts and audience statistics): one Meta connection per workspace, and in
-- each a draft, a queued, a published and a cancelled post, audience posts, snapshots and a sync row.
insert into public.inbox_connections(id,org_id,channel)
  select pg_temp.pid(1100+o.n),pg_temp.pid(o.n*100),'meta' from (values(1),(2),(3)) o(n);
insert into public.crm_publishing_jobs(id,org_id,connection_id,message,scheduled_at,status,created_by)
  select pg_temp.pid(11000+o.n*10+k.i),pg_temp.pid(o.n*100),pg_temp.pid(1100+o.n),'Synthetic parity post '||k.i,
    case when k.status='draft' then null else now()+interval '1 day' end,k.status,
    case o.n when 1 then pg_temp.pid(1) when 2 then pg_temp.pid(6) else pg_temp.pid(8) end
  from (values(1),(2),(3)) o(n) cross join (values(1,'draft'),(2,'queued'),(3,'published'),(4,'cancelled')) k(i,status);
insert into public.crm_audience_posts(org_id,connection_id,platform,post_id,published_at,title)
  select pg_temp.pid(o.n*100),pg_temp.pid(1100+o.n),'fb',(o.n*10+k.i)::text,now()-interval '1 day','Synthetic parity audience post '||k.i
  from (values(1),(2),(3)) o(n) cross join generate_series(1,2) k(i);
insert into public.crm_audience_snapshots(org_id,connection_id,platform,captured_on,followers)
  select pg_temp.pid(o.n*100),pg_temp.pid(1100+o.n),k.platform,current_date,100 from (values(1),(2),(3)) o(n) cross join (values('fb'),('ig')) k(platform);
insert into public.crm_audience_sync(org_id,connection_id)
  select pg_temp.pid(o.n*100),pg_temp.pid(1100+o.n) from (values(1),(2),(3)) o(n);
-- Activities: the module comes from the row (a record_type), including no module at all. The link
-- trigger requires the linked record to exist, so only customers and deals are linked here; every other
-- record type is covered by the helper comparison above and by the write statements below.
insert into public.activities(id,org_id,type,body,record_type,record_id)
  select pg_temp.pid(4000+o.n*100+k.i),pg_temp.pid(o.n*100),'note','Synthetic parity activity '||k.i,k.record_type::public.record_type,
    case k.record_type when 'client' then pg_temp.pid(1000+o.n*10+1) when 'deal' then pg_temp.pid(2000+o.n*10+1) end
  from (values(1),(2),(3)) o(n)
  cross join (values(1,null),(2,'client'),(3,'deal')) k(i,record_type);
-- Saved views: the module is a column of the row.
insert into public.saved_views(id,org_id,user_id,module,name)
  select pg_temp.pid(5000+o.n*100+k.i),pg_temp.pid(o.n*100),
    case o.n when 1 then pg_temp.pid(1) when 2 then pg_temp.pid(6) else pg_temp.pid(8) end,k.module,'Synthetic view '||k.i
  from (values(1),(2),(3)) o(n)
  cross join (values(1,'clients'),(2,'deals'),(3,'finance'),(4,'inventory'),(5,'unknown_module')) k(i,module);

-- Record timelines: the module comes from the record type of the row (record_permission_pairs). The link
-- triggers require the linked record to exist and are not what is compared here, so they are off for the fixture.
alter table public.record_notes disable trigger user;
alter table public.record_attachments disable trigger user;
alter table public.ocr_documents disable trigger user;
insert into public.record_notes(id,org_id,record_type,record_id,author,body)
  select pg_temp.pid(6000+o.n*100+k.i),pg_temp.pid(o.n*100),k.record_type::public.record_type,
    case k.record_type when 'client' then pg_temp.pid(1000+o.n*10+1) when 'deal' then pg_temp.pid(2000+o.n*10+1) else pg_temp.pid(9000+o.n) end,
    case o.n when 1 then pg_temp.pid(1) when 2 then pg_temp.pid(6) else pg_temp.pid(8) end,'Synthetic parity note '||k.i
  from (values(1),(2),(3)) o(n)
  cross join (values(1,'client'),(2,'deal'),(3,'invoice'),(4,'vendor'),(5,'expense_claim')) k(i,record_type);
insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by)
  select a.id,a.org_id,a.record_type::public.record_type,a.record_id,a.org_id||'/'||a.record_type||'/'||a.record_id||'/'||a.id,
    'synthetic-'||a.i||'.pdf',10,'application/pdf',a.uploader
  from (select pg_temp.pid(7000+o.n*100+k.i) id,pg_temp.pid(o.n*100) org_id,k.i,k.record_type,
      case k.record_type when 'client' then pg_temp.pid(1000+o.n*10+1) when 'deal' then pg_temp.pid(2000+o.n*10+1) else pg_temp.pid(9000+o.n) end record_id,
      case o.n when 1 then pg_temp.pid(1) when 2 then pg_temp.pid(6) else pg_temp.pid(8) end uploader
    from (values(1),(2),(3)) o(n)
    cross join (values(1,'client'),(2,'deal'),(3,'invoice'),(4,'purchase_order'),(5,'project'),(6,'expense_claim')) k(i,record_type)) a;
-- Scanned documents (an expense claim or a purchase order, each with a source and a raster attachment): the record
-- type is a column of the row, and a second policy (row_module) reads it.
insert into public.ocr_documents(id,org_id,record_type,record_id,attachment_id,raster_attachment_id,page,total_pages,source_sha256,raster_sha256,original_fields,confirmed_fields,field_meta,model,warnings,created_by,review_key)
  select pg_temp.pid(8000+o.n*100+k.i),pg_temp.pid(o.n*100),k.record_type::public.record_type,pg_temp.pid(9000+o.n),
    pg_temp.pid(7000+o.n*100+k.source),pg_temp.pid(7000+o.n*100+k.raster),1,1,repeat('a',64),repeat('b',64),'{}','{}','{}','synthetic','[]',
    case o.n when 1 then pg_temp.pid(1) when 2 then pg_temp.pid(6) else pg_temp.pid(8) end,pg_temp.pid(8500+o.n*100+k.i)
  from (values(1),(2),(3)) o(n)
  cross join (values(1,'expense_claim',6,1),(2,'purchase_order',4,2)) k(i,record_type,source,raster);

-- Callers. Phase 1 runs with TOTP not required; phase 2 requires it.
create temp table actors(label text primary key,phase int not null,claims jsonb not null);
insert into actors(label,phase,claims) select label,phase,jsonb_build_object('role','authenticated') || claims from (values
  ('owner of A',1,jsonb_build_object('sub',pg_temp.pid(1),'aal','aal1')),
  ('member without the module (warehouse)',1,jsonb_build_object('sub',pg_temp.pid(2),'aal','aal1')),
  ('view-only role',1,jsonb_build_object('sub',pg_temp.pid(3),'aal','aal1')),
  ('deactivated member',1,jsonb_build_object('sub',pg_temp.pid(4),'aal','aal1')),
  ('revoked membership',1,jsonb_build_object('sub',pg_temp.pid(5),'aal','aal1','session_id',pg_temp.pid(501))),
  ('owner of another workspace',1,jsonb_build_object('sub',pg_temp.pid(6),'aal','aal1')),
  ('member of A and SSO workspace C without a session',1,jsonb_build_object('sub',pg_temp.pid(7),'aal','aal1')),
  ('owner of the SSO workspace',1,jsonb_build_object('sub',pg_temp.pid(8),'aal','aal1')),
  ('member of the SSO workspace with a provider session',1,jsonb_build_object('sub',pg_temp.pid(9),'aal','aal1','session_id',pg_temp.pid(500))),
  ('sales member of A',1,jsonb_build_object('sub',pg_temp.pid(10),'aal','aal1')),
  ('member of A (sales) and B (warehouse)',1,jsonb_build_object('sub',pg_temp.pid(11),'aal','aal1')),
  ('unknown user',1,jsonb_build_object('sub',pg_temp.pid(99),'aal','aal1')),
  ('no subject',1,'{}'::jsonb),
  ('owner, TOTP required, enrolled, aal1',2,jsonb_build_object('sub',pg_temp.pid(1),'aal','aal1')),
  ('owner, TOTP required, enrolled, aal2',2,jsonb_build_object('sub',pg_temp.pid(1),'aal','aal2')),
  ('owner, session id that no longer exists',2,jsonb_build_object('sub',pg_temp.pid(1),'aal','aal2','session_id',pg_temp.pid(599))),
  ('owner of B, TOTP required, no enrolled factor',2,jsonb_build_object('sub',pg_temp.pid(6),'aal','aal2'))
) a(label,phase,claims);
grant select on actors to authenticated;
create temp table parity_orgs(org_id uuid);
insert into parity_orgs values(pg_temp.pid(100)),(pg_temp.pid(200)),(pg_temp.pid(300)),(pg_temp.pid(350)),(pg_temp.pid(999)),(null);
create temp table parity_modules(module text);
insert into parity_modules select substring(key from '^(.*):access$') from public.permissions where key like '%:access';
insert into parity_modules values('unknown_module'),(''),(null);
create temp table parity_actions(action text);
insert into parity_actions values('access'),('create'),('edit'),('approve'),('delete'),('unknown_action'),(null);
-- Every event the notifications table accepts, and three it does not (an unknown one, an empty one, a missing one).
create temp table parity_event_probes(event text);
insert into parity_event_probes select event from parity_events;
insert into parity_event_probes values('unknown_event'),(''),(null);
grant select on parity_orgs,parity_modules,parity_actions,parity_event_probes to authenticated;

create function pg_temp.act(p_label text) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims',(select claims::text from actors where label=p_label),true);
  set local role authenticated;
end;
$$;

-- ---------------------------------------------------------------------------------------------
-- 1. Helper parity. Each row below counts the (workspace, module, action) combinations on which the
--    per-row helper and its once-per-statement replacement disagree. All must be zero.
-- ---------------------------------------------------------------------------------------------
create function pg_temp.helper_mismatches() returns table(family text,mismatches bigint) language sql as $$
  select 'is_org_member',count(*) from parity_orgs o
    where private.is_org_member(o.org_id) is distinct from coalesce(o.org_id=any(private.member_org_ids()),false)
  union all select 'has_any_module',count(*) from parity_orgs o cross join parity_modules m
    where private.has_any_module(o.org_id,array[m.module]) is distinct from coalesce(o.org_id=any(private.module_org_ids(array[m.module])),false)
  union all select 'has_any_module with several modules',count(*) from parity_orgs o cross join parity_modules m
    where private.has_any_module(o.org_id,array[m.module,'finance',null]) is distinct from coalesce(o.org_id=any(private.module_org_ids(array[m.module,'finance',null])),false)
  union all select 'has_any_module without modules',count(*) from parity_orgs o
    where private.has_any_module(o.org_id,'{}') is distinct from coalesce(o.org_id=any(private.module_org_ids('{}')),false)
      or private.has_any_module(o.org_id,null) is distinct from coalesce(o.org_id=any(private.module_org_ids(null)),false)
  union all select 'has_module_action',count(*) from parity_orgs o cross join parity_modules m cross join parity_actions a
    where private.has_module_action(o.org_id,m.module,a.action) is distinct from coalesce(o.org_id=any(private.module_action_org_ids(m.module,a.action)),false)
  -- Every workspace, the caller's or not: the blocked set is exactly where workspace_sso_allowed is false (a NULL
  -- workspace stays allowed).
  union all select 'workspace_sso_allowed',count(*) from parity_orgs o
    where private.workspace_sso_allowed(o.org_id) is distinct from (o.org_id is null or o.org_id<>all(private.sso_blocked_org_ids()))
  union all select 'module pairs (has_any_module)',count(*) from parity_orgs o cross join parity_modules m
    where private.has_any_module(o.org_id,array[m.module])
      is distinct from coalesce((o.org_id,m.module) in (select p.org_id,p.module from private.module_permission_pairs() p),false)
  union all select 'module pairs (has_module_action access)',count(*) from parity_orgs o cross join parity_modules m
    where private.has_module_action(o.org_id,m.module,'access')
      is distinct from coalesce((o.org_id,m.module) in (select p.org_id,p.module from private.module_access_pairs() p),false)
  union all select 'record_module_allowed',count(*) from parity_orgs o
    cross join (select e.enumlabel::public.record_type as t from pg_enum e where e.enumtypid='public.record_type'::regtype union all select null) r
    where private.record_module_allowed(o.org_id,r.t)
      is distinct from coalesce((o.org_id,private.record_module_name(r.t)) in (select p.org_id,p.module from private.module_permission_pairs() p),false)
  union all select 'notification_source_allowed',count(*) from parity_orgs o cross join parity_event_probes e
    where private.notification_source_allowed(o.org_id,e.event)
      is distinct from coalesce((o.org_id,e.event) in (select p.org_id,p.event from private.notification_source_pairs() p),false)
  union all select 'record pairs (record_module_allowed)',count(*) from parity_orgs o
    cross join (select e.enumlabel::public.record_type as t from pg_enum e where e.enumtypid='public.record_type'::regtype union all select null) r
    where private.record_module_allowed(o.org_id,r.t)
      is distinct from coalesce((o.org_id,r.t) in (select p.org_id,p.record_type from private.record_permission_pairs() p),false)
  -- Branch scope (20261231098930): the caller's site keys, once per statement, answer as catalog_site_allows per row
  -- for these unbound callers. Organisation-wide finance and purchasing reads are left out: since 098940/098950 a
  -- bound owner, admin or grp_cfo and any unbound grant read them (owner 2026-12-11); roles184_branch_finance_pg_test pins them.
  union all select 'site_scope_keys',count(*) from parity_orgs o cross join parity_modules m cross join parity_actions a
    cross join (values('00000'),('00001'),('')) s(site)
    where o.org_id is not null and coalesce(private.catalog_site_allows(o.org_id,s.site,m.module,a.action),false)
      is distinct from (array[o.org_id::text,o.org_id::text||':'||s.site] && private.site_scope_keys(m.module,a.action))
      and not (a.action='access' and m.module in ('finance','purchases') and o.org_id::text=any(private.site_scope_keys(m.module,a.action)));
$$;
grant execute on function pg_temp.helper_mismatches() to authenticated;
create function pg_temp.helper_parity(p_phase int) returns setof text language plpgsql as $$
declare a record; f record;
begin
  for a in select * from actors where phase=p_phase order by label loop
    perform pg_temp.act(a.label);
    for f in select * from pg_temp.helper_mismatches() loop
      return next is(f.mismatches,0::bigint,a.label||': '||f.family||' agrees with its per-statement form');
    end loop;
    reset role;
  end loop;
end;
$$;
select * from pg_temp.helper_parity(1);

-- Sanity: the fixture really contains the situations it names, so zero mismatches is not vacuous.
select pg_temp.act('owner of A');
select ok(pg_temp.pid(100)=any(private.member_org_ids()) and pg_temp.pid(100)=any(private.module_org_ids('{clients}')),'owner of A is a member with the clients module');
select ok(not pg_temp.pid(200)=any(private.member_org_ids()) and not pg_temp.pid(300)=any(private.member_org_ids()),'owner of A is not a member of B or C');
select pg_temp.act('member without the module (warehouse)');
select ok(pg_temp.pid(100)=any(private.member_org_ids()) and not pg_temp.pid(100)=any(private.module_org_ids('{clients}')),'warehouse member is in A but has no clients module');
select pg_temp.act('view-only role');
select ok(pg_temp.pid(100)=any(private.module_org_ids('{clients}')) and not pg_temp.pid(100)=any(private.module_action_org_ids('clients','edit')),'view-only role has clients access without edit');
select pg_temp.act('deactivated member');
select is(private.member_org_ids(),'{}'::uuid[],'a deactivated member belongs to no workspace');
select pg_temp.act('revoked membership');
select is(private.member_org_ids(),'{}'::uuid[],'a revoked member belongs to no workspace');
select pg_temp.act('member of A and SSO workspace C without a session');
select ok(pg_temp.pid(100)=any(private.member_org_ids()) and not pg_temp.pid(300)=any(private.member_org_ids()) and pg_temp.pid(300)=any(private.sso_blocked_org_ids()),'a member without an SSO session loses only the SSO workspace');
select pg_temp.act('owner of the SSO workspace');
select ok(pg_temp.pid(300)=any(private.member_org_ids()) and private.sso_blocked_org_ids()=array[pg_temp.pid(350)],'the owner of an SSO workspace keeps access (only D, which they have no part in, is blocked)');
select pg_temp.act('member of the SSO workspace with a provider session');
select ok(pg_temp.pid(300)=any(private.member_org_ids()) and private.sso_blocked_org_ids()=array[pg_temp.pid(350)],'a member with a valid provider session keeps access (only D is blocked)');
select pg_temp.act('member of A (sales) and B (warehouse)');
select ok(pg_temp.pid(100)=any(private.module_org_ids('{clients}')) and not pg_temp.pid(200)=any(private.module_org_ids('{clients}')) and pg_temp.pid(200)=any(private.member_org_ids()),'modules are decided per workspace');
-- A caller outside an SSO workspace is blocked from it exactly as the per-row helper blocks them: the blocked set is
-- every require_sso workspace the caller is not allowed into, not only the ones the caller belongs to.
select pg_temp.act('owner of another workspace');
select ok(not private.workspace_sso_allowed(pg_temp.pid(300)) and pg_temp.pid(300)=any(private.sso_blocked_org_ids()),'a non-member without a session is blocked from the SSO workspace C');
select ok(not private.workspace_sso_allowed(pg_temp.pid(350)) and pg_temp.pid(350)=any(private.sso_blocked_org_ids()),'and from the SSO workspace D nobody belongs to');
select ok(not pg_temp.pid(100)=any(private.sso_blocked_org_ids()) and not pg_temp.pid(200)=any(private.sso_blocked_org_ids()),'while a workspace without SSO is never blocked');
select pg_temp.act('owner of A');
select ok(pg_temp.pid(300)=any(private.sso_blocked_org_ids()) and pg_temp.pid(350)=any(private.sso_blocked_org_ids()) and cardinality(private.sso_blocked_org_ids())=2,'the owner of A is blocked from both SSO workspaces and nothing else');
select pg_temp.act('unknown user');
select ok(pg_temp.pid(300)=any(private.sso_blocked_org_ids()) and pg_temp.pid(350)=any(private.sso_blocked_org_ids()),'a user without any membership is blocked from them too');
select pg_temp.act('no subject');
select ok(pg_temp.pid(300)=any(private.sso_blocked_org_ids()) and not private.workspace_sso_allowed(pg_temp.pid(300)),'a caller without a subject is blocked, as the per-row helper blocks them');
select pg_temp.act('revoked membership');
select ok(private.workspace_sso_allowed(pg_temp.pid(300)) and not pg_temp.pid(300)=any(private.sso_blocked_org_ids()) and pg_temp.pid(350)=any(private.sso_blocked_org_ids()),'a non-member with a valid provider session is allowed into C (not blocked) and blocked from D');
select pg_temp.act('member of A and SSO workspace C without a session');
select ok(pg_temp.pid(300)=any(private.sso_blocked_org_ids()) and pg_temp.pid(350)=any(private.sso_blocked_org_ids()),'a member without a session is blocked from C and D');
-- The notification source policy: the (workspace, event) pairs of each kind of caller, and what each rule removes.
select pg_temp.act('owner of A');
select is((select count(*) from private.notification_source_pairs() where org_id=pg_temp.pid(100)),(select count(*) from parity_events),'the owner of A may receive every event the notifications table accepts');
select pg_temp.act('sales member of A');
select ok(exists(select 1 from private.notification_source_pairs() where event='inbox_assigned')
  and not exists(select 1 from private.notification_source_pairs() where event in ('approval_requested','work_approval_requested','invitation_accepted','invitation_expiring','hr_employee_due')),
  'a sales member receives CRM events but none of the five owner or admin events');
select pg_temp.act('member without the module (warehouse)');
select ok(exists(select 1 from private.notification_source_pairs() where event='new_sign_in')
  and not exists(select 1 from private.notification_source_pairs() where event in ('inbox_sla_warning','inbox_sla_breached','inbox_assigned')),
  'a warehouse member receives sign-in alerts but no CRM event');
select pg_temp.act('view-only role');
select is((select array_agg(event) from private.notification_source_pairs()),array['new_sign_in'],'a role with only the notifications module receives only the events that module owns');
select pg_temp.act('deactivated member');
select is((select count(*) from private.notification_source_pairs()),0::bigint,'a deactivated member receives no event');
select pg_temp.act('unknown user');
select is((select count(*) from private.notification_source_pairs()),0::bigint,'a user without a membership receives no event');
select pg_temp.act('no subject');
select is((select count(*) from private.notification_source_pairs()),0::bigint,'a caller without a subject receives no event');
reset role;

-- ---------------------------------------------------------------------------------------------
-- 2. Table parity. Shadow tables carry the previous per-row policies (the new expressions turned back into
--    the helper calls they replaced); every other policy is copied unchanged.
-- ---------------------------------------------------------------------------------------------
create function pg_temp.old_form(p_expr text,p_relation text,p_shadow text) returns text language plpgsql as $$
declare e text:=p_expr;
begin
  if e is null then return null; end if;
  e:=regexp_replace(e,'\s+',' ','g');
  e:=replace(e,'(org_id = ANY (( SELECT private.member_org_ids() AS member_org_ids)::uuid[]))','private.is_org_member(org_id)');
  e:=regexp_replace(e,'\(org_id = ANY \(\( SELECT private\.module_org_ids\((''[^'']+''::text\[\])\) AS module_org_ids\)::uuid\[\]\)\)','private.has_any_module(org_id, \1)','g');
  e:=replace(e,'((org_id IS NULL) OR (org_id <> ALL (( SELECT private.sso_blocked_org_ids() AS sso_blocked_org_ids)::uuid[])))','private.workspace_sso_allowed(org_id)');
  e:=replace(e,'((id IS NULL) OR (id <> ALL (( SELECT private.sso_blocked_org_ids() AS sso_blocked_org_ids)::uuid[])))','private.workspace_sso_allowed(id)');
  -- A module_view over a literal module (the CRM tables, like crm_comment_rules): the call that was there before.
  e:=regexp_replace(e,'\(org_id = ANY \(\( SELECT private\.module_action_org_ids\((''[a-z0-9_]+''::text), ''access''::text\) AS module_action_org_ids\)::uuid\[\]\)\)','private.has_module_action(org_id, \1, ''access''::text)','g');
  e:=replace(e,'((org_id, event) IN ( SELECT p.org_id, p.event FROM private.notification_source_pairs() p(org_id, event)))','private.notification_source_allowed(org_id, event)');
  e:=replace(e,'(org_id = ANY (( SELECT private.module_action_org_ids(private.module_for_table('||quote_literal(p_relation)||'::text, ''{}''::jsonb), ''access''::text) AS module_action_org_ids)::uuid[]))',
    'private.has_module_action(org_id, private.module_for_table('||quote_literal(p_relation)||'::text, to_jsonb('||p_shadow||'.*)), ''access''::text)');
  e:=replace(e,'((org_id, private.module_for_table('||quote_literal(p_relation)||'::text, to_jsonb('||p_relation||'.*))) IN ( SELECT p.org_id, p.module FROM private.module_access_pairs() p(org_id, module)))',
    'private.has_module_action(org_id, private.module_for_table('||quote_literal(p_relation)||'::text, to_jsonb('||p_shadow||'.*)), ''access''::text)');
  e:=replace(e,'((org_id, private.record_module_name(record_type)) IN ( SELECT p.org_id, p.module FROM private.module_permission_pairs() p(org_id, module)))','private.record_module_allowed(org_id, record_type)');
  e:=replace(e,'((org_id, record_type) IN ( SELECT p.org_id, p.record_type FROM private.record_permission_pairs() p(org_id, record_type)))','private.record_module_allowed(org_id, record_type)');
  -- A policy that names its own table (ocr_read does, inside a subquery) must name the shadow instead.
  e:=regexp_replace(e,'\m'||p_relation||'\.',p_shadow||'.','g');
  return e;
end;
$$;
create function pg_temp.make_shadow(p_relation text) returns void language plpgsql as $$
declare p record; shadow text:='old_'||p_relation;
begin
  execute format('create temp table %I (like public.%I including defaults)',shadow,p_relation);
  execute format('alter table %I enable row level security',shadow);
  execute format('grant all on %I to authenticated',shadow);
  execute format('insert into %I select * from public.%I',shadow,p_relation);
  for p in select pol.polname,pol.polpermissive,pol.polcmd,pol.polroles,pg_get_expr(pol.polqual,pol.polrelid) q,pg_get_expr(pol.polwithcheck,pol.polrelid) w
      from pg_policy pol where pol.polrelid=('public.'||p_relation)::regclass loop
    -- A policy for another role (audit_reader_read) never applies to the authenticated callers compared here.
    if not ('authenticated'::regrole::oid=any(p.polroles) or 0=any(p.polroles)) then continue; end if;
    if p.polroles<>array['authenticated'::regrole::oid] then raise exception 'unexpected roles on %.%',p_relation,p.polname; end if;
    execute format('create policy %I on %I as %s for %s to authenticated %s %s',p.polname,shadow,
      case when p.polpermissive then 'permissive' else 'restrictive' end,
      case p.polcmd when 'r' then 'select' when 'a' then 'insert' when 'w' then 'update' when 'd' then 'delete' else 'all' end,
      case when p.q is not null then format('using (%s)',pg_temp.old_form(p.q,p_relation,shadow)) else '' end,
      case when p.w is not null then format('with check (%s)',pg_temp.old_form(p.w,p_relation,shadow)) else '' end);
  end loop;
end;
$$;
-- The four CRM tables of KAN-149 are compared too (scheduled posts, and the audience posts, snapshots and sync rows).
create temp table shadowed(name text primary key);
insert into shadowed values('clients'),('deals'),('notifications'),('activities'),('saved_views'),('roles'),('record_notes'),('record_attachments'),
  ('ocr_documents'),('memberships'),('organizations'),('crm_publishing_jobs'),('crm_audience_snapshots'),('crm_audience_posts'),('crm_audience_sync');
select pg_temp.make_shadow(name) from shadowed order by name;
grant select on shadowed to authenticated;
-- The shadows really use the previous helpers, and the real tables do not.
create temp table shadows(name text);
insert into shadows select 'old_'||name from shadowed;
select is((select count(*) from pg_policy where polrelid in (select name::regclass from shadows)
    and (coalesce(pg_get_expr(polqual,polrelid),'')||' '||coalesce(pg_get_expr(polwithcheck,polrelid),'')) ~ '(member_org_ids|module_org_ids|module_action_org_ids|sso_blocked_org_ids|module_permission_pairs|module_access_pairs|record_module_name|record_permission_pairs|notification_source_pairs)'),0::bigint,'shadow policies use none of the new helpers');
select cmp_ok((select count(*) from pg_policy where polrelid in (select name::regclass from shadows)
    and (coalesce(pg_get_expr(polqual,polrelid),'')||' '||coalesce(pg_get_expr(polwithcheck,polrelid),'')) ~ 'private\.(has_any_module|has_module_action|is_org_member|workspace_sso_allowed|record_module_allowed|notification_source_allowed)\('),'>=',80::bigint,'shadow policies call the previous per-row helpers');
select is((select count(*) from pg_policy where polrelid in (select ('public.'||name)::regclass from shadowed where name not in ('roles','record_notes','record_attachments'))
    and (coalesce(pg_get_expr(polqual,polrelid),'')||' '||coalesce(pg_get_expr(polwithcheck,polrelid),'')) ~ 'private\.(has_any_module|has_module_action|workspace_sso_allowed|record_module_allowed|record_module_name|notification_source_allowed)\('),
  0::bigint,'the real tables call none of the replaced per-row helpers');
-- Controls: the shadow of the notification policy and of a CRM table do call the previous per-row helpers.
select ok((select pg_get_expr(polqual,polrelid) from pg_policy where polrelid='old_notifications'::regclass and polname='notification_source_access')='private.notification_source_allowed(org_id, event)','control: the shadow notification source policy is the per-row call');
select ok(not exists(select 1 from pg_policy where polrelid='public.notifications'::regclass and coalesce(pg_get_expr(polqual,polrelid),'')||' '||coalesce(pg_get_expr(polwithcheck,polrelid),'') like '%private.notification_source_allowed(%'),'the real notification policies no longer call it per row');
select is((select count(*) from pg_policy where polrelid in (select name::regclass from shadows where name like 'old\_crm%')
    and (coalesce(pg_get_expr(polqual,polrelid),'')||' '||coalesce(pg_get_expr(polwithcheck,polrelid),'')) ~ 'private\.(has_any_module|has_module_action|workspace_sso_allowed)\('),24::bigint,'control: the CRM shadows carry the 24 previous per-row policies');
-- record_notes and record_attachments keep a per-row is_org_member in their own read policy (not converted by F1).
select is((select count(*) from pg_policy where polrelid in ('public.record_notes'::regclass,'public.record_attachments'::regclass)
    and (coalesce(pg_get_expr(polqual,polrelid),'')||' '||coalesce(pg_get_expr(polwithcheck,polrelid),'')) ~ 'private\.(has_any_module|has_module_action|workspace_sso_allowed|record_module_allowed|record_module_name)\('),
  0::bigint,'the record timelines call none of the replaced per-row helpers either');

create function pg_temp.visible_ids(p_relation text) returns text[] language plpgsql as $$
declare ids text[]; col text;
begin
  -- The audience tables have no id column: a row is named by its primary key.
  col:=case when p_relation like '%roles' then 'key'
    when p_relation like '%crm_audience_posts' then '(connection_id::text||post_id)'
    when p_relation like '%crm_audience_snapshots' then '(connection_id::text||platform||captured_on::text)'
    when p_relation like '%crm_audience_sync' then 'connection_id' else 'id' end;
  execute format('select coalesce(array_agg(%s::text order by %s::text),''{}'') from %s',col,col,p_relation) into ids;
  return ids;
end;
$$;
grant execute on function pg_temp.visible_ids(text) to authenticated;
create function pg_temp.read_parity(p_phase int) returns setof text language plpgsql as $$
declare a record; t text;
begin
  for a in select * from actors where phase=p_phase order by label loop
    perform pg_temp.act(a.label);
    for t in select name from shadowed order by name loop
      return next is(pg_temp.visible_ids('public.'||t),pg_temp.visible_ids('old_'||t),a.label||': the same '||t||' rows are visible');
    end loop;
    reset role;
  end loop;
end;
$$;
select * from pg_temp.read_parity(1);

-- A permissive policy that admits a caller without any membership (an own-row branch beside the membership test) is
-- still held back by the restrictive SSO policy exactly as before: the set of blocked workspaces is not limited to
-- the workspaces the caller belongs to. Two probe tables carry that policy, one with the once-per-statement SSO
-- policy and one with the per-row helper it replaced; every caller must see the same rows in both.
create temp table sso_probe(id int primary key,org_id uuid not null,owner_id uuid);
create temp table old_sso_probe(like sso_probe including defaults);
insert into sso_probe select u*10+o.n,pg_temp.pid(o.org),pg_temp.pid(u)
  from unnest(array[5,6,9,10]) u cross join (values(1,100),(2,200),(3,300),(4,350)) o(n,org);
insert into old_sso_probe select * from sso_probe;
alter table sso_probe enable row level security;
alter table old_sso_probe enable row level security;
grant select on sso_probe,old_sso_probe to authenticated;
create policy own_or_member on sso_probe for select to authenticated using (owner_id=(select auth.uid()) or private.is_org_member(org_id));
create policy workspace_sso_session on sso_probe as restrictive for all to authenticated using (org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]));
create policy own_or_member on old_sso_probe for select to authenticated using (owner_id=(select auth.uid()) or private.is_org_member(org_id));
create policy workspace_sso_session on old_sso_probe as restrictive for all to authenticated using (private.workspace_sso_allowed(org_id));
create function pg_temp.probe_parity() returns setof text language plpgsql as $$
declare a record;
begin
  for a in select * from actors where phase=1 order by label loop
    perform pg_temp.act(a.label);
    return next is(pg_temp.visible_ids('sso_probe'),pg_temp.visible_ids('old_sso_probe'),a.label||': the own-row-or-member policy shows the same rows with either SSO policy');
    reset role;
  end loop;
end;
$$;
select * from pg_temp.probe_parity();
select pg_temp.act('owner of another workspace');
select is(pg_temp.visible_ids('sso_probe'),array['102','52','61','62','92'],'the owner of B sees every row of B and their own row in A, and nothing in C or D although the policy admits their own rows there');
select pg_temp.act('revoked membership');
select is(pg_temp.visible_ids('sso_probe'),array['51','52','53'],'a non-member with a valid provider session also sees their own row in C, and none in D');
reset role;

-- Writes: one attempt per statement, rolled back by a deliberate exception, so every attempt sees the same
-- rows. The result is the number of rows the statement touched, or the SQLSTATE that stopped it.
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

-- Statements per table. User triggers (module action guard, tenant identity guard, ...) are separate and
-- unchanged, so they are off here and only the policies decide.
alter table public.clients disable trigger user;
alter table public.deals disable trigger user;
alter table public.notifications disable trigger user;
alter table public.activities disable trigger user;
alter table public.saved_views disable trigger user;
alter table public.crm_publishing_jobs disable trigger user;
create function pg_temp.write_sql(t text,p_org uuid,target text) returns text[] language sql as $$
  with o as (select array_position(array[pg_temp.pid(100),pg_temp.pid(200),pg_temp.pid(300)],p_org) n)
  select case t
    when 'clients' then array[
      format('insert into %s(org_id,name) values(%L,''Synthetic parity insert'')',target,p_org),
      format('update %s set name=name||''!'' where org_id=%L',target,p_org),
      format('update %s set org_id=%L where id=%L',target,pg_temp.pid(200),pg_temp.pid(1000+o.n*10+2)),
      format('delete from %s where org_id=%L',target,p_org)]
    when 'deals' then array[
      format('insert into %s(org_id,client_id,title,probability) values(%L,%L,''Synthetic parity insert'',10)',target,p_org,pg_temp.pid(1000+o.n*10+1)),
      format('update %s set title=title||''!'' where org_id=%L',target,p_org),
      format('delete from %s where org_id=%L',target,p_org)]
    when 'saved_views' then array[
      format('insert into %s(org_id,user_id,module,name) values(%L,%L,''clients'',''Synthetic parity insert'')',target,p_org,pg_temp.pid(1)),
      format('insert into %s(org_id,user_id,module,name) values(%L,%L,''finance'',''Synthetic parity insert'')',target,p_org,pg_temp.pid(1)),
      format('update %s set name=name||''!'' where org_id=%L',target,p_org),
      format('update %s set org_id=%L where org_id=%L',target,pg_temp.pid(200),p_org),
      format('delete from %s where org_id=%L',target,p_org)]
    when 'activities' then array[
      format('insert into %s(org_id,type,body,record_type,record_id) values(%L,''note'',''Synthetic parity insert'',''client'',%L)',target,p_org,pg_temp.pid(1000+o.n*10+1)),
      format('insert into %s(org_id,type,body,record_type,record_id) values(%L,''note'',''Synthetic parity insert'',''invoice'',%L)',target,p_org,pg_temp.pid(1000+o.n*10+1)),
      format('insert into %s(org_id,type,body) values(%L,''note'',''Synthetic parity insert'')',target,p_org),
      format('update %s set body=body||''!'' where org_id=%L',target,p_org),
      format('delete from %s where org_id=%L',target,p_org)]
    when 'notifications' then array[
      format('insert into %s(org_id,recipient_id,event,message) values(%L,auth.uid(),''new_sign_in'',''Synthetic parity insert'')',target,p_org),
      format('update %s set read_at=now() where org_id=%L',target,p_org)]
    -- Scheduled posts, written only by owners and admins of a workspace that holds the CRM module. Moving a post to
    -- another workspace is left out: the real table's composite foreign key refuses it where the shadow has none.
    when 'crm_publishing_jobs' then array[
      format('insert into %s(org_id,connection_id,message,status) values(%L,%L,''Synthetic parity insert'',''draft'')',target,p_org,pg_temp.pid(1100+o.n)),
      format('insert into %s(org_id,connection_id,message,scheduled_at,status) values(%L,%L,''Synthetic parity insert'',now(),''queued'')',target,p_org,pg_temp.pid(1100+o.n)),
      format('insert into %s(org_id,connection_id,message,scheduled_at,status) values(%L,%L,''Synthetic parity insert'',now(),''published'')',target,p_org,pg_temp.pid(1100+o.n)),
      format('update %s set message=message||''!'' where org_id=%L',target,p_org),
      -- A cancelled post keeps a time (the table's CHECK requires one unless the post is a draft).
      format('update %s set status=''cancelled'',scheduled_at=coalesce(scheduled_at,now()) where org_id=%L',target,p_org),
      format('update %s set status=''published'',scheduled_at=coalesce(scheduled_at,now()) where org_id=%L',target,p_org),
      format('delete from %s where org_id=%L',target,p_org)]
    when 'record_notes' then array[
      format('insert into %s(org_id,record_type,record_id,author,body) values(%L,''client'',%L,auth.uid(),''Synthetic parity insert'')',target,p_org,pg_temp.pid(1000+o.n*10+1)),
      format('insert into %s(org_id,record_type,record_id,author,body) values(%L,''invoice'',%L,auth.uid(),''Synthetic parity insert'')',target,p_org,pg_temp.pid(9000+o.n)),
      format('insert into %s(org_id,record_type,record_id,author,body) values(%L,''vendor'',%L,auth.uid(),''Synthetic parity insert'')',target,p_org,pg_temp.pid(9000+o.n)),
      format('update %s set body=body||''!'' where org_id=%L',target,p_org),
      format('delete from %s where org_id=%L',target,p_org)]
  end from o;
$$;
create function pg_temp.write_parity(p_phase int) returns setof text language plpgsql as $$
declare a record; t text; o uuid; i int; real_sql text[]; shadow_sql text[];
begin
  for a in select * from actors where phase=p_phase order by label loop
    perform pg_temp.act(a.label);
    foreach t in array array['clients','deals','saved_views','activities','notifications','record_notes','crm_publishing_jobs'] loop
      foreach o in array array[pg_temp.pid(100),pg_temp.pid(200),pg_temp.pid(300)] loop
        real_sql:=pg_temp.write_sql(t,o,'public.'||t);
        shadow_sql:=pg_temp.write_sql(t,o,'old_'||t);
        for i in 1..cardinality(real_sql) loop
          return next is(pg_temp.attempt(real_sql[i]),pg_temp.attempt(shadow_sql[i]),
            a.label||': '||t||' statement '||i||' in workspace '||(array_position(array[pg_temp.pid(100),pg_temp.pid(200),pg_temp.pid(300)],o)));
        end loop;
      end loop;
    end loop;
    reset role;
  end loop;
end;
$$;
select * from pg_temp.write_parity(1);

-- The matrix must contain writes that succeed and writes that are denied, or equality proves nothing.
select pg_temp.act('owner of A');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(100),'public.clients'))[1]),'rows 1','owner of A can insert a client into A');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(200),'public.clients'))[1]),'error 42501','owner of A cannot insert a client into B');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(100),'public.clients'))[3]),'error 42501','owner of A cannot move a client into B');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(100),'public.clients'))[2]),'rows 3','owner of A updates the three clients of A');
select is(pg_temp.attempt((pg_temp.write_sql('record_notes',pg_temp.pid(100),'public.record_notes'))[1]),'rows 1','owner of A can add a note to a client of A');
select is(pg_temp.attempt((pg_temp.write_sql('record_notes',pg_temp.pid(200),'public.record_notes'))[1]),'error 42501','owner of A cannot add a note in B');
select pg_temp.act('member without the module (warehouse)');
select is(pg_temp.attempt((pg_temp.write_sql('record_notes',pg_temp.pid(100),'public.record_notes'))[1]),'error 42501','a member without the clients module cannot add a client note');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(100),'public.clients'))[1]),'error 42501','a member without the clients module cannot insert a client');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(100),'public.clients'))[2]),'rows 0','a member without the clients module updates no client');
select pg_temp.act('view-only role');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(100),'public.clients'))[1]),'rows 1','the policies alone admit a view-only role; the action guard trigger (not touched here) stops it');
select pg_temp.act('deactivated member');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(100),'public.clients'))[1]),'error 42501','a deactivated member cannot insert');
select is(pg_temp.visible_ids('public.clients'),'{}'::text[],'a deactivated member sees no client');
select pg_temp.act('revoked membership');
select is(pg_temp.visible_ids('public.clients'),'{}'::text[],'a revoked member sees no client');
select pg_temp.act('owner of another workspace');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(100),'public.clients'))[1]),'error 42501','a user of another workspace cannot insert into A');
select pg_temp.act('member of A and SSO workspace C without a session');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(100),'public.clients'))[1]),'rows 1','the same user can still write to A');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(300),'public.clients'))[1]),'error 42501','but not to the SSO workspace without a provider session');
select is((select count(*) from public.clients where org_id=pg_temp.pid(300)),0::bigint,'and cannot read its clients');
select pg_temp.act('owner of the SSO workspace');
select is((select count(*) from public.clients where org_id=pg_temp.pid(300)),3::bigint,'the owner of the SSO workspace reads its clients');
select pg_temp.act('member of the SSO workspace with a provider session');
select is((select count(*) from public.clients where org_id=pg_temp.pid(300)),3::bigint,'a member with a provider session reads its clients');
select pg_temp.act('member of A (sales) and B (warehouse)');
select is((select count(*) from public.clients where org_id=pg_temp.pid(100)),3::bigint,'a member with sales in A reads the clients of A');
select is((select count(*) from public.clients where org_id=pg_temp.pid(200)),0::bigint,'but with warehouse in B reads none of B');
-- Scheduled posts and audience statistics of the CRM module (KAN-149): only an owner or admin of a workspace that holds the
-- module writes a post, and the delete is limited to drafts.
select pg_temp.act('owner of A');
select is(pg_temp.attempt((pg_temp.write_sql('crm_publishing_jobs',pg_temp.pid(100),'public.crm_publishing_jobs'))[1]),'rows 1','owner of A can create a draft post in A');
select is(pg_temp.attempt((pg_temp.write_sql('crm_publishing_jobs',pg_temp.pid(200),'public.crm_publishing_jobs'))[1]),'error 42501','owner of A cannot create a post in B');
select is(pg_temp.attempt((pg_temp.write_sql('crm_publishing_jobs',pg_temp.pid(100),'public.crm_publishing_jobs'))[3]),'error 42501','owner of A cannot create a post that is already published');
select is(pg_temp.attempt((pg_temp.write_sql('crm_publishing_jobs',pg_temp.pid(100),'public.crm_publishing_jobs'))[4]),'rows 2','owner of A edits the two open posts (draft and queued) of A');
select is(pg_temp.attempt((pg_temp.write_sql('crm_publishing_jobs',pg_temp.pid(100),'public.crm_publishing_jobs'))[7]),'rows 1','owner of A deletes only the draft of A');
select is((select count(*) from public.crm_publishing_jobs),4::bigint,'owner of A reads the four posts of A and none of B or C');
select pg_temp.act('sales member of A');
select is(pg_temp.attempt((pg_temp.write_sql('crm_publishing_jobs',pg_temp.pid(100),'public.crm_publishing_jobs'))[1]),'error 42501','a sales member (not an owner or admin) cannot create a post');
select is(pg_temp.attempt((pg_temp.write_sql('crm_publishing_jobs',pg_temp.pid(100),'public.crm_publishing_jobs'))[7]),'rows 0','and deletes none');
select is((select count(*) from public.crm_publishing_jobs),4::bigint,'but reads the four posts of A');
select is((select count(*) from public.crm_audience_posts),2::bigint,'and the two audience posts');
select pg_temp.act('member without the module (warehouse)');
select is((select count(*) from public.crm_publishing_jobs),0::bigint,'a member without the CRM module reads no post');
select is((select count(*) from public.crm_audience_posts)+(select count(*) from public.crm_audience_snapshots)+(select count(*) from public.crm_audience_sync),0::bigint,'and no audience row');
select pg_temp.act('member of A and SSO workspace C without a session');
select is((select count(*) from public.crm_publishing_jobs where org_id=pg_temp.pid(300)),0::bigint,'a member without a provider session reads no post of the SSO workspace');
select pg_temp.act('owner of the SSO workspace');
select is((select count(*) from public.crm_audience_snapshots),2::bigint,'the owner of the SSO workspace reads its audience snapshots');
-- The notification source policy on rows: each caller reads and updates only the own notifications whose event the policy allows
-- (callers have no INSERT privilege on notifications, so the update is the write the policy decides).
select pg_temp.act('owner of A');
select is((select count(*) from public.notifications),(select count(*) from parity_events),'owner of A reads their notifications, one of each event');
select is(pg_temp.attempt((pg_temp.write_sql('notifications',pg_temp.pid(100),'public.notifications'))[2]),'rows '||(select count(*) from parity_events),'and marks all of them read');
select pg_temp.act('sales member of A');
select is((select count(*) from public.notifications),21::bigint,'a sales member reads 21 of theirs: none of the five owner or admin events, none of the modules their role lacks');
select is(pg_temp.attempt((pg_temp.write_sql('notifications',pg_temp.pid(100),'public.notifications'))[2]),'rows 21','and marks only those read');
select pg_temp.act('member without the module (warehouse)');
select is((select count(*) from public.notifications),17::bigint,'a warehouse member reads 17, none from the CRM module');
select pg_temp.act('view-only role');
select is((select array_agg(event) from public.notifications),array['new_sign_in'],'a role with only the notifications module reads only sign-in alerts');
reset role;

-- Phase 2: the deployment requires TOTP. Every question above is asked again by callers whose assurance differs.
update private.authentication_policy set totp_required=true where singleton;
-- User 1 enrols a TOTP factor; user 6 has none.
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at,secret)
  values(pg_temp.pid(700),pg_temp.pid(1),'totp','verified',now(),now(),'SYNTHETICPARITYFIXTURE');
select * from pg_temp.helper_parity(2);
select * from pg_temp.read_parity(2);
select * from pg_temp.write_parity(2);
select pg_temp.act('owner, TOTP required, enrolled, aal1');
select is(pg_temp.visible_ids('public.clients'),'{}'::text[],'an enrolled owner at aal1 sees nothing when TOTP is required');
select is(pg_temp.attempt((pg_temp.write_sql('clients',pg_temp.pid(100),'public.clients'))[1]),'error 42501','and cannot write');
select pg_temp.act('owner, TOTP required, enrolled, aal2');
select is((select count(*) from public.clients where org_id=pg_temp.pid(100)),3::bigint,'the same owner at aal2 sees the clients of A');
select pg_temp.act('owner, session id that no longer exists');
select is(pg_temp.visible_ids('public.clients'),'{}'::text[],'a revoked session sees nothing');
select pg_temp.act('owner of B, TOTP required, no enrolled factor');
select is(pg_temp.visible_ids('public.clients'),'{}'::text[],'a TOTP-required deployment denies a caller without an enrolled factor');
reset role;
update private.authentication_policy set totp_required=false where singleton;

-- ---------------------------------------------------------------------------------------------
-- 3. Plans: no per-row helper is left in the converted families, and the once-per-statement forms run
--    as InitPlans or hashed subplans.
-- ---------------------------------------------------------------------------------------------
create function pg_temp.plan_text(p_query text) returns text language plpgsql as $$
declare line text; result text:='';
begin
  for line in execute 'explain (costs off) '||p_query loop result:=result||line||E'\n'; end loop;
  return result;
end;
$$;
grant execute on function pg_temp.plan_text(text) to authenticated;
select pg_temp.act('owner of A');
select ok(pg_temp.plan_text('select org_id from public.'||t||' where org_id='||quote_literal(pg_temp.pid(100))) not like
  '%private.has_any_module(%','the plan of '||t||' has no per-row has_any_module call')
  from unnest(array['clients','deals','notifications','activities','saved_views','crm_publishing_jobs','crm_audience_snapshots','crm_audience_posts','crm_audience_sync']) t;
select ok(pg_temp.plan_text('select org_id from public.'||t||' where org_id='||quote_literal(pg_temp.pid(100))) not like
  '%private.has_module_action(%','the plan of '||t||' has no per-row has_module_action call')
  from unnest(array['clients','deals','notifications','activities','saved_views','crm_publishing_jobs','crm_audience_snapshots','crm_audience_posts','crm_audience_sync']) t;
select ok(pg_temp.plan_text('select org_id from public.'||t||' where org_id='||quote_literal(pg_temp.pid(100))) not like
  '%private.is_org_member(%','the plan of '||t||' has no per-row is_org_member call')
  from unnest(array['clients','deals','notifications','activities','saved_views','crm_publishing_jobs','crm_audience_snapshots','crm_audience_posts','crm_audience_sync']) t;
select ok(pg_temp.plan_text('select org_id from public.'||t||' where org_id='||quote_literal(pg_temp.pid(100))) not like
  '%private.workspace_sso_allowed(%','the plan of '||t||' has no per-row workspace_sso_allowed call')
  from unnest(array['clients','deals','notifications','activities','saved_views','crm_publishing_jobs','crm_audience_snapshots','crm_audience_posts','crm_audience_sync']) t;
select ok(pg_temp.plan_text('select id from public.'||t) not like '%private.record_module_name(%' and pg_temp.plan_text('select id from public.'||t) not like '%private.record_module_allowed(%',
  'the plan of '||t||' has no per-row record module call')
  from unnest(array['activities','record_notes','record_attachments','ocr_documents']) t;
select ok(pg_temp.plan_text('select id from public.'||t) like '%record_permission_pairs%','the plan of '||t||' looks (workspace, record type) up once per statement')
  from unnest(array['activities','record_notes','record_attachments','ocr_documents']) t;
select ok(pg_temp.plan_text('select * from public.notifications') not like '%private.notification_source_allowed(%','the plan of notifications has no per-row notification_source_allowed call');
select ok(pg_temp.plan_text('select * from public.notifications') like '%hashed SubPlan%notification_source_pairs%','notifications looks its (workspace, event) pairs up in a hashed subplan');
select ok(pg_temp.plan_text('select id from public.clients') like '%InitPlan%','clients evaluates its helpers in InitPlans');
select ok(pg_temp.plan_text('select id from public.activities') like '%hashed SubPlan%','activities looks its (workspace, module) pairs up in a hashed subplan');
select ok(pg_temp.plan_text('select id from old_clients') like '%private.has_any_module(%','control: the shadow plan still calls the per-row helper, so this check can fail');
select ok(pg_temp.plan_text('select id from old_activities') like '%private.record_module_allowed(%','control: the shadow plan still calls the per-row record helper');
select ok(pg_temp.plan_text('select * from old_notifications') like '%private.notification_source_allowed(%','control: the shadow plan still calls the per-row notification helper');
select ok(pg_temp.plan_text('select * from old_crm_publishing_jobs') like '%private.has_module_action(%','control: the CRM shadow plan still calls the per-row module helper');
reset role;
-- The body of private.sso_blocked_org_ids, planned as a statement of its own with sequential scans discouraged
-- (the fixture tables are tiny): the caller's workspaces are read through the memberships and SSO session indexes by
-- user, and nothing but workspace_sso itself is scanned (its rows are the SSO workspaces, filtered by require_sso).
set local enable_seqscan=off;
select ok((select pg_temp.plan_text(prosrc) from pg_proc where oid='private.sso_blocked_org_ids()'::regprocedure) like '%memberships_user_id%','sso_blocked_org_ids reads the caller''s memberships through an index');
select ok((select pg_temp.plan_text(prosrc) from pg_proc where oid='private.sso_blocked_org_ids()'::regprocedure) like '%workspace_sso_sessions_user_idx%','sso_blocked_org_ids reads the caller''s SSO sessions through an index');
select ok((select pg_temp.plan_text(prosrc) from pg_proc where oid='private.sso_blocked_org_ids()'::regprocedure) not like '%Seq Scan%','sso_blocked_org_ids scans no table');
select ok((select pg_temp.plan_text(prosrc) from pg_proc where oid='private.sso_blocked_org_ids()'::regprocedure) like '%OR (NOT private.workspace_sso_allowed(%','sso_blocked_org_ids asks workspace_sso_allowed only after the untied shortcut');
reset enable_seqscan;
select pg_temp.act('owner of A');
reset role;

-- ---------------------------------------------------------------------------------------------
-- 4. The list of tables whose module comes from the row (private.row_module_tables). module_for_table reads the
--    row only for those, so every other table can pass a constant module in module_view; the audit
--    (db/audit/guardrails.sql) requires the per-row pairs form for the listed tables.
-- ---------------------------------------------------------------------------------------------
create temp table row_probes(probe jsonb);
insert into row_probes select jsonb_build_object(k,v)
  from unnest(array['record_type','entity','kind','module','client_id','deal_id','quote_id','invoice_id','purchase_order_id','status','type','category']) k
  cross join unnest(array['client','deal','quote','invoice','project','vendor','meeting','meeting_intake','finance','deals','receipt','x']) v;
insert into row_probes select jsonb_build_object('record_type',e.enumlabel) from pg_enum e where e.enumtypid='public.record_type'::regtype;
insert into row_probes values('{"entity":"meeting","kind":"meeting_intake"}'),('{"entity":"deal","kind":"deal_summary"}'),
  ('{"quote_id":"q","invoice_id":"i","purchase_order_id":"p"}'),('{"record_type":"client","client_id":"c","deal_id":"d"}'),('{}');
-- Probes taken from the table itself: a key the row can carry is one of its columns.
create function pg_temp.reads_row(p_table text) returns boolean language sql as $$
  select exists(select 1 from row_probes r where private.module_for_table(p_table,r.probe) is distinct from private.module_for_table(p_table,'{}'))
    or exists(select 1 from pg_attribute a cross join unnest(array['client','deal','quote','invoice','vendor','project','finance','deals','clients','receipt','x','1','true']) v
      where a.attrelid=('public.'||p_table)::regclass and a.attnum>0 and not a.attisdropped
        and private.module_for_table(p_table,jsonb_build_object(a.attname,v)) is distinct from private.module_for_table(p_table,'{}'));
$$;
select is((select coalesce(array_agg(c.relname::text order by c.relname::text),'{}')
  from pg_class c where c.relnamespace='public'::regnamespace and c.relkind='r' and pg_temp.reads_row(c.relname::text)),
  array['activities','ai_outputs','document_public_refs','document_sections','ocr_documents','record_attachments','record_notes','saved_views'],
  'exactly the eight listed tables read their module from the row (probes include every column of every table)');
select is((select coalesce(array_agg(x order by x),'{}') from unnest(private.row_module_tables()) x),
  (select coalesce(array_agg(c.relname::text order by c.relname::text),'{}') from pg_class c where c.relnamespace='public'::regnamespace and c.relkind='r' and pg_temp.reads_row(c.relname::text)),
  'the list names exactly the tables that read the row');
select is((select coalesce(array_agg(c.relname::text order by c.relname::text),'{}')
  from pg_policy p join pg_class c on c.oid=p.polrelid
  where p.polname='module_view' and pg_get_expr(p.polqual,p.polrelid) like '%module_access_pairs()%'),
  array['activities','ai_outputs','document_public_refs','document_sections','ocr_documents','record_attachments','record_notes','saved_views'],
  'those eight tables use the per-row module_access_pairs form');
select is((select count(*) from pg_policy p join pg_class c on c.oid=p.polrelid
  where p.polname='module_view' and c.relname::text=any(private.row_module_tables()) and pg_get_expr(p.polqual,p.polrelid) like '%''{}''::jsonb%'),
  0::bigint,'none of them passes a constant module');
select is((select count(*) from pg_policy p join pg_class c on c.oid=p.polrelid
  where p.polname='module_view' and c.relname::text<>all(private.row_module_tables()) and pg_get_expr(p.polqual,p.polrelid) like '%module_access_pairs()%'),
  0::bigint,'no other table pays for the per-row form');
-- A table that is not listed gets the same module whatever the row says: the constant form cannot be fooled.
select is((select count(*) from pg_class c cross join row_probes r
  where c.relnamespace='public'::regnamespace and c.relkind='r' and c.relname::text<>all(private.row_module_tables())
    and private.module_for_table(c.relname::text,r.probe) is distinct from private.module_for_table(c.relname::text,'{}')),0::bigint,
  'a table that is not on the list has one module for every row');

-- ---------------------------------------------------------------------------------------------
-- 5. Grants and function hygiene match the sibling helpers.
-- ---------------------------------------------------------------------------------------------
create temp table new_helpers(signature text);
insert into new_helpers values('private.member_org_ids()'),('private.module_org_ids(text[])'),('private.module_action_org_ids(text,text)'),
  ('private.module_permission_pairs()'),('private.module_access_pairs()'),('private.sso_blocked_org_ids()'),('private.record_permission_pairs()');
select ok(has_function_privilege('authenticated',signature::regprocedure,'execute'),signature||' is callable by authenticated') from new_helpers;
select ok(not has_function_privilege('anon',signature::regprocedure,'execute'),signature||' is not callable by anon') from new_helpers;
select ok(not has_function_privilege('service_role',signature::regprocedure,'execute'),signature||' is not callable by service_role') from new_helpers;
select ok(not exists(select 1 from pg_proc p cross join lateral aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a where p.oid=signature::regprocedure and a.grantee=0),signature||' is not granted to PUBLIC') from new_helpers;
select ok((select prosecdef and proconfig=array['search_path=""'] from pg_proc where oid=signature::regprocedure),signature||' is a definer with an empty search path') from new_helpers;
select ok((select provolatile='s' from pg_proc where oid=signature::regprocedure),signature||' is stable') from new_helpers;
select ok(has_function_privilege('authenticated','private.has_any_module(uuid,text[])','execute'),'the per-row helpers are still available to other callers');
-- The pure helpers. record_module_name pins its search path (so it is not inlined, and no policy calls it per row).
-- record_key_module and row_module_tables carry no SET clause on purpose: PostgreSQL inlines a function only when it
-- has none, and they sit on the per-row path of module_for_table. They reference no object, so there is nothing for
-- a search path to change.
select ok((select provolatile='i' and not prosecdef and proparallel='s' and proconfig=array['search_path=""'] from pg_proc where oid='private.record_module_name(public.record_type)'::regprocedure),'record_module_name is a pure invoker function with an empty search path');
select ok((select provolatile='i' and not prosecdef and proparallel='s' and proconfig is null from pg_proc where oid='private.record_key_module(text)'::regprocedure),'record_key_module is a pure invoker function that PostgreSQL can inline');
select ok((select provolatile='i' and not prosecdef and proparallel='s' and proconfig is null from pg_proc where oid='private.row_module_tables()'::regprocedure),'row_module_tables is a pure invoker function that PostgreSQL can inline');
select ok(has_function_privilege('authenticated','private.record_module_name(public.record_type)','execute') and has_function_privilege('authenticated','private.record_key_module(text)','execute'),'authenticated can call record_module_name, which calls record_key_module as its invoker');
select ok(not has_function_privilege('authenticated','private.row_module_tables()','execute') and not has_function_privilege('anon','private.row_module_tables()','execute') and not has_function_privilege('service_role','private.row_module_tables()','execute'),'row_module_tables is called only by module_for_table, a definer');
select ok(not exists(select 1 from pg_proc p cross join lateral aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a where p.oid in ('private.record_module_name(public.record_type)'::regprocedure,'private.record_key_module(text)'::regprocedure,'private.row_module_tables()'::regprocedure) and a.grantee=0),'the pure helpers are not granted to PUBLIC');
-- module_for_table and record_module_allowed keep the hygiene they had.
select ok((select prosecdef and provolatile='s' and proconfig=array['search_path=""'] from pg_proc where oid='private.module_for_table(text,jsonb)'::regprocedure),'module_for_table is a stable definer with an empty search path');
select ok((select prosecdef and provolatile='s' and proconfig=array['search_path=""'] from pg_proc where oid='private.record_module_allowed(uuid,public.record_type)'::regprocedure),'record_module_allowed is a stable definer with an empty search path');
select ok(has_function_privilege('authenticated','private.module_for_table(text,jsonb)','execute') and not has_function_privilege('anon','private.module_for_table(text,jsonb)','execute') and not has_function_privilege('service_role','private.module_for_table(text,jsonb)','execute'),'module_for_table grants are unchanged');

-- ---------------------------------------------------------------------------------------------
-- 6. Invariant: nothing is left on the per-row form in the converted families, and the conversion is real.
--    A table added later with the old form fails here. Write its policies the way this migration does:
--    org_id = any ((select private.module_org_ids('{module}'::text[]))::uuid[]) and so on.
-- ---------------------------------------------------------------------------------------------
create temp view real_policy as select p.* from pg_policy p where p.polrelid in (select oid from pg_class where relnamespace='public'::regnamespace);
select is((select coalesce(array_agg(c.relname::text||'.'||p.polname order by c.relname::text,p.polname),'{}')
  from real_policy p join pg_class c on c.oid=p.polrelid join pg_namespace n on n.oid=c.relnamespace
  cross join lateral unnest(array[pg_get_expr(p.polqual,p.polrelid),pg_get_expr(p.polwithcheck,p.polrelid)]) e(expr)
  where n.nspname='public' and c.relkind='r' and (
    e.expr ~ '^private\.(has_any_module\(org_id, (''\{|ARRAY\[\s*CASE)|workspace_sso_allowed\(|is_org_member\(org_id\)$|record_module_allowed\()'
    or e.expr ~ '^private\.has_module_action\(org_id, (''[a-z0-9_]+''::text, ''access''::text|private\.module_for_table\()'
    or e.expr ~ '^\(\(record_type IS NULL\) OR private\.record_module_allowed\(')),
  '{}'::text[],'no policy in the converted families calls a per-row helper');
select cmp_ok((select count(*) from real_policy where polname='guardrail_module_read' and pg_get_expr(polqual,polrelid) like '%private.module_org_ids(%'),'>',200::bigint,'guardrail_module_read policies use module_org_ids');
select cmp_ok((select count(*) from real_policy where polname='workspace_sso_session' and pg_get_expr(polqual,polrelid) like '%private.sso_blocked_org_ids()%'),'>',300::bigint,'workspace_sso_session policies use sso_blocked_org_ids');
select cmp_ok((select count(*) from real_policy where polname='module_view' and pg_get_expr(polqual,polrelid) ~ 'module_action_org_ids|module_access_pairs'),'>',250::bigint,'module_view policies use the once-per-statement forms');
select cmp_ok((select count(*) from real_policy where pg_get_expr(polqual,polrelid) like '%private.member_org_ids()%'),'>',80::bigint,'tenant policies use member_org_ids');
select is((select count(*) from real_policy where polname like 'guardrail_module_%' and pg_get_expr(coalesce(polqual,polwithcheck),polrelid) not like '%private.module_org_ids(%'),0::bigint,'every guardrail_module policy was converted');
select is((select count(*) from real_policy p where polname='workspace_sso_session' and polpermissive
    or polname='workspace_sso_session' and polcmd<>'*' or polname='workspace_sso_session' and polroles<>array['authenticated'::regrole::oid]),0::bigint,
  'conversion kept every SSO policy restrictive, for all commands, for authenticated');
select is((select count(*) from real_policy where polname like 'guardrail_module_%' and polpermissive),0::bigint,'conversion kept every guardrail module policy restrictive');
-- No policy calls private.record_module_name per row; the four record-type policies use the (workspace, record type) set.
select is((select count(*) from real_policy where coalesce(pg_get_expr(polqual,polrelid),'')||coalesce(pg_get_expr(polwithcheck,polrelid),'') like '%record_module_name(%'),0::bigint,'no policy calls record_module_name per row');
select is((select coalesce(array_agg(c.relname::text||'.'||p.polname order by c.relname::text,p.polname),'{}')
  from real_policy p join pg_class c on c.oid=p.polrelid where pg_get_expr(p.polqual,p.polrelid) like '%private.record_permission_pairs()%'),
  array['activities.guardrail_record_module','ocr_documents.guardrail_row_module','record_attachments.guardrail_record_module','record_notes.guardrail_record_module'],
  'the four record-type policies look (workspace, record type) pairs up');
select is((select count(*) from real_policy where polname in ('guardrail_record_module','guardrail_row_module') and polpermissive),0::bigint,'they are all restrictive');


select * from finish(true);
rollback;
