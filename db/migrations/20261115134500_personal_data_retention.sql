-- Personal data retention and erasure for CRM records (#245).
-- Supports an operator's retention and rights-request procedures. It is not a
-- legal determination. Accounting documents and the customer details printed on
-- them are kept. Backups and files exported earlier are not changed.

alter table public.clients add column anonymised_at timestamptz;
alter table public.contacts add column anonymised_at timestamptz;

-- Only the erasure functions set the marker. A session cannot set or clear it.
create function private.guard_anonymised_at() returns trigger
language plpgsql set search_path='' as $$
begin
  if current_user in ('authenticated','anon') and (
    (tg_op='INSERT' and new.anonymised_at is not null)
    or (tg_op='UPDATE' and new.anonymised_at is distinct from old.anonymised_at)) then
    raise exception 'The erasure marker is set by the erasure command' using errcode='42501';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_anonymised_at() from public, anon, authenticated, service_role;
create trigger guard_anonymised_at before insert or update on public.clients for each row execute function private.guard_anonymised_at();
create trigger guard_anonymised_at before insert or update on public.contacts for each row execute function private.guard_anonymised_at();

create table public.personal_data_retention (
  org_id uuid not null references public.organizations(id) on delete cascade,
  category text not null check(category in ('leads','lead_submissions','contacts','channel_messages')),
  retain_days integer not null check(retain_days between 1 and 36500),
  updated_by uuid references auth.users(id) on delete set null,
  updated_at timestamptz not null default now(),
  primary key(org_id,category)
);
create index personal_data_retention_updated_by_idx on public.personal_data_retention(updated_by);
alter table public.personal_data_retention enable row level security;
alter table public.personal_data_retention force row level security;
revoke all on public.personal_data_retention from public, anon, authenticated, service_role;
grant select on public.personal_data_retention to authenticated;
-- Owners and admins read the settings. Writes go through set_personal_data_retention.
create policy personal_data_retention_read on public.personal_data_retention for select to authenticated
  using(private.is_org_staff(org_id));

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('clients','anonymised_at','internal','metadata',false),
  ('contacts','anonymised_at','internal','metadata',false),
  ('personal_data_retention','org_id','internal','metadata',false),
  ('personal_data_retention','category','internal','metadata',false),
  ('personal_data_retention','retain_days','internal','metadata',false),
  ('personal_data_retention','updated_by','personal','unverified',true),
  ('personal_data_retention','updated_at','internal','metadata',false);

-- The audit entity starts with 'privacy_', so the existing restrictive policy
-- privacy_audit_trusted stops a session from forging these rows. The row holds
-- the actor, the time and counts. It never holds an erased value.
create function private.personal_data_audit(p_org uuid, p_action text, p_id uuid, p_meta jsonb) returns void
language plpgsql security definer set search_path='' as $$
begin
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,auth.uid(),'privacy_personal_data',p_id,p_action,'Personal data '||p_action,coalesce(p_meta,'{}'::jsonb));
end;
$$;
revoke all on function private.personal_data_audit(uuid,text,uuid,jsonb) from public, anon, authenticated, service_role;

-- Any sales or payment document counts. This is deliberately broad: when in
-- doubt the customer details stay, and the operator decides.
create function private.client_has_accounting_records(p_org uuid, p_client uuid) returns boolean
language sql stable set search_path='' as $$
  select exists(select 1 from public.invoices where org_id=p_org and client_id=p_client)
    or exists(select 1 from public.quotes where org_id=p_org and client_id=p_client)
    or exists(select 1 from public.subscriptions where org_id=p_org and client_id=p_client)
    or exists(select 1 from public.payments where org_id=p_org and client_id=p_client)
    or exists(select 1 from public.payment_claims where org_id=p_org and client_id=p_client);
$$;
revoke all on function private.client_has_accounting_records(uuid,uuid) from public, anon, authenticated, service_role;

