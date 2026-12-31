begin;

alter table public.ai_bots add column if not exists avatar_key text not null default 'orbi-eye'
  check (avatar_key in ('orbi-eye','luma-owl','kora-fox','veda-cat','nori-bear','pico-bird','taro-turtle','spark-bot'));

update public.ai_bots set avatar_key = case
  when slug='knowledge-sop' or icon_key='book-open' then 'luma-owl'
  when slug='erp-assistant' or icon_key='briefcase' then 'kora-fox'
  else 'orbi-eye' end
where is_system_default and avatar_key='orbi-eye';

-- The existing lazy seed runs after migration for new orgs.
create function private.default_ai_bot_avatar() returns trigger language plpgsql set search_path='' as $$
begin
  new.avatar_key := case new.slug when 'knowledge-sop' then 'luma-owl'
    when 'erp-assistant' then 'kora-fox' else new.avatar_key end;
  return new;
end $$;
revoke all on function private.default_ai_bot_avatar() from public, anon, authenticated, service_role;
create trigger default_ai_bot_avatar before insert on public.ai_bots for each row
  when (new.is_system_default) execute function private.default_ai_bot_avatar();

create table public.stored_attachments (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  conversation_id uuid,
  bot_id uuid,
  filename text not null,
  mime_type text not null,
  size_bytes bigint not null check (size_bytes between 0 and 26214400),
  cas_manifest text not null,
  blake3 text not null,
  sha256 text not null,
  scan_status text not null check (scan_status in ('clean','sanitized')),
  scan_engine text not null,
  created_at timestamptz not null default now(),
  foreign key (org_id,bot_id) references public.ai_bots(org_id,id) on delete set null (bot_id)
);
create index stored_attachments_conversation_idx on public.stored_attachments(org_id,conversation_id,created_at desc);
create index stored_attachments_owner_idx on public.stored_attachments(org_id,user_id,created_at desc);
create index stored_attachments_user_idx on public.stored_attachments(user_id);
create index stored_attachments_bot_idx on public.stored_attachments(org_id,bot_id);

create table public.ocr_templates (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  user_id uuid not null references auth.users(id) on delete cascade,
  name text not null check (length(btrim(name)) between 1 and 80),
  description text not null default '' check (length(description)<=300),
  fields_json jsonb not null check (jsonb_typeof(fields_json)='array' and jsonb_array_length(fields_json) between 1 and 30),
  output_format text not null default 'table' check (output_format in ('json','table','markdown')),
  is_shared boolean not null default false,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now()
);
create index ocr_templates_owner_idx on public.ocr_templates(org_id,user_id);
create index ocr_templates_user_idx on public.ocr_templates(user_id);
create trigger set_updated_at before update on public.ocr_templates for each row execute function public.set_updated_at();

alter table public.stored_attachments enable row level security;
alter table public.stored_attachments force row level security;
alter table public.ocr_templates enable row level security;
alter table public.ocr_templates force row level security;
revoke all on public.stored_attachments, public.ocr_templates from public,anon,authenticated,service_role;
grant select,insert,delete on public.stored_attachments, public.ocr_templates to authenticated;
grant update(name,description,fields_json,output_format,is_shared) on public.ocr_templates to authenticated;

create policy attachments_owner on public.stored_attachments for all to authenticated
  using (org_id = any((select private.member_org_ids())::uuid[]) and
    (user_id=(select auth.uid()) or org_id in (select o from unnest(private.member_org_ids()) o where private.is_org_staff(o))))
  with check (org_id = any((select private.member_org_ids())::uuid[]) and user_id=(select auth.uid())
    and (bot_id is null or bot_id = any((select private.ai_bot_access_ids('read'))::uuid[])));
create policy templates_read on public.ocr_templates for select to authenticated
  using (org_id = any((select private.member_org_ids())::uuid[]) and (user_id=(select auth.uid()) or is_shared));
create policy templates_insert on public.ocr_templates for insert to authenticated
  with check (org_id = any((select private.member_org_ids())::uuid[]) and user_id=(select auth.uid()));
create policy templates_update on public.ocr_templates for update to authenticated
  using (org_id = any((select private.member_org_ids())::uuid[]) and
    (user_id=(select auth.uid()) or (is_shared and org_id in (select o from unnest(private.member_org_ids()) o where private.is_org_staff(o)))));
