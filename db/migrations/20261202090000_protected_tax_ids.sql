-- #257: field-level protection for tax and national IDs in clients, vendors,
-- organization settings and payroll tax profiles. The readable `tax_id`
-- columns keep only a mask. The value lives in a server-only table, first as
-- legacy plaintext and then as a Node AES-256-GCM `p1` envelope with a keyed
-- lookup. Filing and issuance use an explicit, permission-checked and audited
-- reveal. Issued legal records (invoice snapshots, issued certificates) keep
-- the values they were issued with.

create table public.protected_tax_ids (
  org_id uuid not null references public.organizations(id) on delete cascade,
  source text not null check (source in ('client','vendor','org','payroll')),
  record_id uuid not null,
  record_year integer not null default 0 check (record_year >= 0),
  mask text not null check (length(mask) between 1 and 80),
  digits13 boolean not null,
  legacy text check (legacy is null or length(legacy) between 1 and 80),
  ciphertext text,
  lookup text,
  updated_at timestamptz not null default now(),
  primary key (org_id, source, record_id, record_year),
  constraint protected_tax_ids_storage check (
    (legacy is not null and ciphertext is null and lookup is null) or
    (legacy is null and ciphertext is not null and lookup is not null and octet_length(ciphertext) <= 65536
      and ciphertext ~ '^p1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'
      and lookup ~ '^[0-9a-f]{64}\.[0-9a-f]{64}$'))
);
create index protected_tax_ids_pending on public.protected_tax_ids(org_id) where legacy is not null;
alter table public.protected_tax_ids enable row level security;
revoke all on public.protected_tax_ids from public, anon, authenticated, service_role;
insert into private.guardrail_table_rules values
  ('public','protected_tax_ids','server_only','{}','{}','Protected tax IDs: no direct API access; masked source columns, audited reveal and service-only encryption commands');
create policy guardrail_session on public.protected_tax_ids as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy workspace_sso_session on public.protected_tax_ids as restrictive for all to authenticated
  using (private.workspace_sso_allowed(org_id)) with check (private.workspace_sso_allowed(org_id));

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('protected_tax_ids','org_id','internal','metadata',false),
  ('protected_tax_ids','source','internal','metadata',false),
  ('protected_tax_ids','record_id','internal','metadata',false),
  ('protected_tax_ids','record_year','internal','metadata',false),
  ('protected_tax_ids','mask','sensitive','metadata',false),
  ('protected_tax_ids','digits13','internal','metadata',false),
  ('protected_tax_ids','legacy','sensitive','unverified',true),
  ('protected_tax_ids','ciphertext','sensitive','application_encrypted',false),
  ('protected_tax_ids','lookup','sensitive','metadata',false),
  ('protected_tax_ids','updated_at','internal','metadata',false)
on conflict(table_name,column_name) do update set classification=excluded.classification,protection=excluded.protection,review_required=excluded.review_required;

-- Same shape as the SSF mask for 13-digit IDs: xxxxxxxxxx123.
create function private.mask_tax_id(p_value text) returns text
language sql immutable set search_path='' as $$
  select case when p_value is null then null
    when length(p_value) <= 4 then repeat('x', length(p_value))
    else repeat('x', length(p_value) - 3) || right(p_value, 3) end
$$;

create function private.capture_tax_id() returns trigger
language plpgsql security definer set search_path='' as $$
declare
  src text := case tg_table_name when 'clients' then 'client' when 'vendors' then 'vendor'
    when 'org_settings' then 'org' when 'payroll_tax_profiles' then 'payroll' end;
  row_data jsonb; rec uuid; yr integer; value text; stored public.protected_tax_ids;
begin
  if src is null then raise exception 'Unsupported tax ID source'; end if;
  if tg_op = 'DELETE' then row_data := to_jsonb(old); else row_data := to_jsonb(new); end if;
  rec := (row_data->>case src when 'org' then 'org_id' when 'payroll' then 'employee_id' else 'id' end)::uuid;
  yr := case when src = 'payroll' then (row_data->>'tax_year')::integer else 0 end;
  if tg_op = 'DELETE' then
    delete from public.protected_tax_ids where org_id = old.org_id and source = src and record_id = rec and record_year = yr;
    return old;
  end if;
  if tg_op = 'UPDATE' and new.tax_id is not distinct from old.tax_id then return new; end if;
  value := nullif(btrim(new.tax_id), '');
  if value is null then
    -- An upsert's proposed row omits the column; only an update clears the value.
    if tg_op = 'UPDATE' then
      delete from public.protected_tax_ids where org_id = new.org_id and source = src and record_id = rec and record_year = yr;
    end if;
    new.tax_id := case when src = 'payroll' then '' end;
    return new;
  end if;
  select * into stored from public.protected_tax_ids where org_id = new.org_id and source = src and record_id = rec and record_year = yr;
  -- The unchanged mask (an edit form or an upsert) keeps the stored value.
  if found and stored.mask = value then new.tax_id := value; return new; end if;
  if src <> 'vendor' and value !~ '^[0-9]{13}$' then
    raise exception 'Tax ID must be 13 digits' using errcode = '23514';
  end if;
  if src = 'vendor' and (length(value) > 80 or value ~ '^x+.{0,3}$') then
    raise exception 'Enter the full tax ID' using errcode = '23514';
  end if;
  insert into public.protected_tax_ids(org_id, source, record_id, record_year, mask, digits13, legacy)
    values (new.org_id, src, rec, yr, private.mask_tax_id(value), value ~ '^[0-9]{13}$', value)
    on conflict (org_id, source, record_id, record_year) do update set mask = excluded.mask, digits13 = excluded.digits13,
      legacy = excluded.legacy, ciphertext = null, lookup = null, updated_at = now();
  new.tax_id := private.mask_tax_id(value);
  return new;
end $$;

-- Move existing plaintext to the server-only table before any session reads it.
alter table public.clients drop constraint clients_tax_id_check;
alter table public.org_settings drop constraint org_settings_tax_id_check;
alter table public.vendors drop constraint vendors_tax_id_check;
alter table public.payroll_tax_profiles drop constraint payroll_tax_profiles_tax_id_check;

insert into public.protected_tax_ids(org_id, source, record_id, record_year, mask, digits13, legacy)
select org_id, 'client', id, 0, private.mask_tax_id(btrim(tax_id)), btrim(tax_id) ~ '^[0-9]{13}$', btrim(tax_id)
  from public.clients where nullif(btrim(tax_id), '') is not null
union all
select org_id, 'vendor', id, 0, private.mask_tax_id(btrim(tax_id)), btrim(tax_id) ~ '^[0-9]{13}$', btrim(tax_id)
  from public.vendors where nullif(btrim(tax_id), '') is not null
union all
select org_id, 'org', org_id, 0, private.mask_tax_id(btrim(tax_id)), btrim(tax_id) ~ '^[0-9]{13}$', btrim(tax_id)
  from public.org_settings where nullif(btrim(tax_id), '') is not null
union all
select org_id, 'payroll', employee_id, tax_year, private.mask_tax_id(btrim(tax_id)), btrim(tax_id) ~ '^[0-9]{13}$', btrim(tax_id)
  from public.payroll_tax_profiles where nullif(btrim(tax_id), '') is not null
on conflict do nothing;

-- Keep each row's updated_at: only the presentation of the same value changes.
alter table public.clients disable trigger set_updated_at;
alter table public.vendors disable trigger set_updated_at;
alter table public.org_settings disable trigger set_updated_at;
update public.clients c set tax_id = p.mask from public.protected_tax_ids p
  where p.org_id = c.org_id and p.source = 'client' and p.record_id = c.id and p.record_year = 0 and c.tax_id is distinct from p.mask;
update public.clients set tax_id = null where tax_id is not null and btrim(tax_id) = '';
update public.vendors v set tax_id = p.mask from public.protected_tax_ids p
  where p.org_id = v.org_id and p.source = 'vendor' and p.record_id = v.id and p.record_year = 0 and v.tax_id is distinct from p.mask;
update public.vendors set tax_id = null where tax_id is not null and btrim(tax_id) = '';
update public.org_settings s set tax_id = p.mask from public.protected_tax_ids p
  where p.org_id = s.org_id and p.source = 'org' and p.record_id = s.org_id and p.record_year = 0 and s.tax_id is distinct from p.mask;
update public.org_settings set tax_id = null where tax_id is not null and btrim(tax_id) = '';
update public.payroll_tax_profiles t set tax_id = p.mask from public.protected_tax_ids p
  where p.org_id = t.org_id and p.source = 'payroll' and p.record_id = t.employee_id and p.record_year = t.tax_year and t.tax_id is distinct from p.mask;
update public.payroll_tax_profiles set tax_id = '' where tax_id <> '' and btrim(tax_id) = '';
-- Payment-run lines copied the vendor value; mask copies that still equal it (the value stays recoverable from the vendor).
update public.vendor_payment_run_items i set vendor_tax_id = p.mask from public.protected_tax_ids p
  where p.org_id = i.org_id and p.source = 'vendor' and p.record_id = i.vendor_id and p.record_year = 0 and i.vendor_tax_id = p.legacy;
-- Customer migration tracking compares the client row as imported.
update public.customer_migration_records r set snapshot = jsonb_set(r.snapshot, '{tax_id}', to_jsonb(p.mask)) from public.protected_tax_ids p
  where p.org_id = r.org_id and p.source = 'client' and p.record_id = r.client_id and p.record_year = 0 and r.snapshot->>'tax_id' = p.legacy;
