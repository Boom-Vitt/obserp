-- Second approver for large stocktake variances (#768, owner decision: option 2).
--
-- A workspace may set stocktake_approval_threshold_satang. It is off (null) by default, so a
-- one-person workspace keeps the single approver who posts. When it is set, a session whose total
-- absolute variance value (gains plus losses at the moving-average cost the posting uses) is above
-- the threshold needs a first approval, then a different person posts it. The check runs inside
-- post_stocktake on the values it is about to post, so nothing is written when it fails.
--
-- The first approval belongs to the reviewed counts: counts only change while counting, and
-- reopening counting clears the approval. The setting is command-only, like the discount threshold.

alter table public.org_settings add column stocktake_approval_threshold_satang bigint
  check(stocktake_approval_threshold_satang between 0 and 9007199254740991);
grant select(stocktake_approval_threshold_satang) on public.org_settings to authenticated;

alter table public.stocktake_sessions
  add column first_approved_by uuid references auth.users(id) on delete set null,
  add column first_approved_at timestamptz;
create index stocktake_sessions_first_approved_by_idx on public.stocktake_sessions(first_approved_by);

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required) values
  ('org_settings','stocktake_approval_threshold_satang','internal','unverified',true),
  ('stocktake_sessions','first_approved_by','personal','unverified',true),
  ('stocktake_sessions','first_approved_at','internal','unverified',true)
on conflict do nothing;

create function public.set_stocktake_approval_threshold(p_org_id uuid,p_threshold_satang bigint)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may change the stocktake approval policy'; end if;
  if p_threshold_satang is not null and p_threshold_satang not between 0 and 9007199254740991 then raise exception 'Invalid stocktake approval threshold'; end if;
  insert into public.org_settings(org_id,stocktake_approval_threshold_satang) values(p_org_id,p_threshold_satang)
    on conflict(org_id) do update set stocktake_approval_threshold_satang=excluded.stocktake_approval_threshold_satang;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'org_settings',p_org_id,'updated',
      'Set the stocktake second-approval threshold to '||coalesce(p_threshold_satang::text||' satang','off'),
      jsonb_build_object('stocktakeApprovalThresholdSatang',p_threshold_satang));
end;
$$;

-- As in 20261202070000_stocktake_sessions.sql, plus the first approver among the account references
-- that removing a user may clear on a closed stocktake.
create or replace function private.guard_stocktake_closed()
returns trigger language plpgsql set search_path='' as $$
declare session_status text;
begin
  if tg_op='DELETE' and not exists(select 1 from public.organizations where id=old.org_id) then return old; end if;
  -- Removing a user account clears its references (on delete set null) without reopening the record.
  -- Generated columns are not computed yet in a BEFORE trigger, so they are left out of the comparison.
  if tg_op='UPDATE' and not exists(select 1 from jsonb_each(to_jsonb(new)) n join jsonb_each(to_jsonb(old)) o using(key)
      where n.value is distinct from o.value and n.key not in ('expected_quantity','variance_quantity')
        and not (n.key in ('created_by','posted_by','counted_by','first_approved_by') and n.value='null'::jsonb)) then
    return new;
  end if;
  if tg_table_name='stocktake_sessions' then
    if tg_op='DELETE' then raise exception 'Stocktakes are kept; cancel the stocktake instead'; end if;
    session_status:=old.status;
  else
    select s.status into session_status from public.stocktake_sessions s
      where s.org_id=case when tg_op='DELETE' then old.org_id else new.org_id end
        and s.id=case when tg_op='DELETE' then old.session_id else new.session_id end;
  end if;
  if session_status in ('posted','cancelled') then raise exception 'A closed stocktake is read-only'; end if;
  if tg_op='DELETE' then return old; end if;
  return new;
end;
$$;
revoke all on function private.guard_stocktake_closed() from public,anon,authenticated,service_role;

