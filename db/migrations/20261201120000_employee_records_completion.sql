alter table public.hr_ssf_employees alter column ssf_number drop not null;
alter policy hr_ssf_employees_read on public.hr_ssf_employees
  using(private.hr_ssf_viewer(org_id) and (ssf_number is not null or private.hr_ssf_manager(org_id)));

create function private.guard_employee_wage_dates() returns trigger language plpgsql set search_path='' as $$
begin
  if tg_table_name='hr_ssf_monthly_wages' then
    if not exists(select 1 from public.hr_ssf_employees where org_id=new.org_id and id=new.employee_id and ssf_number is not null) then
      raise exception 'Social Security enrollment required' using errcode='22023';
    end if;
  elsif exists(select 1 from public.hr_ssf_monthly_wages w where w.org_id=new.org_id and w.employee_id=new.id
    and (new.hire_date>=(private.ssf_month_start(w.month)+interval '1 month')::date
      or (new.termination_date is not null and new.termination_date<private.ssf_month_start(w.month)))) then
    raise exception 'Recorded monthly wages exist outside the employment dates' using errcode='22023';
  end if;
  return new;
end $$;
revoke all on function private.guard_employee_wage_dates() from public,anon,authenticated,service_role;
create trigger guard_employee_wage_dates before update of hire_date,termination_date on public.hr_ssf_employees
  for each row execute function private.guard_employee_wage_dates();
create trigger guard_employee_enrollment before insert or update on public.hr_ssf_monthly_wages
  for each row execute function private.guard_employee_wage_dates();

alter table public.hr_employee_documents
  alter column metadata drop not null, alter column ciphertext drop not null,
  add column previous_id uuid,
  add column erase_after timestamptz,
  add column legal_hold boolean not null default false,
  add column erased_at timestamptz,
  add constraint hr_employee_documents_previous_fk foreign key(org_id,previous_id) references public.hr_employee_documents(org_id,id),
  add constraint hr_employee_documents_payload_state check(
    (erased_at is null and metadata is not null and ciphertext is not null)
    or (erased_at is not null and metadata is null and ciphertext is null and not legal_hold)),
  add constraint hr_employee_documents_retention_date check(erase_after is null or isfinite(erase_after));
alter table public.hr_employee_documents drop constraint hr_employee_documents_ciphertext_check;
alter table public.hr_employee_documents add constraint hr_employee_documents_ciphertext_check
  check(octet_length(ciphertext)<=14000000 and ciphertext ~ '^p2\.[1-9][0-9]{0,3}\.[A-Za-z0-9_-]{16}\.[A-Za-z0-9_-]{22}\.[A-Za-z0-9_-]+$');
create unique index hr_employee_documents_previous_idx on public.hr_employee_documents(org_id,previous_id);
create index hr_employee_documents_expiry_idx on public.hr_employee_documents(erase_after,org_id,id) where erased_at is null and not legal_hold;

create table private.hr_employee_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  enabled boolean not null default false,
  lead_days integer not null default 30 check(lead_days between 0 and 365),
  checked_at timestamptz
);
create table private.hr_employee_reminder_deliveries (
  org_id uuid not null,
  recipient_id uuid not null,
  employee_id uuid not null,
  kind text not null check(kind in ('probation_end','contract_end')),
  due_on date not null,
  primary key(org_id,recipient_id,employee_id,kind,due_on),
  foreign key(org_id,employee_id) references public.hr_ssf_employees(org_id,id) on delete cascade,
  foreign key(org_id,recipient_id) references public.memberships(org_id,user_id) on delete cascade
);
create index hr_employee_reminder_employee_idx on private.hr_employee_reminder_deliveries(org_id,employee_id);
revoke all on private.hr_employee_settings,private.hr_employee_reminder_deliveries from public,anon,authenticated,service_role;

create function private.employee_due_dates(p_org uuid,p_days integer)
returns table(employee_id uuid,employee_code text,full_name text,kind text,due_on date,days integer)
language sql stable set search_path='' as $$
  select e.id,e.employee_code,e.full_name,d.kind,d.due_on,d.due_on-timezone('Asia/Bangkok',now())::date
  from public.hr_ssf_employees e join public.hr_employee_records r on r.org_id=e.org_id and r.employee_id=e.id
  cross join lateral (values ('probation_end',r.probation_end),('contract_end',r.contract_end)) d(kind,due_on)
  where e.org_id=p_org and (e.termination_date is null or e.termination_date>=timezone('Asia/Bangkok',now())::date)
    and d.due_on between timezone('Asia/Bangkok',now())::date and timezone('Asia/Bangkok',now())::date+p_days;
