-- Action grants restrict the existing capabilities and RLS; they never replace them.
insert into public.permissions(key,name_en,name_th)
select split_part(p.key,':',1)||':'||a.key,p.name_en||' · '||a.en,p.name_th||' · '||a.th
from public.permissions p cross join (values
  ('create','Create','สร้าง'),('edit','Edit','แก้ไข'),('approve','Approve','อนุมัติ'),('delete','Delete','ลบ')
) a(key,en,th) where p.key like '%:access'
on conflict do nothing;

-- Existing built-in roles keep their behavior. Existing custom roles become view-only.
insert into public.role_permissions(role_key,permission_key)
select rp.role_key,split_part(rp.permission_key,':',1)||':'||a.key
from public.role_permissions rp join public.roles r on r.key=rp.role_key and r.org_id is null
cross join (values ('create'),('edit'),('approve'),('delete')) a(key)
where rp.permission_key like '%:access' on conflict do nothing;

create or replace function private.guard_role_permissions()
returns trigger language plpgsql set search_path='' as $$
declare owner_org uuid; role_found boolean;
begin
  if tg_op='UPDATE' and new.role_key is distinct from old.role_key then raise exception 'Role matrix rows cannot move between roles'; end if;
  select r.org_id into owner_org from public.roles r where r.key=case when tg_op='DELETE' then old.role_key else new.role_key end;
  role_found:=found;
  if tg_op<>'INSERT' and role_found and owner_org is null then raise exception 'Built-in role matrix cannot be changed'; end if;
  if tg_op='DELETE' then return old; end if;
  if role_found and owner_org is not null and
    (split_part(new.permission_key,':',2) not in ('access','create','edit','approve','delete')
     or not exists(select 1 from public.permissions where key=new.permission_key)) then
    raise exception 'Choose known module permissions';
  end if;
  return new;
end;
$$;

create or replace function public.save_custom_role(p_org_id uuid,p_key text,p_name_en text,p_name_th text,p_permissions text[])
returns text language plpgsql security definer set search_path='' as $$
declare actor uuid:=auth.uid(); keys text[]; role_key_value text; en text:=btrim(p_name_en); th text:=btrim(p_name_th); next_position smallint;
begin
  if actor is null or p_org_id is null then raise exception 'Invalid custom role'; end if;
  if not private.is_org_staff(p_org_id) then raise exception 'Only an owner or admin can manage custom roles'; end if;
  if en is null or th is null or length(en) not between 1 and 60 or length(th) not between 1 and 60 then raise exception 'Role names need 1 to 60 characters'; end if;
  select array_agg(distinct k order by k) into keys from unnest(coalesce(p_permissions,'{}'::text[])) k;
  keys:=coalesce(keys,'{}'::text[]);
  if cardinality(keys)>200 or exists(select 1 from unnest(keys) k where k is null
      or split_part(k,':',2) not in ('access','create','edit','approve','delete')
      or not exists(select 1 from public.permissions p where p.key=k)
      or not (split_part(k,':',1)||':access'=any(keys))) then
    raise exception 'Choose known module permissions with view access';
  end if;
  if p_key is null then
    role_key_value:='custom_'||substr(replace(gen_random_uuid()::text,'-',''),1,12);
    lock table public.roles in share row exclusive mode;
    select coalesce(max(position),10)+1 into next_position from public.roles;
    insert into public.roles(key,name_en,name_th,base_role,position,org_id) values(role_key_value,en,th,'member',next_position,p_org_id);
  else
    role_key_value:=p_key;
    perform 1 from public.roles where key=p_key and org_id=p_org_id for update;
    if not found then raise exception 'Custom role not found'; end if;
    update public.roles set name_en=en, name_th=th where key=p_key;
  end if;
  delete from public.role_permissions where role_key=role_key_value;
  insert into public.role_permissions(role_key,permission_key) select role_key_value,k from unnest(keys) k;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,actor,'role',null,case when p_key is null then 'custom_role_created' else 'custom_role_updated' end,
      'Custom role permissions saved',jsonb_build_object('role',role_key_value,'permissions',cardinality(keys)));
  return role_key_value;
