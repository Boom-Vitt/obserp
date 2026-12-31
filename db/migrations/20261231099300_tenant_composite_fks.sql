-- Owner decision Q6 (2026-12-11): the eight foreign keys between two tenant tables become
-- composite with org_id, so a row can never point at another workspace's row.
-- The four role_key keys to public.roles stay single-column: built-in roles have no org_id
-- (allow-listed in supabase/tests/tenant_catalog.sql).
--
-- Latest definitions being replaced (pg_get_constraintdef after 20261231099100):
--   agent_approvals_conversation_id_fkey          FOREIGN KEY (conversation_id) REFERENCES agent_conversations(id) ON DELETE SET NULL
--   chat_message_history_message_id_fkey          FOREIGN KEY (message_id) REFERENCES chat_messages(id) ON DELETE CASCADE
--   clinic_appointments_reminder_contact_id_fkey  FOREIGN KEY (reminder_contact_id) REFERENCES contacts(id) ON DELETE SET NULL
--   learning_courses_cover_drive_file_id_fkey     FOREIGN KEY (cover_drive_file_id) REFERENCES drive_files(id) ON DELETE SET NULL
--   notifications_invitation_id_fkey              FOREIGN KEY (invitation_id) REFERENCES invitations(id) ON DELETE SET NULL
--   payment_slip_corrections_slip_id_fkey         FOREIGN KEY (slip_id) REFERENCES payment_slips(id)
--   report_deliveries_schedule_id_fkey            FOREIGN KEY (schedule_id) REFERENCES report_schedules(id) ON DELETE CASCADE
--   stock_lot_moves_move_id_fkey                  FOREIGN KEY (move_id) REFERENCES stock_moves(id)
-- Each replacement keeps the same delete action; SET NULL names only the reference column,
-- never org_id.
--
-- An installed database may hold a row whose org differs from its parent's. So each new key
-- is added NOT VALID, mismatches are counted, and only a count of 0 validates it and drops
-- the old key. Otherwise the old key stays, the new key still checks every new or changed
-- row, and a warning reports the count (tenant_catalog.sql then fails until it is cleaned).
-- private.swap_tenant_fkey does this per key (tested in supabase/tests/tenant_fkey_swap.sql). Every step skips
-- what already exists, so the migration is safe to run twice.

-- Mismatch counts must see every row; with row security off a policy raises instead of hiding rows.
set local row_security = off;

create or replace function private.swap_tenant_fkey(p_child text, p_col text, p_parent text, p_action text,
  p_old_fk text, p_extra_mismatches bigint default 0)
returns bigint language plpgsql set search_path = '' set row_security = off as $$
declare
  new_fk text := p_child || '_' || p_col || '_tenant_fkey';
  mismatches bigint;
begin
  if not exists (select 1 from pg_catalog.pg_constraint
      where conrelid = format('public.%I', p_child)::regclass and conname = new_fk) then
    execute format('alter table public.%I add constraint %I foreign key (org_id, %I) references public.%I(org_id, id) %s not valid',
      p_child, new_fk, p_col, p_parent, p_action);
  end if;
  -- Leading index for the new key (supabase/audit/tests/fk_indexes.sql).
  execute format('create index if not exists %I on public.%I (org_id, %I)', p_child || '_org_id_' || p_col || '_fk_idx', p_child, p_col);
  -- Same rows a MATCH SIMPLE validation checks: both columns set.
  execute format('select count(*) from public.%I c where c.org_id is not null and c.%I is not null
    and not exists (select 1 from public.%I p where p.org_id = c.org_id and p.id = c.%I)',
    p_child, p_col, p_parent, p_col) into mismatches;
  mismatches := mismatches + p_extra_mismatches;
  if mismatches = 0 then
    execute format('alter table public.%I validate constraint %I', p_child, new_fk);
    execute format('alter table public.%I drop constraint if exists %I', p_child, p_old_fk);
  else
    raise warning 'tenant key %: % row(s) in public.% point at another workspace''s %; % kept, new key left NOT VALID',
      new_fk, mismatches, p_child, p_parent, p_old_fk;
  end if;
  return mismatches;
end $$;
revoke all on function private.swap_tenant_fkey(text,text,text,text,text,bigint) from public, anon, authenticated;

do $$
declare
  u text;
  global_covers bigint;
begin
  foreach u in array array['agent_conversations','payment_slips','report_schedules'] loop
    if not exists (select 1 from pg_catalog.pg_constraint
        where conrelid = format('public.%I', u)::regclass and conname = u || '_org_id_id_key') then
      execute format('alter table public.%I add constraint %I unique (org_id, id)', u, u || '_org_id_id_key');
    end if;
  end loop;

  -- learning_courses.org_id is nullable (global courses). MATCH SIMPLE skips a null org, so a
  -- global course must not carry a workspace cover file. Its count also gates dropping the old
  -- learning_courses key, which would otherwise leave such a cover unguarded.
  if not exists (select 1 from pg_catalog.pg_constraint
      where conrelid = 'public.learning_courses'::regclass and conname = 'learning_courses_cover_needs_org') then
    alter table public.learning_courses add constraint learning_courses_cover_needs_org
      check (cover_drive_file_id is null or org_id is not null) not valid;
  end if;
  select count(*) into global_covers from public.learning_courses where cover_drive_file_id is not null and org_id is null;
  if global_covers = 0 then
    alter table public.learning_courses validate constraint learning_courses_cover_needs_org;
  else
    raise warning 'learning_courses_cover_needs_org: % global course(s) carry a cover file; check left NOT VALID', global_covers;
  end if;

  perform private.swap_tenant_fkey('agent_approvals','conversation_id','agent_conversations','on delete set null (conversation_id)','agent_approvals_conversation_id_fkey');
  perform private.swap_tenant_fkey('chat_message_history','message_id','chat_messages','on delete cascade','chat_message_history_message_id_fkey');
  perform private.swap_tenant_fkey('clinic_appointments','reminder_contact_id','contacts','on delete set null (reminder_contact_id)','clinic_appointments_reminder_contact_id_fkey');
  perform private.swap_tenant_fkey('learning_courses','cover_drive_file_id','drive_files','on delete set null (cover_drive_file_id)','learning_courses_cover_drive_file_id_fkey', global_covers);
  perform private.swap_tenant_fkey('notifications','invitation_id','invitations','on delete set null (invitation_id)','notifications_invitation_id_fkey');
  perform private.swap_tenant_fkey('payment_slip_corrections','slip_id','payment_slips','','payment_slip_corrections_slip_id_fkey');
  perform private.swap_tenant_fkey('report_deliveries','schedule_id','report_schedules','on delete cascade','report_deliveries_schedule_id_fkey');
  perform private.swap_tenant_fkey('stock_lot_moves','move_id','stock_moves','','stock_lot_moves_move_id_fkey');
end $$;
