-- Item 63 follow-up: an owner or admin without a site binding could not convert a quote or deal whose source has a
-- site code. crm_site_allowed (20261231006350) hid site-coded clients and deals from them, and erp_convert_sale's
-- source-site checks required a binding that lists the site. Matrix line 80 gives owner and admin (exec_platform)
-- group and system scope, and the quote list already treats their unbound grants as org-wide (20261231006390), as
-- 20261231006398 now does for Longstay. So an unbound owner or admin passes those site checks. The operating-site
-- view they pick still filters, every other role still needs a binding that lists the site, and a bound owner or
-- admin keeps the scope that binding signs. Pinned by supabase/tests/sale_conversion_owner_scope.sql.
create function private.erp_owner_org_wide(p_org uuid, p_modules text[], p_action text) returns boolean
language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org) and exists (
    select from public.user_roles u
    join unnest(p_modules) m(module) on true
    join public.role_permissions v on v.role_key=u.role_key and v.permission_key=m.module||':access'
    join public.role_permissions g on g.role_key=u.role_key and g.permission_key=m.module||':'||p_action
    where u.org_id=p_org and u.user_id=(select auth.uid()) and u.role_key in ('owner','admin')
      and not exists(select from public.staff_role_bindings b where b.org_id=u.org_id and b.user_id=u.user_id and b.role_key=u.role_key))
$$;
revoke all on function private.erp_owner_org_wide(uuid,text[],text) from public,anon,service_role;
grant execute on function private.erp_owner_org_wide(uuid,text[],text) to authenticated;

CREATE OR REPLACE FUNCTION private.crm_site_allowed(p_org uuid, p_module text, p_site text, p_action text DEFAULT 'access'::text, p_unbound_only boolean DEFAULT false)
 RETURNS boolean
 LANGUAGE sql
 STABLE SECURITY DEFINER
 SET search_path TO ''
AS $function$
  with operating as materialized (select private.effective_operating_site(p_org) as site)
  select private.is_org_member(p_org) and exists (
    select from public.user_roles u
    join public.roles r on r.key=u.role_key and (r.org_id is null or r.org_id=u.org_id)
    join public.role_permissions a on a.role_key=u.role_key and a.permission_key=p_module||':access'
    join public.role_permissions g on g.role_key=u.role_key and g.permission_key=p_module||':'||p_action
    left join public.staff_role_bindings b on (b.org_id,b.user_id,b.role_key)=(u.org_id,u.user_id,u.role_key)
    cross join operating o
    where u.org_id=p_org and u.user_id=(select auth.uid()) and (b.role_key is null or b.active)
      and (not p_unbound_only or b.role_key is null)
      and (o.site is null or b.role_key is null or o.site=any(b.site_codes))
      and (p_site is null or ((p_site=any(b.site_codes) or (b.role_key is null and u.role_key in ('owner','admin'))) and p_site=coalesce(o.site,p_site))))
$function$

;

CREATE OR REPLACE FUNCTION public.erp_convert_sale(p_org_id uuid, p_source_type text, p_source_id uuid, p_target text)
 RETURNS jsonb
 LANGUAGE plpgsql
 SET search_path TO ''
AS $function$
declare client uuid; site text; branch text; description text; amount bigint; target_id uuid; saved_amount bigint; module text;
  credit jsonb; currency_code text; acceptable boolean; previous_invoice uuid; c public.clients;
