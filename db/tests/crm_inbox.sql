-- Run only against an isolated test database; all fixtures roll back.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.inbox_id(n integer) returns uuid language sql immutable as $$
  select ('bb140000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id,email,email_confirmed_at) values
  (pg_temp.inbox_id(1),'synthetic-inbox-owner@example.invalid',now()),
  (pg_temp.inbox_id(2),'synthetic-inbox-member@example.invalid',now()),
  (pg_temp.inbox_id(3),'synthetic-inbox-other@example.invalid',now());
insert into public.organizations(id,name,slug) values
  (pg_temp.inbox_id(10),'Synthetic inbox','synthetic-inbox'),
  (pg_temp.inbox_id(11),'Synthetic other inbox','synthetic-other-inbox');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.inbox_id(10),pg_temp.inbox_id(1),'owner'),
  (pg_temp.inbox_id(10),pg_temp.inbox_id(2),'member'),
  (pg_temp.inbox_id(11),pg_temp.inbox_id(3),'owner')
  on conflict(org_id,user_id) do update set role=excluded.role;
insert into public.inbox_connections(id,org_id,channel) values(pg_temp.inbox_id(20),pg_temp.inbox_id(10),'line');
insert into public.inbox_credentials(id,org_id,ciphertext) values(pg_temp.inbox_id(20),pg_temp.inbox_id(10),'v1.'||repeat('x',40));

select ok(not enabled,'new connections are disabled') from public.inbox_connections where id=pg_temp.inbox_id(20);
select ok(c.relrowsecurity and c.relforcerowsecurity, c.relname||' enforces RLS') from pg_class c
  join pg_namespace n on n.oid=c.relnamespace where n.nspname='public' and c.relkind='r' and c.relname like 'inbox_%';
select ok(not has_table_privilege('anon',c.oid,'INSERT,UPDATE,DELETE'),'anon has no direct writes to '||c.relname) from pg_class c
  join pg_namespace n on n.oid=c.relnamespace where n.nspname='public' and c.relkind='r' and c.relname like 'inbox_%';
select ok(not has_table_privilege('authenticated',c.oid,'INSERT'),'human sessions cannot bypass commands for '||c.relname) from pg_class c
  join pg_namespace n on n.oid=c.relnamespace where n.nspname='public' and c.relkind='r' and c.relname like 'inbox_%';
select ok(not has_function_privilege('anon','public.ingest_inbox_events(uuid,text,text,text,jsonb)','EXECUTE'),'anon cannot ingest');
select ok(not has_function_privilege('anon','public.ingest_inbox_events(uuid,text,uuid,text,text,jsonb)','EXECUTE'),'anonymous API cannot invoke the private versioned command');
select ok(not has_function_privilege('authenticated','public.ingest_inbox_events(uuid,text,uuid,text,text,jsonb)','EXECUTE'),'human browser tokens cannot invoke versioned ingress');
select ok(not has_function_privilege('authenticated','public.ingest_inbox_events(uuid,text,text,text,jsonb)','EXECUTE'),'session/API identities cannot ingest');
select ok(not has_function_privilege('service_role','public.ingest_inbox_events(uuid,text,text,text,jsonb)','EXECUTE'),'no elevated API ingest grant');

select throws_ok($$select public.ingest_inbox_events(pg_temp.inbox_id(20),'line',repeat('a',64),'synthetic','[]')$$,'42501','Connection unavailable','disabled connection is rejected');
select throws_ok($$select public.ingest_inbox_events(pg_temp.inbox_id(99),'line',repeat('a',64),'synthetic','[]')$$,'42501','Connection unavailable','unknown connection is rejected');

set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.inbox_id(2),'role','authenticated','aal','aal1')::text,true);
select is((select count(*)::integer from public.inbox_credentials),0,'member cannot read encrypted credentials');
select throws_ok($$select public.save_inbox_connection(pg_temp.inbox_id(10),pg_temp.inbox_id(20),'line','v1.'||repeat('x',40))$$,'42501','Not permitted','member cannot manage credentials');
select throws_ok($$insert into public.inbox_threads(org_id,title) values(pg_temp.inbox_id(10),'forbidden')$$,'42501',null,'direct table writes are denied');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.inbox_id(3),'role','authenticated','aal','aal1')::text,true);
select is((select count(*)::integer from public.inbox_connections),0,'another tenant cannot see connections');
select throws_ok($$select public.inbox_command(pg_temp.inbox_id(10),'quick_reply','{"title":"forbidden","body":"forbidden"}')$$,'42501','Not permitted','another tenant cannot issue commands');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.inbox_id(1),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.enable_inbox_connection(pg_temp.inbox_id(10),pg_temp.inbox_id(20),true)$$,'P0001','A current successful connection test is required','activation requires a successful test of saved credentials');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.inbox_id(1),'role','authenticated')::text,true);
select is((select count(*)::integer from public.inbox_connections),0,'inbox RLS preserves the shared session-assurance requirement');
select throws_ok($$select public.enable_inbox_connection(pg_temp.inbox_id(10),pg_temp.inbox_id(20),false)$$,'42501','Not permitted','missing assurance cannot manage a channel even for an org owner');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.inbox_id(1),'role','authenticated','aal','aal1')::text,true);

