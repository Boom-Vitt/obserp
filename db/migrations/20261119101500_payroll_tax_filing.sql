-- Salary tax filing: employee identity for Revenue Department files, income from a previous
-- employer in the same year, and issued annual withholding certificates (50 bis) that never change.

alter table public.payroll_tax_profiles
  add column title text not null default '' check(length(title)<=100),
  add column first_name text not null default '' check(length(first_name)<=100),
  add column last_name text not null default '' check(length(last_name)<=80),
  add column address_no text not null default '' check(length(address_no)<=40),
  add column street text not null default '' check(length(street)<=100),
  add column tambon text not null default '' check(length(tambon)<=50),
  add column amphur text not null default '' check(length(amphur)<=50),
  add column province text not null default '' check(length(province)<=50),
  add column postal_code text not null default '' check(postal_code ~ '^([0-9]{5})?$'),
  add column prior_income_satang bigint not null default 0 check(prior_income_satang between 0 and 99999999900),
  add column prior_tax_satang bigint not null default 0 check(prior_tax_satang between 0 and 99999999900),
  add column prior_social_security_satang bigint not null default 0 check(prior_social_security_satang between 0 and 99999999900);

create function public.payroll_set_tax_identity(p_org_id uuid,p_employee_id uuid,p_tax_year integer,p_title text,p_first_name text,p_last_name text,p_address_no text,p_street text,p_tambon text,p_amphur text,p_province text,p_postal_code text,p_prior_income_satang bigint,p_prior_tax_satang bigint,p_prior_social_security_satang bigint)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.payroll_access(p_org_id) then raise exception 'Payroll access required'; end if;
  insert into public.payroll_tax_profiles(org_id,employee_id,tax_year,title,first_name,last_name,address_no,street,tambon,amphur,province,postal_code,prior_income_satang,prior_tax_satang,prior_social_security_satang)
    values(p_org_id,p_employee_id,p_tax_year,btrim(coalesce(p_title,'')),btrim(coalesce(p_first_name,'')),btrim(coalesce(p_last_name,'')),btrim(coalesce(p_address_no,'')),btrim(coalesce(p_street,'')),
      btrim(coalesce(p_tambon,'')),btrim(coalesce(p_amphur,'')),btrim(coalesce(p_province,'')),btrim(coalesce(p_postal_code,'')),p_prior_income_satang,p_prior_tax_satang,p_prior_social_security_satang)
    on conflict(org_id,employee_id,tax_year) do update set title=excluded.title,first_name=excluded.first_name,last_name=excluded.last_name,address_no=excluded.address_no,street=excluded.street,
      tambon=excluded.tambon,amphur=excluded.amphur,province=excluded.province,postal_code=excluded.postal_code,
      prior_income_satang=excluded.prior_income_satang,prior_tax_satang=excluded.prior_tax_satang,prior_social_security_satang=excluded.prior_social_security_satang;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'payroll_tax_profile',p_employee_id,'updated','Updated an employee tax filing identity');
end;
$$;

-- One row per issued certificate. Payer, employee and amounts are copied in at issue and never change.
-- A later correction issues a new number; the newest certificate of an employee and year is the current one.
create table public.payroll_tax_certificates (
  id uuid primary key default gen_random_uuid(),
  org_id uuid not null references public.organizations(id) on delete cascade,
  employee_id uuid not null,
  tax_year integer not null check(tax_year between 2000 and 9998),
  seq integer not null check(seq>0),
  form_seq integer not null check(form_seq>0),
  payer_name text not null,
  payer_tax_id text not null check(payer_tax_id ~ '^[0-9]{13}$'),
  payer_address text not null,
  employee_name text not null,
  employee_tax_id text not null check(employee_tax_id ~ '^[0-9]{13}$'),
  employee_address text not null,
  income_satang bigint not null check(income_satang>=0),
  tax_satang bigint not null check(tax_satang>=0),
  social_security_satang bigint not null check(social_security_satang>=0),
  signer_name text not null check(length(signer_name) between 1 and 200),
  signer_position text not null check(length(signer_position)<=200),
  issued_by uuid references auth.users(id) on delete set null,
  issued_at timestamptz not null default now(),
  unique(org_id,tax_year,seq),
  foreign key(org_id,employee_id) references public.memberships(org_id,user_id)
);
create index payroll_tax_certificates_employee_idx on public.payroll_tax_certificates(org_id,employee_id,tax_year);
create index payroll_tax_certificates_issued_by_idx on public.payroll_tax_certificates(issued_by);