$$;
revoke all on function private.employee_due_dates(uuid,integer) from public,anon,authenticated,service_role;

create or replace function public.hr_employee_command(p_org uuid,p_command text,p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path='' as $$
declare
  employee uuid; hired date; probation date; ending date;
  document public.hr_employee_documents; previous public.hr_employee_documents;
  result jsonb; page integer:=0; doc_page integer:=0; reminder_page integer:=0; lead integer;
  expires timestamptz; access_ids text[];
begin
  if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
  if p_data is null or jsonb_typeof(p_data)<>'object' then raise exception 'Invalid HR command' using errcode='22023'; end if;
  if p_command='list' then
    page:=coalesce((p_data->>'page')::integer,0); doc_page:=coalesce((p_data->>'doc_page')::integer,0);
    reminder_page:=coalesce((p_data->>'reminder_page')::integer,0);
    if page not between 0 and 100000 or doc_page not between 0 and 100000 or reminder_page not between 0 and 100000 then raise exception 'Invalid page' using errcode='22023'; end if;
    lead:=coalesce((select lead_days from private.hr_employee_settings where org_id=p_org),30);
    with employees as (
      select e.id,e.employee_code,e.full_name,e.hire_date,e.termination_date,r.position,r.department,r.probation_end,r.contract_end,
        (select count(*) from public.hr_employee_documents d where d.org_id=p_org and d.employee_id=e.id) as document_count
      from public.hr_ssf_employees e left join public.hr_employee_records r on r.org_id=e.org_id and r.employee_id=e.id
      where e.org_id=p_org order by e.employee_code,e.id limit 25 offset page*25
    )
    select jsonb_build_object('employees',coalesce((select jsonb_agg(to_jsonb(e) order by e.employee_code,e.id) from employees e),'[]'),
      'total',(select count(*) from public.hr_ssf_employees where org_id=p_org),
      'documents',coalesce((select jsonb_agg(to_jsonb(d) order by d.created_at desc,d.id) from employees e cross join lateral (
        select id,employee_id,created_at,previous_id,to_char(timezone('Asia/Bangkok',erase_after),'YYYY-MM-DD') as erase_after,legal_hold,erased_at from public.hr_employee_documents
        where org_id=p_org and employee_id=e.id order by created_at desc,id limit 10 offset doc_page*10
      ) d),'[]'),
      'reminders',coalesce((select jsonb_agg(to_jsonb(d)) from (select * from private.employee_due_dates(p_org,lead) order by due_on,employee_id,kind limit 25 offset reminder_page*25) d),'[]'),
      'reminder_total',(select count(*) from private.employee_due_dates(p_org,lead)),
      'settings',jsonb_build_object('lead_days',lead,'enabled',coalesce((select enabled from private.hr_employee_settings where org_id=p_org),false))) into result;
    insert into public.audit_log(org_id,actor_id,entity,action,summary) values(p_org,auth.uid(),'hr_employee','read','Read HR employee view');
    select array_agg(distinct employee_id) into access_ids from (
      select value->>'id' as employee_id from jsonb_array_elements(result->'employees')
      union select value->>'employee_id' from jsonb_array_elements(result->'reminders')
    ) ids;
    if cardinality(access_ids)>0 then
      perform public.record_data_access(p_org,'detail','employee',access_ids,
        array['employee_code','full_name','hire_date','position','department','probation_end','contract_end','documents'],'hr_records');
    end if;
    return result;
  elsif p_command='settings' then
    if jsonb_typeof(p_data->'enabled') is distinct from 'boolean' or (p_data->>'lead_days')::integer not between 0 and 365 or p_data->>'lead_days' is null then raise exception 'Invalid reminder settings' using errcode='22023'; end if;
    insert into private.hr_employee_settings(org_id,enabled,lead_days) values(p_org,(p_data->>'enabled')::boolean,(p_data->>'lead_days')::integer)
      on conflict(org_id) do update set enabled=excluded.enabled,lead_days=excluded.lead_days;
  elsif p_command in ('document','document_policy','delete_document') then
    select employee_id into employee from public.hr_employee_documents where org_id=p_org and id=(p_data->>'id')::uuid;
    perform 1 from public.hr_ssf_employees where org_id=p_org and id=employee for update;
    if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
    select * into document from public.hr_employee_documents where org_id=p_org and id=(p_data->>'id')::uuid for update;
    if not found or document.erased_at is not null then raise exception 'Document unavailable' using errcode='P0002'; end if;
    if p_command='document' then
      if not document.legal_hold and document.erase_after<=now() then raise exception 'Document unavailable' using errcode='P0002'; end if;
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(p_org,auth.uid(),'hr_employee_document',document.id,'read','Read encrypted employee document');
      perform public.record_data_access(p_org,'export','employee',array[document.employee_id::text],
        array['document_content','document_filename'],'hr_documents',1);
      return jsonb_build_object('id',document.id,'employee_id',document.employee_id,'metadata',document.metadata,'ciphertext',document.ciphertext);
    end if;
    if coalesce(length(btrim(p_data->>'review_ref')),0) not between 1 and 200 then raise exception 'Review reference required' using errcode='22023'; end if;
    if p_command='delete_document' then
      if document.legal_hold or p_data->'confirmed' is distinct from 'true'::jsonb then raise exception 'Document held or erasure not confirmed' using errcode='22023'; end if;
      update public.hr_employee_documents set metadata=null,ciphertext=null,erased_at=now() where org_id=p_org and id=document.id;
    else
      expires:=nullif(p_data->>'erase_after','')::timestamptz;
      if jsonb_typeof(p_data->'legal_hold') is distinct from 'boolean' or expires is null or not isfinite(expires) then raise exception 'Retention date and hold decision required' using errcode='22023'; end if;
      update public.hr_employee_documents set erase_after=expires,legal_hold=(p_data->>'legal_hold')::boolean where org_id=p_org and id=document.id;
    end if;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(p_org,auth.uid(),'hr_employee_document',document.id,p_command,'Reviewed employee document lifecycle',jsonb_build_object('reviewRef',btrim(p_data->>'review_ref')));
    return '{}'::jsonb;
  elsif p_command='profile' then
    employee:=(p_data->>'employee_id')::uuid;
    hired:=(p_data->>'hire_date')::date;
    if employee is null or hired is null then raise exception 'Invalid employee profile' using errcode='22023'; end if;
    perform 1 from public.organizations where id=p_org for update;
    if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
    if exists(select 1 from public.hr_ssf_employees where id=employee and org_id<>p_org) then raise exception 'Employee unavailable' using errcode='P0002'; end if;
    insert into public.hr_ssf_employees(id,org_id,employee_code,full_name,hire_date)
      values(employee,p_org,btrim(p_data->>'employee_code'),btrim(p_data->>'full_name'),hired)
      on conflict(id) do update set employee_code=excluded.employee_code,full_name=excluded.full_name,hire_date=excluded.hire_date,updated_at=now()
        where hr_ssf_employees.org_id=p_org;
    if not found then raise exception 'Employee unavailable' using errcode='P0002'; end if;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(p_org,auth.uid(),'hr_employee',employee,'profile','Saved employee identity');
    return '{}'::jsonb;
  elsif p_command in ('save','attach','check_employee') then
    employee:=(p_data->>'employee_id')::uuid;
    select hire_date into hired from public.hr_ssf_employees where org_id=p_org and id=employee for update;
    if not found then raise exception 'Employee unavailable' using errcode='P0002'; end if;
    if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
    if p_command='check_employee' then return '{}'::jsonb; end if;
    if p_command='save' then
      probation:=nullif(p_data->>'probation_end','')::date; ending:=nullif(p_data->>'contract_end','')::date;
      if probation<hired or ending<hired then raise exception 'Contract dates cannot precede hire date' using errcode='22023'; end if;
      insert into public.hr_employee_records(org_id,employee_id,position,department,probation_end,contract_end)
        values(p_org,employee,btrim(p_data->>'position'),btrim(p_data->>'department'),probation,ending)
        on conflict(org_id,employee_id) do update set position=excluded.position,department=excluded.department,probation_end=excluded.probation_end,contract_end=excluded.contract_end,updated_at=now();
    else
      expires:=nullif(p_data->>'erase_after','')::timestamptz;
      if expires is null or not isfinite(expires) or expires<=now() then raise exception 'Future retention date required' using errcode='22023'; end if;
      if nullif(p_data->>'previous_id','') is not null then
        select * into previous from public.hr_employee_documents where org_id=p_org and id=(p_data->>'previous_id')::uuid and employee_id=employee;
        if not found then raise exception 'Previous document unavailable' using errcode='P0002'; end if;
      end if;
      insert into public.hr_employee_documents(org_id,id,employee_id,metadata,ciphertext,previous_id,erase_after)
        values(p_org,(p_data->>'id')::uuid,employee,p_data->>'metadata',p_data->>'ciphertext',previous.id,expires);
    end if;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org,auth.uid(),case when p_command='save' then 'hr_employee' else 'hr_employee_document' end,
        case when p_command='save' then employee else (p_data->>'id')::uuid end,p_command,'Saved HR employee data');
    return '{}'::jsonb;
  else raise exception 'Invalid HR command' using errcode='22023';
  end if;
  insert into public.audit_log(org_id,actor_id,entity,action,summary) values(p_org,auth.uid(),'hr_employee',p_command,'Updated HR employee settings');
  return '{}'::jsonb;
