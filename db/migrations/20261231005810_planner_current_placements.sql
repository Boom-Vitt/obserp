-- Saved assignments are also subject to placement changes since the last save.
create or replace function private.planner_allows(p private.executive_plans, action text)
returns boolean language sql stable set search_path='' as $$
 select (p.shared or p.owner_id=auth.uid())
   and private.erp_scope_allows(p.org_id,'{planner}',action,array[p.site],array[p.team])
   and not exists(
     select from jsonb_array_elements(p.steps) s
     where not private.erp_scope_allows(p.org_id,'{planner}',action,array[p.site],array[s->>'team'])
        or not exists(select from private.planner_people(p.org_id) m
          where m.site=p.site and m.team=s->>'team' and m.person::text=s->>'person'))
$$;

-- JSON scalar coercion must never turn a numeric node key into a string edge.
alter table private.executive_plans add constraint executive_plan_graph_key_types check (
 not jsonb_path_exists(steps,'$[*] ? (@.id.type() != "string" || @.person.type() != "string" || @.team.type() != "string")')
 and not jsonb_path_exists(edges,'$[*] ? (@.from.type() != "string" || @.to.type() != "string")')
);
