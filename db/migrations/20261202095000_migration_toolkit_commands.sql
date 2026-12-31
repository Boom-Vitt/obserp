-- #216 third slice, commands. Versioned after the migrations that also define these functions
-- (20261202090000_protected_tax_ids.sql masks tax IDs); bodies build on their latest versions.
--   * rollback of every data migration batch: master data is removed only while unchanged and
--     unused, opening balances get reversing journals, open items are removed and opening stock
--     is counted back to zero;
--   * opening balances of any size: a journal holds at most 20 lines, so larger files post as
--     several balanced journals;
--   * open AR/AP items and stock on hand per warehouse through the same dry run, approval,
--     idempotent import and rollback;
--   * legacy-versus-ERP reconciliation of the trial balance, AR/AP aging with control accounts and
--     stock per warehouse, each with its source rows;
--   * a cutover checklist: freeze date, owner and accountant sign-off, then a lock on opening
--     positions and on every rollback.

-- Opening balances imported by the second slice point at their one journal. Master data imported
-- by it gets its current row as the rollback baseline.
update public.migration_batches b set journal_ids=array[r.target_id::uuid]
  from (select distinct org_id,batch_id,target_id from public.migration_records where entity='opening_balance') r
  where r.org_id=b.org_id and r.batch_id=b.id;
update public.migration_records set target_id=batch_id::text where entity='opening_balance';
update public.migration_records r set snapshot=case r.entity
    when 'gl_account' then (select to_jsonb(a) from public.gl_accounts a where a.org_id=r.org_id and a.code=r.target_id)
    when 'vendor' then (select to_jsonb(v) from public.vendors v where v.org_id=r.org_id and v.id::text=r.target_id)
    else (select to_jsonb(p) from public.products p where p.org_id=r.org_id and p.id::text=r.target_id) end
  where r.entity in ('gl_account','vendor','product');

-- Batch states map to actions as for customer batches: approve, import (create), rollback (delete).
do $$
declare original text := pg_get_functiondef('private.guard_module_action()'::regprocedure); corrected text;
begin
  corrected := replace(original,E'if tg_table_name=''customer_migration_batches'' and tg_op<>''DELETE'' then',
    E'if tg_table_name in (''customer_migration_batches'',''migration_batches'') and tg_op<>''DELETE'' then');
  if corrected=original then raise exception 'Expected the customer migration batch action mapping'; end if;
  execute corrected;
end;
$$;

create function private.migration_key(p_entity text) returns text language sql immutable set search_path='' as $$
  select case p_entity when 'gl_account' then 'code' when 'opening_balance' then 'account_code' else 'source_key' end;
$$;

-- Equal when every expected field has that value; fields added to an entity later are ignored
-- for rows approved before them.
create function private.migration_same(p_expected jsonb,p_actual jsonb) returns boolean language sql immutable set search_path='' as $$
  select p_actual is not null and p_expected=coalesce((select jsonb_object_agg(k,coalesce(p_actual->k,'null'::jsonb)) from jsonb_object_keys(p_expected) k),'{}'::jsonb);
$$;

-- The ERP's current values in the shape of an approved source row (private.migration_expected).
drop function private.migration_actual(uuid,text,text,text);
create function private.migration_actual(p_org_id uuid,p_entity text,p_source text,p_target text,p_key text)
returns jsonb language sql stable set search_path='' as $$
  select case p_entity
    when 'gl_account' then (select jsonb_build_object('code',a.code,'name_th',a.name_th,'name_en',a.name_en,'kind',a.kind)
      from public.gl_accounts a where a.org_id=p_org_id and a.code=p_target)
    when 'vendor' then (select jsonb_build_object('source_key',p_key,'name',v.name,'tax_id',v.tax_id,'email',v.email,'phone',v.phone,'address',v.address,'payment_terms_days',v.payment_terms_days)
      from public.vendors v where v.org_id=p_org_id and v.id::text=p_target)
    when 'product' then (select jsonb_build_object('source_key',p_key,'sku',p.sku,'name',p.name,'unit',p.unit,'type',p.type,
        'list_price_satang',p.list_price_satang,'cost_satang',p.cost_satang,'tax_rate_bps',p.tax_rate_bps,'wht_rate_bps',p.wht_rate_bps,'is_stockable',p.is_stockable)
      from public.products p where p.org_id=p_org_id and p.id::text=p_target)
    -- Net balance of the account over the batch journals (and their reversals, if any).
    when 'opening_balance' then (select jsonb_build_object('account_code',p_key,
        'debit_satang',greatest(sum(l.debit_satang)-sum(l.credit_satang),0),'credit_satang',greatest(sum(l.credit_satang)-sum(l.debit_satang),0))
      from public.migration_batches b join public.journal_lines l on l.org_id=b.org_id and l.entry_id=any(b.journal_ids)
      where b.org_id=p_org_id and b.id::text=p_target and l.account_code=p_key having count(*)>0)
    when 'stock_on_hand' then (select jsonb_build_object('source_key',p_key,
        'product_key',(select r.source_key from public.migration_records r where r.org_id=p_org_id and r.entity='product' and r.source=p_source and r.target_id=s.product_id::text),
        'warehouse_code',w.code,'quantity',s.quantity,'unit_cost_satang',s.average_cost_satang,'value_satang',s.value_satang)
      from public.stock_on_hand s join public.warehouses w on w.org_id=s.org_id and w.id=s.warehouse_id
      where s.org_id=p_org_id and s.product_id::text||'/'||s.warehouse_id::text=p_target)
    when 'open_ar' then (select jsonb_build_object('source_key',p_key,
        'party_key',(select r.source_key from public.customer_migration_records r where r.org_id=p_org_id and r.source=p_source and r.client_id=i.client_id),
        'document_date',i.document_date,'due_date',i.due_date,'open_satang',i.open_satang,'account_code',i.account_code)
      from public.migration_open_items i where i.org_id=p_org_id and i.id::text=p_target and i.kind='ar')
    when 'open_ap' then (select jsonb_build_object('source_key',p_key,
        'party_key',(select r.source_key from public.migration_records r where r.org_id=p_org_id and r.entity='vendor' and r.source=p_source and r.target_id=i.vendor_id::text),
        'document_date',i.document_date,'due_date',i.due_date,'open_satang',i.open_satang,'account_code',i.account_code)
      from public.migration_open_items i where i.org_id=p_org_id and i.id::text=p_target and i.kind='ap')
  end;
