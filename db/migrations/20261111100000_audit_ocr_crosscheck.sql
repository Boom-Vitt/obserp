create table public.ocr_documents (
  id uuid primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  record_type public.record_type not null check (record_type::text in ('expense_claim','purchase_order')),
  record_id uuid not null,
  attachment_id uuid not null,
  raster_attachment_id uuid not null,
  page integer not null check (page between 1 and 12),
  total_pages integer not null check (total_pages between page and 12),
  source_sha256 text not null check (source_sha256 ~ '^[0-9a-f]{64}$'),
  raster_sha256 text not null check (raster_sha256 ~ '^[0-9a-f]{64}$'),
  original_fields jsonb not null check (jsonb_typeof(original_fields)='object' and octet_length(original_fields::text)<=65536),
  confirmed_fields jsonb not null check (jsonb_typeof(confirmed_fields)='object' and octet_length(confirmed_fields::text)<=65536),
  field_meta jsonb not null check (jsonb_typeof(field_meta)='object' and octet_length(field_meta::text)<=16384),
  model text not null check (length(btrim(model)) between 1 and 100),
  warnings jsonb not null check (jsonb_typeof(warnings)='array' and jsonb_array_length(warnings)<=100 and octet_length(warnings::text)<=16384),
  created_by uuid not null references auth.users(id),
  created_at timestamptz not null default now(),
  review_key uuid not null,
  unique (org_id,id),
  unique (org_id,created_by,review_key),
  foreign key (org_id,attachment_id) references public.record_attachments(org_id,id),
  foreign key (org_id,raster_attachment_id) references public.record_attachments(org_id,id),
  check (attachment_id<>raster_attachment_id)
);
create index ocr_documents_record_idx on public.ocr_documents(org_id,record_type,record_id,created_at desc);
create index ocr_documents_hash_idx on public.ocr_documents(org_id,source_sha256);

create table public.audit_crosschecks (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  key text not null check (length(key) between 1 and 500 and key !~ '[[:cntrl:]]'),
  kind text not null check (kind in ('amount_mismatch','vat_mismatch','wht_mismatch','duplicate_document','missing_document','unmatched_document','ambiguous_match')),
  severity text not null check (severity in ('high','medium','low')),
  document_id uuid,
  counterpart_type text check (counterpart_type in ('cost','bank','expense_line','journal','document')),
  counterpart_id uuid,
  evidence jsonb not null check (jsonb_typeof(evidence)='object' and octet_length(evidence::text)<=32768),
  fingerprint text not null check (fingerprint ~ '^[0-9a-f]{64}$'),
  is_current boolean not null default true,
  status text not null default 'open' check (status in ('open','resolved','ignored')),
  note text not null default '' check (length(note)<=2000),
  assigned_to uuid references auth.users(id) on delete set null,
  updated_at timestamptz not null default now(),
  unique (org_id,id),
  unique (org_id,key),
  foreign key (org_id,document_id) references public.ocr_documents(org_id,id),
  check (document_id is not null or counterpart_id is not null),
  check (counterpart_id is null or counterpart_type is not null),
  check (status='open' or length(btrim(note)) between 1 and 2000)
);
create index audit_crosschecks_worklist_idx on public.audit_crosschecks(org_id,status,severity,updated_at desc);
create index audit_crosschecks_assignee_idx on public.audit_crosschecks(org_id,assigned_to,status);

alter table public.ocr_documents enable row level security;
alter table public.ocr_documents force row level security;
alter table public.audit_crosschecks enable row level security;
alter table public.audit_crosschecks force row level security;
revoke all on public.ocr_documents,public.audit_crosschecks from public,anon,authenticated,service_role;
grant select on public.ocr_documents,public.audit_crosschecks to authenticated;
create policy ocr_read on public.ocr_documents for select to authenticated using (
  private.is_org_finance(org_id) or (
    private.is_org_member(org_id) and record_type::text='expense_claim'
    and exists(select 1 from public.memberships m where m.org_id=ocr_documents.org_id and m.user_id=(select auth.uid()) and m.role='member')
    and exists(select 1 from public.expense_claims c where c.org_id=ocr_documents.org_id and c.id=ocr_documents.record_id and c.employee=(select auth.uid()))
  )
);
create policy finance_read on public.audit_crosschecks for select to authenticated using (private.is_org_finance(org_id));

