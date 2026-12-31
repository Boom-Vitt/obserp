-- planner_read listed scopes only from the caller's own site bindings, so an owner or admin without a
-- binding (org-wide under private.erp_scope_allows since 20261231006400) saw no branch or team and could
-- not plan. List every workspace site and team the scope check allows instead. A bound role still gets
-- exactly the pairs its signed bindings cover; planner_save and planner_allows are unchanged.
create or replace function public.planner_read(p_org uuid,p_id uuid default null)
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
      select s.site_code site,d.department_code team,s.name site_name,d.name team_name,
        private.erp_scope_allows(p_org,'{planner}','create',array[s.site_code],array[d.department_code]) as can_create,
        private.erp_scope_allows(p_org,'{planner}','edit',array[s.site_code],array[d.department_code]) as can_edit
      from public.org_sites s join public.hospital_department_catalog d on d.org_id=s.org_id
      where s.org_id=p_org
        and private.erp_scope_allows(p_org,'{planner}','access',array[s.site_code],array[d.department_code])
   ) x),'[]'::jsonb),
   'people',coalesce((select jsonb_agg(to_jsonb(x) order by site,team,name,person) from private.planner_people(p_org) x),'[]'::jsonb),
   'plans',coalesce((select jsonb_agg(jsonb_build_object('id',p.id,'title',p.title) order by p.title,p.id)
     from private.executive_plans p where p.org_id=p_org and private.planner_allows(p,'access')),'[]'::jsonb)
 );
end $$;
