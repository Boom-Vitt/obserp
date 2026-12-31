-- Incident tracking and revision evidence. Notification delivery remains an operator action.
create function private.breach_snapshot_valid(p jsonb) returns boolean
language plpgsql immutable set search_path = '' as $$
declare
  k text;
  aware timestamptz;
  sent timestamptz;
  closed timestamptz;
begin
  if jsonb_typeof(p) is distinct from 'object' or octet_length(p::text) > 60000
    or not (p ?& array['awareAt','reportedBy','type','description','dataCategories','subjectCount','recordCount',
      'sensitiveData','risk','riskReason','pdpcDecision','pdpcSentAt','pdpcChannel','pdpcReference','pdpcSummary',
      'pdpcLateReason','subjectNoticeRequired','subjectSentAt','subjectMethod','subjectNoticeCount',
      'containment','remediation','eventIds','status','closedAt'])
    or (select count(*) from jsonb_object_keys(p)) <> 25 then return false; end if;
  foreach k in array array['reportedBy','description','dataCategories','riskReason','pdpcChannel',
      'pdpcReference','pdpcSummary','pdpcLateReason','subjectMethod','containment','remediation'] loop
    if jsonb_typeof(p->k) is distinct from 'string' or length(p->>k) > 4000 then return false; end if;
  end loop;
  foreach k in array array['reportedBy','pdpcChannel','pdpcReference','subjectMethod'] loop
    if length(p->>k) > 200 then return false; end if;
  end loop;
  if (p->>'reportedBy') !~ '[^[:space:]]' or (p->>'description') !~ '[^[:space:]]' or (p->>'dataCategories') !~ '[^[:space:]]'
    or p->>'type' not in ('confidentiality','integrity','availability')
    or p->>'risk' not in ('unassessed','no_risk','risk','high_risk')
    or p->>'pdpcDecision' not in ('pending','required','not_required')
    or p->>'status' not in ('investigating','contained','closed')
    or jsonb_typeof(p->'type') is distinct from 'string'
    or jsonb_typeof(p->'risk') is distinct from 'string'
    or jsonb_typeof(p->'pdpcDecision') is distinct from 'string'
    or jsonb_typeof(p->'status') is distinct from 'string'
    or jsonb_typeof(p->'sensitiveData') is distinct from 'boolean'
    or jsonb_typeof(p->'subjectNoticeRequired') is distinct from 'boolean' then return false; end if;
  foreach k in array array['subjectCount','recordCount','subjectNoticeCount'] loop
    if p->k <> 'null'::jsonb and (jsonb_typeof(p->k) is distinct from 'number'
      or (p->>k) !~ '^[0-9]+$' or (p->>k)::numeric > 2147483647) then return false; end if;
  end loop;
  foreach k in array array['awareAt','pdpcSentAt','subjectSentAt','closedAt'] loop
    if k = 'awareAt' or p->k <> 'null'::jsonb then
      if jsonb_typeof(p->k) is distinct from 'string'
        or (p->>k) !~ '^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$'
        or not isfinite((p->>k)::timestamptz) then return false; end if;
    end if;
  end loop;
  aware := (p->>'awareAt')::timestamptz;
  closed := (p->>'closedAt')::timestamptz;
  if p->>'risk' <> 'unassessed' and (p->>'riskReason') !~ '[^[:space:]]' then return false; end if;
  if p->>'pdpcDecision' = 'not_required' and p->>'risk' <> 'no_risk' then return false; end if;
  if p->>'pdpcSentAt' is not null then
    sent := (p->>'pdpcSentAt')::timestamptz;
    if p->>'pdpcDecision' <> 'required' or (p->>'pdpcChannel') !~ '[^[:space:]]'
      or (p->>'pdpcReference') !~ '[^[:space:]]' or (p->>'pdpcSummary') !~ '[^[:space:]]'
      or (sent > aware + interval '72 hours' and (p->>'pdpcLateReason') !~ '[^[:space:]]') then return false; end if;
  end if;
  if p->>'subjectSentAt' is not null and (not (p->>'subjectNoticeRequired')::boolean
    or (p->>'subjectMethod') !~ '[^[:space:]]' or p->'subjectNoticeCount' = 'null'::jsonb) then return false; end if;
  foreach k in array array['pdpcSentAt','subjectSentAt','closedAt'] loop
    if (p->>k)::timestamptz < aware then return false; end if;
  end loop;
  if closed is not null and p->>'status' <> 'closed' then return false; end if;
  if p->>'status' = 'closed' then
    if closed is null or p->>'risk' = 'unassessed' or p->>'pdpcDecision' = 'pending'
      or (p->>'pdpcDecision' = 'required' and p->>'pdpcSentAt' is null)
      or ((p->>'risk' = 'high_risk' or (p->>'subjectNoticeRequired')::boolean)
        and (not (p->>'subjectNoticeRequired')::boolean or p->>'subjectSentAt' is null
          or (p->>'subjectMethod') !~ '[^[:space:]]' or p->'subjectNoticeCount' = 'null'::jsonb))
      or (p->>'pdpcSentAt')::timestamptz > closed or (p->>'subjectSentAt')::timestamptz > closed then return false; end if;
  end if;
  if jsonb_typeof(p->'eventIds') is distinct from 'array' or jsonb_array_length(p->'eventIds') > 50 then return false; end if;
  for k in select value from jsonb_array_elements_text(p->'eventIds') loop
    if k !~ '^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$' then return false; end if;
  end loop;
  if (select count(distinct lower(value)) from jsonb_array_elements_text(p->'eventIds')) <> jsonb_array_length(p->'eventIds') then return false; end if;
  return true;
