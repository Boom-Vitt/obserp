-- BoomBigNose ERP local drive. Apply only through a human administrator.
-- These tables hold metadata only. File bytes stay on the host disk under the
-- supervisor's files root; nothing here is a storage bucket or a cloud object.
-- Access levels: 0 none, 1 view, 2 edit, 3 owner.
create table public.drive_folders (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  parent_id uuid,
  name text not null check(length(btrim(name)) between 1 and 120 and name !~ '[/\\[:cntrl:]]'),
  sensitive boolean not null default false,
  created_by uuid not null references auth.users(id),
  created_at timestamptz not null default now(),
  trashed_at timestamptz,
  unique(org_id,id),
  check(parent_id is distinct from id),
  foreign key(org_id,parent_id) references public.drive_folders(org_id,id)
);
create index drive_folders_parent_idx on public.drive_folders(org_id,parent_id);
create index drive_folders_created_by_idx on public.drive_folders(created_by);

create table public.drive_files (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  folder_id uuid,
  name text not null check(length(btrim(name)) between 1 and 255 and name !~ '[/\\[:cntrl:]]'),
  created_by uuid not null references auth.users(id),
  created_at timestamptz not null default now(),
  trashed_at timestamptz,
  unique(org_id,id),
  foreign key(org_id,folder_id) references public.drive_folders(org_id,id)
);
create index drive_files_folder_idx on public.drive_files(org_id,folder_id);
create index drive_files_created_by_idx on public.drive_files(created_by);

-- One row per stored object. `id` is also the object name on the host disk.
create table public.drive_file_versions (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  file_id uuid not null,
  version integer not null default 0,
  size_bytes bigint not null check(size_bytes between 1 and 10485760),
  content_type text not null check(content_type in (
    'application/pdf','image/jpeg','image/png','image/webp','text/plain','text/csv',
    'application/vnd.openxmlformats-officedocument.wordprocessingml.document',
    'application/vnd.openxmlformats-officedocument.spreadsheetml.sheet',
    'application/vnd.openxmlformats-officedocument.presentationml.presentation')),
  sha256 text not null check(sha256 ~ '^[a-f0-9]{64}$'),
  created_by uuid not null references auth.users(id),
  created_at timestamptz not null default now(),
  unique(org_id,id),
  unique(org_id,file_id,version),
  foreign key(org_id,file_id) references public.drive_files(org_id,id) on delete cascade
);
create index drive_file_versions_created_by_idx on public.drive_file_versions(created_by);

-- A share targets one folder or one file, and one member or one workspace role.
create table public.drive_shares (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  folder_id uuid,
  file_id uuid,
  user_id uuid,
  role public.role_enum,
  permission text not null check(permission in ('view','edit','owner')),
  created_by uuid not null references auth.users(id),
  created_at timestamptz not null default now(),
  unique(org_id,id),
  check(num_nonnulls(folder_id,file_id)=1),
  check(num_nonnulls(user_id,role)=1),
  foreign key(org_id,folder_id) references public.drive_folders(org_id,id) on delete cascade,
  foreign key(org_id,file_id) references public.drive_files(org_id,id) on delete cascade,
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
create index drive_shares_folder_idx on public.drive_shares(org_id,folder_id);
create index drive_shares_file_idx on public.drive_shares(org_id,file_id);
create index drive_shares_user_idx on public.drive_shares(org_id,user_id);
create index drive_shares_created_by_idx on public.drive_shares(created_by);
create unique index drive_shares_member_idx on public.drive_shares(org_id,coalesce(folder_id,file_id),user_id) where user_id is not null;
create unique index drive_shares_role_idx on public.drive_shares(org_id,coalesce(folder_id,file_id),role) where role is not null;

-- Append-only. Rows are written only by public.drive_log_access.
create table public.drive_access_log (
  id bigint generated always as identity primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  folder_id uuid not null,
  file_id uuid,
  actor_id uuid not null,
  action text not null check(action in ('view','download','upload','share','unshare','trash','restore','rename','sensitive_on','sensitive_off')),
  created_at timestamptz not null default now()
);
create index drive_access_log_folder_idx on public.drive_access_log(org_id,folder_id,created_at desc,id desc);

create table public.drive_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  quota_bytes bigint not null default 1073741824 check(quota_bytes between 0 and 1099511627776)
);

