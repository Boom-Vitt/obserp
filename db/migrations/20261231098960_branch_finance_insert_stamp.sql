-- Roles 184 C-5 (owner 2026-12-10/11; coordinator answer 2026-12-11): a row a branch-bound user creates carries a
-- branch, so that user reads it back. A source document's branch wins; else a user bound to exactly one site gets that
-- site; a manual journal, payment claim, expense claim or cost from a user bound to several sites with none chosen is
-- refused (22023) until they choose an operating site. Organisation-wide users and server jobs are unchanged. Only manual
-- journals (post_draft_journal) are stamped: payroll, stock, POS, recurring, document-posting and closing journals stay
-- organisation-wide as on main, since the poster's branch is not theirs.

-- The creator's operating site as a branch; null for organisation-wide finance readers and for unbound users.
create function private.creator_site(p_org uuid, p_refuse boolean)
returns text language plpgsql stable security definer set search_path = '' as $$
declare site text;
begin
  if (select auth.uid()) is null or p_org::text = any(private.site_scope_keys('finance', 'access')) then return null; end if;
  site := private.effective_operating_site(p_org);
  if site is null and p_refuse and exists (select 1 from public.staff_role_bindings b
      where b.org_id = p_org and b.user_id = (select auth.uid()) and b.active) then
    raise exception 'Choose an operating site before creating this record' using errcode = '22023';
  end if;
  -- shortcut: a site with no org_branches row stays unstamped (the branch keys need one); map sites to branches if they diverge.
  return (select b.branch_code from public.org_branches b where b.org_id = p_org and b.branch_code = site);
end $$;
revoke all on function private.creator_site(uuid, boolean) from public, anon, authenticated;

create function private.stamp_creator_branch()
returns trigger language plpgsql security definer set search_path = '' as $$
declare r jsonb := jsonb_strip_nulls(to_jsonb(new)); site text; refuse boolean := false;
begin
  -- Rows read through their invoice, payment, credit note or allocation keep no branch of their own.
  if r ?| array['home_branch', 'invoice_id', 'source_invoice_id', 'source_payment_id', 'source_credit_note_id', 'source_allocation_id'] then
    return new;
  end if;
  if tg_table_name = 'costs' then
    site := coalesce(
      (select p.branch_code from public.purchase_orders p where p.org_id = new.org_id and p.id = (r ->> 'purchase_order_id')::uuid),
      (select c.branch_code from public.expense_claims c where c.org_id = new.org_id and c.id = (r ->> 'expense_claim_id')::uuid));
    refuse := not r ?| array['purchase_order_id', 'expense_claim_id', 'vendor_bill_match_id', 'fx_document_id'];
  elsif tg_table_name = 'payment_claims' then
    -- A claim for invoices of one branch belongs to that branch.
    select case when count(distinct coalesce(i.branch_code, i.operating_site_code)) = 1 then min(coalesce(i.branch_code, i.operating_site_code)) end
      into site from public.invoices i
      where i.org_id = new.org_id and i.id in (select (a ->> 'invoice_id')::uuid from jsonb_array_elements(coalesce(r -> 'requested_allocations', '[]')) a);
    refuse := jsonb_array_length(coalesce(r -> 'requested_allocations', '[]')) = 0;
  end if;
  if site is null then site := private.creator_site(new.org_id, refuse); end if;
  if site is not null and exists (select 1 from public.org_branches b where b.org_id = new.org_id and b.branch_code = site) then
    new := jsonb_populate_record(new, jsonb_build_object('home_branch', site));
  end if;
  return new;
end $$;
revoke all on function private.stamp_creator_branch() from public, anon, authenticated;

alter table public.payment_claims add column home_branch text constraint payment_claims_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.payment_claims add constraint payment_claims_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index payment_claims_home_branch_idx on public.payment_claims(org_id, home_branch);
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('payment_claims', 'home_branch', 'internal', 'unverified', true);
alter policy branch_read on public.payment_claims using (
  (invoice_id is null and array[org_id::text, org_id::text || ':' || home_branch] && (select private.site_scope_keys('finance', 'access')))
  or exists (select from public.invoices i where i.org_id = payment_claims.org_id and i.id = payment_claims.invoice_id));

-- Named to fire before *_fill_viewed_branch, so a source document's branch wins over the viewed branch.
create trigger costs_branch_stamp before insert on public.costs for each row execute function private.stamp_creator_branch();
create trigger payments_branch_stamp before insert on public.payments for each row execute function private.stamp_creator_branch();
create trigger payment_claims_branch_stamp before insert on public.payment_claims for each row execute function private.stamp_creator_branch();

