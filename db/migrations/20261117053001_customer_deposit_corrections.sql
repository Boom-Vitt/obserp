-- Preserve posted customer deposits and applications with signed correction journals.

create or replace function public.post_issued_sales_invoice(p_org_id uuid, p_invoice_id uuid)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  inv public.invoices;
  snap public.invoice_snapshots;
  doc jsonb;
  current_lock date;
  bucket jsonb;
  rec record;
  rate integer;
  base_part bigint;
  vat_part bigint;
  expected bigint;
  base_sum bigint := 0;
  vat_sum bigint := 0;
  gross bigint;
  entry_id uuid;
  line_no integer := 1;
  actor text;
  treatment text;
  treatment_label text;
  memo text;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can post a draft journal';
  end if;
  perform private.lock_finance_customer(p_org_id, p_invoice_id);
  select * into inv from public.invoices where org_id = p_org_id and id = p_invoice_id;
  if not found then
    raise exception 'Only an issued operational sales invoice can post.';
  end if;
  if exists (select 1 from public.journal_entries where org_id = p_org_id and source_invoice_id = p_invoice_id) then
    raise exception 'This invoice is already posted.';
  end if;
  if inv.issued_snapshot_id is null then
    raise exception 'Only an issued operational sales invoice can post.';
  end if;
  select * into snap from public.invoice_snapshots where org_id = p_org_id and id = inv.issued_snapshot_id;
  if snap.snapshot->>'kind' is distinct from 'operational_invoice' or inv.status::text not in ('sent', 'partially_paid', 'paid', 'overdue') then
    raise exception 'Only an issued operational sales invoice can post.';
  end if;
  if inv.quote_invoice_kind is distinct from 'lines' or inv.quote_deposit_satang <> 0 or inv.quote_deposit_deduction_satang <> 0 then
    raise exception 'A deposit invoice is not posted.';
  end if;
  doc := snap.snapshot->'document';
  if inv.issue_date is null or not isfinite(inv.issue_date)
     or doc->>'number' is distinct from inv.number
     or doc->>'issueDate' is distinct from inv.issue_date::text
     or doc->'vatByRate' is distinct from inv.tax_breakdown
     or coalesce(doc->>'pricesIncludeVat', '') is distinct from (case when inv.prices_include_vat then 'true' else 'false' end)
     or coalesce(doc->>'subtotalSatang', '') is distinct from inv.subtotal_satang::text
     or coalesce(doc->>'discountSatang', '') is distinct from inv.discount_satang::text
     or coalesce(doc->>'vatSatang', '') is distinct from inv.vat_satang::text
     or coalesce(doc->>'totalSatang', '') is distinct from inv.total_satang::text
     or coalesce(doc->>'whtSatang', '') is distinct from inv.wht_satang::text
     or coalesce(doc->>'whtRateBps', '') is distinct from inv.wht_rate_bps::text
     or coalesce(doc->>'amountDueSatang', '') is distinct from inv.amount_satang::text then
    raise exception 'The issued snapshot does not match the invoice.';
  end if;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  if current_lock is null or not isfinite(current_lock) or inv.issue_date > current_lock then
    raise exception 'Post a journal only into a closed period.';
  end if;
  if inv.discount_satang > inv.subtotal_satang or jsonb_typeof(inv.tax_breakdown) is distinct from 'array' or jsonb_array_length(inv.tax_breakdown) = 0 then
    raise exception 'The stored totals do not match the VAT treatment.';
  end if;
  for rec in select value from jsonb_array_elements(inv.tax_breakdown) as t(value) loop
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
    if inv.prices_include_vat then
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
  gross := case when inv.prices_include_vat then inv.total_satang else base_sum end;
  if vat_sum is distinct from inv.vat_satang
     or base_sum + vat_sum is distinct from inv.total_satang
     or inv.amount_satang + inv.wht_satang is distinct from inv.total_satang
     or inv.wht_satang < 0 or inv.wht_rate_bps not between 0 and 10000
     or inv.wht_satang is distinct from div(2 * base_sum::numeric * inv.wht_rate_bps + 10000, 20000)::bigint
     or inv.subtotal_satang - inv.discount_satang is distinct from gross
     or inv.total_satang <= 0 then
    raise exception 'The stored totals do not match the VAT treatment.';
  end if;
  if not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '1130')
     or (base_sum > 0 and not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '4100'))
     or (vat_sum > 0 and not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '2130')) then
    raise exception 'Journal line account is not on the chart.';
  end if;
  memo := 'Issued sales invoice ' || inv.number;
  if length(memo) > 200 then
    raise exception 'Enter a journal memo.';
  end if;
  treatment := case when vat_sum = 0 then 'no_vat' when inv.prices_include_vat then 'vat_inclusive' else 'vat_exclusive' end;
  treatment_label := case treatment when 'no_vat' then 'no VAT' when 'vat_inclusive' then 'VAT inclusive' else 'VAT exclusive' end;
  insert into public.journal_entries(org_id, entry_date, memo, created_by, source_invoice_id)
    values (p_org_id, inv.issue_date, memo, auth.uid(), p_invoice_id)
    returning id into entry_id;
  insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
    values (p_org_id, entry_id, line_no, '1130', inv.total_satang, 0);
  line_no := line_no + 1;
  if vat_sum > 0 then
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values (p_org_id, entry_id, line_no, '2130', 0, vat_sum);
    line_no := line_no + 1;
  end if;
  if base_sum > 0 then
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values (p_org_id, entry_id, line_no, '4100', 0, base_sum);
  end if;
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (
      p_org_id,
      auth.uid(),
      actor,
      'journal',
      entry_id,
      'journal_draft_posted',
      'Posted issued sales invoice ' || inv.number || ' as a draft journal. VAT treatment: ' || treatment_label || '. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
      jsonb_build_object(
        'entryId', entry_id::text,
        'entryDate', inv.issue_date::text,
        'debitSatang', inv.total_satang,
        'lineCount', case when vat_sum > 0 and base_sum > 0 then 3 when vat_sum > 0 or base_sum > 0 then 2 else 1 end,
        'kind', 'operational_journal',
        'filing', false,
        'invoiceId', p_invoice_id::text,
        'invoiceNumber', inv.number,
        'vatTreatment', treatment,
        'source', 'sales_invoice'
      )
    );
  return entry_id;
