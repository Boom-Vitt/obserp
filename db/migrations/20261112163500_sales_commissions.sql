create function private.commission_access(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select private.is_org_finance(p_org) and 'finance:access'=any(public.my_permissions(p_org));
$$;
revoke all on function private.commission_access(uuid) from public,anon,service_role;
grant execute on function private.commission_access(uuid) to authenticated;

create function private.valid_commission_tiers(p_tiers jsonb) returns boolean
language plpgsql immutable set search_path='' as $$
declare tier jsonb; previous numeric:=-1; threshold numeric; rate numeric;
begin
  if p_tiers is null or jsonb_typeof(p_tiers)<>'array' or jsonb_array_length(p_tiers) not between 1 and 20 then return false;end if;
  for tier in select value from jsonb_array_elements(p_tiers) loop
    if jsonb_typeof(tier)<>'object' or jsonb_typeof(tier->'from_satang') is distinct from 'number'
      or jsonb_typeof(tier->'rate_bps') is distinct from 'number' then return false;end if;
    threshold:=(tier->>'from_satang')::numeric;rate:=(tier->>'rate_bps')::numeric;
    if threshold<>trunc(threshold) or threshold not between 0 and 9007199254740991 or threshold<=previous
      or (previous=-1 and threshold<>0) or rate<>trunc(rate) or rate not between 0 and 10000 then return false;end if;
    previous:=threshold;
  end loop;
  return true;
end;
$$;
revoke all on function private.valid_commission_tiers(jsonb) from public,anon,authenticated,service_role;

create table public.commission_plans (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  salesperson_id uuid not null,
  name text not null check(name=btrim(name) and length(name) between 1 and 100),
  tiers jsonb not null check(private.valid_commission_tiers(tiers)),
  created_at timestamptz not null default now(),
  unique(org_id,id),
  foreign key(org_id,salesperson_id) references public.memberships(org_id,user_id) on delete restrict
);
create index commission_plans_salesperson_idx on public.commission_plans(org_id,salesperson_id);
create table public.invoice_commission_assignments (
  org_id uuid not null references public.organizations(id) on delete cascade,
  invoice_id uuid not null,
  plan_id uuid not null,
  assigned_at timestamptz not null default now(),
  primary key(org_id,invoice_id),
  foreign key(org_id,invoice_id) references public.invoices(org_id,id) on delete restrict,
  foreign key(org_id,plan_id) references public.commission_plans(org_id,id) on delete restrict
);
create index invoice_commission_plan_idx on public.invoice_commission_assignments(org_id,plan_id);
alter table public.commission_plans enable row level security;
alter table public.commission_plans force row level security;
alter table public.invoice_commission_assignments enable row level security;
alter table public.invoice_commission_assignments force row level security;
revoke all on public.commission_plans,public.invoice_commission_assignments from public,anon,authenticated,service_role;
grant select on public.commission_plans,public.invoice_commission_assignments to authenticated;
create policy finance_read on public.commission_plans for select to authenticated using(private.commission_access(org_id));
create policy finance_read on public.invoice_commission_assignments for select to authenticated using(private.commission_access(org_id));

create function public.create_commission_plan(p_org_id uuid,p_salesperson_id uuid,p_name text,p_tiers jsonb)
returns uuid language plpgsql security definer set search_path='' as $$
declare target uuid;
begin
  if not private.is_org_staff(p_org_id) or not private.commission_access(p_org_id) then raise exception 'Commission management permission required';end if;
  insert into public.commission_plans(org_id,salesperson_id,name,tiers) values(p_org_id,p_salesperson_id,btrim(p_name),p_tiers) returning id into target;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'organization',p_org_id,'commission_plan_created','Created immutable salesperson commission plan');
  return target;
end;
$$;

