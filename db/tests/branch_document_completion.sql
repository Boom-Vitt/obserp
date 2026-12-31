-- Synthetic fixtures only; the entire test rolls back.
begin;
do $$
declare
  org uuid:=gen_random_uuid(); owner uuid:=gen_random_uuid(); member uuid:=gen_random_uuid(); buyer uuid:=gen_random_uuid(); vendor uuid:=gen_random_uuid();
  drafts uuid[]:=array(select gen_random_uuid() from generate_series(1,6)); inv uuid; ver integer; snap uuid; token text; q uuid; po uuid; po2 uuid; exp uuid; cn uuid; stock uuid; cost uuid:=gen_random_uuid(); run uuid; wid uuid;
  yr integer:=extract(year from (now() at time zone 'Asia/Bangkok')); today date:=(now() at time zone 'Asia/Bangkok')::date;
  key uuid:=gen_random_uuid(); before_doc jsonb;
begin
  insert into auth.users(id) values(owner),(member);
  insert into public.organizations(id,name,slug) values(org,'Synthetic completion seller','completion-'||org);
  insert into public.memberships(org_id,user_id,role) values(org,owner,'owner'),(org,member,'member');
  insert into public.clients(id,org_id,name,billing_address) values(buyer,org,'Synthetic buyer','Synthetic address');
  insert into public.vendors(id,org_id,name) values(vendor,org,'Synthetic supplier');
  perform set_config('request.jwt.claim.sub',owner::text,true);
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner,'role','authenticated','aal','aal2')::text,true);
  set local role authenticated;
  perform public.update_tax_business_profile(org,'Synthetic seller','Synthetic seller address','1111111111119',true,700,true,'Head office');
  perform public.save_org_branch(org,'00000','Head office',null,null,true);
  perform public.save_org_branch(org,'00001','Synthetic branch','Synthetic branch address',null,true);
  reset role;
  foreach inv in array drafts loop
    insert into public.invoices(id,org_id,client_id,number,branch_code,prices_include_vat) values(inv,org,buyer,'DRAFT-'||inv,case when inv=drafts[2] then '00001' else '00000' end,true);
    insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang,tax_rate_bps) values(org,inv,'Synthetic line',10700,700);
  end loop;
  select version into ver from public.invoices where id=drafts[1];
  set local role authenticated;
  snap:=public.issue_invoice(org,drafts[1],ver,key);
  perform public.issue_invoice(org,drafts[2],ver,gen_random_uuid());
  begin
    perform public.issue_tax_invoice(org,drafts[3],ver,gen_random_uuid(),'ABB','00000');
    raise exception 'Unconfirmed ABB accepted';
  exception when raise_exception then assert sqlerrm like 'Confirm branch eligibility%',sqlerrm; end;
  perform public.set_branch_abb_eligibility(org,'00000',true);
  perform public.issue_tax_invoice(org,drafts[3],ver,gen_random_uuid(),'ABB','00000');
  token:=public.reserve_document_number(org,'quote',yr);
  assert token like 'DRAFT-QUO-%','Quote reservation must not consume a running number';
  insert into public.quotes(org_id,client_id,number) values(org,buyer,token) returning id into q;
  po:=public.create_purchase_order(org,vendor,today);
  exp:=public.create_expense_claim(org,'Synthetic expense');
  perform public.save_tax_invoice_template(org,'{"branch_code":"00001"}');
  po2:=public.create_purchase_order(org,vendor,today);
  perform public.create_expense_claim(org,'Synthetic branch expense');
  token:=public.reserve_document_number(org,'quote',yr);
  insert into public.quotes(org_id,client_id,number) values(org,buyer,token);
  reset role;
  insert into public.costs(id,org_id,category,amount_satang,incurred_on,vendor_id,purchase_order_id,purchase_cost_kind)
    values(cost,org,'other',10000,today,vendor,po2,'bill');
  set local role authenticated;
  wid:=public.record_purchase_withholding(org,cost,today,'pnd53','service_40_8',300);
  run:=public.run_vendor_payment(org,gen_random_uuid(),today,jsonb_build_array(jsonb_build_object('cost_id',cost)));
  perform public.save_tax_invoice_template(org,'{"branch_code":"00000"}');

  reset role;
  assert (select number from public.invoices where id=drafts[1])='INV-00000-'||yr||'-000001';
  assert (select number from public.invoices where id=drafts[2])='INV-00001-'||yr||'-000001';
  assert (select snapshot->'seller'->>'branchCode' from public.invoice_snapshots where id=snap)='00000';
  assert (select snapshot->'seller'->>'address' from public.invoice_snapshots where invoice_id=drafts[2])='Synthetic branch address';
  assert (select number from public.quotes where id=q)='QUO-00000-'||yr||'-000001';
  assert (select number from public.purchase_orders where id=po)='PO-00000-'||yr||'-000001';
  assert (select number from public.expense_claims where id=exp)='EXP-00000-'||yr||'-000001';
  assert (select number from public.purchase_orders where id=po2)='PO-00001-'||yr||'-000001';
  assert (select count(*) from public.expense_claims where org_id=org and number='EXP-00001-'||yr||'-000001')=1;
  assert (select count(*) from public.quotes where org_id=org and number='QUO-00001-'||yr||'-000001')=1;
  assert (select certificate_no from public.purchase_withholdings where id=wid)='WHT-00001-'||yr||'-000001';
  assert (select run_no from public.vendor_payment_runs where id=run)='PAY-00001-'||yr||'-000001';
  stock:=private.create_stock_document(org,'receipt',today,null,po2);
  assert (select number from public.stock_documents where id=stock)='GRN-00001-'||yr||'-000001';

  assert not exists(select 1 from public.document_counters where org_id=org and kind='QUO-00000' and value<>1);
  set local role authenticated;
  delete from public.quotes where id=q;
  reset role;
  assert exists(select 1 from public.audit_log where org_id=org and action='document_number_allocated' and meta->>'number'='QUO-00000-'||yr||'-000001'),'Deleted operational drafts retain their allocated-number evidence';

  begin
    perform private.allocate_branch_document_number(org,'INV',yr,'00000');
    raise exception 'Synthetic post-allocation failure';
  exception when raise_exception then assert sqlerrm='Synthetic post-allocation failure';end;
  set local role authenticated;
  perform public.issue_invoice(org,drafts[4],ver,gen_random_uuid());
  cn:=public.issue_credit_note(org,drafts[2],(select jsonb_agg(jsonb_build_object('invoice_item_id',id,'quantity',1)) from public.invoice_items where invoice_id=drafts[2]),'Synthetic correction',gen_random_uuid());
  reset role;
  assert (select number from public.invoices where id=drafts[4])='INV-00000-'||yr||'-000002','Rollback must not consume a number';
  assert (select number from public.credit_notes where id=cn)='CN-00001-'||yr||'-000001','Credit must inherit original branch';
  stock:=private.create_stock_document(org,'delivery',today,null,drafts[2]);
  assert (select number from public.stock_documents where id=stock)='DO-00001-'||yr||'-000001';
  select snapshot into before_doc from public.invoice_snapshots where id=snap;
  set local role authenticated;
  perform public.save_org_branch(org,'00000','Head office changed',null,null,false);
  assert public.issue_invoice(org,drafts[1],ver,key)=snap,'Retry must recover after branch deactivation';
  reset role;
  assert (select snapshot from public.invoice_snapshots where id=snap)=before_doc,'Historical evidence must remain immutable';
  perform set_config('request.jwt.claim.sub',member::text,true);
  perform set_config('request.jwt.claims',jsonb_build_object('sub',member,'role','authenticated','aal','aal2')::text,true);
  set local role authenticated;
  begin
    perform public.set_branch_abb_eligibility(org,'00001',true);
    raise exception 'Member eligibility write accepted';
  exception when raise_exception then assert sqlerrm like 'Only owners and admins%',sqlerrm;end;
  assert not has_function_privilege('authenticated','private.allocate_branch_document_number(uuid,text,integer,text,boolean)','execute');
  reset role;
end;
$$;
rollback;
