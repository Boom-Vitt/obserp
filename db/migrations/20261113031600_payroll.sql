-- Monthly payroll: employee pay setup, a run that is reviewed, approved and posted, and payslips.
-- Every amount and rate is entered by the workspace. Nothing here calculates or certifies
-- statutory tax or social security, and the journal is not signed statutory books.

create table public.payroll_pay_setups (
  org_id uuid not null references public.organizations(id) on delete cascade,
  employee_id uuid not null,
  salary_satang bigint not null check(salary_satang between 0 and 999999999999),
  overtime_hourly_satang bigint not null default 0 check(overtime_hourly_satang between 0 and 999999999999),
  withholding_tax_satang bigint not null default 0 check(withholding_tax_satang between 0 and 999999999999),
  social_security boolean not null default true,
  active boolean not null default true,
  components jsonb not null default '[]' check(jsonb_typeof(components)='array'),
  updated_at timestamptz not null default now(),
  primary key(org_id,employee_id),
  foreign key(org_id,employee_id) references public.memberships(org_id,user_id)
);

create table public.payroll_runs (
  id uuid primary key,
  org_id uuid not null references public.organizations(id) on delete cascade,
  kind text not null check(kind in ('regular','adjustment')),
  period_month date not null check(isfinite(period_month) and extract(day from period_month)=1),
  pay_date date not null check(isfinite(pay_date)),
  adjusts_run_id uuid,
  note text check(length(btrim(note)) between 1 and 500),
  social_security_bps integer not null check(social_security_bps between 0 and 10000),
  social_security_cap_satang bigint not null check(social_security_cap_satang between 0 and 999999999999),
  status text not null default 'draft' check(status in ('draft','approved','posted')),
  created_by uuid references auth.users(id) on delete set null,
  approved_by uuid references auth.users(id) on delete set null,
  approved_at timestamptz,
  posted_at timestamptz,
  created_at timestamptz not null default now(),
  unique(org_id,id),
  foreign key(org_id,adjusts_run_id) references public.payroll_runs(org_id,id),
  check((kind='adjustment')=(adjusts_run_id is not null)),
  check(kind='regular' or note is not null),
  check((status='draft')=(approved_at is null)),
  check((status='posted')=(posted_at is not null))
);
create unique index payroll_runs_one_regular_idx on public.payroll_runs(org_id,period_month) where kind='regular';
create index payroll_runs_adjusts_idx on public.payroll_runs(org_id,adjusts_run_id);
create index payroll_runs_created_by_idx on public.payroll_runs(created_by);
create index payroll_runs_approved_by_idx on public.payroll_runs(approved_by);

-- A payslip is a frozen document: its lines and the employee name are copied in when the run is calculated.
create table public.payroll_payslips (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null,
  run_id uuid not null,
  employee_id uuid not null,
  employee_name text not null check(length(btrim(employee_name)) between 1 and 200),
  overtime_minutes integer not null default 0 check(overtime_minutes between 0 and 44640),
  lines jsonb not null check(jsonb_typeof(lines)='array'),
  gross_satang bigint not null,
  deduction_satang bigint not null,
  net_satang bigint not null,
  employer_satang bigint not null,
  unique(run_id,employee_id),
  foreign key(org_id,run_id) references public.payroll_runs(org_id,id) on delete cascade,
  foreign key(org_id,employee_id) references public.memberships(org_id,user_id),
  check(net_satang=gross_satang-deduction_satang)
);
create index payroll_payslips_run_idx on public.payroll_payslips(org_id,run_id);
create index payroll_payslips_employee_idx on public.payroll_payslips(org_id,employee_id);

alter table public.journal_entries add column source_payroll_run_id uuid;
alter table public.journal_entries add constraint journal_entries_source_payroll_run
  foreign key(org_id,source_payroll_run_id) references public.payroll_runs(org_id,id) on delete cascade;
create unique index journal_entries_one_payroll_run on public.journal_entries(org_id,source_payroll_run_id) where source_payroll_run_id is not null;
create index journal_entries_org_id_source_payroll_run_id_fk_idx on public.journal_entries(org_id,source_payroll_run_id);

create function private.payroll_access(target_org uuid)
returns boolean language sql stable security definer set search_path='' as $$
  select private.is_org_member(target_org) and 'payroll:access'=any(public.my_permissions(target_org));
$$;
revoke all on function private.payroll_access(uuid) from public,anon,service_role;
grant execute on function private.payroll_access(uuid) to authenticated;

