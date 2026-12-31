-- Employee sweep 2026-12-06: every staff login also holds the built-in member role, which granted every action
-- on finance, reports and hr. A dept_requester therefore saw company revenue, cash, receivables and invoices on
-- the dashboard and /finance, could turn an accepted quote into an invoice, and ถาม AI could read the same
-- figures. With hr:edit and hr:approve every employee also read colleagues' national ID, tax ID and bank account
-- on /hr and could record leave for anyone. Company finance, reports and HR administration belong to the roles
-- that hold them directly (owner, admin, accountant, hr, the matrix finance, executive and HR roles, custom roles).
-- Employees keep self-service through the leave and expenses modules (erp_ess_submit, the matrix roles).
-- Built-in grants are guarded against API edits; withdraw them as 20261231006395 did for telesale.
begin;

alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions
where role_key = 'member' and split_part(permission_key, ':', 1) in ('finance', 'reports', 'hr');
alter table public.role_permissions enable trigger guard_role_permissions;

-- Deciding and paying a claim posts to costs, a finance table. The assigned manager holds expenses:approve, not
-- finance, so the postings move into a trigger on the claim: private.guard_module_action lets database side
-- effects (trigger depth > 1) inherit the guarded command, here the expenses update of the claim.
create function private.post_expense_claim_costs() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.status='approved' then
    -- Costs carry the claim number but not the claimant or line text.
    insert into public.costs(org_id,category,amount_satang,incurred_on,project_id,vendor,bill_number,notes,expense_claim_id)
      select new.org_id,l.category,l.amount_satang,l.spent_on,l.project_id,'Employee expense',new.number,'Expense claim '||new.number,new.id
      from public.expense_lines l where l.org_id=new.org_id and l.claim_id=new.id;
  elsif new.status='rejected' then
    delete from public.costs where org_id=new.org_id and expense_claim_id=new.id;
  elsif new.status='paid' then
    update public.costs set paid_at=now() where org_id=new.org_id and expense_claim_id=new.id;
  end if;
  return null;
end;
$$;
revoke all on function private.post_expense_claim_costs() from public,anon,authenticated,service_role;
create trigger post_expense_claim_costs after update of status on public.expense_claims
  for each row when (new.status is distinct from old.status and new.status in ('approved','rejected','paid'))
  execute function private.post_expense_claim_costs();

-- 20261126144000 with the cost postings moved into post_expense_claim_costs.
create or replace function public.transition_expense_claim(p_org_id uuid,p_claim_id uuid,p_status public.expense_status,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare claim public.expense_claims; actor uuid:=auth.uid(); created integer; manager uuid; assignment_year integer; submission timestamptz;
  today date:=(now() at time zone 'Asia/Bangkok')::date;
begin
  if not private.session_assurance_allowed() or not private.has_any_module(p_org_id,'{expenses}') then raise exception 'Expense access required';end if;
  if p_status is null then raise exception 'Invalid expense transition';end if;
  select * into claim from public.expense_claims where org_id=p_org_id and id=p_claim_id;
  if not found then raise exception 'Expense claim unavailable';end if;
  submission:=claim.submitted_at;
  assignment_year:=extract(year from (coalesce(claim.submitted_at,now()) at time zone 'Asia/Bangkok'));
  select manager_id into manager from public.hr_leave_allowances
    where org_id=p_org_id and employee_id=claim.employee and year=assignment_year for update;
  select * into claim from public.expense_claims where org_id=p_org_id and id=p_claim_id for no key update;
  if claim.submitted_at is distinct from submission then raise exception 'Expense claim changed; retry';end if;
  if not private.session_assurance_allowed() or not private.has_any_module(p_org_id,'{expenses}') then raise exception 'Expense access required';end if;
  if claim.employee<>actor and not private.is_org_staff(p_org_id) and manager is distinct from actor then raise exception 'Expense claim unavailable';end if;
  if p_status in ('approved','rejected') then
    if claim.employee=actor or manager is distinct from actor then raise exception 'Only the assigned manager may decide expense claims';end if;
  elsif p_status='paid' then
    if claim.employee=actor or not private.is_org_staff(p_org_id) then raise exception 'Only another owner or admin may mark expense claims paid';end if;
  elsif claim.employee<>actor then raise exception 'Only the claimant may submit, withdraw or reopen an expense claim';
  end if;
  if claim.status=p_status then return;end if;
  if claim.status::text||'>'||p_status::text not in ('draft>submitted','submitted>draft','submitted>approved','submitted>rejected','approved>rejected','approved>paid','rejected>draft') then
    raise exception 'Invalid expense transition';
  end if;
  if p_status='submitted' then
    if manager is null then raise exception 'Ask an administrator to assign your manager for this year';end if;
    if not exists(select 1 from public.expense_lines where org_id=p_org_id and claim_id=claim.id) then raise exception 'Add expense lines first';end if;
    update public.expense_claims set status='submitted',submitted_at=now() where org_id=p_org_id and id=claim.id;
    insert into public.activities(org_id,record_type,record_id,owner,type,due_date,body)
      values(p_org_id,'expense_claim',claim.id,manager,'follow_up',today,'Review expense claim '||claim.number);
  elsif p_status='approved' then
    select count(*) into created from public.expense_lines where org_id=p_org_id and claim_id=claim.id;
    update public.expense_claims set status='approved',decided_by=actor,decided_at=now() where org_id=p_org_id and id=claim.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(p_org_id,actor,'expense_claim',claim.id,'approved','Approved expense claim '||claim.number,jsonb_build_object('costs',created));
  elsif p_status='rejected' then
    if nullif(btrim(p_note),'') is null or length(btrim(p_note))>2000 then raise exception 'Rejection reason required';end if;
    update public.expense_claims set status='rejected',decided_by=actor,decided_at=now(),decision_note=btrim(p_note) where org_id=p_org_id and id=claim.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org_id,actor,'expense_claim',claim.id,'rejected','Rejected expense claim '||claim.number||': '||btrim(p_note));
  elsif p_status='paid' then
    update public.expense_claims set status='paid',paid_at=now() where org_id=p_org_id and id=claim.id;
  elsif p_status='draft' then
    update public.expense_claims set status='draft',submitted_at=null,decided_by=null,decided_at=null,decision_note=null where org_id=p_org_id and id=claim.id;
  end if;
  if p_status in ('approved','rejected','draft') then
    update public.activities set done=true where org_id=p_org_id and record_type='expense_claim' and record_id=claim.id and not done;
  end if;
end;
$$;

commit;
