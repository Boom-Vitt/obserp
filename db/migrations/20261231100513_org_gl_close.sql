-- A finance review is bound to the exact trial balance and checklist presented.
-- Stores only a digest, not a second ledger or copies of financial documents.
alter table public.accounting_periods add column gl_review_sha text check(gl_review_sha ~ '^[0-9a-f]{64}$');
insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values('accounting_periods','gl_review_sha','internal','unverified',true);

create function private.gl_close_report(o uuid,m date) returns jsonb
language plpgsql stable set search_path='' as $$
declare
 e date := (m + interval '1 month - 1 day')::date;
 fm integer := coalesce((select fiscal_end_month from public.year_end_preferences where org_id=o),12);
 annual boolean := extract(month from m)=fm;
 ys date := (make_date(extract(year from m)::int - case when extract(month from m)<=fm then 1 else 0 end,fm,1)+interval '1 month')::date;
 p public.accounting_periods;
 pol public.accounting_close_policies;
 actor_id uuid := auth.uid();
 role_name text;
 lock_day date;
 flags text[]:='{}';
 actions text[]:='{}';
 tasks jsonb;
 task_hash text;
 pending int;
 pending_items jsonb;
 open_only boolean:=coalesce((select period_rule='open_only' from public.posting_settings where org_id=o),false);
 can_cut boolean;
 votes int;
 needed int;
 self_vote boolean;
 own boolean;
 may_submit boolean;
 may_review boolean;
 may_approve boolean;
 state text;
 lines jsonb;
 balanced boolean;
 prior_open boolean;
 posting boolean;
 transfer_state text;
 verified boolean;
 profit numeric;
 monthly numeric;
 retained numeric;
 journal_hash text;
 proof text;
 version_key text;
