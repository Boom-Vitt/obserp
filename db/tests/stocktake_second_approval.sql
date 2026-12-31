-- Second approver for large stocktake variances (#768): opt-in threshold, first approval, a different
-- poster, the reviewed counts bound to the approval, and the single-approver default. Fake data only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.a(n integer) returns uuid language sql immutable as $$select ('76800000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
create function pg_temp.as_user(n integer) returns text language sql as $$select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.a(n),'role','authenticated','aal','aal1')::text,true)$$;
create function pg_temp.count_of(product integer,counted numeric) returns void language sql as $$
  select public.record_stocktake_count(pg_temp.a(10),current_setting('test.session')::uuid,pg_temp.a(product),counted,'count_error')$$;
create function pg_temp.open_session() returns text language sql as $$
  select set_config('test.session',public.start_stocktake(pg_temp.a(10),current_setting('test.main')::uuid,'cycle',array[pg_temp.a(20)])::text,true)$$;
create function pg_temp.session() returns public.stocktake_sessions language sql stable as $$
  select * from public.stocktake_sessions where id=current_setting('test.session')::uuid$$;

-- Catalog, grants and classification
select is((select count(*)::int from pg_catalog.pg_attribute a where a.attrelid='public.stocktake_sessions'::regclass and a.attnum>0 and not a.attisdropped
  and not exists(select 1 from public.privacy_classification p where p.table_name='stocktake_sessions' and p.column_name=a.attname)),0,'every stocktake session column is classified');
select ok(exists(select 1 from public.privacy_classification where table_name='org_settings' and column_name='stocktake_approval_threshold_satang'),'the threshold setting is classified');
select ok(has_column_privilege('authenticated','public.org_settings','stocktake_approval_threshold_satang','SELECT'),'members read the threshold');
select ok(not has_column_privilege('authenticated','public.org_settings','stocktake_approval_threshold_satang',p),'members cannot '||p||' the threshold directly')
  from unnest(array['INSERT','UPDATE']) p;
select ok(not has_function_privilege('anon',f,'execute'),'anonymous cannot run '||f) from unnest(array[
  'public.set_stocktake_approval_threshold(uuid,bigint)','public.approve_stocktake(uuid,uuid)']) f;
select ok(exists(select 1 from pg_catalog.pg_index i join pg_catalog.pg_attribute a on a.attrelid=i.indrelid and a.attnum=i.indkey[0]
  where i.indrelid='public.stocktake_sessions'::regclass and a.attname='first_approved_by'),'the first approver reference is indexed');

-- 1 owner, 2 admin approver (inventory and finance approve), 3 admin counter (no approve), 4 owner of another workspace
insert into auth.users(id) select pg_temp.a(n) from generate_series(1,4) n;
insert into public.organizations(id,name,slug) values(pg_temp.a(10),'Synthetic second approval','synthetic-stocktake-768'),(pg_temp.a(11),'Synthetic other approval','synthetic-stocktake-other-768');
insert into public.memberships(org_id,user_id,role) values(pg_temp.a(10),pg_temp.a(1),'owner'),(pg_temp.a(10),pg_temp.a(2),'admin'),(pg_temp.a(10),pg_temp.a(3),'admin'),(pg_temp.a(11),pg_temp.a(4),'owner');
insert into public.org_settings(org_id) values(pg_temp.a(10)) on conflict do nothing;
delete from public.user_roles where org_id=pg_temp.a(10) and user_id in (pg_temp.a(2),pg_temp.a(3));
insert into public.roles(key,name_en,name_th,base_role,position,org_id) values
  ('custom_768a00000001','Synthetic stock approver','ผู้อนุมัติสต็อกทดสอบ','member',98,pg_temp.a(10)),
  ('custom_768a00000002','Synthetic counter','ผู้ตรวจนับทดสอบ','member',99,pg_temp.a(10));
