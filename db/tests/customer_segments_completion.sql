begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.seg_id(n int) returns uuid language sql immutable as $$
  select ('c3240000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.as_user(n int) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('sub',pg_temp.seg_id(n),'role','authenticated','aal','aal1')::text,true);
$$;
create function pg_temp.segment() returns uuid language sql as $$
  select id from public.customer_segments where org_id=pg_temp.seg_id(10) and name='Synthetic everyone';
$$;
create function pg_temp.campaign() returns uuid language sql as $$select current_setting('test.campaign')::uuid;$$;
create function pg_temp.delivery() returns uuid language sql as $$select current_setting('test.delivery')::uuid;$$;

insert into auth.users(id) select pg_temp.seg_id(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.seg_id(10),'Synthetic segment workspace','synthetic-segments-complete'),
  (pg_temp.seg_id(11),'Synthetic other workspace','synthetic-segments-complete-other');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.seg_id(10),pg_temp.seg_id(1),'owner'),(pg_temp.seg_id(10),pg_temp.seg_id(2),'member'),
  (pg_temp.seg_id(10),pg_temp.seg_id(3),'member'),(pg_temp.seg_id(11),pg_temp.seg_id(4),'owner');
update public.user_roles set role_key='sales' where org_id=pg_temp.seg_id(10) and user_id=pg_temp.seg_id(2);
update public.user_roles set role_key='warehouse' where org_id=pg_temp.seg_id(10) and user_id=pg_temp.seg_id(3);
insert into public.clients(id,org_id,name) values
  (pg_temp.seg_id(20),pg_temp.seg_id(10),'Synthetic customer'),(pg_temp.seg_id(21),pg_temp.seg_id(11),'Synthetic other customer');
insert into public.contacts(id,org_id,client_id,name,email)
  select pg_temp.seg_id(n),pg_temp.seg_id(10),pg_temp.seg_id(20),'Synthetic contact '||lpad(n::text,4,'0'),
    'synthetic-'||n||chr(64)||'example.invalid' from generate_series(100,705) n;
insert into public.contacts(id,org_id,client_id,name) values
  (pg_temp.seg_id(800),pg_temp.seg_id(11),pg_temp.seg_id(21),'Synthetic foreign contact');
insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref)
  select pg_temp.seg_id(10),pg_temp.seg_id(n),'marketing',true,false,'synthetic-notice-r1' from generate_series(100,700) n;
insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref) values
  (pg_temp.seg_id(10),pg_temp.seg_id(702),'marketing',false,false,'synthetic-withdrawn'),
  (pg_temp.seg_id(10),pg_temp.seg_id(703),'service_updates',true,false,'synthetic-notice-r1'),
  (pg_temp.seg_id(11),pg_temp.seg_id(704),'marketing',true,false,'synthetic-notice-r1');
update public.contacts set anonymised_at=now() where id=pg_temp.seg_id(705);

select ok(not has_table_privilege('authenticated','public.customer_broadcasts','select,insert,update,delete'),'campaign storage is command-only');
select ok(not has_table_privilege('authenticated','public.customer_broadcast_deliveries','select,insert,update,delete'),'delivery storage is command-only');
select ok(not has_function_privilege('authenticated','public.unsubscribe_marketing_public(uuid,uuid)','execute'),'a member cannot forge a public withdrawal');
select ok(not has_function_privilege('anon','public.unsubscribe_marketing_public(uuid,uuid)','execute'),'anonymous database callers cannot withdraw without the verified server');
select ok(not has_function_privilege('anon','public.claim_customer_broadcast(uuid,uuid)','execute'),'anonymous callers cannot claim recipients');
select ok(not has_function_privilege('authenticated','private.customer_segment_contacts(uuid,jsonb)','execute'),'raw matcher remains private');
select ok(has_function_privilege('service_role','private.valid_customer_contact_tags(text[])','execute'),'service-role contact writes can evaluate the pure tag constraint');

