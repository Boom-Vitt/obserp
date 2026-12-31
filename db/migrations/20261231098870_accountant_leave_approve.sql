-- Item 184 (G9): 20261231098820 left the accountant base role leave:access and leave:create only, and took away the
-- hr:approve that let an accountant HR assigned as manager decide its reports' leave and overtime. The update guard
-- then refused that manager (42501). leave:approve restores the decision; it still decides only for the manager HR
-- assigned (private.hr_request_decision_allowed). The accountant already holds auditor-incompatible grants, so
-- check_auditor_grant cannot fail on an existing assignment.
begin;
alter table public.role_permissions disable trigger guard_role_permissions;
insert into public.role_permissions (role_key, permission_key) values ('accountant', 'leave:approve')
on conflict do nothing;
alter table public.role_permissions enable trigger guard_role_permissions;
commit;