-- The first of two approvals. It needs the same rights as posting, so either approver could post.
create function public.approve_stocktake(p_org_id uuid,p_session_id uuid)
returns void language plpgsql security definer set search_path='' as $$
declare s public.stocktake_sessions;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage inventory'; end if;
  perform private.require_module_action(p_org_id,'inventory','approve');
  perform private.require_module_action(p_org_id,'finance','approve');
  select * into s from public.stocktake_sessions where org_id=p_org_id and id=p_session_id for update;
  if not found then raise exception 'Stocktake unavailable'; end if;
  if s.status<>'review' then raise exception 'Submit the stocktake for review before approving'; end if;
  if s.first_approved_by=auth.uid() then return; end if;
  if s.first_approved_by is not null then raise exception 'This stocktake already has its first approval; the second approver posts it'; end if;
  update public.stocktake_sessions set first_approved_by=auth.uid(),first_approved_at=now() where id=s.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'stocktake',s.id,'stocktake_first_approved','First approval of stocktake '||s.number,
      jsonb_build_object('number',s.number,'warehouseId',s.warehouse_id));
end;
$$;

-- As in 20261202070000_stocktake_sessions.sql; reopening counting also clears the first approval.
create or replace function public.transition_stocktake(p_org_id uuid,p_session_id uuid,p_status text)
returns void language plpgsql security definer set search_path='' as $$
declare s public.stocktake_sessions;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage inventory'; end if;
  perform private.require_module_action(p_org_id,'inventory','edit');
  select * into s from public.stocktake_sessions where org_id=p_org_id and id=p_session_id for update;
  if not found then raise exception 'Stocktake unavailable'; end if;
  if s.status in ('posted','cancelled') then raise exception 'A closed stocktake is read-only'; end if;
  if p_status='review' and s.status='counting' then
    if not exists(select 1 from public.stocktake_lines where org_id=p_org_id and session_id=s.id and counted_quantity is not null) then
      raise exception 'Count at least one product before review';
    end if;
    update public.stocktake_sessions set status='review',submitted_at=now() where id=s.id;
  elsif p_status='counting' and s.status='review' then
    update public.stocktake_sessions set status='counting',submitted_at=null,first_approved_by=null,first_approved_at=null where id=s.id;
  elsif p_status='cancelled' then
    update public.stocktake_sessions set status='cancelled',cancelled_at=now() where id=s.id;
  else
    raise exception 'Invalid stocktake status change';
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'stocktake',s.id,case p_status when 'review' then 'stocktake_submitted' when 'counting' then 'stocktake_reopened' else 'stocktake_cancelled' end,
      case p_status when 'review' then 'Submitted stocktake ' when 'counting' then 'Reopened counting on stocktake ' else 'Cancelled stocktake ' end||s.number,
      jsonb_build_object('number',s.number,'from',s.status,'to',p_status));
end;
$$;

-- As in 20261202070000_stocktake_sessions.sql, plus the second-approval check on the posted values.
create or replace function public.post_stocktake(p_org_id uuid,p_session_id uuid)
returns uuid language plpgsql security definer set search_path='' as $$
declare
  s public.stocktake_sessions; l record; balance numeric; move_id uuid; value bigint;
  gains bigint:=0; losses bigint:=0; moves integer:=0; entry_id uuid; line_no integer:=1;
  today date:=(now() at time zone 'Asia/Bangkok')::date; threshold bigint; second_approval boolean:=false;
