-- BoomBigNose ERP landline telesale. Apply only through a human administrator.
alter table public.contacts
  add column lead_status text not null default 'new' check (lead_status in ('new','contacted','qualified','converted','closed')),
  add column do_not_call boolean not null default false;
grant update(lead_status,do_not_call) on public.contacts to authenticated;

create function private.telesale_enabled(target_org uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select private.is_org_member(target_org) and exists (
    select 1 from public.memberships where org_id=target_org and user_id=(select auth.uid())
      and role in ('owner','admin','member'));
$$;
revoke all on function private.telesale_enabled(uuid) from public,anon,service_role;
grant execute on function private.telesale_enabled(uuid) to authenticated;

create function private.telesale_actor(target_org uuid,target_agent uuid)
returns boolean language sql stable set search_path='' as $$
  select private.telesale_enabled(target_org)
    and (target_agent=(select auth.uid()) or private.is_org_staff(target_org));
$$;
revoke all on function private.telesale_actor(uuid,uuid) from public,anon,service_role;
grant execute on function private.telesale_actor(uuid,uuid) to authenticated;

create function private.telesale_assignee(target_org uuid,target_agent uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select private.telesale_enabled(target_org) and exists(select 1 from public.memberships
    where org_id=target_org and user_id=target_agent and role in ('owner','admin','member'));
$$;
revoke all on function private.telesale_assignee(uuid,uuid) from public,anon,service_role;
grant execute on function private.telesale_assignee(uuid,uuid) to authenticated;

create function private.telesale_number(input text)
returns text language plpgsql immutable set search_path='' as $$
declare number text:=regexp_replace(btrim(input),'[[:space:]().-]','','g');
begin
  if number ~ '^0[1-9][0-9]{7,8}$' then number:='+66'||substr(number,2); end if;
  if number ~ '^0066[1-9][0-9]{7,8}$' then number:='+'||substr(number,3); end if;
  if number ~ '^66[1-9][0-9]{7,8}$' then number:='+'||number; end if;
  if number ~ '^\+[1-9][0-9]{6,14}$' then return number; end if;
  return null;
end;
$$;
revoke all on function private.telesale_number(text) from public,anon,service_role;
grant execute on function private.telesale_number(text) to authenticated;
create index contacts_telesale_phone_idx on public.contacts(org_id,private.telesale_number(phone)) where phone is not null;

create table public.telesale_scripts (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  name text not null check(length(btrim(name)) between 1 and 120),
  body_th text not null check(length(body_th) between 1 and 12000),
  body_en text not null check(length(body_en) between 1 and 12000),
  active boolean not null default true,
  created_at timestamptz not null default now(),
  unique(org_id,id)
);
create table public.telesale_campaigns (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  name text not null check(length(btrim(name)) between 1 and 120),
  active boolean not null default true,
  script_id uuid,
  created_at timestamptz not null default now(),
  unique(org_id,id),
  foreign key(org_id,script_id) references public.telesale_scripts(org_id,id)
);
create table public.telesale_queue (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  campaign_id uuid,
  contact_id uuid not null,
  agent_id uuid not null,
  priority integer not null default 0 check(priority between 0 and 100),
  next_call_at timestamptz,
  done boolean not null default false,
  created_at timestamptz not null default now(),
  unique(org_id,id),
  foreign key(org_id,campaign_id) references public.telesale_campaigns(org_id,id),
  foreign key(org_id,contact_id) references public.contacts(org_id,id) on delete cascade,
  foreign key(org_id,agent_id) references public.memberships(org_id,user_id) on delete cascade
);
create index telesale_queue_agent_idx on public.telesale_queue(org_id,agent_id,done,priority desc,next_call_at,id);
create unique index telesale_queue_open_idx on public.telesale_queue(org_id,agent_id,contact_id) where not done;
create table public.telesale_calls (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  contact_id uuid,
  client_id uuid,
  deal_id uuid,
  queue_id uuid,
  agent_id uuid not null references auth.users(id),
  number text not null,
  direction text not null default 'outgoing' check(direction in ('incoming','outgoing')),
  started_at timestamptz not null default now(),
  ended_at timestamptz,
  outcome text check(outcome in ('answered','no_answer','busy','wrong_number','callback','interested','not_interested','sale','dnc')),
  consent text not null default 'pending' check(consent in ('pending','given','declined')),
  notes text not null default '' check(length(notes)<=8000),
  follow_up_at timestamptz,
  follow_up_activity_id uuid,
  created_at timestamptz not null default now(),
  unique(org_id,id),
  check(ended_at is null or (ended_at>=started_at and ended_at<=started_at+interval '4 hours')),
  check(outcome is null or ended_at is not null),
  check(outcome is distinct from 'callback' or (follow_up_at is not null and follow_up_at>=started_at)),
  foreign key(org_id,contact_id) references public.contacts(org_id,id) on delete set null(contact_id),
  foreign key(org_id,client_id) references public.clients(org_id,id) on delete set null(client_id),
  foreign key(org_id,deal_id) references public.deals(org_id,id) on delete set null(deal_id),
  foreign key(org_id,queue_id) references public.telesale_queue(org_id,id) on delete set null(queue_id),
  foreign key(org_id,follow_up_activity_id) references public.activities(org_id,id)
);
create index telesale_calls_agent_time_idx on public.telesale_calls(org_id,agent_id,started_at desc,id);
create index telesale_calls_number_time_idx on public.telesale_calls(org_id,number,started_at);
create table public.telesale_devices (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null,
  name text not null check(length(btrim(name)) between 1 and 120),
  token_hash text not null check(token_hash ~ '^[a-f0-9]{64}$'),
  expires_at timestamptz not null,
  revoked_at timestamptz,
  created_at timestamptz not null default now(),
  unique(org_id,id),
  check(expires_at>created_at and expires_at<=created_at+interval '365 days'),
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
create table public.telesale_recordings (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  call_id uuid not null,
  sha256 text not null check(sha256 ~ '^[a-f0-9]{64}$'),
  mime_type text not null check(mime_type in ('audio/wav','audio/mpeg','audio/mp4','audio/ogg','audio/aac','audio/flac')),
  size_bytes bigint not null check(size_bytes between 1 and 134217728),
  duration_seconds numeric not null check(duration_seconds>0 and duration_seconds<=14400),
  source text not null check(source in ('usb','pbx','manual')),
  device_id uuid,
  created_at timestamptz not null default now(),
  unique(org_id,id),
  unique(org_id,call_id,sha256),
  foreign key(org_id,call_id) references public.telesale_calls(org_id,id),
  foreign key(org_id,device_id) references public.telesale_devices(org_id,id) on delete set null(device_id)
);
create index telesale_recordings_retention_idx on public.telesale_recordings(org_id,created_at,id);
create table public.telesale_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  retention_days integer default 90 check(retention_days in (30,90,180,365))
);

do $$
declare target text;
begin
  foreach target in array array['telesale_scripts','telesale_campaigns','telesale_queue','telesale_calls','telesale_devices','telesale_recordings','telesale_settings'] loop
    execute format('alter table public.%I enable row level security',target);
    execute format('alter table public.%I force row level security',target);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',target);
    if target<>'telesale_settings' then
      execute format('create trigger guard_tenant_identity before update on public.%I for each row execute function private.guard_tenant_identity()',target);
    end if;
  end loop;
  foreach target in array array['telesale_scripts','telesale_campaigns','telesale_settings'] loop
    execute format('grant select,insert on public.%I to authenticated',target);
    execute format('create policy telesale_read on public.%I for select to authenticated using(private.telesale_enabled(org_id))',target);
    execute format('create policy telesale_insert on public.%I for insert to authenticated with check(private.is_org_member(org_id) and private.is_org_staff(org_id))',target);
    execute format('create policy telesale_update on public.%I for update to authenticated using(private.is_org_member(org_id) and private.is_org_staff(org_id)) with check(private.is_org_member(org_id) and private.is_org_staff(org_id))',target);
  end loop;
  foreach target in array array['telesale_queue','telesale_calls'] loop
    execute format('grant select,insert on public.%I to authenticated',target);
    execute format('create policy telesale_read on public.%I for select to authenticated using(private.telesale_actor(org_id,agent_id))',target);
    execute format('create policy telesale_insert on public.%I for insert to authenticated with check(private.telesale_actor(org_id,agent_id))',target);
    execute format('create policy telesale_update on public.%I for update to authenticated using(private.telesale_actor(org_id,agent_id)) with check(private.telesale_actor(org_id,agent_id))',target);
  end loop;
end $$;
grant update(name,body_th,body_en,active) on public.telesale_scripts to authenticated;
grant update(name,script_id,active) on public.telesale_campaigns to authenticated;
grant update(retention_days) on public.telesale_settings to authenticated;
grant update(campaign_id,agent_id,priority,next_call_at,done) on public.telesale_queue to authenticated;
grant update(contact_id,client_id,deal_id,ended_at,outcome,consent,notes,follow_up_at) on public.telesale_calls to authenticated;
grant select(id,org_id,user_id,name,expires_at,revoked_at,created_at) on public.telesale_devices to authenticated;
grant insert(id,org_id,user_id,name,token_hash,expires_at) on public.telesale_devices to authenticated;
grant update(revoked_at) on public.telesale_devices to authenticated;
create policy telesale_devices_read on public.telesale_devices for select to authenticated using(private.telesale_actor(org_id,user_id));
create policy telesale_devices_insert on public.telesale_devices for insert to authenticated with check(private.is_org_member(org_id) and private.is_org_staff(org_id));
create policy telesale_devices_revoke on public.telesale_devices for update to authenticated using(private.is_org_member(org_id) and private.is_org_staff(org_id) and revoked_at is null) with check(private.is_org_member(org_id) and private.is_org_staff(org_id) and revoked_at is not null);
grant select,insert,delete on public.telesale_recordings to authenticated;
create policy telesale_recordings_read on public.telesale_recordings for select to authenticated using(private.telesale_enabled(org_id) and exists(select 1 from public.telesale_calls c where c.org_id=telesale_recordings.org_id and c.id=telesale_recordings.call_id and private.telesale_actor(c.org_id,c.agent_id)));
create policy telesale_recordings_insert on public.telesale_recordings for insert to authenticated with check(private.telesale_enabled(org_id) and exists(select 1 from public.telesale_calls c where c.org_id=telesale_recordings.org_id and c.id=telesale_recordings.call_id and c.consent='given' and private.telesale_actor(c.org_id,c.agent_id)));
create policy telesale_recordings_delete on public.telesale_recordings for delete to authenticated using(private.telesale_enabled(org_id) and exists(select 1 from public.telesale_calls c where c.org_id=telesale_recordings.org_id and c.id=telesale_recordings.call_id and private.telesale_actor(c.org_id,c.agent_id)));

create function private.guard_telesale_contact()
returns trigger language plpgsql set search_path='' as $$
begin
  if (new.lead_status,new.do_not_call) is distinct from (old.lead_status,old.do_not_call) then
    if not private.telesale_enabled(new.org_id) then raise exception 'Telesale role required' using errcode='42501'; end if;
    if old.do_not_call and not new.do_not_call and not private.is_org_staff(new.org_id) then
      raise exception 'Only workspace administrators may clear do-not-call' using errcode='42501';
    end if;
  end if;
  return new;
end;
$$;
create trigger guard_telesale_contact before update on public.contacts for each row execute function private.guard_telesale_contact();

create function private.guard_telesale_queue()
returns trigger language plpgsql set search_path='' as $$
begin
  if not private.telesale_assignee(new.org_id,new.agent_id) then
    raise exception 'Telesale agent unavailable in workspace' using errcode='23514';
  end if;
  if not new.done and exists(select 1 from public.contacts where org_id=new.org_id and id=new.contact_id and (do_not_call or private.telesale_number(phone) is null)) then
    raise exception 'Contact is do-not-call or has no callable number' using errcode='23514';
  end if;
  if tg_op='UPDATE' and new.agent_id is distinct from old.agent_id and not private.is_org_staff(new.org_id) then
    raise exception 'Only workspace administrators may reassign a queue' using errcode='42501';
  end if;
  return new;
end;
$$;
create trigger guard_telesale_queue before insert or update on public.telesale_queue for each row execute function private.guard_telesale_queue();

create function private.guard_telesale_call()
returns trigger language plpgsql set search_path='' as $$
declare contact public.contacts; queued public.telesale_queue; activity uuid;
  schedule_changed boolean:=true; outcome_changed boolean:=true; target_changed boolean:=true;
begin
  if not private.telesale_actor(new.org_id,new.agent_id) then raise exception 'Telesale call unavailable' using errcode='42501'; end if;
  if tg_op='INSERT' then
    if not private.telesale_assignee(new.org_id,new.agent_id) then
      raise exception 'Telesale agent unavailable in workspace' using errcode='23514';
    end if;
    if new.follow_up_activity_id is not null then raise exception 'Follow-up link is managed by the call' using errcode='23514'; end if;
    new.created_at:=now();
  else
    if new.consent='pending' and old.consent<>'pending' then raise exception 'A consent decision cannot return to pending' using errcode='23514'; end if;
    schedule_changed:=(new.outcome,new.follow_up_at) is distinct from (old.outcome,old.follow_up_at);
    outcome_changed:=new.outcome is distinct from old.outcome;
    target_changed:=(new.contact_id,new.client_id,new.deal_id) is distinct from (old.contact_id,old.client_id,old.deal_id);
    if (new.agent_id,new.started_at,new.direction,new.number,new.created_at,new.follow_up_activity_id) is distinct from (old.agent_id,old.started_at,old.direction,old.number,old.created_at,old.follow_up_activity_id) then
      raise exception 'Call provenance is immutable' using errcode='23514';
    end if;
    if new.consent<>'given' and exists(select 1 from public.telesale_recordings where org_id=new.org_id and call_id=new.id) then
      raise exception 'Delete recordings before withdrawing consent' using errcode='23514';
    end if;
  end if;
  new.number:=private.telesale_number(new.number);
  if new.number is null then raise exception 'Invalid call number' using errcode='23514'; end if;
  if new.outcome='dnc' and new.contact_id is null then
    raise exception 'Create or link a lead before marking do-not-call' using errcode='23514';
  end if;
  if new.contact_id is not null then
    select * into contact from public.contacts where org_id=new.org_id and id=new.contact_id for update;
    if not found then raise exception 'Contact unavailable in workspace' using errcode='23514'; end if;
    if (tg_op='INSERT' or new.contact_id is distinct from old.contact_id) and private.telesale_number(contact.phone) is distinct from new.number then
      raise exception 'Call number and contact phone must match' using errcode='23514';
    end if;
    if new.client_id is null then new.client_id:=contact.client_id; end if;
    if new.client_id<>contact.client_id then raise exception 'Call contact and client must match' using errcode='23514'; end if;
  end if;
  if new.deal_id is not null and not exists(select 1 from public.deals where org_id=new.org_id and id=new.deal_id and client_id=new.client_id) then
    raise exception 'Call deal and client must match' using errcode='23514';
  end if;
  if new.queue_id is not null and (tg_op='INSERT' or new.contact_id is distinct from old.contact_id) then
    select * into queued from public.telesale_queue where org_id=new.org_id and id=new.queue_id;
    if not found or (tg_op='INSERT' and queued.agent_id<>new.agent_id) or queued.contact_id is distinct from new.contact_id then
      raise exception 'Call queue and agent must match' using errcode='23514';
    end if;
  end if;
  if tg_op='INSERT' and new.direction='outgoing' and exists(select 1 from public.contacts where org_id=new.org_id and do_not_call and (id=new.contact_id or private.telesale_number(phone)=new.number)) then
    raise exception 'Number is do-not-call' using errcode='23514';
  end if;
  if new.outcome='callback' then
    if new.follow_up_at is null or new.follow_up_at<new.started_at then raise exception 'Callback time required' using errcode='23514'; end if;
    if new.follow_up_activity_id is null then
      insert into public.activities(org_id,client_id,deal_id,owner,type,due_date,body)
        values(new.org_id,new.client_id,new.deal_id,new.agent_id,'follow_up',(new.follow_up_at at time zone 'Asia/Bangkok')::date,'ติดตามการโทร / Telesale callback') returning id into activity;
      new.follow_up_activity_id:=activity;
    elsif schedule_changed then
      update public.activities set due_date=(new.follow_up_at at time zone 'Asia/Bangkok')::date,done=false where org_id=new.org_id and id=new.follow_up_activity_id;
    end if;
    if target_changed and new.follow_up_activity_id is not null then
      update public.activities set client_id=new.client_id,deal_id=new.deal_id where org_id=new.org_id and id=new.follow_up_activity_id;
    end if;
  else
    new.follow_up_at:=null;
    if outcome_changed and new.follow_up_activity_id is not null then update public.activities set done=true where org_id=new.org_id and id=new.follow_up_activity_id; end if;
  end if;
  if new.outcome='dnc' and new.contact_id is not null and (outcome_changed or target_changed) then
    update public.contacts set do_not_call=true,lead_status='closed' where org_id=new.org_id and id=new.contact_id;
    update public.telesale_queue set done=true where org_id=new.org_id and contact_id=new.contact_id;
  elsif new.outcome is not null and new.contact_id is not null and (outcome_changed or target_changed) then
    update public.contacts set lead_status=case when new.outcome='sale' then 'converted' when new.outcome='interested' then 'qualified' when new.outcome='not_interested' then 'closed' else 'contacted' end
      where org_id=new.org_id and id=new.contact_id;
  end if;
  if new.queue_id is not null and new.outcome is not null and (schedule_changed or target_changed) then
    update public.telesale_queue set done=new.outcome<>'callback',next_call_at=new.follow_up_at where org_id=new.org_id and id=new.queue_id and agent_id=new.agent_id;
  end if;
  return new;
end;
$$;
create trigger guard_telesale_call before insert or update on public.telesale_calls for each row execute function private.guard_telesale_call();

create function private.telesale_device_allowed(target_org uuid,target_device uuid,target_agent uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select private.telesale_actor(target_org,target_agent) and exists(select 1 from public.telesale_devices
    where org_id=target_org and id=target_device and user_id=target_agent and revoked_at is null and expires_at>now());
$$;
revoke all on function private.telesale_device_allowed(uuid,uuid,uuid) from public,anon,service_role;
grant execute on function private.telesale_device_allowed(uuid,uuid,uuid) to authenticated;

create function private.guard_telesale_device()
returns trigger language plpgsql set search_path='' as $$
begin
  if not private.telesale_assignee(new.org_id,new.user_id) or new.expires_at<=now() then
    raise exception 'Active telesale agent and future expiry required' using errcode='23514';
  end if;
  return new;
end;
$$;
create trigger guard_telesale_device before insert on public.telesale_devices for each row execute function private.guard_telesale_device();

create function private.guard_telesale_recording()
returns trigger language plpgsql set search_path='' as $$
declare parent public.telesale_calls;
begin
  select * into parent from public.telesale_calls where org_id=new.org_id and id=new.call_id for update;
  if not found or parent.consent<>'given' or not private.telesale_actor(parent.org_id,parent.agent_id) then
    raise exception 'Recording requires explicit call consent' using errcode='42501';
  end if;
  if new.device_id is not null and not private.telesale_device_allowed(new.org_id,new.device_id,parent.agent_id) then
    raise exception 'Recording device unavailable' using errcode='42501';
  end if;
  return new;
end;
$$;
create trigger guard_telesale_recording before insert on public.telesale_recordings for each row execute function private.guard_telesale_recording();

create function private.audit_telesale_change()
returns trigger language plpgsql set search_path='' as $$
declare target_org uuid; target_id uuid;
begin
  if tg_op='DELETE' then target_org:=old.org_id; target_id:=old.id; else target_org:=new.org_id; target_id:=new.id; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(target_org,auth.uid(),case when tg_table_name='telesale_calls' then 'telesale_call' else 'telesale_recording' end,target_id,lower(tg_op),'BoomBigNose ERP telesale '||lower(tg_op));
  return null;
end;
$$;
create trigger audit_telesale_call after insert or update on public.telesale_calls for each row execute function private.audit_telesale_change();
create trigger audit_telesale_recording after insert or delete on public.telesale_recordings for each row execute function private.audit_telesale_change();

create function public.create_telesale_lead(p_org_id uuid,p_name text,p_number text,p_client_id uuid default null)
returns uuid language plpgsql security invoker set search_path='' as $$
declare client uuid:=p_client_id; contact uuid; matches integer; number text:=private.telesale_number(p_number);
begin
  if not private.telesale_enabled(p_org_id) then raise exception 'Telesale role required' using errcode='42501'; end if;
  if number is null or p_name is null or length(btrim(p_name)) not between 1 and 120 then raise exception 'Invalid lead input' using errcode='23514'; end if;
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(p_org_id::text||':telesale:'||number,0));
  select count(*) into matches from public.contacts where org_id=p_org_id and private.telesale_number(phone)=number and (client is null or client_id=client);
  if matches>1 then raise exception 'Several contacts match; select a client or resolve duplicate phone numbers' using errcode='23514'; end if;
  select id into contact from public.contacts where org_id=p_org_id and private.telesale_number(phone)=number and (client is null or client_id=client) order by created_at,id limit 1;
  if contact is not null then return contact; end if;
  if client is null then
    insert into public.clients(org_id,name,source,owner) values(p_org_id,btrim(p_name),'Telesale',auth.uid()) returning id into client;
  elsif not exists(select 1 from public.clients where org_id=p_org_id and id=client) then raise exception 'Client unavailable in workspace' using errcode='23514'; end if;
  insert into public.contacts(org_id,client_id,name,phone) values(p_org_id,client,btrim(p_name),number) returning id into contact;
  return contact;
end;
$$;
revoke all on function public.create_telesale_lead(uuid,text,text,uuid) from public,anon,service_role;
grant execute on function public.create_telesale_lead(uuid,text,text,uuid) to authenticated;

-- Device ingestion reads its verifier and call consent. It has no human session or write command grants.
do $$
begin
  if not exists(select 1 from pg_roles where rolname='telesale_ingest_reader') then
    create role telesale_ingest_reader nologin noinherit nobypassrls;
  end if;
  if exists(select 1 from pg_roles where rolname='telesale_ingest_reader' and (rolsuper or rolcanlogin or rolbypassrls or rolinherit or rolcreatedb or rolcreaterole))
    or exists(select 1 from pg_auth_members where member=(select oid from pg_roles where rolname='telesale_ingest_reader')) then
    raise exception 'Unsafe telesale ingestion database role';
  end if;
  if exists(select 1 from pg_roles where rolname='authenticator') then grant telesale_ingest_reader to authenticator; end if;
  if exists(select 1 from pg_roles where rolname='boombignose_rest') then grant telesale_ingest_reader to boombignose_rest; end if;
end $$;
grant usage on schema public,private,auth to telesale_ingest_reader;
grant execute on function auth.uid(),auth.jwt() to telesale_ingest_reader;
revoke all on public.telesale_scripts,public.telesale_campaigns,public.telesale_queue,public.telesale_calls,public.telesale_devices,public.telesale_recordings,public.telesale_settings from telesale_ingest_reader;
grant select(id,org_id,user_id,token_hash,expires_at,revoked_at) on public.telesale_devices to telesale_ingest_reader;
grant select(id,org_id,agent_id,number,direction,started_at,ended_at,consent) on public.telesale_calls to telesale_ingest_reader;
create function private.telesale_reader_allowed(target_org uuid,target_user uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select (select auth.jwt()->>'role')='telesale_ingest_reader'
    and (select auth.jwt()->>'org_id')=target_org::text and target_user=(select auth.uid())
    and private.is_org_member(target_org)
    and exists(select 1 from public.memberships where org_id=target_org and user_id=target_user and role in ('owner','admin','member'));
$$;
revoke all on function private.telesale_reader_allowed(uuid,uuid) from public,anon,authenticated,service_role;
grant execute on function private.telesale_reader_allowed(uuid,uuid) to telesale_ingest_reader;
create policy telesale_devices_ingest_read on public.telesale_devices for select to telesale_ingest_reader
  using(private.telesale_reader_allowed(org_id,user_id) and revoked_at is null and expires_at>now());
create policy telesale_calls_ingest_read on public.telesale_calls for select to telesale_ingest_reader
  using(private.telesale_reader_allowed(org_id,agent_id));
