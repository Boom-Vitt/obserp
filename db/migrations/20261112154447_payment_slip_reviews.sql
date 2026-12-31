create table public.payment_slips (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  created_by uuid not null references auth.users(id),
  review_key uuid not null,
  source_sha256 text not null check (source_sha256 ~ '^[a-f0-9]{64}$'),
  raster_sha256 text not null check (raster_sha256 ~ '^[a-f0-9]{64}$'),
  amount_satang bigint not null check (amount_satang between 1 and 9007199254740991),
  transferred_on date not null check (transferred_on between date '1900-01-01' and date '2200-12-31'),
  reference text not null check (length(btrim(reference)) between 1 and 200 and reference !~ '[[:cntrl:]]'),
  reference_key text generated always as (upper(replace(reference, ' ', ''))) stored,
  created_at timestamptz not null default now(),
  unique (org_id, review_key),
  unique (org_id, raster_sha256),
  unique (org_id, transferred_on, amount_satang, reference_key)
);
create index payment_slips_author_idx on public.payment_slips(created_by);
create index payment_slips_recent_idx on public.payment_slips(org_id, created_at desc, id);
alter table public.payment_slips enable row level security;
alter table public.payment_slips force row level security;
revoke all on public.payment_slips from public, anon, authenticated, service_role;
grant select, insert on public.payment_slips to authenticated;
create policy finance_read on public.payment_slips for select to authenticated using (private.is_org_finance(org_id));
create policy finance_insert on public.payment_slips for insert to authenticated
  with check (private.is_org_finance(org_id) and created_by = (select auth.uid()));
comment on table public.payment_slips is 'Immutable human-reviewed THB slip fingerprints. Advisory evidence only; never verifies, allocates or posts a payment. Images and full OCR text are not retained here.';

create function public.payment_slip_invoice_suggestions(p_org_id uuid, p_amount_satang bigint)
returns table (invoice_id uuid, number text, outstanding_satang bigint)
language sql stable security invoker set search_path = '' as $$
  select i.id, i.number, b.outstanding_satang
  from public.invoices i
  join public.invoice_balances b on b.org_id = i.org_id and b.invoice_id = i.id
  where i.org_id = p_org_id and private.is_org_finance(p_org_id)
    and p_amount_satang between 1 and 9007199254740991
    and i.issued_snapshot_id is not null and i.status not in ('draft', 'cancelled')
    and b.outstanding_satang = p_amount_satang
  order by i.due_date nulls last, i.id
  limit 11
$$;
revoke all on function public.payment_slip_invoice_suggestions(uuid,bigint) from public, anon, service_role;
grant execute on function public.payment_slip_invoice_suggestions(uuid,bigint) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('payment_slips','id','internal','metadata',true),
  ('payment_slips','org_id','internal','metadata',true),
  ('payment_slips','created_by','personal','unverified',true),
  ('payment_slips','review_key','internal','metadata',true),
  ('payment_slips','source_sha256','internal','metadata',true),
  ('payment_slips','raster_sha256','internal','metadata',true),
  ('payment_slips','amount_satang','personal','unverified',true),
  ('payment_slips','transferred_on','personal','unverified',true),
  ('payment_slips','reference','personal','unverified',true),
  ('payment_slips','reference_key','personal','unverified',true),
  ('payment_slips','created_at','internal','metadata',true);
