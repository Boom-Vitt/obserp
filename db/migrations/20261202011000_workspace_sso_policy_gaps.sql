-- These workspace tables were created after the bulk SSO sweep (20261122150000)
-- without the restrictive workspace SSO policy. supabase/audit/guardrails.sql now
-- reports any workspace table that lacks it, so later tables cannot miss it silently.
do $$ declare t text; begin
  foreach t in array array['chat_feed_reads','chat_huddles','chat_presence','chat_reminders','chat_saved_messages',
    'chat_scheduled_messages','chat_sections','chat_thread_reads','migration_batches','migration_records',
    'notification_defaults','purchase_requisitions','purchase_requisition_items','retention_ticket_attachment_queue'] loop
    execute format('drop policy if exists workspace_sso_session on public.%I',t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id))',t);
  end loop;
end $$;