alter table public.clients enable trigger set_updated_at;
alter table public.vendors enable trigger set_updated_at;
alter table public.org_settings enable trigger set_updated_at;

alter table public.clients add constraint clients_tax_id_masked check (tax_id is null or tax_id ~ '^x{10}[0-9]{3}$');
alter table public.org_settings add constraint org_settings_tax_id_masked check (tax_id is null or tax_id ~ '^x{10}[0-9]{3}$');
alter table public.vendors add constraint vendors_tax_id_masked check (tax_id is null or (length(tax_id) <= 80 and tax_id ~ '^x+.{0,3}$'));
alter table public.payroll_tax_profiles add constraint payroll_tax_profiles_tax_id_masked check (tax_id ~ '^(x{10}[0-9]{3})?$');

create trigger protect_tax_id before insert or update of tax_id on public.clients for each row execute function private.capture_tax_id();
create trigger protect_tax_id before insert or update of tax_id on public.vendors for each row execute function private.capture_tax_id();
create trigger protect_tax_id before insert or update of tax_id on public.org_settings for each row execute function private.capture_tax_id();
create trigger protect_tax_id before insert or update of tax_id on public.payroll_tax_profiles for each row execute function private.capture_tax_id();
create trigger protect_tax_id_cleanup after delete on public.clients for each row execute function private.capture_tax_id();
create trigger protect_tax_id_cleanup after delete on public.vendors for each row execute function private.capture_tax_id();
create trigger protect_tax_id_cleanup after delete on public.org_settings for each row execute function private.capture_tax_id();
create trigger protect_tax_id_cleanup after delete on public.payroll_tax_profiles for each row execute function private.capture_tax_id();

-- Issuance: legacy plaintext, or a value the ERP server revealed for this
-- request. The server sends it in the `x-obserp-tax-reveal` request header, or
-- for many payees through a command parameter kept in the transaction-local
-- `obserp.tax_reveal` setting, each with its keyed lookup. A session cannot read
-- the stored lookup, so it cannot substitute another value. A protected value
-- without that proof fails closed.
create function private.tax_id_for_issue(p_org uuid, p_source text, p_record uuid, p_year integer default 0) returns text
language plpgsql security definer set search_path='' as $$
declare stored public.protected_tax_ids; raw text; entry jsonb;
begin
  select * into stored from public.protected_tax_ids where org_id = p_org and source = p_source and record_id = p_record and record_year = p_year;
  if not found then return null; end if;
  if stored.legacy is not null then return stored.legacy; end if;
  begin
    for raw in select x from unnest(array[nullif(current_setting('obserp.tax_reveal', true), ''),
        nullif(current_setting('request.headers', true), '')::jsonb ->> 'x-obserp-tax-reveal']) x where x is not null loop
      continue when length(raw) > 500000;
      for entry in select value from jsonb_array_elements(raw::jsonb) loop
        if entry->>'s' = p_source and entry->>'i' = p_record::text and coalesce(entry->>'y', '0') = p_year::text
          and entry->>'l' = stored.lookup and length(entry->>'v') <= 80 and private.mask_tax_id(entry->>'v') = stored.mask
          and (entry->>'v' ~ '^[0-9]{13}$') = stored.digits13 then
          return entry->>'v';
        end if;
      end loop;
    end loop;
  exception when others then raw := null;
  end;
  raise exception 'Protected tax ID must be revealed by the ERP server for this document' using errcode = '55000';
end $$;

create function private.tax_id_is_digits13(p_org uuid, p_source text, p_record uuid, p_year integer default 0) returns boolean
language sql stable security definer set search_path='' as $$
  select coalesce((select digits13 from public.protected_tax_ids where org_id = p_org and source = p_source and record_id = p_record and record_year = p_year), false)
$$;

create function private.migration_expected(p_entity text, p_row jsonb) returns jsonb
language sql immutable set search_path='' as $$
  select case when p_entity = 'vendor' and (p_row - 'row') ? 'tax_id'
    then jsonb_set(p_row - 'row', '{tax_id}', coalesce(to_jsonb(private.mask_tax_id(nullif(btrim(p_row->>'tax_id'), ''))), 'null'::jsonb))
    else p_row - 'row' end
$$;

revoke all on function private.mask_tax_id(text), private.capture_tax_id(), private.tax_id_for_issue(uuid,text,uuid,integer),
  private.tax_id_is_digits13(uuid,text,uuid,integer), private.migration_expected(text,jsonb) from public, anon, authenticated, service_role;

-- Purposeful reveal for issuance and filing. Sessions receive ciphertext, which
-- only the ERP server can decrypt. Filing purposes also return legacy values not
-- yet encrypted, so filing keeps working during migration. Every call is a
-- durable `field_revealed` security event without identifier values.
create function public.reveal_tax_ids(p_org uuid, p_purpose text, p_refs jsonb)
returns table(source text, record_id uuid, record_year integer, ciphertext text, legacy text)
language plpgsql security definer set search_path='' as $$
#variable_conflict use_column
declare allowed text[]; matched integer;
begin
  if p_purpose = 'tax_invoice' then
    if not (private.is_org_member(p_org) and 'finance:access' = any(public.my_permissions(p_org))) then
      raise exception 'Tax ID reveal denied' using errcode = '42501';
    end if;
    allowed := array['org', 'client'];
  elsif p_purpose = 'tax_filing' then
    if not private.is_org_finance(p_org) then raise exception 'Tax ID reveal denied' using errcode = '42501'; end if;
    allowed := array['org', 'client', 'vendor'];
  elsif p_purpose = 'payroll_filing' then
    if not private.payroll_access(p_org) then raise exception 'Tax ID reveal denied' using errcode = '42501'; end if;
    allowed := array['org', 'payroll'];
  else
    raise exception 'Unknown tax ID reveal purpose' using errcode = '22023';
  end if;
  if p_refs is null or jsonb_typeof(p_refs) <> 'array' then
    raise exception 'Bounded tax ID references required' using errcode = '22023';
  end if;
  if jsonb_array_length(p_refs) not between 1 and 500 or exists(
    select 1 from jsonb_array_elements(p_refs) r
    where jsonb_typeof(r) <> 'object' or not coalesce(r->>'source' = any(allowed), false)
      or coalesce(r->>'id', '') !~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$'
      or coalesce(r->>'year', '0') !~ '^[0-9]{1,4}$') then
    raise exception 'Bounded tax ID references required' using errcode = '22023';
  end if;
  perform 1 from public.memberships m where m.org_id = p_org and m.user_id = auth.uid() and m.deactivated_at is null for share;
  if not found then raise exception 'Tax ID reveal denied' using errcode = '42501'; end if;
  select count(*) into matched from public.protected_tax_ids t
    where t.org_id = p_org and exists(select 1 from jsonb_array_elements(p_refs) r
      where r->>'source' = t.source and (r->>'id')::uuid = t.record_id and coalesce(r->>'year', '0')::integer = t.record_year);
  perform private.log_security_event(p_org, 'data_access', 'field_revealed', 'success', auth.uid(), 'tax_id', null,
    jsonb_build_object('fields', jsonb_build_array('tax_id'), 'purpose', p_purpose, 'count', matched), null, null);
  return query select t.source, t.record_id, t.record_year, t.ciphertext,
      case when p_purpose = 'tax_invoice' then null else t.legacy end
    from public.protected_tax_ids t
    where t.org_id = p_org and exists(select 1 from jsonb_array_elements(p_refs) r
      where r->>'source' = t.source and (r->>'id')::uuid = t.record_id and coalesce(r->>'year', '0')::integer = t.record_year)
    order by t.source, t.record_id, t.record_year;
end $$;
revoke all on function public.reveal_tax_ids(uuid,text,jsonb) from public, anon, service_role;
grant execute on function public.reveal_tax_ids(uuid,text,jsonb) to authenticated;

