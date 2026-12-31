-- Synthetic fixtures only; no existing organization is read or changed.
begin;
do $$
declare
  org uuid:=gen_random_uuid(); foreign_org uuid:=gen_random_uuid(); owner uuid:=gen_random_uuid(); member uuid:=gen_random_uuid(); foreign_owner uuid:=gen_random_uuid(); accountant uuid:=gen_random_uuid(); buyer uuid:=gen_random_uuid();
  drafts uuid[]:=array(select gen_random_uuid() from generate_series(1,3)); inv uuid; ver integer; snap uuid; num text; key uuid:=gen_random_uuid(); original jsonb; balance bigint;
  yr text:=extract(year from (now() at time zone 'Asia/Bangkok'))::text;
begin
  insert into auth.users(id) values(owner),(member),(foreign_owner),(accountant);
  insert into public.organizations(id,name,slug) values(org,'Synthetic replacement','replacement-'||org),(foreign_org,'Synthetic foreign','replacement-'||foreign_org);
  insert into public.memberships(org_id,user_id,role) values(org,owner,'owner'),(org,member,'member'),(foreign_org,foreign_owner,'owner'),(org,accountant,'accountant');
  insert into public.clients(id,org_id,name) values(buyer,org,'Synthetic retail buyer');
  perform set_config('request.jwt.claim.sub',owner::text,true);
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner,'role','authenticated','aal','aal2')::text,true);
  set local role authenticated;
  perform public.update_tax_business_profile(org,'Synthetic seller','Synthetic address','1111111111119',true,700,true,'Head office');
  perform public.save_org_branch(org,'00000','Head office',null,null,true);
  perform public.set_branch_abb_eligibility(org,'00000',true);
  reset role;
  foreach inv in array drafts loop
    insert into public.invoices(id,org_id,client_id,number,prices_include_vat) values(inv,org,buyer,'DRAFT-'||inv,true);
    insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang,tax_rate_bps) values(org,inv,'Synthetic line',10700,700);
  end loop;
  select version into ver from public.invoices where id=drafts[1];
  set local role authenticated;
  snap:=public.issue_tax_invoice(org,drafts[1],ver,gen_random_uuid(),'ABB','00000');
  perform public.issue_tax_invoice(org,drafts[2],ver,gen_random_uuid(),'ABB','00000');
  reset role;
  select snapshot into original from public.invoice_snapshots where id=snap;
  select amount_satang into balance from public.invoices where id=drafts[1];
  set local role authenticated;
  begin
    perform public.replace_abbreviated_tax_invoice(org,drafts[1],snap,key,'Synthetic full buyer','Synthetic full address',false,null,null);
    raise exception 'Missing retained original accepted';
  exception when raise_exception then assert sqlerrm like 'Confirm the cancelled original%',sqlerrm;end;
  begin
    perform public.replace_abbreviated_tax_invoice(org,drafts[1],snap,key,'Synthetic full buyer','',true,null,null);
    raise exception 'Missing buyer address accepted';
  exception when raise_exception then assert sqlerrm like 'Buyer name, address%',sqlerrm;end;
  begin
    perform public.replace_abbreviated_tax_invoice(org,drafts[1],snap,key,'Synthetic full buyer','Synthetic full address',true,'bad',null);
    raise exception 'Invalid buyer tax ID accepted';
  exception when raise_exception then assert sqlerrm like 'Buyer name, address%',sqlerrm;end;
  begin
    perform public.replace_abbreviated_tax_invoice(org,drafts[1],snap,key,'Synthetic full buyer','Synthetic full address',true,'1111111111119','00002');
    raise exception 'Synthetic failure after replacement';
  exception when raise_exception then assert sqlerrm='Synthetic failure after replacement';end;
  num:=public.replace_abbreviated_tax_invoice(org,drafts[1],snap,key,'Synthetic full buyer','Synthetic full address',true,'1111111111119','00002');
  assert num='TX-00000-'||yr||'-000001','Invalid commands and rollback cannot consume a TX number';
  reset role;
  assert (select count(*) from public.invoices where org_id=org)=3,'Full replacement keeps one sale';
  set local role authenticated;
  perform public.save_org_branch(org,'00000','Changed profile',null,null,false);
  assert public.replace_abbreviated_tax_invoice(org,drafts[1],snap,key,'Synthetic full buyer','Synthetic full address',true,'1111111111119','00002')=num;
  begin
    perform public.replace_abbreviated_tax_invoice(org,drafts[1],snap,key,'Changed buyer','Synthetic full address',true,'1111111111119','00002');
    raise exception 'Changed retry accepted';
  exception when raise_exception then assert sqlerrm='Idempotency conflict';end;
  reset role;
  assert (select snapshot from public.invoice_snapshots where id=snap)=original,'Original ABB evidence must remain byte-identical';
  assert (select count(*) from public.invoices where org_id=org)=3,'Replacement cannot create another sale';
  assert (select amount_satang from public.invoices where id=drafts[1])=balance,'Replacement cannot change receivable';
  assert not exists(select 1 from public.journal_entries where org_id=org),'Replacement cannot duplicate revenue or VAT journals';
  assert (select snapshot->'document'->>'issueDate' from public.invoice_tax_replacements where invoice_id=drafts[1])=original->'document'->>'issueDate','Replacement retains the original document date';
  assert (select snapshot->'seller' from public.invoice_tax_replacements where invoice_id=drafts[1])=original->'seller','Seller must come from original frozen branch';
  assert (select snapshot->'document'->>'totalSatang' from public.invoice_tax_replacements where invoice_id=drafts[1])=original->'document'->>'totalSatang';
  assert (select snapshot->'replaces'->>'number' from public.invoice_tax_replacements where invoice_id=drafts[1])=original->'document'->>'number';
  assert (select snapshot->'document'->>'notes' from public.invoice_tax_replacements where invoice_id=drafts[1]) like '%Replaces abbreviated tax invoice%';
  set local role authenticated;
  perform public.issue_credit_note(org,drafts[1],(select jsonb_agg(jsonb_build_object('invoice_item_id',id,'quantity',1)) from public.invoice_items where invoice_id=drafts[1]),'Synthetic full replacement return',gen_random_uuid());
  reset role;
  assert (select snapshot->>'originalNumber' from public.credit_notes where org_id=org)=num,'Later corrections reference the full TX';
  assert (select snapshot->'buyer'->>'name' from public.credit_notes where org_id=org)='Synthetic full buyer','Later corrections retain the full buyer';
  assert (select snapshot->>'originalAbbreviatedNumber' from public.credit_notes where org_id=org)=original->'document'->>'number','Later corrections retain ABB lineage';
  begin
    update public.invoice_tax_replacements set number='Changed' where org_id=org;
    raise exception 'Replacement changed';
  exception when raise_exception then assert sqlerrm='Full tax invoice replacements are immutable';end;
  perform set_config('request.jwt.claim.sub',member::text,true);
  perform set_config('request.jwt.claims',jsonb_build_object('sub',member,'role','authenticated','aal','aal2')::text,true);
  set local role authenticated;
  begin
    perform public.replace_abbreviated_tax_invoice(org,drafts[1],snap,key,'Synthetic full buyer','Synthetic full address',true,'1111111111119','00002');
    raise exception 'Member replacement accepted';
  exception when raise_exception then assert sqlerrm like 'Only staff%',sqlerrm;end;
  assert not exists(select 1 from public.invoice_tax_replacements where org_id=foreign_org),'Foreign documents are hidden';
  assert not has_table_privilege('authenticated','public.invoice_tax_replacements','insert');
  reset role;
  perform set_config('request.jwt.claim.sub',accountant::text,true);
  perform set_config('request.jwt.claims',jsonb_build_object('sub',accountant,'role','authenticated','aal','aal2')::text,true);
  set local role authenticated;
  perform public.replace_abbreviated_tax_invoice(org,drafts[2],(select issued_snapshot_id from public.invoices where id=drafts[2]),gen_random_uuid(),'Synthetic accountant buyer','Synthetic buyer address',true,null,null);
  assert (select count(*) from public.invoice_tax_replacements where org_id=org)=2,'Accountants can issue a full replacement';
  reset role;
  perform set_config('request.jwt.claim.sub',foreign_owner::text,true);
  perform set_config('request.jwt.claims',jsonb_build_object('sub',foreign_owner,'role','authenticated','aal','aal2')::text,true);
  set local role authenticated;
  assert not exists(select 1 from public.invoice_tax_replacements where org_id=org),'Another workspace cannot read an existing replacement';
  reset role;
end;
$$;
rollback;
