-- Owner decision 2026-12-07: ordinary staff see and file only their own leave and see only their own payslips,
-- through employee self-service (erp_ess_me, erp_ess_submit; /api/v2/erp/ess/*). The base member role and the sales,
-- telesale, warehouse, clinic_staff and practitioner roles lose hr:*, so they no longer read the employee list or
-- national ID, tax ID and bank details; member gains leave:access, leave:create and leave:approve, which every staff
-- login holds. leave:approve opens only the two decision commands below, which stay pinned to the manager HR assigned
-- in hr_leave_allowances, so an assigned manager still decides leave and overtime for their own people as before.
-- The accountant keeps HR read only (hr:access). HR roles, owner and admin are unchanged. The decision commands accept
-- leave access in place of the hr:* the base member role used to carry, and the module guard lets through only that
-- one status change.
begin;

alter table public.role_permissions disable trigger guard_role_permissions;

delete from public.role_permissions
where split_part(permission_key, ':', 1) = 'hr'
  and (role_key in ('member', 'sales', 'telesale', 'warehouse', 'clinic_staff', 'practitioner')
    or (role_key = 'accountant' and permission_key <> 'hr:access'));

insert into public.role_permissions (role_key, permission_key)
values ('member', 'leave:access'), ('member', 'leave:create'), ('member', 'leave:approve'),
  -- Own leave for every base role: each member holds owner, admin, accountant or member, and only accountant lacked it.
  ('accountant', 'leave:access'), ('accountant', 'leave:create')
on conflict do nothing;

alter table public.role_permissions enable trigger guard_role_permissions;

-- The one status change a decision command makes for a caller without HR edit: the assigned manager with leave
-- approval approves or rejects, or the employee cancels, a pending request.
create or replace function private.hr_request_decision_allowed(p_org uuid, p_employee uuid, p_year integer, p_status text)
returns boolean language sql stable security definer set search_path='' as $$
  select private.workspace_sso_allowed(p_org) and private.session_assurance_allowed()
    and case
      when p_status = 'cancelled' then p_employee = auth.uid() and private.has_module_action(p_org, 'leave', 'access')
      when p_status in ('approved', 'rejected') then private.has_module_action(p_org, 'leave', 'approve')
        and p_employee <> auth.uid() and exists(
        select 1 from public.hr_leave_allowances a
        where a.org_id = p_org and a.employee_id = p_employee and a.year = p_year and a.manager_id = auth.uid())
      else false
    end
$$;
revoke all on function private.hr_request_decision_allowed(uuid, uuid, integer, text) from public, anon, authenticated, service_role;

-- Keep the HR action check for deletes and for every other update on these tables.
do $$
declare relation text;
begin
  foreach relation in array array['hr_leave_requests', 'hr_overtime_requests'] loop
    execute format('drop trigger if exists guard_module_action on public.%I', relation);
    execute format('drop trigger if exists guard_module_update on public.%I', relation);
    execute format('create trigger guard_module_action before delete on public.%I
      for each row execute function private.guard_module_action()', relation);
    execute format('create trigger guard_module_update before update on public.%I for each row
      when (not coalesce(old.status = ''pending'' and new.status in (''approved'', ''rejected'', ''cancelled'')
        and to_jsonb(new) - array[''status'', ''decided_by'', ''decided_at'', ''decision_note'']
          = to_jsonb(old) - array[''status'', ''decided_by'', ''decided_at'', ''decision_note'']
        and private.hr_request_decision_allowed(new.org_id, new.employee_id, new.year, new.status), false))
      execute function private.guard_module_action()', relation);
  end loop;
end $$;

-- A leave or overtime request and its decision reach the employee and the assigned manager, who now hold leave
-- access without HR; the employee contract alert stays with HR. Re-pinned in supabase/audit/guardrails.sql.
create or replace function private.notification_event_permission(p_event text)
returns text language sql immutable set search_path='' as $$
 select case
  when p_event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','ticket_due') then 'tickets:access'
  when p_event in ('new_sign_in','invitation_accepted','invitation_expiring') then 'notifications:access'
  when p_event in ('approval_requested','agent_completed') then 'assistant:access'
  when p_event='ocr_completed' then 'documents:access'
  when p_event in ('chat_message','chat_mentioned') then 'chat:access'
  when p_event in ('inbox_sla_warning','inbox_sla_breached','inbox_assigned') then 'crm_inbox:access'
  when p_event='telesale_callback' then 'telesale:access'
  when p_event in ('appointment_booked','appointment_rescheduled','appointment_cancelled') then 'appointments:access'
  when p_event in ('hr_approval_requested','hr_request_changed') then 'leave:access'
  when p_event='hr_employee_due' then 'hr:access'
  when p_event='meeting_invited' then 'meetings:access'
  when p_event in ('work_approval_requested','work_assigned') then 'work:access'
 end;
$$;
revoke all on function private.notification_event_permission(text) from public,anon,authenticated,service_role;

create or replace function public.hr_transition_leave(p_org_id uuid,p_id uuid,p_status text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare request public.hr_leave_requests; account public.hr_leave_allowances; actor uuid:=auth.uid();
begin
  if not (private.hr_access(p_org_id) or private.has_module_action(p_org_id,'leave','access')) then raise exception 'HR access required'; end if;
  select * into request from public.hr_leave_requests where org_id=p_org_id and id=p_id;
  if not found then raise exception 'Leave request unavailable'; end if;
  -- Every command locks the allowance first, so quota reservations and configuration serialize.
  select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=request.employee_id and year=request.year for update;
  select * into request from public.hr_leave_requests where org_id=p_org_id and id=p_id for update;
  if not (private.hr_access(p_org_id) or private.has_module_action(p_org_id,'leave','access')) then raise exception 'HR access required'; end if;
  if p_status='cancelled' then
    if request.employee_id<>actor then raise exception 'Only the employee may cancel leave'; end if;
  elsif p_status in ('approved','rejected') then
    -- No assigned manager (no allowance row; manager_id is not null): only the HR approve right the update guard checks.
    if request.employee_id=actor or account.manager_id<>actor
      or (account.manager_id is null and not private.has_module_action(p_org_id,'hr','approve')) then raise exception 'Only the assigned manager may decide leave'; end if;
  else raise exception 'Invalid leave transition'; end if;
  if request.status=p_status then return; end if;
  if request.status<>'pending' then raise exception 'Only pending leave may change'; end if;
  if p_status='rejected' and (nullif(btrim(p_note),'') is null or length(btrim(p_note))>1000) then raise exception 'Rejection note required, at most 1000 characters'; end if;
  update public.hr_leave_requests set status=p_status,
    decided_by=case when p_status='cancelled' then null else actor end,
    decided_at=case when p_status='cancelled' then null else now() end,
    decision_note=case when p_status='rejected' then btrim(p_note) else null end
    where org_id=p_org_id and id=p_id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,actor,'hr_leave_request',p_id,p_status,'Changed a whole-day leave request status');
end;
$$;

create or replace function public.hr_transition_request(p_org_id uuid,p_kind text,p_id uuid,p_status text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare actor uuid:=auth.uid(); employee uuid; request_year integer; state text; manager uuid;
begin
  if not (private.hr_access(p_org_id) or private.has_module_action(p_org_id,'leave','access')) then raise exception 'HR access required'; end if;
  if p_kind='overtime' then select employee_id,year into employee,request_year from public.hr_overtime_requests where org_id=p_org_id and id=p_id;
  elsif p_kind='benefit' then select employee_id,year into employee,request_year from public.hr_benefit_claims where org_id=p_org_id and id=p_id;
  else raise exception 'Invalid HR request'; end if;
  if employee is null then raise exception 'HR request unavailable'; end if;
  select manager_id into manager from public.hr_leave_allowances where org_id=p_org_id and employee_id=employee and year=request_year for update;
  if p_kind='overtime' then select status into state from public.hr_overtime_requests where org_id=p_org_id and id=p_id for update;
  else select status into state from public.hr_benefit_claims where org_id=p_org_id and id=p_id for update; end if;
  if not (private.hr_access(p_org_id) or private.has_module_action(p_org_id,'leave','access')) then raise exception 'HR access required'; end if;
  if p_status='cancelled' then
    if employee<>actor then raise exception 'Only the employee may cancel the request'; end if;
  elsif p_status in ('approved','rejected') then
    if employee=actor or manager<>actor
      or (manager is null and not private.has_module_action(p_org_id,'hr','approve')) then raise exception 'Only the assigned manager may decide the request'; end if;
  elsif p_status='paid' and p_kind='benefit' then
    if not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  else raise exception 'Invalid HR transition'; end if;
  if state=p_status then return; end if;
  if state<>(case when p_status='paid' then 'approved' else 'pending' end) then raise exception 'The request is no longer open for this change'; end if;
  if p_status='rejected' and (nullif(btrim(p_note),'') is null or length(btrim(p_note))>1000) then raise exception 'Rejection note required, at most 1000 characters'; end if;
  if p_kind='overtime' then
    update public.hr_overtime_requests set status=p_status,
      decided_by=case when p_status='cancelled' then null else actor end,
      decided_at=case when p_status='cancelled' then null else now() end,
      decision_note=case when p_status='rejected' then btrim(p_note) end
      where org_id=p_org_id and id=p_id;
  elsif p_status='paid' then
    update public.hr_benefit_claims set status='paid',paid_at=now() where org_id=p_org_id and id=p_id;
  else
    update public.hr_benefit_claims set status=p_status,
      decided_by=case when p_status='cancelled' then null else actor end,
      decided_at=case when p_status='cancelled' then null else now() end,
      decision_note=case when p_status='rejected' then btrim(p_note) end
      where org_id=p_org_id and id=p_id;
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,actor,case p_kind when 'overtime' then 'hr_overtime_request' else 'hr_benefit_claim' end,p_id,p_status,'Changed an HR request status');
end;
$$;

-- Employee self-service: a member with no leave allowance for the year (OBL01 without an HR record, OBL03 with one),
-- or no assigned manager for an expense (OBL02), gets a distinct refusal, not the generic one, so the kernel can tell them to ask HR. Unchanged otherwise.
create or replace function public.erp_ess_submit(p_org_id uuid,p_kind text,p_date date,p_days integer,p_minutes integer,p_amount bigint,p_receipt uuid)
returns jsonb language plpgsql security definer set search_path='' as $$
declare request uuid:=gen_random_uuid(); win uuid; actual bigint; module text:=case p_kind when 'expense' then 'expenses' else 'leave' end;
begin
  if not private.workspace_sso_allowed(p_org_id) or not private.session_assurance_allowed()
    or not private.has_module_action(p_org_id,module,'create') then raise insufficient_privilege; end if;
  if p_days is null or p_minutes is null or p_amount is null or p_date is null or not isfinite(p_date) then raise exception 'Missing date' using errcode='23514'; end if;
  case p_kind
    when 'leave' then
      if p_days not between 1 and 366 or p_minutes<>0 or p_amount<>0 or p_receipt is not null then raise check_violation; end if;
      -- No leave allowance (days and manager) for that year: OBL03 when HR holds a record for the caller, else OBL01.
      -- The kernel tells them which one to ask HR for.
      if not exists(select 1 from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid() and year=extract(year from p_date)::integer) then
        if exists(select 1 from public.hr_ssf_employees where org_id=p_org_id and member_id=auth.uid()) then
          raise exception 'No leave allowance set for this year' using errcode='OBL03';
        end if;
        raise exception 'Employee record not linked for leave' using errcode='OBL01';
      end if;
      perform public.hr_submit_leave(p_org_id,request,p_date,'Employee self-service',p_date+p_days-1,false,null);
    when 'ot' then
      if p_minutes not between 1 and 1440 or p_days<>0 or p_amount<>0 or p_receipt is not null then raise check_violation; end if;
      select id into win from public.hr_overtime_windows where org_id=p_org_id and p_date between starts_on and ends_on and max_minutes>=p_minutes order by starts_on desc,id limit 1;
      if win is null then raise exception 'No overtime window' using errcode='23514'; end if;
      perform public.hr_submit_overtime(p_org_id,request,win,p_date,p_minutes,'Employee self-service');
    when 'expense' then
      if p_amount not between 1 and 9007199254740991 or p_days<>0 or p_minutes<>0 then raise check_violation; end if;
      if p_receipt is not null then
        select c.id into request from public.ocr_documents o join public.expense_claims c on (c.org_id,c.id)=(o.org_id,o.record_id)
          where o.org_id=p_org_id and o.id=p_receipt and o.record_type='expense_claim' and c.employee=auth.uid() and o.created_by=auth.uid();
        if request is null then raise insufficient_privilege; end if;
        select sum(amount_satang) into actual from public.expense_lines where org_id=p_org_id and claim_id=request
          having min(spent_on)=p_date and max(spent_on)=p_date;
        if actual is distinct from p_amount then raise check_violation; end if;
      else
        select claim_id into strict request from public.capture_expense_claim(p_org_id,request,'Employee expense',p_date,'other','Employee self-service',p_amount);
      end if;
      -- OBL02: transition_expense_claim routes to this year's assigned manager; without one, ask HR for an approver.
      -- The raise also rolls back a claim captured above.
      if not exists(select 1 from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid()
          and year=extract(year from now() at time zone 'Asia/Bangkok')::integer and manager_id is not null) then
        raise exception 'No approver assigned for expenses' using errcode='OBL02';
      end if;
      perform public.transition_expense_claim(p_org_id,request,'submitted');
    else raise check_violation;
  end case;
  return jsonb_build_object('id',request,'kind',p_kind,'status','PENDING');
end $$;

commit;
