-- Team chat: the live huddle of a channel (found, joined by members, closed when empty), unread
-- state for the activity feed and for threads, and assistant messages.
-- Additive only; every command uses the session actor.

-- Huddles. A channel huddle is a video meeting its starter registers for the channel. Rows are
-- written only by the commands below. Several rows of one channel may be open after the backfill;
-- the newest open one is the channel's huddle and the delivery tick closes the empty ones.
create table public.chat_huddles (
  meeting_id uuid primary key,
  org_id uuid not null,
  channel_id uuid not null,
  started_by uuid references auth.users(id) on delete set null,
  started_at timestamptz not null default now(),
  -- The last time a delivery tick saw someone in the call.
  last_active_at timestamptz not null default now(),
  ended_at timestamptz,
  foreign key(org_id,channel_id) references public.chat_channels(org_id,id) on delete cascade,
  foreign key(org_id,meeting_id) references public.video_meetings(org_id,id) on delete cascade
);
create index chat_huddles_channel_idx on public.chat_huddles(org_id,channel_id);
create index chat_huddles_meeting_idx on public.chat_huddles(org_id,meeting_id);
create index chat_huddles_started_by_idx on public.chat_huddles(started_by);
create index chat_huddles_open_idx on public.chat_huddles(channel_id,started_at desc) where ended_at is null;
alter table public.chat_huddles enable row level security;
alter table public.chat_huddles force row level security;
revoke all on public.chat_huddles from public,anon,authenticated,service_role;
grant select on public.chat_huddles to authenticated;
create policy chat_huddles_read on public.chat_huddles for select to authenticated
  using(channel_id in (select private.chat_channel_ids()));

-- Huddles posted before this table existed: the starter's "Huddle" meeting, made within a minute
-- before its join message. The first delivery tick closes the ones nobody is in.
insert into public.chat_huddles(meeting_id,org_id,channel_id,started_by,started_at,last_active_at,ended_at)
select distinct on (v.id) v.id,m.org_id,m.channel_id,m.author_id,m.created_at,m.created_at,
    case when v.status in ('ended','cancelled') then v.updated_at end
  from public.chat_messages m join public.video_meetings v
    on v.org_id=m.org_id and v.id::text=substring(m.body from '^🎧 Huddle /meetings/([0-9a-f-]{36})$')
  where m.body like '🎧 Huddle /meetings/%' and m.parent_id is null and m.deleted_at is null
    and v.organizer_id=m.author_id and v.title like 'Huddle · %'
    and m.created_at between v.created_at and v.created_at+interval '1 minute'
  order by v.id,m.created_at
on conflict do nothing;

-- The live huddle of a channel and who is in the call now, for the channel's members. A member sees
-- the people in the call before joining it; the meeting tables show them only to admitted people.
-- "In the call" is the 30 second window the meeting room uses (HUDDLE_ACTIVE_MS in lib/chat/model.ts).
create function public.chat_channel_huddle(p_channel_id uuid)
returns table(meeting_id uuid,started_at timestamptz,participant_ids uuid[])
language sql stable security definer set search_path='' as $$
  select h.meeting_id,h.started_at,coalesce((select array_agg(p.user_id order by p.user_id) from public.video_meeting_participants p
      where p.meeting_id=h.meeting_id and p.admission_status='admitted' and p.peer_session_id is not null
        and p.last_seen_at>now()-interval '30 seconds'),'{}')
    from public.chat_huddles h join public.video_meetings v on v.org_id=h.org_id and v.id=h.meeting_id
    where h.channel_id=p_channel_id and h.ended_at is null and v.status in ('scheduled','live')
      and private.chat_member(p_channel_id)
    order by h.started_at desc,h.meeting_id limit 1;
$$;
revoke all on function public.chat_channel_huddle(uuid) from public,anon,service_role;
grant execute on function public.chat_channel_huddle(uuid) to authenticated;

-- Admits the caller to an open huddle of a channel they belong to now, the way an invitation does.
-- A person the host denied stays denied; the caller also needs the meetings module, as for any call.
create function private.chat_huddle_admit(p_meeting uuid)
returns boolean language plpgsql security definer set search_path='' as $$
declare h public.chat_huddles; actor uuid:=auth.uid();
begin
  select x.* into h from public.chat_huddles x join public.video_meetings v on v.org_id=x.org_id and v.id=x.meeting_id
    where x.meeting_id=p_meeting and x.ended_at is null and v.status in ('scheduled','live');
  if not found or actor is null or not private.chat_member(h.channel_id)
    or not ('meetings:access'=any(public.my_permissions(h.org_id))) then
    return false;
  end if;
  insert into public.video_meeting_participants(org_id,meeting_id,user_id,role,invited,admission_status)
    values(h.org_id,h.meeting_id,actor,'attendee',true,'admitted')
    on conflict(meeting_id,user_id) do update set admission_status='admitted'
      where public.video_meeting_participants.admission_status='waiting';
  return exists(select 1 from public.video_meeting_participants p
    where p.meeting_id=h.meeting_id and p.user_id=actor and p.admission_status='admitted');
