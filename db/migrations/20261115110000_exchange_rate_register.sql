create table public.exchange_rates (
  org_id uuid not null references public.organizations(id) on delete cascade,
  currency text not null check (currency in ('USD', 'EUR', 'GBP', 'SGD')),
  rate_date date not null check (isfinite(rate_date) and rate_date between date '0100-01-01' and date '9999-12-31'),
  thb_per_unit_micros bigint not null check (thb_per_unit_micros between 1 and 999999999999),
  source text not null check (source = btrim(source) and length(source) between 1 and 200),
  created_by uuid references auth.users(id) on delete set null,
  created_at timestamptz not null default now(),
  primary key (org_id, currency, rate_date)
);

create index exchange_rates_org_date_idx on public.exchange_rates(org_id, rate_date desc, currency);
create index exchange_rates_created_by_idx on public.exchange_rates(created_by);
alter table public.exchange_rates enable row level security;
alter table public.exchange_rates force row level security;
revoke all on public.exchange_rates from public, anon, authenticated, service_role;
grant select on public.exchange_rates to authenticated;
create policy finance_read on public.exchange_rates for select to authenticated
  using (private.is_org_finance(org_id));

create function public.save_exchange_rate(p_org_id uuid, p_currency text, p_rate_date date, p_thb_per_unit_micros bigint, p_source text, p_reason text)
returns void
language plpgsql
security definer
set search_path = ''
as $$
declare
  previous_rate bigint;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Finance workspace membership required';
  end if;
  if length(coalesce(p_reason, '')) > 200 then raise exception 'Correction reason is too long'; end if;
  perform 1 from public.organizations where id = p_org_id for update;
  select thb_per_unit_micros into previous_rate from public.exchange_rates
    where org_id = p_org_id and currency = p_currency and rate_date = p_rate_date;
  if previous_rate is not null and (p_reason is null or length(btrim(p_reason)) not between 1 and 200) then
    raise exception 'A correction reason is required';
  end if;
  insert into public.exchange_rates(org_id, currency, rate_date, thb_per_unit_micros, source, created_by)
    values (p_org_id, p_currency, p_rate_date, p_thb_per_unit_micros, p_source, auth.uid())
    on conflict (org_id, currency, rate_date) do update
      set thb_per_unit_micros = excluded.thb_per_unit_micros, source = excluded.source;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values (p_org_id, auth.uid(), 'organization', p_org_id, 'exchange_rate_saved', 'Saved manual exchange rate',
      jsonb_build_object('currency', p_currency, 'rateDate', p_rate_date, 'rateMicros', p_thb_per_unit_micros,
        'previousRateMicros', previous_rate, 'source', p_source, 'reason', nullif(btrim(p_reason), '')));
end;
$$;

revoke all on function public.save_exchange_rate(uuid, text, date, bigint, text, text) from public, anon, authenticated, service_role;
grant execute on function public.save_exchange_rate(uuid, text, date, bigint, text, text) to authenticated;

create function private.guard_exchange_rate_audit()
returns trigger language plpgsql set search_path = '' as $$
begin
  if current_user in ('authenticated', 'service_role') and new.action = 'exchange_rate_saved' then
    raise exception 'Reserved audit action requires its command';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_exchange_rate_audit() from public, anon, authenticated, service_role;
create trigger guard_exchange_rate_audit before insert on public.audit_log
  for each row execute function private.guard_exchange_rate_audit();

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select c.relname, a.attname,
  case when a.attname in ('created_by', 'source') then 'personal' else 'internal' end,
  'unverified', true
from pg_catalog.pg_class c
join pg_catalog.pg_namespace n on n.oid = c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
where n.nspname = 'public' and c.relname = 'exchange_rates' and c.relkind = 'r'
on conflict (table_name, column_name) do nothing;
