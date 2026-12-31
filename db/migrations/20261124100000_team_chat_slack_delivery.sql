-- Team chat: scheduled messages, reminders, @channel/@here, a per-channel notification
-- level and the exact read position. Additive only; every command uses the session actor.

-- @channel and @here. `broadcast` is what the author asked for; `broadcast_ids` is the snapshot
-- of who it reached when it was sent (every other member, or the ones online at that moment).
-- Those members count as mentioned. The snapshot is kept apart from `mentions`, so it is not
-- bounded by the 50-mention limit and an edit of the text keeps it.
-- ponytail: one uuid per reached member on each broadcast message; move to a table if channels pass a few thousand members.
alter table public.chat_messages
  add column broadcast text check(broadcast in ('channel','here')),
  add column broadcast_ids uuid[] not null default '{}';
grant insert(broadcast) on public.chat_messages to authenticated;

-- Notification level per member. `muted` stays and always equals (notify='none').
alter table public.chat_channel_members
  add column notify text not null default 'all' check(notify in ('all','mentions','none'));
update public.chat_channel_members set notify='none' where muted;
grant update(notify) on public.chat_channel_members to authenticated;
create function private.chat_notify_sync()
returns trigger language plpgsql set search_path='' as $$
begin
  if new.notify is distinct from old.notify then new.muted:=new.notify='none';
  elsif new.muted is distinct from old.muted then new.notify:=case when new.muted then 'none' else 'all' end;
  end if;
  return new;
end;
$$;
revoke all on function private.chat_notify_sync() from public,anon,authenticated,service_role;
create trigger chat_notify_sync before update of muted,notify on public.chat_channel_members
  for each row execute function private.chat_notify_sync();

create function private.chat_file_shareable(p_org uuid,p_file uuid,p_user uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.drive_files f where f.org_id=p_org and f.id=p_file and f.created_by=p_user
    and f.trashed_at is null and not private.drive_folder_trashed(f.org_id,f.folder_id));
$$;
revoke all on function private.chat_file_shareable(uuid,uuid,uuid) from public,anon,authenticated,service_role;

-- What a direct send checks through the session, for a message delivered on the author's behalf.
create function private.chat_can_post(p_org uuid,p_channel uuid,p_user uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.chat_channel_members m where m.org_id=p_org and m.channel_id=p_channel and m.user_id=p_user)
    and exists(select 1 from public.memberships m where m.org_id=p_org and m.user_id=p_user and m.deactivated_at is null)
    and exists(select 1 from public.user_roles u join public.role_permissions r on r.role_key=u.role_key
      where u.org_id=p_org and u.user_id=p_user and r.permission_key='chat:access');
$$;
revoke all on function private.chat_can_post(uuid,uuid,uuid) from public,anon,authenticated,service_role;

-- The file must belong to the author. A direct insert still has to pass the policy that the
-- author is the signed-in person, so this is the same rule as before for it.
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
  if new.file_id is not null and not private.chat_file_shareable(new.org_id,new.file_id,new.author_id) then
    raise exception 'Only your available drive files can be shared' using errcode='42501';
  end if;
  new.mentions:=coalesce((select array_agg(m.user_id) from public.chat_channel_members m
    where m.channel_id=new.channel_id and m.user_id=any(new.mentions)),'{}');
  -- Online means seen within two minutes, the same window as ONLINE_MS in lib/chat/model.ts.
  new.broadcast_ids:=case when new.broadcast is null then '{}' else coalesce((select array_agg(m.user_id)
    from public.chat_channel_members m where m.channel_id=new.channel_id and m.user_id is distinct from new.author_id
      and (new.broadcast='channel' or exists(select 1 from public.chat_presence p
        where p.org_id=m.org_id and p.user_id=m.user_id and p.last_seen_at>now()-interval '2 minutes'))),'{}') end;
  return new;
end;
$$;

-- 'all' is notified of every message, 'mentions' only when mentioned or reached by a broadcast,
-- 'none' (muted) never, the same as a muted member is not notified of an ordinary mention.
create or replace function private.notify_chat_message()
returns trigger language plpgsql security definer set search_path='' as $$
declare recipient uuid;
begin
  for recipient in select user_id from public.chat_channel_members where channel_id=new.channel_id and not muted and user_id<>new.author_id
    and (notify='all' or (notify='mentions' and (new.mentions @> array[user_id] or new.broadcast_ids @> array[user_id]))) loop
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

