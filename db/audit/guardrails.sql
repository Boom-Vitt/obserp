-- Pins of the paired row level security helpers (see "Paired helpers" below). A once-per-statement helper
-- restates what its per-row partner decides (a set-returning form cannot call the per-row helper per row without
-- giving the cost back), so the two can drift. Each member of a family is pinned here by its definition: md5 of
-- the body (with carriage returns removed, so a checkout with CRLF line ends gives the same pin), SECURITY
-- DEFINER, SET options (the search path), volatility and who may EXECUTE it. A change to any member fails the
-- audit until a reviewer has compared the whole family (db/tests/rls_initplan_parity.sql proves the forms
-- agree) and replaced the pins together. db/audit/helper_pins.sql prints these rows for the live database.
-- The 'notification source' family is the same arrangement for the notification_source_access policy:
-- private.notification_source_pairs() restates private.mobile_push_allowed (through notification_source_allowed) as a
-- set of (workspace, event) pairs, reads the event to module mapping from notification_event_permission, and lists the
-- events of notifications_event_check itself; db/tests/rls_initplan_parity.sql proves both forms agree for every
-- caller, workspace and event.
-- The 'session' family is the page-render form of the same gate: session_context() restates the second-step
-- rules of session_assurance_allowed() as a state (assurance_step) and reads the session half from the shared
-- account_session_live() (which also refuses a banned or deleted account for every row security policy);
-- db/tests/session_context.sql proves both forms agree for every kind of caller.
create or replace temp view schema_audit_helper_pins(family,signature,body_md5,secdef,config,volatility,executors) as
values
  ('member','private.is_org_member(uuid)','c59c4ad298056a90b1de7b50075b6dbf','true','search_path=""','s','authenticated'),
  ('member','private.member_org_ids()','ca1278157a00ef7ab73f0d66aa8b6bae','true','search_path=""','s','authenticated'),
  ('member','private.workspace_sso_allowed(uuid)','41aa773da5640a942acd4612734381f6','true','search_path=""','s','authenticated'),
  ('member','private.sso_blocked_org_ids()','52aceded6f0c14172128aef54e4016a7','true','search_path=""','s','authenticated'),
  ('module access','private.has_any_module(uuid,text[])','c8f9af509918e2cf22e0e3e31bd60aaf','true','search_path=""','s','authenticated'),
  ('module access','public.my_permissions(uuid)','e277124e57e58e3c191fb256a21e3d80','true','search_path=""','s','authenticated'),
  ('module access','private.module_org_ids(text[])','d31dd1321d618140b68d75582c3dc2fb','true','search_path=""','s','authenticated'),
  ('module access','private.module_permission_pairs()','78d5743b27bbb41602617eb25533952a','true','search_path=""','s','authenticated'),
  ('module action','private.has_module_action(uuid,text,text)','44cd4174441102191a93736cbfc337a8','true','search_path=""','s','authenticated'),
  ('module action','private.module_action_org_ids(text,text)','72514e7d110e99469b712e9ce63971f0','true','search_path=""','s','authenticated'),
  ('module action','private.module_access_pairs()','ac077322ce30c3c8d8dd60d2144e0b8d','true','search_path=""','s','authenticated'),
  ('record module','private.record_module_allowed(uuid,public.record_type)','98f7e440ecee5fe22008fa4e78eaaf22','true','search_path=""','s','authenticated'),
  ('record module','private.record_module_name(public.record_type)','ac3c31cde6fbd0a3a5d30a68fba759ff','false','search_path=""','i','authenticated'),
  ('record module','private.record_key_module(text)','65c6eeb3a296bd4de03e49fd846cabda','false','','i','authenticated'),
  ('record module','private.record_permission_pairs()','0744d084de5191b9136023e368d851d3','true','search_path=""','s','authenticated'),
  ('module registry','private.module_for_table(text,jsonb)','9a4a5d3ba6e0d4664ef350b5512c8cbf','true','search_path=""','s','authenticated'),
  ('module registry','private.row_module_tables()','cc1bc33af0d0443a861b52a69f81e55f','false','','i',''),
  ('notification source','private.notification_source_allowed(uuid,text)','cc6871c17dc896cb1fb148a655e92304','true','search_path=""','s','authenticated'),
  ('notification source','private.notification_source_pairs()','f037d7b46cd9d2e11ac8c04237c41328','true','search_path=""','s','authenticated'),
  ('notification source','private.mobile_push_allowed(uuid,uuid,text)','61e8ce1b79d9e4cefa09d2a9453fd1d3','true','search_path=""','s',''),
  ('notification source','private.notification_event_permission(text)','64cfd52f1f17a429083965de137aee3f','false','search_path=""','i',''),
  ('session','private.session_assurance_allowed()','b3878d125e4d872e543a86cba385b594','true','search_path=""','s','authenticated'),
  ('session','private.account_session_live()','8c5494b1ed9825d7a15e42c0eb78009a','true','search_path=""','s',''),
  ('session','private.assurance_step(boolean,boolean,boolean,text)','232a4096893c193eda7eb456fff3ed5c','false','search_path=""','i',''),
  ('session','public.session_context(uuid,boolean)','91d0f2a6f1224c4e089f8ad06f784905','true','search_path=""','s','authenticated'),
  ('site scope','private.catalog_site_allows(uuid,text,text,text)','6fd3224fd7e0c293ad741d659fcea8fe','false','search_path=""','s','authenticated'),
  ('site scope','private.site_scope_keys(text,text)','8326e8b6a094563f00ec47f4301da2ea','true','search_path=""','s','authenticated,service_role')
