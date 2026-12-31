-- Month-end checklist templates: custom categories, removal and ordering.
-- Saved monthly snapshots keep their own tasks, titles and order.

alter table public.month_end_templates
  drop constraint month_end_templates_task_key_check,
  add constraint month_end_templates_task_key_check
    check (task_key ~ '^(reconciliation|depreciation|accruals|vat|payroll|custom_[0-9a-f]{32})$'),
  add column sort_order int not null default 0 check (sort_order between 0 and 1000),
  add column removed boolean not null default false;

alter table public.month_end_tasks
  drop constraint month_end_tasks_task_key_check,
  add constraint month_end_tasks_task_key_check
    check (task_key ~ '^(reconciliation|depreciation|accruals|vat|payroll|custom_[0-9a-f]{32})$'),
  add column sort_order int not null default 0 check (sort_order between 0 and 1000);

drop function private.month_end_defaults();
create function private.month_end_defaults()
returns table(task_key text, title_th text, title_en text, sort_order int)
language sql immutable set search_path = '' as $$
  values ('reconciliation', 'กระทบยอดบัญชี', 'Reconciliations', 1),
    ('depreciation', 'ค่าเสื่อมราคา', 'Depreciation', 2),
    ('accruals', 'รายการค้างรับค้างจ่าย', 'Accruals', 3),
    ('vat', 'ภาษีมูลค่าเพิ่ม', 'VAT', 4),
    ('payroll', 'เงินเดือน', 'Payroll', 5);
$$;

update public.month_end_templates t set sort_order = d.sort_order from private.month_end_defaults() d where d.task_key = t.task_key;
update public.month_end_tasks t set sort_order = d.sort_order from private.month_end_defaults() d where d.task_key = t.task_key;

-- The effective template: built-in categories with workspace overrides, plus custom ones, minus removed ones.
create function private.month_end_template(p_org_id uuid)
returns table(task_key text, title_th text, title_en text, sort_order int)
language sql stable set search_path = '' as $$
  select coalesce(t.task_key, d.task_key), coalesce(t.title_th, d.title_th), coalesce(t.title_en, d.title_en), coalesce(t.sort_order, d.sort_order)
  from private.month_end_defaults() d
  full join (select * from public.month_end_templates where org_id = p_org_id) t on t.task_key = d.task_key
  where not coalesce(t.removed, false);
$$;

create or replace function public.month_end_checklist(p_org_id uuid, p_month text) returns jsonb
language plpgsql stable security definer set search_path = '' as $$
declare period_start date; result jsonb;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only finance staff may review month-end tasks.'; end if;
  period_start := private.month_end_period(p_month);
  select jsonb_build_object(
    'month', p_month,
    'periodEnd', (period_start + interval '1 month - 1 day')::date,
    'lockDate', (select lock_date from public.org_settings where org_id = p_org_id),
    'template', coalesce((select jsonb_agg(jsonb_build_object('key', e.task_key, 'titleTh', e.title_th, 'titleEn', e.title_en) order by e.sort_order, e.task_key)
      from private.month_end_template(p_org_id) e), '[]'::jsonb),
    'tasks', coalesce((select jsonb_agg(jsonb_build_object('key', t.task_key, 'titleTh', t.title_th, 'titleEn', t.title_en, 'ownerId', t.owner_id, 'completedAt', t.completed_at, 'completedBy', t.completed_by) order by t.sort_order, t.task_key)
      from public.month_end_tasks t where t.org_id = p_org_id and t.period = period_start), '[]'::jsonb),
    'owners', coalesce((select jsonb_agg(jsonb_build_object('id', m.user_id, 'name', coalesce(nullif(p.full_name, ''), 'Finance user ' || left(m.user_id::text, 8))) order by m.user_id)
      from public.memberships m left join public.profiles p on p.id = m.user_id where m.org_id = p_org_id and m.role in ('owner', 'admin', 'accountant')), '[]'::jsonb)
  ) into result;
  return result;
end;
$$;

create or replace function public.save_month_end_template(p_org_id uuid, p_key text, p_title_th text, p_title_en text) returns void
language plpgsql security definer set search_path = '' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may edit month-end templates.'; end if;
  if p_key is null
     or p_title_th is null or char_length(btrim(p_title_th)) not between 1 and 200
     or p_title_en is null or char_length(btrim(p_title_en)) not between 1 and 200 then
    raise exception 'Enter a valid task and Thai and English titles of 1 to 200 characters.';
  end if;
  perform 1 from public.organizations where id = p_org_id for update;
  insert into public.month_end_templates(org_id, task_key, title_th, title_en, sort_order)
    select p_org_id, e.task_key, btrim(p_title_th), btrim(p_title_en), e.sort_order
    from private.month_end_template(p_org_id) e where e.task_key = p_key
    on conflict (org_id, task_key) do update set title_th = excluded.title_th, title_en = excluded.title_en;
  if not found then raise exception 'Enter a valid task and Thai and English titles of 1 to 200 characters.'; end if;
end;
$$;

create function public.add_month_end_category(p_org_id uuid, p_title_th text, p_title_en text) returns text
language plpgsql security definer set search_path = '' as $$
declare new_key text := 'custom_' || replace(gen_random_uuid()::text, '-', ''); category_count int; last_order int;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may edit month-end templates.'; end if;
  if p_title_th is null or char_length(btrim(p_title_th)) not between 1 and 200
     or p_title_en is null or char_length(btrim(p_title_en)) not between 1 and 200 then
    raise exception 'Enter Thai and English titles of 1 to 200 characters.';
  end if;
  perform 1 from public.organizations where id = p_org_id for update;
  select count(*), coalesce(max(e.sort_order), 0) into category_count, last_order from private.month_end_template(p_org_id) e;
  if category_count >= 30 then raise exception 'A checklist template may have at most 30 categories.'; end if;
  insert into public.month_end_templates(org_id, task_key, title_th, title_en, sort_order)
    values (p_org_id, new_key, btrim(p_title_th), btrim(p_title_en), last_order + 1);
  return new_key;
