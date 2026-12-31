-- Access audit log for reads of personal data (issue #258). Synthetic accounts and contacts only.
begin;
set local statement_timeout = '120s';
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.da_id(n int) returns uuid language sql immutable as $$
  select ('da000000-0000-4000-8000-'||lpad(n::text,12,'0'))::uuid;
$$;
create function pg_temp.da_as(n int) returns void language sql as $$
  select set_config('request.jwt.claims',json_build_object('sub',pg_temp.da_id(n),'role','authenticated','aal','aal1')::text,true);
$$;
-- Access log rows of workspace A, as seen by the current role.
create function pg_temp.da_count(p_event text default null) returns bigint language sql as $$
  select count(*) from public.security_events
  where source='data_access' and org_id=pg_temp.da_id(10) and (p_event is null or event=p_event);
$$;

-- 1 = Example Admin (owner A), 2 = admin A, 3 = Example Sales 01 (member A), 4 = owner B.
insert into auth.users(id,email) values
  (pg_temp.da_id(1),'example.admin@example.test'),(pg_temp.da_id(2),'example.admin2@example.test'),
  (pg_temp.da_id(3),'example.sales01@example.test'),(pg_temp.da_id(4),'example.owner.b@example.test');
insert into public.organizations(id,name,slug) values
  (pg_temp.da_id(10),'Example Access A','example-access-a'),
  (pg_temp.da_id(11),'Example Access B','example-access-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.da_id(10),pg_temp.da_id(1),'owner'),(pg_temp.da_id(10),pg_temp.da_id(2),'admin'),
  (pg_temp.da_id(10),pg_temp.da_id(3),'member'),(pg_temp.da_id(11),pg_temp.da_id(4),'owner');
-- The sales job role reads customers; the base member role no longer does (item 184).
insert into public.user_roles(org_id,user_id,role_key) values (pg_temp.da_id(10),pg_temp.da_id(3),'sales');
insert into public.clients(id,org_id,name) values (pg_temp.da_id(20),pg_temp.da_id(10),'Example Client Co., Ltd.');
insert into public.contacts(id,org_id,client_id,name,email,phone) values
  (pg_temp.da_id(21),pg_temp.da_id(10),pg_temp.da_id(20),'Example Contact 01','contact01@example.test','555-0101'),
  (pg_temp.da_id(22),pg_temp.da_id(10),pg_temp.da_id(20),'Example Contact 02','contact02@example.test','555-0102');

-- ── Schema contract ─────────────────────────────────────────────────────────
select col_default_is('public','org_settings','data_access_log_scope','sensitive','the default scope is sensitive fields and exports');
select is((select count(*) from public.privacy_classification where table_name='org_settings' and column_name='data_access_log_scope'),1::bigint,'the scope column is classified');
select ok(not has_function_privilege('anon','public.record_data_access(uuid,text,text,text[],text[],text,integer)','execute'),'anonymous cannot record access');
select ok(not has_function_privilege('service_role','public.record_data_access(uuid,text,text,text[],text[],text,integer)','execute'),'service role cannot record access for someone else');
select ok(not has_function_privilege('anon','public.set_data_access_log_scope(uuid,text)','execute'),'anonymous cannot change the scope');
select ok(not has_function_privilege('anon','public.data_access_bulk_actors(uuid,integer,integer)','execute'),'anonymous cannot read the volume check');
select ok(not has_table_privilege('authenticated','public.security_events','INSERT'),'a session cannot insert access rows directly');

-- ── Default scope: reveals, exports and assistant reads; not detail views ───
set local role authenticated;
select pg_temp.da_as(3);
select is(public.record_data_access(pg_temp.da_id(10),'detail','client',array[pg_temp.da_id(20)::text],array['name','email','phone']),0,'a detail view is not logged under the default scope');
select is(public.record_data_access(pg_temp.da_id(10),'reveal','contact',array[pg_temp.da_id(21)::text],array['phone'],'customer_call'),1,'revealing a field writes one row');
select is(public.record_data_access(pg_temp.da_id(10),'export','contact',null,array['name','email','phone'],null,120),1,'an export writes one row');
select is(public.record_data_access(pg_temp.da_id(10),'assistant_read','contact',array[pg_temp.da_id(21)::text,pg_temp.da_id(22)::text,pg_temp.da_id(21)::text],array['name','email']),2,'an assistant read writes one row per distinct record');

-- Input is references only.
select throws_ok($$select public.record_data_access(pg_temp.da_id(10),'reveal','contact',array[pg_temp.da_id(21)::text],array['contact01@example.test'])$$,'22023',null,'a field value is refused where a field name belongs');
select throws_ok($$select public.record_data_access(pg_temp.da_id(10),'reveal','contact',array['Example Contact 01'])$$,'22023',null,'text with spaces is refused where a record id belongs');
select throws_ok($$select public.record_data_access(pg_temp.da_id(10),'reveal','contact',array['contact01@example.test'])$$,'22023',null,'an email address is refused where a record id belongs');
select throws_ok($$select public.record_data_access(pg_temp.da_id(10),'reveal','contact',array[pg_temp.da_id(21)::text],null,'Called the customer')$$,'22023',null,'free text is refused where a purpose code belongs');
select throws_ok($$select public.record_data_access(pg_temp.da_id(10),'reveal','Contact',array[pg_temp.da_id(21)::text])$$,'22023',null,'an invalid record type is refused');
select throws_ok($$select public.record_data_access(pg_temp.da_id(10),'list','contact',array[pg_temp.da_id(21)::text])$$,'22023',null,'an unknown view is refused');
select throws_ok($$select public.record_data_access(pg_temp.da_id(10),'reveal','contact',null)$$,'22023',null,'a record view needs a record id');
select throws_ok($$select public.record_data_access(pg_temp.da_id(10),'assistant_read','contact',(select array_agg(g::text) from generate_series(1,101) g))$$,'22023',null,'more than 100 records per call is refused');
select throws_ok($$select public.record_data_access(pg_temp.da_id(11),'reveal','contact',array[pg_temp.da_id(21)::text])$$,'42501',null,'a member cannot record access in another workspace');

-- A member cannot read, change or remove log rows.
select is(pg_temp.da_count(),0::bigint,'a member cannot read the access log');
select throws_ok($$update public.security_events set outcome='failure' where source='data_access'$$,'42501',null,'a member cannot update access rows');
select throws_ok($$delete from public.security_events where source='data_access'$$,'42501',null,'a member cannot delete access rows');
select throws_ok($$select public.set_data_access_log_scope(pg_temp.da_id(10),'off')$$,'42501',null,'a member cannot change the scope');
select is((select count(*) from public.data_access_bulk_actors(pg_temp.da_id(10),24,1)),0::bigint,'a member gets nothing from the volume check');

-- Another workspace cannot read them.
select pg_temp.da_as(4);
select is(pg_temp.da_count(),0::bigint,'another workspace cannot read the access log');
select is((select count(*) from public.data_access_bulk_actors(pg_temp.da_id(10),24,1)),0::bigint,'another workspace gets nothing from the volume check');
select throws_ok($$select public.set_data_access_log_scope(pg_temp.da_id(10),'off')$$,'42501',null,'another workspace cannot change the scope');

-- Owners and admins read them.
select pg_temp.da_as(2);
select is(pg_temp.da_count(),4::bigint,'an admin reads the access log');
select pg_temp.da_as(1);
select is(pg_temp.da_count('field_revealed'),1::bigint,'one reveal row');
select is(pg_temp.da_count('records_exported'),1::bigint,'one export row, not one per record');
select is(pg_temp.da_count('assistant_read'),2::bigint,'one assistant row per record');
select is(pg_temp.da_count('record_viewed'),0::bigint,'no detail row under the default scope');
select is((select count(*) from public.security_events where source='data_access' and org_id=pg_temp.da_id(10) and actor_id=pg_temp.da_id(3)),4::bigint,'every row names the reader');
select is((select target_id from public.security_events where source='data_access' and event='field_revealed'),pg_temp.da_id(21)::text,'the reveal row references the record');
select is((select meta from public.security_events where source='data_access' and event='field_revealed'),'{"fields":["phone"],"purpose":"customer_call"}'::jsonb,'the reveal row keeps field names and the purpose code');
select is((select meta from public.security_events where source='data_access' and event='records_exported'),'{"fields":["name","email","phone"],"records":120}'::jsonb,'the export row keeps the record count');
select is((select target_id from public.security_events where source='data_access' and event='records_exported'),null,'a multi-record export references no single record');
select ok(not exists(select 1 from public.security_events where source='data_access' and org_id=pg_temp.da_id(10)
  and (row_to_json(security_events)::text ~* 'Example Contact|contact0[12]@example\.test|555-010[12]')),'no personal data value is stored');
select throws_ok($$update public.security_events set outcome='failure' where source='data_access'$$,'42501',null,'an owner cannot update access rows');
select throws_ok($$delete from public.security_events where source='data_access'$$,'42501',null,'an owner cannot delete access rows');

-- ── Unusual volume ──────────────────────────────────────────────────────────
select is((select records from public.data_access_bulk_actors(pg_temp.da_id(10),24,100) where actor_id=pg_temp.da_id(3)),123::bigint,'the volume check counts exported records plus single reads');
select is((select count(*) from public.data_access_bulk_actors(pg_temp.da_id(10),24,124)),0::bigint,'below the threshold nothing is reported');

-- ── Scope setting ───────────────────────────────────────────────────────────
select throws_ok($$select public.set_data_access_log_scope(pg_temp.da_id(10),'everything')$$,'22023',null,'an unknown scope is refused');
select lives_ok($$select public.set_data_access_log_scope(pg_temp.da_id(10),'all')$$,'an owner widens the scope');
select lives_ok($$select public.set_data_access_log_scope(pg_temp.da_id(10),'all')$$,'saving the same scope again is a no-op');
select is(pg_temp.da_count('scope_changed'),1::bigint,'a scope change records exactly one event');
select is((select meta from public.security_events where source='data_access' and event='scope_changed'),'{"scope":"all","previous_scope":"sensitive"}'::jsonb,'the scope change keeps the previous scope');
select pg_temp.da_as(3);
select is(public.record_data_access(pg_temp.da_id(10),'detail','client',array[pg_temp.da_id(20)::text],array['name','email','phone'],null,2),1,'a detail view writes one row under scope all');
select pg_temp.da_as(1);
select is((select meta->>'records' from public.security_events where source='data_access' and event='record_viewed'),'2','the detail row counts the people shown, in one row');
select lives_ok($$select public.set_data_access_log_scope(pg_temp.da_id(10),'off')$$,'an owner turns logging off');
select is((select actor_id from public.security_events where source='data_access' and event='scope_changed' and meta->>'scope'='off'),pg_temp.da_id(1),'turning logging off names who did it');
select pg_temp.da_as(3);
select is(public.record_data_access(pg_temp.da_id(10),'export','contact',null,null,null,120),0,'nothing is logged when the scope is off');
select is(public.record_data_access(pg_temp.da_id(10),'assistant_read','contact',array[pg_temp.da_id(21)::text]),0,'assistant reads are not logged when the scope is off');
select pg_temp.da_as(1);
select is(pg_temp.da_count(),7::bigint,'the scope off calls added no row');
select lives_ok($$select public.set_data_access_log_scope(pg_temp.da_id(10),'sensitive')$$,'an owner restores the default scope');
reset role;

-- The guard refuses a change even for the table owner.
select throws_ok($$update public.security_events set outcome='failure' where source='data_access'$$,'42501','Security events are append-only','access rows are append-only');
select throws_ok($$delete from public.security_events where source='data_access'$$,'42501','Security events are append-only','access rows cannot be removed');

-- ── Overhead with 10,000 fake contacts ──────────────────────────────────────
-- A member session reads every contact in pages of 100 (the assistant reader's
-- page cap) and each page is logged. The bounds are generous; `diag` prints the
-- measured times.
select diag('Preparing 10,000 synthetic contacts for access-log performance checks');
insert into public.contacts(org_id,client_id,name,email,phone)
  select pg_temp.da_id(10),pg_temp.da_id(20),'Example Contact '||g,'contact'||g||'@example.test','555-'||lpad(g::text,7,'0')
  from generate_series(1,10000) g;
create temp table da_timing(step text primary key, ms numeric);
grant all on da_timing to authenticated;
set local role authenticated;
select pg_temp.da_as(3);
select diag('Paging and recording 10,002 synthetic contact reads');
do $$
declare started timestamptz; page_ids text[]; one_id text; cur refcursor;
  pages int := 0; read_ms numeric := 0; log_ms numeric := 0;
begin
  -- One ordered scan read 100 rows a page: keyset pages (id > last) get plans that RLS-check every remaining row per page.
  open cur for select id::text from public.contacts where org_id = pg_temp.da_id(10) order by id;
  loop
    started := clock_timestamp();
    page_ids := null;
    for i in 1..100 loop
      fetch cur into one_id;
      exit when not found;
      page_ids := array_append(page_ids, one_id);
    end loop;
    read_ms := read_ms + extract(epoch from clock_timestamp() - started) * 1000;
    exit when page_ids is null;
    started := clock_timestamp();
    perform public.record_data_access(pg_temp.da_id(10), 'assistant_read', 'contact', page_ids, array['name','email','phone']);
    log_ms := log_ms + extract(epoch from clock_timestamp() - started) * 1000;
    pages := pages + 1;
  end loop;
  insert into da_timing values ('pages', pages), ('read', read_ms), ('log', log_ms);
  started := clock_timestamp();
  perform public.record_data_access(pg_temp.da_id(10), 'export', 'contact', null, array['name','email','phone'], null, 10002);
  insert into da_timing values ('export', extract(epoch from clock_timestamp() - started) * 1000);
end $$;
select pg_temp.da_as(1);
select diag('Reviewing synthetic access events as the owner');
do $$
declare started timestamptz := clock_timestamp();
begin
  perform count(*) from public.security_events where org_id = pg_temp.da_id(10) and source = 'data_access' and target_id = pg_temp.da_id(21)::text;
  perform count(*) from (select 1 from public.security_events where org_id = pg_temp.da_id(10) and source = 'data_access' and actor_id = pg_temp.da_id(3) order by created_at desc limit 200) latest;
  perform * from public.data_access_bulk_actors(pg_temp.da_id(10), 24, 200);
  insert into da_timing values ('review', extract(epoch from clock_timestamp() - started) * 1000);
end $$;
select is(pg_temp.da_count('assistant_read'),10004::bigint,'reading 10,002 contacts wrote one row per record');
select is((select records from public.data_access_bulk_actors(pg_temp.da_id(10),24,200) where actor_id=pg_temp.da_id(3)),20128::bigint,'the bulk reader is reported');
reset role;
select diag(format('10,002 contacts in %s pages: read %s ms, access logging %s ms (%s ms per page); one export row %s ms; owner review queries %s ms',
  (select ms from da_timing where step='pages'), round((select ms from da_timing where step='read')), round((select ms from da_timing where step='log')),
  round((select ms from da_timing where step='log')/(select ms from da_timing where step='pages'), 1), round((select ms from da_timing where step='export'), 1),
  round((select ms from da_timing where step='review'), 1)));
select ok((select ms from da_timing where step='log') < 15000,'logging 10,000 record reads takes under 15 seconds in total');
select ok((select ms from da_timing where step='export') < 250,'logging an export of 10,000 records is one fast write');
select ok((select ms from da_timing where step='review') < 2000,'by-person, by-actor and volume queries stay fast with 10,000 rows');

select * from finish();
rollback;