-- Replaced from 20261112153000_fixed_assets.sql (latest definition); manual journals take the creator's site (two changed lines).
create or replace function public.post_draft_journal(p_org_id uuid, p_entry_date date, p_memo text, p_lines jsonb)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  current_lock date;
  memo text;
  count_lines integer;
  elem jsonb;
  i integer;
  v_account_code text;
  debit_text text;
  credit_text text;
  debit bigint;
  credit bigint;
  debits bigint := 0;
  credits bigint := 0;
  entry_id uuid;
  actor text;
  site text;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can post a draft journal';
  end if;
  if p_entry_date is null or not isfinite(p_entry_date) then
    raise exception 'Enter a journal date.';
  end if;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  if current_lock is null or not isfinite(current_lock) or p_entry_date > current_lock then
    raise exception 'Post a journal only into a closed period.';
  end if;
  memo := btrim(p_memo);
  if memo is null or length(memo) < 1 or length(memo) > 200 then
    raise exception 'Enter a journal memo.';
  end if;
  if p_lines is null or jsonb_typeof(p_lines) is distinct from 'array' then
    raise exception 'A journal needs 2 to 20 lines.';
  end if;
  count_lines := jsonb_array_length(p_lines);
  if count_lines < 2 or count_lines > 20 then
    raise exception 'A journal needs 2 to 20 lines.';
  end if;

  for i in 0 .. count_lines - 1 loop
    elem := p_lines->i;
    if jsonb_typeof(elem) is distinct from 'object' then
      raise exception 'Journal line account is not on the chart.';
    end if;
    v_account_code := elem->>'accountCode';
    if v_account_code is null or v_account_code !~ '^[0-9]{4}$' or not exists (
      select 1 from public.gl_accounts where org_id = p_org_id and gl_accounts.code = v_account_code
    ) then
      raise exception 'Journal line account is not on the chart.';
    end if;
    debit_text := elem->>'debitSatang';
    credit_text := elem->>'creditSatang';
    if debit_text is null or credit_text is null or debit_text !~ '^[0-9]+$' or credit_text !~ '^[0-9]+$' then
      raise exception 'Journal line amount must be integer satang.';
    end if;
    begin
      debit := debit_text::bigint;
      credit := credit_text::bigint;
    exception when others then
      raise exception 'Journal line amount must be integer satang.';
    end;
    if debit > 9007199254740991 or credit > 9007199254740991 then
      raise exception 'Journal line amount must be integer satang.';
    end if;
    if debit > 0 and credit > 0 then
      raise exception 'A journal line is debit or credit, not both.';
    end if;
    if debit = 0 and credit = 0 then
      raise exception 'A journal line needs an amount.';
    end if;
    if debits > 9007199254740991 - debit or credits > 9007199254740991 - credit then
      raise exception 'Journal line amount must be integer satang.';
    end if;
    debits := debits + debit;
    credits := credits + credit;
  end loop;

  if debits is distinct from credits or debits <= 0 then
    raise exception 'Journal debits and credits do not balance.';
  end if;

  site := private.creator_site(p_org_id, true);
  insert into public.journal_entries(org_id, entry_date, memo, created_by, home_branch)
    values (p_org_id, p_entry_date, memo, auth.uid(), site)
    returning id into entry_id;

  for i in 0 .. count_lines - 1 loop
    elem := p_lines->i;
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values (
        p_org_id,
        entry_id,
        i + 1,
        elem->>'accountCode',
        (elem->>'debitSatang')::bigint,
        (elem->>'creditSatang')::bigint
      );
  end loop;

  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (
      p_org_id,
      auth.uid(),
      actor,
      'journal',
      entry_id,
      'journal_draft_posted',
      'Posted a draft journal on ' || p_entry_date::text || ' for ' || debits::text || ' satang. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
      jsonb_build_object(
        'entryId', entry_id::text,
        'entryDate', p_entry_date::text,
        'debitSatang', debits,
        'lineCount', count_lines,
        'kind', 'operational_journal',
        'filing', false
      )
    );
  return entry_id;
end;
$$;

-- Replaced from 20261119060014_branch_document_completion.sql (latest definition); the claim number carries the creator's site.
CREATE OR REPLACE FUNCTION public.create_expense_claim(p_org_id uuid, p_title text)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare result uuid; counter bigint; num text; site text; yr integer:=extract(year from (now() at time zone 'Asia/Bangkok'));
begin
  if not private.is_org_member(p_org_id) then raise exception 'Workspace membership required';end if;
  site := private.creator_site(p_org_id,true);
  loop
    num := private.allocate_branch_document_number(p_org_id,'EXP',yr,site,true);
    exit when not exists(select 1 from public.expense_claims where org_id=p_org_id and number=num);
  end loop;
  insert into public.expense_claims(org_id,number,employee,title) values(p_org_id,num,auth.uid(),btrim(p_title)) returning id into result;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'expense_claim',result,'created','Created expense claim '||num);
  return result;
end;
$function$;
