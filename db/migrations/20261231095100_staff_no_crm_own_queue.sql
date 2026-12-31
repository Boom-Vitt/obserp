-- Callers with telesale:create (including sales) may close or reschedule only their own queue item
-- (agent_id = auth.uid()) when logging a telesale call, with no other queue edit allowed.
-- Split out of 20261231095000_staff_no_crm.sql so already-migrated installs apply it safely, and idempotent on re-run.
begin;

do $$
declare
  original text := pg_get_functiondef('private.guard_module_action()'::regprocedure);
  corrected text;
  anchor text := 'perform private.require_module_action(target_org,module_key,action_key);';
begin
  if position('tg_table_name=''telesale_queue'' and tg_op=''UPDATE''' in original) = 0 then
    if position(anchor in original) = 0 then
      raise exception 'Expected require_module_action call in private.guard_module_action()';
    end if;
    corrected := replace(original, anchor, $patch$if tg_table_name='telesale_queue' and tg_op='UPDATE' and action_key='edit'
      and old.org_id is not distinct from new.org_id
      and not private.has_module_action(target_org,module_key,'edit')
      and old_data->>'agent_id'=auth.uid()::text and row_data->>'agent_id'=auth.uid()::text
      and row_data-array['done','next_call_at']=old_data-array['done','next_call_at'] then
    action_key:='create';
  end if;
  perform private.require_module_action(target_org,module_key,action_key);$patch$);
    execute corrected;
  end if;
end;
$$;

commit;
