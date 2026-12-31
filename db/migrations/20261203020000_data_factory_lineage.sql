-- #750 Data Factory on the #216 import pipeline. No model runs here: OCR rows come from pages a
-- person already reviewed in the OCR queue, chat exports are parsed by fixed rules.
--
-- One run per imported file, with three layers per source row:
--   raw      the verbatim cells, message or OCR page as read;
--   cleaned  typed, validated values, or nothing when the row was rejected or already imported;
--   modeled  the cleaned row in the shape every dataset shares (on, amount_satang, segment, ref),
--            computed here from the dataset's field roles.
-- Spreadsheet runs are recorded with the #216 batch approval in one transaction: the batch rows
-- stay the cleaned layer and migration_records stay the link to ERP records; the run adds the file
-- and its verbatim cells. Undo rolls an imported batch back through data_migration. Every record,
-- undo and export is an audit_log entry; the run keeps what its undo did.
-- PII tags come from public.privacy_classification: each dataset field names the ERP column it
-- lands in or matches, and a field without a classification counts as personal.

create table public.data_factory_runs (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  dataset text not null check (dataset in ('gl_account','vendor','product','opening_balance','open_ar','open_ap','stock_on_hand','ocr_document','chat_message')),
  parser text not null check (parser in ('csv','xlsx','ocr_review','chat_json','chat_text')),
  file_name text not null check (length(file_name) between 1 and 255 and file_name !~ '[[:cntrl:]]'),
  file_sha256 text not null check (file_sha256 ~ '^[0-9a-f]{64}$'),
  file_bytes bigint not null check (file_bytes between 0 and 1073741824),
  batch_id uuid,
  -- [{row, key, raw, cleaned, issues, modeled}] in source order. Spreadsheet rows carry no cleaned
  -- values: those are the batch row with the same number.
  rows jsonb not null check (jsonb_typeof(rows)='array'),
  counts jsonb not null check (jsonb_typeof(counts)='object'),
  state text not null check (state in ('approved','imported','reverted')),
  undo jsonb,
  created_by uuid not null references auth.users(id),
  created_at timestamptz not null default now(),
  reverted_by uuid references auth.users(id),
  reverted_at timestamptz,
  evidence_erased_at timestamptz,
  unique(org_id,batch_id),
  foreign key(org_id,batch_id) references public.migration_batches(org_id,id) on delete cascade,
  check ((parser in ('csv','xlsx'))=(batch_id is not null)),
  check ((parser in ('csv','xlsx'))=(dataset not in ('ocr_document','chat_message'))),
  check ((parser='ocr_review')=(dataset='ocr_document')),
  check (state<>'approved' or batch_id is not null),
  check ((state='reverted')=(reverted_at is not null) and (reverted_at is null)=(reverted_by is null))
);
create index data_factory_runs_recent on public.data_factory_runs(org_id,created_at desc);
create index data_factory_runs_creator on public.data_factory_runs(created_by);
create index data_factory_runs_reverter on public.data_factory_runs(reverted_by);

alter table public.data_factory_runs enable row level security;
alter table public.data_factory_runs force row level security;
revoke all on public.data_factory_runs from public,anon,authenticated,service_role;
grant select on public.data_factory_runs to authenticated;
-- Raw rows hold whole source records, so direct reads stay with owners and admins. Members with the
-- import module read the dataset through public.data_factory, which drops PII fields for them.
create policy staff_read on public.data_factory_runs for select to authenticated using(private.is_org_staff(org_id));
insert into private.guardrail_table_rules(schema_name,table_name,access_kind,read_modules,write_modules,reason) values
 ('public','data_factory_runs','module',array['import'],array['import'],'Data Factory lineage store: imported files, raw/cleaned/modeled rows and their undo');
create policy guardrail_session on public.data_factory_runs as restrictive for all to authenticated
  using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()));
create policy workspace_sso_session on public.data_factory_runs as restrictive for all to authenticated
  using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id));
create policy guardrail_module_read on public.data_factory_runs as restrictive for select to authenticated using(private.has_any_module(org_id,'{import}'::text[]));
create policy guardrail_module_insert on public.data_factory_runs as restrictive for insert to authenticated with check(private.has_any_module(org_id,'{import}'::text[]));
create policy guardrail_module_update on public.data_factory_runs as restrictive for update to authenticated
  using(private.has_any_module(org_id,'{import}'::text[])) with check(private.has_any_module(org_id,'{import}'::text[]));
