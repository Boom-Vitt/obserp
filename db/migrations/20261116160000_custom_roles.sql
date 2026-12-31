-- Custom roles, first slice (#340). An owner or admin names a role in a
-- workspace and picks the areas (module access) it opens. Custom roles join
-- the built-in ones as a union: a member's areas are the union of their roles.
-- A custom role's base role is always member, so it cannot grant owner, admin
-- or accountant capabilities or RLS access. Built-in roles stay read-only.
-- Per-action permissions (create, edit, approve, delete) are not in this slice:
-- the matrix trigger refuses any permission that is not module access.

alter table public.roles add column org_id uuid references public.organizations(id) on delete cascade;
create index roles_org_id_idx on public.roles(org_id);
alter table public.roles drop constraint if exists roles_key_check;
alter table public.roles add constraint roles_key_check check(key ~ '^[a-z][a-z_]{1,31}$' or key ~ '^custom_[0-9a-f]{12}$');
-- Built-in keys have no workspace; custom keys always have one.
alter table public.roles add constraint roles_scope_check check((org_id is null) = (key !~ '^custom_'));

drop policy if exists roles_read on public.roles;
create policy roles_read on public.roles for select to authenticated
  using(org_id is null or private.is_org_member(org_id));
drop policy if exists role_permissions_read on public.role_permissions;
create policy role_permissions_read on public.role_permissions for select to authenticated
  using(exists(select 1 from public.roles r where r.key=role_permissions.role_key and (r.org_id is null or private.is_org_member(r.org_id))));

-- Built-in roles are not renamed, moved or deleted by any writer.
create function private.guard_role_catalog()
returns trigger language plpgsql set search_path='' as $$
begin
  if tg_op='UPDATE' and (new.key is distinct from old.key or new.org_id is distinct from old.org_id or new.base_role is distinct from old.base_role) then
    raise exception 'Role identity cannot change';
  end if;
  if tg_op in ('UPDATE','DELETE') and old.org_id is null then raise exception 'Built-in roles cannot be changed'; end if;
  if tg_op='DELETE' then return old; end if;
  return new;
end;
$$;
revoke all on function private.guard_role_catalog() from public,anon,authenticated,service_role;
create trigger guard_role_catalog before update or delete on public.roles
  for each row execute function private.guard_role_catalog();

-- Custom roles hold module access only. Built-in matrix rows are not updated
-- or deleted; inserts stay open so seed migrations can still write them.
create function private.guard_role_permissions()
returns trigger language plpgsql set search_path='' as $$
declare owner_org uuid; role_found boolean;
begin
  if tg_op='INSERT' then
    select r.org_id into owner_org from public.roles r where r.key=new.role_key;
    role_found:=found;
    if role_found and owner_org is not null and new.permission_key not like '%:access' then raise exception 'Custom roles grant module access only'; end if;
    return new;
  end if;
  if tg_op='UPDATE' and new.role_key is distinct from old.role_key then raise exception 'Role matrix rows cannot move between roles'; end if;
  select r.org_id into owner_org from public.roles r where r.key=old.role_key;
  role_found:=found;
  -- A missing role means its workspace is being deleted; the cascade may remove the matrix.
  if role_found and owner_org is null then raise exception 'Built-in role matrix cannot be changed'; end if;
  if tg_op='DELETE' then return old; end if;
  if new.permission_key not like '%:access' then raise exception 'Custom roles grant module access only'; end if;
  return new;
end;
$$;
revoke all on function private.guard_role_permissions() from public,anon,authenticated,service_role;
create trigger guard_role_permissions before insert or update or delete on public.role_permissions
  for each row execute function private.guard_role_permissions();

-- Owner or admin creates a custom role (p_key null) or renames and re-areas one
-- of the workspace's custom roles. p_permissions lists module access keys (module:access).
create function public.save_custom_role(p_org_id uuid,p_key text,p_name_en text,p_name_th text,p_permissions text[])
returns text language plpgsql security definer set search_path='' as $$
declare actor uuid:=auth.uid(); keys text[]; role_key_value text; en text:=btrim(p_name_en); th text:=btrim(p_name_th); next_position smallint;
begin
  if actor is null or p_org_id is null then raise exception 'Invalid custom role'; end if;
  if not private.is_org_staff(p_org_id) then raise exception 'Only an owner or admin can manage custom roles'; end if;
  if length(en) not between 1 and 60 or length(th) not between 1 and 60 then raise exception 'Role names need 1 to 60 characters'; end if;
  select array_agg(distinct k order by k) into keys from unnest(coalesce(p_permissions,'{}'::text[])) k;
  keys:=coalesce(keys,'{}'::text[]);
  if cardinality(keys)>40 or exists(select 1 from unnest(keys) k
      where k not like '%:access' or not exists(select 1 from public.permissions p where p.key=k)) then
    raise exception 'Choose known areas';
  end if;
  if p_key is null then
    role_key_value:='custom_'||substr(replace(gen_random_uuid()::text,'-',''),1,12);
    -- Serialize position allocation so two creates cannot take the same position.
    lock table public.roles in share row exclusive mode;
    select coalesce(max(position),10)+1 into next_position from public.roles;
    insert into public.roles(key,name_en,name_th,base_role,position,org_id) values(role_key_value,en,th,'member',next_position,p_org_id);
  else
    role_key_value:=p_key;
    perform 1 from public.roles where key=p_key and org_id=p_org_id for update;
    if not found then raise exception 'Custom role not found'; end if;
    update public.roles set name_en=en, name_th=th where key=p_key;
  end if;
  delete from public.role_permissions where role_key=role_key_value;
  insert into public.role_permissions(role_key,permission_key) select role_key_value,k from unnest(keys) k;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,actor,'role',null,case when p_key is null then 'custom_role_created' else 'custom_role_updated' end,
      'Custom role saved with '||cardinality(keys)||' areas',jsonb_build_object('role',role_key_value,'areas',cardinality(keys)));
  return role_key_value;
