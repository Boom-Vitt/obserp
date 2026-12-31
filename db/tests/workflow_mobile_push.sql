-- Synthetic sessions only. Never emit a token in the test output.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.u(n integer) returns uuid language sql immutable as $$
  select ('b5250000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid $$;
create function pg_temp.org() returns uuid language sql immutable as $$ select pg_temp.u(900) $$;
create function pg_temp.sign_in(n integer,sid integer default null,level text default 'aal2') returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('role','authenticated','aal',level,
    'sub',pg_temp.u(n),'session_id',pg_temp.u(coalesce(sid,n+100)))::text,true) $$;
create function pg_temp.call(n integer,q text,sid integer default null,level text default 'aal2') returns jsonb language plpgsql as $$
declare answer jsonb;
begin
  perform pg_temp.sign_in(n,sid,level);
  set local role authenticated;
  execute 'select to_jsonb(('||q||'))' into answer;
  reset role;
  return answer;
exception when others then return to_jsonb(sqlstate);
end $$;
create function pg_temp.enable(n integer,pair text,env text default 'sandbox',sid integer default null) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.register_mobile_push(%L,repeat(%L,32),%L,%L)',pg_temp.org(),pair,'th',env),sid) $$;
create function pg_temp.status(n integer,sid integer default null) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.workflow_push_registered(%L,%L)',pg_temp.org(),'sandbox'),sid) $$;
create function pg_temp.disable(n integer,sid integer default null) returns jsonb language sql as $$
  select pg_temp.call(n,format('public.unregister_workflow_push(%L)',pg_temp.org()),sid) $$;
create function pg_temp.start_work(ref text) returns jsonb language sql as $$
  select pg_temp.call(2,format('public.start_case(%L,%L,%L,%L,%L,%L)',pg_temp.org(),'discharge',ref,'BKK','{"insured":false}',gen_random_uuid())) $$;
create function pg_temp.item(ref text) returns uuid language sql as $$
  select w.id from public.work_items w join public.workflow_cases c on w.case_id=c.id
    where c.org_id=pg_temp.org() and c.reference=ref and w.step_key='medicine' $$;
create function pg_temp.pending() returns text language sql as $$
  select coalesce(string_agg(right(d.user_id::text,1)||' '||q.event,',' order by d.user_id,q.event),'')
    from private.workflow_push_deliveries q join private.workflow_push_devices d on q.device_id=d.id $$;

update private.authentication_policy set totp_required=false where singleton;
insert into auth.users(id,email,email_confirmed_at)
  select pg_temp.u(n),'synthetic-push-'||n||'@example.invalid',now() from generate_series(1,6) n;
insert into auth.sessions(id,user_id,aal,not_after)
  select pg_temp.u(n+100),pg_temp.u(n),'aal2',now()+interval '1 hour' from generate_series(1,6) n;
insert into auth.sessions(id,user_id,aal,not_after) values
  (pg_temp.u(203),pg_temp.u(3),'aal2',now()+interval '1 hour'),(pg_temp.u(303),pg_temp.u(3),'aal1',now()+interval '1 hour');
insert into public.organizations(id,name,slug) values(pg_temp.org(),'Synthetic workflow push','workflow-push-525'),
  (pg_temp.u(901),'Synthetic elsewhere','workflow-push-other-525');
insert into public.org_sites(org_id,site_code,name) values(pg_temp.org(),'BKK','Synthetic A'),(pg_temp.org(),'HKT','Synthetic B');
insert into public.memberships(org_id,user_id,role) values(pg_temp.org(),pg_temp.u(1),'owner'),(pg_temp.org(),pg_temp.u(2),'admin'),
  (pg_temp.org(),pg_temp.u(3),'member'),(pg_temp.org(),pg_temp.u(4),'member'),(pg_temp.org(),pg_temp.u(5),'member'),
  (pg_temp.u(901),pg_temp.u(6),'owner');
insert into public.user_roles(org_id,user_id,role_key)
  select pg_temp.org(),pg_temp.u(n),'pharmacist' from generate_series(3,5) n;
