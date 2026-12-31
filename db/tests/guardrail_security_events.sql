begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.gr_id(n integer) returns uuid language sql immutable as $$
  select ('a3520000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id) values (pg_temp.gr_id(1)),(pg_temp.gr_id(2)),(pg_temp.gr_id(3));
insert into public.organizations(id,name,slug) values
  (pg_temp.gr_id(10),'Synthetic guardrail workspace','synthetic-guardrail-a'),
  (pg_temp.gr_id(20),'Synthetic other workspace','synthetic-guardrail-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.gr_id(10),pg_temp.gr_id(1),'owner'),
  (pg_temp.gr_id(10),pg_temp.gr_id(2),'member'),
  (pg_temp.gr_id(20),pg_temp.gr_id(3),'owner');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.gr_id(2),'role','authenticated','aal','aal2')::text,true);
set local role authenticated;
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary)
  values(pg_temp.gr_id(10),pg_temp.gr_id(2),'guardrail','tool_deny','Forged server decision')$$,
  '42501',null,'a member cannot forge a guardrail decision for themselves');
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary)
  values(pg_temp.gr_id(10),pg_temp.gr_id(2),'guardrail','tool_confirmed','Forged human confirmation')$$,
  '42501',null,'a member cannot forge a human confirmation');
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary)
  values(pg_temp.gr_id(20),pg_temp.gr_id(2),'guardrail','tool_deny','Wrong workspace')$$,
  '42501',null,'a member cannot log a decision in another workspace');
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary)
  values(pg_temp.gr_id(10),pg_temp.gr_id(1),'guardrail','tool_deny','Forged actor')$$,
  '42501',null,'a member cannot forge a decision actor');
reset role;
set local role service_role;
insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
  values(pg_temp.gr_id(10),pg_temp.gr_id(2),'guardrail','tool_deny','Synthetic denial',
    '{"tool":"list_invoices","risk":"read","reason":"missing_module","args":{"synthetic":"PRIVATE-SOURCE-TEXT"},"path":"PRIVATE-SOURCE-TEXT"}');
reset role;
select is((select count(*) from public.security_events where source='guardrail' and org_id=pg_temp.gr_id(10)),1::bigint,'one decision produces one security event');
select is((select actor_id from public.security_events where source='guardrail' and org_id=pg_temp.gr_id(10)),pg_temp.gr_id(2),'the trusted server decision keeps the verified actor');
select is((select outcome from public.security_events where source='guardrail' and org_id=pg_temp.gr_id(10)),'denied','a denied tool has a denied outcome');
select is((select meta from public.security_events where source='guardrail' and org_id=pg_temp.gr_id(10)),
  '{"tool":"list_invoices","risk":"read","reason":"missing_module"}'::jsonb,'only decision metadata reaches the security trail');
insert into public.audit_log(org_id,actor_id,entity,action,summary) values
  (pg_temp.gr_id(10),pg_temp.gr_id(2),'guardrail','tool_confirm','Synthetic proposal'),
  (pg_temp.gr_id(10),pg_temp.gr_id(2),'guardrail','tool_confirmed','Synthetic confirmation'),
  (pg_temp.gr_id(10),pg_temp.gr_id(2),'guardrail','tool_flag','Synthetic source flag'),
  (pg_temp.gr_id(10),pg_temp.gr_id(2),'guardrail','rate_limited','Synthetic limit'),
  (pg_temp.gr_id(10),pg_temp.gr_id(2),'deal','updated','Ordinary audit entry');
select is((select count(*) from public.security_events where source='guardrail' and org_id=pg_temp.gr_id(10)),5::bigint,'each supported guardrail action reaches the trail and ordinary rows do not');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.gr_id(1),'role','authenticated','aal','aal2')::text,true);
set local role authenticated;
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary)
  values(pg_temp.gr_id(10),pg_temp.gr_id(1),'guardrail','tool_confirmed','Forged owner confirmation')$$,
  '42501',null,'an owner session cannot forge a human confirmation either');
