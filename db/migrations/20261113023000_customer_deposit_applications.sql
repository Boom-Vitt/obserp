-- Customer advance receipts post to customer-deposit liability (2120) when cash
-- or bank funds arrive before full invoice settlement. Applying customer credit
-- to posted sales invoices clears 2120 against accounts receivable (1130).
-- This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.

alter table public.payment_allocations
  add constraint payment_allocations_org_id_id_key unique (org_id, id);

alter table public.journal_entries add column source_allocation_id uuid;

alter table public.journal_entries
  add constraint journal_entries_source_allocation
  foreign key (org_id, source_allocation_id) references public.payment_allocations (org_id, id) on delete cascade;

create unique index journal_entries_one_allocation
  on public.journal_entries (org_id, source_allocation_id)
  where source_allocation_id is not null;

create index if not exists journal_entries_org_id_source_allocation_id_fk_idx
  on public.journal_entries (org_id, source_allocation_id);

insert into public.privacy_classification (table_name, column_name, classification, protection, review_required)
values ('journal_entries', 'source_allocation_id', 'internal', 'unverified', true)
on conflict (table_name, column_name) do nothing;

create or replace function private.close_chain_meta(p_meta jsonb)
returns text
language plpgsql
immutable
set search_path = ''
as $$
declare
  keys text[] := array['lockDate','previousLockDate','month','reason','kind','period','sha256','bytes','filing','requestId','requestedBy','confirmedBy','staffCount','note','entryId','entryDate','debitSatang','lineCount','invoiceId','invoiceNumber','vatTreatment','creditNoteId','paymentId','source','depositSatang','through','creditSatang','figuresSha256','allocationId'];
  key text;
  parts text[] := array[]::text[];
  raw jsonb;
begin
  if p_meta is null then return ''; end if;
  foreach key in array keys loop
    if not (p_meta ? key) then continue; end if;
    raw := p_meta->key;
    if raw is null or raw = 'null'::jsonb or p_meta->>key = '' then continue; end if;
    if jsonb_typeof(raw) = 'boolean' then
      parts := parts || (key || '=' || case when p_meta->>key = 'true' then 'true' else 'false' end);
    elsif jsonb_typeof(raw) = 'number' then
      parts := parts || (key || '=' || (p_meta->>key));
    elsif jsonb_typeof(raw) = 'string' then
      parts := parts || (key || '=' || private.close_chain_escape(p_meta->>key));
    end if;
  end loop;
  return array_to_string(parts, ';');
end;
$$;

revoke all on function private.close_chain_meta(jsonb) from public, anon, authenticated, service_role;

create or replace function private.invoice_posted_ar_settled_satang(p_org_id uuid, p_invoice_id uuid)
returns bigint
language sql
stable
set search_path = ''
as $$
  select coalesce((
    select sum(a.amount_satang)::bigint
    from public.payment_allocations a
    where a.org_id = p_org_id
      and a.invoice_id = p_invoice_id
      and a.amount_satang > 0
      and (
        exists (
          select 1
          from public.journal_entries j
          join public.journal_lines l on l.org_id = j.org_id and l.entry_id = j.id
          where j.org_id = a.org_id
            and j.source_payment_id = a.payment_id
            and l.account_code = '1130'
            and l.credit_satang > 0
        )
        or exists (
          select 1
          from public.journal_entries j
          where j.org_id = a.org_id
            and j.source_allocation_id = a.id
        )
      )
  ), 0)::bigint;
$$;

revoke all on function private.invoice_posted_ar_settled_satang(uuid, uuid) from public, anon, authenticated, service_role;

