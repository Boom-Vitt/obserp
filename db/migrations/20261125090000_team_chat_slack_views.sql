-- Team chat: a channel's files and links, who replied in a thread, private sidebar sections, a
-- sent-messages list and the pinned-message count. Additive only; every command uses the session actor.
-- Applies on top of 20261124110000_team_chat_slack_follow.sql, whose thread list (chat_my_threads)
-- and thread read state stay as they are.

-- Files & links: a channel's attachments and the messages that carry a web address, newest first.
-- ponytail: walks the channel newest first until 50 match; add a per-channel link table if that gets slow.
create function public.chat_channel_files(p_channel_id uuid,p_before timestamptz default null,p_before_id uuid default null)
returns setof public.chat_messages language plpgsql stable security invoker set search_path='' as $$
begin
  if private.chat_member(p_channel_id) is not true then
    raise exception 'Channel access denied' using errcode='42501';
  end if;
  return query select m.* from public.chat_messages m
    where m.org_id=(select c.org_id from public.chat_channels c where c.id=p_channel_id)
      and m.channel_id=p_channel_id and m.deleted_at is null
      and (m.file_id is not null or m.body ~ 'https?://[^[:space:]/]')
      and (p_before is null or (m.created_at,m.id)<(p_before,p_before_id))
    order by m.created_at desc,m.id desc limit 50;
end;
$$;
revoke all on function public.chat_channel_files(uuid,timestamptz,uuid) from public,anon,service_role;
grant execute on function public.chat_channel_files(uuid,timestamptz,uuid) to authenticated;

-- Who replied in each of the given threads, most recent replier first, for the "4 replies" summary
-- and the people of a thread in "my threads". One call covers a whole page of messages. Tombstones
-- do not count as a reply from their author. Invoker rights, so RLS limits it to readable channels.
create function public.chat_thread_repliers(p_message_ids uuid[])
returns table(message_id uuid,user_ids uuid[]) language sql stable security invoker set search_path='' as $$
  select r.parent_id,array_agg(r.author_id order by r.latest desc,r.author_id)
  from (select m.parent_id,m.author_id,max(m.created_at) latest
    from public.chat_messages p join public.chat_messages m on m.channel_id=p.channel_id and m.parent_id=p.id
    where p.id=any(p_message_ids) and cardinality(p_message_ids)<=1000
      and m.author_id is not null and m.deleted_at is null
    group by m.parent_id,m.author_id) r
  group by r.parent_id;
$$;
revoke all on function public.chat_thread_repliers(uuid[]) from public,anon,service_role;
grant execute on function public.chat_thread_repliers(uuid[]) to authenticated;

-- Sidebar sections: a person's own named groups of channels. Nobody else reads or writes them.
create table public.chat_sections (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  user_id uuid not null,
  name text not null check(name=btrim(name) and length(name) between 1 and 80),
  position integer not null default 0,
  created_at timestamptz not null default now(),
  unique(org_id,user_id,id),
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete cascade
);
alter table public.chat_sections enable row level security;
alter table public.chat_sections force row level security;
revoke all on public.chat_sections from public,anon,authenticated,service_role;
grant select,delete on public.chat_sections to authenticated;
grant insert(org_id,user_id,name) on public.chat_sections to authenticated;
grant update(name,position) on public.chat_sections to authenticated;
create policy chat_sections_read on public.chat_sections for select to authenticated
  using(user_id=(select auth.uid()) and private.is_org_member(org_id) and 'chat:access'=any(public.my_permissions(org_id)));
create policy chat_sections_add on public.chat_sections for insert to authenticated
  with check(user_id=(select auth.uid()) and private.is_org_member(org_id) and 'chat:access'=any(public.my_permissions(org_id)));
create policy chat_sections_change on public.chat_sections for update to authenticated
  using(user_id=(select auth.uid()) and private.is_org_member(org_id) and 'chat:access'=any(public.my_permissions(org_id)))
  with check(user_id=(select auth.uid()) and private.is_org_member(org_id) and 'chat:access'=any(public.my_permissions(org_id)));
