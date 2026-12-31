-- Team chat foundation: channels, members (with read state), messages (threads
-- and mentions) and reactions. Members only read channels they belong to; a
-- public channel is listed to the workspace so a member can join it.
create table public.chat_channels (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  kind text not null check(kind in ('public','private','group','dm')),
  name text check(name is null or (name=btrim(name) and length(name) between 1 and 80)),
  dm_key text,
  created_by uuid references auth.users(id) on delete set null,
  -- Bumped by every message and reaction change; the live stream compares it.
  activity_seq bigint not null default 0,
  created_at timestamptz not null default now(),
  unique(org_id,id),
  check((kind='dm')=(dm_key is not null)),
  check(kind not in ('public','private') or name is not null),
  check(kind<>'dm' or name is null)
);
create unique index chat_channels_public_name_idx on public.chat_channels(org_id,lower(name)) where kind='public';
create unique index chat_channels_dm_idx on public.chat_channels(org_id,dm_key) where kind='dm';
create index chat_channels_created_by_idx on public.chat_channels(created_by);

create table public.chat_channel_members (
  org_id uuid not null,
  channel_id uuid not null,
  user_id uuid not null,
  joined_at timestamptz not null default now(),
  -- Read state: messages after this instant are unread for this member.
  last_read_at timestamptz not null default now(),
  primary key(channel_id,user_id),
  foreign key(org_id,channel_id) references public.chat_channels(org_id,id) on delete cascade,
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
create index chat_channel_members_user_idx on public.chat_channel_members(org_id,user_id,channel_id);
create index chat_channel_members_channel_idx on public.chat_channel_members(org_id,channel_id);

create table public.chat_messages (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  channel_id uuid not null,
  -- A thread is a top-level message plus the replies that point at it.
  parent_id uuid,
  author_id uuid references auth.users(id) on delete set null,
  body text not null check(length(btrim(body)) between 1 and 4000),
  mentions uuid[] not null default '{}' check(cardinality(mentions)<=50),
  reply_count integer not null default 0,
  last_reply_at timestamptz,
  created_at timestamptz not null default now(),
  unique(org_id,id),
  unique(channel_id,id),
  foreign key(org_id,channel_id) references public.chat_channels(org_id,id) on delete cascade,
  foreign key(channel_id,parent_id) references public.chat_messages(channel_id,id) on delete cascade
);
create index chat_messages_timeline_idx on public.chat_messages(org_id,channel_id,created_at desc,id);
create index chat_messages_thread_idx on public.chat_messages(channel_id,parent_id,created_at,id);
create index chat_messages_author_idx on public.chat_messages(author_id);
create index chat_messages_mentions_idx on public.chat_messages using gin(mentions);

create table public.chat_reactions (
  org_id uuid not null,
  channel_id uuid not null,
  message_id uuid not null,
  user_id uuid not null references auth.users(id) on delete cascade,
  emoji text not null check(length(emoji) between 1 and 16 and emoji !~ '[[:space:]]'),
  created_at timestamptz not null default now(),
  primary key(message_id,user_id,emoji),
  foreign key(org_id,channel_id) references public.chat_channels(org_id,id) on delete cascade,
  foreign key(channel_id,message_id) references public.chat_messages(channel_id,id) on delete cascade
);
create index chat_reactions_channel_idx on public.chat_reactions(org_id,channel_id);
create index chat_reactions_message_idx on public.chat_reactions(channel_id,message_id);
create index chat_reactions_user_idx on public.chat_reactions(user_id);

-- Security definer: policies on the member table itself call these, so they
-- must not re-enter those policies. Read policies use the set form, which the
-- planner evaluates once per statement instead of once per row.
create function private.chat_channel_ids()
returns setof uuid language sql stable security definer set search_path='' as $$
  select m.channel_id from public.chat_channel_members m
    where m.user_id=(select auth.uid()) and m.org_id in (
      select o.org_id from public.memberships o where o.user_id=(select auth.uid()) and private.is_org_member(o.org_id));
$$;
revoke all on function private.chat_channel_ids() from public,anon,service_role;
grant execute on function private.chat_channel_ids() to authenticated;

create function private.chat_member(target_channel uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select target_channel in (select private.chat_channel_ids());
$$;
revoke all on function private.chat_member(uuid) from public,anon,service_role;
grant execute on function private.chat_member(uuid) to authenticated;

create function private.chat_channel_kind(target_channel uuid)
returns text language sql stable security definer set search_path='' as $$
  select kind from public.chat_channels where id=target_channel;
$$;
revoke all on function private.chat_channel_kind(uuid) from public,anon,service_role;
grant execute on function private.chat_channel_kind(uuid) to authenticated;

do $$
declare target text;
begin
  foreach target in array array['chat_channels','chat_channel_members','chat_messages','chat_reactions'] loop
    execute format('alter table public.%I enable row level security',target);
    execute format('alter table public.%I force row level security',target);
    execute format('revoke all on public.%I from public,anon,authenticated,service_role',target);
  end loop;
  foreach target in array array['chat_channels','chat_messages'] loop
    execute format('create trigger guard_tenant_identity before update on public.%I for each row execute function private.guard_tenant_identity()',target);
  end loop;
end $$;

-- Channels are created only through chat_create_channel.
grant select on public.chat_channels to authenticated;
create policy chat_channels_read on public.chat_channels for select to authenticated
  using(private.is_org_member(org_id) and (kind='public' or id in (select private.chat_channel_ids())));

grant select,delete on public.chat_channel_members to authenticated;
grant insert(org_id,channel_id,user_id) on public.chat_channel_members to authenticated;
grant update(last_read_at) on public.chat_channel_members to authenticated;
create policy chat_members_read on public.chat_channel_members for select to authenticated
  using(channel_id in (select private.chat_channel_ids()));
-- Anyone in the workspace joins a public channel; members add colleagues to a
-- public, private or group channel. Direct messages keep their two members.
create policy chat_members_add on public.chat_channel_members for insert to authenticated
  with check(private.is_org_member(org_id) and case private.chat_channel_kind(channel_id)
    when 'public' then user_id=(select auth.uid()) or private.chat_member(channel_id)
    when 'private' then private.chat_member(channel_id)
    when 'group' then private.chat_member(channel_id)
    else false end);
create policy chat_members_mark_read on public.chat_channel_members for update to authenticated
  using(user_id=(select auth.uid()) and private.chat_member(channel_id))
  with check(user_id=(select auth.uid()) and private.chat_member(channel_id));
create policy chat_members_leave on public.chat_channel_members for delete to authenticated
  using(user_id=(select auth.uid()) and private.chat_member(channel_id) and private.chat_channel_kind(channel_id)<>'dm');

grant select on public.chat_messages to authenticated;
grant insert(id,org_id,channel_id,parent_id,author_id,body,mentions) on public.chat_messages to authenticated;
create policy chat_messages_read on public.chat_messages for select to authenticated
  using(channel_id in (select private.chat_channel_ids()));
create policy chat_messages_send on public.chat_messages for insert to authenticated
  with check(private.chat_member(channel_id) and author_id=(select auth.uid()));

grant select,delete on public.chat_reactions to authenticated;
grant insert(org_id,channel_id,message_id,user_id,emoji) on public.chat_reactions to authenticated;
create policy chat_reactions_read on public.chat_reactions for select to authenticated
  using(channel_id in (select private.chat_channel_ids()));
create policy chat_reactions_add on public.chat_reactions for insert to authenticated
  with check(private.chat_member(channel_id) and user_id=(select auth.uid()));
create policy chat_reactions_remove on public.chat_reactions for delete to authenticated
  using(private.chat_member(channel_id) and user_id=(select auth.uid()));

create function private.chat_message_guard()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  if new.parent_id is not null and not exists(select 1 from public.chat_messages p
    where p.channel_id=new.channel_id and p.id=new.parent_id and p.parent_id is null) then
    raise exception 'A reply must attach to a top-level message' using errcode='23514';
  end if;
  -- Only people who can read the channel are recorded as mentioned.
  new.mentions:=coalesce((select array_agg(m.user_id) from public.chat_channel_members m
    where m.channel_id=new.channel_id and m.user_id=any(new.mentions)),'{}');
  return new;
end;
$$;
create trigger chat_message_guard before insert on public.chat_messages
  for each row execute function private.chat_message_guard();

create function private.chat_touch()
returns trigger language plpgsql security definer set search_path='' as $$
declare target uuid;
begin
  if tg_op='DELETE' then target:=old.channel_id; else target:=new.channel_id; end if;
  -- ponytail: one row lock per channel per message; move to a sequence table if a channel gets hot.
  update public.chat_channels set activity_seq=activity_seq+1 where id=target;
  if tg_table_name='chat_messages' then
    if new.parent_id is not null then
      update public.chat_messages set reply_count=reply_count+1,last_reply_at=new.created_at where id=new.parent_id;
    end if;
  end if;
  return null;
end;
$$;
create trigger chat_touch after insert on public.chat_messages
  for each row execute function private.chat_touch();
create trigger chat_touch after insert or delete on public.chat_reactions
  for each row execute function private.chat_touch();

-- Creates a channel with its first members in one transaction. A direct
-- message between the same two people is reused.
create function public.chat_create_channel(p_org_id uuid,p_kind text,p_name text,p_member_ids uuid[])
returns uuid language plpgsql security definer set search_path='' as $$
declare actor uuid:=(select auth.uid()); others uuid[]; channel uuid; key text;
begin
  if actor is null or not private.is_org_member(p_org_id) then
    raise exception 'Workspace membership required' using errcode='42501';
  end if;
  select coalesce(array_agg(distinct u),'{}') into others from unnest(coalesce(p_member_ids,'{}')) u where u<>actor;
  if cardinality(others)>200 or (select count(*) from public.memberships where org_id=p_org_id and user_id=any(others))<>cardinality(others) then
    raise exception 'Every participant must belong to the workspace' using errcode='23514';
  end if;
  if p_kind='dm' then
    if cardinality(others)<>1 then raise exception 'A direct message has exactly two people' using errcode='23514'; end if;
    key:=least(actor::text,others[1]::text)||':'||greatest(actor::text,others[1]::text);
    insert into public.chat_channels(org_id,kind,dm_key,created_by) values(p_org_id,'dm',key,actor)
      on conflict(org_id,dm_key) where kind='dm' do nothing returning id into channel;
    if channel is null then select id into channel from public.chat_channels where org_id=p_org_id and kind='dm' and dm_key=key; end if;
  elsif p_kind='group' then
    if cardinality(others)<2 then raise exception 'A group room needs at least three people' using errcode='23514'; end if;
    insert into public.chat_channels(org_id,kind,name,created_by) values(p_org_id,'group',nullif(btrim(p_name),''),actor) returning id into channel;
  elsif p_kind in ('public','private') then
    insert into public.chat_channels(org_id,kind,name,created_by) values(p_org_id,p_kind,btrim(p_name),actor) returning id into channel;
  else
    raise exception 'Unknown channel kind' using errcode='23514';
  end if;
  insert into public.chat_channel_members(org_id,channel_id,user_id)
    select p_org_id,channel,u from unnest(others||actor) u on conflict do nothing;
  return channel;
end;
$$;
revoke all on function public.chat_create_channel(uuid,text,text,uuid[]) from public,anon,service_role;
grant execute on function public.chat_create_channel(uuid,text,text,uuid[]) to authenticated;

-- Uses the database clock so read state and message times share one source.
create function public.chat_mark_read(p_channel_id uuid)
returns void language sql security invoker set search_path='' as $$
  update public.chat_channel_members set last_read_at=now()
    where channel_id=p_channel_id and user_id=(select auth.uid());
$$;
revoke all on function public.chat_mark_read(uuid) from public,anon,service_role;
grant execute on function public.chat_mark_read(uuid) to authenticated;

-- The caller's channels with member, unread and mention counts. One statement,
-- so the channel list and its badges share a snapshot; RLS still applies.
create function public.chat_overview(p_org_id uuid)
returns table(channel_id uuid,kind text,name text,activity_seq bigint,member_count integer,unread_count integer,mention_count integer)
language sql stable security invoker set search_path='' as $$
  select c.id,c.kind,c.name,c.activity_seq,
    (select count(*)::integer from public.chat_channel_members x where x.org_id=me.org_id and x.channel_id=me.channel_id),
    n.unread_count,n.mention_count
  from public.chat_channel_members me
  join public.chat_channels c on c.org_id=me.org_id and c.id=me.channel_id
  cross join lateral (
    select count(*)::integer unread_count,(count(*) filter(where m.mentions @> array[me.user_id]))::integer mention_count
    -- ponytail: counts stop at 100 (shown as 99+) so a long-unread channel stays cheap to poll.
    from (select x.mentions from public.chat_messages x
      where x.org_id=me.org_id and x.channel_id=me.channel_id and x.created_at>me.last_read_at
        and x.author_id is distinct from me.user_id
      order by x.created_at desc limit 100) m
  ) n
  where me.org_id=p_org_id and me.user_id=(select auth.uid())
  order by c.created_at,c.id;
$$;
revoke all on function public.chat_overview(uuid) from public,anon,service_role;
grant execute on function public.chat_overview(uuid) to authenticated;

-- Register the chat columns in the privacy catalog with the conservative default (personal, unreviewed);
-- message text is free-form, so nothing here is claimed to be encrypted.
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname like 'chat\_%';
