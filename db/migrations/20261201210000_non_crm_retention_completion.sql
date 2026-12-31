-- Non-CRM retention, second slice (#256). Same design as 20261122125600_non_crm_retention.sql:
-- a period per category (no default, so every new category is off), a dry run that counts and
-- changes nothing, owner/admin holds, one count-only audit entry per real workspace pass and per
-- acknowledged file, and files erased before their metadata through a durable claim.
--
-- New categories:
--   former_members       deactivated memberships: workspace devices, then (only when no workspace
--                        still has the person) two-step factors, passkeys, sessions and profile name
--   ticket_attachments   ticket files (bytes in ticket-attachments or the native files root)
--   expense_attachments  expense receipts of a paid or rejected claim; at least 3650 days
--   ocr_artifacts        standalone OCR review pages (pending files) and assistant OCR results
--   telesale_call_notes  free-text notes of telesale calls (number and outcome stay)
-- Timesheets hold no attachments, so no timesheet category exists.

alter table public.personal_data_retention
  drop constraint personal_data_retention_category_check,
  add constraint personal_data_retention_category_check check(category in
    ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls','assistant_threads','project_attachments',
     'former_members','ticket_attachments','expense_attachments','ocr_artifacts','telesale_call_notes'));

alter table public.memberships
  add column retention_hold boolean not null default false,
  add column retention_erased_at timestamptz;
alter table public.ticket_attachments add column retention_hold boolean not null default false;
alter table public.ocr_review_queue add column retention_hold boolean not null default false;
alter table public.agent_ocr_results add column retention_hold boolean not null default false;
alter table public.telesale_calls add column retention_hold boolean not null default false;

-- Holds are changed only through set_non_crm_retention_hold, and a held row cannot be deleted.
create trigger guard_retention_source before insert or update or delete on public.memberships
  for each row execute function private.guard_retention_source();
create trigger guard_retention_source before insert or update or delete on public.ticket_attachments
  for each row execute function private.guard_retention_source();
create trigger guard_retention_source before insert or update or delete on public.ocr_review_queue
  for each row execute function private.guard_retention_source();
create trigger guard_retention_source before insert or update or delete on public.agent_ocr_results
  for each row execute function private.guard_retention_source();
create trigger guard_retention_source before insert or update or delete on public.telesale_calls
  for each row execute function private.guard_retention_source();

-- Erasure of a former member removes their two-step factors. Reactivating that membership would
-- then admit a password-only sign-in, so an erased membership cannot be reactivated.
create function private.guard_member_retention() returns trigger
language plpgsql set search_path='' as $$
begin
  if tg_op='INSERT' then
    if new.retention_erased_at is not null then raise exception 'Use the retention command' using errcode='42501'; end if;
    return new;
  end if;
  if new.retention_erased_at is distinct from old.retention_erased_at and current_user in ('authenticated','anon','service_role') then
    raise exception 'Use the retention command' using errcode='42501';
  end if;
  if old.deactivated_at is not null and new.deactivated_at is null and old.retention_erased_at>=old.deactivated_at then
    raise exception 'This former member was erased by retention and cannot be reactivated' using errcode='55000';
  end if;
  return new;
end $$;
revoke all on function private.guard_member_retention() from public,anon,authenticated,service_role;
create trigger guard_member_retention before insert or update on public.memberships
  for each row execute function private.guard_member_retention();

create table public.retention_ticket_attachment_queue (
  id uuid primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  queued_at timestamptz not null default now(),
  foreign key(org_id,id) references public.ticket_attachments(org_id,id)
);
create index retention_ticket_attachment_queue_org_idx on public.retention_ticket_attachment_queue(org_id,id);
alter table public.retention_ticket_attachment_queue enable row level security;
alter table public.retention_ticket_attachment_queue force row level security;
revoke all on public.retention_ticket_attachment_queue from public,anon,authenticated,service_role;
create policy guardrail_session on public.retention_ticket_attachment_queue as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
insert into private.guardrail_table_rules values
  ('public','retention_ticket_attachment_queue','server_only','{}','{}','Retention cleanup commands only; ticket file metadata remains until byte deletion succeeds');
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('memberships','retention_hold','internal','metadata',false),
  ('memberships','retention_erased_at','internal','metadata',false),
  ('ticket_attachments','retention_hold','internal','metadata',false),
  ('ocr_review_queue','retention_hold','internal','metadata',false),
  ('agent_ocr_results','retention_hold','internal','metadata',false),
  ('telesale_calls','retention_hold','internal','metadata',false),
  ('retention_ticket_attachment_queue','id','internal','metadata',false),
  ('retention_ticket_attachment_queue','org_id','internal','metadata',false),
  ('retention_ticket_attachment_queue','queued_at','internal','metadata',false);