create function private.drive_share_level(target_org uuid,target_folder uuid,target_file uuid)
returns integer language sql stable security definer set search_path='' as $$
  select coalesce(max(case s.permission when 'owner' then 3 when 'edit' then 2 else 1 end),0)
  from public.drive_shares s
  where s.org_id=target_org and (s.folder_id=target_folder or s.file_id=target_file)
    and (s.user_id=(select auth.uid()) or s.role=(select m.role from public.memberships m
      where m.org_id=target_org and m.user_id=(select auth.uid())));
$$;

-- Walks at most 32 ancestors. A deeper tree loses inherited access (fails closed).
create function private.drive_folder_level(target_org uuid,target_folder uuid)
returns integer language sql stable security definer set search_path='' as $$
  with recursive chain as (
    select id,parent_id,created_by,1 as depth from public.drive_folders where org_id=target_org and id=target_folder
    union all
    select f.id,f.parent_id,f.created_by,c.depth+1 from public.drive_folders f join chain c on f.id=c.parent_id
      where f.org_id=target_org and c.depth<32
  )
  select case
    when target_folder is null or not private.is_org_member(target_org) or not exists(select 1 from chain) then 0
    when private.is_org_staff(target_org) then 3
    else coalesce((select max(greatest(case when c.created_by=(select auth.uid()) then 3 else 0 end,
      private.drive_share_level(target_org,c.id,null))) from chain c),0)
  end;
$$;

-- Takes the row's own columns so a policy never has to re-read the row it is checking.
create function private.drive_item_level(target_org uuid,parent_folder uuid,creator uuid,item_folder uuid,item_file uuid)
returns integer language sql stable security definer set search_path='' as $$
  select case
    when not private.is_org_member(target_org) then 0
    when private.is_org_staff(target_org) or creator=(select auth.uid()) then 3
    else greatest(private.drive_share_level(target_org,item_folder,item_file),private.drive_folder_level(target_org,parent_folder))
  end;
$$;

create function private.drive_file_level(target_org uuid,target_file uuid)
returns integer language sql stable security definer set search_path='' as $$
  select coalesce((select private.drive_item_level(f.org_id,f.folder_id,f.created_by,null,f.id)
    from public.drive_files f where f.org_id=target_org and f.id=target_file),0);
$$;

-- Outermost folder marked sensitive on the path from `target_folder` to the root, so
-- marking a subfolder can never move entries out of the parent folder's log.
create function private.drive_sensitive_folder(target_org uuid,target_folder uuid)
returns uuid language sql stable security definer set search_path='' as $$
  with recursive chain as (
    select id,parent_id,sensitive,1 as depth from public.drive_folders where org_id=target_org and id=target_folder
    union all
    select f.id,f.parent_id,f.sensitive,c.depth+1 from public.drive_folders f join chain c on f.id=c.parent_id
      where f.org_id=target_org and c.depth<32
  )
  select id from chain where sensitive order by depth desc limit 1;
$$;

create function private.drive_folder_trashed(target_org uuid,target_folder uuid)
returns boolean language sql stable security definer set search_path='' as $$
  with recursive chain as (
    select id,parent_id,trashed_at,1 as depth from public.drive_folders where org_id=target_org and id=target_folder
    union all
    select f.id,f.parent_id,f.trashed_at,c.depth+1 from public.drive_folders f join chain c on f.id=c.parent_id
      where f.org_id=target_org and c.depth<32
  )
  select exists(select 1 from chain where trashed_at is not null);
$$;

do $$
declare target text;
begin
  foreach target in array array['drive_share_level(uuid,uuid,uuid)','drive_folder_level(uuid,uuid)','drive_item_level(uuid,uuid,uuid,uuid,uuid)',
    'drive_file_level(uuid,uuid)','drive_sensitive_folder(uuid,uuid)','drive_folder_trashed(uuid,uuid)'] loop
    execute format('revoke all on function private.%s from public,anon,service_role',target);
    execute format('grant execute on function private.%s to authenticated',target);
  end loop;
  foreach target in array array['drive_folders','drive_files','drive_file_versions','drive_shares','drive_access_log','drive_settings'] loop
    execute format('alter table public.%I enable row level security',target);
    execute format('alter table public.%I force row level security',target);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',target);
  end loop;
  foreach target in array array['drive_folders','drive_files','drive_file_versions','drive_shares'] loop
    execute format('create trigger guard_tenant_identity before update on public.%I for each row execute function private.guard_tenant_identity()',target);
  end loop;
