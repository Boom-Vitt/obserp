begin;

alter table public.org_departments add column parent_id uuid,
  add constraint org_departments_parent_fkey foreign key(org_id,parent_id)
    references public.org_departments(org_id,id) on delete set null (parent_id),
  add constraint org_departments_not_self check(parent_id is distinct from id);
create index org_departments_parent_idx on public.org_departments(org_id,parent_id);

create function private.guard_org_department_parent()
returns trigger language plpgsql set search_path='' as $$
begin
  if new.parent_id is null then return new; end if;
  perform pg_advisory_xact_lock(hashtextextended('org_departments:'||new.org_id::text,0));
  if exists(with recursive chain(id,parent_id) as (
    select d.id,d.parent_id from public.org_departments d where d.org_id=new.org_id and d.id=new.parent_id
    union
    select d.id,d.parent_id from public.org_departments d join chain c on d.id=c.parent_id where d.org_id=new.org_id
  ) select 1 from chain where id=new.id) then
    raise exception 'Department hierarchy would create a loop' using errcode='23514';
  end if;
  return new;
end;
$$;
create trigger guard_org_department_parent after insert or update of parent_id on public.org_departments
  for each row execute function private.guard_org_department_parent();

-- Routing is a default, never a grant of purchase or expense approval authority.
create function private.org_default_approver(p_org uuid,p_user uuid,p_staff_only boolean default false)
returns uuid language sql stable security definer set search_path='' as $$
  with recursive chain(id,reports_to,user_id,depth,path) as (
    select p.id,p.reports_to,p.user_id,0,array[p.id] from public.org_positions p where p.org_id=p_org and p.user_id=p_user
    union all
    select p.id,p.reports_to,p.user_id,c.depth+1,c.path||p.id
      from public.org_positions p join chain c on p.id=c.reports_to
      where p.org_id=p_org and not p.id=any(c.path)
  )
  select c.user_id from chain c join public.memberships m on m.org_id=p_org and m.user_id=c.user_id
    where c.depth>0 and c.user_id<>p_user and m.deactivated_at is null and (not p_staff_only or m.role in ('owner','admin'))
    order by c.depth limit 1;
$$;
revoke all on function private.org_default_approver(uuid,uuid,boolean) from public,anon,authenticated,service_role;

