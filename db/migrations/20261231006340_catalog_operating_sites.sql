-- Statutory branch fields keep their existing meaning. Legacy catalog rows stay shared.
alter table public.products add column operating_site_code text,
  add constraint products_operating_site_fk foreign key(org_id,operating_site_code)
    references public.org_sites(org_id,site_code);
alter table public.vendors add column operating_site_code text,
  add constraint vendors_operating_site_fk foreign key(org_id,operating_site_code)
    references public.org_sites(org_id,site_code);
create index products_operating_site_idx on public.products(org_id,operating_site_code);
create index vendors_operating_site_idx on public.vendors(org_id,operating_site_code);
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values ('products','operating_site_code','internal','metadata',false),
       ('vendors','operating_site_code','internal','metadata',false);

-- Resolve for the authenticated subject only. A parent link or saved preference is never a grant.
create function private.effective_operating_site(p_org uuid) returns text
language sql stable security definer set search_path='' as $$
  with eligible as (
    select distinct s.site_code from public.staff_role_bindings b
    join public.user_roles u using(org_id,user_id,role_key)
    join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
    join public.org_sites s on s.org_id=b.org_id and s.site_code=any(b.site_codes)
    where b.org_id=p_org and b.user_id=(select auth.uid()) and b.active
      and private.is_org_member(p_org)
  )
  select coalesce(max(e.site_code) filter(where c.site_code=e.site_code),
                  case when count(*)=1 then min(e.site_code) end)
  from eligible e left join private.operating_site_choices c
    on c.org_id=p_org and c.user_id=(select auth.uid())
$$;
revoke all on function private.effective_operating_site(uuid) from public,anon,authenticated,service_role;
grant execute on function private.effective_operating_site(uuid) to authenticated;

-- Existing permissive policies and module guards continue to protect shared records.
-- Scoped records additionally require the site and action on one live assignment.
create function private.catalog_site_allows(p_org uuid,p_site text,p_module text,p_action text)
returns boolean language sql stable set search_path='' as $$
  select p_site is null or
    (p_site=coalesce(private.effective_operating_site(p_org),p_site)
     and private.erp_scope_allows(p_org,array[p_module],p_action,array[p_site],'{}'))
$$;
revoke all on function private.catalog_site_allows(uuid,text,text,text) from public,anon,authenticated,service_role;
grant execute on function private.catalog_site_allows(uuid,text,text,text) to authenticated;

-- A site-bound writer cannot manufacture a shared record or clear its site.
-- The no-binding case is the legacy unbound assignment; an inactive binding is distinct.
create function private.guard_catalog_site() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if tg_op='INSERT' and new.operating_site_code is null then
    new.operating_site_code := private.effective_operating_site(new.org_id);
  end if;
  if new.operating_site_code is null and
    (tg_op='INSERT' or old.operating_site_code is not null) then
    if public.operating_site_choice(new.org_id) is not null
      or private.effective_operating_site(new.org_id) is not null
      or not private.is_org_member(new.org_id) or not exists (
        select from public.user_roles u
        join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
        join public.role_permissions v on v.role_key=u.role_key and v.permission_key=tg_table_name||':access'
        join public.role_permissions g on g.role_key=u.role_key and
          g.permission_key=tg_table_name||case tg_op when 'INSERT' then ':create' else ':edit' end
        where u.org_id=new.org_id and u.user_id=(select auth.uid())
          and not exists (select from public.staff_role_bindings b where
            (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)))
    then raise exception 'Shared catalog write requires an unbound grant and no operating site' using errcode='42501';
    end if;
  end if;
  return new;
end $$;
revoke all on function private.guard_catalog_site() from public,anon,authenticated,service_role;

do $$
declare t text;
begin
  foreach t in array array['products','vendors'] loop
    execute format('create policy operating_site_read on public.%I as restrictive for select to authenticated
      using(private.catalog_site_allows(org_id,operating_site_code,%L,''access''))',t,t);
    execute format('create policy operating_site_insert on public.%I as restrictive for insert to authenticated
      with check(private.catalog_site_allows(org_id,operating_site_code,%L,''create''))',t,t);
    execute format('create policy operating_site_update on public.%I as restrictive for update to authenticated
      using(private.catalog_site_allows(org_id,operating_site_code,%L,''edit''))
      with check(private.catalog_site_allows(org_id,operating_site_code,%L,''edit''))',t,t,t);
    execute format('create policy operating_site_delete on public.%I as restrictive for delete to authenticated
      using(private.catalog_site_allows(org_id,operating_site_code,%L,''delete''))',t,t);
    execute format('create trigger guard_catalog_site before insert or update of operating_site_code on public.%I
      for each row when (current_user=''authenticated'') execute function private.guard_catalog_site()',t);
  end loop;
end $$;

-- Preserve the projection, inventory-only grant, viewed-branch and session checks.
create or replace function private.erp_inventory_directory(p_org uuid)
returns table(id uuid, org_id uuid, sku text, name text, home_branch text, reorder_min numeric)
language sql stable security definer set search_path='' as $$
  select p.id,p.org_id,p.sku,p.name,p.home_branch,p.reorder_min::numeric
  from public.products p
  where p.org_id=p_org and p.is_stockable
    and (select private.session_assurance_allowed()) and private.workspace_sso_allowed(p_org)
    and private.erp_scope_allows(p_org,'{inventory}','access',array_remove(array[p.home_branch],null),'{}')
    and private.in_viewed_branch(p_org,p.home_branch)
    and private.catalog_site_allows(p_org,p.operating_site_code,'inventory','access')
$$;
create or replace function public.erp_requisition_item(p_org_id uuid,p_site text,p_department text,p_sku text)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare item jsonb;
begin
  if p_site is null or p_department is null or not private.workspace_sso_allowed(p_org_id)
    or not private.session_assurance_allowed() or not private.erp_scope_allows(p_org_id,'{requisitions}','create',array[p_site],array[p_department])
    or p_site<>coalesce(private.effective_operating_site(p_org_id),p_site)
    then raise insufficient_privilege; end if;
  select jsonb_build_object('sku',sku,'name',name,'uom',unit,'unit_cost_satang',cost_satang) into item
    from public.products where org_id=p_org_id and sku=p_sku and active and is_stockable
      and (operating_site_code is null or operating_site_code=p_site);
  return item;
end $$;
