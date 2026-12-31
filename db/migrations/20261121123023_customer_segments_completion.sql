-- Continue the existing segment and consent commands, without a parallel matcher.
create function private.valid_customer_contact_tags(p_tags text[]) returns boolean
language sql immutable set search_path='' as $$
  select p_tags is not null and cardinality(p_tags)<=20 and coalesce(array_ndims(p_tags),1)=1
    and not exists(select 1 from unnest(p_tags) t where t is null or length(btrim(t)) not between 1 and 50);
$$;
revoke all on function private.valid_customer_contact_tags(text[]) from public,anon;
grant execute on function private.valid_customer_contact_tags(text[]) to authenticated,service_role;
alter table public.contacts add column tags text[] not null default '{}' check(private.valid_customer_contact_tags(tags));

create or replace function private.customer_segments_access(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select coalesce(private.session_assurance_allowed() and private.is_org_member(p_org)
    and 'clients:access'=any(public.my_permissions(p_org)),false);
$$;

create or replace function private.customer_segment_contacts(p_org uuid,p_criteria jsonb)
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
  where c.org_id=p_org and c.anonymised_at is null
    and (cardinality(f.tags)=0 or exists(select 1 from unnest(c.tags) tag where lower(btrim(tag))=any(f.tags)) or exists(select 1 from public.inbox_threads t cross join unnest(t.tags) tag
      where t.org_id=p_org and t.contact_id=c.id and lower(btrim(tag))=any(f.tags)))
    and (f.min_paid_invoices is null or coalesce(paid.invoices,0)>=f.min_paid_invoices)
    and (f.min_paid_satang is null or coalesce(paid.satang,0)>=f.min_paid_satang)
    and (f.purchased_days is null or paid.last_issue>=current_date-f.purchased_days)
    and (f.active_days is null or touched.last_at>=now()-make_interval(days=>f.active_days))
    and (f.inactive_days is null or touched.last_at is null or touched.last_at<now()-make_interval(days=>f.inactive_days));
$$;
revoke all on function private.customer_segment_contacts(uuid,jsonb) from public,anon,authenticated,service_role;


create or replace function public.customer_segments_overview(p_org uuid) returns jsonb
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
      select distinct lower(btrim(raw)) as tag from (
        select unnest(t.tags) raw from public.inbox_threads t where t.org_id=p_org and t.contact_id is not null
        union all select unnest(c.tags) from public.contacts c where c.org_id=p_org and c.anonymised_at is null
      ) tags where btrim(raw)<>'' order by 1 limit 200) known),'[]')
  ) into result;
  return result;
end $$;

create function public.update_customer_segment(p_org uuid,p_segment uuid,p_name text,p_criteria jsonb) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  if coalesce(length(btrim(p_name)),0) not between 1 and 80 then raise exception 'Invalid name' using errcode='22023'; end if;
  update public.customer_segments set name=btrim(p_name),criteria=private.customer_segment_criteria(p_criteria)
    where org_id=p_org and id=p_segment;
  if not found then raise exception 'Segment not found' using errcode='P0002'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org,auth.uid(),'customer_segment',p_segment,'updated','Updated customer segment');
end $$;

create function public.set_customer_contact_tags(p_org uuid,p_contact uuid,p_tags text[]) returns void
language plpgsql security definer set search_path='' as $$
declare criteria jsonb;
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  criteria:=private.customer_segment_criteria(jsonb_build_object('tags',to_jsonb(p_tags)));
  update public.contacts set tags=array(select jsonb_array_elements_text(criteria->'tags'))
    where org_id=p_org and id=p_contact and anonymised_at is null;
  if not found then raise exception 'Contact not found' using errcode='P0002'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org,auth.uid(),'contact',p_contact,'updated','Updated contact tags');
end $$;

create function public.record_customer_marketing_consent(p_org uuid,p_contact uuid,p_granted boolean,p_explicit boolean,p_notice_ref text) returns jsonb
language plpgsql security definer set search_path='' as $$
begin
  if not private.customer_segments_access(p_org) or not private.is_org_staff(p_org) then
    raise exception 'Privacy access required' using errcode='42501';
  end if;
  perform 1 from public.organizations where id=p_org for update;
  if not exists(select 1 from public.contacts where org_id=p_org and id=p_contact and anonymised_at is null) then
    raise exception 'Contact not found' using errcode='P0002';
  end if;
  return public.privacy_command(p_org,'consent',jsonb_build_object('subjectId',p_contact,'purpose','marketing',
    'granted',p_granted,'explicit',p_explicit,'noticeRef',p_notice_ref));
end $$;