insert into public.role_permissions(role_key,permission_key) values
  ('custom_768a00000001','inventory:access'),('custom_768a00000001','inventory:create'),('custom_768a00000001','inventory:edit'),('custom_768a00000001','inventory:approve'),
  ('custom_768a00000001','finance:access'),('custom_768a00000001','finance:create'),('custom_768a00000001','finance:edit'),('custom_768a00000001','finance:approve'),
  ('custom_768a00000002','inventory:access'),('custom_768a00000002','inventory:create'),('custom_768a00000002','inventory:edit');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.a(10),pg_temp.a(2),'custom_768a00000001'),(pg_temp.a(10),pg_temp.a(3),'custom_768a00000002');
insert into public.products(id,org_id,name,type,is_stockable,active,cost_satang) values(pg_temp.a(20),pg_temp.a(10),'Synthetic shelf goods','goods',true,true,100);
select set_config('test.main',(select id::text from public.warehouses where org_id=pg_temp.a(10) and is_default),true);

set local role authenticated;
select pg_temp.as_user(1);
select public.install_thai_sme_chart(pg_temp.a(10));
-- 20 units at 100 satang each
select public.adjust_stock(pg_temp.a(10),pg_temp.a(20),current_setting('test.main')::uuid,20,'Synthetic opening',pg_temp.a(90),100);

-- Off by default: one approver posts any variance
select is((select stocktake_approval_threshold_satang from public.org_settings where org_id=pg_temp.a(10)),null::bigint,'the threshold is off by default');
select pg_temp.open_session();
select pg_temp.count_of(20,10);
select public.transition_stocktake(pg_temp.a(10),current_setting('test.session')::uuid,'review');
select lives_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'without a threshold the owner posts a 1,000 satang loss alone');
select is((pg_temp.session()).loss_value_satang,1000::bigint,'the loss is valued at the average cost');
select is((pg_temp.session()).first_approved_by,null::uuid,'no first approval was needed');

-- Setting the threshold is an audited owner/admin command
select pg_temp.as_user(3);
select lives_ok(format('select public.set_stocktake_approval_threshold(%L,500)',pg_temp.a(10)),'an admin may set the threshold');
select pg_temp.as_user(4);
select throws_ok(format('select public.set_stocktake_approval_threshold(%L,1)',pg_temp.a(10)),'P0001','Only owners and admins may change the stocktake approval policy','another workspace cannot change it');
select pg_temp.as_user(1);
select throws_ok(format('select public.set_stocktake_approval_threshold(%L,-1)',pg_temp.a(10)),'P0001','Invalid stocktake approval threshold','a negative threshold is refused');
select lives_ok(format('select public.set_stocktake_approval_threshold(%L,500)',pg_temp.a(10)),'the owner sets a 500 satang threshold');
select is((select stocktake_approval_threshold_satang from public.org_settings where org_id=pg_temp.a(10)),500::bigint,'the threshold is stored');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.a(10) and entity='org_settings' and (meta->>'stocktakeApprovalThresholdSatang')::bigint=500),'the change is audited');

-- At the threshold one approver still posts: only values strictly above it need a second person
select pg_temp.open_session();
select pg_temp.count_of(20,5);
select public.transition_stocktake(pg_temp.a(10),current_setting('test.session')::uuid,'review');
select lives_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'a 500 satang variance at the threshold posts with one approver');