;

-- This view preserves the three-column (schema_name, relation_name, gap) contract.
-- Classifications are checked against the live catalog, not only migration text.
create or replace temp view schema_audit_guardrail_gaps as
select e.schema_name, e.relation_name, 'table has no reviewed guardrail classification' as gap
from schema_audit_rls_exposed e
where e.relkind in ('r','p')
  and not exists(select 1 from private.guardrail_table_rules r where r.schema_name=e.schema_name and r.table_name=e.relation_name)
union all
select r.schema_name,r.table_name,'guardrail classification has no exposed table'
from private.guardrail_table_rules r
where r.schema_name in ('public','graphql_public') and not exists(
  select 1 from schema_audit_rls_exposed e
  where e.schema_name=r.schema_name and e.relation_name=r.table_name and e.relkind in ('r','p'))
union all
select r.schema_name,r.table_name,'session assurance restriction is missing'
from private.guardrail_table_rules r
join schema_audit_rls_exposed e on e.schema_name=r.schema_name and e.relation_name=r.table_name
where not exists(
  select 1 from pg_catalog.pg_policy p where p.polrelid=e.relation_oid and p.polname='guardrail_session'
    and not p.polpermissive and p.polcmd='*'
    and p.polroles=array[(select oid from pg_roles where rolname='authenticated')]
    and pg_get_expr(p.polqual,p.polrelid)='( SELECT private.session_assurance_allowed() AS session_assurance_allowed)'
    and pg_get_expr(p.polwithcheck,p.polrelid)='( SELECT private.session_assurance_allowed() AS session_assurance_allowed)')
