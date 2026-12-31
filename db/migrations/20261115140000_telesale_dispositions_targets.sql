-- Telesale: workspace-configurable call dispositions and per-agent daily targets.
-- A disposition is a workspace label on top of one built-in outcome, so statistics,
-- callbacks and do-not-call handling keep using the outcome.
create table public.telesale_dispositions (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  outcome text not null check(outcome in ('answered','no_answer','busy','wrong_number','callback','interested','not_interested','sale','dnc')),
  label_th text not null check(length(btrim(label_th)) between 1 and 80),
  label_en text not null check(length(btrim(label_en)) between 1 and 80),
  sort integer not null default 0 check(sort between 0 and 1000),
  active boolean not null default true,
  created_at timestamptz not null default now(),
  unique(org_id,id)
);
create index telesale_dispositions_org_idx on public.telesale_dispositions(org_id,active,sort,id);

create table public.telesale_targets (
  org_id uuid not null references public.organizations(id) on delete cascade,
  agent_id uuid not null,
  daily_calls integer not null default 0 check(daily_calls between 0 and 10000),
  daily_connects integer not null default 0 check(daily_connects between 0 and 10000),
  daily_conversions integer not null default 0 check(daily_conversions between 0 and 10000),
  primary key(org_id,agent_id),
  foreign key(org_id,agent_id) references public.memberships(org_id,user_id) on delete cascade
);

alter table public.telesale_calls add column disposition_id uuid,
  add foreign key(org_id,disposition_id) references public.telesale_dispositions(org_id,id);
create index telesale_calls_org_id_disposition_id_fk_idx on public.telesale_calls(org_id,disposition_id);
grant update(disposition_id) on public.telesale_calls to authenticated;

alter table public.telesale_dispositions enable row level security;
alter table public.telesale_dispositions force row level security;
alter table public.telesale_targets enable row level security;
alter table public.telesale_targets force row level security;
revoke all on public.telesale_dispositions,public.telesale_targets from public,anon,authenticated,service_role;
create trigger guard_tenant_identity before update on public.telesale_dispositions
  for each row execute function private.guard_tenant_identity();

grant select,insert on public.telesale_dispositions to authenticated;
grant update(label_th,label_en,sort,active) on public.telesale_dispositions to authenticated;
create policy telesale_read on public.telesale_dispositions for select to authenticated
  using(private.telesale_enabled(org_id));
create policy telesale_insert on public.telesale_dispositions for insert to authenticated
  with check(private.is_org_member(org_id) and private.is_org_staff(org_id));
create policy telesale_update on public.telesale_dispositions for update to authenticated
  using(private.is_org_member(org_id) and private.is_org_staff(org_id))
  with check(private.is_org_member(org_id) and private.is_org_staff(org_id));

-- Agents read their own target; only workspace administrators set targets.
grant select,insert on public.telesale_targets to authenticated;
grant update(daily_calls,daily_connects,daily_conversions) on public.telesale_targets to authenticated;
create policy telesale_read on public.telesale_targets for select to authenticated
  using(private.telesale_actor(org_id,agent_id));
create policy telesale_insert on public.telesale_targets for insert to authenticated
  with check(private.is_org_member(org_id) and private.is_org_staff(org_id) and private.telesale_assignee(org_id,agent_id));
create policy telesale_update on public.telesale_targets for update to authenticated
  using(private.is_org_member(org_id) and private.is_org_staff(org_id))
  with check(private.is_org_member(org_id) and private.is_org_staff(org_id));

-- Once a workspace has active dispositions, every newly recorded outcome must use one of them.
create function private.guard_telesale_call_disposition()
returns trigger language plpgsql set search_path='' as $$
begin
  if tg_op='UPDATE' then
    if (new.outcome,new.disposition_id) is not distinct from (old.outcome,old.disposition_id) then return new; end if;
  end if;
  if new.disposition_id is not null then
    if not exists(select 1 from public.telesale_dispositions d
      where d.org_id=new.org_id and d.id=new.disposition_id and d.active and d.outcome=new.outcome) then
      raise exception 'Call disposition must be an active workspace disposition for this outcome' using errcode='23514';
    end if;
  elsif new.outcome is not null and exists(select 1 from public.telesale_dispositions d where d.org_id=new.org_id and d.active) then
    raise exception 'Select a workspace call disposition' using errcode='23514';
  end if;
  return new;
end;
$$;
revoke all on function private.guard_telesale_call_disposition() from public,anon,authenticated,service_role;
create trigger guard_telesale_call_disposition before insert or update on public.telesale_calls
  for each row execute function private.guard_telesale_call_disposition();

-- Register the new columns in the privacy classification catalog.
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values
  ('telesale_calls', 'disposition_id', 'internal', 'unverified', true),
  ('telesale_dispositions', 'id', 'internal', 'unverified', true),
  ('telesale_dispositions', 'org_id', 'internal', 'unverified', true),
  ('telesale_dispositions', 'outcome', 'internal', 'unverified', true),
  ('telesale_dispositions', 'label_th', 'internal', 'unverified', true),
  ('telesale_dispositions', 'label_en', 'internal', 'unverified', true),
  ('telesale_dispositions', 'sort', 'internal', 'unverified', true),
  ('telesale_dispositions', 'active', 'internal', 'unverified', true),
  ('telesale_dispositions', 'created_at', 'internal', 'unverified', true),
  ('telesale_targets', 'org_id', 'internal', 'unverified', true),
  ('telesale_targets', 'agent_id', 'personal', 'unverified', true),
  ('telesale_targets', 'daily_calls', 'internal', 'unverified', true),
  ('telesale_targets', 'daily_connects', 'internal', 'unverified', true),
  ('telesale_targets', 'daily_conversions', 'internal', 'unverified', true);
