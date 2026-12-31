-- #216 second slice: chart of accounts, vendors, products and opening balances through one
-- reviewed pipeline: transactional dry run, owner/admin approval, idempotent import and
-- source-versus-ERP reconciliation. Customer migration keeps its own command.
create table public.migration_batches (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  entity text not null check (entity in ('gl_account','vendor','product','opening_balance')),
  source text not null,
  digest text not null,
  profile jsonb not null,
  rows jsonb not null,
  state text not null default 'approved' check (state in ('approved','imported')),
  approved_by uuid not null references auth.users(id),
  approved_at timestamptz not null default now(),
  imported_at timestamptz,
  unique(org_id,id), unique(org_id,entity,source,digest)
);
create index migration_batches_approver on public.migration_batches(approved_by);
create table public.migration_records (
  org_id uuid not null,
  entity text not null,
  source text not null,
  source_key text not null,
  row_hash text not null,
  batch_id uuid not null,
  target_id text not null,
  primary key(org_id,entity,source,source_key),
  foreign key(org_id,batch_id) references public.migration_batches(org_id,id) on delete cascade
);
create index migration_records_batch on public.migration_records(org_id,batch_id);
-- target_id deliberately has no FK: a missing target must stay visible in reconciliation.
alter table public.migration_batches enable row level security;
alter table public.migration_batches force row level security;
alter table public.migration_records enable row level security;
alter table public.migration_records force row level security;
revoke all on public.migration_batches,public.migration_records from public,anon,authenticated,service_role;
grant select on public.migration_batches,public.migration_records to authenticated;
create policy staff_read on public.migration_batches for select to authenticated using(private.is_org_staff(org_id));
create policy staff_read on public.migration_records for select to authenticated using(private.is_org_staff(org_id));
insert into private.guardrail_table_rules(schema_name,table_name,access_kind,read_modules,write_modules,reason) values
 ('public','migration_batches','module',array['import'],array['import'],'Owner/admin approved legacy data migration'),
 ('public','migration_records','module',array['import'],array['import'],'Legacy source identity for idempotent import');
do $$
declare t text;
begin
  foreach t in array array['migration_batches','migration_records'] loop
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using(private.has_any_module(org_id,''{import}''::text[]))',t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check(private.has_any_module(org_id,''{import}''::text[]))',t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using(private.has_any_module(org_id,''{import}''::text[])) with check(private.has_any_module(org_id,''{import}''::text[]))',t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using(private.has_any_module(org_id,''{import}''::text[]))',t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using(private.has_module_action(org_id,''import'',''access''))',t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()',t);
  end loop;
end;
$$;

-- The ERP's current values in the same shape as an approved source row (minus its row number).
create function private.migration_actual(p_org_id uuid,p_entity text,p_target text,p_key text)
returns jsonb language sql stable set search_path='' as $$
  select case p_entity
    when 'gl_account' then (select jsonb_build_object('code',a.code,'name_th',a.name_th,'name_en',a.name_en,'kind',a.kind)
      from public.gl_accounts a where a.org_id=p_org_id and a.code=p_target)
    when 'vendor' then (select jsonb_build_object('source_key',p_key,'name',v.name,'tax_id',v.tax_id,'email',v.email,'phone',v.phone,'address',v.address,'payment_terms_days',v.payment_terms_days)
      from public.vendors v where v.org_id=p_org_id and v.id::text=p_target)
    when 'product' then (select jsonb_build_object('source_key',p_key,'sku',p.sku,'name',p.name,'unit',p.unit,'type',p.type,
        'list_price_satang',p.list_price_satang,'cost_satang',p.cost_satang,'tax_rate_bps',p.tax_rate_bps,'is_stockable',p.is_stockable)
      from public.products p where p.org_id=p_org_id and p.id::text=p_target)
    when 'opening_balance' then (select jsonb_build_object('account_code',p_key,'debit_satang',sum(l.debit_satang),'credit_satang',sum(l.credit_satang))
      from public.journal_lines l where l.org_id=p_org_id and l.entry_id::text=p_target and l.account_code=p_key having count(*)>0)
  end;
$$;

create function private.migration_hash(p_row jsonb) returns text language sql immutable set search_path='' as $$
  select encode(sha256(convert_to((p_row - 'row')::text,'UTF8')),'hex');
$$;

