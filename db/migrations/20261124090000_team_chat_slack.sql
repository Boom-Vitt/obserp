-- Team chat: pins, saved messages, starred channels, mark unread, presence with a
-- custom status, and an activity feed. Additive only; every command uses the session actor.

-- Pins: any member of the channel pins or unpins; the change advances the channel activity counter.
alter table public.chat_messages
  add column pinned_at timestamptz,
  add column pinned_by uuid references auth.users(id) on delete set null;
create index chat_messages_pinned_by_idx on public.chat_messages(pinned_by);
create index chat_messages_pinned_idx on public.chat_messages(channel_id,pinned_at desc) where pinned_at is not null;

create function public.chat_pin_message(p_message_id uuid,p_pinned boolean)
returns void language plpgsql security definer set search_path='' as $$
declare m public.chat_messages;
begin
  select * into m from public.chat_messages where id=p_message_id for update;
  if not found or not private.chat_member(m.channel_id) then
    raise exception 'Message access denied' using errcode='42501';
  end if;
  if p_pinned is null or (p_pinned and m.deleted_at is not null)
    or exists(select 1 from public.chat_channels where id=m.channel_id and archived) then
    raise exception 'Message is read only' using errcode='23514';
  end if;
  -- Pinning twice changes nothing, so open clients are not told to reload.
  if (m.pinned_at is not null)=p_pinned then return; end if;
  update public.chat_messages set pinned_at=case when p_pinned then now() end,
    pinned_by=case when p_pinned then auth.uid() end where id=m.id;
  update public.chat_channels set activity_seq=activity_seq+1 where id=m.channel_id;
end;
$$;
revoke all on function public.chat_pin_message(uuid,boolean) from public,anon,service_role;
grant execute on function public.chat_pin_message(uuid,boolean) to authenticated;

-- Saved messages are private: a person reads and removes only their own rows, and only
-- while they can still read the channel.
create table public.chat_saved_messages (
  org_id uuid not null,
  channel_id uuid not null,
  message_id uuid not null,
  user_id uuid not null references auth.users(id) on delete cascade,
  created_at timestamptz not null default now(),
  primary key(message_id,user_id),
  foreign key(org_id,channel_id) references public.chat_channels(org_id,id) on delete cascade,
  foreign key(channel_id,message_id) references public.chat_messages(channel_id,id) on delete cascade
);
create index chat_saved_channel_idx on public.chat_saved_messages(org_id,channel_id);
create index chat_saved_message_idx on public.chat_saved_messages(channel_id,message_id);
create index chat_saved_user_idx on public.chat_saved_messages(user_id,created_at desc);
alter table public.chat_saved_messages enable row level security;
alter table public.chat_saved_messages force row level security;
revoke all on public.chat_saved_messages from public,anon,authenticated,service_role;
grant select,delete on public.chat_saved_messages to authenticated;
grant insert(org_id,channel_id,message_id,user_id) on public.chat_saved_messages to authenticated;
create policy chat_saved_read on public.chat_saved_messages for select to authenticated
  using(user_id=(select auth.uid()) and channel_id in (select private.chat_channel_ids()));
create policy chat_saved_add on public.chat_saved_messages for insert to authenticated
  with check(private.chat_member(channel_id) and user_id=(select auth.uid()));
create policy chat_saved_remove on public.chat_saved_messages for delete to authenticated
  using(private.chat_member(channel_id) and user_id=(select auth.uid()));

-- Starred channels: a per-member flag, written like the mute flag.
alter table public.chat_channel_members add column starred boolean not null default false;
grant update(starred) on public.chat_channel_members to authenticated;

-- Mark unread: the read position moves to just before the message, so it and everything after count again.
create function public.chat_mark_unread(p_message_id uuid)
returns void language sql security invoker set search_path='' as $$
  update public.chat_channel_members me set last_read_at=m.created_at-interval '1 microsecond'
    from public.chat_messages m
    where m.id=p_message_id and me.channel_id=m.channel_id and me.user_id=(select auth.uid());
$$;
revoke all on function public.chat_mark_unread(uuid) from public,anon,service_role;
grant execute on function public.chat_mark_unread(uuid) to authenticated;