begin
 select * into p from public.accounting_periods where org_id=o and period_start=m;
 select * into pol from public.accounting_close_policies where org_id=o;
 select role::text into role_name from public.memberships where org_id=o and user_id=actor_id and deactivated_at is null;
 select lock_date into lock_day from public.org_settings where org_id=o;
 state:=coalesce(p.status,'open');
 own:=coalesce(p.submitted_by=actor_id,false);
 needed:=coalesce(pol.min_approvals,1);
 select count(*),coalesce(bool_or(approved_by=actor_id),false) into votes,self_vote
 from public.accounting_period_approvals where org_id=o and period_start=m and cycle=p.cycle;
 may_submit:=role_name=any(coalesce(pol.submit_roles,array['owner','admin','accountant'])) and 'finance:create'=any(public.my_permissions(o));
 may_review:=role_name=any(coalesce(pol.review_roles,array['owner','admin','accountant'])) and 'finance:approve'=any(public.my_permissions(o));
 may_approve:=role_name=any(coalesce(pol.approve_roles,array['owner','admin'])) and 'finance:approve'=any(public.my_permissions(o));

 select coalesce(jsonb_agg(jsonb_build_object('key',task_key,'title_th',title_th,'title_en',title_en,
    'completed',completed_at is not null,'assigned',owner_id is not null,'mine',coalesce(owner_id=actor_id,false))
    order by sort_order,task_key),'[]'),
    encode(sha256(convert_to(jsonb_agg(to_jsonb(t) order by task_key)::text,'UTF8')),'hex')
 into tasks,task_hash from public.month_end_tasks t where org_id=o and period=m;
 -- A ledger close and the operational cutoff that permits closed_only
 -- postings are different events. A cutoff must never hide a pending row.
 select count(*)::int,
   coalesce(jsonb_agg(jsonb_build_object('id',doc_id,'kind',doc_type,'number',doc_number,
     'amount_satang',amount_satang::text,'day',doc_date) order by doc_date,doc_type,doc_id)
     filter(where doc_type in ('sales_invoice','vendor_bill') and action='post' and amount_satang>0
       and nullif(btrim(doc_number),'') is not null and doc_date between m and e
       and (case when doc_type='vendor_bill' and open_only then lock_day is null or lock_day<m else lock_day=e end)),'[]'),
   coalesce(bool_or(doc_type in ('sales_invoice','vendor_bill') and doc_date between m and e),false)
     and not coalesce(bool_or(doc_type in ('vendor_bill','vendor_payment','expense_claim') and open_only),false)
 into pending,pending_items,can_cut
 from private.pending_posting_rows(o,'-infinity'::date,e);

 -- Historical transfers in earlier periods are part of the opening. Exclude
 -- the transfer for THIS period to preserve the income statement after close.
 with movements as (
   select l.account_code,e1.entry_date,e1.id,l.line_no,l.debit_satang d,l.credit_satang c
   from public.journal_entries e1 join public.journal_lines l on l.org_id=e1.org_id and l.entry_id=e1.id
   where e1.org_id=o and e1.entry_date<=e and e1.closing_year_end is distinct from e
 ), transfers as (
   select l.account_code code,sum(l.debit_satang-l.credit_satang) actual
   from public.journal_entries j join public.journal_lines l on l.org_id=j.org_id and l.entry_id=j.id
   where j.org_id=o and j.closing_year_end=e group by l.account_code
 ), sums as (
   select account_code code,
     coalesce(sum(d-c) filter(where entry_date<m),0) op,
     coalesce(sum(d) filter(where entry_date>=m),0) dr,
     coalesce(sum(c) filter(where entry_date>=m),0) cr,
     coalesce(sum(d) filter(where entry_date>=ys),0) yd,
     coalesce(sum(c) filter(where entry_date>=ys),0) yc,
     sum(d-c) bal
   from movements group by account_code
 ), chart as (
   select a.code,a.name_th nm,a.kind::text k,s.op,s.dr,s.cr,s.yd,s.yc,s.bal
   from sums s join public.gl_accounts a on a.org_id=o and a.code=s.code
   union all
   select '3200','กำไรสะสม','equity',0,0,0,0,0,0 where annual and not exists(select 1 from sums where code='3200')
 ), result as (
   select coalesce(sum(yc-yd) filter(where k in ('income','expense')),0) profit_ytd,
      coalesce(sum(cr-dr) filter(where k in ('income','expense')),0) profit_month,
      coalesce(sum(bal) filter(where code='3200'),0) retained_before,
      coalesce(bool_or(bal<>yd-yc) filter(where k in ('income','expense')),false) prior,
      coalesce(bool_or(bal<>0) filter(where k in ('income','expense')),false) needs_post
   from chart
 ), proof_of_post as (
   -- Compare the recorded net effect per account, including any reversals.
   -- A legacy monthly close did not necessarily perform a year-end transfer.
   select not exists (
     select from chart c full join transfers t using(code)
     where coalesce(t.actual,0) <> case when c.k in ('income','expense') then -c.bal
       when c.code='3200' and c.k='equity' then -r.profit_ytd else 0 end
   ) and not r.prior and not exists(select from chart where code='3200' and k<>'equity') as matches
   from result r
 ), assessment as (
   select r.*,matches as confirmed,
     annual and r.needs_post and (state not in ('closed','final_locked') or matches) as include_transfer
   from result r cross join proof_of_post
 )
 select (select coalesce(jsonb_agg(jsonb_build_object('code',code,'name',nm,'kind',k,
    'opening_satang',op::text,'debit_satang',dr::text,'credit_satang',cr::text,
    'ytd_debit_satang',yd::text,'ytd_credit_satang',yc::text,'balance_satang',bal::text,
    'carry_satang',(case when include_transfer and k in ('income','expense') then 0
       when include_transfer and code='3200' then bal-profit_ytd else bal end)::text) order by code),'[]') from chart),
   not exists(select 1 from movements group by id having sum(d)<>sum(c)),
   prior,needs_post,confirmed,profit_ytd,profit_month,retained_before-case when include_transfer then profit_ytd else 0 end,
   (select encode(sha256(convert_to(string_agg(id::text||':'||line_no::text,',' order by id,line_no),'UTF8')),'hex') from movements)
 into lines,balanced,prior_open,posting,verified,profit,monthly,retained,journal_hash from assessment;

 transfer_state:=case
   when not annual then 'not_applicable'
   when state in ('closed','final_locked') and not verified then 'unverified'
   when not posting then 'none'
   when state in ('closed','final_locked') then 'posted'
   else 'projected' end;
 if transfer_state='unverified' then flags:=array_append(flags,'legacy_lock');end if;

 proof:=encode(sha256(convert_to(jsonb_build_array(o,m,fm,lines,journal_hash,task_hash,pending,to_jsonb(pol)-'updated_at'-'updated_by')::text,'UTF8')),'hex');
 if state='closed' and p.gl_review_sha is not null and p.gl_review_sha is distinct from proof
    then flags:=array_append(flags,'changed');end if;
 if state in ('open','in_review') then
   if e>=(now() at time zone 'Asia/Bangkok')::date then flags:=array_append(flags,'future');end if;
   if lock_day>=m and lock_day<>e then flags:=array_append(flags,'legacy_lock');end if;
   if (lock_day is not null and lock_day<m-1)
      or (lock_day is null and exists(select 1 from public.journal_entries where org_id=o and entry_date<m))
      or exists(select 1 from public.accounting_periods where org_id=o and period_start<m and status in ('open','in_review'))
      then flags:=array_append(flags,'earlier');end if;
   if prior_open then flags:=array_append(flags,'prior_year');end if;
   if state='in_review' and (p.submitted_by is null or not exists(
      select from public.memberships where org_id=o and user_id=p.submitted_by and deactivated_at is null
      and role::text=any(coalesce(pol.submit_roles,array['owner','admin','accountant']))))
      then flags:=array_append(flags,'changed');end if;
   if exists(select from public.accounting_period_approvals a where a.org_id=o and a.period_start=m and a.cycle=p.cycle
      and (a.approved_by=p.submitted_by or a.solo or not exists(select from public.memberships mm
        where mm.org_id=o and mm.user_id=a.approved_by and mm.deactivated_at is null
        and mm.role::text=any(coalesce(pol.approve_roles,array['owner','admin'])))))
      then flags:=array_append(flags,'changed');end if;
   if not balanced then flags:=array_append(flags,'unbalanced');end if;
   if pending>0 and not ('earlier'=any(flags)) and exists(select from private.pending_posting_rows(o,'-infinity'::date,m-1)) then
      flags:=array_append(flags,'earlier');end if;
   if pending>0 then flags:=array_append(flags,'pending');end if;
   if jsonb_array_length(tasks)=0 or exists(select from public.month_end_tasks where org_id=o and period=m and completed_at is null)
     then flags:=array_append(flags,'checklist');end if;
   if exists(select from public.journal_entries where org_id=o and closing_year_end>=e)
     then flags:=array_append(flags,'already_posted');end if;
   if annual and exists(select from public.gl_accounts where org_id=o and code='3200' and kind<>'equity')
     then flags:=array_append(flags,'retained_account');end if;
   if state='in_review' and p.gl_review_sha is distinct from proof then flags:=array_append(flags,'changed');end if;
   if private.close_role_count(o,coalesce(pol.approve_roles,array['owner','admin']),case when state='open' then actor_id else p.submitted_by end)<needed
     then flags:=array_append(flags,'approvals');end if;
 end if;
 if role_name='owner' and may_approve and lock_day is null and not exists(select from public.accounting_periods where org_id=o and status<>'open')
   and not exists(select from public.journal_entries where org_id=o and closing_year_end is not null)
   then actions:=array_append(actions,'configure');end if;
 if state='open' and may_approve and flags=array['pending']::text[] then
   if (lock_day is null or lock_day<m) and can_cut then actions:=array_append(actions,'cutoff');end if;
   if may_submit and jsonb_array_length(pending_items)>0 then actions:=array_append(actions,'post');end if;
 end if;
 if state='open' and may_submit then
   if lock_day is null or lock_day<m then
     actions:=array_append(actions,case when tasks='[]'::jsonb then 'start' else 'task' end);
   end if;
   if cardinality(flags)=0 then actions:=array_append(actions,'submit');end if;
 elsif state='in_review' and not own then
   if may_review or may_approve then actions:=array_append(actions,'return');end if;
   if cardinality(flags)=0 then
     if may_review and p.reviewed_by is null then actions:=array_append(actions,'review');end if;
     if may_approve and not self_vote and (not coalesce(pol.require_review,false) or p.reviewed_by is not null) then actions:=array_append(actions,'approve');end if;
   end if;
 elsif state='closed' and may_approve and not own and p.gl_review_sha is not null and cardinality(flags)=0 then
   actions:=array_append(actions,'lock');
 end if;
 version_key:=encode(sha256(convert_to(jsonb_build_array(proof,to_jsonb(p),votes,lock_day,flags,pending_items,open_only,transfer_state)::text,'UTF8')),'hex');
 return jsonb_build_object('org_id',o,'org_name',(select name from public.organizations where id=o),'scope','gl',
   'period',to_char(m,'YYYY-MM'),'period_end',e,'year_end_month',fm,'year_start',ys,'year_end',annual,'status',state,'transfer_state',transfer_state,
   'cycle',coalesce(p.cycle,1),'version',version_key,'approvals',votes,'required',needed,'reviewed',p.reviewed_by is not null,
   'prepared_by_me',own,'approved_by_me',self_vote,'tasks',tasks,'actions',actions,'blockers',flags,
   'rows',lines,'balanced',balanced,'profit_satang',profit::text,'monthly_profit_satang',monthly::text,
   'pending_items',pending_items,'pending_documents',pending,'retained_satang',retained::text,'locked_through',coalesce(lock_day::text,''),
   '_proof',proof,'_post',posting);
