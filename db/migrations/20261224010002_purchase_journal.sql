-- Purchase-side draft journal: vendor bills and recorded costs, vendor payment runs, and
-- approved employee expense claims. Accounts come from posting_rules (20261224010001), the
-- date from the posting period rule, and a document posts at most once at a time.
--
-- document_postings links a document to its journal entry, the way fx_postings and
-- fixed_asset_postings already do. A reversal is a second, mirrored entry; the link keeps
-- both. After a reversal the document can post again (an expense claim that is rejected and
-- approved again), but never twice while a posting is active.
--
-- In auto mode the posting runs in the same transaction as the command that created or
-- approved the document (a deferred constraint trigger), so a posting that fails rolls the
-- command back with the posting error. Nothing is skipped silently.
-- Not signed statutory books, not a ภ.พ.30 or e-Tax filing.

create table public.document_postings (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  doc_type text not null check (doc_type in ('vendor_bill', 'vendor_payment', 'expense_claim')),
  doc_id uuid not null,
  entry_id uuid not null,
  reversal_entry_id uuid,
  reversed_at timestamptz,
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  unique (org_id, id),
  foreign key (org_id, entry_id) references public.journal_entries(org_id, id) on delete cascade,
  foreign key (org_id, reversal_entry_id) references public.journal_entries(org_id, id) on delete cascade,
  check ((reversal_entry_id is null) = (reversed_at is null)),
  check (reversal_entry_id is distinct from entry_id)
);
create unique index document_postings_one_active on public.document_postings(org_id, doc_type, doc_id) where reversal_entry_id is null;
create unique index document_postings_entry on public.document_postings(org_id, entry_id);
create unique index document_postings_reversal on public.document_postings(org_id, reversal_entry_id);
create index document_postings_doc_idx on public.document_postings(org_id, doc_type, doc_id);
create index document_postings_created_by_idx on public.document_postings(created_by);

comment on table public.document_postings is 'Purchase document to draft-journal entry. One active posting per document; a reversal fills reversal_entry_id once. Written only by post/reverse_purchase_document and the auto-posting triggers.';

alter table public.document_postings enable row level security;
alter table public.document_postings force row level security;
revoke all on public.document_postings from public, anon, authenticated, service_role;
grant select on public.document_postings to authenticated;
create policy finance_read on public.document_postings for select to authenticated using (private.is_org_finance(org_id));

insert into private.guardrail_table_rules(schema_name,table_name,access_kind,read_modules,write_modules,reason) values
 ('public','document_postings','module',array['finance'],array['finance'],'Purchase document to draft-journal link; writes through post/reverse_purchase_document');
