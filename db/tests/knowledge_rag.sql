begin;
create extension if not exists pgtap with schema extensions;
select no_plan();
create function pg_temp.k(n integer) returns uuid language sql immutable as $$
  select ('a6530100-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid;
$$;
-- Act as a member: JWT claims for the user, then the authenticated role.
create function pg_temp.act(n integer) returns void language plpgsql as $$
begin
  perform set_config('request.jwt.claims',json_build_object('role','authenticated','aal','aal2','sub',pg_temp.k(n))::text,true);
  set local role authenticated;
end $$;
-- What an indexer sends: the source reference, its current text hash and spans, never the text.
create function pg_temp.index_all(p_org uuid) returns integer language plpgsql as $$
declare c record; total integer := 0;
begin
  for c in select * from public.knowledge_index_candidates(p_org,50) loop
    insert into public.knowledge_chunks(org_id,source_kind,source_id,source_sha256,ordinal,span_start,span_end,embedding,embedding_model)
      values (p_org,c.source_kind,c.source_id,c.source_sha256,0,0,least(char_length(c.body),2000),
        array_fill(0.0625::real,array[256]),'stub:test-256');
    total := total+1;
  end loop;
  return total;
end $$;
grant execute on all functions in schema pg_temp to authenticated;

-- Workspace A: owner 1, member 2 (custom role) and member 4 (no assistant). Workspace B: owner 3.
insert into auth.users(id) values (pg_temp.k(1)),(pg_temp.k(2)),(pg_temp.k(3)),(pg_temp.k(4));
insert into public.organizations(id,name,slug) values
  (pg_temp.k(10),'Synthetic RAG workspace A','synthetic-rag-653-a'),(pg_temp.k(11),'Synthetic RAG workspace B','synthetic-rag-653-b');
insert into public.memberships(org_id,user_id,role) values
  (pg_temp.k(10),pg_temp.k(1),'owner'),(pg_temp.k(10),pg_temp.k(2),'member'),(pg_temp.k(10),pg_temp.k(4),'member'),(pg_temp.k(11),pg_temp.k(3),'owner');
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
  select 'custom_653000000001','Synthetic RAG reader','ผู้อ่านคลังความรู้ทดสอบ','member',max(position)+1,pg_temp.k(10) from public.roles;
insert into public.roles(key,name_en,name_th,base_role,position,org_id)
  select 'custom_653000000002','Synthetic notes only','บันทึกอย่างเดียวทดสอบ','member',max(position)+1,pg_temp.k(10) from public.roles;
insert into public.role_permissions(role_key,permission_key) values
  ('custom_653000000001','assistant:access'),('custom_653000000001','assistant:create'),
  ('custom_653000000001','notes:access'),('custom_653000000001','finance:access'),
  ('custom_653000000002','notes:access');
delete from public.user_roles where org_id=pg_temp.k(10) and user_id in (pg_temp.k(2),pg_temp.k(4));
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.k(10),pg_temp.k(2),'custom_653000000001'),(pg_temp.k(10),pg_temp.k(4),'custom_653000000002');

insert into public.clients(id,org_id,name) values (pg_temp.k(20),pg_temp.k(10),'ลูกค้าสังเคราะห์ A'),(pg_temp.k(21),pg_temp.k(11),'ลูกค้าสังเคราะห์ B');
insert into public.knowledge_notes(id,org_id,slug,title,body,kind,visibility,author_id,updated_by) values
  (pg_temp.k(30),pg_temp.k(10),'synthetic-delivery','นโยบายจัดส่ง','ลูกค้าสังเคราะห์ต้องการใบกำกับภาษีทางอีเมลทุกครั้ง','note','workspace',pg_temp.k(1),pg_temp.k(1)),
  (pg_temp.k(31),pg_temp.k(10),'synthetic-private','บันทึกส่วนตัว','แผนต่อรองส่วนตัวสำหรับเจ้าของเท่านั้น','note','private',pg_temp.k(1),pg_temp.k(1)),
  (pg_temp.k(32),pg_temp.k(11),'synthetic-tenant-b','บันทึกของบริษัทบี','ข้อมูลลับของบริษัทบีเรื่องใบกำกับภาษี','note','workspace',pg_temp.k(3),pg_temp.k(3));
