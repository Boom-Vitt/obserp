-- Keep the historical Supabase credit version from replaying non-idempotent SQL.
do $repair$
declare old_credit boolean := false;
begin
  if to_regclass('supabase_migrations.schema_migrations') is not null then
    execute $journal$select exists(select 1 from supabase_migrations.schema_migrations
      where version = '20261118050000' and name = 'customer_credit_lifecycle')$journal$
      into old_credit;
  end if;
  if old_credit then
    if to_regclass('private.transaction_credit_checks') is null then
      raise exception 'Credit migration history does not match the installed schema';
    end if;
    return;
  end if;
  execute $credit_body$
-- Drafts are assessed individually. Credit is reserved only by issued receivables;
-- issue_invoice already serializes issuance on the customer's row.
alter table public.credit_overrides add column consumed_txid bigint;

create or replace function private.log_credit_override()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
  values (new.org_id, new.created_by, (select email from auth.users where id = new.created_by),
    'client', new.client_id, 'credit_override',
    'Overrode credit hold for ' || new.document_kind || ': ' || btrim(new.reason),
    new.snapshot || jsonb_build_object('documentKind', new.document_kind, 'documentId', new.document_id, 'reason', btrim(new.reason)));
  return new;
end;
$$;

create function private.prepare_credit_override()
returns trigger language plpgsql set search_path = '' as $$
begin
  new.consumed_txid := null;
  return new;
end;
$$;
revoke all on function private.prepare_credit_override() from public, anon, authenticated, service_role;
create trigger prepare_credit_override before insert on public.credit_overrides
  for each row execute function private.prepare_credit_override();

create function private.customer_credit_status(p_org_id uuid, p_client_id uuid)
returns jsonb language plpgsql volatile security definer set search_path = '' as $$
declare result jsonb;
begin
  select jsonb_build_object(
    'creditLimitSatang', c.credit_limit_satang,
    'paymentTermsDays', c.payment_terms_days,
    'overdueLimitDays', c.credit_overdue_days,
    'policy', c.credit_policy,
    'outstandingSatang', coalesce(ar.outstanding, 0),
    'oldestOverdueDays', coalesce(ar.late, 0))
    into result
  from public.clients c
  left join lateral (
    select sum(b.outstanding_satang) outstanding,
      max((now() at time zone 'Asia/Bangkok')::date - i.due_date)
        filter (where i.due_date < (now() at time zone 'Asia/Bangkok')::date) late
    from public.invoice_balances b
    join public.invoices i on i.org_id = b.org_id and i.id = b.invoice_id
    where b.org_id = c.org_id and b.client_id = c.id
      and b.status not in ('draft', 'cancelled') and b.outstanding_satang > 0
  ) ar on true
  where c.org_id = p_org_id and c.id = p_client_id;
  return result;
end;
$$;
revoke all on function private.customer_credit_status(uuid, uuid) from public, anon, authenticated, service_role;

create or replace function public.client_credit_status(p_org_id uuid, p_client_id uuid)
returns jsonb language plpgsql volatile security definer set search_path = '' as $$
begin
  if not private.is_org_member(p_org_id) then return null; end if;
  return private.customer_credit_status(p_org_id, p_client_id);
end;
$$;

create function private.validate_credit_reason(p_org_id uuid, p_reason text)
returns text language plpgsql security definer set search_path = '' as $$
declare reason text := nullif(btrim(p_reason), '');
begin
  if reason is null then return null; end if;
  if not private.is_org_staff(p_org_id) then
    raise exception 'Only owners and admins can override a credit hold.';
  end if;
  if length(reason) not between 5 and 500 then
    raise exception 'Give an override reason of 5 to 500 characters.';
  end if;
  return reason;
end;
$$;
revoke all on function private.validate_credit_reason(uuid, text) from public, anon, service_role;
grant execute on function private.validate_credit_reason(uuid, text) to authenticated;

-- A batch checks its final totals, including when an invoker skips explicit
-- finalization. The deferred trigger makes the temporary bypass fail closed.
create table private.transaction_credit_checks (
  transaction_id bigint not null,
  document_kind text not null check (document_kind in ('quote', 'invoice')),
  document_id uuid not null,
  org_id uuid not null,
  actor_id uuid,
  reason text,
  primary key (transaction_id, document_kind, document_id)
);
revoke all on private.transaction_credit_checks from public, anon, authenticated, service_role;