create policy guardrail_module_delete on public.data_factory_runs as restrictive for delete to authenticated using(private.has_any_module(org_id,'{import}'::text[]));
create policy module_view on public.data_factory_runs as restrictive for select to authenticated using(private.has_module_action(org_id,'import','access'));
create trigger guard_module_action before insert or update or delete on public.data_factory_runs for each row execute function private.guard_module_action();

-- Run states map to actions as for migration batches: recording a spreadsheet run approves its batch,
-- other runs import (create), undo reverts (delete). Rebuilt from the latest body.
do $$
declare original text := pg_get_functiondef('private.guard_module_action()'::regprocedure); corrected text;
begin
  corrected := replace(original,E'''migration_batches'') and tg_op<>''DELETE'' then',
    E'''migration_batches'',''data_factory_runs'') and tg_op<>''DELETE'' then');
  if corrected=original then raise exception 'Expected the migration batch action mapping'; end if;
  execute corrected;
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.table_name,c.column_name,case when c.column_name='rows' then 'sensitive'
  when c.column_name in ('file_name','created_by','reverted_by') then 'personal' else 'internal' end,'unverified',true
from information_schema.columns c where c.table_schema='public' and c.table_name='data_factory_runs';

-- Each dataset field, its kind, the ERP column it lands in or matches (its PII source) and its role
-- in the modeled layer: on (date), amount (plus), less (minus), segment or ref.
create function private.data_factory_fields(p_dataset text)
returns table(field text,kind text,source text,model text) language sql immutable set search_path='' as $$
  select f.field,f.kind,f.source,f.model from (values
    ('gl_account','code','text','gl_accounts.code','ref'),
    ('gl_account','name_th','text','gl_accounts.name_th',null),
    ('gl_account','name_en','text','gl_accounts.name_en',null),
    ('gl_account','kind','text','gl_accounts.kind','segment'),
    ('vendor','source_key','text','migration_records.source_key','ref'),
    ('vendor','name','text','vendors.name',null),
    ('vendor','tax_id','text','vendors.tax_id',null),
    ('vendor','email','text','vendors.email',null),
    ('vendor','phone','text','vendors.phone',null),
    ('vendor','address','text','vendors.address',null),
    ('vendor','payment_terms_days','integer','vendors.payment_terms_days','segment'),
    ('product','source_key','text','migration_records.source_key','ref'),
    ('product','sku','text','products.sku',null),
    ('product','name','text','products.name',null),
    ('product','unit','text','products.unit',null),
    ('product','type','text','products.type','segment'),
    ('product','list_price_satang','satang','products.list_price_satang','amount'),
    ('product','cost_satang','satang','products.cost_satang',null),
    ('product','tax_rate_bps','integer','products.tax_rate_bps',null),
    ('product','wht_rate_bps','integer','products.wht_rate_bps',null),
    ('product','is_stockable','boolean','products.is_stockable',null),
    ('opening_balance','account_code','text','journal_lines.account_code','segment'),
    ('opening_balance','debit_satang','satang','journal_lines.debit_satang','amount'),
    ('opening_balance','credit_satang','satang','journal_lines.credit_satang','less'),
    ('open_ar','source_key','text','migration_open_items.document_ref','ref'),
    ('open_ar','party_key','text','migration_open_items.client_id','segment'),
    ('open_ar','document_date','date','migration_open_items.document_date','on'),
    ('open_ar','due_date','date','migration_open_items.due_date',null),
    ('open_ar','open_satang','satang','migration_open_items.open_satang','amount'),
    ('open_ar','account_code','text','migration_open_items.account_code',null),
    ('open_ap','source_key','text','migration_open_items.document_ref','ref'),
    ('open_ap','party_key','text','migration_open_items.vendor_id','segment'),
    ('open_ap','document_date','date','migration_open_items.document_date','on'),
    ('open_ap','due_date','date','migration_open_items.due_date',null),
    ('open_ap','open_satang','satang','migration_open_items.open_satang','amount'),
    ('open_ap','account_code','text','migration_open_items.account_code',null),
    ('stock_on_hand','source_key','text','migration_records.source_key','ref'),
    ('stock_on_hand','product_key','text','products.sku',null),
    ('stock_on_hand','warehouse_code','text','warehouses.code','segment'),
    ('stock_on_hand','quantity','number','stock_balances.quantity',null),
    ('stock_on_hand','unit_cost_satang','satang','stock_balances.average_cost',null),
    ('stock_on_hand','value_satang','satang','stock_balances.average_cost','amount'),
    ('ocr_document','document_date','date','ocr_documents.confirmed_fields','on'),
    ('ocr_document','vendor','text','vendors.name','segment'),
    ('ocr_document','document_number','text','ocr_documents.confirmed_fields','ref'),
    ('ocr_document','description','text','ocr_documents.confirmed_fields',null),
    ('ocr_document','subtotal_satang','satang','ocr_documents.confirmed_fields',null),
    ('ocr_document','vat_satang','satang','ocr_documents.confirmed_fields',null),
    ('ocr_document','total_satang','satang','ocr_documents.confirmed_fields','amount'),
    ('chat_message','sent_at','timestamp','chat_messages.created_at','on'),
    ('chat_message','author','text','chat_messages.author_id','segment'),
    ('chat_message','text','text','chat_messages.body',null)
  ) f(dataset,field,kind,source,model) where f.dataset=p_dataset;
