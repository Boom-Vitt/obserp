begin;
create extension if not exists pgtap with schema extensions;
select plan(1);
create function pg_temp.reject_pos_final_audit() returns trigger language plpgsql as $$
begin
  if new.action='pos_checked_out' and current_setting('test.pos_audit_failure',true)='on' then
    raise exception 'Synthetic final POS audit failure';
  end if;
  return new;
end $$;
create trigger issue536_pos_final_audit before insert on public.audit_log
  for each row execute function pg_temp.reject_pos_final_audit();
do $$
<<completion>>
declare
  org uuid := gen_random_uuid(); owner_id uuid := gen_random_uuid(); reviewer uuid := gen_random_uuid(); foreign_id uuid := gen_random_uuid(); member_id uuid := gen_random_uuid();
  empty_role text := 'custom_'||substr(replace(gen_random_uuid()::text,'-',''),1,12);
  buyer uuid := gen_random_uuid(); product_id uuid := gen_random_uuid(); service_id uuid := gen_random_uuid(); warehouse uuid;
  shift_id uuid := gen_random_uuid(); key uuid := gen_random_uuid(); pending_key uuid; bank_pending_key uuid := gen_random_uuid(); reject_key uuid; stale_key uuid; revoke_key uuid; missing_buyer uuid := gen_random_uuid(); missing_key uuid := gen_random_uuid(); debt_invoice uuid := gen_random_uuid();
  lines jsonb; result jsonb; replay jsonb; quote jsonb; report jsonb; refund jsonb; delivery uuid; returned_move uuid;
  one jsonb; invoice_id uuid; item_id uuid; claim public.payment_claims; failed boolean; before_count integer; before_payments integer; before_journals integer; total bigint;
