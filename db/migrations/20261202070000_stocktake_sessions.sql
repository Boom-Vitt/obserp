-- Stocktake sessions (#309): a full or cycle count of one warehouse, a frozen snapshot, barcode count
-- entry, a variance review and one posting that appends adjustment moves and one balanced journal.
--
-- Snapshot rule (movements during the count). Starting a session freezes, for each line, the on-hand
-- quantity and the last stock-ledger sequence of that product in that warehouse. Recording a count also
-- stores the net quantity of the moves posted after that sequence, up to the moment the count is saved:
--   expected = snapshot + net moves after the snapshot (up to the count)
--   variance = counted - expected
-- A sale, receipt or transfer while the count is running therefore creates no false variance: a sale
-- before the shelf is counted is in both the count and the expected quantity, a sale after it is in
-- neither. Posting adds the variance to the balance at posting time, so later moves stay on the ledger.
-- Record counts as they are taken (scan as you count); a count written down and keyed in after further
-- sales would still see those sales as moves.
--
-- Posting follows the existing inventory posting rule (POS cost of goods sold): stock moves of the
-- 'adjustment' source, and one draft journal dated today in Bangkok into an open finance period,
-- refused when the period is locked. Gains debit Inventory 1160 and credit Inventory count variance 5110;
-- losses debit 5110 and credit 1160, both at the ledger's moving-average value. A session posts once;
-- posted and cancelled sessions are read-only. Members only read the tables; all writes are commands.

-- Inventory count variance account, added to the chart seed the way 1160 Inventory was.
create or replace function public.install_thai_sme_chart(p_org_id uuid)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only staff may install the chart of accounts'; end if;
  insert into public.gl_accounts(org_id, code, name_th, name_en, kind)
  select p_org_id, v.code, v.name_th, v.name_en, v.kind
  from (values
    ('1210','สินทรัพย์ถาวร','Fixed assets','asset'),
    ('1290','ค่าเสื่อมราคาสะสม','Accumulated depreciation','asset'),
    ('4200','กำไรจากการจำหน่ายสินทรัพย์','Gain on asset disposal','income'),
    ('6200','ค่าเสื่อมราคา','Depreciation expense','expense'),
    ('6201','ขาดทุนจากการจำหน่ายสินทรัพย์','Loss on asset disposal','expense'),
    ('1110','เงินสด','Cash','asset'),
    ('1120','เงินฝากธนาคาร','Bank','asset'),
    ('1130','ลูกหนี้การค้า','Accounts receivable','asset'),
    ('1140','ภาษีซื้อ','VAT input','asset'),
    ('1150','ภาษีถูกหัก ณ ที่จ่าย','Withholding receivable','asset'),
    ('2110','เจ้าหนี้การค้า','Accounts payable','liability'),
    ('2120','เงินรับล่วงหน้า','Customer deposits','liability'),
    ('2130','ภาษีขาย','VAT output','liability'),
    ('2140','ภาษีหัก ณ ที่จ่ายค้างจ่าย','Withholding payable','liability'),
    ('3100','ทุน','Owner equity','equity'),
    ('4100','รายได้จากการขาย','Sales','income'),
    ('5100','ต้นทุนขาย','Cost of goods sold','expense'),
    ('6100','ค่าใช้จ่ายในการดำเนินงาน','Operating expense','expense')
  ) as v(code, name_th, name_en, kind)
  where not exists (select 1 from public.gl_accounts existing where existing.org_id = p_org_id and existing.code = v.code);
  insert into public.gl_accounts(org_id,code,name_th,name_en,kind,statement_line)
    values(p_org_id,'1160','สินค้าคงเหลือ','Inventory','asset','asset_other_current'),
      (p_org_id,'5110','ผลต่างจากการตรวจนับสินค้า','Inventory count variance','expense','expense_cost_of_sales') on conflict do nothing;
end;
$$;
revoke all on function public.install_thai_sme_chart(uuid) from public, anon, service_role;
grant execute on function public.install_thai_sme_chart(uuid) to authenticated;

insert into public.gl_accounts(org_id,code,name_th,name_en,kind,statement_line)
  select org_id,'5110','ผลต่างจากการตรวจนับสินค้า','Inventory count variance','expense','expense_cost_of_sales'
  from public.gl_accounts where code='5100' on conflict do nothing;

create table public.stocktake_sessions (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  number text not null,
  warehouse_id uuid not null,
  kind text not null check(kind in ('full','cycle')),
  status text not null default 'counting' check(status in ('counting','review','posted','cancelled')),
  note text check(length(note) between 1 and 500 and note=btrim(note)),
  snapshot_at timestamptz not null default clock_timestamp(),
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  submitted_at timestamptz,
  posted_by uuid references auth.users(id) on delete set null,
  posted_at timestamptz,
  cancelled_at timestamptz,
  gain_value_satang bigint check(gain_value_satang between 0 and 9007199254740991),
  loss_value_satang bigint check(loss_value_satang between 0 and 9007199254740991),
  updated_at timestamptz not null default now(),
  unique(org_id,id),
  unique(org_id,number),
  foreign key(org_id,warehouse_id) references public.warehouses(org_id,id),
  check((status='posted')=(posted_at is not null and gain_value_satang is not null and loss_value_satang is not null)),
  check((status='cancelled')=(cancelled_at is not null))
);
-- One open count per warehouse, so two sessions never correct the same balance twice.
create unique index stocktake_sessions_one_open on public.stocktake_sessions(org_id,warehouse_id) where status in ('counting','review');
create index stocktake_sessions_org_created_idx on public.stocktake_sessions(org_id,created_at desc);
create index stocktake_sessions_org_warehouse_idx on public.stocktake_sessions(org_id,warehouse_id);
create index stocktake_sessions_created_by_idx on public.stocktake_sessions(created_by);
create index stocktake_sessions_posted_by_idx on public.stocktake_sessions(posted_by);

create table public.stocktake_lines (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  session_id uuid not null,
  product_id uuid not null,
  snapshot_quantity numeric(15,3) not null,
  snapshot_sequence bigint not null check(snapshot_sequence>=0),
  counted_quantity numeric(12,3) check(counted_quantity>=0 and counted_quantity<>'NaN'::numeric),
  moves_quantity numeric(15,3),
  counted_through_sequence bigint,
  counted_at timestamptz,
  counted_by uuid references auth.users(id) on delete set null,
  reason_code text check(reason_code in ('count_error','damaged','expired','lost','found','other')),
  note text check(length(note) between 1 and 500 and note=btrim(note)),
  unit_cost_satang bigint check(unit_cost_satang between 0 and 9007199254740991),
  expected_quantity numeric(16,3) generated always as (snapshot_quantity+moves_quantity) stored,
  variance_quantity numeric(17,3) generated always as (counted_quantity-(snapshot_quantity+moves_quantity)) stored,
  posted_move_id uuid,
  unique(org_id,id),
  unique(org_id,session_id,product_id),
  foreign key(org_id,session_id) references public.stocktake_sessions(org_id,id) on delete cascade,
  foreign key(org_id,product_id) references public.products(org_id,id),
  foreign key(org_id,posted_move_id) references public.stock_moves(org_id,id),
  check(num_nulls(counted_quantity,moves_quantity,counted_through_sequence,counted_at,reason_code) in (0,5)),
  check(counted_through_sequence>=snapshot_sequence),
  check(reason_code<>'other' or note is not null)
);
create index stocktake_lines_org_product_idx on public.stocktake_lines(org_id,product_id);
create index stocktake_lines_counted_by_idx on public.stocktake_lines(counted_by);
create index stocktake_lines_posted_move_idx on public.stocktake_lines(org_id,posted_move_id);

-- The posted journal points at its session, like the other journal sources; one journal per session.
alter table public.journal_entries add column source_stocktake_id uuid,
  add constraint journal_entries_source_stocktake foreign key(org_id,source_stocktake_id) references public.stocktake_sessions(org_id,id) on delete cascade;
create unique index journal_entries_one_stocktake on public.journal_entries(org_id,source_stocktake_id) where source_stocktake_id is not null;
create index journal_entries_org_id_source_stocktake_id_fk_idx on public.journal_entries(org_id,source_stocktake_id);

do $$ declare t text; begin
  foreach t in array array['stocktake_sessions','stocktake_lines'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from public,anon,authenticated',t);
    execute format('grant select on public.%I to authenticated',t);
    execute format('create policy tenant_read on public.%I for select to authenticated using(private.is_org_member(org_id))',t);
    execute format('create policy guardrail_session on public.%I as restrictive for all to authenticated using((select private.session_assurance_allowed())) with check((select private.session_assurance_allowed()))',t);
    execute format('create policy workspace_sso_session on public.%I as restrictive for all to authenticated using(private.workspace_sso_allowed(org_id)) with check(private.workspace_sso_allowed(org_id))',t);
    execute format('create policy guardrail_module_read on public.%I as restrictive for select to authenticated using(private.has_any_module(org_id,''{inventory}''::text[]))',t);
    execute format('create policy guardrail_module_insert on public.%I as restrictive for insert to authenticated with check(private.has_any_module(org_id,''{inventory}''::text[]))',t);
    execute format('create policy guardrail_module_update on public.%I as restrictive for update to authenticated using(private.has_any_module(org_id,''{inventory}''::text[])) with check(private.has_any_module(org_id,''{inventory}''::text[]))',t);
    execute format('create policy guardrail_module_delete on public.%I as restrictive for delete to authenticated using(private.has_any_module(org_id,''{inventory}''::text[]))',t);
    execute format('create policy module_view on public.%I as restrictive for select to authenticated using(private.has_module_action(org_id,''inventory'',''access''))',t);
    execute format('create trigger guard_tenant_identity before update on public.%I for each row execute function private.guard_tenant_identity()',t);
    execute format('create trigger guard_module_action before insert or update or delete on public.%I for each row execute function private.guard_module_action()',t);
  end loop;
end $$;
create trigger set_updated_at before update on public.stocktake_sessions for each row execute function public.set_updated_at();
insert into private.guardrail_table_rules values
  ('public','stocktake_sessions','module','{inventory}','{inventory}','Stocktake sessions; members write through the stocktake commands'),
  ('public','stocktake_lines','module','{inventory}','{inventory}','Stocktake snapshot and count lines; members write through the stocktake commands');

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname in ('stocktake_sessions','stocktake_lines') on conflict do nothing;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values ('journal_entries','source_stocktake_id','internal','unverified',true) on conflict do nothing;

-- Posted and cancelled sessions are read-only, and sessions are kept: cancel instead of deleting.
create function private.guard_stocktake_closed()
returns trigger language plpgsql set search_path='' as $$
declare session_status text;
begin
  if tg_op='DELETE' and not exists(select 1 from public.organizations where id=old.org_id) then return old; end if;
  -- Removing a user account clears its references (on delete set null) without reopening the record.
  -- Generated columns are not computed yet in a BEFORE trigger, so they are left out of the comparison.
  if tg_op='UPDATE' and not exists(select 1 from jsonb_each(to_jsonb(new)) n join jsonb_each(to_jsonb(old)) o using(key)
      where n.value is distinct from o.value and n.key not in ('expected_quantity','variance_quantity')
        and not (n.key in ('created_by','posted_by','counted_by') and n.value='null'::jsonb)) then
    return new;
  end if;
  if tg_table_name='stocktake_sessions' then
    if tg_op='DELETE' then raise exception 'Stocktakes are kept; cancel the stocktake instead'; end if;
    session_status:=old.status;
  else
    select s.status into session_status from public.stocktake_sessions s
      where s.org_id=case when tg_op='DELETE' then old.org_id else new.org_id end
        and s.id=case when tg_op='DELETE' then old.session_id else new.session_id end;
  end if;
  if session_status in ('posted','cancelled') then raise exception 'A closed stocktake is read-only'; end if;
  if tg_op='DELETE' then return old; end if;
  return new;
end;
$$;
revoke all on function private.guard_stocktake_closed() from public,anon,authenticated,service_role;
create trigger guard_stocktake_closed before update or delete on public.stocktake_sessions for each row execute function private.guard_stocktake_closed();
create trigger guard_stocktake_closed before insert or update or delete on public.stocktake_lines for each row execute function private.guard_stocktake_closed();

create function public.start_stocktake(p_org_id uuid,p_warehouse_id uuid,p_kind text,p_product_ids uuid[] default null,p_note text default null)
returns uuid language plpgsql security definer set search_path='' as $$
declare new_id uuid; counter bigint; num text; yr integer:=extract(year from (now() at time zone 'Asia/Bangkok'))::integer; line_count integer; clean_note text:=nullif(btrim(coalesce(p_note,'')),'');
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage inventory'; end if;
  perform private.require_module_action(p_org_id,'inventory','create');
  if p_kind is null or p_kind not in ('full','cycle') then raise exception 'Choose a full or cycle count'; end if;
  if p_kind='cycle' and (p_product_ids is null or cardinality(p_product_ids) not between 1 and 500 or array_position(p_product_ids,null) is not null) then
    raise exception 'Choose 1 to 500 products for a cycle count';
  end if;
  if p_kind='full' and p_product_ids is not null then raise exception 'A full count covers every stockable product'; end if;
  if length(clean_note)>500 then raise exception 'Keep the note within 500 characters'; end if;
  perform 1 from public.warehouses where org_id=p_org_id and id=p_warehouse_id and active for share;
  if not found then raise exception 'Active workspace warehouse required'; end if;
  if exists(select 1 from public.stocktake_sessions where org_id=p_org_id and warehouse_id=p_warehouse_id and status in ('counting','review')) then
    raise exception 'This warehouse already has an open stocktake';
  end if;
  loop
    insert into public.document_counters(org_id,kind,year,value) values(p_org_id,'STK',yr,1)
      on conflict(org_id,kind,year) do update set value=document_counters.value+1 returning value into counter;
    num:='STK-'||yr::text||'-'||lpad(counter::text,greatest(3,length(counter::text)),'0');
    exit when not exists(select 1 from public.stocktake_sessions where org_id=p_org_id and number=num);
  end loop;
  insert into public.stocktake_sessions(org_id,number,warehouse_id,kind,note,created_by)
    values(p_org_id,num,p_warehouse_id,p_kind,clean_note,auth.uid()) returning id into new_id;
  -- One statement reads each balance with the last ledger sequence it includes.
  insert into public.stocktake_lines(org_id,session_id,product_id,snapshot_quantity,snapshot_sequence)
  select p_org_id,new_id,p.id,coalesce(b.quantity,0),
    coalesce((select max(m.sequence) from public.stock_moves m where m.org_id=p_org_id and m.product_id=p.id and m.warehouse_id=p_warehouse_id),0)
  from public.products p
  left join public.stock_balances b on b.org_id=p.org_id and b.product_id=p.id and b.warehouse_id=p_warehouse_id
  where p.org_id=p_org_id and p.is_stockable
    and case when p_kind='full' then p.active or coalesce(b.quantity,0)<>0 else p.id=any(p_product_ids) end;
  get diagnostics line_count=row_count;
  if p_kind='cycle' and line_count<>(select count(distinct u) from unnest(p_product_ids) u) then raise exception 'Choose stockable workspace products'; end if;
  if line_count=0 then raise exception 'No stockable products to count'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'stocktake',new_id,'stocktake_started','Started stocktake '||num,
      jsonb_build_object('number',num,'warehouseId',p_warehouse_id,'kind',p_kind,'lines',line_count));
  return new_id;
end;
$$;

create function public.record_stocktake_count(p_org_id uuid,p_session_id uuid,p_product_id uuid,p_counted numeric,p_reason_code text,p_note text default null,p_unit_cost_satang bigint default null)
returns void language plpgsql security definer set search_path='' as $$
declare s public.stocktake_sessions; l public.stocktake_lines; moved numeric; through bigint; clean_note text:=nullif(btrim(coalesce(p_note,'')),'');
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage inventory'; end if;
  perform private.require_module_action(p_org_id,'inventory','edit');
  if p_counted is null or p_counted<0 or p_counted='NaN'::numeric or p_counted<>round(p_counted,3) or p_counted>999999999.999 then raise exception 'Enter a nonnegative count with at most three decimals'; end if;
  if p_reason_code is null or p_reason_code not in ('count_error','damaged','expired','lost','found','other') then raise exception 'Choose a reason code'; end if;
  if p_reason_code='other' and clean_note is null then raise exception 'Describe the reason in the note'; end if;
  if length(clean_note)>500 then raise exception 'Keep the note within 500 characters'; end if;
  if p_unit_cost_satang is not null and p_unit_cost_satang not between 0 and 9007199254740991 then raise exception 'Invalid unit cost'; end if;
  -- A share lock waits for a running submit or post, and lets several counters save at once.
  select * into s from public.stocktake_sessions where org_id=p_org_id and id=p_session_id for share;
  if not found then raise exception 'Stocktake unavailable'; end if;
  if s.status<>'counting' then raise exception 'Counting is closed for this stocktake'; end if;
  select * into l from public.stocktake_lines where org_id=p_org_id and session_id=s.id and product_id=p_product_id for update;
  if not found then raise exception 'This product is not on the stocktake'; end if;
  select coalesce(sum(case when m.kind::text in ('receipt','adjustment_in','transfer_in','customer_return') then m.quantity else -m.quantity end),0),max(m.sequence)
    into moved,through from public.stock_moves m
    where m.org_id=p_org_id and m.product_id=p_product_id and m.warehouse_id=s.warehouse_id and m.sequence>l.snapshot_sequence;
  update public.stocktake_lines set counted_quantity=p_counted,moves_quantity=moved,counted_through_sequence=coalesce(through,l.snapshot_sequence),
    counted_at=clock_timestamp(),counted_by=auth.uid(),reason_code=p_reason_code,note=clean_note,unit_cost_satang=p_unit_cost_satang
    where id=l.id;
end;
$$;

-- counting -> review (submit), review -> counting (reopen), counting or review -> cancelled.
create function public.transition_stocktake(p_org_id uuid,p_session_id uuid,p_status text)
returns void language plpgsql security definer set search_path='' as $$
declare s public.stocktake_sessions;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage inventory'; end if;
  perform private.require_module_action(p_org_id,'inventory','edit');
  select * into s from public.stocktake_sessions where org_id=p_org_id and id=p_session_id for update;
  if not found then raise exception 'Stocktake unavailable'; end if;
  if s.status in ('posted','cancelled') then raise exception 'A closed stocktake is read-only'; end if;
  if p_status='review' and s.status='counting' then
    if not exists(select 1 from public.stocktake_lines where org_id=p_org_id and session_id=s.id and counted_quantity is not null) then
      raise exception 'Count at least one product before review';
    end if;
    update public.stocktake_sessions set status='review',submitted_at=now() where id=s.id;
  elsif p_status='counting' and s.status='review' then
    update public.stocktake_sessions set status='counting',submitted_at=null where id=s.id;
  elsif p_status='cancelled' then
    update public.stocktake_sessions set status='cancelled',cancelled_at=now() where id=s.id;
  else
    raise exception 'Invalid stocktake status change';
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'stocktake',s.id,case p_status when 'review' then 'stocktake_submitted' when 'counting' then 'stocktake_reopened' else 'stocktake_cancelled' end,
      case p_status when 'review' then 'Submitted stocktake ' when 'counting' then 'Reopened counting on stocktake ' else 'Cancelled stocktake ' end||s.number,
      jsonb_build_object('number',s.number,'from',s.status,'to',p_status));