create policy guardrail_session on public.document_postings as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy workspace_sso_session on public.document_postings as restrictive for all to authenticated using (private.workspace_sso_allowed(org_id)) with check (private.workspace_sso_allowed(org_id));
create policy guardrail_module_read on public.document_postings as restrictive for select to authenticated using (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_insert on public.document_postings as restrictive for insert to authenticated with check (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_update on public.document_postings as restrictive for update to authenticated using (private.has_any_module(org_id,'{finance}'::text[])) with check (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_delete on public.document_postings as restrictive for delete to authenticated using (private.has_any_module(org_id,'{finance}'::text[]));
create policy module_view on public.document_postings as restrictive for select to authenticated using (private.has_module_action(org_id,'finance','access'));
create trigger guard_module_action before insert or update or delete on public.document_postings for each row execute function private.guard_module_action();

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.table_name, c.column_name,
  case when c.column_name = 'created_by' then 'personal' else 'internal' end,
  case when c.column_name = 'created_by' then 'unverified' else 'metadata' end,
  true
from information_schema.columns c
where c.table_schema = 'public' and c.table_name = 'document_postings'
on conflict (table_name, column_name) do nothing;

-- The only change a posting link takes is its reversal, once. Delete stays open for the
-- workspace cascade; signed-in sessions have no delete grant.
create function private.guard_document_posting()
returns trigger language plpgsql set search_path = '' as $$
begin
  if old.reversal_entry_id is null and new.reversal_entry_id is not null
     and (to_jsonb(new) - 'reversal_entry_id' - 'reversed_at') = (to_jsonb(old) - 'reversal_entry_id' - 'reversed_at') then
    return new;
  end if;
  raise exception 'A document posting cannot be changed';
end;
$$;
revoke all on function private.guard_document_posting() from public, anon, authenticated, service_role;
create trigger document_postings_guard before update on public.document_postings
  for each row execute function private.guard_document_posting();

-- One balanced entry from signed amounts: positive debits, negative credits, zero skipped.
create function private.post_signed_journal(p_org_id uuid, p_entry_date date, p_memo text, p_lines jsonb)
returns uuid language plpgsql security definer set search_path = '' as $$
declare entry_id uuid; rec record; n integer := 0; debits bigint := 0; credits bigint := 0; memo text;
begin
  memo := btrim(left(btrim(p_memo), 200));
  if memo is null or memo = '' then raise exception 'Enter a journal memo.'; end if;
  insert into public.journal_entries(org_id, entry_date, memo, created_by)
    values (p_org_id, p_entry_date, memo, auth.uid()) returning id into entry_id;
  for rec in select e->>'code' as code, (e->>'amount')::bigint as amount from jsonb_array_elements(p_lines) e loop
    if rec.amount = 0 then continue; end if;
    if rec.code is null or not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = rec.code) then
      raise exception 'Posting account % is not on the chart. Install the chart of accounts or change the posting rule.', coalesce(rec.code, '-');
    end if;
    n := n + 1;
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values (p_org_id, entry_id, n, rec.code, greatest(rec.amount, 0), greatest(-rec.amount, 0));
    debits := debits + greatest(rec.amount, 0);
    credits := credits + greatest(-rec.amount, 0);
  end loop;
  if n < 2 then raise exception 'This document has nothing to post.'; end if;
  if debits <> credits then raise exception 'Journal debits and credits do not balance.'; end if;
  return entry_id;
end;
$$;
revoke all on function private.post_signed_journal(uuid, date, text, jsonb) from public, anon, authenticated, service_role;

-- The same close-chain row every other draft-journal post writes.
create function private.log_purchase_posting(p_org_id uuid, p_entry_id uuid, p_source text, p_summary text)
returns void language plpgsql security definer set search_path = '' as $$
declare e public.journal_entries; debits bigint; lines integer; actor text;
begin
  select * into e from public.journal_entries where org_id = p_org_id and id = p_entry_id;
  select coalesce(sum(debit_satang), 0), count(*) into debits, lines from public.journal_lines where org_id = p_org_id and entry_id = p_entry_id;
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (p_org_id, auth.uid(), actor, 'journal', p_entry_id, 'journal_draft_posted',
      p_summary || ' This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
      jsonb_build_object('entryId', p_entry_id::text, 'entryDate', e.entry_date::text, 'debitSatang', debits, 'lineCount', lines,
        'kind', 'operational_journal', 'filing', false, 'source', p_source));
end;
$$;
revoke all on function private.log_purchase_posting(uuid, uuid, text, text) from public, anon, authenticated, service_role;

-- The posting itself. No role check here: the public command checks the caller, and the
-- auto-posting trigger runs inside the command that approved the document.
create function private.post_purchase_document(p_org_id uuid, p_doc_type text, p_doc_id uuid)
returns uuid language plpgsql security definer set search_path = '' as $$
declare
  c public.costs; run public.vendor_payment_runs; claim public.expense_claims;
  entry_date date; memo text; lines jsonb; total bigint; entry_id uuid;
begin
  if p_doc_type = 'vendor_bill' then
    select * into c from public.costs where org_id = p_org_id and id = p_doc_id for update;
    -- Claim costs post with their claim; foreign-currency bills post through fx_postings.
    if not found or c.expense_claim_id is not null or c.fx_document_id is not null
       or c.purchase_cost_kind is not distinct from 'return_adjustment' or c.amount_satang = 0 then
      raise exception 'Only a vendor bill or a recorded cost can post here.';
    end if;
    entry_date := coalesce(c.bill_date, c.incurred_on);
    memo := case when c.amount_satang < 0 then 'Vendor credit ' when c.vendor_id is null then 'Cost ' else 'Vendor bill ' end
      || coalesce(c.bill_number, c.vendor, entry_date::text);
    -- Signs follow the cost: a vendor credit (negative) mirrors the bill.
    lines := jsonb_build_array(
      jsonb_build_object('code', private.posting_account(p_org_id, 'vendor_bill', case when c.category::text = 'inventory' then 'inventory' else 'expense' end), 'amount', c.amount_satang - c.input_vat_satang),
      jsonb_build_object('code', private.posting_account(p_org_id, 'vendor_bill', 'vat_input'), 'amount', c.input_vat_satang),
      jsonb_build_object('code', private.posting_account(p_org_id, 'vendor_bill', 'payable'), 'amount', -c.amount_satang));
  elsif p_doc_type = 'vendor_payment' then
    select * into run from public.vendor_payment_runs where org_id = p_org_id and id = p_doc_id for update;
    if not found then raise exception 'Vendor payment run unavailable.'; end if;
    if exists (
      select 1 from public.vendor_payment_run_items i
      where i.org_id = p_org_id and i.run_id = run.id and not exists (
        select 1 from public.document_postings d where d.org_id = p_org_id and d.doc_type = 'vendor_bill' and d.doc_id = i.cost_id and d.reversal_entry_id is null)
    ) then
      raise exception 'Post the vendor bills in this payment run first.';
    end if;
    entry_date := run.paid_on;
    memo := 'Vendor payment run ' || run.run_no;
    lines := jsonb_build_array(
      jsonb_build_object('code', private.posting_account(p_org_id, 'vendor_payment', 'payable'), 'amount', run.gross_satang),
      jsonb_build_object('code', private.posting_account(p_org_id, 'vendor_payment', 'withholding_payable'), 'amount', -run.wht_satang),
      jsonb_build_object('code', private.posting_account(p_org_id, 'vendor_payment', 'cash_bank'), 'amount', -run.net_satang));
  elsif p_doc_type = 'expense_claim' then
    select * into claim from public.expense_claims where org_id = p_org_id and id = p_doc_id for update;
    if not found or claim.status::text not in ('approved', 'paid') then raise exception 'Only an approved expense claim can post.'; end if;
    select coalesce(sum(amount_satang), 0) into total from public.expense_lines where org_id = p_org_id and claim_id = claim.id;
    entry_date := (claim.decided_at at time zone 'Asia/Bangkok')::date;
    memo := 'Expense claim ' || claim.number;
    lines := jsonb_build_array(
      jsonb_build_object('code', private.posting_account(p_org_id, 'expense_claim', 'expense'), 'amount', total),
      jsonb_build_object('code', private.posting_account(p_org_id, 'expense_claim', 'payable'), 'amount', -total));
  else
    raise exception 'Unknown posting document type.';
  end if;
  if exists (select 1 from public.document_postings where org_id = p_org_id and doc_type = p_doc_type and doc_id = p_doc_id and reversal_entry_id is null) then
    raise exception 'This document is already posted.';
  end if;
  perform private.assert_posting_date(p_org_id, entry_date);
  entry_id := private.post_signed_journal(p_org_id, entry_date, memo, lines);
  insert into public.document_postings(org_id, doc_type, doc_id, entry_id, created_by)
    values (p_org_id, p_doc_type, p_doc_id, entry_id, auth.uid());
  perform private.log_purchase_posting(p_org_id, entry_id, p_doc_type, 'Posted ' || memo || ' as a draft journal.');
  return entry_id;
exception when unique_violation then
  raise exception 'This document is already posted.';
end;
$$;
revoke all on function private.post_purchase_document(uuid, text, uuid) from public, anon, authenticated, service_role;

create function private.reverse_purchase_document(p_org_id uuid, p_doc_type text, p_doc_id uuid, p_entry_date date, p_reason text)
returns uuid language plpgsql security definer set search_path = '' as $$
declare dp public.document_postings; original public.journal_entries; reason text := btrim(coalesce(p_reason, '')); lines jsonb; new_entry uuid;
begin
  if char_length(reason) < 3 or char_length(reason) > 200 then raise exception 'Give a reversal reason of 3 to 200 characters'; end if;
  select * into dp from public.document_postings
    where org_id = p_org_id and doc_type = p_doc_type and doc_id = p_doc_id and reversal_entry_id is null for update;
  if not found then raise exception 'This document has no posting to reverse.'; end if;
  select * into original from public.journal_entries where org_id = p_org_id and id = dp.entry_id;
  perform private.assert_posting_date(p_org_id, p_entry_date);
  if p_entry_date < original.entry_date then raise exception 'A reversal cannot be dated before the posting it reverses.'; end if;
  select jsonb_agg(jsonb_build_object('code', account_code, 'amount', credit_satang - debit_satang) order by line_no) into lines
    from public.journal_lines where org_id = p_org_id and entry_id = original.id;
  new_entry := private.post_signed_journal(p_org_id, p_entry_date, 'Reversal: ' || original.memo, lines);
  update public.document_postings set reversal_entry_id = new_entry, reversed_at = now() where id = dp.id;
  perform private.log_purchase_posting(p_org_id, new_entry, 'reversal', 'Reversed ' || original.memo || ': ' || reason || '.');
  return new_entry;
end;
$$;
revoke all on function private.reverse_purchase_document(uuid, text, uuid, date, text) from public, anon, authenticated, service_role;

create function public.post_purchase_document(p_org_id uuid, p_doc_type text, p_doc_id uuid)
returns uuid language plpgsql security definer set search_path = '' as $$
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only owners, admins, and accountants can post a draft journal'; end if;
  return private.post_purchase_document(p_org_id, p_doc_type, p_doc_id);
end;
$$;
revoke all on function public.post_purchase_document(uuid, text, uuid) from public, anon, service_role;
grant execute on function public.post_purchase_document(uuid, text, uuid) to authenticated;

create function public.reverse_purchase_document(p_org_id uuid, p_doc_type text, p_doc_id uuid, p_entry_date date, p_reason text)
returns uuid language plpgsql security definer set search_path = '' as $$
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only owners, admins, and accountants can post a draft journal'; end if;
  return private.reverse_purchase_document(p_org_id, p_doc_type, p_doc_id, p_entry_date, p_reason);
end;
$$;
revoke all on function public.reverse_purchase_document(uuid, text, uuid, date, text) from public, anon, service_role;
grant execute on function public.reverse_purchase_document(uuid, text, uuid, date, text) to authenticated;

-- Auto mode. Deferred to the end of the command's transaction, so it sees the finished document
-- (a vendor credit sets its VAT after the insert) and a failure rolls the command back.
create function private.auto_post_purchase()
returns trigger language plpgsql security definer set search_path = '' as $$
declare doc text := tg_argv[0]; claim public.expense_claims; active boolean;
begin
  if private.posting_mode(new.org_id, doc) <> 'auto' then return null; end if;
  active := exists (select 1 from public.document_postings where org_id = new.org_id and doc_type = doc and doc_id = new.id and reversal_entry_id is null);
  if doc = 'vendor_bill' then
    if active or not exists (
      select 1 from public.costs c where c.org_id = new.org_id and c.id = new.id and c.expense_claim_id is null and c.fx_document_id is null
        and c.purchase_cost_kind is distinct from 'return_adjustment' and c.amount_satang <> 0
    ) then return null; end if;
    perform private.post_purchase_document(new.org_id, doc, new.id);
  elsif doc = 'vendor_payment' then
    if not active then perform private.post_purchase_document(new.org_id, doc, new.id); end if;
  elsif doc = 'expense_claim' then
    select * into claim from public.expense_claims where org_id = new.org_id and id = new.id;
    if not found then return null; end if;
    if claim.status::text in ('approved', 'paid') and not active then
      perform private.post_purchase_document(new.org_id, doc, new.id);
    elsif claim.status::text not in ('approved', 'paid') and active then
      perform private.reverse_purchase_document(new.org_id, doc, new.id, (now() at time zone 'Asia/Bangkok')::date,
        'Expense claim ' || claim.number || ' is no longer approved');
    end if;
  end if;
  return null;
end;
$$;
revoke all on function private.auto_post_purchase() from public, anon, authenticated, service_role;

create constraint trigger auto_post_vendor_bill after insert on public.costs
  deferrable initially deferred for each row execute function private.auto_post_purchase('vendor_bill');
create constraint trigger auto_post_vendor_payment after insert on public.vendor_payment_runs
  deferrable initially deferred for each row execute function private.auto_post_purchase('vendor_payment');
create constraint trigger auto_post_expense_claim after update of status on public.expense_claims
  deferrable initially deferred for each row when (old.status is distinct from new.status)
  execute function private.auto_post_purchase('expense_claim');

-- A posted cost keeps the amounts its journal used. Reverse the posting to change or delete it.
-- A delete reached through a workspace cascade (trigger depth above 1) is let through.
create function private.guard_posted_cost()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  if exists (select 1 from public.document_postings where org_id = old.org_id and doc_type = 'vendor_bill' and doc_id = old.id and reversal_entry_id is null) then
    if tg_op = 'DELETE' then
      if pg_trigger_depth() = 1 then raise exception 'This cost is posted to the draft journal. Reverse the posting before deleting it.'; end if;
      return old;
    end if;
    if (new.amount_satang, new.input_vat_satang, new.incurred_on, new.bill_date, new.category, new.expense_claim_id, new.fx_document_id, new.purchase_cost_kind)
       is distinct from (old.amount_satang, old.input_vat_satang, old.incurred_on, old.bill_date, old.category, old.expense_claim_id, old.fx_document_id, old.purchase_cost_kind) then
      raise exception 'This cost is posted to the draft journal. Reverse the posting before changing its amount, date, or category.';
    end if;
  end if;
  if tg_op = 'DELETE' then return old; end if;
  return new;
end;
$$;
revoke all on function private.guard_posted_cost() from public, anon, authenticated, service_role;
create trigger guard_posted_cost before update or delete on public.costs for each row execute function private.guard_posted_cost();

-- A posted payment run credited withholding payable with this record. Cancelling it would
-- leave the journal behind the ภ.ง.ด.3/53 list.
create function private.guard_posted_withholding()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  if old.cancelled_at is null and new.cancelled_at is not null and exists (
    select 1 from public.vendor_payment_run_items i
    join public.document_postings d on d.org_id = i.org_id and d.doc_type = 'vendor_payment' and d.doc_id = i.run_id and d.reversal_entry_id is null
    where i.org_id = old.org_id and i.withholding_id = old.id
  ) then
    raise exception 'Reverse the vendor payment posting before cancelling this withholding.';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_posted_withholding() from public, anon, authenticated, service_role;
create trigger guard_posted_withholding before update of cancelled_at on public.purchase_withholdings
  for each row execute function private.guard_posted_withholding();