end;
$$;

create function private.has_module_action(p_org_id uuid,p_module text,p_action text)
returns boolean language sql stable security definer set search_path='' as $$
  select p_action in ('access','create','edit','approve','delete')
    and private.is_org_member(p_org_id)
    and exists(select 1 from public.user_roles ur join public.roles r on r.key=ur.role_key
      join public.role_permissions rp on rp.role_key=ur.role_key
      where ur.org_id=p_org_id and ur.user_id=auth.uid() and (r.org_id is null or r.org_id=p_org_id)
        and rp.permission_key=p_module||':access')
    and exists(select 1 from public.user_roles ur join public.roles r on r.key=ur.role_key
      join public.role_permissions rp on rp.role_key=ur.role_key
      where ur.org_id=p_org_id and ur.user_id=auth.uid() and (r.org_id is null or r.org_id=p_org_id)
        and rp.permission_key=p_module||':'||p_action);
$$;
revoke all on function private.has_module_action(uuid,text,text) from public,anon,service_role;
grant execute on function private.has_module_action(uuid,text,text) to authenticated;

create function private.require_module_action(p_org_id uuid,p_module text,p_action text)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.has_module_action(p_org_id,p_module,p_action) then
    raise exception 'Module action permission required' using errcode='42501';
  end if;
end;
$$;
revoke all on function private.require_module_action(uuid,text,text) from public,anon,service_role;
grant execute on function private.require_module_action(uuid,text,text) to authenticated;

