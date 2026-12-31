-- Branch drug stores (commander ruling 2026-12-08): branches 00001 and 00002, which already have a drug_store user,
-- each get their own drug store warehouse, stocked by moving a small part of a few central pharmacy (PHARM) drugs
-- through public.transfer_stock. FEFO picks the lots, so lot numbers and expiry dates move with the stock; nothing is
-- purchased, no lot is invented, no journal entry is posted, and no role, grant or user binding is touched.
--
-- Run by qa-e2e under the demo-seed lock, after a dump (the loader ignores .sql files):
--   psql -X -v ON_ERROR_STOP=1 -v org_slug=nose-demo -v fixture_user_id=<owner-role test fixture user id> \
--     -f scripts/seed/demo-all/parts/branch-drugstores.sql
--
-- One transaction. transfer_stock acts as the owner-role test fixture account, passed by id (accounts are matched by
-- role and id, never by email): the id must hold an active owner membership in the workspace and must not be its only
-- owner, so the real owner is never used by mistake. It is set with a transaction-local request.jwt.claims. The journal entry count, the total on hand and the total lot quantity are read before and
-- after; any difference rolls the whole run back. Idempotent: a branch drug store that already received a transfer
-- is left alone, so a second run moves nothing and creates nothing.
\set ON_ERROR_STOP on
begin;

create temp table branch_drugstore_report(step int, line text) on commit drop;

\o /dev/null
select set_config('bds.org_slug', :'org_slug', true), set_config('bds.fixture_user_id', :'fixture_user_id', true);
\o

do $$
declare
  org uuid; owner uuid; owners int;
  journals_before bigint; on_hand_before numeric; lots_before numeric;
  journals_after bigint; on_hand_after numeric; lots_after numeric;
  pharm uuid; branch text; store uuid; moved int := 0; created int := 0; pick record;
  reorder_before text; reorder_after text;
