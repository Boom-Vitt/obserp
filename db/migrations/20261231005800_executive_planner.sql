-- The planner grants describe this surface only. An independently signed binding
-- must cover the site and department together for every row and assignment.
insert into public.permissions(key,name_en,name_th) values
 ('planner:access','View workflow plans','ดูแผนงาน'),('planner:create','Create workflow plans','สร้างแผนงาน'),
 ('planner:edit','Edit workflow plans','แก้ไขแผนงาน');
insert into public.role_permissions(role_key,permission_key)
select r.key,p.key from public.roles r cross join public.permissions p
where p.key like 'planner:%' and (r.key in ('owner','admin','grp_exec','site_exec')
  or (p.key='planner:access' and r.key in ('dept_manager','project_manager','dept_requester')));

create table private.executive_plans (
 id uuid primary key default gen_random_uuid(),
 org_id uuid not null, owner_id uuid not null, site text not null, team text not null,
 shared boolean not null, title text not null check(length(btrim(title)) between 1 and 120),
 steps jsonb not null, edges jsonb not null, revision integer not null default 1,
 foreign key(org_id,owner_id) references public.memberships(org_id,user_id) on delete cascade,
 foreign key(org_id,site) references public.org_sites,
 foreign key(org_id,team) references public.hospital_department_catalog
);
create index executive_plans_scope on private.executive_plans(org_id,site,team);
revoke all on private.executive_plans from public,anon,authenticated,service_role;

create function private.planner_allows(p private.executive_plans, action text)
returns boolean language sql stable set search_path='' as $$
 select (p.shared or p.owner_id=auth.uid())
   and private.erp_scope_allows(p.org_id,'{planner}',action,array[p.site],array[p.team])
   and not exists(select from jsonb_array_elements(p.steps) s
     where not private.erp_scope_allows(p.org_id,'{planner}',action,array[p.site],array[s->>'team']))
$$;

-- A seat supplies the reporting line. A current signed placement supplies the
-- assignable site/team pair. Neither a department label nor a chart edge grants access.
create function private.planner_people(p_org uuid)
returns table(person uuid,name text,site text,team text,manager uuid)
language sql stable set search_path='' as $$
 with people as (
   select distinct b.user_id person,coalesce(nullif(f.full_name,''),p.title) name,
     s.site,d.team,p.id,p.reports_to
   from public.staff_role_bindings b
   join public.memberships m using(org_id,user_id)
   join public.org_positions p using(org_id,user_id)
   left join public.profiles f on f.id=b.user_id
   cross join lateral unnest(b.site_codes) s(site)
   cross join lateral unnest(b.department_codes) d(team)
   where b.org_id=p_org and b.active and m.deactivated_at is null
     and private.erp_scope_allows(p_org,'{planner}','access',array[s.site],array[d.team])
 )
 select p.person,p.name,p.site,p.team,
   (select boss.person from people boss where boss.id=p.reports_to and boss.site=p.site limit 1)
 from people p
$$;
revoke all on function private.planner_allows(private.executive_plans,text),private.planner_people(uuid)
 from public,anon,authenticated,service_role;

create function public.planner_read(p_org uuid,p_id uuid default null)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare result jsonb;
begin
 perform private.require_module_action(p_org,'planner','access');
 if p_id is not null then
   select to_jsonb(p)-'org_id' into result from private.executive_plans p
   where p.org_id=p_org and p.id=p_id and private.planner_allows(p,'access');
   if result is null then raise insufficient_privilege; end if;
   return result;
 end if;
 return jsonb_build_object(
   'self',auth.uid(),
   'scopes',coalesce((select jsonb_agg(to_jsonb(x) order by site,team) from (
      select distinct s.site_code site,d.department_code team,s.name site_name,d.name team_name,
        private.erp_scope_allows(p_org,'{planner}','create',array[s.site_code],array[d.department_code]) as can_create,
        private.erp_scope_allows(p_org,'{planner}','edit',array[s.site_code],array[d.department_code]) as can_edit
      from public.staff_role_bindings b join public.org_sites s on s.org_id=b.org_id and s.site_code=any(b.site_codes)
      join public.hospital_department_catalog d on d.org_id=b.org_id and d.department_code=any(b.department_codes)
      where b.org_id=p_org and b.user_id=auth.uid() and b.active
        and private.erp_scope_allows(p_org,'{planner}','access',array[s.site_code],array[d.department_code])
   ) x),'[]'::jsonb),
   'people',coalesce((select jsonb_agg(to_jsonb(x) order by site,team,name,person) from private.planner_people(p_org) x),'[]'::jsonb),
   'plans',coalesce((select jsonb_agg(jsonb_build_object('id',p.id,'title',p.title) order by p.title,p.id)
     from private.executive_plans p where p.org_id=p_org and private.planner_allows(p,'access')),'[]'::jsonb)
 );
