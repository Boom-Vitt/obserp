begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
-- Mirrors the catalog-wide gap in db/audit/guardrails.sql, which also runs on every PR.
select is((select coalesce(array_agg(c.relname::text order by c.relname),'{}') from pg_catalog.pg_class c
  join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  cross join lateral (select case when c.relname='organizations' then 'id' else 'org_id' end as org_column) k
  where n.nspname='public' and c.relkind in ('r','p')
    and exists(select 1 from pg_catalog.pg_attribute a where a.attrelid=c.oid and a.attname=k.org_column and not a.attisdropped)
    and not exists(select 1 from pg_catalog.pg_policy p where p.polrelid=c.oid
      and p.polname='workspace_sso_session' and not p.polpermissive and p.polcmd='*'
      and p.polroles=array['authenticated'::regrole::oid]
      -- The per-row helper call, or its once-per-statement form (20261205010000_rls_initplan_helpers.sql); same on both sides.
      and (pg_catalog.pg_get_expr(p.polqual,p.polrelid),pg_catalog.pg_get_expr(p.polwithcheck,p.polrelid)) in (
        (format('private.workspace_sso_allowed(%s)',k.org_column),format('private.workspace_sso_allowed(%s)',k.org_column)),
        (format('((%1$s IS NULL) OR (%1$s <> ALL (( SELECT private.sso_blocked_org_ids() AS sso_blocked_org_ids)::uuid[])))',k.org_column),
         format('((%1$s IS NULL) OR (%1$s <> ALL (( SELECT private.sso_blocked_org_ids() AS sso_blocked_org_ids)::uuid[])))',k.org_column))))),
  '{}'::text[],
  'every workspace table has the restrictive SSO session policy');
select is((select count(*) from pg_catalog.pg_policy p
  where p.polrelid='public.clinic_note_templates'::regclass
    and p.polname='workspace_sso_session' and not p.polpermissive and p.polcmd='*'
    and p.polroles=array['authenticated'::regrole::oid]
    and (pg_catalog.pg_get_expr(p.polqual,p.polrelid),pg_catalog.pg_get_expr(p.polwithcheck,p.polrelid)) in (
      ('private.workspace_sso_allowed(org_id)','private.workspace_sso_allowed(org_id)'),
      ('((org_id IS NULL) OR (org_id <> ALL (( SELECT private.sso_blocked_org_ids() AS sso_blocked_org_ids)::uuid[])))',
       '((org_id IS NULL) OR (org_id <> ALL (( SELECT private.sso_blocked_org_ids() AS sso_blocked_org_ids)::uuid[])))'))),1::bigint,
  'clinic templates require workspace SSO for all authenticated commands');
select is((select count(*) from pg_catalog.pg_policy p
  where p.polrelid='public.clinic_note_templates'::regclass
    and p.polname='clinic_note_templates_command_only' and not p.polpermissive and p.polcmd='*'
    and p.polroles=array[0::oid]
    and pg_catalog.pg_get_expr(p.polqual,p.polrelid)='false'
    and pg_catalog.pg_get_expr(p.polwithcheck,p.polrelid)='false'),1::bigint,
  'clinic templates keep their command-only denial for every role');
create function pg_temp.ss_id(n int) returns uuid language sql immutable as $$
  select ('34300000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.ss_as(actor int, assurance text default 'aal1') returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.ss_id(actor),'role','authenticated','aal',assurance)::text,true);
$$;
insert into auth.users(id) values(pg_temp.ss_id(1)),(pg_temp.ss_id(2)),(pg_temp.ss_id(3)),(pg_temp.ss_id(4));
insert into public.organizations(id,name,slug) values
  (pg_temp.ss_id(10),'Example OIDC','example-oidc'),(pg_temp.ss_id(20),'Example other OIDC','example-other-oidc');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.ss_id(10),pg_temp.ss_id(1),'owner'),(pg_temp.ss_id(10),pg_temp.ss_id(2),'admin'),
  (pg_temp.ss_id(10),pg_temp.ss_id(3),'member'),(pg_temp.ss_id(20),pg_temp.ss_id(4),'owner');

