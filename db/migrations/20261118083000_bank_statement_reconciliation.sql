alter table public.bank_accounts add column reference_mode text not null default 'exact' check(reference_mode in ('exact','normalized'));
alter table public.bank_statements add column reference_mode text not null default 'exact' check(reference_mode in ('exact','normalized'));
alter table public.bank_lines add column reconciled_at timestamptz;
alter table public.bank_lines add constraint bank_lines_org_id_id_key unique(org_id,id);

create table public.bank_line_allocations (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id),
  line_id uuid not null,
  payment_id uuid,
  vendor_run_id uuid,
  amount_satang bigint not null check(amount_satang<>0 and abs(amount_satang::numeric)<=9007199254740991),
  foreign key(org_id,line_id) references public.bank_lines(org_id,id),
  foreign key(org_id,payment_id) references public.payments(org_id,id),
  foreign key(org_id,vendor_run_id) references public.vendor_payment_runs(org_id,id),
  check((payment_id is not null and vendor_run_id is null and amount_satang>0)
     or (payment_id is null and vendor_run_id is not null and amount_satang<0)),
  unique(org_id,payment_id), unique(org_id,vendor_run_id)
);
create index bank_line_allocations_line_idx on public.bank_line_allocations(org_id,line_id);
alter table public.bank_line_allocations enable row level security;
alter table public.bank_line_allocations force row level security;
revoke all on public.bank_line_allocations from public,anon,authenticated;
grant select on public.bank_line_allocations to authenticated;
create policy finance_read on public.bank_line_allocations for select to authenticated using(private.is_org_finance(org_id));
insert into public.bank_line_allocations(org_id,line_id,payment_id,amount_satang)
  select org_id,id,matched_payment_id,amount_satang from public.bank_lines where matched_payment_id is not null;
update public.bank_lines set reconciled_at=created_at where matched_payment_id is not null;

create function private.sync_bank_receipt_allocation() returns trigger
language plpgsql security definer set search_path='' as $$
begin
  if new.matched_payment_id is not null then
    if exists(select 1 from public.bank_line_allocations a where a.org_id=new.org_id and a.payment_id=new.matched_payment_id and a.line_id<>new.id) then raise exception 'Target is already matched'; end if;
    insert into public.bank_line_allocations(org_id,line_id,payment_id,amount_satang)
      values(new.org_id,new.id,new.matched_payment_id,new.amount_satang)
      on conflict(org_id,payment_id) do nothing;
  end if;
  return new;
end;
$$;
create trigger bank_receipt_allocation after insert or update of matched_payment_id on public.bank_lines
  for each row execute function private.sync_bank_receipt_allocation();

create function private.bank_reference(value text, mode text) returns text
language sql immutable set search_path='' as $$
  select case when mode='normalized' then translate(regexp_replace(btrim(coalesce(value,'')), '[ -]+', '', 'g'),'abcdefghijklmnopqrstuvwxyz','ABCDEFGHIJKLMNOPQRSTUVWXYZ') else btrim(coalesce(value,'')) end;
$$;
create view private.bank_match_targets as
  select p.org_id,'receipt'::text as kind,p.id,p.amount_satang,p.verification_reference as reference,
    (p.paid_at at time zone 'Asia/Bangkok')::date as paid_on
  from public.payments p where p.verification_state='verified' and p.reversal_of is null and p.amount_satang>0 and isfinite(p.paid_at)
    and not exists(select 1 from public.payments r where r.org_id=p.org_id and r.reversal_of=p.id)
  union all
  select org_id,'vendor_run',id,-net_satang,run_no,paid_on from public.vendor_payment_runs where net_satang>0;
revoke all on private.bank_match_targets from public,anon,authenticated,service_role;

create function public.save_bank_matching_rule(p_org_id uuid,p_account_id uuid,p_date_window_days int,p_reference_mode text)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_finance(p_org_id) or not private.has_any_module(p_org_id,array['finance']) then raise exception 'Finance permission required' using errcode='42501'; end if;
  if p_date_window_days is null or p_date_window_days not between 0 and 31 or p_reference_mode is null or p_reference_mode not in ('exact','normalized') then raise exception 'Invalid matching rule'; end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text,300));
  update public.bank_accounts set date_window_days=p_date_window_days,reference_mode=p_reference_mode where org_id=p_org_id and id=p_account_id;
  if not found then raise exception 'Bank account not found'; end if;