create function private.check_document_credit(
  p_org_id uuid, p_client_id uuid, p_kind text, p_document_id uuid,
  p_amount_satang bigint, p_force boolean default false, p_reason text default null
) returns void language plpgsql volatile security definer set search_path = '' as $$
declare
  credit jsonb;
  override_id uuid;
  reason text := coalesce(p_reason, nullif(current_setting('bbn.credit_override_reason', true), ''));
  reasons jsonb := '[]'::jsonb;
begin
  if auth.uid() is null and auth.role() is distinct from 'service_role' then return; end if;
  if not p_force and current_setting('bbn.defer_credit_check', true) = 'on' then
    insert into private.transaction_credit_checks(transaction_id, document_kind, document_id, org_id, actor_id, reason)
      values (txid_current(), p_kind, p_document_id, p_org_id, auth.uid(), reason)
      on conflict (transaction_id, document_kind, document_id) do update
        set reason = coalesce(excluded.reason, transaction_credit_checks.reason);
    return;
  end if;
  credit := private.customer_credit_status(p_org_id, p_client_id);
  if credit is null then raise exception 'Credit status unavailable. Please retry.'; end if;
  if credit->>'policy' <> 'block' then return; end if;
  if credit->>'creditLimitSatang' is not null
    and (credit->>'outstandingSatang')::numeric + p_amount_satang > (credit->>'creditLimitSatang')::numeric then
    reasons := reasons || '"over_limit"'::jsonb;
  end if;
  if credit->>'overdueLimitDays' is not null
    and (credit->>'oldestOverdueDays')::integer > (credit->>'overdueLimitDays')::integer then
    reasons := reasons || '"overdue"'::jsonb;
  end if;
  if reasons = '[]'::jsonb then return; end if;

  if private.is_org_staff(p_org_id) then
    select o.id into override_id from public.credit_overrides o
      where o.org_id = p_org_id and o.client_id = p_client_id
        and o.document_kind = p_kind and o.document_id = p_document_id
        and o.created_by = auth.uid()
        and (o.consumed_txid is null or o.consumed_txid = txid_current())
        and case when jsonb_typeof(o.snapshot->'amountSatang') = 'number'
          then (o.snapshot->>'amountSatang')::numeric else 0 end >= p_amount_satang
      order by o.created_at desc, o.id limit 1 for update;
    if override_id is null and reason is not null then
      reason := private.validate_credit_reason(p_org_id, reason);
      insert into public.credit_overrides(org_id, client_id, document_kind, document_id, reason, snapshot)
        values (p_org_id, p_client_id, p_kind, p_document_id, reason,
          credit || jsonb_build_object('amountSatang', p_amount_satang, 'reasons', reasons))
        returning id into override_id;
    end if;
  end if;
  if override_id is null then
    raise exception 'Customer is on credit hold. An owner or admin must give an override reason.';
  end if;
  update public.credit_overrides set consumed_txid = txid_current() where id = override_id;
end;
$$;
revoke all on function private.check_document_credit(uuid, uuid, text, uuid, bigint, boolean, text)
  from public, anon, authenticated, service_role;

create function private.finish_document_credit(p_document text, p_document_id uuid)
returns void language plpgsql volatile security definer set search_path = '' as $$
declare pending private.transaction_credit_checks; i public.invoices; q public.quotes;
begin
  select * into pending from private.transaction_credit_checks
    where transaction_id = txid_current() and document_kind = p_document and document_id = p_document_id
    for update;
  if not found then return; end if;
  if pending.actor_id is distinct from auth.uid() then raise exception 'Credit check actor mismatch'; end if;
  if p_document = 'invoice' then
    select * into i from public.invoices where org_id = pending.org_id and id = p_document_id;
    if found and i.status <> 'cancelled' then
      perform private.check_document_credit(i.org_id, i.client_id, 'invoice', i.id,
        case when i.issued_snapshot_id is null then i.amount_satang else 0 end, true, pending.reason);
    end if;
  else
    select * into q from public.quotes where org_id = pending.org_id and id = p_document_id;
    if found then
      perform private.check_document_credit(q.org_id, q.client_id, 'quote', q.id, q.total_satang, true, pending.reason);
    end if;
  end if;
  delete from private.transaction_credit_checks
    where transaction_id = pending.transaction_id and document_kind = p_document and document_id = p_document_id;
