-- Budget comparative for the financial statements: one amount per income or expense
-- account and month. It is a plan a finance user types in, not a ledger posting.
-- The statements stay support data: not signed statutory financial statements and not a filing.
create table public.gl_budgets (
  org_id uuid not null references public.organizations(id),
  account_code text not null,
  month date not null check (extract(day from month) = 1),
  -- Signed like the profit and loss shows it: income and expenses are both entered as positive amounts.
  amount_satang bigint not null check (amount_satang <> 0 and amount_satang between -9999999999999 and 9999999999999),
  primary key (org_id, account_code, month),
  foreign key (org_id, account_code) references public.gl_accounts(org_id, code) on delete cascade
);
alter table public.gl_budgets enable row level security;
alter table public.gl_budgets force row level security;
revoke all on public.gl_budgets from public, anon, authenticated;
grant select on public.gl_budgets to authenticated;
create policy finance_read on public.gl_budgets for select to authenticated using (private.is_org_finance(org_id));

-- No budget column holds personal data: a workspace, an account code, a month and a planned amount.
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('gl_budgets', 'org_id', 'internal', 'unverified', true),
  ('gl_budgets', 'account_code', 'internal', 'unverified', true),
  ('gl_budgets', 'month', 'internal', 'unverified', true),
  ('gl_budgets', 'amount_satang', 'internal', 'unverified', true);

-- Rows are {accountCode, month: 'YYYY-MM', amountSatang}. A zero amount clears that month.
create function public.set_gl_budgets(p_org_id uuid, p_rows jsonb)
returns integer
language plpgsql
security definer
set search_path = ''
as $$
declare
  rec record;
  budget_month date;
  amount bigint;
  n integer := 0;
  actor text;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can set budgets';
  end if;
  if p_rows is null or jsonb_typeof(p_rows) <> 'array' or jsonb_array_length(p_rows) not between 1 and 2400 then
    raise exception 'Budget rows are not valid.';
  end if;
  perform 1 from public.organizations where id = p_org_id for update;
  for rec in
    select r.value->>'accountCode' as code, r.value->>'month' as month, r.value->>'amountSatang' as amount
      from jsonb_array_elements(p_rows) r
  loop
    if rec.code is null or rec.month is null or rec.month !~ '^[12][0-9]{3}-(0[1-9]|1[0-2])$'
      or rec.amount is null or rec.amount !~ '^-?[0-9]{1,13}$' then
      raise exception 'Budget rows are not valid.';
    end if;
    if not exists (select 1 from public.gl_accounts a
      where a.org_id = p_org_id and a.code = rec.code and a.kind in ('income', 'expense')) then
      raise exception 'Budget account is not an income or expense account on the chart.';
    end if;
    budget_month := (rec.month || '-01')::date;
    amount := rec.amount::bigint;
    if amount = 0 then
      delete from public.gl_budgets where org_id = p_org_id and account_code = rec.code and month = budget_month;
    else
      insert into public.gl_budgets(org_id, account_code, month, amount_satang)
        values (p_org_id, rec.code, budget_month, amount)
        on conflict (org_id, account_code, month) do update set amount_satang = excluded.amount_satang;
    end if;
    n := n + 1;
  end loop;
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (p_org_id, auth.uid(), actor, 'gl_account', p_org_id, 'budget_set',
      'Saved ' || n || ' budget amounts.', jsonb_build_object('rows', n));
  return n;
end;
$$;

revoke all on function public.set_gl_budgets(uuid, jsonb) from public, anon, service_role;
grant execute on function public.set_gl_budgets(uuid, jsonb) to authenticated;

-- The native workbook download uses the same checksum command as the other support downloads.
do $$
declare def text;
begin
  select pg_get_functiondef('public.record_support_export(uuid,text,text,text,integer)'::regprocedure) into def;
  -- Anchored on one kind, so a migration that adds another kind still applies in either order.
  if position('''accountant_pack_csv'',' in def)=0 then raise exception 'record_support_export kind list changed; update this migration';end if;
  def:=replace(def,'''accountant_pack_csv'',','''financial_statements_xlsx'', ''accountant_pack_csv'',');
  execute def;
end;
$$;