create policy templates_delete on public.ocr_templates for delete to authenticated
  using (org_id = any((select private.member_org_ids())::uuid[]) and
    (user_id=(select auth.uid()) or (is_shared and org_id in (select o from unnest(private.member_org_ids()) o where private.is_org_staff(o)))));

create or replace function private.guard_module_action()
 returns trigger
 language plpgsql
 security definer
 set search_path to ''
as $function$
declare row_data jsonb; old_data jsonb:='{}'::jsonb; target_org uuid; module_key text; action_key text; field text;
begin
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
  if tg_table_name='activities' and row_data->>'record_type' is null
      and row_data->>'client_id' is null and row_data->>'deal_id' is null then
    if tg_op='UPDATE' and (old_data->>'record_type' is not null or old_data->>'client_id' is not null or old_data->>'deal_id' is not null) then
      perform private.require_module_action(old.org_id,private.module_for_table(tg_table_name,old_data),'edit');
    end if;
    if not private.has_module_action(target_org,'calendar','approve')
        and (row_data->>'owner' is distinct from auth.uid()::text
          or (tg_op='UPDATE' and old_data->>'record_type' is null and old_data->>'client_id' is null and old_data->>'deal_id' is null
            and old_data->>'owner' is distinct from auth.uid()::text)) then
      raise exception 'Module action permission required' using errcode='42501';
    end if;
    if tg_op='DELETE' then return old; end if;
    return new;
  end if;
  if tg_table_name in ('quote_items','invoice_items','purchase_order_items','purchase_requisition_items','expense_lines','journal_lines','credit_note_lines','stock_document_lines','document_sections','clinic_visit_note_versions','drive_file_versions','commission_plan_members','commission_plan_excluded_products') then
    if tg_op='INSERT' and not private.has_module_action(target_org,module_key,'create') then action_key:='edit'; end if;
    if tg_op='DELETE' and not private.has_module_action(target_org,module_key,'delete') then action_key:='edit'; end if;
  end if;
  if tg_table_name in ('drive_shares','notification_preferences','inbox_reads','inbox_quick_replies','company_ranking_opt_out','payment_slip_corrections','year_end_preferences','clinic_settings','clinic_fhir_links','etax_email_settings','etax_email_deliveries','posting_rules','posting_settings') then action_key:='edit'; end if;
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
  if tg_table_name='outbound_events' and tg_op='DELETE' and row_data->>'event_type'='appointment.reminder'
      and exists(select 1 from public.clinic_appointments a where a.org_id=target_org and a.id::text=row_data->'payload'->>'appointmentId')
      and (private.has_module_action(target_org,'appointments','edit') or private.has_module_action(target_org,'appointments','delete')) then
    module_key:='appointments';
    action_key:=case when private.has_module_action(target_org,'appointments','delete') then 'delete' else 'edit' end;
  end if;
  if tg_table_name='chat_channels' and tg_op='UPDATE'
      and row_data-'activity_seq'=old_data-'activity_seq'
      and (row_data->>'activity_seq')::bigint=(old_data->>'activity_seq')::bigint+1
      and not private.has_module_action(target_org,module_key,'edit') then
    action_key:=case when private.has_module_action(target_org,module_key,'delete') then 'delete' else 'create' end;
  end if;
  if tg_table_name in ('chat_typing','chat_presence','chat_feed_reads','chat_thread_reads') then action_key:='edit'; end if;
  if tg_table_name='chat_messages' and tg_op='UPDATE' and row_data->>'deleted_at' is not null
      and row_data->>'deleted_at' is distinct from old_data->>'deleted_at' then action_key:='delete'; end if;
  if tg_table_name='knowledge_notes' and tg_op='UPDATE' and row_data->>'kind'='daily'
      and row_data->>'updated_by'=auth.uid()::text
      and row_data-array['updated_by','updated_at']=old_data-array['updated_by','updated_at']
      and private.has_module_action(target_org,module_key,'create') then action_key:='create'; end if;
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
  if tg_table_name='agent_memories' and tg_op='DELETE' and row_data->>'user_id'=auth.uid()::text
      and not private.has_module_action(target_org,module_key,'delete') then
    action_key:='edit';
  end if;
  -- System default bot seeding runs under SECURITY DEFINER for any active member with assistant:access.
  if tg_table_name='ai_bots' and tg_op='INSERT'
      and row_data->>'is_system_default'='true'
      and row_data->>'slug' in ('obserp-general','knowledge-sop','erp-assistant')
      and row_data->>'created_by' is null
      and not private.has_module_action(target_org,module_key,'create') then
    action_key:='access';
  end if;
  -- Publisher ACL management maps to assistant:approve when caller lacks assistant:create/edit/delete.
  if tg_table_name='ai_bot_acl'
      and not private.has_module_action(target_org,module_key,action_key)
      and private.has_module_action(target_org,module_key,'approve') then
    action_key:='approve';
  end if;
  -- The uploader may remove their own files and templates with assistant:edit.
  if tg_table_name in ('stored_attachments','ocr_templates') and tg_op='DELETE'
      and row_data->>'user_id'=auth.uid()::text
      and not private.has_module_action(target_org,module_key,'delete') then
    action_key:='edit';
  end if;
  -- Own personal bot pin/sort prefs map insert/update/delete to assistant:access.
  if tg_table_name='ai_bot_user_prefs'
      and row_data->>'user_id'=auth.uid()::text
      and (tg_op<>'UPDATE' or old_data->>'user_id'=auth.uid()::text) then
    action_key:='access';
  end if;
  -- Own private custom bots and own user_private bot memories allow update/delete with assistant:create (or edit).
  if tg_op='UPDATE' and not private.has_module_action(target_org,module_key,'edit') then
    if (tg_table_name='ai_bots'
          and old_data->>'visibility'='private' and old_data->>'owner_user_id'=auth.uid()::text
          and row_data->>'visibility'='private' and row_data->>'owner_user_id'=auth.uid()::text
          and row_data->>'is_system_default'='false')
        or (tg_table_name='ai_bot_memories'
          and old_data->>'scope'='user_private' and old_data->>'user_id'=auth.uid()::text
          and row_data->>'scope'='user_private' and row_data->>'user_id'=auth.uid()::text) then
      action_key:='create';
    end if;
  end if;
  if tg_op='DELETE' and not private.has_module_action(target_org,module_key,'delete') then
    if (tg_table_name='ai_bots'
          and row_data->>'visibility'='private' and row_data->>'owner_user_id'=auth.uid()::text
          and row_data->>'is_system_default'='false')
        or (tg_table_name='ai_bot_memories'
          and row_data->>'scope'='user_private' and row_data->>'user_id'=auth.uid()::text) then
      action_key:=case when private.has_module_action(target_org,module_key,'edit') then 'edit' else 'create' end;
    end if;
  end if;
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
  if tg_table_name='telesale_queue' and tg_op='UPDATE' and action_key='edit'
      and old_data->>'org_id' is not distinct from row_data->>'org_id'
      and not private.has_module_action(target_org,module_key,'edit')
      and old_data->>'agent_id'=auth.uid()::text and row_data->>'agent_id'=auth.uid()::text
      and row_data-array['done','next_call_at']=old_data-array['done','next_call_at'] then
    action_key:='create';
  end if;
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

insert into private.guardrail_table_rules(schema_name, table_name, access_kind, read_modules, write_modules, reason) values
  ('public','stored_attachments','module','{assistant}','{assistant}','Scanned attachment metadata for the uploader and org staff'),
  ('public','ocr_templates','module','{assistant}','{assistant}','Private and shared OCR field definitions');

do $$
declare t text;
begin
  foreach t in array array['stored_attachments','ocr_templates'] loop
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()))', t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[])) with check (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using (org_id = any((select private.module_org_ids(''{assistant}''::text[]))::uuid[]))', t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using (org_id = any((select private.module_action_org_ids(''assistant'', ''access''))::uuid[]))', t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[])) with check (org_id is null or org_id <> all((select private.sso_blocked_org_ids())::uuid[]))', t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()', t);
  end loop;
end $$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select table_name,column_name,
  case when column_name in ('user_id','filename','description','name','fields_json') then 'personal' else 'internal' end,
  'unverified',true
from information_schema.columns
where table_schema='public' and (table_name in ('stored_attachments','ocr_templates')
  or (table_name='ai_bots' and column_name='avatar_key'))
on conflict (table_name,column_name) do nothing;

commit;
