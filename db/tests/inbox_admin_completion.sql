begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
do $$ begin execute format('grant bbn_inbox_worker to %I',session_user); end $$;
grant usage on schema extensions to bbn_inbox_worker;
create function pg_temp.admin_id(n integer) returns uuid language sql immutable as $$
  select ('bb360000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.inbox_actor(n integer) returns text language sql as $$
  select set_config('request.jwt.claims',json_build_object('sub',pg_temp.admin_id(n),'role','authenticated','aal','aal1')::text,true);
$$;
insert into auth.users(id) select pg_temp.admin_id(n) from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.admin_id(10),'Synthetic inbox admin','synthetic-inbox-admin'),
  (pg_temp.admin_id(11),'Synthetic foreign inbox admin','synthetic-inbox-admin-foreign');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.admin_id(10),pg_temp.admin_id(1),'owner'),(pg_temp.admin_id(10),pg_temp.admin_id(2),'member'),
  (pg_temp.admin_id(11),pg_temp.admin_id(3),'owner'),(pg_temp.admin_id(10),pg_temp.admin_id(4),'accountant'),
  (pg_temp.admin_id(10),pg_temp.admin_id(5),'member');
update public.user_roles set role_key='warehouse' where org_id=pg_temp.admin_id(10) and user_id=pg_temp.admin_id(5);
-- The customer inbox belongs to the contact centre job role, not the base member role (item 184).
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.admin_id(10),pg_temp.admin_id(2),'contact_center');
insert into public.clients(id,org_id,name) values
  (pg_temp.admin_id(20),pg_temp.admin_id(10),'Synthetic customer'),
  (pg_temp.admin_id(21),pg_temp.admin_id(10),'Synthetic different customer');
insert into public.contacts(id,org_id,client_id,name) values
  (pg_temp.admin_id(30),pg_temp.admin_id(10),pg_temp.admin_id(20),'Synthetic contact');
insert into public.org_departments(id,org_id,name,name_th) values
  (pg_temp.admin_id(40),pg_temp.admin_id(10),'Synthetic support','ทีมตัวอย่าง'),
  (pg_temp.admin_id(41),pg_temp.admin_id(11),'Synthetic foreign team','');
insert into public.inbox_threads(id,org_id,title,contact_id) values
  (pg_temp.admin_id(50),pg_temp.admin_id(10),'Synthetic conversation',pg_temp.admin_id(30)),
  (pg_temp.admin_id(51),pg_temp.admin_id(11),'Synthetic foreign conversation',null);
insert into public.invoices(id,org_id,client_id,number) values
  (pg_temp.admin_id(60),pg_temp.admin_id(10),pg_temp.admin_id(20),'SYN-360-1'),
  (pg_temp.admin_id(61),pg_temp.admin_id(10),pg_temp.admin_id(21),'SYN-360-OTHER');

