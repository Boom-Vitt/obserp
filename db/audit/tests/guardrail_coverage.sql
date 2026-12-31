begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
\ir ../rls.sql
\ir ../guardrails.sql

select is((select count(*)::int from schema_audit_guardrail_gaps),0,'all exposed app tables have reviewed guardrails');
create table public.guardrail_fixture(id uuid,org_id uuid);
alter table public.guardrail_fixture enable row level security;
create policy tenant_read on public.guardrail_fixture for select to authenticated using(private.is_org_member(org_id));
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='table has no reviewed guardrail classification'),'a new table with ordinary tenant RLS still needs module review');
insert into private.guardrail_table_rules values('public','guardrail_fixture','shared','{}','{}','Synthetic shared bootstrap fixture');
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='session assurance restriction is missing'),'classification cannot hide a missing assurance policy');
create policy guardrail_session on public.guardrail_fixture as restrictive for all to authenticated
 using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
select is((select array_agg(gap) from schema_audit_guardrail_gaps where relation_name='guardrail_fixture'),array['workspace SSO restriction is missing'],'a new workspace table needs the restrictive SSO policy');
create policy workspace_sso_session on public.guardrail_fixture as restrictive for all to authenticated
 using(private.workspace_sso_allowed(org_id)) with check(true);
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='workspace SSO restriction is missing'),'the SSO policy must also check written rows');
alter policy workspace_sso_session on public.guardrail_fixture with check(private.workspace_sso_allowed(org_id));
select is((select count(*)::int from schema_audit_guardrail_gaps where relation_name='guardrail_fixture'),0,'reviewed shared table with assurance is accepted');
update private.guardrail_table_rules set access_kind='module',read_modules=array['clients'],write_modules=array['clients'] where table_name='guardrail_fixture';
select is((select count(*)::int from schema_audit_guardrail_gaps where relation_name='guardrail_fixture'),5,'business tables need distinct read insert update and delete module restrictions, and a module view');
create policy guardrail_module_read on public.guardrail_fixture as restrictive for select to authenticated using(private.has_any_module(org_id,'{clients}'::text[]));
create policy guardrail_module_insert on public.guardrail_fixture as restrictive for insert to authenticated with check(private.has_any_module(org_id,'{clients}'::text[]));
create policy guardrail_module_update on public.guardrail_fixture as restrictive for update to authenticated using(private.has_any_module(org_id,'{clients}'::text[])) with check(private.has_any_module(org_id,'{clients}'::text[]));
create policy guardrail_module_delete on public.guardrail_fixture as restrictive for delete to authenticated using(private.has_any_module(org_id,'{clients}'::text[]));
select is((select array_agg(gap) from schema_audit_guardrail_gaps where relation_name='guardrail_fixture'),array['module view restriction is missing or names another module'],'the four module restrictions are accepted, and only the module view is left');
create policy module_view on public.guardrail_fixture as restrictive for select to authenticated using(private.has_module_action(org_id,'clients'::text,'access'::text));
select is((select count(*)::int from schema_audit_guardrail_gaps where relation_name='guardrail_fixture'),0,'all four module restrictions and the module view are accepted');
alter policy guardrail_module_read on public.guardrail_fixture to anon;
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='module read restriction is missing'),'a restriction on the wrong API role is rejected');
alter policy guardrail_module_read on public.guardrail_fixture to authenticated;
alter policy guardrail_module_update on public.guardrail_fixture with check(true);
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='module update restriction is missing'),'UPDATE must check both the old and destination row');
alter policy guardrail_module_update on public.guardrail_fixture with check(private.has_any_module(org_id,'{clients}'::text[]));
alter policy guardrail_module_read on public.guardrail_fixture using(private.has_any_module(org_id,'{finance}'::text[]));
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='module read restriction is missing'),'policy modules must match the reviewed registry');
alter policy guardrail_module_read on public.guardrail_fixture using(private.has_any_module(org_id,'{clients}'::text[]));
alter policy guardrail_session on public.guardrail_fixture using((select private.session_assurance_allowed()) or true);
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='session assurance restriction is missing'),'mentioning the assurance helper does not hide an unconditional bypass');
alter policy guardrail_session on public.guardrail_fixture using((select private.session_assurance_allowed()));
update private.guardrail_table_rules set read_modules=array['unknown_fixture'] where table_name='guardrail_fixture';
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='guardrail refers to an unknown module'),'unknown module declarations fail the gate');
update private.guardrail_table_rules set access_kind='server_only',read_modules='{}',write_modules='{}' where table_name='guardrail_fixture';
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='server-only table has a permissive access policy'),'a server-only label cannot hide an access policy');
update private.guardrail_table_rules set access_kind='module',read_modules=array['clients','calendar'],write_modules=array['clients'] where table_name='guardrail_fixture';
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='full raw rows require one owning module'),'a read-only calendar lookup cannot open every client column');
alter policy guardrail_row_module on public.document_sections
 using(private.has_any_module(org_id,array['quotes'])) with check(private.has_any_module(org_id,array['quotes']));
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='document_sections' and gap='row-specific module restriction is missing'),'a quote-only helper cannot replace the actual parent-document module check');
drop policy guardrail_row_module on public.document_sections;
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='document_sections' and gap='row-specific module restriction is missing'),'mixed document rows need their individual owning-module restriction');
drop policy guardrail_record_module on public.record_notes;
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='record_notes' and gap='polymorphic record module restriction is missing'),'record timelines cannot drop their per-record module boundary');
-- The once-per-statement forms (db/migrations/20261205010000_rls_initplan_helpers.sql) are accepted exactly as
-- strictly as the per-row calls they replace: same registry modules, same commands, both sides of every check.
update private.guardrail_table_rules set access_kind='module',read_modules=array['clients'],write_modules=array['clients'] where table_name='guardrail_fixture';
select is((select count(*)::int from schema_audit_guardrail_gaps where relation_name='guardrail_fixture'),0,'the per-row forms are still accepted');
alter policy guardrail_module_read on public.guardrail_fixture using(org_id = any ((select private.module_org_ids('{clients}'::text[]))::uuid[]));
alter policy guardrail_module_insert on public.guardrail_fixture with check(org_id = any ((select private.module_org_ids('{clients}'::text[]))::uuid[]));
alter policy guardrail_module_update on public.guardrail_fixture using(org_id = any ((select private.module_org_ids('{clients}'::text[]))::uuid[]))
 with check(org_id = any ((select private.module_org_ids('{clients}'::text[]))::uuid[]));
