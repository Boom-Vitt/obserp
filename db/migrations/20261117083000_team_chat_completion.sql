-- Team chat continuation. All commands use the session actor, never an actor supplied by a client.
alter table public.chat_messages
  add column revision integer not null default 0,
  add column edited_at timestamptz,
  add column deleted_at timestamptz,
  add column file_id uuid,
  add foreign key(org_id,file_id) references public.drive_files(org_id,id);
create index chat_messages_file_idx on public.chat_messages(org_id,file_id);
alter table public.chat_channel_members add column muted boolean not null default false;
grant update(muted) on public.chat_channel_members to authenticated;
alter table public.chat_channels add column topic text not null default '' check(length(topic)<=500),
  add column archived boolean not null default false;

create table public.chat_message_history (
  message_id uuid not null references public.chat_messages(id) on delete cascade,
  revision integer not null,
  org_id uuid not null,
  channel_id uuid not null,
  body text not null,
  mentions uuid[] not null,
  changed_at timestamptz not null default now(),
  primary key(message_id,revision),
  foreign key(org_id,channel_id) references public.chat_channels(org_id,id) on delete cascade
);
create index chat_history_channel_idx on public.chat_message_history(org_id,channel_id);
alter table public.chat_message_history enable row level security;
alter table public.chat_message_history force row level security;
revoke all on public.chat_message_history from public,anon,authenticated,service_role;
grant select on public.chat_message_history to authenticated;
create policy chat_history_read on public.chat_message_history for select to authenticated
  using(channel_id in (select private.chat_channel_ids()));

create function public.chat_revise_message(p_message_id uuid,p_revision integer,p_body text,p_delete boolean default false,p_mention_ids uuid[] default '{}')
returns void language plpgsql security definer set search_path='' as $$
declare m public.chat_messages;
begin
  select * into m from public.chat_messages where id=p_message_id for update;
  if not found or not private.chat_member(m.channel_id) or m.author_id is distinct from auth.uid() then
    raise exception 'Message access denied' using errcode='42501';
  end if;
  if exists(select 1 from public.chat_channels where id=m.channel_id and archived) then raise exception 'Channel is archived' using errcode='23514'; end if;
  if m.deleted_at is not null or m.revision is distinct from p_revision then
    raise exception 'Message changed; reload before editing' using errcode='40001';
  end if;
  if p_delete is null or (not p_delete and (p_body is null or length(btrim(p_body)) not between 1 and 4000)) then
    raise exception 'Invalid message' using errcode='23514';
  end if;
  if cardinality(p_mention_ids)>50 then raise exception 'Too many mentions' using errcode='23514'; end if;
  insert into public.chat_message_history(message_id,revision,org_id,channel_id,body,mentions)
    values(m.id,m.revision,m.org_id,m.channel_id,m.body,m.mentions);
  update public.chat_messages set body=case when p_delete then '[deleted]' else btrim(p_body) end,
    mentions=case when p_delete then '{}'::uuid[] else coalesce((select array_agg(cm.user_id) from public.chat_channel_members cm where cm.channel_id=m.channel_id and cm.user_id=any(p_mention_ids)),'{}') end,
    file_id=case when p_delete then null else m.file_id end,
    deleted_at=case when p_delete then now() end,edited_at=now(),revision=m.revision+1 where id=m.id;
  update public.chat_channels set activity_seq=activity_seq+1 where id=m.channel_id;
end;
$$;
revoke all on function public.chat_revise_message(uuid,integer,text,boolean,uuid[]) from public,anon,service_role;
grant execute on function public.chat_revise_message(uuid,integer,text,boolean,uuid[]) to authenticated;

-- Discovery deliberately returns no private activity counter or membership information.
drop policy chat_channels_read on public.chat_channels;
create policy chat_channels_read on public.chat_channels for select to authenticated
  using(id in (select private.chat_channel_ids()));
create function public.chat_discover(p_org_id uuid)
returns table(id uuid,name text) language sql stable security definer set search_path='' as $$
  select c.id,c.name from public.chat_channels c where c.org_id=p_org_id and c.kind='public' and not c.archived
    and private.is_org_member(p_org_id) and 'chat:access'=any(public.my_permissions(p_org_id))
    and not private.chat_member(c.id) order by c.name,c.id limit 500;
$$;
revoke all on function public.chat_discover(uuid) from public,anon,service_role;
grant execute on function public.chat_discover(uuid) to authenticated;

