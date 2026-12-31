-- The viewer may see the sale without seeing an existing destination. Only this
-- yes/no check looks behind destination RLS. Never return a hidden id or number.
create or replace function private.erp_sale_unissued(p_org uuid,p_kind text,p_id uuid,p_target text,p_visible uuid[] default null)
returns boolean language plpgsql stable security definer set search_path='' as $$
declare
  m text := case p_target when 'invoice' then 'finance' when 'longstay' then 'longstay' end;
  site text;
begin
  if m is null or not private.is_org_member(p_org) or not private.workspace_sso_allowed(p_org)
    or not private.session_assurance_allowed() or not private.has_module_action(p_org,m,'create')
    then return false; end if;

  if p_kind='deal' then
    select coalesce(d.site_code,c.site_code,d.home_branch,c.home_branch) into site
    from public.deals d join public.clients c on (c.org_id,c.id)=(d.org_id,d.client_id)
    where d.org_id=p_org and d.id=p_id and d.stage='won'
      and private.in_viewed_branch(p_org,d.home_branch)
      and private.crm_row_visible(p_org,'deals',d.site_code,d.owner)
      and private.crm_site_allowed(p_org,'deals',c.site_code)
      and (d.owner is not null or p_org=any(private.crm_queue_org_ids('deals')));
  elsif p_kind in ('quote','handoff') then
    select private.erp_quote_site(q,c) into site
    from public.quotes q join public.clients c on (c.org_id,c.id)=(q.org_id,q.client_id)
    where q.org_id=p_org and q.id=p_id and q.status in ('accepted','converted')
      and (p_target<>'invoice' or (q.status='accepted' and q.converted_invoice_id is null
        and (private.is_org_staff(p_org) or private.erp_ar_eligible(q,c)))
        or (p_kind='quote' and q.status='converted' and private.is_org_staff(p_org)
          and q.converted_invoice_id=any(p_visible)
          and exists(select from public.quote_items where org_id=p_org and quote_id=p_id and quantity>invoiced_quantity)))
      and case when p_kind='handoff' then p_target='invoice' and private.erp_ar_eligible(q,c)
        else private.has_module_action(p_org,'quotes','access') and private.in_viewed_branch(p_org,q.branch_code)
          and (q.owner=auth.uid() or (q.owner is null and p_org=any(private.crm_queue_org_ids('quotes')))
            or exists(select from private.crm_scope_pairs('quotes') s
              where s.org_id=p_org and s.site_code in ('*',coalesce(q.branch_code,'')))) end;
  else return false;
  end if;
  if not found or not private.erp_scope_allows(p_org,array[m],'create',array_remove(array[site],null),'{}')
    or (p_kind<>'handoff' and not private.erp_scope_allows(p_org,array[p_kind||'s'],'access',array_remove(array[site],null),'{}'))
    then return false; end if;

  if p_target='longstay' then
    return private.erp_scope_allows(p_org,'{longstay}','create','{LONGSTAY}','{}')
      and not exists(select from public.hospital_longstay_contracts where org_id=p_org
        and ((p_kind='deal' and source_deal_id=p_id) or (p_kind='quote' and source_quote_id=p_id)));
  elsif p_kind='deal' then
    return not exists(select from public.invoices where org_id=p_org and converted_deal_id=p_id);
  end if;
  -- A cancelled full draft still consumes its key. AR cannot finalize a partial.
  if exists(select from public.quote_conversion_requests where org_id=p_org and key=p_id)
    or exists(select from private.erp_ar_quote_receipts where org_id=p_org and quote_id=p_id)
    then return false; end if;
  if p_visible is null then
    return not exists(select from public.invoices where org_id=p_org and source_quote_id=p_id)
      and not exists(select from public.quote_conversion_requests where org_id=p_org and quote_id=p_id);
  end if;
  -- Only the complete caller-visible set of sealed, separately keyed line or
  -- deposit intents can leave a remainder. Unknown legacy history stays closed.
  return p_kind='quote' and private.is_org_staff(p_org)
    and p_visible=array(select id from public.invoices where org_id=p_org and source_quote_id=p_id order by id)
    and p_visible=array(select invoice_id from public.quote_conversion_requests where org_id=p_org and quote_id=p_id order by invoice_id)
    and not exists(
      select from public.invoices i
      left join public.quote_conversion_requests r on (r.org_id,r.quote_id,r.invoice_id)=(i.org_id,i.source_quote_id,i.id)
      where i.org_id=p_org and i.source_quote_id=p_id and (
        i.status='cancelled' or i.quote_invoice_sealed is not true or i.converted_deal_id is not null
        or not private.in_viewed_branch(p_org,i.branch_code)
        or not private.catalog_site_allows(p_org,i.operating_site_code,'finance','access')
        or (case i.quote_invoice_kind
          when 'lines' then jsonb_typeof(r.request_payload->'lines')='array'
          when 'deposit' then coalesce(r.request_payload->>'depositSatang',r.request_payload->>'depositBps') is not null
        end) is not true));