-- Read policies and write triggers share this registry; record-linked rows use their record module.
-- Dashboard, company world and blueprint have no independent write tables; imports write destination modules.
-- Catalog, account settings, idempotency receipts and integration inboxes retain their existing dedicated gates.
create function private.module_for_table(p_table text,p_row jsonb default '{}'::jsonb)
returns text language sql stable security definer set search_path='' as $$
  select case
    when p_table in ('clinic_patients','clinic_fhir_resources','clinic_fhir_imports','clinic_fhir_links') then 'clinic'
    when p_table='payroll_tax_certificates' then 'payroll'
    when p_table='inbox_sla_cycles' then 'crm_inbox'
    when p_table='ai_outputs' then case when p_row->>'entity'='deal' then 'deals' when p_row->>'entity'='meeting' and p_row->>'kind'='meeting_intake' then 'intake' end
    when p_table='saved_views' then case when p_row->>'module' in ('deals','finance','clients','quotes','timesheets','projects','purchases','vendors','inventory') then p_row->>'module' end
    when p_table='activities' and p_row->>'record_type' is null and p_row->>'client_id' is null and p_row->>'deal_id' is null then null
    when p_table in ('activities','record_notes','record_attachments','document_public_refs','document_sections','ocr_documents') and p_row='{}'::jsonb then null
    when p_table in ('activities','record_notes','record_attachments','document_public_refs','document_sections','ocr_documents') then
      case coalesce(p_row->>'record_type',case when p_table='document_public_refs' then p_row->>'kind' end,p_row->>'entity',case when p_row->>'deal_id' is not null then 'deal' when p_row->>'client_id' is not null then 'client' when p_row->>'quote_id' is not null then 'quote' when p_row->>'invoice_id' is not null then 'invoice' when p_row->>'purchase_order_id' is not null then 'purchase_order' end)
        when 'client' then 'clients' when 'deal' then 'deals' when 'quote' then 'quotes'
        when 'invoice' then 'finance' when 'subscription' then 'finance' when 'project' then 'projects'
        when 'receipt' then 'inventory' when 'delivery' then 'inventory' when 'vendor' then 'vendors' when 'purchase_order' then 'purchases' when 'expense_claim' then 'expenses'
        else 'calendar' end
    when p_table in ('clients','contacts','crm_tags','crm_tag_links') then 'clients'
    when p_table in ('inbox_connections','inbox_credentials','inbox_threads','inbox_identities','inbox_messages','inbox_notes','inbox_reads','inbox_quick_replies','inbox_sla_policies','zaapi_connections','zaapi_conversation_links') then 'crm_inbox'
    when p_table in ('deals','deal_lost_reasons','lead_scoring_rules','lead_assignment_rules','lead_routing_settings','lead_assignment_history') then 'deals'
    when p_table in ('telesale_scripts','telesale_campaigns','telesale_queue','telesale_calls','telesale_devices','telesale_recordings','telesale_settings','telesale_dispositions','telesale_targets') then 'telesale'
    when p_table in ('quotes','quote_items') then 'quotes'
    when p_table in ('warehouses','stock_moves','stock_counts','stock_lots','stock_lot_moves','stock_transfers','stock_balances','stock_documents','stock_document_lines','warehouse_reorder_rules','product_vendor_lead_times','scheduled_replenishment_runs') then 'inventory'
    when p_table in ('purchase_orders','purchase_order_items','purchase_item_warehouses','vendor_bill_matches','vendor_return_credit_sources','vendor_payment_runs','vendor_payment_run_items','purchase_withholdings') then 'purchases'
    when p_table in ('vendors') then 'vendors'
    when p_table in ('products') then 'products'
    when p_table in ('projects','project_tasks','milestones','work_routing','work_routing_budgets','work_routing_overrides') then 'projects'
    when p_table in ('time_entries','time_billing_requests') then 'timesheets'
    when p_table in ('invoices','invoice_items','invoice_line_stock','invoice_snapshots','invoice_issue_requests','payments','payment_allocations','payment_claims','payment_slips','portal_claim_requests','costs','subscriptions','subscription_occurrences','credit_notes','credit_note_lines','finance_lock_reopen_requests','journal_entries','journal_lines','gl_accounts','fixed_assets','fixed_asset_postings','bank_lines','bank_accounts','bank_statements','exchange_rates','org_branches','payment_reminder_settings','customer_reminder_preferences','draft_close_acceptance_requests','credit_overrides','accounting_connections','accounting_sync_map','pos_shifts','pos_cash_movements','pos_returns','pos_checkout_requests','month_end_templates','month_end_tasks','commission_plans','invoice_commission_assignments','member_cost_rates','payment_reminder_deliveries') then 'finance'
    when p_table in ('expense_claims','expense_lines') then 'expenses'
    when p_table in ('report_schedules') then 'reports'
    when p_table in ('template_categories','automation_templates') then 'templates'
    when p_table in ('agent_conversations','agent_ocr_results','agent_memory_proposals','agent_memories','agent_profiles','agent_approvals') then 'assistant'
    when p_table in ('ocr_vendor_templates') then 'documents'
    when p_table in ('lead_forms','lead_submissions') then 'intake'
    when p_table in ('outbound_events','reminders') then 'automation'
    when p_table in ('company_ranking_settings','company_ranking_opt_out','company_quiz_questions','company_quiz_answers','company_game_sessions','company_game_solutions','company_points_ledger') then 'company_games'
    when p_table in ('org_departments','org_positions') then 'organization'
    when p_table in ('network_devices','network_policy') then 'network'
    when p_table in ('video_meeting_settings','video_meeting_turn_secrets','video_meetings','video_meeting_participants','video_meeting_signals','video_meeting_messages','video_meeting_recordings') then 'meetings'
    when p_table in ('chat_channels','chat_channel_members','chat_messages','chat_reactions') then 'chat'
    when p_table in ('drive_folders','drive_files','drive_file_versions','drive_shares','drive_settings') then 'drive'
    when p_table in ('okr_objectives','okr_key_results','okr_check_ins','kpis','kpi_readings') then 'okrs'
    when p_table in ('ticket_board_columns','ticket_sprints','tickets','ticket_comments','ticket_attachments','ticket_time_links') then 'tickets'
    when p_table in ('work_proposals') then 'work'
    when p_table in ('notification_preferences') then 'notifications'
    when p_table in ('hr_leave_allowances','hr_leave_requests','hr_ssf_policies','hr_ssf_employees','hr_ssf_monthly_wages','hr_employee_records','hr_employee_documents') then 'hr'
    when p_table in ('knowledge_notes','knowledge_note_links','knowledge_daily_entries','knowledge_note_comments') then 'notes'
    when p_table in ('payroll_pay_setups','payroll_runs','payroll_payslips','payroll_tax_profiles') then 'payroll'
    when p_table in ('health_records','health_care_team','break_glass_settings','break_glass_grants','break_glass_reviews','research_export_grants','research_exports','clinic_visit_notes','clinic_visit_note_versions','clinic_visit_note_attachments') then 'records'
    when p_table in ('clinic_services','clinic_rooms','clinic_schedule_hours','clinic_appointments','clinic_settings','clinic_days_off','clinic_waitlist') then 'appointments'
    when p_table='audit_crosschecks' then 'audit'
    when p_table='notifications' then 'notifications'
    when p_table='ticket_notifications' then 'tickets'
    when p_table='drive_access_log' then 'drive'
    when p_table='ticket_events' then 'tickets'
    when p_table in ('report_deliveries') then 'reports'
    else (select r.write_modules[1] from private.guardrail_table_rules r where r.schema_name='public' and r.table_name=p_table and r.access_kind='module' and cardinality(r.write_modules)=1) end;
