-- SSO clock-skew fix: Auth stamps auth.flow_state with its own clock, and Postgres often runs in another VM or
-- container whose clock can trail it by tens of milliseconds. prepare_workspace_sso required both stamps to be no
-- later than now(), so a callback that arrived quickly after a skewed stamp failed with "SSO flow required" (seen in
-- CI on the Mac Studio, where the Colima VM trailed the host by about 35-95 ms; it can happen on real installs too).
-- Accept stamps up to 5 seconds ahead. The 10-minute lower bound, the PKCE checks and single-use completion are
-- unchanged, and only Auth writes flow_state. supabase/tests/workspace_oidc.sql pins 1 s accepted, 10 s refused and
-- a reused flow refused.
-- The callback reads Auth's provider-specific flow before PKCE consumes it.
create or replace function public.prepare_workspace_sso(p_org_id uuid,p_code text)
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
    and f.created_at between now()-interval '10 minutes' and now()+interval '5 seconds'
    and f.auth_code_issued_at between now()-interval '10 minutes' and now()+interval '5 seconds';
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