-- Encryption of legacy values. The ERP server encrypts after a write
-- (`p_refs` names the written rows) and for owner-run migration (`p_refs` null).
create function public.tax_id_protect_batch(p_org uuid, p_actor uuid, p_refs jsonb, p_limit integer default 100)
returns table(source text, record_id uuid, record_year integer, legacy text)
language plpgsql security definer set search_path='' as $$
#variable_conflict use_column
begin
  if current_setting('role', true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode = '42501'; end if;
  if p_limit is null or p_limit not between 1 and 100 then raise exception 'Invalid tax ID batch' using errcode = '22023'; end if;
  perform 1 from public.memberships m where m.org_id = p_org and m.user_id = p_actor and m.deactivated_at is null
    and (p_refs is not null or m.role in ('owner', 'admin')) for share;
  if not found then raise exception 'Current workspace member required' using errcode = '42501'; end if;
  if p_refs is not null and jsonb_typeof(p_refs) <> 'array' then raise exception 'Invalid tax ID batch' using errcode = '22023'; end if;
  if p_refs is not null and jsonb_array_length(p_refs) > 500 then raise exception 'Invalid tax ID batch' using errcode = '22023'; end if;
  return query select t.source, t.record_id, t.record_year, t.legacy from public.protected_tax_ids t
    where t.org_id = p_org and t.legacy is not null and (p_refs is null or exists(select 1 from jsonb_array_elements(p_refs) r
      where r->>'source' = t.source and r->>'id' = t.record_id::text and coalesce(r->>'year', '0') = t.record_year::text))
    order by t.source, t.record_id, t.record_year limit p_limit;
end $$;

create function public.tax_id_protect_commit(p_org uuid, p_actor uuid, p_source text, p_record uuid, p_year integer,
  p_previous text, p_ciphertext text, p_lookup text)
returns boolean language plpgsql security definer set search_path='' as $$
declare changed integer;
begin
  if current_setting('role', true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode = '42501'; end if;
  perform 1 from public.memberships where org_id = p_org and user_id = p_actor and deactivated_at is null for share;
  if not found then raise exception 'Current workspace member required' using errcode = '42501'; end if;
  if p_ciphertext is null or octet_length(p_ciphertext) > 65536
    or p_ciphertext !~ '^p1\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'
    or p_lookup is null or p_lookup !~ '^[0-9a-f]{64}\.[0-9a-f]{64}$' or p_previous is null then
    raise exception 'Invalid protected tax ID' using errcode = '22023';
  end if;
  if exists(select 1 from public.protected_tax_ids where org_id = p_org and lookup is not null and split_part(lookup, '.', 1) <> split_part(p_lookup, '.', 1)) then
    raise exception 'Original tax ID lookup key required' using errcode = '55000';
  end if;
  update public.protected_tax_ids set legacy = null, ciphertext = p_ciphertext, lookup = p_lookup, updated_at = now()
    where org_id = p_org and source = p_source and record_id = p_record and record_year = coalesce(p_year, 0) and legacy = p_previous;
  get diagnostics changed = row_count;
  if changed = 0 then return false; end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org, p_actor, 'tax_id', p_record, 'encrypted', 'Encrypted a stored tax ID', jsonb_build_object('source', p_source));
  return true;
end $$;
revoke all on function public.tax_id_protect_batch(uuid,uuid,jsonb,integer), public.tax_id_protect_commit(uuid,uuid,text,uuid,integer,text,text,text)
  from public, anon, authenticated;
grant execute on function public.tax_id_protect_batch(uuid,uuid,jsonb,integer), public.tax_id_protect_commit(uuid,uuid,text,uuid,integer,text,text,text) to service_role;

-- The unchanged mask from the business profile form keeps the stored value.
create or replace function public.update_business_profile(p_org_id uuid,p_legal_name text,p_business_address text,p_tax_id text,p_tax_status text)
returns void language plpgsql security definer set search_path='' as $function$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only staff may edit business profile'; end if;
  if p_legal_name is null or length(btrim(p_legal_name)) not between 1 and 200 or p_business_address is null or length(btrim(p_business_address)) not between 1 and 1000
    or p_tax_status is null or p_tax_status not in ('unknown','not_registered','registered')
    or (nullif(btrim(p_tax_id),'') is not null and btrim(p_tax_id)!~'^[0-9]{13}$'
      and btrim(p_tax_id) is distinct from (select s.tax_id from public.org_settings s where s.org_id=p_org_id))
    or (p_tax_status='registered' and nullif(btrim(p_tax_id),'') is null) then raise exception 'Invalid business profile'; end if;
  insert into public.org_settings(org_id,legal_name,business_address,tax_id,tax_status) values(p_org_id,btrim(p_legal_name),btrim(p_business_address),nullif(btrim(p_tax_id),''),p_tax_status)
    on conflict(org_id) do update set legal_name=excluded.legal_name,business_address=excluded.business_address,tax_id=excluded.tax_id,tax_status=excluded.tax_status;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(p_org_id,auth.uid(),'business_profile',p_org_id,'business_profile_updated','Updated operational invoice seller profile');
end;
$function$;

-- Issued snapshots keep full seller and buyer tax IDs, read through the audited issuance reveal.
CREATE OR REPLACE FUNCTION private.issue_invoice_document(p_org_id uuid, p_invoice_id uuid, p_expected_version integer, p_key uuid)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare
  i public.invoices;
  profile public.org_settings;
  branch_row public.org_branches;
  buyer public.clients;
  cmd public.invoice_issue_requests;
  target uuid;
  lines jsonb;
  subtotal numeric;
  totals jsonb;
  yr integer;
  num text;
  doc jsonb;
  today date := (now() at time zone 'Asia/Bangkok')::date;
  doc_type text := nullif(current_setting('bbn.tax_doc_type', true), '');
  req_branch text := nullif(btrim(current_setting('bbn.tax_branch_code', true)), '');
  counter bigint;
  branch text;
  template_branch text;
  seller_branch_label text;
  seller_address text;
  pos_reg_no text;
  buyer_json jsonb;
  seller_tax text;
  buyer_tax text;
  tax_json jsonb;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only staff may issue invoices';
  end if;
  if p_key is null or p_expected_version is null or p_expected_version < 1 then
    raise exception 'Invalid issue command';
  end if;
  if doc_type is not null and doc_type not in ('TX', 'ABB') then
    raise exception 'Invalid tax invoice type';
  end if;
  if req_branch is not null and req_branch !~ '^[0-9]{5}$' then
    raise exception 'Save a 5-digit branch code (00000 for head office) before issuing a tax invoice';
  end if;

  select * into i from public.invoices where org_id = p_org_id and id = p_invoice_id for no key update;
  if not found then
    raise exception 'Invoice unavailable';
  end if;

  insert into public.invoice_issue_requests(org_id, key, invoice_id, source_version)
    values (p_org_id, p_key, i.id, p_expected_version)
    on conflict do nothing;
  select * into cmd from public.invoice_issue_requests where org_id = p_org_id and key = p_key for update;
  if cmd.invoice_id <> i.id or cmd.source_version <> p_expected_version then
    raise exception 'Idempotency conflict';
  end if;
  if cmd.snapshot_id is not null then
    return cmd.snapshot_id;
  end if;
  if i.issued_snapshot_id is not null then
    if (select source_version from public.invoice_snapshots where org_id = p_org_id and id = i.issued_snapshot_id) <> p_expected_version then
      raise exception 'Stale invoice version';
    end if;
    update public.invoice_issue_requests set snapshot_id = i.issued_snapshot_id where org_id = p_org_id and key = p_key;
    return i.issued_snapshot_id;
  end if;
  if i.status <> 'draft' or i.version <> p_expected_version then
    raise exception 'Draft at expected version required';
  end if;

  select * into profile from public.org_settings where org_id = p_org_id for share;
  if not found
    or profile.legal_name is null or length(btrim(profile.legal_name)) not between 1 and 200
    or profile.business_address is null or length(btrim(profile.business_address)) not between 1 and 1000
    or (profile.vat_registered and profile.tax_id is null) then
    raise exception 'Complete seller profile required';
  end if;
  seller_tax := private.tax_id_for_issue(p_org_id, 'org', p_org_id);

  perform private.assert_finance_date_open(p_org_id, today);

  if not profile.vat_registered and exists(
    select 1 from public.invoice_items where org_id = p_org_id and invoice_id = i.id and tax_rate_bps > 0
  ) then
    raise exception 'VAT registration required for taxable lines';
  end if;

  select * into buyer from public.clients where org_id = p_org_id and id = i.client_id for share;
  if not found or length(btrim(buyer.name)) < 1 then
    raise exception 'Buyer required';
  end if;
  -- An abbreviated tax invoice carries no buyer tax ID.
  buyer_tax := case when doc_type is distinct from 'ABB' then private.tax_id_for_issue(p_org_id, 'client', buyer.id) end;

  seller_branch_label := profile.branch_label;
  seller_address := profile.business_address;
  pos_reg_no := null;
  buyer_json := jsonb_build_object(
    'id', buyer.id,
    'name', buyer.name,
    'address', buyer.billing_address,
    'taxId', buyer_tax,
    'branchLabel', buyer.branch_label
  ) || case when buyer.branch_code is not null then jsonb_build_object('branchCode', buyer.branch_code) else '{}'::jsonb end;

  if doc_type is not null then
    if not profile.vat_registered or seller_tax is null or seller_tax !~ '^[0-9]{13}$' then
      raise exception 'VAT registration and a 13-digit seller tax ID required for a tax invoice';
    end if;
  end if;

    template_branch := nullif(btrim(profile.tax_invoice_template->>'branch_code'), '');
    branch := coalesce(req_branch, i.branch_code, (select q.branch_code from public.quotes q where q.org_id=p_org_id and q.id=i.source_quote_id), template_branch, case when doc_type is null then '00000' end);
    if branch is null or branch !~ '^[0-9]{5}$' then
      raise exception 'Save a 5-digit branch code (00000 for head office) before issuing a tax invoice';
    end if;

    select * into branch_row from public.org_branches
      where org_id = p_org_id and branch_code = branch
      for share;
    if found then
      if not branch_row.active then
        raise exception 'Branch % is inactive', branch;
      end if;
      seller_branch_label := branch_row.name;
      seller_address := coalesce(nullif(btrim(branch_row.address), ''), profile.business_address);
      pos_reg_no := nullif(btrim(branch_row.pos_registration_no), '');
    else
      if branch is distinct from template_branch and not (doc_type is null and branch='00000') then
        raise exception 'Branch % is not registered on the business profile', branch;
      end if;
      seller_branch_label := coalesce(
        nullif(btrim(profile.branch_label), ''),
        case when branch = '00000' then 'สำนักงานใหญ่' else 'สาขาที่ ' || branch end
      );
    end if;

  if doc_type is not null then


    if not exists(
      select 1 from public.invoice_items where org_id = p_org_id and invoice_id = i.id and tax_rate_bps > 0
    ) then
      raise exception 'A tax invoice needs at least one VAT line';
    end if;

    if doc_type = 'TX' then
      if buyer.billing_address is null or length(btrim(buyer.billing_address)) < 1 then
        raise exception 'Buyer address required for a full tax invoice';
      end if;
      if buyer_tax is not null and buyer_tax !~ '^[0-9]{13}$' then
        raise exception 'Buyer tax ID must be 13 digits';
      end if;
      if buyer.branch_code is not null and buyer.branch_code !~ '^[0-9]{5}$' then
        raise exception 'Buyer branch code must be 5 digits';
      end if;
    else
      if not i.prices_include_vat then
        raise exception 'ABB requires VAT-inclusive prices';
      end if;
      if not coalesce(branch_row.abb_eligible,false) then
        raise exception 'Confirm branch eligibility for abbreviated tax invoices before issuing ABB';
      end if;
      buyer_json := jsonb_build_object(
        'id', buyer.id,
        'name', buyer.name,
        'address', null,
        'taxId', null,
        'branchLabel', null,
        'branchCode', null
      );
    end if;
  end if;

  if exists(
    select 1 from public.invoice_items
    where org_id = p_org_id and invoice_id = i.id
      and (description is null or length(btrim(description)) < 1 or quantity <= 0)
  ) then
    raise exception 'Valid complete priced lines required';
  end if;

  select coalesce(sum(amount_satang), 0),
         jsonb_agg(
           jsonb_build_object(
             'description', description,
             'quantity', quantity,
             'unit', unit,
             'unitPriceSatang', unit_price_satang,
             'amountSatang', amount_satang,
             'position', position,
             'taxRateBps', tax_rate_bps
           ) order by position, id
         )
    into subtotal, lines
    from public.invoice_items
    where org_id = p_org_id and invoice_id = i.id;

  select private.document_tax_totals(
           jsonb_agg(jsonb_build_object('amount_satang', amount_satang, 'tax_rate_bps', tax_rate_bps)),
           i.discount_satang,
           i.prices_include_vat,
           i.wht_rate_bps
         )
    into totals
    from public.invoice_items
    where org_id = p_org_id and invoice_id = i.id;

  if lines is null
    or subtotal > 9007199254740991
    or i.discount_satang > subtotal
    or i.amount_satang <= 0
    or i.amount_satang <> (totals->>'amountDueSatang')::bigint then
    raise exception 'Valid complete priced lines required';
  end if;

  i.issue_date := today;
  yr := extract(year from today);
  num := private.allocate_branch_document_number(p_org_id,coalesce(doc_type,'INV'),yr,branch);

  doc := jsonb_build_object(
    'version', 1,
    'kind', 'operational_invoice',
    'seller', jsonb_build_object(
      'legalName', profile.legal_name,
      'address', seller_address,
      'taxId', seller_tax,
      'taxStatus', profile.tax_status,
      'vatRegistered', profile.vat_registered,
      'branchCode', branch,
      'branchLabel', seller_branch_label
    ),
    'buyer', buyer_json,
    'document', jsonb_build_object(
      'number', num,
      'issueDate', i.issue_date,
      'dueDate', i.due_date,
      'notes', i.notes,
      'subtotalSatang', subtotal,
      'discountSatang', i.discount_satang,
      'totalSatang', i.total_satang,
      'vatSatang', i.vat_satang,
      'whtSatang', i.wht_satang,
      'whtRateBps', i.wht_rate_bps,
      'amountDueSatang', i.amount_satang,
      'pricesIncludeVat', i.prices_include_vat,
      'vatByRate', i.tax_breakdown
    ),
    'lines', lines
  );

  if doc_type is not null then
    tax_json := jsonb_build_object(
      'docType', doc_type,
      'branchCode', branch,
      'copyLabel', coalesce(nullif(btrim(profile.tax_invoice_template->>'copy_label'), ''), 'ต้นฉบับ')
    ) || case when pos_reg_no is not null then jsonb_build_object('posRegistrationNo', pos_reg_no) else '{}'::jsonb end;
    doc := doc || jsonb_build_object('taxInvoice', tax_json);
  end if;

  insert into public.invoice_snapshots(org_id, invoice_id, source_version, number, snapshot, issued_by)
    values (p_org_id, i.id, i.version, num, doc, auth.uid())
    returning id into target;

  update public.invoices
    set number = num,
        branch_code = coalesce(branch, i.branch_code),
        issue_date = today,
        status = 'sent',
        issued_snapshot_id = target
    where org_id = p_org_id and id = i.id;

  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (
      p_org_id,
      auth.uid(),
      'invoice',
      i.id,
      'invoice_issued',
      case when doc_type is null then 'Issued frozen operational invoice' else 'Issued frozen tax invoice (' || doc_type || '); not an e-Tax Invoice' end,
      jsonb_build_object('snapshotId', target, 'sourceVersion', i.version, 'number', num)
        || case when doc_type is null then '{}'::jsonb else jsonb_build_object('docType', doc_type, 'branchCode', branch) end
    );

  update public.invoice_issue_requests set snapshot_id = target where org_id = p_org_id and key = p_key;
  return target;
end;
$function$;

-- Adopted legacy invoices snapshot the full tax IDs the same way.
CREATE OR REPLACE FUNCTION public.adopt_legacy_invoice(p_org_id uuid, p_invoice_id uuid, p_expected_version integer, p_key uuid, p_reason text)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare i public.invoices;adopted public.invoices;profile public.org_settings;buyer public.clients;cmd public.payment_command_results;req jsonb;target uuid;lines jsonb;doc jsonb;seller_name text;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only staff may adopt legacy invoices';end if;
  if p_key is null or p_expected_version is null or p_expected_version<1 or p_reason is null or length(btrim(p_reason)) not between 1 and 1000 then raise exception 'Invalid legacy adoption command';end if;
  select * into i from public.invoices where org_id=p_org_id and id=p_invoice_id for no key update;
  if not found then raise exception 'Invoice unavailable';end if;
  req:=jsonb_build_object('operation','legacy_invoice_adoption','invoice',i.id,'version',p_expected_version,'reason',btrim(p_reason));
  insert into public.payment_command_results(org_id,key,request) values(p_org_id,p_key,req) on conflict do nothing;
  select * into cmd from public.payment_command_results where org_id=p_org_id and key=p_key for update;
  if cmd.request<>req then raise exception 'Idempotency conflict';end if;
  if cmd.result is not null then return cmd.result;end if;
  if i.issued_snapshot_id is not null or i.status not in ('sent','overdue','partially_paid','paid') or i.version<>p_expected_version then raise exception 'Legacy payable invoice at expected version required';end if;
  select * into profile from public.org_settings where org_id=p_org_id for share;
  select coalesce(nullif(btrim(profile.legal_name),''),name) into seller_name from public.organizations where id=p_org_id for share;
  select * into buyer from public.clients where org_id=p_org_id and id=i.client_id for share;
  if not found then raise exception 'Buyer required';end if;
  select coalesce(jsonb_agg(jsonb_build_object('description',description,'quantity',quantity,'unit',unit,'unitPriceSatang',unit_price_satang,'amountSatang',amount_satang,'position',position,'taxRateBps',tax_rate_bps) order by position,id),'[]') into lines from public.invoice_items where org_id=p_org_id and invoice_id=i.id;
  doc:=jsonb_build_object('version',1,'kind','legacy_operational_invoice',
    'legacy',jsonb_build_object('reason',btrim(p_reason),'adoptedAt',now(),'profilesCapturedAt',now(),'originalInvoice',to_jsonb(i)-array['version','updated_at','issued_snapshot_id']),
    'seller',jsonb_build_object('legalName',seller_name,'address',coalesce(profile.business_address,''),'taxId',private.tax_id_for_issue(p_org_id,'org',p_org_id),'taxStatus','unknown','vatRegistered',false,'branchLabel',profile.branch_label),
    'buyer',jsonb_build_object('id',buyer.id,'name',buyer.name,'address',buyer.billing_address,'taxId',private.tax_id_for_issue(p_org_id,'client',buyer.id),'branchLabel',buyer.branch_label),
    'document',jsonb_build_object('number',i.number,'issueDate',i.issue_date,'dueDate',i.due_date,'notes',i.notes,'subtotalSatang',i.subtotal_satang,'discountSatang',i.discount_satang,'totalSatang',i.total_satang,'vatSatang',i.vat_satang,'whtSatang',i.wht_satang,'whtRateBps',i.wht_rate_bps,'amountDueSatang',i.amount_satang,'pricesIncludeVat',i.prices_include_vat,'vatByRate',i.tax_breakdown),'lines',lines);
  insert into public.invoice_snapshots(org_id,invoice_id,source_version,number,snapshot,issued_by) values(p_org_id,i.id,i.version,i.number,doc,auth.uid()) returning id into target;
  update public.invoices set issued_snapshot_id=target where org_id=p_org_id and id=i.id returning * into adopted;
  if adopted.issued_snapshot_id is distinct from target or to_jsonb(adopted)-array['version','updated_at','issued_snapshot_id'] is distinct from to_jsonb(i)-array['version','updated_at','issued_snapshot_id'] then raise exception 'Legacy adoption must preserve original invoice';end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'invoice',i.id,'invoice_legacy_adopted','Adopted historical invoice without reissuing or changing receipt evidence',jsonb_build_object('snapshotId',target,'sourceVersion',i.version,'number',i.number,'reason',btrim(p_reason),'profilesCapturedAt',now()));
  update public.payment_command_results set result=target where org_id=p_org_id and key=p_key;
  return target;
