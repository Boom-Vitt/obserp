-- Immutable CRM consent evidence. The existing privacy store remains the
-- current marketing projection used by customer segments.
create table public.consent_purposes (
  org_id uuid not null references public.organizations(id),
  id uuid not null default gen_random_uuid(),
  key text not null check(key ~ '^[a-z][a-z0-9_.-]{0,79}$'),
  name text not null check(length(btrim(name)) between 1 and 120),
  primary key(org_id,id), unique(org_id,key)
);
create table public.consent_notice_versions (
  org_id uuid not null,
  id uuid not null default gen_random_uuid(),
  purpose_id uuid not null,
  version integer not null check(version>0),
  notice_text text not null check(length(btrim(notice_text)) between 1 and 10000),
  created_at timestamptz not null default clock_timestamp(),
  created_by uuid not null,
  primary key(org_id,id), unique(org_id,purpose_id,version),
  unique(org_id,purpose_id,id),
  foreign key(org_id,purpose_id) references public.consent_purposes(org_id,id)
);
create table public.consent_events (
  org_id uuid not null,
  id uuid not null default gen_random_uuid(),
  sequence bigint generated always as identity,
  -- Opaque IDs survive contact erasure/deletion; no personal details are copied.
  contact_id uuid not null,
  purpose_id uuid not null,
  notice_version_id uuid not null,
  event text not null check(event in ('granted','withdrawn')),
  channel text not null check(channel in ('lead_form','manual','import')),
  given_by text check(given_by in ('subject','guardian')),
  evidence_ref text check(length(btrim(evidence_ref)) between 1 and 500),
  actor_id uuid,
  occurred_at timestamptz not null default clock_timestamp(),
  primary key(org_id,id),
  check(event<>'granted' or given_by is not null),
  foreign key(org_id,purpose_id,notice_version_id) references public.consent_notice_versions(org_id,purpose_id,id)
);
create index consent_events_subject on public.consent_events(org_id,contact_id,purpose_id,sequence desc);
create index consent_events_notice on public.consent_events(org_id,purpose_id,notice_version_id);

create function private.consent_immutable() returns trigger language plpgsql set search_path='' as $$
begin raise exception 'Consent evidence is append-only' using errcode='42501'; end $$;
revoke all on function private.consent_immutable() from public,anon,authenticated,service_role;