exception when invalid_text_representation or datetime_field_overflow or invalid_datetime_format or numeric_value_out_of_range then
  return false;
end $$;
revoke all on function private.breach_snapshot_valid(jsonb) from public, anon, authenticated, service_role;

create table public.breach_incident_revisions (
  org_id uuid not null references public.organizations(id),
  incident_id uuid not null,
  revision integer not null check (revision > 0),
  snapshot jsonb not null check (private.breach_snapshot_valid(snapshot)),
  recorded_by uuid not null references auth.users(id),
  recorded_at timestamptz not null default clock_timestamp(),
  primary key (org_id, incident_id, revision)
);
create index breach_incident_revisions_actor_idx on public.breach_incident_revisions(recorded_by);
create index breach_incident_revisions_recent_idx on public.breach_incident_revisions(org_id, recorded_at desc, incident_id);

-- Keep workspace-scoped event links after the security trail adopted a global primary key.
create unique index security_events_org_id_id_key on public.security_events(org_id, id);

create table public.breach_incident_events (
  org_id uuid not null,
  incident_id uuid not null,
  revision integer not null,
  event_id uuid not null,
  primary key (org_id, incident_id, revision, event_id),
  foreign key (org_id, incident_id, revision) references public.breach_incident_revisions(org_id, incident_id, revision),
  foreign key (org_id, event_id) references public.security_events(org_id, id)
);
create index breach_incident_events_event_idx on public.breach_incident_events(org_id, event_id);

create function private.reject_breach_mutation() returns trigger
language plpgsql set search_path = '' as $$
begin
  raise exception 'Incident revisions are append-only' using errcode = '42501';
end $$;
revoke all on function private.reject_breach_mutation() from public, anon, authenticated, service_role;
create trigger breach_incident_revisions_append_only before update or delete on public.breach_incident_revisions
  for each row execute function private.reject_breach_mutation();
create trigger breach_incident_events_append_only before update or delete on public.breach_incident_events
  for each row execute function private.reject_breach_mutation();

alter table public.breach_incident_revisions enable row level security;
alter table public.breach_incident_revisions force row level security;
alter table public.breach_incident_events enable row level security;
alter table public.breach_incident_events force row level security;
revoke all on public.breach_incident_revisions, public.breach_incident_events from public, anon, authenticated, service_role;
grant select on public.breach_incident_revisions, public.breach_incident_events to authenticated;
create policy breach_incident_revisions_staff_read on public.breach_incident_revisions for select to authenticated
  using (private.is_org_staff(org_id));
