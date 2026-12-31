-- Today, for people who lead: how many cases are open, where they wait and how late they are, per branch they may see, and
-- how many claims wait for their own decision. Contract: "Today" in docs/plans/workflow-engine-spec.md. Figures only: no case
-- number, id or fact, and nobody's name. Also who decides a claim, shown before it is sent.

create function public.workflow_today(p_org_id uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare me uuid:=auth.uid(); leads boolean; everywhere boolean; mine text[];
begin
  select count(*)>0,coalesce(bool_or(b.role_key is null and u.role_key in ('owner','admin')),false),coalesce(array_agg(s) filter(where s is not null),'{}')
    into leads,everywhere,mine
    from public.user_roles u left join public.staff_role_bindings b using(org_id,user_id,role_key) left join lateral unnest(b.site_codes) s on true
    where u.org_id=p_org_id and u.user_id=me and (b.role_key is null or b.active)
      -- The executives of private.exec_read_orgs, and those who run the workspace.
      and u.role_key in ('owner','admin','grp_exec','grp_cfo','site_exec');
  if not (leads and private.session_assurance_allowed() and private.is_org_member(p_org_id)) then
    raise exception 'work_forbidden' using errcode='42501';
  end if;
  return (with flow as (select t.key,coalesce(d.name_th,t.name_th) as name_th,coalesce(d.name_en,t.name_en) as name_en,
        case when d.live_version_id is null then 'not_in_use' when d.paused then 'paused' else 'live' end as status
      from private.workflow_templates() t left join public.workflow_definitions d on d.org_id=p_org_id and d.key=t.key where t.key<>'expense_approval'),
    place as (select f.key,s.site_code,s.name from flow f cross join (
        select site_code,name from public.org_sites where org_id=p_org_id and (everywhere or site_code=any(mine))
        union all select null,null where not exists(select 1 from public.org_sites where org_id=p_org_id)) s where f.status<>'not_in_use'),
    ward as materialized (select c.id,c.key,c.site_code,c.version_id from public.workflow_cases c join place p on p.key=c.key and p.site_code is not distinct from c.site_code
      where c.org_id=p_org_id and c.status='open' and not c.is_test),
    step as (select v.id as version_id,s->>'key' as key,s->>'name_th' as name_th,s->>'name_en' as name_en
      from public.workflow_versions v cross join jsonb_array_elements(v.definition->'steps') s
      where v.org_id=p_org_id and v.id in (select version_id from ward)),
    item as materialized (select c.id as case_id,c.key,c.site_code,i.step_key,i.role_key,i.status,i.triage,i.problem_reason,s.name_th,s.name_en,r.name_th as role_th,r.name_en as role_en,
        case when i.due_at<=now() then floor(extract(epoch from now()-i.due_at)/60)::integer end as late
      from ward c join public.work_items i on i.org_id=p_org_id and i.case_id=c.id and i.status in ('queued','taken')
      left join step s on s.version_id=c.version_id and s.key=i.step_key left join public.roles r on r.key=i.role_key),
    waits as (select key,site_code,step_key,role_key,max(late) as late_minutes,count(*) as n,jsonb_build_object('key',step_key,'name_th',min(name_th),'name_en',min(name_en),
        'role_key',role_key,'role_th',min(role_th),'role_en',min(role_en),'open',count(*),'queued',count(*) filter(where status='queued'),
        'late',count(late),'late_minutes',max(late),
        'no_one',count(*) filter(where status='queued' and triage),'problem',count(problem_reason)) as doc from item group by key,site_code,step_key,role_key),
    branch as (select p.key,p.name,o.n as cases_open,l.n as cases_late,l.late_minutes,jsonb_build_object('site_code',p.site_code,'name',p.name,
        'in_use',exists(select 1 from public.workflow_cases c where c.org_id=p_org_id and c.key=p.key and c.site_code is not distinct from p.site_code and not c.is_test),
        'cases_open',o.n,'cases_late',l.n,'late_minutes',l.late_minutes,
        'steps',(select coalesce(jsonb_agg(w.doc order by w.late_minutes desc nulls last,w.n desc,w.step_key,w.role_key),'[]') from waits w
          where w.key=p.key and w.site_code is not distinct from p.site_code)) as doc
      from place p cross join lateral (select count(*) as n from ward c where c.key=p.key and c.site_code is not distinct from p.site_code) o
        cross join lateral (select count(distinct case_id) as n,max(late) as late_minutes from item i where i.key=p.key and i.site_code is not distinct from p.site_code and late is not null) l)
    select jsonb_build_object(
      'approvals_waiting',(select count(*) from public.hr_leave_allowances a join public.expense_claims c on c.org_id=a.org_id and c.employee=a.employee_id
        and c.status='submitted' and a.year=extract(year from c.submitted_at at time zone 'Asia/Bangkok')
        where a.org_id=p_org_id and a.manager_id=me and a.employee_id<>me),
      'workflows',(select coalesce(jsonb_agg(jsonb_build_object('key',f.key,'name_th',f.name_th,'name_en',f.name_en,'status',f.status,
          'cases_open',case when f.status<>'not_in_use' then coalesce(b.cases_open,0) end,'cases_late',case when f.status<>'not_in_use' then coalesce(b.cases_late,0) end,
          'late_minutes',b.late_minutes,'sites',b.sites) order by f.name_en,f.key),'[]')
        from flow f cross join lateral (select sum(cases_open) as cases_open,sum(cases_late) as cases_late,max(late_minutes) as late_minutes,
          coalesce(jsonb_agg(doc order by branch.late_minutes desc nulls last,cases_open desc,name),'[]') as sites from branch where branch.key=f.key) b)));
end $$;

-- The approver a claim sent now would go to, by the rule of public.transition_expense_claim: this year's row, or else
-- the one private.hr_carry_approver (…519) would take over from the latest earlier year. Without one, ask names up to three
-- people who can set it.
create function public.my_expense_approver(p_org_id uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare this_year integer:=extract(year from now() at time zone 'Asia/Bangkok');
begin
  if not private.session_assurance_allowed() or not private.has_module_action(p_org_id,'expenses','access') then raise insufficient_privilege; end if;
  return (select jsonb_build_object('assigned',count(*)>0,'name',max(nullif(btrim(p.full_name),'')),
      'ask',case when count(*)>0 then '[]'::jsonb else (select coalesce(jsonb_agg(name order by name),'[]') from (select distinct btrim(f.full_name) as name
        from private.hr_approver_setters(p_org_id,auth.uid()) s join public.profiles f on f.id=s where btrim(f.full_name)<>'' order by 1 limit 3) n) end)
    from (select * from public.hr_leave_allowances where org_id=p_org_id and employee_id=auth.uid() and year<=this_year order by year desc limit 1) a
    join public.memberships m on m.org_id=a.org_id and m.user_id=a.manager_id and m.deactivated_at is null
    left join public.profiles p on p.id=a.manager_id
    where a.manager_id<>a.employee_id and (a.year=this_year or private.hr_can_approve(p_org_id,a.manager_id)));
end $$;

revoke all on function public.workflow_today(uuid),public.my_expense_approver(uuid) from public,anon,authenticated,service_role;
grant execute on function public.workflow_today(uuid),public.my_expense_approver(uuid) to authenticated;
notify pgrst,'reload schema';
