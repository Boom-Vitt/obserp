alter table public.workspace_sso
  add column jit_enabled boolean not null default false,
  add column default_role_key text not null default 'member' references public.roles(key),
  add column require_sso boolean not null default false,
  add column revision bigint not null default 1,
  add column provider_issuer text,
  add column provider_registration_id uuid,
  add constraint workspace_sso_required_enabled check (not require_sso or enabled);

update public.workspace_sso w set provider_issuer=p.issuer,provider_registration_id=p.id
  from auth.custom_oauth_providers p where p.identifier='custom:ws-'||w.org_id::text and p.provider_type='oidc';

create table private.workspace_sso_flows (
  flow_id uuid primary key,
  org_id uuid not null references public.workspace_sso(org_id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  identity_id uuid not null references auth.identities(id) on delete cascade,
  provider_subject text not null,
  revision bigint not null,
  issued_at timestamptz not null,
  expires_at timestamptz not null
);
create table private.workspace_sso_sessions (
  org_id uuid not null references public.workspace_sso(org_id) on delete cascade,
  session_id uuid not null references auth.sessions(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  identity_id uuid not null references auth.identities(id) on delete cascade,
  provider_subject text not null,
  primary key(org_id,session_id)
);
create index workspace_sso_default_role_idx on public.workspace_sso(default_role_key);
create index workspace_sso_flows_org_idx on private.workspace_sso_flows(org_id);
create index workspace_sso_flows_user_idx on private.workspace_sso_flows(user_id);
create index workspace_sso_flows_identity_idx on private.workspace_sso_flows(identity_id);
create index workspace_sso_sessions_session_idx on private.workspace_sso_sessions(session_id);
create index workspace_sso_sessions_user_idx on private.workspace_sso_sessions(user_id);
create index workspace_sso_sessions_identity_idx on private.workspace_sso_sessions(identity_id);
revoke all on private.workspace_sso_flows, private.workspace_sso_sessions from public,anon,authenticated,service_role;

create function private.workspace_sso_allowed(p_org_id uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select not exists(select 1 from public.workspace_sso where org_id=p_org_id and require_sso)
    or exists(select 1 from public.memberships where org_id=p_org_id and user_id=(select auth.uid()) and role='owner' and deactivated_at is null)
    or exists (
      select 1 from private.workspace_sso_sessions g
      join public.workspace_sso w on w.org_id=g.org_id and w.enabled
      join auth.custom_oauth_providers p on p.id=w.provider_registration_id and p.issuer=w.provider_issuer
        and p.identifier='custom:ws-'||w.org_id::text and p.enabled and p.provider_type='oidc' and p.pkce_enabled and not p.skip_nonce_check and p.cached_discovery->>'issuer'=p.issuer
      join auth.sessions s on s.id=g.session_id and s.user_id=g.user_id
      join auth.identities i on i.id=g.identity_id and i.user_id=g.user_id
        and i.provider='custom:ws-'||g.org_id::text and i.provider_id=g.provider_subject
      where g.org_id=p_org_id and g.user_id=(select auth.uid())
        and g.session_id::text=(select auth.jwt()->>'session_id')
        and (s.not_after is null or s.not_after>now())
    );
$$;
revoke all on function private.workspace_sso_allowed(uuid) from public,anon,service_role;
grant execute on function private.workspace_sso_allowed(uuid) to authenticated;

create or replace function private.is_org_member(target_org uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships where org_id=target_org and user_id=(select auth.uid()) and deactivated_at is null)
    and (select private.session_assurance_allowed()) and private.workspace_sso_allowed(target_org);
$$;
create or replace function private.is_org_staff(target_org uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships where org_id=target_org and user_id=(select auth.uid()) and role in ('owner','admin') and deactivated_at is null)
    and (select private.session_assurance_allowed()) and private.workspace_sso_allowed(target_org);
$$;
create or replace function private.is_org_finance(target_org uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships where org_id=target_org and user_id=(select auth.uid()) and role in ('owner','admin','accountant') and deactivated_at is null)
    and (select private.session_assurance_allowed()) and private.workspace_sso_allowed(target_org);
$$;
create or replace function private.shares_org(target_user uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships m1 join public.memberships m2 on m1.org_id=m2.org_id
    where m1.user_id=(select auth.uid()) and m1.deactivated_at is null and m2.user_id=target_user
      and private.workspace_sso_allowed(m1.org_id));
$$;

-- Restrict direct own-row policies as well as callers of the membership helpers.
do $$
declare relation regclass;
begin
  for relation in select c.oid::regclass from pg_catalog.pg_class c
    join pg_catalog.pg_namespace n on n.oid=c.relnamespace
    join pg_catalog.pg_attribute a on a.attrelid=c.oid
    where n.nspname='public' and c.relkind in ('r','p') and c.relrowsecurity
      and a.attname='org_id' and a.atttypid='uuid'::regtype and not a.attisdropped loop
    execute format('create policy workspace_sso_session on %s as restrictive for all to authenticated using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id))',relation);
  end loop;
end;
$$;
create policy workspace_sso_session on public.organizations as restrictive for all to authenticated
  using(private.workspace_sso_allowed(id)) with check(private.workspace_sso_allowed(id));

create function public.required_workspace_sso()
returns uuid language sql stable security definer set search_path='' as $$
  select m.org_id from public.memberships m join public.workspace_sso w on w.org_id=m.org_id
    where m.user_id=(select auth.uid()) and m.deactivated_at is null and w.require_sso
      and not private.workspace_sso_allowed(m.org_id)
    order by m.created_at,m.org_id limit 1;
$$;
revoke all on function public.required_workspace_sso() from public,anon,service_role;
grant execute on function public.required_workspace_sso() to authenticated;

create function public.set_workspace_sso_policy(p_org_id uuid,p_enabled boolean,p_jit_enabled boolean,p_require_sso boolean,p_default_role_key text)
returns void language plpgsql security definer set search_path='' as $$
declare previous public.workspace_sso; registration auth.custom_oauth_providers;
begin
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('workspace-sso:'||p_org_id::text,0));
  if not private.is_org_member(p_org_id) or not exists(select 1 from public.memberships where org_id=p_org_id and user_id=auth.uid() and role='owner' and deactivated_at is null) then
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

create or replace function public.set_workspace_sso(p_org_id uuid,p_enabled boolean)
returns void language plpgsql security definer set search_path='' as $$
declare previous public.workspace_sso;
begin
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('workspace-sso:'||p_org_id::text,0));
  select * into previous from public.workspace_sso where org_id=p_org_id;
  perform public.set_workspace_sso_policy(p_org_id,p_enabled,coalesce(previous.jit_enabled,false),
    coalesce(p_enabled and previous.require_sso,false),coalesce(previous.default_role_key,'member'));
end;
$$;

-- The callback reads Auth's provider-specific flow before PKCE consumes it.
create function public.prepare_workspace_sso(p_org_id uuid,p_code text)
returns table(flow_id uuid,user_id uuid,identity_id uuid)
language plpgsql security definer set search_path='' as $$
declare flow auth.flow_state; identity auth.identities; binding public.workspace_sso;
begin
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('workspace-sso:'||p_org_id::text,0));
  select w.* into binding from public.workspace_sso w join auth.custom_oauth_providers p
    on p.id=w.provider_registration_id and p.issuer=w.provider_issuer and p.identifier='custom:ws-'||w.org_id::text
      and p.enabled and p.provider_type='oidc' and p.pkce_enabled and not p.skip_nonce_check and p.cached_discovery->>'issuer'=p.issuer
    where w.org_id=p_org_id and w.enabled;
  if not found then raise exception 'SSO unavailable' using errcode='42501'; end if;
  select * into flow from auth.flow_state f where f.auth_code=p_code and f.provider_type='custom:ws-'||p_org_id::text
    and f.authentication_method='oauth' and f.user_id is not null and length(f.code_challenge)>0 and f.code_challenge_method='s256'
    and f.created_at between now()-interval '10 minutes' and now()
    and f.auth_code_issued_at between now()-interval '10 minutes' and now();
  if not found then raise exception 'SSO flow required' using errcode='42501'; end if;
  if (select count(*) from auth.identities i where i.user_id=flow.user_id and i.provider=flow.provider_type)<>1 then
    raise exception 'An unambiguous provider identity is required' using errcode='42501';
  end if;
  select * into identity from auth.identities i where i.user_id=flow.user_id and i.provider=flow.provider_type and length(i.provider_id)>0;
  if not found then raise exception 'Provider identity required' using errcode='42501'; end if;
  delete from private.workspace_sso_flows f where f.expires_at<now();
  insert into private.workspace_sso_flows(flow_id,org_id,user_id,identity_id,provider_subject,revision,issued_at,expires_at)
    values(flow.id,p_org_id,flow.user_id,identity.id,identity.provider_id,binding.revision,flow.auth_code_issued_at,now()+interval '10 minutes');
  return query select flow.id,flow.user_id,identity.id;