-- Sums of every *_satang amount, for source-versus-ERP totals.
create function private.migration_totals(p_rows jsonb) returns jsonb language sql immutable set search_path='' as $$
  select coalesce(jsonb_object_agg(t.key,t.total),'{}'::jsonb) from (
    select e.key,sum((e.value#>>'{}')::numeric) total
    from jsonb_array_elements(p_rows) r
    cross join lateral jsonb_each(case when jsonb_typeof(r.value)='object' then r.value else '{}'::jsonb end) e
    where e.key like '%\_satang' and jsonb_typeof(e.value)='number' group by e.key) t;
$$;

-- Inserts untracked rows through the destination tables and their constraints. Opening balances
-- post one balanced journal through post_draft_journal (2 to 20 lines, locked period only).
-- Any failure is raised as ZX217 with the source row number (0 = whole file) in DETAIL.
create function private.migration_apply(p_org_id uuid,p_entity text,p_source text,p_rows jsonb,p_batch uuid,p_as_of date)
returns int language plpgsql set search_path='' as $$
declare
  item jsonb; target text; at_row text := '0'; inserted int := 0; lines jsonb := '[]';
  key_field text := case p_entity when 'gl_account' then 'code' when 'opening_balance' then 'account_code' else 'source_key' end;
  failure text;
begin
  begin
    for item in select value from jsonb_array_elements(p_rows) loop
      at_row := coalesce(item->>'row','0');
      if exists(select 1 from public.migration_records r where r.org_id=p_org_id and r.entity=p_entity and r.source=p_source and r.source_key=item->>key_field)
        or (p_entity='gl_account' and exists(select 1 from public.gl_accounts a where a.org_id=p_org_id and a.code=item->>'code')) then
        continue;
      end if;
      target := null;
      if p_entity='gl_account' then
        insert into public.gl_accounts(org_id,code,name_th,name_en,kind)
          values(p_org_id,item->>'code',item->>'name_th',item->>'name_en',item->>'kind') returning code into target;
      elsif p_entity='vendor' then
        insert into public.vendors(org_id,name,tax_id,email,phone,address,payment_terms_days)
          select p_org_id,r.name,r.tax_id,r.email,r.phone,r.address,r.payment_terms_days
          from jsonb_populate_record(null::public.vendors,item) r returning id::text into target;
      elsif p_entity='product' then
        insert into public.products(org_id,sku,name,unit,type,list_price_satang,cost_satang,tax_rate_bps,is_stockable)
          select p_org_id,r.sku,r.name,r.unit,r.type,r.list_price_satang,r.cost_satang,r.tax_rate_bps,r.is_stockable
          from jsonb_populate_record(null::public.products,item) r returning id::text into target;
      else
        lines := lines || jsonb_build_object('accountCode',item->>'account_code','debitSatang',item->'debit_satang','creditSatang',item->'credit_satang','sourceKey',item->>'account_code');
      end if;
      if target is not null and p_batch is not null then
        insert into public.migration_records(org_id,entity,source,source_key,row_hash,batch_id,target_id)
          values(p_org_id,p_entity,p_source,item->>key_field,private.migration_hash(item),p_batch,target);
      end if;
      inserted := inserted+1;
    end loop;
    if jsonb_array_length(lines)>0 then
      at_row := '0';
      target := public.post_draft_journal(p_org_id,p_as_of,left('Opening balances · '||p_source,200),lines)::text;
      if p_batch is not null then
        insert into public.migration_records(org_id,entity,source,source_key,row_hash,batch_id,target_id)
          select p_org_id,p_entity,p_source,l->>'sourceKey',private.migration_hash(r),p_batch,target
          from jsonb_array_elements(lines) l join jsonb_array_elements(p_rows) r on r->>'account_code'=l->>'sourceKey';
      end if;
    end if;
  exception when others then
    get stacked diagnostics failure = message_text;
    raise exception using errcode='ZX217', message=failure, detail=at_row;
  end;
  return inserted;
end;
$$;

-- Untracked existing values are skipped only when identical; a changed source or destination is a conflict.
create function private.migration_conflict(p_org_id uuid,p_entity text,p_source text,p_row jsonb)
returns text language plpgsql stable set search_path='' as $$
declare
  key_field text := case p_entity when 'gl_account' then 'code' when 'opening_balance' then 'account_code' else 'source_key' end;
  tracked public.migration_records;
begin
  select * into tracked from public.migration_records where org_id=p_org_id and entity=p_entity and source=p_source and source_key=p_row->>key_field;
  if found then
    if tracked.row_hash<>private.migration_hash(p_row) then return 'Source key already imported with different values.'; end if;
    if private.migration_actual(p_org_id,p_entity,tracked.target_id,tracked.source_key) is distinct from p_row - 'row' then
      return 'Previously imported record changed or is missing; reconcile before retrying.';
    end if;
    return 'duplicate';
  end if;
  if p_entity='gl_account' and exists(select 1 from public.gl_accounts where org_id=p_org_id and code=p_row->>'code') then
    if private.migration_actual(p_org_id,p_entity,p_row->>'code',null) is distinct from p_row - 'row' then
      return 'Account code already exists with a different name or type.';
    end if;
    return 'duplicate';
  end if;
  return null;
end;
$$;
revoke all on function private.migration_actual(uuid,text,text,text),private.migration_hash(jsonb),private.migration_totals(jsonb),
  private.migration_apply(uuid,text,text,jsonb,uuid,date),private.migration_conflict(uuid,text,text,jsonb) from public,anon,authenticated,service_role;

create function public.data_migration(p_org_id uuid,p_entity text,p_command text,p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path='' as $$
declare
  batch public.migration_batches;
  item jsonb; input_rows jsonb; profile jsonb; actual jsonb;
  issues jsonb := '[]'; details jsonb := '[]';
  source_name text; fingerprint text; problem text; failed_row text; target text; as_of date;
  key_field text := case p_entity when 'gl_account' then 'code' when 'opening_balance' then 'account_code' else 'source_key' end;
  seen text[] := '{}'; duplicates int := 0; inserted int := 0; total_before int; ordinal int := 1;
begin
  if not private.is_org_staff(p_org_id) or not private.has_any_module(p_org_id,array['import']) then
    raise exception 'Owner/admin import access required' using errcode='42501';
  end if;
  if p_entity is null or p_entity not in ('gl_account','vendor','product','opening_balance')
    or p_command is null or p_command not in ('preview','approve','import','report','list')
    or p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>1000000 then
    raise exception 'Invalid migration command';
  end if;
  if p_command in ('approve','import') then
    perform private.require_module_action(p_org_id,'import',case p_command when 'approve' then 'approve' else 'create' end);
  end if;
  -- Same workspace lock as customer migration: one migration command at a time.
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text,216));
  if p_command='list' then
    return coalesce((select jsonb_agg(to_jsonb(b) - 'rows' order by b.approved_at desc,b.id) from
      (select * from public.migration_batches where org_id=p_org_id and entity=p_entity order by approved_at desc,id limit 50) b),'[]');
  end if;
  if p_command in ('preview','approve') then
    source_name := btrim(p_data->>'source'); input_rows := p_data->'rows'; profile := p_data->'profile';
    if source_name is null or length(source_name) not between 1 and 100 or source_name ~ '[[:cntrl:]]'
      or input_rows is null or jsonb_typeof(input_rows)<>'array'
      or profile is null or jsonb_typeof(profile)<>'object' or octet_length(profile::text)>16000 then
      raise exception 'Supply source, mapping profile and rows';
    end if;
    if jsonb_array_length(input_rows) not between 1 and 1000 then raise exception 'Supply 1 to 1000 rows'; end if;
    if p_entity='opening_balance' then
      begin as_of := (profile->'options'->>'as_of')::date; exception when others then as_of := null; end;
      if as_of is null or not isfinite(as_of) then raise exception 'Choose the opening balance date'; end if;
    end if;
    for item in select value from jsonb_array_elements(input_rows) loop
      ordinal := ordinal+1; problem := null;
      if jsonb_typeof(item)<>'object' or jsonb_typeof(item->'row') is distinct from 'number'
        or jsonb_typeof(item->key_field) is distinct from 'string' or length(item->>key_field) not between 1 and 100
        or item->>key_field ~ '[[:cntrl:]]' or item->>key_field<>btrim(item->>key_field) then
        problem := 'Source key is required, trimmed, at most 100 characters, without control characters.';
      elsif item->>key_field=any(seen) then problem := 'Source key is repeated in this file.';
      else
        seen := array_append(seen,item->>key_field);
        problem := private.migration_conflict(p_org_id,p_entity,source_name,item);
        if problem='duplicate' then duplicates := duplicates+1; problem := null; end if;
      end if;
      if problem is not null then
        issues := issues || jsonb_build_object('row',case when jsonb_typeof(item->'row')='number' then item->'row' else to_jsonb(ordinal) end,'message',problem);
      end if;
    end loop;
    if jsonb_array_length(issues)=0 then
      -- Exercise the real inserts, triggers and journal checks; the exception rolls all of it back.
      begin
        perform private.migration_apply(p_org_id,p_entity,source_name,input_rows,null,as_of);
        raise exception using errcode='ZX216',message='Rollback migration preview';
      exception when sqlstate 'ZX216' then null;
        when sqlstate 'ZX217' then
          get stacked diagnostics problem = message_text, failed_row = pg_exception_detail;
          issues := issues || jsonb_build_object('row',failed_row::int,'message',problem);
      end;
    end if;
    total_before := case p_entity
      when 'gl_account' then (select count(*) from public.gl_accounts where org_id=p_org_id)
      when 'vendor' then (select count(*) from public.vendors where org_id=p_org_id)
      when 'product' then (select count(*) from public.products where org_id=p_org_id)
      else (select count(*) from public.journal_entries where org_id=p_org_id) end;
    if p_command='preview' then
      return jsonb_build_object('rows',jsonb_array_length(input_rows),'duplicates',duplicates,'errors',issues,'before',total_before,
        'after',total_before+case when jsonb_array_length(issues)>0 then 0 when p_entity='opening_balance' then (jsonb_array_length(input_rows)>duplicates)::int
          else jsonb_array_length(input_rows)-duplicates end,
        'totals',private.migration_totals(input_rows));
    end if;
    if jsonb_array_length(issues)>0 then raise exception 'Migration validation failed: %',issues; end if;
    select encode(sha256(convert_to(jsonb_build_object('profile',profile,'rows',jsonb_agg(value - 'row' order by value->>key_field collate "C"))::text,'UTF8')),'hex')
      into fingerprint from jsonb_array_elements(input_rows);
    insert into public.migration_batches(org_id,entity,source,digest,profile,rows,approved_by)
      values(p_org_id,p_entity,source_name,fingerprint,profile,input_rows,auth.uid()) on conflict(org_id,entity,source,digest) do nothing
      returning * into batch;
    if found then
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(p_org_id,auth.uid(),'data_migration',batch.id,'migration_approved','Approved '||replace(p_entity,'_',' ')||' field mapping and rows');
    end if;
    select * into batch from public.migration_batches where org_id=p_org_id and entity=p_entity and source=source_name and digest=fingerprint;
    return jsonb_build_object('id',batch.id,'state',batch.state);
  end if;
  begin
    select * into batch from public.migration_batches where org_id=p_org_id and entity=p_entity and id=(p_data->>'id')::uuid for update;
  exception when invalid_text_representation then null;
  end;
  if batch.id is null then raise exception 'Migration batch not found'; end if;
  if p_command='import' then
    if batch.state='approved' then
      for item in select value from jsonb_array_elements(batch.rows) loop
        problem := private.migration_conflict(p_org_id,p_entity,batch.source,item);
        if problem is not null and problem<>'duplicate' then raise exception 'Row %: % Run a new dry run.',item->>'row',problem; end if;
      end loop;
      begin
        inserted := private.migration_apply(p_org_id,p_entity,batch.source,batch.rows,batch.id,(batch.profile->'options'->>'as_of')::date);
      exception when sqlstate 'ZX217' then
        get stacked diagnostics problem = message_text, failed_row = pg_exception_detail;
        raise exception '%', case when failed_row='0' then problem else 'Row '||failed_row||': '||problem end;
      end;
      update public.migration_batches set state='imported',imported_at=now() where id=batch.id;
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(p_org_id,auth.uid(),'data_migration',batch.id,'migration_imported','Imported approved '||replace(p_entity,'_',' ')||' batch');
    end if;
    return jsonb_build_object('id',batch.id,'state','imported','inserted',inserted);
  end if;
  -- report
  for item in select value from jsonb_array_elements(batch.rows) loop
    select private.migration_actual(p_org_id,p_entity,coalesce(r.target_id,case when p_entity='gl_account' then item->>'code' end),item->>key_field),r.target_id
      into actual,target
      from (select 1) one left join public.migration_records r
        on r.org_id=p_org_id and r.entity=p_entity and r.source=batch.source and r.source_key=item->>key_field;
    details := details || jsonb_build_object('row',item->'row','source_key',item->>key_field,'target_id',target,
      'expected',item - 'row','actual',actual,'matches',actual is not distinct from item - 'row');
  end loop;
  return jsonb_build_object('state',batch.state,'rows',details,
    'counts',jsonb_build_object('source',jsonb_array_length(batch.rows),
      'imported',(select count(*) from jsonb_array_elements(details) d where jsonb_typeof(d.value->'actual')='object')),
    'totals',jsonb_build_object('source',private.migration_totals(batch.rows),
      'imported',private.migration_totals((select coalesce(jsonb_agg(d.value->'actual'),'[]') from jsonb_array_elements(details) d))),
    'differences',(select count(*) from jsonb_array_elements(details) d where d.value->>'matches'='false'));
end;
$$;
revoke all on function public.data_migration(uuid,text,text,jsonb) from public,anon,service_role;
grant execute on function public.data_migration(uuid,text,text,jsonb) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.table_name,c.column_name,case when c.column_name='rows' then 'sensitive' when c.column_name in ('source_key','source','profile','approved_by') then 'personal' else 'internal' end,'unverified',true
from information_schema.columns c where c.table_schema='public' and c.table_name in ('migration_batches','migration_records');