-- An issued certificate never changes, even for the database owner. Removing a whole workspace may still
-- cascade, and removing the issuing user only clears issued_by.
create function private.payroll_guard_tax_certificate()
returns trigger language plpgsql set search_path='' as $$
begin
  if tg_op='DELETE' then
    if exists(select 1 from public.organizations where id=old.org_id) then raise exception 'An issued withholding certificate is locked. Issue a replacement.'; end if;
    return old;
  end if;
  if new.issued_by is not null or (to_jsonb(new)-'issued_by')<>(to_jsonb(old)-'issued_by') then raise exception 'An issued withholding certificate is locked. Issue a replacement.'; end if;
  return new;
end;
$$;
revoke all on function private.payroll_guard_tax_certificate() from public,anon,authenticated,service_role;
create trigger payroll_tax_certificates_lock before update or delete on public.payroll_tax_certificates for each row execute function private.payroll_guard_tax_certificate();

alter table public.payroll_tax_certificates enable row level security;
alter table public.payroll_tax_certificates force row level security;
revoke all on public.payroll_tax_certificates from anon,authenticated,service_role;
grant select on public.payroll_tax_certificates to authenticated;
create policy payroll_tax_certificates_read on public.payroll_tax_certificates for select to authenticated using(private.payroll_access(org_id));

-- Amounts come from posted payslips paid in the year, never from the caller.
create function public.payroll_issue_tax_certificate(p_org_id uuid,p_employee_id uuid,p_tax_year integer,p_signer_name text,p_signer_position text)
returns uuid language plpgsql security definer set search_path='' as $$
declare payer public.org_settings; who public.payroll_tax_profiles; latest public.payroll_tax_certificates; new_id uuid;
  slip_count integer; income bigint; tax bigint; social bigint; position_in_form integer; next_seq integer;
  who_name text; who_address text; signer text:=btrim(coalesce(p_signer_name,'')); signer_role text:=btrim(coalesce(p_signer_position,''));
begin
  if not private.payroll_access(p_org_id) then raise exception 'Payroll access required'; end if;
  if not private.is_org_finance(p_org_id) then raise exception 'Only owners, admins, and accountants can issue withholding certificates'; end if;
  if p_employee_id is null or p_tax_year is null or p_tax_year not between 2000 and 9998 or signer='' then raise exception 'Invalid certificate'; end if;
  -- One issue at a time per workspace, so numbers have no gaps or duplicates.
  perform 1 from public.organizations where id=p_org_id for no key update;
  select * into payer from public.org_settings where org_id=p_org_id;
  if nullif(btrim(payer.legal_name),'') is null or payer.tax_id is null or nullif(btrim(payer.business_address),'') is null then raise exception 'Payer tax identity is incomplete'; end if;
  select * into who from public.payroll_tax_profiles where org_id=p_org_id and employee_id=p_employee_id and tax_year=p_tax_year;
  if not found or who.tax_id='' or who.first_name='' or who.last_name='' or who.amphur='' or who.province='' or who.postal_code='' then raise exception 'Employee tax identity is incomplete'; end if;
  select count(*),coalesce(sum(s.gross_satang),0) into slip_count,income
    from public.payroll_payslips s join public.payroll_runs r on r.org_id=s.org_id and r.id=s.run_id
    where s.org_id=p_org_id and s.employee_id=p_employee_id and r.status='posted' and r.pay_date>=make_date(p_tax_year,1,1) and r.pay_date<make_date(p_tax_year+1,1,1);
  if slip_count=0 then raise exception 'No posted payments to certify'; end if;
  select coalesce(sum(private.payroll_satang(l->'amountSatang')) filter(where l->>'code'='withholding_tax'),0),
         coalesce(sum(private.payroll_satang(l->'amountSatang')) filter(where l->>'code'='social_security'),0)
    into tax,social
    from public.payroll_payslips s join public.payroll_runs r on r.org_id=s.org_id and r.id=s.run_id cross join lateral jsonb_array_elements(s.lines) l
    where s.org_id=p_org_id and s.employee_id=p_employee_id and r.status='posted' and r.pay_date>=make_date(p_tax_year,1,1) and r.pay_date<make_date(p_tax_year+1,1,1) and l->>'type'='deduction';
  if income<0 or tax<0 or social<0 then raise exception 'Certificate amounts must not be negative'; end if;
  -- Position of the employee in the annual PND.1 Kor attachment, which lists employees by id.
  select count(distinct s.employee_id) into position_in_form
    from public.payroll_payslips s join public.payroll_runs r on r.org_id=s.org_id and r.id=s.run_id
    where s.org_id=p_org_id and s.employee_id<=p_employee_id and r.status='posted' and r.pay_date>=make_date(p_tax_year,1,1) and r.pay_date<make_date(p_tax_year+1,1,1);
  who_name:=concat_ws(' ',nullif(who.title,''),who.first_name,who.last_name);
  who_address:=concat_ws(' ',nullif(who.address_no,''),nullif(who.street,''),nullif(who.tambon,''),who.amphur,who.province,who.postal_code);
  select * into latest from public.payroll_tax_certificates where org_id=p_org_id and employee_id=p_employee_id and tax_year=p_tax_year order by seq desc limit 1;
  if found and latest.payer_name=btrim(payer.legal_name) and latest.payer_tax_id=payer.tax_id and latest.payer_address=btrim(payer.business_address)
     and latest.employee_name=who_name and latest.employee_tax_id=who.tax_id and latest.employee_address=who_address
     and latest.income_satang=income and latest.tax_satang=tax and latest.social_security_satang=social and latest.form_seq=position_in_form
     and latest.signer_name=signer and latest.signer_position=signer_role then
    return latest.id;
  end if;
  select coalesce(max(seq),0)+1 into next_seq from public.payroll_tax_certificates where org_id=p_org_id and tax_year=p_tax_year;
  insert into public.payroll_tax_certificates(org_id,employee_id,tax_year,seq,form_seq,payer_name,payer_tax_id,payer_address,employee_name,employee_tax_id,employee_address,income_satang,tax_satang,social_security_satang,signer_name,signer_position,issued_by)
    values(p_org_id,p_employee_id,p_tax_year,next_seq,position_in_form,btrim(payer.legal_name),payer.tax_id,btrim(payer.business_address),who_name,who.tax_id,who_address,income,tax,social,signer,signer_role,auth.uid())
    returning id into new_id;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'payroll_tax_certificate',new_id,'issued','Issued an annual withholding certificate');
  return new_id;
