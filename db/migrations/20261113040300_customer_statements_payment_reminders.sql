-- Customer statements with aging and scheduled payment reminders (#303).
-- Stores workspace reminder schedule, per-customer opt-out/pause preferences,
-- and per-invoice stage delivery records with unique (org_id, invoice_id, stage)
-- deduplication so a stage is never sent twice.

create table public.payment_reminder_settings (
  org_id uuid primary key references public.organizations(id) on delete cascade,
  enabled boolean not null default false,
  send_before_due boolean not null default true,
  before_due_days integer not null default 3 check (before_due_days between 1 and 60),
  send_on_due boolean not null default true,
  send_overdue boolean not null default true,
  overdue_days integer not null default 7 check (overdue_days between 1 and 180),
  default_lang text not null default 'th' check (default_lang in ('th', 'en')),
  updated_by_id uuid references auth.users(id) on delete set null,
  updated_at timestamptz not null default now()
);

create index payment_reminder_settings_updated_by_id_fk_idx
  on public.payment_reminder_settings (updated_by_id);

alter table public.payment_reminder_settings enable row level security;
alter table public.payment_reminder_settings force row level security;

create policy payment_reminder_settings_select
  on public.payment_reminder_settings
  for select to authenticated
  using (private.is_org_finance(org_id));

create table public.customer_reminder_preferences (
  org_id uuid not null references public.organizations(id) on delete cascade,
  client_id uuid not null,
  opted_out boolean not null default false,
  paused boolean not null default false,
  paused_until date check (paused_until is null or isfinite(paused_until)),
  preferred_lang text check (preferred_lang is null or preferred_lang in ('th', 'en')),
  updated_by_id uuid references auth.users(id) on delete set null,
  updated_at timestamptz not null default now(),
  primary key (org_id, client_id),
  foreign key (org_id, client_id) references public.clients(org_id, id) on delete cascade
);

create index customer_reminder_preferences_updated_by_id_fk_idx
  on public.customer_reminder_preferences (updated_by_id);

alter table public.customer_reminder_preferences enable row level security;
alter table public.customer_reminder_preferences force row level security;

create policy customer_reminder_preferences_select
  on public.customer_reminder_preferences
  for select to authenticated
  using (private.is_org_finance(org_id));

create table public.payment_reminder_deliveries (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  invoice_id uuid not null,
  client_id uuid not null,
  stage text not null check (stage in ('before_due', 'on_due', 'overdue')),
  status text not null check (status in ('claiming', 'sent', 'failed')),
  recipient_email text not null check (length(btrim(recipient_email)) between 3 and 320),
  lang text not null check (lang in ('th', 'en')),
  scheduled_for date not null check (isfinite(scheduled_for)),
  lease_until timestamptz,
  lease_token uuid,
  provider_message_id text check (provider_message_id is null or length(provider_message_id) <= 200),
  last_error text check (last_error is null or length(last_error) <= 500),
  sent_at timestamptz,
  created_at timestamptz not null default now(),
  updated_at timestamptz not null default now(),
  unique (org_id, invoice_id, stage),
  foreign key (org_id, invoice_id) references public.invoices(org_id, id) on delete cascade,
  foreign key (org_id, client_id) references public.clients(org_id, id) on delete cascade
);

create index payment_reminder_deliveries_org_client_fk_idx
  on public.payment_reminder_deliveries (org_id, client_id, created_at desc);

alter table public.payment_reminder_deliveries enable row level security;
alter table public.payment_reminder_deliveries force row level security;

create policy payment_reminder_deliveries_select
  on public.payment_reminder_deliveries
  for select to authenticated
  using (private.is_org_finance(org_id));

revoke all on
  public.payment_reminder_settings,
  public.customer_reminder_preferences,
  public.payment_reminder_deliveries
  from public, anon, authenticated, service_role;

grant select on
  public.payment_reminder_settings,
  public.customer_reminder_preferences,
  public.payment_reminder_deliveries
  to authenticated, service_role;

grant select on public.contacts to service_role;

create function public.upsert_payment_reminder_settings(
  p_org_id uuid,
  p_enabled boolean,
  p_send_before_due boolean,
  p_before_due_days integer,
  p_send_on_due boolean,
  p_send_overdue boolean,
  p_overdue_days integer,
  p_default_lang text
)
returns public.payment_reminder_settings
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := (select auth.uid());
  v_row public.payment_reminder_settings;
begin
  if p_org_id is null or not private.is_org_staff(p_org_id) then
    raise exception 'Only workspace owners and admins can update payment reminder schedule' using errcode = '42501';
  end if;
  if p_enabled is null or p_send_before_due is null or p_send_on_due is null or p_send_overdue is null then
    raise exception 'Invalid reminder schedule flags' using errcode = '22023';
  end if;
  if p_before_due_days is null or p_before_due_days not between 1 and 60 then
    raise exception 'Before-due days must be between 1 and 60' using errcode = '22023';
  end if;
  if p_overdue_days is null or p_overdue_days not between 1 and 180 then
    raise exception 'Overdue days must be between 1 and 180' using errcode = '22023';
  end if;
  if p_default_lang is null or p_default_lang not in ('th', 'en') then
    raise exception 'Default language must be th or en' using errcode = '22023';
  end if;

  insert into public.payment_reminder_settings (
    org_id,
    enabled,
    send_before_due,
    before_due_days,
    send_on_due,
    send_overdue,
    overdue_days,
    default_lang,
    updated_by_id,
    updated_at
  )
  values (
    p_org_id,
    p_enabled,
    p_send_before_due,
    p_before_due_days,
    p_send_on_due,
    p_send_overdue,
    p_overdue_days,
    p_default_lang,
    v_actor,
    now()
  )
  on conflict (org_id) do update
    set enabled = excluded.enabled,
        send_before_due = excluded.send_before_due,
        before_due_days = excluded.before_due_days,
        send_on_due = excluded.send_on_due,
        send_overdue = excluded.send_overdue,
        overdue_days = excluded.overdue_days,
        default_lang = excluded.default_lang,
        updated_by_id = excluded.updated_by_id,
        updated_at = now()
  returning * into v_row;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    v_actor,
    'payment_reminder_settings',
    p_org_id,
    'updated',
    'Updated payment reminder schedule',
    jsonb_build_object(
      'enabled', v_row.enabled,
      'send_before_due', v_row.send_before_due,
      'before_due_days', v_row.before_due_days,
      'send_on_due', v_row.send_on_due,
      'send_overdue', v_row.send_overdue,
      'overdue_days', v_row.overdue_days,
      'default_lang', v_row.default_lang
    )
  );

  return v_row;