create or replace function public.post_issued_credit_note(p_org_id uuid, p_credit_note_id uuid)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  note public.credit_notes;
  inv public.invoices;
  doc jsonb;
  bucket jsonb;
  rec record;
  rate integer;
  base_part bigint;
  vat_part bigint;
  expected bigint;
  base_sum bigint := 0;
  vat_sum bigint := 0;
  invoice_base bigint;
  posted_base bigint;
  posted_vat bigint;
  posted_total bigint;
  posted_receipt bigint;
  current_lock date;
  entry_id uuid;
  line_no integer := 1;
  actor text;
  inclusive boolean;
  treatment text;
  treatment_label text;
  memo text;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can post a draft journal';
  end if;
  perform 1 from public.clients where org_id = p_org_id and id = (
    select i.client_id from public.invoices i join public.credit_notes c on c.org_id = i.org_id and c.invoice_id = i.id
    where c.org_id = p_org_id and c.id = p_credit_note_id
  ) for update;
  select * into note from public.credit_notes where org_id = p_org_id and id = p_credit_note_id;
  if not found or note.snapshot->>'kind' is distinct from 'credit_note' then
    raise exception 'Only an issued credit note can post.';
  end if;
  if exists (select 1 from public.journal_entries where org_id = p_org_id and source_credit_note_id = p_credit_note_id) then
    raise exception 'This credit note is already posted.';
  end if;
  select * into inv from public.invoices where org_id = p_org_id and id = note.invoice_id;
  if not found or not exists (select 1 from public.journal_entries where org_id = p_org_id and source_invoice_id = inv.id) then
    raise exception 'Post the sales invoice before this credit note.';
  end if;
  doc := note.snapshot->'document';
  inclusive := coalesce(doc->>'pricesIncludeVat', '') = 'true';
  if note.issue_date is null or not isfinite(note.issue_date)
     or doc->>'number' is distinct from note.number
     or doc->>'issueDate' is distinct from note.issue_date::text
     or coalesce(doc->>'amountDueSatang', '') is distinct from note.amount_satang::text
     or coalesce(doc->>'pricesIncludeVat', '') not in ('true', 'false')
     or inclusive is distinct from inv.prices_include_vat then
    raise exception 'The issued snapshot does not match the credit note.';
  end if;
  if coalesce(doc->>'whtSatang', '') is distinct from '0' or coalesce(doc->>'whtRateBps', '') is distinct from '0' then
    raise exception 'Withholding is not posted from the credit note.';
  end if;
  if jsonb_typeof(doc->'vatByRate') is distinct from 'array' or jsonb_array_length(doc->'vatByRate') = 0 then
    raise exception 'The stored totals do not match the VAT treatment.';
  end if;
  for rec in select value from jsonb_array_elements(doc->'vatByRate') as t(value) loop
    bucket := rec.value;
    begin
      rate := (bucket->>'rateBps')::integer;
      base_part := (bucket->>'baseSatang')::bigint;
      vat_part := (bucket->>'vatSatang')::bigint;
    exception when others then
      raise exception 'The stored VAT does not match the stated rate.';
    end;
    if rate is null or rate < 0 or rate > 10000 or base_part is null or vat_part is null or base_part < 0 or vat_part < 0 then
      raise exception 'The stored VAT does not match the stated rate.';
    end if;
    if inclusive then
      expected := (2 * (base_part + vat_part) * rate + (10000 + rate)) / (2 * (10000 + rate));
    else
      expected := (2 * base_part * rate + 10000) / 20000;
    end if;
    if expected is distinct from vat_part then
      raise exception 'The stored VAT does not match the stated rate.';
    end if;
    base_sum := base_sum + base_part;
    vat_sum := vat_sum + vat_part;
  end loop;
  if coalesce(doc->>'baseSatang', '') is distinct from base_sum::text
     or coalesce(doc->>'vatSatang', '') is distinct from vat_sum::text
     or coalesce(doc->>'totalSatang', '') is distinct from (base_sum + vat_sum)::text
     or note.amount_satang is distinct from base_sum + vat_sum
     or base_sum + vat_sum <= 0 then
    raise exception 'The stored totals do not match the VAT treatment.';
  end if;
  invoice_base := inv.total_satang - inv.vat_satang;
  select coalesce(sum((c.snapshot->'document'->>'baseSatang')::bigint), 0),
         coalesce(sum((c.snapshot->'document'->>'vatSatang')::bigint), 0),
         coalesce(sum((c.snapshot->'document'->>'totalSatang')::bigint), 0)
    into posted_base, posted_vat, posted_total
    from public.credit_notes c
    join public.journal_entries j on j.org_id = c.org_id and j.source_credit_note_id = c.id
    where c.org_id = p_org_id and c.invoice_id = inv.id;
  posted_receipt := private.invoice_posted_ar_settled_satang(p_org_id, inv.id);
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  if current_lock is null or not isfinite(current_lock) or note.issue_date > current_lock then
    raise exception 'Post a journal only into a closed period.';
  end if;
  if base_sum > invoice_base - posted_base or vat_sum > inv.vat_satang - posted_vat or base_sum + vat_sum > inv.total_satang - posted_total then
    raise exception 'This credit is larger than the sale still posted.';
  end if;
  if base_sum + vat_sum > inv.total_satang - posted_total - posted_receipt then
    raise exception 'This credit is larger than the receivable still posted.';
  end if;
  if not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '1130')
     or (base_sum > 0 and not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '4100'))
     or (vat_sum > 0 and not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '2130')) then
    raise exception 'Journal line account is not on the chart.';
  end if;
  memo := 'Issued credit note ' || note.number;
  if length(memo) > 200 then
    raise exception 'Enter a journal memo.';
  end if;
  treatment := case when vat_sum = 0 then 'no_vat' when inclusive then 'vat_inclusive' else 'vat_exclusive' end;
  treatment_label := case treatment when 'no_vat' then 'no VAT' when 'vat_inclusive' then 'VAT inclusive' else 'VAT exclusive' end;
  insert into public.journal_entries(org_id, entry_date, memo, created_by, source_credit_note_id)
    values (p_org_id, note.issue_date, memo, auth.uid(), p_credit_note_id)
    returning id into entry_id;
  if base_sum > 0 then
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values (p_org_id, entry_id, line_no, '4100', base_sum, 0);
    line_no := line_no + 1;
  end if;
  if vat_sum > 0 then
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values (p_org_id, entry_id, line_no, '2130', vat_sum, 0);
    line_no := line_no + 1;
  end if;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values (p_org_id, entry_id, line_no, '1130', 0, base_sum + vat_sum);
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (
      p_org_id, auth.uid(), actor, 'journal', entry_id, 'journal_draft_posted',
      'Posted credit note ' || note.number || ' as a draft journal. VAT treatment: ' || treatment_label || '. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
      jsonb_build_object(
        'entryId', entry_id::text,
        'entryDate', note.issue_date::text,
        'debitSatang', base_sum + vat_sum,
        'lineCount', line_no,
        'kind', 'operational_journal',
        'filing', false,
        'invoiceId', inv.id::text,
        'invoiceNumber', inv.number,
        'vatTreatment', treatment,
        'creditNoteId', p_credit_note_id::text,
        'source', 'credit_note'
      )
    );
  return entry_id;