end
$$;
revoke all on function private.gl_close_report(uuid,date) from public,anon,authenticated,service_role;

create function public.org_gl_close(p_org_id uuid,p_month text,p_command jsonb default null)
returns jsonb language plpgsql security definer set search_path='' as $$
declare
 m date:=private.month_end_period(p_month);
 e date:=private.accounting_period_end(m);
 report jsonb;
 op text:=p_command->>'action';
 uid uuid:=auth.uid();
 msg text:=p_command->>'note';
 pre public.accounting_periods;
 task public.month_end_tasks;
 fm integer;
 action_name text;
 selected uuid;
 doc_kind text:=p_command->>'document_kind';
begin
 if uid is null or private.session_assurance_allowed() is distinct from true or private.is_org_finance(p_org_id) is distinct from true
   or p_org_id=any(private.sso_blocked_org_ids())
   or not (p_org_id::text=any(private.site_scope_keys('finance','access')))
   or not (p_org_id=any(private.module_action_org_ids('finance','access')))
 then raise insufficient_privilege;end if;
 if p_command is not null then
   action_name:=case when op in ('submit','start','task') then 'create' else 'approve' end;
   if (p_org_id=any(private.module_action_org_ids('finance',action_name))) is distinct from true
     or private.erp_scope_allows(p_org_id,array['finance'],action_name,array[''],array[]::text[]) is distinct from true
     then raise insufficient_privilege;end if;
   perform 1 from public.organizations where id=p_org_id for update;
   perform 1 from public.org_settings where org_id=p_org_id for update;
   perform 1 from public.accounting_close_policies where org_id=p_org_id for update;
   if op='post' then
     if private.erp_scope_allows(p_org_id,array['finance'],'create',array[''],array[]::text[]) is distinct from true then raise insufficient_privilege;end if;
     selected:=(p_command->>'document_id')::uuid;
     if doc_kind='sales_invoice' then perform 1 from public.invoices where org_id=p_org_id and id=selected for update;
     elsif doc_kind='vendor_bill' then perform 1 from public.costs where org_id=p_org_id and id=selected for update;
     else raise exception 'Unsupported posting';end if;
   end if;
   select * into pre from public.accounting_periods where org_id=p_org_id and period_start=m for update;
 end if;
 report:=private.gl_close_report(p_org_id,m);
 if p_command is null then return report-'_proof'-'_post';end if;
 if p_command->>'version' is distinct from report->>'version' then raise serialization_failure;end if;
 if op in ('approve','review','return','lock') and pre.submitted_by=uid then raise insufficient_privilege;end if;
 if op is null or not (report->'actions' ? op) then raise exception 'Action unavailable';end if;
 case op
 when 'configure' then
   fm:=(p_command->>'year_end_month')::int;
   if fm is null or fm not between 1 and 12 then raise exception 'Invalid closing month';end if;
   perform public.save_year_end_preferences(p_org_id,fm,e,coalesce((select notes->>e::text from public.year_end_preferences where org_id=p_org_id),''));
 when 'start' then perform public.start_month_end_checklist(p_org_id,p_month);
 when 'task' then
   select * into task from public.month_end_tasks where org_id=p_org_id and period=m and task_key=p_command->>'task_key' for update;
   if not found or (task.owner_id is not null and task.owner_id<>uid) then raise insufficient_privilege;end if;
   perform public.update_month_end_task(p_org_id,p_month,task.task_key,uid,(p_command->>'completed')::boolean);
 when 'cutoff' then
   perform public.close_completed_month(p_org_id,p_month);
 when 'post' then
   if not exists(select from jsonb_array_elements(report->'pending_items') doc where doc->>'id'=selected::text and doc->>'kind'=doc_kind) then
     raise exception 'Document unavailable';
   end if;
   if doc_kind='sales_invoice' then perform public.post_issued_sales_invoice(p_org_id,selected);
   else perform public.post_purchase_document(p_org_id,doc_kind,selected);end if;
 when 'submit' then
   perform public.submit_accounting_period(p_org_id,p_month,msg);
   update public.accounting_periods set gl_review_sha=private.gl_close_report(p_org_id,m)->>'_proof'
     where org_id=p_org_id and period_start=m;
 when 'review' then perform public.review_accounting_period(p_org_id,p_month,msg);
 when 'return' then perform public.return_accounting_period(p_org_id,p_month,msg);
 when 'approve' then
   perform public.approve_accounting_period(p_org_id,p_month,msg);
   if exists(select from public.accounting_periods where org_id=p_org_id and period_start=m and status='closed') then
     if (report->>'approvals')::int+1 < (report->>'required')::int then raise exception 'Approval quorum changed';end if;
     if (report->>'year_end')::boolean and (report->>'_post')::boolean then
       perform public.post_year_end_closing(p_org_id,e);
     end if;
   end if;
 when 'lock' then
   if pre.gl_review_sha is distinct from report->>'_proof' then raise exception 'Review changed';end if;
   perform public.final_lock_accounting_period(p_org_id,p_month,msg);
 else raise exception 'Unknown action';
 end case;
 report:=private.gl_close_report(p_org_id,m);
 if op='approve' and report->>'transfer_state'='unverified' then raise exception 'Unverified year-end posting';end if;
 return report-'_proof'-'_post';
