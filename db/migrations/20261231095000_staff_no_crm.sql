-- Owner decision 2026-12-07: ordinary staff (the base member role) hold no customer, customer inbox,
-- deal or telesale grants. Sales keeps telesale view and create (logging calls) while queue assignment,
-- edit and delete stay with telesale and crm_manager. Every other role's own rows remain unchanged.
begin;

alter table public.role_permissions disable trigger guard_role_permissions;

delete from public.role_permissions
where role_key = 'member'
  and split_part(permission_key, ':', 1) in ('clients', 'crm_inbox', 'deals', 'telesale');

insert into public.role_permissions (role_key, permission_key) values
  ('sales', 'telesale:access'),
  ('sales', 'telesale:create')
on conflict do nothing;

alter table public.role_permissions enable trigger guard_role_permissions;

commit;
