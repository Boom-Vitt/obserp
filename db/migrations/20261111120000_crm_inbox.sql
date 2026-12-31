-- BoomBigNose ERP inbox v1. Human administrator applies and verifies this file.
-- API/AI identities stay READ ONLY; no ingest/service-role credential is added.
create table public.inbox_connections (
  id uuid primary key default gen_random_uuid(), org_id uuid not null references public.organizations(id) on delete cascade,
  channel text not null check(channel in ('line','meta','shopee','tiktok','lazada')),
  enabled boolean not null default false,
  status text not null default 'not_configured' check(status in ('not_configured','configured','connected','error')),
  webhook_key text not null default substr(replace(gen_random_uuid()::text||gen_random_uuid()::text,'-',''),1,48) check(webhook_key ~ '^[a-f0-9]{48}$'),
  revision uuid not null default gen_random_uuid(), tested_revision uuid,
  tested_at timestamptz, expires_at timestamptz, error_code text check(length(error_code)<=120),
  created_at timestamptz not null default now(), unique(org_id,id), unique(org_id,channel), unique(webhook_key),
  check(not enabled or (status='connected' and tested_revision is not null and tested_revision=revision and tested_at is not null))
);
create table public.inbox_credentials (
  id uuid primary key, org_id uuid not null, ciphertext text not null check(length(ciphertext) between 30 and 65536),
  foreign key(org_id,id) references public.inbox_connections(org_id,id) on delete cascade
);
create table public.inbox_threads (
  id uuid primary key default gen_random_uuid(), org_id uuid not null references public.organizations(id) on delete cascade,
  title text not null check(length(title) between 1 and 200), status text not null default 'open' check(status in ('open','pending','closed')),
  assigned_to uuid, tags text[] not null default '{}', contact_id uuid, deal_id uuid, quote_id uuid, invoice_id uuid,
  created_at timestamptz not null default now(), updated_at timestamptz not null default now(), last_inbound_at timestamptz, unique(org_id,id),
  foreign key(org_id,assigned_to) references public.memberships(org_id,user_id) on delete set null (assigned_to),
  foreign key(org_id,contact_id) references public.contacts(org_id,id) on delete set null (contact_id),
  foreign key(org_id,deal_id) references public.deals(org_id,id) on delete set null (deal_id),
  foreign key(org_id,quote_id) references public.quotes(org_id,id) on delete set null (quote_id),
  foreign key(org_id,invoice_id) references public.invoices(org_id,id) on delete set null (invoice_id),
  check(cardinality(tags)<=20 and length(array_to_string(tags,','))<=1000)
);
create table public.inbox_identities (
  id uuid primary key default gen_random_uuid(), org_id uuid not null, connection_id uuid not null, thread_id uuid not null,
  user_id text not null check(length(user_id) between 1 and 512), conversation_id text not null check(length(conversation_id) between 1 and 512),
  display_name text not null default '' check(length(display_name)<=200), email text, phone text,
  unique(org_id,id), unique(org_id,id,connection_id), unique(connection_id,user_id,conversation_id),
  foreign key(org_id,connection_id) references public.inbox_connections(org_id,id) on delete cascade,
  foreign key(org_id,thread_id) references public.inbox_threads(org_id,id) on delete cascade
);
create table public.inbox_messages (
  id uuid primary key default gen_random_uuid(), org_id uuid not null, identity_id uuid not null, connection_id uuid not null,
  platform_id text, request_id uuid, direction text not null check(direction in ('in','out')),
  kind text not null check(kind in ('text','image','unsupported')),
  body text not null check(length(body)<=16000), delivery text not null check(delivery in ('received','sending','sent','unknown')),
  happened_at timestamptz not null, created_at timestamptz not null default now(), created_by uuid references auth.users(id),
  foreign key(org_id,identity_id,connection_id) references public.inbox_identities(org_id,id,connection_id) on delete cascade,
  unique(connection_id,platform_id), unique(org_id,request_id)
);
create index inbox_messages_history on public.inbox_messages(org_id,identity_id,happened_at,id);
create index inbox_identities_threads on public.inbox_identities(org_id,thread_id);
create table public.inbox_notes (
  id uuid primary key default gen_random_uuid(), org_id uuid not null, thread_id uuid not null, body text not null check(length(btrim(body)) between 1 and 4000),
  created_by uuid not null default auth.uid() references auth.users(id), created_at timestamptz not null default now(),
  foreign key(org_id,thread_id) references public.inbox_threads(org_id,id) on delete cascade
);
create table public.inbox_reads (
  org_id uuid not null, thread_id uuid not null, user_id uuid not null default auth.uid(), read_at timestamptz not null default now(),
  primary key(thread_id,user_id), foreign key(org_id,thread_id) references public.inbox_threads(org_id,id) on delete cascade,
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
create table public.inbox_quick_replies (
  id uuid primary key default gen_random_uuid(), org_id uuid not null references public.organizations(id) on delete cascade,
  title text not null check(length(btrim(title)) between 1 and 80), body text not null check(length(btrim(body)) between 1 and 2000),
  unique(org_id,title)
);
create table public.inbox_raw_events (
  id uuid primary key default gen_random_uuid(), org_id uuid not null, connection_id uuid not null,
  digest text not null check(digest ~ '^[a-f0-9]{64}$'), ciphertext text not null check(length(ciphertext)<=1500000),
  received_at timestamptz not null default now(), expires_at timestamptz not null default now()+interval '7 days',
  unique(connection_id,digest), foreign key(org_id,connection_id) references public.inbox_connections(org_id,id) on delete cascade,
  check(expires_at<=received_at+interval '30 days')
);
create index inbox_raw_events_expiry on public.inbox_raw_events(expires_at);

-- Membership AND an explicit human CRM role. Read-only API roles get no commands.
create function private.inbox_agent(target uuid) returns boolean language sql stable security definer set search_path='' as $$
  select private.is_org_member(target) and exists(select 1 from public.memberships where org_id=target and user_id=(select auth.uid()) and role in ('owner','admin','member'));
$$;
revoke all on function private.inbox_agent(uuid) from public,anon;
grant execute on function private.inbox_agent(uuid) to authenticated;
do $$ declare t text; begin
  foreach t in array array['inbox_connections','inbox_credentials','inbox_threads','inbox_identities','inbox_messages','inbox_notes','inbox_reads','inbox_quick_replies','inbox_raw_events'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',t);
    execute format('grant select on public.%I to authenticated',t);
    if t in ('inbox_credentials','inbox_raw_events') then
      execute format('create policy inbox_read on public.%I for select to authenticated using(private.is_org_member(org_id) and private.is_org_staff(org_id))',t);
    else
      execute format('create policy inbox_read on public.%I for select to authenticated using(private.inbox_agent(org_id))',t);
    end if;
  end loop;
end $$;

create function public.save_inbox_connection(p_org uuid,p_id uuid,p_channel text,p_ciphertext text,p_expected uuid default null)
returns uuid language plpgsql security definer set search_path='' as $$
declare result uuid; previous public.inbox_connections;
begin
  if not private.is_org_member(p_org) or not private.is_org_staff(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  select * into previous from public.inbox_connections where org_id=p_org and channel=p_channel for update;
  if found and (previous.id<>p_id or p_expected is null or previous.revision<>p_expected) then raise exception 'Connection changed; reload'; end if;
  insert into public.inbox_connections(id,org_id,channel,status) values(p_id,p_org,p_channel,'configured')
    on conflict(org_id,channel) do update set enabled=false,status='configured',revision=gen_random_uuid(),tested_revision=null,tested_at=null,error_code=null
    returning id into result;
  if result<>p_id then raise exception 'Connection changed; reload'; end if;
  insert into public.inbox_credentials(id,org_id,ciphertext) values(result,p_org,p_ciphertext)
    on conflict(id) do update set ciphertext=excluded.ciphertext;
  return result;
end $$;
create function public.test_inbox_connection(p_org uuid,p_id uuid,p_revision uuid,p_error text,p_expires timestamptz default null)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_member(p_org) or not private.is_org_staff(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  update public.inbox_connections set enabled=false,status=case when p_error is null then 'connected' else 'error' end,
    tested_at=now(),tested_revision=case when p_error is null then revision else null end,error_code=p_error,expires_at=p_expires
    where org_id=p_org and id=p_id and revision=p_revision;
  if not found then raise exception 'Connection changed; reload'; end if;
end $$;
create function public.enable_inbox_connection(p_org uuid,p_id uuid,p_enabled boolean)
returns void language plpgsql security definer set search_path='' as $$
declare c public.inbox_connections;
begin
  if not private.is_org_member(p_org) or not private.is_org_staff(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  select * into c from public.inbox_connections where org_id=p_org and id=p_id for update;
  if not found then raise exception 'Connection unavailable'; end if;
  if p_enabled and (c.status<>'connected' or c.tested_revision is null or c.tested_revision<>c.revision or c.tested_at is null or c.expires_at<=now()) then
    raise exception 'A current successful connection test is required';
  end if;
  update public.inbox_connections set enabled=p_enabled where org_id=p_org and id=p_id;
end $$;

create function public.inbox_command(p_org uuid,p_command text,p_data jsonb)
returns jsonb language plpgsql security definer set search_path='' as $$
declare t uuid; ident public.inbox_identities; msg public.inbox_messages; target uuid;
begin
  if not private.inbox_agent(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  if octet_length(p_data::text)>65536 then raise exception 'Input too large'; end if;
  t:=(p_data->>'thread_id')::uuid;
  if p_command='quick_reply' then
    insert into public.inbox_quick_replies(org_id,title,body) values(p_org,p_data->>'title',p_data->>'body')
      on conflict(org_id,title) do update set body=excluded.body;
    return '{}';
  end if;
  perform 1 from public.inbox_threads where org_id=p_org and id=t for update;
  if not found then raise exception 'Thread unavailable'; end if;
  case p_command
  when 'update' then
    update public.inbox_threads set status=coalesce(p_data->>'status',status),
      assigned_to=case when p_data ? 'assigned_to' then nullif(p_data->>'assigned_to','')::uuid else assigned_to end,
      tags=case when p_data ? 'tags' then array(select jsonb_array_elements_text(p_data->'tags')) else tags end,
      contact_id=case when p_data ? 'contact_id' then nullif(p_data->>'contact_id','')::uuid else contact_id end,
      deal_id=case when p_data ? 'deal_id' then nullif(p_data->>'deal_id','')::uuid else deal_id end,
      quote_id=case when p_data ? 'quote_id' then nullif(p_data->>'quote_id','')::uuid else quote_id end,
      invoice_id=case when p_data ? 'invoice_id' then nullif(p_data->>'invoice_id','')::uuid else invoice_id end,
      updated_at=now() where org_id=p_org and id=t;
  when 'read' then
    insert into public.inbox_reads(org_id,thread_id,user_id) values(p_org,t,auth.uid()) on conflict(thread_id,user_id) do update set read_at=now();
  when 'note' then
    insert into public.inbox_notes(org_id,thread_id,body) values(p_org,t,p_data->>'body');
  when 'merge' then
    target:=(p_data->>'target_id')::uuid;
    perform 1 from public.inbox_threads where org_id=p_org and id=target for update;
    if not found or target=t then raise exception 'Invalid merge'; end if;
    update public.inbox_threads set contact_id=coalesce(contact_id,(select contact_id from public.inbox_threads where org_id=p_org and id=t)) where org_id=p_org and id=target;
    update public.inbox_identities set thread_id=target where org_id=p_org and thread_id=t;
    -- Original thread and internal notes remain available as the merge audit trail.
    update public.inbox_threads set status='closed',updated_at=now() where org_id=p_org and id=t;
  when 'unmerge' then
    select * into ident from public.inbox_identities where org_id=p_org and thread_id=t and id=(p_data->>'identity_id')::uuid for update;
    if not found then raise exception 'Identity unavailable'; end if;
    insert into public.inbox_threads(org_id,title) values(p_org,coalesce(nullif(ident.display_name,''),ident.user_id)) returning id into target;
    update public.inbox_identities set thread_id=target where id=ident.id and org_id=p_org;
    return jsonb_build_object('thread_id',target);
  when 'claim_send' then
    select * into ident from public.inbox_identities where org_id=p_org and thread_id=t and id=(p_data->>'identity_id')::uuid;
    if not found or not exists(select 1 from public.inbox_connections where org_id=p_org and id=ident.connection_id and enabled) then raise exception 'Channel unavailable'; end if;
    insert into public.inbox_messages(org_id,identity_id,connection_id,request_id,direction,kind,body,delivery,happened_at,created_by)
      values(p_org,ident.id,ident.connection_id,(p_data->>'request_id')::uuid,'out','text',p_data->>'body','sending',now(),auth.uid())
      on conflict(org_id,request_id) do nothing returning * into msg;
    if not found then return jsonb_build_object('claimed',false); end if;
    return jsonb_build_object('claimed',true,'id',msg.id);
  when 'finish_send' then
    update public.inbox_messages set delivery=case when p_data->>'platform_id' is null then 'unknown' else 'sent' end,platform_id=p_data->>'platform_id'
      where org_id=p_org and request_id=(p_data->>'request_id')::uuid and identity_id in(select id from public.inbox_identities where org_id=p_org and thread_id=t)
        and created_by=auth.uid() and delivery='sending';
  else raise exception 'Unknown inbox command';
  end case;
  return '{}';
end $$;

revoke all on function public.save_inbox_connection(uuid,uuid,text,text,uuid),public.test_inbox_connection(uuid,uuid,uuid,text,timestamptz),public.enable_inbox_connection(uuid,uuid,boolean),public.inbox_command(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.save_inbox_connection(uuid,uuid,text,text,uuid),public.test_inbox_connection(uuid,uuid,uuid,text,timestamptz),public.enable_inbox_connection(uuid,uuid,boolean),public.inbox_command(uuid,text,jsonb) to authenticated;

comment on table public.inbox_messages is 'Local CRM messages; platform identity is scoped by org/connection. Outbound claims prevent blind retries; unknown delivery requires operator review.';
comment on table public.inbox_raw_events is 'Encrypted source events, default 7 days, maximum 30 days. Administrator must schedule expiry deletion; no scheduler or writable API identity is provisioned.';
comment on table public.inbox_credentials is 'AES-256-GCM ciphertext only. Key lives in private application data, never in the database. Administrator roles only.';

-- Prepared command source only. No API role receives EXECUTE. The current host
-- policy forbids automated database writes, including SECURITY DEFINER RPCs.
create function public.ingest_inbox_events(p_connection uuid,p_channel text,p_digest text,p_ciphertext text,p_events jsonb)
returns integer language plpgsql security definer set search_path='' as $$
declare c public.inbox_connections; e jsonb; identity_row public.inbox_identities; thread uuid; inserted integer:=0; happened timestamptz;
begin
  select * into c from public.inbox_connections where id=p_connection and channel=p_channel and enabled and status='connected' for update;
  if not found then raise exception 'Connection unavailable' using errcode='42501'; end if;
  if p_events is null or jsonb_typeof(p_events)<>'array' then raise exception 'Invalid event batch'; end if;
  if jsonb_array_length(p_events)>1000 or octet_length(p_events::text)>262144 or octet_length(p_ciphertext)>1500000 then raise exception 'Invalid event batch'; end if;
  if exists(select 1 from public.inbox_raw_events where connection_id=c.id and digest=p_digest) then return 0; end if;
  insert into public.inbox_raw_events(org_id,connection_id,digest,ciphertext) values(c.org_id,c.id,p_digest,p_ciphertext);
  for e in select value from jsonb_array_elements(p_events) loop
    if length(e->>'id') not between 1 and 512 or length(e->>'userId') not between 1 and 512 or length(e->>'conversationId') not between 1 and 512
      or e->>'kind' not in ('text','image','unsupported') or length(e->>'text')>16000 then raise exception 'Invalid event'; end if;
    if e->>'id' is null or e->>'userId' is null or e->>'conversationId' is null or e->>'kind' is null or e->>'text' is null or e->>'timestamp' is null then raise exception 'Missing event fields'; end if;
    if exists(select 1 from public.inbox_messages where connection_id=c.id and platform_id=e->>'id') then continue; end if;
    happened:=to_timestamp((e->>'timestamp')::numeric/1000);
    if happened<now()-interval '7 days' or happened>now()+interval '5 minutes' then raise exception 'Event outside replay window'; end if;
    select * into identity_row from public.inbox_identities where connection_id=c.id and user_id=e->>'userId' and conversation_id=e->>'conversationId';
    if not found then
      insert into public.inbox_threads(org_id,title) values(c.org_id,left(e->>'userId',200)) returning id into thread;
      insert into public.inbox_identities(org_id,connection_id,thread_id,user_id,conversation_id) values(c.org_id,c.id,thread,e->>'userId',e->>'conversationId') returning * into identity_row;
    end if;
    insert into public.inbox_messages(org_id,identity_id,connection_id,platform_id,direction,kind,body,delivery,happened_at)
      values(c.org_id,identity_row.id,c.id,e->>'id','in',e->>'kind',e->>'text','received',happened);
    update public.inbox_threads set updated_at=greatest(updated_at,happened),last_inbound_at=greatest(last_inbound_at,happened) where org_id=c.org_id and id=identity_row.thread_id;
    inserted:=inserted+1;
  end loop;
  delete from public.inbox_raw_events where connection_id=c.id and expires_at<now();
  return inserted;
end $$;
revoke all on function public.ingest_inbox_events(uuid,text,text,text,jsonb) from public,anon,authenticated,service_role;
