-- Posting rules and posting settings per workspace, for the purchase side of the draft journal.
--
-- The accountant has not decided the chart, automatic or manual posting, or the period rule,
-- so each of those is a database setting with a safe default instead of a hard-coded value:
--   * posting_rules: one account per document type and line role. A missing row means the
--     default from private.posting_rule_defaults(), which uses the existing Thai SME chart.
--   * posting_settings: the period rule and the posting mode per document type. A missing row
--     means 'closed_only' (the rule post_draft_journal already uses: post only on or before the
--     finance lock) and 'manual' for every document type.
-- Not signed statutory books, not a ภ.พ.30 or e-Tax filing.

-- Approved employee expense claims are owed to the employee until paid. The Thai SME chart had
-- no accrued-expense account, so 2180 joins it the same way 1160 inventory did.
insert into public.gl_accounts(org_id,code,name_th,name_en,kind,statement_line)
  select org_id,'2180','ค่าใช้จ่ายค้างจ่าย','Accrued expenses','liability','liability_other_current'
  from public.gl_accounts where code='2110'
  on conflict do nothing;

do $$
declare def text; patched text;
begin
  def := pg_get_functiondef('public.install_thai_sme_chart(uuid)'::regprocedure);
  patched := replace(def,
    $x$values(p_org_id,'1160','สินค้าคงเหลือ','Inventory','asset','asset_other_current')$x$,
    $x$values(p_org_id,'1160','สินค้าคงเหลือ','Inventory','asset','asset_other_current'),
      (p_org_id,'2180','ค่าใช้จ่ายค้างจ่าย','Accrued expenses','liability','liability_other_current')$x$);
  if patched = def then raise exception 'install_thai_sme_chart changed; update this migration'; end if;
  execute patched;
end;
$$;

-- The one list of document types, line roles, default accounts and the account kind each role takes.
create function private.posting_rule_defaults()
returns table(doc_type text, line_role text, account_code text, account_kind text)
language sql immutable set search_path = '' as $$
  values
    ('vendor_bill', 'expense', '6100', 'expense'),
    ('vendor_bill', 'inventory', '1160', 'asset'),
    ('vendor_bill', 'vat_input', '1140', 'asset'),
    ('vendor_bill', 'payable', '2110', 'liability'),
    ('vendor_payment', 'payable', '2110', 'liability'),
    ('vendor_payment', 'withholding_payable', '2140', 'liability'),
    ('vendor_payment', 'cash_bank', '1120', 'asset'),
    ('expense_claim', 'expense', '6100', 'expense'),
    ('expense_claim', 'payable', '2180', 'liability')
$$;
revoke all on function private.posting_rule_defaults() from public, anon, authenticated, service_role;

create function private.posting_rule_known(p_doc_type text, p_line_role text)
returns boolean language sql immutable set search_path = '' as $$
  select exists(select 1 from private.posting_rule_defaults() d where d.doc_type = p_doc_type and d.line_role = p_line_role);
$$;
revoke all on function private.posting_rule_known(text, text) from public, anon, authenticated, service_role;

create table public.posting_rules (
  org_id uuid not null references public.organizations(id) on delete cascade,
  doc_type text not null,
  line_role text not null,
  account_code text not null,
  updated_by uuid references auth.users(id) on delete set null,
  updated_at timestamptz not null default now(),
  primary key (org_id, doc_type, line_role),
  foreign key (org_id, account_code) references public.gl_accounts(org_id, code),
  check (private.posting_rule_known(doc_type, line_role))
);
create index posting_rules_account_idx on public.posting_rules(org_id, account_code);
create index posting_rules_updated_by_idx on public.posting_rules(updated_by);

