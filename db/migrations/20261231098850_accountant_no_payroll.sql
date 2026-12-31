-- Owner decisions 2026-12-08: the built-in accountant gets no payroll desk ("social-security reporting only"), and
-- "Accounting manager and group CFO, plus owner and admin" approve and post payroll to the ledger.
-- The accountant loses every payroll key; nothing else in role_permissions moves. private.is_org_finance is unchanged
-- for every other finance function; payroll_transition_run alone now asks private.payroll_finance instead, so an
-- accountant base membership no longer counts for payroll, including combined with an HR or payroll role. Payroll
-- access is still required first. Known limit, as before: hr_manager holds payroll:approve but is not payroll finance,
-- and the payroll_specialist reviewer path is unchanged. Known limit (no grant change): reopen also needs payroll:edit, so
-- only owner and admin reopen an approved run. The accountant's social-security reports run without payroll
-- keys (hr_ssf_viewer; hr_ssf_posted_payroll since 20261231098830).
-- Ported from #1016 (20261231094600); safe to re-run on a database that already applied that file.
begin;

alter table public.role_permissions disable trigger guard_role_permissions;
delete from public.role_permissions where role_key='accountant' and split_part(permission_key,':',1)='payroll';
alter table public.role_permissions enable trigger guard_role_permissions;

