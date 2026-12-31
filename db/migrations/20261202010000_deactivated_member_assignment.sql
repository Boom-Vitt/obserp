-- Deactivated members get no new work (#342). A deactivated membership keeps
-- its history (20261117050000_workspace_user_lifecycle.sql); this migration
-- makes sure nothing new lands on it, whether a person picks the assignee or a
-- rule, pool or form picks it automatically.
--
-- Work that already belongs to a deactivated member stays as it is and can
-- still be edited and closed. Only a new or changed assignment is refused.
-- The assignee lists gain an `active` flag, so pickers can hide deactivated
-- members while names in history and on existing records still resolve.

-- ── Eligibility helpers ─────────────────────────────────────────────────────
-- Lead pools, rule assignees, manual deal assignment and inactivity reassignment.
create or replace function private.lead_assignee_eligible(p_org_id uuid, p_user_id uuid)
returns boolean language sql stable security definer set search_path = '' as $$
  select p_org_id is not null and p_user_id is not null and exists (
    select 1
    from public.memberships m
    join public.user_roles ur on ur.org_id = m.org_id and ur.user_id = m.user_id
    join public.role_permissions rp on rp.role_key = ur.role_key
    where m.org_id = p_org_id
      and m.user_id = p_user_id
      and m.deactivated_at is null
      and rp.permission_key = 'deals:access'
  );
$$;

-- AI work routing: a deactivated assignee's work stays human-only.
create or replace function private.routing_assignee_allowed(p_org uuid,p_user uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships m join public.user_roles ur on ur.org_id=m.org_id and ur.user_id=m.user_id
    join public.role_permissions rp on rp.role_key=ur.role_key and rp.permission_key='projects:access'
    where m.org_id=p_org and m.user_id=p_user and m.deactivated_at is null);
$$;

-- Telesale queues, new calls and recorder devices.
create or replace function private.telesale_assignee(target_org uuid,target_agent uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select private.telesale_enabled(target_org) and exists(select 1 from public.memberships
    where org_id=target_org and user_id=target_agent and role in ('owner','admin','member') and deactivated_at is null);
$$;

-- A queue entry already held by a deactivated agent can still be closed (for
-- example when another agent marks the contact do-not-call); a new entry or a
-- reassignment needs an active agent.
create or replace function private.guard_telesale_queue()
returns trigger language plpgsql set search_path='' as $$
begin
  if not (case when tg_op='UPDATE' and new.agent_id is not distinct from old.agent_id
    then private.telesale_enabled(new.org_id) and exists(select 1 from public.memberships
      where org_id=new.org_id and user_id=new.agent_id and role in ('owner','admin','member'))
    else private.telesale_assignee(new.org_id,new.agent_id) end) then
    raise exception 'Telesale agent unavailable in workspace' using errcode='23514';
  end if;
  if not new.done and exists(select 1 from public.contacts where org_id=new.org_id and id=new.contact_id and (do_not_call or private.telesale_number(phone) is null)) then
    raise exception 'Contact is do-not-call or has no callable number' using errcode='23514';
  end if;
  if tg_op='UPDATE' and new.agent_id is distinct from old.agent_id and not private.is_org_staff(new.org_id) then
    raise exception 'Only workspace administrators may reassign a queue' using errcode='42501';
  end if;
  return new;
end;
$$;

-- ── Assignee columns ────────────────────────────────────────────────────────
-- One guard for every assignee or owner column, whichever path writes it (web,
-- desktop, AI tools, connectors). TG_ARGV[0] names the column. Existing
-- membership and permission checks stay where they are; this adds only the
-- deactivation rule. The zz_ prefix runs it after the module and tenant guards.
create function private.guard_active_assignee()
returns trigger language plpgsql security definer set search_path='' as $$
declare assignee uuid := (to_jsonb(new)->>tg_argv[0])::uuid;
begin
  if assignee is not null
    and (tg_op='INSERT' or assignee is distinct from (to_jsonb(old)->>tg_argv[0])::uuid)
    and exists(select 1 from public.memberships m
      where m.org_id=new.org_id and m.user_id=assignee and m.deactivated_at is not null) then
    raise exception 'This member is deactivated. Choose an active workspace member.' using errcode='23514';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_active_assignee() from public,anon,authenticated,service_role;

create trigger zz_guard_active_assignee before insert or update of assignee on public.project_tasks
  for each row execute function private.guard_active_assignee('assignee');
create trigger zz_guard_active_assignee before insert or update of assignee on public.tickets
  for each row execute function private.guard_active_assignee('assignee');
create trigger zz_guard_active_assignee before insert or update of owner on public.activities
  for each row execute function private.guard_active_assignee('owner');
create trigger zz_guard_active_assignee before insert or update of owner on public.deals
  for each row execute function private.guard_active_assignee('owner');
create trigger zz_guard_active_assignee before insert or update of owner on public.projects
  for each row execute function private.guard_active_assignee('owner');
create trigger zz_guard_active_assignee before insert or update of assigned_to on public.inbox_threads
  for each row execute function private.guard_active_assignee('assigned_to');
create trigger zz_guard_active_assignee before insert or update of owner_id on public.month_end_tasks
  for each row execute function private.guard_active_assignee('owner_id');
create trigger zz_guard_active_assignee before insert or update of assigned_to on public.audit_crosschecks
  for each row execute function private.guard_active_assignee('assigned_to');
create trigger zz_guard_active_assignee before insert or update of default_owner on public.lead_forms
  for each row execute function private.guard_active_assignee('default_owner');
create trigger zz_guard_active_assignee before insert or update of owner on public.kpis
  for each row execute function private.guard_active_assignee('owner');
create trigger zz_guard_active_assignee before insert or update of owner on public.okr_objectives
  for each row execute function private.guard_active_assignee('owner');

-- ── Web forms ───────────────────────────────────────────────────────────────
-- A form whose owner is deactivated is unavailable, as one whose owner left
-- the workspace already is; reactivating the owner brings it back. The
-- follow-up on an existing deal goes to its owner only while they are active.
-- Body as in 20261126140000_crm_consent.sql apart from those two checks.
create or replace function public.submit_lead_form(p_token text,p_ip_hash text,p_name text,p_company text,p_email text,p_phone text,p_message text,p_website text,p_consent_version uuid default null,p_consent_given_by text default 'subject')
returns text language plpgsql security definer set search_path='' as $$
declare
  form public.lead_forms;
  customer uuid;
  subject uuid;
  submission uuid;
  opportunity uuid;
  opportunity_owner uuid;
  attached boolean;
  recent_count integer;
  ip_count integer;
  contact_email text := lower(btrim(p_email));
begin
  if p_token is null or p_token !~ '^[A-Za-z0-9_-]{43}$' then return 'unavailable'; end if;
  -- Match the lock order of consent commands before taking the form lock.
  perform 1 from public.organizations where id=(select org_id from public.lead_forms where token=p_token) for update;
  select * into form from public.lead_forms where token=p_token for update;
  if not found or not form.enabled or not private.is_org_member_user(form.org_id,form.default_owner) then return 'unavailable'; end if;
  if p_website is distinct from '' or p_ip_hash is null or p_ip_hash !~ '^[a-f0-9]{64}$'
    or p_name is null or length(btrim(p_name)) not between 1 and 120
    or p_company is null or length(p_company)>200
    or contact_email is null or length(contact_email)>254 or contact_email !~ '^[^[:space:]@]+@[^[:space:]@]+\.[^[:space:]@]+$'
    or p_phone is null or length(p_phone)>50
    or p_message is null or length(btrim(p_message)) not between 1 and 4000 then return 'invalid'; end if;
  if p_consent_given_by is null or p_consent_given_by not in ('subject','guardian') then return 'invalid'; end if;
  if p_consent_version is not null and not exists(
    select 1 from public.consent_notice_versions v where v.org_id=form.org_id and v.purpose_id=form.consent_purpose_id and v.id=p_consent_version
  ) then return 'invalid'; end if;
  select count(*),count(*) filter(where ip_hash=p_ip_hash) into recent_count,ip_count
    from public.lead_submissions where form_id=form.id and created_at>now()-interval '10 minutes';
  if recent_count>=50 or ip_count>=5 then return 'rate_limited'; end if;

  -- Serialize email reuse across different forms in the same workspace.
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(form.org_id::text||':'||contact_email,0));
  select id,client_id into subject,customer from public.contacts
    where org_id=form.org_id and lower(btrim(contacts.email))=contact_email order by created_at,id limit 1;
  if customer is null then
    insert into public.clients(org_id,name,source,owner)
      values(form.org_id,coalesce(nullif(btrim(p_company),''),btrim(p_name)),'Web form',form.default_owner) returning id into customer;
    insert into public.contacts(org_id,client_id,name,email,phone)
      values(form.org_id,customer,btrim(p_name),contact_email,nullif(btrim(p_phone),'')) returning id into subject;
  else
    select id,owner into opportunity,opportunity_owner from public.deals
      where org_id=form.org_id and client_id=customer and stage not in ('won','lost')
      order by created_at desc,id desc limit 1 for update;
  end if;
  attached := opportunity is not null;
  if not attached then
    insert into public.deals(org_id,client_id,title,stage,source,owner)
      values(form.org_id,customer,'Web form: '||btrim(p_name),'lead','Web form',form.default_owner) returning id into opportunity;
  else
    -- A deal owner who has left or was deactivated can't be assigned; the form's owner follows up instead.
    insert into public.activities(org_id,record_type,record_id,type,due_date,body,owner)
      values(form.org_id,'deal',opportunity,'follow_up',(now() at time zone 'Asia/Bangkok')::date,
        'Reply to the new web form enquiry from '||btrim(p_name),
        case when private.is_org_member_user(form.org_id,opportunity_owner) then opportunity_owner else form.default_owner end);
  end if;
  insert into public.record_notes(org_id,record_type,record_id,author,body)
    values(form.org_id,'deal',opportunity,form.default_owner,
      'Web form submission'||E'\nName: '||btrim(p_name)||E'\nCompany: '||btrim(p_company)||E'\nEmail: '||contact_email||E'\nPhone: '||btrim(p_phone)||E'\n\n'||btrim(p_message));
  insert into public.lead_submissions(org_id,form_id,client_id,deal_id,ip_hash)
    values(form.org_id,form.id,customer,opportunity,p_ip_hash) returning id into submission;
  if p_consent_version is not null then
    perform private.append_consent(form.org_id,subject,p_consent_version,'granted','lead_form',p_consent_given_by,submission::text,null);
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(form.org_id,null,'deal',opportunity,'web_form_submitted',
      case when attached then 'Web form enquiry added to open deal' else 'Lead captured from web form' end,
      jsonb_build_object('formId',form.id,'attached',attached));
  return 'success';
end;
$$;

-- ── Payroll ─────────────────────────────────────────────────────────────────
-- No new pay setup for a deactivated member. Their existing setup stays
-- editable, so payroll staff can settle final pay and then take it out of runs.
-- Body as in 20261113031600_payroll.sql apart from that check.
create or replace function public.payroll_set_pay_setup(p_org_id uuid,p_employee_id uuid,p_salary_satang bigint,p_overtime_hourly_satang bigint,p_withholding_tax_satang bigint,p_social_security boolean,p_active boolean,p_components jsonb)
returns void language plpgsql security definer set search_path='' as $$
declare item jsonb; clean jsonb:='[]'; amount bigint;
begin
  if not private.payroll_access(p_org_id) then raise exception 'Payroll access required'; end if;
  if p_social_security is null or p_active is null or p_components is null or jsonb_typeof(p_components)<>'array' or jsonb_array_length(p_components)>20 then raise exception 'Invalid pay setup'; end if;
  if not exists(select 1 from public.memberships where org_id=p_org_id and user_id=p_employee_id) then raise exception 'Employee is not a workspace member'; end if;
  if not private.is_org_member_user(p_org_id,p_employee_id)
    and not exists(select 1 from public.payroll_pay_setups where org_id=p_org_id and employee_id=p_employee_id) then
    raise exception 'This member is deactivated. Reactivate them before setting up their pay.';
  end if;
  for item in select value from jsonb_array_elements(p_components) loop
    amount:=private.payroll_satang(item->'amountSatang');
    if coalesce(item->>'kind','') not in ('allowance','deduction') or amount is null or amount<=0
       or coalesce(length(btrim(item->>'label')),0) not between 1 and 80 then raise exception 'Invalid pay setup'; end if;
    clean:=clean||jsonb_build_object('kind',item->>'kind','label',btrim(item->>'label'),'amountSatang',amount);
  end loop;
  insert into public.payroll_pay_setups(org_id,employee_id,salary_satang,overtime_hourly_satang,withholding_tax_satang,social_security,active,components)
    values(p_org_id,p_employee_id,p_salary_satang,p_overtime_hourly_satang,p_withholding_tax_satang,p_social_security,p_active,clean)
    on conflict(org_id,employee_id) do update set salary_satang=excluded.salary_satang,overtime_hourly_satang=excluded.overtime_hourly_satang,
      withholding_tax_satang=excluded.withholding_tax_satang,social_security=excluded.social_security,active=excluded.active,components=excluded.components,updated_at=now();
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'payroll_pay_setup',p_employee_id,'updated','Updated an employee pay setup');
end;
$$;