-- Scheduled messages ("send later"). A row is private to its author. It is written only by the
-- commands below; the author cancels by deleting it. A delivered row is removed in the
-- transaction that posts the message, so it is sent once; one that could not be sent stays as 'failed'.
create table public.chat_scheduled_messages (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  channel_id uuid not null,
  parent_id uuid,
  author_id uuid not null references auth.users(id) on delete cascade,
  body text not null check(length(btrim(body)) between 1 and 4000),
  mentions uuid[] not null default '{}' check(cardinality(mentions)<=50),
  broadcast text check(broadcast in ('channel','here')),
  -- Checked when the message is sent, like a direct send; not a foreign key, so deleting the file is never blocked.
  file_id uuid,
  send_at timestamptz not null,
  status text not null default 'pending' check(status in ('pending','failed')),
  created_at timestamptz not null default now(),
  foreign key(org_id,channel_id) references public.chat_channels(org_id,id) on delete cascade,
  foreign key(channel_id,parent_id) references public.chat_messages(channel_id,id) on delete cascade,
  foreign key(org_id,author_id) references public.memberships(org_id,user_id) on delete cascade
);
create index chat_scheduled_due_idx on public.chat_scheduled_messages(org_id,send_at) where status='pending';
create index chat_scheduled_channel_idx on public.chat_scheduled_messages(org_id,channel_id);
create index chat_scheduled_parent_idx on public.chat_scheduled_messages(channel_id,parent_id);
create index chat_scheduled_author_idx on public.chat_scheduled_messages(author_id,send_at);
create index chat_scheduled_membership_idx on public.chat_scheduled_messages(org_id,author_id);
alter table public.chat_scheduled_messages enable row level security;
alter table public.chat_scheduled_messages force row level security;
revoke all on public.chat_scheduled_messages from public,anon,authenticated,service_role;
grant select,delete on public.chat_scheduled_messages to authenticated;
create policy chat_scheduled_read on public.chat_scheduled_messages for select to authenticated
  using(author_id=(select auth.uid()) and private.is_org_member(org_id));
create policy chat_scheduled_cancel on public.chat_scheduled_messages for delete to authenticated
  using(author_id=(select auth.uid()) and private.is_org_member(org_id));

create function public.chat_schedule_message(p_channel_id uuid,p_body text,p_send_at timestamptz,p_mention_ids uuid[] default '{}',p_parent_id uuid default null,p_file_id uuid default null,p_broadcast text default null)
returns uuid language plpgsql security definer set search_path='' as $$
declare c public.chat_channels; created uuid;
begin
  select * into c from public.chat_channels where id=p_channel_id;
  if not found or auth.uid() is null or not private.chat_member(c.id) then
    raise exception 'Channel access denied' using errcode='42501';
  end if;
  if c.archived then raise exception 'Channel is archived' using errcode='23514'; end if;
  if p_send_at is null or p_send_at<=now() or p_send_at>now()+interval '1 year' then
    raise exception 'Choose a time in the coming year' using errcode='23514';
  end if;
  if p_parent_id is not null and not exists(select 1 from public.chat_messages p
    where p.channel_id=c.id and p.id=p_parent_id and p.parent_id is null) then
    raise exception 'A reply must attach to a top-level message' using errcode='23514';
  end if;
  if p_file_id is not null and not private.chat_file_shareable(c.org_id,p_file_id,auth.uid()) then
    raise exception 'Only your available drive files can be shared' using errcode='42501';
  end if;
  if (select count(*) from public.chat_scheduled_messages where org_id=c.org_id and author_id=auth.uid())>=100 then
    raise exception 'Too many scheduled messages' using errcode='23514';
  end if;
  insert into public.chat_scheduled_messages(org_id,channel_id,parent_id,author_id,body,mentions,broadcast,file_id,send_at)
    values(c.org_id,c.id,p_parent_id,auth.uid(),btrim(p_body),coalesce(p_mention_ids,'{}'),p_broadcast,p_file_id,p_send_at)
    returning id into created;
  return created;
end;
$$;
revoke all on function public.chat_schedule_message(uuid,text,timestamptz,uuid[],uuid,uuid,text) from public,anon,service_role;
grant execute on function public.chat_schedule_message(uuid,text,timestamptz,uuid[],uuid,uuid,text) to authenticated;