create policy breach_incident_events_staff_read on public.breach_incident_events for select to authenticated
  using (private.is_org_staff(org_id));

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('breach_incident_revisions','org_id','internal','unverified',true),
  ('breach_incident_revisions','incident_id','internal','unverified',true),
  ('breach_incident_revisions','revision','internal','metadata',false),
  ('breach_incident_revisions','snapshot','personal','unverified',true),
  ('breach_incident_revisions','recorded_by','personal','unverified',true),
  ('breach_incident_revisions','recorded_at','internal','metadata',false),
  ('breach_incident_events','org_id','internal','unverified',true),
  ('breach_incident_events','incident_id','internal','unverified',true),
  ('breach_incident_events','revision','internal','metadata',false),
  ('breach_incident_events','event_id','internal','unverified',true);

create function public.breach_incident_command(p_org uuid, p_command text, p_data jsonb default '{}') returns jsonb
language plpgsql security definer set search_path = '' as $$
declare
  incident uuid;
  current_revision integer;
  expected integer;
  offset_rows integer;
  payload jsonb;
  result jsonb;
  k text;
begin
  if not private.is_org_staff(p_org) then raise exception 'Incident access denied' using errcode = '42501'; end if;
  if jsonb_typeof(p_data) is distinct from 'object' or octet_length(p_data::text) > 65536 then
    raise exception 'Invalid incident command' using errcode = '22023';
  end if;
  if p_command = 'save' then
    if not (p_data ?& array['id','expectedRevision','incident']) or p_data - array['id','expectedRevision','incident'] <> '{}'
      or jsonb_typeof(p_data->'id') is distinct from 'string'
      or (p_data->>'id') !~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
      or jsonb_typeof(p_data->'expectedRevision') is distinct from 'number'
      or (p_data->>'expectedRevision') !~ '^[0-9]+$' or (p_data->>'expectedRevision')::numeric > 2147483646
      or not private.breach_snapshot_valid(p_data->'incident') then
      raise exception 'Invalid incident revision' using errcode = '22023';
    end if;
    incident := (p_data->>'id')::uuid;
    expected := (p_data->>'expectedRevision')::integer;
    payload := p_data->'incident';
    foreach k in array array['awareAt','pdpcSentAt','subjectSentAt','closedAt'] loop
      if (payload->>k)::timestamptz > clock_timestamp() then
        raise exception 'Incident timestamps cannot be in the future' using errcode = '22023';
      end if;
      if payload->>k is not null then
        payload := jsonb_set(payload,array[k],to_jsonb(to_char((payload->>k)::timestamptz at time zone 'UTC','YYYY-MM-DD"T"HH24:MI:SS.US"Z"')));
      end if;
    end loop;
    perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(p_org::text || ':' || incident::text, 0));
    select max(r.revision) into current_revision from public.breach_incident_revisions r
      where r.org_id = p_org and r.incident_id = incident;
    if expected <> coalesce(current_revision, 0) then
      raise exception 'Incident revision has changed' using errcode = '40001';
    end if;
    if exists (select 1 from jsonb_array_elements_text(payload->'eventIds') e
      where not exists (select 1 from public.security_events s where s.org_id = p_org and s.id = e.value::uuid)) then
      raise exception 'Related security event unavailable' using errcode = '22023';
    end if;
    insert into public.breach_incident_revisions(org_id,incident_id,revision,snapshot,recorded_by)
      values(p_org,incident,expected + 1,payload,auth.uid());
    insert into public.breach_incident_events(org_id,incident_id,revision,event_id)
      select p_org,incident,expected + 1,value::uuid from jsonb_array_elements_text(payload->'eventIds');
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(p_org,auth.uid(),'breach_incident',incident,'update','Incident revision recorded',jsonb_build_object('revision',expected + 1));
    select jsonb_build_object('id',r.incident_id,'revision',r.revision,'incident',r.snapshot,'recordedAt',r.recorded_at,'recordedBy',r.recorded_by)
      into result from public.breach_incident_revisions r where r.org_id = p_org and r.incident_id = incident and r.revision = expected + 1;
    return result;
  elsif p_command in ('history','export') then
    if jsonb_typeof(p_data->'id') is distinct from 'string' or p_data - 'id' <> '{}'
      or (p_data->>'id') !~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' then
      raise exception 'Invalid incident ID' using errcode = '22023';
    end if;
    incident := (p_data->>'id')::uuid;
    select jsonb_agg(jsonb_build_object('id',r.incident_id,'revision',r.revision,'incident',r.snapshot,'recordedAt',r.recorded_at,'recordedBy',r.recorded_by) order by r.revision desc)
      into result from public.breach_incident_revisions r where r.org_id = p_org and r.incident_id = incident;
    if result is null then raise exception 'Incident unavailable' using errcode = 'P0002'; end if;
    if p_command = 'export' then
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(p_org,auth.uid(),'breach_incident',incident,'read','Incident register entry exported');
    end if;
    return result;
  elsif p_command in ('list','dashboard') then
    if (p_command = 'dashboard' and p_data <> '{}')
      or (p_command = 'list' and (p_data - 'offset' <> '{}' or (p_data ? 'offset' and (
        jsonb_typeof(p_data->'offset') is distinct from 'number' or (p_data->>'offset') !~ '^[0-9]+$'
        or (p_data->>'offset')::numeric > 1000000)))) then
      raise exception 'Invalid incident query' using errcode = '22023';
    end if;
    offset_rows := coalesce((p_data->>'offset')::integer, 0);
    with latest as (
      select distinct on (r.incident_id) r.* from public.breach_incident_revisions r
      where r.org_id = p_org order by r.incident_id,r.revision desc
    ), selected as (
      select * from latest where p_command = 'list' or (snapshot->>'pdpcSentAt' is null and snapshot->>'pdpcDecision' <> 'not_required')
      order by case when p_command = 'dashboard' then (snapshot->>'awareAt')::timestamptz end asc, recorded_at desc,incident_id
      limit case when p_command = 'dashboard' then 5 else 50 end offset offset_rows
    ) select jsonb_build_object('entries',coalesce(jsonb_agg(jsonb_build_object('id',incident_id,'revision',revision,'incident',snapshot,'recordedAt',recorded_at,'recordedBy',recorded_by)), '[]'::jsonb),
      'total',(select count(*) from latest)) into result from selected;
    if p_command = 'dashboard' then return result->'entries'; end if;
    return result;
  end if;
  raise exception 'Unknown incident command' using errcode = '22023';
exception when invalid_text_representation or numeric_value_out_of_range or invalid_datetime_format or datetime_field_overflow then
  raise exception 'Invalid incident command' using errcode = '22023';
end $$;
revoke all on function public.breach_incident_command(uuid,text,jsonb) from public, anon, service_role;
grant execute on function public.breach_incident_command(uuid,text,jsonb) to authenticated;

-- Incident-linked evidence outlives general security-event retention.
create or replace function public.purge_security_events(p_keep_days integer default 730)
returns bigint language plpgsql security definer set search_path = '' as $$
declare removed bigint;
begin
  if p_keep_days is null or p_keep_days < 365 then
    raise exception 'Security events are kept for at least 365 days' using errcode = '22023';
  end if;
  perform set_config('security_events.purge', 'on', true);
  delete from public.security_events e
    where e.created_at < now() - make_interval(days => p_keep_days)
      and not exists (
        select 1 from public.breach_incident_events b
        where b.org_id = e.org_id and b.event_id = e.id
      );
  get diagnostics removed = row_count;
  perform set_config('security_events.purge', 'off', true);
  return removed;
end;
$$;
revoke all on function public.purge_security_events(integer) from public, anon, authenticated, service_role;
