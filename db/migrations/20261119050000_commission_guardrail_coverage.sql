-- Commission plan rows retain their existing finance authority and command-only writes.
insert into private.guardrail_table_rules values
 ('public','commission_plan_members','module','{finance}','{finance}','Finance module plus existing commission authority and command-only writes'),
 ('public','commission_plan_excluded_products','module','{finance}','{finance}','Finance module plus existing commission authority and command-only writes');
do $$
declare target text;
begin
 foreach target in array array['commission_plan_members','commission_plan_excluded_products'] loop
  execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))',target);
  execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using (private.has_any_module(org_id,%L::text[]))',target,'{finance}');
  execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check (private.has_any_module(org_id,%L::text[]))',target,'{finance}');
  execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using (private.has_any_module(org_id,%L::text[])) with check (private.has_any_module(org_id,%L::text[]))',target,'{finance}','{finance}');
  execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using (private.has_any_module(org_id,%L::text[]))',target,'{finance}');
 end loop;
end;
$$;
