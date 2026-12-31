-- Owner decision 2026-12-07: ordinary staff (the base member role) no longer hold purchase order
-- (purchases:*) or quotation (quotes:*) grants, and clinic_staff no longer holds quotes:*. Other
-- roles with purchases or quotes on their own role row keep their grants unchanged (including
-- accountant quotes:RC), except telesale gains quotes:edit so it can edit and send its own drafts;
-- staff purchase requests continue through requisitions:*.
begin;

alter table public.role_permissions disable trigger guard_role_permissions;

delete from public.role_permissions
where (role_key = 'member' and split_part(permission_key, ':', 1) in ('purchases', 'quotes'))
   or (role_key = 'clinic_staff' and split_part(permission_key, ':', 1) = 'quotes');

insert into public.role_permissions (role_key, permission_key)
values ('telesale', 'quotes:edit')
on conflict do nothing;

alter table public.role_permissions enable trigger guard_role_permissions;

commit;
