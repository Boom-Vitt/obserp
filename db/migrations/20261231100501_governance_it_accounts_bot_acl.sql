-- #358. Governance is tied to active memberships, never to a client-supplied role.
begin;
alter table public.roles disable trigger guard_role_catalog;
update public.roles set name_en='IT / AI Admin', name_th='ฝ่าย IT / ดูแลระบบ AI' where key='technology_ops';
alter table public.roles enable trigger guard_role_catalog;
create table public.rls_table_registry(table_name text primary key);
create table public.workspace_it_policies(
 org_id uuid primary key references public.organizations on delete cascade,
 it_can_create_bots boolean not null default true,
 it_can_train_bots boolean not null default true,
 it_can_publish_bots_without_owner boolean not null default false,
 it_can_manage_external_apis boolean not null default true,
 it_can_create_staff_accounts boolean not null default false,
 it_can_view_staff_chats_redacted boolean not null default true
);
create table public.it_governance_audit(
 id uuid primary key default gen_random_uuid(), org_id uuid not null references public.organizations,
 actor_user_id uuid not null, actor_role text not null, action text not null,
 target_type text not null, target_id text, summary text not null, created_at timestamptz not null default now()
);
create index governance_audit_org_time on public.it_governance_audit(org_id,created_at desc);
create table public.account_invites(
 id uuid primary key default gen_random_uuid(), org_id uuid not null, user_id uuid not null,
 email text not null, full_name text not null, base_role text not null, roles jsonb not null,
 branches jsonb not null, bot_ids jsonb not null, mfa_mode text not null,
 token_hash text unique not null check(token_hash ~ '^[0-9a-f]{64}$'),
 expires_at timestamptz not null, redeemed_at timestamptz, created_by uuid not null, created_at timestamptz not null default now(),
 foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
create index account_invites_member on public.account_invites(org_id,user_id);
alter table public.memberships add column account_branches text[] not null default '{}';

do $$
declare t text;
begin
 foreach t in array array['rls_table_registry','workspace_it_policies','it_governance_audit','account_invites'] loop
   execute format('alter table public.%I enable row level security',t);
   execute format('alter table public.%I force row level security',t);
   execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
   execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',t);
   if t <> 'rls_table_registry' then
     execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using (private.workspace_sso_allowed(org_id)) with check (private.workspace_sso_allowed(org_id))',t);
   end if;
   insert into public.rls_table_registry values(t);
   insert into private.guardrail_table_rules values('public',t,'shared','{}','{}','Workspace governance with explicit role or server-only access');
 end loop;
end $$;
-- Existing and newly provisioned workspaces start with the same defaults.
insert into public.workspace_it_policies(org_id) select id from public.organizations;
create function private.seed_workspace_it_policy() returns trigger language plpgsql security definer set search_path='' as $$
begin
 insert into public.workspace_it_policies(org_id) values(new.id) on conflict do nothing;
 return new;
end $$;
revoke all on function private.seed_workspace_it_policy() from public,anon,authenticated,service_role;
create trigger seed_workspace_it_policy after insert on public.organizations
 for each row execute function private.seed_workspace_it_policy();

create policy server_only on public.rls_table_registry as restrictive for all using(false) with check(false);
create policy server_only on public.account_invites as restrictive for all using(false) with check(false);
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
 select table_name,column_name,case when column_name in ('email','full_name','user_id','actor_user_id','created_by','token_hash') then 'personal' else 'internal' end,'unverified',true
 from information_schema.columns where table_schema='public'
 and (table_name in ('rls_table_registry','workspace_it_policies','it_governance_audit','account_invites')
 or (table_name='memberships' and column_name='account_branches')) on conflict do nothing;

-- An invited owner must never enter the former-member retention queue.
-- Until redemption the login has no credential and cannot count as an active owner.
create function private.governance_login_active(a auth.users) returns boolean language sql stable set search_path='' as $$
 select a.deleted_at is null and (a.banned_until is null or a.banned_until<=now())
   and not (coalesce(a.encrypted_password,'')='' and coalesce(a.raw_app_meta_data->>'obserp_must_change_password','false')='true')
$$;
revoke all on function private.governance_login_active(auth.users) from public,anon,authenticated,service_role;

create function private.governance_role(o uuid,u uuid) returns text language sql stable security definer set search_path='' as $$
 select case when m.role in ('owner','admin') then m.role::text
   when exists(select from public.user_roles r where r.org_id=o and r.user_id=u and r.role_key='technology_ops'
    and not exists(select from public.staff_role_bindings b where (b.org_id,b.user_id,b.role_key)=(o,u,r.role_key) and not b.active))
   then 'technology_ops' else m.role::text end
 from public.memberships m join auth.users a on a.id=m.user_id
 where m.org_id=o and m.user_id=u and m.deactivated_at is null and private.governance_login_active(a)
$$;
revoke all on function private.governance_role(uuid,uuid) from public,anon,authenticated,service_role;
create function private.governance_orgs(allowed text[]) returns uuid[] language sql stable security definer set search_path='' as $$
 select array(select o from unnest(private.member_org_ids()) o where private.governance_role(o,auth.uid())=any(allowed))
$$;
revoke all on function private.governance_orgs(text[]) from public,anon,service_role;
grant execute on function private.governance_orgs(text[]) to authenticated;
grant select,insert,update,delete on public.workspace_it_policies to authenticated;
create policy policy_read on public.workspace_it_policies for select to authenticated
 using(org_id=any((select private.governance_orgs('{owner,admin,technology_ops}'))::uuid[]));
create policy policy_owner on public.workspace_it_policies for all to authenticated
 using(org_id=any((select private.governance_orgs('{owner}'))::uuid[]))
 with check(org_id=any((select private.governance_orgs('{owner}'))::uuid[]));
grant select,insert on public.it_governance_audit to authenticated;
create policy audit_read on public.it_governance_audit for select to authenticated
 using(org_id=any((select private.governance_orgs('{owner}'))::uuid[]));
create policy audit_insert on public.it_governance_audit for insert to authenticated
 with check(actor_user_id=(select auth.uid()) and actor_role in ('owner','admin','technology_ops')
   and org_id=any(private.governance_orgs(array[actor_role])));

-- RLS alone cannot constrain the table owner or privileged definer functions.
create function private.reject_governance_audit_change() returns trigger language plpgsql set search_path='' as $$
begin
 raise exception 'Governance audit is append-only' using errcode='42501';
end $$;
revoke all on function private.reject_governance_audit_change() from public,anon,authenticated,service_role;
create trigger governance_audit_immutable before update or delete on public.it_governance_audit
 for each row execute function private.reject_governance_audit_change();

-- Check every membership. A privileged user in another workspace cannot use a guest exemption.
create function public.account_guest_exempt(u uuid) returns boolean language sql stable security definer set search_path='' as $$
 select exists(select from auth.users a where a.id=u and a.raw_app_meta_data->>'obserp_mfa_mode'='exempt_demo_guest')
 and exists(select from public.memberships m where m.user_id=u and m.role='member' and m.deactivated_at is null)
 and not exists(select from public.memberships m where m.user_id=u and m.role<>'member')
 and not exists(select from public.user_roles r where r.user_id=u and r.role_key in ('owner','admin','technology_ops'))
$$;
revoke all on function public.account_guest_exempt(uuid) from public,anon,authenticated,service_role;

create or replace function private.session_assurance_allowed()
returns boolean language plpgsql stable security definer set search_path = '' as $$
declare actor_id uuid; claims jsonb;
begin
  if session_user in ('postgres', 'boombignose')
    and pg_catalog.current_setting('role', true) in ('none', 'postgres', 'boombignose') then return true; end if;
  if not private.account_session_live() then return false; end if;
  actor_id := auth.uid();
  claims := auth.jwt();
  if exists(select from auth.users u where u.id=actor_id and u.raw_app_meta_data->>'obserp_must_change_password'='true') then return false; end if;
  if public.account_guest_exempt(actor_id) and claims->>'aal' in ('aal1','aal2') then return true; end if;
  if coalesce((select totp_required from private.authentication_policy where singleton), true) then
    return coalesce(claims ->> 'aal' = 'aal2' and exists (
      select 1 from auth.mfa_factors f where f.user_id = actor_id
        and f.factor_type = 'totp' and f.status = 'verified'
    ), false);
  end if;
  if claims ->> 'aal' = 'aal2' then return true; end if;
  if claims ->> 'aal' = 'aal1' then
    return not exists (select 1 from auth.mfa_factors f where f.user_id = actor_id and f.status = 'verified');
  end if;
  return false;
end;
$$;

create or replace function public.session_context(p_org_id uuid default null, p_mfa_required boolean default true)
returns table (
  session_valid boolean,
  user_id uuid,
  session_id text,
  email text,
  assurance text,
  has_verified_totp boolean,
  org_id uuid,
  org_name text,
  role public.role_enum,
  permissions text[],
  segment text,
  locale text,
  display_mode text,
  sso_org_id uuid
)
language plpgsql stable security definer set search_path = '' as $$
declare
  v_uid uuid := auth.uid();
  v_claims jsonb := auth.jwt();
  v_email text;
  v_aal text;
  v_factor boolean;
  v_totp boolean;
  v_orgs uuid[];
  v_org uuid;
  v_org_name text;
  v_role public.role_enum;
  v_permissions text[];
  v_segment text;
  v_locale text;
  v_display_mode text;
  v_sso uuid;
begin
  if v_uid is null then return; end if;
  if not private.account_session_live() then
    return query select false, null::uuid, null::text, null::text, 'unavailable'::text, false,
      null::uuid, null::text, null::public.role_enum, null::text[], null::text, null::text, null::text, null::uuid;
    return;
  end if;
  v_aal := v_claims ->> 'aal';
  select count(*) > 0, coalesce(bool_or(f.factor_type = 'totp'), false) into v_factor, v_totp
    from auth.mfa_factors f where f.user_id = v_uid and f.status = 'verified';
  if public.account_guest_exempt(v_uid) then
    p_mfa_required := false;
    v_factor := false;
    v_totp := false;
  end if;
  if private.session_assurance_allowed() then
    v_orgs := private.member_org_ids();
    select m.org_id, m.role into v_org, v_role from public.memberships m
      where m.user_id = v_uid and m.org_id = any (v_orgs)
      order by (m.org_id = p_org_id) desc nulls last, m.created_at, m.org_id limit 1;
    if v_org is not null then
      select o.name into v_org_name from public.organizations o where o.id = v_org;
      v_permissions := public.my_permissions(v_org);
    end if;
    select p.segment, p.locale, p.display_mode into v_segment, v_locale, v_display_mode
      from public.profiles p where p.id = v_uid;
  end if;
  if v_org is null then v_sso := public.required_workspace_sso(); end if;
  select u.email::text into v_email from auth.users u where u.id = v_uid;
  return query select true, v_uid, v_claims ->> 'session_id', v_email,
    private.assurance_step(coalesce(p_mfa_required, true), v_totp, v_factor, v_aal), v_totp,
    v_org, v_org_name, v_role, v_permissions, v_segment, v_locale, v_display_mode, v_sso;
end;
$$;

-- Bot governance is shared across workspaces' assistant and IT roles. Keep
-- staff's assistant access check, session assurance, SSO and per-bot checks.
-- Do not grant IT any blanket assistant module permissions.
update private.guardrail_table_rules set access_kind='shared',read_modules='{}',write_modules='{}',
 reason='Assistant readers and workspace IT. Writes require active bot governance authority.'
 where schema_name='public' and table_name in ('ai_bots','ai_bot_acl');
do $$
declare t text;
begin
 foreach t in array array['ai_bots','ai_bot_acl'] loop
   execute format('alter policy guardrail_module_read on public.%I using
    (org_id=any((select private.module_org_ids(''{assistant}''))::uuid[]) or org_id=any((select private.governance_orgs(''{technology_ops}''))::uuid[]))',t);
   execute format('alter policy module_view on public.%I using
    (org_id=any((select private.module_action_org_ids(''assistant'',''access''))::uuid[]) or org_id=any((select private.governance_orgs(''{technology_ops}''))::uuid[]))',t);
   execute format('alter policy guardrail_module_insert on public.%I with check
    (org_id=any((select private.ai_bot_publisher_org_ids())::uuid[]))',t);
   execute format('alter policy guardrail_module_update on public.%I using
    (org_id=any((select private.ai_bot_publisher_org_ids())::uuid[])) with check
    (org_id=any((select private.ai_bot_publisher_org_ids())::uuid[]))',t);
   execute format('alter policy guardrail_module_delete on public.%I using
    (org_id=any((select private.ai_bot_publisher_org_ids())::uuid[]))',t);
 end loop;
end $$;

alter table public.ai_bots alter column visibility set default 'roles';
create or replace function private.ai_bot_publisher_org_ids()
returns uuid[] language sql stable security definer set search_path='' as $$
 select array(select o from unnest(private.governance_orgs('{owner,admin,technology_ops}')) o
 left join public.workspace_it_policies p on p.org_id=o
 where (private.governance_role(o,auth.uid()) in ('owner','admin') or coalesce(p.it_can_create_bots,true))
 and not exists(select from public.user_roles r where r.org_id=o and r.user_id=auth.uid() and r.role_key='internal_audit'))
$$;
create or replace function private.ai_bot_access_ids(p_mode text default 'read')
returns uuid[] language sql stable security definer set search_path = '' as $$
  with my_orgs as (
    select unnest(private.member_org_ids()) as org_id
  ),
  my_pub_orgs as (
    select unnest(private.ai_bot_publisher_org_ids()) as org_id
  ),
  my_subjects as (
    select o.org_id, 'user'::text as subject_type, (select auth.uid())::text as subject_id
    from my_orgs o where (select auth.uid()) is not null
    union
    select m.org_id, 'role'::text, m.role::text
    from public.memberships m
    join my_orgs o on o.org_id = m.org_id
    where m.user_id = (select auth.uid()) and m.deactivated_at is null
    union
    select ur.org_id, 'role'::text, ur.role_key
    from public.user_roles ur
    join my_orgs o on o.org_id = ur.org_id
    where ur.user_id = (select auth.uid())
      and not exists (
        select 1 from public.staff_role_bindings sb
        where sb.org_id = ur.org_id and sb.user_id = ur.user_id and sb.role_key = ur.role_key and sb.active is false
      )
    union
    select m.org_id, 'branch'::text, unnest(m.account_branches)
    from public.memberships m join my_orgs o on o.org_id=m.org_id
    where m.user_id=auth.uid() and m.deactivated_at is null
    union
    select e.org_id, 'branch'::text, e.home_branch
    from public.hr_ssf_employees e
    join my_orgs o on o.org_id = e.org_id
    where e.member_id = (select auth.uid())
      and (e.termination_date is null or e.termination_date > current_date)
      and e.home_branch is not null
    union
    select sb.org_id, 'branch'::text, sc
    from public.staff_role_bindings sb
    join my_orgs o on o.org_id = sb.org_id
    cross join lateral unnest(sb.site_codes) sc
    where sb.user_id = (select auth.uid()) and sb.active
    union
    select p.org_id, 'department'::text, p.department_id::text
    from public.org_positions p
    join my_orgs o on o.org_id = p.org_id
    where p.user_id = (select auth.uid()) and p.department_id is not null
    union
    select sb.org_id, 'department'::text, dc
    from public.staff_role_bindings sb
    join my_orgs o on o.org_id = sb.org_id
    cross join lateral unnest(sb.department_codes) dc
    where sb.user_id = (select auth.uid()) and sb.active
  )
  select coalesce(array_agg(b.id), '{}'::uuid[])
  from public.ai_bots b
  join my_orgs o on o.org_id = b.org_id
  where case p_mode
    when 'read' then private.governance_role(b.org_id,auth.uid())='owner'
      or (b.visibility='private' and b.owner_user_id=auth.uid())
      or (b.visibility<>'private' and (b.is_system_default or b.visibility='org'
          or private.governance_role(b.org_id,auth.uid()) in ('admin','technology_ops')
          or exists(select from public.ai_bot_acl a join my_subjects s using(org_id,subject_type,subject_id)
                    where a.org_id=b.org_id and a.bot_id=b.id)))
    when 'manage' then b.org_id in (select org_id from my_pub_orgs)
      and (b.visibility<>'private' or b.owner_user_id=auth.uid() or private.governance_role(b.org_id,auth.uid())='owner')
    when 'curate_shared' then b.visibility<>'private' and b.org_id in (select org_id from my_pub_orgs)
    else false end;
$$;
create or replace function public.ai_bot_acl_subjects(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
begin
  if (select auth.uid()) is null or p_org_id is null
     or not private.session_assurance_allowed()
     or p_org_id = any(private.sso_blocked_org_ids())
     or not private.is_org_member(p_org_id)
     or not (p_org_id=any(private.ai_bot_publisher_org_ids())) then
    raise exception 'Bot publisher permission required' using errcode = '42501';
  end if;

  return jsonb_build_object(
    'users', coalesce((
      select jsonb_agg(distinct m.user_id::text order by m.user_id::text)
      from public.memberships m
      where m.org_id = p_org_id and m.deactivated_at is null
    ), '[]'::jsonb),
    'roles', coalesce((
      select jsonb_agg(distinct r.key order by r.key)
      from public.roles r
      where r.org_id is null or r.org_id = p_org_id
    ), '[]'::jsonb),
    'branches', coalesce((
      select jsonb_agg(distinct b.code order by b.code)
      from (
        select ob.branch_code as code
        from public.org_branches ob
        where ob.org_id = p_org_id and ob.branch_code is not null and btrim(ob.branch_code) <> ''
        union
        select os.site_code as code
        from public.org_sites os
        where os.org_id = p_org_id and os.site_code is not null and btrim(os.site_code) <> ''
        union
        select sc as code
        from public.staff_role_bindings sb
        cross join lateral unnest(sb.site_codes) sc
        where sb.org_id = p_org_id and sb.active and sc is not null and btrim(sc) <> ''
      ) b
    ), '[]'::jsonb),
    'departments', coalesce((
      select jsonb_agg(distinct d.code order by d.code)
      from (
        select od.id::text as code
        from public.org_departments od
        where od.org_id = p_org_id
        union
        select hdc.department_code as code
        from public.hospital_department_catalog hdc
        where hdc.org_id = p_org_id and hdc.department_code is not null and btrim(hdc.department_code) <> ''
        union
        select dc as code
        from public.staff_role_bindings sb
        cross join lateral unnest(sb.department_codes) dc
        where sb.org_id = p_org_id and sb.active and dc is not null and btrim(dc) <> ''
      ) d
    ), '[]'::jsonb)
  );
end $$;
-- INSERT ... RETURNING runs before a stable access-ID query can see the
-- newly inserted bot. Check governors against the returned row directly.
alter policy ai_bots_read on public.ai_bots using (
 org_id=any((select private.member_org_ids())::uuid[]) and (
 org_id=any((select private.governance_orgs('{owner}'))::uuid[])
 or ((visibility<>'private' or owner_user_id=(select auth.uid())) and org_id=any((select private.governance_orgs('{admin,technology_ops}'))::uuid[]))
 or id=any((select private.ai_bot_access_ids('read'))::uuid[])));
drop policy ai_bots_insert on public.ai_bots;
drop policy ai_bots_update on public.ai_bots;
drop policy ai_bots_delete on public.ai_bots;
create policy ai_bots_insert on public.ai_bots for insert to authenticated
 with check(org_id=any((select private.ai_bot_publisher_org_ids())::uuid[]) and not is_system_default
 and (owner_user_id is null or owner_user_id=(select auth.uid())));
create policy ai_bots_update on public.ai_bots for update to authenticated
 using(id=any((select private.ai_bot_access_ids('manage'))::uuid[]))
 with check(org_id=any((select private.ai_bot_publisher_org_ids())::uuid[]));
create policy ai_bots_delete on public.ai_bots for delete to authenticated
 using(not is_system_default and id=any((select private.ai_bot_access_ids('manage'))::uuid[]));

-- The shared write guard must still allow the server's idempotent default
-- seeder. Pin the change to the two governance tables in the current body.
do $$
declare original text:=pg_get_functiondef('private.guard_module_action()'::regprocedure);
 marker text:='  module_key:=private.module_for_table(tg_table_name,row_data);';
begin
 if position(marker in original)=0 then raise exception 'guard_module_action changed'; end if;
 execute replace(original,marker,$guard$
  if tg_table_name in ('ai_bots','ai_bot_acl') then
    if tg_table_name='ai_bots' and tg_op='INSERT' and row_data->>'is_system_default'='true'
      and private.has_module_action(target_org,'assistant','access') then return new; end if;
    if not (target_org=any(private.ai_bot_publisher_org_ids())) then raise insufficient_privilege; end if;
    if tg_op='UPDATE' and new.org_id<>old.org_id then raise insufficient_privilege; end if;
    if tg_op='DELETE' then return old; end if;
    return new;
  end if;
$guard$||marker);
end $$;

-- Existing ACL policies use both publisher_org_ids and access_ids('manage').
-- Fail explicitly on unauthorized writes, even when UPDATE/DELETE would filter every row.
create function private.require_bot_writer() returns trigger language plpgsql security definer set search_path='' as $$
begin
 if current_setting('role',true)='authenticated' and pg_trigger_depth()=1
    and cardinality(private.ai_bot_publisher_org_ids())=0 then raise insufficient_privilege; end if;
 return null;
end $$;
revoke all on function private.require_bot_writer() from public,anon,authenticated,service_role;
create trigger require_bot_writer before update or delete on public.ai_bots for each statement execute function private.require_bot_writer();
create trigger require_bot_writer before insert or update or delete on public.ai_bot_acl for each statement execute function private.require_bot_writer();

create or replace function private.guard_ai_bot_governance() returns trigger language plpgsql security definer set search_path='' as $$
begin
 if current_setting('role',true) is distinct from 'authenticated' then return new; end if;
 if tg_op='UPDATE' and (new.org_id<>old.org_id or new.id<>old.id or new.is_system_default<>old.is_system_default
   or (new.owner_user_id is distinct from old.owner_user_id and new.owner_user_id is distinct from auth.uid())) then
   raise insufficient_privilege;
 end if;
 if not new.is_system_default and new.visibility='org' and (tg_op='INSERT' or old.visibility<>'org')
    and private.governance_role(new.org_id,auth.uid())='technology_ops'
    and not coalesce((select it_can_publish_bots_without_owner from public.workspace_it_policies where org_id=new.org_id),false)
 then raise insufficient_privilege; end if;
 return new;
end $$;
create trigger ai_bots_insert_guard before insert on public.ai_bots for each row execute function private.guard_ai_bot_governance();

-- Serialize owner removals and cover older role RPCs as well as the account API.
create function private.protect_account() returns trigger language plpgsql security definer set search_path='' as $$
declare o uuid:=coalesce(new.org_id,old.org_id); u uuid:=coalesce(new.user_id,old.user_id);
begin
 if tg_table_name='memberships' and tg_op<>'INSERT' then
   if tg_op='UPDATE' and old.role='owner' and new.deactivated_at is not null then
     raise exception 'demote_owner_before_suspend' using errcode='23514';
   end if;
   if old.role='owner' and old.deactivated_at is null and (tg_op='DELETE' or new.role<>'owner') then
     perform 1 from public.organizations where id=o for update;
     if found and not exists(select from public.memberships m join auth.users a on a.id=m.user_id
       where m.org_id=o and m.user_id<>u and m.role='owner' and m.deactivated_at is null
         and private.governance_login_active(a))
     then raise exception 'last_owner_protected' using errcode='23514'; end if;
   end if;
 end if;
 if auth.uid() is not null and private.governance_role(o,auth.uid()) is distinct from 'owner'
    and current_setting('role',true)='authenticated'
    and (coalesce(to_jsonb(new)->>'role',to_jsonb(new)->>'role_key') in ('owner','admin','technology_ops')
      or coalesce(to_jsonb(old)->>'role',to_jsonb(old)->>'role_key') in ('owner','admin','technology_ops')
      or exists(select from public.user_roles where org_id=o and user_id=u and role_key in ('owner','admin','technology_ops')))
    and exists(select from public.memberships where org_id=o and user_id=auth.uid())
 then raise insufficient_privilege; end if;
 if tg_op='DELETE' then return old; end if;
 return new;
end $$;
revoke all on function private.protect_account() from public,anon,authenticated,service_role;
create trigger protect_account before insert or update of role,deactivated_at or delete on public.memberships for each row execute function private.protect_account();
create trigger protect_account before insert or update or delete on public.user_roles for each row execute function private.protect_account();
-- Account admission uses the native auth connection. API roles have no EXECUTE
-- privilege. The daemon supplies both IDs from its verified, live actor.
create function private.account_member(o uuid,u uuid,actor uuid) returns jsonb language sql stable security definer set search_path='' as $$
 select jsonb_strip_nulls(jsonb_build_object('id',u,'name',coalesce(p.full_name,a.email,''),'email',coalesce(a.email,''),
  'base_role',m.role,'active',m.deactivated_at is null and private.governance_login_active(a),
  'roles',array(select role_key from public.user_roles where org_id=o and user_id=u order by role_key),
  'branches',m.account_branches,'bot_ids',array(
    select acl.bot_id from public.ai_bot_acl acl join public.ai_bots b on b.org_id=acl.org_id and b.id=acl.bot_id
    where acl.org_id=o and acl.subject_type='user' and acl.subject_id=u::text
      and (b.visibility<>'private' or b.owner_user_id=actor or private.governance_role(o,actor)='owner')),
  'must_change_password',coalesce(a.raw_app_meta_data->>'obserp_must_change_password'='true',false),
  'mfa_mode',case when public.account_guest_exempt(u) then 'exempt_demo_guest' else 'enroll_first_login' end,
  'last_sign_in_at',a.last_sign_in_at))
 from public.memberships m join auth.users a on a.id=m.user_id left join public.profiles p on p.id=m.user_id
 where m.org_id=o and m.user_id=u
$$;
revoke all on function private.account_member(uuid,uuid,uuid) from public,anon,authenticated,service_role;
create function public.account_directory(o uuid,actor uuid) returns jsonb language plpgsql stable security definer set search_path='' as $$
declare ar text:=private.governance_role(o,actor);
begin
 if ar is null or ar not in ('owner','admin','technology_ops') then raise insufficient_privilege; end if;
 return jsonb_build_object(
 'members',array(select private.account_member(o,m.user_id,actor) from public.memberships m where m.org_id=o order by m.created_at,m.user_id),
 'roles',array(select jsonb_build_object('key',r.key,'en',r.name_en,'th',r.name_th,'base_role',r.base_role)
   from public.roles r where r.org_id is null or r.org_id=o order by r.position),
 'branches',array(select jsonb_build_object('code',b.branch_code,'name',b.name) from public.org_branches b where b.org_id=o and b.active order by b.branch_code),
 'bots',array(select jsonb_build_object('id',b.id,'name',b.name,'visibility',b.visibility,'access_count',
  (select count(*) from public.ai_bot_acl acl where acl.org_id=o and acl.bot_id=b.id))
  from public.ai_bots b where b.org_id=o and (ar='owner' or b.visibility<>'private' or b.owner_user_id=actor)
  order by b.name,b.id));
end $$;
revoke all on function public.account_directory(uuid,uuid) from public,anon,authenticated,service_role;

create function public.manage_org_member(o uuid,actor uuid,c jsonb,pass_hash text,invite_hash text,expiry timestamptz)
returns jsonb language plpgsql security definer set search_path='' as $$
declare
 u uuid:=(c->>'id')::uuid; op text:=c->>'action'; ar text; target public.memberships;
 base text:=c->>'base_role'; mode text:=c->>'mfa_mode'; email_key text:=lower(btrim(c->>'email'));
 keys text[]:=array(select jsonb_array_elements_text(nullif(c->'roles','null')));
 branches text[]:=array(select jsonb_array_elements_text(nullif(c->'branches','null')));
 bots uuid[]:=array(select jsonb_array_elements_text(nullif(c->'bot_ids','null'))::uuid);
 can_invite boolean; can_bot boolean; active boolean:=(c->>'active')::boolean; result jsonb;
begin
 perform 1 from public.organizations where id=o for update;
 perform 1 from public.memberships where org_id=o and user_id=actor and deactivated_at is null for update;
 ar:=private.governance_role(o,actor);
 select it_can_create_staff_accounts,it_can_create_bots into can_invite,can_bot from public.workspace_it_policies where org_id=o for share;
 if ar is null or ar not in ('owner','admin','technology_ops') or op is null or op not in ('create','roles','status','reset-password') then raise insufficient_privilege; end if;
 if ar='technology_ops' and (op<>'create' or can_invite is not true or base is distinct from 'member'
    or (cardinality(bots)>0 and can_bot is false)) then raise insufficient_privilege; end if;
 if op<>'create' then
   select * into strict target from public.memberships where org_id=o and user_id=u for update;
   if ar<>'owner' and (target.role in ('owner','admin') or exists(select from public.user_roles where org_id=o and user_id=u
      and role_key in ('owner','admin','technology_ops'))) then raise insufficient_privilege; end if;
   -- A workspace administrator must not take over a shared login in another workspace.
   if op in ('status','reset-password') and exists(select from public.memberships where user_id=u and org_id<>o)
     then raise insufficient_privilege; end if;
 end if;
 if op in ('create','roles') then
   if ar<>'owner' and (base in ('admin','owner') or keys && array['owner','admin','technology_ops']) then raise insufficient_privilege; end if;
   if cardinality(keys)=0 or cardinality(keys)>32 or private.base_role_for(keys)::text is distinct from base
      or exists(select from unnest(keys) k where not exists(select from public.roles r where r.key=k and (r.org_id is null or r.org_id=o)))
      or exists(select from unnest(branches) b where not exists(select from public.org_branches r where r.org_id=o and r.branch_code=b and r.active))
      then raise invalid_parameter_value; end if;
 end if;
 if op in ('create','reset-password') and ((pass_hash='')=(invite_hash='') or (invite_hash<>'' and expiry<=now())) then raise invalid_parameter_value; end if;
 if op='create' then
   if mode='exempt_demo_guest' and (ar<>'owner' or base<>'member' or keys && array['owner','admin','technology_ops']) then raise insufficient_privilege; end if;
   if mode is null or mode not in ('exempt_demo_guest','enroll_first_login') or nullif(email_key,'') is null then raise invalid_parameter_value; end if;
   if exists(select from unnest(bots) x(bot_id) where not exists(select from public.ai_bots b where b.org_id=o and b.id=x.bot_id and b.visibility<>'private')) then raise invalid_parameter_value; end if;
   -- Slim auth does not have a unique normalized email index.
   perform pg_advisory_xact_lock(hashtextextended(email_key,358));
   if exists(select from auth.users where lower(btrim(email))=email_key) then raise exception 'email_already_exists' using errcode='23505'; end if;
   insert into auth.users(id,instance_id,aud,role,email,encrypted_password,email_confirmed_at,raw_app_meta_data,raw_user_meta_data,created_at,updated_at)
   values(u,'00000000-0000-0000-0000-000000000000','authenticated','authenticated',email_key,pass_hash,now(),
    jsonb_build_object('provider','email','providers',array['email'],'obserp_must_change_password',true,'obserp_mfa_mode',mode),
    jsonb_build_object('full_name',c->>'name'),now(),now());
   insert into auth.identities(id,user_id,provider_id,identity_data,provider,created_at,updated_at)
   values(gen_random_uuid(),u,u::text,jsonb_build_object('sub',u,'email',email_key,'email_verified',true),'email',now(),now());
   insert into public.profiles(id,full_name) values(u,c->>'name') on conflict(id) do update set full_name=excluded.full_name;
   insert into public.memberships(org_id,user_id,role,account_branches,deactivated_at)
   values(o,u,base::public.role_enum,branches,case when invite_hash<>'' and base<>'owner' then now() end);
   insert into public.ai_bot_acl(org_id,bot_id,subject_type,subject_id,created_by)
     select distinct o,b,'user',u::text,actor from unnest(bots) b;
 elsif op='roles' then
   update public.memberships set role=base::public.role_enum,
    account_branches=case when c->'branches'='null'::jsonb then account_branches else branches end where org_id=o and user_id=u;
   if base<>'member' or keys && array['owner','admin','technology_ops'] then
     update auth.users set raw_app_meta_data=coalesce(raw_app_meta_data,'{}')||'{"obserp_mfa_mode":"enroll_first_login"}' where id=u;
   end if;
 elsif op='status' then
   if not active and target.role='owner' then
     raise exception 'demote_owner_before_suspend' using errcode='23514';
   end if;
   if active is null or (active and exists(
       select from auth.users where id=u and coalesce(encrypted_password,'')=''
         and (target.deactivated_at is not null or raw_app_meta_data->>'obserp_must_change_password'='true')))
     then raise invalid_parameter_value; end if;
   update public.memberships set deactivated_at=case when not active then now() end,deactivated_by=case when not active then actor end where org_id=o and user_id=u;
   update auth.users set banned_until=case when not active then now()+interval '100 years' end,updated_at=now() where id=u;
 elsif op='reset-password' then
   update auth.users set encrypted_password=pass_hash,updated_at=now(),
    raw_app_meta_data=coalesce(raw_app_meta_data,'{}')||'{"obserp_must_change_password":true}' where id=u;
 end if;
 if op in ('create','roles') then
   delete from public.user_roles where org_id=o and user_id=u and role_key<>all(keys);
   insert into public.user_roles(org_id,user_id,role_key,assigned_by) select o,u,k,actor from unnest(keys) k on conflict do nothing;
 end if;
 if op='reset-password' or (op='status' and not active) then
   update public.account_invites set expires_at=now() where org_id=o and user_id=u and redeemed_at is null and expires_at>now();
 end if;
 result:=private.account_member(o,u,actor);
 if op in ('create','reset-password') and invite_hash<>'' then
   insert into public.account_invites(org_id,user_id,email,full_name,base_role,roles,branches,bot_ids,mfa_mode,token_hash,expires_at,created_by)
   values(o,u,result->>'email',result->>'name',result->>'base_role',result->'roles',result->'branches',result->'bot_ids',
     case when op='create' then mode else result->>'mfa_mode' end,invite_hash,expiry,actor);
 end if;
 insert into public.it_governance_audit(org_id,actor_user_id,actor_role,action,target_type,target_id,summary)
 values(o,actor,ar,'account.'||op,'account',u::text,'account.'||op);
 return result;
end $$;
revoke all on function public.manage_org_member(uuid,uuid,jsonb,text,text,timestamptz) from public,anon,authenticated,service_role;

create function public.redeem_account_invite(digest text,pass_hash text) returns text language plpgsql security definer set search_path='' as $$
declare inv public.account_invites;
begin
 select * into inv from public.account_invites where token_hash=digest and redeemed_at is null and expires_at>clock_timestamp();
 if not found then return null; end if;
 perform 1 from public.organizations where id=inv.org_id for update;
 perform 1 from public.memberships where org_id=inv.org_id and user_id=inv.user_id and deactivated_by is null for update;
 if not found then return null; end if;
 update public.account_invites set redeemed_at=clock_timestamp() where id=inv.id and redeemed_at is null and expires_at>clock_timestamp();
 if not found then return null; end if;
 update auth.users set encrypted_password=pass_hash,updated_at=now(),
   raw_app_meta_data=coalesce(raw_app_meta_data,'{}')||'{"obserp_must_change_password":false}'
 where id=inv.user_id and lower(btrim(email))=lower(btrim(inv.email)) and deleted_at is null and (banned_until is null or banned_until<=now());
 if not found then raise insufficient_privilege; end if;
 update public.memberships set deactivated_at=null where org_id=inv.org_id and user_id=inv.user_id;
 return inv.email;
end $$;
revoke all on function public.redeem_account_invite(text,text) from public,anon,authenticated,service_role;
do $$ begin
 if exists(select from pg_roles where rolname='boombignose_auth') then
   grant execute on function public.account_guest_exempt(uuid),public.account_directory(uuid,uuid),
     public.manage_org_member(uuid,uuid,jsonb,text,text,timestamptz),public.redeem_account_invite(text,text) to boombignose_auth;
 end if;
end $$;
commit;
