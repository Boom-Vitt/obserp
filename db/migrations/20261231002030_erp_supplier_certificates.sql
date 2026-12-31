-- The authenticated read transaction retains the underlying withholding and cost RLS.
create view public.erp_supplier_certificates with (security_invoker=true) as
select w.org_id,w.id,w.certificate_no as reference,to_char(w.paid_on,'YYYY-MM') as period,c.vendor as payee_ref,
  w.income_type,w.base_satang as gross_satang,w.wht_satang,
  case w.form when 'pnd3' then 'PND.3' when 'pnd53' then 'PND.53' end as form
from public.purchase_withholdings w join public.costs c on (c.org_id,c.id)=(w.org_id,w.cost_id)
where w.cancelled_at is null and private.erp_scope_allows(w.org_id,'{finance}','access',
  array_remove(array[coalesce(w.branch_code,c.home_branch)],null),'{}');
grant select on public.erp_supplier_certificates to authenticated;