end;
$$;

revoke all on function public.upsert_payment_reminder_settings(uuid, boolean, boolean, integer, boolean, boolean, integer, text)
  from public, anon, service_role;
grant execute on function public.upsert_payment_reminder_settings(uuid, boolean, boolean, integer, boolean, boolean, integer, text)
  to authenticated;

create function public.upsert_customer_reminder_preference(
  p_org_id uuid,
  p_client_id uuid,
  p_opted_out boolean,
  p_paused boolean,
  p_paused_until date default null,
  p_preferred_lang text default null
)
returns public.customer_reminder_preferences
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_actor uuid := (select auth.uid());
  v_row public.customer_reminder_preferences;
begin
  if p_org_id is null or not private.is_org_finance(p_org_id) then
    raise exception 'Only finance roles can update customer reminder preferences' using errcode = '42501';
  end if;
  if p_client_id is null or not exists (
    select 1 from public.clients where org_id = p_org_id and id = p_client_id
  ) then
    raise exception 'Customer not found in workspace' using errcode = 'P0002';
  end if;
  if p_opted_out is null or p_paused is null then
    raise exception 'Invalid customer reminder flags' using errcode = '22023';
  end if;
  if p_paused_until is not null and not isfinite(p_paused_until) then
    raise exception 'Invalid pause-until date' using errcode = '22023';
  end if;
  if p_preferred_lang is not null and p_preferred_lang not in ('th', 'en') then
    raise exception 'Preferred language must be th or en' using errcode = '22023';
  end if;

  insert into public.customer_reminder_preferences (
    org_id,
    client_id,
    opted_out,
    paused,
    paused_until,
    preferred_lang,
    updated_by_id,
    updated_at
  )
  values (
    p_org_id,
    p_client_id,
    p_opted_out,
    p_paused,
    p_paused_until,
    p_preferred_lang,
    v_actor,
    now()
  )
  on conflict (org_id, client_id) do update
    set opted_out = excluded.opted_out,
        paused = excluded.paused,
        paused_until = excluded.paused_until,
        preferred_lang = excluded.preferred_lang,
        updated_by_id = excluded.updated_by_id,
        updated_at = now()
  returning * into v_row;

  insert into public.audit_log (org_id, actor_id, entity, entity_id, action, summary, meta)
  values (
    p_org_id,
    v_actor,
    'client',
    p_client_id,
    'reminder_preference_updated',
    'Updated customer payment reminder preference',
    jsonb_build_object(
      'opted_out', v_row.opted_out,
      'paused', v_row.paused,
      'paused_until', v_row.paused_until,
      'preferred_lang', v_row.preferred_lang
    )
  );

  return v_row;
