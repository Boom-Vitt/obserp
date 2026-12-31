-- Chat read RPCs as security definer (#748). Fake data only. For every fixture user the
-- definer chat_overview and chat_activity_unread return what the invoker versions they
-- replaced returned through row policies, and the workspace, channel and module guards hold.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.rid(n integer) returns uuid language sql immutable as $$
  select ('c4a80000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.act_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.rid(n),'session_id',pg_temp.rid(n+1000))::text,true);
$$;

-- The replaced invoker bodies, verbatim, as the reference.
create function pg_temp.invoker_overview(p_org_id uuid)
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
create function pg_temp.invoker_unread(p_org_id uuid)
returns integer language sql stable security invoker set search_path='' as $$
  select count(*)::integer from public.chat_activity(p_org_id,null,null,coalesce((select s.activity_seen_at
    from public.chat_feed_reads s where s.org_id=p_org_id and s.user_id=(select auth.uid())),'-infinity'::timestamptz));
$$;

-- 1 owner; 2 member of every channel; 3 member who left Finance; 4 view-only role; 5 deactivated;
-- 6 owner of another workspace; 7 member whose role lost chat; 8 member of the other workspace.
insert into auth.users(id,email,email_confirmed_at) select pg_temp.rid(n),'chat-read-'||n||'@example.invalid',now() from generate_series(1,8) n;
insert into auth.sessions(id,user_id,created_at,updated_at) select pg_temp.rid(n+1000),pg_temp.rid(n),now(),now() from generate_series(1,8) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.rid(10),'Synthetic chat reads','synthetic-chat-reads'),(pg_temp.rid(20),'Synthetic other chat','synthetic-other-chat');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.rid(10),pg_temp.rid(1),'owner'),(pg_temp.rid(10),pg_temp.rid(2),'member'),(pg_temp.rid(10),pg_temp.rid(3),'member'),
  (pg_temp.rid(10),pg_temp.rid(4),'member'),(pg_temp.rid(10),pg_temp.rid(5),'member'),(pg_temp.rid(10),pg_temp.rid(7),'member'),
  (pg_temp.rid(20),pg_temp.rid(6),'owner'),(pg_temp.rid(20),pg_temp.rid(8),'member');
create temp table ch(name text primary key,id uuid not null);
grant select,insert on ch to authenticated;
create function pg_temp.ch(target text) returns uuid language sql stable as $$ select id from ch where name=target; $$;

select pg_temp.act_as(1);
set local role authenticated;
insert into ch values
  ('general',public.chat_create_channel(pg_temp.rid(10),'public','General',array[pg_temp.rid(2),pg_temp.rid(3),pg_temp.rid(4),pg_temp.rid(5),pg_temp.rid(7)])),
  ('finance',public.chat_create_channel(pg_temp.rid(10),'private','Finance',array[pg_temp.rid(2),pg_temp.rid(3)])),
  ('group',public.chat_create_channel(pg_temp.rid(10),'group',null,array[pg_temp.rid(2),pg_temp.rid(3)])),
  ('dm',public.chat_create_channel(pg_temp.rid(10),'dm',null,array[pg_temp.rid(4)]));
insert into public.chat_messages(id,org_id,channel_id,author_id,body,mentions) values
  (pg_temp.rid(100),pg_temp.rid(10),pg_temp.ch('general'),pg_temp.rid(1),'Hello',array[pg_temp.rid(2),pg_temp.rid(3)]),
  (pg_temp.rid(101),pg_temp.rid(10),pg_temp.ch('general'),pg_temp.rid(1),'Pinned notice','{}'),
  (pg_temp.rid(120),pg_temp.rid(10),pg_temp.ch('finance'),pg_temp.rid(1),'Close the month',array[pg_temp.rid(2),pg_temp.rid(3)]),
  (pg_temp.rid(140),pg_temp.rid(10),pg_temp.ch('dm'),pg_temp.rid(1),'Private hello','{}');
insert into public.chat_messages(id,org_id,channel_id,author_id,body,broadcast) values
  (pg_temp.rid(102),pg_temp.rid(10),pg_temp.ch('general'),pg_temp.rid(1),'Everyone','channel');
