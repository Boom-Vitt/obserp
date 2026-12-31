-- Gaps an independent review found in the approval and expense work (…516 to …522).

-- ── A receipt's picture can really go ───────────────────────────────────────
-- A draft nobody has ever decided: no accounting record rests on it, sent and withdrawn or never sent. A returned claim
-- keeps its picture next to the reason it came back; the claimant replaces that one by correcting the claim.
create function public.remove_expense_picture(p_org_id uuid,p_claim_id uuid) returns void
language plpgsql security definer set search_path='' as $$
begin
  if not private.session_assurance_allowed() or not private.has_any_module(p_org_id,'{expenses}') then raise exception 'Expense access required'; end if;
  perform 1 from public.expense_claims where org_id=p_org_id and id=p_claim_id and employee=auth.uid() for no key update;
  if not found then raise exception 'Expense claim unavailable'; end if;
  if not private.expense_undecided(p_org_id,p_claim_id) then raise exception 'Expense claim is not open for changes'; end if;
  update public.expense_receipts set picture=null,picture_sha256=null,picture_type=null,updated_at=now()
    where org_id=p_org_id and claim_id=p_claim_id and picture is not null;
  -- As in public.save_expense_receipt: before the first sending there is nobody to tell.
  if found and exists(select 1 from public.expense_claim_history where org_id=p_org_id and claim_id=p_claim_id) then
    insert into public.expense_claim_history(org_id,claim_id,kind,actor_id,changes) values(p_org_id,p_claim_id,'changed',auth.uid(),'{"picture":false}');
  end if;
end $$;

-- ── A person's data request: receipts, leave days, approvers and workflow steps ──
-- private.dsr_collect and private.dsr_erase are wrapped, as 20261201120001 wrapped them for the employee record.
alter function private.dsr_collect(uuid,jsonb,boolean) rename to dsr_collect_without_staff;
create function private.dsr_collect(p_org uuid,p_subject jsonb,p_crm boolean) returns jsonb
language plpgsql stable set search_path='' as $$
declare result jsonb:=private.dsr_collect_without_staff(p_org,p_subject,p_crm); claims uuid[]; people uuid[]; rule record; rows jsonb; named text;
begin
  if p_crm then return result; end if;
  select coalesce(array_agg((value->>'id')::uuid),'{}') into claims from jsonb_array_elements(result->'expense_claims');
  select coalesce(array_agg(id),'{}') into people from (
    select (value->>'user_id')::uuid as id from jsonb_array_elements(result->'team_members')
    union select member_id from public.hr_ssf_employees where org_id=p_org and id=(p_subject->>'employeeId')::uuid and member_id is not null) p;
  result:=result||jsonb_build_object(
    -- Without the picture, which only an export carries (private.dsr_add_pictures). Newest first: those go in first.
    'expense_receipts',(select coalesce(jsonb_agg(jsonb_build_object('claim_id',claim_id,'vendor',vendor,'document_no',document_no,
        'picture_type',picture_type,'picture_sha256',picture_sha256,'updated_at',updated_at) order by updated_at desc,claim_id),'[]')
      from public.expense_receipts where org_id=p_org and claim_id=any(claims)),
    'expense_claim_history',(select coalesce(jsonb_agg(to_jsonb(h)-'org_id' order by h.id),'[]') from public.expense_claim_history h where h.org_id=p_org and h.claim_id=any(claims)),
    'hr_leave_allowances',(select coalesce(jsonb_agg(to_jsonb(a)-'org_id' order by a.year,a.employee_id),'[]') from public.hr_leave_allowances a where a.org_id=p_org and a.employee_id=any(people)),
    -- Those rows are the other person's data, so an approver reads how many there are.
    'hr_approver_for',(select coalesce(jsonb_agg(to_jsonb(y) order by y.year),'[]') from (select year,count(*) as people from public.hr_leave_allowances where org_id=p_org and manager_id=any(people) group by year) y));
  -- What the person did or was given in a workflow. "as" names the columns that hold their account; nobody else's account
  -- is shown, nor the reference of a case, which can be a patient's admission number.
  for rule in select * from (values
    ('workflow_definitions','{key,paused_at,paused_reason}'::text[],'{paused_by}'::text[]),
    ('workflow_versions','{id,key,version,status,updated_at,tested_at,published_at}','{updated_by,tested_by,published_by,editors}'),
    ('workflow_cases','{id,key,site_code,status,opened_at,closed_at,cancel_reason}','{opened_by,closed_by}'),
    ('work_items','{id,case_id,step_key,role_key,site_code,status,problem_reason,outcome,back_reason,created_at,taken_at,done_at}','{only_user,assignee,done_by,not_user,tell_user}'),
    ('work_item_events','{id,work_item_id,kind,at}','{actor_id,from_user,to_user}')
  ) r(table_name,shown,holders) loop
    select string_agg(format(case when h='editors' then 'case when t.%1$I&&$2 then %1$L end' else 'case when t.%1$I=any($2) then %1$L end' end,h),',') into named from unnest(rule.holders) h;
    execute format('select coalesce(jsonb_agg(jsonb_build_object(%s,''as'',array_remove(array[%s],null))),''[]'') from public.%I t where t.org_id=$1 and (%s)',
        (select string_agg(format('%1$L,t.%1$I',c),',') from unnest(rule.shown) c),named,rule.table_name,
        (select string_agg(format(case when h='editors' then 't.%I&&$2' else 't.%I=any($2)' end,h),' or ') from unnest(rule.holders) h))
      into rows using p_org,people;
    result:=result||jsonb_build_object(rule.table_name,rows);
  end loop;
  return result;