end;
$$;
revoke all on function private.finish_document_credit(text, uuid) from public, anon;
grant execute on function private.finish_document_credit(text, uuid) to authenticated, service_role;

create function private.finish_transaction_credit()
returns trigger language plpgsql set search_path = '' as $$
begin
  perform private.finish_document_credit(new.document_kind, new.document_id);
  return null;
end;
$$;
revoke all on function private.finish_transaction_credit() from public, anon, authenticated, service_role;
create constraint trigger finish_transaction_credit after insert on private.transaction_credit_checks
  deferrable initially deferred for each row execute function private.finish_transaction_credit();

create or replace function private.guard_document_credit()
returns trigger language plpgsql security definer set search_path = '' as $$
declare kind text; amount bigint;
begin
  kind := case when tg_table_name = 'invoices' then 'invoice' else 'quote' end;
  amount := case when kind = 'invoice' then (to_jsonb(new)->>'amount_satang')::bigint
    else (to_jsonb(new)->>'total_satang')::bigint end;
  if tg_op = 'UPDATE' then
    if kind = 'invoice' then
      if new.status = 'cancelled' then return new; end if;
      if new.client_id = old.client_id and new.amount_satang = old.amount_satang
        and not (old.issued_snapshot_id is null and new.issued_snapshot_id is not null) then return new; end if;
    elsif new.client_id = old.client_id and new.total_satang = old.total_satang then return new;
    end if;
  end if;
  perform private.check_document_credit(new.org_id, new.client_id, kind, new.id, amount);
  return new;
end;
$$;
drop trigger guard_invoice_credit on public.invoices;
drop trigger guard_quote_credit on public.quotes;
create trigger z_guard_invoice_credit before insert or update on public.invoices
  for each row execute function private.guard_document_credit();
create trigger z_guard_quote_credit before insert or update on public.quotes
  for each row execute function private.guard_document_credit();

alter function public.convert_accepted_quote(uuid, uuid, uuid, jsonb, bigint, integer) set schema private;
alter function private.convert_accepted_quote(uuid, uuid, uuid, jsonb, bigint, integer) rename to credit_convert_quote_base;
revoke all on function private.credit_convert_quote_base(uuid, uuid, uuid, jsonb, bigint, integer)
  from public, anon, authenticated, service_role;

create function public.convert_accepted_quote(
  p_org_id uuid, p_quote_id uuid, p_key uuid, p_lines jsonb default null,
  p_deposit_satang bigint default null, p_deposit_bps integer default null
) returns uuid language plpgsql security definer set search_path = '' as $$
declare target uuid; previous text := coalesce(current_setting('bbn.defer_credit_check', true), '');
begin
  perform set_config('bbn.defer_credit_check', 'on', true);
  target := private.credit_convert_quote_base(p_org_id, p_quote_id, p_key, p_lines, p_deposit_satang, p_deposit_bps);
  perform set_config('bbn.defer_credit_check', previous, true);
  perform private.finish_document_credit('invoice', target);
  return target;
end;
$$;
revoke all on function public.convert_accepted_quote(uuid, uuid, uuid, jsonb, bigint, integer) from public, anon, service_role;
grant execute on function public.convert_accepted_quote(uuid, uuid, uuid, jsonb, bigint, integer) to authenticated;

create function public.convert_accepted_quote(
  p_org_id uuid, p_quote_id uuid, p_key uuid, p_lines jsonb,
  p_deposit_satang bigint, p_deposit_bps integer, p_credit_override_reason text
) returns uuid language plpgsql security definer set search_path = '' as $$
declare target uuid; previous text := coalesce(current_setting('bbn.credit_override_reason', true), '');
begin
  perform set_config('bbn.credit_override_reason', coalesce(private.validate_credit_reason(p_org_id, p_credit_override_reason), ''), true);
  target := public.convert_accepted_quote(p_org_id, p_quote_id, p_key, p_lines, p_deposit_satang, p_deposit_bps);
  perform set_config('bbn.credit_override_reason', previous, true);
  return target;