delete from public.user_roles where org_id=pg_temp.org() and role_key='member';
select pg_temp.sign_in(1);
insert into public.staff_role_bindings(org_id,user_id,role_key,site_codes,requested_by)
  select pg_temp.org(),pg_temp.u(n),'pharmacist',case when n=3 then array['BKK','HKT'] when n=5 then array['HKT'] else array['BKK'] end,pg_temp.u(1)
  from generate_series(3,5) n;
select is(pg_temp.enable(3,'ab'),'"42501"'::jsonb,'inactive role does not grant enrollment');
select pg_temp.sign_in(2);
update public.staff_role_bindings set active=true,approved_by=pg_temp.u(2) where org_id=pg_temp.org();

select is_empty($$select tbl,r from unnest(array['private.workflow_push_devices','private.workflow_push_deliveries']) tbl,
  unnest(array['anon','authenticated','service_role','ai_action_worker']) r
  where has_table_privilege(r,tbl,'SELECT,INSERT,UPDATE,DELETE,TRUNCATE')$$,'no API or worker role reads tokens or writes queue rows directly');
select is_empty($$select f,r from unnest(array['public.claim_workflow_push(text)','public.finish_workflow_push(uuid,uuid,text)',
  'public.workflow_push_destination(uuid,uuid,text)']) f,unnest(array['anon','authenticated','service_role']) r
  where has_function_privilege(r,f,'execute')$$,'only the server worker may claim or resolve');
select ok(has_function_privilege('ai_action_worker','public.claim_workflow_push(text)','execute')
  and not has_function_privilege('ai_action_worker','public.claim_mobile_push()','execute'),'no broad queue grant');
select ok(not has_function_privilege('anon','public.register_mobile_push(uuid,text,text,text)','execute'),'no anonymous opt-in');
select is(pg_temp.enable(6,'ab'),'"42501"'::jsonb,'foreign organization denied');
select is(pg_temp.call(3,format('public.workflow_push_registered(%L,%L)',pg_temp.org(),'sandbox'),103,'aal1'),
  '"42501"'::jsonb,'AAL1 bearer denied even with AAL2 database row');
select is(pg_temp.enable(3,'ab','sandbox',303),'"42501"'::jsonb,'AAL1 session denied even with AAL2 claims');
select is(pg_temp.enable(3,'xy'),'"22023"'::jsonb,'reject invalid device');
select is(pg_temp.enable(3,'ab','unknown'),'"22023"'::jsonb,'reject invalid APNs environment');
select is(pg_temp.status(3),'false'::jsonb,'starts opted out');
select is(pg_temp.enable(3,'ab'),'true'::jsonb,'work-only pharmacist may opt in without notification edit');
select is(pg_temp.status(3),'true'::jsonb,'current session sees its opt-in');
select is(pg_temp.enable(4,'ab'),'"23505"'::jsonb,'no reassignment of another live account');
select is(pg_temp.status(3,203),'false'::jsonb,'other session has no opt-in');
select is(pg_temp.disable(3,203),'false'::jsonb,'other session cannot remove device');
select is(pg_temp.status(3),'true'::jsonb,'other session left original intact');
select is(pg_temp.enable(5,'ef'),'true'::jsonb,'second site enrolled');
select is((select count(*) from public.notification_preferences where org_id=pg_temp.org()),0::bigint,'no channel preferences rewritten');

-- A separate queue waiting for its own provider must stay exactly as it was.
select pg_temp.call(1,format('public.register_mobile_push(%L,repeat(%L,32),%L)',pg_temp.org(),'de','en'));
insert into private.mobile_push_deliveries(device_id,event,source_key)
  select id,'new_sign_in','synthetic' from private.mobile_push_devices where user_id=pg_temp.u(1);