reset role;

-- Fixture configuration represents a successful authenticated platform test.
update public.inbox_connections set status='connected',tested_revision=revision,tested_at=now(),enabled=true where id=pg_temp.inbox_id(20);
select throws_ok($$update public.inbox_connections set tested_revision=null where id=pg_temp.inbox_id(20)$$,'23514',null,'an enabled connection requires a non-null tested revision');
select throws_ok($$select public.ingest_inbox_events(pg_temp.inbox_id(20),'line',repeat('a',64),'synthetic',null)$$,'P0001','Invalid event batch','SQL NULL is not a valid event array');
select throws_ok($$select public.ingest_inbox_events(pg_temp.inbox_id(20),'meta',repeat('a',64),'synthetic','[]')$$,'42501','Connection unavailable','wrong channel is rejected');
create function pg_temp.inbox_event() returns jsonb language sql stable as $$
  select jsonb_build_array(jsonb_build_object('id','synthetic-message','userId','synthetic-customer','conversationId','synthetic-conversation','timestamp',floor(extract(epoch from now())*1000),'kind','text','text','synthetic message'));
$$;
select is(public.ingest_inbox_events(pg_temp.inbox_id(20),'line',repeat('a',64),'synthetic-ciphertext',pg_temp.inbox_event()),1,'one verified source event creates one message');
select is(public.ingest_inbox_events(pg_temp.inbox_id(20),'line',repeat('a',64),'synthetic-ciphertext',pg_temp.inbox_event()),0,'same raw event is idempotent');
select is(public.ingest_inbox_events(pg_temp.inbox_id(20),'line',repeat('b',64),'synthetic-ciphertext',pg_temp.inbox_event()),0,'new delivery with the same platform message ID is idempotent');
select is((select count(*)::integer from public.inbox_messages),1,'dedupe preserves a single message');
select is((select count(*)::integer from public.inbox_threads),1,'dedupe preserves a single thread');
select ok((select bool_and(expires_at<=received_at+interval '30 days') from public.inbox_raw_events),'retention is bounded');
select throws_ok($$select public.ingest_inbox_events(pg_temp.inbox_id(20),'line',repeat('c',64),'synthetic',jsonb_build_array(jsonb_build_object('id','stale','userId','customer','conversationId','conversation','timestamp',0,'kind','text','text','old')))$$,'P0001','Event outside replay window','stale unseen messages are rejected');
update public.inbox_threads set assigned_to=pg_temp.inbox_id(2);
insert into public.inbox_reads(org_id,thread_id,user_id) select org_id,id,pg_temp.inbox_id(2) from public.inbox_threads;
delete from public.memberships where org_id=pg_temp.inbox_id(10) and user_id=pg_temp.inbox_id(2);
select is((select assigned_to from public.inbox_threads limit 1),null::uuid,'membership revocation clears assignment');
select is((select count(*)::integer from public.inbox_reads),0,'membership revocation removes read receipts');