end;
$$;
revoke all on function public.convert_accepted_quote(uuid, uuid, uuid, jsonb, bigint, integer, text) from public, anon, service_role;
grant execute on function public.convert_accepted_quote(uuid, uuid, uuid, jsonb, bigint, integer, text) to authenticated;

alter function public.generate_subscription_occurrence(uuid, uuid, date) set schema private;
alter function private.generate_subscription_occurrence(uuid, uuid, date) rename to credit_generate_subscription_base;
revoke all on function private.credit_generate_subscription_base(uuid, uuid, date) from public, anon, authenticated, service_role;

create function public.generate_subscription_occurrence(p_org_id uuid, p_subscription_id uuid, p_occurrence date)
returns uuid language plpgsql security definer set search_path = '' as $$
declare target uuid; previous text := coalesce(current_setting('bbn.defer_credit_check', true), '');
begin
  perform set_config('bbn.defer_credit_check', 'on', true);
  target := private.credit_generate_subscription_base(p_org_id, p_subscription_id, p_occurrence);
  perform set_config('bbn.defer_credit_check', previous, true);
  perform private.finish_document_credit('invoice', target);
  return target;
end;
$$;
revoke all on function public.generate_subscription_occurrence(uuid, uuid, date) from public, anon;
grant execute on function public.generate_subscription_occurrence(uuid, uuid, date) to authenticated, service_role;

create function public.generate_subscription_occurrence(
  p_org_id uuid, p_subscription_id uuid, p_occurrence date, p_credit_override_reason text
) returns uuid language plpgsql security definer set search_path = '' as $$
declare target uuid; previous text := coalesce(current_setting('bbn.credit_override_reason', true), '');
begin
  perform set_config('bbn.credit_override_reason', coalesce(private.validate_credit_reason(p_org_id, p_credit_override_reason), ''), true);
  target := public.generate_subscription_occurrence(p_org_id, p_subscription_id, p_occurrence);
  perform set_config('bbn.credit_override_reason', previous, true);
  return target;
end;
$$;
revoke all on function public.generate_subscription_occurrence(uuid, uuid, date, text) from public, anon, service_role;
grant execute on function public.generate_subscription_occurrence(uuid, uuid, date, text) to authenticated;

alter function public.issue_invoice(uuid, uuid, integer, uuid) set schema private;
alter function private.issue_invoice(uuid, uuid, integer, uuid) rename to credit_issue_invoice_base;
revoke all on function private.credit_issue_invoice_base(uuid, uuid, integer, uuid) from public, anon, authenticated, service_role;

create function public.issue_invoice(p_org_id uuid, p_invoice_id uuid, p_expected_version integer, p_key uuid)
returns uuid language plpgsql security definer set search_path = '' as $$
declare target uuid; previous text := coalesce(current_setting('bbn.defer_credit_check', true), '');
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only staff may issue invoices'; end if;
  perform set_config('bbn.defer_credit_check', 'on', true);
  target := private.credit_issue_invoice_base(p_org_id, p_invoice_id, p_expected_version, p_key);
  perform set_config('bbn.defer_credit_check', previous, true);
  if previous <> 'on' then perform private.finish_document_credit('invoice', p_invoice_id); end if;
  return target;
end;
$$;
revoke all on function public.issue_invoice(uuid, uuid, integer, uuid) from public, anon, service_role;
grant execute on function public.issue_invoice(uuid, uuid, integer, uuid) to authenticated;

create function public.issue_invoice(
  p_org_id uuid, p_invoice_id uuid, p_expected_version integer, p_key uuid, p_credit_override_reason text
) returns uuid language plpgsql security definer set search_path = '' as $$
declare target uuid; previous text := coalesce(current_setting('bbn.credit_override_reason', true), '');
begin
  perform set_config('bbn.credit_override_reason', coalesce(private.validate_credit_reason(p_org_id, p_credit_override_reason), ''), true);
  target := public.issue_invoice(p_org_id, p_invoice_id, p_expected_version, p_key);
  perform set_config('bbn.credit_override_reason', previous, true);
  return target;
