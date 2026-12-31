begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.pin_id(n integer) returns uuid language sql immutable as $$
  select ('a7212000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id) values (pg_temp.pin_id(1)),(pg_temp.pin_id(2));
insert into public.organizations(id,name,slug) values (pg_temp.pin_id(10),'Synthetic pin workspace','synthetic-pins-w12');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.pin_id(10),pg_temp.pin_id(1),'owner'),(pg_temp.pin_id(10),pg_temp.pin_id(2),'member');
-- Both members hold a verified TOTP factor, so the aal2 claims pass admission whatever the installation policy.
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at) values
  (pg_temp.pin_id(3),pg_temp.pin_id(1),'totp','verified',now(),now()),(pg_temp.pin_id(4),pg_temp.pin_id(2),'totp','verified',now(),now());

select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.pin_id(1))::text,true);
set local role authenticated;
insert into public.menu_pins(org_id,route_key) values (pg_temp.pin_id(10),'finance'),(pg_temp.pin_id(10),'clients');
select is((select array_agg(route_key order by route_key) from public.menu_pins),array['clients','finance'],'a member pins menu entries for themself');
select is((select count(*) from public.menu_pins where user_id=pg_temp.pin_id(1)),2::bigint,'user_id defaults to the signed-in member');
select throws_ok($$insert into public.menu_pins(org_id,route_key) values (pg_temp.pin_id(10),'finance')$$,'23505',null,'a route is pinned once');
select throws_ok($$insert into public.menu_pins(org_id,route_key) values (pg_temp.pin_id(10),'Bad Key!')$$,'23514',null,'only sidebar-shaped route keys are stored');
select throws_ok($$insert into public.menu_pins(org_id,user_id,route_key) values (pg_temp.pin_id(10),pg_temp.pin_id(2),'hr')$$,'42501',null,'a member cannot pin for someone else');
select ok(not has_table_privilege('authenticated','public.menu_pins','UPDATE'),'pins are only added or removed');

reset role;
select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.pin_id(2))::text,true);
set local role authenticated;
select is((select count(*) from public.menu_pins),0::bigint,'another member does not see my pins');
delete from public.menu_pins where route_key='finance';
reset role;
select is((select count(*) from public.menu_pins where user_id=pg_temp.pin_id(1)),2::bigint,'another member cannot remove my pins');

select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.pin_id(1))::text,true);
set local role authenticated;
delete from public.menu_pins where route_key='finance';
select is((select array_agg(route_key) from public.menu_pins),array['clients'],'a member unpins their own entry');
reset role;
delete from public.memberships where org_id=pg_temp.pin_id(10) and user_id=pg_temp.pin_id(1);
select is((select count(*) from public.menu_pins where user_id=pg_temp.pin_id(1)),0::bigint,'leaving the workspace drops the pins');
select is((select count(*) from private.guardrail_table_rules where table_name='menu_pins' and access_kind='shared'),1::bigint,'menu_pins has a reviewed guardrail rule');
select * from finish();
rollback;
