create or replace function private.anonymise_contact(p_org uuid, p_contact uuid) returns integer
language plpgsql set search_path='' as $$
declare changed integer:=0; n integer; threads uuid[];
begin
  perform 1 from public.organizations where id=p_org for update;
  update public.contacts set name='Erased person', email=null, phone=null, role=null, anonymised_at=coalesce(anonymised_at,now())
    where org_id=p_org and id=p_contact and (anonymised_at is null or name<>'Erased person'
      or email is not null or phone is not null or role is not null);
  get diagnostics n=row_count;
  changed:=n;
  select coalesce(array_agg(id),'{}') into threads from public.inbox_threads where org_id=p_org and contact_id=p_contact;
  update public.inbox_messages m set body='' from public.inbox_identities i
    where m.org_id=p_org and i.org_id=p_org and i.id=m.identity_id and i.thread_id=any(threads) and m.body<>'';
  get diagnostics n=row_count; changed:=changed+n;
  -- The channel user and conversation keys identify the person, so they go too.
  -- A later message from the same person starts a new, unlinked conversation.
  update public.inbox_identities set display_name='', email=null, phone=null,
      user_id='erased:'||id::text, conversation_id='erased:'||id::text
    where org_id=p_org and thread_id=any(threads) and (display_name is distinct from ''
      or email is not null or phone is not null or user_id is distinct from 'erased:'||id::text
      or conversation_id is distinct from 'erased:'||id::text);
  get diagnostics n=row_count; changed:=changed+n;
  delete from public.inbox_notes where org_id=p_org and thread_id=any(threads);
  get diagnostics n=row_count; changed:=changed+n;
  update public.inbox_threads set title='Erased person', order_reference=null
    where org_id=p_org and id=any(threads) and (title<>'Erased person' or order_reference is not null);
  get diagnostics n=row_count; changed:=changed+n;
  -- Scheduled erasure has no session actor for the interactive unsubscribe command.
  update public.privacy_consents set granted=false,changed_at=now()
    where org_id=p_org and subject_id=p_contact and purpose='marketing' and granted;
  get diagnostics n=row_count; changed:=changed+n;
  if n>0 then
    perform private.personal_data_audit(p_org,'marketing_withdrawn',p_contact,'{"purpose":"marketing","granted":false}'::jsonb);
  end if;
  delete from public.telesale_queue where org_id=p_org and contact_id=p_contact and not done;
  get diagnostics n=row_count; changed:=changed+n;
  return changed;
end;
$$;
revoke all on function private.anonymise_contact(uuid,uuid) from public, anon, authenticated, service_role;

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
      select id,name,email,phone,role,lead_status,do_not_call,created_at,anonymised_at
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