select ok(not has_function_privilege('anon','public.inbox_customer_context(uuid,uuid)','execute'),'anonymous callers cannot read customer context');
select ok(not has_function_privilege('service_role','public.set_inbox_routing(uuid,uuid,jsonb)','execute'),'public API identity cannot route conversations');
select ok(not has_function_privilege('authenticated','public.purge_inbox_content()','execute'),'human sessions cannot bypass retention policy');
select ok(not has_function_privilege('bbn_inbox_worker','public.save_inbox_retention(uuid,integer,integer,text)','execute'),'worker cannot approve retention');
select ok(not has_table_privilege('authenticated','public.privacy_consents','select'),'consent store remains command-only');
set local role authenticated;
select pg_temp.inbox_actor(2);
select lives_ok($$select public.set_inbox_routing(pg_temp.admin_id(10),pg_temp.admin_id(50),jsonb_build_object('department_id',pg_temp.admin_id(40),'order_reference','  SYN-ORDER-360  '))$$,'member routes to an existing team and saves an external order reference');
select is((select assigned_department_id from public.inbox_threads where id=pg_temp.admin_id(50)),pg_temp.admin_id(40),'team assignment persists');
select is((select order_reference from public.inbox_threads where id=pg_temp.admin_id(50)),'SYN-ORDER-360','order reference is trimmed');
select throws_ok($$select public.set_inbox_routing(pg_temp.admin_id(10),pg_temp.admin_id(50),jsonb_build_object('department_id',pg_temp.admin_id(41)))$$,'23503',null,'foreign team rejected by tenant FK');
select throws_ok($$select public.set_inbox_routing(pg_temp.admin_id(10),pg_temp.admin_id(51),jsonb_build_object('order_reference','SYN'))$$,'P0002','Thread unavailable','foreign conversation cannot be changed');
select throws_ok($$select public.set_inbox_routing(pg_temp.admin_id(10),pg_temp.admin_id(50),jsonb_build_object('order_reference',repeat('x',101)))$$,'22023',null,'overlong order rejected at SQL boundary');
select is(public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(50))->>'marketing',null::text,'missing consent remains unknown');
select is(jsonb_array_length(public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(50))->'orders'),1,'linked customer order references are visible');
select throws_ok($$select public.save_inbox_retention(pg_temp.admin_id(10),7,7,'Synthetic approval')$$,'42501','Not permitted','member cannot approve retention');
select throws_ok($$select public.privacy_command(pg_temp.admin_id(10),'consent',jsonb_build_object('subjectId',pg_temp.admin_id(30),'purpose','marketing','granted',true,'explicit',false,'noticeRef','Synthetic notice'))$$,'42501','Privacy access denied','member cannot grant consent');
select pg_temp.inbox_actor(1);
select is((public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(50))->'invoices'->0->>'number'),'SYN-360-1','invoice history uses the linked customer');
select is(jsonb_array_length(public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(50))->'invoices'),1,'another customer invoice is excluded');
select lives_ok($$select public.privacy_command(pg_temp.admin_id(10),'consent',jsonb_build_object('subjectId',pg_temp.admin_id(30),'purpose','marketing','granted',true,'explicit',false,'noticeRef','Synthetic notice'))$$,'owner records evidenced consent in shared store');
select is(public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(50))->>'marketing','granted','shared marketing grant is displayed');
select lives_ok($$select public.save_inbox_retention(pg_temp.admin_id(10),7,3,'Synthetic approval')$$,'owner saves approved retention periods');
select throws_ok($$select public.save_inbox_retention(pg_temp.admin_id(10),0,3,'Synthetic approval')$$,'22023',null,'invalid periods rejected');
select throws_ok($$select public.save_inbox_retention(pg_temp.admin_id(10),7,3,' ')$$,'22023',null,'approval evidence required');
select pg_temp.inbox_actor(2);
select is(public.unsubscribe_marketing_contact(pg_temp.admin_id(10),pg_temp.admin_id(30)),true,'existing unsubscribe withdraws shared marketing consent');
select is(public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(50))->>'marketing','withdrawn','withdrawal is reflected in inbox');
select is((public.customer_segment_preview(pg_temp.admin_id(10),'{}')->>'consented')::integer,0,'withdrawn contact excluded by existing broadcast matcher');
select lives_ok($$select public.set_inbox_routing(pg_temp.admin_id(10),pg_temp.admin_id(50),'{"department_id":null,"order_reference":""}'::jsonb)$$,'team and order reference can be cleared');
select is((select assigned_department_id from public.inbox_threads where id=pg_temp.admin_id(50)),null::uuid,'team is cleared');
select lives_ok($$select public.set_inbox_routing(pg_temp.admin_id(10),pg_temp.admin_id(50),jsonb_build_object('department_id',pg_temp.admin_id(40),'order_reference','SYN-ORDER-360'))$$,'team can be reassigned');
select lives_ok($$select public.set_inbox_routing(pg_temp.admin_id(10),pg_temp.admin_id(50),'{"order_reference":"SYN-NEW-360"}')$$,'order-only update succeeds');
select is((select assigned_department_id from public.inbox_threads where id=pg_temp.admin_id(50)),pg_temp.admin_id(40),'order update preserves team');
select lives_ok($$select public.set_inbox_routing(pg_temp.admin_id(10),pg_temp.admin_id(50),'{"department_id":null}')$$,'team-only update succeeds');
select is((select order_reference from public.inbox_threads where id=pg_temp.admin_id(50)),'SYN-NEW-360','team update preserves independently saved order');
select throws_ok($$select public.set_inbox_routing(pg_temp.admin_id(10),pg_temp.admin_id(50),'{"org_id":"forbidden"}')$$,'22023','Invalid routing','unknown routing fields denied');
select pg_temp.inbox_actor(3);
select throws_ok($$select public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(50))$$,'42501','Not permitted','foreign owner cannot read customer context');
select throws_ok($$select public.inbox_threads_page(pg_temp.admin_id(10))$$,'42501','Not permitted','foreign owner cannot page threads');
select pg_temp.inbox_actor(4);
select throws_ok($$select public.set_inbox_routing(pg_temp.admin_id(10),pg_temp.admin_id(50),'{"department_id":null,"order_reference":""}'::jsonb)$$,'42501','Not permitted','accountant cannot route');
select pg_temp.inbox_actor(5);
select throws_ok($$select public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(50))$$,'42501','Not permitted','module permission required independently of membership');
reset role;
insert into public.roles(key,org_id,name_en,name_th,base_role,position)
  values('custom_bb3600000000',pg_temp.admin_id(10),'Synthetic inbox only','กล่องข้อความตัวอย่าง','member',360);