set local role authenticated;
select pg_temp.as_user(2);
select public.create_customer_segment(pg_temp.seg_id(10),'Synthetic everyone','{}');
select is(public.customer_segment_preview(pg_temp.seg_id(10),'{}')->>'matched','605','anonymised contacts are excluded from segment matches');
select is(public.customer_segment_preview(pg_temp.seg_id(10),'{}')->>'consented','601','only current same-purpose same-workspace grants are counted');
select is(jsonb_array_length(public.customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment(),0,100)->'contacts'),100,'first page has 100 entries');
select is(jsonb_array_length(public.customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment(),500,100)->'contacts'),100,'paging continues beyond the old 500-contact cap');
select is(jsonb_array_length(public.customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment(),600,100)->'contacts'),1,'last page has exactly the remaining recipient');
select is(jsonb_array_length(public.customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment(),700,100)->'contacts'),0,'page beyond the end is empty');
select isnt(public.customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment(),0,100)->'contacts'->0->>'id',
  public.customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment(),100,100)->'contacts'->0->>'id','stable pages do not repeat their first recipient');
select throws_ok($$select public.customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment(),-1,100)$$,'22023',null,'negative offsets are rejected');
select throws_ok($$select public.customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment(),0,501)$$,'22023',null,'oversized pages are rejected');
select is(jsonb_array_length(public.export_customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment())),601,'export contains the full consent-filtered list');

select lives_ok($$select public.set_customer_contact_tags(pg_temp.seg_id(10),pg_temp.seg_id(100),array[' Direct ','direct'])$$,'direct tags can be set without any inbox conversation');
select is((select tags from public.contacts where id=pg_temp.seg_id(100)),array['direct'],'direct tags are normalised');
select is(public.customer_segment_preview(pg_temp.seg_id(10),'{"tags":["direct"]}')->>'matched','1','direct contact tags feed the existing matcher');
select is(public.customer_segments_overview(pg_temp.seg_id(10))->'tags','["direct"]'::jsonb,'builder offers direct tags');
select throws_ok($$select public.set_customer_contact_tags(pg_temp.seg_id(10),pg_temp.seg_id(800),array['direct'])$$,'P0002',null,'foreign contact tags cannot be changed');
select throws_ok($$select public.set_customer_contact_tags(pg_temp.seg_id(10),pg_temp.seg_id(100),array[' '])$$,'22023',null,'blank tags fail validation');
select throws_ok($$select public.set_customer_contact_tags(pg_temp.seg_id(10),pg_temp.seg_id(705),array['direct'])$$,'P0002',null,'erased contacts cannot be tagged');
select lives_ok($$select public.update_customer_segment(pg_temp.seg_id(10),pg_temp.segment(),'Synthetic edited','{"tags":["direct"]}')$$,'saved criteria can be edited');
select is(public.customer_segments_overview(pg_temp.seg_id(10))->'segments'->0->>'matched','1','edit changes saved segment counts');
select public.update_customer_segment(pg_temp.seg_id(10),(public.customer_segments_overview(pg_temp.seg_id(10))->'segments'->0->>'id')::uuid,'Synthetic everyone','{}');

select throws_ok($$select public.record_customer_marketing_consent(pg_temp.seg_id(10),pg_temp.seg_id(701),true,false,'synthetic-notice')$$,'42501',null,'ordinary clients staff cannot grant consent');
select pg_temp.as_user(1);
select is(public.export_person(pg_temp.seg_id(10),'contact',pg_temp.seg_id(100))->'contacts'->0->'tags','["direct"]'::jsonb,'personal data export includes direct tags');
select throws_ok($$select public.record_customer_marketing_consent(pg_temp.seg_id(10),pg_temp.seg_id(800),true,false,'synthetic-notice')$$,'P0002',null,'consent capture rejects a foreign subject');
select throws_ok($$select public.record_customer_marketing_consent(pg_temp.seg_id(10),pg_temp.seg_id(705),true,false,'synthetic-notice')$$,'P0002',null,'consent cannot be granted to erased contacts');
select throws_ok($$select public.record_customer_marketing_consent(pg_temp.seg_id(10),pg_temp.seg_id(701),true,false,' ')$$,'22023',null,'consent needs an evidence reference');
select lives_ok($$select public.record_customer_marketing_consent(pg_temp.seg_id(10),pg_temp.seg_id(701),true,true,'synthetic-notice-r2')$$,'owner captures consent through the existing privacy command');
select is(public.customer_segment_preview(pg_temp.seg_id(10),'{}')->>'consented','602','captured grant changes contactable count');
select public.record_customer_marketing_consent(pg_temp.seg_id(10),pg_temp.seg_id(701),false,false,'synthetic-withdrawal');
select pg_temp.as_user(2);

