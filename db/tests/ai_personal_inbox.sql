begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.g(n int) returns uuid language sql immutable as $$
 select ('c3582900-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.login(n int) returns void language sql as $$
 select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.g(n))::text,true)
$$;
insert into auth.users(id) select pg_temp.g(n) from generate_series(1,4) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
 select gen_random_uuid(),pg_temp.g(n),'totp','verified',now(),now() from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values(pg_temp.g(10),'Inbox','inbox-10'),(pg_temp.g(11),'Other','inbox-11');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.g(10),pg_temp.g(1),'owner'),(pg_temp.g(10),pg_temp.g(2),'member'),
 (pg_temp.g(10),pg_temp.g(3),'member'),(pg_temp.g(11),pg_temp.g(4),'owner');
insert into public.ai_bots(id,org_id,name,visibility) values
 (pg_temp.g(21),pg_temp.g(10),'Shared','org'),(pg_temp.g(22),pg_temp.g(10),'Assigned','roles'),(pg_temp.g(23),pg_temp.g(11),'Foreign','org');
select pg_temp.login(1);
insert into public.org_custom_roles(id,org_id,slug,name_th,name_en,category,assigned_bot_ids)
 values(pg_temp.g(30),pg_temp.g(10),'staff','สมาชิก','Staff','bot_only',jsonb_build_array(pg_temp.g(22)));
insert into public.org_user_custom_roles(org_id,user_id,custom_role_id) values(pg_temp.g(10),pg_temp.g(2),pg_temp.g(30));
insert into public.notifications(id,org_id,recipient_id,event,message,link) values
 (pg_temp.g(40),pg_temp.g(10),pg_temp.g(2),'agent_completed','Reminder','/reminders'),
 (pg_temp.g(41),pg_temp.g(10),pg_temp.g(3),'agent_completed','Private','/reminders'),
 (pg_temp.g(42),pg_temp.g(10),pg_temp.g(2),'work_assigned','Restricted','/work');
insert into public.activities(org_id,type,body,owner,due_date) values
 (pg_temp.g(10),'note','My work',pg_temp.g(1),current_date),
 (pg_temp.g(10),'note','Other work',pg_temp.g(3),current_date);
select is(private.next_ai_routine_at('weekdays','2026-12-11 09:00+07','2026-12-19 10:00+07'),
 '2026-12-21 09:00+07'::timestamptz,'skip downtime and weekends, retain Bangkok time');
select is(private.next_ai_routine_at('weekly','2026-12-11 09:00+07','2026-12-25 09:00+07'),
 '2027-01-01 09:00+07'::timestamptz,'advance to next weekly slot across year boundary');
