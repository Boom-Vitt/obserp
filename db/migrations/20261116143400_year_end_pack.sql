-- Year-end working pack: each chart account maps to one annual statement line,
-- and a closing entry moves income and expense balances to retained earnings.
-- The pack is support data for whoever prepares the annual statements.
-- It is not signed statutory financial statements and not a filing.

-- The line keys start with the account kind they accept. lib/finance/year-end-pack.ts carries the labels.
alter table public.gl_accounts add column statement_line text
  check (statement_line is null or (
    split_part(statement_line, '_', 1) = kind and statement_line in (
      'asset_cash', 'asset_receivables', 'asset_inventories', 'asset_other_current', 'asset_ppe', 'asset_other_non_current',
      'liability_payables', 'liability_other_current', 'liability_borrowings', 'liability_other_non_current',
      'equity_share_capital', 'equity_retained_earnings',
      'income_revenue', 'income_other',
      'expense_cost_of_sales', 'expense_selling', 'expense_administrative', 'expense_other', 'expense_finance_costs', 'expense_income_tax'
    )
  ));

-- Starting line for the codes the product itself adds. A finance user can change or clear it.
create function private.default_statement_line(p_code text)
returns text
language sql
immutable
set search_path = ''
as $$
  select case p_code
    when '1110' then 'asset_cash'
    when '1120' then 'asset_cash'
    when '1130' then 'asset_receivables'
    when '1140' then 'asset_other_current'
    when '1150' then 'asset_other_current'
    when '1210' then 'asset_ppe'
    when '1290' then 'asset_ppe'
    when '2110' then 'liability_payables'
    when '2120' then 'liability_other_current'
    when '2130' then 'liability_other_current'
    when '2140' then 'liability_other_current'
    when '2150' then 'liability_payables'
    when '2160' then 'liability_payables'
    when '2170' then 'liability_payables'
    when '3100' then 'equity_share_capital'
    when '3200' then 'equity_retained_earnings'
    when '4100' then 'income_revenue'
    when '4200' then 'income_other'
    when '5100' then 'expense_cost_of_sales'
    when '6100' then 'expense_administrative'
    when '6110' then 'expense_administrative'
    when '6120' then 'expense_administrative'
    when '6200' then 'expense_administrative'
    when '6201' then 'expense_other'
  end;
$$;

revoke all on function private.default_statement_line(text) from public, anon, authenticated, service_role;

create function private.default_gl_statement_line()
returns trigger
language plpgsql
set search_path = ''
as $$
declare
  line text := private.default_statement_line(new.code);
begin
  if new.statement_line is null and split_part(line, '_', 1) = new.kind then
    new.statement_line := line;
  end if;
  return new;
end;
$$;

revoke all on function private.default_gl_statement_line() from public, anon, authenticated, service_role;

create trigger gl_accounts_default_statement_line
  before insert on public.gl_accounts
  for each row execute function private.default_gl_statement_line();

update public.gl_accounts
  set statement_line = private.default_statement_line(code)
  where statement_line is null and split_part(private.default_statement_line(code), '_', 1) = kind;

create function public.set_statement_line(p_org_id uuid, p_code text, p_line text)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  line text := nullif(btrim(p_line), '');
  actor text;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can map the chart of accounts';
  end if;
  begin
    update public.gl_accounts set statement_line = line where org_id = p_org_id and code = p_code;
  exception when check_violation then
    raise exception 'Statement line does not fit this account.';
  end;
  if not found then
    raise exception 'Account is not on the chart.';
  end if;
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (p_org_id, auth.uid(), actor, 'gl_account', p_org_id, 'statement_line_set',
      'Mapped account ' || p_code || ' to ' || coalesce(line, 'no statement line') || '.',
      jsonb_build_object('accountCode', p_code, 'statementLine', line));
end;
$$;

revoke all on function public.set_statement_line(uuid, text, text) from public, anon, service_role;
grant execute on function public.set_statement_line(uuid, text, text) to authenticated;

-- A closing entry is dated on the year end it closes. Statements leave closing entries out,
-- so the year's income and expenses stay readable after the books are closed.
alter table public.journal_entries add column closing_year_end date
  check (closing_year_end is null or closing_year_end = entry_date);