create function public.assign_invoice_commission(p_org_id uuid,p_invoice_id uuid,p_plan_id uuid)
returns void language plpgsql security definer set search_path='' as $$
declare invoice public.invoices;
begin
  if not private.is_org_staff(p_org_id) or not private.commission_access(p_org_id) then raise exception 'Commission management permission required';end if;
  select * into invoice from public.invoices where org_id=p_org_id and id=p_invoice_id for update;
  if not found then raise exception 'Invoice unavailable';end if;
  if invoice.status in ('draft','cancelled') or invoice.amount_satang<=0 or invoice.vat_satang<>0
    or invoice.wht_satang<>0 or invoice.wht_rate_bps<>0 or invoice.quote_invoice_kind<>'lines'
    or invoice.quote_deposit_satang<>0 or invoice.quote_deposit_deduction_satang<>0
    or not exists(select 1 from public.invoice_snapshots where org_id=p_org_id and id=invoice.issued_snapshot_id and snapshot->>'kind'='operational_invoice')
    then raise exception 'Only issued ordinary invoices without VAT, withholding or deposits are supported';end if;
  if exists(select 1 from public.payment_allocations where org_id=p_org_id and invoice_id=p_invoice_id)
    or exists(select 1 from public.credit_notes where org_id=p_org_id and invoice_id=p_invoice_id)
    then raise exception 'Assign commission before any payment or credit note';end if;
  if exists(select 1 from public.invoice_commission_assignments where org_id=p_org_id and invoice_id=p_invoice_id and plan_id=p_plan_id) then return;end if;
  insert into public.invoice_commission_assignments(org_id,invoice_id,plan_id) values(p_org_id,p_invoice_id,p_plan_id);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'invoice',p_invoice_id,'commission_assigned','Assigned immutable salesperson commission plan');
end;
$$;

create function private.commission_earned(p_paid numeric,p_tiers jsonb) returns numeric
language sql immutable strict set search_path='' as $$
  select round(coalesce(sum(greatest(least(p_paid,coalesce(next_threshold,p_paid))-threshold,0)*rate/10000),0))
  from (select (value->>'from_satang')::numeric threshold,(value->>'rate_bps')::numeric rate,
    lead((value->>'from_satang')::numeric) over(order by ordinality) next_threshold
    from jsonb_array_elements(p_tiers) with ordinality) tiers;
$$;
revoke all on function private.commission_earned(numeric,jsonb) from public,anon,authenticated,service_role;

create function public.commission_report(p_org_id uuid,p_start date,p_end date) returns jsonb
language plpgsql stable security definer set search_path='' as $$
declare result jsonb;
begin
  if not private.commission_access(p_org_id) then raise exception 'Finance commission permission required';end if;
  if p_start is null or p_end is null or not isfinite(p_start) or not isfinite(p_end) or p_start>p_end
    or p_start<date '0100-01-01' or p_end>date '9999-12-31' then raise exception 'Invalid commission report period';end if;
  -- Daily net changes avoid arbitrary UUID ordering for allocations in one transaction.
  with daily as (
    select a.invoice_id,greatest((a.created_at at time zone 'Asia/Bangkok')::date,(p.paid_at at time zone 'Asia/Bangkok')::date) event_date,
      sum(a.amount_satang)::numeric paid
    from public.payment_allocations a join public.payments p on p.org_id=a.org_id and p.id=a.payment_id
    join public.invoice_commission_assignments assignment on assignment.org_id=a.org_id and assignment.invoice_id=a.invoice_id
    where a.org_id=p_org_id and p.verification_state='verified'
    group by a.invoice_id,event_date
  ), running as (
    select *,sum(paid) over(partition by invoice_id order by event_date) cumulative from daily
  ), earned as (
    select r.*,i.number,plan.name plan_name,plan.salesperson_id,
      private.commission_earned(greatest(0,least(r.cumulative,i.amount_satang)),plan.tiers) commission
    from running r join public.invoices i on i.org_id=p_org_id and i.id=r.invoice_id
    join public.invoice_commission_assignments assignment on assignment.org_id=p_org_id and assignment.invoice_id=i.id
    join public.commission_plans plan on plan.org_id=p_org_id and plan.id=assignment.plan_id
  ), changes as (
    select *,commission-coalesce(lag(commission) over(partition by invoice_id order by event_date),0) delta from earned
  )
  select coalesce(jsonb_agg(jsonb_build_object('invoice_id',invoice_id,'number',number,'salesperson_id',salesperson_id,
    'plan_name',plan_name,'date',event_date,'paid_satang',paid::text,'commission_satang',delta::text) order by event_date,invoice_id),'[]'::jsonb)
    into result from changes where event_date between p_start and p_end and (paid<>0 or delta<>0);
  return result;
end;
$$;
revoke all on function public.create_commission_plan(uuid,uuid,text,jsonb),public.assign_invoice_commission(uuid,uuid,uuid),public.commission_report(uuid,date,date) from public,anon,service_role;
grant execute on function public.create_commission_plan(uuid,uuid,text,jsonb),public.assign_invoice_commission(uuid,uuid,uuid),public.commission_report(uuid,date,date) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select table_name,column_name,'personal','unverified',true
from information_schema.columns
where table_schema='public' and table_name in ('commission_plans','invoice_commission_assignments');
