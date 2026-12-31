create table public.fixed_assets (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  code text not null check (length(btrim(code)) between 1 and 40 and code = btrim(code)),
  name text not null check (length(btrim(name)) between 1 and 120 and name = btrim(name)),
  category text not null check (length(btrim(category)) between 1 and 80 and category = btrim(category)),
  location text not null check (length(location) <= 120),
  cost_satang bigint not null check (cost_satang between 1 and 4503599627370495),
  salvage_satang bigint not null check (salvage_satang between 0 and cost_satang),
  acquired_on date not null check (acquired_on between '1900-01-01' and '8999-12-31'),
  useful_life_months integer not null check (useful_life_months between 1 and 1200),
  method text not null check (method in ('straight_line', 'declining_balance')),
  disposed_on date,
  disposal_proceeds_satang bigint check (disposal_proceeds_satang between 0 and 4503599627370495),
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  unique (org_id, id),
  unique (org_id, code),
  check ((disposed_on is null) = (disposal_proceeds_satang is null)),
  check (disposed_on is null or (isfinite(disposed_on) and disposed_on >= acquired_on))
);

create table public.fixed_asset_postings (
  org_id uuid not null,
  asset_id uuid not null,
  kind text not null check (kind in ('depreciation', 'disposal')),
  period date not null check (isfinite(period) and extract(day from period) = 1),
  amount_satang bigint not null check (amount_satang between 0 and 4503599627370495),
  journal_entry_id uuid,
  created_at timestamptz not null default now(),
  primary key (asset_id, kind, period),
  foreign key (org_id, asset_id) references public.fixed_assets(org_id, id) on delete cascade,
  foreign key (org_id, journal_entry_id) references public.journal_entries(org_id, id),
  check (kind = 'depreciation' or journal_entry_id is not null),
  check (kind <> 'depreciation' or (amount_satang = 0) = (journal_entry_id is null))
);
create unique index fixed_asset_one_disposal on public.fixed_asset_postings(asset_id) where kind = 'disposal';
create index fixed_asset_postings_org on public.fixed_asset_postings(org_id, period);
alter table public.fixed_assets enable row level security;
alter table public.fixed_assets force row level security;
alter table public.fixed_asset_postings enable row level security;
alter table public.fixed_asset_postings force row level security;
revoke all on public.fixed_assets, public.fixed_asset_postings from public, anon, authenticated, service_role;
grant select on public.fixed_assets, public.fixed_asset_postings to authenticated;
create policy finance_read on public.fixed_assets for select to authenticated using (private.is_org_finance(org_id));
create policy finance_read on public.fixed_asset_postings for select to authenticated using (private.is_org_finance(org_id));
create trigger fixed_asset_postings_immutable before update on public.fixed_asset_postings
  for each row execute function private.block_journal_change();

create function private.asset_schedule(p_cost bigint, p_salvage bigint, p_life integer, p_method text, p_acquired date)
returns table(period date, depreciation_satang bigint, accumulated_satang bigint, book_satang bigint)
language plpgsql immutable set search_path = '' as $$
declare
  i integer;
  charge bigint;
  accumulated bigint := 0;
begin
  if p_cost is null or p_cost not between 1 and 4503599627370495 or p_salvage is null
    or p_salvage < 0 or p_salvage > p_cost or p_life is null or p_life not between 1 and 1200
    or p_method is null or p_method not in ('straight_line', 'declining_balance')
    or p_acquired is null or p_acquired not between '1900-01-01' and '8999-12-31' then
    raise exception 'Invalid asset terms.';
  end if;
  for i in 1..p_life loop
    if p_method = 'straight_line' then
      charge := round((p_cost - p_salvage)::numeric * i / p_life)::bigint - accumulated;
    elsif i = p_life then
      charge := p_cost - p_salvage - accumulated;
    else
      charge := least(p_cost - p_salvage - accumulated, round((p_cost - accumulated)::numeric * 2 / p_life)::bigint);
    end if;
    accumulated := accumulated + charge;
    period := (date_trunc('month', p_acquired) + (i - 1) * interval '1 month')::date;
    depreciation_satang := charge;
    accumulated_satang := accumulated;
    book_satang := p_cost - accumulated;
    return next;
  end loop;
end;
$$;
revoke all on function private.asset_schedule(bigint,bigint,integer,text,date) from public, anon, authenticated, service_role;