select public.chat_pin_message(pg_temp.rid(101),true);
select pg_temp.act_as(2);
insert into public.chat_messages(id,org_id,channel_id,author_id,body) values(pg_temp.rid(110),pg_temp.rid(10),pg_temp.ch('general'),pg_temp.rid(2),'Thread by 2');
select pg_temp.act_as(3);
insert into public.chat_messages(id,org_id,channel_id,parent_id,author_id,body) values
  (pg_temp.rid(112),pg_temp.rid(10),pg_temp.ch('general'),pg_temp.rid(110),pg_temp.rid(3),'Reply by 3'),
  (pg_temp.rid(121),pg_temp.rid(10),pg_temp.ch('finance'),pg_temp.rid(120),pg_temp.rid(3),'Finance reply by 3');
insert into public.chat_messages(id,org_id,channel_id,author_id,body,mentions) values(pg_temp.rid(130),pg_temp.rid(10),pg_temp.ch('group'),pg_temp.rid(3),'For 2',array[pg_temp.rid(2)]);
select pg_temp.act_as(1);
insert into public.chat_messages(id,org_id,channel_id,parent_id,author_id,body) values
  (pg_temp.rid(111),pg_temp.rid(10),pg_temp.ch('general'),pg_temp.rid(110),pg_temp.rid(1),'Owner reply'),
  (pg_temp.rid(113),pg_temp.rid(10),pg_temp.ch('general'),pg_temp.rid(110),pg_temp.rid(1),'Owner reply after 3');
insert into public.chat_messages(id,org_id,channel_id,author_id,body) values(pg_temp.rid(114),pg_temp.rid(10),pg_temp.ch('general'),pg_temp.rid(1),'Deleted later');
select pg_temp.act_as(6);
insert into ch values('other',public.chat_create_channel(pg_temp.rid(20),'public','Other general',array[pg_temp.rid(8)]));
insert into public.chat_messages(id,org_id,channel_id,author_id,body,mentions) values(pg_temp.rid(150),pg_temp.rid(20),pg_temp.ch('other'),pg_temp.rid(6),'Other workspace',array[pg_temp.rid(8)]);
select pg_temp.act_as(4);
select public.chat_mark_activity_seen(pg_temp.rid(10));
reset role;

-- The newest message is deleted; 3 leaves Finance, after which its thread gets another reply.
update public.chat_messages set deleted_at=now() where id=pg_temp.rid(114);
delete from public.chat_channel_members where channel_id=pg_temp.ch('finance') and user_id=pg_temp.rid(3);
select pg_temp.act_as(1);
set local role authenticated;
insert into public.chat_messages(id,org_id,channel_id,parent_id,author_id,body) values(pg_temp.rid(122),pg_temp.rid(10),pg_temp.ch('finance'),pg_temp.rid(120),pg_temp.rid(1),'Reply after 3 left');
reset role;
update public.chat_channel_members set last_read_at=now()-interval '1 hour';
-- 4 may only view; 7 keeps every module but chat; 5 is deactivated.
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
  select 'custom_748000000001','Synthetic chat viewer','ผู้ดูแชตทดสอบ','member',max(position)+1,pg_temp.rid(10) from public.roles;
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
  select 'custom_748000000002','Synthetic no chat','ไม่มีแชตทดสอบ','member',max(position)+1,pg_temp.rid(10) from public.roles;
insert into public.role_permissions(role_key,permission_key) select 'custom_748000000001',key from public.permissions where key like '%:access';
insert into public.role_permissions(role_key,permission_key) select 'custom_748000000002',key from public.permissions where key like '%:access' and key<>'chat:access';
delete from public.user_roles where org_id=pg_temp.rid(10) and user_id in (pg_temp.rid(4),pg_temp.rid(7));
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.rid(10),pg_temp.rid(4),'custom_748000000001'),(pg_temp.rid(10),pg_temp.rid(7),'custom_748000000002');
update public.memberships set deactivated_at=now() where org_id=pg_temp.rid(10) and user_id=pg_temp.rid(5);

create function pg_temp.same_as_invoker(n integer) returns setof text language plpgsql as $$
declare org uuid;
begin
  perform pg_temp.act_as(n);
  set local role authenticated;
  foreach org in array array[pg_temp.rid(10),pg_temp.rid(20)] loop
    return next is(array(select o::text from public.chat_overview(org) o),array(select o::text from pg_temp.invoker_overview(org) o),
      format('user %s: the overview of workspace %s equals the invoker version',n,right(org::text,2)));
    return next is(public.chat_activity_unread(org),pg_temp.invoker_unread(org),
      format('user %s: unread activity in workspace %s equals the invoker version',n,right(org::text,2)));
  end loop;
  reset role;
end;
$$;
select pg_temp.same_as_invoker(n) from generate_series(1,8) n;

