\set ON_ERROR_STOP on
begin;

create function pg_temp.month_end_id(n int) returns uuid language sql immutable as $$
  select ('33300000-0000-4000-8000-' || lpad(n::text, 12, '0'))::uuid;
$$;
create function pg_temp.assert_true(value boolean, message text) returns void language plpgsql as $$
begin
  if value is distinct from true then raise exception 'Assertion failed: %', message; end if;
end;
$$;
create function pg_temp.refuses(command text, expected text) returns void language plpgsql as $$
declare actual text;
begin
  begin execute command; exception when others then actual := sqlerrm; end;
  if actual is null or position(expected in actual) = 0 then
    raise exception 'Expected refusal %, received %', expected, coalesce(actual, 'success');
  end if;
end;
$$;

select pg_temp.assert_true(not exists (
  select 1 from information_schema.columns c
  left join public.privacy_classification r on r.table_name = c.table_name and r.column_name = c.column_name
  where c.table_schema = 'public' and c.table_name in ('month_end_templates', 'month_end_tasks') and r.table_name is null
), 'every checklist column has a data classification');
select pg_temp.assert_true((select bool_and(protection = 'unverified' and review_required) from public.privacy_classification
  where table_name in ('month_end_templates', 'month_end_tasks')), 'classification does not claim encryption or completed review');

insert into auth.users(id) select pg_temp.month_end_id(n) from generate_series(1, 5) n;
insert into auth.sessions(id, user_id, created_at, updated_at) select pg_temp.month_end_id(n+50), pg_temp.month_end_id(n), now(), now() from generate_series(1, 5) n;
insert into auth.mfa_factors(id, user_id, factor_type, status, created_at, updated_at) select pg_temp.month_end_id(n+70), pg_temp.month_end_id(n), 'totp', 'verified', now(), now() from generate_series(1, 5) n;
insert into public.organizations(id, name, slug) values
  (pg_temp.month_end_id(10), 'Synthetic month end', 'synthetic-month-end-333'),
  (pg_temp.month_end_id(11), 'Synthetic foreign workspace', 'synthetic-month-end-foreign-333');
insert into public.memberships(org_id, user_id, role) values
  (pg_temp.month_end_id(10), pg_temp.month_end_id(1), 'owner'),
  (pg_temp.month_end_id(10), pg_temp.month_end_id(2), 'admin'),
  (pg_temp.month_end_id(10), pg_temp.month_end_id(3), 'accountant'),
  (pg_temp.month_end_id(10), pg_temp.month_end_id(4), 'member'),
  (pg_temp.month_end_id(11), pg_temp.month_end_id(5), 'owner');
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.month_end_id(1), 'session_id', pg_temp.month_end_id(1+50))::text, true);
set local role authenticated;