create function public.post_year_end_closing(p_org_id uuid, p_year_end date)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  current_lock date;
  entry_id uuid;
  rec record;
  n integer := 0;
  debits bigint := 0;
  credits bigint := 0;
  actor text;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can post a year-end closing entry';
  end if;
  if p_year_end is null or not isfinite(p_year_end)
     or p_year_end <> (date_trunc('month', p_year_end) + interval '1 month' - interval '1 day')::date then
    raise exception 'Choose the last day of the financial year.';
  end if;
  -- The settings row also serialises two closing commands for one workspace.
  select lock_date into current_lock from public.org_settings where org_id = p_org_id for update;
  if current_lock is null or not isfinite(current_lock) or p_year_end > current_lock then
    raise exception 'Post a journal only into a closed period.';
  end if;
  if exists (select 1 from public.journal_entries where org_id = p_org_id and closing_year_end > p_year_end) then
    raise exception 'A later year is already closed.';
  end if;

  insert into public.gl_accounts(org_id, code, name_th, name_en, kind)
    values (p_org_id, '3200', 'กำไร (ขาดทุน) สะสม', 'Retained earnings', 'equity')
    on conflict (org_id, code) do nothing;
  if not exists (select 1 from public.gl_accounts where org_id = p_org_id and code = '3200' and kind = 'equity') then
    raise exception 'Account 3200 must be an equity account.';
  end if;

  insert into public.journal_entries(org_id, entry_date, memo, created_by, closing_year_end)
    values (p_org_id, p_year_end, 'Year-end closing to retained earnings ' || p_year_end::text, auth.uid(), p_year_end)
    returning id into entry_id;

  -- Whatever income and expense balance is left through the year end, including a late journal
  -- posted after an earlier closing entry.
  for rec in
    select l.account_code, (sum(l.debit_satang) - sum(l.credit_satang))::bigint as net
      from public.journal_lines l
      join public.journal_entries e on e.org_id = l.org_id and e.id = l.entry_id
      join public.gl_accounts a on a.org_id = l.org_id and a.code = l.account_code
      where l.org_id = p_org_id and e.entry_date <= p_year_end and a.kind in ('income', 'expense')
      group by l.account_code
      having sum(l.debit_satang) <> sum(l.credit_satang)
      order by l.account_code
  loop
    n := n + 1;
    -- ponytail: one closing journal holds 19 accounts plus retained earnings, the 20-line journal limit.
    -- Split into several closing journals when a chart carries more income and expense accounts.
    if n > 19 then
      raise exception 'Year-end closing needs more than 20 journal lines.';
    end if;
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values (p_org_id, entry_id, n, rec.account_code, greatest(-rec.net, 0), greatest(rec.net, 0));
    debits := debits + greatest(-rec.net, 0);
    credits := credits + greatest(rec.net, 0);
  end loop;
  if n = 0 then
    raise exception 'Nothing to close for this year.';
  end if;
  if debits <> credits then
    n := n + 1;
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values (p_org_id, entry_id, n, '3200', greatest(credits - debits, 0), greatest(debits - credits, 0));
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
      'Posted a year-end closing entry on ' || p_year_end::text || '. This is not signed statutory books and not a filing.',
      jsonb_build_object(
        'entryId', entry_id::text,
        'entryDate', p_year_end::text,
        'debitSatang', greatest(debits, credits),
        'lineCount', n,
        'kind', 'year_end_closing',
        'filing', false
      )
    );
  return entry_id;
end;
$$;

revoke all on function public.post_year_end_closing(uuid, date) from public, anon, service_role;
grant execute on function public.post_year_end_closing(uuid, date) to authenticated;

-- The year-end pack download uses the same checksum command as the other support downloads.
do $$
declare def text;
begin
  select pg_get_functiondef('public.record_support_export(uuid,text,text,text,integer)'::regprocedure) into def;
  -- Anchored on one kind, so a migration that adds a kind elsewhere in the list still applies in either order.
  if position('''accountant_pack_csv'',' in def)=0 then raise exception 'record_support_export kind list changed; update this migration';end if;
  def:=replace(def,'''accountant_pack_csv'',','''year_end_pack_csv'', ''accountant_pack_csv'',');
  execute def;
end;
$$;

-- Neither new column holds personal data: a statement line key and a year-end date.
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('gl_accounts', 'statement_line', 'internal', 'unverified', true),
  ('journal_entries', 'closing_year_end', 'internal', 'unverified', true);