end $$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'hr_employee_documents',a.attname,'personal','metadata',true from pg_catalog.pg_attribute a
where a.attrelid='public.hr_employee_documents'::regclass and a.attnum>0 and not a.attisdropped
on conflict do nothing;

alter table public.notifications drop constraint notifications_event_check;
alter table public.notifications add constraint notifications_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled','hr_approval_requested','hr_request_changed','hr_employee_due'));
alter table public.notification_preferences drop constraint notification_preferences_event_check;
alter table public.notification_preferences add constraint notification_preferences_event_check check (event in ('ticket_assigned','ticket_mentioned','ticket_status_changed','invitation_accepted','new_sign_in','approval_requested','agent_completed','ocr_completed','chat_message','inbox_sla_warning','inbox_sla_breached','telesale_callback','appointment_booked','appointment_rescheduled','appointment_cancelled','hr_approval_requested','hr_request_changed','hr_employee_due'));
create policy hr_notifications_current_access on public.notifications as restrictive for select to authenticated
  using(event<>'hr_employee_due' or private.hr_ssf_manager(org_id));

create function private.employee_reminder_recipient(p_org uuid,p_user uuid) returns boolean
language sql stable set search_path='' as $$
  select exists(select 1 from public.memberships m where m.org_id=p_org and m.user_id=p_user and m.deactivated_at is null and m.role in ('owner','admin'))
    and exists(select 1 from public.user_roles ur join public.role_permissions rp on rp.role_key=ur.role_key
      where ur.org_id=p_org and ur.user_id=p_user and rp.permission_key='hr:access')
    and exists(select 1 from public.user_roles ur join public.role_permissions rp on rp.role_key=ur.role_key
      where ur.org_id=p_org and ur.user_id=p_user and rp.permission_key='notifications:access')
    and not exists(select 1 from public.notification_preferences p where p.org_id=p_org and p.user_id=p_user and p.event='hr_employee_due' and not p.in_app);