select pg_temp.assert_true(not has_function_privilege('anon', 'public.month_end_checklist(uuid,text)', 'execute'), 'anonymous read is denied');
select pg_temp.assert_true(not has_function_privilege('service_role', 'public.update_month_end_task(uuid,text,text,uuid,boolean)', 'execute'), 'service-role task writes are denied');
select pg_temp.assert_true(jsonb_array_length(public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'template') = 5, 'five default template categories');
select pg_temp.assert_true(jsonb_array_length(public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'owners') = 3, 'only finance owners are offered');
select pg_temp.assert_true((select count(*) = 0 from public.month_end_tasks), 'reading does not start a checklist');
select pg_temp.refuses($$select public.start_month_end_checklist(pg_temp.month_end_id(10), '2020-13')$$, 'Enter a month');
select pg_temp.refuses($$select public.close_completed_month(pg_temp.month_end_id(10), '2019-12')$$, 'Start and complete');
select public.start_month_end_checklist(pg_temp.month_end_id(10), '2020-01');
select public.start_month_end_checklist(pg_temp.month_end_id(10), '2020-01');
select pg_temp.assert_true((select count(*) = 5 from public.month_end_tasks where org_id = pg_temp.month_end_id(10)), 'start retries preserve five tasks');
select public.save_month_end_template(pg_temp.month_end_id(10), 'reconciliation', 'ตรวจยอดใหม่', 'Revised reconciliation');
select public.start_month_end_checklist(pg_temp.month_end_id(10), '2020-02');
select pg_temp.assert_true((select title_en = 'Reconciliations' from public.month_end_tasks where org_id = pg_temp.month_end_id(10) and period = '2020-01-01' and task_key = 'reconciliation'), 'template edit preserves existing snapshot');
select pg_temp.assert_true((select title_en = 'Revised reconciliation' from public.month_end_tasks where org_id = pg_temp.month_end_id(10) and period = '2020-02-01' and task_key = 'reconciliation'), 'template edit reaches new snapshot');
select pg_temp.refuses($$select public.save_month_end_template(pg_temp.month_end_id(10), 'vat', ' ', 'VAT')$$, 'Enter a valid task');
select pg_temp.refuses($$select public.save_month_end_template(pg_temp.month_end_id(10), 'unknown', 'ภาษี', 'Tax')$$, 'Enter a valid task');
select pg_temp.refuses($$select public.update_month_end_task(pg_temp.month_end_id(10), '2020-01', 'vat', null, true)$$, 'Choose a finance task owner');
select pg_temp.refuses($$select public.update_month_end_task(pg_temp.month_end_id(10), '2020-01', 'vat', pg_temp.month_end_id(5), true)$$, 'Choose a finance task owner');
select pg_temp.refuses($$select public.update_month_end_task(pg_temp.month_end_id(10), '2020-01', 'vat', pg_temp.month_end_id(4), true)$$, 'Choose a finance task owner');
select pg_temp.refuses($$select public.close_completed_month(pg_temp.month_end_id(10), '2020-01')$$, 'Complete all started');
select pg_temp.refuses($$select public.propose_finance_lock(pg_temp.month_end_id(10), '2020-01-31', null)$$, 'Complete all started');
select pg_temp.refuses($$select public.update_finance_lock_date(pg_temp.month_end_id(10), '2020-02-29')$$, 'Complete all started');
select pg_temp.assert_true((select lock_date is null from public.org_settings where org_id = pg_temp.month_end_id(10)) or not exists(select 1 from public.org_settings where org_id = pg_temp.month_end_id(10)), 'failed close writes no lock');
select pg_temp.assert_true(not exists(select 1 from public.audit_log where org_id = pg_temp.month_end_id(10) and action = 'period_closed'), 'failed close writes no audit');
select pg_temp.refuses($$update public.month_end_tasks set completed_at = now() where org_id = pg_temp.month_end_id(10)$$, 'permission denied');

select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.month_end_id(4), 'session_id', pg_temp.month_end_id(4+50))::text, true);
select pg_temp.refuses($$select public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')$$, 'Only finance staff');
select pg_temp.refuses($$select public.start_month_end_checklist(pg_temp.month_end_id(10), '2020-03')$$, 'Only finance staff');
select pg_temp.refuses($$select public.update_month_end_task(pg_temp.month_end_id(10), '2020-01', 'vat', null, false)$$, 'Only finance staff');
select pg_temp.refuses($$select public.propose_finance_lock(pg_temp.month_end_id(10), null, 'Synthetic correction')$$, 'Only staff');
select pg_temp.assert_true((select count(*) = 0 from public.month_end_tasks), 'members cannot select saved tasks');

select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.month_end_id(5), 'session_id', pg_temp.month_end_id(5+50))::text, true);
select pg_temp.refuses($$select public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')$$, 'Only finance staff');
select pg_temp.refuses($$select public.save_month_end_template(pg_temp.month_end_id(10), 'vat', 'ภาษี', 'VAT')$$, 'Only owners and admins');
select pg_temp.refuses($$select public.close_completed_month(pg_temp.month_end_id(10), '2020-01')$$, 'Only staff');
select pg_temp.assert_true((select count(*) = 0 from public.month_end_tasks), 'foreign owner cannot select saved tasks');
select public.update_finance_lock_date(pg_temp.month_end_id(11), '2019-01-31');
select pg_temp.assert_true((select lock_date = date '2019-01-31' from public.org_settings where org_id = pg_temp.month_end_id(11)), 'legacy manual lock still works without a started checklist');

select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.month_end_id(3), 'session_id', pg_temp.month_end_id(3+50))::text, true);
select pg_temp.refuses($$select public.save_month_end_template(pg_temp.month_end_id(10), 'vat', 'ภาษี', 'VAT')$$, 'Only owners and admins');
select pg_temp.refuses($$select public.close_completed_month(pg_temp.month_end_id(10), '2020-01')$$, 'Only staff');
select public.update_month_end_task(pg_temp.month_end_id(10), '2020-02', task_key, pg_temp.month_end_id(3), true)
  from public.month_end_tasks where org_id = pg_temp.month_end_id(10) and period = '2020-02-01';
