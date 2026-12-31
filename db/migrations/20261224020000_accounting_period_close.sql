-- Accounting period status and an approval policy per workspace.
--
-- A month moves open -> in_review -> closed -> final_locked. Closing reuses the existing finance
-- lock: the last approval calls close_completed_month, so there is no second lock. Reopening uses
-- the existing reopen flow (a reason, and a second owner or admin when there is one): when the
-- lock moves earlier, closed months after it go back to open. A final-locked month blocks that
-- reopen and new journals unless the policy allows unlocking it.
--
-- Every choice the accounting team has not made yet is a policy column with a safe default.
-- Messages are Thai, a slash, then English; the screen shows one language.
-- This is a step toward a legal close. It is not a statutory sign-off and not a filing.

create table public.accounting_close_policies (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  submit_roles text[] not null default array['owner', 'admin', 'accountant'],
  review_roles text[] not null default array['owner', 'admin', 'accountant'],
  -- Closing moves the finance lock, which stays with owners and admins.
  approve_roles text[] not null default array['owner', 'admin'],
  min_approvals integer not null default 1 check (min_approvals between 1 and 5),
  require_review boolean not null default false,
  -- The person who sent the period for review does not approve or review it, unless nobody else holds that role.
  separate_preparer boolean not null default true,
  allow_final_unlock boolean not null default false,
  require_balanced_trial_balance boolean not null default true,
  require_no_pending_documents boolean not null default true,
  updated_by uuid references auth.users(id) on delete set null,
  updated_at timestamptz not null default now(),
  constraint accounting_close_submit_roles check (cardinality(submit_roles) > 0 and submit_roles <@ array['owner', 'admin', 'accountant']),
  constraint accounting_close_review_roles check (cardinality(review_roles) > 0 and review_roles <@ array['owner', 'admin', 'accountant']),
  constraint accounting_close_approve_roles check (cardinality(approve_roles) > 0 and approve_roles <@ array['owner', 'admin'])
);
create index accounting_close_policies_updated_by on public.accounting_close_policies(updated_by);

create table public.accounting_periods (
  org_id uuid not null references public.organizations(id) on delete cascade,
  period_start date not null check (isfinite(period_start) and extract(day from period_start) = 1),
  status text not null default 'open' check (status in ('open', 'in_review', 'closed', 'final_locked')),
  -- A return or a reopen starts a new cycle; approvals of an earlier cycle no longer count.
  cycle integer not null default 1 check (cycle >= 1),
  submitted_by uuid,
  submitted_at timestamptz,
  reviewed_by uuid,
  reviewed_at timestamptz,
  closed_by uuid,
  closed_at timestamptz,
  final_locked_by uuid,
  final_locked_at timestamptz,
  note text check (note is null or (char_length(note) between 1 and 200 and note = btrim(note))),
  updated_at timestamptz not null default now(),
  primary key (org_id, period_start)
);

create table public.accounting_period_approvals (
  org_id uuid not null,
  period_start date not null,
  cycle integer not null,
  approved_by uuid not null,
  approved_at timestamptz not null default now(),
  -- Approved by the preparer because nobody else holds an approving role.
  solo boolean not null default false,
  primary key (org_id, period_start, cycle, approved_by),
  foreign key (org_id, period_start) references public.accounting_periods(org_id, period_start) on delete cascade
);

alter table public.accounting_close_policies enable row level security;
alter table public.accounting_close_policies force row level security;
alter table public.accounting_periods enable row level security;
alter table public.accounting_periods force row level security;
alter table public.accounting_period_approvals enable row level security;
alter table public.accounting_period_approvals force row level security;
revoke all on public.accounting_close_policies, public.accounting_periods, public.accounting_period_approvals from public, anon, authenticated, service_role;
grant select on public.accounting_close_policies, public.accounting_periods, public.accounting_period_approvals to authenticated;
create policy finance_read on public.accounting_close_policies for select to authenticated using (private.is_org_finance(org_id));
create policy finance_read on public.accounting_periods for select to authenticated using (private.is_org_finance(org_id));
create policy finance_read on public.accounting_period_approvals for select to authenticated using (private.is_org_finance(org_id));
insert into private.guardrail_table_rules(schema_name, table_name, access_kind, read_modules, write_modules, reason) values
  ('public', 'accounting_close_policies', 'module', array['finance'], array['finance'], 'Accounting period close approval policy'),
  ('public', 'accounting_periods', 'module', array['finance'], array['finance'], 'Accounting period close status'),
  ('public', 'accounting_period_approvals', 'module', array['finance'], array['finance'], 'Accounting period close approvals');