end;
$function$;

-- Issued payroll certificates keep the full payer and employee tax IDs.
CREATE OR REPLACE FUNCTION public.payroll_issue_tax_certificate(p_org_id uuid, p_employee_id uuid, p_tax_year integer, p_signer_name text, p_signer_position text)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare payer public.org_settings; who public.payroll_tax_profiles; latest public.payroll_tax_certificates; new_id uuid;
  slip_count integer; income bigint; tax bigint; social bigint; position_in_form integer; next_seq integer;
  who_name text; who_address text; payer_tax text; who_tax text; signer text:=btrim(coalesce(p_signer_name,'')); signer_role text:=btrim(coalesce(p_signer_position,''));
begin
  if not private.payroll_access(p_org_id) then raise exception 'Payroll access required'; end if;
  if not private.is_org_finance(p_org_id) then raise exception 'Only owners, admins, and accountants can issue withholding certificates'; end if;
  if p_employee_id is null or p_tax_year is null or p_tax_year not between 2000 and 9998 or signer='' then raise exception 'Invalid certificate'; end if;
  -- One issue at a time per workspace, so numbers have no gaps or duplicates.
  perform 1 from public.organizations where id=p_org_id for no key update;
  select * into payer from public.org_settings where org_id=p_org_id;
  if nullif(btrim(payer.legal_name),'') is null or payer.tax_id is null or nullif(btrim(payer.business_address),'') is null then raise exception 'Payer tax identity is incomplete'; end if;
  select * into who from public.payroll_tax_profiles where org_id=p_org_id and employee_id=p_employee_id and tax_year=p_tax_year;
  if not found or who.tax_id='' or who.first_name='' or who.last_name='' or who.amphur='' or who.province='' or who.postal_code='' then raise exception 'Employee tax identity is incomplete'; end if;
  payer_tax := private.tax_id_for_issue(p_org_id,'org',p_org_id);
  who_tax := private.tax_id_for_issue(p_org_id,'payroll',p_employee_id,p_tax_year);
  select count(*),coalesce(sum(s.gross_satang),0) into slip_count,income
    from public.payroll_payslips s join public.payroll_runs r on r.org_id=s.org_id and r.id=s.run_id
    where s.org_id=p_org_id and s.employee_id=p_employee_id and r.status='posted' and r.pay_date>=make_date(p_tax_year,1,1) and r.pay_date<make_date(p_tax_year+1,1,1);
  if slip_count=0 then raise exception 'No posted payments to certify'; end if;
  select coalesce(sum(private.payroll_satang(l->'amountSatang')) filter(where l->>'code'='withholding_tax'),0),
         coalesce(sum(private.payroll_satang(l->'amountSatang')) filter(where l->>'code'='social_security'),0)
    into tax,social
    from public.payroll_payslips s join public.payroll_runs r on r.org_id=s.org_id and r.id=s.run_id cross join lateral jsonb_array_elements(s.lines) l
    where s.org_id=p_org_id and s.employee_id=p_employee_id and r.status='posted' and r.pay_date>=make_date(p_tax_year,1,1) and r.pay_date<make_date(p_tax_year+1,1,1) and l->>'type'='deduction';
  if income<0 or tax<0 or social<0 then raise exception 'Certificate amounts must not be negative'; end if;
  -- Position of the employee in the annual PND.1 Kor attachment, which lists employees by id.
  select count(distinct s.employee_id) into position_in_form
    from public.payroll_payslips s join public.payroll_runs r on r.org_id=s.org_id and r.id=s.run_id
    where s.org_id=p_org_id and s.employee_id<=p_employee_id and r.status='posted' and r.pay_date>=make_date(p_tax_year,1,1) and r.pay_date<make_date(p_tax_year+1,1,1);
  who_name:=concat_ws(' ',nullif(who.title,''),who.first_name,who.last_name);
  who_address:=concat_ws(' ',nullif(who.address_no,''),nullif(who.street,''),nullif(who.tambon,''),who.amphur,who.province,who.postal_code);
  select * into latest from public.payroll_tax_certificates where org_id=p_org_id and employee_id=p_employee_id and tax_year=p_tax_year order by seq desc limit 1;
  if found and latest.payer_name=btrim(payer.legal_name) and latest.payer_tax_id=payer_tax and latest.payer_address=btrim(payer.business_address)
     and latest.employee_name=who_name and latest.employee_tax_id=who_tax and latest.employee_address=who_address
     and latest.income_satang=income and latest.tax_satang=tax and latest.social_security_satang=social and latest.form_seq=position_in_form
     and latest.signer_name=signer and latest.signer_position=signer_role then
    return latest.id;
  end if;
  select coalesce(max(seq),0)+1 into next_seq from public.payroll_tax_certificates where org_id=p_org_id and tax_year=p_tax_year;
  insert into public.payroll_tax_certificates(org_id,employee_id,tax_year,seq,form_seq,payer_name,payer_tax_id,payer_address,employee_name,employee_tax_id,employee_address,income_satang,tax_satang,social_security_satang,signer_name,signer_position,issued_by)
    values(p_org_id,p_employee_id,p_tax_year,next_seq,position_in_form,btrim(payer.legal_name),payer_tax,btrim(payer.business_address),who_name,who_tax,who_address,income,tax,social,signer,signer_role,auth.uid())
    returning id into new_id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'payroll_tax_certificate',new_id,'issued','Issued an annual withholding certificate');
  return new_id;
