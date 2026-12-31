-- Stocktake sessions (#309): snapshot rule, permissions, tenant isolation, one posting, locked period. Fake data only.
begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.a(n integer) returns uuid language sql immutable as $$select ('30900000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid$$;
create function pg_temp.as_user(n integer) returns text language sql as $$select set_config('request.jwt.claims',jsonb_build_object('sub',pg_temp.a(n),'role','authenticated','aal','aal1')::text,true)$$;
create function pg_temp.bkk_today() returns date language sql stable as $$select (now() at time zone 'Asia/Bangkok')::date$$;
create function pg_temp.on_hand(product integer) returns numeric language sql stable as $$
  select coalesce((select quantity from public.stock_balances where org_id=pg_temp.a(10) and product_id=pg_temp.a(product) and warehouse_id=current_setting('test.main')::uuid),0)$$;
create function pg_temp.line(product integer) returns public.stocktake_lines language sql stable as $$
  select * from public.stocktake_lines where session_id=current_setting('test.full')::uuid and product_id=pg_temp.a(product)$$;

-- Catalog, grants and classification
select is((select count(*)::int from pg_catalog.pg_attribute a where a.attrelid in ('public.stocktake_sessions'::regclass,'public.stocktake_lines'::regclass) and a.attnum>0 and not a.attisdropped
  and not exists(select 1 from public.privacy_classification p where p.table_name=a.attrelid::regclass::text and p.column_name=a.attname)),0,'every stocktake column is classified');
select ok(exists(select 1 from public.privacy_classification where table_name='journal_entries' and column_name='source_stocktake_id'),'the journal source column is classified');
select is(private.module_for_table('stocktake_sessions'),'inventory','sessions follow the inventory module');
select is(private.module_for_table('stocktake_lines'),'inventory','lines follow the inventory module');
select ok(not has_function_privilege('anon',f,'execute'),'anonymous cannot run '||f) from unnest(array[
  'public.start_stocktake(uuid,uuid,text,uuid[],text)','public.record_stocktake_count(uuid,uuid,uuid,numeric,text,text,bigint)',
  'public.transition_stocktake(uuid,uuid,text)','public.post_stocktake(uuid,uuid)']) f;
select ok(not has_table_privilege('authenticated','public.stocktake_sessions',p) and not has_table_privilege('authenticated','public.stocktake_lines',p),'members cannot '||p||' stocktake rows directly')
  from unnest(array['INSERT','UPDATE','DELETE']) p;

-- 1 owner, 2 admin counter (inventory create/edit, no approve), 3 member, 4 owner of another workspace,
-- 5 admin with inventory approve but only finance view
insert into auth.users(id) select pg_temp.a(n) from generate_series(1,5) n;
insert into public.organizations(id,name,slug) values(pg_temp.a(10),'Synthetic stocktake','synthetic-stocktake-309'),(pg_temp.a(11),'Synthetic other stock','synthetic-stocktake-other-309');
insert into public.memberships(org_id,user_id,role) values(pg_temp.a(10),pg_temp.a(1),'owner'),(pg_temp.a(10),pg_temp.a(2),'admin'),(pg_temp.a(10),pg_temp.a(3),'member'),
  (pg_temp.a(11),pg_temp.a(4),'owner'),(pg_temp.a(10),pg_temp.a(5),'admin');
insert into public.org_settings(org_id) values(pg_temp.a(10)) on conflict do nothing;
delete from public.user_roles where org_id=pg_temp.a(10) and user_id in (pg_temp.a(2),pg_temp.a(5));
insert into public.roles(key,name_en,name_th,base_role,position,org_id) values
  ('custom_309a00000001','Synthetic counter','ผู้ตรวจนับทดสอบ','member',98,pg_temp.a(10)),
  ('custom_309a00000002','Synthetic stock approver','ผู้อนุมัติสต็อกทดสอบ','member',99,pg_temp.a(10));
insert into public.role_permissions(role_key,permission_key) values
  ('custom_309a00000001','inventory:access'),('custom_309a00000001','inventory:create'),('custom_309a00000001','inventory:edit'),
  ('custom_309a00000002','inventory:access'),('custom_309a00000002','inventory:create'),('custom_309a00000002','inventory:edit'),('custom_309a00000002','inventory:approve'),
  ('custom_309a00000002','finance:access');
insert into public.user_roles(org_id,user_id,role_key) values(pg_temp.a(10),pg_temp.a(2),'custom_309a00000001'),(pg_temp.a(10),pg_temp.a(5),'custom_309a00000002');
-- 20 counted with a loss, 21 counted before a later sale, 22 found from zero, 23 inactive and empty, 24 a service, 25 another workspace
insert into public.products(id,org_id,name,type,is_stockable,active,cost_satang) values
  (pg_temp.a(20),pg_temp.a(10),'Synthetic counted goods','goods',true,true,100),
  (pg_temp.a(21),pg_temp.a(10),'Synthetic sold goods','goods',true,true,200),
  (pg_temp.a(22),pg_temp.a(10),'Synthetic found goods','goods',true,true,0),
  (pg_temp.a(23),pg_temp.a(10),'Synthetic retired goods','goods',true,false,0),
  (pg_temp.a(24),pg_temp.a(10),'Synthetic service','service',false,true,0),
  (pg_temp.a(25),pg_temp.a(11),'Synthetic other goods','goods',true,true,0);
select set_config('test.main',(select id::text from public.warehouses where org_id=pg_temp.a(10) and is_default),true);
select set_config('test.other_wh',(select id::text from public.warehouses where org_id=pg_temp.a(11) and is_default),true);

set local role authenticated;
select pg_temp.as_user(1);
select public.install_thai_sme_chart(pg_temp.a(10));
select is((select name_en||' '||kind||' '||statement_line from public.gl_accounts where org_id=pg_temp.a(10) and code='5110'),'Inventory count variance expense expense_cost_of_sales','the chart seed adds the count variance account');
select set_config('test.side',public.save_warehouse(pg_temp.a(10),null,'SIDE','Synthetic side store',null,false,true)::text,true);
select public.adjust_stock(pg_temp.a(10),pg_temp.a(20),current_setting('test.main')::uuid,10,'Synthetic opening',pg_temp.a(90),100);
select public.adjust_stock(pg_temp.a(10),pg_temp.a(21),current_setting('test.main')::uuid,5,'Synthetic opening',pg_temp.a(91),200);

-- Starting a session freezes the snapshot
select pg_temp.as_user(3);
select throws_ok(format('select public.start_stocktake(%L,%L,''full'')',pg_temp.a(10),current_setting('test.main')),'P0001','Only owners and admins may manage inventory','a member cannot start a stocktake');
select pg_temp.as_user(1);
select set_config('test.full',public.start_stocktake(pg_temp.a(10),current_setting('test.main')::uuid,'full',null,' Synthetic year-end count ')::text,true);
select is((select status||' '||kind||' '||(number like 'STK-%')::text||' '||note from public.stocktake_sessions where id=current_setting('test.full')::uuid),'counting full true Synthetic year-end count','a numbered full count opens');
select is((select array_agg(product_id order by product_id) from public.stocktake_lines where session_id=current_setting('test.full')::uuid),array[pg_temp.a(20),pg_temp.a(21),pg_temp.a(22)],
  'a full count covers active stockable products and skips retired empty ones and services');
select is((select snapshot_quantity from pg_temp.line(20)),10.000,'the snapshot freezes the on-hand quantity');
select is((select snapshot_sequence from pg_temp.line(20)),(select max(sequence) from public.stock_moves where org_id=pg_temp.a(10) and product_id=pg_temp.a(20)),'the snapshot records the last ledger sequence');
select throws_ok(format('select public.start_stocktake(%L,%L,''cycle'',array[%L]::uuid[])',pg_temp.a(10),current_setting('test.main'),pg_temp.a(22)),'P0001','This warehouse already has an open stocktake','one open stocktake per warehouse');
select throws_ok(format('select public.adjust_stock(%L,%L,%L,9,''Synthetic recount'',%L,null)',pg_temp.a(10),pg_temp.a(20),current_setting('test.main'),pg_temp.a(92)),'P0001',null,'a single-product count waits for the open stocktake');
select lives_ok(format('select public.adjust_stock(%L,%L,%L,1,''Synthetic side count'',%L,100)',pg_temp.a(10),pg_temp.a(20),current_setting('test.side'),pg_temp.a(93)),'other warehouses keep their single-product counts');

-- Movements during the count: a transfer before counting and a sale after counting create no false variance
select lives_ok(format('select public.transfer_stock(%L,%L,%L,%L,2,''Synthetic move during count'',%L)',pg_temp.a(10),pg_temp.a(20),current_setting('test.main'),current_setting('test.side'),pg_temp.a(94)),'stock moves while counting');
select pg_temp.as_user(2);
select lives_ok(format('select public.record_stocktake_count(%L,%L,%L,7,''damaged'',''Synthetic crushed box'')',pg_temp.a(10),current_setting('test.full'),pg_temp.a(20)),'an admin counter records a count');
select is((select moves_quantity||' '||expected_quantity||' '||variance_quantity from pg_temp.line(20)),'-2.000 8.000 -1.000','variance = counted - (snapshot + net moves after the snapshot)');
select lives_ok(format('select public.record_stocktake_count(%L,%L,%L,5,''count_error'')',pg_temp.a(10),current_setting('test.full'),pg_temp.a(21)),'the second product is counted');
reset role;
insert into public.stock_moves(org_id,product_id,warehouse_id,kind,quantity,unit_cost_satang,source_type,source_id,note,balance_after,average_cost_after)
  values(pg_temp.a(10),pg_temp.a(21),current_setting('test.main')::uuid,'delivery',1,0,'invoice',gen_random_uuid(),'Synthetic sale after the count',0,0);
set local role authenticated;
select is((select moves_quantity||' '||variance_quantity from pg_temp.line(21)),'0.000 0.000','a sale after the count is not a variance');
select throws_ok(format('select public.record_stocktake_count(%L,%L,%L,1,''count_error'')',pg_temp.a(10),current_setting('test.full'),pg_temp.a(24)),'P0001','This product is not on the stocktake','only snapshot products are counted');
select throws_ok(format('select public.record_stocktake_count(%L,%L,%L,1,''other'')',pg_temp.a(10),current_setting('test.full'),pg_temp.a(22)),'P0001','Describe the reason in the note','the other reason needs a note');
select throws_ok(format('select public.record_stocktake_count(%L,%L,%L,-1,''found'')',pg_temp.a(10),current_setting('test.full'),pg_temp.a(22)),'P0001','Enter a nonnegative count with at most three decimals','a negative count is refused');
select throws_ok(format('select public.record_stocktake_count(%L,%L,%L,1,''misplaced'')',pg_temp.a(10),current_setting('test.full'),pg_temp.a(22)),'P0001','Choose a reason code','unknown reason codes are refused');
select lives_ok(format('select public.record_stocktake_count(%L,%L,%L,3,''found'',null,150)',pg_temp.a(10),current_setting('test.full'),pg_temp.a(22)),'stock found from zero carries a unit cost');
select throws_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.full')),'42501',null,'a counter without approve cannot post');
select pg_temp.as_user(1);
select throws_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.full')),'P0001','Submit the stocktake for review before posting','counting sessions do not post');
select pg_temp.as_user(2);
select lives_ok(format('select public.transition_stocktake(%L,%L,''review'')',pg_temp.a(10),current_setting('test.full')),'the counter submits for review');
select throws_ok(format('select public.record_stocktake_count(%L,%L,%L,4,''found'',null,150)',pg_temp.a(10),current_setting('test.full'),pg_temp.a(22)),'P0001','Counting is closed for this stocktake','counts are frozen during review');

-- Approval needs inventory approve and the finance approval the journal guard checks
select pg_temp.as_user(5);
select throws_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.full')),'42501',null,'inventory approve without finance approve cannot post the journal');

-- A locked period refuses the whole posting
reset role;
update public.org_settings set lock_date=pg_temp.bkk_today() where org_id=pg_temp.a(10);
set local role authenticated;
select pg_temp.as_user(1);
select throws_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.full')),'P0001','Finance period is locked','a locked period refuses the posting');
select is((select status from public.stocktake_sessions where id=current_setting('test.full')::uuid),'review','the session stays in review');
reset role;
select is((select count(*)::int from public.stock_moves where org_id=pg_temp.a(10) and source_id=current_setting('test.full')::uuid),0,'nothing was posted into the locked period');
update public.org_settings set lock_date=pg_temp.bkk_today()-1 where org_id=pg_temp.a(10);
set local role authenticated;

-- Posting appends the variance moves and one balanced journal
select set_config('test.entry',public.post_stocktake(pg_temp.a(10),current_setting('test.full')::uuid)::text,true);
select is((select status||' '||gain_value_satang||' '||loss_value_satang||' '||(posted_by=pg_temp.a(1))::text from public.stocktake_sessions where id=current_setting('test.full')::uuid),'posted 450 100 true','the session records the approver and the posted values');
select is((select array_agg(kind::text||' '||quantity||' '||stock_value_satang order by kind) from public.stock_moves where org_id=pg_temp.a(10) and source_type='adjustment' and source_id=current_setting('test.full')::uuid),
  array['adjustment_in 3.000 450','adjustment_out 1.000 100'],'only nonzero variances post as adjustment moves');
select ok((select bool_and(m.note like 'Stocktake STK-%' and m.source_line_id=l.id) from public.stocktake_lines l join public.stock_moves m on m.id=l.posted_move_id where l.session_id=current_setting('test.full')::uuid),'each move carries the stocktake number, reason code and its line');
select is((select note from public.stock_moves where id=(select posted_move_id from pg_temp.line(20))),'Stocktake '||(select number from public.stocktake_sessions where id=current_setting('test.full')::uuid)||' · damaged · Synthetic crushed box','the move note keeps the reason code');
select is(pg_temp.on_hand(20)||' '||pg_temp.on_hand(21)||' '||pg_temp.on_hand(22),'7.000 4.000 3.000','balances become the count plus moves after the count');
select is((select entry_date from public.journal_entries where id=current_setting('test.entry')::uuid),pg_temp.bkk_today(),'the journal is dated on the posting day');
select is((select array_agg(account_code||' '||debit_satang||' '||credit_satang order by line_no) from public.journal_lines where entry_id=current_setting('test.entry')::uuid),
  array['1160 450 0','5110 0 450','5110 100 0','1160 0 100'],'gains and losses post to inventory and the count variance account');
select lives_ok('set constraints all immediate','the journal balances');
select ok(exists(select 1 from public.audit_log where org_id=pg_temp.a(10) and entity='stocktake' and entity_id=current_setting('test.full')::uuid and action='stocktake_posted' and (meta->>'gainSatang')::int=450),'the posting is audited');

-- A session posts once; closed sessions are read-only
select is(public.post_stocktake(pg_temp.a(10),current_setting('test.full')::uuid)::text,current_setting('test.entry'),'posting again returns the same journal');
select is((select count(*)::int from public.stock_moves where org_id=pg_temp.a(10) and source_id=current_setting('test.full')::uuid),2,'posting again adds no moves');
select is((select count(*)::int from public.journal_entries where org_id=pg_temp.a(10) and source_stocktake_id=current_setting('test.full')::uuid),1,'posting again adds no journal');
select throws_ok(format('select public.record_stocktake_count(%L,%L,%L,9,''found'',null,150)',pg_temp.a(10),current_setting('test.full'),pg_temp.a(22)),'P0001','Counting is closed for this stocktake','a posted session takes no counts');
select throws_ok(format('select public.transition_stocktake(%L,%L,''counting'')',pg_temp.a(10),current_setting('test.full')),'P0001','A closed stocktake is read-only','a posted session cannot reopen');
select throws_ok(format('select public.transition_stocktake(%L,%L,''cancelled'')',pg_temp.a(10),current_setting('test.full')),'P0001','A closed stocktake is read-only','a posted session cannot be cancelled');
reset role;
select throws_ok(format('update public.stocktake_sessions set note=''Changed'' where id=%L',current_setting('test.full')),'P0001','A closed stocktake is read-only','even the database owner cannot edit a posted session');
select throws_ok(format('update public.stocktake_lines set counted_quantity=1 where session_id=%L',current_setting('test.full')),'P0001','A closed stocktake is read-only','even the database owner cannot edit posted lines');
select throws_ok(format('delete from public.stocktake_sessions where id=%L',current_setting('test.full')),'P0001','Stocktakes are kept; cancel the stocktake instead','stocktakes are not deleted');
select lives_ok(format('update public.stocktake_lines set counted_by=null where session_id=%L',current_setting('test.full')),'a removed account clears its count references');
select lives_ok(format('update public.stocktake_sessions set posted_by=null where id=%L',current_setting('test.full')),'a removed account clears its approval reference');
select throws_ok(format('update public.stocktake_sessions set posted_by=%L where id=%L',pg_temp.a(2),current_setting('test.full')),'P0001','A closed stocktake is read-only','a closed approval cannot be reassigned');
set local role authenticated;
select lives_ok(format('select public.adjust_stock(%L,%L,%L,7,''Synthetic recount'',%L,null)',pg_temp.a(10),pg_temp.a(20),current_setting('test.main'),pg_temp.a(95)),'single-product counts resume after posting');

-- Cycle counts: chosen products only; raising stock from zero needs a unit cost; cancelling closes the session
select throws_ok(format('select public.start_stocktake(%L,%L,''cycle'')',pg_temp.a(10),current_setting('test.main')),'P0001','Choose 1 to 500 products for a cycle count','a cycle count needs products');
select throws_ok(format('select public.start_stocktake(%L,%L,''cycle'',array[%L,%L]::uuid[])',pg_temp.a(10),current_setting('test.main'),pg_temp.a(21),pg_temp.a(25)),'P0001','Choose stockable workspace products','another workspace product cannot be counted');
select throws_ok(format('select public.start_stocktake(%L,%L,''full'',array[%L]::uuid[])',pg_temp.a(10),current_setting('test.main'),pg_temp.a(21)),'P0001','A full count covers every stockable product','a full count takes no product list');
select set_config('test.cycle',public.start_stocktake(pg_temp.a(10),current_setting('test.main')::uuid,'cycle',array[pg_temp.a(23),pg_temp.a(23)])::text,true);
select is((select count(*)::int from public.stocktake_lines where session_id=current_setting('test.cycle')::uuid),1,'a cycle count snapshots each chosen product once');
select public.record_stocktake_count(pg_temp.a(10),current_setting('test.cycle')::uuid,pg_temp.a(23),2,'found');
select public.transition_stocktake(pg_temp.a(10),current_setting('test.cycle')::uuid,'review');
select throws_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.cycle')),'P0001','Unit cost required when raising stock from zero or below: Synthetic retired goods','raising stock from zero needs a unit cost');
select lives_ok(format('select public.transition_stocktake(%L,%L,''counting'')',pg_temp.a(10),current_setting('test.cycle')),'review reopens for recounting');
select lives_ok(format('select public.transition_stocktake(%L,%L,''cancelled'')',pg_temp.a(10),current_setting('test.cycle')),'an open stocktake can be cancelled');
select throws_ok(format('select public.record_stocktake_count(%L,%L,%L,2,''found'',null,10)',pg_temp.a(10),current_setting('test.cycle'),pg_temp.a(23)),'P0001','Counting is closed for this stocktake','a cancelled session takes no counts');
select is((select count(*)::int from public.stock_moves where org_id=pg_temp.a(10) and source_id=current_setting('test.cycle')::uuid),0,'a cancelled session posts nothing');
select is((select array_agg(action order by action) from public.audit_log where org_id=pg_temp.a(10) and entity='stocktake' and entity_id=current_setting('test.cycle')::uuid),
  array['stocktake_cancelled','stocktake_reopened','stocktake_started','stocktake_submitted'],'every step is audited');

-- Tenant isolation
select pg_temp.as_user(4);
select is((select count(*)::int from public.stocktake_sessions),0,'another workspace reads no sessions');
select is((select count(*)::int from public.stocktake_lines),0,'another workspace reads no lines');
select throws_ok(format('select public.record_stocktake_count(%L,%L,%L,1,''found'')',pg_temp.a(10),current_setting('test.full'),pg_temp.a(22)),'P0001','Only owners and admins may manage inventory','another workspace cannot count');
select throws_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(10),current_setting('test.full')),'P0001','Only owners and admins may manage inventory','another workspace cannot post');
select throws_ok(format('select public.start_stocktake(%L,%L,''full'')',pg_temp.a(11),current_setting('test.main')),'P0001','Active workspace warehouse required','a warehouse of another workspace cannot be counted');
select throws_ok(format('select public.post_stocktake(%L,%L)',pg_temp.a(11),current_setting('test.full')),'P0001','Stocktake unavailable','a session of another workspace is not found');

reset role;
select * from finish();
rollback;
