-- Team chat RLS per role. Run on a disposable migrated database.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.chat_id(n integer) returns uuid language sql immutable as $$
  select ('c4a70000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.act_as(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.chat_id(n),'session_id',pg_temp.chat_id(n+1000))::text,true);
$$;
-- 1 owner, 2 admin, 3 accountant, 4 member, 5 second member, 6 owner of another workspace.
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.chat_id(1),'chat-owner@example.invalid',now()),
  (pg_temp.chat_id(2),'chat-admin@example.invalid',now()),
  (pg_temp.chat_id(3),'chat-accountant@example.invalid',now()),
  (pg_temp.chat_id(4),'chat-member@example.invalid',now()),
  (pg_temp.chat_id(5),'chat-member-two@example.invalid',now()),
  (pg_temp.chat_id(6),'chat-outsider@example.invalid',now());
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.chat_id(n+1000),pg_temp.chat_id(n),now(),now() from generate_series(1,6) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.chat_id(10),'Chat workspace','chat-test-a'),
  (pg_temp.chat_id(20),'Other chat workspace','chat-test-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.chat_id(10),pg_temp.chat_id(1),'owner'),
  (pg_temp.chat_id(10),pg_temp.chat_id(2),'admin'),
  (pg_temp.chat_id(10),pg_temp.chat_id(3),'accountant'),
  (pg_temp.chat_id(10),pg_temp.chat_id(4),'member'),
  (pg_temp.chat_id(10),pg_temp.chat_id(5),'member'),
  (pg_temp.chat_id(20),pg_temp.chat_id(6),'owner');
create temp table chat_ids(name text primary key,id uuid not null);
grant select,insert on chat_ids to authenticated;
create function pg_temp.ch(target text) returns uuid language sql stable as $$ select id from chat_ids where name=target; $$;

select ok((select count(*)=4 and bool_and(relrowsecurity and relforcerowsecurity) from pg_class where oid in
  ('public.chat_channels'::regclass,'public.chat_channel_members'::regclass,'public.chat_messages'::regclass,'public.chat_reactions'::regclass)),
  'all four chat tables enable and force RLS');

select is((select count(*)::int from public.privacy_classification p join pg_class c on c.relname=p.table_name join pg_namespace n on n.oid=c.relnamespace where n.nspname='public' and c.relname like 'chat\_%' and c.relkind<>'r'),0,'the privacy catalog records chat table columns rather than index attributes');

-- Owner creates one channel of each kind.
select pg_temp.act_as(1);
set local role authenticated;
insert into chat_ids values
  ('general',public.chat_create_channel(pg_temp.chat_id(10),'public','General',array[pg_temp.chat_id(2)])),
  ('finance',public.chat_create_channel(pg_temp.chat_id(10),'private','Finance',array[pg_temp.chat_id(3)])),
  ('group',public.chat_create_channel(pg_temp.chat_id(10),'group',null,array[pg_temp.chat_id(2),pg_temp.chat_id(4)])),
  ('dm',public.chat_create_channel(pg_temp.chat_id(10),'dm',null,array[pg_temp.chat_id(4)]));
select is(public.chat_create_channel(pg_temp.chat_id(10),'dm',null,array[pg_temp.chat_id(4)]),pg_temp.ch('dm'),'a direct message between the same two people is reused');
select is((select count(*)::int from public.chat_channels),4,'the owner reads the four channels they belong to');
select is((select count(*)::int from public.chat_channel_members where channel_id=pg_temp.ch('group')),3,'a group room holds its creator and the invited people');
select throws_ok($$select public.chat_create_channel(pg_temp.chat_id(10),'dm',null,array[pg_temp.chat_id(1)])$$,'23514',null,'a direct message with yourself is rejected');
select throws_ok($$select public.chat_create_channel(pg_temp.chat_id(10),'group',null,array[pg_temp.chat_id(2)])$$,'23514',null,'a group room needs at least three people');
select throws_ok($$select public.chat_create_channel(pg_temp.chat_id(10),'private','Leak',array[pg_temp.chat_id(6)])$$,'23514',null,'people outside the workspace cannot be invited');
select throws_ok($$select public.chat_create_channel(pg_temp.chat_id(10),'broadcast','X',null)$$,'23514',null,'unknown channel kinds are rejected');
select throws_ok($$select public.chat_create_channel(pg_temp.chat_id(10),'public','  ',null)$$,'23514',null,'a channel needs a name');
select throws_ok($$select public.chat_create_channel(pg_temp.chat_id(10),'public','general',null)$$,'23505',null,'public channel names are unique without regard to case');
select throws_ok($$insert into public.chat_channels(org_id,kind,name) values(pg_temp.chat_id(10),'public','Direct insert')$$,'42501',null,'channels are created only through the command');

-- Messages, threads and mentions.
insert into public.chat_messages(id,org_id,channel_id,author_id,body,mentions) values
  (pg_temp.chat_id(100),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'Welcome @Admin',array[pg_temp.chat_id(2),pg_temp.chat_id(3),pg_temp.chat_id(6)]),
  (pg_temp.chat_id(101),pg_temp.chat_id(10),pg_temp.ch('finance'),pg_temp.chat_id(1),'Month-end close starts Monday','{}'),
  (pg_temp.chat_id(102),pg_temp.chat_id(10),pg_temp.ch('dm'),pg_temp.chat_id(1),'Private hello','{}');
select is((select mentions from public.chat_messages where id=pg_temp.chat_id(100)),array[pg_temp.chat_id(2)],'only channel members are recorded as mentioned');
insert into public.chat_messages(id,org_id,channel_id,parent_id,author_id,body) values
  (pg_temp.chat_id(110),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(100),pg_temp.chat_id(1),'First reply');
select is((select reply_count from public.chat_messages where id=pg_temp.chat_id(100)),1,'a reply is counted on its thread root');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,parent_id,author_id,body) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(110),pg_temp.chat_id(1),'Nested')$$,'23514',null,'a reply cannot start a nested thread');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,parent_id,author_id,body) values(pg_temp.chat_id(10),pg_temp.ch('finance'),pg_temp.chat_id(100),pg_temp.chat_id(1),'Cross channel')$$,'23514',null,'a reply stays in the channel of its thread');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(2),'Spoofed')$$,'42501',null,'the author must be the signed-in person');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body) values(pg_temp.chat_id(20),pg_temp.ch('general'),pg_temp.chat_id(1),'Wrong workspace')$$,'42501',null,'a message keeps the workspace of its channel');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body,reply_count) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'Counter',9)$$,'42501',null,'thread counters are not writable');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'   ')$$,'23514',null,'an empty message is rejected');
select throws_ok($$update public.chat_messages set body='Edited' where id=pg_temp.chat_id(100)$$,'42501',null,'direct message updates are forbidden; revisions use the command');
select throws_ok($$delete from public.chat_messages where id=pg_temp.chat_id(100)$$,'42501',null,'physical message deletion is forbidden');
reset role;

-- Admin: member of General and the group room only.
update public.chat_channel_members set last_read_at=now()-interval '1 hour';
select pg_temp.act_as(2);
set local role authenticated;
select is((select array_agg(name order by name) from public.chat_channels where kind<>'group'),array['General'],'an admin does not read private channels or direct messages they are not in');
select is((select count(*)::int from public.chat_messages),2,'an admin reads messages only in their channels');
select is((select unread_count from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),2,'messages from others are unread');
select is((select mention_count from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),1,'a mention is counted for the mentioned member');
select is((select count(*)::int from public.chat_overview(pg_temp.chat_id(10))),2,'the overview lists only joined channels');
select is((select member_count from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('group')),3,'the overview counts the members of a joined channel');
select lives_ok($$insert into public.chat_reactions(org_id,channel_id,message_id,user_id,emoji) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(100),pg_temp.chat_id(2),'👍')$$,'a member reacts to a message');
select is((select activity_seq from public.chat_channels where id=pg_temp.ch('general')),3::bigint,'messages and reactions advance the channel activity counter');
select throws_ok($$insert into public.chat_reactions(org_id,channel_id,message_id,user_id,emoji) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(100),pg_temp.chat_id(1),'👍')$$,'42501',null,'a reaction cannot be added for someone else');
select throws_ok($$insert into public.chat_reactions(org_id,channel_id,message_id,user_id,emoji) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(101),pg_temp.chat_id(2),'👍')$$,'23503',null,'a reaction stays in the channel of its message');
select throws_ok($$insert into public.chat_reactions(org_id,channel_id,message_id,user_id,emoji) values(pg_temp.chat_id(10),pg_temp.ch('finance'),pg_temp.chat_id(101),pg_temp.chat_id(2),'👍')$$,'42501',null,'a non-member cannot react in a private channel');
select public.chat_mark_read(pg_temp.ch('general'));
select is((select unread_count from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),0,'marking a channel read clears its unread count');
update public.chat_channel_members set last_read_at=now() where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(1);
reset role;
select ok((select last_read_at<now() from public.chat_channel_members where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(1)),'read state of another member is not writable');
set local role authenticated;
select throws_ok($$update public.chat_channel_members set joined_at=now() where user_id=pg_temp.chat_id(2)$$,'42501',null,'only the read marker of a membership is writable');
select throws_ok($$insert into public.chat_channel_members(org_id,channel_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('finance'),pg_temp.chat_id(2))$$,'42501',null,'nobody joins a private channel on their own');
select throws_ok($$insert into public.chat_channel_members(org_id,channel_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('dm'),pg_temp.chat_id(2))$$,'42501',null,'nobody joins a direct message of other people');
select lives_ok($$insert into public.chat_channel_members(org_id,channel_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('group'),pg_temp.chat_id(5))$$,'a member adds a colleague to a group room');
select throws_ok($$insert into public.chat_channel_members(org_id,channel_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('group'),pg_temp.chat_id(6))$$,'23503',null,'a person outside the workspace cannot be added');
reset role;

