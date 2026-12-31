begin;
create extension if not exists pgtap with schema extensions;
select no_plan();

create function pg_temp.bt_id(n int) returns uuid language sql immutable as $$
  select ('bc260000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
insert into auth.users(id) select pg_temp.bt_id(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values
  (pg_temp.bt_id(10),'Example Clinic Co., Ltd.','example-clinic-preset'),
  (pg_temp.bt_id(11),'Example Shop Co., Ltd.','example-shop-preset');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.bt_id(10),pg_temp.bt_id(1),'owner'), (pg_temp.bt_id(10),pg_temp.bt_id(2),'admin'),
  (pg_temp.bt_id(10),pg_temp.bt_id(3),'member'), (pg_temp.bt_id(10),pg_temp.bt_id(4),'accountant');
set local role authenticated;
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.bt_id(1),'role','authenticated','aal','aal1')::text,true);
select lives_ok($$select public.set_business_type(pg_temp.bt_id(10),'clinic','general',false)$$,'owner saves clinic');
select is((select business_type from public.org_settings where org_id=pg_temp.bt_id(10)),'clinic','workspace setting persists');
select is((select count(*) from public.audit_log where org_id=pg_temp.bt_id(10) and entity='business_type'),1::bigint,'one mandatory audit');
select ok(public.business_type_controls('clinic') @> array['field_encryption','access_audit','strict_retention','explicit_consent','break_glass'],'health requirements on by default');
select is(public.business_type_controls('other'),public.business_type_controls('general'),'Other has baseline');
select throws_ok($$update public.org_settings set business_type='general' where org_id=pg_temp.bt_id(10)$$,'42501',null,'direct update cannot bypass audit or warning');
select throws_ok($$select public.set_business_type(pg_temp.bt_id(10),'general','clinic',false)$$,'22023',null,'downgrade needs acknowledgment');
select throws_ok($$select public.set_business_type(pg_temp.bt_id(10),'hospital','general',false)$$,'40001',null,'stale changes rejected');
select throws_ok($$select public.set_business_type(pg_temp.bt_id(10),'invalid','clinic',false)$$,'22023',null,'invalid type rejected');
select throws_ok($$select public.set_business_type(pg_temp.bt_id(11),'hospital','general',false)$$,'42501',null,'cross-workspace mutation rejected');
select throws_ok($$insert into public.audit_log(org_id,actor_id,entity,action,summary) values(pg_temp.bt_id(10),auth.uid(),'business_type','changed','Forged')$$,'42501',null,'trusted audit cannot be forged');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.bt_id(3),'role','authenticated','aal','aal1')::text,true);
select is((select business_type from public.org_settings where org_id=pg_temp.bt_id(10)),'clinic','member can read workspace type');
select throws_ok($$select public.set_business_type(pg_temp.bt_id(10),'hospital','clinic',false)$$,'42501',null,'member cannot change type');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.bt_id(4),'role','authenticated','aal','aal1')::text,true);
select throws_ok($$select public.set_business_type(pg_temp.bt_id(10),'hospital','clinic',false)$$,'42501',null,'accountant cannot change type');
select set_config('request.jwt.claims',json_build_object('sub',pg_temp.bt_id(2),'role','authenticated','aal','aal1')::text,true);
select lives_ok($$select public.set_business_type(pg_temp.bt_id(10),'hospital','clinic',false)$$,'admin saves hospital');
select lives_ok($$select public.set_business_type(pg_temp.bt_id(10),'retail','hospital',true)$$,'acknowledged downgrade allowed');
select lives_ok($$select public.set_business_type(pg_temp.bt_id(10),'services','retail',true)$$,'services works');
select lives_ok($$select public.set_business_type(pg_temp.bt_id(10),'manufacturing','services',false)$$,'manufacturing works');
select lives_ok($$select public.set_business_type(pg_temp.bt_id(10),'other','manufacturing',false)$$,'Other works');
select lives_ok($$select public.set_business_type(pg_temp.bt_id(10),'general','other',false)$$,'General works');
select is((select count(*) from public.audit_log where org_id=pg_temp.bt_id(10) and entity='business_type'),7::bigint,'every change audited');
select lives_ok($$select public.set_business_type(pg_temp.bt_id(10),'general','general',false)$$,'retry is a no-op');
reset role;
create function pg_temp.reject_bt_audit() returns trigger language plpgsql as $$begin raise exception 'Synthetic audit failure'; end$$;
create trigger synthetic_audit_failure before insert on public.audit_log for each row execute function pg_temp.reject_bt_audit();
set local role authenticated;
select throws_ok($$select public.set_business_type(pg_temp.bt_id(10),'hospital','general',false)$$,'P0001','Synthetic audit failure','audit failure aborts change');
select is((select business_type from public.org_settings where org_id=pg_temp.bt_id(10)),'general','failed audit rolls back setting');
select * from finish();
rollback;
