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
insert into auth.users(id) select pg_temp.g(n) from generate_series(1,5) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
 select gen_random_uuid(),pg_temp.g(n),'totp','verified',now(),now() from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values(pg_temp.g(10),'Roles','roles-358'),(pg_temp.g(11),'Other','roles-359');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.g(10),pg_temp.g(1),'owner'),(pg_temp.g(10),pg_temp.g(2),'member'),
 (pg_temp.g(10),pg_temp.g(3),'member'),(pg_temp.g(10),pg_temp.g(4),'admin'),(pg_temp.g(11),pg_temp.g(5),'owner');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.g(10),pg_temp.g(2),'technology_ops');
insert into public.ai_bots(id,org_id,name,visibility,is_system_default) values
 (pg_temp.g(21),pg_temp.g(10),'Default','org',true),(pg_temp.g(22),pg_temp.g(10),'Shared','org',false),
 (pg_temp.g(23),pg_temp.g(10),'Assigned','roles',false),(pg_temp.g(24),pg_temp.g(11),'Other','org',false);
select pg_temp.login(1);
set local role authenticated;
insert into public.org_custom_roles(org_id,id,slug,name_th,name_en,category,allowed_tabs)
 values(pg_temp.g(10),pg_temp.g(30),'board','บอร์ด','Board','executive','["dashboard"]');
select throws_ok($$update public.org_custom_roles set allowed_tabs='["invalid"]'$$,'23514',null,'unknown tab denied');
select throws_ok($$update public.org_custom_roles set assigned_bot_ids=jsonb_build_array(pg_temp.g(24))$$,'22023',null,'foreign bot denied');
update public.workspace_it_policies set it_can_create_staff_accounts=true;
select pg_temp.login(2);
select is((select count(*) from public.org_custom_roles),1::bigint,'IT reads all');
select throws_ok($$insert into public.org_custom_roles(org_id,slug,name_th,name_en,category)
 values(pg_temp.g(10),'exec','บอร์ด','Board','executive')$$,'42501',null,'IT cannot create executive');
select pg_temp.login(1);
insert into public.org_custom_roles(org_id,id,slug,name_th,name_en,category,assigned_bot_ids)
 values(pg_temp.g(10),pg_temp.g(31),'normal','สมาชิก','Member','bot_only',jsonb_build_array(pg_temp.g(23)));
select pg_temp.login(2);
select throws_ok($$update public.org_custom_roles set allowed_tabs='["finance"]' where id=pg_temp.g(31)$$,'42501',null,'IT cannot add finance');
select throws_ok($$update public.org_custom_roles set base_preset='accountant' where id=pg_temp.g(31)$$,'42501',null,'IT cannot change base');
select throws_ok($$delete from public.org_custom_roles where id=pg_temp.g(30) returning id$$,'42501',null,'IT cannot delete executive');
select throws_ok($$insert into public.org_user_custom_roles(org_id,user_id,custom_role_id)
 values(pg_temp.g(10),pg_temp.g(3),pg_temp.g(30))$$,'42501',null,'IT cannot assign executive');
select throws_ok(format('insert into public.org_user_custom_roles(org_id,user_id,custom_role_id) values(%L,%L,%L)',
 pg_temp.g(10),pg_temp.g(n),pg_temp.g(31)),'42501',null,'IT cannot touch privileged target '||n) from unnest(array[1,2,4]) n;
select pg_temp.login(3);
select is_empty($$select id from public.org_custom_roles$$,'plain member sees no custom roles');
select is((select array_agg(id order by id) from public.ai_bots),array[pg_temp.g(21),pg_temp.g(22)],'plain member keeps default and org bots only');
select pg_temp.login(2);
select throws_ok($$insert into public.org_user_custom_roles(org_id,user_id,custom_role_id) values(pg_temp.g(10),pg_temp.g(3),pg_temp.g(31))$$,'42501',null,'IT cannot grant a bot profile');
select pg_temp.login(1);
insert into public.org_user_custom_roles(org_id,user_id,custom_role_id) values(pg_temp.g(10),pg_temp.g(3),pg_temp.g(31));
select pg_temp.login(1);
insert into public.org_user_custom_roles(org_id,user_id,custom_role_id) values(pg_temp.g(10),pg_temp.g(4),pg_temp.g(31));
select pg_temp.login(2);
select throws_ok($$delete from public.org_custom_roles where id=pg_temp.g(31)$$,'42501',null,'IT cannot cascade a privileged assignment');
select throws_ok($$delete from public.org_user_custom_roles where user_id=pg_temp.g(4)$$,'42501',null,'IT cannot remove privileged assignment');
select pg_temp.login(3);
select is((select array_agg(slug) from public.org_custom_roles),array['normal'],'member reads assigned role only');
select is((select array_agg(id) from public.ai_bots),array[pg_temp.g(23)],'only role-assigned bot, no defaults or org bots');
select throws_ok($$delete from public.org_user_custom_roles$$,'42501',null,'cannot remove own restrictions');
select throws_ok($$update public.org_custom_roles set name_en='Mine'$$,'42501',null,'member cannot edit');
select pg_temp.login(1);
insert into public.ai_bot_acl(org_id,bot_id,subject_type,subject_id) values(pg_temp.g(10),pg_temp.g(22),'user',pg_temp.g(3)::text);
select pg_temp.login(3);
select is((select array_agg(id order by id) from public.ai_bots),array[pg_temp.g(22),pg_temp.g(23)],'explicit ACL also survives');
select pg_temp.login(4);
select is((select count(*) from public.org_custom_roles),2::bigint,'admin reads all');
select throws_ok($$delete from public.org_custom_roles$$,'42501',null,'admin is read only');
select pg_temp.login(5);
select is_empty($$select id from public.org_custom_roles$$,'other owner sees no roles');
select pg_temp.login(1);
update public.workspace_it_policies set it_can_create_staff_accounts=false;
select pg_temp.login(2);
select throws_ok($$delete from public.org_user_custom_roles$$,'42501',null,'policy disables IT assignment changes');
select pg_temp.login(1);
update public.org_custom_roles set name_en='Employee' where id=pg_temp.g(31);
delete from public.org_custom_roles where id=pg_temp.g(31);
select is_empty($$select custom_role_id from public.org_user_custom_roles$$,'assignment cascades');
select is((select array_agg(action order by action) from public.it_governance_audit where target_type='custom_role'),
 array['custom_role.assign','custom_role.assign','custom_role.create','custom_role.create','custom_role.delete','custom_role.remove','custom_role.remove','custom_role.update'],'every change audited');
select throws_ok($$delete from public.it_governance_audit$$,'42501',null,'audit immutable');
reset role;
delete from public.workspace_it_policies where org_id=pg_temp.g(10);
select pg_temp.login(2);
set local role authenticated;
select throws_ok($$delete from public.org_user_custom_roles$$,'42501',null,'missing policy denies IT assignment changes');
select * from finish();
rollback;
