-- Invoices follow the operating site like the catalogs (06340). The statutory
-- branch_code keeps its tax meaning; legacy invoices stay shared (null site).
alter table public.invoices add column operating_site_code text,
  add constraint invoices_operating_site_fk foreign key(org_id,operating_site_code)
    references public.org_sites(org_id,site_code);
create index invoices_operating_site_idx on public.invoices(org_id,operating_site_code);
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values ('invoices','operating_site_code','internal','metadata',false);

-- Scoped invoices additionally need the selected site and the finance action on one live assignment.
create policy operating_site_read on public.invoices as restrictive for select to authenticated
  using(private.catalog_site_allows(org_id,operating_site_code,'finance','access'));
create policy operating_site_insert on public.invoices as restrictive for insert to authenticated
  with check(private.catalog_site_allows(org_id,operating_site_code,'finance','create'));
create policy operating_site_update on public.invoices as restrictive for update to authenticated
  using(private.catalog_site_allows(org_id,operating_site_code,'finance','edit'))
  with check(private.catalog_site_allows(org_id,operating_site_code,'finance','edit'));
create policy operating_site_delete on public.invoices as restrictive for delete to authenticated
  using(private.catalog_site_allows(org_id,operating_site_code,'finance','delete'));

-- A direct insert belongs to the writer's effective site, as the kernel stamps it.
create function private.default_invoice_site() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.operating_site_code is null then
    new.operating_site_code := private.effective_operating_site(new.org_id);
  end if;
  return new;
end $$;
revoke all on function private.default_invoice_site() from public,anon,authenticated,service_role;
create trigger default_invoice_site before insert on public.invoices
  for each row when (current_user='authenticated') execute function private.default_invoice_site();