create or replace function public.transition_expense_claim(p_org_id uuid,p_claim_id uuid,p_status public.expense_status,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare claim public.expense_claims; actor uuid:=auth.uid(); created integer; approver uuid;
  today date:=(now() at time zone 'Asia/Bangkok')::date;
begin
  if not private.is_org_member(p_org_id) then raise exception 'Workspace membership required';end if;
  if p_status is null then raise exception 'Invalid expense transition';end if;
  select * into claim from public.expense_claims where org_id=p_org_id and id=p_claim_id for no key update;
  if not found or (claim.employee<>actor and not private.is_org_staff(p_org_id)) then raise exception 'Expense claim unavailable';end if;
  if claim.status=p_status then return;end if;
  if p_status in ('approved','rejected','paid') then
    if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may decide expense claims';end if;
    if claim.employee=actor then raise exception 'Nobody may decide their own expense claim';end if;
  elsif claim.employee<>actor then raise exception 'Only the claimant may submit, withdraw or reopen an expense claim';
  end if;
  if claim.status::text||'>'||p_status::text not in ('draft>submitted','submitted>draft','submitted>approved','submitted>rejected','approved>rejected','approved>paid','rejected>draft') then
    raise exception 'Invalid expense transition';
  end if;
  if p_status='submitted' then
    approver:=private.org_default_approver(p_org_id,claim.employee,true);
    if not exists(select 1 from public.expense_lines where org_id=p_org_id and claim_id=claim.id) then raise exception 'Add expense lines first';end if;
    update public.expense_claims set status='submitted',submitted_at=now() where org_id=p_org_id and id=claim.id;
    insert into public.activities(org_id,record_type,record_id,owner,type,due_date,body)
      select p_org_id,'expense_claim',claim.id,m.user_id,'follow_up',today,'Review expense claim '||claim.number
      from public.memberships m where m.org_id=p_org_id and m.role in ('owner','admin') and m.deactivated_at is null and m.user_id<>claim.employee
        and (approver is null or m.user_id=approver);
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
    if nullif(btrim(p_note),'') is null then raise exception 'Rejection reason required';end if;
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


create function public.request_purchase_approval(p_org_id uuid,p_order_id uuid)
returns void language plpgsql security definer set search_path='' as $$
declare po public.purchase_orders; approver uuid;
begin
  if not private.is_org_member(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'Purchase administrator access required'; end if;
  select * into po from public.purchase_orders where org_id=p_org_id and id=p_order_id for no key update;
  if not found or po.status not in ('draft','sent') then raise exception 'Draft or sent purchase order required'; end if;
  if not exists(select 1 from public.purchase_order_items where org_id=p_org_id and purchase_order_id=po.id) then raise exception 'Add purchase lines first'; end if;
  approver:=private.org_default_approver(p_org_id,po.created_by,true);
  update public.activities set done=true where org_id=p_org_id and record_type='purchase_order' and record_id=po.id
    and body='Review purchase order '||po.number and not done and approver is not null and owner<>approver;
  insert into public.activities(org_id,record_type,record_id,owner,type,due_date,body)
    select p_org_id,'purchase_order',po.id,m.user_id,'follow_up',(now() at time zone 'Asia/Bangkok')::date,'Review purchase order '||po.number
      from public.memberships m where m.org_id=p_org_id and m.role in ('owner','admin') and m.deactivated_at is null
      and (approver is null or m.user_id=approver)
      and not exists(select 1 from public.activities a where a.org_id=p_org_id and a.record_type='purchase_order'
        and a.record_id=po.id and a.owner=m.user_id and not a.done and a.body='Review purchase order '||po.number);
end;
$$;
revoke all on function public.request_purchase_approval(uuid,uuid) from public,anon,service_role;
grant execute on function public.request_purchase_approval(uuid,uuid) to authenticated;

create function private.complete_purchase_approval_activity()
returns trigger language plpgsql security definer set search_path='' as $$
begin
  if new.approved_at is distinct from old.approved_at or new.rejected_at is distinct from old.rejected_at or new.status not in ('draft','sent') then
    update public.activities set done=true where org_id=new.org_id and record_type='purchase_order' and record_id=new.id
      and body='Review purchase order '||new.number and not done;
  end if;
  return new;
end;
$$;
create trigger complete_purchase_approval_activity after update of approved_at,rejected_at,status on public.purchase_orders
  for each row execute function private.complete_purchase_approval_activity();

-- An explicit manager remains an override; null resolves the current reporting line once.
create or replace function public.hr_set_leave_allowance(p_org_id uuid,p_employee_id uuid,p_year integer,p_manager_id uuid,p_quota_days integer)
returns void language plpgsql security definer set search_path='' as $$
declare reserved integer; manager uuid;
begin
  if not private.hr_access(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  manager:=coalesce(p_manager_id,private.org_default_approver(p_org_id,p_employee_id));
  if manager is null then raise exception 'Choose a manager or assign a reporting line in the org chart'; end if;
  if exists(select 1 from public.memberships where org_id=p_org_id and user_id=manager and deactivated_at is not null) then raise exception 'Choose an active leave manager'; end if;
  insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days)
    values(p_org_id,p_employee_id,p_year,manager,0) on conflict(org_id,employee_id,year) do nothing;
  perform 1 from public.hr_leave_allowances where org_id=p_org_id and employee_id=p_employee_id and year=p_year for update;
  if not private.hr_access(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  select count(*) into reserved from public.hr_leave_requests where org_id=p_org_id and employee_id=p_employee_id and year=p_year and status in ('pending','approved');
  if p_quota_days<reserved then raise exception 'Quota cannot be below reserved days'; end if;
  update public.hr_leave_allowances set manager_id=manager,quota_days=p_quota_days,updated_at=now() where org_id=p_org_id and employee_id=p_employee_id and year=p_year;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_leave_allowance',p_employee_id,'updated','Updated annual leave allowance');
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('org_departments','parent_id','internal','unverified',true);

commit;