end;
$function$;

-- Signed vendor certificates keep the full payer and payee tax IDs.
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
$function$;

-- Migration reports compare the masked tax ID the client row now holds.
CREATE OR REPLACE FUNCTION public.customer_migration(p_org_id uuid, p_command text, p_data jsonb DEFAULT '{}'::jsonb)
 RETURNS jsonb
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare
  batch public.customer_migration_batches;
  tracked public.customer_migration_records;
  customer public.clients;
  item jsonb; input_rows jsonb; profile jsonb;
  issues jsonb := '[]'; details jsonb := '[]';
  source_name text; fingerprint text; row_digest text; problem text;
  seen text[] := '{}'; duplicates int := 0; inserted int := 0; total_before int; row_number int;
  fk record; predicate text; dependent boolean;
begin
  if p_command in ('approve','import','rollback') then
    perform private.require_module_action(p_org_id,'import',case p_command when 'approve' then 'approve' when 'rollback' then 'delete' else 'create' end);
  end if;
  if not private.is_org_staff(p_org_id) or not private.has_any_module(p_org_id,array['import']) then
    raise exception 'Owner/admin import access required' using errcode='42501';
  end if;
  if p_command is null or p_command not in ('preview','approve','import','report','rollback','list')
    or p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>1000000 then
    raise exception 'Invalid migration command';
  end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text,216));
  if p_command='list' then
    return coalesce((select jsonb_agg(to_jsonb(b) - 'rows' order by b.approved_at desc,b.id) from
      (select * from public.customer_migration_batches where org_id=p_org_id order by approved_at desc,id limit 50) b),'[]');
  end if;
  if p_command in ('preview','approve') then
    source_name := btrim(p_data->>'source'); input_rows := p_data->'rows'; profile := p_data->'profile';
    if source_name is null or length(source_name) not between 1 and 100 or source_name ~ '[[:cntrl:]]'
      or input_rows is null or jsonb_typeof(input_rows)<>'array'
      or profile is null or jsonb_typeof(profile)<>'object' or octet_length(profile::text)>16000 then
      raise exception 'Supply source, mapping profile and customer rows';
    end if;
    if jsonb_array_length(input_rows) not between 1 and 1000 then raise exception 'Supply 1 to 1000 customer rows'; end if;
    select count(*) into total_before from public.clients where org_id=p_org_id;
    row_number := 1;
    for item in select value from jsonb_array_elements(input_rows) loop
      row_number := row_number+1; problem := null;
      if jsonb_typeof(item)<>'object' or jsonb_typeof(item->'source_key') is distinct from 'string'
        or length(btrim(item->>'source_key')) not between 1 and 100 or item->>'source_key' ~ '[[:cntrl:]]' then
        problem := 'Source key is required, at most 100 characters, without control characters.';
      elsif jsonb_typeof(item->'name') is distinct from 'string' or length(btrim(item->>'name')) not between 1 and 200 then
        problem := 'Customer name is required and must be 200 characters or fewer.';
      elsif (item->'tax_id' is distinct from 'null'::jsonb and (jsonb_typeof(item->'tax_id') is distinct from 'string' or item->>'tax_id' !~ '^[0-9]{13}$')) then
        problem := 'Tax ID must be null or 13 digits.';
      elsif (item->'billing_address' is distinct from 'null'::jsonb and (jsonb_typeof(item->'billing_address') is distinct from 'string' or length(item->>'billing_address')>1000)) then
        problem := 'Billing address must be null or at most 1000 characters.';
      elsif item->>'source_key' <> btrim(item->>'source_key') or item->>'name' <> btrim(item->>'name') then
        problem := 'Trim source keys and customer names before preview.';
      elsif item->>'source_key'=any(seen) then problem := 'Source key is repeated in this file.';
      end if;
      if problem is not null then
        issues := issues || jsonb_build_object('row',row_number,'message',problem);
        continue;
      end if;
      seen := array_append(seen,item->>'source_key');
      row_digest := encode(sha256(convert_to((item - 'row')::text,'UTF8')),'hex');
      select * into tracked from public.customer_migration_records where org_id=p_org_id and source=source_name and source_key=item->>'source_key';
      if found and problem is null then
        if tracked.row_hash<>row_digest then problem := 'Source key already imported with different values.';
        elsif not exists(select 1 from public.clients c where c.org_id=p_org_id and c.id=tracked.client_id and to_jsonb(c)=tracked.snapshot) then
          problem := 'Previously imported customer changed or is missing; reconcile before retrying.';
        else duplicates := duplicates+1; end if;
      end if;
      if problem is not null then issues := issues || jsonb_build_object('row',row_number,'message',problem); end if;
    end loop;
    if jsonb_array_length(issues)=0 then
      -- Exercise the real inserts and triggers; the exception rolls the whole preview back.
      begin
        row_number := 1;
        for item in select value from jsonb_array_elements(input_rows) loop
          row_number := row_number+1;
          if exists(select 1 from public.customer_migration_records where org_id=p_org_id and source=source_name and source_key=item->>'source_key') then continue; end if;
          insert into public.clients(org_id,owner,name,tax_id,billing_address,source)
            values(p_org_id,auth.uid(),item->>'name',item->>'tax_id',item->>'billing_address','migration');
        end loop;
        raise exception using errcode='ZX216',message='Rollback migration preview';
      exception when sqlstate 'ZX216' then null;
        when others then issues := issues || jsonb_build_object('row',row_number,'message',sqlerrm);
      end;
    end if;
    if p_command='preview' then
      return jsonb_build_object('rows',jsonb_array_length(input_rows),'duplicates',duplicates,'errors',issues,
        'before',total_before,'after',total_before+case when jsonb_array_length(issues)=0 then jsonb_array_length(input_rows)-duplicates else 0 end);
    end if;
    if jsonb_array_length(issues)>0 then raise exception 'Migration validation failed: %',issues; end if;
    select encode(sha256(convert_to(jsonb_build_object('profile',profile,'rows',jsonb_agg(value - 'row' order by value->>'source_key' collate "C"))::text,'UTF8')),'hex')
      into fingerprint from jsonb_array_elements(input_rows);
    insert into public.customer_migration_batches(org_id,source,digest,profile,rows,approved_by)
      values(p_org_id,source_name,fingerprint,profile,input_rows,auth.uid()) on conflict(org_id,source,digest) do nothing
      returning * into batch;
    if found then
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(p_org_id,auth.uid(),'customer_migration',batch.id,'migration_approved','Approved customer field mapping and rows');
    end if;
    select * into batch from public.customer_migration_batches where org_id=p_org_id and source=source_name and digest=fingerprint;
    return jsonb_build_object('id',batch.id,'state',batch.state);
  end if;
  select * into batch from public.customer_migration_batches where org_id=p_org_id and id=(p_data->>'id')::uuid for update;
  if not found then raise exception 'Migration batch not found'; end if;
  if p_command='import' then
    if batch.state='reverted' then raise exception 'Reverted batches cannot be imported; approve a new source version'; end if;
    if batch.state='approved' then
      for item in select value from jsonb_array_elements(batch.rows) loop
        row_digest := encode(sha256(convert_to((item - 'row')::text,'UTF8')),'hex');
        select * into tracked from public.customer_migration_records where org_id=p_org_id and source=batch.source and source_key=item->>'source_key';
        if found then
          if tracked.row_hash<>row_digest or not exists(select 1 from public.clients c where c.org_id=p_org_id and c.id=tracked.client_id and to_jsonb(c)=tracked.snapshot) then
            raise exception 'Source key conflict or changed customer; run a new preview';
          end if;
          continue;
        end if;
        insert into public.clients(org_id,owner,name,tax_id,billing_address,source)
          values(p_org_id,auth.uid(),item->>'name',item->>'tax_id',item->>'billing_address','migration') returning * into customer;
        insert into public.customer_migration_records(org_id,source,source_key,row_hash,batch_id,client_id,snapshot)
          values(p_org_id,batch.source,item->>'source_key',row_digest,batch.id,customer.id,to_jsonb(customer));
        inserted := inserted+1;
      end loop;
      update public.customer_migration_batches set state='imported',imported_at=now() where id=batch.id;
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(p_org_id,auth.uid(),'customer_migration',batch.id,'migration_imported','Imported approved customer batch');
    end if;
    return jsonb_build_object('id',batch.id,'state','imported','inserted',inserted);
  elsif p_command='report' then
    for item in select value from jsonb_array_elements(batch.rows) loop
      select * into tracked from public.customer_migration_records where org_id=p_org_id and source=batch.source and source_key=item->>'source_key';
      select * into customer from public.clients where org_id=p_org_id and id=tracked.client_id;
      details := details || jsonb_build_object('row',item->'row','source_key',item->>'source_key','client_id',customer.id,
        'expected',jsonb_set(item - 'row' - 'source_key','{tax_id}',coalesce(to_jsonb(private.mask_tax_id(item->>'tax_id')),'null'::jsonb)),'actual',case when customer.id is null then null else jsonb_build_object('name',customer.name,'tax_id',customer.tax_id,'billing_address',customer.billing_address) end,
        'matches',customer.id is not null and tracked.row_hash=encode(sha256(convert_to((item - 'row')::text,'UTF8')),'hex')
          and customer.name=item->>'name' and customer.tax_id is not distinct from private.mask_tax_id(item->>'tax_id') and customer.billing_address is not distinct from item->>'billing_address');
    end loop;
    return jsonb_build_object('state',batch.state,'rows',details,'differences',(select count(*) from jsonb_array_elements(details) where value->>'matches'='false'));
  elsif p_command='rollback' then
    if batch.state='reverted' then return jsonb_build_object('state','reverted','removed',0); end if;
    if batch.state<>'imported' then raise exception 'Import the batch before rollback'; end if;
    -- Polymorphic links have no customer FK; table locks close their insert race.
    lock table public.record_notes,public.record_attachments,public.knowledge_note_links,storage.objects in share row exclusive mode;
    for tracked in select * from public.customer_migration_records where org_id=p_org_id and batch_id=batch.id order by client_id loop
      select * into customer from public.clients where org_id=p_org_id and id=tracked.client_id for update;
      if not found or to_jsonb(customer)<>tracked.snapshot then raise exception 'Rollback refused: imported customer changed or is missing'; end if;
      if exists(select 1 from public.customer_migration_batches b, jsonb_array_elements(b.rows) r where b.org_id=p_org_id and b.id<>batch.id and b.source=batch.source and b.state='imported' and r->>'source_key'=tracked.source_key) then
        raise exception 'Rollback refused: another imported batch uses this customer';
      end if;
      if exists(select 1 from public.record_notes where org_id=p_org_id and record_type='client' and record_id=customer.id)
        or exists(select 1 from public.record_attachments where org_id=p_org_id and record_type='client' and record_id=customer.id)
        or exists(select 1 from public.knowledge_note_links where org_id=p_org_id and target_kind='customer' and (target_id=customer.id or target_ref=customer.id::text))
        or exists(select 1 from storage.objects where bucket_id='record-attachments' and name like p_org_id::text||'/client/'||customer.id::text||'/%') then
        raise exception 'Rollback refused: imported customer has dependent records';
      end if;
      -- Inspect every FK, including cascade/set-null relations added by future modules.
      for fk in select conrelid,conkey,confkey from pg_catalog.pg_constraint where contype='f' and confrelid='public.clients'::regclass loop
        select string_agg(format('d.%I = c.%I',a.attname,b.attname),' and ' order by k.n) into predicate
          from unnest(fk.conkey,fk.confkey) with ordinality k(src,dst,n)
          join pg_catalog.pg_attribute a on a.attrelid=fk.conrelid and a.attnum=k.src
          join pg_catalog.pg_attribute b on b.attrelid='public.clients'::regclass and b.attnum=k.dst;
        execute format('select exists(select 1 from %s d join public.clients c on %s where c.id=$1)',fk.conrelid::regclass,predicate) into dependent using customer.id;
        if dependent then raise exception 'Rollback refused: imported customer has dependent records'; end if;
      end loop;
    end loop;
    with removed as (delete from public.customer_migration_records where org_id=p_org_id and batch_id=batch.id returning client_id)
      delete from public.clients where org_id=p_org_id and id in(select client_id from removed);
    get diagnostics inserted = row_count;
    update public.customer_migration_batches set state='reverted',reverted_at=now(),reverted_by=auth.uid() where id=batch.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org_id,auth.uid(),'customer_migration',batch.id,'migration_reverted','Reverted unchanged unused customer batch');
    return jsonb_build_object('state','reverted','removed',inserted);
  end if;
  raise exception 'Invalid migration command';
