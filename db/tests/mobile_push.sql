-- Run only on a disposable fully migrated database; every fixture rolls back.
begin;
create function pg_temp.push_check(ok boolean,label text) returns void language plpgsql as $$
begin if ok is distinct from true then raise exception 'FAILED: %',label; end if; end;
$$;
create function pg_temp.push_reject(statement text,expected_state text) returns void language plpgsql as $$
begin
  begin execute statement; exception when others then
    if sqlstate=expected_state then return; end if;
    raise exception 'Unexpected SQLSTATE %: %',sqlstate,sqlerrm;
  end;
  raise exception 'Expected denial';
end;
$$;
create function pg_temp.push_id(n integer) returns uuid language sql immutable as $$
  select ('a3450000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.push_actor(n integer) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('sub',pg_temp.push_id(n),'role','authenticated','aal','aal2','session_id',pg_temp.push_id(n+1000))::text,true);
$$;
insert into auth.users(id) values(pg_temp.push_id(1)),(pg_temp.push_id(2)),(pg_temp.push_id(3));
insert into auth.sessions(id,user_id,created_at,updated_at) values
  (pg_temp.push_id(1001),pg_temp.push_id(1),now(),now()),
  (pg_temp.push_id(1002),pg_temp.push_id(2),now(),now()),
  (pg_temp.push_id(1003),pg_temp.push_id(3),now(),now());
insert into public.organizations(id,name,slug) values
  (pg_temp.push_id(10),'Synthetic push workspace','synthetic-push-workspace'),
  (pg_temp.push_id(20),'Synthetic other workspace','synthetic-other-push-workspace');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.push_id(10),pg_temp.push_id(1),'owner'),
  (pg_temp.push_id(10),pg_temp.push_id(2),'member'),
  (pg_temp.push_id(20),pg_temp.push_id(3),'owner');

select pg_temp.push_check(not has_table_privilege('authenticated','private.mobile_push_devices','SELECT,INSERT,UPDATE,DELETE'),'device credentials are RPC-only');
select pg_temp.push_check(not has_function_privilege('authenticated','public.claim_mobile_push()','EXECUTE'),'members cannot claim delivery');
select pg_temp.push_check(not has_function_privilege('anon','public.register_mobile_push(uuid,text,text)','EXECUTE'),'anonymous cannot enroll');
select pg_temp.push_check(not has_function_privilege('service_role','private.notify_mobile_result(uuid,uuid,text,text,text)','EXECUTE'),'the worker cannot forge events');
select pg_temp.push_check((select relrowsecurity and relforcerowsecurity from pg_class where oid='private.mobile_push_devices'::regclass),'device RLS is forced');

set local role authenticated;
select pg_temp.push_actor(1);
select public.register_mobile_push(pg_temp.push_id(10),repeat('ab',32),'th');
select pg_temp.push_reject($$select public.register_mobile_push(pg_temp.push_id(20),repeat('cd',32),'en')$$,'42501');
select pg_temp.push_reject($$select public.register_mobile_push(pg_temp.push_id(10),'invalid','en')$$,'23514');
select pg_temp.push_reject($$select public.register_mobile_push(pg_temp.push_id(10),repeat('ab',32),'unknown')$$,'23514');
select public.upsert_agent_profile(pg_temp.push_id(10),pg_temp.push_id(2),'draft',array['propose_agent_output'],'Synthetic instructions',0);
select pg_temp.push_reject($$select public.upsert_agent_profile(pg_temp.push_id(10),pg_temp.push_id(2),'draft',array['propose_agent_output'],repeat('x',4001),0)$$,'22023');
insert into public.notification_preferences(org_id,user_id,event,push) values(pg_temp.push_id(10),pg_temp.push_id(1),'approval_requested',true);
select pg_temp.push_actor(2);
select pg_temp.push_reject($$select public.register_mobile_push(pg_temp.push_id(10),repeat('ab',32),'en')$$,'23505');
select public.register_mobile_push(pg_temp.push_id(10),repeat('cd',32),'en');
insert into public.notification_preferences(org_id,user_id,event,in_app,push) values
  (pg_temp.push_id(10),pg_temp.push_id(2),'agent_completed',false,true),
  (pg_temp.push_id(10),pg_temp.push_id(2),'ocr_completed',true,true),
  (pg_temp.push_id(10),pg_temp.push_id(2),'approval_requested',true,true);
