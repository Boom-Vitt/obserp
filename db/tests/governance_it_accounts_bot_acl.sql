begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
select is((select count(*) from pg_class where relnamespace='public'::regnamespace and relrowsecurity and relforcerowsecurity
  and relname in ('workspace_it_policies','account_invites','it_governance_audit')),3::bigint,'all governance tables force RLS');
select is((select count(*) from public.rls_table_registry where table_name in ('workspace_it_policies','account_invites','it_governance_audit')),3::bigint,'registered');
select ok(exists(select from pg_constraint where conrelid='public.memberships'::regclass
 and conname='memberships_owner_stays_active' and convalidated),'owner retention constraint stays enforced');
select is((select name_en from public.roles where key='technology_ops'),'IT Operations','stable IT role');
create function pg_temp.g(n int) returns uuid language sql immutable as $$
 select ('c3580000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid
$$;
create function pg_temp.login(n int) returns void language sql as $$
 select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.g(n))::text,true)
$$;
create function pg_temp.can_remove_owner() returns boolean language plpgsql as $$
begin
 delete from public.memberships where org_id=pg_temp.g(10) and user_id=pg_temp.g(1);
 return found;
exception when insufficient_privilege then return false;
end $$;
insert into auth.users(id) select pg_temp.g(n) from generate_series(1,4) n;
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
select gen_random_uuid(),pg_temp.g(n),'totp','verified',now(),now() from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values(pg_temp.g(10),'Governance','governance-358');
insert into public.memberships(org_id,user_id,role) values
 (pg_temp.g(10),pg_temp.g(1),'owner'),(pg_temp.g(10),pg_temp.g(2),'member'),
 (pg_temp.g(10),pg_temp.g(3),'member'),(pg_temp.g(10),pg_temp.g(4),'admin');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.g(10),pg_temp.g(2),'technology_ops');
delete from public.user_roles where user_id=pg_temp.g(2) and role_key='member';
select pg_temp.login(1);
set local role authenticated;
select is((select count(*) from public.workspace_it_policies),1::bigint,'new workspaces have an IT policy');
select lives_ok($$delete from public.workspace_it_policies where org_id=pg_temp.g(10)$$,'owner may reset policy');
select lives_ok($$insert into public.workspace_it_policies(org_id) values(pg_temp.g(10)) on conflict do nothing$$,'owner sets policy');
select ok((select it_can_create_bots and it_can_train_bots and not it_can_create_staff_accounts and
 not it_can_publish_bots_without_owner and it_can_manage_external_apis and it_can_view_staff_chats_redacted from public.workspace_it_policies),'defaults');
insert into public.ai_bots(org_id,name,visibility,owner_user_id) values(pg_temp.g(10),'Restricted','private',pg_temp.g(1));
select pg_temp.login(2);
select is_empty($$update public.workspace_it_policies set it_can_create_staff_accounts=true returning org_id$$,'IT cannot self-authorize');
select is_empty($$select id from public.ai_bots where name='Restricted'$$,'owner-private hidden from IT');
select lives_ok($$insert into public.ai_bots(org_id,name) values(pg_temp.g(10),'Unassigned')$$,'IT creates default-deny bot');
select is((select visibility from public.ai_bots where name='Unassigned'),'roles','zero trust default');
select throws_ok($$insert into public.ai_bots(org_id,name,visibility) values(pg_temp.g(10),'Published','org')$$,'42501',null,'IT cannot publish by default');
select pg_temp.login(3);
select is_empty($$select id from public.ai_bots$$,'staff cannot read unassigned bots');
select is_empty($$select org_id from public.workspace_it_policies$$,'staff cannot see policy');
select throws_ok($$insert into public.it_governance_audit(org_id,actor_user_id,actor_role,action,target_type,summary)
 values(pg_temp.g(10),pg_temp.g(1),'owner','test','test','test')$$,'42501',null,'actor cannot forge identity');