-- Whole satang up to 12 digits, or null for anything else.
create function private.payroll_satang(p_value jsonb)
returns bigint language sql immutable set search_path='' as $$
  select case when jsonb_typeof(p_value)='number' and p_value::text ~ '^-?[0-9]{1,12}$' then (p_value::text)::bigint end;
$$;
revoke all on function private.payroll_satang(jsonb) from public,anon,authenticated,service_role;

-- A posted run never changes. Removing a whole workspace may still cascade.
create function private.payroll_guard_run()
returns trigger language plpgsql set search_path='' as $$
begin
  if old.status='posted' and (tg_op='UPDATE' or exists(select 1 from public.organizations where id=old.org_id)) then
    raise exception 'A posted payroll run is locked. Correct it with an adjustment run.';
  end if;
  if tg_op='DELETE' then return old; end if;
  return new;
end;
$$;
create function private.payroll_guard_payslip()
returns trigger language plpgsql set search_path='' as $$
declare target public.payroll_payslips; run_status text;
begin
  if tg_op='DELETE' then target:=old; else target:=new; end if;
  select status into run_status from public.payroll_runs where org_id=target.org_id and id=target.run_id;
  if run_status is not null and run_status<>'draft' then raise exception 'Only a draft payroll run can change'; end if;
  return target;
end;
$$;
revoke all on function private.payroll_guard_run(),private.payroll_guard_payslip() from public,anon,authenticated,service_role;
create trigger payroll_runs_lock before update or delete on public.payroll_runs for each row execute function private.payroll_guard_run();
create trigger payroll_payslips_lock before insert or update or delete on public.payroll_payslips for each row execute function private.payroll_guard_payslip();

alter table public.payroll_pay_setups enable row level security;
alter table public.payroll_pay_setups force row level security;
alter table public.payroll_runs enable row level security;
alter table public.payroll_runs force row level security;
alter table public.payroll_payslips enable row level security;
alter table public.payroll_payslips force row level security;
revoke all on public.payroll_pay_setups,public.payroll_runs,public.payroll_payslips from anon,authenticated,service_role;
grant select on public.payroll_pay_setups,public.payroll_runs,public.payroll_payslips to authenticated;
create policy payroll_pay_setups_read on public.payroll_pay_setups for select to authenticated using(private.payroll_access(org_id));
create policy payroll_runs_read on public.payroll_runs for select to authenticated using(private.payroll_access(org_id));
create policy payroll_payslips_read on public.payroll_payslips for select to authenticated using(private.payroll_access(org_id));

create function public.payroll_set_pay_setup(p_org_id uuid,p_employee_id uuid,p_salary_satang bigint,p_overtime_hourly_satang bigint,p_withholding_tax_satang bigint,p_social_security boolean,p_active boolean,p_components jsonb)
returns void language plpgsql security definer set search_path='' as $$
declare item jsonb; clean jsonb:='[]'; amount bigint;
begin
  if not private.payroll_access(p_org_id) then raise exception 'Payroll access required'; end if;
  if p_social_security is null or p_active is null or p_components is null or jsonb_typeof(p_components)<>'array' or jsonb_array_length(p_components)>20 then raise exception 'Invalid pay setup'; end if;
  if not exists(select 1 from public.memberships where org_id=p_org_id and user_id=p_employee_id) then raise exception 'Employee is not a workspace member'; end if;
  for item in select value from jsonb_array_elements(p_components) loop
    amount:=private.payroll_satang(item->'amountSatang');
    if coalesce(item->>'kind','') not in ('allowance','deduction') or amount is null or amount<=0
       or coalesce(length(btrim(item->>'label')),0) not between 1 and 80 then raise exception 'Invalid pay setup'; end if;
    clean:=clean||jsonb_build_object('kind',item->>'kind','label',btrim(item->>'label'),'amountSatang',amount);
  end loop;
  insert into public.payroll_pay_setups(org_id,employee_id,salary_satang,overtime_hourly_satang,withholding_tax_satang,social_security,active,components)
    values(p_org_id,p_employee_id,p_salary_satang,p_overtime_hourly_satang,p_withholding_tax_satang,p_social_security,p_active,clean)
    on conflict(org_id,employee_id) do update set salary_satang=excluded.salary_satang,overtime_hourly_satang=excluded.overtime_hourly_satang,
      withholding_tax_satang=excluded.withholding_tax_satang,social_security=excluded.social_security,active=excluded.active,components=excluded.components,updated_at=now();
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'payroll_pay_setup',p_employee_id,'updated','Updated an employee pay setup');
end;
$$;

