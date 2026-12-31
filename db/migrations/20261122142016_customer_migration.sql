create table public.customer_migration_batches (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  source text not null,
  digest text not null,
  profile jsonb not null,
  rows jsonb not null,
  state text not null default 'approved' check (state in ('approved','imported','reverted')),
  approved_by uuid not null references auth.users(id),
  approved_at timestamptz not null default now(),
  imported_at timestamptz,
  reverted_at timestamptz,
  reverted_by uuid references auth.users(id),
  unique(org_id,id), unique(org_id,source,digest)
);
create index customer_migration_approver on public.customer_migration_batches(approved_by);
create index customer_migration_reverter on public.customer_migration_batches(reverted_by);
create table public.customer_migration_records (
  org_id uuid not null,
  source text not null,
  source_key text not null,
  row_hash text not null,
  batch_id uuid not null,
  client_id uuid not null,
  snapshot jsonb not null,
  primary key(org_id,source,source_key),
  foreign key(org_id,batch_id) references public.customer_migration_batches(org_id,id) on delete cascade
);
create index customer_migration_record_batch on public.customer_migration_records(org_id,batch_id);
create index customer_migration_record_client on public.customer_migration_records(client_id);
-- client_id deliberately has no FK: missing targets must remain visible in reconciliation.
alter table public.customer_migration_batches enable row level security;
alter table public.customer_migration_batches force row level security;
alter table public.customer_migration_records enable row level security;
alter table public.customer_migration_records force row level security;
revoke all on public.customer_migration_batches,public.customer_migration_records from public,anon,authenticated,service_role;
grant select on public.customer_migration_batches,public.customer_migration_records to authenticated;
create policy staff_read on public.customer_migration_batches for select to authenticated using(private.is_org_staff(org_id));
create policy staff_read on public.customer_migration_records for select to authenticated using(private.is_org_staff(org_id));
create policy guardrail_session on public.customer_migration_batches as restrictive for all to authenticated
  using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
create policy guardrail_session on public.customer_migration_records as restrictive for all to authenticated
  using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.customer_migration_batches as restrictive for select to authenticated using(private.has_any_module(org_id,'{import}'::text[]));
create policy guardrail_module_read on public.customer_migration_records as restrictive for select to authenticated using(private.has_any_module(org_id,'{import}'::text[]));
insert into private.guardrail_table_rules(schema_name,table_name,access_kind,read_modules,write_modules,reason) values
 ('public','customer_migration_batches','module',array['import'],array['import'],'Owner/admin approved customer migration'),
 ('public','customer_migration_records','module',array['import'],array['import'],'Source identity and rollback evidence');

do $$
declare t text;
begin
  foreach t in array array['customer_migration_batches','customer_migration_records'] loop
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check(private.has_any_module(org_id,''{import}''::text[]))',t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using(private.has_any_module(org_id,''{import}''::text[])) with check(private.has_any_module(org_id,''{import}''::text[]))',t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using(private.has_any_module(org_id,''{import}''::text[]))',t);
  end loop;
end;
$$;