union all
-- Every workspace table (an org_id column; organizations by its id) needs the restrictive SSO policy,
-- found from the catalog so a new table cannot miss it. Exempt a table only by naming it in the
-- array below with the reason beside it (and in the mirror check in db/tests/workspace_oidc.sql);
-- no table needs an exemption today.
select e.schema_name,e.relation_name,'workspace SSO restriction is missing'
from schema_audit_rls_exposed e
cross join lateral (select case when e.relation_name='organizations' then 'id' else 'org_id' end as org_column) k
where e.schema_name='public' and e.relkind in ('r','p')
  and e.relation_name <> all('{}'::text[])
  and exists(select 1 from pg_catalog.pg_attribute a where a.attrelid=e.relation_oid and a.attname=k.org_column and not a.attisdropped)
  and not exists(
    select 1 from pg_catalog.pg_policy p where p.polrelid=e.relation_oid and p.polname='workspace_sso_session'
      and not p.polpermissive and p.polcmd='*'
      and p.polroles=array[(select oid from pg_roles where rolname='authenticated')]
      -- Accepted spellings, each applied to both the USING and the WITH CHECK side: the per-row helper call, or
      -- the once-per-statement form from 20261205010000_rls_initplan_helpers.sql (a NULL org stays allowed).
      and (pg_get_expr(p.polqual,p.polrelid),pg_get_expr(p.polwithcheck,p.polrelid)) in (
        (format('private.workspace_sso_allowed(%s)',k.org_column),format('private.workspace_sso_allowed(%s)',k.org_column)),
        (format('((%1$s IS NULL) OR (%1$s <> ALL (( SELECT private.sso_blocked_org_ids() AS sso_blocked_org_ids)::uuid[])))',k.org_column),
         format('((%1$s IS NULL) OR (%1$s <> ALL (( SELECT private.sso_blocked_org_ids() AS sso_blocked_org_ids)::uuid[])))',k.org_column))))
union all
select r.schema_name,r.table_name,format('module %s restriction is missing', action.name)
from private.guardrail_table_rules r
join schema_audit_rls_exposed e on e.schema_name=r.schema_name and e.relation_name=r.table_name
cross join (values('read','r'),('insert','a'),('update','w'),('delete','d')) action(name,command)
where r.access_kind='module' and not exists(
  select 1 from pg_catalog.pg_policy p where p.polrelid=e.relation_oid and p.polname='guardrail_module_'||action.name
    and not p.polpermissive and p.polcmd::text=action.command
    and p.polroles=array[(select oid from pg_roles where rolname='authenticated')]
    -- Each side is the per-row helper call or its once-per-statement form, with exactly the registry's modules.
    and (action.name='insert' or pg_get_expr(p.polqual,p.polrelid) in (
      format('private.has_any_module(org_id, %L::text[])',case when action.name='read' then r.read_modules else r.write_modules end),
      format('(org_id = ANY (( SELECT private.module_org_ids(%L::text[]) AS module_org_ids)::uuid[]))',case when action.name='read' then r.read_modules else r.write_modules end)))
    and (action.name in ('read','delete') or pg_get_expr(p.polwithcheck,p.polrelid) in (
      format('private.has_any_module(org_id, %L::text[])',r.write_modules),
      format('(org_id = ANY (( SELECT private.module_org_ids(%L::text[]) AS module_org_ids)::uuid[]))',r.write_modules))))
union all
select r.schema_name,r.table_name,'server-only table has a permissive access policy'
from private.guardrail_table_rules r
join schema_audit_rls_exposed e on e.schema_name=r.schema_name and e.relation_name=r.table_name
where r.access_kind='server_only' and exists(
  select 1 from pg_catalog.pg_policy p where p.polrelid=e.relation_oid and p.polpermissive
    and (coalesce(pg_get_expr(p.polqual,p.polrelid),'false')<>'false' or coalesce(pg_get_expr(p.polwithcheck,p.polrelid),'false')<>'false'))
union all
select r.schema_name,r.table_name,'guardrail refers to an unknown module'
from private.guardrail_table_rules r
where exists(select 1 from unnest(r.read_modules||r.write_modules) module
  where not exists(select 1 from public.permissions p where p.key=module||':access'))
