-- Who approves for whom, set in the app. The approver of a person's expenses, leave and overtime is the manager on
-- hr_leave_allowances, one row a year, and only seed scripts wrote that table. HR can now set the approver alone
-- (hr_set_leave_allowance with no quota), and a new year starts with the approver of the year before.
-- approver_only marks a row that holds an approver and no leave quota. Leave treats it as no row, so a person whose
-- quota was never set sees and may do exactly what they could before, not "zero days left".

alter table public.hr_leave_allowances add column approver_only boolean not null default false;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('hr_leave_allowances','approver_only','personal','unverified',true) on conflict do nothing;

-- Clients cannot write this table. The carry-over below writes the caller's own row, and the caller holds no HR action.
drop trigger guard_module_action on public.hr_leave_allowances;
create trigger guard_module_action before update or delete on public.hr_leave_allowances
  for each row execute function private.guard_module_action();
create trigger guard_module_insert before insert on public.hr_leave_allowances for each row
  when (not coalesce(new.approver_only and new.employee_id=auth.uid(),false)) execute function private.guard_module_action();

-- An active member whose roles let them open and decide a claim.
create function private.hr_can_approve(p_org uuid,p_user uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships where org_id=p_org and user_id=p_user and deactivated_at is null)
    and (select count(distinct rp.permission_key) from public.user_roles u join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=p_org)
      join public.role_permissions rp on rp.role_key=u.role_key
      where u.org_id=p_org and u.user_id=p_user and rp.permission_key in ('expenses:access','expenses:approve'))=2
$$;

-- The active members whose approver the caller may see and set: the people of their employee directory (HR by branch),
-- and for an owner or admin also members without an employee record.
create function private.hr_approver_people(p_org uuid) returns setof uuid
language sql stable security definer set search_path='' as $$
  with directory as materialized (select id from private.erp_hr_employee_directory(p_org))
  select m.user_id from public.memberships m where m.org_id=p_org and m.deactivated_at is null
    and (exists(select 1 from public.hr_ssf_employees e join directory d on d.id=e.id where e.org_id=p_org and e.member_id=m.user_id)
      or ((select private.is_org_staff(p_org))
        and not exists(select 1 from public.hr_ssf_employees e where e.org_id=p_org and e.member_id=m.user_id)))
$$;

-- Gives a year without a row the approver of the latest earlier year, unless that person can no longer approve.
create function private.hr_carry_approver(p_org uuid,p_employee uuid,p_year integer) returns void
language plpgsql security definer set search_path='' as $$
declare manager uuid;
begin
  insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days,approver_only)
    select p_org,p_employee,p_year,l.manager_id,0,true
    from (select a.manager_id from public.hr_leave_allowances a where a.org_id=p_org and a.employee_id=p_employee and a.year<p_year
      order by a.year desc limit 1) l
    where private.hr_can_approve(p_org,l.manager_id)
    on conflict(org_id,employee_id,year) do nothing returning manager_id into manager;
  if manager is not null then
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(p_org,auth.uid(),'hr_leave_allowance',p_employee,'updated','Carried the approver over from an earlier year',
        jsonb_build_object('year',p_year,'approver',manager));
  end if;
end $$;

-- As 20261126143500, and with no quota it sets the approver alone: HR may do that too, and the leave quota stays.
create or replace function public.hr_set_leave_allowance(p_org_id uuid,p_employee_id uuid,p_year integer,p_manager_id uuid,p_quota_days integer)
returns void language plpgsql security definer set search_path='' as $$
declare account public.hr_leave_allowances; manager uuid; created boolean;
begin
  if not private.hr_access(p_org_id) or not (case when p_quota_days is null
    then p_employee_id in (select private.hr_approver_people(p_org_id)) else private.is_org_staff(p_org_id) end) then raise exception 'HR administrator access required'; end if;
  manager:=coalesce(p_manager_id,private.org_default_approver(p_org_id,p_employee_id));
  if manager is null then raise exception 'Choose a manager or assign a reporting line in the org chart'; end if;
  if exists(select 1 from public.memberships where org_id=p_org_id and user_id=manager and deactivated_at is not null) then raise exception 'Choose an active leave manager'; end if;
  if p_quota_days is null and not private.hr_can_approve(p_org_id,manager) then raise exception 'Choose someone who can approve expenses'; end if;
  insert into public.hr_leave_allowances(org_id,employee_id,year,manager_id,quota_days,approver_only)
    values(p_org_id,p_employee_id,p_year,manager,0,true) on conflict(org_id,employee_id,year) do nothing;
  created:=found;
  select * into account from public.hr_leave_allowances where org_id=p_org_id and employee_id=p_employee_id and year=p_year for update;
  if not private.hr_access(p_org_id) or not (case when p_quota_days is null
    then p_employee_id in (select private.hr_approver_people(p_org_id)) else private.is_org_staff(p_org_id) end) then raise exception 'HR administrator access required'; end if;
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
      jsonb_build_object('year',p_year,'approver',manager,'previous',case when not created then account.manager_id end));
