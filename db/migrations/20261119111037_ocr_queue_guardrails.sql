insert into private.guardrail_table_rules values
 ('public','ocr_review_queue','module','{documents}'::text[],'{documents}'::text[],'Pending OCR evidence and reviewer drafts require the documents module plus existing own-member or shared finance RLS');
create policy guardrail_session on public.ocr_review_queue as restrictive for all to authenticated
 using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.ocr_review_queue as restrictive for select to authenticated
 using (private.has_any_module(org_id,'{documents}'::text[]));
create policy guardrail_module_insert on public.ocr_review_queue as restrictive for insert to authenticated
 with check (private.has_any_module(org_id,'{documents}'::text[]));
create policy guardrail_module_update on public.ocr_review_queue as restrictive for update to authenticated
 using (private.has_any_module(org_id,'{documents}'::text[])) with check (private.has_any_module(org_id,'{documents}'::text[]));
create policy guardrail_module_delete on public.ocr_review_queue as restrictive for delete to authenticated
 using (private.has_any_module(org_id,'{documents}'::text[]));