select ok(has_function_privilege('bbn_inbox_worker','public.ingest_inbox_events(uuid,text,uuid,text,text,jsonb)','EXECUTE'),'only the internal application command role can ingest');
select ok(not has_function_privilege('bbn_inbox_worker','public.ingest_inbox_events(uuid,text,text,text,jsonb)','EXECUTE'),'unversioned ingress is not available to the application role');
select ok(not has_function_privilege('authenticated','public.test_inbox_connection(uuid,uuid,uuid,text,timestamptz)','EXECUTE'),'clients cannot forge a successful platform test');
select ok(not exists(select 1 from pg_roles where rolname='bbn_inbox_worker' and (rolsuper or rolbypassrls or rolinherit or rolcanlogin)),'internal role has no login, inheritance, superuser or RLS bypass');
select ok(not has_table_privilege('bbn_inbox_worker','public.inbox_messages','INSERT'),'internal role has no direct table insert');
select ok(not has_table_privilege('bbn_inbox_worker','public.inbox_connections','UPDATE'),'internal role has no connection CRUD');
select set_config('inbox_test.revision',(select revision::text from public.inbox_connections where id=pg_temp.inbox_id(20)),true);
-- Supabase's postgres test runner is not a superuser. This grant rolls back.
do $$ begin execute format('grant bbn_inbox_worker to %I',session_user); end $$;
grant usage on schema extensions to bbn_inbox_worker;
set local role bbn_inbox_worker;
select set_config('request.jwt.claims','{"role":"bbn_inbox_worker"}',true);
select throws_ok($$select public.ingest_inbox_events('bb140000-0000-4000-8000-000000000099','line','bb140000-0000-4000-8000-000000000001',repeat('a',64),'synthetic','[]')$$,'42501','Connection unavailable','internal ingress rejects unknown connections');
select throws_ok($$select public.ingest_inbox_events('bb140000-0000-4000-8000-000000000020','meta','bb140000-0000-4000-8000-000000000001',repeat('a',64),'synthetic','[]')$$,'42501','Connection unavailable','internal ingress rejects a mismatched channel');
select throws_ok($$select public.ingest_inbox_events('bb140000-0000-4000-8000-000000000020','line','bb140000-0000-4000-8000-000000000099',repeat('9',64),'synthetic','[]')$$,'42501','Connection unavailable','signature verified with stale credentials cannot be persisted');
select is(public.ingest_inbox_events('bb140000-0000-4000-8000-000000000020','line',current_setting('inbox_test.revision')::uuid,repeat('9',64),'synthetic','[]'),0,'internal command accepts the current enabled revision');
select throws_ok($$insert into public.inbox_messages(org_id,identity_id,connection_id,direction,kind,body,delivery,happened_at) values(gen_random_uuid(),gen_random_uuid(),gen_random_uuid(),'in','text','forbidden','received',now())$$,'42501',null,'internal command credential cannot bypass the RPC');
reset role;
update public.inbox_connections set enabled=false where id=pg_temp.inbox_id(20);
set local role bbn_inbox_worker;
select throws_ok($$select public.ingest_inbox_events('bb140000-0000-4000-8000-000000000020','line','bb140000-0000-4000-8000-000000000001',repeat('c',64),'synthetic','[]')$$,'42501','Connection unavailable','internal ingress rejects a disabled connection');
reset role;
update public.inbox_connections set enabled=true where id=pg_temp.inbox_id(20);
insert into public.inbox_connections(id,org_id,channel,status,tested_at) values(pg_temp.inbox_id(21),pg_temp.inbox_id(10),'meta','connected',now());
update public.inbox_connections set enabled=true,tested_revision=revision where id=pg_temp.inbox_id(21);
select public.ingest_inbox_events(pg_temp.inbox_id(21),'meta',repeat('d',64),'synthetic',jsonb_build_array(jsonb_build_object('id','second-channel-message','userId','second-channel-customer','conversationId','other-conversation','timestamp',floor(extract(epoch from now())*1000),'kind','text','text','hello')));
select public.inbox_update_profile(pg_temp.inbox_id(20),'synthetic-customer','synthetic-conversation','{"name":"Synthetic customer","email":"match@example.invalid","phone":"0812345678"}');
select public.inbox_update_profile(pg_temp.inbox_id(21),'second-channel-customer','other-conversation','{"name":"Same synthetic customer","email":"match@example.invalid","phone":"+66 81 234 5678"}');
insert into public.clients(id,org_id,name) values(pg_temp.inbox_id(40),pg_temp.inbox_id(10),'Synthetic CRM client');
insert into public.contacts(id,org_id,client_id,name,email,phone) values(pg_temp.inbox_id(41),pg_temp.inbox_id(10),pg_temp.inbox_id(40),'Synthetic matching contact','match@example.invalid','0812345678');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.inbox_id(1),'role','authenticated','aal','aal1')::text,true);
select is((select count(*)::integer from public.inbox_suggest_contacts(pg_temp.inbox_id(10),(select thread_id from public.inbox_identities where connection_id=pg_temp.inbox_id(20)))),1,'contact suggestions use normalized phone/email across all org contacts');
select is((select count(*)::integer from public.inbox_suggest_threads(pg_temp.inbox_id(10),(select thread_id from public.inbox_identities where connection_id=pg_temp.inbox_id(20)))),1,'matching customer identities suggest a cross-channel merge');
select is((select count(distinct thread_id)::integer from public.inbox_identities),2,'suggestions do not automatically merge customers');
select throws_ok($$select public.inbox_command(pg_temp.inbox_id(10),'claim_send','{}')$$,'42501','Transport commands are server-only','clients cannot bypass the outbound transport');
reset role;
select set_config('inbox_test.thread',(select thread_id::text from public.inbox_identities where connection_id=pg_temp.inbox_id(20)),true);
select set_config('inbox_test.identity',(select id::text from public.inbox_identities where connection_id=pg_temp.inbox_id(20)),true);
set local role bbn_inbox_worker;
select throws_ok($$select public.inbox_claim_send('bb140000-0000-4000-8000-000000000010','bb140000-0000-4000-8000-000000000001',current_setting('inbox_test.thread')::uuid,current_setting('inbox_test.identity')::uuid,current_setting('inbox_test.revision')::uuid,null,'hello')$$,'P0001','Invalid outbound message','internal claim rejects missing idempotency key');
select is(public.inbox_claim_send('bb140000-0000-4000-8000-000000000010','bb140000-0000-4000-8000-000000000001',current_setting('inbox_test.thread')::uuid,current_setting('inbox_test.identity')::uuid,current_setting('inbox_test.revision')::uuid,'bb140000-0000-4000-8000-000000000060','hello')->>'claimed','true','server atomically claims delivery');
select is(public.inbox_claim_send('bb140000-0000-4000-8000-000000000010','bb140000-0000-4000-8000-000000000001',current_setting('inbox_test.thread')::uuid,current_setting('inbox_test.identity')::uuid,current_setting('inbox_test.revision')::uuid,'bb140000-0000-4000-8000-000000000060','hello')->>'claimed','false','retry cannot call the platform twice');
reset role;
set local role authenticated;
select public.inbox_command(pg_temp.inbox_id(10),'update',jsonb_build_object('thread_id',(select thread_id from public.inbox_identities where connection_id=pg_temp.inbox_id(20)),'contact_id',pg_temp.inbox_id(41)));
select public.inbox_command(pg_temp.inbox_id(10),'merge',jsonb_build_object('thread_id',(select thread_id from public.inbox_identities where connection_id=pg_temp.inbox_id(20)),'target_id',(select thread_id from public.inbox_identities where connection_id=pg_temp.inbox_id(21))));
select is((select t.contact_id from public.inbox_threads t join public.inbox_identities i on i.thread_id=t.id where i.connection_id=pg_temp.inbox_id(21)),pg_temp.inbox_id(41),'merge retains the source customer profile when the target has none');
select is((select count(distinct thread_id)::integer from public.inbox_identities),1,'manual merge joins identities without deleting messages');
select public.inbox_command(pg_temp.inbox_id(10),'unmerge',jsonb_build_object('thread_id',(select thread_id from public.inbox_identities where connection_id=pg_temp.inbox_id(20)),'identity_id',(select id from public.inbox_identities where connection_id=pg_temp.inbox_id(20))));
select is((select count(distinct thread_id)::integer from public.inbox_identities),2,'manual unmerge separates channel identity');
select public.inbox_command(pg_temp.inbox_id(10),'merge',jsonb_build_object('thread_id',(select thread_id from public.inbox_identities where connection_id=pg_temp.inbox_id(20)),'target_id',(select thread_id from public.inbox_identities where connection_id=pg_temp.inbox_id(21))));
select is((select t.contact_id from public.inbox_threads t join public.inbox_identities i on i.thread_id=t.id where i.connection_id=pg_temp.inbox_id(21)),pg_temp.inbox_id(41),'merge preserves a customer profile already linked to the target');
select public.inbox_command(pg_temp.inbox_id(10),'unmerge',jsonb_build_object('thread_id',(select thread_id from public.inbox_identities where connection_id=pg_temp.inbox_id(20)),'identity_id',(select id from public.inbox_identities where connection_id=pg_temp.inbox_id(20))));
select ok((select t.last_inbound_at is not null from public.inbox_threads t join public.inbox_identities i on i.thread_id=t.id where i.connection_id=pg_temp.inbox_id(20)),'unmerge restores inbound time for unread tracking');
select is((select count(*)::integer from public.inbox_messages where direction='in'),2,'merge/unmerge preserves both channel messages');
reset role;
set local role bbn_inbox_worker;
select lives_ok($$select public.inbox_finish_send('bb140000-0000-4000-8000-000000000010','bb140000-0000-4000-8000-000000000001','bb140000-0000-4000-8000-000000000060','synthetic-receipt')$$,'delivery finalizes after identity moved to another thread');
reset role;
select is((select delivery from public.inbox_messages where request_id=pg_temp.inbox_id(60)),'sent','merge race does not strand the send claim');
select is(public.inbox_begin_refresh(pg_temp.inbox_id(20),(select revision from public.inbox_connections where id=pg_temp.inbox_id(20)),pg_temp.inbox_id(70)),true,'first refresh obtains a lease');
select is(public.inbox_begin_refresh(pg_temp.inbox_id(20),(select revision from public.inbox_connections where id=pg_temp.inbox_id(20)),pg_temp.inbox_id(71)),false,'second process cannot rotate a refresh token concurrently');
update public.inbox_connections set enabled=false,tested_revision=null,status='configured',revision=gen_random_uuid() where id=pg_temp.inbox_id(20);
select ok((select refresh_lease is null and refresh_until is null from public.inbox_connections where id=pg_temp.inbox_id(20)),'credential revision change clears a stale refresh lease');
select is(public.inbox_finish_refresh(pg_temp.inbox_id(20),current_setting('inbox_test.revision')::uuid,pg_temp.inbox_id(70),'synthetic',now()+interval '1 hour'),false,'late old-token refresh cannot overwrite new configuration');
select set_config('inbox_test.revision',(select revision::text from public.inbox_connections where id=pg_temp.inbox_id(20)),true);
set local role authenticated;
select public.begin_inbox_oauth(pg_temp.inbox_id(10),pg_temp.inbox_id(20),current_setting('inbox_test.revision')::uuid,repeat('1',64),'http://127.0.0.1:3100');
reset role;
select set_config('inbox_test.oauth',(select id::text from public.inbox_oauth_states where state_hash=repeat('1',64)),true);
set local role bbn_inbox_worker;
select is(public.consume_inbox_grant(repeat('1',64))->>'return_origin','http://127.0.0.1:3100','OAuth consumes the recorded return origin without browser cookies');
select throws_ok($$select public.consume_inbox_grant(repeat('1',64))$$,'42501','Authorization expired or already used','OAuth state is single use');
select lives_ok($$select public.finish_inbox_grant(current_setting('inbox_test.oauth')::uuid,'v1.'||repeat('q',40),now()+interval '1 hour')$$,'tested OAuth token can complete atomically');
select throws_ok($$select public.finish_inbox_grant(current_setting('inbox_test.oauth')::uuid,'v1.'||repeat('q',40),now()+interval '1 hour')$$,'42501','Authorization expired or already used','OAuth completion cannot replay');
reset role;
select ok((select enabled and revision=tested_revision and status='connected' from public.inbox_connections where id=pg_temp.inbox_id(20)),'only successful tested OAuth completion enables the revision');
select set_config('inbox_test.revision',(select revision::text from public.inbox_connections where id=pg_temp.inbox_id(20)),true);
set local role authenticated;
select public.begin_inbox_oauth(pg_temp.inbox_id(10),pg_temp.inbox_id(20),current_setting('inbox_test.revision')::uuid,repeat('2',64),'http://127.0.0.1:3100');
reset role;
update public.inbox_connections set enabled=false,tested_revision=null,status='configured',revision=gen_random_uuid() where id=pg_temp.inbox_id(20);
set local role bbn_inbox_worker;
select throws_ok($$select public.consume_inbox_grant(repeat('2',64))$$,'P0001','Connection changed; reload','saving new credentials revokes outstanding OAuth authorization');

reset role;
update public.inbox_connections set enabled=true,status='connected',tested_at=now(),tested_revision=revision where id=pg_temp.inbox_id(20);
select is(public.ingest_inbox_events(pg_temp.inbox_id(20),'line',repeat('8',64),'synthetic',jsonb_set(jsonb_set(pg_temp.inbox_event(),'{0,id}','"another-conversation-message"'),'{0,conversationId}','"another-conversation"')),1,'a new conversation from the same platform customer is retained');
select is((select count(distinct thread_id)::integer from public.inbox_identities where connection_id=pg_temp.inbox_id(20)),1,'new platform conversations keep one thread per customer');
insert into public.inbox_raw_events(org_id,connection_id,digest,ciphertext,received_at,expires_at) values(pg_temp.inbox_id(10),pg_temp.inbox_id(20),repeat('f',64),'expired-synthetic',now()-interval '8 days',now()-interval '1 day');
select is(public.purge_inbox_raw_events(),1,'maintenance purges expired events even without new messages on that connection');
select * from finish();
rollback;