select pg_temp.act_as(2);
set local role authenticated;
select is((select array_agg(name order by name) from public.chat_overview(pg_temp.rid(10)) where name is not null),array['Finance','General'],'a member of every channel reads each named channel');
select is((select count(*)::int from public.chat_overview(pg_temp.rid(10))),3,'and the group room');
select is((select latest_message_id from public.chat_overview(pg_temp.rid(10)) where channel_id=pg_temp.ch('general')),pg_temp.rid(113),'a deleted message is never the latest one');
select is((select pinned_count from public.chat_overview(pg_temp.rid(10)) where channel_id=pg_temp.ch('general')),1,'the pinned message is counted');
select ok(public.chat_activity_unread(pg_temp.rid(10))>0,'a mentioned member has unread activity');
select is((select count(*)::int from public.chat_overview(pg_temp.rid(20))),0,'a member reads nothing of another workspace');
select is(public.chat_activity_unread(pg_temp.rid(20)),0,'and has no activity there');

select pg_temp.act_as(3);
select is((select count(*)::int from public.chat_overview(pg_temp.rid(10)) where channel_id=pg_temp.ch('finance')),0,'a channel the member left is not in the overview');
create temp table leak as select public.chat_activity_unread(pg_temp.rid(10)) n;
reset role;
-- Without the channel restriction, the Finance mention and the reply after 3 left would count.
select ok((select n from leak)<(select count(*)::int from public.chat_messages m where m.org_id=pg_temp.rid(10) and m.deleted_at is null
  and m.author_id<>pg_temp.rid(3) and (m.mentions @> array[pg_temp.rid(3)] or m.broadcast_ids @> array[pg_temp.rid(3)]
    or m.parent_id in (pg_temp.rid(110),pg_temp.rid(120)))),'activity from a channel the member left is not counted');
select ok((select n from leak)>0,'activity in the member''s own channels still counts');

select pg_temp.act_as(4);
set local role authenticated;
select is((select count(*)::int from public.chat_overview(pg_temp.rid(10))),2,'a view-only role reads its General and direct message channels');
select is(public.chat_activity_unread(pg_temp.rid(10)),0,'opening the feed clears unread activity');
select pg_temp.act_as(5);
select is((select count(*)::int from public.chat_overview(pg_temp.rid(10))),0,'a deactivated member reads no channels');
select is(public.chat_activity_unread(pg_temp.rid(10)),0,'and no activity');
select pg_temp.act_as(7);
select is((select count(*)::int from public.chat_overview(pg_temp.rid(10))),0,'a role without the chat module reads no channels');
select is(public.chat_activity_unread(pg_temp.rid(10)),0,'and no activity');
select pg_temp.act_as(6);
select is((select count(*)::int from public.chat_overview(pg_temp.rid(10))),0,'the owner of another workspace reads none of these channels');
select is(public.chat_activity_unread(pg_temp.rid(10)),0,'and none of this activity');
select pg_temp.act_as(8);
select is((select count(*)::int from public.chat_overview(pg_temp.rid(20))),1,'a member of the other workspace reads its own channel');
select is(public.chat_activity_unread(pg_temp.rid(20)),1,'and its own mention');
reset role;

-- A signed-in session that no longer exists reads nothing.
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.rid(2),'session_id',pg_temp.rid(9999))::text,true);
set local role authenticated;
select is((select count(*)::int from public.chat_overview(pg_temp.rid(10))),0,'a revoked session reads no channels');
select is(public.chat_activity_unread(pg_temp.rid(10)),0,'and no activity');
reset role;

set local role anon;
select throws_ok($$select public.chat_overview(pg_temp.rid(10))$$,'42501',null,'anonymous sessions cannot call the overview');
select throws_ok($$select public.chat_activity_unread(pg_temp.rid(10))$$,'42501',null,'anonymous sessions cannot count activity');
reset role;
select ok((select bool_and(p.prosecdef and p.proconfig=array['search_path=""']) from pg_proc p
  where p.oid in ('public.chat_overview(uuid)'::regprocedure,'public.chat_activity_unread(uuid)'::regprocedure,'private.chat_read_allowed(uuid)'::regprocedure)),
  'the reads run as definer with an empty search path');
select ok(not has_function_privilege('anon','private.chat_read_allowed(uuid)','execute') and not has_function_privilege('public','public.chat_overview(uuid)','execute'),
  'only signed-in members can execute them');
select has_index('public','chat_messages','chat_messages_latest_idx','the newest-message lookup has a matching index');

select * from finish();
rollback;
