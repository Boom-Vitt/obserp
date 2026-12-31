create table public.pos_shifts (
  id uuid primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  cashier_id uuid not null references auth.users(id),
  register text not null check (register = lower(btrim(register)) and length(register) between 1 and 80),
  opening_satang bigint not null check (opening_satang between 0 and 9007199254740991),
  opened_at timestamptz not null default now(),
  closed_at timestamptz,
  z_report jsonb,
  unique(org_id, id),
  check ((closed_at is null) = (z_report is null))
);
create index pos_shifts_cashier on public.pos_shifts(cashier_id);
create unique index pos_shifts_open_cashier on public.pos_shifts(org_id, cashier_id) where closed_at is null;
create unique index pos_shifts_open_register on public.pos_shifts(org_id, register) where closed_at is null;
create table public.pos_cash_movements (
  id uuid primary key,
  org_id uuid not null,
  shift_id uuid not null,
  kind text not null check (kind in ('in', 'out')),
  amount_satang bigint not null check (amount_satang between 1 and 9007199254740991),
  reason text not null check (length(btrim(reason)) between 1 and 200),
  created_at timestamptz not null default now(),
  foreign key(org_id, shift_id) references public.pos_shifts(org_id, id)
);
create index pos_cash_movements_shift on public.pos_cash_movements(org_id, shift_id);
alter table public.pos_checkout_requests add column shift_id uuid;
alter table public.pos_checkout_requests add foreign key(org_id, shift_id) references public.pos_shifts(org_id, id);
create index pos_checkout_requests_shift on public.pos_checkout_requests(org_id, shift_id);
alter table public.pos_shifts enable row level security;
alter table public.pos_shifts force row level security;
alter table public.pos_cash_movements enable row level security;
alter table public.pos_cash_movements force row level security;
create policy no_direct_access on public.pos_shifts for all to authenticated using (false) with check (false);
create policy no_direct_access on public.pos_cash_movements for all to authenticated using (false) with check (false);
revoke all on public.pos_shifts, public.pos_cash_movements from public, anon, authenticated, service_role;

insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
select t.table_name, c.column_name, case when c.column_name = 'cashier_id' then 'personal' else 'internal' end, 'unverified', true
from (values ('pos_shifts'), ('pos_cash_movements')) t(table_name)
join information_schema.columns c on c.table_schema = 'public' and c.table_name = t.table_name;
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required)
values ('pos_checkout_requests', 'shift_id', 'internal', 'unverified', true);

create function private.assert_pos_access(p_org_id uuid) returns void
language plpgsql security definer set search_path = '' as $$
begin
  if not private.is_org_staff(p_org_id) or not (array['finance:access','inventory:access','products:access','clients:access'] <@ public.my_permissions(p_org_id)) then
    raise exception 'Only owners and admins with POS access may manage shifts';
  end if;
end;
$$;
revoke all on function private.assert_pos_access(uuid) from public, anon, authenticated, service_role;

create function public.open_pos_shift(p_org_id uuid, p_key uuid, p_register text, p_opening_satang bigint) returns uuid
language plpgsql security definer set search_path = '' as $$
declare s public.pos_shifts;
begin
  perform private.assert_pos_access(p_org_id);
  if p_key is null or p_register is null or length(btrim(p_register)) not between 1 and 80
    or p_opening_satang is null or p_opening_satang not between 0 and 9007199254740991 then raise exception 'Invalid shift'; end if;
  insert into public.pos_shifts(id, org_id, cashier_id, register, opening_satang)
    values(p_key, p_org_id, auth.uid(), lower(btrim(p_register)), p_opening_satang) on conflict(id) do nothing;
  select * into s from public.pos_shifts where id = p_key and org_id = p_org_id;
  if not found or s.cashier_id <> auth.uid() or s.register <> lower(btrim(p_register)) or s.opening_satang <> p_opening_satang then raise exception 'Idempotency conflict'; end if;
  return s.id;
end;
$$;