end;
$function$;

-- Vendor migration checks compare the masked tax ID.
CREATE OR REPLACE FUNCTION private.migration_conflict(p_org_id uuid, p_entity text, p_source text, p_row jsonb)
 RETURNS text
 LANGUAGE plpgsql
 STABLE
 SET search_path TO ''
AS $function$
declare
  key_field text := case p_entity when 'gl_account' then 'code' when 'opening_balance' then 'account_code' else 'source_key' end;
  tracked public.migration_records;
begin
  select * into tracked from public.migration_records where org_id=p_org_id and entity=p_entity and source=p_source and source_key=p_row->>key_field;
  if found then
    if tracked.row_hash<>private.migration_hash(p_row) then return 'Source key already imported with different values.'; end if;
    if private.migration_actual(p_org_id,p_entity,tracked.target_id,tracked.source_key) is distinct from private.migration_expected(p_entity,p_row) then
      return 'Previously imported record changed or is missing; reconcile before retrying.';
    end if;
    return 'duplicate';
  end if;
  if p_entity='gl_account' and exists(select 1 from public.gl_accounts where org_id=p_org_id and code=p_row->>'code') then
    if private.migration_actual(p_org_id,p_entity,p_row->>'code',null) is distinct from private.migration_expected(p_entity,p_row) then
      return 'Account code already exists with a different name or type.';
    end if;
    return 'duplicate';
  end if;
  return null;
