create table public.workspace_sso (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  enabled boolean not null default false
);
alter table public.workspace_sso enable row level security;
revoke all on public.workspace_sso from anon, authenticated, service_role;
grant select on public.workspace_sso to authenticated, service_role;
create policy workspace_sso_owner_read on public.workspace_sso for select to authenticated
  using (private.is_org_member(org_id) and exists (
    select 1 from public.memberships m where m.org_id=workspace_sso.org_id and m.user_id=auth.uid() and m.role='owner'
  ));

create function public.set_workspace_sso(p_org_id uuid, p_enabled boolean)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_member(p_org_id) or not exists (
    select 1 from public.memberships where org_id=p_org_id and user_id=auth.uid() and role='owner'
  ) then raise exception 'Only a verified workspace owner can configure SSO' using errcode='42501'; end if;
  if p_enabled is null then raise exception 'An enabled value is required' using errcode='22023'; end if;
  insert into public.workspace_sso(org_id,enabled) values(p_org_id,p_enabled)
    on conflict(org_id) do update set enabled=excluded.enabled;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'settings',p_org_id,'workspace_sso_updated','Updated workspace SSO',jsonb_build_object('enabled',p_enabled));
end;
$$;
revoke all on function public.set_workspace_sso(uuid,boolean) from public,anon,service_role;
grant execute on function public.set_workspace_sso(uuid,boolean) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('workspace_sso','org_id','internal','metadata',false),
  ('workspace_sso','enabled','internal','metadata',false);
