-- Recurring draft journals and accrual reversals (#298).
-- A template repeats a balanced draft journal monthly, quarterly, or yearly.
-- An accrual template also posts the opposite entry on the first day of the
-- next month. Entries follow the draft journal rule: they post only on dates
-- the finance lock covers. They never post on or before a date whose draft
-- trial balance was accepted, so an accepted close keeps its figures.
-- These are not signed statutory books and not a ภ.พ.30 or e-Tax filing.

create table public.recurring_journals (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  memo text not null check (length(btrim(memo)) between 1 and 170 and memo = btrim(memo)),
  frequency text not null check (frequency in ('monthly', 'quarterly', 'yearly')),
  start_date date not null check (isfinite(start_date)),
  end_date date check (end_date is null or (isfinite(end_date) and end_date >= start_date)),
  auto_reverse boolean not null default false,
  active boolean not null default true,
  lines jsonb not null check (jsonb_typeof(lines) = 'array'),
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  unique (org_id, id)
);

-- One row per posted entry. The primary key is what makes a due period post once.
create table public.recurring_journal_postings (
  org_id uuid not null,
  recurring_id uuid not null,
  period_date date not null check (isfinite(period_date)),
  kind text not null check (kind in ('entry', 'reversal')),
  entry_id uuid not null unique,
  created_at timestamptz not null default now(),
  primary key (recurring_id, period_date, kind),
  foreign key (org_id, recurring_id) references public.recurring_journals (org_id, id) on delete cascade,
  foreign key (org_id, entry_id) references public.journal_entries (org_id, id) on delete cascade
);

create index recurring_journals_org_idx on public.recurring_journals (org_id, created_at desc);
create index recurring_journals_created_by_idx on public.recurring_journals (created_by);
create index recurring_journal_postings_recurring_idx on public.recurring_journal_postings (org_id, recurring_id);
create index recurring_journal_postings_entry_idx on public.recurring_journal_postings (org_id, entry_id);

alter table public.recurring_journals enable row level security;
alter table public.recurring_journals force row level security;
alter table public.recurring_journal_postings enable row level security;
alter table public.recurring_journal_postings force row level security;
revoke all on public.recurring_journals from public, anon, authenticated, service_role;
revoke all on public.recurring_journal_postings from public, anon, authenticated, service_role;
grant select on public.recurring_journals to authenticated;
grant select on public.recurring_journal_postings to authenticated;
create policy tenant_read on public.recurring_journals for select to authenticated using (private.is_org_finance(org_id));
create policy tenant_read on public.recurring_journal_postings for select to authenticated using (private.is_org_finance(org_id));

-- Same line rules as post_draft_journal. Returns the debit total in satang.
create function private.recurring_journal_total(p_org_id uuid, p_lines jsonb)
returns bigint
language plpgsql
stable
set search_path = ''
as $$
declare
  count_lines integer;
  elem jsonb;
  i integer;
  account text;
  debit_text text;
  credit_text text;
  debit bigint;
  credit bigint;
  debits bigint := 0;
  credits bigint := 0;
begin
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
    account := elem->>'accountCode';
    if account is null or account !~ '^[0-9]{4}$' or not exists (
      select 1 from public.gl_accounts g where g.org_id = p_org_id and g.code = account
    ) then
      raise exception 'Journal line account is not on the chart.';
    end if;
    debit_text := elem->>'debitSatang';
    credit_text := elem->>'creditSatang';
    if debit_text is null or credit_text is null or debit_text !~ '^[0-9]{1,16}$' or credit_text !~ '^[0-9]{1,16}$' then
      raise exception 'Journal line amount must be integer satang.';
    end if;
    debit := debit_text::bigint;
    credit := credit_text::bigint;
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
  return debits;
end;
$$;

revoke all on function private.recurring_journal_total(uuid, jsonb) from public, anon, authenticated, service_role;

create function public.create_recurring_journal(
  p_org_id uuid,
  p_memo text,
  p_frequency text,
  p_start_date date,
  p_end_date date,
  p_auto_reverse boolean,
  p_lines jsonb
)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  memo text := btrim(p_memo);
  total bigint;
  recurring_id uuid;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can manage recurring journals';
  end if;
  if memo is null or length(memo) < 1 or length(memo) > 170 then
    raise exception 'Enter a memo of at most 170 characters.';
  end if;
  if p_frequency is null or p_frequency not in ('monthly', 'quarterly', 'yearly') then
    raise exception 'Choose monthly, quarterly, or yearly.';
  end if;
  if p_start_date is null or not isfinite(p_start_date) then
    raise exception 'Enter a start date.';
  end if;
  if p_end_date is not null and (not isfinite(p_end_date) or p_end_date < p_start_date) then
    raise exception 'The end date cannot be before the start date.';
  end if;
  total := private.recurring_journal_total(p_org_id, p_lines);
  insert into public.recurring_journals(org_id, memo, frequency, start_date, end_date, auto_reverse, lines, created_by)
    values (p_org_id, memo, p_frequency, p_start_date, p_end_date, coalesce(p_auto_reverse, false), p_lines, auth.uid())
    returning id into recurring_id;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (
      p_org_id, auth.uid(), 'journal', recurring_id, 'recurring_journal_created',
      'Created a ' || p_frequency || ' recurring draft journal from ' || p_start_date::text || ' for ' || total::text || ' satang.',
      jsonb_build_object('frequency', p_frequency, 'startDate', p_start_date::text, 'endDate', p_end_date::text, 'autoReverse', coalesce(p_auto_reverse, false), 'debitSatang', total)
    );
  return recurring_id;
end;
$$;

revoke all on function public.create_recurring_journal(uuid, text, text, date, date, boolean, jsonb) from public, anon, service_role;
grant execute on function public.create_recurring_journal(uuid, text, text, date, date, boolean, jsonb) to authenticated;

-- Stopping ends new entries. A reversal still owed for a posted accrual keeps posting.
create function public.stop_recurring_journal(p_org_id uuid, p_recurring_id uuid)
returns void
language plpgsql
security definer
set search_path = ''
as $$
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can manage recurring journals';
  end if;
  update public.recurring_journals set active = false
    where org_id = p_org_id and id = p_recurring_id and active;
  if not found then
    raise exception 'Recurring journal not found';
  end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary)
    values (p_org_id, auth.uid(), 'journal', p_recurring_id, 'recurring_journal_stopped', 'Stopped a recurring draft journal.');
