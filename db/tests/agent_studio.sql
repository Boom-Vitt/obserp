begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

select is((select count(*) from public.privacy_classification
  where (table_name='agent_definitions' or (table_name='agent_conversations' and column_name='agent_id'))
    and classification='personal' and protection='unverified' and review_required),
  10::bigint, 'all studio columns have conservative review-required privacy classifications');

create function pg_temp.studio_id(n integer) returns uuid language sql immutable as $$
  select ('a5320000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.studio_sign_in(n integer) returns void language sql as $$
  select set_config('request.jwt.claims', json_build_object('role','authenticated','aal','aal2','sub',pg_temp.studio_id(n))::text, true);
$$;
insert into auth.users(id) values (pg_temp.studio_id(1)), (pg_temp.studio_id(2)), (pg_temp.studio_id(3));
insert into public.organizations(id,name,slug) values
  (pg_temp.studio_id(10),'Synthetic studio workspace','synthetic-studio-a'),
  (pg_temp.studio_id(20),'Synthetic foreign workspace','synthetic-studio-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.studio_id(10),pg_temp.studio_id(1),'owner'),
  (pg_temp.studio_id(10),pg_temp.studio_id(2),'member'),
  (pg_temp.studio_id(20),pg_temp.studio_id(3),'owner');

select ok(not has_table_privilege('anon','public.agent_definitions','SELECT'), 'anonymous cannot read studio definitions');
select ok(not has_table_privilege('service_role','public.agent_definitions','SELECT'), 'studio uses the member session rather than service role');
select pg_temp.studio_sign_in(1);
set local role authenticated;
select lives_ok($$insert into public.agent_definitions(id,org_id,user_id,name,icon,instructions,granted_tools) values
  (pg_temp.studio_id(100),pg_temp.studio_id(10),pg_temp.studio_id(1),'ผู้ช่วยทดสอบ','eye','ตอบเป็นภาษาไทย',array['list_clients'])$$,
  'owner creates a private agent');
select throws_ok($$insert into public.agent_definitions(org_id,user_id,name,icon) values
  (pg_temp.studio_id(10),pg_temp.studio_id(2),'Forged owner','initial')$$,'42501',null,'cannot create for another member');
select throws_ok($$insert into public.agent_definitions(org_id,user_id,name,icon) values
  (pg_temp.studio_id(20),pg_temp.studio_id(1),'Foreign workspace','initial')$$,'42501',null,'cannot create in a foreign workspace');
select lives_ok($$insert into public.agent_conversations(id,org_id,user_id,agent_id,title,messages) values
  (pg_temp.studio_id(200),pg_temp.studio_id(10),pg_temp.studio_id(1),pg_temp.studio_id(100),'Synthetic chat','[{"role":"user","content":"สวัสดี"}]')$$,
  'conversation binds to an owned agent');
select throws_ok($$insert into public.agent_conversations(org_id,user_id,agent_id,title) values
  (pg_temp.studio_id(10),pg_temp.studio_id(1),pg_temp.studio_id(100),'Duplicate chat')$$,'23505',null,'one current conversation per agent');
select lives_ok($$update public.agent_definitions set name='ผู้ช่วยแก้ไข', model='synthetic:4b' where id=pg_temp.studio_id(100)$$,'owner edits own agent');

reset role;
select pg_temp.studio_sign_in(2);
set local role authenticated;
select is((select count(*) from public.agent_definitions),0::bigint,'same-workspace member cannot read another member agent');
select is((select count(*) from public.agent_conversations where agent_id=pg_temp.studio_id(100)),0::bigint,'member cannot read another member chat');
update public.agent_definitions set name='Unauthorized edit' where id=pg_temp.studio_id(100);
delete from public.agent_definitions where id=pg_temp.studio_id(100);
select throws_ok($$insert into public.agent_conversations(org_id,user_id,agent_id,title) values
  (pg_temp.studio_id(10),pg_temp.studio_id(2),pg_temp.studio_id(100),'Cross-member binding')$$,'23503',null,'composite foreign key rejects cross-member agent binding');

reset role;
select pg_temp.studio_sign_in(3);
set local role authenticated;
select is((select count(*) from public.agent_definitions),0::bigint,'foreign-workspace owner cannot read agents');
select throws_ok($$insert into public.agent_conversations(org_id,user_id,agent_id,title) values
  (pg_temp.studio_id(20),pg_temp.studio_id(3),pg_temp.studio_id(100),'Cross-workspace binding')$$,'23503',null,'composite foreign key rejects cross-workspace agent binding');

reset role;
select pg_temp.studio_sign_in(1);
set local role authenticated;
select is((select name from public.agent_definitions where id=pg_temp.studio_id(100)),'ผู้ช่วยแก้ไข','reopened database record preserves edit and rejects unauthorized changes');
select is((select model from public.agent_definitions where id=pg_temp.studio_id(100)),'synthetic:4b','selected model persists');
select is((select messages->0->>'content' from public.agent_conversations where id=pg_temp.studio_id(200)),'สวัสดี','conversation content persists independently of the page');
select lives_ok($$delete from public.agent_definitions where id=pg_temp.studio_id(100)$$,'owner deletes own definition');
select is((select count(*) from public.agent_conversations where id=pg_temp.studio_id(200)),0::bigint,'deletion removes only associated chat');
reset role;
select * from finish();
rollback;
