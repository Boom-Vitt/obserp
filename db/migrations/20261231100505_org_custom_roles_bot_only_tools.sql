-- #358. Custom roles never add a grant to user_roles or staff_role_bindings.
begin;
create table public.org_custom_roles (
 id uuid primary key default gen_random_uuid(),
 org_id uuid not null references public.organizations(id) on delete cascade,
 slug text not null check(slug ~ '^[a-z0-9][a-z0-9_-]{1,47}$'),
 name_th text not null check(length(btrim(name_th)) between 1 and 64),
 name_en text not null check(length(btrim(name_en)) between 1 and 64),
 category text not null check(category in ('bot_only','erp_specialist','executive','it_admin')),
 base_preset text not null default 'member' check(base_preset in ('member','accountant','grp_exec','site_exec','warehouse','sales','hr','technology_ops')),
 allowed_tabs jsonb not null default '[]' check(jsonb_typeof(allowed_tabs)='array'
   and allowed_tabs <@ '["erp","finance","dashboard","data-factory","acl","reminders","settings"]'::jsonb),
 allowed_tools jsonb not null default '[]' check(jsonb_typeof(allowed_tools)='array'
   and not jsonb_path_exists(allowed_tools,'$[*] ? (@.type() != "string")')),
 assigned_bot_ids jsonb not null default '[]' check(jsonb_typeof(assigned_bot_ids)='array'),
 erp_read_only boolean not null default false,
 created_by uuid, created_at timestamptz not null default now(), updated_at timestamptz not null default now(),
 unique(org_id,slug), unique(org_id,id)
);
create table public.org_user_custom_roles (
 org_id uuid not null references public.organizations(id) on delete cascade,
 user_id uuid not null, custom_role_id uuid not null, assigned_by uuid, created_at timestamptz not null default now(),
 primary key(org_id,user_id,custom_role_id),
 foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade,
 foreign key(org_id,custom_role_id) references public.org_custom_roles(org_id,id) on delete cascade
);
create index org_custom_role_members on public.org_user_custom_roles(org_id,custom_role_id);

do $$
declare t text;
begin
 foreach t in array array['org_custom_roles','org_user_custom_roles'] loop
  execute format('alter table public.%I enable row level security',t);
  execute format('alter table public.%I force row level security',t);
  execute format('revoke all on public.%I from public, anon, authenticated, service_role',t);
  execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',t);
  execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[])) with check (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]))',t);
  insert into public.rls_table_registry values(t);
  insert into private.guardrail_table_rules values('public',t,'shared','{}','{}','Workspace custom roles with explicit membership and governance policies');
  insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
   select t,column_name,case when column_name in ('user_id','created_by','assigned_by') then 'personal' else 'internal' end,'unverified',true
   from information_schema.columns where table_schema='public' and table_name=t on conflict do nothing;
 end loop;
end $$;
grant select,insert,delete on public.org_user_custom_roles to authenticated;
grant select,insert,update,delete on public.org_custom_roles to authenticated;

create policy read_assignments on public.org_user_custom_roles for select to authenticated using (
 org_id=any((select private.governance_orgs('{owner,admin,technology_ops}'))::uuid[])
 or (user_id=(select auth.uid()) and org_id=any((select private.member_org_ids())::uuid[])));
create policy read_custom_roles on public.org_custom_roles for select to authenticated using (
 org_id=any((select private.governance_orgs('{owner,admin,technology_ops}'))::uuid[])
 or id in (select custom_role_id from public.org_user_custom_roles where user_id=(select auth.uid())));

create function private.custom_role_it_orgs() returns uuid[] language sql stable security definer set search_path='' as $$
 select array(select org_id from public.workspace_it_policies
   where it_can_create_bots and org_id=any(private.governance_orgs('{technology_ops}')))
$$;
revoke all on function private.custom_role_it_orgs() from public,anon,service_role;
grant execute on function private.custom_role_it_orgs() to authenticated;
-- FOR ALL applies the same predicate to the old and new role.
create policy manage_custom_roles on public.org_custom_roles for all to authenticated using (
 org_id=any((select private.governance_orgs('{owner}'))::uuid[])
 or (category='bot_only' and base_preset='member' and allowed_tabs='[]'
     and org_id=any((select private.custom_role_it_orgs())::uuid[])));