begin
  select id into org from public.organizations where slug = current_setting('bds.org_slug');
  if org is null then raise exception 'no workspace with slug %', current_setting('bds.org_slug'); end if;

  owner := nullif(current_setting('bds.fixture_user_id'), '')::uuid;
  if owner is null or not exists (select 1 from public.memberships where org_id = org and user_id = owner
      and role = 'owner' and deactivated_at is null) then
    raise exception 'fixture_user_id has no active owner membership in this workspace';
  end if;
  select count(*) into owners from public.memberships where org_id = org and role = 'owner' and deactivated_at is null;
  if owners < 2 then raise exception 'fixture_user_id is the only owner: refusing to act as the real owner'; end if;
  perform set_config('request.jwt.claims', jsonb_build_object('sub', owner, 'role', 'authenticated')::text, true);

  select id into pharm from public.warehouses where org_id = org and code = 'PHARM';
  if pharm is null then raise exception 'no central pharmacy (PHARM) warehouse'; end if;

  select count(*) into journals_before from public.journal_entries where org_id = org;
  select coalesce(sum(quantity), 0) into on_hand_before from public.stock_balances where org_id = org;
  select coalesce(sum(quantity), 0) into lots_before from public.stock_lots where org_id = org;
  select string_agg(r.product_id::text, ',' order by r.product_id) into reorder_before
    from public.warehouse_reorder_rules r join public.stock_balances b
      on b.org_id = r.org_id and b.product_id = r.product_id and b.warehouse_id = r.warehouse_id
    where r.org_id = org and r.warehouse_id = pharm and r.active and r.reorder_min > 0 and b.quantity < r.reorder_min;

  -- Only branches that already have an active drug_store binding, and only 00001 and 00002.
  for branch in
    select distinct s.code from public.staff_role_bindings b cross join lateral unnest(b.site_codes) s(code)
      where b.org_id = org and b.role_key = 'drug_store' and b.active and s.code in ('00001', '00002')
      order by 1
  loop
    insert into public.warehouses(org_id, code, name, home_branch)
      select org, 'DRUG-' || branch, 'ห้องยาสาขา ' || coalesce(nullif(btrim(ob.name), ''), branch), branch
        from public.org_branches ob where ob.org_id = org and ob.branch_code = branch
      on conflict (org_id, code) do nothing;
    created := created + (case when found then 1 else 0 end);
    select id into store from public.warehouses where org_id = org and code = 'DRUG-' || branch;
    if store is null then raise exception 'branch % has no org_branches row', branch; end if;
    -- A store that already received stock keeps it: re-runs move nothing.
    continue when exists (select 1 from public.stock_moves where org_id = org and warehouse_id = store and source_type = 'transfer');

    -- Three drugs, a tenth of the central stock up to 10 units each. The first lot FEFO would take must be in date
    -- and cover the whole move, the central row must keep stock, and its under-reorder state must not change.
    for pick in
      select b.product_id, least(10, floor(b.quantity / 10)) as qty
        from public.stock_balances b join public.products p on p.org_id = b.org_id and p.id = b.product_id
        left join public.warehouse_reorder_rules r on r.org_id = b.org_id and r.product_id = b.product_id
          and r.warehouse_id = b.warehouse_id and r.active
        cross join lateral (select l.quantity, l.expiry_date from public.stock_lots l
          where l.org_id = b.org_id and l.product_id = b.product_id and l.warehouse_id = b.warehouse_id and l.quantity > 0
          order by l.expiry_date nulls last, l.created_at, l.id limit 1) first_lot
        where b.org_id = org and b.warehouse_id = pharm and p.is_stockable and b.quantity >= 20
          and (b.quantity - (select coalesce(sum(quantity), 0) from public.stock_lots l2 where l2.org_id = b.org_id
                and l2.product_id = b.product_id and l2.warehouse_id = b.warehouse_id)) = 0
          and first_lot.expiry_date > (now() at time zone 'Asia/Bangkok')::date
          and first_lot.quantity >= least(10, floor(b.quantity / 10))
          and (coalesce(r.reorder_min, 0) = 0 or b.quantity < r.reorder_min
               or b.quantity - least(10, floor(b.quantity / 10)) >= r.reorder_min)
        order by p.sku
        limit 3
    loop
      perform public.transfer_stock(org, pick.product_id, pharm, store, pick.qty,
        'Branch drug store opening stock (demo seed)', md5(org::text || ':branch-drugstore:' || branch || ':' || pick.product_id::text)::uuid);
      moved := moved + 1;
    end loop;
  end loop;

  select count(*) into journals_after from public.journal_entries where org_id = org;
  select coalesce(sum(quantity), 0) into on_hand_after from public.stock_balances where org_id = org;
  select coalesce(sum(quantity), 0) into lots_after from public.stock_lots where org_id = org;
  select string_agg(r.product_id::text, ',' order by r.product_id) into reorder_after
    from public.warehouse_reorder_rules r join public.stock_balances b
      on b.org_id = r.org_id and b.product_id = r.product_id and b.warehouse_id = r.warehouse_id
    where r.org_id = org and r.warehouse_id = pharm and r.active and r.reorder_min > 0 and b.quantity < r.reorder_min;
  if journals_after <> journals_before then raise exception 'journal entries changed: % -> %', journals_before, journals_after; end if;
  if on_hand_after <> on_hand_before then raise exception 'total on hand changed: % -> %', on_hand_before, on_hand_after; end if;
  if lots_after <> lots_before then raise exception 'total lot quantity changed: % -> %', lots_before, lots_after; end if;
  if reorder_after is distinct from reorder_before then raise exception 'central under-reorder rows changed'; end if;
  if exists (select 1 from public.stock_balances where org_id = org and warehouse_id = pharm and quantity <= 0
      and product_id in (select product_id from public.stock_moves where org_id = org and warehouse_id = pharm and kind = 'transfer_out')) then
    raise exception 'a central row was emptied';
  end if;

  insert into branch_drugstore_report values
    (1, format('warehouses created: %s, rows moved: %s', created, moved)),
    (2, format('journal entries: %s -> %s', journals_before, journals_after)),
    (3, format('total on hand: %s -> %s', on_hand_before, on_hand_after)),
    (4, format('total lot quantity: %s -> %s', lots_before, lots_after));
  insert into branch_drugstore_report
    select 5, format('on-hand rows in %s (%s): %s', w.code, coalesce(w.home_branch, 'no branch'), count(b.*) filter (where b.quantity > 0))
      from public.warehouses w left join public.stock_balances b on b.org_id = w.org_id and b.warehouse_id = w.id
      where w.org_id = org group by w.code, w.home_branch;
end $$;

select line from branch_drugstore_report order by step, line;
commit;
