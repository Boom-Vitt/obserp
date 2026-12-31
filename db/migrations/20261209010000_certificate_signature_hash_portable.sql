-- Issuing a vendor withholding certificate (หนังสือรับรอง 50 ทวิ) failed on the
-- installed desktop app. The signature receipt check hashed the PNG with
-- extensions.digest(), which exists only where pgcrypto lives in an `extensions`
-- schema (Supabase). The desktop's Postgres installs pgcrypto in `public` and has
-- no `extensions` schema, so the statement raised "function extensions.digest(text,
-- unknown) does not exist" after the tax IDs had already been read. SHA-256 is part
-- of core PostgreSQL (pg_catalog.sha256, since version 11): same digest, no
-- extension and no schema dependency. Behaviour, signature, owner and grants are
-- unchanged; the body below is the definition from 20261202090000_protected_tax_ids.sql
-- with only that hash expression replaced.
CREATE OR REPLACE FUNCTION public.issue_vendor_payment_certificates(p_org_id uuid, p_run_id uuid, p_signer_name text, p_signature_png text, p_authorized boolean, p_other_descriptions jsonb DEFAULT '{}'::jsonb, p_validation_id uuid DEFAULT NULL::uuid)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare
  profile public.org_settings; item record; payer_tax text; payee_tax text; docs jsonb:='[]'; description text;
  png bytea; png_offset integer:=8; chunk_size bigint; chunk_type text; has_pixels boolean:=false; complete_png boolean:=false;
  issue_day date:=(now() at time zone 'Asia/Bangkok')::date; validated uuid;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may issue certificates'; end if;
  perform 1 from public.organizations where id=p_org_id for update;
  if not exists(select 1 from public.vendor_payment_runs where org_id=p_org_id and id=p_run_id) then raise exception 'Payment run unavailable'; end if;
  if exists(select 1 from public.vendor_payment_certificates where org_id=p_org_id and run_id=p_run_id) then return p_run_id; end if;
  if p_authorized is distinct from true then raise exception 'Confirm authority to use the signature'; end if;
  if p_signer_name is null or length(btrim(p_signer_name)) not between 1 and 200 then raise exception 'Signer name required'; end if;
  -- Only a bounded raster data URL can be embedded in the printable document.
  if p_signature_png is null or length(p_signature_png) not between 66 and 180000
    or p_signature_png !~ '^data:image/png;base64,[A-Za-z0-9+/]+={0,2}$' then raise exception 'Use a PNG signature up to 128 KiB'; end if;
  png:=decode(substring(p_signature_png from 23),'base64');
  if octet_length(png) not between 33 and 131072 or encode(substring(png from 1 for 8),'hex')<>'89504e470d0a1a0a'
    or encode(substring(png from 13 for 4),'hex')<>'49484452' then raise exception 'Invalid PNG signature'; end if;
  if get_byte(png,16)<>0 or get_byte(png,17)<>0 or get_byte(png,20)<>0 or get_byte(png,21)<>0
    or get_byte(png,18)*256+get_byte(png,19) not between 1 and 2048
    or get_byte(png,22)*256+get_byte(png,23) not between 1 and 2048 then raise exception 'Signature must fit within 2048 by 2048 pixels'; end if;
  -- SQL checks the complete bounded PNG envelope; the app also fully decodes pixels.
  while png_offset+12<=octet_length(png) loop
    chunk_size:=get_byte(png,png_offset)::bigint*16777216+get_byte(png,png_offset+1)*65536+get_byte(png,png_offset+2)*256+get_byte(png,png_offset+3);
    if chunk_size>octet_length(png)-png_offset-12 or (png_offset=8 and chunk_size<>13) then raise exception 'Invalid PNG signature'; end if;
    chunk_type:=encode(substring(png from png_offset+5 for 4),'hex');
    if chunk_type='6163544c' then raise exception 'Invalid PNG signature'; end if;
    if chunk_type='49444154' and chunk_size>0 then has_pixels:=true; end if;
    if chunk_type='49454e44' then
      complete_png:=chunk_size=0 and png_offset+12=octet_length(png) and has_pixels;
      exit;
    end if;
    png_offset:=png_offset+chunk_size::integer+12;
  end loop;
  if not complete_png then raise exception 'Invalid PNG signature'; end if;
  if p_other_descriptions is null or jsonb_typeof(p_other_descriptions)<>'object' then raise exception 'Invalid income descriptions'; end if;
  select * into profile from public.org_settings where org_id=p_org_id for share;
  payer_tax:=private.tax_id_for_issue(p_org_id,'org',p_org_id);
  if nullif(btrim(profile.legal_name),'') is null or nullif(btrim(profile.business_address),'') is null
    or payer_tax is null or payer_tax !~ '^[0-9]{13}$' then raise exception 'Complete the payer business name, address and 13-digit tax ID in Finance settings'; end if;
  for item in
    select i.vendor_name,i.vendor_id,i.vendor_tax_id,v.address,w.*
    from public.vendor_payment_run_items i
    join public.purchase_withholdings w on w.org_id=i.org_id and w.id=i.withholding_id
    join public.vendors v on v.org_id=i.org_id and v.id=i.vendor_id
    where i.org_id=p_org_id and i.run_id=p_run_id and w.cancelled_at is null
    order by i.position for share of w,v
  loop
    -- A run line keeps a historical full copy; newer lines hold a mask, so read the vendor's protected value.
    payee_tax:=case when btrim(item.vendor_tax_id) ~ '^[0-9]{13}$' then btrim(item.vendor_tax_id) else private.tax_id_for_issue(p_org_id,'vendor',item.vendor_id) end;
    if nullif(btrim(item.vendor_name),'') is null or nullif(btrim(item.address),'') is null
      or payee_tax is null or payee_tax !~ '^[0-9]{13}$' then raise exception 'Complete every payee address and 13-digit tax ID before issuance'; end if;
    if item.paid_on>issue_day then raise exception 'Withholding payment date must be today or earlier'; end if;
    description:=null;
    if item.income_type='other' then
      description:=btrim(p_other_descriptions->>item.id::text);
      if description is null or length(description) not between 1 and 200 then raise exception 'Describe other income for each withholding'; end if;
    end if;
    docs:=docs||jsonb_build_array(jsonb_build_object(
      'withholdingId',item.id,'reference',item.certificate_no,'paidOn',item.paid_on,
      'payerName',profile.legal_name,'payerAddress',profile.business_address,'payerTaxId',payer_tax,
      'payeeName',item.vendor_name,'payeeAddress',item.address,'payeeTaxId',payee_tax,
      'form',item.form,'incomeType',item.income_type,'otherDescription',description,
      'rateBps',item.rate_bps,'baseSatang',item.base_satang,'whtSatang',item.wht_satang));
  end loop;
  if jsonb_array_length(docs)=0 then raise exception 'No active withholding to certify'; end if;
  delete from public.vendor_signature_checks where id=p_validation_id and org_id=p_org_id and run_id=p_run_id
    and actor_id=auth.uid() and signature_sha256=encode(pg_catalog.sha256(convert_to(p_signature_png,'UTF8')),'hex')
    and created_at>now()-interval '5 minutes' returning id into validated;
  if validated is null then raise exception 'Signature must be validated by the server before issuance'; end if;
  insert into public.vendor_payment_certificates(run_id,org_id,issued_on,signer_name,signature_png,documents,created_by)
    values(p_run_id,p_org_id,issue_day,btrim(p_signer_name),p_signature_png,docs,auth.uid());
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'vendor_payment_run',p_run_id,'withholding_certificates_issued','Issued signed vendor withholding certificates',
      jsonb_build_object('count',jsonb_array_length(docs),'issuedOn',issue_day));
  return p_run_id;
end;
$function$;
