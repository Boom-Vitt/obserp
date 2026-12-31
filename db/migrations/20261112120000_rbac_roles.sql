-- Role-based module access (#354).
-- roles / permissions / role_permissions are a read-only catalog of built-in
-- roles; user_roles assigns one or more of them to a workspace member.
-- memberships.role stays the base role that capabilities and RLS read: it is
-- always the highest base role among the member's assigned roles.
create table public.roles (
  key text primary key check(key ~ '^[a-z][a-z_]{1,31}$'),
  name_en text not null check(length(btrim(name_en)) between 1 and 60),
  name_th text not null check(length(btrim(name_th)) between 1 and 60),
  base_role public.role_enum not null,
  position smallint not null unique
);
create table public.permissions (
  key text primary key check(key ~ '^[a-z][a-z_]{1,31}:[a-z]{2,16}$'),
  name_en text not null check(length(btrim(name_en)) between 1 and 60),
  name_th text not null check(length(btrim(name_th)) between 1 and 60)
);
create table public.role_permissions (
  role_key text not null references public.roles(key) on delete cascade,
  permission_key text not null references public.permissions(key) on delete cascade,
  primary key(role_key,permission_key)
);
create index role_permissions_permission_idx on public.role_permissions(permission_key);
create table public.user_roles (
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null,
  role_key text not null references public.roles(key),
  assigned_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  primary key(org_id,user_id,role_key),
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
create index user_roles_role_idx on public.user_roles(role_key);
create index user_roles_assigned_by_idx on public.user_roles(assigned_by);

insert into public.roles(key,name_en,name_th,base_role,position) values
  ('owner','Owner','เจ้าของ','owner',1),
  ('admin','Admin','ผู้ดูแลระบบ','admin',2),
  ('accountant','Accountant','นักบัญชี','accountant',3),
  ('sales','Sales','ฝ่ายขาย','member',4),
  ('telesale','Telesale','เทเลเซลส์','member',5),
  ('warehouse','Warehouse','คลังสินค้า','member',6),
  ('hr','HR','ฝ่ายบุคคล','member',7),
  ('clinic_staff','Clinic staff','เจ้าหน้าที่คลินิก','member',8),
  ('practitioner','Practitioner','ผู้ให้การรักษา','member',9),
  ('member','Staff','พนักงาน','member',10);
insert into public.permissions(key,name_en,name_th) values
  ('dashboard:access','Dashboard','แดชบอร์ด'),
  ('clients:access','Clients','ลูกค้า'),
  ('crm_inbox:access','Customer inbox','กล่องข้อความลูกค้า'),
  ('deals:access','Deals','ดีล'),
  ('telesale:access','Telesale','โทรขาย'),
  ('quotes:access','Quotes','ใบเสนอราคา'),
  ('inventory:access','Inventory','สินค้าคงคลัง'),
  ('purchases:access','Purchases','ซื้อ'),
  ('vendors:access','Vendors','ผู้ขาย'),
  ('products:access','Products','สินค้า'),
  ('projects:access','Projects','โปรเจกต์'),
  ('timesheets:access','Timesheets','บันทึกเวลา'),
  ('finance:access','Finance','ใบแจ้งหนี้ / ใบเสร็จ'),
  ('expenses:access','Expenses','ค่าใช้จ่าย'),
  ('reports:access','Reports','รายงาน'),
  ('calendar:access','Calendar','ปฏิทิน'),
  ('templates:access','Templates','แม่แบบ'),
  ('assistant:access','ERP AI','แชท AI องค์กร'),
  ('documents:access','Document OCR','อ่านเอกสาร OCR'),
  ('intake:access','Intake','รับงาน'),
  ('automation:access','Automation','อัตโนมัติ'),
  ('audit:access','Activity log','บันทึกกิจกรรม'),
  ('company_world:access','Company world','โลกบริษัท'),
  ('company_games:access','Company games','เกมและอันดับ'),
  ('organization:access','Organization','องค์กร'),
  ('blueprint:access','Blueprint','บลูพริ้นท์'),
  ('network:access','Network 3D','เครือข่าย 3D'),
  ('import:access','Data import','นำเข้าข้อมูล'),
  ('meetings:access','Meetings','ประชุมวิดีโอ'),
  ('chat:access','Team chat','แชททีม'),
  ('drive:access','Drive','ไดรฟ์');
insert into public.role_permissions(role_key,permission_key) values
  ('owner','dashboard:access'),('owner','clients:access'),('owner','crm_inbox:access'),('owner','deals:access'),('owner','telesale:access'),('owner','quotes:access'),('owner','inventory:access'),('owner','purchases:access'),('owner','vendors:access'),('owner','products:access'),('owner','projects:access'),('owner','timesheets:access'),('owner','finance:access'),('owner','expenses:access'),('owner','reports:access'),('owner','calendar:access'),('owner','templates:access'),('owner','assistant:access'),('owner','documents:access'),('owner','intake:access'),('owner','automation:access'),('owner','audit:access'),('owner','company_world:access'),('owner','company_games:access'),('owner','organization:access'),('owner','blueprint:access'),('owner','network:access'),('owner','import:access'),('owner','meetings:access'),('owner','chat:access'),('owner','drive:access'),
  ('admin','dashboard:access'),('admin','clients:access'),('admin','crm_inbox:access'),('admin','deals:access'),('admin','telesale:access'),('admin','quotes:access'),('admin','inventory:access'),('admin','purchases:access'),('admin','vendors:access'),('admin','products:access'),('admin','projects:access'),('admin','timesheets:access'),('admin','finance:access'),('admin','expenses:access'),('admin','reports:access'),('admin','calendar:access'),('admin','templates:access'),('admin','assistant:access'),('admin','documents:access'),('admin','intake:access'),('admin','automation:access'),('admin','audit:access'),('admin','company_world:access'),('admin','company_games:access'),('admin','organization:access'),('admin','blueprint:access'),('admin','network:access'),('admin','import:access'),('admin','meetings:access'),('admin','chat:access'),('admin','drive:access'),
  ('accountant','dashboard:access'),('accountant','clients:access'),('accountant','crm_inbox:access'),('accountant','deals:access'),('accountant','quotes:access'),('accountant','inventory:access'),('accountant','purchases:access'),('accountant','vendors:access'),('accountant','products:access'),('accountant','projects:access'),('accountant','timesheets:access'),('accountant','finance:access'),('accountant','expenses:access'),('accountant','reports:access'),('accountant','calendar:access'),('accountant','templates:access'),('accountant','assistant:access'),('accountant','documents:access'),('accountant','intake:access'),('accountant','automation:access'),('accountant','audit:access'),('accountant','company_world:access'),('accountant','company_games:access'),('accountant','organization:access'),('accountant','blueprint:access'),('accountant','import:access'),('accountant','meetings:access'),('accountant','chat:access'),('accountant','drive:access'),
  ('sales','dashboard:access'),('sales','clients:access'),('sales','crm_inbox:access'),('sales','deals:access'),('sales','quotes:access'),('sales','products:access'),('sales','calendar:access'),('sales','templates:access'),('sales','assistant:access'),('sales','documents:access'),('sales','intake:access'),('sales','company_world:access'),('sales','company_games:access'),('sales','meetings:access'),('sales','chat:access'),('sales','drive:access'),
  ('telesale','dashboard:access'),('telesale','clients:access'),('telesale','crm_inbox:access'),('telesale','deals:access'),('telesale','telesale:access'),('telesale','calendar:access'),('telesale','assistant:access'),('telesale','company_world:access'),('telesale','company_games:access'),('telesale','meetings:access'),('telesale','chat:access'),('telesale','drive:access'),
  ('warehouse','dashboard:access'),('warehouse','inventory:access'),('warehouse','purchases:access'),('warehouse','vendors:access'),('warehouse','products:access'),('warehouse','calendar:access'),('warehouse','assistant:access'),('warehouse','documents:access'),('warehouse','company_world:access'),('warehouse','company_games:access'),('warehouse','organization:access'),('warehouse','meetings:access'),('warehouse','chat:access'),('warehouse','drive:access'),
  ('hr','dashboard:access'),('hr','timesheets:access'),('hr','expenses:access'),('hr','calendar:access'),('hr','assistant:access'),('hr','documents:access'),('hr','company_world:access'),('hr','company_games:access'),('hr','organization:access'),('hr','meetings:access'),('hr','chat:access'),('hr','drive:access'),
  ('clinic_staff','dashboard:access'),('clinic_staff','clients:access'),('clinic_staff','crm_inbox:access'),('clinic_staff','quotes:access'),('clinic_staff','products:access'),('clinic_staff','calendar:access'),('clinic_staff','assistant:access'),('clinic_staff','documents:access'),('clinic_staff','intake:access'),('clinic_staff','company_world:access'),('clinic_staff','company_games:access'),('clinic_staff','meetings:access'),('clinic_staff','chat:access'),('clinic_staff','drive:access'),
  ('practitioner','dashboard:access'),('practitioner','clients:access'),('practitioner','projects:access'),('practitioner','timesheets:access'),('practitioner','calendar:access'),('practitioner','assistant:access'),('practitioner','documents:access'),('practitioner','company_world:access'),('practitioner','company_games:access'),('practitioner','meetings:access'),('practitioner','chat:access'),('practitioner','drive:access'),
  ('member','dashboard:access'),('member','clients:access'),('member','crm_inbox:access'),('member','deals:access'),('member','telesale:access'),('member','quotes:access'),('member','inventory:access'),('member','purchases:access'),('member','vendors:access'),('member','products:access'),('member','projects:access'),('member','timesheets:access'),('member','finance:access'),('member','expenses:access'),('member','reports:access'),('member','calendar:access'),('member','templates:access'),('member','assistant:access'),('member','documents:access'),('member','intake:access'),('member','automation:access'),('member','company_world:access'),('member','company_games:access'),('member','organization:access'),('member','blueprint:access'),('member','import:access'),('member','meetings:access'),('member','chat:access'),('member','drive:access');

insert into public.user_roles(org_id,user_id,role_key)
  select org_id,user_id,role::text from public.memberships;

alter table public.roles enable row level security;
alter table public.roles force row level security;
alter table public.permissions enable row level security;
alter table public.permissions force row level security;
alter table public.role_permissions enable row level security;
alter table public.role_permissions force row level security;
alter table public.user_roles enable row level security;
alter table public.user_roles force row level security;
revoke all on public.roles,public.permissions,public.role_permissions,public.user_roles from anon,authenticated;
grant select on public.roles,public.permissions,public.role_permissions,public.user_roles to authenticated;
-- The catalog holds no workspace data. Assignments are visible to the member
-- they belong to and to the workspace's owner and admins; every write goes
-- through set_member_roles or the invitation command.
create policy roles_read on public.roles for select to authenticated using(true);
create policy permissions_read on public.permissions for select to authenticated using(true);
create policy role_permissions_read on public.role_permissions for select to authenticated using(true);
create policy user_roles_read on public.user_roles for select to authenticated
  using((user_id=(select auth.uid()) and private.is_org_member(org_id)) or private.is_org_staff(org_id));

-- Highest base role among role keys; null when the list is empty.
create function private.base_role_for(p_roles text[])
returns public.role_enum language sql stable set search_path='' as $$
  select r.base_role from public.roles r where r.key=any(p_roles)
  order by array_position(array['owner','admin','accountant','member'],r.base_role::text) limit 1;
$$;
revoke all on function private.base_role_for(text[]) from public,anon,authenticated,service_role;

-- A membership created or re-ranked outside set_member_roles (workspace
-- provisioning, invitation acceptance) gets the matching built-in role.
create function private.sync_membership_roles()
returns trigger language plpgsql security definer set search_path='' as $$
declare derived public.role_enum;
begin
  select private.base_role_for(array_agg(role_key)) into derived
    from public.user_roles where org_id=new.org_id and user_id=new.user_id;
  if derived is distinct from new.role then
    delete from public.user_roles where org_id=new.org_id and user_id=new.user_id;
    insert into public.user_roles(org_id,user_id,role_key) values(new.org_id,new.user_id,new.role::text);
  end if;
  return null;
end;
$$;
revoke all on function private.sync_membership_roles() from public,anon,authenticated,service_role;
create trigger sync_membership_roles after insert or update of role on public.memberships
  for each row execute function private.sync_membership_roles();

-- Module permissions of the caller in one workspace. Empty unless the caller
-- is a member with the session assurance the workspace helpers require.
create function public.my_permissions(p_org_id uuid)
returns text[] language sql stable security definer set search_path='' as $$
  select coalesce(array_agg(distinct rp.permission_key),'{}'::text[])
  from public.user_roles ur join public.role_permissions rp on rp.role_key=ur.role_key
  where ur.org_id=p_org_id and ur.user_id=(select auth.uid()) and (select private.is_org_member(p_org_id));
$$;
revoke all on function public.my_permissions(uuid) from public,anon,service_role;
grant execute on function public.my_permissions(uuid) to authenticated;

-- Owner or admin replaces a member's roles. Only an owner grants, removes or
-- edits an owner, and a workspace always keeps one.
create function public.set_member_roles(p_org_id uuid,p_user_id uuid,p_roles text[])
returns void language plpgsql security definer set search_path='' as $$
declare actor uuid:=auth.uid(); actor_role public.role_enum; target_role public.role_enum; new_base public.role_enum; keys text[];
begin
  if actor is null or p_org_id is null or p_user_id is null then raise exception 'Invalid role assignment'; end if;
  if not private.is_org_staff(p_org_id) then raise exception 'Only an owner or admin can assign roles'; end if;
  select array_agg(distinct k order by k) into keys from unnest(p_roles) k;
  if keys is null or cardinality(keys)>16 or exists(select 1 from unnest(keys) k where not exists(select 1 from public.roles r where r.key=k)) then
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
end;
$$;
revoke all on function public.set_member_roles(uuid,uuid,text[]) from public,anon,service_role;
grant execute on function public.set_member_roles(uuid,uuid,text[]) to authenticated;

-- Invitations may name the roles the new member starts with. invitations.role
-- stays their base role, so the existing owner-offer guard keeps applying.
alter table public.invitations add column role_keys text[] not null default '{}';
create function private.guard_invitation_roles()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  if cardinality(new.role_keys)=0 then return new; end if;
  if cardinality(new.role_keys)>16 or exists(select 1 from unnest(new.role_keys) k where not exists(select 1 from public.roles r where r.key=k)) then
    raise exception 'Unknown invitation role';
  end if;
  if private.base_role_for(new.role_keys) is distinct from new.role then raise exception 'Invitation roles do not match the base role'; end if;
  return new;
end;
$$;
revoke all on function private.guard_invitation_roles() from public,anon,authenticated,service_role;
create trigger guard_invitation_roles before insert or update on public.invitations
  for each row execute function private.guard_invitation_roles();

create or replace function public.accept_workspace_invitation(p_token text)
returns uuid language plpgsql security definer set search_path='' as $$
declare actor uuid:=auth.uid(); email text; invitation public.invitations; joined integer;
begin
  if actor is null or p_token is null or length(p_token)>200 then raise exception 'Invalid invitation'; end if;
  select lower(u.email) into email from auth.users u where id=actor and u.email_confirmed_at is not null;
  if email is null or email='' then raise exception 'Verified recipient email required'; end if;
  select * into invitation from public.invitations where token=p_token for update;
  if not found or lower(invitation.email)<>email then raise exception 'Invitation unavailable for this recipient'; end if;
  if invitation.status='accepted' and invitation.accepted_by=actor and private.is_org_member(invitation.org_id) then return invitation.org_id; end if;
  if invitation.status<>'pending' or (invitation.expires_at is not null and invitation.expires_at<=now()) then raise exception 'Invitation expired or revoked'; end if;
  insert into public.memberships(org_id,user_id,role) values(invitation.org_id,actor,invitation.role) on conflict(user_id,org_id) do nothing;
  get diagnostics joined=row_count;
  -- An existing member keeps their roles; a new one starts with the invited set.
  if joined=1 and cardinality(invitation.role_keys)>0 then
    delete from public.user_roles where org_id=invitation.org_id and user_id=actor and role_key<>all(invitation.role_keys);
    insert into public.user_roles(org_id,user_id,role_key,assigned_by)
      select invitation.org_id,actor,k,invitation.invited_by from unnest(invitation.role_keys) k on conflict do nothing;
  end if;
  update public.invitations set status='accepted',accepted_by=actor where id=invitation.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(invitation.org_id,actor,'invitation',invitation.id,'invitation_accepted','Intended recipient accepted invitation');
  return invitation.org_id;
end;
$$;
revoke all on function public.accept_workspace_invitation(text) from public,anon,service_role;
grant execute on function public.accept_workspace_invitation(text) to authenticated;

-- Data classification register (privacy_classification). The role catalog holds
-- no personal data. An assignment links a workspace member to a role, so it
-- starts as personal and unreviewed, like every other member record.
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,
  case when c.relname in ('roles','permissions','role_permissions') then 'internal' else 'personal' end,
  case when c.relname in ('roles','permissions','role_permissions') then 'metadata' else 'unverified' end,
  c.relname not in ('roles','permissions','role_permissions')
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r'
  and (c.relname in ('roles','permissions','role_permissions','user_roles') or (c.relname='invitations' and a.attname='role_keys'))
on conflict do nothing;
