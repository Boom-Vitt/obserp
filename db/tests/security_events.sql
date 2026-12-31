-- Security event audit trail (issue #243). Synthetic accounts only.
-- Requires the real sign-in service tables (auth.sessions, auth.mfa_factors).
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.se_id(n int) returns uuid language sql immutable as $$
  select ('5ec00000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.se_as(n int) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('sub',pg_temp.se_id(n),'role','authenticated','aal','aal1')::text,true);
$$;
create function pg_temp.se_count(p_category text, p_action text) returns bigint language sql as $$
  select count(*) from public.security_events where source=p_category and event=p_action;
$$;

insert into auth.users(id,email) values
  (pg_temp.se_id(1),'owner.a@example.test'),(pg_temp.se_id(2),'admin.a@example.test'),
  (pg_temp.se_id(3),'member.a@example.test'),(pg_temp.se_id(4),'owner.b@example.test'),
  (pg_temp.se_id(5),'joiner.a@example.test');
insert into public.organizations(id,name,slug) values
  (pg_temp.se_id(10),'Example Security A','example-security-a'),
  (pg_temp.se_id(11),'Example Security B','example-security-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.se_id(10),pg_temp.se_id(1),'owner'),(pg_temp.se_id(10),pg_temp.se_id(2),'admin'),
  (pg_temp.se_id(10),pg_temp.se_id(3),'member'),(pg_temp.se_id(11),pg_temp.se_id(4),'owner');

-- ── Schema contract ─────────────────────────────────────────────────────────
select has_table('public','security_events','generic security event table exists');
select col_is_null('public','security_events','org_id','account and host events need no workspace');
select is((select relrowsecurity and relforcerowsecurity from pg_catalog.pg_class where oid='public.security_events'::regclass),true,'row level security is enabled and forced');
select is((select count(*) from pg_catalog.pg_constraint c where c.conrelid='public.security_events'::regclass and c.contype='f'
  and not exists(select 1 from pg_catalog.pg_index i where i.indrelid=c.conrelid and i.indkey[0]=c.conkey[1])),0::bigint,'every foreign key has a leading index');
select is((select count(*) from pg_catalog.pg_attribute a left join public.privacy_classification r on r.table_name='security_events' and r.column_name=a.attname
  where a.attrelid='public.security_events'::regclass and a.attnum>0 and not a.attisdropped and r.table_name is null),0::bigint,'every column is classified');
select ok(not has_table_privilege('authenticated','public.security_events','INSERT'),'authenticated cannot insert directly');
select ok(not has_table_privilege('authenticated','public.security_events','UPDATE'),'authenticated has no update privilege');
select ok(not has_table_privilege('authenticated','public.security_events','DELETE'),'authenticated has no delete privilege');
select ok(not has_table_privilege('anon','public.security_events','SELECT'),'anonymous cannot read');
select ok(not has_table_privilege('service_role','public.security_events','UPDATE'),'service role has no update privilege');
select ok(not has_function_privilege('authenticated','public.record_login_event(text,text,text,text,text)','execute'),'sign-in events are not a user capability');
select ok(not has_function_privilege('authenticated','public.sync_operator_allowlist(uuid[])','execute'),'operator sync is not a user capability');
select ok(not has_function_privilege('authenticated','public.purge_security_events(integer)','execute'),'retention purge is not a user capability');
select ok(not has_function_privilege('service_role','public.purge_security_events(integer)','execute'),'service role cannot purge');
select ok(not has_function_privilege('anon','public.record_security_event(uuid,text,text,text,text,text,jsonb,text,text)','execute'),'anonymous cannot record');

-- ── Membership and role events ──────────────────────────────────────────────
select is((select count(*) from public.security_events where event='member_added' and org_id in (pg_temp.se_id(10),pg_temp.se_id(11))),4::bigint,'each new membership records exactly one event');
insert into public.memberships(org_id,user_id,role) values (pg_temp.se_id(10),pg_temp.se_id(5),'member');
select is((select count(*) from public.security_events where event='member_added' and org_id in (pg_temp.se_id(10),pg_temp.se_id(11))),5::bigint,'adding a member records exactly one event');
delete from public.memberships where org_id=pg_temp.se_id(10) and user_id=pg_temp.se_id(5);
select is(pg_temp.se_count('role','member_removed'),1::bigint,'removing a member records exactly one event');

set local role authenticated;
select pg_temp.se_as(1);
select lives_ok($$select public.set_member_roles(pg_temp.se_id(10),pg_temp.se_id(3),array['member','accountant'])$$,'an owner changes roles');
reset role;
select is(pg_temp.se_count('role','roles_changed'),1::bigint,'a role change records exactly one event');
select is((select actor_id from public.security_events where event='roles_changed'),pg_temp.se_id(1),'the role change names its actor');
select is((select target_id from public.security_events where event='roles_changed'),pg_temp.se_id(3)::text,'the role change names the affected account');
select is((select meta->>'previous_base_role' from public.security_events where event='roles_changed'),'member','the previous base role is kept');
set local role authenticated;
select pg_temp.se_as(3);
select throws_ok($$select public.set_member_roles(pg_temp.se_id(10),pg_temp.se_id(3),array['admin'])$$,'P0001',null,'a member cannot change roles');
reset role;
select is(pg_temp.se_count('role','roles_changed'),1::bigint,'a refused role change records nothing');

-- ── Sign-in and two-step verification events ────────────────────────────────
insert into auth.sessions(id,user_id,aal,ip,user_agent,created_at,updated_at)
  values (pg_temp.se_id(60),pg_temp.se_id(3),'aal1','203.0.113.77','Example Browser 1.0',now(),now());
select is(pg_temp.se_count('auth','sign_in'),1::bigint,'a new session records exactly one sign-in');
select is((select ip from public.security_events where event='sign_in'),'203.0.113.0/24','only the network prefix of the address is stored');
update auth.sessions set updated_at=now() where id=pg_temp.se_id(60);
select is(pg_temp.se_count('mfa','step_up'),0::bigint,'a session refresh is not a step-up');
update auth.sessions set aal='aal2' where id=pg_temp.se_id(60);
update auth.sessions set updated_at=now() where id=pg_temp.se_id(60);
select is(pg_temp.se_count('mfa','step_up'),1::bigint,'a step-up records exactly one event');

insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at,secret)
  values (pg_temp.se_id(70),pg_temp.se_id(3),'totp','unverified',now(),now(),'FAKE-TOTP-SECRET-0001');
select is(pg_temp.se_count('mfa','factor_enrolled'),0::bigint,'an unverified factor is not an enrollment');
update auth.mfa_factors set status='verified',updated_at=now() where id=pg_temp.se_id(70);
update auth.mfa_factors set updated_at=now() where id=pg_temp.se_id(70);
select is(pg_temp.se_count('mfa','factor_enrolled'),1::bigint,'verifying a factor records exactly one enrollment');
delete from auth.mfa_factors where id=pg_temp.se_id(70);
select is(pg_temp.se_count('mfa','factor_removed'),1::bigint,'removing a factor records exactly one event');
select is((select count(*) from public.security_events where meta::text like '%FAKE-TOTP-SECRET-0001%'),0::bigint,'the factor secret is never stored');

-- ── Failed sign-in and lockout ──────────────────────────────────────────────
select public.record_login_event('sign_in_failed','email:Member.A@example.test','account','198.51.100.9','Example Browser 1.0');
select is(pg_temp.se_count('auth','sign_in_failed'),1::bigint,'a failed sign-in records exactly one event');
select is((select target_id from public.security_events where event='sign_in_failed'),pg_temp.se_id(3)::text,'a known account is linked');
select is((select outcome from public.security_events where event='sign_in_failed'),'failure','a failed sign-in is a failure');
select public.record_login_event('lockout','email:nobody@example.test','account','2001:db8:1:2:3:4:5:6',null);
select is(pg_temp.se_count('auth','lockout'),1::bigint,'a lockout records exactly one event');
select is((select ip from public.security_events where event='lockout'),'2001:db8:1::/48','an IPv6 address keeps its /48 prefix');
select is((select count(*) from public.security_events where event='lockout' and (target_id is not null or meta::text like '%nobody@example.test%')),0::bigint,'an unknown identifier is not stored');
select throws_ok($$select public.record_login_event('sign_in','email:owner.a@example.test')$$,'22023',null,'only failure and lockout are accepted');

-- ── Machine-operator allowlist ──────────────────────────────────────────────
select is(public.sync_operator_allowlist(array[pg_temp.se_id(1)]),1,'adding an operator records one event');
select is(public.sync_operator_allowlist(array[pg_temp.se_id(1)]),0,'an unchanged allowlist records nothing');
select is(pg_temp.se_count('operator','operator_granted'),1::bigint,'exactly one grant event exists');
select is(public.sync_operator_allowlist(array[pg_temp.se_id(4)]),2,'replacing the operator records one revoke and one grant');
select is(pg_temp.se_count('operator','operator_revoked'),1::bigint,'exactly one revoke event exists');
select is(public.sync_operator_allowlist('{}'),1,'turning the allowlist off revokes the remaining operator');

-- ── Host events recorded by an owner or admin session ───────────────────────
set local role authenticated;
select pg_temp.se_as(1);
select lives_ok($$select public.record_security_event(pg_temp.se_id(10),'backup','export','success','database',null,
  '{"bytes":1024,"access_token":"FAKE-TOKEN-0001","nested":{"password":"FAKE-PASSWORD-0001"},"note":"Bearer FAKE-BEARER-0001"}'::jsonb,'203.0.113.200','Example Browser 1.0')$$,'an owner records a backup export');
select lives_ok($$select public.record_security_event(pg_temp.se_id(10),'backup','restore','failure')$$,'an owner records a restore');
select throws_ok($$select public.record_security_event(pg_temp.se_id(10),'auth','sign_in')$$,'22023',null,'a session cannot forge a sign-in event');
select throws_ok($$select public.record_security_event(pg_temp.se_id(10),'role','roles_changed')$$,'22023',null,'a session cannot forge a role event');
select throws_ok($$select public.record_security_event(pg_temp.se_id(11),'backup','export')$$,'42501',null,'another workspace is refused');
select pg_temp.se_as(3);
select throws_ok($$select public.record_security_event(pg_temp.se_id(10),'backup','export')$$,'42501',null,'a member cannot record host events');
reset role;
select is(pg_temp.se_count('backup','export'),1::bigint,'a backup export records exactly one event');
select is(pg_temp.se_count('backup','restore'),1::bigint,'a restore records exactly one event');
select is((select actor_id from public.security_events where source='backup' and event='export'),pg_temp.se_id(1),'the actor is the caller, not a parameter');
select is((select count(*) from public.security_events where meta::text ~ 'FAKE-(TOKEN|PASSWORD|BEARER)-0001'),0::bigint,'no fake token, password or bearer value is stored');
select is((select meta->>'bytes' from public.security_events where source='backup' and event='export'),'1024','ordinary metadata is kept');

-- ── Append-only for every API role ──────────────────────────────────────────
set local role authenticated;
select pg_temp.se_as(1);
select throws_ok($$update public.security_events set outcome='success'$$,'42501',null,'an owner cannot update events');
select throws_ok($$delete from public.security_events$$,'42501',null,'an owner cannot delete events');
select throws_ok($$insert into public.security_events(source,event) values('auth','sign_in')$$,'42501',null,'an owner cannot insert events directly');
select throws_ok($$truncate public.security_events$$,'42501',null,'an owner cannot truncate events');
reset role;
set local role service_role;
select throws_ok($$update public.security_events set outcome='success'$$,'42501',null,'service role cannot update events');
select throws_ok($$delete from public.security_events$$,'42501',null,'service role cannot delete events');
reset role;
-- A mistaken later grant still does not make the table mutable.
grant update, delete on public.security_events to service_role;
set local role service_role;
select throws_ok($$update public.security_events set outcome='success'$$,'42501','Security events are append-only','the guard refuses an update even with a grant');
select throws_ok($$delete from public.security_events$$,'42501','Security events are append-only','the guard refuses a delete even with a grant');
reset role;
revoke update, delete on public.security_events from service_role;

-- ── Read access ─────────────────────────────────────────────────────────────
set local role authenticated;
select pg_temp.se_as(1);
select ok((select count(*) from public.security_events where org_id=pg_temp.se_id(10))>0,'an owner reads workspace events');
select is((select count(*) from public.security_events where org_id=pg_temp.se_id(11)),0::bigint,'an owner cannot read another workspace');
select is((select count(*) from public.security_events where event='sign_in'),1::bigint,'an owner reads account events of their members');
select is((select count(*) from public.security_events where event='lockout'),0::bigint,'an event with no linked account stays with the database administrator');
select pg_temp.se_as(2);
select ok((select count(*) from public.security_events where org_id=pg_temp.se_id(10))>0,'an admin reads workspace events');
select pg_temp.se_as(3);
select is((select count(*) from public.security_events),0::bigint,'a member reads nothing, including their own events');
select pg_temp.se_as(4);
select is((select count(*) from public.security_events where event in ('sign_in','sign_in_failed','roles_changed')),0::bigint,'another workspace owner reads none of these events');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.se_id(1),'role','authenticated')::text,true);
select is((select count(*) from public.security_events),0::bigint,'a session without a known assurance level reads nothing');
reset role;

-- ── Removal of referenced rows keeps the trail consistent ───────────────────
select lives_ok($$delete from auth.users where id=pg_temp.se_id(3)$$,'an account can still be removed');
select is((select count(*) from public.security_events where actor_id=pg_temp.se_id(3)),0::bigint,'a removed account is detached from its events');
select ok(pg_temp.se_count('auth','sign_in')=1,'the events of a removed account are kept');
select lives_ok($$delete from public.organizations where id=pg_temp.se_id(11)$$,'a workspace can still be removed');

-- Even the database owner cannot edit or remove a row directly.
select throws_ok($$update public.security_events set outcome='success'$$,'42501','Security events are append-only','the owner role cannot update events');
select throws_ok($$delete from public.security_events$$,'42501','Security events are append-only','the owner role cannot delete events');
select throws_ok($$truncate public.security_events cascade$$,'42501','Security events are append-only','the owner role cannot truncate events even with cascade');


-- ── Retention ───────────────────────────────────────────────────────────────
select throws_ok($$select public.purge_security_events(30)$$,'22023',null,'retention shorter than one year is refused');
select is(public.purge_security_events(730),0::bigint,'recent events are not purged');

select * from finish();
rollback;
