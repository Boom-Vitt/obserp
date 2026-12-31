create function pg_temp.chat_id(n int) returns uuid language sql immutable as $$
  select ('c0a70000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values(pg_temp.chat_id(1),'Chat names test','chat-names-test');
insert into auth.users(id,email,email_confirmed_at) select pg_temp.chat_id(n),'chat'||n||'@synthetic.invalid',now() from generate_series(10,13) n;
update public.profiles p set full_name=v.name from (values(10,'Owner Person'),(11,'Staff Person'),(12,'General Author'),(13,'Board Author')) v(n,name)
  where p.id=pg_temp.chat_id(v.n);
insert into public.memberships(org_id,user_id,role) select pg_temp.chat_id(1),pg_temp.chat_id(n),
  (case when n=10 then 'owner' else 'member' end)::public.role_enum from generate_series(10,13) n;
insert into auth.sessions(id,user_id,aal,not_after) select pg_temp.chat_id(n+100),pg_temp.chat_id(n),'aal1',now()+interval '1 hour' from generate_series(10,13) n;
-- The owner opens both rooms: the room guard checks the creator's chat access.
select set_config('request.jwt.claim.sub',pg_temp.chat_id(10)::text,true);
insert into public.chat_channels(id,org_id,kind,name,created_by) values
  (pg_temp.chat_id(20),pg_temp.chat_id(1),'public','general',pg_temp.chat_id(10)),
  (pg_temp.chat_id(21),pg_temp.chat_id(1),'private','board-room',pg_temp.chat_id(10));
-- Staff (11) and a colleague (12) are in general; the board author (13) only in board-room.
insert into public.chat_channel_members(org_id,channel_id,user_id) select pg_temp.chat_id(1),pg_temp.chat_id(c),pg_temp.chat_id(u)
  from (values(20,10),(20,11),(20,12),(21,10),(21,13)) m(c,u);
insert into public.chat_messages(org_id,channel_id,author_id,body) select pg_temp.chat_id(1),pg_temp.chat_id(c),pg_temp.chat_id(u),body
  from (values(20,10,'Owner hello'),(20,12,'Colleague hello'),(21,13,'Board only')) m(c,u,body);
