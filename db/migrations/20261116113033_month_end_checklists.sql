create table public.month_end_templates (
  org_id uuid not null references public.organizations(id) on delete cascade,
  task_key text not null check (task_key in ('reconciliation', 'depreciation', 'accruals', 'vat', 'payroll')),
  title_th text not null check (char_length(title_th) between 1 and 200 and title_th = btrim(title_th)),
  title_en text not null check (char_length(title_en) between 1 and 200 and title_en = btrim(title_en)),
  primary key (org_id, task_key)
);

create table public.month_end_tasks (
  org_id uuid not null references public.organizations(id) on delete cascade,
  period date not null check (isfinite(period) and extract(day from period) = 1 and period >= date '1900-01-01' and period < date '9999-01-01'),
  task_key text not null check (task_key in ('reconciliation', 'depreciation', 'accruals', 'vat', 'payroll')),
  title_th text not null,
  title_en text not null,
  owner_id uuid references auth.users(id),
  completed_at timestamptz,
  completed_by uuid references auth.users(id),
  primary key (org_id, period, task_key),
  check ((completed_at is null) = (completed_by is null)),
  check (completed_at is null or owner_id is not null)
);
create index month_end_tasks_owner on public.month_end_tasks(owner_id);
create index month_end_tasks_completed_by on public.month_end_tasks(completed_by);

alter table public.month_end_templates enable row level security;
alter table public.month_end_templates force row level security;
alter table public.month_end_tasks enable row level security;
alter table public.month_end_tasks force row level security;
revoke all on public.month_end_templates, public.month_end_tasks from public, anon, authenticated, service_role;
grant select on public.month_end_templates, public.month_end_tasks to authenticated;
create policy finance_read on public.month_end_templates for select to authenticated using (private.is_org_finance(org_id));
create policy finance_read on public.month_end_tasks for select to authenticated using (private.is_org_finance(org_id));

create function private.month_end_period(p_month text) returns date
language plpgsql immutable set search_path = '' as $$
begin
  if p_month is null or p_month !~ '^[0-9]{4}-(0[1-9]|1[0-2])$'
     or substring(p_month, 1, 4)::int not between 1900 and 9998 then
    raise exception 'Enter a month as YYYY-MM.';
  end if;
  return (p_month || '-01')::date;
end;
$$;

create function private.month_end_defaults()
returns table(task_key text, title_th text, title_en text)
language sql immutable set search_path = '' as $$
  values ('reconciliation', 'กระทบยอดบัญชี', 'Reconciliations'),
    ('depreciation', 'ค่าเสื่อมราคา', 'Depreciation'),
    ('accruals', 'รายการค้างรับค้างจ่าย', 'Accruals'),
    ('vat', 'ภาษีมูลค่าเพิ่ม', 'VAT'),
    ('payroll', 'เงินเดือน', 'Payroll');
$$;

create function public.month_end_checklist(p_org_id uuid, p_month text) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare period_start date; result jsonb;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only finance staff may review month-end tasks.'; end if;
  period_start := private.month_end_period(p_month);
  select jsonb_build_object(
    'month', p_month,
    'periodEnd', (period_start + interval '1 month - 1 day')::date,
    'lockDate', (select lock_date from public.org_settings where org_id = p_org_id),
    'template', (select jsonb_agg(jsonb_build_object('key', d.task_key, 'titleTh', coalesce(t.title_th, d.title_th), 'titleEn', coalesce(t.title_en, d.title_en)) order by d.task_key)
      from private.month_end_defaults() d left join public.month_end_templates t on t.org_id = p_org_id and t.task_key = d.task_key),
    'tasks', coalesce((select jsonb_agg(jsonb_build_object('key', t.task_key, 'titleTh', t.title_th, 'titleEn', t.title_en, 'ownerId', t.owner_id, 'completedAt', t.completed_at, 'completedBy', t.completed_by) order by t.task_key)
      from public.month_end_tasks t where t.org_id = p_org_id and t.period = period_start), '[]'::jsonb),
    'owners', coalesce((select jsonb_agg(jsonb_build_object('id', m.user_id, 'name', coalesce(nullif(p.full_name, ''), 'Finance user ' || left(m.user_id::text, 8))) order by m.user_id)
      from public.memberships m left join public.profiles p on p.id = m.user_id where m.org_id = p_org_id and m.role in ('owner', 'admin', 'accountant')), '[]'::jsonb)
  ) into result;
  return result;
end;
$$;

create function public.save_month_end_template(p_org_id uuid, p_key text, p_title_th text, p_title_en text) returns void
language plpgsql security definer set search_path = '' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may edit month-end templates.'; end if;
  if p_key is null or not exists (select 1 from private.month_end_defaults() where task_key = p_key)
     or p_title_th is null or char_length(btrim(p_title_th)) not between 1 and 200
     or p_title_en is null or char_length(btrim(p_title_en)) not between 1 and 200 then
    raise exception 'Enter a valid task and Thai and English titles of 1 to 200 characters.';
  end if;
  perform 1 from public.organizations where id = p_org_id for update;
  insert into public.month_end_templates(org_id, task_key, title_th, title_en)
    values (p_org_id, p_key, btrim(p_title_th), btrim(p_title_en))
    on conflict (org_id, task_key) do update set title_th = excluded.title_th, title_en = excluded.title_en;
end;
$$;