end $$;

grant select,insert on public.drive_folders to authenticated;
grant update(name,sensitive,trashed_at) on public.drive_folders to authenticated;
create policy drive_folders_read on public.drive_folders for select to authenticated
  using(private.drive_item_level(org_id,parent_id,created_by,id,null)>=1);
create policy drive_folders_insert on public.drive_folders for insert to authenticated
  with check(created_by=(select auth.uid()) and trashed_at is null and private.is_org_member(org_id)
    and (parent_id is null or private.drive_folder_level(org_id,parent_id)>=2));
create policy drive_folders_update on public.drive_folders for update to authenticated
  using(private.drive_item_level(org_id,parent_id,created_by,id,null)>=2)
  with check(private.drive_item_level(org_id,parent_id,created_by,id,null)>=2);

grant select,insert on public.drive_files to authenticated;
grant update(name,trashed_at) on public.drive_files to authenticated;
create policy drive_files_read on public.drive_files for select to authenticated
  using(private.drive_item_level(org_id,folder_id,created_by,null,id)>=1);
create policy drive_files_insert on public.drive_files for insert to authenticated
  with check(created_by=(select auth.uid()) and trashed_at is null and private.is_org_member(org_id)
    and (folder_id is null or private.drive_folder_level(org_id,folder_id)>=2));
create policy drive_files_update on public.drive_files for update to authenticated
  using(private.drive_item_level(org_id,folder_id,created_by,null,id)>=2)
  with check(private.drive_item_level(org_id,folder_id,created_by,null,id)>=2);

-- Versions are immutable: no update or delete privilege exists.
grant select,insert on public.drive_file_versions to authenticated;
create policy drive_file_versions_read on public.drive_file_versions for select to authenticated
  using(private.drive_file_level(org_id,file_id)>=1);
create policy drive_file_versions_insert on public.drive_file_versions for insert to authenticated
  with check(created_by=(select auth.uid()) and private.drive_file_level(org_id,file_id)>=2);

-- Only an owner of the target may see or change who it is shared with.
grant select,insert,delete on public.drive_shares to authenticated;
create policy drive_shares_read on public.drive_shares for select to authenticated
  using(greatest(private.drive_folder_level(org_id,folder_id),private.drive_file_level(org_id,file_id))=3);
create policy drive_shares_insert on public.drive_shares for insert to authenticated
  with check(created_by=(select auth.uid())
    and greatest(private.drive_folder_level(org_id,folder_id),private.drive_file_level(org_id,file_id))=3);
create policy drive_shares_delete on public.drive_shares for delete to authenticated
  using(greatest(private.drive_folder_level(org_id,folder_id),private.drive_file_level(org_id,file_id))=3);

grant select on public.drive_access_log to authenticated;
create policy drive_access_log_read on public.drive_access_log for select to authenticated
  using(private.drive_folder_level(org_id,folder_id)=3);

grant select,insert on public.drive_settings to authenticated;
grant update(quota_bytes) on public.drive_settings to authenticated;
create policy drive_settings_read on public.drive_settings for select to authenticated using(private.is_org_member(org_id));
create policy drive_settings_insert on public.drive_settings for insert to authenticated
  with check(private.is_org_member(org_id) and private.is_org_staff(org_id));
create policy drive_settings_update on public.drive_settings for update to authenticated
  using(private.is_org_member(org_id) and private.is_org_staff(org_id))
  with check(private.is_org_member(org_id) and private.is_org_staff(org_id));