exception when unique_violation then
  raise exception 'This invoice is already posted.';
end;
$$;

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
  deposit_state record;
  wht_change bigint:=0;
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
    if abs(expected-vat_part)>1 then
      raise exception 'The stored VAT does not match the stated rate.';
    end if;
    base_sum := base_sum + base_part;
    vat_sum := vat_sum + vat_part;
  end loop;
  if coalesce(doc->>'baseSatang', '') is distinct from base_sum::text
     or coalesce(doc->>'vatSatang', '') is distinct from vat_sum::text
     or coalesce(doc->>'totalSatang', '') is distinct from (base_sum + vat_sum)::text
     or note.amount_satang + (doc->>'whtSatang')::bigint is distinct from base_sum + vat_sum
     or (doc->>'whtRateBps')::integer is distinct from inv.wht_rate_bps
     or (doc->>'whtSatang')::bigint not between 0 and inv.wht_satang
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
  select * into deposit_state from private.deposit_invoice_posted(p_org_id,inv.id);
  wht_change:=private.deposit_wht_target(p_org_id,inv.id,deposit_state.cash,p_credit_note_id)-deposit_state.wht;
  if base_sum + vat_sum + wht_change > inv.total_satang - posted_total - posted_receipt then
    raise exception 'This credit is larger than the receivable still posted.';
  end if;
  if not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '1130')
     or (base_sum > 0 and not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '4100'))
     or (wht_change<>0 and not exists(select 1 from public.gl_accounts where org_id=p_org_id and code='1150'))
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
  if wht_change<>0 then
    insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang) values
      (p_org_id,entry_id,line_no+1,'1150',greatest(wht_change,0),greatest(-wht_change,0)),
      (p_org_id,entry_id,line_no+2,'1130',greatest(-wht_change,0),greatest(wht_change,0));
    line_no:=line_no+2;
  end if;
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (
      p_org_id, auth.uid(), actor, 'journal', entry_id, 'journal_draft_posted',
      'Posted credit note ' || note.number || ' as a draft journal. VAT treatment: ' || treatment_label || '. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
      jsonb_build_object(
        'entryId', entry_id::text,
        'entryDate', note.issue_date::text,
        'debitSatang', base_sum + vat_sum + abs(wht_change),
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


create or replace function private.invoice_posted_ar_settled_satang(p_org_id uuid, p_invoice_id uuid)
returns bigint language sql stable set search_path = '' as $$
  select coalesce(sum(amount),0)::bigint from (
    select l.credit_satang-l.debit_satang amount
    from public.journal_entries j
    join public.payment_allocations a on a.org_id=j.org_id and a.id=j.source_allocation_id
    join public.journal_lines l on l.org_id=j.org_id and l.entry_id=j.id and l.account_code='1130'
    where j.org_id=p_org_id and a.invoice_id=p_invoice_id
    union all
    select a.amount_satang
    from public.payment_allocations a
    where a.org_id=p_org_id and a.invoice_id=p_invoice_id and a.amount_satang>0 and exists (
      select 1 from public.journal_entries j join public.journal_lines l on l.org_id=j.org_id and l.entry_id=j.id
      where j.org_id=a.org_id and j.source_payment_id=a.payment_id and l.account_code='1130' and l.credit_satang>0
    )
    union all
    select l.debit_satang-l.credit_satang
    from public.journal_entries j join public.credit_notes c on c.org_id=j.org_id and c.id=j.source_credit_note_id
    join public.journal_lines l on l.org_id=j.org_id and l.entry_id=j.id and l.account_code='1150'
    where j.org_id=p_org_id and c.invoice_id=p_invoice_id
  ) entries;
$$;
revoke all on function private.invoice_posted_ar_settled_satang(uuid,uuid) from public,anon,authenticated,service_role;

create function private.deposit_invoice_posted(p_org uuid,p_invoice uuid)
returns table(cash bigint,wht bigint) language sql stable set search_path='' as $$
  select coalesce(sum(case when l.account_code='2120' then l.debit_satang-l.credit_satang else 0 end),0)::bigint,
    coalesce(sum(case when l.account_code='1150' then l.debit_satang-l.credit_satang else 0 end),0)::bigint
  from public.journal_entries j join public.journal_lines l on l.org_id=j.org_id and l.entry_id=j.id
  left join public.payment_allocations a on a.org_id=j.org_id and a.id=j.source_allocation_id
  left join public.credit_notes c on c.org_id=j.org_id and c.id=j.source_credit_note_id
  where j.org_id=p_org and (a.invoice_id=p_invoice or c.invoice_id=p_invoice);
$$;
revoke all on function private.deposit_invoice_posted(uuid,uuid) from public,anon,authenticated,service_role;

create function private.deposit_wht_target(p_org uuid,p_invoice uuid,p_cash bigint,p_credit uuid default null)
returns bigint language plpgsql stable set search_path='' as $$
declare net numeric; tax numeric;
begin
  select i.amount_satang-coalesce(sum(c.amount_satang),0),i.wht_satang-coalesce(sum((c.snapshot->'document'->>'whtSatang')::bigint),0)
  into net,tax from public.invoices i left join public.credit_notes c on c.org_id=i.org_id and c.invoice_id=i.id
    and (c.id=p_credit or exists(select 1 from public.journal_entries j where j.org_id=c.org_id and j.source_credit_note_id=c.id))
  where i.org_id=p_org and i.id=p_invoice group by i.id;
  if p_cash=0 then return 0;end if;
  if net<=0 or tax<0 or p_cash<0 or p_cash>net then raise exception 'Deposit applications exceed the remaining invoice.';end if;
  return div(2*p_cash::numeric*tax+net,2*net)::bigint;
end;
$$;
revoke all on function private.deposit_wht_target(uuid,uuid,bigint,uuid) from public,anon,authenticated,service_role;

create function private.write_deposit_journal(p_org uuid,p_date date,p_memo text,p_payment uuid,p_allocation uuid,p_invoice uuid,p_source text,p_lines jsonb)
returns uuid language plpgsql security definer set search_path='' as $$
declare target uuid; line jsonb; pos integer:=0; debit numeric:=0; credit numeric:=0;
begin
  if not private.is_org_finance(p_org) then raise exception 'Only owners, admins, and accountants can post a draft journal';end if;
  if p_date is null or not isfinite(p_date) or length(p_memo) not between 1 and 200 then raise exception 'Invalid deposit journal details.';end if;
  for line in select value from jsonb_array_elements(p_lines) loop
    if (line->>'debit')::bigint=0 and (line->>'credit')::bigint=0 then continue;end if;
    if not exists(select 1 from public.gl_accounts where org_id=p_org and code=line->>'account') then raise exception 'Journal line account is not on the chart.';end if;
    if (line->>'debit')::numeric<0 or (line->>'credit')::numeric<0 then raise exception 'Invalid deposit journal amount.';end if;
    debit:=debit+(line->>'debit')::numeric;credit:=credit+(line->>'credit')::numeric;
  end loop;
  if debit<>credit or debit not between 1 and 9007199254740991 then raise exception 'Deposit journal must balance in safe integer satang.';end if;
  insert into public.journal_entries(org_id,entry_date,memo,created_by,source_payment_id,source_allocation_id)
    values(p_org,p_date,p_memo,auth.uid(),p_payment,p_allocation) returning id into target;
  for line in select value from jsonb_array_elements(p_lines) loop
    if (line->>'debit')::bigint=0 and (line->>'credit')::bigint=0 then continue;end if;
    pos:=pos+1;
    insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
      values(p_org,target,pos,line->>'account',(line->>'debit')::bigint,(line->>'credit')::bigint);
  end loop;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,auth.uid(),'journal',target,'journal_draft_posted',p_memo,
      jsonb_strip_nulls(jsonb_build_object('entryId',target,'entryDate',p_date,'debitSatang',debit,'lineCount',pos,
        'kind','operational_journal','filing',false,'source',p_source,'paymentId',p_payment,'allocationId',p_allocation,'invoiceId',p_invoice)));
  return target;
end;
$$;
revoke all on function private.write_deposit_journal(uuid,date,text,uuid,uuid,uuid,text,jsonb) from public,anon,authenticated,service_role;

create function private.post_deposit_payment_correction(p_org uuid,p_payment uuid,p_replay boolean default false)
returns void language plpgsql security definer set search_path='' as $$
declare pay public.payments; original public.payments; entry public.journal_entries; correction_date date; latest date; lines jsonb; account text;
begin
  select * into pay from public.payments where org_id=p_org and id=p_payment;
  select * into original from public.payments where org_id=p_org and id=coalesce(pay.reversal_of,pay.refund_of);
  select j.* into entry from public.journal_entries j where j.org_id=p_org and j.source_payment_id=original.id
    and exists(select 1 from public.journal_lines l where l.org_id=j.org_id and l.entry_id=j.id and l.account_code='2120');
  if not found then return;end if;
  perform 1 from public.clients where org_id=p_org and id=pay.client_id for update;
  if pay.verification_state<>'verified' or pay.client_id<>original.client_id then raise exception 'Verified deposit correction required.';end if;
  correction_date:=(pay.paid_at at time zone 'Asia/Bangkok')::date;
  select greatest(entry.entry_date,coalesce(max(j.entry_date),entry.entry_date)) into latest
    from public.journal_entries j join public.payment_allocations a on a.org_id=j.org_id and a.id=j.source_allocation_id
    where j.org_id=p_org and a.payment_id=original.id;
  if correction_date<latest then raise exception 'Correction predates the posted deposit or application.';end if;
  if not p_replay then perform private.assert_finance_date_open(p_org,correction_date);end if;
  if pay.reversal_of is not null then
    select jsonb_agg(jsonb_build_object('account',account_code,'debit',credit_satang,'credit',debit_satang) order by line_no)
      into lines from public.journal_lines where org_id=p_org and entry_id=entry.id;
  else
    account:=case when pay.method='cash' then '1110' when pay.method::text in ('transfer','promptpay','card','cheque') then '1120' end;
    if account is null then raise exception 'This refund method is not posted.';end if;
    lines:=jsonb_build_array(jsonb_build_object('account','2120','debit',-pay.amount_satang,'credit',0),jsonb_build_object('account',account,'debit',0,'credit',-pay.amount_satang));
  end if;
  perform private.write_deposit_journal(p_org,correction_date,'Customer deposit correction',pay.id,null,null,'customer_deposit_correction',lines);
end;
$$;
revoke all on function private.post_deposit_payment_correction(uuid,uuid,boolean) from public,anon,authenticated,service_role;

drop trigger b_guard_posted_customer_deposit_correction on public.payments;
drop function private.guard_posted_customer_deposit_correction();
create function private.post_inserted_deposit_correction()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  perform private.post_deposit_payment_correction(new.org_id,new.id);
  return new;
end;
$$;
revoke all on function private.post_inserted_deposit_correction() from public,anon,authenticated,service_role;
create trigger b_post_customer_deposit_correction after insert on public.payments
for each row when(new.refund_of is not null or new.reversal_of is not null) execute function private.post_inserted_deposit_correction();

create or replace function private.guard_posted_deposit_allocation_release()
returns trigger language plpgsql security definer set search_path='' as $$
declare pay public.payments; source_payment uuid; posted bigint; allocated bigint; released bigint; tax bigint; state record; correction_date date; latest date;
begin
  select * into pay from public.payments where org_id=new.org_id and id=new.payment_id;
  source_payment:=coalesce(pay.reversal_of,pay.id);
  perform 1 from public.clients where org_id=new.org_id and id=pay.client_id for update;
  select coalesce(sum(l.debit_satang-l.credit_satang),0)::bigint,max(j.entry_date) into posted,latest
    from public.payment_allocations a join public.journal_entries j on j.org_id=a.org_id and j.source_allocation_id=a.id
    join public.journal_lines l on l.org_id=j.org_id and l.entry_id=j.id and l.account_code='2120'
    join public.payments p on p.org_id=a.org_id and p.id=a.payment_id
    where a.org_id=new.org_id and a.invoice_id=new.invoice_id and (p.id=source_payment or p.reversal_of=source_payment);
  if posted<=0 then return new;end if;
  select coalesce(sum(a.amount_satang),0)::bigint into allocated from public.payment_allocations a
    join public.payments p on p.org_id=a.org_id and p.id=a.payment_id
    where a.org_id=new.org_id and a.invoice_id=new.invoice_id and (p.id=source_payment or p.reversal_of=source_payment);
  released:=greatest(posted-allocated,0);
  if released=0 then return new;end if;
  if released>posted then raise exception 'Release exceeds the posted deposit application.';end if;
  correction_date:=case when pay.reversal_of is null then (new.created_at at time zone 'Asia/Bangkok')::date else (pay.paid_at at time zone 'Asia/Bangkok')::date end;
  if correction_date<latest then raise exception 'Correction predates the posted deposit or application.';end if;
  perform private.assert_finance_date_open(new.org_id,correction_date);
  select * into state from private.deposit_invoice_posted(new.org_id,new.invoice_id);
  tax:=state.wht-private.deposit_wht_target(new.org_id,new.invoice_id,state.cash-released);
  if tax<0 then raise exception 'Invalid posted withholding balance.';end if;
  perform private.write_deposit_journal(new.org_id,correction_date,'Released customer deposit application',null,new.id,new.invoice_id,'deposit_application_release',
    jsonb_build_array(jsonb_build_object('account','1130','debit',released+tax,'credit',0),jsonb_build_object('account','2120','debit',0,'credit',released),jsonb_build_object('account','1150','debit',0,'credit',tax)));
  return new;
end;
$$;
drop trigger a_guard_posted_deposit_allocation_release on public.payment_allocations;
create trigger a_post_deposit_allocation_release after insert on public.payment_allocations
for each row when(new.amount_satang<0) execute function private.guard_posted_deposit_allocation_release();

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
  correction record;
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
  for correction in select id from public.payments where org_id=p_org_id and refund_of=pay.id and verification_state='verified' order by (reversal_of is not null),created_at,id loop
    perform private.post_deposit_payment_correction(p_org_id,correction.id,true);
  end loop;
  return entry_id;
exception when unique_violation then
  raise exception 'This receipt is already posted.';
end;
$$;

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
  state record;
  wht_part bigint;
  applied_amount bigint;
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
  select coalesce(sum(l.debit_satang-l.credit_satang),0)::bigint into posted_applied
    from public.payment_allocations a join public.journal_entries j on j.org_id=a.org_id and j.source_allocation_id=a.id
    join public.journal_lines l on l.org_id=j.org_id and l.entry_id=j.id and l.account_code='2120'
    where a.org_id=p_org_id and a.payment_id=pay.id;
  select coalesce(sum(-rf.amount_satang),0) into refunded_satang from public.payments rf
    where rf.org_id=p_org_id and rf.refund_of=pay.id and rf.verification_state='verified';
  select coalesce(sum(amount_satang),0) into net_pair_allocated from public.payment_allocations
    where org_id=p_org_id and payment_id=pay.id and invoice_id=alloc.invoice_id;
  select coalesce(sum(l.debit_satang-l.credit_satang),0)::bigint into pair_posted_applied
    from public.payment_allocations a join public.journal_entries j on j.org_id=a.org_id and j.source_allocation_id=a.id
    join public.journal_lines l on l.org_id=j.org_id and l.entry_id=j.id and l.account_code='2120'
    where a.org_id=p_org_id and a.payment_id=pay.id and a.invoice_id=alloc.invoice_id;
  applied_amount:=least(alloc.amount_satang,net_pair_allocated-pair_posted_applied);
  if applied_amount<=0 then
    raise exception 'This deposit allocation is no longer active.';
  end if;
  if applied_amount>held_deposit-posted_applied-refunded_satang then
    raise exception 'This deposit application exceeds the remaining posted customer deposit.';
  end if;
  select * into inv from public.invoices where org_id = p_org_id and id = alloc.invoice_id for update;
  if not found or not exists (select 1 from public.journal_entries where org_id = p_org_id and source_invoice_id = inv.id) then
    raise exception 'Post the sales invoice before applying a deposit.';
  end if;
  if inv.amount_satang+inv.wht_satang<>inv.total_satang then raise exception 'The stored totals do not match the VAT treatment.';end if;
  paid_on := (pay.paid_at at time zone 'Asia/Bangkok')::date;
  if paid_on is null or not isfinite(paid_on) or inv.issue_date is null or not isfinite(inv.issue_date) then
    raise exception 'Enter a journal date.';
  end if;
  select greatest(paid_on,inv.issue_date,(max(created_at) at time zone 'Asia/Bangkok')::date) into app_date
    from public.payment_allocations where org_id=p_org_id and payment_id=pay.id and invoice_id=alloc.invoice_id;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  if current_lock is null or not isfinite(current_lock) or app_date > current_lock then
    raise exception 'Post a journal only into a closed period.';
  end if;
  select coalesce(sum((c.snapshot->'document'->>'totalSatang')::bigint), 0) into posted_total
    from public.credit_notes c
    join public.journal_entries j on j.org_id = c.org_id and j.source_credit_note_id = c.id
    where c.org_id = p_org_id and c.invoice_id = inv.id;
  posted_receipt := private.invoice_posted_ar_settled_satang(p_org_id,inv.id);
  select * into state from private.deposit_invoice_posted(p_org_id,inv.id);
  wht_part:=private.deposit_wht_target(p_org_id,inv.id,state.cash+applied_amount)-state.wht;
  if wht_part<0 then raise exception 'Invalid posted withholding balance.';end if;
  if applied_amount+wht_part>inv.total_satang-posted_total-posted_receipt then
    raise exception 'This deposit application is larger than the receivable still posted.';
  end if;
  return private.write_deposit_journal(p_org_id,app_date,'Applied customer deposit to invoice '||inv.number,null,alloc.id,inv.id,'deposit_application',
    jsonb_build_array(jsonb_build_object('account','2120','debit',applied_amount,'credit',0),jsonb_build_object('account','1150','debit',wht_part,'credit',0),jsonb_build_object('account','1130','debit',0,'credit',applied_amount+wht_part)));
exception when unique_violation then
  raise exception 'This deposit application is already posted.';
end;
$$;