alter policy guardrail_module_delete on public.guardrail_fixture using(org_id = any ((select private.module_org_ids('{clients}'::text[]))::uuid[]));
alter policy workspace_sso_session on public.guardrail_fixture using(org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))
 with check(org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]));
select is((select count(*)::int from schema_audit_guardrail_gaps where relation_name='guardrail_fixture'),0,'the once-per-statement forms are accepted');
alter policy guardrail_module_read on public.guardrail_fixture using(org_id = any ((select private.module_org_ids('{finance}'::text[]))::uuid[]));
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='module read restriction is missing'),'a once-per-statement read policy for the wrong module is rejected');
alter policy guardrail_module_read on public.guardrail_fixture using(org_id = any ((select private.module_org_ids('{clients}'::text[]))::uuid[]));
alter policy guardrail_module_insert on public.guardrail_fixture with check(org_id = any ((select private.member_org_ids())::uuid[]));
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='module insert restriction is missing'),'a membership-only check does not stand in for a module restriction');
alter policy guardrail_module_insert on public.guardrail_fixture with check(org_id = any ((select private.module_org_ids('{clients}'::text[]))::uuid[]));
alter policy guardrail_module_update on public.guardrail_fixture with check(true);
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='module update restriction is missing'),'a once-per-statement UPDATE must still check the destination row');
alter policy guardrail_module_update on public.guardrail_fixture with check(org_id = any ((select private.module_org_ids('{clients}'::text[]))::uuid[]));
alter policy guardrail_module_delete on public.guardrail_fixture using(org_id = any ((select private.module_action_org_ids('clients','delete'))::uuid[]));
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='module delete restriction is missing'),'only the registry module helper satisfies a module restriction');
alter policy guardrail_module_delete on public.guardrail_fixture using(org_id = any ((select private.module_org_ids('{clients}'::text[]))::uuid[]));
select is((select count(*)::int from schema_audit_guardrail_gaps where relation_name='guardrail_fixture'),0,'restored once-per-statement policies are accepted again');
alter policy workspace_sso_session on public.guardrail_fixture with check(true);
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='workspace SSO restriction is missing'),'the once-per-statement SSO policy must also check written rows');
alter policy workspace_sso_session on public.guardrail_fixture
 using(org_id <> all ((select private.sso_blocked_org_ids())::uuid[])) with check(org_id <> all ((select private.sso_blocked_org_ids())::uuid[]));
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='guardrail_fixture' and gap='workspace SSO restriction is missing'),'an SSO policy without the NULL-org allowance is not an accepted spelling');
alter policy workspace_sso_session on public.guardrail_fixture using(org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]))
 with check(org_id is null or org_id <> all ((select private.sso_blocked_org_ids())::uuid[]));
