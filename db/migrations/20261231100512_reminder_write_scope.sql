-- 100509's exception is for reminder writes only. Keep report visibility independent
-- of the row, as required by the paired module registry and module_view policy.
create function private.write_module_for_table(p_table text,p_row jsonb)
returns text language sql stable set search_path='' as $$
 select case when p_table='report_schedules' and p_row->>'report_kind'='reminder'
      and p_row->>'cadence'='once' and p_row->>'created_by'=auth.uid()::text
      and p_row->'recipient_ids'=jsonb_build_array(auth.uid()) then 'assistant'
   else private.module_for_table(p_table,p_row) end
$$;
revoke all on function private.write_module_for_table(text,jsonb) from public,anon,authenticated,service_role;

do $$
declare
 registry text:=pg_get_functiondef('private.module_for_table(text,jsonb)'::regprocedure);
 guard_def text:=pg_get_functiondef('private.guard_module_action()'::regprocedure);
 exception_clause text:=$m$    when p_table='report_schedules' and p_row->>'report_kind'='reminder'
      and p_row->>'cadence'='once' and p_row->>'created_by'=auth.uid()::text
      and p_row->'recipient_ids'=jsonb_build_array(auth.uid()) then 'assistant'
$m$;
begin
 if position(exception_clause in registry)=0
    or position('private.module_for_table(tg_table_name,row_data)' in guard_def)=0
    or position('private.module_for_table(tg_table_name,old_data)' in guard_def)=0 then
   raise exception 'Review changed reminder action guard';
 end if;
 execute replace(registry,exception_clause,'');
 -- Both sides of an update must retain their own module checks.
 execute replace(guard_def,'private.module_for_table(tg_table_name,','private.write_module_for_table(tg_table_name,');
end $$;

-- Support the composite recipient/routine foreign key when a routine is removed.
create index notifications_routine_recipient on public.notifications(org_id,recipient_id,ai_routine_id);