$$;

-- Sums of *_satang amounts for source-versus-ERP totals. A unit cost is not a total.
create or replace function private.migration_totals(p_rows jsonb) returns jsonb language sql immutable set search_path='' as $$
  select coalesce(jsonb_object_agg(t.key,t.total),'{}'::jsonb) from (
    select e.key,sum((e.value#>>'{}')::numeric) total
    from jsonb_array_elements(p_rows) r
    cross join lateral jsonb_each(case when jsonb_typeof(r.value)='object' then r.value else '{}'::jsonb end) e
    where e.key like '%\_satang' and e.key<>'unit_cost_satang' and jsonb_typeof(e.value)='number' group by e.key) t;
$$;

-- Records in the entity's destination, for the dry run's before and after counts.
create function private.migration_count(p_org_id uuid,p_entity text) returns int language sql stable set search_path='' as $$
  select (case p_entity
    when 'gl_account' then (select count(*) from public.gl_accounts where org_id=p_org_id)
    when 'vendor' then (select count(*) from public.vendors where org_id=p_org_id)
    when 'product' then (select count(*) from public.products where org_id=p_org_id)
    when 'opening_balance' then (select count(*) from public.journal_entries where org_id=p_org_id)
    when 'stock_on_hand' then (select count(*) from public.stock_balances where org_id=p_org_id and quantity<>0)
    else (select count(*) from public.migration_open_items where org_id=p_org_id and kind=case p_entity when 'open_ar' then 'ar' else 'ap' end) end)::int;
$$;

-- Amount by days past due on the as-of date, as in lib/reports/statements.ts aging().
create function private.migration_aging(p_rows jsonb,p_as_of date) returns jsonb language sql immutable set search_path='' as $$
  select jsonb_build_object('current',coalesce(sum(amount) filter(where late<=0),0),
    'days1to30',coalesce(sum(amount) filter(where late between 1 and 30),0),'days31to60',coalesce(sum(amount) filter(where late between 31 and 60),0),
    'days61to90',coalesce(sum(amount) filter(where late between 61 and 90),0),'days91plus',coalesce(sum(amount) filter(where late>90),0))
  from (select (r->>'open_satang')::bigint amount,coalesce(p_as_of-(r->>'due_date')::date,0) late from jsonb_array_elements(p_rows) r) x;
$$;

-- Posts balanced opening lines. Up to 20 lines are one journal, as before. A journal cannot hold
-- more, so larger files pair debits with credits in source order and an amount may continue into
-- the next journal; every journal balances and each account's total is unchanged.
create function private.migration_post_opening(p_org_id uuid,p_date date,p_memo text,p_lines jsonb) returns uuid[]
language plpgsql set search_path='' as $$
declare
  debits jsonb; credits jsonb; journal jsonb := '[]'; ids uuid[] := '{}';
  i int := 0; j int := 0; dl int := -1; cl int := -1; d bigint; c bigint; take bigint;
begin
  if jsonb_array_length(p_lines)<=20 then
    return array[public.post_draft_journal(p_org_id,p_date,p_memo,p_lines)];
  end if;
  if exists(select 1 from jsonb_array_elements(p_lines) l where coalesce(l->>'debitSatang','')!~'^[0-9]{1,16}$' or coalesce(l->>'creditSatang','')!~'^[0-9]{1,16}$') then
    raise exception 'Journal line amount must be integer satang.';
  end if;
  if exists(select 1 from jsonb_array_elements(p_lines) l where (l->>'debitSatang')::bigint>0 and (l->>'creditSatang')::bigint>0) then
    raise exception 'A journal line is debit or credit, not both.';
  end if;
  if exists(select 1 from jsonb_array_elements(p_lines) l where (l->>'debitSatang')::bigint=0 and (l->>'creditSatang')::bigint=0) then
    raise exception 'A journal line needs an amount.';
  end if;
  select jsonb_agg(l order by n) filter(where (l->>'debitSatang')::bigint>0),jsonb_agg(l order by n) filter(where (l->>'creditSatang')::bigint>0)
    into debits,credits from jsonb_array_elements(p_lines) with ordinality x(l,n);
  if (select sum((l->>'debitSatang')::numeric-(l->>'creditSatang')::numeric) from jsonb_array_elements(p_lines) l)<>0 then
    raise exception 'Journal debits and credits do not balance.';
  end if;
  d := (debits->0->>'debitSatang')::bigint; c := (credits->0->>'creditSatang')::bigint;
  loop
    take := least(d,c);
    if dl<0 then
      journal := journal || jsonb_build_array(jsonb_build_object('accountCode',debits->i->>'accountCode','debitSatang',take,'creditSatang',0));
      dl := jsonb_array_length(journal)-1;
    else journal := jsonb_set(journal,array[dl::text,'debitSatang'],to_jsonb((journal->dl->>'debitSatang')::bigint+take)); end if;
    if cl<0 then
      journal := journal || jsonb_build_array(jsonb_build_object('accountCode',credits->j->>'accountCode','debitSatang',0,'creditSatang',take));
      cl := jsonb_array_length(journal)-1;
    else journal := jsonb_set(journal,array[cl::text,'creditSatang'],to_jsonb((journal->cl->>'creditSatang')::bigint+take)); end if;
    d := d-take; c := c-take;
    if d=0 then i := i+1; dl := -1; d := (debits->i->>'debitSatang')::bigint; end if;
    if c=0 then j := j+1; cl := -1; c := (credits->j->>'creditSatang')::bigint; end if;
    -- A step adds at most two lines, so a journal is posted once it reaches 19.
    if i>=jsonb_array_length(debits) or jsonb_array_length(journal)>=19 then
      ids := ids || public.post_draft_journal(p_org_id,p_date,left(p_memo||' · part '||(cardinality(ids)+1),200),journal);
      journal := '[]'; dl := -1; cl := -1;
    end if;
    exit when i>=jsonb_array_length(debits);
  end loop;
  return ids;
end;
$$;

-- Inserts untracked rows through the destination tables, their constraints and commands.
-- Any failure is raised as ZX217 with the source row number (0 = whole file) in DETAIL.
drop function private.migration_apply(uuid,text,text,jsonb,uuid,date);
create function private.migration_apply(p_org_id uuid,p_entity text,p_source text,p_rows jsonb,p_batch uuid,p_as_of date)
returns jsonb language plpgsql set search_path='' as $$
declare
  item jsonb; target text; snapshot jsonb; at_row text := '0'; inserted int := 0; lines jsonb := '[]'; journals uuid[] := '{}';
  key_field text := private.migration_key(p_entity); failure text;
  party uuid; product uuid; warehouse uuid; quantity numeric; unit_cost bigint; on_hand numeric;
begin
  begin
    for item in select value from jsonb_array_elements(p_rows) loop
      at_row := coalesce(item->>'row','0');
      if exists(select 1 from public.migration_records r where r.org_id=p_org_id and r.entity=p_entity and r.source=p_source and r.source_key=item->>key_field)
        or (p_entity='gl_account' and exists(select 1 from public.gl_accounts a where a.org_id=p_org_id and a.code=item->>'code')) then
        continue;
      end if;
      target := null; snapshot := null;
      if p_entity='gl_account' then
        insert into public.gl_accounts as a(org_id,code,name_th,name_en,kind)
          values(p_org_id,item->>'code',item->>'name_th',item->>'name_en',item->>'kind') returning a.code,to_jsonb(a) into target,snapshot;
      elsif p_entity='vendor' then
        insert into public.vendors as v(org_id,name,tax_id,email,phone,address,payment_terms_days)
          select p_org_id,r.name,r.tax_id,r.email,r.phone,r.address,r.payment_terms_days
          from jsonb_populate_record(null::public.vendors,item) r returning v.id::text,to_jsonb(v) into target,snapshot;
      elsif p_entity='product' then
        insert into public.products as p(org_id,sku,name,unit,type,list_price_satang,cost_satang,tax_rate_bps,wht_rate_bps,is_stockable)
          select p_org_id,r.sku,r.name,r.unit,r.type,r.list_price_satang,r.cost_satang,r.tax_rate_bps,r.wht_rate_bps,r.is_stockable
          from jsonb_populate_record(null::public.products,item) r returning p.id::text,to_jsonb(p) into target,snapshot;
      elsif p_entity in ('open_ar','open_ap') then
        if p_entity='open_ar' then
          select client_id into party from public.customer_migration_records where org_id=p_org_id and source=p_source and source_key=item->>'party_key';
          if party is null then raise exception 'Customer % is not imported from this source; import customers first.',item->>'party_key'; end if;
        else
          select target_id::uuid into party from public.migration_records where org_id=p_org_id and entity='vendor' and source=p_source and source_key=item->>'party_key';
          if party is null then raise exception 'Vendor % is not imported from this source; import vendors first.',item->>'party_key'; end if;
        end if;
        if not exists(select 1 from public.gl_accounts where org_id=p_org_id and code=item->>'account_code') then
          raise exception 'Control account is not on the chart.';
        end if;
        insert into public.migration_open_items as o(org_id,kind,client_id,vendor_id,document_ref,document_date,due_date,open_satang,account_code)
          values(p_org_id,case p_entity when 'open_ar' then 'ar' else 'ap' end,case when p_entity='open_ar' then party end,case when p_entity='open_ap' then party end,
            item->>'source_key',(item->>'document_date')::date,(item->>'due_date')::date,(item->>'open_satang')::bigint,item->>'account_code')
          returning o.id::text,to_jsonb(o) into target,snapshot;
      elsif p_entity='stock_on_hand' then
        select target_id::uuid into product from public.migration_records where org_id=p_org_id and entity='product' and source=p_source and source_key=item->>'product_key';
        if product is null then raise exception 'Product % is not imported from this source; import products first.',item->>'product_key'; end if;
        select id into warehouse from public.warehouses where org_id=p_org_id and code=item->>'warehouse_code';
        if warehouse is null then raise exception 'Warehouse % does not exist.',item->>'warehouse_code'; end if;
        if item->>'source_key' is distinct from (item->>'product_key')||' @ '||(item->>'warehouse_code') then raise exception 'Source key must be product @ warehouse.'; end if;
        quantity := (item->>'quantity')::numeric; unit_cost := (item->>'unit_cost_satang')::bigint;
        if quantity is null or quantity<=0 then raise exception 'Quantity must be more than zero.'; end if;
        if (item->>'value_satang')::bigint is distinct from round(quantity*unit_cost)::bigint then raise exception 'Stock value must be quantity times unit cost.'; end if;
        perform private.lock_stock_balances(p_org_id,array[product],array[warehouse]);
        select s.quantity into on_hand from public.stock_on_hand s where s.org_id=p_org_id and s.product_id=product and s.warehouse_id=warehouse;
        if coalesce(on_hand,0)<>0 then raise exception 'The warehouse already holds this product; count it with a stock adjustment instead.'; end if;
        snapshot := jsonb_build_object('cost_satang',(select cost_satang from public.products where org_id=p_org_id and id=product));
        perform public.adjust_stock(p_org_id,product,warehouse,quantity,left('Opening stock · '||p_source,2000),
          case when p_batch is null then gen_random_uuid() else md5(p_batch::text||(item->>'source_key'))::uuid end,unit_cost);
        target := product::text||'/'||warehouse::text;
      else
        lines := lines || jsonb_build_object('accountCode',item->>'account_code','debitSatang',item->'debit_satang','creditSatang',item->'credit_satang');
      end if;
      if target is not null and p_batch is not null then
        insert into public.migration_records(org_id,entity,source,source_key,row_hash,batch_id,target_id,snapshot)
          values(p_org_id,p_entity,p_source,item->>key_field,private.migration_hash(item),p_batch,target,snapshot);
      end if;
      inserted := inserted+1;
    end loop;
    if jsonb_array_length(lines)>0 then
      at_row := '0';
      journals := private.migration_post_opening(p_org_id,p_as_of,left('Opening balances · '||p_source,200),lines);
      if p_batch is not null then
        insert into public.migration_records(org_id,entity,source,source_key,row_hash,batch_id,target_id)
          select p_org_id,p_entity,p_source,l->>'accountCode',private.migration_hash(r),p_batch,p_batch::text
          from jsonb_array_elements(lines) l join jsonb_array_elements(p_rows) r on r->>'account_code'=l->>'accountCode';
      end if;
    end if;
  exception when others then
    get stacked diagnostics failure = message_text;
    raise exception using errcode='ZX217', message=failure, detail=at_row;
  end;
  return jsonb_build_object('inserted',inserted,'journals',to_jsonb(journals));
end;
$$;

-- Untracked existing values are skipped only when identical; a changed source or destination is a
-- conflict. As in 20261202090000_protected_tax_ids.sql (masked vendor tax IDs), with the new
-- entities' comparison.
create or replace function private.migration_conflict(p_org_id uuid,p_entity text,p_source text,p_row jsonb)
returns text language plpgsql stable set search_path='' as $$
declare tracked public.migration_records;
begin
  select * into tracked from public.migration_records where org_id=p_org_id and entity=p_entity and source=p_source and source_key=p_row->>private.migration_key(p_entity);
  if found then
    if tracked.row_hash<>private.migration_hash(p_row) then return 'Source key already imported with different values.'; end if;
    if not private.migration_same(private.migration_expected(p_entity,p_row),private.migration_actual(p_org_id,p_entity,p_source,tracked.target_id,tracked.source_key)) then
      return 'Previously imported record changed or is missing; reconcile before retrying.';
    end if;
    return 'duplicate';
  end if;
  if p_entity='gl_account' and exists(select 1 from public.gl_accounts where org_id=p_org_id and code=p_row->>'code') then
    if not private.migration_same(private.migration_expected(p_entity,p_row),private.migration_actual(p_org_id,p_entity,p_source,p_row->>'code',null)) then
      return 'Account code already exists with a different name or type.';
    end if;
    return 'duplicate';
  end if;
  return null;
end;
$$;

-- Source rows against the ERP, row by row, plus the trial balance, aging and control accounts or
-- stock per warehouse for opening positions. Every mismatch counts as a difference.
create function private.migration_report(p_org_id uuid,p_batch public.migration_batches) returns jsonb
language plpgsql stable set search_path='' as $$
declare
  item jsonb; actual jsonb; target text; details jsonb := '[]'; sections jsonb := '{}'; extra int := 0;
  key_field text := private.migration_key(p_batch.entity); as_of date;
  item_kind text := case p_batch.entity when 'open_ar' then 'ar' when 'open_ap' then 'ap' end;
begin
  begin as_of := nullif(p_batch.profile->'options'->>'as_of','')::date; exception when others then as_of := null; end;
  for item in select value from jsonb_array_elements(p_batch.rows) loop
    select private.migration_actual(p_org_id,p_batch.entity,p_batch.source,coalesce(r.target_id,case when p_batch.entity='gl_account' then item->>'code' end),item->>key_field),r.target_id
      into actual,target
      from (select 1) one left join public.migration_records r
        on r.org_id=p_org_id and r.entity=p_batch.entity and r.source=p_batch.source and r.source_key=item->>key_field;
    details := details || jsonb_build_object('row',item->'row','source_key',item->>key_field,'target_id',target,
      'expected',private.migration_expected(p_batch.entity,item),'actual',actual,'matches',private.migration_same(private.migration_expected(p_batch.entity,item),actual));
  end loop;
  if p_batch.entity='opening_balance' then
    -- Signed balances (debit positive) of the legacy trial balance and of every ERP journal to the date.
    sections := jsonb_build_object('trial_balance',(select coalesce(jsonb_agg(jsonb_build_object('account_code',code,
        'source_satang',coalesce(s.net,0),'erp_satang',coalesce(e.net,0),'matches',coalesce(s.net,0)=coalesce(e.net,0),
        'source_rows',coalesce(s.rows,'[]'::jsonb)) order by code),'[]'::jsonb)
      from (select r->>'account_code' code,sum((r->>'debit_satang')::numeric-(r->>'credit_satang')::numeric) net,jsonb_agg(r->'row') rows
          from jsonb_array_elements(p_batch.rows) r group by 1) s
      full join (select l.account_code code,sum(l.debit_satang-l.credit_satang) net from public.journal_lines l
          join public.journal_entries j on j.org_id=l.org_id and j.id=l.entry_id
          where l.org_id=p_org_id and j.entry_date<=as_of group by 1 having sum(l.debit_satang-l.credit_satang)<>0) e using(code)));
    extra := (select count(*) from jsonb_array_elements(sections->'trial_balance') x where not (x->>'matches')::boolean);
  elsif item_kind is not null then
    sections := jsonb_build_object('aging',jsonb_build_object('as_of',as_of,'source',private.migration_aging(p_batch.rows,as_of),
        'erp',private.migration_aging((select coalesce(jsonb_agg(d->'actual'),'[]'::jsonb) from jsonb_array_elements(details) d where jsonb_typeof(d->'actual')='object'),as_of)),
      -- Every open item on a control account against that account's balance in the ledger.
      'control',(select coalesce(jsonb_agg(jsonb_build_object('account_code',a.code,'open_items_satang',a.items,'gl_satang',a.gl,'matches',a.items=a.gl,'source_rows',a.rows) order by a.code),'[]'::jsonb)
        from (select c.code,c.rows,
            (select coalesce(sum(i.open_satang),0) from public.migration_open_items i where i.org_id=p_org_id and i.kind=item_kind and i.account_code=c.code) items,
            (select coalesce(sum(case when item_kind='ar' then l.debit_satang-l.credit_satang else l.credit_satang-l.debit_satang end),0)
              from public.journal_lines l join public.journal_entries j on j.org_id=l.org_id and j.id=l.entry_id
              where l.org_id=p_org_id and l.account_code=c.code and j.entry_date<=as_of) gl
          from (select r->>'account_code' code,jsonb_agg(r->'row') rows from jsonb_array_elements(p_batch.rows) r group by 1) c) a));
    extra := (select count(*) from jsonb_each(sections->'aging'->'source') b where b.value is distinct from sections->'aging'->'erp'->b.key)
      + (select count(*) from jsonb_array_elements(sections->'control') x where not (x->>'matches')::boolean);
  elsif p_batch.entity='stock_on_hand' then
    -- Legacy quantity and value per warehouse against everything the ERP holds there.
    sections := jsonb_build_object('warehouses',(select coalesce(jsonb_agg(jsonb_build_object('warehouse_code',s.code,
        'source',jsonb_build_object('quantity',s.quantity,'value_satang',s.value),
        'erp',jsonb_build_object('quantity',coalesce(e.quantity,0),'value_satang',coalesce(e.value,0)),
        'matches',s.quantity=coalesce(e.quantity,0) and s.value=coalesce(e.value,0),'source_rows',s.rows) order by s.code),'[]'::jsonb)
      from (select r->>'warehouse_code' code,sum((r->>'quantity')::numeric) quantity,sum((r->>'value_satang')::numeric) value,jsonb_agg(r->'row') rows
          from jsonb_array_elements(p_batch.rows) r group by 1) s
      left join (select w.code,sum(h.quantity) quantity,sum(h.value_satang) value from public.stock_on_hand h
          join public.warehouses w on w.org_id=h.org_id and w.id=h.warehouse_id where h.org_id=p_org_id group by 1) e on e.code=s.code));
    extra := (select count(*) from jsonb_array_elements(sections->'warehouses') x where not (x->>'matches')::boolean);
  end if;
  return jsonb_build_object('state',p_batch.state,'rows',details,
    'counts',jsonb_build_object('source',jsonb_array_length(p_batch.rows),
      'imported',(select count(*) from jsonb_array_elements(details) d where jsonb_typeof(d.value->'actual')='object')),
    'totals',jsonb_build_object('source',private.migration_totals(p_batch.rows),
      'imported',private.migration_totals((select coalesce(jsonb_agg(d.value->'actual'),'[]') from jsonb_array_elements(details) d))),
    'differences',extra+(select count(*) from jsonb_array_elements(details) d where d.value->>'matches'='false')) || sections;
end;
$$;

-- Reverts an imported batch. Rows are checked against their imported snapshot and for any use,
-- then removed; ledgers that are append-only get a correction instead.
create function private.migration_rollback(p_org_id uuid,p_batch public.migration_batches) returns int
language plpgsql set search_path='' as $$
declare
  tracked public.migration_records; existing jsonb; fk record; predicate text; dependent boolean; entry public.journal_entries;
  target_table regclass; target_key text; product uuid; warehouse uuid; on_hand numeric; reversals uuid[] := '{}'; removed int;
begin
  -- Polymorphic vendor links have no FK; table locks close their insert race, as for customers.
  if p_batch.entity='vendor' then lock table public.record_notes,public.record_attachments,storage.objects in share row exclusive mode; end if;
  for tracked in select * from public.migration_records where org_id=p_org_id and batch_id=p_batch.id order by source_key collate "C" loop
    if exists(select 1 from public.migration_batches b,jsonb_array_elements(b.rows) r where b.org_id=p_org_id and b.id<>p_batch.id and b.entity=p_batch.entity
        and b.source=p_batch.source and b.state='imported' and r->>private.migration_key(p_batch.entity)=tracked.source_key) then
      raise exception 'Rollback refused: another imported batch uses %',tracked.source_key;
    end if;
    if p_batch.entity in ('gl_account','vendor','product') then
      target_table := case p_batch.entity when 'gl_account' then 'public.gl_accounts' when 'vendor' then 'public.vendors' else 'public.products' end;
      target_key := case p_batch.entity when 'gl_account' then 'code' else 'id' end;
      execute format('select to_jsonb(t) from %s t where t.org_id=$1 and t.%I::text=$2 for update',target_table,target_key) into existing using p_org_id,tracked.target_id;
      if existing is null or existing is distinct from tracked.snapshot then
        raise exception 'Rollback refused: imported record % changed or is missing',tracked.source_key;
      end if;
      if p_batch.entity='vendor' and (exists(select 1 from public.record_notes where org_id=p_org_id and record_type='vendor' and record_id::text=tracked.target_id)
          or exists(select 1 from public.record_attachments where org_id=p_org_id and record_type='vendor' and record_id::text=tracked.target_id)
          or exists(select 1 from storage.objects where bucket_id='record-attachments' and name like p_org_id::text||'/vendor/'||tracked.target_id||'/%')) then
        raise exception 'Rollback refused: imported record % is in use',tracked.source_key;
      end if;
      -- Every FK, including cascade relations, counts as use.
      for fk in select conrelid,conkey,confkey from pg_catalog.pg_constraint where contype='f' and confrelid=target_table loop
        select string_agg(format('d.%I = c.%I',a.attname,b.attname),' and ' order by k.n) into predicate
          from unnest(fk.conkey,fk.confkey) with ordinality k(src,dst,n)
          join pg_catalog.pg_attribute a on a.attrelid=fk.conrelid and a.attnum=k.src
          join pg_catalog.pg_attribute b on b.attrelid=target_table and b.attnum=k.dst;
        execute format('select exists(select 1 from %s d join %s c on %s where c.org_id=$1 and c.%I::text=$2)',fk.conrelid::regclass,target_table,predicate,target_key)
          into dependent using p_org_id,tracked.target_id;
        if dependent then raise exception 'Rollback refused: imported record % is in use',tracked.source_key; end if;
      end loop;
      execute format('delete from %s t where t.org_id=$1 and t.%I::text=$2',target_table,target_key) using p_org_id,tracked.target_id;
    elsif p_batch.entity in ('open_ar','open_ap') then
      delete from public.migration_open_items where org_id=p_org_id and id::text=tracked.target_id;
      if not found then raise exception 'Rollback refused: imported record % changed or is missing',tracked.source_key; end if;
    elsif p_batch.entity='stock_on_hand' then
      -- Stock moved since the import (a sale, receipt or count) is real activity; it is not undone.
      product := split_part(tracked.target_id,'/',1)::uuid; warehouse := split_part(tracked.target_id,'/',2)::uuid;
      perform private.lock_stock_balances(p_org_id,array[product],array[warehouse]);
      select s.quantity into on_hand from public.stock_on_hand s where s.org_id=p_org_id and s.product_id=product and s.warehouse_id=warehouse;
      if on_hand is distinct from (select (r->>'quantity')::numeric from jsonb_array_elements(p_batch.rows) r where r->>'source_key'=tracked.source_key) then
        raise exception 'Rollback refused: stock of % moved after the import',tracked.source_key;
      end if;
      perform public.adjust_stock(p_org_id,product,warehouse,0,left('Rollback of opening stock · '||p_batch.source,2000),md5('rollback'||p_batch.id::text||tracked.source_key)::uuid,null);
    end if;
  end loop;
  if p_batch.entity='stock_on_hand' then
    -- Counting to zero clears the average cost; each product gets back its cost from before the batch.
    update public.products p set cost_satang=x.cost from (
      select distinct on (split_part(m.target_id,'/',1)) split_part(m.target_id,'/',1)::uuid product_id,(m.snapshot->>'cost_satang')::bigint cost
      from public.migration_records m join jsonb_array_elements(p_batch.rows) r on r->>'source_key'=m.source_key
      where m.org_id=p_org_id and m.batch_id=p_batch.id order by split_part(m.target_id,'/',1),(r->>'row')::int) x
    where p.org_id=p_org_id and p.id=x.product_id and p.cost_satang<>x.cost;
  elsif p_batch.entity='opening_balance' then
    for entry in select * from public.journal_entries where org_id=p_org_id and id=any(p_batch.journal_ids) order by created_at,id loop
      reversals := reversals || public.post_draft_journal(p_org_id,entry.entry_date,left('Reversal of '||entry.memo,200),
        (select jsonb_agg(jsonb_build_object('accountCode',l.account_code,'debitSatang',l.credit_satang,'creditSatang',l.debit_satang) order by l.line_no)
          from public.journal_lines l where l.org_id=p_org_id and l.entry_id=entry.id));
    end loop;
  end if;
  delete from public.migration_records where org_id=p_org_id and batch_id=p_batch.id;
  get diagnostics removed = row_count;
  update public.migration_batches set state='reverted',reverted_at=now(),reverted_by=auth.uid(),journal_ids=journal_ids||reversals where id=p_batch.id;
  return removed;
end;
$$;

-- Opening positions and rollback stop once the owner and an accountant have signed the cutover.
create function private.migration_require_unlocked(p_org_id uuid) returns void language plpgsql stable set search_path='' as $$
begin
  if exists(select 1 from public.migration_cutovers where org_id=p_org_id and locked_at is not null) then
    raise exception 'Cutover is signed off: opening balances are locked and batches can no longer be reverted';
  end if;
end;
$$;

revoke all on function private.migration_key(text),private.migration_same(jsonb,jsonb),private.migration_actual(uuid,text,text,text,text),
  private.migration_count(uuid,text),private.migration_aging(jsonb,date),private.migration_post_opening(uuid,date,text,jsonb),
  private.migration_apply(uuid,text,text,jsonb,uuid,date),private.migration_report(uuid,public.migration_batches),
  private.migration_rollback(uuid,public.migration_batches),private.migration_require_unlocked(uuid) from public,anon,authenticated,service_role;

-- As in 20261202090000_protected_tax_ids.sql (its masked report comparison is in migration_report),
-- plus the new entities, measured dry-run counts, journal ids, rollback and the cutover lock.
create or replace function public.data_migration(p_org_id uuid,p_entity text,p_command text,p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path='' as $$
declare
  batch public.migration_batches;
  item jsonb; input_rows jsonb; profile jsonb; applied jsonb;
  issues jsonb := '[]';
  source_name text; fingerprint text; problem text; failed_row text; as_of date;
  key_field text := private.migration_key(p_entity);
  opening boolean := p_entity in ('opening_balance','open_ar','open_ap','stock_on_hand');
  seen text[] := '{}'; duplicates int := 0; removed int; total_before int; total_after int; ordinal int := 1;
begin
  if not private.is_org_staff(p_org_id) or not private.has_any_module(p_org_id,array['import']) then
    raise exception 'Owner/admin import access required' using errcode='42501';
  end if;
  if p_entity is null or p_entity not in ('gl_account','vendor','product','opening_balance','open_ar','open_ap','stock_on_hand')
    or p_command is null or p_command not in ('preview','approve','import','report','rollback','list')
    or p_data is null or jsonb_typeof(p_data)<>'object' or octet_length(p_data::text)>1000000 then
    raise exception 'Invalid migration command';
  end if;
  if p_command in ('approve','import','rollback') then
    perform private.require_module_action(p_org_id,'import',case p_command when 'approve' then 'approve' when 'rollback' then 'delete' else 'create' end);
  end if;
  -- Same workspace lock as customer migration: one migration command at a time.
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text,216));
  if p_command='rollback' or (opening and p_command in ('preview','approve','import')) then
    perform private.migration_require_unlocked(p_org_id);
  end if;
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
    if p_entity in ('opening_balance','open_ar','open_ap') then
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
    total_before := private.migration_count(p_org_id,p_entity);
    total_after := total_before;
    if jsonb_array_length(issues)=0 then
      -- Exercise the real inserts, triggers, journals and stock counts; the exception rolls all of it back.
      begin
        perform private.migration_apply(p_org_id,p_entity,source_name,input_rows,null,as_of);
        total_after := private.migration_count(p_org_id,p_entity);
        raise exception using errcode='ZX216',message='Rollback migration preview';
      exception when sqlstate 'ZX216' then null;
        when sqlstate 'ZX217' then
          get stacked diagnostics problem = message_text, failed_row = pg_exception_detail;
          issues := issues || jsonb_build_object('row',failed_row::int,'message',problem);
          total_after := total_before;
      end;
    end if;
    if p_command='preview' then
      return jsonb_build_object('rows',jsonb_array_length(input_rows),'duplicates',duplicates,'errors',issues,'before',total_before,
        'after',total_after,'totals',private.migration_totals(input_rows));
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
    if batch.state='reverted' then raise exception 'Reverted batches cannot be imported; approve a new source version'; end if;
    if batch.state='approved' then
      for item in select value from jsonb_array_elements(batch.rows) loop
        problem := private.migration_conflict(p_org_id,p_entity,batch.source,item);
        if problem is not null and problem<>'duplicate' then raise exception 'Row %: % Run a new dry run.',item->>'row',problem; end if;
      end loop;
      begin
        applied := private.migration_apply(p_org_id,p_entity,batch.source,batch.rows,batch.id,(batch.profile->'options'->>'as_of')::date);
      exception when sqlstate 'ZX217' then
        get stacked diagnostics problem = message_text, failed_row = pg_exception_detail;
        raise exception '%', case when failed_row='0' then problem else 'Row '||failed_row||': '||problem end;
      end;
      update public.migration_batches set state='imported',imported_at=now(),
        journal_ids=journal_ids||array(select jsonb_array_elements_text(applied->'journals')::uuid) where id=batch.id;
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
        values(p_org_id,auth.uid(),'data_migration',batch.id,'migration_imported','Imported approved '||replace(p_entity,'_',' ')||' batch');
    end if;
    return jsonb_build_object('id',batch.id,'state','imported','inserted',coalesce((applied->>'inserted')::int,0));
  end if;
  if p_command='rollback' then
    if batch.state='reverted' then return jsonb_build_object('id',batch.id,'state','reverted','removed',0); end if;
    if batch.state<>'imported' then raise exception 'Import the batch before rollback'; end if;
    removed := private.migration_rollback(p_org_id,batch);
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org_id,auth.uid(),'data_migration',batch.id,'migration_reverted','Reverted '||replace(p_entity,'_',' ')||' batch');
    return jsonb_build_object('id',batch.id,'state','reverted','removed',removed);
  end if;
  return private.migration_report(p_org_id,batch);