end;
$$;

-- Who can set a person's approver, for telling that person whom to ask: HR that looks after their branch, or else the owner
-- and admins. The same rule as private.hr_approver_people, read from the other side.
create function private.hr_approver_setters(p_org uuid,p_employee uuid) returns setof uuid
language sql stable security definer set search_path='' as $$
  with hr as (select distinct u.user_id from public.user_roles u join public.staff_role_bindings b using(org_id,user_id,role_key)
      join public.memberships m on m.org_id=u.org_id and m.user_id=u.user_id and m.deactivated_at is null
    where u.org_id=p_org and u.role_key in ('hr','hr_manager') and b.active and u.user_id<>p_employee
      and exists(select 1 from public.role_permissions v where v.role_key=u.role_key and v.permission_key='hr:edit')
      and exists(select 1 from public.hr_ssf_employees e where e.org_id=p_org and e.member_id=p_employee and e.home_branch=any(b.site_codes)))
  select user_id from hr
  union all select user_id from public.memberships where org_id=p_org and role in ('owner','admin') and deactivated_at is null and user_id<>p_employee
    and not exists(select 1 from hr)
$$;

-- Everyone whose approver the caller may set, people without one first, and the members who may be chosen. The approver
-- shown is the one a claim sent now would go to, so it counts the carry-over and leaves out a person who cannot approve.
-- own is the caller, who may not set it (private.hr_sole_admin, …522), and ask then names up to three people who can.
-- branches names what was counted, and elsewhere the colleagues who were not, so that a search can say where they belong.
create function public.hr_approvers(p_org_id uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare other_sets boolean;
begin
  if not private.has_module_action(p_org_id,'hr','edit') then raise insufficient_privilege; end if;
  other_sets:=not private.hr_sole_admin(p_org_id);
  return (with named as materialized (
      select m.user_id as id,coalesce(nullif(btrim(p.full_name),''),nullif(btrim(e.full_name),''),u.email::text) as name,e.home_branch,
        private.hr_can_approve(p_org_id,m.user_id) as can_approve
      from public.memberships m join auth.users u on u.id=m.user_id left join public.profiles p on p.id=m.user_id
        left join lateral (select x.full_name,x.home_branch from public.hr_ssf_employees x where x.org_id=p_org_id and x.member_id=m.user_id
          order by x.termination_date desc nulls first,x.id limit 1) e on true
      where m.org_id=p_org_id and m.deactivated_at is null),
    mine as materialized (select private.hr_approver_people(p_org_id) as id),
    branch as (select b.branch_code as code,b.name,private.in_viewed_branch(p_org_id,b.branch_code)
        and private.erp_scope_allows(p_org_id,'{hr}','access',array[b.branch_code],'{}') as counted
      from public.org_branches b where b.org_id=p_org_id and b.active),
    latest as (select distinct on(employee_id) employee_id,manager_id from public.hr_leave_allowances
      where org_id=p_org_id and year<=extract(year from now() at time zone 'Asia/Bangkok') order by employee_id,year desc)
    select jsonb_build_object(
      'people',(select coalesce(jsonb_agg(jsonb_build_object('id',n.id,'name',n.name,'branch',coalesce((select name from branch where code=n.home_branch),n.home_branch),'approver_id',a.id,'approver_name',a.name,
          'own',other_sets and n.id=auth.uid(),'ask',case when other_sets and n.id=auth.uid() then (select coalesce(jsonb_agg(name order by name),'[]') from (select distinct btrim(f.full_name) as name
            from private.hr_approver_setters(p_org_id,n.id) s join public.profiles f on f.id=s where btrim(f.full_name)<>'' order by 1 limit 3) w) else '[]' end)
          order by a.id is not null,n.name,n.id),'[]')
        from named n left join latest l on l.employee_id=n.id left join named a on a.id=l.manager_id and a.can_approve
        where n.id in (select id from mine)),
      'every_branch',(select coalesce(bool_and(counted),true) from branch),
      'branches',(select coalesce(jsonb_agg(name order by code),'[]') from branch where counted),
      'elsewhere',(select coalesce(jsonb_agg(jsonb_build_object('name',n.name,'branch',(select name from branch where code=n.home_branch)) order by n.name,n.id),'[]')
        from named n where n.id not in (select id from mine)),
      'approvers',(select coalesce(jsonb_agg(jsonb_build_object('id',n.id,'name',n.name) order by n.name,n.id),'[]') from named n where n.can_approve)));
end $$;

-- The other functions change by a line or two each, so each is edited in place; a function that no longer holds the
-- expected text stops the migration.
do $$
declare f record; body text;
begin
  for f in select * from (values
    -- The first claim of a year takes the approver over.
    (1,'public.transition_expense_claim(uuid,uuid,public.expense_status,text)',
      '  select manager_id into manager from public.hr_leave_allowances',
      E'  if p_status=''submitted'' and claim.employee=actor and submission is null then perform private.hr_carry_approver(p_org_id,actor,assignment_year);end if;\n'
      '  select manager_id into manager from public.hr_leave_allowances'),
    (2,'public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid)',
      E'  case p_kind\n    when ''leave'' then',
      E'  perform private.hr_carry_approver(p_org_id,auth.uid(),extract(year from case when p_kind=''expense'' then now() at time zone ''Asia/Bangkok'' else p_date end)::integer);\n'
      '  case p_kind\n    when ''leave'' then'),
    (3,'public.erp_ess_submit(uuid,text,date,integer,integer,bigint,uuid)',
      'and year=extract(year from p_date)::integer) then','and year=extract(year from p_date)::integer and not approver_only) then'),
    -- So does leave. An approver is enough only for a leave type with a quota of its own; any other needs the annual quota.
    (4,'public.hr_submit_leave(uuid,uuid,date,text,date,boolean,uuid)',
      '  select * into account from public.hr_leave_allowances',
      E'  perform private.hr_carry_approver(p_org_id,auth.uid(),leave_year);\n  select * into account from public.hr_leave_allowances'),
    (5,'public.hr_submit_leave(uuid,uuid,date,text,date,boolean,uuid)',
      'if not found then raise exception ''Ask an administrator to set your annual leave allowance''',
      'if not found or (account.approver_only and not exists(select 1 from public.hr_leave_types t where t.org_id=p_org_id and t.id=p_type_id and t.quota_days is not null)) then raise exception ''Ask an administrator to set your annual leave allowance'''),
    (6,'public.erp_ess_me(uuid)','where a.org_id=p_org_id and a.employee_id=employee','where a.org_id=p_org_id and a.employee_id=employee and not a.approver_only'),
    (7,'public.hr_leave_policy_command(uuid,text,jsonb)','if not found or make_date(yr,1,1)>today','if not found or prior.approver_only or make_date(yr,1,1)>today'),
    (8,'public.hr_leave_policy_command(uuid,text,jsonb)','if not found then raise exception ''Set the annual allowance first''',
      'if not found or account.approver_only then raise exception ''Set the annual allowance first''')
  ) v(n,fn,was,becomes) order by n loop
    body:=pg_get_functiondef(f.fn::regprocedure);
    if (length(body)-length(replace(body,f.was,'')))<>length(f.was) then raise exception '% changed: expected one "%"',f.fn,f.was; end if;
    execute replace(body,f.was,f.becomes);
  end loop;
end $$;

revoke all on function private.hr_can_approve(uuid,uuid),private.hr_approver_people(uuid),private.hr_approver_setters(uuid,uuid),private.hr_carry_approver(uuid,uuid,integer),
  public.hr_approvers(uuid) from public,anon,authenticated,service_role;
grant execute on function public.hr_approvers(uuid) to authenticated;
notify pgrst,'reload schema';
