-- "จำสาขาที่เลือก": a member can remember the operating site chosen at sign-in, including the
-- all-branches view (a null site), so the next sign-in skips the branch picker.
-- A null site still means every live granted site, exactly as an absent row did.
alter table private.operating_site_choices alter column site_code drop not null;
alter table private.operating_site_choices add column remembered boolean not null default false;

-- p_remember null keeps the saved flag, so the top-bar branch switch never forgets it.
drop function public.select_operating_site(uuid,text);
create function public.select_operating_site(p_org_id uuid,p_site_code text,p_remember boolean default null)
returns text language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_member(p_org_id) then
    raise exception 'Workspace membership required' using errcode='42501';
  end if;
  if p_site_code is not null and not private.erp_scope_allows(p_org_id,'{}','access',array[p_site_code],'{}') then
    raise exception 'Site is not assigned to the caller' using errcode='42501';
  end if;
  insert into private.operating_site_choices as c(org_id,user_id,site_code,remembered)
  values (p_org_id,(select auth.uid()),p_site_code,coalesce(p_remember,false))
  on conflict (org_id,user_id) do update
    set site_code=excluded.site_code,chosen_at=now(),remembered=coalesce(p_remember,c.remembered);
  return p_site_code;
end $$;

create function public.operating_site_remembered(p_org_id uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select coalesce((select c.remembered from private.operating_site_choices c
    where c.org_id=p_org_id and c.user_id=(select auth.uid()) and private.is_org_member(p_org_id)),false)
$$;

revoke all on function public.select_operating_site(uuid,text,boolean),public.operating_site_remembered(uuid)
  from public,anon,service_role;
grant execute on function public.select_operating_site(uuid,text,boolean),public.operating_site_remembered(uuid)
  to authenticated;
