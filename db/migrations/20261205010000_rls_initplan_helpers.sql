-- Perf F1 (docs/perf/BASELINE.md): row level security must not call a helper once per row.
--
-- Cause, measured with EXPLAIN (ANALYZE) as the authenticated demo owner: the policies below called
-- STABLE SECURITY DEFINER helpers with the row's org_id, so a read of N rows ran is_org_member,
-- workspace_sso_allowed, has_any_module and has_module_action (and, inside them, session_assurance_allowed
-- and my_permissions) N times each. Cost grew about 0.6 ms per scanned row (2.5 s for 4,000 rows).
--
-- Fix: "which workspaces may this caller use, and for which module" does not depend on the row. Each new
-- helper answers it once and the policy compares the row with the answer:
--   org_id = any ((select private.module_org_ids('{clients}'::text[]))::uuid[])
-- PostgreSQL plans the uncorrelated scalar subquery as an InitPlan, so it runs at most once per statement
-- (and not at all if no row is reached). Where the module comes from the row (activities, saved_views, ...),
-- the policy still derives the module per row, which is a cheap CASE, and looks the (org, module) pair up in
-- a once-per-statement set instead of calling a helper that reads the permission tables.
--
-- Who may see or write which row does not change. Every helper is defined from the same tables and
-- conditions as the per-row helper it replaces (private.member_org_ids is the one place "member" is
-- spelled out, and the others are built on it), and supabase/tests/rls_initplan_parity.sql compares each
-- new form with the old one over a fixture matrix. The per-row helpers stay: functions and other policies
-- still use them.

-- Workspaces where private.is_org_member(org) is true for the caller.
-- workspace_sso_allowed(org) is "no require_sso binding, or owner, or a valid provider session". The first
-- test is repeated here so the function (whose body is planned afresh on every statement, about 0.2 ms) is
-- called only for a workspace that requires SSO. `A or f(x)` where f(x) = `A or more` is f(x).
create function private.member_org_ids()
returns uuid[] language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(m.org_id), '{}'::uuid[])
  from public.memberships m
  where m.user_id = (select auth.uid()) and m.deactivated_at is null
    and (select private.session_assurance_allowed())
    and (not exists (select 1 from public.workspace_sso w where w.org_id = m.org_id and w.require_sso)
      or private.workspace_sso_allowed(m.org_id));
$$;
revoke all on function private.member_org_ids() from public,anon,service_role;
grant execute on function private.member_org_ids() to authenticated;

-- Workspaces where private.has_any_module(org, p_modules) is true for the caller.
-- It reads the same rows as public.my_permissions (user_roles joined to role_permissions).
create function private.module_org_ids(p_modules text[])
returns uuid[] language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(o.org_id), '{}'::uuid[])
  from unnest(private.member_org_ids()) o(org_id)
  where exists (
    select 1 from public.user_roles ur join public.role_permissions rp on rp.role_key = ur.role_key
    where ur.org_id = o.org_id and ur.user_id = (select auth.uid())
      and rp.permission_key = any (select module || ':access' from unnest(p_modules) module));
$$;
revoke all on function private.module_org_ids(text[]) from public,anon,service_role;
grant execute on function private.module_org_ids(text[]) to authenticated;

-- Workspaces where private.has_module_action(org, p_module, p_action) is true for the caller.
-- It reads the same rows as has_module_action (roles joined: a system role or this workspace's own role).
create function private.module_action_org_ids(p_module text, p_action text)
returns uuid[] language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(o.org_id), '{}'::uuid[])
  from unnest(private.member_org_ids()) o(org_id)
  where p_action in ('access','create','edit','approve','delete')
    and exists (
      select 1 from public.user_roles ur join public.roles r on r.key = ur.role_key
        join public.role_permissions rp on rp.role_key = ur.role_key
      where ur.org_id = o.org_id and ur.user_id = (select auth.uid()) and (r.org_id is null or r.org_id = o.org_id)
        and rp.permission_key = p_module || ':access')
    and exists (
      select 1 from public.user_roles ur join public.roles r on r.key = ur.role_key
        join public.role_permissions rp on rp.role_key = ur.role_key
      where ur.org_id = o.org_id and ur.user_id = (select auth.uid()) and (r.org_id is null or r.org_id = o.org_id)
        and rp.permission_key = p_module || ':' || p_action);