end;
$function$;

-- Vendor migration reports compare the masked tax ID.
CREATE OR REPLACE FUNCTION public.data_migration(p_org_id uuid, p_entity text, p_command text, p_data jsonb DEFAULT '{}'::jsonb)
 RETURNS jsonb
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare
  batch public.migration_batches;
  item jsonb; input_rows jsonb; profile jsonb; actual jsonb;
  issues jsonb := '[]'; details jsonb := '[]';
  source_name text; fingerprint text; problem text; failed_row text; target text; as_of date;
  key_field text := case p_entity when 'gl_account' then 'code' when 'opening_balance' then 'account_code' else 'source_key' end;
  seen text[] := '{}'; duplicates int := 0; inserted int := 0; total_before int; ordinal int := 1;
begin
  if not private.is_org_staff(p_org_id) or not private.has_any_module(p_org_id,array['import']) then
    raise exception 'Owner/admin import access required' using errcode='42501';
  end if;
  if p_entity is null or p_entity not in ('gl_account','vendor','product','opening_balance')
    or p_command is null or p_command not in ('preview','approve','import','report','list')
    or p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>1000000 then
    raise exception 'Invalid migration command';
  end if;
  if p_command in ('approve','import') then
    perform private.require_module_action(p_org_id,'import',case p_command when 'approve' then 'approve' else 'create' end);
  end if;
  -- Same workspace lock as customer migration: one migration command at a time.
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text,216));
  if p_command='list' then
    return coalesce((select jsonb_agg(to_jsonb(b) - 'rows' order by b.approved_at desc,b.id) from
      (select * from public.migration_batches where org_id=p_org_id and entity=p_entity order by approved_at desc,id limit 50) b),'[]');
  end if;
  if p_command in ('preview','approve') then
    source_name := btrim(p_data->>'source'); input_rows := p_data->'rows'; profile := p_data->'profile';
    if source_name is null or length(source_name) not between 1 and 100 or source_name ~ '[[:cntrl:]]'
      or input_rows is null or jsonb_typeof(input_rows)<>'array'
      or profile is null or jsonb_typeof(profile)<>'object' or octet_length(profile::text)>16000 then
      raise exception 'Supply source, mapping profile and rows';
    end if;
    if jsonb_array_length(input_rows) not between 1 and 1000 then raise exception 'Supply 1 to 1000 rows'; end if;
    if p_entity='opening_balance' then
      begin as_of := (profile->'options'->>'as_of')::date; exception when others then as_of := null; end;
      if as_of is null or not isfinite(as_of) then raise exception 'Choose the opening balance date'; end if;
    end if;
    for item in select value from jsonb_array_elements(input_rows) loop
      ordinal := ordinal+1; problem := null;
      if jsonb_typeof(item)<>'object' or jsonb_typeof(item->'row') is distinct from 'number'
        or jsonb_typeof(item->key_field) is distinct from 'string' or length(item->>key_field) not between 1 and 100
        or item->>key_field ~ '[[:cntrl:]]' or item->>key_field<>btrim(item->>key_field) then
        problem := 'Source key is required, trimmed, at most 100 characters, without control characters.';
      elsif item->>key_field=any(seen) then problem := 'Source key is repeated in this file.';
      else
        seen := array_append(seen,item->>key_field);
        problem := private.migration_conflict(p_org_id,p_entity,source_name,item);
        if problem='duplicate' then duplicates := duplicates+1; problem := null; end if;
      end if;
      if problem is not null then
        issues := issues || jsonb_build_object('row',case when jsonb_typeof(item->'row')='number' then item->'row' else to_jsonb(ordinal) end,'message',problem);
      end if;
    end loop;
    if jsonb_array_length(issues)=0 then
      -- Exercise the real inserts, triggers and journal checks; the exception rolls all of it back.
      begin
        perform private.migration_apply(p_org_id,p_entity,source_name,input_rows,null,as_of);
        raise exception using errcode='ZX216',message='Rollback migration preview';
      exception when sqlstate 'ZX216' then null;
        when sqlstate 'ZX217' then
          get stacked diagnostics problem = message_text, failed_row = pg_exception_detail;
          issues := issues || jsonb_build_object('row',failed_row::int,'message',problem);
      end;
    end if;
    total_before := case p_entity
      when 'gl_account' then (select count(*) from public.gl_accounts where org_id=p_org_id)
      when 'vendor' then (select count(*) from public.vendors where org_id=p_org_id)
      when 'product' then (select count(*) from public.products where org_id=p_org_id)
      else (select count(*) from public.journal_entries where org_id=p_org_id) end;
    if p_command='preview' then
      return jsonb_build_object('rows',jsonb_array_length(input_rows),'duplicates',duplicates,'errors',issues,'before',total_before,
        'after',total_before+case when jsonb_array_length(issues)>0 then 0 when p_entity='opening_balance' then (jsonb_array_length(input_rows)>duplicates)::int
          else jsonb_array_length(input_rows)-duplicates end,
        'totals',private.migration_totals(input_rows));
    end if;
    if jsonb_array_length(issues)>0 then raise exception 'Migration validation failed: %',issues; end if;
    select encode(sha256(convert_to(jsonb_build_object('profile',profile,'rows',jsonb_agg(value - 'row' order by value->>key_field collate "C"))::text,'UTF8')),'hex')
      into fingerprint from jsonb_array_elements(input_rows);
    insert into public.migration_batches(org_id,entity,source,digest,profile,rows,approved_by)
      values(p_org_id,p_entity,source_name,fingerprint,profile,input_rows,auth.uid()) on conflict(org_id,entity,source,digest) do nothing
      returning * into batch;
    if found then
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(p_org_id,auth.uid(),'data_migration',batch.id,'migration_approved','Approved '||replace(p_entity,'_',' ')||' field mapping and rows');
    end if;
    select * into batch from public.migration_batches where org_id=p_org_id and entity=p_entity and source=source_name and digest=fingerprint;
    return jsonb_build_object('id',batch.id,'state',batch.state);
  end if;
  begin
    select * into batch from public.migration_batches where org_id=p_org_id and entity=p_entity and id=(p_data->>'id')::uuid for update;
  exception when invalid_text_representation then null;
  end;
  if batch.id is null then raise exception 'Migration batch not found'; end if;
  if p_command='import' then
    if batch.state='approved' then
      for item in select value from jsonb_array_elements(batch.rows) loop
        problem := private.migration_conflict(p_org_id,p_entity,batch.source,item);
        if problem is not null and problem<>'duplicate' then raise exception 'Row %: % Run a new dry run.',item->>'row',problem; end if;
      end loop;
      begin
        inserted := private.migration_apply(p_org_id,p_entity,batch.source,batch.rows,batch.id,(batch.profile->'options'->>'as_of')::date);
      exception when sqlstate 'ZX217' then
        get stacked diagnostics problem = message_text, failed_row = pg_exception_detail;
        raise exception '%', case when failed_row='0' then problem else 'Row '||failed_row||': '||problem end;
      end;
      update public.migration_batches set state='imported',imported_at=now() where id=batch.id;
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(p_org_id,auth.uid(),'data_migration',batch.id,'migration_imported','Imported approved '||replace(p_entity,'_',' ')||' batch');
    end if;
    return jsonb_build_object('id',batch.id,'state','imported','inserted',inserted);
  end if;
  -- report
  for item in select value from jsonb_array_elements(batch.rows) loop
    select private.migration_actual(p_org_id,p_entity,coalesce(r.target_id,case when p_entity='gl_account' then item->>'code' end),item->>key_field),r.target_id
      into actual,target
      from (select 1) one left join public.migration_records r
        on r.org_id=p_org_id and r.entity=p_entity and r.source=batch.source and r.source_key=item->>key_field;
    details := details || jsonb_build_object('row',item->'row','source_key',item->>key_field,'target_id',target,
      'expected',private.migration_expected(p_entity,item),'actual',actual,'matches',actual is not distinct from private.migration_expected(p_entity,item));
  end loop;
  return jsonb_build_object('state',batch.state,'rows',details,
    'counts',jsonb_build_object('source',jsonb_array_length(batch.rows),
      'imported',(select count(*) from jsonb_array_elements(details) d where jsonb_typeof(d.value->'actual')='object')),
    'totals',jsonb_build_object('source',private.migration_totals(batch.rows),
      'imported',private.migration_totals((select coalesce(jsonb_agg(d.value->'actual'),'[]') from jsonb_array_elements(details) d))),
    'differences',(select count(*) from jsonb_array_elements(details) d where d.value->>'matches'='false'));