insert into public.agent_memories(id,org_id,user_id,content,kind) values
  (pg_temp.k(40),pg_temp.k(10),pg_temp.k(1),'เจ้าของชอบสรุปใบกำกับภาษีเป็นภาษาไทย','preference');
insert into public.invoices(id,org_id,client_id,number,notes) values
  (pg_temp.k(50),pg_temp.k(10),pg_temp.k(20),'SYN-INV-653','ค่าบริการติดตั้งระบบจำลอง'),
  (pg_temp.k(51),pg_temp.k(11),pg_temp.k(21),'SYN-INV-B','ใบกำกับภาษีของบริษัทบี');
insert into public.invoice_items(org_id,invoice_id,description) values (pg_temp.k(10),pg_temp.k(50),'บริการจำลอง SYN-SERVICE');
-- An OCR result of a purchase-order attachment; fixture attachments are not needed for this check.
set local session_replication_role = replica;
insert into public.ocr_documents(id,org_id,record_type,record_id,attachment_id,raster_attachment_id,page,total_pages,source_sha256,raster_sha256,original_fields,confirmed_fields,field_meta,model,warnings,created_by,review_key)
  values (pg_temp.k(60),pg_temp.k(10),'purchase_order',pg_temp.k(61),pg_temp.k(62),pg_temp.k(63),1,1,repeat('a',64),repeat('b',64),
    '{"vendor":"ผู้ขายสังเคราะห์","taxId":"0000000000010","documentNumber":"SYN-BILL-653","lineItems":[{"description":"กระดาษจำลอง","quantity":1,"unitPriceSatang":100,"totalSatang":100}]}',
    '{}','{}','synthetic-ocr','[]',pg_temp.k(1),pg_temp.k(64));
set local session_replication_role = origin;

select ok(exists(select 1 from pg_catalog.pg_policy where polrelid='public.knowledge_chunks'::regclass and polname='workspace_sso_session'),'chunks carry the workspace SSO restriction');
select ok(not has_table_privilege('authenticated','public.knowledge_chunks','UPDATE') and not has_table_privilege('authenticated','public.knowledge_chunks','DELETE'),'members cannot rewrite or delete chunks directly');
select ok(has_column_privilege('authenticated','public.knowledge_chunks','embedding','UPDATE') and not has_column_privilege('authenticated','public.knowledge_chunks','content','UPDATE')
  and not has_column_privilege('authenticated','public.knowledge_chunks','source_id','UPDATE'),'members may re-embed a chunk but never change its text or source');
select ok(not has_column_privilege('authenticated','public.knowledge_chunks','content','INSERT'),'members cannot supply chunk text');

-- Owner A indexes everything they can read.
select pg_temp.act(1);
select is((select count(*)::integer from public.knowledge_index_candidates(pg_temp.k(10),50)),5,'owner sees five unindexed sources in A');
select is(pg_temp.index_all(pg_temp.k(10)),5,'owner indexes notes, memory, OCR and invoice');
select is((select count(*)::integer from public.knowledge_index_candidates(pg_temp.k(10),50)),0,'indexed sources are not candidates again');
select is((select content from public.knowledge_chunks where source_id=pg_temp.k(50)),
  E'Invoice / ใบแจ้งหนี้ SYN-INV-653\nค่าบริการติดตั้งระบบจำลอง\n- บริการจำลอง SYN-SERVICE','chunk text is copied from the canonical source');
