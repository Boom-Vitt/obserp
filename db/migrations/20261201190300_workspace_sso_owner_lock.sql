-- Serialize policy changes with ownership transfer and deactivation.
create or replace function public.set_workspace_sso_policy(p_org_id uuid,p_enabled boolean,p_jit_enabled boolean,p_require_sso boolean,p_default_role_key text)
returns void language plpgsql security definer set search_path='' as $$
declare previous public.workspace_sso; registration auth.custom_oauth_providers;
begin
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('workspace-sso:'||p_org_id::text,0));
  perform 1 from public.memberships where org_id=p_org_id and user_id=auth.uid() and role='owner' and deactivated_at is null for update;
  if not found or not private.is_org_member(p_org_id) then
    raise exception 'Only a verified workspace owner can configure SSO' using errcode='42501';
  end if;
  if p_enabled is null or p_jit_enabled is null or p_require_sso is null or p_default_role_key is null
    or (p_require_sso and not p_enabled)
    or not exists(select 1 from public.roles where key=p_default_role_key and base_role='member' and (org_id is null or org_id=p_org_id)) then
    raise exception 'Invalid workspace SSO policy' using errcode='22023';
  end if;
  if p_enabled then
    select * into registration from auth.custom_oauth_providers p where p.identifier='custom:ws-'||p_org_id::text
      and p.provider_type='oidc' and p.enabled and p.pkce_enabled and not p.skip_nonce_check and p.cached_discovery->>'issuer'=p.issuer
      and p.issuer like 'https://%';
    if not found then raise exception 'Registered OIDC provider required' using errcode='42501'; end if;
  end if;
  select * into previous from public.workspace_sso where org_id=p_org_id;
  if p_enabled and previous.provider_issuer is not null and (previous.provider_issuer,previous.provider_registration_id) is distinct from (registration.issuer,registration.id) then
    raise exception 'A workspace provider issuer and registration cannot be replaced' using errcode='42501';
  end if;
  if not p_enabled then
    registration.issuer:=previous.provider_issuer;
    registration.id:=previous.provider_registration_id;
  end if;
  if found and (previous.enabled,previous.jit_enabled,previous.require_sso,previous.default_role_key,previous.provider_issuer,previous.provider_registration_id)
    is not distinct from (p_enabled,p_jit_enabled,p_require_sso,p_default_role_key,registration.issuer,registration.id) then return; end if;
  insert into public.workspace_sso(org_id,enabled,jit_enabled,require_sso,default_role_key,provider_issuer,provider_registration_id)
    values(p_org_id,p_enabled,p_jit_enabled,p_require_sso,p_default_role_key,registration.issuer,registration.id)
    on conflict(org_id) do update set enabled=excluded.enabled,jit_enabled=excluded.jit_enabled,
      require_sso=excluded.require_sso,default_role_key=excluded.default_role_key,revision=workspace_sso.revision+1,
      provider_issuer=excluded.provider_issuer,provider_registration_id=excluded.provider_registration_id;
  delete from private.workspace_sso_sessions where org_id=p_org_id;
  delete from private.workspace_sso_flows where org_id=p_org_id;
  if p_require_sso then
    update public.mcp_work_grants g set revoked_at=now(),revoked_by=auth.uid(),revoke_reason='Workspace requires SSO'
      where g.org_id=p_org_id and g.revoked_at is null and not exists(select 1 from public.memberships m where m.org_id=g.org_id and m.user_id=g.user_id and m.role='owner' and m.deactivated_at is null);
    update public.api_client_tokens t set revoked_at=now(),revoked_by=auth.uid(),revoke_reason='Workspace requires SSO'
      from public.api_client_grants g where g.id=t.grant_id and g.org_id=t.org_id and g.grant_kind='user'
        and t.org_id=p_org_id and t.revoked_at is null and not exists(select 1 from public.memberships m where m.org_id=t.org_id and m.user_id=t.user_id and m.role='owner' and m.deactivated_at is null);
    update public.api_client_grants g set revoked_at=now(),revoked_by=auth.uid(),revoke_reason='Workspace requires SSO'
      where g.org_id=p_org_id and g.grant_kind='user' and g.revoked_at is null
        and not exists(select 1 from public.memberships m where m.org_id=g.org_id and m.user_id=g.user_id and m.role='owner' and m.deactivated_at is null);
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'settings',p_org_id,'workspace_sso_updated','Updated workspace SSO',jsonb_build_object('enabled',p_enabled,'jit_enabled',p_jit_enabled,'require_sso',p_require_sso,'default_role_key',p_default_role_key));
end;
$$;
revoke all on function public.set_workspace_sso_policy(uuid,boolean,boolean,boolean,text) from public,anon,service_role;
grant execute on function public.set_workspace_sso_policy(uuid,boolean,boolean,boolean,text) to authenticated;
