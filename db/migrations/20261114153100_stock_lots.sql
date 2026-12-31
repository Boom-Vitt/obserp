begin;

-- Lots are a sub-ledger of stock_moves. On-hand quantity that never had a lot stays untracked and leaves first.
create table public.stock_lots (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id),
  product_id uuid not null,
  warehouse_id uuid not null,
  lot_number text not null check(lot_number=btrim(lot_number) and length(lot_number) between 1 and 80),
  expiry_date date check(isfinite(expiry_date)),
  quantity numeric(15,3) not null check(quantity>=0 and quantity<>'NaN'::numeric),
  created_at timestamptz not null default clock_timestamp(),
  unique(org_id,id),
  unique(org_id,product_id,warehouse_id,lot_number),
  foreign key(org_id,product_id) references public.products(org_id,id),
  foreign key(org_id,warehouse_id) references public.warehouses(org_id,id)
);
create index stock_lots_warehouse_idx on public.stock_lots(org_id,warehouse_id);

create table public.stock_lot_moves (
  org_id uuid not null references public.organizations(id),
  move_id uuid not null references public.stock_moves(id),
  lot_id uuid not null,
  quantity numeric(12,3) not null check(quantity>0 and quantity<>'NaN'::numeric),
  primary key(move_id,lot_id),
  foreign key(org_id,lot_id) references public.stock_lots(org_id,id)
);
create index stock_lot_moves_lot_idx on public.stock_lot_moves(org_id,lot_id);

do $$ declare t text; begin
 foreach t in array array['stock_lots','stock_lot_moves'] loop
  execute format('alter table public.%I enable row level security',t);
  execute format('alter table public.%I force row level security',t);
  execute format('revoke all on public.%I from public,anon,authenticated',t);
  execute format('grant select on public.%I to authenticated',t);
  execute format('create policy tenant_read on public.%I for select to authenticated using(private.is_org_member(org_id))',t);
 end loop;
end $$;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
  select c.relname,a.attname,'internal','unverified',true from pg_catalog.pg_class c
    join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
  where c.oid in ('public.stock_lots'::regclass,'public.stock_lot_moves'::regclass);

create function private.add_stock_lot(p_move public.stock_moves,p_lot text,p_expiry date,p_quantity numeric)
returns void language plpgsql security definer set search_path='' as $$
declare lot uuid;
begin
  -- ponytail: no cross-warehouse lock, so two first receipts of one lot number racing in different warehouses can disagree on expiry.
  if exists(select 1 from public.stock_lots where org_id=p_move.org_id and product_id=p_move.product_id and lot_number=p_lot and expiry_date is distinct from p_expiry) then
    raise exception 'Lot % already exists with a different expiry date',p_lot;end if;
  insert into public.stock_lots as l(org_id,product_id,warehouse_id,lot_number,expiry_date,quantity)
    values(p_move.org_id,p_move.product_id,p_move.warehouse_id,p_lot,p_expiry,p_quantity)
    on conflict(org_id,product_id,warehouse_id,lot_number) do update set quantity=l.quantity+excluded.quantity returning id into lot;
  insert into public.stock_lot_moves(org_id,move_id,lot_id,quantity) values(p_move.org_id,p_move.id,lot,p_quantity);
end;
$$;

-- The one FEFO order: earliest expiry first, lots without an expiry last, then the oldest lot.
create function private.fefo_allocation(p_org_id uuid,p_product_id uuid,p_warehouse_id uuid,p_quantity numeric,p_include_expired boolean)
returns table(lot_id uuid,take numeric) language sql stable set search_path='' as $$
  select s.id,least(s.quantity,p_quantity-s.before) from (
    select l.id,l.quantity,coalesce(sum(l.quantity) over(order by l.expiry_date nulls last,l.created_at,l.id rows between unbounded preceding and 1 preceding),0) as before
    from public.stock_lots l
    where l.org_id=p_org_id and l.product_id=p_product_id and l.warehouse_id=p_warehouse_id and l.quantity>0
      and (p_include_expired or l.expiry_date is null or l.expiry_date>=(now() at time zone 'Asia/Bangkok')::date)
  ) s where s.before<p_quantity order by s.before;
$$;

-- value_stock_move already holds the product and warehouse balance lock, which also serialises its lots.
create function private.track_stock_lots()
returns trigger language plpgsql security definer set search_path='' as $$
declare kind text:=new.kind::text; lot record; need numeric; take numeric;
  override boolean:=coalesce(current_setting('bbn.expired_lot_override',true),'')<>'';
