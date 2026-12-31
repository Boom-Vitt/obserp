-- Item 268 (G1): every create/edit grant a built-in role holds must pass the row security of the table the module
-- saves to. For each built-in role, a user holding only that role in a synthetic org tries each mapped module's save
-- (and, where the module edits rows in place, an update of a row of its own) inside a subtransaction that is rolled back.
-- Fails with `role / module / action / table` when the grant says yes and the database says no. The reverse case
-- (the database allows a write the grant does not offer) is printed as a diag note only.
--
-- Modules with a write grant that are not mapped here, and why:
--   cmms, fleet, manufacturing, credentialing, rosters, tickets, subscriptions: saved by the Go ERP parity handlers
--     (/api/v2/erp/*), which check the grant in Go and write as the app role; there is no row security to compare.
--   doctor_fees, pharmacy_stock, hospital_finance, longstay, mixed_vat: hospital workflows in obserpd (handleWorkflow)
--     authorise in Go and write as the app role.
--   appointments: booked through public.clinic_appointment_command (the app role has no direct write on the table).
--   dms, hr, inventory, purchases: the authenticated role holds no insert or update privilege on their tables
--     (dms_document_versions, hr_employee_records, warehouses, purchase_orders), not even for the owner; their saves
--     go through RPCs or obserpd handlers that check private.has_module_action.
--   calendar: reminders are saved by the assistant (public.save_reminder); the calendar page itself only reads.
--   notifications: rows are written by the server; the grant only gates the notification settings.
--   workflows: the five tables are closed to every API role; definer functions check the grant.
--   leave, planner: self-service RPCs that need an allowance and employment period (leave) or a site and team inside
--     the caller's ERP scope (planner); their own pgTAP files cover them and they check private.has_module_action.
--   reports: only owner and admin hold reports:create; save_report_schedule needs a readable report definition.
--   pos: no POS shift save in ui/src or obserpd calls open_pos_shift (grep, 2026-12-12).
--   blueprint, company_world, company_games, dashboard: no saved business rows under the module (canvas, game and
--     layout state are per-user or Go-side).
--   crm_inbox, import, documents, claims, learn, privacy, payroll, records, audit, clinic: saved through command
--     RPCs whose payloads are owned by their own pgTAP files; their grant checks call private.has_module_action,
--     the same keys this file reads.
-- Modules saved through a create-only RPC (expenses, requisitions) are tried for create only, and so are
-- modules whose rows are not edited in place (chat, okrs, work).
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

insert into public.organizations(id, name, slug) values
  ('a1000000-0000-4000-8000-000000000010', 'Synthetic G1 hospital', 'synthetic-g1-home');

create temp table g1_users as
  select r.key as role_key, r.base_role::text as base_role,
    ('a1000000-0000-4000-8000-' || lpad((100 + row_number() over (order by r.key))::text, 12, '0'))::uuid as id
  from public.roles r where r.org_id is null;
insert into auth.users(id, email, email_confirmed_at)
  select id, 'synthetic-g1-' || replace(role_key, '_', '-') || '@example.invalid', now() from g1_users;
insert into public.memberships(org_id, user_id, role)
  select 'a1000000-0000-4000-8000-000000000010', id, base_role::public.role_enum from g1_users;
-- Only that role: drop the base role the membership trigger added for job roles before adding the job role
-- (role separation refuses an auditor that also holds the member role's writes).
delete from public.user_roles ur using g1_users u
  where ur.user_id = u.id and ur.org_id = 'a1000000-0000-4000-8000-000000000010' and ur.role_key <> u.role_key;
insert into public.user_roles(org_id, user_id, role_key)
  select 'a1000000-0000-4000-8000-000000000010', id, role_key from g1_users where role_key <> base_role;

insert into public.clients(id, org_id, name) values
  ('a1000000-0000-4000-8000-000000000020', 'a1000000-0000-4000-8000-000000000010', 'Synthetic G1 client');
-- A client of each user's own, for row-owner CRM roles that may only add deals and quotes to their own clients.
insert into public.clients(org_id, name, owner)
  select 'a1000000-0000-4000-8000-000000000010', 'Synthetic G1 own client', id from g1_users;
insert into public.projects(id, org_id, name) values
  ('a1000000-0000-4000-8000-000000000021', 'a1000000-0000-4000-8000-000000000010', 'Synthetic G1 project');
insert into public.hr_ssf_employees(id, org_id, employee_code, full_name, hire_date) values
  ('a1000000-0000-4000-8000-000000000023', 'a1000000-0000-4000-8000-000000000010', 'G1-0001', 'Synthetic G1 nurse', '2026-01-05');
-- The chat guard wants a member's identity behind a new channel.
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal2',
  'sub', (select id from g1_users where role_key = 'owner'))::text, true);
insert into public.chat_channels(id, org_id, kind, name, created_by) values
  ('a1000000-0000-4000-8000-000000000024', 'a1000000-0000-4000-8000-000000000010', 'public', 'g1-general',
   (select id from g1_users where role_key = 'owner'));
-- obserpd joins every member to the open rooms on first visit (JoinOpenChat).
insert into public.chat_channel_members(org_id, channel_id, user_id)
  select 'a1000000-0000-4000-8000-000000000010', 'a1000000-0000-4000-8000-000000000024', id from g1_users
  on conflict do nothing;
insert into public.vendors(id, org_id, name) values
  ('a1000000-0000-4000-8000-000000000025', 'a1000000-0000-4000-8000-000000000010', 'Synthetic G1 supplier');

-- module -> table, the save the module makes ({org} etc. are filled in below), and the in-place edit of that row.
create temp table g1_map(module text primary key, tbl text not null, ins text not null, upd text);
insert into g1_map values
  ('assistant', 'agent_conversations', $$insert into public.agent_conversations(org_id, user_id, title) values ({org}, auth.uid(), 'G1') returning id$$,
   $$update public.agent_conversations set title = title where id = $1$$),
  ('automation', 'automation_templates', $$insert into public.automation_templates(org_id, name) values ({org}, 'G1 flow') returning id$$,
   $$update public.automation_templates set name = name where id = $1$$),
  ('chat', 'chat_messages', $$insert into public.chat_messages(org_id, channel_id, body, author_id) values ({org}, {channel}, 'G1 hello', auth.uid()) returning id$$, null),
  ('clients', 'clients', $$insert into public.clients(org_id, name, owner) values ({org}, 'G1 client', auth.uid()) returning id$$,
   $$update public.clients set name = name where id = $1$$),
  ('deals', 'deals', $$insert into public.deals(org_id, client_id, title, probability, owner) values ({org}, {own_client}, 'G1 deal', 10, auth.uid()) returning id$$,
   $$update public.deals set title = title where id = $1$$),
  ('drive', 'drive_folders', $$insert into public.drive_folders(org_id, name, created_by) values ({org}, 'G1 folder', auth.uid()) returning id$$,
   $$update public.drive_folders set name = name where id = $1$$),
  ('expenses', 'expense_claims', $$select public.create_expense_claim({org}, 'G1 taxi')$$, null),
  ('finance', 'invoices', $$insert into public.invoices(org_id, client_id, number) values ({org}, {client}, 'G1-INV-1') returning id$$,
   $$update public.invoices set number = number where id = $1$$),
  ('intake', 'lead_forms', $$insert into public.lead_forms(org_id, token, name) values ({org}, repeat('g', 43), 'G1 form') returning id$$,
   $$update public.lead_forms set name = name where id = $1$$),
  ('meetings', 'video_meetings', $$insert into public.video_meetings(org_id, title, scheduled_start, scheduled_end, scheduled_date, organizer_id)
     values ({org}, 'G1 huddle', now() + interval '1 day', now() + interval '1 day 30 minutes', current_date + 1, auth.uid()) returning id$$,
   $$update public.video_meetings set title = title where id = $1$$),
  ('network', 'network_devices', $$insert into public.network_devices(org_id, name, token_hash, created_by)
     values ({org}, 'G1 router', repeat('a', 64), auth.uid()) returning id$$,
   $$update public.network_devices set revoked_at = now() where id = $1$$),
  ('notes', 'knowledge_notes', $$insert into public.knowledge_notes(org_id, slug, title, author_id, updated_by)
     values ({org}, 'g1-note', 'G1 note', auth.uid(), auth.uid()) returning id$$,
   $$update public.knowledge_notes set title = title where id = $1$$),
  ('okrs', 'okr_objectives', $$insert into public.okr_objectives(org_id, title, period_start, period_end, created_by)
     values ({org}, 'G1 objective', '2027-01-01', '2027-03-31', auth.uid()) returning id$$, null),
  ('organization', 'org_departments', $$insert into public.org_departments(org_id, name) values ({org}, 'G1 ward') returning id$$,
   $$update public.org_departments set name = name where id = $1$$),
  ('products', 'products', $$insert into public.products(org_id, sku, name, unit, list_price_satang) values ({org}, 'G1-SKU', 'G1 gloves', 'box', 100) returning id$$,
   $$update public.products set name = name where id = $1$$),
  ('projects', 'projects', $$insert into public.projects(org_id, name) values ({org}, 'G1 project 2') returning id$$,
   $$update public.projects set name = name where id = $1$$),
  ('quotes', 'quotes', $$insert into public.quotes(org_id, client_id, number, owner) values ({org}, {own_client}, 'G1-Q-1', auth.uid()) returning id$$,
   $$update public.quotes set number = number where id = $1$$),
  ('requisitions', 'purchase_requisitions', $$select public.save_purchase_requisition({org}, null, 'G1 gloves', 'ward stock', null, current_date + 7,
     '[{"description": "Exam gloves", "quantity": 1, "unit": "box", "estimated_unit_cost_satang": 100}]'::jsonb)$$, null),
  -- the page and obserpd save calls (telesale:create) and queue moves (telesale:edit); campaigns are admin setup
  ('telesale', 'telesale_calls', $$insert into public.telesale_calls(org_id, agent_id, number) values ({org}, auth.uid(), '0800000001') returning id$$,
   $$update public.telesale_calls set notes = 'G1 note' where id = $1$$),
  ('templates', 'template_categories', $$insert into public.template_categories(org_id, name, slug) values ({org}, 'G1 forms', 'g1-forms') returning id$$,
   $$update public.template_categories set name = name where id = $1$$),
  ('timesheets', 'time_entries', $$insert into public.time_entries(org_id, project_id, user_id, minutes) values ({org}, {project}, auth.uid(), 30) returning id$$,
   $$update public.time_entries set minutes = minutes where id = $1$$),
  ('vendors', 'vendors', $$insert into public.vendors(org_id, name) values ({org}, 'G1 vendor') returning id$$,
   $$update public.vendors set name = name where id = $1$$),
  ('work', 'work_proposals', $$insert into public.work_proposals(org_id, proposed_by, source, title, body)
     values ({org}, auth.uid(), 'member', 'G1 idea', 'Order more gloves') returning id$$, null);
update g1_map set ins = replace(replace(replace(replace(replace(ins,
  '{org}', '''a1000000-0000-4000-8000-000000000010'''), '{client}', '''a1000000-0000-4000-8000-000000000020'''),
  '{project}', '''a1000000-0000-4000-8000-000000000021'''), '{employee}', '''a1000000-0000-4000-8000-000000000023'''),
  '{channel}', '''a1000000-0000-4000-8000-000000000024''');
update g1_map set ins = replace(replace(ins, '{vendor}', '''a1000000-0000-4000-8000-000000000025'''), '{own_client}',
  '(select c.id from public.clients c where c.org_id = ''a1000000-0000-4000-8000-000000000010'' and c.owner = auth.uid())');

-- One attempt as p_user with only the authenticated role; always rolled back. ok | denied: ... | invalid: ...
create function pg_temp.g1_try(p_user uuid, p_ins text, p_upd text) returns text language plpgsql as $$
declare v_id uuid; v_n bigint;
begin
  perform set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', p_user)::text, true);
  if p_upd is not null then
    begin
      execute p_ins into v_id; -- seeded as postgres (bypasses row security) under the user's identity
    exception when others then
      raise exception using errcode = 'P0098', message = sqlstate || ' ' || sqlerrm;
    end;
  end if;
  execute 'set local role authenticated';
  if p_upd is null then execute p_ins; else execute p_upd using v_id; end if;
  get diagnostics v_n = row_count;
  raise exception using errcode = 'P0099', message = v_n::text;
exception when others then
  if sqlstate = 'P0099' then return case when sqlerrm::bigint > 0 then 'ok' else 'denied: no row changed' end; end if;
  if sqlstate = '42501' or sqlerrm like 'Only %' then return 'denied: ' || sqlerrm; end if;
  return 'invalid: ' || case when sqlstate = 'P0098' then 'seed ' else '' end || sqlstate || ' ' || sqlerrm;
end $$;

create temp table g1_res as
  select u.role_key, m.module, a.action, m.tbl,
    exists(select 1 from public.role_permissions p where p.role_key = u.role_key and p.permission_key = m.module || ':access')
      and exists(select 1 from public.role_permissions p where p.role_key = u.role_key and p.permission_key = m.module || ':' || a.action)
      as granted,
    pg_temp.g1_try(u.id, m.ins, case when a.action = 'edit' then m.upd end) as outcome
  from g1_users u cross join g1_map m cross join (values ('create'), ('edit')) a(action)
  where a.action = 'create' or m.upd is not null;

select is_empty($$select role_key || ' / ' || module || ' / ' || action || ' / ' || tbl || '  -- ' || outcome
    from g1_res r where granted and outcome like 'denied%' order by 1$$,
  'every built-in create/edit grant passes the row security of the table it saves to');
select is_empty($$select role_key || ' / ' || module || ' / ' || action || ' / ' || tbl || '  -- ' || outcome
    from g1_res where granted and outcome like 'invalid%' order by 1$$,
  'every granted attempt reaches the row-security check (the templates stay valid)');
select is_empty($$select distinct split_part(p.permission_key, ':', 1)
    from public.role_permissions p join public.roles r on r.key = p.role_key and r.org_id is null
    where split_part(p.permission_key, ':', 2) in ('create', 'edit')
  except select module from g1_map
  except select unnest(array['cmms', 'fleet', 'manufacturing', 'credentialing', 'rosters', 'doctor_fees', 'pharmacy_stock',
    'hospital_finance', 'blueprint', 'company_world', 'company_games', 'dashboard', 'crm_inbox', 'import', 'documents', 'claims',
    'learn', 'privacy', 'payroll', 'records', 'audit', 'clinic', 'tickets', 'subscriptions', 'longstay', 'mixed_vat',
    'appointments', 'notifications', 'leave', 'planner', 'reports', 'pos', 'dms', 'hr', 'inventory', 'purchases', 'calendar', 'workflows'])$$,
  'every module with a built-in create or edit grant is mapped here or listed as unmapped');
select ok((select count(*) from g1_res where granted and module = 'vendors') > 0, 'the sweep tries the vendor saves');

select diag('database allows without a grant: ' || module || ' ' || action || ' (' || tbl || '): '
    || string_agg(role_key, ', ' order by role_key))
  from g1_res where not granted and outcome = 'ok' group by module, action, tbl order by module, action;

-- G2, the owner's rules of 2026-12-12 (item 270), each as a user holding only that role: save a row of the own
-- org, edit it in place and read it back. Steps after the first get the new id as $1; the last step reads.
create function pg_temp.g2_roundtrip(p_role text, p_steps text[]) returns text language plpgsql as $$
declare v_user uuid := (select id from g1_users where role_key = p_role); v_id uuid; v_got text; v_n bigint;
begin
  perform set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', v_user)::text, true);
  execute 'set local role authenticated';
  execute replace(p_steps[1], '{role}', p_role) into v_id;
  for i in 2 .. array_length(p_steps, 1) - 1 loop
    execute p_steps[i] using v_id;
    get diagnostics v_n = row_count;
    if v_n = 0 then raise exception using errcode = 'P0098', message = 'step ' || i || ' changed no row'; end if;
  end loop;
  execute p_steps[array_length(p_steps, 1)] into v_got using v_id;
  raise exception using errcode = 'P0099', message = coalesce(v_got, 'not read back');
exception when others then -- the raise rolls back the role switch along with any rows
  return case when sqlstate = 'P0099' then sqlerrm else 'error: ' || sqlstate || ' ' || sqlerrm end;
end $$;

create temp table g2_steps(rule text primary key, steps text[]);
insert into g2_steps values
  ('vendor', array[
    $$insert into public.vendors(org_id, name, tax_id)
      values ('a1000000-0000-4000-8000-000000000010', 'G2 vendor', '0105536000313') returning id$$,
    $$update public.vendors set name = 'G2 vendor edited', payment_terms_days = 45 where id = $1$$,
    $$select name || ' / ' || tax_id || ' / ' || payment_terms_days from public.vendors where id = $1$$]),
  ('invoice', array[
    $$insert into public.invoices(org_id, client_id, number)
      values ('a1000000-0000-4000-8000-000000000010', 'a1000000-0000-4000-8000-000000000020', 'G2-{role}') returning id$$,
    $$insert into public.invoice_items(org_id, invoice_id, description, quantity, unit_price_satang)
      values ('a1000000-0000-4000-8000-000000000010', $1, 'G2 line', 1, 10000)$$,
    $$update public.invoices set notes = 'G2 edited' where id = $1$$,
    $$update public.invoice_items set description = 'G2 line edited', unit_price_satang = 12000 where invoice_id = $1$$,
    $$select i.status || ' / ' || i.notes || ' / ' || string_agg(l.description || ' ' || l.unit_price_satang, ', ') || ' / ' || i.subtotal_satang
      from public.invoices i join public.invoice_items l on l.invoice_id = i.id where i.id = $1 group by i.id$$]),
  ('department', array[
    $$insert into public.org_departments(org_id, name) values ('a1000000-0000-4000-8000-000000000010', 'G2 ward') returning id$$,
    $$update public.org_departments set name = 'G2 ward edited' where id = $1$$,
    $$select name from public.org_departments where id = $1$$]);

select is(pg_temp.g2_roundtrip(r, (select steps from g2_steps where rule = 'vendor')),
    'G2 vendor edited / xxxxxxxxxx313 / 45', r || ' saves, edits and reads back a vendor with a tax id')
  from unnest(array['procurement_mgr', 'buyer']) r;
select is(pg_temp.g2_roundtrip(r, (select steps from g2_steps where rule = 'invoice')),
    'draft / G2 edited / G2 line edited 12000 / 12000', r || ' saves, edits and reads back a draft invoice with one line')
  from unnest(array['acct_manager', 'ap_accountant', 'ar_claims_acct', 'tax_accountant', 'treasury_asset']) r;
select is(pg_temp.g2_roundtrip(r, (select steps from g2_steps where rule = 'department')),
    'G2 ward edited', r || ' still saves, edits and reads back a department')
  from unnest(array['owner', 'admin']) r;
select matches(pg_temp.g2_roundtrip(r, (select steps from g2_steps where rule = 'department')),
    '^error: 42501', r || ' is refused a department save')
  from unnest(array['hr', 'hr_manager']) r;
-- Nothing else widens: a vendors or finance viewer outside the named roles stays refused.
select matches(pg_temp.g2_roundtrip(r, (select steps from g2_steps where rule = 'vendor')),
    '^error: 42501', r || ' is still refused a vendor save')
  from unnest(array['warehouse', 'ap_accountant', 'member']) r;
select matches(pg_temp.g2_roundtrip(r, (select steps from g2_steps where rule = 'invoice')),
    '^error: 42501', r || ' is still refused an invoice save')
  from unnest(array['member', 'grp_cfo', 'internal_audit']) r;

-- Deletes stay as today: none of the newly allowed roles removes a vendor or an invoice.
create function pg_temp.g2_rows(p_role text, p_sql text) returns text language plpgsql as $$
declare v_n bigint;
begin
  perform set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal2',
    'sub', (select id from g1_users where role_key = p_role))::text, true);
  execute 'set local role authenticated';
  execute p_sql;
  get diagnostics v_n = row_count;
  raise exception using errcode = 'P0099', message = v_n || ' rows';
exception when others then
  return case when sqlstate = 'P0099' then sqlerrm else 'error: ' || sqlstate end;
end $$;
insert into public.invoices(id, org_id, client_id, number) values
  ('a1000000-0000-4000-8000-000000000026', 'a1000000-0000-4000-8000-000000000010', 'a1000000-0000-4000-8000-000000000020', 'G2-DEL');
select ok(pg_temp.g2_rows(r, $$delete from public.vendors where id = 'a1000000-0000-4000-8000-000000000025'$$)
    in ('error: 42501', '0 rows'), r || ' cannot delete a vendor')
  from unnest(array['procurement_mgr', 'buyer']) r;
select ok(pg_temp.g2_rows(r, $$delete from public.invoices where id = 'a1000000-0000-4000-8000-000000000026'$$)
    in ('error: 42501', '0 rows'), r || ' cannot delete an invoice')
  from unnest(array['acct_manager', 'ap_accountant', 'ar_claims_acct', 'tax_accountant', 'treasury_asset']) r;

-- The module actions alone do not widen it: a custom role holding the same finance and vendors actions, without
-- one of the named built-in roles, is refused the saves and the in-place edits.
insert into public.roles(key, name_en, name_th, base_role, position, org_id)
  select 'custom_27a000000001', 'G2 clerk lookalike', 'G2 clerk lookalike', 'member', max(position) + 1,
    'a1000000-0000-4000-8000-000000000010' from public.roles;
insert into public.role_permissions(role_key, permission_key)
  select 'custom_27a000000001', k from unnest(array['finance:access', 'finance:create', 'finance:edit',
    'vendors:access', 'vendors:create', 'vendors:edit']) k;
insert into g1_users values ('custom_27a000000001', 'member', 'a1000000-0000-4000-8000-000000000027');
insert into auth.users(id, email, email_confirmed_at)
  values ('a1000000-0000-4000-8000-000000000027', 'synthetic-g2-lookalike@example.invalid', now());
insert into public.memberships(org_id, user_id, role)
  values ('a1000000-0000-4000-8000-000000000010', 'a1000000-0000-4000-8000-000000000027', 'member');
delete from public.user_roles where user_id = 'a1000000-0000-4000-8000-000000000027';
insert into public.user_roles(org_id, user_id, role_key)
  values ('a1000000-0000-4000-8000-000000000010', 'a1000000-0000-4000-8000-000000000027', 'custom_27a000000001');
select set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal2',
  'sub', 'a1000000-0000-4000-8000-000000000027')::text, true);
select ok(bool_and(private.has_module_action('a1000000-0000-4000-8000-000000000010', m, a)),
    'the lookalike custom role holds finance and vendors create and edit')
  from unnest(array['finance', 'vendors']) m, unnest(array['create', 'edit']) a;
select matches(pg_temp.g2_roundtrip('custom_27a000000001', (select steps from g2_steps where rule = r)),
    '^error: 42501', 'the lookalike custom role is refused ' || t || ' save')
  from (values ('vendor', 'a vendor'), ('invoice', 'an invoice')) v(r, t);
select ok(pg_temp.g2_rows('custom_27a000000001', s) in ('error: 42501', '0 rows'),
    'the lookalike custom role cannot edit ' || t)
  from (values
    ('a vendor', $$update public.vendors set payment_terms_days = 60 where id = 'a1000000-0000-4000-8000-000000000025'$$),
    ('an invoice', $$update public.invoices set notes = 'lookalike' where id = 'a1000000-0000-4000-8000-000000000026'$$)) v(t, s);

-- hr and hr_manager keep the organization view and get no department save in their permissions.
create function pg_temp.g2_perms(p_role text) returns text[] language plpgsql as $$
begin
  perform set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal2',
    'sub', (select id from g1_users where role_key = p_role))::text, true);
  execute 'set local role authenticated';
  raise exception using errcode = 'P0099', message = public.my_permissions('a1000000-0000-4000-8000-000000000010')::text;
exception when others then
  if sqlstate = 'P0099' then return sqlerrm::text[]; end if;
  raise;
end $$;
select is(array(select k from unnest(pg_temp.g2_perms(r)) k where k like 'organization:%' order by k),
    array['organization:access'], r || ' keeps the organization view and has no department save in my_permissions')
  from unnest(array['hr', 'hr_manager']) r;

select * from finish();
rollback;