end;
$$;
revoke all on function private.chat_huddle_admit(uuid) from public,anon,authenticated,service_role;

-- False, and nothing written, when the meeting is not an open huddle of one of the caller's channels.
create function public.chat_join_huddle(p_meeting_id uuid)
returns boolean language sql security definer set search_path='' as $$
  select private.chat_huddle_admit(p_meeting_id);
$$;
revoke all on function public.chat_join_huddle(uuid) from public,anon,service_role;
grant execute on function public.chat_join_huddle(uuid) to authenticated;

-- Makes a call the caller has just started the huddle of a channel they belong to, and returns the
-- channel's huddle: the one already live when there is one (the caller's call is then not used).
-- The channel row is locked, so two people starting together end up in one huddle.
create function public.chat_register_huddle(p_channel_id uuid,p_meeting_id uuid)
returns uuid language plpgsql security definer set search_path='' as $$
declare c public.chat_channels; live uuid;
begin
  select * into c from public.chat_channels where id=p_channel_id for update;
  if not found or auth.uid() is null or not private.chat_member(c.id) then
    raise exception 'Channel access denied' using errcode='42501';
  end if;
  if c.archived then raise exception 'Channel is archived' using errcode='23514'; end if;
  select h.meeting_id into live from public.chat_channel_huddle(c.id) h;
  if live is not null then return live; end if;
  if not exists(select 1 from public.video_meetings v where v.org_id=c.org_id and v.id=p_meeting_id
    and v.organizer_id=auth.uid() and v.status in ('scheduled','live') and v.created_at>now()-interval '5 minutes') then
    raise exception 'Only a call you just started can become a huddle' using errcode='42501';
  end if;
  insert into public.chat_huddles(meeting_id,org_id,channel_id,started_by) values(p_meeting_id,c.org_id,c.id,auth.uid());
  return p_meeting_id;
end;
$$;
revoke all on function public.chat_register_huddle(uuid,uuid) from public,anon,service_role;
grant execute on function public.chat_register_huddle(uuid,uuid) to authenticated;

-- Opening a huddle's meeting page: a current member of its channel is admitted like an invited
-- person instead of waiting for the host. Every other meeting, and everyone else, is unchanged.
create or replace function public.request_video_meeting_admission(
  p_org uuid,
  p_meeting uuid
)
returns text
language plpgsql
security definer
set search_path = ''
as $$
declare
  actor uuid := (select auth.uid());
  m public.video_meetings;
  existing public.video_meeting_participants;
begin
  if actor is null or not private.is_org_member(p_org) then
    raise exception 'Not permitted' using errcode = '42501';
  end if;

  select * into m
  from public.video_meetings
  where org_id = p_org and id = p_meeting
  for share;

  if not found then
    raise exception 'Meeting not found' using errcode = 'P0002';
  end if;
  if m.status in ('cancelled', 'ended') then
    raise exception 'Meeting is no longer active' using errcode = 'P0001';
  end if;

  if m.organizer_id = actor then
    insert into public.video_meeting_participants (org_id, meeting_id, user_id, role, invited, admission_status)
    values (p_org, p_meeting, actor, 'host', true, 'admitted')
    on conflict (meeting_id, user_id) do update set
      role = 'host',
      admission_status = 'admitted';
    return 'admitted';
  end if;

  if private.chat_huddle_admit(p_meeting) then
    return 'admitted';
  end if;

  select * into existing
  from public.video_meeting_participants
  where org_id = p_org and meeting_id = p_meeting and user_id = actor
  for update;

  if found then
    return existing.admission_status;
  end if;

  insert into public.video_meeting_participants (
    org_id, meeting_id, user_id, role, invited, admission_status
  ) values (
    p_org, p_meeting, actor, 'attendee', false, 'waiting'
  );
  return 'waiting';
end;
$$;