create table public.customer_broadcasts (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  segment_id uuid not null,
  subject text not null check(length(btrim(subject)) between 1 and 200 and subject !~ '[\r\n]'),
  body text not null check(length(btrim(body)) between 1 and 10000),
  lang text not null check(lang in ('th','en')),
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  last_claim_at timestamptz,
  foreign key(org_id,segment_id) references public.customer_segments(org_id,id) on delete cascade,
  unique(org_id,id)
);
create index customer_broadcasts_segment_idx on public.customer_broadcasts(org_id,segment_id);
create index customer_broadcasts_creator_idx on public.customer_broadcasts(created_by);
create index customer_broadcasts_throttle_idx on public.customer_broadcasts(org_id,last_claim_at desc);

create table public.customer_broadcast_deliveries (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  campaign_id uuid not null,
  contact_id uuid not null,
  status text not null default 'pending' check(status in ('pending','sending','sent','failed','skipped')),
  recipient_email text,
  prepared_at timestamptz,
  foreign key(org_id,campaign_id) references public.customer_broadcasts(org_id,id) on delete cascade,
  foreign key(org_id,contact_id) references public.contacts(org_id,id) on delete cascade,
  unique(campaign_id,contact_id)
);
create index customer_broadcast_deliveries_contact_idx on public.customer_broadcast_deliveries(org_id,contact_id);
create index customer_broadcast_deliveries_queue_idx on public.customer_broadcast_deliveries(org_id,campaign_id,status,id);

alter table public.customer_broadcasts enable row level security;
alter table public.customer_broadcasts force row level security;
alter table public.customer_broadcast_deliveries enable row level security;
alter table public.customer_broadcast_deliveries force row level security;
revoke all on public.customer_broadcasts,public.customer_broadcast_deliveries from public,anon,authenticated,service_role;
insert into private.guardrail_table_rules values
  ('public','customer_broadcasts','server_only','{}','{}','Broadcast content is read and written only through Clients commands'),
  ('public','customer_broadcast_deliveries','server_only','{}','{}','Recipient claims require current consent and Clients access');
create policy guardrail_session on public.customer_broadcasts as restrictive for all to authenticated
 using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
create policy guardrail_session on public.customer_broadcast_deliveries as restrictive for all to authenticated
 using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));