end;
$$;
create function public.import_bank_statement_with_rules(p_org_id uuid, p_account_label text, p_name text, p_date_window_days int, p_lines jsonb, p_reference_mode text)
returns uuid language plpgsql security definer set search_path='' as $$
declare account uuid; statement uuid; v_digest text; item jsonb;
begin
  if p_reference_mode is null or p_reference_mode not in ('exact','normalized') then raise exception 'Invalid reference rule'; end if;
  if not private.is_org_finance(p_org_id) or not private.has_any_module(p_org_id,array['finance']) then raise exception 'Finance permission required' using errcode='42501'; end if;
  if p_account_label is null or char_length(btrim(p_account_label)) not between 1 and 100
    or p_name is null or char_length(btrim(p_name)) not between 1 and 100
    or p_date_window_days is null or p_date_window_days not between 0 and 31 then
    raise exception 'Invalid statement settings';
  end if;
  if p_lines is null or jsonb_typeof(p_lines)<>'array' then raise exception 'Statement lines must be an array'; end if;
  if jsonb_array_length(p_lines) not between 1 and 1000 or octet_length(p_lines::text)>512000 then raise exception 'Supply 1 to 1000 bounded statement lines'; end if;
  for item in select value from jsonb_array_elements(p_lines) loop
    if jsonb_typeof(item)<>'object'
      or jsonb_typeof(item->'booked_on') is distinct from 'string'
      or (item->>'booked_on') !~ '^\d{4}-\d{2}-\d{2}$'
      or not isfinite((item->>'booked_on')::date)
      or jsonb_typeof(item->'amount_satang') is distinct from 'number'
      or (item->>'amount_satang') !~ '^-?[0-9]+$'
      or (item->>'amount_satang')::numeric=0
      or abs((item->>'amount_satang')::numeric)>9007199254740991
      or jsonb_typeof(item->'reference') is distinct from 'string'
      or char_length(btrim(item->>'reference')) not between 1 and 200
      or (item->>'reference') ~ '[[:cntrl:]]' then
      raise exception 'Invalid statement line';
    end if;
  end loop;
  if (select sum(abs((value->>'amount_satang')::numeric)) from jsonb_array_elements(p_lines))>9007199254740991 then
    raise exception 'Statement total exceeds safe satang bounds';
  end if;
  -- Serialize imports and manual matches in this workspace so competing statements never guess.
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text, 300));
  insert into public.bank_accounts(org_id,label,date_window_days,reference_mode)
    values(p_org_id,btrim(p_account_label),p_date_window_days,p_reference_mode)
    on conflict (org_id,label) do update set date_window_days=excluded.date_window_days, reference_mode=excluded.reference_mode
    returning id into account;
  select encode(sha256(convert_to(jsonb_agg(jsonb_build_array(entry.value->>'booked_on',(entry.value->>'amount_satang')::bigint,btrim(entry.value->>'reference'))
    order by entry.value->>'booked_on',(entry.value->>'amount_satang')::bigint,btrim(entry.value->>'reference') collate "C")::text,'UTF8')),'hex') into v_digest
    from jsonb_array_elements(p_lines) entry;
  select id into statement from public.bank_statements where org_id=p_org_id and account_id=account and bank_statements.fingerprint=v_digest;
  if found then return statement; end if;
  insert into public.bank_statements(org_id,account_id,name,fingerprint,date_window_days,reference_mode)
    values(p_org_id,account,btrim(p_name),v_digest,p_date_window_days,p_reference_mode) returning id into statement;
  insert into public.bank_lines(org_id,statement_id,booked_on,amount_satang,reference)
    select p_org_id,statement,(value->>'booked_on')::date,(value->>'amount_satang')::bigint,btrim(value->>'reference') from jsonb_array_elements(p_lines);
  perform p.id from public.payments p where p.org_id=p_org_id
    and exists(select 1 from public.bank_lines l where l.org_id=p_org_id and l.statement_id=statement and l.amount_satang=p.amount_satang)
    order by p.id for update;
  with candidates as (
    select line.id as line_id, target.kind, target.id as target_id, target.amount_satang,
      count(*) over (partition by line.id) as target_count,
      count(*) over (partition by target.kind,target.id) as line_count
    from public.bank_lines line join private.bank_match_targets target on target.org_id=line.org_id
      and target.amount_satang=line.amount_satang
      and private.bank_reference(line.reference,p_reference_mode)<>''
      and private.bank_reference(target.reference,p_reference_mode)=private.bank_reference(line.reference,p_reference_mode)
      and abs(target.paid_on-line.booked_on)<=p_date_window_days
    where line.org_id=p_org_id and line.statement_id=statement
      and not exists(select 1 from public.bank_line_allocations a where a.org_id=p_org_id
        and (a.payment_id=target.id or a.vendor_run_id=target.id))
  )
  insert into public.bank_line_allocations(org_id,line_id,payment_id,vendor_run_id,amount_satang)
    select p_org_id,c.line_id,case when c.kind='receipt' then c.target_id end,
      case when c.kind='vendor_run' then c.target_id end,c.amount_satang
    from candidates c where c.target_count=1 and c.line_count=1;
  update public.bank_lines line set reconciled_at=now(),close_note=null,
    matched_payment_id=a.payment_id
    from public.bank_line_allocations a where a.org_id=p_org_id and a.line_id=line.id and line.statement_id=statement;
  return statement;
