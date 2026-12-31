-- Recurring draft journals, continued (#298): template editing, an unattended
-- scheduler, and one place that decides which dates a recurring entry may use.
-- Entries remain draft journals: not signed statutory books and not a ภ.พ.30 or e-Tax filing.

-- Which dates a recurring entry or reversal may post on. This is the only copy of the rule
-- in the database; lib/finance/recurring-journal.ts recurringDateStatus mirrors it for the preview.
-- 'due' posts now, 'closed' is skipped for good, 'waiting' is not reached yet (and every later date waits too).
-- Current rule, the draft journal model of docs/boombignose/LEGAL_CLOSE.md: post only on dates the
-- finance lock covers, never on or before an accepted draft trial balance.
-- Open owner decision (#298): whether recurring entries should instead post into open periods after
-- the lock. Switching means replacing this function (and its TypeScript mirror and the page note).
create function private.recurring_journal_date_status(p_lock date, p_accepted date, p_date date)
returns text
language sql
stable
set search_path = ''
as $$
  select case
    when p_lock is null or not isfinite(p_lock) or p_date > p_lock then 'waiting'
    when p_accepted is not null and p_date <= p_accepted then 'closed'
    else 'due'
  end;
$$;

revoke all on function private.recurring_journal_date_status(date, date, date) from public, anon, authenticated, service_role;

-- Same command for "Post due entries" and the scheduler. The server's service role may run it
-- for any workspace without a member session, as the other scheduled commands do.
create or replace function public.post_recurring_journal(p_org_id uuid, p_recurring_id uuid)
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
  date_status text;
  entry uuid;
  reversal uuid;
  total bigint;
  count_lines integer;
  posted integer := 0;
  reversed integer := 0;
  closed integer := 0;
begin
  if coalesce(auth.role(), '') <> 'service_role' and not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can post a draft journal';
  end if;
  -- Draft close acceptance takes this row lock too, so a period cannot be accepted mid-run.
  perform 1 from public.organizations where id = p_org_id for no key update;
  -- The template row lock serializes a manual run, a scheduled run, and an edit.
  select * into t from public.recurring_journals where org_id = p_org_id and id = p_recurring_id for update;
  if not found then
    raise exception 'Recurring journal not found';
  end if;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  select max(through_date) into accepted from public.draft_close_acceptance_requests
    where org_id = p_org_id and status = 'confirmed';
  step := case t.frequency when 'monthly' then interval '1 month' when 'quarterly' then interval '3 months' else interval '1 year' end;
  loop
    d := (t.start_date + n * step)::date;
    exit when (t.end_date is not null and d > t.end_date) or n >= 1200;
    date_status := private.recurring_journal_date_status(current_lock, accepted, d);
    exit when date_status = 'waiting';
    n := n + 1;
    select entry_id into entry from public.recurring_journal_postings
      where recurring_id = t.id and period_date = d and kind = 'entry';
    if entry is null then
      continue when not t.active;
      if date_status = 'closed' then
        closed := closed + 1;
        continue;
      end if;
      -- The template as it is now. Entries already posted keep the lines they were posted with.
      total := private.recurring_journal_total(p_org_id, t.lines);
      count_lines := jsonb_array_length(t.lines);
      entry := private.insert_recurring_entry(p_org_id, t.id, d, 'entry', d, t.memo, total, count_lines);
      insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
        select p_org_id, entry, e.ordinality::integer, e.value->>'accountCode', (e.value->>'debitSatang')::bigint, (e.value->>'creditSatang')::bigint
        from jsonb_array_elements(t.lines) with ordinality e;
      posted := posted + 1;
    end if;
    continue when not t.auto_reverse;
    continue when exists (
      select 1 from public.recurring_journal_postings where recurring_id = t.id and period_date = d and kind = 'reversal'
    );
    r := (date_trunc('month', d) + interval '1 month')::date;
    date_status := private.recurring_journal_date_status(current_lock, accepted, r);
    continue when date_status = 'waiting';
    if date_status = 'closed' then
      closed := closed + 1;
      continue;
    end if;
    select coalesce(sum(debit_satang), 0), count(*)::integer into total, count_lines
      from public.journal_lines where org_id = p_org_id and entry_id = entry;
    reversal := private.insert_recurring_entry(p_org_id, t.id, d, 'reversal', r, 'กลับรายการ / Reversal: ' || t.memo, total, count_lines);
    -- The posted lines with debit and credit swapped, so the pair nets to zero on every account
    -- even when the template was edited after the entry posted.
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      select org_id, reversal, line_no, account_code, credit_satang, debit_satang
      from public.journal_lines where org_id = p_org_id and entry_id = entry;
    reversed := reversed + 1;
  end loop;
  return jsonb_build_object('posted', posted, 'reversed', reversed, 'skippedClosed', closed);
end;
$$;

revoke all on function public.post_recurring_journal(uuid, uuid) from public, anon;
grant execute on function public.post_recurring_journal(uuid, uuid) to authenticated, service_role;

-- Editing changes later entries only. Frequency, start date and auto-reverse fix which periods
-- exist, so they stay; stop the template and create a new one to change them.
create function public.update_recurring_journal(
  p_org_id uuid,
  p_recurring_id uuid,
  p_memo text,
  p_end_date date,
  p_lines jsonb
)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  new_memo text := btrim(p_memo);
  t public.recurring_journals;
  last_posted date;
  total bigint;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can manage recurring journals';
  end if;
  select * into t from public.recurring_journals where org_id = p_org_id and id = p_recurring_id and active for update;
  if not found then
    raise exception 'Recurring journal not found';
  end if;
  if new_memo is null or length(new_memo) < 1 or length(new_memo) > 170 then
    raise exception 'Enter a memo of at most 170 characters.';
  end if;
  if p_end_date is not null and (not isfinite(p_end_date) or p_end_date < t.start_date) then
    raise exception 'The end date cannot be before the start date.';
  end if;
  -- An end date before a posted entry would also cancel the reversal that entry is still owed.
  select max(period_date) into last_posted from public.recurring_journal_postings
    where org_id = p_org_id and recurring_id = t.id and kind = 'entry';
  if p_end_date is not null and last_posted is not null and p_end_date < last_posted then
    raise exception 'The end date cannot be before an entry that is already posted.';
  end if;
  total := private.recurring_journal_total(p_org_id, p_lines);
  update public.recurring_journals set memo = new_memo, end_date = p_end_date, lines = p_lines
    where org_id = p_org_id and id = t.id;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (
      p_org_id, auth.uid(), 'journal', t.id, 'recurring_journal_updated',
      'Updated a recurring draft journal to ' || total::text || ' satang. Entries already posted are unchanged.',
      jsonb_build_object('endDate', p_end_date::text, 'previousEndDate', t.end_date::text, 'debitSatang', total, 'lineCount', jsonb_array_length(p_lines))
    );
end;
$$;

revoke all on function public.update_recurring_journal(uuid, uuid, text, date, jsonb) from public, anon, service_role;
grant execute on function public.update_recurring_journal(uuid, uuid, text, date, jsonb) to authenticated;

-- The scheduler lists template identities only; it reads everything else through the command.
grant select (id, org_id) on public.recurring_journals to service_role;