create function public.customer_broadcast_status(p_org uuid,p_campaign uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  if not exists(select 1 from public.customer_broadcasts where org_id=p_org and id=p_campaign and created_by=auth.uid()) then
    raise exception 'Broadcast not found' using errcode='P0002';
  end if;
  return (select jsonb_build_object('pending',count(*) filter(where status='pending'),'sending',count(*) filter(where status='sending'),
    'sent',count(*) filter(where status='sent'),'failed',count(*) filter(where status='failed'),'skipped',count(*) filter(where status='skipped'))
    from public.customer_broadcast_deliveries where org_id=p_org and campaign_id=p_campaign);
end $$;

create function public.customer_broadcast_list(p_org uuid,p_segment uuid,p_offset integer,p_limit integer) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare segment public.customer_segments; result jsonb;
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  if p_offset is null or p_limit is null or p_offset<0 or p_limit not between 1 and 500 then
    raise exception 'Invalid page' using errcode='22023';
  end if;
  select * into segment from public.customer_segments where org_id=p_org and id=p_segment;
  if not found then raise exception 'Segment not found' using errcode='P0002'; end if;
  with m as materialized(select * from private.customer_segment_contacts(p_org,segment.criteria))
  select jsonb_build_object('id',segment.id,'name',segment.name,'criteria',segment.criteria,'offset',p_offset,'limit',p_limit,
    'matched',(select count(*) from m),'consented',(select count(*) from m where consented),
    'contacts',coalesce((select jsonb_agg(entry order by label,id) from (
      select c.id,lower(c.name) label,jsonb_build_object('id',c.id,'name',c.name,'email',c.email,'phone',c.phone,'clientId',cl.id,'clientName',cl.name) entry
      from m join public.contacts c on c.org_id=p_org and c.id=m.contact_id
      join public.clients cl on cl.org_id=p_org and cl.id=c.client_id
      where m.consented order by lower(c.name),c.id offset p_offset limit p_limit) listed),'[]'),
    'broadcasts',coalesce((select jsonb_agg(jsonb_build_object('id',b.id,'subject',b.subject)||public.customer_broadcast_status(p_org,b.id) order by b.created_at desc,b.id)
      from (select * from public.customer_broadcasts where org_id=p_org and segment_id=p_segment and created_by=auth.uid()
        order by created_at desc,id limit 20) b),'[]')) into result;
  return result;
end $$;

create or replace function public.customer_broadcast_list(p_org uuid,p_segment uuid) returns jsonb
language sql stable security definer set search_path='' as $$
  select public.customer_broadcast_list(p_org,p_segment,0,100);
$$;

create function public.export_customer_broadcast_list(p_org uuid,p_segment uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare criteria jsonb; result jsonb; total bigint;
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  perform 1 from public.organizations where id=p_org for update;
  select s.criteria into criteria from public.customer_segments s where s.org_id=p_org and s.id=p_segment;
  if not found then raise exception 'Segment not found' using errcode='P0002'; end if;
  select count(*) into total from private.customer_segment_contacts(p_org,criteria) where consented;
  if total>100000 then raise exception 'Export limit exceeded' using errcode='22023'; end if;
  select coalesce(jsonb_agg(jsonb_build_object('id',c.id,'name',c.name,'email',c.email,'phone',c.phone,'clientId',cl.id,'clientName',cl.name) order by lower(c.name),c.id),'[]')
    into result from private.customer_segment_contacts(p_org,criteria) m
    join public.contacts c on c.org_id=p_org and c.id=m.contact_id
    join public.clients cl on cl.org_id=p_org and cl.id=c.client_id where m.consented;
  perform public.record_data_access(p_org,'export','contact','{}'::text[],array['name','email','phone'],null,total::integer);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,auth.uid(),'customer_segment',p_segment,'exported','Exported consent-filtered broadcast list',jsonb_build_object('records',total));
  return result;
end $$;

create function public.create_customer_broadcast(p_org uuid,p_segment uuid,p_subject text,p_body text,p_lang text) returns uuid
language plpgsql security definer set search_path='' as $$
declare criteria jsonb; campaign uuid;
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  if coalesce(length(btrim(p_subject)),0) not between 1 and 200 or p_subject ~ '[\r\n]'
    or coalesce(length(btrim(p_body)),0) not between 1 and 10000 or p_lang is null or p_lang not in ('th','en') then
    raise exception 'Invalid broadcast' using errcode='22023';
  end if;
  perform 1 from public.organizations where id=p_org for update;
  select s.criteria into criteria from public.customer_segments s where s.org_id=p_org and s.id=p_segment;
  if not found then raise exception 'Segment not found' using errcode='P0002'; end if;
  if (select count(*) from private.customer_segment_contacts(p_org,criteria) where consented)>100000 then
    raise exception 'Broadcast limit exceeded' using errcode='22023';
  end if;
  insert into public.customer_broadcasts(org_id,segment_id,subject,body,lang,created_by)
    values(p_org,p_segment,btrim(p_subject),btrim(p_body),p_lang,auth.uid()) returning id into campaign;
  insert into public.customer_broadcast_deliveries(org_id,campaign_id,contact_id)
    select p_org,campaign,m.contact_id from private.customer_segment_contacts(p_org,criteria) m
    join public.contacts c on c.org_id=p_org and c.id=m.contact_id where m.consented and nullif(btrim(c.email),'') is not null;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org,auth.uid(),'customer_broadcast',campaign,'created','Created email broadcast draft');
  return campaign;
end $$;