-- Returns the number of records changed or removed. A second call returns 0.
create function private.anonymise_contact(p_org uuid, p_contact uuid) returns integer
language plpgsql set search_path='' as $$
declare changed integer:=0; n integer; threads uuid[];
begin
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
  update public.inbox_threads set title='Erased person' where org_id=p_org and id=any(threads) and title<>'Erased person';
  get diagnostics n=row_count; changed:=changed+n;
  delete from public.telesale_queue where org_id=p_org and contact_id=p_contact and not done;
  get diagnostics n=row_count; changed:=changed+n;
  return changed;
end;
$$;
revoke all on function private.anonymise_contact(uuid,uuid) from public, anon, authenticated, service_role;

create function private.anonymise_client(p_org uuid, p_client uuid) returns jsonb
language plpgsql set search_path='' as $$
declare changed integer:=0; n integer; item uuid; keep boolean; deal_ids uuid[];
begin
  perform 1 from public.clients where org_id=p_org and id=p_client for update;
  if not found then raise exception 'Record unavailable' using errcode='P0002'; end if;
  keep:=private.client_has_accounting_records(p_org,p_client);
  for item in select id from public.contacts where org_id=p_org and client_id=p_client order by id loop
    changed:=changed+private.anonymise_contact(p_org,item);
  end loop;
  select coalesce(array_agg(id),'{}') into deal_ids from public.deals where org_id=p_org and client_id=p_client;
  update public.deals set title='Erased lead', notes=null
    where org_id=p_org and id=any(deal_ids) and (title<>'Erased lead' or notes is not null);
  get diagnostics n=row_count; changed:=changed+n;
  delete from public.record_notes where org_id=p_org
    and ((record_type='client' and record_id=p_client) or (record_type='deal' and record_id=any(deal_ids)));
  get diagnostics n=row_count; changed:=changed+n;
  update public.activities set body=null where org_id=p_org and body is not null
    and (client_id=p_client or deal_id=any(deal_ids)
      or (record_type='client' and record_id=p_client) or (record_type='deal' and record_id=any(deal_ids)));
  get diagnostics n=row_count; changed:=changed+n;
  delete from public.lead_submissions where org_id=p_org and client_id=p_client;
  get diagnostics n=row_count; changed:=changed+n;
  -- Name, tax ID, address and branch appear on tax documents, so they stay when documents exist.
  update public.clients set notes=null, portal_enabled=false, portal_token=null, anonymised_at=coalesce(anonymised_at,now()),
      name=case when keep then name else 'Erased person' end,
      billing_address=case when keep then billing_address end,
      tax_id=case when keep then tax_id end,
      branch_label=case when keep then branch_label end
    where org_id=p_org and id=p_client and (anonymised_at is null or notes is not null
      or portal_enabled or portal_token is not null or (not keep and (name<>'Erased person'
        or billing_address is not null or tax_id is not null or branch_label is not null)));
  get diagnostics n=row_count; changed:=changed+n;
  return jsonb_build_object('records',changed,'keptAccountingRecords',keep);
end;
$$;
revoke all on function private.anonymise_client(uuid,uuid) from public, anon, authenticated, service_role;

create function private.personal_data_cutoff(p_org uuid, p_category text) returns timestamptz
language sql stable set search_path='' as $$
  select now()-make_interval(days=>retain_days) from public.personal_data_retention where org_id=p_org and category=p_category;
$$;
revoke all on function private.personal_data_cutoff(uuid,text) from public, anon, authenticated, service_role;

-- One pass over the four categories. A dry run selects the same records and
-- changes nothing, so its counts are what a real run would process next.
-- Categories without a setting are skipped and report 0.
create function private.apply_personal_data_retention(p_org uuid, p_dry_run boolean, p_limit integer) returns jsonb
language plpgsql set search_path='' as $$
declare cutoff timestamptz; ids uuid[]; item uuid;
  leads integer:=0; submissions integer:=0; people integer:=0; messages integer:=0;