$$;

-- The dataset's fields with their live classification; pii is personal, sensitive or health.
create function private.data_factory_tags(p_dataset text) returns jsonb language sql stable set search_path='' as $$
  select coalesce(jsonb_agg(jsonb_build_object('field',f.field,'kind',f.kind,'source',f.source,'model',f.model,
      'classification',coalesce(c.classification,'personal'),
      'pii',coalesce(c.classification,'personal') in ('personal','sensitive','health')) order by f.n),'[]'::jsonb)
  from private.data_factory_fields(p_dataset) with ordinality f(field,kind,source,model,n)
  left join public.privacy_classification c on c.table_name=split_part(f.source,'.',1) and c.column_name=split_part(f.source,'.',2);
$$;

-- The modeled layer of one cleaned row. A timestamp's date is its date in Asia/Bangkok.
create function private.data_factory_model(p_dataset text,p_cleaned jsonb) returns jsonb language sql stable set search_path='' as $$
  select case when jsonb_typeof(p_cleaned) is distinct from 'object' then null else jsonb_strip_nulls(jsonb_build_object(
    'on',(select case when f.kind='timestamp' then ((p_cleaned->>f.field)::timestamptz at time zone 'Asia/Bangkok')::date::text else p_cleaned->>f.field end
      from private.data_factory_fields(p_dataset) f where f.model='on'),
    'amount_satang',(select sum(case f.model when 'amount' then 1 else -1 end*(p_cleaned->>f.field)::bigint)
      from private.data_factory_fields(p_dataset) f where f.model in ('amount','less') and jsonb_typeof(p_cleaned->f.field)='number'),
    'segment',(select p_cleaned->>f.field from private.data_factory_fields(p_dataset) f where f.model='segment'),
    'ref',(select p_cleaned->>f.field from private.data_factory_fields(p_dataset) f where f.model='ref'))) end;
$$;

