-- Run on a disposable migrated database. Fixtures and changes roll back.
begin;
do $$
declare
  org uuid := gen_random_uuid(); other_org uuid := gen_random_uuid();
  owner uuid := gen_random_uuid(); member uuid := gen_random_uuid();
  buyer uuid := gen_random_uuid(); bare uuid := gen_random_uuid();
  drafts uuid[] := array(select gen_random_uuid() from generate_series(1, 12));
  inv uuid; snap uuid; first_snap uuid; retry_key uuid := gen_random_uuid();
  ver integer; failed boolean; doc jsonb; candidate_branch text;
  yr text := extract(year from (now() at time zone 'Asia/Bangkok'))::text;
begin
  insert into auth.users(id) values(owner),(member);
  insert into public.organizations(id,name,slug) values
    (org,'Synthetic branch seller','branch-test-'||org),
    (other_org,'Synthetic other seller','branch-test-'||other_org);
  insert into public.memberships(org_id,user_id,role) values(org,owner,'owner'),(org,member,'member');
  insert into public.clients(id,org_id,name,billing_address,branch_code) values
    (buyer,org,'Synthetic buyer','Synthetic buyer address','00009'),
    (bare,org,'Synthetic walk-in',null,null);
  perform set_config('request.jwt.claim.sub',owner::text,true);
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner,'role','authenticated','aal','aal2')::text,true);
  set local role authenticated;
  perform public.update_tax_business_profile(org,'Synthetic seller','Synthetic head office','1111111111119',true,700,true,'Head office');
  perform public.save_org_branch(org,'00000','Head office',null,null,true);
  perform public.set_branch_abb_eligibility(org,'00000',true);
  perform public.save_org_branch(org,'00001','Synthetic branch','Synthetic branch address','SYNTHETIC-POS',true);
  perform public.set_branch_abb_eligibility(org,'00001',true);
  perform public.save_org_branch(org,'00002','Inactive branch',null,null,false);
  begin
    perform public.save_org_branch(org,'123','Invalid',null,null,true);
    raise exception 'Invalid branch unexpectedly accepted';
  exception when raise_exception then
    assert sqlerrm like 'Enter a 5-digit branch code%', sqlerrm;
  end;
  reset role;
  foreach inv in array drafts loop
    insert into public.invoices(id,org_id,client_id,number,prices_include_vat)
      values(inv,org,case when inv = drafts[5] then bare else buyer end,'DRAFT-'||inv,true);
    insert into public.invoice_items(org_id,invoice_id,description,unit_price_satang,tax_rate_bps)
      values(org,inv,'Synthetic priced line',10700,700);
  end loop;
  select version into ver from public.invoices where id=drafts[1];
  set local role authenticated;
  first_snap := public.issue_tax_invoice(org,drafts[1],ver,retry_key,'TX','00000');
  perform public.issue_tax_invoice(org,drafts[2],ver,gen_random_uuid(),'TX','00001');
  perform public.issue_tax_invoice(org,drafts[3],ver,gen_random_uuid(),'ABB','00000');
  snap := public.issue_tax_invoice(org,drafts[4],ver,gen_random_uuid(),'ABB','00001');
  assert public.issue_tax_invoice(org,drafts[1],ver,retry_key,'TX','00000') = first_snap, 'Retry must retain its original snapshot';
  begin
    perform public.issue_tax_invoice(org,drafts[1],ver,retry_key,'TX','00001');
    raise exception 'Branch conflict unexpectedly accepted';
  exception when raise_exception then
    assert sqlerrm = 'Idempotency conflict', sqlerrm;
  end;
  begin
    perform public.issue_tax_invoice(org,drafts[1],ver,retry_key,'ABB','00000');
    raise exception 'Type conflict unexpectedly accepted';
  exception when raise_exception then
    assert sqlerrm = 'Idempotency conflict', sqlerrm;
  end;
  reset role;
  assert (select array_agg(number order by number) from public.invoice_snapshots where org_id=org) =
    array['ABB-00000-'||yr||'-000001','ABB-00001-'||yr||'-000001','TX-00000-'||yr||'-000001','TX-00001-'||yr||'-000001'], 'Each branch and type must start independently';
  select snapshot into doc from public.invoice_snapshots where id=snap;
  assert doc->'seller'->>'address' = 'Synthetic branch address', 'Freeze branch address';
  assert doc->'taxInvoice'->>'posRegistrationNo' = 'SYNTHETIC-POS', 'Freeze POS registration';
  assert doc->'buyer'->>'branchCode' is null and doc->'buyer'->>'branchLabel' is null and doc->'buyer'->>'address' is null and doc->'buyer'->>'taxId' is null, 'ABB omits buyer tax fields';
  assert (select branch_code from public.invoices where id=drafts[4])='00001', 'Persist issued branch';
  assert (select snapshot->'buyer'->>'branchCode' from public.invoice_snapshots where id=first_snap)='00009', 'TX freezes buyer branch';
  set local role authenticated;
  perform public.save_org_branch(org,'00003','Synthetic Unicode branch',null,repeat('😀',40),true);
  perform public.set_branch_abb_eligibility(org,'00003',true);
  perform public.issue_tax_invoice(org,drafts[8],ver,gen_random_uuid(),'ABB','00003');
  reset role;
  assert (select snapshot->'taxInvoice'->>'posRegistrationNo' from public.invoice_snapshots where invoice_id=drafts[8])=repeat('😀',40), 'Freeze all 40 database-valid POS registration characters';
  set local role authenticated;
  perform public.save_org_branch(org,'00001','Changed branch','Changed address','CHANGED-POS',false);
  reset role;
  assert (select snapshot from public.invoice_snapshots where id=snap)=doc, 'Branch changes cannot alter frozen evidence';
  set local role authenticated;
  foreach candidate_branch in array array['00001','00002','99999'] loop
    begin
      perform public.issue_tax_invoice(org,drafts[6],ver,gen_random_uuid(),'TX',candidate_branch);
      raise exception 'Unavailable branch unexpectedly accepted';
    exception when raise_exception then
      assert sqlerrm like 'Branch % is inactive' or sqlerrm like 'Branch % is not registered%', sqlerrm;
    end;
  end loop;
  begin
    perform public.issue_tax_invoice(org,drafts[5],ver,gen_random_uuid(),'TX','00000');
    raise exception 'Missing buyer address unexpectedly accepted';
  exception when raise_exception then
    assert sqlerrm like 'Buyer address required%', sqlerrm;
  end;
  begin
    perform public.issue_tax_invoice(org,drafts[6],ver,gen_random_uuid(),'TX','00000');
    raise exception 'Synthetic failure after allocation';
  exception when raise_exception then
    assert sqlerrm = 'Synthetic failure after allocation', sqlerrm;
  end;
  snap := public.issue_tax_invoice(org,drafts[6],ver,gen_random_uuid(),'TX','00000');
  reset role;
  assert (select number from public.invoice_snapshots where id=snap)='TX-00000-'||yr||'-000002', 'Refusals and post-allocation rollback must not burn numbers';
  begin
    update public.invoices set branch_code='00009' where id=drafts[6];
    raise exception 'Frozen branch unexpectedly editable';
  exception when raise_exception then
    assert sqlerrm like 'Issued content is frozen%', sqlerrm;
  end;
  perform set_config('request.jwt.claim.sub',member::text,true);
  perform set_config('request.jwt.claims',jsonb_build_object('sub',member,'role','authenticated','aal','aal2')::text,true);
  set local role authenticated;
  begin
    perform public.save_org_branch(org,'00003','Unauthorized',null,null,true);
  perform public.set_branch_abb_eligibility(org,'00003',true);
    raise exception 'Member branch write unexpectedly accepted';
  exception when raise_exception then
    assert sqlerrm like 'Only owners and admins%', sqlerrm;
  end;
  begin
    perform public.issue_tax_invoice(org,drafts[7],ver,gen_random_uuid(),'ABB','00000');
    raise exception 'Member issuance unexpectedly accepted';
  exception when raise_exception then
    assert sqlerrm like 'Only staff may issue%', sqlerrm;
  end;
  assert not exists(select 1 from public.org_branches where org_id=other_org), 'Foreign branch data must be hidden';
  perform set_config('request.jwt.claim.sub',owner::text,true);
  perform set_config('request.jwt.claims',jsonb_build_object('sub',owner,'role','authenticated','aal','aal2')::text,true);
  begin
    perform public.save_org_branch(other_org,'00000','Unauthorized',null,null,true);
    raise exception 'Foreign branch write unexpectedly accepted';
  exception when raise_exception then
    assert sqlerrm like 'Only owners and admins%', sqlerrm;
  end;
  assert coalesce(current_setting('bbn.tax_doc_type',true),'')='', 'Clear transaction-local issuance mode';
  assert coalesce(current_setting('bbn.tax_branch_code',true),'')='', 'Clear transaction-local branch';
end $$;
rollback;
select 'branch_tax_invoices ok' as result;