select pg_temp.login(1);
set local role authenticated;
select is((select array_agg(x->>'title') from jsonb_array_elements(public.ai_inbox(pg_temp.g(10),false)) x where x->>'kind'='work'),array['My work'],'assigned activities only');
select is(public.ai_inbox(pg_temp.g(10),true),'[]'::jsonb,'assistant-only surface hides work');
select pg_temp.login(2);
select throws_ok($$select * from private.ai_routines$$,'42501',null,'no direct table access');
select throws_ok($$select * from public.due_ai_routines()$$,'42501',null,'no member polling');
select throws_ok($$select public.deliver_ai_routine(pg_temp.g(50),pg_temp.g(10),pg_temp.g(2),1,false,0)$$,'42501',null,'no member delivery');
select throws_ok($$select public.ai_inbox(pg_temp.g(11),false)$$,'42501',null,'foreign inbox denied');
select is(jsonb_array_length(public.ai_inbox(pg_temp.g(10),false)),1,'bot-only sees only personal assistant notification');
select is(public.ai_inbox(pg_temp.g(10),false)->0->>'id',pg_temp.g(40)::text,'uses notification ID');
select throws_ok($$select public.read_ai_inbox(pg_temp.g(10),pg_temp.g(41),false)$$,'42501',null,'recipient only');
select throws_ok($$select public.read_ai_inbox(pg_temp.g(10),pg_temp.g(42),false)$$,'42501',null,'restricted notification cannot be acknowledged');
select throws_ok($$select public.read_all_ai_inbox(pg_temp.g(11),now(),false)$$,'42501',null,'another organisation''s inbox is not marked');
select public.read_all_ai_inbox(pg_temp.g(10),now()-interval '1 second',false);
select ok(not public.ai_inbox(pg_temp.g(10),false)->0 ? 'read_at','mark all leaves what arrived after the screen was drawn');
select public.read_all_ai_inbox(pg_temp.g(10),now(),false);
select ok(public.ai_inbox(pg_temp.g(10),false)->0 ? 'read_at','mark all reads the caller''s own notices');
reset role;
select is((select array_agg(id::text) from public.notifications where org_id=pg_temp.g(10) and read_at is not null),array[pg_temp.g(40)::text],'and nobody else''s, nor what this person may not open');
update public.notifications set read_at=null where id=pg_temp.g(40);
set local role authenticated;
select public.read_ai_inbox(pg_temp.g(10),pg_temp.g(40),false);
select ok(public.ai_inbox(pg_temp.g(10),false)->0 ? 'read_at','read state persists');
select throws_ok($$select public.save_ai_routine(pg_temp.g(10),pg_temp.g(50),pg_temp.g(21),'X','due','once',now()+interval '1 hour')$$,'42501',null,'implicit org visibility refused for bot-only');
select throws_ok($$select public.save_ai_routine(pg_temp.g(10),pg_temp.g(50),pg_temp.g(23),'X','due','once',now()+interval '1 hour')$$,'42501',null,'foreign bot denied');
select throws_ok($$select public.save_ai_routine(pg_temp.g(10),pg_temp.g(50),pg_temp.g(22),'X','send','once',now()+interval '1 hour')$$,'22023',null,'fixed read-only workflows');
select throws_ok($$select public.save_ai_routine(pg_temp.g(10),pg_temp.g(50),pg_temp.g(22),'X','due','once',now()-interval '1 hour')$$,'22023',null,'past deadline denied');
select public.save_ai_routine(pg_temp.g(10),pg_temp.g(50),pg_temp.g(22),'Daily','briefing','daily',now()+interval '1 hour') from generate_series(1,2);
select is(jsonb_array_length(public.my_ai_routines(pg_temp.g(10))),1,'save retry creates one schedule');
select throws_ok($$select public.save_ai_routine(pg_temp.g(10),pg_temp.g(50),pg_temp.g(22),'Changed','briefing','daily',now()+interval '1 hour')$$,'23505',null,'conflicting id refused');
create function pg_temp.rev(n int) returns uuid language sql stable as $$
 select (x->>'revision')::uuid from jsonb_array_elements(public.my_ai_routines(pg_temp.g(10))) x where x->>'id'=pg_temp.g(n)::text
$$;
create function pg_temp.edit(n int, v uuid, title text default 'Updated') returns void language sql as $$
 select public.save_ai_routine(pg_temp.g(10),pg_temp.g(n),pg_temp.g(22),title,'briefing','daily',now()+interval '2 hours',v)
$$;
select throws_ok($$select pg_temp.edit(50,pg_temp.rev(50),'secret')$$,'22023',null,'credential guard also covers edits');
select is(public.my_ai_routines(pg_temp.g(10))->0->>'title','Daily','failed edit leaves original intact');
select set_config('test.rev',pg_temp.rev(50)::text,true);
select pg_temp.edit(50,current_setting('test.rev')::uuid);
select throws_ok($$select pg_temp.edit(50,current_setting('test.rev')::uuid,'Old')$$,'23505',null,'stale edit rejected');
select ok((public.my_ai_routines(pg_temp.g(10))->0->>'next_run_at')::timestamptz=now()+interval '2 hours' and
 public.my_ai_routines(pg_temp.g(10))->0->>'title'='Updated','edit moves original schedule');
