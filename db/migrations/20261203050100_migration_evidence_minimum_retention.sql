-- Owner decision (#790): legacy migration evidence is kept for at least five years (1825 days), in
-- line with the accounting record period. A period is still optional: no setting keeps the
-- evidence. The floor is a conservative choice, not a legal ruling.
--
-- A workspace that already set a shorter period is raised to the floor first, with an audit entry,
-- so the constraint below holds and no evidence becomes due early.

with raised as (
  update public.personal_data_retention set retain_days=1825,updated_at=now()
    where category='migration_evidence' and retain_days<1825
    returning org_id
)
insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
select org_id,null,'privacy_personal_data',null,'retention_updated','Personal data retention_updated',
  jsonb_build_object('category','migration_evidence','days',1825,'reason','five-year minimum for migration evidence (#790)')
from raised;

alter table public.personal_data_retention add constraint personal_data_retention_migration_evidence_minimum
  check(category<>'migration_evidence' or retain_days>=1825);

-- As in 20261202098200_clinical_retention_erasure.sql, plus the migration evidence floor.
create or replace function public.set_personal_data_retention(p_org uuid,p_category text,p_days integer) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org) then raise exception 'Personal data settings denied' using errcode='42501'; end if;
  -- Expense receipts are accounting evidence: the floor is a conservative choice, not a legal ruling.
  -- Approval records share the 90-day floor of the tool-call trail; it also keeps the current
  -- month's agent budget reservations intact. Migration evidence keeps the five-year accounting period.
  if p_category is null or p_category not in ('leads','lead_submissions','contacts','channel_messages','agent_tool_calls','assistant_threads','project_attachments',
      'former_members','ticket_attachments','expense_attachments','ocr_artifacts','telesale_call_notes','assistant_memories','assistant_approvals',
      'migration_evidence','clinical_records')
    or (p_days is not null and p_days not between 1 and 36500) or (p_category in ('agent_tool_calls','assistant_approvals') and p_days<90)
    or (p_category='expense_attachments' and p_days<3650) or (p_category='migration_evidence' and p_days<1825) then
    raise exception 'Invalid retention setting' using errcode='22023';
  end if;
  perform 1 from public.organizations where id=p_org for update;
  if p_days is null then delete from public.personal_data_retention where org_id=p_org and category=p_category;
  else
    insert into public.personal_data_retention(org_id,category,retain_days,updated_by) values(p_org,p_category,p_days,auth.uid())
      on conflict(org_id,category) do update set retain_days=excluded.retain_days,updated_by=excluded.updated_by,updated_at=now();
  end if;
  perform private.personal_data_audit(p_org,'retention_updated',null,jsonb_build_object('category',p_category,'days',p_days));
end $$;
revoke all on function public.set_personal_data_retention(uuid,text,integer) from public,anon,service_role;
grant execute on function public.set_personal_data_retention(uuid,text,integer) to authenticated;