select is((select count(*)::int from schema_audit_guardrail_gaps where relation_name='guardrail_fixture'),0,'the fixture is clean again');
create policy guardrail_record_module on public.record_notes as restrictive for all to authenticated
 using((org_id, private.record_module_name(record_type)) in (select p.org_id, p.module from private.module_access_pairs() p))
 with check((org_id, private.record_module_name(record_type)) in (select p.org_id, p.module from private.module_access_pairs() p));
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='record_notes' and gap='polymorphic record module restriction is missing'),'record timelines need the permission pairs, not the action pairs');
alter policy guardrail_record_module on public.record_notes
 using((org_id, private.record_module_name(record_type)) in (select p.org_id, p.module from private.module_permission_pairs() p))
 with check((org_id, private.record_module_name(record_type)) in (select p.org_id, p.module from private.module_permission_pairs() p));
select ok(not exists(select 1 from schema_audit_guardrail_gaps where relation_name='record_notes' and gap='polymorphic record module restriction is missing'),'the once-per-statement record module lookup is accepted');
create policy guardrail_row_module on public.document_sections as restrictive for all to authenticated
 using((org_id, 'quotes'::text) in (select p.org_id, p.module from private.module_permission_pairs() p))
 with check((org_id, 'quotes'::text) in (select p.org_id, p.module from private.module_permission_pairs() p));
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='document_sections' and gap='row-specific module restriction is missing'),'a once-per-statement lookup of one fixed module cannot replace the parent-document module check');
alter policy guardrail_row_module on public.document_sections
 using((org_id, case when quote_id is not null then 'quotes' when invoice_id is not null then 'finance' when purchase_order_id is not null then 'purchases' else null::text end) in (select p.org_id, p.module from private.module_permission_pairs() p))
 with check((org_id, case when quote_id is not null then 'quotes' when invoice_id is not null then 'finance' when purchase_order_id is not null then 'purchases' else null::text end) in (select p.org_id, p.module from private.module_permission_pairs() p));
select ok(not exists(select 1 from schema_audit_guardrail_gaps where relation_name='document_sections' and gap='row-specific module restriction is missing'),'the once-per-statement parent-document module lookup is accepted');

-- ---------------------------------------------------------------------------------------------
-- Paired helpers and the row-module list (db/migrations/20261205020000_rls_initplan_hardening.sql).
-- Each drift below is made inside a sub-transaction that is rolled back, and the result is the list of
-- relations the audit reports for it.
-- ---------------------------------------------------------------------------------------------
create function pg_temp.audit_after(p_sql text,p_like text default '%') returns text language plpgsql as $$
declare found text;
begin
  begin
    execute p_sql;
    select coalesce(string_agg(g.relation_name,', ' order by g.relation_name),'') into found
    from schema_audit_guardrail_gaps g where g.gap like p_like;
    raise exception using errcode='P0099',message=found;
  exception when sqlstate 'P0099' then return sqlerrm;
  end;
end;
$$;
create function pg_temp.exec_ddl(p_sql text) returns void language plpgsql as $$
begin
  execute p_sql;
end;
$$;
create function pg_temp.audit_gap_text(p_sql text,p_like text default '%') returns text language plpgsql as $$
declare found text;
begin
  begin
    execute p_sql;
    select coalesce(string_agg(g.gap,E'\n' order by g.relation_name),'') into found
    from schema_audit_guardrail_gaps g where g.gap like p_like;
    raise exception using errcode='P0099',message=found;
  exception when sqlstate 'P0099' then return sqlerrm;
  end;
end;
$$;

select is((select count(*)::int from schema_audit_helper_pins),27,'twenty-seven paired helpers are pinned');
select is((select count(*)::int from schema_audit_helper_pins p where to_regprocedure(p.signature) is null),0,'every pinned helper exists');
select is(pg_temp.audit_after('select 1','paired helper%'),'','the live helpers match their pins');
-- Re-creating a helper with the same definition changes nothing the pin sees.
select is(pg_temp.audit_after(format('%s',pg_get_functiondef('private.is_org_member(uuid)'::regprocedure)),'paired helper%'),'','re-creating a helper unchanged passes');
-- Every pinned helper, every kind of drift: exactly that helper is reported.
select is(pg_temp.audit_after(replace(pg_get_functiondef(to_regprocedure(p.signature)),'$function$','$function$ /* drift */'),'paired helper%'),p.signature,p.signature||': a changed body fails its pin')
  from schema_audit_helper_pins p order by p.signature;