select set_config('test.rev',pg_temp.rev(50)::text,true);
select public.set_ai_routine_state(pg_temp.g(10),pg_temp.g(50),false);
select throws_ok($$select pg_temp.edit(50,current_setting('test.rev')::uuid)$$,'23505',null,'pause invalidates open edit');
select pg_temp.edit(50,pg_temp.rev(50));
select is(public.my_ai_routines(pg_temp.g(10))->0->>'enabled','false','edit does not resume');
select set_config('test.rev',pg_temp.rev(50)::text,true);
select pg_temp.login(3);
select throws_ok($$select pg_temp.edit(50,current_setting('test.rev')::uuid)$$,'42501',null,'owner required even with revision');
select is(public.my_ai_routines(pg_temp.g(10)),'[]'::jsonb,'another user has no visibility');
select throws_ok($$select public.set_ai_routine_state(pg_temp.g(10),pg_temp.g(50),true)$$,'42501',null,'cannot change another user schedule');
reset role;
update private.ai_routines set next_run_at=now()-interval '4 days' where id=pg_temp.g(50);
select ok(has_function_privilege('ai_action_worker','public.deliver_ai_routine(uuid,uuid,uuid,int,boolean,int)','execute'),'worker delivers');
select is_empty($$select * from public.due_ai_routines()$$,'paused schedule not due');
reset role;
select pg_temp.login(2);
set local role authenticated;
select public.set_ai_routine_state(pg_temp.g(10),pg_temp.g(50),true);
select ok((public.my_ai_routines(pg_temp.g(10))->0->>'next_run_at')::timestamptz>now(),'resume skips paused slots');
select public.save_ai_routine(pg_temp.g(10),pg_temp.g(51),pg_temp.g(22),'Once','approvals','once',now()+interval '1 hour');
select public.save_ai_routine(pg_temp.g(10),pg_temp.g(52),pg_temp.g(22),'Due','due','daily',now()+interval '1 hour');
select set_config('test.rev',pg_temp.rev(50)::text,true);
select public.cancel_ai_routine(pg_temp.g(10),pg_temp.g(52));
select throws_ok($$select pg_temp.edit(52,pg_temp.g(5))$$,'42501',null,'cancelled routine cannot be edited');
select public.save_reminder(pg_temp.g(10),pg_temp.g(53),'My reminder',now()+interval '1 hour');
select ok(exists(select from jsonb_array_elements(public.ai_inbox(pg_temp.g(10),false)) x where x->>'kind'='reminder' and x ? 'due_at'),'pending reminder in inbox');
reset role;
select is(private.module_for_table('report_schedules',to_jsonb(r)),'reports','personal reminder does not change report visibility')
 from public.report_schedules r where id=pg_temp.g(53);
select is(private.write_module_for_table('report_schedules',to_jsonb(r)),'assistant','only own one-shot reminder writes use assistant')
 from public.report_schedules r where id=pg_temp.g(53);
select is(private.write_module_for_table('report_schedules',to_jsonb(r)||patch),'reports','other schedule writes still require reports')
 from public.report_schedules r cross join (values
  (jsonb_build_object('recipient_ids',jsonb_build_array(pg_temp.g(2),pg_temp.g(3)))),
  (jsonb_build_object('created_by',pg_temp.g(3))),
  ('{"cadence":"daily"}'::jsonb),('{"report_kind":"sales"}'::jsonb)
 ) changes(patch) where id=pg_temp.g(53);
update private.ai_routines set next_run_at=now()-interval '4 days';
select is((select count(*) from public.due_ai_routines()),2::bigint,'one recurring and one once due, cancelled excluded');
select is_empty($$select * from public.due_ai_routines()$$,'a second poll skips claimed slots');
update private.ai_routines set retry_at=now()-interval '1 second' where enabled;
select is((select count(*) from public.due_ai_routines()),2::bigint,'unacknowledged slots retry after the deadline');
select is(public.deliver_ai_routine(pg_temp.g(50),pg_temp.g(10),pg_temp.g(2),null,false,0),false,'missing approval count must not consume a briefing');
select is(public.deliver_ai_routine(pg_temp.g(50),pg_temp.g(10),pg_temp.g(3),99,false,7),false,'must match owner');
select ok(public.deliver_ai_routine(pg_temp.g(50),pg_temp.g(10),pg_temp.g(2),99,false,7),'one catch-up after sleep');
select is(public.deliver_ai_routine(pg_temp.g(50),pg_temp.g(10),pg_temp.g(2),99,false,7),false,'duplicate delivery is a no-op');
select ok(public.deliver_ai_routine(pg_temp.g(51),pg_temp.g(10),pg_temp.g(2),99,false,7),'once delivered');
select is_empty($$select * from public.due_ai_routines()$$,'advanced, no backlog');
reset role;
set local role authenticated;
select is((select count(*) from jsonb_array_elements(public.ai_inbox(pg_temp.g(10),false)) x
 where x->>'kind'='routine' and x->>'bot_id'=pg_temp.g(22)::text and x->>'title' like '%7%' and x->>'title' not like '%99%' and x ? 'due_at' and x ? 'link'),2::bigint,'bot-only snapshots include reminder count only, bot, deadline and link');