$$;
revoke all on function private.module_for_table(text,jsonb) from public,anon,service_role;
grant execute on function private.module_for_table(text,jsonb) to authenticated;

create function private.guard_module_action()
returns trigger language plpgsql security definer set search_path='' as $$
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
  -- Unlinked activities are shared by work, meetings and the global activity feed under their existing RLS.
  if tg_table_name='activities' and row_data->>'record_type' is null
      and row_data->>'client_id' is null and row_data->>'deal_id' is null then
    if tg_op='UPDATE' and (old_data->>'record_type' is not null or old_data->>'client_id' is not null or old_data->>'deal_id' is not null) then
      perform private.require_module_action(old.org_id,private.module_for_table(tg_table_name,old_data),'edit');
    end if;
    if tg_op='DELETE' then return old; end if;
    return new;
  end if;
  -- Document content can be added while creating or editing, and removed while editing or deleting.
  if tg_table_name in ('quote_items','invoice_items','purchase_order_items','expense_lines','journal_lines','credit_note_lines','stock_document_lines','document_sections','clinic_visit_note_versions','drive_file_versions','commission_plan_members','commission_plan_excluded_products') then
    if tg_op='INSERT' and not private.has_module_action(target_org,module_key,'create') then action_key:='edit'; end if;
    if tg_op='DELETE' and not private.has_module_action(target_org,module_key,'delete') then action_key:='edit'; end if;
  end if;
  if tg_table_name in ('drive_shares','notification_preferences','inbox_reads','inbox_quick_replies','company_ranking_opt_out','payment_slip_corrections','year_end_preferences','clinic_settings','clinic_fhir_links') then action_key:='edit'; end if;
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
  if tg_table_name='customer_migration_batches' and tg_op<>'DELETE' then
    action_key:=case row_data->>'state' when 'approved' then 'approve' when 'imported' then 'create' when 'reverted' then 'delete' else action_key end;
  end if;
  perform private.require_module_action(target_org,module_key,action_key);
  if tg_op='UPDATE' and (new.org_id is distinct from old.org_id or private.module_for_table(tg_table_name,old_data) is distinct from module_key)
      and not (tg_table_name='activities' and old_data->>'record_type' is null and old_data->>'client_id' is null and old_data->>'deal_id' is null) then
    perform private.require_module_action(old.org_id,private.module_for_table(tg_table_name,old_data),action_key);
  end if;
  if tg_op='DELETE' then return old; end if;
  return new;
end;
$$;
revoke all on function private.guard_module_action() from public,anon,authenticated,service_role;

