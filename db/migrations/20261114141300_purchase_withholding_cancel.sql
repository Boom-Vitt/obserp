-- Cancel a purchase withholding working copy, so a wrong record stays out of the monthly
-- ภ.ง.ด.3 / ภ.ง.ด.53 lists and the cost can carry a corrected one. The number is never reused
-- and the row is never deleted: a cancelled record keeps its number, amounts and reason.
-- Nothing here files with the Revenue Department or voids a signed 50 ทวิ.

alter table public.purchase_withholdings
  add column cancelled_at timestamptz,
  add column cancelled_by uuid,
  add column cancel_reason text,
  add constraint purchase_withholdings_cancel_check check(
    (cancelled_at is null and cancelled_by is null and cancel_reason is null)
    or (cancelled_at is not null and char_length(btrim(cancel_reason)) between 3 and 200)
  );

-- One active record per cost. The plain index keeps the (org_id, cost_id) foreign key covered.
alter table public.purchase_withholdings drop constraint purchase_withholdings_org_id_cost_id_key;
create index purchase_withholdings_cost_idx on public.purchase_withholdings(org_id, cost_id);
create unique index purchase_withholdings_active_cost_key on public.purchase_withholdings(org_id, cost_id) where cancelled_at is null;

comment on column public.purchase_withholdings.cancelled_at is 'Set once by cancel_purchase_withholding. A cancelled record is left out of the ภ.ง.ด.3/53 lists and exports.';

create function public.cancel_purchase_withholding(p_org_id uuid, p_withholding_id uuid, p_reason text)
returns void language plpgsql security definer set search_path='' as $$
declare w public.purchase_withholdings;reason text:=btrim(coalesce(p_reason,''));
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may cancel withholding';end if;
  -- Same lock order as record_purchase_withholding (organization row first).
  perform 1 from public.organizations where id=p_org_id for update;
  if char_length(reason)<3 or char_length(reason)>200 then raise exception 'Give a cancellation reason of 3 to 200 characters';end if;
  select * into w from public.purchase_withholdings where org_id=p_org_id and id=p_withholding_id for update;
  if not found then raise exception 'Withholding record unavailable';end if;
  if w.cancelled_at is not null then raise exception 'Withholding record is already cancelled';end if;
  -- A locked month was already handed to the accountant; its lists must not change.
  perform private.assert_finance_date_open(p_org_id,w.paid_on);
  update public.purchase_withholdings set cancelled_at=now(),cancelled_by=auth.uid(),cancel_reason=reason where id=w.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'cost',w.cost_id,'purchase_withholding_cancelled','Cancelled purchase withholding '||w.certificate_no||'; the number is not reused',
      jsonb_build_object('withholdingId',w.id,'certificateNo',w.certificate_no,'form',w.form,'whtSatang',w.wht_satang,'reason',reason));
end;
$$;
revoke all on function public.cancel_purchase_withholding(uuid,uuid,text) from public,anon,service_role;
grant execute on function public.cancel_purchase_withholding(uuid,uuid,text) to authenticated;

-- The ภ.ง.ด.3 / ภ.ง.ด.53 transfer text uses the same checksum command as the other support downloads.
do $$
declare def text;
begin
  select pg_get_functiondef('public.record_support_export(uuid,text,text,text,integer)'::regprocedure) into def;
  if position('''wht_support_csv'')' in def)=0 then raise exception 'record_support_export kind list changed; update this migration';end if;
  def:=replace(def,'''wht_support_csv'')','''wht_support_csv'', ''wht_efiling_txt'')');
  execute def;
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select 'purchase_withholdings',column_name,'personal','unverified',true
from unnest(array['cancelled_at','cancelled_by','cancel_reason']) as column_name
on conflict do nothing;
