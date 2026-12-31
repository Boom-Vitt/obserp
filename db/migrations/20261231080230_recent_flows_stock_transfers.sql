-- Hospital scene flows (#944): stock transfers join the allowlist (commander, 2026-12-08), drawn as a trolley between the
-- pharmacy and the central store. Replaces the function from 20261231080220_recent_flows_own_rows.sql, which installs
-- that already ran it keep by name; the one change is the ('product','stock_transferred') pair under the inventory
-- module, so like every other row it needs inventory access, and other people's rows a desk, manager or approver right.
-- The transfer's audit row (written by 20261026120100_stock_transfers.sql) also holds the stores and the quantity; as
-- with every other row, only its module, kind, action and time leave the function.
create or replace function public.recent_flows(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare modules text[]; desks text[]; hr_unbound boolean; hr_role boolean;
begin
  if not private.is_org_member(p_org_id) then
    raise exception 'Flows access denied' using errcode='42501';
  end if;
  select coalesce(bool_or(b.role_key is null),false), coalesce(bool_or(b.role_key is null or b.active),false) into hr_unbound, hr_role
  from public.user_roles u left join public.staff_role_bindings b using(org_id,user_id,role_key)
  where u.org_id=p_org_id and u.user_id=(select auth.uid()) and u.role_key in ('owner','admin','hr_manager','hr');
  select coalesce(array_agg(distinct p.module) filter (where p.action='access'),'{}'),
    coalesce(array_agg(distinct p.module) filter (where p.action<>'access' and u.role_key<>'member'
      and (p.module<>'assistant' or u.role_key in ('owner','admin'))),'{}')
    into modules, desks
  from public.user_roles u
  join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
  join public.role_permissions v on v.role_key=u.role_key and split_part(v.permission_key,':',2) in ('access','edit','approve')
  cross join lateral (select split_part(v.permission_key,':',1) as module, split_part(v.permission_key,':',2) as action) p
  where u.org_id=p_org_id and u.user_id=(select auth.uid())
    and not exists(select from public.staff_role_bindings b where (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key));
  return jsonb_build_object('window_days',7,'cap',24,'hr_role',hr_role,'flows',coalesce((
    select jsonb_agg(jsonb_build_object('module',f.module,'kind',f.entity,'action',f.action,'at',f.created_at)
      order by f.created_at desc)
    from (
      select k.module,k.entity,k.action,a.created_at
      from (
        select k.*, k.module='hr' or k.module=any(desks) as desk from (values
          ('purchase_requisition','submitted','requisitions',false),
          ('purchase_order','received','purchases',false),
          ('purchase_order','bill_created','purchases',false),
          ('purchase_order','ocr_confirmed','purchases',false),
          ('stocktake','stocktake_posted','inventory',false),
          ('product','stock_transferred','inventory',false),
          ('quote','quote_converted','quotes',false),
          ('invoice','invoice_issued','finance',false),
          ('invoice','pos_checked_out','pos',false),
          ('payment_claim','payment_claim_submitted','finance',false),
          ('payment','payment_verified','finance',false),
          ('expense_claim','created','expenses',false),
          ('expense_claim','ocr_confirmed','expenses',false),
          ('agent_approval','agent_ocr_draft_confirmed','assistant',false),
          ('hr_leave_request','submitted','hr',false),
          ('hr_leave_request','approved','hr',false),
          ('hr_leave_request','rejected','hr',false),
          ('hr_overtime_request','submitted','hr',false),
          ('hr_overtime_request','approved','hr',false),
          ('hr_overtime_request','rejected','hr',false),
          ('payroll_run','posted','payroll',false),
          ('clinic_appointment','created','appointments',true)
        ) k(entity,action,module,clinical)
        where k.module=any(modules) and (not k.clinical or 'clinic'=any(modules)) and (k.module<>'hr' or hr_unbound)
      ) k
      cross join lateral (
        select l.created_at from public.audit_log l
        where l.org_id=p_org_id and l.entity=k.entity and l.action=k.action and l.created_at>=now()-interval '7 days'
          and (k.desk or l.actor_id=(select auth.uid()))
        order by l.created_at desc limit 24
      ) a
      order by a.created_at desc limit 24
    ) f),'[]'::jsonb));
end $$;
revoke all on function public.recent_flows(uuid) from public,anon,service_role;
grant execute on function public.recent_flows(uuid) to authenticated;
