-- Owner decision 2026-12-07, second step of 20261231091000: managers and executives may see stock levels and lot
-- expiry. The six built-in manager roles and the group and site executives (grp_exec, site_exec) get the inventory
-- access key only, so they read /inventory, the data API, knowledge search and the AI stock tool, and gain no write:
-- goods receipt, FEFO allocation and recall stay with warehouse and drug_store, and stock adjustments stay with owners
-- and admins. Grants on built-in roles may be inserted (the guard refuses only changes and deletions); access keys pass
-- the auditor separation check.
insert into public.role_permissions(role_key, permission_key)
select r, 'inventory:access'
from unnest(array['dept_manager', 'procurement_mgr', 'acct_manager', 'crm_manager', 'hr_manager', 'project_manager', 'grp_exec', 'site_exec']) r
on conflict do nothing;