create function public.claim_customer_broadcast(p_org uuid,p_campaign uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare campaign public.customer_broadcasts; delivery public.customer_broadcast_deliveries; person public.contacts;
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  perform 1 from public.organizations where id=p_org for update;
  select * into campaign from public.customer_broadcasts where org_id=p_org and id=p_campaign and created_by=auth.uid();
  if not found then raise exception 'Broadcast not found' using errcode='P0002'; end if;
  if exists(select 1 from public.customer_broadcasts where org_id=p_org and last_claim_at>clock_timestamp()-interval '1 second') then return null; end if;
  update public.customer_broadcast_deliveries d set status='skipped',recipient_email=null
    where d.org_id=p_org and d.campaign_id=p_campaign and d.status='pending' and not exists(
      select 1 from private.customer_segment_contacts(p_org,(select criteria from public.customer_segments where org_id=p_org and id=campaign.segment_id)) m
      join public.contacts c on c.org_id=p_org and c.id=m.contact_id
      where m.contact_id=d.contact_id and m.consented and nullif(btrim(c.email),'') is not null);
  select * into delivery from public.customer_broadcast_deliveries where org_id=p_org and campaign_id=p_campaign and status='pending'
    order by id limit 1 for update;
  if not found then return null; end if;
  select * into person from public.contacts where org_id=p_org and id=delivery.contact_id;
  update public.customer_broadcast_deliveries set status='sending',recipient_email=person.email where id=delivery.id;
  update public.customer_broadcasts set last_claim_at=clock_timestamp() where id=p_campaign;
  return jsonb_build_object('deliveryId',delivery.id,'contactId',person.id,'name',person.name,'email',person.email,
    'subject',campaign.subject,'body',campaign.body,'lang',campaign.lang);
end $$;

create function public.prepare_customer_broadcast(p_org uuid,p_delivery uuid,p_payload jsonb) returns jsonb
language plpgsql security definer set search_path='' as $$
declare delivery public.customer_broadcast_deliveries; campaign public.customer_broadcasts;
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  perform 1 from public.organizations where id=p_org for update;
  select * into delivery from public.customer_broadcast_deliveries where org_id=p_org and id=p_delivery for update;
  select * into campaign from public.customer_broadcasts where org_id=p_org and id=delivery.campaign_id and created_by=auth.uid();
  if campaign.id is null then raise exception 'Broadcast not found' using errcode='P0002'; end if;
  if delivery.status<>'sending' or delivery.prepared_at is not null then return null; end if;
  if not exists(select 1 from private.customer_segment_contacts(p_org,(select criteria from public.customer_segments where org_id=p_org and id=campaign.segment_id)) m
    join public.contacts c on c.org_id=p_org and c.id=m.contact_id where m.contact_id=delivery.contact_id and m.consented
      and c.email=delivery.recipient_email) then
    update public.customer_broadcast_deliveries set status='skipped',recipient_email=null where id=p_delivery;
    return null;
  end if;
  if p_payload is null or jsonb_typeof(p_payload)<>'object' or p_payload->>'subject' is distinct from campaign.subject
    or coalesce(length(p_payload->>'html'),0) not between 1 and 100000 then raise exception 'Invalid email' using errcode='22023'; end if;
  update public.customer_broadcast_deliveries set prepared_at=clock_timestamp() where id=p_delivery;
  return jsonb_build_object('to',delivery.recipient_email,'subject',campaign.subject,'html',p_payload->>'html');
end $$;

create function public.finish_customer_broadcast(p_org uuid,p_delivery uuid,p_success boolean) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  update public.customer_broadcast_deliveries d set status=case when p_success then 'sent' else 'failed' end,recipient_email=null
    where d.org_id=p_org and d.id=p_delivery and d.status='sending'
    and (not p_success or d.prepared_at is not null)
    and exists(select 1 from public.customer_broadcasts b where b.org_id=p_org and b.id=d.campaign_id and b.created_by=auth.uid());
  if not found then raise exception 'Delivery not found' using errcode='P0002'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org,auth.uid(),'customer_broadcast_delivery',p_delivery,case when p_success then 'sent' else 'failed' end,'Recorded broadcast delivery result');
end $$;

create function public.unsubscribe_marketing_public(p_org uuid,p_contact uuid) returns boolean
language plpgsql security definer set search_path='' as $$
declare event_id uuid;
begin
  perform 1 from public.organizations where id=p_org for update;
  if not exists(select 1 from public.contacts where org_id=p_org and id=p_contact) then return false; end if;
  update public.privacy_consents set granted=false,changed_at=now()
    where org_id=p_org and subject_id=p_contact and purpose='marketing' and granted returning id into event_id;
  if event_id is not null then
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(p_org,null,'privacy_consent',event_id,'consent','Marketing consent withdrawn through public link',
        jsonb_build_object('purpose','marketing','granted',false,'source','public_marketing_unsubscribe'));
  end if;
  return true;
end $$;
revoke all on function public.unsubscribe_marketing_public(uuid,uuid) from public,anon,authenticated;
grant execute on function public.unsubscribe_marketing_public(uuid,uuid) to service_role;

create function private.clear_erased_marketing() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.anonymised_at is not null then
    new.tags:='{}';
    update public.customer_broadcast_deliveries set recipient_email=null,
      status=case when status in ('pending','sending') then 'skipped' else status end
      where org_id=new.org_id and contact_id=new.id;
  end if;
  return new;
end $$;
revoke all on function private.clear_erased_marketing() from public,anon,authenticated,service_role;
create trigger clear_erased_marketing before update on public.contacts for each row
  when(new.anonymised_at is not null) execute function private.clear_erased_marketing();

revoke all on function public.update_customer_segment(uuid,uuid,text,jsonb),public.set_customer_contact_tags(uuid,uuid,text[]),
  public.record_customer_marketing_consent(uuid,uuid,boolean,boolean,text),public.customer_broadcast_list(uuid,uuid,integer,integer),
  public.export_customer_broadcast_list(uuid,uuid),public.customer_broadcast_status(uuid,uuid),
  public.create_customer_broadcast(uuid,uuid,text,text,text),public.claim_customer_broadcast(uuid,uuid),
  public.prepare_customer_broadcast(uuid,uuid,jsonb),public.finish_customer_broadcast(uuid,uuid,boolean) from public,anon,service_role;