select pg_temp.assert_true((select bool_and(completed_by = pg_temp.month_end_id(3) and completed_at is not null) from public.month_end_tasks where org_id = pg_temp.month_end_id(10) and period = '2020-02-01'), 'accountant completion records actor and time');

select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.month_end_id(1), 'session_id', pg_temp.month_end_id(1+50))::text, true);
select pg_temp.refuses($$select public.close_completed_month(pg_temp.month_end_id(10), '2020-02')$$, 'Complete all started');
select public.update_month_end_task(pg_temp.month_end_id(10), '2020-01', task_key, pg_temp.month_end_id(1), true)
  from public.month_end_tasks where org_id = pg_temp.month_end_id(10) and period = '2020-01-01';
select pg_temp.assert_true(public.close_completed_month(pg_temp.month_end_id(10), '2020-02') = date '2020-02-29', 'complete checklist locks leap month');
select pg_temp.assert_true((select count(*) = 1 from public.audit_log where org_id = pg_temp.month_end_id(10) and action = 'period_closed' and actor_id = pg_temp.month_end_id(1) and meta->>'month' = '2020-02' and meta->>'checklistTasks' = '5'), 'successful lock has one attributable audit');
select pg_temp.refuses($$select public.update_month_end_task(pg_temp.month_end_id(10), '2020-01', 'vat', null, false)$$, 'Reopen the period');
select pg_temp.refuses($$select public.start_month_end_checklist(pg_temp.month_end_id(10), '2020-02')$$, 'Reopen the period');
select pg_temp.refuses($$select public.propose_finance_lock(pg_temp.month_end_id(10), null, '')$$, 'A reason is required');
select pg_temp.assert_true(public.propose_finance_lock(pg_temp.month_end_id(10), null, 'Synthetic bank adjustment')->>'pending' = 'true', 'reopen needs second staff');
select pg_temp.assert_true((select lock_date = date '2020-02-29' from public.org_settings where org_id = pg_temp.month_end_id(10)), 'pending reopen preserves lock');
select pg_temp.refuses($$select public.confirm_finance_lock_reopen(pg_temp.month_end_id(10), (public.list_finance_lock_reopen_requests(pg_temp.month_end_id(10))->0->>'id')::uuid)$$, 'Another owner or admin');
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.month_end_id(2), 'session_id', pg_temp.month_end_id(2+50))::text, true);
select public.confirm_finance_lock_reopen(pg_temp.month_end_id(10), (public.list_finance_lock_reopen_requests(pg_temp.month_end_id(10))->0->>'id')::uuid);
select pg_temp.assert_true((select lock_date is null from public.org_settings where org_id = pg_temp.month_end_id(10)), 'confirmed reopen clears lock');
select pg_temp.assert_true(exists(select 1 from public.audit_log where org_id = pg_temp.month_end_id(10) and action = 'finance_lock_reopened' and meta->>'reason' = 'Synthetic bank adjustment' and meta->>'requestedBy' = pg_temp.month_end_id(1)::text and meta->>'confirmedBy' = pg_temp.month_end_id(2)::text), 'reopen audit records reason and both staff');
select public.update_month_end_task(pg_temp.month_end_id(10), '2020-02', 'vat', pg_temp.month_end_id(3), false);
select pg_temp.refuses($$select public.close_completed_month(pg_temp.month_end_id(10), '2020-02')$$, 'Complete all started');
select public.update_month_end_task(pg_temp.month_end_id(10), '2020-02', 'vat', pg_temp.month_end_id(3), true);
select pg_temp.assert_true(public.close_completed_month(pg_temp.month_end_id(10), '2020-02') = date '2020-02-29', 'recompleted snapshot can close again');
select pg_temp.assert_true((select count(*) = 2 from public.audit_log where org_id = pg_temp.month_end_id(10) and action = 'period_closed'), 'reclose adds an audit');
reset role;
delete from public.memberships where org_id = pg_temp.month_end_id(10) and user_id = pg_temp.month_end_id(3);
insert into public.memberships(org_id, user_id, role) values (pg_temp.month_end_id(11), pg_temp.month_end_id(1), 'owner');
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.month_end_id(1), 'session_id', pg_temp.month_end_id(1+50))::text, true);
set local role authenticated;
select pg_temp.refuses($$update public.org_settings set org_id = pg_temp.month_end_id(11) where org_id = pg_temp.month_end_id(10)$$, 'cannot move between workspaces');
select public.propose_finance_lock(pg_temp.month_end_id(10), null, 'Synthetic owner eligibility review');
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.month_end_id(2), 'session_id', pg_temp.month_end_id(2+50))::text, true);
select public.confirm_finance_lock_reopen(pg_temp.month_end_id(10), (public.list_finance_lock_reopen_requests(pg_temp.month_end_id(10))->0->>'id')::uuid);
select pg_temp.refuses($$select public.close_completed_month(pg_temp.month_end_id(10), '2020-02')$$, 'Complete all started');
select pg_temp.assert_true((select lock_date is null from public.org_settings where org_id = pg_temp.month_end_id(10)), 'an ineligible completed-task owner prevents reclose');
-- Custom categories: add, reorder, rename and remove; started months keep their snapshot.
select pg_temp.assert_true(not has_function_privilege('anon', 'public.add_month_end_category(uuid,text,text)', 'execute')
  and not has_function_privilege('service_role', 'public.remove_month_end_category(uuid,text)', 'execute')
  and not has_function_privilege('anon', 'public.reorder_month_end_categories(uuid,text[])', 'execute'), 'template commands are for signed-in staff only');