do $$ declare draft uuid:=pg_temp.call(1,format('public.workflow_draft(%L,%L)',pg_temp.org(),'discharge'))->>'version_id'; begin
  perform pg_temp.call(1,format('public.test_workflow(%L,%L)',pg_temp.org(),draft));
  perform pg_temp.call(1,format('public.publish_workflow(%L,%L)',pg_temp.org(),draft));
end $$;
select is(pg_temp.pending(),'','no test-run pushes');
select pg_temp.start_work('WP-1');
select is(pg_temp.pending(),'3 work_queued','only the consenting user assigned at this site gets the new queue');
select is(pg_temp.enable(3,'ab'),'true'::jsonb,'repeated consent is idempotent');
select is(pg_temp.pending(),'3 work_queued','identical registration preserves delivery');
select is(pg_temp.enable(3,'bc','sandbox',203),'true'::jsonb,'a second phone can opt in independently');
select is(pg_temp.status(3),'true'::jsonb,'the first session retains its device');
select is(pg_temp.pending(),'3 work_queued','the second session preserves the first queue without replaying it');
select pg_temp.start_work('WP-MULTI');
select is((select count(*) from private.workflow_push_deliveries where work_item_id=pg_temp.item('WP-MULTI')),2::bigint,
  'each active phone receives its own new delivery');
select is(pg_temp.disable(3,203),'false'::jsonb,'turn off only the second phone');
select is((select count(*) from private.workflow_push_deliveries where work_item_id=pg_temp.item('WP-MULTI')),1::bigint,
  'only the second phone lost its pending delivery');
select pg_temp.call(3,format('public.take_work(%L,%L,0)',pg_temp.org(),pg_temp.item('WP-MULTI')));
select is(pg_temp.pending(),'3 work_queued','another item remains available on the first phone');
select is_empty($$select from public.claim_workflow_push('production')$$,'sandbox device never claimed in production');
create temp table job as select * from public.claim_workflow_push('sandbox');
select is((select count(*) from job),1::bigint,'one delivery leased');
select is_empty($$select from public.claim_workflow_push('sandbox')$$,'no duplicate lease');
select is_empty($$select from job j,public.workflow_push_destination(j.id,j.lease_token,'production')$$,'no token for another environment');
select is_empty($$select from job j,public.workflow_push_destination(j.id,gen_random_uuid(),'sandbox')$$,'no token without the lease');
select pg_temp.sign_in(2);
select is((select p.event||' '||p.language from job j,public.workflow_push_destination(j.id,j.lease_token,'sandbox') p),
  'work_queued th','live lease resolves only the workflow event and language');
select is(auth.uid(),pg_temp.u(2),'recipient identity did not escape the check');
select ok((select public.finish_workflow_push(id,lease_token,'retry') from job),'retry accepted');
select is_empty($$select from public.claim_workflow_push('sandbox')$$,'retry keeps the delay');
update private.workflow_push_deliveries set available_at=now()-interval '1 second';
create temp table retry as select * from public.claim_workflow_push('sandbox');
select ok(not (select public.finish_workflow_push(id,lease_token,'invalid_device') from job),'stale outcome cannot remove a device');
select is(pg_temp.enable(3,'ac'),'true'::jsonb,'rotation starts a new queue');
select is_empty($$select from retry j,public.workflow_push_destination(j.id,j.lease_token,'sandbox')$$,'rotation cancels the old lease');
select ok(not (select public.finish_workflow_push(id,lease_token,'invalid_device') from retry),'late rejection cannot remove rotated token');
select is(pg_temp.status(3),'true'::jsonb,'rotated device remains');

select pg_temp.start_work('WP-2');
select is(pg_temp.enable(4,'cd'),'true'::jsonb,'second holder opts in');
select is(pg_temp.pending(),'3 work_queued','no historical delivery after opt-in');
select is(pg_temp.call(3,format('public.take_work(%L,%L,0)',pg_temp.org(),pg_temp.item('WP-2')))->>'status','taken','real pharmacist takes the task');
select is(pg_temp.pending(),'','taking the work cancels the earlier notice');
select pg_temp.call(2,format('public.hand_over_work(%L,%L,%L,%L,%L)',pg_temp.org(),pg_temp.item('WP-2'),pg_temp.u(4),pg_temp.u(3),
  (select attempt from public.work_items where id=pg_temp.item('WP-2'))));