do $$
declare t text;
begin
  foreach t in array array['accounting_close_policies', 'accounting_periods', 'accounting_period_approvals'] loop
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))', t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using(org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[])) with check(org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]))', t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using(org_id = any((select private.module_org_ids(''{finance}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check(org_id = any((select private.module_org_ids(''{finance}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using(org_id = any((select private.module_org_ids(''{finance}''::text[]))::uuid[])) with check(org_id = any((select private.module_org_ids(''{finance}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using(org_id = any((select private.module_org_ids(''{finance}''::text[]))::uuid[]))', t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using(org_id = any((select private.module_action_org_ids(''finance'', ''access''))::uuid[]))', t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()', t);
  end loop;
end;
$$;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.table_name, c.column_name,
  case when c.column_name in ('updated_by', 'submitted_by', 'reviewed_by', 'closed_by', 'final_locked_by', 'approved_by') then 'personal' else 'internal' end,
  'unverified', true
from information_schema.columns c
where c.table_schema = 'public' and c.table_name in ('accounting_close_policies', 'accounting_periods', 'accounting_period_approvals')
on conflict do nothing;

-- Close chain: the new actions are reserved and hashed like the other close activity.
create or replace function private.close_activity_action(p_action text)
returns boolean
language sql
immutable
set search_path = ''
as $$
  select p_action in (
    'finance_lock_updated',
    'finance_lock_reopened',
    'finance_lock_reopen_requested',
    'finance_lock_reopen_cancelled',
    'period_closed',
    'support_exported',
    'support_pack_reviewed',
    'journal_draft_posted',
    'draft_close_acceptance_requested',
    'draft_close_accepted',
    'draft_close_acceptance_cancelled',
    'close_policy_updated',
    'accounting_period_submitted',
    'accounting_period_reviewed',
    'accounting_period_returned',
    'accounting_period_approved',
    'accounting_period_closed',
    'accounting_period_final_locked',
    'accounting_period_reopened'
  );
$$;

create or replace function private.guard_close_audit_event()
returns trigger
language plpgsql
set search_path = ''
as $$
begin
  if current_user in ('authenticated', 'service_role')
     and new.action in (
       'finance_lock_updated',
       'finance_lock_reopened',
       'finance_lock_reopen_requested',
       'finance_lock_reopen_cancelled',
       'period_closed',
       'support_exported',
       'support_pack_reviewed',
       'journal_draft_posted',
       'draft_close_acceptance_requested',
       'draft_close_accepted',
       'draft_close_acceptance_cancelled',
       'close_policy_updated',
       'accounting_period_submitted',
       'accounting_period_reviewed',
       'accounting_period_returned',
       'accounting_period_approved',
       'accounting_period_closed',
       'accounting_period_final_locked',
       'accounting_period_reopened'
     ) then
    raise exception 'Reserved audit action requires its command';
  end if;
  return new;
end;
$$;

-- New keys go last, so rows written before this migration hash exactly as before.
create or replace function private.close_chain_meta(p_meta jsonb)
returns text
language plpgsql
immutable
set search_path = ''
as $$
declare
  keys text[] := array['lockDate','previousLockDate','month','reason','kind','period','sha256','bytes','filing','requestId','requestedBy','confirmedBy','staffCount','note','entryId','entryDate','debitSatang','lineCount','invoiceId','invoiceNumber','vatTreatment','creditNoteId','paymentId','source','depositSatang','through','creditSatang','figuresSha256','allocationId','status','previousStatus','solo','approvals','required','policy'];
  key text;
  parts text[] := array[]::text[];
  raw jsonb;
begin
  if p_meta is null then return ''; end if;
  foreach key in array keys loop
    if not (p_meta ? key) then continue; end if;
    raw := p_meta->key;
    if raw is null or raw = 'null'::jsonb or p_meta->>key = '' then continue; end if;
    if jsonb_typeof(raw) = 'boolean' then
      parts := parts || (key || '=' || case when p_meta->>key = 'true' then 'true' else 'false' end);
    elsif jsonb_typeof(raw) = 'number' then
      parts := parts || (key || '=' || (p_meta->>key));
    elsif jsonb_typeof(raw) = 'string' then
      parts := parts || (key || '=' || private.close_chain_escape(p_meta->>key));
    end if;
  end loop;
  return array_to_string(parts, ';');
end;
$$;

revoke all on function private.close_chain_meta(jsonb) from public, anon, authenticated, service_role;

-- The policy row, created with the column defaults the first time a workspace needs it.
create function private.close_policy(p_org_id uuid)
returns public.accounting_close_policies
language plpgsql
security definer
set search_path = ''
as $$
declare pol public.accounting_close_policies;
begin
  insert into public.accounting_close_policies(org_id) values (p_org_id) on conflict (org_id) do nothing;
  select * into pol from public.accounting_close_policies where org_id = p_org_id;
  return pol;
end;
$$;

create function private.close_role_allowed(p_org_id uuid, p_roles text[])
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select private.is_org_finance(p_org_id) and exists (
    select 1 from public.memberships
    where org_id = p_org_id and user_id = (select auth.uid()) and deactivated_at is null and role::text = any(p_roles)
  );
$$;

-- Active members holding one of the roles, leaving out one person.
create function private.close_role_count(p_org_id uuid, p_roles text[], p_except uuid)
returns integer
language sql
stable
security definer
set search_path = ''
as $$
  select count(*)::integer from public.memberships
  where org_id = p_org_id and deactivated_at is null and role::text = any(p_roles) and user_id is distinct from p_except;
$$;

create function private.close_note(p_note text)
returns text
language plpgsql
immutable
set search_path = ''
as $$
declare trimmed text := nullif(btrim(coalesce(p_note, '')), '');
begin
  if trimmed is not null and char_length(trimmed) > 200 then
    raise exception 'หมายเหตุยาวได้ไม่เกิน 200 ตัวอักษร / A note can be 200 characters.';
  end if;
  return trimmed;
end;
$$;

create function private.accounting_period_end(p_start date)
returns date
language sql
immutable
set search_path = ''
as $$
  select (p_start + interval '1 month - 1 day')::date;
$$;

-- The period row for update, created open the first time. Serialises close work per workspace.
create function private.accounting_period_row(p_org_id uuid, p_month text)
returns public.accounting_periods
language plpgsql
security definer
set search_path = ''
as $$
declare
  start date := private.month_end_period(p_month);
  p public.accounting_periods;
begin
  perform 1 from public.organizations where id = p_org_id for update;
  insert into public.accounting_periods(org_id, period_start) values (p_org_id, start) on conflict do nothing;
  select * into p from public.accounting_periods where org_id = p_org_id and period_start = start for update;
  return p;
end;
$$;

create function private.record_period_event(p_org_id uuid, p_start date, p_action text, p_summary text, p_meta jsonb)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare actor text;
begin
  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (
      p_org_id, auth.uid(), actor, 'organization', p_org_id, p_action,
      p_summary || ' Not a statutory sign-off and not a filing.',
      jsonb_strip_nulls(jsonb_build_object(
        'month', to_char(p_start, 'YYYY-MM'),
        'kind', 'accounting_period',
        'filing', false
      ) || coalesce(p_meta, '{}'::jsonb))
    );
end;
$$;

-- Hook for the posting-backlog work: when private.unposted_document_count(org uuid, from date, to date)
-- exists, it counts documents dated in the period that still need a journal. Until it exists nothing is counted.
create function private.close_pending_documents(p_org_id uuid, p_from date, p_to date)
returns integer
language plpgsql
stable
security definer
set search_path = ''
as $$
declare n integer;
begin
  if to_regprocedure('private.unposted_document_count(uuid,date,date)') is null then
    return 0;
  end if;
  execute 'select private.unposted_document_count($1, $2, $3)' into n using p_org_id, p_from, p_to;
  return coalesce(n, 0);
end;
$$;

-- What stops a period from closing under the workspace policy, one sentence each.
create function private.accounting_period_blockers(p_org_id uuid, p_start date)
returns text[]
language plpgsql
security definer
set search_path = ''
as $$
declare
  pol public.accounting_close_policies := private.close_policy(p_org_id);
  period_end date := private.accounting_period_end(p_start);
  pending integer;
  found_blockers text[] := array[]::text[];
begin
  if pol.require_balanced_trial_balance
     and coalesce((private.draft_close_figures(p_org_id, period_end)->>'balanced')::boolean, false) is distinct from true then
    found_blockers := found_blockers || 'งบทดลองถึงวันสิ้นงวดยังไม่สมดุล / The draft trial balance through the period end does not balance.'::text;
  end if;
  if pol.require_no_pending_documents then
    pending := private.close_pending_documents(p_org_id, p_start, period_end);
    if pending > 0 then
      found_blockers := found_blockers || (pending::text || ' เอกสารในงวดนี้ยังไม่ลงบัญชี / ' || pending::text || ' documents in this period are not posted to the journal yet.');
    end if;
  end if;
  if exists (
    select 1 from public.accounting_periods
    where org_id = p_org_id and period_start < p_start and status in ('open', 'in_review')
  ) then
    found_blockers := found_blockers || 'ปิดงวดก่อนหน้าก่อน / Close the earlier accounting period first.'::text;
  end if;
  return found_blockers;
end;
$$;

create function public.accounting_close_policy(p_org_id uuid)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'เฉพาะเจ้าของ ผู้ดูแล และนักบัญชี / Only owners, admins, and accountants can read the close policy.';
  end if;
  return to_jsonb(private.close_policy(p_org_id)) - 'org_id';
end;
$$;

create function private.close_policy_roles(p_value jsonb, p_current text[])
returns text[]
language plpgsql
immutable
set search_path = ''
as $$
begin
  if p_value is null then return p_current; end if;
  if jsonb_typeof(p_value) <> 'array' or exists (select 1 from jsonb_array_elements(p_value) e where jsonb_typeof(e) <> 'string') then
    raise exception 'บทบาทต้องเป็นรายการ / Roles must be a list.';
  end if;
  return array(select distinct e from jsonb_array_elements_text(p_value) e order by e);
end;
$$;

create function private.close_policy_flag(p_value jsonb, p_current boolean)
returns boolean
language plpgsql
immutable
set search_path = ''
as $$
begin
  if p_value is null then return p_current; end if;
  if jsonb_typeof(p_value) <> 'boolean' then
    raise exception 'ค่าเปิดปิดต้องเป็นจริงหรือเท็จ / A policy switch must be true or false.';
  end if;
  return p_value::text = 'true';
end;
$$;

-- Owners and admins change the policy. Only the keys sent change; the rest keep their value.
create function public.update_accounting_close_policy(p_org_id uuid, p_policy jsonb)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  pol public.accounting_close_policies;
  v_new public.accounting_close_policies;
  approvals integer;
begin
  if not private.is_org_staff(p_org_id) then
    raise exception 'เฉพาะเจ้าของและผู้ดูแลแก้นโยบายปิดงวดได้ / Only owners and admins can change the close policy.';
  end if;
  if p_policy is null or jsonb_typeof(p_policy) <> 'object' or exists (
    select 1 from jsonb_object_keys(p_policy) k
    where k not in ('submitRoles', 'reviewRoles', 'approveRoles', 'minApprovals', 'requireReview', 'separatePreparer',
      'allowFinalUnlock', 'requireBalancedTrialBalance', 'requireNoPendingDocuments')
  ) then
    raise exception 'ตั้งค่านโยบายไม่ถูกต้อง / Unknown close policy setting.';
  end if;
  perform 1 from public.organizations where id = p_org_id for update;
  pol := private.close_policy(p_org_id);
  if p_policy ? 'minApprovals' then
    if jsonb_typeof(p_policy->'minApprovals') <> 'number' or (p_policy->>'minApprovals') !~ '^[1-5]$' then
      raise exception 'จำนวนผู้อนุมัติต้องเป็น 1 ถึง 5 / Minimum approvals must be 1 to 5.';
    end if;
    approvals := (p_policy->>'minApprovals')::integer;
  else
    approvals := pol.min_approvals;
  end if;
  v_new := pol;
  v_new.submit_roles := private.close_policy_roles(p_policy->'submitRoles', pol.submit_roles);
  v_new.review_roles := private.close_policy_roles(p_policy->'reviewRoles', pol.review_roles);
  v_new.approve_roles := private.close_policy_roles(p_policy->'approveRoles', pol.approve_roles);
  if cardinality(v_new.submit_roles) = 0 or not v_new.submit_roles <@ array['owner', 'admin', 'accountant']
     or cardinality(v_new.review_roles) = 0 or not v_new.review_roles <@ array['owner', 'admin', 'accountant'] then
    raise exception 'เลือกบทบาทจากเจ้าของ ผู้ดูแล หรือนักบัญชี / Choose roles from owner, admin and accountant.';
  end if;
  if cardinality(v_new.approve_roles) = 0 or not v_new.approve_roles <@ array['owner', 'admin'] then
    raise exception 'ผู้อนุมัติปิดงวดต้องเป็นเจ้าของหรือผู้ดูแล เพราะการปิดเลื่อนวันล็อกการเงิน / Approvers must be owners or admins, because closing moves the finance lock.';
  end if;
  update public.accounting_close_policies set
    submit_roles = v_new.submit_roles,
    review_roles = v_new.review_roles,
    approve_roles = v_new.approve_roles,
    min_approvals = approvals,
    require_review = private.close_policy_flag(p_policy->'requireReview', pol.require_review),
    separate_preparer = private.close_policy_flag(p_policy->'separatePreparer', pol.separate_preparer),
    allow_final_unlock = private.close_policy_flag(p_policy->'allowFinalUnlock', pol.allow_final_unlock),
    require_balanced_trial_balance = private.close_policy_flag(p_policy->'requireBalancedTrialBalance', pol.require_balanced_trial_balance),
    require_no_pending_documents = private.close_policy_flag(p_policy->'requireNoPendingDocuments', pol.require_no_pending_documents),
    updated_by = auth.uid(),
    updated_at = now()
  where org_id = p_org_id
  returning * into v_new;
  perform private.record_period_event(
    p_org_id, date_trunc('month', now() at time zone 'Asia/Bangkok')::date, 'close_policy_updated',
    'Updated the accounting close policy.',
    jsonb_build_object('policy', (to_jsonb(v_new) - 'org_id' - 'updated_by' - 'updated_at')::text, 'kind', 'close_policy')
  );
  return to_jsonb(v_new) - 'org_id';
end;
$$;

create function public.submit_accounting_period(p_org_id uuid, p_month text, p_note text default null)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  pol public.accounting_close_policies;
  p public.accounting_periods;
  v_note text := private.close_note(p_note);
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'เฉพาะเจ้าของ ผู้ดูแล และนักบัญชี / Only owners, admins, and accountants can work on an accounting period.';
  end if;
  pol := private.close_policy(p_org_id);
  if not private.close_role_allowed(p_org_id, pol.submit_roles) then
    raise exception 'บทบาทของคุณส่งงวดให้ตรวจไม่ได้ / Your role cannot send this period for review.';
  end if;
  p := private.accounting_period_row(p_org_id, p_month);
  if private.accounting_period_end(p.period_start) >= (now() at time zone 'Asia/Bangkok')::date then
    raise exception 'ปิดได้เฉพาะเดือนที่จบแล้ว / Close a completed month. The current month stays open.';
  end if;
  if p.status <> 'open' then
    raise exception 'ส่งตรวจได้เฉพาะงวดที่เปิดอยู่ / Only an open period can be sent for review.';
  end if;
  update public.accounting_periods
    set status = 'in_review', submitted_by = auth.uid(), submitted_at = now(), reviewed_by = null, reviewed_at = null,
        note = v_note, updated_at = now()
    where org_id = p_org_id and period_start = p.period_start;
  perform private.record_period_event(p_org_id, p.period_start, 'accounting_period_submitted',
    'Sent accounting period ' || p_month || ' for review.',
    jsonb_build_object('status', 'in_review', 'previousStatus', 'open', 'note', v_note, 'requestedBy', auth.uid()));
  return jsonb_build_object('month', p_month, 'status', 'in_review');
end;
$$;

create function public.review_accounting_period(p_org_id uuid, p_month text, p_note text default null)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  pol public.accounting_close_policies;
  p public.accounting_periods;
  v_note text := private.close_note(p_note);
  v_solo boolean := false;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'เฉพาะเจ้าของ ผู้ดูแล และนักบัญชี / Only owners, admins, and accountants can work on an accounting period.';
  end if;
  pol := private.close_policy(p_org_id);
  if not private.close_role_allowed(p_org_id, pol.review_roles) then
    raise exception 'บทบาทของคุณตรวจงวดไม่ได้ / Your role cannot review this period.';
  end if;
  p := private.accounting_period_row(p_org_id, p_month);
  if p.status <> 'in_review' then
    raise exception 'ตรวจได้เฉพาะงวดที่ส่งตรวจแล้ว / Only a period in review can be reviewed.';
  end if;
  if p.reviewed_by is not null then
    raise exception 'งวดนี้ตรวจแล้ว / This period is already reviewed.';
  end if;
  if pol.separate_preparer and p.submitted_by = (select auth.uid()) then
    if private.close_role_count(p_org_id, pol.review_roles, p.submitted_by) > 0 then
      raise exception 'ต้องให้คนอื่นตรวจงวดนี้ / A different person must review this period.';
    end if;
    v_solo := true;
  end if;
  update public.accounting_periods
    set reviewed_by = auth.uid(), reviewed_at = now(), note = coalesce(v_note, accounting_periods.note), updated_at = now()
    where org_id = p_org_id and period_start = p.period_start;
  perform private.record_period_event(p_org_id, p.period_start, 'accounting_period_reviewed',
    'Reviewed accounting period ' || p_month || case when v_solo then '. The preparer reviewed it because nobody else can.' else '.' end,
    jsonb_build_object('status', 'in_review', 'note', v_note, 'requestedBy', p.submitted_by, 'confirmedBy', auth.uid(), 'solo', v_solo));
  return jsonb_build_object('month', p_month, 'status', 'in_review', 'reviewed', true, 'solo', v_solo);
end;
$$;

-- Send a period in review back to open. Approvals already given no longer count.
create function public.return_accounting_period(p_org_id uuid, p_month text, p_reason text)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  pol public.accounting_close_policies;
  p public.accounting_periods;
  v_reason text := private.close_note(p_reason);
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'เฉพาะเจ้าของ ผู้ดูแล และนักบัญชี / Only owners, admins, and accountants can work on an accounting period.';
  end if;
  pol := private.close_policy(p_org_id);
  if not private.close_role_allowed(p_org_id, pol.review_roles || pol.approve_roles) then
    raise exception 'บทบาทของคุณส่งงวดกลับไม่ได้ / Your role cannot send this period back.';
  end if;
  if v_reason is null then
    raise exception 'ต้องระบุเหตุผล / A reason is required.';
  end if;
  p := private.accounting_period_row(p_org_id, p_month);
  if p.status <> 'in_review' then
    raise exception 'ส่งกลับได้เฉพาะงวดที่ส่งตรวจแล้ว / Only a period in review can be sent back.';
  end if;
  update public.accounting_periods
    set status = 'open', cycle = cycle + 1, reviewed_by = null, reviewed_at = null, note = v_reason, updated_at = now()
    where org_id = p_org_id and period_start = p.period_start;
  perform private.record_period_event(p_org_id, p.period_start, 'accounting_period_returned',
    'Sent accounting period ' || p_month || ' back: ' || v_reason,
    jsonb_build_object('status', 'open', 'previousStatus', 'in_review', 'reason', v_reason, 'requestedBy', p.submitted_by));
  return jsonb_build_object('month', p_month, 'status', 'open');
end;
$$;

-- One approval. When enough approvals are in and nothing blocks the close, the month closes through
-- close_completed_month (which moves the finance lock and still needs the month-end checklist).
create function public.approve_accounting_period(p_org_id uuid, p_month text, p_note text default null)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  pol public.accounting_close_policies;
  p public.accounting_periods;
  v_note text := private.close_note(p_note);
  v_solo boolean := false;
  eligible integer;
  needed integer;
  have integer;
  blockers text[];
  period_end date;
  current_lock date;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'เฉพาะเจ้าของ ผู้ดูแล และนักบัญชี / Only owners, admins, and accountants can work on an accounting period.';
  end if;
  pol := private.close_policy(p_org_id);
  if not private.close_role_allowed(p_org_id, pol.approve_roles) then
    raise exception 'บทบาทของคุณอนุมัติปิดงวดไม่ได้ / Your role cannot approve closing this period.';
  end if;
  p := private.accounting_period_row(p_org_id, p_month);
  if p.status <> 'in_review' then
    raise exception 'อนุมัติได้เฉพาะงวดที่ส่งตรวจแล้ว / Only a period in review can be approved.';
  end if;
  if pol.require_review and p.reviewed_by is null then
    raise exception 'ต้องตรวจงวดนี้ก่อนอนุมัติ / Review this period before approving it.';
  end if;
  if exists (
    select 1 from public.accounting_period_approvals
    where org_id = p_org_id and period_start = p.period_start and cycle = p.cycle and approved_by = (select auth.uid())
  ) then
    raise exception 'คุณอนุมัติงวดนี้แล้ว / You already approved this period.';
  end if;
  eligible := private.close_role_count(p_org_id, pol.approve_roles, case when pol.separate_preparer then p.submitted_by end);
  if pol.separate_preparer and p.submitted_by = (select auth.uid()) then
    if eligible > 0 then
      raise exception 'ต้องให้คนที่ไม่ได้เตรียมงวดเป็นผู้อนุมัติ / A different person must approve closing this period.';
    end if;
    v_solo := true;
  end if;
  insert into public.accounting_period_approvals(org_id, period_start, cycle, approved_by, solo)
    values (p_org_id, p.period_start, p.cycle, auth.uid(), v_solo);
  -- A minimum above the people who can approve would never close; the audit row records both numbers.
  needed := least(pol.min_approvals, greatest(eligible, 1));
  select count(*)::integer into have from public.accounting_period_approvals
    where org_id = p_org_id and period_start = p.period_start and cycle = p.cycle;
  perform private.record_period_event(p_org_id, p.period_start, 'accounting_period_approved',
    'Approved closing accounting period ' || p_month || case when v_solo then '. The preparer approved it because nobody else can.' else '.' end,
    jsonb_build_object('status', 'in_review', 'note', v_note, 'requestedBy', p.submitted_by, 'confirmedBy', auth.uid(),
      'solo', v_solo, 'approvals', have, 'required', needed, 'staffCount', pol.min_approvals));
  if have < needed then
    return jsonb_build_object('month', p_month, 'status', 'in_review', 'approvals', have, 'required', needed);
  end if;

  blockers := private.accounting_period_blockers(p_org_id, p.period_start);
  if cardinality(blockers) > 0 then
    raise exception '%', array_to_string(blockers, ' ');
  end if;
  period_end := private.accounting_period_end(p.period_start);
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  if current_lock is null or current_lock < period_end then
    perform public.close_completed_month(p_org_id, p_month);
  end if;
  update public.accounting_periods
    set status = 'closed', closed_by = auth.uid(), closed_at = now(), updated_at = now()
    where org_id = p_org_id and period_start = p.period_start;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  perform private.record_period_event(p_org_id, p.period_start, 'accounting_period_closed',
    'Closed accounting period ' || p_month || ' after ' || have::text || ' approval(s).',
    jsonb_build_object('status', 'closed', 'previousStatus', 'in_review', 'lockDate', current_lock, 'approvals', have,
      'required', needed, 'requestedBy', p.submitted_by, 'confirmedBy', auth.uid(), 'solo', v_solo));
  return jsonb_build_object('month', p_month, 'status', 'closed', 'lockDate', current_lock, 'approvals', have, 'required', needed);
end;
$$;

create function public.final_lock_accounting_period(p_org_id uuid, p_month text, p_note text default null)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  pol public.accounting_close_policies;
  p public.accounting_periods;
  v_note text := private.close_note(p_note);
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'เฉพาะเจ้าของ ผู้ดูแล และนักบัญชี / Only owners, admins, and accountants can work on an accounting period.';
  end if;
  pol := private.close_policy(p_org_id);
  if not private.close_role_allowed(p_org_id, pol.approve_roles) then
    raise exception 'บทบาทของคุณล็อกงวดถาวรไม่ได้ / Your role cannot final-lock this period.';
  end if;
  p := private.accounting_period_row(p_org_id, p_month);
  if p.status <> 'closed' then
    raise exception 'ล็อกถาวรได้เฉพาะงวดที่ปิดแล้ว / Only a closed period can be final-locked.';
  end if;
  update public.accounting_periods
    set status = 'final_locked', final_locked_by = auth.uid(), final_locked_at = now(),
        note = coalesce(v_note, accounting_periods.note), updated_at = now()
    where org_id = p_org_id and period_start = p.period_start;
  perform private.record_period_event(p_org_id, p.period_start, 'accounting_period_final_locked',
    'Final-locked accounting period ' || p_month || '.',
    jsonb_build_object('status', 'final_locked', 'previousStatus', 'closed', 'note', v_note, 'confirmedBy', auth.uid()));
  return jsonb_build_object('month', p_month, 'status', 'final_locked');
end;
$$;

-- Read-only: what still stops a period from closing.
create function public.accounting_period_blockers(p_org_id uuid, p_month text)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'เฉพาะเจ้าของ ผู้ดูแล และนักบัญชี / Only owners, admins, and accountants can work on an accounting period.';
  end if;
  return to_jsonb(private.accounting_period_blockers(p_org_id, private.month_end_period(p_month)));
end;
$$;

-- True when moving the lock to p_lock would reopen a final-locked month the policy keeps locked.
create function private.final_lock_blocks(p_org_id uuid, p_lock date)
returns boolean
language sql
stable
security definer
set search_path = ''
as $$
  select exists (
    select 1 from public.accounting_periods p
    where p.org_id = p_org_id and p.status = 'final_locked'
      and (p_lock is null or private.accounting_period_end(p.period_start) > p_lock)
  ) and not coalesce((select allow_final_unlock from public.accounting_close_policies where org_id = p_org_id), false);
$$;

create function private.guard_final_locked_lock()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
declare previous date := case when tg_op = 'UPDATE' and tg_table_name = 'org_settings' then old.lock_date end;
begin
  if tg_table_name = 'org_settings' and (new.lock_date is not distinct from previous
     or (new.lock_date is not null and previous is not null and new.lock_date > previous)) then
    return new;
  end if;
  if private.final_lock_blocks(new.org_id, new.lock_date) then
    raise exception 'งวดที่ล็อกถาวรแล้วเปิดกลับไม่ได้ / A final-locked accounting period cannot be reopened.';
  end if;
  return new;
end;
$$;

create trigger guard_final_locked_lock before update of lock_date on public.org_settings
  for each row execute function private.guard_final_locked_lock();
-- Refuse a reopen request at once instead of when the second person confirms it.
create trigger guard_final_locked_lock before insert on public.finance_lock_reopen_requests
  for each row execute function private.guard_final_locked_lock();

-- The existing reopen moved the lock earlier: closed months after the new lock are open again.
create function private.reopen_accounting_periods()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
declare rec record;
begin
  if new.lock_date is not distinct from old.lock_date
     or (new.lock_date is not null and old.lock_date is not null and new.lock_date > old.lock_date) then
    return null;
  end if;
  for rec in
    select period_start, status from public.accounting_periods
    where org_id = new.org_id and status in ('closed', 'final_locked')
      and (new.lock_date is null or private.accounting_period_end(period_start) > new.lock_date)
    order by period_start
    for update
  loop
    update public.accounting_periods
      set status = 'open', cycle = cycle + 1, reviewed_by = null, reviewed_at = null, closed_by = null, closed_at = null,
          final_locked_by = null, final_locked_at = null, updated_at = now()
      where org_id = new.org_id and period_start = rec.period_start;
    perform private.record_period_event(new.org_id, rec.period_start, 'accounting_period_reopened',
      'Reopened accounting period ' || to_char(rec.period_start, 'YYYY-MM') || ' because the finance lock moved earlier.',
      jsonb_build_object('status', 'open', 'previousStatus', rec.status, 'lockDate', new.lock_date, 'previousLockDate', old.lock_date));
  end loop;
  return null;
end;
$$;

create trigger reopen_accounting_periods after update of lock_date on public.org_settings
  for each row execute function private.reopen_accounting_periods();

-- A final-locked month takes no new journal, whichever command posts it.
create function private.guard_final_locked_journal()
returns trigger
language plpgsql
security definer
set search_path = ''
as $$
begin
  if exists (
    select 1 from public.accounting_periods
    where org_id = new.org_id and period_start = date_trunc('month', new.entry_date)::date and status = 'final_locked'
  ) then
    raise exception 'เดือนนี้ล็อกถาวรแล้ว ลงบัญชีไม่ได้ / This month is final-locked. A journal cannot be posted into it.';
  end if;
  return new;
end;
$$;

create trigger guard_final_locked_journal before insert on public.journal_entries
  for each row execute function private.guard_final_locked_journal();

revoke all on function
  private.close_policy(uuid),
  private.close_role_allowed(uuid, text[]),
  private.close_role_count(uuid, text[], uuid),
  private.close_note(text),
  private.accounting_period_end(date),
  private.accounting_period_row(uuid, text),
  private.record_period_event(uuid, date, text, text, jsonb),
  private.close_pending_documents(uuid, date, date),
  private.accounting_period_blockers(uuid, date),
  private.close_policy_roles(jsonb, text[]),
  private.close_policy_flag(jsonb, boolean),
  private.final_lock_blocks(uuid, date),
  private.guard_final_locked_lock(),
  private.reopen_accounting_periods(),
  private.guard_final_locked_journal()
from public, anon, authenticated, service_role;

revoke all on function
  public.accounting_close_policy(uuid),
  public.update_accounting_close_policy(uuid, jsonb),
  public.submit_accounting_period(uuid, text, text),
  public.review_accounting_period(uuid, text, text),
  public.return_accounting_period(uuid, text, text),
  public.approve_accounting_period(uuid, text, text),
  public.final_lock_accounting_period(uuid, text, text),
  public.accounting_period_blockers(uuid, text)
from public, anon, service_role;
grant execute on function
  public.accounting_close_policy(uuid),
  public.update_accounting_close_policy(uuid, jsonb),
  public.submit_accounting_period(uuid, text, text),
  public.review_accounting_period(uuid, text, text),
  public.return_accounting_period(uuid, text, text),
  public.approve_accounting_period(uuid, text, text),
  public.final_lock_accounting_period(uuid, text, text),
  public.accounting_period_blockers(uuid, text)
to authenticated;
