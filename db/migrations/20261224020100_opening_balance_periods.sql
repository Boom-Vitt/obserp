-- Opening balances (ยอดยกมา) already have one entry point: the data migration toolkit imports a batch
-- of entity 'opening_balance' as balanced journals dated on the batch's as_of date (split into several
-- journals past 20 lines), rolls it back with reversing journals, and the cutover sign-off locks it.
-- This adds the period rules to that batch instead of a second opening-balance command:
--   * one imported opening-balance set per workspace and date;
--   * no import or rollback while an accounting period ending on or after that date is closed.
-- Balance is already enforced by the journal itself.

create function private.guard_opening_balance_batch()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
declare as_of date;
begin
  if new.entity <> 'opening_balance' or new.state is not distinct from old.state or new.state not in ('imported', 'reverted') then
    return new;
  end if;
  begin
    as_of := (new.profile->'options'->>'as_of')::date;
  exception when others then
    as_of := null;
  end;
  if as_of is null or not isfinite(as_of) then
    raise exception 'Choose the opening balance date';
  end if;
  -- ponytail: compares the stored date text, which the import screen always writes as YYYY-MM-DD.
  if new.state = 'imported' and exists (
    select 1 from public.migration_batches b
    where b.org_id = new.org_id and b.entity = 'opening_balance' and b.state = 'imported' and b.id <> new.id
      and b.profile->'options'->>'as_of' = new.profile->'options'->>'as_of'
  ) then
    raise exception 'ยอดยกมาของวันที่นี้นำเข้าแล้ว ย้อนชุดเดิมก่อน / Opening balances for this date are already imported. Roll that batch back first.';
  end if;
  if exists (
    select 1 from public.accounting_periods p
    where p.org_id = new.org_id and p.status in ('closed', 'final_locked') and private.accounting_period_end(p.period_start) >= as_of
  ) then
    raise exception 'มีงวดบัญชีที่ปิดแล้วตั้งแต่วันที่ยอดยกมา เปิดงวดก่อน / An accounting period on or after the opening balance date is closed. Reopen it first.';
  end if;
  return new;
end;
$$;

revoke all on function private.guard_opening_balance_batch() from public, anon, authenticated, service_role;

create trigger guard_opening_balance_batch before update of state on public.migration_batches
  for each row execute function private.guard_opening_balance_batch();