select throws_ok($$insert into public.it_governance_audit(org_id,actor_user_id,actor_role,action,target_type,summary)
 values(pg_temp.g(10),pg_temp.g(3),'member','test','test','test')$$,'42501',null,'ordinary members cannot write governance audit');
select pg_temp.login(2);
select throws_ok($$insert into public.it_governance_audit(org_id,actor_user_id,actor_role,action,target_type,summary)
 values(pg_temp.g(10),pg_temp.g(2),'owner','test','test','test')$$,'42501',null,'IT cannot claim owner role');
select throws_ok($$insert into public.it_governance_audit(org_id,actor_user_id,actor_role,action,target_type,summary)
 values(pg_temp.g(10),pg_temp.g(1),'owner','test','test','test')$$,'42501',null,'IT cannot claim another actor');
select lives_ok($$insert into public.it_governance_audit(org_id,actor_user_id,actor_role,action,target_type,summary)
 values(pg_temp.g(10),pg_temp.g(2),'technology_ops','test','test','test')$$,'IT may audit its own actions');
select pg_temp.login(1);
select is((select count(*) from public.it_governance_audit),1::bigint,'owner can read actor audit');
select throws_ok($$delete from public.it_governance_audit$$,'42501',null,'owner cannot delete audit');
select throws_ok($$update public.it_governance_audit set summary='changed'$$,'42501',null,'owner cannot change audit');
reset role;
select throws_ok($$update public.it_governance_audit set summary='changed'$$,'42501',null,'table owner cannot update an audit row');
select throws_ok($$delete from public.it_governance_audit$$,'42501',null,'table owner cannot delete an audit row');

-- Existing private bots can predate the restriction on staff creators.
insert into public.ai_bots(id,org_id,name,visibility,owner_user_id)
 select pg_temp.g(20+n),pg_temp.g(10),'Legacy '||n,'private',pg_temp.g(n) from generate_series(2,4) n;
insert into public.ai_bot_memories(org_id,bot_id,scope,user_id,content,kind,source)
 values(pg_temp.g(10),pg_temp.g(23),'user_private',pg_temp.g(3),'Short replies','preference','manual');
select is(jsonb_array_length(public.account_directory(pg_temp.g(10),pg_temp.g(2))->'bots'),2,'IT directory excludes other private bots');
select is(jsonb_array_length(public.account_directory(pg_temp.g(10),pg_temp.g(4))->'bots'),2,'admin directory excludes other private bots');
set local role authenticated;
select pg_temp.login(3);
select is((select array_agg(id) from public.ai_bots),array[pg_temp.g(23)],'legacy staff creator reads only own private bot');
select is((select content from public.ai_bot_memories where bot_id=pg_temp.g(23)),'Short replies','legacy creator keeps private memory');
select throws_ok($$update public.ai_bots set name='Edited' where id=pg_temp.g(23)$$,'42501',null,'legacy creator cannot edit');
select throws_ok($$delete from public.ai_bots where id=pg_temp.g(23)$$,'42501',null,'legacy creator cannot delete');
select pg_temp.login(2);
select is((select array_agg(id) from public.ai_bots where visibility='private'),array[pg_temp.g(22)],'IT sees only own private bot');
select is_empty($$update public.ai_bots set name='Edited' where visibility='private' and owner_user_id<>auth.uid() returning id$$,'IT cannot edit peer private bots');
select is_empty($$update public.ai_bots set owner_user_id=auth.uid() where visibility='private' and owner_user_id<>auth.uid() returning id$$,'IT cannot take peer private bots');
select is_empty($$delete from public.ai_bots where visibility='private' and owner_user_id<>auth.uid() returning id$$,'IT cannot delete peer private bots');
select results_eq($$update public.ai_bots set name='IT private' where id=pg_temp.g(22) returning id$$,$$select pg_temp.g(22)$$,'IT manages own private bot');
select pg_temp.login(4);
select is((select array_agg(id) from public.ai_bots where visibility='private'),array[pg_temp.g(24)],'admin sees only own private bot');
select is_empty($$update public.ai_bots set name='Edited' where visibility='private' and owner_user_id<>auth.uid() returning id$$,'admin cannot edit peer private bots');
select is_empty($$update public.ai_bots set owner_user_id=auth.uid() where visibility='private' and owner_user_id<>auth.uid() returning id$$,'admin cannot take peer private bots');
select is_empty($$delete from public.ai_bots where visibility='private' and owner_user_id<>auth.uid() returning id$$,'admin cannot delete peer private bots');
select results_eq($$update public.ai_bots set name='Admin private' where id=pg_temp.g(24) returning id$$,$$select pg_temp.g(24)$$,'admin manages own private bot');
select pg_temp.login(1);
select is((select count(*) from public.ai_bots where visibility='private'),4::bigint,'owner sees all private bots');
select is_empty($$select id from public.ai_bot_memories where bot_id=pg_temp.g(23)$$,'owner cannot read staff private memory');
select results_eq($$update public.ai_bots set name='Owner edited' where id=pg_temp.g(23) returning id$$,$$select pg_temp.g(23)$$,'owner manages legacy private bot');
update public.workspace_it_policies set it_can_create_bots=false;
select pg_temp.login(2);
select throws_ok($$insert into public.ai_bots(org_id,name) values(pg_temp.g(10),'Denied')$$,'42501',null,'revocation is immediate');
select pg_temp.login(4);
select is_empty($$select id from public.it_governance_audit$$,'admin cannot see audit');
select pg_temp.login(1);
select ok(not has_table_privilege('authenticated','public.it_governance_audit','UPDATE,DELETE') and
 not has_table_privilege('service_role','public.it_governance_audit','UPDATE,DELETE'),'no audit rewrites');
