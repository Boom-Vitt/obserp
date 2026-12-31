-- Approval comments, rejections for purchase orders and held vendor bills, and quote discount approval (#344).
begin;

-- Purchase orders: a comment on approval, and a rejection that holds for the rejected content only.
alter table public.purchase_orders
  add column approval_note text check(char_length(approval_note)<=2000),
  add column rejected_by uuid references auth.users(id),
  add column rejected_at timestamptz,
  add column rejection_note text check(char_length(rejection_note)<=2000),
  add column rejection_snapshot jsonb;
create index purchase_orders_rejected_by_fk_idx on public.purchase_orders(rejected_by);

create function public.decide_purchase_order(p_org_id uuid,p_order_id uuid,p_decision text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare po public.purchase_orders; note text:=nullif(btrim(p_note),'');
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may approve purchases';end if;
  if char_length(note)>2000 then raise exception 'Enter a note of up to 2,000 characters';end if;
  if p_decision='approve' then
    perform public.approve_purchase_order(p_org_id,p_order_id);
    update public.purchase_orders set approval_note=note,rejected_by=null,rejected_at=null,rejection_note=null,rejection_snapshot=null
      where org_id=p_org_id and id=p_order_id;
  elsif p_decision='reject' then
    if note is null then raise exception 'Rejection reason required';end if;
    select * into po from public.purchase_orders where org_id=p_org_id and id=p_order_id for no key update;
    if not found or po.status not in ('draft','sent') then raise exception 'Draft or sent purchase order required';end if;
    update public.purchase_orders set approved_by=null,approved_at=null,approval_snapshot=null,approval_note=null,
      rejected_by=auth.uid(),rejected_at=now(),rejection_note=note,rejection_snapshot=private.purchase_approval_content(p_org_id,po.id)
      where org_id=p_org_id and id=po.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org_id,auth.uid(),'purchase_order',po.id,'rejected','Rejected current purchase content: '||note);
  else raise exception 'Invalid decision';
  end if;
end;
$$;
revoke all on function public.decide_purchase_order(uuid,uuid,text,text) from public,anon;
grant execute on function public.decide_purchase_order(uuid,uuid,text,text) to authenticated;

-- Held vendor bills: a comment on approval, and a rejection that keeps the bill on hold.
alter table public.vendor_bill_matches
  add column approval_note text check(char_length(approval_note)<=2000),
  add column rejected_by uuid references auth.users(id),
  add column rejected_at timestamptz,
  add column rejection_note text check(char_length(rejection_note)<=2000);
create index vendor_bill_matches_rejected_by_fk_idx on public.vendor_bill_matches(rejected_by);

create function public.decide_vendor_bill(p_org_id uuid,p_match_id uuid,p_decision text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare bill public.vendor_bill_matches; note text:=nullif(btrim(p_note),'');
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may approve vendor bills';end if;
  if char_length(note)>2000 then raise exception 'Enter a note of up to 2,000 characters';end if;
  if p_decision='approve' then
    perform public.approve_vendor_bill(p_org_id,p_match_id);
    update public.vendor_bill_matches set approval_note=coalesce(note,approval_note),rejected_by=null,rejected_at=null,rejection_note=null
      where org_id=p_org_id and id=p_match_id and approved_at is not null;
  elsif p_decision='reject' then
    if note is null then raise exception 'Rejection reason required';end if;
    select * into bill from public.vendor_bill_matches where org_id=p_org_id and id=p_match_id and kind='bill' for update;
    if not found then raise exception 'Vendor bill unavailable';end if;
    if bill.match_status<>'variance' then raise exception 'Only variance bills need approval';end if;
    if bill.approved_at is not null then raise exception 'An approved bill cannot be rejected';end if;
    update public.vendor_bill_matches set rejected_by=auth.uid(),rejected_at=now(),rejection_note=note where org_id=p_org_id and id=bill.id;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(p_org_id,auth.uid(),'purchase_order',bill.purchase_order_id,'vendor_bill_rejected','Rejected held vendor bill: '||note,jsonb_build_object('matchId',bill.id));
  else raise exception 'Invalid decision';
  end if;
end;
$$;
revoke all on function public.decide_vendor_bill(uuid,uuid,text,text) from public,anon;
grant execute on function public.decide_vendor_bill(uuid,uuid,text,text) to authenticated;

-- Expense claims: the existing transition keeps every check; this only adds the approver's comment.
-- The note was reserved for rejections. A rejection still needs one; an approved or paid claim may now keep a comment.
do $$
declare existing text;
begin
  select conname into strict existing from pg_catalog.pg_constraint
    where conrelid='public.expense_claims'::regclass and contype='c' and pg_catalog.pg_get_constraintdef(oid) ilike '%decision_note is not null%';
  execute format('alter table public.expense_claims drop constraint %I',existing);
end;
$$;
alter table public.expense_claims add constraint expense_claims_decision_note_status
  check(case when status='rejected' then decision_note is not null else decision_note is null or status in ('approved','paid') end);

create function public.approve_expense_claim(p_org_id uuid,p_claim_id uuid,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare note text:=nullif(btrim(p_note),'');
begin
  if char_length(note)>2000 then raise exception 'Enter a note of up to 2,000 characters';end if;
  perform public.transition_expense_claim(p_org_id,p_claim_id,'approved');
  if note is not null then
    update public.expense_claims set decision_note=note
      where org_id=p_org_id and id=p_claim_id and status='approved' and decided_by=auth.uid();
  end if;
end;
$$;
revoke all on function public.approve_expense_claim(uuid,uuid,text) from public,anon;
grant execute on function public.approve_expense_claim(uuid,uuid,text) to authenticated;

-- Quote discounts: above the workspace threshold a quote needs an owner/admin decision before it is sent or accepted.
alter table public.org_settings add column discount_approval_threshold_bps integer check(discount_approval_threshold_bps between 0 and 10000);
grant select(discount_approval_threshold_bps) on public.org_settings to authenticated;

create function public.set_discount_approval_threshold(p_org_id uuid,p_bps integer)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may change the discount policy';end if;
  if p_bps is not null and p_bps not between 0 and 10000 then raise exception 'Invalid discount threshold';end if;
  insert into public.org_settings(org_id,discount_approval_threshold_bps) values(p_org_id,p_bps)
    on conflict(org_id) do update set discount_approval_threshold_bps=excluded.discount_approval_threshold_bps;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'org_settings',p_org_id,'updated','Set discount approval threshold to '||coalesce(p_bps::text||' bps','off'));
end;
$$;
revoke all on function public.set_discount_approval_threshold(uuid,integer) from public,anon;
grant execute on function public.set_discount_approval_threshold(uuid,integer) to authenticated;

alter table public.quotes
  add column discount_decision text check(discount_decision in ('approved','rejected')),
  add column discount_decided_by uuid references auth.users(id),
  add column discount_decided_at timestamptz,
  add column discount_decision_note text check(char_length(discount_decision_note)<=2000),
  add column discount_decided_satang bigint,
  add column discount_decided_subtotal_satang bigint;
create index quotes_discount_decided_by_fk_idx on public.quotes(discount_decided_by);

-- Runs after guard_quote_record, so new.subtotal_satang is the current line total.
create function private.guard_quote_discount()
returns trigger language plpgsql security definer set search_path='' as $$
declare threshold integer; trusted boolean:=coalesce(current_setting('bbn.quote_discount_decision',true),'')='on';
begin
  if tg_op='INSERT' then
    if not trusted then
      new.discount_decision:=null;new.discount_decided_by:=null;new.discount_decided_at:=null;
      new.discount_decision_note:=null;new.discount_decided_satang:=null;new.discount_decided_subtotal_satang:=null;
    end if;
    return new;
  end if;
  if not trusted and (new.discount_decision is distinct from old.discount_decision or new.discount_decided_by is distinct from old.discount_decided_by
    or new.discount_decided_at is distinct from old.discount_decided_at or new.discount_decision_note is distinct from old.discount_decision_note
    or new.discount_decided_satang is distinct from old.discount_decided_satang
    or new.discount_decided_subtotal_satang is distinct from old.discount_decided_subtotal_satang) then
    raise exception 'Discount decisions require the approval command';
  end if;
  if new.status<>old.status and new.status in ('sent','accepted') then
    select discount_approval_threshold_bps into threshold from public.org_settings where org_id=new.org_id;
    if threshold is not null and new.discount_satang::numeric*10000>threshold::numeric*new.subtotal_satang
      and not coalesce(new.discount_decision='approved' and new.discount_decided_satang=new.discount_satang
        and new.discount_decided_subtotal_satang=new.subtotal_satang,false) then
      raise exception 'Owner/admin discount approval required before this quote is sent or accepted';
    end if;
  end if;
  return new;
end;
$$;
revoke all on function private.guard_quote_discount() from public,anon,authenticated;
create trigger zz_guard_quote_discount before insert or update on public.quotes for each row execute function private.guard_quote_discount();

create function public.decide_quote_discount(p_org_id uuid,p_quote_id uuid,p_decision text,p_note text default null)
returns void language plpgsql security definer set search_path='' as $$
declare q public.quotes; subtotal bigint; note text:=nullif(btrim(p_note),'');
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may decide discounts';end if;
  if p_decision is null or p_decision not in ('approve','reject') then raise exception 'Invalid decision';end if;
  if p_decision='reject' and note is null then raise exception 'Rejection reason required';end if;
  if char_length(note)>2000 then raise exception 'Enter a note of up to 2,000 characters';end if;
  select * into q from public.quotes where org_id=p_org_id and id=p_quote_id for no key update;
  if not found or q.status not in ('draft','sent') then raise exception 'Draft or sent quote required';end if;
  if q.discount_satang<=0 then raise exception 'This quote has no discount to decide';end if;
  select coalesce(sum(amount_satang),0)::bigint into subtotal from public.quote_items where org_id=p_org_id and quote_id=q.id;
  perform set_config('bbn.quote_discount_decision','on',true);
  update public.quotes set discount_decision=case p_decision when 'approve' then 'approved' else 'rejected' end,
    discount_decided_by=auth.uid(),discount_decided_at=now(),discount_decision_note=note,
    discount_decided_satang=q.discount_satang,discount_decided_subtotal_satang=subtotal
    where org_id=p_org_id and id=q.id;
  perform set_config('bbn.quote_discount_decision','',true);
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'quote',q.id,case p_decision when 'approve' then 'discount_approved' else 'discount_rejected' end,
      case p_decision when 'approve' then 'Approved the discount on quote ' else 'Rejected the discount on quote ' end||q.number||coalesce(': '||note,''));
end;
$$;
revoke all on function public.decide_quote_discount(uuid,uuid,text,text) from public,anon;
grant execute on function public.decide_quote_discount(uuid,uuid,text,text) to authenticated;

-- Decision makers are people; notes are free text that may name people.
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('purchase_orders','approval_note','personal','unverified',true),
  ('purchase_orders','rejected_by','personal','unverified',true),
  ('purchase_orders','rejected_at','internal','unverified',true),
  ('purchase_orders','rejection_note','personal','unverified',true),
  ('purchase_orders','rejection_snapshot','internal','unverified',true),
  ('vendor_bill_matches','approval_note','personal','unverified',true),
  ('vendor_bill_matches','rejected_by','personal','unverified',true),
  ('vendor_bill_matches','rejected_at','internal','unverified',true),
  ('vendor_bill_matches','rejection_note','personal','unverified',true),
  ('org_settings','discount_approval_threshold_bps','internal','unverified',true),
  ('quotes','discount_decision','internal','unverified',true),
  ('quotes','discount_decided_by','personal','unverified',true),
  ('quotes','discount_decided_at','internal','unverified',true),
  ('quotes','discount_decision_note','personal','unverified',true),
  ('quotes','discount_decided_satang','internal','unverified',true),
  ('quotes','discount_decided_subtotal_satang','internal','unverified',true);

commit;