select is(pg_temp.audit_after(format('alter function %s %s',p.signature,case when p.secdef='true' then 'security invoker' else 'security definer' end),'paired helper%'),p.signature,p.signature||': a changed SECURITY setting fails its pin')
  from schema_audit_helper_pins p order by p.signature;
select is(pg_temp.audit_after(format('alter function %s set search_path to public',p.signature),'paired helper%'),p.signature,p.signature||': a changed search path fails its pin')
  from schema_audit_helper_pins p order by p.signature;
select is(pg_temp.audit_after(format('alter function %s %s',p.signature,case when p.volatility='v' then 'stable' else 'volatile' end),'paired helper%'),p.signature,p.signature||': a changed volatility fails its pin')
  from schema_audit_helper_pins p order by p.signature;
select is(pg_temp.audit_after(format('grant execute on function %s to anon',p.signature),'paired helper%'),p.signature,p.signature||': a grant to anon fails its pin')
  from schema_audit_helper_pins p order by p.signature;
select is(pg_temp.audit_after(format('grant execute on function %s to public',p.signature),'paired helper%'),p.signature,p.signature||': a grant to PUBLIC fails its pin')
  from schema_audit_helper_pins p order by p.signature;
select is(pg_temp.audit_after(format('revoke execute on function %s from authenticated',p.signature),'paired helper%'),p.signature,p.signature||': a revoked grant fails its pin')
  from schema_audit_helper_pins p where p.executors='authenticated' order by p.signature;
select is(pg_temp.audit_after('alter function private.record_permission_pairs() rename to record_permission_pairs_moved','paired helper%'),'private.record_permission_pairs()','a renamed helper fails its pin');
-- A drift names the whole family, so the reviewer compares every form.
select ok(position('private.member_org_ids()' in pg_temp.audit_gap_text($q$create or replace function private.is_org_member(target_org uuid) returns boolean language sql stable security definer set search_path='' as $f$ select true $f$$q$,'paired helper%'))>0
  and position('member family' in pg_temp.audit_gap_text($q$create or replace function private.is_org_member(target_org uuid) returns boolean language sql stable security definer set search_path='' as $f$ select true $f$$q$,'paired helper%'))>0,
  'a changed per-row helper names its once-per-statement partner');
select ok(position('private.is_org_member(uuid)' in pg_temp.audit_gap_text($q$create or replace function private.member_org_ids() returns uuid[] language sql stable security definer set search_path='' as $f$ select '{}'::uuid[] $f$$q$,'paired helper%'))>0,
  'a changed once-per-statement helper names its per-row partner');
select is(pg_temp.audit_after($q$create or replace function private.record_key_module(p_key text) returns text language sql immutable parallel safe as $f$ select case p_key when 'client' then 'deals' else null end $f$$q$,'paired helper%'),'private.record_key_module(text)','a changed record type mapping fails its pin');