-- ── Assignee lists with an active flag ──────────────────────────────────────
-- Same rows as before plus `active`. Pickers offer active members; names of
-- deactivated members still resolve on existing records and in history.
drop function public.record_activity_assignees(uuid);
create function public.record_activity_assignees(p_org_id uuid)
returns table(user_id uuid, full_name text, active boolean)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.is_org_member(p_org_id) then raise exception 'Workspace membership required'; end if;
  return query select m.user_id,p.full_name,m.deactivated_at is null from public.memberships m
    join public.profiles p on p.id=m.user_id where m.org_id=p_org_id order by p.full_name,m.user_id;
end;
$$;
revoke all on function public.record_activity_assignees(uuid) from public,anon;
grant execute on function public.record_activity_assignees(uuid) to authenticated;

drop function public.audit_crosscheck_assignees(uuid);
create function public.audit_crosscheck_assignees(p_org_id uuid)
returns table(user_id uuid,full_name text,active boolean)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Accounting workspace membership required'; end if;
  return query select m.user_id,p.full_name,m.deactivated_at is null from public.memberships m
    join public.profiles p on p.id=m.user_id
    where m.org_id=p_org_id and m.role in ('owner','admin','accountant')
    order by p.full_name,m.user_id;
end;
$$;
revoke all on function public.audit_crosscheck_assignees(uuid) from public,anon,service_role;
grant execute on function public.audit_crosscheck_assignees(uuid) to authenticated;

