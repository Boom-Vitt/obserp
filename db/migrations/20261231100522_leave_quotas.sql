-- Asking for leave, from start to finish. Every yearly quota was 0 and no screen set one, so nobody could ask; a
-- request that was sent had no screen to decide or cancel it. HR now sets each person's annual leave days for this
-- year and the next (hr_set_leave_quota), an owner or admin the other kinds of leave (hr_set_leave_type), and
-- erp_ess_me shows each person their days and what waits for them to decide. Nothing is granted by itself: a new year
-- has no quota until HR sets it.

-- Existing managers may be qualified for just one module. Access and approval must come from the same live role.
create function private.hr_can_approve_for(p_org uuid,p_user uuid,p_module text) returns boolean
language sql stable security definer set search_path='' as $$
  select exists(select from public.memberships m
    join public.user_roles u using(org_id,user_id)
    join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=p_org)
    left join public.staff_role_bindings b on (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)
    join public.role_permissions a on a.role_key=u.role_key and a.permission_key=p_module||':access'
    join public.role_permissions d on d.role_key=u.role_key and d.permission_key=p_module||':approve'
    where m.org_id=p_org and m.user_id=p_user and m.deactivated_at is null and b.active is not false)
$$;
revoke all on function private.hr_can_approve_for(uuid,uuid,text) from public,anon,authenticated,service_role;

-- A new HR assignment covers both modules.
create or replace function private.hr_can_approve(p_org uuid,p_user uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select private.hr_can_approve_for(p_org,p_user,'expenses') and private.hr_can_approve_for(p_org,p_user,'leave')
$$;

-- The caller is the only active owner or admin, so nobody else could set their days or approver, or pay them.
create function private.hr_sole_admin(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select private.is_org_staff(p_org) and not exists(select 1 from public.memberships
    where org_id=p_org and role in ('owner','admin') and deactivated_at is null and user_id<>auth.uid())
$$;

-- As …519, and HR sets the quota too, for the people whose approver it sets. Nobody sets their own days or chooses who
-- approves for them, except the only administrator, and the audit record says so and holds the days before and after.
create or replace function public.hr_set_leave_allowance(p_org_id uuid,p_employee_id uuid,p_year integer,p_manager_id uuid,p_quota_days integer)
returns void language plpgsql security definer set search_path='' as $$
declare account public.hr_leave_allowances; manager uuid; created boolean; own boolean:=p_employee_id=auth.uid();
begin
  if not private.hr_access(p_org_id) or not (p_employee_id in (select private.hr_approver_people(p_org_id))
    or (p_quota_days is not null and private.is_org_staff(p_org_id))) then raise exception 'HR administrator access required'; end if;
  if own and not private.hr_sole_admin(p_org_id) then
    raise exception '%',case when p_quota_days is null then 'Ask another administrator to set your own approver' else 'Ask another administrator to set your own leave days' end;
  end if;
  manager:=coalesce(p_manager_id,private.org_default_approver(p_org_id,p_employee_id));
  if manager is null then raise exception 'Choose a manager or assign a reporting line in the org chart'; end if;
  if exists(select 1 from public.memberships where org_id=p_org_id and user_id=manager and deactivated_at is not null) then raise exception 'Choose an active leave manager'; end if;
  if not private.hr_can_approve(p_org_id,manager) then raise exception 'Choose someone who can approve expenses'; end if;
  insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days,approver_only)
    values(p_org_id,p_employee_id,p_year,manager,0,true) on conflict(org_id,employee_id,year) do nothing;
  created:=found;
  select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=p_employee_id and year=p_year for update;
  -- Again after the wait for the row: access may have ended meanwhile.
  if not private.hr_access(p_org_id) or not (p_employee_id in (select private.hr_approver_people(p_org_id))
    or (p_quota_days is not null and private.is_org_staff(p_org_id))) then raise exception 'HR administrator access required'; end if;
  if not private.hr_can_approve(p_org_id,manager) then raise exception 'Choose someone who can approve expenses'; end if;
  if p_quota_days*2+account.accrued_half_days+account.carried_half_days-account.carried_out_half_days<private.hr_leave_reserved(p_org_id,p_employee_id,p_year) then raise exception 'Quota cannot be below reserved days'; end if;
  update public.hr_leave_allowances set manager_id=manager,quota_days=coalesce(p_quota_days,quota_days),
    approver_only=approver_only and p_quota_days is null,updated_at=now() where org_id=p_org_id and employee_id=p_employee_id and year=p_year;
  if p_quota_days is null then
    -- Later years must not bring the old approver back, and requests still waiting from an earlier year follow too.
    update public.hr_leave_allowances a set manager_id=manager,updated_at=now()
      where a.org_id=p_org_id and a.employee_id=p_employee_id and a.year<>p_year and a.manager_id<>manager and (a.year>p_year
        or exists(select 1 from public.expense_claims c where c.org_id=p_org_id and c.employee=p_employee_id and c.status='submitted'
          and extract(year from c.submitted_at at time zone 'Asia/Bangkok')=a.year)
        or exists(select 1 from public.hr_leave_requests r where r.org_id=p_org_id and r.employee_id=p_employee_id and r.year=a.year and r.status='pending')
        or exists(select 1 from public.hr_overtime_requests r where r.org_id=p_org_id and r.employee_id=p_employee_id and r.year=a.year and r.status='pending')
        or exists(select 1 from public.hr_benefit_claims r where r.org_id=p_org_id and r.employee_id=p_employee_id and r.year=a.year and r.status='pending'));
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'hr_leave_allowance',p_employee_id,'updated',
      case when p_quota_days is null then 'Set who approves requests' else 'Updated annual leave allowance' end,
      jsonb_build_object('year',p_year,'approver',manager,'previous',case when not created then account.manager_id end,'own',own)
        ||case when p_quota_days is null then '{}' else jsonb_build_object('quota_days',p_quota_days,
          'previous_quota_days',case when not account.approver_only then account.quota_days end) end);
