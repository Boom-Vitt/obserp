create table public.org_branches (
  org_id uuid not null references public.organizations(id) on delete cascade,
  branch_code text not null constraint org_branches_code_check check (branch_code ~ '^[0-9]{5}$'),
  name text not null constraint org_branches_name_check check (length(btrim(name)) between 1 and 200),
  address text constraint org_branches_address_check check (address is null or length(btrim(address)) between 1 and 1000),
  pos_registration_no text constraint org_branches_pos_reg_check check (pos_registration_no is null or length(btrim(pos_registration_no)) between 1 and 40),
  active boolean not null default true,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  primary key (org_id, branch_code)
);

alter table public.org_branches enable row level security;
alter table public.org_branches force row level security;
revoke all on public.org_branches from public, anon, authenticated, service_role;
grant select on public.org_branches to authenticated;
create policy org_branches_read on public.org_branches
  for select to authenticated using (private.is_org_member(org_id));

alter table public.invoices
  add column branch_code text
    constraint invoices_branch_code_check check (branch_code is null or branch_code ~ '^[0-9]{5}$');

alter table public.clients
  add column branch_code text
    constraint clients_branch_code_check check (branch_code is null or branch_code ~ '^[0-9]{5}$');

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('org_branches', 'org_id', 'internal', 'unverified', true),
  ('org_branches', 'branch_code', 'internal', 'unverified', true),
  ('org_branches', 'name', 'internal', 'unverified', true),
  ('org_branches', 'address', 'personal', 'unverified', true),
  ('org_branches', 'pos_registration_no', 'internal', 'unverified', true),
  ('org_branches', 'active', 'internal', 'unverified', true),
  ('org_branches', 'created_at', 'internal', 'unverified', true),
  ('org_branches', 'updated_at', 'internal', 'unverified', true),
  ('invoices', 'branch_code', 'internal', 'unverified', true),
  ('clients', 'branch_code', 'personal', 'unverified', true);

insert into public.org_branches(org_id, branch_code, name, address, active)
select
  s.org_id,
  btrim(s.tax_invoice_template->>'branch_code'),
  coalesce(
    nullif(btrim(s.branch_label), ''),
    case when btrim(s.tax_invoice_template->>'branch_code') = '00000' then 'สำนักงานใหญ่' else 'สาขาที่ ' || btrim(s.tax_invoice_template->>'branch_code') end
  ),
  nullif(btrim(s.business_address), ''),
  true
from public.org_settings s
where btrim(coalesce(s.tax_invoice_template->>'branch_code', '')) ~ '^[0-9]{5}$'
on conflict (org_id, branch_code) do nothing;

alter table public.invoices disable trigger user;
update public.invoices i
set branch_code = s.snapshot->'taxInvoice'->>'branchCode'
from public.invoice_snapshots s
where i.org_id = s.org_id
  and i.issued_snapshot_id = s.id
  and i.branch_code is null
  and (s.snapshot->'taxInvoice'->>'branchCode') ~ '^[0-9]{5}$';
alter table public.invoices enable trigger user;

insert into public.document_counters(org_id, kind, year, value)
select
  dc.org_id,
  dc.kind || '-' || coalesce(
    (select btrim(s.tax_invoice_template->>'branch_code')
     from public.org_settings s
     where s.org_id = dc.org_id
       and btrim(coalesce(s.tax_invoice_template->>'branch_code', '')) ~ '^[0-9]{5}$'),
    '00000'
  ),
  dc.year,
  dc.value
from public.document_counters dc
where dc.kind in ('TX', 'ABB')
on conflict (org_id, kind, year) do update
  set value = greatest(document_counters.value, excluded.value);

delete from public.document_counters where kind in ('TX', 'ABB');

