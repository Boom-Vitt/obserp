-- Vendors, expense claims, products and executive plans had no delete or archive path (feature sweep
-- 2026-12-05). Archiving hides a record from the default lists, keeps it for every document that refers to it,
-- and writes an audit entry. Vendors and products clear their existing active flag; an expense claim and a plan
-- get archived_at.
alter table public.expense_claims add column archived_at timestamptz;
alter table private.executive_plans add column archived_at timestamptz;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values ('expense_claims','archived_at','internal','metadata',false);

-- Owners and admins alone archive plans. They hold every non-clinical permission, so builtin_role_matrix still holds.
-- planner:approve completes the five actions every module exposes (custom roles list them); no route uses it yet.
insert into public.permissions(key,name_en,name_th) values
 ('planner:approve','Approve workflow plans','อนุมัติแผนงาน'),('planner:delete','Archive workflow plans','เก็บแผนงานเข้าคลัง');
insert into public.role_permissions(role_key,permission_key)
values ('owner','planner:approve'),('admin','planner:approve'),('owner','planner:delete'),('admin','planner:delete');

-- An archived plan can no longer be listed, opened or saved (20261231005810 plus the archived_at check).
create or replace function private.planner_allows(p private.executive_plans, action text)
returns boolean language sql stable set search_path='' as $$
 select p.archived_at is null and (p.shared or p.owner_id=auth.uid())
   and private.erp_scope_allows(p.org_id,'{planner}',action,array[p.site],array[p.team])
   and not exists(
     select from jsonb_array_elements(p.steps) s
     where not private.erp_scope_allows(p.org_id,'{planner}',action,array[p.site],array[s->>'team'])
        or not exists(select from private.planner_people(p.org_id) m
          where m.site=p.site and m.team=s->>'team' and m.person::text=s->>'person'))
$$;

-- Needs module:delete and, through the row's update guard, module:edit. Each kind keeps the scope its read
-- policy uses: a vendor or product at a site the caller may delete in (owners and admins alone archive
-- products, which are shared catalog data), an expense claim the caller can see, and a plan an owner or admin
-- can open. Returns null when the workspace has no such record; archiving an archived record again changes and
-- logs nothing.
create function public.erp_archive_record(p_org uuid, p_kind text, p_id uuid)
returns jsonb language plpgsql security definer set search_path='' as $$
declare v public.vendors; p public.products; c public.expense_claims; pl private.executive_plans; label text;
begin
  if p_kind = 'vendor' then
    perform private.require_module_action(p_org, 'vendors', 'delete');
    select * into v from public.vendors where org_id = p_org and id = p_id for update;
    if not found then return null; end if;
    if not private.catalog_site_allows(p_org, v.operating_site_code, 'vendors', 'delete') then raise insufficient_privilege; end if;
    if not v.active then return jsonb_build_object('id', p_id, 'archived', true); end if;
    update public.vendors set active = false where org_id = p_org and id = p_id;
    label := v.name;
  elsif p_kind = 'product' then
    perform private.require_module_action(p_org, 'products', 'delete');
    if not private.is_org_staff(p_org) then raise insufficient_privilege; end if;
    select * into p from public.products where org_id = p_org and id = p_id for update;
    if not found then return null; end if;
    if not private.catalog_site_allows(p_org, p.operating_site_code, 'products', 'delete') then raise insufficient_privilege; end if;
    if not p.active then return jsonb_build_object('id', p_id, 'archived', true); end if;
    update public.products set active = false where org_id = p_org and id = p_id;
    label := concat_ws(' ', nullif(p.sku, ''), p.name);
  elsif p_kind = 'expense_claim' then
    perform private.require_module_action(p_org, 'expenses', 'delete');
    select * into c from public.expense_claims where org_id = p_org and id = p_id for update;
    if not found then return null; end if;
    if not (c.employee = auth.uid() or private.is_org_staff(p_org)
        or (c.status <> 'draft' and private.expense_manages(p_org, c.employee, c.submitted_at))) then
      raise insufficient_privilege;
    end if;
    if c.archived_at is not null then return jsonb_build_object('id', p_id, 'archived', true); end if;
    update public.expense_claims set archived_at = now() where org_id = p_org and id = p_id;
    label := c.number;
  elsif p_kind = 'plan' then
    perform private.require_module_action(p_org, 'planner', 'delete');
    if not private.is_org_staff(p_org) then raise insufficient_privilege; end if;
    select * into pl from private.executive_plans where org_id = p_org and id = p_id for update;
    if not found then return null; end if;
    if pl.archived_at is not null then return jsonb_build_object('id', p_id, 'archived', true); end if;
    if not private.planner_allows(pl, 'access') then raise insufficient_privilege; end if;
    update private.executive_plans set archived_at = now() where org_id = p_org and id = p_id;
    label := pl.title;
  else
    raise exception 'Unknown record kind' using errcode = '22023';
  end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary)
    values (p_org, auth.uid(), p_kind, p_id, 'archived', 'Archived ' || replace(p_kind, '_', ' ') || ' ' || label);
  return jsonb_build_object('id', p_id, 'archived', true);
end $$;
revoke all on function public.erp_archive_record(uuid, text, uuid) from public, anon, service_role;
grant execute on function public.erp_archive_record(uuid, text, uuid) to authenticated;