end;
$$;
revoke all on function public.prepare_workspace_sso(uuid,text) from public,anon,authenticated;
grant execute on function public.prepare_workspace_sso(uuid,text) to service_role;

create function public.complete_workspace_sso(p_org_id uuid,p_flow_id uuid,p_user_id uuid,p_session_id uuid)
returns void language plpgsql security definer set search_path='' as $$
declare proof private.workspace_sso_flows; binding public.workspace_sso; member public.memberships;
begin
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended('workspace-sso:'||p_org_id::text,0));
  select w.* into binding from public.workspace_sso w join auth.custom_oauth_providers p
    on p.id=w.provider_registration_id and p.issuer=w.provider_issuer and p.identifier='custom:ws-'||w.org_id::text
      and p.enabled and p.provider_type='oidc' and p.pkce_enabled and not p.skip_nonce_check and p.cached_discovery->>'issuer'=p.issuer
    where w.org_id=p_org_id and w.enabled;
  if not found then raise exception 'SSO unavailable' using errcode='42501'; end if;
  select * into proof from private.workspace_sso_flows where flow_id=p_flow_id and org_id=p_org_id and user_id=p_user_id
    and revision=binding.revision and expires_at>now() for update;
  if not found or not exists(select 1 from auth.identities where id=proof.identity_id and user_id=p_user_id
      and provider='custom:ws-'||p_org_id::text and provider_id=proof.provider_subject)
    or not exists(select 1 from auth.sessions s where s.id=p_session_id and s.user_id=p_user_id
      and s.created_at>=proof.issued_at and (s.not_after is null or s.not_after>now())
      and exists(select 1 from auth.mfa_amr_claims a where a.session_id=s.id and a.authentication_method='oauth')) then
    raise exception 'Verified OIDC session required' using errcode='42501';
  end if;
  select * into member from public.memberships where org_id=p_org_id and user_id=p_user_id for update;
  if found then
    if member.deactivated_at is not null then raise exception 'Membership is deactivated' using errcode='42501'; end if;
  else
    if not binding.jit_enabled then raise exception 'Membership required' using errcode='42501'; end if;
    if not exists(select 1 from public.roles where key=binding.default_role_key and base_role='member' and (org_id is null or org_id=p_org_id)) then
      raise exception 'Invalid provisioning role' using errcode='42501';
    end if;
    insert into public.memberships(org_id,user_id,role) values(p_org_id,p_user_id,'member');
    delete from public.user_roles where org_id=p_org_id and user_id=p_user_id;
    insert into public.user_roles(org_id,user_id,role_key) values(p_org_id,p_user_id,binding.default_role_key);
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(p_org_id,p_user_id,'membership',p_user_id,'sso_member_provisioned','Provisioned workspace member through OIDC',jsonb_build_object('role_key',binding.default_role_key));
  end if;
  insert into private.workspace_sso_sessions(org_id,session_id,user_id,identity_id,provider_subject)
    values(p_org_id,p_session_id,p_user_id,proof.identity_id,proof.provider_subject) on conflict do nothing;
  delete from private.workspace_sso_flows where flow_id=p_flow_id;