$$;
revoke all on function private.employee_reminder_recipient(uuid,uuid) from public,anon,authenticated,service_role;

create function public.hr_process_employee_records() returns jsonb
language plpgsql security definer set search_path='' as $$
declare workspace record; due record; inserted integer; sent integer:=0; erased integer:=0; changed integer;
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Service access required' using errcode='42501'; end if;
  for workspace in select * from private.hr_employee_settings where enabled
    order by checked_at nulls first,org_id limit 100 for update skip locked loop
    for due in select d.*,m.user_id as recipient_id from private.employee_due_dates(workspace.org_id,workspace.lead_days) d
      join public.memberships m on m.org_id=workspace.org_id and m.role in ('owner','admin')
      where private.employee_reminder_recipient(workspace.org_id,m.user_id)
        and not exists(select 1 from private.hr_employee_reminder_deliveries sent where sent.org_id=workspace.org_id
          and sent.recipient_id=m.user_id and sent.employee_id=d.employee_id and sent.kind=d.kind and sent.due_on=d.due_on)
      order by d.due_on,d.employee_id,d.kind,m.user_id limit 1000
    loop
      perform 1 from public.hr_ssf_employees where org_id=workspace.org_id and id=due.employee_id for update;
      if not private.employee_reminder_recipient(workspace.org_id,due.recipient_id) or not exists(
        select 1 from public.hr_ssf_employees e join public.hr_employee_records r on r.org_id=e.org_id and r.employee_id=e.id
        where e.org_id=workspace.org_id and e.id=due.employee_id
          and (e.termination_date is null or e.termination_date>=timezone('Asia/Bangkok',now())::date)
          and case due.kind when 'probation_end' then r.probation_end else r.contract_end end=due.due_on
          and due.due_on between timezone('Asia/Bangkok',now())::date and timezone('Asia/Bangkok',now())::date+workspace.lead_days
      ) then continue; end if;
      insert into private.hr_employee_reminder_deliveries(org_id,recipient_id,employee_id,kind,due_on)
        values(workspace.org_id,due.recipient_id,due.employee_id,due.kind,due.due_on) on conflict do nothing;
      get diagnostics inserted=row_count;
      if inserted=1 then
        perform private.notify(workspace.org_id,due.recipient_id,null,'hr_employee_due','Review upcoming employee dates. / ตรวจสอบวันครบกำหนดของพนักงาน','/hr/employees');
        sent:=sent+1;
      end if;
    end loop;
    update private.hr_employee_settings set checked_at=now() where org_id=workspace.org_id;
  end loop;
  -- Keep erasure batches small and independent of whether reminders are enabled.
  for workspace in select org_id,id,employee_id from public.hr_employee_documents
    where erased_at is null and not legal_hold and erase_after<=now() order by erase_after,org_id,id limit 100 loop
    perform 1 from public.hr_ssf_employees where org_id=workspace.org_id and id=workspace.employee_id for update;
    update public.hr_employee_documents set ciphertext=null,metadata=null,erased_at=now()
      where org_id=workspace.org_id and id=workspace.id and erased_at is null and not legal_hold and erase_after<=now();
    get diagnostics changed=row_count;
    if changed>0 then
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(workspace.org_id,null,'hr_employee_document',workspace.id,'erased','Erased expired employee document');
      erased:=erased+changed;
    end if;
  end loop;
  return jsonb_build_object('sent',sent,'erased',erased);