end;
$$;

-- One person's annual leave days for this year or the next. The approver stays, or comes from the latest earlier year.
create function public.hr_set_leave_quota(p_org_id uuid,p_employee_id uuid,p_year integer,p_quota_days integer) returns void
language plpgsql security definer set search_path='' as $$
declare account public.hr_leave_allowances;
begin
  if not private.hr_access(p_org_id) or p_employee_id not in (select private.hr_approver_people(p_org_id)) then raise exception 'HR administrator access required'; end if;
  if p_quota_days is null or p_quota_days not between 0 and 366
    or p_year-extract(year from now() at time zone 'Asia/Bangkok') not in (0,1) then raise exception 'Invalid leave quota'; end if;
  if p_employee_id=auth.uid() and not private.hr_sole_admin(p_org_id) then raise exception 'Ask another administrator to set your own leave days'; end if;
  perform private.hr_carry_approver(p_org_id,p_employee_id,p_year);
  select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=p_employee_id and year=p_year for update;
  if account.manager_id is null or not private.hr_can_approve(p_org_id,account.manager_id) then raise exception 'Set an approver first'; end if;
  if account.approver_only or account.quota_days<>p_quota_days then
    perform public.hr_set_leave_allowance(p_org_id,p_employee_id,p_year,account.manager_id,p_quota_days);
  end if;
end $$;