-- Presence and custom status, one row per workspace member. Written only through the commands below.
create table public.chat_presence (
  org_id uuid not null,
  user_id uuid not null,
  last_seen_at timestamptz,
  status_emoji text check(status_emoji is null or (length(status_emoji) between 1 and 16 and status_emoji !~ '[[:space:]]')),
  status_text text not null default '' check(length(status_text)<=100),
  status_until timestamptz,
  primary key(org_id,user_id),
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
alter table public.chat_presence enable row level security;
alter table public.chat_presence force row level security;
revoke all on public.chat_presence from public,anon,authenticated,service_role;
grant select on public.chat_presence to authenticated;
create policy chat_presence_read on public.chat_presence for select to authenticated
  using(private.is_org_member(org_id) and 'chat:access'=any(public.my_permissions(org_id)));

create function public.chat_heartbeat(p_org_id uuid)
returns void language plpgsql security definer set search_path='' as $$
begin
  if auth.uid() is null or not private.is_org_member(p_org_id) or not ('chat:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Chat access denied' using errcode='42501';
  end if;
  insert into public.chat_presence(org_id,user_id,last_seen_at) values(p_org_id,auth.uid(),now())
    on conflict(org_id,user_id) do update set last_seen_at=excluded.last_seen_at;
end;
$$;
revoke all on function public.chat_heartbeat(uuid) from public,anon,service_role;
grant execute on function public.chat_heartbeat(uuid) to authenticated;

-- An empty emoji and text clears the status. The table checks bound both values.
create function public.chat_set_status(p_org_id uuid,p_emoji text,p_text text,p_until timestamptz default null)
returns void language plpgsql security definer set search_path='' as $$
declare emoji text:=nullif(btrim(coalesce(p_emoji,'')),''); label text:=btrim(coalesce(p_text,''));
begin
  if auth.uid() is null or not private.is_org_member(p_org_id) or not ('chat:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Chat access denied' using errcode='42501';
  end if;
  insert into public.chat_presence(org_id,user_id,status_emoji,status_text,status_until)
    values(p_org_id,auth.uid(),emoji,label,case when emoji is null and label='' then null else p_until end)
    on conflict(org_id,user_id) do update set status_emoji=excluded.status_emoji,
      status_text=excluded.status_text,status_until=excluded.status_until;
end;
$$;
revoke all on function public.chat_set_status(uuid,text,text,timestamptz) from public,anon,service_role;
grant execute on function public.chat_set_status(uuid,text,text,timestamptz) to authenticated;

-- Activity feed: messages from others that mention the caller, and replies that follow the
-- caller's own message or reply in a thread. Invoker rights, so RLS limits it to readable channels.
-- ponytail: walks readable messages newest first until 50 match; add a per-user feed table if that gets slow.
create function public.chat_activity(p_org_id uuid,p_before timestamptz default null,p_before_id uuid default null)
returns setof public.chat_messages language sql stable security invoker set search_path='' as $$
  select m.* from public.chat_messages m
  where m.org_id=p_org_id and m.deleted_at is null and m.author_id is distinct from (select auth.uid())
    and (p_before is null or (m.created_at,m.id)<(p_before,p_before_id))
    and (m.mentions @> array[(select auth.uid())]
      or (m.parent_id is not null and (
        exists(select 1 from public.chat_messages p where p.channel_id=m.channel_id and p.id=m.parent_id and p.author_id=(select auth.uid()))
        or exists(select 1 from public.chat_messages r where r.channel_id=m.channel_id and r.parent_id=m.parent_id
          and r.author_id=(select auth.uid()) and r.created_at<=m.created_at))))
  order by m.created_at desc,m.id desc limit 50;
$$;
revoke all on function public.chat_activity(uuid,timestamptz,uuid) from public,anon,service_role;
grant execute on function public.chat_activity(uuid,timestamptz,uuid) to authenticated;

-- The live payload carries the star, so it applies in every open tab.
drop function public.chat_overview(uuid);
create function public.chat_overview(p_org_id uuid)
returns table(channel_id uuid,kind text,name text,activity_seq bigint,member_count integer,unread_count integer,mention_count integer,muted boolean,topic text,archived boolean,created_by uuid,latest_message_id uuid,latest_message_at timestamptz,starred boolean)
language sql stable security invoker set search_path='' as $$
  select c.id,c.kind,c.name,c.activity_seq,
    (select count(*)::integer from public.chat_channel_members x where x.channel_id=me.channel_id),
    n.unread_count,n.mention_count,me.muted,c.topic,c.archived,c.created_by,
    (select x.id from public.chat_messages x where x.channel_id=me.channel_id and x.author_id is distinct from me.user_id and x.deleted_at is null order by x.created_at desc,x.id desc limit 1),
    (select x.created_at from public.chat_messages x where x.channel_id=me.channel_id and x.author_id is distinct from me.user_id and x.deleted_at is null order by x.created_at desc,x.id desc limit 1),
    me.starred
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

insert into private.guardrail_table_rules values
 ('public','chat_saved_messages','module','{chat}','{chat}','Chat module plus channel membership; rows are private to their owner'),
 ('public','chat_presence','module','{chat}','{chat}','Chat module plus workspace membership and command-only writes');
do $$
declare target text;
begin
 foreach target in array array['chat_saved_messages','chat_presence'] loop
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