select is(pg_temp.pending(),'3 work_moved,4 work_queued','handover notifies only former and current holders');
create temp table handed as select * from public.claim_workflow_push('sandbox') union all select * from public.claim_workflow_push('sandbox');
select is((select string_agg(event,',' order by event) from handed j,public.workflow_push_destination(j.id,j.lease_token,'sandbox')),
  'work_moved,work_queued','both live handover alerts can dispatch');
select is(pg_temp.disable(3),'false'::jsonb,'opt-out removes the original holder');
select is(pg_temp.pending(),'4 work_queued','other holder survives');
select ok((select public.finish_workflow_push(j.id,j.lease_token,'delivered') from handed j join private.workflow_push_deliveries q using(id)),
  'delivery acknowledged');
select is(pg_temp.pending(),'','ack removes only its delivery');

-- Losing a grant between lease and resolution invalidates the credential lookup.
select pg_temp.start_work('WP-3');
create temp table revoked as select * from public.claim_workflow_push('sandbox');
select is((select count(*) from revoked),1::bigint,'access test has a real lease');
select pg_temp.sign_in(1);
delete from public.user_roles where org_id=pg_temp.org() and user_id=pg_temp.u(4) and role_key='pharmacist';
select is_empty($$select from revoked j,public.workflow_push_destination(j.id,j.lease_token,'sandbox')$$,'permission revocation stops a leased delivery');
select is(pg_temp.disable(4),'false'::jsonb,'self-removal still works after losing the module');
select is(pg_temp.enable(3,'fe'),'true'::jsonb,'new permission on the original phone');
select pg_temp.start_work('WP-4');
select is(pg_temp.pending(),'3 work_queued','fresh queue after explicit opt-in');
update auth.sessions set not_after=now() where id=pg_temp.u(103);
select is(pg_temp.pending(),'','native logout clears pending pushes');
select is(pg_temp.status(3),'"42501"'::jsonb,'expired session no longer has access');
select is(pg_temp.enable(3,'fe','sandbox',203),'true'::jsonb,'another live session can opt in after logout');
select pg_temp.start_work('WP-5');
update private.workflow_push_deliveries set attempts=5;
select is_empty($$select from public.claim_workflow_push('sandbox')$$,'exhausted queue yields no delivery');
select is(pg_temp.pending(),'','exhausted rows removed even when the queue is empty');
select pg_temp.start_work('WP-6');
create temp table invalid as select * from public.claim_workflow_push('sandbox');
select ok((select public.finish_workflow_push(id,lease_token,'invalid_device') from invalid),'APNs invalid-device retires the matching opt-in');
select is(pg_temp.status(3,203),'false'::jsonb,'retired device is gone');
select is(pg_temp.enable(3,'ef','sandbox',203),'"23505"'::jsonb,'other site token remains in use');
delete from auth.sessions where id=pg_temp.u(105);
select is(pg_temp.enable(3,'ef','sandbox',203),'true'::jsonb,'shared phone can opt in after previous session deletion');

-- Explicit choices beat the device default. Push and in-app are independent.
insert into public.notification_defaults(org_id,event,in_app,push) values(pg_temp.org(),'work_queued',false,false);
select pg_temp.start_work('WP-DEFAULT');
select is(pg_temp.pending(),'','workspace opt-out wins');
insert into public.notification_preferences(org_id,user_id,event,in_app,push)
  values(pg_temp.org(),pg_temp.u(3),'work_queued',false,true);
select pg_temp.start_work('WP-OPT');
select is(pg_temp.pending(),'3 work_queued','explicit member push overrides the workspace default');
select is_empty($$select from public.notifications where work_item_id=pg_temp.item('WP-OPT') and recipient_id=pg_temp.u(3)$$,
  'independent in-app opt-out remains effective');