-- The people of public.hr_approvers with their annual leave days in one year, people without a quota first. extra_days are
-- days added by accrual or carried over, previous_days the quota of the year before, and own the caller, who may not set it.
create function public.hr_leave_quotas(p_org_id uuid,p_year integer) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare this_year integer:=extract(year from now() at time zone 'Asia/Bangkok');
begin
  if not private.has_module_action(p_org_id,'hr','edit') then raise insufficient_privilege; end if;
  if p_year-this_year not in (0,1) then raise exception 'Invalid leave quota'; end if;
  return (with staff as materialized (select private.hr_approver_people(p_org_id) as id),
    account as (select * from public.hr_leave_allowances where org_id=p_org_id and not approver_only and year between this_year-1 and this_year+1),
    person as (select s.id,coalesce(nullif(btrim(p.full_name),''),nullif(btrim(e.full_name),''),u.email::text) as name,
        coalesce((select b.name from public.org_branches b where b.org_id=p_org_id and b.branch_code=e.home_branch),e.home_branch) as branch,
        private.hr_can_approve(p_org_id,(select l.manager_id from public.hr_leave_allowances l where l.org_id=p_org_id and l.employee_id=s.id and l.year<=p_year
          order by l.year desc limit 1)) as approver,
        a.quota_days,coalesce(a.accrued_half_days+a.carried_half_days-a.carried_out_half_days,0)/2.0 as extra,b.quota_days as previous
      from staff s join auth.users u on u.id=s.id left join public.profiles p on p.id=s.id
        left join lateral (select x.full_name,x.home_branch from public.hr_ssf_employees x where x.org_id=p_org_id and x.member_id=s.id
          order by x.termination_date desc nulls first,x.id limit 1) e on true
        left join account a on a.employee_id=s.id and a.year=p_year left join account b on b.employee_id=s.id and b.year=p_year-1)
    select jsonb_build_object('year',p_year,
      'years',(select jsonb_agg(jsonb_build_object('year',y,'missing',(select count(*) from staff s where not exists(
          select 1 from account a where a.employee_id=s.id and a.year=y))) order by y) from unnest(array[this_year,this_year+1]) y),
      'people',(select coalesce(jsonb_agg(jsonb_build_object('id',id,'name',name,'branch',branch,'approver',approver,'quota_days',quota_days,
          'used_days',(private.hr_leave_reserved(p_org_id,id,p_year)/2.0)::real,'extra_days',extra::real,'previous_days',previous,
          'own',id=auth.uid() and not private.hr_sole_admin(p_org_id)) order by quota_days is not null,name,id),'[]') from person),
      'types',(select coalesce(jsonb_agg(jsonb_build_object('name',name,'quota_days',quota_days) order by name,id),'[]') from public.hr_leave_types where org_id=p_org_id and active),
      'can_set_types',private.is_org_staff(p_org_id)));
end $$;

-- A kind of leave with yearly days of its own for everyone, such as sick leave, so it needs no annual quota. No number
-- closes it. The whole workspace shares it, so it stays with the owner and admins, as in hr_leave_policy_command.
create function public.hr_set_leave_type(p_org_id uuid,p_name text,p_quota_days integer) returns void
language plpgsql security definer set search_path='' as $$
declare kind public.hr_leave_types; wanted text:=btrim(p_name);
begin
  if not private.hr_access(p_org_id) or not private.is_org_staff(p_org_id) then raise exception 'HR administrator access required'; end if;
  if wanted is null or length(wanted) not between 1 and 120 or wanted='ลาพักร้อน' or lower(wanted) in ('annual','annual leave')
    or p_quota_days not between 0 and 366 then raise exception 'Invalid leave type'; end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text||':leave-policy',0));
  select * into kind from public.hr_leave_types where org_id=p_org_id and lower(btrim(name))=lower(wanted) order by active desc,id limit 1;
  if kind.id is null and p_quota_days is null then raise exception 'Leave type unavailable'; end if;
  if exists(select 1 from public.hr_leave_requests where org_id=p_org_id and type_id=kind.id and status in ('pending','approved')
      and year>=extract(year from now() at time zone 'Asia/Bangkok') group by employee_id,year having sum(charged_half_days)>p_quota_days*2) then
    raise exception 'Quota cannot be below reserved days';
  end if;
  insert into public.hr_leave_types(org_id,id,name,quota_days) values(p_org_id,coalesce(kind.id,gen_random_uuid()),wanted,p_quota_days)
    on conflict(org_id,id) do update set active=p_quota_days is not null,quota_days=coalesce(p_quota_days,public.hr_leave_types.quota_days)
    returning * into kind;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'hr_leave_type',kind.id,'updated','Changed a kind of leave',jsonb_build_object('name',kind.name,'quota_days',p_quota_days,'active',kind.active));
end $$;

