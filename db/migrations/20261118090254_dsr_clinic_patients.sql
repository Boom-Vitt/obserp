-- Links verified data subject requests to encrypted patient registry records (#254).
-- The database never decrypts patient values: exports list the linked record IDs and the
-- application reads each one through the existing audited clinic command.
alter table public.dsr_requests add column clinic_patients jsonb not null default '[]'
  check(jsonb_typeof(clinic_patients)='array' and jsonb_array_length(clinic_patients)<=20);
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  values('dsr_requests','clinic_patients','personal','unverified',true);

alter function public.dsr_command(uuid,text,jsonb) rename to dsr_command_core;
alter function public.dsr_command_core(uuid,text,jsonb) set schema private;
revoke all on function private.dsr_command_core(uuid,text,jsonb) from public,anon,authenticated,service_role;

create function public.dsr_command(p_org uuid,p_command text,p_data jsonb default '{}') returns jsonb
language plpgsql security definer set search_path='' as $$
declare item public.dsr_requests; patient_id uuid; links jsonb; result jsonb; detail jsonb;
begin
  if p_command not in ('link_patient','unlink_patient') then
    result:=private.dsr_command_core(p_org,p_command,p_data);
    if p_command not in ('find','export','erase') then return result; end if;
    select * into item from public.dsr_requests where org_id=p_org and id=(p_data->>'id')::uuid;
    if p_command<>'erase' then return jsonb_set(result,'{modules,clinic_patients}',item.clinic_patients); end if;
    if jsonb_array_length(item.clinic_patients)=0
      or exists(select 1 from jsonb_array_elements(result->'modules') where value->>'module'='clinic_patients') then return result; end if;
    detail:=jsonb_build_object('module','clinic_patients','action','kept','count',jsonb_array_length(item.clinic_patients),
      'reason','Patient registry records stay under the reviewed clinic retention policy; erasing a health record needs clinical and legal review. Withdrawing clinic care consent blocks access.');
    result:=jsonb_set(result,'{modules}',(result->'modules')||jsonb_build_array(detail));
    update public.dsr_requests set erasure_result=result where id=item.id;
    p_command:='clinic_retained';
  else
    if not private.is_org_staff(p_org) then raise exception 'DSR access denied' using errcode='42501'; end if;
    if p_data is null or jsonb_typeof(p_data)<>'object' or exists(select 1 from jsonb_object_keys(p_data) k where k not in ('id','hn'))
      or coalesce(p_data->>'hn','') !~ '^[1-9][0-9]{0,14}$' then raise exception 'Invalid DSR command' using errcode='22023'; end if;
    select * into item from public.dsr_requests where org_id=p_org and id=(p_data->>'id')::uuid for update;
    if item.id is null then raise exception 'DSR request unavailable' using errcode='P0002'; end if;
    if item.status='closed' then raise exception 'DSR request is closed' using errcode='22023'; end if;
    if item.verification_status<>'verified' then raise exception 'Verified identity is required' using errcode='42501'; end if;
    if item.erasure_result is not null then raise exception 'Erasure report is already recorded' using errcode='22023'; end if;
    select coalesce(jsonb_agg(value) filter(where value->>'hn'<>p_data->>'hn'),'[]'),
      (max(value->>'id') filter(where value->>'hn'=p_data->>'hn'))::uuid
      into links,patient_id from jsonb_array_elements(item.clinic_patients);
    if p_command='link_patient' then
      select id into patient_id from public.clinic_patients where org_id=p_org and hn=(p_data->>'hn')::bigint;
      if patient_id is null then raise exception 'Patient unavailable' using errcode='P0002'; end if;
      if jsonb_array_length(links)>=20 then raise exception 'Too many linked patients' using errcode='22023'; end if;
      links:=links||jsonb_build_array(jsonb_build_object('id',patient_id,'hn',p_data->>'hn'));
    elsif patient_id is null then raise exception 'Patient is not linked' using errcode='P0002';
    end if;
    update public.dsr_requests set clinic_patients=links where id=item.id returning * into item;
    result:=to_jsonb(item); detail:=jsonb_build_object('patientId',patient_id);
  end if;
  insert into public.dsr_events(org_id,request_id,action,actor_id,detail) values(p_org,item.id,p_command,auth.uid(),detail);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta) values(p_org,auth.uid(),'dsr_request',item.id,p_command,'Data subject request action',detail);
  return result;
exception when invalid_text_representation or numeric_value_out_of_range then
  raise exception 'Invalid DSR command value' using errcode='22023';
end $$;
revoke all on function public.dsr_command(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.dsr_command(uuid,text,jsonb) to authenticated;
