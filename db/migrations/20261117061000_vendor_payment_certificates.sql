-- Issue one immutable signed certificate batch per payment run. Payment and issuance
-- share the organization lock with withholding cancellation, so retries cannot race.
create table public.vendor_payment_certificates (
  run_id uuid primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  issued_on date not null check(isfinite(issued_on)),
  signer_name text not null,
  signature_png text not null,
  documents jsonb not null check(jsonb_typeof(documents)='array' and jsonb_array_length(documents) between 1 and 500),
  created_by uuid not null,
  created_at timestamptz not null default now(),
  foreign key(org_id,run_id) references public.vendor_payment_runs(org_id,id)
);
create index vendor_payment_certificates_org_run_idx on public.vendor_payment_certificates(org_id,run_id);
alter table public.vendor_payment_certificates enable row level security;
alter table public.vendor_payment_certificates force row level security;
revoke all on public.vendor_payment_certificates from public,anon,authenticated;
grant select on public.vendor_payment_certificates to authenticated;
create policy staff_read on public.vendor_payment_certificates for select to authenticated using(private.is_org_staff(org_id));

-- A server-only receipt proves the native decoder accepted these exact bytes.
create table public.vendor_signature_checks (
  id uuid primary key,
  org_id uuid not null,
  run_id uuid not null,
  actor_id uuid not null,
  signature_sha256 text not null check(signature_sha256 ~ '^[0-9a-f]{64}$'),
  created_at timestamptz not null default now(),
  foreign key(org_id,run_id) references public.vendor_payment_runs(org_id,id) on delete cascade
);
create index vendor_signature_checks_run_idx on public.vendor_signature_checks(org_id,run_id);
alter table public.vendor_signature_checks enable row level security;
alter table public.vendor_signature_checks force row level security;
revoke all on public.vendor_signature_checks from public,anon,authenticated,service_role;
grant select,insert,delete on public.vendor_signature_checks to service_role;

create function public.issue_vendor_payment_certificates(
  p_org_id uuid, p_run_id uuid, p_signer_name text, p_signature_png text,
  p_authorized boolean, p_other_descriptions jsonb default '{}'::jsonb, p_validation_id uuid default null
) returns uuid language plpgsql security definer set search_path='' as $$
declare
  profile public.org_settings; item record; docs jsonb:='[]'; description text;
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
  if nullif(btrim(profile.legal_name),'') is null or nullif(btrim(profile.business_address),'') is null
    or profile.tax_id is null or profile.tax_id !~ '^[0-9]{13}$' then raise exception 'Complete the payer business name, address and 13-digit tax ID in Finance settings'; end if;
  for item in
    select i.vendor_name,coalesce(nullif(btrim(i.vendor_tax_id),''),v.tax_id) as vendor_tax_id,v.address,w.*
    from public.vendor_payment_run_items i
    join public.purchase_withholdings w on w.org_id=i.org_id and w.id=i.withholding_id
    join public.vendors v on v.org_id=i.org_id and v.id=i.vendor_id
    where i.org_id=p_org_id and i.run_id=p_run_id and w.cancelled_at is null
    order by i.position for share of w,v
  loop
    if nullif(btrim(item.vendor_name),'') is null or nullif(btrim(item.address),'') is null
      or item.vendor_tax_id is null or item.vendor_tax_id !~ '^[0-9]{13}$' then raise exception 'Complete every payee address and 13-digit tax ID before issuance'; end if;
    if item.paid_on>issue_day then raise exception 'Withholding payment date must be today or earlier'; end if;
    description:=null;
    if item.income_type='other' then
      description:=btrim(p_other_descriptions->>item.id::text);
      if description is null or length(description) not between 1 and 200 then raise exception 'Describe other income for each withholding'; end if;
    end if;
    docs:=docs||jsonb_build_array(jsonb_build_object(
      'withholdingId',item.id,'reference',item.certificate_no,'paidOn',item.paid_on,
      'payerName',profile.legal_name,'payerAddress',profile.business_address,'payerTaxId',profile.tax_id,
      'payeeName',item.vendor_name,'payeeAddress',item.address,'payeeTaxId',item.vendor_tax_id,
      'form',item.form,'incomeType',item.income_type,'otherDescription',description,
      'rateBps',item.rate_bps,'baseSatang',item.base_satang,'whtSatang',item.wht_satang));
  end loop;
  if jsonb_array_length(docs)=0 then raise exception 'No active withholding to certify'; end if;
  delete from public.vendor_signature_checks where id=p_validation_id and org_id=p_org_id and run_id=p_run_id
    and actor_id=auth.uid() and signature_sha256=encode(extensions.digest(p_signature_png,'sha256'),'hex')
    and created_at>now()-interval '5 minutes' returning id into validated;
  if validated is null then raise exception 'Signature must be validated by the server before issuance'; end if;
  insert into public.vendor_payment_certificates(run_id,org_id,issued_on,signer_name,signature_png,documents,created_by)
    values(p_run_id,p_org_id,issue_day,btrim(p_signer_name),p_signature_png,docs,auth.uid());
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'vendor_payment_run',p_run_id,'withholding_certificates_issued','Issued signed vendor withholding certificates',
      jsonb_build_object('count',jsonb_array_length(docs),'issuedOn',issue_day));
  return p_run_id;
end;
$$;
revoke all on function public.issue_vendor_payment_certificates(uuid,uuid,text,text,boolean,jsonb,uuid) from public,anon,service_role;
grant execute on function public.issue_vendor_payment_certificates(uuid,uuid,text,text,boolean,jsonb,uuid) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'vendor_payment_certificates',a.attname,
  case when a.attname in ('signer_name','signature_png','documents','created_by') then 'personal' else 'internal' end,'unverified',true
from pg_catalog.pg_attribute a where a.attrelid='public.vendor_payment_certificates'::regclass and a.attnum>0 and not a.attisdropped;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'vendor_signature_checks',a.attname,case when a.attname in ('actor_id','signature_sha256') then 'personal' else 'internal' end,'unverified',true
from pg_catalog.pg_attribute a where a.attrelid='public.vendor_signature_checks'::regclass and a.attnum>0 and not a.attisdropped;