end;
$$;

-- Approves and posts the counted variances once. A retry returns the same journal without new moves.
create function public.post_stocktake(p_org_id uuid,p_session_id uuid)
returns uuid language plpgsql security definer set search_path='' as $$
declare
  s public.stocktake_sessions; l record; balance numeric; move_id uuid; value bigint;
  gains bigint:=0; losses bigint:=0; moves integer:=0; entry_id uuid; line_no integer:=1;
  today date:=(now() at time zone 'Asia/Bangkok')::date;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage inventory'; end if;
  perform private.require_module_action(p_org_id,'inventory','approve');
  -- The journal is a finance record, so it needs the finance approval the journal guard checks.
  perform private.require_module_action(p_org_id,'finance','approve');
  select * into s from public.stocktake_sessions where org_id=p_org_id and id=p_session_id for update;
  if not found then raise exception 'Stocktake unavailable'; end if;
  if s.status='posted' then return (select id from public.journal_entries where org_id=p_org_id and source_stocktake_id=s.id); end if;
  if s.status<>'review' then raise exception 'Submit the stocktake for review before posting'; end if;
  perform private.assert_finance_date_open(p_org_id,today);
  perform private.lock_stock_balances(p_org_id,
    array(select product_id from public.stocktake_lines where org_id=p_org_id and session_id=s.id and variance_quantity<>0),array[s.warehouse_id]);
  for l in select t.*,p.name as product_name from public.stocktake_lines t join public.products p on p.org_id=t.org_id and p.id=t.product_id
      where t.org_id=p_org_id and t.session_id=s.id and t.variance_quantity<>0 order by t.product_id loop
    select quantity into balance from public.stock_balances where org_id=p_org_id and product_id=l.product_id and warehouse_id=s.warehouse_id;
    if coalesce(balance,0)<=0 and l.variance_quantity>0 and l.unit_cost_satang is null then
      raise exception 'Unit cost required when raising stock from zero or below: %',l.product_name;
    end if;
    insert into public.stock_moves(org_id,product_id,warehouse_id,kind,quantity,unit_cost_satang,source_type,source_id,source_line_id,note,balance_after,average_cost_after)
      values(p_org_id,l.product_id,s.warehouse_id,case when l.variance_quantity>0 then 'adjustment_in'::public.stock_move_kind else 'adjustment_out'::public.stock_move_kind end,
        abs(l.variance_quantity),coalesce(l.unit_cost_satang,0),'adjustment',s.id,l.id,left('Stocktake '||s.number||' · '||l.reason_code||coalesce(' · '||l.note,''),2000),0,0)
      returning id,stock_value_satang into move_id,value;
    update public.stocktake_lines set posted_move_id=move_id where id=l.id;
    if l.variance_quantity>0 then gains:=gains+value; else losses:=losses+value; end if;
    moves:=moves+1;
  end loop;
  if gains>0 or losses>0 then
    if not exists(select 1 from public.gl_accounts where org_id=p_org_id and code='1160' and kind='asset')
      or not exists(select 1 from public.gl_accounts where org_id=p_org_id and code='5110' and kind='expense') then
      raise exception 'Configure the inventory 1160 and inventory count variance 5110 accounts before posting a stocktake';
    end if;
    insert into public.journal_entries(org_id,entry_date,memo,created_by,source_stocktake_id)
      values(p_org_id,today,'Stocktake '||s.number||' count variance',auth.uid(),s.id) returning id into entry_id;
    if gains>0 then
      insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
        values(p_org_id,entry_id,1,'1160',gains,0),(p_org_id,entry_id,2,'5110',0,gains);
      line_no:=3;
    end if;
    if losses>0 then
      insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
        values(p_org_id,entry_id,line_no,'5110',losses,0),(p_org_id,entry_id,line_no+1,'1160',0,losses);
    end if;
  end if;
  update public.stocktake_sessions set status='posted',posted_at=now(),posted_by=auth.uid(),gain_value_satang=gains,loss_value_satang=losses where id=s.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'stocktake',s.id,'stocktake_posted','Posted stocktake '||s.number||' variances',
      jsonb_build_object('number',s.number,'warehouseId',s.warehouse_id,'moves',moves,'gainSatang',gains,'lossSatang',losses,'entryId',entry_id,'entryDate',today));
  return entry_id;
