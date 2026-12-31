begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

-- Synthetic fixtures only: no real people, companies or contact details.
create function pg_temp.seg_id(n int) returns uuid language sql immutable as $$
  select ('c3230000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.counts(criteria jsonb) returns text language sql as $$
  select (r->>'matched')||'/'||(r->>'consented') from public.customer_segment_preview(pg_temp.seg_id(10),criteria) r;
$$;
create function pg_temp.as_user(n int) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('sub',pg_temp.seg_id(n),'role','authenticated','aal','aal1')::text,true);
$$;

insert into auth.users(id) select pg_temp.seg_id(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.seg_id(10),'Example Co., Ltd.','example-segments-a'),
  (pg_temp.seg_id(11),'Example Other Co., Ltd.','example-segments-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.seg_id(10),pg_temp.seg_id(1),'owner'),(pg_temp.seg_id(10),pg_temp.seg_id(2),'member'),
  (pg_temp.seg_id(10),pg_temp.seg_id(3),'member'),(pg_temp.seg_id(11),pg_temp.seg_id(4),'owner');
-- User 2 holds sales; user 3 is warehouse staff without the Clients module.
update public.user_roles set role_key='sales' where org_id=pg_temp.seg_id(10) and user_id=pg_temp.seg_id(2);
update public.user_roles set role_key='warehouse' where org_id=pg_temp.seg_id(10) and user_id=pg_temp.seg_id(3);

insert into public.clients(id,org_id,name) values
  (pg_temp.seg_id(20),pg_temp.seg_id(10),'Example Retail'),
  (pg_temp.seg_id(21),pg_temp.seg_id(10),'Example Wholesale'),
  (pg_temp.seg_id(22),pg_temp.seg_id(10),'Example Dormant'),
  (pg_temp.seg_id(25),pg_temp.seg_id(11),'Example Foreign');
insert into public.contacts(id,org_id,client_id,name,email,phone) values
  (pg_temp.seg_id(30),pg_temp.seg_id(10),pg_temp.seg_id(20),'Somchai Example','somchai@example.com','081-234-5678'),
  (pg_temp.seg_id(31),pg_temp.seg_id(10),pg_temp.seg_id(20),'Somsri Example','somsri@example.com',null),
  (pg_temp.seg_id(32),pg_temp.seg_id(10),pg_temp.seg_id(21),'Malee Example','malee@example.com',null),
  (pg_temp.seg_id(33),pg_temp.seg_id(10),pg_temp.seg_id(21),'Anan Example','anan@example.com',null),
  (pg_temp.seg_id(34),pg_temp.seg_id(10),pg_temp.seg_id(22),'Kanya Example','kanya@example.com',null),
  (pg_temp.seg_id(35),pg_temp.seg_id(10),pg_temp.seg_id(22),'Preecha Example','preecha@example.com',null),
  (pg_temp.seg_id(40),pg_temp.seg_id(11),pg_temp.seg_id(25),'Foreign Example','foreign@example.com',null);

-- Consent: 30, 33 and 35 granted; 32 withdrawn; 34 granted for another purpose only; 31 has no record.
insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref) values
  (pg_temp.seg_id(10),pg_temp.seg_id(30),'marketing',true,false,'synthetic-notice-r1'),
  (pg_temp.seg_id(10),pg_temp.seg_id(32),'marketing',false,false,'synthetic-withdrawal'),
  (pg_temp.seg_id(10),pg_temp.seg_id(33),'marketing',true,true,'synthetic-notice-r1'),
  (pg_temp.seg_id(10),pg_temp.seg_id(34),'service_updates',true,false,'synthetic-notice-r1'),
  (pg_temp.seg_id(10),pg_temp.seg_id(35),'marketing',true,false,'synthetic-notice-r1'),
  -- A grant recorded in another workspace must not count here.
  (pg_temp.seg_id(11),pg_temp.seg_id(31),'marketing',true,false,'synthetic-notice-r1'),
  (pg_temp.seg_id(11),pg_temp.seg_id(40),'marketing',true,false,'synthetic-notice-r1');

-- Tags live on customer-inbox conversations linked to a contact.
insert into public.inbox_threads(org_id,title,tags,contact_id) values
  (pg_temp.seg_id(10),'Synthetic thread 1',array['VIP'],pg_temp.seg_id(30)),
  (pg_temp.seg_id(10),'Synthetic thread 2',array['vip','wholesale'],pg_temp.seg_id(31)),
  (pg_temp.seg_id(10),'Synthetic thread 3',array['wholesale'],pg_temp.seg_id(33)),
  (pg_temp.seg_id(10),'Synthetic thread 4',array['unlinked'],null);

-- Purchase history: Retail has two recent paid invoices, Wholesale one large old one plus a draft.
set constraints all immediate;
alter table public.invoices disable trigger user;
insert into public.invoices(id,org_id,client_id,number,status,amount_satang,issue_date) values
  (pg_temp.seg_id(50),pg_temp.seg_id(10),pg_temp.seg_id(20),'SYN-323-1','paid',100000,current_date-40),
  (pg_temp.seg_id(51),pg_temp.seg_id(10),pg_temp.seg_id(20),'SYN-323-2','paid',50000,current_date-10),
  (pg_temp.seg_id(52),pg_temp.seg_id(10),pg_temp.seg_id(21),'SYN-323-3','paid',500000,current_date-200),
  (pg_temp.seg_id(53),pg_temp.seg_id(10),pg_temp.seg_id(21),'SYN-323-4','draft',900000,current_date-1);