end;
$$;

create or replace function public.import_bank_statement(p_org_id uuid,p_account_label text,p_name text,p_date_window_days int,p_lines jsonb)
returns uuid language sql security invoker set search_path='' as $$
  select public.import_bank_statement_with_rules(p_org_id,p_account_label,p_name,p_date_window_days,p_lines,'exact');
$$;

create function public.reconcile_bank_line(p_org_id uuid,p_line_id uuid,p_targets jsonb)
returns void language plpgsql security definer set search_path='' as $$
declare line public.bank_lines; target record; item jsonb; total numeric:=0; days int; n int:=0;
begin
  if not private.is_org_finance(p_org_id) or not private.has_any_module(p_org_id,array['finance']) then raise exception 'Finance permission required' using errcode='42501'; end if;
  if p_targets is null or jsonb_typeof(p_targets)<>'array' then raise exception 'Select 1 to 100 targets'; end if;
  if jsonb_array_length(p_targets) not between 1 and 100 or octet_length(p_targets::text)>20000 then raise exception 'Select 1 to 100 targets'; end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text,300));
  select * into line from public.bank_lines where org_id=p_org_id and id=p_line_id for update;
  if not found then raise exception 'Bank line not found'; end if;
  if line.reconciled_at is not null or line.matched_payment_id is not null then raise exception 'Bank line is already matched'; end if;
  select date_window_days into days from public.bank_statements where org_id=p_org_id and id=line.statement_id;

  for item in select value from jsonb_array_elements(p_targets) loop
    if jsonb_typeof(item)<>'object' or item->>'kind' is null or item->>'kind' not in ('receipt','vendor_run') or item->>'id' is null then raise exception 'Invalid matching target'; end if;
    if item->>'kind'='receipt' then
      perform id from public.payments where org_id=p_org_id and id=(item->>'id')::uuid for update;
    end if;
    select * into target from private.bank_match_targets t where t.org_id=p_org_id and t.kind=item->>'kind' and t.id=(item->>'id')::uuid;
    if not found then raise exception 'Available verified receipt or vendor payment run required'; end if;
    if sign(target.amount_satang)<>sign(line.amount_satang) or (days is not null and abs(target.paid_on-line.booked_on)>days) then raise exception 'Target direction or date does not match this bank line'; end if;
    if exists(select 1 from public.bank_line_allocations a where a.org_id=p_org_id and (a.payment_id=target.id or a.vendor_run_id=target.id)) then raise exception 'Target is already matched'; end if;
    insert into public.bank_line_allocations(org_id,line_id,payment_id,vendor_run_id,amount_satang)
      values(p_org_id,p_line_id,case when target.kind='receipt' then target.id end,case when target.kind='vendor_run' then target.id end,target.amount_satang);
    total:=total+target.amount_satang; n:=n+1;
  end loop;
  if total<>line.amount_satang then raise exception 'Selected amounts must equal the bank line exactly'; end if;
  update public.bank_lines set reconciled_at=now(),close_note=null,
    matched_payment_id=case when n=1 then (select payment_id from public.bank_line_allocations where org_id=p_org_id and line_id=p_line_id) end
    where org_id=p_org_id and id=p_line_id;