end;
$$;

revoke all on function public.stop_recurring_journal(uuid, uuid) from public, anon, service_role;
grant execute on function public.stop_recurring_journal(uuid, uuid) to authenticated;

-- Header, posting claim, and close-chain audit for one recurring entry. The caller adds the lines.
create function private.insert_recurring_entry(
  p_org_id uuid,
  p_recurring_id uuid,
  p_period date,
  p_kind text,
  p_entry_date date,
  p_memo text,
  p_total bigint,
  p_line_count integer
)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  new_id uuid;
  actor text;
begin
  insert into public.journal_entries(org_id, entry_date, memo, created_by)
    values (p_org_id, p_entry_date, p_memo, auth.uid())
    returning id into new_id;
  insert into public.recurring_journal_postings(org_id, recurring_id, period_date, kind, entry_id)
    values (p_org_id, p_recurring_id, p_period, p_kind, new_id);
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (
      p_org_id, auth.uid(), actor, 'journal', new_id, 'journal_draft_posted',
      'Posted a recurring draft journal ' || p_kind || ' on ' || p_entry_date::text || ' for ' || p_total::text || ' satang. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
      jsonb_build_object(
        'entryId', new_id::text,
        'entryDate', p_entry_date::text,
        'debitSatang', p_total,
        'lineCount', p_line_count,
        'kind', 'operational_journal',
        'source', 'recurring_' || p_kind,
        'filing', false
      )
    );
  return new_id;