create or replace function private.reconcile_document_counters()
returns void language plpgsql security definer set search_path = '' as $$
begin
  insert into public.document_counters(org_id, kind, year, value)
    select org_id, kind_key, yr, max(seq)::bigint
    from (
      select org_id, parts[1] as kind_key, parts[2]::integer as yr, parts[3]::numeric as seq
      from (
        select org_id, regexp_match(number, '^(INV)-([0-9]{4})-([0-9]+)$') as parts from public.invoices
        union all select org_id, regexp_match(number, '^(INV)-([0-9]{4})-([0-9]+)$') from public.invoice_snapshots
        union all select org_id, regexp_match(number, '^(PO)-([0-9]{4})-([0-9]+)$') from public.purchase_orders
        union all select org_id, regexp_match(number, '^(EXP)-([0-9]{4})-([0-9]+)$') from public.expense_claims
      ) plain
      where parts is not null
      union all
      select org_id, parts[1] || '-' || parts[2] as kind_key, parts[3]::integer as yr, parts[4]::numeric as seq
      from (
        select org_id, regexp_match(number, '^(TX|ABB)-([0-9]{5})-([0-9]{4})-([0-9]+)$') as parts from public.invoices
        union all select org_id, regexp_match(number, '^(TX|ABB)-([0-9]{5})-([0-9]{4})-([0-9]+)$') from public.invoice_snapshots
      ) branched
      where parts is not null
    ) historical
    group by org_id, kind_key, yr
    on conflict (org_id, kind, year) do update set value = greatest(document_counters.value, excluded.value);
exception when numeric_value_out_of_range then
  raise exception 'Historical document number exceeds counter capacity';
end;
$$;
revoke all on function private.reconcile_document_counters() from public, anon, authenticated, service_role;
select private.reconcile_document_counters();

create or replace function private.guard_invoice_issue()
returns trigger language plpgsql set search_path = '' as $$
begin
  if tg_op = 'DELETE' then
    if old.issued_snapshot_id is not null and exists(select 1 from public.organizations where id = old.org_id) then
      raise exception 'Issued invoice must be retained';
    end if;
    return old;
  end if;
  if tg_op = 'INSERT' then
    if current_user in ('authenticated', 'service_role') and (new.status <> 'draft' or new.issued_snapshot_id is not null) then
      raise exception 'New invoice must be draft';
    end if;
    new.version := 1;
  else
    if old.issued_snapshot_id is null and old.status = 'cancelled' and new.status <> old.status then
      raise exception 'Cancelled draft is final';
    end if;
    if current_user in ('authenticated', 'service_role') and new.issued_snapshot_id is distinct from old.issued_snapshot_id then
      raise exception 'Invoice issuance requires the issue command';
    end if;
    if old.issued_snapshot_id is not null and new.status = 'cancelled' and old.status <> 'cancelled' then
      raise exception 'Issued invoice cancellation requires linked correction';
    end if;
    if old.issued_snapshot_id is not null and new.status = 'draft' then
      raise exception 'Issued invoice cannot return to draft';
    end if;
    if old.issued_snapshot_id is not null and (
      new.client_id <> old.client_id
      or new.project_id is distinct from old.project_id
      or new.number <> old.number
      or new.branch_code is distinct from old.branch_code
      or new.amount_satang <> old.amount_satang
      or new.discount_satang <> old.discount_satang
      or new.issue_date <> old.issue_date
      or new.due_date is distinct from old.due_date
      or new.notes is distinct from old.notes
    ) then
      raise exception 'Issued content is frozen; use linked correction';
    end if;
    new.version := old.version + 1;
  end if;
  if new.issued_snapshot_id is null then
    if new.status in ('sent', 'partially_paid', 'paid', 'overdue') then
      raise exception 'Payable state requires issue command';
    end if;
    if btrim(new.number) ~* '^(INV|TX|ABB)-([0-9]{5}-)?[0-9]{4}-[0-9]+$' then
      raise exception 'Invoice series numbers require issue command';
    end if;
    if new.number is null or btrim(new.number) = '' then
      new.number := 'DRAFT-' || new.id::text;
    end if;
  end if;
  if tg_op = 'UPDATE' and current_user in ('authenticated', 'service_role') and new.status <> old.status then
    raise exception 'Invoice status changes require a command';
  end if;
  return new;
end;
$$;

