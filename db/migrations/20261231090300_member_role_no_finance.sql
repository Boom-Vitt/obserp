-- Owner decision 2026-12-07: finance access is for finance roles only. Withdraw finance:access and the four
-- finance action keys expanded from it (20261201140000) from the built-in member base role. owner, admin,
-- accountant, and the finance and executive matrix roles keep their finance grants unchanged; staff self-service
-- (expenses, leave, documents/OCR, requisitions, notes) uses its own modules and own-record policies.
begin;

alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions
where role_key = 'member' and split_part(permission_key, ':', 1) = 'finance';
alter table public.role_permissions enable trigger guard_role_permissions;

-- guard_expense_cost refuses direct session writes of claim costs (expense_claim_id is not null), so
-- claim-derived public.costs writes inside transition_expense_claim authorize on expenses:approve.
do $$
declare
  original text := pg_get_functiondef('private.guard_module_action()'::regprocedure);
  anchor text := 'action_key:=case tg_op when ''INSERT'' then ''create'' when ''UPDATE'' then ''edit'' else ''delete'' end;';
  addition text := 'if tg_table_name=''costs'' and coalesce(row_data->>''expense_claim_id'',old_data->>''expense_claim_id'') is not null then module_key:=''expenses''; action_key:=''approve''; end if;';
  corrected text;
begin
  if position(addition in original) = 0 then
    corrected := replace(original, anchor, anchor || chr(10) || '  ' || addition);
    if corrected = original then
      raise exception 'Expected guard_module_action action_key anchor';
    end if;
    execute corrected;
  end if;
end;
$$;

commit;