-- Creates a draft run or replaces every payslip of an existing draft. Totals are derived here from the lines.
create function public.payroll_save_run(p_org_id uuid,p_id uuid,p_kind text,p_period_month date,p_pay_date date,p_adjusts_run_id uuid,p_note text,p_social_security_bps integer,p_social_security_cap_satang bigint,p_payslips jsonb)
returns uuid language plpgsql security definer set search_path='' as $$
declare run public.payroll_runs; target public.payroll_runs; slip jsonb; line jsonb; clean jsonb; amount bigint;
  gross bigint; deductions bigint; employer bigint; employee uuid; minutes integer; display text; line_type text; line_code text; line_label text;
begin
  if not private.payroll_access(p_org_id) then raise exception 'Payroll access required'; end if;
  if p_id is null or coalesce(p_kind,'') not in ('regular','adjustment') or p_pay_date is null or not isfinite(p_pay_date)
     or p_payslips is null or jsonb_typeof(p_payslips)<>'array' or jsonb_array_length(p_payslips)>2000 then raise exception 'Invalid payroll run'; end if;
  if p_kind='adjustment' and nullif(btrim(p_note),'') is null then raise exception 'An adjustment run needs a reason'; end if;
  select * into run from public.payroll_runs where id=p_id for update;
  if found then
    if run.org_id<>p_org_id or run.kind<>p_kind then raise exception 'Payroll run unavailable'; end if;
    if run.status<>'draft' then raise exception 'Only a draft payroll run can change'; end if;
    update public.payroll_runs set pay_date=p_pay_date,note=nullif(btrim(p_note),''),
      social_security_bps=case when p_kind='regular' then p_social_security_bps else social_security_bps end,
      social_security_cap_satang=case when p_kind='regular' then p_social_security_cap_satang else social_security_cap_satang end
      where id=p_id;
  elsif p_kind='adjustment' then
    select * into target from public.payroll_runs where org_id=p_org_id and id=p_adjusts_run_id;
    if not found or target.status<>'posted' then raise exception 'Only a posted payroll run can be adjusted'; end if;
    insert into public.payroll_runs(id,org_id,kind,period_month,pay_date,adjusts_run_id,note,social_security_bps,social_security_cap_satang,created_by)
      values(p_id,p_org_id,'adjustment',target.period_month,p_pay_date,target.id,btrim(p_note),target.social_security_bps,target.social_security_cap_satang,auth.uid());
  else
    if p_period_month is null or not isfinite(p_period_month) or extract(day from p_period_month)<>1 then raise exception 'Invalid payroll run'; end if;
    insert into public.payroll_runs(id,org_id,kind,period_month,pay_date,note,social_security_bps,social_security_cap_satang,created_by)
      values(p_id,p_org_id,'regular',p_period_month,p_pay_date,nullif(btrim(p_note),''),p_social_security_bps,p_social_security_cap_satang,auth.uid());
  end if;
  delete from public.payroll_payslips where org_id=p_org_id and run_id=p_id;
  for slip in select value from jsonb_array_elements(p_payslips) loop
    employee:=(slip->>'employeeId')::uuid;
    minutes:=coalesce((slip->>'overtimeMinutes')::integer,0);
    if employee is null or jsonb_typeof(slip->'lines') is distinct from 'array' or jsonb_array_length(slip->'lines') not between 1 and 40 then raise exception 'Invalid payslip'; end if;
    if not exists(select 1 from public.memberships where org_id=p_org_id and user_id=employee) then raise exception 'Employee is not a workspace member'; end if;
    if exists(select 1 from public.payroll_payslips where run_id=p_id and employee_id=employee) then raise exception 'An employee appears twice in the payroll run'; end if;
    clean:='[]'; gross:=0; deductions:=0; employer:=0;
    for line in select value from jsonb_array_elements(slip->'lines') loop
      line_type:=coalesce(line->>'type',''); line_code:=coalesce(line->>'code',''); line_label:=btrim(coalesce(line->>'label',''));
      amount:=private.payroll_satang(line->'amountSatang');
      if not ((line_type='earning' and line_code in ('salary','allowance','overtime'))
           or (line_type='deduction' and line_code in ('social_security','withholding_tax','other'))
           or (line_type='employer' and line_code='social_security'))
         or amount is null or amount=0 or (p_kind='regular' and amount<0) or length(line_label)>80
         or (line_code in ('allowance','other') and line_label='') then raise exception 'Invalid payslip line'; end if;
      if line_type='earning' then gross:=gross+amount; elsif line_type='deduction' then deductions:=deductions+amount; else employer:=employer+amount; end if;
      clean:=clean||jsonb_build_object('type',line_type,'code',line_code,'label',line_label,'amountSatang',amount);
    end loop;
    if p_kind='regular' and gross<deductions then raise exception 'Deductions exceed gross pay'; end if;
    select nullif(btrim(full_name),'') into display from public.profiles where id=employee;
    insert into public.payroll_payslips(org_id,run_id,employee_id,employee_name,overtime_minutes,lines,gross_satang,deduction_satang,net_satang,employer_satang)
      values(p_org_id,p_id,employee,coalesce(display,'Employee '||left(employee::text,8)),minutes,clean,gross,deductions,gross-deductions,employer);
  end loop;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'payroll_run',p_id,'calculated','Calculated a draft payroll run');
  return p_id;