end;
$$;
revoke all on function public.complete_workspace_sso(uuid,uuid,uuid,uuid) from public,anon,authenticated;
grant execute on function public.complete_workspace_sso(uuid,uuid,uuid,uuid) to service_role;

alter function public.resolve_mcp_work_actor(text) set schema private;
revoke all on function private.resolve_mcp_work_actor(text) from public,anon,authenticated,service_role;
create function public.resolve_mcp_work_actor(p_access_hash text)
returns jsonb language plpgsql security definer set search_path='' as $$
begin
  if exists(select 1 from public.mcp_work_grants g join public.workspace_sso w on w.org_id=g.org_id and w.require_sso
    where g.access_token_hash=p_access_hash and not exists(select 1 from public.memberships m where m.org_id=g.org_id and m.user_id=g.user_id and m.role='owner' and m.deactivated_at is null)) then return null; end if;
  return private.resolve_mcp_work_actor(p_access_hash);
end;
$$;
revoke all on function public.resolve_mcp_work_actor(text) from public,anon,authenticated;
grant execute on function public.resolve_mcp_work_actor(text) to service_role;

alter function public.resolve_api_client_access(text) set schema private;
revoke all on function private.resolve_api_client_access(text) from public,anon,authenticated,service_role;
create function public.resolve_api_client_access(p_access_hash text)
returns jsonb language plpgsql security definer set search_path='' as $$
begin
  if exists(select 1 from public.api_client_tokens t join public.api_client_grants g on g.id=t.grant_id and g.org_id=t.org_id
    join public.workspace_sso w on w.org_id=t.org_id and w.require_sso where t.access_token_hash=p_access_hash and g.grant_kind='user'
      and not exists(select 1 from public.memberships m where m.org_id=t.org_id and m.user_id=t.user_id and m.role='owner' and m.deactivated_at is null)) then
    return jsonb_build_object('ok',false);
  end if;
  return private.resolve_api_client_access(p_access_hash);