create function private.guard_retention_ticket_claim() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if exists(select 1 from public.retention_ticket_attachment_queue where org_id=old.org_id and id=old.id) then
    raise exception 'Attachment deletion has already been claimed' using errcode='55000';
  end if;
  return new;
end $$;
revoke all on function private.guard_retention_ticket_claim() from public,anon,authenticated,service_role;
create trigger guard_retention_ticket_claim before update on public.ticket_attachments
  for each row execute function private.guard_retention_ticket_claim();

-- The shared sign-in identity: two-step factors (cascading challenges and recovery codes), passkeys,
-- one-time tokens and sessions are deleted; the profile name and picture link are cleared. The
-- membership rows, payroll, audit and other history keep their user id.
create function private.erase_former_member_identity(p_users uuid[]) returns void
language plpgsql set search_path='' as $$
declare item text;
begin
  update public.profiles set full_name=null,avatar_url=null where id=any(p_users);
  delete from private.account_devices where user_id=any(p_users);
  foreach item in array array['auth.mfa_factors','auth.mfa_recovery_code_sets','auth.webauthn_credentials',
    'auth.webauthn_challenges','auth.one_time_tokens','auth.sessions'] loop
    if to_regclass(item) is not null then execute format('delete from %s where user_id=any($1)',item) using p_users; end if;
  end loop;
end $$;
revoke all on function private.erase_former_member_identity(uuid[]) from public,anon,authenticated,service_role;

-- Body as in 20261111100200_crm_telesale.sql plus the first statement: a retention command (running
-- as the function owner, also from the scheduler) may clear notes or change the hold, nothing else.
create or replace function private.guard_telesale_call()
returns trigger language plpgsql set search_path='' as $$
declare contact public.contacts; queued public.telesale_queue; activity uuid;
  schedule_changed boolean:=true; outcome_changed boolean:=true; target_changed boolean:=true;
