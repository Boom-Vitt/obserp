-- #349: clinical payload retention and cross-module subject erasure, on the #256 design (a period
-- per category with no default, a dry run that counts and changes nothing, owner/admin holds, one
-- count-only audit entry per real workspace pass).
--
--   clinical_records  emergency charts: the chart's name and summary, every SOAP version and every
--                     note attachment (name and bytes), counted from the chart's latest clinical
--                     write. Chart, note and version rows, authors and dates stay, so the history
--                     and access log keep their references; the protected values become erased
--                     markers. A held chart is skipped.
--
-- Erasing a customer (erase_person 'client') also erases the registry patients linked to that
-- customer through the scheduling link, with their charts. erase_person 'patient' erases one
-- registry patient: profile and health payloads, imported FHIR resources, source links, the
-- linked chart and its clinic care consent. Course packages stay as accounting records. A held
-- chart refuses the erasure.

alter table public.personal_data_retention
  drop constraint personal_data_retention_category_check,
  add constraint personal_data_retention_category_check check(category in
    ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls','assistant_threads','project_attachments',
     'former_members','ticket_attachments','expense_attachments','ocr_artifacts','telesale_call_notes','assistant_memories','assistant_approvals',
     'migration_evidence','clinical_records'));

alter table public.health_records add column retention_hold boolean not null default false;
create trigger guard_retention_source before insert or update or delete on public.health_records
  for each row execute function private.guard_retention_source();
-- An erased registry patient keeps its row (and hospital number) without payloads.
alter table public.clinic_patients alter column profile_ciphertext drop not null,
  add column erased_at timestamptz,
  add constraint clinic_patients_erased check ((erased_at is null) = (profile_ciphertext is not null)),
  add constraint clinic_patients_erased_health check (erased_at is null or health_ciphertext is null);
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('health_records','retention_hold','internal','metadata',false),
  ('clinic_patients','erased_at','internal','metadata',false);

create function private.erase_clinical_charts(p_org uuid, p_charts uuid[]) returns integer
language plpgsql set search_path='' as $$
declare n integer;
begin
  if exists(select 1 from public.health_records where org_id=p_org and id=any(p_charts) and retention_hold) then
    raise exception 'Record is held for retention review' using errcode='55000';
  end if;
  update public.protected_clinical_values set legacy=null,ciphertext=null,document=null,digest=null,erased_at=now(),updated_at=now()
    where org_id=p_org and chart_id=any(p_charts) and erased_at is null;
  get diagnostics n=row_count;
  return n;
end $$;
revoke all on function private.erase_clinical_charts(uuid,uuid[]) from public,anon,authenticated,service_role;

create function private.erase_clinic_patient(p_org uuid, p_patient uuid) returns integer
language plpgsql set search_path='' as $$
declare chart uuid; n integer; changed integer:=0;
begin
  select record_id into chart from public.clinic_fhir_links where org_id=p_org and patient_id=p_patient for update;
  if chart is not null then changed:=private.erase_clinical_charts(p_org,array[chart]); end if;
  delete from public.clinic_fhir_resources where org_id=p_org and patient_id=p_patient;
  get diagnostics n=row_count; changed:=changed+n;
  delete from public.clinic_fhir_imports where org_id=p_org and patient_id=p_patient;
  get diagnostics n=row_count; changed:=changed+n;
  delete from public.clinic_fhir_links where org_id=p_org and patient_id=p_patient;
  get diagnostics n=row_count; changed:=changed+n;
  update public.privacy_consents set granted=false,changed_at=now()
    where org_id=p_org and subject_id=p_patient and purpose='clinic_care' and granted;
  get diagnostics n=row_count; changed:=changed+n;
  update public.clinic_patients set profile_ciphertext=null,health_ciphertext=null,erase_after=least(erase_after,now()),erased_at=now()
    where org_id=p_org and id=p_patient and erased_at is null;
  get diagnostics n=row_count;
  return changed+n;
end $$;
revoke all on function private.erase_clinic_patient(uuid,uuid) from public,anon,authenticated,service_role;

-- Registry patients linked to a customer through the scheduling link, with their charts.
create function private.erase_client_clinical_records(p_org uuid, p_client uuid) returns integer
language plpgsql set search_path='' as $$
declare patients uuid[]; item uuid; changed integer:=0;
begin
  select coalesce(array_agg(patient_id order by patient_id),'{}') into patients
    from public.clinic_fhir_links where org_id=p_org and client_id=p_client;
  foreach item in array patients loop changed:=changed+private.erase_clinic_patient(p_org,item); end loop;
  return changed;
end $$;
revoke all on function private.erase_client_clinical_records(uuid,uuid) from public,anon,authenticated,service_role;

