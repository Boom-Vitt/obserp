-- Internal product commands, applied by a human administrator. Public API/AI
-- identities never receive this role or its server-only bearer credential.
do $$ begin
  if not exists(select 1 from pg_roles where rolname='bbn_inbox_worker') then
    create role bbn_inbox_worker nologin noinherit nosuperuser nocreatedb nocreaterole noreplication nobypassrls;
  end if;
  if exists(select 1 from pg_roles where rolname='bbn_inbox_worker' and (rolsuper or rolbypassrls or rolinherit or rolcanlogin or rolcreaterole or rolcreatedb or rolreplication))
    or exists(select 1 from pg_auth_members where member=(select oid from pg_roles where rolname='bbn_inbox_worker')) then
    raise exception 'Unsafe internal inbox role';
  end if;
  if exists(select 1 from pg_roles where rolname='authenticator') then grant bbn_inbox_worker to authenticator; end if;
  if exists(select 1 from pg_roles where rolname='boombignose_rest') then grant bbn_inbox_worker to boombignose_rest; end if;
end $$;
grant usage on schema public to bbn_inbox_worker;
revoke all on public.inbox_connections,public.inbox_credentials,public.inbox_threads,public.inbox_identities,public.inbox_messages,public.inbox_raw_events,public.inbox_notes,public.inbox_reads,public.inbox_quick_replies from bbn_inbox_worker;

alter table public.inbox_connections add column refresh_lease uuid, add column refresh_until timestamptz;
create function private.inbox_clear_refresh_lease() returns trigger language plpgsql set search_path='' as $$
begin
  if new.revision<>old.revision then new.refresh_lease:=null; new.refresh_until:=null; end if;
  return new;
end $$;
create trigger inbox_revision_clears_lease before update on public.inbox_connections for each row execute function private.inbox_clear_refresh_lease();
revoke all on function private.inbox_clear_refresh_lease() from public,anon,authenticated,service_role;
alter table public.inbox_messages add constraint inbox_outbound_request_required check(direction<>'out' or request_id is not null);
create index inbox_identity_email on public.inbox_identities(org_id,lower(email)) where email is not null;
create index inbox_identity_phone on public.inbox_identities(org_id,phone) where phone is not null;
drop policy inbox_read on public.inbox_raw_events;
create policy inbox_read on public.inbox_raw_events for select to authenticated
  using(private.is_org_member(org_id) and private.is_org_staff(org_id) and expires_at>now());

create or replace function public.enable_inbox_connection(p_org uuid,p_id uuid,p_enabled boolean)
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

