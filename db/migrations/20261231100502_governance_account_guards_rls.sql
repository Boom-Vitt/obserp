-- #358. Keep the first governance migration immutable across landing attempts.
begin;

-- Resolve the SSO exclusions once for the statement on both row images.
do $$
declare t text;
begin
 foreach t in array array['workspace_it_policies','it_governance_audit','account_invites'] loop
   execute format('alter policy workspace_sso_session on public.%I
     using (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]))
     with check (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]))',t);
 end loop;
end $$;

do $$
declare
 t text;
 writer constant text := $policy$
   (org_id=any((select private.module_org_ids('{assistant}'))::uuid[])
    or org_id=any((select private.governance_orgs('{technology_ops}'))::uuid[]))
   and org_id=any((select private.ai_bot_publisher_org_ids())::uuid[])
 $policy$;
begin
 foreach t in array array['ai_bots','ai_bot_acl'] loop
   -- A bot writer needs both the module (or the scoped IT exception) and
   -- current publishing authority. Reuse the same predicate on both row images.
   execute format('alter policy guardrail_module_insert on public.%I with check (%s)',t,writer);
   execute format('alter policy guardrail_module_update on public.%I using (%s) with check (%s)',t,writer,writer);
   execute format('alter policy guardrail_module_delete on public.%I using (%s)',t,writer);
 end loop;
end $$;

-- Check offers at issuance, before a trusted invitation acceptance inserts
-- both the membership and its synchronized role rows on behalf of the recipient.
create policy privileged_invite_insert on public.invitations as restrictive for insert to authenticated
 with check ((role not in ('owner','admin') and not role_keys && array['owner','admin','technology_ops'])
   or org_id=any((select private.governance_orgs('{owner}'))::uuid[]));
create policy privileged_invite_update on public.invitations as restrictive for update to authenticated
 using ((role not in ('owner','admin') and not role_keys && array['owner','admin','technology_ops'])
   or org_id=any((select private.governance_orgs('{owner}'))::uuid[]));

-- Native account commands and authenticated role RPCs share the same lock
-- and active-owner test, including pending invitations.
create function private.require_other_owner(o uuid,u uuid) returns void language plpgsql set search_path='' as $$
begin
 perform 1 from public.organizations where id=o for update;
 if found and not exists(select from public.memberships m join auth.users a on a.id=m.user_id
   where m.org_id=o and m.user_id<>u and m.role='owner' and m.deactivated_at is null
     and private.governance_login_active(a))
 then raise exception 'last_owner_protected' using errcode='23514'; end if;
end $$;
revoke all on function private.require_other_owner(uuid,uuid) from public,anon,authenticated,service_role;

-- SECURITY INVOKER is deliberate. Direct API writes must go through the
-- authorized commands. A definer RPC changes current_user but preserves the
-- originating SET ROLE, whereas maintenance after RESET ROLE may have stale JWTs.
create or replace function private.protect_account() returns trigger language plpgsql security invoker set search_path='' as $$
declare o uuid:=coalesce(new.org_id,old.org_id); u uuid:=coalesce(new.user_id,old.user_id);
begin
 if current_user in ('authenticated','anon') then raise insufficient_privilege; end if;
 if session_user not in ('authenticated','anon') and current_setting('role',true) not in ('authenticated','anon') then
   if tg_op='DELETE' then return old; end if;
   return new;
 end if;

 if tg_table_name='memberships' then
   -- Includes accept_workspace_invitation's INSERT ... ON CONFLICT DO NOTHING.
   if tg_op='INSERT' then return new; end if;
   if tg_op='UPDATE' and old.role='owner' and new.deactivated_at is not null then
     raise exception 'demote_owner_before_suspend' using errcode='23514';
   end if;
   if old.role='owner' and (tg_op='DELETE' or new.role<>'owner') then
     perform private.require_other_owner(o,u);
   end if;
 elsif tg_op='INSERT' and u=auth.uid() and new.assigned_by is distinct from auth.uid() then
   -- Membership synchronization and invited roles are assigned by the system
   -- or inviter. set_member_roles always records the requesting actor.
   return new;
 end if;
 if private.governance_role(o,auth.uid()) is distinct from 'owner'
    and (coalesce(to_jsonb(new)->>'role',to_jsonb(new)->>'role_key') in ('owner','admin','technology_ops')
      or coalesce(to_jsonb(old)->>'role',to_jsonb(old)->>'role_key') in ('owner','admin','technology_ops')
      or exists(select from public.user_roles where org_id=o and user_id=u and role_key in ('owner','admin','technology_ops')))
 then raise insufficient_privilege; end if;
 if tg_op='DELETE' then return old; end if;
 return new;
end $$;
revoke all on function private.protect_account() from public,anon,authenticated,service_role;

-- The native auth role calls this definer directly with a verified actor.
-- Keep all admission checks and grants, adding the active-owner check under
-- the workspace lock before the role change. Fail if the command has drifted.
do $$
declare
 original text:=pg_get_functiondef('public.manage_org_member(uuid,uuid,jsonb,text,text,timestamptz)'::regprocedure);
 marker constant text:=$marker$ elsif op='roles' then
   update public.memberships set role=base::public.role_enum,$marker$;
begin
 if position(marker in original)=0 then raise exception 'manage_org_member role command changed'; end if;
 execute replace(original,marker,$guard$ elsif op='roles' then
   if target.role='owner' and base<>'owner' then perform private.require_other_owner(o,u); end if;
   update public.memberships set role=base::public.role_enum,$guard$);
end $$;
commit;