select pg_temp.push_reject($$select public.propose_agent_approval(pg_temp.push_id(10),'draft','propose_agent_output',repeat('x',201),'{}',0,null)$$,'22023');
select public.propose_agent_approval(pg_temp.push_id(10),'draft','propose_agent_output','Synthetic private approval title','{"private":"Synthetic private proposal"}',0,null);
insert into public.agent_conversations(id,org_id,user_id,title) values(pg_temp.push_id(100),pg_temp.push_id(10),pg_temp.push_id(2),'Synthetic private conversation');
update public.agent_conversations set revision=1,messages='[{"role":"assistant","content":"Synthetic private response"}]' where id=pg_temp.push_id(100);
insert into public.agent_ocr_results(org_id,user_id,result) values(pg_temp.push_id(10),pg_temp.push_id(2),'{"text":"Synthetic private OCR"}');
reset role;
select pg_temp.push_check((select count(*)=3 from private.mobile_push_deliveries),'one authorized reviewer and two owner results queued');
set local role authenticated;
select public.register_mobile_push(pg_temp.push_id(10),repeat('cd',32),'en');
reset role;
select pg_temp.push_check((select count(*)=3 from private.mobile_push_deliveries),'identical enrollment retry preserves pending delivery');
select pg_temp.push_check((select count(*)=0 from public.notifications where recipient_id=pg_temp.push_id(2) and event='agent_completed'),'push works with in-app disabled');
select pg_temp.push_check((select count(*)=1 from public.notifications where event='approval_requested' and recipient_id=pg_temp.push_id(1)),'approval goes to staff reviewer');
select pg_temp.push_check((select count(*)=0 from public.notifications where event='approval_requested' and recipient_id=pg_temp.push_id(2)),'requester is not notified as staff');
select pg_temp.push_check((select bool_and(message='Open obserp to review the update.') from public.notifications where event in ('approval_requested','agent_completed','ocr_completed')),'no source text copied into notifications');

set local role authenticated;
select pg_temp.push_actor(1);
select public.decide_agent_approval(pg_temp.push_id(10),(select id from public.agent_approvals where org_id=pg_temp.push_id(10)),'approved','Synthetic review note');
select pg_temp.push_actor(3);
select pg_temp.push_reject($$select public.register_mobile_push(pg_temp.push_id(10),repeat('ef',32),'en')$$,'42501');
reset role;
-- Remove live eligibility after enqueue. Only the owner's agent result survives.
update public.notification_preferences set push=false where org_id=pg_temp.push_id(10) and user_id=pg_temp.push_id(2) and event='ocr_completed';
update public.memberships set role='member' where org_id=pg_temp.push_id(10) and user_id=pg_temp.push_id(1);
set local role service_role;
create temp table claimed as select * from public.claim_mobile_push();
select pg_temp.push_check((select count(*)=1 from claimed),'opt-out and reviewer removal checked again at dispatch');
select pg_temp.push_check((select event='agent_completed' from claimed),'only eligible event remains');
select pg_temp.push_check((select count(*)=0 from public.claim_mobile_push()),'unexpired leases cannot be claimed twice');
select pg_temp.push_check(not public.finish_mobile_push((select id from claimed),gen_random_uuid(),'delivered'),'wrong lease cannot acknowledge');
select pg_temp.push_check(public.finish_mobile_push((select id from claimed),(select lease_token from claimed),'retry'),'current lease records retry');
reset role;
update private.mobile_push_deliveries set available_at=now()-interval '1 second',attempts=4;
set local role service_role;
create temp table retried as select * from public.claim_mobile_push();
select pg_temp.push_check((select count(*)=0 from public.claim_mobile_push()),'overlapping worker cannot reclaim or delete the active fifth lease');
select pg_temp.push_check((select id=(select id from claimed) and lease_token<>(select lease_token from claimed) from retried),'retry uses same delivery and fresh lease');
select pg_temp.push_check(not public.finish_mobile_push((select id from claimed),(select lease_token from claimed),'delivered'),'stale acknowledgement cannot delete retry');
select pg_temp.push_check(public.finish_mobile_push((select id from retried),(select lease_token from retried),'delivered'),'delivery finishes with current lease');
reset role;
select pg_temp.push_check((select count(*)=0 from private.mobile_push_deliveries),'acknowledgement and eligibility cleanup clear queue');