end;
$$;
revoke all on function public.save_custom_role(uuid,text,text,text,text[]) from public,anon,service_role;
grant execute on function public.save_custom_role(uuid,text,text,text,text[]) to authenticated;

-- Owner or admin deletes a custom role. Its assignments and its invitation
-- entries go with it. Members who held only that role keep no areas until
-- someone assigns roles again; built-in roles are never touched.
create function public.delete_custom_role(p_org_id uuid,p_key text)
returns void language plpgsql security definer set search_path='' as $$
declare actor uuid:=auth.uid(); removed integer;
begin
  if actor is null or p_org_id is null then raise exception 'Invalid custom role'; end if;
  if not private.is_org_staff(p_org_id) then raise exception 'Only an owner or admin can manage custom roles'; end if;
  perform 1 from public.roles where key=p_key and org_id=p_org_id for update;
  if not found then raise exception 'Custom role not found'; end if;
  delete from public.user_roles where org_id=p_org_id and role_key=p_key;
  get diagnostics removed = row_count;
  -- Pending invitations must not name a role that no longer exists.
  update public.invitations set role_keys=array_remove(role_keys,p_key) where org_id=p_org_id and p_key=any(role_keys);
  delete from public.role_permissions where role_key=p_key;
  delete from public.roles where key=p_key and org_id=p_org_id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,actor,'role',null,'custom_role_deleted','Custom role deleted',jsonb_build_object('role',p_key,'assignments_removed',removed));
end;
$$;
revoke all on function public.delete_custom_role(uuid,text) from public,anon,service_role;
grant execute on function public.delete_custom_role(uuid,text) to authenticated;

-- Role assignment accepts built-in roles and this workspace's custom roles only.
-- Body as in 20261116090000_security_events.sql (with the security event), plus the org scope.
create or replace function public.set_member_roles(p_org_id uuid,p_user_id uuid,p_roles text[])
returns void language plpgsql security definer set search_path='' as $$
declare actor uuid:=auth.uid(); actor_role public.role_enum; target_role public.role_enum; new_base public.role_enum; keys text[];
begin
  if actor is null or p_org_id is null or p_user_id is null then raise exception 'Invalid role assignment'; end if;
  if not private.is_org_staff(p_org_id) then raise exception 'Only an owner or admin can assign roles'; end if;
  select array_agg(distinct k order by k) into keys from unnest(p_roles) k;
  if keys is null or cardinality(keys)>16 or exists(select 1 from unnest(keys) k where not exists(select 1 from public.roles r where r.key=k and (r.org_id is null or r.org_id=p_org_id))) then
    raise exception 'Choose at least one known role';
  end if;
  -- Serialize role changes in a workspace so the last-owner check cannot race.
  perform 1 from public.memberships where org_id=p_org_id order by id for update;
  select role into actor_role from public.memberships where org_id=p_org_id and user_id=actor;
  -- Re-read after the lock: the caller may have been demoted while waiting for it.
  if actor_role is null or actor_role not in ('owner','admin') then raise exception 'Only an owner or admin can assign roles'; end if;
  select role into target_role from public.memberships where org_id=p_org_id and user_id=p_user_id;
  if target_role is null then raise exception 'Member not found in this workspace'; end if;
  new_base:=private.base_role_for(keys);
  if (target_role='owner' or new_base='owner') and actor_role is distinct from 'owner' then
    raise exception 'Only an owner can grant or change an owner role';
  end if;
  if target_role='owner' and new_base<>'owner'
    and not exists(select 1 from public.memberships where org_id=p_org_id and role='owner' and user_id<>p_user_id) then
    raise exception 'A workspace must keep at least one owner';
  end if;
  delete from public.user_roles where org_id=p_org_id and user_id=p_user_id and role_key<>all(keys);
  insert into public.user_roles(org_id,user_id,role_key,assigned_by)
    select p_org_id,p_user_id,k,actor from unnest(keys) k on conflict do nothing;
  update public.memberships set role=new_base where org_id=p_org_id and user_id=p_user_id and role<>new_base;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,actor,'membership',p_user_id,'roles_changed','Member roles set to '||array_to_string(keys,', '),
      jsonb_build_object('roles',keys,'previous_base_role',target_role));
  perform private.log_security_event(p_org_id,'role','roles_changed','success',actor,'user',p_user_id::text,
    jsonb_build_object('roles',keys,'base_role',new_base,'previous_base_role',target_role),null,null);
end;
$$;

create or replace function private.guard_invitation_roles()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  if cardinality(new.role_keys)=0 then return new; end if;
  if cardinality(new.role_keys)>16 or exists(select 1 from unnest(new.role_keys) k
      where not exists(select 1 from public.roles r where r.key=k and (r.org_id is null or r.org_id=new.org_id))) then
    raise exception 'Unknown invitation role';
  end if;
  if private.base_role_for(new.role_keys) is distinct from new.role then raise exception 'Invitation roles do not match the base role'; end if;
  return new;
end;
$$;

-- Data classification: the custom-role workspace link is workspace metadata, like the catalog.
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('roles','org_id','internal','metadata',false)
  on conflict do nothing;
