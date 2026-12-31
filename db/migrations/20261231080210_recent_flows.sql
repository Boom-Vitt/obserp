-- Hospital scene flows (#944): the newest real records moving between departments, read from audit_log.
-- Read only. Returns module, kind, action and time per row: never an id, actor, email, summary, meta, amount or
-- name. Default deny: only the (kind, action) pairs listed here, each tied to the module whose page lists it.
-- Fails closed: private.is_org_member also requires session assurance and the workspace's single sign-on.
-- audit_log rows carry no site, so they are org-wide records: as the kernel's AuthorizeOrgWide, a module's rows need
-- an unbound grant of the caller holding <module>:access. A grant bound to sites (owner and admin included) reaches
-- only its sites and gives no rows here: a branch-bound viewer gets nothing for that module (named gap: audit rows
-- cannot be tied to a branch). Clinical kinds also need an unbound clinic:access grant (the patient registry).
-- HR roles (commander, 2026-12-08): owner, admin, HR manager or HR staff ('hr'), checked here once. HR desk kinds
-- (leave and overtime) need an unbound HR role; the hr read key alone, as an accountant holds it, gives none. hr_role
-- tells the scene whether the caller holds an HR role at all (bound or not; a pending binding blocks it): only then
-- does it draw people by position from the HR directory. Payroll follows the payroll desk's own key, no extra rule.
-- Window 7 days, cap 24, newest first. Each pair is one bounded range scan on ops_audit_filters
-- (org_id, entity, action, created_at desc, id), so the cost is at most 21 x 24 index rows.
create function public.recent_flows(p_org_id uuid)
returns jsonb language plpgsql stable security definer set search_path='' as $$
declare modules text[]; hr_unbound boolean; hr_role boolean;
begin
  if not private.is_org_member(p_org_id) then
    raise exception 'Flows access denied' using errcode='42501';
  end if;
  select coalesce(bool_or(b.role_key is null),false), coalesce(bool_or(b.role_key is null or b.active),false) into hr_unbound, hr_role
  from public.user_roles u left join public.staff_role_bindings b using(org_id,user_id,role_key)
  where u.org_id=p_org_id and u.user_id=(select auth.uid()) and u.role_key in ('owner','admin','hr_manager','hr');
  select coalesce(array_agg(distinct split_part(v.permission_key,':',1)),'{}') into modules
  from public.user_roles u
  join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
  join public.role_permissions v on v.role_key=u.role_key and v.permission_key like '%:access'
  where u.org_id=p_org_id and u.user_id=(select auth.uid())
    and not exists(select from public.staff_role_bindings b where (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key));
  return jsonb_build_object('window_days',7,'cap',24,'hr_role',hr_role,'flows',coalesce((
    select jsonb_agg(jsonb_build_object('module',f.module,'kind',f.entity,'action',f.action,'at',f.created_at)
      order by f.created_at desc)
    from (
      select k.module,k.entity,k.action,a.created_at
      from (
        select * from (values
          ('purchase_requisition','submitted','requisitions',false),
          ('purchase_order','received','purchases',false),
          ('purchase_order','bill_created','purchases',false),
          ('purchase_order','ocr_confirmed','purchases',false),
          ('stocktake','stocktake_posted','inventory',false),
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
        order by l.created_at desc limit 24
      ) a
      order by a.created_at desc limit 24
    ) f),'[]'::jsonb));
end $$;
revoke all on function public.recent_flows(uuid) from public,anon,service_role;
grant execute on function public.recent_flows(uuid) to authenticated;