create function public.customer_migration(p_org_id uuid,p_command text,p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path='' as $$
declare
  batch public.customer_migration_batches;
  tracked public.customer_migration_records;
  customer public.clients;
  item jsonb; input_rows jsonb; profile jsonb;
  issues jsonb := '[]'; details jsonb := '[]';
  source_name text; fingerprint text; row_digest text; problem text;
  seen text[] := '{}'; duplicates int := 0; inserted int := 0; total_before int; row_number int;
  fk record; predicate text; dependent boolean;
begin
  if not private.is_org_staff(p_org_id) or not private.has_any_module(p_org_id,array['import']) then
    raise exception 'Owner/admin import access required' using errcode='42501';
  end if;
  if p_command is null or p_command not in ('preview','approve','import','report','rollback','list')
    or p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>1000000 then
    raise exception 'Invalid migration command';
  end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text,216));
  if p_command='list' then
    return coalesce((select jsonb_agg(to_jsonb(b) - 'rows' order by b.approved_at desc,b.id) from
      (select * from public.customer_migration_batches where org_id=p_org_id order by approved_at desc,id limit 50) b),'[]');
  end if;
  if p_command in ('preview','approve') then
    source_name := btrim(p_data->>'source'); input_rows := p_data->'rows'; profile := p_data->'profile';
    if source_name is null or length(source_name) not between 1 and 100 or source_name ~ '[[:cntrl:]]'
      or input_rows is null or jsonb_typeof(input_rows)<>'array'
      or profile is null or jsonb_typeof(profile)<>'object' or octet_length(profile::text)>16000 then
      raise exception 'Supply source, mapping profile and customer rows';
    end if;
    if jsonb_array_length(input_rows) not between 1 and 1000 then raise exception 'Supply 1 to 1000 customer rows'; end if;
    select count(*) into total_before from public.clients where org_id=p_org_id;
    row_number := 1;
    for item in select value from jsonb_array_elements(input_rows) loop
      row_number := row_number+1; problem := null;
      if jsonb_typeof(item)<>'object' or jsonb_typeof(item->'source_key') is distinct from 'string'
        or length(btrim(item->>'source_key')) not between 1 and 100 or item->>'source_key' ~ '[[:cntrl:]]' then
        problem := 'Source key is required, at most 100 characters, without control characters.';
      elsif jsonb_typeof(item->'name') is distinct from 'string' or length(btrim(item->>'name')) not between 1 and 200 then
        problem := 'Customer name is required and must be 200 characters or fewer.';
      elsif (item->'tax_id' is distinct from 'null'::jsonb and (jsonb_typeof(item->'tax_id') is distinct from 'string' or item->>'tax_id' !~ '^[0-9]{13}$')) then
        problem := 'Tax ID must be null or 13 digits.';
      elsif (item->'billing_address' is distinct from 'null'::jsonb and (jsonb_typeof(item->'billing_address') is distinct from 'string' or length(item->>'billing_address')>1000)) then
        problem := 'Billing address must be null or at most 1000 characters.';
      elsif item->>'source_key' <> btrim(item->>'source_key') or item->>'name' <> btrim(item->>'name') then
        problem := 'Trim source keys and customer names before preview.';
      elsif item->>'source_key'=any(seen) then problem := 'Source key is repeated in this file.';
      end if;
      if problem is not null then
        issues := issues || jsonb_build_object('row',row_number,'message',problem);
        continue;
      end if;
      seen := array_append(seen,item->>'source_key');
      row_digest := encode(sha256(convert_to((item - 'row')::text,'UTF8')),'hex');
      select * into tracked from public.customer_migration_records where org_id=p_org_id and source=source_name and source_key=item->>'source_key';
      if found and problem is null then
        if tracked.row_hash<>row_digest then problem := 'Source key already imported with different values.';
        elsif not exists(select 1 from public.clients c where c.org_id=p_org_id and c.id=tracked.client_id and to_jsonb(c)=tracked.snapshot) then
          problem := 'Previously imported customer changed or is missing; reconcile before retrying.';
        else duplicates := duplicates+1; end if;
      end if;
      if problem is not null then issues := issues || jsonb_build_object('row',row_number,'message',problem); end if;
    end loop;
    if jsonb_array_length(issues)=0 then
      -- Exercise the real inserts and triggers; the exception rolls the whole preview back.
      begin
        row_number := 1;
        for item in select value from jsonb_array_elements(input_rows) loop
          row_number := row_number+1;
          if exists(select 1 from public.customer_migration_records where org_id=p_org_id and source=source_name and source_key=item->>'source_key') then continue; end if;
          insert into public.clients(org_id,owner,name,tax_id,billing_address,source)
            values(p_org_id,auth.uid(),item->>'name',item->>'tax_id',item->>'billing_address','migration');
        end loop;
        raise exception using errcode='ZX216',message='Rollback migration preview';
      exception when sqlstate 'ZX216' then null;
        when others then issues := issues || jsonb_build_object('row',row_number,'message',sqlerrm);
      end;
    end if;
    if p_command='preview' then
      return jsonb_build_object('rows',jsonb_array_length(input_rows),'duplicates',duplicates,'errors',issues,
        'before',total_before,'after',total_before+case when jsonb_array_length(issues)=0 then jsonb_array_length(input_rows)-duplicates else 0 end);
    end if;
    if jsonb_array_length(issues)>0 then raise exception 'Migration validation failed: %',issues; end if;
    select encode(sha256(convert_to(jsonb_build_object('profile',profile,'rows',jsonb_agg(value - 'row' order by value->>'source_key' collate "C"))::text,'UTF8')),'hex')
      into fingerprint from jsonb_array_elements(input_rows);
    insert into public.customer_migration_batches(org_id,source,digest,profile,rows,approved_by)
      values(p_org_id,source_name,fingerprint,profile,input_rows,auth.uid()) on conflict(org_id,source,digest) do nothing
      returning * into batch;
    if found then
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(p_org_id,auth.uid(),'customer_migration',batch.id,'migration_approved','Approved customer field mapping and rows');
    end if;
    select * into batch from public.customer_migration_batches where org_id=p_org_id and source=source_name and digest=fingerprint;
    return jsonb_build_object('id',batch.id,'state',batch.state);
  end if;
  select * into batch from public.customer_migration_batches where org_id=p_org_id and id=(p_data->>'id')::uuid for update;
  if not found then raise exception 'Migration batch not found'; end if;
  if p_command='import' then
    if batch.state='reverted' then raise exception 'Reverted batches cannot be imported; approve a new source version'; end if;
    if batch.state='approved' then
      for item in select value from jsonb_array_elements(batch.rows) loop
        row_digest := encode(sha256(convert_to((item - 'row')::text,'UTF8')),'hex');
        select * into tracked from public.customer_migration_records where org_id=p_org_id and source=batch.source and source_key=item->>'source_key';
        if found then
          if tracked.row_hash<>row_digest or not exists(select 1 from public.clients c where c.org_id=p_org_id and c.id=tracked.client_id and to_jsonb(c)=tracked.snapshot) then
            raise exception 'Source key conflict or changed customer; run a new preview';
          end if;
          continue;
        end if;
        insert into public.clients(org_id,owner,name,tax_id,billing_address,source)
          values(p_org_id,auth.uid(),item->>'name',item->>'tax_id',item->>'billing_address','migration') returning * into customer;
        insert into public.customer_migration_records(org_id,source,source_key,row_hash,batch_id,client_id,snapshot)
          values(p_org_id,batch.source,item->>'source_key',row_digest,batch.id,customer.id,to_jsonb(customer));
        inserted := inserted+1;
      end loop;
      update public.customer_migration_batches set state='imported',imported_at=now() where id=batch.id;
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(p_org_id,auth.uid(),'customer_migration',batch.id,'migration_imported','Imported approved customer batch');
    end if;
    return jsonb_build_object('id',batch.id,'state','imported','inserted',inserted);
  elsif p_command='report' then
    for item in select value from jsonb_array_elements(batch.rows) loop
      select * into tracked from public.customer_migration_records where org_id=p_org_id and source=batch.source and source_key=item->>'source_key';
      select * into customer from public.clients where org_id=p_org_id and id=tracked.client_id;
      details := details || jsonb_build_object('row',item->'row','source_key',item->>'source_key','client_id',customer.id,
        'expected',item - 'row' - 'source_key','actual',case when customer.id is null then null else jsonb_build_object('name',customer.name,'tax_id',customer.tax_id,'billing_address',customer.billing_address) end,
        'matches',customer.id is not null and tracked.row_hash=encode(sha256(convert_to((item - 'row')::text,'UTF8')),'hex')
          and customer.name=item->>'name' and customer.tax_id is not distinct from item->>'tax_id' and customer.billing_address is not distinct from item->>'billing_address');
    end loop;
    return jsonb_build_object('state',batch.state,'rows',details,'differences',(select count(*) from jsonb_array_elements(details) where value->>'matches'='false'));
  elsif p_command='rollback' then
    if batch.state='reverted' then return jsonb_build_object('state','reverted','removed',0); end if;
    if batch.state<>'imported' then raise exception 'Import the batch before rollback'; end if;
    -- Polymorphic links have no customer FK; table locks close their insert race.
    lock table public.record_notes,public.record_attachments,public.knowledge_note_links,storage.objects in share row exclusive mode;
    for tracked in select * from public.customer_migration_records where org_id=p_org_id and batch_id=batch.id order by client_id loop
      select * into customer from public.clients where org_id=p_org_id and id=tracked.client_id for update;
      if not found or to_jsonb(customer)<>tracked.snapshot then raise exception 'Rollback refused: imported customer changed or is missing'; end if;
      if exists(select 1 from public.customer_migration_batches b, jsonb_array_elements(b.rows) r where b.org_id=p_org_id and b.id<>batch.id and b.source=batch.source and b.state='imported' and r->>'source_key'=tracked.source_key) then
        raise exception 'Rollback refused: another imported batch uses this customer';
      end if;
      if exists(select 1 from public.record_notes where org_id=p_org_id and record_type='client' and record_id=customer.id)
        or exists(select 1 from public.record_attachments where org_id=p_org_id and record_type='client' and record_id=customer.id)
        or exists(select 1 from public.knowledge_note_links where org_id=p_org_id and target_kind='customer' and (target_id=customer.id or target_ref=customer.id::text))
        or exists(select 1 from storage.objects where bucket_id='record-attachments' and name like p_org_id::text||'/client/'||customer.id::text||'/%') then
        raise exception 'Rollback refused: imported customer has dependent records';
      end if;
      -- Inspect every FK, including cascade/set-null relations added by future modules.
      for fk in select conrelid,conkey,confkey from pg_catalog.pg_constraint where contype='f' and confrelid='public.clients'::regclass loop
        select string_agg(format('d.%I = c.%I',a.attname,b.attname),' and ' order by k.n) into predicate
          from unnest(fk.conkey,fk.confkey) with ordinality k(src,dst,n)
          join pg_catalog.pg_attribute a on a.attrelid=fk.conrelid and a.attnum=k.src
          join pg_catalog.pg_attribute b on b.attrelid='public.clients'::regclass and b.attnum=k.dst;
        execute format('select exists(select 1 from %s d join public.clients c on %s where c.id=$1)',fk.conrelid::regclass,predicate) into dependent using customer.id;
        if dependent then raise exception 'Rollback refused: imported customer has dependent records'; end if;
      end loop;
    end loop;
    with removed as (delete from public.customer_migration_records where org_id=p_org_id and batch_id=batch.id returning client_id)
      delete from public.clients where org_id=p_org_id and id in(select client_id from removed);
    get diagnostics inserted = row_count;
    update public.customer_migration_batches set state='reverted',reverted_at=now(),reverted_by=auth.uid() where id=batch.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org_id,auth.uid(),'customer_migration',batch.id,'migration_reverted','Reverted unchanged unused customer batch');
    return jsonb_build_object('state','reverted','removed',inserted);
  end if;
  raise exception 'Invalid migration command';
end;
$$;
revoke all on function public.customer_migration(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.customer_migration(uuid,text,jsonb) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.table_name,c.column_name,case when c.column_name in ('rows','snapshot') then 'sensitive' when c.column_name in ('source_key','source','profile','approved_by','reverted_by') then 'personal' else 'internal' end,'unverified',true
from information_schema.columns c where c.table_schema='public' and c.table_name in ('customer_migration_batches','customer_migration_records');
