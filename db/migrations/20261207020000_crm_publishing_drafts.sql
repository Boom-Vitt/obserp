-- KAN-149: Desk-style drafts for scheduled posts. A draft has no required time, is never claimed by the
-- publishing worker (the claim only takes 'queued'), can be scheduled later, and is the only state staff may delete.

alter table public.crm_publishing_jobs drop constraint crm_publishing_jobs_status_check;
alter table public.crm_publishing_jobs add constraint crm_publishing_jobs_status_check
  check (status in ('draft', 'queued', 'publishing', 'published', 'failed', 'cancelled'));
alter table public.crm_publishing_jobs alter column scheduled_at drop not null;
alter table public.crm_publishing_jobs add constraint crm_publishing_jobs_time_unless_draft
  check (status = 'draft' or scheduled_at is not null);

-- Owner/admin writes now cover drafts: create as draft or queued, edit while draft or queued, move between them or cancel.
drop policy crm_publishing_insert on public.crm_publishing_jobs;
create policy crm_publishing_insert on public.crm_publishing_jobs for insert to authenticated
  with check (private.is_org_member(org_id) and private.is_org_staff(org_id) and created_by = (select auth.uid()) and status in ('draft', 'queued'));
drop policy crm_publishing_update on public.crm_publishing_jobs;
create policy crm_publishing_update on public.crm_publishing_jobs for update to authenticated
  using (private.is_org_member(org_id) and private.is_org_staff(org_id) and status in ('draft', 'queued'))
  with check (private.is_org_member(org_id) and private.is_org_staff(org_id) and status in ('draft', 'queued', 'cancelled'));
grant insert(status) on public.crm_publishing_jobs to authenticated;

-- Only drafts can be deleted; anything that was ever queued keeps its row (cancelled) as the record.
grant delete on public.crm_publishing_jobs to authenticated;
create policy crm_publishing_delete_draft on public.crm_publishing_jobs for delete to authenticated
  using (private.is_org_member(org_id) and private.is_org_staff(org_id) and status = 'draft');
create policy guardrail_module_delete on public.crm_publishing_jobs as restrictive for delete to authenticated
  using (private.has_any_module(org_id, '{crm_inbox}'::text[]));

create index crm_publishing_jobs_drafts on public.crm_publishing_jobs(org_id, updated_at desc) where status = 'draft';
