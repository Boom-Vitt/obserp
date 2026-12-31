-- Customer credit terms and credit hold.
-- A customer can carry a credit limit, payment terms and an overdue limit.
-- The app warns about, or blocks, a new quote or invoice when the customer is
-- over the limit or has an invoice overdue for longer than the overdue limit.
-- An owner or admin may override a block with a reason; each override is kept
-- here and written to the customer's history.
alter table public.clients
  add column credit_limit_satang bigint
    constraint clients_credit_limit_range check (credit_limit_satang between 0 and 9007199254740991),
  add column payment_terms_days integer
    constraint clients_payment_terms_range check (payment_terms_days between 0 and 365),
  add column credit_overdue_days integer
    constraint clients_credit_overdue_range check (credit_overdue_days between 0 and 365),
  add column credit_policy text not null default 'warn'
    constraint clients_credit_policy_known check (credit_policy in ('warn', 'block'));

-- Only an owner or admin may set or change credit terms. Trusted server
-- contexts without a signed-in user (seed, import jobs) pass through.
create function private.guard_client_credit_terms()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  if (select auth.uid()) is null or private.is_org_staff(new.org_id) then return new; end if;
  if tg_op = 'INSERT' then
    if new.credit_limit_satang is not null or new.payment_terms_days is not null
      or new.credit_overdue_days is not null or new.credit_policy <> 'warn' then
      raise exception 'Only owners and admins may set credit terms';
    end if;
  elsif (new.credit_limit_satang, new.payment_terms_days, new.credit_overdue_days, new.credit_policy)
    is distinct from (old.credit_limit_satang, old.payment_terms_days, old.credit_overdue_days, old.credit_policy) then
    raise exception 'Only owners and admins may set credit terms';
  end if;
  return new;
end;
$$;
create trigger guard_client_credit_terms before insert or update on public.clients
  for each row execute function private.guard_client_credit_terms();

-- Credit terms plus the receivable position of one customer, for workspace
-- members. Outstanding counts issued invoices net of verified receipts and
-- credit notes. Null when the customer is not in the caller's workspace.
create function public.client_credit_status(p_org_id uuid, p_client_id uuid)
returns jsonb language sql stable security definer set search_path = '' as $$
  select jsonb_build_object(
    'creditLimitSatang', c.credit_limit_satang,
    'paymentTermsDays', c.payment_terms_days,
    'overdueLimitDays', c.credit_overdue_days,
    'policy', c.credit_policy,
    'outstandingSatang', coalesce(ar.outstanding, 0),
    'oldestOverdueDays', coalesce(ar.late, 0))
  from public.clients c
  left join lateral (
    select sum(b.outstanding_satang) as outstanding,
      max((now() at time zone 'Asia/Bangkok')::date - i.due_date)
        filter (where i.due_date < (now() at time zone 'Asia/Bangkok')::date) as late
    from public.invoice_balances b
    join public.invoices i on i.org_id = b.org_id and i.id = b.invoice_id
    where b.org_id = c.org_id and b.client_id = c.id
      and b.status not in ('draft', 'cancelled') and b.outstanding_satang > 0
  ) ar on true
  where c.org_id = p_org_id and c.id = p_client_id and private.is_org_member(p_org_id);
$$;
revoke all on function public.client_credit_status(uuid, uuid) from public, anon;
grant execute on function public.client_credit_status(uuid, uuid) to authenticated;

-- Append-only record of each credit hold override.
create table public.credit_overrides (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  client_id uuid not null,
  document_kind text not null check (document_kind in ('quote', 'invoice')),
  document_id uuid not null,
  reason text not null check (length(btrim(reason)) between 5 and 500),
  snapshot jsonb not null default '{}'::jsonb,
  created_by uuid not null default auth.uid() references auth.users(id) on delete restrict,
  created_at timestamptz not null default now(),
  foreign key (org_id, client_id) references public.clients(org_id, id) on delete cascade
);
create index credit_overrides_client_idx on public.credit_overrides(org_id, client_id, created_at desc);
create index credit_overrides_created_by_fk_idx on public.credit_overrides(created_by);