select throws_ok($$select public.create_customer_broadcast(pg_temp.seg_id(10),pg_temp.segment(),' ','Synthetic body','en')$$,'22023',null,'broadcast subject cannot be blank');
select throws_ok($$select public.create_customer_broadcast(pg_temp.seg_id(10),pg_temp.segment(),'Synthetic news','Synthetic body','xx')$$,'22023',null,'broadcast language is constrained');
select set_config('test.campaign',public.create_customer_broadcast(pg_temp.seg_id(10),pg_temp.segment(),'Synthetic news','Synthetic body','en')::text,true);
select is(public.customer_broadcast_status(pg_temp.seg_id(10),pg_temp.campaign())->>'pending','601','draft queues only consented recipients');
select is(public.customer_broadcast_status(pg_temp.seg_id(10),pg_temp.campaign())->>'sent','0','creation sends no messages');
select is(jsonb_array_length(public.customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment())->'broadcasts'),1,'draft survives page reload');
select set_config('test.claim',public.claim_customer_broadcast(pg_temp.seg_id(10),pg_temp.campaign())::text,true);
select set_config('test.delivery',(current_setting('test.claim')::jsonb->>'deliveryId'),true);
select ok(current_setting('test.delivery') is not null,'claim returns a delivery');
select is(public.claim_customer_broadcast(pg_temp.seg_id(10),pg_temp.campaign()),null::jsonb,'rate limit prevents an immediate second claim');
select is(public.customer_broadcast_status(pg_temp.seg_id(10),pg_temp.campaign())->>'sending','1','claim is durable and cannot be automatically reclaimed');
select ok(public.prepare_customer_broadcast(pg_temp.seg_id(10),pg_temp.delivery(),'{"subject":"Synthetic news","html":"<p>Synthetic body</p>"}') is not null,'eligible message is prepared once');
select is(public.prepare_customer_broadcast(pg_temp.seg_id(10),pg_temp.delivery(),'{"subject":"Synthetic news","html":"<p>Synthetic body</p>"}'),null::jsonb,'another worker cannot prepare the same claim');
select lives_ok($$select public.finish_customer_broadcast(pg_temp.seg_id(10),pg_temp.delivery(),true)$$,'successful transport result can be recorded');
select is(public.customer_broadcast_status(pg_temp.seg_id(10),pg_temp.campaign())->>'sent','1','successful delivery is counted');
select throws_ok($$select public.finish_customer_broadcast(pg_temp.seg_id(10),pg_temp.delivery(),true)$$,'P0002',null,'completed deliveries cannot be completed again');

reset role;
select is((select count(*) from public.audit_log where org_id=pg_temp.seg_id(10) and entity='customer_segment' and action='exported'),1::bigint,'export writes an access audit entry');
select is((select recipient_email from public.customer_broadcast_deliveries where id=pg_temp.delivery()),null::text,'completed deliveries retain no email snapshot');
update public.customer_broadcasts set last_claim_at=null where id=pg_temp.campaign();
set local role authenticated;
select pg_temp.as_user(2);
select set_config('test.claim',public.claim_customer_broadcast(pg_temp.seg_id(10),pg_temp.campaign())::text,true);
select set_config('test.delivery',(current_setting('test.claim')::jsonb->>'deliveryId'),true);
select public.unsubscribe_marketing_contact(pg_temp.seg_id(10),(current_setting('test.claim')::jsonb->>'contactId')::uuid);
select is(public.prepare_customer_broadcast(pg_temp.seg_id(10),pg_temp.delivery(),'{"subject":"Synthetic news","html":"<p>Synthetic body</p>"}'),null::jsonb,'withdrawal between claim and preparation suppresses the send');
select is(public.customer_broadcast_status(pg_temp.seg_id(10),pg_temp.campaign())->>'skipped','1','suppressed delivery is counted');