-- The row-module list: a table on it must look its module up per row, and nothing else.
select is((select array_agg(x order by x) from unnest(private.row_module_tables()) x),array['activities','ai_outputs','document_public_refs','document_sections','ocr_documents','record_attachments','record_notes','saved_views'],'the row-module list is the eight known tables');
select is(pg_temp.audit_after('select 1','module_view%'),'','every table on the list looks its module up per row');
select is(pg_temp.audit_after($q$alter policy module_view on public.saved_views using (org_id = any ((select private.module_action_org_ids(private.module_for_table('saved_views'::text,'{}'::jsonb),'access'::text))::uuid[]))$q$,'module_view%'),'saved_views','a row-dependent table on the constant form fails the audit');
select is(pg_temp.audit_after($q$alter policy module_view on public.record_notes using (org_id = any ((select private.module_action_org_ids('clients'::text,'access'::text))::uuid[]))$q$,'module_view%'),'record_notes','a row-dependent table on a fixed module fails the audit');
select is(pg_temp.audit_after($q$alter policy module_view on public.record_attachments using (private.has_module_action(org_id,private.module_for_table('record_attachments'::text,to_jsonb(record_attachments.*)),'access'::text))$q$,'module_view%'),'record_attachments','the per-row helper call is not the pairs form');
select is(pg_temp.audit_after($q$alter policy module_view on public.ai_outputs using ((org_id, private.module_for_table('ai_outputs'::text,to_jsonb(ai_outputs.*))) in (select p.org_id,p.module from private.module_access_pairs() p) or true)$q$,'module_view%'),'ai_outputs','the pairs form with a bypass beside it fails the audit');
select is(pg_temp.audit_after('drop policy module_view on public.document_sections','module_view%'),'document_sections','a row-dependent table without module_view fails the audit');
select is(pg_temp.audit_after($q$alter policy module_view on public.ocr_documents using ((org_id, private.module_for_table('ocr_documents'::text,to_jsonb(ocr_documents.*))) in (select p.org_id,p.module from private.module_permission_pairs() p))$q$,'module_view%'),'ocr_documents','the permission pairs are not the action pairs');
select is(pg_temp.audit_after($q$alter policy module_view on public.document_public_refs to authenticated, anon$q$,'module_view%'),'document_public_refs','a policy that also names another role fails the audit');
-- The list drives the audit: a table added to it must be on the pairs form, and a name that is no table is reported.
select is(pg_temp.audit_after($q$create or replace function private.row_module_tables() returns text[] language sql immutable parallel safe as $f$ select array['activities','ai_outputs','document_public_refs','document_sections','ocr_documents','record_attachments','record_notes','saved_views','clients']::text[] $f$$q$,'module_view%'),'clients','a table added to the list must move to the pairs form');
select is(pg_temp.audit_after($q$create or replace function private.row_module_tables() returns text[] language sql immutable parallel safe as $f$ select array['activities','ai_outputs','document_public_refs','document_sections','ocr_documents','record_attachments','record_notes','saved_views','no_such_table']::text[] $f$$q$,'private.row_module_tables()%'),'no_such_table','a name on the list that is not a table is reported');
-- And the list drives private.module_for_table: it reads the row only for a table on it.
select is(private.module_for_table('clients','{"record_type":"deal"}'),'clients','a table off the list ignores the row');
select is(private.module_for_table('activities','{"record_type":"deal"}'),'deals','a table on the list reads it');
create function pg_temp.module_with_list(p_list text,p_table text,p_row jsonb) returns text language plpgsql as $$
declare found text;
begin
  begin
    execute format('create or replace function private.row_module_tables() returns text[] language sql immutable parallel safe as $f$ select %L::text[] $f$',p_list);
    found:=coalesce(private.module_for_table(p_table,p_row),'(null)');
    raise exception using errcode='P0099',message=found;
  exception when sqlstate 'P0099' then return sqlerrm;
  end;
end;
$$;
select is(pg_temp.module_with_list('{}','activities','{"record_type":"deal"}'),'(null)','a table taken off the list is answered without the row, so a stale constant policy cannot be fooled by it');
select is(pg_temp.module_with_list('{activities,clients}','clients','{"record_type":"deal"}'),'(null)','a table put on the list before its row branch is written has no module, which denies (fails closed)');

-- The (workspace, record type) lookup that replaced record_module_name in four policies is accepted exactly as strictly.
select is(pg_temp.audit_after($q$alter policy guardrail_record_module on public.record_notes using ((org_id, record_type) in (select p.org_id, p.record_type from private.record_permission_pairs() p) or true) with check ((org_id, record_type) in (select p.org_id, p.record_type from private.record_permission_pairs() p))$q$,'polymorphic record module%'),'record_notes','a record lookup with a bypass beside it fails the audit');
select is(pg_temp.audit_after($q$alter policy guardrail_record_module on public.record_attachments using ((org_id, record_type) in (select p.org_id, p.record_type from private.record_permission_pairs() p)) with check (true)$q$,'polymorphic record module%'),'record_attachments','a record lookup that does not check the written row fails the audit');
select is(pg_temp.audit_after($q$alter policy guardrail_record_module on public.activities using (record_type is null or (org_id, record_type) in (select p.org_id, p.record_type from private.record_permission_pairs() p)) with check (record_type is null or (org_id, record_type) in (select p.org_id, p.record_type from private.record_permission_pairs() p))$q$,'polymorphic record module%'),'','the activities spelling without parentheses is the same expression');
select is(pg_temp.audit_after($q$alter policy guardrail_row_module on public.ocr_documents using ((org_id, record_type) in (select p.org_id, p.record_type from private.record_permission_pairs() p) or true) with check ((org_id, record_type) in (select p.org_id, p.record_type from private.record_permission_pairs() p))$q$,'row-specific module%'),'ocr_documents','a row-specific lookup with a bypass beside it fails the audit');

