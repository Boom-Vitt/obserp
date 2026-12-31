-- Cleanup 266 (T4): drop security definer functions that no code, test or migration calls.
-- Evidence: no reference outside supabase/migrations, no call inside them, no pg_depend dependent,
-- no dynamic RPC name builder that can reach them. The inbox-worker ones served the removed Next.js
-- inbox pump. RESTRICT, so an unexpected dependent fails the migration instead of being dropped.
-- Already gone before this: accept_zaapi_event, disconnect_zaapi, link_zaapi_conversation and
-- save_zaapi_connection (20261111013000); consume/finish/fail_inbox_oauth were renamed to *_inbox_grant
-- (20261111120300) and stay.
DROP FUNCTION IF EXISTS public.cancel_draft_close_acceptance(uuid,uuid) RESTRICT;
DROP FUNCTION IF EXISTS public.cancel_journal_reversal(uuid,uuid) RESTRICT;
DROP FUNCTION IF EXISTS public.crm_audience_connections() RESTRICT;
DROP FUNCTION IF EXISTS public.crm_audience_save(uuid,uuid,jsonb) RESTRICT;
DROP FUNCTION IF EXISTS public.crm_comment_fail(uuid,text) RESTRICT;
DROP FUNCTION IF EXISTS public.crm_comment_record(uuid,uuid,jsonb) RESTRICT;
DROP FUNCTION IF EXISTS public.crm_comment_rules_for(uuid,uuid) RESTRICT;
DROP FUNCTION IF EXISTS public.crm_publishing_attach_rule(uuid) RESTRICT;
DROP FUNCTION IF EXISTS public.crm_publishing_claim(integer) RESTRICT;
DROP FUNCTION IF EXISTS public.crm_publishing_comment(uuid,text) RESTRICT;
DROP FUNCTION IF EXISTS public.crm_publishing_finish(uuid,text,text) RESTRICT;
DROP FUNCTION IF EXISTS public.delete_lead_assignment_rule(uuid,uuid) RESTRICT;
DROP FUNCTION IF EXISTS public.delete_lead_scoring_rule(uuid,uuid) RESTRICT;
DROP FUNCTION IF EXISTS public.hr_ssf_private_access(uuid) RESTRICT;
DROP FUNCTION IF EXISTS public.inbox_bridge_install(text) RESTRICT;
DROP FUNCTION IF EXISTS public.inbox_bridge_save_install(text,text) RESTRICT;
DROP FUNCTION IF EXISTS public.inbox_bridge_set_cursor(text,bigint) RESTRICT;
DROP FUNCTION IF EXISTS public.my_ai_runtime_summary(uuid) RESTRICT;
DROP FUNCTION IF EXISTS public.reassign_inactive_leads(uuid,timestamp with time zone) RESTRICT;
DROP FUNCTION IF EXISTS public.record_sync_crypto_erase(uuid,text,uuid) RESTRICT;
DROP FUNCTION IF EXISTS public.revoke_mcp_work_grant(uuid,uuid,text) RESTRICT;
DROP FUNCTION IF EXISTS public.revoke_mcp_work_token(text) RESTRICT;
DROP FUNCTION IF EXISTS public.rotate_mcp_work_grant(text,text,text,text) RESTRICT;
DROP FUNCTION IF EXISTS public.set_account_segment(text) RESTRICT;
DROP FUNCTION IF EXISTS public.set_lead_assignment_rule_active(uuid,uuid,boolean) RESTRICT;
DROP FUNCTION IF EXISTS public.set_lead_scoring_rule_active(uuid,uuid,boolean) RESTRICT;
DROP FUNCTION IF EXISTS public.update_deal_territory(uuid,uuid,text) RESTRICT;
