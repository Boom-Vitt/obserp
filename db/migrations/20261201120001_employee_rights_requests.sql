create or replace function private.dsr_command_core(p_org uuid,p_command text,p_data jsonb default '{}') returns jsonb
language plpgsql security definer set search_path='' as $$
declare item public.dsr_requests; result jsonb; records jsonb; deadline integer; event_detail jsonb:='{}'; subject_value jsonb; allowed text[];
  today date:=timezone('Asia/Bangkok',now())::date; attachment public.record_attachments; cleanup_id uuid; cleanup_kind text;
begin
  if not private.is_org_staff(p_org) then raise exception 'DSR access denied' using errcode='42501'; end if;
  if p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>16000 then raise exception 'Invalid DSR command' using errcode='22023'; end if;
  allowed:=case p_command when 'create' then array['type','receivedOn','channel','subject'] when 'settings' then array['deadlineDays']
    when 'verify' then array['id','method','status'] when 'close' then array['id','outcome','reason']
    when 'find' then array['id'] when 'export' then array['id'] when 'erase' then array['id','confirmed']
    when 'recording_erased' then array['id','recordingId'] when 'attachment_cleanup' then array['id','attachmentId']
    when 'attachment_erased' then array['id','attachmentId'] else array[]::text[] end;
  if exists(select 1 from jsonb_object_keys(p_data) k where not(k=any(allowed))) then raise exception 'Unknown DSR field' using errcode='22023'; end if;
  select coalesce((select deadline_days from public.dsr_settings where org_id=p_org),30) into deadline;
  if p_command='list' then
    select coalesce(jsonb_agg(to_jsonb(r)||jsonb_build_object('history',coalesce((select jsonb_agg(to_jsonb(e) order by e.created_at,e.id) from public.dsr_events e where e.org_id=p_org and e.request_id=r.id),'[]')) order by r.due_on,r.id),'[]') into result
      from public.dsr_requests r where r.org_id=p_org;
    return jsonb_build_object('requests',result,'deadlineDays',deadline);
  elsif p_command='deadlines' then
    return (select jsonb_build_object('overdue',count(*) filter(where due_on<today),'dueSoon',count(*) filter(where due_on>=today and due_on<=today+7)) from public.dsr_requests where org_id=p_org and status='open');
  elsif p_command='refused_requests' then
    select coalesce(jsonb_agg(jsonb_build_object('id',id,'type',request_type,'receivedOn',received_on,'outcome',outcome,'reason',outcome_reason,'closedAt',closed_at) order by closed_at),'[]') into result from public.dsr_requests where org_id=p_org and outcome in ('refused','partly_fulfilled');
  elsif p_command='settings' then
    if (p_data->>'deadlineDays') is null or (p_data->>'deadlineDays')::integer not between 1 and 365 then raise exception 'Invalid deadline' using errcode='22023'; end if;
    insert into public.dsr_settings(org_id,deadline_days) values(p_org,(p_data->>'deadlineDays')::integer) on conflict(org_id) do update set deadline_days=excluded.deadline_days;
    result:=jsonb_build_object('deadlineDays',p_data->'deadlineDays');
  elsif p_command='create' then
    subject_value:=p_data->'subject';
    if jsonb_typeof(subject_value) is distinct from 'object' or jsonb_typeof(subject_value->'name') is distinct from 'string'
      or coalesce(length(btrim(subject_value->>'name')),0) not between 1 and 200
      or exists(select 1 from jsonb_object_keys(subject_value) k where k not in ('name','email','phone','userId','employeeId'))
      or exists(select 1 from jsonb_each(subject_value) where jsonb_typeof(value)<>'string')
      or coalesce(length(btrim(p_data->>'channel')),0) not between 1 and 120
      or p_data->>'type' is null or p_data->>'type' not in ('access','portability','objection','erasure','restriction','rectification','consent_withdrawal')
      or p_data->>'receivedOn' is null or p_data->>'receivedOn' !~ '^[0-9]{4}-[0-9]{2}-[0-9]{2}$'
      or length(coalesce(subject_value->>'email',''))>320 or length(coalesce(subject_value->>'phone',''))>80
      or (subject_value ? 'email' and (subject_value->>'email') !~ '^[^[:space:]@]+@[^[:space:]@]+\.[^[:space:]@]+$')
      or (subject_value ? 'phone' and private.telesale_number(subject_value->>'phone') is null) then raise exception 'Invalid DSR intake' using errcode='22023'; end if;
    if subject_value ? 'userId' and not exists(select 1 from public.memberships where org_id=p_org and user_id=(subject_value->>'userId')::uuid) then raise exception 'Subject is not a workspace member' using errcode='22023'; end if;
    if subject_value ? 'userId' then subject_value:=jsonb_set(subject_value,'{userId}',to_jsonb(((subject_value->>'userId')::uuid)::text)); end if;
    if subject_value ? 'employeeId' then
      if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
      if not exists(select 1 from public.hr_ssf_employees where org_id=p_org and id=(subject_value->>'employeeId')::uuid) then raise exception 'Employee unavailable' using errcode='P0002'; end if;
      subject_value:=jsonb_set(subject_value,'{employeeId}',to_jsonb(((subject_value->>'employeeId')::uuid)::text));
    end if;
    insert into public.dsr_requests(org_id,request_type,received_on,channel,subject,due_on,created_by)
      values(p_org,p_data->>'type',(p_data->>'receivedOn')::date,btrim(p_data->>'channel'),subject_value,(p_data->>'receivedOn')::date+deadline,auth.uid()) returning * into item;
    result:=to_jsonb(item); event_detail:=jsonb_build_object('type',item.request_type,'dueOn',item.due_on);
  elsif p_command in ('verify','find','export','erase','close','recording_erased','attachment_cleanup','attachment_erased') then
    select * into item from public.dsr_requests where org_id=p_org and id=(p_data->>'id')::uuid for update;
    if item.id is null then raise exception 'DSR request unavailable' using errcode='P0002'; end if;
    if p_command in ('verify','erase','close') and item.status='closed' then raise exception 'DSR request is closed' using errcode='22023'; end if;
    if p_command in ('find','export','erase') and item.subject ? 'employeeId' and not private.hr_ssf_manager(p_org) then
      raise exception 'HR administrator access required' using errcode='42501';
    end if;
    case p_command
    when 'verify' then
      if p_data->>'status' is null or p_data->>'status' not in ('verified','failed') or coalesce(length(btrim(p_data->>'method')),0) not between 1 and 500 then raise exception 'Identity verification method required' using errcode='22023'; end if;
      update public.dsr_requests set verification_status=p_data->>'status',verification_method=btrim(p_data->>'method'),verified_by=auth.uid(),verified_at=now() where id=item.id returning * into item;
      result:=to_jsonb(item); event_detail:=jsonb_build_object('status',item.verification_status,'method',item.verification_method);
    when 'close' then
      if p_data->>'outcome' is null or p_data->>'outcome' not in ('fulfilled','partly_fulfilled','refused')
        or length(coalesce(p_data->>'reason',''))>4000 or (p_data->>'outcome' in ('partly_fulfilled','refused') and coalesce(length(btrim(p_data->>'reason')),0)=0)
        or (p_data->>'outcome'<>'refused' and item.verification_status<>'verified') then raise exception 'A verified subject and outcome reason are required' using errcode='22023'; end if;
      update public.dsr_requests set status='closed',outcome=p_data->>'outcome',outcome_reason=nullif(btrim(p_data->>'reason'),''),closed_at=now() where id=item.id returning * into item;
      result:=to_jsonb(item); event_detail:=jsonb_build_object('outcome',item.outcome,'reason',item.outcome_reason);
    when 'recording_erased','attachment_cleanup','attachment_erased' then
      cleanup_kind:=case when p_command='recording_erased' then 'recording' else 'attachment' end;
      cleanup_id:=(p_data->>(cleanup_kind||'Id'))::uuid;
      if item.verification_status<>'verified' or item.request_type<>'erasure' or item.erasure_result is null or cleanup_id is null
        or not exists(select 1 from jsonb_array_elements(item.erasure_result->'pendingFiles') where value->>'kind'=cleanup_kind and value->>'id'=cleanup_id::text)
        then raise exception 'File cleanup is not authorized' using errcode='22023'; end if;
      if cleanup_kind='attachment' then
        select * into attachment from public.record_attachments where org_id=p_org and id=cleanup_id for update;
        if attachment.id is null or attachment.record_type::text not in ('client','deal')
          or exists(select 1 from public.ocr_documents where org_id=p_org and (attachment_id=cleanup_id or raster_attachment_id=cleanup_id)) then raise exception 'Attachment requires retention review' using errcode='22023'; end if;
        if p_command='attachment_erased' then
          if not exists(select 1 from public.dsr_events where org_id=p_org and request_id=item.id and action='attachment_cleanup' and detail->>'attachmentId'=cleanup_id::text)
            or exists(select 1 from storage.objects where bucket_id='record-attachments' and name=attachment.path) then raise exception 'Attachment cleanup is not confirmed' using errcode='22023'; end if;
          delete from public.record_attachments where org_id=p_org and id=cleanup_id;
        end if;
      elsif exists(select 1 from public.telesale_recordings where org_id=p_org and id=cleanup_id) then raise exception 'Recording cleanup is not confirmed' using errcode='22023';
      end if;
      if p_command='attachment_cleanup' then result:=to_jsonb(attachment);
      else
        select jsonb_set(item.erasure_result,'{pendingFiles}',coalesce(jsonb_agg(value) filter(where value->>'kind'<>cleanup_kind or value->>'id'<>cleanup_id::text),'[]')) into result from jsonb_array_elements(item.erasure_result->'pendingFiles');
        select jsonb_set(result,'{modules}',jsonb_agg(case when value->>'module'=case when cleanup_kind='recording' then 'telesale_recordings' else 'record_attachments' end and value->>'action'='kept' then jsonb_set(value,'{count}',to_jsonb(greatest(0,(value->>'count')::integer-1))) else value end)) into result from jsonb_array_elements(result->'modules');
        result:=jsonb_set(result,'{modules}',(result->'modules')||jsonb_build_array(jsonb_build_object('module',case when cleanup_kind='recording' then 'telesale_recordings' else 'record_attachments' end,'action','erased','count',1)));
        update public.dsr_requests set erasure_result=result where id=item.id;
      end if;
      event_detail:=jsonb_build_object(cleanup_kind||'Id',cleanup_id);
    else
      if item.verification_status<>'verified' then raise exception 'Verified identity is required' using errcode='42501'; end if;
      if p_command in ('export','erase') and (item.verification_status<>'verified' or
        (nullif(item.subject->>'email','') is null and nullif(item.subject->>'phone','') is null and nullif(item.subject->>'userId','') is null and nullif(item.subject->>'employeeId','') is null)) then raise exception 'Verified identity and a stable identifier are required' using errcode='42501'; end if;
      if p_command='export' and item.request_type not in ('access','portability') then raise exception 'Request does not permit export' using errcode='22023'; end if;
      if p_command='erase' and (item.request_type<>'erasure' or p_data->'confirmed' is distinct from 'true'::jsonb) then raise exception 'An erasure request and explicit confirmation are required' using errcode='22023'; end if;
      if p_command='export' and item.subject ? 'employeeId' and (
        select count(*)>20 or coalesce(sum(octet_length(ciphertext)),0)>28000000 from public.hr_employee_documents
        where org_id=p_org and employee_id=(item.subject->>'employeeId')::uuid and erased_at is null
          and (erase_after is null or erase_after>now() or legal_hold)
      ) then raise exception 'HR export exceeds 20 documents or 20 MiB; export documents individually' using errcode='22023'; end if;
      if p_command='erase' and item.erasure_result is not null then result:=item.erasure_result;
      else
        records:=private.crm_person_export(p_org,item.subject)||private.dsr_collect(p_org,item.subject,false);
        if p_command='erase' then
          result:=private.dsr_erase(p_org,item.subject,records);
          update public.dsr_requests set erasure_result=result where id=item.id;
        else result:=jsonb_build_object('requestId',item.id,'generatedAt',now(),'reviewRequired',true,'modules',records);
        end if;
      end if;
      if p_command in ('find','export') and item.subject ? 'employeeId' then
        perform public.record_data_access(p_org,case when p_command='export' then 'export' else 'detail' end,
          'employee',array[item.subject->>'employeeId'],array['employee_code','full_name','hire_date','position','department','probation_end','contract_end','documents'],'hr_rights',1);
      end if;
      event_detail:=case when p_command='erase' then result else jsonb_build_object('reviewRequired',true) end;
    end case;
  else raise exception 'Unknown DSR command' using errcode='22023';
  end if;
  if item.id is not null then insert into public.dsr_events(org_id,request_id,action,actor_id,detail) values(p_org,item.id,p_command,auth.uid(),event_detail); end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta) values(p_org,auth.uid(),'dsr_request',item.id,p_command,'Data subject request action',event_detail);
  return result;