-- Accountant: member of Finance; General is listed but closed until joined.
select pg_temp.act_as(3);
set local role authenticated;
select is((select array_agg(name order by name) from public.chat_channels),array['Finance'],'an accountant sees only joined channels, with discovery separate');
select is((select array_agg(body) from public.chat_messages),array['Month-end close starts Monday'],'an accountant does not read a public channel before joining it');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(3),'Not yet a member')$$,'42501',null,'posting requires channel membership');
select lives_ok($$insert into public.chat_channel_members(org_id,channel_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(3))$$,'anyone in the workspace joins a public channel');
select is((select count(*)::int from public.chat_messages where channel_id=pg_temp.ch('general')),2,'joining opens the channel history');
select is((select count(*)::int from public.chat_reactions),1,'joining opens the channel reactions');
delete from public.chat_reactions;
select is((select count(*)::int from public.chat_reactions),1,'a member cannot remove the reaction of someone else');
reset role;

-- Member: in the group room and the direct message.
select pg_temp.act_as(4);
set local role authenticated;
select is((select array_agg(body) from public.chat_messages),array['Private hello'],'a member reads their direct message and nothing from channels they are not in');
select is((select count(*)::int from public.chat_channel_members where channel_id=pg_temp.ch('finance')),0,'the member list of a private channel is hidden from non-members');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body) values(pg_temp.chat_id(10),pg_temp.ch('finance'),pg_temp.chat_id(4),'Let me in')$$,'42501',null,'a member cannot post in a private channel they are not in');
delete from public.chat_channel_members where channel_id=pg_temp.ch('dm') and user_id=pg_temp.chat_id(4);
select is((select count(*)::int from public.chat_channel_members where channel_id=pg_temp.ch('dm')),2,'a direct message cannot be left');
delete from public.chat_channel_members where channel_id=pg_temp.ch('group') and user_id=pg_temp.chat_id(2);
delete from public.chat_channel_members where channel_id=pg_temp.ch('group') and user_id=pg_temp.chat_id(4);
select is((select count(*)::int from public.chat_channels where id=pg_temp.ch('group')),0,'leaving a group room closes it for that member only');
reset role;
select is((select count(*)::int from public.chat_channel_members where channel_id=pg_temp.ch('group')),3,'a member removes only their own membership');

-- Another workspace sees nothing and cannot write.
select pg_temp.act_as(6);
set local role authenticated;
select is((select count(*)::int from public.chat_channels),0,'another workspace reads no channels');
select is((select count(*)::int from public.chat_messages)+(select count(*)::int from public.chat_channel_members)+(select count(*)::int from public.chat_reactions),0,'another workspace reads no messages, members or reactions');
select is((select count(*)::int from public.chat_overview(pg_temp.chat_id(10))),0,'the overview of another workspace is empty');
select throws_ok($$select public.chat_create_channel(pg_temp.chat_id(10),'public','Intruder',null)$$,'42501',null,'another workspace cannot create a channel');
select throws_ok($$insert into public.chat_channel_members(org_id,channel_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(6))$$,'42501',null,'another workspace cannot join a public channel');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(6),'Intruder')$$,'42501',null,'another workspace cannot post');
reset role;

-- Anonymous sessions have no access at all.
set local role anon;
select throws_ok($$select count(*) from public.chat_messages$$,'42501',null,'anonymous sessions cannot read messages');
select throws_ok($$select public.chat_overview(pg_temp.chat_id(10))$$,'42501',null,'anonymous sessions cannot call the overview');
reset role;