end $$;
revoke all on function public.hr_process_employee_records() from public,anon,authenticated;
grant execute on function public.hr_process_employee_records() to service_role;

-- Main's 20261130200000_sensitive_ssf_fields treats every row without ciphertext as a legacy plaintext
-- number. An employee awaiting enrollment (above: ssf_number is nullable) has no number to encrypt, so
-- these three functions are main's definitions with one predicate each: such a row is not pending
-- migration, does not block insured-number changes, and is listed only to HR managers, as
-- hr_ssf_employees_read already requires for direct reads.
create or replace function public.hr_list_ssf_employees(p_org uuid)
returns table(id uuid,org_id uuid,member_id uuid,employee_code text,title_prefix text,full_name text,ssf_number text,
  hire_date date,termination_date date,termination_reason text,hospital_note text,created_at timestamptz,updated_at timestamptz,filing_identity jsonb)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.hr_ssf_viewer(p_org) then raise exception 'Social Security report access required' using errcode='42501'; end if;
  return query select e.id,e.org_id,e.member_id,e.employee_code,e.title_prefix,e.full_name,
    'xxxxxxxxxx'||right(e.ssf_number,3),e.hire_date,e.termination_date,e.termination_reason,e.hospital_note,e.created_at,e.updated_at,e.filing_identity
    from public.hr_ssf_employees e where e.org_id=p_org and (e.ssf_number is not null or private.hr_ssf_manager(p_org));
end $$;
create or replace function public.hr_save_ssf_employee(p_org uuid,p_actor uuid,p_data jsonb) returns uuid
language plpgsql security definer set search_path='' as $$
declare
  p_org_id uuid := p_org;
  p_id uuid := (p_data->>'id')::uuid;
  p_employee_code text := p_data->>'employee_code';
  p_full_name text := p_data->>'full_name';
  p_ssf_number text := p_data->>'ssf_number';
  p_hire_date date := (p_data->>'hire_date')::date;
  p_member_id uuid := (p_data->>'member_id')::uuid;
  p_title_prefix text := p_data->>'title_prefix';
  p_termination_date date := (p_data->>'termination_date')::date;
  p_termination_reason text := p_data->>'termination_reason';
  p_hospital_note text := p_data->>'hospital_note';
  protected_cipher text := p_data->>'ssf_ciphertext';
  protected_lookup text := p_data->>'ssf_lookup';
  current_row public.hr_ssf_employees;
  existing_org uuid;
  clean_code text := btrim(p_employee_code);
  clean_name text := btrim(p_full_name);
  clean_ssf text := btrim(p_ssf_number);
  clean_title text := nullif(btrim(p_title_prefix), '');
  clean_reason text := nullif(btrim(p_termination_reason), '');
  clean_hospital text := nullif(btrim(p_hospital_note), '');
