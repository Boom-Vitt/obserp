-- Automatic reversal of one draft journal (an accrual or a prepayment) on a chosen date.
-- The reversal posts once, with debit and credit swapped, under the same date rule as recurring
-- journals (private.recurring_journal_date_status): it waits until the finance lock covers the date,
-- and a date on or before an accepted draft close or inside a final-locked month is skipped for good.
-- The recurring-journals scheduler runs it. Not signed statutory books and not a filing.

create table public.journal_reversals (
  org_id uuid not null,
  entry_id uuid not null,
  reverse_on date not null check (isfinite(reverse_on)),
  status text not null default 'scheduled' check (status in ('scheduled', 'posted', 'skipped_closed', 'cancelled')),
  reversal_entry_id uuid,
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  done_at timestamptz,
  primary key (org_id, entry_id),
  foreign key (org_id, entry_id) references public.journal_entries(org_id, id) on delete cascade,
  foreign key (org_id, reversal_entry_id) references public.journal_entries(org_id, id) on delete cascade,
  unique (org_id, reversal_entry_id),
  check ((status = 'posted') = (reversal_entry_id is not null))
);
create index journal_reversals_scheduled on public.journal_reversals(org_id, reverse_on) where status = 'scheduled';
create index journal_reversals_created_by on public.journal_reversals(created_by);

alter table public.journal_reversals enable row level security;
alter table public.journal_reversals force row level security;
revoke all on public.journal_reversals from public, anon, authenticated, service_role;
grant select on public.journal_reversals to authenticated;
-- The scheduler lists which workspaces have scheduled reversals; it posts through the command.
grant select (org_id, status) on public.journal_reversals to service_role;
create policy finance_read on public.journal_reversals for select to authenticated using (private.is_org_finance(org_id));
insert into private.guardrail_table_rules(schema_name, table_name, access_kind, read_modules, write_modules, reason) values
  ('public', 'journal_reversals', 'module', array['finance'], array['finance'], 'Scheduled automatic journal reversals');
create policy guardrail_session on public.journal_reversals as restrictive for all to authenticated
  using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
create policy workspace_sso_session on public.journal_reversals as restrictive for all to authenticated
  using(org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]))
  with check(org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]));
create policy guardrail_module_read on public.journal_reversals as restrictive for select to authenticated
  using(org_id = any((select private.module_org_ids('{finance}'::text[]))::uuid[]));
create policy guardrail_module_insert on public.journal_reversals as restrictive for insert to authenticated
  with check(org_id = any((select private.module_org_ids('{finance}'::text[]))::uuid[]));
create policy guardrail_module_update on public.journal_reversals as restrictive for update to authenticated
  using(org_id = any((select private.module_org_ids('{finance}'::text[]))::uuid[]))
  with check(org_id = any((select private.module_org_ids('{finance}'::text[]))::uuid[]));
create policy guardrail_module_delete on public.journal_reversals as restrictive for delete to authenticated
  using(org_id = any((select private.module_org_ids('{finance}'::text[]))::uuid[]));
create policy module_view on public.journal_reversals as restrictive for select to authenticated
  using(org_id = any((select private.module_action_org_ids('finance', 'access'))::uuid[]));
create trigger guard_module_action before insert or update or delete on public.journal_reversals
  for each row execute function private.guard_module_action();

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.table_name, c.column_name, case when c.column_name = 'created_by' then 'personal' else 'internal' end, 'unverified', true
from information_schema.columns c
where c.table_schema = 'public' and c.table_name = 'journal_reversals'
on conflict do nothing;

create function public.schedule_journal_reversal(p_org_id uuid, p_entry_id uuid, p_reverse_on date)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare e public.journal_entries;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'เฉพาะเจ้าของ ผู้ดูแล และนักบัญชี / Only owners, admins, and accountants can schedule a reversal.';
  end if;
  select * into e from public.journal_entries where org_id = p_org_id and id = p_entry_id;
  if not found then
    raise exception 'ไม่พบบันทึกรายวัน / Journal not found.';
  end if;
  if p_reverse_on is null or not isfinite(p_reverse_on) or p_reverse_on <= e.entry_date then
    raise exception 'วันกลับรายการต้องหลังวันที่บันทึก / The reversal date must be after the journal date.';
  end if;
  if e.closing_year_end is not null or e.closing_reversal_of is not null
     or exists (select 1 from public.recurring_journal_postings where org_id = p_org_id and entry_id = e.id)
     or exists (select 1 from public.journal_reversals where org_id = p_org_id and reversal_entry_id = e.id)
     or exists (select 1 from public.migration_batches where org_id = p_org_id and e.id = any(journal_ids)) then
    raise exception 'รายการนี้กลับรายการอัตโนมัติไม่ได้ / This journal cannot be reversed automatically.';
  end if;
  begin
    insert into public.journal_reversals(org_id, entry_id, reverse_on, created_by)
      values (p_org_id, e.id, p_reverse_on, auth.uid());
  exception when unique_violation then
    raise exception 'รายการนี้ตั้งวันกลับรายการแล้ว / This journal already has a reversal date.';
  end;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org_id, auth.uid(), 'journal', e.id, 'journal_reversal_scheduled',
      'Scheduled an automatic reversal on ' || p_reverse_on::text || '. Not signed statutory books and not a filing.',
      jsonb_build_object('entryId', e.id, 'entryDate', e.entry_date, 'reverseOn', p_reverse_on));