union all
select e.schema_name,e.relation_name,'polymorphic record module restriction is missing'
from schema_audit_rls_exposed e
where e.schema_name='public' and e.relation_name in ('activities','record_notes','record_attachments') and not exists(
  select 1 from pg_catalog.pg_policy p where p.polrelid=e.relation_oid and p.polname='guardrail_record_module'
    and not p.polpermissive and p.polcmd='*'
    and p.polroles=array[(select oid from pg_roles where rolname='authenticated')]
    -- The per-row helper call, or a once-per-statement lookup: the (workspace, module) pairs of
    -- 20261205010000, or the (workspace, record type) pairs of 20261205020000_rls_initplan_hardening.sql.
    and regexp_replace(pg_get_expr(p.polqual,p.polrelid),'[[:space:]]','','g') in (
      regexp_replace(case when e.relation_name='activities'
        then '((record_type IS NULL) OR private.record_module_allowed(org_id, record_type))'
        else 'private.record_module_allowed(org_id, record_type)' end,'[[:space:]]','','g'),
      regexp_replace(case when e.relation_name='activities'
        then '((record_type IS NULL) OR ((org_id, private.record_module_name(record_type)) IN ( SELECT p.org_id, p.module FROM private.module_permission_pairs() p(org_id, module))))'
        else '((org_id, private.record_module_name(record_type)) IN ( SELECT p.org_id, p.module FROM private.module_permission_pairs() p(org_id, module)))' end,'[[:space:]]','','g'),
      regexp_replace(case when e.relation_name='activities'
        then '((record_type IS NULL) OR ((org_id, record_type) IN ( SELECT p.org_id, p.record_type FROM private.record_permission_pairs() p(org_id, record_type))))'
        else '((org_id, record_type) IN ( SELECT p.org_id, p.record_type FROM private.record_permission_pairs() p(org_id, record_type)))' end,'[[:space:]]','','g'))
    and pg_get_expr(p.polwithcheck,p.polrelid)=pg_get_expr(p.polqual,p.polrelid))
union all
select r.schema_name,r.table_name,'full raw rows require one owning module'
from private.guardrail_table_rules r
where r.access_kind='module' and (r.schema_name<>'public' or r.table_name not in ('ai_outputs','document_sections','document_public_refs','ocr_documents'))
  and (coalesce(cardinality(r.read_modules),0)<>1 or r.read_modules is distinct from r.write_modules)
union all
select e.schema_name,e.relation_name,'row-specific module restriction is missing'
from schema_audit_rls_exposed e
where e.schema_name='public' and e.relation_name in ('ai_outputs','document_sections','document_public_refs','ocr_documents') and not exists(
  select 1 from pg_catalog.pg_policy p where p.polrelid=e.relation_oid and p.polname='guardrail_row_module'
    and not p.polpermissive and p.polcmd='*'
    and p.polroles=array[(select oid from pg_roles where rolname='authenticated')]
    and pg_get_expr(p.polqual,p.polrelid)=pg_get_expr(p.polwithcheck,p.polrelid)
    -- The per-row helper call, or the once-per-statement (workspace, module) lookup over the same module expression.
    and regexp_replace(pg_get_expr(p.polqual,p.polrelid),'[[:space:]]','','g') = any(array[
      regexp_replace(case e.relation_name
      when 'ai_outputs' then $expected$private.has_any_module(org_id, ARRAY[CASE
        WHEN (entity = 'deal'::text) THEN 'deals'::text
        WHEN ((entity = 'meeting'::text) AND (kind = 'meeting_intake'::ai_output_kind)) THEN 'intake'::text
        ELSE NULL::text END])$expected$
      when 'document_sections' then $expected$private.has_any_module(org_id, ARRAY[CASE
        WHEN (quote_id IS NOT NULL) THEN 'quotes'::text
        WHEN (invoice_id IS NOT NULL) THEN 'finance'::text
        WHEN (purchase_order_id IS NOT NULL) THEN 'purchases'::text
        ELSE NULL::text END])$expected$
      when 'document_public_refs' then $expected$private.has_any_module(org_id, ARRAY[CASE kind
        WHEN 'quote'::text THEN 'quotes'::text WHEN 'invoice'::text THEN 'finance'::text
        WHEN 'purchase_order'::text THEN 'purchases'::text WHEN 'receipt'::text THEN 'inventory'::text
        WHEN 'delivery'::text THEN 'inventory'::text ELSE NULL::text END])$expected$
      when 'ocr_documents' then 'private.record_module_allowed(org_id, record_type)'
    end,'[[:space:]]','','g'),
      regexp_replace(case e.relation_name
      when 'ai_outputs' then $expected$((org_id, CASE
        WHEN (entity = 'deal'::text) THEN 'deals'::text
        WHEN ((entity = 'meeting'::text) AND (kind = 'meeting_intake'::ai_output_kind)) THEN 'intake'::text
        ELSE NULL::text END) IN ( SELECT p.org_id, p.module FROM private.module_permission_pairs() p(org_id, module)))$expected$
      when 'document_sections' then $expected$((org_id, CASE
        WHEN (quote_id IS NOT NULL) THEN 'quotes'::text
        WHEN (invoice_id IS NOT NULL) THEN 'finance'::text
        WHEN (purchase_order_id IS NOT NULL) THEN 'purchases'::text
        ELSE NULL::text END) IN ( SELECT p.org_id, p.module FROM private.module_permission_pairs() p(org_id, module)))$expected$
      when 'document_public_refs' then $expected$((org_id, CASE kind
        WHEN 'quote'::text THEN 'quotes'::text WHEN 'invoice'::text THEN 'finance'::text
        WHEN 'purchase_order'::text THEN 'purchases'::text WHEN 'receipt'::text THEN 'inventory'::text
        WHEN 'delivery'::text THEN 'inventory'::text ELSE NULL::text END) IN ( SELECT p.org_id, p.module FROM private.module_permission_pairs() p(org_id, module)))$expected$
      when 'ocr_documents' then '((org_id, private.record_module_name(record_type)) IN ( SELECT p.org_id, p.module FROM private.module_permission_pairs() p(org_id, module)))'
    end,'[[:space:]]','','g'),
      -- ocr_documents carries a record type, so it is looked up in the (workspace, record type) pairs.
      regexp_replace(case e.relation_name
      when 'ocr_documents' then '((org_id, record_type) IN ( SELECT p.org_id, p.record_type FROM private.record_permission_pairs() p(org_id, record_type)))'
    end,'[[:space:]]','','g')]))