create function public.save_org_branch(
  p_org_id uuid,
  p_branch_code text,
  p_name text,
  p_address text,
  p_pos_registration_no text,
  p_active boolean
) returns void language plpgsql security definer set search_path = '' as $$
declare
  clean_code text := btrim(coalesce(p_branch_code, ''));
  clean_name text := btrim(coalesce(p_name, ''));
  clean_address text := nullif(btrim(coalesce(p_address, '')), '');
  clean_pos text := nullif(btrim(coalesce(p_pos_registration_no, '')), '');
begin
  if not private.is_org_staff(p_org_id) then
    raise exception 'Only owners and admins may manage company branches';
  end if;
  if clean_code !~ '^[0-9]{5}$' or length(clean_name) not between 1 and 200 or p_active is null then
    raise exception 'Enter a 5-digit branch code (00000 for head office) and branch name';
  end if;
  if clean_address is not null and length(clean_address) > 1000 then
    raise exception 'Branch address can be at most 1000 characters';
  end if;
  if clean_pos is not null and length(clean_pos) > 40 then
    raise exception 'POS registration number can be at most 40 characters';
  end if;
  perform 1 from public.org_settings where org_id = p_org_id for no key update;
  insert into public.org_branches(org_id, branch_code, name, address, pos_registration_no, active, updated_at)
    values (p_org_id, clean_code, clean_name, clean_address, clean_pos, p_active, now())
    on conflict (org_id, branch_code) do update
      set name = excluded.name,
          address = excluded.address,
          pos_registration_no = excluded.pos_registration_no,
          active = excluded.active,
          updated_at = now();
  if p_active then
    update public.org_settings
      set tax_invoice_template = jsonb_build_object(
        'seller_phone', coalesce(tax_invoice_template->>'seller_phone', ''),
        'branch_code', clean_code,
        'copy_label', coalesce(tax_invoice_template->>'copy_label', '')
      )
      where org_id = p_org_id
        and btrim(coalesce(tax_invoice_template->>'branch_code', '')) = '';
  end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (
      p_org_id,
      auth.uid(),
      'org_settings',
      p_org_id,
      'branch_saved',
      case when p_active then 'Saved company branch ' || clean_code else 'Deactivated company branch ' || clean_code end,
      jsonb_build_object('branchCode', clean_code, 'name', clean_name, 'active', p_active, 'hasPosRegistrationNo', clean_pos is not null)
    );
end;
$$;
revoke all on function public.save_org_branch(uuid, text, text, text, text, boolean) from public, anon, service_role;
grant execute on function public.save_org_branch(uuid, text, text, text, text, boolean) to authenticated;

create function public.ensure_pos_walk_in_client(p_org_id uuid)
returns uuid language plpgsql security definer set search_path = '' as $$
declare
  target_id uuid;
  walk_in_name constant text := 'ลูกค้าทั่วไป / Walk-in customer';
begin
  if not private.is_org_staff(p_org_id) or not (array['clients:access'] <@ public.my_permissions(p_org_id)) then
    raise exception 'Only owners and admins with client access may create a walk-in customer';
  end if;
  perform 1 from public.organizations where id = p_org_id for update;
  if not found then
    raise exception 'Organization unavailable';
  end if;
  select c.id into target_id
    from public.clients c
    where c.org_id = p_org_id and c.name = walk_in_name
    order by c.created_at asc
    limit 1;
  if target_id is not null then
    return target_id;
  end if;
  insert into public.clients(org_id, owner, name, source, notes)
    values (p_org_id, auth.uid(), walk_in_name, 'POS', 'Retail walk-in customer for abbreviated tax invoices (ABB)')
    returning id into target_id;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary)
    values (p_org_id, auth.uid(), 'client', target_id, 'created', 'Created retail walk-in customer profile');
  return target_id;
end;
$$;
revoke all on function public.ensure_pos_walk_in_client(uuid) from public, anon, service_role;
grant execute on function public.ensure_pos_walk_in_client(uuid) to authenticated;

