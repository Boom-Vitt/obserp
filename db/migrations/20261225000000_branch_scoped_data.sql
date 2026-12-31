-- Branch-scoped data (multi-branch demo).
--
-- The app's server client sends `x-bbn-branch: <org_id>:<branch_code>` while a reader views one branch
-- (lib/supabase/server.ts, from the branch picker's cookie). With no header (one branch, or "all branches
-- overview") nothing below changes what anyone sees.
--
-- Master data gets `home_branch`: a branch code, or NULL for data every branch shares (head-office
-- customers, common products). Documents that already carry `branch_code` use it. While a branch is
-- viewed, a RESTRICTIVE select policy keeps rows of other branches out (shared rows stay), new rows take
-- the viewed branch, and new document numbers use its series.
--
-- This is a view filter driven by the reader's own choice, not an access boundary: a member may still pick
-- any branch. Per-user branch rights (branch memberships checked in these policies) are the next step.

-- "<org>:<code>" from the header, only when that code is an active branch of a workspace with more than one
-- active branch. A stale cookie (the workspace is back to one branch, or the branch was closed) filters nothing,
-- so single-branch workspaces behave exactly as before. Policies call it once per statement: (select ...).
create function private.viewed_branch_key()
returns text language plpgsql stable security definer set search_path = '' as $$
declare
  h text := coalesce(nullif(current_setting('request.headers', true), ''), '{}')::json ->> 'x-bbn-branch';
  workspace uuid;
begin
  if h is null or h !~ '^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}:[0-9]{5}$' then return null; end if;
  workspace := split_part(h, ':', 1)::uuid;
  if exists (select 1 from public.org_branches b where b.org_id = workspace and b.branch_code = split_part(h, ':', 2) and b.active)
    and (select count(*) from public.org_branches b where b.org_id = workspace and b.active) > 1 then
    return h;
  end if;
  return null;
end;
$$;

-- Row test for the select policies: shared (no branch), another workspace, no branch viewed, or the viewed branch.
create function private.in_branch_view(p_org uuid, p_branch text, p_key text)
returns boolean language sql immutable set search_path = '' as $$
  select p_branch is null or p_key is null or split_part(p_key, ':', 1) <> p_org::text or split_part(p_key, ':', 2) = p_branch
$$;

create function private.viewed_branch(p_org uuid)
returns text language sql stable set search_path = '' as $$
  select case when split_part(k, ':', 1) = p_org::text then split_part(k, ':', 2) end from (select private.viewed_branch_key() as k) key
$$;

create function private.in_viewed_branch(p_org uuid, p_branch text)
returns boolean language sql stable set search_path = '' as $$
  select private.in_branch_view(p_org, p_branch, private.viewed_branch_key())
$$;

-- BEFORE INSERT: an empty branch column (TG_ARGV[0]) takes the viewed branch.
create function private.fill_viewed_branch()
returns trigger language plpgsql set search_path = '' as $$
declare col text := tg_argv[0]; viewed text;
begin
  if to_jsonb(new) ->> col is null then
    viewed := private.viewed_branch(new.org_id);
    if viewed is not null then new := jsonb_populate_record(new, jsonb_build_object(col, viewed)); end if;
  end if;
  return new;
end;
$$;

revoke all on function private.viewed_branch_key(), private.in_branch_view(uuid, text, text), private.viewed_branch(uuid), private.in_viewed_branch(uuid, text), private.fill_viewed_branch() from public, anon;
grant execute on function private.viewed_branch_key(), private.in_branch_view(uuid, text, text), private.viewed_branch(uuid), private.in_viewed_branch(uuid, text) to authenticated, service_role;
grant execute on function private.fill_viewed_branch() to authenticated, service_role;


alter table public.clients add column home_branch text constraint clients_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.clients add constraint clients_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index clients_home_branch_idx on public.clients(org_id, home_branch);
create trigger clients_fill_viewed_branch before insert on public.clients for each row execute function private.fill_viewed_branch('home_branch');
create policy clients_viewed_branch on public.clients as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('clients', 'home_branch', 'internal', 'unverified', true);

alter table public.contacts add column home_branch text constraint contacts_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.contacts add constraint contacts_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index contacts_home_branch_idx on public.contacts(org_id, home_branch);
create trigger contacts_fill_viewed_branch before insert on public.contacts for each row execute function private.fill_viewed_branch('home_branch');
create policy contacts_viewed_branch on public.contacts as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('contacts', 'home_branch', 'internal', 'unverified', true);

alter table public.deals add column home_branch text constraint deals_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.deals add constraint deals_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index deals_home_branch_idx on public.deals(org_id, home_branch);
create trigger deals_fill_viewed_branch before insert on public.deals for each row execute function private.fill_viewed_branch('home_branch');
create policy deals_viewed_branch on public.deals as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('deals', 'home_branch', 'internal', 'unverified', true);

alter table public.vendors add column home_branch text constraint vendors_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.vendors add constraint vendors_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index vendors_home_branch_idx on public.vendors(org_id, home_branch);
create trigger vendors_fill_viewed_branch before insert on public.vendors for each row execute function private.fill_viewed_branch('home_branch');
create policy vendors_viewed_branch on public.vendors as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('vendors', 'home_branch', 'internal', 'unverified', true);

alter table public.projects add column home_branch text constraint projects_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.projects add constraint projects_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index projects_home_branch_idx on public.projects(org_id, home_branch);
create trigger projects_fill_viewed_branch before insert on public.projects for each row execute function private.fill_viewed_branch('home_branch');
create policy projects_viewed_branch on public.projects as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('projects', 'home_branch', 'internal', 'unverified', true);

alter table public.products add column home_branch text constraint products_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.products add constraint products_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index products_home_branch_idx on public.products(org_id, home_branch);
create trigger products_fill_viewed_branch before insert on public.products for each row execute function private.fill_viewed_branch('home_branch');
create policy products_viewed_branch on public.products as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('products', 'home_branch', 'internal', 'unverified', true);

alter table public.warehouses add column home_branch text constraint warehouses_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.warehouses add constraint warehouses_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index warehouses_home_branch_idx on public.warehouses(org_id, home_branch);
create trigger warehouses_fill_viewed_branch before insert on public.warehouses for each row execute function private.fill_viewed_branch('home_branch');
create policy warehouses_viewed_branch on public.warehouses as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('warehouses', 'home_branch', 'internal', 'unverified', true);

alter table public.hr_ssf_employees add column home_branch text constraint hr_ssf_employees_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.hr_ssf_employees add constraint hr_ssf_employees_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index hr_ssf_employees_home_branch_idx on public.hr_ssf_employees(org_id, home_branch);
create trigger hr_ssf_employees_fill_viewed_branch before insert on public.hr_ssf_employees for each row execute function private.fill_viewed_branch('home_branch');
create policy hr_ssf_employees_viewed_branch on public.hr_ssf_employees as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('hr_ssf_employees', 'home_branch', 'internal', 'unverified', true);

alter table public.payroll_pay_setups add column home_branch text constraint payroll_pay_setups_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.payroll_pay_setups add constraint payroll_pay_setups_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index payroll_pay_setups_home_branch_idx on public.payroll_pay_setups(org_id, home_branch);
create trigger payroll_pay_setups_fill_viewed_branch before insert on public.payroll_pay_setups for each row execute function private.fill_viewed_branch('home_branch');
create policy payroll_pay_setups_viewed_branch on public.payroll_pay_setups as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('payroll_pay_setups', 'home_branch', 'internal', 'unverified', true);

alter table public.payroll_runs add column home_branch text constraint payroll_runs_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.payroll_runs add constraint payroll_runs_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index payroll_runs_home_branch_idx on public.payroll_runs(org_id, home_branch);
create trigger payroll_runs_fill_viewed_branch before insert on public.payroll_runs for each row execute function private.fill_viewed_branch('home_branch');
create policy payroll_runs_viewed_branch on public.payroll_runs as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('payroll_runs', 'home_branch', 'internal', 'unverified', true);

alter table public.payments add column home_branch text constraint payments_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.payments add constraint payments_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index payments_home_branch_idx on public.payments(org_id, home_branch);
create trigger payments_fill_viewed_branch before insert on public.payments for each row execute function private.fill_viewed_branch('home_branch');
create policy payments_viewed_branch on public.payments as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('payments', 'home_branch', 'internal', 'unverified', true);

alter table public.payment_slips add column home_branch text constraint payment_slips_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.payment_slips add constraint payment_slips_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index payment_slips_home_branch_idx on public.payment_slips(org_id, home_branch);
create trigger payment_slips_fill_viewed_branch before insert on public.payment_slips for each row execute function private.fill_viewed_branch('home_branch');
create policy payment_slips_viewed_branch on public.payment_slips as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('payment_slips', 'home_branch', 'internal', 'unverified', true);

alter table public.bank_accounts add column home_branch text constraint bank_accounts_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.bank_accounts add constraint bank_accounts_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index bank_accounts_home_branch_idx on public.bank_accounts(org_id, home_branch);
create trigger bank_accounts_fill_viewed_branch before insert on public.bank_accounts for each row execute function private.fill_viewed_branch('home_branch');
create policy bank_accounts_viewed_branch on public.bank_accounts as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('bank_accounts', 'home_branch', 'internal', 'unverified', true);

alter table public.bank_statements add column home_branch text constraint bank_statements_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.bank_statements add constraint bank_statements_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index bank_statements_home_branch_idx on public.bank_statements(org_id, home_branch);
create trigger bank_statements_fill_viewed_branch before insert on public.bank_statements for each row execute function private.fill_viewed_branch('home_branch');
create policy bank_statements_viewed_branch on public.bank_statements as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('bank_statements', 'home_branch', 'internal', 'unverified', true);

alter table public.bank_lines add column home_branch text constraint bank_lines_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.bank_lines add constraint bank_lines_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index bank_lines_home_branch_idx on public.bank_lines(org_id, home_branch);
create trigger bank_lines_fill_viewed_branch before insert on public.bank_lines for each row execute function private.fill_viewed_branch('home_branch');
create policy bank_lines_viewed_branch on public.bank_lines as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('bank_lines', 'home_branch', 'internal', 'unverified', true);

alter table public.costs add column home_branch text constraint costs_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.costs add constraint costs_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index costs_home_branch_idx on public.costs(org_id, home_branch);
create trigger costs_fill_viewed_branch before insert on public.costs for each row execute function private.fill_viewed_branch('home_branch');
create policy costs_viewed_branch on public.costs as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('costs', 'home_branch', 'internal', 'unverified', true);

alter table public.journal_entries add column home_branch text constraint journal_entries_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.journal_entries add constraint journal_entries_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index journal_entries_home_branch_idx on public.journal_entries(org_id, home_branch);
create trigger journal_entries_fill_viewed_branch before insert on public.journal_entries for each row execute function private.fill_viewed_branch('home_branch');
create policy journal_entries_viewed_branch on public.journal_entries as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('journal_entries', 'home_branch', 'internal', 'unverified', true);

alter table public.subscriptions add column home_branch text constraint subscriptions_home_branch_check check (home_branch ~ '^[0-9]{5}$');
alter table public.subscriptions add constraint subscriptions_home_branch_fkey foreign key (org_id, home_branch) references public.org_branches(org_id, branch_code);
create index subscriptions_home_branch_idx on public.subscriptions(org_id, home_branch);
create trigger subscriptions_fill_viewed_branch before insert on public.subscriptions for each row execute function private.fill_viewed_branch('home_branch');
create policy subscriptions_viewed_branch on public.subscriptions as restrictive for select to authenticated using (private.in_branch_view(org_id, home_branch, (select private.viewed_branch_key())));
insert into public.privacy_classification(table_name, column_name, classification, protection, review_required) values ('subscriptions', 'home_branch', 'internal', 'unverified', true);

create policy invoices_viewed_branch on public.invoices as restrictive for select to authenticated using (private.in_branch_view(org_id, branch_code, (select private.viewed_branch_key())));

create policy quotes_viewed_branch on public.quotes as restrictive for select to authenticated using (private.in_branch_view(org_id, branch_code, (select private.viewed_branch_key())));

create policy purchase_orders_viewed_branch on public.purchase_orders as restrictive for select to authenticated using (private.in_branch_view(org_id, branch_code, (select private.viewed_branch_key())));

create policy credit_notes_viewed_branch on public.credit_notes as restrictive for select to authenticated using (private.in_branch_view(org_id, branch_code, (select private.viewed_branch_key())));

create policy expense_claims_viewed_branch on public.expense_claims as restrictive for select to authenticated using (private.in_branch_view(org_id, branch_code, (select private.viewed_branch_key())));

create policy stock_documents_viewed_branch on public.stock_documents as restrictive for select to authenticated using (private.in_branch_view(org_id, branch_code, (select private.viewed_branch_key())));

create policy vendor_payment_runs_viewed_branch on public.vendor_payment_runs as restrictive for select to authenticated using (private.in_branch_view(org_id, branch_code, (select private.viewed_branch_key())));

create policy purchase_withholdings_viewed_branch on public.purchase_withholdings as restrictive for select to authenticated using (private.in_branch_view(org_id, branch_code, (select private.viewed_branch_key())));

create trigger invoices_fill_viewed_branch before insert on public.invoices for each row execute function private.fill_viewed_branch('branch_code');

-- New document numbers (quotes, purchase orders, claims, stock documents, ...) use the viewed branch's series.
create or replace function private.document_branch(p_org_id uuid, p_branch text default null, p_require_active boolean default true)
returns text language plpgsql security definer set search_path = '' as $$
declare branch text; configured text; active boolean;
begin
  select nullif(btrim(tax_invoice_template->>'branch_code'), '') into configured
    from public.org_settings where org_id = p_org_id for share;
  branch := coalesce(nullif(btrim(p_branch), ''), private.viewed_branch(p_org_id), configured, '00000');
  if branch !~ '^[0-9]{5}$' then raise exception 'A 5-digit branch code is required'; end if;
  select b.active into active from public.org_branches b where b.org_id = p_org_id and b.branch_code = branch for share;
  if p_require_active then
    if active = false then raise exception 'Branch % is inactive', branch; end if;
    if active is null and branch is distinct from configured and branch <> '00000' then
      raise exception 'Branch % is not registered on the business profile', branch;
    end if;
  end if;
  return branch;
end;
$$;

-- HR employees are read through this definer command, which RLS does not reach: filter its list too.
CREATE OR REPLACE FUNCTION public.hr_employee_command(p_org uuid, p_command text, p_data jsonb DEFAULT '{}'::jsonb)
 RETURNS jsonb
 LANGUAGE plpgsql
 SECURITY DEFINER
 SET search_path TO ''
AS $function$
declare
  employee uuid; hired date; probation date; ending date;
  document public.hr_employee_documents; previous public.hr_employee_documents;
  result jsonb; page integer:=0; doc_page integer:=0; reminder_page integer:=0; lead integer;
  expires timestamptz; access_ids text[];
begin
  if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
  if p_data is null or jsonb_typeof(p_data)<>'object' then raise exception 'Invalid HR command' using errcode='22023'; end if;
  if p_command='list' then
    page:=coalesce((p_data->>'page')::integer,0); doc_page:=coalesce((p_data->>'doc_page')::integer,0);
    reminder_page:=coalesce((p_data->>'reminder_page')::integer,0);
    if page not between 0 and 100000 or doc_page not between 0 and 100000 or reminder_page not between 0 and 100000 then raise exception 'Invalid page' using errcode='22023'; end if;
    lead:=coalesce((select lead_days from private.hr_employee_settings where org_id=p_org),30);
    with employees as (
      select e.id,e.employee_code,e.full_name,e.hire_date,e.termination_date,r.position,r.department,r.probation_end,r.contract_end,
        (select count(*) from public.hr_employee_documents d where d.org_id=p_org and d.employee_id=e.id) as document_count
      from public.hr_ssf_employees e left join public.hr_employee_records r on r.org_id=e.org_id and r.employee_id=e.id
      where e.org_id=p_org and private.in_viewed_branch(p_org,e.home_branch) order by e.employee_code,e.id limit 25 offset page*25
    )
    select jsonb_build_object('employees',coalesce((select jsonb_agg(to_jsonb(e) order by e.employee_code,e.id) from employees e),'[]'),
      'total',(select count(*) from public.hr_ssf_employees e where e.org_id=p_org and private.in_viewed_branch(p_org,e.home_branch)),
      'documents',coalesce((select jsonb_agg(to_jsonb(d) order by d.created_at desc,d.id) from employees e cross join lateral (
        select id,employee_id,created_at,previous_id,to_char(timezone('Asia/Bangkok',erase_after),'YYYY-MM-DD') as erase_after,legal_hold,erased_at from public.hr_employee_documents
        where org_id=p_org and employee_id=e.id order by created_at desc,id limit 10 offset doc_page*10
      ) d),'[]'),
      'reminders',coalesce((select jsonb_agg(to_jsonb(d)) from (select * from private.employee_due_dates(p_org,lead) order by due_on,employee_id,kind limit 25 offset reminder_page*25) d),'[]'),
      'reminder_total',(select count(*) from private.employee_due_dates(p_org,lead)),
      'settings',jsonb_build_object('lead_days',lead,'enabled',coalesce((select enabled from private.hr_employee_settings where org_id=p_org),false))) into result;
    insert into public.audit_log(org_id,actor_id,entity,action,summary) values(p_org,auth.uid(),'hr_employee','read','Read HR employee view');
    select array_agg(distinct employee_id) into access_ids from (
      select value->>'id' as employee_id from jsonb_array_elements(result->'employees')
      union select value->>'employee_id' from jsonb_array_elements(result->'reminders')
    ) ids;
    if cardinality(access_ids)>0 then
      perform public.record_data_access(p_org,'detail','employee',access_ids,
        array['employee_code','full_name','hire_date','position','department','probation_end','contract_end','documents'],'hr_records');
    end if;
    return result;
  elsif p_command='settings' then
    if jsonb_typeof(p_data->'enabled') is distinct from 'boolean' or (p_data->>'lead_days')::integer not between 0 and 365 or p_data->>'lead_days' is null then raise exception 'Invalid reminder settings' using errcode='22023'; end if;
    insert into private.hr_employee_settings(org_id,enabled,lead_days) values(p_org,(p_data->>'enabled')::boolean,(p_data->>'lead_days')::integer)
      on conflict(org_id) do update set enabled=excluded.enabled,lead_days=excluded.lead_days;
  elsif p_command in ('document','document_policy','delete_document') then
    select employee_id into employee from public.hr_employee_documents where org_id=p_org and id=(p_data->>'id')::uuid;
    perform 1 from public.hr_ssf_employees where org_id=p_org and id=employee for update;
    if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
    select * into document from public.hr_employee_documents where org_id=p_org and id=(p_data->>'id')::uuid for update;
    if not found or document.erased_at is not null then raise exception 'Document unavailable' using errcode='P0002'; end if;
    if p_command='document' then
      if not document.legal_hold and document.erase_after<=now() then raise exception 'Document unavailable' using errcode='P0002'; end if;
      insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(p_org,auth.uid(),'hr_employee_document',document.id,'read','Read encrypted employee document');
      perform public.record_data_access(p_org,'export','employee',array[document.employee_id::text],
        array['document_content','document_filename'],'hr_documents',1);
      return jsonb_build_object('id',document.id,'employee_id',document.employee_id,'metadata',document.metadata,'ciphertext',document.ciphertext);
    end if;
    if coalesce(length(btrim(p_data->>'review_ref')),0) not between 1 and 200 then raise exception 'Review reference required' using errcode='22023'; end if;
    if p_command='delete_document' then
      if document.legal_hold or p_data->'confirmed' is distinct from 'true'::jsonb then raise exception 'Document held or erasure not confirmed' using errcode='22023'; end if;
      update public.hr_employee_documents set metadata=null,ciphertext=null,erased_at=now() where org_id=p_org and id=document.id;
    else
      expires:=nullif(p_data->>'erase_after','')::timestamptz;
      if jsonb_typeof(p_data->'legal_hold') is distinct from 'boolean' or expires is null or not isfinite(expires) then raise exception 'Retention date and hold decision required' using errcode='22023'; end if;
      update public.hr_employee_documents set erase_after=expires,legal_hold=(p_data->>'legal_hold')::boolean where org_id=p_org and id=document.id;
    end if;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary,meta)
      values(p_org,auth.uid(),'hr_employee_document',document.id,p_command,'Reviewed employee document lifecycle',jsonb_build_object('reviewRef',btrim(p_data->>'review_ref')));
    return '{}'::jsonb;
  elsif p_command='profile' then
    employee:=(p_data->>'employee_id')::uuid;
    hired:=(p_data->>'hire_date')::date;
    if employee is null or hired is null then raise exception 'Invalid employee profile' using errcode='22023'; end if;
    perform 1 from public.organizations where id=p_org for update;
    if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
    if exists(select 1 from public.hr_ssf_employees where id=employee and org_id<>p_org) then raise exception 'Employee unavailable' using errcode='P0002'; end if;
    insert into public.hr_ssf_employees(id,org_id,employee_code,full_name,hire_date)
      values(employee,p_org,btrim(p_data->>'employee_code'),btrim(p_data->>'full_name'),hired)
      on conflict(id) do update set employee_code=excluded.employee_code,full_name=excluded.full_name,hire_date=excluded.hire_date,updated_at=now()
        where hr_ssf_employees.org_id=p_org;
    if not found then raise exception 'Employee unavailable' using errcode='P0002'; end if;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary) values(p_org,auth.uid(),'hr_employee',employee,'profile','Saved employee identity');
    return '{}'::jsonb;
  elsif p_command in ('save','attach','check_employee') then
    employee:=(p_data->>'employee_id')::uuid;
    select hire_date into hired from public.hr_ssf_employees where org_id=p_org and id=employee for update;
    if not found then raise exception 'Employee unavailable' using errcode='P0002'; end if;
    if not private.hr_ssf_manager(p_org) then raise exception 'HR administrator access required' using errcode='42501'; end if;
    if p_command='check_employee' then return '{}'::jsonb; end if;
    if p_command='save' then
      probation:=nullif(p_data->>'probation_end','')::date; ending:=nullif(p_data->>'contract_end','')::date;
      if probation<hired or ending<hired then raise exception 'Contract dates cannot precede hire date' using errcode='22023'; end if;
      insert into public.hr_employee_records(org_id,employee_id,position,department,probation_end,contract_end)
        values(p_org,employee,btrim(p_data->>'position'),btrim(p_data->>'department'),probation,ending)
        on conflict(org_id,employee_id) do update set position=excluded.position,department=excluded.department,probation_end=excluded.probation_end,contract_end=excluded.contract_end,updated_at=now();
    else
      expires:=nullif(p_data->>'erase_after','')::timestamptz;
      if expires is null or not isfinite(expires) or expires<=now() then raise exception 'Future retention date required' using errcode='22023'; end if;
      if nullif(p_data->>'previous_id','') is not null then
        select * into previous from public.hr_employee_documents where org_id=p_org and id=(p_data->>'previous_id')::uuid and employee_id=employee;
        if not found then raise exception 'Previous document unavailable' using errcode='P0002'; end if;
      end if;
      insert into public.hr_employee_documents(org_id,id,employee_id,metadata,ciphertext,previous_id,erase_after)
        values(p_org,(p_data->>'id')::uuid,employee,p_data->>'metadata',p_data->>'ciphertext',previous.id,expires);
    end if;
    insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
      values(p_org,auth.uid(),case when p_command='save' then 'hr_employee' else 'hr_employee_document' end,
        case when p_command='save' then employee else (p_data->>'id')::uuid end,p_command,'Saved HR employee data');
    return '{}'::jsonb;
  else raise exception 'Invalid HR command' using errcode='22023';
  end if;
  insert into public.audit_log(org_id,actor_id,entity,action,summary) values(p_org,auth.uid(),'hr_employee',p_command,'Updated HR employee settings');
  return '{}'::jsonb;
end $function$;