-- Above the threshold: first approval, then a different poster
select pg_temp.open_session();
select pg_temp.count_of(20,0);
select throws_ok(format('select public.approve_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'P0001','Submit the stocktake for review before approving','counting sessions are not approved');
select public.transition_stocktake(pg_temp.a(10),current_setting('test.session')::uuid,'review');
-- The remaining 5 units are worth 500 satang, at the threshold; lower it so this session is above.
select public.set_stocktake_approval_threshold(pg_temp.a(10),499);
select throws_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'P0001',
  'Variances worth 500 satang are above the second-approval threshold of 499 satang; record the first approval, then a different approver posts',
  'a lone approver cannot post a variance above the threshold');
select is((pg_temp.session()).status,'review','the session stays in review');
reset role;
select is((select count(*)::int from public.stock_moves where org_id=pg_temp.a(10) and source_id=current_setting('test.session')::uuid),0,'a refused posting writes no moves');
set local role authenticated;
select pg_temp.as_user(3);
select throws_ok(format('select public.approve_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'42501',null,'a counter without approve rights cannot give the first approval');
select pg_temp.as_user(1);
select lives_ok(format('select public.approve_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'the owner gives the first approval');
select lives_ok(format('select public.approve_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'approving again is harmless');
select is((pg_temp.session()).first_approved_by,pg_temp.a(1),'the first approver is recorded');
select throws_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'P0001',
  'A different approver must post this stocktake: you gave its first approval','the first approver cannot also post');

-- Reopening counting clears the approval, so it always covers the counts being posted
select public.transition_stocktake(pg_temp.a(10),current_setting('test.session')::uuid,'counting');
select is((pg_temp.session()).first_approved_by,null::uuid,'reopening clears the first approval');
select is((pg_temp.session()).first_approved_at,null::timestamptz,'reopening clears the first approval time');
select public.transition_stocktake(pg_temp.a(10),current_setting('test.session')::uuid,'review');
select pg_temp.as_user(2);
select throws_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'P0001',null,'the earlier approval no longer counts');
select lives_ok(format('select public.approve_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'the admin approver gives the first approval of the reviewed counts');
select pg_temp.as_user(1);
select throws_ok(format('select public.approve_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'P0001',
  'This stocktake already has its first approval; the second approver posts it','a second person posts instead of approving again');
select lives_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'a different approver posts');
select is((pg_temp.session()).status||' '||(pg_temp.session()).loss_value_satang||' '||((pg_temp.session()).first_approved_by=pg_temp.a(2))::text||' '||((pg_temp.session()).posted_by=pg_temp.a(1))::text,
  'posted 500 true true','the session keeps both approvers');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.a(10) and entity='stocktake' and entity_id=current_setting('test.session')::uuid
  and action='stocktake_posted' and meta->>'firstApprovedBy'=pg_temp.a(2)::text and (meta->>'thresholdSatang')::bigint=499),'the posting audit names the first approver');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.a(10) and entity='stocktake' and entity_id=current_setting('test.session')::uuid
  and action='stocktake_first_approved' and actor_id=pg_temp.a(2)),'the first approval is audited');

-- Closed sessions stay read-only, but removing the first approver's account still works
reset role;
select throws_ok(format('update public.stocktake_sessions set first_approved_by=%L where id=%L',pg_temp.a(3),current_setting('test.session')),'P0001','A closed stocktake is read-only','a closed first approval cannot be reassigned');
select lives_ok(format('update public.stocktake_sessions set first_approved_by=null where id=%L',current_setting('test.session')),'a removed account clears its first approval reference');

-- Tenant isolation
set local role authenticated;
select pg_temp.as_user(4);
select throws_ok(format('select public.approve_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'P0001','Only owners and admins may manage inventory','another workspace cannot approve');
select throws_ok(format('select public.approve_stocktake(%L,%L)',pg_temp.a(11),current_setting('test.session')),'P0001','Stocktake unavailable','a session of another workspace is not found');

-- Turning the threshold off restores the single-approver flow
select pg_temp.as_user(1);
select public.set_stocktake_approval_threshold(pg_temp.a(10),null);
select is((select stocktake_approval_threshold_satang from public.org_settings where org_id=pg_temp.a(10)),null::bigint,'the threshold can be turned off');
select public.adjust_stock(pg_temp.a(10),pg_temp.a(20),current_setting('test.main')::uuid,20,'Synthetic restock',pg_temp.a(91),100);
select pg_temp.open_session();
select pg_temp.count_of(20,0);
select public.transition_stocktake(pg_temp.a(10),current_setting('test.session')::uuid,'review');
select lives_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.session')),'with the threshold off the owner posts a large variance alone');

reset role;
select * from finish();
rollback;
