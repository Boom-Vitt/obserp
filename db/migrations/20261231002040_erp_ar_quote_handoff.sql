-- Finance receives only the approved commercial terms. Quote browsing and the role catalog stay separate.
create function private.erp_quote_role(p_org uuid,p_role text,p_site text,p_action text,p_amount bigint default null)
returns boolean language sql stable security definer set search_path='' as $$
  select private.workspace_sso_allowed(p_org) and private.session_assurance_allowed() and private.is_org_member(p_org)
    and private.has_module_action(p_org,split_part(p_action,':',1),split_part(p_action,':',2))
    and exists(select from public.user_roles u join public.staff_role_bindings b using(org_id,user_id,role_key)
      join public.role_permissions g using(role_key)
      where u.org_id=p_org and u.user_id=auth.uid() and u.role_key=p_role and b.active
        and p_site=any(b.site_codes) and g.permission_key=p_action
        and (p_amount is null or p_amount between 0 and b.approval_limit_satang))
$$;
revoke all on function private.erp_quote_role(uuid,text,text,text,bigint) from public,anon,authenticated,service_role;

create function private.erp_quote_site(q public.quotes,c public.clients)
returns text language sql stable set search_path='' as $$
  select coalesce(nullif(to_jsonb(q)->>'site_code',''),nullif(to_jsonb(c)->>'site_code',''),q.branch_code,c.home_branch)
$$;
revoke all on function private.erp_quote_site(public.quotes,public.clients) from public,anon,authenticated,service_role;

-- Use the existing decision command, snapshot and audit. An ordinary CRM
-- manager approves only another seller's discount, at their site and within their limit.
create or replace function public.decide_quote_discount(p_org_id uuid,p_quote_id uuid,p_decision text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare q public.quotes; customer public.clients; subtotal bigint; note text:=nullif(btrim(p_note),'');
begin
  perform private.require_module_action(p_org_id,'quotes','approve');
  select * into q from public.quotes where org_id=p_org_id and id=p_quote_id for no key update;
  if not found then raise insufficient_privilege; end if;
  select * into strict customer from public.clients where org_id=p_org_id and id=q.client_id for share;
  if not private.is_org_staff(p_org_id) and
    (q.owner is null or q.owner=auth.uid() or private.erp_quote_role(p_org_id,'crm_manager',private.erp_quote_site(q,customer),'quotes:approve',q.discount_satang) is not true)
    then raise insufficient_privilege; end if;
  if p_decision is null or p_decision not in ('approve','reject') then raise exception 'Invalid decision';end if;
  if p_decision='reject' and note is null then raise exception 'Rejection reason required';end if;
  if char_length(note)>2000 then raise exception 'Enter a note of up to 2,000 characters';end if;
  if q.status not in ('draft','sent') then raise exception 'Draft or sent quote required';end if;
  if q.discount_satang<=0 then raise exception 'This quote has no discount to decide';end if;
  select coalesce(sum(amount_satang),0)::bigint into subtotal from public.quote_items where org_id=p_org_id and quote_id=q.id;
  perform set_config('bbn.quote_discount_decision','on',true);
  update public.quotes set discount_decision=case p_decision when 'approve' then 'approved' else 'rejected' end,
    discount_decided_by=auth.uid(),discount_decided_at=now(),discount_decision_note=note,
    discount_decided_satang=q.discount_satang,discount_decided_subtotal_satang=subtotal where org_id=p_org_id and id=q.id;
  perform set_config('bbn.quote_discount_decision','',true);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'quote',q.id,case p_decision when 'approve' then 'discount_approved' else 'discount_rejected' end,
      case p_decision when 'approve' then 'Approved the discount on quote ' else 'Rejected the discount on quote ' end||q.number||coalesce(': '||note,''));
end $$;

