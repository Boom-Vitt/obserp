-- An explicit operating view only narrows the reader's existing visibility.
-- No selection (including an automatically offered sole site) changes no grants.
-- Resolve each saved choice against live assignments. The unbound leadership
-- roles mirror erpcore.roleGrantsSQL. No client header supplies authority.
create function private.selected_site_views() returns jsonb
language sql stable security definer set search_path='' as $$
  select coalesce(jsonb_object_agg(c.org_id::text,c.site_code),'{}'::jsonb)
    from private.operating_site_choices c
    where c.user_id=(select auth.uid()) and c.site_code is not null
      and private.is_org_member(c.org_id)
      and exists (
        select from public.user_roles u left join public.staff_role_bindings b using(org_id,user_id,role_key)
        join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
        where u.org_id=c.org_id and u.user_id=c.user_id and
          ((b.active and c.site_code=any(b.site_codes)) or
           (b.role_key is null and u.role_key in ('owner','admin','grp_cfo'))))
$$;
revoke all on function private.selected_site_views() from public,anon,service_role;
grant execute on function private.selected_site_views() to authenticated;

create function private.bind_workspace_site() returns trigger language plpgsql
security definer set search_path='' as $$
begin
  if tg_op='INSERT' then
    if auth.uid() is not null then new.site_code:=private.memory_site(new.org_id); end if;
  elsif new.site_code is distinct from old.site_code then
    raise insufficient_privilege;
  end if;
  return new;
end $$;
revoke all on function private.bind_workspace_site() from public,anon,authenticated,service_role;

-- A quote number encodes the statutory branch. The operating site may be
-- alphanumeric or have no separate tax registration. Preserve both values.
alter table public.quotes add column site_code text,
  add foreign key(org_id,site_code) references public.org_sites(org_id,site_code);
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values ('quotes','site_code','internal','metadata',false);
create index quotes_workspace_site on public.quotes(org_id,site_code);
create trigger bind_workspace_site before insert or update of site_code on public.quotes
  for each row execute function private.bind_workspace_site();

-- Evaluate the map once per statement, before counting, sorting and paging.
-- Keep shared catalog records visible. Site-less invoices are part of the
-- consolidated view only. A counterparty's own tax code is not our branch.
do $$
declare rec record;
begin
  for rec in select * from (values
    ('clients','coalesce(site_code,home_branch)',true),
    ('deals','coalesce(site_code,home_branch)',true),
    ('contacts','home_branch',true),
    ('vendors','coalesce(operating_site_code,home_branch)',true),
    ('products','coalesce(operating_site_code,home_branch)',true),
    ('invoices','coalesce(operating_site_code,branch_code)',false),
    ('projects','home_branch',true),
    ('hr_ssf_employees','home_branch',true),
    ('payroll_pay_setups','home_branch',true),
    ('payroll_runs','home_branch',true),
    ('hr_ssf_policies','branch_code',true),
    ('department_budgets','site_code',true),
    ('purchase_requisitions','budget_line',true),
    ('purchase_orders','branch_code',true),
    ('purchase_withholdings','branch_code',true),
    ('vendor_payment_runs','branch_code',true),
    ('quotes','coalesce(site_code,branch_code)',true),
    ('expense_claims','branch_code',true),
    ('costs','home_branch',true),
    ('subscriptions','home_branch',true),
    ('credit_notes','branch_code',true),
    ('journal_entries','home_branch',true),
    ('payments','home_branch',true),
    ('payment_claims','home_branch',true),
    ('payment_slips','home_branch',true),
    ('bank_statements','home_branch',true),
    ('bank_accounts','home_branch',true),
    ('bank_lines','home_branch',true),
    ('stock_documents','branch_code',true),
    ('clinic_rooms','site_code',true),
    ('hospital_his_charge_queue','branch_code',true),
    ('hospital_longstay_contracts','branch_code',true),
    ('hospital_mixed_vat_periods','branch_code',true),
    ('inbox_threads','site_code',true)
  ) as views(tbl,col,shared) loop
    execute format('create policy operating_view on public.%I as restrictive for select to authenticated
      using (((select private.selected_site_views())->>org_id::text) is null
        or (%s and %s is null)
        or %s=((select private.selected_site_views())->>org_id::text))',
      rec.tbl,case when rec.shared then 'true' else 'false' end,rec.col,rec.col);
  end loop;