insert into auth.custom_oauth_providers(provider_type,identifier,name,client_id,client_secret,issuer,cached_discovery)
  values('oidc','custom:ws-'||pg_temp.ss_id(10)::text,'Synthetic OIDC','synthetic-client','','https://identity.example.test',
    '{"issuer":"https://identity.example.test","authorization_endpoint":"https://identity.example.test/authorize"}');

select ok(not has_function_privilege('anon','public.set_workspace_sso(uuid,boolean)','execute'),'anonymous cannot configure SSO');
select ok(not has_function_privilege('service_role','public.set_workspace_sso(uuid,boolean)','execute'),'service role cannot configure SSO through the owner command');
select ok(not has_table_privilege('authenticated','public.workspace_sso','insert'),'authenticated users cannot bypass the audited command');
select ok(not has_table_privilege('authenticated','public.workspace_sso','update'),'authenticated users cannot update bindings directly');
select ok(not has_table_privilege('anon','public.workspace_sso','select'),'anonymous cannot enumerate SSO bindings');

set local role authenticated;
select pg_temp.ss_as(1);
select lives_ok(format('select public.set_workspace_sso(%L,true)',pg_temp.ss_id(10)),'owner can enable OIDC');
select is((select enabled from public.workspace_sso where org_id=pg_temp.ss_id(10)),true,'owner sees enabled binding');
select throws_ok(format('select public.set_workspace_sso(%L,true)',pg_temp.ss_id(20)),'42501',null,'owner cannot change a foreign workspace');
select throws_ok(format('select public.set_workspace_sso(%L,null)',pg_temp.ss_id(10)),'22023',null,'null enabled is refused');
select pg_temp.ss_as(2);
select throws_ok(format('select public.set_workspace_sso(%L,false)',pg_temp.ss_id(10)),'42501',null,'admin cannot configure OIDC');
select is((select count(*) from public.workspace_sso),0::bigint,'admin cannot read owner configuration');
select pg_temp.ss_as(3);
select throws_ok(format('select public.set_workspace_sso(%L,false)',pg_temp.ss_id(10)),'42501',null,'member cannot configure OIDC');
select is((select count(*) from public.workspace_sso),0::bigint,'member cannot enumerate configuration');
select pg_temp.ss_as(4);
select is((select count(*) from public.workspace_sso),0::bigint,'foreign owner cannot read configuration');
reset role;

select is((select count(*) from public.audit_log where org_id=pg_temp.ss_id(10) and action='workspace_sso_updated'),1::bigint,'successful configuration writes one audit row');
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  values(pg_temp.ss_id(101),pg_temp.ss_id(1),'totp','verified',now(),now());
set local role authenticated;
select pg_temp.ss_as(1);
select throws_ok(format('select public.set_workspace_sso(%L,false)',pg_temp.ss_id(10)),'42501',null,'owner must complete enrolled MFA before configuring SSO');
select pg_temp.ss_as(1,'aal2');
select lives_ok(format('select public.set_workspace_sso(%L,false)',pg_temp.ss_id(10)),'verified owner can disable SSO without a provider');
select is((select enabled from public.workspace_sso where org_id=pg_temp.ss_id(10)),false,'binding is disabled');
reset role;
select is((select count(*) from public.audit_log where org_id=pg_temp.ss_id(10) and action='workspace_sso_updated'),2::bigint,'denied changes do not write audit rows');
-- Session proof and provisioning use only synthetic Auth rows.
insert into auth.users(id) values(pg_temp.ss_id(5)),(pg_temp.ss_id(6)),(pg_temp.ss_id(7));
insert into public.memberships(org_id,user_id,role,deactivated_at) values
  (pg_temp.ss_id(10),pg_temp.ss_id(6),'member',now()),
  (pg_temp.ss_id(20),pg_temp.ss_id(3),'member',null);
