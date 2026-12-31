-- The chat event stream (app/(app)/chat/events/route.ts) calls chat_overview every
-- second and chat_activity_unread every fifth second for each open tab. As invoker
-- functions they paid the chat read policies once per scanned chat_messages row, about
-- 2 ms each: one overview over 5 channels of 2000 messages took 32 s (#748).
-- Every chat read policy depends only on the workspace and on the viewer's own channel
-- membership, so these two reads check the policies once per call and then read without
-- row policies. Bodies, return shapes and results are unchanged; supabase/tests/
-- chat_read_rpcs.sql compares them with the invoker versions they replace.

-- The overview's newest message per channel, in its exact order (the timeline index
-- orders id ascending, so that lookup sorted the whole channel).
create index chat_messages_latest_idx on public.chat_messages(channel_id,created_at desc,id desc) where deleted_at is null;

-- True when the chat read policies admit the caller's rows in this workspace. It is the
-- conjunction of the workspace-dependent parts of the chat_channels, chat_channel_members,
-- chat_messages, chat_huddles and chat_feed_reads SELECT policies: session assurance, active
-- membership, workspace SSO, the chat module restriction and the chat access action, plus
-- the chat:access permission that private.chat_channel_ids() requires. The remaining part of
-- those policies, membership of the channel, is applied by each caller.
create function private.chat_read_allowed(p_org_id uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select (select private.session_assurance_allowed())
    and private.is_org_member(p_org_id)
    and private.workspace_sso_allowed(p_org_id)
    and private.has_any_module(p_org_id,'{chat}')
    and private.has_module_action(p_org_id,'chat','access')
    and 'chat:access'=any(public.my_permissions(p_org_id));
$$;
revoke all on function private.chat_read_allowed(uuid) from public,anon,service_role;
grant execute on function private.chat_read_allowed(uuid) to authenticated;

-- Body from 20261125090000_team_chat_slack_views.sql. It reads only channels the caller
-- belongs to (me.user_id = auth.uid()), so with the workspace check it returns exactly the
-- rows the policies allowed.
create or replace function public.chat_overview(p_org_id uuid)
returns table(channel_id uuid,kind text,name text,activity_seq bigint,member_count integer,unread_count integer,mention_count integer,muted boolean,topic text,archived boolean,created_by uuid,latest_message_id uuid,latest_message_at timestamptz,starred boolean,notify text,last_read_at timestamptz,huddle_meeting_id uuid,huddle_started_at timestamptz,huddle_participant_ids uuid[],section_id uuid,pinned_count integer)
language sql stable security definer set search_path='' as $$
  select c.id,c.kind,c.name,c.activity_seq,
    (select count(*)::integer from public.chat_channel_members x where x.channel_id=me.channel_id),
    n.unread_count,n.mention_count,me.muted,c.topic,c.archived,c.created_by,
    (select x.id from public.chat_messages x where x.channel_id=me.channel_id and x.author_id is distinct from me.user_id and x.deleted_at is null order by x.created_at desc,x.id desc limit 1),
    (select x.created_at from public.chat_messages x where x.channel_id=me.channel_id and x.author_id is distinct from me.user_id and x.deleted_at is null order by x.created_at desc,x.id desc limit 1),
    me.starred,me.notify,me.last_read_at,hd.meeting_id,hd.started_at,hd.participant_ids,me.section_id,
    (select count(*)::integer from public.chat_messages x where x.channel_id=me.channel_id and x.pinned_at is not null and x.deleted_at is null)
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
  where me.org_id=p_org_id and me.user_id=(select auth.uid()) and (select private.chat_read_allowed(p_org_id))
  order by c.created_at,c.id;
$$;
revoke all on function public.chat_overview(uuid) from public,anon,service_role;
grant execute on function public.chat_overview(uuid) to authenticated;

-- The count of public.chat_activity(p_org_id,null,null,<last look>) from
-- 20261124110000_team_chat_slack_follow.sql, capped at one feed page of 50. Policies limited
-- that feed to the caller's channels, so the channel membership is explicit here.
create or replace function public.chat_activity_unread(p_org_id uuid)
returns integer language sql stable security definer set search_path='' as $$
  select count(*)::integer from (
    select 1 from public.chat_messages m
    where (select private.chat_read_allowed(p_org_id))
      and m.org_id=p_org_id and m.deleted_at is null and m.author_id is distinct from (select auth.uid())
      and m.channel_id in (select cm.channel_id from public.chat_channel_members cm where cm.org_id=p_org_id and cm.user_id=(select auth.uid()))
      and m.created_at>coalesce((select s.activity_seen_at from public.chat_feed_reads s
        where s.org_id=p_org_id and s.user_id=(select auth.uid())),'-infinity'::timestamptz)
      and (m.mentions @> array[(select auth.uid())] or m.broadcast_ids @> array[(select auth.uid())]
        or (m.parent_id is not null and (
          exists(select 1 from public.chat_messages p where p.channel_id=m.channel_id and p.id=m.parent_id and p.author_id=(select auth.uid()))
          or exists(select 1 from public.chat_messages r where r.channel_id=m.channel_id and r.parent_id=m.parent_id
            and r.author_id=(select auth.uid()) and r.created_at<=m.created_at))))
    limit 50) activity;
$$;
revoke all on function public.chat_activity_unread(uuid) from public,anon,service_role;
grant execute on function public.chat_activity_unread(uuid) to authenticated;