end $$;

-- Security-definer directories and workflow dashboards must apply the same
-- view before the original eligibility, limit and aggregate logic.
create or replace function private.inventory_warehouse_visible(p_org uuid, p_branch text)
returns boolean language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org)
    and ((private.selected_site_views()->>p_org::text) is null or p_branch=(private.selected_site_views()->>p_org::text))
    and (
    (p_branch is not null and private.erp_scope_allows(p_org,'{inventory}','access',array[p_branch],'{}'))
    or exists(
      select from public.user_roles u
      join public.roles ro on ro.key=u.role_key and (ro.org_id is null or ro.org_id=u.org_id)
      join public.role_permissions v on v.role_key=u.role_key and v.permission_key='inventory:access'
      left join public.staff_role_bindings b on (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)
      where u.org_id=p_org and u.user_id=(select auth.uid()) and b.role_key is null))
$$;

create or replace function public.my_work(p_org_id uuid,p_team boolean) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare selected_site text:=(private.selected_site_views()->>p_org_id::text);
  me uuid:=private.work_caller(p_org_id);
begin
  if me is null then raise exception 'work_forbidden' using errcode='42501'; end if;
  return (with told as materialized (select * from private.work_moved(p_org_id,me)),
    -- Whatever the list may hold, found by an index or by its kind. Only then are the rules asked item by item: in one step, Postgres asks them
    -- about every item the hospital ever finished.
    near as materialized (select i,n.team,t.moved from (select x.id,bool_or(x.team) as team from (
          select unnest(k.ids),true from private.work_kinds(p_org_id) k where p_team and (((k.one).status='queued' and private.work_can_act(k.one,me)) or private.work_can_watch(k.one,me))
          union all select told.id,false from told
          union all select w.id,false from public.work_items w where w.org_id=p_org_id and w.status in ('queued','taken') and (w.assignee=me or w.only_user=me)
          union all select w.id,false from public.work_items w where w.org_id=p_org_id and w.done_by=me and w.done_at>now()-interval '5 minutes') x(id,team) group by x.id) n
        join public.work_items i on i.id=n.id
        and (selected_site is null or i.site_code=selected_site) join public.workflow_cases c on c.id=i.case_id and not c.is_test left join told t on t.id=i.id),
    found as (select i as item,coalesce(me in ((i).assignee,(i).only_user),false) as mine,false as gone,moved,null::timestamptz as undo_until from near
        where (i).status in ('queued','taken') and (team or (((i).assignee=me or (i).only_user=me) and private.work_can_act(i,me)) or (moved is not null and private.work_eligible(i,me)))
      -- Finished by the caller a moment ago, or by whoever got it from them.
      union all select i,false,false,moved,u.until from near cross join lateral (select case when (i).done_by=me then private.work_undo_until(i,me) end as until) u
        where (i).status='done' and ((moved is not null and not (i).superseded and private.work_eligible(i,me)) or u.until is not null)
      union all select i,false,false,moved,null from near where (i).status='withdrawn' and moved is not null and private.work_eligible(i,me)
      -- Work cancelled under the caller, until they confirm it.
      union all select i,true,true,null,null from public.work_items i where i.tell_user=me and i.org_id=p_org_id
        and (selected_site is null or i.site_code=selected_site) and private.work_eligible(i,me)),
    q as (select * from found order by gone desc,moved is not null desc,mine desc,(item).due_at nulls last limit 200)
    select coalesce(jsonb_agg(private.work_item_json(q.item,me)||jsonb_build_object('handover',private.work_handover(q.item),'moved',q.moved,'undo_until',q.undo_until,
        'supervisor',case when q.undo_until is not null then private.work_supervisor_role(q.item) end,'cancelled',case when q.gone then
        (select jsonb_build_object('name',(select nullif(btrim(full_name),'') from public.profiles where id=c.closed_by),'at',c.closed_at,'reason',c.cancel_reason)
          from public.workflow_cases c where c.id=(q.item).case_id) end)
      order by q.gone desc,q.moved is not null desc,q.mine desc,(q.item).due_at nulls last,(q.item).created_at,(q.item).id),'[]') from q);