-- A cleaned row of a file-only dataset: its fields only, each null or of its kind.
create function private.data_factory_valid(p_dataset text,p_cleaned jsonb) returns boolean language plpgsql stable set search_path='' as $$
declare k text; v jsonb; field_kind text;
begin
  if jsonb_typeof(p_cleaned) is distinct from 'object' or octet_length(p_cleaned::text)>40000 then return false; end if;
  for k,v in select * from jsonb_each(p_cleaned) loop
    field_kind := (select f.kind from private.data_factory_fields(p_dataset) f where f.field=k);
    if field_kind is null then return false; end if;
    continue when jsonb_typeof(v)='null';
    if field_kind='text' then
      if jsonb_typeof(v)<>'string' or length(v#>>'{}') not between 1 and 10000 then return false; end if;
    elsif field_kind='satang' then
      if jsonb_typeof(v)<>'number' or (v#>>'{}')!~'^-?[0-9]{1,15}$' then return false; end if;
    elsif field_kind='date' then
      if jsonb_typeof(v)<>'string' or (v#>>'{}')!~'^[0-9]{4}-[0-9]{2}-[0-9]{2}$' or not isfinite((v#>>'{}')::date) then return false; end if;
    elsif field_kind='timestamp' then
      if jsonb_typeof(v)<>'string' or (v#>>'{}')!~'^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}(:[0-9]{2}(\.[0-9]{1,6})?)?(Z|[+-][0-9]{2}:[0-9]{2})$'
        or not isfinite((v#>>'{}')::timestamptz) then return false; end if;
    else return false;
    end if;
  end loop;
  return true;
exception when others then return false;
end;
$$;

-- Dataset rows for profiling, insights and export: runs that are not reverted, spreadsheet runs once
-- their batch is imported. Without p_pii, PII fields and the modeled values taken from them are dropped.
create function private.data_factory_rows(p_org_id uuid,p_runs uuid[],p_pii boolean,p_limit int) returns jsonb
language sql stable set search_path='' as $$
  with active as (
    select r.id,r.dataset,r.rows,b.rows batch_rows,r.batch_id,r.created_at from public.data_factory_runs r
    left join public.migration_batches b on b.org_id=r.org_id and b.id=r.batch_id
    where r.org_id=p_org_id and r.state<>'reverted' and (r.batch_id is null or b.state='imported') and (p_runs is null or r.id=any(p_runs))),
  dropped as (
    select d.dataset,
      coalesce(array_agg(t->>'field') filter (where (t->>'pii')::boolean),'{}') fields,
      coalesce(array_agg(distinct case when t->>'model' in ('amount','less') then 'amount_satang' else t->>'model' end)
        filter (where (t->>'pii')::boolean and t->>'model' is not null),'{}') modeled
    from (select distinct dataset from active) d cross join lateral jsonb_array_elements(private.data_factory_tags(d.dataset)) t
    where not p_pii group by d.dataset),
  batch_rows as (
    select a.id run_id,(x->>'row')::int row_no,x-'row' cleaned from active a cross join lateral jsonb_array_elements(a.batch_rows) x where a.batch_id is not null),
  elements as (
    select a.id run_id,a.created_at,a.dataset,(e->>'row')::int row_no,coalesce(br.cleaned,case when jsonb_typeof(e->'cleaned')='object' then e->'cleaned' end) cleaned,e->'modeled' modeled
    from active a cross join lateral jsonb_array_elements(a.rows) e
    left join batch_rows br on br.run_id=a.id and br.row_no=(e->>'row')::int),
  chosen as (
    select el.*,coalesce(d.fields,'{}') drop_fields,coalesce(d.modeled,'{}') drop_modeled
    from elements el left join dropped d on d.dataset=el.dataset
    where el.cleaned is not null and jsonb_typeof(el.modeled)='object'
    order by el.created_at,el.run_id,el.row_no limit p_limit+1)
  select jsonb_build_object('truncated',count(*)>p_limit,'rows',coalesce(jsonb_agg(jsonb_build_object('run',c.run_id,'row',c.row_no,'dataset',c.dataset,
      'data',c.cleaned-c.drop_fields,'modeled',c.modeled-c.drop_modeled) order by c.n) filter (where c.n<=p_limit),'[]'::jsonb))
  from (select chosen.*,row_number() over (order by created_at,run_id,row_no) n from chosen) c;
$$;

revoke all on function private.data_factory_fields(text),private.data_factory_tags(text),private.data_factory_model(text,jsonb),
  private.data_factory_valid(text,jsonb),private.data_factory_rows(uuid,uuid[],boolean,int) from public,anon,authenticated,service_role;

-- Commands:
--   list     run metadata (import module members);
--   keys     source keys already imported into a dataset, for picking new source records (owner/admin);
--   dataset  rows for profiling and insights; include_pii only for owners and admins;
--   export   the same rows, written to the audit log with the run ids, row count and PII choice;
--   lineage  one run's rows in every layer, their ERP records and the undo log (owner/admin);
--   record   store a run; a spreadsheet run also approves its #216 batch (owner/admin);
--   undo     revert a run, rolling back its imported batch (owner/admin).
create function public.data_factory(p_org_id uuid,p_command text,p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path='' as $$
declare
  run public.data_factory_runs; batch public.migration_batches;
  input_rows jsonb; elements jsonb; result jsonb; undo_result jsonb; approved jsonb; run_ids uuid[];
  dataset_name text; parser_name text; file_name text; file_sha text; file_size bigint; bad text;
  staff boolean; include_pii boolean := false; raw_count int; cleaned_count int; rejected_count int; duplicate_count int; matched int;
  skip int := 0; take int := 200;
begin
  if p_org_id is null or not private.has_module_action(p_org_id,'import','access') then
    raise exception 'Data Factory import access required' using errcode='42501';
  end if;
  if p_command is null or p_command not in ('list','keys','dataset','export','lineage','record','undo')
    or p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>8000000 then
    raise exception 'Invalid Data Factory command';
  end if;
  staff := private.is_org_staff(p_org_id);
  if p_command in ('keys','lineage','record','undo') and not staff then
    raise exception 'Owner/admin access required for Data Factory lineage' using errcode='42501';
  end if;

  if p_command='list' then
    return coalesce((select jsonb_agg(jsonb_build_object('id',r.id,'dataset',r.dataset,'parser',r.parser,
        'file_name',case when staff then r.file_name end,'file_sha256',r.file_sha256,'file_bytes',r.file_bytes,'batch_id',r.batch_id,
        'counts',r.counts,'created_at',r.created_at,'reverted_at',r.reverted_at,'evidence_erased_at',r.evidence_erased_at,
        'status',case when r.state='reverted' then 'reverted' when r.batch_id is not null then b.state else r.state end) order by r.created_at desc,r.id)
      from (select * from public.data_factory_runs where org_id=p_org_id order by created_at desc,id limit 100) r
      left join public.migration_batches b on b.org_id=r.org_id and b.id=r.batch_id),'[]'::jsonb);
  end if;

  if p_command='keys' then
    return coalesce((select jsonb_agg(distinct e->>'key') from public.data_factory_runs r cross join lateral jsonb_array_elements(r.rows) e
      where r.org_id=p_org_id and r.dataset=p_data->>'dataset' and r.state<>'reverted' and jsonb_typeof(e->'cleaned')='object'),'[]'::jsonb);
  end if;

  if p_command in ('dataset','export') then
    begin
      include_pii := coalesce((p_data->>'include_pii')::boolean,false);
      if jsonb_typeof(p_data->'runs')='array' then run_ids := array(select jsonb_array_elements_text(p_data->'runs')::uuid); end if;
    exception when others then raise exception 'Invalid Data Factory command';
    end;
    if include_pii and not staff then raise exception 'Your role cannot include personal data' using errcode='42501'; end if;
    result := private.data_factory_rows(p_org_id,run_ids,include_pii,20000);
    result := result || jsonb_build_object('generated_at',now(),'include_pii',include_pii,
      'runs',coalesce((select jsonb_agg(jsonb_build_object('id',r.id,'dataset',r.dataset,'parser',r.parser,
          'file_name',case when include_pii then r.file_name end,'file_sha256',r.file_sha256,'file_bytes',r.file_bytes,
          'batch_id',r.batch_id,'counts',r.counts,'created_at',r.created_at) order by r.created_at,r.id)
        from public.data_factory_runs r left join public.migration_batches b on b.org_id=r.org_id and b.id=r.batch_id
        where r.org_id=p_org_id and r.state<>'reverted' and (r.batch_id is null or b.state='imported') and (run_ids is null or r.id=any(run_ids))),'[]'::jsonb),
      'fields',coalesce((select jsonb_object_agg(d.dataset,(select jsonb_agg(t||jsonb_build_object('included',include_pii or not (t->>'pii')::boolean))
          from jsonb_array_elements(private.data_factory_tags(d.dataset)) t))
        from (select distinct r.dataset from public.data_factory_runs r where r.org_id=p_org_id and r.state<>'reverted') d),'{}'::jsonb));
    if p_command='export' then
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
        values(p_org_id,auth.uid(),'data_factory_export',null,'data_factory_exported','Exported a Data Factory dataset',
          jsonb_build_object('runs',(select coalesce(jsonb_agg(x->'id'),'[]'::jsonb) from jsonb_array_elements(result->'runs') x),
            'rows',jsonb_array_length(result->'rows'),'include_pii',include_pii));
    end if;
    return result;
  end if;

  if p_command='lineage' then
    begin
      select * into run from public.data_factory_runs where org_id=p_org_id and id=(p_data->>'id')::uuid;
      skip := greatest(coalesce((p_data->>'offset')::int,0),0);
      take := least(greatest(coalesce((p_data->>'limit')::int,200),1),500);
    exception when others then raise exception 'Invalid Data Factory command';
    end;
    if run.id is null then raise exception 'Data Factory run not found'; end if;
    -- A cited source row opens the page that holds it.
    if jsonb_typeof(p_data->'row')='number' then
      skip := coalesce((select (e.n-1)/take*take from jsonb_array_elements(run.rows) with ordinality e(value,n)
        where e.value->>'row'=p_data->>'row' limit 1),0);
    end if;
    select * into batch from public.migration_batches where org_id=p_org_id and id=run.batch_id;
    return jsonb_build_object('offset',skip,
      'run',jsonb_build_object('id',run.id,'dataset',run.dataset,'parser',run.parser,'file_name',run.file_name,'file_sha256',run.file_sha256,
        'file_bytes',run.file_bytes,'batch_id',run.batch_id,'batch_source',batch.source,'counts',run.counts,'created_at',run.created_at,
        'created_by',run.created_by,'reverted_at',run.reverted_at,'reverted_by',run.reverted_by,'undo',run.undo,'evidence_erased_at',run.evidence_erased_at,
        'status',case when run.state='reverted' then 'reverted' when run.batch_id is not null then batch.state else run.state end),
      'fields',private.data_factory_tags(run.dataset),
      'total',jsonb_array_length(run.rows),
      'rows',coalesce((select jsonb_agg(e.value || jsonb_build_object('cleaned',coalesce(b.cleaned,e.value->'cleaned'),
          'target',(select jsonb_build_object('entity',m.entity,'id',m.target_id) from public.migration_records m
            where m.org_id=p_org_id and m.batch_id=run.batch_id and m.source_key=e.value->>'key')) order by e.n)
        from jsonb_array_elements(run.rows) with ordinality e(value,n)
        left join (select (x->>'row')::int row_no,x-'row' cleaned from jsonb_array_elements(batch.rows) x) b on b.row_no=(e.value->>'row')::int
        where e.n>skip and e.n<=skip+take),'[]'::jsonb),
      'undo_log',coalesce((select jsonb_agg(jsonb_build_object('at',a.created_at,'action',a.action,'summary',a.summary,'actor',a.actor_id,'meta',a.meta) order by a.created_at,a.id)
        from public.audit_log a where a.org_id=p_org_id and ((a.entity='data_factory_run' and a.entity_id=run.id) or (a.entity='data_migration' and a.entity_id=run.batch_id))),'[]'::jsonb));
  end if;

  -- One command at a time per workspace, shared with the #216 migration commands.
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text,216));

  if p_command='undo' then
    perform private.require_module_action(p_org_id,'import','delete');
    begin
      select * into run from public.data_factory_runs where org_id=p_org_id and id=(p_data->>'id')::uuid for update;
    exception when invalid_text_representation then null;
    end;
    if run.id is null then raise exception 'Data Factory run not found'; end if;
    if run.state='reverted' then return jsonb_build_object('id',run.id,'state','reverted','undo',run.undo); end if;
    undo_result := jsonb_build_object('excluded_rows',(run.counts->>'cleaned')::int);
    if run.batch_id is not null then
      select * into batch from public.migration_batches where org_id=p_org_id and id=run.batch_id for update;
      -- An imported batch is rolled back with its own checks and cutover lock; an approved batch has
      -- written nothing to the ERP and stays as it is.
      undo_result := undo_result || jsonb_build_object('batch',case when batch.state='imported'
        then public.data_migration(p_org_id,run.dataset,'rollback',jsonb_build_object('id',batch.id))
        else jsonb_build_object('id',batch.id,'state',batch.state,'removed',0) end);
    end if;
    update public.data_factory_runs set state='reverted',reverted_at=now(),reverted_by=auth.uid(),undo=undo_result where id=run.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(p_org_id,auth.uid(),'data_factory_run',run.id,'data_factory_reverted','Reverted a Data Factory run',undo_result);
    return jsonb_build_object('id',run.id,'state','reverted','undo',undo_result);
  end if;

  -- record
  dataset_name := p_data->>'dataset'; parser_name := p_data->>'parser'; input_rows := p_data->'rows';
  file_name := btrim(p_data->'file'->>'name'); file_sha := p_data->'file'->>'sha256';
  begin file_size := (p_data->'file'->>'bytes')::bigint; exception when others then file_size := null; end;
  if dataset_name is null or parser_name is null or parser_name not in ('csv','xlsx','ocr_review','chat_json','chat_text')
    or dataset_name not in ('gl_account','vendor','product','opening_balance','open_ar','open_ap','stock_on_hand','ocr_document','chat_message')
    or (parser_name in ('csv','xlsx'))<>(dataset_name not in ('ocr_document','chat_message'))
    or (parser_name='ocr_review')<>(dataset_name='ocr_document')
    or file_name is null or length(file_name) not between 1 and 255 or file_name ~ '[[:cntrl:]]'
    or file_sha is null or file_sha !~ '^[0-9a-f]{64}$' or file_size is null or file_size not between 0 and 1073741824
    or jsonb_typeof(input_rows) is distinct from 'array' or jsonb_array_length(input_rows) not between 1 and 5000 then
    raise exception 'Supply the dataset, parser, file and 1 to 5000 rows';
  end if;
  select e->>'row' into bad from jsonb_array_elements(input_rows) e
    where jsonb_typeof(e) is distinct from 'object' or jsonb_typeof(e->'row') is distinct from 'number' or (e->>'row')!~'^[0-9]{1,6}$'
      or e->'raw' is null or octet_length(e::text)>100000 limit 1;
  if found then raise exception 'Row %: each row needs its source row number and raw values',coalesce(bad,'?'); end if;
  if (select count(distinct (e->>'row')::int) from jsonb_array_elements(input_rows) e)<>jsonb_array_length(input_rows) then
    raise exception 'Source row numbers repeat';
  end if;

  if parser_name in ('csv','xlsx') then
    -- Approve the reviewed batch and record the file it came from, together.
    if jsonb_typeof(p_data->'approve') is distinct from 'object' then raise exception 'Supply the reviewed batch to approve'; end if;
    approved := public.data_migration(p_org_id,dataset_name,'approve',p_data->'approve');
    select * into batch from public.migration_batches where org_id=p_org_id and id=(approved->>'id')::uuid;
    select * into run from public.data_factory_runs where org_id=p_org_id and batch_id=batch.id;
    if found then return jsonb_build_object('id',run.id,'batch',batch.id,'state',batch.state,'existing',true); end if;
    select jsonb_agg(jsonb_build_object('row',b.row_no,'key',b.item->>private.migration_key(dataset_name),'raw',i.item->'raw',
        'issues','[]'::jsonb,'modeled',private.data_factory_model(dataset_name,b.item-'row')) order by b.row_no),count(i.item)
      into elements,matched
      from (select (x->>'row')::int row_no,x item from jsonb_array_elements(batch.rows) x) b
      left join (select (x->>'row')::int row_no,x item from jsonb_array_elements(input_rows) x) i using(row_no);
    if matched is distinct from jsonb_array_length(input_rows) or matched<>jsonb_array_length(batch.rows) then
      raise exception 'The file rows do not match the approved batch rows';
    end if;
    raw_count := matched; cleaned_count := matched; rejected_count := 0; duplicate_count := 0;
    insert into public.data_factory_runs(org_id,dataset,parser,file_name,file_sha256,file_bytes,batch_id,rows,counts,state,created_by)
      values(p_org_id,dataset_name,parser_name,file_name,file_sha,file_size,batch.id,elements,
        jsonb_build_object('raw',raw_count,'cleaned',cleaned_count,'rejected',0,'duplicates',0),'approved',auth.uid()) returning * into run;
  else
    perform private.require_module_action(p_org_id,'import','create');
    select e->>'row' into bad from jsonb_array_elements(input_rows) e
      where jsonb_typeof(coalesce(e->'issues','[]'::jsonb))<>'array' or jsonb_array_length(coalesce(e->'issues','[]'::jsonb))>20
        or exists(select 1 from jsonb_array_elements(coalesce(e->'issues','[]'::jsonb)) i where jsonb_typeof(i)<>'string' or length(i#>>'{}') not between 1 and 500)
        or (jsonb_typeof(e->'cleaned')='object' and (not private.data_factory_valid(dataset_name,e->'cleaned')
          or jsonb_typeof(e->'key') is distinct from 'string' or length(e->>'key') not between 1 and 200))
        or (jsonb_typeof(e->'cleaned') is distinct from 'object' and jsonb_array_length(coalesce(e->'issues','[]'::jsonb))=0)
      limit 1;
    if found then raise exception 'Row %: cleaned values do not match the % dataset',bad,dataset_name; end if;
    -- A source key already in an earlier run of the dataset, or earlier in this file, is not imported again.
    with input as (select x item,n from jsonb_array_elements(input_rows) with ordinality y(x,n)),
    prior as (
      select distinct on (e->>'key') e->>'key' k,r.id run_id,(e->>'row')::int row_no
      from public.data_factory_runs r cross join lateral jsonb_array_elements(r.rows) e
      where r.org_id=p_org_id and r.dataset=dataset_name and r.state<>'reverted' and jsonb_typeof(e->'cleaned')='object'
      order by e->>'key',r.created_at,(e->>'row')::int),
    marked as (
      select i.n,i.item,case when jsonb_typeof(i.item->'cleaned') is distinct from 'object' then null
          when p.k is not null then format('Already imported in run %s, row %s.',p.run_id,p.row_no)
          when row_number() over (partition by case when jsonb_typeof(i.item->'cleaned')='object' then i.item->>'key' end order by i.n)>1
            then 'Repeated earlier in this file.' end duplicate
      from input i left join prior p on p.k=i.item->>'key' and jsonb_typeof(i.item->'cleaned')='object')
    select jsonb_agg(jsonb_build_object('row',(item->>'row')::int,'key',item->'key','raw',item->'raw',
        'cleaned',case when duplicate is null and jsonb_typeof(item->'cleaned')='object' then item->'cleaned' end,
        'issues',coalesce(item->'issues','[]'::jsonb)||case when duplicate is null then '[]'::jsonb else jsonb_build_array(duplicate) end,
        'modeled',case when duplicate is null then private.data_factory_model(dataset_name,item->'cleaned') end) order by n),
      count(*),
      count(*) filter (where duplicate is null and jsonb_typeof(item->'cleaned')='object'),
      count(*) filter (where jsonb_typeof(item->'cleaned') is distinct from 'object'),
      count(*) filter (where duplicate is not null)
      into elements,raw_count,cleaned_count,rejected_count,duplicate_count from marked;
    insert into public.data_factory_runs(org_id,dataset,parser,file_name,file_sha256,file_bytes,rows,counts,state,created_by)
      values(p_org_id,dataset_name,parser_name,file_name,file_sha,file_size,elements,
        jsonb_build_object('raw',raw_count,'cleaned',cleaned_count,'rejected',rejected_count,'duplicates',duplicate_count),'imported',auth.uid())
      returning * into run;
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'data_factory_run',run.id,'data_factory_recorded','Recorded a Data Factory run',
      jsonb_build_object('dataset',run.dataset,'parser',run.parser,'file_sha256',run.file_sha256,'batch',run.batch_id)||run.counts);
  return jsonb_build_object('id',run.id,'batch',run.batch_id,'state',run.state,'counts',run.counts);
end;
$$;
revoke all on function public.data_factory(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.data_factory(uuid,text,jsonb) to authenticated;

-- As in 20261202095100_migration_evidence_retention.sql, plus Data Factory runs under the same
-- period: a run's rows are erased once due, counted from its undo or creation; a run of an imported
-- batch keeps them until the cutover is signed, as the batch does. Run metadata stays as lineage.
create or replace function private.apply_migration_retention(p_org uuid,p_dry_run boolean,p_limit integer) returns integer
language plpgsql set search_path='' as $$
declare cutoff timestamptz := private.personal_data_cutoff(p_org,'migration_evidence'); locked boolean; data_ids uuid[]; customer_ids uuid[]; factory_ids uuid[];
begin
  if cutoff is null then return 0; end if;
  locked := exists(select 1 from public.migration_cutovers where org_id=p_org and locked_at is not null);
  select coalesce(array_agg(due.id),'{}') into data_ids from (
    select id from public.migration_batches where org_id=p_org and evidence_erased_at is null
      and coalesce(reverted_at,imported_at,approved_at)<cutoff and (state<>'imported' or locked)
    order by coalesce(reverted_at,imported_at,approved_at),id limit p_limit for update skip locked) due;
  select coalesce(array_agg(due.id),'{}') into customer_ids from (
    select id from public.customer_migration_batches where org_id=p_org and evidence_erased_at is null
      and coalesce(reverted_at,imported_at,approved_at)<cutoff and (state<>'imported' or locked)
    order by coalesce(reverted_at,imported_at,approved_at),id limit p_limit for update skip locked) due;
  select coalesce(array_agg(due.id),'{}') into factory_ids from (
    select r.id from public.data_factory_runs r left join public.migration_batches b on b.org_id=r.org_id and b.id=r.batch_id
    where r.org_id=p_org and r.evidence_erased_at is null and coalesce(r.reverted_at,r.created_at)<cutoff
      and (r.batch_id is null or b.state<>'imported' or locked)
    order by coalesce(r.reverted_at,r.created_at),r.id limit p_limit for update of r skip locked) due;
  if not p_dry_run then
    delete from public.migration_batches where org_id=p_org and id=any(data_ids) and state='approved';
    update public.migration_batches set rows='[]',evidence_erased_at=now() where org_id=p_org and id=any(data_ids);
    update public.migration_records set snapshot=null where org_id=p_org and batch_id=any(data_ids);
    delete from public.customer_migration_batches where org_id=p_org and id=any(customer_ids) and state='approved';
    update public.customer_migration_batches set rows='[]',evidence_erased_at=now() where org_id=p_org and id=any(customer_ids);
    update public.customer_migration_records set snapshot='{}' where org_id=p_org and batch_id=any(customer_ids);
    update public.data_factory_runs set rows='[]',evidence_erased_at=now() where org_id=p_org and id=any(factory_ids);
    perform private.personal_data_audit(p_org,'migration_retention_run',null,
      jsonb_build_object('migration_evidence',cardinality(data_ids)+cardinality(customer_ids)+cardinality(factory_ids)));
  end if;
  return cardinality(data_ids)+cardinality(customer_ids)+cardinality(factory_ids);
end $$;
revoke all on function private.apply_migration_retention(uuid,boolean,integer) from public,anon,authenticated,service_role;