end $$;

-- Puts the pictures into an export, newest first, up to 20 MiB as for HR documents; a receipt whose picture is left out
-- says so, and public.expense_picture gives that one to the owner or an admin.
create function private.dsr_add_pictures(p_org uuid,p_bundle jsonb) returns jsonb
language sql stable set search_path='' as $$
  select jsonb_set(p_bundle,'{modules,expense_receipts}',coalesce(jsonb_agg(value||case when picture is null then '{}'
      when total<=20971520 then jsonb_build_object('picture',translate(encode(picture,'base64'),E'\n','')) else '{"picture_left_out":true}' end order by n),'[]'))
  from (select e.value,e.n,r.picture,sum(octet_length(r.picture)) over(order by e.n) as total
    from jsonb_array_elements(p_bundle#>'{modules,expense_receipts}') with ordinality e(value,n)
      left join public.expense_receipts r on r.org_id=p_org and r.claim_id=(e.value->>'claim_id')::uuid) x
$$;

-- Claims, also drafts, were always kept as accounting records and still are. The receipt and the history of one nobody has
-- decided hold up no accounting record and are deleted; with the others they stay.
alter function private.dsr_erase(uuid,jsonb,jsonb) rename to dsr_erase_without_staff;
create function private.dsr_erase(p_org uuid,p_subject jsonb,p_records jsonb) returns jsonb
language plpgsql set search_path='' as $$
declare result jsonb:=private.dsr_erase_without_staff(p_org,p_subject,p_records); undecided uuid[]; receipts integer; events integer; key text;
begin
  select coalesce(array_agg((value->>'id')::uuid),'{}') into undecided from jsonb_array_elements(p_records->'expense_claims');
  -- Locked first, so that none of them is sent meanwhile.
  perform 1 from public.expense_claims where org_id=p_org and id=any(undecided) order by id for no key update;
  select coalesce(array_agg(id),'{}') into undecided from unnest(undecided) id where private.expense_undecided(p_org,id);
  delete from public.expense_receipts where org_id=p_org and claim_id=any(undecided);
  get diagnostics receipts=row_count;
  delete from public.expense_claim_history where org_id=p_org and claim_id=any(undecided);
  get diagnostics events=row_count;
  result:=jsonb_set(result,'{modules}',(result->'modules')||jsonb_build_array(
    jsonb_build_object('module','expense_receipts','action','erased','count',receipts),
    jsonb_build_object('module','expense_claim_history','action','erased','count',events)));
  foreach key in array array['expense_receipts','expense_claim_history','hr_leave_allowances','hr_approver_for',
      'workflow_definitions','workflow_versions','workflow_cases','work_items','work_item_events'] loop
    result:=jsonb_set(result,'{modules}',(result->'modules')||jsonb_build_array(jsonb_build_object('module',key,'action','kept',
      'count',jsonb_array_length(p_records->key)-case key when 'expense_receipts' then receipts when 'expense_claim_history' then events else 0 end,'reason',case
        when key like 'expense%' then 'The receipt, its picture and the history of a claim that waits for a decision or had one stay with its accounting record.'
        when key like 'hr%' then 'Leave days and who approves are employment records and need the same retention review as the employee record.'
        else 'Who did, passed on or cancelled a step is an append-only record for accountability. It holds an account ID and no name; the ID is cleared when the account itself is deleted.' end)));
  end loop;
  return result;
end $$;

-- ── Older functions, changed in place ───────────────────────────────────────
-- Nobody pays out to themselves. An owner or admin could mark their own approved benefit claim as paid; now another one
-- does it, unless the caller is the only administrator (private.hr_sole_admin, as for their own leave days), and the
-- audit record says whether it was their own. Expense claims already had the rule, in public.transition_expense_claim.
do $$
declare f record; body text;
begin
  for f in select * from (values
    (0,'public.dsr_command(uuid,text,jsonb)','if p_command<>''erase'' then return','if p_command=''export'' then result:=private.dsr_add_pictures(p_org,result); end if; if p_command<>''erase'' then return'),
    (1,'public.hr_transition_request(uuid,text,uuid,text,text)','if not private.is_org_staff(p_org_id) then raise exception ''HR administrator access required''; end if;',
      E'if not private.is_org_staff(p_org_id) then raise exception ''HR administrator access required''; end if;\n'
      '    if employee=actor and not private.hr_sole_admin(p_org_id) then raise exception ''Ask another administrator to pay your own claim''; end if;'),
    (2,'public.hr_transition_request(uuid,text,uuid,text,text)','insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)','insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)'),
    (3,'public.hr_transition_request(uuid,text,uuid,text,text)','''Changed an HR request status'')','''Changed an HR request status'',case when p_status=''paid'' then jsonb_build_object(''own'',employee=actor) else ''{}'' end)'),
    -- Match org_gl_close's company-wide write checks. Cutoff needs approval, posting also needs creation.
    (4,'private.gl_close_report(uuid,date)', $gl$if role_name='owner' and may_approve and lock_day is null$gl$,
      $gl$may_submit:=may_submit and o=any(private.module_action_org_ids('finance','create'))
   and private.erp_scope_allows(o,array['finance'],'create',array[''],array[]::text[]);
 if (o=any(private.module_action_org_ids('finance','approve'))
     and private.erp_scope_allows(o,array['finance'],'approve',array[''],array[]::text[])) is not true then
   may_review:=false;
   may_approve:=false;
 end if;
 if role_name='owner' and may_approve and lock_day is null$gl$),
    -- Typed stock lines use the same inventory account as purchased stock. Zero lines are already skipped.
    (5,'private.post_purchase_document(uuid,text,uuid)','total bigint; entry_id uuid;', 'total bigint; stock bigint; entry_id uuid;'),
    (6,'private.post_purchase_document(uuid,text,uuid)',
      'select coalesce(sum(amount_satang), 0) into total from public.expense_lines',
      $gl$select coalesce(sum(amount_satang),0), coalesce(sum(amount_satang) filter(where category='inventory'),0)
      into total,stock from public.expense_lines$gl$),
    (7,'private.post_purchase_document(uuid,text,uuid)',
      $gl$private.posting_account(p_org_id, 'expense_claim', 'expense'), 'amount', total)$gl$,
      $gl$private.posting_account(p_org_id, 'expense_claim', 'expense'), 'amount', total-stock),
      jsonb_build_object('code', private.posting_account(p_org_id, 'vendor_bill', 'inventory'), 'amount', stock)$gl$),
    -- Even a previously edited return must show the reversal amount of the actual journal.
    (8,'private.pending_posting_rows(uuid,date,date)',
      $gl$(select coalesce(sum(l.amount_satang), 0) from public.expense_lines l where l.org_id = p_org_id and l.claim_id = e.id)::bigint$gl$,
      $gl$case when e.status in ('approved','paid') then
        (select coalesce(sum(l.amount_satang),0)::bigint from public.expense_lines l where l.org_id=p_org_id and l.claim_id=e.id)
      else
        (select sum(l.debit_satang)::bigint from public.document_postings d join public.journal_lines l using(org_id,entry_id)
          where d.org_id=p_org_id and d.doc_type='expense_claim' and d.doc_id=e.id and d.reversal_entry_id is null)
      end$gl$),
    -- Only the decision month can act. Bind the direction to the displayed item and report version.
    (9,'private.gl_close_report(uuid,date)',$gl$'kind',doc_type,'number',doc_number$gl$,
      $gl$'kind',case when doc_type='expense_claim' and action='reverse' then 'expense_claim_reversal' else doc_type end,'number',doc_number$gl$),
    (10,'private.gl_close_report(uuid,date)',$gl$doc_type in ('sales_invoice','vendor_bill') and action='post'$gl$,
      $gl$((doc_type in ('sales_invoice','vendor_bill') and action='post') or doc_type='expense_claim')$gl$),
    (11,'private.gl_close_report(uuid,date)',$gl$case when doc_type='vendor_bill' and open_only$gl$,
      $gl$case when doc_type in ('vendor_bill','expense_claim') and open_only$gl$),
    (12,'private.gl_close_report(uuid,date)',$gl$bool_or(doc_type in ('sales_invoice','vendor_bill') and doc_date$gl$,
      $gl$bool_or(doc_type in ('sales_invoice','vendor_bill','expense_claim') and doc_date$gl$),
    (13,'public.org_gl_close(uuid,text,jsonb)',$gl$else raise exception 'Unsupported posting';end if;$gl$,
      $gl$elsif doc_kind in ('expense_claim','expense_claim_reversal') then
       perform 1 from public.expense_claims where org_id=p_org_id and id=selected for update;
     else raise exception 'Unsupported posting';end if;$gl$),
    (14,'public.org_gl_close(uuid,text,jsonb)',$gl$else perform public.post_purchase_document(p_org_id,doc_kind,selected);end if;$gl$,
      $gl$elsif doc_kind='expense_claim_reversal' then
     perform public.reverse_purchase_document(p_org_id,'expense_claim',selected,
       (select (decided_at at time zone 'Asia/Bangkok')::date from public.expense_claims where org_id=p_org_id and id=selected),
       'Expense claim approval withdrawn');
   else perform public.post_purchase_document(p_org_id,doc_kind,selected);end if;$gl$),
    -- Before 521 a returned claim could be reopened with its posting still active.
    -- Include it in open periods from the original journal onward. Keep its reversal
    -- date null so only finance can choose the date, never the close screen.
    (15,'private.pending_posting_rows(uuid,date,date)',
      $gl$e.decided_at is not null
      and (e.decided_at at time zone 'Asia/Bangkok')::date between p_from and p_to$gl$,
      $gl$((e.decided_at at time zone 'Asia/Bangkok')::date between p_from and p_to
        or (e.decided_at is null and exists (
          select from public.document_postings d join public.journal_entries j on j.org_id=d.org_id and j.id=d.entry_id
          where d.org_id=p_org_id and d.doc_type='expense_claim' and d.doc_id=e.id
            and d.reversal_entry_id is null and j.entry_date<=p_to)
          and not exists (select from public.accounting_periods p where p.org_id=p_org_id
            and p.period_start=date_trunc('month',p_to)::date and p.status in ('closed','final_locked'))))$gl$),
    (16,'private.gl_close_report(uuid,date)','can_cut boolean;','can_cut boolean; legacy_claim boolean;'),
    (17,'private.gl_close_report(uuid,date)','into pending,pending_items,can_cut',
      $gl$,coalesce(bool_or(doc_type='expense_claim' and doc_date is null),false)
 into pending,pending_items,can_cut,legacy_claim$gl$),
    -- Pending already prevents submission. Keep dated documents actionable.
    (18,'private.gl_close_report(uuid,date)','version_key:=encode(',
      $gl$if legacy_claim then flags:=array_append(flags,'legacy_claim');end if;
 version_key:=encode($gl$),
    (19,'private.lock_expense_claim_for_line(uuid,uuid)',
      $gl$if claim.status<>'draft' then raise exception 'Only draft expense lines are editable';end if;$gl$,
      $gl$if claim.status<>'draft' then raise exception 'Only draft expense lines are editable';end if;
  if private.expense_posted(p_org_id,p_claim_id) then raise exception 'Reverse the previous posting before changing this claim';end if;$gl$),
    -- An existing posting with no reversal date is not an optional unposted document.
    (20,'private.accounting_period_blockers(uuid,date)','if pol.require_no_pending_documents then',
      $gl$if not pol.require_no_pending_documents and exists (
    select from private.pending_posting_rows(p_org_id,p_start,period_end)
    where doc_type='expense_claim' and doc_date is null
  ) then
    found_blockers:=array_append(found_blockers,'ให้ฝ่ายบัญชียืนยันวันกลับบัญชีใบเบิกเดิม / Finance must confirm the reversal date for a legacy claim.');
  elsif pol.require_no_pending_documents then$gl$),
    -- Only a company-wide preparer with approval rights may supply a lost
    -- reversal date. Keep normal dated postings under their existing rules.
    (21,'public.reverse_purchase_document(uuid,text,uuid,date,text)',
      $gl$return private.reverse_purchase_document(p_org_id, p_doc_type, p_doc_id, p_entry_date, p_reason);$gl$,
      $gl$if p_doc_type='expense_claim' and exists (
    select from public.expense_claims where org_id=p_org_id and id=p_doc_id and decided_at is null
  ) and (p_org_id::text=any(private.site_scope_keys('finance','access'))
    and private.erp_scope_allows(p_org_id,array['finance'],'create',array[''],array[]::text[])
    and private.erp_scope_allows(p_org_id,array['finance'],'approve',array[''],array[]::text[])) is not true then
    raise insufficient_privilege;
  end if;
  return private.reverse_purchase_document(p_org_id, p_doc_type, p_doc_id, p_entry_date, p_reason);$gl$)
  ) v(n,fn,was,becomes) order by n loop
    body:=pg_get_functiondef(f.fn::regprocedure);
    if (length(body)-length(replace(body,f.was,'')))<>length(f.was) then raise exception '% changed: expected one "%"',f.fn,f.was; end if;
    execute replace(body,f.was,f.becomes);
  end loop;
end $$;

comment on function public.assistant_finance_snapshot(uuid,timestamptz) is
  'Operational figures. Unless overridden, monthly burn follows non-stock costs by receipt date, including late claims. org_gl_close uses posted journals by decision date.';

revoke all on function public.remove_expense_picture(uuid,uuid),private.dsr_collect(uuid,jsonb,boolean),
  private.dsr_add_pictures(uuid,jsonb),private.dsr_erase(uuid,jsonb,jsonb) from public,anon,authenticated,service_role;
grant execute on function public.remove_expense_picture(uuid,uuid) to authenticated;
notify pgrst,'reload schema';