begin
  if kind='transfer_in' then
    for lot in select l.lot_number,l.expiry_date,a.quantity from public.stock_moves m
      join public.stock_lot_moves a on a.move_id=m.id join public.stock_lots l on l.id=a.lot_id
      where m.org_id=new.org_id and m.source_type='transfer' and m.source_id=new.source_id and m.kind='transfer_out' and m.product_id=new.product_id loop
      perform private.add_stock_lot(new,lot.lot_number,lot.expiry_date,lot.quantity);
    end loop;
  elsif kind='customer_return' then
    -- The returned units are assumed to be the earliest-expiring ones that left with the delivery.
    need:=new.quantity;
    for lot in select a.lot_id,a.quantity-coalesce((select sum(r.quantity) from public.stock_lot_moves r join public.stock_moves m on m.id=r.move_id
        where m.org_id=new.org_id and m.return_of_move_id=new.return_of_move_id and r.lot_id=a.lot_id),0) as open
      from public.stock_lot_moves a join public.stock_lots l on l.id=a.lot_id
      where a.move_id=new.return_of_move_id order by l.expiry_date nulls last,l.created_at,l.id loop
      take:=least(need,lot.open);
      continue when take<=0;
      update public.stock_lots set quantity=quantity+take where id=lot.lot_id;
      insert into public.stock_lot_moves(org_id,move_id,lot_id,quantity) values(new.org_id,new.id,lot.lot_id,take);
      need:=need-take;
    end loop;
  elsif kind in ('delivery','adjustment_out','transfer_out','vendor_return') then
    -- ponytail: with allow_negative_stock, lots can overstate a balance that went negative; reconcile by counting stock.
    select new.quantity-greatest(new.balance_after+new.quantity-coalesce(sum(quantity),0),0) into need
      from public.stock_lots where org_id=new.org_id and product_id=new.product_id and warehouse_id=new.warehouse_id;
    if need>0 then
      for lot in select * from private.fefo_allocation(new.org_id,new.product_id,new.warehouse_id,need,kind<>'delivery' or override) loop
        update public.stock_lots set quantity=quantity-lot.take where id=lot.lot_id;
        insert into public.stock_lot_moves(org_id,move_id,lot_id,quantity) values(new.org_id,new.id,lot.lot_id,lot.take);
        need:=need-lot.take;
      end loop;
      -- Sales skip expired lots, so any lot quantity left while the sale is still short is expired.
      if need>0 and kind='delivery' and not override and exists(select 1 from public.stock_lots
        where org_id=new.org_id and product_id=new.product_id and warehouse_id=new.warehouse_id and quantity>0) then
        raise exception 'Expired lots cannot be sold without an override';
      end if;
    end if;
  end if;
  return null;
end;
$$;
create trigger track_stock_lots after insert on public.stock_moves for each row execute function private.track_stock_lots();

-- Wraps the receipt command so the lot and expiry on each line land in the same transaction as the stock move.
create function public.receive_purchase_order_lots(p_org_id uuid,p_order_id uuid,p_lines jsonb,p_warehouse_id uuid default null,p_date date default (now() at time zone 'Asia/Bangkok')::date)
returns void language plpgsql security definer set search_path='' as $$
declare line jsonb; move public.stock_moves; last_sequence bigint; lot text;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage purchases';end if;
  perform 1 from public.purchase_orders where org_id=p_org_id and id=p_order_id for no key update;
  select coalesce(max(sequence),0) into last_sequence from public.stock_moves where org_id=p_org_id and source_type='purchase_order' and source_id=p_order_id;
  perform public.receive_purchase_order(p_org_id,p_order_id,p_lines,p_warehouse_id,p_date);
  for line in select value from jsonb_array_elements(p_lines) loop
    lot:=btrim(coalesce(line->>'lot_number',''));
    if lot='' then
      if coalesce(line->>'expiry_date','')<>'' then raise exception 'Lot number required with an expiry date';end if;
      continue;
    end if;
    select * into move from public.stock_moves where org_id=p_org_id and source_type='purchase_order' and source_id=p_order_id
      and source_line_id=(line->>'id')::uuid and kind='receipt' and sequence>last_sequence;
    if found then perform private.add_stock_lot(move,lot,nullif(line->>'expiry_date','')::date,move.quantity);end if;
  end loop;
end;
$$;

-- The only way to sell an expired lot: an owner or admin states a reason, which is audited.
create function public.deliver_invoice_expired_override(p_org_id uuid,p_invoice_id uuid,p_reason text,p_warehouse_id uuid default null,p_lines jsonb default null,p_date date default (now() at time zone 'Asia/Bangkok')::date)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may sell expired lots';end if;
  if length(btrim(coalesce(p_reason,''))) not between 1 and 2000 then raise exception 'Override reason required';end if;
  perform set_config('bbn.expired_lot_override','on',true);
  perform public.deliver_invoice(p_org_id,p_invoice_id,p_warehouse_id,p_lines,p_date);
  perform set_config('bbn.expired_lot_override','',true);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'invoice',p_invoice_id,'expired_lot_override','Delivered with the expired lot override',jsonb_build_object('reason',btrim(p_reason)));
end;
$$;

revoke all on function private.add_stock_lot(public.stock_moves,text,date,numeric),private.fefo_allocation(uuid,uuid,uuid,numeric,boolean),private.track_stock_lots() from public,anon,authenticated;
revoke all on function public.receive_purchase_order_lots(uuid,uuid,jsonb,uuid,date),public.deliver_invoice_expired_override(uuid,uuid,text,uuid,jsonb,date) from public,anon;
grant execute on function public.receive_purchase_order_lots(uuid,uuid,jsonb,uuid,date),public.deliver_invoice_expired_override(uuid,uuid,text,uuid,jsonb,date) to authenticated;

commit;
