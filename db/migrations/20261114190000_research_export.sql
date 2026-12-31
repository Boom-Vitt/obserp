-- Research / analytics export (#355).
-- Pseudonym keys stay in the installation's private file, never in this database
-- and never in the exported file. This is not an anonymity determination.

create table public.research_field_registry (
  module text not null check(module in ('clients','contacts','cohort')),
  field text not null check(field ~ '^[a-z_]{1,40}$'),
  classification text not null check(classification in ('public','internal','personal','sensitive','health')),
  transform text not null check(transform in ('drop','pseudonym','birth','province','month','keep','free_text')),
  primary key(module,field)
);
create table public.research_export_grants (
  org_id uuid not null references public.organizations(id) on delete cascade,
  role_key text not null references public.roles(key) on delete cascade,
  granted_by uuid not null references auth.users(id),
  granted_at timestamptz not null default now(),
  primary key(org_id,role_key),
  check(role_key <> 'owner')
);
create table public.research_exports (
  org_id uuid not null references public.organizations(id) on delete cascade,
  id uuid not null,
  module text not null check(module in ('clients','contacts','cohort')),
  purpose text not null check(purpose ~ '^[a-z][a-z0-9_.-]{0,79}$'),
  range_from date not null,
  range_to date not null,
  profile jsonb not null,
  row_count integer not null check(row_count between 0 and 2000),
  status text not null check(status in ('pending','ready','expired')),
  ciphertext text,
  expires_at timestamptz not null,
  retain_days integer not null check(retain_days between 1 and 30),
  created_by uuid not null references auth.users(id),
  created_at timestamptz not null default now(),
  confirmed_at timestamptz,
  confirmed_by uuid references auth.users(id),
  primary key(org_id,id),
  check(range_from <= range_to),
  check(octet_length(profile::text) <= 8000),
  check(ciphertext is null or (octet_length(ciphertext) <= 700000 and ciphertext ~ '^r1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$')),
  check((status in ('pending','ready')) = (ciphertext is not null)),
  check((status = 'pending') = (confirmed_at is null and confirmed_by is null)),
  check((confirmed_at is null) = (confirmed_by is null))
);
create index research_export_grants_role_idx on public.research_export_grants(role_key);
create index research_export_grants_granted_by_idx on public.research_export_grants(granted_by);
create index research_exports_created_by_idx on public.research_exports(created_by);
create index research_exports_confirmed_by_idx on public.research_exports(confirmed_by);
create index research_exports_due on public.research_exports(expires_at, org_id) where ciphertext is not null;

alter table public.research_field_registry enable row level security;
alter table public.research_field_registry force row level security;
alter table public.research_export_grants enable row level security;
alter table public.research_export_grants force row level security;
alter table public.research_exports enable row level security;
alter table public.research_exports force row level security;
revoke all on public.research_field_registry, public.research_export_grants, public.research_exports from public, anon, authenticated, service_role;
grant select on public.research_field_registry to authenticated;
create policy research_registry_read on public.research_field_registry for select to authenticated using(true);
-- Direct reads stay closed. Commands are the only path, and these policies name that choice for the coverage audit.
create policy research_grants_none on public.research_export_grants for select to authenticated using(false);
create policy research_exports_none on public.research_exports for select to authenticated using(false);

insert into public.research_field_registry(module,field,classification,transform) values
  ('clients','id','internal','pseudonym'),
  ('clients','name','personal','drop'),
  ('clients','industry','internal','keep'),
  ('clients','source','internal','keep'),
  ('clients','notes','personal','free_text'),
  ('clients','owner','personal','pseudonym'),
  ('clients','billing_address','personal','drop'),
  ('clients','tax_id','sensitive','drop'),
  ('clients','branch_label','internal','keep'),
  ('clients','portal_token','sensitive','drop'),
  ('clients','created_at','internal','month'),
  ('contacts','id','internal','pseudonym'),
  ('contacts','client_id','internal','pseudonym'),
  ('contacts','name','personal','drop'),
  ('contacts','email','personal','drop'),
  ('contacts','phone','personal','drop'),
  ('contacts','role','internal','keep'),
  ('contacts','lead_status','internal','keep'),
  ('contacts','do_not_call','internal','keep'),
  ('contacts','created_at','internal','month'),
  ('cohort','subject_id','internal','pseudonym'),
  ('cohort','name','personal','drop'),
  ('cohort','national_id','sensitive','drop'),
  ('cohort','hn','personal','drop'),
  ('cohort','phone','personal','drop'),
  ('cohort','email','personal','drop'),
  ('cohort','address','personal','drop'),
  ('cohort','photo','personal','drop'),
  ('cohort','note','personal','free_text'),
  ('cohort','birth_date','personal','birth'),
  ('cohort','postcode','personal','province'),
  ('cohort','admitted_on','internal','month'),
  ('cohort','sex','internal','keep'),
  ('cohort','visit_type','internal','keep');

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('research_field_registry','module','internal','metadata',false),
  ('research_field_registry','field','internal','metadata',false),
  ('research_field_registry','classification','internal','metadata',false),
  ('research_field_registry','transform','internal','metadata',false),
  ('research_export_grants','org_id','internal','unverified',true),
  ('research_export_grants','role_key','internal','unverified',true),
  ('research_export_grants','granted_by','personal','unverified',true),
  ('research_export_grants','granted_at','internal','unverified',true),
  ('research_exports','org_id','internal','unverified',true),
  ('research_exports','id','internal','unverified',true),
  ('research_exports','module','internal','metadata',true),
  ('research_exports','purpose','internal','metadata',true),
  ('research_exports','range_from','internal','metadata',true),
  ('research_exports','range_to','internal','metadata',true),
  ('research_exports','profile','internal','metadata',true),
  ('research_exports','row_count','internal','metadata',true),
  ('research_exports','status','internal','metadata',true),
  ('research_exports','ciphertext','personal','application_encrypted',true),
  ('research_exports','expires_at','internal','metadata',true),
  ('research_exports','retain_days','internal','metadata',true),
  ('research_exports','created_by','personal','unverified',true),
  ('research_exports','created_at','internal','metadata',true),
  ('research_exports','confirmed_at','internal','metadata',true),
  ('research_exports','confirmed_by','personal','unverified',true);

create function private.research_profile_ok(p jsonb) returns boolean
language sql immutable set search_path='' as $$
  select jsonb_typeof(p)='object'
    and octet_length(p::text)<=8000
    and not exists(select 1 from jsonb_object_keys(p) k where k not in (
      'fields','smallestGroup','smallestGroupAfter','suppressedRows','warnings','birth','pseudonymise','threshold','keyVersion'))
    and jsonb_typeof(p->'fields')='array' and jsonb_typeof(p->'warnings')='array'
    and p->>'birth' in ('year','age_band') and jsonb_typeof(p->'pseudonymise')='boolean'
    and jsonb_typeof(p->'smallestGroup') in ('number','null') and jsonb_typeof(p->'smallestGroupAfter') in ('number','null')
    and jsonb_typeof(p->'suppressedRows')='number' and jsonb_typeof(p->'threshold')='number'
    and (p->>'suppressedRows') ~ '^[0-9]{1,4}$' and (p->>'threshold') ~ '^[0-9]{1,3}$'
    and (jsonb_typeof(p->'smallestGroup')='null' or (p->>'smallestGroup') ~ '^[0-9]{1,4}$')
    and (jsonb_typeof(p->'smallestGroupAfter')='null' or (p->>'smallestGroupAfter') ~ '^[0-9]{1,4}$')
    and (p->'keyVersion' is null or jsonb_typeof(p->'keyVersion') in ('number','null'))
    and (p->'keyVersion' is null or jsonb_typeof(p->'keyVersion')='null' or (p->>'keyVersion') ~ '^[1-9][0-9]{0,3}$')
    and not exists(select 1 from jsonb_array_elements(p->'fields') f
      where jsonb_typeof(f)<>'object' or (select count(*) from jsonb_object_keys(f))<>2
        or coalesce(f->>'field','') !~ '^[a-z_]{1,40}$'
        or coalesce(f->>'transform','') not in ('drop','pseudonym','birth','province','month','keep','free_text'))
    and not exists(select 1 from jsonb_array_elements(p->'warnings') w
      where jsonb_typeof(w)<>'string' or coalesce(w#>>'{}','') !~ '^[a-z_]{1,40}$');
$$;
revoke all on function private.research_profile_ok(jsonb) from public, anon, authenticated, service_role;

create function private.research_audit(p_org uuid, p_action text, p_id uuid, p_meta jsonb) returns void
language plpgsql security definer set search_path='' as $$
begin
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,auth.uid(),'research_export',p_id,p_action,'Research export '||p_action,coalesce(p_meta,'{}'::jsonb));
end;
$$;
revoke all on function private.research_audit(uuid,text,uuid,jsonb) from public, anon, authenticated, service_role;

create function private.expire_research_exports(p_org uuid, p_limit integer) returns integer
language plpgsql set search_path='' as $$
declare removed integer:=0; dropped integer:=0; expired integer:=0;
begin
  delete from public.research_exports where org_id=p_org and id in (
    select id from public.research_exports where org_id=p_org and status='pending' and expires_at<=now()
    order by expires_at,id limit p_limit for update skip locked);
  get diagnostics dropped=row_count;
  update public.research_exports set ciphertext=null, status='expired' where org_id=p_org and id in (
    select id from public.research_exports where org_id=p_org and status='ready' and expires_at<=now() and ciphertext is not null
    order by expires_at,id limit p_limit for update skip locked);
  get diagnostics expired=row_count;
  removed:=dropped+expired;
  if removed>0 then perform private.research_audit(p_org,'expired',null,jsonb_build_object('pending',dropped,'ready',expired)); end if;
  return removed;
end;
$$;
revoke all on function private.expire_research_exports(uuid,integer) from public, anon, authenticated, service_role;

create function public.research_export_command(p_org uuid, p_command text, p_data jsonb default '{}') returns jsonb
language plpgsql security definer set search_path='' as $$
declare
  member boolean; is_owner boolean; allowed boolean; staff boolean;
  record_id uuid; item public.research_exports; result jsonb; listed jsonb;
begin
  if p_command is null or p_command !~ '^[a-z_]{1,40}$' or p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>100000
    or p_org is null or not exists(select 1 from public.organizations where id=p_org) then
    raise exception 'Invalid research export command' using errcode='22023';
  end if;
  perform 1 from public.organizations where id=p_org for update;
  member:=private.is_org_member(p_org);
  is_owner:=member and exists(select 1 from public.memberships where org_id=p_org and user_id=auth.uid() and role='owner');
  staff:=private.is_org_staff(p_org);
  allowed:=member and (is_owner or exists(
    select 1 from public.user_roles ur join public.research_export_grants g on g.org_id=ur.org_id and g.role_key=ur.role_key
    where ur.org_id=p_org and ur.user_id=auth.uid()));
  if p_command='status' then
    select coalesce(jsonb_agg(page.export_item order by page.created_at desc, page.export_id desc),'[]'::jsonb) into listed
    from (
      select e.created_at, e.id as export_id, jsonb_build_object(
        'id',e.id,'module',e.module,'purpose',e.purpose,'rowCount',e.row_count,'status',e.status,
        'createdAt',e.created_at,'expiresAt',e.expires_at,'from',e.range_from,'to',e.range_to,
        'fields',e.profile->'fields','smallestGroup',e.profile->'smallestGroup','smallestGroupAfter',e.profile->'smallestGroupAfter',
        'suppressedRows',e.profile->'suppressedRows','warnings',e.profile->'warnings','threshold',e.profile->'threshold',
        'birth',e.profile->'birth','pseudonymise',e.profile->'pseudonymise') as export_item
      from public.research_exports e where e.org_id=p_org and allowed order by e.created_at desc, e.id desc limit 100
    ) page;
    return jsonb_build_object('allowed',allowed,'owner',is_owner,
      'grants',case when is_owner then coalesce((select jsonb_agg(g.role_key order by g.role_key) from public.research_export_grants g where g.org_id=p_org),'[]'::jsonb) else '[]'::jsonb end,
      'exports',coalesce(listed,'[]'::jsonb));
  end if;
  if p_command='ropa' and (allowed or staff) then
    if (select count(*) from public.research_exports where org_id=p_org and status in ('ready','expired'))>1000 then
      raise exception 'Research record list exceeds the batch limit' using errcode='22023';
    end if;
    select coalesce(jsonb_agg(page.export_item order by page.created_at, page.export_id),'[]'::jsonb) into result from (
      select e.created_at, e.id as export_id, jsonb_build_object(
        'id',e.id,'purpose',e.purpose,'module',e.module,'rowCount',e.row_count,'recordedAt',e.created_at,
        'actorId',e.created_by,'status',e.status,'from',e.range_from,'to',e.range_to,
        'fields',e.profile->'fields','threshold',e.profile->'threshold','personalData',true) as export_item
      from public.research_exports e where e.org_id=p_org and e.status in ('ready','expired')
    ) page;
    perform private.research_audit(p_org,'ropa',null,jsonb_build_object('count',jsonb_array_length(coalesce(result,'[]'::jsonb))));
    return coalesce(result,'[]'::jsonb);
  end if;
  if not allowed or (p_command='grant' and not is_owner) then
    perform private.research_audit(p_org,'denied',null,jsonb_build_object('command',p_command));
    return jsonb_build_object('denied',true);
  end if;
  if p_command='gate' then return jsonb_build_object('allowed',true); end if;
  if p_command='grant' then
    if coalesce(p_data->>'roleKey','') !~ '^[a-z][a-z_]{1,31}$' or p_data->>'roleKey'='owner'
      or jsonb_typeof(p_data->'granted') is distinct from 'boolean'
      or not exists(select 1 from public.roles where key=p_data->>'roleKey') then
      raise exception 'Invalid research export role' using errcode='22023';
    end if;
    if (p_data->>'granted')::boolean then
      insert into public.research_export_grants(org_id,role_key,granted_by) values(p_org,p_data->>'roleKey',auth.uid())
        on conflict(org_id,role_key) do update set granted_by=excluded.granted_by, granted_at=now();
    else
      delete from public.research_export_grants where org_id=p_org and role_key=p_data->>'roleKey';
    end if;
    perform private.research_audit(p_org,case when (p_data->>'granted')::boolean then 'grant' else 'revoke' end,null,jsonb_build_object('roleKey',p_data->>'roleKey','granted',p_data->'granted'));
    return jsonb_build_object('roleKey',p_data->>'roleKey','granted',p_data->'granted');
  end if;
  if p_command='store' then
    begin
      record_id:=nullif(p_data->>'id','')::uuid;
      if record_id is null or (p_data->>'from')::date > (p_data->>'to')::date then raise exception 'Invalid research export' using errcode='22023'; end if;
    exception when invalid_text_representation or datetime_field_overflow or invalid_datetime_format then
      raise exception 'Invalid research export' using errcode='22023';
    end;
    if coalesce(p_data->>'module','') not in ('clients','contacts','cohort')
      or coalesce(p_data->>'purpose','') !~ '^[a-z][a-z0-9_.-]{0,79}$'
      or coalesce(p_data->>'from','') !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$'
      or coalesce(p_data->>'to','') !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$'
      or coalesce(p_data->>'rowCount','') !~ '^[0-9]{1,4}$' or (p_data->>'rowCount')::integer not between 0 and 2000
      or coalesce(p_data->>'retainDays','') !~ '^[0-9]{1,2}$' or (p_data->>'retainDays')::integer not between 1 and 30
      or coalesce(p_data->>'ciphertext','') !~ '^r1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'
      or octet_length(p_data->>'ciphertext')>700000
      or not private.research_profile_ok(p_data->'profile')
      or (select count(*) from public.research_exports where org_id=p_org and status='pending')>=20 then
      raise exception 'Invalid research export' using errcode='22023';
    end if;
    insert into public.research_exports(org_id,id,module,purpose,range_from,range_to,profile,row_count,status,ciphertext,expires_at,retain_days,created_by)
      values(p_org,record_id,p_data->>'module',p_data->>'purpose',(p_data->>'from')::date,(p_data->>'to')::date,p_data->'profile',
        (p_data->>'rowCount')::integer,'pending',p_data->>'ciphertext',now()+interval '1 hour',(p_data->>'retainDays')::integer,auth.uid());
    perform private.research_audit(p_org,'preview',record_id,jsonb_build_object('module',p_data->>'module','purpose',p_data->>'purpose','rowCount',(p_data->>'rowCount')::integer));
    return jsonb_build_object('id',record_id,'status','pending');
  end if;
  if p_command in ('confirm','download') then
    begin
      record_id:=nullif(p_data->>'id','')::uuid;
    exception when invalid_text_representation then
      raise exception 'Invalid research export' using errcode='22023';
    end;
    if record_id is null then raise exception 'Invalid research export' using errcode='22023'; end if;
    select * into item from public.research_exports where org_id=p_org and id=record_id for update;
    if item.id is null or item.expires_at<=now() then raise exception 'Export unavailable' using errcode='P0002'; end if;
    if p_command='confirm' then
      if item.status='ready' then return jsonb_build_object('id',item.id,'status','ready','purpose',item.purpose,'module',item.module); end if;
      if item.status<>'pending' or jsonb_typeof(p_data->'acceptPersonalData') is distinct from 'boolean' or not (p_data->>'acceptPersonalData')::boolean then
        raise exception 'Confirm that the output is still personal data' using errcode='22023';
      end if;
      update public.research_exports set status='ready', confirmed_at=now(), confirmed_by=auth.uid(), expires_at=now()+make_interval(days=>item.retain_days)
        where org_id=p_org and id=item.id;
      perform private.research_audit(p_org,'confirm',item.id,jsonb_build_object('module',item.module,'purpose',item.purpose,'rowCount',item.row_count));
      return jsonb_build_object('id',item.id,'status','ready','purpose',item.purpose,'module',item.module);
    end if;
    if item.status<>'ready' or item.ciphertext is null then raise exception 'Export unavailable' using errcode='P0002'; end if;
    perform private.research_audit(p_org,'download',item.id,jsonb_build_object('module',item.module,'purpose',item.purpose,'rowCount',item.row_count));
    return jsonb_build_object('id',item.id,'purpose',item.purpose,'module',item.module,'ciphertext',item.ciphertext);
  end if;
  raise exception 'Unknown research export command' using errcode='22023';
end;
$$;
revoke all on function public.research_export_command(uuid,text,jsonb) from public, anon, service_role;
grant execute on function public.research_export_command(uuid,text,jsonb) to authenticated;

create function public.purge_research_exports(p_limit integer default 100) returns integer
language plpgsql security definer set search_path='' as $$
declare workspace uuid; removed integer:=0;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Scheduled research export access denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid research export batch' using errcode='22023'; end if;
  for workspace in select id from public.organizations o where exists(
    select 1 from public.research_exports e where e.org_id=o.id and e.ciphertext is not null and e.expires_at<=now()
  ) order by id limit 100 for update skip locked loop
    removed:=removed+private.expire_research_exports(workspace,p_limit);
  end loop;
  return removed;
end;
$$;
revoke all on function public.purge_research_exports(integer) from public, anon, authenticated;
grant execute on function public.purge_research_exports(integer) to service_role;
