-- OKRs and KPIs (issue #364, first slice). Objectives cascade through parent_id; key results carry a
-- baseline and a target, and a target below the baseline is a descending (lower-is-better) result.
-- Check-ins and KPI readings are append-only: members get select and insert, never update or delete.

create function private.is_org_member_user(target_org uuid, target_user uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select exists(select 1 from public.memberships where org_id=target_org and user_id=target_user);
$$;
revoke all on function private.is_org_member_user(uuid,uuid) from public,anon;
grant execute on function private.is_org_member_user(uuid,uuid) to authenticated;

create table public.okr_objectives (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  parent_id uuid,
  owner uuid references auth.users(id),
  title text not null check(length(btrim(title)) between 1 and 200),
  period_start date not null check(isfinite(period_start)),
  period_end date not null check(isfinite(period_end)),
  created_by uuid not null references auth.users(id),
  created_at timestamptz not null default now(),
  unique(org_id,id),
  check(period_end>period_start),
  -- Rows are never updated, so a parent always exists before its children and no cycle can form.
  foreign key(org_id,parent_id) references public.okr_objectives(org_id,id)
);
create table public.okr_key_results (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  objective_id uuid not null,
  title text not null check(length(btrim(title)) between 1 and 200),
  unit text not null default '' check(length(unit)<=20),
  baseline numeric not null check(baseline between -1000000000000 and 1000000000000),
  target numeric not null check(target between -1000000000000 and 1000000000000 and target<>baseline),
  position integer not null default 0 check(position>=0),
  created_by uuid not null references auth.users(id),
  created_at timestamptz not null default now(),
  unique(org_id,id),
  foreign key(org_id,objective_id) references public.okr_objectives(org_id,id) on delete cascade
);
create table public.okr_check_ins (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  key_result_id uuid not null,
  value numeric not null check(value between -1000000000000 and 1000000000000),
  note text check(length(btrim(note)) between 1 and 2000),
  recorded_by uuid not null references auth.users(id),
  recorded_at timestamptz not null default now(),
  unique(org_id,id),
  foreign key(org_id,key_result_id) references public.okr_key_results(org_id,id) on delete cascade
);
create table public.kpis (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  owner uuid references auth.users(id),
  name text not null check(length(btrim(name)) between 1 and 200),
  unit text not null default '' check(length(unit)<=20),
  direction text not null check(direction in ('higher','lower')),
  target numeric not null check(target between -1000000000000 and 1000000000000),
  cadence text not null check(cadence in ('weekly','monthly','quarterly')),
  created_by uuid not null references auth.users(id),
  created_at timestamptz not null default now(),
  unique(org_id,id)
);
create table public.kpi_readings (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  kpi_id uuid not null,
  period_start date not null check(isfinite(period_start)),
  value numeric not null check(value between -1000000000000 and 1000000000000),
  note text check(length(btrim(note)) between 1 and 2000),
  recorded_by uuid not null references auth.users(id),
  recorded_at timestamptz not null default now(),
  unique(org_id,id),
  foreign key(org_id,kpi_id) references public.kpis(org_id,id) on delete cascade
);

create index okr_objectives_parent_idx on public.okr_objectives(org_id,parent_id);
create index okr_objectives_owner_idx on public.okr_objectives(org_id,owner);
create index okr_key_results_objective_idx on public.okr_key_results(org_id,objective_id,position);
create index okr_check_ins_key_result_idx on public.okr_check_ins(org_id,key_result_id,recorded_at desc);
create index kpis_owner_idx on public.kpis(org_id,owner);
create index kpi_readings_kpi_idx on public.kpi_readings(org_id,kpi_id,period_start,recorded_at desc);

do $$ declare t text; begin
  foreach t in array array['okr_objectives','okr_key_results','okr_check_ins','kpis','kpi_readings'] loop
    execute format('alter table public.%I enable row level security',t);
    execute format('alter table public.%I force row level security',t);
    execute format('revoke all on public.%I from anon,authenticated',t);
    execute format('grant select,insert on public.%I to authenticated',t);
  end loop;
end $$;

-- Objectives and KPIs: staff see and create all; anyone else sees only what they own.
create policy okr_objectives_read on public.okr_objectives for select to authenticated
  using(private.is_org_member(org_id) and (owner=(select auth.uid()) or private.is_org_staff(org_id)));
create policy okr_objectives_insert on public.okr_objectives for insert to authenticated
  with check(private.is_org_staff(org_id) and created_by=(select auth.uid()) and (owner is null or private.is_org_member_user(org_id,owner)));

-- Key results and check-ins follow the visibility of the objective they belong to.
create policy okr_key_results_read on public.okr_key_results for select to authenticated
  using(exists(select 1 from public.okr_objectives o where o.org_id=okr_key_results.org_id and o.id=okr_key_results.objective_id));
create policy okr_key_results_insert on public.okr_key_results for insert to authenticated
  with check(private.is_org_staff(org_id) and created_by=(select auth.uid()));
create policy okr_check_ins_read on public.okr_check_ins for select to authenticated
  using(exists(select 1 from public.okr_key_results k where k.org_id=okr_check_ins.org_id and k.id=okr_check_ins.key_result_id));
create policy okr_check_ins_insert on public.okr_check_ins for insert to authenticated
  with check(recorded_by=(select auth.uid()) and exists(
    select 1 from public.okr_key_results k join public.okr_objectives o on o.org_id=k.org_id and o.id=k.objective_id
    where k.org_id=okr_check_ins.org_id and k.id=okr_check_ins.key_result_id
      and (o.owner=(select auth.uid()) or private.is_org_staff(o.org_id))));

create policy kpis_read on public.kpis for select to authenticated
  using(private.is_org_member(org_id) and (owner=(select auth.uid()) or private.is_org_staff(org_id)));
create policy kpis_insert on public.kpis for insert to authenticated
  with check(private.is_org_staff(org_id) and created_by=(select auth.uid()) and (owner is null or private.is_org_member_user(org_id,owner)));
create policy kpi_readings_read on public.kpi_readings for select to authenticated
  using(exists(select 1 from public.kpis k where k.org_id=kpi_readings.org_id and k.id=kpi_readings.kpi_id));
create policy kpi_readings_insert on public.kpi_readings for insert to authenticated
  with check(recorded_by=(select auth.uid()) and exists(
    select 1 from public.kpis k where k.org_id=kpi_readings.org_id and k.id=kpi_readings.kpi_id
      and (k.owner=(select auth.uid()) or private.is_org_staff(k.org_id))));

-- Every new public column is registered in the privacy classification register. OKR rows link to workspace
-- members (owner, recorded_by) and hold free text, so they start as personal and unreviewed.
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r'
  and c.relname in ('okr_objectives','okr_key_results','okr_check_ins','kpis','kpi_readings')
on conflict do nothing;

-- The okrs:access permission and its role grants are seeded in 20261112170000_okr_access_seed.sql, after the RBAC catalog exists.