-- Continuation behavior uses the same role fixtures and the real RLS policies.
select pg_temp.act_as(1);
set local role authenticated;
select lives_ok($$select public.chat_revise_message(pg_temp.chat_id(100),0,'แก้ไขข้อความเรื่องใบแจ้งหนี้',false,'{}')$$,'the author edits atomically');
select is((select body from public.chat_message_history where message_id=pg_temp.chat_id(100) and revision=0),'Welcome @Admin','history preserves the original content');
select is((select mentions from public.chat_messages where id=pg_temp.chat_id(100)),'{}'::uuid[],'editing removes stale mentions');
select throws_ok($$select public.chat_revise_message(pg_temp.chat_id(100),0,'stale',false)$$,'40001',null,'stale revisions cannot overwrite a newer edit');
select throws_ok($$select public.chat_revise_message(pg_temp.chat_id(100),null,'stale',false)$$,'40001',null,'null revision cannot bypass concurrency checks');
select is((select count(*)::int from public.chat_search(pg_temp.chat_id(10),'ใบแจ้งหนี้')),1,'Thai substring search finds unspaced content');
select is((select count(*)::int from public.chat_search(pg_temp.chat_id(10),'MONTH-END')),1,'English full-text search is case insensitive');
select lives_ok($$select public.chat_set_typing(pg_temp.ch('general'),true)$$,'a channel member may publish expiring typing state');
select is((select count(*)::int from public.chat_typing where channel_id=pg_temp.ch('general')),1,'typing is visible to a current member');
select throws_ok($$update public.chat_message_history set body='rewrite'$$,'42501',null,'history cannot be rewritten');
reset role;
update public.chat_typing set expires_at=now()-interval '1 second';
select pg_temp.act_as(2);
set local role authenticated;
select is((select count(*)::int from public.chat_typing),0,'expired typing is hidden by RLS');
select throws_ok($$select public.chat_revise_message(pg_temp.chat_id(100),1,'not mine',false)$$,'42501',null,'another member cannot edit the author message');
select is((select count(*)::int from public.chat_search(pg_temp.chat_id(10),'Month-end')),0,'search never leaks a private channel');
select is((select count(*)::int from public.chat_message_history where message_id=pg_temp.chat_id(100)),1,'another channel member may inspect history');
select lives_ok($$update public.chat_channel_members set muted=true where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2)$$,'members control their own mute');
reset role;
select pg_temp.act_as(1);
set local role authenticated;
insert into public.chat_messages(id,org_id,channel_id,author_id,body) values(pg_temp.chat_id(130),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'Muted message');
reset role;
select is((select count(*)::int from public.notifications where recipient_id=pg_temp.chat_id(2) and event in ('chat_message','chat_mentioned')),2,'muted channel does not create another notification');
select pg_temp.act_as(2);
set local role authenticated;
update public.chat_channel_members set muted=false where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2);
select public.register_mobile_push(pg_temp.chat_id(10),repeat('ab',32),'en');
insert into public.notification_preferences(org_id,user_id,event,push) values(pg_temp.chat_id(10),pg_temp.chat_id(2),'chat_message',true);
reset role;
select pg_temp.act_as(1);
set local role authenticated;
insert into public.chat_messages(id,org_id,channel_id,author_id,body) values(pg_temp.chat_id(131),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'Queued message');
reset role;
select is((select count(*)::int from private.mobile_push_deliveries where event='chat_message'),1,'opted-in mobile recipient gets a queue entry');
update public.memberships set deactivated_at=now() where org_id=pg_temp.chat_id(10) and user_id=pg_temp.chat_id(2);
select is((select count(*)::int from public.claim_mobile_push()),0,'deactivation revokes queued mobile delivery');
update public.memberships set deactivated_at=null where org_id=pg_temp.chat_id(10) and user_id=pg_temp.chat_id(2);
select pg_temp.act_as(1);
set local role authenticated;
select lives_ok($$select public.chat_revise_message(pg_temp.chat_id(100),1,'unused',true)$$,'the author soft deletes the message');
select is((select body from public.chat_messages where id=pg_temp.chat_id(100)),'[deleted]','deleted content is replaced by a tombstone');
select is((select reply_count from public.chat_messages where id=pg_temp.chat_id(100)),1,'edits and deletions preserve the thread reply count');
select is((select count(*)::int from public.chat_search(pg_temp.chat_id(10),'ใบแจ้งหนี้')),0,'search excludes deleted content');
select is((select count(*)::int from public.chat_message_history where message_id=pg_temp.chat_id(100)),2,'edit and deletion retain both historical revisions');
select throws_ok($$select public.chat_revise_message(pg_temp.chat_id(100),2,'resurrect',false)$$,'40001',null,'a deleted message cannot be resurrected');
-- Attach a drive file owned by a plain member, so staff bypass cannot mask revoked access.
reset role;
insert into public.chat_channel_members(org_id,channel_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('group'),pg_temp.chat_id(4));
insert into public.drive_files(id,org_id,name,created_by) values(pg_temp.chat_id(150),pg_temp.chat_id(10),'chat-fixture.txt',pg_temp.chat_id(4));
select pg_temp.act_as(4);
set local role authenticated;
insert into public.chat_messages(id,org_id,channel_id,author_id,body,file_id) values(pg_temp.chat_id(151),pg_temp.chat_id(10),pg_temp.ch('group'),pg_temp.chat_id(4),'Shared document',pg_temp.chat_id(150));
reset role;
select pg_temp.act_as(5);
set local role authenticated;
select is((select count(*)::int from public.drive_files where id=pg_temp.chat_id(150)),1,'the channel recipient reads a chat file from the local drive');
delete from public.chat_channel_members where channel_id=pg_temp.ch('group') and user_id=pg_temp.chat_id(5);
select is((select count(*)::int from public.drive_files where id=pg_temp.chat_id(150)),0,'leaving the channel revokes chat-derived file access');
select is((select count(*)::int from public.chat_channel_members where channel_id=pg_temp.ch('general')),0,'non-members cannot inspect channel participants');
select is((select count(*)::int from public.chat_channels where id=pg_temp.ch('general')),0,'non-members cannot inspect public channel activity');
select is((select count(*)::int from public.chat_discover(pg_temp.chat_id(10)) where id=pg_temp.ch('general')),1,'public discovery still permits joining without activity metadata');
select throws_ok($$select public.chat_set_typing(pg_temp.ch('general'),true)$$,'42501',null,'non-members cannot publish typing');
reset role;
select pg_temp.act_as(1);
set local role authenticated;
select lives_ok($$select public.chat_manage_channel(pg_temp.ch('general'),'General updated','Topic',true,null)$$,'the creator can rename, set a topic and archive');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'Archived write')$$,'23514',null,'archived channels reject new messages');
select throws_ok($$select public.chat_revise_message(pg_temp.chat_id(130),0,'Archived edit',false)$$,'23514',null,'archived channels reject edits');
select throws_ok($$insert into public.chat_reactions(org_id,channel_id,message_id,user_id,emoji) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(130),pg_temp.chat_id(1),'👍')$$,'23514',null,'archived channels reject new reactions');
reset role;
select pg_temp.act_as(5);
set local role authenticated;
select throws_ok($$insert into public.chat_channel_members(org_id,channel_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(5))$$,'23514',null,'even a non-member cannot join an archived public channel by ID');
reset role;
select pg_temp.act_as(1);
set local role authenticated;
select public.chat_manage_channel(pg_temp.ch('general'),'General','',false,null);
reset role;
-- A timestamp collision cannot make the next search page skip messages.
select pg_temp.act_as(1);
set local role authenticated;
insert into public.chat_messages(id,org_id,channel_id,author_id,body)
  select pg_temp.chat_id(300+n),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'Search collision fixture' from generate_series(1,55) n;
select is((select count(*)::int from public.chat_search(pg_temp.chat_id(10),'collision')),50,'search pages are bounded');
with cursor as (select id,created_at from public.chat_search(pg_temp.chat_id(10),'collision') offset 49 limit 1)
select is((select count(*)::int from cursor, lateral public.chat_search(pg_temp.chat_id(10),'collision',cursor.created_at,cursor.id)),5,'search keyset includes the ID when timestamps tie');
insert into public.chat_messages(org_id,channel_id,author_id,body) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'Literal 100%_complete');
select is((select count(*)::int from public.chat_search(pg_temp.chat_id(10),'%_')),1,'search treats wildcard characters as literal text');
reset role;
select pg_temp.act_as(2);
set local role authenticated;
update public.chat_channel_members set muted=true where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2);
reset role;
select is((select count(*)::int from public.claim_mobile_push()),1,'mute revokes that channel while another channel remains deliverable');
select is((select count(*)::int from private.mobile_push_deliveries q join public.chat_messages m on m.id::text=q.source_key where m.channel_id=pg_temp.ch('general')),0,'muted channel queue entries are removed before delivery');

-- Pins, saved messages, stars, mark unread, presence and the activity feed.
select ok((select count(*)=2 and bool_and(relrowsecurity and relforcerowsecurity) from pg_class where oid in
  ('public.chat_saved_messages'::regclass,'public.chat_presence'::regclass)),'saved messages and presence enable and force RLS');
create temp table pin_activity as select activity_seq from public.chat_channels where id=pg_temp.ch('general');
select pg_temp.act_as(2);
set local role authenticated;
select lives_ok($$select public.chat_pin_message(pg_temp.chat_id(130),true)$$,'any channel member pins a message');
select lives_ok($$select public.chat_pin_message(pg_temp.chat_id(130),true)$$,'pinning a pinned message is accepted');
select is((select pinned_by from public.chat_messages where id=pg_temp.chat_id(130) and pinned_at is not null),pg_temp.chat_id(2),'a pin records who pinned and when');
select throws_ok($$select public.chat_pin_message(pg_temp.chat_id(100),true)$$,'23514',null,'a deleted message cannot be pinned');
select throws_ok($$select public.chat_pin_message(pg_temp.chat_id(101),true)$$,'42501',null,'a non-member cannot pin in a private channel');
select throws_ok($$update public.chat_messages set pinned_at=now() where id=pg_temp.chat_id(131)$$,'42501',null,'pins are written only through the command');
reset role;
select is((select activity_seq from public.chat_channels where id=pg_temp.ch('general')),(select activity_seq+1 from pin_activity),'a pin change advances the channel activity counter once');
select pg_temp.act_as(2);
set local role authenticated;
select lives_ok($$select public.chat_pin_message(pg_temp.chat_id(130),false)$$,'any channel member unpins');
select ok((select pinned_at is null and pinned_by is null from public.chat_messages where id=pg_temp.chat_id(130)),'unpinning clears the pin');
select lives_ok($$insert into public.chat_saved_messages(org_id,channel_id,message_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(130),pg_temp.chat_id(2))$$,'a member saves a message for later');
select throws_ok($$insert into public.chat_saved_messages(org_id,channel_id,message_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(131),pg_temp.chat_id(1))$$,'42501',null,'a message cannot be saved for someone else');
select throws_ok($$insert into public.chat_saved_messages(org_id,channel_id,message_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('finance'),pg_temp.chat_id(101),pg_temp.chat_id(2))$$,'42501',null,'a message in an unreadable channel cannot be saved');
select throws_ok($$insert into public.chat_saved_messages(org_id,channel_id,message_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(101),pg_temp.chat_id(2))$$,'23503',null,'a saved message stays in the channel of its message');
select lives_ok($$update public.chat_channel_members set starred=true where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2)$$,'members star their own channel');
select is((select starred from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),true,'the overview carries the star');
select is((select starred from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('group')),false,'other channels stay unstarred');
select public.chat_mark_read(pg_temp.ch('general'));
select is((select unread_count from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),0,'the channel is read before marking unread');
select public.chat_mark_unread(pg_temp.chat_id(131));
select ok((select unread_count>0 from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),'marking unread from a message makes it count again');
select ok((select last_read_at<(select created_at from public.chat_messages where id=pg_temp.chat_id(131)) from public.chat_channel_members where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2)),'the read position sits just before the message');
select lives_ok($$select public.chat_heartbeat(pg_temp.chat_id(10))$$,'a chat member reports presence');
select lives_ok($$select public.chat_set_status(pg_temp.chat_id(10),'🌴','On leave',now()+interval '1 day')$$,'a member sets a status with an expiry');
select throws_ok($$select public.chat_set_status(pg_temp.chat_id(10),'two words','')$$,'23514',null,'a status emoji is one short token');
select throws_ok($$select public.chat_set_status(pg_temp.chat_id(10),'',repeat('x',101))$$,'23514',null,'a status text is bounded');
select throws_ok($$insert into public.chat_presence(org_id,user_id,status_text) values(pg_temp.chat_id(10),pg_temp.chat_id(2),'direct')$$,'42501',null,'presence is written only through the commands');
insert into public.chat_messages(id,org_id,channel_id,parent_id,author_id,body) values
  (pg_temp.chat_id(401),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(130),pg_temp.chat_id(2),'Reply from the admin');
