-- Non-CRM retention, third slice (#256): confirmed assistant memories and assistant approval
-- records. Same design as 20261201210000_non_crm_retention_completion.sql: a period per category
-- with no default (off), a dry run that counts and changes nothing, owner/admin holds that also
-- stop direct and DSR deletion, and one count-only audit entry per real workspace pass.
--
--   assistant_memories   confirmed agent_memories, counted from their last change (confirmation
--                        or edit); the confirmed proposal with the same id goes with the memory
--   assistant_approvals  approved or rejected agent_approvals, counted from the decision, at least
--                        90 days. Pending proposals stay; an approved OCR accounting draft stays as
--                        the provenance of the cost or journal entry it created.

alter table public.personal_data_retention
  drop constraint personal_data_retention_category_check,
  add constraint personal_data_retention_category_check check(category in
    ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls','assistant_threads','project_attachments',
     'former_members','ticket_attachments','expense_attachments','ocr_artifacts','telesale_call_notes','assistant_memories','assistant_approvals'));

alter table public.agent_memories add column retention_hold boolean not null default false;
alter table public.agent_approvals add column retention_hold boolean not null default false;

-- Holds are changed only through set_non_crm_retention_hold, and a held row cannot be deleted.
create trigger guard_retention_source before insert or update or delete on public.agent_memories
  for each row execute function private.guard_retention_source();
create trigger guard_retention_source before insert or update or delete on public.agent_approvals
  for each row execute function private.guard_retention_source();
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('agent_memories','retention_hold','internal','metadata',false),
  ('agent_approvals','retention_hold','internal','metadata',false);

create or replace function public.set_non_crm_retention_hold(p_org uuid,p_category text,p_id uuid,p_hold boolean) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Retention hold denied' using errcode='42501'; end if;
  if p_id is null or p_hold is null or p_category is null or p_category not in
    ('assistant_threads','project_attachments','expense_attachments','ticket_attachments','ocr_artifacts','telesale_call_notes','former_members',
     'assistant_memories','assistant_approvals') then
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
    else
      update public.ocr_review_queue set retention_hold=p_hold,revision=revision+1 where org_id=p_org and id=p_id;
      if not found then update public.agent_ocr_results set retention_hold=p_hold where org_id=p_org and id=p_id; end if;
  end case;
  if not found then raise exception 'Retention record unavailable' using errcode='P0002'; end if;
  perform private.personal_data_audit(p_org,'retention_hold_updated',null,jsonb_build_object('held',case when p_hold then 1 else 0 end));
end $$;

create or replace function public.set_personal_data_retention(p_org uuid,p_category text,p_days integer) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data settings denied' using errcode='42501'; end if;
  -- Expense receipts are accounting evidence: the floor is a conservative choice, not a legal ruling.
  -- Approval records share the 90-day floor of the tool-call trail; it also keeps the current
  -- month's agent budget reservations intact.
  if p_category is null or p_category not in ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls','assistant_threads','project_attachments',
      'former_members','ticket_attachments','expense_attachments','ocr_artifacts','telesale_call_notes','assistant_memories','assistant_approvals')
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

-- As in 20261201210000, followed by memories and approvals. A dry run selects exactly what a
-- real run would process and changes nothing.
create or replace function private.apply_non_crm_retention(p_org uuid,p_dry_run boolean,p_limit integer) returns jsonb
language plpgsql set search_path='' as $$
declare cutoff timestamptz; ids uuid[]; users uuid[]; threads integer:=0; attachments integer:=0; held integer:=0; kept integer; pending integer;
  members integer:=0; tickets integer:=0; expenses integer:=0; ocr integer:=0; call_notes integer:=0;
  memories integer:=0; approvals integer:=0; result jsonb;
