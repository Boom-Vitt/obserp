-- Prints the rows of the pin list in db/audit/guardrails.sql ("Paired helpers") for the live database.
-- Run it after a reviewed change to any helper of a family, compare every member of the family with its
-- partners (db/tests/rls_initplan_parity.sql), and paste the output over the old rows (the last row has no comma).
-- Usage: psql -X -At -U postgres -d postgres -f db/audit/helper_pins.sql
select format('  (%L,%L,%L,%L,%L,%L,%L),', f.family, f.signature, md5(replace(p.prosrc,E'\r','')), p.prosecdef::text, coalesce(array_to_string(p.proconfig,';'),''), p.provolatile::text,
  (select coalesce(string_agg(distinct coalesce(r.rolname,'PUBLIC'), ',' order by coalesce(r.rolname,'PUBLIC')),'')
   from aclexplode(coalesce(p.proacl, acldefault('f', p.proowner))) a left join pg_roles r on r.oid=a.grantee
   where a.privilege_type='EXECUTE' and a.grantee <> p.proowner))
from (values
 ('member','private.is_org_member(uuid)'),('member','private.member_org_ids()'),('member','private.workspace_sso_allowed(uuid)'),('member','private.sso_blocked_org_ids()'),
 ('module access','private.has_any_module(uuid,text[])'),('module access','public.my_permissions(uuid)'),('module access','private.module_org_ids(text[])'),('module access','private.module_permission_pairs()'),
 ('module action','private.has_module_action(uuid,text,text)'),('module action','private.module_action_org_ids(text,text)'),('module action','private.module_access_pairs()'),
 ('record module','private.record_module_allowed(uuid,public.record_type)'),('record module','private.record_module_name(public.record_type)'),('record module','private.record_key_module(text)'),('record module','private.record_permission_pairs()'),
 ('module registry','private.module_for_table(text,jsonb)'),('module registry','private.row_module_tables()'),
 ('notification source','private.notification_source_allowed(uuid,text)'),('notification source','private.notification_source_pairs()'),('notification source','private.mobile_push_allowed(uuid,uuid,text)'),('notification source','private.notification_event_permission(text)'),
 ('session','private.session_assurance_allowed()'),('session','private.account_session_live()'),('session','private.assurance_step(boolean,boolean,boolean,text)'),('session','public.session_context(uuid,boolean)'),
 ('site scope','private.catalog_site_allows(uuid,text,text,text)'),('site scope','private.site_scope_keys(text,text)')
) f(family,signature) join pg_proc p on p.oid = to_regprocedure(f.signature);