end;
$$;

create or replace function public.match_bank_line(p_org_id uuid,p_line_id uuid,p_payment_id uuid)
returns void language plpgsql security definer set search_path='' as $$
declare line public.bank_lines; payment public.payments; mode text; days int;
begin
  if not private.is_org_finance(p_org_id) or not private.has_any_module(p_org_id,array['finance']) then raise exception 'Finance permission required' using errcode='42501'; end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text,300));
  select * into line from public.bank_lines where org_id=p_org_id and id=p_line_id for update;
  if not found then raise exception 'Bank line not found'; end if;
  if line.reconciled_at is not null or line.matched_payment_id is not null then raise exception 'Bank line is already matched'; end if;
  select * into payment from public.payments where org_id=p_org_id and id=p_payment_id;
  if not found or payment.verification_state<>'verified' or payment.reversal_of is not null or not isfinite(payment.paid_at)
    or exists(select 1 from public.payments r where r.org_id=p_org_id and r.reversal_of=p_payment_id) then raise exception 'Verified receipt required'; end if;
  select s.reference_mode,s.date_window_days into mode,days from public.bank_statements s where s.org_id=p_org_id and s.id=line.statement_id;
  if payment.amount_satang<>line.amount_satang or private.bank_reference(payment.verification_reference,coalesce(mode,'exact'))<>private.bank_reference(line.reference,coalesce(mode,'exact'))
    or (days is not null and abs((payment.paid_at at time zone 'Asia/Bangkok')::date-line.booked_on)>days) then raise exception 'Receipt does not match this bank line'; end if;
  if exists(select 1 from public.bank_line_allocations a where a.org_id=p_org_id and a.payment_id=p_payment_id) then raise exception 'Receipt is already matched or ambiguous'; end if;
  perform public.reconcile_bank_line(p_org_id,p_line_id,jsonb_build_array(jsonb_build_object('kind','receipt','id',p_payment_id)));
end;
$$;

create or replace function public.note_bank_line(p_org_id uuid,p_line_id uuid,p_note text)
returns void language plpgsql security definer set search_path='' as $$
declare line public.bank_lines; note text;
begin
  if not private.is_org_finance(p_org_id) or not private.has_any_module(p_org_id,array['finance']) then raise exception 'Finance permission required' using errcode='42501'; end if;
  select * into line from public.bank_lines where org_id=p_org_id and id=p_line_id for update;
  if not found then raise exception 'Bank line not found'; end if;
  if line.reconciled_at is not null or line.matched_payment_id is not null then raise exception 'Matched bank line does not take a close note'; end if;
  note:=nullif(btrim(coalesce(p_note,'')),'');
  if char_length(note)>200 then raise exception 'Close note is too long'; end if;
  update public.bank_lines set close_note=note where org_id=p_org_id and id=p_line_id;
end;
$$;
revoke all on function public.import_bank_statement_with_rules(uuid,text,text,int,jsonb,text),public.save_bank_matching_rule(uuid,uuid,int,text),public.reconcile_bank_line(uuid,uuid,jsonb) from public,anon,service_role;
grant execute on function public.import_bank_statement_with_rules(uuid,text,text,int,jsonb,text),public.save_bank_matching_rule(uuid,uuid,int,text),public.reconcile_bank_line(uuid,uuid,jsonb) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'internal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and (c.relname='bank_line_allocations'
  or (c.relname in ('bank_accounts','bank_statements') and a.attname='reference_mode')
  or (c.relname='bank_lines' and a.attname='reconciled_at')) on conflict do nothing;