-- Marking or clearing "sensitive" decides what gets audited, so it needs owner
-- access and is itself recorded. New folders are limited to 16 levels, well inside
-- the 32 ancestors that access is inherited through.
create function private.guard_drive_folder()
returns trigger language plpgsql security definer set search_path='' as $$
declare depth integer;
begin
  if tg_op='INSERT' then
    if new.parent_id is not null and private.is_org_member(new.org_id) then
      with recursive chain as (
        select id,parent_id,1 as depth from public.drive_folders where org_id=new.org_id and id=new.parent_id
        union all
        select f.id,f.parent_id,c.depth+1 from public.drive_folders f join chain c on f.id=c.parent_id
          where f.org_id=new.org_id and c.depth<32
      )
      select count(*) into depth from chain;
      if depth>=16 then raise exception 'Drive folders can be nested 16 levels deep' using errcode='23514'; end if;
    end if;
    return new;
  end if;
  if new.sensitive is distinct from old.sensitive then
    if private.drive_item_level(new.org_id,new.parent_id,new.created_by,new.id,null)<3 then
      raise exception 'Drive owner access required' using errcode='42501';
    end if;
    insert into public.drive_access_log(org_id,folder_id,actor_id,action)
      values(new.org_id,new.id,(select auth.uid()),case when new.sensitive then 'sensitive_on' else 'sensitive_off' end);
  end if;
  return new;
end;
$$;
revoke all on function private.guard_drive_folder() from public,anon,authenticated,service_role;
create trigger guard_drive_folder before insert or update on public.drive_folders for each row execute function private.guard_drive_folder();

-- Numbers the version and enforces the workspace quota under one lock, so two
-- concurrent uploads cannot both pass. Trashed files still occupy disk and count.
-- It also records the upload when the file sits under a sensitive folder, so the
-- log entry and the version commit together whichever way the row is written.
-- Triggers run before the row policy, so other workspaces are turned away first.
create function private.guard_drive_version()
returns trigger language plpgsql security definer set search_path='' as $$
declare used bigint; quota bigint; marked uuid;
begin
  if not private.is_org_member(new.org_id) then raise exception 'Drive item unavailable' using errcode='42501'; end if;
  perform pg_advisory_xact_lock(hashtextextended('drive:'||new.org_id::text,0));
  new.created_at:=now();
  select coalesce(max(version),0)+1 into new.version from public.drive_file_versions where org_id=new.org_id and file_id=new.file_id;
  select coalesce(sum(size_bytes),0) into used from public.drive_file_versions where org_id=new.org_id;
  select coalesce((select quota_bytes from public.drive_settings where org_id=new.org_id),1073741824) into quota;
  if used+new.size_bytes>quota then raise exception 'Drive storage quota exceeded' using errcode='53100'; end if;
  marked:=private.drive_sensitive_folder(new.org_id,(select folder_id from public.drive_files where org_id=new.org_id and id=new.file_id));
  if marked is not null then
    insert into public.drive_access_log(org_id,folder_id,file_id,actor_id,action) values(new.org_id,marked,new.file_id,(select auth.uid()),'upload');
  end if;
  return new;
end;
$$;
revoke all on function private.guard_drive_version() from public,anon,authenticated,service_role;
create trigger guard_drive_version before insert on public.drive_file_versions for each row execute function private.guard_drive_version();

-- Creates a file and its first version together, so a refused version (quota,
-- permission) never leaves an empty file behind. Runs with the caller's RLS.
create function public.drive_add_file(p_org uuid,p_folder uuid,p_name text,p_version uuid,p_size bigint,p_type text,p_sha256 text)
returns uuid language plpgsql set search_path='' as $$
declare created uuid:=gen_random_uuid();
begin
  insert into public.drive_files(id,org_id,folder_id,name,created_by) values(created,p_org,p_folder,p_name,(select auth.uid()));
  insert into public.drive_file_versions(id,org_id,file_id,size_bytes,content_type,sha256,created_by)
    values(p_version,p_org,created,p_size,p_type,p_sha256,(select auth.uid()));
  return created;
end;
$$;

-- Records one access when the file or folder sits under a sensitive folder.
-- Returns whether the access is audited. The caller needs at least view access.
-- The same member, item and action is recorded once a minute, so a caller cannot
-- bury other entries by repeating a call.
create function public.drive_log_access(p_org uuid,p_folder uuid,p_file uuid,p_action text)
returns boolean language plpgsql security definer set search_path='' as $$
declare container uuid:=p_folder; marked uuid;
begin
  if num_nonnulls(p_folder,p_file)<>1 then raise exception 'Name one folder or one file' using errcode='22023'; end if;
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

