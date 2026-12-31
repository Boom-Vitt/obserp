begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
select is((select count(*) from pg_class where relnamespace='public'::regnamespace and relrowsecurity and relforcerowsecurity
 and relname in ('org_custom_roles','org_user_custom_roles')),2::bigint,'custom roles force RLS');
select is((select count(*) from public.rls_table_registry where table_name in ('org_custom_roles','org_user_custom_roles')),2::bigint,'both registered');
create function pg_temp.g(n int) returns uuid language sql immutable as $$
 select ('c3582100-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.login(n int) returns void language sql as $$
 select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.g(n))::text,true)
$$;
insert into auth.users(id) select pg_temp.g(n) from generate_series(1,7) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
 select gen_random_uuid(),pg_temp.g(n),'totp','verified',now(),now() from generate_series(1,7) n;
insert into public.organizations(id,name,slug) values(pg_temp.g(10),'Roles','roles-358'),(pg_temp.g(11),'Other','roles-359');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.g(10),pg_temp.g(1),'owner'),(pg_temp.g(10),pg_temp.g(2),'member'),
 (pg_temp.g(10),pg_temp.g(3),'member'),(pg_temp.g(10),pg_temp.g(4),'admin'),(pg_temp.g(11),pg_temp.g(5),'owner');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.g(10),pg_temp.g(2),'technology_ops');
insert into public.ai_bots(id,org_id,name,visibility,is_system_default) values
 (pg_temp.g(21),pg_temp.g(10),'Default','org',true),(pg_temp.g(22),pg_temp.g(10),'Shared','org',false),
 (pg_temp.g(23),pg_temp.g(10),'Assigned','roles',false),(pg_temp.g(24),pg_temp.g(11),'Other','org',false);
insert into public.memberships(org_id,user_id,role) select pg_temp.g(10),pg_temp.g(n),'member' from generate_series(6,7)n;
select pg_temp.login(1);
set local role authenticated;
insert into public.org_custom_roles(org_id,id,slug,name_th,name_en,category,assigned_bot_ids,allowed_tools)
 values(pg_temp.g(10),pg_temp.g(30),'base','ฐาน','Base','bot_only','[]','[]'),
 (pg_temp.g(10),pg_temp.g(31),'expert','งาน','Work','bot_only',jsonb_build_array(pg_temp.g(23)),'["search_knowledge_rag"]');
insert into public.org_user_custom_roles(org_id,user_id,custom_role_id) values(pg_temp.g(10),pg_temp.g(3),pg_temp.g(30));
select pg_temp.login(2);
select throws_ok($$select public.set_ai_team(pg_temp.g(10),'team',pg_temp.g(2),null,true)$$,'42501',null,'IT cannot enroll itself');
select throws_ok($$insert into public.ai_bot_acl(org_id,bot_id,subject_type,subject_id) values(pg_temp.g(10),pg_temp.g(23),'user',pg_temp.g(3)::text)$$,'42501',null,'IT cannot grant ACL');
select pg_temp.login(1);
select public.set_ai_team(pg_temp.g(10),'team',pg_temp.g(6),null,true);
select pg_temp.login(6);
select throws_ok($$select public.set_ai_team(pg_temp.g(10),'assign',pg_temp.g(3),pg_temp.g(31),true)$$,'42501',null,'unapproved profile');
select pg_temp.login(1);
select public.set_ai_team(pg_temp.g(10),'profile',pg_temp.g(31),null,true);
select pg_temp.login(6);
select is(jsonb_array_length(public.ai_team(pg_temp.g(10))->'profiles'),1,'approved profile listed');
select throws_ok($$select public.set_ai_team(pg_temp.g(10),'team',pg_temp.g(7),null,true)$$,'42501',null,'no subdelegation');
select throws_ok($$select public.set_ai_team(pg_temp.g(10),'assign',pg_temp.g(6),pg_temp.g(31),true)$$,'42501',null,'no self grants');
select throws_ok($$select public.set_ai_team(pg_temp.g(10),'assign',pg_temp.g(5),pg_temp.g(31),true)$$,'42501',null,'foreign target');
select throws_ok($$select public.set_ai_team(pg_temp.g(10),'assign',pg_temp.g(7),pg_temp.g(31),true)$$,'42501',null,'no baseline');
select throws_ok($$select public.set_ai_team(pg_temp.g(10),'assign',pg_temp.g(3),pg_temp.g(30),false)$$,'42501',null,'baseline protected');
select public.set_ai_team(pg_temp.g(10),'assign',pg_temp.g(3),pg_temp.g(31),true);
select pg_temp.login(2);
select throws_ok($$update public.ai_bots set tools_json='["list_expenses"]' where id=pg_temp.g(23)$$,'42501',null,'IT cannot repurpose an assigned assistant');
select pg_temp.login(3);
select results_eq($$select id from public.ai_bots$$,$$select pg_temp.g(23)$$,'named bot only');
select is((select allowed_tools from public.org_custom_roles where id=pg_temp.g(31)),'["search_knowledge_rag"]'::jsonb,'tools inherited');
select pg_temp.login(6);
select public.set_ai_team(pg_temp.g(10),'assign',pg_temp.g(3),pg_temp.g(31),false);
select pg_temp.login(3);
select is_empty($$select id from public.ai_bots$$,'revocation preserves restrictions');
select pg_temp.login(1);
select public.set_ai_team(pg_temp.g(10),'team',pg_temp.g(6),null,false);
select pg_temp.login(6);
select throws_ok($$select public.set_ai_team(pg_temp.g(10),'assign',pg_temp.g(3),pg_temp.g(31),true)$$,'42501',null,'revoked delegate');
select * from finish();
rollback;