insert into auth.identities(id,user_id,provider,provider_id,identity_data,created_at,updated_at) values
  (pg_temp.ss_id(503),pg_temp.ss_id(3),'custom:ws-'||pg_temp.ss_id(10)::text,'synthetic-subject-3','{"sub":"synthetic-subject-3"}',now(),now()),
  (pg_temp.ss_id(505),pg_temp.ss_id(5),'custom:ws-'||pg_temp.ss_id(10)::text,'synthetic-subject-5','{"sub":"synthetic-subject-5"}',now(),now()),
  (pg_temp.ss_id(506),pg_temp.ss_id(6),'custom:ws-'||pg_temp.ss_id(10)::text,'synthetic-subject-6','{"sub":"synthetic-subject-6"}',now(),now()),
  (pg_temp.ss_id(507),pg_temp.ss_id(7),'custom:ws-'||pg_temp.ss_id(20)::text,'synthetic-subject-7','{"sub":"synthetic-subject-7"}',now(),now());
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
  values('custom_343000000020','Synthetic foreign role','บทบาททดสอบ','member',31000,pg_temp.ss_id(20)),
    ('custom_343000000010','Synthetic provisioning role','บทบาทเริ่มต้นทดสอบ','member',31001,pg_temp.ss_id(10));
create function pg_temp.ss_flow(n int,actor int,provider_org int default 10,method text default 'oauth') returns void language plpgsql as $$
begin
  insert into auth.flow_state(id,user_id,auth_code,authentication_method,code_challenge,code_challenge_method,provider_type,auth_code_issued_at,created_at,updated_at)
    values(pg_temp.ss_id(n),pg_temp.ss_id(actor),pg_temp.ss_id(n)::text,method,'synthetic-challenge','s256','custom:ws-'||pg_temp.ss_id(provider_org)::text,now(),now(),now());
end;
$$;
create function pg_temp.ss_session(n int,actor int,method text default 'oauth') returns void language plpgsql as $$
begin
  insert into auth.sessions(id,user_id,created_at,updated_at,aal) values(pg_temp.ss_id(n),pg_temp.ss_id(actor),now(),now(),'aal1');
  insert into auth.mfa_amr_claims(id,session_id,authentication_method,created_at,updated_at) values(gen_random_uuid(),pg_temp.ss_id(n),method,now(),now());
end;
$$;
create function pg_temp.ss_session_as(actor int,sid int,assurance text default 'aal1') returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.ss_id(actor),'role','authenticated','aal',assurance,'session_id',pg_temp.ss_id(sid))::text,true);
$$;
select ok(not has_function_privilege('authenticated','public.prepare_workspace_sso(uuid,text)','execute'),'members cannot prepare provider proof');
select ok(not has_function_privilege('authenticated','public.complete_workspace_sso(uuid,uuid,uuid,uuid)','execute'),'members cannot mint session proof');
select ok(not has_function_privilege('anon','public.complete_workspace_sso(uuid,uuid,uuid,uuid)','execute'),'anonymous cannot provision members');
select ok(not has_table_privilege('service_role','private.workspace_sso_sessions','insert'),'service role uses the narrow completion command');
select ok(not has_function_privilege('service_role','private.resolve_mcp_work_actor(text)','execute'),'service role cannot bypass the SSO connector wrapper');
select ok(not has_function_privilege('service_role','private.resolve_api_client_access(text)','execute'),'service role cannot bypass the SSO API client wrapper');

set local role authenticated;
select pg_temp.ss_as(1,'aal2');
select throws_ok(format('select public.set_workspace_sso_policy(%L,false,true,true,%L)',pg_temp.ss_id(10),'sales'),'22023',null,'mandatory policy requires enabled OIDC');
select throws_ok(format('select public.set_workspace_sso_policy(%L,true,true,false,%L)',pg_temp.ss_id(10),'owner'),'22023',null,'JIT cannot grant ownership');
select throws_ok(format('select public.set_workspace_sso_policy(%L,true,true,false,%L)',pg_temp.ss_id(10),'accountant'),'22023',null,'JIT cannot grant privileged finance role');
select throws_ok(format('select public.set_workspace_sso_policy(%L,true,true,false,%L)',pg_temp.ss_id(10),'custom_343000000020'),'22023',null,'JIT cannot assign another workspace role');
select lives_ok(format('select public.set_workspace_sso_policy(%L,true,false,false,%L)',pg_temp.ss_id(10),'custom_343000000010'),'owner can choose a workspace-scoped provisioning role');
select throws_ok(format('select public.delete_custom_role(%L,%L)',pg_temp.ss_id(10),'custom_343000000010'),'23503',null,'deleting a configured default cannot silently broaden JIT permissions');
select lives_ok(format('select public.set_workspace_sso_policy(%L,true,false,false,%L)',pg_temp.ss_id(10),'sales'),'owner enables provider while JIT stays off');
reset role;
select pg_temp.ss_flow(405,5);
select pg_temp.ss_session(305,5);
select lives_ok(format('select public.prepare_workspace_sso(%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(405)::text),'provider flow can prepare before membership exists');
select throws_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(405),pg_temp.ss_id(5),pg_temp.ss_id(305)),'42501',null,'JIT off refuses a new identity');
select is((select count(*) from public.memberships where user_id=pg_temp.ss_id(5)),0::bigint,'refused identity gains no membership');