end;
$$;

revoke all on function public.upsert_customer_reminder_preference(uuid, uuid, boolean, boolean, date, text)
  from public, anon, service_role;
grant execute on function public.upsert_customer_reminder_preference(uuid, uuid, boolean, boolean, date, text)
  to authenticated;

create function public.claim_payment_reminder_delivery(
  p_org_id uuid,
  p_invoice_id uuid,
  p_stage text,
  p_recipient_email text,
  p_lang text,
  p_scheduled_for date,
  p_lease_seconds integer default 180
)
returns jsonb
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_invoice public.invoices;
  v_settings public.payment_reminder_settings;
  v_pref public.customer_reminder_preferences;
  v_outstanding bigint;
  v_delivery_id uuid;
  v_lease uuid := gen_random_uuid();
  v_email text := btrim(coalesce(p_recipient_email, ''));
begin
  if p_org_id is null or p_invoice_id is null or p_scheduled_for is null or not isfinite(p_scheduled_for) then
    raise exception 'Invalid reminder claim target' using errcode = '22023';
  end if;
  if p_stage is null or p_stage not in ('before_due', 'on_due', 'overdue') then
    raise exception 'Invalid reminder stage' using errcode = '22023';
  end if;
  if p_lang is null or p_lang not in ('th', 'en') then
    raise exception 'Invalid reminder language' using errcode = '22023';
  end if;
  if length(v_email) not between 3 and 320 then
    raise exception 'Invalid recipient email' using errcode = '22023';
  end if;
  if p_lease_seconds is null or p_lease_seconds not between 10 and 900 then
    raise exception 'Invalid lease duration' using errcode = '22023';
  end if;

  select * into v_invoice
    from public.invoices
    where org_id = p_org_id and id = p_invoice_id
    for update;
  if not found or v_invoice.status in ('draft', 'cancelled') or v_invoice.due_date is null then
    return jsonb_build_object('claimed', false, 'reason', 'invoice_ineligible');
  end if;

  select * into v_settings
    from public.payment_reminder_settings
    where org_id = p_org_id;
  if not found or not v_settings.enabled then
    return jsonb_build_object('claimed', false, 'reason', 'schedule_disabled');
  end if;
  if (p_stage = 'before_due' and not v_settings.send_before_due)
     or (p_stage = 'on_due' and not v_settings.send_on_due)
     or (p_stage = 'overdue' and not v_settings.send_overdue) then
    return jsonb_build_object('claimed', false, 'reason', 'stage_disabled');
  end if;

  if p_scheduled_for <> (now() at time zone 'Asia/Bangkok')::date
     or p_scheduled_for <> (case p_stage
       when 'before_due' then v_invoice.due_date - v_settings.before_due_days
       when 'on_due' then v_invoice.due_date
       when 'overdue' then v_invoice.due_date + v_settings.overdue_days end) then
    return jsonb_build_object('claimed', false, 'reason', 'stage_not_due');
  end if;

  if not exists (select 1 from public.contacts where org_id = p_org_id
      and client_id = v_invoice.client_id and btrim(email) = v_email) then
    return jsonb_build_object('claimed', false, 'reason', 'contact_changed');
  end if;

  select * into v_pref
    from public.customer_reminder_preferences
    where org_id = p_org_id and client_id = v_invoice.client_id;
  if found then
    if v_pref.opted_out then
      return jsonb_build_object('claimed', false, 'reason', 'customer_opted_out');
    end if;
    if (v_pref.paused and (v_pref.paused_until is null or v_pref.paused_until >= p_scheduled_for))
       or (not v_pref.paused and v_pref.paused_until is not null and v_pref.paused_until >= p_scheduled_for) then
      return jsonb_build_object('claimed', false, 'reason', 'customer_paused');
    end if;
  end if;

  select coalesce(
    greatest(
      v_invoice.amount_satang
      - coalesce((
          select sum(a.amount_satang)
          from public.payment_allocations a
          join public.payments p on p.org_id = a.org_id and p.id = a.payment_id
          where a.org_id = v_invoice.org_id
            and a.invoice_id = v_invoice.id
            and p.verification_state = 'verified'
        ), 0)
      - coalesce((
          select sum(c.amount_satang)
          from public.credit_notes c
          where c.org_id = v_invoice.org_id and c.invoice_id = v_invoice.id
        ), 0),
      0
    ),
    0
  ) into v_outstanding;

  if v_outstanding <= 0 then
    return jsonb_build_object('claimed', false, 'reason', 'settled');
  end if;

  insert into public.payment_reminder_deliveries (
    org_id,
    invoice_id,
    client_id,
    stage,
    status,
    recipient_email,
    lang,
    scheduled_for,
    lease_until,
    lease_token,
    updated_at
  )
  values (
    p_org_id,
    p_invoice_id,
    v_invoice.client_id,
    p_stage,
    'claiming',
    v_email,
    p_lang,
    p_scheduled_for,
    now() + make_interval(secs => p_lease_seconds),
    v_lease,
    now()
  )
  -- An accepted email cannot be rolled back; ambiguous attempts must never be reclaimed.
  on conflict (org_id, invoice_id, stage) do nothing
  returning id into v_delivery_id;

  if v_delivery_id is null then
    return jsonb_build_object('claimed', false, 'reason', 'already_attempted');
  end if;

  return jsonb_build_object(
    'claimed', true,
    'deliveryId', v_delivery_id,
    'leaseToken', v_lease,
    'outstandingSatang', v_outstanding
  );