create table public.chat_typing (
  org_id uuid not null,
  channel_id uuid not null,
  user_id uuid not null,
  expires_at timestamptz not null,
  primary key(channel_id,user_id),
  foreign key(channel_id,user_id) references public.chat_channel_members(channel_id,user_id) on delete cascade,
  foreign key(org_id,channel_id) references public.chat_channels(org_id,id) on delete cascade
);
create index chat_typing_channel_fk_idx on public.chat_typing(org_id,channel_id);
alter table public.chat_typing enable row level security;
alter table public.chat_typing force row level security;
revoke all on public.chat_typing from public,anon,authenticated,service_role;
grant select on public.chat_typing to authenticated;
create policy chat_typing_read on public.chat_typing for select to authenticated
  using(expires_at>now() and channel_id in (select private.chat_channel_ids()));
create function public.chat_set_typing(p_channel_id uuid,p_typing boolean)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.chat_member(p_channel_id) then raise exception 'Channel access denied' using errcode='42501'; end if;
  if p_typing then
    insert into public.chat_typing(org_id,channel_id,user_id,expires_at)
      select org_id,id,auth.uid(),clock_timestamp()+interval '6 seconds' from public.chat_channels where id=p_channel_id and not archived
      on conflict(channel_id,user_id) do update set expires_at=excluded.expires_at;
  else
    delete from public.chat_typing where channel_id=p_channel_id and user_id=auth.uid();
  end if;
end;
$$;
revoke all on function public.chat_set_typing(uuid,boolean) from public,anon,service_role;
grant execute on function public.chat_set_typing(uuid,boolean) to authenticated;