create or replace function public.test_inbox_connection(p_org uuid,p_id uuid,p_revision uuid,p_error text,p_expires timestamptz default null)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_member(p_org) or not private.is_org_staff(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  update public.inbox_connections set enabled=(enabled and p_error is null),status=case when p_error is null then 'connected' else 'error' end,
    tested_at=now(),tested_revision=case when p_error is null then revision else null end,error_code=p_error,expires_at=p_expires
    where org_id=p_org and id=p_id and revision=p_revision;
  if not found then raise exception 'Connection changed; reload'; end if;
end $$;

-- One snapshot binds metadata and ciphertext to the same credential revision.
-- The internal caller supplies a verified human actor for sends/refreshes;
-- anonymous webhook work instead uses the high-entropy per-connection key.
create function public.inbox_worker_connection(p_key text default null,p_org uuid default null,p_id uuid default null,p_actor uuid default null)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare result jsonb;
begin
  if p_key is not null then
    if p_key !~ '^[a-f0-9]{48}$' then return null; end if;
    select jsonb_build_object('connection',to_jsonb(c),'ciphertext',s.ciphertext) into result
      from public.inbox_connections c join public.inbox_credentials s on s.org_id=c.org_id and s.id=c.id
      where c.webhook_key=p_key and c.enabled and c.status='connected';
  else
    if not exists(select 1 from public.memberships where org_id=p_org and user_id=p_actor and role in ('owner','admin','member')) then
      raise exception 'Not permitted' using errcode='42501';
    end if;
    select jsonb_build_object('connection',to_jsonb(c),'ciphertext',s.ciphertext) into result
      from public.inbox_connections c join public.inbox_credentials s on s.org_id=c.org_id and s.id=c.id
      where c.org_id=p_org and c.id=p_id;
  end if;
  return result;
end $$;

create function public.inbox_begin_refresh(p_connection uuid,p_revision uuid,p_lease uuid)
returns boolean language plpgsql security definer set search_path='' as $$
begin
  if p_lease is null then raise exception 'Refresh lease required'; end if;
  update public.inbox_connections set refresh_lease=p_lease,refresh_until=now()+interval '120 seconds'
    where id=p_connection and revision=p_revision and (refresh_until is null or refresh_until<now());
  return found;
end $$;
create function public.inbox_finish_refresh(p_connection uuid,p_revision uuid,p_lease uuid,p_ciphertext text,p_expires timestamptz,p_failed boolean default false)
returns boolean language plpgsql security definer set search_path='' as $$
declare c public.inbox_connections; next_revision uuid:=gen_random_uuid();
begin
  select * into c from public.inbox_connections where id=p_connection and revision=p_revision and refresh_lease=p_lease for update;
  if not found then return false; end if;
  if p_failed then
    update public.inbox_connections set refresh_lease=null,refresh_until=null,enabled=false,status='error',tested_revision=null,
      error_code='Token refresh failed; reconnect the channel' where id=c.id;
    return true;
  end if;
  if p_ciphertext is null or length(p_ciphertext) not between 30 and 65536 or p_expires is null or p_expires<=now() then raise exception 'Invalid refreshed credentials'; end if;
  update public.inbox_credentials set ciphertext=p_ciphertext where org_id=c.org_id and id=c.id;
  update public.inbox_connections set revision=next_revision,
    tested_revision=case when c.tested_revision=c.revision then next_revision else null end,
    expires_at=p_expires,error_code=null,refresh_lease=null,refresh_until=null where id=c.id;
  return true;
end $$;

create function public.inbox_update_profile(p_connection uuid,p_user text,p_conversation text,p_profile jsonb)
returns void language plpgsql security definer set search_path='' as $$
declare c public.inbox_connections; identity_row public.inbox_identities; profile_name text; profile_email text; profile_phone text;
begin
  select * into c from public.inbox_connections where id=p_connection and enabled and status='connected';
  if not found then raise exception 'Connection unavailable' using errcode='42501'; end if;
  if p_profile is null or jsonb_typeof(p_profile)<>'object' or octet_length(p_profile::text)>4096 then raise exception 'Invalid customer profile'; end if;
  profile_name:=nullif(btrim(p_profile->>'name'),''); profile_email:=nullif(lower(btrim(p_profile->>'email')),''); profile_phone:=nullif(btrim(p_profile->>'phone'),'');
  if length(profile_name)>200 or length(profile_email)>320 or length(profile_phone)>80 then raise exception 'Profile exceeds limits'; end if;
  select * into identity_row from public.inbox_identities where org_id=c.org_id and connection_id=c.id and user_id=p_user and conversation_id=p_conversation for update;
  if not found then return; end if;
  update public.inbox_identities set display_name=coalesce(profile_name,display_name),email=coalesce(profile_email,email),phone=coalesce(profile_phone,phone) where id=identity_row.id and org_id=c.org_id;
  if profile_name is not null then
    update public.inbox_threads set title=profile_name where org_id=c.org_id and id=identity_row.thread_id and contact_id is null and title=left(p_user,200);
  end if;
end $$;

create function public.purge_inbox_raw_events() returns integer language plpgsql security definer set search_path='' as $$
declare removed integer;
begin
  delete from public.inbox_raw_events where id in(select id from public.inbox_raw_events where expires_at<=now() order by expires_at limit 10000);
  get diagnostics removed=row_count;
  delete from public.inbox_oauth_states where id in(select id from public.inbox_oauth_states where expires_at<=now() order by expires_at limit 10000);
  return removed;
end $$;

-- Durable normalization is the only ingress mutation. No org, thread or actor
-- supplied by the webhook body is trusted; the enabled connection owns scope.
create or replace function public.ingest_inbox_events(p_connection uuid,p_channel text,p_digest text,p_ciphertext text,p_events jsonb)
returns integer language plpgsql security definer set search_path='' as $$
declare c public.inbox_connections; e jsonb; identity_row public.inbox_identities; thread uuid; inserted integer:=0; happened timestamptz;
begin
  select * into c from public.inbox_connections where id=p_connection and channel=p_channel and enabled and status='connected' for update;
  if not found then raise exception 'Connection unavailable' using errcode='42501'; end if;
  if p_events is null or jsonb_typeof(p_events)<>'array' then raise exception 'Invalid event batch'; end if;
  if jsonb_array_length(p_events)>1000 or octet_length(p_events::text)>262144 or p_ciphertext is null or octet_length(p_ciphertext)>1500000 or p_digest is null or p_digest !~ '^[a-f0-9]{64}$' then raise exception 'Invalid event batch'; end if;
  if exists(select 1 from public.inbox_raw_events where connection_id=c.id and digest=p_digest) then return 0; end if;
  insert into public.inbox_raw_events(org_id,connection_id,digest,ciphertext) values(c.org_id,c.id,p_digest,p_ciphertext);
  for e in select value from jsonb_array_elements(p_events) loop
    if jsonb_typeof(e)<>'object' or e->>'id' is null or e->>'userId' is null or e->>'conversationId' is null or e->>'kind' is null or e->>'text' is null or e->>'timestamp' is null then raise exception 'Missing event fields'; end if;
    if length(e->>'id') not between 1 and 512 or length(e->>'userId') not between 1 and 512 or length(e->>'conversationId') not between 1 and 512 or e->>'kind' not in ('text','image','unsupported') or length(e->>'text')>16000 then raise exception 'Invalid event'; end if;
    if exists(select 1 from public.inbox_messages where connection_id=c.id and platform_id=e->>'id') then continue; end if;
    happened:=to_timestamp((e->>'timestamp')::numeric/1000);
    if happened<now()-interval '7 days' or happened>now()+interval '5 minutes' then raise exception 'Event outside replay window'; end if;
    select * into identity_row from public.inbox_identities where connection_id=c.id and user_id=e->>'userId' and conversation_id=e->>'conversationId';
    if not found then
      -- A buyer may start another platform conversation; retain one customer thread.
      select thread_id into thread from public.inbox_identities where org_id=c.org_id and connection_id=c.id and user_id=e->>'userId' order by id limit 1;
      if not found then insert into public.inbox_threads(org_id,title) values(c.org_id,left(e->>'userId',200)) returning id into thread; end if;
      insert into public.inbox_identities(org_id,connection_id,thread_id,user_id,conversation_id,display_name)
        values(c.org_id,c.id,thread,e->>'userId',e->>'conversationId',left(coalesce(e->>'displayName',''),200)) returning * into identity_row;
    end if;
    insert into public.inbox_messages(org_id,identity_id,connection_id,platform_id,direction,kind,body,delivery,happened_at)
      values(c.org_id,identity_row.id,c.id,e->>'id','in',e->>'kind',e->>'text','received',happened);
    update public.inbox_threads set updated_at=greatest(updated_at,happened),last_inbound_at=greatest(last_inbound_at,happened),
      status=case when status='closed' then 'open' else status end where org_id=c.org_id and id=identity_row.thread_id;
    inserted:=inserted+1;
  end loop;
  delete from public.inbox_raw_events where connection_id=c.id and expires_at<=now();
  return inserted;
end $$;

revoke all on function public.inbox_worker_connection(text,uuid,uuid,uuid),public.inbox_begin_refresh(uuid,uuid,uuid),public.inbox_finish_refresh(uuid,uuid,uuid,text,timestamptz,boolean),public.inbox_update_profile(uuid,text,text,jsonb),public.purge_inbox_raw_events(),public.ingest_inbox_events(uuid,text,text,text,jsonb) from public,anon,authenticated,service_role;
grant execute on function public.inbox_worker_connection(text,uuid,uuid,uuid),public.inbox_begin_refresh(uuid,uuid,uuid),public.inbox_finish_refresh(uuid,uuid,uuid,text,timestamptz,boolean),public.inbox_update_profile(uuid,text,text,jsonb),public.purge_inbox_raw_events(),public.ingest_inbox_events(uuid,text,text,text,jsonb) to bbn_inbox_worker;

-- Bind the signature and credential snapshot to the locked connection revision.
create function public.ingest_inbox_events(p_connection uuid,p_channel text,p_revision uuid,p_digest text,p_ciphertext text,p_events jsonb)
returns integer language plpgsql security definer set search_path='' as $$
begin
  perform 1 from public.inbox_connections where id=p_connection and channel=p_channel and revision=p_revision and enabled and status='connected' for update;
  if not found then raise exception 'Connection unavailable' using errcode='42501'; end if;
  return public.ingest_inbox_events(p_connection,p_channel,p_digest,p_ciphertext,p_events);
end $$;
revoke all on function public.ingest_inbox_events(uuid,text,text,text,jsonb),public.inbox_update_profile(uuid,text,text,jsonb) from bbn_inbox_worker;
revoke all on function public.ingest_inbox_events(uuid,text,uuid,text,text,jsonb) from public,anon,authenticated,service_role;
grant execute on function public.ingest_inbox_events(uuid,text,uuid,text,text,jsonb) to bbn_inbox_worker;
create function public.inbox_update_profile(p_connection uuid,p_revision uuid,p_user text,p_conversation text,p_profile jsonb)
returns void language plpgsql security definer set search_path='' as $$
begin
  perform 1 from public.inbox_connections where id=p_connection and revision=p_revision and enabled and status='connected' for update;
  if not found then raise exception 'Connection unavailable' using errcode='42501'; end if;
  perform public.inbox_update_profile(p_connection,p_user,p_conversation,p_profile);
end $$;
revoke all on function public.inbox_update_profile(uuid,uuid,text,text,jsonb) from public,anon,authenticated,service_role;
grant execute on function public.inbox_update_profile(uuid,uuid,text,text,jsonb) to bbn_inbox_worker;

comment on role bbn_inbox_worker is 'Internal ERP channel command role. No LOGIN, table CRUD, inherited or bypass-RLS privileges. Never provision to public API or AI users.';

create function private.inbox_phone(value text) returns text language sql immutable set search_path='' as $$
  select case when cleaned ~ '^0[0-9]{8,9}$' then '66'||substr(cleaned,2) else cleaned end
    from (select regexp_replace(coalesce(value,''),'[^0-9]','','g') cleaned) normalized;
$$;
revoke all on function private.inbox_phone(text) from public,anon;
grant execute on function private.inbox_phone(text) to authenticated;
create index inbox_contacts_email_match on public.contacts(org_id,lower(btrim(email))) where email is not null;
create index inbox_contacts_phone_match on public.contacts(org_id,private.inbox_phone(phone)) where phone is not null;

create function public.inbox_suggest_contacts(p_org uuid,p_thread uuid)
returns table(id uuid,name text,email text,phone text,client_id uuid) language plpgsql stable security definer set search_path='' as $$
begin
  if not private.inbox_agent(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  return query select distinct c.id,c.name,c.email,c.phone,c.client_id from public.contacts c
    join public.inbox_identities i on i.org_id=c.org_id and i.thread_id=p_thread
    where c.org_id=p_org and ((nullif(btrim(i.email),'') is not null and lower(btrim(c.email))=lower(btrim(i.email)))
      or (length(private.inbox_phone(i.phone))>=8 and private.inbox_phone(c.phone)=private.inbox_phone(i.phone))) order by c.name,c.id limit 20;
end $$;
create function public.inbox_suggest_threads(p_org uuid,p_thread uuid)
returns table(id uuid,title text) language plpgsql stable security definer set search_path='' as $$
begin
  if not private.inbox_agent(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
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

alter function public.inbox_command(uuid,text,jsonb) rename to inbox_command_v1;
revoke all on function public.inbox_command_v1(uuid,text,jsonb) from public,anon,authenticated,service_role;
create function public.inbox_command(p_org uuid,p_command text,p_data jsonb)
returns jsonb language plpgsql security definer set search_path='' as $$
declare source uuid; target uuid; identity_row public.inbox_identities;
begin
  if not private.inbox_agent(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  if p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>65536 then raise exception 'Invalid inbox input'; end if;
  if p_command in ('merge','unmerge') then
    source:=(p_data->>'thread_id')::uuid;
    target:=case when p_command='merge' then (p_data->>'target_id')::uuid else null end;
    -- Serialize identity moves, then lock every affected connection before any
    -- thread/identity lock. Ingress, profile and send claims already lock their
    -- connection first. A mapping cannot move while ingress uses its thread ID.
    perform pg_advisory_xact_lock(hashtextextended('crm-inbox-merge:'||p_org::text,0));
    perform c.id from public.inbox_connections c where c.org_id=p_org and exists(
      select 1 from public.inbox_identities i where i.org_id=p_org and i.connection_id=c.id and i.thread_id in(source,target))
      order by c.id for update;
    if p_command='merge' then
      perform public.inbox_command_v1(p_org,p_command,p_data);
    else
      perform 1 from public.inbox_threads where org_id=p_org and id=source for update;
      if not found then raise exception 'Thread unavailable'; end if;
      select * into identity_row from public.inbox_identities where org_id=p_org and thread_id=source and id=(p_data->>'identity_id')::uuid for update;
      if not found then raise exception 'Identity unavailable'; end if;
      insert into public.inbox_threads(org_id,title) values(p_org,left(coalesce(nullif(identity_row.display_name,''),identity_row.user_id),200)) returning id into target;
      update public.inbox_identities set thread_id=target where org_id=p_org and id=identity_row.id;
    end if;
    update public.inbox_threads t set updated_at=now(),last_inbound_at=(
      select max(m.happened_at) from public.inbox_messages m join public.inbox_identities i on i.org_id=m.org_id and i.id=m.identity_id
        where i.org_id=p_org and i.thread_id=t.id and m.direction='in') where t.org_id=p_org and t.id in(source,target);
    return jsonb_build_object('thread_id',target);
  end if;
  if p_command='identity_profile' then
    if length(coalesce(p_data->>'display_name',''))>200 or length(coalesce(p_data->>'email',''))>320 or length(coalesce(p_data->>'phone',''))>80 then raise exception 'Invalid customer profile'; end if;
    update public.inbox_identities set display_name=coalesce(p_data->>'display_name',display_name),
      email=nullif(lower(btrim(p_data->>'email')),''),phone=nullif(btrim(p_data->>'phone'),'')
      where org_id=p_org and thread_id=(p_data->>'thread_id')::uuid and id=(p_data->>'identity_id')::uuid;
    if not found then raise exception 'Identity unavailable'; end if;
    return '{}';
  end if;
  if p_command='update' and nullif(p_data->>'assigned_to','') is not null and not exists(
    select 1 from public.memberships where org_id=p_org and user_id=(p_data->>'assigned_to')::uuid and role in ('owner','admin','member')) then raise exception 'Assignee cannot access the inbox'; end if;
  if p_command in ('claim_send','finish_send') then raise exception 'Transport commands are server-only' using errcode='42501'; end if;
  return public.inbox_command_v1(p_org,p_command,p_data);
end $$;
revoke all on function public.inbox_command(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.inbox_command(uuid,text,jsonb) to authenticated;

create table public.inbox_oauth_states (
  id uuid primary key default gen_random_uuid(), org_id uuid not null, connection_id uuid not null,
  actor_id uuid not null references auth.users(id) on delete cascade, revision uuid not null,
  state_hash text not null unique check(state_hash ~ '^[a-f0-9]{64}$'),
  return_origin text not null check(length(return_origin)<=300 and return_origin ~ '^https?://[^/@?#[:space:]]+$'),
  expires_at timestamptz not null default now()+interval '10 minutes', claimed_at timestamptz, finished_at timestamptz,
  foreign key(org_id,connection_id) references public.inbox_connections(org_id,id) on delete cascade
);
create index inbox_oauth_expiry on public.inbox_oauth_states(expires_at);
alter table public.inbox_oauth_states enable row level security;
alter table public.inbox_oauth_states force row level security;
revoke all on public.inbox_oauth_states from public,anon,authenticated,service_role,bbn_inbox_worker;
create policy inbox_oauth_read on public.inbox_oauth_states for select to authenticated using(private.is_org_member(org_id) and private.is_org_staff(org_id) and actor_id=auth.uid());

create function public.begin_inbox_oauth(p_org uuid,p_id uuid,p_revision uuid,p_hash text,p_return text)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_member(p_org) or not private.is_org_staff(p_org) then raise exception 'Not permitted' using errcode='42501'; end if;
  perform 1 from public.inbox_connections where org_id=p_org and id=p_id and revision=p_revision for update;
  if not found then raise exception 'Connection changed; reload'; end if;
  delete from public.inbox_oauth_states where org_id=p_org and (expires_at<now() or (connection_id=p_id and actor_id=auth.uid()));
  insert into public.inbox_oauth_states(org_id,connection_id,actor_id,revision,state_hash,return_origin)
    values(p_org,p_id,auth.uid(),p_revision,p_hash,p_return);
end $$;
create function public.consume_inbox_oauth(p_hash text)
returns jsonb language plpgsql security definer set search_path='' as $$
declare state public.inbox_oauth_states; result jsonb;
begin
  update public.inbox_oauth_states set claimed_at=now() where state_hash=p_hash and claimed_at is null and expires_at>now() returning * into state;
  if not found then raise exception 'Authorization expired or already used' using errcode='42501'; end if;
  if not exists(select 1 from public.memberships where org_id=state.org_id and user_id=state.actor_id and role in ('owner','admin')) then raise exception 'Not permitted' using errcode='42501'; end if;
  select jsonb_build_object('authorization',state.id,'return_origin',state.return_origin,'connection',to_jsonb(c),'ciphertext',s.ciphertext) into result
    from public.inbox_connections c join public.inbox_credentials s on s.id=c.id and s.org_id=c.org_id
    where c.id=state.connection_id and c.org_id=state.org_id and c.revision=state.revision;
  if result is null then raise exception 'Connection changed; reload'; end if;
  return result;
end $$;
create function public.finish_inbox_oauth(p_authorization uuid,p_ciphertext text,p_expires timestamptz)
returns void language plpgsql security definer set search_path='' as $$
declare state public.inbox_oauth_states; next_revision uuid:=gen_random_uuid();
begin
  select * into state from public.inbox_oauth_states where id=p_authorization and claimed_at is not null and finished_at is null and expires_at>now() for update;
  if not found then raise exception 'Authorization expired or already used' using errcode='42501'; end if;
  if not exists(select 1 from public.memberships where org_id=state.org_id and user_id=state.actor_id and role in ('owner','admin')) then raise exception 'Not permitted' using errcode='42501'; end if;
  if p_expires is null or p_expires<=now() then raise exception 'Expired token'; end if;
  update public.inbox_connections set revision=next_revision,status='connected',enabled=true,tested_revision=next_revision,tested_at=now(),expires_at=p_expires,error_code=null
    where org_id=state.org_id and id=state.connection_id and revision=state.revision;
  if not found then raise exception 'Connection changed; reload'; end if;
  update public.inbox_credentials set ciphertext=p_ciphertext where org_id=state.org_id and id=state.connection_id;
  update public.inbox_oauth_states set finished_at=now() where id=state.id;
end $$;
revoke all on function public.begin_inbox_oauth(uuid,uuid,uuid,text,text),public.consume_inbox_oauth(text),public.finish_inbox_oauth(uuid,text,timestamptz) from public,anon,authenticated,service_role;
grant execute on function public.begin_inbox_oauth(uuid,uuid,uuid,text,text) to authenticated;
grant execute on function public.consume_inbox_oauth(text),public.finish_inbox_oauth(uuid,text,timestamptz) to bbn_inbox_worker;

create function public.fail_inbox_oauth(p_authorization uuid)
returns void language plpgsql security definer set search_path='' as $$
declare state public.inbox_oauth_states;
begin
  update public.inbox_oauth_states set finished_at=now() where id=p_authorization and claimed_at is not null and finished_at is null returning * into state;
  if not found then return; end if;
  update public.inbox_connections set enabled=false,status='error',tested_revision=null,error_code='Authorization failed; reconnect the channel'
    where org_id=state.org_id and id=state.connection_id and revision=state.revision;
end $$;
create function public.record_inbox_test(p_org uuid,p_id uuid,p_actor uuid,p_revision uuid,p_error text,p_expires timestamptz default null)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not exists(select 1 from public.memberships where org_id=p_org and user_id=p_actor and role in ('owner','admin')) then raise exception 'Not permitted' using errcode='42501'; end if;
  update public.inbox_connections set enabled=(enabled and p_error is null),status=case when p_error is null then 'connected' else 'error' end,
    tested_at=now(),tested_revision=case when p_error is null then revision else null end,error_code=p_error,expires_at=p_expires
    where org_id=p_org and id=p_id and revision=p_revision;
  if not found then raise exception 'Connection changed; reload'; end if;
end $$;
revoke all on function public.test_inbox_connection(uuid,uuid,uuid,text,timestamptz) from authenticated;
revoke all on function public.fail_inbox_oauth(uuid),public.record_inbox_test(uuid,uuid,uuid,uuid,text,timestamptz) from public,anon,authenticated,service_role;
grant execute on function public.fail_inbox_oauth(uuid),public.record_inbox_test(uuid,uuid,uuid,uuid,text,timestamptz) to bbn_inbox_worker;

create function public.inbox_claim_send(p_org uuid,p_actor uuid,p_thread uuid,p_identity uuid,p_revision uuid,p_request uuid,p_body text)
returns jsonb language plpgsql security definer set search_path='' as $$
declare identity_row public.inbox_identities; message uuid; connection uuid;
begin
  if not exists(select 1 from public.memberships where org_id=p_org and user_id=p_actor and role in ('owner','admin','member')) then raise exception 'Not permitted' using errcode='42501'; end if;
  if p_request is null or p_body is null or length(btrim(p_body)) not between 1 and 2000 then raise exception 'Invalid outbound message'; end if;
  -- Acquire the connection separately: a joined row-lock clause cannot express
  -- acquisition order. Re-read the mapping after waiting for this lock.
  select c.id into connection from public.inbox_connections c join public.inbox_identities i on c.org_id=i.org_id and c.id=i.connection_id
    where i.org_id=p_org and i.id=p_identity and i.thread_id=p_thread and c.revision=p_revision and c.enabled and c.status='connected' for update of c;
  if not found then raise exception 'Connection changed; reload' using errcode='42501'; end if;
  select * into identity_row from public.inbox_identities where org_id=p_org and id=p_identity and thread_id=p_thread and connection_id=connection for update;
  if not found then raise exception 'Connection changed; reload' using errcode='42501'; end if;
  insert into public.inbox_messages(org_id,identity_id,connection_id,request_id,direction,kind,body,delivery,happened_at,created_by)
    values(p_org,identity_row.id,identity_row.connection_id,p_request,'out','text',p_body,'sending',now(),p_actor)
    on conflict(org_id,request_id) do nothing returning id into message;
  if message is not null then update public.inbox_threads set updated_at=now() where org_id=p_org and id=identity_row.thread_id; end if;
  return jsonb_build_object('claimed',message is not null,'id',message);
end $$;
create function public.inbox_finish_send(p_org uuid,p_actor uuid,p_request uuid,p_platform text)
returns void language plpgsql security definer set search_path='' as $$
begin
  if p_platform is not null and length(p_platform) not between 1 and 512 then raise exception 'Invalid message receipt'; end if;
  update public.inbox_messages set delivery=case when p_platform is null then 'unknown' else 'sent' end,platform_id=p_platform
    where org_id=p_org and request_id=p_request and created_by=p_actor and direction='out' and delivery='sending';
  if not found and not exists(select 1 from public.inbox_messages where org_id=p_org and request_id=p_request and created_by=p_actor and direction='out' and delivery in ('sent','unknown') and platform_id is not distinct from p_platform) then raise exception 'Send claim unavailable'; end if;
end $$;
revoke all on function public.inbox_claim_send(uuid,uuid,uuid,uuid,uuid,uuid,text),public.inbox_finish_send(uuid,uuid,uuid,text) from public,anon,authenticated,service_role;
grant execute on function public.inbox_claim_send(uuid,uuid,uuid,uuid,uuid,uuid,text),public.inbox_finish_send(uuid,uuid,uuid,text) to bbn_inbox_worker;
