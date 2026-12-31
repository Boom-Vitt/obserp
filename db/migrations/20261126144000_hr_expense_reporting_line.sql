-- Expense approval follows the current manager for the submission year in Bangkok time.
create function private.expense_manages(p_org uuid,p_employee uuid,p_submitted timestamptz)
returns boolean language sql stable security definer set search_path='' as $$
  select private.session_assurance_allowed() and private.has_any_module(p_org,'{expenses}') and exists(
    select 1 from public.hr_leave_allowances a where a.org_id=p_org and a.employee_id=p_employee
      and a.year=extract(year from (coalesce(p_submitted,now()) at time zone 'Asia/Bangkok'))
      and a.manager_id=auth.uid());
$$;
revoke all on function private.expense_manages(uuid,uuid,timestamptz) from public,anon,service_role;
grant execute on function private.expense_manages(uuid,uuid,timestamptz) to authenticated;

drop policy expense_claims_read on public.expense_claims;
create policy expense_claims_read on public.expense_claims for select to authenticated
  using(private.is_org_member(org_id) and (employee=(select auth.uid()) or private.is_org_staff(org_id)
    or (status<>'draft' and private.expense_manages(org_id,employee,submitted_at))));

create function public.expense_approval_assignments(p_org_id uuid)
returns table(claim_id uuid,manager_id uuid) language sql stable security definer set search_path='' as $$
  select c.id,(select a.manager_id from public.hr_leave_allowances a where a.org_id=c.org_id and a.employee_id=c.employee
    and a.year=extract(year from (coalesce(c.submitted_at,now()) at time zone 'Asia/Bangkok')))
  from public.expense_claims c where c.org_id=p_org_id and private.session_assurance_allowed()
    and private.has_any_module(p_org_id,'{expenses}') and (c.employee=auth.uid() or private.is_org_staff(p_org_id)
      or (c.status<>'draft' and private.expense_manages(p_org_id,c.employee,c.submitted_at)));
$$;
revoke all on function public.expense_approval_assignments(uuid) from public,anon,service_role;
grant execute on function public.expense_approval_assignments(uuid) to authenticated;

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
    -- Every member reads costs, so they carry the claim number but not the claimant or line text.
    insert into public.costs(org_id,category,amount_satang,incurred_on,project_id,vendor,bill_number,notes,expense_claim_id)
      select p_org_id,l.category,l.amount_satang,l.spent_on,l.project_id,'Employee expense',claim.number,'Expense claim '||claim.number,claim.id
      from public.expense_lines l where l.org_id=p_org_id and l.claim_id=claim.id;
    get diagnostics created=row_count;
    update public.expense_claims set status='approved',decided_by=actor,decided_at=now() where org_id=p_org_id and id=claim.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(p_org_id,actor,'expense_claim',claim.id,'approved','Approved expense claim '||claim.number,jsonb_build_object('costs',created));
  elsif p_status='rejected' then
    if nullif(btrim(p_note),'') is null or length(btrim(p_note))>2000 then raise exception 'Rejection reason required';end if;
    delete from public.costs where org_id=p_org_id and expense_claim_id=claim.id;
    update public.expense_claims set status='rejected',decided_by=actor,decided_at=now(),decision_note=btrim(p_note) where org_id=p_org_id and id=claim.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org_id,actor,'expense_claim',claim.id,'rejected','Rejected expense claim '||claim.number||': '||btrim(p_note));
  elsif p_status='paid' then
    update public.expense_claims set status='paid',paid_at=now() where org_id=p_org_id and id=claim.id;
    update public.costs set paid_at=now() where org_id=p_org_id and expense_claim_id=claim.id;
  elsif p_status='draft' then
    update public.expense_claims set status='draft',submitted_at=null,decided_by=null,decided_at=null,decision_note=null where org_id=p_org_id and id=claim.id;
  end if;
  if p_status in ('approved','rejected','draft') then
    update public.activities set done=true where org_id=p_org_id and record_type='expense_claim' and record_id=claim.id and not done;
  end if;
end;
$$;

revoke all on function public.transition_expense_claim(uuid,uuid,public.expense_status,text) from public,anon,service_role;
grant execute on function public.transition_expense_claim(uuid,uuid,public.expense_status,text) to authenticated;