-- Replaces the text, mentions, broadcast and time of the caller's own row; a failed one is queued again.
create function public.chat_reschedule_message(p_id uuid,p_body text,p_send_at timestamptz,p_mention_ids uuid[] default '{}',p_broadcast text default null)
returns void language plpgsql security definer set search_path='' as $$
declare s public.chat_scheduled_messages;
begin
  select * into s from public.chat_scheduled_messages where id=p_id for update;
  if not found or s.author_id is distinct from auth.uid() or not private.chat_member(s.channel_id) then
    raise exception 'Scheduled message access denied' using errcode='42501';
  end if;
  if p_send_at is null or p_send_at<=now() or p_send_at>now()+interval '1 year' then
    raise exception 'Choose a time in the coming year' using errcode='23514';
  end if;
  update public.chat_scheduled_messages set body=btrim(p_body),mentions=coalesce(p_mention_ids,'{}'),
    broadcast=p_broadcast,send_at=p_send_at,status='pending' where id=s.id;
end;
$$;
revoke all on function public.chat_reschedule_message(uuid,text,timestamptz,uuid[],text) from public,anon,service_role;
grant execute on function public.chat_reschedule_message(uuid,text,timestamptz,uuid[],text) to authenticated;

-- Reminders ("remind me about this message"): private rows the owner adds and removes directly.
-- ponytail: no cap on reminders per person; add one in a command if the table is ever abused.
create table public.chat_reminders (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  channel_id uuid not null,
  message_id uuid not null,
  user_id uuid not null references auth.users(id) on delete cascade,
  remind_at timestamptz not null,
  created_at timestamptz not null default now(),
  foreign key(org_id,channel_id) references public.chat_channels(org_id,id) on delete cascade,
  foreign key(channel_id,message_id) references public.chat_messages(channel_id,id) on delete cascade
);
create index chat_reminders_due_idx on public.chat_reminders(org_id,remind_at);
create index chat_reminders_channel_idx on public.chat_reminders(org_id,channel_id);
create index chat_reminders_message_idx on public.chat_reminders(channel_id,message_id);
create index chat_reminders_user_idx on public.chat_reminders(user_id,remind_at);
alter table public.chat_reminders enable row level security;
alter table public.chat_reminders force row level security;
revoke all on public.chat_reminders from public,anon,authenticated,service_role;
grant select,delete on public.chat_reminders to authenticated;
grant insert(org_id,channel_id,message_id,user_id,remind_at) on public.chat_reminders to authenticated;
create policy chat_reminders_read on public.chat_reminders for select to authenticated
  using(user_id=(select auth.uid()) and private.is_org_member(org_id));
create policy chat_reminders_add on public.chat_reminders for insert to authenticated
  with check(private.chat_member(channel_id) and user_id=(select auth.uid()));
create policy chat_reminders_remove on public.chat_reminders for delete to authenticated
  using(user_id=(select auth.uid()) and private.is_org_member(org_id));