create or replace function private.issue_invoice_document(
  p_org_id uuid,
  p_invoice_id uuid,
  p_expected_version integer,
  p_key uuid
) returns uuid language plpgsql security definer set search_path = '' as $$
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

  seller_branch_label := profile.branch_label;
  seller_address := profile.business_address;
  pos_reg_no := null;
  buyer_json := jsonb_build_object(
    'id', buyer.id,
    'name', buyer.name,
    'address', buyer.billing_address,
    'taxId', buyer.tax_id,
    'branchLabel', buyer.branch_label
  ) || case when buyer.branch_code is not null then jsonb_build_object('branchCode', buyer.branch_code) else '{}'::jsonb end;

  if doc_type is not null then
    if not profile.vat_registered or profile.tax_id is null or profile.tax_id !~ '^[0-9]{13}$' then
      raise exception 'VAT registration and a 13-digit seller tax ID required for a tax invoice';
    end if;

    template_branch := nullif(btrim(profile.tax_invoice_template->>'branch_code'), '');
    branch := coalesce(req_branch, i.branch_code, template_branch);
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
      if branch is distinct from template_branch then
        raise exception 'Branch % is not registered on the business profile', branch;
      end if;
      seller_branch_label := coalesce(
        nullif(btrim(profile.branch_label), ''),
        case when branch = '00000' then 'สำนักงานใหญ่' else 'สาขาที่ ' || branch end
      );
    end if;

    if not exists(
      select 1 from public.invoice_items where org_id = p_org_id and invoice_id = i.id and tax_rate_bps > 0
    ) then
      raise exception 'A tax invoice needs at least one VAT line';
    end if;

    if doc_type = 'TX' then
      if buyer.billing_address is null or length(btrim(buyer.billing_address)) < 1 then
        raise exception 'Buyer address required for a full tax invoice';
      end if;
      if buyer.tax_id is not null and buyer.tax_id !~ '^[0-9]{13}$' then
        raise exception 'Buyer tax ID must be 13 digits';
      end if;
      if buyer.branch_code is not null and buyer.branch_code !~ '^[0-9]{5}$' then
        raise exception 'Buyer branch code must be 5 digits';
      end if;
    else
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
  if doc_type is null then
    num := private.allocate_invoice_number(p_org_id, yr);
  else
    loop
      insert into public.document_counters(org_id, kind, year, value)
        values (p_org_id, doc_type || '-' || branch, yr, 1)
        on conflict (org_id, kind, year) do update set value = document_counters.value + 1
        returning value into counter;
      num := doc_type || '-' || branch || '-' || yr::text || '-' ||
        case when length(counter::text) < 6 then lpad(counter::text, 6, '0') else counter::text end;
      exit when not exists(select 1 from public.invoices where org_id = p_org_id and number = num)
        and not exists(select 1 from public.invoice_snapshots where org_id = p_org_id and number = num);
    end loop;
  end if;

  doc := jsonb_build_object(
    'version', 1,
    'kind', 'operational_invoice',
    'seller', jsonb_build_object(
      'legalName', profile.legal_name,
      'address', seller_address,
      'taxId', profile.tax_id,
      'taxStatus', profile.tax_status,
      'vatRegistered', profile.vat_registered,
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
$$;
revoke all on function private.issue_invoice_document(uuid, uuid, integer, uuid) from public, anon, authenticated, service_role;

create function public.issue_tax_invoice(
  p_org_id uuid,
  p_invoice_id uuid,
  p_expected_version integer,
  p_key uuid,
  p_doc_type text,
  p_branch_code text
) returns uuid language plpgsql security definer set search_path = '' as $$
declare
  target uuid;
  actual_type text;
  actual_branch text;
  clean_branch text := nullif(btrim(coalesce(p_branch_code, '')), '');
begin
  if p_doc_type is null or p_doc_type not in ('TX', 'ABB') then
    raise exception 'Invalid tax invoice type';
  end if;
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only staff may issue invoices';
  end if;
  if clean_branch is not null and clean_branch !~ '^[0-9]{5}$' then
    raise exception 'Save a 5-digit branch code (00000 for head office) before issuing a tax invoice';
  end if;

  perform set_config('bbn.tax_doc_type', p_doc_type, true);
  perform set_config('bbn.tax_branch_code', coalesce(clean_branch, ''), true);
  target := public.issue_invoice(p_org_id, p_invoice_id, p_expected_version, p_key);
  perform set_config('bbn.tax_doc_type', '', true);
  perform set_config('bbn.tax_branch_code', '', true);

  select snapshot->'taxInvoice'->>'docType', snapshot->'taxInvoice'->>'branchCode'
    into actual_type, actual_branch
    from public.invoice_snapshots
    where org_id = p_org_id and id = target;
  if actual_type is distinct from p_doc_type then
    raise exception 'Idempotency conflict';
  end if;
  if clean_branch is not null and actual_branch is distinct from clean_branch then
    raise exception 'Idempotency conflict';
  end if;
  return target;
end;
$$;
revoke all on function public.issue_tax_invoice(uuid, uuid, integer, uuid, text, text) from public, anon, service_role;
grant execute on function public.issue_tax_invoice(uuid, uuid, integer, uuid, text, text) to authenticated;

create or replace function public.issue_tax_invoice(
  p_org_id uuid,
  p_invoice_id uuid,
  p_expected_version integer,
  p_key uuid,
  p_doc_type text
) returns uuid language plpgsql security definer set search_path = '' as $$
begin
  return public.issue_tax_invoice(p_org_id, p_invoice_id, p_expected_version, p_key, p_doc_type, null);
end;
$$;
revoke all on function public.issue_tax_invoice(uuid, uuid, integer, uuid, text) from public, anon, service_role;
grant execute on function public.issue_tax_invoice(uuid, uuid, integer, uuid, text) to authenticated;

create function private.checkout_pos_base(
  p_org_id uuid,
  p_key uuid,
  p_client_id uuid,
  p_lines jsonb,
  p_discount_satang bigint,
  p_expected_total_satang bigint,
  p_cash_satang bigint,
  p_branch_code text
) returns jsonb language plpgsql security definer set search_path = '' as $$
declare
  command public.pos_checkout_requests;
  request jsonb;
  profile public.org_settings;
  product public.products;
  line jsonb;
  invoice public.invoices;
  sale_id uuid := gen_random_uuid();
  payment_id uuid;
  claim_id uuid;
  entry_id uuid;
  position integer := 0;
  taxable boolean := false;
  today date := (now() at time zone 'Asia/Bangkok')::date;
  clean_branch text := nullif(btrim(coalesce(p_branch_code, '')), '');
  receipt_result jsonb;
begin
  if not private.is_org_staff(p_org_id) or not (array['finance:access','inventory:access','products:access','clients:access'] <@ public.my_permissions(p_org_id)) then
    raise exception 'Only owners and admins with finance access may check out';
  end if;
  if clean_branch is not null and clean_branch !~ '^[0-9]{5}$' then
    raise exception 'Save a 5-digit branch code (00000 for head office) before issuing a tax invoice';
  end if;
  if p_key is null or p_client_id is null or p_lines is null
    or jsonb_typeof(p_lines) <> 'array' or jsonb_array_length(p_lines) not between 1 and 50
    or p_discount_satang is null or p_discount_satang not between 0 and 9007199254740991
    or p_expected_total_satang is null or p_expected_total_satang not between 1 and 9007199254740991
    or p_cash_satang is null or p_cash_satang not between p_expected_total_satang and 9007199254740991 then
    raise exception 'Invalid checkout';
  end if;
  if exists (select 1 from jsonb_array_elements(p_lines) e where jsonb_typeof(e) <> 'object'
    or e->>'product_id' is null or e->>'quantity' is null
    or (e->>'quantity')::numeric not between 1 and 999
    or (e->>'quantity')::numeric <> trunc((e->>'quantity')::numeric))
    or (select count(*) <> count(distinct (e->>'product_id')::uuid) from jsonb_array_elements(p_lines) e) then
    raise exception 'Invalid checkout lines';
  end if;
  request := jsonb_build_object('client', p_client_id, 'lines', p_lines, 'discount', p_discount_satang,
    'total', p_expected_total_satang, 'cash', p_cash_satang)
    || case when clean_branch is not null then jsonb_build_object('branch', clean_branch) else '{}'::jsonb end;
  insert into public.pos_checkout_requests(org_id, key, actor_id, request)
    values(p_org_id, p_key, auth.uid(), request) on conflict do nothing;
  select * into command from public.pos_checkout_requests where org_id = p_org_id and key = p_key for update;
  if command.request <> request or command.actor_id <> auth.uid() then raise exception 'Idempotency conflict'; end if;
  if command.result is not null then return command.result; end if;
  perform 1 from public.clients where org_id = p_org_id and id = p_client_id for update;
  if not found then raise exception 'Customer unavailable'; end if;
  select * into profile from public.org_settings where org_id = p_org_id for share;
  if not found then raise exception 'Complete seller profile required'; end if;
  if profile.require_different_payment_reviewer then raise exception 'POS cash checkout requires a different receipt reviewer in this workspace. Use the finance receipt workflow.'; end if;
  perform private.assert_finance_date_open(p_org_id, today);
  if (select count(*) from public.gl_accounts where org_id = p_org_id and code in ('1110','1130','4100','2130')) <> 4 then
    raise exception 'Configure the standard cash, receivable, sales and VAT accounts in Settings / Chart of accounts before checkout';
  end if;
  insert into public.invoices(id, org_id, client_id, number, branch_code, issue_date, due_date, prices_include_vat, discount_satang, notes)
    values(sale_id, p_org_id, p_client_id, 'DRAFT-' || sale_id, clean_branch, today, today, profile.prices_include_vat, 0, 'POS cash sale');
  for line in select value from jsonb_array_elements(p_lines) order by value->>'product_id' loop
    select * into product from public.products where org_id = p_org_id and id = (line->>'product_id')::uuid and active for share;
    if not found then raise exception 'Active product unavailable'; end if;
    taxable := taxable or (profile.vat_registered and product.tax_rate_bps > 0);
    insert into public.invoice_items(org_id, invoice_id, product_id, description, quantity, unit, unit_price_satang, tax_rate_bps, position)
      values(p_org_id, sale_id, product.id, product.name, (line->>'quantity')::integer, product.unit,
        product.list_price_satang, case when profile.vat_registered then product.tax_rate_bps else 0 end, position);
    position := position + 1;
  end loop;
  update public.invoices set discount_satang = p_discount_satang where id = sale_id and org_id = p_org_id;
  select * into invoice from public.invoices where id = sale_id and org_id = p_org_id;
  if invoice.amount_satang is distinct from p_expected_total_satang then raise exception 'Prices or tax settings changed. Reload products and review the total.'; end if;
  if taxable then
    perform public.issue_tax_invoice(p_org_id, sale_id, invoice.version, gen_random_uuid(), 'ABB', clean_branch);
  else
    perform public.issue_invoice(p_org_id, sale_id, invoice.version, gen_random_uuid());
  end if;
  if exists(select 1 from public.invoice_stock_lines where org_id = p_org_id and invoice_id = invoice.id and is_stockable) then
    perform public.deliver_invoice(p_org_id, sale_id);
  end if;
  claim_id := public.submit_internal_payment_claim(p_org_id, sale_id, invoice.amount_satang, 'POS cash sale', gen_random_uuid());
  payment_id := public.review_payment_claim_with_evidence(p_org_id, claim_id, invoice.amount_satang, 'POS cash received', gen_random_uuid(), 'verified', today, 'cash');

  insert into public.journal_entries(org_id, entry_date, memo, created_by, source_invoice_id)
    values(p_org_id, today, 'POS sales invoice', auth.uid(), sale_id) returning id into entry_id;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values(p_org_id, entry_id, 1, '1130', invoice.total_satang, 0);
  if invoice.total_satang > invoice.vat_satang then
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values(p_org_id, entry_id, 2, '4100', 0, invoice.total_satang - invoice.vat_satang);
  end if;
  if invoice.vat_satang > 0 then
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values(p_org_id, entry_id, 3, '2130', 0, invoice.vat_satang);
  end if;
  insert into public.journal_entries(org_id, entry_date, memo, created_by, source_payment_id)
    values(p_org_id, today, 'POS cash receipt', auth.uid(), payment_id) returning id into entry_id;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values(p_org_id, entry_id, 1, '1110', invoice.amount_satang, 0),
      (p_org_id, entry_id, 2, '1130', 0, invoice.amount_satang);
  select jsonb_build_object('invoiceId', i.id, 'number', i.number, 'paymentId', payment_id,
    'totalSatang', i.amount_satang, 'cashSatang', p_cash_satang, 'changeSatang', p_cash_satang - i.amount_satang)
    || case when i.branch_code is not null then jsonb_build_object('branchCode', i.branch_code) else '{}'::jsonb end
    into receipt_result from public.invoices i where i.id = sale_id and i.org_id = p_org_id;
  update public.pos_checkout_requests set result = receipt_result where org_id = p_org_id and key = p_key;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(p_org_id, auth.uid(), 'invoice', sale_id, 'pos_checked_out', 'Completed POS cash sale with stock and journal postings', receipt_result);
  return receipt_result;
end;
$$;
revoke all on function private.checkout_pos_base(uuid, uuid, uuid, jsonb, bigint, bigint, bigint, text) from public, anon, authenticated, service_role;

create or replace function private.checkout_pos_base(
  p_org_id uuid,
  p_key uuid,
  p_client_id uuid,
  p_lines jsonb,
  p_discount_satang bigint,
  p_expected_total_satang bigint,
  p_cash_satang bigint
) returns jsonb language plpgsql security definer set search_path = '' as $$
begin
  return private.checkout_pos_base(p_org_id, p_key, p_client_id, p_lines, p_discount_satang, p_expected_total_satang, p_cash_satang, null);
end;
$$;
revoke all on function private.checkout_pos_base(uuid, uuid, uuid, jsonb, bigint, bigint, bigint) from public, anon, authenticated, service_role;

drop function public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid);

create function public.checkout_pos(p_org_id uuid, p_key uuid, p_client_id uuid, p_lines jsonb,
  p_discount_satang bigint, p_expected_total_satang bigint, p_cash_satang bigint, p_shift_id uuid default null, p_branch_code text default null)
returns jsonb language plpgsql security definer set search_path = '' as $$
declare s public.pos_shifts; command public.pos_checkout_requests; result jsonb;
begin
  perform private.assert_pos_access(p_org_id);
  if p_shift_id is not null then
    select * into s from public.pos_shifts where org_id = p_org_id and id = p_shift_id and cashier_id = auth.uid() for update;
    if not found then raise exception 'Shift unavailable'; end if;
  end if;
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(p_org_id::text || ':' || p_key::text, 0));
  select * into command from public.pos_checkout_requests where org_id = p_org_id and key = p_key;
  if found then
    if command.shift_id is distinct from p_shift_id then raise exception 'Idempotency conflict'; end if;
    if command.result is not null then
      return private.checkout_pos_base(p_org_id,p_key,p_client_id,p_lines,p_discount_satang,p_expected_total_satang,p_cash_satang,p_branch_code);
    end if;
  end if;
  if p_shift_id is null then
    if exists(select 1 from public.pos_shifts where org_id = p_org_id and cashier_id = auth.uid() and closed_at is null) then raise exception 'Choose the active POS shift'; end if;
  elsif s.closed_at is not null then raise exception 'Shift is closed';
  end if;
  result := private.checkout_pos_base(p_org_id,p_key,p_client_id,p_lines,p_discount_satang,p_expected_total_satang,p_cash_satang,p_branch_code);
  update public.pos_checkout_requests set shift_id = p_shift_id where org_id = p_org_id and key = p_key;
  if p_shift_id is not null then perform public.pos_shift_report(p_org_id,p_shift_id); end if;
  return result;
end;
$$;


revoke all on function public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid,text) from public, anon, service_role;
grant execute on function public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid,text) to authenticated;