begin
  if not private.is_org_staff(p_org_id) then raise exception 'Only owners and admins may manage inventory'; end if;
  perform private.require_module_action(p_org_id,'inventory','approve');
  -- The journal is a finance record, so it needs the finance approval the journal guard checks.
  perform private.require_module_action(p_org_id,'finance','approve');
  select * into s from public.stocktake_sessions where org_id=p_org_id and id=p_session_id for update;
  if not found then raise exception 'Stocktake unavailable'; end if;
  if s.status='posted' then return (select id from public.journal_entries where org_id=p_org_id and source_stocktake_id=s.id); end if;
  if s.status<>'review' then raise exception 'Submit the stocktake for review before posting'; end if;
  perform private.assert_finance_date_open(p_org_id,today);
  select stocktake_approval_threshold_satang into threshold from public.org_settings where org_id=p_org_id for share;
  perform private.lock_stock_balances(p_org_id,
    array(select product_id from public.stocktake_lines where org_id=p_org_id and session_id=s.id and variance_quantity<>0),array[s.warehouse_id]);
  for l in select t.*,p.name as product_name from public.stocktake_lines t join public.products p on p.org_id=t.org_id and p.id=t.product_id
      where t.org_id=p_org_id and t.session_id=s.id and t.variance_quantity<>0 order by t.product_id loop
    select quantity into balance from public.stock_balances where org_id=p_org_id and product_id=l.product_id and warehouse_id=s.warehouse_id;
    if coalesce(balance,0)<=0 and l.variance_quantity>0 and l.unit_cost_satang is null then
      raise exception 'Unit cost required when raising stock from zero or below: %',l.product_name;
    end if;
    insert into public.stock_moves(org_id,product_id,warehouse_id,kind,quantity,unit_cost_satang,source_type,source_id,source_line_id,note,balance_after,average_cost_after)
      values(p_org_id,l.product_id,s.warehouse_id,case when l.variance_quantity>0 then 'adjustment_in'::public.stock_move_kind else 'adjustment_out'::public.stock_move_kind end,
        abs(l.variance_quantity),coalesce(l.unit_cost_satang,0),'adjustment',s.id,l.id,left('Stocktake '||s.number||' · '||l.reason_code||coalesce(' · '||l.note,''),2000),0,0)
      returning id,stock_value_satang into move_id,value;
    update public.stocktake_lines set posted_move_id=move_id where id=l.id;
    if l.variance_quantity>0 then gains:=gains+value; else losses:=losses+value; end if;
    moves:=moves+1;
  end loop;
  -- Gains and losses are both positive, so their sum is the total absolute variance value.
  if threshold is not null and gains+losses>threshold then
    if s.first_approved_by is null then
      raise exception 'Variances worth % satang are above the second-approval threshold of % satang; record the first approval, then a different approver posts',gains+losses,threshold;
    end if;
    if s.first_approved_by=auth.uid() then
      raise exception 'A different approver must post this stocktake: you gave its first approval';
    end if;
    second_approval:=true;
  end if;
  if gains>0 or losses>0 then
    if not exists(select 1 from public.gl_accounts where org_id=p_org_id and code='1160' and kind='asset')
      or not exists(select 1 from public.gl_accounts where org_id=p_org_id and code='5110' and kind='expense') then
      raise exception 'Configure the inventory 1160 and inventory count variance 5110 accounts before posting a stocktake';
    end if;
    insert into public.journal_entries(org_id,entry_date,memo,created_by,source_stocktake_id)
      values(p_org_id,today,'Stocktake '||s.number||' count variance',auth.uid(),s.id) returning id into entry_id;
    if gains>0 then
      insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
        values(p_org_id,entry_id,1,'1160',gains,0),(p_org_id,entry_id,2,'5110',0,gains);
      line_no:=3;
    end if;
    if losses>0 then
      insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
        values(p_org_id,entry_id,line_no,'5110',losses,0),(p_org_id,entry_id,line_no+1,'1160',0,losses);
    end if;
  end if;
  update public.stocktake_sessions set status='posted',posted_at=now(),posted_by=auth.uid(),gain_value_satang=gains,loss_value_satang=losses where id=s.id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
    values(p_org_id,auth.uid(),'stocktake',s.id,'stocktake_posted','Posted stocktake '||s.number||' variances',
      jsonb_build_object('number',s.number,'warehouseId',s.warehouse_id,'moves',moves,'gainSatang',gains,'lossSatang',losses,'entryId',entry_id,'entryDate',today)
      ||case when second_approval then jsonb_build_object('firstApprovedBy',s.first_approved_by,'thresholdSatang',threshold) else '{}'::jsonb end);
  return entry_id;
end;
$$;

revoke all on function public.set_stocktake_approval_threshold(uuid,bigint),public.approve_stocktake(uuid,uuid),
  public.transition_stocktake(uuid,uuid,text),public.post_stocktake(uuid,uuid) from public,anon,service_role;
grant execute on function public.set_stocktake_approval_threshold(uuid,bigint),public.approve_stocktake(uuid,uuid),
  public.transition_stocktake(uuid,uuid,text),public.post_stocktake(uuid,uuid) to authenticated;
notify pgrst,'reload schema';