select is((select count(*) from public.security_events where source='guardrail' and org_id=pg_temp.gr_id(10)),5::bigint,'an owner reads their workspace decisions');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.gr_id(3),'role','authenticated','aal','aal2')::text,true);
select is((select count(*) from public.security_events where source='guardrail' and org_id=pg_temp.gr_id(10)),0::bigint,'another workspace owner cannot read decisions');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.gr_id(2),'role','authenticated','aal','aal2')::text,true);
select is((select count(*) from public.security_events where source='guardrail' and org_id=pg_temp.gr_id(10)),0::bigint,'a member cannot read the security trail');
reset role;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.gr_id(2),'role','authenticated','aal','aal2')::text,true);
set local role authenticated;
insert into public.agent_conversations(id,org_id,user_id,title)
  values(pg_temp.gr_id(30),pg_temp.gr_id(10),pg_temp.gr_id(2),'Synthetic confirmation');
insert into public.agent_memory_proposals(id,org_id,user_id,conversation_id,content) values
  (pg_temp.gr_id(40),pg_temp.gr_id(10),pg_temp.gr_id(2),pg_temp.gr_id(30),'Synthetic preference'),
  (pg_temp.gr_id(41),pg_temp.gr_id(10),pg_temp.gr_id(2),pg_temp.gr_id(30),'Synthetic unsaved preference');
select is(public.confirm_agent_memory(pg_temp.gr_id(10),pg_temp.gr_id(40)),pg_temp.gr_id(40),'a person confirms their proposed memory');
select is(public.confirm_agent_memory(pg_temp.gr_id(10),pg_temp.gr_id(40)),pg_temp.gr_id(40),'confirmation replay returns the same memory');
reset role;
select is((select count(*) from public.audit_log where entity='guardrail' and entity_id=pg_temp.gr_id(40) and action='tool_confirmed'),1::bigint,'confirmation and replay append exactly one audit row');
select is((select count(*) from public.security_events where source='guardrail' and org_id=pg_temp.gr_id(10) and event='tool_confirmed'),2::bigint,'confirmation reaches the security trail once, in addition to the earlier synthetic row');
select is((select count(*) from public.agent_memories where id=pg_temp.gr_id(40)),1::bigint,'a confirmed memory exists once');

create function pg_temp.fail_confirmation_event() returns trigger language plpgsql as $$
begin
  if new.source='guardrail' and new.event='tool_confirmed' then
    raise exception 'Synthetic security trail outage';
  end if;
  return new;
end;
$$;
create trigger synthetic_guardrail_outage before insert on public.security_events
  for each row execute function pg_temp.fail_confirmation_event();
set local role authenticated;
select throws_ok($$select public.confirm_agent_memory(pg_temp.gr_id(10),pg_temp.gr_id(41))$$,
  'P0001','Synthetic security trail outage','a security trail failure prevents confirmation');
reset role;
select is((select count(*) from public.agent_memories where id=pg_temp.gr_id(41)),0::bigint,'failed logging rolls back the materialized memory');
select is((select confirmed_at from public.agent_memory_proposals where id=pg_temp.gr_id(41)),null::timestamptz,'failed logging leaves the proposal unconfirmed');
select is((select count(*) from public.audit_log where entity='guardrail' and entity_id=pg_temp.gr_id(41)),0::bigint,'failed security logging also rolls back the audit row');
drop trigger synthetic_guardrail_outage on public.security_events;
set local role authenticated;
select is(public.confirm_agent_memory(pg_temp.gr_id(10),pg_temp.gr_id(41)),pg_temp.gr_id(41),'confirmation can be retried after logging recovers');
reset role;
select is((select count(*) from public.audit_log where entity='guardrail' and entity_id=pg_temp.gr_id(41)),1::bigint,'the recovered confirmation records one audit row');
select * from finish();
rollback;