insert into public.role_permissions(role_key,permission_key) values('custom_bb3600000000','crm_inbox:access');
update public.user_roles set role_key='custom_bb3600000000' where org_id=pg_temp.admin_id(10) and user_id=pg_temp.admin_id(5);
insert into public.inbox_threads(id,org_id,title) values(pg_temp.admin_id(52),pg_temp.admin_id(10),'Synthetic conversation without a customer');
set local role authenticated;
select pg_temp.inbox_actor(5);
-- Item 63 (20261231006350 private.crm_thread_visible): a conversation linked to a customer is visible only to a caller
-- who can see that customer, so a role without clients cannot open it at all. Every documented inbox role of the
-- 29-role matrix (crm_manager, contact_center, telesale, sales) also holds clients.
select throws_ok($$select public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(50))$$,'P0002','Thread unavailable','inbox-only role cannot open a customer-linked conversation');
select is(public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(52))->>'canViewCustomer','false','inbox-only role cannot read client consent');
select is(public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(52))->>'marketing',null::text,'inbox-only role receives no consent state');
select is(jsonb_array_length(public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(52))->'orders'),0,'inbox-only role receives no customer history');
select is(public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(52))->>'canViewInvoices','false','inbox-only role cannot read financial history');
select is(jsonb_array_length(public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(52))->'invoices'),0,'inbox-only role receives no invoice data');
reset role;
delete from public.inbox_threads where id=pg_temp.admin_id(52);
delete from public.org_departments where id=pg_temp.admin_id(40);
select is((select assigned_department_id from public.inbox_threads where id=pg_temp.admin_id(50)),null::uuid,'deleted team clears routing without deleting thread');
insert into public.inbox_threads(id,org_id,title,updated_at)
  select pg_temp.admin_id(100+n),pg_temp.admin_id(10),'Synthetic paged thread '||n,now() from generate_series(1,110) n;
set local role authenticated;
select pg_temp.inbox_actor(2);
select is((select count(*)::integer from public.inbox_threads_page(pg_temp.admin_id(10))),101,'thread page has one lookahead row');
select is((select count(*)::integer from public.inbox_threads_page(pg_temp.admin_id(10),100)),11,'second page reaches older conversations');
select throws_ok($$select public.inbox_threads_page(pg_temp.admin_id(10),-1)$$,'22023','Invalid page','negative SQL paging rejected');
reset role;

insert into public.inbox_connections(id,org_id,channel) values(pg_temp.admin_id(70),pg_temp.admin_id(10),'line');
insert into public.inbox_identities(id,org_id,connection_id,thread_id,user_id,conversation_id)
  values(pg_temp.admin_id(71),pg_temp.admin_id(10),pg_temp.admin_id(70),pg_temp.admin_id(50),'synthetic-buyer','synthetic-thread');
insert into public.inbox_messages(id,org_id,identity_id,connection_id,platform_id,request_id,direction,kind,body,delivery,happened_at,created_at)
  values(pg_temp.admin_id(72),pg_temp.admin_id(10),pg_temp.admin_id(71),pg_temp.admin_id(70),'synthetic-platform',pg_temp.admin_id(73),'out','text','Synthetic expired content','unknown',now()-interval '20 days',now()-interval '20 days');