begin
  if tg_op='UPDATE' and current_user not in ('authenticated','anon','service_role') and (new.notes='' or new.notes=old.notes)
    and (to_jsonb(new)-'notes'-'retention_hold')=(to_jsonb(old)-'notes'-'retention_hold') then return new; end if;
  if not private.telesale_actor(new.org_id,new.agent_id) then raise exception 'Telesale call unavailable' using errcode='42501'; end if;
  if tg_op='INSERT' then
    if not private.telesale_assignee(new.org_id,new.agent_id) then
      raise exception 'Telesale agent unavailable in workspace' using errcode='23514';
    end if;
    if new.follow_up_activity_id is not null then raise exception 'Follow-up link is managed by the call' using errcode='23514'; end if;
    new.created_at:=now();
  else
    if new.consent='pending' and old.consent<>'pending' then raise exception 'A consent decision cannot return to pending' using errcode='23514'; end if;
    schedule_changed:=(new.outcome,new.follow_up_at) is distinct from (old.outcome,old.follow_up_at);
    outcome_changed:=new.outcome is distinct from old.outcome;
    target_changed:=(new.contact_id,new.client_id,new.deal_id) is distinct from (old.contact_id,old.client_id,old.deal_id);
    if (new.agent_id,new.started_at,new.direction,new.number,new.created_at,new.follow_up_activity_id) is distinct from (old.agent_id,old.started_at,old.direction,old.number,old.created_at,old.follow_up_activity_id) then
      raise exception 'Call provenance is immutable' using errcode='23514';
    end if;
    if new.consent<>'given' and exists(select 1 from public.telesale_recordings where org_id=new.org_id and call_id=new.id) then
      raise exception 'Delete recordings before withdrawing consent' using errcode='23514';
    end if;
  end if;
  new.number:=private.telesale_number(new.number);
  if new.number is null then raise exception 'Invalid call number' using errcode='23514'; end if;
  if new.outcome='dnc' and new.contact_id is null then
    raise exception 'Create or link a lead before marking do-not-call' using errcode='23514';
  end if;
  if new.contact_id is not null then
    select * into contact from public.contacts where org_id=new.org_id and id=new.contact_id for update;
    if not found then raise exception 'Contact unavailable in workspace' using errcode='23514'; end if;
    if (tg_op='INSERT' or new.contact_id is distinct from old.contact_id) and private.telesale_number(contact.phone) is distinct from new.number then
      raise exception 'Call number and contact phone must match' using errcode='23514';
    end if;
    if new.client_id is null then new.client_id:=contact.client_id; end if;
    if new.client_id<>contact.client_id then raise exception 'Call contact and client must match' using errcode='23514'; end if;
  end if;
  if new.deal_id is not null and not exists(select 1 from public.deals where org_id=new.org_id and id=new.deal_id and client_id=new.client_id) then
    raise exception 'Call deal and client must match' using errcode='23514';
  end if;
  if new.queue_id is not null and (tg_op='INSERT' or new.contact_id is distinct from old.contact_id) then
    select * into queued from public.telesale_queue where org_id=new.org_id and id=new.queue_id;
    if not found or (tg_op='INSERT' and queued.agent_id<>new.agent_id) or queued.contact_id is distinct from new.contact_id then
      raise exception 'Call queue and agent must match' using errcode='23514';
    end if;
  end if;
  if tg_op='INSERT' and new.direction='outgoing' and exists(select 1 from public.contacts where org_id=new.org_id and do_not_call and (id=new.contact_id or private.telesale_number(phone)=new.number)) then
    raise exception 'Number is do-not-call' using errcode='23514';
  end if;
  if new.outcome='callback' then
    if new.follow_up_at is null or new.follow_up_at<new.started_at then raise exception 'Callback time required' using errcode='23514'; end if;
    if new.follow_up_activity_id is null then
      insert into public.activities(org_id,client_id,deal_id,owner,type,due_date,body)
        values(new.org_id,new.client_id,new.deal_id,new.agent_id,'follow_up',(new.follow_up_at at time zone 'Asia/Bangkok')::date,'ติดตามการโทร / Telesale callback') returning id into activity;
      new.follow_up_activity_id:=activity;
    elsif schedule_changed then
      update public.activities set due_date=(new.follow_up_at at time zone 'Asia/Bangkok')::date,done=false where org_id=new.org_id and id=new.follow_up_activity_id;
    end if;
    if target_changed and new.follow_up_activity_id is not null then
      update public.activities set client_id=new.client_id,deal_id=new.deal_id where org_id=new.org_id and id=new.follow_up_activity_id;
    end if;
  else
    new.follow_up_at:=null;
    if outcome_changed and new.follow_up_activity_id is not null then update public.activities set done=true where org_id=new.org_id and id=new.follow_up_activity_id; end if;
  end if;
  if new.outcome='dnc' and new.contact_id is not null and (outcome_changed or target_changed) then
    update public.contacts set do_not_call=true,lead_status='closed' where org_id=new.org_id and id=new.contact_id;
    update public.telesale_queue set done=true where org_id=new.org_id and contact_id=new.contact_id;
  elsif new.outcome is not null and new.contact_id is not null and (outcome_changed or target_changed) then
    update public.contacts set lead_status=case when new.outcome='sale' then 'converted' when new.outcome='interested' then 'qualified' when new.outcome='not_interested' then 'closed' else 'contacted' end
      where org_id=new.org_id and id=new.contact_id;
  end if;
  if new.queue_id is not null and new.outcome is not null and (schedule_changed or target_changed) then
    update public.telesale_queue set done=new.outcome<>'callback',next_call_at=new.follow_up_at where org_id=new.org_id and id=new.queue_id and agent_id=new.agent_id;
  end if;
  return new;
end;
$$;