create policy chat_sections_remove on public.chat_sections for delete to authenticated
  using(user_id=(select auth.uid()) and private.is_org_member(org_id) and 'chat:access'=any(public.my_permissions(org_id)));

-- A new section goes last; a person keeps at most 50.
create function private.chat_section_guard()
returns trigger language plpgsql security definer set search_path='' as $$
declare taken integer; last integer;
begin
  select count(*),max(position) into taken,last from public.chat_sections where org_id=new.org_id and user_id=new.user_id;
  if taken>=50 then raise exception 'Too many sections' using errcode='23514'; end if;
  new.position:=coalesce(last+1,0);
  return new;
end;
$$;
revoke all on function private.chat_section_guard() from public,anon,authenticated,service_role;
create trigger chat_section_guard before insert on public.chat_sections
  for each row execute function private.chat_section_guard();

-- Sections take the order of the given ids. RLS leaves anyone else's sections untouched.
create function public.chat_reorder_sections(p_org_id uuid,p_section_ids uuid[])
returns void language sql security invoker set search_path='' as $$
  update public.chat_sections s set position=o.ord::integer
    from unnest(p_section_ids) with ordinality o(id,ord)
    where s.id=o.id and s.org_id=p_org_id and s.user_id=(select auth.uid());
$$;
revoke all on function public.chat_reorder_sections(uuid,uuid[]) from public,anon,service_role;
grant execute on function public.chat_reorder_sections(uuid,uuid[]) to authenticated;

-- A channel sits in at most one of the member's own sections, written like the star flag. The key
-- carries the member, so a channel cannot be filed under someone else's section; deleting a section
-- returns its channels to the default list.
alter table public.chat_channel_members add column section_id uuid,
  add foreign key(org_id,user_id,section_id) references public.chat_sections(org_id,user_id,id) on delete set null(section_id);
create index chat_channel_members_section_idx on public.chat_channel_members(org_id,user_id,section_id);
grant update(section_id) on public.chat_channel_members to authenticated;

-- Sent messages: the caller's own messages in channels they can still read, newest first.
create index chat_messages_sent_idx on public.chat_messages(author_id,created_at desc,id desc);
create function public.chat_sent(p_org_id uuid,p_before timestamptz default null,p_before_id uuid default null)
returns setof public.chat_messages language sql stable security invoker set search_path='' as $$
  select m.* from public.chat_messages m
  where m.org_id=p_org_id and m.author_id=(select auth.uid()) and m.deleted_at is null
    and (p_before is null or (m.created_at,m.id)<(p_before,p_before_id))
  order by m.created_at desc,m.id desc limit 50;
$$;
revoke all on function public.chat_sent(uuid,timestamptz,uuid) from public,anon,service_role;
grant execute on function public.chat_sent(uuid,timestamptz,uuid) to authenticated;

-- The live payload also carries the section, so a move applies in every open tab, and the number of
-- pinned messages, so the channel header needs no query of its own. Every earlier column is unchanged.
drop function public.chat_overview(uuid);
create function public.chat_overview(p_org_id uuid)
returns table(channel_id uuid,kind text,name text,activity_seq bigint,member_count integer,unread_count integer,mention_count integer,muted boolean,topic text,archived boolean,created_by uuid,latest_message_id uuid,latest_message_at timestamptz,starred boolean,notify text,last_read_at timestamptz,huddle_meeting_id uuid,huddle_started_at timestamptz,huddle_participant_ids uuid[],section_id uuid,pinned_count integer)
language sql stable security invoker set search_path='' as $$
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
  where me.org_id=p_org_id and me.user_id=(select auth.uid()) order by c.created_at,c.id;
$$;
revoke all on function public.chat_overview(uuid) from public,anon,service_role;
grant execute on function public.chat_overview(uuid) to authenticated;

insert into private.guardrail_table_rules values
 ('public','chat_sections','module','{chat}','{chat}','Chat module plus workspace membership; rows are private to their owner');
do $$
declare target text;
begin
 foreach target in array array['chat_sections'] loop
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