reset role;
select pg_temp.act_as(1);
set local role authenticated;
select ok((select status_emoji='🌴' and status_text='On leave' and status_until>now() and last_seen_at is not null from public.chat_presence where user_id=pg_temp.chat_id(2)),'colleagues read presence and status');
select is((select count(*)::int from public.chat_saved_messages),0,'saved messages are private to their owner');
select is((select array_agg(id) from public.chat_activity(pg_temp.chat_id(10))),array[pg_temp.chat_id(401)],'a reply in a thread the caller started is in their activity');
insert into public.chat_messages(id,org_id,channel_id,parent_id,author_id,body,mentions) values
  (pg_temp.chat_id(400),pg_temp.chat_id(10),pg_temp.ch('general'),null,pg_temp.chat_id(1),'Ping @Admin',array[pg_temp.chat_id(2)]),
  (pg_temp.chat_id(402),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(130),pg_temp.chat_id(1),'Reply from the owner','{}');
reset role;
select pg_temp.act_as(2);
set local role authenticated;
select is((select array_agg(id order by id) from public.chat_activity(pg_temp.chat_id(10))),array[pg_temp.chat_id(400),pg_temp.chat_id(402)],'activity lists mentions and replies in threads the caller replied in, not their own messages');
select is((select count(*)::int from public.chat_activity(pg_temp.chat_id(10),(select created_at from public.chat_messages where id=pg_temp.chat_id(400)),pg_temp.chat_id(400))),0,'the activity keyset pages past the last item');
select public.chat_set_status(pg_temp.chat_id(10),'','');
select ok((select status_emoji is null and status_text='' and status_until is null and last_seen_at is not null from public.chat_presence where user_id=pg_temp.chat_id(2)),'clearing a status keeps the last seen time');
delete from public.chat_saved_messages where message_id=pg_temp.chat_id(130);
select is((select count(*)::int from public.chat_saved_messages),0,'a member removes their own saved message');
reset role;
select pg_temp.act_as(3);
set local role authenticated;
select is((select count(*)::int from public.chat_activity(pg_temp.chat_id(10))),0,'a member who was not mentioned and joined no thread has no activity');
reset role;
select pg_temp.act_as(6);
set local role authenticated;
select is((select count(*)::int from public.chat_presence)+(select count(*)::int from public.chat_saved_messages)+(select count(*)::int from public.chat_activity(pg_temp.chat_id(10))),0,'another workspace reads no presence, saved messages or activity');
select throws_ok($$select public.chat_heartbeat(pg_temp.chat_id(10))$$,'42501',null,'another workspace cannot report presence');
select throws_ok($$select public.chat_set_status(pg_temp.chat_id(10),'👀','Intruder')$$,'42501',null,'another workspace cannot set a status');
select throws_ok($$select public.chat_pin_message(pg_temp.chat_id(130),true)$$,'42501',null,'another workspace cannot pin');
reset role;
set local role anon;
select throws_ok($$select public.chat_heartbeat(pg_temp.chat_id(10))$$,'42501',null,'anonymous sessions cannot report presence');
select throws_ok($$select count(*) from public.chat_presence$$,'42501',null,'anonymous sessions cannot read presence');
reset role;

-- Notification levels, the read position, @channel/@here, scheduled messages and reminders.
select ok((select count(*)=2 and bool_and(relrowsecurity and relforcerowsecurity) from pg_class where oid in
  ('public.chat_scheduled_messages'::regclass,'public.chat_reminders'::regclass)),'scheduled messages and reminders enable and force RLS');
select pg_temp.act_as(2);
create temp table mention_before as select mention_count n from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general');
grant select on mention_before to authenticated;
set local role authenticated;
select is((select notify from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),'none','a muted channel reads as the none level');
select is((select last_read_at from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),
  (select last_read_at from public.chat_channel_members where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2)),'the overview carries the exact read position');
update public.chat_channel_members set muted=false where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2);
select is((select notify from public.chat_channel_members where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2)),'all','unmuting returns to the all level');
update public.chat_channel_members set muted=true where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2);
select is((select notify from public.chat_channel_members where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2)),'none','muting sets the none level');
update public.chat_channel_members set notify='mentions' where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2);
select is((select muted from public.chat_channel_members where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2)),false,'a level other than none unmutes');
select throws_ok($$update public.chat_channel_members set notify='loud' where user_id=pg_temp.chat_id(2)$$,'23514',null,'unknown notification levels are rejected');
reset role;
create temp table notice_before as select count(*)::int n from public.notifications where recipient_id=pg_temp.chat_id(2) and event='chat_message';
select pg_temp.act_as(1);
set local role authenticated;
insert into public.chat_messages(id,org_id,channel_id,author_id,body) values(pg_temp.chat_id(502),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'No mention here');
reset role;
select is((select count(*)::int from public.notifications where recipient_id=pg_temp.chat_id(2) and event='chat_message'),(select n from notice_before),'the mentions level skips an ordinary message');
set local role authenticated;
insert into public.chat_messages(id,org_id,channel_id,author_id,body,broadcast) values(pg_temp.chat_id(500),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'@here standup','here');
select is((select broadcast_ids from public.chat_messages where id=pg_temp.chat_id(500)),array[pg_temp.chat_id(2)],'@here reaches the members who are online, not the author');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body,broadcast) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'x','everyone')$$,'23514',null,'unknown broadcasts are rejected');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body,broadcast_ids) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'x',array[pg_temp.chat_id(3)])$$,'42501',null,'the reached members are not writable');
reset role;
select is((select count(*)::int from public.notifications where recipient_id=pg_temp.chat_id(2) and event='chat_message'),(select n+1 from notice_before),'the mentions level is notified by a broadcast');
select pg_temp.act_as(2);
set local role authenticated;
update public.chat_channel_members set notify='none' where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2);
reset role;
select pg_temp.act_as(1);
set local role authenticated;
insert into public.chat_messages(id,org_id,channel_id,author_id,body,broadcast) values(pg_temp.chat_id(501),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'@channel notice','channel');
select is((select array_agg(u order by u) from public.chat_messages m,unnest(m.broadcast_ids) u where m.id=pg_temp.chat_id(501)),array[pg_temp.chat_id(2),pg_temp.chat_id(3)],'@channel reaches every other member');
reset role;
select is((select count(*)::int from public.notifications where recipient_id=pg_temp.chat_id(2) and event='chat_message'),(select n+1 from notice_before),'a muted member is not notified by a broadcast');
select pg_temp.act_as(2);
set local role authenticated;
select is((select mention_count from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),(select n+2 from mention_before),'broadcasts count as mentions for the members they reached');
reset role;
select pg_temp.act_as(3);
set local role authenticated;
select is((select array_agg(id) from public.chat_activity(pg_temp.chat_id(10))),array[pg_temp.chat_id(501)],'a broadcast is in the activity of the members it reached only');
reset role;