begin
  cutoff:=private.personal_data_cutoff(p_org,'assistant_threads');
  if cutoff is not null then
    select count(*) into held from public.agent_conversations where org_id=p_org and updated_at<cutoff and retention_hold;
    select coalesce(array_agg(due.id),'{}') into ids from (
      select id from public.agent_conversations where org_id=p_org and updated_at<cutoff and not retention_hold
      order by updated_at,id limit p_limit for update skip locked) due;
    threads:=cardinality(ids);
    if not p_dry_run then delete from public.agent_conversations where org_id=p_org and id=any(ids); end if;
  end if;
  cutoff:=private.personal_data_cutoff(p_org,'project_attachments');
  if cutoff is not null then
    select held+count(*) into held from public.record_attachments where org_id=p_org and record_type='project' and created_at<cutoff and retention_hold;
    select coalesce(array_agg(due.id),'{}') into ids from (
      select a.id from public.record_attachments a where a.org_id=p_org and a.record_type='project' and a.created_at<cutoff and not a.retention_hold
        and not exists(select 1 from public.retention_attachment_queue q where q.org_id=p_org and q.id=a.id)
        and not exists(select 1 from public.ocr_documents o where o.org_id=p_org and (o.attachment_id=a.id or o.raster_attachment_id=a.id))
      order by a.created_at,a.id limit p_limit for update of a skip locked) due;
    -- Recheck after source locks: a waiting OCR writer may have committed after selection began.
    select coalesce(array_agg(a.id),'{}') into ids from public.record_attachments a where a.org_id=p_org and a.id=any(ids)
      and not exists(select 1 from public.ocr_documents o where o.org_id=p_org and (o.attachment_id=a.id or o.raster_attachment_id=a.id));
    attachments:=cardinality(ids);
    if not p_dry_run then insert into public.retention_attachment_queue(id,org_id) select unnest(ids),p_org; end if;
  end if;
  -- Receipts of a decided claim only, counted from both the upload and the decision, never with OCR evidence.
  cutoff:=private.personal_data_cutoff(p_org,'expense_attachments');
  if cutoff is not null then
    select held+count(*) into held from public.record_attachments a join public.expense_claims c on c.org_id=a.org_id and c.id=a.record_id
      where a.org_id=p_org and a.record_type='expense_claim' and a.created_at<cutoff and a.retention_hold
        and c.status in ('paid','rejected') and coalesce(c.paid_at,c.decided_at)<cutoff;
    select coalesce(array_agg(due.id),'{}') into ids from (
      select a.id from public.record_attachments a join public.expense_claims c on c.org_id=a.org_id and c.id=a.record_id
      where a.org_id=p_org and a.record_type='expense_claim' and a.created_at<cutoff and not a.retention_hold
        and c.status in ('paid','rejected') and coalesce(c.paid_at,c.decided_at)<cutoff
        and not exists(select 1 from public.retention_attachment_queue q where q.org_id=p_org and q.id=a.id)
        and not exists(select 1 from public.ocr_documents o where o.org_id=p_org and (o.attachment_id=a.id or o.raster_attachment_id=a.id))
      order by a.created_at,a.id limit p_limit for update of a skip locked) due;
    select coalesce(array_agg(a.id),'{}') into ids from public.record_attachments a where a.org_id=p_org and a.id=any(ids)
      and not exists(select 1 from public.ocr_documents o where o.org_id=p_org and (o.attachment_id=a.id or o.raster_attachment_id=a.id));
    expenses:=cardinality(ids);
    if not p_dry_run then insert into public.retention_attachment_queue(id,org_id) select unnest(ids),p_org; end if;
  end if;
  cutoff:=private.personal_data_cutoff(p_org,'ticket_attachments');
  if cutoff is not null then
    select held+count(*) into held from public.ticket_attachments where org_id=p_org and created_at<cutoff and retention_hold;
    select coalesce(array_agg(due.id),'{}') into ids from (
      select t.id from public.ticket_attachments t where t.org_id=p_org and t.created_at<cutoff and not t.retention_hold
        and not exists(select 1 from public.retention_ticket_attachment_queue q where q.org_id=p_org and q.id=t.id)
      order by t.created_at,t.id limit p_limit for update of t skip locked) due;
    tickets:=cardinality(ids);
    if not p_dry_run then insert into public.retention_ticket_attachment_queue(id,org_id) select unnest(ids),p_org; end if;
  end if;
  -- A discarded review page is the existing claim state: its pending files are erased, then the row.
  cutoff:=private.personal_data_cutoff(p_org,'ocr_artifacts');
  if cutoff is not null then
    select held+count(*) into held from public.ocr_review_queue where org_id=p_org and created_at<cutoff and status<>'discarded' and retention_hold;
    select held+count(*) into held from public.agent_ocr_results where org_id=p_org and created_at<cutoff and retention_hold;
    select coalesce(array_agg(due.id),'{}') into ids from (
      select id from public.ocr_review_queue where org_id=p_org and created_at<cutoff and status<>'discarded' and not retention_hold
      order by created_at,id limit p_limit for update skip locked) due;
    ocr:=cardinality(ids);
    if not p_dry_run then update public.ocr_review_queue set status='discarded',revision=revision+1 where org_id=p_org and id=any(ids); end if;
    select coalesce(array_agg(due.id),'{}') into ids from (
      select id from public.agent_ocr_results where org_id=p_org and created_at<cutoff and not retention_hold
      order by created_at,id limit p_limit for update skip locked) due;
    ocr:=ocr+cardinality(ids);
    if not p_dry_run then delete from public.agent_ocr_results where org_id=p_org and id=any(ids); end if;
  end if;
  -- The dialled number stays: it is call provenance and do-not-call evidence.
  cutoff:=private.personal_data_cutoff(p_org,'telesale_call_notes');
  if cutoff is not null then
    select held+count(*) into held from public.telesale_calls where org_id=p_org and started_at<cutoff and notes<>'' and retention_hold;
    select coalesce(array_agg(due.id),'{}') into ids from (
      select id from public.telesale_calls where org_id=p_org and started_at<cutoff and notes<>'' and not retention_hold
      order by started_at,id limit p_limit for update skip locked) due;
    call_notes:=cardinality(ids);
    if not p_dry_run then update public.telesale_calls set notes='' where org_id=p_org and id=any(ids); end if;
  end if;
  -- Counted from deactivation. Owners are never deactivated (memberships_owner_stays_active).
  cutoff:=private.personal_data_cutoff(p_org,'former_members');
  if cutoff is not null then
    select held+count(*) into held from public.memberships where org_id=p_org and deactivated_at<cutoff and retention_hold
      and (retention_erased_at is null or retention_erased_at<deactivated_at);
    select coalesce(array_agg(due.user_id),'{}') into users from (
      select user_id from public.memberships where org_id=p_org and deactivated_at<cutoff and not retention_hold
        and (retention_erased_at is null or retention_erased_at<deactivated_at)
      order by deactivated_at,user_id limit p_limit for update skip locked) due;
    members:=cardinality(users);
    if not p_dry_run and members>0 then
      delete from public.mobile_devices where org_id=p_org and user_id=any(users);
      delete from public.telesale_devices where org_id=p_org and user_id=any(users);
      delete from private.mobile_push_devices where org_id=p_org and user_id=any(users);
      update public.memberships set retention_erased_at=now() where org_id=p_org and user_id=any(users);
      -- The sign-in identity is shared by every workspace: erase it only when none still has the
      -- person as an active, held or not-yet-erased member.
      select coalesce(array_agg(u),'{}') into users from unnest(users) u where not exists(select 1 from public.memberships m
        where m.user_id=u and (m.deactivated_at is null or m.retention_hold or m.retention_erased_at is null or m.retention_erased_at<m.deactivated_at));
      if cardinality(users)>0 then perform private.erase_former_member_identity(users); end if;
    end if;
  end if;
  -- Confirmed memories, from their last change. The confirmed proposal has the memory's id and
  -- the same text, so it goes too (an unconfirmed proposal expires with its thread).
  cutoff:=private.personal_data_cutoff(p_org,'assistant_memories');
  if cutoff is not null then
    select held+count(*) into held from public.agent_memories where org_id=p_org and updated_at<cutoff and retention_hold;
    select coalesce(array_agg(due.id),'{}') into ids from (
      select id from public.agent_memories where org_id=p_org and updated_at<cutoff and not retention_hold
      order by updated_at,id limit p_limit for update skip locked) due;
    memories:=cardinality(ids);
    if not p_dry_run then
      delete from public.agent_memory_proposals where org_id=p_org and id=any(ids);
      delete from public.agent_memories where org_id=p_org and id=any(ids);
    end if;
  end if;
  -- Decided approvals, from the decision. A pending proposal still waits for a person, and an
  -- approved OCR accounting draft is the provenance of its cost or journal entry: both stay.
  cutoff:=private.personal_data_cutoff(p_org,'assistant_approvals');
  if cutoff is not null then
    select held+count(*) into held from public.agent_approvals where org_id=p_org and status in ('approved','rejected')
      and decided_at<cutoff and not (tool_name='propose_ocr_draft' and status='approved') and retention_hold;
    select coalesce(array_agg(due.id),'{}') into ids from (
      select id from public.agent_approvals where org_id=p_org and status in ('approved','rejected')
        and decided_at<cutoff and not (tool_name='propose_ocr_draft' and status='approved') and not retention_hold
      order by decided_at,id limit p_limit for update skip locked) due;
    approvals:=cardinality(ids);
    if not p_dry_run then delete from public.agent_approvals where org_id=p_org and id=any(ids); end if;
  end if;
  -- Financial parents and OCR evidence are retained regardless of age or settings, unless an
  -- expense receipt period has claimed them.
  select count(*) into kept from public.record_attachments a where a.org_id=p_org and
    (a.record_type::text in ('quote','invoice','subscription','purchase_order','expense_claim')
      or exists(select 1 from public.ocr_documents o where o.org_id=p_org and (o.attachment_id=a.id or o.raster_attachment_id=a.id)))
    and not exists(select 1 from public.retention_attachment_queue q where q.org_id=p_org and q.id=a.id);
  select (select count(*) from public.retention_attachment_queue where org_id=p_org)
    +(select count(*) from public.retention_ticket_attachment_queue where org_id=p_org)
    +(select count(*) from public.ocr_review_queue where org_id=p_org and status='discarded' and not retention_hold) into pending;
  result:=jsonb_build_object('assistant_threads',threads,'project_attachments',attachments,'held_records',held,
    'kept_accounting_attachments',kept,'pending_attachments',pending,'former_members',members,'ticket_attachments',tickets,
    'expense_attachments',expenses,'ocr_artifacts',ocr,'telesale_call_notes',call_notes,
    'assistant_memories',memories,'assistant_approvals',approvals);
  if not p_dry_run then perform private.personal_data_audit(p_org,'non_crm_retention_run',null,result); end if;
  return result;