union all
-- A table whose module comes from the row is named on private.row_module_tables(), the one list that
-- private.module_for_table also reads (it ignores the row for every other table). Its module_view policy must
-- look the module up for each row, in the private.module_access_pairs() set, and be nothing else: a constant
-- module is the wrong module for most of its rows. Every other table may pass private.module_for_table(table, '{}').
select e.schema_name,e.relation_name,'module_view is missing or does not look up the row''s module in private.module_access_pairs()'
from schema_audit_rls_exposed e
cross join lateral (select format('((org_id, private.module_for_table(%L::text, to_jsonb(%I.*))) IN ( SELECT p.org_id, p.module FROM private.module_access_pairs() p(org_id, module)))',e.relation_name,e.relation_name) as pairs_form) f
where e.schema_name='public' and e.relkind in ('r','p') and e.relation_name=any(private.row_module_tables())
  and not exists(
    select 1 from pg_catalog.pg_policy p where p.polrelid=e.relation_oid and p.polname='module_view'
      and not p.polpermissive and p.polcmd='r'
      and p.polroles=array[(select oid from pg_roles where rolname='authenticated')]
      -- The pairs lookup alone, or (activities only) behind its rows that have no record at all.
      and regexp_replace(pg_get_expr(p.polqual,p.polrelid),'[[:space:]]','','g') = any(array[
        regexp_replace(f.pairs_form,'[[:space:]]','','g'),
        regexp_replace(case when e.relation_name='activities'
          then '(((record_type IS NULL) AND (client_id IS NULL) AND (deal_id IS NULL)) OR '||f.pairs_form||')' end,'[[:space:]]','','g')]))
