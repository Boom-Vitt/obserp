-- Preserve action, service/site scope and the deletion prohibition as additional
-- restrictive policies. Keep the catalog-wide module gate independently auditable.
alter policy guardrail_module_read on public.hospital_longstay_contracts rename to longstay_scope_read;
alter policy guardrail_module_insert on public.hospital_longstay_contracts rename to longstay_scope_insert;
alter policy guardrail_module_update on public.hospital_longstay_contracts rename to longstay_scope_update;
alter policy guardrail_module_delete on public.hospital_longstay_contracts rename to longstay_scope_delete;
create policy guardrail_module_read on public.hospital_longstay_contracts as restrictive for select to authenticated
  using (org_id=any((select private.module_org_ids('{longstay}'))::uuid[]));
create policy guardrail_module_insert on public.hospital_longstay_contracts as restrictive for insert to authenticated
  with check (org_id=any((select private.module_org_ids('{longstay}'))::uuid[]));
create policy guardrail_module_update on public.hospital_longstay_contracts as restrictive for update to authenticated
  using (org_id=any((select private.module_org_ids('{longstay}'))::uuid[]))
  with check (org_id=any((select private.module_org_ids('{longstay}'))::uuid[]));
create policy guardrail_module_delete on public.hospital_longstay_contracts as restrictive for delete to authenticated
  using (org_id=any((select private.module_org_ids('{longstay}'))::uuid[]));

create index erp_ar_quote_receipts_actor_idx on private.erp_ar_quote_receipts(actor_id);
create index erp_ar_quote_receipts_invoice_idx on private.erp_ar_quote_receipts(org_id,invoice_id);