-- Restrictive policies compose with each table's existing tenant, author and capability policies.
do $$
declare t record;
begin
  for t in select c.relname from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
      where n.nspname='public' and c.relkind='r'
        and exists(select 1 from pg_catalog.pg_attribute a where a.attrelid=c.oid and a.attname='org_id' and not a.attisdropped)
        and (private.module_for_table(c.relname) is not null or c.relname in ('activities','record_notes','record_attachments','document_public_refs','document_sections','saved_views','ocr_documents','ai_outputs'))
  loop
    if t.relname='activities' then
      execute 'create policy module_view on public.activities as restrictive for select to authenticated using((record_type is null and client_id is null and deal_id is null) or private.has_module_action(org_id,private.module_for_table(''activities'',to_jsonb(activities)),''access''))';
    else
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using(private.has_module_action(org_id,private.module_for_table(%L,to_jsonb(%I)),''access''))',t.relname,t.relname,t.relname);
    end if;
    -- Append-only telemetry is produced by commands across modules and has its own write gates.
    if t.relname not in ('audit_log','security_events','drive_access_log','ticket_events','report_deliveries','lead_assignment_history') then
      execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()',t.relname);
    end if;
  end loop;
end;
$$;

-- Consent withdrawal writes the shared vault, so enforce its CRM action at the command boundary.
create or replace function public.unsubscribe_marketing_contact(p_org uuid,p_contact uuid) returns boolean
language plpgsql security definer set search_path='' as $$
declare previous boolean; event_id uuid;
begin
  perform private.require_module_action(p_org,'clients','edit');
  if not private.customer_segments_access(p_org) then raise exception 'Client access required' using errcode='42501'; end if;
  -- Same workspace lock as public.privacy_command, so a withdrawal cannot race a consent change.
  perform 1 from public.organizations where id=p_org for update;
  if not exists(select 1 from public.contacts where org_id=p_org and id=p_contact) then
    raise exception 'Contact not found' using errcode='P0002';
  end if;
  select granted into previous from public.privacy_consents
    where org_id=p_org and subject_id=p_contact and purpose='marketing';
  if previous is false then return false; end if;
  insert into public.privacy_consents(org_id,subject_id,purpose,granted,explicit,notice_ref)
    values(p_org,p_contact,'marketing',false,false,'crm-unsubscribe')
    on conflict(org_id,subject_id,purpose) do update set granted=false,changed_at=now()
    returning id into event_id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org,auth.uid(),'privacy_consent',event_id,'consent','Marketing consent withdrawn (unsubscribe)',
      jsonb_build_object('id',event_id,'purpose','marketing','previousGranted',previous,'granted',false,'source','crm_unsubscribe'));
  return true;
end $$;

create or replace function public.decide_video_meeting_admission(
  p_org uuid,
  p_meeting uuid,
  p_user uuid,
  p_decision text
)
returns void
language plpgsql
security definer
set search_path = ''
as $$
begin
  perform private.require_module_action(p_org,'meetings','approve');
  if not private.is_meeting_host(p_org, p_meeting) then
    raise exception 'Not permitted' using errcode = '42501';
  end if;
  if p_decision not in ('admitted', 'denied') then
    raise exception 'Invalid admission decision' using errcode = '22023';
  end if;
  if not exists (select 1 from public.memberships where org_id = p_org and user_id = p_user) then
    raise exception 'Participant is not a workspace member' using errcode = '22023';
  end if;

  insert into public.video_meeting_participants (
    org_id, meeting_id, user_id, role, invited, admission_status
  ) values (
    p_org, p_meeting, p_user, 'attendee', (p_decision = 'admitted'), p_decision
  )
  on conflict (meeting_id, user_id) do update set
    admission_status = p_decision;
end;
$$;

create or replace function public.confirm_ocr_document(p_org_id uuid,p_document jsonb,p_attachment jsonb)
returns uuid language plpgsql security definer set search_path='' as $$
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
  perform private.require_module_action(p_org_id,'documents','approve');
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
$$;

create or replace function public.update_video_meeting_presence(
  p_org uuid,
  p_meeting uuid,
  p_session uuid,
  p_joined boolean,
  p_audio boolean default true,
  p_video boolean default true,
  p_screen boolean default false,
  p_consent text default null
)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  actor uuid := (select auth.uid());
  m public.video_meetings;