set local role authenticated;
select pg_temp.ss_as(1,'aal2');
select lives_ok(format('select public.set_workspace_sso_policy(%L,true,true,true,%L)',pg_temp.ss_id(10),'sales'),'owner opts into JIT and mandatory SSO');
select pg_temp.ss_as(2);
select is(private.is_org_staff(pg_temp.ss_id(10)),false,'preexisting admin password session is denied');
select is((select count(*) from public.memberships where org_id=pg_temp.ss_id(10)),0::bigint,'direct membership policies cannot bypass mandatory SSO');
select is((select count(*) from public.organizations where id=pg_temp.ss_id(10)),0::bigint,'direct organization read refuses password session');
select throws_ok(format('select public.set_workspace_sso_policy(%L,true,true,false,%L)',pg_temp.ss_id(10),'sales'),'42501',null,'admin cannot disable mandatory SSO');
select pg_temp.ss_as(3);
select is(private.is_org_member(pg_temp.ss_id(10)),false,'existing member without SSO proof is denied');
select is((select public.required_workspace_sso()),pg_temp.ss_id(10),'member can discover only its own required SSO workspace');
select is(private.is_org_member(pg_temp.ss_id(20)),true,'other workspace remains usable without SSO');
select pg_temp.ss_as(4);
select is((select public.required_workspace_sso()),null::uuid,'foreign member cannot enumerate required workspace');
select pg_temp.ss_as(1,'aal2');
select is(private.is_org_member(pg_temp.ss_id(10)),true,'owner retains break-glass password and MFA access');
select pg_temp.ss_as(1);
select is(private.is_org_member(pg_temp.ss_id(10)),false,'owner exemption does not bypass MFA');
reset role;

insert into public.mcp_work_clients(id,org_id,client_id,client_name,redirect_uris,registration_source)
  values(pg_temp.ss_id(601),pg_temp.ss_id(10),'synthetic_sso_client','Synthetic SSO client',array['https://client.example.test/callback'],'owner');
insert into public.mcp_work_grants(org_id,client_record_id,user_id,scopes,access_token_hash,access_expires_at)
  values(pg_temp.ss_id(10),pg_temp.ss_id(601),pg_temp.ss_id(3),array['tasks:read'],repeat('a',64),now()+interval '1 hour');
select is(public.resolve_mcp_work_actor(repeat('a',64)),null::jsonb,'new delegated member token cannot replace mandatory SSO');
insert into public.api_clients(id,org_id,client_key,name,client_type,operator_name,contact,data_location,public_client,allowed_scopes,status,reviewer_id,reviewed_at,next_review_at)
  values(pg_temp.ss_id(602),pg_temp.ss_id(10),'apc_'||repeat('b',32),'Synthetic SSO API','patient_app','Synthetic operator','Synthetic contact','Synthetic location',true,array['patient/Appointment.read'],'approved',pg_temp.ss_id(1),now(),now()+interval '1 year');
insert into public.api_client_grants(id,org_id,client_record_id,user_id,grant_kind,scopes)
  values(pg_temp.ss_id(603),pg_temp.ss_id(10),pg_temp.ss_id(602),pg_temp.ss_id(3),'user',array['patient/Appointment.read']);