set constraints all immediate;
alter table public.invoices enable trigger user;

-- Activity: Retail five days ago, Wholesale 100 days ago through a deal, Dormant never.
insert into public.deals(id,org_id,client_id,title) values(pg_temp.seg_id(60),pg_temp.seg_id(10),pg_temp.seg_id(21),'Synthetic deal');
insert into public.activities(org_id,client_id,owner) values(pg_temp.seg_id(10),pg_temp.seg_id(20),pg_temp.seg_id(1));
insert into public.activities(org_id,deal_id,owner) values(pg_temp.seg_id(10),pg_temp.seg_id(60),pg_temp.seg_id(1));
set constraints all immediate;
alter table public.activities disable trigger user;
update public.activities set created_at=now()-interval '5 days' where org_id=pg_temp.seg_id(10) and deal_id is null;
update public.activities set created_at=now()-interval '100 days' where org_id=pg_temp.seg_id(10) and deal_id is not null;
set constraints all immediate;
alter table public.activities enable trigger user;

select is((select count(*) from information_schema.columns c
  left join public.privacy_classification r on r.table_name=c.table_name and r.column_name=c.column_name
  where c.table_schema='public' and c.table_name='customer_segments' and r.table_name is null),0::bigint,'every segment column has a data classification');
select ok(not has_function_privilege('anon','public.customer_broadcast_list(uuid,uuid)','execute'),'anonymous callers cannot read a broadcast list');
select ok(not has_function_privilege('authenticated','private.customer_segment_contacts(uuid,jsonb)','execute'),'the matcher is not callable without the access check');
select ok(not has_table_privilege('authenticated','public.customer_segments','insert,update,delete'),'segments are written only by commands');

set local role authenticated;
select pg_temp.as_user(2);

-- Segment counts match the fixtures (matched/consented).
select is(pg_temp.counts('{}'),'6/3','all contacts: six matched, three with marketing consent');
select is(pg_temp.counts('{"tags":["vip"]}'),'2/1','tag filter ignores case');
select is(pg_temp.counts('{"tags":[" VIP ","wholesale"]}'),'3/2','any listed tag matches');
select is(pg_temp.counts('{"tags":["unlinked"]}'),'0/0','a tag on an unlinked conversation matches nobody');
select is(pg_temp.counts('{"minPaidInvoices":2}'),'2/1','paid invoice count; drafts do not count');
select is(pg_temp.counts('{"minPaidSatang":200000}'),'2/1','paid total');
select is(pg_temp.counts('{"purchasedWithinDays":30}'),'2/1','recent purchase');
select is(pg_temp.counts('{"activeWithinDays":30}'),'2/1','recent activity');
select is(pg_temp.counts('{"activeWithinDays":365}'),'4/2','activity logged on a deal counts for its client');
select is(pg_temp.counts('{"inactiveForDays":30}'),'4/2','no recent activity, including never');
select is(pg_temp.counts('{"tags":["wholesale"],"minPaidSatang":200000}'),'1/1','filters combine with AND');

-- Invalid filters are refused, not ignored.
select throws_ok($$select public.customer_segment_preview(pg_temp.seg_id(10),'{"unknown":1}')$$,'22023',null,'unknown filter key');
select throws_ok($$select public.customer_segment_preview(pg_temp.seg_id(10),'{"minPaidInvoices":0}')$$,'22023',null,'zero threshold');
select throws_ok($$select public.customer_segment_preview(pg_temp.seg_id(10),'{"minPaidInvoices":1.5}')$$,'22023',null,'fractional threshold');
select throws_ok($$select public.customer_segment_preview(pg_temp.seg_id(10),'{"activeWithinDays":"7"}')$$,'22023',null,'text instead of a number');
select throws_ok($$select public.customer_segment_preview(pg_temp.seg_id(10),'{"activeWithinDays":7,"inactiveForDays":7}')$$,'22023',null,'contradictory activity filters');
select throws_ok($$select public.customer_segment_preview(pg_temp.seg_id(10),'{"tags":"vip"}')$$,'22023',null,'tags must be a list');

-- Saved segments and the broadcast list.
select lives_ok($$select public.create_customer_segment(pg_temp.seg_id(10),'  Everyone ','{}')$$,'a member with client access saves a segment');
select throws_ok($$select public.create_customer_segment(pg_temp.seg_id(10),'everyone','{}')$$,'23505',null,'segment names are unique per workspace');
select throws_ok($$select public.create_customer_segment(pg_temp.seg_id(10),' ','{}')$$,'22023',null,'a name is required');
select lives_ok($$select public.create_customer_segment(pg_temp.seg_id(10),'VIP',' {"tags":["VIP","vip"]}')$$,'tags are normalised when saved');
select is((select criteria from public.customer_segments where name='VIP'),'{"tags":["vip"]}'::jsonb,'stored filter is normalised');
select is((select created_by from public.customer_segments where name='Everyone'),pg_temp.seg_id(2),'the creator is recorded');