begin
  insert into auth.users(id) values(owner_id),(reviewer),(foreign_id),(member_id);
  insert into public.organizations(id,name,slug) values(org,'Synthetic POS completion','pos-complete-' || org);
  insert into public.memberships(org_id,user_id,role) values(org,owner_id,'owner'),(org,reviewer,'admin'),(org,member_id,'member');
  insert into public.clients(id,org_id,name,member_code,credit_limit_satang,credit_policy)
    values(buyer,org,'Synthetic member','SYNTHETIC-001',0,'block');
  begin insert into public.clients(org_id,name,member_code) values(org,'Synthetic duplicate','SYNTHETIC-001'); failed:=false; exception when unique_violation then failed:=true; end;
  assert failed,'Member codes are unique within the workspace';
  begin update public.clients set member_code='invalid code' where id=buyer; failed:=false; exception when check_violation then failed:=true; end;
  assert failed,'Member code format is enforced in the database';
  insert into public.products(id,org_id,name,sku,barcode,type,unit,list_price_satang,tax_rate_bps,is_stockable,cost_satang)
    values(product_id,org,'Synthetic priced goods','SYNTHETIC-GOODS','SYNTHETIC-BARCODE','goods','piece',10700,700,true,2501),
      (service_id,org,'Synthetic service','SYNTHETIC-SERVICE',null,'service','unit',10000,0,false,0);
  select id into warehouse from public.warehouses where org_id=org and is_default;
  if warehouse is null then insert into public.warehouses(org_id,code,name,is_default) values(org,'SYNTHETIC','Synthetic store',true) returning id into warehouse; end if;
  insert into public.org_settings(org_id,legal_name,business_address,tax_id,tax_status,prices_include_vat,tax_invoice_template,allow_negative_stock)
    values(org,'Synthetic seller','Synthetic address','1111111111119','registered',true,'{"branch_code":"00000"}',false)
    on conflict(org_id) do update set legal_name=excluded.legal_name,business_address=excluded.business_address,tax_id=excluded.tax_id,tax_status='registered',prices_include_vat=true,tax_invoice_template=excluded.tax_invoice_template,allow_negative_stock=false;
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner_id,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  perform public.install_thai_sme_chart(org);
  perform public.save_org_branch(org,'00000','Synthetic head office',null,null,true);
  perform public.set_branch_abb_eligibility(org,'00000',true);
  perform public.adjust_stock(org,product_id,warehouse,20,'Synthetic opening stock',gen_random_uuid(),2501);
  reset role;
  insert into public.stock_moves(org_id,product_id,warehouse_id,kind,quantity,unit_cost_satang,source_type,source_id)
    values(org,product_id,warehouse,'receipt',20,2500,'purchase_order',gen_random_uuid());
  set local role authenticated;
  perform public.configure_pos_promptpay(org,'taxId','1111111111119','Synthetic registered recipient');
  perform public.open_pos_shift(org,shift_id,'Synthetic completion register',1000);
  lines:=jsonb_build_array(jsonb_build_object('product_id',product_id,'quantity',2,'discount_satang',536),jsonb_build_object('product_id',service_id,'quantity',1,'discount_satang',1000));
  -- VAT-inclusive goods20328 and service9000, less1046 gross bill discount, retain base27000 and VAT1282.
  total:=28282;
  perform set_config('bbn.defer_credit_check','off',true);
  quote:=public.quote_pos_promptpay(org,lines,1046,total);
  assert quote->>'payee'='taxId:1111111111119' and (quote->>'totalSatang')::bigint=total,'QR quote binds configured recipient and repriced amount';
  begin perform public.quote_pos_promptpay(org,lines,1046,1); failed:=false; exception when others then failed:=sqlerrm like 'Prices or tax settings changed%'; end;
  assert failed,'Stale QR total is refused';
  begin perform public.checkout_pos(org,gen_random_uuid(),buyer,lines,1046,total,total,shift_id,null,'promptpay',null,quote->>'payee'); failed:=false; exception when others then failed:=sqlerrm='Invalid checkout'; end;
  assert failed,'PromptPay requires bank reference';
  begin perform public.checkout_pos(org,gen_random_uuid(),buyer,lines,1046,total,total,shift_id,null,'promptpay','SYNTHETIC-WRONG-PAYEE','taxId:2222222222222'); failed:=false; exception when others then failed:=sqlerrm like 'PromptPay recipient changed%'; end;
  assert failed,'Confirmation for an old recipient is refused';
  result:=public.checkout_pos(org,key,buyer,lines,1046,total,total,shift_id,null,'promptpay','SYNTHETIC-BANK-001',quote->>'payee');
  assert current_setting('bbn.defer_credit_check',true)='off','Successful posting restores the prior credit context';
  replay:=public.checkout_pos(org,key,buyer,lines,1046,total,total,shift_id,null,'promptpay','synthetic-bank-001',quote->>'payee');
  assert result=replay and result->>'method'='promptpay' and (result->>'changeSatang')::bigint=0,'PromptPay checkout retries exactly once with normalized reference';
  begin perform public.checkout_pos(org,gen_random_uuid(),buyer,lines,1046,total,total,shift_id,null,'promptpay','synthetic-bank-001',quote->>'payee'); failed:=false; exception when unique_violation then failed:=true; end;
  assert failed,'An observed bank transaction cannot be reused for another sale';
  assert current_setting('bbn.defer_credit_check',true)='off','Failed posting restores the prior credit context';
  report:=public.pos_shift_report(org,shift_id);
  assert (report->>'expectedSatang')::bigint=1000 and (report->>'salesSatang')::bigint=total,'Bank receipts stay out of the cash drawer';
  reset role;
  invoice_id:=(result->>'invoiceId')::uuid;
  select id into item_id from public.invoice_items i where i.org_id=org and i.invoice_id=completion.invoice_id and i.product_id=completion.product_id;
  assert (select unit_price_satang=10164 from public.invoice_items where id=item_id),'Discounted effective unit price is frozen for returns';
  assert (select sum(debit_satang-credit_satang)=total from public.journal_lines where org_id=org and account_code='1120'),'PromptPay debits the bank account';
  assert not exists(select 1 from public.journal_lines where org_id=org and account_code='1110'),'PromptPay never debits cash';
  select id into delivery from public.stock_moves where org_id=org and source_id=invoice_id and kind::text='delivery';
  assert (select sum(l.debit_satang)=5001 from public.journal_lines l join public.journal_entries e on e.id=l.entry_id where e.org_id=org and e.source_stock_move_id=delivery and l.account_code='5100'),'COGS uses recorded moving-average stock value';
  assert (select bool_and(net=0) from (select sum(l.debit_satang-l.credit_satang) net from public.journal_lines l where org_id=org group by entry_id) balanced),'Every sale journal balances';
  one:=jsonb_build_array(jsonb_build_object('invoice_item_id',item_id,'quantity',1));
  set local role authenticated;
  total:=public.quote_pos_return(org,invoice_id,one);
  assert total=9801,'A one-unit return retains exact line and bill discount allocation';
  begin perform public.return_pos_sale(org,gen_random_uuid(),invoice_id,one,true,'Synthetic return',total); failed:=false; exception when others then failed:=sqlerrm like 'Confirm the bank refund%'; end;
  assert failed,'Bank refunds require explicit transfer evidence';
  key:=gen_random_uuid();
  refund:=public.return_pos_sale(org,key,invoice_id,one,true,'Synthetic return',total,'SYNTHETIC-REFUND-001');
  assert public.return_pos_sale(org,key,invoice_id,one,true,'Synthetic return',total,'SYNTHETIC-REFUND-001')=refund,'Bank refund replays without a second payout';
  begin perform public.return_pos_sale(org,gen_random_uuid(),invoice_id,one,true,'Synthetic duplicate refund',9802,'synthetic-refund-001'); failed:=false; exception when unique_violation then failed:=true; end;
  assert failed,'A bank refund reference cannot be reused for a second refund';
  report:=public.pos_shift_report(org,shift_id);
  assert (report->>'expectedSatang')::bigint=1000,'Bank refund stays out of the cash drawer';
  reset role;
  select id into returned_move from public.stock_moves where org_id=org and return_of_move_id=delivery;
  assert (select sum(l.debit_satang)=2501 from public.journal_lines l join public.journal_entries e on e.id=l.entry_id where e.source_stock_move_id=returned_move and l.account_code='1160'),'Restocked inventory reverses exact original COGS';
  assert (select sum(credit_satang)=total from public.journal_lines l join public.journal_entries e on e.id=l.entry_id where e.source_payment_id=(refund->>'refundPaymentId')::uuid and l.account_code='1120'),'Bank refund credits bank account';
  set local role authenticated;
  total:=public.quote_pos_return(org,invoice_id,one);
  assert total=9802,'Last-unit refund consumes the exact remaining discounted amount';
  refund:=public.return_pos_sale(org,gen_random_uuid(),invoice_id,one,true,'Synthetic second return',total,'SYNTHETIC-REFUND-002');
  reset role;
  assert (select sum(l.debit_satang)=5001 from public.journal_lines l join public.journal_entries e on e.id=l.entry_id
    join public.stock_moves m on m.id=e.source_stock_move_id where m.org_id=org and m.return_of_move_id=delivery and l.account_code='1160'), 'Fractional average cost returns restore2501then2500satang exactly';
  select count(*) into before_count from public.invoices where org_id=org;
  set local role authenticated;
  perform public.update_payment_review_policy(org,true);
  lines:=jsonb_build_array(jsonb_build_object('product_id',service_id,'quantity',1,'discount_satang',1000));
  pending_key:=gen_random_uuid();
  result:=public.checkout_pos(org,pending_key,buyer,lines,0,9000,10000,shift_id);
  quote:=public.quote_pos_promptpay(org,lines,0,9000);
  perform public.checkout_pos(org,bank_pending_key,buyer,lines,0,9000,9000,shift_id,null,'promptpay','SYNTHETIC-BANK-REVIEW',quote->>'payee');
  assert result->>'pendingReview'='true','Policy stages instead of bypassing separate reviewer';
  assert public.checkout_pos(org,pending_key,buyer,lines,0,9000,10000,shift_id)=result,'Uncertain staging retry finds original command';
  reset role;
  insert into public.pos_checkout_requests(org_id,key,actor_id,request,state,reviewed_by,created_at)
    select org,gen_random_uuid(),owner_id,jsonb_build_object('client',buyer,'total',9000),'posted',reviewer,now()+n*interval '1 second'
      from generate_series(1,101) n;
  set local role authenticated;
  assert exists(select 1 from jsonb_array_elements(public.list_pos_reviews(org)) r where (r->>'key')::uuid=pending_key)
    and exists(select 1 from jsonb_array_elements(public.list_pos_reviews(org)) r where (r->>'key')::uuid=bank_pending_key),'Pending reviews cannot be hidden by completed history';
  reset role;
  delete from public.pos_checkout_requests r where r.org_id=org and r.reviewed_by=reviewer and r.result is null;
  set local role authenticated;
  begin perform public.review_pos_checkout(org,pending_key,true); failed:=false; exception when others then failed:=sqlerrm like 'A different staff member%'; end;
  assert failed,'Cashier cannot self-approve even with owner capability';
  begin perform public.close_pos_shift(org,shift_id,1000); failed:=false; exception when others then failed:=sqlerrm like 'Resolve pending POS reviews%'; end;
  assert failed,'Drawer cannot close while a checkout awaits approval';
  reject_key:=gen_random_uuid();
  perform public.checkout_pos(org,reject_key,buyer,lines,0,9000,9000,shift_id);
  reset role;
  assert (select count(*)=before_count from public.invoices where org_id=org),'Staging does not issue invoices';
  assert (select count(*)=1 from public.pos_checkout_requests where org_id=org and state='posted'),'Staging creates no additional posted sale';
  perform set_config('request.jwt.claims',jsonb_build_object('sub',reviewer,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  assert public.review_pos_checkout(org,reject_key,false)->>'rejected'='true','Independent rejection completes without postings';
  assert public.review_pos_checkout(org,reject_key,false)->>'rejected'='true','Rejection replays safely';
  perform set_config('bbn.defer_credit_check','on',true);
  result:=public.review_pos_checkout(org,pending_key,true);
  assert current_setting('bbn.defer_credit_check',true)='on','Approval preserves an outer deferred credit context';
  perform set_config('bbn.defer_credit_check','off',true);
  assert result=public.review_pos_checkout(org,pending_key,true),'Independent approval posts only once';
  replay:=public.review_pos_checkout(org,bank_pending_key,true);
  assert replay->>'method'='promptpay' and replay=public.review_pos_checkout(org,bank_pending_key,true),'Zero-limit bank approval posts and replays once';
  reset role;
  assert (select count(*)=before_count+2 from public.invoices where org_id=org),'Only approved checkouts issue invoices';
  assert not exists(select 1 from public.credit_overrides where org_id=org),'Fully paid zero-limit sales need no credit override';
  assert not exists(select 1 from private.transaction_credit_checks where org_id=org),'Successful POS posting finalizes queued credit checks';
  select * into claim from public.payment_claims c where c.org_id=org and c.invoice_id=(result->>'invoiceId')::uuid;
  assert claim.submitted_by=owner_id and claim.reviewed_by=reviewer and claim.status='verified','Claim preserves actual cashier and independent reviewer';
  assert (select created_by=reviewer from public.journal_entries where org_id=org and source_payment_id=(result->>'paymentId')::uuid),'Journal attribution records actual reviewer';
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner_id,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  report:=public.pos_shift_report(org,shift_id);
  assert (report->>'expectedSatang')::bigint=10000,'Approved cash sale enters original cashier drawer';
  stale_key:=gen_random_uuid();
  perform public.checkout_pos(org,stale_key,buyer,lines,0,9000,9000,shift_id);
  reset role;
  update public.products set list_price_satang=10001 where id=service_id;
  perform set_config('request.jwt.claims',jsonb_build_object('sub',reviewer,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  begin perform public.review_pos_checkout(org,stale_key,true); failed:=false; exception when others then failed:=sqlerrm like 'Prices or tax settings changed%'; end;
  assert failed,'Review reprices the staged command before approval';
  perform public.review_pos_checkout(org,stale_key,false);
  reset role;
  update public.products set list_price_satang=10000 where id=service_id;
  insert into public.clients(id,org_id,name) values(missing_buyer,org,'Synthetic removable customer');
  perform set_config('request.jwt.claims',jsonb_build_object('sub',reviewer,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  perform public.checkout_pos(org,missing_key,missing_buyer,lines,0,9000,9000);
  reset role;
  delete from public.clients where id=missing_buyer and org_id=org;
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner_id,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  assert exists(select 1 from jsonb_array_elements(public.list_pos_reviews(org)) r where (r->>'key')::uuid=missing_key and r->'customer'='null'::jsonb),'Deleted customer does not hide a pending review';
  assert public.review_pos_checkout(org,missing_key,false)->>'rejected'='true','Orphaned pending checkout can be rejected without a sale';
  reset role;
  -- A staged admin cashier who loses access cannot be approved later.
  perform set_config('request.jwt.claims',jsonb_build_object('sub',reviewer,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  revoke_key:=gen_random_uuid();
  perform public.checkout_pos(org,revoke_key,buyer,lines,0,9000,9000);
  reset role;
  update public.memberships set deactivated_at=now() where org_id=org and user_id=reviewer;
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner_id,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  begin perform public.review_pos_checkout(org,revoke_key,true); failed:=false; exception when others then failed:=sqlerrm='Original cashier no longer has POS access'; end;
  assert failed,'Deactivated cashier cannot complete a staged sale';
  perform public.review_pos_checkout(org,revoke_key,false);
  reset role;
  -- Legacy deliveries did not post COGS. Their returns must not invent a reversal.
  update public.memberships set deactivated_at=null where org_id=org and user_id=reviewer;
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner_id,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  perform public.update_payment_review_policy(org,false);
  lines:=jsonb_build_array(jsonb_build_object('product_id',product_id,'quantity',1));
  result:=public.checkout_pos(org,gen_random_uuid(),buyer,lines,0,10700,10700,shift_id);
  reset role;
  invoice_id:=(result->>'invoiceId')::uuid;
  select m.id into delivery from public.stock_moves m where m.org_id=org and m.source_id=invoice_id and m.kind::text='delivery';
  delete from public.journal_entries where org_id=org and source_stock_move_id=delivery;
  select l.id into item_id from public.invoice_items l where l.org_id=org and l.invoice_id=completion.invoice_id;
  one:=jsonb_build_array(jsonb_build_object('invoice_item_id',item_id,'quantity',1));
  set local role authenticated;
  total:=public.quote_pos_return(org,invoice_id,one);
  perform public.return_pos_sale(org,gen_random_uuid(),invoice_id,one,true,'Synthetic legacy return',total);
  reset role;
  assert not exists(select 1 from public.journal_entries e join public.stock_moves m on m.org_id=e.org_id and m.id=e.source_stock_move_id
    where m.org_id=org and m.return_of_move_id=delivery),'Legacy POS return has no unmatched COGS reversal';
  perform set_config('request.jwt.claims',jsonb_build_object('sub',member_id,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  begin perform public.quote_pos_promptpay(org,lines,0,10700); failed:=false; exception when others then failed:=true; end;
  assert failed,'Ordinary member cannot quote a POS payment';
  begin perform public.pos_receipt_delivery(org,invoice_id); failed:=false; exception when others then failed:=true; end;
  assert failed,'Ordinary member cannot obtain receipt delivery evidence';
  reset role;
  perform set_config('request.jwt.claims',jsonb_build_object('sub',foreign_id,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  begin perform public.list_pos_reviews(org); failed:=false; exception when others then failed:=true; end;
  assert failed,'Foreign actor cannot read pending commands';
  begin perform public.review_pos_checkout(org,pending_key,true); failed:=false; exception when others then failed:=true; end;
  assert failed,'Foreign actor cannot approve or replay a sale';
  begin perform public.configure_pos_promptpay(org,'taxId','1111111111119','Synthetic foreign recipient'); failed:=false; exception when others then failed:=true; end;
  assert failed,'Foreign actor cannot replace payment recipient';
  reset role;
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner_id,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  select to_jsonb(configured) into one from public.read_pos_payment_settings(org) configured;
  assert one=jsonb_build_object('pos_promptpay_kind','taxId','pos_promptpay_proxy','1111111111119','pos_promptpay_name','Synthetic registered recipient'),'POS reader returns the configured recipient, not an empty default';
  begin perform pos_promptpay_kind,pos_promptpay_proxy,pos_promptpay_name from public.org_settings where org_id=org; failed:=false; exception when insufficient_privilege then failed:=true; end;
  assert failed,'Raw recipient SELECT stays denied even to the owner';
  begin update public.org_settings set pos_promptpay_name='Synthetic raw recipient' where org_id=org; failed:=false; exception when insufficient_privilege then failed:=true; end;
  assert failed,'Raw recipient UPDATE cannot bypass the audited configuration command';
  perform public.configure_pos_promptpay(org,'taxId','1111111111119','Synthetic updated recipient');
  assert (select pos_promptpay_name from public.read_pos_payment_settings(org))='Synthetic updated recipient','Existing recipient configuration command remains supported';
  reset role;
  delete from public.user_roles where org_id=org and user_id=member_id;
  insert into public.user_roles(org_id,user_id,role_key) values(org,member_id,'sales');
  perform set_config('request.jwt.claims',jsonb_build_object('sub',member_id,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  begin perform * from public.read_pos_payment_settings(org); failed:=false; exception when raise_exception then failed:=true; end;
  assert failed,'Sales roles cannot read the POS recipient';
  reset role;
  insert into public.roles(key,name_en,name_th,base_role,position,org_id)
    select empty_role,'Synthetic empty POS role','Synthetic empty POS role','member',max(position)+1,org from public.roles;
  delete from public.user_roles where org_id=org and user_id=reviewer;
  insert into public.user_roles(org_id,user_id,role_key) values(org,reviewer,empty_role);
  perform set_config('request.jwt.claims',jsonb_build_object('sub',reviewer,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  assert private.is_org_staff(org),'Empty-module test keeps its actual admin base role';
  begin perform * from public.read_pos_payment_settings(org); failed:=false; exception when raise_exception then failed:=true; end;
  assert failed,'An admin base role without the POS module set cannot read the recipient';
  reset role;
  perform set_config('request.jwt.claims',jsonb_build_object('sub',foreign_id,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  begin perform * from public.read_pos_payment_settings(org); failed:=false; exception when raise_exception then failed:=true; end;
  assert failed,'Foreign actors cannot read the POS recipient';
  reset role;
  insert into auth.mfa_factors(id,user_id,factor_type,status,created_at,updated_at,secret)
    values(gen_random_uuid(),owner_id,'totp','verified',now(),now(),'SYNTHETICPOSFACTOR');
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner_id,'aal','aal1','role','authenticated')::text,true);
  set local role authenticated;
  begin perform * from public.read_pos_payment_settings(org); failed:=false; exception when raise_exception then failed:=true; end;
  assert failed,'Enrolled AAL1 cannot read the POS recipient';
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner_id,'aal','aal2','role','authenticated')::text,true);
  assert (select pos_promptpay_name from public.read_pos_payment_settings(org))='Synthetic updated recipient','AAL2 restores authorized POS recipient access';
  reset role;
  assert not has_function_privilege('anon','public.read_pos_payment_settings(uuid)','execute')
    and not has_function_privilege('service_role','public.read_pos_payment_settings(uuid)','execute'),'POS recipient reader is an authenticated POS command only';
  assert not has_function_privilege('anon','public.review_pos_checkout(uuid,uuid,boolean)','execute')
    and not has_function_privilege('service_role','public.quote_pos_promptpay(uuid,jsonb,bigint,bigint)','execute')
    and not has_function_privilege('authenticated','private.post_pos_checkout(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,text,uuid,text,text)','execute'),'Only intended authenticated commands are exposed';

  select count(*) into before_count from public.invoices where org_id=org;
  select count(*) into before_payments from public.payments where org_id=org;
  select count(*) into before_journals from public.journal_entries where org_id=org;
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner_id,'aal','aal2','role','authenticated')::text,true);
  set local role authenticated;
  perform set_config('test.pos_audit_failure','on',true);
  begin perform public.checkout_pos(org,gen_random_uuid(),buyer,jsonb_build_array(jsonb_build_object('product_id',service_id,'quantity',1)),0,10000,10000,shift_id); failed:=false;
  exception when others then failed:=sqlerrm='Synthetic final POS audit failure'; end;
  perform set_config('test.pos_audit_failure','off',true);
  assert failed and current_setting('bbn.defer_credit_check',true)='off','A late posting failure restores credit context and propagates';
  reset role;
  assert (select count(*)=before_count from public.invoices where org_id=org)
    and (select count(*)=before_payments from public.payments where org_id=org)
    and (select count(*)=before_journals from public.journal_entries where org_id=org),'Late failure rolls back the verified sale and journals';

  set local role authenticated;
  update public.clients set credit_policy='warn' where id=buyer;
  insert into public.invoices(id,org_id,client_id,number,amount_satang)
    values(debt_invoice,org,buyer,'SYNTHETIC-OUTSTANDING',1);
  insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang)
    values(org,debt_invoice,'Synthetic unpaid service',1);
  perform public.issue_invoice(org,debt_invoice,(select version from public.invoices where id=debt_invoice),gen_random_uuid());
  update public.clients set credit_policy='block' where id=buyer;
  reset role;
  select count(*) into before_count from public.invoices where org_id=org;
  select count(*) into before_payments from public.payments where org_id=org;
  select count(*) into before_journals from public.journal_entries where org_id=org;
  set local role authenticated;
  begin perform public.checkout_pos(org,gen_random_uuid(),buyer,jsonb_build_array(jsonb_build_object('product_id',service_id,'quantity',1)),0,10000,10000,shift_id); failed:=false;
  exception when others then failed:=sqlerrm='Customer is on credit hold. An owner or admin must give an override reason.'; end;
  assert failed and current_setting('bbn.defer_credit_check',true)='off','Final POS credit check still rejects existing unpaid exposure';
  begin insert into public.invoices(org_id,client_id,number,amount_satang) values(org,buyer,'SYNTHETIC-CREDIT-REFUSAL',1); failed:=false;
  exception when others then failed:=sqlerrm='Customer is on credit hold. An owner or admin must give an override reason.'; end;
  assert failed,'Ordinary unpaid invoices remain blocked after POS rollback';
  reset role;
  assert (select count(*)=before_count from public.invoices where org_id=org)
    and (select count(*)=before_payments from public.payments where org_id=org)
    and (select count(*)=before_journals from public.journal_entries where org_id=org),'Credit refusal rolls back the paid POS transaction';
end $$;
select pass('POS completion: discounts, bank tender, COGS, review, replay and tenant permissions');
select * from finish();
rollback;