end
$$;
revoke all on function public.org_gl_close(uuid,text,jsonb) from public,anon,service_role;
grant execute on function public.org_gl_close(uuid,text,jsonb) to authenticated;

-- Serialize GL postings against close, including callers outside this route.
create function private.gl_close_guard() returns trigger language plpgsql security definer set search_path='' as $$
declare through_day date;
begin
 perform 1 from public.organizations where id=new.org_id for key share;
 select lock_date into through_day from public.org_settings where org_id=new.org_id for share;
 if tg_table_name='year_end_preferences' then
   if new.fiscal_end_month is distinct from coalesce((select fiscal_end_month from public.year_end_preferences where org_id=new.org_id),12)
     and exists(select from public.accounting_periods where org_id=new.org_id and gl_review_sha is not null and (status in ('closed','final_locked') or cycle>1 and through_day is not null))
   then raise exception 'Fiscal calendar is locked';end if;
 elsif exists(select 1 from public.accounting_periods p where p.org_id=new.org_id and p.gl_review_sha is not null
    and p.status in ('closed','final_locked') and new.entry_date<=private.accounting_period_end(p.period_start))
    and not (new.closing_year_end is not null and exists(select 1 from public.accounting_periods p
      where p.org_id=new.org_id and p.period_start=date_trunc('month',new.entry_date)::date and p.status='closed'
        and new.closing_reversal_of is null and p.closed_at=now() and p.closed_by=auth.uid()))
 then raise exception 'This approved GL is closed';end if;
 return new;
end
$$;
revoke all on function private.gl_close_guard() from public,anon,authenticated,service_role;
create trigger gl_close_guard before insert on public.journal_entries for each row execute function private.gl_close_guard();
create trigger gl_calendar_guard before insert or update of fiscal_end_month on public.year_end_preferences for each row execute function private.gl_close_guard();
