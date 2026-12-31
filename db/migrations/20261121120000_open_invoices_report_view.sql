-- Open documents report: invoices that still owe money, read-only and tenant-scoped.
-- Built on invoice_balances, so the payment and credit-note rules stay in one place.
-- security_invoker keeps the caller's RLS on invoices, payments and credit notes.

create or replace view public.open_invoices with (security_invoker = true) as
select b.org_id, b.invoice_id, b.client_id, b.status, b.collectible_satang, b.paid_satang, b.outstanding_satang
from public.invoice_balances b
where b.outstanding_satang > 0 and b.status not in ('draft', 'cancelled');

revoke all on public.open_invoices from anon, authenticated;
grant select on public.open_invoices to authenticated;