grant execute on function public.update_customer_segment(uuid,uuid,text,jsonb),public.set_customer_contact_tags(uuid,uuid,text[]),
  public.record_customer_marketing_consent(uuid,uuid,boolean,boolean,text),public.customer_broadcast_list(uuid,uuid,integer,integer),
  public.export_customer_broadcast_list(uuid,uuid),public.customer_broadcast_status(uuid,uuid),
  public.create_customer_broadcast(uuid,uuid,text,text,text),public.claim_customer_broadcast(uuid,uuid),
  public.prepare_customer_broadcast(uuid,uuid,jsonb),public.finish_customer_broadcast(uuid,uuid,boolean) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.table_name,c.column_name,case when c.column_name in ('contact_id','recipient_email','created_by','tags') then 'personal' else 'internal' end,'unverified',true
from information_schema.columns c where c.table_schema='public' and (c.table_name in ('customer_broadcasts','customer_broadcast_deliveries')
  or (c.table_name='contacts' and c.column_name='tags')) on conflict do nothing;


create or replace function private.personal_data_export(p_org uuid, p_client uuid, p_contacts uuid[]) returns jsonb
language sql stable set search_path='' as $$
  with deal_set as (select id from public.deals where org_id=p_org and client_id=p_client),
  identity_set as (
    select i.id, i.display_name, i.email, i.phone from public.inbox_identities i
    join public.inbox_threads t on t.org_id=i.org_id and t.id=i.thread_id
    where i.org_id=p_org and t.contact_id=any(p_contacts))
  select jsonb_build_object(
    'exportedAt', now(),
    'client', (select to_jsonb(x) from (select id,name,industry,source,notes,billing_address,tax_id,branch_label,created_at,anonymised_at
      from public.clients where org_id=p_org and id=p_client) x),
    'contacts', coalesce((select jsonb_agg(to_jsonb(x) order by x.created_at,x.id) from (
      select id,name,email,phone,role,tags,lead_status,do_not_call,created_at,anonymised_at
      from public.contacts where org_id=p_org and id=any(p_contacts)) x),'[]'::jsonb),
    'deals', coalesce((select jsonb_agg(to_jsonb(x) order by x.created_at,x.id) from (
      select id,title,stage,value_satang,source,notes,created_at from public.deals where org_id=p_org and client_id=p_client) x),'[]'::jsonb),
    'activities', coalesce((select jsonb_agg(to_jsonb(x) order by x.created_at,x.id) from (
      select id,type,due_date,done,body,created_at from public.activities where org_id=p_org
        and (client_id=p_client or deal_id in (select id from deal_set)
          or (record_type='client' and record_id=p_client) or (record_type='deal' and record_id in (select id from deal_set)))) x),'[]'::jsonb),
    'notes', coalesce((select jsonb_agg(to_jsonb(x) order by x.created_at,x.id) from (
      select id,record_type,body,created_at from public.record_notes where org_id=p_org
        and ((record_type='client' and record_id=p_client) or (record_type='deal' and record_id in (select id from deal_set)))) x),'[]'::jsonb),
    'channelIdentities', coalesce((select jsonb_agg(to_jsonb(x) order by x.id) from identity_set x),'[]'::jsonb),
    -- ponytail: newest 5,000 messages only. Page the export if a person ever has more.
    'channelMessages', coalesce((select jsonb_agg(to_jsonb(x) order by x.happened_at,x.id) from (
      select m.id,m.direction,m.kind,m.body,m.happened_at from public.inbox_messages m
      where m.org_id=p_org and m.identity_id in (select id from identity_set) order by m.happened_at desc,m.id desc limit 5000) x),'[]'::jsonb),
    'channelOrderReferences', coalesce((select jsonb_agg(to_jsonb(x) order by x.created_at,x.id) from (
      select id,order_reference,created_at from public.inbox_threads where org_id=p_org
        and contact_id=any(p_contacts) and order_reference is not null) x),'[]'::jsonb),
    'invoices', coalesce((select jsonb_agg(to_jsonb(x) order by x.issue_date,x.id) from (
      select id,number,status,issue_date,amount_satang from public.invoices where org_id=p_org and client_id=p_client) x),'[]'::jsonb));
$$;
revoke all on function private.personal_data_export(uuid,uuid,uuid[]) from public, anon, authenticated, service_role;