end;
$$;

revoke all on function private.insert_recurring_entry(uuid, uuid, date, text, date, text, bigint, integer) from public, anon, authenticated, service_role;

-- Posts every due entry of one template once. Safe to call again.
create function public.post_recurring_journal(p_org_id uuid, p_recurring_id uuid)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  t public.recurring_journals;
  current_lock date;
  accepted date;
  step interval;
  n integer := 0;
  d date;
  r date;
  entry uuid;
  reversal uuid;
  total bigint;
  count_lines integer;
  posted integer := 0;
  reversed integer := 0;
  closed integer := 0;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can post a draft journal';
  end if;
  -- Draft close acceptance takes this row lock too, so a period cannot be accepted mid-run.
  perform 1 from public.organizations where id = p_org_id for no key update;
  select * into t from public.recurring_journals where org_id = p_org_id and id = p_recurring_id for update;
  if not found then
    raise exception 'Recurring journal not found';
  end if;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  if current_lock is not null and isfinite(current_lock) then
    select max(through_date) into accepted from public.draft_close_acceptance_requests
      where org_id = p_org_id and status = 'confirmed';
    step := case t.frequency when 'monthly' then interval '1 month' when 'quarterly' then interval '3 months' else interval '1 year' end;
    loop
      d := (t.start_date + n * step)::date;
      exit when d > current_lock or (t.end_date is not null and d > t.end_date) or n >= 1200;
      n := n + 1;
      select entry_id into entry from public.recurring_journal_postings
        where recurring_id = t.id and period_date = d and kind = 'entry';
      if entry is null then
        continue when not t.active;
        if accepted is not null and d <= accepted then
          closed := closed + 1;
          continue;
        end if;
        total := private.recurring_journal_total(p_org_id, t.lines);
        count_lines := jsonb_array_length(t.lines);
        entry := private.insert_recurring_entry(p_org_id, t.id, d, 'entry', d, t.memo, total, count_lines);
        insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
          select p_org_id, entry, e.ordinality::integer, e.value->>'accountCode', (e.value->>'debitSatang')::bigint, (e.value->>'creditSatang')::bigint
          from jsonb_array_elements(t.lines) with ordinality e;
        posted := posted + 1;
      end if;
      continue when not t.auto_reverse;
      r := (date_trunc('month', d) + interval '1 month')::date;
      continue when r > current_lock;
      continue when exists (
        select 1 from public.recurring_journal_postings where recurring_id = t.id and period_date = d and kind = 'reversal'
      );
      if accepted is not null and r <= accepted then
        closed := closed + 1;
        continue;
      end if;
      select coalesce(sum(debit_satang), 0), count(*)::integer into total, count_lines
        from public.journal_lines where org_id = p_org_id and entry_id = entry;
      reversal := private.insert_recurring_entry(p_org_id, t.id, d, 'reversal', r, 'กลับรายการ / Reversal: ' || t.memo, total, count_lines);
      -- The posted lines with debit and credit swapped, so the pair nets to zero on every account.
      insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
        select org_id, reversal, line_no, account_code, credit_satang, debit_satang
        from public.journal_lines where org_id = p_org_id and entry_id = entry;
      reversed := reversed + 1;
    end loop;
  end if;
  return jsonb_build_object('posted', posted, 'reversed', reversed, 'skippedClosed', closed);
end;
$$;

revoke all on function public.post_recurring_journal(uuid, uuid) from public, anon, service_role;
grant execute on function public.post_recurring_journal(uuid, uuid) to authenticated;

-- Every public column carries a privacy classification. New columns start as unverified personal data until reviewed.
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.relname, a.attname, 'personal', 'unverified', true
from pg_catalog.pg_class c
  join pg_catalog.pg_namespace n on n.oid = c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
where n.nspname = 'public' and c.relkind = 'r'
  and c.relname in ('recurring_journals', 'recurring_journal_postings')
on conflict do nothing;