create function public.fixed_asset_schedule(p_org_id uuid, p_asset_id uuid)
returns table(period date, depreciation_satang bigint, accumulated_satang bigint, book_satang bigint)
language plpgsql stable security definer set search_path = '' as $$
declare a public.fixed_assets;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance access required.'; end if;
  select * into strict a from public.fixed_assets where org_id = p_org_id and id = p_asset_id;
  return query select s.* from private.asset_schedule(a.cost_satang,a.salvage_satang,a.useful_life_months,a.method,a.acquired_on) s;
end;
$$;

create function public.register_fixed_asset(p_org_id uuid, p_asset jsonb)
returns uuid language plpgsql security definer set search_path = '' as $$
declare result uuid;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance access required.'; end if;
  perform 1 from public.organizations where id = p_org_id for update;
  insert into public.fixed_assets(org_id,code,name,category,location,cost_satang,salvage_satang,acquired_on,useful_life_months,method,created_by)
  values (p_org_id,btrim(p_asset->>'code'),btrim(p_asset->>'name'),btrim(p_asset->>'category'),
    btrim(p_asset->>'location'),(p_asset->>'cost_satang')::bigint,(p_asset->>'salvage_satang')::bigint,
    (p_asset->>'acquired_on')::date,(p_asset->>'useful_life_months')::integer,p_asset->>'method',auth.uid()) returning id into result;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'fixed_asset',result,'fixed_asset_registered','Registered fixed asset');
  return result;
end;
$$;

create function public.run_asset_depreciation(p_org_id uuid, p_period date)
returns integer language plpgsql security definer set search_path = '' as $$
declare
  a public.fixed_assets;
  s record;
  current_lock date;
  period_end date;
  entry_id uuid;
  posted integer := 0;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance access required.'; end if;
  if p_period is null or not isfinite(p_period) or extract(day from p_period) <> 1 then raise exception 'Select the first day of a month.'; end if;
  perform 1 from public.organizations where id = p_org_id for update;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id for update;
  period_end := (p_period + interval '1 month - 1 day')::date;
  if current_lock is null or not isfinite(current_lock) or period_end > current_lock then raise exception 'Post a journal only into a closed period.'; end if;
  for a in select * from public.fixed_assets where org_id = p_org_id order by id for update loop
    if a.disposed_on is not null and a.disposed_on < p_period + interval '1 month' then continue; end if;
    if exists(select 1 from public.fixed_asset_postings where asset_id = a.id and kind = 'depreciation' and period = p_period) then continue; end if;
    if exists (
      select 1 from private.asset_schedule(a.cost_satang,a.salvage_satang,a.useful_life_months,a.method,a.acquired_on) schedule
      where schedule.period < p_period and not exists (
        select 1 from public.fixed_asset_postings p where p.asset_id = a.id and p.kind = 'depreciation' and p.period = schedule.period
      )
    ) then raise exception 'Run earlier depreciation months first.'; end if;
    select * into s from private.asset_schedule(a.cost_satang,a.salvage_satang,a.useful_life_months,a.method,a.acquired_on) where period = p_period;
    if not found then continue; end if;
    entry_id := null;
    if s.depreciation_satang > 0 then
      entry_id := public.post_draft_journal(p_org_id,period_end,'Asset depreciation ' || a.code || ' ' || p_period::text,
        jsonb_build_array(
          jsonb_build_object('accountCode','6200','debitSatang',s.depreciation_satang,'creditSatang',0),
          jsonb_build_object('accountCode','1290','debitSatang',0,'creditSatang',s.depreciation_satang)));
    end if;
    insert into public.fixed_asset_postings(org_id,asset_id,kind,period,amount_satang,journal_entry_id)
      values(p_org_id,a.id,'depreciation',p_period,s.depreciation_satang,entry_id);
    posted := posted + 1;
  end loop;
  return posted;
end;
$$;

