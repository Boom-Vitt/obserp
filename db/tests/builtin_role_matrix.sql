-- Item 63: every built-in role with a line in the 29-role matrix (plans/master-erp-crm-ai-rag-implementation-spec.md
-- section 1.1, migration 20261231000100) holds exactly that line, so a grant drift fails CI.
-- R/C/E/A/D are access, create, edit, approve and delete. Beyond its line a role may only hold what is listed here:
-- * ws: the workspace modules no matrix line assigns, which the shell relies on (20261231006396), at the staff level.
-- * the accountant extras that shipped features depend on (see 20261231006396).
-- The owner and admin (exec_platform) hold every module except clinic: patient records are for clinical roles only
-- (PDPA, JCI/HA). technology_ops (IT and AI) holds workflows:RCE only. member, hr, clinic_staff and practitioner have no matrix line;
-- Stock (owner decision 2026-12-07, 20261231091000/091100): the base member role holds no inventory key, so staff
-- see no stock levels; the six manager roles, grp_exec and site_exec hold inventory:R beyond their line (view only).
-- 20261231090300_member_role_no_finance withdraws finance:* from the base member role (finance is for finance roles only);
-- 20261231090400_member_role_no_purchases_quotes withdraws purchases:* and quotes:* from member, withdraws quotes:* from clinic_staff, leaves accountant quotes:RC unchanged, and grants telesale quotes:edit.
-- 20261231098820_staff_hr_own_records withdraws hr:* from the workspace set (ws), member, clinic_staff and practitioner,
-- leaves the accountant hr:access only (plus leave:access and leave:create for its own leave), and gives member leave:access and leave:create for its own leave and payslips
-- and leave:approve for the leave of the people HR assigned to it.
-- 20261231098850_accountant_no_payroll withdraws payroll:* from the accountant (social-security reporting only).
-- 20261231098860_standalone_staff_own_leave gives every job role that already held an auditor-incompatible grant the
-- member's own-leave keys (leave:RCA), since a login may hold one of them without the base member role.
-- 20261231098870_accountant_leave_approve gives the accountant leave:approve, so an accountant HR assigned as manager
-- still decides its reports' leave and overtime.
-- 20261231098900_staff_table_roles cuts the base member role to the owner-approved staff table, caps ws (and,
-- except for the accountant, documents) at that level, lets managers who decide purchases view stock (inventory:R,
-- #996) and lets sales hand leads to telesale (telesale:RC, #1009).
-- 20261231099650 (F6) and 20261231099700 (F7) leave clinic_staff and marketing products:R only; product rows are
-- written by owner and admin, and since F7 by procurement_mgr (products:RCE) in its own organisation.
-- 20261231099750 (G1) keeps view only where row security refuses the save: accountant notes:R (its ws spelled out),
-- accountant, sales and clinic_staff intake:R, crm_manager and marketing templates:R, project_manager okrs:R
-- (db/tests/role_grants_vs_policies.sql). 20261231099800 (G2, owner 2026-12-12) gives buyer and procurement_mgr
-- vendors:RCE in their own organisation and leaves hr and hr_manager organization:R (departments are owner and admin).
-- 20261231100516_workflow_engine gives technology_ops workflows:RCE, ar_claims_acct and acct_manager work:R and notifications:R (they receive
-- discharge work) and adds the six hospital roles that hold only those two.
-- The staff knowledge base (#920, 20261231030000_kb_assistant_rbac.sql) adds catalog capabilities, not module
-- actions: kb:read and kb:ask come with every active membership (my_permissions), so no role holds them; owner
-- and admin hold kb:author, kb:publish and kb:admin, and only the owner kb:audit (separation of duties); the
-- job roles knowledge_author, knowledge_approver and kb_auditor hold exactly one capability each.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.expand(grants text) returns setof text language sql immutable as $$
  select split_part(spec, ':', 1) || ':' || a.action
  from unnest(string_to_array(replace(grants, 'ws',
    'assistant:RCE calendar:RCED chat:RCE company_games:RCE company_world:R dashboard:R drive:RCED '
    'meetings:RCE notes:RCE notifications:RE okrs:R tickets:RCE work:RC'), ' ')) spec
  join (values ('R', 'access'), ('C', 'create'), ('E', 'edit'), ('A', 'approve'), ('D', 'delete')) a(code, action)
    on strpos(split_part(spec, ':', 2), a.code) > 0
$$;

create temporary table expected(role_key text primary key, grants text not null);
insert into expected values
  -- the four original roles with a matrix line, then their relied-upon extras
  ('telesale', 'telesale:RCE clients:RCE deals:RCE quotes:RCE crm_inbox:R ws leave:RCA'),
  ('sales', 'clients:RCE deals:RCE quotes:RCE crm_inbox:RC telesale:RC products:R ws documents:RCE intake:R leave:RCA'),
  ('accountant', 'finance:RCE hospital_finance:RCE reports:R hr:R leave:RCA documents:RCEAD intake:R'
    ' assistant:RCE calendar:RCED chat:RCE company_games:RCE company_world:R dashboard:R drive:RCED'
    ' meetings:RCE notes:R notifications:RE okrs:R tickets:RCE work:RC'
    ' clients:RC quotes:RC expenses:RC finance:AD import:RCEAD audit:RCEAD'
    ' purchases:RCEAD requisitions:RCEAD projects:RCEAD'),
  ('warehouse', 'inventory:RCE requisitions:R purchases:R ws documents:RCE leave:RCA'),
  -- the matrix roles added by 20261231000100
  ('crm_manager', 'crm_inbox:RCEA clients:RCEA deals:RCEA telesale:RCEA quotes:RCEA templates:R reports:R inventory:R'),
  ('contact_center', 'crm_inbox:RCE clients:RCE appointments:RCE tickets:RC'),
  ('longstay_crm', 'longstay:RCE clients:RCE deals:RCE quotes:RCE subscriptions:RCE leave:RCA'),
  ('marketing', 'clients:R deals:R templates:R products:R reports:R leave:RCA'),
  ('acct_manager', 'finance:RCEA hospital_finance:RCEA doctor_fees:RA mixed_vat:RA expenses:RA payroll:RA leave:RCA inventory:R work:R notifications:R'),
  ('ap_accountant', 'finance:RCE expenses:RCE vendors:R purchases:R leave:RCA'),
  ('ar_claims_acct', 'claims:RCE finance:RCE longstay:RCE clients:R leave:RCA work:R notifications:R'),
  ('tax_accountant', 'mixed_vat:RCE finance:RCE reports:R leave:RCA'),
  ('df_specialist', 'doctor_fees:RCE hospital_finance:R leave:RCA'),
  ('treasury_asset', 'finance:RCEA leave:RCA'),
  ('grp_cfo', 'finance:RA hospital_finance:RA doctor_fees:RA mixed_vat:RA claims:RA longstay:RA expenses:RA payroll:RA'
    ' purchases:RA requisitions:RA reports:R audit:R leave:RCA inventory:R'),
  ('procurement_mgr', 'purchases:RCEA requisitions:RA vendors:RCE products:RCE leave:RCA inventory:R'),
  ('buyer', 'purchases:RCE requisitions:R vendors:RCE products:R leave:RCA'),
  ('drug_store', 'pharmacy_stock:RCEA inventory:RCE requisitions:RA leave:RCA'),
  ('production_planner', 'manufacturing:RCEA inventory:R products:R leave:RCA'),
  ('cmms_engineer', 'cmms:RCEA requisitions:RC leave:RCA'),
  ('fleet_helpdesk', 'fleet:RCEA tickets:RCEA'),
  ('pos_clinic_desk', 'pos:RCE clients:RC appointments:RCE clinic:RCE leave:RCA'),
  ('hr_manager', 'hr:RCEA organization:R leave:RCEA rosters:RA payroll:RA learn:RCEA inventory:R'),
  ('payroll_specialist', 'payroll:RCEA leave:RCA rosters:R'),
  ('credentialing', 'credentialing:RCEA hr:R leave:RCA'),
  -- planner (20261231005800): executives plan, department and project leads and requesters read shared plans.
  ('dept_manager', 'requisitions:RCEA leave:RCA rosters:RCEA timesheets:RA expenses:RA planner:R inventory:R'),
  ('dept_requester', 'requisitions:RC leave:RC expenses:RC tickets:RC documents:RC planner:R'),
  ('project_manager', 'projects:RCEA timesheets:RCEA requisitions:RC documents:RCE okrs:R planner:R leave:RCA inventory:R'),
  ('quality_dms', 'dms:RCEA'),
  ('internal_audit', 'finance:R hospital_finance:R doctor_fees:R mixed_vat:R purchases:R inventory:R expenses:R audit:R'),
  ('dpo', 'privacy:RCEA'),
  ('grp_exec', 'dashboard:R reports:R finance:RA requisitions:RA purchases:RA planner:RCE leave:RCA inventory:R'),
  ('site_exec', 'dashboard:R reports:R finance:RA requisitions:RA purchases:RA planner:RCE leave:RCA inventory:R'),
  -- workflow roles (20261231100516): they receive discharge work and nothing else.
  ('ward_nurse', 'work:R notifications:R'), ('ward_head', 'work:R notifications:R'),
  ('pharmacist', 'work:R notifications:R'), ('pharmacy_head', 'work:R notifications:R'),
  ('ipd_billing', 'work:R notifications:R'), ('cashier', 'work:R notifications:R');

select set_eq(
  format('select permission_key from public.role_permissions where role_key = %L', e.role_key),
  format('select pg_temp.expand(%L)', e.grants),
  e.role_key || ' holds exactly its matrix line')
from expected e order by e.role_key;

select set_eq(
  format('select permission_key from public.role_permissions where role_key = %L', r),
  format($$select key from public.permissions where key not like 'clinic:%%' and key not like 'kb:%%'
    union all select unnest(%L::text[])$$, kb),
  r || ' holds every module except clinic, and its KB capabilities')
from (values ('owner', '{kb:admin,kb:audit,kb:author,kb:publish}'), ('admin', '{kb:admin,kb:author,kb:publish}')) v(r, kb);

select set_eq(
  format('select permission_key from public.role_permissions where role_key = %L', r),
  format('values (%L)', kb), r || ' holds only ' || kb)
from (values ('knowledge_author', 'kb:author'), ('knowledge_approver', 'kb:publish'), ('kb_auditor', 'kb:audit')) v(r, kb);

select is_empty($$select 1 from public.role_permissions where permission_key in ('kb:read', 'kb:ask')$$,
  'kb:read and kb:ask are the membership baseline, held by no role');

-- The baseline reaches every active membership and nothing else: a member with no KB role, and one deactivated.
insert into auth.users(id, email, email_confirmed_at) values
  ('c7630000-0000-4000-8000-000000000001', 'synthetic-brm-member@example.invalid', now()),
  ('c7630000-0000-4000-8000-000000000002', 'synthetic-brm-left@example.invalid', now());
insert into public.organizations(id, name, slug) values ('c7630000-0000-4000-8000-000000000010', 'Synthetic role matrix', 'synthetic-role-matrix');
insert into public.memberships(org_id, user_id, role) values
  ('c7630000-0000-4000-8000-000000000010', 'c7630000-0000-4000-8000-000000000001', 'member'),
  ('c7630000-0000-4000-8000-000000000010', 'c7630000-0000-4000-8000-000000000002', 'member');
update public.memberships set deactivated_at = now() where user_id = 'c7630000-0000-4000-8000-000000000002';
create function pg_temp.kb_permissions(p_user uuid) returns text[] language plpgsql as $$
declare out text[];
begin
  perform set_config('request.jwt.claims', json_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', p_user)::text, true);
  set local role authenticated;
  select array(select p from unnest(public.my_permissions('c7630000-0000-4000-8000-000000000010')) p where p like 'kb:%' order by p) into out;
  reset role;
  return out;
end $$;
select is(pg_temp.kb_permissions('c7630000-0000-4000-8000-000000000001'), array['kb:ask', 'kb:read'],
  'an active member holds kb:ask and kb:read and no other KB capability');
select is(pg_temp.kb_permissions('c7630000-0000-4000-8000-000000000002'), '{}'::text[],
  'a deactivated membership holds no KB capability');

select is_empty($$select 1 from public.role_permissions where role_key = 'member' and permission_key like 'inventory:%'$$,
  'the base member role holds no inventory key, so staff see no stock levels');

select set_eq($$select permission_key from public.role_permissions where role_key = 'technology_ops'$$,
  array['workflows:access', 'workflows:create', 'workflows:edit'], 'technology_ops sets up workflows; publishing them stays with owner and admin');

select is_empty($$select 1 from public.role_permissions where role_key = 'member' and permission_key like 'finance:%'$$,
  'the base member role holds no finance grant');

select is_empty($$select 1 from public.role_permissions where role_key = 'member' and permission_key like 'purchases:%'$$,
  'the base member role holds no purchases grant');

select is_empty($$select 1 from public.role_permissions where role_key = 'member' and permission_key like 'quotes:%'$$,
  'the base member role holds no quotes grant');

select is_empty($$select 1 from public.role_permissions where role_key = 'clinic_staff' and permission_key like 'quotes:%'$$,
  'clinic_staff holds no quotes grant');

-- Item 268 (F6): products rows are written by an owner or admin membership (products.tenant_* use
-- private.is_org_staff) and, since F7, by procurement_mgr, so clinic_staff keeps the view it needs for billing
-- and offers no product form.
select set_eq($$select permission_key from public.role_permissions where role_key = 'clinic_staff' and permission_key like 'products:%'$$,
  $$values ('products:access')$$,
  'clinic_staff views products and holds no product create, edit, approve or delete');
select set_eq($$select permission_key from public.role_permissions where role_key = 'marketing' and permission_key like 'products:%'$$,
  $$values ('products:access')$$,
  'marketing views products and holds no product create, edit, approve or delete (F7)');
select set_eq($$select permission_key from public.role_permissions where role_key = 'clinic_staff' and permission_key like 'intake:%'$$,
  $$values ('intake:access')$$,
  'clinic_staff views intake forms and holds no intake create, edit, approve or delete (G1)');

select is_empty($$select 1 from public.role_permissions
    where role_key in ('member', 'clinic_staff', 'practitioner') and permission_key like 'hr:%'$$,
  'member, clinic_staff and practitioner hold no hr grant');

select set_eq($$select permission_key from public.role_permissions where role_key = 'member' and permission_key like 'leave:%'$$,
  $$values ('leave:access'), ('leave:create'), ('leave:approve')$$,
  'the base member role files its own leave and decides only as an assigned manager');

select set_eq($$select role_key, permission_key from public.role_permissions
    where role_key in ('hr', 'clinic_staff', 'practitioner') and permission_key like 'leave:%'$$,
  $$select r, k from unnest(array['hr', 'clinic_staff', 'practitioner']) r,
    unnest(array['leave:access', 'leave:create', 'leave:approve']) k$$,
  'hr, clinic_staff and practitioner held alone file their own leave like member');
select is_empty($$select role_key, permission_key from public.role_permissions
    where role_key in ('internal_audit', 'crm_manager', 'contact_center', 'dpo', 'fleet_helpdesk', 'quality_dms',
      'knowledge_author', 'knowledge_approver', 'kb_auditor') and permission_key like 'leave:%'$$,
  'roles an auditor may still combine with hold no leave grant');

select is_empty($$select 1 from public.role_permissions where role_key = 'member'
    and split_part(permission_key, ':', 1) in ('clients', 'crm_inbox', 'deals', 'telesale')$$,
  'ordinary staff (member) hold no clients, crm_inbox, deals or telesale grant');

select set_eq($$select permission_key from public.role_permissions where role_key = 'member'$$,
  $$select pg_temp.expand('ws documents:RCE expenses:RCEA leave:RCA organization:R projects:R'
    ' requisitions:RCE timesheets:RCE')$$,
  'the base member role holds exactly the owner-approved staff table');

select is_empty($$select permission_key from public.role_permissions
    where role_key in ('accountant', 'clinic_staff', 'hr', 'practitioner', 'sales', 'telesale', 'warehouse')
      and split_part(permission_key, ':', 1) in ('assistant', 'calendar', 'chat', 'company_games', 'company_world',
        'dashboard', 'drive', 'meetings', 'notes', 'notifications', 'okrs', 'tickets', 'work')
    except select pg_temp.expand('ws')$$,
  'job roles carrying the workspace set hold it at the member level only');

select set_eq($$select key from public.roles where org_id is null$$,
  $$select role_key from expected union all values ('owner'), ('admin'), ('technology_ops'), ('member'), ('hr'),
    ('clinic_staff'), ('practitioner'), ('knowledge_author'), ('knowledge_approver'), ('kb_auditor')$$,
  'every built-in role is pinned here or listed as having no matrix line');

select * from finish();
rollback;
