-- Item 63 (20261231020300): owner decision on matrix line 53. A telesale reads and edits only the clients, deals
-- and quotes assigned to it; the unassigned central queue is not visible to it, and quote lines and sections follow
-- their quote. crm_manager, owner and admin keep the queue so they can assign work, and the other CRM roles (sales
-- here) keep it as before. The assignee of a deal or quote reads that client but cannot edit it. obserp/internal/modules/commercial/ownership_test.go mirrors the Go side.
-- 20261231020400: only a crm_manager, owner or admin at the deal's site assigns through assign_deal_owner; sales may only take an unassigned deal.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('7e1e0000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.act(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.k(n),
    'session_id',pg_temp.k(n+100),'aal','aal2','role','authenticated')::text,true)::text;
$$;
insert into auth.users(id) select pg_temp.k(n) from generate_series(1,5) n;
insert into auth.sessions(id,user_id,created_at,updated_at)
  select pg_temp.k(n+100),pg_temp.k(n),now(),now() from generate_series(1,5) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
  select pg_temp.k(n+200),pg_temp.k(n),'totp','verified',now(),now() from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values (pg_temp.k(10),'Synthetic telesale book','synthetic-telesale-book');
-- 1 owner, 2 telesale, 3 crm_manager, 4 sales, 5 telesale and sales.
insert into public.memberships(org_id,user_id,role)
select pg_temp.k(10),pg_temp.k(n),(case n when 1 then 'owner' else 'member' end)::public.role_enum
from generate_series(1,5) n;
-- 20/30/40 are unassigned, 21/31/41 are assigned to the telesale.
-- 22 is seller 5's client, behind deal 32 assigned to seller 4.
insert into public.clients(id,org_id,name,owner) values
  (pg_temp.k(20),pg_temp.k(10),'Synthetic queue client',null),(pg_temp.k(21),pg_temp.k(10),'Synthetic assigned client',pg_temp.k(2)),
  (pg_temp.k(22),pg_temp.k(10),'Synthetic other seller client',pg_temp.k(5));
insert into public.deals(id,org_id,client_id,title,owner) values
  (pg_temp.k(30),pg_temp.k(10),pg_temp.k(20),'Synthetic queue deal',null),
  (pg_temp.k(31),pg_temp.k(10),pg_temp.k(21),'Synthetic assigned deal',pg_temp.k(2)),
  (pg_temp.k(32),pg_temp.k(10),pg_temp.k(22),'Synthetic deal behind another seller client',pg_temp.k(4));
insert into public.quotes(id,org_id,client_id,number,owner) values
  (pg_temp.k(40),pg_temp.k(10),pg_temp.k(20),'Q-QUEUE-1',null),(pg_temp.k(41),pg_temp.k(10),pg_temp.k(21),'Q-ASSIGNED-1',pg_temp.k(2));
insert into public.quote_items(org_id,quote_id,description,quantity,unit_price_satang)
  select pg_temp.k(10),q,'Synthetic service',1,10000 from unnest(array[pg_temp.k(40),pg_temp.k(41)]) q;
insert into public.document_sections(org_id,quote_id,kind,description,lines_before,position)
  select pg_temp.k(10),q,'section','Synthetic section',0,0 from unnest(array[pg_temp.k(40),pg_temp.k(41)]) q;

set local role authenticated;
select pg_temp.act(1);
select public.set_member_roles(pg_temp.k(10),pg_temp.k(2),'{telesale}');
select public.set_member_roles(pg_temp.k(10),pg_temp.k(3),'{crm_manager}');
select public.set_member_roles(pg_temp.k(10),pg_temp.k(4),'{sales}');
select public.set_member_roles(pg_temp.k(10),pg_temp.k(5),'{telesale,sales}');
select is((select count(*)::int from public.clients where org_id=pg_temp.k(10)),3,'the owner keeps the whole book');

select pg_temp.act(2);
select is((select array_agg(id) from public.clients where org_id=pg_temp.k(10)),array[pg_temp.k(21)],
  'a telesale reads only its assigned client, not the unassigned one');
select is((select array_agg(id) from public.deals where org_id=pg_temp.k(10)),array[pg_temp.k(31)],
  'a telesale reads only its assigned deal, not the unassigned one');
select is((select array_agg(id) from public.quotes where org_id=pg_temp.k(10)),array[pg_temp.k(41)],
  'a telesale reads only its assigned quote, not the unassigned one');
select is((select array_agg(distinct quote_id) from public.quote_items where org_id=pg_temp.k(10)),array[pg_temp.k(41)],
  'quote lines follow their quote');
select is((select array_agg(distinct quote_id) from public.document_sections where org_id=pg_temp.k(10)),array[pg_temp.k(41)],
  'quote sections follow their quote');
