begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.install_id(n int) returns uuid language sql immutable as $$
  select ('69500000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.install_hook(n int) returns jsonb language sql as $$
  select public.installation_before_user_created(jsonb_build_object('user',jsonb_build_object('id',pg_temp.install_id(n),'app_metadata',jsonb_build_object('provider','email'))));
$$;
create function pg_temp.install_actor(n int) returns void language sql as $$
  select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.install_id(n),'role','authenticated','aal','aal2')::text,true);
$$;

select ok(not has_table_privilege('anon','private.installation_bootstrap','SELECT'),'anonymous cannot read installation authority');
select ok(not has_table_privilege('authenticated','private.installation_bootstrap','UPDATE'),'members cannot promote an operator');
select ok(not has_table_privilege('service_role','private.installation_signup_candidates','INSERT'),'service callers cannot forge public signup candidates');
select ok(not has_function_privilege('anon','public.installation_before_user_created(jsonb)','execute'),'anonymous cannot invoke the Auth hook');
select ok(not has_function_privilege('authenticated','public.installation_before_user_created(jsonb)','execute'),'members cannot invoke the Auth hook');
select ok(not has_function_privilege('service_role','public.installation_before_user_created(jsonb)','execute'),'the service API cannot invoke the Auth hook');
select ok(not has_function_privilege('anon','public.current_machine_operator()','execute'),'anonymous cannot inspect operator status');
select ok(not has_function_privilege('authenticated','public.installation_signup_open()','execute'),'signup availability is a server-only query');
select ok(has_function_privilege('service_role','public.installation_signup_open()','execute'),'the signup action can inspect signup availability');
select throws_ok($$select public.installation_before_user_created('{"user":{}}')$$,'22023',null,'missing Auth user ID fails closed');

update private.installation_bootstrap set signup_closed=false,first_signup_user_id=null,operator_user_id=null;
select is(public.installation_signup_open(),true,'a fresh installation is open');
select ok(has_schema_privilege('boombignose_auth','public','USAGE'),'the auth role can resolve its public signup hook');
select ok(has_function_privilege('boombignose_auth','public.installation_before_user_created(jsonb)','execute'),'the auth role can execute its public signup hook');
select is((public.installation_before_user_created(jsonb_build_object('user',jsonb_build_object('id',pg_temp.install_id(6),'app_metadata',jsonb_build_object('provider','google'))))->'error'->>'http_code')::int,403,'new external-provider signup fails closed');
select is((public.installation_before_user_created(jsonb_build_object('user',jsonb_build_object('id',pg_temp.install_id(7),'app_metadata',jsonb_build_object('provider','saml'))))->'error'->>'http_code')::int,403,'new SAML signup fails closed');
select is((public.installation_before_user_created(jsonb_build_object('user',jsonb_build_object('id',pg_temp.install_id(8))))->'error'->>'http_code')::int,403,'a missing provider fails closed');
select is((select count(*) from private.installation_signup_candidates where user_id in (pg_temp.install_id(6),pg_temp.install_id(7),pg_temp.install_id(8))),0::bigint,'refused providers cannot register candidate IDs');
select is(pg_temp.install_hook(1),'{}'::jsonb,'the first public candidate passes the Auth hook');
select is(pg_temp.install_hook(2),'{}'::jsonb,'another candidate can reach the insert while the first is pending');

savepoint failed_signup;
insert into auth.users(id) values(pg_temp.install_id(1));
rollback to savepoint failed_signup;
select is(public.installation_signup_open(),true,'a rolled back Auth transaction does not consume the first account');
select is((select operator_user_id from private.installation_bootstrap),null::uuid,'a failed account creation grants no authority');

insert into auth.users(id) values(pg_temp.install_id(1));
select is(public.installation_signup_open(),false,'the successful first account closes public signup');
select is((select first_signup_user_id from private.installation_bootstrap),pg_temp.install_id(1),'the first successful public account owns bootstrap');
select is((select operator_user_id from private.installation_bootstrap),pg_temp.install_id(1),'the first public account automatically becomes machine operator');
select throws_ok($$insert into auth.users(id) values(pg_temp.install_id(2))$$,'42501',null,'a candidate already past the hook still loses the first-account race');
select is((pg_temp.install_hook(3)->'error'->>'http_code')::int,403,'the hook rejects later public signup');

insert into auth.users(id,raw_user_meta_data) values(pg_temp.install_id(4),'{"operator":true,"first_signup_user_id":"69500000-0000-4000-8000-000000000004"}');
select is((select operator_user_id from private.installation_bootstrap),pg_temp.install_id(1),'user metadata cannot grant authority through trusted admin creation');
select lives_ok($$insert into auth.users(id) values(pg_temp.install_id(5))$$,'trusted admin account creation remains available after public signup closes');
set local role authenticated;
select pg_temp.install_actor(1);
select is(public.current_machine_operator(),true,'the operator checks its own authenticated identity');
select pg_temp.install_actor(4);
select is(public.current_machine_operator(),false,'a different account does not inherit machine authority');
select throws_ok($$select public.provision_workspace('Synthetic workspace',pg_temp.install_id(20))$$,'42501',null,'a later account cannot take the first workspace');
reset role;

delete from auth.users where id=pg_temp.install_id(1);
select is(public.installation_signup_open(),false,'removing the first account never reopens public signup');

insert into auth.users(id,created_at) values
  (pg_temp.install_id(10),'1900-01-01'),
  (pg_temp.install_id(11),'1901-01-01'),
  (pg_temp.install_id(12),'1902-01-01');
insert into public.organizations(id,name,slug) values(pg_temp.install_id(30),'Synthetic upgrade','synthetic-upgrade-695');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.install_id(30),pg_temp.install_id(10),'member'),
  (pg_temp.install_id(30),pg_temp.install_id(11),'owner'),
  (pg_temp.install_id(30),pg_temp.install_id(12),'owner');
drop trigger claim_installation_signup on auth.users;
drop function private.claim_installation_signup();
drop function public.installation_before_user_created(jsonb);
drop function public.current_machine_operator();
drop function public.installation_signup_open();
drop table private.installation_signup_candidates, private.installation_bootstrap;
\ir ../migrations/20261130210000_installation_owner_bootstrap.sql
select is(public.installation_signup_open(),false,'an upgraded installation with accounts has public signup closed');
select is((select operator_user_id from private.installation_bootstrap),pg_temp.install_id(11),'upgrade selects the oldest owner rather than the oldest account');
select is((select first_signup_user_id from private.installation_bootstrap),null::uuid,'upgrade preserves legacy workspace provisioning semantics');

select * from finish();
rollback;