-- Owner or admin by membership, or the acct_manager or grp_cfo role in this workspace, on an allowed session. The role
-- counts unbound, or bound and active, as in erp_scope_allows: a pending or deactivated binding does not post payroll.
create or replace function private.payroll_finance(p_org uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select private.is_org_member(p_org) and (select private.session_assurance_allowed()) and private.workspace_sso_allowed(p_org)
    and (exists(select 1 from public.memberships where org_id=p_org and user_id=(select auth.uid()) and role in ('owner','admin')
          and deactivated_at is null)
      or exists(select 1 from public.user_roles u left join public.staff_role_bindings b using(org_id,user_id,role_key)
          where u.org_id=p_org and u.user_id=(select auth.uid()) and u.role_key in ('acct_manager','grp_cfo')
          and (b.role_key is null or b.active)))
$$;
revoke all on function private.payroll_finance(uuid) from public,anon,authenticated,service_role;

-- Commander ruling 2026-12-08 (option c): the group CFO posts payroll without finance:create. The module guard runs as
-- the caller even inside this definer command, so the post branch of payroll_transition_run writes a mark for its own
-- transaction, after payroll_access and payroll_finance have passed (clients cannot write this table), and removes it
-- before it returns. While it stands, the guard accepts only journal lines of the journal entry sourced from the marked
-- run, and the six standard payroll accounts (private.payroll_standard_accounts: fixed codes, names and types, never
-- chosen by the caller) that posting creates when missing. Commander ruling 2026-12-08 keeps those six. The entry itself needs finance:approve
-- as before; every other finance write stays refused. No grant changes: grp_cfo still lacks finance:create.
-- Rule (pr-ci gates the mark): the mark exists solely inside the post branch of payroll_transition_run. No later change
-- may set it anywhere else or run any other journal_lines or gl_accounts write while it stands.
create table if not exists private.payroll_post_marks (
  txid bigint primary key,
  org_id uuid not null,
  user_id uuid not null,
  run_id uuid not null
);
alter table private.payroll_post_marks enable row level security;
revoke all on private.payroll_post_marks from public, anon, authenticated, service_role;

create or replace function private.payroll_post_line(p_org uuid, p_entry uuid) returns boolean
language sql stable security definer set search_path='' as $$
  select exists(select 1 from private.payroll_post_marks m join public.journal_entries e
    on e.id=p_entry and e.org_id=m.org_id and e.source_payroll_run_id=m.run_id
    where m.txid=txid_current() and m.org_id=p_org and m.user_id=auth.uid())
$$;
-- The only accounts a payroll posting creates. The post branch inserts exactly these rows, and the guard accepts no other.
create or replace function private.payroll_standard_accounts() returns table(code text, name_th text, name_en text, kind text)
language sql immutable set search_path='' as $$
  values ('2140','ภาษีหัก ณ ที่จ่ายค้างจ่าย','Withholding payable','liability'),
    ('2150','เงินเดือนค้างจ่าย','Salaries payable','liability'),
    ('2160','เงินสมทบประกันสังคมค้างจ่าย','Social security payable','liability'),
    ('2170','เงินหักจากพนักงานค้างจ่าย','Payroll deductions payable','liability'),
    ('6110','เงินเดือนและค่าจ้าง','Salaries and wages','expense'),
    ('6120','เงินสมทบประกันสังคมส่วนนายจ้าง','Employer social security contribution','expense')
$$;
create or replace function private.payroll_post_account(p_org uuid, p_code text, p_name_th text, p_name_en text, p_kind text) returns boolean
language sql stable security definer set search_path='' as $$
  select exists(select 1 from private.payroll_standard_accounts() a where (a.code,a.name_th,a.name_en,a.kind)=(p_code,p_name_th,p_name_en,p_kind))
    and exists(select 1 from private.payroll_post_marks m where m.txid=txid_current() and m.org_id=p_org and m.user_id=auth.uid())
$$;
revoke all on function private.payroll_standard_accounts() from public,anon,authenticated,service_role;
revoke all on function private.payroll_post_line(uuid,uuid), private.payroll_post_account(uuid,text,text,text,text) from public,anon,service_role;
-- The guard triggers' conditions run as the caller.
grant execute on function private.payroll_post_line(uuid,uuid), private.payroll_post_account(uuid,text,text,text,text) to authenticated;

-- Inserts get their own guard trigger with the mark condition; updates and deletes keep guard_module_action.
drop trigger if exists guard_module_action on public.journal_lines;
drop trigger if exists guard_module_insert on public.journal_lines;
create trigger guard_module_action before update or delete on public.journal_lines
  for each row execute function private.guard_module_action();
create trigger guard_module_insert before insert on public.journal_lines for each row
  when (not coalesce(private.payroll_post_line(new.org_id,new.entry_id),false))
  execute function private.guard_module_action();
drop trigger if exists guard_module_action on public.gl_accounts;
drop trigger if exists guard_module_insert on public.gl_accounts;
create trigger guard_module_action before update or delete on public.gl_accounts
  for each row execute function private.guard_module_action();
create trigger guard_module_insert before insert on public.gl_accounts for each row
  when (not coalesce(private.payroll_post_account(new.org_id,new.code,new.name_th,new.name_en,new.kind),false))
  execute function private.guard_module_action();

create or replace function public.payroll_transition_run(p_org_id uuid,p_id uuid,p_action text)
returns void language plpgsql security definer set search_path='' as $$
declare run public.payroll_runs; actor uuid:=auth.uid(); actor_email text; current_lock date; entry_id uuid; rec record; line_count integer:=0; debits bigint:=0;
  gross bigint; employer bigint; net bigint; social bigint; withheld bigint; other bigint; label text;
begin
  if not private.payroll_access(p_org_id) then raise exception 'Payroll access required'; end if;
  select * into run from public.payroll_runs where org_id=p_org_id and id=p_id for update;
  if not found then raise exception 'Payroll run unavailable'; end if;
  if p_action='discard' then
    if run.status<>'draft' then raise exception 'Only a draft payroll run can change'; end if;
    delete from public.payroll_runs where org_id=p_org_id and id=p_id;
  elsif coalesce(p_action,'') not in ('approve','reopen','post') then
    raise exception 'Invalid payroll action';
  elsif not private.payroll_finance(p_org_id) and not (
    p_action='approve' and run.specialist_review_required and private.payroll_specialist_reviewer(p_org_id,actor)
    and private.has_module_action(p_org_id,'payroll','approve')) then
    raise exception 'Only owners, admins, accounting managers and group CFOs can approve or post payroll';
  elsif p_action='approve' then
    if run.status<>'draft' then raise exception 'Only a draft payroll run can be approved'; end if;
    if not exists(select 1 from public.payroll_payslips where org_id=p_org_id and run_id=p_id) then raise exception 'A payroll run needs at least one payslip'; end if;
    update public.payroll_runs set status='approved',approved_by=actor,approved_at=now() where id=p_id;
  elsif p_action='reopen' then
    if run.status<>'approved' then raise exception 'Only an approved payroll run can return to draft'; end if;
    update public.payroll_runs set status='draft',approved_by=null,approved_at=null where id=p_id;
  else
    if run.status<>'approved' then raise exception 'Only an approved payroll run can be posted'; end if;
    select lock_date into current_lock from public.org_settings where org_id=p_org_id;
    if current_lock is null or not isfinite(current_lock) or run.pay_date>current_lock then raise exception 'Post a journal only into a closed period.'; end if;
    select coalesce(sum(gross_satang),0),coalesce(sum(employer_satang),0),coalesce(sum(net_satang),0) into gross,employer,net
      from public.payroll_payslips where org_id=p_org_id and run_id=p_id;
    select coalesce(sum(private.payroll_satang(l->'amountSatang')) filter(where l->>'code'='social_security'),0),
           coalesce(sum(private.payroll_satang(l->'amountSatang')) filter(where l->>'code'='withholding_tax'),0),
           coalesce(sum(private.payroll_satang(l->'amountSatang')) filter(where l->>'code'='other'),0)
      into social,withheld,other
      from public.payroll_payslips p cross join lateral jsonb_array_elements(p.lines) l
      where p.org_id=p_org_id and p.run_id=p_id and l->>'type'='deduction';
    -- An existing account with a payroll code but another type stops the post; nothing is overwritten.
    select g.code,g.kind,a.kind as want into rec from public.gl_accounts g join private.payroll_standard_accounts() a using(code)
      where g.org_id=p_org_id and g.kind<>a.kind order by g.code limit 1;
    if found then raise exception 'Payroll cannot post: account % is a % account, but payroll posts it as %. Fix the chart of accounts first.',rec.code,rec.kind,rec.want; end if;
    insert into private.payroll_post_marks(txid,org_id,user_id,run_id) values(txid_current(),p_org_id,actor,p_id);
    insert into public.gl_accounts(org_id,code,name_th,name_en,kind)
      select p_org_id,a.code,a.name_th,a.name_en,a.kind from private.payroll_standard_accounts() a
      where not exists(select 1 from public.gl_accounts g where g.org_id=p_org_id and g.code=a.code)
      on conflict(org_id,code) do nothing;
    label:=case when run.kind='adjustment' then 'Payroll adjustment ' else 'Payroll ' end||to_char(run.period_month,'YYYY-MM');
    insert into public.journal_entries(org_id,entry_date,memo,created_by,source_payroll_run_id)
      values(p_org_id,run.pay_date,label,actor,p_id) returning id into entry_id;
    -- Debits are positive. An adjustment may carry negative amounts, which swap sides.
    for rec in select v.code,v.amount from (values('6110',gross),('6120',employer),('2140',-withheld),('2150',-net),('2160',-(employer+social)),('2170',-other)) v(code,amount) where v.amount<>0 order by v.code loop
      line_count:=line_count+1;
      debits:=debits+greatest(rec.amount,0);
      insert into public.journal_lines(org_id,entry_id,line_no,account_code,debit_satang,credit_satang)
        values(p_org_id,entry_id,line_count,rec.code,greatest(rec.amount,0),greatest(-rec.amount,0));
    end loop;
    delete from private.payroll_post_marks where txid=txid_current();
    if line_count<2 then raise exception 'This payroll run has nothing to post'; end if;
    update public.payroll_runs set status='posted',posted_at=now() where id=p_id;
    select nullif(lower(btrim(u.email)),'') into actor_email from auth.users u where u.id=actor;
    insert into public.audit_log(org_id,actor_id,actor_email,entity,entity_id,action,summary,meta)
      values(p_org_id,actor,actor_email,'journal',entry_id,'journal_draft_posted',
        'Posted '||lower(label)||' as a draft journal. This is not signed statutory books and not a ภ.พ.30 or e-Tax filing.',
        jsonb_build_object('entryId',entry_id::text,'entryDate',run.pay_date::text,'debitSatang',debits,'lineCount',line_count,
          'kind','operational_journal','filing',false,'source','payroll_run','period',to_char(run.period_month,'YYYY-MM')));
  end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,actor,'payroll_run',p_id,case p_action when 'approve' then 'approved' when 'reopen' then 'reopened' when 'post' then 'posted' else 'discarded' end,'Changed a payroll run status');
end;
$$;

commit;