end $$;

create function public.planner_save(p_org uuid,p_id uuid,p_revision integer,p_site text,p_team text,
 p_title text,p_shared boolean,p_steps jsonb,p_edges jsonb)
returns jsonb language plpgsql security definer set search_path='' as $$
declare previous private.executive_plans; plan private.executive_plans; action text;
begin
 action := case when p_id is null then 'create' else 'edit' end;
 perform private.require_module_action(p_org,'planner',action);
 if not private.erp_scope_allows(p_org,'{planner}',action,array[p_site],array[p_team]) then raise insufficient_privilege; end if;
 if p_id is not null then
   select * into previous from private.executive_plans where id=p_id and org_id=p_org for update;
   if not found or not private.planner_allows(previous,action) then raise insufficient_privilege; end if;
   if previous.revision is distinct from p_revision then raise serialization_failure; end if;
   if (previous.site,previous.team,previous.shared) is distinct from (p_site,p_team,p_shared) then raise check_violation; end if;
 elsif p_revision is distinct from 0 then raise check_violation;
 end if;
 if jsonb_typeof(p_steps) is distinct from 'array' or jsonb_typeof(p_edges) is distinct from 'array'
   or jsonb_array_length(p_steps) not between 1 and 80 or jsonb_array_length(p_edges)>320
   or exists(select from jsonb_array_elements(p_steps) s where jsonb_typeof(s)<>'object'
     or not (s ?& array['id','title','person','team']) or s-array['id','title','person','team']<>'{}'
     or coalesce(s->>'id','') !~ '^[A-Za-z0-9_-]{1,64}$' or jsonb_typeof(s->'title')<>'string'
     or length(btrim(s->>'title')) not between 1 and 120)
   or (select count(distinct s->>'id') from jsonb_array_elements(p_steps) s)<>jsonb_array_length(p_steps)
 then raise check_violation; end if;
 -- Edges follow the displayed step order, making cycles and self-links impossible.
 if exists(select from jsonb_array_elements(p_edges) e
   where jsonb_typeof(e)<>'object' or e-array['from','to']<>'{}' or not exists (
     select from jsonb_array_elements(p_steps) with ordinality a(s,n),
                 jsonb_array_elements(p_steps) with ordinality b(s,n)
     where a.s->>'id'=e->>'from' and b.s->>'id'=e->>'to' and a.n<b.n))
   or (select count(distinct e) from jsonb_array_elements(p_edges) e)<>jsonb_array_length(p_edges)
 then raise check_violation; end if;
 if exists(select from jsonb_array_elements(p_steps) s where
   not private.erp_scope_allows(p_org,'{planner}',action,array[p_site],array[s->>'team'])
   or not exists(select from private.planner_people(p_org) m
     where m.site=p_site and m.team=s->>'team' and m.person::text=s->>'person'))
 then raise insufficient_privilege; end if;
 if p_id is null then
   insert into private.executive_plans(org_id,owner_id,site,team,title,shared,steps,edges)
   values(p_org,auth.uid(),p_site,p_team,btrim(p_title),p_shared,p_steps,p_edges) returning * into plan;
 else
   update private.executive_plans set title=btrim(p_title),steps=p_steps,edges=p_edges,revision=revision+1
   where org_id=p_org and id=p_id returning * into plan;
 end if;
 return to_jsonb(plan)-'org_id';
end $$;
revoke all on function public.planner_read(uuid,uuid),public.planner_save(uuid,uuid,integer,text,text,text,boolean,jsonb,jsonb)
 from public,anon,service_role;
grant execute on function public.planner_read(uuid,uuid),public.planner_save(uuid,uuid,integer,text,text,text,boolean,jsonb,jsonb)
 to authenticated;