create function pg_temp.broadcast(segment text) returns jsonb language sql as $$
  select public.customer_broadcast_list(pg_temp.seg_id(10),(select id from public.customer_segments where name=segment));
$$;
select is((select jsonb_agg(c->>'name' order by c->>'name') from jsonb_array_elements(pg_temp.broadcast('Everyone')->'contacts') c),
  '["Anan Example","Preecha Example","Somchai Example"]'::jsonb,'the broadcast list holds only contacts with granted marketing consent');
select is(pg_temp.broadcast('Everyone')->>'matched','6','the list reports how many contacts matched');
select is(pg_temp.broadcast('Everyone')->>'consented','3','and how many may be contacted');
select ok(not exists(select 1 from jsonb_array_elements(pg_temp.broadcast('Everyone')->'contacts') c
  where c->>'name' in ('Somsri Example','Malee Example','Kanya Example','Foreign Example')),
  'no record, withdrawn, other-purpose and other-workspace consent are all excluded');
select is(public.customer_segments_overview(pg_temp.seg_id(10))->'segments'->0->>'name','Everyone','overview lists saved segments by name');
select is((public.customer_segments_overview(pg_temp.seg_id(10))->'segments'->1->>'consented'),'1','overview carries consented counts');
select is(public.customer_segments_overview(pg_temp.seg_id(10))->'tags','["vip","wholesale"]'::jsonb,'overview offers tags from linked conversations only');

-- Unsubscribe withdraws consent, is idempotent and is audited.
select is(public.unsubscribe_marketing_contact(pg_temp.seg_id(10),pg_temp.seg_id(30)),true,'unsubscribe withdraws marketing consent');
select is(public.unsubscribe_marketing_contact(pg_temp.seg_id(10),pg_temp.seg_id(30)),false,'a repeated unsubscribe changes nothing');
select is(pg_temp.counts('{}'),'6/2','an unsubscribed contact leaves every broadcast list');
select ok(not exists(select 1 from jsonb_array_elements(pg_temp.broadcast('VIP')->'contacts')),'the VIP list is now empty');
select is(public.unsubscribe_marketing_contact(pg_temp.seg_id(10),pg_temp.seg_id(31)),true,'a contact with no record can be marked unsubscribed');
select is(pg_temp.counts('{}'),'6/2','recording an opt-out never adds a contact');
select throws_ok($$select public.unsubscribe_marketing_contact(pg_temp.seg_id(10),pg_temp.seg_id(40))$$,'P0002',null,'a contact from another workspace is not found');

-- Permissions are enforced in the database.
select throws_ok($$select public.customer_segment_preview(pg_temp.seg_id(11),'{}')$$,'42501',null,'another workspace is denied');
select throws_ok($$select public.customer_broadcast_list(pg_temp.seg_id(11),pg_temp.seg_id(99))$$,'42501',null,'another workspace cannot be listed');
select pg_temp.as_user(3);
select throws_ok($$select public.customer_segment_preview(pg_temp.seg_id(10),'{}')$$,'42501',null,'a member without the Clients module cannot preview');
select throws_ok($$select public.customer_segments_overview(pg_temp.seg_id(10))$$,'42501',null,'or list segments');
select throws_ok($$select pg_temp.broadcast('Everyone')$$,'42501',null,'or read a broadcast list');
select throws_ok($$select public.create_customer_segment(pg_temp.seg_id(10),'Denied','{}')$$,'42501',null,'or save a segment');
select throws_ok($$select public.unsubscribe_marketing_contact(pg_temp.seg_id(10),pg_temp.seg_id(33))$$,'42501',null,'or record an unsubscribe');
select is((select count(*) from public.customer_segments),0::bigint,'row level security hides segments from that member');
select pg_temp.as_user(4);
select is((select count(*) from public.customer_segments),0::bigint,'and from other workspaces');
select throws_ok($$select public.delete_customer_segment(pg_temp.seg_id(10),(select id from public.customer_segments limit 1))$$,'42501',null,'another workspace cannot delete');

select pg_temp.as_user(1);
select lives_ok($$select public.delete_customer_segment(pg_temp.seg_id(10),(select id from public.customer_segments where name='VIP'))$$,'a segment can be deleted');
select throws_ok($$select public.delete_customer_segment(pg_temp.seg_id(10),pg_temp.seg_id(99))$$,'P0002',null,'a missing segment is reported');

reset role;
select is((select count(*) from public.audit_log where org_id=pg_temp.seg_id(10) and entity='privacy_consent'
  and meta->>'source'='crm_unsubscribe' and meta->>'granted'='false'),2::bigint,'each withdrawal is audited once');
select is((select granted from public.privacy_consents where org_id=pg_temp.seg_id(11) and subject_id=pg_temp.seg_id(31)),true,'another workspace''s consent record is untouched');

select * from finish();
rollback;