end;
$$;

revoke all on function public.claim_payment_reminder_delivery(uuid, uuid, text, text, text, date, integer)
  from public, anon, authenticated;
grant execute on function public.claim_payment_reminder_delivery(uuid, uuid, text, text, text, date, integer)
  to service_role;

create function public.finish_payment_reminder_delivery(
  p_delivery_id uuid,
  p_lease_token uuid,
  p_provider_message_id text default null,
  p_error text default null
)
returns boolean
language plpgsql
security definer
set search_path = ''
as $$
declare
  v_row public.payment_reminder_deliveries;
  v_clean_error text := nullif(left(btrim(coalesce(p_error, '')), 500), '');
  v_clean_provider text := nullif(left(btrim(coalesce(p_provider_message_id, '')), 200), '');
begin
  if p_delivery_id is null or p_lease_token is null then
    return false;
  end if;

  select * into v_row
    from public.payment_reminder_deliveries
    where id = p_delivery_id
      and lease_token = p_lease_token
      and status = 'claiming'
    for update;

  if not found then
    return false;
  end if;

  if v_clean_error is null then
    update public.payment_reminder_deliveries
      set status = 'sent',
          sent_at = now(),
          provider_message_id = v_clean_provider,
          last_error = null,
          lease_until = null,
          lease_token = null,
          updated_at = now()
      where id = v_row.id;

    insert into public.audit_log (org_id, entity, entity_id, action, summary, meta)
    values (
      v_row.org_id,
      'invoice',
      v_row.invoice_id,
      'payment_reminder_sent',
      'Sent scheduled payment reminder (' || v_row.stage || ')',
      jsonb_build_object(
        'stage', v_row.stage,
        'lang', v_row.lang,
        'scheduled_for', v_row.scheduled_for
      )
    );
  else
    update public.payment_reminder_deliveries
      set status = 'failed',
          last_error = v_clean_error,
          lease_until = null,
          lease_token = null,
          updated_at = now()
      where id = v_row.id;
  end if;

  return true;
end;
$$;

revoke all on function public.finish_payment_reminder_delivery(uuid, uuid, text, text)
  from public, anon, authenticated;
grant execute on function public.finish_payment_reminder_delivery(uuid, uuid, text, text)
  to service_role;

insert into public.privacy_classification (table_name, column_name, classification, protection, review_required)
select
  c.relname,
  a.attname,
  case when a.attname = 'recipient_email' then 'personal' else 'internal' end,
  case when a.attname = 'recipient_email' then 'unverified' else 'metadata' end,
  (a.attname = 'recipient_email')
