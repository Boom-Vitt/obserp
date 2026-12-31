-- Customer segments and consent-respecting broadcast lists (#323).
-- A segment is a saved filter over CRM contacts. A broadcast list is a segment
-- narrowed to contacts whose current marketing consent is granted in the shared
-- consent store (public.privacy_consents, purpose 'marketing', subject = contact
-- id). A contact with no consent record is excluded. Nothing here sends a message.

create table public.customer_segments (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  name text not null check(name=btrim(name) and length(name) between 1 and 80),
  criteria jsonb not null,
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  unique(org_id,id)
);
create unique index customer_segments_org_name_key on public.customer_segments(org_id,lower(name));
create index customer_segments_created_by_idx on public.customer_segments(created_by);

create function private.customer_segments_access(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org) and 'clients:access'=any(public.my_permissions(p_org));
$$;
revoke all on function private.customer_segments_access(uuid) from public,anon,service_role;
grant execute on function private.customer_segments_access(uuid) to authenticated;

alter table public.customer_segments enable row level security;
alter table public.customer_segments force row level security;
revoke all on public.customer_segments from public,anon,authenticated;
-- Rows are written only by the commands below.
grant select on public.customer_segments to authenticated;
create policy tenant_read on public.customer_segments for select to authenticated
  using(private.customer_segments_access(org_id));

-- Validates a filter and returns its stored form: known keys only, tags
-- lower-cased and de-duplicated, whole numbers within bounds.
create function private.customer_segment_criteria(p jsonb) returns jsonb
language plpgsql immutable set search_path='' as $$
declare tags text[]; result jsonb:='{}'; k text; n numeric; top numeric;
begin
  if p is null or jsonb_typeof(p)<>'object' or octet_length(p::text)>4000
    or exists(select 1 from jsonb_object_keys(p) key
      where key not in ('tags','minPaidInvoices','minPaidSatang','purchasedWithinDays','activeWithinDays','inactiveForDays')) then
    raise exception 'Invalid segment filter' using errcode='22023';
  end if;
  if p ? 'tags' then
    if jsonb_typeof(p->'tags')<>'array' or jsonb_array_length(p->'tags')>20
      or exists(select 1 from jsonb_array_elements(p->'tags') t
        where jsonb_typeof(t)<>'string' or length(btrim(t#>>'{}')) not between 1 and 50) then
      raise exception 'Invalid segment filter' using errcode='22023';
    end if;
    select array_agg(distinct lower(btrim(t)) order by lower(btrim(t))) into tags from jsonb_array_elements_text(p->'tags') t;
    if tags is not null then result:=result||jsonb_build_object('tags',to_jsonb(tags)); end if;
  end if;
  foreach k in array array['minPaidInvoices','minPaidSatang','purchasedWithinDays','activeWithinDays','inactiveForDays'] loop
    if p ? k then
      if jsonb_typeof(p->k)<>'number' then raise exception 'Invalid segment filter' using errcode='22023'; end if;
      n:=(p->>k)::numeric;
      top:=case k when 'minPaidSatang' then 9007199254740991 when 'minPaidInvoices' then 100000 else 3650 end;
      if n<>trunc(n) or n<1 or n>top then raise exception 'Invalid segment filter' using errcode='22023'; end if;
      result:=result||jsonb_build_object(k,n::bigint);
    end if;
  end loop;
  if result ? 'activeWithinDays' and result ? 'inactiveForDays' then
    raise exception 'Invalid segment filter' using errcode='22023';
  end if;
  return result;
end $$;
revoke all on function private.customer_segment_criteria(jsonb) from public,anon,authenticated,service_role;

-- Every contact the filter matches, with its current marketing consent. Callers
-- check access first. Filters combine with AND:
--   tags                any of these tags on a customer-inbox conversation linked to the contact
--   minPaidInvoices     the contact's client has at least this many paid invoices
--   minPaidSatang       those paid invoices total at least this amount
--   purchasedWithinDays the client's latest paid invoice was issued within this many days
--   activeWithinDays    the client (or one of its deals) has an activity logged within this many days
--   inactiveForDays     the client has no activity logged within this many days
create function private.customer_segment_contacts(p_org uuid,p_criteria jsonb)
returns table(contact_id uuid,consented boolean)
language sql stable security definer set search_path='' as $$
  with f as (
    select array(select jsonb_array_elements_text(p_criteria->'tags')) as tags,
      (p_criteria->>'minPaidInvoices')::bigint as min_paid_invoices,
      (p_criteria->>'minPaidSatang')::bigint as min_paid_satang,
      (p_criteria->>'purchasedWithinDays')::integer as purchased_days,
      (p_criteria->>'activeWithinDays')::integer as active_days,
      (p_criteria->>'inactiveForDays')::integer as inactive_days
  ), paid as (
    select i.client_id,count(*) as invoices,sum(i.amount_satang) as satang,max(i.issue_date) as last_issue
    from public.invoices i where i.org_id=p_org and i.status='paid' group by i.client_id
  ), touched as (
    select coalesce(a.client_id,d.client_id) as client_id,max(a.created_at) as last_at
    from public.activities a left join public.deals d on d.org_id=a.org_id and d.id=a.deal_id
    where a.org_id=p_org group by 1
  )
  select c.id,
    exists(select 1 from public.privacy_consents pc
      where pc.org_id=p_org and pc.subject_id=c.id and pc.purpose='marketing' and pc.granted)
  from public.contacts c cross join f
    left join paid on paid.client_id=c.client_id
    left join touched on touched.client_id=c.client_id
  where c.org_id=p_org
    and (cardinality(f.tags)=0 or exists(select 1 from public.inbox_threads t cross join unnest(t.tags) tag
      where t.org_id=p_org and t.contact_id=c.id and lower(btrim(tag))=any(f.tags)))
    and (f.min_paid_invoices is null or coalesce(paid.invoices,0)>=f.min_paid_invoices)
    and (f.min_paid_satang is null or coalesce(paid.satang,0)>=f.min_paid_satang)
    and (f.purchased_days is null or paid.last_issue>=current_date-f.purchased_days)
    and (f.active_days is null or touched.last_at>=now()-make_interval(days=>f.active_days))
    and (f.inactive_days is null or touched.last_at is null or touched.last_at<now()-make_interval(days=>f.inactive_days));
$$;
revoke all on function private.customer_segment_contacts(uuid,jsonb) from public,anon,authenticated,service_role;

-- Counts for an unsaved filter: every match, and the matches that may be contacted.
create function public.customer_segment_preview(p_org uuid,p_criteria jsonb) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare result jsonb;
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  select jsonb_build_object('matched',count(*),'consented',count(*) filter(where m.consented)) into result
    from private.customer_segment_contacts(p_org,private.customer_segment_criteria(p_criteria)) m;
  return result;
end $$;

-- Saved segments with their counts, and the tags the builder can offer.
-- ponytail: counts are recomputed for every segment on each call; store them if a workspace keeps many large segments.
create function public.customer_segments_overview(p_org uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare result jsonb;
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  select jsonb_build_object(
    'segments',coalesce((select jsonb_agg(jsonb_build_object('id',s.id,'name',s.name,'criteria',s.criteria,
        'matched',n.matched,'consented',n.consented) order by lower(s.name),s.id)
      from public.customer_segments s cross join lateral (
        select count(*) as matched,count(*) filter(where m.consented) as consented
        from private.customer_segment_contacts(p_org,s.criteria) m) n
      where s.org_id=p_org),'[]'),
    'tags',coalesce((select jsonb_agg(tag order by tag) from (
      select distinct lower(btrim(raw)) as tag from public.inbox_threads t cross join unnest(t.tags) raw
      where t.org_id=p_org and t.contact_id is not null and btrim(raw)<>'' order by 1 limit 200) known),'[]')
  ) into result;
  return result;
end $$;

-- The broadcast list of one saved segment: only contacts with granted marketing consent.
create function public.customer_broadcast_list(p_org uuid,p_segment uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare segment public.customer_segments; result jsonb;
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  select * into segment from public.customer_segments s where s.org_id=p_org and s.id=p_segment;
  if not found then raise exception 'Segment not found' using errcode='P0002'; end if;
  with m as materialized (select * from private.customer_segment_contacts(p_org,segment.criteria))
  select jsonb_build_object('id',segment.id,'name',segment.name,'criteria',segment.criteria,
    'matched',(select count(*) from m),'consented',(select count(*) from m where m.consented),
    -- ponytail: first 500 contacts only; add paging or a file export when lists outgrow one screen.
    'contacts',coalesce((select jsonb_agg(entry) from (
      select jsonb_build_object('id',c.id,'name',c.name,'email',c.email,'phone',c.phone,'clientId',cl.id,'clientName',cl.name) as entry
      from m join public.contacts c on c.org_id=p_org and c.id=m.contact_id
        join public.clients cl on cl.org_id=p_org and cl.id=c.client_id
      where m.consented order by lower(c.name),c.id limit 500) listed),'[]')
  ) into result;
  return result;
end $$;

create function public.create_customer_segment(p_org uuid,p_name text,p_criteria jsonb) returns uuid
language plpgsql security definer set search_path='' as $$
declare result uuid; label text:=btrim(coalesce(p_name,''));
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  if length(label) not between 1 and 80 then raise exception 'Enter a segment name' using errcode='22023'; end if;
  if (select count(*) from public.customer_segments where org_id=p_org)>=200 then
    raise exception 'Segment limit reached' using errcode='22023';
  end if;
  if exists(select 1 from public.customer_segments where org_id=p_org and lower(name)=lower(label)) then
    raise exception 'A segment with this name already exists' using errcode='23505';
  end if;
  insert into public.customer_segments(org_id,name,criteria,created_by)
    values(p_org,label,private.customer_segment_criteria(p_criteria),auth.uid()) returning id into result;
  return result;
end $$;

create function public.delete_customer_segment(p_org uuid,p_segment uuid) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  delete from public.customer_segments where org_id=p_org and id=p_segment;
  if not found then raise exception 'Segment not found' using errcode='P0002'; end if;
end $$;

-- Unsubscribe: withdraws the contact's marketing consent in the shared consent
-- store. It can only withdraw, never grant, so any member with client access may
-- record it. Returns false when the contact was already unsubscribed.
create function public.unsubscribe_marketing_contact(p_org uuid,p_contact uuid) returns boolean
language plpgsql security definer set search_path='' as $$
declare previous boolean; event_id uuid;
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  -- Same workspace lock as public.privacy_command, so a withdrawal cannot race a consent change.
  perform 1 from public.organizations where id=p_org for update;
  if not exists(select 1 from public.contacts where org_id=p_org and id=p_contact) then
    raise exception 'Contact not found' using errcode='P0002';
  end if;
  select granted into previous from public.privacy_consents
    where org_id=p_org and subject_id=p_contact and purpose='marketing';
  if previous is false then return false; end if;
  insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref)
    values(p_org,p_contact,'marketing',false,false,'crm-unsubscribe')
    on conflict(org_id,subject_id,purpose) do update set granted=false,changed_at=now()
    returning id into event_id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,auth.uid(),'privacy_consent',event_id,'consent','Marketing consent withdrawn (unsubscribe)',
      jsonb_build_object('id',event_id,'purpose','marketing','previousGranted',previous,'granted',false,'source','crm_unsubscribe'));
  return true;
end $$;

revoke all on function public.customer_segment_preview(uuid,jsonb),public.customer_segments_overview(uuid),
  public.customer_broadcast_list(uuid,uuid),public.create_customer_segment(uuid,text,jsonb),
  public.delete_customer_segment(uuid,uuid),public.unsubscribe_marketing_contact(uuid,uuid) from public,anon,service_role;
grant execute on function public.customer_segment_preview(uuid,jsonb),public.customer_segments_overview(uuid),
  public.customer_broadcast_list(uuid,uuid),public.create_customer_segment(uuid,text,jsonb),
  public.delete_customer_segment(uuid,uuid),public.unsubscribe_marketing_contact(uuid,uuid) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.table_name,c.column_name,case when c.column_name='created_by' then 'personal' else 'internal' end,'unverified',true
from information_schema.columns c
where c.table_schema='public' and c.table_name='customer_segments'
on conflict do nothing;