end;
$$;

-- Customer rollback follows the same cutover lock.
do $$
declare original text := pg_get_functiondef('public.customer_migration(uuid,text,jsonb)'::regprocedure); corrected text;
begin
  corrected := replace(original,E'elsif p_command=''rollback'' then\n',E'elsif p_command=''rollback'' then\n    perform private.migration_require_unlocked(p_org_id);\n');
  if corrected=original then raise exception 'Expected the customer migration rollback branch'; end if;
  execute corrected;
end;
$$;

-- Imported batches that still differ from the ERP, for the cutover checklist. Customer batches use
-- the comparison of customer_migration's report.
create function private.migration_checklist(p_org_id uuid) returns jsonb language plpgsql stable set search_path='' as $$
declare
  cut public.migration_cutovers; batch public.migration_batches; customers public.customer_migration_batches;
  unreconciled jsonb := '[]'; differences int; imported int := 0; pending int; late int;
begin
  select * into cut from public.migration_cutovers where org_id=p_org_id;
  select (select count(*) from public.migration_batches where org_id=p_org_id and state='approved')
    +(select count(*) from public.customer_migration_batches where org_id=p_org_id and state='approved') into pending;
  for batch in select * from public.migration_batches where org_id=p_org_id and state='imported' order by approved_at,id loop
    imported := imported+1;
    differences := (private.migration_report(p_org_id,batch)->>'differences')::int;
    if differences>0 then
      unreconciled := unreconciled || jsonb_build_object('entity',batch.entity,'id',batch.id,'source',batch.source,'differences',differences);
    end if;
  end loop;
  for customers in select * from public.customer_migration_batches where org_id=p_org_id and state='imported' order by approved_at,id loop
    imported := imported+1;
    select count(*) into differences from jsonb_array_elements(customers.rows) r
      left join public.customer_migration_records m on m.org_id=p_org_id and m.source=customers.source and m.source_key=r->>'source_key'
      left join public.clients c on c.org_id=p_org_id and c.id=m.client_id
      where c.id is null or m.row_hash<>private.migration_hash(r) or c.name is distinct from r->>'name'
        or c.tax_id is distinct from private.mask_tax_id(r->>'tax_id') or c.billing_address is distinct from r->>'billing_address';
    if differences>0 then
      unreconciled := unreconciled || jsonb_build_object('entity','customer','id',customers.id,'source',customers.source,'differences',differences);
    end if;
  end loop;
  select count(*) into late from public.migration_batches where org_id=p_org_id and state='imported' and entity in ('opening_balance','open_ar','open_ap')
    and (profile->'options'->>'as_of')::date>cut.freeze_date;
  return jsonb_build_object('freeze_date',cut.freeze_date,'pending_batches',pending,'imported_batches',imported,
    'unreconciled',unreconciled,'after_freeze',late,
    'ready',cut.freeze_date is not null and pending=0 and imported>0 and jsonb_array_length(unreconciled)=0 and late=0);