-- The shared record type mapping: every record type gives one answer through every form.
select is((select count(*)::int from pg_enum e where e.enumtypid='public.record_type'::regtype and private.record_module_name(e.enumlabel::public.record_type) is distinct from private.record_key_module(e.enumlabel)),0,'record_module_name is the shared mapping');
select is((select count(*)::int from pg_enum e where e.enumtypid='public.record_type'::regtype
    and private.module_for_table('record_notes',jsonb_build_object('record_type',e.enumlabel)) is distinct from coalesce(private.record_key_module(e.enumlabel),'calendar')),0,'module_for_table uses the shared mapping for every record type');
select is(private.module_for_table('document_public_refs','{"kind":"receipt"}'),'inventory','module_for_table answers the document kind receipt itself');
select is(private.module_for_table('document_public_refs','{"kind":"delivery"}'),'inventory','and the document kind delivery');
-- The mapping answers for record types only. The keys it maps are exactly the record_type labels that have a module:
-- a key that is not a label (the document kinds, junk) maps to nothing, so no later migration can make a new enum
-- label start to be allowed by record_module_allowed through a mapping that was already there.
select is((select coalesce(array_agg(k order by k),'{}') from unnest(array['client','deal','quote','invoice','project','subscription','vendor','purchase_order','expense_claim',
    'receipt','delivery','contact','ticket','product','document','x','','CLIENT']) k where private.record_key_module(k) is not null),
  (select coalesce(array_agg(e.enumlabel::text order by e.enumlabel::text),'{}') from pg_enum e where e.enumtypid='public.record_type'::regtype and private.record_key_module(e.enumlabel) is not null),
  'record_key_module maps only record_type labels');
select is((select count(*)::int from pg_enum e where e.enumtypid='public.record_type'::regtype and private.record_key_module(e.enumlabel) is null),0,'every record_type label has a module');

grant select on public.org_settings to authenticated;
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='org_settings' and gap like '%raw SELECT%'),'table-wide SELECT cannot reopen sensitive settings columns');
revoke select on public.org_settings from authenticated;
grant update(cash_balance_satang) on public.org_settings to authenticated;
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='org_settings' and gap like '%raw UPDATE%'),'literal money PATCH privileges fail the audit');
revoke update(cash_balance_satang) on public.org_settings from authenticated;
grant insert(monthly_burn_satang) on public.org_settings to public;
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='org_settings' and gap like '%raw INSERT%'),'PUBLIC money privileges are detected through the effective API roles');
revoke insert(monthly_burn_satang) on public.org_settings from public;
grant update(lock_date) on public.org_settings to authenticated;
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='org_settings' and gap like 'command-only settings column lock_date%'),'safe metadata grants cannot reopen audited lock-date commands');
revoke update(lock_date) on public.org_settings from authenticated;
create role synthetic_financial_settings_reader;
grant select(cash_balance_satang) on public.org_settings to synthetic_financial_settings_reader;
grant synthetic_financial_settings_reader to authenticated;
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='org_settings' and gap like '%raw SELECT%'),'inherited-role money privileges also fail the audit');
grant select(pos_promptpay_proxy) on public.org_settings to authenticated;
select ok(exists(select 1 from schema_audit_guardrail_gaps where relation_name='org_settings' and gap like '%pos_promptpay_proxy%'),'POS recipient SELECT cannot be reopened by a column grant');

-- ---------------------------------------------------------------------------------------------
-- The policies that use the helpers (20261208010000_crm_rls_guardrails.sql and its follow-up): the module view of every
-- module table, the notification source policy, and the event sets behind it. Each weakening is made in a sub-transaction
-- that is rolled back; the result is the list of relations the audit reports.
-- ---------------------------------------------------------------------------------------------
select is(pg_temp.audit_after('select 1','module view%'),'','every module table has a module view that names its registry module');
select is(pg_temp.audit_after('select 1','notification%'),'','the notification source policy and its event sets are accepted');
select cmp_ok((select count(*) from private.guardrail_table_rules r where r.access_kind='module' and r.schema_name='public' and r.table_name<>all(private.row_module_tables()) and cardinality(r.read_modules)=1 and r.table_name<>'guardrail_fixture'),'>',200::bigint,'the module view rule looks at more than 200 tables, so a clean result is not vacuous');