begin
  perform private.require_module_action(p_org,'meetings','edit');
  if actor is null or not private.is_meeting_admitted(p_org, p_meeting) then
    raise exception 'Not permitted' using errcode = '42501';
  end if;
  if p_consent is not null and p_consent not in ('pending', 'granted', 'declined') then
    raise exception 'Invalid recording consent' using errcode = '22023';
  end if;

  select * into m
  from public.video_meetings
  where org_id = p_org and id = p_meeting
  for update;

  if not found then
    raise exception 'Meeting not found' using errcode = 'P0002';
  end if;
  if p_joined and m.status in ('cancelled', 'ended') then
    raise exception 'Meeting has ended' using errcode = 'P0001';
  end if;

  insert into public.video_meeting_participants (
    org_id,
    meeting_id,
    user_id,
    role,
    invited,
    admission_status,
    recording_consent,
    peer_session_id,
    joined_at,
    last_seen_at,
    audio_enabled,
    video_enabled,
    screen_sharing
  ) values (
    p_org,
    p_meeting,
    actor,
    case when m.organizer_id = actor then 'host' else 'attendee' end,
    true,
    'admitted',
    coalesce(p_consent, 'pending'),
    case when p_joined then p_session else null end,
    case when p_joined then now() else null end,
    case when p_joined then now() else null end,
    p_audio,
    p_video,
    case when p_joined then p_screen else false end
  )
  on conflict (meeting_id, user_id) do update set
    peer_session_id = case when p_joined then p_session else null end,
    joined_at = case
      when p_joined then coalesce(public.video_meeting_participants.joined_at, now())
      else public.video_meeting_participants.joined_at
    end,
    last_seen_at = case when p_joined then now() else null end,
    audio_enabled = p_audio,
    video_enabled = p_video,
    screen_sharing = case when p_joined then p_screen else false end,
    recording_consent = coalesce(p_consent, public.video_meeting_participants.recording_consent);

  if p_joined and m.status = 'scheduled' then
    update public.video_meetings
    set status = 'live', updated_at = now()
    where org_id = p_org and id = p_meeting and status = 'scheduled';
  end if;

  delete from public.video_meeting_signals
  where org_id = p_org
    and meeting_id = p_meeting
    and created_at < now() - interval '10 minutes';
end;
$$;

create or replace function public.request_video_meeting_admission(
  p_org uuid,
  p_meeting uuid
)
returns text
language plpgsql
security definer
set search_path = ''
as $$
declare
  actor uuid := (select auth.uid());
  m public.video_meetings;
  existing public.video_meeting_participants;
begin
  perform private.require_module_action(p_org,'meetings','create');
  if actor is null or not private.is_org_member(p_org) then
    raise exception 'Not permitted' using errcode = '42501';
  end if;

  select * into m
  from public.video_meetings
  where org_id = p_org and id = p_meeting
  for share;

  if not found then
    raise exception 'Meeting not found' using errcode = 'P0002';
  end if;
  if m.status in ('cancelled', 'ended') then
    raise exception 'Meeting is no longer active' using errcode = 'P0001';
  end if;

  if m.organizer_id = actor then
    insert into public.video_meeting_participants (org_id, meeting_id, user_id, role, invited, admission_status)
    values (p_org, p_meeting, actor, 'host', true, 'admitted')
    on conflict (meeting_id, user_id) do update set
      role = 'host',
      admission_status = 'admitted';
    return 'admitted';
  end if;

  if private.chat_huddle_admit(p_meeting) then
    return 'admitted';
  end if;

  select * into existing
  from public.video_meeting_participants
  where org_id = p_org and meeting_id = p_meeting and user_id = actor
  for update;

  if found then
    return existing.admission_status;
  end if;

  insert into public.video_meeting_participants (
    org_id, meeting_id, user_id, role, invited, admission_status
  ) values (
    p_org, p_meeting, actor, 'attendee', false, 'waiting'
  );
  return 'waiting';
end;
$$;

