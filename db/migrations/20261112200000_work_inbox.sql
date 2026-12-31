-- Work inbox and review queue (issue #367, first slice). A member, or the AI agent acting in that member's
-- session, files a proposal. A proposal changes nothing by itself: an owner or admin approves or rejects it
-- with a reason through decide_work_proposal, and every decision is written to the audit log.
-- Assignments are the existing public.activities rows, so this slice adds no second task table.

create table public.work_proposals (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  proposed_by uuid not null references auth.users(id),
  source text not null check(source in ('agent','member')),
  title text not null check(length(btrim(title)) between 1 and 200),
  body text not null check(length(btrim(body)) between 1 and 4000),
  status text not null default 'pending' check(status in ('pending','approved','rejected')),
  decision_reason text check(length(btrim(decision_reason)) between 1 and 1000),
  decided_by uuid references auth.users(id),
  decided_at timestamptz,
  created_at timestamptz not null default now(),
  -- A pending proposal carries no decision; a decided one carries who, when and why.
  check((status='pending')=(decided_at is null) and (status='pending')=(decided_by is null) and (status='pending')=(decision_reason is null))
);
create index work_proposals_queue_idx on public.work_proposals(org_id,status,created_at desc);
create index work_proposals_proposer_idx on public.work_proposals(proposed_by,org_id,created_at desc);
create index work_proposals_decider_idx on public.work_proposals(decided_by);

alter table public.work_proposals enable row level security;
alter table public.work_proposals force row level security;
revoke all on public.work_proposals from anon,authenticated;
grant select,insert on public.work_proposals to authenticated;

-- Members read their own proposals; owners and admins read the whole queue.
create policy work_proposals_read on public.work_proposals for select to authenticated
  using(private.is_org_member(org_id) and (proposed_by=(select auth.uid()) or private.is_org_staff(org_id)));
-- A member files proposals only in their own name and only as pending. There is no update or delete grant.
create policy work_proposals_insert on public.work_proposals for insert to authenticated
  with check(private.is_org_member(org_id) and proposed_by=(select auth.uid()) and status='pending');

-- The only way a proposal leaves the queue. One decision per proposal, always with a reason.
create function public.decide_work_proposal(p_org_id uuid,p_proposal_id uuid,p_approve boolean,p_reason text)
returns void language plpgsql security definer set search_path='' as $$
declare
  actor uuid := auth.uid();
  reason text := btrim(coalesce(p_reason,''));
  proposal public.work_proposals;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may review proposals' using errcode='42501'; end if;
  if p_approve is null or length(reason) not between 1 and 1000 then
    raise exception 'A decision needs a reason of 1 to 1000 characters' using errcode='22023';
  end if;
  select * into proposal from public.work_proposals where id=p_proposal_id and org_id=p_org_id for update;
  if not found then raise exception 'Proposal not found' using errcode='P0002'; end if;
  if proposal.status<>'pending' then raise exception 'Proposal was already decided' using errcode='22023'; end if;
  update public.work_proposals
    set status=case when p_approve then 'approved' else 'rejected' end,decision_reason=reason,decided_by=actor,decided_at=now()
    where id=proposal.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,actor,'work_proposal',proposal.id,case when p_approve then 'proposal_approved' else 'proposal_rejected' end,
      case when p_approve then 'Approved' else 'Rejected' end||' a work proposal',
      jsonb_build_object('source',proposal.source,'proposed_by',proposal.proposed_by));
end;
$$;
revoke all on function public.decide_work_proposal(uuid,uuid,boolean,text) from public,anon,service_role;
grant execute on function public.decide_work_proposal(uuid,uuid,boolean,text) to authenticated;

-- Every new public column is registered in the privacy classification register. Proposals link to workspace
-- members and hold free text, so they start as personal and unreviewed.
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relkind='r' and c.relname='work_proposals'
on conflict do nothing;

-- Module access. Every built-in role holds it, as lib/rbac/modules.ts declares: a member reaches their own
-- inbox, and the review queue and the assignments overview stay with owners and admins.
insert into public.permissions(key,name_en,name_th) values ('work:access','Work inbox','กล่องงาน')
on conflict do nothing;
insert into public.role_permissions(role_key,permission_key) values
  ('owner','work:access'),('admin','work:access'),('accountant','work:access'),('sales','work:access'),
  ('telesale','work:access'),('warehouse','work:access'),('hr','work:access'),('clinic_staff','work:access'),
  ('practitioner','work:access'),('member','work:access')
on conflict do nothing;