insert into public.inbox_notes(id,org_id,thread_id,body,created_by,created_at)
  values(pg_temp.admin_id(74),pg_temp.admin_id(10),pg_temp.admin_id(50),'Synthetic expired note',pg_temp.admin_id(2),now()-interval '10 days');
set local role authenticated;
select pg_temp.inbox_actor(2);
select is((select count(*)::integer from public.inbox_messages where id=pg_temp.admin_id(72)),0,'expired content unreadable even before cleanup');
select is((select count(*)::integer from public.inbox_notes where id=pg_temp.admin_id(74)),0,'expired notes unreadable before cleanup');
reset role;
set local role bbn_inbox_worker;
select lives_ok($$select public.purge_inbox_raw_events()$$,'existing scheduler also purges content');
reset role;
select is((select body from public.inbox_messages where id=pg_temp.admin_id(72)),'','message body is erased');
select is((select request_id from public.inbox_messages where id=pg_temp.admin_id(72)),pg_temp.admin_id(73),'request dedupe key survives');
select is((select platform_id from public.inbox_messages where id=pg_temp.admin_id(72)),'synthetic-platform','platform replay key survives');
select is((select delivery from public.inbox_messages where id=pg_temp.admin_id(72)),'unknown','uncertain delivery evidence survives');
select is((select happened_at from public.inbox_messages where id=pg_temp.admin_id(72)),now()-interval '20 days','SLA timestamp survives');
select ok((select erased_at is not null from public.inbox_notes where id=pg_temp.admin_id(74)),'note redaction is marked');
select is(public.purge_inbox_content(),0,'redaction is idempotent');
insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at,created_at)
  select pg_temp.admin_id(10),pg_temp.admin_id(71),pg_temp.admin_id(70),'in','text','Synthetic expired batch','received',now(),now()-interval '20 days' from generate_series(1,1001);
select is(public.purge_inbox_content(),1000,'one purge bounds work to 1000 messages');
select is(public.purge_inbox_content(),1,'next purge finishes remaining content');
set local role authenticated;
select pg_temp.inbox_actor(2);
select is((select count(*)::integer from public.inbox_messages where id=pg_temp.admin_id(72) and body=''),1,'redacted transport receipt remains readable');
reset role;
insert into public.clients(id,org_id,name,updated_at) values (pg_temp.admin_id(22),pg_temp.admin_id(11),'Synthetic foreign customer',now()),
  (pg_temp.admin_id(23),pg_temp.admin_id(10),'Synthetic expired customer',now()-interval '400 days');
insert into public.contacts(id,org_id,client_id,name,updated_at) values
  (pg_temp.admin_id(31),pg_temp.admin_id(10),pg_temp.admin_id(20),'Synthetic bystander',now()),
  (pg_temp.admin_id(32),pg_temp.admin_id(11),pg_temp.admin_id(22),'Synthetic foreign contact',now()),
  (pg_temp.admin_id(33),pg_temp.admin_id(10),pg_temp.admin_id(23),'Synthetic expired contact',now()-interval '400 days');
update public.inbox_threads set order_reference='Synthetic contact reference' where id=pg_temp.admin_id(50);
update public.inbox_threads set contact_id=pg_temp.admin_id(32),order_reference='Synthetic foreign reference' where id=pg_temp.admin_id(51);
insert into public.inbox_threads(id,org_id,title,contact_id,order_reference) values
  (pg_temp.admin_id(52),pg_temp.admin_id(10),'Synthetic bystander',pg_temp.admin_id(31),'Synthetic bystander reference'),
  (pg_temp.admin_id(53),pg_temp.admin_id(10),'Synthetic expired contact',pg_temp.admin_id(33),'Synthetic expired reference');
insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref)
  select org_id,id,'marketing',true,false,'Synthetic erasure test' from public.contacts
  where id in (pg_temp.admin_id(30),pg_temp.admin_id(31),pg_temp.admin_id(32),pg_temp.admin_id(33))
  on conflict(org_id,subject_id,purpose) do update set granted=true;
insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref) values
  (pg_temp.admin_id(10),pg_temp.admin_id(30),'analytics',true,false,'Synthetic other purpose');
update public.privacy_consents set changed_at=now()-interval '1 day' where subject_id=pg_temp.admin_id(30) and purpose='marketing';
select ok(not has_function_privilege('authenticated','private.anonymise_contact(uuid,uuid)','execute'),'inbox integration keeps erasure helper private');
set local role authenticated;
select pg_temp.inbox_actor(1);
select is(jsonb_array_length(public.export_person(pg_temp.admin_id(10),'contact',pg_temp.admin_id(30))->'channelOrderReferences'),1,'contact export includes only that contact order references');
select is(public.export_person(pg_temp.admin_id(10),'contact',pg_temp.admin_id(30))->'channelOrderReferences'->0->>'order_reference','Synthetic contact reference','contact export includes saved reference text');
select ok((public.erase_person(pg_temp.admin_id(10),'contact',pg_temp.admin_id(30))->>'records')::integer>0,'contact erasure processes inbox references and consent');
select is((select order_reference from public.inbox_threads where id=pg_temp.admin_id(50)),null::text,'contact erasure clears saved order reference');
select is(public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(50))->>'marketing','withdrawn','contact erasure withdraws existing marketing consent');
select is(public.erase_person(pg_temp.admin_id(10),'contact',pg_temp.admin_id(30))->>'records','0','reference and consent erasure are idempotent');
reset role;
select is((select granted from public.privacy_consents where subject_id=pg_temp.admin_id(30) and purpose='analytics'),true,'erasure withdrawal leaves other consent purposes unchanged');
select is((select changed_at from public.privacy_consents where subject_id=pg_temp.admin_id(30) and purpose='marketing'),now(),'erasure withdrawal records its time');
select is((select order_reference from public.inbox_threads where id=pg_temp.admin_id(52)),'Synthetic bystander reference','same-client bystander reference survives');
select is((select order_reference from public.inbox_threads where id=pg_temp.admin_id(51)),'Synthetic foreign reference','foreign reference survives');
select is((select count(*) from public.privacy_consents where subject_id in (pg_temp.admin_id(31),pg_temp.admin_id(32)) and granted),2::bigint,'bystander marketing grants survive');
select is((select count(*) from public.audit_log where org_id=pg_temp.admin_id(10) and entity='privacy_personal_data' and action='marketing_withdrawn' and entity_id=pg_temp.admin_id(30)),1::bigint,'marketing withdrawal records one erasure audit');
update public.inbox_threads set order_reference='Synthetic late reference' where id=pg_temp.admin_id(50);
set local role authenticated;
select lives_ok($$select public.erase_person(pg_temp.admin_id(10),'contact',pg_temp.admin_id(30))$$,'repeat erasure clears a subsequently saved reference');
reset role;
select is((select order_reference from public.inbox_threads where id=pg_temp.admin_id(50)),null::text,'later reference is cleared even with unchanged erasure marker');
insert into public.personal_data_retention(org_id,category,retain_days,updated_by) values (pg_temp.admin_id(10),'contacts',365,pg_temp.admin_id(1));
select set_config('request.jwt.claims','{"role":"service_role"}',true);
set local role service_role;
select is(public.purge_personal_data(200,true)->>'contacts','1','scheduled dry run finds the expired contact');
reset role;
select is((select order_reference from public.inbox_threads where id=pg_temp.admin_id(53)),'Synthetic expired reference','scheduled dry run preserves reference');
select is((select granted from public.privacy_consents where subject_id=pg_temp.admin_id(33)),true,'scheduled dry run preserves consent');
set local role service_role;
select is(public.purge_personal_data(200,false)->>'contacts','1','actorless scheduled purge erases the expired contact');
reset role;
select is((select order_reference from public.inbox_threads where id=pg_temp.admin_id(53)),null::text,'scheduled purge clears expired contact reference');
select is((select granted from public.privacy_consents where subject_id=pg_temp.admin_id(33)),false,'actorless scheduled purge withdraws consent');
select is((select count(*) from public.audit_log where org_id=pg_temp.admin_id(10) and entity='privacy_personal_data' and action='marketing_withdrawn' and entity_id=pg_temp.admin_id(33) and actor_id is null),1::bigint,'scheduled withdrawal audit records the change without inventing an actor');
set local role authenticated;
select pg_temp.inbox_actor(1);
select lives_ok($$select public.erase_person(pg_temp.admin_id(10),'client',pg_temp.admin_id(20))$$,'whole-client erasure reaches linked references');
reset role;
select is((select order_reference from public.inbox_threads where id=pg_temp.admin_id(52)),null::text,'whole-client erasure clears its remaining contact reference');
select is((select granted from public.privacy_consents where subject_id=pg_temp.admin_id(31)),false,'whole-client erasure withdraws remaining contact marketing');
insert into public.clients(id,org_id,name) values (pg_temp.admin_id(24),pg_temp.admin_id(10),'Synthetic restricted customer');
insert into public.contacts(id,org_id,client_id,name,phone) values (pg_temp.admin_id(34),pg_temp.admin_id(10),pg_temp.admin_id(24),'Synthetic restricted contact','0800000360');
insert into public.inbox_threads(id,org_id,title,contact_id) values
  (pg_temp.admin_id(54),pg_temp.admin_id(10),'Synthetic suggestion source',null),
  (pg_temp.admin_id(55),pg_temp.admin_id(10),'Synthetic matched conversation',pg_temp.admin_id(34));