select pg_temp.act_as(4);
set local role authenticated;
insert into chat_ids values('later',public.chat_schedule_message(pg_temp.ch('group'),'  Later hello ',now()+interval '1 hour',array[pg_temp.chat_id(1),pg_temp.chat_id(6)]));
select is((select body from public.chat_scheduled_messages where id=pg_temp.ch('later')),'Later hello','a member schedules a message and reads it back');
select throws_ok($$select public.chat_schedule_message(pg_temp.ch('group'),'Too late',now()-interval '1 second')$$,'23514',null,'a scheduled time must be in the future');
select throws_ok($$select public.chat_schedule_message(pg_temp.ch('group'),'   ',now()+interval '1 hour')$$,'23514',null,'an empty scheduled message is rejected');
select throws_ok($$select public.chat_schedule_message(pg_temp.ch('group'),'x',now()+interval '1 hour','{}',null,null,'everyone')$$,'23514',null,'an unknown scheduled broadcast is rejected');
select throws_ok($$select public.chat_schedule_message(pg_temp.ch('group'),'x',now()+interval '1 hour','{}',pg_temp.chat_id(100))$$,'23514',null,'a scheduled reply stays in the channel of its thread');
select throws_ok($$select public.chat_schedule_message(pg_temp.ch('finance'),'Let me in later',now()+interval '1 hour')$$,'42501',null,'scheduling requires channel membership');
select throws_ok($$insert into public.chat_scheduled_messages(org_id,channel_id,author_id,body,send_at) values(pg_temp.chat_id(10),pg_temp.ch('group'),pg_temp.chat_id(4),'Direct',now())$$,'42501',null,'scheduled messages are written only through the commands');
select throws_ok($$update public.chat_scheduled_messages set send_at=now()$$,'42501',null,'a scheduled time changes only through the command');
select lives_ok($$select public.chat_reschedule_message(pg_temp.ch('later'),'Later hello edited',now()+interval '2 hours',array[pg_temp.chat_id(1)])$$,'the author edits the text and time');
select throws_ok($$select public.chat_reschedule_message(pg_temp.ch('later'),'Later hello edited',now())$$,'23514',null,'a rescheduled time must be in the future');
reset role;
select pg_temp.act_as(1);
set local role authenticated;
select is((select count(*)::int from public.chat_scheduled_messages),0,'scheduled messages are private to their author');
select throws_ok($$select public.chat_reschedule_message(pg_temp.ch('later'),'Hijacked',now()+interval '1 hour')$$,'42501',null,'another member cannot edit a scheduled message');
delete from public.chat_scheduled_messages;
select is(public.chat_deliver_due(pg_temp.chat_id(10)),0,'nothing is delivered before its time');
reset role;
select is((select count(*)::int from public.chat_scheduled_messages),1,'another member cannot cancel a scheduled message');
update public.chat_scheduled_messages set send_at=now()-interval '1 minute';
set local role authenticated;
select is(public.chat_deliver_due(pg_temp.chat_id(10)),1,'any open chat in the workspace delivers what is due');
select is((select array_agg(author_id) from public.chat_messages where channel_id=pg_temp.ch('group') and body='Later hello edited' and mentions=array[pg_temp.chat_id(1)]),array[pg_temp.chat_id(4)],'a due message is posted once as its author');
select is(public.chat_deliver_due(pg_temp.chat_id(10)),0,'a delivered message is not sent again');
reset role;
select is((select count(*)::int from public.chat_scheduled_messages),0,'a delivered message leaves the schedule');
select pg_temp.act_as(4);
set local role authenticated;
insert into chat_ids values('refused',public.chat_schedule_message(pg_temp.ch('group'),'Never posted',now()+interval '1 hour'));
reset role;
update public.chat_scheduled_messages set send_at=now()-interval '1 minute';
update public.chat_channels set archived=true where id=pg_temp.ch('group');
select pg_temp.act_as(1);
set local role authenticated;
select is(public.chat_deliver_due(pg_temp.chat_id(10)),0,'a due message obeys the rules of a direct send at that moment');
reset role;
select is((select status from public.chat_scheduled_messages where id=pg_temp.ch('refused')),'failed','a message that could not be sent is kept as failed');
select is((select count(*)::int from public.chat_messages where body='Never posted'),0,'a refused message is not posted');
update public.chat_channels set archived=false where id=pg_temp.ch('group');
select pg_temp.act_as(4);
set local role authenticated;
select lives_ok($$select public.chat_reschedule_message(pg_temp.ch('refused'),'Never posted',now()+interval '1 hour')$$,'the author queues a failed message again');
select is((select status from public.chat_scheduled_messages where id=pg_temp.ch('refused')),'pending','a rescheduled message is pending');
delete from public.chat_scheduled_messages where id=pg_temp.ch('refused');
select is((select count(*)::int from public.chat_scheduled_messages),0,'the author cancels a scheduled message');
reset role;

select pg_temp.act_as(2);
set local role authenticated;
select lives_ok($$insert into public.chat_reminders(org_id,channel_id,message_id,user_id,remind_at) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(131),pg_temp.chat_id(2),now()+interval '1 hour')$$,'a member asks to be reminded about a message');
select throws_ok($$insert into public.chat_reminders(org_id,channel_id,message_id,user_id,remind_at) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(131),pg_temp.chat_id(1),now())$$,'42501',null,'a reminder cannot be set for someone else');
select throws_ok($$insert into public.chat_reminders(org_id,channel_id,message_id,user_id,remind_at) values(pg_temp.chat_id(10),pg_temp.ch('finance'),pg_temp.chat_id(101),pg_temp.chat_id(2),now())$$,'42501',null,'a reminder needs a readable channel');
select throws_ok($$update public.chat_reminders set remind_at=now()$$,'42501',null,'reminders are not editable');
reset role;
select pg_temp.act_as(1);
set local role authenticated;
select is((select count(*)::int from public.chat_reminders),0,'reminders are private to their owner');
select is(public.chat_deliver_due(pg_temp.chat_id(10)),0,'a reminder waits for its time');
reset role;
update public.chat_reminders set remind_at=now()-interval '1 minute';
set local role authenticated;
select is(public.chat_deliver_due(pg_temp.chat_id(10)),1,'a due reminder is raised');
select is(public.chat_deliver_due(pg_temp.chat_id(10)),0,'a reminder is raised once');
reset role;
select is((select count(*)::int from public.notifications where recipient_id=pg_temp.chat_id(2) and event='chat_message' and read_at is null
  and link='/chat?c='||pg_temp.ch('general')||'&m='||pg_temp.chat_id(131)),1,'the reminder lands in the notification center with a link to the message');
select pg_temp.act_as(2);
set local role authenticated;
insert into public.chat_reminders(org_id,channel_id,message_id,user_id,remind_at) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(131),pg_temp.chat_id(2),now()+interval '1 hour');
delete from public.chat_reminders;
select is((select count(*)::int from public.chat_reminders),0,'the owner cancels a reminder');
reset role;
select pg_temp.act_as(6);
set local role authenticated;
select throws_ok($$select public.chat_deliver_due(pg_temp.chat_id(10))$$,'42501',null,'another workspace cannot trigger delivery');
select throws_ok($$select public.chat_schedule_message(pg_temp.ch('general'),'Intruder',now()+interval '1 hour')$$,'42501',null,'another workspace cannot schedule a message');
reset role;
set local role anon;
select throws_ok($$select public.chat_deliver_due(pg_temp.chat_id(10))$$,'42501',null,'anonymous sessions cannot trigger delivery');
select throws_ok($$select count(*) from public.chat_scheduled_messages$$,'42501',null,'anonymous sessions cannot read scheduled messages');
reset role;

-- Channel huddles, the activity and thread unread state, and assistant messages.
select ok((select count(*)=3 and bool_and(relrowsecurity and relforcerowsecurity) from pg_class where oid in
  ('public.chat_huddles'::regclass,'public.chat_feed_reads'::regclass,'public.chat_thread_reads'::regclass)),'huddles and the unread state tables enable and force RLS');
-- 600 becomes the huddle of General, 601 is an ordinary meeting, 602 a later call.
insert into public.activities(id,org_id,type,owner,due_date,body) values(pg_temp.chat_id(650),pg_temp.chat_id(10),'meeting',pg_temp.chat_id(1),current_date,'Huddle · General');
select pg_temp.act_as(1);
set local role authenticated;
insert into public.video_meetings(id,org_id,title,scheduled_start,scheduled_end,scheduled_date,organizer_id,activity_id) values
  (pg_temp.chat_id(600),pg_temp.chat_id(10),'Huddle · General',now(),now()+interval '1 hour',current_date,pg_temp.chat_id(1),pg_temp.chat_id(650)),
  (pg_temp.chat_id(601),pg_temp.chat_id(10),'Board meeting',now(),now()+interval '1 hour',current_date,pg_temp.chat_id(1),null),
  (pg_temp.chat_id(602),pg_temp.chat_id(10),'Huddle · General again',now(),now()+interval '1 hour',current_date,pg_temp.chat_id(1),null);