begin
  -- Submissions and messages go first. Erasing a lead or contact also removes theirs,
  -- and this order keeps a dry run's counts equal to the real run's.
  cutoff:=private.personal_data_cutoff(p_org,'lead_submissions');
  if cutoff is not null then
    select coalesce(array_agg(s.id),'{}') into ids from (
      select id from public.lead_submissions where org_id=p_org and created_at<cutoff order by created_at,id limit p_limit) s;
    submissions:=cardinality(ids);
    if not p_dry_run then delete from public.lead_submissions where org_id=p_org and id=any(ids); end if;
  end if;

  cutoff:=private.personal_data_cutoff(p_org,'channel_messages');
  if cutoff is not null then
    select coalesce(array_agg(s.id),'{}') into ids from (
      select id from public.inbox_messages where org_id=p_org and happened_at<cutoff and body<>'' order by happened_at,id limit p_limit) s;
    messages:=cardinality(ids);
    if not p_dry_run then update public.inbox_messages set body='' where org_id=p_org and id=any(ids); end if;
  end if;

  -- A lead is a customer record whose deals never left the lead or lost stage.
  cutoff:=private.personal_data_cutoff(p_org,'leads');
  if cutoff is not null then
    select coalesce(array_agg(s.id),'{}') into ids from (
      select c.id from public.clients c
      where c.org_id=p_org and c.anonymised_at is null and c.updated_at<cutoff
        and exists(select 1 from public.deals d where d.org_id=p_org and d.client_id=c.id)
        and not exists(select 1 from public.deals d where d.org_id=p_org and d.client_id=c.id
          and (d.stage not in ('lead','lost') or d.updated_at>=cutoff))
        and not exists(select 1 from public.contacts k where k.org_id=p_org and k.client_id=c.id and k.updated_at>=cutoff)
        and not private.client_has_accounting_records(p_org,c.id)
      order by c.updated_at,c.id limit p_limit) s;
    leads:=cardinality(ids);
    if not p_dry_run then
      foreach item in array ids loop perform private.anonymise_client(p_org,item); end loop;
    end if;
  end if;

  -- Contacts of a customer record with no deal and no accounting document.
  cutoff:=private.personal_data_cutoff(p_org,'contacts');
  if cutoff is not null then
    select coalesce(array_agg(s.id),'{}') into ids from (
      select k.id from public.contacts k join public.clients c on c.org_id=k.org_id and c.id=k.client_id
      where k.org_id=p_org and k.anonymised_at is null and k.updated_at<cutoff and c.updated_at<cutoff
        and not exists(select 1 from public.deals d where d.org_id=p_org and d.client_id=c.id)
        and not private.client_has_accounting_records(p_org,c.id)
      order by k.updated_at,k.id limit p_limit) s;
    people:=cardinality(ids);
    if not p_dry_run then
      foreach item in array ids loop perform private.anonymise_contact(p_org,item); end loop;
    end if;
  end if;

  if not p_dry_run and leads+submissions+people+messages>0 then
    perform private.personal_data_audit(p_org,'retention_purged',null,jsonb_build_object(
      'leads',leads,'lead_submissions',submissions,'contacts',people,'channel_messages',messages));
  end if;
  return jsonb_build_object('dryRun',p_dry_run,'leads',leads,'lead_submissions',submissions,'contacts',people,'channel_messages',messages);
end;
$$;
revoke all on function private.apply_personal_data_retention(uuid,boolean,integer) from public, anon, authenticated, service_role;

create function private.personal_data_export(p_org uuid, p_client uuid, p_contacts uuid[]) returns jsonb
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
    'invoices', coalesce((select jsonb_agg(to_jsonb(x) order by x.issue_date,x.id) from (
      select id,number,status,issue_date,amount_satang from public.invoices where org_id=p_org and client_id=p_client) x),'[]'::jsonb));
$$;
revoke all on function private.personal_data_export(uuid,uuid,uuid[]) from public, anon, authenticated, service_role;