insert into public.api_client_tokens(org_id,grant_id,client_record_id,user_id,scopes,access_token_hash,access_expires_at)
  values(pg_temp.ss_id(10),pg_temp.ss_id(603),pg_temp.ss_id(602),pg_temp.ss_id(3),array['patient/Appointment.read'],repeat('c',64),now()+interval '1 hour');
select is(public.resolve_api_client_access(repeat('c',64)),jsonb_build_object('ok',false),'new delegated member API token cannot replace mandatory SSO');

select pg_temp.ss_flow(407,7,20);
select throws_ok(format('select public.prepare_workspace_sso(%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(407)::text),'42501',null,'a foreign provider cannot prepare workspace proof');
select pg_temp.ss_flow(408,3,10,'password');
select throws_ok(format('select public.prepare_workspace_sso(%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(408)::text),'42501',null,'a password code cannot prepare SSO proof despite a linked identity');
select pg_temp.ss_flow(409,3);
update auth.flow_state set created_at=now()-interval '11 minutes' where id=pg_temp.ss_id(409);
select throws_ok(format('select public.prepare_workspace_sso(%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(409)::text),'42501',null,'expired provider flows cannot prepare proof');

select lives_ok(format('select public.prepare_workspace_sso(%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(405)::text),'fresh JIT flow captures immutable provider identity');
delete from auth.flow_state where id=pg_temp.ss_id(405);
select throws_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(405),pg_temp.ss_id(3),pg_temp.ss_id(305)),'42501',null,'exchanged user cannot differ from provider proof');
select lives_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(405),pg_temp.ss_id(5),pg_temp.ss_id(305)),'consumed Auth flow creates the JIT membership and session grant');
select is((select role::text from public.memberships where org_id=pg_temp.ss_id(10) and user_id=pg_temp.ss_id(5)),'member','JIT base role stays nonprivileged');
select is((select array_agg(role_key) from public.user_roles where org_id=pg_temp.ss_id(10) and user_id=pg_temp.ss_id(5)),array['sales']::text[],'JIT uses precisely the chosen default module role');
select is((select count(*) from public.audit_log where org_id=pg_temp.ss_id(10) and action='sso_member_provisioned'),1::bigint,'provisioning is audited once');
select throws_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(405),pg_temp.ss_id(5),pg_temp.ss_id(305)),'42501',null,'consumed proof cannot be replayed');
set local role authenticated;
select pg_temp.ss_session_as(5,305);
select is(private.is_org_member(pg_temp.ss_id(10)),true,'matching live provider session opens the workspace');
select is((select count(*) from public.memberships where org_id=pg_temp.ss_id(10)),1::bigint,'JIT member reads only its own membership');
reset role;
-- A second valid login by the provisioned member grants the new session without provisioning again.
select pg_temp.ss_flow(410,5);
select pg_temp.ss_session(310,5);
select public.prepare_workspace_sso(pg_temp.ss_id(10),pg_temp.ss_id(410)::text);
delete from auth.flow_state where id=pg_temp.ss_id(410);
select lives_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(410),pg_temp.ss_id(5),pg_temp.ss_id(310)),'the provisioned member signs in again through SSO');
select is((select count(*) from public.audit_log where org_id=pg_temp.ss_id(10) and action='sso_member_provisioned'),1::bigint,'a repeat login writes no second provisioning audit row');
select is((select count(*)||':'||string_agg(role::text,',') from public.memberships where org_id=pg_temp.ss_id(10) and user_id=pg_temp.ss_id(5)),'1:member','a repeat login keeps one member membership');
select is((select array_agg(role_key) from public.user_roles where org_id=pg_temp.ss_id(10) and user_id=pg_temp.ss_id(5)),array['sales']::text[],'a repeat login keeps the provisioned module role');
set local role authenticated;
select pg_temp.ss_session_as(5,310);
select is(private.is_org_member(pg_temp.ss_id(10)),true,'the repeat login session opens the workspace');
reset role;