create table public.posting_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  period_rule text not null default 'closed_only' check (period_rule in ('closed_only', 'open_only')),
  vendor_bill_mode text not null default 'manual' check (vendor_bill_mode in ('manual', 'auto')),
  vendor_payment_mode text not null default 'manual' check (vendor_payment_mode in ('manual', 'auto')),
  expense_claim_mode text not null default 'manual' check (expense_claim_mode in ('manual', 'auto')),
  updated_by uuid references auth.users(id) on delete set null,
  updated_at timestamptz not null default now(),
  -- Automatic posting happens when the document is approved, in an open period.
  check (period_rule = 'open_only' or (vendor_bill_mode = 'manual' and vendor_payment_mode = 'manual' and expense_claim_mode = 'manual'))
);
create index posting_settings_updated_by_idx on public.posting_settings(updated_by);

comment on table public.posting_rules is 'Account per purchase document type and line role. A missing row means private.posting_rule_defaults(). Changed only through set_posting_rule.';
comment on table public.posting_settings is 'Period rule and manual/auto posting mode per purchase document type. A missing row means closed_only and manual. Changed only through set_posting_settings.';

alter table public.posting_rules enable row level security;
alter table public.posting_rules force row level security;
alter table public.posting_settings enable row level security;
alter table public.posting_settings force row level security;
revoke all on public.posting_rules, public.posting_settings from public, anon, authenticated, service_role;
grant select on public.posting_rules, public.posting_settings to authenticated;
create policy finance_read on public.posting_rules for select to authenticated using (private.is_org_finance(org_id));
create policy finance_read on public.posting_settings for select to authenticated using (private.is_org_finance(org_id));

insert into private.guardrail_table_rules(schema_name,table_name,access_kind,read_modules,write_modules,reason) values
 ('public','posting_rules','module',array['finance'],array['finance'],'Account per purchase document type and line role; writes through set_posting_rule'),
 ('public','posting_settings','module',array['finance'],array['finance'],'Period rule and posting mode per purchase document type; writes through set_posting_settings');
do $$
declare t text;
begin
  foreach t in array array['posting_rules','posting_settings'] loop
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))', t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using (private.workspace_sso_allowed(org_id)) with check (private.workspace_sso_allowed(org_id))', t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using (private.has_any_module(org_id,''{finance}''::text[]))', t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check (private.has_any_module(org_id,''{finance}''::text[]))', t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using (private.has_any_module(org_id,''{finance}''::text[])) with check (private.has_any_module(org_id,''{finance}''::text[]))', t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using (private.has_any_module(org_id,''{finance}''::text[]))', t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using (private.has_module_action(org_id,''finance'',''access''))', t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()', t);
  end loop;
end;
$$;

-- Saving a rule or a setting is an edit of finance settings, including the first row.
do $$
declare original text := pg_get_functiondef('private.guard_module_action()'::regprocedure); corrected text;
begin
  corrected := replace(original, E'''etax_email_settings'',''etax_email_deliveries'') then action_key:=''edit'';',
    E'''etax_email_settings'',''etax_email_deliveries'',''posting_rules'',''posting_settings'') then action_key:=''edit'';');
  if corrected = original then raise exception 'Expected the edit-only action mapping'; end if;
  execute corrected;
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.table_name, c.column_name,
  case when c.column_name = 'updated_by' then 'personal' else 'internal' end,
  case when c.column_name = 'updated_by' then 'unverified' else 'metadata' end,
  true
from information_schema.columns c
where c.table_schema = 'public' and c.table_name in ('posting_rules', 'posting_settings')
on conflict (table_name, column_name) do nothing;

-- Account the workspace uses for one line role: its own rule, or the default.
create function private.posting_account(p_org_id uuid, p_doc_type text, p_line_role text)
returns text language sql stable security definer set search_path = '' as $$
  select coalesce(
    (select r.account_code from public.posting_rules r where r.org_id = p_org_id and r.doc_type = p_doc_type and r.line_role = p_line_role),
    (select d.account_code from private.posting_rule_defaults() d where d.doc_type = p_doc_type and d.line_role = p_line_role));
$$;
revoke all on function private.posting_account(uuid, text, text) from public, anon, authenticated, service_role;