select throws_ok($$select public.set_ai_routine_state(pg_temp.g(10),pg_temp.g(51),true)$$,'22023',null,'completed once cannot resume');
select throws_ok($$select pg_temp.edit(51,pg_temp.rev(51))$$,'22023',null,'completed once cannot be edited');
select throws_ok($$select pg_temp.edit(50,current_setting('test.rev')::uuid)$$,'23505',null,'delivery invalidates open edit');
select public.save_ai_routine(pg_temp.g(10),pg_temp.g(54),pg_temp.g(22),'Due','due','once',now()+interval '1 hour');
reset role;
insert into public.notifications(id,org_id,recipient_id,event,message,link) values
 (pg_temp.g(43),pg_temp.g(10),pg_temp.g(2),'agent_completed','Unread','/reminders');
update private.ai_routines set next_run_at=now()-interval '1 hour' where id=pg_temp.g(54);
select ok(public.deliver_ai_routine(pg_temp.g(54),pg_temp.g(10),pg_temp.g(2),99,false,7),'due summary delivered');
set local role authenticated;
select ok(exists(select from jsonb_array_elements(public.ai_inbox(pg_temp.g(10),false)) x where x->>'routine_id'=pg_temp.g(54)::text
 and x->>'title'='Due · เตือนใน 24 ชม. 1 · แจ้งเตือนที่ยังไม่อ่าน 1'),'due counts only own pending and unread reminders');
select ok(public.cancel_reminder(pg_temp.g(10),pg_temp.g(53)),'member can cancel their reminder');
select is_empty($$select from jsonb_array_elements(public.ai_inbox(pg_temp.g(10),false)) x where x->>'kind'='reminder'$$,'cancelled reminder disappears');
reset role;
insert into public.notification_preferences(org_id,user_id,event,in_app,email,push) values(pg_temp.g(10),pg_temp.g(2),'agent_completed',false,false,false);
update private.ai_routines set next_run_at=now()-interval '1 hour' where id=pg_temp.g(50);
select is(public.deliver_ai_routine(pg_temp.g(50),pg_temp.g(10),pg_temp.g(2),99,false,7),false,'in-app opt-out suppresses delivery');
select is_empty($$select * from public.due_ai_routines()$$,'skip opted-out occurrence without retry');
delete from public.notification_preferences where user_id=pg_temp.g(2);
update private.ai_routines set next_run_at=now()-interval '1 hour' where id=pg_temp.g(50);
select pg_temp.login(1);
update public.org_custom_roles set assigned_bot_ids='[]' where id=pg_temp.g(30);
select pg_temp.login(2);
set local role authenticated;
select is(public.my_ai_routines(pg_temp.g(10)),'[]'::jsonb,'revoked schedules hidden');
select throws_ok($$select pg_temp.edit(50,current_setting('test.rev')::uuid)$$,'42501',null,'revoked grant cannot edit');
select is_empty($$select from public.notifications where ai_routine_id is not null$$,'revoked digests hidden across notification surfaces');
reset role;
select is(public.deliver_ai_routine(pg_temp.g(50),pg_temp.g(10),pg_temp.g(2),99,false,7),false,'revocation checked before delivery');
reset role;
select is((select count(*) from public.notifications where ai_routine_id is not null),3::bigint,'only three durable deliveries');
select * from finish();
rollback;