update public.clients set name='Synthetic assigned client, edited' where id=pg_temp.k(21);
select is((select name from public.clients where id=pg_temp.k(21)),'Synthetic assigned client, edited','a telesale edits its assigned client');
update public.deals set title='Synthetic assigned deal, edited' where id=pg_temp.k(31);
select is((select title from public.deals where id=pg_temp.k(31)),'Synthetic assigned deal, edited','a telesale edits its assigned deal');
update public.deals set owner=pg_temp.k(2) where id=pg_temp.k(30);
update public.clients set owner=pg_temp.k(2) where id=pg_temp.k(20);
select throws_ok($$insert into public.clients(org_id,name) values (pg_temp.k(10),'Synthetic unowned lead')$$,'42501',null,
  'a telesale cannot add a client to the unassigned queue');
select lives_ok($$insert into public.clients(org_id,name,owner) values (pg_temp.k(10),'Synthetic own lead',pg_temp.k(2))$$,
  'a telesale adds a client it owns');

select pg_temp.act(1);
select is((select owner from public.deals where id=pg_temp.k(30)),null::uuid,'a telesale cannot claim an unassigned deal by a direct update');
select is((select owner from public.clients where id=pg_temp.k(20)),null::uuid,'a telesale cannot claim an unassigned client by a direct update');

select pg_temp.act(3);
select is((select count(*)::int from public.clients where org_id=pg_temp.k(10) and owner is null),1,'a crm_manager sees the unassigned client queue');
select is((select count(*)::int from public.deals where org_id=pg_temp.k(10) and owner is null),1,'a crm_manager sees the unassigned deal queue');
select is((select count(*)::int from public.quotes where org_id=pg_temp.k(10) and owner is null),1,'a crm_manager sees the unassigned quote queue');
update public.deals set owner=pg_temp.k(2) where id=pg_temp.k(30);
select pg_temp.act(2);
select ok(exists(select from public.deals where id=pg_temp.k(30)),'a deal the crm_manager assigns reaches the telesale');
select ok(exists(select from public.clients where id=pg_temp.k(20)),'the assignee of a deal reads its unassigned client');
update public.clients set name='Synthetic queue client, rewritten' where id=pg_temp.k(20);
select pg_temp.act(3);
select is((select name from public.clients where id=pg_temp.k(20)),'Synthetic queue client','the deal assignee cannot edit that client');
update public.deals set owner=pg_temp.k(4) where id=pg_temp.k(30);
select pg_temp.act(2);
select ok(not exists(select from public.clients where id=pg_temp.k(20)),'once the deal is reassigned away, its client disappears for the telesale');
select ok(not exists(select from public.deals where id=pg_temp.k(30)),'and so does the deal');

-- A crm_manager puts a contact of the unassigned client into the telesale's call queue.
reset role;
insert into public.contacts(id,org_id,client_id,name,phone) values (pg_temp.k(50),pg_temp.k(10),pg_temp.k(20),'Synthetic lead','0811111111');
set local role authenticated;
select pg_temp.act(3);
insert into public.telesale_queue(id,org_id,contact_id,agent_id) values (pg_temp.k(60),pg_temp.k(10),pg_temp.k(50),pg_temp.k(2));
select pg_temp.act(2);
select ok(exists(select from public.telesale_queue where id=pg_temp.k(60)),'a call-queue item the crm_manager assigns reaches the telesale');
select ok(exists(select from public.clients where id=pg_temp.k(20)),'the call-queue assignee reads the client it has to call');
update public.clients set name='Synthetic queue client, rewritten again' where id=pg_temp.k(20);
select pg_temp.act(3);
select is((select name from public.clients where id=pg_temp.k(20)),'Synthetic queue client','the call-queue assignee cannot edit that client');

select pg_temp.act(4);
select is((select count(*)::int from public.clients where org_id=pg_temp.k(10) and owner is null),1,'sales keeps the unassigned client queue');
select ok(exists(select from public.clients where id=pg_temp.k(22)),'a seller sees another seller''s client behind a deal assigned to them');
update public.clients set name='Synthetic other seller client, rewritten' where id=pg_temp.k(22);
select is(public.crm_assigned_client_ids(pg_temp.k(10)) @> array[pg_temp.k(22)],true,'obserpd reads the same assigned clients');
select pg_temp.act(5);
select is((select name from public.clients where id=pg_temp.k(22)),'Synthetic other seller client','that seller cannot edit the other seller''s client');
select pg_temp.act(5);
select is((select count(*)::int from public.quotes where org_id=pg_temp.k(10) and owner is null),1,
  'a member holding sales as well as telesale keeps the queue through sales');