do $$ declare t text; begin
  foreach t in array array['consent_purposes','consent_notice_versions','consent_events'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select on public.%I to authenticated',t);
    execute format('create policy tenant_read on public.%I for select to authenticated using(private.customer_segments_access(org_id))',t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',t);
    execute format('create trigger consent_immutable before update or delete on public.%I for each row execute function private.consent_immutable()',t);
  end loop;
end $$;
insert into private.guardrail_table_rules values
  ('public','consent_purposes','shared','{}','{}','CRM permission required; command-only writes'),
  ('public','consent_notice_versions','shared','{}','{}','CRM permission required; immutable notice evidence'),
  ('public','consent_events','shared','{}','{}','CRM permission required; immutable subject evidence');

alter table public.lead_forms add column consent_purpose_id uuid,
  add foreign key(org_id,consent_purpose_id) references public.consent_purposes(org_id,id);
create index lead_forms_consent_purpose on public.lead_forms(org_id,consent_purpose_id);

create function public.publish_consent_notice(p_org uuid,p_key text,p_name text,p_notice text) returns uuid
language plpgsql security definer set search_path='' as $$
declare purpose uuid; result uuid;
begin
  if not private.customer_segments_access(p_org) or not private.is_org_staff(p_org) then
    raise exception 'Consent settings access required' using errcode='42501';
  end if;
  if p_key is null or p_key !~ '^[a-z][a-z0-9_.-]{0,79}$'
    or coalesce(length(btrim(p_name)),0) not between 1 and 120
    or coalesce(length(btrim(p_notice)),0) not between 1 and 10000 then
    raise exception 'Invalid consent notice' using errcode='22023';
  end if;
  perform 1 from public.organizations where id=p_org for update;
  insert into public.consent_purposes(org_id,key,name) values(p_org,p_key,btrim(p_name)) on conflict(org_id,key) do nothing;
  select id into purpose from public.consent_purposes where org_id=p_org and key=p_key;
  insert into public.consent_notice_versions(org_id,purpose_id,version,notice_text,created_by)
    select p_org,purpose,coalesce(max(version),0)+1,btrim(p_notice),auth.uid()
    from public.consent_notice_versions where org_id=p_org and purpose_id=purpose returning id into result;
  return result;
end $$;

create function private.append_consent(p_org uuid,p_contact uuid,p_version uuid,p_event text,p_channel text,p_given_by text,p_evidence text,p_actor uuid)
returns uuid language plpgsql set search_path='' as $$
declare notice public.consent_notice_versions; consent_purpose public.consent_purposes; latest public.consent_events; result uuid;
begin
  perform 1 from public.organizations where id=p_org for update;
  if not exists(select 1 from public.contacts where org_id=p_org and id=p_contact and anonymised_at is null) then
    raise exception 'Contact not found' using errcode='P0002';
  end if;
  select * into notice from public.consent_notice_versions where org_id=p_org and id=p_version;
  if not found then raise exception 'Notice not found' using errcode='22023'; end if;
  select * into consent_purpose from public.consent_purposes where org_id=p_org and id=notice.purpose_id;
  select * into latest from public.consent_events where org_id=p_org and contact_id=p_contact and purpose_id=consent_purpose.id order by sequence desc limit 1;
  if p_event='withdrawn' then
    if latest.event is distinct from 'granted' then return null; end if;
    p_version:=latest.notice_version_id;
  end if;
  insert into public.consent_events(org_id,contact_id,purpose_id,notice_version_id,event,channel,given_by,evidence_ref,actor_id)
    values(p_org,p_contact,consent_purpose.id,p_version,p_event,p_channel,case when p_event='granted' then p_given_by end,nullif(btrim(p_evidence),''),p_actor) returning id into result;
  if consent_purpose.key='marketing' then
    insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref)
      values(p_org,p_contact,'marketing',p_event='granted',true,p_version::text)
      on conflict(org_id,subject_id,purpose) do update set granted=excluded.granted,explicit=excluded.explicit,
        notice_ref=excluded.notice_ref,changed_at=clock_timestamp();
  end if;
  return result;
end $$;
revoke all on function private.append_consent(uuid,uuid,uuid,text,text,text,text,uuid) from public,anon,authenticated,service_role;

create function public.record_contact_consent(p_org uuid,p_contact uuid,p_version uuid,p_event text,p_channel text default 'manual',p_given_by text default 'subject',p_evidence text default null)
returns uuid language plpgsql security definer set search_path='' as $$
begin
  if not private.customer_segments_access(p_org) then raise exception 'CRM access required' using errcode='42501'; end if;
  if p_event='granted' and not private.is_org_staff(p_org) then raise exception 'Consent capture requires owner or admin' using errcode='42501'; end if;
  if p_event is null or p_event not in ('granted','withdrawn') or p_channel is null or p_channel not in ('manual','import')
    or p_given_by is null or p_given_by not in ('subject','guardian')
    or length(p_evidence)>500 or (p_event='granted' and coalesce(length(btrim(p_evidence)),0)=0) then
    raise exception 'Invalid consent evidence' using errcode='22023';
  end if;
  return private.append_consent(p_org,p_contact,p_version,p_event,p_channel,p_given_by,p_evidence,auth.uid());
end $$;

-- Existing unsubscribe and erasure commands also become withdrawal events.
-- A legacy API cannot re-grant a withdrawn consent without versioned evidence.
create function private.sync_crm_consent_projection() returns trigger
language plpgsql security definer set search_path='' as $$
declare latest public.consent_events;
begin
  if new.purpose<>'marketing' then return new; end if;
  select e.* into latest from public.consent_events e join public.consent_purposes p on p.org_id=e.org_id and p.id=e.purpose_id
    where e.org_id=new.org_id and e.contact_id=new.subject_id and p.key='marketing' order by e.sequence desc limit 1;
  if new.granted and latest.event is distinct from 'granted' and exists(
    select 1 from public.consent_purposes where org_id=new.org_id and key='marketing'
  ) then raise exception 'Versioned consent evidence required' using errcode='22023'; end if;
  if latest.id is null then return new; end if;
  if not new.granted and latest.event='granted' then
    insert into public.consent_events(org_id,contact_id,purpose_id,notice_version_id,event,channel,evidence_ref,actor_id)
      values(new.org_id,new.subject_id,latest.purpose_id,latest.notice_version_id,'withdrawn','manual','existing privacy withdrawal',auth.uid());
  end if;
  return new;
end $$;
revoke all on function private.sync_crm_consent_projection() from public,anon,authenticated,service_role;
create trigger sync_crm_consent_projection before insert or update on public.privacy_consents
  for each row execute function private.sync_crm_consent_projection();

create function private.withdraw_erased_contact_consents() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.anonymised_at is not null and old.anonymised_at is null then
    insert into public.consent_events(org_id,contact_id,purpose_id,notice_version_id,event,channel,evidence_ref,actor_id)
      select org_id,contact_id,purpose_id,notice_version_id,'withdrawn','manual','contact erasure',auth.uid()
      from (select distinct on (purpose_id) e.* from public.consent_events e
        where e.org_id=new.org_id and e.contact_id=new.id order by purpose_id,sequence desc) latest
      where latest.event='granted';
  end if;
  return new;
end $$;
revoke all on function private.withdraw_erased_contact_consents() from public,anon,authenticated,service_role;
create trigger withdraw_erased_contact_consents after update of anonymised_at on public.contacts
  for each row execute function private.withdraw_erased_contact_consents();

create function public.consent_history(p_org uuid,p_contact uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare result jsonb;
begin
  if not private.customer_segments_access(p_org) then raise exception 'CRM access required' using errcode='42501'; end if;
  if not exists(select 1 from public.contacts where org_id=p_org and id=p_contact) then raise exception 'Contact not found' using errcode='P0002'; end if;
  select coalesce(jsonb_agg(to_jsonb(h) order by h.sequence),'[]') into result from (
    select e.*,p.key as purpose_key,p.name as purpose_name,v.version,v.notice_text
    from public.consent_events e join public.consent_purposes p on p.org_id=e.org_id and p.id=e.purpose_id
      join public.consent_notice_versions v on v.org_id=e.org_id and v.id=e.notice_version_id
    where e.org_id=p_org and e.contact_id=p_contact
  ) h;
  return result;
end $$;

create function public.consent_contacts(p_org uuid,p_purpose uuid) returns table(contact_id uuid,client_id uuid)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.customer_segments_access(p_org) then raise exception 'CRM access required' using errcode='42501'; end if;
  return query select c.id,c.client_id from public.contacts c join lateral (
    select e.event from public.consent_events e where e.org_id=p_org and e.contact_id=c.id and e.purpose_id=p_purpose order by sequence desc limit 1
  ) latest on latest.event='granted' where c.org_id=p_org and c.anonymised_at is null;
end $$;

revoke all on function public.publish_consent_notice(uuid,text,text,text),public.record_contact_consent(uuid,uuid,uuid,text,text,text,text),
  public.consent_history(uuid,uuid),public.consent_contacts(uuid,uuid) from public,anon,service_role;
grant execute on function public.publish_consent_notice(uuid,text,text,text),public.record_contact_consent(uuid,uuid,uuid,text,text,text,text),
  public.consent_history(uuid,uuid),public.consent_contacts(uuid,uuid) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select table_name,column_name,case when column_name in ('contact_id','actor_id','given_by','evidence_ref','created_by') then 'personal' else 'internal' end,'unverified',true
from information_schema.columns where table_schema='public' and table_name in ('consent_purposes','consent_notice_versions','consent_events')
on conflict do nothing;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values('lead_forms','consent_purpose_id','internal','metadata',false);

drop function public.submit_lead_form(text,text,text,text,text,text,text,text);
create function public.submit_lead_form(p_token text,p_ip_hash text,p_name text,p_company text,p_email text,p_phone text,p_message text,p_website text,p_consent_version uuid default null,p_consent_given_by text default 'subject')
returns text language plpgsql security definer set search_path='' as $$
declare
  form public.lead_forms;
  customer uuid;
  subject uuid;
  submission uuid;
  opportunity uuid;
  opportunity_owner uuid;
  attached boolean;
  recent_count integer;
  ip_count integer;
  contact_email text := lower(btrim(p_email));
begin
  if p_token is null or p_token !~ '^[A-Za-z0-9_-]{43}$' then return 'unavailable'; end if;
  -- Match the lock order of consent commands before taking the form lock.
  perform 1 from public.organizations where id=(select org_id from public.lead_forms where token=p_token) for update;
  select * into form from public.lead_forms where token=p_token for update;
  if not found or not form.enabled or form.default_owner is null then return 'unavailable'; end if;
  if p_website is distinct from '' or p_ip_hash is null or p_ip_hash !~ '^[a-f0-9]{64}$'
    or p_name is null or length(btrim(p_name)) not between 1 and 120
    or p_company is null or length(p_company)>200
    or contact_email is null or length(contact_email)>254 or contact_email !~ '^[^[:space:]@]+@[^[:space:]@]+\.[^[:space:]@]+$'
    or p_phone is null or length(p_phone)>50
    or p_message is null or length(btrim(p_message)) not between 1 and 4000 then return 'invalid'; end if;
  if p_consent_given_by is null or p_consent_given_by not in ('subject','guardian') then return 'invalid'; end if;
  if p_consent_version is not null and not exists(
    select 1 from public.consent_notice_versions v where v.org_id=form.org_id and v.purpose_id=form.consent_purpose_id and v.id=p_consent_version
  ) then return 'invalid'; end if;
  select count(*),count(*) filter(where ip_hash=p_ip_hash) into recent_count,ip_count
    from public.lead_submissions where form_id=form.id and created_at>now()-interval '10 minutes';
  if recent_count>=50 or ip_count>=5 then return 'rate_limited'; end if;

  -- Serialize email reuse across different forms in the same workspace.
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(form.org_id::text||':'||contact_email,0));
  select id,client_id into subject,customer from public.contacts
    where org_id=form.org_id and lower(btrim(contacts.email))=contact_email order by created_at,id limit 1;
  if customer is null then
    insert into public.clients(org_id,name,source,owner)
      values(form.org_id,coalesce(nullif(btrim(p_company),''),btrim(p_name)),'Web form',form.default_owner) returning id into customer;
    insert into public.contacts(org_id,client_id,name,email,phone)
      values(form.org_id,customer,btrim(p_name),contact_email,nullif(btrim(p_phone),'')) returning id into subject;
  else
    select id,owner into opportunity,opportunity_owner from public.deals
      where org_id=form.org_id and client_id=customer and stage not in ('won','lost')
      order by created_at desc,id desc limit 1 for update;
  end if;
  attached := opportunity is not null;
  if not attached then
    insert into public.deals(org_id,client_id,title,stage,source,owner)
      values(form.org_id,customer,'Web form: '||btrim(p_name),'lead','Web form',form.default_owner) returning id into opportunity;
  else
    -- A deal owner who has left the workspace can't be assigned; the form's owner follows up instead.
    insert into public.activities(org_id,record_type,record_id,type,due_date,body,owner)
      values(form.org_id,'deal',opportunity,'follow_up',(now() at time zone 'Asia/Bangkok')::date,
        'Reply to the new web form enquiry from '||btrim(p_name),
        coalesce((select user_id from public.memberships where org_id=form.org_id and user_id=opportunity_owner),form.default_owner));
  end if;
  insert into public.record_notes(org_id,record_type,record_id,author,body)
    values(form.org_id,'deal',opportunity,form.default_owner,
      'Web form submission'||E'\nName: '||btrim(p_name)||E'\nCompany: '||btrim(p_company)||E'\nEmail: '||contact_email||E'\nPhone: '||btrim(p_phone)||E'\n\n'||btrim(p_message));
  insert into public.lead_submissions(org_id,form_id,client_id,deal_id,ip_hash)
    values(form.org_id,form.id,customer,opportunity,p_ip_hash) returning id into submission;
  if p_consent_version is not null then
    perform private.append_consent(form.org_id,subject,p_consent_version,'granted','lead_form',p_consent_given_by,submission::text,null);
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(form.org_id,null,'deal',opportunity,'web_form_submitted',
      case when attached then 'Web form enquiry added to open deal' else 'Lead captured from web form' end,
      jsonb_build_object('formId',form.id,'attached',attached));
  return 'success';
end;
$$;

revoke all on function public.submit_lead_form(text,text,text,text,text,text,text,text,uuid,text) from public,anon,authenticated;
grant execute on function public.submit_lead_form(text,text,text,text,text,text,text,text,uuid,text) to service_role;
grant select on public.consent_purposes,public.consent_notice_versions to service_role;

create or replace function private.personal_data_export(p_org uuid, p_client uuid, p_contacts uuid[]) returns jsonb
language sql stable set search_path='' as $$
  with deal_set as (select id from public.deals where org_id=p_org and client_id=p_client),
  identity_set as (
    select i.id, i.display_name, i.email, i.phone from public.inbox_identities i
    join public.inbox_threads t on t.org_id=i.org_id and t.id=i.thread_id
    where i.org_id=p_org and t.contact_id=any(p_contacts))
  select jsonb_build_object(
    'exportedAt', now(),
    'consentHistory', coalesce((select jsonb_agg(to_jsonb(h) order by h.sequence) from (
      select e.*,p.key as purpose_key,p.name as purpose_name,v.version,v.notice_text
      from public.consent_events e join public.consent_purposes p on p.org_id=e.org_id and p.id=e.purpose_id
        join public.consent_notice_versions v on v.org_id=e.org_id and v.id=e.notice_version_id
      where e.org_id=p_org and e.contact_id=any(p_contacts)
    ) h),'[]'::jsonb),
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

-- This migration now runs after the workspace-wide SSO policy sweep (20261122150000), so its tables need that policy here.
do $$ declare t text; begin
  foreach t in array array['consent_purposes','consent_notice_versions','consent_events'] loop
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id))',t);
  end loop;
end $$;