insert into public.video_meeting_participants(org_id,meeting_id,user_id,role) values
  (pg_temp.chat_id(10),pg_temp.chat_id(600),pg_temp.chat_id(1),'host'),(pg_temp.chat_id(10),pg_temp.chat_id(600),pg_temp.chat_id(2),'attendee');
select is((select count(*)::int from public.chat_channel_huddle(pg_temp.ch('general'))),0,'a channel has no huddle until one is registered');
select is(public.chat_register_huddle(pg_temp.ch('general'),pg_temp.chat_id(600)),pg_temp.chat_id(600),'the starter registers the call they just made as the channel huddle');
select is(public.chat_register_huddle(pg_temp.ch('general'),pg_temp.chat_id(602)),pg_temp.chat_id(600),'starting again returns the live huddle instead of adding one');
select is((select count(*)::int from public.chat_huddles where channel_id=pg_temp.ch('general')),1,'the unused second call is not registered');
select throws_ok($$insert into public.chat_huddles(meeting_id,org_id,channel_id) values(pg_temp.chat_id(601),pg_temp.chat_id(10),pg_temp.ch('general'))$$,'42501',null,'huddles are written only through the commands');
select throws_ok($$update public.chat_huddles set ended_at=now()$$,'42501',null,'a huddle is closed only by the delivery tick');
select throws_ok($$select public.chat_register_huddle(pg_temp.ch('finance'),pg_temp.chat_id(600))$$,'23505',null,'a call is the huddle of one channel only');
reset role;
select pg_temp.act_as(2);
set local role authenticated;
select throws_ok($$select public.chat_register_huddle(pg_temp.ch('group'),pg_temp.chat_id(601))$$,'42501',null,'a call someone else organised cannot be made a huddle');
select is((select huddle_meeting_id from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),pg_temp.chat_id(600),'the overview carries the live huddle of a channel');
select is((select huddle_participant_ids from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),'{}'::uuid[],'nobody is in the call yet');
select is((select huddle_meeting_id from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('group')),null::uuid,'a channel without a huddle carries none');
reset role;
-- The accountant joined General after the huddle started, so was never invited to its call.
select pg_temp.act_as(3);
set local role authenticated;
select is((select count(*)::int from public.video_meeting_participants where meeting_id=pg_temp.chat_id(600)),0,'someone not yet in the call reads no participant rows');
select is(public.chat_join_huddle(pg_temp.chat_id(601)),false,'a meeting that is not a huddle is not joined through the channel');
select is(public.request_video_meeting_admission(pg_temp.chat_id(10),pg_temp.chat_id(601)),'waiting','an ordinary meeting still sends an uninvited member to the waiting room');
select is(public.request_video_meeting_admission(pg_temp.chat_id(10),pg_temp.chat_id(600)),'admitted','a current channel member enters the channel huddle without the host');
select lives_ok($$select public.update_video_meeting_presence(pg_temp.chat_id(10),pg_temp.chat_id(600),pg_temp.chat_id(700),true)$$,'the admitted member joins the call');
reset role;
select pg_temp.act_as(5);
set local role authenticated;
select is(public.chat_join_huddle(pg_temp.chat_id(600)),false,'someone outside the channel is not admitted through it');
select is(public.request_video_meeting_admission(pg_temp.chat_id(10),pg_temp.chat_id(600)),'waiting','someone outside the channel waits for the host as before');
select is((select count(*)::int from public.chat_huddles)+(select count(*)::int from public.chat_channel_huddle(pg_temp.ch('general'))),0,'someone outside the channel does not see its huddle');
reset role;
select pg_temp.act_as(1);
set local role authenticated;
select lives_ok($$select public.decide_video_meeting_admission(pg_temp.chat_id(10),pg_temp.chat_id(600),pg_temp.chat_id(2),'denied')$$,'the host can still deny a person');
reset role;
select pg_temp.act_as(2);
set local role authenticated;
select is(public.chat_join_huddle(pg_temp.chat_id(600)),false,'a person the host denied is not let back in by channel membership');
select is((select huddle_participant_ids from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),array[pg_temp.chat_id(3)],'a member sees who is in the huddle without being in the call');
reset role;
update public.chat_huddles set last_active_at=now()-interval '3 minutes';
select pg_temp.act_as(1);
set local role authenticated;
select is(public.chat_deliver_due(pg_temp.chat_id(10)),0,'a huddle with someone in it stays open');
reset role;
select ok((select ended_at is null and last_active_at=now() from public.chat_huddles where meeting_id=pg_temp.chat_id(600)),'the tick records that the huddle is in use');
update public.video_meeting_participants set peer_session_id=null,last_seen_at=null where meeting_id=pg_temp.chat_id(600);
update public.chat_huddles set last_active_at=now()-interval '1 minute';
create temp table huddle_activity as select activity_seq from public.chat_channels where id=pg_temp.ch('general');
set local role authenticated;
select is(public.chat_deliver_due(pg_temp.chat_id(10)),0,'an empty huddle is kept through the grace period');
reset role;
update public.chat_huddles set last_active_at=now()-interval '3 minutes';
set local role authenticated;
select is(public.chat_deliver_due(pg_temp.chat_id(10)),1,'a huddle nobody has been in for two minutes is closed');
select is((select count(*)::int from public.chat_channel_huddle(pg_temp.ch('general'))),0,'a closed huddle is no longer the channel huddle');
select throws_ok($$select public.request_video_meeting_admission(pg_temp.chat_id(10),pg_temp.chat_id(600))$$,'P0001',null,'a closed huddle cannot be joined');
reset role;
select ok((select ended_at is not null from public.chat_huddles where meeting_id=pg_temp.chat_id(600)),'closing records when the huddle ended');
select is((select array_agg(status order by id) from public.video_meetings where id in (pg_temp.chat_id(600),pg_temp.chat_id(601),pg_temp.chat_id(602))),array['ended','scheduled','scheduled'],'the tick ends the call of the huddle and no other meeting');
select ok((select done from public.activities where id=pg_temp.chat_id(650)),'the calendar entry of an ended huddle is done');
select is((select activity_seq from public.chat_channels where id=pg_temp.ch('general')),(select activity_seq+1 from huddle_activity),'closing a huddle refreshes open conversations');
select pg_temp.act_as(1);
set local role authenticated;
select is(public.chat_register_huddle(pg_temp.ch('general'),pg_temp.chat_id(602)),pg_temp.chat_id(602),'a new huddle starts once the previous one is over');
update public.video_meetings set status='cancelled' where id=pg_temp.chat_id(602);
select is((select count(*)::int from public.chat_channel_huddle(pg_temp.ch('general'))),0,'a call the host cancelled stops being the channel huddle at once');
select is(public.chat_deliver_due(pg_temp.chat_id(10)),0,'the tick closes the row of a call the host ended');
reset role;
select ok((select ended_at is not null from public.chat_huddles where meeting_id=pg_temp.chat_id(602)),'a cancelled call leaves no open huddle row');
select pg_temp.act_as(6);
set local role authenticated;
select throws_ok($$select public.chat_register_huddle(pg_temp.ch('general'),pg_temp.chat_id(601))$$,'42501',null,'another workspace cannot register a huddle');
select is(public.chat_join_huddle(pg_temp.chat_id(600)),false,'another workspace cannot join a huddle');
reset role;
set local role anon;
select throws_ok($$select public.chat_join_huddle(pg_temp.chat_id(600))$$,'42501',null,'anonymous sessions cannot join a huddle');
select throws_ok($$select count(*) from public.chat_huddles$$,'42501',null,'anonymous sessions cannot read huddles');
reset role;

-- The activity feed counts what arrived after the viewer last opened it.
select pg_temp.act_as(2);
set local role authenticated;
select is(public.chat_activity_unread(pg_temp.chat_id(10)),(select count(*)::int from public.chat_activity(pg_temp.chat_id(10))),'activity is unread until the feed is opened');
select lives_ok($$select public.chat_mark_activity_seen(pg_temp.chat_id(10))$$,'a member marks the activity feed seen');
select is(public.chat_activity_unread(pg_temp.chat_id(10)),0,'opening the feed clears its unread count');
select throws_ok($$insert into public.chat_feed_reads(org_id,user_id) values(pg_temp.chat_id(10),pg_temp.chat_id(2))$$,'42501',null,'the feed position is written only through the command');
select throws_ok($$update public.chat_feed_reads set activity_seen_at=now()$$,'42501',null,'the feed position is not editable');
reset role;
update public.chat_messages set created_at=now()+interval '1 second' where id=pg_temp.chat_id(400);
select pg_temp.act_as(2);
set local role authenticated;
select is(public.chat_activity_unread(pg_temp.chat_id(10)),1,'a mention after the last look is unread');
select is((select array_agg(id) from public.chat_activity(pg_temp.chat_id(10),null,null,now())),array[pg_temp.chat_id(400)],'the feed takes a lower bound');
reset role;
select pg_temp.act_as(1);
set local role authenticated;
select is((select count(*)::int from public.chat_feed_reads),0,'the feed position is private to its owner');
reset role;
select pg_temp.act_as(6);
set local role authenticated;
select throws_ok($$select public.chat_mark_activity_seen(pg_temp.chat_id(10))$$,'42501',null,'another workspace cannot mark the feed seen');
select is(public.chat_activity_unread(pg_temp.chat_id(10)),0,'another workspace has no unread activity');
reset role;