create or replace function public.set_non_crm_retention_hold(p_org uuid,p_category text,p_id uuid,p_hold boolean) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Retention hold denied' using errcode='42501'; end if;
  if p_id is null or p_hold is null or p_category is null or p_category not in
    ('assistant_threads','project_attachments','expense_attachments','ticket_attachments','ocr_artifacts','telesale_call_notes','former_members') then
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
  if p_category is null or p_category not in ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls','assistant_threads','project_attachments',
      'former_members','ticket_attachments','expense_attachments','ocr_artifacts','telesale_call_notes')
    or (p_days is not null and p_days not between 1 and 36500) or (p_category='agent_tool_calls' and p_days<90)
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

-- As in 20261122125600 for threads and project files, followed by the new categories. A dry run
-- selects exactly what a real run would process and changes nothing.
create or replace function private.apply_non_crm_retention(p_org uuid,p_dry_run boolean,p_limit integer) returns jsonb
language plpgsql set search_path='' as $$
declare cutoff timestamptz; ids uuid[]; users uuid[]; threads integer:=0; attachments integer:=0; held integer:=0; kept integer; pending integer;
  members integer:=0; tickets integer:=0; expenses integer:=0; ocr integer:=0; call_notes integer:=0; result jsonb;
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
    'expense_attachments',expenses,'ocr_artifacts',ocr,'telesale_call_notes',call_notes);
  if not p_dry_run then perform private.personal_data_audit(p_org,'non_crm_retention_run',null,result); end if;
  return result;
end $$;
revoke all on function private.apply_non_crm_retention(uuid,boolean,integer) from public,anon,authenticated,service_role;

create or replace function public.purge_personal_data(p_limit integer default 200,p_dry_run boolean default false) returns jsonb
language plpgsql security definer set search_path='' as $$
declare workspace uuid; pass jsonb; category text;
  total jsonb:='{"leads":0,"lead_submissions":0,"contacts":0,"channel_messages":0,"agent_tool_calls":0,"assistant_threads":0,"project_attachments":0,"held_records":0,"kept_accounting_attachments":0,"pending_attachments":0,"former_members":0,"ticket_attachments":0,"expense_attachments":0,"ocr_artifacts":0,"telesale_call_notes":0}';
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

-- Project and expense receipt claims share the record attachment queue.
create or replace function public.ack_non_crm_attachment(p_org uuid,p_id uuid) returns boolean
language plpgsql security definer set search_path='' as $$
declare item public.record_attachments;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Retention cleanup denied' using errcode='42501'; end if;
  perform 1 from public.retention_attachment_queue where org_id=p_org and id=p_id for update;
  if not found then return false; end if;
  select * into item from public.record_attachments where org_id=p_org and id=p_id for update;
  if item.id is null or item.record_type::text not in ('project','expense_claim') or item.retention_hold
    or exists(select 1 from public.ocr_documents where org_id=p_org and (attachment_id=p_id or raster_attachment_id=p_id))
    or exists(select 1 from storage.objects where bucket_id='record-attachments' and name=item.path) then
    raise exception 'Attachment cleanup is not confirmed' using errcode='55000';
  end if;
  delete from public.retention_attachment_queue where org_id=p_org and id=p_id;
  delete from public.record_attachments where org_id=p_org and id=p_id;
  perform private.personal_data_audit(p_org,'retention_attachment_erased',null,
    jsonb_build_object(case when item.record_type='project' then 'project_attachments' else 'expense_attachments' end,1));
  return true;
end $$;

create or replace function public.pending_non_crm_attachments(p_limit integer default 200,p_org uuid default null)
returns table(id uuid,org_id uuid,record_type text,record_id uuid,path text,size bigint)
language plpgsql security definer set search_path='' as $$
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Retention cleanup denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid cleanup batch' using errcode='22023'; end if;
  return query select a.id,a.org_id,a.record_type::text,a.record_id,a.path,a.size
    from public.retention_attachment_queue q join public.record_attachments a on a.org_id=q.org_id and a.id=q.id
    where p_org is null or q.org_id=p_org order by q.queued_at,q.id limit p_limit;
end $$;