$$;
revoke all on function private.module_action_org_ids(text,text) from public,anon,service_role;
grant execute on function private.module_action_org_ids(text,text) to authenticated;
comment on function private.module_action_org_ids(text,text) is
  'Per-statement form of private.has_module_action. A module_view policy passes private.module_for_table(table, ''{}'') for a table whose module does not depend on the row. The eight tables that do (activities, ai_outputs, document_public_refs, document_sections, ocr_documents, record_attachments, record_notes, saved_views) use private.module_access_pairs instead. supabase/tests/rls_initplan_parity.sql fails if another table starts to depend on the row.';

-- (workspace, module) pairs where has_any_module(org, array[module]) is true for the caller.
create function private.module_permission_pairs()
returns table(org_id uuid, module text) language sql stable security definer set search_path = '' rows 20 as $$
  select distinct o.org_id, left(rp.permission_key, -7)
  from unnest(private.member_org_ids()) o(org_id)
    join public.user_roles ur on ur.org_id = o.org_id and ur.user_id = (select auth.uid())
    join public.role_permissions rp on rp.role_key = ur.role_key
  where right(rp.permission_key, 7) = ':access';
$$;
revoke all on function private.module_permission_pairs() from public,anon,service_role;
grant execute on function private.module_permission_pairs() to authenticated;

-- (workspace, module) pairs where has_module_action(org, module, 'access') is true for the caller.
create function private.module_access_pairs()
returns table(org_id uuid, module text) language sql stable security definer set search_path = '' rows 20 as $$
  select distinct o.org_id, left(rp.permission_key, -7)
  from unnest(private.member_org_ids()) o(org_id)
    join public.user_roles ur on ur.org_id = o.org_id and ur.user_id = (select auth.uid())
    join public.roles r on r.key = ur.role_key and (r.org_id is null or r.org_id = o.org_id)
    join public.role_permissions rp on rp.role_key = ur.role_key
  where right(rp.permission_key, 7) = ':access';
$$;
revoke all on function private.module_access_pairs() from public,anon,service_role;
grant execute on function private.module_access_pairs() to authenticated;

-- Workspaces where private.workspace_sso_allowed(org) is false for the caller. That function is true for
-- every workspace without a require_sso binding, so the denied side is the finite one: only workspaces with
-- a binding can appear here, and the original function decides each of them.
create function private.sso_blocked_org_ids()
returns uuid[] language sql stable security definer set search_path = '' as $$
  select coalesce(array_agg(w.org_id), '{}'::uuid[])
  from public.workspace_sso w
  where w.require_sso and not private.workspace_sso_allowed(w.org_id);
$$;
revoke all on function private.sso_blocked_org_ids() from public,anon,service_role;
grant execute on function private.sso_blocked_org_ids() to authenticated;

-- The module a record type belongs to, as private.record_module_allowed spells it. Pure, so the planner
-- can inline it into the policy.
create function private.record_module_name(p_type public.record_type)
returns text language sql immutable parallel safe as $$
  select case p_type
    when 'client' then 'clients' when 'deal' then 'deals' when 'quote' then 'quotes'
    when 'invoice' then 'finance' when 'project' then 'projects' when 'subscription' then 'finance'
    when 'vendor' then 'vendors' when 'purchase_order' then 'purchases' when 'expense_claim' then 'expenses'
    else null end;
$$;
revoke all on function private.record_module_name(public.record_type) from public,anon,service_role;
grant execute on function private.record_module_name(public.record_type) to authenticated;