reset role;
update public.customer_broadcasts set last_claim_at=null where id=pg_temp.campaign();
set local role authenticated;
select pg_temp.as_user(2);
select set_config('test.claim',public.claim_customer_broadcast(pg_temp.seg_id(10),pg_temp.campaign())::text,true);
select set_config('test.delivery',(current_setting('test.claim')::jsonb->>'deliveryId'),true);
reset role;
update public.contacts set email='synthetic-changed'||chr(64)||'example.invalid' where id=(current_setting('test.claim')::jsonb->>'contactId')::uuid;
set local role authenticated;
select pg_temp.as_user(2);
select is(public.prepare_customer_broadcast(pg_temp.seg_id(10),pg_temp.delivery(),'{"subject":"Synthetic news","html":"<p>Synthetic body</p>"}'),null::jsonb,'a changed email is not sent a stale personalised message');

select pg_temp.as_user(1);
select throws_ok($$select public.claim_customer_broadcast(pg_temp.seg_id(10),pg_temp.campaign())$$,'P0002',null,'only the author can dispatch a draft');
select pg_temp.as_user(3);
select throws_ok($$select public.customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment())$$,'42501',null,'module denial applies to list reads');
select throws_ok($$select public.export_customer_broadcast_list(pg_temp.seg_id(10),pg_temp.segment())$$,'42501',null,'module denial applies to exports');
select throws_ok($$select public.update_customer_segment(pg_temp.seg_id(10),pg_temp.segment(),'Denied','{}')$$,'42501',null,'module denial applies to edits');
select throws_ok($$select public.set_customer_contact_tags(pg_temp.seg_id(10),pg_temp.seg_id(100),'{}')$$,'42501',null,'module denial applies to tags');
select throws_ok($$select public.create_customer_broadcast(pg_temp.seg_id(10),pg_temp.segment(),'Denied','Synthetic body','en')$$,'42501',null,'module denial applies to draft creation');
select throws_ok($$select public.claim_customer_broadcast(pg_temp.seg_id(10),pg_temp.campaign())$$,'42501',null,'module denial applies to dispatch');
select throws_ok($$select public.prepare_customer_broadcast(pg_temp.seg_id(10),pg_temp.delivery(),'{}')$$,'42501',null,'module denial applies to send preparation');
select throws_ok($$select public.finish_customer_broadcast(pg_temp.seg_id(10),pg_temp.delivery(),false)$$,'42501',null,'module denial applies to completion');
select pg_temp.as_user(4);
select throws_ok($$select public.create_customer_broadcast(pg_temp.seg_id(10),pg_temp.seg_id(99),'Denied','Synthetic body','en')$$,'42501',null,'foreign workspace cannot create broadcasts');

reset role;
insert into public.contacts(id,org_id,client_id,name) values(pg_temp.seg_id(801),pg_temp.seg_id(10),pg_temp.seg_id(20),'Synthetic public withdrawal');
insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref)
  values(pg_temp.seg_id(10),pg_temp.seg_id(801),'marketing',true,false,'synthetic-public-notice');
set local role service_role;
select ok(public.unsubscribe_marketing_public(pg_temp.seg_id(10),pg_temp.seg_id(801)),'verified public endpoint can withdraw');
select ok(public.unsubscribe_marketing_public(pg_temp.seg_id(10),pg_temp.seg_id(801)),'public withdrawal is idempotent');
select ok(not public.unsubscribe_marketing_public(pg_temp.seg_id(10),pg_temp.seg_id(800)),'public withdrawal does not cross workspaces');
reset role;
select is((select granted from public.privacy_consents where org_id=pg_temp.seg_id(10) and subject_id=pg_temp.seg_id(801) and purpose='marketing'),false,'public endpoint only withdraws consent');
select is((select count(*) from public.audit_log where org_id=pg_temp.seg_id(10) and meta->>'source'='public_marketing_unsubscribe'),1::bigint,'public withdrawal is audited once');
update public.contacts set anonymised_at=now() where id=pg_temp.seg_id(101);
select is((select tags from public.contacts where id=pg_temp.seg_id(101)),'{}'::text[],'erasure removes contact tags');
select is((select count(*) from public.customer_broadcast_deliveries where contact_id=pg_temp.seg_id(101) and (status in ('pending','sending') or recipient_email is not null)),0::bigint,'erasure removes pending contact delivery references');

select * from finish();
rollback;