create function private.apply_clinical_retention(p_org uuid,p_dry_run boolean,p_limit integer) returns integer
language plpgsql set search_path='' as $$
declare cutoff timestamptz := private.personal_data_cutoff(p_org,'clinical_records'); charts uuid[];
begin
  if cutoff is null then return 0; end if;
  select coalesce(array_agg(due.id),'{}') into charts from (
    select r.id from public.health_records r
    where r.org_id=p_org and not r.retention_hold
      and exists(select 1 from public.protected_clinical_values v where v.org_id=r.org_id and v.chart_id=r.id and v.erased_at is null)
      and r.created_at<cutoff
      and not exists(select 1 from public.clinic_visit_notes n join public.clinic_visit_note_versions v on v.org_id=n.org_id and v.note_id=n.id
        where n.org_id=r.org_id and n.record_id=r.id and v.created_at>=cutoff)
      and not exists(select 1 from public.clinic_visit_notes n join public.clinic_visit_note_attachments a on a.org_id=n.org_id and a.note_id=n.id
        where n.org_id=r.org_id and n.record_id=r.id and a.created_at>=cutoff)
    order by r.created_at,r.id limit p_limit for update of r skip locked) due;
  if not p_dry_run then
    perform private.erase_clinical_charts(p_org,charts);
    perform private.personal_data_audit(p_org,'clinical_retention_run',null,jsonb_build_object('clinical_records',cardinality(charts)));
  end if;
  return cardinality(charts);
end $$;
revoke all on function private.apply_clinical_retention(uuid,boolean,integer) from public,anon,authenticated,service_role;

-- Attachment bytes the server still has to remove from the file store.
create function private.clinical_pending_count(p_org uuid) returns integer
language sql stable set search_path='' as $$
  select count(*)::integer from public.protected_clinical_values
    where org_id=p_org and source='attachment' and stored_bytes and legacy is null;
$$;
revoke all on function private.clinical_pending_count(uuid) from public,anon,authenticated,service_role;

-- As in 20261202095100_migration_evidence_retention.sql, plus clinical records of a customer and registry patients.
create or replace function public.erase_person(p_org uuid, p_kind text, p_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare result jsonb; parent uuid;
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data erasure denied' using errcode='42501'; end if;
  perform 1 from public.organizations where id=p_org for update;
  if p_id is null or p_kind is null or p_kind not in ('client','contact','patient') then
    raise exception 'Invalid erasure request' using errcode='22023';
  end if;
  if p_kind='client' then
    result:=private.anonymise_client(p_org,p_id);
    result:=jsonb_set(result,'{records}',to_jsonb((result->>'records')::integer+private.erase_migration_evidence(p_org,p_id)
      +private.erase_client_clinical_records(p_org,p_id)));
  elsif p_kind='patient' then
    perform 1 from public.clinic_patients where org_id=p_org and id=p_id for update;
    if not found then raise exception 'Record unavailable' using errcode='P0002'; end if;
    result:=jsonb_build_object('records',private.erase_clinic_patient(p_org,p_id),
      'keptAccountingRecords',exists(select 1 from public.clinic_course_packages where org_id=p_org and patient_id=p_id));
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

-- As in 20261202095100_migration_evidence_retention.sql, plus clinical records.
create or replace function public.set_personal_data_retention(p_org uuid,p_category text,p_days integer) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data settings denied' using errcode='42501'; end if;
  -- Expense receipts are accounting evidence: the floor is a conservative choice, not a legal ruling.
  -- Approval records share the 90-day floor of the tool-call trail; it also keeps the current
  -- month's agent budget reservations intact.
  if p_category is null or p_category not in ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls','assistant_threads','project_attachments',
      'former_members','ticket_attachments','expense_attachments','ocr_artifacts','telesale_call_notes','assistant_memories','assistant_approvals',
      'migration_evidence','clinical_records')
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

-- As in 20261202095100_migration_evidence_retention.sql, plus clinical records; pending attachments
-- include clinical attachment bytes still to be removed from the file store.
create or replace function public.run_personal_data_retention(p_org uuid,p_dry_run boolean default true) returns jsonb
language plpgsql security definer set search_path='' as $$
declare result jsonb;
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data retention denied' using errcode='42501'; end if;
  if not coalesce(p_dry_run,true) then perform 1 from public.organizations where id=p_org for update; end if;
  result:=private.apply_personal_data_retention(p_org,coalesce(p_dry_run,true),500)
    || jsonb_build_object('agent_tool_calls',private.apply_agent_tool_retention(p_org,coalesce(p_dry_run,true),500))
    || private.apply_non_crm_retention(p_org,coalesce(p_dry_run,true),500)
    || jsonb_build_object('migration_evidence',private.apply_migration_retention(p_org,coalesce(p_dry_run,true),500))
    || jsonb_build_object('clinical_records',private.apply_clinical_retention(p_org,coalesce(p_dry_run,true),500));
  return result || jsonb_build_object('pending_attachments',(result->>'pending_attachments')::integer+private.clinical_pending_count(p_org));
end $$;