-- Posts the workspace's due scheduled messages as their authors and raises its due reminders.
-- Any signed-in chat member's open chat calls it on a timer, for the whole workspace; nothing runs
-- while nobody has chat open, and the next person to open it delivers what is overdue.
-- Rows are locked and removed in the same transaction as their effect, so each fires once.
create function public.chat_deliver_due(p_org_id uuid)
returns integer language plpgsql security definer set search_path='' as $$
declare s public.chat_scheduled_messages; r public.chat_reminders; done integer:=0;
begin
  if auth.uid() is null or not private.is_org_member(p_org_id) or not ('chat:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Chat access denied' using errcode='42501';
  end if;
  -- ponytail: 20 messages and 50 reminders per call; the caller's next tick takes the rest.
  for s in select * from public.chat_scheduled_messages where org_id=p_org_id and status='pending' and send_at<=now()
    order by send_at,id limit 20 for update skip locked loop
    begin
      if not private.chat_can_post(s.org_id,s.channel_id,s.author_id) then
        raise exception 'Channel access denied' using errcode='42501';
      end if;
      -- The wall clock, so messages delivered together keep their order.
      insert into public.chat_messages(org_id,channel_id,parent_id,author_id,body,mentions,file_id,broadcast,created_at)
        values(s.org_id,s.channel_id,s.parent_id,s.author_id,s.body,s.mentions,s.file_id,s.broadcast,clock_timestamp());
      delete from public.chat_scheduled_messages where id=s.id;
      done:=done+1;
    exception when others then
      update public.chat_scheduled_messages set status='failed' where id=s.id;
    end;
  end loop;
  for r in select * from public.chat_reminders where org_id=p_org_id and remind_at<=now()
    order by remind_at,id limit 50 for update skip locked loop
    delete from public.chat_reminders where id=r.id;
    -- Someone who can no longer read the channel is not reminded about it.
    if private.chat_can_post(r.org_id,r.channel_id,r.user_id) then
      perform private.notify(r.org_id,r.user_id,null,'chat_message','Reminder about a team message. Open chat to read it.','/chat?c='||r.channel_id||'&m='||r.message_id);
      done:=done+1;
    end if;
  end loop;
  return done;
end;
$$;
revoke all on function public.chat_deliver_due(uuid) from public,anon,service_role;
grant execute on function public.chat_deliver_due(uuid) to authenticated;

-- A broadcast that reached the caller is in their activity, like a mention.
create or replace function public.chat_activity(p_org_id uuid,p_before timestamptz default null,p_before_id uuid default null)
returns setof public.chat_messages language sql stable security invoker set search_path='' as $$
  select m.* from public.chat_messages m
  where m.org_id=p_org_id and m.deleted_at is null and m.author_id is distinct from (select auth.uid())
    and (p_before is null or (m.created_at,m.id)<(p_before,p_before_id))
    and (m.mentions @> array[(select auth.uid())] or m.broadcast_ids @> array[(select auth.uid())]
      or (m.parent_id is not null and (
        exists(select 1 from public.chat_messages p where p.channel_id=m.channel_id and p.id=m.parent_id and p.author_id=(select auth.uid()))
        or exists(select 1 from public.chat_messages r where r.channel_id=m.channel_id and r.parent_id=m.parent_id
          and r.author_id=(select auth.uid()) and r.created_at<=m.created_at))))
  order by m.created_at desc,m.id desc limit 50;
$$;

-- The live payload carries the notification level and the read position; broadcasts count as mentions.
drop function public.chat_overview(uuid);
create function public.chat_overview(p_org_id uuid)
returns table(channel_id uuid,kind text,name text,activity_seq bigint,member_count integer,unread_count integer,mention_count integer,muted boolean,topic text,archived boolean,created_by uuid,latest_message_id uuid,latest_message_at timestamptz,starred boolean,notify text,last_read_at timestamptz)
language sql stable security invoker set search_path='' as $$
  select c.id,c.kind,c.name,c.activity_seq,
    (select count(*)::integer from public.chat_channel_members x where x.channel_id=me.channel_id),
    n.unread_count,n.mention_count,me.muted,c.topic,c.archived,c.created_by,
    (select x.id from public.chat_messages x where x.channel_id=me.channel_id and x.author_id is distinct from me.user_id and x.deleted_at is null order by x.created_at desc,x.id desc limit 1),
    (select x.created_at from public.chat_messages x where x.channel_id=me.channel_id and x.author_id is distinct from me.user_id and x.deleted_at is null order by x.created_at desc,x.id desc limit 1),
    me.starred,me.notify,me.last_read_at
  from public.chat_channel_members me join public.chat_channels c on c.org_id=me.org_id and c.id=me.channel_id
  cross join lateral (
    select count(*)::integer unread_count,(count(*) filter(where m.mentions @> array[me.user_id] or m.broadcast_ids @> array[me.user_id]))::integer mention_count
    from (select x.mentions,x.broadcast_ids from public.chat_messages x where x.org_id=me.org_id and x.channel_id=me.channel_id
      and x.created_at>me.last_read_at and x.author_id is distinct from me.user_id and x.deleted_at is null
      order by x.created_at desc limit 100) m
  ) n where me.org_id=p_org_id and me.user_id=(select auth.uid()) order by c.created_at,c.id;
$$;
revoke all on function public.chat_overview(uuid) from public,anon,service_role;
grant execute on function public.chat_overview(uuid) to authenticated;

insert into private.guardrail_table_rules values
 ('public','chat_scheduled_messages','module','{chat}','{chat}','Chat module plus command-only writes; rows are private to their author'),
 ('public','chat_reminders','module','{chat}','{chat}','Chat module plus channel membership; rows are private to their owner');
do $$
declare target text;
begin
 foreach target in array array['chat_scheduled_messages','chat_reminders'] loop
  execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',target);
  execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using (private.has_any_module(org_id,%L::text[]))',target,'{chat}');
  execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check (private.has_any_module(org_id,%L::text[]))',target,'{chat}');
  execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using (private.has_any_module(org_id,%L::text[])) with check (private.has_any_module(org_id,%L::text[]))',target,'{chat}','{chat}');
  execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using (private.has_any_module(org_id,%L::text[]))',target,'{chat}');
 end loop;
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname like 'chat\_%'
on conflict do nothing;