select pg_temp.refuses($$select public.add_month_end_category(pg_temp.month_end_id(10), ' ', 'Stock count')$$, 'Enter Thai and English titles');
select pg_temp.assert_true(public.add_month_end_category(pg_temp.month_end_id(10), ' ตรวจนับสต็อก ', ' Stock count ') ~ '^custom_[0-9a-f]{32}$', 'custom category gets a generated key');
select pg_temp.assert_true(jsonb_array_length(public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'template') = 6 and public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'template'->5->>'titleEn' = 'Stock count' and public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'template'->5->>'titleTh' = 'ตรวจนับสต็อก', 'custom category is appended with trimmed titles');
select public.start_month_end_checklist(pg_temp.month_end_id(10), '2020-01');
select pg_temp.assert_true((select count(*) = 5 from public.month_end_tasks where org_id = pg_temp.month_end_id(10) and period = '2020-01-01'), 'a started month keeps its snapshot after template changes');
select public.reorder_month_end_categories(pg_temp.month_end_id(10), array[(select task_key from public.month_end_templates where org_id = pg_temp.month_end_id(10) and task_key like 'custom%'), 'reconciliation', 'depreciation', 'accruals', 'vat', 'payroll']);
select pg_temp.assert_true(public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'template'->0->>'titleEn' = 'Stock count' and public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'template'->1->>'key' = 'reconciliation' and public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'template'->1->>'titleEn' = 'Revised reconciliation', 'reorder moves the custom category first and keeps edited titles');
select pg_temp.refuses($$select public.reorder_month_end_categories(pg_temp.month_end_id(10), array['vat'])$$, 'category list changed');
select pg_temp.refuses($$select public.reorder_month_end_categories(pg_temp.month_end_id(10), array['vat', 'vat', 'payroll', 'accruals', 'depreciation', 'reconciliation'])$$, 'category list changed');
select pg_temp.refuses($$select public.reorder_month_end_categories(pg_temp.month_end_id(10), null)$$, 'category list changed');
select public.save_month_end_template(pg_temp.month_end_id(10), (select task_key from public.month_end_templates where org_id = pg_temp.month_end_id(10) and task_key like 'custom%'), 'นับสต็อก', 'Inventory count');
select public.start_month_end_checklist(pg_temp.month_end_id(10), '2020-03');
select pg_temp.assert_true((select count(*) = 6 from public.month_end_tasks where org_id = pg_temp.month_end_id(10) and period = '2020-03-01')
  and public.month_end_checklist(pg_temp.month_end_id(10), '2020-03')->'tasks'->0->>'titleEn' = 'Inventory count', 'new snapshot follows template order and includes the custom category');