-- Folder listing with the caller's access level. Without a parent it lists the
-- top-most folders the caller may see, which is where shared folders appear.
create function public.drive_list_folders(p_org uuid,p_parent uuid,p_trashed boolean)
returns table(id uuid,parent_id uuid,name text,sensitive boolean,created_by uuid,created_at timestamptz,trashed_at timestamptz,access integer)
language sql stable set search_path='' as $$
  select f.id,f.parent_id,f.name,f.sensitive,f.created_by,f.created_at,f.trashed_at,
    private.drive_item_level(f.org_id,f.parent_id,f.created_by,f.id,null)
  from public.drive_folders f
  where f.org_id=p_org and case
    when p_trashed then f.trashed_at is not null
    when p_parent is not null then f.parent_id=p_parent and f.trashed_at is null
    else f.trashed_at is null and (f.parent_id is null or not exists(
      select 1 from public.drive_folders p where p.org_id=f.org_id and p.id=f.parent_id))
  end
  order by lower(f.name),f.id limit 500;
$$;

-- File listing with the latest version. A query searches every live file the
-- caller may see by name, skipping anything under a trashed folder.
create function public.drive_list_files(p_org uuid,p_folder uuid,p_trashed boolean,p_query text)
returns table(id uuid,folder_id uuid,name text,created_by uuid,created_at timestamptz,trashed_at timestamptz,access integer,
  version integer,size_bytes bigint,content_type text,updated_at timestamptz)
language sql stable set search_path='' as $$
  select f.id,f.folder_id,f.name,f.created_by,f.created_at,f.trashed_at,
    private.drive_item_level(f.org_id,f.folder_id,f.created_by,null,f.id),
    v.version,v.size_bytes,v.content_type,v.created_at
  from public.drive_files f
  join lateral (select l.version,l.size_bytes,l.content_type,l.created_at from public.drive_file_versions l
    where l.org_id=f.org_id and l.file_id=f.id order by l.version desc limit 1) v on true
  where f.org_id=p_org and case
    when p_trashed then f.trashed_at is not null
    when length(btrim(coalesce(p_query,'')))>0 then f.trashed_at is null
      and position(lower(btrim(p_query)) in lower(f.name))>0 and not private.drive_folder_trashed(f.org_id,f.folder_id)
    when p_folder is not null then f.folder_id=p_folder and f.trashed_at is null
    else f.trashed_at is null and (f.folder_id is null or not exists(
      select 1 from public.drive_folders p where p.org_id=f.org_id and p.id=f.folder_id))
  end
  order by lower(f.name),f.id limit 500;
$$;

-- Breadcrumb from the root down to `p_folder`, limited to folders the caller may see.
create function public.drive_folder_path(p_org uuid,p_folder uuid)
returns table(id uuid,name text,sensitive boolean,trashed_at timestamptz,access integer,depth integer)
language sql stable set search_path='' as $$
  with recursive chain as (
    select f.id,f.parent_id,f.name,f.sensitive,f.trashed_at,f.created_by,1 as depth from public.drive_folders f where f.org_id=p_org and f.id=p_folder
    union all
    select f.id,f.parent_id,f.name,f.sensitive,f.trashed_at,f.created_by,c.depth+1 from public.drive_folders f join chain c on f.id=c.parent_id
      where f.org_id=p_org and c.depth<32
  )
  select c.id,c.name,c.sensitive,c.trashed_at,private.drive_item_level(p_org,c.parent_id,c.created_by,c.id,null),c.depth
  from chain c order by c.depth desc;
$$;

-- The caller's access level on one folder or one file (0 when it is not visible).
create function public.drive_access_level(p_org uuid,p_folder uuid,p_file uuid)
returns integer language sql stable set search_path='' as $$
  select greatest(private.drive_folder_level(p_org,p_folder),private.drive_file_level(p_org,p_file));
$$;

do $$
declare target text;
begin
  foreach target in array array['drive_add_file(uuid,uuid,text,uuid,bigint,text,text)','drive_log_access(uuid,uuid,uuid,text)',
    'drive_list_folders(uuid,uuid,boolean)','drive_list_files(uuid,uuid,boolean,text)','drive_folder_path(uuid,uuid)',
    'drive_access_level(uuid,uuid,uuid)'] loop
    execute format('revoke all on function public.%s from public,anon,service_role',target);
    execute format('grant execute on function public.%s to authenticated',target);
  end loop;
end $$;

-- Register the drive columns in the privacy catalog with the same conservative
-- starting values as existing tables: personal, protection unverified, review required.
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname like 'drive\_%';