select ok(not pg_temp.can_remove_owner(),'authenticated owner cannot delete their last membership directly');
select throws_ok($$select public.set_member_roles(pg_temp.g(10),pg_temp.g(1),array['member'])$$,
 'P0001','A workspace must keep at least one owner','authenticated owner cannot demote the last owner');
select pg_temp.login(4);
select throws_ok($$select public.set_member_roles(pg_temp.g(10),pg_temp.g(3),array['technology_ops'])$$,'42501',null,'admin cannot grant IT through the legacy command');
select throws_ok($$select public.set_member_roles(pg_temp.g(10),pg_temp.g(4),array['admin','technology_ops'])$$,'42501',null,'admin cannot grant IT to self');
select throws_ok($$select public.set_member_active(pg_temp.g(10),pg_temp.g(2),false)$$,'42501',null,'admin cannot suspend IT through the legacy command');
select throws_ok($$insert into public.invitations(org_id,email,role,role_keys,token)
 values(pg_temp.g(10),'privileged@example.test','member',array['technology_ops'],'it-invite')$$,'42501',null,'admin cannot grant IT through an invitation');
reset role;
-- A stale request JWT after RESET ROLE must not turn privileged fixture maintenance into a user operation.
insert into public.organizations(id,name,slug) values(pg_temp.g(11),'Disposable','governance-disposable');
insert into public.memberships(org_id,user_id,role) values(pg_temp.g(11),pg_temp.g(4),'owner');
select lives_ok($$delete from public.memberships where org_id=pg_temp.g(11)$$,'table owner may tear down a fixture');
insert into public.memberships(org_id,user_id,role) values(pg_temp.g(11),pg_temp.g(1),'owner');
-- A verified recipient of an owner-issued offer can still join with the
-- intended base and synchronized roles. Acceptance is a definer command.
insert into auth.users(id,email,email_confirmed_at) values(pg_temp.g(8),'new-admin@example.test',now());
insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at)
 values(gen_random_uuid(),pg_temp.g(8),'totp','verified',now(),now());
