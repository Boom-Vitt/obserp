-- Data subject requests call the CRM personal-data actions from #245 instead of
-- keeping a second implementation (#254).
-- Export: the matched contacts go through the shared person export. The table
-- matches stay as the search result that the review and erasure steps use.
create or replace function private.crm_person_export(p_org uuid,p_subject jsonb) returns jsonb
language sql stable set search_path='' as $$
  select m.modules||jsonb_build_object('crm_person',private.personal_data_export(p_org,null,
    array(select (value->>'id')::uuid from jsonb_array_elements(m.modules->'contacts'))))
  from (select private.dsr_collect(p_org,p_subject,true) as modules) m;
$$;

-- Erasure: each matched contact goes through the audited erase action. The rest
-- of this function only removes text that names the person in shared company
-- records and in conversations that are not linked to a contact, which the
-- contact action does not reach.
create or replace function private.crm_person_erase(p_org uuid,p_subject jsonb,p_records jsonb) returns jsonb
language plpgsql set search_path='' as $$
declare result jsonb:='[]'; changed integer:=0; item uuid; erased jsonb; kept boolean:=false;
begin
  for item in select (value->>'id')::uuid from jsonb_array_elements(p_records->'contacts') order by 1 loop
    begin
      erased:=public.erase_person(p_org,'contact',item);
      changed:=changed+(erased->>'records')::integer;
      kept:=kept or (erased->'keptAccountingRecords')::boolean;
    exception when no_data_found then null; -- deleted by someone else since the search
    end;
  end loop;
  -- The telesale guard reads this flag; the contact action leaves it unchanged.
  update public.contacts set do_not_call=true
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'contacts'));
  result:=result||jsonb_build_array(jsonb_build_object('module','contacts','action','anonymised',
    'count',jsonb_array_length(p_records->'contacts'),'records',changed,'keptAccountingRecords',kept));
  update public.deals set notes=private.dsr_redact(notes,p_subject),title=private.dsr_redact(title,p_subject)
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'deals'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','deals','action','anonymised','count',changed));
  update public.activities set body=private.dsr_redact(body,p_subject) where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'activities'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','activities','action','anonymised','count',changed));
  delete from public.lead_submissions where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'lead_submissions'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','lead_submissions','action','erased','count',changed));
  update public.inbox_messages set body=private.dsr_redact(body,p_subject)
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_messages'));
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','inbox_messages','action','anonymised','count',changed));
  update public.inbox_notes set body=private.dsr_redact(body,p_subject)
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_notes'));
  update public.inbox_threads set title=private.dsr_redact(title,p_subject),tags='{}'
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_threads'));
  update public.inbox_identities set display_name='Erased subject',email=null,phone=null
    where org_id=p_org and id in(select (value->>'id')::uuid from jsonb_array_elements(p_records->'inbox_identities'))
      and private.dsr_identifier_matches(email,phone,display_name,p_subject);
  get diagnostics changed=row_count;
  result:=result||jsonb_build_array(jsonb_build_object('module','inbox_identities','action','anonymised','count',changed));
  result:=result||jsonb_build_array(jsonb_build_object('module','clients','action','kept','count',jsonb_array_length(p_records->'clients'),'reason','Shared customer and financial records require review; linked contacts were anonymised.'));
  return result;
end $$;
