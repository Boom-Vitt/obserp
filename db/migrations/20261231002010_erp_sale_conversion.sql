-- Source references on the actual drafts keep retries stable, including after renumbering.
create unique index if not exists erp_deal_tenant_id on public.deals(org_id,id);
alter table public.invoices add column converted_deal_id uuid,
  add foreign key (org_id,converted_deal_id) references public.deals(org_id,id),
  add unique(org_id,converted_deal_id);
alter table public.hospital_longstay_contracts add column source_quote_id uuid,
  add column source_deal_id uuid, add column source_site_code text, add column proposed_satang bigint check(proposed_satang>0),
  add foreign key (org_id,source_quote_id) references public.quotes(org_id,id),
  add foreign key (org_id,source_deal_id) references public.deals(org_id,id),
  add check(num_nonnulls(source_quote_id,source_deal_id)<=1),
  add unique(org_id,source_quote_id),add unique(org_id,source_deal_id);
grant insert(source_quote_id,source_deal_id,source_site_code,proposed_satang) on public.hospital_longstay_contracts to authenticated;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
 ('invoices','converted_deal_id','internal','unverified',true),
 ('hospital_longstay_contracts','source_quote_id','internal','unverified',true),
 ('hospital_longstay_contracts','source_deal_id','internal','unverified',true),
 ('hospital_longstay_contracts','source_site_code','internal','unverified',true),
 ('hospital_longstay_contracts','proposed_satang','internal','unverified',true);

create function public.erp_convert_sale(p_org_id uuid,p_source_type text,p_source_id uuid,p_target text)
returns jsonb language plpgsql security invoker set search_path='' as $$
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
  if not private.erp_scope_allows(p_org_id,array[p_source_type||'s'],'access',array_remove(array[site],null),'{}')
    or not private.erp_scope_allows(p_org_id,array[module],'create',array_remove(array[site],null),'{}')
    or (p_target='longstay' and not private.erp_scope_allows(p_org_id,array[module],'create','{LONGSTAY}','{}')) then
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
end $$;
revoke all on function public.erp_convert_sale(uuid,text,uuid,text) from public,anon,service_role;
grant execute on function public.erp_convert_sale(uuid,text,uuid,text) to authenticated;

-- The original contract table predates the longstay module. Keep the generic
-- action trigger and the existing tenant, session, immutable-column and SSO policies.
update private.guardrail_table_rules set read_modules='{longstay}',write_modules='{longstay}'
where schema_name='public' and table_name='hospital_longstay_contracts';
alter policy module_view on public.hospital_longstay_contracts using
  (org_id=any((select private.module_action_org_ids('longstay','access'))::uuid[]));
alter policy guardrail_module_read on public.hospital_longstay_contracts using
  (private.erp_scope_allows(org_id,'{longstay}','access','{LONGSTAY}','{}') and private.erp_scope_allows(org_id,'{longstay}','access',array_remove(array[source_site_code],null),'{}'));
alter policy guardrail_module_insert on public.hospital_longstay_contracts with check
  (private.erp_scope_allows(org_id,'{longstay}','create','{LONGSTAY}','{}') and private.erp_scope_allows(org_id,'{longstay}','create',array_remove(array[source_site_code],null),'{}'));
alter policy guardrail_module_update on public.hospital_longstay_contracts using
  (private.erp_scope_allows(org_id,'{longstay}','edit','{LONGSTAY}','{}') and private.erp_scope_allows(org_id,'{longstay}','edit',array_remove(array[source_site_code],null),'{}'))
with check (private.erp_scope_allows(org_id,'{longstay}','edit','{LONGSTAY}','{}') and private.erp_scope_allows(org_id,'{longstay}','edit',array_remove(array[source_site_code],null),'{}'));
alter policy guardrail_module_delete on public.hospital_longstay_contracts using(false);