create function public.set_personal_data_retention(p_org uuid, p_category text, p_days integer) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data settings denied' using errcode='42501'; end if;
  if p_category is null or p_category not in ('leads','lead_submissions','contacts','channel_messages')
    or (p_days is not null and p_days not between 1 and 36500) then
    raise exception 'Invalid retention setting' using errcode='22023';
  end if;
  if p_days is null then
    delete from public.personal_data_retention where org_id=p_org and category=p_category;
  else
    insert into public.personal_data_retention(org_id,category,retain_days,updated_by) values(p_org,p_category,p_days,auth.uid())
      on conflict(org_id,category) do update set retain_days=excluded.retain_days, updated_by=excluded.updated_by, updated_at=now();
  end if;
  perform private.personal_data_audit(p_org,'retention_updated',null,jsonb_build_object('category',p_category,'days',p_days));
end;
$$;
revoke all on function public.set_personal_data_retention(uuid,text,integer) from public, anon, service_role;
grant execute on function public.set_personal_data_retention(uuid,text,integer) to authenticated;

create function public.run_personal_data_retention(p_org uuid, p_dry_run boolean default true) returns jsonb
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data retention denied' using errcode='42501'; end if;
  return private.apply_personal_data_retention(p_org,coalesce(p_dry_run,true),500);
end;
$$;
revoke all on function public.run_personal_data_retention(uuid,boolean) from public, anon, service_role;
grant execute on function public.run_personal_data_retention(uuid,boolean) to authenticated;

-- p_kind 'client' erases the customer record and everyone under it.
-- p_kind 'contact' erases one person and their channel conversations.
create function public.erase_person(p_org uuid, p_kind text, p_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare result jsonb; parent uuid;
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data erasure denied' using errcode='42501'; end if;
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

create function public.export_person(p_org uuid, p_kind text, p_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare result jsonb; parent uuid; people uuid[];
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data export denied' using errcode='42501'; end if;
  if p_id is null or p_kind is null or p_kind not in ('client','contact') then
    raise exception 'Invalid export request' using errcode='22023';
  end if;
  if p_kind='client' then
    perform 1 from public.clients where org_id=p_org and id=p_id;
    if not found then raise exception 'Record unavailable' using errcode='P0002'; end if;
    select coalesce(array_agg(id),'{}') into people from public.contacts where org_id=p_org and client_id=p_id;
    result:=private.personal_data_export(p_org,p_id,people);
  else
    select client_id into parent from public.contacts where org_id=p_org and id=p_id;
    if not found then raise exception 'Record unavailable' using errcode='P0002'; end if;
    -- One contact: their own details and conversations, without the rest of the customer record.
    result:=private.personal_data_export(p_org,null,array[p_id]);
  end if;
  perform private.personal_data_audit(p_org,'exported',p_id,jsonb_build_object('kind',p_kind,
    'contacts',jsonb_array_length(result->'contacts'),'messages',jsonb_array_length(result->'channelMessages')));
  return result;
end;
$$;
revoke all on function public.export_person(uuid,text,uuid) from public, anon, service_role;
grant execute on function public.export_person(uuid,text,uuid) to authenticated;

-- Scheduled entry point for the existing cron path. The service role only.
create function public.purge_personal_data(p_limit integer default 200, p_dry_run boolean default false) returns jsonb
language plpgsql security definer set search_path='' as $$
declare workspace uuid; pass jsonb; total jsonb:='{"leads":0,"lead_submissions":0,"contacts":0,"channel_messages":0}'::jsonb; category text;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Scheduled personal data access denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid personal data batch' using errcode='22023'; end if;
  -- ponytail: every configured workspace in one call. Add a cursor if this ever times out.
  for workspace in select distinct org_id from public.personal_data_retention order by org_id loop
    pass:=private.apply_personal_data_retention(workspace,coalesce(p_dry_run,false),p_limit);
    foreach category in array array['leads','lead_submissions','contacts','channel_messages'] loop
      total:=jsonb_set(total,array[category],to_jsonb((total->>category)::integer+(pass->>category)::integer));
    end loop;
  end loop;
  return total||jsonb_build_object('dryRun',coalesce(p_dry_run,false));
end;
$$;
revoke all on function public.purge_personal_data(integer,boolean) from public, anon, authenticated;
grant execute on function public.purge_personal_data(integer,boolean) to service_role;
