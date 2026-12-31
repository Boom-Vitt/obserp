-- Item 184 (G1, G2): the base member role holds exactly the owner-approved staff table, and the job roles that
-- carry the workspace set (ws) hold it at the same level, so adding a job role never widens a staff module.
-- * member: the staff table (#1029's member row), work:create (own pending proposals only, work_proposals_insert),
--   plus leave:approve and expenses:approve, which still decide only
--   for the people HR assigned (20261231098820; transition_expense_claim refuses everyone else, owner included).
--   Everything else (CRM, stock, automation, import, reports, vendors, products, project editing) belongs to the
--   job roles that own it.
-- * accountant, clinic_staff, hr, practitioner, sales, telesale, warehouse: the workspace modules and (except the
--   accountant, whose finance documents need approve and delete) documents capped at the member level: no
--   approve or delete in chat, notes, meetings or tickets, no broadcast notifications, view-only org modules.
-- * managers who decide purchase and requisition work view stock (#996); sales hands leads to telesale (#1009).
-- Delta against the current rows; inserts are idempotent and deletes only remove.
begin;
alter table public.role_permissions disable trigger guard_role_permissions;

create temporary table staff_table(permission_key text primary key) on commit drop;
insert into staff_table
select m || ':' || a
from (values
  ('assistant', 'access create edit'), ('chat', 'access create edit'), ('documents', 'access create edit'),
  ('meetings', 'access create edit'), ('notes', 'access create edit'), ('requisitions', 'access create edit'),
  ('tickets', 'access create edit'), ('timesheets', 'access create edit'), ('expenses', 'access create edit approve'),
  ('company_games', 'access create edit'), ('calendar', 'access create edit delete'),
  ('drive', 'access create edit delete'), ('leave', 'access create approve'), ('notifications', 'access edit'),
  ('company_world', 'access'), ('dashboard', 'access'), ('okrs', 'access'), ('organization', 'access'),
  ('projects', 'access'), ('work', 'access create')) v(m, actions),
  unnest(string_to_array(actions, ' ')) a;

delete from public.role_permissions rp
where (rp.role_key = 'member' and rp.permission_key not in (select permission_key from staff_table))
   or (rp.role_key in ('accountant', 'clinic_staff', 'hr', 'practitioner', 'sales', 'telesale', 'warehouse')
       and split_part(rp.permission_key, ':', 1) in ('assistant', 'calendar', 'chat', 'company_games',
         'company_world', 'dashboard', 'drive', 'meetings', 'notes', 'notifications', 'okrs', 'tickets', 'work')
       and rp.permission_key not in (select permission_key from staff_table))
   or (rp.role_key in ('clinic_staff', 'hr', 'practitioner', 'sales', 'telesale', 'warehouse')
       and split_part(rp.permission_key, ':', 1) = 'documents'
       and rp.permission_key not in (select permission_key from staff_table));

insert into public.role_permissions (role_key, permission_key)
select 'member', permission_key from staff_table
union all
select r, 'inventory:access' from unnest(array['acct_manager', 'crm_manager', 'dept_manager', 'grp_cfo', 'grp_exec',
  'hr_manager', 'procurement_mgr', 'project_manager', 'site_exec']) r
union all
values ('sales', 'telesale:access'), ('sales', 'telesale:create')
on conflict do nothing;

alter table public.role_permissions enable trigger guard_role_permissions;
commit;
