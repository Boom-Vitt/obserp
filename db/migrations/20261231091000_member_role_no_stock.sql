-- Owner decision 2026-12-07: staff may not see stock levels; managers, admins and owners may. Every staff login
-- also holds the built-in member role, which granted every inventory action, so each employee could open /inventory
-- and read stock, lots and expiry through the data API, knowledge search and the AI stock tool. All of those read
-- this one grant (RLS module guardrails, erp_scope_allows, my_permissions), so the change is here and nowhere else.
-- Only the base member role loses it. owner, admin and the catalog roles whose job is stock (warehouse, drug_store,
-- internal_audit, production_planner) keep their own grants; custom roles and role assignments are untouched.
-- Built-in grants are guarded against API edits; withdraw them as 20261231006395 did for telesale.
begin;

alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions where role_key = 'member' and split_part(permission_key, ':', 1) = 'inventory';
alter table public.role_permissions enable trigger guard_role_permissions;

commit;