exception when unique_violation then
  raise exception 'This credit note is already posted.';
end;
$$;

revoke all on function public.post_issued_credit_note(uuid, uuid) from public, anon, service_role;
grant execute on function public.post_issued_credit_note(uuid, uuid) to authenticated;

create or replace function public.post_cash_receipt(p_org_id uuid, p_payment_id uuid)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  pay public.payments;
  paid_on date;
  current_lock date;
  allocated bigint;
  rec record;
  inv public.invoices;
  posted_total bigint;
  posted_receipt bigint;
  entry_id uuid;
  actor text;
  reference text;
  memo text;
  debit_account text;
  treatment text;
  label text;
  source_kind text;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can post a draft journal';
  end if;
  perform 1 from public.clients where org_id = p_org_id and id = (
    select client_id from public.payments where org_id = p_org_id and id = p_payment_id
  ) for update;
  select * into pay from public.payments where org_id = p_org_id and id = p_payment_id;
  if not found or pay.verification_state is distinct from 'verified' or pay.reversal_of is not null or pay.refund_of is not null or pay.amount_satang <= 0 then
    raise exception 'Only a verified receipt can post.';
  end if;
  if exists (select 1 from public.journal_entries where org_id = p_org_id and source_payment_id = p_payment_id) then
    raise exception 'This receipt is already posted.';
  end if;
  if pay.method::text = 'cash' then
    debit_account := '1110';
    treatment := 'cash';
    label := 'Cash';
    source_kind := 'cash_receipt';
  elsif pay.method::text in ('transfer', 'promptpay', 'card', 'cheque') then
    debit_account := '1120';
    treatment := 'bank';
    label := 'Bank';
    source_kind := 'bank_receipt';
  else
    raise exception 'This receipt method is not posted.';
  end if;
  paid_on := (pay.paid_at at time zone 'Asia/Bangkok')::date;
  if paid_on is null or not isfinite(paid_on) then
    raise exception 'Enter a journal date.';
  end if;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  if current_lock is null or not isfinite(current_lock) or paid_on > current_lock then
    raise exception 'Post a journal only into a closed period.';
  end if;
  if exists (select 1 from public.payment_allocations where org_id = p_org_id and payment_id = p_payment_id and amount_satang <= 0) then
    raise exception 'This receipt is not fully allocated to posted invoices.';
  end if;
  select coalesce(sum(amount_satang), 0) into allocated from public.payment_allocations where org_id = p_org_id and payment_id = p_payment_id;
  if allocated is distinct from pay.amount_satang then
    raise exception 'This receipt is not fully allocated to posted invoices.';
  end if;
  for rec in
    select invoice_id, sum(amount_satang)::bigint as slice
    from public.payment_allocations
    where org_id = p_org_id and payment_id = p_payment_id
    group by invoice_id
  loop
    select * into inv from public.invoices where org_id = p_org_id and id = rec.invoice_id;
    if not found or not exists (select 1 from public.journal_entries where org_id = p_org_id and source_invoice_id = inv.id) then
      raise exception 'Post the sales invoice before this receipt.';
    end if;
    if inv.wht_satang <> 0 or inv.wht_rate_bps <> 0 or inv.amount_satang is distinct from inv.total_satang then
      raise exception 'Withholding is not posted from the receipt.';
    end if;
    select coalesce(sum((c.snapshot->'document'->>'totalSatang')::bigint), 0) into posted_total
      from public.credit_notes c
      join public.journal_entries j on j.org_id = c.org_id and j.source_credit_note_id = c.id
      where c.org_id = p_org_id and c.invoice_id = inv.id;
    posted_receipt := private.invoice_posted_ar_settled_satang(p_org_id, inv.id);
    if rec.slice > inv.total_satang - posted_total - posted_receipt then
      raise exception 'This receipt is larger than the receivable still posted.';
    end if;
  end loop;
  if not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = debit_account)
     or not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '1130') then
    raise exception 'Journal line account is not on the chart.';
  end if;
  reference := coalesce(nullif(btrim(pay.notes), ''), nullif(btrim(pay.verification_reference), ''), '');
  memo := case when reference = '' then label || ' receipt ' || paid_on::text else label || ' receipt ' || paid_on::text || ' ' || reference end;
  if length(memo) > 200 then
    raise exception 'Enter a journal memo.';
  end if;
  insert into public.journal_entries(org_id, entry_date, memo, created_by, source_payment_id)
    values (p_org_id, paid_on, memo, auth.uid(), p_payment_id)
    returning id into entry_id;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values (p_org_id, entry_id, 1, debit_account, pay.amount_satang, 0),
           (p_org_id, entry_id, 2, '1130', 0, pay.amount_satang);
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (
      p_org_id, auth.uid(), actor, 'journal', entry_id, 'journal_draft_posted',
      'Posted ' || lower(label) || ' receipt ' || paid_on::text || ' as a draft journal. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
      jsonb_build_object(
        'entryId', entry_id::text,
        'entryDate', paid_on::text,
        'debitSatang', pay.amount_satang,
        'lineCount', 2,
        'kind', 'operational_journal',
        'filing', false,
        'paymentId', p_payment_id::text,
        'vatTreatment', treatment,
        'source', source_kind
      )
    );
  return entry_id;
