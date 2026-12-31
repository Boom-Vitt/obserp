-- Non-CRM retention first slice: assistant threads and project attachments.
alter table public.personal_data_retention
  drop constraint personal_data_retention_category_check,
  add constraint personal_data_retention_category_check check(category in
    ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls','assistant_threads','project_attachments'));
alter table public.agent_conversations add column retention_hold boolean not null default false;
alter table public.record_attachments add column retention_hold boolean not null default false;

create table public.retention_attachment_queue (
  id uuid primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  queued_at timestamptz not null default now(),
  foreign key(org_id,id) references public.record_attachments(org_id,id)
);
create index retention_attachment_queue_org_idx on public.retention_attachment_queue(org_id,id);
alter table public.retention_attachment_queue enable row level security;
alter table public.retention_attachment_queue force row level security;
revoke all on public.retention_attachment_queue from public,anon,authenticated,service_role;
create policy guardrail_session on public.retention_attachment_queue as restrictive for all to authenticated
  using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
insert into private.guardrail_table_rules values
  ('public','retention_attachment_queue','server_only','{}','{}','Retention cleanup commands only; source metadata remains until byte deletion succeeds');
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('agent_conversations','retention_hold','internal','metadata',false),
  ('record_attachments','retention_hold','internal','metadata',false),
  ('retention_attachment_queue','id','internal','metadata',false),
  ('retention_attachment_queue','org_id','internal','metadata',false),
  ('retention_attachment_queue','queued_at','internal','metadata',false);

create function private.guard_retention_source() returns trigger
language plpgsql set search_path='' as $$
begin
  if tg_op='DELETE' then
    if old.retention_hold and exists(select 1 from public.organizations where id=old.org_id) then
      raise exception 'Record is held for retention review' using errcode='55000';
    end if;
    return old;
  end if;
  if tg_op='INSERT' then
    if new.retention_hold then raise exception 'Use the retention hold command' using errcode='42501'; end if;
  elsif new.retention_hold is distinct from old.retention_hold
    and current_user in ('authenticated','anon','service_role') then
    raise exception 'Use the retention hold command' using errcode='42501';
  end if;
  return new;
end $$;
revoke all on function private.guard_retention_source() from public,anon,authenticated,service_role;
create trigger guard_retention_source before insert or update or delete on public.agent_conversations
  for each row execute function private.guard_retention_source();
create trigger guard_retention_source before insert or update or delete on public.record_attachments
  for each row execute function private.guard_retention_source();

create function private.guard_retention_attachment_claim() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if exists(select 1 from public.retention_attachment_queue where org_id=old.org_id and id=old.id) then
    raise exception 'Attachment deletion has already been claimed' using errcode='55000';
  end if;
  return new;
end $$;
revoke all on function private.guard_retention_attachment_claim() from public,anon,authenticated,service_role;
create trigger guard_retention_attachment_claim before update on public.record_attachments
  for each row execute function private.guard_retention_attachment_claim();

create function public.set_non_crm_retention_hold(p_org uuid,p_category text,p_id uuid,p_hold boolean) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Retention hold denied' using errcode='42501'; end if;
  if p_id is null or p_hold is null or p_category is null or p_category not in ('assistant_threads','project_attachments') then
    raise exception 'Invalid retention hold' using errcode='22023';
  end if;
  perform 1 from public.organizations where id=p_org for update;
  if p_category='assistant_threads' then
    perform 1 from public.agent_conversations where org_id=p_org and id=p_id for update;
  else
    perform 1 from public.record_attachments where org_id=p_org and id=p_id and record_type='project' for update;
  end if;
  if not found then raise exception 'Retention record unavailable' using errcode='P0002'; end if;
  if p_category='project_attachments' and exists(select 1 from public.retention_attachment_queue where org_id=p_org and id=p_id) then
    raise exception 'Attachment deletion has already been claimed' using errcode='55000';
  end if;
  if p_category='assistant_threads' then
    update public.agent_conversations set retention_hold=p_hold where org_id=p_org and id=p_id;
  else
    update public.record_attachments set retention_hold=p_hold where org_id=p_org and id=p_id;
  end if;
  perform private.personal_data_audit(p_org,'retention_hold_updated',null,jsonb_build_object('held',case when p_hold then 1 else 0 end));
end $$;
revoke all on function public.set_non_crm_retention_hold(uuid,text,uuid,boolean) from public,anon,service_role;
grant execute on function public.set_non_crm_retention_hold(uuid,text,uuid,boolean) to authenticated;

create function private.guard_retention_ocr_link() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  perform 1 from public.record_attachments where org_id=new.org_id
    and id in(new.attachment_id,new.raster_attachment_id) order by id for update;
  if exists(select 1 from public.retention_attachment_queue where org_id=new.org_id and id in(new.attachment_id,new.raster_attachment_id)) then
    raise exception 'Attachment deletion has already been claimed' using errcode='55000';
  end if;
  return new;
end $$;
revoke all on function private.guard_retention_ocr_link() from public,anon,authenticated,service_role;
create trigger guard_retention_ocr_link before insert or update of org_id,attachment_id,raster_attachment_id on public.ocr_documents
  for each row execute function private.guard_retention_ocr_link();

create or replace function public.set_personal_data_retention(p_org uuid,p_category text,p_days integer) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data settings denied' using errcode='42501'; end if;
  if p_category is null or p_category not in ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls','assistant_threads','project_attachments')
    or (p_days is not null and p_days not between 1 and 36500) or (p_category='agent_tool_calls' and p_days<90) then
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

create function private.apply_non_crm_retention(p_org uuid,p_dry_run boolean,p_limit integer) returns jsonb
language plpgsql set search_path='' as $$
declare cutoff timestamptz; ids uuid[]; threads integer:=0; attachments integer:=0; held integer:=0; kept integer; pending integer; result jsonb;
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
  -- Financial parents and OCR evidence are retained regardless of age or settings.
  select count(*) into kept from public.record_attachments a where a.org_id=p_org and
    (a.record_type::text in ('quote','invoice','subscription','purchase_order','expense_claim')
      or exists(select 1 from public.ocr_documents o where o.org_id=p_org and (o.attachment_id=a.id or o.raster_attachment_id=a.id)));
  select count(*) into pending from public.retention_attachment_queue where org_id=p_org;
  result:=jsonb_build_object('assistant_threads',threads,'project_attachments',attachments,'held_records',held,
    'kept_accounting_attachments',kept,'pending_attachments',pending);
  if not p_dry_run then perform private.personal_data_audit(p_org,'non_crm_retention_run',null,result); end if;
  return result;
end $$;
revoke all on function private.apply_non_crm_retention(uuid,boolean,integer) from public,anon,authenticated,service_role;

create or replace function public.run_personal_data_retention(p_org uuid,p_dry_run boolean default true) returns jsonb
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data retention denied' using errcode='42501'; end if;
  if not coalesce(p_dry_run,true) then perform 1 from public.organizations where id=p_org for update; end if;
  return private.apply_personal_data_retention(p_org,coalesce(p_dry_run,true),500)
    || jsonb_build_object('agent_tool_calls',private.apply_agent_tool_retention(p_org,coalesce(p_dry_run,true),500))
    || private.apply_non_crm_retention(p_org,coalesce(p_dry_run,true),500);
end $$;

create or replace function public.purge_personal_data(p_limit integer default 200,p_dry_run boolean default false) returns jsonb
language plpgsql security definer set search_path='' as $$
declare workspace uuid; pass jsonb; category text;
  total jsonb:='{"leads":0,"lead_submissions":0,"contacts":0,"channel_messages":0,"agent_tool_calls":0,"assistant_threads":0,"project_attachments":0,"held_records":0,"kept_accounting_attachments":0,"pending_attachments":0}';
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Scheduled personal data access denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid personal data batch' using errcode='22023'; end if;
  for workspace in select org_id from public.personal_data_retention union select org_id from public.retention_attachment_queue order by org_id loop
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

create function public.pending_non_crm_attachments(p_limit integer default 200,p_org uuid default null)
returns table(id uuid,org_id uuid,record_type text,record_id uuid,path text,size bigint)
language plpgsql security definer set search_path='' as $$
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Retention cleanup denied' using errcode='42501'; end if;
  if p_limit is null or p_limit not between 1 and 1000 then raise exception 'Invalid cleanup batch' using errcode='22023'; end if;
  return query select a.id,a.org_id,a.record_type::text,a.record_id,a.path,a.size
    from public.retention_attachment_queue q join public.record_attachments a on a.org_id=q.org_id and a.id=q.id
    where p_org is null or q.org_id=p_org order by q.queued_at,q.id limit p_limit;
end $$;
revoke all on function public.pending_non_crm_attachments(integer,uuid) from public,anon,authenticated;
grant execute on function public.pending_non_crm_attachments(integer,uuid) to service_role;

create function public.ack_non_crm_attachment(p_org uuid,p_id uuid) returns boolean
language plpgsql security definer set search_path='' as $$
declare item public.record_attachments;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Retention cleanup denied' using errcode='42501'; end if;
  perform 1 from public.retention_attachment_queue where org_id=p_org and id=p_id for update;
  if not found then return false; end if;
  select * into item from public.record_attachments where org_id=p_org and id=p_id for update;
  if item.id is null or item.record_type<>'project' or item.retention_hold
    or exists(select 1 from public.ocr_documents where org_id=p_org and (attachment_id=p_id or raster_attachment_id=p_id))
    or exists(select 1 from storage.objects where bucket_id='record-attachments' and name=item.path) then
    raise exception 'Attachment cleanup is not confirmed' using errcode='55000';
  end if;
  delete from public.retention_attachment_queue where org_id=p_org and id=p_id;
  delete from public.record_attachments where org_id=p_org and id=p_id;
  perform private.personal_data_audit(p_org,'retention_attachment_erased',null,jsonb_build_object('project_attachments',1));
  return true;
end $$;
revoke all on function public.ack_non_crm_attachment(uuid,uuid) from public,anon,authenticated;
grant execute on function public.ack_non_crm_attachment(uuid,uuid) to service_role;

create function public.count_pending_non_crm_attachments(p_org uuid default null) returns integer
language plpgsql security definer set search_path='' as $$
declare n integer;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Retention cleanup denied' using errcode='42501'; end if;
  select count(*) into n from public.retention_attachment_queue where p_org is null or org_id=p_org;
  return n;
end $$;
revoke all on function public.count_pending_non_crm_attachments(uuid) from public,anon,authenticated;
grant execute on function public.count_pending_non_crm_attachments(uuid) to service_role;