exception when invalid_text_representation or invalid_datetime_format or datetime_field_overflow or numeric_value_out_of_range then
  raise exception 'Invalid DSR command value' using errcode='22023';
end $$;

revoke all on function private.dsr_command_core(uuid,text,jsonb) from public,anon,authenticated,service_role;

alter function private.dsr_collect(uuid,jsonb,boolean) rename to dsr_collect_without_hr;
create function private.dsr_collect(p_org uuid,p_subject jsonb,p_crm boolean) returns jsonb
language plpgsql stable set search_path='' as $$
declare result jsonb; employee uuid; documents jsonb;
begin
  result:=private.dsr_collect_without_hr(p_org,p_subject,p_crm);
  if p_subject ? 'employeeId' and not (p_subject ?| array['email','phone','userId']) then
    select jsonb_object_agg(key,'[]'::jsonb) into result from jsonb_object_keys(result) key;
  end if;
  if p_crm or not (p_subject ? 'employeeId') then return result; end if;
  if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
  employee:=(p_subject->>'employeeId')::uuid;
  select coalesce(jsonb_agg(jsonb_build_object('id',id,'employee_id',employee_id,'previous_id',previous_id,'erase_after',erase_after,'legal_hold',legal_hold) order by created_at,id),'[]') into documents
    from public.hr_employee_documents where org_id=p_org and employee_id=employee and erased_at is null
      and (erase_after is null or erase_after>now() or legal_hold);
  return result||jsonb_build_object('hr_employees',coalesce((
    select jsonb_agg(jsonb_build_object('id',e.id,'employee_code',e.employee_code,'full_name',e.full_name,'hire_date',e.hire_date,'termination_date',e.termination_date,
      'position',r.position,'department',r.department,'probation_end',r.probation_end,'contract_end',r.contract_end))
    from public.hr_ssf_employees e left join public.hr_employee_records r on r.org_id=e.org_id and r.employee_id=e.id where e.org_id=p_org and e.id=employee),'[]'),
    'hr_employee_documents',documents);