end;
$$;
revoke all on function private.migration_checklist(uuid) from public,anon,authenticated,service_role;

-- Cutover: an owner or admin sets the freeze date, then the owner and an accountant each sign a
-- complete checklist. The second signature locks opening positions and rollback; it is final.
create function public.migration_cutover(p_org_id uuid,p_command text,p_data jsonb default '{}')
returns jsonb language plpgsql security definer set search_path='' as $$
declare cut public.migration_cutovers; member_role text; freeze_on date;
begin
  if not private.is_org_finance(p_org_id) or not private.has_any_module(p_org_id,array['import']) then
    raise exception 'Owner, admin or accountant import access required' using errcode='42501';
  end if;
  if p_command is null or p_command not in ('status','freeze','sign') or p_data is null or jsonb_typeof(p_data)<>'object' then
    raise exception 'Invalid cutover command';
  end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text,216));
  select * into cut from public.migration_cutovers where org_id=p_org_id for update;
  if p_command='freeze' then
    if not private.is_org_staff(p_org_id) then raise exception 'Only an owner or admin sets the freeze date' using errcode='42501'; end if;
    perform private.require_module_action(p_org_id,'import','edit');
    perform private.migration_require_unlocked(p_org_id);
    begin freeze_on := (p_data->>'freeze_date')::date; exception when others then freeze_on := null; end;
    if freeze_on is null or not isfinite(freeze_on) then raise exception 'Choose the freeze date'; end if;
    -- A new freeze date asks for both signatures again.
    insert into public.migration_cutovers(org_id,freeze_date,set_by) values(p_org_id,freeze_on,auth.uid())
      on conflict(org_id) do update set freeze_date=excluded.freeze_date,set_by=excluded.set_by,
        owner_signed_by=null,owner_signed_at=null,accountant_signed_by=null,accountant_signed_at=null;
    insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
      values(p_org_id,auth.uid(),'data_migration','migration_cutover_frozen','Set the migration freeze date',jsonb_build_object('freezeDate',freeze_on));
  elsif p_command='sign' then
    perform private.require_module_action(p_org_id,'import','approve');
    select role into member_role from public.memberships where org_id=p_org_id and user_id=auth.uid() and deactivated_at is null;
    if member_role is null or member_role not in ('owner','accountant') then
      raise exception 'Only the owner or an accountant signs the cutover' using errcode='42501';
    end if;
    if cut.org_id is null then raise exception 'Set the freeze date first'; end if;
    if cut.locked_at is null then
      if not (private.migration_checklist(p_org_id)->>'ready')::boolean then raise exception 'Complete the cutover checklist before signing'; end if;
      if member_role='owner' then
        update public.migration_cutovers set owner_signed_by=auth.uid(),owner_signed_at=now() where org_id=p_org_id and owner_signed_at is null;
      else
        update public.migration_cutovers set accountant_signed_by=auth.uid(),accountant_signed_at=now() where org_id=p_org_id and accountant_signed_at is null;
      end if;
      if found then
        insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
          values(p_org_id,auth.uid(),'data_migration','migration_cutover_signed','Signed the migration cutover as '||member_role,jsonb_build_object('role',member_role));
      end if;
      update public.migration_cutovers set locked_at=now() where org_id=p_org_id and owner_signed_at is not null and accountant_signed_at is not null;
      if found then
        insert into public.audit_log(org_id,actor_id,entity,action,summary)
          values(p_org_id,auth.uid(),'data_migration','migration_cutover_locked','Locked opening balances after owner and accountant sign-off');
      end if;
    end if;
  end if;
  select * into cut from public.migration_cutovers where org_id=p_org_id;
  return jsonb_build_object('cutover',case when cut.org_id is null then null else to_jsonb(cut) end,'checklist',private.migration_checklist(p_org_id));
end;
$$;
revoke all on function public.migration_cutover(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.migration_cutover(uuid,text,jsonb) to authenticated;
