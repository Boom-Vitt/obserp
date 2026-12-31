begin;

alter table public.vendor_bill_matches
  add column match_status text not null default 'matched' check(match_status in ('matched','partial','variance')),
  add column approved_at timestamptz,
  add column approved_by uuid references auth.users(id),
  add constraint vendor_bill_approval_pair check((approved_at is null)=(approved_by is null)),
  add constraint vendor_bill_approval_kind check(approved_at is null or (kind='bill' and match_status='variance'));

create index vendor_bill_approved_by_idx on public.vendor_bill_matches(approved_by);

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('vendor_bill_matches','match_status','internal','unverified',true),
  ('vendor_bill_matches','approved_at','internal','unverified',true),
  ('vendor_bill_matches','approved_by','personal','unverified',true);

-- Historical receipt timing is unavailable; retain nonvariance legacy matches as matched.
update public.vendor_bill_matches set match_status='variance' where kind='bill' and jsonb_array_length(variances)>0;

create function private.snapshot_three_way_match()
returns trigger language plpgsql set search_path='' as $$
begin
  if new.kind<>'bill' then return new;end if;
  new.match_status:=case
    when jsonb_array_length(new.variances)>0 then 'variance'
    when exists(select 1 from public.purchase_order_items where org_id=new.org_id and purchase_order_id=new.purchase_order_id and received_quantity-returned_quantity<quantity) then 'partial'
    else 'matched' end;
  select coalesce(jsonb_agg(line.value || jsonb_build_object('receipt_document_ids',coalesce((
    select jsonb_agg(distinct d.id order by d.id)
    from public.stock_document_lines l join public.stock_documents d on d.org_id=l.org_id and d.id=l.document_id
    where l.org_id=new.org_id and d.kind='receipt' and d.purchase_order_id=new.purchase_order_id and l.source_line_id=(line.value->>'id')::uuid
  ),'[]'::jsonb)) order by line.position),'[]'::jsonb) into new.lines
  from jsonb_array_elements(new.lines) with ordinality as line(value,position);
  return new;
end;
$$;
create trigger snapshot_three_way_match before insert on public.vendor_bill_matches for each row execute function private.snapshot_three_way_match();

create function private.guard_vendor_bill_hold()
returns trigger language plpgsql set search_path='' as $$
begin
  if new.paid_at is not null and new.vendor_bill_match_id is not null and exists(
    select 1 from public.vendor_bill_matches where org_id=new.org_id and id=new.vendor_bill_match_id
      and kind='bill' and match_status='variance' and approved_at is null
  ) then raise exception 'Vendor bill held for approval';end if;
  return new;
end;
$$;
create trigger guard_vendor_bill_hold before insert or update of paid_at,vendor_bill_match_id on public.costs for each row execute function private.guard_vendor_bill_hold();

create function public.approve_vendor_bill(p_org_id uuid,p_match_id uuid)
returns void language plpgsql security definer set search_path='' as $$
declare bill public.vendor_bill_matches;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may approve vendor bills';end if;
  select * into bill from public.vendor_bill_matches where org_id=p_org_id and id=p_match_id and kind='bill' for update;
  if not found then raise exception 'Vendor bill unavailable';end if;
  if bill.match_status<>'variance' then raise exception 'Only variance bills need approval';end if;
  if bill.approved_at is not null then return;end if;
  update public.vendor_bill_matches set approved_at=now(),approved_by=auth.uid() where org_id=p_org_id and id=bill.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'purchase_order',bill.purchase_order_id,'vendor_bill_approved','Approved held vendor bill',jsonb_build_object('matchId',bill.id,'variances',bill.variances,'reason',bill.variance_reason));
end;
$$;
revoke all on function public.approve_vendor_bill(uuid,uuid) from public,anon;
grant execute on function public.approve_vendor_bill(uuid,uuid) to authenticated;

commit;