union all
select 'public',t,'private.row_module_tables() names a relation that does not exist'
from unnest(private.row_module_tables()) t
where not exists(select 1 from schema_audit_rls_exposed e where e.schema_name='public' and e.relation_name=t and e.relkind in ('r','p'))
union all
-- Every other module table (one owning module, not on private.row_module_tables()) reads through a restrictive module_view
-- policy for authenticated that names the module of its registry row. A view policy pointed at another module, widened
-- (an extra OR, a literal true) or dropped is reported here, so the audit does not rely on a database test to notice it.
-- Accepted spellings: the once-per-statement form over the literal module or over private.module_for_table(table, '{}')
-- (the registry must give the rule's module), and the per-row calls those two replaced.
select e.schema_name,e.relation_name,'module view restriction is missing or names another module'
from private.guardrail_table_rules r
join schema_audit_rls_exposed e on e.schema_name=r.schema_name and e.relation_name=r.table_name
where r.access_kind='module' and e.schema_name='public' and e.relkind in ('r','p')
  and r.table_name<>all(private.row_module_tables())
  and cardinality(r.read_modules)=1 and r.read_modules is not distinct from r.write_modules
  and not exists(
    select 1 from pg_catalog.pg_policy p where p.polrelid=e.relation_oid and p.polname='module_view'
      and not p.polpermissive and p.polcmd='r'
      and p.polroles=array[(select oid from pg_roles where rolname='authenticated')]
      and p.polwithcheck is null
      and (
        regexp_replace(pg_get_expr(p.polqual,p.polrelid),'[[:space:]]','','g') = any(array[
          regexp_replace(format('(org_id = ANY (( SELECT private.module_action_org_ids(%L::text, ''access''::text) AS module_action_org_ids)::uuid[]))',r.read_modules[1]),'[[:space:]]','','g'),
          regexp_replace(format('private.has_module_action(org_id, %L::text, ''access''::text)',r.read_modules[1]),'[[:space:]]','','g')])
        or (private.module_for_table(r.table_name,'{}'::jsonb) is not distinct from r.read_modules[1]
          and regexp_replace(pg_get_expr(p.polqual,p.polrelid),'[[:space:]]','','g') = any(array[
            regexp_replace(format('(org_id = ANY (( SELECT private.module_action_org_ids(private.module_for_table(%L::text, ''{}''::jsonb), ''access''::text) AS module_action_org_ids)::uuid[]))',r.table_name),'[[:space:]]','','g'),
            regexp_replace(format('private.has_module_action(org_id, private.module_for_table(%L::text, to_jsonb(%I.*)), ''access''::text)',r.table_name,r.table_name),'[[:space:]]','','g')]))))
union all
-- The notification source policy hides notifications whose source module the caller lacks. Like the SSO and module
-- policies it must be restrictive, for every command, for authenticated, and check written rows as well as read ones.
-- Accepted spellings: the once-per-statement (workspace, event) lookup of 20261208010000_crm_rls_guardrails.sql, or the
-- per-row private.notification_source_allowed call it replaced.
select e.schema_name,e.relation_name,'notification source restriction is missing'
from schema_audit_rls_exposed e
where e.schema_name='public' and e.relation_name='notifications' and e.relkind in ('r','p')
  and not exists(
    select 1 from pg_catalog.pg_policy p where p.polrelid=e.relation_oid and p.polname='notification_source_access'
      and not p.polpermissive and p.polcmd='*'
      and p.polroles=array[(select oid from pg_roles where rolname='authenticated')]
      and (regexp_replace(pg_get_expr(p.polqual,p.polrelid),'[[:space:]]','','g'),regexp_replace(pg_get_expr(p.polwithcheck,p.polrelid),'[[:space:]]','','g')) in (
        (regexp_replace('((org_id, event) IN ( SELECT p.org_id, p.event FROM private.notification_source_pairs() p(org_id, event)))','[[:space:]]','','g'),
         regexp_replace('((org_id, event) IN ( SELECT p.org_id, p.event FROM private.notification_source_pairs() p(org_id, event)))','[[:space:]]','','g')),
        ('private.notification_source_allowed(org_id,event)','private.notification_source_allowed(org_id,event)')))
union all
-- notification_source_pairs lists the events it answers for. notifications_event_check says which events can be stored and
-- notification_event_permission says which module each comes from: an event the list misses is hidden from every caller (the
-- pairs form never returns it) although the per-row form would show it, and an event the map misses is hidden by both. The
-- three sets must be the same. Each is read from the live definition: the constraint text, the unnest(array[...]) list in the
-- pairs function, and every quoted event name in the map (module names there contain a colon, so they never match).
select 'public','notifications',format('notification event sets differ: allowed by notifications_event_check but not listed by notification_source_pairs %s, but not mapped by notification_event_permission %s; listed or mapped but not allowed by the constraint %s',
  array(select unnest(k.events) except select unnest(l.events)),array(select unnest(k.events) except select unnest(m.events)),
  array(select unnest(l.events||m.events) except select unnest(k.events)))
from (select coalesce((select array_agg(distinct x[1] order by x[1]) from pg_catalog.pg_constraint c
    cross join lateral regexp_matches(pg_get_constraintdef(c.oid),'''([a-z][a-z0-9_]*)''::text','g') x
    where c.conrelid=to_regclass('public.notifications') and c.conname='notifications_event_check'),'{}'::text[]) as events) k
cross join (select coalesce((select array_agg(distinct x[1] order by x[1]) from pg_catalog.pg_proc p
    cross join lateral regexp_matches(substring(p.prosrc from 'unnest\(array\[(.*?)\]::text\[\]\)'),'''([a-z][a-z0-9_]*)''','g') x
    where p.oid=to_regprocedure('private.notification_source_pairs()')),'{}'::text[]) as events) l
cross join (select coalesce((select array_agg(distinct x[1] order by x[1]) from pg_catalog.pg_proc p
    cross join lateral regexp_matches(p.prosrc,'''([a-z][a-z0-9_]*)''','g') x
    where p.oid=to_regprocedure('private.notification_event_permission(text)')),'{}'::text[]) as events) m
where k.events is distinct from l.events or k.events is distinct from m.events
union all
-- Paired helpers: the live definition of every helper in schema_audit_helper_pins must be the reviewed one.
select split_part(pin.signature,'.',1),pin.signature,
  format('paired helper definition differs from its reviewed pin; review the %s family (%s) together and re-pin it',pin.family,pin.members)
from (select v.*,string_agg(v.signature,', ') over (partition by v.family) as members from schema_audit_helper_pins v) pin
where not exists(
  select 1 from pg_catalog.pg_proc p
  where p.oid=to_regprocedure(pin.signature)
    and md5(replace(p.prosrc,E'\r',''))=pin.body_md5 and p.prosecdef=pin.secdef::boolean
    and coalesce(array_to_string(p.proconfig,';'),'')=pin.config and p.provolatile=pin.volatility::"char"
    and (select coalesce(string_agg(distinct coalesce(r.rolname,'PUBLIC'),',' order by coalesce(r.rolname,'PUBLIC')),'')
      from aclexplode(coalesce(p.proacl,acldefault('f',p.proowner))) a left join pg_roles r on r.oid=a.grantee
      where a.privilege_type='EXECUTE' and a.grantee<>p.proowner)=pin.executors)
union all
select 'public','org_settings',format('API role %s has raw %s access to sensitive settings column %I',role_name,permission,column_name)
from unnest(array['anon','authenticated']) role_name
cross join unnest(array['cash_balance_satang','monthly_burn_satang','pos_promptpay_kind','pos_promptpay_proxy','pos_promptpay_name']) column_name
cross join unnest(array['SELECT','INSERT','UPDATE']) permission
where has_column_privilege(role_name,'public.org_settings',column_name,permission)

union all
select 'public','org_settings',format('command-only settings column %s permits raw %s to %s',c.attname,p.command,r.rolname)
from pg_catalog.pg_attribute c
cross join (values('INSERT'),('UPDATE')) p(command)
cross join pg_catalog.pg_roles r
where c.attrelid='public.org_settings'::regclass and c.attnum>0 and not c.attisdropped
  and c.attname <> all(array['org_id','public_document_refs_enabled','allow_negative_stock','bill_variance_tolerance_bps','over_receipt_tolerance_percent','purchase_approval_threshold_satang','scheduled_replenishment_enabled','bill_price_tolerance_bps'])
  and r.rolname in ('anon','authenticated')
  and pg_catalog.has_column_privilege(r.oid,c.attrelid,c.attnum,p.command);
