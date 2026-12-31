-- Zaapi CRM foundation. Apply through a human administrator; no live migration
-- is performed by the assistant. Secrets use column grants, not encryption at rest.
create table public.crm_tags (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  name text not null check(name=btrim(name) and length(name) between 1 and 80),
  color text,
  zaapi_label_id text,
  created_at timestamptz not null default now(),
  unique(org_id,id)
);
create unique index crm_tags_org_name_key on public.crm_tags(org_id,lower(name));

create table public.crm_tag_links (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  tag_id uuid not null,
  client_id uuid,
  contact_id uuid,
  check(num_nonnulls(client_id,contact_id)=1),
  foreign key(org_id,tag_id) references public.crm_tags(org_id,id) on delete cascade,
  foreign key(org_id,client_id) references public.clients(org_id,id) on delete cascade,
  foreign key(org_id,contact_id) references public.contacts(org_id,id) on delete cascade
);
create unique index crm_tag_links_client_key on public.crm_tag_links(org_id,tag_id,client_id) where client_id is not null;
create unique index crm_tag_links_contact_key on public.crm_tag_links(org_id,tag_id,contact_id) where contact_id is not null;

create table public.zaapi_connections (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null unique references public.organizations(id) on delete cascade,
  api_key text not null check(length(btrim(api_key)) between 1 and 4096),
  webhook_secret text check(webhook_secret is null or length(btrim(webhook_secret)) between 1 and 4096),
  key_last4 text not null,
  webhook_secret_last4 text,
  store_id text,
  status text not null default 'connected' check(status in ('connected','disconnected','error')),
  last_checked_at timestamptz,
  last_error text,
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);

create table public.zaapi_conversation_links (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  conversation_id text not null check(length(btrim(conversation_id))>0),
  contact_id text,
  account_id text,
  channel text,
  display_name text,
  client_id uuid,
  deal_id uuid,
  last_message_at timestamptz,
  last_message_text text,
  unique(org_id,conversation_id),
  foreign key(org_id,client_id) references public.clients(org_id,id) on delete set null (client_id),
  foreign key(org_id,deal_id) references public.deals(org_id,id) on delete set null (deal_id),
  foreign key(org_id,deal_id,client_id) references public.deals(org_id,id,client_id) on delete set null (deal_id)
);

create table public.zaapi_webhook_events (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  webhook_id text not null check(length(webhook_id)>0),
  event_type text not null check(event_type in (
    'message.received','message.sent','ticket.opened','ticket.reopened','ticket.closed',
    'ticket.assigned','ticket.unassigned','ticket.ticket_field_updated',
    'contact.contact_field_updated','ai.escalated'
  )),
  event_happened_at timestamptz,
  attempt_number integer not null check(attempt_number>0),
  payload jsonb not null,
  received_at timestamptz not null default now(),
  processed_at timestamptz,
  error text,
  unique(org_id,webhook_id)
);