-- Leave and overtime that wait for the caller's decision, oldest first: the rows hr_transition_leave and
-- hr_transition_request let this person approve or refuse.
create function private.hr_waiting_for(p_org uuid) returns jsonb
language sql stable security definer set search_path='' as $$
  select coalesce(jsonb_agg(jsonb_strip_nulls(to_jsonb(q)) order by created_at,id),'[]') from (
    select r.id,r.kind,coalesce(nullif(btrim(p.full_name),''),u.email::text) as name,r.day as date,r.last_day as end_date,r.days,r.minutes,r.leave_type,
      nullif(r.reason,'Employee self-service') as reason,r.created_at
    from (select l.id,'leave' as kind,l.employee_id,l.year,l.leave_date as day,l.leave_date+l.extra_days as last_day,(l.charged_half_days/2.0)::real as days,
          null::integer as minutes,btrim(t.name) as leave_type,l.reason,l.created_at
        from public.hr_leave_requests l left join public.hr_leave_types t on t.org_id=l.org_id and t.id=l.type_id where l.org_id=p_org and l.status='pending'
      union all select o.id,'ot',o.employee_id,o.year,o.work_date,null,null,o.minutes,null,o.reason,o.created_at
        from public.hr_overtime_requests o where o.org_id=p_org and o.status='pending') r
      join public.hr_leave_allowances a on a.org_id=p_org and a.employee_id=r.employee_id and a.year=r.year and a.manager_id=auth.uid()
      join auth.users u on u.id=r.employee_id left join public.profiles p on p.id=r.employee_id
    where r.employee_id<>auth.uid() and private.erp_scope_allows(p_org,'{leave}','approve','{}','{}')) q
$$;

-- All sends (including numbered drafts), withdrawals and returns write the same
-- row in expense_claim_moved. A stale repeatable-read transaction then aborts
-- even if the competing change committed before it acquired any lock.
create table private.expense_submission_fences(
  org_id uuid references public.organizations(id) on delete cascade,
  employee uuid references auth.users(id) on delete cascade,
  primary key(org_id,employee)
);
create index expense_submission_fences_employee_fk_idx on private.expense_submission_fences(employee);
alter table private.expense_submission_fences enable row level security;
alter table private.expense_submission_fences force row level security;
revoke all on private.expense_submission_fences from public,anon,authenticated,service_role;

-- Line edits already lock their draft or returned claim. Version it too, so a repeatable-read
-- sender cannot submit the old amount after another transaction edits the lines.
create function private.touch_expense_draft() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  update public.expense_claims set updated_at=now() where status in ('draft','rejected')
    and org_id=coalesce(new.org_id,old.org_id) and id=coalesce(new.claim_id,old.claim_id);
  return null;
end $$;
revoke all on function private.touch_expense_draft() from public,anon,authenticated,service_role;
create trigger touch_expense_draft after insert or delete or update of spent_on,amount_satang on public.expense_lines
  for each row execute function private.touch_expense_draft();

-- Bind a fixed-size acknowledgement to exactly the employee's matching submissions.
-- Resending a withdrawn claim changes its submission time, even under the same number.
create function private.ess_expense_reviews(p_org uuid,p_exclude uuid default null)
returns table("date" date,amount_satang bigint,reviewed text,numbers text[],matches jsonb)
language sql stable set search_path='' as $$
  select day,total,encode(sha256(convert_to(string_agg(id::text||':'||extract(epoch from submitted_at),',' order by id),'UTF8')),'hex'),
    array_agg(number order by number),
    jsonb_agg(jsonb_build_object('id',id,'claim_no',number,'vendor',r.vendor,'document_no',r.document_no) order by number)
      filter(where p_exclude is not null)
  from (
    select c.id,c.number,c.submitted_at,min(l.spent_on) as day,sum(l.amount_satang)::bigint as total
    from public.expense_claims c join public.expense_lines l on (l.org_id,l.claim_id)=(c.org_id,c.id)
    where c.org_id=p_org and c.employee=auth.uid() and c.id is distinct from p_exclude
      and c.status in ('submitted','approved','paid')
    group by c.id
  ) own left join public.expense_receipts r on p_exclude is not null and r.org_id=p_org and r.claim_id=own.id group by day,total
$$;
revoke all on function private.ess_expense_reviews(uuid,uuid) from public,anon,authenticated,service_role;

create function private.ess_manual_claim(p_org uuid,p_date date,p_amount bigint,p_details jsonb) returns uuid
language plpgsql set search_path='' as $$
declare result uuid;
  seller text:=nullif(btrim(p_details->>'vendor'),''); doc text:=nullif(btrim(p_details->>'document_no'),'');
  title text:=nullif(btrim(p_details->>'category'),'');