insert into public.inbox_identities(id,org_id,thread_id,connection_id,user_id,conversation_id,phone) values
  (pg_temp.admin_id(76),pg_temp.admin_id(10),pg_temp.admin_id(54),pg_temp.admin_id(70),'synthetic-suggest-source','synthetic-suggest-source','0800000360'),
  (pg_temp.admin_id(77),pg_temp.admin_id(10),pg_temp.admin_id(55),pg_temp.admin_id(70),'synthetic-suggest-match','synthetic-suggest-match','0800000360');
delete from public.user_roles where org_id=pg_temp.admin_id(10) and user_id=pg_temp.admin_id(2) and role_key='contact_center';
update public.user_roles set role_key='warehouse' where org_id=pg_temp.admin_id(10) and user_id=pg_temp.admin_id(2);
set local role authenticated;
select pg_temp.inbox_actor(5);
select is((select count(*) from public.contacts where id=pg_temp.admin_id(34)),0::bigint,'inbox-only role cannot read raw contact rows');
select is((select count(*) from public.inbox_suggest_contacts(pg_temp.admin_id(10),pg_temp.admin_id(54))),0::bigint,'contact suggestions preserve the client-module boundary');
-- Item 63 (20261231006350 private.crm_thread_visible): the matching conversation belongs to a customer this role
-- cannot see, so it is neither suggested nor opened.
select is((select count(*) from public.inbox_suggest_threads(pg_temp.admin_id(10),pg_temp.admin_id(54))),0::bigint,'inbox-only role is not offered a customer-linked conversation');
select throws_ok($$select public.inbox_customer_context(pg_temp.admin_id(10),pg_temp.admin_id(55))$$,'P0002','Thread unavailable','inbox-only profile remains customer-restricted');
select pg_temp.inbox_actor(2);
select throws_ok($$select public.inbox_suggest_contacts(pg_temp.admin_id(10),pg_temp.admin_id(54))$$,'42501','Not permitted','a role without inbox access cannot suggest contacts');
select throws_ok($$select public.inbox_suggest_threads(pg_temp.admin_id(10),pg_temp.admin_id(54))$$,'42501','Not permitted','a role without inbox access cannot suggest threads');
select pg_temp.inbox_actor(1);
select is((select id from public.inbox_suggest_contacts(pg_temp.admin_id(10),pg_temp.admin_id(54))),pg_temp.admin_id(34),'authorized client and inbox access retains matching suggestions');
select pg_temp.inbox_actor(3);
select throws_ok($$select public.inbox_suggest_contacts(pg_temp.admin_id(10),pg_temp.admin_id(54))$$,'42501','Not permitted','foreign organization cannot obtain contact suggestions');
select throws_ok($$select public.inbox_suggest_threads(pg_temp.admin_id(10),pg_temp.admin_id(54))$$,'42501','Not permitted','foreign organization cannot obtain thread suggestions');
reset role;
select * from finish();
rollback;
