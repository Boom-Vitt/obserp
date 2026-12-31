alter table public.payment_slips
  add column original_id uuid,
  add column original_name text,
  add column original_mime text,
  add column original_size integer,
  add column raster_id uuid,
  add column raster_mime text,
  add column raster_size integer,
  add constraint payment_slip_evidence_complete check (
    (original_id is null and original_name is null and original_mime is null and original_size is null and raster_id is null and raster_mime is null and raster_size is null)
    or (original_id is not null and original_name is not null and original_mime is not null and original_size is not null and raster_id is not null and raster_mime is not null and raster_size is not null
      and length(original_name) between 1 and 255 and original_name !~ '[[:cntrl:]/\\]'
      and original_mime in ('application/pdf','image/png','image/jpeg','image/webp') and original_size between 1 and 10485760
      and raster_mime in ('image/png','image/jpeg','image/webp') and raster_size between 1 and 3145728)
  );

create table public.payment_slip_corrections (
  id uuid primary key default gen_random_uuid(),
  slip_id uuid not null references public.payment_slips(id),
  org_id uuid not null references public.organizations(id) on delete cascade,
  created_by uuid not null references auth.users(id),
  revision integer not null check (revision > 0),
  amount_satang bigint not null check (amount_satang between 1 and 9007199254740991),
  transferred_on date not null check (transferred_on between date '1900-01-01' and date '2200-12-31'),
  reference text not null check (length(btrim(reference)) between 1 and 200 and reference !~ '[[:cntrl:]]'),
  reference_key text generated always as (upper(replace(reference, ' ', ''))) stored,
  reason text not null check (length(btrim(reason)) between 1 and 500 and reason !~ '[[:cntrl:]]'),
  created_at timestamptz not null default now(),
  unique(slip_id, revision)
);
create index payment_slip_corrections_org_idx on public.payment_slip_corrections(org_id);
create index payment_slip_corrections_author_idx on public.payment_slip_corrections(created_by);
create index payment_slip_corrections_identity_idx on public.payment_slip_corrections(org_id, transferred_on, amount_satang, reference_key);
alter table public.payment_slip_corrections enable row level security;
alter table public.payment_slip_corrections force row level security;
revoke all on public.payment_slip_corrections from public, anon, authenticated, service_role;
grant select on public.payment_slip_corrections to authenticated;
create policy finance_read on public.payment_slip_corrections for select to authenticated using (private.is_org_finance(org_id));

-- Historical identities remain reserved so corrections cannot make a duplicate reusable.
create function private.guard_payment_slip_identity() returns trigger
language plpgsql security definer set search_path = '' as $$
declare
  v_slip uuid;
  v_key text := upper(replace(new.reference, ' ', ''));
begin
  if not private.is_org_finance(new.org_id) or not private.has_any_module(new.org_id, array['finance']::text[]) then raise insufficient_privilege using message='Finance access required'; end if;
  if tg_table_name = 'payment_slips' then v_slip := new.id; else v_slip := new.slip_id; end if;
  perform pg_catalog.pg_advisory_xact_lock(pg_catalog.hashtextextended(new.org_id::text || ':' || (new.transferred_on - date '1900-01-01')::text || ':' || new.amount_satang::text || ':' || v_key,339));
  if exists(select 1 from public.payment_slips s where s.org_id=new.org_id and s.id<>v_slip and s.transferred_on=new.transferred_on and s.amount_satang=new.amount_satang and s.reference_key=v_key)
    or exists(select 1 from public.payment_slip_corrections c where c.org_id=new.org_id and c.slip_id<>v_slip and c.transferred_on=new.transferred_on and c.amount_satang=new.amount_satang and c.reference_key=v_key) then
    raise unique_violation using message='Duplicate slip identity';
  end if;
  return new;
end $$;
revoke all on function private.guard_payment_slip_identity() from public, anon, authenticated, service_role;
create trigger payment_slip_identity before insert on public.payment_slips for each row execute function private.guard_payment_slip_identity();
create trigger payment_slip_correction_identity before insert on public.payment_slip_corrections for each row execute function private.guard_payment_slip_identity();

create function public.correct_payment_slip(p_org_id uuid,p_slip_id uuid,p_revision integer,p_amount_satang bigint,p_transferred_on date,p_reference text,p_reason text)
returns integer language plpgsql security definer set search_path = '' as $$
declare v_revision integer;
begin
  if not private.is_org_finance(p_org_id) or not private.has_any_module(p_org_id, array['finance']::text[]) then raise insufficient_privilege using message='Finance access required'; end if;
  perform 1 from public.payment_slips where id=p_slip_id and org_id=p_org_id for update;
  if not found then raise no_data_found using message='Slip unavailable'; end if;
  select coalesce(max(revision),0) into v_revision from public.payment_slip_corrections where slip_id=p_slip_id and org_id=p_org_id;
  if p_revision is null or p_revision<>v_revision then raise serialization_failure using message='Slip changed; reload before correcting'; end if;
  insert into public.payment_slip_corrections(slip_id,org_id,created_by,revision,amount_satang,transferred_on,reference,reason)
    values(p_slip_id,p_org_id,auth.uid(),v_revision+1,p_amount_satang,p_transferred_on,btrim(p_reference),btrim(p_reason));
  return v_revision+1;