-- Permission revocation, enrollment rotation and removal all discard pending work.
select private.notify_mobile_result(pg_temp.push_id(10),pg_temp.push_id(2),'agent_completed','permission-fixture','/assistant');
delete from public.user_roles where org_id=pg_temp.push_id(10) and user_id=pg_temp.push_id(2);
set local role authenticated;
select pg_temp.push_actor(2);
select pg_temp.push_reject($$select public.register_mobile_push(pg_temp.push_id(10),repeat('ef',32),'th')$$,'42501');
reset role;
set local role service_role;
select pg_temp.push_check((select count(*)=0 from public.claim_mobile_push()),'module permissions are checked at dispatch');
reset role;
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.push_id(10),pg_temp.push_id(2),'member');
select private.notify_mobile_result(pg_temp.push_id(10),pg_temp.push_id(2),'agent_completed','rotate-fixture','/assistant');
set local role authenticated;
select pg_temp.push_actor(2);
select public.register_mobile_push(pg_temp.push_id(10),repeat('ef',32),'th');
reset role;
select pg_temp.push_check((select count(*)=0 from private.mobile_push_deliveries),'rotation does not replay old deliveries');
select private.notify_mobile_result(pg_temp.push_id(10),pg_temp.push_id(2),'agent_completed','unregister-fixture','/assistant');
set local role authenticated;
select public.unregister_mobile_push(pg_temp.push_id(10));
reset role;
select pg_temp.push_check((select count(*)=0 from private.mobile_push_deliveries),'unregister cascades pending deliveries');
select pg_temp.push_check((select count(*)=0 from private.mobile_push_devices where user_id=pg_temp.push_id(2)),'unregister removes only caller registration');
select pg_temp.push_check((select count(*)=1 from private.mobile_push_devices where user_id=pg_temp.push_id(1)),'other registration survives');
set local role authenticated;
select public.register_mobile_push(pg_temp.push_id(10),repeat('ef',32),'th');
reset role;
select private.notify_mobile_result(pg_temp.push_id(10),pg_temp.push_id(2),'agent_completed','invalid-device-fixture','/assistant');
set local role service_role;
create temp table invalid_device as select * from public.claim_mobile_push();
select pg_temp.push_check(public.finish_mobile_push((select id from invalid_device),(select lease_token from invalid_device),'invalid_device'),'invalid provider credential is retired');
reset role;
select pg_temp.push_check((select count(*)=0 from private.mobile_push_devices where user_id=pg_temp.push_id(2)),'retired credential and pending deliveries removed');
set local role authenticated;
select public.register_mobile_push(pg_temp.push_id(10),repeat('ef',32),'th');
reset role;
select private.notify_mobile_result(pg_temp.push_id(10),pg_temp.push_id(2),'agent_completed','membership-fixture','/assistant');
delete from public.memberships where org_id=pg_temp.push_id(10) and user_id=pg_temp.push_id(2);
select pg_temp.push_check((select count(*)=0 from private.mobile_push_devices where user_id=pg_temp.push_id(2)),'membership removal deletes registration');
select pg_temp.push_check((select count(*)=0 from private.mobile_push_deliveries),'membership removal cascades pending work');