end;
$$;

create function public.remove_month_end_category(p_org_id uuid, p_key text) returns void
language plpgsql security definer set search_path = '' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may edit month-end templates.'; end if;
  perform 1 from public.organizations where id = p_org_id for update;
  if p_key is null or not exists (select 1 from private.month_end_template(p_org_id) e where e.task_key = p_key) then
    raise exception 'The category list changed. Reload before editing.';
  end if;
  if (select count(*) from private.month_end_template(p_org_id)) <= 1 then raise exception 'Keep at least one checklist category.'; end if;
  if p_key like 'custom\_%' then
    delete from public.month_end_templates where org_id = p_org_id and task_key = p_key;
  else
    insert into public.month_end_templates(org_id, task_key, title_th, title_en, sort_order, removed)
      select p_org_id, d.task_key, d.title_th, d.title_en, d.sort_order, true from private.month_end_defaults() d where d.task_key = p_key
      on conflict (org_id, task_key) do update set removed = true;
  end if;
end;
$$;

create function public.reorder_month_end_categories(p_org_id uuid, p_keys text[]) returns void
language plpgsql security definer set search_path = '' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may edit month-end templates.'; end if;
  perform 1 from public.organizations where id = p_org_id for update;
  if p_keys is null
     or (select count(distinct k) from unnest(p_keys) k) is distinct from cardinality(p_keys)
     or cardinality(p_keys) <> (select count(*) from private.month_end_template(p_org_id))
     or exists (select 1 from private.month_end_template(p_org_id) e where e.task_key <> all(p_keys)) then
    raise exception 'The category list changed. Reload before editing.';
  end if;
  insert into public.month_end_templates(org_id, task_key, title_th, title_en, sort_order)
    select p_org_id, e.task_key, e.title_th, e.title_en, o.ord::int
    from private.month_end_template(p_org_id) e join unnest(p_keys) with ordinality o(k, ord) on o.k = e.task_key
    on conflict (org_id, task_key) do update set sort_order = excluded.sort_order;
end;
$$;

-- A started month keeps its snapshot: starting again never pulls in later template changes.
create or replace function public.start_month_end_checklist(p_org_id uuid, p_month text) returns void
language plpgsql security definer set search_path = '' as $$
declare period_start date; lock_date date;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Only finance staff may manage month-end tasks.'; end if;
  period_start := private.month_end_period(p_month);
  perform 1 from public.organizations where id = p_org_id for update;
  select s.lock_date into lock_date from public.org_settings s where org_id = p_org_id;
  if lock_date >= (period_start + interval '1 month - 1 day')::date then raise exception 'Reopen the period before changing its checklist.'; end if;
  insert into public.month_end_tasks(org_id, period, task_key, title_th, title_en, sort_order)
    select p_org_id, period_start, e.task_key, e.title_th, e.title_en, e.sort_order
    from private.month_end_template(p_org_id) e
    where not exists (select 1 from public.month_end_tasks t where t.org_id = p_org_id and t.period = period_start)
    on conflict (org_id, period, task_key) do nothing;
end;
$$;

-- Close needs a started snapshot; the lock guard refuses it while any saved task is incomplete.
create or replace function public.close_completed_month(p_org_id uuid, p_month text) returns date
language plpgsql security definer set search_path = '' as $$
declare period_start date; period_end date; current_lock date; actor text; task_count int;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only staff may change the finance lock date'; end if;
  period_start := private.month_end_period(p_month);
  period_end := (period_start + interval '1 month - 1 day')::date;
  if period_end >= (now() at time zone 'Asia/Bangkok')::date then raise exception 'Close a completed month. The current month stays open.'; end if;
  perform 1 from public.organizations where id = p_org_id for update;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id for update;
  if current_lock >= period_end then raise exception 'That month is already closed.'; end if;
  select count(*) into task_count from public.month_end_tasks where org_id = p_org_id and period = period_start;
  if task_count = 0 then raise exception 'Start and complete the month-end checklist before closing.'; end if;
  insert into public.org_settings(org_id, lock_date) values (p_org_id, period_end)
    on conflict (org_id) do update set lock_date = excluded.lock_date;
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (p_org_id, auth.uid(), actor, 'organization', p_org_id, 'period_closed', 'Closed operational month ' || p_month,
      jsonb_build_object('month', p_month, 'lockDate', period_end, 'previousLockDate', current_lock, 'kind', 'operational_close', 'checklistTasks', task_count));
  return period_end;
end;
$$;

revoke all on function private.month_end_defaults(), private.month_end_template(uuid) from public, anon, authenticated, service_role;
revoke all on function public.add_month_end_category(uuid, text, text), public.remove_month_end_category(uuid, text), public.reorder_month_end_categories(uuid, text[]) from public, anon, service_role;
grant execute on function public.add_month_end_category(uuid, text, text), public.remove_month_end_category(uuid, text), public.reorder_month_end_categories(uuid, text[]) to authenticated;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.table_name, c.column_name, 'internal', 'unverified', true
from information_schema.columns c
where c.table_schema = 'public' and c.table_name in ('month_end_templates', 'month_end_tasks') and c.column_name in ('sort_order', 'removed')
on conflict do nothing;