end;
$$;
revoke all on function public.issue_invoice(uuid, uuid, integer, uuid, text) from public, anon, service_role;
grant execute on function public.issue_invoice(uuid, uuid, integer, uuid, text) to authenticated;

create function public.issue_tax_invoice(
  p_org_id uuid, p_invoice_id uuid, p_expected_version integer, p_key uuid,
  p_doc_type text, p_branch_code text, p_credit_override_reason text
) returns uuid language plpgsql security definer set search_path = '' as $$
declare target uuid; previous text := coalesce(current_setting('bbn.credit_override_reason', true), '');
begin
  perform set_config('bbn.credit_override_reason', coalesce(private.validate_credit_reason(p_org_id, p_credit_override_reason), ''), true);
  target := public.issue_tax_invoice(p_org_id, p_invoice_id, p_expected_version, p_key, p_doc_type, p_branch_code);
  perform set_config('bbn.credit_override_reason', previous, true);
  return target;
end;
$$;
revoke all on function public.issue_tax_invoice(uuid, uuid, integer, uuid, text, text, text) from public, anon, service_role;
grant execute on function public.issue_tax_invoice(uuid, uuid, integer, uuid, text, text, text) to authenticated;

alter function public.save_document_lines(text, uuid, jsonb, uuid[]) set schema private;
alter function private.save_document_lines(text, uuid, jsonb, uuid[]) rename to credit_save_lines_base;
revoke all on function private.credit_save_lines_base(text, uuid, jsonb, uuid[]) from public, anon, service_role;
grant execute on function private.credit_save_lines_base(text, uuid, jsonb, uuid[]) to authenticated;

create function public.save_document_lines(p_document text, p_document_id uuid, p_rows jsonb, p_deleted uuid[])
returns void language plpgsql set search_path = '' as $$
declare previous text := coalesce(current_setting('bbn.defer_credit_check', true), '');
begin
  perform set_config('bbn.defer_credit_check', 'on', true);
  perform private.credit_save_lines_base(p_document, p_document_id, p_rows, p_deleted);
  perform set_config('bbn.defer_credit_check', previous, true);
  perform private.finish_document_credit(p_document, p_document_id);
end;
$$;
revoke all on function public.save_document_lines(text, uuid, jsonb, uuid[]) from public, anon, service_role;
grant execute on function public.save_document_lines(text, uuid, jsonb, uuid[]) to authenticated;

create function public.save_document_lines(
  p_document text, p_document_id uuid, p_rows jsonb, p_deleted uuid[], p_credit_override_reason text
) returns void language plpgsql set search_path = '' as $$
declare tenant uuid; previous text := coalesce(current_setting('bbn.credit_override_reason', true), '');
begin
  if p_document = 'quote' then select org_id into tenant from public.quotes where id = p_document_id;
  elsif p_document = 'invoice' then select org_id into tenant from public.invoices where id = p_document_id;
  else raise exception 'Credit override requires a quote or invoice'; end if;
  if tenant is null then raise exception 'Document unavailable'; end if;
  perform set_config('bbn.credit_override_reason', coalesce(private.validate_credit_reason(tenant, p_credit_override_reason), ''), true);
  perform public.save_document_lines(p_document, p_document_id, p_rows, p_deleted);
  perform set_config('bbn.credit_override_reason', previous, true);
end;
$$;
revoke all on function public.save_document_lines(text, uuid, jsonb, uuid[], text) from public, anon, service_role;
grant execute on function public.save_document_lines(text, uuid, jsonb, uuid[], text) to authenticated;

create function public.update_credit_document(
  p_org_id uuid, p_document text, p_document_id uuid, p_changes jsonb, p_credit_override_reason text
) returns uuid language plpgsql set search_path = '' as $$
declare i public.invoices; q public.quotes; tenant uuid; target uuid;
  previous text := coalesce(current_setting('bbn.credit_override_reason', true), '');
