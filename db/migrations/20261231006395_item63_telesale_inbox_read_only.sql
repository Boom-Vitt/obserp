-- Item 63 follow-up: the 29-role matrix (20261231000100, line 55) gives telesale crm_inbox:R, but the built-in telesale
-- role kept create, edit and delete there from 20261201140000_custom_role_actions.sql, because the matrix only adds
-- grants and 20261231001000 withdrew only approve. A telesale user could therefore reply to, edit and delete
-- conversations, and recorded read markers (inbox_reads writes need edit, 20261201140000). Withdraw them, as
-- 20261231001000 did for approve. Unrelated to the Local AI Home change that shipped beside it on the same branch.
begin;

alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions where role_key = 'telesale'
  and permission_key in ('crm_inbox:create', 'crm_inbox:edit', 'crm_inbox:delete');
alter table public.role_permissions enable trigger guard_role_permissions;

commit;