create or replace function public.register_mobile_push(p_org_id uuid,p_device_token text,p_language text)
returns void language plpgsql security definer set search_path='' as $$
declare current_session uuid := private.require_account_session();
begin
  perform private.require_module_action(p_org_id,'notifications','edit');
  perform 1 from auth.sessions where id=current_session for update;
  if not found or exists(select 1 from private.mobile_push_workspaces
    where session_id=current_session and org_id is distinct from p_org_id) then
    raise exception 'Notification workspace changed' using errcode='42501';
  end if;
  if not private.is_org_member(p_org_id) or not ('notifications:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Notification access denied' using errcode='42501';
  end if;
  perform 1 from public.memberships where org_id=p_org_id and user_id=auth.uid() for update;
  delete from private.mobile_push_devices d where d.session_id is null or not exists (
    select 1 from auth.sessions s where s.id=d.session_id and (s.not_after is null or s.not_after>now()));
  update private.mobile_push_devices set language=p_language
    where org_id=p_org_id and user_id=auth.uid() and device_token=p_device_token and session_id=current_session;
  if found then return; end if;
  delete from private.mobile_push_devices where org_id=p_org_id and user_id=auth.uid();
  insert into private.mobile_push_devices(org_id,user_id,device_token,language,session_id)
    values(p_org_id,auth.uid(),p_device_token,p_language,current_session);
end;
$$;

create or replace function public.refresh_mobile_push(p_org_id uuid,p_device_token text,p_language text)
returns boolean language plpgsql security definer set search_path='' as $$
declare current_session uuid := private.require_account_session(); device private.mobile_push_devices;
begin
  perform private.require_module_action(p_org_id,'notifications','edit');
  if not private.is_org_member(p_org_id) or not ('notifications:access'=any(public.my_permissions(p_org_id))) then
    raise exception 'Notification access denied' using errcode='42501';
  end if;
  select * into device from private.mobile_push_devices where org_id=p_org_id and user_id=auth.uid()
    and session_id=current_session for update;
  if not found then return false; end if;
  if device.device_token<>p_device_token then
    delete from private.mobile_push_deliveries where device_id=device.id;
  end if;
  update private.mobile_push_devices set device_token=p_device_token,language=p_language where id=device.id;
  return true;
end;
$$;

create or replace function public.decide_purchase_order(p_org_id uuid,p_order_id uuid,p_decision text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare po public.purchase_orders; note text:=nullif(btrim(p_note),'');
begin
  perform private.require_module_action(p_org_id,'purchases','approve');
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may approve purchases';end if;
  if char_length(note)>2000 then raise exception 'Enter a note of up to 2,000 characters';end if;
  if p_decision='approve' then
    perform public.approve_purchase_order(p_org_id,p_order_id);
    update public.purchase_orders set approval_note=note,rejected_by=null,rejected_at=null,rejection_note=null,rejection_snapshot=null
      where org_id=p_org_id and id=p_order_id;
  elsif p_decision='reject' then
    if note is null then raise exception 'Rejection reason required';end if;
    select * into po from public.purchase_orders where org_id=p_org_id and id=p_order_id for no key update;
    if not found or po.status not in ('draft','sent') then raise exception 'Draft or sent purchase order required';end if;
    update public.purchase_orders set approved_by=null,approved_at=null,approval_snapshot=null,approval_note=null,
      rejected_by=auth.uid(),rejected_at=now(),rejection_note=note,rejection_snapshot=private.purchase_approval_content(p_org_id,po.id)
      where org_id=p_org_id and id=po.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org_id,auth.uid(),'purchase_order',po.id,'rejected','Rejected current purchase content: '||note);
  else raise exception 'Invalid decision';
  end if;
end;
$$;

create or replace function public.decide_vendor_bill(p_org_id uuid,p_match_id uuid,p_decision text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare bill public.vendor_bill_matches; note text:=nullif(btrim(p_note),'');
begin
  perform private.require_module_action(p_org_id,'purchases','approve');
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may approve vendor bills';end if;
  if char_length(note)>2000 then raise exception 'Enter a note of up to 2,000 characters';end if;
  if p_decision='approve' then
    perform public.approve_vendor_bill(p_org_id,p_match_id);
    update public.vendor_bill_matches set approval_note=coalesce(note,approval_note),rejected_by=null,rejected_at=null,rejection_note=null
      where org_id=p_org_id and id=p_match_id and approved_at is not null;
  elsif p_decision='reject' then
    if note is null then raise exception 'Rejection reason required';end if;
    select * into bill from public.vendor_bill_matches where org_id=p_org_id and id=p_match_id and kind='bill' for update;
    if not found then raise exception 'Vendor bill unavailable';end if;
    if bill.match_status<>'variance' then raise exception 'Only variance bills need approval';end if;
    if bill.approved_at is not null then raise exception 'An approved bill cannot be rejected';end if;
    update public.vendor_bill_matches set rejected_by=auth.uid(),rejected_at=now(),rejection_note=note where org_id=p_org_id and id=bill.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(p_org_id,auth.uid(),'purchase_order',bill.purchase_order_id,'vendor_bill_rejected','Rejected held vendor bill: '||note,jsonb_build_object('matchId',bill.id));
  else raise exception 'Invalid decision';
  end if;
end;
$$;

create or replace function public.decide_quote_discount(p_org_id uuid,p_quote_id uuid,p_decision text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare q public.quotes; subtotal bigint; note text:=nullif(btrim(p_note),'');
begin
  perform private.require_module_action(p_org_id,'quotes','approve');
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may decide discounts';end if;
  if p_decision is null or p_decision not in ('approve','reject') then raise exception 'Invalid decision';end if;
  if p_decision='reject' and note is null then raise exception 'Rejection reason required';end if;
  if char_length(note)>2000 then raise exception 'Enter a note of up to 2,000 characters';end if;
  select * into q from public.quotes where org_id=p_org_id and id=p_quote_id for no key update;
  if not found or q.status not in ('draft','sent') then raise exception 'Draft or sent quote required';end if;
  if q.discount_satang<=0 then raise exception 'This quote has no discount to decide';end if;
  select coalesce(sum(amount_satang),0)::bigint into subtotal from public.quote_items where org_id=p_org_id and quote_id=q.id;
  perform set_config('bbn.quote_discount_decision','on',true);
  update public.quotes set discount_decision=case p_decision when 'approve' then 'approved' else 'rejected' end,
    discount_decided_by=auth.uid(),discount_decided_at=now(),discount_decision_note=note,
    discount_decided_satang=q.discount_satang,discount_decided_subtotal_satang=subtotal
    where org_id=p_org_id and id=q.id;
  perform set_config('bbn.quote_discount_decision','',true);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'quote',q.id,case p_decision when 'approve' then 'discount_approved' else 'discount_rejected' end,
      case p_decision when 'approve' then 'Approved the discount on quote ' else 'Rejected the discount on quote ' end||q.number||coalesce(': '||note,''));
end;
$$;

create or replace function public.approve_expense_claim(p_org_id uuid,p_claim_id uuid,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare note text:=nullif(btrim(p_note),'');
begin
  perform private.require_module_action(p_org_id,'expenses','approve');
  if char_length(note)>2000 then raise exception 'Enter a note of up to 2,000 characters';end if;
  perform public.transition_expense_claim(p_org_id,p_claim_id,'approved');
  if note is not null then
    update public.expense_claims set decision_note=note
      where org_id=p_org_id and id=p_claim_id and status='approved' and decided_by=auth.uid();
  end if;
end;
$$;

-- Commands introduced after the original role matrix still enforce actions at their RPC boundary.
do $$
declare patch record; original text; corrected text;
begin
  for patch in select * from (values
    ('public.save_clinic_note_template(uuid,text,text,text,jsonb,boolean)',
     '  perform private.require_module_action(p_org,''records'',''edit'');'),
    ('public.customer_migration(uuid,text,jsonb)',
     E'  if p_command in (''approve'',''import'',''rollback'') then\n    perform private.require_module_action(p_org_id,''import'',case p_command when ''approve'' then ''approve'' when ''rollback'' then ''delete'' else ''create'' end);\n  end if;')
  ) as patches(signature,guard)
  loop
    original:=pg_get_functiondef(patch.signature::regprocedure);
    corrected:=replace(original,E'\nbegin\n',E'\nbegin\n'||patch.guard||E'\n');
    if corrected=original then raise exception 'Expected command entry point in %',patch.signature; end if;
    execute corrected;
  end loop;
end;
$$;
