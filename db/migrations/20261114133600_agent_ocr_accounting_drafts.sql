-- Human-confirmed OCR accounting drafts for AI Agent (#336).
-- Drafts sit in public.agent_approvals (status = 'pending', tool_name = 'propose_ocr_draft')
-- and never write to public.costs or public.journal_entries until an authorized finance
-- member explicitly calls public.confirm_agent_ocr_draft.

create function private.guard_agent_ocr_draft_approval()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
begin
  if tg_op = 'INSERT' and new.tool_name = 'propose_ocr_draft' then
    if new.payload ? 'confirmedRecord' then
      raise exception 'OCR drafts cannot include a confirmation record' using errcode = '22023';
    end if;
    if not private.is_org_finance(new.org_id)
       or not ('finance:access' = any(public.my_permissions(new.org_id))) then
      raise exception 'Only owners, admins, and accountants with finance access can create OCR accounting drafts'
        using errcode = '42501';
    end if;
  end if;

  if tg_op = 'UPDATE'
     and old.tool_name = 'propose_ocr_draft'
     and new.status = 'approved'
     and jsonb_typeof(new.payload -> 'confirmedRecord') is distinct from 'object' then
    raise exception 'Confirm OCR accounting drafts with confirm_agent_ocr_draft'
      using errcode = '22023';
  end if;

  return new;
end;
$$;

revoke all on function private.guard_agent_ocr_draft_approval() from public, anon, authenticated, service_role;

create trigger guard_agent_ocr_draft_approval
  before insert or update on public.agent_approvals
  for each row execute function private.guard_agent_ocr_draft_approval();

create function public.confirm_agent_ocr_draft(
  p_org_id uuid,
  p_approval_id uuid,
  p_payload jsonb default null,
  p_note text default null
)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := auth.uid();
  v_is_staff boolean;
  v_row public.agent_approvals;
  v_updated public.agent_approvals;
  v_effective_payload jsonb;
  v_confirmed_payload jsonb;
  v_clean_note text := nullif(btrim(coalesce(p_note, '')), '');
  v_draft_kind text;
  v_fields jsonb;
  v_vendor text;
  v_issue_date_text text;
  v_issue_date date;
  v_currency text;
  v_total_text text;
  v_total_satang bigint;
  v_has_subtotal boolean := false;
  v_subtotal_satang bigint := 0;
  v_has_vat boolean := false;
  v_vat_satang bigint := 0;
  v_has_wht boolean := false;
  v_wht_satang bigint := 0;
  v_bill jsonb;
  v_category_text text;
  v_notes text;
  v_journal jsonb;
  v_memo text;
  v_lines jsonb;
  v_line jsonb;
  v_line_idx integer;
  v_line_debit_text text;
  v_line_debit bigint;
  v_journal_debits bigint := 0;
  v_record_id uuid;
begin
  if v_actor is null or p_org_id is null or p_approval_id is null then
    raise exception 'Invalid OCR draft confirmation request' using errcode = '22023';
  end if;

  if not private.is_org_finance(p_org_id)
     or not ('assistant:access' = any(public.my_permissions(p_org_id)))
     or not ('finance:access' = any(public.my_permissions(p_org_id))) then
    raise exception 'Only owners, admins, and accountants with finance and AI access can confirm OCR accounting drafts'
      using errcode = '42501';
  end if;

  if v_clean_note is not null and length(v_clean_note) > 1000 then
    raise exception 'Decision note exceeds bounds' using errcode = '22023';
  end if;

  select * into v_row
    from public.agent_approvals
    where id = p_approval_id and org_id = p_org_id
    for update;

  if not found then
    raise exception 'OCR draft not found' using errcode = 'P0002';
  end if;

  if v_row.tool_name <> 'propose_ocr_draft' then
    raise exception 'Approval item is not an OCR accounting draft' using errcode = '22023';
  end if;

  if v_row.status <> 'pending' then
    raise exception 'OCR draft has already been decided' using errcode = '22023';
  end if;

  v_is_staff := private.is_org_staff(p_org_id);
  if not v_is_staff and v_row.user_id <> v_actor then
    raise exception 'Not authorized to confirm another member''s OCR draft' using errcode = '42501';
  end if;

  v_effective_payload := coalesce(p_payload, v_row.payload);
  if v_effective_payload is null
     or jsonb_typeof(v_effective_payload) <> 'object'
     or octet_length(v_effective_payload::text) > 60000 then
    raise exception 'Invalid OCR draft payload' using errcode = '22023';
  end if;

  v_draft_kind := btrim(coalesce(v_effective_payload ->> 'draftKind', ''));
  if v_draft_kind not in ('bill', 'journal') then
    raise exception 'Draft kind must be bill or journal' using errcode = '22023';
  end if;

  v_fields := v_effective_payload -> 'fields';
  if v_fields is null or jsonb_typeof(v_fields) <> 'object' then
    raise exception 'OCR draft fields are required' using errcode = '22023';
  end if;

  v_vendor := btrim(coalesce(v_fields ->> 'vendor', ''));
  if length(v_vendor) < 1 or length(v_vendor) > 200 then
    raise exception 'Vendor name is required before confirmation' using errcode = '22023';
  end if;

  v_issue_date_text := btrim(coalesce(v_fields ->> 'issueDate', ''));
  if v_issue_date_text !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$' then
    raise exception 'Valid document date (YYYY-MM-DD) is required before confirmation' using errcode = '22023';
  end if;
  begin
    v_issue_date := v_issue_date_text::date;
  exception when others then
    raise exception 'Valid document date (YYYY-MM-DD) is required before confirmation' using errcode = '22023';
  end;
  if not isfinite(v_issue_date) then
    raise exception 'Valid document date (YYYY-MM-DD) is required before confirmation' using errcode = '22023';
  end if;

  v_currency := upper(btrim(coalesce(v_fields ->> 'currency', 'THB')));
  if v_currency <> '' and v_currency <> 'THB' then
    raise exception 'Only THB drafts can be posted' using errcode = '22023';
  end if;

  v_total_text := v_fields ->> 'totalSatang';
  if v_total_text is null or v_total_text !~ '^[0-9]+$' then
    raise exception 'Total must be a positive integer in satang' using errcode = '22023';
  end if;
  v_total_satang := v_total_text::bigint;
  if v_total_satang < 1 or v_total_satang > 9007199254740991 then
    raise exception 'Total must be a positive integer in satang' using errcode = '22023';
  end if;

  if (v_fields ? 'subtotalSatang') and jsonb_typeof(v_fields -> 'subtotalSatang') <> 'null' then
    if (v_fields ->> 'subtotalSatang') is null or (v_fields ->> 'subtotalSatang') !~ '^[0-9]+$' then
      raise exception 'Subtotal must be a non-negative integer in satang' using errcode = '22023';
    end if;
    v_subtotal_satang := (v_fields ->> 'subtotalSatang')::bigint;
    if v_subtotal_satang < 0 or v_subtotal_satang > v_total_satang then
      raise exception 'Subtotal exceeds gross total in satang' using errcode = '22023';
    end if;
    v_has_subtotal := true;
  end if;

  if (v_fields ? 'vatSatang') and jsonb_typeof(v_fields -> 'vatSatang') <> 'null' then
    if (v_fields ->> 'vatSatang') is null or (v_fields ->> 'vatSatang') !~ '^[0-9]+$' then
      raise exception 'VAT must be a non-negative integer in satang' using errcode = '22023';
    end if;
    v_vat_satang := (v_fields ->> 'vatSatang')::bigint;
    if v_vat_satang < 0 or v_vat_satang > v_total_satang then
      raise exception 'VAT exceeds gross total in satang' using errcode = '22023';
    end if;
    v_has_vat := true;
  end if;

  if (v_fields ? 'whtSatang') and jsonb_typeof(v_fields -> 'whtSatang') <> 'null' then
    if (v_fields ->> 'whtSatang') is null or (v_fields ->> 'whtSatang') !~ '^[0-9]+$' then
      raise exception 'Withholding tax must be a non-negative integer in satang' using errcode = '22023';
    end if;
    v_wht_satang := (v_fields ->> 'whtSatang')::bigint;
    if v_wht_satang < 0 or v_wht_satang > v_total_satang then
      raise exception 'Withholding tax exceeds gross total in satang' using errcode = '22023';
    end if;
    v_has_wht := true;
  end if;

  if v_has_subtotal and v_has_vat then
    if v_subtotal_satang > 9007199254740991 - v_vat_satang
       or v_subtotal_satang + v_vat_satang <> v_total_satang then
      raise exception 'Subtotal plus VAT does not equal total in satang' using errcode = '22023';
    end if;
  elsif v_has_subtotal and not v_has_vat then
    if v_subtotal_satang <> v_total_satang then
      raise exception 'Subtotal does not equal total in satang' using errcode = '22023';
    end if;
  end if;

  if v_draft_kind = 'bill' then
    v_bill := v_effective_payload -> 'bill';
    if v_bill is null or jsonb_typeof(v_bill) <> 'object' then
      raise exception 'Bill details are required' using errcode = '22023';
    end if;
    v_category_text := btrim(coalesce(v_bill ->> 'category', 'other'));
    if v_category_text not in ('software', 'contractor', 'infra', 'marketing', 'salary', 'other') then
      raise exception 'Invalid bill cost category' using errcode = '22023';
    end if;
    v_notes := nullif(btrim(coalesce(v_bill ->> 'notes', '')), '');
    if v_notes is not null and length(v_notes) > 1000 then
      raise exception 'Bill notes exceed bounds' using errcode = '22023';
    end if;

    perform private.assert_finance_date_open(p_org_id, v_issue_date);

    insert into public.costs (
      org_id, category, amount_satang, incurred_on, vendor, notes
    )
    values (
      p_org_id, v_category_text::public.cost_category, v_total_satang, v_issue_date, v_vendor, v_notes
    )
    returning id into v_record_id;

    insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
    values (
      p_org_id,
      v_actor,
      'cost',
      v_record_id,
      'ocr_bill_confirmed',
      'Confirmed OCR draft bill for ' || v_vendor || ' (' || v_total_satang::text || ' satang)',
      jsonb_build_object(
        'approval_id', v_row.id,
        'category', v_category_text,
        'amount_satang', v_total_satang,
        'incurred_on', v_issue_date::text
      )
    );
  else
    v_journal := v_effective_payload -> 'journal';
    if v_journal is null or jsonb_typeof(v_journal) <> 'object' then
      raise exception 'Journal details are required' using errcode = '22023';
    end if;
    v_memo := btrim(coalesce(v_journal ->> 'memo', ''));
    v_lines := v_journal -> 'lines';
    if v_lines is null or jsonb_typeof(v_lines) <> 'array' or jsonb_array_length(v_lines) < 2 or jsonb_array_length(v_lines) > 20 then
      raise exception 'A journal needs 2 to 20 lines.' using errcode = '22023';
    end if;

    for v_line_idx in 0 .. jsonb_array_length(v_lines) - 1 loop
      v_line := v_lines -> v_line_idx;
      if jsonb_typeof(v_line) <> 'object' then
        raise exception 'Journal line must be an object' using errcode = '22023';
      end if;
      v_line_debit_text := v_line ->> 'debitSatang';
      if v_line_debit_text is null or v_line_debit_text !~ '^[0-9]+$' then
        raise exception 'Journal line amount must be integer satang.' using errcode = '22023';
      end if;
      v_line_debit := v_line_debit_text::bigint;
      if v_journal_debits > 9007199254740991 - v_line_debit then
        raise exception 'Journal line amount must be integer satang.' using errcode = '22023';
      end if;
      v_journal_debits := v_journal_debits + v_line_debit;
    end loop;

    if v_journal_debits <> v_total_satang then
      raise exception 'Journal total debits do not match document total in satang' using errcode = '22023';
    end if;

    v_record_id := public.post_draft_journal(p_org_id, v_issue_date, v_memo, v_lines);
  end if;

  v_confirmed_payload := jsonb_set(
    v_effective_payload,
    '{confirmedRecord}',
    jsonb_build_object(
      'kind', v_draft_kind,
      'recordId', v_record_id::text,
      'confirmedAt', now()
    ),
    true
  );

  update public.agent_approvals
    set status = 'approved',
        payload = v_confirmed_payload,
        decided_by_id = v_actor,
        decided_at = now(),
        decision_note = v_clean_note
    where id = v_row.id
    returning * into v_updated;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    v_actor,
    'agent_approval',
    v_row.id,
    'agent_ocr_draft_confirmed',
    'Confirmed AI OCR ' || v_draft_kind || ' draft',
    jsonb_build_object(
      'draft_kind', v_draft_kind,
      'record_id', v_record_id::text,
      'total_satang', v_total_satang,
      'has_vat', v_has_vat,
      'has_wht', v_has_wht,
      'target_user_id', v_row.user_id
    )
  );

  return jsonb_build_object(
    'approvalId', v_updated.id,
    'status', v_updated.status,
    'draftKind', v_draft_kind,
    'recordId', v_record_id,
    'totalSatang', v_total_satang,
    'decidedAt', v_updated.decided_at
  );
end;
$$;

revoke all on function public.confirm_agent_ocr_draft(uuid, uuid, jsonb, text) from public, anon, service_role;
grant execute on function public.confirm_agent_ocr_draft(uuid, uuid, jsonb, text) to authenticated;