select pg_temp.login(1);
set local role authenticated;
select lives_ok($$insert into public.invitations(org_id,email,role,role_keys,token,invited_by)
 values(pg_temp.g(11),'new-admin@example.test','admin',array['admin'],'new-admin-offer',pg_temp.g(1))$$,'owner may invite an admin');
select pg_temp.login(8);
select is(public.accept_workspace_invitation('new-admin-offer'),pg_temp.g(11),'trusted acceptance can add an invited admin');
reset role;
select is((select role::text from public.memberships where org_id=pg_temp.g(11) and user_id=pg_temp.g(8)),'admin','invited admin retains the offered role');
delete from public.memberships where org_id=pg_temp.g(11);
select pg_temp.login(1);
update private.authentication_policy set totp_required=true where singleton;
update auth.users set raw_app_meta_data='{"obserp_mfa_mode":"exempt_demo_guest"}'
 where id in (pg_temp.g(1),pg_temp.g(2),pg_temp.g(4));
create function pg_temp.aal1(n int) returns void language sql as $$
 select set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal1','sub',pg_temp.g(n))::text,true)
$$;
set local role authenticated;
select pg_temp.aal1(1);
select ok(not private.session_assurance_allowed() and (select assurance<>'allowed' from public.session_context()),'owner still requires AAL2');
select pg_temp.aal1(2);
select ok(not private.session_assurance_allowed() and (select assurance<>'allowed' from public.session_context()),'IT still requires AAL2');
select pg_temp.aal1(4);
select ok(not private.session_assurance_allowed() and (select assurance<>'allowed' from public.session_context()),'admin still requires AAL2');
select pg_temp.aal1(3);
select ok(not private.session_assurance_allowed() and (select assurance<>'allowed' from public.session_context()),'member still requires AAL2');
reset role;
update auth.users set raw_app_meta_data='{"obserp_mfa_mode":"exempt_demo_guest"}' where id=pg_temp.g(3);
set local role authenticated;
select ok(not private.session_assurance_allowed() and (select assurance<>'allowed' from public.session_context()),'legacy guest cannot bypass MFA in either session gate');
reset role;
select set_config('request.jwt.claims','{}',true);
select ok(not has_function_privilege('authenticated','public.manage_org_member(uuid,uuid,jsonb,text,text,timestamptz)','execute'),
 'native account command is inaccessible to API roles');
create function pg_temp.create_staff(n int, inviter int, base text, roles text[], mode text, digest text default '') returns jsonb language sql as $$
 select public.manage_org_member(pg_temp.g(10),pg_temp.g(inviter),jsonb_build_object('action','create','id',pg_temp.g(n),
 'name','Member','email','staff'||n||'@example.test','base_role',base,'roles',roles,'mfa_mode',mode),
 case when digest='' then 'test-hash' else '' end,digest,now()+interval '1 day')