comment on table public.ocr_documents is 'BoomBigNose ERP local OCR provenance. Human-confirmed suggestions linked to a retained original and exact engine raster; their source association is reviewed by a human, not a certified rendering derivation; confirmation does not approve or post an ERP record. Money is integer satang, dates are Gregorian ISO 8601, confidence is an advisory score from 0 to 1.';
comment on table public.audit_crosschecks is 'BoomBigNose ERP deterministic document crosscheck worklist. Findings are advisory; resolutions require a finance member and a note. Changed evidence reopens previously resolved findings. is_current marks findings present in the latest complete run; absence preserves human status.';

create function private.block_ocr_document_update()
returns trigger language plpgsql set search_path='' as $$
begin
  raise exception 'Confirmed OCR provenance cannot be changed';
end;
$$;
revoke all on function private.block_ocr_document_update() from public,anon,authenticated,service_role;
create trigger ocr_documents_immutable before update on public.ocr_documents for each row execute function private.block_ocr_document_update();

create function private.valid_ocr_fields(fields jsonb, confirmed boolean)
returns boolean language plpgsql immutable set search_path='' as $$
declare k text; v jsonb; d date; item jsonb; amount jsonb; amount_key text; value_number numeric;
begin
  if fields is null or jsonb_typeof(fields)<>'object' or octet_length(fields::text)>65536 then return false; end if;
  for k,v in select * from jsonb_each(fields) loop
    if k not in ('vendor','taxId','branch','date','documentNumber','description','currency','subtotalSatang','vatSatang','totalSatang','whtSatang','lineItems') then return false; end if;
    if v='null'::jsonb then continue; end if;
    if k in ('subtotalSatang','vatSatang','totalSatang','whtSatang') then
      if jsonb_typeof(v)<>'number' or v::text !~ '^[0-9]+$' or (v::text)::numeric>9007199254740991 then return false; end if;
    elsif k='lineItems' then
      if jsonb_typeof(v)<>'array' then return false; end if;
      if jsonb_array_length(v)>100 then return false; end if;
      for item in select value from jsonb_array_elements(v) loop
        if jsonb_typeof(item)<>'object' then return false; end if;
        if (select count(*) from jsonb_object_keys(item))<>4 or not (item ?& array['description','quantity','unitPriceSatang','totalSatang']) then return false; end if;
        if jsonb_typeof(item->'description') is distinct from 'string' or length(btrim(item->>'description'))=0 or length(item->>'description')>500 then return false; end if;
        amount:=item->'quantity';
        if amount<>'null'::jsonb then
          if jsonb_typeof(amount)<>'number' then return false; end if;
          value_number:=(amount::text)::numeric;
          if value_number<=0 or value_number>1000000000 then return false; end if;
        end if;
        foreach amount_key in array array['unitPriceSatang','totalSatang'] loop
          amount:=item->amount_key;
          if amount='null'::jsonb then continue; end if;
          if jsonb_typeof(amount)<>'number' then return false; end if;
          value_number:=(amount::text)::numeric;
          if value_number<0 or value_number>9007199254740991 or value_number<>trunc(value_number) then return false; end if;
        end loop;
      end loop;
    else
      if jsonb_typeof(v)<>'string' or length(v #>> '{}')>(case when k='description' then 1000 when k in ('vendor','documentNumber') then 200 when k='branch' then 100 else 80 end) then return false; end if;
      if k='date' then
        if (v #>> '{}') !~ '^\d{4}-\d{2}-\d{2}$' then return false; end if;
        d:=(v #>> '{}')::date;
        if not isfinite(d) or d<'1900-01-01'::date or d>'2200-12-31'::date or to_char(d,'YYYY-MM-DD')<>(v #>> '{}') then return false; end if;
      elsif k='taxId' and confirmed and (v #>> '{}') !~ '^[0-9]{13}$' then return false;
      elsif k='currency' and (v #>> '{}') !~ '^[A-Z]{3}$' then return false;
      end if;
    end if;
  end loop;
  return true;
exception when invalid_datetime_format or datetime_field_overflow or invalid_text_representation or numeric_value_out_of_range then return false;
end;
$$;
revoke all on function private.valid_ocr_fields(jsonb,boolean) from public,anon,authenticated,service_role;

create function public.confirm_ocr_document(p_org_id uuid,p_document jsonb,p_attachment jsonb)
returns uuid language plpgsql security definer set search_path='' as $$
declare
  doc public.ocr_documents;
  existing public.ocr_documents;
  attachment_id uuid;
  attachment_size numeric;
  raster jsonb;
  raster_id uuid;
  raster_size numeric;
  metadata jsonb;
  item jsonb;
begin
  if not private.is_org_member(p_org_id) then raise exception 'Workspace membership required'; end if;
  if p_document is null or jsonb_typeof(p_document)<>'object' or octet_length(p_document::text)>180000
    or p_attachment is null or jsonb_typeof(p_attachment)<>'object' or octet_length(p_attachment::text)>4096 then raise exception 'Invalid OCR confirmation'; end if;
  doc.id:=(p_document->>'id')::uuid;
  doc.org_id:=p_org_id;
  doc.record_type:=(p_document->>'record_type')::public.record_type;
  doc.record_id:=(p_document->>'record_id')::uuid;
  doc.attachment_id:=(p_document->>'attachment_id')::uuid;
  doc.raster_attachment_id:=(p_document->>'raster_attachment_id')::uuid;
  doc.page:=(p_document->>'page')::integer;
  doc.total_pages:=(p_document->>'total_pages')::integer;
  doc.source_sha256:=p_document->>'source_sha256';
  doc.raster_sha256:=p_document->>'raster_sha256';
  doc.original_fields:=p_document->'original_fields';
  doc.confirmed_fields:=p_document->'confirmed_fields';
  doc.field_meta:=p_document->'field_meta';
  doc.model:=p_document->>'model';
  doc.warnings:=p_document->'warnings';
  doc.created_by:=auth.uid();
  doc.review_key:=(p_document->>'review_key')::uuid;
  if doc.id is null or doc.record_id is null or doc.attachment_id is null or doc.raster_attachment_id is null or doc.attachment_id=doc.raster_attachment_id or doc.review_key is null
    or doc.record_type is null or doc.record_type::text not in ('expense_claim','purchase_order')
    or doc.page is null or doc.page not between 1 and 12 or doc.total_pages is null or doc.total_pages not between doc.page and 12
    or doc.source_sha256 is null or doc.source_sha256 !~ '^[0-9a-f]{64}$' or doc.raster_sha256 is null or doc.raster_sha256 !~ '^[0-9a-f]{64}$'
    or doc.model is null or length(btrim(doc.model)) not between 1 and 100
    or not private.valid_ocr_fields(doc.original_fields,false) or not private.valid_ocr_fields(doc.confirmed_fields,true)
    or doc.field_meta is null or jsonb_typeof(doc.field_meta)<>'object' or octet_length(doc.field_meta::text)>16384
    or doc.warnings is null or jsonb_typeof(doc.warnings)<>'array' or jsonb_array_length(doc.warnings)>100 or octet_length(doc.warnings::text)>16384 then raise exception 'Invalid OCR confirmation'; end if;
  for metadata in select value from jsonb_each(doc.field_meta) loop
    if jsonb_typeof(metadata)<>'object' or jsonb_typeof(metadata->'confidence') is distinct from 'number'
      or (metadata->>'confidence')::numeric not between 0 and 1
      or jsonb_typeof(metadata->'source') is distinct from 'string' or length(metadata->>'source') not between 1 and 100 then raise exception 'Invalid OCR field confidence'; end if;
  end loop;
  for item in select value from jsonb_array_elements(doc.warnings) loop
    if jsonb_typeof(item)<>'string' or length(item #>> '{}')>1000 then raise exception 'Invalid OCR warning'; end if;
  end loop;
  if not private.is_org_finance(p_org_id) then
    if doc.record_type::text<>'expense_claim' or not exists(select 1 from public.memberships m where m.org_id=p_org_id and m.user_id=doc.created_by and m.role='member') then
      raise exception 'Own draft expense claim required for OCR confirmation';
    end if;
    perform 1 from public.expense_claims c where c.org_id=p_org_id and c.id=doc.record_id and c.employee=doc.created_by and c.status='draft' for share;
    if not found then raise exception 'Own draft expense claim required for OCR confirmation'; end if;
  end if;
  if not private.record_exists(p_org_id,doc.record_type,doc.record_id) then raise exception 'OCR target unavailable'; end if;
  attachment_id:=(p_attachment->>'id')::uuid;
  attachment_size:=(p_attachment->>'size')::numeric;
  if attachment_id is distinct from doc.attachment_id or attachment_size is null or attachment_size<>trunc(attachment_size) or attachment_size not between 1 and 10485760
    or p_attachment->>'path' is distinct from p_org_id::text||'/'||doc.record_type::text||'/'||doc.record_id::text||'/'||attachment_id::text
    or jsonb_typeof(p_attachment->'filename') is distinct from 'string' or length(btrim(p_attachment->>'filename')) not between 1 and 255
    or (p_attachment->>'filename') ~ '[[:cntrl:]/\\]' or (p_attachment->>'filename') ~ U&'[\202A-\202E\2066-\2069]'
    or p_attachment->>'content_type' is null or p_attachment->>'content_type' not in ('application/pdf','image/jpeg','image/png','image/webp') then raise exception 'Invalid OCR attachment'; end if;
  raster:=p_attachment->'raster';
  raster_id:=(raster->>'id')::uuid;
  raster_size:=(raster->>'size')::numeric;
  if raster is null or jsonb_typeof(raster)<>'object' or raster_id is distinct from doc.raster_attachment_id
    or raster_size is null or raster_size<>trunc(raster_size) or raster_size not between 1 and 3145728
    or raster->>'path' is distinct from p_org_id::text||'/'||doc.record_type::text||'/'||doc.record_id::text||'/'||raster_id::text
    or jsonb_typeof(raster->'filename') is distinct from 'string' or length(btrim(raster->>'filename')) not between 1 and 255
    or (raster->>'filename') ~ '[[:cntrl:]/\\]' or (raster->>'filename') ~ U&'[\202A-\202E\2066-\2069]'
    or raster->>'content_type' is null or raster->>'content_type' not in ('image/jpeg','image/png','image/webp') then raise exception 'Invalid OCR raster attachment'; end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text||':'||doc.created_by::text||':'||doc.review_key::text,0));
  select * into existing from public.ocr_documents where org_id=p_org_id and created_by=doc.created_by and review_key=doc.review_key;
  if found then
    if existing.record_type is distinct from doc.record_type or existing.record_id is distinct from doc.record_id
      or existing.page is distinct from doc.page or existing.total_pages is distinct from doc.total_pages
      or existing.source_sha256 is distinct from doc.source_sha256 or existing.raster_sha256 is distinct from doc.raster_sha256
      or existing.original_fields is distinct from doc.original_fields or existing.confirmed_fields is distinct from doc.confirmed_fields
      or existing.field_meta is distinct from doc.field_meta or existing.model is distinct from doc.model or existing.warnings is distinct from doc.warnings then raise exception 'OCR review key was already used for different evidence'; end if;
    return existing.id;
  end if;
  insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by)
    values(attachment_id,p_org_id,doc.record_type,doc.record_id,p_attachment->>'path',p_attachment->>'filename',attachment_size::bigint,p_attachment->>'content_type',doc.created_by),
      (raster_id,p_org_id,doc.record_type,doc.record_id,raster->>'path',raster->>'filename',raster_size::bigint,raster->>'content_type',doc.created_by);
  insert into public.ocr_documents(id,org_id,record_type,record_id,attachment_id,raster_attachment_id,page,total_pages,source_sha256,raster_sha256,original_fields,confirmed_fields,field_meta,model,warnings,created_by,review_key)
    values(doc.id,p_org_id,doc.record_type,doc.record_id,doc.attachment_id,doc.raster_attachment_id,doc.page,doc.total_pages,doc.source_sha256,doc.raster_sha256,doc.original_fields,doc.confirmed_fields,doc.field_meta,doc.model,doc.warnings,doc.created_by,doc.review_key);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,doc.created_by,doc.record_type::text,doc.record_id,'ocr_confirmed','Confirmed OCR suggestions; ERP submission remains separate',jsonb_build_object('documentId',doc.id,'attachmentId',attachment_id,'rasterAttachmentId',raster_id));
  return doc.id;
end;
$$;
revoke all on function public.confirm_ocr_document(uuid,jsonb,jsonb) from public,anon,service_role;
grant execute on function public.confirm_ocr_document(uuid,jsonb,jsonb) to authenticated;

create function private.audit_counterpart_exists(target_org uuid,kind text,target_id uuid)
returns boolean language sql stable set search_path='' as $$
  select case kind
    when 'cost' then exists(select 1 from public.costs where org_id=target_org and id=target_id)
    when 'bank' then exists(select 1 from public.bank_lines where org_id=target_org and id=target_id)
    when 'expense_line' then exists(select 1 from public.expense_lines where org_id=target_org and id=target_id)
    when 'journal' then exists(select 1 from public.journal_entries where org_id=target_org and id=target_id)
    when 'document' then exists(select 1 from public.ocr_documents where org_id=target_org and id=target_id)
    else false end;
$$;
revoke all on function private.audit_counterpart_exists(uuid,text,uuid) from public,anon,authenticated,service_role;

create function public.save_audit_crosschecks(p_org_id uuid,p_results jsonb)
returns integer language plpgsql security definer set search_path='' as $$
declare item jsonb; document_id uuid; counterpart_id uuid; count_saved integer:=0;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Accounting workspace membership required'; end if;
  if p_results is null or jsonb_typeof(p_results)<>'array' or jsonb_array_length(p_results)>5000 or octet_length(p_results::text)>4194304 then raise exception 'Invalid audit crosscheck batch'; end if;
  if (select count(*)<>count(distinct value->>'key') from jsonb_array_elements(p_results)) then raise exception 'Duplicate audit crosscheck key'; end if;
  perform pg_advisory_xact_lock(hashtextextended('audit-crosscheck:'||p_org_id::text,0));
  for item in select value from jsonb_array_elements(p_results) loop
    document_id:=(item->>'document_id')::uuid;
    counterpart_id:=(item->>'counterpart_id')::uuid;
    if jsonb_typeof(item)<>'object' or item->>'key' is null or length(item->>'key') not between 1 and 500 or (item->>'key') ~ '[[:cntrl:]]'
      or item->>'kind' is null or item->>'kind' not in ('amount_mismatch','vat_mismatch','wht_mismatch','duplicate_document','missing_document','unmatched_document','ambiguous_match')
      or item->>'severity' is null or item->>'severity' not in ('high','medium','low')
      or jsonb_typeof(item->'evidence') is distinct from 'object' or octet_length((item->'evidence')::text)>32768
      or item->>'fingerprint' is null or item->>'fingerprint' !~ '^[0-9a-f]{64}$'
      or (document_id is null and counterpart_id is null)
      or (item->>'counterpart_type' is not null and item->>'counterpart_type' not in ('cost','bank','expense_line','journal','document')) then raise exception 'Invalid audit crosscheck finding'; end if;
    if document_id is not null and not exists(select 1 from public.ocr_documents d where d.org_id=p_org_id and d.id=document_id) then raise exception 'OCR document unavailable'; end if;
    if counterpart_id is not null and not private.audit_counterpart_exists(p_org_id,item->>'counterpart_type',counterpart_id) then raise exception 'Audit counterpart unavailable'; end if;
    insert into public.audit_crosschecks(org_id,key,kind,severity,document_id,counterpart_type,counterpart_id,evidence,fingerprint)
      values(p_org_id,item->>'key',item->>'kind',item->>'severity',document_id,item->>'counterpart_type',counterpart_id,item->'evidence',item->>'fingerprint')
      on conflict(org_id,key) do update set
        kind=excluded.kind,severity=excluded.severity,document_id=excluded.document_id,counterpart_type=excluded.counterpart_type,counterpart_id=excluded.counterpart_id,
        evidence=excluded.evidence,fingerprint=excluded.fingerprint,is_current=true,
        status=case when audit_crosschecks.fingerprint=excluded.fingerprint and row(audit_crosschecks.kind,audit_crosschecks.severity,audit_crosschecks.document_id,audit_crosschecks.counterpart_type,audit_crosschecks.counterpart_id,audit_crosschecks.evidence) is not distinct from row(excluded.kind,excluded.severity,excluded.document_id,excluded.counterpart_type,excluded.counterpart_id,excluded.evidence) then audit_crosschecks.status else 'open' end,
        note=case when audit_crosschecks.fingerprint=excluded.fingerprint and row(audit_crosschecks.kind,audit_crosschecks.severity,audit_crosschecks.document_id,audit_crosschecks.counterpart_type,audit_crosschecks.counterpart_id,audit_crosschecks.evidence) is not distinct from row(excluded.kind,excluded.severity,excluded.document_id,excluded.counterpart_type,excluded.counterpart_id,excluded.evidence) then audit_crosschecks.note else '' end,
        updated_at=now();
    count_saved:=count_saved+1;
  end loop;
  update public.audit_crosschecks set is_current=false,updated_at=now()
    where org_id=p_org_id and is_current and key not in (select value->>'key' from jsonb_array_elements(p_results));
  return count_saved;
end;
$$;
revoke all on function public.save_audit_crosschecks(uuid,jsonb) from public,anon,service_role;
grant execute on function public.save_audit_crosschecks(uuid,jsonb) to authenticated;

create function public.update_audit_crosscheck(p_org_id uuid,p_id uuid,p_status text,p_note text,p_assigned_to uuid,p_expected_fingerprint text)
returns void language plpgsql security definer set search_path='' as $$
declare item public.audit_crosschecks;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Accounting workspace membership required'; end if;
  if p_status is null or p_status not in ('open','resolved','ignored') or p_note is null or length(p_note)>2000 or (p_status<>'open' and length(btrim(p_note))=0) then raise exception 'Choose a status and enter a resolution note'; end if;
  if p_assigned_to is not null and not exists(select 1 from public.memberships where org_id=p_org_id and user_id=p_assigned_to and role in ('owner','admin','accountant')) then raise exception 'Choose an accounting member from this workspace'; end if;
  select * into item from public.audit_crosschecks where org_id=p_org_id and id=p_id for update;
  if not found then raise exception 'Audit crosscheck unavailable'; end if;
  if item.fingerprint is distinct from p_expected_fingerprint then raise exception 'Audit finding changed; reload before review'; end if;
  update public.audit_crosschecks set status=p_status,note=btrim(p_note),assigned_to=p_assigned_to,updated_at=now() where org_id=p_org_id and id=p_id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'audit_crosscheck',p_id,'audit_crosscheck_updated','Updated audit crosscheck review',jsonb_build_object('status',p_status,'assignedTo',p_assigned_to));
end;
$$;
revoke all on function public.update_audit_crosscheck(uuid,uuid,text,text,uuid,text) from public,anon,service_role;
grant execute on function public.update_audit_crosscheck(uuid,uuid,text,text,uuid,text) to authenticated;

create function public.audit_crosscheck_assignees(p_org_id uuid)
returns table(user_id uuid,full_name text)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Accounting workspace membership required'; end if;
  return query select m.user_id,p.full_name from public.memberships m
    join public.profiles p on p.id=m.user_id
    where m.org_id=p_org_id and m.role in ('owner','admin','accountant')
    order by p.full_name,m.user_id;
end;
$$;
revoke all on function public.audit_crosscheck_assignees(uuid) from public,anon,service_role;
grant execute on function public.audit_crosscheck_assignees(uuid) to authenticated;

create function public.audit_ocr_attachment(p_org_id uuid,p_attachment_id uuid)
returns table(id uuid,org_id uuid,record_type public.record_type,record_id uuid,path text,filename text,size bigint,content_type text)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Accounting workspace membership required'; end if;
  return query select a.id,a.org_id,a.record_type,a.record_id,a.path,a.filename,a.size,a.content_type
    from public.record_attachments a
    where a.org_id=p_org_id and a.id=p_attachment_id
      and exists(select 1 from public.ocr_documents d where d.org_id=a.org_id and d.record_type=a.record_type and d.record_id=a.record_id
        and (d.attachment_id=a.id or d.raster_attachment_id=a.id));
end;
$$;
revoke all on function public.audit_ocr_attachment(uuid,uuid) from public,anon,service_role;
grant execute on function public.audit_ocr_attachment(uuid,uuid) to authenticated;

-- A human administrator provisions real login identities and verifies their inherited grants.
do $$
begin
  if not exists(select 1 from pg_roles where rolname='bbn_audit_reader') then
    create role bbn_audit_reader nologin noinherit nosuperuser nocreatedb nocreaterole noreplication nobypassrls;
  elsif exists(select 1 from pg_roles where rolname='bbn_audit_reader' and (rolcanlogin or rolsuper or rolcreatedb or rolcreaterole or rolreplication or rolbypassrls or rolinherit))
    or exists(select 1 from pg_auth_members m join pg_roles r on r.oid=m.member where r.rolname='bbn_audit_reader') then
    raise exception 'bbn_audit_reader must be an isolated read-only role; administrator review required';
  end if;
end;
$$;
grant usage on schema public,private,auth to bbn_audit_reader;
grant execute on function auth.uid(),private.is_org_finance(uuid) to bbn_audit_reader;
grant select on public.ocr_documents,public.audit_crosschecks to bbn_audit_reader;
revoke all on function public.confirm_ocr_document(uuid,jsonb,jsonb),public.save_audit_crosschecks(uuid,jsonb),public.update_audit_crosscheck(uuid,uuid,text,text,uuid,text) from bbn_audit_reader;
create policy audit_reader_read on public.ocr_documents for select to bbn_audit_reader using (private.is_org_finance(org_id));
create policy audit_reader_read on public.audit_crosschecks for select to bbn_audit_reader using (private.is_org_finance(org_id));