create function public.start_month_end_checklist(p_org_id uuid, p_month text) returns void
language plpgsql security definer set search_path = '' as $$
declare period_start date; lock_date date;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only finance staff may manage month-end tasks.'; end if;
  period_start := private.month_end_period(p_month);
  perform 1 from public.organizations where id = p_org_id for update;
  select s.lock_date into lock_date from public.org_settings s where org_id = p_org_id;
  if lock_date >= (period_start + interval '1 month - 1 day')::date then raise exception 'Reopen the period before changing its checklist.'; end if;
  insert into public.month_end_tasks(org_id, period, task_key, title_th, title_en)
    select p_org_id, period_start, d.task_key, coalesce(t.title_th, d.title_th), coalesce(t.title_en, d.title_en)
    from private.month_end_defaults() d left join public.month_end_templates t on t.org_id = p_org_id and t.task_key = d.task_key
    on conflict (org_id, period, task_key) do nothing;
end;
$$;

create function public.update_month_end_task(p_org_id uuid, p_month text, p_key text, p_owner_id uuid, p_completed boolean) returns void
language plpgsql security definer set search_path = '' as $$
declare period_start date; lock_date date;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only finance staff may manage month-end tasks.'; end if;
  period_start := private.month_end_period(p_month);
  perform 1 from public.organizations where id = p_org_id for update;
  select s.lock_date into lock_date from public.org_settings s where org_id = p_org_id;
  if lock_date >= (period_start + interval '1 month - 1 day')::date then raise exception 'Reopen the period before changing its checklist.'; end if;
  if p_completed is null then raise exception 'Choose a completion status.'; end if;
  if (p_completed and p_owner_id is null) or (p_owner_id is not null and not exists (
    select 1 from public.memberships where org_id = p_org_id and user_id = p_owner_id and role in ('owner', 'admin', 'accountant')
  )) then raise exception 'Choose a finance task owner in this workspace.'; end if;
  update public.month_end_tasks set owner_id = p_owner_id,
    completed_at = case when p_completed then coalesce(completed_at, now()) else null end,
    completed_by = case when p_completed then coalesce(completed_by, auth.uid()) else null end
    where org_id = p_org_id and period = period_start and task_key = p_key;
  if not found then raise exception 'Start the checklist before updating its tasks.'; end if;
end;
$$;

create function private.guard_month_end_lock() returns trigger
language plpgsql security definer set search_path = '' as $$
declare previous_lock date;
begin
  perform 1 from public.organizations where id = new.org_id for update;
  if tg_op = 'UPDATE' then
    if new.org_id is distinct from old.org_id then raise exception 'Finance settings cannot move between workspaces.'; end if;
    previous_lock := old.lock_date;
  else select lock_date into previous_lock from public.org_settings where org_id = new.org_id;
  end if;
  if new.lock_date is null or (previous_lock is not null and new.lock_date <= previous_lock) then return new; end if;
  if exists (
    select 1 from public.month_end_tasks t
    where t.org_id = new.org_id
      and (t.period + interval '1 month - 1 day')::date <= new.lock_date
      and (previous_lock is null or (t.period + interval '1 month - 1 day')::date > previous_lock)
      and (t.completed_at is null or t.owner_id is null or not exists (
        select 1 from public.memberships m where m.org_id = t.org_id and m.user_id = t.owner_id and m.role in ('owner', 'admin', 'accountant')
      ))
  ) then raise exception 'Complete all started month-end checklists before advancing the lock.'; end if;
  return new;
end;
$$;
create trigger guard_month_end_lock before insert or update of lock_date, org_id on public.org_settings
  for each row execute function private.guard_month_end_lock();

create or replace function public.close_completed_month(p_org_id uuid, p_month text) returns date
language plpgsql security definer set search_path = '' as $$
declare period_start date; period_end date; current_lock date; actor text;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only staff may change the finance lock date'; end if;
  period_start := private.month_end_period(p_month);
  period_end := (period_start + interval '1 month - 1 day')::date;
  if period_end >= (now() at time zone 'Asia/Bangkok')::date then raise exception 'Close a completed month. The current month stays open.'; end if;
  perform 1 from public.organizations where id = p_org_id for update;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id for update;
  if current_lock >= period_end then raise exception 'That month is already closed.'; end if;
  if (select count(*) from public.month_end_tasks where org_id = p_org_id and period = period_start) <> 5 then
    raise exception 'Start and complete the month-end checklist before closing.';
  end if;
  insert into public.org_settings(org_id, lock_date) values (p_org_id, period_end)
    on conflict (org_id) do update set lock_date = excluded.lock_date;
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (p_org_id, auth.uid(), actor, 'organization', p_org_id, 'period_closed', 'Closed operational month ' || p_month,
      jsonb_build_object('month', p_month, 'lockDate', period_end, 'previousLockDate', current_lock, 'kind', 'operational_close', 'checklistTasks', 5));
  return period_end;
end;
$$;

revoke all on function private.month_end_period(text), private.month_end_defaults(), private.guard_month_end_lock() from public, anon, authenticated, service_role;
revoke all on function public.month_end_checklist(uuid, text), public.save_month_end_template(uuid, text, text, text), public.start_month_end_checklist(uuid, text), public.update_month_end_task(uuid, text, text, uuid, boolean) from public, anon, service_role;
grant execute on function public.month_end_checklist(uuid, text), public.save_month_end_template(uuid, text, text, text), public.start_month_end_checklist(uuid, text), public.update_month_end_task(uuid, text, text, uuid, boolean) to authenticated;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.table_name, c.column_name,
  case when c.column_name in ('owner_id', 'completed_by', 'title_th', 'title_en') then 'personal' else 'internal' end,
  'unverified', true
from information_schema.columns c
where c.table_schema = 'public' and c.table_name in ('month_end_templates', 'month_end_tasks')
on conflict do nothing;