-- As in 20261202095100_migration_evidence_retention.sql, plus clinical records.
create or replace function public.purge_personal_data(p_limit integer default 200,p_dry_run boolean default false) returns jsonb
language plpgsql security definer set search_path='' as $$
declare workspace uuid; pass jsonb; category text;
  total jsonb:='{"leads":0,"lead_submissions":0,"contacts":0,"channel_messages":0,"agent_tool_calls":0,"assistant_threads":0,"project_attachments":0,"held_records":0,"kept_accounting_attachments":0,"pending_attachments":0,"former_members":0,"ticket_attachments":0,"expense_attachments":0,"ocr_artifacts":0,"telesale_call_notes":0,"assistant_memories":0,"assistant_approvals":0,"migration_evidence":0,"clinical_records":0}';
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Scheduled personal data access denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid personal data batch' using errcode='22023'; end if;
  for workspace in select org_id from public.personal_data_retention union select org_id from public.retention_attachment_queue
    union select org_id from public.retention_ticket_attachment_queue
    union select org_id from public.ocr_review_queue where status='discarded' and not retention_hold
    union select org_id from public.protected_clinical_values where source='attachment' and stored_bytes and legacy is null order by org_id loop
    if not coalesce(p_dry_run,false) then perform 1 from public.organizations where id=workspace for update; end if;
    pass:=private.apply_personal_data_retention(workspace,coalesce(p_dry_run,false),p_limit)
      || jsonb_build_object('agent_tool_calls',private.apply_agent_tool_retention(workspace,coalesce(p_dry_run,false),p_limit))
      || private.apply_non_crm_retention(workspace,coalesce(p_dry_run,false),p_limit)
      || jsonb_build_object('migration_evidence',private.apply_migration_retention(workspace,coalesce(p_dry_run,false),p_limit))
      || jsonb_build_object('clinical_records',private.apply_clinical_retention(workspace,coalesce(p_dry_run,false),p_limit));
    pass:=pass || jsonb_build_object('pending_attachments',(pass->>'pending_attachments')::integer+private.clinical_pending_count(workspace));
    for category in select jsonb_object_keys(total) loop
      total:=jsonb_set(total,array[category],to_jsonb((total->>category)::integer+(pass->>category)::integer));
    end loop;
  end loop;
  return total||jsonb_build_object('dryRun',coalesce(p_dry_run,false));
end $$;

-- As in 20261202040000_assistant_record_retention.sql, plus chart holds.
create or replace function public.set_non_crm_retention_hold(p_org uuid,p_category text,p_id uuid,p_hold boolean) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Retention hold denied' using errcode='42501'; end if;
  if p_id is null or p_hold is null or p_category is null or p_category not in
    ('assistant_threads','project_attachments','expense_attachments','ticket_attachments','ocr_artifacts','telesale_call_notes','former_members',
     'assistant_memories','assistant_approvals','clinical_records') then
    raise exception 'Invalid retention hold' using errcode='22023';
  end if;
  -- Real runs take the same workspace lock, so a hold and a deletion claim cannot interleave.
  perform 1 from public.organizations where id=p_org for update;
  if (p_category in ('project_attachments','expense_attachments') and exists(select 1 from public.retention_attachment_queue where org_id=p_org and id=p_id))
    or (p_category='ticket_attachments' and exists(select 1 from public.retention_ticket_attachment_queue where org_id=p_org and id=p_id))
    or (p_category='ocr_artifacts' and exists(select 1 from public.ocr_review_queue where org_id=p_org and id=p_id and status='discarded')) then
    raise exception 'Attachment deletion has already been claimed' using errcode='55000';
  end if;
  case p_category
    when 'assistant_threads' then update public.agent_conversations set retention_hold=p_hold where org_id=p_org and id=p_id;
    when 'project_attachments' then update public.record_attachments set retention_hold=p_hold where org_id=p_org and id=p_id and record_type='project';
    when 'expense_attachments' then update public.record_attachments set retention_hold=p_hold where org_id=p_org and id=p_id and record_type='expense_claim';
    when 'ticket_attachments' then update public.ticket_attachments set retention_hold=p_hold where org_id=p_org and id=p_id;
    when 'telesale_call_notes' then update public.telesale_calls set retention_hold=p_hold where org_id=p_org and id=p_id;
    when 'former_members' then update public.memberships set retention_hold=p_hold where org_id=p_org and user_id=p_id;
    when 'assistant_memories' then update public.agent_memories set retention_hold=p_hold where org_id=p_org and id=p_id;
    when 'assistant_approvals' then update public.agent_approvals set retention_hold=p_hold where org_id=p_org and id=p_id;
    when 'clinical_records' then update public.health_records set retention_hold=p_hold where org_id=p_org and id=p_id;
    else
      update public.ocr_review_queue set retention_hold=p_hold,revision=revision+1 where org_id=p_org and id=p_id;
      if not found then update public.agent_ocr_results set retention_hold=p_hold where org_id=p_org and id=p_id; end if;
  end case;
  if not found then raise exception 'Retention record unavailable' using errcode='P0002'; end if;
  perform private.personal_data_audit(p_org,'retention_hold_updated',null,jsonb_build_object('held',case when p_hold then 1 else 0 end));
end $$;