create function public.dispose_fixed_asset(p_org_id uuid, p_asset_id uuid, p_date date, p_proceeds bigint)
returns uuid language plpgsql security definer set search_path = '' as $$
declare
  a public.fixed_assets;
  current_lock date;
  accumulated bigint;
  book bigint;
  entry_id uuid;
  lines jsonb := '[]'::jsonb;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance access required.'; end if;
  perform 1 from public.organizations where id = p_org_id for update;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id for update;
  select * into strict a from public.fixed_assets where org_id = p_org_id and id = p_asset_id for update;
  if p_date is null or not isfinite(p_date) or p_date < a.acquired_on or p_proceeds is null or p_proceeds not between 0 and 4503599627370495 then raise exception 'Invalid disposal terms.'; end if;
  if a.disposed_on is not null then
    if a.disposed_on = p_date and a.disposal_proceeds_satang = p_proceeds then
      return (select journal_entry_id from public.fixed_asset_postings where asset_id = a.id and kind = 'disposal');
    end if;
    raise exception 'Asset already disposed.';
  end if;
  if current_lock is null or not isfinite(current_lock) or p_date > current_lock then raise exception 'Post a journal only into a closed period.'; end if;
  if exists(select 1 from public.fixed_asset_postings where asset_id = a.id and kind = 'depreciation' and period >= date_trunc('month',p_date)::date) then
    raise exception 'Dispose before running depreciation for the disposal month.';
  end if;
  if exists (
    select 1 from private.asset_schedule(a.cost_satang,a.salvage_satang,a.useful_life_months,a.method,a.acquired_on) schedule
    where schedule.period < date_trunc('month',p_date)::date and not exists (
      select 1 from public.fixed_asset_postings p where p.asset_id = a.id and p.kind = 'depreciation' and p.period = schedule.period
    )
  ) then raise exception 'Run earlier depreciation months first.'; end if;
  select coalesce(sum(amount_satang),0) into accumulated from public.fixed_asset_postings where asset_id = a.id and kind = 'depreciation';
  book := a.cost_satang - accumulated;
  if p_proceeds > 0 then lines := lines || jsonb_build_object('accountCode','1120','debitSatang',p_proceeds,'creditSatang',0); end if;
  if accumulated > 0 then lines := lines || jsonb_build_object('accountCode','1290','debitSatang',accumulated,'creditSatang',0); end if;
  if book > p_proceeds then lines := lines || jsonb_build_object('accountCode','6201','debitSatang',book-p_proceeds,'creditSatang',0); end if;
  lines := lines || jsonb_build_object('accountCode','1210','debitSatang',0,'creditSatang',a.cost_satang);
  if p_proceeds > book then lines := lines || jsonb_build_object('accountCode','4200','debitSatang',0,'creditSatang',p_proceeds-book); end if;
  entry_id := public.post_draft_journal(p_org_id,p_date,'Asset disposal ' || a.code,lines);
  insert into public.fixed_asset_postings(org_id,asset_id,kind,period,amount_satang,journal_entry_id)
    values(p_org_id,a.id,'disposal',date_trunc('month',p_date)::date,p_proceeds,entry_id);
  update public.fixed_assets set disposed_on = p_date, disposal_proceeds_satang = p_proceeds where id = a.id;
  return entry_id;
end;
$$;

revoke all on function public.register_fixed_asset(uuid,jsonb), public.fixed_asset_schedule(uuid,uuid),
  public.run_asset_depreciation(uuid,date), public.dispose_fixed_asset(uuid,uuid,date,bigint) from public, anon, service_role;
grant execute on function public.register_fixed_asset(uuid,jsonb), public.fixed_asset_schedule(uuid,uuid),
  public.run_asset_depreciation(uuid,date), public.dispose_fixed_asset(uuid,uuid,date,bigint) to authenticated;

insert into public.gl_accounts(org_id,code,name_th,name_en,kind)
select distinct existing.org_id, v.* from public.gl_accounts existing cross join (values
    ('1210','สินทรัพย์ถาวร','Fixed assets','asset'),
    ('1290','ค่าเสื่อมราคาสะสม','Accumulated depreciation','asset'),
    ('4200','กำไรจากการจำหน่ายสินทรัพย์','Gain on asset disposal','income'),
    ('6200','ค่าเสื่อมราคา','Depreciation expense','expense'),
    ('6201','ขาดทุนจากการจำหน่ายสินทรัพย์','Loss on asset disposal','expense')
) as v(code,name_th,name_en,kind) on conflict (org_id,code) do nothing;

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
end;
$$;


create index fixed_assets_creator_idx on public.fixed_assets(created_by);
create index fixed_asset_postings_asset_idx on public.fixed_asset_postings(org_id,asset_id);
create index fixed_asset_postings_journal_idx on public.fixed_asset_postings(org_id,journal_entry_id);