create function private.erp_ar_eligible(q public.quotes,c public.clients)
returns boolean language sql stable security definer set search_path='' as $$
  select q.org_id=c.org_id and q.client_id=c.id and q.status in ('accepted','converted')
    and q.discount_decision='approved' and q.discount_decided_at is not null and q.discount_decided_by is not null and q.discount_decided_by<>auth.uid()
    and q.owner is not null and q.owner is distinct from q.discount_decided_by and q.owner is distinct from auth.uid()
    and q.discount_decided_satang=q.discount_satang and q.discount_decided_subtotal_satang=q.subtotal_satang
    and q.total_satang between 1 and 9007199254740991 and coalesce(to_jsonb(q)->>'currency_code','THB')='THB'
    and private.erp_quote_role(q.org_id,'ar_claims_acct',private.erp_quote_site(q,c),'finance:create')
$$;
revoke all on function private.erp_ar_eligible(public.quotes,public.clients) from public,anon,authenticated,service_role;

create function public.erp_ar_accepted_quotes(p_org_id uuid)
returns table(id uuid,number text,site_code text,total_satang bigint) language sql stable security definer set search_path='' as $$
  select q.id,q.number,private.erp_quote_site(q,c),q.total_satang from public.quotes q
    join public.clients c on (c.org_id,c.id)=(q.org_id,q.client_id)
    where q.org_id=p_org_id and q.status='accepted' and private.erp_ar_eligible(q,c)
$$;
revoke all on function public.erp_ar_accepted_quotes(uuid) from public,anon,service_role;
grant execute on function public.erp_ar_accepted_quotes(uuid) to authenticated;
create view public.erp_ar_accepted_quote_queue with(security_invoker=true) as
  select m.org_id,q.* from public.memberships m cross join lateral public.erp_ar_accepted_quotes(m.org_id) q
  where m.user_id=(select auth.uid());
grant select on public.erp_ar_accepted_quote_queue to authenticated;

-- Reuse the private accounting algorithm, including line billing, tax buckets,
-- deposits, document seals and idempotency. Keep its existing general caller staff-only.
do $migration$
declare def text:=pg_get_functiondef('private.credit_convert_quote_base(uuid,uuid,uuid,jsonb,bigint,integer)'::regprocedure);
  signature text:='FUNCTION private.credit_convert_quote_base(';
  previous text:='if not private.is_org_staff(p_org_id) then raise exception ''Only owners and admins may convert quotes'';end if;';
begin
  if strpos(def,previous)=0 or strpos(def,signature)=0 then raise exception 'Unrecognized canonical quote converter'; end if;
  execute replace(replace(def,signature,'FUNCTION private.erp_apply_quote_conversion('),previous,'');
end $migration$;
revoke all on function private.erp_apply_quote_conversion(uuid,uuid,uuid,jsonb,bigint,integer) from public,anon,authenticated,service_role;
create or replace function private.credit_convert_quote_base(p_org_id uuid,p_quote_id uuid,p_key uuid,p_lines jsonb default null,p_deposit_satang bigint default null,p_deposit_bps integer default null)
returns uuid language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may convert quotes';end if;
  return private.erp_apply_quote_conversion(p_org_id,p_quote_id,p_key,p_lines,p_deposit_satang,p_deposit_bps);
end $$;
revoke all on function private.credit_convert_quote_base(uuid,uuid,uuid,jsonb,bigint,integer) from public,anon,authenticated,service_role;

-- The handoff receipt records the actor and result together. The project,
-- milestone, quote-line counters and invoice are derived effects of this private
-- posting trigger, just as other native posting triggers derive ledger rows.
create table private.erp_ar_quote_receipts(
  org_id uuid not null,quote_id uuid not null,invoice_id uuid not null,actor_id uuid not null references auth.users,
  primary key(org_id,quote_id),foreign key(org_id,quote_id) references public.quotes(org_id,id),
  foreign key(org_id,invoice_id) references public.invoices(org_id,id)
);
revoke all on private.erp_ar_quote_receipts from public,anon,authenticated,service_role;
create function private.erp_post_ar_quote() returns trigger language plpgsql security definer set search_path='' as $$
declare previous text:=coalesce(current_setting('bbn.defer_credit_check',true),'');
begin
  perform set_config('bbn.defer_credit_check','on',true);
  new.invoice_id:=private.erp_apply_quote_conversion(new.org_id,new.quote_id,new.quote_id,null,null,null);
  perform set_config('bbn.defer_credit_check',previous,true);
  perform private.finish_document_credit('invoice',new.invoice_id);
  return new;
