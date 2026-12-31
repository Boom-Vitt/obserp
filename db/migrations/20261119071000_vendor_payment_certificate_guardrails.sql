insert into private.guardrail_table_rules values
  ('public','vendor_payment_certificates','module','{purchases}','{purchases}','Signed purchase certificates retain staff-only reads and command-only writes'),
  ('public','vendor_signature_checks','server_only','{}','{}','Native raster validation receipts are minted only by the trusted server');

create policy guardrail_session on public.vendor_signature_checks as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));

create policy guardrail_session on public.vendor_payment_certificates as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.vendor_payment_certificates as restrictive for select to authenticated
  using (private.has_any_module(org_id,'{purchases}'::text[]));
create policy guardrail_module_insert on public.vendor_payment_certificates as restrictive for insert to authenticated
  with check (private.has_any_module(org_id,'{purchases}'::text[]));
create policy guardrail_module_update on public.vendor_payment_certificates as restrictive for update to authenticated
  using (private.has_any_module(org_id,'{purchases}'::text[])) with check (private.has_any_module(org_id,'{purchases}'::text[]));
create policy guardrail_module_delete on public.vendor_payment_certificates as restrictive for delete to authenticated
  using (private.has_any_module(org_id,'{purchases}'::text[]));