select public.remove_month_end_category(pg_temp.month_end_id(10), 'payroll');
select pg_temp.assert_true(jsonb_array_length(public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'template') = 5 and not public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'template' @> '[{"key": "payroll"}]', 'a built-in category can be removed');
select pg_temp.refuses($$select public.remove_month_end_category(pg_temp.month_end_id(10), 'payroll')$$, 'category list changed');
select pg_temp.refuses($$select public.save_month_end_template(pg_temp.month_end_id(10), 'payroll', 'เงินเดือน', 'Payroll')$$, 'Enter a valid task');
select public.start_month_end_checklist(pg_temp.month_end_id(10), '2020-04');
select pg_temp.assert_true((select count(*) = 5 and not bool_or(task_key = 'payroll') from public.month_end_tasks where org_id = pg_temp.month_end_id(10) and period = '2020-04-01'), 'later snapshots omit the removed category');
select pg_temp.assert_true((select count(*) = 6 from public.month_end_tasks where org_id = pg_temp.month_end_id(10) and period = '2020-03-01'), 'removal leaves earlier snapshots intact');
select public.update_month_end_task(pg_temp.month_end_id(10), '2020-02', task_key, pg_temp.month_end_id(2), true) from public.month_end_tasks where org_id = pg_temp.month_end_id(10) and period = '2020-02-01';
select public.update_month_end_task(pg_temp.month_end_id(10), '2020-03', task_key, pg_temp.month_end_id(2), true) from public.month_end_tasks where org_id = pg_temp.month_end_id(10) and period = '2020-03-01' and task_key <> 'vat';
select pg_temp.refuses($$select public.close_completed_month(pg_temp.month_end_id(10), '2020-03')$$, 'Complete all started');
select public.update_month_end_task(pg_temp.month_end_id(10), '2020-03', 'vat', pg_temp.month_end_id(2), true);
select pg_temp.assert_true(public.close_completed_month(pg_temp.month_end_id(10), '2020-03') = date '2020-03-31', 'a six-task snapshot closes once every task is complete');
select pg_temp.assert_true(exists(select 1 from public.audit_log where org_id = pg_temp.month_end_id(10) and action = 'period_closed' and actor_id = pg_temp.month_end_id(2) and meta->>'month' = '2020-03' and meta->>'checklistTasks' = '6'), 'close audit records the saved task count');
select public.remove_month_end_category(pg_temp.month_end_id(10), (select task_key from public.month_end_templates where org_id = pg_temp.month_end_id(10) and task_key like 'custom%'));
select pg_temp.assert_true(not exists(select 1 from public.month_end_templates where org_id = pg_temp.month_end_id(10) and task_key like 'custom%') and jsonb_array_length(public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'template') = 4, 'removing a custom category deletes it from the template');

select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.month_end_id(4), 'session_id', pg_temp.month_end_id(4+50))::text, true);
select pg_temp.refuses($$select public.add_month_end_category(pg_temp.month_end_id(10), 'ตรวจ', 'Review')$$, 'Only owners and admins');
select pg_temp.refuses($$select public.remove_month_end_category(pg_temp.month_end_id(10), 'vat')$$, 'Only owners and admins');
select pg_temp.refuses($$select public.reorder_month_end_categories(pg_temp.month_end_id(10), array['vat'])$$, 'Only owners and admins');
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.month_end_id(5), 'session_id', pg_temp.month_end_id(5+50))::text, true);
select pg_temp.refuses($$select public.add_month_end_category(pg_temp.month_end_id(10), 'ตรวจ', 'Review')$$, 'Only owners and admins');
select pg_temp.refuses($$select public.remove_month_end_category(pg_temp.month_end_id(10), 'vat')$$, 'Only owners and admins');
select pg_temp.refuses($$select public.reorder_month_end_categories(pg_temp.month_end_id(10), array['vat'])$$, 'Only owners and admins');
select set_config('request.jwt.claims', jsonb_build_object('role', 'authenticated', 'aal', 'aal2', 'sub', pg_temp.month_end_id(1), 'session_id', pg_temp.month_end_id(1+50))::text, true);
select public.remove_month_end_category(pg_temp.month_end_id(11), k) from unnest(array['reconciliation', 'depreciation', 'accruals', 'vat']) k;
select pg_temp.refuses($$select public.remove_month_end_category(pg_temp.month_end_id(11), 'payroll')$$, 'Keep at least one');
select public.add_month_end_category(pg_temp.month_end_id(11), 'หมวด ' || n, 'Category ' || n) from generate_series(1, 29) n;
select pg_temp.refuses($$select public.add_month_end_category(pg_temp.month_end_id(11), 'เกิน', 'Too many')$$, 'at most 30');
select pg_temp.assert_true(jsonb_array_length(public.month_end_checklist(pg_temp.month_end_id(10), '2020-01')->'template') = 4, 'another workspace template is unaffected');
rollback;