from pg_catalog.pg_class c
join pg_catalog.pg_namespace n on n.oid = c.relnamespace
join pg_catalog.pg_attribute a on a.attrelid = c.oid and a.attnum > 0 and not a.attisdropped
where n.nspname = 'public'
  and c.relkind = 'r'
  and c.relname in (
    'payment_reminder_settings',
    'customer_reminder_preferences',
    'payment_reminder_deliveries'
  )
on conflict do nothing;


create function public.customer_statement(p_org_id uuid, p_client_id uuid)
returns jsonb language plpgsql stable security invoker set search_path = '' as $$
declare result jsonb;
begin
  if not private.is_org_finance(p_org_id) then
    raise exception 'Only finance roles can read customer statements' using errcode = '42501';
  end if;
  select jsonb_build_object(
    'clientName', c.name,
    'asOf', (now() at time zone 'Asia/Bangkok')::date,
    'invoices', coalesce((select jsonb_agg(jsonb_build_object(
      'id', i.id, 'number', i.number, 'issueDate', i.issue_date, 'dueDate', i.due_date,
      'amountSatang', i.amount_satang, 'paidSatang', b.paid_satang,
      'creditedSatang', b.credited_satang, 'outstandingSatang', b.outstanding_satang
    ) order by i.due_date nulls last, i.id)
    from public.invoices i
    join public.invoice_balances b on b.org_id = i.org_id and b.invoice_id = i.id
    where i.org_id = c.org_id and i.client_id = c.id
      and i.status not in ('draft', 'cancelled') and b.outstanding_satang > 0), '[]'::jsonb)
  ) into result from public.clients c where c.org_id = p_org_id and c.id = p_client_id;
  return result;
end;
$$;
revoke all on function public.customer_statement(uuid, uuid) from public, anon, service_role;
grant execute on function public.customer_statement(uuid, uuid) to authenticated;

grant select on public.invoice_balances to service_role;

create function public.payment_reminder_candidates(p_org_id uuid)
returns jsonb language sql stable security definer set search_path = '' as $function$
  select coalesce(jsonb_agg(candidate), '[]'::jsonb) from (
    select i.id as "invoiceId", i.number, i.client_id as "clientId", c.name as "clientName",
      i.due_date as "dueDate", b.outstanding_satang as "outstandingSatang",
      recipient.email, coalesce(p.preferred_lang, s.default_lang) as lang,
      stage.name as stage, (now() at time zone 'Asia/Bangkok')::date as "scheduledFor"
    from public.payment_reminder_settings s
    join public.invoices i on i.org_id = s.org_id
    join public.clients c on c.org_id = i.org_id and c.id = i.client_id
    join public.invoice_balances b on b.org_id = i.org_id and b.invoice_id = i.id
    left join public.customer_reminder_preferences p on p.org_id = i.org_id and p.client_id = i.client_id
    join lateral (
      select btrim(email) as email from public.contacts
      where org_id = i.org_id and client_id = i.client_id and length(btrim(email)) between 3 and 320
        and btrim(email) ~ $email$^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$$email$
      order by created_at, id limit 1
    ) recipient on true
    cross join lateral (values
      ('before_due', s.send_before_due, i.due_date - s.before_due_days),
      ('on_due', s.send_on_due, i.due_date),
      ('overdue', s.send_overdue, i.due_date + s.overdue_days)
    ) stage(name, enabled, scheduled_for)
    where s.org_id = p_org_id and s.enabled and stage.enabled
      and i.status not in ('draft', 'cancelled') and b.outstanding_satang > 0
      and stage.scheduled_for = (now() at time zone 'Asia/Bangkok')::date
      and not coalesce(p.opted_out, false)
      and not (coalesce(p.paused, false) and p.paused_until is null)
      and (p.paused_until is null or p.paused_until < (now() at time zone 'Asia/Bangkok')::date)
      and not exists (select 1 from public.payment_reminder_deliveries d
        where d.org_id = i.org_id and d.invoice_id = i.id and d.stage = stage.name)
    order by i.id, stage.name limit 100
  ) candidate;
$function$;
revoke all on function public.payment_reminder_candidates(uuid) from public, anon, authenticated;
grant execute on function public.payment_reminder_candidates(uuid) to service_role;