-- Thread follow state. In thread 130 the owner replied two minutes ago and the admin one minute ago.
update public.chat_messages set created_at=now()-interval '2 minutes' where id=pg_temp.chat_id(402);
update public.chat_messages set created_at=now()-interval '1 minute' where id=pg_temp.chat_id(401);
select pg_temp.act_as(1);
set local role authenticated;
select is((select array_agg(root_id order by root_id) from public.chat_my_threads(pg_temp.chat_id(10))),array[pg_temp.chat_id(100),pg_temp.chat_id(130)],'my threads lists the threads the caller started or replied in');
select is((select reply_count from public.chat_my_threads(pg_temp.chat_id(10)) where root_id=pg_temp.chat_id(130)),2,'a thread carries its reply count');
select is((select unread_count from public.chat_my_threads(pg_temp.chat_id(10)) where root_id=pg_temp.chat_id(130)),1,'a reply from someone else after the caller''s own reply is unread');
select is((select unread_count from public.chat_my_threads(pg_temp.chat_id(10)) where root_id=pg_temp.chat_id(100)),0,'the caller''s own replies are never unread');
select ok((select bool_and(last_reply_at is not null) from public.chat_my_threads(pg_temp.chat_id(10))),'a thread carries its last reply time');
select is((select count(*)::int from public.chat_my_threads(pg_temp.chat_id(10),(select min(last_reply_at) from public.chat_my_threads(pg_temp.chat_id(10))),'00000000-0000-0000-0000-000000000000')),0,'the thread keyset pages past the last row');
select lives_ok($$select public.chat_mark_thread_read(pg_temp.chat_id(401))$$,'opening a thread marks it read, also from one of its replies');
select is((select unread_count from public.chat_my_threads(pg_temp.chat_id(10)) where root_id=pg_temp.chat_id(130)),0,'a read thread has no unread replies');
select is((select array_agg(message_id) from public.chat_thread_reads),array[pg_temp.chat_id(130)],'the read position is kept on the thread root');
select throws_ok($$insert into public.chat_thread_reads(org_id,channel_id,message_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(100),pg_temp.chat_id(1))$$,'42501',null,'thread read state is written only through the command');
select throws_ok($$select public.chat_mark_thread_read(pg_temp.chat_id(999))$$,'42501',null,'an unknown thread cannot be marked read');
reset role;
select pg_temp.act_as(2);
set local role authenticated;
select is((select unread_count from public.chat_my_threads(pg_temp.chat_id(10)) where root_id=pg_temp.chat_id(130)),0,'replies older than the caller''s own reply are read');
select is((select count(*)::int from public.chat_thread_reads),0,'thread read state is private to its owner');
select throws_ok($$select public.chat_mark_thread_read(pg_temp.chat_id(101))$$,'42501',null,'a thread in a channel the caller is not in cannot be marked read');
reset role;
select pg_temp.act_as(3);
set local role authenticated;
select is((select count(*)::int from public.chat_my_threads(pg_temp.chat_id(10))),0,'a member who joined no thread has no threads');
reset role;
select pg_temp.act_as(6);
set local role authenticated;
select is((select count(*)::int from public.chat_my_threads(pg_temp.chat_id(10))),0,'another workspace reads no threads');
select throws_ok($$select public.chat_mark_thread_read(pg_temp.chat_id(130))$$,'42501',null,'another workspace cannot mark a thread read');
reset role;

-- Assistant messages are posted by the member who asked and are never edited.
select pg_temp.act_as(1);
set local role authenticated;
select lives_ok($$insert into public.chat_messages(id,org_id,channel_id,parent_id,author_id,body,assistant) values(pg_temp.chat_id(620),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(130),pg_temp.chat_id(1),'Assistant answer','answer')$$,'the asking member posts the assistant answer in the thread');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body,assistant) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'x','system')$$,'23514',null,'unknown assistant message kinds are rejected');
select throws_ok($$insert into public.chat_messages(org_id,channel_id,author_id,body,assistant) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(2),'x','answer')$$,'42501',null,'an assistant answer cannot be attributed to another member');
select throws_ok($$select public.chat_revise_message(pg_temp.chat_id(620),0,'Rewritten answer',false)$$,'23514',null,'an assistant answer cannot be edited');
select lives_ok($$select public.chat_revise_message(pg_temp.chat_id(620),0,'unused',true)$$,'the asker can remove an assistant answer');
reset role;

-- Files and links, who replied in a thread, sidebar sections, sent messages and the pinned count.
select ok((select relrowsecurity and relforcerowsecurity from pg_class where oid='public.chat_sections'::regclass),'sidebar sections enable and force RLS');
select pg_temp.act_as(1);
set local role authenticated;
insert into public.chat_messages(id,org_id,channel_id,author_id,body) values
  (pg_temp.chat_id(800),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'Spec at https://example.com/spec.'),
  (pg_temp.chat_id(801),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(1),'Typed http:// and nothing after it');
reset role;
select pg_temp.act_as(2);
set local role authenticated;
insert into public.chat_messages(id,org_id,channel_id,author_id,body) values
  (pg_temp.chat_id(802),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(2),'Withdrawn https://example.com/gone'),
  (pg_temp.chat_id(803),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(2),'Kept by the admin');
select public.chat_revise_message(pg_temp.chat_id(802),0,'unused',true);
select is((select array_agg(id) from public.chat_channel_files(pg_temp.ch('general'))),array[pg_temp.chat_id(800)],'files and links list messages with a web address, not deleted ones or a bare scheme');
select is((select array_agg(id) from public.chat_channel_files(pg_temp.ch('group'))),array[pg_temp.chat_id(151)],'files and links list a channel attachment');
select is((select count(*)::int from public.chat_channel_files(pg_temp.ch('general'),(select created_at from public.chat_messages where id=pg_temp.chat_id(800)),pg_temp.chat_id(800))),0,'the files and links keyset pages past the last item');
select throws_ok($$select public.chat_channel_files(pg_temp.ch('finance'))$$,'42501',null,'a non-member cannot list the files of a private channel');
select is((select user_ids from public.chat_thread_repliers(array[pg_temp.chat_id(100),pg_temp.chat_id(130)]) where message_id=pg_temp.chat_id(130)),array[pg_temp.chat_id(2),pg_temp.chat_id(1)],'thread repliers list each person once, the most recent first, without a removed reply');
select is((select count(*)::int from public.chat_thread_repliers(array[pg_temp.chat_id(100),pg_temp.chat_id(130),pg_temp.chat_id(131)])),2,'one call covers every thread on a page');
select ok((select pg_temp.chat_id(803)=any(array_agg(id)) and not pg_temp.chat_id(802)=any(array_agg(id)) and bool_and(author_id=pg_temp.chat_id(2)) from public.chat_sent(pg_temp.chat_id(10))),'sent lists the messages of the caller without deleted ones');
select is((select pinned_count from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),0,'a channel without pins counts none');
select public.chat_pin_message(pg_temp.chat_id(803),true);
select is((select array_agg(pinned_count order by pinned_count) from public.chat_overview(pg_temp.chat_id(10))),array[0,1],'the overview counts the pinned messages of each channel');
select public.chat_pin_message(pg_temp.chat_id(803),false);
select is((select pinned_count from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),0,'unpinning lowers the pinned count');
with made as (insert into public.chat_sections(org_id,user_id,name) values(pg_temp.chat_id(10),pg_temp.chat_id(2),'Projects') returning id)
  insert into chat_ids select 'section-projects',id from made;
with made as (insert into public.chat_sections(org_id,user_id,name) values(pg_temp.chat_id(10),pg_temp.chat_id(2),'Later') returning id)
  insert into chat_ids select 'section-later',id from made;