select pg_temp.ss_flow(403,3);
select pg_temp.ss_session(303,3);
select pg_temp.ss_session(304,3,'password');
insert into auth.identities(id,user_id,provider,provider_id,identity_data,created_at,updated_at)
  values(pg_temp.ss_id(513),pg_temp.ss_id(3),'custom:ws-'||pg_temp.ss_id(10)::text,'synthetic-other-subject','{"sub":"synthetic-other-subject"}',now(),now());
select throws_ok(format('select public.prepare_workspace_sso(%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(403)::text),'42501',null,'ambiguous provider subjects cannot prepare proof');
delete from auth.identities where id=pg_temp.ss_id(513);
select public.prepare_workspace_sso(pg_temp.ss_id(10),pg_temp.ss_id(403)::text);
update auth.identities set provider_id='changed-subject' where id=pg_temp.ss_id(503);
select throws_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(403),pg_temp.ss_id(3),pg_temp.ss_id(303)),'42501',null,'provider subject cannot change between preparation and completion');
update auth.identities set provider_id='synthetic-subject-3' where id=pg_temp.ss_id(503);
update private.workspace_sso_flows set expires_at=now()-interval '1 second' where flow_id=pg_temp.ss_id(403);
select throws_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(403),pg_temp.ss_id(3),pg_temp.ss_id(303)),'42501',null,'expired callback proof cannot provision or authorize');
update private.workspace_sso_flows set expires_at=now()+interval '1 minute' where flow_id=pg_temp.ss_id(403);
update auth.sessions set created_at=now()-interval '1 hour' where id=pg_temp.ss_id(303);
select throws_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(403),pg_temp.ss_id(3),pg_temp.ss_id(303)),'42501',null,'preexisting OAuth session cannot consume a fresh flow proof');
update auth.sessions set created_at=now() where id=pg_temp.ss_id(303);
select throws_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(403),pg_temp.ss_id(3),pg_temp.ss_id(304)),'42501',null,'password session cannot consume provider proof');
update public.memberships set role='admin' where org_id=pg_temp.ss_id(10) and user_id=pg_temp.ss_id(3);
select lives_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(403),pg_temp.ss_id(3),pg_temp.ss_id(303)),'existing member completes SSO without reprovisioning');
select is((select role::text from public.memberships where org_id=pg_temp.ss_id(10) and user_id=pg_temp.ss_id(3)),'admin','existing member role is preserved');
set local role authenticated;
select pg_temp.ss_session_as(3,304);
select is(private.is_org_member(pg_temp.ss_id(10)),false,'another live session does not inherit provider proof');
select pg_temp.ss_session_as(3,303);
select is(private.is_org_staff(pg_temp.ss_id(10)),true,'existing admin with SSO retains role permissions');
reset role;
select pg_temp.ss_flow(406,6);
select pg_temp.ss_session(306,6);
select public.prepare_workspace_sso(pg_temp.ss_id(10),pg_temp.ss_id(406)::text);
select throws_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(406),pg_temp.ss_id(6),pg_temp.ss_id(306)),'42501',null,'JIT never reactivates a deactivated member');