exception when unique_violation then
  raise exception 'A payroll run for this month already exists';
end;
$$;

-- approve and reopen move a run between draft and approved; post locks it and writes one balanced draft journal; discard removes a draft.
create function public.payroll_transition_run(p_org_id uuid,p_id uuid,p_action text)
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
  elsif not private.is_org_finance(p_org_id) then
    raise exception 'Only owners, admins, and accountants can approve or post payroll';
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
    insert into public.gl_accounts(org_id,code,name_th,name_en,kind) values
      (p_org_id,'2140','ภาษีหัก ณ ที่จ่ายค้างจ่าย','Withholding payable','liability'),
      (p_org_id,'2150','เงินเดือนค้างจ่าย','Salaries payable','liability'),
      (p_org_id,'2160','เงินสมทบประกันสังคมค้างจ่าย','Social security payable','liability'),
      (p_org_id,'2170','เงินหักจากพนักงานค้างจ่าย','Payroll deductions payable','liability'),
      (p_org_id,'6110','เงินเดือนและค่าจ้าง','Salaries and wages','expense'),
      (p_org_id,'6120','เงินสมทบประกันสังคมส่วนนายจ้าง','Employer social security contribution','expense')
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

-- An employee reads only their own payslips, once the run is approved or posted.
create function public.payroll_my_payslips(p_org_id uuid)
returns table(id uuid,run_id uuid,kind text,period_month date,pay_date date,status text,note text,employee_name text,overtime_minutes integer,lines jsonb,gross_satang bigint,deduction_satang bigint,net_satang bigint,employer_satang bigint)
language sql stable security definer set search_path='' as $$
  select p.id,p.run_id,r.kind,r.period_month,r.pay_date,r.status,r.note,p.employee_name,p.overtime_minutes,p.lines,p.gross_satang,p.deduction_satang,p.net_satang,p.employer_satang
  from public.payroll_payslips p join public.payroll_runs r on r.org_id=p.org_id and r.id=p.run_id
  where p.org_id=p_org_id and p.employee_id=(select auth.uid()) and r.status in ('approved','posted') and private.is_org_member(p_org_id)
  order by r.pay_date desc,r.created_at desc,p.id;
$$;

-- Workspace members with display names, for payroll staff who may not otherwise list memberships.
create function public.payroll_employees(p_org_id uuid)
returns table(employee_id uuid,full_name text)
language sql stable security definer set search_path='' as $$
  select m.user_id,coalesce(nullif(btrim(p.full_name),''),'Employee '||left(m.user_id::text,8))
  from public.memberships m left join public.profiles p on p.id=m.user_id
  where m.org_id=p_org_id and private.payroll_access(p_org_id)
  order by 2,1;
$$;

revoke all on function public.payroll_set_pay_setup(uuid,uuid,bigint,bigint,bigint,boolean,boolean,jsonb),public.payroll_save_run(uuid,uuid,text,date,date,uuid,text,integer,bigint,jsonb),public.payroll_transition_run(uuid,uuid,text),public.payroll_my_payslips(uuid),public.payroll_employees(uuid) from public,anon,service_role;
grant execute on function public.payroll_set_pay_setup(uuid,uuid,bigint,bigint,bigint,boolean,boolean,jsonb),public.payroll_save_run(uuid,uuid,text,date,date,uuid,text,integer,bigint,jsonb),public.payroll_transition_run(uuid,uuid,text),public.payroll_my_payslips(uuid),public.payroll_employees(uuid) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and (c.relname in ('payroll_pay_setups','payroll_runs','payroll_payslips') or (c.relname='journal_entries' and a.attname='source_payroll_run_id')) and c.relkind='r'
on conflict do nothing;