create policy manage_assignments on public.org_user_custom_roles for all to authenticated using (
 org_id=any((select private.governance_orgs('{owner}'))::uuid[])
 or org_id=any((select private.custom_role_it_orgs())::uuid[]));

-- Reject unauthorized statements even when RLS would silently update zero rows.
create function private.require_custom_role_writer() returns trigger language plpgsql security definer set search_path='' as $$
begin
 if current_setting('role',true)='authenticated' and cardinality(private.governance_orgs('{owner}') || private.custom_role_it_orgs())=0
 then raise insufficient_privilege; end if;
 return null;
end $$;
revoke all on function private.require_custom_role_writer() from public,anon,authenticated,service_role;
create trigger require_custom_role_writer before insert or update or delete on public.org_custom_roles
 for each statement execute function private.require_custom_role_writer();
create trigger require_assignment_writer before insert or delete on public.org_user_custom_roles
 for each statement execute function private.require_custom_role_writer();

create function private.custom_role_member(o uuid,u uuid) returns boolean language sql stable set search_path='' as $$
 select exists(select from public.memberships where org_id=o and user_id=u and role='member')
 and not exists(select from public.user_roles where org_id=o and user_id=u and role_key in ('owner','admin','technology_ops'))
$$;
revoke all on function private.custom_role_member(uuid,uuid) from public,anon,authenticated,service_role;

create function private.guard_custom_role() returns trigger language plpgsql security definer set search_path='' as $$
declare
 actor uuid:=(select auth.uid()); o uuid:=coalesce(new.org_id,old.org_id);
 ar text; target uuid; role_id uuid; action_name text;
begin
 -- Only the native account command inserts assignments without an authenticated JWT.
 if tg_table_name='org_user_custom_roles' and tg_op='INSERT' and actor is null
    and current_setting('role',true) is distinct from 'authenticated' then actor:=new.assigned_by; end if;
 ar:=private.governance_role(o,actor);
 if ar is null or ar not in ('owner','technology_ops') then raise insufficient_privilege; end if;
 if ar='technology_ops' and not exists(select from public.workspace_it_policies where org_id=o and it_can_create_bots for share)
 then raise insufficient_privilege; end if;
 if tg_table_name='org_custom_roles' then
   role_id:=coalesce(new.id,old.id);
   if tg_op='UPDATE' and (old.org_id,old.id,old.created_by,old.created_at) is distinct from (new.org_id,new.id,new.created_by,new.created_at)
   then raise insufficient_privilege; end if;
   if ar='technology_ops' and exists(select from public.org_user_custom_roles a where a.org_id=o and a.custom_role_id=role_id
      and not private.custom_role_member(o,a.user_id)) then raise insufficient_privilege; end if;
   if tg_op='INSERT' then new.created_by:=actor; end if;
   if tg_op<>'DELETE' then
     new.updated_at:=now();
     if exists(select from jsonb_array_elements_text(new.assigned_bot_ids) x(id)
        where not exists(select from public.ai_bots b where b.org_id=o and b.id::text=x.id and b.visibility<>'private'))
     then raise invalid_parameter_value; end if;
   end if;
   action_name:='custom_role.'||case tg_op when 'INSERT' then 'create' when 'UPDATE' then 'update' else 'delete' end;
 else
   role_id:=coalesce(new.custom_role_id,old.custom_role_id);
   target:=coalesce(new.user_id,old.user_id);
   -- A cascade already checked the old role before its parent row disappeared.
   if ar='technology_ops' and (not private.custom_role_member(o,target)
     or (not (tg_op='DELETE' and pg_trigger_depth()>1) and not exists(
       select from public.org_custom_roles r where r.org_id=o and r.id=role_id
       and r.category='bot_only' and r.allowed_tabs='[]' and r.base_preset='member' for share)))
   then raise insufficient_privilege; end if;
   if tg_op='INSERT' then new.assigned_by:=actor; end if;
   action_name:=case tg_op when 'INSERT' then 'custom_role.assign' else 'custom_role.remove' end;
 end if;
 insert into public.it_governance_audit(org_id,actor_user_id,actor_role,action,target_type,target_id,summary)
 values(o,actor,ar,action_name,'custom_role',role_id::text,concat_ws(' ',action_name,target));
 if tg_op='DELETE' then return old; end if;
 return new;