select is((select module||' '||href from public.knowledge_chunks where source_id=pg_temp.k(50)),'finance /finance/invoices/'||pg_temp.k(50),'module and record link come from the source');
select is((select content from public.knowledge_chunks where source_id=pg_temp.k(60)),
  E'OCR / ผลสแกนเอกสาร\ndocumentNumber: SYN-BILL-653\nvendor: ผู้ขายสังเคราะห์\n- กระดาษจำลอง','OCR text keeps fields and line items but never the tax ID');
select is((select module||' '||href from public.knowledge_chunks where source_id=pg_temp.k(60)),'purchases /purchases/'||pg_temp.k(61),'OCR chunks link to their record under its module');
select throws_ok(format($$insert into public.knowledge_chunks(org_id,source_kind,source_id,source_sha256,ordinal,span_start,span_end) values (%L,'note',%L,%L,1,0,5)$$,
  pg_temp.k(10),pg_temp.k(30),repeat('0',64)),'40001',null,'a stale or forged source hash is rejected');
select throws_ok(format($$insert into public.knowledge_chunks(org_id,source_kind,source_id,source_sha256,ordinal,span_start,span_end) select %L,'note',%L,c.source_sha256,1,0,1999 from public.knowledge_chunks c where c.source_id=%L$$,
  pg_temp.k(10),pg_temp.k(30),pg_temp.k(30)),'22023',null,'a span outside the source text is rejected');
select throws_ok(format($$insert into public.knowledge_chunks(org_id,source_kind,source_id,source_sha256,ordinal,span_start,span_end) values (%L,'note',%L,%L,0,0,5)$$,
  pg_temp.k(10),pg_temp.k(32),repeat('0',64)),'42501',null,'a source in another workspace cannot be indexed');
select is((select count(*)::integer from public.knowledge_search(pg_temp.k(10),array['ใบกำกับภาษี']) where leg='lexical'),2,'Thai term matches the note and the memory');
select is((select source_id from public.knowledge_search(pg_temp.k(10),array['ติดตั้ง','syn-inv-653']) where leg='lexical' and rank=1),pg_temp.k(50),'the invoice ranks first for its code and Thai word');
select ok((select bool_and(leg='lexical' or source_kind is not null) from public.knowledge_search(pg_temp.k(10),array['ใบกำกับภาษี'],array_fill(0.0625::real,array[256]),'stub:test-256')),'hybrid search runs');
select is((select count(*)::integer from public.knowledge_search(pg_temp.k(10),array['ใบกำกับภาษี'],array_fill(0.0625::real,array[256]),'stub:test-256') where leg='vector'),
  case when public.knowledge_vector_available() then 5 else 0 end,'the vector leg runs when pgvector is installed');
select is((select count(*)::integer from public.knowledge_search(pg_temp.k(10),array['ใบกำกับภาษี'],array_fill(0.0625::real,array[256]),'other-model') where leg='vector'),0,'vectors of another embedding model are not compared');
reset role;

-- No cross-user leakage: member 2 has notes, finance and assistant, but not owner 1's private note or memory.
select pg_temp.act(2);
select is((select array_agg(source_kind order by source_kind) from public.knowledge_chunks),array['invoice','note'],'member reads only the shared note and the invoice');
select is((select count(*)::integer from public.knowledge_search(pg_temp.k(10),array['ส่วนตัว','สรุป'])),0,'member search cannot reach the private note or another member''s memory');
select is((select count(*)::integer from public.knowledge_index_candidates(pg_temp.k(10),50)),0,'member has nothing new to index');
-- Embedding backfill needs assistant:edit, reaches only chunks the member can read, and never their text.
select throws_ok($$update public.knowledge_chunks set embedding_model=embedding_model where source_id='a6530100-0000-4000-8000-000000000030'$$,'42501',null,'re-embedding needs assistant:edit');
reset role;
insert into public.role_permissions(role_key,permission_key) values ('custom_653000000001','assistant:edit');
select pg_temp.act(2);
with u as (update public.knowledge_chunks set embedding=array_fill(0.5::real,array[256]),embedding_model='stub:test-256' where source_id in (pg_temp.k(30),pg_temp.k(31)) returning source_id)
select is((select array_agg(source_id) from u),array[pg_temp.k(30)],'member re-embeds the shared note but not the private one');
select throws_ok($$update public.knowledge_chunks set content='forged' where source_id='a6530100-0000-4000-8000-000000000030'$$,'42501',null,'member cannot rewrite chunk text');
-- Module revocation: removing finance access hides invoice chunks at once.
reset role;
delete from public.role_permissions where role_key='custom_653000000001' and permission_key='finance:access';
select pg_temp.act(2);
select is((select array_agg(source_kind) from public.knowledge_chunks),array['note'],'revoking finance hides invoice chunks');
select is((select count(*)::integer from public.knowledge_search(pg_temp.k(10),array['syn-inv-653'])),0,'revoked module is not searchable');
reset role;
-- Without the assistant module there is no access to the index at all.
select pg_temp.act(4);
select is((select count(*)::integer from public.knowledge_chunks),0,'a member without the assistant module reads no chunks');
reset role;