update auth.custom_oauth_providers set pkce_enabled=false where identifier='custom:ws-'||pg_temp.ss_id(10)::text;
set local role authenticated;
select pg_temp.ss_session_as(5,305);
select is(private.is_org_member(pg_temp.ss_id(10)),false,'disabling PKCE invalidates existing provider grants');
reset role;
update auth.custom_oauth_providers set pkce_enabled=true where identifier='custom:ws-'||pg_temp.ss_id(10)::text;
update auth.custom_oauth_providers set issuer='https://changed.identity.example.test' where identifier='custom:ws-'||pg_temp.ss_id(10)::text;
set local role authenticated;
select pg_temp.ss_session_as(5,305);
select is(private.is_org_member(pg_temp.ss_id(10)),false,'issuer changes immediately invalidate an existing session grant');
select pg_temp.ss_as(1,'aal2');
select lives_ok(format('select public.set_workspace_sso_policy(%L,false,true,false,%L)',pg_temp.ss_id(10),'sales'),'owner can recover by disabling unavailable provider');
select throws_ok(format('select public.set_workspace_sso_policy(%L,true,true,true,%L)',pg_temp.ss_id(10),'sales'),'42501',null,'disable and re-enable cannot remap provider subjects to another issuer');
reset role;
update auth.custom_oauth_providers set issuer='https://identity.example.test' where identifier='custom:ws-'||pg_temp.ss_id(10)::text;
set local role authenticated;
select pg_temp.ss_as(1,'aal2');
select lives_ok(format('select public.set_workspace_sso_policy(%L,true,true,true,%L)',pg_temp.ss_id(10),'sales'),'same original issuer can be enabled after recovery');
select pg_temp.ss_session_as(3,303);
select is(private.is_org_member(pg_temp.ss_id(10)),false,'policy changes invalidate old session grants');
reset role;
select ok((select revoked_at is not null from public.mcp_work_grants where access_token_hash=repeat('a',64)),'enabling mandatory SSO revokes old delegated MCP grants');
select ok((select revoked_at is not null from public.api_client_grants where id=pg_temp.ss_id(603)),'enabling mandatory SSO revokes old human API grants');
select ok((select revoked_at is not null from public.api_client_tokens where access_token_hash=repeat('c',64)),'enabling mandatory SSO revokes old human API tokens');
select pg_temp.ss_flow(413,3);
select pg_temp.ss_session(313,3);
select public.prepare_workspace_sso(pg_temp.ss_id(10),pg_temp.ss_id(413)::text);
select public.complete_workspace_sso(pg_temp.ss_id(10),pg_temp.ss_id(413),pg_temp.ss_id(3),pg_temp.ss_id(313));
delete from auth.identities where id=pg_temp.ss_id(503);
set local role authenticated;
select pg_temp.ss_session_as(3,313);
select is(private.is_org_member(pg_temp.ss_id(10)),false,'unlinking the exact provider identity removes access immediately');
reset role;
select is((select count(*) from private.workspace_sso_sessions where user_id=pg_temp.ss_id(3)),0::bigint,'identity deletion cleans session proof');
select pg_temp.ss_flow(425,5);
select pg_temp.ss_session(325,5);
select public.prepare_workspace_sso(pg_temp.ss_id(10),pg_temp.ss_id(425)::text);
select public.complete_workspace_sso(pg_temp.ss_id(10),pg_temp.ss_id(425),pg_temp.ss_id(5),pg_temp.ss_id(325));
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  values(pg_temp.ss_id(105),pg_temp.ss_id(5),'totp','verified',now(),now());
set local role authenticated;
select pg_temp.ss_session_as(5,325);
select is(private.is_org_member(pg_temp.ss_id(10)),false,'OIDC session still owes enrolled MFA');
select lives_ok(format('select public.set_mobile_push_workspace(%L)',pg_temp.ss_id(10)),'pending-MFA OIDC can select its workspace before step-up');
select throws_ok(format('select public.register_mobile_push(%L,%L,%L)',pg_temp.ss_id(10),repeat('de',32),'en'),'42501',null,'workspace selection never bypasses notification MFA');
select throws_ok(format('select public.set_mobile_push_workspace(%L)',pg_temp.ss_id(20)),'42501',null,'pending-MFA selection cannot enter another workspace');
select pg_temp.ss_session_as(5,305);
select throws_ok(format('select public.set_mobile_push_workspace(%L)',pg_temp.ss_id(10)),'42501',null,'another session without SSO proof cannot select mandatory workspace');
select pg_temp.ss_session_as(6,306);
select throws_ok(format('select public.set_mobile_push_workspace(%L)',pg_temp.ss_id(10)),'42501',null,'deactivated membership cannot select workspace');
select pg_temp.ss_session_as(5,313);
select lives_ok(format('select public.set_mobile_push_workspace(%L)',pg_temp.ss_id(10)),'mismatched session selection is a no-op');
reset role;
select is((select count(*) from private.mobile_push_workspaces where session_id=pg_temp.ss_id(313)),0::bigint,'mismatched session cannot change notification binding');
select is((select org_id from private.mobile_push_workspaces where session_id=pg_temp.ss_id(325)),pg_temp.ss_id(10),'pending-MFA selection records only the proved workspace');
set local role authenticated;