end;
$$;

-- A single-product count would correct a balance the open stocktake is about to correct.
create or replace function public.adjust_stock(p_org_id uuid,p_product_id uuid,p_warehouse_id uuid,p_count numeric,p_reason text,p_key uuid,p_unit_cost_satang bigint default null)
returns uuid language plpgsql security definer set search_path='' as $$
declare qty numeric; delta numeric; result uuid; new_average numeric; open_stocktake text;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage inventory';end if;
  if p_key is null or p_count is null or p_count<0 or p_count='NaN'::numeric or p_count<>round(p_count,3) or p_count>999999999.999 or length(btrim(coalesce(p_reason,''))) not between 1 and 2000 then raise exception 'Valid count and reason required';end if;
  if p_unit_cost_satang is not null and p_unit_cost_satang not between 0 and 9007199254740991 then raise exception 'Invalid unit cost';end if;
  perform id from public.products where org_id=p_org_id and id=p_product_id and is_stockable for no key update;
  if not found then raise exception 'Stockable workspace product required';end if;
  if exists(select 1 from public.stock_counts where org_id=p_org_id and key=p_key) then
    if not exists(select 1 from public.stock_counts where org_id=p_org_id and key=p_key and product_id=p_product_id and warehouse_id=p_warehouse_id and quantity=p_count and reason=p_reason and unit_cost_satang is not distinct from p_unit_cost_satang) then raise exception 'Adjustment key conflict';end if;
    select id into result from public.stock_moves where org_id=p_org_id and source_type='adjustment' and source_id=p_key;
    return result;
  end if;
  select s.number into open_stocktake from public.stocktake_sessions s join public.stocktake_lines l on l.org_id=s.org_id and l.session_id=s.id
    where s.org_id=p_org_id and s.warehouse_id=p_warehouse_id and s.status in ('counting','review') and l.product_id=p_product_id;
  if found then raise exception 'Stocktake % is counting this product in this warehouse; record the count there',open_stocktake;end if;
  perform private.lock_stock_balances(p_org_id,array[p_product_id],array[p_warehouse_id]);
  if not exists(select 1 from public.warehouses where org_id=p_org_id and id=p_warehouse_id and active) then raise exception 'Active workspace warehouse required';end if;
  select quantity into qty from public.stock_on_hand where org_id=p_org_id and product_id=p_product_id and warehouse_id=p_warehouse_id;
  qty:=coalesce(qty,0);delta:=p_count-qty;
  if qty<=0 and delta>0 and p_unit_cost_satang is null then raise exception 'Unit cost required when raising stock from zero or below';end if;
  insert into public.stock_counts(org_id,key,product_id,warehouse_id,quantity,reason,unit_cost_satang) values(p_org_id,p_key,p_product_id,p_warehouse_id,p_count,p_reason,p_unit_cost_satang);
  if delta=0 then return null;end if;
  insert into public.stock_moves(org_id,product_id,warehouse_id,kind,quantity,unit_cost_satang,source_type,source_id,note,balance_after,average_cost_after)
    values(p_org_id,p_product_id,p_warehouse_id,case when delta>0 then 'adjustment_in'::public.stock_move_kind else 'adjustment_out'::public.stock_move_kind end,abs(delta),coalesce(p_unit_cost_satang,0),'adjustment',p_key,p_reason,0,0) returning id,average_cost_after into result,new_average;
  update public.products set cost_satang=round(new_average) where org_id=p_org_id and id=p_product_id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'product',p_product_id,'stock_adjusted','Inventory counted',jsonb_build_object('warehouseId',p_warehouse_id,'count',p_count,'reason',p_reason,'unitCostSatang',p_unit_cost_satang));
  return result;
end;
$$;

revoke all on function public.start_stocktake(uuid,uuid,text,uuid[],text),public.record_stocktake_count(uuid,uuid,uuid,numeric,text,text,bigint),
  public.transition_stocktake(uuid,uuid,text),public.post_stocktake(uuid,uuid) from public,anon,service_role;
grant execute on function public.start_stocktake(uuid,uuid,text,uuid[],text),public.record_stocktake_count(uuid,uuid,uuid,numeric,text,text,bigint),
  public.transition_stocktake(uuid,uuid,text),public.post_stocktake(uuid,uuid) to authenticated;