exception when unique_violation then
  raise exception 'This receipt is already posted.';
end;
$$;

revoke all on function public.post_cash_receipt(uuid, uuid) from public, anon, service_role;
grant execute on function public.post_cash_receipt(uuid, uuid) to authenticated;

create or replace function public.post_customer_deposit_receipt(p_org_id uuid, p_payment_id uuid)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  pay public.payments;
  paid_on date;
  current_lock date;
  entry_id uuid;
  actor text;
  reference text;
  memo text;
  debit_account text;
  treatment text;
  label text;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can post a draft journal';
  end if;
  perform 1 from public.clients where org_id = p_org_id and id = (
    select client_id from public.payments where org_id = p_org_id and id = p_payment_id
  ) for update;
  select * into pay from public.payments where org_id = p_org_id and id = p_payment_id for update;
  if not found
     or pay.verification_state is distinct from 'verified'
     or pay.invoice_id is not null
     or pay.reversal_of is not null
     or pay.refund_of is not null
     or pay.amount_satang <= 0 then
    raise exception 'Only a verified customer deposit receipt can post.';
  end if;
  if exists (
    select 1 from public.payments rev
    where rev.org_id = p_org_id and rev.reversal_of = pay.id and rev.verification_state = 'verified'
  ) then
    raise exception 'A reversed receipt cannot post as a customer deposit.';
  end if;
  if exists (select 1 from public.payments where org_id = p_org_id and refund_of = pay.id and verification_state = 'verified') then
    raise exception 'Refunded customer deposits cannot post without offset journals.';
  end if;
  if exists (select 1 from public.journal_entries where org_id = p_org_id and source_payment_id = p_payment_id) then
    raise exception 'This receipt is already posted.';
  end if;
  if pay.method::text = 'cash' then
    debit_account := '1110';
    treatment := 'cash';
    label := 'Cash';
  elsif pay.method::text in ('transfer', 'promptpay', 'card', 'cheque') then
    debit_account := '1120';
    treatment := 'bank';
    label := 'Bank';
  else
    raise exception 'This receipt method is not posted.';
  end if;
  paid_on := (pay.paid_at at time zone 'Asia/Bangkok')::date;
  if paid_on is null or not isfinite(paid_on) then
    raise exception 'Enter a journal date.';
  end if;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  if current_lock is null or not isfinite(current_lock) or paid_on > current_lock then
    raise exception 'Post a journal only into a closed period.';
  end if;
  if not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = debit_account)
     or not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '2120') then
    raise exception 'Journal line account is not on the chart.';
  end if;
  reference := coalesce(nullif(btrim(pay.notes), ''), nullif(btrim(pay.verification_reference), ''), '');
  memo := case when reference = '' then label || ' customer deposit ' || paid_on::text else label || ' customer deposit ' || paid_on::text || ' ' || reference end;
  if length(memo) > 200 then
    raise exception 'Enter a journal memo.';
  end if;
  insert into public.journal_entries(org_id, entry_date, memo, created_by, source_payment_id)
    values (p_org_id, paid_on, memo, auth.uid(), p_payment_id)
    returning id into entry_id;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values (p_org_id, entry_id, 1, debit_account, pay.amount_satang, 0),
           (p_org_id, entry_id, 2, '2120', 0, pay.amount_satang);
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (
      p_org_id, auth.uid(), actor, 'journal', entry_id, 'journal_draft_posted',
      'Posted ' || lower(label) || ' customer deposit ' || paid_on::text || ' as a draft journal. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
      jsonb_build_object(
        'entryId', entry_id::text,
        'entryDate', paid_on::text,
        'debitSatang', pay.amount_satang,
        'lineCount', 2,
        'kind', 'operational_journal',
        'filing', false,
        'paymentId', p_payment_id::text,
        'vatTreatment', treatment,
        'source', 'customer_deposit',
        'depositSatang', pay.amount_satang
      )
    );
  return entry_id;