select is(pg_temp.audit_after($q$alter policy module_view on public.crm_publishing_jobs using (org_id = any ((select private.module_action_org_ids('finance'::text,'access'::text))::uuid[]))$q$,'module view%'),'crm_publishing_jobs','a CRM module view pointed at another module fails the audit');
select is(pg_temp.audit_after($q$alter policy module_view on public.crm_audience_posts using (true)$q$,'module view%'),'crm_audience_posts','a module view that is always true fails the audit');
select is(pg_temp.audit_after($q$alter policy module_view on public.crm_publishing_jobs using ((org_id = any ((select private.module_action_org_ids('crm_inbox'::text,'access'::text))::uuid[])) or true)$q$,'module view%'),'crm_publishing_jobs','a module view with a bypass beside it fails the audit');
select is(pg_temp.audit_after($q$drop policy module_view on public.crm_audience_snapshots$q$,'module view%'),'crm_audience_snapshots','a dropped module view fails the audit');
select is(pg_temp.audit_after($q$alter policy module_view on public.crm_publishing_jobs to anon$q$,'module view%'),'crm_publishing_jobs','a module view for the wrong API role fails the audit');
select is(pg_temp.audit_after($q$alter policy module_view on public.clients using (org_id = any ((select private.module_action_org_ids('deals'::text,'access'::text))::uuid[]))$q$,'module view%'),'clients','a registry-form table whose view names another module fails the audit');
select is(pg_temp.audit_after($q$alter policy module_view on public.clients using (org_id = any ((select private.module_action_org_ids(private.module_for_table('deals'::text,'{}'::jsonb),'access'::text))::uuid[]))$q$,'module view%'),'clients','a registry call that names another table fails the audit');
select is(pg_temp.audit_after($q$update private.guardrail_table_rules set read_modules='{finance}',write_modules='{finance}' where table_name='clients'$q$,'module view%'),'clients','a registry module that no longer matches the rule fails the audit');
select is(pg_temp.audit_after($q$update private.guardrail_table_rules set read_modules='{finance}',write_modules='{finance}' where table_name='crm_audience_sync'$q$,'module view%'),'crm_audience_sync','a literal module view that no longer matches the rule fails the audit');
select is(pg_temp.audit_after($q$alter policy module_view on public.crm_publishing_jobs using (private.has_module_action(org_id,'crm_inbox'::text,'access'::text))$q$,'module view%'),'','the per-row spelling of the same module is still accepted');
select is(pg_temp.audit_after($q$alter policy module_view on public.crm_publishing_jobs using (private.has_module_action(org_id,'finance'::text,'access'::text))$q$,'module view%'),'crm_publishing_jobs','the per-row spelling for another module is not');

select is(pg_temp.audit_after($q$alter policy notification_source_access on public.notifications using (true) with check (true)$q$,'notification source%'),'notifications','an always-true notification source policy fails the audit');
select is(pg_temp.audit_after($q$alter policy notification_source_access on public.notifications using (true)$q$,'notification source%'),'notifications','a notification source policy that stops filtering reads fails the audit');
select is(pg_temp.audit_after($q$alter policy notification_source_access on public.notifications with check (true)$q$,'notification source%'),'notifications','a notification source policy that stops checking written rows fails the audit');
select is(pg_temp.audit_after($q$drop policy notification_source_access on public.notifications$q$,'notification source%'),'notifications','a dropped notification source policy fails the audit');
select is(pg_temp.audit_after($q$alter policy notification_source_access on public.notifications to anon$q$,'notification source%'),'notifications','a notification source policy for the wrong API role fails the audit');
select is(pg_temp.audit_after($q$alter policy notification_source_access on public.notifications using ((org_id, event) in (select p.org_id, p.event from private.notification_source_pairs() p) or true) with check ((org_id, event) in (select p.org_id, p.event from private.notification_source_pairs() p))$q$,'notification source%'),'notifications','a notification source lookup with a bypass beside it fails the audit');
select is(pg_temp.audit_after($q$drop policy notification_source_access on public.notifications; create policy notification_source_access on public.notifications as permissive for all to authenticated using (private.notification_source_allowed(org_id,event)) with check (private.notification_source_allowed(org_id,event))$q$,'notification source%'),'notifications','a permissive notification source policy fails the audit');
select is(pg_temp.audit_after($q$drop policy notification_source_access on public.notifications; create policy notification_source_access on public.notifications as restrictive for select to authenticated using (private.notification_source_allowed(org_id,event))$q$,'notification source%'),'notifications','a notification source policy for reads only fails the audit');
select is(pg_temp.audit_after($q$alter policy notification_source_access on public.notifications using (private.notification_source_allowed(org_id,event)) with check (private.notification_source_allowed(org_id,event))$q$,'notification source%'),'','the per-row spelling of the notification source policy is still accepted');