end $$;
revoke all on function private.guard_custom_role() from public,anon,authenticated,service_role;
create trigger guard_custom_role before insert or update or delete on public.org_custom_roles
 for each row execute function private.guard_custom_role();
create trigger guard_custom_assignment before insert or delete on public.org_user_custom_roles
 for each row execute function private.guard_custom_role();

-- Extend the existing account projection and insert in the locked native account transaction.
do $$
declare
 projection text:=pg_get_functiondef('private.account_member(uuid,uuid,uuid)'::regprocedure);
 command text:=pg_get_functiondef('public.manage_org_member(uuid,uuid,jsonb,text,text,timestamptz)'::regprocedure);
 field constant text:=$f$'base_role',m.role,$f$;
 marker constant text:='result:=private.account_member(o,u,actor);';
begin
 if position(field in projection)=0 or position(marker in command)=0 then raise exception 'account command changed'; end if;
 execute replace(projection,field,field||$f$
  'custom_role_ids',array(select custom_role_id from public.org_user_custom_roles where org_id=o and user_id=u order by custom_role_id),$f$);
 execute replace(command,marker,$m$
 if op='create' and c ? 'custom_role_ids' then
   insert into public.org_user_custom_roles(org_id,user_id,custom_role_id,assigned_by)
   select o,u,id::uuid,actor from jsonb_array_elements_text(nullif(c->'custom_role_ids','null')) x(id);
 end if;
 $m$||marker);
end $$;

-- Keep the canonical ACL subject expansion (including employee branches and departments).
-- For bot-only members only the explicit assignment paths survive, even for default bots.
do $$
declare
 original text:=pg_get_functiondef('private.ai_bot_access_ids(text)'::regprocedure);
 start_at int:=position('  select coalesce(array_agg(b.id)' in original);
 stop_at int:=position('    when ''manage'' then' in original);
begin
 if start_at=0 or stop_at<=start_at then raise exception 'bot ACL definition changed'; end if;
 execute replace(replace(left(original,start_at-1)||$read$,
  my_roles as (
   select r.org_id,r.allowed_tabs,r.assigned_bot_ids
   from public.org_user_custom_roles a join public.org_custom_roles r on (r.org_id,r.id)=(a.org_id,a.custom_role_id)
   where a.user_id=(select auth.uid())
  ), bot_only as (
   select org_id from my_roles group by org_id having bool_and(allowed_tabs='[]')
  )
  select coalesce(array_agg(b.id), '{}'::uuid[])
  from public.ai_bots b join my_orgs o on o.org_id=b.org_id
  where case p_mode
    when 'read' then private.governance_role(b.org_id,(select auth.uid()))='owner'
      or (b.visibility='private' and b.owner_user_id=(select auth.uid()) and
         (b.org_id not in (select org_id from bot_only) or private.governance_role(b.org_id,(select auth.uid())) in ('admin','technology_ops')))
      or (b.visibility<>'private' and (
          ((b.is_system_default or b.visibility='org') and b.org_id not in (select org_id from bot_only))
          or private.governance_role(b.org_id,(select auth.uid())) in ('admin','technology_ops')
          or exists(select from my_roles r where r.org_id=b.org_id and r.assigned_bot_ids ? b.id::text)
          or exists(select from public.ai_bot_acl a join my_subjects s using(org_id,subject_type,subject_id)
                    where a.org_id=b.org_id and a.bot_id=b.id)))
$read$||substr(original,stop_at),'=auth.uid()','=(select auth.uid())'),',auth.uid()',',(select auth.uid())');
end $$;
commit;
