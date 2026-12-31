-- #349: the versioned CRM consent capture (#253, 20261126140000_crm_consent.sql) projects every
-- purpose, not only marketing, into the shared consent records (`privacy_consents`, purpose = the
-- CRM purpose key, subject = the contact). The shared consent view (ROPA consent counts, vault
-- consent checks) therefore shows CRM consent, and a withdrawal in either place reaches the other.

-- As in 20261126140000_crm_consent.sql; the projection covers every purpose.
create or replace function private.append_consent(p_org uuid,p_contact uuid,p_version uuid,p_event text,p_channel text,p_given_by text,p_evidence text,p_actor uuid)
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
  insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref)
    values(p_org,p_contact,consent_purpose.key,p_event='granted',true,p_version::text)
    on conflict(org_id,subject_id,purpose) do update set granted=excluded.granted,explicit=excluded.explicit,
      notice_ref=excluded.notice_ref,changed_at=clock_timestamp();
  return result;
end $$;

-- As in 20261126140000_crm_consent.sql, for every CRM purpose. Marketing keeps its rule for any
-- subject; another purpose applies to CRM contacts, so other modules' subjects keep their own flows.
create or replace function private.sync_crm_consent_projection() returns trigger
language plpgsql security definer set search_path='' as $$
declare latest public.consent_events; crm_purpose uuid;
begin
  select id into crm_purpose from public.consent_purposes where org_id=new.org_id and key=new.purpose;
  if crm_purpose is null then return new; end if;
  if new.purpose<>'marketing' and not exists(select 1 from public.contacts where org_id=new.org_id and id=new.subject_id) then return new; end if;
  select e.* into latest from public.consent_events e
    where e.org_id=new.org_id and e.contact_id=new.subject_id and e.purpose_id=crm_purpose order by e.sequence desc limit 1;
  if new.granted and latest.event is distinct from 'granted' then raise exception 'Versioned consent evidence required' using errcode='22023'; end if;
  if latest.id is null then return new; end if;
  if not new.granted and latest.event='granted' then
    insert into public.consent_events(org_id,contact_id,purpose_id,notice_version_id,event,channel,evidence_ref,actor_id)
      values(new.org_id,new.subject_id,latest.purpose_id,latest.notice_version_id,'withdrawn','manual','existing privacy withdrawal',auth.uid());
  end if;
  return new;
end $$;

-- As in 20261126140000_crm_consent.sql; the shared records of other purposes follow the erasure.
-- Erasure commands already withdraw marketing themselves.
create or replace function private.withdraw_erased_contact_consents() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.anonymised_at is not null and old.anonymised_at is null then
    insert into public.consent_events(org_id,contact_id,purpose_id,notice_version_id,event,channel,evidence_ref,actor_id)
      select org_id,contact_id,purpose_id,notice_version_id,'withdrawn','manual','contact erasure',auth.uid()
      from (select distinct on (purpose_id) e.* from public.consent_events e
        where e.org_id=new.org_id and e.contact_id=new.id order by purpose_id,sequence desc) latest
      where latest.event='granted';
    update public.privacy_consents c set granted=false,changed_at=now()
      where c.org_id=new.org_id and c.subject_id=new.id and c.granted and c.purpose<>'marketing'
        and exists(select 1 from public.consent_purposes p where p.org_id=c.org_id and p.key=c.purpose);
  end if;
  return new;
end $$;

-- Existing evidence of other purposes: the latest event becomes the shared record unless that
-- record changed later; a later shared withdrawal becomes a CRM withdrawal event.
insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref,changed_at)
  select distinct on (e.org_id,e.contact_id,e.purpose_id) e.org_id,e.contact_id,p.key,e.event='granted',true,e.notice_version_id::text,e.occurred_at
  from public.consent_events e join public.consent_purposes p on p.org_id=e.org_id and p.id=e.purpose_id
  where p.key<>'marketing'
  order by e.org_id,e.contact_id,e.purpose_id,e.sequence desc
  on conflict(org_id,subject_id,purpose) do update set granted=excluded.granted,explicit=excluded.explicit,
    notice_ref=excluded.notice_ref,changed_at=excluded.changed_at
  where privacy_consents.changed_at<excluded.changed_at;
insert into public.consent_events(org_id,contact_id,purpose_id,notice_version_id,event,channel,evidence_ref)
  select latest.org_id,latest.contact_id,latest.purpose_id,latest.notice_version_id,'withdrawn','manual','existing privacy withdrawal'
  from (select distinct on (e.org_id,e.contact_id,e.purpose_id) e.* from public.consent_events e
    order by e.org_id,e.contact_id,e.purpose_id,e.sequence desc) latest
  join public.consent_purposes p on p.org_id=latest.org_id and p.id=latest.purpose_id
  join public.privacy_consents c on c.org_id=latest.org_id and c.subject_id=latest.contact_id and c.purpose=p.key
  where p.key<>'marketing' and latest.event='granted' and not c.granted and c.changed_at>latest.occurred_at;