create function public.pos_shift_report(p_org_id uuid, p_shift_id uuid) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare s public.pos_shifts; sales numeric; cash_in numeric; cash_out numeric; expected numeric; sales_count bigint;
begin
  perform private.assert_pos_access(p_org_id);
  select * into s from public.pos_shifts where org_id = p_org_id and id = p_shift_id and cashier_id = auth.uid() for update;
  if not found then raise exception 'Shift unavailable'; end if;
  if s.closed_at is not null then return s.z_report; end if;
  select coalesce(sum((r.result->>'totalSatang')::numeric),0), count(*) into sales, sales_count
    from public.pos_checkout_requests r where r.org_id = p_org_id and r.shift_id = s.id and r.result is not null;
  select coalesce(sum(m.amount_satang) filter(where m.kind = 'in'),0), coalesce(sum(m.amount_satang) filter(where m.kind = 'out'),0)
    into cash_in, cash_out from public.pos_cash_movements m where m.org_id = p_org_id and m.shift_id = s.id;
  expected := s.opening_satang + sales + cash_in - cash_out;
  if greatest(sales, cash_in, cash_out, abs(expected)) > 9007199254740991 then raise exception 'Shift totals exceed safe money range'; end if;
  return jsonb_build_object('shiftId', s.id, 'register', s.register, 'openedAt', s.opened_at, 'closedAt', null,
    'kind', 'X', 'openingSatang', s.opening_satang, 'salesSatang', sales, 'salesCount', sales_count,
    'cashInSatang', cash_in, 'cashOutSatang', cash_out, 'expectedSatang', expected, 'countedSatang', null, 'overShortSatang', null);
end;
$$;

create function public.add_pos_cash(p_org_id uuid, p_shift_id uuid, p_key uuid, p_kind text, p_amount_satang bigint, p_reason text) returns uuid
language plpgsql security definer set search_path = '' as $$
declare s public.pos_shifts; m public.pos_cash_movements;
begin
  perform private.assert_pos_access(p_org_id);
  select * into s from public.pos_shifts where org_id = p_org_id and id = p_shift_id and cashier_id = auth.uid() for update;
  if not found then raise exception 'Shift unavailable'; end if;
  if p_key is null or p_kind is null or p_kind not in ('in','out') or p_amount_satang is null or p_amount_satang not between 1 and 9007199254740991
    or p_reason is null or length(btrim(p_reason)) not between 1 and 200 then raise exception 'Invalid cash movement'; end if;
  select * into m from public.pos_cash_movements where id = p_key;
  if found then
    if m.org_id <> p_org_id or m.shift_id <> s.id or m.kind <> p_kind or m.amount_satang <> p_amount_satang or m.reason <> btrim(p_reason) then raise exception 'Idempotency conflict'; end if;
    return m.id;
  end if;
  if s.closed_at is not null then raise exception 'Shift is closed'; end if;
  insert into public.pos_cash_movements(id, org_id, shift_id, kind, amount_satang, reason)
    values(p_key, p_org_id, s.id, p_kind, p_amount_satang, btrim(p_reason));
  perform public.pos_shift_report(p_org_id, s.id);
  return p_key;
end;
$$;

create function public.close_pos_shift(p_org_id uuid, p_shift_id uuid, p_counted_satang bigint) returns jsonb
language plpgsql security definer set search_path = '' as $$
declare s public.pos_shifts; report jsonb; difference numeric;
begin
  perform private.assert_pos_access(p_org_id);
  select * into s from public.pos_shifts where org_id = p_org_id and id = p_shift_id and cashier_id = auth.uid() for update;
  if not found then raise exception 'Shift unavailable'; end if;
  if p_counted_satang is null or p_counted_satang not between 0 and 9007199254740991 then raise exception 'Invalid counted cash'; end if;
  if s.closed_at is not null then
    if (s.z_report->>'countedSatang')::bigint <> p_counted_satang then raise exception 'Shift is closed'; end if;
    return s.z_report;
  end if;
  report := public.pos_shift_report(p_org_id, s.id);
  difference := p_counted_satang - (report->>'expectedSatang')::numeric;
  if abs(difference) > 9007199254740991 then raise exception 'Shift totals exceed safe money range'; end if;
  report := report || jsonb_build_object('kind','Z','closedAt',now(),'countedSatang',p_counted_satang,'overShortSatang',difference);
  update public.pos_shifts set closed_at = now(), z_report = report where id = s.id;
  insert into public.audit_log(org_id, actor_id, entity, entity_id, action, summary, meta)
    values(p_org_id, auth.uid(), 'pos_shift', s.id, 'pos_shift_closed', 'Closed POS shift with drawer count', report);
  return report;
