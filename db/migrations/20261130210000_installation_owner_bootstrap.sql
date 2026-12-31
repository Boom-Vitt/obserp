create table private.installation_bootstrap (
  singleton boolean primary key default true check (singleton),
  signup_closed boolean not null default false,
  first_signup_user_id uuid,
  operator_user_id uuid
);
create table private.installation_signup_candidates (
  user_id uuid primary key
);
revoke all on private.installation_bootstrap, private.installation_signup_candidates from public, anon, authenticated, service_role;

insert into private.installation_bootstrap(singleton, signup_closed, operator_user_id)
select true, exists(select 1 from auth.users), (
  select u.id from auth.users u
  where exists(select 1 from public.memberships m where m.user_id=u.id and m.role='owner' and m.deactivated_at is null)
  order by u.created_at nulls last, u.id limit 1
);

-- Auth runs this hook before public signup, while trusted admin creation bypasses it.
create function public.installation_before_user_created(event jsonb)
returns jsonb language plpgsql security definer set search_path='' as $$
declare candidate uuid := (event->'user'->>'id')::uuid;
begin
  if candidate is null or candidate='00000000-0000-0000-0000-000000000000'::uuid then
    raise exception 'Invalid signup account' using errcode='22023';
  end if;
  -- Auth 2.197 creates a different UUID after its external-provider hook.
  if event->'user'->'app_metadata'->>'provider' is distinct from 'email' then
    return jsonb_build_object('error', jsonb_build_object('http_code',403,'message','Create the first account using email. Later accounts require an owner or admin invitation.'));
  end if;
  if (select signup_closed from private.installation_bootstrap where singleton) then
    return jsonb_build_object('error', jsonb_build_object('http_code',403,'message','Public signup is closed. Ask an owner or admin for an invitation.'));
  end if;
  insert into private.installation_signup_candidates(user_id) values(candidate) on conflict do nothing;
  return '{}'::jsonb;
end;
$$;
revoke all on function public.installation_before_user_created(jsonb) from public, anon, authenticated, service_role;
do $$ begin
  if exists(select 1 from pg_catalog.pg_roles where rolname='boombignose_auth') then
    grant execute on function public.installation_before_user_created(jsonb) to boombignose_auth;
  end if;
  if exists(select 1 from pg_catalog.pg_roles where rolname='supabase_auth_admin') then
    grant usage on schema public to supabase_auth_admin;
    grant execute on function public.installation_before_user_created(jsonb) to supabase_auth_admin;
  end if;
end $$;

create function private.claim_installation_signup()
returns trigger language plpgsql security definer set search_path='' as $$
declare is_public boolean; claimed boolean;
begin
  select exists(select 1 from private.installation_signup_candidates where user_id=new.id) into is_public;
  -- A row update rechecks eligibility after waiting for a competing signup transaction.
  update private.installation_bootstrap
  set signup_closed=true,
      first_signup_user_id=case when is_public then new.id else first_signup_user_id end,
      operator_user_id=case when is_public then new.id else operator_user_id end
  where singleton and not signup_closed returning true into claimed;
  if is_public and claimed is not true then
    raise exception 'Public signup is closed. Ask an owner or admin for an invitation.' using errcode='42501';
  end if;
  delete from private.installation_signup_candidates where user_id=new.id;
  return new;
end;
$$;
revoke all on function private.claim_installation_signup() from public, anon, authenticated, service_role;
create trigger claim_installation_signup before insert on auth.users
for each row execute function private.claim_installation_signup();

create function public.current_machine_operator()
returns boolean language sql stable security definer set search_path='' as $$
  select coalesce((select operator_user_id=auth.uid() from private.installation_bootstrap where singleton),false);
$$;
revoke all on function public.current_machine_operator() from public, anon, service_role;
grant execute on function public.current_machine_operator() to authenticated;

create function public.installation_signup_open()
returns boolean language sql stable security definer set search_path='' as $$
  select coalesce((select not signup_closed from private.installation_bootstrap where singleton),false);
$$;
revoke all on function public.installation_signup_open() from public, anon, authenticated;
grant execute on function public.installation_signup_open() to service_role;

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
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(target,actor,'workspace',target,'workspace_provisioned','Workspace and owner provisioned');
  update public.workspace_requests set org_id=target where user_id=actor and key=p_key;
  return target;
end;
$$;
