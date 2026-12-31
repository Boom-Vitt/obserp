-- One workspace where every pre-fetch record class has one record carrying the word zebrawood.
-- Users: 10 owner, 11 hr, 12 sales, 13 warehouse, 14 buyer, 15 plain member (default roles).
create function pg_temp.pf_id(n int) returns uuid language sql immutable as $$
  select ('c0990000-0000-4000-8000-' || lpad(n::text,12,'0'))::uuid
$$;
insert into public.organizations(id,name,slug) values (pg_temp.pf_id(1),'Prefetch test','prefetch-test');
insert into auth.users(id,email,email_confirmed_at) select pg_temp.pf_id(n),'pf'||n||'@synthetic.invalid',now() from generate_series(10,15) n;
insert into public.memberships(org_id,user_id,role) select pg_temp.pf_id(1),pg_temp.pf_id(n),
  (case when n = 10 then 'owner' else 'member' end)::public.role_enum from generate_series(10,15) n;
delete from public.user_roles where user_id in (select pg_temp.pf_id(n) from generate_series(11,14) n);
insert into public.user_roles(org_id,user_id,role_key) values
  (pg_temp.pf_id(1),pg_temp.pf_id(11),'hr'),(pg_temp.pf_id(1),pg_temp.pf_id(12),'sales'),
  (pg_temp.pf_id(1),pg_temp.pf_id(13),'warehouse'),(pg_temp.pf_id(1),pg_temp.pf_id(14),'buyer');
select set_config('request.jwt.claim.sub',pg_temp.pf_id(10)::text,true);
insert into public.clients(org_id,id,name) values (pg_temp.pf_id(1),pg_temp.pf_id(20),'Client-clientmark');
insert into public.deals(org_id,id,title,client_id,probability) values (pg_temp.pf_id(1),pg_temp.pf_id(21),'Deal-dealmark',pg_temp.pf_id(20),50);
insert into public.products(org_id,id,name,sku,is_stockable) values (pg_temp.pf_id(1),pg_temp.pf_id(22),'Product-productmark','SKU-PF-1',true);
insert into public.invoices(org_id,id,client_id,number) values (pg_temp.pf_id(1),pg_temp.pf_id(23),pg_temp.pf_id(20),'INV-PF-1');
insert into public.invoice_items(org_id,invoice_id,description) values (pg_temp.pf_id(1),pg_temp.pf_id(23),'zebrawood invoicemark');
insert into public.quotes(org_id,id,client_id,number) values (pg_temp.pf_id(1),pg_temp.pf_id(24),pg_temp.pf_id(20),'QT-PF-1');
insert into public.quote_items(org_id,quote_id,description) values (pg_temp.pf_id(1),pg_temp.pf_id(24),'zebrawood quotemark');
insert into public.vendors(org_id,id,name) values (pg_temp.pf_id(1),pg_temp.pf_id(25),'Vendor-PF');
insert into public.purchase_orders(org_id,id,number,vendor_id) values (pg_temp.pf_id(1),pg_temp.pf_id(26),'PO-PF-1',pg_temp.pf_id(25));
insert into public.purchase_order_items(org_id,purchase_order_id,description,quantity,unit_cost_satang) values (pg_temp.pf_id(1),pg_temp.pf_id(26),'zebrawood pomark',1,100);
insert into public.knowledge_notes(org_id,id,slug,title,body,author_id,updated_by) values
  (pg_temp.pf_id(1),pg_temp.pf_id(27),'pf-note','Note-notemark','zebrawood notemark',pg_temp.pf_id(10),pg_temp.pf_id(10));
-- Owner-only records for the tool path: private memory and OCR, an owner-audience article, a near-expiry lot.
insert into public.agent_memories(id,org_id,user_id,content) values (pg_temp.pf_id(28),pg_temp.pf_id(1),pg_temp.pf_id(10),'zebrawood memorymark');
insert into public.agent_ocr_results(id,org_id,user_id,result) values (pg_temp.pf_id(29),pg_temp.pf_id(1),pg_temp.pf_id(10),'{"filename":"ocrmark.pdf","raw_text":"zebrawood ocrmark"}');
insert into public.kb_articles(id,org_id,title,body,status,audience_roles) values (pg_temp.pf_id(30),pg_temp.pf_id(1),'Zebrawood kbmark','zebrawood kbmark policy','published',array['owner']);
insert into public.warehouses(org_id,id,code,name) values (pg_temp.pf_id(1),pg_temp.pf_id(31),'PF','PF warehouse');
insert into public.stock_lots(org_id,product_id,warehouse_id,lot_number,expiry_date,quantity) values
  (pg_temp.pf_id(1),pg_temp.pf_id(22),pg_temp.pf_id(31),'LOT-PF-60D',current_date+60,5),
  (pg_temp.pf_id(1),pg_temp.pf_id(22),pg_temp.pf_id(31),'LOT-PF-200D',current_date+200,5);
-- The inventory directory lists stock on hand, so the lots' product holds a balance in the warehouse.
insert into public.stock_balances(org_id,product_id,warehouse_id,quantity,average_cost) values (pg_temp.pf_id(1),pg_temp.pf_id(22),pg_temp.pf_id(31),10,0);
-- A finance number only finance roles may see through any tool (suite overview, observe tools).
update public.invoices set total_satang=987654321 where id=pg_temp.pf_id(23);