end;
$$;
revoke all on function public.resolve_api_client_access(text) from public,anon,authenticated;
grant execute on function public.resolve_api_client_access(text) to service_role;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('workspace_sso','jit_enabled','internal','metadata',false),
  ('workspace_sso','default_role_key','internal','metadata',false),
  ('workspace_sso','require_sso','internal','metadata',false),
  ('workspace_sso','revision','internal','metadata',false),
  ('workspace_sso','provider_issuer','internal','metadata',false),
  ('workspace_sso','provider_registration_id','internal','metadata',false);

-- Selecting a workspace clears device registration but grants no business access.
create or replace function public.set_mobile_push_workspace(p_org_id uuid)
returns void language plpgsql security definer set search_path='' as $$
declare current_session uuid;
begin
  select id into current_session from auth.sessions where user_id=auth.uid()
    and id::text=auth.jwt()->>'session_id' and (not_after is null or not_after>now()) for update;
  if not found then return; end if;
  if p_org_id is not null and (not exists(select 1 from public.memberships
      where org_id=p_org_id and user_id=auth.uid() and deactivated_at is null)
      or not private.workspace_sso_allowed(p_org_id)) then
    raise exception 'Workspace access denied' using errcode='42501';
  end if;
  insert into private.mobile_push_workspaces(session_id,org_id) values(current_session,p_org_id)
    on conflict(session_id) do update set org_id=excluded.org_id;
  delete from private.mobile_push_devices where user_id=auth.uid()
    and (session_id=current_session or session_id is null);
end;
$$;

