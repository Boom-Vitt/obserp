-- Local drive, second slice (#361). Apply only through a human administrator.
-- Adds: version records written by the ERP server only, permanent deletion with
-- a disk clean-up queue, trash retention, moving items, storage usage, files up
-- to 1 GB, and shares with custom roles. File bytes still live on the host disk.

alter table public.drive_file_versions drop constraint drive_file_versions_size_bytes_check;
alter table public.drive_file_versions add constraint drive_file_versions_size_bytes_check check(size_bytes between 1 and 1073741824);

-- `note` keeps the name of a permanently deleted item. A null actor is the
-- retention sweep.
alter table public.drive_access_log drop constraint drive_access_log_action_check;
alter table public.drive_access_log add constraint drive_access_log_action_check
  check(action in ('view','download','upload','share','unshare','trash','restore','rename','sensitive_on','sensitive_off','move','purge'));
alter table public.drive_access_log alter column actor_id drop not null;
alter table public.drive_access_log add column note text check(note is null or length(note)<=255);

-- Days an item stays in the trash before it is deleted for good. 0 keeps it until someone deletes it.
alter table public.drive_settings add column trash_retention_days integer not null default 30 check(trash_retention_days between 0 and 3650);
grant update(trash_retention_days) on public.drive_settings to authenticated;

-- A member decides whether an item is in the trash, never since when. The
-- retention sweep trusts this time, so a backdated value would let anyone with
-- edit access have an item deleted for good at once.
create function private.stamp_drive_trash()
returns trigger language plpgsql set search_path='' as $$
begin
  if new.trashed_at is not null and new.trashed_at is distinct from old.trashed_at and current_user in ('authenticated','anon') then
    new.trashed_at:=now();
  end if;
  return new;
end;
$$;
revoke all on function private.stamp_drive_trash() from public,anon,authenticated,service_role;
create trigger stamp_drive_trash before update of trashed_at on public.drive_folders for each row execute function private.stamp_drive_trash();
create trigger stamp_drive_trash before update of trashed_at on public.drive_files for each row execute function private.stamp_drive_trash();

-- A share may also target one custom role of the same workspace.
alter table public.drive_shares add column role_key text references public.roles(key) on delete cascade;
create index drive_shares_role_key_idx on public.drive_shares(role_key);
do $$
declare found_name text;
begin
  select conname into strict found_name from pg_catalog.pg_constraint
    where conrelid='public.drive_shares'::regclass and contype='c' and pg_get_constraintdef(oid) like '%num_nonnulls(user_id, role)%';
  execute format('alter table public.drive_shares drop constraint %I',found_name);
end $$;
alter table public.drive_shares add constraint drive_shares_grantee_check check(num_nonnulls(user_id,role,role_key)=1);
create unique index drive_shares_custom_role_idx on public.drive_shares(org_id,coalesce(folder_id,file_id),role_key) where role_key is not null;
drop policy drive_shares_insert on public.drive_shares;
create policy drive_shares_insert on public.drive_shares for insert to authenticated
  with check(created_by=(select auth.uid())
    and greatest(private.drive_folder_level(org_id,folder_id),private.drive_file_level(org_id,file_id))=3
    and (role_key is null or exists(select 1 from public.roles r where r.key=role_key and r.org_id=drive_shares.org_id)));

create or replace function private.drive_share_level(target_org uuid,target_folder uuid,target_file uuid)
returns integer language sql stable security definer set search_path='' as $$
  select coalesce(max(case s.permission when 'owner' then 3 when 'edit' then 2 else 1 end),0)
  from public.drive_shares s
  where s.org_id=target_org and (s.folder_id=target_folder or s.file_id=target_file)
    and (s.user_id=(select auth.uid())
      or s.role=(select m.role from public.memberships m where m.org_id=target_org and m.user_id=(select auth.uid()))
      or s.role_key in (select ur.role_key from public.user_roles ur where ur.org_id=target_org and ur.user_id=(select auth.uid())));
$$;

-- Object names whose bytes the ERP server still has to remove from the host
-- disk. Filled whenever a version row goes away, read and cleared by the server only.
create table public.drive_purged_objects (
  id uuid primary key,
  org_id uuid not null,
  size_bytes bigint not null,
  purged_at timestamptz not null default now()
);
alter table public.drive_purged_objects enable row level security;
alter table public.drive_purged_objects force row level security;
revoke all on public.drive_purged_objects from public,anon,authenticated,service_role;
grant select,delete on public.drive_purged_objects to service_role;
create policy server_only on public.drive_purged_objects as restrictive for all to public using (false) with check (false);

create function private.queue_drive_purge()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  insert into public.drive_purged_objects(id,org_id,size_bytes) values(old.id,old.org_id,old.size_bytes) on conflict do nothing;
  return old;
end;
$$;
revoke all on function private.queue_drive_purge() from public,anon,authenticated,service_role;
create trigger queue_drive_purge after delete on public.drive_file_versions for each row execute function private.queue_drive_purge();

-- The functions below are called by the ERP server with its own credential,
-- after it has verified the member's session and second factor. They then act
-- as that member, so every access rule and audit entry applies exactly as for
-- the member. `aal2` states that the server has already done that verification.
create function private.drive_act_as(actor uuid)
returns void language plpgsql set search_path='' as $$
begin
  if actor is null then raise exception 'Drive member required' using errcode='22023'; end if;
  perform pg_catalog.set_config('request.jwt.claims',json_build_object('sub',actor::text,'role','authenticated','aal','aal2')::text,true);
  perform pg_catalog.set_config('request.jwt.claim.sub',actor::text,true);
end;
$$;
revoke all on function private.drive_act_as(uuid) from public,anon,authenticated,service_role;

-- Files and version rows are written only here, after the bytes are on the host
-- disk, so a member can no longer record a version without its bytes.
revoke insert on public.drive_file_versions from authenticated;
drop policy drive_file_versions_insert on public.drive_file_versions;
revoke insert on public.drive_files from authenticated;
drop policy drive_files_insert on public.drive_files;
drop function public.drive_add_file(uuid,uuid,text,uuid,bigint,text,text);

-- Records a new file (p_file null) or a new version of p_file. The version
-- trigger still numbers it, enforces the quota and writes the audit entry.
-- Nothing is added to the trash: the retention sweep would delete it unseen.
create function public.drive_record_upload(p_org uuid,p_actor uuid,p_folder uuid,p_file uuid,p_name text,p_version uuid,p_size bigint,p_type text,p_sha256 text)
returns uuid language plpgsql security definer set search_path='' as $$
declare target uuid:=p_file; container uuid:=p_folder; trashed boolean:=false;
begin
  if p_folder is not null and p_file is not null then raise exception 'Name one folder or one file' using errcode='22023'; end if;
  perform private.drive_act_as(p_actor);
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

-- Deletes one item for good: a file with its versions and shares, or a folder
-- with everything inside it. Under a sensitive folder the deletion is recorded
-- with the item's name first. The version trigger queues the bytes for removal.
create function private.drive_delete_item(target_org uuid,target_folder uuid,target_file uuid,actor uuid)
returns void language plpgsql security definer set search_path='' as $$
declare marked uuid; item_name text; container uuid; ids uuid[];
begin
  if target_file is not null then
    select name,folder_id into item_name,container from public.drive_files where org_id=target_org and id=target_file;
    if not found then return; end if;
    marked:=private.drive_sensitive_folder(target_org,container);
    if marked is not null then
      insert into public.drive_access_log(org_id,folder_id,file_id,actor_id,action,note) values(target_org,marked,target_file,actor,'purge',item_name);
    end if;
    delete from public.drive_files where org_id=target_org and id=target_file;
    return;
  end if;
  select name into item_name from public.drive_folders where org_id=target_org and id=target_folder;
  if not found then return; end if;
  marked:=private.drive_sensitive_folder(target_org,target_folder);
  if marked is not null then
    insert into public.drive_access_log(org_id,folder_id,actor_id,action,note) values(target_org,marked,actor,'purge',item_name);
  end if;
  with recursive tree as (
    select id from public.drive_folders where org_id=target_org and id=target_folder
    union
    select f.id from public.drive_folders f join tree t on f.parent_id=t.id where f.org_id=target_org
  )
  select array_agg(id) into ids from tree;
  delete from public.drive_files where org_id=target_org and folder_id=any(ids);
  delete from public.drive_folders where org_id=target_org and id=any(ids);
end;
$$;
revoke all on function private.drive_delete_item(uuid,uuid,uuid,uuid) from public,anon,authenticated,service_role;

-- Permanent deletion from the trash. Needs owner access on the trashed item.
create function public.drive_purge_item(p_org uuid,p_actor uuid,p_folder uuid,p_file uuid)
returns void language plpgsql security definer set search_path='' as $$
declare allowed boolean;
begin
  if num_nonnulls(p_folder,p_file)<>1 then raise exception 'Name one folder or one file' using errcode='22023'; end if;
  perform private.drive_act_as(p_actor);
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

-- Retention sweep for every workspace: deletes what has been in the trash
-- longer than the workspace allows. Returns how many trashed items it removed.
create function public.drive_purge_expired()
returns integer language plpgsql security definer set search_path='' as $$
declare item record; removed integer:=0;
begin
  for item in
    select t.org_id,t.folder_id,t.file_id from (
      select org_id,id as folder_id,null::uuid as file_id,trashed_at from public.drive_folders where trashed_at is not null
      union all
      select org_id,null::uuid,id,trashed_at from public.drive_files where trashed_at is not null
    ) t
    cross join lateral (select coalesce((select s.trash_retention_days from public.drive_settings s where s.org_id=t.org_id),30) as days) keep
    where keep.days>0 and t.trashed_at<now()-make_interval(days=>keep.days)
  loop
    perform private.drive_delete_item(item.org_id,item.folder_id,item.file_id,null);
    removed:=removed+1;
  end loop;
  return removed;
end;
$$;

do $$
declare target text;
begin
  foreach target in array array['drive_record_upload(uuid,uuid,uuid,uuid,text,uuid,bigint,text,text)',
    'drive_purge_item(uuid,uuid,uuid,uuid)','drive_purge_expired()'] loop
    execute format('revoke all on function public.%s from public,anon,authenticated',target);
    execute format('grant execute on function public.%s to service_role',target);
  end loop;
end $$;

-- Moving changes who can reach an item, the way sharing does, so it needs owner
-- access on the item and edit access on the destination folder. A null
-- destination is the top level. Both sensitive folders involved record the move.
create function public.drive_move_item(p_org uuid,p_folder uuid,p_file uuid,p_destination uuid)
returns void language plpgsql security definer set search_path='' as $$
declare source uuid; origin uuid; landed uuid; above integer; looped boolean; below integer;
begin
  if num_nonnulls(p_folder,p_file)<>1 then raise exception 'Name one folder or one file' using errcode='22023'; end if;
  -- One move at a time per workspace, so two moves cannot build a loop between them.
  perform pg_advisory_xact_lock(hashtextextended('drive-move:'||p_org::text,0));
  if p_file is not null then
    select folder_id into source from public.drive_files where org_id=p_org and id=p_file and trashed_at is null;
  else
    select parent_id into source from public.drive_folders where org_id=p_org and id=p_folder and trashed_at is null;
  end if;
  if not found or greatest(private.drive_folder_level(p_org,p_folder),private.drive_file_level(p_org,p_file))<3 then
    raise exception 'Drive owner access required' using errcode='42501';
  end if;
  if source is not distinct from p_destination then return; end if;
  if p_destination is not null and (private.drive_folder_level(p_org,p_destination)<2 or private.drive_folder_trashed(p_org,p_destination)) then
    raise exception 'Drive edit access required on the destination' using errcode='42501';
  end if;
  if p_folder is not null and p_destination is not null then
    with recursive chain as (
      select id,parent_id,1 as depth from public.drive_folders where org_id=p_org and id=p_destination
      union all
      select f.id,f.parent_id,c.depth+1 from public.drive_folders f join chain c on f.id=c.parent_id where f.org_id=p_org and c.depth<32
    )
    select count(*),coalesce(bool_or(id=p_folder),false) into above,looped from chain;
    if looped then raise exception 'A folder cannot move into itself' using errcode='23514'; end if;
    with recursive tree as (
      select id,1 as level from public.drive_folders where org_id=p_org and id=p_folder
      union all
      select f.id,t.level+1 from public.drive_folders f join tree t on f.parent_id=t.id where f.org_id=p_org and t.level<32
    )
    select max(level) into below from tree;
    if above+below>16 then raise exception 'Drive folders can be nested 16 levels deep' using errcode='23514'; end if;
  end if;
  origin:=private.drive_sensitive_folder(p_org,coalesce(p_folder,source));
  if p_file is not null then
    update public.drive_files set folder_id=p_destination where org_id=p_org and id=p_file;
  else
    update public.drive_folders set parent_id=p_destination where org_id=p_org and id=p_folder;
  end if;
  landed:=private.drive_sensitive_folder(p_org,coalesce(p_folder,p_destination));
  insert into public.drive_access_log(org_id,folder_id,file_id,actor_id,action)
    select p_org,marked,p_file,(select auth.uid()),'move' from (select origin as marked union select landed) m where marked is not null;
end;
$$;

-- Live folders the caller may put things into, for the "Move to" list.
create function public.drive_move_targets(p_org uuid)
returns table(id uuid,parent_id uuid,name text) language sql stable set search_path='' as $$
  select f.id,f.parent_id,f.name from public.drive_folders f
  where f.org_id=p_org and f.trashed_at is null
    and private.drive_item_level(f.org_id,f.parent_id,f.created_by,f.id,null)>=2
    and not private.drive_folder_trashed(f.org_id,f.parent_id)
  order by lower(f.name),f.id limit 1000;
$$;

-- Bytes the workspace uses on the host disk, trash included. Any member may see it.
create function public.drive_usage(p_org uuid)
returns bigint language sql stable security definer set search_path='' as $$
  select case when private.is_org_member(p_org)
    then coalesce((select sum(size_bytes) from public.drive_file_versions where org_id=p_org),0)::bigint end;
$$;

-- Deleting a sensitive folder must not hide what happened in it: workspace
-- owners and admins can still read the log of folders that no longer exist.
create function public.drive_deleted_folder_log(p_org uuid)
returns table(id bigint,folder_id uuid,file_id uuid,actor_id uuid,action text,note text,created_at timestamptz)
language sql stable security definer set search_path='' as $$
  select l.id,l.folder_id,l.file_id,l.actor_id,l.action,l.note,l.created_at
  from public.drive_access_log l
  where l.org_id=p_org and private.is_org_member(p_org) and private.is_org_staff(p_org)
    and not exists(select 1 from public.drive_folders f where f.org_id=l.org_id and f.id=l.folder_id)
  order by l.created_at desc,l.id desc limit 200;
$$;

-- Members report only what they do themselves through the page. Uploads, moves,
-- permanent deletions and the sensitive flag are recorded by the database.
create or replace function public.drive_log_access(p_org uuid,p_folder uuid,p_file uuid,p_action text)
returns boolean language plpgsql security definer set search_path='' as $$
declare container uuid:=p_folder; marked uuid;
begin
  if num_nonnulls(p_folder,p_file)<>1 then raise exception 'Name one folder or one file' using errcode='22023'; end if;
  if p_action is null or p_action not in ('view','download','share','unshare','trash','restore','rename') then
    raise exception 'Unknown drive action' using errcode='22023';
  end if;
  if p_file is not null then
    if private.drive_file_level(p_org,p_file)<1 then raise exception 'Drive item unavailable' using errcode='42501'; end if;
    select folder_id into container from public.drive_files where org_id=p_org and id=p_file;
  elsif private.drive_folder_level(p_org,p_folder)<1 then
    raise exception 'Drive item unavailable' using errcode='42501';
  end if;
  marked:=private.drive_sensitive_folder(p_org,container);
  if marked is null then return false; end if;
  if exists(select 1 from public.drive_access_log l where l.org_id=p_org and l.folder_id=marked and l.actor_id=(select auth.uid())
    and l.action=p_action and l.file_id is not distinct from p_file and l.created_at>now()-interval '1 minute') then
    return true;
  end if;
  insert into public.drive_access_log(org_id,folder_id,file_id,actor_id,action) values(p_org,marked,p_file,(select auth.uid()),p_action);
  return true;
end;
$$;

do $$
declare target text;
begin
  foreach target in array array['drive_move_item(uuid,uuid,uuid,uuid)','drive_move_targets(uuid)','drive_usage(uuid)','drive_deleted_folder_log(uuid)'] loop
    execute format('revoke all on function public.%s from public,anon,service_role',target);
    execute format('grant execute on function public.%s to authenticated',target);
  end loop;
end $$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname like 'drive\_%'
on conflict do nothing;