create index chat_messages_text_idx on public.chat_messages using gin(to_tsvector('english',body)) where deleted_at is null;
-- shortcut: Thai substring search scans visible messages; add a trigram index when the native bundle includes that extension.
create function public.chat_search(p_org_id uuid,p_query text,p_before timestamptz default null,p_before_id uuid default null)
returns setof public.chat_messages language sql stable security invoker set search_path='' as $$
  select m.* from public.chat_messages m where m.org_id=p_org_id and m.deleted_at is null
    and length(btrim(p_query)) between 2 and 200 and (p_before is null or (m.created_at,m.id)<(p_before,p_before_id))
    and (to_tsvector('english',m.body) @@ websearch_to_tsquery('english',left(p_query,200))
      or m.body ilike '%'||replace(replace(replace(btrim(p_query),'\','\\'),'%','\%'),'_','\_')||'%')
    order by m.created_at desc,m.id desc limit 50;
$$;
revoke all on function public.chat_search(uuid,text,timestamptz,uuid) from public,anon,service_role;
grant execute on function public.chat_search(uuid,text,timestamptz,uuid) to authenticated;

-- Only the file owner may publish it to a conversation. Access follows live channel membership.
grant insert(file_id) on public.chat_messages to authenticated;
create or replace function private.chat_message_guard()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  if exists(select 1 from public.chat_channels where id=new.channel_id and archived) then
    raise exception 'Channel is archived' using errcode='23514';
  end if;
  if new.parent_id is not null and not exists(select 1 from public.chat_messages p
    where p.channel_id=new.channel_id and p.id=new.parent_id and p.parent_id is null) then
    raise exception 'A reply must attach to a top-level message' using errcode='23514';
  end if;
  if new.file_id is not null and not exists(select 1 from public.drive_files f where f.org_id=new.org_id
    and f.id=new.file_id and f.created_by=auth.uid() and f.trashed_at is null
    and not private.drive_folder_trashed(f.org_id,f.folder_id)) then
    raise exception 'Only your available drive files can be shared' using errcode='42501';
  end if;
  new.mentions:=coalesce((select array_agg(m.user_id) from public.chat_channel_members m
    where m.channel_id=new.channel_id and m.user_id=any(new.mentions)),'{}');
  return new;
end;
$$;
create or replace function private.drive_item_level(target_org uuid,parent_folder uuid,creator uuid,item_folder uuid,item_file uuid)
returns integer language sql stable security definer set search_path='' as $$
  select case when not private.is_org_member(target_org) then 0
    when private.is_org_staff(target_org) or creator=auth.uid() then 3
    else greatest(private.drive_share_level(target_org,item_folder,item_file),private.drive_folder_level(target_org,parent_folder),
      case when exists(select 1 from public.chat_messages m join public.chat_channel_members cm on cm.channel_id=m.channel_id
        where m.org_id=target_org and m.file_id=item_file and m.deleted_at is null and cm.user_id=auth.uid()
          and 'chat:access'=any(public.my_permissions(target_org))) then 1 else 0 end)
  end;
$$;

create function public.chat_manage_channel(p_channel_id uuid,p_name text,p_topic text,p_archived boolean,p_remove_user uuid default null)
returns void language plpgsql security definer set search_path='' as $$
declare c public.chat_channels;
begin
  select * into c from public.chat_channels where id=p_channel_id for update;
  if not found or not private.chat_member(c.id) or (c.created_by is distinct from auth.uid() and not private.is_org_staff(c.org_id)) then
    raise exception 'Channel management denied' using errcode='42501';
  end if;
  if c.kind='dm' or p_archived is null or p_topic is null or length(p_topic)>500 or p_name is null or length(btrim(p_name)) not between 1 and 80 then
    raise exception 'Invalid channel settings' using errcode='23514';
  end if;
  update public.chat_channels set name=btrim(p_name),topic=p_topic,archived=p_archived,activity_seq=activity_seq+1 where id=c.id;
  if p_remove_user is not null then
    if p_remove_user=c.created_by then raise exception 'The creator cannot be removed' using errcode='23514'; end if;
    delete from public.chat_channel_members where channel_id=c.id and user_id=p_remove_user;
  end if;
end;
$$;
revoke all on function public.chat_manage_channel(uuid,text,text,boolean,uuid) from public,anon,service_role;
grant execute on function public.chat_manage_channel(uuid,text,text,boolean,uuid) to authenticated;

alter table public.notifications drop constraint notifications_event_check;
alter table public.notifications add constraint notifications_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message'));
alter table public.notification_preferences drop constraint notification_preferences_event_check;
alter table public.notification_preferences add constraint notification_preferences_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message'));
alter table private.mobile_push_deliveries drop constraint mobile_push_deliveries_event_check;
alter table private.mobile_push_deliveries add constraint mobile_push_deliveries_event_check
  check(event in ('approval_requested','agent_completed','ocr_completed','chat_message'));

create or replace function private.mobile_push_allowed(p_org uuid,p_user uuid,p_event text)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships m where m.org_id=p_org and m.user_id=p_user
    and m.deactivated_at is null and (p_event<>'approval_requested' or m.role in ('owner','admin')))
    and exists(select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
      where u.org_id=p_org and u.user_id=p_user and r.permission_key='notifications:access')
    and exists(select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
      where u.org_id=p_org and u.user_id=p_user and r.permission_key=case
        when p_event='chat_message' then 'chat:access' when p_event='ocr_completed' then 'documents:access' else 'assistant:access' end)
    and p_event in ('approval_requested','agent_completed','ocr_completed','chat_message');
$$;
create function private.notify_chat_message()
returns trigger language plpgsql security definer set search_path='' as $$
declare recipient uuid;
begin
  for recipient in select user_id from public.chat_channel_members where channel_id=new.channel_id and not muted and user_id<>new.author_id loop
    if private.mobile_push_allowed(new.org_id,recipient,'chat_message') then
      perform private.notify(new.org_id,recipient,new.author_id,'chat_message','New team message. Open chat to read it.','/chat?c='||new.channel_id);
      insert into private.mobile_push_deliveries(device_id,event,source_key)
        select d.id,'chat_message',new.id::text from private.mobile_push_devices d join public.notification_preferences p
          on p.org_id=d.org_id and p.user_id=d.user_id and p.event='chat_message' and p.push
        where d.org_id=new.org_id and d.user_id=recipient on conflict do nothing;
    end if;
  end loop;
  return null;
end;
$$;
revoke all on function private.notify_chat_message() from public,anon,authenticated,service_role;
create trigger notify_chat_message after insert on public.chat_messages for each row execute function private.notify_chat_message();

create or replace function public.claim_mobile_push()
returns table(id uuid,lease_token uuid,device_token text,language text,event text)
language plpgsql security definer set search_path='' as $$
begin
  delete from private.mobile_push_deliveries q using private.mobile_push_devices d
    where q.device_id=d.id and ((q.available_at<=now() and (q.expires_at<=now() or q.attempts>=5))
      or not private.mobile_push_allowed(d.org_id,d.user_id,q.event)
      or not exists(select 1 from public.notification_preferences p where p.org_id=d.org_id and p.user_id=d.user_id and p.event=q.event and p.push)
      or (q.event='chat_message' and not exists(select 1 from public.chat_messages m join public.chat_channel_members cm on cm.channel_id=m.channel_id
        where m.id::text=q.source_key and m.org_id=d.org_id and m.deleted_at is null and cm.user_id=d.user_id and not cm.muted)));
  return query with due as (select q.id from private.mobile_push_deliveries q where q.available_at<=now()
    order by q.available_at,q.id for update skip locked limit 10),
    leased as (update private.mobile_push_deliveries q set attempts=q.attempts+1,available_at=now()+interval '2 minutes',lease_token=gen_random_uuid()
      from due where q.id=due.id returning q.*)
    select q.id,q.lease_token,d.device_token,d.language,q.event from leased q join private.mobile_push_devices d on d.id=q.device_id;
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname like 'chat\_%'
on conflict do nothing;

-- The live payload carries settings so mute changes apply without reloading a tab.
drop function public.chat_overview(uuid);
create function public.chat_overview(p_org_id uuid)
returns table(channel_id uuid,kind text,name text,activity_seq bigint,member_count integer,unread_count integer,mention_count integer,muted boolean,topic text,archived boolean,created_by uuid,latest_message_id uuid,latest_message_at timestamptz)
language sql stable security invoker set search_path='' as $$
  select c.id,c.kind,c.name,c.activity_seq,
    (select count(*)::integer from public.chat_channel_members x where x.channel_id=me.channel_id),
    n.unread_count,n.mention_count,me.muted,c.topic,c.archived,c.created_by,
    (select x.id from public.chat_messages x where x.channel_id=me.channel_id and x.author_id is distinct from me.user_id and x.deleted_at is null order by x.created_at desc,x.id desc limit 1),
    (select x.created_at from public.chat_messages x where x.channel_id=me.channel_id and x.author_id is distinct from me.user_id and x.deleted_at is null order by x.created_at desc,x.id desc limit 1)
  from public.chat_channel_members me join public.chat_channels c on c.org_id=me.org_id and c.id=me.channel_id
  cross join lateral (
    select count(*)::integer unread_count,(count(*) filter(where m.mentions @> array[me.user_id]))::integer mention_count
    from (select x.mentions from public.chat_messages x where x.org_id=me.org_id and x.channel_id=me.channel_id
      and x.created_at>me.last_read_at and x.author_id is distinct from me.user_id and x.deleted_at is null
      order by x.created_at desc limit 100) m
  ) n where me.org_id=p_org_id and me.user_id=(select auth.uid()) order by c.created_at,c.id;
$$;
revoke all on function public.chat_overview(uuid) from public,anon,service_role;
grant execute on function public.chat_overview(uuid) to authenticated;

-- Reuse this database gate for tables and commands, including direct API clients.
create or replace function private.chat_channel_ids()
returns setof uuid language sql stable security definer set search_path='' as $$
  select m.channel_id from public.chat_channel_members m where m.user_id=auth.uid()
    and private.is_org_member(m.org_id) and 'chat:access'=any(public.my_permissions(m.org_id));
$$;
create function private.chat_channel_access_guard()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_member(new.org_id) or not ('chat:access'=any(public.my_permissions(new.org_id))) then
    raise exception 'Chat access denied' using errcode='42501';
  end if;
  return new;
end;
$$;
revoke all on function private.chat_channel_access_guard() from public,anon,authenticated,service_role;
create trigger chat_channel_access_guard before insert on public.chat_channels for each row execute function private.chat_channel_access_guard();
create function private.chat_reaction_guard()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  if exists(select 1 from public.chat_channels where id=new.channel_id and archived)
    or exists(select 1 from public.chat_messages where id=new.message_id and deleted_at is not null) then
    raise exception 'Message is read only' using errcode='23514';
  end if;
  return new;
end;
$$;
revoke all on function private.chat_reaction_guard() from public,anon,authenticated,service_role;
create trigger chat_reaction_guard before insert on public.chat_reactions for each row execute function private.chat_reaction_guard();

drop policy chat_members_add on public.chat_channel_members;
create policy chat_members_add on public.chat_channel_members for insert to authenticated
  with check(private.is_org_member(org_id) and 'chat:access'=any(public.my_permissions(org_id))
    and not exists(select 1 from public.chat_channels c where c.id=channel_id and c.archived)
    and case private.chat_channel_kind(channel_id)
      when 'public' then user_id=auth.uid() or private.chat_member(channel_id)
      when 'private' then private.chat_member(channel_id)
      when 'group' then private.chat_member(channel_id)
      else false end);

create function private.chat_membership_guard()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  if exists(select 1 from public.chat_channels c where c.id=new.channel_id and c.archived) then
    raise exception 'Channel is archived' using errcode='23514';
  end if;
  return new;
end;
$$;
revoke all on function private.chat_membership_guard() from public,anon,authenticated,service_role;
create trigger chat_membership_guard before insert on public.chat_channel_members for each row execute function private.chat_membership_guard();
