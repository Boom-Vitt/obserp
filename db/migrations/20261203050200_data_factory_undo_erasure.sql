-- Two Data Factory edge cases from #796. Connectors stay generic and insights deterministic (owner
-- decisions); nothing here runs a model.
--
-- 1. Undo of a run whose batch is approved but not imported. The batch used to stay approved, so a
--    later data_migration import brought the undone rows into the ERP. Undo now marks that batch
--    reverted as well; data_migration already refuses to import a reverted batch.
-- 2. Erasing a customer or contact did not reach imported chat exports. erase_person now reads the
--    person's identifiers before the CRM rows are anonymised: the customer name, its contacts' names,
--    e-mail addresses and phones, and those of their inbox identities. Every chat row whose raw or
--    cleaned text contains one of them (ignoring case, three characters or more; phones also by
--    their digits) keeps only its row number and source key, and is marked erased. The match is
--    deliberately broad: a message that mentions the person goes too. The kept key stops the same
--    export from importing the erased message again.

-- Whether a stored chat row names one of the identifiers, in its raw message or its cleaned values.
create function private.data_factory_row_mentions(p_row jsonb,p_texts text[],p_digits text[]) returns boolean
language sql immutable set search_path='' as $$
  select exists(
    select 1 from jsonb_path_query(jsonb_build_array(p_row->'raw',p_row->'cleaned'),'strict $.**') v
    where jsonb_typeof(v)='string' and (
      exists(select 1 from unnest(p_texts) t where strpos(lower(v#>>'{}'),t)>0)
      or exists(select 1 from unnest(p_digits) d where strpos(regexp_replace(v#>>'{}','[^0-9]','','g'),d)>0)));
$$;

-- Erases the chat rows that name a person, in every chat run of the workspace, undone or not.
-- Returns the number of rows erased.
create function private.erase_data_factory_chat(p_org uuid,p_identifiers text[]) returns integer
language plpgsql set search_path='' as $$
declare texts text[]; digits text[]; run record; erased integer; total integer:=0;
begin
  select coalesce(array_agg(distinct lower(btrim(v))) filter (where char_length(btrim(v))>=3),'{}'),
      coalesce(array_agg(distinct regexp_replace(v,'[^0-9]','','g')) filter (where char_length(regexp_replace(v,'[^0-9]','','g'))>=9),'{}')
    into texts,digits
    from unnest(p_identifiers) v where v is not null and lower(btrim(v))<>'erased person';
  if cardinality(texts)=0 and cardinality(digits)=0 then return 0; end if;
  for run in select r.id,r.rows from public.data_factory_runs r where r.org_id=p_org and r.dataset='chat_message' order by r.id for update loop
    select count(*) into erased from jsonb_array_elements(run.rows) e where e->>'erased' is null and private.data_factory_row_mentions(e,texts,digits);
    continue when erased=0;
    update public.data_factory_runs set
        rows=(select jsonb_agg(case when e->>'erased' is null and private.data_factory_row_mentions(e,texts,digits)
            then jsonb_build_object('row',e->'row','key',e->'key','raw',null,'cleaned',null,'modeled',null,
              'issues',jsonb_build_array('Erased at a person''s request.'),'erased',true)
            else e end order by n)
          from jsonb_array_elements(run.rows) with ordinality x(e,n)),
        counts=counts||jsonb_build_object('erased',coalesce((counts->>'erased')::int,0)+erased)
      where org_id=p_org and id=run.id;
    total:=total+erased;
  end loop;
  return total;
end $$;

-- What identifies a customer (with its contacts) or a contact, read before anonymisation.
create function private.person_identifiers(p_org uuid,p_kind text,p_id uuid) returns text[]
language sql stable set search_path='' as $$
  with people as (
    select t.id from public.contacts t where t.org_id=p_org and ((p_kind='client' and t.client_id=p_id) or (p_kind='contact' and t.id=p_id))
  )
  select coalesce(array_agg(v),'{}') from (
    select c.name v from public.clients c where p_kind='client' and c.org_id=p_org and c.id=p_id
    union all select x from public.contacts t join people p on p.id=t.id cross join lateral unnest(array[t.name,t.email,t.phone]) x where t.org_id=p_org
    union all select x from public.inbox_identities i join public.inbox_threads h on h.org_id=i.org_id and h.id=i.thread_id join people p on p.id=h.contact_id
      cross join lateral unnest(array[i.display_name,i.email,i.phone]) x where i.org_id=p_org
  ) found where v is not null;
$$;
revoke all on function private.data_factory_row_mentions(jsonb,text[],text[]),private.erase_data_factory_chat(uuid,text[]),
  private.person_identifiers(uuid,text,uuid) from public,anon,authenticated,service_role;

-- As in 20261202098200_clinical_retention_erasure.sql, plus imported chat exports. A registry
-- patient's profile is encrypted, so the database has no name to look for in chat exports.
create or replace function public.erase_person(p_org uuid, p_kind text, p_id uuid) returns jsonb
language plpgsql security definer set search_path='' as $$
declare result jsonb; parent uuid; identifiers text[];
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data erasure denied' using errcode='42501'; end if;
  perform 1 from public.organizations where id=p_org for update;
  if p_id is null or p_kind is null or p_kind not in ('client','contact','patient') then
    raise exception 'Invalid erasure request' using errcode='22023';
  end if;
  if p_kind='client' then
    identifiers:=private.person_identifiers(p_org,'client',p_id);
    result:=private.anonymise_client(p_org,p_id);
    result:=jsonb_set(result,'{records}',to_jsonb((result->>'records')::integer+private.erase_migration_evidence(p_org,p_id)
      +private.erase_client_clinical_records(p_org,p_id)+private.erase_data_factory_chat(p_org,identifiers)));
  elsif p_kind='patient' then
    perform 1 from public.clinic_patients where org_id=p_org and id=p_id for update;
    if not found then raise exception 'Record unavailable' using errcode='P0002'; end if;
    result:=jsonb_build_object('records',private.erase_clinic_patient(p_org,p_id),
      'keptAccountingRecords',exists(select 1 from public.clinic_course_packages where org_id=p_org and patient_id=p_id));
  else
    select client_id into parent from public.contacts where org_id=p_org and id=p_id for update;
    if not found then raise exception 'Record unavailable' using errcode='P0002'; end if;
    identifiers:=private.person_identifiers(p_org,'contact',p_id);
    result:=jsonb_build_object('records',private.anonymise_contact(p_org,p_id),
      'keptAccountingRecords',private.client_has_accounting_records(p_org,parent));
    result:=jsonb_set(result,'{records}',to_jsonb((result->>'records')::integer+private.erase_data_factory_chat(p_org,identifiers)));
  end if;
  perform private.personal_data_audit(p_org,'erased',p_id,result||jsonb_build_object('kind',p_kind));
  return result;
end;
$$;

-- public.data_factory, rebuilt from its latest body (20261203020000_data_factory_lineage.sql) with
-- two changes: undo closes an approved batch, and erased chat rows are never imported again.
do $$
declare original text := pg_get_functiondef('public.data_factory(uuid,text,jsonb)'::regprocedure); corrected text;
begin
  corrected := replace(original,$old$      -- An imported batch is rolled back with its own checks and cutover lock; an approved batch has
      -- written nothing to the ERP and stays as it is.
      undo_result := undo_result || jsonb_build_object('batch',case when batch.state='imported'
        then public.data_migration(p_org_id,run.dataset,'rollback',jsonb_build_object('id',batch.id))
        else jsonb_build_object('id',batch.id,'state',batch.state,'removed',0) end);$old$,
$new$      -- An imported batch is rolled back with its own checks and cutover lock. An approved batch has
      -- written nothing to the ERP; it is reverted with its run, so it can no longer be imported (#796).
      if batch.state='approved' then
        update public.migration_batches set state='reverted',reverted_at=now(),reverted_by=auth.uid() where org_id=p_org_id and id=batch.id;
        insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
          values(p_org_id,auth.uid(),'data_migration',batch.id,'migration_reverted','Reverted approved '||replace(run.dataset,'_',' ')||' batch with its Data Factory run');
        undo_result := undo_result || jsonb_build_object('batch',jsonb_build_object('id',batch.id,'state','reverted','removed',0));
      else
        undo_result := undo_result || jsonb_build_object('batch',case when batch.state='imported'
          then public.data_migration(p_org_id,run.dataset,'rollback',jsonb_build_object('id',batch.id))
          else jsonb_build_object('id',batch.id,'state',batch.state,'removed',0) end);
      end if;$new$);
  if corrected=original then raise exception 'Expected the Data Factory undo of an approved batch'; end if;
  original := corrected;
  corrected := replace(original,$old$    prior as (
      select distinct on (e->>'key') e->>'key' k,r.id run_id,(e->>'row')::int row_no
      from public.data_factory_runs r cross join lateral jsonb_array_elements(r.rows) e
      where r.org_id=p_org_id and r.dataset=dataset_name and r.state<>'reverted' and jsonb_typeof(e->'cleaned')='object'
      order by e->>'key',r.created_at,(e->>'row')::int),
    marked as (
      select i.n,i.item,case when jsonb_typeof(i.item->'cleaned') is distinct from 'object' then null
          when p.k is not null then format('Already imported in run %s, row %s.',p.run_id,p.row_no)$old$,
$new$    prior as (
      -- An erased row keeps its key in any run, undone or not, so the same export cannot bring it back.
      select distinct on (e->>'key') e->>'key' k,r.id run_id,(e->>'row')::int row_no,e->>'erased'='true' erased
      from public.data_factory_runs r cross join lateral jsonb_array_elements(r.rows) e
      where r.org_id=p_org_id and r.dataset=dataset_name and ((r.state<>'reverted' and jsonb_typeof(e->'cleaned')='object') or e->>'erased'='true')
      order by e->>'key',r.created_at,(e->>'row')::int),
    marked as (
      select i.n,i.item,coalesce(p.erased,false) erased_key,case when jsonb_typeof(i.item->'cleaned') is distinct from 'object' then null
          when p.erased then format('Erased at a person''s request in run %s, row %s; not imported again.',p.run_id,p.row_no)
          when p.k is not null then format('Already imported in run %s, row %s.',p.run_id,p.row_no)$new$);
  if corrected=original then raise exception 'Expected the Data Factory duplicate check'; end if;
  original := corrected;
  -- A row whose key was erased keeps no raw message in the new run either.
  corrected := replace(original,$old$    select jsonb_agg(jsonb_build_object('row',(item->>'row')::int,'key',item->'key','raw',item->'raw',
        'cleaned',case when duplicate is null and jsonb_typeof(item->'cleaned')='object' then item->'cleaned' end,
        'issues',coalesce(item->'issues','[]'::jsonb)||case when duplicate is null then '[]'::jsonb else jsonb_build_array(duplicate) end,
        'modeled',case when duplicate is null then private.data_factory_model(dataset_name,item->'cleaned') end) order by n),$old$,
$new$    select jsonb_agg(case when erased_key then jsonb_build_object('row',(item->>'row')::int,'key',item->'key','raw',null,'cleaned',null,'modeled',null,
          'issues',jsonb_build_array(duplicate),'erased',true)
        else jsonb_build_object('row',(item->>'row')::int,'key',item->'key','raw',item->'raw',
        'cleaned',case when duplicate is null and jsonb_typeof(item->'cleaned')='object' then item->'cleaned' end,
        'issues',coalesce(item->'issues','[]'::jsonb)||case when duplicate is null then '[]'::jsonb else jsonb_build_array(duplicate) end,
        'modeled',case when duplicate is null then private.data_factory_model(dataset_name,item->'cleaned') end) end order by n),$new$);
  if corrected=original then raise exception 'Expected the Data Factory row layers'; end if;
  execute corrected;
end;
$$;