create or replace function public.erase_person(p_org uuid, p_kind text, p_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare result jsonb; parent uuid;
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data erasure denied' using errcode='42501'; end if;
  perform 1 from public.organizations where id=p_org for update;
  if p_id is null or p_kind is null or p_kind not in ('client','contact') then
    raise exception 'Invalid erasure request' using errcode='22023';
  end if;
  if p_kind='client' then
    result:=private.anonymise_client(p_org,p_id);
  else
    select client_id into parent from public.contacts where org_id=p_org and id=p_id for update;
    if not found then raise exception 'Record unavailable' using errcode='P0002'; end if;
    result:=jsonb_build_object('records',private.anonymise_contact(p_org,p_id),
      'keptAccountingRecords',private.client_has_accounting_records(p_org,parent));
  end if;
  perform private.personal_data_audit(p_org,'erased',p_id,result||jsonb_build_object('kind',p_kind));
  return result;
end;
$$;
revoke all on function public.erase_person(uuid,text,uuid) from public, anon, service_role;
grant execute on function public.erase_person(uuid,text,uuid) to authenticated;

create or replace function private.crm_person_erase(p_org uuid,p_subject jsonb,p_records jsonb) returns jsonb
language plpgsql set search_path='' as $$
declare result jsonb:='[]'; changed integer:=0; item uuid; erased jsonb; kept boolean:=false;
begin
  for item in select (value->>'id')::uuid from jsonb_array_elements(p_records->'contacts') order by 1 loop
    begin
      erased:=public.erase_person(p_org,'contact',item);
      changed:=changed+(erased->>'records')::integer;
      kept:=kept or (erased->'keptAccountingRecords')::boolean;
    exception when no_data_found then null; -- deleted by someone else since the search
    end;
  end loop;
  -- The telesale guard reads this flag; the contact action leaves it unchanged.
  update public.contacts set do_not_call=true
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'contacts'));
  result:=result||jsonb_build_array(jsonb_build_object('module','contacts','action','anonymised',
    'count',jsonb_array_length(p_records->'contacts'),'records',changed,'keptAccountingRecords',kept));
  update public.deals set notes=private.dsr_redact(notes,p_subject),title=private.dsr_redact(title,p_subject)
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'deals'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','deals','action','anonymised','count',changed));
  update public.activities set body=private.dsr_redact(body,p_subject) where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'activities'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','activities','action','anonymised','count',changed));
  delete from public.lead_submissions where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'lead_submissions'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','lead_submissions','action','erased','count',changed));
  update public.inbox_messages set body=private.dsr_redact(body,p_subject)
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_messages'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','inbox_messages','action','anonymised','count',changed));
  update public.inbox_notes set body=private.dsr_redact(body,p_subject)
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_notes'));
  update public.inbox_threads set title=private.dsr_redact(title,p_subject),tags='{}',
    order_reference=case when private.dsr_mentions(order_reference,p_subject) then null else order_reference end
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_threads'));
  update public.inbox_identities set display_name='Erased subject',email=null,phone=null
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_identities'))
      and private.dsr_identifier_matches(email,phone,display_name,p_subject);
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','inbox_identities','action','anonymised','count',changed));
  result:=result||jsonb_build_array(jsonb_build_object('module','clients','action','kept','count',jsonb_array_length(p_records->'clients'),'reason','Shared customer and financial records require review; linked contacts were anonymised.'));
  return result;
end $$;

revoke all on function private.crm_person_erase(uuid,jsonb,jsonb) from public,anon,authenticated,service_role,bbn_inbox_worker;

create or replace function public.inbox_suggest_contacts(p_org uuid,p_thread uuid)
returns table(id uuid,name text,email text,phone text,client_id uuid) language plpgsql stable security definer set search_path='' as $$
begin
  if not private.inbox_access(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  if not ('clients:access'=any(public.my_permissions(p_org))) then return; end if;
  return query select distinct c.id,c.name,c.email,c.phone,c.client_id from public.contacts c
    join public.inbox_identities i on i.org_id=c.org_id and i.thread_id=p_thread
    where c.org_id=p_org and ((nullif(btrim(i.email),'') is not null and lower(btrim(c.email))=lower(btrim(i.email)))
      or (length(private.inbox_phone(i.phone))>=8 and private.inbox_phone(c.phone)=private.inbox_phone(i.phone))) order by c.name,c.id limit 20;
end $$;
create or replace function public.inbox_suggest_threads(p_org uuid,p_thread uuid)
returns table(id uuid,title text) language plpgsql stable security definer set search_path='' as $$
begin
  if not private.inbox_access(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  return query select distinct other.id,other.title from public.inbox_threads source
    join public.inbox_threads other on other.org_id=source.org_id and other.id<>source.id
    where source.org_id=p_org and source.id=p_thread and (
      source.contact_id is not null and source.contact_id=other.contact_id or exists(
        select 1 from public.inbox_identities a join public.inbox_identities b on a.org_id=b.org_id
        where a.org_id=p_org and a.thread_id=source.id and b.thread_id=other.id and (
          nullif(btrim(a.email),'') is not null and lower(btrim(a.email))=lower(btrim(b.email))
          or length(private.inbox_phone(a.phone))>=8 and private.inbox_phone(a.phone)=private.inbox_phone(b.phone)))) order by other.title,other.id limit 20;
end $$;
revoke all on function public.inbox_suggest_contacts(uuid,uuid),public.inbox_suggest_threads(uuid,uuid) from public,anon,service_role;
grant execute on function public.inbox_suggest_contacts(uuid,uuid),public.inbox_suggest_threads(uuid,uuid) to authenticated;