end;
$$;

create function public.cancel_journal_reversal(p_org_id uuid, p_entry_id uuid)
returns void
language plpgsql
security definer
set search_path = ''
as $$
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'เฉพาะเจ้าของ ผู้ดูแล และนักบัญชี / Only owners, admins, and accountants can schedule a reversal.';
  end if;
  update public.journal_reversals set status = 'cancelled', done_at = now()
    where org_id = p_org_id and entry_id = p_entry_id and status = 'scheduled';
  if not found then
    raise exception 'ไม่มีการกลับรายการที่รออยู่ / No scheduled reversal for this journal.';
  end if;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org_id, auth.uid(), 'journal', p_entry_id, 'journal_reversal_cancelled', 'Cancelled a scheduled reversal.',
      jsonb_build_object('entryId', p_entry_id));
end;
$$;

-- Same caller rule as post_recurring_journal: a finance user, or the server's scheduler.
create function public.post_due_journal_reversals(p_org_id uuid)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  current_lock date;
  accepted date;
  r record;
  e public.journal_entries;
  date_status text;
  reversal uuid;
  total bigint;
  count_lines integer;
  posted integer := 0;
  closed integer := 0;
  waiting integer := 0;
begin
  if coalesce(auth.role(), '') <> 'service_role' and not private.is_org_finance(p_org_id) then
    raise exception 'เฉพาะเจ้าของ ผู้ดูแล และนักบัญชี / Only owners, admins, and accountants can post a draft journal.';
  end if;
  -- Draft close acceptance takes this row lock too, so a period cannot be accepted mid-run.
  perform 1 from public.organizations where id = p_org_id for no key update;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  -- A final-locked month counts as closed, like a date covered by an accepted draft close.
  select greatest(
    (select max(through_date) from public.draft_close_acceptance_requests where org_id = p_org_id and status = 'confirmed'),
    (select max(private.accounting_period_end(period_start)) from public.accounting_periods where org_id = p_org_id and status = 'final_locked')
  ) into accepted;
  for r in
    select * from public.journal_reversals
    where org_id = p_org_id and status = 'scheduled'
    order by reverse_on, entry_id
    for update
  loop
    date_status := private.recurring_journal_date_status(current_lock, accepted, r.reverse_on);
    if date_status = 'waiting' then
      waiting := waiting + 1;
      continue;
    end if;
    if date_status = 'closed' then
      update public.journal_reversals set status = 'skipped_closed', done_at = now()
        where org_id = p_org_id and entry_id = r.entry_id;
      closed := closed + 1;
      continue;
    end if;
    select * into e from public.journal_entries where org_id = p_org_id and id = r.entry_id;
    insert into public.journal_entries(org_id, entry_date, memo, created_by)
      values (p_org_id, r.reverse_on, left('กลับรายการ / Reversal: ' || e.memo, 200), coalesce(auth.uid(), r.created_by))
      returning id into reversal;
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      select org_id, reversal, line_no, account_code, credit_satang, debit_satang
      from public.journal_lines where org_id = p_org_id and entry_id = r.entry_id;
    select coalesce(sum(debit_satang), 0), count(*)::integer into total, count_lines
      from public.journal_lines where org_id = p_org_id and entry_id = reversal;
    update public.journal_reversals set status = 'posted', reversal_entry_id = reversal, done_at = now()
      where org_id = p_org_id and entry_id = r.entry_id;
    insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
      values (p_org_id, auth.uid(), 'journal', reversal, 'journal_draft_posted',
        'Posted the automatic reversal of a draft journal on ' || r.reverse_on::text || ' for ' || total::text
          || ' satang. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
        jsonb_build_object('entryId', reversal::text, 'entryDate', r.reverse_on::text, 'debitSatang', total,
          'lineCount', count_lines, 'source', r.entry_id::text, 'kind', 'auto_reversal', 'filing', false));
    posted := posted + 1;
  end loop;
  return jsonb_build_object('posted', posted, 'skippedClosed', closed, 'waiting', waiting);
end;
$$;

revoke all on function public.schedule_journal_reversal(uuid, uuid, date), public.cancel_journal_reversal(uuid, uuid) from public, anon, service_role;
grant execute on function public.schedule_journal_reversal(uuid, uuid, date), public.cancel_journal_reversal(uuid, uuid) to authenticated;
revoke all on function public.post_due_journal_reversals(uuid) from public, anon;
grant execute on function public.post_due_journal_reversals(uuid) to authenticated, service_role;
