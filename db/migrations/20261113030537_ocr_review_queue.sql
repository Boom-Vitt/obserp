create table public.ocr_review_queue (
  id uuid primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  created_by uuid not null references auth.users(id) on delete cascade,
  created_at timestamptz not null default now(),
  name text not null check (length(name) between 1 and 255),
  page jsonb not null,
  source_object uuid not null unique,
  source_size integer not null check (source_size between 1 and 10485760),
  source_mime text not null check (source_mime in ('application/pdf','image/jpeg','image/png','image/webp')),
  raster_object uuid not null unique,
  raster_size integer not null check (raster_size between 1 and 3145728),
  raster_mime text not null check (raster_mime in ('image/jpeg','image/png','image/webp')),
  draft jsonb,
  status text not null default 'pending' check (status in ('pending','reviewed','discarded')),
  revision integer not null default 1 check (revision > 0)
);
create index ocr_review_queue_org_created_idx on public.ocr_review_queue(org_id,created_at desc);
create index ocr_review_queue_author_idx on public.ocr_review_queue(created_by);
alter table public.ocr_review_queue enable row level security;
alter table public.ocr_review_queue force row level security;
revoke all on public.ocr_review_queue from public,anon,authenticated,service_role;
grant select on public.ocr_review_queue to authenticated;
grant select,insert,delete on public.ocr_review_queue to service_role;
grant update(draft,status,revision) on public.ocr_review_queue to authenticated;
create policy queue_read on public.ocr_review_queue for select to authenticated using (
  private.is_org_finance(org_id) or (created_by=(select auth.uid()) and private.is_org_member(org_id))
);
create policy queue_update on public.ocr_review_queue for update to authenticated using (
  private.is_org_finance(org_id) or (created_by=(select auth.uid()) and private.is_org_member(org_id))
) with check (private.is_org_finance(org_id) or (created_by=(select auth.uid()) and private.is_org_member(org_id)));
create function private.valid_ocr_queue_draft(draft jsonb) returns boolean language plpgsql immutable set search_path='' as $$
declare k text; v jsonb; item jsonb;
begin
  if jsonb_typeof(draft) is distinct from 'object' or octet_length(draft::text)>65536
    or not draft ?& array['vendor','date','documentNumber','description','total','vat','subtotal','taxId','branch','currency','wht'] then return false; end if;
  for k,v in select * from jsonb_each(draft) loop
    if k='lineItems' then
      if jsonb_typeof(v)<>'array' or jsonb_array_length(v)>100 then return false; end if;
      for item in select value from jsonb_array_elements(v) loop
        if jsonb_typeof(item)<>'object' or not item ?& array['description','quantity','unitPrice','total'] or (select count(*) from jsonb_object_keys(item))<>4 then return false; end if;
        if exists(select 1 from jsonb_each(item) x where jsonb_typeof(x.value)<>'string' or length(x.value #>> '{}')>(case when x.key='description' then 500 when x.key='quantity' then 30 else 40 end)) then return false; end if;
      end loop;
    elsif k not in ('vendor','date','documentNumber','description','total','vat','subtotal','taxId','branch','currency','wht') then return false;
    elsif jsonb_typeof(v)<>'string' or length(v #>> '{}')>(case when k='description' then 1000 when k in ('vendor','documentNumber') then 200 when k='branch' then 100 when k='date' then 30 when k='currency' then 3 else 40 end) then return false;
    end if;
  end loop;
  return true;
end;
$$;
revoke all on function private.valid_ocr_queue_draft(jsonb) from public,anon,authenticated,service_role;

create function private.validate_ocr_queue() returns trigger language plpgsql security definer set search_path='' as $$
begin
  if tg_op='UPDATE' then
    if old.status='discarded' or new.revision<>old.revision+1 then raise exception 'Queue changed or discarded' using errcode='40001'; end if;
  else
    if new.status<>'pending' or new.revision<>1 or new.draft is not null then raise exception 'Invalid initial review' using errcode='22023'; end if;
    if jsonb_typeof(new.page) is distinct from 'object' or octet_length(new.page::text)>200000
      or new.page ? 'reviewToken'
      or jsonb_typeof(new.page->'model') is distinct from 'string' or length(new.page->>'model') not between 1 and 200
      or jsonb_typeof(new.page->'warnings') is distinct from 'array'
      or (new.page ? 'fieldMeta' and jsonb_typeof(new.page->'fieldMeta')<>'object') or not private.valid_ocr_fields(new.page->'fields',false)
      or not (new.page->'fields') ?& array['vendor','date','documentNumber','description','subtotalSatang','vatSatang','totalSatang']
      or jsonb_typeof(new.page->'text') is distinct from 'string' or length(new.page->>'text')>24000
      or coalesce(new.page->>'sourceSha256','') !~ '^[a-f0-9]{64}$' or coalesce(new.page->>'rasterSha256','') !~ '^[a-f0-9]{64}$'
      or coalesce(new.page->>'page','') !~ '^[1-9][0-9]?$' or coalesce(new.page->>'totalPages','') !~ '^[1-9][0-9]?$'
      or (new.page->>'page')::integer>(new.page->>'totalPages')::integer or (new.page->>'totalPages')::integer>12
      then raise exception 'Invalid OCR evidence' using errcode='22023'; end if;
  end if;
  if new.draft is not null and not private.valid_ocr_queue_draft(new.draft) then raise exception 'Invalid draft' using errcode='22023'; end if;
  if new.status='reviewed' and new.draft is null then raise exception 'Reviewed draft required' using errcode='22023'; end if;
  return new;
end;
$$;
revoke all on function private.validate_ocr_queue() from public,anon,authenticated,service_role;
create trigger validate_ocr_queue before insert or update on public.ocr_review_queue for each row execute function private.validate_ocr_queue();

alter table public.ocr_vendor_templates add column rules jsonb not null default '{}'::jsonb check (jsonb_typeof(rules)='object' and octet_length(rules::text)<=8192);
grant delete on public.ocr_vendor_templates to authenticated;
comment on table public.ocr_review_queue is 'Pending page evidence and reviewer drafts. Members own their scans; finance members share review. Discarded rows remain until isolated pending file cleanup succeeds. Confirmed attachments are separate.';
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'ocr_review_queue',column_name,case when column_name in ('created_by','name','page','draft') then 'personal' else 'internal' end,'unverified',true
from information_schema.columns where table_schema='public' and table_name='ocr_review_queue';
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values ('ocr_vendor_templates','rules','personal','unverified',true);
