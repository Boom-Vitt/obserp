insert into private.guardrail_table_rules values
 ('public','bank_line_allocations','module','{finance}','{finance}','Finance module plus existing reconciliation authority and command-only allocation writes');
create policy guardrail_session on public.bank_line_allocations as restrictive for all to authenticated
 using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.bank_line_allocations as restrictive for select to authenticated
 using (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_insert on public.bank_line_allocations as restrictive for insert to authenticated
 with check (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_update on public.bank_line_allocations as restrictive for update to authenticated
 using (private.has_any_module(org_id,'{finance}'::text[])) with check (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_delete on public.bank_line_allocations as restrictive for delete to authenticated
 using (private.has_any_module(org_id,'{finance}'::text[]));
