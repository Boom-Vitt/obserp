-- Every workspace has at least its head office in the branch directory (public.org_sites), so the owner's
-- branch picker is never empty: obserpd lists every site for an unbound owner or admin, as
-- private.erp_scope_allows already treats them as org-wide (20261231006400). A new workspace starts with
-- 00000 สำนักงานใหญ่, the Revenue Department head-office branch code. An existing workspace without sites gets
-- its active statutory branches (public.org_branches), or the head office when it has none.
-- Pinned by boombignose/cmd/obserpd/owner_branches_native_test.go.

insert into public.org_sites(org_id,site_code,name)
select o.id, coalesce(b.branch_code,'00000'), coalesce(left(btrim(b.name),120),'สำนักงานใหญ่')
from public.organizations o
left join public.org_branches b on b.org_id=o.id and b.active
where not exists(select from public.org_sites s where s.org_id=o.id);

create or replace function public.provision_workspace(p_name text,p_key uuid)
returns uuid language plpgsql security definer set search_path='' as $$
declare actor uuid:=auth.uid(); request public.workspace_requests; target uuid; first_signup uuid;
begin
  if actor is null or p_key is null or p_name is null or length(btrim(p_name)) not between 1 and 100 then raise exception 'Invalid workspace request'; end if;
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('boombignose-community-workspace',0));
  select first_signup_user_id into first_signup from private.installation_bootstrap where singleton;
  if first_signup is not null and actor<>first_signup then
    raise exception 'Only the first account can create this installation''s workspace.' using errcode='42501';
  end if;
  insert into public.workspace_requests(user_id,key,name) values(actor,p_key,btrim(p_name)) on conflict do nothing;
  select * into request from public.workspace_requests where user_id=actor and key=p_key for update;
  if request.name<>btrim(p_name) then raise exception 'Idempotency conflict'; end if;
  if request.org_id is not null then
    if not exists(select 1 from public.memberships where user_id=actor and org_id=request.org_id) then raise exception 'Workspace membership unavailable'; end if;
    return request.org_id;
  end if;
  if exists(select 1 from public.organizations) then raise exception 'This installation already has a workspace. Ask an owner or admin for an invitation.'; end if;
  target:=gen_random_uuid();
  insert into public.organizations(id,name,slug) values(target,btrim(p_name),'workspace-'||target::text);
  insert into public.memberships(org_id,user_id,role) values(target,actor,'owner');
  insert into public.org_settings(org_id) values(target);
  insert into public.org_sites(org_id,site_code,name) values(target,'00000','สำนักงานใหญ่');
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(target,actor,'workspace',target,'workspace_provisioned','Workspace and owner provisioned');
  update public.workspace_requests set org_id=target where user_id=actor and key=p_key;
  return target;
end;
$$;
