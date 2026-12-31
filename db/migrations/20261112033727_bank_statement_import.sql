create table public.bank_accounts (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id),
  label text not null check (label = btrim(label) and char_length(label) between 1 and 100),
  date_window_days int not null default 3 check (date_window_days between 0 and 31),
  unique (org_id, id),
  unique (org_id, label)
);

create table public.bank_statements (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id),
  account_id uuid not null,
  name text not null check (char_length(btrim(name)) between 1 and 100),
  fingerprint text not null,
  date_window_days int not null check (date_window_days between 0 and 31),
  created_at timestamptz not null default now(),
  foreign key (org_id, account_id) references public.bank_accounts(org_id, id),
  unique (org_id, id),
  unique (org_id, account_id, fingerprint)
);
create index bank_statements_account_idx on public.bank_statements(org_id, account_id);
alter table public.bank_lines add column statement_id uuid;
alter table public.bank_lines add constraint bank_lines_statement_tenant
  foreign key (org_id, statement_id) references public.bank_statements(org_id, id);
create index bank_lines_statement_idx on public.bank_lines(org_id, statement_id);

alter table public.bank_accounts enable row level security;
alter table public.bank_accounts force row level security;
alter table public.bank_statements enable row level security;
alter table public.bank_statements force row level security;
revoke all on public.bank_accounts, public.bank_statements from public, anon, authenticated;
grant select on public.bank_accounts, public.bank_statements to authenticated;
create policy tenant_read on public.bank_accounts for select to authenticated using (private.is_org_finance(org_id));
create policy tenant_read on public.bank_statements for select to authenticated using (private.is_org_finance(org_id));

create function public.import_bank_statement(p_org_id uuid, p_account_label text, p_name text, p_date_window_days int, p_lines jsonb)
returns uuid language plpgsql security definer set search_path='' as $$
declare account uuid; statement uuid; v_digest text; item jsonb;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance permission required' using errcode='42501'; end if;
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
  insert into public.bank_accounts(org_id,label,date_window_days)
    values(p_org_id,btrim(p_account_label),p_date_window_days)
    on conflict (org_id,label) do update set date_window_days=excluded.date_window_days
    returning id into account;
  select encode(sha256(convert_to(jsonb_agg(jsonb_build_array(entry.value->>'booked_on',(entry.value->>'amount_satang')::bigint,btrim(entry.value->>'reference'))
    order by entry.value->>'booked_on',(entry.value->>'amount_satang')::bigint,btrim(entry.value->>'reference') collate "C")::text,'UTF8')),'hex') into v_digest
    from jsonb_array_elements(p_lines) entry;
  select id into statement from public.bank_statements where org_id=p_org_id and account_id=account and bank_statements.fingerprint=v_digest;
  if found then return statement; end if;
  insert into public.bank_statements(org_id,account_id,name,fingerprint,date_window_days)
    values(p_org_id,account,btrim(p_name),v_digest,p_date_window_days) returning id into statement;
  insert into public.bank_lines(org_id,statement_id,booked_on,amount_satang,reference)
    select p_org_id,statement,(value->>'booked_on')::date,(value->>'amount_satang')::bigint,btrim(value->>'reference') from jsonb_array_elements(p_lines);
  with candidates as (
    select line.id as line_id, payment.id as payment_id,
      count(*) over (partition by line.id) as receipt_count,
      count(*) over (partition by payment.id) as line_count
    from public.bank_lines line join public.payments payment on payment.org_id=line.org_id
      and payment.amount_satang=line.amount_satang
      and btrim(coalesce(payment.verification_reference,''))=line.reference
      and case when isfinite(payment.paid_at) then abs((payment.paid_at at time zone 'Asia/Bangkok')::date-line.booked_on)<=p_date_window_days else false end
      and payment.verification_state='verified' and payment.reversal_of is null
    where line.org_id=p_org_id and line.statement_id=statement and line.amount_satang>0
      and not exists(select 1 from public.bank_lines taken where taken.org_id=p_org_id and taken.matched_payment_id=payment.id)
      and not exists(select 1 from public.payments reversal where reversal.org_id=p_org_id and reversal.reversal_of=payment.id)
  )
  update public.bank_lines line set matched_payment_id=c.payment_id from candidates c
    where line.id=c.line_id and line.org_id=p_org_id and c.receipt_count=1 and c.line_count=1;
  return statement;
end;
$$;
revoke all on function public.import_bank_statement(uuid,text,text,int,jsonb) from public, anon, service_role;
grant execute on function public.import_bank_statement(uuid,text,text,int,jsonb) to authenticated;

create or replace function public.match_bank_line(p_org_id uuid, p_line_id uuid, p_payment_id uuid)
returns void language plpgsql security definer set search_path='' as $$
declare line public.bank_lines; payment public.payments; days int; matches int;
begin
  if not private.is_org_finance(p_org_id) then raise exception 'Finance permission required' using errcode='42501'; end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text, 300));
  select * into line from public.bank_lines where org_id=p_org_id and id=p_line_id for update;
  if not found then raise exception 'Bank line not found'; end if;
  if line.matched_payment_id is not null then raise exception 'Bank line is already matched'; end if;
  select date_window_days into days from public.bank_statements where org_id=p_org_id and id=line.statement_id;
  select * into payment from public.payments where org_id=p_org_id and id=p_payment_id for update;
  if not found or payment.verification_state<>'verified' or payment.reversal_of is not null
    or exists(select 1 from public.payments reversal where reversal.org_id=p_org_id and reversal.reversal_of=payment.id) then
    raise exception 'Verified receipt required';
  end if;
  if payment.amount_satang<>line.amount_satang or btrim(coalesce(payment.verification_reference,''))<>line.reference
    or (days is not null and case when isfinite(payment.paid_at) then abs((payment.paid_at at time zone 'Asia/Bangkok')::date-line.booked_on)>days else true end) then
    raise exception 'Receipt does not match this bank line';
  end if;
  select count(*) into matches from public.payments candidate where candidate.org_id=p_org_id
    and candidate.verification_state='verified' and candidate.reversal_of is null
    and candidate.amount_satang=line.amount_satang and btrim(coalesce(candidate.verification_reference,''))=line.reference
    and (days is null or case when isfinite(candidate.paid_at) then abs((candidate.paid_at at time zone 'Asia/Bangkok')::date-line.booked_on)<=days else false end)
    and not exists(select 1 from public.payments reversal where reversal.org_id=p_org_id and reversal.reversal_of=candidate.id)
    and not exists(select 1 from public.bank_lines taken where taken.org_id=p_org_id and taken.matched_payment_id=candidate.id);
  if matches<>1 then raise exception 'Receipt is already matched or ambiguous'; end if;
  update public.bank_lines set matched_payment_id=p_payment_id where org_id=p_org_id and id=p_line_id;
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r'
  and (c.relname in ('bank_accounts','bank_statements') or (c.relname='bank_lines' and a.attname='statement_id'))
on conflict do nothing;