insert into public.memberships(org_id,user_id,role) values(pg_temp.push_id(10),pg_temp.push_id(2),'member');
set local role authenticated;
select pg_temp.push_actor(2);
select pg_temp.push_check(not public.mobile_push_registered(pg_temp.push_id(10)),'new session starts opted out');
select pg_temp.push_check(not public.refresh_mobile_push(pg_temp.push_id(10),repeat('ef',32),'en'),'refresh cannot enroll without explicit consent');
select public.register_mobile_push(pg_temp.push_id(10),repeat('ef',32),'th');
select pg_temp.push_check(public.mobile_push_registered(pg_temp.push_id(10)),'current session sees its enrollment');
select pg_temp.push_reject($$select public.mobile_push_registered(pg_temp.push_id(20))$$,'42501');
reset role;
insert into auth.sessions(id,user_id,created_at,updated_at) values(pg_temp.push_id(2002),pg_temp.push_id(2),now(),now());
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.push_id(2),'session_id',pg_temp.push_id(2002),'aal','aal2','role','authenticated')::text,true);
select pg_temp.push_check(not public.mobile_push_registered(pg_temp.push_id(10)),'another session does not inherit enrollment');
select public.clear_session_mobile_push();
select pg_temp.push_check(not public.refresh_mobile_push(pg_temp.push_id(10),repeat('cd',32),'en'),'another session cannot refresh an enrollment');
select pg_temp.push_actor(2);
select pg_temp.push_check(public.mobile_push_registered(pg_temp.push_id(10)),'another session cannot remove enrollment');
select pg_temp.push_check(public.refresh_mobile_push(pg_temp.push_id(10),repeat('cd',32),'en'),'current session rotates credential');
reset role;
select private.notify_mobile_result(pg_temp.push_id(10),pg_temp.push_id(2),'agent_completed','lifecycle-fixture','/assistant');
delete from public.user_roles where org_id=pg_temp.push_id(10) and user_id=pg_temp.push_id(2);
set local role authenticated;
select pg_temp.push_reject($$select public.mobile_push_registered(pg_temp.push_id(10))$$,'42501');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.push_id(2),'session_id',pg_temp.push_id(1002),'aal','aal1','role','authenticated')::text,true);
select public.clear_session_mobile_push();
reset role;
select pg_temp.push_check((select count(*)=0 from private.mobile_push_devices where user_id=pg_temp.push_id(2)),'self-removal works without module permissions or step-up');
select pg_temp.push_check((select count(*)=0 from private.mobile_push_deliveries),'self-removal cascades pending work');
set local role authenticated;
select pg_temp.push_actor(1);
select pg_temp.push_check(public.mobile_push_registered(pg_temp.push_id(10)),'other user registration survives self-removal');
reset role;
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.push_id(10),pg_temp.push_id(2),'member');
set local role authenticated;
select pg_temp.push_actor(2);
select pg_temp.push_check(not public.refresh_mobile_push(pg_temp.push_id(10),repeat('cd',32),'en'),'delayed refresh cannot recreate removed registration');
select public.register_mobile_push(pg_temp.push_id(10),repeat('cd',32),'en');
reset role;
insert into public.memberships(org_id,user_id,role) values(pg_temp.push_id(20),pg_temp.push_id(2),'member');
set local role authenticated;
select public.set_mobile_push_workspace(pg_temp.push_id(20));
select pg_temp.push_reject($$select public.register_mobile_push(pg_temp.push_id(10),repeat('cd',32),'en')$$,'42501');
select pg_temp.push_check(not public.refresh_mobile_push(pg_temp.push_id(10),repeat('cd',32),'en'),'old workspace refresh cannot restore registration');
select public.register_mobile_push(pg_temp.push_id(20),repeat('cd',32),'en');
select pg_temp.push_check(public.mobile_push_registered(pg_temp.push_id(20)),'explicit enrollment works in the activated workspace');
select public.set_mobile_push_workspace(null);
select pg_temp.push_reject($$select public.register_mobile_push(pg_temp.push_id(20),repeat('cd',32),'en')$$,'42501');
select public.set_mobile_push_workspace(pg_temp.push_id(10));
select public.register_mobile_push(pg_temp.push_id(10),repeat('cd',32),'en');
reset role;
select private.notify_mobile_result(pg_temp.push_id(10),pg_temp.push_id(2),'agent_completed','expiry-fixture','/assistant');
update auth.sessions set not_after=now()-interval '1 second' where id=pg_temp.push_id(1002);
set local role authenticated;
select pg_temp.push_reject($$select public.register_mobile_push(pg_temp.push_id(10),repeat('cd',32),'en')$$,'42501');
reset role;
set local role service_role;
select pg_temp.push_check((select count(*)=0 from public.claim_mobile_push()),'expired sessions cannot receive push');
reset role;
select pg_temp.push_check((select count(*)=0 from private.mobile_push_devices where user_id=pg_temp.push_id(2)),'expired enrollment is retired');
update auth.sessions set not_after=null where id=pg_temp.push_id(1002);
set local role authenticated;
select public.register_mobile_push(pg_temp.push_id(10),repeat('cd',32),'en');
reset role;
select private.notify_mobile_result(pg_temp.push_id(10),pg_temp.push_id(2),'agent_completed','revocation-fixture','/assistant');
delete from auth.sessions where id=pg_temp.push_id(1002);
select pg_temp.push_check((select count(*)=0 from private.mobile_push_devices where user_id=pg_temp.push_id(2)),'session revocation cascades enrollment');
select pg_temp.push_check((select count(*)=0 from private.mobile_push_deliveries),'session revocation cascades queued delivery');
rollback;