begin
  if private.auditor_own_write(p_org) and (title is not null or seller is not null or doc is not null) then raise insufficient_privilege; end if;
  if length(title)>120 then raise check_violation; end if;
  -- The employee's description never selects an accounting category.
  select claim_id into strict result from public.capture_expense_claim(p_org,gen_random_uuid(),
    coalesce(title,'Employee expense'),p_date,'other',coalesce(doc,title,'Employee self-service'),p_amount) where created;
  if seller is not null or doc is not null then
    insert into public.expense_receipts(org_id,claim_id,vendor,document_no) values(p_org,result,seller,doc);
  end if;
  return result;
end $$;
revoke all on function private.ess_manual_claim(uuid,date,bigint,jsonb) from public,anon,authenticated,service_role;

-- The other functions change by a line or two each, so each is edited in place; a function that no longer holds the
-- expected text stops the migration.
do $$
declare f record; body text;
  receipt_check constant text:=$check$        select sum(amount_satang) into actual from public.expense_lines where org_id=p_org_id and claim_id=request
          having min(spent_on)=p_date and max(spent_on)=p_date;
        if actual is distinct from p_amount then raise check_violation; end if;
$check$;
begin
  for f in select * from (values
    -- A request may name its kind of leave and ask for half a day, as hr_submit_leave already allowed.
    (1,'public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid)','p_receipt uuid)','p_receipt uuid, p_leave_type uuid DEFAULT NULL::uuid, p_half_day boolean DEFAULT false, p_expense jsonb DEFAULT NULL::jsonb)'),
    (2,'public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid,uuid,boolean,jsonb)','and not approver_only) then',
      E'and (not approver_only\n          or exists(select 1 from public.hr_leave_types t where t.org_id=p_org_id and t.id=p_leave_type and t.quota_days is not null))) then'),
    (3,'public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid,uuid,boolean,jsonb)','p_date+p_days-1,false,null)','p_date+p_days-1,p_half_day,p_leave_type)'),
    -- The days given next to the days left, this year's other kinds of leave even when only another year has a quota,
    -- why a request was refused, and what waits for the caller.
    (4,'public.erp_ess_me(uuid)','          (2*a.quota_days+a.accrued_half_days+a.carried_half_days-a.carried_out_half_days',
      E'          (2*a.quota_days+a.accrued_half_days+a.carried_half_days-a.carried_out_half_days)/2.0 as entitled_days,\n'
      '          (2*a.quota_days+a.accrued_half_days+a.carried_half_days-a.carried_out_half_days'),
    (5,'public.erp_ess_me(uuid)','          (2*ft.quota_days',E'          ft.quota_days::numeric as entitled_days,\n          (2*ft.quota_days'),
    (6,'public.erp_ess_me(uuid)','''remaining_days'',remaining_days)','''remaining_days'',remaining_days,''entitled_days'',entitled_days,''annual'',ord=0)'),
    (7,'public.erp_ess_me(uuid)',E'\n        where not exists (select 1 from allowances)',''),
    (8,'public.erp_ess_me(uuid)','charged_half_days/2.0 days,null::integer minutes,null::bigint amount_satang',
      E'charged_half_days/2.0 days,null::integer minutes,null::bigint amount_satang,decision_note note,\n'
      '          (select btrim(t.name) from public.hr_leave_types t where t.org_id=p_org_id and t.id=type_id) leave_type,null::text claim_no,null::text vendor,null::text document_no'),
    (9,'public.erp_ess_me(uuid)','upper(status::text),null,minutes,null from','upper(status::text),null,minutes,null,decision_note,null,null,null,null from'),
    (10,'public.erp_ess_me(uuid)','null,null,sum(l.amount_satang)::bigint',
      $own$null,null,sum(l.amount_satang)::bigint,case when c.status='rejected' then c.decision_note end,null,c.number,
          (select r.vendor from public.expense_receipts r where r.org_id=c.org_id and r.claim_id=c.id),
          (select r.document_no from public.expense_receipts r where r.org_id=c.org_id and r.claim_id=c.id)$own$),
    (11,'public.erp_ess_me(uuid)','  return result;',
      E'  -- The approver a request sent now would go to: this year''s, or the one private.hr_carry_approver would take over.\n'
      '  return result||jsonb_build_object(''decisions'',private.hr_waiting_for(p_org_id),\n'
      '    ''expense_reviews'',(select coalesce(jsonb_agg(to_jsonb(r)-''numbers''-''matches'' order by r.date,r.amount_satang),''[]'') from private.ess_expense_reviews(p_org_id) r),\n'
      '    ''approver'',(select jsonb_build_object(''assigned'',count(*)>0,''name'',max(nullif(btrim(p.full_name),'''')))\n'
      '      from (select manager_id,year from public.hr_leave_allowances where org_id=p_org_id and employee_id=employee\n'
      '        and year<=extract(year from now() at time zone ''Asia/Bangkok'') order by year desc limit 1) a left join public.profiles p on p.id=a.manager_id\n'
      '      where private.hr_can_approve_for(p_org_id,a.manager_id,''leave'')\n'
      '        and (a.year=extract(year from now() at time zone ''Asia/Bangkok'') or private.hr_can_approve_for(p_org_id,a.manager_id,''expenses''))),\n'
      '    ''leave_types'',(select coalesce(jsonb_agg(jsonb_build_object(''id'',t.id,''name'',btrim(t.name),''own_days'',t.quota_days is not null) order by t.quota_days is null,btrim(t.name),t.id),''[]'')\n'
      '      from public.hr_leave_types t where t.org_id=p_org_id and t.active\n'
      '        and not (t.quota_days is null and (btrim(t.name)=''ลาพักร้อน'' or lower(btrim(t.name)) in (''annual'',''annual leave'')))));'),
    -- The alert opens the page where the request is decided. /hr is closed to most approvers and never showed it.
    (12,'private.notify_hr_request()','link:=case when tg_table_name=''hr_leave_requests'' then ''/hr'' else ''/hr/requests'' end||''?year=''||yr;',
      'link:=case when tg_table_name in (''hr_leave_requests'',''hr_overtime_requests'') then ''/self-service'' else ''/hr/requests?year=''||yr end;'),
    (13,'private.notify_hr_manager_change()',',''/hr'')',E',case when exists(select 1 from public.hr_leave_requests where org_id=new.org_id and employee_id=new.employee_id and year=new.year and status=''pending'')\n'
      '        or exists(select 1 from public.hr_overtime_requests where org_id=new.org_id and employee_id=new.employee_id and year=new.year and status=''pending'') then ''/self-service''\n'
      '      when exists(select 1 from public.expense_claims where org_id=new.org_id and employee=new.employee_id and extract(year from submitted_at at time zone ''Asia/Bangkok'')=new.year and status=''submitted'') then ''/expenses''\n'
      '      else ''/hr/requests?year=''||new.year end)'),
    (14,'public.ai_inbox(uuid,boolean)','when n.link=''/reminders'' then ''/reminders''','when n.link in (''/reminders'',''/self-service'') then n.link'),
    (15,'public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid,uuid,boolean,jsonb)',
      'select claim_id into strict request from public.capture_expense_claim(p_org_id,request,''Employee expense'',p_date,''other'',''Employee self-service'',p_amount);',
      'request:=private.ess_manual_claim(p_org_id,p_date,p_amount,p_expense);'),
    (16,'public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid,uuid,boolean,jsonb)',
      'return jsonb_build_object(''id'',request,''kind'',p_kind,''status'',''PENDING'');',
      E'return jsonb_build_object(''id'',request,''kind'',p_kind,''status'',''PENDING'')\n'
      '    || case when p_kind=''expense'' then jsonb_build_object(''claim_no'','
      '(select number from public.expense_claims where org_id=p_org_id and id=request and employee=auth.uid())) else ''{}''::jsonb end;'),
    (17,'public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid,uuid,boolean,jsonb)',
      E'  case p_kind\n',
      E'  if p_expense is not null and (p_kind<>''expense'' or jsonb_typeof(p_expense)<>''object''\n'
      '    or (p_receipt is not null and p_expense-''reviewed''<>''{}'')) then raise check_violation; end if;\n  case p_kind\n'),
    (18,'private.expense_claim_moved()','  if kind is not null then',
      E'  if kind in (''sent'',''returned'',''withdrawn'') then\n'
      '    insert into private.expense_submission_fences(org_id,employee) values(new.org_id,new.employee)\n'
      '      on conflict(org_id,employee) do update set employee=excluded.employee;\n'
      '  end if;\n  if kind is not null then'),
    -- At read committed check the OCR lines once the transition has locked the draft.
    (19,'public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid,uuid,boolean,jsonb)',receipt_check,''),
    (20,'public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid,uuid,boolean,jsonb)',
      '      perform public.transition_expense_claim(p_org_id,request,''submitted'');',
      E'      perform public.transition_expense_claim(p_org_id,request,''submitted'',p_reviewed=>p_expense->>''reviewed'');\n'
      '      if p_receipt is not null then\n'||receipt_check||'      end if;'),
    -- Existing clients can submit as before unless there is a match. A replay returns before the status update.
    (21,'public.transition_expense_claim(uuid,uuid,public.expense_status,text)',
      'p_note text DEFAULT NULL::text)','p_note text DEFAULT NULL::text, p_reviewed text DEFAULT NULL::text)'),
    -- A new statement after the fence sees competing submissions and the locked claim's actual lines.
    (22,'public.transition_expense_claim(uuid,uuid,public.expense_status,text,text)',
      '    insert into public.activities(org_id,record_type,record_id,owner,type,due_date,body)',
      $guard$    declare
      review record;
      -- Unicode White_Space, including non-breaking spaces even on a C-locale database.
      whitespace constant text:=E' \t\n\r\f\013\u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000';
    begin
      select r.reviewed,r.matches into review from private.ess_expense_reviews(p_org_id,p_claim_id) r
        where (r.date,r.amount_satang)=(select min(spent_on),sum(amount_satang) from public.expense_lines
          where org_id=p_org_id and claim_id=p_claim_id);
      if p_reviewed is distinct from review.reviewed then
        raise exception 'Review the matching expense claims' using errcode='OBE01';
      end if;
      -- Only the claimant's reviewed group counts. Keep receipt punctuation, unlike the broader warning.
      if exists(select from public.expense_receipts e cross join jsonb_to_recordset(review.matches) m(vendor text,document_no text)
        where e.org_id=p_org_id and e.claim_id=p_claim_id
          and nullif(lower(btrim(e.vendor,whitespace)),'')=lower(btrim(m.vendor,whitespace))
          and nullif(btrim(e.document_no,whitespace),'')=btrim(m.document_no,whitespace)) then
        raise exception 'This receipt has already been submitted' using errcode='OBE02';
      end if;
    end;
    insert into public.activities(org_id,record_type,record_id,owner,type,due_date,body)$guard$),
    -- Only the claimant receives the separate-bill review alongside the receipt warning.
    (23,'public.expense_seen_before(uuid,uuid,text,text,date,bigint,text)',
      '    ||case when claim.employee=me and claim.status=''draft'' and r.picture_type is not null',
      $review$    ||case when claim.employee=me and claim.status in ('draft','rejected') and private.expense_posted(p_org_id,p_claim_id)
        then jsonb_build_object('reversal_required',true)
      when claim.employee=me and claim.status in ('draft','rejected') then
      coalesce((select jsonb_build_object('review',to_jsonb(m)) from private.ess_expense_reviews(p_org_id,p_claim_id) m
        where m.date=day and m.amount_satang=total),'{}'::jsonb) else '{}'::jsonb end
    ||case when claim.employee=me and claim.status='draft' and r.picture_type is not null$review$),
    -- Reopening clears decided_at and would hide an outstanding manual reversal from the close.
    (24,'public.transition_expense_claim(uuid,uuid,public.expense_status,text,text)','if claim.status=p_status then return;end if;',
      $posted$if claim.status=p_status then return;end if;
  if p_status in ('draft','submitted','approved') and private.expense_posted(p_org_id,p_claim_id) then
    raise exception 'Reverse the previous posting before changing this claim';
  end if;$posted$),
    -- A current assignment can outlive the manager's role. Check again after locking the claim.
    (25,'public.my_expense_approver(uuid)',
      '(a.year=this_year or private.hr_can_approve(p_org_id,a.manager_id))','private.hr_can_approve_for(p_org_id,a.manager_id,''expenses'')'),
    (26,'public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid,uuid,boolean,jsonb)',
      'and manager_id is not null) then','and private.hr_can_approve_for(p_org_id,manager_id,''expenses'')) then'),
    (27,'public.transition_expense_claim(uuid,uuid,public.expense_status,text,text)',
      'if manager is null then raise exception','if not private.hr_can_approve_for(p_org_id,manager,''expenses'') then raise exception'),
    -- Deciding a pending expense needs an effective expense grant, even if the manager assignment is unchanged.
    (28,'public.transition_expense_claim(uuid,uuid,public.expense_status,text,text)',
      'if claim.employee=actor or manager is distinct from actor then',
      $decide$if claim.employee=actor or manager is distinct from actor or not private.erp_scope_allows(p_org_id,'{expenses}','approve','{}','{}') then$decide$),
    -- Retain 519's expense carry-over, including previously assigned expense-only managers.
    (29,'private.hr_carry_approver(uuid,uuid,integer)','private.hr_can_approve(p_org,l.manager_id)',
      'private.hr_can_approve_for(p_org,l.manager_id,''expenses'')'),
    -- Recheck the locked reporting line after idempotent retries, before inserting any new request.
    (30,'public.hr_submit_leave(uuid,uuid,date,text,date,boolean,uuid)','  if p_type_id is not null then',
      $leave$  if not private.hr_can_approve_for(p_org_id,account.manager_id,'leave') then
    raise exception 'No approver assigned for leave or overtime' using errcode='OBL02';
  end if;
  if p_type_id is not null then$leave$),
    (31,'public.hr_submit_overtime(uuid,uuid,uuid,date,integer,text)','  select * into win from public.hr_overtime_windows',
      $ot$  if not exists(select from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid()
    and year=work_year and private.hr_can_approve_for(p_org_id,manager_id,'leave')) then
    raise exception 'No approver assigned for leave or overtime' using errcode='OBL02';
  end if;
  select * into win from public.hr_overtime_windows$ot$),
    -- Use the same current grant for the list, the command and the restricted status-change trigger.
    (32,'private.hr_request_decision_allowed(uuid,uuid,integer,text)','private.has_module_action(p_org, ''leave'', ''approve'')',
      $approve$private.erp_scope_allows(p_org,'{leave}','approve','{}','{}')$approve$),
    (33,'public.hr_transition_leave(uuid,uuid,text,text)','request.employee_id=actor or account.manager_id<>actor',
      'request.employee_id=actor or (account.manager_id is not null and not private.hr_request_decision_allowed(p_org_id,request.employee_id,request.year,p_status))'),
    (34,'public.hr_transition_request(uuid,text,uuid,text,text)','if employee=actor or manager<>actor',
      $ot$if employee=actor or manager<>actor
      or (p_kind='overtime' and manager is not null and not private.hr_request_decision_allowed(p_org_id,employee,request_year,p_status))$ot$)
  ) v(n,fn,was,becomes) order by n loop
    body:=pg_get_functiondef(f.fn::regprocedure);
    if (length(body)-length(replace(body,f.was,'')))<>length(f.was) then raise exception '% changed: expected one "%"',f.fn,f.was; end if;
    execute replace(body,f.was,f.becomes);
  end loop;
end $$;
drop function public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid);
drop function public.transition_expense_claim(uuid,uuid,public.expense_status,text);

revoke all on function private.hr_can_approve(uuid,uuid),private.hr_sole_admin(uuid),private.hr_waiting_for(uuid),
  public.hr_set_leave_quota(uuid,uuid,integer,integer),public.hr_leave_quotas(uuid,integer),public.hr_set_leave_type(uuid,text,integer),
  public.transition_expense_claim(uuid,uuid,public.expense_status,text,text),
  public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid,uuid,boolean,jsonb) from public,anon,authenticated,service_role;
grant execute on function public.hr_set_leave_quota(uuid,uuid,integer,integer),public.hr_leave_quotas(uuid,integer),public.hr_set_leave_type(uuid,text,integer),
  public.transition_expense_claim(uuid,uuid,public.expense_status,text,text),
  public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid,uuid,boolean,jsonb) to authenticated;
notify pgrst,'reload schema';