select pg_temp.ss_session_as(5,325,'aal2');
select is(private.is_org_member(pg_temp.ss_id(10)),true,'OIDC with completed MFA opens the workspace');
reset role;
select pg_temp.ss_session(327,5,'password');
insert into public.drive_files(id,org_id,name,created_by) values(pg_temp.ss_id(701),pg_temp.ss_id(10),'Synthetic SSO file.txt',pg_temp.ss_id(5));
set local role service_role;
select throws_ok(format('select public.drive_record_upload(%L,%L,null,%L,null,%L,5,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(5),pg_temp.ss_id(701),pg_temp.ss_id(702),'text/plain',repeat('d',64)),'42501',null,'Drive upload cannot omit mandatory SSO session proof');
select throws_ok(format('select public.drive_record_upload(%L,%L,null,%L,null,%L,5,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(5),pg_temp.ss_id(701),pg_temp.ss_id(702),'text/plain',repeat('d',64),pg_temp.ss_id(327)),'42501',null,'Drive upload rejects a password session despite a linked SSO identity');
select throws_ok(format('select public.drive_record_upload(%L,%L,null,%L,null,%L,5,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(5),pg_temp.ss_id(701),pg_temp.ss_id(702),'text/plain',repeat('d',64),pg_temp.ss_id(313)),'42501',null,'Drive upload rejects another user session');
select lives_ok(format('select public.drive_record_upload(%L,%L,null,%L,null,%L,5,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(5),pg_temp.ss_id(701),pg_temp.ss_id(702),'text/plain',repeat('d',64),pg_temp.ss_id(325)),'verified SSO member can record a Drive upload');
reset role;
update public.drive_files set trashed_at=now() where id=pg_temp.ss_id(701);
set local role service_role;
select throws_ok(format('select public.drive_purge_item(%L,%L,null,%L)',pg_temp.ss_id(10),pg_temp.ss_id(5),pg_temp.ss_id(701)),'42501',null,'Drive purge cannot omit mandatory SSO session proof');
select lives_ok(format('select public.drive_purge_item(%L,%L,null,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(5),pg_temp.ss_id(701),pg_temp.ss_id(325)),'verified SSO member can purge an owned trashed Drive file');
reset role;
select is((select count(*) from public.drive_files where id=pg_temp.ss_id(701)),0::bigint,'SSO Drive purge removes the requested owned file');

delete from auth.sessions where id=pg_temp.ss_id(325);
set local role authenticated;
select pg_temp.ss_session_as(5,325,'aal2');
select is(private.is_org_member(pg_temp.ss_id(10)),false,'revoked Auth session cannot retain SSO access');
reset role;
select is((select count(*) from private.workspace_sso_sessions where session_id=pg_temp.ss_id(325)),0::bigint,'session deletion cleans its workspace proof');

-- Auth stamps flows with its own clock, which can run slightly ahead of the database's.
select pg_temp.ss_flow(430,5);
update auth.flow_state set created_at=now()+interval '1 second',auth_code_issued_at=now()+interval '1 second' where id=pg_temp.ss_id(430);
select pg_temp.ss_session(330,5);
update auth.sessions set created_at=now()+interval '1 second' where id=pg_temp.ss_id(330);
select lives_ok(format('select public.prepare_workspace_sso(%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(430)::text),'a flow stamped 1 s ahead of the database clock is accepted');
select lives_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(430),pg_temp.ss_id(5),pg_temp.ss_id(330)),'the skewed flow completes once');
select throws_ok(format('select public.complete_workspace_sso(%L,%L,%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(430),pg_temp.ss_id(5),pg_temp.ss_id(330)),'42501',null,'a reused skewed flow is refused');
select pg_temp.ss_flow(431,5);
update auth.flow_state set created_at=now()+interval '10 seconds',auth_code_issued_at=now()+interval '10 seconds' where id=pg_temp.ss_id(431);
select throws_ok(format('select public.prepare_workspace_sso(%L,%L)',pg_temp.ss_id(10),pg_temp.ss_id(431)::text),'42501',null,'a flow stamped 10 s ahead of the database clock is refused');
select * from finish();
rollback;