end;
$$;

-- An employee reads only their own issued certificates.
create function public.payroll_my_tax_certificates(p_org_id uuid)
returns setof public.payroll_tax_certificates language sql stable security definer set search_path='' as $$
  select c.* from public.payroll_tax_certificates c
  where c.org_id=p_org_id and c.employee_id=(select auth.uid()) and private.is_org_member(p_org_id)
  order by c.tax_year desc,c.seq desc;
$$;

revoke all on function public.payroll_set_tax_identity(uuid,uuid,integer,text,text,text,text,text,text,text,text,text,bigint,bigint,bigint),public.payroll_issue_tax_certificate(uuid,uuid,integer,text,text),public.payroll_my_tax_certificates(uuid) from public,anon,authenticated,service_role;
grant execute on function public.payroll_set_tax_identity(uuid,uuid,integer,text,text,text,text,text,text,text,text,text,bigint,bigint,bigint),public.payroll_issue_tax_certificate(uuid,uuid,integer,text,text),public.payroll_my_tax_certificates(uuid) to authenticated;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
select c.relname,a.attname,'personal','unverified',true
from pg_catalog.pg_class c join pg_catalog.pg_namespace n on n.oid=c.relnamespace
  join pg_catalog.pg_attribute a on a.attrelid=c.oid and a.attnum>0 and not a.attisdropped
where n.nspname='public' and c.relname in ('payroll_tax_profiles','payroll_tax_certificates') and c.relkind='r'
on conflict do nothing;

-- Certificates sit behind the payroll module and session assurance like the other payroll tables.
insert into private.guardrail_table_rules values
 ('public','payroll_tax_certificates','module','{payroll}','{payroll}','Payroll module plus command-only writes');
create policy guardrail_session on public.payroll_tax_certificates as restrictive for all to authenticated using ((select private.session_assurance_allowed())) with check ((select private.session_assurance_allowed()));
create policy guardrail_module_read on public.payroll_tax_certificates as restrictive for select to authenticated using (private.has_any_module(org_id,'{payroll}'::text[]));
create policy guardrail_module_insert on public.payroll_tax_certificates as restrictive for insert to authenticated with check (private.has_any_module(org_id,'{payroll}'::text[]));
create policy guardrail_module_update on public.payroll_tax_certificates as restrictive for update to authenticated using (private.has_any_module(org_id,'{payroll}'::text[])) with check (private.has_any_module(org_id,'{payroll}'::text[]));
create policy guardrail_module_delete on public.payroll_tax_certificates as restrictive for delete to authenticated using (private.has_any_module(org_id,'{payroll}'::text[]));