begin
  if p_target is null or p_source_type is null or p_source_id is null or p_target not in ('invoice','longstay') or p_source_type not in ('deal','quote') then
    raise exception 'Unknown conversion' using errcode='23514';
  end if;
  module:=case p_target when 'invoice' then 'finance' else 'longstay' end;
  if not private.workspace_sso_allowed(p_org_id) or not private.session_assurance_allowed()
    or not private.has_module_action(p_org_id,p_source_type||'s','access') or not private.has_module_action(p_org_id,module,'create') then raise insufficient_privilege; end if;
  -- Serialize conversions from the same source. The source and client SELECTs retain caller RLS.
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text||':'||p_source_type||':'||p_source_id::text,0));
  if p_source_type='quote' then
    select q.client_id,q.number,q.total_satang,q.branch_code,to_jsonb(q)->>'site_code',q.status in ('accepted','converted'),q.converted_invoice_id,coalesce(to_jsonb(q)->>'currency_code','THB')
      into client,description,amount,branch,site,acceptable,previous_invoice,currency_code
      from public.quotes q where q.org_id=p_org_id and q.id=p_source_id;
  else
    select d.client_id,d.title,d.value_satang,d.home_branch,to_jsonb(d)->>'site_code',d.stage='won',d.currency
      into client,description,amount,branch,site,acceptable,currency_code
      from public.deals d where d.org_id=p_org_id and d.id=p_source_id;
  end if;
  if client is null then raise insufficient_privilege; end if;
  select * into c from public.clients where org_id=p_org_id and id=client;
  if not found then raise insufficient_privilege; end if;
  site:=coalesce(site,to_jsonb(c)->>'site_code',branch,c.home_branch);
  if not (private.erp_owner_org_wide(p_org_id,array[p_source_type||'s'],'access') or private.erp_scope_allows(p_org_id,array[p_source_type||'s'],'access',array_remove(array[site],null),'{}'))
    or not (private.erp_owner_org_wide(p_org_id,array[module],'create') or private.erp_scope_allows(p_org_id,array[module],'create',array_remove(array[site],null),'{}'))
    or (p_target='longstay' and not private.longstay_org_wide(p_org_id,'create') and not private.erp_scope_allows(p_org_id,array[module],'create','{LONGSTAY}','{}')) then
    raise insufficient_privilege; end if;
  if p_target='invoice' then
    select id,amount_satang into target_id,saved_amount from public.invoices where org_id=p_org_id and
      ((p_source_type='deal' and converted_deal_id=p_source_id) or (p_source_type='quote' and id=previous_invoice and quote_invoice_sealed
        and not exists(select from public.quote_items where org_id=p_org_id and quote_id=p_source_id and quantity>invoiced_quantity)));
  else
    select id,proposed_satang into target_id,saved_amount from public.hospital_longstay_contracts where org_id=p_org_id and
      ((p_source_type='deal' and source_deal_id=p_source_id) or (p_source_type='quote' and source_quote_id=p_source_id));
  end if;
  if target_id is null then
    if not acceptable or currency_code is distinct from 'THB' then raise exception 'Ineligible source' using errcode='23514'; end if;
    if amount not between 1 and 9007199254740991 then raise exception 'Invalid source value' using errcode='23514'; end if;
    credit:=public.client_credit_status(p_org_id,client);
    if credit is null then raise insufficient_privilege; end if;
    if credit->>'policy'='block' and ((credit->>'outstandingSatang')::numeric+amount>(credit->>'creditLimitSatang')::numeric
      or (credit->>'oldestOverdueDays')::integer>(credit->>'overdueLimitDays')::integer) then
      raise exception 'Credit hold' using errcode='23514',constraint='erp_credit_hold'; end if;
    if p_target='longstay' then
      -- Draft commercial offer only. Do not book a bed, assign tax treatment, or recognize a receipt.
      insert into public.hospital_longstay_contracts(org_id,contract_no,branch_code,resident_ref,unit_ref,package_code,start_date,
          vatable_monthly_satang,exempt_monthly_satang,source_quote_id,source_deal_id,source_site_code,proposed_satang)
        values(p_org_id,'LS-'||p_source_type||'-'||p_source_id,coalesce(branch,'00000'),client::text,'UNASSIGNED','UNASSIGNED',
          (now() at time zone 'Asia/Bangkok')::date,0,0,case when p_source_type='quote' then p_source_id end,
          case when p_source_type='deal' then p_source_id end,site,amount) returning id into target_id;
    elsif p_source_type='quote' then
      target_id:=public.convert_accepted_quote(p_org_id,p_source_id,p_source_id,null,null,null);
      select amount_satang into strict amount from public.invoices where org_id=p_org_id and id=target_id;
    else
      insert into public.invoices(org_id,client_id,number,branch_code,converted_deal_id)
        values(p_org_id,client,'DRAFT-'||gen_random_uuid(),branch,p_source_id) returning id into target_id;
      insert into public.invoice_items(org_id,invoice_id,description,quantity,unit_price_satang)
        values(p_org_id,target_id,description,1,amount);
    end if;
  else amount:=saved_amount;
  end if;
  return jsonb_build_object('source_id',p_source_id,'target',p_target,'record_ref',target_id,'total_satang',amount);
end $function$

;