alter table public.credit_overrides enable row level security;
alter table public.credit_overrides force row level security;
revoke all on public.credit_overrides from public, anon, authenticated;
grant select, insert on public.credit_overrides to authenticated;
create policy credit_overrides_read on public.credit_overrides
  for select to authenticated using (private.is_org_member(org_id));
create policy credit_overrides_insert on public.credit_overrides
  for insert to authenticated
  with check (private.is_org_staff(org_id) and created_by = (select auth.uid()));

-- The override joins the customer's history in the same transaction, so an
-- override can never exist without its history entry.
create function private.log_credit_override()
returns trigger language plpgsql security definer set search_path = '' as $$
begin
  insert into public.audit_log(org_id, actor_id, actor_email, entity, entity_id, action, summary, meta)
  values (new.org_id, new.created_by, (select email from auth.users where id = new.created_by),
    'client', new.client_id, 'credit_override',
    'Overrode credit hold for a new ' || new.document_kind || ': ' || btrim(new.reason),
    new.snapshot || jsonb_build_object('documentKind', new.document_kind, 'documentId', new.document_id, 'reason', btrim(new.reason)));
  return new;
end;
$$;
create trigger log_credit_override after insert on public.credit_overrides
  for each row execute function private.log_credit_override();

-- Protect direct API inserts as well as application actions. Draft quote lines
-- are entered later, so creation checks only the existing receivable position.
create function private.guard_document_credit()
returns trigger language plpgsql security definer set search_path = '' as $$
declare
  credit jsonb;
  amount bigint;
  kind text;
begin
  if (select auth.uid()) is null then return new; end if;
  credit := public.client_credit_status(new.org_id, new.client_id);
  if credit is null or credit->>'policy' <> 'block' then return new; end if;
  kind := case when tg_table_name = 'invoices' then 'invoice' else 'quote' end;
  amount := case when kind = 'invoice' then (to_jsonb(new)->>'amount_satang')::bigint else 0 end;
  if ((credit->>'creditLimitSatang') is not null
      and (credit->>'outstandingSatang')::numeric + amount > (credit->>'creditLimitSatang')::numeric)
    or ((credit->>'overdueLimitDays') is not null
      and (credit->>'oldestOverdueDays')::integer > (credit->>'overdueLimitDays')::integer) then
    if not (private.is_org_staff(new.org_id) and exists (
      select 1 from public.credit_overrides o
      where o.org_id = new.org_id and o.client_id = new.client_id
        and o.document_kind = kind and o.document_id = new.id
        and o.created_by = (select auth.uid())
    )) then
      raise exception 'Customer is on credit hold. An owner or admin must give an override reason.';
    end if;
  end if;
  return new;
end;
$$;
create trigger guard_invoice_credit before insert on public.invoices
  for each row execute function private.guard_document_credit();
create trigger guard_quote_credit before insert on public.quotes
  for each row execute function private.guard_document_credit();

-- Register the new columns in the privacy classification catalog.
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('clients', 'credit_limit_satang', 'personal', 'unverified', true),
  ('clients', 'payment_terms_days', 'personal', 'unverified', true),
  ('clients', 'credit_overdue_days', 'personal', 'unverified', true),
  ('clients', 'credit_policy', 'personal', 'unverified', true),
  ('credit_overrides', 'id', 'internal', 'unverified', true),
  ('credit_overrides', 'org_id', 'internal', 'unverified', true),
  ('credit_overrides', 'client_id', 'personal', 'unverified', true),
  ('credit_overrides', 'document_kind', 'internal', 'unverified', true),
  ('credit_overrides', 'document_id', 'internal', 'unverified', true),
  ('credit_overrides', 'reason', 'personal', 'unverified', true),
  ('credit_overrides', 'snapshot', 'personal', 'unverified', true),
  ('credit_overrides', 'created_by', 'personal', 'unverified', true),
  ('credit_overrides', 'created_at', 'internal', 'unverified', true);