create function private.posting_mode(p_org_id uuid, p_doc_type text)
returns text language sql stable security definer set search_path = '' as $$
  select coalesce((select case p_doc_type
      when 'vendor_bill' then s.vendor_bill_mode
      when 'vendor_payment' then s.vendor_payment_mode
      when 'expense_claim' then s.expense_claim_mode end
    from public.posting_settings s where s.org_id = p_org_id), 'manual');
$$;
revoke all on function private.posting_mode(uuid, text) from public, anon, authenticated, service_role;

-- The date rule every new purchase posting uses.
-- closed_only: the existing post_draft_journal rule, on or before the finance lock.
-- open_only: after the finance lock; a locked date is refused.
create function private.assert_posting_date(p_org_id uuid, p_date date)
returns void language plpgsql stable security definer set search_path = '' as $$
declare rule text; locked date;
begin
  if p_date is null or not isfinite(p_date) then raise exception 'Enter a journal date.'; end if;
  rule := coalesce((select period_rule from public.posting_settings where org_id = p_org_id), 'closed_only');
  select lock_date into locked from public.org_settings where org_id = p_org_id;
  if rule = 'closed_only' then
    if locked is null or not isfinite(locked) or p_date > locked then raise exception 'Post a journal only into a closed period.'; end if;
  elsif locked is not null and p_date <= locked then
    raise exception 'Finance period is locked';
  end if;
end;
$$;
revoke all on function private.assert_posting_date(uuid, date) from public, anon, authenticated, service_role;