-- notifications_event_check, notification_source_pairs and notification_event_permission name the same events.
create function pg_temp.add_notification_event(p_event text) returns void language plpgsql as $$
declare events text[];
begin
  select array_agg(m[1]) into events from pg_constraint c cross join lateral regexp_matches(pg_get_constraintdef(c.oid),'''([a-z][a-z0-9_]*)''::text','g') m
  where c.conrelid='public.notifications'::regclass and c.conname='notifications_event_check';
  execute 'alter table public.notifications drop constraint notifications_event_check, add constraint notifications_event_check check (event = any (array['
    ||(select string_agg(quote_literal(e),',') from unnest(array_append(events,p_event)) e)||']))';
end;
$$;
select is((select count(*) from pg_constraint c cross join lateral regexp_matches(pg_get_constraintdef(c.oid),'''([a-z][a-z0-9_]*)''::text','g') m
  where c.conrelid='public.notifications'::regclass and c.conname='notifications_event_check'),29::bigint,'the audit reads the 29 events of notifications_event_check');
select is(pg_temp.audit_after($q$select pg_temp.add_notification_event('zz_new_event')$q$,'notification event sets%'),'notifications','an event added to the constraint alone fails the audit');
select is(pg_temp.audit_after($q$select pg_temp.add_notification_event('zz_new_event');
  select 1 from (select pg_temp.exec_ddl(replace(pg_get_functiondef('private.notification_event_permission(text)'::regprocedure),'(''work_approval_requested'',''work_assigned'',''work_queued'',''work_late'',''work_cancelled'',''work_moved'')','(''work_approval_requested'',''work_assigned'',''work_queued'',''work_late'',''work_cancelled'',''work_moved'',''zz_new_event'')'))) x$q$,'notification event sets%'),'notifications','an event in the constraint and the permission map but not in the helper list fails the audit');
select is(pg_temp.audit_after($q$select pg_temp.add_notification_event('zz_new_event');
  select 1 from (select pg_temp.exec_ddl(replace(pg_get_functiondef('private.notification_event_permission(text)'::regprocedure),'(''work_approval_requested'',''work_assigned'',''work_queued'',''work_late'',''work_cancelled'',''work_moved'')','(''work_approval_requested'',''work_assigned'',''work_queued'',''work_late'',''work_cancelled'',''work_moved'',''zz_new_event'')'))) x;
  select 1 from (select pg_temp.exec_ddl(replace(pg_get_functiondef('private.notification_source_pairs()'::regprocedure),'''work_assigned'',''work_queued'',''work_late'',''work_cancelled'',''work_moved'']','''work_assigned'',''work_queued'',''work_late'',''work_cancelled'',''work_moved'',''zz_new_event'']'))) y$q$,'notification event sets%'),'','the same event added to all three is accepted by this row (the pins still require the family to be re-pinned)');
select is(pg_temp.audit_after($q$select pg_temp.exec_ddl(replace(pg_get_functiondef('private.notification_source_pairs()'::regprocedure),',''work_moved'']',']'))$q$,'notification event sets%'),'notifications','an event dropped from the helper list fails the audit');
select is(pg_temp.audit_after($q$select pg_temp.exec_ddl(replace(pg_get_functiondef('private.notification_event_permission(text)'::regprocedure),'(''work_approval_requested'',''work_assigned'',''work_queued'',''work_late'',''work_cancelled'',''work_moved'')','(''work_approval_requested'')'))$q$,'notification event sets%'),'notifications','an event dropped from the permission map fails the audit');
select is(pg_temp.audit_after($q$select pg_temp.exec_ddl(replace(pg_get_functiondef('private.notification_event_permission(text)'::regprocedure),'(''work_approval_requested'',''work_assigned'',''work_queued'',''work_late'',''work_cancelled'',''work_moved'')','(''work_approval_requested'',''work_assigned'',''work_queued'',''work_late'',''work_cancelled'',''work_moved'',''zz_extra'')'))$q$,'notification event sets%'),'notifications','an event mapped but not allowed by the constraint fails the audit');

select * from finish(true);
rollback;