do $$
declare t text; writer text;
begin
  foreach t in array array['crm_tags','crm_tag_links','zaapi_connections','zaapi_conversation_links','zaapi_webhook_events'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated',t);
    execute format('grant all on public.%I to service_role',t);
    execute format('create policy tenant_read on public.%I for select to authenticated using(private.is_org_member(org_id))',t);
    writer := case when t in ('crm_tags','crm_tag_links') then 'is_org_member' else 'is_org_staff' end;
    execute format('create policy tenant_insert on public.%I for insert to authenticated with check(private.%s(org_id))',t,writer);
    execute format('create policy tenant_update on public.%I for update to authenticated using(private.%s(org_id)) with check(private.%s(org_id))',t,writer,writer);
    execute format('create policy tenant_delete on public.%I for delete to authenticated using(private.%s(org_id))',t,writer);
    execute format('create trigger guard_tenant_identity before update on public.%I for each row execute function private.guard_tenant_identity()',t);
  end loop;
end;
$$;
grant select,insert,update,delete on public.crm_tags,public.crm_tag_links,public.zaapi_conversation_links to authenticated;
grant select on public.zaapi_webhook_events to authenticated;
grant select(id,org_id,key_last4,webhook_secret_last4,store_id,status,last_checked_at,last_error,created_by,created_at,updated_at)
  on public.zaapi_connections to authenticated;
create trigger set_updated_at before update on public.zaapi_connections for each row execute function public.set_updated_at();

create function public.save_zaapi_connection(p_org_id uuid,p_api_key text,p_webhook_secret text default null)
returns uuid language plpgsql security definer set search_path='' as $$
declare result uuid;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Owner or admin required' using errcode='42501'; end if;
  if p_api_key is null or length(btrim(p_api_key)) not between 1 and 4096
    or (p_webhook_secret is not null and length(btrim(p_webhook_secret)) not between 1 and 4096) then
    raise exception 'Invalid Zaapi credentials' using errcode='22023';
  end if;
  insert into public.zaapi_connections(org_id,api_key,webhook_secret,key_last4,webhook_secret_last4,created_by,last_checked_at)
    values(p_org_id,btrim(p_api_key),p_webhook_secret,right(btrim(p_api_key),4),right(p_webhook_secret,4),auth.uid(),now())
    on conflict(org_id) do update set
      api_key=excluded.api_key,key_last4=excluded.key_last4,
      webhook_secret=coalesce(excluded.webhook_secret,zaapi_connections.webhook_secret),
      webhook_secret_last4=coalesce(excluded.webhook_secret_last4,zaapi_connections.webhook_secret_last4),
      status='connected',last_checked_at=now(),last_error=null
    returning id into result;
  return result;
end;
$$;

create function public.disconnect_zaapi(p_org_id uuid)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Owner or admin required' using errcode='42501'; end if;
  delete from public.zaapi_connections where org_id=p_org_id;
end;
$$;

create function public.link_zaapi_conversation(p_org_id uuid,p_conversation_id text,p_client_id uuid default null,p_deal_id uuid default null)
returns void language plpgsql security definer set search_path='' as $$
declare deal_client uuid; target_client uuid := p_client_id;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Owner or admin required' using errcode='42501'; end if;
  if p_conversation_id is null or length(btrim(p_conversation_id))=0 or (p_client_id is null and p_deal_id is null) then
    raise exception 'Conversation and client or deal required' using errcode='22023';
  end if;
  if p_deal_id is not null then
    select client_id into deal_client from public.deals where org_id=p_org_id and id=p_deal_id;
    if not found then raise exception 'Deal not found in workspace' using errcode='23503'; end if;
    if p_client_id is not null and p_client_id<>deal_client then raise exception 'Deal and client must match' using errcode='23514'; end if;
    target_client := deal_client;
  end if;
  insert into public.zaapi_conversation_links(org_id,conversation_id,client_id,deal_id)
    values(p_org_id,p_conversation_id,target_client,p_deal_id)
    on conflict(org_id,conversation_id) do update set client_id=excluded.client_id,deal_id=excluded.deal_id;
end;
$$;

-- Receipt, projection, and activity share a transaction. A raised error rolls
-- everything back, so the provider's retry can process the same webhookId.
create function public.accept_zaapi_event(p_org_id uuid,p_event jsonb,p_message jsonb,p_activity_body text)
returns text language plpgsql security definer set search_path='' as $$
declare receipt_id uuid; link public.zaapi_conversation_links; message_time timestamptz;
begin
  if coalesce(auth.role(),'')<>'service_role' then raise exception 'Webhook service required' using errcode='42501'; end if;
  insert into public.zaapi_webhook_events(org_id,webhook_id,event_type,event_happened_at,attempt_number,payload)
    values(p_org_id,p_event->>'webhookId',p_event->>'eventType',(p_event->>'eventHappenedAt')::timestamptz,(p_event->>'attemptNumber')::integer,p_event)
    on conflict(org_id,webhook_id) do nothing returning id into receipt_id;
  if receipt_id is null then return 'duplicate'; end if;
  if p_event->>'eventType' in ('message.received','message.sent') and p_message is not null and p_message<>'null'::jsonb then
    message_time := (p_message->>'last_message_at')::timestamptz;
    insert into public.zaapi_conversation_links(org_id,conversation_id,contact_id,account_id,channel,last_message_at,last_message_text)
      values(p_org_id,p_message->>'conversation_id',p_message->>'contact_id',p_message->>'account_id',p_message->>'channel',message_time,p_message->>'last_message_text')
      on conflict(org_id,conversation_id) do update set
        contact_id=coalesce(excluded.contact_id,zaapi_conversation_links.contact_id),
        account_id=coalesce(excluded.account_id,zaapi_conversation_links.account_id),
        channel=coalesce(excluded.channel,zaapi_conversation_links.channel),
        last_message_at=case when zaapi_conversation_links.last_message_at is null or excluded.last_message_at>=zaapi_conversation_links.last_message_at
          then coalesce(excluded.last_message_at,zaapi_conversation_links.last_message_at) else zaapi_conversation_links.last_message_at end,
        last_message_text=case when zaapi_conversation_links.last_message_at is null or excluded.last_message_at>=zaapi_conversation_links.last_message_at
          then excluded.last_message_text else zaapi_conversation_links.last_message_text end
      returning * into link;
    if p_activity_body is not null and (link.client_id is not null or link.deal_id is not null) then
      insert into public.activities(org_id,client_id,deal_id,record_type,record_id,type,body,owner,done)
        values(p_org_id,link.client_id,link.deal_id,
          case when link.deal_id is not null then 'deal'::public.record_type else 'client'::public.record_type end,
          coalesce(link.deal_id,link.client_id),'note',p_activity_body,null,true);
    end if;
  end if;
  update public.zaapi_webhook_events set processed_at=now(),error=null where org_id=p_org_id and id=receipt_id;
  return 'processed';
end;
$$;

revoke all on function public.save_zaapi_connection(uuid,text,text),public.disconnect_zaapi(uuid),public.link_zaapi_conversation(uuid,text,uuid,uuid),public.accept_zaapi_event(uuid,jsonb,jsonb,text) from public,anon,authenticated;
grant execute on function public.save_zaapi_connection(uuid,text,text),public.disconnect_zaapi(uuid),public.link_zaapi_conversation(uuid,text,uuid,uuid) to authenticated,service_role;
grant execute on function public.accept_zaapi_event(uuid,jsonb,jsonb,text) to service_role;

comment on table public.zaapi_connections is 'Zaapi OpenAPI v1 connection, one per ERP organization. api_key/webhook_secret are server secrets; column grants exclude authenticated/anon reads. Not encrypted at rest.';
comment on table public.zaapi_conversation_links is 'Tenant-scoped Zaapi conversation IDs mapped to ERP clients/deals; contact_id is an external Zaapi ID.';
comment on table public.zaapi_webhook_events is 'Verified webhook receipts keyed by (org_id,webhook_id), including source payload and processing time. Contains message data; administrator manages retention.';