$$;
select throws_ok($$select pg_temp.create_staff(5,2,'member','{sales}','enroll_first_login')$$,'42501',null,'IT staff creation defaults off');
update public.workspace_it_policies set it_can_create_staff_accounts=true;
select throws_ok($$select pg_temp.create_staff(5,2,'member','{technology_ops}','enroll_first_login')$$,'42501',null,'IT cannot create IT');
select throws_ok($$select pg_temp.create_staff(5,2,'member','{sales}','exempt_demo_guest')$$,'42501',null,'IT cannot exempt a guest');
select throws_ok($$select pg_temp.create_staff(5,1,'member','{technology_ops}','exempt_demo_guest')$$,'42501',null,'owner cannot exempt IT');
select is(pg_temp.create_staff(5,2,'member','{sales}','enroll_first_login')->>'id',pg_temp.g(5)::text,'authorized IT creates a staff login');
select throws_ok($$select pg_temp.create_staff(5,1,'member','{sales}','enroll_first_login')$$,'23505','email_already_exists','no duplicate email takeover');
select is((select count(*) from public.memberships where user_id=pg_temp.g(5)),1::bigint,'one existing workspace membership');
select is((select count(*) from auth.identities where user_id=pg_temp.g(5)),1::bigint,'one email identity');
select is(pg_temp.create_staff(7,1,'owner','{owner}','enroll_first_login',repeat('b',64))->>'active','false','invited owner remains inactive');
select throws_ok($$select public.manage_org_member(pg_temp.g(10),pg_temp.g(1),jsonb_build_object('action','status','id',pg_temp.g(7),'active',true),'','',null)$$,'22023',null,'cannot activate pending owner before redemption');
select is(pg_temp.create_staff(6,1,'member','{sales}','exempt_demo_guest',repeat('a',64))->>'active','false','invitation pending');
select is(public.redeem_account_invite(repeat('a',64),'replacement'),'staff6@example.test','guest can redeem');
select is(public.redeem_account_invite(repeat('a',64),'second'),null,'single-use invite');
select ok(not public.account_guest_exempt(pg_temp.g(6)),'legacy invitation grants no MFA exemption');
select ok(jsonb_array_length(public.account_directory(pg_temp.g(10),pg_temp.g(1))->'members')=7,'directory includes new accounts');
select throws_ok($$select public.manage_org_member(pg_temp.g(10),pg_temp.g(4),jsonb_build_object('action','status','id',pg_temp.g(2),'active',false),'','',null)$$,'42501',null,'admin cannot suspend IT');
select throws_ok($$select public.manage_org_member(pg_temp.g(10),pg_temp.g(1),jsonb_build_object('action','status','id',pg_temp.g(1),'active',false),'','',null)$$,'23514','demote_owner_before_suspend','store command forbids direct owner suspension');
select throws_ok($$select public.manage_org_member(pg_temp.g(10),pg_temp.g(1),jsonb_build_object(
 'action','roles','id',pg_temp.g(1),'base_role','member','roles',array['member']),'','',null)$$,
 '23514','last_owner_protected','native account command cannot count a pending owner');
select pg_temp.login(1);
set local role authenticated;
select throws_ok($$select public.set_member_roles(pg_temp.g(10),pg_temp.g(1),array['member'])$$,
 '23514','last_owner_protected','authenticated role command cannot count a pending owner');
reset role;
select set_config('request.jwt.claims','{}',true);
select is(public.redeem_account_invite(repeat('b',64),'owner-credential'),'staff7@example.test','owner can redeem without deactivation');
select throws_ok($$select public.manage_org_member(pg_temp.g(10),pg_temp.g(1),jsonb_build_object('action','status','id',pg_temp.g(7),'active',false),'','',null)$$,'23514','demote_owner_before_suspend','store protects extra owner from retention purge');
select is((select role::text from public.memberships where user_id=pg_temp.g(7) and deactivated_at is null),'owner','extra owner stays active');
-- A workspace role holds whatever the owner put in it. With one that may publish workflows, IT would approve its own edits through an account it made.
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
 select k,k,k,'member',(select max(position) from public.roles)+n,pg_temp.g(10) from (values (1,'custom_000000000516'),(2,'custom_000000000517')) v(n,k);
insert into public.role_permissions(role_key,permission_key) values ('custom_000000000516','workflows:access'),('custom_000000000516','workflows:approve'),
 ('custom_000000000517','workflows:access'),('custom_000000000517','workflows:edit');
select throws_ok(format('select pg_temp.create_staff(21,2,%L,%L,%L)','member',r,'enroll_first_login'),'42501',null,'IT cannot give an account a right it does not hold: '||r)
 from unnest(array['{custom_000000000516}','{sales,custom_000000000516}']) r;
select is(pg_temp.create_staff(21,2,'member','{custom_000000000517}','enroll_first_login')->>'id',pg_temp.g(21)::text,'a workspace role within its own rights it can give');
select is(pg_temp.create_staff(22,1,'member','{custom_000000000516}','enroll_first_login')->>'id',pg_temp.g(22)::text,'and the owner gives any');
select * from finish();
rollback;