exception when unique_violation then
  raise exception 'This receipt is already posted.';
end;
$$;

revoke all on function public.post_customer_deposit_receipt(uuid, uuid) from public, anon, service_role;
grant execute on function public.post_customer_deposit_receipt(uuid, uuid) to authenticated;

create or replace function public.post_deposit_application(p_org_id uuid, p_allocation_id uuid)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  alloc public.payment_allocations;
  pay public.payments;
  inv public.invoices;
  paid_on date;
  app_date date;
  current_lock date;
  held_deposit bigint;
  posted_applied bigint;
  refunded_satang bigint;
  net_pair_allocated bigint;
  pair_posted_applied bigint;
  posted_total bigint;
  posted_receipt bigint;
  entry_id uuid;
  actor text;
  memo text;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can post a draft journal';
  end if;
  perform 1 from public.clients where org_id = p_org_id and id = (
    select p.client_id from public.payments p join public.payment_allocations a on a.org_id = p.org_id and a.payment_id = p.id
    where a.org_id = p_org_id and a.id = p_allocation_id
  ) for update;
  select * into alloc from public.payment_allocations where org_id = p_org_id and id = p_allocation_id;
  if not found or alloc.amount_satang <= 0 then
    raise exception 'Only a positive customer deposit allocation can post.';
  end if;
  if exists (select 1 from public.journal_entries where org_id = p_org_id and source_allocation_id = p_allocation_id) then
    raise exception 'This deposit application is already posted.';
  end if;
  select * into pay from public.payments where org_id = p_org_id and id = alloc.payment_id for update;
  if not found
     or pay.verification_state is distinct from 'verified'
     or pay.invoice_id is not null
     or pay.reversal_of is not null
     or pay.refund_of is not null
     or pay.amount_satang <= 0 then
    raise exception 'Only a verified customer deposit receipt can be applied.';
  end if;
  if exists (
    select 1 from public.payments rev
    where rev.org_id = p_org_id and rev.reversal_of = pay.id and rev.verification_state = 'verified'
  ) then
    raise exception 'A reversed receipt cannot be applied.';
  end if;
  select coalesce(sum(l.credit_satang), 0) into held_deposit
    from public.journal_entries e
    join public.journal_lines l on l.org_id = e.org_id and l.entry_id = e.id
    where e.org_id = p_org_id and e.source_payment_id = pay.id and l.account_code = '2120' and l.credit_satang > 0;
  if held_deposit <= 0 then
    raise exception 'Post the customer deposit before applying it to an invoice.';
  end if;
  select coalesce(sum(pa.amount_satang), 0) into posted_applied
    from public.payment_allocations pa
    join public.journal_entries j on j.org_id = pa.org_id and j.source_allocation_id = pa.id
    where pa.org_id = p_org_id and pa.payment_id = pay.id and pa.amount_satang > 0;
  select coalesce(sum(-rf.amount_satang), 0) into refunded_satang
    from public.payments rf
    where rf.org_id = p_org_id
      and rf.refund_of = pay.id
      and rf.verification_state = 'verified'
      and rf.amount_satang < 0
      and not exists (
        select 1 from public.payments rev
        where rev.org_id = p_org_id and rev.reversal_of = rf.id and rev.verification_state = 'verified'
      );
  if alloc.amount_satang > held_deposit - posted_applied - refunded_satang then
    raise exception 'This deposit application exceeds the remaining posted customer deposit.';
  end if;
  select coalesce(sum(pa.amount_satang), 0) into net_pair_allocated
    from public.payment_allocations pa
    where pa.org_id = p_org_id and pa.payment_id = pay.id and pa.invoice_id = alloc.invoice_id;
  select coalesce(sum(pa.amount_satang), 0) into pair_posted_applied
    from public.payment_allocations pa
    join public.journal_entries j on j.org_id = pa.org_id and j.source_allocation_id = pa.id
    where pa.org_id = p_org_id and pa.payment_id = pay.id and pa.invoice_id = alloc.invoice_id and pa.amount_satang > 0;
  if pair_posted_applied + alloc.amount_satang > net_pair_allocated then
    raise exception 'This deposit allocation is no longer active.';
  end if;
  select * into inv from public.invoices where org_id = p_org_id and id = alloc.invoice_id for update;
  if not found or not exists (select 1 from public.journal_entries where org_id = p_org_id and source_invoice_id = inv.id) then
    raise exception 'Post the sales invoice before applying a deposit.';
  end if;
  if inv.wht_satang <> 0 or inv.wht_rate_bps <> 0 or inv.amount_satang is distinct from inv.total_satang then
    raise exception 'Withholding is not posted from a deposit application.';
  end if;
  paid_on := (pay.paid_at at time zone 'Asia/Bangkok')::date;
  if paid_on is null or not isfinite(paid_on) or inv.issue_date is null or not isfinite(inv.issue_date) then
    raise exception 'Enter a journal date.';
  end if;
  app_date := greatest(paid_on, inv.issue_date, (alloc.created_at at time zone 'Asia/Bangkok')::date);
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  if current_lock is null or not isfinite(current_lock) or app_date > current_lock then
    raise exception 'Post a journal only into a closed period.';
  end if;
  select coalesce(sum((c.snapshot->'document'->>'totalSatang')::bigint), 0) into posted_total
    from public.credit_notes c
    join public.journal_entries j on j.org_id = c.org_id and j.source_credit_note_id = c.id
    where c.org_id = p_org_id and c.invoice_id = inv.id;
  posted_receipt := private.invoice_posted_ar_settled_satang(p_org_id, inv.id);
  if alloc.amount_satang > inv.total_satang - posted_total - posted_receipt then
    raise exception 'This deposit application is larger than the receivable still posted.';
  end if;
  if not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '2120')
     or not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '1130') then
    raise exception 'Journal line account is not on the chart.';
  end if;
  memo := 'Applied customer deposit to invoice ' || inv.number;
  if length(memo) > 200 then
    raise exception 'Enter a journal memo.';
  end if;
  insert into public.journal_entries(org_id, entry_date, memo, created_by, source_allocation_id)
    values (p_org_id, app_date, memo, auth.uid(), p_allocation_id)
    returning id into entry_id;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values (p_org_id, entry_id, 1, '2120', alloc.amount_satang, 0),
           (p_org_id, entry_id, 2, '1130', 0, alloc.amount_satang);
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (
      p_org_id, auth.uid(), actor, 'journal', entry_id, 'journal_draft_posted',
      'Posted customer deposit application to invoice ' || inv.number || ' as a draft journal. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
      jsonb_build_object(
        'entryId', entry_id::text,
        'entryDate', app_date::text,
        'debitSatang', alloc.amount_satang,
        'lineCount', 2,
        'kind', 'operational_journal',
        'filing', false,
        'invoiceId', inv.id::text,
        'invoiceNumber', inv.number,
        'paymentId', pay.id::text,
        'allocationId', p_allocation_id::text,
        'source', 'deposit_application',
        'depositSatang', alloc.amount_satang
      )
    );
  return entry_id;