create function public.pending_ticket_retention_files(p_limit integer default 200,p_org uuid default null)
returns table(id uuid,org_id uuid,ticket_id uuid,path text,size bigint)
language plpgsql security definer set search_path='' as $$
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Retention cleanup denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid cleanup batch' using errcode='22023'; end if;
  return query select a.id,a.org_id,a.ticket_id,a.path,a.size
    from public.retention_ticket_attachment_queue q join public.ticket_attachments a on a.org_id=q.org_id and a.id=q.id
    where p_org is null or q.org_id=p_org order by q.queued_at,q.id limit p_limit;
end $$;
revoke all on function public.pending_ticket_retention_files(integer,uuid) from public,anon,authenticated;
grant execute on function public.pending_ticket_retention_files(integer,uuid) to service_role;

create function public.ack_ticket_retention_file(p_org uuid,p_id uuid) returns boolean
language plpgsql security definer set search_path='' as $$
declare item public.ticket_attachments;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Retention cleanup denied' using errcode='42501'; end if;
  perform 1 from public.retention_ticket_attachment_queue where org_id=p_org and id=p_id for update;
  if not found then return false; end if;
  select * into item from public.ticket_attachments where org_id=p_org and id=p_id for update;
  if item.id is null or item.retention_hold
    or exists(select 1 from storage.objects where bucket_id='ticket-attachments' and name=item.path) then
    raise exception 'Attachment cleanup is not confirmed' using errcode='55000';
  end if;
  delete from public.retention_ticket_attachment_queue where org_id=p_org and id=p_id;
  delete from public.ticket_attachments where org_id=p_org and id=p_id;
  perform private.personal_data_audit(p_org,'retention_attachment_erased',null,jsonb_build_object('ticket_attachments',1));
  return true;
end $$;
revoke all on function public.ack_ticket_retention_file(uuid,uuid) from public,anon,authenticated;
grant execute on function public.ack_ticket_retention_file(uuid,uuid) to service_role;

-- Discarded review pages, from retention or from a discard whose file cleanup failed.
create function public.pending_ocr_retention_files(p_limit integer default 200,p_org uuid default null)
returns table(id uuid,org_id uuid,source_object uuid,source_size integer,raster_object uuid,raster_size integer)
language plpgsql security definer set search_path='' as $$
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Retention cleanup denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid cleanup batch' using errcode='22023'; end if;
  return query select r.id,r.org_id,r.source_object,r.source_size,r.raster_object,r.raster_size from public.ocr_review_queue r
    where r.status='discarded' and not r.retention_hold and (p_org is null or r.org_id=p_org) order by r.created_at,r.id limit p_limit;
end $$;
revoke all on function public.pending_ocr_retention_files(integer,uuid) from public,anon,authenticated;
grant execute on function public.pending_ocr_retention_files(integer,uuid) to service_role;

-- Native-only files: like project files, the application server confirms the bytes are gone.
create function public.ack_ocr_retention_file(p_org uuid,p_id uuid) returns boolean
language plpgsql security definer set search_path='' as $$
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Retention cleanup denied' using errcode='42501'; end if;
  delete from public.ocr_review_queue where org_id=p_org and id=p_id and status='discarded' and not retention_hold;
  if not found then return false; end if;
  perform private.personal_data_audit(p_org,'retention_attachment_erased',null,jsonb_build_object('ocr_artifacts',1));
  return true;
end $$;
revoke all on function public.ack_ocr_retention_file(uuid,uuid) from public,anon,authenticated;
grant execute on function public.ack_ocr_retention_file(uuid,uuid) to service_role;

create or replace function public.count_pending_non_crm_attachments(p_org uuid default null) returns integer
language plpgsql security definer set search_path='' as $$
declare n integer;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Retention cleanup denied' using errcode='42501'; end if;
  select (select count(*) from public.retention_attachment_queue where p_org is null or org_id=p_org)
    +(select count(*) from public.retention_ticket_attachment_queue where p_org is null or org_id=p_org)
    +(select count(*) from public.ocr_review_queue where status='discarded' and not retention_hold and (p_org is null or org_id=p_org)) into n;
  return n;
end $$;