begin
  perform private.ssf_maintenance_actor(p_org,p_actor);
  if p_id is null or clean_code is null or clean_code = '' or clean_name is null or clean_name = '' or p_hire_date is null or not isfinite(p_hire_date) then
    raise exception 'Invalid Social Security employee details';
  end if;
  if p_termination_date is not null and (not isfinite(p_termination_date) or p_termination_date < p_hire_date) then
    raise exception 'Termination date cannot precede hire date';
  end if;
  if (p_termination_date is null) <> (clean_reason is null) then
    raise exception 'Termination date and reason must be provided together';
  end if;
  perform 1 from public.organizations where id=p_org_id for update;
  perform private.ssf_maintenance_actor(p_org,p_actor);
  select * into current_row from public.hr_ssf_employees where org_id=p_org and id=p_id;
  if protected_cipher is null and protected_lookup is null and clean_ssf is null then
    if current_row.id is null then raise exception 'Insured number required' using errcode='22023'; end if;
    clean_ssf:=current_row.ssf_number; protected_cipher:=current_row.ssf_ciphertext; protected_lookup:=current_row.ssf_lookup;
  else
    perform private.validate_ssf_protected(clean_ssf,protected_cipher,protected_lookup);
    if exists(select 1 from public.hr_ssf_employees where org_id=p_org and ssf_ciphertext is null and ssf_number is not null) then
      raise exception 'Complete insured number migration before changing numbers' using errcode='55000';
    end if;
    perform private.check_ssf_lookup_key(p_org,protected_lookup);
  end if;
  select org_id into existing_org from public.hr_ssf_employees where id=p_id;
  if found and existing_org <> p_org_id then
    raise exception 'Employee identifier conflict';
  end if;
  if exists (
    select 1 from public.hr_ssf_monthly_wages w
    where w.org_id=p_org_id and w.employee_id=p_id
      and (
        p_hire_date >= (private.ssf_month_start(w.month) + interval '1 month')::date
        or (p_termination_date is not null and p_termination_date < private.ssf_month_start(w.month))
      )
  ) then
    raise exception 'Recorded monthly wages exist outside the employment dates';
  end if;
  insert into public.hr_ssf_employees(
    id,org_id,member_id,employee_code,title_prefix,full_name,ssf_number,ssf_ciphertext,ssf_lookup,hire_date,termination_date,termination_reason,hospital_note,updated_at
  ) values (
    p_id,p_org_id,p_member_id,clean_code,clean_title,clean_name,clean_ssf,protected_cipher,protected_lookup,p_hire_date,p_termination_date,clean_reason,clean_hospital,now()
  ) on conflict(id) do update set
    member_id=excluded.member_id,
    employee_code=excluded.employee_code,
    title_prefix=excluded.title_prefix,
    full_name=excluded.full_name,
    ssf_number=excluded.ssf_number,
    ssf_ciphertext=excluded.ssf_ciphertext,
    ssf_lookup=excluded.ssf_lookup,
    hire_date=excluded.hire_date,
    termination_date=excluded.termination_date,
    termination_reason=excluded.termination_reason,
    hospital_note=excluded.hospital_note,
    updated_at=now()
    where hr_ssf_employees.org_id=excluded.org_id;
  if not found then raise exception 'Employee identifier conflict'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,p_actor,'hr_ssf_employee',p_id,'updated','Updated Social Security employee record');
  return p_id;
end;
$$;
create or replace function public.hr_ssf_migration_batch(p_org uuid,p_actor uuid,p_limit integer default 100)
returns table(org_id uuid,id uuid,ssf_number text)
language plpgsql security definer set search_path='' as $$
begin
  if current_setting('role',true) is distinct from 'service_role' then raise exception 'Installation maintenance required' using errcode='42501'; end if;
  perform private.ssf_maintenance_actor(p_org,p_actor);
  if p_limit is null or p_limit not between 1 and 100 then raise exception 'Invalid migration batch' using errcode='22023'; end if;
  return query select e.org_id,e.id,e.ssf_number from public.hr_ssf_employees e where e.org_id=p_org and e.ssf_ciphertext is null and e.ssf_number is not null order by e.id limit p_limit;
end $$;
