-- Main branches and sub-branches in the workspace site directory, and each member's saved operating site.
-- A parent link describes the organization only. Access still comes from independently signed site
-- bindings (public.staff_role_bindings), and the application rechecks the saved site on every request.

-- Existing sites stay parentless. The composite key keeps every link inside one organization.
alter table public.org_sites add column parent_site_code text;
alter table public.org_sites add constraint org_sites_parent_fkey
  foreign key (org_id,parent_site_code) references public.org_sites(org_id,site_code);
alter table public.org_sites add constraint org_sites_parent_not_self check (parent_site_code<>site_code);
create index org_sites_parent on public.org_sites(org_id,parent_site_code);
grant update(parent_site_code) on public.org_sites to authenticated;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values ('org_sites','parent_site_code','internal','metadata',false) on conflict do nothing;

-- Ancestors are read under row locks, so a concurrent re-parenting waits or fails to serialize
-- instead of closing a loop.
create function private.check_site_parent() returns trigger
language plpgsql security definer set search_path='' as $$
declare ancestor text := new.parent_site_code; depth integer := 0;
begin
  while ancestor is not null loop
    depth := depth + 1;
    if ancestor = new.site_code or depth > 64 then
      raise exception 'Site hierarchy must be acyclic and at most 64 levels deep' using errcode='23514';
    end if;
    select s.parent_site_code into ancestor from public.org_sites s
      where s.org_id=new.org_id and s.site_code=ancestor for share;
  end loop;
  return new;
end $$;
revoke all on function private.check_site_parent() from public,anon,authenticated,service_role;
create trigger check_site_parent before insert or update of parent_site_code on public.org_sites
  for each row when (new.parent_site_code is not null) execute function private.check_site_parent();

create table private.operating_site_choices (
  org_id uuid not null,
  user_id uuid not null,
  site_code text not null,
  chosen_at timestamptz not null default now(),
  primary key (org_id,user_id),
  foreign key (org_id,user_id) references public.memberships(org_id,user_id) on delete cascade,
  foreign key (org_id,site_code) references public.org_sites(org_id,site_code) on delete cascade
);
create index operating_site_choices_site on private.operating_site_choices(org_id,site_code);
revoke all on private.operating_site_choices from public,anon,authenticated,service_role;

-- The caller's saved choice, unvalidated: the application honors it only while a live grant covers it.
create function public.operating_site_choice(p_org_id uuid) returns text
language sql stable security definer set search_path='' as $$
  select c.site_code from private.operating_site_choices c
  where c.org_id=p_org_id and c.user_id=(select auth.uid()) and private.is_org_member(p_org_id)
$$;

-- Null clears the choice. Otherwise an active signed binding must cover the site now.
create function public.select_operating_site(p_org_id uuid,p_site_code text) returns text
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_member(p_org_id) then
    raise exception 'Workspace membership required' using errcode='42501';
  end if;
  if p_site_code is null then
    delete from private.operating_site_choices where org_id=p_org_id and user_id=(select auth.uid());
    return null;
  end if;
  if not private.erp_scope_allows(p_org_id,'{}','access',array[p_site_code],'{}') then
    raise exception 'Site is not assigned to the caller' using errcode='42501';
  end if;
  insert into private.operating_site_choices(org_id,user_id,site_code)
  values (p_org_id,(select auth.uid()),p_site_code)
  on conflict (org_id,user_id) do update set site_code=excluded.site_code,chosen_at=now();
  return p_site_code;
end $$;
revoke all on function public.operating_site_choice(uuid),public.select_operating_site(uuid,text)
  from public,anon,service_role;
grant execute on function public.operating_site_choice(uuid),public.select_operating_site(uuid,text)
  to authenticated;