-- When the viewer last opened the activity feed; newer activity is unread. Private to its owner.
create table public.chat_feed_reads (
  org_id uuid not null,
  user_id uuid not null,
  activity_seen_at timestamptz not null default now(),
  primary key(org_id,user_id),
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
alter table public.chat_feed_reads enable row level security;
alter table public.chat_feed_reads force row level security;
revoke all on public.chat_feed_reads from public,anon,authenticated,service_role;
grant select on public.chat_feed_reads to authenticated;
create policy chat_feed_reads_read on public.chat_feed_reads for select to authenticated
  using(user_id=(select auth.uid()) and private.is_org_member(org_id));
-- People already in chat start with nothing unread, not with their whole history.
insert into public.chat_feed_reads(org_id,user_id) select distinct org_id,user_id from public.chat_channel_members
on conflict do nothing;

create function public.chat_mark_activity_seen(p_org_id uuid)
returns void language plpgsql security definer set search_path='' as $$
begin
  if auth.uid() is null or not private.is_org_member(p_org_id) or not ('chat:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Chat access denied' using errcode='42501';
  end if;
  insert into public.chat_feed_reads(org_id,user_id,activity_seen_at) values(p_org_id,auth.uid(),now())
    on conflict(org_id,user_id) do update set activity_seen_at=excluded.activity_seen_at;
end;
$$;
revoke all on function public.chat_mark_activity_seen(uuid) from public,anon,service_role;
grant execute on function public.chat_mark_activity_seen(uuid) to authenticated;

-- The feed takes a lower bound, so counting what is new does not walk the history.
drop function public.chat_activity(uuid,timestamptz,uuid);
create function public.chat_activity(p_org_id uuid,p_before timestamptz default null,p_before_id uuid default null,p_after timestamptz default null)
returns setof public.chat_messages language sql stable security invoker set search_path='' as $$
  select m.* from public.chat_messages m
  where m.org_id=p_org_id and m.deleted_at is null and m.author_id is distinct from (select auth.uid())
    and (p_before is null or (m.created_at,m.id)<(p_before,p_before_id))
    and (p_after is null or m.created_at>p_after)
    and (m.mentions @> array[(select auth.uid())] or m.broadcast_ids @> array[(select auth.uid())]
      or (m.parent_id is not null and (
        exists(select 1 from public.chat_messages p where p.channel_id=m.channel_id and p.id=m.parent_id and p.author_id=(select auth.uid()))
        or exists(select 1 from public.chat_messages r where r.channel_id=m.channel_id and r.parent_id=m.parent_id
          and r.author_id=(select auth.uid()) and r.created_at<=m.created_at))))
  order by m.created_at desc,m.id desc limit 50;
$$;
revoke all on function public.chat_activity(uuid,timestamptz,uuid,timestamptz) from public,anon,service_role;
grant execute on function public.chat_activity(uuid,timestamptz,uuid,timestamptz) to authenticated;

-- Activity newer than the viewer's last look at the feed. Stops at 50, one feed page.
create function public.chat_activity_unread(p_org_id uuid)
returns integer language sql stable security invoker set search_path='' as $$
  select count(*)::integer from public.chat_activity(p_org_id,null,null,coalesce((select s.activity_seen_at
    from public.chat_feed_reads s where s.org_id=p_org_id and s.user_id=(select auth.uid())),'-infinity'::timestamptz));
$$;
revoke all on function public.chat_activity_unread(uuid) from public,anon,service_role;
grant execute on function public.chat_activity_unread(uuid) to authenticated;

-- Thread follow state: when the viewer last opened a thread. Private to its owner.
create table public.chat_thread_reads (
  org_id uuid not null,
  channel_id uuid not null,
  message_id uuid not null,
  user_id uuid not null references auth.users(id) on delete cascade,
  last_read_at timestamptz not null default now(),
  primary key(message_id,user_id),
  foreign key(org_id,channel_id) references public.chat_channels(org_id,id) on delete cascade,
  foreign key(channel_id,message_id) references public.chat_messages(channel_id,id) on delete cascade
);
create index chat_thread_reads_channel_idx on public.chat_thread_reads(org_id,channel_id);
create index chat_thread_reads_message_idx on public.chat_thread_reads(channel_id,message_id);
create index chat_thread_reads_user_idx on public.chat_thread_reads(user_id);
create index chat_messages_threads_idx on public.chat_messages(org_id,last_reply_at desc,id desc) where parent_id is null and last_reply_at is not null;
alter table public.chat_thread_reads enable row level security;
alter table public.chat_thread_reads force row level security;
revoke all on public.chat_thread_reads from public,anon,authenticated,service_role;
grant select on public.chat_thread_reads to authenticated;
create policy chat_thread_reads_read on public.chat_thread_reads for select to authenticated
  using(user_id=(select auth.uid()) and channel_id in (select private.chat_channel_ids()));
-- Threads that already exist start read for the people in them.
insert into public.chat_thread_reads(org_id,channel_id,message_id,user_id)
select p.org_id,p.channel_id,p.id,p.author_id from public.chat_messages p
  where p.parent_id is null and p.reply_count>0 and p.author_id is not null
union
select r.org_id,r.channel_id,r.parent_id,r.author_id from public.chat_messages r
  where r.parent_id is not null and r.author_id is not null
on conflict do nothing;

-- Marks a thread read up to now; a reply id stands for its thread.
create function public.chat_mark_thread_read(p_message_id uuid)
returns void language plpgsql security definer set search_path='' as $$
declare m public.chat_messages;
begin
  select * into m from public.chat_messages where id=p_message_id;
  if not found or auth.uid() is null or not private.chat_member(m.channel_id) then
    raise exception 'Message access denied' using errcode='42501';
  end if;
  insert into public.chat_thread_reads(org_id,channel_id,message_id,user_id,last_read_at)
    values(m.org_id,m.channel_id,coalesce(m.parent_id,m.id),auth.uid(),now())
    on conflict(message_id,user_id) do update set last_read_at=excluded.last_read_at;
end;
$$;
revoke all on function public.chat_mark_thread_read(uuid) from public,anon,service_role;
grant execute on function public.chat_mark_thread_read(uuid) to authenticated;

-- Threads the caller started or replied in, newest reply first, 50 a page. A reply from someone else
-- is unread when it is newer than both the caller's last look at the thread and their own last reply.
-- Invoker rights, so RLS limits it to readable channels.
create function public.chat_my_threads(p_org_id uuid,p_before timestamptz default null,p_before_id uuid default null)
returns table(root_id uuid,reply_count integer,unread_count integer,last_reply_at timestamptz)
language sql stable security invoker set search_path='' as $$
  select p.id,p.reply_count,
    (select count(*)::integer from public.chat_messages r where r.channel_id=p.channel_id and r.parent_id=p.id
      and r.deleted_at is null and r.author_id is distinct from (select auth.uid())
      and r.created_at>greatest(
        coalesce((select t.last_read_at from public.chat_thread_reads t where t.message_id=p.id and t.user_id=(select auth.uid())),'-infinity'::timestamptz),
        coalesce((select max(x.created_at) from public.chat_messages x where x.channel_id=p.channel_id and x.parent_id=p.id and x.author_id=(select auth.uid())),'-infinity'::timestamptz))),
    p.last_reply_at
  from public.chat_messages p
  where p.org_id=p_org_id and p.parent_id is null and p.last_reply_at is not null
    and (p_before is null or (p.last_reply_at,p.id)<(p_before,p_before_id))
    and (p.author_id=(select auth.uid()) or exists(select 1 from public.chat_messages r
      where r.channel_id=p.channel_id and r.parent_id=p.id and r.author_id=(select auth.uid())))
  order by p.last_reply_at desc,p.id desc limit 50;
$$;
revoke all on function public.chat_my_threads(uuid,timestamptz,uuid) from public,anon,service_role;
grant execute on function public.chat_my_threads(uuid,timestamptz,uuid) to authenticated;

-- Assistant messages. The author is the member who asked: the assistant answered with that member's
-- access, and the row passes the same send policy as their own message. 'answer' is the assistant's
-- reply, 'note' a short notice that it could not answer. The text of one is never edited afterwards.
alter table public.chat_messages add column assistant text check(assistant in ('answer','note'));
grant insert(assistant) on public.chat_messages to authenticated;

create or replace function public.chat_revise_message(p_message_id uuid,p_revision integer,p_body text,p_delete boolean default false,p_mention_ids uuid[] default '{}')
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
  if m.assistant is not null and not p_delete then
    raise exception 'An assistant message can be removed, not edited' using errcode='23514';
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

-- The delivery tick also closes huddles: one nobody has been in for two minutes ends its call, and
-- one whose call the host ended or cancelled is closed with it.
-- ponytail: emptiness is observed only while someone has chat open, so the two minutes are counted
-- from the last tick that saw a person in the call; record leave times if that ever ends a call early.
create or replace function public.chat_deliver_due(p_org_id uuid)
returns integer language plpgsql security definer set search_path='' as $$
declare s public.chat_scheduled_messages; r public.chat_reminders; h public.chat_huddles; done integer:=0;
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
  update public.chat_huddles x set last_active_at=now() where x.org_id=p_org_id and x.ended_at is null
    and exists(select 1 from public.video_meeting_participants p where p.meeting_id=x.meeting_id
      and p.peer_session_id is not null and p.last_seen_at>now()-interval '30 seconds');
  for h in select * from public.chat_huddles where org_id=p_org_id and ended_at is null and last_active_at<now()-interval '2 minutes'
    order by started_at,meeting_id limit 50 for update skip locked loop
    -- The same effect as the host ending the call: the meeting ends and its calendar entry is done.
    update public.activities a set done=true from public.video_meetings v
      where v.id=h.meeting_id and v.status in ('scheduled','live') and a.org_id=v.org_id and a.id=v.activity_id and not a.done;
    update public.video_meetings set status='ended',updated_at=now() where id=h.meeting_id and status in ('scheduled','live');
    update public.chat_huddles set ended_at=now() where meeting_id=h.meeting_id;
    -- Open chats reload the channel, so its join card shows the huddle as over.
    update public.chat_channels set activity_seq=activity_seq+1 where id=h.channel_id;
    done:=done+1;
  end loop;
  update public.chat_huddles x set ended_at=now() from public.video_meetings v
    where x.org_id=p_org_id and x.ended_at is null and v.id=x.meeting_id and v.status in ('ended','cancelled');
  return done;
end;
$$;

-- The live payload carries the channel's live huddle and who is in it.
drop function public.chat_overview(uuid);
create function public.chat_overview(p_org_id uuid)
returns table(channel_id uuid,kind text,name text,activity_seq bigint,member_count integer,unread_count integer,mention_count integer,muted boolean,topic text,archived boolean,created_by uuid,latest_message_id uuid,latest_message_at timestamptz,starred boolean,notify text,last_read_at timestamptz,huddle_meeting_id uuid,huddle_started_at timestamptz,huddle_participant_ids uuid[])
language sql stable security invoker set search_path='' as $$
  select c.id,c.kind,c.name,c.activity_seq,
    (select count(*)::integer from public.chat_channel_members x where x.channel_id=me.channel_id),
    n.unread_count,n.mention_count,me.muted,c.topic,c.archived,c.created_by,
    (select x.id from public.chat_messages x where x.channel_id=me.channel_id and x.author_id is distinct from me.user_id and x.deleted_at is null order by x.created_at desc,x.id desc limit 1),
    (select x.created_at from public.chat_messages x where x.channel_id=me.channel_id and x.author_id is distinct from me.user_id and x.deleted_at is null order by x.created_at desc,x.id desc limit 1),
    me.starred,me.notify,me.last_read_at,hd.meeting_id,hd.started_at,hd.participant_ids
  from public.chat_channel_members me join public.chat_channels c on c.org_id=me.org_id and c.id=me.channel_id
  cross join lateral (
    select count(*)::integer unread_count,(count(*) filter(where m.mentions @> array[me.user_id] or m.broadcast_ids @> array[me.user_id]))::integer mention_count
    from (select x.mentions,x.broadcast_ids from public.chat_messages x where x.org_id=me.org_id and x.channel_id=me.channel_id
      and x.created_at>me.last_read_at and x.author_id is distinct from me.user_id and x.deleted_at is null
      order by x.created_at desc limit 100) m
  ) n
  -- The huddle lookup runs only for a channel that has an open huddle row.
  left join lateral (select live.* from public.chat_channel_huddle(c.id) live
    where exists(select 1 from public.chat_huddles x where x.channel_id=c.id and x.ended_at is null)) hd on true
  where me.org_id=p_org_id and me.user_id=(select auth.uid()) order by c.created_at,c.id;
$$;
revoke all on function public.chat_overview(uuid) from public,anon,service_role;
grant execute on function public.chat_overview(uuid) to authenticated;

insert into private.guardrail_table_rules values
 ('public','chat_huddles','module','{chat}','{chat}','Chat module plus channel membership and command-only writes'),
 ('public','chat_feed_reads','module','{chat}','{chat}','Chat module plus command-only writes; rows are private to their owner'),
 ('public','chat_thread_reads','module','{chat}','{chat}','Chat module plus channel membership and command-only writes; rows are private to their owner');
do $$
declare target text;
begin
 foreach target in array array['chat_huddles','chat_feed_reads','chat_thread_reads'] loop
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