create or replace function public.post_draft_journal(p_org_id uuid, p_entry_date date, p_memo text, p_lines jsonb)
returns uuid
language plpgsql
security definer
set search_path = ''
as $$
declare
  current_lock date;
  memo text;
  count_lines integer;
  elem jsonb;
  i integer;
  v_account_code text;
  debit_text text;
  credit_text text;
  debit bigint;
  credit bigint;
  debits bigint := 0;
  credits bigint := 0;
  entry_id uuid;
  actor text;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can post a draft journal';
  end if;
  if p_entry_date is null or not isfinite(p_entry_date) then
    raise exception 'Enter a journal date.';
  end if;
  select lock_date into current_lock from public.org_settings where org_id = p_org_id;
  if current_lock is null or not isfinite(current_lock) or p_entry_date > current_lock then
    raise exception 'Post a journal only into a closed period.';
  end if;
  memo := btrim(p_memo);
  if memo is null or length(memo) < 1 or length(memo) > 200 then
    raise exception 'Enter a journal memo.';
  end if;
  if p_lines is null or jsonb_typeof(p_lines) is distinct from 'array' then
    raise exception 'A journal needs 2 to 20 lines.';
  end if;
  count_lines := jsonb_array_length(p_lines);
  if count_lines < 2 or count_lines > 20 then
    raise exception 'A journal needs 2 to 20 lines.';
  end if;

  for i in 0 .. count_lines - 1 loop
    elem := p_lines->i;
    if jsonb_typeof(elem) is distinct from 'object' then
      raise exception 'Journal line account is not on the chart.';
    end if;
    v_account_code := elem->>'accountCode';
    if v_account_code is null or v_account_code !~ '^[0-9]{4}$' or not exists (
      select 1 from public.gl_accounts where org_id = p_org_id and gl_accounts.code = v_account_code
    ) then
      raise exception 'Journal line account is not on the chart.';
    end if;
    debit_text := elem->>'debitSatang';
    credit_text := elem->>'creditSatang';
    if debit_text is null or credit_text is null or debit_text !~ '^[0-9]+$' or credit_text !~ '^[0-9]+$' then
      raise exception 'Journal line amount must be integer satang.';
    end if;
    begin
      debit := debit_text::bigint;
      credit := credit_text::bigint;
    exception when others then
      raise exception 'Journal line amount must be integer satang.';
    end;
    if debit > 9007199254740991 or credit > 9007199254740991 then
      raise exception 'Journal line amount must be integer satang.';
    end if;
    if debit > 0 and credit > 0 then
      raise exception 'A journal line is debit or credit, not both.';
    end if;
    if debit = 0 and credit = 0 then
      raise exception 'A journal line needs an amount.';
    end if;
    if debits > 9007199254740991 - debit or credits > 9007199254740991 - credit then
      raise exception 'Journal line amount must be integer satang.';
    end if;
    debits := debits + debit;
    credits := credits + credit;
  end loop;

  if debits is distinct from credits or debits <= 0 then
    raise exception 'Journal debits and credits do not balance.';
  end if;

  insert into public.journal_entries(org_id, entry_date, memo, created_by)
    values (p_org_id, p_entry_date, memo, auth.uid())
    returning id into entry_id;

  for i in 0 .. count_lines - 1 loop
    elem := p_lines->i;
    insert into public.journal_lines(org_id, entry_id, line_no, account_code, debit_satang, credit_satang)
      values (
        p_org_id,
        entry_id,
        i + 1,
        elem->>'accountCode',
        (elem->>'debitSatang')::bigint,
        (elem->>'creditSatang')::bigint
      );
  end loop;

  select nullif(lower(btrim(u.email)), '') into actor from auth.users u where u.id = (select auth.uid());
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
    values (
      p_org_id,
      auth.uid(),
      actor,
      'journal',
      entry_id,
      'journal_draft_posted',
      'Posted a draft journal on ' || p_entry_date::text || ' for ' || debits::text || ' satang. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
      jsonb_build_object(
        'entryId', entry_id::text,
        'entryDate', p_entry_date::text,
        'debitSatang', debits,
        'lineCount', count_lines,
        'kind', 'operational_journal',
        'filing', false
      )
    );
  return entry_id;
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r'
  and c.relname in ('fixed_assets','fixed_asset_postings')
on conflict do nothing;