end;
$function$;

-- Tax ID envelopes join the bounded key rotation.
CREATE OR REPLACE FUNCTION public.privacy_rotation_commit(p_org uuid, p_actor uuid, p_item jsonb, p_ciphertext text, p_version text)
 RETURNS boolean
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare item record; changed integer;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode='42501'; end if;
  perform 1 from public.memberships where org_id=p_org and user_id=p_actor and role in ('owner','admin') and deactivated_at is null for share;
  if not found then raise exception 'Current workspace administrator required' using errcode='42501'; end if;
  if p_org is null or p_item is null or jsonb_typeof(p_item)<>'object' or octet_length(p_item::text)>1500000
    or p_version is null or p_version !~ '^[1-9][0-9]{0,3}$' or p_ciphertext is null
    or octet_length(p_ciphertext)>1400000 or p_ciphertext !~ '^p[12]\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$'
    or split_part(p_ciphertext,'.',2)<>p_version then
    raise exception 'Invalid rotated envelope' using errcode='22023';
  end if;
  perform 1 from public.organizations where id=p_org for update;
  select * into item from private.privacy_encrypted_fields where org_id=p_org
    and source=p_item->>'source' and id=p_item->>'id' and subject_id::text=p_item->>'subject_id'
    and purpose=p_item->>'purpose' and classification=p_item->>'classification' and ciphertext=p_item->>'ciphertext';
  if item.id is null then return false; end if;
  if split_part(p_ciphertext,'.',1)<>split_part(item.ciphertext,'.',1)
    or (split_part(p_ciphertext,'.',1)='p1' and octet_length(p_ciphertext)>65536) then
    raise exception 'Envelope format must be preserved' using errcode='22023';
  end if;
  case item.source
  when 'vault' then
    update public.privacy_vault set ciphertext=p_ciphertext where org_id=p_org and id::text=item.id and subject_id=item.subject_id and purpose=item.purpose and ciphertext=item.ciphertext;
  when 'clinic_profile' then
    update public.clinic_patients set profile_ciphertext=p_ciphertext where org_id=p_org and id::text=item.id and id=item.subject_id and 'clinic_care.profile'=item.purpose and profile_ciphertext=item.ciphertext;
  when 'clinic_health' then
    update public.clinic_patients set health_ciphertext=p_ciphertext where org_id=p_org and id::text=item.id and id=item.subject_id and 'clinic_care.health'=item.purpose and health_ciphertext=item.ciphertext;
  when 'fhir' then
    update public.clinic_fhir_resources set ciphertext=p_ciphertext where org_id=p_org and resource_id=item.id and patient_id=item.subject_id and 'clinic_fhir.'||resource_type=item.purpose and ciphertext=item.ciphertext;
  when 'employee_metadata' then
    update public.hr_employee_documents set metadata=p_ciphertext where org_id=p_org and id::text=item.id and employee_id=item.subject_id and 'employee_document_metadata'=item.purpose and metadata=item.ciphertext;
  when 'employee_document' then
    update public.hr_employee_documents set ciphertext=p_ciphertext where org_id=p_org and id::text=item.id and employee_id=item.subject_id and 'employee_document'=item.purpose and ciphertext=item.ciphertext;
  when 'tax_id' then
    update public.protected_tax_ids set ciphertext=p_ciphertext where org_id=p_org and record_id=item.subject_id
      and record_id::text||case when record_year<>0 then ':'||record_year::text else '' end=item.id and 'tax_id.'||source=item.purpose and ciphertext=item.ciphertext;
  when 'ssf_number' then
    update public.hr_ssf_employees set ssf_ciphertext=p_ciphertext where org_id=p_org and id::text=item.id and id=item.subject_id and item.purpose='hr_ssf.number' and ssf_ciphertext=item.ciphertext;
  else raise exception 'Unknown encrypted source' using errcode='22023';
  end case;
  get diagnostics changed=row_count;
  if changed=0 then return false; end if;
  insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
    values(p_org,p_actor,'privacy_rotation','rotated','Re-encrypted installation payload',
      jsonb_build_object('source',item.source,'recordId',item.id,'fromVersion',split_part(item.ciphertext,'.',2),'toVersion',p_version));
  return true;
end $function$;
-- Rotation inventory includes protected tax IDs.
create or replace view private.privacy_encrypted_fields as
 SELECT 'vault'::text AS source,
    privacy_vault.org_id,
    (privacy_vault.id)::text AS id,
    privacy_vault.subject_id,
    privacy_vault.purpose,
    privacy_vault.classification,
    privacy_vault.ciphertext
   FROM public.privacy_vault
  WHERE (privacy_vault.ciphertext IS NOT NULL)
UNION ALL
 SELECT 'clinic_profile'::text AS source,
    clinic_patients.org_id,
    (clinic_patients.id)::text AS id,
    clinic_patients.id AS subject_id,
    'clinic_care.profile'::text AS purpose,
    'health'::text AS classification,
    clinic_patients.profile_ciphertext AS ciphertext
   FROM public.clinic_patients
  WHERE (clinic_patients.profile_ciphertext IS NOT NULL)
UNION ALL
 SELECT 'clinic_health'::text AS source,
    clinic_patients.org_id,
    (clinic_patients.id)::text AS id,
    clinic_patients.id AS subject_id,
    'clinic_care.health'::text AS purpose,
    'health'::text AS classification,
    clinic_patients.health_ciphertext AS ciphertext
   FROM public.clinic_patients
  WHERE (clinic_patients.health_ciphertext IS NOT NULL)
UNION ALL
 SELECT 'fhir'::text AS source,
    clinic_fhir_resources.org_id,
    clinic_fhir_resources.resource_id AS id,
    clinic_fhir_resources.patient_id AS subject_id,
    ('clinic_fhir.'::text || clinic_fhir_resources.resource_type) AS purpose,
    'health'::text AS classification,
    clinic_fhir_resources.ciphertext
   FROM public.clinic_fhir_resources
  WHERE (clinic_fhir_resources.ciphertext IS NOT NULL)
UNION ALL
 SELECT 'employee_metadata'::text AS source,
    hr_employee_documents.org_id,
    (hr_employee_documents.id)::text AS id,
    hr_employee_documents.employee_id AS subject_id,
    'employee_document_metadata'::text AS purpose,
    'sensitive'::text AS classification,
    hr_employee_documents.metadata AS ciphertext
   FROM public.hr_employee_documents
  WHERE (hr_employee_documents.metadata IS NOT NULL)
UNION ALL
 SELECT 'employee_document'::text AS source,
    hr_employee_documents.org_id,
    (hr_employee_documents.id)::text AS id,
    hr_employee_documents.employee_id AS subject_id,
    'employee_document'::text AS purpose,
    'sensitive'::text AS classification,
    hr_employee_documents.ciphertext
   FROM public.hr_employee_documents
  WHERE (hr_employee_documents.ciphertext IS NOT NULL)
UNION ALL
 SELECT 'ssf_number'::text AS source,
    hr_ssf_employees.org_id,
    (hr_ssf_employees.id)::text AS id,
    hr_ssf_employees.id AS subject_id,
    'hr_ssf.number'::text AS purpose,
    'sensitive'::text AS classification,
    hr_ssf_employees.ssf_ciphertext AS ciphertext
   FROM public.hr_ssf_employees
  WHERE (hr_ssf_employees.ssf_ciphertext IS NOT NULL)
UNION ALL
 SELECT 'tax_id'::text AS source,
    protected_tax_ids.org_id,
    (protected_tax_ids.record_id)::text || CASE WHEN protected_tax_ids.record_year <> 0 THEN ':'::text || protected_tax_ids.record_year::text ELSE ''::text END AS id,
    protected_tax_ids.record_id AS subject_id,
    'tax_id.'::text || protected_tax_ids.source AS purpose,
    'sensitive'::text AS classification,
    protected_tax_ids.ciphertext
   FROM public.protected_tax_ids
  WHERE (protected_tax_ids.ciphertext IS NOT NULL);

-- Issuing certificates for many payees passes the server's reveal as a parameter.
create function public.issue_vendor_payment_certificates(p_org_id uuid,p_run_id uuid,p_signer_name text,p_signature_png text,
  p_authorized boolean,p_other_descriptions jsonb,p_validation_id uuid,p_tax_reveal jsonb)
returns uuid language plpgsql security definer set search_path='' as $$
begin
  if p_tax_reveal is not null and jsonb_typeof(p_tax_reveal)<>'array' then raise exception 'Invalid tax ID reveal' using errcode='22023'; end if;
  if p_tax_reveal is not null and jsonb_array_length(p_tax_reveal)>500 then raise exception 'Invalid tax ID reveal' using errcode='22023'; end if;
  perform set_config('obserp.tax_reveal',coalesce(p_tax_reveal,'[]'::jsonb)::text,true);
  return public.issue_vendor_payment_certificates(p_org_id,p_run_id,p_signer_name,p_signature_png,p_authorized,p_other_descriptions,p_validation_id);
end $$;
revoke all on function public.issue_vendor_payment_certificates(uuid,uuid,text,text,boolean,jsonb,uuid,jsonb) from public,anon,service_role;
grant execute on function public.issue_vendor_payment_certificates(uuid,uuid,text,text,boolean,jsonb,uuid,jsonb) to authenticated;