-- Rewrites one policy expression (as pg_get_expr prints it) from the per-row form to the per-statement
-- form. Only an exact match is rewritten; anything else returns null and is left alone.
create function pg_temp.initplan_rewrite(p_expr text, p_relation text, p_column text, p_not_null boolean)
returns text language plpgsql as $$
declare
  mods text; module text; module_case text;
  permission_pairs constant text := '(select p.org_id, p.module from private.module_permission_pairs() p)';
  access_pairs constant text := '(select p.org_id, p.module from private.module_access_pairs() p)';
  row_module_view text := format('private.has_module_action(org_id, private.module_for_table(%L::text, to_jsonb(%I.*)), ''access''::text)', p_relation, p_relation);
  row_dependent constant text[] := array['activities','ai_outputs','document_public_refs','document_sections','ocr_documents','record_attachments','record_notes','saved_views'];
begin
  if p_expr is null then return null; end if;
  -- Workspace SSO restriction. workspace_sso_allowed(NULL) is true, so a NULL org stays allowed.
  if p_expr = format('private.workspace_sso_allowed(%s)', p_column) then
    return format('(%1$s is null or %1$s <> all ((select private.sso_blocked_org_ids())::uuid[]))', p_column);
  end if;
  -- Every other form is false for a NULL org, while an ANY or IN test is NULL there; all policy positions
  -- below (top level, AND, OR) treat NULL as false. A nullable org column is left alone anyway.
  if p_column <> 'org_id' or not p_not_null then return null; end if;

  if p_expr ~ '^private\.has_any_module\(org_id, ''\{[a-z0-9_]+(,[a-z0-9_]+)*\}''::text\[\]\)$' then
    mods := substring(p_expr from '''(\{[^'']+\})''');
    return format('org_id = any ((select private.module_org_ids(%L::text[]))::uuid[])', mods);
  end if;
  if p_expr = 'private.is_org_member(org_id)' then
    return 'org_id = any ((select private.member_org_ids())::uuid[])';
  end if;
  if p_expr = '(private.is_org_member(org_id) AND (recipient_id = ( SELECT auth.uid() AS uid)))' then
    return '(org_id = any ((select private.member_org_ids())::uuid[])) and recipient_id = (select auth.uid())';
  end if;
  if p_expr = '((user_id = ( SELECT auth.uid() AS uid)) AND private.is_org_member(org_id))' then
    return 'user_id = (select auth.uid()) and (org_id = any ((select private.member_org_ids())::uuid[]))';
  end if;
  module := substring(p_expr from '^private\.has_module_action\(org_id, ''([a-z0-9_]+)''::text, ''access''::text\)$');
  if module is not null then
    return format('org_id = any ((select private.module_action_org_ids(%L::text, ''access''::text))::uuid[])', module);
  end if;

  -- module_view. The module is still read from private.module_for_table, so the guardrail registry stays
  -- the single source of truth.
  if p_expr = row_module_view then
    if p_relation <> all (row_dependent) then
      return format('org_id = any ((select private.module_action_org_ids(private.module_for_table(%L::text, ''{}''::jsonb), ''access''::text))::uuid[])', p_relation);
    end if;
    return format('(org_id, private.module_for_table(%L::text, to_jsonb(%I.*))) in %s', p_relation, p_relation, access_pairs);
  end if;
  if p_relation = 'activities' and p_expr = '(((record_type IS NULL) AND (client_id IS NULL) AND (deal_id IS NULL)) OR ' || row_module_view || ')' then
    return format('(record_type is null and client_id is null and deal_id is null) or (org_id, private.module_for_table(%L::text, to_jsonb(%I.*))) in %s', p_relation, p_relation, access_pairs);
  end if;

  -- guardrail_record_module and guardrail_row_module: the module comes from the row.
  if p_expr = 'private.record_module_allowed(org_id, record_type)' then
    return format('(org_id, private.record_module_name(record_type)) in %s', permission_pairs);
  end if;
  if p_expr = '((record_type IS NULL) OR private.record_module_allowed(org_id, record_type))' then
    return format('record_type is null or (org_id, private.record_module_name(record_type)) in %s', permission_pairs);
  end if;
  module_case := substring(p_expr from '^private\.has_any_module\(org_id, ARRAY\[\s*(CASE.*END)\s*\]\)$');
  if module_case is not null and p_relation = any (array['ai_outputs','document_public_refs','document_sections']) then
    return format('(org_id, (%s)) in %s', module_case, permission_pairs);
  end if;
  return null;
