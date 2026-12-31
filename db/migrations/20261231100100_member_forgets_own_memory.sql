-- Item 271 (smoke 2026-12-13): a member got 403 on DELETE /api/v2/ai/memories?id=<own memory>.
-- private.guard_module_action mapped the delete to assistant:delete, which role member does not hold, although the
-- same member saves a memory (edit) and the app already limits the delete to the asking user's own row.
-- This re-creates the function from 20261231098910_staff_own_records with ONE added rule: deleting an
-- agent_memories row whose user_id is the caller maps to edit when the caller lacks assistant:delete.
-- Another user's memory still needs assistant:delete.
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
  -- Forgetting one's own AI memory: the same edit that saves it; never another user's row.
  -- A role that already holds delete keeps it, so a custom role with delete but not edit loses nothing.
  if tg_table_name='agent_memories' and tg_op='DELETE' and row_data->>'user_id'=auth.uid()::text
      and not private.has_module_action(target_org,module_key,'delete') then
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

commit;