-- assign_deal_owner (definer) is the only command that sets a deal owner for someone. Only a crm_manager, owner or
-- admin placed at the deal's site assigns or reassigns; a member whose role may update the unassigned queue (sales,
-- not telesale) may still take an unassigned deal for itself. User 6 is a crm_manager placed at SOUTH only.
reset role;
insert into auth.users(id) values (pg_temp.k(6));
insert into auth.sessions(id,user_id,created_at,updated_at) values (pg_temp.k(106),pg_temp.k(6),now(),now());
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at) values (pg_temp.k(206),pg_temp.k(6),'totp','verified',now(),now());
insert into public.memberships(org_id,user_id,role) values (pg_temp.k(10),pg_temp.k(6),'member');
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.k(10),pg_temp.k(6),'crm_manager');
insert into public.org_sites(org_id,site_code,name) select pg_temp.k(10),c,c from unnest(array['NORTH','SOUTH']) c;
select set_config('request.jwt.claim.sub',pg_temp.k(3)::text,true);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes) values (pg_temp.k(10),pg_temp.k(6),'crm_manager','{SOUTH}');
select set_config('request.jwt.claim.sub',pg_temp.k(1)::text,true);
update public.staff_role_bindings set active=true,approved_by=pg_temp.k(1) where org_id=pg_temp.k(10) and user_id=pg_temp.k(6);
select set_config('request.jwt.claim.sub','',true);
insert into public.deals(id,org_id,client_id,title,owner,site_code) values
  (pg_temp.k(33),pg_temp.k(10),pg_temp.k(20),'Synthetic second queue deal',null,null),
  (pg_temp.k(34),pg_temp.k(10),pg_temp.k(20),'Synthetic north queue deal',null,'NORTH');
insert into public.clients(id,org_id,name,owner) values (pg_temp.k(23),pg_temp.k(10),'Synthetic uncalled client',null);
insert into public.contacts(id,org_id,client_id,name,phone) values (pg_temp.k(51),pg_temp.k(10),pg_temp.k(23),'Synthetic uncalled lead','0811111112');
set local role authenticated;

select pg_temp.act(2);
select throws_ok(format('select public.assign_deal_owner(%L,%L,%L,false)',pg_temp.k(10),pg_temp.k(33),pg_temp.k(2)),
  '42501',null,'a telesale cannot claim an unassigned deal by id through assign_deal_owner');
select throws_ok(format('select public.assign_deal_owner(%L,%L,null,true)',pg_temp.k(10),pg_temp.k(33)),
  '42501',null,'a telesale cannot run lead routing on an unassigned deal');
select throws_ok(format('insert into public.telesale_queue(org_id,contact_id,agent_id) values (%L,%L,%L)',pg_temp.k(10),pg_temp.k(51),pg_temp.k(2)),
  '42501',null,'a telesale cannot put an unassigned client''s contact into its own call queue');
select pg_temp.act(4);
select throws_ok(format('select public.assign_deal_owner(%L,%L,%L,false)',pg_temp.k(10),pg_temp.k(33),pg_temp.k(2)),
  '42501',null,'a seller cannot assign an unassigned deal to someone else');
select lives_ok(format('select public.assign_deal_owner(%L,%L,%L,false)',pg_temp.k(10),pg_temp.k(33),pg_temp.k(4)),
  'a seller still takes an unassigned deal for itself');
select throws_ok(format('select public.assign_deal_owner(%L,%L,null,false)',pg_temp.k(10),pg_temp.k(33)),
  '42501',null,'a seller cannot hand its deal back or on');
select pg_temp.act(6);
select throws_ok(format('select public.assign_deal_owner(%L,%L,%L,false)',pg_temp.k(10),pg_temp.k(34),pg_temp.k(2)),
  '42501',null,'a crm_manager placed at another site cannot assign the deal');
select pg_temp.act(3);
select lives_ok(format('select public.assign_deal_owner(%L,%L,%L,false)',pg_temp.k(10),pg_temp.k(33),pg_temp.k(2)),
  'a crm_manager reassigns another seller''s deal to a telesale');
select pg_temp.act(2);
select ok(exists(select from public.deals where id=pg_temp.k(33)),'the telesale sees the deal the crm_manager assigned');
select throws_ok(format('select public.assign_deal_owner(%L,%L,%L,false)',pg_temp.k(10),pg_temp.k(33),pg_temp.k(5)),
  '42501',null,'a telesale cannot hand its assigned deal on');
select pg_temp.act(1);
select lives_ok(format('select public.assign_deal_owner(%L,%L,%L,false)',pg_temp.k(10),pg_temp.k(34),pg_temp.k(2)),
  'the owner assigns a site deal');
select is((select owner from public.deals where id=pg_temp.k(34)),pg_temp.k(2),'the owner''s assignment lands');

select * from finish();
rollback;
