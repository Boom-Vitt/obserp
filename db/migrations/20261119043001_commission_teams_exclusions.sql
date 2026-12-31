do $legacy_filename$
declare legacy_applied boolean := false;
begin
  if to_regclass('public.erp_schema_migrations') is not null then
    execute $journal$select exists(select 1 from public.erp_schema_migrations
      where filename='20261118050000_commission_teams_exclusions.sql')$journal$ into legacy_applied;
  end if;
  if legacy_applied then return; end if;
  if to_regclass('supabase_migrations.schema_migrations') is not null then
    execute $journal$select exists(select 1 from supabase_migrations.schema_migrations
      where version='20261118050000' and name='commission_teams_exclusions')$journal$ into legacy_applied;
    if legacy_applied then
      if to_regclass('public.commission_plan_members') is null then
        raise exception 'Commission migration history does not match the installed schema';
      end if;
      return;
    end if;
  end if;

-- Team plans, product exclusions, monthly tiers and taxed invoices for sales commissions.
create table public.commission_plan_members (
  org_id uuid not null references public.organizations(id) on delete cascade,
  plan_id uuid not null,
  user_id uuid not null,
  share_bps integer not null check(share_bps between 1 and 10000),
  primary key(org_id,plan_id,user_id),
  foreign key(org_id,plan_id) references public.commission_plans(org_id,id) on delete cascade,
  foreign key(org_id,user_id) references public.memberships(org_id,user_id) on delete restrict
);
create index commission_plan_members_user_idx on public.commission_plan_members(org_id,user_id);
create table public.commission_plan_excluded_products (
  org_id uuid not null references public.organizations(id) on delete cascade,
  plan_id uuid not null,
  product_id uuid not null,
  primary key(org_id,plan_id,product_id),
  foreign key(org_id,plan_id) references public.commission_plans(org_id,id) on delete cascade,
  -- Products with invoice lines cannot be deleted, so a cascade never changes a calculated commission.
  foreign key(org_id,product_id) references public.products(org_id,id) on delete cascade
);
create index commission_plan_excluded_product_idx on public.commission_plan_excluded_products(org_id,product_id);
alter table public.commission_plan_members enable row level security;
alter table public.commission_plan_members force row level security;
alter table public.commission_plan_excluded_products enable row level security;
alter table public.commission_plan_excluded_products force row level security;
revoke all on public.commission_plan_members,public.commission_plan_excluded_products from public,anon,authenticated,service_role;
grant select on public.commission_plan_members,public.commission_plan_excluded_products to authenticated;
create policy finance_read on public.commission_plan_members for select to authenticated using(private.commission_access(org_id));
create policy finance_read on public.commission_plan_excluded_products for select to authenticated using(private.commission_access(org_id));

-- Existing individual plans become one-member plans holding the full share.
insert into public.commission_plan_members(org_id,plan_id,user_id,share_bps)
  select org_id,id,salesperson_id,10000 from public.commission_plans;
alter table public.commission_plans drop column salesperson_id;
alter table public.commission_plans add column tier_basis text not null default 'invoice' check(tier_basis in ('invoice','month'));

drop function public.create_commission_plan(uuid,uuid,text,jsonb);
create function public.create_commission_plan(p_org_id uuid,p_name text,p_tiers jsonb,p_members jsonb,p_tier_basis text,p_excluded_product_ids uuid[])
returns uuid language plpgsql security definer set search_path='' as $$
declare target uuid;
begin
  if not private.is_org_staff(p_org_id) or not private.commission_access(p_org_id) then raise exception 'Commission management permission required';end if;
  if p_members is null or jsonb_typeof(p_members)<>'array' or jsonb_array_length(p_members) not between 1 and 20
    or coalesce(cardinality(p_excluded_product_ids),0)>200 then raise exception 'Invalid commission plan members or exclusions';end if;
  insert into public.commission_plans(org_id,name,tiers,tier_basis) values(p_org_id,btrim(p_name),p_tiers,p_tier_basis) returning id into target;
  insert into public.commission_plan_members(org_id,plan_id,user_id,share_bps)
    select p_org_id,target,(member->>'user_id')::uuid,(member->>'share_bps')::integer from jsonb_array_elements(p_members) member;
  if (select sum(share_bps) from public.commission_plan_members where org_id=p_org_id and plan_id=target)<>10000 then
    raise exception 'Commission plan shares must total 100 percent';end if;
  insert into public.commission_plan_excluded_products(org_id,plan_id,product_id)
    select distinct p_org_id,target,product from unnest(coalesce(p_excluded_product_ids,'{}'::uuid[])) product;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'organization',p_org_id,'commission_plan_created','Created immutable commission plan');
  return target;
end;
$$;