exception when unique_violation then
  raise exception 'This deposit application is already posted.';
end;
$$;

revoke all on function public.post_deposit_application(uuid, uuid) from public, anon, service_role;
grant execute on function public.post_deposit_application(uuid, uuid) to authenticated;

-- Offset journals for refunds, reversals and released posted applications are
-- outside this slice. Refuse those corrections rather than leave a stale GL.
create function private.guard_posted_customer_deposit_correction()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  perform 1 from public.clients where org_id = new.org_id and id = new.client_id for update;
  if exists (
    select 1 from public.journal_entries j
    join public.journal_lines l on l.org_id = j.org_id and l.entry_id = j.id
    where j.org_id = new.org_id
      and j.source_payment_id in (new.refund_of, new.reversal_of)
      and l.account_code = '2120' and l.credit_satang > 0
  ) then
    raise exception 'Posted customer deposits require offset journals before refund or reversal.';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_posted_customer_deposit_correction() from public, anon, authenticated, service_role;
create trigger b_guard_posted_customer_deposit_correction before insert on public.payments
for each row when (new.refund_of is not null or new.reversal_of is not null)
execute function private.guard_posted_customer_deposit_correction();

create function private.guard_posted_deposit_allocation_release()
returns trigger language plpgsql security definer set search_path = '' as $$
declare posted bigint; allocated bigint;
begin
  perform 1 from public.clients where org_id = new.org_id and id = (
    select client_id from public.payments where org_id = new.org_id and id = new.payment_id
  ) for update;
  select coalesce(sum(a.amount_satang), 0) into posted
  from public.payment_allocations a join public.journal_entries j on j.org_id = a.org_id and j.source_allocation_id = a.id
  where a.org_id = new.org_id and a.payment_id = new.payment_id and a.invoice_id = new.invoice_id;
  select coalesce(sum(amount_satang), 0) into allocated from public.payment_allocations
  where org_id = new.org_id and payment_id = new.payment_id and invoice_id = new.invoice_id;
  if posted > 0 and allocated + new.amount_satang < posted then
    raise exception 'Posted deposit applications require offset journals before releasing allocations.';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_posted_deposit_allocation_release() from public, anon, authenticated, service_role;
create trigger a_guard_posted_deposit_allocation_release before insert on public.payment_allocations
for each row when (new.amount_satang < 0)
execute function private.guard_posted_deposit_allocation_release();