-- No cross-tenant leakage: owner B sees nothing of A, even when naming A.
select pg_temp.act(3);
select is((select count(*)::integer from public.knowledge_chunks),0,'owner B reads no chunks of A');
select is((select count(*)::integer from public.knowledge_search(pg_temp.k(10),array['ใบกำกับภาษี'])),0,'owner B cannot search A');
select is((select count(*)::integer from public.knowledge_index_candidates(pg_temp.k(10),50)),0,'owner B gets no candidates of A');
select is(pg_temp.index_all(pg_temp.k(11)),2,'owner B indexes its own sources');
select is((select count(*)::integer from public.knowledge_search(pg_temp.k(11),array['ใบกำกับภาษี'])),2,'owner B finds only B sources');
reset role;

-- Changed and deleted sources: their chunks go away.
select pg_temp.act(1);
update public.invoice_items set description='บริการจำลองใหม่' where invoice_id=pg_temp.k(50);
select is((select count(*)::integer from public.knowledge_chunks where source_id=pg_temp.k(50)),0,'changing an item drops the invoice chunks');
select is(pg_temp.index_all(pg_temp.k(10)),1,'the changed invoice is a candidate again');
update public.knowledge_notes set body='นโยบายใหม่' where id=pg_temp.k(30);
select is((select count(*)::integer from public.knowledge_chunks where source_id=pg_temp.k(30)),0,'editing a note drops its chunks');
delete from public.agent_memories where id=pg_temp.k(40);
select is((select count(*)::integer from public.knowledge_chunks where source_id=pg_temp.k(40)),0,'deleting a memory deletes its chunks');
delete from public.knowledge_notes where id=pg_temp.k(31);
select is((select count(*)::integer from public.knowledge_chunks where source_id=pg_temp.k(31)),0,'deleting a note deletes its chunks');
select is((select count(*)::integer from public.knowledge_search(pg_temp.k(10),array['ส่วนตัว'])),0,'a deleted source is not retrievable');
reset role;

-- Without pgvector, the same hybrid call falls back to full text with no error.
drop extension if exists vector;
select pg_temp.act(1);
select ok(not public.knowledge_vector_available(),'pgvector is absent for the fallback check');
select lives_ok($$select * from public.knowledge_search('a6530100-0000-4000-8000-000000000010',array['ติดตั้ง'],array_fill(0.0625::real,array[256]),'stub:test-256')$$,'hybrid search without pgvector does not error');
select is((select count(*)::integer from public.knowledge_search(pg_temp.k(10),array['ติดตั้ง'],array_fill(0.0625::real,array[256]),'stub:test-256') where leg='vector'),0,'no vector leg without pgvector');
select is((select count(*)::integer from public.knowledge_search(pg_temp.k(10),array['ติดตั้ง'],array_fill(0.0625::real,array[256]),'stub:test-256') where leg='lexical'),1,'full text still answers');
reset role;
select * from finish();
rollback;