create or replace function public.assign_invoice_commission(p_org_id uuid,p_invoice_id uuid,p_plan_id uuid)
returns void language plpgsql security definer set search_path='' as $$
declare invoice public.invoices;
begin
  if not private.is_org_staff(p_org_id) or not private.commission_access(p_org_id) then raise exception 'Commission management permission required';end if;
  select * into invoice from public.invoices where org_id=p_org_id and id=p_invoice_id for update;
  if not found then raise exception 'Invoice unavailable';end if;
  if invoice.status in ('draft','cancelled') or invoice.amount_satang<=0 or invoice.quote_invoice_kind<>'lines'
    or invoice.quote_deposit_satang<>0 or invoice.quote_deposit_deduction_satang<>0
    or not exists(select 1 from public.invoice_snapshots where org_id=p_org_id and id=invoice.issued_snapshot_id and snapshot->>'kind'='operational_invoice')
    then raise exception 'Only issued ordinary invoices without deposits are supported';end if;
  if exists(select 1 from public.payment_allocations where org_id=p_org_id and invoice_id=p_invoice_id)
    or exists(select 1 from public.credit_notes where org_id=p_org_id and invoice_id=p_invoice_id)
    then raise exception 'Assign commission before any payment or credit note';end if;
  if exists(select 1 from public.invoice_commission_assignments where org_id=p_org_id and invoice_id=p_invoice_id and plan_id=p_plan_id) then return;end if;
  insert into public.invoice_commission_assignments(org_id,invoice_id,plan_id) values(p_org_id,p_invoice_id,p_plan_id);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'invoice',p_invoice_id,'commission_assigned','Assigned immutable commission plan');
end;
$$;

-- Odd in the paid amount: a month whose net paid revenue is negative reverses from the lowest tier.
create or replace function private.commission_earned(p_paid numeric,p_tiers jsonb) returns numeric
language sql immutable strict set search_path='' as $$
  select sign(p_paid)*round(coalesce(sum(greatest(least(abs(p_paid),coalesce(next_threshold,abs(p_paid)))-threshold,0)*rate/10000),0))
  from (select (value->>'from_satang')::numeric threshold,(value->>'rate_bps')::numeric rate,
    lead((value->>'from_satang')::numeric) over(order by ordinality) next_threshold
    from jsonb_array_elements(p_tiers) with ordinality) tiers;
$$;

create or replace function public.commission_report(p_org_id uuid,p_start date,p_end date) returns jsonb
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
  ), revenue as (
    -- Paid revenue: allocated cash scaled to the pre-VAT base (cash due is net of withholding),
    -- then to the share of line value that the plan does not exclude.
    select r.invoice_id,r.event_date,r.paid,i.number,plan.id plan_id,plan.name plan_name,plan.tiers,plan.tier_basis,
      greatest(0,least(r.cumulative,i.amount_satang))*(i.total_satang-i.vat_satang)*lines.eligible/(i.amount_satang*lines.total) commissionable
    from running r join public.invoices i on i.org_id=p_org_id and i.id=r.invoice_id
    join public.invoice_commission_assignments assignment on assignment.org_id=p_org_id and assignment.invoice_id=i.id
    join public.commission_plans plan on plan.org_id=p_org_id and plan.id=assignment.plan_id
    cross join lateral(
      select coalesce(nullif(sum(l.amount_satang),0),1) total,
        case when coalesce(sum(l.amount_satang),0)=0 then 1 else coalesce(sum(l.amount_satang) filter(where not exists(
          select 1 from public.commission_plan_excluded_products e where e.org_id=p_org_id and e.plan_id=plan.id and e.product_id=l.product_id)),0) end eligible
      from public.invoice_items l where l.org_id=p_org_id and l.invoice_id=i.id) lines
  ), steps as (
    select *,commissionable-coalesce(lag(commissionable) over(partition by invoice_id order by event_date),0) step,
      case when tier_basis='month' then plan_id::text||to_char(event_date,'YYYYMM') else invoice_id::text end bucket
    from revenue
  ), earned as (
    select *,private.commission_earned(sum(step) over(partition by bucket order by event_date,invoice_id),tiers) commission from steps
  ), changes as (
    select *,commission-coalesce(lag(commission) over(partition by bucket order by event_date,invoice_id),0) delta from earned
  ), shares as (
    -- Whole satang per member; the largest share absorbs the remainder so every row sums exactly.
    select c.*,m.user_id,trunc(c.paid*m.share_bps/10000) part_paid,trunc(c.delta*m.share_bps/10000) part_delta,
      row_number() over(partition by c.invoice_id,c.event_date order by m.share_bps desc,m.user_id) rank
    from changes c join public.commission_plan_members m on m.org_id=p_org_id and m.plan_id=c.plan_id
    where c.event_date between p_start and p_end and (c.paid<>0 or c.delta<>0)
  ), split as (
    select *,part_paid+case when rank=1 then paid-sum(part_paid) over(partition by invoice_id,event_date) else 0 end member_paid,
      part_delta+case when rank=1 then delta-sum(part_delta) over(partition by invoice_id,event_date) else 0 end member_delta
    from shares
  )
  select coalesce(jsonb_agg(jsonb_build_object('invoice_id',invoice_id,'number',number,'salesperson_id',user_id,
    'plan_name',plan_name,'date',event_date,'paid_satang',member_paid::text,'commission_satang',member_delta::text) order by event_date,invoice_id,user_id),'[]'::jsonb)
    into result from split;
  return result;
end;
$$;
revoke all on function public.create_commission_plan(uuid,text,jsonb,jsonb,text,uuid[]) from public,anon,service_role;
grant execute on function public.create_commission_plan(uuid,text,jsonb,jsonb,text,uuid[]) to authenticated;

delete from public.privacy_classification where table_name='commission_plans' and column_name='salesperson_id';
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select table_name,column_name,'personal','unverified',true
from information_schema.columns
where table_schema='public' and (table_name in ('commission_plan_members','commission_plan_excluded_products')
  or (table_name='commission_plans' and column_name='tier_basis'));

end;
$legacy_filename$;