create temp table opted as select * from public.claim_workflow_push('sandbox');
select is((select p.event from opted j,public.workflow_push_destination(j.id,j.lease_token,'sandbox') p),
  'work_queued','live delivery without an in-app row');
update public.notification_preferences set push=false where org_id=pg_temp.org() and user_id=pg_temp.u(3) and event='work_queued';
select is_empty($$select from opted j,public.workflow_push_destination(j.id,j.lease_token,'sandbox')$$,'member opt-out after lease is respected');
select ok((select public.finish_workflow_push(id,lease_token,'cancelled') from opted),'suppressed event is removed');
update public.notification_preferences set push=true where org_id=pg_temp.org() and user_id=pg_temp.u(3) and event='work_queued';
select pg_temp.start_work('WP-SITE');
create temp table switched as select * from public.claim_workflow_push('sandbox');
select is(pg_temp.call(3,format('public.select_operating_site(%L,%L)',pg_temp.org(),'HKT'),203),'"HKT"'::jsonb,
  'member may choose the other assigned site');
select is_empty($$select from switched j,public.workflow_push_destination(j.id,j.lease_token,'sandbox')$$,'switched site does not receive previous-site work');
select is(pg_temp.call(3,format('public.select_operating_site(%L,%L)',pg_temp.org(),'BKK'),203),'"BKK"'::jsonb,
  'member returns to the source site');
select is((select p.event from switched j,public.workflow_push_destination(j.id,j.lease_token,'sandbox') p),
  'work_queued','live site and role are checked on each lookup');
select is(pg_temp.call(3,format('public.take_work(%L,%L,0)',pg_temp.org(),pg_temp.item('WP-SITE')),203)->>'status',
  'taken','pharmacist takes the work before the provider is called');
select is_empty($$select from switched j,public.workflow_push_destination(j.id,j.lease_token,'sandbox')$$,'taken work cannot be sent');

-- The pharmacy has no site head. Only the consenting fallback supervisor
-- receives a late alert; cancellation instead goes to the person holding it.
select is(pg_temp.enable(1,'da'),'true'::jsonb,'owner keeps the older all-channel registration as well');
update public.work_items set due_at=now()-interval '1 minute' where id=pg_temp.item('WP-SITE');
select private.work_alert_late(now());
select is(pg_temp.pending(),'1 work_late','only the enrolled current supervisor hears about late work');
create temp table overdue as select * from public.claim_workflow_push('sandbox');
select is((select p.event from overdue j,public.workflow_push_destination(j.id,j.lease_token,'sandbox') p),
  'work_late','late notice resolves while the work is open');
select pg_temp.call(2,format('public.cancel_case(%L,%L,%L,%L)',pg_temp.org(),
  (select case_id from public.work_items where id=pg_temp.item('WP-SITE')),'wrong_number','none'));
select is(pg_temp.pending(),'3 work_cancelled','cancellation replaces stale late delivery and reaches just the holder');
select is_empty($$select from overdue j,public.workflow_push_destination(j.id,j.lease_token,'sandbox')$$,'old late lease was cancelled');
create temp table cancelled as select * from public.claim_workflow_push('sandbox');
select is((select p.event from cancelled j,public.workflow_push_destination(j.id,j.lease_token,'sandbox') p),
  'work_cancelled','holder is still eligible for the cancellation');
select pg_temp.call(3,format('public.confirm_cancelled_work(%L,%L)',pg_temp.org(),pg_temp.item('WP-SITE')),203);
select is(pg_temp.pending(),'','acknowledging cancellation clears the pending notification');
select private.notification_emit(pg_temp.org(),pg_temp.u(3),null,'work_assigned','Unrelated legacy activity','/work');
select is(pg_temp.pending(),'','ordinary activity assignment without a workflow item is not a workflow push');
select is((select count(*) from private.mobile_push_deliveries where source_key='synthetic' and attempts=0 and lease_token is null),
  1::bigint,'unrelated provider queue untouched throughout');
select * from finish();
rollback;
