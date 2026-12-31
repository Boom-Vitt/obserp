-- Issue #352: every table the REST API can reach states who may use it.
-- These tables already had row level security enabled with no policy, which
-- PostgreSQL treats as "deny everyone". They are written and read only by
-- SECURITY DEFINER commands and service connections that bypass row level
-- security. This makes that rule explicit. A restrictive policy can only remove
-- access, so behaviour does not change; opening one of these tables later needs
-- a deliberate change to this policy rather than one stray permissive policy.
do $$
declare
  target text;
begin
  foreach target in array array[
    'document_counters', 'finance_lock_reopen_requests', 'integration_receipts',
    'invoice_issue_requests', 'mobile_devices', 'mobile_pairings',
    'payment_command_results', 'portal_claim_requests', 'privacy_consents',
    'privacy_processors', 'privacy_retention', 'privacy_vault',
    'quote_conversion_requests', 'ticket_counters', 'video_meeting_turn_secrets',
    'workspace_requests'
  ] loop
    execute format('drop policy if exists server_only on public.%I', target);
    execute format(
      'create policy server_only on public.%I as restrictive for all to public using (false) with check (false)',
      target
    );
  end loop;
end;
$$;