end $$;

create or replace function public.team_work(p_org_id uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare selected_site text:=(private.selected_site_views()->>p_org_id::text);
  me uuid:=private.work_caller(p_org_id);
begin
  if me is null then raise exception 'work_forbidden' using errcode='42501'; end if;
  return (select coalesce(jsonb_agg(private.work_team_json(q.item,me) order by (q.item).due_at nulls last,(q.item).id),'[]')
    from (select i as item from public.work_items i
      where (selected_site is null or i.site_code=selected_site)
        and i.id in (select unnest(k.ids) from private.work_kinds(p_org_id) k where private.work_can_pass(k.one,me)) order by i.due_at nulls last,i.id limit 500) q);
end $$;

create or replace function public.start_options(p_org_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare selected_site text:=(private.selected_site_views()->>p_org_id::text);
  me uuid:=private.work_caller(p_org_id);
begin
  if me is null then raise exception 'work_forbidden' using errcode='42501'; end if;
  perform private.workflow_ensure(p_org_id);
  return (with live as (
      select d.key,d.name_th,d.name_en,d.paused,d.paused_reason,v.definition,
        array(select s.site_code from public.org_sites s where s.org_id=p_org_id
        and (selected_site is null or s.site_code=selected_site)
          and exists(select 1 from unnest(private.workflow_starters(v.definition)) r where private.work_role_at(p_org_id,me,r,s.site_code))) as sites
      from public.workflow_definitions d join public.workflow_versions v on v.org_id=d.org_id and v.id=d.live_version_id
      where d.org_id=p_org_id and v.definition->>'trigger'='manual'
    ), mine as (
      select * from live where cardinality(sites)>0 or (not exists(select 1 from public.org_sites where org_id=p_org_id)
        and exists(select 1 from unnest(private.workflow_starters(definition)) r where private.work_role_at(p_org_id,me,r,null)))
    )
    select jsonb_build_object(
      'workflows',(select coalesce(jsonb_agg(jsonb_build_object('key',key,'name_th',name_th,'name_en',name_en,'facts',definition->'facts') order by name_en,key),'[]') from mine where not paused),
      'sites',(select coalesce(jsonb_agg(jsonb_build_object('site_code',s.site_code,'name',s.name) order by s.name,s.site_code),'[]')
        from public.org_sites s where s.org_id=p_org_id and exists(select 1 from mine where not paused and s.site_code=any(mine.sites))),
      'paused',(select coalesce(jsonb_agg(jsonb_build_object('key',key,'name_th',name_th,'name_en',name_en,'reason',paused_reason) order by name_en,key),'[]') from mine where paused),
      -- More open cases than fit on a phone, for whoever has only a few of them as work: yes or no, never which.
      'many_cases',(select count(*)>3 from (select 1 from mine m join public.workflow_cases c on c.org_id=p_org_id and c.key=m.key and c.status='open' and not c.is_test
        and (c.site_code is null or c.site_code=any(m.sites)) limit 4) x),
      -- Whether the list of a team can hold anything for them.
      'leads',exists(select 1 from unnest(array['owner','admin']||array(select distinct s->>'escalate_role' from live cross join jsonb_array_elements(live.definition->'steps') s)) r
        where private.work_role_at(p_org_id,me,r,null))));
end $$;

create or replace function public.my_cases(p_org_id uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare selected_site text:=(private.selected_site_views()->>p_org_id::text);
  me uuid:=private.work_caller(p_org_id);
begin
  if me is null then raise exception 'work_forbidden' using errcode='42501'; end if;
  return (with open as materialized (select * from public.workflow_cases where org_id=p_org_id and not is_test and subject_id is null
        and (selected_site is null or site_code=selected_site)
      -- A recent release can also supply a case code to the ward when no supervisor is assigned.
      and (status='open' or (status='done' and closed_at>now()-interval '1 day'))),
    -- The finished steps this person may reverse: who may is asked once for all that look alike, whether it still can be for each that is left.
    fin as materialized (select i,o.version_id from open o join public.work_items i on i.org_id=p_org_id and i.case_id=o.id and i.status='done' and i.outcome is not null and i.role_key is not null
      and (not i.superseded or i.superseded_by=i.id) and (o.status='open' or i.step_key='release')),
    may as materialized (select ids,private.work_head(one,me) or private.work_eligible(one,me) as numbered from (select array_agg((i).id) as ids,(array_agg(i))[1] as one from fin
        group by version_id,(i).step_key,(i).role_key,(i).site_code,(i).not_user,(i).triage,(i).due_at<=(i).done_at,(i).done_by=me) k
      where private.work_can_reverse(one,me) and not private.work_reverses_own(one,me)),
    back as materialized (select (f.i).case_id,bool_or(m.numbered) as numbered,jsonb_agg(jsonb_build_object('id',(f.i).id,'attempt',(f.i).attempt,'step_key',(f.i).step_key,'step_th',s.step->>'name_th','step_en',s.step->>'name_en',
          'name',(select nullif(btrim(full_name),'') from public.profiles where id=(f.i).done_by),'at',(f.i).done_at) order by (f.i).done_at desc,(f.i).id) as steps
      from may m cross join lateral unnest(m.ids) x(id) join fin f on (f.i).id=x.id cross join lateral (select private.workflow_step((f.i).case_id,(f.i).step_key) as step) s
      where private.work_reverse_refusal(f.i) is null group by (f.i).case_id),
    rights as materialized (select *,private.case_rights(p_org_id,version_id,site_code,opened_by,me) as base from (select distinct version_id,site_code,opened_by from open where status='open') x),
    receipts as materialized (select o.id from open o join fin f on (f.i).case_id=o.id
      where o.status='done' and o.key='discharge' and not o.restarted and (f.i).step_key='release'
        and me in (o.opened_by,(f.i).done_by) and private.work_role_at(p_org_id,me,(f.i).origin_role_key,o.site_code)
        and not exists(select 1 from private.work_supervisors(f.i) s where private.work_head(f.i,s))
        and private.work_reverse_refusal(f.i) is null),
    kinds as materialized (select * from private.work_kinds(p_org_id)),
    came as materialized (select i.case_id from public.work_items i where i.id in (select unnest(k.ids) from kinds k where private.work_escalated(k.one,me))),
    missing as (select i.case_id,array_agg(i.id) as ids from public.work_items i where i.id in (
      select unnest(k.ids) from kinds k where (k.one).status='queued' and not exists(
        select 1 from private.work_people(p_org_id,array[(k.one).role_key],(k.one).site_code,(k.one).only_user,(k.one).not_user)))
      group by i.case_id),
    mine as (select o.*,h.held,private.case_progress(p_org_id,o.id) as progress from open o left join rights r on o.status='open' and r.version_id=o.version_id
      and r.site_code is not distinct from o.site_code and r.opened_by is not distinct from o.opened_by
      cross join lateral (select coalesce(r.base,'{}')||case when o.id in (select case_id from came) then array['admin'] end
        ||case when o.id in (select id from receipts) then array['receipt'] end as held) h where h.held<>'{}' or o.id in (select case_id from back)),
    judged as (select m.*,case when status='open' then private.case_refusal(held,progress) else 'work_changed' end as refusal from mine m),
    shown as (select j.*,b.steps,b.numbered from (select *,refusal is null or 'head'=any(held) or 'receipt'=any(held) or ('team'=any(held) and opened_by=me) as listed from judged) j left join back b on b.case_id=j.id
      where j.listed or b.case_id is not null order by j.status='open' desc,j.opened_at desc,j.id limit 500)
    select jsonb_build_object('cases',coalesce(jsonb_agg(jsonb_build_object('id',s.id,'reference',case when s.listed or s.numbered then s.reference end,'workflow_th',d.name_th,'workflow_en',d.name_en,
        'site_code',s.site_code,'site_name',(select name from public.org_sites o where o.org_id=p_org_id and o.site_code=s.site_code),'opened_at',s.opened_at,'opened_by_name',(select nullif(btrim(full_name),'') from public.profiles where id=s.opened_by),
        'progress',s.progress,'held',(select count(distinct assignee) from public.work_items where org_id=p_org_id and case_id=s.id and status='taken'),
        'needs_staff',case when m.ids is not null and s.status='open' and s.listed and s.held && array['head','team'] then private.case_needs_staff(p_org_id,s.id,m.ids) else '[]'::jsonb end,
        'refusal',s.refusal,'closed_at',s.closed_at,'reversible',coalesce(s.steps,'[]')) order by s.status='open' desc,s.opened_at desc,s.id),'[]'))
      from shown s join public.workflow_definitions d on d.org_id=p_org_id and d.key=s.key left join missing m on m.case_id=s.id);
end $$;

create or replace function public.workflow_live(p_org_id uuid,p_key text) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare selected_site text:=(private.selected_site_views()->>p_org_id::text);
  me uuid:=private.workflow_caller(p_org_id,'access'); v public.workflow_versions;
begin
  select l.* into v from public.workflow_definitions d cross join private.workflow_current(d.org_id,d.key) c
    join public.workflow_versions l on l.org_id=d.org_id and l.id=coalesce(d.live_version_id,c.id) where d.org_id=p_org_id and d.key=p_key;
  if v.id is null then raise exception 'work_not_found' using errcode='P0002'; end if;
  return (with open as materialized (select i as item,i.step_key,i.status,i.created_at,i.due_at,i.triage,i.problem_reason,coalesce(i.due_at<=now(),false) as late
      from public.workflow_cases c join public.work_items i on i.org_id=c.org_id and i.case_id=c.id and i.status in ('queued','taken')
      where c.org_id=p_org_id and c.key=p_key and c.status='open' and not c.is_test
        and (selected_site is null or c.site_code=selected_site)),
    -- Work of an older version may be at a step the live version no longer has.
    steps as (select key,min(n) as n from (select x->>'key' as key,n from jsonb_array_elements(v.definition->'steps') with ordinality s(x,n)
      union all select step_key,null from open) k group by key)
    select jsonb_build_object(
      'cases_open',(select count(*) from public.workflow_cases where org_id=p_org_id and key=p_key and status='open' and not is_test
        and (selected_site is null or site_code=selected_site)),
      'steps',(select coalesce(jsonb_agg(jsonb_build_object('key',s.key,'queued',t.queued,'taken',t.taken,'late',t.late,'triage',t.triage,
          'problem',t.problem,'oldest_at',t.oldest) order by s.n nulls last,s.key),'[]')
        from steps s cross join lateral (select count(*) filter(where status='queued') as queued,count(*) filter(where status='taken') as taken,
          count(*) filter(where late) as late,count(*) filter(where triage) as triage,count(problem_reason) as problem,min(created_at) as oldest
          from open where step_key=s.key) t),
      'stuck',(select coalesce(jsonb_agg((private.work_item_json(q.item,me)-array['reference','case_id','can_pass','attempt'])||'{"assignee_name":null,"link":null}'
          order by q.triage desc,q.due_at,q.created_at),'[]')
        from (select * from open where late or triage or problem_reason is not null order by triage desc,due_at,created_at limit 200) q)));
end $$;

create or replace function public.workflow_metrics(p_org_id uuid,p_key text,p_from date,p_to date) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare selected_site text:=(private.selected_site_views()->>p_org_id::text);
  v public.workflow_versions;
  since constant timestamptz:=p_from::timestamp at time zone 'Asia/Bangkok'; until constant timestamptz:=(p_to+1)::timestamp at time zone 'Asia/Bangkok';
begin
  perform private.workflow_caller(p_org_id,'access');
  select l.* into v from public.workflow_definitions d cross join private.workflow_current(d.org_id,d.key) c
    join public.workflow_versions l on l.org_id=d.org_id and l.id=coalesce(d.live_version_id,c.id) where d.org_id=p_org_id and d.key=p_key;
  if v.id is null then raise exception 'work_not_found' using errcode='P0002'; end if;
  return (with hit as materialized (select e.work_item_id,e.kind,e.from_status,i.step_key,
        -- Where the work came back to: the step a result sent it to, or the team a problem was returned to.
        case when e.kind='done' then e.detail->>'goto' when e.kind='returned' then i.step_key end as back_to
      from public.work_item_events e join public.work_items i on i.org_id=e.org_id and i.id=e.work_item_id
      join public.workflow_cases c on c.org_id=i.org_id and c.id=i.case_id and c.key=p_key and not c.is_test and c.status<>'cancelled'
      where e.org_id=p_org_id and e.at>=since and e.at<until
        and (selected_site is null or c.site_code=selected_site)
        -- A Done that was undone does not count, only the last one; nor does the work it had started.
        and i.status<>'withdrawn' and (e.kind<>'done' or (i.status='done' and not exists(select 1 from public.work_item_events l where l.org_id=e.org_id and l.work_item_id=e.work_item_id and l.kind='done' and l.seq>e.seq)))),
    -- A notice is done the moment it is sent (no earlier status), so it is not a sample.
    span as (select h.work_item_id,h.step_key,e.to_status,
        lead(e.at) over(partition by e.work_item_id order by e.seq)-e.at as lasted
      from hit h join public.work_item_events e on e.org_id=p_org_id and e.work_item_id=h.work_item_id where h.kind='done' and h.from_status is not null),
    item as (select step_key,extract(epoch from sum(lasted) filter(where to_status='queued'))/60 as wait,
        extract(epoch from sum(lasted) filter(where to_status='taken'))/60 as touch from span group by work_item_id,step_key),
    sample as (select step_key as key,count(*) as n,percentile_cont(0.5) within group(order by wait) as wait,
        percentile_cont(0.5) within group(order by touch) as touch from item group by step_key),
    counted as (select key,count(*) filter(where what='back') as returned,count(*) filter(where what='late') as late
      from (select back_to as key,'back' as what from hit where back_to is not null union all select step_key,'late' from hit where kind='late') x group by key),
    steps as (select key,min(n) as n from (select x->>'key' as key,n from jsonb_array_elements(v.definition->'steps') with ordinality s(x,n) where x->>'block'='task'
      union all select key,null from sample union all select key,null from counted) k group by key),
    finished as (select extract(epoch from closed_at-opened_at)/60 as minutes from public.workflow_cases
      where org_id=p_org_id and key=p_key and status='done' and not is_test and closed_at>=since and closed_at<until
        and (selected_site is null or site_code=selected_site))
    select jsonb_build_object('cases_done',(select count(*) from finished),
      'cases_cancelled',(select count(*) from public.workflow_cases where org_id=p_org_id and key=p_key and status='cancelled' and not is_test and closed_at>=since and closed_at<until
        and (selected_site is null or site_code=selected_site)),
      'case_minutes_median',(select round(percentile_cont(0.5) within group(order by minutes)::numeric,1) from finished),
      'steps',(select coalesce(jsonb_agg(jsonb_build_object('key',s.key,'samples',coalesce(m.n,0),'wait_minutes_median',round(m.wait::numeric,1),
          'touch_minutes_median',round(m.touch::numeric,1),'returned',coalesce(k.returned,0),'late',coalesce(k.late,0)) order by s.n nulls last,s.key),'[]')
        from steps s left join sample m on m.key=s.key left join counted k on k.key=s.key)));
end $$;

create or replace function public.workflow_today(p_org_id uuid) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare selected_site text:=(private.selected_site_views()->>p_org_id::text);
  me uuid:=auth.uid(); leads boolean; everywhere boolean; mine text[];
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
        and (selected_site is null or site_code=selected_site)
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
        where a.org_id=p_org_id and a.manager_id=me and a.employee_id<>me
          and (selected_site is null or c.branch_code=selected_site)),
      'workflows',(select coalesce(jsonb_agg(jsonb_build_object('key',f.key,'name_th',f.name_th,'name_en',f.name_en,'status',f.status,
          'cases_open',case when f.status<>'not_in_use' then coalesce(b.cases_open,0) end,'cases_late',case when f.status<>'not_in_use' then coalesce(b.cases_late,0) end,
          'late_minutes',b.late_minutes,'sites',b.sites) order by f.name_en,f.key),'[]')
        from flow f cross join lateral (select sum(cases_open) as cases_open,sum(cases_late) as cases_late,max(late_minutes) as late_minutes,
          coalesce(jsonb_agg(doc order by branch.late_minutes desc nulls last,cases_open desc,name),'[]') as sites from branch where branch.key=f.key) b)));
end $$;
