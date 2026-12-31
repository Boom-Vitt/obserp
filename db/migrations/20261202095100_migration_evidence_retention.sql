-- Retention and subject erasure for #216 migration evidence (#256 design: a period per category
-- with no default, a dry run that counts and changes nothing, one count-only audit entry per real
-- workspace pass).
--
--   migration_evidence   legacy rows kept by migration batches (customers and data migration),
--                        counted from the batch's last state change. An approved batch that was
--                        never imported is deleted; a reverted batch keeps only its metadata; an
--                        imported batch keeps its metadata and source identity (for idempotent
--                        re-runs) once the cutover is signed, and keeps everything before that so
--                        it can still be reconciled and reverted.
--
-- Erasing a customer (erase_person) also replaces the customer's legacy row and import snapshot
-- with an erased marker.

alter table public.personal_data_retention
  drop constraint personal_data_retention_category_check,
  add constraint personal_data_retention_category_check check(category in
    ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls','assistant_threads','project_attachments',
     'former_members','ticket_attachments','expense_attachments','ocr_artifacts','telesale_call_notes','assistant_memories','assistant_approvals',
     'migration_evidence'));

alter table public.migration_batches add column evidence_erased_at timestamptz;
alter table public.customer_migration_batches add column evidence_erased_at timestamptz;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('migration_batches','evidence_erased_at','internal','metadata',false),
  ('customer_migration_batches','evidence_erased_at','internal','metadata',false);

create function private.apply_migration_retention(p_org uuid,p_dry_run boolean,p_limit integer) returns integer
language plpgsql set search_path='' as $$
declare cutoff timestamptz := private.personal_data_cutoff(p_org,'migration_evidence'); locked boolean; data_ids uuid[]; customer_ids uuid[];
begin
  if cutoff is null then return 0; end if;
  locked := exists(select 1 from public.migration_cutovers where org_id=p_org and locked_at is not null);
  select coalesce(array_agg(due.id),'{}') into data_ids from (
    select id from public.migration_batches where org_id=p_org and evidence_erased_at is null
      and coalesce(reverted_at,imported_at,approved_at)<cutoff and (state<>'imported' or locked)
    order by coalesce(reverted_at,imported_at,approved_at),id limit p_limit for update skip locked) due;
  select coalesce(array_agg(due.id),'{}') into customer_ids from (
    select id from public.customer_migration_batches where org_id=p_org and evidence_erased_at is null
      and coalesce(reverted_at,imported_at,approved_at)<cutoff and (state<>'imported' or locked)
    order by coalesce(reverted_at,imported_at,approved_at),id limit p_limit for update skip locked) due;
  if not p_dry_run then
    delete from public.migration_batches where org_id=p_org and id=any(data_ids) and state='approved';
    update public.migration_batches set rows='[]',evidence_erased_at=now() where org_id=p_org and id=any(data_ids);
    update public.migration_records set snapshot=null where org_id=p_org and batch_id=any(data_ids);
    delete from public.customer_migration_batches where org_id=p_org and id=any(customer_ids) and state='approved';
    update public.customer_migration_batches set rows='[]',evidence_erased_at=now() where org_id=p_org and id=any(customer_ids);
    update public.customer_migration_records set snapshot='{}' where org_id=p_org and batch_id=any(customer_ids);
    perform private.personal_data_audit(p_org,'migration_retention_run',null,
      jsonb_build_object('migration_evidence',cardinality(data_ids)+cardinality(customer_ids)));
  end if;
  return cardinality(data_ids)+cardinality(customer_ids);
end $$;
revoke all on function private.apply_migration_retention(uuid,boolean,integer) from public,anon,authenticated,service_role;

-- The customer's legacy row in every batch of its source, and its import snapshot. Reconciliation
-- then shows the row as different and rollback refuses it.
create function private.erase_migration_evidence(p_org uuid,p_client uuid) returns integer
language plpgsql set search_path='' as $$
declare changed integer; n integer;
begin
  update public.customer_migration_batches b set rows=(
      select jsonb_agg(case when exists(select 1 from public.customer_migration_records m where m.org_id=p_org and m.client_id=p_client
          and m.source=b.source and m.source_key=r->>'source_key')
        then jsonb_build_object('row',r->'row','source_key',r->>'source_key','erased',true) else r end order by ord)
      from jsonb_array_elements(b.rows) with ordinality x(r,ord))
    where b.org_id=p_org and exists(select 1 from public.customer_migration_records m, jsonb_array_elements(b.rows) r
      where m.org_id=p_org and m.client_id=p_client and m.source=b.source and m.source_key=r->>'source_key' and r->>'erased' is null);
  get diagnostics changed = row_count;
  update public.customer_migration_records set snapshot='{"erased":true}'
    where org_id=p_org and client_id=p_client and snapshot<>'{"erased":true}';
  get diagnostics n = row_count;
  return changed+n;
end $$;
revoke all on function private.erase_migration_evidence(uuid,uuid) from public,anon,authenticated,service_role;