create function private.drive_act_as(actor uuid,actor_session uuid)
returns void language plpgsql set search_path='' as $$
begin
  if actor is null then raise exception 'Drive member required' using errcode='22023'; end if;
  if actor_session is not null and not exists(select 1 from auth.sessions where id=actor_session and user_id=actor
      and (not_after is null or not_after>now())) then
    raise exception 'Live Drive session required' using errcode='42501';
  end if;
  perform pg_catalog.set_config('request.jwt.claims',jsonb_strip_nulls(jsonb_build_object('sub',actor::text,'role','authenticated','aal','aal2','session_id',actor_session))::text,true);
  perform pg_catalog.set_config('request.jwt.claim.sub',actor::text,true);
end;
$$;
revoke all on function private.drive_act_as(uuid,uuid) from public,anon,authenticated,service_role;

drop function public.drive_record_upload(uuid,uuid,uuid,uuid,text,uuid,bigint,text,text);
create function public.drive_record_upload(p_org uuid,p_actor uuid,p_folder uuid,p_file uuid,p_name text,p_version uuid,p_size bigint,p_type text,p_sha256 text,p_session_id uuid default null)
returns uuid language plpgsql security definer set search_path='' as $$
declare target uuid:=p_file; container uuid:=p_folder; trashed boolean:=false;
begin
  if p_folder is not null and p_file is not null then raise exception 'Name one folder or one file' using errcode='22023'; end if;
  perform private.drive_act_as(p_actor,p_session_id);
  if p_file is not null then
    if private.drive_file_level(p_org,p_file)<2 then raise exception 'Drive edit access required' using errcode='42501'; end if;
    select folder_id,trashed_at is not null into container,trashed from public.drive_files where org_id=p_org and id=p_file;
  elsif not private.is_org_member(p_org) or (p_folder is not null and private.drive_folder_level(p_org,p_folder)<2) then
    raise exception 'Drive edit access required' using errcode='42501';
  end if;
  if trashed or private.drive_folder_trashed(p_org,container) then raise exception 'Drive item is in the trash' using errcode='42501'; end if;
  if p_file is null then
    target:=gen_random_uuid();
    insert into public.drive_files(id,org_id,folder_id,name,created_by) values(target,p_org,p_folder,p_name,p_actor);
  end if;
  insert into public.drive_file_versions(id,org_id,file_id,size_bytes,content_type,sha256,created_by)
    values(p_version,p_org,target,p_size,p_type,p_sha256,p_actor);
  return target;
end;
$$;
revoke all on function public.drive_record_upload(uuid,uuid,uuid,uuid,text,uuid,bigint,text,text,uuid) from public,anon,authenticated;
grant execute on function public.drive_record_upload(uuid,uuid,uuid,uuid,text,uuid,bigint,text,text,uuid) to service_role;

drop function public.drive_purge_item(uuid,uuid,uuid,uuid);
create function public.drive_purge_item(p_org uuid,p_actor uuid,p_folder uuid,p_file uuid,p_session_id uuid default null)
returns void language plpgsql security definer set search_path='' as $$
declare allowed boolean;
begin
  if num_nonnulls(p_folder,p_file)<>1 then raise exception 'Name one folder or one file' using errcode='22023'; end if;
  perform private.drive_act_as(p_actor,p_session_id);
  if p_file is not null then
    perform 1 from public.drive_files where org_id=p_org and id=p_file and trashed_at is not null for update;
    allowed:=found and private.drive_file_level(p_org,p_file)=3;
  else
    perform 1 from public.drive_folders where org_id=p_org and id=p_folder and trashed_at is not null for update;
    allowed:=found and private.drive_folder_level(p_org,p_folder)=3;
  end if;
  if not allowed then raise exception 'Drive item unavailable' using errcode='42501'; end if;
  perform private.drive_delete_item(p_org,p_folder,p_file,p_actor);
end;
$$;
revoke all on function public.drive_purge_item(uuid,uuid,uuid,uuid,uuid) from public,anon,authenticated;
grant execute on function public.drive_purge_item(uuid,uuid,uuid,uuid,uuid) to service_role;

drop function private.drive_act_as(uuid);