end $$;
revoke all on function private.erp_sale_unissued(uuid,text,uuid,text,uuid[]) from public,anon,service_role;
grant execute on function private.erp_sale_unissued(uuid,text,uuid,text,uuid[]) to authenticated;

-- Both ends of every link run under the caller's actual row policies. None
-- of the joins depend on the order or pagination of a list or billing run.
create or replace view public.erp_sale_documents with (security_invoker=true) as
with sales as not materialized (
  select d.org_id,'deal'::text kind,d.id,d.title as number,d.stage::text status,null::uuid invoice_id,d.client_id
  from public.deals d where private.has_module_action(d.org_id,'deals','access')
  union all
  select q.org_id,'quote',q.id,q.number,q.status::text,q.converted_invoice_id,q.client_id
  from public.quotes q where private.has_module_action(q.org_id,'quotes','access')
), documents as not materialized (
  select i.org_id,'invoice'::text kind,i.id,i.number,i.status::text status,i.converted_deal_id deal_id,
    i.source_quote_id quote_id,i.quote_invoice_sealed and i.quote_invoice_kind='lines' sealed
  from public.invoices i where private.has_module_action(i.org_id,'finance','access')
  union all
  select l.org_id,'longstay',l.id,l.contract_no,l.status,l.source_deal_id,l.source_quote_id,false
  from public.hospital_longstay_contracts l where private.has_module_action(l.org_id,'longstay','access')
    and num_nonnulls(l.source_deal_id,l.source_quote_id)=1
)
select s.org_id,s.kind,s.id,s.number,s.status,
  case when i.id is not null then jsonb_build_object('kind',i.kind,'id',i.id,'number',i.number,'status',i.status)
    when s.kind='quote' and s.status='converted' then
      case when exists(select from public.clients where org_id=s.org_id and id=s.client_id)
        and private.erp_sale_unissued(s.org_id,s.kind,s.id,'invoice',history.ids) then '"remaining"'::jsonb end
    when history.ids is null and private.erp_sale_unissued(s.org_id,s.kind,s.id,'invoice') then '"absent"'::jsonb end invoice,
  case when l.id is not null then jsonb_build_object('kind',l.kind,'id',l.id,'number',l.number,'status',l.status)
    when private.erp_sale_unissued(s.org_id,s.kind,s.id,'longstay') then '"absent"'::jsonb end longstay,
  null::jsonb as source,
  history.refs related_invoices
from sales s
left join documents i on i.org_id=s.org_id and i.kind='invoice' and (
  (s.kind='deal' and i.deal_id=s.id and i.quote_id is null) or
  (s.kind='quote' and i.quote_id=s.id and i.deal_id is null and i.id=s.invoice_id and i.sealed
    and not exists(select from public.quote_items where org_id=s.org_id and quote_id=s.id and quantity>invoiced_quantity)))
left join lateral (
  select array_agg(h.id order by h.id) ids,
    jsonb_agg(jsonb_build_object('kind','invoice','id',h.id,'number',h.number,'status',h.status) order by h.id) refs
  from public.invoices h where s.kind='quote' and h.org_id=s.org_id and h.source_quote_id=s.id and h.converted_deal_id is null
    and h.id is distinct from i.id and private.has_module_action(h.org_id,'finance','access')
) history on true
left join documents l on l.org_id=s.org_id and l.kind='longstay' and
  ((s.kind='deal' and l.deal_id=s.id) or (s.kind='quote' and l.quote_id=s.id))
union all
select d.org_id,d.kind,d.id,
  -- A generated contract reference embeds its source id. Mask it if the source is hidden.
  case when d.kind='longstay' and s.id is null and d.number ~ '^LS-(deal|quote)-' then '' else d.number end,
  d.status,null,null,
  case when s.id is not null then jsonb_build_object('kind',s.kind,'id',s.id,'number',s.number,'status',s.status) end,null
from documents d left join sales s on s.org_id=d.org_id and num_nonnulls(d.deal_id,d.quote_id)=1 and
  ((s.kind='deal' and s.id=d.deal_id) or (s.kind='quote' and s.id=d.quote_id))
union all
-- The handoff grants no quote browsing or long-stay permission.
select h.org_id,'handoff',h.id,h.number,'accepted',
  case when private.erp_sale_unissued(h.org_id,'handoff',h.id,'invoice') then '"absent"'::jsonb end,null,null,null
from public.erp_ar_accepted_quote_queue h;

revoke all on public.erp_sale_documents from public,anon,service_role,authenticated;
grant select on public.erp_sale_documents to authenticated;