end $$;
revoke all on function public.correct_payment_slip(uuid,uuid,integer,bigint,date,text,text) from public,anon,service_role;
grant execute on function public.correct_payment_slip(uuid,uuid,integer,bigint,date,text,text) to authenticated;

create view public.payment_slip_current with (security_invoker=true) as
select s.id,s.org_id,s.created_at,s.created_by,s.source_sha256,s.raster_sha256,
  coalesce(c.amount_satang,s.amount_satang) as amount_satang,
  coalesce(c.transferred_on,s.transferred_on) as transferred_on,
  coalesce(c.reference,s.reference) as reference,coalesce(c.revision,0) as revision,
  s.original_id,s.original_name,s.original_mime,s.original_size,s.raster_id,s.raster_mime,s.raster_size
from public.payment_slips s left join lateral (
  select amount_satang,transferred_on,reference,revision from public.payment_slip_corrections where slip_id=s.id and org_id=s.org_id order by revision desc limit 1
) c on true;
revoke all on public.payment_slip_current from public,anon,service_role;
grant select on public.payment_slip_current to authenticated;

create function public.payment_slip_match_groups(p_org_id uuid,p_amount_satang bigint)
returns table(kind text,invoice_ids uuid[],numbers text[],outstanding_satang bigint,applied_satang bigint)
language sql stable security invoker set search_path = '' as $$
  with recursive candidates as materialized (
    select i.id,i.number,i.client_id,b.outstanding_satang,i.due_date
    from public.invoices i join public.invoice_balances b on b.invoice_id=i.id and b.org_id=i.org_id
    where i.org_id=p_org_id and private.is_org_finance(p_org_id) and p_amount_satang between 1 and 9007199254740991
      and i.issued_snapshot_id is not null and i.status not in ('draft','cancelled') and b.outstanding_satang>0
    order by (b.outstanding_satang=p_amount_satang) desc,i.due_date nulls last,i.id limit 50
  ), combinations as (
    select array[c.id] as ids,array[c.number] as nums,c.client_id,c.id as last_id,c.outstanding_satang as total from candidates c where c.outstanding_satang<p_amount_satang
    union all
    select a.ids||c.id,a.nums||c.number,a.client_id,c.id,a.total+c.outstanding_satang
      from combinations a join candidates c on c.client_id=a.client_id and c.id>a.last_id
      where cardinality(a.ids)<3 and c.outstanding_satang<=p_amount_satang-a.total
  ), matches as (
    select case when c.outstanding_satang=p_amount_satang then 'exact' else 'partial' end as kind,
      array[c.id] as ids,array[c.number] as nums,c.outstanding_satang as total
    from candidates c where c.outstanding_satang>=p_amount_satang
    union all
    select 'combined',ids,nums,total from combinations where cardinality(ids)>1 and total=p_amount_satang
  )
  select kind,ids,nums,total,p_amount_satang from matches
  order by case kind when 'exact' then 0 when 'combined' then 1 else 2 end,total,ids limit 11
$$;
revoke all on function public.payment_slip_match_groups(uuid,bigint) from public,anon,service_role;
grant execute on function public.payment_slip_match_groups(uuid,bigint) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select table_name,column_name,
  case when column_name in ('amount_satang','transferred_on','reference','reference_key','reason','original_name','created_by') then 'personal' else 'internal' end,
  case when column_name in ('amount_satang','transferred_on','reference','reference_key','reason','original_name','created_by') then 'unverified' else 'metadata' end,true
from information_schema.columns where table_schema='public' and table_name in ('payment_slips','payment_slip_corrections')
on conflict (table_name,column_name) do nothing;
comment on table public.payment_slip_corrections is 'Append-only human corrections; earlier identities remain duplicate-protected. No financial posting.';
comment on view public.payment_slip_current is 'Latest human review with original evidence metadata. No bank authenticity verification.';

insert into private.guardrail_table_rules values
 ('public','payment_slip_corrections','module','{finance}','{finance}','Finance slip corrections; writes require version-checked command');
create policy guardrail_session on public.payment_slip_corrections as restrictive for all to authenticated
 using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.payment_slip_corrections as restrictive for select to authenticated
 using (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_insert on public.payment_slip_corrections as restrictive for insert to authenticated
 with check (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_update on public.payment_slip_corrections as restrictive for update to authenticated
 using (private.has_any_module(org_id,'{finance}'::text[])) with check (private.has_any_module(org_id,'{finance}'::text[]));
create policy guardrail_module_delete on public.payment_slip_corrections as restrictive for delete to authenticated
 using (private.has_any_module(org_id,'{finance}'::text[]));
