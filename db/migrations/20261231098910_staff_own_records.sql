-- Item 184 G10 (chain B): own-record rules for staff on the owner-approved staff table.
-- * private.guard_module_action, from its latest definition (20261231098850_accountant_no_payroll):
--   - unlinked calendar entries: without calendar:approve, a member writes only entries it owns;
--   - knowledge_notes and tickets: without module approve, update/delete only own notes and tickets the
--     member reported or is assigned (the daily-log touch still maps to create);
--   - telesale_queue: an agent logs done/next_call_at on its own rows with create only (#1009 095100);
--   - purchase_requisition_items is document content; own chat-state deletes map to edit (#1029).
--   - confirming one's own AI memory (agent_memories insert, proposal confirmed_at) maps to edit, not approve;
--   - deciding one's own pending agent_approvals row follows #1029 (OCR bill drafts need finance approve).
-- * Projects are read-only for staff and limited to projects they own, have tasks or tickets on, or
--   logged time on (#1029 section 5, computed once per statement instead of per row).
-- * mcp_work_task_command writes project tasks only with projects:edit; execute_agent_project_task needs
--   projects:create; confirm_ocr_document lets non-finance staff confirm OCR on their own draft claim.
-- Drive needs no change: drive_item_level already limits rename/trash to the creator, shares and staff.
begin;

CREATE OR REPLACE FUNCTION private.guard_module_action()
 RETURNS trigger
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare row_data jsonb; old_data jsonb:='{}'::jsonb; target_org uuid; module_key text; action_key text; field text;
begin
  -- Database-generated audit, balance and notification side effects inherit the guarded command.
  -- Member requests run as the authenticated role, which stays set inside security definer commands;
  -- service and administrator connections keep their existing authority, as they do under RLS.
  if auth.uid() is null or auth.role()='service_role' or current_setting('role',true) is distinct from 'authenticated' or pg_trigger_depth()>1
      or (tg_op='INSERT' and tg_table_name in ('notifications','ticket_notifications','chat_message_history','personal_access_log')) then
    if tg_op='DELETE' then return old; end if;
    return new;
  end if;
  row_data:=case when tg_op='DELETE' then to_jsonb(old) else to_jsonb(new) end;
  if tg_op='UPDATE' then old_data:=to_jsonb(old); end if;
  target_org:=(row_data->>'org_id')::uuid;
  module_key:=private.module_for_table(tg_table_name,row_data);
  action_key:=case tg_op when 'INSERT' then 'create' when 'UPDATE' then 'edit' else 'delete' end;
  if tg_table_name='costs' and coalesce(row_data->>'expense_claim_id',old_data->>'expense_claim_id') is not null then module_key:='expenses'; action_key:='approve'; end if;
  -- Unlinked activities are shared by work, meetings and the global activity feed under their existing RLS.
  if tg_table_name='activities' and row_data->>'record_type' is null
      and row_data->>'client_id' is null and row_data->>'deal_id' is null then
    if tg_op='UPDATE' and (old_data->>'record_type' is not null or old_data->>'client_id' is not null or old_data->>'deal_id' is not null) then
      perform private.require_module_action(old.org_id,private.module_for_table(tg_table_name,old_data),'edit');
    end if;
    -- Staff keep to their own calendar entries; calendar approvers (owner, admin) manage everyone's.
    if not private.has_module_action(target_org,'calendar','approve')
        and (row_data->>'owner' is distinct from auth.uid()::text
          or (tg_op='UPDATE' and old_data->>'record_type' is null and old_data->>'client_id' is null and old_data->>'deal_id' is null
            and old_data->>'owner' is distinct from auth.uid()::text)) then
      raise exception 'Module action permission required' using errcode='42501';
    end if;
    if tg_op='DELETE' then return old; end if;
    return new;
  end if;
  -- Document content can be added while creating or editing, and removed while editing or deleting.
  if tg_table_name in ('quote_items','invoice_items','purchase_order_items','purchase_requisition_items','expense_lines','journal_lines','credit_note_lines','stock_document_lines','document_sections','clinic_visit_note_versions','drive_file_versions','commission_plan_members','commission_plan_excluded_products') then
    if tg_op='INSERT' and not private.has_module_action(target_org,module_key,'create') then action_key:='edit'; end if;
    if tg_op='DELETE' and not private.has_module_action(target_org,module_key,'delete') then action_key:='edit'; end if;
  end if;
  if tg_table_name in ('drive_shares','notification_preferences','inbox_reads','inbox_quick_replies','company_ranking_opt_out','payment_slip_corrections','year_end_preferences','clinic_settings','clinic_fhir_links','etax_email_settings','etax_email_deliveries','posting_rules','posting_settings') then action_key:='edit'; end if;
  -- Removing one's own reminder, membership, reaction, bookmark, section or scheduled message is own chat state.
  if tg_table_name in ('chat_reminders','chat_channel_members','chat_reactions','chat_saved_messages','chat_sections') and tg_op='DELETE' and row_data->>'user_id'=auth.uid()::text then action_key:='edit'; end if;
  if tg_table_name='chat_scheduled_messages' and tg_op='DELETE' and row_data->>'author_id'=auth.uid()::text then action_key:='edit'; end if;
  if tg_table_name='ocr_vendor_templates' and tg_op='INSERT' and exists(
      select 1 from public.ocr_vendor_templates t where t.org_id=target_org
        and t.created_by=(row_data->>'created_by')::uuid and t.vendor_key=row_data->>'vendor_key') then action_key:='edit'; end if;
  if tg_table_name='ocr_review_queue' and tg_op='UPDATE' then
    if row_data->>'status'='reviewed' then action_key:='approve';
    elsif row_data->>'status'='discarded' then
      action_key:='delete';
      if row_data-array['status','revision'] is distinct from old_data-array['status','revision'] then
        perform private.require_module_action(target_org,module_key,'edit');
      end if;
    end if;
  end if;
  if tg_table_name='knowledge_note_links' then action_key:=case when private.has_module_action(target_org,module_key,'edit') then 'edit' else 'create' end; end if;
  if tg_table_name='clinic_waitlist' and tg_op='UPDATE' then
    if row_data->>'status'='removed' and row_data->>'status' is distinct from old_data->>'status' then
      action_key:='delete';
      if row_data-'status' is distinct from old_data-'status' then perform private.require_module_action(target_org,module_key,'edit'); end if;
    elsif old_data->>'status'='waiting' and row_data->>'status'='booked' and row_data->>'appointment_id' is not null
        and row_data-array['status','appointment_id']=old_data-array['status','appointment_id'] then action_key:='create';
    end if;
  end if;
  if tg_table_name='video_meeting_participants' and tg_op='INSERT'
      and row_data->>'user_id'=auth.uid()::text and row_data->>'admission_status'='admitted'
      and private.is_meeting_admitted(target_org,(row_data->>'meeting_id')::uuid)
      and private.has_module_action(target_org,module_key,'edit') then action_key:='edit'; end if;
  if tg_table_name='video_meeting_signals' and tg_op='DELETE'
      and (row_data->>'created_at')::timestamptz<now()-interval '10 minutes'
      and private.is_meeting_admitted(target_org,(row_data->>'meeting_id')::uuid)
      and private.has_module_action(target_org,module_key,'edit') then action_key:='edit'; end if;
  if tg_table_name in ('drive_files','drive_folders') and tg_op='UPDATE'
      and old_data->>'trashed_at' is null and row_data->>'trashed_at' is not null then
    action_key:='delete';
    if row_data-array['trashed_at','updated_at'] is distinct from old_data-array['trashed_at','updated_at'] then
      perform private.require_module_action(target_org,module_key,'edit');
    end if;
  end if;
  if tg_table_name='clinic_appointments' and tg_op='UPDATE'
      and ((row_data->>'status'='cancelled' and old_data->>'status' is distinct from row_data->>'status')
        or (row_data->>'cancelled_at' is not null and old_data->>'cancelled_at' is distinct from row_data->>'cancelled_at')) then
    action_key:='delete';
    if row_data-array['status','cancelled_at','cancelled_by','updated_at'] is distinct from old_data-array['status','cancelled_at','cancelled_by','updated_at'] then
      perform private.require_module_action(target_org,module_key,'edit');
    end if;
  end if;
  if tg_table_name='video_meeting_participants' and tg_op in ('INSERT','UPDATE')
      and row_data->>'user_id' is distinct from auth.uid()::text
      and row_data->>'admission_status' in ('admitted','denied')
      and private.is_meeting_host(target_org,(row_data->>'meeting_id')::uuid) then
    action_key:='approve';
    if (tg_op='UPDATE' and row_data-array['admission_status','invited','updated_at'] is distinct from old_data-array['admission_status','invited','updated_at'])
        or (tg_op='INSERT' and (row_data->>'role'<>'attendee' or row_data->>'recording_consent'<>'pending'
          or row_data->>'peer_session_id' is not null or row_data->>'joined_at' is not null or row_data->>'last_seen_at' is not null
          or row_data->>'audio_enabled'<>'true' or row_data->>'video_enabled'<>'true' or row_data->>'screen_sharing'<>'false')) then
      perform private.require_module_action(target_org,module_key,'edit');
    end if;
  end if;
  -- Cancelling or rescheduling an appointment also withdraws its queued reminder.
  if tg_table_name='outbound_events' and tg_op='DELETE' and row_data->>'event_type'='appointment.reminder'
      and exists(select 1 from public.clinic_appointments a where a.org_id=target_org and a.id::text=row_data->'payload'->>'appointmentId')
      and (private.has_module_action(target_org,'appointments','edit') or private.has_module_action(target_org,'appointments','delete')) then
    module_key:='appointments';
    action_key:=case when private.has_module_action(target_org,'appointments','delete') then 'delete' else 'edit' end;
  end if;
  -- Channel activity counters are command side effects; metadata changes still require edit.
  if tg_table_name='chat_channels' and tg_op='UPDATE'
      and row_data-'activity_seq'=old_data-'activity_seq'
      and (row_data->>'activity_seq')::bigint=(old_data->>'activity_seq')::bigint+1
      and not private.has_module_action(target_org,module_key,'edit') then
    action_key:=case when private.has_module_action(target_org,module_key,'delete') then 'delete' else 'create' end;
  end if;
  -- Typing, presence and read markers are the member's own chat state, like inbox_reads.
  if tg_table_name in ('chat_typing','chat_presence','chat_feed_reads','chat_thread_reads') then action_key:='edit'; end if;
  if tg_table_name='chat_messages' and tg_op='UPDATE' and row_data->>'deleted_at' is not null
      and row_data->>'deleted_at' is distinct from old_data->>'deleted_at' then action_key:='delete'; end if;
  if tg_table_name='knowledge_notes' and tg_op='UPDATE' and row_data->>'kind'='daily'
      and row_data->>'updated_by'=auth.uid()::text
      and row_data-array['updated_by','updated_at']=old_data-array['updated_by','updated_at']
      and private.has_module_action(target_org,module_key,'create') then action_key:='create'; end if;
  -- A new assistant turn appends history; changing previous messages or metadata requires edit.
  if tg_table_name='agent_conversations' and tg_op='UPDATE' and jsonb_typeof(row_data->'messages')='array' then
    if not private.has_module_action(target_org,module_key,'edit')
        and jsonb_array_length(row_data->'messages')>jsonb_array_length(old_data->'messages')
        and (row_data->>'revision')::integer=(old_data->>'revision')::integer+1
        and row_data-array['messages','revision','updated_at']=old_data-array['messages','revision','updated_at']
        and not exists(select 1 from jsonb_array_elements(old_data->'messages') with ordinality m(value,position)
          where (row_data->'messages')->(m.position::integer-1) is distinct from m.value) then
      action_key:='create';
    end if;
  end if;
  if tg_op='UPDATE' and tg_table_name in ('purchase_orders','vendor_bill_matches')
      and (coalesce(row_data->>'approved_at',old_data->>'approved_at') is not null
        or coalesce(row_data->>'rejected_at',old_data->>'rejected_at') is not null)
      and row_data-array['approval_note','approved_by','approved_at','approval_snapshot','rejected_by','rejected_at','rejection_note','rejection_snapshot','updated_at','branch_code']
        =old_data-array['approval_note','approved_by','approved_at','approval_snapshot','rejected_by','rejected_at','rejection_note','rejection_snapshot','updated_at','branch_code'] then action_key:='approve'; end if;
  if tg_op='UPDATE' and tg_table_name='expense_claims' and row_data->>'status' in ('approved','paid')
      and row_data->>'decision_note' is distinct from old_data->>'decision_note' then
    action_key:='approve';
    if row_data-array['decision_note','updated_at','branch_code'] is distinct from old_data-array['decision_note','updated_at','branch_code'] then
      perform private.require_module_action(target_org,module_key,'edit');
    end if;
  end if;
  if tg_op<>'DELETE' then
    if (row_data->>'status' is distinct from old_data->>'status' and row_data->>'status' in
      ('approved','rejected','declined','verified','posted','issued','confirmed','accepted','signed','finalized'))
      or (tg_table_name in ('journal_entries','break_glass_reviews','agent_memories','recurring_journal_postings','vendor_payment_certificates','payroll_tax_certificates','vat_filings') and tg_op='INSERT')
      or (tg_table_name='payment_reminder_deliveries' and row_data->>'reconciliation_reference' is not null
        and row_data->>'reconciliation_reference' is distinct from old_data->>'reconciliation_reference')
      or (tg_table_name='agent_memory_proposals' and row_data->>'confirmed_at' is not null
        and row_data->>'confirmed_at' is distinct from old_data->>'confirmed_at') then
      action_key:='approve';
    end if;
    foreach field in array array['approved_at','approved_by','reviewed_at','reviewed_by','decided_at','decided_by','issued_at','posted_at','signed_at','finalized_at','voided_at','rejected_at','rejected_by','discount_decided_at','discount_decided_by'] loop
      if row_data->>field is not null and row_data->>field is distinct from old_data->>field then action_key:='approve'; end if;
    end loop;
  end if;
  if tg_table_name in ('agent_memories','agent_memory_proposals') and action_key='approve'
      and row_data->>'user_id'=auth.uid()::text and (tg_op='INSERT' or old_data->>'user_id'=row_data->>'user_id')
      and not private.has_module_action(target_org,module_key,'approve') then
    action_key:='edit';
  end if;
  -- Deciding one's own pending AI request (#1029): a rejection or a no-cost confirmation is an edit; an OCR
  -- bill draft needs finance approve; other write_with_approval actions keep assistant approve.
  if tg_table_name='agent_approvals' and tg_op='UPDATE'
      and old_data->>'org_id' is not distinct from row_data->>'org_id'
      and old_data->>'status'='pending'
      and old_data->>'user_id'=auth.uid()::text and row_data->>'user_id'=auth.uid()::text then
    if row_data->>'status'='rejected' then
      action_key:='edit';
    elsif row_data->>'status'='approved' and row_data->>'tool_name'='propose_ocr_draft' then
      module_key:='finance';
      action_key:='approve';
    elsif row_data->>'status'='approved'
        and (row_data->>'autonomy_snapshot' is distinct from 'write_with_approval'
          or (row_data->>'kind'<>'action' and coalesce((row_data->>'estimated_cost_satang')::bigint,0)=0)) then
      action_key:='edit';
    end if;
  end if;
  if tg_table_name in ('customer_migration_batches','migration_batches','data_factory_runs') and tg_op<>'DELETE' then
    action_key:=case row_data->>'state' when 'approved' then 'approve' when 'imported' then 'create' when 'reverted' then 'delete' else action_key end;
  end if;
  -- A telesale agent may log the outcome and next call time on its own queue rows without edit rights.
  if tg_table_name='telesale_queue' and tg_op='UPDATE' and action_key='edit'
      and old_data->>'org_id' is not distinct from row_data->>'org_id'
      and not private.has_module_action(target_org,module_key,'edit')
      and old_data->>'agent_id'=auth.uid()::text and row_data->>'agent_id'=auth.uid()::text
      and row_data-array['done','next_call_at']=old_data-array['done','next_call_at'] then
    action_key:='create';
  end if;
  -- Staff edit only their own notes and the tickets they reported or are assigned; module approvers edit all.
  if tg_op<>'INSERT' and action_key<>'create' and tg_table_name in ('knowledge_notes','tickets')
      and not private.has_module_action(target_org,module_key,'approve') then
    if tg_table_name='knowledge_notes' and (case when tg_op='UPDATE' then old_data else row_data end)->>'author_id' is distinct from auth.uid()::text then
      raise exception 'Module action permission required' using errcode='42501';
    end if;
    if tg_table_name='tickets' and not coalesce(auth.uid()::text = any(array[
        (case when tg_op='UPDATE' then old_data else row_data end)->>'reporter',
        (case when tg_op='UPDATE' then old_data else row_data end)->>'assignee']), false) then
      raise exception 'Module action permission required' using errcode='42501';
    end if;
  end if;
  perform private.require_module_action(target_org,module_key,action_key);
  if tg_op='UPDATE' and (new.org_id is distinct from old.org_id or private.module_for_table(tg_table_name,old_data) is distinct from module_key)
      and not (tg_table_name='activities' and old_data->>'record_type' is null and old_data->>'client_id' is null and old_data->>'deal_id' is null)
      and not (tg_table_name='agent_approvals' and old_data->>'tool_name'='propose_ocr_draft' and row_data->>'tool_name'='propose_ocr_draft') then
    perform private.require_module_action(old.org_id,private.module_for_table(tg_table_name,old_data),action_key);
  end if;
  if tg_op='DELETE' then return old; end if;
  return new;
end;
$function$;

CREATE OR REPLACE FUNCTION public.mcp_work_task_command(p_access_hash text, p_action text, p_args jsonb DEFAULT '{}'::jsonb)
 RETURNS jsonb
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare
  v_actor jsonb;
  v_grant_id uuid;
  v_org_id uuid;
  v_user_id uuid;
  v_role text;
  v_scopes text[];
  v_perms text[];
  v_client_id text;
  v_kind text;
  v_done_filter boolean;
  v_limit integer;
  v_task_id uuid;
  v_ticket public.tickets;
  v_ptask public.project_tasks;
  v_activity public.activities;
  v_status text;
  v_done boolean;
  v_due_date date;
  v_title text;
  v_description text;
  v_priority text;
  v_estimate integer;
  v_body text;
  v_comment_id uuid;
  v_allowed_kinds text[] := array['activity'];
  v_writable_kinds text[] := '{}'::text[];
  v_items jsonb;
  v_columns jsonb;
  v_comments jsonb;
  v_project_name text;
begin
  if p_args is null or jsonb_typeof(p_args) <> 'object' or octet_length(p_args::text) > 32768 then
    raise exception 'Invalid task command arguments' using errcode = '22023';
  end if;

  v_actor := public.resolve_mcp_work_actor(p_access_hash);
  if v_actor is null then
    raise exception 'Invalid, expired, or revoked access token' using errcode = '28000';
  end if;

  v_grant_id := (v_actor->>'grant_id')::uuid;
  v_org_id := (v_actor->>'org_id')::uuid;
  v_user_id := (v_actor->>'user_id')::uuid;
  v_role := v_actor->>'role';
  v_client_id := v_actor->>'client_id';
  select coalesce(array_agg(x), '{}'::text[]) into v_scopes from jsonb_array_elements_text(v_actor->'scopes') x;
  select coalesce(array_agg(x), '{}'::text[]) into v_perms from jsonb_array_elements_text(v_actor->'permissions') x;

  -- Bind verified member identity to transaction-local JWT claims so audit/event triggers record auth.uid().
  perform pg_catalog.set_config(
    'request.jwt.claims',
    json_build_object('sub', v_user_id::text, 'role', 'authenticated', 'aal', 'aal2')::text,
    true
  );
  perform pg_catalog.set_config('request.jwt.claim.sub', v_user_id::text, true);

  if 'tickets:access' = any(v_perms) then
    v_allowed_kinds := array_prepend('ticket', v_allowed_kinds);
    if 'tasks:write' = any(v_scopes) and v_role in ('owner', 'admin', 'member') then
      v_writable_kinds := array_append(v_writable_kinds, 'ticket');
    end if;
  end if;

  if 'projects:access' = any(v_perms) then
    v_allowed_kinds := array_append(v_allowed_kinds, 'project_task');
    if 'projects:edit' = any(v_perms) and 'tasks:write' = any(v_scopes) and v_role in ('owner', 'admin', 'accountant', 'member') then
      v_writable_kinds := array_append(v_writable_kinds, 'project_task');
    end if;
  end if;

  if 'tasks:write' = any(v_scopes) and v_role in ('owner', 'admin', 'accountant', 'member') then
    v_writable_kinds := array_append(v_writable_kinds, 'activity');
  end if;

  if p_action = 'list_my_tasks' then
    if not ('tasks:read' = any(v_scopes)) then
      raise exception 'Grant does not include tasks:read scope' using errcode = '42501';
    end if;

    v_kind := coalesce(nullif(p_args->>'kind', ''), 'all');
    if v_kind not in ('all', 'ticket', 'project_task', 'activity') then
      raise exception 'Unknown task kind' using errcode = '22023';
    end if;
    if v_kind <> 'all' and not (v_kind = any(v_allowed_kinds)) then
      raise exception 'Module access denied for requested task kind' using errcode = '42501';
    end if;

    if p_args ? 'done' and jsonb_typeof(p_args->'done') = 'boolean' then
      v_done_filter := (p_args->>'done')::boolean;
    else
      v_done_filter := null;
    end if;

    v_limit := coalesce((p_args->>'limit')::int, 25);
    if v_limit < 1 or v_limit > 50 then
      raise exception 'Limit must be between 1 and 50' using errcode = '22023';
    end if;

    with combined as (
      select
        'ticket'::text as kind,
        t.id,
        'TKT-' || t.ticket_number::text as code,
        t.title,
        t.status,
        t.priority,
        t.done,
        t.due_date,
        p.name as project_name,
        null::text as record_type,
        t.updated_at
      from public.tickets t
      join public.projects p on p.org_id = t.org_id and p.id = t.project_id
      where 'ticket' = any(v_allowed_kinds)
        and (v_kind in ('all', 'ticket'))
        and t.org_id = v_org_id
        and t.assignee = v_user_id
        and (v_done_filter is null or t.done = v_done_filter)

      union all

      select
        'project_task'::text as kind,
        pt.id,
        null::text as code,
        pt.title,
        pt.status::text as status,
        null::text as priority,
        pt.done,
        pt.due_date,
        p.name as project_name,
        null::text as record_type,
        pt.updated_at
      from public.project_tasks pt
      join public.projects p on p.org_id = pt.org_id and p.id = pt.project_id
      where 'project_task' = any(v_allowed_kinds)
        and (v_kind in ('all', 'project_task'))
        and pt.org_id = v_org_id
        and pt.assignee = v_user_id
        and (v_done_filter is null or pt.done = v_done_filter)

      union all

      select
        'activity'::text as kind,
        a.id,
        null::text as code,
        coalesce(nullif(left(btrim(coalesce(a.body, '')), 240), ''), a.type::text) as title,
        case when a.done then 'done' else 'todo' end as status,
        null::text as priority,
        a.done,
        a.due_date,
        null::text as project_name,
        a.record_type::text as record_type,
        a.updated_at
      from public.activities a
      where (v_kind in ('all', 'activity'))
        and a.org_id = v_org_id
        and a.owner = v_user_id
        and private.mcp_activity_allowed(a.record_type, v_perms)
        and (v_done_filter is null or a.done = v_done_filter)
    ),
    ordered as (
      select *
      from combined
      order by done asc, due_date asc nulls last, updated_at desc, id asc
      limit v_limit
    )
    select coalesce(jsonb_agg(to_jsonb(ordered)), '[]'::jsonb)
    into v_items
    from ordered;

    return jsonb_build_object(
      'items', v_items,
      'allowed_kinds', v_allowed_kinds,
      'writable_kinds', v_writable_kinds
    );

  elsif p_action = 'get_my_task' then
    if not ('tasks:read' = any(v_scopes)) then
      raise exception 'Grant does not include tasks:read scope' using errcode = '42501';
    end if;

    v_kind := p_args->>'kind';
    v_task_id := (p_args->>'id')::uuid;
    if v_kind is null or v_task_id is null or v_kind not in ('ticket', 'project_task', 'activity') then
      raise exception 'Task kind and id are required' using errcode = '22023';
    end if;
    if not (v_kind = any(v_allowed_kinds)) then
      raise exception 'Module access denied for requested task kind' using errcode = '42501';
    end if;

    if v_kind = 'ticket' then
      select t.* into v_ticket
      from public.tickets t
      where t.org_id = v_org_id and t.id = v_task_id and t.assignee = v_user_id;
      if not found then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      select name into v_project_name
      from public.projects
      where org_id = v_org_id and id = v_ticket.project_id;

      select coalesce(
        jsonb_agg(jsonb_build_object('key', key, 'label', label, 'is_done', is_done) order by position, created_at, id),
        jsonb_build_array(
          jsonb_build_object('key', 'todo', 'label', 'To do', 'is_done', false),
          jsonb_build_object('key', 'in_progress', 'label', 'In progress', 'is_done', false),
          jsonb_build_object('key', 'in_review', 'label', 'In review', 'is_done', false),
          jsonb_build_object('key', 'done', 'label', 'Done', 'is_done', true)
        )
      )
      into v_columns
      from public.ticket_board_columns
      where org_id = v_org_id;

      select coalesce(jsonb_agg(to_jsonb(c)), '[]'::jsonb)
      into v_comments
      from (
        select id, author_id, body, created_at
        from public.ticket_comments
        where org_id = v_org_id and ticket_id = v_ticket.id
        order by created_at desc, id desc
        limit 10
      ) c;

      return jsonb_build_object(
        'kind', 'ticket',
        'writable', ('ticket' = any(v_writable_kinds)),
        'task', jsonb_build_object(
          'id', v_ticket.id,
          'code', 'TKT-' || v_ticket.ticket_number::text,
          'title', v_ticket.title,
          'description', v_ticket.description,
          'ticket_type', v_ticket.ticket_type,
          'priority', v_ticket.priority,
          'status', v_ticket.status,
          'done', v_ticket.done,
          'due_date', v_ticket.due_date,
          'estimate', v_ticket.estimate,
          'labels', v_ticket.labels,
          'project_id', v_ticket.project_id,
          'project_name', v_project_name,
          'updated_at', v_ticket.updated_at
        ),
        'board_columns', v_columns,
        'comments', v_comments
      );

    elsif v_kind = 'project_task' then
      select pt.* into v_ptask
      from public.project_tasks pt
      where pt.org_id = v_org_id and pt.id = v_task_id and pt.assignee = v_user_id;
      if not found then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      select name into v_project_name
      from public.projects
      where org_id = v_org_id and id = v_ptask.project_id;

      return jsonb_build_object(
        'kind', 'project_task',
        'writable', ('project_task' = any(v_writable_kinds)),
        'task', jsonb_build_object(
          'id', v_ptask.id,
          'title', v_ptask.title,
          'status', v_ptask.status,
          'done', v_ptask.done,
          'due_date', v_ptask.due_date,
          'project_id', v_ptask.project_id,
          'project_name', v_project_name,
          'updated_at', v_ptask.updated_at
        )
      );

    else
      select a.* into v_activity
      from public.activities a
      where a.org_id = v_org_id and a.id = v_task_id and a.owner = v_user_id;
      if not found or not private.mcp_activity_allowed(v_activity.record_type, v_perms) then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      return jsonb_build_object(
        'kind', 'activity',
        'writable', ('activity' = any(v_writable_kinds)),
        'task', jsonb_build_object(
          'id', v_activity.id,
          'activity_type', v_activity.type,
          'body', coalesce(v_activity.body, ''),
          'done', v_activity.done,
          'due_date', v_activity.due_date,
          'record_type', v_activity.record_type,
          'record_id', v_activity.record_id,
          'updated_at', v_activity.updated_at
        )
      );
    end if;

  elsif p_action = 'update_my_task' then
    if not ('tasks:write' = any(v_scopes)) then
      raise exception 'Grant does not include tasks:write scope' using errcode = '42501';
    end if;

    if p_args ?| array['assignee', 'owner', 'org_id', 'reporter', 'user_id'] then
      raise exception 'Reassigning task ownership is not permitted' using errcode = '22023';
    end if;

    v_kind := p_args->>'kind';
    v_task_id := (p_args->>'id')::uuid;
    if v_kind is null or v_task_id is null or v_kind not in ('ticket', 'project_task', 'activity') then
      raise exception 'Task kind and id are required' using errcode = '22023';
    end if;
    if not (v_kind = any(v_allowed_kinds)) then
      raise exception 'Module access denied for requested task kind' using errcode = '42501';
    end if;
    if not (v_kind = any(v_writable_kinds)) then
      raise exception 'Write permission denied for requested task kind' using errcode = '42501';
    end if;

    if v_kind = 'ticket' then
      select * into v_ticket
      from public.tickets
      where org_id = v_org_id and id = v_task_id
      for update;

      if not found or v_ticket.assignee is distinct from v_user_id then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      v_title := case when p_args ? 'title' then btrim(coalesce(p_args->>'title', '')) else v_ticket.title end;
      v_description := case when p_args ? 'description' then coalesce(p_args->>'description', '') else v_ticket.description end;
      v_priority := case when p_args ? 'priority' then p_args->>'priority' else v_ticket.priority end;
      v_due_date := case
        when not (p_args ? 'due_date') then v_ticket.due_date
        when jsonb_typeof(p_args->'due_date') = 'null' or nullif(p_args->>'due_date', '') is null then null
        else (p_args->>'due_date')::date
      end;
      v_estimate := case
        when not (p_args ? 'estimate') then v_ticket.estimate
        when jsonb_typeof(p_args->'estimate') = 'null' then null
        else (p_args->>'estimate')::int
      end;

      if p_args ? 'status' and nullif(p_args->>'status', '') is not null then
        v_status := p_args->>'status';
      elsif p_args ? 'done' and jsonb_typeof(p_args->'done') = 'boolean' then
        v_done := (p_args->>'done')::boolean;
        if v_done then
          select key into v_status
          from public.ticket_board_columns
          where org_id = v_org_id and is_done = true
          order by position asc, created_at asc, id asc
          limit 1;
          v_status := coalesce(v_status, 'done');
        elsif v_ticket.done then
          select key into v_status
          from public.ticket_board_columns
          where org_id = v_org_id and is_done = false
          order by position asc, created_at asc, id asc
          limit 1;
          v_status := coalesce(v_status, 'todo');
        else
          v_status := v_ticket.status;
        end if;
      else
        v_status := v_ticket.status;
      end if;

      update public.tickets
      set title = v_title,
          description = v_description,
          priority = v_priority,
          status = v_status,
          due_date = v_due_date,
          estimate = v_estimate
      where org_id = v_org_id and id = v_task_id
      returning * into v_ticket;

      insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
      values (
        v_org_id,
        v_user_id,
        'mcp_work_task',
        v_ticket.id,
        'ticket_updated',
        'Updated own ticket TKT-' || v_ticket.ticket_number::text || ' via MCP',
        jsonb_build_object('grant_id', v_grant_id, 'client_id', v_client_id, 'status', v_ticket.status, 'done', v_ticket.done)
      );

      return jsonb_build_object(
        'kind', 'ticket',
        'task', jsonb_build_object(
          'id', v_ticket.id,
          'code', 'TKT-' || v_ticket.ticket_number::text,
          'title', v_ticket.title,
          'priority', v_ticket.priority,
          'status', v_ticket.status,
          'done', v_ticket.done,
          'due_date', v_ticket.due_date,
          'estimate', v_ticket.estimate,
          'updated_at', v_ticket.updated_at
        )
      );

    elsif v_kind = 'project_task' then
      select * into v_ptask
      from public.project_tasks
      where org_id = v_org_id and id = v_task_id
      for update;

      if not found or v_ptask.assignee is distinct from v_user_id then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      v_title := case when p_args ? 'title' then btrim(coalesce(p_args->>'title', '')) else v_ptask.title end;
      if length(v_title) not between 1 and 240 then
        raise exception 'Task title must be 1 to 240 characters' using errcode = '22023';
      end if;

      v_due_date := case
        when not (p_args ? 'due_date') then v_ptask.due_date
        when jsonb_typeof(p_args->'due_date') = 'null' or nullif(p_args->>'due_date', '') is null then null
        else (p_args->>'due_date')::date
      end;

      if p_args ? 'status' and nullif(p_args->>'status', '') is not null then
        v_status := p_args->>'status';
        if v_status not in ('todo', 'in_progress', 'done') then
          raise exception 'Project task status must be todo, in_progress, or done' using errcode = '22023';
        end if;
        v_done := (v_status = 'done');
      elsif p_args ? 'done' and jsonb_typeof(p_args->'done') = 'boolean' then
        v_done := (p_args->>'done')::boolean;
        v_status := case
          when v_done then 'done'
          when v_ptask.status = 'done' then 'todo'
          else v_ptask.status::text
        end;
      else
        v_status := v_ptask.status::text;
        v_done := v_ptask.done;
      end if;

      update public.project_tasks
      set title = v_title,
          status = v_status::public.task_status,
          done = v_done,
          due_date = v_due_date
      where org_id = v_org_id and id = v_task_id
      returning * into v_ptask;

      insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
      values (
        v_org_id,
        v_user_id,
        'mcp_work_task',
        v_ptask.id,
        'project_task_updated',
        'Updated own project task via MCP',
        jsonb_build_object('grant_id', v_grant_id, 'client_id', v_client_id, 'status', v_ptask.status, 'done', v_ptask.done)
      );

      return jsonb_build_object(
        'kind', 'project_task',
        'task', jsonb_build_object(
          'id', v_ptask.id,
          'title', v_ptask.title,
          'status', v_ptask.status,
          'done', v_ptask.done,
          'due_date', v_ptask.due_date,
          'updated_at', v_ptask.updated_at
        )
      );

    else
      select * into v_activity
      from public.activities
      where org_id = v_org_id and id = v_task_id
      for update;

      if not found or v_activity.owner is distinct from v_user_id or not private.mcp_activity_allowed(v_activity.record_type, v_perms) then
        raise exception 'Task not found or not assigned to this member' using errcode = '42501';
      end if;

      v_done := case
        when p_args ? 'done' and jsonb_typeof(p_args->'done') = 'boolean' then (p_args->>'done')::boolean
        else v_activity.done
      end;
      v_due_date := case
        when not (p_args ? 'due_date') then v_activity.due_date
        when jsonb_typeof(p_args->'due_date') = 'null' or nullif(p_args->>'due_date', '') is null then null
        else (p_args->>'due_date')::date
      end;
      v_body := case
        when p_args ? 'body' then left(btrim(coalesce(p_args->>'body', '')), 4000)
        when p_args ? 'description' then left(btrim(coalesce(p_args->>'description', '')), 4000)
        else v_activity.body
      end;

      update public.activities
      set done = v_done,
          due_date = v_due_date,
          body = v_body
      where org_id = v_org_id and id = v_task_id
      returning * into v_activity;

      insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
      values (
        v_org_id,
        v_user_id,
        'mcp_work_task',
        v_activity.id,
        'activity_updated',
        'Updated own follow-up activity via MCP',
        jsonb_build_object('grant_id', v_grant_id, 'client_id', v_client_id, 'done', v_activity.done)
      );

      return jsonb_build_object(
        'kind', 'activity',
        'task', jsonb_build_object(
          'id', v_activity.id,
          'activity_type', v_activity.type,
          'body', coalesce(v_activity.body, ''),
          'done', v_activity.done,
          'due_date', v_activity.due_date,
          'updated_at', v_activity.updated_at
        )
      );
    end if;

  elsif p_action = 'add_my_task_comment' then
    if not ('tasks:write' = any(v_scopes)) then
      raise exception 'Grant does not include tasks:write scope' using errcode = '42501';
    end if;

    if not ('ticket' = any(v_writable_kinds)) then
      raise exception 'Ticket write permission required' using errcode = '42501';
    end if;

    v_task_id := (p_args->>'ticket_id')::uuid;
    v_body := btrim(coalesce(p_args->>'body', ''));
    if v_task_id is null or length(v_body) not between 1 and 10000 then
      raise exception 'Ticket id and comment body (1..10000 chars) are required' using errcode = '22023';
    end if;

    select * into v_ticket
    from public.tickets
    where org_id = v_org_id and id = v_task_id;

    if not found or v_ticket.assignee is distinct from v_user_id then
      raise exception 'Ticket not found or not assigned to this member' using errcode = '42501';
    end if;

    insert into public.ticket_comments (org_id, ticket_id, author_id, body)
    values (v_org_id, v_ticket.id, v_user_id, v_body)
    returning id into v_comment_id;

    insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
    values (
      v_org_id,
      v_user_id,
      'mcp_work_task',
      v_ticket.id,
      'ticket_comment_added',
      'Added comment on TKT-' || v_ticket.ticket_number::text || ' via MCP',
      jsonb_build_object('grant_id', v_grant_id, 'client_id', v_client_id, 'comment_id', v_comment_id)
    );

    return jsonb_build_object(
      'comment_id', v_comment_id,
      'ticket_id', v_ticket.id,
      'code', 'TKT-' || v_ticket.ticket_number::text
    );

  else
    raise exception 'Unknown MCP task command' using errcode = '22023';
  end if;
end;
$function$;

CREATE OR REPLACE FUNCTION public.confirm_ocr_document(p_org_id uuid, p_document jsonb, p_attachment jsonb)
 RETURNS uuid
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare
  doc public.ocr_documents;
  existing public.ocr_documents;
  attachment_id uuid;
  attachment_size numeric;
  raster jsonb;
  raster_id uuid;
  raster_size numeric;
  metadata jsonb;
  item jsonb;
begin
  -- Finance confirms any OCR document; other staff confirm OCR on their own draft expense claim (checked below).
  if private.is_org_finance(p_org_id) then
    perform private.require_module_action(p_org_id,'documents','approve');
  else
    perform private.require_module_action(p_org_id,'documents','create');
    perform private.require_module_action(p_org_id,'expenses','create');
  end if;
  if not private.is_org_member(p_org_id) then raise exception 'Workspace membership required'; end if;
  if p_document is null or jsonb_typeof(p_document)<>'object' or octet_length(p_document::text)>180000
    or p_attachment is null or jsonb_typeof(p_attachment)<>'object' or octet_length(p_attachment::text)>4096 then raise exception 'Invalid OCR confirmation'; end if;
  doc.id:=(p_document->>'id')::uuid;
  doc.org_id:=p_org_id;
  doc.record_type:=(p_document->>'record_type')::public.record_type;
  doc.record_id:=(p_document->>'record_id')::uuid;
  doc.attachment_id:=(p_document->>'attachment_id')::uuid;
  doc.raster_attachment_id:=(p_document->>'raster_attachment_id')::uuid;
  doc.page:=(p_document->>'page')::integer;
  doc.total_pages:=(p_document->>'total_pages')::integer;
  doc.source_sha256:=p_document->>'source_sha256';
  doc.raster_sha256:=p_document->>'raster_sha256';
  doc.original_fields:=p_document->'original_fields';
  doc.confirmed_fields:=p_document->'confirmed_fields';
  doc.field_meta:=p_document->'field_meta';
  doc.model:=p_document->>'model';
  doc.warnings:=p_document->'warnings';
  doc.created_by:=auth.uid();
  doc.review_key:=(p_document->>'review_key')::uuid;
  if doc.id is null or doc.record_id is null or doc.attachment_id is null or doc.raster_attachment_id is null or doc.attachment_id=doc.raster_attachment_id or doc.review_key is null
    or doc.record_type is null or doc.record_type::text not in ('expense_claim','purchase_order')
    or doc.page is null or doc.page not between 1 and 12 or doc.total_pages is null or doc.total_pages not between doc.page and 12
    or doc.source_sha256 is null or doc.source_sha256 !~ '^[0-9a-f]{64}$' or doc.raster_sha256 is null or doc.raster_sha256 !~ '^[0-9a-f]{64}$'
    or doc.model is null or length(btrim(doc.model)) not between 1 and 100
    or not private.valid_ocr_fields(doc.original_fields,false) or not private.valid_ocr_fields(doc.confirmed_fields,true)
    or doc.field_meta is null or jsonb_typeof(doc.field_meta)<>'object' or octet_length(doc.field_meta::text)>16384
    or doc.warnings is null or jsonb_typeof(doc.warnings)<>'array' or jsonb_array_length(doc.warnings)>100 or octet_length(doc.warnings::text)>16384 then raise exception 'Invalid OCR confirmation'; end if;
  for metadata in select value from jsonb_each(doc.field_meta) loop
    if jsonb_typeof(metadata)<>'object' or jsonb_typeof(metadata->'confidence') is distinct from 'number'
      or (metadata->>'confidence')::numeric not between 0 and 1
      or jsonb_typeof(metadata->'source') is distinct from 'string' or length(metadata->>'source') not between 1 and 100 then raise exception 'Invalid OCR field confidence'; end if;
  end loop;
  for item in select value from jsonb_array_elements(doc.warnings) loop
    if jsonb_typeof(item)<>'string' or length(item #>> '{}')>1000 then raise exception 'Invalid OCR warning'; end if;
  end loop;
  if not private.is_org_finance(p_org_id) then
    if doc.record_type::text<>'expense_claim' or not exists(select 1 from public.memberships m where m.org_id=p_org_id and m.user_id=doc.created_by and m.role='member') then
      raise exception 'Own draft expense claim required for OCR confirmation';
    end if;
    perform 1 from public.expense_claims c where c.org_id=p_org_id and c.id=doc.record_id and c.employee=doc.created_by and c.status='draft' for share;
    if not found then raise exception 'Own draft expense claim required for OCR confirmation'; end if;
  end if;
  if not private.record_exists(p_org_id,doc.record_type,doc.record_id) then raise exception 'OCR target unavailable'; end if;
  attachment_id:=(p_attachment->>'id')::uuid;
  attachment_size:=(p_attachment->>'size')::numeric;
  if attachment_id is distinct from doc.attachment_id or attachment_size is null or attachment_size<>trunc(attachment_size) or attachment_size not between 1 and 10485760
    or p_attachment->>'path' is distinct from p_org_id::text||'/'||doc.record_type::text||'/'||doc.record_id::text||'/'||attachment_id::text
    or jsonb_typeof(p_attachment->'filename') is distinct from 'string' or length(btrim(p_attachment->>'filename')) not between 1 and 255
    or (p_attachment->>'filename') ~ '[[:cntrl:]/\\]' or (p_attachment->>'filename') ~ U&'[\202A-\202E\2066-\2069]'
    or p_attachment->>'content_type' is null or p_attachment->>'content_type' not in ('application/pdf','image/jpeg','image/png','image/webp') then raise exception 'Invalid OCR attachment'; end if;
  raster:=p_attachment->'raster';
  raster_id:=(raster->>'id')::uuid;
  raster_size:=(raster->>'size')::numeric;
  if raster is null or jsonb_typeof(raster)<>'object' or raster_id is distinct from doc.raster_attachment_id
    or raster_size is null or raster_size<>trunc(raster_size) or raster_size not between 1 and 3145728
    or raster->>'path' is distinct from p_org_id::text||'/'||doc.record_type::text||'/'||doc.record_id::text||'/'||raster_id::text
    or jsonb_typeof(raster->'filename') is distinct from 'string' or length(btrim(raster->>'filename')) not between 1 and 255
    or (raster->>'filename') ~ '[[:cntrl:]/\\]' or (raster->>'filename') ~ U&'[\202A-\202E\2066-\2069]'
    or raster->>'content_type' is null or raster->>'content_type' not in ('image/jpeg','image/png','image/webp') then raise exception 'Invalid OCR raster attachment'; end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text||':'||doc.created_by::text||':'||doc.review_key::text,0));
  select * into existing from public.ocr_documents where org_id=p_org_id and created_by=doc.created_by and review_key=doc.review_key;
  if found then
    if existing.record_type is distinct from doc.record_type or existing.record_id is distinct from doc.record_id
      or existing.page is distinct from doc.page or existing.total_pages is distinct from doc.total_pages
      or existing.source_sha256 is distinct from doc.source_sha256 or existing.raster_sha256 is distinct from doc.raster_sha256
      or existing.original_fields is distinct from doc.original_fields or existing.confirmed_fields is distinct from doc.confirmed_fields
      or existing.field_meta is distinct from doc.field_meta or existing.model is distinct from doc.model or existing.warnings is distinct from doc.warnings then raise exception 'OCR review key was already used for different evidence'; end if;
    return existing.id;
  end if;
  insert into public.record_attachments(id,org_id,record_type,record_id,path,filename,size,content_type,uploaded_by)
    values(attachment_id,p_org_id,doc.record_type,doc.record_id,p_attachment->>'path',p_attachment->>'filename',attachment_size::bigint,p_attachment->>'content_type',doc.created_by),
      (raster_id,p_org_id,doc.record_type,doc.record_id,raster->>'path',raster->>'filename',raster_size::bigint,raster->>'content_type',doc.created_by);
  insert into public.ocr_documents(id,org_id,record_type,record_id,attachment_id,raster_attachment_id,page,total_pages,source_sha256,raster_sha256,original_fields,confirmed_fields,field_meta,model,warnings,created_by,review_key)
    values(doc.id,p_org_id,doc.record_type,doc.record_id,doc.attachment_id,doc.raster_attachment_id,doc.page,doc.total_pages,doc.source_sha256,doc.raster_sha256,doc.original_fields,doc.confirmed_fields,doc.field_meta,doc.model,doc.warnings,doc.created_by,doc.review_key);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,doc.created_by,doc.record_type::text,doc.record_id,'ocr_confirmed','Confirmed OCR suggestions; ERP submission remains separate',jsonb_build_object('documentId',doc.id,'attachmentId',attachment_id,'rasterAttachmentId',raster_id));
  return doc.id;
end;
$function$;

CREATE OR REPLACE FUNCTION private.execute_agent_project_task()
 RETURNS trigger
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare
  v_profile public.agent_profiles;
  v_project uuid;
  v_task uuid;
begin
  if tg_op = 'INSERT' then
    if new.tool_name <> 'propose_ocr_draft' and new.payload ? 'confirmedRecord' then
      raise exception 'Agent proposals cannot supply an execution receipt' using errcode = '22023';
    end if;
    return new;
  end if;

  if old.kind <> 'action' or new.status <> 'approved' or old.tool_name = 'propose_ocr_draft' then
    return new;
  end if;
  if old.status <> 'pending' then
    raise exception 'Agent action has already been decided' using errcode = '22023';
  end if;
  if old.tool_name <> 'propose_agent_output'
     or jsonb_typeof(old.payload) <> 'object'
     or old.payload ->> 'action' is distinct from 'create_project_task'
     or (old.payload - array['action','projectId']) <> '{}'::jsonb
     or jsonb_typeof(old.payload -> 'projectId') is distinct from 'string'
     or old.payload ->> 'projectId' !~* '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' then
    raise exception 'This action has no supported execution handler' using errcode = '22023';
  end if;
  if not private.is_org_member(old.org_id)
     or not ('assistant:access' = any(public.my_permissions(old.org_id)))
     or not ('projects:create' = any(public.my_permissions(old.org_id))) then
    raise exception 'Assistant and projects access required to execute agent actions' using errcode = '42501';
  end if;
  if not exists (select 1 from public.memberships where org_id = old.org_id and user_id = old.user_id)
     or not exists (
       select 1 from public.user_roles ur
       join public.role_permissions rp on rp.role_key = ur.role_key
       where ur.org_id = old.org_id and ur.user_id = old.user_id and rp.permission_key = 'assistant:access'
     ) or not exists (
       select 1 from public.user_roles ur
       join public.role_permissions rp on rp.role_key = ur.role_key
       where ur.org_id = old.org_id and ur.user_id = old.user_id and rp.permission_key = 'projects:create'
     ) then
    raise exception 'Proposing member no longer has action permissions' using errcode = '42501';
  end if;
  select * into v_profile from public.agent_profiles
    where org_id = old.org_id and user_id = old.user_id for update;
  if not found or v_profile.autonomy_level not in ('write_with_approval','full_auto_within_budget')
     or not ('propose_agent_output' = any(v_profile.granted_tools)) then
    raise exception 'Current agent profile does not permit this action' using errcode = '42501';
  end if;
  if v_profile.autonomy_level = 'write_with_approval' and not private.is_org_staff(old.org_id) then
    raise exception 'Workspace owner or admin approval is required' using errcode = '42501';
  end if;

  v_project := (old.payload ->> 'projectId')::uuid;
  perform 1 from public.projects where id = v_project and org_id = old.org_id for key share;
  if not found then
    raise exception 'Project not found in this workspace' using errcode = '22023';
  end if;
  insert into public.project_tasks(org_id, project_id, title, status, done)
    values(old.org_id, v_project, old.title, 'todo', false) returning id into v_task;
  new.payload := old.payload || jsonb_build_object('confirmedRecord',
    jsonb_build_object('table', 'project_tasks', 'id', v_task, 'projectId', v_project));
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(old.org_id, auth.uid(), 'project_task', v_task, 'agent_task_created',
      'Human-approved agent action created a project task', jsonb_build_object('approval_id', old.id));
  return new;
end;
$function$;

create or replace function private.assigned_project_ids()
returns uuid[] language sql stable security definer set search_path='' as $$
  -- Only records a project editor sets count; tickets and time entries are self-made, so they would self-assign.
  select coalesce(array_agg(distinct x.id), '{}') from (
    select p.id from public.projects p where p.owner = auth.uid()
    union all select pt.project_id from public.project_tasks pt where pt.assignee = auth.uid()
  ) x
$$;
revoke all on function private.assigned_project_ids() from public, anon, service_role;
grant execute on function private.assigned_project_ids() to authenticated;

drop policy if exists projects_assigned_read on public.projects;
create policy projects_assigned_read on public.projects as restrictive for select to authenticated
  using (org_id = any((select private.module_action_org_ids('projects', 'edit'))::uuid[])
    or id = any((select private.assigned_project_ids())::uuid[]));
drop policy if exists project_tasks_assigned_read on public.project_tasks;
create policy project_tasks_assigned_read on public.project_tasks as restrictive for select to authenticated
  using (org_id = any((select private.module_action_org_ids('projects', 'edit'))::uuid[])
    or project_id = any((select private.assigned_project_ids())::uuid[]));
drop policy if exists milestones_assigned_read on public.milestones;
create policy milestones_assigned_read on public.milestones as restrictive for select to authenticated
  using (org_id = any((select private.module_action_org_ids('projects', 'edit'))::uuid[])
    or project_id = any((select private.assigned_project_ids())::uuid[]));

commit;