-- As in 20261119065036_inbox_personal_data_references.sql, plus migration evidence of a customer.
create or replace function public.erase_person(p_org uuid, p_kind text, p_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare result jsonb; parent uuid;
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data erasure denied' using errcode='42501'; end if;
  perform 1 from public.organizations where id=p_org for update;
  if p_id is null or p_kind is null or p_kind not in ('client','contact') then
    raise exception 'Invalid erasure request' using errcode='22023';
  end if;
  if p_kind='client' then
    result:=private.anonymise_client(p_org,p_id);
    result:=jsonb_set(result,'{records}',to_jsonb((result->>'records')::integer+private.erase_migration_evidence(p_org,p_id)));
  else
    select client_id into parent from public.contacts where org_id=p_org and id=p_id for update;
    if not found then raise exception 'Record unavailable' using errcode='P0002'; end if;
    result:=jsonb_build_object('records',private.anonymise_contact(p_org,p_id),
      'keptAccountingRecords',private.client_has_accounting_records(p_org,parent));
  end if;
  perform private.personal_data_audit(p_org,'erased',p_id,result||jsonb_build_object('kind',p_kind));
  return result;
end;
$$;

-- As in 20261202040000_assistant_record_retention.sql, plus migration evidence.
create or replace function public.set_personal_data_retention(p_org uuid,p_category text,p_days integer) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data settings denied' using errcode='42501'; end if;
  -- Expense receipts are accounting evidence: the floor is a conservative choice, not a legal ruling.
  -- Approval records share the 90-day floor of the tool-call trail; it also keeps the current
  -- month's agent budget reservations intact.
  if p_category is null or p_category not in ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls','assistant_threads','project_attachments',
      'former_members','ticket_attachments','expense_attachments','ocr_artifacts','telesale_call_notes','assistant_memories','assistant_approvals',
      'migration_evidence')
    or (p_days is not null and p_days not between 1 and 36500) or (p_category in ('agent_tool_calls','assistant_approvals') and p_days<90)
    or (p_category='expense_attachments' and p_days<3650) then
    raise exception 'Invalid retention setting' using errcode='22023';
  end if;
  perform 1 from public.organizations where id=p_org for update;
  if p_days is null then delete from public.personal_data_retention where org_id=p_org and category=p_category;
  else
    insert into public.personal_data_retention(org_id,category,retain_days,updated_by) values(p_org,p_category,p_days,auth.uid())
      on conflict(org_id,category) do update set retain_days=excluded.retain_days,updated_by=excluded.updated_by,updated_at=now();
  end if;
  perform private.personal_data_audit(p_org,'retention_updated',null,jsonb_build_object('category',p_category,'days',p_days));
end $$;

-- As in 20261122125600_non_crm_retention.sql, plus migration evidence.
create or replace function public.run_personal_data_retention(p_org uuid,p_dry_run boolean default true) returns jsonb
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data retention denied' using errcode='42501'; end if;
  if not coalesce(p_dry_run,true) then perform 1 from public.organizations where id=p_org for update; end if;
  return private.apply_personal_data_retention(p_org,coalesce(p_dry_run,true),500)
    || jsonb_build_object('agent_tool_calls',private.apply_agent_tool_retention(p_org,coalesce(p_dry_run,true),500))
    || private.apply_non_crm_retention(p_org,coalesce(p_dry_run,true),500)
    || jsonb_build_object('migration_evidence',private.apply_migration_retention(p_org,coalesce(p_dry_run,true),500));
end $$;

-- As in 20261202040000_assistant_record_retention.sql, plus migration evidence.
create or replace function public.purge_personal_data(p_limit integer default 200,p_dry_run boolean default false) returns jsonb
language plpgsql security definer set search_path='' as $$
declare workspace uuid; pass jsonb; category text;
  total jsonb:='{"leads":0,"lead_submissions":0,"contacts":0,"channel_messages":0,"agent_tool_calls":0,"assistant_threads":0,"project_attachments":0,"held_records":0,"kept_accounting_attachments":0,"pending_attachments":0,"former_members":0,"ticket_attachments":0,"expense_attachments":0,"ocr_artifacts":0,"telesale_call_notes":0,"assistant_memories":0,"assistant_approvals":0,"migration_evidence":0}';
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Scheduled personal data access denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid personal data batch' using errcode='22023'; end if;
  for workspace in select org_id from public.personal_data_retention union select org_id from public.retention_attachment_queue
    union select org_id from public.retention_ticket_attachment_queue
    union select org_id from public.ocr_review_queue where status='discarded' and not retention_hold order by org_id loop
    if not coalesce(p_dry_run,false) then perform 1 from public.organizations where id=workspace for update; end if;
    pass:=private.apply_personal_data_retention(workspace,coalesce(p_dry_run,false),p_limit)
      || jsonb_build_object('agent_tool_calls',private.apply_agent_tool_retention(workspace,coalesce(p_dry_run,false),p_limit))
      || private.apply_non_crm_retention(workspace,coalesce(p_dry_run,false),p_limit)
      || jsonb_build_object('migration_evidence',private.apply_migration_retention(workspace,coalesce(p_dry_run,false),p_limit));
    for category in select jsonb_object_keys(total) loop
      total:=jsonb_set(total,array[category],to_jsonb((total->>category)::integer+(pass->>category)::integer));
    end loop;
  end loop;
  return total||jsonb_build_object('dryRun',coalesce(p_dry_run,false));
end $$;