-- Payroll staff still see deactivated employees for tax certificates and
-- corrections of past runs.
drop function public.payroll_employees(uuid);
create function public.payroll_employees(p_org_id uuid)
returns table(employee_id uuid,full_name text,active boolean)
language sql stable security definer set search_path='' as $$
  select m.user_id,coalesce(nullif(btrim(p.full_name),''),'Employee '||left(m.user_id::text,8)),m.deactivated_at is null
  from public.memberships m left join public.profiles p on p.id=m.user_id
  where m.org_id=p_org_id and private.payroll_access(p_org_id)
  order by 2,1;
$$;
revoke all on function public.payroll_employees(uuid) from public,anon,service_role;
grant execute on function public.payroll_employees(uuid) to authenticated;

-- Body as in 20261119120000_month_end_custom_categories.sql; owners gain `active`.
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
    'owners', coalesce((select jsonb_agg(jsonb_build_object('id', m.user_id, 'name', coalesce(nullif(p.full_name, ''), 'Finance user ' || left(m.user_id::text, 8)), 'active', m.deactivated_at is null) order by m.user_id)
      from public.memberships m left join public.profiles p on p.id = m.user_id where m.org_id = p_org_id and m.role in ('owner', 'admin', 'accountant')), '[]'::jsonb)
  ) into result;
  return result;
end;
$$;
