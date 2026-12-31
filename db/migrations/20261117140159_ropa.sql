-- Record of processing activities draft (#259).
-- The generator reads what the workspace has configured and stores the owner's
-- edits as numbered versions. The output is a draft for the owner and a lawyer
-- to review; it is not a legal determination.

create table public.ropa_versions (
  org_id uuid not null references public.organizations(id) on delete cascade,
  version integer not null check(version between 1 and 100000),
  entries jsonb not null,
  saved_by uuid not null references auth.users(id),
  saved_at timestamptz not null default now(),
  primary key(org_id,version),
  check(octet_length(entries::text) <= 100000)
);
create index ropa_versions_saved_by_idx on public.ropa_versions(saved_by);
alter table public.ropa_versions enable row level security;
alter table public.ropa_versions force row level security;
revoke all on public.ropa_versions from public, anon, authenticated, service_role;
-- Direct reads stay closed. The command is the only path, and this policy names that choice for the coverage audit.
create policy ropa_versions_none on public.ropa_versions for select to authenticated using(false);

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('ropa_versions','org_id','internal','unverified',true),
  ('ropa_versions','version','internal','metadata',true),
  ('ropa_versions','entries','internal','unverified',true),
  ('ropa_versions','saved_by','personal','unverified',true),
  ('ropa_versions','saved_at','internal','metadata',true);

-- entries is {activityKey: {purpose, lawfulBasis, recipients, transfers, security}}; every value is short text.
create function private.ropa_entries_ok(p jsonb) returns boolean
language sql immutable set search_path='' as $$
  select jsonb_typeof(p)='object'
    and octet_length(p::text)<=100000
    and (select count(*) from jsonb_object_keys(p))<=40
    and not exists(select 1 from jsonb_each(p) e
      where e.key !~ '^[a-z][a-z_]{1,31}$' or jsonb_typeof(e.value)<>'object'
        or exists(select 1 from jsonb_each(e.value) f
          where f.key not in ('purpose','lawfulBasis','recipients','transfers','security')
            or jsonb_typeof(f.value)<>'string' or length(f.value#>>'{}')>1000));
$$;
revoke all on function private.ropa_entries_ok(jsonb) from public, anon, authenticated, service_role;

create function public.ropa_command(p_org uuid, p_command text, p_data jsonb default '{}') returns jsonb
language plpgsql security definer set search_path='' as $$
declare next_version integer; saved public.ropa_versions;
begin
  if p_command is null or p_command not in ('draft','save') or p_data is null or jsonb_typeof(p_data)<>'object'
    or p_org is null or not exists(select 1 from public.organizations where id=p_org) then
    raise exception 'Invalid processing record command' using errcode='22023';
  end if;
  if not private.is_org_staff(p_org) then
    raise exception 'Only an owner or admin can open the processing record' using errcode='42501';
  end if;
  if p_command='save' then
    if private.ropa_entries_ok(p_data->'entries') is not true then
      raise exception 'Invalid processing record' using errcode='22023';
    end if;
    perform 1 from public.organizations where id=p_org for update;
    select coalesce(max(version),0)+1 into next_version from public.ropa_versions where org_id=p_org;
    insert into public.ropa_versions(org_id,version,entries,saved_by) values(p_org,next_version,p_data->'entries',auth.uid())
      returning * into saved;
    insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
      values(p_org,auth.uid(),'ropa','saved','Saved processing record draft',jsonb_build_object('version',saved.version));
    return jsonb_build_object('version',saved.version,'savedAt',saved.saved_at);
  end if;
  select * into saved from public.ropa_versions where org_id=p_org order by version desc limit 1;
  return jsonb_build_object(
    'controller',(select name from public.organizations where id=p_org),
    -- A module is enabled when a role held by at least one member of this workspace grants it.
    'modules',coalesce((select jsonb_agg(distinct split_part(rp.permission_key,':',1))
      from public.user_roles ur join public.role_permissions rp on rp.role_key=ur.role_key
      where ur.org_id=p_org and private.is_org_member_user(p_org,ur.user_id)
        and rp.permission_key like '%:access'),'[]'::jsonb),
    'roles',coalesce((select jsonb_agg(jsonb_build_object('key',r.key,'en',r.name_en,'th',r.name_th,
        'modules',coalesce((select jsonb_agg(split_part(rp.permission_key,':',1) order by rp.permission_key)
          from public.role_permissions rp where rp.role_key=r.key and rp.permission_key like '%:access'),'[]'::jsonb)) order by r.position)
      from public.roles r where exists(select 1 from public.user_roles ur
        where ur.org_id=p_org and ur.role_key=r.key and private.is_org_member_user(p_org,ur.user_id))),'[]'::jsonb),
    -- No settings row means the recording default of 90 days; a null value means recordings are kept until deleted by hand.
    'telesaleRetentionDays',case when exists(select 1 from public.telesale_settings where org_id=p_org)
      then (select coalesce(to_jsonb(retention_days),'null'::jsonb) from public.telesale_settings where org_id=p_org)
      else '90'::jsonb end,
    'retention',coalesce((select jsonb_agg(jsonb_build_object('purpose',t.purpose,'days',t.days) order by t.purpose)
      from public.privacy_retention t where t.org_id=p_org),'[]'::jsonb),
    'consents',coalesce((select jsonb_agg(jsonb_build_object('purpose',c.purpose,'granted',c.granted,'withdrawn',c.withdrawn) order by c.purpose)
      from (select purpose, count(*) filter(where granted) as granted, count(*) filter(where not granted) as withdrawn
        from public.privacy_consents where org_id=p_org group by purpose) c),'[]'::jsonb),
    'processors',coalesce((select jsonb_agg(jsonb_build_object('processorRef',x.processor_ref,'purpose',x.purpose,
        'legalBasisRef',x.legal_basis_ref,'agreementRef',x.agreement_ref,'dataClasses',to_jsonb(x.data_classes)) order by x.processor_ref,x.purpose)
      from (select * from public.privacy_processors where org_id=p_org order by processor_ref,purpose limit 500) x),'[]'::jsonb),
    'researchExports',coalesce((select jsonb_agg(jsonb_build_object('purpose',e.purpose,'module',e.module,'rowCount',e.row_count,
        'status',e.status,'from',e.range_from,'to',e.range_to) order by e.created_at,e.id)
      from (select * from public.research_exports where org_id=p_org and status in ('ready','expired') order by created_at,id limit 500) e),'[]'::jsonb),
    'refusedRequests',coalesce((select jsonb_agg(jsonb_build_object('id',r.id,'type',r.request_type,
        'outcome',r.outcome,'reason',r.outcome_reason,'closedAt',r.closed_at) order by r.closed_at,r.id)
      from public.dsr_requests r where r.org_id=p_org and r.outcome in ('refused','partly_fulfilled')),'[]'::jsonb),
    'saved',case when saved.org_id is null then null else
      jsonb_build_object('version',saved.version,'savedAt',saved.saved_at,'entries',saved.entries) end);
end;
$$;
revoke all on function public.ropa_command(uuid,text,jsonb) from public, anon, service_role;
grant execute on function public.ropa_command(uuid,text,jsonb) to authenticated;
