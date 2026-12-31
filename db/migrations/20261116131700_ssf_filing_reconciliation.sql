alter table public.hr_ssf_employees add column filing_identity jsonb
  check(filing_identity is null or (jsonb_typeof(filing_identity)='object'
    and filing_identity ?& array['title_code','first_name','last_name']
    and jsonb_typeof(filing_identity->'title_code')='string'
    and jsonb_typeof(filing_identity->'first_name')='string'
    and jsonb_typeof(filing_identity->'last_name')='string'
    and filing_identity->>'title_code' ~ '^[0-9]{3}$'
    and length(btrim(filing_identity->>'first_name')) between 1 and 30
    and length(btrim(filing_identity->>'last_name')) between 1 and 35));

create function public.hr_set_ssf_filing_identity(p_org_id uuid,p_employee_id uuid,p_identity jsonb)
returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.hr_ssf_manager(p_org_id) then raise exception 'HR administrator access required'; end if;
  if p_identity is null or jsonb_typeof(p_identity)<>'object'
    or not p_identity ?& array['title_code','first_name','last_name']
    or (p_identity - array['title_code','first_name','last_name'])<>'{}'::jsonb
    or (p_identity->>'first_name') ~ '[[:cntrl:]]'
    or (p_identity->>'last_name') ~ '[[:cntrl:]]' then
    raise exception 'Invalid Social Security filing identity';
  end if;
  update public.hr_ssf_employees set filing_identity=p_identity,updated_at=now()
    where org_id=p_org_id and id=p_employee_id;
  if not found then raise exception 'Insured employee unavailable'; end if;
  insert into public.audit_log(org_id,actor_id,entity,entity_id,action,summary)
    values(p_org_id,auth.uid(),'hr_ssf_employee',p_employee_id,'updated','Updated Social Security filing identity');
end;
$$;
revoke all on function public.hr_set_ssf_filing_identity(uuid,uuid,jsonb) from public,anon,service_role;
grant execute on function public.hr_set_ssf_filing_identity(uuid,uuid,jsonb) to authenticated;

create function public.hr_ssf_posted_payroll(p_org_id uuid,p_month text)
returns table(member_id uuid,employee_id uuid,employee_name text,employee_satang bigint,employer_satang bigint)
language plpgsql stable security definer set search_path='' as $$
begin
  if not private.hr_ssf_viewer(p_org_id) or not private.payroll_access(p_org_id) then
    raise exception 'Social Security and payroll report access required';
  end if;
  perform private.ssf_month_start(p_month);
  return query
    select p.employee_id,e.id,max(p.employee_name),
      sum(coalesce((select sum((l->>'amountSatang')::bigint) from jsonb_array_elements(p.lines) l
        where l->>'code'='social_security' and l->>'type'='deduction'),0))::bigint,
      sum(coalesce((select sum((l->>'amountSatang')::bigint) from jsonb_array_elements(p.lines) l
        where l->>'code'='social_security' and l->>'type'='employer'),0))::bigint
    from public.payroll_runs r join public.payroll_payslips p on p.org_id=r.org_id and p.run_id=r.id
      left join public.hr_ssf_employees e on e.org_id=p.org_id and e.member_id=p.employee_id
    where r.org_id=p_org_id and r.status='posted' and r.period_month=private.ssf_month_start(p_month)
    group by p.employee_id,e.id order by p.employee_id;
end;
$$;
revoke all on function public.hr_ssf_posted_payroll(uuid,text) from public,anon,service_role;
grant execute on function public.hr_ssf_posted_payroll(uuid,text) to authenticated;

create or replace function public.hr_record_ssf_export(
  p_org_id uuid,
  p_month text,
  p_kind text,
  p_sha256 text,
  p_bytes integer
) returns void language plpgsql security definer set search_path='' as $$
begin
  if not private.hr_ssf_viewer(p_org_id) then raise exception 'Social Security report access required'; end if;
  perform private.ssf_month_start(p_month);
  if p_kind is null or p_kind not in ('all','contributions','movements','sso110') then
    raise exception 'Invalid Social Security export kind';
  end if;
  if p_sha256 is null or p_sha256 !~ '^[0-9a-f]{64}$' or p_bytes is null or p_bytes < 0 or p_bytes > 50000000 then
    raise exception 'Invalid Social Security export checksum';
  end if;
  insert into public.audit_log(org_id,actor_id,entity,action,summary,meta)
    values(p_org_id,auth.uid(),'hr_ssf_export','exported','Exported Social Security monthly support file',jsonb_build_object('month',p_month,'kind',p_kind,'sha256',p_sha256,'bytes',p_bytes));
end;
$$;

insert into public.privacy_classification(table_name,column_name,classification,protection,review_required)
values('hr_ssf_employees','filing_identity','personal','unverified',true) on conflict do nothing;