end;
$$;

do $$
declare
  p record; new_using text; new_check text; rewritten integer := 0; remaining integer; probe jsonb; module_alone text;
  -- Keys that private.module_for_table reads from the row today. A table that is rewritten to a constant
  -- module must give the same module for all of them.
  probes constant jsonb[] := array[
    '{"record_type":"client","client_id":"c","deal_id":"d"}', '{"entity":"deal","kind":"deal_summary"}',
    '{"entity":"meeting","kind":"meeting_intake"}', '{"module":"deals"}', '{"module":"finance"}',
    '{"quote_id":"q","invoice_id":"i","purchase_order_id":"p"}', '{"kind":"quote"}', '{"kind":"receipt"}',
    '{"record_type":"expense_claim"}', '{"record_type":"invoice"}']::jsonb[];
begin
  for p in
    select pol.polname, c.relname, pg_get_expr(pol.polqual, pol.polrelid) as using_expr,
      pg_get_expr(pol.polwithcheck, pol.polrelid) as check_expr,
      case when c.relname = 'organizations' then 'id' else 'org_id' end as org_column,
      coalesce((select a.attnotnull from pg_attribute a where a.attrelid = c.oid and not a.attisdropped
        and a.attname = case when c.relname = 'organizations' then 'id' else 'org_id' end), false) as not_null
    from pg_policy pol join pg_class c on c.oid = pol.polrelid join pg_namespace n on n.oid = c.relnamespace
    where n.nspname = 'public' and c.relkind = 'r'
    order by c.relname, pol.polname
  loop
    new_using := pg_temp.initplan_rewrite(p.using_expr, p.relname, p.org_column, p.not_null);
    new_check := pg_temp.initplan_rewrite(p.check_expr, p.relname, p.org_column, p.not_null);
    if new_using is null and new_check is null then continue; end if;
    if new_using like '%module_for_table(%, ''{}''::jsonb)%' then
      module_alone := private.module_for_table(p.relname, '{}'::jsonb);
      foreach probe in array probes loop
        if private.module_for_table(p.relname, probe) is distinct from module_alone then
          raise exception 'module_for_table(%, %) depends on the row; it needs a per-row policy', p.relname, probe;
        end if;
      end loop;
    end if;
    execute format('alter policy %I on public.%I%s%s', p.polname, p.relname,
      case when new_using is not null then format(' using (%s)', new_using) else '' end,
      case when new_check is not null then format(' with check (%s)', new_check) else '' end);
    rewritten := rewritten + 1;
  end loop;

  -- Nothing in the families above may be left on the per-row form.
  select count(*) into remaining
  from pg_policy pol join pg_class c on c.oid = pol.polrelid join pg_namespace n on n.oid = c.relnamespace
  cross join lateral unnest(array[pg_get_expr(pol.polqual, pol.polrelid), pg_get_expr(pol.polwithcheck, pol.polrelid)]) e(expr)
  where n.nspname = 'public' and c.relkind = 'r' and (
    e.expr ~ '^private\.(has_any_module\(org_id, (''\{|ARRAY\[\s*CASE)|workspace_sso_allowed\(|is_org_member\(org_id\)$|record_module_allowed\()'
    or e.expr ~ '^private\.has_module_action\(org_id, (''[a-z0-9_]+''::text, ''access''::text|private\.module_for_table\()'
    or e.expr ~ '^\(\(record_type IS NULL\) OR private\.record_module_allowed\(');
  if remaining <> 0 then
    raise exception '% policy expressions still call a per-row helper in a family this migration rewrites', remaining;
  end if;
  raise notice 'rls initplan: % policies rewritten', rewritten;
end;
$$;

drop function pg_temp.initplan_rewrite(text, text, text, boolean);