begin
  if jsonb_typeof(p_changes) is distinct from 'object' then raise exception 'Invalid document changes'; end if;
  if p_document = 'invoice' then
    if p_changes - array['client_id','project_id','number','branch_code','issue_date','due_date','amount_satang','is_recurring','recurring_interval','notes'] <> '{}'::jsonb then
      raise exception 'Invalid invoice changes';
    end if;
    select * into i from public.invoices where org_id = p_org_id and id = p_document_id and status = 'draft' and issued_snapshot_id is null for update;
    if not found then return null; end if;
    tenant := i.org_id;
    i := jsonb_populate_record(i, p_changes);
    perform set_config('bbn.credit_override_reason', coalesce(private.validate_credit_reason(tenant, p_credit_override_reason), ''), true);
    update public.invoices set client_id = i.client_id, project_id = i.project_id, number = i.number,
      branch_code = i.branch_code, issue_date = i.issue_date, due_date = i.due_date, amount_satang = i.amount_satang,
      is_recurring = i.is_recurring, recurring_interval = i.recurring_interval, notes = i.notes
      where org_id = tenant and id = p_document_id and status = 'draft' and issued_snapshot_id is null returning id into target;
  elsif p_document = 'quote' then
    if p_changes - array['client_id','project_id','deal_id','number','issue_date','valid_until','discount_satang','notes'] <> '{}'::jsonb then
      raise exception 'Invalid quote changes';
    end if;
    select * into q from public.quotes where org_id = p_org_id and id = p_document_id and status in ('draft','sent') for no key update;
    if not found then return null; end if;
    tenant := q.org_id;
    q := jsonb_populate_record(q, p_changes);
    perform set_config('bbn.credit_override_reason', coalesce(private.validate_credit_reason(tenant, p_credit_override_reason), ''), true);
    update public.quotes set client_id = q.client_id, project_id = q.project_id, deal_id = q.deal_id, number = q.number,
      issue_date = q.issue_date, valid_until = q.valid_until, discount_satang = q.discount_satang, notes = q.notes
      where org_id = tenant and id = p_document_id and status in ('draft','sent') returning id into target;
  else raise exception 'Unknown credit document';
  end if;
  perform set_config('bbn.credit_override_reason', previous, true);
  return target;
end;
$$;
revoke all on function public.update_credit_document(uuid, text, uuid, jsonb, text) from public, anon, service_role;
grant execute on function public.update_credit_document(uuid, text, uuid, jsonb, text) to authenticated;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
  values ('credit_overrides', 'consumed_txid', 'internal', 'unverified', true);

-- Cash checkout is one transaction; its receipt clears the issued receivable.
alter function public.checkout_pos(uuid, uuid, uuid, jsonb, bigint, bigint, bigint, uuid, text) set schema private;
alter function private.checkout_pos(uuid, uuid, uuid, jsonb, bigint, bigint, bigint, uuid, text) rename to credit_checkout_base;
revoke all on function private.credit_checkout_base(uuid, uuid, uuid, jsonb, bigint, bigint, bigint, uuid, text)
  from public, anon, authenticated, service_role;

create function public.checkout_pos(
  p_org_id uuid, p_key uuid, p_client_id uuid, p_lines jsonb,
  p_discount_satang bigint, p_expected_total_satang bigint, p_cash_satang bigint,
  p_shift_id uuid default null, p_branch_code text default null
) returns jsonb language plpgsql security definer set search_path = '' as $$
declare result jsonb; previous text := coalesce(current_setting('bbn.defer_credit_check', true), '');
begin
  perform set_config('bbn.defer_credit_check', 'on', true);
  result := private.credit_checkout_base(p_org_id, p_key, p_client_id, p_lines,
    p_discount_satang, p_expected_total_satang, p_cash_satang, p_shift_id, p_branch_code);
  perform set_config('bbn.defer_credit_check', previous, true);
  perform private.finish_document_credit('invoice', (result->>'invoiceId')::uuid);
  return result;
end;
$$;
revoke all on function public.checkout_pos(uuid, uuid, uuid, jsonb, bigint, bigint, bigint, uuid, text)
  from public, anon, service_role;
grant execute on function public.checkout_pos(uuid, uuid, uuid, jsonb, bigint, bigint, bigint, uuid, text) to authenticated;

$credit_body$;
end;
$repair$;