end;
$$;

create function public.list_pos_shifts(p_org_id uuid) returns jsonb
language plpgsql security definer set search_path = '' as $$
begin
  perform private.assert_pos_access(p_org_id);
  return coalesce((select jsonb_agg(to_jsonb(s) order by s.opened_at desc, s.id) from
    (select id, register, opened_at, closed_at from public.pos_shifts where org_id = p_org_id and cashier_id = auth.uid()
      order by opened_at desc, id limit 100) s), '[]'::jsonb);
end;
$$;

-- Keep the proven checkout transaction behind one permission-checked wrapper.
alter function public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint) rename to checkout_pos_base;
alter function public.checkout_pos_base(uuid,uuid,uuid,jsonb,bigint,bigint,bigint) set schema private;
revoke all on function private.checkout_pos_base(uuid,uuid,uuid,jsonb,bigint,bigint,bigint) from public, anon, authenticated, service_role;
create function public.checkout_pos(p_org_id uuid, p_key uuid, p_client_id uuid, p_lines jsonb,
  p_discount_satang bigint, p_expected_total_satang bigint, p_cash_satang bigint, p_shift_id uuid default null)
returns jsonb language plpgsql security definer set search_path = '' as $$
declare s public.pos_shifts; command public.pos_checkout_requests; result jsonb;
begin
  perform private.assert_pos_access(p_org_id);
  if p_shift_id is not null then
    select * into s from public.pos_shifts where org_id = p_org_id and id = p_shift_id and cashier_id = auth.uid() for update;
    if not found then raise exception 'Shift unavailable'; end if;
  end if;
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(p_org_id::text || ':' || p_key::text, 0));
  select * into command from public.pos_checkout_requests where org_id = p_org_id and key = p_key;
  if found then
    if command.shift_id is distinct from p_shift_id then raise exception 'Idempotency conflict'; end if;
    if command.result is not null then
      return private.checkout_pos_base(p_org_id,p_key,p_client_id,p_lines,p_discount_satang,p_expected_total_satang,p_cash_satang);
    end if;
  end if;
  if p_shift_id is null then
    if exists(select 1 from public.pos_shifts where org_id = p_org_id and cashier_id = auth.uid() and closed_at is null) then raise exception 'Choose the active POS shift'; end if;
  elsif s.closed_at is not null then raise exception 'Shift is closed';
  end if;
  result := private.checkout_pos_base(p_org_id,p_key,p_client_id,p_lines,p_discount_satang,p_expected_total_satang,p_cash_satang);
  update public.pos_checkout_requests set shift_id = p_shift_id where org_id = p_org_id and key = p_key;
  if p_shift_id is not null then perform public.pos_shift_report(p_org_id,p_shift_id); end if;
  return result;
end;
$$;

revoke all on function public.open_pos_shift(uuid,uuid,text,bigint), public.pos_shift_report(uuid,uuid),
  public.add_pos_cash(uuid,uuid,uuid,text,bigint,text), public.close_pos_shift(uuid,uuid,bigint), public.list_pos_shifts(uuid),
  public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid) from public, anon, service_role;
grant execute on function public.open_pos_shift(uuid,uuid,text,bigint), public.pos_shift_report(uuid,uuid),
  public.add_pos_cash(uuid,uuid,uuid,text,bigint,text), public.close_pos_shift(uuid,uuid,bigint), public.list_pos_shifts(uuid),
  public.checkout_pos(uuid,uuid,uuid,jsonb,bigint,bigint,bigint,uuid) to authenticated;