end $$;
revoke all on function private.apply_non_crm_retention(uuid,boolean,integer) from public,anon,authenticated,service_role;

create or replace function public.purge_personal_data(p_limit integer default 200,p_dry_run boolean default false) returns jsonb
language plpgsql security definer set search_path='' as $$
declare workspace uuid; pass jsonb; category text;
  total jsonb:='{"leads":0,"lead_submissions":0,"contacts":0,"channel_messages":0,"agent_tool_calls":0,"assistant_threads":0,"project_attachments":0,"held_records":0,"kept_accounting_attachments":0,"pending_attachments":0,"former_members":0,"ticket_attachments":0,"expense_attachments":0,"ocr_artifacts":0,"telesale_call_notes":0,"assistant_memories":0,"assistant_approvals":0}';
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Scheduled personal data access denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid personal data batch' using errcode='22023'; end if;
  for workspace in select org_id from public.personal_data_retention union select org_id from public.retention_attachment_queue
    union select org_id from public.retention_ticket_attachment_queue
    union select org_id from public.ocr_review_queue where status='discarded' and not retention_hold order by org_id loop
    if not coalesce(p_dry_run,false) then perform 1 from public.organizations where id=workspace for update; end if;
    pass:=private.apply_personal_data_retention(workspace,coalesce(p_dry_run,false),p_limit)
      || jsonb_build_object('agent_tool_calls',private.apply_agent_tool_retention(workspace,coalesce(p_dry_run,false),p_limit))
      || private.apply_non_crm_retention(workspace,coalesce(p_dry_run,false),p_limit);
    for category in select jsonb_object_keys(total) loop
      total:=jsonb_set(total,array[category],to_jsonb((total->>category)::integer+(pass->>category)::integer));
    end loop;
  end loop;
  return total||jsonb_build_object('dryRun',coalesce(p_dry_run,false));
end $$;