select is((select array_agg(name order by position) from public.chat_sections),array['Projects','Later'],'a new section goes after the existing ones');
select throws_ok($$insert into public.chat_sections(org_id,user_id,name) values(pg_temp.chat_id(10),pg_temp.chat_id(1),'For the owner')$$,'42501',null,'a section cannot be created for someone else');
select throws_ok($$insert into public.chat_sections(org_id,user_id,name) values(pg_temp.chat_id(10),pg_temp.chat_id(2),'  ')$$,'23514',null,'a section needs a name');
select throws_ok($$insert into public.chat_sections(org_id,user_id,name,position) values(pg_temp.chat_id(10),pg_temp.chat_id(2),'First',-1)$$,'42501',null,'a new section cannot pick its position');
select lives_ok($$update public.chat_channel_members set section_id=pg_temp.ch('section-projects') where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(2)$$,'a member files a channel under their own section');
select is((select section_id from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),pg_temp.ch('section-projects'),'the overview carries the section');
select ok((select section_id is null from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('group')),'other channels stay in the default list');
select ok((select starred and notify is not null and last_read_at is not null from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),'the overview still carries the star, the notification level and the read position');
select public.chat_reorder_sections(pg_temp.chat_id(10),array[pg_temp.ch('section-later'),pg_temp.ch('section-projects')]);
select is((select array_agg(name order by position) from public.chat_sections),array['Later','Projects'],'sections take the order they are given');
select lives_ok($$update public.chat_sections set name='Clients' where id=pg_temp.ch('section-projects')$$,'a member renames their own section');
select throws_ok($$update public.chat_sections set user_id=pg_temp.chat_id(1) where id=pg_temp.ch('section-projects')$$,'42501',null,'a section cannot be handed to someone else');
reset role;
select pg_temp.act_as(1);
set local role authenticated;
select is((select count(*)::int from public.chat_sections),0,'sections are private to their owner');
select throws_ok($$update public.chat_channel_members set section_id=pg_temp.ch('section-projects') where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(1)$$,'23503',null,'a channel cannot be filed under the section of someone else');
select public.chat_reorder_sections(pg_temp.chat_id(10),array[pg_temp.ch('section-projects'),pg_temp.ch('section-later')]);
update public.chat_sections set name='Hijacked';
delete from public.chat_sections;
select is((select count(*)::int from public.chat_sent(pg_temp.chat_id(10))),50,'sent pages are bounded');
select ok((select count(*)>0 and not exists(select 1 from public.chat_sent(pg_temp.chat_id(10)) a where a.id=any(array_agg(b.id)))
  from public.chat_sent(pg_temp.chat_id(10),(select created_at from public.chat_sent(pg_temp.chat_id(10)) order by created_at,id limit 1),(select id from public.chat_sent(pg_temp.chat_id(10)) order by created_at,id limit 1)) b),'the sent keyset continues after the last row of a page');
reset role;
select pg_temp.act_as(2);
set local role authenticated;
select is((select array_agg(name order by position) from public.chat_sections),array['Later','Clients'],'nobody else reorders, renames or removes a section');
delete from public.chat_sections where id=pg_temp.ch('section-projects');
select ok((select section_id is null from public.chat_overview(pg_temp.chat_id(10)) where channel_id=pg_temp.ch('general')),'deleting a section returns its channels to the default list');
insert into public.chat_sections(org_id,user_id,name) select pg_temp.chat_id(10),pg_temp.chat_id(2),'Section '||n from generate_series(1,49) n;
select is((select count(distinct position)::int from public.chat_sections),50,'sections added together still get their own positions');
select throws_ok($$insert into public.chat_sections(org_id,user_id,name) values(pg_temp.chat_id(10),pg_temp.chat_id(2),'One too many')$$,'23514',null,'a person keeps at most fifty sections');
reset role;
select pg_temp.act_as(4);
set local role authenticated;
select is((select count(*)::int from public.chat_thread_repliers(array[pg_temp.chat_id(130)])),0,'thread repliers stay inside readable channels');
reset role;
select pg_temp.act_as(5);
set local role authenticated;
insert into public.chat_channel_members(org_id,channel_id,user_id) values(pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(5)) on conflict do nothing;
insert into public.chat_messages(id,org_id,channel_id,author_id,body) values(pg_temp.chat_id(804),pg_temp.chat_id(10),pg_temp.ch('general'),pg_temp.chat_id(5),'Before leaving');
select ok((select pg_temp.chat_id(804)=any(array_agg(id)) from public.chat_sent(pg_temp.chat_id(10))),'sent lists a message in a joined channel');
delete from public.chat_channel_members where channel_id=pg_temp.ch('general') and user_id=pg_temp.chat_id(5);
select ok((select not coalesce(pg_temp.chat_id(804)=any(array_agg(id)),false) from public.chat_sent(pg_temp.chat_id(10))),'sent leaves out channels the caller can no longer read');
reset role;
select pg_temp.act_as(6);
set local role authenticated;
select is((select count(*)::int from public.chat_sections)+(select count(*)::int from public.chat_sent(pg_temp.chat_id(10)))+(select count(*)::int from public.chat_thread_repliers(array[pg_temp.chat_id(130)])),0,'another workspace reads no sections, sent messages or repliers');
select throws_ok($$select public.chat_channel_files(pg_temp.ch('general'))$$,'42501',null,'another workspace cannot list channel files');
select throws_ok($$insert into public.chat_sections(org_id,user_id,name) values(pg_temp.chat_id(10),pg_temp.chat_id(6),'Intruder')$$,'42501',null,'another workspace cannot create a section');
reset role;
set local role anon;
select throws_ok($$select count(*) from public.chat_sections$$,'42501',null,'anonymous sessions cannot read sections');
select throws_ok($$select public.chat_sent(pg_temp.chat_id(10))$$,'42501',null,'anonymous sessions cannot list sent messages');
reset role;

-- Permissions also apply to raw API reads after a custom role loses chat access.
delete from public.user_roles where org_id=pg_temp.chat_id(10) and user_id=pg_temp.chat_id(2);
select pg_temp.act_as(2);
set local role authenticated;
select is((select count(*)::int from public.chat_messages),0,'revoked chat permission denies direct message reads');
select is((select count(*)::int from public.chat_message_history),0,'revoked chat permission denies direct history reads');
select throws_ok($$select public.chat_create_channel(pg_temp.chat_id(10),'public','No permission',null)$$,'42501',null,'revoked chat permission denies channel creation');
select is((select count(*)::int from public.chat_presence),0,'revoked chat permission denies presence reads');
select throws_ok($$select public.chat_heartbeat(pg_temp.chat_id(10))$$,'42501',null,'revoked chat permission denies the heartbeat');
select is((select count(*)::int from public.chat_sections)+(select count(*)::int from public.chat_sent(pg_temp.chat_id(10)))+(select count(*)::int from public.chat_thread_repliers(array[pg_temp.chat_id(130)])),0,'revoked chat permission denies sections, sent messages and repliers');
select throws_ok($$select public.chat_channel_files(pg_temp.ch('general'))$$,'42501',null,'revoked chat permission denies channel files');
reset role;

-- Losing workspace membership removes channel access; deleting a workspace removes its chat.
delete from public.memberships where org_id=pg_temp.chat_id(10) and user_id=pg_temp.chat_id(3);
select pg_temp.act_as(3);
set local role authenticated;
select is((select count(*)::int from public.chat_messages),0,'a removed workspace member reads no messages');
reset role;
select lives_ok($$delete from public.chat_channels where id=pg_temp.ch('general')$$,'deleting a channel removes its messages and reactions');
select is((select count(*)::int from public.chat_messages where channel_id=pg_temp.ch('general')),0,'no message outlives its channel');
create temp table attachment_activity as select activity_seq from public.chat_channels where id=pg_temp.ch('group');
update public.drive_files set trashed_at=now() where id=pg_temp.chat_id(150);
select lives_ok($$select public.drive_purge_item(pg_temp.chat_id(10),pg_temp.chat_id(4),null,pg_temp.chat_id(150))$$,'the file owner can permanently delete a shared attachment');
select ok((select file_id is null and body='Shared document' from public.chat_messages where id=pg_temp.chat_id(151)),'permanent drive deletion preserves the message without a broken attachment');
select is((select activity_seq from public.chat_channels where id=pg_temp.ch('group')),(select activity_seq+1 from attachment_activity),'permanent drive deletion refreshes open conversations');
select * from finish();
rollback;