-- Everything the settings screen shows, from the same defaults the posting functions use.
create function public.posting_setup(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path = '' as $$
declare s public.posting_settings;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only owners, admins, and accountants can read posting rules'; end if;
  select * into s from public.posting_settings where org_id = p_org_id;
  return jsonb_build_object(
    'periodRule', coalesce(s.period_rule, 'closed_only'),
    'modes', jsonb_build_object(
      'vendor_bill', coalesce(s.vendor_bill_mode, 'manual'),
      'vendor_payment', coalesce(s.vendor_payment_mode, 'manual'),
      'expense_claim', coalesce(s.expense_claim_mode, 'manual')),
    'rules', (select coalesce(jsonb_agg(jsonb_build_object(
        'docType', d.doc_type,
        'lineRole', d.line_role,
        'accountKind', d.account_kind,
        'defaultCode', d.account_code,
        'accountCode', coalesce(r.account_code, d.account_code)) order by d.doc_type, d.line_role), '[]'::jsonb)
      from private.posting_rule_defaults() d
      left join public.posting_rules r on r.org_id = p_org_id and r.doc_type = d.doc_type and r.line_role = d.line_role));
end;
$$;
revoke all on function public.posting_setup(uuid) from public, anon, service_role;
grant execute on function public.posting_setup(uuid) to authenticated;

create function public.set_posting_rule(p_org_id uuid, p_doc_type text, p_line_role text, p_account_code text)
returns void language plpgsql security definer set search_path = '' as $$
declare wanted_kind text; actual_kind text; previous text;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only owners, admins, and accountants can change posting rules'; end if;
  select d.account_kind into wanted_kind from private.posting_rule_defaults() d where d.doc_type = p_doc_type and d.line_role = p_line_role;
  if not found then raise exception 'Unknown posting rule.'; end if;
  if p_account_code is null or p_account_code !~ '^[0-9]{4}$' then raise exception 'Journal line account is not on the chart.'; end if;
  select kind into actual_kind from public.gl_accounts where org_id = p_org_id and code = p_account_code;
  if not found then raise exception 'Journal line account is not on the chart.'; end if;
  if actual_kind is distinct from wanted_kind then raise exception 'This line needs an account of kind %.', wanted_kind; end if;
  previous := private.posting_account(p_org_id, p_doc_type, p_line_role);
  insert into public.posting_rules(org_id, doc_type, line_role, account_code, updated_by)
    values (p_org_id, p_doc_type, p_line_role, p_account_code, auth.uid())
    on conflict (org_id, doc_type, line_role) do update set account_code = excluded.account_code, updated_by = excluded.updated_by, updated_at = now();
  if previous is distinct from p_account_code then
    insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
      values (p_org_id, auth.uid(), 'posting_rule', null, 'posting_rule_updated',
        'Posting rule ' || p_doc_type || '/' || p_line_role || ' changed from ' || coalesce(previous, '-') || ' to ' || p_account_code,
        jsonb_build_object('docType', p_doc_type, 'lineRole', p_line_role, 'previous', previous, 'accountCode', p_account_code));
  end if;
end;
$$;
revoke all on function public.set_posting_rule(uuid, text, text, text) from public, anon, service_role;
grant execute on function public.set_posting_rule(uuid, text, text, text) to authenticated;

create function public.set_posting_settings(p_org_id uuid, p_period_rule text, p_vendor_bill_mode text, p_vendor_payment_mode text, p_expense_claim_mode text)
returns void language plpgsql security definer set search_path = '' as $$
declare before public.posting_settings;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only owners, admins, and accountants can change posting settings'; end if;
  if p_period_rule is null or p_period_rule not in ('closed_only', 'open_only') then raise exception 'Unknown period rule.'; end if;
  if p_vendor_bill_mode is null or p_vendor_payment_mode is null or p_expense_claim_mode is null
     or p_vendor_bill_mode not in ('manual', 'auto') or p_vendor_payment_mode not in ('manual', 'auto') or p_expense_claim_mode not in ('manual', 'auto') then
    raise exception 'Unknown posting mode.';
  end if;
  if p_period_rule = 'closed_only' and 'auto' in (p_vendor_bill_mode, p_vendor_payment_mode, p_expense_claim_mode) then
    raise exception 'Automatic posting needs the open-period rule.';
  end if;
  select * into before from public.posting_settings where org_id = p_org_id for update;
  insert into public.posting_settings(org_id, period_rule, vendor_bill_mode, vendor_payment_mode, expense_claim_mode, updated_by)
    values (p_org_id, p_period_rule, p_vendor_bill_mode, p_vendor_payment_mode, p_expense_claim_mode, auth.uid())
    on conflict (org_id) do update set period_rule = excluded.period_rule, vendor_bill_mode = excluded.vendor_bill_mode,
      vendor_payment_mode = excluded.vendor_payment_mode, expense_claim_mode = excluded.expense_claim_mode,
      updated_by = excluded.updated_by, updated_at = now();
  if (coalesce(before.period_rule, 'closed_only'), coalesce(before.vendor_bill_mode, 'manual'), coalesce(before.vendor_payment_mode, 'manual'), coalesce(before.expense_claim_mode, 'manual'))
     is distinct from (p_period_rule, p_vendor_bill_mode, p_vendor_payment_mode, p_expense_claim_mode) then
    insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
      values (p_org_id, auth.uid(), 'posting_settings', null, 'posting_settings_updated',
        'Posting settings: period ' || p_period_rule || ', vendor bill ' || p_vendor_bill_mode || ', vendor payment ' || p_vendor_payment_mode || ', expense claim ' || p_expense_claim_mode,
        jsonb_build_object('periodRule', p_period_rule, 'vendorBillMode', p_vendor_bill_mode, 'vendorPaymentMode', p_vendor_payment_mode, 'expenseClaimMode', p_expense_claim_mode,
          'previous', case when before.org_id is null then null else jsonb_build_object('periodRule', before.period_rule, 'vendorBillMode', before.vendor_bill_mode, 'vendorPaymentMode', before.vendor_payment_mode, 'expenseClaimMode', before.expense_claim_mode) end));
  end if;
end;
$$;
revoke all on function public.set_posting_settings(uuid, text, text, text, text) from public, anon, service_role;
grant execute on function public.set_posting_settings(uuid, text, text, text, text) to authenticated;