end $$;
revoke all on function private.dsr_collect(uuid,jsonb,boolean),private.dsr_collect_without_hr(uuid,jsonb,boolean) from public,anon,authenticated,service_role;

alter function private.dsr_erase(uuid,jsonb,jsonb) rename to dsr_erase_without_hr;
create function private.dsr_erase(p_org uuid,p_subject jsonb,p_records jsonb) returns jsonb
language plpgsql set search_path='' as $$
declare result jsonb; employee uuid; erased integer; held integer;
begin
  if p_subject ? 'employeeId' and not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
  if p_subject ? 'employeeId' and not (p_subject ?| array['email','phone','userId']) then
    result:=jsonb_build_object('modules','[]'::jsonb,'pendingFiles','[]'::jsonb);
  else result:=private.dsr_erase_without_hr(p_org,p_subject,p_records);
  end if;
  if not (p_subject ? 'employeeId') then return result; end if;
  employee:=(p_subject->>'employeeId')::uuid;
  perform 1 from public.hr_ssf_employees where org_id=p_org and id=employee for update;
  select count(*) into held from public.hr_employee_documents where org_id=p_org and employee_id=employee and legal_hold and erased_at is null;
  update public.hr_employee_documents set metadata=null,ciphertext=null,erased_at=now()
    where org_id=p_org and employee_id=employee and erased_at is null and not legal_hold;
  get diagnostics erased=row_count;
  if held=0 then
    delete from public.hr_employee_records where org_id=p_org and employee_id=employee;
    delete from private.hr_employee_reminder_deliveries where org_id=p_org and employee_id=employee;
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org,auth.uid(),'hr_employee',employee,'erased','Reviewed employee rights erasure');
  return jsonb_set(result,'{modules}',(result->'modules')||jsonb_build_array(
    jsonb_build_object('module','hr_employee_documents','action','erased','count',erased),
    jsonb_build_object('module','hr_employee_documents','action','kept','count',held,'reason','Legal hold prevents erasure.'),
    jsonb_build_object('module','hr_employees','action','kept','count',1,'reason','Shared employment identity and payroll or Social Security evidence require a separate retention review. Contract details are erased unless a document is held.')));
end $$;
revoke all on function private.dsr_erase(uuid,jsonb,jsonb),private.dsr_erase_without_hr(uuid,jsonb,jsonb) from public,anon,authenticated,service_role;