end $$;
revoke all on function private.erp_post_ar_quote() from public,anon,authenticated,service_role;
create trigger post_ar_quote before insert on private.erp_ar_quote_receipts for each row execute function private.erp_post_ar_quote();

create function public.erp_ar_invoice_from_quote(p_org_id uuid,p_quote_id uuid)
returns jsonb language plpgsql security definer set search_path='' as $$
declare q public.quotes; c public.clients; invoice uuid; amount bigint; credit jsonb;
begin
  if not private.workspace_sso_allowed(p_org_id) or not private.session_assurance_allowed()
    or not private.has_module_action(p_org_id,'finance','create') then raise insufficient_privilege;end if;
  if not exists(select from public.quotes candidate join public.clients customer on (customer.org_id,customer.id)=(candidate.org_id,candidate.client_id)
    where candidate.org_id=p_org_id and candidate.id=p_quote_id and private.erp_ar_eligible(candidate,customer)) then raise insufficient_privilege;end if;
  perform pg_advisory_xact_lock(hashtextextended(p_org_id::text||':quote:'||p_quote_id::text,0));
  select * into q from public.quotes where org_id=p_org_id and id=p_quote_id for no key update;
  select * into c from public.clients where org_id=p_org_id and id=q.client_id for no key update;
  if private.erp_ar_eligible(q,c) is not true then raise insufficient_privilege;end if;
  select invoice_id into invoice from private.erp_ar_quote_receipts where org_id=p_org_id and quote_id=q.id;
  if invoice is null and q.status='converted' then
    select id into invoice from public.invoices where org_id=p_org_id and id=q.converted_invoice_id
      and source_quote_id=q.id and quote_invoice_sealed and status<>'cancelled'
      and not exists(select from public.quote_items where org_id=p_org_id and quote_id=q.id and quantity>invoiced_quantity);
    if invoice is null then raise exception 'Quote has an existing partial conversion' using errcode='23514';end if;
  end if;
  if invoice is null then
    credit:=public.client_credit_status(p_org_id,q.client_id);
    if credit is null then raise insufficient_privilege;end if;
    if credit->>'policy'='block' and ((credit->>'outstandingSatang')::numeric+q.total_satang>(credit->>'creditLimitSatang')::numeric
      or (credit->>'oldestOverdueDays')::integer>(credit->>'overdueLimitDays')::integer) then
      raise exception 'Credit hold' using errcode='23514',constraint='erp_credit_hold';end if;
    insert into private.erp_ar_quote_receipts(org_id,quote_id,actor_id) values(p_org_id,q.id,auth.uid()) returning invoice_id into invoice;
  end if;
  select amount_satang into strict amount from public.invoices where org_id=p_org_id and id=invoice;
  return jsonb_build_object('source_id',q.id,'target','invoice','record_ref',invoice,'total_satang',amount);
end $$;
revoke all on function public.erp_ar_invoice_from_quote(uuid,uuid) from public,anon,service_role;
grant execute on function public.erp_ar_invoice_from_quote(uuid,uuid) to authenticated;

alter table private.erp_ar_quote_receipts enable row level security;
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('private.erp_ar_quote_receipts','org_id','internal','metadata',true),
  ('private.erp_ar_quote_receipts','quote_id','internal','metadata',true),
  ('private.erp_ar_quote_receipts','invoice_id','internal','metadata',true),
  ('private.erp_ar_quote_receipts','actor_id','personal','metadata',true);
